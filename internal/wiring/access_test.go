// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package wiring_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/config"
	"github.com/jmrplens/arcane-mcp/v3/internal/surfacecall"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/dynamic"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
	"github.com/jmrplens/arcane-mcp/v3/internal/wiring"
)

// forbiddingArcane answers every request as Arcane's RequirePermission
// middleware refuses one: 403 problem+json naming the permission.
func forbiddingArcane(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"title":"Forbidden","status":403,"detail":"permission denied: containers:delete"}`))
	}))
	t.Cleanup(srv.Close)
	return srv
}

// A 403 from Arcane is answered, on every surface, with what the action
// needs: its permission and where it must be granted, the built-in roles
// that hold it, and the actions that grant it, spelled for the surface
// (D59).
func TestNewServer_Forbidden_NamesThePermission_OnEverySurface(t *testing.T) {
	cat := catalog(t)
	srv := forbiddingArcane(t)
	grant := map[string]string{
		config.SurfaceDynamic:    "`role.user_assignments_set`",
		config.SurfaceMeta:       "`arcane_role` (action `user_assignments_set`)",
		config.SurfaceIndividual: "`arcane_role_user_assignments_set`",
	}
	for _, surface := range surfacecall.Surfaces {
		t.Run(surface, func(t *testing.T) {
			c, err := surfacecall.Connect(context.Background(), surface, cat, deps(t, srv.URL), toolutil.Policy{})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = c.Close() }()
			res, err := c.Call(context.Background(), "container.delete", map[string]any{"containerId": "c1"}, true)
			if err != nil {
				t.Fatal(err)
			}
			for _, want := range []string{
				"permission denied: containers:delete",
				"Hint: Arcane refused this credential's access: container.delete needs the Arcane permission containers:delete in the environment it acts on.",
				"Built-in roles that hold it: role_admin, role_editor, role_no_shell_editor.",
				"with a role assignment (" + grant[surface] + ")",
			} {
				if !res.IsError || !strings.Contains(res.Text, want) {
					t.Errorf("403 answer lacks %q:\n%s", want, res.Text)
				}
			}
		})
	}
}

// In read-only mode the actions that grant a permission are not served,
// so the 403 hint names none of them, but still names the permission.
func TestNewServer_Forbidden_ReadOnly_NamesNoWithheldAction(t *testing.T) {
	cat, err := wiring.BuildCatalog(wiring.Options{Catalog: actioncatalog.Options{ReadOnly: true}})
	if err != nil {
		t.Fatal(err)
	}
	srv := forbiddingArcane(t)
	c, err := surfacecall.Connect(context.Background(), config.SurfaceDynamic, cat, deps(t, srv.URL), toolutil.Policy{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	res, err := c.Call(context.Background(), "container.list", nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Text, "needs the Arcane permission containers:list") {
		t.Errorf("403 answer lacks the permission:\n%s", res.Text)
	}
	for _, withheld := range []string{"user_assignments_set", "api_key.update"} {
		if strings.Contains(res.Text, withheld) {
			t.Errorf("403 answer names %s, which read-only mode does not serve:\n%s", withheld, res.Text)
		}
	}
}

// What an action needs is in its description on the meta and individual
// surfaces and in its arcane_find_action match on the dynamic one, whose
// two tool descriptions stay fixed text.
func TestNewServer_AccessServedOnEverySurface(t *testing.T) {
	cat := catalog(t)
	srv, _ := fakeArcane(t)
	check := map[string]func(*testing.T, *mcp.ClientSession){
		config.SurfaceMeta: func(t *testing.T, cs *mcp.ClientSession) {
			t.Helper()
			if d := toolNamed(t, listTools(t, cs), "arcane_container").Description; !strings.Contains(d, "\n- delete: ") || !strings.Contains(d, "[containers:delete]") {
				t.Errorf("arcane_container lacks the access of delete:\n%s", d)
			}
		},
		config.SurfaceIndividual: func(t *testing.T, cs *mcp.ClientSession) {
			t.Helper()
			if d := toolNamed(t, listTools(t, cs), "arcane_container_delete").Description; !strings.Contains(d, deleteAccess) {
				t.Errorf("arcane_container_delete lacks %q:\n%s", deleteAccess, d)
			}
		},
		config.SurfaceDynamic: checkDynamicAccess,
	}
	for _, surface := range surfacecall.Surfaces {
		t.Run(surface, func(t *testing.T) {
			c, err := surfacecall.Connect(context.Background(), surface, cat, deps(t, srv.URL), toolutil.Policy{})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = c.Close() }()
			check[surface](t, c.Session)
		})
	}
}

// deleteAccess is the access line of container.delete.
const deleteAccess = "Needs the Arcane permission containers:delete in the environment it acts on."

// checkDynamicAccess: the dynamic surface's tool descriptions name no
// access, its find match does.
func checkDynamicAccess(t *testing.T, cs *mcp.ClientSession) {
	t.Helper()
	for _, tool := range listTools(t, cs) {
		if strings.Contains(tool.Description, "Needs the Arcane") {
			t.Errorf("%s: the dynamic surface's descriptions are fixed text:\n%s", tool.Name, tool.Description)
		}
	}
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: dynamic.FindToolName, Arguments: map[string]any{"query": "container.delete", "limit": 1}})
	if err != nil {
		t.Fatal(err)
	}
	text, ok := res.Content[0].(*mcp.TextContent)
	if !ok || !strings.Contains(text.Text, `"access":"`+deleteAccess+`"`) {
		t.Errorf("find match lacks the access:\n%+v", res.Content)
	}
}

func toolNamed(t *testing.T, tools []*mcp.Tool, name string) *mcp.Tool {
	t.Helper()
	for _, tool := range tools {
		if tool.Name == name {
			return tool
		}
	}
	t.Fatalf("no tool %s", name)
	return nil
}
