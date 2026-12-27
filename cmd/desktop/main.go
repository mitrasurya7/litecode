package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/linux"
	wailsRuntime "github.com/wailsapp/wails/v2/pkg/runtime"

	"litecode/internal/api"
	"litecode/internal/db"
	"litecode/internal/pty"
	"litecode/web"
)

func main() {
	if os.Getenv("GOGC") == "" {
		debug.SetGCPercent(50)
	}
	addr := flag.String("addr", ":27480", "HTTP listen address (non-loopback requests require Bearer token; use 127.0.0.1:27480 for loopback-only)")
	dbPath := flag.String("db", defaultDBPath(), "SQLite database path")
	showVersion := flag.Bool("version", false, "Print LiteCode version and exit")
	runUpdate := flag.Bool("update", false, "Check GitHub Releases, self-update LiteCode binary if a newer version exists, and exit")
	flag.Parse()

	api.CleanupOldExecutable()

	if os.Getenv("LITECODE_RESTARTED") == "1" {
		_ = os.Unsetenv("LITECODE_RESTARTED")
		// Give the session D-Bus daemon a brief moment after execve closes the
		// previous socket so Wails SingleInstanceLock reacquires cleanly.
		time.Sleep(200 * time.Millisecond)
	}

	if *showVersion {
		fmt.Printf("litecode-desktop v%s\n", api.Version)
		return
	}
	if *runUpdate {
		if err := api.RunCLIUpdate(context.Background(), os.Stdout); err != nil {
			log.Fatal(err)
		}
		return
	}

	var (
		appCtx     context.Context
		ln         net.Listener
		store      *db.Store
		ptyMgr     *pty.Manager
		handler    *api.Server
		srv        *http.Server
		localURL   string
		ready      = make(chan struct{})
		allowClose atomic.Bool
		restarting atomic.Bool
	)

	// Redirect the native WebView from wails:// to the local HTTP origin so
	// fetch, SSE, and WebSocket upgrades work identically to a browser.
	bootstrapHandler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		<-ready
		redirectHTML := fmt.Sprintf(
			`<!doctype html><html><head><meta charset="utf-8"><style>html,body{margin:0;background:#0a0a0a}</style><script>location.replace(%q)</script></head><body></body></html>`,
			localURL,
		)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(redirectHTML))
	})

	err := wails.Run(&options.App{
		Title:            "LiteCode",
		Width:            1280,
		Height:           820,
		MinWidth:         900,
		MinHeight:        600,
		WindowStartState: options.Maximised,
		BackgroundColour: &options.RGBA{R: 10, G: 10, B: 10, A: 255},
		AssetServer: &assetserver.Options{
			Handler: bootstrapHandler,
		},
		SingleInstanceLock: &options.SingleInstanceLock{
			UniqueId: "com.litecode.desktop",
			OnSecondInstanceLaunch: func(_ options.SecondInstanceData) {
				if appCtx != nil {
					wailsRuntime.WindowUnminimise(appCtx)
					wailsRuntime.Show(appCtx)
				}
			},
		},
		Linux: &linux.Options{
			Icon:             web.IconPNG,
			ProgramName:      "LiteCode",
			WebviewGpuPolicy: linux.WebviewGpuPolicyNever,
		},
		// Start DB and HTTP server after Wails acquires the single-instance lock
		// so a second launch exits before touching active session state.
		OnStartup: func(ctx context.Context) {
			appCtx = ctx
			var err error
			ln, err = net.Listen("tcp", *addr)
			if err != nil {
				log.Fatalf("listen %s: %v", *addr, err)
			}

			store, err = db.Open(*dbPath)
			if err != nil {
				log.Fatalf("open db: %v", err)
			}
			_ = store.MarkRunningSessionsIdle(context.Background())

			ptyMgr = pty.NewManager()
			tcpAddr, ok := ln.Addr().(*net.TCPAddr)
			if !ok {
				log.Fatalf("unexpected listener address type: %T", ln.Addr())
			}
			handler = api.New(store, ptyMgr, web.Handler())
			handler.SetListenAddr(*addr, tcpAddr.Port)
			handler.SetQuitHandler(func() {
				allowClose.Store(true)
				if appCtx != nil {
					wailsRuntime.Quit(appCtx)
				}
			})
			handler.SetRestartHandler(func() {
				restarting.Store(true)
				allowClose.Store(true)
				if appCtx != nil {
					wailsRuntime.Quit(appCtx)
				}
			})
			if handler.RemoteEnabled() {
				go func() {
					st := handler.EnsureTailscaleServe(context.Background())
					if st.Serving && st.URL != "" {
						log.Printf("Tailscale Serve active at %s -> 127.0.0.1:%d", st.URL, tcpAddr.Port)
					} else if st.Error != "" {
						log.Printf("Tailscale Serve auto-start skipped: %s", st.Error)
					}
				}()
			}
			srv = &http.Server{
				Handler:           handler,
				ReadHeaderTimeout: 10 * time.Second,
			}
			go func() {
				if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
					log.Printf("http server: %v", err)
				}
			}()

			localURL = fmt.Sprintf("http://127.0.0.1:%d/", tcpAddr.Port)
			log.Printf("LiteCode desktop serving %s (db: %s)", localURL, *dbPath)
			close(ready)
		},
		OnDomReady: func(_ context.Context) {
			enableWebViewZoom()
		},
		OnBeforeClose: func(_ context.Context) bool {
			if allowClose.Load() {
				return false
			}
			select {
			case <-ready:
			default:
				return false
			}
			checkCtx, cancel := context.WithTimeout(context.Background(), time.Second)
			count := handler.ActiveWorkingSessionCount(checkCtx)
			cancel()
			if count == 0 {
				return false
			}
			return handler.RequestCloseConfirm(count)
		},
		OnShutdown: func(_ context.Context) {
			if store == nil {
				return
			}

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
				_ = srv.Close()
			}
			cancel()

			_ = ln.Close()
			_ = store.Close()
		},
	})
	if err != nil {
		log.Fatalf("wails run: %v", err)
	}
	if restarting.Load() {
		if err := api.ReexecSelf("LITECODE_RESTARTED=1"); err != nil {
			log.Fatalf("restart after update failed: %v", err)
		}
	}
}

func defaultDBPath() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return filepath.Join(".litecode", "litecode.db")
	}
	return filepath.Join(home, ".litecode", "litecode.db")
}
