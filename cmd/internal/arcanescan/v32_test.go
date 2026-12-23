// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package arcanescan

import (
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"
)

// v32Files are the registration and check shapes Arcane v3.2.0 added, on
// top of v3Fixture: Huma operations registered over a local slice of
// anonymous structs (the pprof routes), an Echo table on a struct
// parameter's field (ws.HandlerParams.Group) and on a group of the Echo
// instance a helper returns with a second result (newBaseRouter), the
// resource-level PermissionSet methods, a container selection policy's
// Allows, and checking helpers that receive the permission they check.
var v32Files = map[string]string{
	"backend/pkg/authz/resource.go": `package authz

const (
	PermDiag     = "diagnostics:profile"
	PermExport   = "projects:export"
	PermExec     = "containers:exec"
	PermSyncRun  = "gitops:sync"
)

func (p *PermissionSet) Allows(perm, env string) bool                         { return true }
func (p *PermissionSet) AllowsResource(perm, env, typ, id string) bool         { return true }
func (p *PermissionSet) AllowsRoute(perm, env string) bool                     { return true }
func (p *PermissionSet) AllowsAnyResource(perm, env string, t ...string) bool  { return true }
func (p *PermissionSet) ResourceIDs(perm, env, typ string) []string            { return nil }

func NewSet() *PermissionSet { return nil }
`,
	"backend/internal/middleware/resource.go": `package middleware

import (
	"context"

	"github.com/labstack/echo/v5"

	"getarcane.dev/arcane/v3/pkg/authz"
)

type SyncInput struct {
	EnvID      string
	Permission string
	SyncID     string
}

func PermissionsFromContext(ctx context.Context) (*authz.PermissionSet, bool) { return nil, false }

func RequirePermissions(ctx context.Context, env string, perms []string) error {
	ps, _ := PermissionsFromContext(ctx)
	for _, perm := range perms {
		if !ps.Allows(perm, env) {
			return nil
		}
	}
	return nil
}

func SyncPermitted(ps *authz.PermissionSet, in SyncInput) bool {
	return ps.AllowsResource(in.Permission, in.EnvID, "gitops", in.SyncID)
}

func RequireSyncPermission(ctx context.Context, in SyncInput) error {
	ps, _ := PermissionsFromContext(ctx)
	if !SyncPermitted(ps, in) {
		return nil
	}
	return nil
}

func RequireRoutePermission(perm string) echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			ps, _ := PermissionsFromContext(nil)
			_ = ps.AllowsRoute(perm, "0")
			_ = RequirePermissions(nil, "0", []string{perm})
			return next(c)
		}
	}
}
`,
	"backend/internal/container/service.go": `package container

import (
	"context"

	"getarcane.dev/arcane/v3/internal/middleware"
	"getarcane.dev/arcane/v3/internal/settings"
)

type Service struct{ settings *settings.Service }

func (s *Service) CheckContainerAccess(ctx context.Context, env, perm, id string) error {
	ps, _ := middleware.PermissionsFromContext(ctx)
	if ps.Allows(perm, env) {
		return nil
	}
	_ = ps.ResourceIDs(perm, env, "container")
	return nil
}

func (s *Service) Summaries(ctx context.Context, labels map[string]string) bool {
	policy := s.settings.AutoUpdatePolicy(ctx)
	return policy.Allows(labels, nil)
}

func filter(policy settings.ContainerSelection, labels map[string]string) bool {
	return policy.Allows(labels, nil)
}
`,
	"backend/internal/settings/service.go": `package settings

import "context"

type Service struct{}

type ContainerSelection struct{}

func (p ContainerSelection) Allows(labels map[string]string, names []string) bool { return true }

func (s *Service) AutoUpdatePolicy(ctx context.Context) ContainerSelection { return ContainerSelection{} }
`,
	"backend/internal/thing/checks.go": `package thing

import (
	"context"

	"getarcane.dev/arcane/v3/internal/container"
	"getarcane.dev/arcane/v3/internal/middleware"
	"getarcane.dev/arcane/v3/pkg/authz"
)

type H struct{ svc *container.Service }

func (h *H) Exec(ctx context.Context, ps *authz.PermissionSet) error {
	_ = ps.AllowsResource(authz.PermExport, "0", "project", "p")
	_ = ps.AllowsRoute(authz.PermExport, "0")
	_ = ps.AllowsAnyResource(authz.PermExport, "0", "project")
	if err := middleware.RequirePermissions(ctx, "0", []string{authz.PermExport}); err != nil {
		return err
	}
	if err := h.svc.CheckContainerAccess(ctx, "0", authz.PermExec, "c1"); err != nil {
		return err
	}
	return middleware.RequireSyncPermission(ctx, middleware.SyncInput{EnvID: "0", Permission: authz.PermSyncRun})
}

func (h *H) requireAccess(ctx context.Context, perm string) error {
	return h.svc.CheckContainerAccess(ctx, "0", perm, "c2")
}

func (h *H) Logs(ctx context.Context) error {
	return h.requireAccess(ctx, authz.PermThingsRead)
}
`,
	"backend/api/handlers/diagnostics.go": `package handlers

import (
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"getarcane.dev/arcane/v3/internal/middleware"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/handlerutil"
)

func RegisterDiagnostics(api huma.API) {
	routes := []struct {
		id     string
		method string
		path   string
	}{
		{
			id:     "pprof-index",
			method: http.MethodGet,
			path:   "/agents/{id}/debug/pprof",
		},
		{
			id:     "pprof-symbol-lookup",
			method: http.MethodPost,
			path:   "/agents/{id}/debug/pprof/symbol",
		},
	}
	for _, r := range routes {
		middleware.RegisterWithPermission(api, huma.Operation{
			OperationID: r.id,
			Method:      r.method,
			Path:        r.path,
			Security:    handlerutil.DefaultOperationSecurity(),
		}, authz.PermDiag, nil)
	}
}
`,
	"backend/api/ws/handler.go": `package ws

import (
	"github.com/labstack/echo/v5"

	"getarcane.dev/arcane/v3/internal/middleware"
	"getarcane.dev/arcane/v3/pkg/authz"
)

type HandlerParams struct {
	Group *echo.Group
	Name  string
}

func wsRoutes() []middleware.EchoRoute {
	return []middleware.EchoRoute{{Method: "GET", Path: "/agents/:id/ws/things/:thingId/terminal", Permission: authz.PermExec}}
}

func NewWebSocketHandler(p HandlerParams) {
	middleware.RegisterEchoRoutes(p.Group, wsRoutes())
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

func newBaseRouter() (*echo.Echo, []*net.IPNet) {
	e := echo.NewWithConfig(echo.Config{})
	if e == nil {
		return nil, nil
	}
	return e, nil
}

func tunnelRoutes() []middleware.EchoRoute {
	return []middleware.EchoRoute{{Method: "GET", Path: "/tunnel/connect", Permission: authz.PermExec}}
}

func newRouter() {
	e, nets := newBaseRouter()
	_ = nets
	apiGroup := e.Group("/api")
	middleware.RegisterEchoRoutes(apiGroup, tunnelRoutes())
	finish(apiGroup)
}

func finish(apiGroup *echo.Group) {
	ws.NewWebSocketHandler(ws.HandlerParams{Group: apiGroup, Name: "x"})
}
`,
}

func v32Fixture() map[string]string {
	files := maps.Clone(v3Fixture)
	maps.Copy(files, v32Files)
	// v3Fixture's handler declares the PermissionSet methods it needs;
	// v32Files declares the rest beside them.
	return files
}

// TestScan_V32Shapes: the registrations of Arcane v3.2.0 the scan reads.
func TestScan_V32Shapes(t *testing.T) {
	res, err := Scan(writeTree(t, v32Fixture()))
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	ops := byOperation(res)
	idx, sym := ops["pprof-index"], ops["pprof-symbol-lookup"]
	if idx.Method != http.MethodGet || idx.Path != "/agents/{id}/debug/pprof" || !slices.Equal(idx.Auth.Permissions, []string{"diagnostics:profile"}) || !slices.Equal(idx.Auth.Credentials, AllCredentials) {
		t.Errorf("pprof-index, registered in a range over a local slice: %+v", idx)
	}
	if sym.Method != http.MethodPost || sym.Path != "/agents/{id}/debug/pprof/symbol" {
		t.Errorf("pprof-symbol-lookup: %+v", sym)
	}
	if idx.Source == sym.Source || !strings.HasPrefix(idx.Source, "backend/api/handlers/diagnostics.go:") {
		t.Errorf("each ranged operation is cited at its element: %s, %s", idx.Source, sym.Source)
	}
	routes := byPath(res)
	term := routes["GET /agents/{id}/ws/things/{thingId}/terminal"]
	if term.Kind != KindEcho || !slices.Equal(term.Auth.Permissions, []string{"containers:exec"}) {
		t.Errorf("an Echo table on a struct parameter's Group field, traced to its one call site: %+v", term)
	}
	var tunnels int
	for _, r := range res.Routes {
		if r.Path == "/tunnel/connect" && strings.HasPrefix(r.Source, "backend/internal/bootstrap/router.go:") {
			tunnels++
		}
	}
	if tunnels != 1 {
		t.Errorf("an Echo table on a group of the Echo instance a helper returns as its first result: %d routes", tunnels)
	}
}

// TestScan_V32Sites: the resource-level checks are sites, a container
// selection policy's Allows is not, and a checking helper is cited where
// its caller chooses the permission, not inside the helper or where a
// caller hands on its own parameter.
func TestScan_V32Sites(t *testing.T) {
	res, err := Scan(writeTree(t, v32Fixture()))
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	got := map[string]bool{}
	for _, st := range res.Sites {
		got[st.Expr] = true
	}
	want := []string{
		`ps.AllowsResource(authz.PermExport, "0", "project", "p")`,
		`ps.AllowsRoute(authz.PermExport, "0")`,
		`ps.AllowsAnyResource(authz.PermExport, "0", "project")`,
		`middleware.RequirePermissions(ctx, "0", []string{authz.PermExport})`,
		`h.svc.CheckContainerAccess(ctx, "0", authz.PermExec, "c1")`,
		`middleware.RequireSyncPermission(ctx, middleware.SyncInput{EnvID: "0", Permission: authz.PermSyncRun})`,
		`h.requireAccess(ctx, authz.PermThingsRead)`,
	}
	for _, w := range want {
		if !got[w] {
			t.Errorf("site %s not found", w)
		}
	}
	for expr := range got {
		for _, no := range []string{"policy.Allows", "ps.Allows(perm, env)", "ps.ResourceIDs(perm", "SyncPermitted(ps, in)", `CheckContainerAccess(ctx, "0", perm, "c2")`, "ps.AllowsResource(in.Permission", "RequirePermissions(nil"} {
			if strings.Contains(expr, no) {
				t.Errorf("%s is no site (%s)", expr, no)
			}
		}
	}
	// The route middleware's own check (its permission is the route's) is
	// a site as before: RequireRoutePermission returns a middleware, so it
	// is no helper.
	if !got[`ps.AllowsRoute(perm, "0")`] {
		t.Errorf("a route middleware's own check is still a site: %v", got)
	}
}

// TestScan_V32Refusals: a struct parameter's group with no single call
// site, or a helper result the scan cannot read, is still refused.
func TestScan_V32Refusals(t *testing.T) {
	cases := map[string]struct{ file, want string }{
		"two call sites": {`package extra

import "getarcane.dev/arcane/v3/api/ws"

func Again() { ws.NewWebSocketHandler(ws.HandlerParams{}) }
`, "RegisterEchoRoutes on p.Group, which the scan cannot follow to a group"},
		"a helper's group": {`package extra

import (
	"github.com/labstack/echo/v5"

	"getarcane.dev/arcane/v3/internal/middleware"
)

func base() (*echo.Echo, error) { return pick(), nil }

func Routes() {
	e, _ := base()
	middleware.RegisterEchoRoutes(e.Group("/api"), nil)
}
`, "RegisterEchoRoutes on e.Group(\"/api\"), which the scan cannot follow to a group"},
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
