// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build !windows

package main

import (
	"errors"
	"syscall"
)

// withPrivateUmask runs f with a umask that gives files it creates no group
// or other permission. The umask is process-wide; this runs once, at startup,
// before anything else creates files.
func withPrivateUmask(f func()) {
	old := syscall.Umask(0o177)
	defer syscall.Umask(old)
	f()
}

// isConnRefused reports whether a dial failed because nobody listens.
func isConnRefused(err error) bool { return errors.Is(err, syscall.ECONNREFUSED) }
