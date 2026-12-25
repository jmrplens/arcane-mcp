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
	"sort"
	"strings"
)

// mw is one middleware, as far as the scan understands it.
type mw struct {
	perm     string // a permission (RequirePermission, RequireEchoPermission)
	admin    bool
	sudo     bool
	signedIn bool
	other    string // a middleware the scan does not know, by name
}

type opVal struct {
	id, method, path    string
	idOK, methOK, pthOK bool
	hidden              bool
	// securitySet: the operation names its Security (else it inherits
	// the API's); security is what it names, nil if the scan could not
	// read it.
	securitySet bool
	security    *security
	mws         []mw
	// conditions are the operation's declared conditional permissions
	// (Metadata, MetaPermissionConditions); condErr says why the scan
	// could not read them.
	conditions []Condition
	condErr    error
	// hiddenErr says why the scan could not tell whether the operation is
	// Hidden: it decides whether audit_routes looks for it in the spec.
	hiddenErr error
}

// humaShortcuts are Huma's convenience registrars, which Arcane does not
// use: one is refused, never skipped.
var humaShortcuts = map[string]bool{"Get": true, "Post": true, "Put": true, "Patch": true, "Delete": true, "Head": true}

// opWrappers are Arcane's functions that take an operation and return it
// with an authorization middleware appended, and that middleware.
var opWrappers = map[string]mw{"RequireGlobalAdmin": {admin: true}, "RequireSudo": {sudo: true}}

var errUnbound = errors.New("operation is a parameter of the enclosing function")

// humaRoute reports whether call registers a Huma operation, and the
// route it registers. A registration inside one of the registration
// wrappers themselves (their op is their own parameter) is handled and
// yields no route.
func (ix *index) humaRoute(call *ast.CallExpr, sc *scope, fn *ast.FuncDecl) (*Route, bool, error) {
	pkg, name := callee(call.Fun, sc)
	if pkg == humaPkg && humaShortcuts[name] {
		return nil, true, fmt.Errorf("%s: huma.%s registers an operation (with an id Huma generates) the scan does not read", ix.pos(call.Pos()), name)
	}
	permArg, secured, isRegistrar := ix.registrar(pkg, name)
	if !isRegistrar {
		return nil, false, nil
	}
	where := ix.pos(call.Pos())
	if len(call.Args) < 3 || (permArg > 0 && len(call.Args) < permArg+2) {
		return nil, true, fmt.Errorf("%s: %s.%s with %d arguments", where, pkg, name, len(call.Args))
	}
	op, err := ix.op(call.Args[1], sc)
	if errors.Is(err, errUnbound) && isWrapper(fn.Name.Name) {
		return nil, true, nil
	}
	if err != nil {
		return nil, true, cite(where, err)
	}
	if !op.idOK || !op.methOK || !op.pthOK {
		return nil, true, fmt.Errorf("%s: cannot resolve the operation's id, method or path (%q %q %q)", where, op.id, op.method, op.path)
	}
	if op.condErr != nil {
		return nil, true, cite(where, fmt.Errorf("operation %s: %w", op.id, op.condErr))
	}
	if op.hiddenErr != nil {
		return nil, true, cite(where, fmt.Errorf("operation %s: %w", op.id, op.hiddenErr))
	}
	r := &Route{Kind: KindHuma, OperationID: op.id, Method: strings.ToUpper(op.method), Path: op.path, Hidden: op.hidden}
	mws := op.mws
	var byValue map[string]string
	var param string
	switch {
	case name == actionRegistrar:
		param, byValue, err = ix.actionPermissions(call.Args[2], call.Args[3], sc)
		if err != nil {
			return nil, true, cite(where, err)
		}
	case permArg > 0:
		mws = append(mws, ix.permMW(call.Args[permArg], sc))
	}
	r.Auth = authOf(mws)
	r.Auth.ActionParam, r.Auth.ActionPermissions = param, byValue
	r.Auth.Conditions = op.conditions
	if err = ix.setCredentials(r, op, secured); err != nil {
		return nil, true, cite(where, err)
	}
	return r, true, nil
}

// setCredentials gives r the credentials of op's Security
// (handlerutil.DefaultOperationSecurity for RegisterSecured), or marks it
// as inheriting the API's when op names none.
func (ix *index) setCredentials(r *Route, op opVal, secured bool) error {
	sec := op.security
	switch {
	case secured:
		sec = ix.defaultOperationSecurity()
	case !op.securitySet:
		r.inheritsSecurity = true
		return nil
	}
	if sec == nil {
		return fmt.Errorf("cannot read the Security of operation %s", op.id)
	}
	creds, err := sec.credentials()
	if err != nil {
		return fmt.Errorf("operation %s: %w", op.id, err)
	}
	r.Auth.Public, r.Auth.Credentials = creds == nil, creds
	return nil
}

// defaultOperationSecurity is what handlerutil.DefaultOperationSecurity
// returns, nil if the scan cannot read it.
func (ix *index) defaultOperationSecurity() *security {
	var fn funcRef
	ok := false
	for _, pkg := range ix.handlerutilPkgs() {
		if fn, ok = ix.funcDecl(pkg, "DefaultOperationSecurity"); ok {
			break
		}
	}
	if !ok {
		return nil
	}
	ret, at := returned(fn.decl)
	if ret == nil {
		return nil
	}
	return ix.security(ret, newScope(fn.file, fn.decl.Name.Name, fn.decl.Type.Params.List, fn.decl.Body).with(at))
}

// registrar reports whether pkg.name registers a Huma operation, the index
// of its permission argument (-1 for none) and whether it is
// RegisterSecured.
func (ix *index) registrar(pkg, name string) (permArg int, secured, ok bool) {
	switch {
	case (pkg == humaPkg || pkg == humaPkg+"/sse") && name == "Register":
		return -1, false, true
	case pkg == ix.middlewarePkg() && name == "RegisterWithPermission":
		return 2, false, true
	case pkg == ix.middlewarePkg() && name == actionRegistrar:
		// (api, op, param, perms, handler): the permission is chosen by
		// the value of the query parameter param, from the map perms.
		return 3, false, true
	case slices.Contains(ix.handlerutilPkgs(), pkg) && name == "RegisterSecured":
		return 2, true, true
	}
	return -1, false, false
}

// actionRegistrar is Arcane's registrar of an operation whose permission
// is chosen by the value of one query parameter.
const actionRegistrar = "RegisterWithActionPermissions"

// middlewarePkg is the backend's package of authorization middlewares and
// of the registrars that add them.
func (ix *index) middlewarePkg() string {
	return ix.backendModule + "/internal/middleware"
}

// handlerutilPkgs are where Arcane keeps handlerutil: pkg/utils/handlerutil
// up to v2, pkg/handlerutil since v3.
func (ix *index) handlerutilPkgs() []string {
	return []string{ix.backendModule + "/pkg/utils/handlerutil", ix.backendModule + "/pkg/handlerutil"}
}

func isWrapper(name string) bool {
	return name == "RegisterWithPermission" || name == "RegisterSecured" || name == actionRegistrar
}

// actionPermissions reads RegisterWithActionPermissions' parameter name and
// its map of values to permissions: a map literal (or what a local, a bound
// parameter or a package-level variable holds) whose keys and values
// resolve. Anything else is refused: a permission the scan cannot tell is
// no permission it can report.
func (ix *index) actionPermissions(paramExpr, permsExpr ast.Expr, sc *scope) (param string, perms map[string]string, err error) {
	param, exact := ix.str(paramExpr, sc)
	if !exact || param == "" {
		return "", nil, fmt.Errorf("cannot resolve the parameter that chooses the permission (%s)", param)
	}
	lit, lsc := ix.compositeOf(permsExpr, sc)
	if lit == nil {
		return "", nil, fmt.Errorf("cannot read the permissions chosen by %s (%s)", param, exprText(ix.fset, permsExpr))
	}
	out := map[string]string{}
	for _, el := range lit.Elts {
		kv, ok := el.(*ast.KeyValueExpr)
		if !ok {
			return "", nil, fmt.Errorf("permissions chosen by %s: an element that is no key: value pair", param)
		}
		value, okV := ix.str(kv.Key, lsc)
		perm, okP := ix.str(kv.Value, lsc)
		if !okV || !okP || value == "" || perm == "" {
			return "", nil, fmt.Errorf("permissions chosen by %s: cannot resolve %s: %s", param, value, perm)
		}
		if prev, dup := out[value]; dup && prev != perm {
			return "", nil, fmt.Errorf("permissions chosen by %s: value %q mapped twice", param, value)
		}
		out[value] = perm
	}
	if len(out) == 0 {
		return "", nil, fmt.Errorf("permissions chosen by %s: an empty map", param)
	}
	return param, out, nil
}

// compositeOf follows e (a literal, a local, a bound parameter, a
// package-level variable) to a composite literal, with the scope its
// elements are read in; nil when it ends anywhere else.
func (ix *index) compositeOf(e ast.Expr, sc *scope) (*ast.CompositeLit, *scope) {
	for range maxDepth {
		if lit, isLit := e.(*ast.CompositeLit); isLit {
			return lit, sc
		}
		var ok bool
		if e, sc, ok = ix.compositeStep(e, sc); !ok {
			return nil, nil
		}
	}
	return nil, nil
}

// compositeStep is one step of compositeOf: what e stands for, and the
// scope to read it in; false where it ends at no value the scan can follow
// (an unbound parameter, a call, an unknown name).
func (ix *index) compositeStep(e ast.Expr, sc *scope) (ast.Expr, *scope, bool) {
	switch x := e.(type) {
	case *ast.UnaryExpr:
		return x.X, sc, true
	case *ast.ParenExpr:
		return x.X, sc, true
	case *ast.Ident:
		return ix.identStep(x, sc)
	case *ast.SelectorExpr:
		return ix.importStep(x, sc)
	}
	return nil, nil, false
}

// identStep is compositeStep of a name: the argument a parameter is bound
// to, what a local was last assigned, or a package-level variable's value.
func (ix *index) identStep(x *ast.Ident, sc *scope) (ast.Expr, *scope, bool) {
	if b, isParam := sc.params[x.Name]; isParam {
		if b == nil {
			return nil, nil, false
		}
		return b.expr, deeper(b.sc), true
	}
	if a, ok := sc.local(x.Name); ok {
		return a.rhs, deeper(sc.with(a.pos)), true
	}
	if ref, ok := ix.consts[sc.file.pkg+"."+x.Name]; ok {
		return ref.expr, &scope{file: ref.file}, true
	}
	return nil, nil, false
}

// importStep is compositeStep of a selector: the value of an import's
// package-level variable, and nothing for a field or a method.
func (ix *index) importStep(x *ast.SelectorExpr, sc *scope) (ast.Expr, *scope, bool) {
	id, ok := x.X.(*ast.Ident)
	if !ok {
		return nil, nil, false
	}
	if ip, isImport := sc.file.imports[id.Name]; isImport && !sc.isLocalName(id.Name) {
		if ref, found := ix.consts[ip+"."+x.Sel.Name]; found {
			return ref.expr, &scope{file: ref.file}, true
		}
	}
	return nil, nil, false
}

func (ix *index) permMW(e ast.Expr, sc *scope) mw {
	p, exact := ix.str(e, sc)
	if !exact {
		return mw{other: "unresolved permission " + p}
	}
	return mw{perm: p}
}

func authOf(mws []mw) Auth {
	var a Auth
	perms := map[string]bool{}
	others := map[string]bool{}
	for _, m := range mws {
		switch {
		case m.perm != "":
			perms[m.perm] = true
		case m.admin:
			a.Admin = true
		case m.sudo:
			a.Sudo = true
		case m.signedIn:
			a.SignedIn = true
		case m.other != "":
			others[m.other] = true
		}
	}
	a.Permissions = sortedKeys(perms)
	a.Other = sortedKeys(others)
	return a
}

func sortedKeys(m map[string]bool) []string {
	if len(m) == 0 {
		return nil
	}
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// op evaluates an expression of type huma.Operation.
func (ix *index) op(e ast.Expr, sc *scope) (opVal, error) {
	if sc.depth > maxDepth {
		return opVal{}, fmt.Errorf("operation nested too deep at %s", ix.pos(e.Pos()))
	}
	switch x := e.(type) {
	case *ast.UnaryExpr:
		return ix.op(x.X, sc)
	case *ast.ParenExpr:
		return ix.op(x.X, sc)
	case *ast.CompositeLit:
		return ix.opLiteral(x, sc)
	case *ast.CallExpr:
		return ix.opCall(x, sc)
	case *ast.Ident:
		return ix.opIdent(x, sc)
	}
	return opVal{}, fmt.Errorf("%s: cannot read the operation %s", ix.pos(e.Pos()), exprText(ix.fset, e))
}

// opCall reads the operation a call builds: a local function literal's
// (closureOp), an operation with one of Arcane's wrappers around it, or what
// a function of the checkout returns.
func (ix *index) opCall(x *ast.CallExpr, sc *scope) (opVal, error) {
	if id, isIdent := x.Fun.(*ast.Ident); isIdent {
		// A parameter or a local shadows a function of the package's
		// of that name: a function value a parameter holds is
		// refused, one a local holds is followed into its literal.
		if _, isParam := sc.params[id.Name]; isParam {
			return opVal{}, fmt.Errorf("%s: cannot follow the call of %s, a function value a parameter holds, that builds the operation", ix.pos(x.Pos()), id.Name)
		}
		if len(sc.locals[id.Name]) > 0 {
			return ix.closureOp(id, x, sc)
		}
	}
	pkg, name := callee(x.Fun, sc)
	if wrap, isWrap := opWrappers[name]; isWrap && pkg == ix.middlewarePkg() && len(x.Args) == 2 {
		// middleware.RequireGlobalAdmin(api, op) and RequireSudo(api,
		// op) (Arcane v3) return op with their check appended to its
		// middlewares.
		op, err := ix.op(x.Args[1], deeper(sc))
		if err != nil {
			return op, err
		}
		op.mws = append(op.mws, wrap)
		return op, nil
	}
	fn, ok := ix.funcDecl(pkg, name)
	if !ok {
		return opVal{}, fmt.Errorf("%s: cannot follow the call of %s.%s that builds the operation", ix.pos(x.Pos()), pkg, name)
	}
	ret, at := returned(fn.decl)
	if ret == nil {
		return opVal{}, fmt.Errorf("%s: %s returns no single value", ix.pos(x.Pos()), name)
	}
	return ix.op(ret, calleeScope(fn, x, sc).with(at))
}

// closureOp reads the operation a call of a local function value builds:
// a function literal assigned to the local once, before the call, with
// one return statement of one value, read with its parameters bound to
// the call's arguments (Arcane's SCIM operations, built by a local
// protocol(operationID, method, path, summary, status) closure). Every
// other local function value is refused: one assigned twice (which one
// runs depends on the path taken), one that is no function literal (a
// value a call returns), a variadic one, and one that returns in more
// than one place (which return runs depends on its arguments).
func (ix *index) closureOp(id *ast.Ident, call *ast.CallExpr, sc *scope) (opVal, error) {
	where := ix.pos(call.Pos())
	if n := len(sc.locals[id.Name]); n != 1 {
		return opVal{}, fmt.Errorf("%s: cannot follow the call of the local %s that builds the operation: it is assigned %d times", where, id.Name, n)
	}
	a, before := sc.local(id.Name)
	var lit *ast.FuncLit
	if before {
		lit, _ = ast.Unparen(a.rhs).(*ast.FuncLit)
	}
	if lit == nil {
		return opVal{}, fmt.Errorf("%s: cannot follow the call of the local %s that builds the operation: it holds no function literal assigned before the call", where, id.Name)
	}
	ret, n := litReturn(lit)
	switch {
	case n != 1:
		return opVal{}, fmt.Errorf("%s: cannot follow the call of the local %s that builds the operation: its function literal returns in %d places", where, id.Name, n)
	case ret == nil:
		return opVal{}, fmt.Errorf("%s: cannot follow the call of the local %s that builds the operation: its function literal returns no single value", where, id.Name)
	}
	if shared := sharedLocal(lit, sc); shared != "" {
		return opVal{}, fmt.Errorf("%s: cannot follow the call of the local %s that builds the operation: its function literal assigns %s, which is assigned outside it too", where, id.Name, shared)
	}
	c, err := closureScope(lit, call, sc)
	if err != nil {
		return opVal{}, fmt.Errorf("%s: cannot follow the call of the local %s that builds the operation: %w", where, id.Name, err)
	}
	return ix.op(ret, c)
}

// litReturn is the result of a function literal's return statement (not
// those of function literals inside it) when it has one of one value, and
// how many return statements there are.
func litReturn(lit *ast.FuncLit) (out ast.Expr, n int) {
	ast.Inspect(lit.Body, func(node ast.Node) bool {
		if _, isLit := node.(*ast.FuncLit); isLit {
			return false
		}
		if r, ok := node.(*ast.ReturnStmt); ok {
			n++
			out = nil
			if len(r.Results) == 1 {
				out = r.Results[0]
			}
		}
		return true
	})
	return out, n
}

// sharedLocal is a name the function literal assigns (or assigns a field
// of) that the enclosing function also assigns, or assigns a field of,
// outside it; "" if none: a scope knows a function's locals and field
// assignments by name, so its body would read the other assignment where
// it comes later.
func sharedLocal(lit *ast.FuncLit, sc *scope) string {
	inside := func(p token.Pos) bool { return holds(lit, p) }
	outside := func(p token.Pos) bool { return !inside(p) }
	var names []string
	for name := range sc.locals {
		names = append(names, name)
	}
	for name := range sc.fields {
		if _, isLocal := sc.locals[name]; !isLocal {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	for _, name := range names {
		at := sc.assignedAt(name)
		if slices.ContainsFunc(at, inside) && slices.ContainsFunc(at, outside) {
			return name
		}
	}
	return ""
}

// assignedAt is where the function assigns the local name or a field of it.
func (sc *scope) assignedAt(name string) []token.Pos {
	var at []token.Pos
	for _, a := range sc.locals[name] {
		at = append(at, a.pos)
	}
	for _, f := range sc.fields[name] {
		at = append(at, f.pos)
	}
	return at
}

// closureScope is the scope a function literal's body is read in when
// call calls it: the enclosing function's (whose locals and function
// literal parameters it already holds), read where the call is (a
// variable the literal captures has the value it holds then), with the
// literal's parameters bound to the call's arguments. A range variable
// the call's scope binds to an element (expand) is read as the element
// only where the literal's body reads that variable (scope.inRange): not
// in a literal written outside the range, nor under a parameter or a
// local of the literal's that hides it.
func closureScope(lit *ast.FuncLit, call *ast.CallExpr, sc *scope) (*scope, error) {
	var names []string
	for _, f := range lit.Type.Params.List {
		if _, variadic := f.Type.(*ast.Ellipsis); variadic {
			return nil, errors.New("its function literal is variadic")
		}
		if len(f.Names) == 0 {
			names = append(names, "_")
		}
		for _, nm := range f.Names {
			names = append(names, nm.Name)
		}
	}
	if len(names) != len(call.Args) {
		return nil, fmt.Errorf("%d arguments for %d parameters", len(call.Args), len(names))
	}
	c := *sc
	c.depth++
	c.params = map[string]*binding{}
	maps.Copy(c.params, sc.params)
	for i, name := range names {
		if name != "_" {
			c.params[name] = &binding{expr: call.Args[i], sc: sc}
		}
	}
	return &c, nil
}

// opLiteral reads a huma.Operation literal's keyed fields.
func (ix *index) opLiteral(x *ast.CompositeLit, sc *scope) (opVal, error) {
	if typeName(x.Type) != "Operation" {
		return opVal{}, fmt.Errorf("%s: %s is not a huma.Operation literal", ix.pos(x.Pos()), exprText(ix.fset, x.Type))
	}
	var op opVal
	for _, el := range x.Elts {
		kv, ok := el.(*ast.KeyValueExpr)
		if !ok {
			continue
		}
		if key, isIdent := kv.Key.(*ast.Ident); isIdent {
			ix.setField(&op, key.Name, kv.Value, sc)
		}
	}
	return op, nil
}

// opIdent reads an operation a parameter is bound to, or a local holds,
// with the field assignments made to it in this function before sc.at: a
// helper that takes an operation and returns it with a middleware added
// adds that middleware.
func (ix *index) opIdent(x *ast.Ident, sc *scope) (opVal, error) {
	if b, isParam := sc.params[x.Name]; isParam {
		if b == nil {
			return opVal{}, errUnbound
		}
		op, err := ix.op(b.expr, deeper(b.sc))
		if err != nil {
			return op, err
		}
		// A parameter is bound only in a callee's scope, read at its
		// return statement (calleeScope(...).with(at)), so sc.at is set.
		for _, fa := range sc.fields[x.Name] {
			if fa.pos < sc.at {
				ix.setField(&op, fa.field, fa.rhs, deeper(sc.with(fa.pos)))
			}
		}
		return op, nil
	}
	a, ok := sc.local(x.Name)
	if !ok {
		return opVal{}, fmt.Errorf("%s: %s is not a local operation", ix.pos(x.Pos()), x.Name)
	}
	op, err := ix.op(a.rhs, deeper(sc.with(a.pos)))
	if err != nil {
		return op, err
	}
	for _, fa := range sc.fields[x.Name] {
		if fa.pos > a.pos && (fa.pos < sc.at || sc.at == token.NoPos) {
			ix.setField(&op, fa.field, fa.rhs, deeper(sc.with(fa.pos)))
		}
	}
	return op, nil
}

func (ix *index) setField(op *opVal, field string, v ast.Expr, sc *scope) {
	switch field {
	case "OperationID":
		op.id, op.idOK = ix.str(v, sc)
	case "Method":
		op.method, op.methOK = ix.str(v, sc)
	case "Path":
		op.path, op.pthOK = ix.str(v, sc)
	case "Hidden":
		var known bool
		if op.hidden, known = ix.boolean(v, sc); !known {
			op.hiddenErr = fmt.Errorf("cannot resolve its Hidden (%s)", exprText(ix.fset, v))
		} else {
			op.hiddenErr = nil
		}
	case "Security":
		op.securitySet, op.security = true, ix.security(v, sc)
	case "Middlewares":
		op.mws = ix.mws(v, sc)
	case "Metadata":
		op.conditions, op.condErr = ix.metadataConditions(v, sc)
	}
}

// metaConditions is the value of authz.MetaPermissionConditions, the
// Metadata key of an operation's declared conditional permissions.
const metaConditions = "arcane:permissionConditions"

// metadataConditions reads the conditional permissions of an operation's
// Metadata: the value of its authz.MetaPermissionConditions key. A
// Metadata the scan cannot read as a literal map, or a key it cannot
// resolve, is refused: it could hold that key.
func (ix *index) metadataConditions(v ast.Expr, sc *scope) ([]Condition, error) {
	lit, lsc := ix.compositeOf(v, sc)
	if lit == nil {
		return nil, fmt.Errorf("cannot read the Metadata %s", exprText(ix.fset, v))
	}
	var out []Condition
	for _, el := range lit.Elts {
		kv, ok := el.(*ast.KeyValueExpr)
		if !ok {
			return nil, errors.New("a Metadata element that is no key: value pair")
		}
		key, exact := ix.str(kv.Key, lsc)
		if !exact {
			return nil, fmt.Errorf("cannot resolve the Metadata key %s", key)
		}
		if key != metaConditions {
			continue
		}
		conds, err := ix.conditions(kv.Value, lsc)
		if err != nil {
			return nil, err
		}
		out = append(out, conds...)
	}
	return out, nil
}

// condition reads one authz.PermissionCondition literal, keyed, with its
// place, field and permission.
func (ix *index) condition(cl *ast.CompositeLit, sc *scope) (Condition, error) {
	var c Condition
	for _, f := range cl.Elts {
		kv, isKV := f.(*ast.KeyValueExpr)
		var key *ast.Ident
		isIdent := false
		if isKV {
			key, isIdent = kv.Key.(*ast.Ident)
		}
		if !isIdent {
			return c, fmt.Errorf("a conditional permission with an unkeyed field: %s", exprText(ix.fset, cl))
		}
		s, exact := ix.str(kv.Value, sc)
		if !exact {
			return c, fmt.Errorf("cannot resolve the %s of a conditional permission (%s)", key.Name, s)
		}
		switch key.Name {
		case "In":
			c.In = s
		case "Field":
			c.Field = s
		case "Value":
			c.Value = s
		case "Permission":
			c.Permission = s
		}
	}
	if c.In == "" || c.Field == "" || c.Permission == "" {
		return c, fmt.Errorf("a conditional permission without its place, field or permission: %s", exprText(ix.fset, cl))
	}
	return c, nil
}

// conditions reads an expression of type authz.PermissionConditions: a
// literal of PermissionCondition literals, what a local, a parameter or a
// package-level variable holds, or a slices.Concat of those.
func (ix *index) conditions(e ast.Expr, sc *scope) ([]Condition, error) {
	if sc.depth > maxDepth {
		return nil, errors.New("conditional permissions nested too deep")
	}
	if call, isCall := e.(*ast.CallExpr); isCall {
		if pkg, name := callee(call.Fun, sc); pkg != "slices" || name != "Concat" {
			return nil, fmt.Errorf("cannot read the conditional permissions %s", exprText(ix.fset, e))
		}
		var out []Condition
		for _, a := range call.Args {
			c, err := ix.conditions(a, deeper(sc))
			if err != nil {
				return nil, err
			}
			out = append(out, c...)
		}
		return out, nil
	}
	lit, lsc := ix.compositeOf(e, sc)
	if lit == nil {
		return nil, fmt.Errorf("cannot read the conditional permissions %s", exprText(ix.fset, e))
	}
	out := make([]Condition, 0, len(lit.Elts))
	for _, el := range lit.Elts {
		cl, ok := el.(*ast.CompositeLit)
		if !ok {
			return nil, fmt.Errorf("a conditional permission that is no literal: %s", exprText(ix.fset, el))
		}
		c, err := ix.condition(cl, lsc)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}

// security is a Huma operation's security requirement: its alternatives,
// each the scheme names it asks for together (an empty alternative lets
// anyone in).
type security [][]string

// The credentials Arcane's authentication accepts, as arcane-mcp sends
// them: a user API key or an environment access token in X-API-Key, or a
// logged-in session as a Bearer token.
const (
	CredentialAPIKey           = "api_key"
	CredentialEnvironmentToken = "environment_token"
	CredentialSession          = "session"
)

// AllCredentials are the three, sorted: what Arcane's Echo authentication
// middleware and a requirement of both schemes accept.
var AllCredentials = []string{CredentialAPIKey, CredentialEnvironmentToken, CredentialSession}

// credentials are the credentials a requirement accepts, as Arcane's
// middleware reads it (backend/internal/auth/handler.go,
// parseSecurityRequirements): no alternative, or an empty one, is public
// (nil); BearerAuth takes a session, ApiKeyAuth a user API key or an
// environment access token. A scheme Arcane does not define is refused.
func (sec security) credentials() ([]string, error) {
	set := map[string]bool{}
	for _, alt := range sec {
		if len(alt) == 0 {
			return nil, nil
		}
		for _, scheme := range alt {
			switch scheme {
			case "BearerAuth":
				set[CredentialSession] = true
			case "ApiKeyAuth":
				set[CredentialAPIKey], set[CredentialEnvironmentToken] = true, true
			default:
				return nil, fmt.Errorf("security scheme %q, which Arcane's authentication does not read", scheme)
			}
		}
	}
	return sortedKeys(set), nil
}

// security reads an expression of type []map[string][]string: a literal of
// map literals keyed by scheme names, or what a local, a parameter, a
// package-level variable or a called function holds. nil when it cannot.
func (ix *index) security(e ast.Expr, sc *scope) *security {
	if sc.depth > maxDepth {
		return nil
	}
	switch x := e.(type) {
	case *ast.CompositeLit:
		return ix.securityLiteral(x, sc)
	case *ast.Ident:
		if b, isParam := sc.params[x.Name]; isParam && b != nil {
			return ix.security(b.expr, deeper(b.sc))
		}
		if a, ok := sc.local(x.Name); ok {
			return ix.security(a.rhs, deeper(sc.with(a.pos)))
		}
		if ref, ok := ix.consts[sc.file.pkg+"."+x.Name]; ok {
			return ix.security(ref.expr, deeper(&scope{file: ref.file}))
		}
	case *ast.CallExpr:
		pkg, name := callee(x.Fun, sc)
		if fn, ok := ix.funcDecl(pkg, name); ok {
			if ret, at := returned(fn.decl); ret != nil {
				return ix.security(ret, calleeScope(fn, x, sc).with(at))
			}
		}
	}
	return nil
}

func (ix *index) securityLiteral(x *ast.CompositeLit, sc *scope) *security {
	sec := security{}
	for _, el := range x.Elts {
		alt, ok := el.(*ast.CompositeLit)
		if !ok {
			return nil
		}
		names := []string{}
		for _, kv := range alt.Elts {
			pair, isPair := kv.(*ast.KeyValueExpr)
			if !isPair {
				return nil
			}
			name, exact := ix.str(pair.Key, sc)
			if !exact {
				return nil
			}
			names = append(names, name)
		}
		sec = append(sec, names)
	}
	return &sec
}

// mws evaluates an expression of type huma.Middlewares.
func (ix *index) mws(e ast.Expr, sc *scope) []mw {
	if sc.depth > maxDepth {
		return []mw{{other: "nested too deep"}}
	}
	switch x := e.(type) {
	case *ast.CompositeLit:
		var out []mw
		for _, el := range x.Elts {
			out = append(out, ix.mws(el, sc)...)
		}
		return out
	case *ast.CallExpr:
		return ix.mwsCall(x, sc)
	case *ast.Ident:
		return ix.mwsIdent(x, sc)
	case *ast.SelectorExpr:
		if id, ok := x.X.(*ast.Ident); ok && x.Sel.Name == "Middlewares" {
			if op, err := ix.op(id, sc); err == nil {
				return op.mws
			}
		}
		return []mw{{other: exprText(ix.fset, x)}}
	case *ast.FuncLit:
		return []mw{{other: "inline middleware at " + ix.source(sc.file, x.Pos())}}
	}
	return []mw{{other: exprText(ix.fset, e)}}
}

// mwsIdent evaluates the middlewares a name holds: none for nil, those of
// the argument a parameter is bound to, or of what a local was last
// assigned. A name the scan cannot follow is a middleware it does not know.
func (ix *index) mwsIdent(x *ast.Ident, sc *scope) []mw {
	if x.Name == "nil" {
		return nil
	}
	if b, isParam := sc.params[x.Name]; isParam {
		if b == nil {
			return []mw{{other: x.Name}}
		}
		return ix.mws(b.expr, deeper(b.sc))
	}
	if a, ok := sc.local(x.Name); ok {
		return ix.mws(a.rhs, deeper(sc.with(a.pos)))
	}
	return []mw{{other: x.Name}}
}

// mwsCall evaluates a call among an operation's middlewares: an append of
// middlewares, or one of the authorization middlewares the scan knows.
func (ix *index) mwsCall(x *ast.CallExpr, sc *scope) []mw {
	pkg, name := callee(x.Fun, sc)
	switch {
	case name == "append" && pkg == sc.file.pkg && len(x.Args) > 0:
		out := ix.mws(x.Args[0], sc)
		for _, a := range x.Args[1:] {
			out = append(out, ix.mws(a, sc)...)
		}
		return out
	case name == "RequirePermission" && len(x.Args) >= 2:
		return []mw{ix.permMW(x.Args[1], sc)}
	case name == "RequireGlobalAdmin":
		return []mw{{admin: true}}
	case name == "RequireSudo":
		return []mw{{sudo: true}}
	}
	return []mw{{other: name}}
}
