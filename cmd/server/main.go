package main

import (
	"context"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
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

	srv := &http.Server{
		Addr:              *addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
	}

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)

	go func() {
		log.Printf("LiteCode listening on http://localhost%s (db: %s)", *addr, *dbPath)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("http server: %v", err)
		}
	}()

	<-stop
	log.Println("Shutting down LiteCode...")
	ptyMgr.CloseAll()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		log.Printf("graceful shutdown error: %v", err)
	}
}

func defaultDBPath() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return filepath.Join(".litecode", "litecode.db")
	}
	return filepath.Join(home, ".litecode", "litecode.db")
}
