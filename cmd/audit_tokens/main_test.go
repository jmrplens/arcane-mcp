// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
	"github.com/jmrplens/arcane-mcp/v3/internal/wiring"
)

func TestParseNumber(t *testing.T) {
	for in, want := range map[string]float64{
		"750": 750, "18 000": 18000, "18,000": 18000, "18.000": 18000, "1.5": 1.5, "1,8": 1.8,
		"18\u00a0000": 18000, "1 234 567": 1234567, "x": 0,
	} {
		if got := parseNumber(in); got != want {
			t.Errorf("parseNumber(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestClaimsIn(t *testing.T) {
	body := strings.Join([]string{
		"| `dynamic` (default) | — | 2: `arcane_find_action`, `arcane_execute_action` | ~750 tokens | Any client |",
		"What each surface costs: dynamic **1.8 KB (~400 tokens)**, meta **66 KB (~15 k tokens)**, individual **490 KB (~102 k tokens)**.",
		"Lo que cuesta: dynamic **1,8 KB (~400 tokens)**, meta **66 KB (~18 000 tokens)**.",
		"- **`individual` (434 tools, unos 94 k tokens)** exceeds VS Code's limit.",
		"A client that sends 10 wrong tokens gets 429.",
		"The individual surface grows from 921 KB to 1.74 MB.",
		"Billing: 2 tokens per call, before any surface is named.",
	}, "\n")
	got := claimsIn("doc.md", body)
	var lines []string
	for _, c := range got {
		lines = append(lines, fmt.Sprintf("%d %s %s %g", c.Line, c.Surface, c.Unit, c.Value))
	}
	want := []string{
		"1 dynamic tokens 750",
		"2 dynamic tokens 400", "2 meta tokens 15000", "2 individual tokens 102000",
		"2 dynamic bytes 1800", "2 meta bytes 66000", "2 individual bytes 490000",
		"3 dynamic tokens 400", "3 meta tokens 18000", "3 dynamic bytes 1800", "3 meta bytes 66000",
		"4 individual tokens 94000",
	}
	if strings.Join(lines, "\n") != strings.Join(want, "\n") {
		t.Fatalf("claims:\n%s\nwant:\n%s", strings.Join(lines, "\n"), strings.Join(want, "\n"))
	}
	if mb := claimsIn("x.md", "dynamic costs 1.5 MB (~400 tokens)"); len(mb) != 2 || mb[1].Value != 1.5e6 {
		t.Fatalf("MB figure: %+v", mb)
	}
}

// The page that gives each surface's size names its token figures instead of
// typing them, and its sizes are checked all the same, in both languages.
func TestClaimsIn_SizesBesideNamedTokenFigures(t *testing.T) {
	got := claimsIn("doc.md", "meta **175 KB (~%%tokens.meta%% tokens)**\nmeta grows from 121 KB\nmeta has %%tools.meta%% tools in 5 KB")
	if len(got) != 1 || got[0].Line != 1 || got[0].Unit != "bytes" || got[0].Value != 175000 {
		t.Errorf("claims: %+v, want the 175 KB of line 1 only", got)
	}
	for _, page := range []string{"tool-surfaces.md", "es/tool-surfaces.md"} {
		data, err := os.ReadFile(filepath.Join("..", "..", "site", "src", "content", "docs", filepath.FromSlash(page)))
		if err != nil {
			t.Fatal(err)
		}
		sizes := map[string]int{}
		for _, c := range claimsIn(page, string(data)) {
			if c.Unit == "bytes" {
				sizes[c.Surface]++
			}
		}
		for _, surface := range surfaces {
			if sizes[surface] == 0 {
				t.Errorf("%s: the size of the %s surface is not checked (found %v)", page, surface, sizes)
			}
		}
	}
}

func TestRounding(t *testing.T) {
	for n, want := range map[int]string{379: "~400 tokens", 999: "~1000 tokens", 1000: "~1.0 k tokens", 1234: "~1.2 k tokens", 9999: "~10.0 k tokens", 10000: "~10 k tokens", 15389: "~15 k tokens"} {
		if got := roundTokens(n); got != want {
			t.Errorf("roundTokens(%d) = %q, want %q", n, got, want)
		}
	}
	for n, want := range map[int]string{1834: "1.8 KB", 9999: "10.0 KB", 10000: "10 KB", 65971: "66 KB"} {
		if got := roundBytes(n); got != want {
			t.Errorf("roundBytes(%d) = %q, want %q", n, got, want)
		}
	}
	m := measurement{Tokens: 1000, ModelBytes: 2000}
	if _, ok := verdict(claim{Unit: "tokens", Value: 1100}, m, 0.15); !ok {
		t.Error("10% off is within 15%")
	}
	if _, ok := verdict(claim{Unit: "tokens", Value: 1150}, m, 0.15); !ok {
		t.Error("exactly 15% off is within 15%")
	}
	if _, ok := verdict(claim{Unit: "bytes", Value: 3000}, m, 0.15); ok {
		t.Error("50% off passed")
	}
	if _, ok := verdict(claim{Unit: "tokens", Value: 1}, measurement{}, 0.15); ok {
		t.Error("a claim against no measurement passed")
	}
}

// docRoot is a repository root whose only document quotes the given line.
func docRoot(t *testing.T, line string) string {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, "site", "src", "content", "docs", "reference", "tools")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	// The generated tool reference is skipped even when it quotes figures.
	if err := os.WriteFile(filepath.Join(dir, "x.md"), []byte("dynamic ~1 tokens\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "README.md"), []byte(line+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return root
}

// TestRun_ChecksTheQuotedFigures measures the real catalog once and checks
// a document quoting those figures (passes) and a stale one (fails, named).
func TestRun_ChecksTheQuotedFigures(t *testing.T) {
	ctx := context.Background()
	var table bytes.Buffer
	if _, err := run(ctx, t.TempDir(), false, defaultTolerance, &table); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(table.String(), "| individual | 536 |") {
		t.Fatalf("table:\n%s", table.String())
	}
	cat, err := wiring.BuildCatalog(wiring.Options{})
	if err != nil {
		t.Fatal(err)
	}
	dyn, err := measure(ctx, cat, "dynamic")
	if err != nil {
		t.Fatal(err)
	}
	fresh := docRoot(t, fmt.Sprintf("dynamic **%s (%s)**", roundBytes(dyn.ModelBytes), roundTokens(dyn.Tokens)))
	if drift, runErr := run(ctx, fresh, true, defaultTolerance, io.Discard); runErr != nil || drift != 0 {
		t.Fatalf("fresh figures: drift %d, %v", drift, runErr)
	}
	stale := docRoot(t, "| `dynamic` | ~9 k tokens |")
	var out bytes.Buffer
	if drift, _ := run(ctx, stale, true, defaultTolerance, &out); drift != 1 || !strings.Contains(out.String(), `README.md:1: dynamic quotes "9 k tokens"`) {
		t.Fatalf("stale figure: drift %d\n%s", drift, out.String())
	}
}

// A stale size fails the check also when its token figure is only named.
func TestRun_StaleSizeBesideANamedTokenFigure(t *testing.T) {
	var out bytes.Buffer
	drift, err := run(context.Background(), docRoot(t, "dynamic **99 KB (~%%tokens.dynamic%% tokens)**"), true, defaultTolerance, &out)
	if err != nil || drift != 1 || !strings.Contains(out.String(), `README.md:1: dynamic quotes "99 KB"`) {
		t.Fatalf("drift %d, %v\n%s", drift, err, out.String())
	}
}

func TestCLI_ExitCodes(t *testing.T) {
	stale := docRoot(t, "meta ~1 tokens")
	if code := cli([]string{"-root", stale}, io.Discard, io.Discard); code != 1 {
		t.Errorf("stale: exit %d, want 1", code)
	}
	if code := cli([]string{"-root", stale, "-check=false"}, io.Discard, io.Discard); code != 0 {
		t.Errorf("-check=false: exit %d, want 0", code)
	}
	if code := cli([]string{"-h"}, io.Discard, io.Discard); code != 0 {
		t.Errorf("-h: exit %d", code)
	}
	if code := cli([]string{"-nope"}, io.Discard, io.Discard); code != 2 {
		t.Errorf("bad flag: exit %d", code)
	}
	old, oldArgs := exit, os.Args
	t.Cleanup(func() { exit, os.Args = old, oldArgs })
	got := -1
	exit = func(c int) { got = c }
	os.Args = []string{"audit_tokens", "-root", stale}
	main()
	if got != 1 {
		t.Errorf("main exit %d, want 1", got)
	}
}

func TestMeasure_Failures_NameTheSurface(t *testing.T) {
	cat, err := actioncatalog.Build(nil, actioncatalog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = measure(context.Background(), cat, "carrier-pigeon"); err == nil || !strings.HasPrefix(err.Error(), "carrier-pigeon: ") {
		t.Errorf("unknown surface: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err = measure(ctx, cat, "meta"); err == nil || !strings.HasPrefix(err.Error(), "meta: client: ") {
		t.Errorf("cancelled context: %v", err)
	}
	if _, err = run(ctx, t.TempDir(), false, defaultTolerance, io.Discard); err == nil || !strings.Contains(err.Error(), "dynamic: client: ") {
		t.Errorf("run on a cancelled context: %v", err)
	}
}

// A document that cannot be read stops the check with exit 1 and names it.
func TestCLI_UnreadableDocument_ExitsOne(t *testing.T) {
	root := docRoot(t, "nothing quoted")
	if err := os.MkdirAll(filepath.Join(root, "docs", "folder.md"), 0o700); err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	if code := cli([]string{"-root", root}, io.Discard, &stderr); code != 1 || !strings.Contains(stderr.String(), "folder.md") {
		t.Errorf("exit %d, stderr %q", code, stderr.String())
	}
}

// The model bytes count every tool's output schema, as gitlab-mcp-server
// counts the whole tool (D59): an individual tool whose output schema
// carries a long description weighs that much more.
func TestMeasure_CountsOutputSchemas(t *testing.T) {
	marker := strings.Repeat("y", 4000)
	cat, err := actioncatalog.Build([]toolutil.ActionSpec{{
		ID: "x.get", Domain: "x", Action: "get", OperationID: "op-get", Title: "Get x", Description: "Get x",
		InputSchema: map[string]any{"type": "object"},
		Handler: func(context.Context, *toolutil.Deps, *toolutil.ActionSpec, map[string]any) (*toolutil.Result, error) {
			return &toolutil.Result{}, nil
		},
		OutputSchema: toolutil.OutputObject(marker, nil),
	}}, actioncatalog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	m, err := measure(context.Background(), cat, "individual")
	if err != nil {
		t.Fatal(err)
	}
	if m.Tools != 1 || m.ModelBytes < len(marker) {
		t.Fatalf("individual: %d tools, %d model bytes: the output schema is not counted", m.Tools, m.ModelBytes)
	}
}

// documents reads README.md, docs/*.md and every Markdown page of the site
// (.md and .mdx, the reference pages and their other directories included)
// but the generated tool reference; a site without pages is no error.
func TestRun_ReadsEverySitePage(t *testing.T) {
	root := docRoot(t, "nothing quoted")
	pages := filepath.Join(root, "site", "src", "content", "docs")
	for name, body := range map[string]string{
		"faq.md":                  "meta ~1 tokens\n",
		"install/clients.mdx":     "individual ~2 tokens\n",
		"reference/schemas.md":    "dynamic ~3 tokens\n",
		"reference/guides/c.md":   "meta ~7 tokens\n",
		"reference/tools/a.md":    "dynamic ~4 tokens\n",
		"notes.txt":               "dynamic ~5 tokens\n",
		"es/reference/tools/b.md": "dynamic ~6 tokens\n",
	} {
		path := filepath.Join(pages, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var out bytes.Buffer
	drift, err := run(context.Background(), root, true, defaultTolerance, &out)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`site/src/content/docs/faq.md:1: meta quotes "1 tokens"`,
		`site/src/content/docs/install/clients.mdx:1: individual quotes "2 tokens"`,
		`site/src/content/docs/reference/schemas.md:1: dynamic quotes "3 tokens"`,
		`site/src/content/docs/reference/guides/c.md:1: meta quotes "7 tokens"`,
		"(more than 15% apart)",
		"\n4 figure(s) checked, 4 out of tolerance",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out.String())
		}
	}
	if drift != 4 {
		t.Errorf("drift %d, want 4:\n%s", drift, out.String())
	}
	if paths, docErr := documents(t.TempDir()); docErr != nil || len(paths) != 0 {
		t.Errorf("a root without a site: %v, %v", paths, docErr)
	}
}
