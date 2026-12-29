//go:build !windows

package pty

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"syscall"

	creackpty "github.com/creack/pty"
)

func startProcess(cmd *exec.Cmd) (io.ReadCloser, io.WriteCloser, func(rows, cols uint16) error, error) {
	ptmx, err := creackpty.StartWithSize(cmd, &creackpty.Winsize{Rows: 24, Cols: 80})
	if err != nil {
		return nil, nil, nil, fmt.Errorf("start pty: %w", err)
	}
	resize := func(rows, cols uint16) error {
		return creackpty.Setsize(ptmx, &creackpty.Winsize{Rows: rows, Cols: cols})
	}
	return ptmx, ptmx, resize, nil
}

func setProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func terminateProcessGroup(pid int, sendHUP bool) {
	if sendHUP {
		_ = syscall.Kill(-pid, syscall.SIGHUP)
	}
	_ = syscall.Kill(-pid, syscall.SIGTERM)
}

func killProcessGroup(pid int) {
	_ = syscall.Kill(-pid, syscall.SIGKILL)
	_ = syscall.Kill(pid, syscall.SIGKILL)
}

func shellCommand(command string) (string, []string) {
	return "/bin/sh", []string{"-c", command}
}

func executableCandidates(name string) []string {
	return []string{name}
}

func isExecutableFile(info os.FileInfo) bool {
	return info.Mode()&0o111 != 0
}
