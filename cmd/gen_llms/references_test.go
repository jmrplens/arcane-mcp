// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"io/fs"
	"os"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// The committed references hold every action, the written overviews with
// absolute links, the dynamic tools, resources and prompts, and the full
// one each action's schemas; llms.txt links both with their sizes.
func TestReferences_Committed(t *testing.T) {
	cat, err := tools.BuildCatalog(actioncatalog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	read := func(name string) string {
		b, readErr := os.ReadFile(root + "/" + name)
		if readErr != nil {
			t.Fatal(readErr)
		}
		return string(b)
	}
	medium, full, index := read(mediumFile), read(fullFile), read(outFile)
	for _, s := range cat.Actions() {
		if !strings.Contains(medium, "\n- `"+s.ID+"` (") {
			t.Errorf("medium lacks %s", s.ID)
		}
		if !strings.Contains(full, "\n#### "+s.ID+"\n") {
			t.Errorf("full lacks %s", s.ID)
		}
	}
	for _, want := range []string{
		"# arcane-mcp: medium reference\n\n> Version ", "### arcane_find_action\n", "## Resources\n", "`arcane://tools/{id}`: ", "## Prompts\n",
		"- `diagnose_container`(containerId*, environmentId, symptom): ",
		"see [Projects](https://docs.jmrp.io/arcane-mcp/reference/tools/project/)",
		"- `container.delete` (writes, idempotent, destructive): ",
		"\nA destructive action runs only once confirmed: `confirm: true` at the top level of `arcane_execute_action`",
	} {
		if !strings.Contains(medium, want) {
			t.Errorf("medium lacks %q", want)
		}
	}
	if strings.Contains(medium, "Input schema:") || strings.Contains(medium, "](/arcane-mcp/") {
		t.Error("medium carries schemas or a relative link")
	}
	for _, want := range []string{"\nInput schema: `{", "\nOutput schema: `{", "- Behavior: read-only, idempotent\n", "- Tools: `arcane_execute_action` with `\"action\": \"container.list\"`, `arcane_container` with `\"action\": \"list\"`, `arcane_container_list`\n"} {
		if !strings.Contains(full, want) {
			t.Errorf("full lacks %q", want)
		}
	}
	if !strings.Contains(index, "(https://docs.jmrp.io/arcane-mcp/llms-medium.txt)") || !strings.Contains(index, "(https://docs.jmrp.io/arcane-mcp/llms-full.txt)") {
		t.Error("llms.txt does not link the references")
	}
}

func TestHelpers(t *testing.T) {
	for _, c := range []struct {
		n    int
		want string
	}{{499, "about 0 KB"}, {500, "about 1 KB"}, {999_999, "about 1000 KB"}, {1_000_000, "about 1.0 MB"}, {2_349_999, "about 2.3 MB"}, {2_350_000, "about 2.4 MB"}} {
		if got := kb(c.n); got != c.want {
			t.Errorf("kb(%d) = %q, want %q", c.n, got, c.want)
		}
	}
	for _, c := range []struct{ in, want string }{{"", ""}, {" a  b ", "a b."}, {"a.", "a."}, {"a?", "a?"}, {"a!", "a!"}} {
		if got := sentence(c.in); got != c.want {
			t.Errorf("sentence(%q) = %q, want %q", c.in, got, c.want)
		}
	}
	for _, c := range []struct{ in, want string }{
		{"a\nb\n", ""}, {"ok\n\x7f", "x line 2 holds the byte 0x7f"}, {"\x1f", "x line 1 holds the byte 0x1f"}, {"~ ", ""}, {"\xc3\xa9", "x line 1 holds the byte 0xc3"},
	} {
		if got := asciiProblem("x", c.in); !strings.HasPrefix(got, c.want) || (c.want == "") != (got == "") {
			t.Errorf("asciiProblem(%q) = %q, want %q", c.in, got, c.want)
		}
	}
	for _, c := range []struct {
		n    map[string]any
		want string
	}{
		{map[string]any{"type": "integer"}, "integer"},
		{map[string]any{"type": []any{"null", "string", 3}}, "string"},
		{map[string]any{"properties": map[string]any{}}, "object"},
		{map[string]any{}, "any"},
	} {
		if got := schemaType(c.n); got != c.want {
			t.Errorf("schemaType(%v) = %q, want %q", c.n, got, c.want)
		}
	}
}

// behavior, paramNames and paramFacts word an action and its parameters.
func TestActionWords(t *testing.T) {
	s := &toolutil.ActionSpec{
		Mutating: true, Destructive: true,
		DestructiveWhen: []toolutil.DestructiveCondition{{Param: "force", Values: []any{true}}},
		InputSchema: map[string]any{"type": "object", "required": []any{"id"}, "properties": map[string]any{
			"id":    map[string]any{"type": "string"},
			"force": map[string]any{"type": "boolean", "default": false},
			"mode":  map[string]any{"type": "string", "enum": []any{"a", "b"}, "default": nil},
			"cfg":   map[string]any{"type": "object", "properties": map[string]any{"x": map[string]any{"type": "integer", "description": "X."}}},
		}},
	}
	if got := behavior(s); got != "writes, not idempotent, destructive when force is true" {
		t.Errorf("behavior = %q", got)
	}
	if got := behavior(&toolutil.ActionSpec{Mutating: true, Destructive: true, Idempotent: true}); got != "writes, idempotent, destructive" {
		t.Errorf("behavior = %q", got)
	}
	if got := paramNames(s); got != "cfg, force, id*, mode" {
		t.Errorf("paramNames = %q", got)
	}
	facts := map[string]string{}
	for _, p := range toolutil.SchemaParams(s.InputSchema) {
		facts[p.Path] = paramFacts(p)
	}
	want := map[string]string{"cfg": "object", "cfg.x": "integer", "force": "boolean, default false", "id": "string, required", "mode": `string, one of ["a","b"]`}
	for k, v := range want {
		if facts[k] != v {
			t.Errorf("paramFacts(%s) = %q, want %q", k, facts[k], v)
		}
	}
}

// asciiOnly names the first file that is not printable ASCII, and passes
// files that are.
func TestASCIIOnly(t *testing.T) {
	ok := generated{"a.txt", []byte("plain\n")}
	if err := asciiOnly([]generated{ok, ok}); err != nil {
		t.Errorf("ASCII files: %v", err)
	}
	err := asciiOnly([]generated{ok, {"b.txt", []byte("caf\xc3\xa9")}, {"c.txt", []byte("\x00")}})
	if err == nil || err.Error() != "b.txt line 1 holds the byte 0xc3: the references are printable ASCII" {
		t.Errorf("err = %v", err)
	}
}

// An action with nothing but an ID and a title has no description, access,
// usage, related actions or schema in the full reference, a nested
// parameter without a description is left out of it, and the medium one
// does not repeat a description that only restates the title.
func TestRender_SparseAction(t *testing.T) {
	bare := toolutil.ActionSpec{ID: "widget.get", Domain: "widget", Action: "get", Title: "Get widget", OperationID: "get-widget", Method: "GET", Path: "/widgets/{id}"}
	described := toolutil.ActionSpec{
		ID: "widget.list", Domain: "widget", Action: "list", Title: "List widgets", Description: "List widgets.", OperationID: "list-widgets", Method: "GET", Path: "/widgets",
		Access: toolutil.Access{Class: toolutil.AccessAdmin}, Usage: "Use it.", RelatedActions: []string{"widget.get"},
		InputSchema: map[string]any{"type": "object", "properties": map[string]any{
			"page": map[string]any{"type": "integer"},
			"body": map[string]any{"type": "object", "properties": map[string]any{
				"quiet": map[string]any{"type": "boolean"},
				"loud":  map[string]any{"type": "boolean", "description": "Loud."},
			}},
		}},
	}
	var full strings.Builder
	writeFullAction(&full, &bare) // the catalog requires a description, so it is not built
	if got, want := full.String(), "#### widget.get\n\nGet widget.\n\n- Behavior: read-only, not idempotent\n- Tools: `arcane_execute_action` with `\"action\": \"widget.get\"`, `arcane_widget` with `\"action\": \"get\"`, `arcane_widget_get`\n\n"; got != want {
		t.Errorf("bare action:\n%q\nwant\n%q", got, want)
	}
	full.Reset()
	writeFullAction(&full, &described)
	for _, want := range []string{"List widgets. List widgets.\n", "- Usage: Use it.\n", "- Related: widget.get\n", "- `page` (integer)\n", "- `body.loud` (boolean): Loud.\n", "\nInput schema: `{"} {
		if !strings.Contains(full.String(), want) {
			t.Errorf("described action lacks %q:\n%s", want, full.String())
		}
	}
	if strings.Contains(full.String(), "body.quiet") {
		t.Errorf("an undescribed nested parameter is listed:\n%s", full.String())
	}
	handler := func(context.Context, *toolutil.Deps, *toolutil.ActionSpec, map[string]any) (*toolutil.Result, error) {
		return &toolutil.Result{}, nil
	}
	bare.Description, bare.InputSchema, bare.Handler, described.Handler = "Get widget.", map[string]any{"type": "object"}, handler, handler
	cat, err := actioncatalog.Build([]toolutil.ActionSpec{bare, described}, actioncatalog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	medium := renderMedium("1", "v2", cat, nil, listing{})
	for _, want := range []string{"- `widget.get` (read-only, not idempotent): Get widget.\n", "- `widget.list` (read-only, not idempotent): List widgets. Params: body, page.\n"} {
		if !strings.Contains(medium, want) {
			t.Errorf("medium lacks %q:\n%s", want, medium)
		}
	}
}

// A malformed overview file stops the generator, naming it, before a file
// is written.
func TestRun_MalformedOverview(t *testing.T) {
	defer func(old fs.FS) { overviewFiles = old }(overviewFiles)
	overviewFiles = fstest.MapFS{"domains/nope.json": &fstest.MapFile{Data: []byte(`{"open": true}`)}}
	dir := t.TempDir()
	var out strings.Builder
	if err := run(dir, false, &out); err == nil || !strings.Contains(err.Error(), "domains/nope.json: nope is not a domain of the catalog") || out.Len() != 0 {
		t.Errorf("err = %v, output %q", err, out.String())
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("wrote %d file(s)", len(entries))
	}
}
