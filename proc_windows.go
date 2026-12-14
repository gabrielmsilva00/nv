//go:build windows

package main

import "os/exec"

func setDetachedProcessGroup(_ *exec.Cmd) {}

func killProcessGroup(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	_ = cmd.Process.Kill()
}

func setDetachedSession(_ *exec.Cmd) {}

func isRootUser() bool {
	return false
}
