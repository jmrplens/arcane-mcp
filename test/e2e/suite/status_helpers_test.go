// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"regexp"
	"strconv"
)

// arcaneStatus reads the HTTP status of the Arcane answer a failed call
// reports: arcane.APIError writes "arcane: <METHOD> <path>: <status> ...".
var arcaneStatus = regexp.MustCompile(`arcane: [A-Z]+ \S+: (\d{3}) `)

// statusOf returns the HTTP status named in a failed call's text, or 0.
func statusOf(msg string) int {
	m := arcaneStatus.FindStringSubmatch(msg)
	if m == nil {
		return 0
	}
	code, _ := strconv.Atoi(m[1])
	return code
}

// mustFailWithStatus runs an action that must fail with Arcane answering
// exactly the given HTTP status.
func mustFailWithStatus(t *T, id string, params map[string]any, confirm bool, status int) {
	t.Helper()
	if msg := t.MustFail(id, params, confirm); statusOf(msg) != status {
		t.Fatalf("%s(%v) = %s, want HTTP %d", id, params, msg, status)
	}
}
