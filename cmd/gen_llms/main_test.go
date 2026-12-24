// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
)

const root = "../.."

func TestRun_Repository_IsCurrent(t *testing.T) {
	var out bytes.Buffer
	if err := run(root, true, &out); err != nil {
		t.Fatal(err)
	}
}

func TestRender_Catalog_SizeAndEveryDomain(t *testing.T) {
	cat, err := tools.BuildCatalog(actioncatalog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	b, err := render(root, cat, map[string]int{mediumFile: 1, fullFile: 2})
	if err != nil {
		t.Fatal(err)
	}
	text := string(b)
	if !strings.HasPrefix(text, "# arcane-mcp\n\n> ") {
		t.Error("llms.txt must open with the title and the blockquote summary (llmstxt.org)")
	}
	for _, domain := range cat.Domains() {
		if !strings.Contains(text, "- ["+domain+"](https://docs.jmrp.io/arcane-mcp/reference/tools/"+domain+"/)") {
			t.Errorf("no line for the domain %s", domain)
		}
	}
	for _, want := range []string{
		"lists no version, build it from source", "`git clone https://github.com/jmrplens/arcane-mcp`", "`make build`", "absolute path of `dist/arcane-mcp`",
		"ghcr.io/jmrplens/arcane-mcp:latest", "npx -y @jmrp.io/arcane-mcp", "PyPI and NuGet (.NET 10+ SDK): `jmrplens-arcane-mcp`",
		"Do not install that name while the Releases page is empty",
		"brew install jmrplens/tap/arcane-mcp", "winget install --id jmrplens.arcane-mcp -e", "llms-install.md",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("llms.txt lacks %q", want)
		}
	}
	// Until the first release the PyPI and NuGet name belongs to nobody, and a
	// command that fetches it would hand whoever takes it the reader's key.
	for _, refused := range []string{"uvx", "dnx", "pipx", "pip install", "dotnet tool"} {
		if strings.Contains(text, refused) {
			t.Errorf("llms.txt gives a %s command before the first release", refused)
		}
	}
}

// A link to a page the site does not have is refused, and a stale file is
// rewritten.
func TestRun_MissingPageAndStaleFile(t *testing.T) {
	dir := t.TempDir()
	var out bytes.Buffer
	if err := run(dir, true, &out); err == nil || !strings.Contains(err.Error(), "read VERSION") {
		t.Errorf("a tree without VERSION passed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "VERSION"), []byte("9.9.9\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := run(dir, true, &out); err == nil || !strings.Contains(err.Error(), "not a page of the site") {
		t.Errorf("a site without the linked pages passed: %v", err)
	}
	writePages(t, dir, linkedPages())
	if err := run(dir, true, &out); err == nil || !strings.Contains(err.Error(), "no reference page") {
		t.Errorf("a site without the domain pages passed: %v", err)
	}
	writePages(t, dir, referencePages(t))
	if staleErr := run(dir, true, &out); staleErr == nil || !strings.Contains(staleErr.Error(), "stale: llms.txt, llms-medium.txt, llms-full.txt (run go run ./cmd/gen_llms)") {
		t.Errorf("missing files passed the check: %v", staleErr)
	}
	if writeErr := run(dir, false, &out); writeErr != nil {
		t.Fatal(writeErr)
	}
	if checkErr := run(dir, true, &out); checkErr != nil {
		t.Errorf("after writing, the check fails: %v", checkErr)
	}
	if oldErr := os.WriteFile(filepath.Join(dir, mediumFile), []byte("old"), 0o600); oldErr != nil {
		t.Fatal(oldErr)
	}
	if staleErr := run(dir, true, &out); staleErr == nil || !strings.Contains(staleErr.Error(), "stale: llms-medium.txt (") {
		t.Errorf("a stale medium reference passed the check: %v", staleErr)
	}
	if !strings.Contains(out.String(), "llms.txt is current\n") || !strings.Contains(out.String(), "wrote llms-full.txt (") {
		t.Errorf("output:\n%s", out.String())
	}
}

// linkedPages are the site pages llms.txt links, as content files.
func linkedPages() []string {
	pages := make([]string, 0, len(docPages))
	for _, p := range docPages {
		pages = append(pages, strings.TrimSuffix(p.path, "/")+".md")
	}
	return pages
}

// referencePages are the repository's tool reference pages, as content
// files.
func referencePages(t *testing.T) []string {
	t.Helper()
	src, err := os.ReadDir(filepath.Join(root, "site", "src", "content", "docs", "reference", "tools"))
	if err != nil {
		t.Fatal(err)
	}
	pages := make([]string, 0, len(src))
	for _, e := range src {
		pages = append(pages, filepath.Join("reference", "tools", e.Name()))
	}
	return pages
}

// writePages writes each content file of pages, empty, under dir's site.
func writePages(t *testing.T, dir string, pages []string) {
	t.Helper()
	docs := filepath.Join(dir, "site", "src", "content", "docs")
	for _, page := range pages {
		path := filepath.Join(docs, page)
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// A file that cannot be written (a directory in its place) is named.
func TestRun_UnwritableFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "VERSION"), []byte("9.9.9\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	writePages(t, dir, append(linkedPages(), referencePages(t)...))
	if err := os.Mkdir(filepath.Join(dir, mediumFile), 0o750); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := run(dir, false, &out); err == nil || !strings.Contains(err.Error(), "write llms-medium.txt: ") {
		t.Errorf("an unwritable file: %v", err)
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
	if code := cli([]string{"-check", "-root", t.TempDir()}, &stdout, &stderr); code != 1 {
		t.Errorf("an empty root exited %d", code)
	}
	if code := cli([]string{"-check", "-root", root}, &stdout, &stderr); code != 0 {
		t.Errorf("the repository: exit %d, %s", code, stderr.String())
	}
}
