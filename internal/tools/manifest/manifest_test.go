// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package manifest_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/config"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/jsontree"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/manifest"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

func session(t *testing.T, surface string, opts actioncatalog.Options) *mcp.ClientSession {
	t.Helper()
	cat, err := tools.BuildCatalog(opts)
	if err != nil {
		t.Fatal(err)
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "t", Version: "t"}, nil)
	manifest.Register(server, cat, surface)
	st, ct := mcp.NewInMemoryTransports()
	ss, err := server.Connect(context.Background(), st, nil)
	if err != nil {
		t.Fatal(err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "c", Version: "t"}, nil).Connect(context.Background(), ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cs.Close()
		_ = ss.Wait()
	})
	return cs
}

func read(t *testing.T, cs *mcp.ClientSession, uri string) (map[string]any, error) {
	t.Helper()
	res, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: uri})
	if err != nil {
		return nil, err
	}
	if len(res.Contents) != 1 || res.Contents[0].MIMEType != "application/json" || res.Contents[0].URI != uri {
		t.Fatalf("contents = %+v", res.Contents)
	}
	var out map[string]any
	if err = json.Unmarshal([]byte(res.Contents[0].Text), &out); err != nil {
		t.Fatal(err)
	}
	return out, nil
}

func TestList_CallShapePerSurface(t *testing.T) {
	tests := []struct {
		surface      string
		wantTool     string
		wantCall     string
		wantDestCall string
	}{
		{config.SurfaceDynamic, "arcane_execute_action", `arcane_execute_action {"action":"container.list","params":{...}}`, `arcane_execute_action {"action":"container.delete","params":{...},"confirm":true}`},
		{config.SurfaceMeta, "arcane_container", `arcane_container {"action":"list","params":{...}}`, `arcane_container {"action":"delete","params":{...},"confirm":true}`},
		{config.SurfaceIndividual, "arcane_container_list", `arcane_container_list {...params}`, `arcane_container_delete {...params,"confirm":true}`},
	}
	for _, tt := range tests {
		t.Run(tt.surface, func(t *testing.T) {
			list, err := read(t, session(t, tt.surface, actioncatalog.Options{}), manifest.ListURI)
			if err != nil {
				t.Fatalf("read: %v", err)
			}
			actions := jsontree.Arr(t, list, "actions")
			if list["surface"] != tt.surface || int(jsontree.At[float64](t, list, "count")) != len(actions) || len(actions) < 400 {
				t.Fatalf("list header = %v %v", list["surface"], list["count"])
			}
			byID := map[string]map[string]any{}
			for _, a := range actions {
				m := jsontree.Obj(t, a)
				byID[jsontree.Str(t, m, "id")] = m
			}
			if got := byID["container.list"]; got["tool"] != tt.wantTool || got["call"] != tt.wantCall {
				t.Errorf("container.list = %v", got)
			}
			if got := byID["container.delete"]; got["call"] != tt.wantDestCall || got["destructive"] != true {
				t.Errorf("container.delete = %v", got)
			}
		})
	}
}

func TestDetail_FoundWithheldMissing(t *testing.T) {
	cs := session(t, config.SurfaceIndividual, actioncatalog.Options{ReadOnly: true})
	d, err := read(t, cs, "arcane://tools/container.list")
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if d["route"] != "GET /api/agents/{id}/containers" || d["operationId"] != "list-containers" || d["inputSchema"] == nil || d["tool"] != "arcane_container_list" {
		t.Fatalf("detail = %v", d)
	}
	// The action's own output schema, which the dispatch schema points to.
	if out := jsontree.Obj(t, d, "outputSchema"); out["type"] != "object" || jsontree.Obj(t, out, "properties")["items"] == nil {
		t.Fatalf("outputSchema = %v", out)
	}
	w, err := read(t, cs, "arcane://tools/container.delete")
	if err != nil {
		t.Fatalf("read withheld: %v", err)
	}
	if !strings.Contains(jsontree.Str(t, w, "withheld"), "read-only") {
		t.Fatalf("withheld = %v", w)
	}
	if _, err = read(t, cs, "arcane://tools/nope.nothing"); err == nil {
		t.Fatal("unknown action resolved")
	}
	// A hand-written action without a route in the spec still has a detail.
	if d, err = read(t, cs, "arcane://tools/container.logs"); err != nil || d["requiredParams"] == nil {
		t.Fatalf("container.logs detail = %v, %v", d, err)
	}
}

// TestDetail_ExampleAndNextSteps serves an action's example call and its
// next steps, and leaves both out when the action has none.
func TestDetail_ExampleAndNextSteps(t *testing.T) {
	cs := session(t, config.SurfaceDynamic, actioncatalog.Options{})
	d, err := read(t, cs, "arcane://tools/passkey.mfa_enable")
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	ex := jsontree.Obj(t, d, "example")
	steps := jsontree.Arr(t, d, "nextSteps")
	if len(steps) == 0 {
		t.Fatalf("no next steps: %v", d)
	}
	first, _ := steps[0].(string)
	if ex["stepUpToken"] == nil || !strings.Contains(first, "`passkey.mfa_status`") {
		t.Fatalf("detail = %v", d)
	}
	props := jsontree.Obj(t, jsontree.Obj(t, d, "inputSchema"), "properties")
	if !strings.Contains(jsontree.Str(t, jsontree.Obj(t, props, "stepUpToken"), "description"), "from `passkey.step_up_password`") {
		t.Fatalf("the parameter note is not served: %v", props["stepUpToken"])
	}
	// An action that declares it has no next steps serves none (the
	// reason is not served).
	renamed, err := read(t, cs, "arcane://tools/passkey.rename")
	if err != nil {
		t.Fatal(err)
	}
	if _, has := renamed["nextSteps"]; has || renamed["example"] == nil {
		t.Errorf("passkey.rename detail = %v", renamed)
	}
	bare, err := read(t, cs, "arcane://tools/passkey.mfa_status")
	if err != nil {
		t.Fatal(err)
	}
	if _, has := bare["example"]; has {
		t.Errorf("an action without an example serves one: %v", bare)
	}
}

// The list carries each action's access line, the detail its access as
// data: class, permissions with scope, grant and roles, the roles that
// hold them all, credentials and note (D59).
func TestAccess_ListAndDetail(t *testing.T) {
	cs := session(t, config.SurfaceDynamic, actioncatalog.Options{})
	list, err := read(t, cs, manifest.ListURI)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range jsontree.Arr(t, list, "actions") {
		e, ok := a.(map[string]any)
		if !ok {
			t.Fatalf("entry %v is not an object", a)
		}
		if access, _ := e["access"].(string); !strings.HasPrefix(access, "Needs ") {
			t.Errorf("%v: access %q", e["id"], access)
		}
	}
	d, err := read(t, cs, "arcane://tools/container.list")
	if err != nil {
		t.Fatal(err)
	}
	want := `{"class":"permission","credentials":["api_key","environment_token","session"],` +
		`"note":"Sorting by cpuUsage, memoryUsage or networkRate also needs containers:read in the environment.",` +
		`"permissions":[{"grant":"environment","name":"containers:list","roles":["role_admin","role_deployer","role_editor","role_monitor","role_no_shell_editor","role_viewer"],"scope":"environment"}],` +
		`"roles":["role_admin","role_deployer","role_editor","role_monitor","role_no_shell_editor","role_viewer"]}`
	if got := marshal(t, d["requires"]); got != want {
		t.Errorf("requires =\n%s\nwant\n%s", got, want)
	}
	if access, _ := d["access"].(string); !strings.HasPrefix(access, "Needs the Arcane permission containers:list in the environment it acts on. Sorting") {
		t.Errorf("detail access = %q", access)
	}
	pub, err := read(t, cs, "arcane://tools/oidc.config")
	if err != nil {
		t.Fatal(err)
	}
	if got := marshal(t, pub["requires"]); got != `{"class":"public"}` {
		t.Errorf("public requires = %s", got)
	}
}

// A spec built outside the catalog (no access class) serves no access,
// in the list or the detail.
func TestAccess_NoneWithoutClass(t *testing.T) {
	cat, err := actioncatalog.Build([]toolutil.ActionSpec{{
		ID: "x.get", Domain: "x", Action: "get", OperationID: "op-get", Title: "Get x", Description: "Get x",
		InputSchema: map[string]any{"type": "object"},
		Handler: func(context.Context, *toolutil.Deps, *toolutil.ActionSpec, map[string]any) (*toolutil.Result, error) {
			return &toolutil.Result{}, nil
		},
	}}, actioncatalog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	cs := sessionOf(t, cat)
	d, err := read(t, cs, "arcane://tools/x.get")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := d["requires"]; ok {
		t.Errorf("detail serves requires: %v", d["requires"])
	}
	if _, ok := d["access"]; ok {
		t.Errorf("detail serves access: %v", d["access"])
	}
}

func marshal(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// sessionOf serves the manifest of cat on the dynamic surface.
func sessionOf(t *testing.T, cat *actioncatalog.Catalog) *mcp.ClientSession {
	t.Helper()
	server := mcp.NewServer(&mcp.Implementation{Name: "t", Version: "t"}, nil)
	manifest.Register(server, cat, config.SurfaceDynamic)
	st, ct := mcp.NewInMemoryTransports()
	ss, err := server.Connect(context.Background(), st, nil)
	if err != nil {
		t.Fatal(err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "c", Version: "t"}, nil).Connect(context.Background(), ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cs.Close()
		_ = ss.Wait()
	})
	return cs
}

// An action whose argument chooses the permission (a merged ?action=
// operation) serves every permission, as any other, and what each value
// of the argument needs with the built-in roles that hold that value's
// permissions only (D59); an action without an argument serves no
// byArgument (TestAccess_ListAndDetail).
func TestAccess_ByArgument(t *testing.T) {
	cs := session(t, config.SurfaceDynamic, actioncatalog.Options{})
	d, err := read(t, cs, "arcane://tools/network.container_attachment")
	if err != nil {
		t.Fatal(err)
	}
	req, ok := d["requires"].(map[string]any)
	if !ok {
		t.Fatalf("requires = %v", d["requires"])
	}
	roles := `["role_admin","role_editor","role_no_shell_editor"]`
	want := `{"argument":"action","values":[` +
		`{"permissions":["networks:connect"],"roles":` + roles + `,"value":"connect"},` +
		`{"permissions":["networks:disconnect"],"roles":` + roles + `,"value":"disconnect"}]}`
	if got := marshal(t, req["byArgument"]); got != want {
		t.Errorf("byArgument =\n%s\nwant\n%s", got, want)
	}
	if got := marshal(t, req["permissions"]); !strings.Contains(got, `"name":"networks:connect"`) || !strings.Contains(got, `"name":"networks:disconnect"`) {
		t.Errorf("permissions = %s", got)
	}

	// The roles of a value are those that hold its own permissions, not
	// all the action's.
	perm := func(name string, roles ...string) toolutil.Permission {
		return toolutil.Permission{Name: name, Scope: "environment", Resolved: toolutil.ResolvedEnvironment, Roles: roles}
	}
	cat, err := actioncatalog.Build([]toolutil.ActionSpec{{
		ID: "x.act", Domain: "x", Action: "act", OperationID: "op-act", Title: "Act on x", Description: "Act on x",
		InputSchema: map[string]any{"type": "object"},
		Access: toolutil.Access{
			Class: toolutil.AccessPermission, Credentials: []string{toolutil.CredentialAPIKey},
			Permissions: []toolutil.Permission{perm("x:read", "role_admin", "role_viewer"), perm("x:write", "role_admin")},
			Argument:    "mode",
			ByValue:     []toolutil.ValuePermissions{{Value: "look", Permissions: []string{"x:read"}}, {Value: "touch", Permissions: []string{"x:write"}}},
		},
		Handler: func(context.Context, *toolutil.Deps, *toolutil.ActionSpec, map[string]any) (*toolutil.Result, error) {
			return &toolutil.Result{}, nil
		},
	}}, actioncatalog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	x, err := read(t, sessionOf(t, cat), "arcane://tools/x.act")
	if err != nil {
		t.Fatal(err)
	}
	req, _ = x["requires"].(map[string]any)
	want = `{"argument":"mode","values":[` +
		`{"permissions":["x:read"],"roles":["role_admin","role_viewer"],"value":"look"},` +
		`{"permissions":["x:write"],"roles":["role_admin"],"value":"touch"}]}`
	if got := marshal(t, req["byArgument"]); got != want {
		t.Errorf("byArgument =\n%s\nwant\n%s", got, want)
	}
	if got := marshal(t, req["roles"]); got != `["role_admin"]` {
		t.Errorf("roles = %s", got)
	}
}
