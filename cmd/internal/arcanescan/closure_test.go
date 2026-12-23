// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package arcanescan

import (
	"maps"
	"slices"
	"strings"
	"testing"
)

// scimModule is Arcane main's SCIM registrations (backend/internal/scim,
// after v3.4.2), cut down: a local closure builds every operation from its
// arguments (a path joined to a package constant, Hidden computed from the
// summary), and the /Me operations are registered over a []string literal
// of methods, their ids joined to the method.
const scimModule = `package scim

import (
	"cmp"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"getarcane.dev/arcane/v3/internal/middleware"
	"getarcane.dev/arcane/v3/pkg/authz"
)

const basePath = "/scim/v2"

type handler struct{}

func (h *handler) authenticate(ctx huma.Context, next func(huma.Context)) {}

func Register(api huma.API) {
	h := &handler{}
	protocol := func(operationID, method, path, summary string, status int) huma.Operation {
		return huma.Operation{
			OperationID:   operationID,
			Method:        method,
			Path:          basePath + path,
			Summary:       cmp.Or(summary, "Unsupported SCIM endpoint"),
			Hidden:        summary == "",
			DefaultStatus: status,
			Security:      []map[string][]string{},
			Middlewares:   huma.Middlewares{h.authenticate},
		}
	}

	huma.Register(api, protocol("scim-list-users", http.MethodGet, "/Users", "List SCIM users", http.StatusOK), nil)
	huma.Register(api, protocol("scim-delete-user", http.MethodDelete, "/Users/{id}", "Delete a SCIM user", http.StatusNoContent), nil)
	huma.Register(api, protocol("scim-bulk", http.MethodPost, "/Bulk", "", http.StatusOK), nil)
	for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodDelete} {
		huma.Register(api, protocol("scim-me-"+method, method, "/Me", "", http.StatusOK), nil)
	}
	op := protocol("scim-get-user", http.MethodGet, "/Users/{id}", "Get a SCIM user", http.StatusOK)
	huma.Register(api, op, nil)

	middleware.RegisterWithPermission(api, middleware.RequireGlobalAdmin(api, huma.Operation{
		OperationID: "rotate-scim-token",
		Method:      http.MethodPost,
		Path:        "/scim/token",
		Security:    []map[string][]string{{"BearerAuth": {}}},
	}), authz.PermThingsStart, nil)
}
`

func TestScan_ClosureOperations_ArcaneMainSCIM(t *testing.T) {
	files := maps.Clone(v3Fixture)
	files["backend/internal/scim/module.go"] = scimModule
	res, err := Scan(writeTree(t, files))
	if err != nil {
		t.Fatal(err)
	}
	ops := byOperation(res)
	cases := []struct {
		id, method, path, source string
		hidden                   bool
	}{
		{"scim-list-users", "GET", "/scim/v2/Users", "scim/module.go:34", false},
		{"scim-delete-user", "DELETE", "/scim/v2/Users/{id}", "scim/module.go:35", false},
		{"scim-bulk", "POST", "/scim/v2/Bulk", "scim/module.go:36", true},
		// Cited at the element of the []string literal, as the pprof
		// operations are at theirs.
		{"scim-me-GET", "GET", "/scim/v2/Me", "scim/module.go:37", true},
		{"scim-me-POST", "POST", "/scim/v2/Me", "scim/module.go:37", true},
		{"scim-me-DELETE", "DELETE", "/scim/v2/Me", "scim/module.go:37", true},
		{"scim-get-user", "GET", "/scim/v2/Users/{id}", "scim/module.go:41", false},
	}
	for _, c := range cases {
		r, ok := ops[c.id]
		if !ok {
			t.Errorf("%s: not found", c.id)
			continue
		}
		if r.Method != c.method || r.Path != c.path || r.Hidden != c.hidden || !strings.HasSuffix(r.Source, c.source) {
			t.Errorf("%s: %s %s hidden=%v at %s, want %s %s hidden=%v at %s", c.id, r.Method, r.Path, r.Hidden, r.Source, c.method, c.path, c.hidden, c.source)
		}
		// Security: [] opts out of user authentication; the SCIM token
		// check is a middleware the scan does not know.
		if r.Auth.Class() != ClassPublic || !slices.Equal(r.Auth.Other, []string{"h.authenticate"}) {
			t.Errorf("%s: %s other %v, want public other [h.authenticate]", c.id, r.Auth.Class(), r.Auth.Other)
		}
	}
	if r := ops["rotate-scim-token"]; r.Auth.Class() != ClassAdmin || !slices.Equal(r.Auth.Credentials, []string{CredentialSession}) {
		t.Errorf("rotate-scim-token: %s %v", r.Auth.Class(), r.Auth.Credentials)
	}
	scim := 0
	for _, r := range ops {
		if strings.Contains(r.Source, "/scim/") {
			scim++
		}
	}
	if scim != len(cases)+1 {
		t.Errorf("found %d SCIM operations, want %d", scim, len(cases)+1)
	}
}

// What a closure reads besides its parameters: a variable it captures has
// the value it holds where the call is; a parameter shadows a range
// variable of the same name; Hidden is computed from booleans, negations,
// != and package constants.
func TestScan_ClosureOperations_Bindings(t *testing.T) {
	files := maps.Clone(v3Fixture)
	files["backend/internal/scim/module.go"] = `package scim

import "github.com/danielgtaylor/huma/v2"

const hideAll = false

func Register(api huma.API) {
	prefix := "/old"
	mk := func(id, method string, hide bool) huma.Operation {
		return huma.Operation{OperationID: id, Method: method, Path: prefix + "/" + id, Hidden: !(hide != hideAll)}
	}
	prefix = "/new"
	for _, method := range []string{"GET", "PUT"} {
		huma.Register(api, mk("shadow-"+method, "DELETE", true), nil)
	}
	huma.Register(api, mk("shown", "GET", false), nil)
	huma.Register(api, mk("paren", "GET", (true)), nil)
	wrapped := func(id string) huma.Operation { return mk("wrapped-"+id, "PATCH", true) }
	huma.Register(api, wrapped("x"), nil)
	built := func(id string) huma.Operation {
		op := huma.Operation{OperationID: id, Method: "GET", Path: "/built"}
		op.Hidden = true
		return op
	}
	huma.Register(api, built("built"), nil)
	anon := func(string) huma.Operation { return huma.Operation{OperationID: "anon", Method: "GET", Path: "/anon"} }
	huma.Register(api, anon("x"), nil)
	blank := func(_ string, id string) huma.Operation {
		_ = func() int { return 1 }
		return huma.Operation{OperationID: id, Method: "GET", Path: "/blank", Hidden: id != "blank"}
	}
	huma.Register(api, blank("x", "blank"), nil)
	eq := func(id string, hide bool) huma.Operation {
		return huma.Operation{OperationID: id, Method: "GET", Path: "/eq", Hidden: hide == hideAll}
	}
	huma.Register(api, eq("eq", false), nil)
	local := true
	huma.Register(api, huma.Operation{OperationID: "local-hidden", Method: "GET", Path: "/lh", Hidden: local}, nil)
	for _, hide := range []bool{true} {
		huma.Register(api, huma.Operation{OperationID: "ranged-hidden", Method: "GET", Path: "/rh", Hidden: hide}, nil)
	}
	for _, neg := range []bool{true} {
		neg := !neg
		huma.Register(api, huma.Operation{OperationID: "negated-range", Method: "GET", Path: "/nr", Hidden: neg}, nil)
	}
}
`
	res, err := Scan(writeTree(t, files))
	if err != nil {
		t.Fatal(err)
	}
	ops := byOperation(res)
	for id, want := range map[string]Route{
		"shadow-GET": {Method: "DELETE", Path: "/new/shadow-GET"},
		"shadow-PUT": {Method: "DELETE", Path: "/new/shadow-PUT"},
		"shown":      {Method: "GET", Path: "/new/shown", Hidden: true},
		"paren":      {Method: "GET", Path: "/new/paren"},
		"wrapped-x":  {Method: "PATCH", Path: "/new/wrapped-x"},
		"built":      {Method: "GET", Path: "/built", Hidden: true},
		"anon":       {Method: "GET", Path: "/anon"},
		"blank":      {Method: "GET", Path: "/blank"},
		"eq":         {Method: "GET", Path: "/eq", Hidden: true},
		// A local and a range value over a []bool literal.
		"local-hidden":  {Method: "GET", Path: "/lh", Hidden: true},
		"ranged-hidden": {Method: "GET", Path: "/rh", Hidden: true},
		// neg := !neg reads the range's neg on its right: not hidden.
		"negated-range": {Method: "GET", Path: "/nr"},
	} {
		r, ok := ops[id]
		if !ok || r.Method != want.Method || r.Path != want.Path || r.Hidden != want.Hidden {
			t.Errorf("%s: found %v, %s %s hidden=%v, want %s %s hidden=%v", id, ok, r.Method, r.Path, r.Hidden, want.Method, want.Path, want.Hidden)
		}
	}
}

// An Echo route registered over a []string literal is one route per
// element, at its own path.
func TestScan_EchoRoutes_OverAStringSlice(t *testing.T) {
	files := maps.Clone(v3Fixture)
	files["backend/internal/scim/echo.go"] = `package scim

import "github.com/labstack/echo/v5"

func Routes(group *echo.Group) {
	for _, p := range []string{"/a", "/b"} {
		group.GET(p, nil)
	}
}
`
	res, err := Scan(writeTree(t, files))
	if err != nil {
		t.Fatal(err)
	}
	routes := byPath(res)
	for _, k := range []string{"GET /a", "GET /b"} {
		if _, ok := routes[k]; !ok {
			t.Errorf("%s: not found in %v", k, slices.Collect(maps.Keys(routes)))
		}
	}
}

// A range variable the range's body binds anew where the call is, or
// that a function literal outside the range or binding its own of that
// name cannot see, is never read as the element: Go reads the other
// binding there. The scan reads such names as it did before it bound
// range values (a local, an unresolved {name}, a refusal), and keeps the
// element where only name := name rebinds it, where the new binding is
// in a block the call is not in, where the literal inside the range reads
// it, and not when a local assigned before the range reads that name.
func TestScan_RangeValues_ShadowedReadAsGoDoes(t *testing.T) {
	files := maps.Clone(v3Fixture)
	files["backend/internal/scim/shadow.go"] = `package scim

import (
	"github.com/danielgtaylor/huma/v2"
	"github.com/labstack/echo/v5"
)

func Routes(group *echo.Group) {
	for _, p := range []string{"/a", "/b"} {
		p := "/rvecho" + p
		group.GET(p, nil)
	}
	for _, kept := range []string{"/c", "/d"} {
		kept := kept
		group.GET(kept, nil)
	}
	u := "/outer"
	q := u + "/x"
	for _, u := range []string{"/u"} {
		group.GET(u+q, nil)
	}
	for _, w := range []string{"/w1"} {
		if len(w) > 0 {
			w := "/w9"
			_ = w
		}
		group.GET(w, nil)
	}
	plus := "/plus"
	plus += "/more"
	group.GET(plus, nil)
}

func Register(api huma.API) {
	mk := func(id string) huma.Operation {
		p := "/rv/fixed"
		return huma.Operation{OperationID: id, Method: "GET", Path: p}
	}
	for _, p := range []string{"a", "b"} {
		huma.Register(api, mk("rv-"+p), nil)
	}
	q := "/rv/outer"
	outer := func(id string) huma.Operation {
		return huma.Operation{OperationID: id, Method: "GET", Path: q}
	}
	for _, q := range []string{"a", "b"} {
		huma.Register(api, outer("outer-"+q), nil)
	}
	for _, s := range []string{"/in/a", "/in/b"} {
		inside := func(id string) huma.Operation {
			return huma.Operation{OperationID: id, Method: "GET", Path: s}
		}
		huma.Register(api, inside("inside"+s), nil)
	}
	for _, u := range []string{"/own/a"} {
		own := func(id string) huma.Operation {
			u := "/own/fixed"
			return huma.Operation{OperationID: id, Method: "GET", Path: u}
		}
		huma.Register(api, own("own"+u), nil)
	}
	for _, v := range []string{"/par/a"} {
		param := func(v string) huma.Operation {
			return huma.Operation{OperationID: "param" + v, Method: "GET", Path: v}
		}
		huma.Register(api, param(v+"/x"), nil)
	}
}
`
	res, err := Scan(writeTree(t, files))
	if err != nil {
		t.Fatal(err)
	}
	routes := byPath(res)
	// p := "/rvecho" + p reads the range's p on its right; x += y is
	// x = x + y (before, it read as x = y).
	for _, k := range []string{"GET /rvecho/a", "GET /rvecho/b", "GET /c", "GET /d", "GET /u/outer/x", "GET /w1", "GET /plus/more"} {
		if _, ok := routes[k]; !ok {
			t.Errorf("%s: not found in %v", k, slices.Sorted(maps.Keys(routes)))
		}
	}
	for _, k := range []string{"GET /a", "GET /b", "GET /u/u/x", "GET /w9", "GET /more"} {
		if _, ok := routes[k]; ok {
			t.Errorf("%s: read as the element, which Go does not serve", k)
		}
	}
	ops := byOperation(res)
	for id, path := range map[string]string{
		"rv-a": "/rv/fixed", "rv-b": "/rv/fixed",
		"outer-a": "/rv/outer", "outer-b": "/rv/outer",
		"inside/in/a": "/in/a", "inside/in/b": "/in/b",
		"own/own/a":     "/own/fixed",
		"param/par/a/x": "/par/a/x",
	} {
		if r, ok := ops[id]; !ok || r.Path != path {
			t.Errorf("%s: found %v at %q, want %q", id, ok, r.Path, path)
		}
	}
}

func TestScan_ClosureOperations_Refusals(t *testing.T) {
	cases := map[string]struct{ body, want string }{
		"assigned twice": {`mk := func() huma.Operation { return huma.Operation{OperationID: "x", Method: "GET", Path: "/x"} }
	mk = func() huma.Operation { return huma.Operation{OperationID: "y", Method: "GET", Path: "/y"} }
	huma.Register(api, mk(), nil)`, "cannot follow the call of the local mk that builds the operation: it is assigned 2 times"},
		"no function literal": {`mk := factory()
	huma.Register(api, mk(), nil)`, "it holds no function literal assigned before the call"},
		"assigned after the call": {`huma.Register(api, mk(), nil)
	var mk = func() huma.Operation { return huma.Operation{OperationID: "x", Method: "GET", Path: "/x"} }`, "it holds no function literal assigned before the call"},
		"two returns": {`mk := func(admin bool) huma.Operation {
		if admin {
			return huma.Operation{OperationID: "a", Method: "GET", Path: "/a"}
		}
		return huma.Operation{OperationID: "x", Method: "GET", Path: "/x"}
	}
	huma.Register(api, mk(true), nil)`, "its function literal returns in 2 places"},
		"no return": {`mk := func() huma.Operation { panic("x") }
	huma.Register(api, mk(), nil)`, "its function literal returns in 0 places"},
		"two results": {`mk := func() (huma.Operation, error) { return huma.Operation{OperationID: "x", Method: "GET", Path: "/x"}, nil }
	huma.Register(api, mk(), nil)`, "its function literal returns no single value"},
		"variadic": {`mk := func(ids ...string) huma.Operation { return huma.Operation{OperationID: ids[0], Method: "GET", Path: "/x"} }
	huma.Register(api, mk("x"), nil)`, "its function literal is variadic"},
		"argument count": {`mk := func(id, path string) huma.Operation { return huma.Operation{OperationID: id, Method: "GET", Path: path} }
	huma.Register(api, mk("x"), nil)`, "1 arguments for 2 parameters"},
		"a local shared with the outside": {`p := "/outer"
	mk := func() huma.Operation {
		p := "/inner"
		return huma.Operation{OperationID: "x", Method: "GET", Path: p}
	}
	huma.Register(api, mk(), nil)`, "its function literal assigns p, which is assigned outside it too"},
		"a literal that calls itself": {`var mk func() huma.Operation
	mk = func() huma.Operation { return mk() }
	huma.Register(api, mk(), nil)`, "operation nested too deep"},
		"a field assigned inside and outside": {`mk := func() huma.Operation {
		other.Hidden = false
		return huma.Operation{OperationID: "x", Method: "GET", Path: "/x"}
	}
	other.Hidden = true
	huma.Register(api, mk(), nil)`, "its function literal assigns other, which is assigned outside it too"},
		"a function value a parameter holds": {`huma.Register(api, build(), nil)`, "cannot follow the call of build, a function value a parameter holds"},
		"a function value a literal's parameter holds": {`register := func(mk func() huma.Operation) { huma.Register(api, mk(), nil) }
	_ = register`, "cannot follow the call of mk, a function value a parameter holds"},
		"an unbound parameter": {`mk := func(id string) huma.Operation { return huma.Operation{OperationID: id, Method: "GET", Path: "/x"} }
	huma.Register(api, mk(name), nil)`, "cannot resolve the operation's id"},
		"hidden by a parameter":              {`huma.Register(api, huma.Operation{OperationID: "x", Method: "GET", Path: "/x", Hidden: flag}, nil)`, "operation x: cannot resolve its Hidden (flag)"},
		"hidden by an unresolved comparison": {`huma.Register(api, huma.Operation{OperationID: "x", Method: "GET", Path: "/x", Hidden: name == ""}, nil)`, `cannot resolve its Hidden (name == "")`},
		"hidden by another operator":         {`huma.Register(api, huma.Operation{OperationID: "x", Method: "GET", Path: "/x", Hidden: true && flag}, nil)`, "cannot resolve its Hidden (true && flag)"},
		"hidden by a call":                   {`huma.Register(api, huma.Operation{OperationID: "x", Method: "GET", Path: "/x", Hidden: hide()}, nil)`, "cannot resolve its Hidden (hide())"},
		"hidden by a range variable": {`for _, h := range flags {
		huma.Register(api, huma.Operation{OperationID: "x", Method: "GET", Path: "/x", Hidden: h}, nil)
	}`, "cannot resolve its Hidden (h)"},
		"hidden by a range value a literal outside the range cannot see": {`h := flag
	mk := func(id string, _ bool) huma.Operation { return huma.Operation{OperationID: id, Method: "GET", Path: "/x", Hidden: h} }
	for _, h := range []bool{true} {
		huma.Register(api, mk("x", h), nil)
	}`, "cannot resolve its Hidden (h)"},
		"an Echo path from a range value whose address is taken": {`for _, addr := range []string{"/e"} {
		ptr := &addr
		*ptr = "/elsewhere"
		group.GET(addr, nil)
	}`, "cannot resolve the path of an Echo route ({addr})"},
		"an Echo path from a range value the body appends to": {`for _, inc := range []string{"/f"} {
		inc += "/more"
		group.GET(inc, nil)
	}`, "cannot resolve the path of an Echo route ({inc}/more)"},
		"an Echo path from a struct element a local hides": {`for _, r := range []struct{ Path string }{{Path: "/s1"}} {
		r := struct{ Path string }{Path: "/s9"}
		group.GET(r.Path, nil)
	}`, "cannot resolve the path of an Echo route ({Path})"},
		"an Echo path from a struct element the body replaces": {`for _, r := range []struct{ Path string }{{Path: "/s1"}} {
		r = struct{ Path string }{Path: "/s9"}
		group.GET(r.Path, nil)
	}`, "cannot resolve the path of an Echo route ({Path})"},
		"hidden by an unknown name": {`huma.Register(api, huma.Operation{OperationID: "x", Method: "GET", Path: "/x", Hidden: other.Hidden}, nil)`, "cannot resolve its Hidden (other.Hidden)"},
		"hidden by an unbound closure parameter": {`mk := func(h bool) huma.Operation { return huma.Operation{OperationID: "x", Method: "GET", Path: "/x", Hidden: h} }
	huma.Register(api, mk(flag), nil)`, "cannot resolve its Hidden (h)"},
		"hidden by a comparison with an unresolved right side": {`huma.Register(api, huma.Operation{OperationID: "x", Method: "GET", Path: "/x", Hidden: "a" == name}, nil)`, `cannot resolve its Hidden ("a" == name)`},
		"hidden by constants that name each other":             {`huma.Register(api, huma.Operation{OperationID: "x", Method: "GET", Path: "/x", Hidden: loopA}, nil)`, "cannot resolve its Hidden (loopA)"},
		"hidden by an unknown name of no package":              {`huma.Register(api, huma.Operation{OperationID: "x", Method: "GET", Path: "/x", Hidden: nowhere}, nil)`, "cannot resolve its Hidden (nowhere)"},
		"hidden by a receive":                                  {`huma.Register(api, huma.Operation{OperationID: "x", Method: "GET", Path: "/x", Hidden: <-done}, nil)`, "cannot resolve its Hidden (<-done)"},
		"a table element that is no struct literal":            {`middleware.RegisterEchoRoutes(group, values())`, "an Echo table route that is no struct literal (route)"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			files := maps.Clone(v3Fixture)
			files["backend/internal/bad/bad.go"] = `package bad

import (
	"github.com/danielgtaylor/huma/v2"
	"github.com/labstack/echo/v5"

	"getarcane.dev/arcane/v3/internal/middleware"
)

func values() []middleware.EchoRoute { return []middleware.EchoRoute{route} }

// build and mk are package functions too: a parameter of their name
// shadows them.
func build() huma.Operation { return huma.Operation{OperationID: "pkg", Method: "GET", Path: "/pkg"} }
func mk() huma.Operation    { return huma.Operation{OperationID: "pkg", Method: "GET", Path: "/pkg"} }

// Constants that name each other resolve to nothing.
const (
	loopA = loopB
	loopB = loopA
)

func Bad(api huma.API, group *echo.Group, name string, flag bool, flags []bool, other *thing, build func() huma.Operation, done chan bool) {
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
