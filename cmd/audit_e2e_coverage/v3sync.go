// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// The sync to Arcane v3 marked the live scenarios it left for later with one
// name, "v3-sync": skipped scenarios (the suite's skipV3Sync, declared with
// skipCategoryV3Sync) and untested.yaml entries whose reason starts with
// "v3-sync:". A branch may carry them while the work goes on; main may not.
// -forbid-v3-sync lists every one and fails on any, and CI runs it on
// pushes to main and pull requests into main (.github/workflows/ci.yml).

// v3SyncReasonPrefix marks an untested.yaml entry of the sync.
const v3SyncReasonPrefix = "v3-sync:"

// v3SyncCall is the suite helper that skips a scenario of the sync.
const v3SyncCall = "skipV3Sync("

// v3SyncLeftovers lists what the sync left: declarations of the v3-sync
// skip category, skipV3Sync calls in the suite's sources (suiteDir) and
// untested entries of the sync, sorted.
func v3SyncLeftovers(suiteDir string, untested []untestedEntry, decls []skipDeclaration) ([]string, error) {
	var out []string
	for _, d := range decls {
		if d.Category == skipCategoryV3Sync {
			out = append(out, fmt.Sprintf("v3-sync-skip: skipDeclarations excuses %s under the %s category", d.Test, skipCategoryV3Sync))
		}
	}
	for _, u := range untested {
		if strings.HasPrefix(strings.TrimSpace(u.Reason), v3SyncReasonPrefix) {
			out = append(out, fmt.Sprintf("v3-sync-untested: untested.yaml lists %s as left by the sync", u.ID))
		}
	}
	files, err := filepath.Glob(filepath.Join(suiteDir, "*.go"))
	if err != nil {
		return nil, fmt.Errorf("list %s: %w", suiteDir, err)
	}
	for _, f := range files {
		data, readErr := os.ReadFile(filepath.Clean(f))
		if readErr != nil {
			return nil, fmt.Errorf("read %s: %w", f, readErr)
		}
		for i, line := range strings.Split(string(data), "\n") {
			if strings.Contains(line, v3SyncCall) && !strings.Contains(line, "func "+v3SyncCall) {
				out = append(out, fmt.Sprintf("%s:%d: v3-sync-call: a scenario still skips for the sync", filepath.Base(f), i+1))
			}
		}
	}
	slices.Sort(out)
	return out, nil
}

// checkV3Sync prints the sync's leftovers and returns exitFindings when
// there are any.
func (o options) checkV3Sync(stdout io.Writer, untested []untestedEntry) (int, error) {
	decls := o.skips
	if decls == nil {
		decls = skipDeclarations
	}
	left, err := v3SyncLeftovers(o.path(o.suite), untested, decls)
	if err != nil {
		return exitUsage, err
	}
	for _, l := range left {
		printf(stdout, "%s\n", l)
	}
	printf(stdout, "v3-sync: %d leftover(s) of the Arcane v3 sync (none may reach main)\n", len(left))
	if len(left) > 0 {
		return exitFindings, nil
	}
	return exitOK, nil
}
