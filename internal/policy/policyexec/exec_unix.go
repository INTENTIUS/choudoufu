// Copyright (c) The OpenTofu Authors
// SPDX-License-Identifier: MPL-2.0
// Copyright (c) 2023 HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

//go:build !windows

package policyexec

import (
	"errors"
	"os/exec"
	"syscall"
	"time"
)

// setProcessGroup starts the program as the leader of a process group of its
// own, so that stopping it stops what it started too (a shell's children).
func setProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func killProcessGroup(cmd *exec.Cmd) {
	if cmd.Process == nil {
		return
	}
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	_ = cmd.Process.Kill()
}

// groupLeftBehind reports whether a process is still in the group the
// exited program led. A child that is just ending (a zombie its new parent
// has yet to reap) is given a moment to go, so only one that keeps running
// counts. A child that moved to a group of its own (setsid) is not seen.
func groupLeftBehind(cmd *exec.Cmd) bool {
	if cmd.Process == nil {
		return false
	}
	for i := 0; i < 10; i++ {
		err := syscall.Kill(-cmd.Process.Pid, 0)
		if err != nil && !errors.Is(err, syscall.EPERM) {
			return false
		}
		time.Sleep(10 * time.Millisecond)
	}
	return true
}
