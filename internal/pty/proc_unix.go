//go:build !windows

package pty

import (
	"os"
	"os/exec"
	"syscall"
)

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
