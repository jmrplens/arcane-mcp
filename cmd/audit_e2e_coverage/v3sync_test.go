// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// v3SyncSuite is a suite directory whose files hold the given sources.
func v3SyncSuite(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("package suite\n\n"+body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// One planted leftover of each kind is found, the helper's own declaration
// and everything else are not.
func TestV3SyncLeftovers_FindsEachKind(t *testing.T) {
	dir := v3SyncSuite(t, map[string]string{
		"v3sync_test.go": "func skipV3Sync(t *testing.T, reason string) {}\n",
		"a_test.go":      "func TestA(t *testing.T) {\n\tskipV3Sync(t, \"later\")\n}\n",
		"b_test.go":      "func TestB(t *testing.T) {}\n",
	})
	untested := []untestedEntry{
		{ID: "x.get", Reason: "v3-sync: new, its scenario is to be written"},
		{ID: "y.get", Reason: "needs a registry (not the sync's)"},
	}
	decls := []skipDeclaration{
		{Test: "TestA", Because: "v3-sync:", Category: skipCategoryV3Sync, Reason: "r"},
		{Test: "TestC", Because: "demo", Category: skipCategoryExternalService, Reason: "r"},
	}
	got, err := v3SyncLeftovers(dir, untested, decls)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"a_test.go:4: v3-sync-call: a scenario still skips for the sync",
		"v3-sync-skip: skipDeclarations excuses TestA under the v3-sync category",
		"v3-sync-untested: untested.yaml lists x.get as left by the sync",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("leftovers =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// -forbid-v3-sync fails with the list when anything is left, passes on a
// tree without leftovers, and a missing suite directory is no leftover.
func TestRealMain_ForbidV3Sync(t *testing.T) {
	root := t.TempDir()
	untested := filepath.Join(root, "untested.yaml")
	write := func(body string) {
		if err := os.WriteFile(untested, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	run := func() (int, string) {
		var out, errb bytes.Buffer
		o := options{root: root, untestedPath: untested, suite: filepath.Join(root, "suite"), forbidV3Sync: true, skips: []skipDeclaration{}}
		code := run(o, &out, &errb)
		return code, out.String() + errb.String()
	}
	write("untested:\n  - {id: x.get, reason: 'v3-sync: later'}\n")
	if code, out := run(); code != exitFindings || !strings.Contains(out, "v3-sync-untested: untested.yaml lists x.get") || !strings.Contains(out, "1 leftover(s)") {
		t.Fatalf("planted entry: code %d\n%s", code, out)
	}
	write("untested: []\n")
	if code, out := run(); code != exitOK || !strings.Contains(out, "0 leftover(s)") {
		t.Fatalf("clean tree: code %d\n%s", code, out)
	}
	// Through the flags, with the command's own declarations: they decide
	// (the sync's skips while there are any, none on main).
	want := exitOK
	for _, d := range skipDeclarations {
		if d.Category == skipCategoryV3Sync {
			want = exitFindings
		}
	}
	var stdout, stderr bytes.Buffer
	if code := realMain([]string{"-forbid-v3-sync", "-root", root, "-untested", untested, "-suite", filepath.Join(root, "suite")}, &stdout, &stderr); code != want {
		t.Fatalf("realMain -forbid-v3-sync alone: code %d, want %d\n%s%s", code, want, stdout.String(), stderr.String())
	}
}

// -forbid-v3-sync runs alone, and a suite file it cannot read is an error,
// not a pass.
func TestRealMain_ForbidV3Sync_AloneAndUnreadable(t *testing.T) {
	var stderr bytes.Buffer
	if code := realMain([]string{"-forbid-v3-sync", "-check"}, &bytes.Buffer{}, &stderr); code != exitUsage || !strings.Contains(stderr.String(), "runs alone") {
		t.Fatalf("with -check: code %d %s", code, stderr.String())
	}
	root := t.TempDir()
	suite := filepath.Join(root, "suite")
	if err := os.MkdirAll(filepath.Join(suite, "dir.go"), 0o750); err != nil {
		t.Fatal(err)
	}
	stderr.Reset()
	o := options{root: root, untestedPath: filepath.Join(root, "none.yaml"), suite: suite, forbidV3Sync: true, skips: []skipDeclaration{}}
	if code := run(o, &bytes.Buffer{}, &stderr); code != exitUsage || !strings.Contains(stderr.String(), "read ") {
		t.Fatalf("unreadable suite file: code %d %s", code, stderr.String())
	}
}

// Declarations given to the options replace the command's own: a planted
// v3-sync skip is a leftover even when the command's list has none.
func TestRealMain_ForbidV3Sync_GivenDeclarations(t *testing.T) {
	root := t.TempDir()
	untested := filepath.Join(root, "untested.yaml")
	if err := os.WriteFile(untested, []byte("untested: []\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	o := options{
		root: root, untestedPath: untested, suite: filepath.Join(root, "suite"), forbidV3Sync: true,
		skips: []skipDeclaration{{Test: "TestPlanted", Category: skipCategoryV3Sync}},
	}
	if code := run(o, &out, &errb); code != exitFindings || !strings.Contains(out.String(), "v3-sync-skip: skipDeclarations excuses TestPlanted") {
		t.Fatalf("code %d\n%s%s", code, out.String(), errb.String())
	}
}

// A suite path that is no glob pattern (an unclosed '[') is an error too.
func TestV3SyncLeftovers_BadSuitePath(t *testing.T) {
	if _, err := v3SyncLeftovers(filepath.Join(t.TempDir(), "a["), nil, nil); err == nil || !strings.Contains(err.Error(), "list ") {
		t.Fatalf("err = %v", err)
	}
}
