// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package arcanescan

import (
	"go/ast"
	"go/types"
	"slices"
	"strings"
)

// Checking helpers (Arcane v3.2.0): functions that check a permission their
// caller chooses, such as middleware.RequirePermissions(ctx, env, perms),
// RequireResourcePermissions, RequireComposeResourcePermission or
// ContainerService.CheckContainerAccess(ctx, env, perm, id). The check
// inside such a helper is a site of its own, but the requirement belongs to
// whoever passes the permission: so a call of a helper is a site at the
// caller, unless the caller only hands on a permission it was given itself
// (one helper calling another).
//
// A helper is a function of Arcane's backend, outside pkg/authz, whose
// site's permission argument (or a helper call's permission argument) is
// one of its own parameters, a field or element of one, or a range
// variable over one. Functions that return a route middleware
// (RequireEchoPermission) are route-level checks, recorded on the route,
// never helpers. A method is known by its name, as the scan resolves a
// method call: "method:" + name, the union over every method of that name.

// helperParams are the parameters (by index, receiver excluded) through
// which each helper receives the permission it checks, computed once.
func (ix *index) helperParams() map[string]map[int]bool {
	if ix.helpers != nil {
		return ix.helpers
	}
	ix.helpers = map[string]map[int]bool{}
	fns := ix.helperCandidates()
	for changed := true; changed; {
		changed = false
		for _, f := range fns {
			if ix.markHelper(f) {
				changed = true
			}
		}
	}
	return ix.helpers
}

// helperCandidate is a function that may be a checking helper: its key,
// declaration, scope and the parameters that can carry a permission.
type helperCandidate struct {
	key string
	fn  *ast.FuncDecl
	sc  *scope
	idx map[string]int
}

// helperCandidates are the functions of the backend, outside pkg/authz,
// that a call can be resolved to and that return no route middleware.
func (ix *index) helperCandidates() []helperCandidate {
	var fns []helperCandidate
	authzPkg := ix.backendModule + "/pkg/authz"
	for _, pf := range ix.files {
		if !strings.HasPrefix(pf.rel, "backend/") || pf.pkg == authzPkg {
			continue
		}
		for _, d := range pf.f.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok || fn.Body == nil || returnsMiddleware(fn) {
				continue
			}
			if key := ix.funcKey(pf, fn); key != "" {
				fns = append(fns, helperCandidate{key: key, fn: fn, sc: newScope(pf, funcName(fn), fn.Type.Params.List, fn.Body), idx: ix.permissionParams(pf, fn)})
			}
		}
	}
	return fns
}

// markHelper records the parameters through which f's checks (or its
// calls of known helpers) take their permission, and reports whether it
// learned one.
func (ix *index) markHelper(f helperCandidate) bool {
	changed := false
	ast.Inspect(f.fn.Body, func(n ast.Node) bool {
		call, isCall := n.(*ast.CallExpr)
		if !isCall {
			return true
		}
		at := f.sc.with(call.Pos())
		for _, a := range ix.permissionArgs(call, at) {
			j, derived := ix.rootParam(a, at, f.idx, 0)
			if !derived || ix.helpers[f.key][j] {
				continue
			}
			if ix.helpers[f.key] == nil {
				ix.helpers[f.key] = map[int]bool{}
			}
			ix.helpers[f.key][j], changed = true, true
		}
		return true
	})
	return changed
}

// permissionArgs are the arguments of call that carry a permission: the
// first of a site method's, or those a helper receives its permission
// through. Read while helpers are still being found, so a helper found
// later in a pass is seen in the next.
func (ix *index) permissionArgs(call *ast.CallExpr, sc *scope) []ast.Expr {
	if f, isSel := call.Fun.(*ast.SelectorExpr); isSel && siteMethods[f.Sel.Name] && len(call.Args) > 0 && !ix.notPermissionSet(f.X, sc) {
		return call.Args[:1]
	}
	var out []ast.Expr
	params, _ := ix.callHelperParams(call, sc)
	for j := range params {
		if j < len(call.Args) {
			out = append(out, call.Args[j])
		}
	}
	return out
}

// isHelperCall reports a call of a checking helper made by a function that
// chooses the permission itself: a site at the caller. A caller that hands
// on its own parameter is a helper too, whose callers are the sites.
func (ix *index) isHelperCall(call *ast.CallExpr, sc *scope, fn *ast.FuncDecl) bool {
	ix.helperParams()
	params, ok := ix.callHelperParams(call, sc)
	if !ok {
		return false
	}
	idx := ix.permissionParams(sc.file, fn)
	if returnsMiddleware(fn) {
		// A route middleware's own check (its permission is the
		// route's): recorded on the route, no site.
		idx = map[string]int{}
		for name := range sc.params {
			idx[name] = -1
		}
	}
	for j := range params {
		if j >= len(call.Args) {
			continue
		}
		if _, derived := ix.rootParam(call.Args[j], sc, idx, 0); !derived {
			return true
		}
	}
	return false
}

// handsOn reports a check inside a helper whose permission the helper
// receives from its caller: the requirement is cited at each caller, not
// here.
func (ix *index) handsOn(call *ast.CallExpr, sc *scope, fn *ast.FuncDecl) bool {
	f, isSel := call.Fun.(*ast.SelectorExpr)
	if !isSel || !siteMethods[f.Sel.Name] || len(call.Args) == 0 {
		return false
	}
	if _, isHelper := ix.helperParams()[ix.funcKey(sc.file, fn)]; !isHelper {
		return false
	}
	_, derived := ix.rootParam(call.Args[0], sc, ix.permissionParams(sc.file, fn), 0)
	return derived
}

// rootParam reports whether e is derived from one of the parameters idx
// names (the parameter itself, a field, an element or an index of it, a
// range variable over it, a local assigned one of those, or a literal
// whose permission field is one), and which.
func (ix *index) rootParam(e ast.Expr, sc *scope, idx map[string]int, depth int) (int, bool) {
	if depth > maxDepth {
		return 0, false
	}
	switch x := e.(type) {
	case *ast.ParenExpr:
		return ix.rootParam(x.X, sc, idx, depth+1)
	case *ast.StarExpr:
		return ix.rootParam(x.X, sc, idx, depth+1)
	case *ast.UnaryExpr:
		return ix.rootParam(x.X, sc, idx, depth+1)
	case *ast.SelectorExpr:
		return ix.rootParam(x.X, sc, idx, depth+1)
	case *ast.IndexExpr:
		return ix.rootParam(x.X, sc, idx, depth+1)
	case *ast.CompositeLit:
		return ix.rootLiteral(x, sc, idx, depth)
	case *ast.Ident:
		if j, isParam := idx[x.Name]; isParam {
			return j, true
		}
		if rs, isRange := sc.ranges[x.Name]; isRange && rs.Pos() < sc.at && sc.at < rs.End() {
			return ix.rootParam(rs.X, sc, idx, depth+1)
		}
		if a, isLocal := sc.local(x.Name); isLocal {
			return ix.rootParam(a.rhs, sc.with(a.pos), idx, depth+1)
		}
	}
	return 0, false
}

// rootLiteral: a keyed literal is derived when its permission field is
// (any field whose name holds "Permission"), an unkeyed one ([]string{perm})
// when any element is.
func (ix *index) rootLiteral(x *ast.CompositeLit, sc *scope, idx map[string]int, depth int) (int, bool) {
	for _, el := range x.Elts {
		if kv, isKV := el.(*ast.KeyValueExpr); isKV {
			if k, isIdent := kv.Key.(*ast.Ident); isIdent && strings.Contains(k.Name, "Permission") {
				return ix.rootParam(kv.Value, sc, idx, depth+1)
			}
			continue
		}
		if j, derived := ix.rootParam(el, sc, idx, depth+1); derived {
			return j, true
		}
	}
	return 0, false
}

// funcKey is how a declaration is found from a call: pkg.Name for a
// function, "method:" + Name for a method whose name no other method
// declares (the scan has no types to tell same-named methods apart), ""
// for any other method.
func (ix *index) funcKey(pf *pkgFile, fn *ast.FuncDecl) string {
	if fn.Recv != nil {
		if len(ix.methodsNamed(fn.Name.Name)) != 1 {
			return ""
		}
		return "method:" + fn.Name.Name
	}
	return pf.pkg + "." + fn.Name.Name
}

// helperCallKey is the funcKey a call's function resolves to: a
// function of the caller's package or of an import, else a method known by
// its name alone ("" when several methods share it).
func (ix *index) helperCallKey(call *ast.CallExpr, sc *scope) string {
	switch f := call.Fun.(type) {
	case *ast.Ident:
		return sc.file.pkg + "." + f.Name
	case *ast.SelectorExpr:
		if id, ok := f.X.(*ast.Ident); ok {
			if ip, isImport := sc.file.imports[id.Name]; isImport && !sc.isLocalName(id.Name) {
				return ip + "." + f.Sel.Name
			}
		}
		if len(ix.methodsNamed(f.Sel.Name)) != 1 {
			return ""
		}
		return "method:" + f.Sel.Name
	case *ast.IndexExpr:
		return ix.helperCallKey(&ast.CallExpr{Fun: f.X}, sc)
	}
	return ""
}

// permissionParams are the parameters of fn that can carry a permission
// its caller chooses, by name with their index: a string, a []string, or
// a struct of the checkout with a Permission field (an access input such
// as middleware.ComposeResourceAccessInput). A request, a model or a
// permission set is data, whose permissions the function's own check
// reads: that check stays a site where it is.
func (ix *index) permissionParams(pf *pkgFile, fn *ast.FuncDecl) map[string]int {
	out := map[string]int{}
	for name, j := range paramIndex(fn) {
		if ix.carriesPermission(pf, fieldType(fn, name)) {
			out[name] = j
		}
	}
	return out
}

// carriesPermission reports a parameter type permissionParams accepts.
func (ix *index) carriesPermission(pf *pkgFile, t ast.Expr) bool {
	switch x := t.(type) {
	case *ast.Ident:
		if x.Name == "string" {
			return true
		}
		return slices.Contains(ix.structs[pf.pkg+"."+x.Name], "Permission")
	case *ast.ArrayType:
		id, ok := x.Elt.(*ast.Ident)
		return ok && id.Name == "string"
	case *ast.SelectorExpr:
		// A qualified type name: its qualifier is always a package name.
		if ip, isImport := pf.imports[types.ExprString(x.X)]; isImport {
			return slices.Contains(ix.structs[ip+"."+x.Sel.Name], "Permission")
		}
	case *ast.StarExpr:
		return ix.carriesPermission(pf, x.X)
	}
	return false
}

// fieldType is the declared type of fn's parameter name.
func fieldType(fn *ast.FuncDecl, name string) ast.Expr {
	for _, f := range fn.Type.Params.List {
		for _, n := range f.Names {
			if n.Name == name {
				return f.Type
			}
		}
	}
	return nil
}

// paramIndex is the index of each named parameter of fn.
func paramIndex(fn *ast.FuncDecl) map[string]int {
	out := map[string]int{}
	i := 0
	for _, f := range fn.Type.Params.List {
		if len(f.Names) == 0 {
			i++
			continue
		}
		for _, n := range f.Names {
			out[n.Name] = i
			i++
		}
	}
	return out
}

// returnsMiddleware reports a function that returns a route middleware
// (an Echo MiddlewareFunc or HandlerFunc, huma.Middlewares).
func returnsMiddleware(fn *ast.FuncDecl) bool {
	if fn.Type.Results == nil {
		return false
	}
	for _, r := range fn.Type.Results.List {
		switch typeName(r.Type) {
		case "MiddlewareFunc", "HandlerFunc", "Middlewares":
			return true
		}
	}
	return false
}

// notPermissionSet reports a receiver the scan can tell is of another type
// than PermissionSet: a parameter declared with another type, or a local
// assigned the result of a call whose every declaration returns another
// single type. Anything else may be a PermissionSet.
func (ix *index) notPermissionSet(recv ast.Expr, sc *scope) bool {
	id, ok := recv.(*ast.Ident)
	if !ok {
		return false
	}
	if t, isParam := sc.ptypes[id.Name]; isParam {
		name := typeName(t)
		return name != "" && name != "PermissionSet"
	}
	a, isLocal := sc.local(id.Name)
	if !isLocal {
		return false
	}
	call, isCall := a.rhs.(*ast.CallExpr)
	if !isCall {
		return false
	}
	name, known := ix.resultType(call, sc.with(a.pos))
	return known && name != "PermissionSet"
}

// resultType is the type name every declaration call may resolve to
// returns, when each returns one value of that same type.
func (ix *index) resultType(call *ast.CallExpr, sc *scope) (string, bool) {
	var decls []*ast.FuncDecl
	pkg, name := callee(call.Fun, sc)
	if _, isSel := call.Fun.(*ast.SelectorExpr); isSel && pkg == sc.file.pkg {
		// A method (callee resolves one to the caller's package): every
		// method of that name.
		decls = ix.methodsNamed(name)
	}
	for _, ref := range ix.funcs[pkg+"."+name] {
		if ref.decl.Recv == nil {
			decls = append(decls, ref.decl)
		}
	}
	out := ""
	for _, d := range decls {
		if d.Type.Results == nil || len(d.Type.Results.List) != 1 || len(d.Type.Results.List[0].Names) > 1 {
			return "", false
		}
		t := typeName(d.Type.Results.List[0].Type)
		if t == "" || (out != "" && t != out) {
			return "", false
		}
		out = t
	}
	return out, out != ""
}

// methodsNamed are the declarations of every method called name.
func (ix *index) methodsNamed(name string) []*ast.FuncDecl {
	if ix.methods == nil {
		ix.methods = map[string][]*ast.FuncDecl{}
		for _, refs := range ix.funcs {
			for _, ref := range refs {
				if ref.decl.Recv != nil {
					ix.methods[ref.decl.Name.Name] = append(ix.methods[ref.decl.Name.Name], ref.decl)
				}
			}
		}
	}
	return ix.methods[name]
}
