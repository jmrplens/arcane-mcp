// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package arcanescan

import (
	"maps"
	"slices"
	"strings"
	"testing"
)

// v3Fixture is a small Arcane v3: its module path, pkg/handlerutil, the
// registrar of a permission an argument chooses, RequireGlobalAdmin's
// wrapping form, declared conditional permissions and the Echo route
// table, each as Arcane v3.0.1 writes it.
var v3Fixture = map[string]string{
	"backend/go.mod": "module getarcane.dev/arcane/v3\n\ngo 1.27\n",
	"types/go.mod":   "module getarcane.dev/types/v3\n\ngo 1.27\n",
	"types/modes.go": `package types

const ModeBackup = "backup"
`,
	"backend/api/api.go": apiConfig,
	"backend/pkg/authz/permissions.go": `package authz

import "getarcane.dev/types/v3"

const (
	BuiltInRoleAdmin = "role_admin"

	PermThingsStart = "things:start"
	PermThingsStop  = "things:stop"
	PermThingsRead  = "things:read"
	PermThingsBack  = "things:backup"
	PermLogs        = "things:logs"

	MetaPermissionConditions = "arcane:permissionConditions"
	MetaOther                = "arcane:other"
)

type (
	PermissionCondition  struct{ In, Field, Value, Permission string }
	PermissionConditions []PermissionCondition
	PermissionRoute      struct {
		Method, Path, Access, Permission string
		Conditions                       PermissionConditions
	}
)

var BackupConditions = PermissionConditions{
	{In: "body", Field: "mode", Value: types.ModeBackup, Permission: PermThingsBack},
}

var PushConditions = PermissionConditions{
	{In: "body", Field: "push", Value: "true", Permission: PermThingsStart},
}

type PermissionSet struct{}

func (p *PermissionSet) AccessibleEnvironmentIDs() []string { return nil }
func (p *PermissionSet) ForwardedPermissions(string) any    { return nil }
`,
	"backend/pkg/handlerutil/handlerutil.go": `package handlerutil

import (
	"github.com/danielgtaylor/huma/v2"

	"getarcane.dev/arcane/v3/internal/middleware"
)

func RegisterSecured[I, O any](api huma.API, op huma.Operation, permission string, h func()) {
	op.Security = DefaultOperationSecurity()
	middleware.RegisterWithPermission(api, op, permission, h)
}

func DefaultOperationSecurity() []map[string][]string {
	return []map[string][]string{{"BearerAuth": {}}, {"ApiKeyAuth": {}}}
}
`,
	"backend/internal/middleware/role.go": `package middleware

import (
	"slices"

	"github.com/danielgtaylor/huma/v2"
	"github.com/labstack/echo/v5"

	"getarcane.dev/arcane/v3/pkg/authz"
)

type EchoRoute struct {
	authz.PermissionRoute
	Handler     echo.HandlerFunc
	Middlewares []echo.MiddlewareFunc
}

func RegisterEchoRoutes(g *echo.Group, routes []EchoRoute, shared ...echo.MiddlewareFunc) {
	for _, route := range routes {
		middlewares := slices.Concat(shared, route.Middlewares)
		if route.Permission != "" {
			middlewares = append(middlewares, RequireEchoPermission(route.Permission))
		}
		g.Add(route.Method, route.Path, route.Handler, middlewares...)
	}
}

func RegisterWithPermission[I, O any](api huma.API, op huma.Operation, perm string, h func()) {
	op.Middlewares = append(op.Middlewares, RequirePermission(api, perm)...)
	huma.Register(api, op, h)
}

func RegisterWithActionPermissions[I, O any](api huma.API, op huma.Operation, param string, perms map[string]string, h func()) {
	huma.Register(api, op, h)
}

func RequireGlobalAdmin(api huma.API, op huma.Operation) huma.Operation {
	op.Middlewares = append(op.Middlewares, nil)
	return op
}

func RequirePermission(api huma.API, perm string) huma.Middlewares { return nil }
func RequireEchoPermission(perm string) echo.MiddlewareFunc       { return nil }
func RateLimit(a int) echo.MiddlewareFunc                         { return nil }
`,
	"backend/internal/thing/module.go": `package thing

import (
	"net/http"
	"slices"

	"github.com/danielgtaylor/huma/v2"

	"getarcane.dev/arcane/v3/internal/middleware"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/handlerutil"
)

var lifecycle = map[string]string{"start": authz.PermThingsStart, "stop": authz.PermThingsStop}

func Register(api huma.API) {
	middleware.RegisterWithActionPermissions(api, huma.Operation{
		OperationID: "thing-action",
		Method:      http.MethodPost,
		Path:        "/agents/{id}/things/{thingId}",
		Security:    handlerutil.DefaultOperationSecurity(),
	}, "action", map[string]string{
		"start":   authz.PermThingsStart,
		"stop":    authz.PermThingsStop,
		"restart": authz.PermThingsStop,
	}, nil)
	middleware.RegisterWithActionPermissions(api, huma.Operation{
		OperationID: "thing-action-var",
		Method:      http.MethodPost,
		Path:        "/agents/{id}/things/{thingId}/var",
	}, "action", lifecycle, nil)
	handlerutil.RegisterSecured(api, huma.Operation{
		OperationID: "thing-secured",
		Method:      http.MethodGet,
		Path:        "/agents/{id}/things",
		Metadata:    map[string]any{authz.MetaOther: true, authz.MetaPermissionConditions: slices.Concat(authz.BackupConditions, authz.PushConditions)},
	}, authz.PermThingsRead, nil)
	huma.Register(api, middleware.RequireGlobalAdmin(api, huma.Operation{
		OperationID: "thing-admin",
		Method:      http.MethodPost,
		Path:        "/things/admin",
		Security:    handlerutil.DefaultOperationSecurity(),
	}), nil)
	middleware.RegisterWithPermission(api, middleware.RequireGlobalAdmin(api, huma.Operation{
		OperationID: "thing-admin-perm",
		Method:      http.MethodPost,
		Path:        "/things/admin/perm",
		Metadata:    map[string]any{authz.MetaPermissionConditions: authz.BackupConditions},
	}), authz.PermThingsBack, nil)
}
`,
	"backend/internal/ws/routes.go": `package ws

import (
	"net/http"
	"slices"

	"github.com/labstack/echo/v5"

	"getarcane.dev/arcane/v3/internal/middleware"
	"getarcane.dev/arcane/v3/pkg/authz"
)

type Handler struct{}

func (h *Handler) streamRoutes() []middleware.EchoRoute {
	return []middleware.EchoRoute{
		{Method: http.MethodGet, Path: "/agents/:id/ws/things/:thingId/logs", Permission: authz.PermLogs},
		{Method: http.MethodGet, Path: "/diag/stream", Permission: authz.PermThingsRead, Conditions: authz.BackupConditions, Middlewares: []echo.MiddlewareFunc{middleware.RateLimit(3)}},
	}
}

func (h *Handler) openRoutes() []middleware.EchoRoute {
	return []middleware.EchoRoute{{Method: http.MethodGet, Path: "/tunnel/connect", Access: "agentToken"}}
}

func Register(group *echo.Group, auth *AuthMiddleware, h *Handler) {
	middleware.RegisterEchoRoutes(group, slices.Concat(h.streamRoutes(), h.openRoutes()), auth.WithAdminNotRequired().Add())
}

func NewRouter(h *Handler) {
	e := echo.NewWithConfig(echo.Config{})
	apiGroup := e.Group("/api")
	middleware.RegisterEchoRoutes(apiGroup, h.openRoutes())
}
`,
	"backend/internal/thing/handler.go": `package thing

import "getarcane.dev/arcane/v3/pkg/authz"

func List(ps *authz.PermissionSet) {
	_ = ps.AccessibleEnvironmentIDs()
	_ = ps.ForwardedPermissions("1")
}
`,
}

func TestScan_V3Shapes(t *testing.T) {
	res, err := Scan(writeTree(t, v3Fixture))
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	ops := byOperation(res)

	a := ops["thing-action"].Auth
	if a.Class() != ClassPermission || a.ActionParam != "action" || !maps.Equal(a.ActionPermissions, map[string]string{"start": "things:start", "stop": "things:stop", "restart": "things:stop"}) || len(a.Permissions) != 0 {
		t.Errorf("thing-action: %+v", a)
	}
	if !slices.Equal(a.Credentials, AllCredentials) {
		t.Errorf("thing-action credentials %v (DefaultOperationSecurity from pkg/handlerutil)", a.Credentials)
	}
	if v := ops["thing-action-var"].Auth; !maps.Equal(v.ActionPermissions, map[string]string{"start": "things:start", "stop": "things:stop"}) {
		t.Errorf("thing-action-var (a package-level map): %+v", v)
	}
	s := ops["thing-secured"].Auth
	wantConds := []Condition{{In: "body", Field: "mode", Value: "backup", Permission: "things:backup"}, {In: "body", Field: "push", Value: "true", Permission: "things:start"}}
	if !slices.Equal(s.Permissions, []string{"things:read"}) || !slices.Equal(s.Conditions, wantConds) {
		t.Errorf("thing-secured (RegisterSecured of pkg/handlerutil, conditions through slices.Concat): %+v", s)
	}
	if ad := ops["thing-admin"].Auth; ad.Class() != ClassAdmin {
		t.Errorf("thing-admin (RequireGlobalAdmin wrapping the operation): %+v", ad)
	}
	if ap := ops["thing-admin-perm"].Auth; ap.Class() != ClassAdmin || !slices.Equal(ap.Permissions, []string{"things:backup"}) || len(ap.Conditions) != 1 {
		t.Errorf("thing-admin-perm: %+v", ap)
	}
}

// The Echo table's routes and the v3 in-handler sites.
func TestScan_V3EchoTableAndSites(t *testing.T) {
	res, err := Scan(writeTree(t, v3Fixture))
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	routes := byPath(res)
	logs := routes["GET /agents/{id}/ws/things/{thingId}/logs"]
	if logs.Auth.Class() != ClassPermission || !slices.Equal(logs.Auth.Permissions, []string{"things:logs"}) || !slices.Equal(logs.Auth.Credentials, AllCredentials) || !strings.HasPrefix(logs.Source, "backend/internal/ws/routes.go:") {
		t.Errorf("an Echo table route behind the shared signed-in middleware: %+v", logs)
	}
	diag := routes["GET /diag/stream"]
	if !slices.Equal(diag.Auth.Permissions, []string{"things:read"}) || len(diag.Auth.Conditions) != 1 || len(diag.Auth.Other) != 0 {
		t.Errorf("a table route with conditions and a rate limit: %+v", diag)
	}
	var tunnels []Route
	for _, r := range res.Routes {
		if r.Path == "/tunnel/connect" {
			tunnels = append(tunnels, r)
		}
	}
	if len(tunnels) != 2 {
		t.Fatalf("/tunnel/connect: %d routes, want the table's registration under the shared middleware and under the Echo instance's /api group", len(tunnels))
	}
	for _, r := range tunnels {
		if r.Path != "/tunnel/connect" {
			t.Errorf("tunnel route at %s (the /api prefix of e.Group is dropped)", r.Path)
		}
	}
	var sites []string
	for _, st := range res.Sites {
		sites = append(sites, st.Expr)
	}
	for _, want := range []string{"ps.AccessibleEnvironmentIDs()", `ps.ForwardedPermissions("1")`} {
		if !slices.Contains(sites, want) {
			t.Errorf("site %s not found in %v", want, sites)
		}
	}
	for _, st := range res.Sites {
		if strings.HasPrefix(st.Source, "backend/internal/middleware/role.go") {
			t.Errorf("the registrar's own body is no site: %+v", st)
		}
	}
}

// TestScan_V3Refusals: each v3 shape the scan cannot read is refused, not
// skipped.
func TestScan_V3Refusals(t *testing.T) {
	cases := map[string]struct{ body, want string }{
		"permissions from a call": {`middleware.RegisterWithActionPermissions(api, huma.Operation{OperationID: "x", Method: "POST", Path: "/x"}, "action", perms(), nil)`, "cannot read the permissions chosen by action"},
		"an unresolved parameter": {`middleware.RegisterWithActionPermissions(api, huma.Operation{OperationID: "x", Method: "POST", Path: "/x"}, name, map[string]string{"a": "b"}, nil)`, "cannot resolve the parameter"},
		"an unresolved value":     {`middleware.RegisterWithActionPermissions(api, huma.Operation{OperationID: "x", Method: "POST", Path: "/x"}, "action", map[string]string{"a": perm}, nil)`, "cannot resolve a: {perm}"},
		"an empty map":            {`middleware.RegisterWithActionPermissions(api, huma.Operation{OperationID: "x", Method: "POST", Path: "/x"}, "action", map[string]string{}, nil)`, "an empty map"},
		"a map that is no pairs":  {`middleware.RegisterWithActionPermissions(api, huma.Operation{OperationID: "x", Method: "POST", Path: "/x"}, "action", map[string]string{x}, nil)`, "no key: value pair"},
		"metadata from a call":    {`huma.Register(api, huma.Operation{OperationID: "x", Method: "GET", Path: "/x", Metadata: meta()}, nil)`, "cannot read the Metadata"},
		"an unresolved meta key":  {`huma.Register(api, huma.Operation{OperationID: "x", Method: "GET", Path: "/x", Metadata: map[string]any{key: 1}}, nil)`, "cannot resolve the Metadata key"},
		"metadata no pairs":       {`huma.Register(api, huma.Operation{OperationID: "x", Method: "GET", Path: "/x", Metadata: map[string]any{x}}, nil)`, "no key: value pair"},
		"conditions from a call":  {`huma.Register(api, huma.Operation{OperationID: "x", Method: "GET", Path: "/x", Metadata: map[string]any{authz.MetaPermissionConditions: conds()}}, nil)`, "cannot read the conditional permissions"},
		"a condition no literal":  {`huma.Register(api, huma.Operation{OperationID: "x", Method: "GET", Path: "/x", Metadata: map[string]any{authz.MetaPermissionConditions: authz.PermissionConditions{c}}}, nil)`, "is no literal"},
		"an unkeyed condition":    {`huma.Register(api, huma.Operation{OperationID: "x", Method: "GET", Path: "/x", Metadata: map[string]any{authz.MetaPermissionConditions: authz.PermissionConditions{{"body"}}}}, nil)`, "unkeyed field"},
		"an unresolved condition": {`huma.Register(api, huma.Operation{OperationID: "x", Method: "GET", Path: "/x", Metadata: map[string]any{authz.MetaPermissionConditions: authz.PermissionConditions{{In: "body", Field: f, Permission: "p"}}}}, nil)`, "cannot resolve the Field"},
		"an incomplete condition": {`huma.Register(api, huma.Operation{OperationID: "x", Method: "GET", Path: "/x", Metadata: map[string]any{authz.MetaPermissionConditions: authz.PermissionConditions{{In: "body", Permission: "p"}}}}, nil)`, "without its place, field or permission"},
		"a concat of a call":      {`huma.Register(api, huma.Operation{OperationID: "x", Method: "GET", Path: "/x", Metadata: map[string]any{authz.MetaPermissionConditions: slices.Concat(conds())}}, nil)`, "cannot read the conditional permissions"},
		"an empty parameter":      {`middleware.RegisterWithActionPermissions(api, huma.Operation{OperationID: "x", Method: "POST", Path: "/x"}, "", map[string]string{"a": "b"}, nil)`, "cannot resolve the parameter that chooses the permission ()"},
		"an empty value":          {`middleware.RegisterWithActionPermissions(api, huma.Operation{OperationID: "x", Method: "POST", Path: "/x"}, "action", map[string]string{"": "b"}, nil)`, "permissions chosen by action: cannot resolve : b"},
		"an empty permission":     {`middleware.RegisterWithActionPermissions(api, huma.Operation{OperationID: "x", Method: "POST", Path: "/x"}, "action", map[string]string{"a": ""}, nil)`, "permissions chosen by action: cannot resolve a: "},
		"a value mapped twice":    {`middleware.RegisterWithActionPermissions(api, huma.Operation{OperationID: "x", Method: "POST", Path: "/x"}, "action", map[string]string{"a": "b", "a": "c"}, nil)`, `value "a" mapped twice`},
		"permissions a parameter": {`middleware.RegisterWithActionPermissions(api, huma.Operation{OperationID: "x", Method: "POST", Path: "/x"}, "action", other, nil)`, "cannot read the permissions chosen by action (other)"},
		"too few arguments":       {`middleware.RegisterWithActionPermissions(api, huma.Operation{OperationID: "x", Method: "POST", Path: "/x"}, "action")`, "RegisterWithActionPermissions with 3 arguments"},
		"a condition without In":  {`huma.Register(api, huma.Operation{OperationID: "x", Method: "GET", Path: "/x", Metadata: map[string]any{authz.MetaPermissionConditions: authz.PermissionConditions{{Field: "f", Permission: "p"}}}}, nil)`, "without its place, field or permission"},
		"a condition, no perm":    {`huma.Register(api, huma.Operation{OperationID: "x", Method: "GET", Path: "/x", Metadata: map[string]any{authz.MetaPermissionConditions: authz.PermissionConditions{{In: "body", Field: "f"}}}}, nil)`, "without its place, field or permission"},
		"conditions cloned":       {`huma.Register(api, huma.Operation{OperationID: "x", Method: "GET", Path: "/x", Metadata: map[string]any{authz.MetaPermissionConditions: slices.Clone(authz.BackupConditions)}}, nil)`, "cannot read the conditional permissions slices.Clone"},
		"a wrapper, one argument": {`huma.Register(api, middleware.RequireGlobalAdmin(huma.Operation{OperationID: "x", Method: "GET", Path: "/x"}), nil)`, "operation is a parameter of the enclosing function"},
		"a table from a call":     {`middleware.RegisterEchoRoutes(group, routesOf(x))`, "cannot read the Echo route table"},
		"a table cloned":          {`middleware.RegisterEchoRoutes(group, slices.Clone(badMethod()))`, "cannot read the Echo route table slices.Clone(badMethod())"},
		"a table on no group":     {`middleware.RegisterEchoRoutes(other.Group, nil)`, "which the scan cannot follow to a group"},
		"a table, one argument":   {`middleware.RegisterEchoRoutes(group)`, "RegisterEchoRoutes with 1 arguments"},
		"a table route's method":  {`middleware.RegisterEchoRoutes(group, badMethod())`, "cannot resolve the method of an Echo table route"},
		"a table route's path":    {`middleware.RegisterEchoRoutes(group, badPath())`, "cannot resolve the path of an Echo table route"},
		"a table route's perm":    {`middleware.RegisterEchoRoutes(group, badPerm())`, "cannot resolve the permission of an Echo table route"},
		"a table route's mws":     {`middleware.RegisterEchoRoutes(group, badMWs())`, "cannot read the middlewares of an Echo table route"},
		"a table route's conds":   {`middleware.RegisterEchoRoutes(group, badConds())`, "cannot read the conditional permissions"},
		// Edges a coverage run (D48) found taken one way only.
		"a wrapped unbound op":    {`huma.Register(api, middleware.RequireGlobalAdmin(api, name), nil)`, "operation is a parameter of the enclosing function"},
		"a wrapper elsewhere":     {`huma.Register(api, other.RequireGlobalAdmin(api, huma.Operation{OperationID: "x", Method: "GET", Path: "/x"}), nil)`, "cannot follow the call of getarcane.dev/arcane/v3/internal/bad.RequireGlobalAdmin"},
		"an unresolved key":       {`middleware.RegisterWithActionPermissions(api, huma.Operation{OperationID: "x", Method: "POST", Path: "/x"}, "action", map[string]string{key: "b"}, nil)`, "permissions chosen by action: cannot resolve {key}: b"},
		"a field of no import":    {`middleware.RegisterWithActionPermissions(api, huma.Operation{OperationID: "x", Method: "POST", Path: "/x"}, "action", map[string]string{"a": other.Name}, nil)`, "permissions chosen by action: cannot resolve a: {Name}"},
		"an unknown constant":     {`middleware.RegisterWithActionPermissions(api, huma.Operation{OperationID: "x", Method: "POST", Path: "/x"}, "action", map[string]string{"a": authz.PermNoSuch}, nil)`, "permissions chosen by action: cannot resolve a: {PermNoSuch}"},
		"conditions a parameter":  {`huma.Register(api, huma.Operation{OperationID: "x", Method: "GET", Path: "/x", Metadata: map[string]any{authz.MetaPermissionConditions: other}}, nil)`, "operation x: cannot read the conditional permissions other"},
		"a concat of a bad table": {`middleware.RegisterEchoRoutes(group, slices.Concat(routesOf(x)))`, "cannot read the Echo route table routesOf(x)"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			files := maps.Clone(v3Fixture)
			files["backend/internal/bad/bad.go"] = `package bad

import (
	"slices"

	"github.com/danielgtaylor/huma/v2"
	"github.com/labstack/echo/v5"

	"getarcane.dev/arcane/v3/internal/middleware"
	"getarcane.dev/arcane/v3/pkg/authz"
)

func badMethod() []middleware.EchoRoute { return []middleware.EchoRoute{{Method: m, Path: "/a"}} }
func badPath() []middleware.EchoRoute   { return []middleware.EchoRoute{{Method: "GET", Path: p}} }
func badPerm() []middleware.EchoRoute   { return []middleware.EchoRoute{{Method: "GET", Path: "/a", Permission: perm}} }
func badMWs() []middleware.EchoRoute    { return []middleware.EchoRoute{{Method: "GET", Path: "/a", Middlewares: mws()}} }
func badConds() []middleware.EchoRoute  { return []middleware.EchoRoute{{Method: "GET", Path: "/a", Conditions: conds()}} }

func Bad(api huma.API, group *echo.Group, name, perm, key, f string, other *thing) {
	_ = slices.Concat[[]int]
	_ = authz.PermThingsRead
	` + tc.body + `
}
`
			_, err := Scan(writeTree(t, files))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

// The Middlewares field of something that is no operation (a string
// parameter here) is a middleware the scan does not know, named as written,
// not a refusal.
func TestScan_V3MiddlewaresOfNoOperation(t *testing.T) {
	files := maps.Clone(v3Fixture)
	files["backend/internal/odd/odd.go"] = `package odd

import "github.com/danielgtaylor/huma/v2"

func Odd(api huma.API, name string) {
	huma.Register(api, huma.Operation{OperationID: "odd-mws", Method: "GET", Path: "/odd", Middlewares: name.Middlewares}, nil)
}
`
	res, err := Scan(writeTree(t, files))
	if err != nil {
		t.Fatal(err)
	}
	r, ok := byOperation(res)["odd-mws"]
	if !ok || !slices.Equal(r.Auth.Other, []string{"name.Middlewares"}) {
		t.Fatalf("odd-mws: found %v, %+v", ok, r.Auth)
	}
}
