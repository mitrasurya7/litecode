package pty

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestWrapSandboxedCommand_DisabledOrEmptyWorktree(t *testing.T) {
	worktree := t.TempDir()

	tests := []struct {
		name string
		cfg  SandboxConfig
	}{
		{
			name: "disabled",
			cfg: SandboxConfig{
				Enabled:      false,
				Backend:      SandboxBubblewrap,
				WorktreePath: worktree,
			},
		},
		{
			name: "empty worktree",
			cfg: SandboxConfig{
				Enabled:      true,
				Backend:      SandboxBubblewrap,
				WorktreePath: "",
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cmd, args, err := WrapSandboxedCommand(tc.cfg, "claude", "--print", "hi")
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if cmd != "claude" {
				t.Fatalf("cmd = %q, want claude", cmd)
			}
			if !reflect.DeepEqual(args, []string{"--print", "hi"}) {
				t.Fatalf("args = %v, want [--print hi]", args)
			}
		})
	}
}

func TestWrapSandboxedCommand_Bubblewrap(t *testing.T) {
	worktree := t.TempDir()
	extra := t.TempDir()
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)
	t.Setenv("USERPROFILE", fakeHome)

	sshDir := filepath.Join(fakeHome, ".ssh")
	if err := os.MkdirAll(sshDir, 0o700); err != nil {
		t.Fatal(err)
	}
	awsDir := filepath.Join(fakeHome, ".aws")
	if err := os.MkdirAll(awsDir, 0o700); err != nil {
		t.Fatal(err)
	}

	cmd, args, err := WrapSandboxedCommand(SandboxConfig{
		Enabled:         true,
		Backend:         SandboxBubblewrap,
		WorktreePath:    worktree,
		ExtraWritePaths: []string{extra},
		AllowNetwork:    false,
	}, "codex", "--full-auto")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cmd != "bwrap" {
		t.Fatalf("cmd = %q, want bwrap", cmd)
	}

	wantPrefix := []string{
		"--ro-bind", "/", "/",
		"--dev", "/dev",
		"--proc", "/proc",
		"--tmpfs", "/tmp",
		"--bind", worktree, worktree,
		"--bind", extra, extra,
		"--tmpfs", sshDir,
		"--tmpfs", awsDir,
		"--unshare-net",
		"--die-with-parent",
		"--",
		"codex",
		"--full-auto",
	}
	if !reflect.DeepEqual(args, wantPrefix) {
		t.Fatalf("args =\n%v\nwant:\n%v", args, wantPrefix)
	}

	// Verify AllowNetwork=true omits --unshare-net.
	_, netArgs, err := WrapSandboxedCommand(SandboxConfig{
		Enabled:      true,
		Backend:      SandboxBubblewrap,
		WorktreePath: worktree,
		AllowNetwork: true,
	}, "codex")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if slices.Contains(netArgs, "--unshare-net") {
		t.Fatalf("unexpected --unshare-net when AllowNetwork=true: %v", netArgs)
	}
}

func TestWrapSandboxedCommand_MacOSExecAndEscaping(t *testing.T) {
	worktree := t.TempDir()
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)
	t.Setenv("USERPROFILE", fakeHome)
	gnupgDir := filepath.Join(fakeHome, ".gnupg")
	if err := os.MkdirAll(gnupgDir, 0o700); err != nil {
		t.Fatal(err)
	}

	cmd, args, err := WrapSandboxedCommand(SandboxConfig{
		Enabled:      true,
		Backend:      SandboxMacOSExec,
		WorktreePath: worktree,
		AllowNetwork: false,
	}, "claude", "-p", "hello")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cmd != macOSSandboxExecPath {
		t.Fatalf("cmd = %q, want %q", cmd, macOSSandboxExecPath)
	}
	if len(args) != 5 || args[0] != "-p" || args[2] != "claude" {
		t.Fatalf("unexpected args: %v", args)
	}

	profile := args[1]
	for _, substr := range []string{
		"(version 1)",
		"(allow default)",
		"(deny file-write*)",
		`(subpath "` + escapeSBPLString(worktree) + `")`,
		`(deny file-read* (subpath "` + escapeSBPLString(gnupgDir) + `")`,
		"(deny network*)",
	} {
		if !strings.Contains(profile, substr) {
			t.Errorf("profile missing %q:\n%s", substr, profile)
		}
	}

	// Verify SBPL quote/backslash/newline injection prevention.
	injected := `/tmp/evil") (allow file-write* (subpath "/"))` + "\n(allow network*)" + `\tail`
	escaped := escapeSBPLString(injected)
	if strings.Contains(escaped, "\n") {
		t.Fatalf("escaped string still contains newline: %q", escaped)
	}
	if strings.Contains(escaped, `")`) && !strings.Contains(escaped, `\")`) {
		t.Fatalf("escaped string has unescaped quote: %q", escaped)
	}
	if !strings.Contains(escaped, `\\tail`) {
		t.Fatalf("escaped string did not escape backslash: %q", escaped)
	}
}

func TestWrapSandboxedCommand_SymlinkedPaths(t *testing.T) {
	base := t.TempDir()
	realWorktree := filepath.Join(base, "real-worktree")
	if err := os.MkdirAll(realWorktree, 0o755); err != nil {
		t.Fatal(err)
	}
	linkWorktree := filepath.Join(base, "link-worktree")
	if err := os.Symlink(realWorktree, linkWorktree); err != nil {
		t.Skipf("symlinks unsupported in test environment: %v", err)
	}

	fakeHome := filepath.Join(base, "home")
	if err := os.MkdirAll(fakeHome, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", fakeHome)
	t.Setenv("USERPROFILE", fakeHome)

	realSSH := filepath.Join(base, "real-ssh")
	if err := os.MkdirAll(realSSH, 0o700); err != nil {
		t.Fatal(err)
	}
	linkSSH := filepath.Join(fakeHome, ".ssh")
	if err := os.Symlink(realSSH, linkSSH); err != nil {
		t.Fatal(err)
	}

	resolvedWorktree, err := filepath.EvalSymlinks(linkWorktree)
	if err != nil {
		t.Fatal(err)
	}
	resolvedSSH, err := filepath.EvalSymlinks(linkSSH)
	if err != nil {
		t.Fatal(err)
	}

	_, sbplArgs, err := WrapSandboxedCommand(SandboxConfig{
		Enabled:      true,
		Backend:      SandboxMacOSExec,
		WorktreePath: linkWorktree,
		AllowNetwork: true,
	}, "claude")
	if err != nil {
		t.Fatalf("unexpected error for sandbox-exec: %v", err)
	}
	profile := sbplArgs[1]
	for _, want := range []string{
		`(subpath "` + escapeSBPLString(linkWorktree) + `")`,
		`(subpath "` + escapeSBPLString(resolvedWorktree) + `")`,
		`(subpath "` + escapeSBPLString(linkSSH) + `")`,
		`(subpath "` + escapeSBPLString(resolvedSSH) + `")`,
	} {
		if !strings.Contains(profile, want) {
			t.Errorf("SBPL profile missing %q:\n%s", want, profile)
		}
	}

	_, bwrapArgs, err := WrapSandboxedCommand(SandboxConfig{
		Enabled:      true,
		Backend:      SandboxBubblewrap,
		WorktreePath: linkWorktree,
		AllowNetwork: true,
	}, "claude")
	if err != nil {
		t.Fatalf("unexpected error for bwrap: %v", err)
	}
	if !slices.Contains(bwrapArgs, linkSSH) || !slices.Contains(bwrapArgs, resolvedSSH) {
		t.Fatalf("bwrap args missing symlinked sensitive dir or target (%q, %q): %v", linkSSH, resolvedSSH, bwrapArgs)
	}
}

func TestWrapSandboxedCommand_InvalidPaths(t *testing.T) {
	validDir := t.TempDir()
	validFile := filepath.Join(validDir, "file.txt")
	if err := os.WriteFile(validFile, []byte("ok"), 0o600); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name string
		cfg  SandboxConfig
	}{
		{
			name: "relative worktree",
			cfg:  SandboxConfig{Enabled: true, Backend: SandboxBubblewrap, WorktreePath: "relative/path"},
		},
		{
			name: "unclean worktree",
			cfg:  SandboxConfig{Enabled: true, Backend: SandboxBubblewrap, WorktreePath: validDir + "/../" + filepath.Base(validDir)},
		},
		{
			name: "nonexistent worktree",
			cfg:  SandboxConfig{Enabled: true, Backend: SandboxBubblewrap, WorktreePath: filepath.Join(validDir, "missing")},
		},
		{
			name: "worktree is a file",
			cfg:  SandboxConfig{Enabled: true, Backend: SandboxBubblewrap, WorktreePath: validFile},
		},
		{
			name: "nul byte in worktree",
			cfg:  SandboxConfig{Enabled: true, Backend: SandboxBubblewrap, WorktreePath: validDir + "\x00evil"},
		},
		{
			name: "quote in worktree",
			cfg:  SandboxConfig{Enabled: true, Backend: SandboxMacOSExec, WorktreePath: validDir + `"/evil`},
		},
		{
			name: "invalid extra write path",
			cfg:  SandboxConfig{Enabled: true, Backend: SandboxBubblewrap, WorktreePath: validDir, ExtraWritePaths: []string{"relative/extra"}},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := WrapSandboxedCommand(tc.cfg, "claude")
			if err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
		})
	}
}
