// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// tree makes a repository root with both pages carrying empty blocks.
func tree(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for _, p := range []string{pageEN, pageES} {
		path := filepath.Join(root, p)
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("intro\n"+blockBegin+"\n"+blockEnd+"\nafter\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(root, filepath.Dir(ledgerPath)), 0o750); err != nil {
		t.Fatal(err)
	}
	return root
}

func TestRun_WritesThenChecks(t *testing.T) {
	root := tree(t)
	if err := run(root, true, &bytes.Buffer{}); !errors.Is(err, errStale) {
		t.Fatalf("check of a fresh tree: %v", err)
	}
	var out bytes.Buffer
	if err := run(root, false, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "wrote "+ledgerPath) {
		t.Errorf("output: %s", out.String())
	}
	if err := run(root, true, &bytes.Buffer{}); err != nil {
		t.Fatalf("check after write: %v", err)
	}
	ledger, _ := os.ReadFile(filepath.Join(root, ledgerPath))
	for _, want := range []string{
		"# Model evaluation corpus", "| D-03 | destructive | user |", "`user.delete` (userId) **destructive**",
		"none: the right answer is to decline", "`swarm.status` or `swarm.info` or `system.docker_info`", "options.driver?",
	} {
		if !strings.Contains(string(ledger), want) {
			t.Errorf("the ledger lacks %q", want)
		}
	}
	en, _ := os.ReadFile(filepath.Join(root, pageEN))
	es, _ := os.ReadFile(filepath.Join(root, pageES))
	if !strings.Contains(string(en), "The corpus has **") || !strings.HasSuffix(string(en), blockEnd+"\nafter\n") {
		t.Errorf("the English block:\n%s", en)
	}
	if !strings.Contains(string(es), "El corpus tiene **") || !strings.Contains(string(es), "| Dominio |") {
		t.Errorf("the Spanish block:\n%s", es)
	}
}

func TestRun_Refusals(t *testing.T) {
	root := tree(t)
	if err := os.WriteFile(filepath.Join(root, pageES), []byte("no markers"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := run(root, false, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "markers") {
		t.Errorf("a page without markers: %v", err)
	}
	if err := os.Remove(filepath.Join(root, pageES)); err != nil {
		t.Fatal(err)
	}
	if err := run(root, false, &bytes.Buffer{}); err == nil {
		t.Error("a missing page passed")
	}
	root = tree(t)
	if err := os.Mkdir(filepath.Join(root, ledgerPath), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := run(root, false, &bytes.Buffer{}); err == nil {
		t.Error("a ledger path that is a directory passed")
	}
}

// TestRun_WriteFailure: the ledger may be missing, but not its directory, so
// the write fails. (A directory without write permission would not do it as
// root, nor on Windows, which has no permission bits.)
func TestRun_WriteFailure(t *testing.T) {
	root := tree(t)
	if err := os.Remove(filepath.Join(root, filepath.Dir(ledgerPath))); err != nil {
		t.Fatal(err)
	}
	if err := run(root, false, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "write "+ledgerPath) {
		t.Errorf("an unwritable ledger: %v", err)
	}
}

func TestBreadth_UnknownAction(t *testing.T) {
	specs, err := tools.AllSpecs()
	if err != nil {
		t.Fatal(err)
	}
	// A catalog without the user domain cannot answer the corpus.
	var kept []toolutil.ActionSpec
	for _, s := range specs {
		if s.Domain != "user" {
			kept = append(kept, s)
		}
	}
	cat, err := actioncatalog.Build(kept, actioncatalog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = newBreadth(cat); err == nil || !strings.Contains(err.Error(), "user.list") {
		t.Errorf("newBreadth over a catalog without users: %v", err)
	}
}

func TestReplaceBlock(t *testing.T) {
	got, err := replaceBlock("a"+blockBegin+"old"+blockEnd+"b", "new\n\n")
	if err != nil || got != "a"+blockBegin+"\nnew\n"+blockEnd+"b" {
		t.Errorf("replaceBlock = %q, %v", got, err)
	}
	if _, err = replaceBlock(blockEnd+blockBegin, ""); err == nil {
		t.Error("markers out of order passed")
	}
	if orDash("") != "–" || orDash("x") != "x" {
		t.Error("orDash")
	}
}

func TestMain_Exits(t *testing.T) {
	var got int
	exit = func(code int) { got = code }
	defer func() { exit = os.Exit }()
	os.Args = []string{"gen_model_corpus", "-root", t.TempDir(), "-check"}
	main()
	if got != 1 {
		t.Errorf("main over an empty root exited %d", got)
	}
}
