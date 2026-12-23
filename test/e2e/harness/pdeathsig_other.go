// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build !linux

package harness

import "os/exec"

// DieWithParent does nothing here: only Linux can have the kernel kill a
// child when its parent dies (see pdeathsig_linux.go).
func DieWithParent(*exec.Cmd) {}
