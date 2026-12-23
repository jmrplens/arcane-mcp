// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build linux

package harness

import (
	"os/exec"
	"syscall"
)

// DieWithParent makes the kernel kill cmd's process when the process that
// started it dies (PR_SET_PDEATHSIG), so a test run that is killed leaves
// no arcane-mcp behind. Linux only; elsewhere it does nothing. The signal
// follows the thread that forked the child, not the whole process, and that
// can be any thread of the test binary: Go ends a thread only when a
// goroutine locked to it (runtime.LockOSThread) returns without unlocking,
// so no test or library in a test binary that starts servers this way may
// do that, or a server would be killed mid-test. Nothing in the suite or
// its dependencies locks a thread today.
func DieWithParent(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Pdeathsig = syscall.SIGKILL
}
