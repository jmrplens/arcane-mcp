// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package arcanescan

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"slices"
	"strconv"
	"strings"
)

// A checking helper used as a value is followed where the scan can read
// it (funcvalues.go): into a local of the function (through other locals,
// parentheses and conversions to a function type), into a struct field (a
// keyed field of a literal of a backend struct, or an assignment to a
// field), or into a call argument whose parameter, in every declaration
// the call may resolve to, is of a helper's signature. A value that can
// hold such a helper and goes anywhere else would hide its checks: a
// method that returns it (h.checker()(ctx, ...)), a map or slice element
// (m["x"](ctx, ...)), a package-level variable, a parameter of another
// type (any, a type parameter), a pointer, a channel, a method expression
// (whose receiver shifts the parameters the scan reads). escapeErrors
// refuses those uses instead of reading past them, so the scan cannot be
// bypassed silently. A
// check itself (a PermissionSet method, a require...Internal helper, a
// pkg/authz function taking a *PermissionSet) is never followed as a
// value: it is refused anywhere but in a call.

// helperSignatures are the signatures of the checking helpers used as
// values.
func (ix *index) helperSignatures() map[string]bool {
	out := map[string]bool{}
	for _, v := range ix.helperValues() {
		if len(ix.helpers[v.key]) > 0 {
			out[v.sig] = true
		}
	}
	return out
}

// helperCapable reports an expression whose value can be a checking
// helper: the helper named as a value, a function-typed field or parameter
// of a helper's signature, or a local assigned one of those anywhere in
// the function (followed through other locals, parentheses and
// conversions).
func (ix *index) helperCapable(e ast.Expr, sc *scope, sigs map[string]bool) bool {
	return ix.capable(e, sc, sigs, map[string]bool{})
}

func (ix *index) capable(e ast.Expr, sc *scope, sigs, seen map[string]bool) bool {
	switch x := e.(type) {
	case *ast.ParenExpr:
		return ix.capable(x.X, sc, sigs, seen)
	case *ast.CallExpr:
		if arg, isConv := ix.conversion(x, sc); isConv {
			return ix.capable(arg, sc, sigs, seen)
		}
	case *ast.SelectorExpr:
		return ix.selectorCapable(x, sc, sigs)
	case *ast.Ident:
		return ix.identCapable(x, sc, sigs, seen)
	}
	return false
}

// selectorCapable reports a selector whose value can be a checking helper:
// the helper itself, or a field of a helper's signature, even one named like
// a method (valueCallSignatures reads its calls the same way); a function or
// variable of an import is no field.
func (ix *index) selectorCapable(x *ast.SelectorExpr, sc *scope, sigs map[string]bool) bool {
	key := ix.helperCallKey(&ast.CallExpr{Fun: x}, sc)
	if len(ix.helpers[key]) > 0 {
		return true
	}
	return !ix.importQualified(x, sc) && anySignature(ix.funcFieldSignatures()[x.Sel.Name], sigs)
}

// identCapable reports a name whose value can be a checking helper: a
// parameter of a helper's signature, a local assigned such a value (seen
// stops a cycle of locals), or a helper of the package.
func (ix *index) identCapable(x *ast.Ident, sc *scope, sigs, seen map[string]bool) bool {
	if t, isParam := sc.ptypes[x.Name]; isParam && anySignature(ix.typeSignatures(t), sigs) {
		return true
	}
	if !seen[x.Name] {
		seen[x.Name] = true
		for _, a := range sc.locals[x.Name] {
			if ix.capable(a.rhs, sc.with(a.pos), sigs, seen) {
				return true
			}
		}
	}
	if sc.isLocalName(x.Name) {
		return false
	}
	return len(ix.helpers[sc.file.pkg+"."+x.Name]) > 0
}

// importQualified reports a selector on an import (pkg.Name), not a field
// or a method.
func (ix *index) importQualified(x *ast.SelectorExpr, sc *scope) bool {
	qual := types.ExprString(x.X)
	_, isImport := sc.file.imports[qual]
	return isImport && !sc.isLocalName(qual)
}

func anySignature(list []string, sigs map[string]bool) bool {
	return slices.ContainsFunc(list, func(s string) bool { return sigs[s] })
}

// conversion reports a call that converts one value to a function type (a
// function type literal or a named function type of the backend), and that
// value.
func (ix *index) conversion(call *ast.CallExpr, sc *scope) (ast.Expr, bool) {
	if len(call.Args) != 1 {
		return nil, false
	}
	switch f := call.Fun.(type) {
	case *ast.FuncType:
		return call.Args[0], true
	case *ast.Ident:
		if sc.isLocalName(f.Name) || len(ix.funcs[sc.file.pkg+"."+f.Name]) > 0 {
			return nil, false
		}
		return call.Args[0], len(ix.namedFuncTypes()[f.Name]) > 0
	case *ast.SelectorExpr:
		ip, isImport := sc.file.imports[types.ExprString(f.X)]
		if !isImport || sc.isLocalName(types.ExprString(f.X)) || len(ix.funcs[ip+"."+f.Sel.Name]) > 0 {
			return nil, false
		}
		return call.Args[0], len(ix.namedFuncTypes()[f.Sel.Name]) > 0
	}
	return nil, false
}

// escapeErrors refuses each use of a value that can hold a checking helper
// in a place the scan does not follow, and each check used as a value.
func (ix *index) escapeErrors() []error {
	sigs := ix.helperSignatures()
	var errs []error
	for _, pf := range ix.files {
		if !strings.HasPrefix(pf.rel, "backend/") {
			continue
		}
		errs = append(errs, ix.dotImports(pf)...)
		for _, d := range pf.f.Decls {
			if root, sc := declScope(pf, d); root != nil {
				errs = append(errs, ix.escapesIn(pf, d, root, sc, sigs)...)
			}
		}
	}
	return errs
}

// dotImports refuses the dot imports of the backend's packages in pf: one
// puts another package's names in this one, and the scan resolves a bare
// name to the caller's package.
func (ix *index) dotImports(pf *pkgFile) []error {
	var errs []error
	for _, im := range pf.f.Imports {
		if ip, _ := strconv.Unquote(im.Path.Value); im.Name != nil && im.Name.Name == "." && strings.HasPrefix(ip, ix.backendModule+"/") {
			errs = append(errs, fmt.Errorf("arcanescan: %s: %s is dot-imported, and the scan resolves a bare name to the file's own package: a check named through it would be hidden", ix.source(pf, im.Pos()), ip))
		}
	}
	return errs
}

// declScope is what a declaration of pf holds to look at, and the scope its
// names are read in: a function's body, or a whole package-level
// declaration (its variables' values, and the function literals among
// them). The node is nil for a function without a body.
func declScope(pf *pkgFile, d ast.Decl) (ast.Node, *scope) {
	if fn, isFunc := d.(*ast.FuncDecl); isFunc {
		if fn.Body == nil {
			return nil, nil
		}
		return fn.Body, newScope(pf, funcName(fn), fn.Type.Params.List, fn.Body)
	}
	sc := newScope(pf, "", nil, nil)
	ast.Inspect(d, func(n ast.Node) bool {
		sc.record(n)
		return true
	})
	return d, sc
}

// escapesIn walks root (fn's body, or a package-level declaration, then fn
// itself) and refuses the helper-capable expressions whose use
// escapeContext does not accept, and the checks used as values.
func (ix *index) escapesIn(pf *pkgFile, fn, root ast.Node, sc *scope, sigs map[string]bool) []error {
	var errs []error
	var stack []ast.Node
	ast.Inspect(root, func(n ast.Node) bool {
		if n == nil {
			stack = stack[:len(stack)-1]
			return true
		}
		stack = append(stack, n)
		var e ast.Expr
		switch x := n.(type) {
		case *ast.Ident:
			e = x
		case *ast.SelectorExpr:
			e = x
		default:
			return true
		}
		found, isCheck := ix.escapesAt(pf, fn, stack, e, sc.with(e.Pos()), sigs)
		errs = append(errs, found...)
		// The parts of a selector read as a whole are no value of their own.
		if _, isSel := e.(*ast.SelectorExpr); isSel && isCheck {
			stack = stack[:len(stack)-1]
			return false
		}
		return true
	})
	return errs
}

// escapesAt refuses what is wrong with the use of e, the innermost node of
// stack, and reports whether e is a check or can hold a checking helper: a
// function of a file without sites that would run a helper it is given, a
// check used as a value, and a helper-capable expression whose use
// escapeContext does not accept.
func (ix *index) escapesAt(pf *pkgFile, fn ast.Node, stack []ast.Node, e ast.Expr, at *scope, sigs map[string]bool) (errs []error, isCheck bool) {
	called := calledAt(stack)
	if !called && ix.outsideRunner(e, at, sigs) {
		errs = append(errs, fmt.Errorf("arcanescan: %s: %s takes a checking helper's signature and is declared where the scan looks for no check (pkg/authz, a module beside the backend): used as a value, a helper it is given would be hidden", ix.source(pf, e.Pos()), exprText(ix.fset, e)))
	}
	switch {
	case ix.isCheckValue(e, at):
		if !called {
			errs = append(errs, fmt.Errorf("arcanescan: %s: the permission check %s is used as a value, where the scan cannot follow it: its checks would be hidden", ix.source(pf, e.Pos()), exprText(ix.fset, e)))
		}
	case ix.helperCapable(e, at, sigs):
		why := ix.escapeContext(stack, at, sigs, fn)
		if ix.isMethodExpr(e, at) {
			why = "it is a method expression (its receiver shifts the parameters the scan reads)"
		}
		if why != "" {
			errs = append(errs, fmt.Errorf("arcanescan: %s: %s can hold a checking helper, and %s, where the scan cannot follow it: its checks would be hidden", ix.source(pf, e.Pos()), exprText(ix.fset, e), why))
		}
	default:
		return errs, false
	}
	return errs, true
}

// climb is the innermost node of stack seen through what keeps its value
// (parentheses, a conversion to a function type), and the index of the
// node that uses it. The root of a walk is never an expression, so there
// is always one.
func (ix *index) climb(stack []ast.Node, sc *scope) (n ast.Expr, i int) {
	n, _ = stack[len(stack)-1].(ast.Expr)
	for i = len(stack) - 2; ; i-- {
		switch p := stack[i].(type) {
		case *ast.ParenExpr:
			n = p
		case *ast.CallExpr:
			if _, isConv := ix.conversion(p, sc); !isConv {
				return n, i
			}
			// The function of a conversion is a type, never a helper:
			// n is its value.
			n = p
		default:
			return n, i
		}
	}
}

// escapeContext is "" when the innermost node of stack, a helper-capable
// expression, is used where the scan follows it, else what the use is.
func (ix *index) escapeContext(stack []ast.Node, sc *scope, sigs map[string]bool, fn ast.Node) string {
	n, i := ix.climb(stack, sc)
	switch p := stack[i].(type) {
	case *ast.CallExpr:
		if p.Fun == n {
			return ""
		}
		return ix.argContext(p, slices.Index(p.Args, n), sc, sigs)
	case *ast.AssignStmt:
		return ix.assignContext(p, n, sc, sigs, fn)
	case *ast.ValueSpec:
		// i == 1: the spec of a package-level declaration (a function's
		// sits under a DeclStmt).
		if i == 1 && slices.Contains(p.Values, n) {
			return "it is the value of a package-level variable"
		}
		return ""
	case *ast.Field, *ast.BinaryExpr:
		// A parameter's name, a comparison (check != nil).
		return ""
	case *ast.KeyValueExpr:
		if p.Key == n {
			// A field's name ({check: check}).
			return ""
		}
		return ix.elementContext(stack, i-1, p.Key, sc, sigs)
	case *ast.CompositeLit:
		return ix.elementContext(stack, i, nil, sc, sigs)
	case *ast.ReturnStmt:
		return "it is returned"
	case *ast.SelectorExpr:
		return "a method of its type is called on it"
	case *ast.UnaryExpr:
		return "its address is taken"
	case *ast.SendStmt:
		return "it is sent on a channel"
	case *ast.RangeStmt:
		if p.X != n {
			// A range variable, given an element of what is ranged over
			// (a value of its own, looked at where that is built).
			return ""
		}
	}
	return fmt.Sprintf("it is used in a %T", stack[i])
}

// argContext: an argument is followed when every declaration the call may
// resolve to takes it through a parameter of a helper's signature (which
// the scan then reads in the callee).
func (ix *index) argContext(call *ast.CallExpr, j int, sc *scope, sigs map[string]bool) string {
	if id, isIdent := call.Fun.(*ast.Ident); isIdent && id.Name == "append" {
		return "it is appended to a slice"
	}
	fts := ix.calleeTypes(call.Fun, sc)
	ok := len(fts) > 0
	for _, ft := range fts {
		pt := paramType(ft, j)
		if _, isVariadic := pt.(*ast.Ellipsis); isVariadic {
			return fmt.Sprintf("it is passed to %s through a variadic parameter (a slice there, whose elements the scan does not follow)", truncate(exprText(ix.fset, call.Fun), 60))
		}
		if pt == nil || !anySignature(ix.typeSignatures(pt), sigs) {
			ok = false
		}
	}
	if ok {
		return ""
	}
	return fmt.Sprintf("it is passed to %s through a parameter not of a checking helper's signature", truncate(exprText(ix.fset, call.Fun), 60))
}

// calleeTypes are the function types a call's function may have: the
// declarations it resolves to (a function of the package or an import,
// every method of that name), every struct field of that name, a
// function-typed parameter, a function literal, or a local assigned one.
// One it cannot read makes the answer nil.
func (ix *index) calleeTypes(fun ast.Expr, sc *scope) []*ast.FuncType {
	switch f := fun.(type) {
	case *ast.FuncLit:
		return []*ast.FuncType{f.Type}
	case *ast.Ident:
		return ix.identCalleeTypes(f, sc)
	case *ast.SelectorExpr:
		return ix.selectorCalleeTypes(f, sc)
	}
	return nil
}

// identCalleeTypes: a function of the package, or a parameter or local
// that holds one (every assignment a function literal).
func (ix *index) identCalleeTypes(f *ast.Ident, sc *scope) []*ast.FuncType {
	var out []*ast.FuncType
	if !sc.isLocalName(f.Name) {
		return declTypes(ix.funcs[sc.file.pkg+"."+f.Name])
	}
	out = append(out, ix.funcTypesOf(sc.ptypes[f.Name])...)
	for _, a := range sc.locals[f.Name] {
		lit, isLit := a.rhs.(*ast.FuncLit)
		if !isLit {
			return nil
		}
		out = append(out, lit.Type)
	}
	return out
}

// selectorCalleeTypes: a function of an import, else every method and
// every function-typed struct field of that name.
func (ix *index) selectorCalleeTypes(f *ast.SelectorExpr, sc *scope) []*ast.FuncType {
	if ix.importQualified(f, sc) {
		return declTypes(ix.funcs[sc.file.imports[types.ExprString(f.X)]+"."+f.Sel.Name])
	}
	if ix.outsideNames()[f.Sel.Name] {
		// A method or field of that name lies where no check is looked
		// for: the callee may be its body.
		return nil
	}
	var out []*ast.FuncType
	for _, m := range ix.methodsNamed(f.Sel.Name) {
		out = append(out, m.Type)
	}
	for _, t := range ix.fieldTypes()[f.Sel.Name] {
		fts := ix.funcTypesOf(t)
		if len(fts) == 0 {
			return nil
		}
		out = append(out, fts...)
	}
	return out
}

// outsideNames are the names of the methods and struct fields declared in
// a file whose checks are not sites (pkg/authz, a module beside the
// backend), computed once.
func (ix *index) outsideNames() map[string]bool {
	if ix.outside != nil {
		return ix.outside
	}
	ix.outside = map[string]bool{}
	for _, pf := range ix.files {
		if readsSites(pf) {
			continue
		}
		ast.Inspect(pf.f, func(n ast.Node) bool {
			for _, nm := range memberNames(n) {
				ix.outside[nm.Name] = true
			}
			return true
		})
	}
	return ix.outside
}

// memberNames are the names of the method, or of the struct's fields, that
// node n declares; none for any other node.
func memberNames(n ast.Node) []*ast.Ident {
	switch x := n.(type) {
	case *ast.FuncDecl:
		if x.Recv != nil {
			return []*ast.Ident{x.Name}
		}
	case *ast.StructType:
		var names []*ast.Ident
		for _, fl := range x.Fields.List {
			names = append(names, fl.Names...)
		}
		return names
	}
	return nil
}

// outsideRunner reports a function or method declared where no check is
// looked for (pkg/authz, a module beside the backend) that takes a
// parameter of a helper's signature, named here as a value: whatever
// holds it may be given a helper, and the call of the helper inside it
// would be no site.
func (ix *index) outsideRunner(e ast.Expr, sc *scope, sigs map[string]bool) bool {
	var refs []funcRef
	if id, isIdent := e.(*ast.Ident); isIdent {
		if sc.isLocalName(id.Name) {
			return false
		}
		refs = ix.funcs[sc.file.pkg+"."+id.Name]
	} else {
		// escapesIn passes an identifier or a selector.
		x, _ := e.(*ast.SelectorExpr)
		if ix.importQualified(x, sc) {
			refs = ix.funcs[sc.file.imports[types.ExprString(x.X)]+"."+x.Sel.Name]
		} else {
			refs = ix.methodRefs()[x.Sel.Name]
		}
	}
	for _, ref := range refs {
		if readsSites(ref.file) {
			continue
		}
		for _, fl := range ref.decl.Type.Params.List {
			if anySignature(ix.typeSignatures(fl.Type), sigs) {
				return true
			}
		}
	}
	return false
}

// methodRefs are the method declarations with their files, by name,
// computed once.
func (ix *index) methodRefs() map[string][]funcRef {
	if ix.methodFiles != nil {
		return ix.methodFiles
	}
	ix.methodFiles = map[string][]funcRef{}
	for _, refs := range ix.funcs {
		for _, ref := range refs {
			if ref.decl.Recv != nil {
				ix.methodFiles[ref.decl.Name.Name] = append(ix.methodFiles[ref.decl.Name.Name], ref)
			}
		}
	}
	return ix.methodFiles
}

// declTypes are the types of the declarations refs, nil when one is not in
// a file whose checks are sites (pkg/authz, a module beside the backend):
// a parameter there is never followed.
func declTypes(refs []funcRef) []*ast.FuncType {
	out := make([]*ast.FuncType, 0, len(refs))
	for _, ref := range refs {
		if !readsSites(ref.file) {
			return nil
		}
		out = append(out, ref.decl.Type)
	}
	return out
}

// funcTypesOf are the function types a declared type stands for: a
// function type, or every backend named function type of that name.
func (ix *index) funcTypesOf(t ast.Expr) []*ast.FuncType {
	switch x := t.(type) {
	case *ast.FuncType:
		return []*ast.FuncType{x}
	case *ast.Ident:
		return ix.namedFuncTypes()[x.Name]
	case *ast.SelectorExpr:
		return ix.namedFuncTypes()[x.Sel.Name]
	}
	return nil
}

// paramType is the type of parameter j of ft: the *ast.Ellipsis of a
// final variadic one for it and every argument after it (the callee sees
// a slice there, whose elements the scan does not follow), nil when ft
// has none.
func paramType(ft *ast.FuncType, j int) ast.Expr {
	i := 0
	var last ast.Expr
	for _, f := range ft.Params.List {
		for range max(len(f.Names), 1) {
			if i == j {
				return f.Type
			}
			i++
			last = f.Type
		}
	}
	if _, isVariadic := last.(*ast.Ellipsis); isVariadic {
		return last
	}
	return nil
}

// assignContext: an assignment to a local of the function (declared in
// it, or assigned with :=), to the blank identifier, or to a field whose
// every declaration is of a function type, one of them a helper's
// signature, is followed; one to a package-level variable, through an
// index or a pointer, is not.
func (ix *index) assignContext(as *ast.AssignStmt, n ast.Expr, sc *scope, sigs map[string]bool, fn ast.Node) string {
	j := slices.Index(as.Rhs, n)
	if j < 0 {
		// Assigned to (c = ...): what it is assigned is looked at itself.
		return ""
	}
	// A value of its own on the right has its own target on the left
	// (x, y = a, b); min keeps the index in range for code Go refuses.
	switch l := as.Lhs[min(j, len(as.Lhs)-1)].(type) {
	case *ast.Ident:
		if l.Name == "_" || as.Tok == token.DEFINE || declaredIn(fn, l.Name, l.Pos()) {
			return ""
		}
		return "it is assigned to the package-level variable " + l.Name
	case *ast.SelectorExpr:
		qual := types.ExprString(l.X)
		if _, isImport := sc.file.imports[qual]; isImport && !sc.isLocalName(qual) {
			return "it is assigned to the package-level variable " + exprText(ix.fset, l)
		}
		if ix.fieldFollowed(l.Sel.Name, sigs) {
			return ""
		}
		return "it is assigned to the field " + l.Sel.Name + ", not of a checking helper's signature"
	}
	return "it is stored through an index or a pointer"
}

// fieldFollowed reports a field name every struct field of which is of a
// function type, and at least one of a helper's signature: a call
// through it is read as a call of the helper.
func (ix *index) fieldFollowed(name string, sigs map[string]bool) bool {
	for _, t := range ix.fieldTypes()[name] {
		if len(ix.typeSignatures(t)) == 0 {
			return false
		}
	}
	return anySignature(ix.funcFieldSignatures()[name], sigs)
}

// elementContext: a value in the composite literal stack[k] (under key,
// nil for an unkeyed element) is followed only as a keyed field of a
// backend struct whose type is of a helper's signature.
func (ix *index) elementContext(stack []ast.Node, k int, key ast.Expr, sc *scope, sigs map[string]bool) string {
	t, declared := ix.litTypeIn(stack, k, sc.file)
	switch t := t.(type) {
	case *ast.StructType:
		if !readsSites(declared) {
			return "it is a field of a struct declared where the scan looks for no check (pkg/authz, a module beside the backend)"
		}
		name, isIdent := key.(*ast.Ident)
		if !isIdent {
			return "it is an unkeyed element of a struct literal"
		}
		for _, f := range t.Fields.List {
			for _, fn := range f.Names {
				if fn.Name == name.Name && anySignature(ix.typeSignatures(f.Type), sigs) {
					return ""
				}
			}
		}
		return "it is the field " + name.Name + " of a struct literal, not of a checking helper's signature"
	case *ast.MapType, *ast.ArrayType:
		return "it is an element of a map or slice"
	}
	return "it is an element of a composite literal whose type the scan does not resolve to a struct of the backend"
}

// litTypeIn is the underlying type of the composite literal stack[k] (its
// own, or for an elided one the element or key type of the literal
// holding it), resolved through the named types of every file read, with
// the file that declares it (that of the literal for a type written
// there); nil when the scan cannot tell.
func (ix *index) litTypeIn(stack []ast.Node, k int, pf *pkgFile) (ast.Expr, *pkgFile) {
	lit, _ := stack[k].(*ast.CompositeLit)
	if lit.Type != nil {
		return ix.underlying(lit.Type, pf, 0)
	}
	// An elided literal sits in another literal, as an element or as a
	// key or value of one.
	j := k - 1
	kv, inKV := stack[j].(*ast.KeyValueExpr)
	isKey := inKV && kv.Key == lit
	if inKV {
		j--
	}
	outer, opf := ix.litTypeIn(stack, j, pf)
	var elt ast.Expr
	switch o := outer.(type) {
	case *ast.ArrayType:
		elt = o.Elt
	case *ast.MapType:
		elt = o.Value
		if isKey {
			elt = o.Key
		}
	default:
		return nil, nil
	}
	if star, isPtr := elt.(*ast.StarExpr); isPtr {
		elt = star.X
	}
	return ix.underlying(elt, opf, 0)
}

// underlying resolves a type through the backend's named types (in the
// package of pf, or of an import), and returns the file it was declared
// in; a type it cannot resolve is nil.
func (ix *index) underlying(t ast.Expr, pf *pkgFile, depth int) (ast.Expr, *pkgFile) {
	if depth > maxDepth {
		return nil, nil
	}
	var key string
	switch x := t.(type) {
	case *ast.Ident:
		key = pf.pkg + "." + x.Name
	case *ast.SelectorExpr:
		key = pf.imports[types.ExprString(x.X)] + "." + x.Sel.Name
	default:
		return t, pf
	}
	d, found := ix.typeDecls()[key]
	if !found {
		return nil, nil
	}
	return ix.underlying(d.typ, d.file, depth+1)
}

type typeDecl struct {
	typ  ast.Expr
	file *pkgFile
}

// typeDecls are the package-level types of every file read, by pkg.Name,
// computed once.
func (ix *index) typeDecls() map[string]typeDecl {
	if ix.types != nil {
		return ix.types
	}
	ix.types = map[string]typeDecl{}
	for _, pf := range ix.files {
		for _, d := range pf.f.Decls {
			if gd, isGen := d.(*ast.GenDecl); isGen && gd.Tok == token.TYPE {
				for _, sp := range gd.Specs {
					ts, _ := sp.(*ast.TypeSpec) // the only spec of a type declaration
					ix.types[pf.pkg+"."+ts.Name.Name] = typeDecl{typ: ts.Type, file: pf}
				}
			}
		}
	}
	return ix.types
}

// fieldTypes are the declared types of the struct fields of every file
// read (the backend and the modules beside it, such as types/), by field
// name, computed once.
func (ix *index) fieldTypes() map[string][]ast.Expr {
	if ix.fieldDecls != nil {
		return ix.fieldDecls
	}
	ix.fieldDecls = map[string][]ast.Expr{}
	for _, pf := range ix.files {
		ast.Inspect(pf.f, func(n ast.Node) bool {
			if st, isStruct := n.(*ast.StructType); isStruct {
				for _, f := range st.Fields.List {
					for _, nm := range f.Names {
						ix.fieldDecls[nm.Name] = append(ix.fieldDecls[nm.Name], f.Type)
					}
				}
			}
			return true
		})
	}
	return ix.fieldDecls
}

// isMethodExpr reports a selector on a type ((*T).M, T.M, (*pkg.T).M): a
// method expression, whose first parameter is the receiver.
func (ix *index) isMethodExpr(e ast.Expr, sc *scope) bool {
	sel, isSel := e.(*ast.SelectorExpr)
	if !isSel {
		return false
	}
	x := ast.Unparen(sel.X)
	if star, isPtr := x.(*ast.StarExpr); isPtr {
		x = star.X
	}
	var key string
	switch t := x.(type) {
	case *ast.Ident:
		if sc.isLocalName(t.Name) {
			return false
		}
		key = sc.file.pkg + "." + t.Name
	case *ast.SelectorExpr:
		key = sc.file.imports[types.ExprString(t.X)] + "." + t.Sel.Name
	}
	_, isType := ix.typeDecls()[key]
	return isType
}

// isCheckValue reports a check named where it may be used as a value: a
// PermissionSet method a check calls (on a receiver that may be one), a
// require...Permission(s)Internal helper or a pkg/authz function taking a
// *PermissionSet. Without types a method and a struct field of one name
// cannot be told apart, so a name some struct also declares as a field
// (IsGlobalAdmin, a user's flag) is not one; nor is a selector on an
// import other than a pkg/authz function (authz.ForwardedPermissions is a
// type, and a require...Internal helper is never exported).
func (ix *index) isCheckValue(e ast.Expr, sc *scope) bool {
	call := &ast.CallExpr{Fun: e}
	if id, isIdent := e.(*ast.Ident); isIdent {
		return !sc.isLocalName(id.Name) && requireInternal.MatchString(id.Name)
	}
	sel, _ := e.(*ast.SelectorExpr)
	qual := types.ExprString(sel.X)
	if _, isImport := sc.file.imports[qual]; isImport && !sc.isLocalName(qual) {
		return ix.isAuthzHelper(call, sc)
	}
	return len(ix.fieldTypes()[sel.Sel.Name]) == 0 && ix.isSite(call, sc)
}

// calledAt reports the innermost node of stack as the function of a call
// (a parenthesized one is read without its parentheses: parseFile).
func calledAt(stack []ast.Node) bool {
	p, isCall := stack[len(stack)-2].(*ast.CallExpr)
	return isCall && p.Fun == stack[len(stack)-1]
}

// declaredIn reports name declared in fn's scope that holds pos: a
// parameter or result of fn or of one of its literals around pos, or a
// declaration (:=, var, range) of a block around pos, before it.
func declaredIn(fn ast.Node, name string, pos token.Pos) bool {
	d := &declSearch{name: name, pos: pos}
	ast.Inspect(fn, d.visit)
	return d.found
}

// declSearch is declaredIn's walk: the nodes above the one visited.
type declSearch struct {
	name  string
	pos   token.Pos
	stack []ast.Node
	found bool
}

func (d *declSearch) visit(n ast.Node) bool {
	if n == nil {
		d.stack = d.stack[:len(d.stack)-1]
		return true
	}
	d.stack = append(d.stack, n)
	k := len(d.stack)
	switch x := n.(type) {
	case *ast.FuncDecl:
		d.fields(x, x.Recv, x.Type.Params, x.Type.Results)
	case *ast.FuncLit:
		d.fields(x, x.Type.Params, x.Type.Results)
	case *ast.AssignStmt:
		if x.Tok == token.DEFINE {
			// Its scope is the statement list (or the if, for, switch
			// or case) that holds it.
			d.declares(d.stack[k-2], x.Pos(), x.Lhs...)
		}
	case *ast.RangeStmt:
		if x.Tok == token.DEFINE {
			d.declares(x, x.Pos(), x.Key, x.Value)
		}
	case *ast.ValueSpec:
		// FuncDecl > block > DeclStmt > GenDecl > ValueSpec at the
		// least; a package-level one (GenDecl > ValueSpec, at the root)
		// is no local.
		if k >= 5 {
			for _, nm := range x.Names {
				d.declares(d.stack[k-4], x.Pos(), nm)
			}
		}
	}
	return true
}

// declares notes a declaration of the name searched for among ids, made
// at at, whose scope is the node scope.
func (d *declSearch) declares(scope ast.Node, at token.Pos, ids ...ast.Expr) {
	for _, x := range ids {
		if id, isIdent := x.(*ast.Ident); isIdent && id.Name == d.name && at <= d.pos && d.pos < scope.End() {
			d.found = true
		}
	}
}

// fields notes the parameters and results of a function, whose scope is
// the function.
func (d *declSearch) fields(scope ast.Node, lists ...*ast.FieldList) {
	for _, fl := range lists {
		if fl == nil {
			continue
		}
		for _, f := range fl.List {
			for _, nm := range f.Names {
				d.declares(scope, scope.Pos(), nm)
			}
		}
	}
}
