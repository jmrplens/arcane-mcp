// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package arcanescan

import (
	"maps"
	"strings"
	"testing"
)

// v32GroupFiles widen the struct-parameter and helper-result groups:
// a group a helper takes in a struct and returns, the field among others,
// two registrations on one parameter (the call sites read once), a call of
// another package's same-named method, a generic call, and a helper that
// also returns through another call.
var v32GroupFiles = map[string]string{
	"backend/api/ws/handler.go": `package ws

import (
	"github.com/labstack/echo/v5"

	"getarcane.dev/arcane/v3/internal/middleware"
	"getarcane.dev/arcane/v3/pkg/authz"
)

type HandlerParams struct {
	Name  string
	Group *echo.Group
}

func wsRoutes() []middleware.EchoRoute {
	return []middleware.EchoRoute{{Method: "GET", Path: "/agents/:id/ws/things/:thingId/terminal", Permission: authz.PermExec}}
}

func moreRoutes() []middleware.EchoRoute {
	return []middleware.EchoRoute{{Method: "GET", Path: "/agents/:id/ws/things/:thingId/more", Permission: authz.PermExec}}
}

func NewWebSocketHandler(p HandlerParams) {
	middleware.RegisterEchoRoutes(p.Group, wsRoutes())
	middleware.RegisterEchoRoutes(p.Group, moreRoutes())
}
`,
	"backend/internal/bootstrap/router.go": `package bootstrap

import (
	"net"

	"github.com/labstack/echo/v5"

	"getarcane.dev/arcane/v3/api/ws"
	"getarcane.dev/arcane/v3/internal/middleware"
	"getarcane.dev/arcane/v3/pkg/authz"
)

func fallback() (*echo.Echo, []*net.IPNet) { return nil, nil }

func newBaseRouter() (*echo.Echo, []*net.IPNet) {
	e := echo.NewWithConfig(echo.Config{})
	defer func() { _ = recover() }()
	if e == nil {
		return fallback()
	}
	return e, nil
}

func pickGroup(p ws.HandlerParams) (*echo.Group, error) { return p.Group, nil }

func tunnelRoutes() []middleware.EchoRoute {
	return []middleware.EchoRoute{{Method: "GET", Path: "/tunnel/connect", Permission: authz.PermExec}}
}

func pickedRoutes() []middleware.EchoRoute {
	return []middleware.EchoRoute{{Method: "GET", Path: "/picked", Permission: authz.PermExec}}
}

func newRouter(h *thing) {
	e, nets := newBaseRouter()
	_ = nets
	apiGroup := e.Group("/api")
	middleware.RegisterEchoRoutes(apiGroup, tunnelRoutes())
	g, _ := pickGroup(ws.HandlerParams{Group: e.Group("/api")})
	middleware.RegisterEchoRoutes(g, pickedRoutes())
	h.NewWebSocketHandler(nil)
	_ = ident[int](1)
	finish(apiGroup)
}

type thing struct{}

func (thing) NewWebSocketHandler(x any) {}

func ident[T any](v T) T { return v }

func finish(apiGroup *echo.Group) {
	ws.NewWebSocketHandler(ws.HandlerParams{Name: "x", Group: apiGroup})
}
`,
}

// TestScan_V32GroupEdges: the groups of v32GroupFiles are all followed.
func TestScan_V32GroupEdges(t *testing.T) {
	files := v32EdgeFixture()
	maps.Copy(files, v32GroupFiles)
	res, err := Scan(writeTree(t, files))
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	routes := byPath(res)
	for _, want := range []string{"GET /agents/{id}/ws/things/{thingId}/terminal", "GET /agents/{id}/ws/things/{thingId}/more", "GET /picked", "GET /tunnel/connect"} {
		if r, ok := routes[want]; !ok || r.Kind != KindEcho {
			t.Errorf("%s not registered: %+v", want, r)
		}
	}
}

// TestScan_V32GroupRefusals: each group the scan cannot follow is refused.
func TestScan_V32GroupRefusals(t *testing.T) {
	cases := map[string]struct{ file, want string }{
		"two calls in one function": {`package extra

import "getarcane.dev/arcane/v3/api/ws"

func Again() {
	ws.NewWebSocketHandler(ws.HandlerParams{})
	ws.NewWebSocketHandler(ws.HandlerParams{})
}
`, "RegisterEchoRoutes on p.Group"},
		"a parameter for the literal": {`package extra

import "getarcane.dev/arcane/v3/api/ws"

func Pass(p ws.HandlerParams) { ws.NewWebSocketHandler(p) }
`, "RegisterEchoRoutes on p.Group"},
		"an unkeyed literal": {`package extra

import "getarcane.dev/arcane/v3/api/ws"

func Unkeyed() { ws.NewWebSocketHandler(ws.HandlerParams{"x", nil}) }
`, "RegisterEchoRoutes on p.Group"},
		"a literal of other keys": {`package extra

import "getarcane.dev/arcane/v3/api/ws"

func Keys() { ws.NewWebSocketHandler(map[string]any{"Group": nil}) }
`, "RegisterEchoRoutes on p.Group"},
		"a method's parameter": {`package extra

import (
	"getarcane.dev/arcane/v3/api/ws"
	"getarcane.dev/arcane/v3/internal/middleware"
)

type H struct{}

func (H) Setup(p ws.HandlerParams) { middleware.RegisterEchoRoutes(p.Group, nil) }
`, "RegisterEchoRoutes on p.Group"},
		"a closure's parameter": {`package extra

import (
	"getarcane.dev/arcane/v3/api/ws"
	"getarcane.dev/arcane/v3/internal/middleware"
)

func Closure() {
	f := func(p ws.HandlerParams) { middleware.RegisterEchoRoutes(p.Group, nil) }
	f(ws.HandlerParams{})
}
`, "RegisterEchoRoutes on p.Group"},
		"a local's field": {`package extra

import (
	"getarcane.dev/arcane/v3/api/ws"
	"getarcane.dev/arcane/v3/internal/middleware"
)

func Local() {
	p := ws.HandlerParams{}
	middleware.RegisterEchoRoutes(p.Group, nil)
}
`, "RegisterEchoRoutes on p.Group"},
		"too few arguments at the call": {`package extra

import "getarcane.dev/arcane/v3/internal/middleware"

func Short(a int, p any) { middleware.RegisterEchoRoutes(p.Group, nil) }

func Caller() { Short(1) }
`, "RegisterEchoRoutes on p.Group"},
		"declared twice": {`package extra

import "getarcane.dev/arcane/v3/internal/middleware"

func Twice(p any) { middleware.RegisterEchoRoutes(p.Group, nil) }

func Twice(p any) {}

func Call() { Twice(struct{ Group any }{}) }
`, "RegisterEchoRoutes on p.Group"},
		"an unkeyed literal of its own": {`package extra

import "getarcane.dev/arcane/v3/internal/middleware"

type P struct{ Group any }

func Reg(p P) { middleware.RegisterEchoRoutes(p.Group, nil) }

func Call() { Reg(P{nil}) }
`, "RegisterEchoRoutes on p.Group"},
		"a map literal of its own": {`package extra

import "getarcane.dev/arcane/v3/internal/middleware"

func Reg(p map[string]any) { middleware.RegisterEchoRoutes(p.Group, nil) }

func Call() { Reg(map[string]any{"Group": nil}) }
`, "RegisterEchoRoutes on p.Group"},
		"a variable at the one call": {`package extra

import "getarcane.dev/arcane/v3/internal/middleware"

type P struct{ Group any }

func Reg(p P) { middleware.RegisterEchoRoutes(p.Group, nil) }

func Call(x P) { Reg(x) }
`, "RegisterEchoRoutes on p.Group"},
		"an index": {`package extra

import "getarcane.dev/arcane/v3/internal/middleware"

func Index(groups []any) { middleware.RegisterEchoRoutes(groups[0], nil) }
`, "RegisterEchoRoutes on groups[0]"},
		"a helper with no such return": {`package extra

import (
	"github.com/labstack/echo/v5"

	"getarcane.dev/arcane/v3/internal/middleware"
)

func both() (*echo.Echo, error) { return pair() }

func Routes() {
	e, _ := both()
	middleware.RegisterEchoRoutes(e.Group("/api"), nil)
}
`, "which the scan cannot follow to a group"},
		"a result assigned later": {`package extra

import (
	"github.com/labstack/echo/v5"

	"getarcane.dev/arcane/v3/internal/middleware"
)

func base() (*echo.Echo, error) { return echo.New(), nil }

func Routes() {
	middleware.RegisterEchoRoutes(e.Group("/api"), nil)
	e, _ := base()
	_ = e
}
`, "which the scan cannot follow to a group"},
		"a range over a map": {`package extra

import (
	"github.com/danielgtaylor/huma/v2"

	"getarcane.dev/arcane/v3/internal/middleware"
)

func Routes(api huma.API) {
	routes := map[string]struct{ id string }{"a": {id: "x"}}
	for _, r := range routes {
		middleware.RegisterWithPermission(api, huma.Operation{OperationID: r.id, Method: "GET", Path: "/x"}, "p", nil)
	}
}
`, "cannot resolve the operation's id"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			files := v32Fixture()
			files["backend/internal/extra/extra.go"] = tc.file
			_, err := Scan(writeTree(t, files))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
}
