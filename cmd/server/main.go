package main

import (
	"context"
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
	"syscall"
	"time"

	"litecode/internal/api"
	"litecode/internal/db"
	"litecode/internal/pty"
	"litecode/web"
)

func main() {
	addr := flag.String("addr", ":27480", "HTTP listen address")
	dbPath := flag.String("db", defaultDBPath(), "SQLite database path")
	openApp := flag.Bool("open", false, "Open LiteCode in a maximized standalone browser window")
	fullscreen := flag.Bool("fullscreen", false, "Launch in fullscreen mode when used with -open")
	flag.Parse()

	store, err := db.Open(*dbPath)
	if err != nil {
		log.Fatalf("open db: %v", err)
	}
	defer store.Close()

	// Any session still marked "running" from a previous process no longer has a live child.
	_ = store.MarkRunningSessionsIdle(context.Background())

	ptyMgr := pty.NewManager()
	defer ptyMgr.CloseAll()

	handler := api.New(store, ptyMgr, web.Handler())
	defer handler.Close()

	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		log.Fatalf("listen %s: %v", *addr, err)
	}

	srv := &http.Server{
		Addr:              *addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
	}

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)

	url := buildListenURL(*addr, ln.Addr())
	go func() {
		log.Printf("LiteCode listening on %s (db: %s)", url, *dbPath)
		if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			log.Fatalf("http server: %v", err)
		}
	}()

	if *openApp || *fullscreen {
		if err := launchBrowserWindow(url, *fullscreen); err != nil {
			log.Printf("open browser window: %v", err)
		}
	}

	<-stop
	log.Println("Shutting down LiteCode...")
	ptyMgr.CloseAll()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		log.Printf("graceful shutdown error: %v", err)
	}
}

func buildListenURL(flagAddr string, bound net.Addr) string {
	host, port, err := net.SplitHostPort(flagAddr)
	if err != nil {
		if tcp, ok := bound.(*net.TCPAddr); ok {
			return fmt.Sprintf("http://localhost:%d", tcp.Port)
		}
		return "http://localhost" + flagAddr
	}
	if tcp, ok := bound.(*net.TCPAddr); ok && (port == "" || port == "0") {
		port = fmt.Sprintf("%d", tcp.Port)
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
