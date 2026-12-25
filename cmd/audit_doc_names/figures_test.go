// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
)

// fixed are counts a test can write figures for.
var fixed = counts{
	kindActions:       {461},
	kindPodmanActions: {26},
	kindDomains:       {52},
	kindOperations:    {442},
	kindTools:         {2, 52, 461},
}

func TestScanFigures_EveryForm_HeldToTheCatalog(t *testing.T) {
	none := func(string, string) bool { return false }
	tests := []struct {
		name, source, line string
		want               []string // phrases found stale
	}{
		{"current figures", "README.md", "**461 actions in 52 domains**, 442 Arcane operations", nil},
		{"stale actions and domains", "README.md", "**460 actions in 51 domains**", []string{"460 actions", "51 domains"}},
		{"Spanish", "site/es/index.mdx", "460 acciones en 52 dominios, 2 herramientas", []string{"460 acciones"}},
		{"operation in parentheses", "README.md", "Every Arcane OpenAPI operation (441 in Arcane v2.17.1)", []string{"operation (441"}},
		{"operation before a document", "x.md", "every operation in Arcane v2.17.1's OpenAPI document (443) and", []string{"operation in Arcane v2.17.1's OpenAPI document (443"}},
		{"a quote or a backtick ends an operation phrase", "x.md", "`N operations`, \"one tool per action (461)\", operations \"x\" (12)", nil},
		{"operaciones", "x.md", "todas las operaciones de la API de Arcane (442 en la v2.17.1)", nil},
		{"Podman", "x.md", "26 Podman actions and 25 acciones de Podman", []string{"25 acciones de Podman"}},
		{"surface tools", "plugin.json", "a 2-tool surface, 52 meta-tools or 461 individual tools, 51 tools", []string{"51 tools"}},
		{"stale meta-tools", "plugin.json", "53 meta-tools or 460 individual tools, a 3-tool surface", []string{"460 individual tools", "53 meta-tools", "3-tool"}},
		{"per domain and per action", "x.mdx", "one tool per domain (52), one tool per action (460)", []string{"per action (460)"}},
		{"table cells", "x.md", "| `meta` | 51: one per domain | 461: una por acción |", []string{"51: one per domain"}},
		{"descriptions", "x.md", "puts ~53 descriptions in the context", []string{"53 descriptions"}},
		{"count on a page", "x.md", `    "count": 460,`, []string{`"count": 460`}},
		{"count in a listing", "server.json", `"count": 460`, nil},
		{"not figures", "x.md", "1 action, 10 para herramientas, 455 of 461 actions, 99999999999999999999 actions", nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var got []string
			for _, f := range scanFigures(text{source: tc.source, body: "intro\n" + tc.line}, fixed, none) {
				if f.line != 2 {
					t.Errorf("%s: line %d, want 2", f, f.line)
				}
				got = append(got, f.phrase)
			}
			if strings.Join(got, "|") != strings.Join(tc.want, "|") {
				t.Fatalf("found %q, want %q", got, tc.want)
			}
		})
	}
}

// TestScanFigures_ReleasedChangelog_IsHistory checks that the changelog is
// held to the catalog only above its first release, and other pages whole.
func TestScanFigures_ReleasedChangelog_IsHistory(t *testing.T) {
	body := "## Unreleased\n\n460 actions\n\n## v3.0.0 (2026-12-24)\n\n450 actions\n"
	for source, want := range map[string][]int{
		"site/src/content/docs/changelog.md":    {3},
		"site/src/content/docs/es/changelog.md": {3},
		"site/src/content/docs/testing.md":      {3, 7},
	} {
		var got []int
		for _, f := range scanFigures(text{source: source, body: body}, fixed, func(string, string) bool { return false }) {
			got = append(got, f.line)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: findings on lines %v, want %v", source, got, want)
		}
	}
	history := text{source: "site/src/content/docs/changelog.md", body: "## v3.0.0 (2026-12-24)\n\n450 actions\n"}
	if got := scanFigures(history, fixed, func(string, string) bool { return false }); len(got) != 0 {
		t.Errorf("a changelog that opens with a release: findings %v, want none", got)
	}
}

func TestFigureFinding_String_NamesTheCatalogFigure(t *testing.T) {
	f := figureFinding{source: "README.md", line: 3, phrase: "460 tools", kind: kindTools, want: []int{2, 52, 461}}
	if got, want := f.String(), `README.md:3: figure "460 tools": the catalog has 2 or 52 or 461 tools of a surface`; got != want {
		t.Fatalf("%s, want %s", got, want)
	}
}

func TestFigureAllowed_ScopedBySource(t *testing.T) {
	if !figureAllowed("site/src/content/docs/faq.md", "128 tools") {
		t.Error("an allowed figure in its source was refused")
	}
	if figureAllowed("README.md", "128 tools") || figureAllowed("site/src/content/docs/faq.md", "129 tools") {
		t.Error("a figure was allowed outside its sources or off the list")
	}
	figureAllowlist["7 tools"] = struct {
		reason  string
		sources []string
	}{"test", []string{"*"}}
	t.Cleanup(func() { delete(figureAllowlist, "7 tools") })
	if !figureAllowed("any.md", "7 tools") {
		t.Error(`"*" does not allow everywhere`)
	}
	for phrase, e := range figureAllowlist {
		if e.reason == "" || len(e.sources) == 0 {
			t.Errorf("figure allowlist entry %q needs a reason and sources", phrase)
		}
	}
}

func TestGenerated_MarkerNearTheTop(t *testing.T) {
	top := "---\ntitle: x\n---\n\n<!-- Generated by cmd/x. DO NOT EDIT -->\n"
	late := strings.Repeat("line\n", 15) + "<!-- Generated by cmd/x -->\n"
	if !generated(text{body: top}) || generated(text{body: late}) || generated(text{body: "short"}) {
		t.Fatal("generated reads the marker only in the first 15 lines")
	}
}

func TestCatalogCounts_RealCatalog(t *testing.T) {
	cat, err := tools.BuildCatalog(actioncatalog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	spec, err := parseSpec()
	if err != nil {
		t.Fatal(err)
	}
	c := catalogCounts(cat, spec)
	actions, domains := len(cat.Actions()), len(cat.Domains())
	if c[kindActions][0] != actions || c[kindDomains][0] != domains || !slices.Equal(c[kindTools], []int{2, domains, actions}) {
		t.Fatalf("counts %v: want %d actions, %d domains, tools 2/%d/%d", c, actions, domains, domains, actions)
	}
	if c[kindOperations][0] != len(spec.Operations()) || c[kindOperations][0] == 0 {
		t.Errorf("operations %v", c[kindOperations])
	}
	podman := 0
	for _, s := range cat.Actions() {
		if strings.HasPrefix(s.Domain, "podman") {
			podman++
		}
	}
	if c[kindPodmanActions][0] != podman || podman == 0 {
		t.Errorf("Podman actions %v, want %d", c[kindPodmanActions], podman)
	}
}

// TestRun_StaleFigures_Reported writes a repository whose page and listing
// carry figures the catalog does not hold, and a generated page that is left
// to its own check.
func TestRun_StaleFigures_Reported(t *testing.T) {
	dir := t.TempDir()
	site := filepath.Join(dir, "site", "src", "content", "docs", "es")
	if err := os.MkdirAll(site, 0o755); err != nil {
		t.Fatal(err)
	}
	cat, err := tools.BuildCatalog(actioncatalog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	for path, body := range map[string]string{
		filepath.Join(site, "index.mdx"):      fmt.Sprintf("**460 acciones en %d dominios**\n", len(cat.Domains())),
		filepath.Join(site, "generated.md"):   "<!-- Generated by cmd/x. DO NOT EDIT -->\n9 actions\n",
		filepath.Join(dir, "plugin.json"):     `{"description": "a 2-tool surface, 51 meta-tools"}` + "\n",
		filepath.Join(dir, "llms.txt"):        "9 actions\n",
		filepath.Join(dir, "README.md"):       fmt.Sprintf("%d actions\n", len(cat.Actions())),
		filepath.Join(dir, "lhm.plugin.json"): "{}\n",
	} {
		if err = os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var out bytes.Buffer
	n, err := run(dir, &out)
	if err != nil {
		t.Fatal(err)
	}
	want := "site/src/content/docs/es/index.mdx:1: figure \"460 acciones\": the catalog has "
	if n != 2 || !strings.Contains(out.String(), want) || !strings.Contains(out.String(), `plugin.json:1: figure "51 meta-tools"`) {
		t.Fatalf("%d findings:\n%s", n, out.String())
	}
}

func TestListingTexts_UnreadableListing_Error(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "server.json"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := listingTexts(dir); err == nil || !strings.Contains(err.Error(), "server.json") {
		t.Fatalf("a listing that cannot be read: %v", err)
	}
	if _, err := run(dir, &bytes.Buffer{}); err == nil {
		t.Fatal("run went on past an unreadable listing")
	}
}

func TestRun_SpecDoesNotParse_Error(t *testing.T) {
	old := openAPIDocument
	t.Cleanup(func() { openAPIDocument = old })
	openAPIDocument = []byte("{")
	if _, err := run(t.TempDir(), &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "OpenAPI") {
		t.Fatalf("run with a document that does not parse: %v", err)
	}
}
