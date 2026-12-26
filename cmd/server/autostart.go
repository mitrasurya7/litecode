package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

const unitName = "litecode.service"

// autostartUnitPath is the systemd user unit location (honours XDG_CONFIG_HOME).
func autostartUnitPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "systemd", "user", unitName), nil
}

// sdQuote quotes a value for a systemd unit file, escaping specifiers and quotes.
func sdQuote(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, `%`, `%%`)
	return `"` + r.Replace(s) + `"`
}

// autostartUnit renders the user unit. PATH is captured from the installing shell
// because systemd does not read .bashrc, and agent CLIs (nvm, npm -g) live there.
func autostartUnit(exe string, args []string, path string) string {
	cmd := []string{sdQuote(exe)}
	for _, a := range args {
		cmd = append(cmd, sdQuote(a))
	}
	return fmt.Sprintf(`[Unit]
Description=LiteCode local AI coding orchestrator
After=network.target

[Service]
ExecStart=%s
Restart=on-failure
Environment=%s

[Install]
WantedBy=default.target
`, strings.Join(cmd, " "), sdQuote("PATH="+path))
}

func systemctlUser(args ...string) error {
	out, err := exec.Command("systemctl", append([]string{"--user"}, args...)...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("systemctl --user %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

func installAutostart(args []string) error {
	if runtime.GOOS != "linux" {
		return fmt.Errorf("-install-autostart is only supported on Linux (systemd)")
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return err
	}
	unitPath, err := autostartUnitPath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(unitPath), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(unitPath, []byte(autostartUnit(exe, args, os.Getenv("PATH"))), 0o644); err != nil {
		return err
	}
	if err := systemctlUser("daemon-reload"); err != nil {
		return err
	}
	if err := systemctlUser("enable", "--now", unitName); err != nil {
		return err
	}
	fmt.Printf("LiteCode autostart installed: %s\n", unitPath)
	fmt.Println("Status: systemctl --user status litecode | Logs: journalctl --user -u litecode -f")
	fmt.Println("Optional, start at boot before login: loginctl enable-linger $USER")
	return nil
}

func uninstallAutostart() error {
	if runtime.GOOS != "linux" {
		return fmt.Errorf("-uninstall-autostart is only supported on Linux (systemd)")
	}
	unitPath, err := autostartUnitPath()
	if err != nil {
		return err
	}
	disableErr := systemctlUser("disable", "--now", unitName)
	if err := os.Remove(unitPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := systemctlUser("daemon-reload"); err != nil {
		return err
	}
	if disableErr != nil {
		fmt.Fprintf(os.Stderr, "warning: %v\n", disableErr)
	}
	fmt.Println("LiteCode autostart removed.")
	return nil
}
