// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/domaindocs"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

func TestRun_WriteThenCheck_Current(t *testing.T) {
	root := t.TempDir()
	if err := run(root, true); err == nil || !strings.Contains(err.Error(), "index.md") {
		t.Fatalf("check on an empty tree: want stale index.md, got %v", err)
	}
	if err := run(root, false); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := run(root, true); err != nil {
		t.Fatalf("check after write: %v", err)
	}
	for _, dir := range []string{"reference/tools", "es/reference/tools"} {
		entries, err := os.ReadDir(filepath.Join(root, docsDir, dir))
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) < 10 {
			t.Errorf("%s: %d pages, want one per domain plus the index", dir, len(entries))
		}
	}
	page, err := os.ReadFile(filepath.Join(root, docsDir, "es", "reference", "tools", "container.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"### `container.lifecycle`", "**Herramienta individual:** `arcane_container_lifecycle`", "](#containerlifecycle)", "editUrl: false"} {
		if !strings.Contains(string(page), want) {
			t.Errorf("Spanish container page lacks %q", want)
		}
	}
	index, err := os.ReadFile(filepath.Join(root, docsDir, "es", "reference", "tools", "index.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(index), "| [`container`](/arcane-mcp/es/reference/tools/container/) |") {
		t.Errorf("Spanish index does not link to the Spanish container page:\n%s", index)
	}
	for _, loc := range locales {
		checkLinkLocale(t, filepath.Join(root, docsDir), loc)
	}
}

// checkLinkLocale fails when a page of loc links to a page of the other
// locale: Spanish pages must link to /arcane-mcp/es/..., English ones must not.
func checkLinkLocale(t *testing.T, docs string, loc locale) {
	t.Helper()
	spanish := strings.HasPrefix(loc.dir, "es/")
	entries, err := os.ReadDir(filepath.Join(docs, loc.dir))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		page, readErr := os.ReadFile(filepath.Join(docs, loc.dir, e.Name()))
		if readErr != nil {
			t.Fatal(readErr)
		}
		for _, l := range strings.Split(string(page), "](/arcane-mcp/")[1:] {
			if strings.HasPrefix(l, "es/") != spanish {
				t.Errorf("%s/%s: link /arcane-mcp/%s is in the wrong locale", loc.dir, e.Name(), strings.SplitN(l, ")", 2)[0])
			}
		}
	}
}

func TestRun_StaleAndOrphanPages_ReportedThenFixed(t *testing.T) {
	root := t.TempDir()
	if err := run(root, false); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, docsDir, "reference", "tools")
	if err := os.WriteFile(filepath.Join(dir, "gone.md"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "image.md"), []byte("edited"), 0o644); err != nil {
		t.Fatal(err)
	}
	err := run(root, true)
	if err == nil || !strings.Contains(err.Error(), "gone.md (no longer in the catalog)") || !strings.Contains(err.Error(), "image.md") {
		t.Fatalf("want gone.md and image.md reported, got %v", err)
	}
	if err = run(root, false); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(filepath.Join(dir, "gone.md")); !os.IsNotExist(err) {
		t.Errorf("orphan page not removed: %v", err)
	}
	if err = run(root, true); err != nil {
		t.Errorf("check after rewrite: %v", err)
	}
}

func TestHelpers_Escaping(t *testing.T) {
	tests := []struct {
		name, got, want string
	}{
		{"anchor drops the dot", anchor("swarm_service.update"), "swarm_serviceupdate"},
		{"anchor spaces", anchor("A b"), "a-b"},
		{"anchor keeps a, z, 0 and 9", anchor("zone_9.a0z9"), "zone_9a0z9"},
		{"inline escapes html", inline("a <b>\n c"), "a &lt;b&gt; c"},
		{"cell escapes pipes", cell("a|b"), `a\|b`},
		{"paragraph keeps paragraphs, defuses headings", paragraph("# x\r\n\r\ny\n z"), "\\# x\n\ny z"},
		{"paragraph empty", paragraph("  "), ""},
		{"yaml quotes", yamlString(`a "b" \c`), `"a \"b\" \\c"`},
		{"plural one", plural(1, "action", "actions"), "1 action"},
		{"plural many", plural(2, "action", "actions"), "2 actions"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.got != tt.want {
				t.Errorf("got %q, want %q", tt.got, tt.want)
			}
		})
	}
}

// TestRun_RepositoryPages_Current holds the committed reference pages, which
// make gen-tool-reference wrote, to what the generator renders now: any
// change to the rendering (a label, a count, an order, a route) makes a page
// stale. It is make check-tool-reference as a unit test.
func TestRun_RepositoryPages_Current(t *testing.T) {
	if err := run(filepath.Join("..", ".."), true); err != nil {
		t.Fatalf("the committed tool reference differs from the generator's output: %v", err)
	}
}

func TestRealMain_ExitCodes(t *testing.T) {
	var stderr strings.Builder
	if code := realMain([]string{"-check", "-root", filepath.Join("..", "..")}, io.Discard, &stderr); code != 0 {
		t.Fatalf("check of the repository: exit %d: %s", code, stderr.String())
	}
	if code := realMain([]string{"-check", "-root", t.TempDir()}, io.Discard, &stderr); code != 1 || !strings.Contains(stderr.String(), "gen_tool_reference: stale tool reference pages") {
		t.Fatalf("check of an empty tree: exit %d: %s", code, stderr.String())
	}
	if code := realMain([]string{"-nope"}, io.Discard, &stderr); code != 2 {
		t.Fatalf("bad flag: exit %d", code)
	}
	cat, err := tools.BuildCatalog(actioncatalog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	overviews, err := domaindocs.Load(domaindocs.Files, cat)
	if err != nil {
		t.Fatal(err)
	}
	open, all := len(domaindocs.Open(overviews)), len(cat.Domains())
	// The tally is the last line, alone once every overview is written.
	tally := fmt.Sprintf("\n%d of %d domain overviews written, %d open\n", all-open, all, open)
	var stdout strings.Builder
	if code := realMain([]string{"-open"}, &stdout, &stderr); code != 0 || !strings.HasSuffix("\n"+stdout.String(), tally) {
		t.Fatalf("-open: exit %d, want the tally %q:\n%s", code, tally, stdout.String())
	}
	// Each open domain on a line of its own, and no written one (which are
	// open changes as they are written, so no domain is named here).
	for d, o := range overviews {
		if listed := strings.Contains("\n"+stdout.String(), "\n"+d+"\n"); listed != o.Open {
			t.Errorf("-open lists %s: %v, open: %v", d, listed, o.Open)
		}
	}
}

// A directory that cannot be listed is an error, not an empty one: a check
// would else call every page stale. No system opens a name with a NUL.
func TestSyncDir_UnlistableDir_Errors(t *testing.T) {
	if _, err := syncDir("a\x00b", map[string][]byte{"a.md": nil}, true); err == nil || !strings.Contains(err.Error(), "list a\x00b") {
		t.Errorf("err = %v, want the listing's", err)
	}
}

// TestSyncDir_OnlyMarkdownFilesAreOwned leaves what is not a Markdown file
// alone: a directory and another file in the reference directory are neither
// stale pages nor removed.
func TestSyncDir_OnlyMarkdownFilesAreOwned(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "sub.md"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	want := map[string][]byte{"a.md": []byte("a\n")}
	if _, err := syncDir(dir, want, false); err != nil {
		t.Fatal(err)
	}
	stale, err := syncDir(dir, want, true)
	if err != nil || len(stale) != 0 {
		t.Fatalf("stale = %v, err = %v", stale, err)
	}
	for _, name := range []string{"sub.md", "notes.txt"} {
		if _, statErr := os.Stat(filepath.Join(dir, name)); statErr != nil {
			t.Errorf("%s removed: %v", name, statErr)
		}
	}
}

// TestRenderDomain_RouteFallbackAndRelated renders actions the repository
// does not have: one with no route in the inventory (its own method and
// path are shown), one with neither (no route line), and one with no
// related actions (no Related line).
func TestRenderDomain_RouteFallbackAndRelated(t *testing.T) {
	actions := []*toolutil.ActionSpec{
		{ID: "x.own", Domain: "x", Action: "own", Title: "Own", Description: "D", Method: "GET", Path: "/own", RelatedActions: []string{"x.none"}},
		{ID: "x.none", Domain: "x", Action: "none", Title: "None", Description: "D"},
	}
	page := string(renderDomain(locales[0], "x", 1, domaindocs.Overview{Open: true}, actions, map[string][]route{}))
	if !strings.Contains(page, "`GET /api/own`") || strings.Count(page, "`GET ") != 1 {
		t.Errorf("route lines:\n%s", page)
	}
	if strings.Count(page, "**"+locales[0].labelRelated+":**") != 1 {
		t.Errorf("related lines:\n%s", page)
	}
}

// TestRenderDomain_ParamsExampleNextSteps writes each parameter with its
// type, requiredness and description, the example call as JSON and the
// next steps.
func TestRenderDomain_ParamsExampleNextSteps(t *testing.T) {
	actions := []*toolutil.ActionSpec{{
		ID: "x.y", Domain: "x", Action: "y", Title: "Y", Description: "D",
		InputSchema: map[string]any{"type": "object", "required": []any{"id"}, "properties": map[string]any{
			"id":   map[string]any{"type": "string", "description": "The ID, from x.list."},
			"tags": map[string]any{"type": []any{"null", "array"}, "enum": []any{"a|b", []any{1}}},
			"cfg": map[string]any{"type": "object", "required": []any{"mode"}, "properties": map[string]any{
				"mode":   map[string]any{"type": "string", "description": "Run mode.", "enum": []any{"fast", "slow"}, "default": "fast"},
				"hidden": map[string]any{"type": "string"},
				"policy": map[string]any{"$ref": "#/$defs/P"},
				"raw":    map[string]any{"$ref": "#/$defs/Any", "description": "Raw value."},
			}},
		}, "$defs": map[string]any{
			"P":   map[string]any{"type": "integer", "description": "Retries.", "default": 3},
			"Any": map[string]any{},
		}},
		Example:   map[string]any{"id": "a1"},
		NextSteps: []string{"Check it with `x.list`."},
	}, {ID: "x.z", Domain: "x", Action: "z", Title: "Z", Description: "D", InputSchema: map[string]any{"type": "object"}}}
	for _, loc := range locales {
		page := string(renderDomain(loc, "x", 1, domaindocs.Overview{Open: true}, actions, map[string][]route{}))
		w := loc.params
		for _, want := range []string{
			"**" + loc.labelParams + ":**\n\n| " + w.name + " | " + w.typ + " | " + w.required + " | " + w.values + " | " + w.description + " |\n| --- | --- | --- | --- | --- |\n" +
				"| `cfg` | object | " + w.no + " |  |  |\n" +
				"| `cfg.mode` | string | " + w.yes + " | `fast`, `slow` (" + w.defaultValue + " `fast`) | Run mode. |\n" +
				"| `cfg.policy` | integer | " + w.no + " | " + w.defaultValue + " `3` | Retries. |\n" +
				"| `cfg.raw` | object | " + w.no + " |  | Raw value. |\n" +
				"| `id` | string | " + w.yes + " |  | The ID, from x.list. |\n" +
				"| `tags` | array | " + w.no + " | `a\\|b`, `[1]` |  |\n",
			"- **" + loc.labelExample + ":** `{\"id\":\"a1\"}`\n",
			"- **" + loc.labelNextSteps + ":**\n  - Check it with `x.list`.\n",
		} {
			if !strings.Contains(page, want) {
				t.Errorf("%s page lacks %q:\n%s", loc.dir, want, page)
			}
		}
		if strings.Count(page, "**"+loc.labelParams+":**") != 1 || strings.Count(page, "**"+loc.labelExample+":**") != 1 {
			t.Errorf("%s: x.z, without parameters or example, has those lines:\n%s", loc.dir, page)
		}
	}
}

func TestParamType_Forms(t *testing.T) {
	for _, c := range []struct {
		prop map[string]any
		want string
	}{
		{map[string]any{"type": "integer"}, "integer"},
		{map[string]any{"type": []any{"null", "string", "integer"}}, "string or integer"},
		{map[string]any{"type": []any{"null"}}, "any"},
		{map[string]any{"type": []any{"null", 3, "string"}}, "string"},
		{map[string]any{"$ref": "#/$defs/X"}, "object"},
		{map[string]any{}, "any"},
	} {
		if got := paramType(c.prop); got != c.want {
			t.Errorf("paramType(%v) = %q, want %q", c.prop, got, c.want)
		}
	}
}

// The Access, Credentials and Access note lines, in both languages, for
// every class; a spec without a class gets none.
func TestWriteAccess(t *testing.T) {
	env := toolutil.Permission{Name: "a:x", Scope: "environment", Resolved: toolutil.ResolvedEnvironment, Roles: []string{"role_admin", "role_editor"}}
	glob := toolutil.Permission{Name: "b:y", Scope: "global", Resolved: toolutil.ResolvedGlobal, Roles: []string{"role_admin"}}
	all := []string{toolutil.CredentialAPIKey, toolutil.CredentialEnvironmentToken, toolutil.CredentialSession}
	tests := []struct {
		name   string
		access toolutil.Access
		en, es string
	}{
		{
			"one permission",
			toolutil.Access{Class: toolutil.AccessPermission, Permissions: []toolutil.Permission{env}, Credentials: all},
			"- **Access:** permission `a:x` in the environment it acts on (or globally). Built-in roles that hold it: `role_admin`, `role_editor`\n- **Credentials:** user API key, environment access token, logged-in session\n",
			"- **Acceso:** permiso `a:x` en el entorno sobre el que actúa (o globalmente). Roles predefinidos que lo tienen: `role_admin`, `role_editor`\n- **Credenciales:** clave de API de usuario, token de acceso de entorno, sesión iniciada\n",
		},
		{
			"two permissions and a note",
			toolutil.Access{Class: toolutil.AccessPermission, Permissions: []toolutil.Permission{env, glob}, Credentials: []string{toolutil.CredentialAPIKey, toolutil.CredentialSession}, Note: "Also c:z."},
			"- **Access:** permissions `a:x` in the environment it acts on (or globally) and `b:y` granted globally. Built-in roles that hold them all: `role_admin`\n- **Credentials:** user API key, logged-in session\n- **Access note:** Also c:z.\n",
			"- **Acceso:** permisos `a:x` en el entorno sobre el que actúa (o globalmente) y `b:y` concedido globalmente. Roles predefinidos que los tienen todos: `role_admin`\n- **Credenciales:** clave de API de usuario, sesión iniciada\n- **Nota de acceso:** Also c:z.\n",
		},
		{
			"permission class without roles",
			toolutil.Access{Class: toolutil.AccessPermission, Permissions: []toolutil.Permission{{Name: "c:z", Scope: "environment", Resolved: toolutil.ResolvedEnvironment}}, Credentials: all[:1]},
			"- **Access:** permission `c:z` in the environment it acts on (or globally)\n- **Credentials:** user API key\n",
			"- **Acceso:** permiso `c:z` en el entorno sobre el que actúa (o globalmente)\n- **Credenciales:** clave de API de usuario\n",
		},
		{
			"admin",
			toolutil.Access{Class: toolutil.AccessAdmin, Credentials: all[2:]},
			"- **Access:** a global administrator\n- **Credentials:** logged-in session\n",
			"- **Acceso:** un administrador global\n- **Credenciales:** sesión iniciada\n",
		},
		{
			"authenticated",
			toolutil.Access{Class: toolutil.AccessAuthenticated, Credentials: all[1:2]},
			"- **Access:** a signed-in caller (the route checks no permission)\n- **Credentials:** environment access token\n",
			"- **Acceso:** un usuario autenticado (la ruta no comprueba ningún permiso)\n- **Credenciales:** token de acceso de entorno\n",
		},
		{
			"public",
			toolutil.Access{Class: toolutil.AccessPublic},
			"- **Access:** none (no authentication)\n",
			"- **Acceso:** ninguno (sin autenticación)\n",
		},
		{
			"permission chosen by an argument",
			toolutil.Access{
				Class: toolutil.AccessPermission, Permissions: []toolutil.Permission{env, glob}, Credentials: all[:1],
				Argument: "action",
				ByValue:  []toolutil.ValuePermissions{{Value: "both", Permissions: []string{"a:x", "b:y"}}, {Value: "kill", Permissions: []string{"a:x"}}, {Value: "stop", Permissions: []string{"b:y"}}},
			},
			"- **Access:** the permission its `action` argument chooses: `both`: `a:x` in the environment it acts on (or globally) and `b:y` granted globally, `kill`: `a:x` in the environment it acts on (or globally), `stop`: `b:y` granted globally. Built-in roles that hold them all: `role_admin`\n- **Credentials:** user API key\n",
			"- **Acceso:** el permiso que elige su argumento `action`: `both`: `a:x` en el entorno sobre el que actúa (o globalmente) y `b:y` concedido globalmente, `kill`: `a:x` en el entorno sobre el que actúa (o globalmente), `stop`: `b:y` concedido globalmente. Roles predefinidos que los tienen todos: `role_admin`\n- **Credenciales:** clave de API de usuario\n",
		},
		{"no class", toolutil.Access{Note: "ignored"}, "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for i, want := range []string{tt.en, tt.es} {
				var b strings.Builder
				writeAccess(&b, locales[i].access, tt.access)
				if b.String() != want {
					t.Errorf("%s:\n%q\nwant\n%q", locales[i].dir, b.String(), want)
				}
			}
		})
	}
}
