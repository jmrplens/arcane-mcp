// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package arcanescan

import (
	"go/ast"
	"go/token"
	"go/types"
	"maps"
	"slices"
	"strings"
)

// Checking helpers passed as values (Arcane v3.2.0): ImageService's
// CheckImageAccess and VolumeService's CheckVolumeAccess are handed to
// child handlers as method values (image/module.go, volume/module.go,
// volume/children/backup/handler.go), which call them through a struct
// field: h.checkImageAccess(ctx, env, authz.PermImagesRead, ref) at
// image/children/attestations/handler.go. Such a call resolves to no
// declaration, so on its own it would be no site, and the check inside the
// helper is no site either (it hands on its caller's permission): the
// requirement would be cited nowhere.
//
// So a call through a function-typed struct field or parameter is read as
// a call of every helper used as a value whose signature its type has,
// with that helper's permission parameters: a site at the caller when the
// caller chooses the permission, a helper of its own when it hands on a
// parameter. Where else a helper value may go, and what is refused, is
// escapes.go's.
//
// A field or parameter of a named function type (type accessFn func(...)
// error) counts with that type's signature, and so does a local assigned a
// helper's method value, a function-typed field or such a parameter
// (check := h.service.CheckImageAccess; check(...)): a scan that skips any
// of these shapes misses a new requirement behind it.

// valueUse is a function of the backend named without being called: its
// funcKey, its signature and where it is first named.
type valueUse struct {
	key    string
	sig    string
	source string
}

// helperValues are the funcKeys of the backend's functions named as values
// (not called), by a selector (s.CheckImageAccess, pkg.Check) or by name
// within their package, each with where it is first named, computed once.
func (ix *index) helperValues() []valueUse {
	if ix.values != nil {
		return ix.values
	}
	ix.values = []valueUse{}
	seen := map[string]bool{}
	for _, pf := range ix.files {
		if !strings.HasPrefix(pf.rel, "backend/") {
			continue
		}
		for _, d := range pf.f.Decls {
			ix.valuesIn(pf, d, seen)
		}
	}
	return ix.values
}

// valuesIn adds the functions a declaration names as values (a function's
// body, or a package-level declaration with the function literals it
// holds) that seen does not hold yet.
func (ix *index) valuesIn(pf *pkgFile, d ast.Decl, seen map[string]bool) {
	var root ast.Node = d
	sc := newScope(pf, "", nil, nil)
	if fn, isFunc := d.(*ast.FuncDecl); isFunc {
		if fn.Body == nil {
			return
		}
		root = fn.Body
		sc = newScope(pf, funcName(fn), fn.Type.Params.List, fn.Body)
	} else {
		ast.Inspect(d, func(n ast.Node) bool {
			sc.record(n)
			return true
		})
	}
	called := map[ast.Expr]bool{}
	add := func(key string, ft *ast.FuncType, at token.Pos) {
		if ft != nil && !seen[key] {
			seen[key] = true
			ix.values = append(ix.values, valueUse{key: key, sig: signature(ft), source: ix.source(pf, at)})
		}
	}
	ast.Inspect(root, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.CallExpr:
			called[x.Fun] = true
		case *ast.KeyValueExpr:
			called[x.Key] = true // a field name, no value
		case *ast.Ident:
			// A function of the package named as a value (not a local or
			// a parameter of that name).
			if !called[x] && !sc.isLocalName(x.Name) {
				key := pf.pkg + "." + x.Name
				add(key, ix.declaredType(key), x.Pos())
			}
		case *ast.SelectorExpr:
			if called[x] {
				return true
			}
			key := ix.helperCallKey(&ast.CallExpr{Fun: x}, sc.with(x.Pos()))
			add(key, ix.declaredType(key), x.Pos())
			return false
		}
		return true
	})
}

// declaredType is the type of the declaration a funcKey names (a method
// key names one method, as helperCallKey makes it), nil when it names none.
func (ix *index) declaredType(key string) *ast.FuncType {
	if name, isMethod := strings.CutPrefix(key, "method:"); isMethod {
		return ix.methodsNamed(name)[0].Type
	}
	if refs := ix.funcs[key]; len(refs) > 0 {
		return refs[0].decl.Type
	}
	return nil
}

// signature spells a function type's parameter and result types, one per
// parameter or result, without names: func(ctx context.Context, envID,
// perm, ref string) error is "(context.Context, string, string, string)
// (error)".
func signature(ft *ast.FuncType) string {
	list := func(fl *ast.FieldList) string {
		if fl == nil {
			return "()"
		}
		var out []string
		for _, f := range fl.List {
			n := max(len(f.Names), 1)
			for range n {
				out = append(out, types.ExprString(f.Type))
			}
		}
		return "(" + strings.Join(out, ", ") + ")"
	}
	return list(ft.Params) + " " + list(ft.Results)
}

// namedFuncTypes are the backend's named function types (type accessFn
// func(ctx context.Context, envID, perm, ref string) error), by type name,
// computed once.
func (ix *index) namedFuncTypes() map[string][]*ast.FuncType {
	if ix.namedFuncs != nil {
		return ix.namedFuncs
	}
	ix.namedFuncs = map[string][]*ast.FuncType{}
	for _, pf := range ix.files {
		if !strings.HasPrefix(pf.rel, "backend/") {
			continue
		}
		ast.Inspect(pf.f, func(n ast.Node) bool {
			if ts, ok := n.(*ast.TypeSpec); ok {
				if ft, isFunc := ts.Type.(*ast.FuncType); isFunc {
					ix.namedFuncs[ts.Name.Name] = append(ix.namedFuncs[ts.Name.Name], ft)
				}
			}
			return true
		})
	}
	return ix.namedFuncs
}

// typeSignatures are the signatures of a declared type that is a function
// type: a function type itself, or a named function type of the backend
// (by its name, qualified or not; every type of that name). None for any
// other type.
func (ix *index) typeSignatures(t ast.Expr) []string {
	var named []*ast.FuncType
	switch x := t.(type) {
	case *ast.FuncType:
		return []string{signature(x)}
	case *ast.Ident:
		named = ix.namedFuncTypes()[x.Name]
	case *ast.SelectorExpr:
		named = ix.namedFuncTypes()[x.Sel.Name]
	}
	out := make([]string, 0, len(named))
	for _, ft := range named {
		out = append(out, signature(ft))
	}
	return out
}

// funcFieldSignatures are the signatures of the function-typed struct
// fields (of a function type or a named one) of the files whose checks are
// sites (readsSites), by field name, computed once.
func (ix *index) funcFieldSignatures() map[string][]string {
	if ix.funcFields != nil {
		return ix.funcFields
	}
	ix.funcFields = map[string][]string{}
	for _, pf := range ix.files {
		if !readsSites(pf) {
			continue
		}
		ast.Inspect(pf.f, func(n ast.Node) bool {
			st, ok := n.(*ast.StructType)
			if !ok {
				return true
			}
			for _, f := range st.Fields.List {
				for _, sig := range ix.typeSignatures(f.Type) {
					for _, nm := range f.Names {
						ix.funcFields[nm.Name] = append(ix.funcFields[nm.Name], sig)
					}
				}
			}
			return true
		})
	}
	return ix.funcFields
}

// valueCallSignatures are the signatures call may have when it goes through
// a function value: a function-typed parameter of the enclosing function
// (or of one of its literals), a local assigned a function value
// (assignedSignatures, every assignment of that name in the function), a
// function-typed struct field of that name (whether or not a method of
// that name exists), or a conversion of one of those. None for a function
// of the package or of an import.
func (ix *index) valueCallSignatures(call *ast.CallExpr, sc *scope) []string {
	switch f := call.Fun.(type) {
	case *ast.Ident:
		if !sc.isLocalName(f.Name) {
			return nil
		}
		return ix.assignedSignatures(f, sc, map[string]bool{})
	case *ast.SelectorExpr:
		if ix.importQualified(f, sc) {
			return nil
		}
		// A field of that name may hold a helper even when a method of
		// that name resolves too (a field check beside a method check):
		// the call is read as both.
		return ix.funcFieldSignatures()[f.Sel.Name]
	case *ast.CallExpr:
		if arg, isConv := ix.conversion(f, sc); isConv {
			return ix.assignedSignatures(arg, sc, map[string]bool{})
		}
	}
	return nil
}

// assignedSignatures are the signatures of a function value (one a local
// is assigned: check := h.service.CheckImageAccess, f := h.checkImageAccess,
// var g accessFn = s.CheckImageAccess): a declaration named as a value, a
// function-typed field, a function-typed parameter, a conversion of one
// of those, or a local of those (c2 := c1), every assignment of it in the
// function (seen stops a cycle). None for anything else.
func (ix *index) assignedSignatures(rhs ast.Expr, sc *scope, seen map[string]bool) []string {
	switch v := rhs.(type) {
	case *ast.ParenExpr:
		return ix.assignedSignatures(v.X, sc, seen)
	case *ast.CallExpr:
		if arg, isConv := ix.conversion(v, sc); isConv {
			return ix.assignedSignatures(arg, sc, seen)
		}
		return nil
	case *ast.Ident:
		if !sc.isLocalName(v.Name) {
			break
		}
		var out []string
		if t, isParam := sc.ptypes[v.Name]; isParam {
			out = ix.typeSignatures(t)
		}
		if seen[v.Name] {
			return out
		}
		seen[v.Name] = true
		for _, a := range sc.locals[v.Name] {
			out = append(out, ix.assignedSignatures(a.rhs, sc.with(a.pos), seen)...)
		}
		return out
	}
	var out []string
	if ft := ix.declaredType(ix.helperCallKey(&ast.CallExpr{Fun: rhs}, sc)); ft != nil {
		out = append(out, signature(ft))
	}
	if sel, isSel := rhs.(*ast.SelectorExpr); isSel && !ix.importQualified(sel, sc) {
		// A field of that name, even beside a method of that name.
		out = append(out, ix.funcFieldSignatures()[sel.Sel.Name]...)
	}
	return out
}

// valueCallParams are the permission parameters of call when it goes
// through a function value that a helper used as a value can be: the union
// over every such helper of its signature. nil when it is none.
func (ix *index) valueCallParams(call *ast.CallExpr, sc *scope) map[int]bool {
	sigs := ix.valueCallSignatures(call, sc)
	if len(sigs) == 0 {
		return nil
	}
	out := map[int]bool{}
	for _, v := range ix.helperValues() {
		if slices.Contains(sigs, v.sig) {
			maps.Copy(out, ix.helpers[v.key])
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// callHelperParams are the permission parameters of a call of a checking
// helper, by declaration or through a function value (valueCallParams).
func (ix *index) callHelperParams(call *ast.CallExpr, sc *scope) (map[int]bool, bool) {
	if params, ok := ix.helpers[ix.helperCallKey(call, sc)]; ok {
		return params, true
	}
	params := ix.valueCallParams(call, sc)
	return params, params != nil
}
