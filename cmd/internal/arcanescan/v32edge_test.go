// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package arcanescan

import (
	"maps"
	"net/http"
	"strings"
	"testing"
)

// v32EdgeFiles widen v32Fixture with the edges of the v3.2.0 reading: the
// argument forms a checking helper's permission takes, receivers whose
// type the scan can or cannot tell, helpers it must not follow, and the
// group a struct parameter or a helper's results stand for in shapes
// beside Arcane's own.
var v32EdgeFiles = map[string]string{
	"backend/internal/edge/helpers.go": `package edge

import (
	"context"

	"github.com/labstack/echo/v5"

	"getarcane.dev/arcane/v3/internal/middleware"
	"getarcane.dev/arcane/v3/pkg/authz"
)

type Grant struct {
	Permission string
	Env        string
}

type One struct{}
type Two struct{}

func bodyless(x int) int

func unnamed(string, int) {}

func viaParen(ps *authz.PermissionSet, perm string) bool { return ps.Allows((perm), "0") }

func viaStar(ps *authz.PermissionSet, perm *string) bool { return ps.Allows(*perm, "0") }

func viaIndex(ps *authz.PermissionSet, perms []string) bool { return ps.Allows(perms[0], "0") }

func viaUnary(ps *authz.PermissionSet, g Grant) bool {
	x := &g
	return ps.Allows(x.Permission, "0")
}

func viaTwo(ps *authz.PermissionSet, a, b string) bool {
	return ps.Allows(a, "0") && ps.AllowsRoute(b, "0") && ps.IsGlobalAdmin()
}

func Choose() Other               { return Other{} }
func (One) Choose() *authz.PermissionSet { return nil }
func namedOne() (x Other)         { return }

func chosen() {
	p11 := Choose()
	_ = p11.Allows(authz.PermExport, "0")
	p12 := namedOne()
	_ = p12.Allows(authz.PermExport, "0")
}

func grants(r authz.Role) bool { return r.Grants(authz.PermExport) }

func viaLiteral(ctx context.Context, perm string) error {
	return middleware.RequirePermissions(ctx, "0", []string{perm})
}

func viaKeyed(ctx context.Context, env string) error {
	return middleware.RequireSyncPermission(ctx, middleware.SyncInput{EnvID: env, Permission: authz.PermSyncRun})
}

func tooFew(ctx context.Context) error {
	return middleware.RequirePermissions(ctx, "0")
}

func deep(ps *authz.PermissionSet, perm string) bool {
	return ps.Allows(perm.a.b.c.d.e.f.g.h.i.j.k.l.m.n, "0")
}

func rangeBefore(ps *authz.PermissionSet, perms []string) bool {
	for _, perm := range perms {
		_ = perm
	}
	perm := authz.PermExport
	return ps.Allows(perm, "0")
}

func rangeAfter(ps *authz.PermissionSet, perms []string) bool {
	ok := ps.Allows(later, "0")
	for _, later := range perms {
		_ = later
	}
	return ok
}

func (One) Check(ps *authz.PermissionSet, perm string) bool { return ps.Allows(perm, "0") }
func (Two) Check(ps *authz.PermissionSet, perm string) bool { return ps.Allows(perm, "0") }

func shared(o One) bool { return o.Check(nil, authz.PermExport) }

func generic[T any](perm string) T {
	var zero T
	return zero
}

func callsGeneric() { _ = generic[int](authz.PermExport) }

func handlerOf(perm string) echo.HandlerFunc {
	return func(c *echo.Context) error {
		ps, _ := middleware.PermissionsFromContext(nil)
		_ = ps.Allows(perm, "0")
		return nil
	}
}

func noResult()                         {}
func named() (a, b Sel)                 { return }
func anon() struct{ x int }             { return struct{ x int }{} }
func set() *authz.PermissionSet         { return nil }
func (One) Same() Sel                   { return Sel{} }
func (Two) Same() Sel                   { return Sel{} }

type holder struct{ ps *authz.PermissionSet }

func viaMap(ctx context.Context, perm string) error {
	return middleware.RequirePermissions(ctx, "0", map[string]string{"k": perm})
}
func (One) Pick() Sel                   { return Sel{} }
func (Two) Pick() Other                 { return Other{} }

type Sel struct{}
type Other struct{}

func receivers(ps *authz.PermissionSet, any interface{ Allows(string, string) bool }, o One) {
	p1 := noResult()
	_ = p1.Allows(authz.PermExport, "0")
	p2 := named()
	_ = p2.Allows(authz.PermExport, "0")
	p3 := anon()
	_ = p3.Allows(authz.PermExport, "0")
	p4 := o.Pick()
	_ = p4.Allows(authz.PermExport, "0")
	p5 := ps
	_ = p5.Allows(authz.PermExport, "0")
	p6 := set()
	_ = p6.Allows(authz.PermExport, "0")
	_ = any.Allows(authz.PermExport, "0")
	p7 := pair()
	_ = p7.Allows(authz.PermExport, "0")
	p8 := authz.NewSet()
	_ = p8.Allows(authz.PermExport, "0")
	p9 := unknownFn()
	_ = p9.Allows(authz.PermExport, "0")
	p10 := o.Same()
	_ = p10.Allows(authz.PermExport, "0")
	h := holder{ps: ps}
	_ = h.ps.Allows(authz.PermExport, "0")
}
`,
	"backend/pkg/authz/role.go": `package authz

type Role struct{ ps *PermissionSet }

func (r Role) Grants(perm string) bool { return r.ps.Allows(perm, "") }
`,
	"backend/internal/edge/parallel.go": `package edge

import (
	"github.com/danielgtaylor/huma/v2"

	"getarcane.dev/arcane/v3/internal/middleware"
)

func idOf() string { return "" }

func RegisterParallel(api huma.API) {
	id, path := "multi-id", "/multi"
	x, method := idOf(), "GET"
	_ = x
	middleware.RegisterWithPermission(api, huma.Operation{OperationID: id, Method: method, Path: path}, "things:read", nil)
}
`,
	"backend/internal/edge/assign.go": `package edge

func pair() (int, error) { return 0, nil }

func assigns(m map[string]int, s *struct{ f int }) {
	a, b := pair(), 2
	c, d := m["k"]
	s.f, e := pair()
	_, _, _, _, _ = a, b, c, d, e
}
`,
}

func v32EdgeFixture() map[string]string {
	files := v32Fixture()
	maps.Copy(files, v32EdgeFiles)
	return files
}

// TestScan_V32HelperEdges: every argument form a helper takes its
// permission through makes it a helper (its own check is no site), a
// caller that chooses the permission is a site, a helper called with fewer
// arguments than its permission's place is none, and a receiver is judged
// by its type only where the scan can tell it.
func TestScan_V32HelperEdges(t *testing.T) {
	res, err := Scan(writeTree(t, v32EdgeFixture()))
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	got := map[string]bool{}
	for _, st := range res.Sites {
		if strings.HasPrefix(st.Source, "backend/internal/edge/") {
			got[st.Expr] = true
		}
	}
	sites := []string{
		`middleware.RequireSyncPermission(ctx, middleware.SyncInput{EnvID: env, Permission: authz.PermSyncRun})`,
		`ps.Allows(perm.a.b.c.d.e.f.g.h.i.j.k.l.m.n, "0")`,
		`ps.Allows(perm, "0")`,
		`ps.Allows(later, "0")`,
		`p1.Allows(authz.PermExport, "0")`,
		`p2.Allows(authz.PermExport, "0")`,
		`p3.Allows(authz.PermExport, "0")`,
		`p4.Allows(authz.PermExport, "0")`,
		`p5.Allows(authz.PermExport, "0")`,
		`p6.Allows(authz.PermExport, "0")`,
		`any.Allows(authz.PermExport, "0")`,
		`p7.Allows(authz.PermExport, "0")`,
		`p8.Allows(authz.PermExport, "0")`,
		`p9.Allows(authz.PermExport, "0")`,
		`h.ps.Allows(authz.PermExport, "0")`,
		`middleware.RequirePermissions(ctx, "0", map[string]string{"k": perm})`,
	}
	for _, s := range sites {
		if !got[s] {
			t.Errorf("site %s not found in %v", s, got)
		}
	}
	for _, no := range []string{
		`ps.Allows((perm), "0")`, `ps.Allows(*perm, "0")`, `ps.Allows(perms[0], "0")`, `ps.Allows(x.Permission, "0")`,
		`ps.Allows(a, "0")`, `ps.AllowsRoute(b, "0")`,
		`middleware.RequirePermissions(ctx, "0", []string{perm})`, `middleware.RequirePermissions(ctx, "0")`,
		`o.Check(nil, authz.PermExport)`, `generic[int](authz.PermExport)`,
	} {
		if got[no] {
			t.Errorf("%s is no site", no)
		}
	}
	if got[`p10.Allows(authz.PermExport, "0")`] {
		t.Error("two methods that both return another type: no PermissionSet")
	}
	for _, no := range []string{`p11.Allows(authz.PermExport, "0")`, `p12.Allows(authz.PermExport, "0")`, `r.Grants(authz.PermExport)`} {
		if got[no] {
			t.Errorf("%s is no site: a function's own result type (not a same-named method's, one named result) is no PermissionSet, and pkg/authz's methods are no helpers", no)
		}
	}
	if !got[`ps.IsGlobalAdmin()`] {
		t.Error("a check without arguments inside a helper is still a site")
	}
	if r, ok := byOperation(res)["multi-id"]; !ok || r.Method != http.MethodGet || r.Path != "/multi" {
		t.Errorf("an operation built from names assigned in parallel: %+v", r)
	}
	// A route middleware's own check stays a site: handlerOf returns an
	// echo.HandlerFunc, so it is no helper.
	if !got[`ps.Allows(perm, "0")`] {
		t.Error("the route middleware's check")
	}
}
