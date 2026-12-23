// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// committed reads the repository's manifest.
func committed(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", manifestFile))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestRun_Repository_IsCurrent(t *testing.T) {
	var out bytes.Buffer
	if err := run(context.Background(), filepath.Join("..", ".."), true, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "is current (2 tools,") {
		t.Errorf("output %q", out.String())
	}
}

func TestRun_StaleArrays_RewrittenThenCurrent(t *testing.T) {
	var m map[string]any
	if err := json.Unmarshal(committed(t), &m); err != nil {
		t.Fatal(err)
	}
	m["tools"] = []any{}
	stale, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if writeErr := os.WriteFile(filepath.Join(dir, manifestFile), stale, 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	var out bytes.Buffer
	if checkErr := run(context.Background(), dir, true, &out); checkErr == nil || !strings.Contains(checkErr.Error(), "stale") {
		t.Fatalf("a stale manifest passed the check: %v", checkErr)
	}
	if writeErr := run(context.Background(), dir, false, &out); writeErr != nil {
		t.Fatal(writeErr)
	}
	got, err := os.ReadFile(filepath.Join(dir, manifestFile))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, committed(t)) {
		t.Error("regenerating a stale copy does not give the committed manifest")
	}
}

func TestGenerate_BadManifests_Refused(t *testing.T) {
	good := string(committed(t))
	cases := map[string]struct{ doc, want string }{
		"unknown field":  {strings.Replace(good, `"identifier"`, `"slug"`, 1), "unknown field"},
		"trailing value": {good + "{}", "content after"},
		"no version":     {`{"identifier":"x","name":"y","version":" "}`, "lacks version"},
		"stale size":     {strings.Replace(good, "actions in", "things in", 1), "catalog's size"},
		"not json":       {"[", "parse"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if _, _, err := generate(context.Background(), []byte(c.doc)); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("err %v, want %q", err, c.want)
			}
		})
	}
}

func TestRun_BadManifest_NothingWritten(t *testing.T) {
	dir := t.TempDir()
	bad := []byte(`{"identifier":"x","name":"y"}`)
	if err := os.WriteFile(filepath.Join(dir, manifestFile), bad, 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := run(context.Background(), dir, false, &out); err == nil || !strings.Contains(err.Error(), "lacks version") {
		t.Fatalf("run = %v", err)
	}
	got, err := os.ReadFile(filepath.Join(dir, manifestFile))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, bad) || out.Len() != 0 {
		t.Errorf("a refused manifest was rewritten to %q, output %q", got, out.String())
	}
}

func TestGenerate_CancelledContext_ReportsTheConnection(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := generate(ctx, committed(t)); err == nil || !strings.Contains(err.Error(), "connect the") {
		t.Fatalf("generate on a cancelled context = %v", err)
	}
}

func TestCLI_Flags_ExitCodes(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := cli([]string{"-h"}, &stdout, &stderr); code != 0 {
		t.Errorf("-h exited %d", code)
	}
	if code := cli([]string{"-bogus"}, &stdout, &stderr); code != 2 {
		t.Errorf("an unknown flag exited %d", code)
	}
	if code := cli([]string{"-root", t.TempDir()}, &stdout, &stderr); code != 1 || !strings.Contains(stderr.String(), manifestFile) {
		t.Errorf("a root without the manifest exited %d: %s", code, stderr.String())
	}
	if code := cli([]string{"-check", "-root", filepath.Join("..", "..")}, &stdout, &stderr); code != 0 {
		t.Errorf("the repository's manifest: exit %d, %s", code, stderr.String())
	}
}
