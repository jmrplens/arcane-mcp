// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
)

func testNames(t *testing.T) names {
	t.Helper()
	cat, err := tools.BuildCatalog(actioncatalog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	return catalogNames(cat)
}

// TestScan_FindsUnknownNamesOnly covers what is an ID or a tool name and
// what is not.
func TestScan_FindsUnknownNamesOnly(t *testing.T) {
	n := testNames(t)
	body := strings.Join([]string{
		"Call `container.list`, then container.restrat on the result.",              // 1: one typo
		"Files: image.png, settings.json, internal/tools/container.go, project.yml", // 2: file names
		"Hosts: project.example.com and image.registry.io/x, container.*",           // 3: host names, wildcard
		"Not domains: e.g. os.Exit, foo.bar, toolutil.Dispatch",                     // 4
		"arcane://tools/volume.delete and arcane://tools/volume.nuke",               // 5: one unknown in a URI
		"Tools: `arcane_container_list`, arcane_find_action, arcane_contaner",       // 6: one typo
		"Patterns: arcane_<domain>, arcane_container_*, arcane_ prefix",             // 7
		"Not tools: ARCANE_URL, github.com/x/arcane_old, my-arcane_x",               // 8
	}, "\n")
	none := func(string, string) bool { return false }
	var got []string
	for _, f := range scan(text{source: "doc.md", body: body}, n, none) {
		got = append(got, f.String())
	}
	want := []string{
		`doc.md:1: unknown action ID "container.restrat"`,
		`doc.md:5: unknown action ID "volume.nuke"`,
		`doc.md:6: unknown tool name "arcane_contaner"`,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("findings:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// TestScan_ReferenceParameterRows reads, in a tool reference page's
// parameter table, only the actions a description names in backticks: the
// parameter's path (auth.token), its values (an event type) and the
// description's other dotted words (network.host) are fields and values.
// Outside such a row, and outside the reference, the same text is checked
// as before.
func TestScan_ReferenceParameterRows(t *testing.T) {
	n := testNames(t)
	body := strings.Join([]string{
		"| `auth.token` | string | no |  | Token, see `image.list`. |",                                       // 1: path skipped, known ID
		"| `network.mode` | string or integer | yes | `a`, `b` | such as network.host, from `image.nope`. |", // 2: one unknown in backticks
		"| `volume.size` | integer | sí | default `1` | Tamaño. |",                                           // 3: Spanish required mark
		"| `volume.oops` is not a parameter row |",                                                           // 4: no type: checked
		"Prose names network.host and `image.nope`.",                                                         // 5: prose: checked
		"| `auth.url` | stringy | no |  | not a type, checked |",                                             // 6
		"| `type` | string | no | `volume.gone`, `a\\|volume.pipe` | Kept: `volume.nope`. |",                 // 7: values skipped past an escaped pipe
		"| `x` | any | no | `volume.cell`",                                                                   // 8: no description cell
		"| `y` | any | no | `volume.tight`| Kept: `volume.nope`. |",                                          // 9: a values cell without a space before its pipe
	}, "\n")
	none := func(string, string) bool { return false }
	for _, tt := range []struct {
		source string
		want   []string
	}{
		{"site/src/content/docs/reference/tools/image.md", []string{
			`2: unknown action ID "image.nope"`, `4: unknown action ID "volume.oops"`, `5: unknown action ID "network.host"`,
			`5: unknown action ID "image.nope"`, `6: unknown action ID "auth.url"`, `7: unknown action ID "volume.nope"`,
			`9: unknown action ID "volume.nope"`,
		}},
		{"docs/other.md", []string{
			`1: unknown action ID "auth.token"`, `2: unknown action ID "network.mode"`, `2: unknown action ID "network.host"`,
			`2: unknown action ID "image.nope"`, `3: unknown action ID "volume.size"`, `4: unknown action ID "volume.oops"`,
			`5: unknown action ID "network.host"`, `5: unknown action ID "image.nope"`, `6: unknown action ID "auth.url"`,
			`7: unknown action ID "volume.gone"`, `7: unknown action ID "volume.pipe"`, `7: unknown action ID "volume.nope"`,
			`8: unknown action ID "volume.cell"`, `9: unknown action ID "volume.tight"`, `9: unknown action ID "volume.nope"`,
		}},
	} {
		var got []string
		for _, f := range scan(text{source: tt.source, body: body}, n, none) {
			got = append(got, strings.TrimPrefix(f.String(), tt.source+":"))
		}
		if strings.Join(got, "\n") != strings.Join(tt.want, "\n") {
			t.Errorf("%s findings:\n%s\nwant:\n%s", tt.source, strings.Join(got, "\n"), strings.Join(tt.want, "\n"))
		}
	}
}

func TestAllowed_ScopedBySource(t *testing.T) {
	if !allowed("usage activity.get", "activity.status") {
		t.Error("an allowed name in its source was refused")
	}
	if allowed("docs/other.md", "activity.status") {
		t.Error("an allowed name was accepted outside its sources")
	}
	if allowed("usage activity.get", "activity.other") {
		t.Error("a name not on the list was accepted")
	}
	allowlist["x.anywhere"] = struct {
		reason  string
		sources []string
	}{"test", []string{"*"}}
	t.Cleanup(func() { delete(allowlist, "x.anywhere") })
	if !allowed("any", "x.anywhere") {
		t.Error(`"*" does not allow everywhere`)
	}
	for name, e := range allowlist {
		if e.reason == "" || len(e.sources) == 0 {
			t.Errorf("allowlist entry %q needs a reason and sources", name)
		}
	}
}

// TestRun_Repository is the gate: the repository's prose and pages name
// only what the catalog serves.
func TestRun_Repository(t *testing.T) {
	var out bytes.Buffer
	n, err := run(filepath.Join("..", ".."), &out)
	if err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("%d unknown names:\n%s", n, out.String())
	}
}

// root writes a repository with one bad page and a docs file.
func root(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	site := filepath.Join(dir, "site", "src", "content", "docs", "es")
	if err := os.MkdirAll(site, 0o755); err != nil {
		t.Fatal(err)
	}
	data := filepath.Join(dir, "site", "src", "data", "home")
	for _, d := range []string{filepath.Join(dir, "docs"), data} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for path, body := range map[string]string{
		filepath.Join(site, "page.mdx"):    "Usa `container.borrar`.\n",
		filepath.Join(dir, "docs", "a.md"): "Use `container.list`.\n",
		filepath.Join(dir, "README.md"):    "arcane_image_pull\n",
		filepath.Join(site, "notes.txt"):   "container.ignored\n",
		filepath.Join(data, "es.ts"):       "// text\n\"usa <code>container.quitar</code>, una de 7 acciones\"\n",
		filepath.Join(data, "stats.json"):  "container.ignored\n",
	} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestCLI_ExitCodes(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := cli([]string{"-root", root(t)}, &stdout, &stderr); code != 1 {
		t.Fatalf("bad page: exit %d, want 1", code)
	}
	if !strings.Contains(stdout.String(), `site/src/content/docs/es/page.mdx:1: unknown action ID "container.borrar"`) ||
		!strings.Contains(stdout.String(), `site/src/data/home/es.ts:2: unknown action ID "container.quitar"`) ||
		!strings.Contains(stdout.String(), `site/src/data/home/es.ts:2: figure "7 acciones"`) ||
		strings.Contains(stdout.String(), "ignored") || !strings.Contains(stderr.String(), "allowlist.go") {
		t.Fatalf("stdout:\n%s\nstderr:\n%s", stdout.String(), stderr.String())
	}
	empty := t.TempDir()
	if code := cli([]string{"-root", empty}, io.Discard, io.Discard); code != 0 {
		t.Errorf("a root with no documents: exit %d, want 0 (served prose is clean)", code)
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
	os.Args = []string{"audit_doc_names", "-root", root(t)}
	main()
	if got != 1 {
		t.Errorf("main exit %d, want 1", got)
	}
}
