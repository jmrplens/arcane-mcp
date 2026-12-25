// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/inventory"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

const repoRoot = "../.."

const goodRecord = `{"run":{"date":"2026-01-02","arcaneVersion":"v9.9.9"},"summary":{"actions":7,"statuses":{"covered":5,"partial":2}}}`

// tree is a repository root holding an e2e record and the directory the
// file is written into.
func tree(t *testing.T, record string) string {
	t.Helper()
	root := t.TempDir()
	for _, dir := range []string{filepath.Dir(outFile), filepath.Dir(recordFile)} {
		if err := os.MkdirAll(filepath.Join(root, filepath.FromSlash(dir)), 0o750); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(recordFile)), []byte(record), 0o600); err != nil {
		t.Fatal(err)
	}
	return root
}

func TestCLI_Repository_IsCurrent(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := cli([]string{"-check", "-root", repoRoot}, &stdout, &stderr); code != 0 || !strings.Contains(stdout.String(), "stats.json is current") {
		t.Fatalf("exit %d: %s%s", code, stdout.String(), stderr.String())
	}
}

// The committed figures agree with each other and with the catalog: what a
// reader can add up on the page does add up.
func TestCollect_Repository_FiguresAddUp(t *testing.T) {
	inv, err := inventory.Load()
	if err != nil {
		t.Fatal(err)
	}
	cat, err := tools.BuildCatalog(actioncatalog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	s, err := collect(context.Background(), cat, inv)
	if err != nil {
		t.Fatal(err)
	}
	if got := s.Kinds.Read + s.Kinds.Write + s.Kinds.Destructive; got != s.Actions || s.Kinds.Read == 0 || s.Kinds.Write == 0 || s.Kinds.Destructive == 0 {
		t.Errorf("kinds %+v add up to %d, want %d actions", s.Kinds, got, s.Actions)
	}
	if s.Tools != (perSurface{Dynamic: 2, Meta: s.Domains, Individual: s.Actions}) {
		t.Errorf("tools %+v for %d domains and %d actions", s.Tools, s.Domains, s.Actions)
	}
	if s.Tokens.Dynamic < 100 || s.Tokens.Meta < 10*s.Tokens.Dynamic || s.Tokens.Individual < 5*s.Tokens.Meta {
		t.Errorf("tokens %+v", s.Tokens)
	}
	extra := 0
	for _, r := range inv.Extra {
		if _, allowed := inv.Allow[r.ID]; !allowed {
			extra++
		}
	}
	if s.Routes.Extra != extra || s.Routes.Operations+s.Routes.Extra < s.Actions {
		t.Errorf("routes %+v, want %d extra and at least one route per action (%d)", s.Routes, extra, s.Actions)
	}
	if s.Prompts == 0 || s.Resources == 0 || !strings.HasPrefix(s.Arcane, "v") || strings.TrimSpace(s.Arcane) != s.Arcane {
		t.Errorf("prompts %d, resources %d, Arcane %q", s.Prompts, s.Resources, s.Arcane)
	}
}

// Each action is one kind, a destructive one never counted as a write too.
func TestCollect_Kinds(t *testing.T) {
	spec := func(name string, mutating, destructive bool) toolutil.ActionSpec {
		return toolutil.ActionSpec{
			ID: "x." + name, Domain: "x", Action: name, OperationID: "op-" + name, Title: name, Description: name,
			Mutating: mutating, Destructive: destructive, InputSchema: map[string]any{"type": "object"},
			OutputSchema: toolutil.AnswerOutputSchema(),
			Handler: func(context.Context, *toolutil.Deps, *toolutil.ActionSpec, map[string]any) (*toolutil.Result, error) {
				return &toolutil.Result{}, nil
			},
		}
	}
	cat, err := actioncatalog.Build([]toolutil.ActionSpec{
		spec("get", false, false), spec("list", false, false), spec("find", false, false),
		spec("create", true, false), spec("update", true, false), spec("delete", true, true),
	}, actioncatalog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	inv, err := inventory.Load()
	if err != nil {
		t.Fatal(err)
	}
	s, err := collect(context.Background(), cat, inv)
	if err != nil {
		t.Fatal(err)
	}
	if s.Kinds != (kinds{Read: 3, Write: 2, Destructive: 1}) || s.Actions != 6 || s.Domains != 1 {
		t.Errorf("collected %+v", s)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err = collect(ctx, cat, inv); err == nil || !strings.HasPrefix(err.Error(), "dynamic: ") {
		t.Errorf("cancelled context: %v", err)
	}
}

func TestRoundTokens(t *testing.T) {
	for n, want := range map[int]int{
		0: 0, 24: 0, 25: 50, 911: 900, 925: 950, 999: 1000, 1000: 1000, 1049: 1000, 1050: 1100, 9949: 9900,
		9950: 10000, 10000: 10000, 10050: 10000, 10499: 10000, 10500: 11000, 39830: 40000, 99999: 100000, 638489: 640000,
	} {
		if got := roundTokens(n); got != want {
			t.Errorf("roundTokens(%d) = %d, want %d", n, got, want)
		}
	}
}

// The check fails on a missing and on an edited file and passes on the one
// it wrote, which carries the record's figures.
func TestRun_WritesWhatItChecks(t *testing.T) {
	root := tree(t, goodRecord)
	ctx := context.Background()
	if err := run(ctx, root, true, io.Discard); err == nil || !strings.Contains(err.Error(), "stats.json is stale (run make gen-site-stats)") {
		t.Errorf("a missing file passed the check: %v", err)
	}
	var out bytes.Buffer
	if err := run(ctx, root, false, &out); err != nil || !strings.Contains(out.String(), "wrote "+outFile) {
		t.Fatalf("write: %v, %q", err, out.String())
	}
	if err := run(ctx, root, true, io.Discard); err != nil {
		t.Errorf("after writing, the check fails: %v", err)
	}
	path := filepath.Join(root, filepath.FromSlash(outFile))
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var s stats
	if err = json.Unmarshal(data, &s); err != nil {
		t.Fatal(err)
	}
	if s.E2E != (e2e{Arcane: "v9.9.9", Date: "2026-01-02", Actions: 7, Covered: 5}) || !bytes.HasSuffix(data, []byte("}\n")) {
		t.Errorf("e2e figures %+v in:\n%s", s.E2E, data)
	}
	if err = os.WriteFile(path, bytes.Replace(data, []byte(`"covered": 5`), []byte(`"covered": 6`), 1), 0o600); err != nil {
		t.Fatal(err)
	}
	if code := cli([]string{"-check", "-root", root}, io.Discard, io.Discard); code != 1 {
		t.Errorf("an edited file: exit %d, want 1", code)
	}
}

// A record that is missing, does not parse or has lost a figure stops the
// generator instead of publishing a zero.
func TestReadRecord_Refusals(t *testing.T) {
	if _, err := readRecord(t.TempDir()); err == nil || !strings.Contains(err.Error(), "read the e2e record") {
		t.Errorf("no record: %v", err)
	}
	for name, record := range map[string]string{
		"not JSON":   "{",
		"no date":    strings.Replace(goodRecord, "2026-01-02", "", 1),
		"no release": strings.Replace(goodRecord, "v9.9.9", "", 1),
		"no actions": strings.Replace(goodRecord, `"actions":7`, `"actions":0`, 1),
		"no covered": strings.Replace(goodRecord, `"covered":5`, `"asserted":5`, 1),
	} {
		root := tree(t, record)
		if err := run(context.Background(), root, false, io.Discard); err == nil || !strings.HasPrefix(err.Error(), recordFile) {
			t.Errorf("%s: %v", name, err)
		}
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(outFile))); err == nil {
			t.Errorf("%s: the file was written", name)
		}
	}
}

func TestCLI_ExitCodes(t *testing.T) {
	if code := cli([]string{"-h"}, io.Discard, io.Discard); code != 0 {
		t.Errorf("-h: exit %d", code)
	}
	if code := cli([]string{"-nope"}, io.Discard, io.Discard); code != 2 {
		t.Errorf("bad flag: exit %d", code)
	}
	// The file cannot be written where its directory is missing.
	root := tree(t, goodRecord)
	if err := os.Remove(filepath.Join(root, filepath.FromSlash(filepath.Dir(outFile)))); err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	if code := cli([]string{"-root", root}, io.Discard, &stderr); code != 1 || !strings.Contains(stderr.String(), "gen_site_stats: write "+outFile) {
		t.Errorf("no directory: exit %d, stderr %q", code, stderr.String())
	}
}
