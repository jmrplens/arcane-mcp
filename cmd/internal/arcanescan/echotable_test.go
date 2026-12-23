// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package arcanescan

import (
	"maps"
	"slices"
	"strings"
	"testing"
)

// The routes of an Echo table may come through a local variable, sit under
// echo.New's root, and take an administrator from the shared middlewares.
func TestScan_EchoTableThroughALocal(t *testing.T) {
	files := maps.Clone(v3Fixture)
	files["backend/internal/extra/extra.go"] = `package extra

import (
	"github.com/labstack/echo/v5"

	"getarcane.dev/arcane/v3/internal/middleware"
)

type Auth struct{}

func adminRoutes() []middleware.EchoRoute {
	return []middleware.EchoRoute{{Method: "DELETE", Path: "/admin/things"}}
}

func Setup(auth *Auth) {
	e := echo.New()
	local := adminRoutes()
	middleware.RegisterEchoRoutes(e.Group("/local"), local, auth.WithAdminRequired().Add())
}
`
	res, err := Scan(writeTree(t, files))
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	var got []string
	for _, r := range res.Routes {
		if strings.HasSuffix(r.Path, "/admin/things") {
			got = append(got, r.Path, r.Method+" "+r.Auth.Class()+" "+r.Source)
			if !slices.Equal(r.Auth.Credentials, AllCredentials) || !r.Auth.Admin || r.Auth.Public {
				t.Errorf("an admin table route: %+v", r.Auth)
			}
		}
	}
	if want := []string{"/local/admin/things", "DELETE admin backend/internal/extra/extra.go:12"}; !slices.Equal(got, want) {
		t.Errorf("routes %v, want %v (one, under echo.New's root group /local)", got, want)
	}
}

// scanTable scans the fixture with one more Echo table of one route,
// elem, registered under echo.New's group /x.
func scanTable(t *testing.T, elem string) (*Result, error) {
	t.Helper()
	files := maps.Clone(v3Fixture)
	files["backend/internal/extra/extra.go"] = `package extra

import (
	"github.com/labstack/echo/v5"

	"getarcane.dev/arcane/v3/internal/middleware"
)

func routes() []middleware.EchoRoute { return []middleware.EchoRoute{` + elem + `} }

func Setup() {
	middleware.RegisterEchoRoutes(echo.New().Group("/x"), routes())
}
`
	return Scan(writeTree(t, files))
}

// Each part of a table route's method and path is held: an upper-case
// method Echo knows, not Any, and a path from the root; an empty
// permission is none.
func TestScan_EchoTableRouteMethodAndPath(t *testing.T) {
	for name, c := range map[string]struct{ elem, want string }{
		"no method":       {`{Path: "/a"}`, "cannot resolve the method of an Echo table route ()"},
		"lower-case":      {`{Method: "get", Path: "/a"}`, "cannot resolve the method of an Echo table route (get)"},
		"unknown method":  {`{Method: "BREW", Path: "/a"}`, "cannot resolve the method of an Echo table route (BREW)"},
		"Any":             {`{Method: "Any", Path: "/a"}`, "cannot resolve the method of an Echo table route (Any)"},
		"no path":         {`{Method: "GET"}`, "cannot resolve the path of an Echo table route ()"},
		"a relative path": {`{Method: "GET", Path: "a"}`, "cannot resolve the path of an Echo table route (a)"},
		"an inexact path": {`{Method: "GET", Path: "/a/" + p}`, "cannot resolve the path of an Echo table route (/a/{p})"},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := scanTable(t, c.elem); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want %q", err, c.want)
			}
		})
	}
	res, err := scanTable(t, `{Method: "GET", Path: "/a", Permission: ""}`)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	var found []Auth
	for _, r := range res.Routes {
		if r.Path == "/x/a" {
			found = append(found, r.Auth)
		}
	}
	if len(found) != 1 || !found[0].Public || len(found[0].Permissions) != 0 {
		t.Errorf("a route with an empty permission: %+v", found)
	}
}

// A map or conditions literal may sit in parentheses or behind &, a value
// may repeat with the same permission, and a condition's other fields are
// ignored.
func TestScan_V3LiteralForms(t *testing.T) {
	files := maps.Clone(v3Fixture)
	files["backend/internal/extra/forms.go"] = `package extra

import (
	"github.com/danielgtaylor/huma/v2"

	"getarcane.dev/arcane/v3/internal/middleware"
	"getarcane.dev/arcane/v3/pkg/authz"
)

func Register(api huma.API) {
	middleware.RegisterWithActionPermissions(api, huma.Operation{OperationID: "forms-action", Method: "POST", Path: "/forms"},
		"action", (map[string]string{"a": "p:a", "a": "p:a", "b": "p:b"}), nil)
	huma.Register(api, huma.Operation{OperationID: "forms-conds", Method: "GET", Path: "/forms",
		Metadata: map[string]any{authz.MetaPermissionConditions: &authz.PermissionConditions{{In: "query", Field: "f", Value: "v", Permission: "p:c", Note: "n"}}}}, nil)
}
`
	res, err := Scan(writeTree(t, files))
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	ops := byOperation(res)
	if a := ops["forms-action"].Auth; a.ActionParam != "action" || !maps.Equal(a.ActionPermissions, map[string]string{"a": "p:a", "b": "p:b"}) {
		t.Errorf("forms-action: %+v", a)
	}
	if c := ops["forms-conds"].Auth.Conditions; !slices.Equal(c, []Condition{{In: "query", Field: "f", Value: "v", Permission: "p:c"}}) {
		t.Errorf("forms-conds: %+v", c)
	}
}

// Only Arcane's own registrar, a function of the middleware package, is
// skipped for its Add: a function of that name elsewhere, or another
// function of the middleware package, registers its routes.
func TestScan_EchoTableRegistrarOnlyItself(t *testing.T) {
	files := maps.Clone(v3Fixture)
	files["backend/internal/middleware/health.go"] = `package middleware

import "github.com/labstack/echo/v5"

func RegisterHealth(g *echo.Group) {
	g.Add("GET", "/mw-health", nil)
}
`
	files["backend/internal/extra/own.go"] = `package extra

import "github.com/labstack/echo/v5"

func RegisterEchoRoutes(g *echo.Group) {
	g.Add("GET", "/own-registrar", nil)
}
`
	res, err := Scan(writeTree(t, files))
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	paths := byPath(res)
	for _, want := range []string{"GET /mw-health", "GET /own-registrar"} {
		if _, ok := paths[want]; !ok {
			t.Errorf("%s not registered", want)
		}
	}
}

// A helper of the middleware package that is no wrapper the scan knows is
// followed into its body, where it adds a permission; and a name that
// shadows an import is not read as that import.
func TestScan_V3HelperAndShadow(t *testing.T) {
	files := maps.Clone(v3Fixture)
	files["backend/internal/middleware/things.go"] = `package middleware

import (
	"github.com/danielgtaylor/huma/v2"

	"getarcane.dev/arcane/v3/pkg/authz"
)

func RequireThingsRead(api huma.API, op huma.Operation) huma.Operation {
	op.Middlewares = append(op.Middlewares, RequirePermission(api, authz.PermThingsRead)...)
	return op
}
`
	files["backend/pkg/authz/maps.go"] = `package authz

var ReadMap = map[string]string{"a": PermThingsRead, "b": PermThingsStop}
`
	files["backend/internal/extra/helper.go"] = `package extra

import (
	"github.com/danielgtaylor/huma/v2"

	"getarcane.dev/arcane/v3/internal/middleware"
)

func Register(api huma.API) {
	huma.Register(api, middleware.RequireThingsRead(api, huma.Operation{OperationID: "helper-read", Method: "GET", Path: "/helper"}), nil)
}
`
	res, err := Scan(writeTree(t, files))
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if a := byOperation(res)["helper-read"].Auth; !slices.Equal(a.Permissions, []string{"things:read"}) {
		t.Errorf("helper-read: %+v", a)
	}

	files["backend/internal/extra/shadow.go"] = `package extra

import (
	"github.com/danielgtaylor/huma/v2"

	"getarcane.dev/arcane/v3/internal/middleware"
	"getarcane.dev/arcane/v3/pkg/authz"
)

var _ = authz.PermThingsRead

func Shadow(api huma.API, authz *holder) {
	middleware.RegisterWithActionPermissions(api, huma.Operation{OperationID: "shadow", Method: "POST", Path: "/shadow"}, "action", authz.ReadMap, nil)
}
`
	if _, err = Scan(writeTree(t, files)); err == nil || !strings.Contains(err.Error(), "cannot read the permissions chosen by action (authz.ReadMap)") {
		t.Errorf("a parameter named as an import: %v", err)
	}
}
