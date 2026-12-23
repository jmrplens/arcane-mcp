// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package arcanescan

import (
	"errors"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// shapes adds to the fixture the shapes that look like a registration, a
// group or a middleware and are not, and the ones whose answer depends on
// where a statement stands: each pins one decision of the scan.
var shapes = map[string]string{
	"backend/internal/shapes/echo.go": `package shapes

import "github.com/labstack/echo/v5"

const (
	kindA = iota
	kindB
)

func Setup(group *echo.Group, auth *AuthMiddleware, h *Handler) {
	signed := group.Group("/signed", auth.WithAdminNotRequired().Add())
	signed.GET("/plain", nil)
	late := group.Group("/late")
	late.GET("/y", nil)
	late.Use(auth.WithAdminRequired().Add())
	_ = kindA
	group.GET("/one", nil, limiter("x"))
	var p = "/varpath"
	group.GET(p, nil)
	var a, b = two()
	_, _ = a, b
	group.GET("/dup", nil)
	group.GET("/dup", nil)
	matcher := newMatcher()
	matcher.Add("GET", "/ws/x", "things:read")
	// A URL is no route path, on a receiver the scan cannot follow or in
	// a Match.
	h.client.GET("https://example.com/x", nil)
	group.Match([]string{"GET"}, "https://example.com/y", nil)
}
`,
	// Vendored code and test data are not Arcane's registrations.
	"backend/vendor/example.com/lib/lib.go": `package lib

import "github.com/danielgtaylor/huma/v2"

func R(api huma.API) {
	huma.Register(api, huma.Operation{OperationID: "vendored", Method: "GET", Path: "/vendored"}, nil)
}
`,
	"backend/internal/shapes/huma.go": `package shapes

import (
	"maps"
	"github.com/danielgtaylor/huma/v2"

	"github.com/getarcaneapp/arcane/backend/v2/internal/middleware"
)

func Register(api huma.API, sec []map[string][]string) {
	_ = huma.NewError(400, "bad", nil)
	huma.Register(api, huma.Operation{OperationID: "shown", Method: "GET", Path: "/shown", Hidden: false}, nil)
	huma.Register(api, huma.Operation{OperationID: "sec-param", Method: "GET", Path: "/secp", Security: []map[string][]string{{"BearerAuth": {}}}}, nil)
	huma.Register(api, huma.Operation{OperationID: "two-arg-mw", Method: "GET", Path: "/twoarg", Middlewares: huma.Middlewares{other(api, "x")}}, nil)
	base := huma.Operation{OperationID: "base", Method: "GET", Path: "/base", Middlewares: middleware.RequireGlobalAdmin(api)}
	huma.Register(api, huma.Operation{OperationID: "sel-mw", Method: "GET", Path: "/selmw", Middlewares: base.Tags}, nil)
}

// A local that shadows an imported package's name is the local: this is
// no call of middleware.RegisterWithPermission.
func Shadowed(api huma.API) {
	middleware := wrap()
	middleware.RegisterWithPermission(api, huma.Operation{OperationID: "shadow", Method: "GET", Path: "/shadow"}, "things:read", nil)
}
`,
}

func TestScan_Shapes(t *testing.T) {
	res := scanFixture(t, shapes)
	routes, ops := byPath(res), byOperation(res)
	echoCases := map[string]string{
		"GET /signed/plain": ClassAuthenticated, // signed in, no permission: not public
		"GET /late/y":       ClassPublic,        // a Use after the registration does not apply to it
		"GET /varpath":      ClassPublic,        // a path held by a var declaration
	}
	for key, class := range echoCases {
		r, ok := routes[key]
		if !ok {
			t.Errorf("%s: not found", key)
			continue
		}
		if r.Auth.Class() != class {
			t.Errorf("%s: %s, want %s", key, r.Auth.Class(), class)
		}
	}
	if r := routes["GET /one"]; r.Auth.Class() != ClassPublic || !slices.Equal(r.Auth.Other, []string{"limiter"}) {
		t.Errorf("GET /one (a one-argument middleware that is no permission): %+v", r.Auth)
	}
	if r := ops["shown"]; r.Hidden {
		t.Error("Hidden: false is not hidden")
	}
	if r := ops["sec-param"]; r.Auth.Public || !slices.Equal(r.Auth.Credentials, []string{CredentialSession}) {
		t.Errorf("a BearerAuth-only operation takes a session only: %+v", r.Auth)
	}
	if r := ops["two-arg-mw"]; r.Auth.Class() != ClassAuthenticated || !slices.Equal(r.Auth.Other, []string{"other"}) {
		t.Errorf("two-arg-mw (a two-argument middleware that is no RequirePermission): %+v", r.Auth)
	}
	if r := ops["sel-mw"]; r.Auth.Class() != ClassAuthenticated || !slices.Equal(r.Auth.Other, []string{"base.Tags"}) {
		t.Errorf("sel-mw (a field of an operation other than Middlewares): %+v", r.Auth)
	}
	if _, ok := ops["shadow"]; ok {
		t.Error("a method of a local named middleware registered an operation")
	}
	if _, ok := routes["GET https://example.com/never"]; ok {
		t.Error("a URL given to a client is no route")
	}
	if _, ok := ops["vendored"]; ok {
		t.Error("a registration under backend/vendor was read")
	}
	if _, ok := ops["base"]; ok {
		t.Error("an operation that is only built registered")
	}
}

// Routes come sorted by path, then method, then source, so two runs on one
// checkout print the same report.
func TestScan_RoutesInOrder(t *testing.T) {
	res := scanFixture(t, shapes)
	for i := 1; i < len(res.Routes); i++ {
		a, b := res.Routes[i-1], res.Routes[i]
		switch {
		case a.Path != b.Path:
			if a.Path > b.Path {
				t.Errorf("%s before %s", a.Path, b.Path)
			}
		case a.Method != b.Method:
			if a.Method > b.Method {
				t.Errorf("%s %s before %s %s", a.Method, a.Path, b.Method, b.Path)
			}
		case a.Source >= b.Source:
			t.Errorf("%s %s: %s before %s", a.Method, a.Path, a.Source, b.Source)
		}
	}
	var dup []string
	for _, r := range res.Routes {
		if r.Path == "/dup" {
			dup = append(dup, r.Source)
		}
	}
	if !slices.Equal(dup, []string{"backend/internal/shapes/echo.go:22", "backend/internal/shapes/echo.go:23"}) {
		t.Errorf("GET /dup at %v", dup)
	}
}

// What the scan cannot read is refused, never guessed.
func TestScan_ShapesRefused(t *testing.T) {
	cases := map[string]struct{ file, want string }{
		// A selector on a local that shadows an imported package is the
		// local's, which the scan cannot resolve.
		"a path from a local named like an import": {`package x

import (
	"maps"
	"github.com/labstack/echo/v5"

	"github.com/getarcaneapp/arcane/types/v2/paths"
)

func Setup(g *echo.Group) {
	paths := local()
	g.GET(paths.Base, nil)
}
`, "cannot resolve the path of an Echo route ({Base})"},
		// Route-shaped calls the scan cannot follow are findings, never
		// skipped.
		"a Huma convenience registrar": {`package x

import "github.com/danielgtaylor/huma/v2"

func R(api huma.API) { huma.Get(api, "/version/hidden", nil) }
`, "huma.Get registers an operation"},
		"a group a helper returns": {`package x

func Setup(group *echo.Group) {
	g := helperReturningGroup(group)
	g.GET("/sneaky", nil)
}
`, "Echo route GET /sneaky on g, which the scan cannot follow to a group"},
		"a struct field": {`package x

func (h *Handler) Setup() { h.extra.GET("/fieldroute", nil) }
`, "Echo route GET /fieldroute on h.extra"},
		"echo.New()": {`package x

func Setup() {
	side := echo.New()
	side.GET("/side", nil)
}
`, "Echo route GET /side on side"},
		"a Clone of a group": {`package x

func Setup(group *echo.Group) { group.Clone("/z").GET("/q", nil) }
`, "Echo route GET /q on group.Clone"},
		"Add on something that is no group": {`package x

func Setup(r *Router) { r.table.Add("GET", "/added", nil) }
`, "Echo route Add /added on r.table"},
		"Match": {`package x

func Setup(g *echo.Group) { g.Match([]string{"GET", "POST"}, "/both", nil) }
`, "Echo routes registered with Match (/both)"},
		// A helper that never returns an operation of its own stops at the
		// depth limit instead of recursing for ever.
		"an operation from a recursive helper": {`package x

import "github.com/danielgtaylor/huma/v2"

func loop(o huma.Operation) huma.Operation { return loop(o) }

func R(api huma.API) {
	huma.Register(api, loop(huma.Operation{OperationID: "x", Method: "GET", Path: "/x"}), nil)
}
`, "nested too deep"},
		// Two names from one value: the scan binds neither.
		"an operation from a two-value assignment": {`package x

import "github.com/danielgtaylor/huma/v2"

func makeOp() (huma.Operation, error) {
	return huma.Operation{OperationID: "x", Method: "GET", Path: "/x"}, nil
}

func R(api huma.API) {
	op, err := makeOp()
	_ = err
	huma.Register(api, op, nil)
}
`, "backend/api/x.go:12: op is not a local operation"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			files := map[string]string{"backend/go.mod": backendMod, "backend/api/x.go": c.file}
			for k, v := range fixture {
				if strings.HasPrefix(k, "types/") {
					files[k] = v
				}
			}
			root := writeTree(t, files)
			_, err := Scan(root)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("err = %v, want %q", err, c.want)
			}
			// Every place is cited relative to the checkout, with forward
			// slashes, once: never the OS path of the temporary checkout.
			if err != nil && (strings.Contains(err.Error(), root) || strings.Contains(err.Error(), filepath.ToSlash(root)) || strings.Contains(err.Error(), "\\")) {
				t.Errorf("err cites the OS path: %v", err)
			}
		})
	}
}

func TestPosAndCite(t *testing.T) {
	ix, err := load(writeTree(t, map[string]string{"backend/go.mod": backendMod, "backend/a/a.go": "package a\n\nfunc F() {}\n"}))
	if err != nil {
		t.Fatal(err)
	}
	if got := ix.pos(ix.files[0].f.Decls[0].Pos()); got != "backend/a/a.go:3" {
		t.Errorf("pos %q", got)
	}
	// A file outside the checkout (none the walk gives) keeps its path.
	ix.root = filepath.Join(t.TempDir(), "elsewhere")
	abs := ix.fset.Position(ix.files[0].f.Decls[0].Pos()).Filename
	if got := ix.pos(ix.files[0].f.Decls[0].Pos()); got != filepath.ToSlash(abs)+":3" {
		t.Errorf("pos outside the checkout %q, want %q", got, filepath.ToSlash(abs)+":3")
	}
	if got := cite("a.go:3", errors.New("a.go:3: x")).Error(); got != "a.go:3: x" {
		t.Errorf("cite at the same place %q", got)
	}
	if got := cite("a.go:3", errors.New("b.go:9: x")).Error(); got != "a.go:3: b.go:9: x" {
		t.Errorf("cite elsewhere %q", got)
	}
	if got := cite("a.go:3", errors.New("a.go:30: x")).Error(); got != "a.go:3: a.go:30: x" {
		t.Errorf("cite at another line of the file %q", got)
	}
}

// A pkg/authz helper that takes a *PermissionSet and a read of
// PermissionSet.Sudo are in-handler checks; a pkg/authz helper without a
// permission set, and the helpers' own bodies, are not.
func TestScan_AuthzHelpersAndSudoAreSites(t *testing.T) {
	files := map[string]string{
		"backend/go.mod": backendMod,
		"backend/pkg/authz/policy.go": `package authz

type PermissionSet struct{ Sudo bool }

func CanAccessCategory(ps *PermissionSet, id, env string) bool { return ps.Sudo }

func IsEnvScoped(perm string) bool { return perm != "" }
`,
		"backend/internal/x/handler.go": `package x

import "github.com/getarcaneapp/arcane/backend/v2/pkg/authz"

func (h *Handler) List(ps *authz.PermissionSet) bool {
	if authz.IsEnvScoped("a:b") {
		return false
	}
	if ps.Sudo {
		return true
	}
	return authz.CanAccessCategory(ps, "c", "")
}
`,
	}
	res, err := Scan(writeTree(t, files))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, s := range res.Sites {
		got = append(got, s.Source+" "+s.Func+" "+s.Expr)
	}
	want := []string{
		"backend/internal/x/handler.go:9 Handler.List ps.Sudo",
		`backend/internal/x/handler.go:12 Handler.List authz.CanAccessCategory(ps, "c", "")`,
	}
	if !slices.Equal(got, want) {
		t.Errorf("sites\n%q\nwant\n%q", got, want)
	}
}

// The credentials of each route come from its Security as Arcane's
// middleware reads it, the API's when it names none, and Echo's
// AuthMiddleware for an Echo route.
func TestScan_Credentials(t *testing.T) {
	res := scanFixture(t, map[string]string{"backend/internal/creds/creds.go": `package creds

import (
	"maps"
	"github.com/danielgtaylor/huma/v2"

	hu "github.com/getarcaneapp/arcane/backend/v2/pkg/utils/handlerutil"
)

func R(api huma.API) {
	huma.Register(api, huma.Operation{OperationID: "c-inherit", Method: "GET", Path: "/c/inherit"}, nil)
	huma.Register(api, huma.Operation{OperationID: "c-default", Method: "GET", Path: "/c/default", Security: hu.DefaultOperationSecurity()}, nil)
	hu.RegisterSecured(api, huma.Operation{OperationID: "c-secured", Method: "GET", Path: "/c/secured"}, "things:read", nil)
	huma.Register(api, huma.Operation{OperationID: "c-bearer", Method: "GET", Path: "/c/bearer", Security: []map[string][]string{{"BearerAuth": {}}}}, nil)
	huma.Register(api, huma.Operation{OperationID: "c-apikey", Method: "GET", Path: "/c/apikey", Security: []map[string][]string{{"ApiKeyAuth": {}}}}, nil)
	huma.Register(api, huma.Operation{OperationID: "c-optional", Method: "GET", Path: "/c/optional", Security: []map[string][]string{{"BearerAuth": {}}, {}}}, nil)
	huma.Register(api, huma.Operation{OperationID: "c-public", Method: "GET", Path: "/c/public", Security: []map[string][]string{}}, nil)
}
`})
	ops, routes := byOperation(res), byPath(res)
	all := []string{CredentialAPIKey, CredentialEnvironmentToken, CredentialSession}
	cases := map[string][]string{
		"c-inherit":  all,
		"c-default":  all,
		"c-secured":  all,
		"c-bearer":   {CredentialSession},
		"c-apikey":   {CredentialAPIKey, CredentialEnvironmentToken},
		"c-optional": nil,
		"c-public":   nil,
	}
	for id, want := range cases {
		r, ok := ops[id]
		if !ok {
			t.Errorf("%s: not found", id)
			continue
		}
		if !slices.Equal(r.Auth.Credentials, want) || r.Auth.Public != (want == nil) {
			t.Errorf("%s: credentials %v public %v, want %v", id, r.Auth.Credentials, r.Auth.Public, want)
		}
	}
	if r := routes["GET /debug/pprof"]; !slices.Equal(r.Auth.Credentials, all) {
		t.Errorf("an Echo route behind AuthMiddleware: %v", r.Auth.Credentials)
	}
	if r := routes["POST /webhooks/trigger/{token}"]; r.Auth.Credentials != nil {
		t.Errorf("a public Echo route: %v", r.Auth.Credentials)
	}
}

// Only a Security assigned to a local holding huma.DefaultConfig() is the
// API's: one assigned to another local (a literal, another package's
// DefaultConfig, another Huma function) is not.
func TestScan_APISecurityOnlyFromDefaultConfig(t *testing.T) {
	res := scanFixture(t, map[string]string{"backend/api/other.go": `package api

import (
	"github.com/danielgtaylor/huma/v2"

	"example.com/other"
)

func Others() {
	lit := huma.Config{}
	lit.Security = []map[string][]string{{"BearerAuth": {}}}
	foreign := other.DefaultConfig()
	foreign.Security = []map[string][]string{{"BearerAuth": {}}}
	cli := huma.DefaultFormats()
	cli.Security = []map[string][]string{{"BearerAuth": {}}}
}
`})
	if r := byOperation(res)["me"]; len(r.Auth.Credentials) != 3 {
		t.Errorf("me inherits the API's Security: %v", r.Auth.Credentials)
	}
}

func TestScan_CredentialsRefused(t *testing.T) {
	op := func(sec string) string {
		return `package x

import "github.com/danielgtaylor/huma/v2"

func R(api huma.API, sec []map[string][]string) {
	huma.Register(api, huma.Operation{OperationID: "o", Method: "GET", Path: "/o"` + sec + `}, nil)
}
`
	}
	cases := map[string]struct {
		files map[string]string
		want  string
	}{
		"a Security the scan cannot read": {map[string]string{"backend/api/api.go": apiConfig, "backend/x/x.go": op(", Security: sec")}, "cannot read the Security of operation o"},
		"a scheme Arcane does not read":   {map[string]string{"backend/api/api.go": apiConfig, "backend/x/x.go": op(`, Security: []map[string][]string{{"BasicAuth": {}}}`)}, `operation o: security scheme "BasicAuth"`},
		"no API Security":                 {map[string]string{"backend/x/x.go": op("")}, "1 operations inherit the API's Security, which is assigned 0 times"},
		"the API's Security twice":        {map[string]string{"backend/api/api.go": apiConfig, "backend/api/other.go": strings.Replace(apiConfig, "func Config()", "func Other()", 1), "backend/x/x.go": op("")}, "assigned 2 times"},
		"an unreadable API Security": {map[string]string{"backend/api/api.go": `package api

import "github.com/danielgtaylor/huma/v2"

func Config(sec []map[string][]string) {
	c := huma.DefaultConfig("Arcane", "1")
	c.Security = sec
}
`, "backend/x/x.go": op("")}, "cannot read the API's Security at backend/api/api.go:7"},
		"a bad scheme in the API's Security": {map[string]string{"backend/api/api.go": strings.Replace(apiConfig, `"ApiKeyAuth"`, `"Cookie"`, 1), "backend/x/x.go": op("")}, `the API's Security at backend/api/api.go:7: security scheme "Cookie"`},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			files := map[string]string{"backend/go.mod": backendMod}
			maps.Copy(files, c.files)
			_, err := Scan(writeTree(t, files))
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("err = %v, want %q", err, c.want)
			}
		})
	}
}
