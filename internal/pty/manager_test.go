package pty

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestManagerStartStreamAndExit(t *testing.T) {
	mgr := NewManager()
	defer mgr.CloseAll()

	exited := make(chan int, 1)
	proc, err := mgr.Start("s1", t.TempDir(), "echo hello-litecode", func(code int, _ error) {
		exited <- code
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}

	snapshot, ch, unsub := proc.Subscribe()
	defer unsub()

	var out bytes.Buffer
	out.Write(snapshot)

	timeout := time.After(3 * time.Second)
	for {
		select {
		case chunk, ok := <-ch:
			if !ok {
				goto done
			}
			out.Write(chunk)
		case <-timeout:
			t.Fatalf("timed out waiting for pty output, got: %q", out.String())
		}
	}

done:
	if !strings.Contains(out.String(), "hello-litecode") {
		t.Fatalf("expected output to contain hello-litecode, got %q", out.String())
	}

	select {
	case code := <-exited:
		if code != 0 {
			t.Fatalf("expected exit code 0, got %d", code)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for exit callback")
	}
}

func TestManagerInteractiveWriteAndStop(t *testing.T) {
	mgr := NewManager()
	defer mgr.CloseAll()

	proc, err := mgr.Start("s2", t.TempDir(), "cat", nil)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}

	_, ch, unsub := proc.Subscribe()
	defer unsub()

	if _, err := proc.Write([]byte("ping\n")); err != nil {
		t.Fatalf("Write: %v", err)
	}

	var out bytes.Buffer
	timeout := time.After(3 * time.Second)
	for !strings.Contains(out.String(), "ping") {
		select {
		case chunk, ok := <-ch:
			if !ok {
				t.Fatalf("channel closed early, output=%q", out.String())
			}
			out.Write(chunk)
		case <-timeout:
			t.Fatalf("timed out waiting for echo, output=%q", out.String())
		}
	}

	if err := mgr.Stop("s2"); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if _, err := mgr.Get("s2"); err != ErrNotFound {
		t.Fatalf("expected ErrNotFound after Stop, got %v", err)
	}
	if _, ok := mgr.RecentOutput("s2"); ok {
		t.Fatal("expected RecentOutput to be cleared after explicit Stop")
	}
}

func TestManagerRecentOutputAfterFastExit(t *testing.T) {
	mgr := NewManager()
	defer mgr.CloseAll()

	exited := make(chan struct{})
	if _, err := mgr.Start("fast-exit", t.TempDir(), "echo missing-npm >&2; exit 127", func(int, error) {
		close(exited)
	}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	select {
	case <-exited:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for fast exit")
	}

	if _, err := mgr.Get("fast-exit"); err != ErrNotFound {
		t.Fatalf("expected ErrNotFound after exit, got %v", err)
	}
	snap, ok := mgr.RecentOutput("fast-exit")
	if !ok {
		t.Fatal("expected RecentOutput to preserve fast-exit scrollback")
	}
	if !strings.Contains(string(snap), "missing-npm") {
		t.Fatalf("expected scrollback to contain missing-npm, got %q", string(snap))
	}
}

func TestLookupCLIFindsOlderNVMVersion(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", "")

	v20Bin := filepath.Join(home, ".nvm", "versions", "node", "v20.20.0", "bin")
	v24Bin := filepath.Join(home, ".nvm", "versions", "node", "v24.12.0", "bin")
	if err := os.MkdirAll(v20Bin, 0o755); err != nil {
		t.Fatalf("mkdir v20: %v", err)
	}
	if err := os.MkdirAll(v24Bin, 0o755); err != nil {
		t.Fatalf("mkdir v24: %v", err)
	}
	codex := filepath.Join(v20Bin, "codex")
	if err := os.WriteFile(codex, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatalf("write codex: %v", err)
	}

	got, err := LookupCLI("codex")
	if err != nil {
		t.Fatalf("LookupCLI(codex): %v", err)
	}
	if got != codex {
		t.Fatalf("got %q, want %q", got, codex)
	}
}
