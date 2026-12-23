// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build windows

package harness

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"
)

// The termination path a Windows console uses, as gitlab-mcp-server's
// transport tests do: a CTRL_BREAK event to the server's own process group,
// which the Go runtime delivers to arcane-mcp as os.Interrupt, one of the
// two signals it stops on. Windows has no SIGTERM to send, and
// TerminateProcess is a kill, which would test nothing about shutdown.

// TerminationSignalName names what SignalTermination sends, for messages.
const TerminationSignalName = "CTRL_BREAK"

// generateConsoleCtrlEvent is kernel32's GenerateConsoleCtrlEvent, through
// the standard library's loader (no golang.org/x/sys import).
var generateConsoleCtrlEvent = syscall.NewLazyDLL("kernel32.dll").NewProc("GenerateConsoleCtrlEvent")

// PrepareForTermination puts the process in a console process group of its
// own, so a CTRL_BREAK aimed at that group reaches it and nothing else, the
// test binary included.
func PrepareForTermination(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CreationFlags |= syscall.CREATE_NEW_PROCESS_GROUP
}

// SignalTermination sends CTRL_BREAK to the process group p was started in
// (PrepareForTermination), whose id is p's pid.
func SignalTermination(p *os.Process) error {
	r, _, err := generateConsoleCtrlEvent.Call(uintptr(syscall.CTRL_BREAK_EVENT), uintptr(p.Pid))
	if r == 0 {
		return fmt.Errorf("GenerateConsoleCtrlEvent(CTRL_BREAK, %d): %w", p.Pid, err)
	}
	return nil
}
