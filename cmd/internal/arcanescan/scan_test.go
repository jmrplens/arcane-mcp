// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package arcanescan

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// writeTree writes files (slash paths) under a temporary directory and
// returns it.
func writeTree(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, body := range files {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

const backendMod = "module github.com/getarcaneapp/arcane/backend/v2\n\ngo 1.21\n"

// apiConfig assigns the API's default Security as Arcane's backend/api
// does: the operations without one of their own inherit it.
const apiConfig = `package api

import "github.com/danielgtaylor/huma/v2"

func Config() {
	humaConfig := huma.DefaultConfig("Arcane", "1")
	humaConfig.Security = []map[string][]string{
		{"BearerAuth": {}},
		{"ApiKeyAuth": {}},
	}
}
`

// fixture is a small Arcane: the registration helpers as Arcane writes
// them, and one registration of every shape the scan reads.
var fixture = map[string]string{
	"backend/go.mod":     backendMod,
	"backend/api/api.go": apiConfig,
	"types/go.mod":       "module github.com/getarcaneapp/arcane/types/v2\n\ngo 1.21\n",
	"types/paths/paths.go": `package paths

const Base = "/environments/{id}/things"
`,
	"backend/pkg/authz/permissions.go": `package authz

const (
	BuiltInRoleAdmin  = "role_admin"
	BuiltInRoleViewer = "role_viewer"

	PermThingsRead  = "things:read"
	PermThingsWrite = "things:write"
	PermDiag        = "diagnostics:read"
)

// A check inside pkg/authz is its implementation, never a site.
func (p *PermissionSet) Check() bool { return p.Allows("x", "") }

type PermissionSet struct{}

func (p *PermissionSet) Allows(string, string) bool { return true }
`,
	"backend/internal/middleware/role.go": `package middleware

import "github.com/danielgtaylor/huma/v2"

func RegisterWithPermission[I, O any](api huma.API, op huma.Operation, perm string, h func()) {
	op.Middlewares = append(op.Middlewares, RequirePermission(api, perm)...)
	huma.Register(api, op, h)
}

func RequirePermission(api huma.API, perm string) huma.Middlewares { return nil }
func RequireGlobalAdmin(api huma.API) huma.Middlewares          { return nil }
func RequireSudo(api huma.API) huma.Middlewares                 { return nil }
func RequireEchoPermission(perm string) any                     { return nil }
func PerIPRateLimit(a, b int) any                               { return nil }
`,
	"backend/pkg/utils/handlerutil/handlerutil.go": `package handlerutil

import (
	"github.com/danielgtaylor/huma/v2"

	"github.com/getarcaneapp/arcane/backend/v2/internal/middleware"
)

func RegisterSecured[I, O any](api huma.API, op huma.Operation, permission string, h func()) {
	op.Security = DefaultOperationSecurity()
	middleware.RegisterWithPermission(api, op, permission, h)
}

func Operation(operationID, method, path, summary, description string, tags ...string) huma.Operation {
	return huma.Operation{OperationID: operationID, Method: method, Path: path, Summary: summary}
}

func DefaultOperationSecurity() []map[string][]string {
	return []map[string][]string{{"BearerAuth": {}}, {"ApiKeyAuth": {}}}
}
`,
	"backend/internal/thing/module.go": `package thing

import (
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/sse"

	"github.com/getarcaneapp/arcane/backend/v2/internal/middleware"
	"github.com/getarcaneapp/arcane/backend/v2/pkg/authz"
	hu "github.com/getarcaneapp/arcane/backend/v2/pkg/utils/handlerutil"
	"github.com/getarcaneapp/arcane/types/v2/paths"
)

const localPath = "/local"

func securedOp(id, method, path string) huma.Operation {
	op := hu.Operation(id, method, path, "", "")
	op.Security = hu.DefaultOperationSecurity()
	return op
}

func Register(api huma.API, feature huma.Middlewares) {
	adminOnly := middleware.RequireGlobalAdmin(api)
	public := []map[string][]string{}
	base := paths.Base

	middleware.RegisterWithPermission(api, huma.Operation{
		OperationID: "list-things",
		Method:      http.MethodGet,
		Path:        base,
	}, authz.PermThingsRead, nil)

	hu.RegisterSecured(api, hu.Operation("get-thing", http.MethodGet, base+"/{thingId}", "", ""), authz.PermThingsRead, nil)

	huma.Register(api, huma.Operation{
		OperationID: "update-thing",
		Method:      "PUT",
		Path:        base + "/{thingId}",
		Middlewares: middleware.RequirePermission(api, authz.PermThingsWrite),
	}, nil)

	huma.Register(api, &huma.Operation{OperationID: "admin-thing", Method: "POST", Path: localPath, Middlewares: adminOnly}, nil)

	middleware.RegisterWithPermission(api, huma.Operation{OperationID: "backup-thing", Method: "POST", Path: "/backup", Middlewares: adminOnly}, "things:backup", nil)

	huma.Register(api, huma.Operation{OperationID: "login", Method: "POST", Path: "/login", Security: []map[string][]string{}}, nil)
	huma.Register(api, huma.Operation{OperationID: "login-begin", Method: "POST", Path: "/login/begin", Security: public}, nil)
	hu.RegisterSecured(api, huma.Operation{OperationID: "secured-public", Method: "GET", Path: "/sp", Security: public}, "things:read", nil)
	huma.Register(api, huma.Operation{OperationID: "me", Method: "GET", Path: "/me"}, nil)
	huma.Register(api, huma.Operation{OperationID: "agent-only", Method: "GET", Path: "/agent", Middlewares: middleware.RequireSudo(api)}, nil)
	huma.Register(api, huma.Operation{OperationID: "ready", Method: "GET", Path: "/ready", Hidden: true, Security: public}, nil)

	updateOp := hu.Operation("update-workspace", http.MethodPut, base+"/workspace", "", "")
	updateOp.Middlewares = append(updateOp.Middlewares, middleware.RequirePermission(api, authz.PermThingsWrite)...)
	huma.Register(api, updateOp, nil)

	huma.Register(api, securedOp("helper-op", "DELETE", "/helper"), nil)

	huma.Register(api, huma.Operation{OperationID: "featured", Method: "GET", Path: "/featured", Middlewares: feature}, nil)
	huma.Register(api, huma.Operation{OperationID: "inline", Method: "GET", Path: "/inline", Middlewares: huma.Middlewares{func(ctx huma.Context, next func(huma.Context)) { next(ctx) }}}, nil)
	huma.Register(api, huma.Operation{OperationID: "nil-mw", Method: "GET", Path: "/nil", Middlewares: nil}, nil)

	sse.Register(api, huma.Operation{OperationID: "stream", Method: http.MethodGet, Path: "/stream"}, map[string]any{}, nil)
}
`,
	"backend/internal/thing/checks.go": `package thing

import "github.com/getarcaneapp/arcane/backend/v2/pkg/authz"

type handler struct{}

func requireThingPermissionInternal() error { return nil }
func (h *handler) requireOtherPermissionsInternal() error { return nil }

func (h *handler) Update(ps *authz.PermissionSet) error {
	if !ps.Allows(authz.PermThingsWrite, "0") {
		return nil
	}
	if ps.AllowsAny(authz.PermThingsRead) || ps.IsGlobalAdmin() {
		return nil
	}
	if err := requireThingPermissionInternal(); err != nil {
		return err
	}
	return h.requireOtherPermissionsInternal()
}
`,
	"backend/internal/thing/checks_test.go": `package thing

func ignored(ps interface{ Allows(string, string) bool }) bool { return ps.Allows("x", "") }
`,
	"backend/api/ws/handler.go": `package ws

import (
	"github.com/labstack/echo/v5"

	"github.com/getarcaneapp/arcane/backend/v2/internal/middleware"
	"github.com/getarcaneapp/arcane/backend/v2/pkg/authz"
)

type route struct {
	path    string
	handler echo.HandlerFunc
	perm    string
}

type H struct{}

func (h *H) proxiedRoutes() []route {
	return []route{
		{"/things/:thingId/logs", nil, authz.PermThingsRead},
		{path: "/stats", perm: authz.PermThingsWrite},
	}
}

func Setup(group *echo.Group, e *echo.Echo, auth *AuthMiddleware, h *H, client *Client, signals map[string]bool, pm *PermissionMatcher) {
	ws := group.Group("/environments/:id/ws", auth.WithAdminNotRequired().Add())
	for _, r := range h.proxiedRoutes() {
		ws.GET(r.path, r.handler, middleware.RequireEchoPermission(r.perm))
	}
	diag := group.Group("/diagnostics", auth.WithAdminNotRequired().Add(), middleware.RequireEchoPermission(authz.PermDiag))
	diag.GET("/stream", nil)
	pprof := group.Group("/debug/pprof", auth.WithAdminRequired().Add())
	pprof.GET("", nil)
	pprof.GET("/:name", nil)
	group.POST("/webhooks/trigger/:token", nil, middleware.PerIPRateLimit(1, 1))
	for signal := range signals {
		group.POST("/telemetry/"+signal, nil)
	}
	apiGroup := e.Group("/api")
	apiGroup.GET("/docs", nil)
	apiGroup.GET("/files/*", nil)
	used := group.Group("/used")
	used.Use(auth.WithAdminRequired().Add())
	used.DELETE("/x", nil)
	group.PUT("/odd", nil, auth.Add(), somethingElse())
	client.GET("https://example.com", nil)
	group.Add("PATCH", "/added", nil, auth.WithAdminRequired().Add())
	group.Add("HEAD", "/added", h.Head)
	pm.Add("GET", "/ws/x", authz.PermThingsRead)
	group.Add("GET", "/two-args")
	group.GET("/one-arg")
	client.GET("https://example.com/never", nil)
}
`,
}

func scanFixture(t *testing.T, extra map[string]string) *Result {
	t.Helper()
	files := maps.Clone(fixture)
	maps.Copy(files, extra)
	res, err := Scan(writeTree(t, files))
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	return res
}

func byOperation(res *Result) map[string]Route {
	out := map[string]Route{}
	for _, r := range res.Routes {
		if r.Kind == KindHuma {
			out[r.OperationID] = r
		}
	}
	return out
}

func byPath(res *Result) map[string]Route {
	out := map[string]Route{}
	for _, r := range res.Routes {
		if r.Kind == KindEcho {
			out[r.Method+" "+r.Path] = r
		}
	}
	return out
}

func TestScan_HumaRegistrations_EveryShape(t *testing.T) {
	ops := byOperation(scanFixture(t, nil))
	cases := []struct {
		id, method, path, class string
		perms, other            []string
		hidden                  bool
	}{
		{id: "list-things", method: "GET", path: "/environments/{id}/things", class: ClassPermission, perms: []string{"things:read"}},
		{id: "get-thing", method: "GET", path: "/environments/{id}/things/{thingId}", class: ClassPermission, perms: []string{"things:read"}},
		{id: "update-thing", method: "PUT", path: "/environments/{id}/things/{thingId}", class: ClassPermission, perms: []string{"things:write"}},
		{id: "admin-thing", method: "POST", path: "/local", class: ClassAdmin},
		{id: "backup-thing", method: "POST", path: "/backup", class: ClassAdmin, perms: []string{"things:backup"}},
		{id: "login", method: "POST", path: "/login", class: ClassPublic},
		{id: "login-begin", method: "POST", path: "/login/begin", class: ClassPublic},
		{id: "secured-public", method: "GET", path: "/sp", class: ClassPermission, perms: []string{"things:read"}},
		{id: "me", method: "GET", path: "/me", class: ClassAuthenticated},
		{id: "agent-only", method: "GET", path: "/agent", class: ClassAgent},
		{id: "ready", method: "GET", path: "/ready", class: ClassPublic, hidden: true},
		{id: "update-workspace", method: "PUT", path: "/environments/{id}/things/workspace", class: ClassPermission, perms: []string{"things:write"}},
		{id: "helper-op", method: "DELETE", path: "/helper", class: ClassAuthenticated},
		{id: "featured", method: "GET", path: "/featured", class: ClassAuthenticated, other: []string{"feature"}},
		{id: "inline", method: "GET", path: "/inline", class: ClassAuthenticated, other: []string{"inline middleware at backend/internal/thing/module.go:61"}},
		{id: "nil-mw", method: "GET", path: "/nil", class: ClassAuthenticated},
		{id: "stream", method: "GET", path: "/stream", class: ClassAuthenticated},
	}
	for _, c := range cases {
		r, ok := ops[c.id]
		if !ok {
			t.Errorf("%s: not found", c.id)
			continue
		}
		if r.Method != c.method || r.Path != c.path || r.Hidden != c.hidden {
			t.Errorf("%s: %s %s hidden=%v, want %s %s hidden=%v", c.id, r.Method, r.Path, r.Hidden, c.method, c.path, c.hidden)
		}
		if r.Auth.Class() != c.class || !slices.Equal(r.Auth.Permissions, c.perms) || !slices.Equal(r.Auth.Other, c.other) {
			t.Errorf("%s: %s %v other %v, want %s %v other %v", c.id, r.Auth.Class(), r.Auth.Permissions, r.Auth.Other, c.class, c.perms, c.other)
		}
		if !strings.HasPrefix(r.Source, "backend/internal/thing/module.go:") {
			t.Errorf("%s: source %q", c.id, r.Source)
		}
	}
	if len(ops) != len(cases) {
		t.Errorf("found %d operations, want %d (the wrappers' own registrations are not routes)", len(ops), len(cases))
	}
}

func TestScan_EchoRoutes_EveryShape(t *testing.T) {
	routes := byPath(scanFixture(t, nil))
	cases := []struct {
		key, class, source string
		perms, other       []string
	}{
		{key: "GET /environments/{id}/ws/things/{thingId}/logs", class: ClassPermission, perms: []string{"things:read"}, source: "backend/api/ws/handler.go:20"},
		{key: "GET /environments/{id}/ws/stats", class: ClassPermission, perms: []string{"things:write"}, source: "backend/api/ws/handler.go:21"},
		{key: "GET /diagnostics/stream", class: ClassPermission, perms: []string{"diagnostics:read"}},
		{key: "GET /debug/pprof", class: ClassAdmin},
		{key: "GET /debug/pprof/{name}", class: ClassAdmin},
		{key: "POST /webhooks/trigger/{token}", class: ClassPublic},
		{key: "POST /telemetry/{signal}", class: ClassPublic},
		{key: "GET /docs", class: ClassPublic},
		{key: "GET /files/{*}", class: ClassPublic},
		{key: "DELETE /used/x", class: ClassAdmin},
		{key: "PUT /odd", class: ClassPublic, other: []string{"Add", "somethingElse"}},
		{key: "PATCH /added", class: ClassAdmin},
		{key: "HEAD /added", class: ClassPublic},
	}
	for _, c := range cases {
		r, ok := routes[c.key]
		if !ok {
			t.Errorf("%s: not found", c.key)
			continue
		}
		if r.Auth.Class() != c.class || !slices.Equal(r.Auth.Permissions, c.perms) || !slices.Equal(r.Auth.Other, c.other) {
			t.Errorf("%s: %s %v other %v, want %s %v other %v", c.key, r.Auth.Class(), r.Auth.Permissions, r.Auth.Other, c.class, c.perms, c.other)
		}
		if c.source != "" && r.Source != c.source {
			t.Errorf("%s: source %s, want %s (the element of the range)", c.key, r.Source, c.source)
		}
		if !strings.HasPrefix(r.Source, "backend/api/ws/") {
			t.Errorf("%s: source %q", c.key, r.Source)
		}
	}
	if len(routes) != len(cases) {
		keys := make([]string, 0, len(routes))
		for k := range routes {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		t.Errorf("found %d Echo routes %v, want %d (a client call and a call on no group are no route)", len(routes), keys, len(cases))
	}
}

func TestScan_Sites_OutsideAuthzAndTests(t *testing.T) {
	res := scanFixture(t, nil)
	var got []string
	for _, s := range res.Sites {
		got = append(got, s.Source+" "+s.Func+" "+s.Expr)
	}
	want := []string{
		"backend/internal/thing/checks.go:11 handler.Update ps.Allows(authz.PermThingsWrite, \"0\")",
		"backend/internal/thing/checks.go:14 handler.Update ps.AllowsAny(authz.PermThingsRead)",
		"backend/internal/thing/checks.go:14 handler.Update ps.IsGlobalAdmin()",
		"backend/internal/thing/checks.go:17 handler.Update requireThingPermissionInternal()",
		"backend/internal/thing/checks.go:20 handler.Update h.requireOtherPermissionsInternal()",
	}
	if !slices.Equal(got, want) {
		t.Errorf("sites\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestScan_RoleConstants(t *testing.T) {
	res := scanFixture(t, nil)
	if len(res.RoleConstants) != 2 || res.RoleConstants["BuiltInRoleAdmin"] != "role_admin" || res.RoleConstants["BuiltInRoleViewer"] != "role_viewer" {
		t.Errorf("role constants %v", res.RoleConstants)
	}
}

func TestScan_Refusals(t *testing.T) {
	cases := map[string]struct {
		file, want string
	}{
		"operation from an unknown function": {
			file: `package x

import "github.com/danielgtaylor/huma/v2"

func R(api huma.API) { huma.Register(api, external.Op(), nil) }
`,
			want: "cannot follow the call",
		},
		"operation id not resolvable": {
			file: `package x

import "github.com/danielgtaylor/huma/v2"

func R(api huma.API, id string) { huma.Register(api, huma.Operation{OperationID: id, Method: "GET", Path: "/p"}, nil) }
`,
			want: "cannot resolve the operation's id",
		},
		"operation that is a parameter of a function that is no wrapper": {
			file: `package x

import "github.com/danielgtaylor/huma/v2"

func R(api huma.API, op huma.Operation) { huma.Register(api, op, nil) }
`,
			want: "operation is a parameter",
		},
		"too few arguments": {
			file: `package x

import "github.com/danielgtaylor/huma/v2"

func R(api huma.API) { huma.Register(api, nil) }
`,
			want: "with 2 arguments",
		},
		"a literal of another type": {
			file: `package x

import "github.com/danielgtaylor/huma/v2"

func R(api huma.API) { huma.Register(api, huma.Other{}, nil) }
`,
			want: "is not a huma.Operation literal",
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			files := map[string]string{"backend/go.mod": backendMod, "backend/internal/x/x.go": c.file}
			_, err := Scan(writeTree(t, files))
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("err = %v, want %q", err, c.want)
			}
		})
	}
}

func TestScan_UnresolvedPermission_IsReportedAsOther(t *testing.T) {
	files := map[string]string{"backend/go.mod": backendMod, "backend/api/api.go": apiConfig, "backend/internal/x/x.go": `package x

import (
	"github.com/danielgtaylor/huma/v2"
	"github.com/getarcaneapp/arcane/backend/v2/internal/middleware"
)

func R(api huma.API, perm string) {
	middleware.RegisterWithPermission(api, huma.Operation{OperationID: "o", Method: "GET", Path: "/o"}, perm, nil)
}
`}
	res, err := Scan(writeTree(t, files))
	if err != nil {
		t.Fatal(err)
	}
	r := byOperation(res)["o"]
	if r.Auth.Class() != ClassAuthenticated || !slices.Equal(r.Auth.Other, []string{"unresolved permission {perm}"}) {
		t.Errorf("auth %+v", r.Auth)
	}
}

// Not a checkout: no partial result, which a caller would read as a
// source that registers nothing.
func TestScan_NoBackend(t *testing.T) {
	res, err := Scan(writeTree(t, map[string]string{"README": "x"}))
	if res != nil || err == nil || !strings.Contains(err.Error(), "has no backend/go.mod") {
		t.Errorf("res %v, err = %v", res, err)
	}
}

// A checkout reached through a symbolic link is read where it is.
func TestScan_ThroughASymlink(t *testing.T) {
	target := writeTree(t, map[string]string{
		"backend/go.mod":     backendMod,
		"backend/api/api.go": apiConfig,
		"backend/x/x.go":     "package x\n\nimport \"github.com/danielgtaylor/huma/v2\"\n\nfunc R(api huma.API) {\n\thuma.Register(api, huma.Operation{OperationID: \"o\", Method: \"GET\", Path: \"/o\"}, nil)\n}\n",
	})
	link := filepath.Join(t.TempDir(), "arcane")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
	res, err := Scan(link)
	if err != nil || len(res.Routes) != 1 || res.Routes[0].Source != "backend/x/x.go:6" {
		t.Fatalf("res %+v, err %v", res, err)
	}
}

func TestScan_BadTree(t *testing.T) {
	if _, err := Scan(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Error("a missing directory scanned")
	}
	_, err := Scan(writeTree(t, map[string]string{"backend/go.mod": backendMod, "backend/x.go": "package x\nfunc {"}))
	if err == nil {
		t.Error("a file that does not parse scanned")
	}
	_, err = Scan(writeTree(t, map[string]string{"backend/go.mod": "go 1.21\n"}))
	if err == nil || !strings.Contains(err.Error(), "declares no module") {
		t.Errorf("a go.mod without module: %v", err)
	}
}

func TestAuthClass_Order(t *testing.T) {
	cases := []struct {
		a    Auth
		want string
	}{
		{Auth{Sudo: true, Admin: true, Permissions: []string{"p"}, Public: true}, ClassAgent},
		{Auth{Admin: true, Permissions: []string{"p"}, Public: true}, ClassAdmin},
		{Auth{Permissions: []string{"p"}, Public: true}, ClassPermission},
		{Auth{Public: true}, ClassPublic},
		{Auth{SignedIn: true}, ClassAuthenticated},
		{Auth{}, ClassAuthenticated},
	}
	for _, c := range cases {
		if got := c.a.Class(); got != c.want {
			t.Errorf("%+v: %s, want %s", c.a, got, c.want)
		}
	}
}

func TestLessSource_ByFileThenLineNumber(t *testing.T) {
	if !lessSource("a.go:9", "a.go:10") || lessSource("a.go:10", "a.go:9") {
		t.Error("lines are compared as numbers")
	}
	if !lessSource("a.go:10", "b.go:1") || lessSource("b.go:1", "a.go:10") {
		t.Error("files first")
	}
	if lessSource("a.go:3", "a.go:3") {
		t.Error("equal is not less")
	}
}

func TestEchoPath(t *testing.T) {
	cases := map[string]string{
		"":                 "/",
		"/api":             "/",
		"/api/x/:id":       "/x/{id}",
		"/a/*":             "/a/{*}",
		"/apix":            "x",
		"/plain/path":      "/plain/path",
		"/:a/:b/c":         "/{a}/{b}/c",
		"/environments/:i": "/environments/{i}",
	}
	for in, want := range cases {
		if got := echoPath(in); got != want {
			t.Errorf("echoPath(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestImportPath(t *testing.T) {
	mods := map[string]string{"backend": "m/backend", "types": "m/types", ".": "m/root"}
	cases := map[string]string{
		"backend/x.go":        "m/backend",
		"backend/a/b/x.go":    "m/backend/a/b",
		"types/t/x.go":        "m/types/t",
		"other/x.go":          "m/root/other",
		"x.go":                "m/root",
		"backend/api/ws/w.go": "m/backend/api/ws",
	}
	for rel, want := range cases {
		if got, ok := importPath(mods, rel); !ok || got != want {
			t.Errorf("importPath(%q) = %q %v, want %q", rel, got, ok, want)
		}
	}
	if _, ok := importPath(map[string]string{"backend": "m"}, "other/x.go"); ok {
		t.Error("a file outside every module has an import path")
	}
}

func TestIsMajorSuffix(t *testing.T) {
	for s, want := range map[string]bool{"v2": true, "v10": true, "v": false, "va": false, "x2": false, "": false} {
		if got := isMajorSuffix(s); got != want {
			t.Errorf("isMajorSuffix(%q) = %v", s, got)
		}
	}
}

func TestTruncate(t *testing.T) {
	if truncate("abc", 3) != "abc" || truncate("abcd", 3) != "abc..." {
		t.Error("truncate")
	}
}

// edges exercises the rarer shapes: generic instantiations, parentheses,
// constants and security held elsewhere, operations and middlewares
// passed down to a helper, a self-referencing variable.
var edges = map[string]string{
	"backend/internal/edge/edge.go": `package edge

import (
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/getarcaneapp/arcane/backend/v2/internal/middleware"
	"github.com/getarcaneapp/arcane/backend/v2/pkg/authz"
	"github.com/getarcaneapp/arcane/backend/v2/pkg/utils/handlerutil"
)

const (
	prefix = "/edge"
	number = 7
)

var noSecurity = []map[string][]string{}

func defaultSecurity() []map[string][]string { return noSecurity }

func Register(api huma.API) {
	huma.Register[struct{}, struct{}](api, (huma.Operation{OperationID: "paren", Method: (http.MethodPost), Path: (prefix + "/p")}), nil)
	middleware.RegisterWithPermission[struct{}](api, huma.Operation{OperationID: "generic", Method: "GET", Path: prefix}, authz.PermThingsRead, nil)
	huma.Register(api, huma.Operation{OperationID: "const-security", Method: "GET", Path: "/cs", Security: noSecurity}, nil)
	huma.Register(api, huma.Operation{OperationID: "call-security", Method: "GET", Path: "/call", Security: defaultSecurity()}, nil)
	huma.Register(api, huma.Operation{OperationID: "set-security", Method: "GET", Path: "/set", Security: handlerutil.DefaultOperationSecurity()}, nil)
	huma.Register(api, huma.Operation{OperationID: "odd-security", Method: "GET", Path: "/odd", Security: []map[string][]string{{"ApiKeyAuth": {}}}}, nil)
	mws := huma.Middlewares{}
	mws = append(mws, middleware.RequireGlobalAdmin(api)...)
	huma.Register(api, huma.Operation{OperationID: "local-mws", Method: "GET", Path: "/local", Middlewares: mws}, nil)
	huma.Register(api, huma.Operation{OperationID: "other-mws", Method: "GET", Path: "/other", Middlewares: pkg.Value}, nil)
	huma.Register(api, huma.Operation{OperationID: "call-mws", Method: "GET", Path: "/callmw", Middlewares: build(api)}, nil)
}
`,
	"backend/api/edge/echo.go": `package edge

import "github.com/getarcaneapp/arcane/backend/v2/internal/middleware"

func mount(g *echo.Group, mw any) {
	g.GET("/mounted", nil, mw)
}

func Setup(group *echo.Group, auth *AuthMiddleware) {
	adminOnly := auth.WithAdminRequired().Add()
	sub := group.Group("/sub", adminOnly)
	sub.GET("/a", nil)
	mount(group, middleware.RequireEchoPermission("things:read"))
	group.GET("/raw", nil, func(next any) any { return next })
	for i := range []int{1} {
		group.GET("/idx", nil, i)
	}
}
`,
}

func TestScan_Edges(t *testing.T) {
	res := scanFixture(t, edges)
	ops := byOperation(res)
	cases := map[string]struct {
		method, path, class string
		perms, other        []string
	}{
		"paren":          {"POST", "/edge/p", ClassAuthenticated, nil, nil},
		"generic":        {"GET", "/edge", ClassPermission, []string{"things:read"}, nil},
		"const-security": {"GET", "/cs", ClassPublic, nil, nil},
		"call-security":  {"GET", "/call", ClassPublic, nil, nil},
		"set-security":   {"GET", "/set", ClassAuthenticated, nil, nil},
		"odd-security":   {"GET", "/odd", ClassAuthenticated, nil, nil}, // ApiKeyAuth only
		"local-mws":      {"GET", "/local", ClassAdmin, nil, nil},
		"other-mws":      {"GET", "/other", ClassAuthenticated, nil, []string{"pkg.Value"}},
		"call-mws":       {"GET", "/callmw", ClassAuthenticated, nil, []string{"build"}},
	}
	for id, c := range cases {
		r, ok := ops[id]
		if !ok {
			t.Errorf("%s: not found", id)
			continue
		}
		if r.Method != c.method || r.Path != c.path || r.Auth.Class() != c.class || !slices.Equal(r.Auth.Permissions, c.perms) || !slices.Equal(r.Auth.Other, c.other) {
			t.Errorf("%s: %s %s %s %v other %v, want %s %s %s %v other %v", id, r.Method, r.Path, r.Auth.Class(), r.Auth.Permissions, r.Auth.Other, c.method, c.path, c.class, c.perms, c.other)
		}
	}
	routes := byPath(res)
	echoCases := map[string]struct {
		class string
		perms []string
		other []string
	}{
		"GET /sub/a":   {ClassAdmin, nil, nil},
		"GET /mounted": {ClassPublic, nil, []string{"mw"}},
		"GET /raw":     {ClassPublic, nil, []string{"func(next any) any { return next }"}},
		"GET /idx":     {ClassPublic, nil, []string{"i"}},
	}
	for key, c := range echoCases {
		r, ok := routes[key]
		if !ok {
			t.Errorf("%s: not found", key)
			continue
		}
		if r.Auth.Class() != c.class || !slices.Equal(r.Auth.Permissions, c.perms) || !slices.Equal(r.Auth.Other, c.other) {
			t.Errorf("%s: %s %v other %v, want %s %v other %v", key, r.Auth.Class(), r.Auth.Permissions, r.Auth.Other, c.class, c.perms, c.other)
		}
	}
}

func TestScan_EchoPathFromUnknownValue_IsRefused(t *testing.T) {
	files := map[string]string{"backend/go.mod": backendMod, "backend/api/x.go": `package x

func Setup(g *echo.Group, routes []route) {
	for _, r := range routes {
		g.GET(r.path, nil)
	}
}
`}
	_, err := Scan(writeTree(t, files))
	if err == nil || !strings.Contains(err.Error(), "cannot resolve the path of an Echo route ({path})") {
		t.Errorf("err = %v", err)
	}
}

// Group.Add with a method the scan cannot resolve, or one that is no HTTP
// method Echo's Add takes, is refused: Arcane's main registers its Echo
// routes from a table this way, and the scan has to be taught it.
func TestScan_EchoAddMethod_IsRefused(t *testing.T) {
	for name, c := range map[string]struct{ call, want string }{
		"from a value": {`g.Add(r.method, "/p", h)`, "cannot resolve the method of an Echo route registered with Add ({method})"},
		"Any":          {`g.Add("Any", "/p", h)`, "cannot resolve the method of an Echo route registered with Add (Any)"},
		"not a method": {`g.Add("FETCH", "/p", h)`, "registered with Add (FETCH)"},
		"lower case":   {`g.Add("get", "/p", h)`, "registered with Add (get)"},
	} {
		t.Run(name, func(t *testing.T) {
			files := map[string]string{"backend/go.mod": backendMod, "backend/api/x.go": "package x\n\nfunc Setup(g *echo.Group, r route, h echo.HandlerFunc) {\n\t" + c.call + "\n}\n"}
			_, err := Scan(writeTree(t, files))
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("err = %v", err)
			}
		})
	}
}

func TestScan_OddPath_IsRefused(t *testing.T) {
	files := map[string]string{"backend/go.mod": backendMod, "backend/internal/x/x.go": `package x

import "github.com/danielgtaylor/huma/v2"

func R(api huma.API) { huma.Register(api, huma.Operation{OperationID: "o", Method: "GET", Path: "/p" + string(rune(7))}, nil) }
`}
	_, err := Scan(writeTree(t, files))
	if err == nil || !strings.Contains(err.Error(), `"/p{?}"`) {
		t.Errorf("err = %v", err)
	}
}
