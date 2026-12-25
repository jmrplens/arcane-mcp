// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/cmd/internal/arcanescan"
	"github.com/jmrplens/arcane-mcp/v3/internal/inventory"
	"github.com/jmrplens/arcane-mcp/v3/internal/openapi"
)

// The repository side of the tests: four operations (one public), an
// implemented Echo route, an admin action of two routes, a hidden Huma
// operation, and an allowlisted route.
const testSpec = `{"openapi":"3.1.0","security":[{"BearerAuth":[]},{"ApiKeyAuth":[]}],"paths":{
  "/agents/{id}/things": {"get": {"operationId": "list-things"}},
  "/login": {"post": {"operationId": "login", "security": []}},
  "/me": {"get": {"operationId": "me", "security": [{"BearerAuth":[]}]}},
  "/roles": {"post": {"operationId": "create-role"}},
  "/things/identity": {"get": {"operationId": "thing-identity"}}
}}`

const testActions = `list-things: {domain: thing, action: list}
login: {domain: auth, action: login}
me: {domain: auth, action: me}
create-role: {domain: role, action: create}
thing-identity: {domain: thing, action: identity}
`

const testExtra = `routes:
  - {id: ws-thing-logs, method: GET, path: "/agents/{id}/ws/things/{thingId}/logs", kind: websocket, domain: thing, action: logs, permission: things:read, source: backend/api/ws/handler.go, params: [{name: id, in: path, input: environmentId}, {name: thingId, in: path, input: thingId}]}
  - {id: pprof-index, method: GET, path: /debug/pprof/, kind: http, domain: diagnostics, action: pprof_index, permission: admin, source: backend/api/ws/diagnostics.go, params: []}
  - {id: pprof-index-bare, method: GET, path: /debug/pprof, kind: http, domain: diagnostics, action: pprof_index, permission: admin, source: backend/api/ws/diagnostics.go, params: []}
  - {id: health-ready, method: GET, path: /health/ready, kind: http, domain: server, action: ready, permission: public, source: backend/internal/health/module.go, params: []}
  - {id: tunnel, method: GET, path: /tunnel, kind: http, source: backend/internal/bootstrap/edge.go}
`

const testAllow = `allow:
  - {id: tunnel, reason: wire protocol}
`

const testNotes = `notes:
  - action: thing.list
    note: Sorting by size also needs things:write.
    sources: [backend/internal/thing/handler.go:12]
reviewed:
  - sources: [backend/internal/middleware/role.go:40]
    reason: The middleware itself.
middlewares:
  - {name: featureMiddleware, reason: A feature switch.}
`

func testInventory(t *testing.T) *inventory.Inventory {
	t.Helper()
	spec, err := openapi.Parse([]byte(testSpec))
	if err != nil {
		t.Fatal(err)
	}
	inv, err := inventory.LoadFrom(spec, []byte(testActions), []byte(testExtra), []byte(testAllow))
	if err != nil {
		t.Fatal(err)
	}
	return inv
}

func testNotesParsed(t *testing.T) *inventory.PermissionNotes {
	t.Helper()
	n, err := inventory.ParsePermissionNotes([]byte(testNotes))
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func testScan() *arcanescan.Result {
	return &arcanescan.Result{
		Routes: []arcanescan.Route{
			{Kind: arcanescan.KindHuma, OperationID: "list-things", Method: "GET", Path: "/agents/{id}/things", Auth: arcanescan.Auth{Permissions: []string{"things:read"}, Other: []string{"featureMiddleware"}, Credentials: arcanescan.AllCredentials}, Source: "backend/internal/thing/module.go:10"},
			{Kind: arcanescan.KindHuma, OperationID: "login", Method: "POST", Path: "/login", Auth: arcanescan.Auth{Public: true}, Source: "backend/internal/auth/module.go:5"},
			{Kind: arcanescan.KindHuma, OperationID: "me", Method: "GET", Path: "/me", Auth: arcanescan.Auth{Credentials: []string{arcanescan.CredentialSession}}, Source: "backend/internal/auth/module.go:9"},
			{Kind: arcanescan.KindHuma, OperationID: "create-role", Method: "POST", Path: "/roles", Auth: arcanescan.Auth{Admin: true, Credentials: arcanescan.AllCredentials}, Source: "backend/internal/role/module.go:3"},
			{Kind: arcanescan.KindHuma, OperationID: "health-ready", Method: "GET", Path: "/health/ready", Hidden: true, Auth: arcanescan.Auth{Public: true}, Source: "backend/internal/health/module.go:43"},
			{Kind: arcanescan.KindEcho, Method: "GET", Path: "/agents/{id}/ws/things/{thingId}/logs", Auth: arcanescan.Auth{SignedIn: true, Permissions: []string{"things:read"}, Credentials: arcanescan.AllCredentials}, Source: "backend/api/ws/handler.go:20"},
			{Kind: arcanescan.KindEcho, Method: "GET", Path: "/debug/pprof/", Auth: arcanescan.Auth{Admin: true, Credentials: arcanescan.AllCredentials}, Source: "backend/api/ws/diagnostics.go:69"},
			{Kind: arcanescan.KindEcho, Method: "GET", Path: "/debug/pprof", Auth: arcanescan.Auth{Admin: true, Credentials: arcanescan.AllCredentials}, Source: "backend/api/ws/diagnostics.go:68"},
			{Kind: arcanescan.KindHuma, OperationID: "thing-identity", Method: "GET", Path: "/things/identity", Auth: arcanescan.Auth{Permissions: []string{"things:read"}, Credentials: arcanescan.AllCredentials}, Source: "backend/internal/thing/module.go:11"},
		},
		Sites: []arcanescan.Site{
			{Source: "backend/internal/middleware/role.go:40", Func: "RequirePermission", Expr: "ps.Allows(perm, envID)"},
			{Source: "backend/internal/thing/handler.go:12", Func: "Handler.List", Expr: "ps.Allows(authz.PermThingsWrite, id)"},
		},
		RoleConstants: map[string]string{"BuiltInRoleAdmin": "role_admin", "BuiltInRoleViewer": "role_viewer"},
	}
}

func testVocab() *arcanescan.Vocabulary {
	return &arcanescan.Vocabulary{
		Permissions: []arcanescan.VocabPermission{{Name: "things:read", Scope: "env"}, {Name: "things:write", Scope: "env"}, {Name: "users:list", Scope: "global"}},
		Roles: map[string][]string{
			"role_admin":  {"things:read", "things:write", "users:list"},
			"role_viewer": {"users:list", "things:read", "things:read"},
		},
	}
}

func TestGenerate_EveryClass(t *testing.T) {
	p, err := generate(testInventory(t), testScan(), testVocab(), testNotesParsed(t), "v2.17.3")
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	out := string(p.Marshal())
	for _, want := range []string{
		"arcane: v2.17.3\n",
		"  things:read: {scope: environment, roles: [role_admin, role_viewer]}\n",
		"  things:write: {scope: environment, roles: [role_admin]}\n",
		"  users:list: {scope: global, roles: [role_admin, role_viewer]}\n",
		"  auth.login: {access: public, routes: [login], sources: [backend/internal/auth/module.go:5]}\n",
		"  auth.me: {access: authenticated, credentials: [session], routes: [me], sources: [backend/internal/auth/module.go:9]}\n",
		"  diagnostics.pprof_index: {access: admin, credentials: [api_key, session], routes: [pprof-index, pprof-index-bare], sources: [backend/api/ws/diagnostics.go:69, backend/api/ws/diagnostics.go:68]}\n",
		"  role.create: {access: admin, credentials: [api_key, session], routes: [create-role], sources: [backend/internal/role/module.go:3]}\n",
		"  server.ready: {access: public, routes: [health-ready], sources: [backend/internal/health/module.go:43]}\n",
		"  thing.identity: {access: permission, permissions: [things:read], global: [things:read], credentials: [api_key, session], routes: [thing-identity], sources: [backend/internal/thing/module.go:11]}\n",
		"  thing.list: {access: permission, permissions: [things:read], credentials: [api_key, environment_token, session], routes: [list-things], sources: [backend/internal/thing/module.go:10]}\n",
		"  thing.logs: {access: permission, permissions: [things:read], credentials: [api_key, environment_token, session], routes: [ws-thing-logs], sources: [backend/api/ws/handler.go:20]}\n",
		"# Credentials: 2 api_key+environment_token+session, 3 api_key+session, 1 session.\n# 1 with a permission only a global grant satisfies, 0 with permissions chosen\n# by an argument.\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
	if len(p.Actions) != 8 {
		t.Errorf("%d actions, want 8 (the allowlisted route is none)", len(p.Actions))
	}
}

func TestGenerate_Refusals(t *testing.T) {
	cases := map[string]struct {
		scan  func(r *arcanescan.Result)
		vocab func(v *arcanescan.Vocabulary)
		notes func(n *inventory.PermissionNotes)
		want  string
	}{
		"an operation the source does not register":   {scan: func(r *arcanescan.Result) { r.Routes = r.Routes[1:] }, want: "thing.list: operation list-things is not registered in Arcane's source"},
		"an operation at another path":                {scan: func(r *arcanescan.Result) { r.Routes[2].Path = "/me2" }, want: "operation me is GET /me in the vendored spec but GET /me2 in Arcane's source (backend/internal/auth/module.go:9)"},
		"an operation at another method":              {scan: func(r *arcanescan.Result) { r.Routes[2].Method = "PUT" }, want: "but PUT /me in Arcane's source"},
		"an operation registered twice":               {scan: func(r *arcanescan.Result) { r.Routes = append(r.Routes, r.Routes[2]) }, want: "operation me is registered twice in Arcane's source"},
		"an extra route the source does not register": {scan: func(r *arcanescan.Result) { r.Routes[5].Method = "POST" }, want: "thing.logs: extra route ws-thing-logs (GET /agents/{id}/ws/things/{thingId}/logs) is not registered"},
		"routes of one action that differ": {scan: func(r *arcanescan.Result) {
			r.Routes[7].Auth = arcanescan.Auth{SignedIn: true, Credentials: arcanescan.AllCredentials}
		}, want: "diagnostics.pprof_index: its routes need different access: admin at backend/api/ws/diagnostics.go:69, authenticated at backend/api/ws/diagnostics.go:68"},
		"routes of one action with other permissions": {scan: func(r *arcanescan.Result) {
			r.Routes[6].Auth = arcanescan.Auth{Admin: true, Permissions: []string{"users:list"}, Credentials: arcanescan.AllCredentials}
		}, want: "its routes need different access: admin users:list at"},
		"an agent-only action":      {scan: func(r *arcanescan.Result) { r.Routes[2].Auth = arcanescan.Auth{Sudo: true} }, want: "auth.me: its route needs Arcane's agent token (RequireSudo, backend/internal/auth/module.go:9)"},
		"an unreviewed middleware":  {scan: func(r *arcanescan.Result) { r.Routes[2].Auth.Other = []string{"newThing"} }, want: `auth.me: route me (backend/internal/auth/module.go:9) has middleware "newThing", which permission-notes.yaml has not reviewed`},
		"a stale middleware review": {scan: func(r *arcanescan.Result) { r.Routes[0].Auth.Other = nil }, want: `reviews middleware "featureMiddleware", which no catalog route has`},
		"an unanswered site": {scan: func(r *arcanescan.Result) {
			r.Sites = append(r.Sites, arcanescan.Site{Source: "backend/internal/x.go:7", Func: "F", Expr: "ps.IsGlobalAdmin()"})
		}, want: "in-handler check at backend/internal/x.go:7 (F: ps.IsGlobalAdmin()) is answered by no note or review"},
		"a citation where no site is":    {scan: func(r *arcanescan.Result) { r.Sites = r.Sites[:1] }, want: "the note of thing.list cites backend/internal/thing/handler.go:12, where Arcane's source has no in-handler check"},
		"a role the dumper does not map": {scan: func(r *arcanescan.Result) { r.RoleConstants["BuiltInRoleOwner"] = "role_owner" }, want: `built-in role BuiltInRoleOwner = "role_owner", which the permission dumper does not map`},
		"a role whose list the source changed": {scan: func(r *arcanescan.Result) {
			r.RoleLists = map[string][]string{"role_viewer": {"things:read"}}
		}, want: "the permission dumper gives built-in role role_viewer [things:read users:list], but Arcane's source gives it [things:read]"},
		"a role listed by hand whose list the scan does not find": {scan: func(r *arcanescan.Result) {
			r.RoleConstants["BuiltInRolePluginUser"] = "role_plugin_user"
		}, vocab: func(v *arcanescan.Vocabulary) { v.Roles["role_plugin_user"] = nil }, want: "lists the permissions of built-in role role_plugin_user by hand"},
		"a role Arcane no longer defines": {vocab: func(v *arcanescan.Vocabulary) { v.Roles["role_gone"] = nil }, want: `maps role "role_gone", which Arcane's pkg/authz no longer defines`},
		"an access extra-routes.yaml disagrees with": {scan: func(r *arcanescan.Result) {
			r.Routes[5].Auth = arcanescan.Auth{SignedIn: true, Permissions: []string{"things:write"}, Credentials: arcanescan.AllCredentials}
		}, want: `extra-routes.yaml declares "things:read" for ws-thing-logs`},
		"routes of one action that take other credentials": {scan: func(r *arcanescan.Result) {
			r.Routes[7].Auth.Credentials = []string{arcanescan.CredentialSession}
		}, want: "diagnostics.pprof_index: its routes take different credentials: [api_key environment_token session] at backend/api/ws/diagnostics.go:69, [session] at backend/api/ws/diagnostics.go:68"},
		"a note narrowing to a credential the routes do not take": {notes: func(n *inventory.PermissionNotes) {
			n.Notes = append(n.Notes, inventory.PermissionNote{Action: "auth.me", Note: "x", Credentials: []string{"api_key"}, Sources: []string{"backend/internal/auth/module.go:9"}})
		}, want: "auth.me: its note narrows the credentials to [api_key], but its routes take [session]"},
		"a narrowing note citing no line of the source": {notes: func(n *inventory.PermissionNotes) {
			n.Notes = append(n.Notes, inventory.PermissionNote{Action: "thing.logs", Note: "x", Credentials: []string{"environment_token"}, Sources: []string{"backend/internal/thing/service.go:30"}})
		}, want: "the note of thing.logs cites backend/internal/thing/service.go:30, which is no line of a Go file of Arcane's source"},
		"a note narrowing to an environment token that cannot succeed": {notes: func(n *inventory.PermissionNotes) {
			n.Notes = append(n.Notes, inventory.PermissionNote{Action: "thing.identity", Note: "x", Credentials: []string{"environment_token"}, Sources: []string{"backend/internal/thing/handler.go:12"}})
		}, want: "thing.identity: its note narrows the credentials to [environment_token], but its routes take [api_key session]"},
		"a permission the vocabulary lacks": {scan: func(r *arcanescan.Result) {
			r.Routes[0].Auth.Permissions = []string{"things:fly"}
		}, want: `thing.list needs "things:fly"`},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			scan, vocab, notes := testScan(), testVocab(), testNotesParsed(t)
			if c.scan != nil {
				c.scan(scan)
			}
			if c.vocab != nil {
				c.vocab(vocab)
			}
			if c.notes != nil {
				c.notes(notes)
			}
			_, err := generate(testInventory(t), scan, vocab, notes, "v2.17.3")
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("err = %v\nwant %q", err, c.want)
			}
		})
	}
}

// A note that narrows credentials narrows the entry, and its sources
// need only be lines of a file the scan read.
func TestGenerate_NarrowingNote(t *testing.T) {
	scan, notes := testScan(), testNotesParsed(t)
	scan.Lines = map[string]int{"backend/internal/thing/service.go": 30}
	notes.Notes = append(notes.Notes, inventory.PermissionNote{Action: "thing.logs", Note: "Only an environment token.", Credentials: []string{"environment_token"}, Sources: []string{"backend/internal/thing/service.go:30"}})
	p, err := generate(testInventory(t), scan, testVocab(), notes, "v2.17.3")
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	if got := p.Actions["thing.logs"].Credentials; strings.Join(got, " ") != "environment_token" {
		t.Errorf("credentials %v", got)
	}
}

func TestDiff(t *testing.T) {
	old := &inventory.Permissions{
		Arcane: "v1.0.0",
		Vocabulary: map[string]inventory.PermissionInfo{
			"a:read": {Scope: "global", Roles: []string{"role_admin"}},
			"b:read": {Scope: "global", Roles: []string{"role_admin"}},
			"same":   {Scope: "global", Roles: []string{"role_admin"}},
			"typed":  {Scope: "environment", Roles: []string{"role_admin"}, ResourceTypes: []string{"project"}},
		},
		Actions: map[string]inventory.ActionAccess{
			"x.get":   {Access: "permission", Permissions: []string{"a:read"}, Sources: []string{"backend/x.go:1"}},
			"x.gone":  {Access: "public"},
			"x.moved": {Access: "admin", Sources: []string{"backend/x.go:1"}},
			"x.same":  {Access: "admin", Sources: []string{"backend/x.go:2"}},
		},
	}
	gen := &inventory.Permissions{
		Arcane: "v1.1.0",
		Vocabulary: map[string]inventory.PermissionInfo{
			"a:read": {Scope: "environment", Roles: []string{"role_admin"}, ResourceTypes: []string{"project"}},
			"c:read": {Scope: "global", Roles: []string{"role_admin"}},
			"same":   {Scope: "global", Roles: []string{"role_admin"}},
			"typed":  {Scope: "environment", Roles: []string{"role_admin"}, ResourceTypes: []string{"project", "volume"}},
		},
		Actions: map[string]inventory.ActionAccess{
			"x.get":   {Access: "permission", Permissions: []string{"a:read", "c:read"}, Sources: []string{"backend/x.go:1"}},
			"x.new":   {Access: "authenticated"},
			"x.moved": {Access: "admin", Sources: []string{"backend/x.go:9"}},
			"x.same":  {Access: "admin", Sources: []string{"backend/x.go:2"}},
		},
	}
	got := strings.Join(diff(old, gen), "\n")
	want := strings.Join([]string{
		"release: v1.0.0 -> v1.1.0",
		"permission a:read: global [role_admin] -> environment [role_admin] on [project]",
		"permission b:read: gone",
		"permission c:read: new (global, roles [role_admin])",
		"permission typed: environment [role_admin] on [project] -> environment [role_admin] on [project volume]",
		"action x.get: permission a:read -> permission a:read+c:read",
		"action x.gone: gone",
		"action x.moved: registered at [backend/x.go:9] (was [backend/x.go:1])",
		"action x.new: new, authenticated",
	}, "\n")
	if got != want {
		t.Errorf("diff\n%s\nwant\n%s", got, want)
	}
	if d := diff(gen, gen); len(d) != 0 {
		t.Errorf("no change reported %v", d)
	}
	roles := &inventory.Permissions{Arcane: gen.Arcane, Vocabulary: map[string]inventory.PermissionInfo{"same": {Scope: "global", Roles: []string{"role_admin", "role_viewer"}}}}
	same := &inventory.Permissions{Arcane: gen.Arcane, Vocabulary: map[string]inventory.PermissionInfo{"same": {Scope: "global", Roles: []string{"role_admin"}}}}
	if got := diff(same, roles); len(got) != 1 || got[0] != "permission same: global [role_admin] -> global [role_admin role_viewer]" {
		t.Errorf("a role change: %v", got)
	}
}

// --- the command, on a repository root and a small Arcane checkout ---

// writeFiles writes files (slash paths) under root.
func writeFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func repoRoot(t *testing.T, permissions string) string {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		"api/arcane.openapi.json": testSpec, "api/actions.yaml": testActions, "api/extra-routes.yaml": testExtra,
		"api/coverage-allowlist.yaml": testAllow, "api/ARCANE_VERSION": "v2.17.3\n", "api/permission-notes.yaml": testNotes,
	}
	if permissions != "" {
		files["api/permissions.yaml"] = permissions
	}
	writeFiles(t, root, files)
	if err := os.MkdirAll(filepath.Join(root, "internal", "tools"), 0o750); err != nil {
		t.Fatal(err)
	}
	return root
}

// readTable is the Go table written under root.
func readTable(t *testing.T, root string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(tablePath)))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// arcaneCheckout is a checkout whose source registers what testScan
// describes, with a pkg/authz the dumper can run offline.
func arcaneCheckout(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		"backend/go.mod":     "module github.com/getarcaneapp/arcane/backend/v2\n\ngo 1.21\n",
		"backend/api/api.go": "package api\n\nimport \"github.com/danielgtaylor/huma/v2\"\n\nfunc Config() {\n\tc := huma.DefaultConfig(\"Arcane\", \"1\")\n\tc.Security = []map[string][]string{{\"BearerAuth\": {}}, {\"ApiKeyAuth\": {}}}\n}\n",
		"backend/pkg/authz/authz.go": `package authz

const (
	BuiltInRoleAdmin         = "role_admin"
	BuiltInRoleEditor        = "role_editor"
	BuiltInRoleNoShellEditor = "role_no_shell_editor"
	BuiltInRoleDeployer      = "role_deployer"
	BuiltInRoleMonitor       = "role_monitor"
	BuiltInRoleViewer        = "role_viewer"
	BuiltInRolePluginUser    = "role_plugin_user"
	PermThingsRead           = "things:read"
	PermPluginsList          = "things:read"
	PermPluginsRead          = "things:read"
	PermPluginsExecute       = "things:write"
)

type PermissionCatalogAction struct{ Key, Permission, Label, Description string }

type PermissionCatalogResource struct {
	Key, Label, Scope string
	Actions           []PermissionCatalogAction
}

func PermissionCatalog() []PermissionCatalogResource {
	return []PermissionCatalogResource{{"things", "Things", "env", []PermissionCatalogAction{{Key: "read", Permission: "things:read"}, {Key: "write", Permission: "things:write"}}}}
}

func AllPermissions() []string                  { return []string{"things:read", "things:write"} }
func BuiltInEditorPermissions() []string        { return []string{"things:read"} }
func BuiltInNoShellEditorPermissions() []string { return nil }
func BuiltInDeployerPermissions() []string      { return nil }
func BuiltInMonitorPermissions() []string       { return nil }
func BuiltInViewerPermissions() []string        { return []string{"things:read"} }
func ResourceTypesForPermission(string) []string { return nil }
`,
		"backend/internal/middleware/role.go": `package middleware

func RequirePermission(api any, perm string) any { return nil }
func RequireGlobalAdmin(api any) any             { return nil }
func RequireEchoPermission(perm string) any      { return nil }

func check(ps *PermissionSet) bool {
	return ps.Allows("things:read", "")
}
`,
		"backend/internal/thing/module.go": `package thing

import (
	"github.com/danielgtaylor/huma/v2"

	"github.com/getarcaneapp/arcane/backend/v2/internal/middleware"
	"github.com/getarcaneapp/arcane/backend/v2/pkg/authz"
)

func Register(api huma.API, featureMiddleware huma.Middlewares) {
	middleware.RegisterWithPermission(api, huma.Operation{OperationID: "list-things", Method: "GET", Path: "/agents/{id}/things", Middlewares: featureMiddleware}, authz.PermThingsRead, nil)
	huma.Register(api, huma.Operation{OperationID: "login", Method: "POST", Path: "/login", Security: []map[string][]string{}}, nil)
	huma.Register(api, huma.Operation{OperationID: "me", Method: "GET", Path: "/me", Security: []map[string][]string{{"BearerAuth": {}}}}, nil)
	huma.Register(api, huma.Operation{OperationID: "create-role", Method: "POST", Path: "/roles", Middlewares: middleware.RequireGlobalAdmin(api)}, nil); middleware.RegisterWithPermission(api, huma.Operation{OperationID: "thing-identity", Method: "GET", Path: "/things/identity"}, authz.PermThingsRead, nil)
	huma.Register(api, huma.Operation{OperationID: "health-ready", Method: "GET", Path: "/health/ready", Hidden: true, Security: []map[string][]string{}}, nil)
}

func list(ps *authz.PermissionSet) bool {
	return ps.Allows(authz.PermThingsRead, "")
}

var seeded = map[string][]string{authz.BuiltInRolePluginUser: []string{authz.PermPluginsExecute, authz.PermPluginsList}}
`,
		"backend/api/ws/handler.go": `package ws

import "github.com/getarcaneapp/arcane/backend/v2/internal/middleware"

func Setup(group *echo.Group, auth *A) {
	ws := group.Group("/agents/:id/ws", auth.WithAdminNotRequired().Add())
	ws.GET("/things/:thingId/logs", nil, middleware.RequireEchoPermission("things:read"))
	pprof := group.Group("/debug/pprof", auth.WithAdminRequired().Add())
	pprof.GET("", nil)
	pprof.GET("/", nil)
}
`,
	})
	return root
}

// checkoutNotes answers the two sites of arcaneCheckout.
const checkoutNotes = `notes:
  - action: thing.list
    note: Also checks things:read itself.
    sources: [backend/internal/thing/module.go:19]
reviewed:
  - sources: [backend/internal/middleware/role.go:8]
    reason: The middleware itself.
middlewares:
  - {name: featureMiddleware, reason: A feature switch.}
`

func runMain(t *testing.T, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code = realMain(context.Background(), args, &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestRealMain_WritesThenChecksAgainstACheckout(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "-mod=mod")
	root := repoRoot(t, "")
	writeFiles(t, root, map[string]string{"api/permission-notes.yaml": checkoutNotes})
	arcane := arcaneCheckout(t)
	code, stdout, stderr := runMain(t, "-root", root, "-arcane", arcane)
	if code != 0 {
		t.Fatalf("write: exit %d: %s", code, stderr)
	}
	if !strings.Contains(stdout, "permissions.yaml: 8 actions, 2 permissions, from Arcane v2.17.3") {
		t.Errorf("stdout %q", stdout)
	}
	written, err := os.ReadFile(filepath.Join(root, "api", "permissions.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"  thing.logs: {access: permission, permissions: [things:read], credentials: [api_key, environment_token, session], routes: [ws-thing-logs], sources: [backend/api/ws/handler.go:7]}\n",
		"  auth.me: {access: authenticated, credentials: [session], routes: [me], sources: [backend/internal/thing/module.go:13]}\n",
		"  thing.identity: {access: permission, permissions: [things:read], global: [things:read], credentials: [api_key, session], routes: [thing-identity], sources: [backend/internal/thing/module.go:14]}\n",
	} {
		if !strings.Contains(string(written), want) {
			t.Errorf("missing %q in\n%s", want, written)
		}
	}
	if !strings.Contains(stdout, tablePath+": 8 actions, 1 notes") {
		t.Errorf("stdout %q", stdout)
	}
	if table := readTable(t, root); !strings.Contains(table, `{ID: "thing.logs", Class: toolutil.AccessPermission, Permissions: []string{permThingsRead}, Credentials: []string{toolutil.CredentialAPIKey, toolutil.CredentialEnvironmentToken, toolutil.CredentialSession}},`) ||
		!strings.Contains(table, `{ID: "thing.identity", Class: toolutil.AccessPermission, Permissions: []string{permThingsRead}, Global: []string{permThingsRead}, Credentials: []string{toolutil.CredentialAPIKey, toolutil.CredentialSession}},`) ||
		!strings.Contains(table, `{Action: "thing.list", Note: "Also checks things:read itself."},`) {
		t.Errorf("table\n%s", table)
	}
	if code, _, stderr = runMain(t, "-root", root, "-arcane", arcane, "-check"); code != 0 {
		t.Errorf("check after write: exit %d: %s", code, stderr)
	}
	if code, _, stderr = runMain(t, "-root", root, "-check"); code != 0 {
		t.Errorf("check without a checkout: exit %d: %s", code, stderr)
	}
	if code, stdout, _ = runMain(t, "-root", root, "-arcane", arcane); code != 0 || stdout != "" {
		t.Errorf("a second write: exit %d, stdout %q (nothing to change)", code, stdout)
	}

	// A newer release at the same source: -check reports the change.
	code, stdout, stderr = runMain(t, "-root", root, "-arcane", arcane, "-check", "-version", "v2.18.0")
	if code != 1 || !strings.Contains(stdout, "release: v2.17.3 -> v2.18.0") || !strings.Contains(stderr, "differs from Arcane v2.18.0's source") {
		t.Errorf("check at another release: exit %d\n%s\n%s", code, stdout, stderr)
	}

	// A committed file that is not YAML: the check still says what changes.
	writeFiles(t, root, map[string]string{"api/permissions.yaml": "{"})
	code, stdout, _ = runMain(t, "-root", root, "-arcane", arcane, "-check")
	if code != 1 || !strings.Contains(stdout, "action thing.list: new, permission things:read") {
		t.Errorf("check of an unreadable file: exit %d\n%s", code, stdout)
	}
}

// The table edited by hand: both checks refuse it, a write restores it.
func TestRealMain_AnEditedTable(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "-mod=mod")
	root := repoRoot(t, "")
	writeFiles(t, root, map[string]string{"api/permission-notes.yaml": checkoutNotes})
	arcane := arcaneCheckout(t)
	if code, _, stderr := runMain(t, "-root", root, "-arcane", arcane); code != 0 {
		t.Fatalf("write: exit %d: %s", code, stderr)
	}
	table := readTable(t, root)
	writeFiles(t, root, map[string]string{tablePath: strings.Replace(table, "toolutil.AccessPermission", "toolutil.AccessPublic", 1)})
	if code, _, stderr := runMain(t, "-root", root, "-arcane", arcane, "-check"); code != 1 || !strings.Contains(stderr, "run make gen-access-table") {
		t.Errorf("check of an edited table: exit %d: %s", code, stderr)
	}
	if code, _, stderr := runMain(t, "-root", root, "-check"); code != 1 || !strings.Contains(stderr, "run make gen-access-table") {
		t.Errorf("check of an edited table without a checkout: exit %d: %s", code, stderr)
	}
	if code, stdout, _ := runMain(t, "-root", root, "-arcane", arcane); code != 0 || stdout != tablePath+": 8 actions, 1 notes\n" || readTable(t, root) != table {
		t.Errorf("a write after the edit: exit %d, stdout %q", code, stdout)
	}
}

func TestRealMain_CheckoutRefusals(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "-mod=mod")
	arcane := arcaneCheckout(t)
	root := repoRoot(t, "")
	code, _, stderr := runMain(t, "-root", root, "-arcane", arcane)
	if code != 1 || !strings.Contains(stderr, "in-handler check at backend/internal/thing/module.go:19") {
		t.Errorf("unanswered sites: exit %d: %s", code, stderr)
	}
	if _, err := os.Stat(filepath.Join(root, "api", "permissions.yaml")); err == nil {
		t.Error("a refused generation wrote the file")
	}
	writeFiles(t, arcane, map[string]string{"backend/internal/broken/x.go": "package x\nfunc {"})
	if code, _, _ = runMain(t, "-root", root, "-arcane", arcane); code != 1 {
		t.Errorf("a source that does not parse: exit %d", code)
	}
	arcane = arcaneCheckout(t)
	writeFiles(t, root, map[string]string{"api/permission-notes.yaml": checkoutNotes})
	if code, _, stderr = runMain(t, "-root", root, "-arcane", arcane, "-go", filepath.Join(t.TempDir(), "no-go")); code != 1 || !strings.Contains(stderr, "permission dumper") {
		t.Errorf("no go command: exit %d: %s", code, stderr)
	}
}

func TestRealMain_CheckWithoutCheckout(t *testing.T) {
	good, err := generate(testInventory(t), testScan(), testVocab(), testNotesParsed(t), "v2.17.3")
	if err != nil {
		t.Fatal(err)
	}
	out := string(good.Marshal())
	table, err := renderTable(good, testNotesParsed(t))
	if err != nil {
		t.Fatal(err)
	}
	root := repoRoot(t, out)
	writeFiles(t, root, map[string]string{tablePath: string(table)})
	if code, _, stderr := runMain(t, "-root", root, "-check"); code != 0 {
		t.Errorf("a good file: exit %d: %s", code, stderr)
	}
	// The attack: a table that says less than the YAML (an action made
	// public by hand) would be served. make check refuses it.
	writeFiles(t, root, map[string]string{tablePath: strings.Replace(string(table), "toolutil.AccessAdmin", "toolutil.AccessPublic", 1)})
	if code, _, stderr := runMain(t, "-root", root, "-check"); code != 1 || !strings.Contains(stderr, tablePath+" is not api/permissions.yaml and api/permission-notes.yaml as cmd/gen_permissions writes them") {
		t.Errorf("an edited table: exit %d: %s", code, stderr)
	}
	if code, _, stderr := runMain(t, "-root", repoRoot(t, out), "-check"); code != 1 || !strings.Contains(stderr, "run make gen-access-table") {
		t.Errorf("no table: exit %d: %s", code, stderr)
	}
	code, _, stderr := runMain(t, "-root", repoRoot(t, out+"# a comment\n"), "-check")
	if code != 1 || !strings.Contains(stderr, "is not as cmd/gen_permissions writes it") {
		t.Errorf("an edited file: exit %d: %s", code, stderr)
	}
	code, _, stderr = runMain(t, "-root", repoRoot(t, strings.Replace(out, "arcane: v2.17.3", "arcane: v2.17.2", 1)), "-check")
	if code != 1 || !strings.Contains(stderr, `generated from Arcane "v2.17.2", the vendored release is "v2.17.3"`) {
		t.Errorf("another release: exit %d: %s", code, stderr)
	}
	code, _, stderr = runMain(t, "-root", repoRoot(t, ""), "-check")
	if code != 1 || !strings.Contains(stderr, "api/permissions.yaml is missing") {
		t.Errorf("no file: exit %d: %s", code, stderr)
	}
	code, _, stderr = runMain(t, "-root", repoRoot(t, "actions: ["), "-check")
	if code != 1 || !strings.Contains(stderr, "permissions.yaml") {
		t.Errorf("a bad file: exit %d: %s", code, stderr)
	}
}

// Without a checkout and without -check, the table is written from the
// committed files, once they pass the check, and nothing else is written.
func TestRealMain_WritesTheTableWithoutCheckout(t *testing.T) {
	good, err := generate(testInventory(t), testScan(), testVocab(), testNotesParsed(t), "v2.17.3")
	if err != nil {
		t.Fatal(err)
	}
	out := string(good.Marshal())
	root := repoRoot(t, out)
	code, stdout, stderr := runMain(t, "-root", root)
	if code != 0 || stdout != tablePath+": 8 actions, 1 notes\n" {
		t.Fatalf("write: exit %d, stdout %q: %s", code, stdout, stderr)
	}
	want, err := renderTable(good, testNotesParsed(t))
	if err != nil {
		t.Fatal(err)
	}
	if readTable(t, root) != string(want) {
		t.Errorf("table\n%s", readTable(t, root))
	}
	if code, stdout, _ = runMain(t, "-root", root); code != 0 || stdout != "" {
		t.Errorf("a second write: exit %d, stdout %q (nothing to change)", code, stdout)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "api", "permissions.yaml")); string(b) != out {
		t.Error("the table write changed permissions.yaml")
	}

	// A committed file that fails the check: no table is written.
	root = repoRoot(t, out+"# a comment\n")
	if code, _, stderr = runMain(t, "-root", root); code != 1 || !strings.Contains(stderr, "is not as cmd/gen_permissions writes it") {
		t.Errorf("an edited file: exit %d: %s", code, stderr)
	}
	if _, err = os.Stat(filepath.Join(root, filepath.FromSlash(tablePath))); err == nil {
		t.Error("a refused file gave a table")
	}

	// A root without internal/tools: the write fails and says where.
	root = repoRoot(t, out)
	if err = os.RemoveAll(filepath.Join(root, "internal")); err != nil {
		t.Fatal(err)
	}
	if code, _, stderr = runMain(t, "-root", root); code != 1 || !strings.Contains(stderr, "write "+tablePath) {
		t.Errorf("no internal/tools: exit %d: %s", code, stderr)
	}
}

func TestRenderTable_Refusals(t *testing.T) {
	good, err := generate(testInventory(t), testScan(), testVocab(), testNotesParsed(t), "v2.17.3")
	if err != nil {
		t.Fatal(err)
	}
	notes := testNotesParsed(t)
	twice := &inventory.PermissionNotes{Notes: append(append([]inventory.PermissionNote(nil), notes.Notes...), notes.Notes...)}
	if _, err = renderTable(good, twice); err == nil || !strings.Contains(err.Error(), "two notes for") {
		t.Errorf("two notes: %v", err)
	}
	c := good.Actions["thing.list"]
	c.Credentials = []string{"cookie"}
	good.Actions["thing.list"] = c
	if _, err = renderTable(good, notes); err == nil || !strings.Contains(err.Error(), `thing.list takes credential "cookie", which is no credential`) {
		t.Errorf("an unknown credential: %v", err)
	}
	a := good.Actions["thing.list"]
	a.Access = "root"
	good.Actions["thing.list"] = a
	if _, err = renderTable(good, notes); err == nil || !strings.Contains(err.Error(), `thing.list has access "root", which is no access class`) {
		t.Errorf("an unknown class: %v", err)
	}
}

// A note's whole_environment reaches the table, and only on that note.
func TestRenderTable_WholeEnvironment(t *testing.T) {
	good, err := generate(testInventory(t), testScan(), testVocab(), testNotesParsed(t), "v2.17.3")
	if err != nil {
		t.Fatal(err)
	}
	notes := testNotesParsed(t)
	plain, err := renderTable(good, notes)
	if err != nil {
		t.Fatal(err)
	}
	notes.Notes[0].WholeEnvironment = true
	flagged, err := renderTable(good, notes)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(plain), "WholeEnvironment") || strings.Count(string(flagged), "WholeEnvironment: true") != 1 {
		t.Errorf("plain:\n%s\nflagged:\n%s", plain, flagged)
	}
}

// A permission no built-in role holds is written as nil roles, which the
// table's reader takes as none.
func TestRenderTable_APermissionNoRoleHolds(t *testing.T) {
	good, err := generate(testInventory(t), testScan(), testVocab(), testNotesParsed(t), "v2.17.3")
	if err != nil {
		t.Fatal(err)
	}
	good.Vocabulary["things:orphan"] = inventory.PermissionInfo{Scope: inventory.ScopeGlobal}
	src, err := renderTable(good, testNotesParsed(t))
	if err != nil || !strings.Contains(string(src), `{Name: permThingsOrphan, Scope: "global", Roles: nil},`) {
		t.Errorf("err %v\n%s", err, src)
	}
}

func TestRealMain_Usage(t *testing.T) {
	if code, _, stderr := runMain(t, "-root", t.TempDir(), "-check"); code != 1 || !strings.Contains(stderr, "read arcane.openapi.json") {
		t.Errorf("no repository: exit %d: %s", code, stderr)
	}
	if code, _, _ := runMain(t, "-nope"); code != 2 {
		t.Errorf("a bad flag: exit %d", code)
	}
}

func TestReadRepo_Refusals(t *testing.T) {
	for _, name := range []string{"arcane.openapi.json", "actions.yaml", "extra-routes.yaml", "coverage-allowlist.yaml", "ARCANE_VERSION", "permission-notes.yaml"} {
		root := repoRoot(t, "")
		if err := os.Remove(filepath.Join(root, "api", name)); err != nil {
			t.Fatal(err)
		}
		if _, err := readRepo(root); err == nil || !strings.Contains(err.Error(), "read "+name) {
			t.Errorf("without %s: %v", name, err)
		}
	}
	bad := map[string]string{
		"api/arcane.openapi.json":   "{",
		"api/actions.yaml":          "list-things: [",
		"api/permission-notes.yaml": "notes: {",
	}
	for name, body := range bad {
		root := repoRoot(t, "")
		writeFiles(t, root, map[string]string{name: body})
		if _, err := readRepo(root); err == nil {
			t.Errorf("a bad %s read", name)
		}
	}
	root := repoRoot(t, "")
	if err := os.MkdirAll(filepath.Join(root, "api", "permissions.yaml"), 0o750); err != nil {
		t.Fatal(err)
	}
	if _, err := readRepo(root); err == nil || !strings.Contains(err.Error(), "read permissions.yaml") {
		t.Errorf("a permissions.yaml that cannot be read: %v", err)
	}
	root = repoRoot(t, "")
	if err := os.MkdirAll(filepath.Join(root, filepath.FromSlash(tablePath)), 0o750); err != nil {
		t.Fatal(err)
	}
	if _, err := readRepo(root); err == nil || !strings.Contains(err.Error(), "read "+tablePath) {
		t.Errorf("a table that cannot be read: %v", err)
	}
}

func TestEmbeddedFiles_PassTheCheck(t *testing.T) {
	if code, _, stderr := runMain(t, "-root", filepath.Join("..", ".."), "-check"); code != 0 {
		t.Errorf("the repository's own files: exit %d: %s", code, stderr)
	}
}
