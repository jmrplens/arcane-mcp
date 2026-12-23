// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"fmt"
	"io/fs"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/jmrplens/arcane-mcp/v3/internal/domaindocs"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// A written overview opens the domain page, its questions follow the
// intro; an open item adds neither.
func TestRenderDomain_Overview(t *testing.T) {
	written := domaindocs.Overview{
		Overview:  map[string][]string{"en": {"Containers, from `container.list`. See [Projects](/arcane-mcp/reference/tools/project/)."}, "es": {"Contenedores, de `container.list`. Consulta [Proyectos](/arcane-mcp/es/reference/tools/project/)."}},
		Questions: map[string][]string{"en": {"One?", "Two?", "Three?"}, "es": {"¿Una?", "¿Dos?", "¿Tres?"}},
	}
	actions := []*toolutil.ActionSpec{{ID: "container.list", Domain: "container", Action: "list", Title: "L", Description: "D"}}
	en := string(renderDomain(locales[0], "container", 1, written, actions, nil))
	if !strings.Contains(en, "-->\n\nContainers, from `container.list`. See [Projects](/arcane-mcp/reference/tools/project/).\n\nThe `container` domain has 1 action.") ||
		!strings.Contains(en, "canonical ID.\n\n## Sample questions\n\n- \"One?\"\n- \"Two?\"\n- \"Three?\"\n\n## Summary") {
		t.Errorf("English page:\n%s", en)
	}
	es := string(renderDomain(locales[1], "container", 1, written, actions, nil))
	if !strings.Contains(es, "Consulta [Proyectos](/arcane-mcp/es/reference/tools/project/).") || !strings.Contains(es, "## Preguntas de ejemplo\n\n- \"¿Una?\"") {
		t.Errorf("Spanish page:\n%s", es)
	}
	open := string(renderDomain(locales[0], "image", 1, domaindocs.Overview{Open: true}, actions, nil))
	if strings.Contains(open, "Sample questions") || !strings.Contains(open, "-->\n\nThe `image` domain") {
		t.Errorf("open page:\n%s", open)
	}
}

// A malformed overview file stops -open and the generator, naming it,
// before any page is written or checked.
func TestRealMain_MalformedOverview(t *testing.T) {
	bad := fstest.MapFS{"domains/nope.json": &fstest.MapFile{Data: []byte(`{"open": true}`)}}
	defer func(old fs.FS) { overviewFiles = old }(overviewFiles)
	overviewFiles = bad
	for _, args := range [][]string{{"-open"}, {"-check", "-root", t.TempDir()}} {
		var stdout, stderr strings.Builder
		if code := realMain(args, &stdout, &stderr); code != 1 || !strings.Contains(stderr.String(), "gen_tool_reference: domains/nope.json: nope is not a domain of the catalog") || stdout.Len() != 0 {
			t.Errorf("%v: exit %d, stdout %q, stderr %q", args, code, stdout.String(), stderr.String())
		}
	}
}

// The behavior line in both languages for each kind of action.
func TestBehaviorLine(t *testing.T) {
	all := []string{toolutil.CredentialAPIKey, toolutil.CredentialEnvironmentToken, toolutil.CredentialSession}
	perm := toolutil.Access{Class: toolutil.AccessPermission, Permissions: []toolutil.Permission{{Name: "a:x", Resolved: toolutil.ResolvedEnvironment}}, Credentials: all}
	tests := []struct {
		name   string
		spec   toolutil.ActionSpec
		en, es string
	}{
		{"read", toolutil.ActionSpec{Idempotent: true, Access: perm}, "read-only, idempotent; access: a:x", "solo lectura, idempotente; acceso: a:x"},
		{"write", toolutil.ActionSpec{Mutating: true}, "writes, not idempotent", "escribe, no idempotente"},
		{
			"destructive",
			toolutil.ActionSpec{Mutating: true, Destructive: true, Idempotent: true, Access: toolutil.Access{Class: toolutil.AccessAdmin, Credentials: all}},
			"writes, idempotent, destructive (runs only once confirmed); access: global admin", "escribe, idempotente, destructiva (solo se ejecuta una vez confirmada); acceso: global admin",
		},
		{
			"destructive when",
			toolutil.ActionSpec{Mutating: true, Destructive: true, DestructiveWhen: []toolutil.DestructiveCondition{{Param: "force", Values: []any{true}}}},
			"writes, not idempotent, destructive only when `force is true` (those calls run only once confirmed)",
			"escribe, no idempotente, destructiva solo cuando `force is true` (esas llamadas solo se ejecutan una vez confirmadas)",
		},
	}
	for _, tt := range tests {
		for i, want := range []string{tt.en, tt.es} {
			if got := behaviorLine(locales[i].behavior, &tt.spec); got != want {
				t.Errorf("%s %s: %q, want %q", tt.name, locales[i].lang, got, want)
			}
		}
	}
}

// A page with a destructive action (always or for some arguments) says how
// one is confirmed, linking the safety page of its language; a page without
// one does not.
func TestRenderDomain_ConfirmationParagraph(t *testing.T) {
	read := &toolutil.ActionSpec{ID: "volume.list", Domain: "volume", Action: "list", Title: "L"}
	write := &toolutil.ActionSpec{ID: "volume.create", Domain: "volume", Action: "create", Title: "C", Mutating: true}
	destructive := &toolutil.ActionSpec{ID: "volume.delete", Domain: "volume", Action: "delete", Title: "D", Mutating: true, Destructive: true}
	when := &toolutil.ActionSpec{
		ID: "volume.prune", Domain: "volume", Action: "prune", Title: "P", Mutating: true, Destructive: true,
		DestructiveWhen: []toolutil.DestructiveCondition{{Param: "all", Values: []any{true}}},
	}
	open := domaindocs.Overview{Open: true}
	for _, tt := range []struct {
		name    string
		actions []*toolutil.ActionSpec
		want    bool
	}{
		{"reads and writes", []*toolutil.ActionSpec{read, write}, false},
		{"destructive", []*toolutil.ActionSpec{read, destructive}, true},
		{"destructive when", []*toolutil.ActionSpec{when, write}, true},
	} {
		en := string(renderDomain(locales[0], "volume", 1, open, tt.actions, nil))
		es := string(renderDomain(locales[1], "volume", 1, open, tt.actions, nil))
		gotEN := strings.Contains(en, "canonical ID.\n\nA destructive action runs only once confirmed: with `confirm: true` in the call") &&
			strings.Contains(en, "(`ARCANE_MCP_ELICITATION`, on by default, never in safe mode)") &&
			strings.Contains(en, "[Confirmation of destructive actions](/arcane-mcp/safety/#confirmation-of-destructive-actions).\n\n## Summary")
		gotES := strings.Contains(es, "ID canónico.\n\nUna acción destructiva solo se ejecuta una vez confirmada:") &&
			strings.Contains(es, "[Confirmación de las acciones destructivas](/arcane-mcp/es/safety/#confirmación-de-las-acciones-destructivas).\n\n## Resumen")
		if gotEN != tt.want || gotES != tt.want || strings.Contains(en, "confirmed:") != tt.want || strings.Contains(es, "confirmada:") != tt.want {
			t.Errorf("%s: paragraph present en=%v es=%v, want %v\n%s\n%s", tt.name, gotEN, gotES, tt.want, en, es)
		}
	}
}

// code shows a string as it is, another value or a string with a backtick
// as JSON, a pipe escaped for the table.
func TestCode(t *testing.T) {
	for _, c := range []struct {
		v    any
		want string
	}{
		{"asc", "`asc`"}, {"a|b", "`a\\|b`"}, {"a`b", "`\"a`b\"`"}, {20.0, "`20`"}, {false, "`false`"},
	} {
		if got := code(c.v); got != c.want {
			t.Errorf("code(%v) = %s, want %s", c.v, got, c.want)
		}
	}
}

// -open lists the domains whose overview is an open item and counts the
// written ones, on overview files the test writes itself: the repository's
// own may all be written, which would hide the count.
func TestRealMain_OpenListsAndCountsOpenItems(t *testing.T) {
	cat, err := tools.BuildCatalog(actioncatalog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	files := fstest.MapFS{}
	err = fs.WalkDir(domaindocs.Files, ".", func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil || d.IsDir() {
			return walkErr
		}
		data, readErr := fs.ReadFile(domaindocs.Files, path)
		files[path] = &fstest.MapFile{Data: data}
		return readErr
	})
	if err != nil {
		t.Fatal(err)
	}
	opened := []string{"container", "image"}
	for _, d := range opened {
		files["domains/"+d+".json"] = &fstest.MapFile{Data: []byte(`{"open": true}`)}
	}
	defer func(old fs.FS) { overviewFiles = old }(overviewFiles)
	overviewFiles = files
	var stdout, stderr strings.Builder
	if code := realMain([]string{"-open"}, &stdout, &stderr); code != 0 {
		t.Fatalf("-open: exit %d: %s", code, stderr.String())
	}
	all := len(cat.Domains())
	want := fmt.Sprintf("container\nimage\n%d of %d domain overviews written, 2 open\n", all-len(opened), all)
	if got := stdout.String(); !strings.HasSuffix("\n"+got, "\n"+want) || strings.Count(got, "\n") != 3 {
		t.Fatalf("-open printed:\n%s\nwant:\n%s", got, want)
	}
}

// sortRoutes orders an action's routes by path, then by method.
func TestSortRoutes_PathThenMethod(t *testing.T) {
	tests := []struct {
		name     string
		in, want []route
	}{
		{"by path", []route{{method: "GET", path: "/b"}, {method: "GET", path: "/a"}}, []route{{method: "GET", path: "/a"}, {method: "GET", path: "/b"}}},
		{"by method on one path", []route{{method: "POST", path: "/a"}, {method: "GET", path: "/a"}}, []route{{method: "GET", path: "/a"}, {method: "POST", path: "/a"}}},
		{
			"path before method",
			[]route{{method: "GET", path: "/b"}, {method: "PUT", path: "/a"}, {method: "DELETE", path: "/a"}},
			[]route{{method: "DELETE", path: "/a"}, {method: "PUT", path: "/a"}, {method: "GET", path: "/b"}},
		},
		{"already sorted", []route{{method: "GET", path: "/a"}, {method: "GET", path: "/b"}}, []route{{method: "GET", path: "/a"}, {method: "GET", path: "/b"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := append([]route(nil), tt.in...)
			sortRoutes(got)
			if !slices.Equal(got, tt.want) {
				t.Fatalf("sortRoutes(%v) = %v, want %v", tt.in, got, tt.want)
			}
		})
	}
}
