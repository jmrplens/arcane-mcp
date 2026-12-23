// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build !windows

package harness

import (
	"os"
	"os/exec"
	"syscall"
)

// TerminationSignalName names what SignalTermination sends, for messages.
const TerminationSignalName = "SIGTERM"

// PrepareForTermination leaves cmd as it is: SIGTERM reaches a process
// however it was started.
func PrepareForTermination(*exec.Cmd) {}

// SignalTermination asks p to shut down the way a supervisor does on every
// platform but Windows: SIGTERM, which arcane-mcp stops on.
func SignalTermination(p *os.Process) error {
	return p.Signal(syscall.SIGTERM) //nolint:wrapcheck // the caller says which process
}
