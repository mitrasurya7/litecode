package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"litecode/internal/api"
	"litecode/internal/db"
	"litecode/internal/pty"
	"litecode/web"
)

const (
	defaultExitGrace      = 2500 * time.Millisecond
	defaultStartupTimeout = 30 * time.Second
)

func main() {
	addr := flag.String("addr", "127.0.0.1:27480", "HTTP listen address (default loopback-only; use -addr :27480 to bind all interfaces for LAN access)")
	dbPath := flag.String("db", defaultDBPath(), "SQLite database path")
	openApp := flag.Bool("open", false, "Open LiteCode in a maximized standalone browser window (auto-exits when closed)")
	fullscreen := flag.Bool("fullscreen", false, "Launch in fullscreen mode (implies -open)")
	keepAlive := flag.Bool("keep-alive", false, "Keep server running in background after GUI windows close")
	autoExit := flag.Bool("auto-exit", false, "Automatically exit when all connected browser windows close")
	installAuto := flag.Bool("install-autostart", false, "Linux: install a systemd user service that starts LiteCode on login/boot, then exit")
	uninstallAuto := flag.Bool("uninstall-autostart", false, "Linux: remove the systemd user service, then exit")
	remoteToken := flag.String("remote-token", "", "Bearer token for remote access (e.g. via Tailscale Serve); overrides stored token")
	pairMode := flag.Bool("pair", false, "Ensure a remote pairing token exists, print pairing JSON for mobile setup, and exit")
	remoteURL := flag.String("remote-url", "", "Optional public URL (e.g. https://<host>.<tailnet>.ts.net) saved with -pair")
	showVersion := flag.Bool("version", false, "Print LiteCode version and exit")
	runUpdate := flag.Bool("update", false, "Check GitHub Releases, self-update LiteCode binary if a newer version exists, and exit")
	flag.Parse()

	api.CleanupOldExecutable()

	if *showVersion {
		fmt.Printf("litecode v%s\n", api.Version)
		return
	}

	if *runUpdate {
		if err := api.RunCLIUpdate(context.Background(), os.Stdout); err != nil {
			log.Fatal(err)
		}
		return
	}

	restarted := os.Getenv("LITECODE_RESTARTED") == "1"
	if restarted {
		_ = os.Unsetenv("LITECODE_RESTARTED")
	}

	effectiveRemoteToken := strings.TrimSpace(*remoteToken)
	if effectiveRemoteToken == "" {
		effectiveRemoteToken = strings.TrimSpace(os.Getenv("LITECODE_REMOTE_TOKEN"))
	}

	if *pairMode {
		if err := runPairingCLI(*addr, *dbPath, effectiveRemoteToken, *remoteURL); err != nil {
			log.Fatal(err)
		}
		return
	}

	if *installAuto || *uninstallAuto {
		var err error
		if *uninstallAuto {
			err = uninstallAutostart()
		} else {
			// Forward only the server flags that make sense for a headless service.
			var args []string
			flag.Visit(func(f *flag.Flag) {
				if f.Name == "addr" || f.Name == "db" {
					args = append(args, "-"+f.Name+"="+f.Value.String())
				}
			})
			err = installAutostart(args)
		}
		if err != nil {
			log.Fatal(err)
		}
		return
	}

	guiMode := *openApp || *fullscreen
	shouldAutoExit := (guiMode || *autoExit) && !*keepAlive

	// Bind the listener before touching SQLite so a second launch can detect an
	// already-running instance without resetting its active session states.
	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		probeURL := buildListenURL(*addr, nil)
		if probeURL != "" && isLiteCodeHealthy(probeURL) {
			if guiMode {
				if launchErr := launchBrowserWindow(probeURL, *fullscreen); launchErr != nil {
					log.Fatalf("LiteCode is already running on %s, failed to open window: %v", probeURL, launchErr)
				}
				log.Printf("LiteCode is already running on %s; opened window to existing instance", probeURL)
				return
			}
			log.Fatalf("LiteCode is already running on %s (use -open to open a window)", probeURL)
		}
		log.Fatalf("listen %s: %v", *addr, err)
	}
	defer ln.Close()

	store, err := db.Open(*dbPath)
	if err != nil {
		log.Fatalf("open db: %v", err)
	}
	defer store.Close()

	// Any session still marked "running" from a previous process no longer has a live child.
	_ = store.MarkRunningSessionsIdle(context.Background())

	ptyMgr := pty.NewManager()
	handler := api.New(store, ptyMgr, web.Handler())
	if err := handler.EnableLoopbackAuth(filepath.Dir(*dbPath)); err != nil {
		log.Fatalf("enable loopback auth: %v", err)
	}
	if effectiveRemoteToken != "" {
		handler.SetRemoteToken(effectiveRemoteToken)
	}
	if tcp, ok := ln.Addr().(*net.TCPAddr); ok && tcp.Port > 0 {
		handler.SetListenAddr(*addr, tcp.Port)
		if handler.RemoteEnabled() {
			go func() {
				st := handler.EnsureTailscaleServe(context.Background())
				if st.Serving && st.URL != "" {
					log.Printf("Tailscale Serve active at %s -> 127.0.0.1:%d", st.URL, tcp.Port)
				} else if st.Error != "" {
					log.Printf("Tailscale Serve auto-start skipped: %s", st.Error)
				}
			}()
		}
	}

	// Run orphan & stale completed worktree GC asynchronously so server startup stays fast.
	gcCtx, gcCancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer gcCancel()
	go func() {
		defer gcCancel()
		orphans, completed, err := handler.RunStartupWorktreeGC(gcCtx, api.DefaultCompletedWorktreeRetention)
		if err != nil {
			log.Printf("startup worktree GC finished with errors (orphans=%d, completed=%d): %v", orphans, completed, err)
		} else if orphans > 0 || completed > 0 {
			log.Printf("startup worktree GC pruned %d orphan and %d stale completed worktree(s)", orphans, completed)
		}
	}()

	autoShutdown := make(chan struct{})
	var shutdownOnce sync.Once
	triggerAutoShutdown := func() {
		shutdownOnce.Do(func() {
			close(autoShutdown)
		})
	}
	if shouldAutoExit {
		handler.EnableAutoExit(defaultExitGrace, defaultStartupTimeout, triggerAutoShutdown)
	}

	restartCh := make(chan struct{})
	var restartOnce sync.Once
	handler.SetRestartHandler(func() {
		restartOnce.Do(func() {
			close(restartCh)
		})
	})

	srv := &http.Server{
		Addr:              *addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
	}

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(stop)

	url := buildListenURL(*addr, ln.Addr())
	go func() {
		log.Printf("LiteCode listening on %s (db: %s, auto-exit: %v)", url, *dbPath, shouldAutoExit)
		if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			log.Fatalf("http server: %v", err)
		}
	}()

	if guiMode && !restarted {
		if err := launchBrowserWindow(url, *fullscreen); err != nil {
			log.Printf("open browser window: %v (open %s manually)", err, url)
		}
	}

	restarting := false
	select {
	case sig := <-stop:
		log.Printf("Received %s; shutting down LiteCode...", sig)
	case <-autoShutdown:
		log.Println("All GUI windows closed; shutting down LiteCode...")
	case <-restartCh:
		restarting = true
		log.Println("Update applied; restarting LiteCode...")
	}

	// Terminate all active ACP and PTY child processes immediately in parallel.
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		handler.Close()
	}()
	go func() {
		defer wg.Done()
		ptyMgr.CloseAll()
	}()
	wg.Wait()

	markCtx, markCancel := context.WithTimeout(context.Background(), 2*time.Second)
	_ = store.MarkRunningSessionsIdle(markCtx)
	markCancel()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	if err := srv.Shutdown(ctx); err != nil {
		log.Printf("graceful shutdown error: %v", err)
		_ = srv.Close()
	}
	cancel()

	if restarting {
		_ = ln.Close()
		_ = store.Close()
		if err := api.ReexecSelf("LITECODE_RESTARTED=1"); err != nil {
			log.Fatalf("restart after update failed: %v", err)
		}
	}
}

func isLiteCodeHealthy(baseURL string) bool {
	client := &http.Client{Timeout: 1 * time.Second}
	resp, err := client.Get(strings.TrimRight(baseURL, "/") + "/api/health")
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false
	}
	var payload struct {
		Status  string `json:"status"`
		Service string `json:"service"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return false
	}
	return payload.Status == "ok" && (payload.Service == "" || payload.Service == "litecode")
}

func buildListenURL(flagAddr string, bound net.Addr) string {
	host, port, err := net.SplitHostPort(flagAddr)
	if err != nil {
		if tcp, ok := bound.(*net.TCPAddr); ok {
			return fmt.Sprintf("http://localhost:%d", tcp.Port)
		}
		return ""
	}
	if tcp, ok := bound.(*net.TCPAddr); ok && (port == "" || port == "0") {
		port = fmt.Sprintf("%d", tcp.Port)
	}
	if port == "" || port == "0" {
		return ""
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "localhost"
	} else if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	return fmt.Sprintf("http://%s:%s", host, port)
}

func launchBrowserWindow(url string, fullscreen bool) error {
	sizeFlag := "--start-maximized"
	if fullscreen {
		sizeFlag = "--start-fullscreen"
	}

	if bin := findChromiumBinary(); bin != "" {
		cmd := exec.Command(bin, "--new-window", sizeFlag, "--app="+url)
		if err := cmd.Start(); err != nil {
			return err
		}
		go func() { _ = cmd.Wait() }()
		return nil
	}

	var fallback *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		fallback = exec.Command("open", url)
	case "windows":
		fallback = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default:
		fallback = exec.Command("xdg-open", url)
	}
	if err := fallback.Start(); err != nil {
		return err
	}
	go func() { _ = fallback.Wait() }()
	return nil
}

func findChromiumBinary() string {
	switch runtime.GOOS {
	case "darwin":
		candidates := []string{
			"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
			"/Applications/Chromium.app/Contents/MacOS/Chromium",
			"/Applications/Brave Browser.app/Contents/MacOS/Brave Browser",
			"/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge",
		}
		for _, p := range candidates {
			if _, err := os.Stat(p); err == nil {
				return p
			}
		}
	case "windows":
		for _, name := range []string{"chrome.exe", "msedge.exe", "brave.exe"} {
			if p, err := exec.LookPath(name); err == nil {
				return p
			}
		}
		candidates := []string{
			filepath.Join(os.Getenv("ProgramFiles"), "Google", "Chrome", "Application", "chrome.exe"),
			filepath.Join(os.Getenv("ProgramFiles(x86)"), "Google", "Chrome", "Application", "chrome.exe"),
			filepath.Join(os.Getenv("LocalAppData"), "Google", "Chrome", "Application", "chrome.exe"),
			filepath.Join(os.Getenv("ProgramFiles(x86)"), "Microsoft", "Edge", "Application", "msedge.exe"),
		}
		for _, p := range candidates {
			if p != "" {
				if _, err := os.Stat(p); err == nil {
					return p
				}
			}
		}
	default:
		for _, name := range []string{
			"google-chrome",
			"google-chrome-stable",
			"chromium",
			"chromium-browser",
			"brave-browser",
			"microsoft-edge",
			"vivaldi",
		} {
			if p, err := exec.LookPath(name); err == nil {
				return p
			}
		}
	}
	return ""
}

func defaultDBPath() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return filepath.Join(".litecode", "litecode.db")
	}
	return filepath.Join(home, ".litecode", "litecode.db")
}

func runPairingCLI(addr, dbPath, overrideToken, publicURL string) error {
	// If a local LiteCode instance is already running, talk to it so its
	// in-memory remote token stays in sync without requiring a restart.
	if probeURL := buildListenURL(addr, nil); probeURL != "" && isLiteCodeHealthy(probeURL) {
		client := &http.Client{Timeout: 3 * time.Second}
		localToken := ""
		if rawTok, err := os.ReadFile(filepath.Join(filepath.Dir(dbPath), "runtime.token")); err == nil {
			localToken = strings.TrimSpace(string(rawTok))
		}
		getReq, reqErr := http.NewRequest(http.MethodGet, strings.TrimRight(probeURL, "/")+"/api/remote/pairing", nil)
		if reqErr == nil {
			if localToken != "" {
				getReq.Header.Set("X-LiteCode-Local-Token", localToken)
			}
			resp, err := client.Do(getReq)
			if err == nil {
				defer resp.Body.Close()
				if resp.StatusCode == http.StatusOK {
					var info api.RemotePairingInfo
					if decErr := json.NewDecoder(resp.Body).Decode(&info); decErr == nil {
						if !info.Enabled {
							body := "{}"
							if publicURL != "" {
								b, _ := json.Marshal(map[string]string{"url": publicURL})
								body = string(b)
							}
							postReq, postReqErr := http.NewRequest(
								http.MethodPost,
								strings.TrimRight(probeURL, "/")+"/api/remote/token",
								strings.NewReader(body),
							)
							if postReqErr != nil {
								return fmt.Errorf("generate remote token: %w", postReqErr)
							}
							postReq.Header.Set("Content-Type", "application/json")
							if localToken != "" {
								postReq.Header.Set("X-LiteCode-Local-Token", localToken)
							}
							postResp, postErr := client.Do(postReq)
							if postErr != nil {
								return fmt.Errorf("generate remote token: %w", postErr)
							}
							defer postResp.Body.Close()
							if postResp.StatusCode != http.StatusOK {
								return fmt.Errorf("generate remote token: server returned %d", postResp.StatusCode)
							}
							if err := json.NewDecoder(postResp.Body).Decode(&info); err != nil {
								return err
							}
						}
						enc := json.NewEncoder(os.Stdout)
						enc.SetIndent("", "  ")
						return enc.Encode(info)
					}
				}
			}
		}
	}

	store, err := db.Open(dbPath)
	if err != nil {
		return fmt.Errorf("open db: %w", err)
	}
	defer store.Close()

	info, err := api.EnsureRemotePairing(context.Background(), store, overrideToken, publicURL)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(info)
}
