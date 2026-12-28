package api

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
)

var errNoFolderDialog = errors.New("no native folder picker available (install zenity or kdialog)")

// pickFolder opens the OS native directory picker and returns the chosen path.
func pickFolder(ctx context.Context) (path string, cancelled bool, err error) {
	var cmd *exec.Cmd

	switch runtime.GOOS {
	case "darwin":
		cmd = exec.CommandContext(ctx, "osascript", "-e", `POSIX path of (choose folder with prompt "Select Git Repository")`)
	case "linux":
		if _, lookErr := exec.LookPath("zenity"); lookErr == nil {
			cmd = exec.CommandContext(ctx, "zenity", "--file-selection", "--directory", "--title=Select Git Repository")
		} else if _, lookErr := exec.LookPath("kdialog"); lookErr == nil {
			home, _ := os.UserHomeDir()
			if home == "" {
				home = "."
			}
			cmd = exec.CommandContext(ctx, "kdialog", "--getexistingdirectory", home, "--title", "Select Git Repository")
		} else {
			return "", false, errNoFolderDialog
		}
	case "windows":
		script := "Add-Type -AssemblyName System.Windows.Forms; " +
			"$d = New-Object System.Windows.Forms.FolderBrowserDialog; " +
			"$d.Description = 'Select Git Repository'; " +
			"if ($d.ShowDialog() -eq [System.Windows.Forms.DialogResult]::OK) { Write-Output $d.SelectedPath }"
		cmd = exec.CommandContext(ctx, "powershell", "-NoProfile", "-NonInteractive", "-STA", "-Command", script)
	default:
		return "", false, errNoFolderDialog
	}

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if runErr := cmd.Run(); runErr != nil {
		// zenity/kdialog/osascript exit with status 1 when the user cancels.
		var exitErr *exec.ExitError
		if errors.As(runErr, &exitErr) && exitErr.ExitCode() == 1 {
			return "", true, nil
		}
		// osascript uses stderr message for cancel in some versions.
		if strings.Contains(strings.ToLower(stderr.String()), "user canceled") {
			return "", true, nil
		}
		return "", false, fmt.Errorf("folder dialog failed: %w (%s)", runErr, strings.TrimSpace(stderr.String()))
	}

	chosen := strings.TrimSpace(stdout.String())
	if chosen == "" {
		return "", true, nil
	}
	return chosen, false, nil
}
