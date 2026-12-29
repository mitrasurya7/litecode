package pty

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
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

	cmd := "cat"
	if runtime.GOOS == "windows" {
		cmd = `cmd /V:ON /C "set /p line= & echo !line! & ping -n 30 127.0.0.1 >nul"`
	}
	proc, err := mgr.Start("s2", t.TempDir(), cmd, nil)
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
	fastCmd := "echo missing-npm >&2; exit 127"
	if runtime.GOOS == "windows" {
		fastCmd = "echo missing-npm 1>&2 & exit 127"
	}
	if _, err := mgr.Start("fast-exit", t.TempDir(), fastCmd, func(int, error) {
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
	t.Setenv("USERPROFILE", home)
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

func TestManagerListAndStopByPrefix(t *testing.T) {
	mgr := NewManager()
	defer mgr.CloseAll()

	dir := t.TempDir()
	cmd := "cat"
	if runtime.GOOS == "windows" {
		cmd = "ping -n 30 127.0.0.1 >nul"
	}
	if _, err := mgr.Start("shell-s1-a", dir, cmd, nil); err != nil {
		t.Fatalf("Start a: %v", err)
	}
	time.Sleep(5 * time.Millisecond)
	if _, err := mgr.Start("shell-s1-b", dir, cmd, nil); err != nil {
		t.Fatalf("Start b: %v", err)
	}
	if _, err := mgr.Start("shell-s2-a", dir, cmd, nil); err != nil {
		t.Fatalf("Start other: %v", err)
	}

	got := mgr.ListByPrefix("shell-s1-")
	if len(got) != 2 {
		t.Fatalf("expected 2 shells for s1, got %d (%+v)", len(got), got)
	}
	if got[0].ID != "shell-s1-a" || got[1].ID != "shell-s1-b" {
		t.Fatalf("expected creation order [shell-s1-a shell-s1-b], got [%s %s]", got[0].ID, got[1].ID)
	}
	if got[0].Command != cmd {
		t.Fatalf("expected command %q, got %q", cmd, got[0].Command)
	}

	mgr.StopByPrefix("shell-s1-")
	if remaining := mgr.ListByPrefix("shell-s1-"); len(remaining) != 0 {
		t.Fatalf("expected 0 s1 shells after StopByPrefix, got %d", len(remaining))
	}
	if _, err := mgr.Get("shell-s2-a"); err != nil {
		t.Fatalf("expected other session shell to stay alive, got %v", err)
	}
}
