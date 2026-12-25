// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package arcanescan

import (
	"errors"
	"fmt"
	"go/ast"
	"go/token"
	"maps"
	"slices"
	"strings"
)

var echoMethods = map[string]bool{
	"GET": true, "POST": true, "PUT": true, "DELETE": true, "PATCH": true,
	"HEAD": true, "OPTIONS": true, "Any": true,
}

// echoPkg is the import path of Echo, any major version.
const echoPkg = "github.com/labstack/echo"

type group struct {
	prefix string
	mws    []mw
}

// echoRoutes reports whether call registers Echo routes, and the routes:
// one, or one per element of the slice a range variable in its arguments
// iterates over.
//
// A call whose path is a string that is not a path (a URL given to an HTTP
// client) is no route, and one whose path cannot be resolved to start with
// a slash is refused rather than skipped.
func (ix *index) echoRoutes(call *ast.CallExpr, sc *scope) ([]Route, bool, error) {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return nil, false, nil
	}
	// Group.Add(method, path, handler, middlewares...) names its method as
	// its first argument (Arcane's main registers its Echo routes from a
	// table this way); the method calls name it by themselves. An Add whose
	// third argument is a string is no route: authz.PermissionMatcher.Add
	// (method, path, permission) records what a proxied stream needs.
	args, viaAdd := call.Args, sel.Sel.Name == "Add"
	switch {
	case viaAdd && len(args) >= 3:
		args = args[1:]
	case sel.Sel.Name == "Match" && len(args) >= 3:
		// Group.Match(methods, path, handler, ...): never read, so a
		// route path makes it a finding.
		if p, exact := ix.str(args[1], sc); exact && strings.HasPrefix(p, "/") {
			return nil, true, fmt.Errorf("%s: Echo routes registered with Match (%s), which the scan does not read", ix.pos(call.Pos()), p)
		}
		return nil, false, nil
	case echoMethods[sel.Sel.Name] && len(args) >= 2:
	default:
		return nil, false, nil
	}
	var out []Route
	for _, esc := range ix.expand(call, sc) {
		r, handled, err := ix.echoRoute(call, sel, args, viaAdd, esc)
		if r == nil {
			return nil, handled, err
		}
		out = append(out, *r)
	}
	return out, true, nil
}

// echoRoute is the route call registers in scope sc (one element of a
// range), or nil with whether the call was a route-shaped one the scan
// refuses (handled, with the error) or no route at all.
func (ix *index) echoRoute(call *ast.CallExpr, sel *ast.SelectorExpr, args []ast.Expr, viaAdd bool, sc *scope) (*Route, bool, error) {
	g, isGroup := ix.group(sel.X, sc)
	if !isGroup {
		handled, err := ix.unfollowed(call, sel, args, viaAdd, sc)
		return nil, handled, err
	}
	method := strings.ToUpper(sel.Sel.Name)
	if viaAdd {
		if _, isString := ix.str(args[1], sc); isString {
			return nil, false, nil
		}
		m, exact := ix.str(call.Args[0], sc)
		// Add takes the method verbatim, so only an HTTP method as a
		// request spells it (upper case; "Any" is a method call only).
		if !exact || m != strings.ToUpper(m) || !echoMethods[m] {
			return nil, true, fmt.Errorf("%s: cannot resolve the method of an Echo route registered with Add (%s)", ix.pos(call.Pos()), m)
		}
		method = m
	}
	p, exact := ix.str(args[0], sc)
	if p != "" && !strings.HasPrefix(p, "/") {
		if exact {
			return nil, false, nil
		}
		return nil, true, fmt.Errorf("%s: cannot resolve the path of an Echo route (%s)", ix.pos(call.Pos()), p)
	}
	mws := append([]mw(nil), g.mws...)
	for _, a := range args[2:] {
		mws = append(mws, ix.echoMW(a, sc)...)
	}
	auth := authOf(mws)
	auth.Public = !auth.SignedIn && !auth.Admin && !auth.Sudo && len(auth.Permissions) == 0
	if auth.SignedIn || auth.Admin {
		// Arcane's AuthMiddleware takes an environment access token
		// (X-Arcane-Agent-Token or X-API-Key), a user API key or a
		// session.
		auth.Credentials = slices.Clone(AllCredentials)
	}
	return &Route{Kind: KindEcho, Method: method, Path: echoPath(g.prefix + p), Auth: auth, Source: sc.elemSource}, true, nil
}

// unfollowed reports a route-shaped call on a receiver the scan cannot
// follow to an Echo group (a group a helper returns, a struct field, an
// echo.New()): its path resolves to one starting with a slash, so it is
// refused rather than skipped. Anything else (an HTTP client given a URL, a
// matcher's Add with a permission) is no route.
func (ix *index) unfollowed(call *ast.CallExpr, sel *ast.SelectorExpr, args []ast.Expr, viaAdd bool, sc *scope) (bool, error) {
	p, exact := ix.str(args[0], sc)
	if !exact || !strings.HasPrefix(p, "/") {
		return false, nil
	}
	if viaAdd {
		if _, isString := ix.str(args[1], sc); isString {
			return false, nil
		}
	}
	return true, fmt.Errorf("%s: Echo route %s %s on %s, which the scan cannot follow to a group", ix.pos(call.Pos()), sel.Sel.Name, p, exprText(ix.fset, sel.X))
}

// echoPath rewrites Echo's :name and * to {name} and {*}, relative to /api.
func echoPath(p string) string {
	p = strings.TrimPrefix(p, "/api")
	if p == "" {
		return "/"
	}
	parts := strings.Split(p, "/")
	for i, s := range parts {
		switch {
		case strings.HasPrefix(s, ":"):
			parts[i] = "{" + s[1:] + "}"
		case s == "*":
			parts[i] = "{*}"
		}
	}
	return strings.Join(parts, "/")
}

func (ix *index) group(e ast.Expr, sc *scope) (group, bool) {
	if sc.depth > maxDepth {
		return group{}, false
	}
	switch x := e.(type) {
	case *ast.Ident:
		return ix.groupIdent(x, sc)
	case *ast.CallExpr:
		return ix.groupCall(x, sc)
	case *ast.SelectorExpr:
		return ix.groupField(x, sc)
	}
	return group{}, false
}

// groupField is the group a field of a struct parameter holds (Arcane
// v3.2.0: RegisterEchoRoutes(p.Group, ...) with p a HandlerParams): the
// field of the literal the parameter is bound to, or, for an unbound
// parameter of a function, of the literal its one call site passes.
func (ix *index) groupField(x *ast.SelectorExpr, sc *scope) (group, bool) {
	id, ok := x.X.(*ast.Ident)
	if !ok {
		return group{}, false
	}
	b, isParam := sc.params[id.Name]
	if !isParam {
		return group{}, false
	}
	var arg ast.Expr = id
	asc := sc
	if b == nil {
		if arg, asc, ok = ix.soleCallArg(sc, id.Name); !ok {
			return group{}, false
		}
	}
	lit, lsc := ix.compositeOf(arg, asc)
	if lit == nil {
		return group{}, false
	}
	for _, el := range lit.Elts {
		if kv, isKV := el.(*ast.KeyValueExpr); isKV {
			if k, isIdent := kv.Key.(*ast.Ident); isIdent && k.Name == x.Sel.Name {
				return ix.group(kv.Value, deeper(lsc))
			}
		}
	}
	return group{}, false
}

// callSite is one call of a function, with the scope of the function that
// makes it, read at the call.
type callSite struct {
	call *ast.CallExpr
	sc   *scope
}

// soleCallArg is the argument the one call of sc's function (a function,
// not a method or a function literal) passes for its parameter name, and
// the caller's scope; false when there is no such call or more than one.
func (ix *index) soleCallArg(sc *scope, name string) (ast.Expr, *scope, bool) {
	if strings.Contains(sc.fn, ".") {
		return nil, nil, false
	}
	fn, ok := ix.funcDecl(sc.file.pkg, sc.fn)
	if !ok {
		return nil, nil, false
	}
	j, isParam := paramIndex(fn.decl)[name]
	sites := ix.callSites(sc.file.pkg, sc.fn)
	if !isParam || len(sites) != 1 || j >= len(sites[0].call.Args) {
		return nil, nil, false
	}
	return sites[0].call.Args[j], deeper(sites[0].sc), true
}

// callSites are the calls of the function pkg.name across the checkout,
// found on first use.
func (ix *index) callSites(pkg, name string) []callSite {
	key := pkg + "." + name
	if ix.callers == nil {
		ix.callers = map[string][]callSite{}
	}
	if sites, done := ix.callers[key]; done {
		return sites
	}
	sites := []callSite{}
	for _, pf := range ix.files {
		for _, d := range pf.f.Decls {
			if fn, ok := d.(*ast.FuncDecl); ok && fn.Body != nil {
				sites = append(sites, callsIn(pf, fn, pkg, name)...)
			}
		}
	}
	ix.callers[key] = sites
	return sites
}

// callsIn are the calls of the function pkg.name in the body of fn, a
// function of pf. The scope of fn is read only once a call spells the name.
func callsIn(pf *pkgFile, fn *ast.FuncDecl, pkg, name string) []callSite {
	var sites []callSite
	var fsc *scope
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		call, isCall := n.(*ast.CallExpr)
		if !isCall || !callsName(call, name) {
			return true
		}
		if fsc == nil {
			fsc = newScope(pf, funcName(fn), fn.Type.Params.List, fn.Body)
		}
		// callsName matched the name, so the package decides.
		if p, _ := callee(call.Fun, fsc); p == pkg {
			sites = append(sites, callSite{call: call, sc: fsc.with(call.Pos())})
		}
		return true
	})
	return sites
}

// callsName reports a call whose function is spelled name or x.name.
func callsName(call *ast.CallExpr, name string) bool {
	switch f := call.Fun.(type) {
	case *ast.Ident:
		return f.Name == name
	case *ast.SelectorExpr:
		return f.Sel.Name == name
	}
	return false
}

// groupIdent is the group a parameter is bound to (the root when it is
// unbound), or a local holds, with the Use calls made on the local before
// sc.at.
func (ix *index) groupIdent(x *ast.Ident, sc *scope) (group, bool) {
	if b, isParam := sc.params[x.Name]; isParam {
		if b == nil {
			return group{}, true
		}
		return ix.group(b.expr, deeper(b.sc))
	}
	var g group
	a, ok := sc.local(x.Name)
	switch {
	case ok:
		g, ok = ix.group(a.rhs, deeper(sc.with(a.pos)))
	default:
		// e, nets := newBaseRouter(...) (Arcane v3.2.0): the result of
		// a local helper that returns the Echo instance.
		var m multiAssign
		if m, ok = sc.multi(x.Name); ok {
			a.pos = m.pos
			g, ok = ix.groupResult(m, sc.with(m.pos))
		}
	}
	if !ok {
		return g, false
	}
	for _, u := range sc.uses[x.Name] {
		if u.pos > a.pos && u.pos < sc.at {
			g.mws = append(g.mws, ix.echoMW(u.rhs, sc.with(u.pos))...)
		}
	}
	return g, true
}

// groupResult is the group a function returns as result m.idx of m.n,
// read at its last return statement with that many results.
func (ix *index) groupResult(m multiAssign, sc *scope) (group, bool) {
	pkg, name := callee(m.call.Fun, sc)
	fn, ok := ix.funcDecl(pkg, name)
	if !ok {
		return group{}, false
	}
	var ret ast.Expr
	var at token.Pos
	ast.Inspect(fn.decl.Body, func(n ast.Node) bool {
		if _, isLit := n.(*ast.FuncLit); isLit {
			return false
		}
		if r, isRet := n.(*ast.ReturnStmt); isRet && len(r.Results) == m.n {
			ret, at = r.Results[m.idx], r.Pos()
		}
		return true
	})
	if ret == nil {
		return group{}, false
	}
	return ix.group(ret, calleeScope(fn, m.call, sc).with(at))
}

// groupCall is the Echo instance (echo.New), the root, or the group a
// Group call makes of its base, with its prefix and middlewares.
func (ix *index) groupCall(x *ast.CallExpr, sc *scope) (group, bool) {
	if pkg, name := callee(x.Fun, sc); strings.HasPrefix(pkg, echoPkg) && (name == "New" || name == "NewWithConfig") {
		// The Echo instance itself: the root, no prefix. Its own Use
		// middlewares (recovery, CORS, tracing) are the caller's to add,
		// as for any group variable.
		return group{}, true
	}
	sel, ok := x.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Group" || len(x.Args) == 0 {
		return group{}, false
	}
	base, ok := ix.group(sel.X, sc)
	if !ok {
		return group{}, false
	}
	p, _ := ix.str(x.Args[0], sc)
	g := group{prefix: base.prefix + p, mws: append([]mw(nil), base.mws...)}
	for _, a := range x.Args[1:] {
		g.mws = append(g.mws, ix.echoMW(a, sc)...)
	}
	return g, true
}

// echoMW evaluates one Echo middleware argument.
func (ix *index) echoMW(e ast.Expr, sc *scope) []mw {
	if sc.depth > maxDepth {
		return []mw{{other: "nested too deep"}}
	}
	switch x := e.(type) {
	case *ast.CallExpr:
		chain := callChain(x)
		last := chain[len(chain)-1]
		switch {
		case last == "RequireEchoPermission" && len(x.Args) == 1:
			return []mw{ix.permMW(x.Args[0], sc)}
		case strings.Contains(last, "RateLimit"):
			// Rate limits shape traffic, they authorize nothing.
			return nil
		case last == "Add" && slices.Contains(chain, "WithAdminRequired"):
			return []mw{{admin: true}}
		case last == "Add" && slices.Contains(chain, "WithAdminNotRequired"):
			return []mw{{signedIn: true}}
		}
		return []mw{{other: strings.Join(chain, ".")}}
	case *ast.Ident:
		if a, ok := sc.local(x.Name); ok {
			return ix.echoMW(a.rhs, deeper(sc.with(a.pos)))
		}
		if b, isParam := sc.params[x.Name]; isParam && b != nil {
			return ix.echoMW(b.expr, deeper(b.sc))
		}
	}
	return []mw{{other: exprText(ix.fset, e)}}
}

// callChain is the names of a chain of calls, outermost last:
// a.WithX().Add() is [WithX Add].
func callChain(c *ast.CallExpr) []string {
	var names []string
	var e ast.Expr = c
	for {
		call, ok := e.(*ast.CallExpr)
		if !ok {
			break
		}
		switch f := call.Fun.(type) {
		case *ast.SelectorExpr:
			names = append([]string{f.Sel.Name}, names...)
			e = f.X
		case *ast.Ident:
			names = append([]string{f.Name}, names...)
			e = nil
		default:
			names = append([]string{"?"}, names...)
			e = nil
		}
	}
	return names
}

// expand binds a range variable that call's arguments read to each element
// of the slice literal its range iterates over (a struct literal's fields,
// or any other element as the variable's value: Arcane's SCIM /Me
// operations, one per method of a []string literal), when the range is
// over such a literal, a local or package-level variable holding one or a
// call of a function that returns one; otherwise it returns sc alone. It
// also returns sc alone when the range's body may change what the
// variable holds (rangeBinding's write): the name then reads as before,
// through the scope's locals and parameters, never as the element. The
// binding holds only where Go reads the range's variable (scope.inRange).
func (ix *index) expand(call *ast.CallExpr, sc *scope) []*scope {
	name, rs := rangeRead(call, sc)
	if rs == nil {
		return []*scope{sc}
	}
	if _, write := rangeBinding(rs.Body, name, token.NoPos); write {
		return []*scope{sc}
	}
	elems := ix.elements(rs.X, sc)
	if len(elems) == 0 {
		return []*scope{sc}
	}
	out := make([]*scope, 0, len(elems))
	for _, el := range elems {
		out = append(out, sc.bindElement(name, rs, el))
	}
	return out
}

// rangeRead is the first range variable that call's arguments read, by
// name, and the range that declares it; nil when they read none.
func rangeRead(call *ast.CallExpr, sc *scope) (name string, rs *ast.RangeStmt) {
	for _, a := range call.Args {
		ast.Inspect(a, func(n ast.Node) bool {
			if id, ok := n.(*ast.Ident); ok && rs == nil {
				if r := sc.rangeOver(id.Name, call); r != nil {
					name, rs = id.Name, r
				}
			}
			return true
		})
	}
	return name, rs
}

// rangeOver is the range whose value variable is name and that holds call,
// nil when there is none.
func (sc *scope) rangeOver(name string, call *ast.CallExpr) *ast.RangeStmt {
	r, isRange := sc.ranges[name]
	if !isRange || r.Pos() >= call.Pos() || call.End() > r.End() {
		return nil
	}
	if v, isValue := r.Value.(*ast.Ident); !isValue || v.Name != name {
		return nil
	}
	return r
}

// bindElement is sc with the variable name of the range rs bound to the
// element el: to its value, or to its fields for a struct literal.
func (sc *scope) bindElement(name string, rs *ast.RangeStmt, el element) *scope {
	c := *sc
	c.elems = map[string]map[string]binding{}
	maps.Copy(c.elems, sc.elems)
	c.values = map[string]binding{}
	maps.Copy(c.values, sc.values)
	c.boundBy = map[string]*ast.RangeStmt{}
	maps.Copy(c.boundBy, sc.boundBy)
	c.boundBy[name] = rs
	if el.value != nil {
		c.values[name] = *el.value
		delete(c.elems, name)
	} else {
		c.elems[name] = el.fields
		delete(c.values, name)
	}
	c.elemSource = el.source
	return &c
}

// rangeBinding reads the body of a range whose variable is name for what
// hides or changes the variable. shadow: a declaration of name (:=, var,
// a function literal's parameter or result, a range or select variable)
// that is in effect at at, in a block, statement or function literal that
// holds at (Go reads the new variable there: a declaration elsewhere
// declares one at cannot see). write: anywhere in the body, an assignment
// to name, a range that assigns it, an increment or its address taken,
// which may change what the variable holds.
func rangeBinding(body *ast.BlockStmt, name string, at token.Pos) (shadow, write bool) {
	var walk func(root ast.Node, reach bool)
	walk = func(root ast.Node, reach bool) {
		ast.Inspect(root, func(node ast.Node) bool {
			// A nested scope under reach false is walked the same way
			// whether it holds at or not: nothing below one that does not
			// hold at holds it.
			if node != root && opensScope(node) && !holds(node, at) {
				walk(node, false)
				return false
			}
			from, w := binds(node, name)
			write = write || w
			shadow = shadow || (reach && from != token.NoPos && from <= at)
			return true
		})
	}
	walk(body, true)
	return shadow, write
}

// holds reports whether n's source holds pos.
func holds(n ast.Node, pos token.Pos) bool {
	return n.Pos() <= pos && pos < n.End()
}

// opensScope reports whether n is a block, a statement or a function
// literal whose declarations are visible only inside it.
func opensScope(n ast.Node) bool {
	switch n.(type) {
	case *ast.BlockStmt, *ast.IfStmt, *ast.ForStmt, *ast.RangeStmt, *ast.SwitchStmt,
		*ast.TypeSwitchStmt, *ast.SelectStmt, *ast.CaseClause, *ast.CommClause, *ast.FuncLit:
		return true
	}
	return false
}

// binds reports where the variable node declares as name is in effect
// from (token.NoPos when it declares none), and whether node may change
// the value of name (write); rangeBinding.
func binds(node ast.Node, name string) (from token.Pos, write bool) {
	is := func(e ast.Expr) bool {
		id, ok := e.(*ast.Ident)
		return ok && id.Name == name
	}
	named := func(ids []*ast.Ident) bool {
		return slices.ContainsFunc(ids, func(id *ast.Ident) bool { return id.Name == name })
	}
	fieldsName := func(fl *ast.FieldList) bool {
		return fl != nil && slices.ContainsFunc(fl.List, func(f *ast.Field) bool { return named(f.Names) })
	}
	// A declaration with := or var is in effect after its statement (p :=
	// "/x" + p reads the range's p on its right), a function literal's
	// parameters in its body, a range's variables in its body.
	declares := func(yes bool, at token.Pos) {
		if yes {
			from = at
		}
	}
	switch x := node.(type) {
	case *ast.AssignStmt:
		if slices.ContainsFunc(x.Lhs, is) {
			declares(x.Tok == token.DEFINE, x.End())
			write = x.Tok != token.DEFINE
		}
	case *ast.ValueSpec:
		declares(named(x.Names), x.End())
	case *ast.FuncLit:
		declares(fieldsName(x.Type.Params) || fieldsName(x.Type.Results), x.Body.Pos())
	case *ast.RangeStmt:
		if is(x.Key) || is(x.Value) {
			declares(x.Tok == token.DEFINE, x.Body.Pos())
			write = x.Tok != token.DEFINE
		}
	case *ast.IncDecStmt:
		write = is(x.X)
	case *ast.UnaryExpr:
		write = x.Op == token.AND && is(x.X)
	}
	return from, write
}

// element is one element of a ranged slice literal: the fields of a
// struct literal, or (value) any other expression.
type element struct {
	fields map[string]binding
	value  *binding
	source string
}

// elements reads the elements of the slice literal a call returns, or of
// a slice literal a local (or a package-level variable) holds: a struct
// literal by its fields (Arcane v3.2.0 registers its pprof operations over
// a local slice of anonymous structs), any other element as a value
// (Arcane's SCIM /Me operations range over a []string of methods).
func (ix *index) elements(e ast.Expr, sc *scope) []element {
	lit, csc, pkg := ix.sliceLiteral(e, sc)
	if lit == nil {
		return nil
	}
	var fieldNames []string
	if arr, isArray := lit.Type.(*ast.ArrayType); isArray {
		fieldNames = ix.structs[pkg+"."+typeName(arr.Elt)]
	}
	var out []element
	for _, el := range lit.Elts {
		cl, isLit := el.(*ast.CompositeLit)
		if !isLit {
			out = append(out, element{value: &binding{expr: el, sc: csc}, source: ix.source(csc.file, el.Pos())})
			continue
		}
		out = append(out, element{fields: literalFields(cl, fieldNames, csc), source: ix.source(csc.file, cl.Pos())})
	}
	return out
}

// literalFields are the fields of a struct literal, by name, their values
// read in sc: a keyed field by its key, any other by its place among names,
// the struct type's fields.
func literalFields(lit *ast.CompositeLit, names []string, sc *scope) map[string]binding {
	fields := map[string]binding{}
	for i, f := range lit.Elts {
		if kv, isKV := f.(*ast.KeyValueExpr); isKV {
			if k, isIdent := kv.Key.(*ast.Ident); isIdent {
				fields[k.Name] = binding{expr: kv.Value, sc: sc}
			}
			continue
		}
		if i < len(names) {
			fields[names[i]] = binding{expr: f, sc: sc}
		}
	}
	return fields
}

// sliceLiteral is the slice literal e stands for (one a called function
// returns, or one a local or a package-level variable holds), the scope
// its elements are read in, and the package of its element type.
func (ix *index) sliceLiteral(e ast.Expr, sc *scope) (*ast.CompositeLit, *scope, string) {
	call, isCall := e.(*ast.CallExpr)
	if !isCall {
		lit, lsc := ix.compositeOf(e, sc)
		if lit == nil {
			return nil, nil, ""
		}
		if _, isArray := lit.Type.(*ast.ArrayType); !isArray {
			return nil, nil, ""
		}
		return lit, lsc, lsc.file.pkg
	}
	pkg, name := callee(call.Fun, sc)
	fn, ok := ix.funcDecl(pkg, name)
	if !ok {
		return nil, nil, ""
	}
	ret, at := returned(fn.decl)
	lit, ok := ret.(*ast.CompositeLit)
	if !ok {
		return nil, nil, ""
	}
	return lit, calleeScope(fn, call, sc).with(at), fn.file.pkg
}

// echoTableRegistrar is Arcane's registrar of a table of Echo routes:
// RegisterEchoRoutes(group, routes, shared...), each route a
// middleware.EchoRoute (an authz.PermissionRoute with its handler and
// middlewares).
const echoTableRegistrar = "RegisterEchoRoutes"

// echoTable reports whether call registers a table of Echo routes, and the
// routes, one per element: the group's prefix and middlewares, the shared
// middlewares, the element's own, and its Permission (RequireEchoPermission,
// as the registrar adds it). The Add inside the registrar itself (its
// routes are its parameter) is handled and yields no route.
func (ix *index) echoTable(pf *pkgFile, fn *ast.FuncDecl, call *ast.CallExpr, sc *scope) ([]Route, bool, error) {
	middlewarePkg := ix.middlewarePkg()
	if pf.pkg == middlewarePkg && fn.Recv == nil && fn.Name.Name == echoTableRegistrar {
		if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Add" {
			return nil, true, nil
		}
		return nil, false, nil
	}
	if pkg, name := callee(call.Fun, sc); pkg != middlewarePkg || name != echoTableRegistrar {
		return nil, false, nil
	}
	where := ix.pos(call.Pos())
	if len(call.Args) < 2 {
		return nil, true, fmt.Errorf("%s: %s with %d arguments", where, echoTableRegistrar, len(call.Args))
	}
	g, isGroup := ix.group(call.Args[0], sc)
	if !isGroup {
		return nil, true, fmt.Errorf("%s: %s on %s, which the scan cannot follow to a group", where, echoTableRegistrar, exprText(ix.fset, call.Args[0]))
	}
	shared := append([]mw(nil), g.mws...)
	for _, a := range call.Args[2:] {
		shared = append(shared, ix.echoMW(a, sc)...)
	}
	elems, err := ix.tableElements(call.Args[1], sc)
	if err != nil {
		return nil, true, cite(where, err)
	}
	out := make([]Route, 0, len(elems))
	for _, el := range elems {
		r, rErr := ix.tableRoute(g, shared, el)
		if rErr != nil {
			return nil, true, cite(where, rErr)
		}
		out = append(out, r)
	}
	return out, true, nil
}

// tableElements reads the routes of an Echo table: the slice literal a
// called function or method returns, a slices.Concat of such, or what a
// local variable holds.
func (ix *index) tableElements(e ast.Expr, sc *scope) ([]element, error) {
	if sc.depth > maxDepth {
		return nil, errors.New("echo route table nested too deep")
	}
	switch x := e.(type) {
	case *ast.Ident:
		// A registration is read in its function's own scope, where a
		// parameter is never bound: a table passed in is refused below.
		if a, ok := sc.local(x.Name); ok {
			return ix.tableElements(a.rhs, deeper(sc.with(a.pos)))
		}
	case *ast.CallExpr:
		if pkg, name := callee(x.Fun, sc); pkg == "slices" && name == "Concat" {
			return ix.concatElements(x.Args, sc)
		}
		if els := ix.elements(x, sc); len(els) > 0 {
			if err := ix.allStructs(els); err != nil {
				return nil, err
			}
			return els, nil
		}
	}
	return nil, fmt.Errorf("cannot read the Echo route table %s", exprText(ix.fset, e))
}

// concatElements reads the routes of the tables a slices.Concat joins, in
// order.
func (ix *index) concatElements(tables []ast.Expr, sc *scope) ([]element, error) {
	var out []element
	for _, t := range tables {
		els, err := ix.tableElements(t, deeper(sc))
		if err != nil {
			return nil, err
		}
		out = append(out, els...)
	}
	return out, nil
}

// allStructs refuses a table with an element that is no struct literal,
// whose fields the scan cannot read.
func (ix *index) allStructs(els []element) error {
	for _, el := range els {
		if el.value != nil {
			return fmt.Errorf("%s: an Echo table route that is no struct literal (%s)", el.source, exprText(ix.fset, el.value.expr))
		}
	}
	return nil
}

// tableRoute is one route of an Echo table.
func (ix *index) tableRoute(g group, shared []mw, el element) (Route, error) {
	method, p, err := ix.tableMethodPath(el)
	if err != nil {
		return Route{}, err
	}
	mws := append([]mw(nil), shared...)
	if b, has := el.fields["Middlewares"]; has {
		lit, lsc := ix.compositeOf(b.expr, b.sc)
		if lit == nil {
			return Route{}, fmt.Errorf("%s: cannot read the middlewares of an Echo table route", el.source)
		}
		for _, m := range lit.Elts {
			mws = append(mws, ix.echoMW(m, lsc)...)
		}
	}
	if perm, has, exact := ix.tableField(el, "Permission"); has && perm != "" {
		if !exact {
			return Route{}, fmt.Errorf("%s: cannot resolve the permission of an Echo table route (%s)", el.source, perm)
		}
		mws = append(mws, mw{perm: perm})
	}
	auth := authOf(mws)
	auth.Public = !auth.SignedIn && !auth.Admin && !auth.Sudo && len(auth.Permissions) == 0
	if auth.SignedIn || auth.Admin {
		auth.Credentials = slices.Clone(AllCredentials)
	}
	if b, has := el.fields["Conditions"]; has {
		conds, condErr := ix.conditions(b.expr, b.sc)
		if condErr != nil {
			return Route{}, fmt.Errorf("%s: %w", el.source, condErr)
		}
		auth.Conditions = conds
	}
	return Route{Kind: KindEcho, Method: method, Path: echoPath(g.prefix + p), Auth: auth, Source: el.source}, nil
}

// tableField is the string a table route's field holds, whether it has the
// field, and whether the string resolved exactly (true when it has none).
func (ix *index) tableField(el element, name string) (s string, has, exact bool) {
	b, has := el.fields[name]
	if !has {
		return "", false, true
	}
	s, exact = ix.str(b.expr, b.sc)
	return s, true, exact
}

// tableMethodPath is a table route's method, an upper-case method Echo
// knows, and its path, from the root.
func (ix *index) tableMethodPath(el element) (method, path string, err error) {
	method, hasMethod, exactMethod := ix.tableField(el, "Method")
	path, hasPath, exactPath := ix.tableField(el, "Path")
	// Any, Echo's every-method route, is no upper-case method: refused by
	// the first test of the method.
	if !hasMethod || !exactMethod || method != strings.ToUpper(method) || !echoMethods[method] {
		return "", "", fmt.Errorf("%s: cannot resolve the method of an Echo table route (%s)", el.source, method)
	}
	if !hasPath || !exactPath || !strings.HasPrefix(path, "/") {
		return "", "", fmt.Errorf("%s: cannot resolve the path of an Echo table route (%s)", el.source, path)
	}
	return method, path, nil
}
