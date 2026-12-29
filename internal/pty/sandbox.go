package pty

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// SandboxBackend identifies the OS-level process isolation mechanism.
type SandboxBackend string

const (
	SandboxNone       SandboxBackend = ""
	SandboxBubblewrap SandboxBackend = "bwrap"
	SandboxMacOSExec  SandboxBackend = "sandbox-exec"
)

const macOSSandboxExecPath = "/usr/bin/sandbox-exec"

// SandboxConfig configures optional OS-level sandboxing for spawned agent CLIs.
type SandboxConfig struct {
	Enabled         bool
	Backend         SandboxBackend // Auto-detected via DetectSandboxBackend when empty.
	WorktreePath    string
	ExtraWritePaths []string
	AllowNetwork    bool // Should default to true for LLM/API CLIs unless explicitly disabled.
}

// DetectSandboxBackend returns the available OS sandbox backend for the host.
func DetectSandboxBackend() SandboxBackend {
	switch runtime.GOOS {
	case "linux":
		if _, err := exec.LookPath("bwrap"); err == nil {
			return SandboxBubblewrap
		}
	case "darwin":
		if info, err := os.Stat(macOSSandboxExecPath); err == nil && !info.IsDir() {
			return SandboxMacOSExec
		}
	}
	return SandboxNone
}

// WrapSandboxedCommand wraps cmdName and cmdArgs in an OS sandbox when enabled
// and supported. If disabled, unavailable, or WorktreePath is empty, it returns
// cmdName and cmdArgs unchanged.
func WrapSandboxedCommand(cfg SandboxConfig, cmdName string, cmdArgs ...string) (string, []string, error) {
	if !cfg.Enabled || cfg.WorktreePath == "" {
		return cmdName, cmdArgs, nil
	}

	backend := cfg.Backend
	if backend == "" {
		backend = DetectSandboxBackend()
	}
	if backend == SandboxNone {
		return cmdName, cmdArgs, nil
	}

	if err := validateSandboxPath(cfg.WorktreePath, true); err != nil {
		return "", nil, fmt.Errorf("invalid sandbox worktree path: %w", err)
	}
	for _, p := range cfg.ExtraWritePaths {
		if err := validateSandboxPath(p, false); err != nil {
			return "", nil, fmt.Errorf("invalid sandbox extra write path: %w", err)
		}
	}

	sensitiveDirs := existingSensitiveDirs()

	switch backend {
	case SandboxBubblewrap:
		args := buildBwrapArgs(cfg, sensitiveDirs, cmdName, cmdArgs)
		return "bwrap", args, nil
	case SandboxMacOSExec:
		profile := buildSBPLProfile(cfg, sensitiveDirs)
		args := make([]string, 0, 3+len(cmdArgs))
		args = append(args, "-p", profile, cmdName)
		args = append(args, cmdArgs...)
		return macOSSandboxExecPath, args, nil
	default:
		return "", nil, fmt.Errorf("unsupported sandbox backend %q", backend)
	}
}

func validateSandboxPath(p string, requireDir bool) error {
	if p == "" {
		return fmt.Errorf("path is empty")
	}
	for i := 0; i < len(p); i++ {
		c := p[i]
		if c < 0x20 || c == 0x7f || c == '"' || c == '\'' {
			return fmt.Errorf("path contains forbidden character")
		}
	}
	if !filepath.IsAbs(p) {
		return fmt.Errorf("path %q must be absolute", p)
	}
	if filepath.Clean(p) != p {
		return fmt.Errorf("path %q must be clean", p)
	}
	info, err := os.Stat(p)
	if err != nil {
		return err
	}
	if requireDir && !info.IsDir() {
		return fmt.Errorf("path %q is not a directory", p)
	}
	return nil
}

func existingSensitiveDirs() []string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return nil
	}
	candidates := []string{".ssh", ".aws", ".gnupg"}
	var found []string
	seen := make(map[string]struct{}, len(candidates)*2)
	add := func(p string) {
		if _, ok := seen[p]; !ok {
			seen[p] = struct{}{}
			found = append(found, p)
		}
	}
	for _, name := range candidates {
		dir := filepath.Join(home, name)
		if info, err := os.Stat(dir); err == nil && info.IsDir() {
			add(dir)
			if linfo, err := os.Lstat(dir); err == nil && linfo.Mode()&os.ModeSymlink != 0 {
				if resolved, err := filepath.EvalSymlinks(dir); err == nil && resolved != "" {
					add(resolved)
				}
			}
		}
	}
	return found
}

func buildBwrapArgs(cfg SandboxConfig, sensitiveDirs []string, cmdName string, cmdArgs []string) []string {
	args := []string{
		"--ro-bind", "/", "/",
		"--dev", "/dev",
		"--proc", "/proc",
		"--tmpfs", "/tmp",
		"--bind", cfg.WorktreePath, cfg.WorktreePath,
	}
	for _, p := range cfg.ExtraWritePaths {
		args = append(args, "--bind", p, p)
	}
	for _, dir := range sensitiveDirs {
		args = append(args, "--tmpfs", dir)
	}
	if !cfg.AllowNetwork {
		args = append(args, "--unshare-net")
	}
	args = append(args, "--die-with-parent", "--", cmdName)
	args = append(args, cmdArgs...)
	return args
}

func buildSBPLProfile(cfg SandboxConfig, sensitiveDirs []string) string {
	var b strings.Builder
	b.WriteString("(version 1)\n")
	b.WriteString("(allow default)\n")
	b.WriteString("(deny file-write*)\n")
	b.WriteString(`(allow file-write* (literal "/dev/null") (subpath "/tmp") (subpath "/private/tmp")`)
	writePaths := make([]string, 0, 1+len(cfg.ExtraWritePaths))
	writePaths = append(writePaths, cfg.WorktreePath)
	writePaths = append(writePaths, cfg.ExtraWritePaths...)
	writeSBPLSubpaths(&b, writePaths...)
	b.WriteString(")\n")

	if len(sensitiveDirs) > 0 {
		b.WriteString("(deny file-read*")
		writeSBPLSubpaths(&b, sensitiveDirs...)
		b.WriteString(")\n")
	}

	if !cfg.AllowNetwork {
		b.WriteString("(deny network*)\n")
	}
	return b.String()
}

func writeSBPLSubpaths(b *strings.Builder, paths ...string) {
	seen := make(map[string]struct{}, len(paths)*2)
	writeOne := func(p string) {
		if _, ok := seen[p]; ok {
			return
		}
		seen[p] = struct{}{}
		fmt.Fprintf(b, ` (subpath "%s")`, escapeSBPLString(p))
	}
	for _, p := range paths {
		writeOne(p)
		if resolved, err := filepath.EvalSymlinks(p); err == nil && resolved != "" && resolved != p {
			writeOne(resolved)
		}
	}
}

// escapeSBPLString escapes backslashes, quotes, and strips control characters
// so untrusted path characters cannot break out of SBPL string literals.
func escapeSBPLString(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch c {
		case '\\':
			b.WriteString(`\\`)
		case '"':
			b.WriteString(`\"`)
		default:
			if c < 0x20 || c == 0x7f {
				continue
			}
			b.WriteByte(c)
		}
	}
	return b.String()
}
