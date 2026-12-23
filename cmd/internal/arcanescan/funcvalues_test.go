// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package arcanescan

import (
	"go/ast"
	"go/parser"
	"maps"
	"strings"
	"testing"
)

// funcValueFiles are Arcane v3.2.0's checking helpers handed to child
// handlers as values (image/module.go hands ImageService.CheckImageAccess
// to the attestations handler, which calls it through a struct field), with
// the shapes beside them the scan must tell apart.
var funcValueFiles = map[string]string{
	"backend/internal/fv/service.go": `package fv

import (
	"context"

	"getarcane.dev/arcane/v3/internal/fv2"
	"getarcane.dev/arcane/v3/internal/middleware"
	"getarcane.dev/arcane/v3/pkg/authz"
)

type Service struct{}

func (s *Service) CheckThingAccess(ctx context.Context, envID, perm, ref string) error {
	ps, _ := middleware.PermissionsFromContext(ctx)
	if ps.Allows(perm, envID) {
		return nil
	}
	return nil
}

type Child struct {
	checkThingAccess func(ctx context.Context, envID, perm, ref string) error
	other            func(a, b string) error
	log              func(ctx context.Context, envID, msg, ref string) error
}

func NewChild(s *Service) *Child { return &Child{checkThingAccess: s.CheckThingAccess} }

// A package function of the same signature handed on too: a call through
// the field is read as either helper.
func NewOtherChild() *Child { return &Child{checkThingAccess: fv2.CheckOther} }

func (h *Child) Get(ctx context.Context) error {
	return h.checkThingAccess(ctx, "0", authz.PermExport, "r")
}

func (h *Child) Mutated(ctx context.Context) error {
	return h.checkThingAccess(ctx, "0", authz.PermSyncRun, "r")
}

func (h *Child) handOn(ctx context.Context, perm string) error {
	return h.checkThingAccess(ctx, "0", perm, "r")
}

func (h *Child) Uses(ctx context.Context) error { return h.handOn(ctx, authz.PermSyncRun) }

func (h *Child) Unrelated() error { return h.other("x", "y") }

func (h *Child) Logs(ctx context.Context) error { return h.log(ctx, "0", "msg", "r") }

func viaParam(ctx context.Context, check func(ctx context.Context, envID, perm, ref string) error) error {
	return check(ctx, "0", authz.PermExport, "p")
}

func viaLiteral(s *Service) {
	run := func(ctx context.Context, check func(context.Context, string, string, string) error) error {
		return check(ctx, "0", authz.PermExport, "q")
	}
	_ = run(nil, s.CheckThingAccess)
}
`,
}

const fv2Source = `package fv2

import (
	"context"

	"getarcane.dev/arcane/v3/internal/middleware"
)

func CheckOther(ctx context.Context, envID, perm, ref string) error {
	ps, _ := middleware.PermissionsFromContext(ctx)
	_ = ps.Allows(perm, envID)
	return nil
}
`

func funcValueFixture() map[string]string {
	files := v32Fixture()
	maps.Copy(files, funcValueFiles)
	files["backend/internal/fv2/other.go"] = fv2Source
	return files
}

func fvSites(t *testing.T, files map[string]string) (map[string]bool, error) {
	t.Helper()
	res, err := Scan(writeTree(t, files))
	got := map[string]bool{}
	if res != nil {
		for _, st := range res.Sites {
			if strings.HasPrefix(st.Source, "backend/internal/fv/") {
				got[st.Expr] = true
			}
		}
	}
	return got, err
}

// TestScan_HelperThroughFunctionValue: a checking helper handed on as a
// value is followed through the function-typed fields and parameters of
// its signature: a call that chooses the permission is a site (so a call
// with another permission, the reviewer's mutation, is one too, cited at
// its own line), a call that hands on its own parameter makes its function
// a helper whose callers are the sites, and a function value of another
// signature is no check.
func TestScan_HelperThroughFunctionValue(t *testing.T) {
	got, err := fvSites(t, funcValueFixture())
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	for _, s := range []string{
		`h.checkThingAccess(ctx, "0", authz.PermExport, "r")`,
		`h.checkThingAccess(ctx, "0", authz.PermSyncRun, "r")`,
		`h.handOn(ctx, authz.PermSyncRun)`,
		`check(ctx, "0", authz.PermExport, "p")`,
		`check(ctx, "0", authz.PermExport, "q")`,
		// A field of the helper's signature is read as the helper, even
		// when it holds something else: a site to review, never a check
		// missed.
		`h.log(ctx, "0", "msg", "r")`,
	} {
		if !got[s] {
			t.Errorf("site %s not found in %v", s, got)
		}
	}
	for _, no := range []string{
		`h.checkThingAccess(ctx, "0", perm, "r")`, `h.other("x", "y")`, `ps.Allows(perm, envID)`,
	} {
		if got[no] {
			t.Errorf("%s is no site", no)
		}
	}
}

// Without the helper handed on as a value, the same field calls check
// nothing the scan knows of: no site.
func TestScan_FunctionValueWithoutHelper(t *testing.T) {
	files := funcValueFixture()
	src := files["backend/internal/fv/service.go"]
	src = strings.Replace(src, "&Child{checkThingAccess: s.CheckThingAccess}", "&Child{}", 1)
	src = strings.Replace(src, "_ = run(nil, s.CheckThingAccess)", "_ = run", 1)
	src = strings.Replace(src, "&Child{checkThingAccess: fv2.CheckOther}", "&Child{}", 1)
	files["backend/internal/fv/service.go"] = src
	got, err := fvSites(t, files)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if len(got) != 0 {
		t.Errorf("sites without a helper value: %v", got)
	}
}

// A checking helper used as a value that no function-typed field or
// parameter of its signature can call is followed where it is kept (a
// local called is a site) and refused where it escapes (returned): its
// checks would be made where the scan cannot follow them.
func TestScan_HelperValueNoCallerRefused(t *testing.T) {
	files := funcValueFixture()
	files["backend/internal/fv/lone.go"] = `package fv

import (
	"context"

	"getarcane.dev/arcane/v3/internal/middleware"
)

type Lone struct{}

func (Lone) CheckLone(ctx context.Context, perm string, n int) error {
	ps, _ := middleware.PermissionsFromContext(ctx)
	_ = ps.Allows(perm, "0")
	return nil
}

func local(ctx context.Context, l Lone) error {
	c := l.CheckLone
	return c(ctx, authz.PermSyncRun, 1)
}
`
	files["backend/internal/fv/lone.go"] = strings.Replace(files["backend/internal/fv/lone.go"], "\"getarcane.dev/arcane/v3/internal/middleware\"", "\"getarcane.dev/arcane/v3/internal/middleware\"\n\t\"getarcane.dev/arcane/v3/pkg/authz\"", 1)
	got, err := fvSites(t, files)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if want := `c(ctx, authz.PermSyncRun, 1)`; !got[want] {
		t.Errorf("site %s not found in %v", want, got)
	}
	files["backend/internal/fv/lone.go"] += "\nfunc keep(l Lone) any { return l.CheckLone }\n"
	_, err = fvSites(t, files)
	if err == nil || !strings.Contains(err.Error(), "backend/internal/fv/lone.go:23: l.CheckLone can hold a checking helper, and it is returned") {
		t.Fatalf("err = %v", err)
	}
}

func TestSignature(t *testing.T) {
	for src, want := range map[string]string{
		"func(ctx context.Context, envID, perm, ref string) error": "(context.Context, string, string, string) (error)",
		"func(string, int)":                     "(string, int) ()",
		"func() (a, b int)":                     "() (int, int)",
		"func(fn func(string) bool, xs ...int)": "(func(string) bool, ...int) ()",
	} {
		if got := signature(parseFuncType(t, src)); got != want {
			t.Errorf("signature(%s) = %q, want %q", src, got, want)
		}
	}
}

func parseFuncType(t *testing.T, src string) *ast.FuncType {
	t.Helper()
	e, err := parser.ParseExpr(src)
	if err != nil {
		t.Fatal(err)
	}
	ft, ok := e.(*ast.FuncType)
	if !ok {
		t.Fatalf("%s is no function type", src)
	}
	return ft
}

// Shapes that hide a new requirement behind a helper value, which the scan
// once did not follow: (a) a helper's method value kept
// in a local and called, (b) a helper stored in a field of a named
// function type, and (c) a local copy of a helper field, called; also a
// parameter of the named type. Each call that chooses its permission is a
// site.
func TestScan_HelperValueThroughLocalsAndNamedTypes(t *testing.T) {
	files := funcValueFixture()
	files["backend/internal/fv/shapes.go"] = `package fv

import (
	"context"

	"getarcane.dev/arcane/v3/pkg/authz"
)

type accessFn func(ctx context.Context, envID, perm, ref string) error

type Named struct {
	extra accessFn
}

func NewNamed(s *Service) *Named { return &Named{extra: s.CheckThingAccess} }

func (h *Named) ViaNamedField(ctx context.Context) error {
	return h.extra(ctx, "0", authz.PermSyncRun, "b")
}

func ViaLocalMethodValue(ctx context.Context, s *Service) error {
	check := s.CheckThingAccess
	return check(ctx, "0", authz.PermSyncRun, "a")
}

func (h *Child) ViaLocalCopy(ctx context.Context) error {
	f := h.checkThingAccess
	return f(ctx, "0", authz.PermSyncRun, "c")
}

func viaNamedParam(ctx context.Context, fn accessFn) error {
	return fn(ctx, "0", authz.PermSyncRun, "d")
}

func viaParamCopy(ctx context.Context, check func(ctx context.Context, envID, perm, ref string) error) error {
	h := check
	return h(ctx, "0", authz.PermSyncRun, "f")
}

func viaVar(ctx context.Context, s *Service) error {
	var g accessFn = s.CheckThingAccess
	return g(ctx, "0", authz.PermSyncRun, "e")
}
`
	got, err := fvSites(t, files)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	for _, s := range []string{
		`h.extra(ctx, "0", authz.PermSyncRun, "b")`,
		`check(ctx, "0", authz.PermSyncRun, "a")`,
		`f(ctx, "0", authz.PermSyncRun, "c")`,
		`fn(ctx, "0", authz.PermSyncRun, "d")`,
		`g(ctx, "0", authz.PermSyncRun, "e")`,
		`h(ctx, "0", authz.PermSyncRun, "f")`,
	} {
		if !got[s] {
			t.Errorf("site %s not found in %v", s, got)
		}
	}
}

// A helper value copied from one local to another is followed through the
// chain.
func TestScan_HelperValueThroughAChainOfLocals(t *testing.T) {
	files := funcValueFixture()
	files["backend/internal/fv/chain.go"] = `package fv

import (
	"context"

	"getarcane.dev/arcane/v3/pkg/authz"
)

func viaChain(ctx context.Context, s *Service) error {
	c1 := s.CheckThingAccess
	c2 := c1
	c3 := (c2)
	return c3(ctx, "0", authz.PermSyncRun, "chain")
}
`
	got, err := fvSites(t, files)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if want := `c3(ctx, "0", authz.PermSyncRun, "chain")`; !got[want] {
		t.Errorf("site %s not found in %v", want, got)
	}
}

// A same-package checking helper named as a value is followed like a
// method value.
func TestScan_PackageHelperNamedAsValue(t *testing.T) {
	files := funcValueFixture()
	files["backend/internal/fv/byname.go"] = `package fv

import (
	"context"

	"getarcane.dev/arcane/v3/internal/middleware"
	"getarcane.dev/arcane/v3/pkg/authz"
)

func checkLocal(ctx context.Context, perm string, n, m int) error {
	ps, _ := middleware.PermissionsFromContext(ctx)
	_ = ps.Allows(perm, "0")
	return nil
}

type ByName struct {
	check func(ctx context.Context, perm string, n, m int) error
}

func NewByName() *ByName { return &ByName{check: checkLocal} }

func (b *ByName) Run(ctx context.Context) error { return b.check(ctx, authz.PermSyncRun, 1, 2) }
`
	got, err := fvSites(t, files)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if want := `b.check(ctx, authz.PermSyncRun, 1, 2)`; !got[want] {
		t.Errorf("site %s not found in %v", want, got)
	}
}

// A value that can hold a checking helper and goes where the scan does not
// follow it is refused, naming the use: returned from a method (shape D),
// an element of a map literal (shape G), stored through an index, appended
// to a slice, a pointer taken, a parameter stored in a map, and a package
// variable's map.
func TestScan_HelperValueEscapesRefused(t *testing.T) {
	for name, c := range map[string]struct{ src, want string }{
		"returned": {`func (h *Child) checker() func(ctx context.Context, envID, perm, ref string) error {
	return h.checkThingAccess
}`, "h.checkThingAccess can hold a checking helper, and it is returned"},
		"map literal": {`func m(s *Service) any {
	return map[string]func(ctx context.Context, envID, perm, ref string) error{"x": s.CheckThingAccess}
}`, "s.CheckThingAccess can hold a checking helper, and it is an element of a map or slice"},
		"index store": {`func m(s *Service, m map[string]func(ctx context.Context, envID, perm, ref string) error) {
	c := s.CheckThingAccess
	m["x"] = c
}`, "c can hold a checking helper, and it is stored through an index or a pointer"},
		"append": {`func m(h *Child) any {
	var fs []func(ctx context.Context, envID, perm, ref string) error
	return append(fs, h.checkThingAccess)
}`, "h.checkThingAccess can hold a checking helper, and it is appended to a slice"},
		"pointer": {`func m(h *Child) any { return &h.checkThingAccess }`, "h.checkThingAccess can hold a checking helper, and its address is taken"},
		"slice literal": {`func m(s *Service) any {
	return []func(ctx context.Context, envID, perm, ref string) error{s.CheckThingAccess}
}`, "s.CheckThingAccess can hold a checking helper, and it is an element of a map or slice"},
		"parameter stored": {`func m(fn func(ctx context.Context, envID, perm, ref string) error, reg map[string]any) {
	reg["x"] = fn
}`, "fn can hold a checking helper, and it is stored through an index or a pointer"},
		"package variable": {`var registry = map[string]any{"x": NewChild}

var hooks = map[string]func(ctx context.Context, envID, perm, ref string) error{"x": fv2.CheckOther}`, "fv2.CheckOther can hold a checking helper, and it is an element of a map or slice"},
	} {
		t.Run(name, func(t *testing.T) {
			files := funcValueFixture()
			files["backend/internal/fv/escape.go"] = escapePrelude + c.src + "\n"
			_, err := fvSites(t, files)
			if err == nil || !strings.Contains(err.Error(), "backend/internal/fv/escape.go:") || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v\nwant %q", err, c.want)
			}
		})
	}
}

// escapePrelude opens the file each escape case is planted in.
const escapePrelude = "package fv\n\nimport (\n\t\"context\"\n\n\t\"getarcane.dev/arcane/v3/internal/fv2\"\n)\n\nvar _ fv2.T\n\nvar _ context.Context\n\n"
