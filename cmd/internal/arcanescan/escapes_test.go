// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package arcanescan

import (
	"maps"
	"strings"
	"testing"
)

// escapeFile opens the file each escape case is planted in, beside
// funcValueFixture's helpers (Service.CheckThingAccess, the Child struct
// with its checkThingAccess field, fv2.CheckOther).
const escapeFile = "backend/internal/fv/escape.go"

const escapeHead = `package fv

import (
	"context"
	"fmt"
	"net/http"

	"getarcane.dev/arcane/v3/internal/fv2"
	"getarcane.dev/arcane/v3/internal/middleware"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/othermod/fv2types"
)

var _ fv2types.Holder
var _ = fmt.Sprint
var _ http.Server
var _ middleware.X
var _ authz.Y
var _ context.Context
var _ = fv2.Unrelated

type helperFn func(ctx context.Context, envID, perm, ref string) error

`

// authzCheckFile declares a pkg/authz function that takes a
// *PermissionSet (a check the scan calls an authz helper).
const authzCheckFile = `package authz

import "context"

func CanDo(ps *PermissionSet, x string) bool { return true }

func Run(ctx context.Context, check func(ctx context.Context, envID, perm, ref string) error) error {
	return check(ctx, "0", "p", "r")
}

type Holder struct {
	Check func(ctx context.Context, envID, perm, ref string) error
}

type Runner struct{}

func (Runner) RunnerExec(ctx context.Context, check func(ctx context.Context, envID, perm, ref string) error) error {
	return check(ctx, "0", "p", "r")
}
`

// typesModule is a module beside the backend (like Arcane's types/), with a
// function and a struct field of a helper's signature: the scan looks for
// no check there.
var typesModule = map[string]string{
	"othermod/go.mod": "module getarcane.dev/othermod\n",
	"othermod/fv2types/x.go": `package fv2types

import "context"

func Register(f func(ctx context.Context, envID, perm, ref string) error) {}

func Apply(ctx context.Context, check func(ctx context.Context, envID, perm, ref string) error) error {
	return check(ctx, "0", "p", "r")
}

type Holder struct {
	Check func(ctx context.Context, envID, perm, ref string) error
}

type Holder2 struct {
	RunField func(ctx context.Context, check func(ctx context.Context, envID, perm, ref string) error) error
}

type Applier struct{}

func (Applier) ApplyTo(ctx context.Context, check func(ctx context.Context, envID, perm, ref string) error) error {
	return check(ctx, "0", "p", "r")
}
`,
}

// fv2Types are named function types of another package: one of the
// helpers' signature, and one taking it.
const fv2Types = `package fv2

import "context"

type HelperFn func(ctx context.Context, envID, perm, ref string) error

type RegFn func(f HelperFn)
`

func escapeScan(t *testing.T, src string) (map[string]bool, error) {
	t.Helper()
	files := funcValueFixture()
	files[escapeFile] = escapeHead + src + "\n"
	files["backend/pkg/authz/zz_check.go"] = authzCheckFile
	files["backend/internal/fv2/types.go"] = fv2Types
	maps.Copy(files, typesModule)
	return fvSites(t, files)
}

// TestScan_ReviewShapes: three shapes that once passed the scan unseen, each
// beside a twin that must stay quiet. (B) a helper copied local to local and
// called is a site; the same chain over a function of another signature is
// none. (D) a method returning the helper is refused (its call,
// h.checker()(...), resolves to nothing); one returning another function is
// not. (G) a map of function values holding the helper is refused; a map of
// other functions is not.
func TestScan_ReviewShapes(t *testing.T) {
	for name, c := range map[string]struct{ src, site, refused string }{
		"B chain of locals": {src: `func (h *Child) chain(ctx context.Context, s *Service) error {
	c1 := s.CheckThingAccess
	c2 := c1
	return c2(ctx, "0", authz.PermSyncRun, "x")
}`, site: `c2(ctx, "0", authz.PermSyncRun, "x")`},
		"B quiet": {src: `func (h *Child) chain() error {
	c1 := h.other
	c2 := c1
	return c2("x", "y")
}`},
		"D method returning the helper": {src: `func (h *Child) checker() helperFn { return h.checkThingAccess }

func (h *Child) viaChecker(ctx context.Context) error {
	return h.checker()(ctx, "0", authz.PermSyncRun, "x")
}`, refused: "h.checkThingAccess can hold a checking helper, and it is returned"},
		"D quiet": {src: `func (h *Child) logger() func(a, b string) error { return h.other }

func (h *Child) viaLogger() error { return h.logger()("x", "y") }`},
		"G map of function values": {src: `func viaMap(ctx context.Context, s *Service) error {
	m := map[string]helperFn{"x": s.CheckThingAccess}
	return m["x"](ctx, "0", authz.PermSyncRun, "x")
}`, refused: "s.CheckThingAccess can hold a checking helper, and it is an element of a map or slice"},
		"G quiet": {src: `func viaMap(h *Child) error {
	m := map[string]func(a, b string) error{"x": h.other}
	return m["x"]("x", "y")
}`},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := escapeScan(t, c.src)
			switch {
			case c.refused != "":
				if err == nil || !strings.Contains(err.Error(), escapeFile+":") || !strings.Contains(err.Error(), c.refused) {
					t.Fatalf("err = %v\nwant %q", err, c.refused)
				}
			case err != nil:
				t.Fatalf("Scan: %v", err)
			case c.site != "" && !got[c.site]:
				t.Errorf("site %s not found in %v", c.site, got)
			case c.site == "" && hasEscapeSite(got):
				t.Errorf("no new site expected: %v", got)
			}
		})
	}
}

// hasEscapeSite reports a site of the planted file's own (the fixture's
// sites are all in service.go).
func hasEscapeSite(got map[string]bool) bool {
	for s := range got {
		if strings.Contains(s, `"x"`) || strings.Contains(s, `"y"`) {
			return true
		}
	}
	return false
}

// TestScan_HelperValueEscapesRefusedMore: every other place a value that
// can hold a checking helper may go and the scan does not follow is
// refused, naming the use; and a check used as a value is refused.
func TestScan_HelperValueEscapesRefusedMore(t *testing.T) {
	for name, c := range map[string]struct{ src, want string }{
		"package variable assigned": {`var hook helperFn

func set(s *Service) { hook = s.CheckThingAccess }`, "s.CheckThingAccess can hold a checking helper, and it is assigned to the package-level variable hook"},
		"package variable behind a shadow": {`var hook helperFn

func set(s *Service) {
	{
		hook := s.CheckThingAccess
		_ = hook
	}
	hook = s.CheckThingAccess
}`, "it is assigned to the package-level variable hook"},
		"local copied to a package variable": {`var hook helperFn

func set(s *Service) {
	c := s.CheckThingAccess
	hook = c
}`, "c can hold a checking helper, and it is assigned to the package-level variable hook"},
		"package variable of an import": {`func set(s *Service) { fv2.Hook = s.CheckThingAccess }`, "it is assigned to the package-level variable fv2.Hook"},
		"package variable's value":      {`var hook = fv2.CheckOther`, "fv2.CheckOther can hold a checking helper, and it is the value of a package-level variable"},
		"method expression": {`func m(ctx context.Context, s *Service) error {
	f := (*Service).CheckThingAccess
	return f(s, ctx, "0", authz.PermSyncRun, "x")
}`, "(*Service).CheckThingAccess can hold a checking helper, and it is a method expression"},
		"parameter of type any": {`func sink(f any) {}

func m(s *Service) { sink(s.CheckThingAccess) }`, "it is passed to sink through a parameter not of a checking helper's signature"},
		"type parameter": {`func gen[F any](f F) {}

func m(s *Service) { gen(s.CheckThingAccess) }`, "it is passed to gen through a parameter not of a checking helper's signature"},
		"function outside the checkout": {`func m(s *Service) { fmt.Println(s.CheckThingAccess) }`, "it is passed to fmt.Println through a parameter"},
		"local function value as callee": {`func m(s *Service) {
	r := fmt.Println
	r(s.CheckThingAccess)
}`, "it is passed to r through a parameter"},
		"named slice type": {`type hooks []helperFn

func m(s *Service) any { return hooks{s.CheckThingAccess} }`, "it is an element of a map or slice"},
		"unkeyed struct element": {`type pair struct{ f helperFn }

func m(s *Service) any { return pair{s.CheckThingAccess} }`, "it is an unkeyed element of a struct literal"},
		"struct field of type any": {`type box struct{ f any }

func m(s *Service) any { return box{f: s.CheckThingAccess} }`, "it is the field f of a struct literal, not of a checking helper's signature"},
		"struct outside the checkout": {`func m(s *Service) any { return http.Server{Handler: s.CheckThingAccess} }`, "it is an element of a composite literal whose type the scan does not resolve to a struct of the backend"},
		"field assigned of type any": {`type box struct{ g any }

func m(b *box, s *Service) { b.g = s.CheckThingAccess }`, "it is assigned to the field g, not of a checking helper's signature"},
		"method of a named function type": {`func (a helperFn) Do() {}

func m(s *Service) { helperFn(s.CheckThingAccess).Do() }`, "a method of its type is called on it"},
		"channel": {`func m(s *Service) {
	ch := make(chan helperFn, 1)
	ch <- s.CheckThingAccess
}`, "it is sent on a channel"},
		"range": {`func m(s *Service) {
	for range s.CheckThingAccess {
	}
}`, "it is used in a *ast.RangeStmt"},
		"call of a call": {`func mk() func(helperFn) { return nil }

func m(s *Service) { mk()(s.CheckThingAccess) }`, "it is passed to mk() through a parameter"},
		"function without that parameter": {`func none() {}

func m(s *Service) { none(s.CheckThingAccess) }`, "it is passed to none through a parameter"},
		"field name shared with a non-function field": {`type a1 struct{ run func(helperFn) }

type a2 struct{ run int }

func m(x *a1, s *Service) { x.run(s.CheckThingAccess) }`, "it is passed to x.run through a parameter"},
		"elided literal in a type outside the checkout": {`func m(s *Service) any { return http.Header{"a": {s.CheckThingAccess}} }`, "it is an element of a composite literal whose type the scan does not resolve"},
		"types that never resolve": {`type ca cb

type cb ca

func m(s *Service) any { return ca{f: s.CheckThingAccess} }`, "it is an element of a composite literal whose type the scan does not resolve"},
		"package variable assigned by a range": {`var hook helperFn

func m(s *Service) {
	for _, hook = range []helperFn{} {
	}
	hook = s.CheckThingAccess
}`, "it is assigned to the package-level variable hook"},
		"package variable assigned in a package-level literal": {`var hook helperFn

var set = func(s *Service) { hook = s.CheckThingAccess }`, "it is assigned to the package-level variable hook"},
		"function named like a named function type": {`func HelperFn(f any) {}

func m(s *Service) { HelperFn(s.CheckThingAccess) }`, "it is passed to HelperFn through a parameter"},
		"local function named like a named function type": {`func m(s *Service) {
	helperFn := func(f any) {}
	helperFn(s.CheckThingAccess)
}`, "it is passed to helperFn through a parameter"},
		"conversion to a type that is no function type": {`func m(s *Service) any { return any(s.CheckThingAccess) }`, "it is passed to any through a parameter"},
		"field named like a named function type": {`type registries3 struct{ HelperFn func(f any) }

var reg3 *registries3

func m(s *Service) { reg3.HelperFn(s.CheckThingAccess) }`, "it is passed to reg3.HelperFn through a parameter"},
		"local named like an import, field named like its type": {`type registries3 struct{ HelperFn func(f any) }

func m(s *Service) {
	fv2 := &registries3{}
	fv2.HelperFn(s.CheckThingAccess)
}`, "it is passed to fv2.HelperFn through a parameter"},
		"package variable assigned in a range body": {`var hook helperFn

func m(s *Service) {
	for _, hook = range []helperFn{} {
		hook = s.CheckThingAccess
	}
}`, "it is assigned to the package-level variable hook"},
		"check method as an argument": {`func run(f func(string, string) bool) {}

func m(ctx context.Context) {
	ps, _ := middleware.PermissionsFromContext(ctx)
	run(ps.Allows)
}`, "the permission check ps.Allows is used as a value"},
		"variadic parameter": {`func many(fs ...helperFn) {}

func m(s *Service) { many(s.CheckThingAccess) }`, "it is passed to many through a variadic parameter"},
		"variadic parameter after the first": {`func many(ctx context.Context, fs ...helperFn) {}

func m(ctx context.Context, s *Service) { many(ctx, s.CheckThingAccess, s.CheckThingAccess) }`, "it is passed to many through a variadic parameter"},
		"parameter of pkg/authz": {`func m(ctx context.Context, s *Service) error {
	return authz.Run(ctx, s.CheckThingAccess)
}`, "it is passed to authz.Run through a parameter not of a checking helper's signature"},
		"parameter of a package outside the backend": {`func m(s *Service) { fv2types.Register(s.CheckThingAccess) }`, "it is passed to fv2types.Register through a parameter"},
		"field of a struct outside the backend":      {`func m(s *Service) any { return fv2types.Holder{Check: s.CheckThingAccess} }`, "it is a field of a struct declared where the scan looks for no check"},
		"field of a struct of pkg/authz":             {`func m(s *Service) any { return authz.Holder{Check: s.CheckThingAccess} }`, "it is a field of a struct declared where the scan looks for no check"},
		"method of pkg/authz": {`func m(ctx context.Context, s *Service) error {
	var r authz.Runner
	return r.RunnerExec(ctx, s.CheckThingAccess)
}`, "it is passed to r.RunnerExec through a parameter not of a checking helper's signature"},
		"method of a module beside the backend": {`func m(ctx context.Context, s *Service) error {
	return fv2types.Applier{}.ApplyTo(ctx, s.CheckThingAccess)
}`, "it is passed to fv2types.Applier{}.ApplyTo through a parameter"},
		"field of another module holding its function": {`func m(ctx context.Context, s *Service) error {
	z := fv2types.Holder2{RunField: fv2types.Apply}
	return z.RunField(ctx, s.CheckThingAccess)
}`, "fv2types.Apply takes a checking helper's signature and is declared where the scan looks for no check"},
		"backend field holding a pkg/authz function": {`type zzH struct {
	run func(ctx context.Context, f helperFn) error
}

func m(ctx context.Context, s *Service) error {
	z := zzH{run: authz.Run}
	return z.run(ctx, s.CheckThingAccess)
}`, "authz.Run takes a checking helper's signature and is declared where the scan looks for no check"},
		"parameter given a pkg/authz function": {`func use(ctx context.Context, run func(ctx context.Context, f helperFn) error, s *Service) error {
	return run(ctx, s.CheckThingAccess)
}

func m(ctx context.Context, s *Service) error { return use(ctx, authz.Run, s) }`, "authz.Run takes a checking helper's signature and is declared where the scan looks for no check"},
		"method value of pkg/authz": {`func m(ctx context.Context) any {
	var r authz.Runner
	return r.RunnerExec
}`, "r.RunnerExec takes a checking helper's signature and is declared where the scan looks for no check"},
		"switch": {`func m(s *Service) {
	switch s.CheckThingAccess {
	}
}`, "it is used in a *ast.SwitchStmt"},
		"check method as a value": {`func m(ctx context.Context) bool {
	ps, _ := middleware.PermissionsFromContext(ctx)
	allow := ps.Allows
	return allow(authz.PermSyncRun, "0")
}`, "the permission check ps.Allows is used as a value"},
		"require helper as a value": {`func m() any { return requireFvPermissionInternal }`, "the permission check requireFvPermissionInternal is used as a value"},
		"authz helper as a value":   {`func m() any { return authz.CanDo }`, "the permission check authz.CanDo is used as a value"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := escapeScan(t, c.src)
			if err == nil || !strings.Contains(err.Error(), escapeFile+":") || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v\nwant %q", err, c.want)
			}
		})
	}
}

// TestScan_HelperValueFollowedQuietly: the uses the scan follows are no
// refusal, and a call through each that chooses its permission is a site.
func TestScan_HelperValueFollowedQuietly(t *testing.T) {
	for name, c := range map[string]struct{ src, site string }{
		"conversion to a named function type": {`func m(ctx context.Context, s *Service) error {
	g := helperFn(s.CheckThingAccess)
	return g(ctx, "0", authz.PermSyncRun, "conv")
}`, `g(ctx, "0", authz.PermSyncRun, "conv")`},
		"conversion to a function type literal": {`func m(ctx context.Context, s *Service) error {
	g := (func(ctx context.Context, envID, perm, ref string) error)(s.CheckThingAccess)
	return g(ctx, "0", authz.PermSyncRun, "lit")
}`, `g(ctx, "0", authz.PermSyncRun, "lit")`},
		"conversion called at once": {`func m(ctx context.Context, s *Service) error {
	return helperFn(s.CheckThingAccess)(ctx, "0", authz.PermSyncRun, "now")
}`, `helperFn(s.CheckThingAccess)(ctx, "0", authz.PermSyncRun, "now")`},
		"local shadowed in a block": {`func m(ctx context.Context, s *Service) error {
	c := s.CheckThingAccess
	{
		c := 1
		_ = c
	}
	return c(ctx, "0", authz.PermSyncRun, "shadow")
}`, `c(ctx, "0", authz.PermSyncRun, "shadow")`},
		"parenthesized local": {`func m(ctx context.Context, s *Service) error {
	c := s.CheckThingAccess
	return (c)(ctx, "0", authz.PermSyncRun, "paren")
}`, `c(ctx, "0", authz.PermSyncRun, "paren")`},
		"parenthesized check": {`func m(ctx context.Context) bool {
	ps, _ := middleware.PermissionsFromContext(ctx)
	return (ps.Allows)(authz.PermSyncRun, "paren")
}`, `ps.Allows(authz.PermSyncRun, "paren")`},
		"local declared then assigned": {`func m(ctx context.Context, s *Service) error {
	var c helperFn
	if c == nil {
		c = s.CheckThingAccess
	}
	_ = s.CheckThingAccess
	return c(ctx, "0", authz.PermSyncRun, "decl")
}`, `c(ctx, "0", authz.PermSyncRun, "decl")`},
		"local of an if and a literal parameter": {`func m(ctx context.Context, s *Service) {
	if c := s.CheckThingAccess; c != nil {
		c = s.CheckThingAccess
	}
	func(c helperFn) {
		c = s.CheckThingAccess
		_ = c(ctx, "0", authz.PermSyncRun, "param")
	}(s.CheckThingAccess)
	for i := range 2 {
		var d helperFn
		d = s.CheckThingAccess
		_, _ = i, d
	}
}`, `c(ctx, "0", authz.PermSyncRun, "param")`},
		"field assigned": {`func m(h *Child, s *Service) { h.checkThingAccess = s.CheckThingAccess }`, ""},
		"elided struct literals": {`func m(s *Service) any {
	_ = map[string]Child{"a": {checkThingAccess: s.CheckThingAccess}}
	_ = map[Child]int{{checkThingAccess: s.CheckThingAccess}: 1}
	return []*Child{{checkThingAccess: s.CheckThingAccess}}
}`, ""},
		"argument of a function-typed parameter": {`type registry struct {
	register func(f helperFn)
}

func (h *Child) Install(f helperFn) {}

func m(r *registry, h *Child, s *Service, reg func(helperFn)) {
	r.register(s.CheckThingAccess)
	h.Install(s.CheckThingAccess)
	reg(s.CheckThingAccess)
}`, ""},
		"check method names that are fields or types": {`type dto struct{ IsGlobalAdmin bool }

func m(d dto) bool {
	var fp authz.ForwardedPermissions
	_ = fp
	return d.IsGlobalAdmin
}`, ""},
		"range variable shadowing a package variable": {`var hook helperFn

func m(s *Service) {
	for _, hook := range []helperFn{} {
		hook = s.CheckThingAccess
		_ = hook
	}
}`, ""},
		"field of another function's signature returned": {`func logIt(s string) {}

type logBox struct{ logf func(s string) }

func (b *logBox) get() func(s string) {
	_ = logIt
	return b.logf
}`, ""},
		"field of a helper's signature that is only called returned": {`func checkOnlyCalled(ctx context.Context, perm string, n, m, k int) error {
	ps, _ := middleware.PermissionsFromContext(ctx)
	_ = ps.Allows(perm, "0")
	return nil
}

type box3 struct {
	f func(ctx context.Context, perm string, n, m, k int) error
}

func (b *box3) get(ctx context.Context) any {
	_ = checkOnlyCalled(ctx, authz.PermSyncRun, 1, 2, 3)
	return b.f
}`, ""},
		"field named by a parameter of its name": {`func newChild(checkThingAccess helperFn) *Child {
	return &Child{checkThingAccess: checkThingAccess}
}`, ""},
		"field of a struct with others": {`type two struct {
	a int
	f helperFn
}

func m(s *Service) any { return two{a: 1, f: s.CheckThingAccess} }`, ""},
		"parameters of named function types": {`type regFn func(f helperFn)

type registries struct {
	reg  regFn
	reg2 fv2.RegFn
}

func m(r *registries, s *Service) {
	r.reg(s.CheckThingAccess)
	r.reg2(s.CheckThingAccess)
}`, ""},
		"conversion to a named type of an import": {`func m(ctx context.Context, s *Service) error {
	g := fv2.HelperFn(s.CheckThingAccess)
	return g(ctx, "0", authz.PermSyncRun, "fv2conv")
}`, `g(ctx, "0", authz.PermSyncRun, "fv2conv")`},
		"locals named like imports": {`func m(s *Service) {
	fmt := &registries2{}
	fmt.register(s.CheckThingAccess)
	fv2 := &Child{}
	fv2.checkThingAccess = s.CheckThingAccess
}

type registries2 struct{ register func(helperFn) }`, ""},
		"method value of a call's result": {`func svc() *Service { return nil }

func m(ctx context.Context) error {
	c := svc().CheckThingAccess
	return c(ctx, "0", authz.PermSyncRun, "result")
}`, `c(ctx, "0", authz.PermSyncRun, "result")`},
		"locals assigned each other": {`func m(ctx context.Context, s *Service) error {
	c := s.CheckThingAccess
	d := c
	c = d
	return c(ctx, "0", authz.PermSyncRun, "cycle")
}`, `c(ctx, "0", authz.PermSyncRun, "cycle")`},
		"local assigned a call's result": {`func (h *Child) logger() func(a, b string) error { return h.other }

func m(h *Child) error {
	x := h.other
	y := x
	x = y
	_ = x
	c := h.logger()
	return c("x", "y")
}`, ""},
		"package helper named by a local": {`func checkHere(ctx context.Context, envID, perm, ref string) error {
	ps, _ := middleware.PermissionsFromContext(ctx)
	_ = ps.Allows(perm, envID)
	return nil
}

func m(ctx context.Context) error {
	c := checkHere
	return c(ctx, "0", authz.PermSyncRun, "bare")
}`, `c(ctx, "0", authz.PermSyncRun, "bare")`},
		"sudo and a plain call in a package-level function literal": {`var lit = func(ctx context.Context) bool {
	ps, _ := middleware.PermissionsFromContext(ctx)
	_ = fmt.Sprint("x")
	return ps.Sudo
}`, "ps.Sudo"},
		"field named like a method, through a struct copy": {`type zzS struct{ Install helperFn }

func m(ctx context.Context, s *Service) error {
	v := zzS{Install: s.CheckThingAccess}
	w := v
	p := &w
	return p.Install(ctx, "0", authz.PermSyncRun, "copy")
}`, `p.Install(ctx, "0", authz.PermSyncRun, "copy")`},
		"field named like a method, copied to a local": {`type zzS struct{ Install helperFn }

func (h *Child) Install(f helperFn) {}

func m(ctx context.Context, s *Service) error {
	v := zzS{Install: s.CheckThingAccess}
	c := v.Install
	return c(ctx, "0", authz.PermSyncRun, "local")
}`, `c(ctx, "0", authz.PermSyncRun, "local")`},
		"function of an import named like a field": {`type zzHook struct{ Unrelated helperFn }

func m(ctx context.Context) any {
	_ = fv2.Unrelated(ctx, "0", authz.PermSyncRun, "imp")
	return fv2.Unrelated
}`, ""},
		"helper first used as a value in a package-level literal": {`func checkLit(ctx context.Context, perm string, a, b, c, d int) error {
	ps, _ := middleware.PermissionsFromContext(ctx)
	_ = ps.Allows(perm, "0")
	return nil
}

var lit2 = func(ctx context.Context) error {
	f := checkLit
	return f(ctx, authz.PermSyncRun, 1, 2, 3, 4)
}`, `f(ctx, authz.PermSyncRun, 1, 2, 3, 4)`},
		"chain of twelve named types": {`type zt0 zt1
type zt1 zt2
type zt2 zt3
type zt3 zt4
type zt4 zt5
type zt5 zt6
type zt6 zt7
type zt7 zt8
type zt8 zt9
type zt9 zt10
type zt10 zt11
type zt11 struct{ f helperFn }

func m(s *Service) any { return zt0{f: s.CheckThingAccess} }`, ""},
		"backend field and parameter holding a backend runner": {`type zzH struct {
	run func(ctx context.Context, f helperFn) error
}

func apply(ctx context.Context, f helperFn) error { return f(ctx, "0", authz.PermSyncRun, "apply") }

func use(ctx context.Context, run func(ctx context.Context, f helperFn) error, s *Service) error {
	return run(ctx, s.CheckThingAccess)
}

func m(ctx context.Context, s *Service) error {
	z := zzH{run: apply}
	_ = use(ctx, apply, s)
	return z.run(ctx, s.CheckThingAccess)
}`, `f(ctx, "0", authz.PermSyncRun, "apply")`},
		"function of another module taking no helper": {`func m() any { return fv2types.Holder{} }`, ""},
		"check in a package-level function literal": {`var lit = func(ctx context.Context, s *Service) error {
	return s.CheckThingAccess(ctx, "0", authz.PermSyncRun, "lit")
}`, `s.CheckThingAccess(ctx, "0", authz.PermSyncRun, "lit")`},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := escapeScan(t, c.src)
			if err != nil {
				t.Fatalf("Scan: %v", err)
			}
			if c.site != "" && !got[c.site] {
				t.Errorf("site %s not found in %v", c.site, got)
			}
		})
	}
}

// TestScan_ValueScanLimits pins what doc.go names as limits, so a change
// of behavior changes the documentation with it: a helper method whose
// name another method shares is no helper (a direct check inside it is a
// site, a helper it hands its permission to is cited nowhere, its caller
// is none), and a function literal that hands its own parameter to a
// check is a site where it is written (its caller is none).
func TestScan_ValueScanLimits(t *testing.T) {
	got, err := escapeScan(t, `type other struct{}

func (other) CheckThingAccess(ctx context.Context, envID, perm, ref string) error { return nil }

func m(ctx context.Context, s *Service) error {
	return s.CheckThingAccess(ctx, "0", authz.PermSyncRun, "shared")
}

type zzA struct{ s *Service }

type zzB struct{}

func (a zzA) Guard(ctx context.Context, perm string) error {
	return a.s.CheckThingAccess(ctx, "0", perm, "guard")
}

func (zzB) Guard(ctx context.Context, perm string) error { return nil }

func viaGuard(ctx context.Context, s *Service) error { return zzA{s: s}.Guard(ctx, authz.PermSyncRun) }

func lit(ctx context.Context, s *Service) error {
	f := func(p string) error {
		ps, _ := middleware.PermissionsFromContext(ctx)
		_ = ps.Allows(p, "0")
		return nil
	}
	return f(authz.PermSyncRun)
}`)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	for _, s := range []string{`ps.Allows(perm, envID)`, `ps.Allows(p, "0")`} {
		if !got[s] {
			t.Errorf("site %s not found in %v", s, got)
		}
	}
	for _, no := range []string{
		`s.CheckThingAccess(ctx, "0", authz.PermSyncRun, "shared")`, `f(authz.PermSyncRun)`,
		// A method of a shared name handing its permission to a helper:
		// cited nowhere (Arcane v3.2.0's volume backup requireBackupAccess
		// at handler.go:124, beside its own cited Allows).
		`a.s.CheckThingAccess(ctx, "0", perm, "guard")`, `zzA{s: s}.Guard(ctx, authz.PermSyncRun)`,
	} {
		if got[no] {
			t.Errorf("%s: a limit doc.go names is gone, update it", no)
		}
	}
}

// A dot import of a backend package is refused: the scan resolves a bare
// name to the file's own package, so RequirePermissions(...) there would
// be no site. One of a module outside the backend is not.
func TestScan_DotImportRefused(t *testing.T) {
	files := funcValueFixture()
	files["backend/internal/fv/dot.go"] = "package fv\n\nimport (\n\t. \"getarcane.dev/arcane/v3/internal/middleware\"\n\t. \"getarcane.dev/othermod/fv2types\"\n)\n\nvar _ = PermissionsFromContext\n"
	maps.Copy(files, typesModule)
	_, err := fvSites(t, files)
	if err == nil || !strings.Contains(err.Error(), "backend/internal/fv/dot.go:4: getarcane.dev/arcane/v3/internal/middleware is dot-imported") || strings.Contains(err.Error(), "othermod/fv2types is dot-imported") {
		t.Fatalf("err = %v", err)
	}
}
