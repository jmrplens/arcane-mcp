// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

// Cases for conditions gobco reported as evaluated only one way, and for
// mutants gremlins reported as surviving (make coverage-conditions /
// coverage-mutants PKG=./cmd/gen_actions).

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRealMain_ExitCodes(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		want    int
		wantErr string
	}{
		{"current tree", []string{"-check", "-root", filepath.Join("..", "..")}, 0, ""},
		{"stale tree", []string{"-check", "-root", t.TempDir()}, 1, "gen_actions: stale generated files"},
		{"bad flag", []string{"-nope"}, 2, "flag provided but not defined: -nope"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var errb bytes.Buffer
			if got := realMain(tt.args, &errb); got != tt.want {
				t.Fatalf("realMain = %d, want %d\n%s", got, tt.want, errb.String())
			}
			if !strings.Contains(errb.String(), tt.wantErr) || (tt.wantErr == "" && errb.Len() != 0) {
				t.Fatalf("stderr = %q, want %q", errb.String(), tt.wantErr)
			}
		})
	}
}

func TestRealMain_WritesTree(t *testing.T) {
	root := t.TempDir()
	if got := realMain([]string{"-root", root}, &bytes.Buffer{}); got != 0 {
		t.Fatalf("write = %d", got)
	}
	if _, err := os.Stat(filepath.Join(root, toolsDir, "zz_generated_domains.go")); err != nil {
		t.Fatalf("index not written: %v", err)
	}
}

func TestRun_UnwritableIndex_ReturnsError(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, toolsDir, "zz_generated_domains.go"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := run(root, false); err == nil || !strings.Contains(err.Error(), "write "+filepath.Join(toolsDir, "zz_generated_domains.go")) {
		t.Fatalf("err = %v", err)
	}
}

func TestDestructiveVerb_EveryWord(t *testing.T) {
	tests := []struct {
		action string
		want   bool
	}{
		{"delete", true},
		{"remove", true},
		{"prune", true},
		{"kill", true},
		{"destroy", true},
		{"restore", true},
		{"purge", true},
		{"reset", true},
		{"wipe", true},
		{"cache_purge", true},
		{"remove_all", true},
		{"list", false},
		{"deleted_list", false},
		{"resets", false},
		{"", false},
	}
	for _, tt := range tests {
		if got := destructiveVerb(tt.action); got != tt.want {
			t.Errorf("destructiveVerb(%q) = %v, want %v", tt.action, got, tt.want)
		}
	}
}

func TestRender_InvalidNames_FormatError(t *testing.T) {
	if _, err := renderDomain("1bad", "x", nil); err == nil || !strings.Contains(err.Error(), "format:") {
		t.Fatalf("renderDomain err = %v", err)
	}
	if _, err := renderIndex([]string{"1bad"}); err == nil || !strings.Contains(err.Error(), "format domain index") {
		t.Fatalf("renderIndex err = %v", err)
	}
}
