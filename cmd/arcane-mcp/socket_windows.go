// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build windows

package main

import (
	"errors"
	"syscall"
)

// withPrivateUmask runs f: Windows has no umask, and a unix socket there
// takes the directory's permissions.
func withPrivateUmask(f func()) { f() }

// wsaeConnRefused is WSAECONNREFUSED, what Winsock returns for a socket file
// nobody listens on; syscall.ECONNREFUSED is a different, invented number on
// Windows.
const wsaeConnRefused syscall.Errno = 10061

// isConnRefused reports whether a dial failed because nobody listens.
func isConnRefused(err error) bool {
	return errors.Is(err, wsaeConnRefused) || errors.Is(err, syscall.ECONNREFUSED)
}
