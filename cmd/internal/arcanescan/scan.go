// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package arcanescan

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Classes of access a route declares, from the strongest requirement down.
const (
	ClassAgent         = "agent"         // RequireSudo: Arcane's agent token only
	ClassAdmin         = "admin"         // a global administrator
	ClassPermission    = "permission"    // one or more permissions
	ClassAuthenticated = "authenticated" // any signed-in caller, no route-level check
	ClassPublic        = "public"        // no authentication
)

// Kinds of route.
const (
	KindHuma = "huma"
	KindEcho = "echo"
)

// Auth is the authorization a route declares at its registration.
type Auth struct {
	// Public is an operation that opts out of authentication (Security: [])
	// or an Echo route with no authentication middleware.
	Public bool
	// SignedIn is an Echo route behind Arcane's AuthMiddleware without the
	// administrator requirement.
	SignedIn bool
	// Admin requires a global administrator.
	Admin bool
	// Sudo requires Arcane's agent token (RequireSudo).
	Sudo bool
	// Permissions are required together, sorted.
	Permissions []string
	// Other names the middlewares the scan does not know, sorted.
	Other []string
	// Credentials are the credentials Arcane's authentication accepts on
	// the route (CredentialAPIKey, CredentialEnvironmentToken,
	// CredentialSession), sorted; nil for a public route.
	Credentials []string
	// ActionParam is the query parameter whose value chooses the
	// permission (RegisterWithActionPermissions), "" otherwise.
	ActionParam string
	// ActionPermissions is the permission each value of ActionParam needs
	// (nil when no parameter chooses it).
	ActionPermissions map[string]string
	// Conditions are the permissions Arcane declares a request needs on
	// top of the route's when one of its values is set (the operation's
	// MetaPermissionConditions, an Echo table route's Conditions): what a
	// handler checks, declared at the registration. Arcane exports them
	// and its handlers enforce them, so each must be told by the action's
	// note.
	Conditions []Condition
}

// Condition is one declared conditional permission: Permission is needed
// when the request's Field, read In the query, path, body, message (a
// WebSocket message) or the stored resource, is Value.
type Condition struct {
	In, Field, Value, Permission string
}

// Class is the access class of a: agent, admin, permission, authenticated
// or public.
func (a Auth) Class() string {
	switch {
	case a.Sudo:
		return ClassAgent
	case a.Admin:
		return ClassAdmin
	case len(a.Permissions) > 0 || len(a.ActionPermissions) > 0:
		return ClassPermission
	case a.Public:
		return ClassPublic
	default:
		return ClassAuthenticated
	}
}

// Route is one registration.
type Route struct {
	Kind string
	// OperationID is the Huma operation's id, "" for an Echo route.
	OperationID string
	Method      string
	// Path is relative to /api, with {name} variables (Echo's :name
	// rewritten).
	Path   string
	Hidden bool
	Auth   Auth
	// Source is file:line of the registration call, relative to the
	// checkout, with forward slashes.
	Source string
	// inheritsSecurity: a Huma operation without a Security of its own,
	// whose credentials are the API's (huma.DefaultConfig's Security).
	inheritsSecurity bool
}

// Site is a place a handler or service checks a permission itself.
type Site struct {
	// Source is file:line, relative to the checkout.
	Source string
	// Func is the enclosing function ("Handler.Update", "requireX").
	Func string
	// Expr is the call, on one line.
	Expr string
}

// Result is what Scan found.
type Result struct {
	Routes []Route
	Sites  []Site
	// RoleConstants are the BuiltInRole* constants of pkg/authz, by name,
	// with their values: the built-in roles Arcane seeds.
	RoleConstants map[string]string
	// RoleLists are the permission lists the source writes in place for a
	// built-in role, by role id (roleLists).
	RoleLists map[string][]string
	// Lines is the number of lines of every Go file read, by its path
	// relative to the checkout: a citation of a place that is no site
	// (a note's reason for narrowing credentials) is held to it.
	Lines map[string]int
}

// Scan reads the checkout at root (the directory holding backend/).
func Scan(root string) (*Result, error) {
	ix, err := load(root)
	if err != nil {
		return nil, err
	}
	if ix.backendModule == "" {
		// Not a checkout of Arcane (or a path that is not one): nothing
		// was read, so there is no partial result to compare.
		return nil, fmt.Errorf("arcanescan: %s has no backend/go.mod", root)
	}
	res := &Result{RoleConstants: map[string]string{}, RoleLists: map[string][]string{}, Lines: map[string]int{}}
	var errs []error
	for _, pf := range ix.files {
		if !strings.HasPrefix(pf.rel, "backend/") {
			continue
		}
		res.Lines[pf.rel] = ix.fset.File(pf.f.Pos()).LineCount()
		routes, sites, scanErrs := ix.scanFile(pf)
		res.Routes = append(res.Routes, routes...)
		res.Sites = append(res.Sites, sites...)
		errs = append(errs, scanErrs...)
		lists, listErrs := ix.roleLists(pf)
		maps.Copy(res.RoleLists, lists)
		errs = append(errs, listErrs...)
	}
	if inheritErr := ix.inheritedCredentials(res.Routes); inheritErr != nil {
		errs = append(errs, inheritErr)
	}
	errs = append(errs, ix.escapeErrors()...)
	authzPkg := ix.backendModule + "/pkg/authz"
	for key := range ix.consts {
		pkg, name, _ := strings.CutLast(key, ".")
		if pkg == authzPkg && strings.HasPrefix(name, "BuiltInRole") {
			if v, ok := ix.constString(key); ok {
				res.RoleConstants[name] = v
			}
		}
	}
	sort.Slice(res.Routes, func(i, j int) bool {
		a, b := res.Routes[i], res.Routes[j]
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		if a.Method != b.Method {
			return a.Method < b.Method
		}
		return a.Source < b.Source
	})
	sort.Slice(res.Sites, func(i, j int) bool { return lessSource(res.Sites[i].Source, res.Sites[j].Source) })
	return res, errors.Join(errs...)
}

// lessSource orders file:line by file, then by line as a number.
func lessSource(a, b string) bool {
	fa, la, _ := strings.CutLast(a, ":")
	fb, lb, _ := strings.CutLast(b, ":")
	if fa != fb {
		return fa < fb
	}
	na, _ := strconv.Atoi(la)
	nb, _ := strconv.Atoi(lb)
	return na < nb
}

// --- the index ---

type pkgFile struct {
	f       *ast.File
	rel     string // slash path relative to the checkout
	pkg     string // import path
	imports map[string]string
}

type constRef struct {
	expr ast.Expr
	file *pkgFile
}

type funcRef struct {
	decl *ast.FuncDecl
	file *pkgFile
}

type index struct {
	fset          *token.FileSet
	files         []*pkgFile
	consts        map[string]constRef  // "pkg.Name"
	funcs         map[string][]funcRef // "pkg.Name", functions and methods
	structs       map[string][]string  // "pkg.Type" -> field names in order
	backendModule string
	// root is the checkout as walked (symbolic links resolved): positions
	// are cited relative to it.
	root       string
	evaluating map[string]bool
	// apiSecurity are the API's own Security assignments
	// (config.Security = ... on a huma.DefaultConfig), by source.
	apiSecurity map[string]*security
	// helpers are the checking helpers, by funcKey, with the parameters
	// that carry the permission they check (helperParams); methods are
	// the method declarations by name; callers are the calls of each
	// function, by pkg.Name (callSites). All three are built on first use.
	helpers map[string]map[int]bool
	methods map[string][]*ast.FuncDecl
	callers map[string][]callSite
	// values are the functions named as values (helperValues) and
	// funcFields the signatures of function-typed struct fields by name
	// (funcFieldSignatures), built on first use.
	values     []valueUse
	funcFields map[string][]string
	// namedFuncs are the backend's named function types (namedFuncTypes).
	namedFuncs map[string][]*ast.FuncType
	// types are the package-level types by pkg.Name (typeDecls) and
	// fieldDecls the declared types of struct fields by name (fieldTypes),
	// built on first use.
	types      map[string]typeDecl
	fieldDecls map[string][]ast.Expr
	// outside are the method and field names declared where no check
	// is looked for (outsideNames), methodFiles the methods with their
	// files (methodRefs), built on first use.
	outside     map[string]bool
	methodFiles map[string][]funcRef
}

const (
	humaPkg = "github.com/danielgtaylor/huma/v2"
	httpPkg = "net/http"
)

var skipDirs = map[string]bool{".git": true, "node_modules": true, "testdata": true, "vendor": true, "frontend": true}

func load(root string) (*index, error) {
	ix := &index{
		fset:        token.NewFileSet(),
		consts:      map[string]constRef{},
		funcs:       map[string][]funcRef{},
		structs:     map[string][]string{},
		evaluating:  map[string]bool{},
		apiSecurity: map[string]*security{},
	}
	// A checkout reached through a symbolic link is walked where it is:
	// WalkDir does not follow a link, not even the root.
	if resolved, linkErr := filepath.EvalSymlinks(root); linkErr == nil {
		root = resolved
	}
	ix.root = root
	modules, goFiles, err := walkCheckout(root)
	if err != nil {
		return nil, fmt.Errorf("arcanescan: %w", err)
	}
	ix.backendModule = modules["backend"]
	for _, rel := range goFiles {
		pkg, ok := importPath(modules, rel)
		if !ok {
			continue
		}
		pf, parseErr := ix.parseFile(root, rel, pkg)
		if parseErr != nil {
			return nil, parseErr
		}
		ix.files = append(ix.files, pf)
		ix.indexDecls(pf)
	}
	return ix, nil
}

// walkCheckout lists the checkout's modules (slash directory relative to
// root -> module path) and its Go files other than tests, sorted, skipping
// skipDirs.
func walkCheckout(root string) (modules map[string]string, goFiles []string, err error) {
	modules = map[string]string{}
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if p != root && skipDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		rel, relErr := filepath.Rel(root, p)
		if relErr != nil {
			return fmt.Errorf("%s: %w", p, relErr)
		}
		rel = filepath.ToSlash(rel)
		switch {
		case d.Name() == "go.mod":
			mod, modErr := modulePath(p)
			if modErr != nil {
				return modErr
			}
			modules[path.Dir(rel)] = mod
		case strings.HasSuffix(rel, ".go") && !strings.HasSuffix(rel, "_test.go"):
			goFiles = append(goFiles, rel)
		}
		return nil
	})
	if err != nil {
		return nil, nil, fmt.Errorf("walk %s: %w", root, err)
	}
	sort.Strings(goFiles)
	return modules, goFiles, nil
}

// parseFile parses the file at rel, of package pkg, with its imports by
// the name they are used under.
func (ix *index) parseFile(root, rel, pkg string) (*pkgFile, error) {
	f, err := parser.ParseFile(ix.fset, filepath.Join(root, filepath.FromSlash(rel)), nil, parser.SkipObjectResolution)
	if err != nil {
		return nil, fmt.Errorf("arcanescan: %w", err)
	}
	// A parenthesized function is read as the function it holds:
	// (ps.Allows)(perm, env) is the check ps.Allows(perm, env).
	ast.Inspect(f, func(n ast.Node) bool {
		if call, isCall := n.(*ast.CallExpr); isCall {
			call.Fun = ast.Unparen(call.Fun)
		}
		return true
	})
	pf := &pkgFile{f: f, rel: rel, pkg: pkg, imports: map[string]string{}}
	for _, im := range f.Imports {
		ip, _ := strconv.Unquote(im.Path.Value)
		name := path.Base(ip)
		if isMajorSuffix(name) {
			name = path.Base(path.Dir(ip))
		}
		if im.Name != nil {
			name = im.Name.Name
		}
		pf.imports[name] = ip
	}
	return pf, nil
}

func isMajorSuffix(s string) bool {
	if len(s) < 2 || s[0] != 'v' {
		return false
	}
	_, err := strconv.Atoi(s[1:])
	return err == nil
}

func modulePath(gomod string) (string, error) {
	data, err := os.ReadFile(filepath.Clean(gomod))
	if err != nil {
		return "", fmt.Errorf("arcanescan: %w", err)
	}
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(sc.Text()), "module "); ok {
			return strings.Trim(strings.TrimSpace(rest), `"`), nil
		}
	}
	return "", fmt.Errorf("arcanescan: %s declares no module", gomod)
}

// importPath is the import path of the file at rel, from the nearest
// go.mod above it.
func importPath(modules map[string]string, rel string) (string, bool) {
	dir := path.Dir(rel)
	for d := dir; ; d = path.Dir(d) {
		if mod, ok := modules[d]; ok {
			if d == dir {
				return mod, true
			}
			sub := strings.TrimPrefix(dir, d+"/")
			if d == "." {
				sub = dir
			}
			return mod + "/" + sub, true
		}
		if d == "." || d == "/" {
			return "", false
		}
	}
}

func (ix *index) indexDecls(pf *pkgFile) {
	for _, d := range pf.f.Decls {
		switch decl := d.(type) {
		case *ast.FuncDecl:
			key := pf.pkg + "." + decl.Name.Name
			ix.funcs[key] = append(ix.funcs[key], funcRef{decl: decl, file: pf})
		case *ast.GenDecl:
			for _, sp := range decl.Specs {
				ix.indexSpec(pf, sp)
			}
		}
	}
}

// indexSpec records a package-level constant or variable (a ValueSpec is
// only ever one of those) by its value, and a struct type by its field
// names.
func (ix *index) indexSpec(pf *pkgFile, sp ast.Spec) {
	switch spec := sp.(type) {
	case *ast.ValueSpec:
		for i, n := range spec.Names {
			if i < len(spec.Values) {
				ix.consts[pf.pkg+"."+n.Name] = constRef{expr: spec.Values[i], file: pf}
			}
		}
	case *ast.TypeSpec:
		st, ok := spec.Type.(*ast.StructType)
		if !ok {
			return
		}
		ix.structs[pf.pkg+"."+spec.Name.Name] = structFields(st)
	}
}

// structFields are the names of a struct's fields, in order: an embedded
// field by its type's name.
func structFields(st *ast.StructType) []string {
	var names []string
	for _, fld := range st.Fields.List {
		for _, n := range fld.Names {
			names = append(names, n.Name)
		}
		if len(fld.Names) == 0 {
			names = append(names, typeName(fld.Type))
		}
	}
	return names
}

func typeName(e ast.Expr) string {
	switch t := e.(type) {
	case *ast.Ident:
		return t.Name
	case *ast.StarExpr:
		return typeName(t.X)
	case *ast.SelectorExpr:
		return t.Sel.Name
	}
	return ""
}

// constString evaluates the package-level constant or variable key.
func (ix *index) constString(key string) (string, bool) {
	ref, ok := ix.consts[key]
	if !ok || ix.evaluating[key] {
		return "", false
	}
	ix.evaluating[key] = true
	defer delete(ix.evaluating, key)
	s, exact := ix.str(ref.expr, &scope{file: ref.file})
	return s, exact
}

// pos cites p as file:line relative to the checkout, with forward
// slashes, as every source the scan reports (the absolute path when the
// file is not under the checkout, which the walk never gives).
func (ix *index) pos(p token.Pos) string {
	position := ix.fset.Position(p)
	file := position.Filename
	if rel, err := filepath.Rel(ix.root, file); err == nil && !strings.HasPrefix(rel, "..") {
		file = rel
	}
	return fmt.Sprintf("%s:%d", filepath.ToSlash(file), position.Line)
}

// cite prefixes err with where, unless err already starts with it (an
// error raised at the same line as the registration that reports it).
func cite(where string, err error) error {
	if strings.HasPrefix(err.Error(), where+":") {
		return err
	}
	return fmt.Errorf("%s: %w", where, err)
}

func (ix *index) source(pf *pkgFile, p token.Pos) string {
	return fmt.Sprintf("%s:%d", pf.rel, ix.fset.Position(p).Line)
}

// --- scopes ---

type binding struct {
	expr ast.Expr
	sc   *scope
}

type assign struct {
	rhs ast.Expr
	pos token.Pos
}

type fieldAssign struct {
	field string
	rhs   ast.Expr
	pos   token.Pos
}

// multiAssign is one name of several assigned the results of one call
// (a, b := f()): the call, which result the name takes, and how many the
// call returns.
type multiAssign struct {
	call   *ast.CallExpr
	idx, n int
	pos    token.Pos
}

// scope is what a name means inside one function: its parameters (bound to
// a caller's arguments, or not), its local assignments and range variables.
type scope struct {
	file   *pkgFile
	fn     string
	params map[string]*binding // nil value: an unbound parameter
	// ptypes are the declared types of the parameters (of the function
	// and of its function literals), by name.
	ptypes map[string]ast.Expr
	locals map[string][]assign
	multis map[string][]multiAssign
	fields map[string][]fieldAssign
	uses   map[string][]assign // group.Use(mw) calls, by group variable
	ranges map[string]*ast.RangeStmt
	elems  map[string]map[string]binding // a range variable bound to one element
	// values are range variables bound to one element of a slice of
	// values that are no struct literals (a []string of methods), read
	// before any other meaning of the name where Go reads the range's
	// variable (inRange).
	values map[string]binding
	// boundBy is the range statement each elems and values binding comes
	// from (inRange).
	boundBy map[string]*ast.RangeStmt
	at      token.Pos // the position names are read at
	depth   int
	// elemSource is file:line of the slice element a range variable is
	// bound to (expand), "" otherwise.
	elemSource string
}

// inRange reports whether the name id spells is the range variable that
// expand bound to an element (it records the range in boundBy with every
// binding): id is in the range's body and no declaration there hides the
// variable at id (rangeBinding). Elsewhere (a local assigned before the
// range, a function literal written outside it or declaring its own
// variable of that name) the name is another variable.
func (sc *scope) inRange(id *ast.Ident) bool {
	rs := sc.boundBy[id.Name]
	if !holds(rs.Body, id.Pos()) {
		return false
	}
	shadow, _ := rangeBinding(rs.Body, id.Name, id.Pos())
	return !shadow
}

func (sc *scope) with(at token.Pos) *scope {
	c := *sc
	c.at = at
	return &c
}

func newScope(pf *pkgFile, name string, params []*ast.Field, body *ast.BlockStmt) *scope {
	sc := &scope{
		file:   pf,
		fn:     name,
		params: map[string]*binding{},
		ptypes: map[string]ast.Expr{},
		locals: map[string][]assign{},
		multis: map[string][]multiAssign{},
		fields: map[string][]fieldAssign{},
		uses:   map[string][]assign{},
		ranges: map[string]*ast.RangeStmt{},
		elems:  map[string]map[string]binding{},
	}
	for _, f := range params {
		for _, n := range f.Names {
			sc.params[n.Name] = nil
			sc.ptypes[n.Name] = f.Type
		}
	}
	if body == nil {
		return sc
	}
	ast.Inspect(body, func(n ast.Node) bool {
		sc.record(n)
		return true
	})
	return sc
}

// record notes what node n of a function's body binds: the parameters of a
// function literal, a local assignment or declaration, a field
// assignment, a range variable, a group's Use.
func (sc *scope) record(n ast.Node) {
	switch x := n.(type) {
	case *ast.FuncLit:
		sc.recordParams(x.Type.Params)
	case *ast.AssignStmt:
		sc.recordAssign(x)
	case *ast.ValueSpec:
		for i, nm := range x.Names {
			if i < len(x.Values) {
				sc.locals[nm.Name] = append(sc.locals[nm.Name], assign{rhs: x.Values[i], pos: x.Pos()})
			}
		}
	case *ast.RangeStmt:
		if id, ok := x.Value.(*ast.Ident); ok {
			sc.ranges[id.Name] = x
		}
		if id, ok := x.Key.(*ast.Ident); ok {
			sc.ranges[id.Name] = x
		}
	case *ast.CallExpr:
		sc.recordUse(x)
	}
}

// recordParams notes a function literal's parameters as unbound, but for a
// name that is a parameter already: the first declaration stands.
func (sc *scope) recordParams(params *ast.FieldList) {
	for _, f := range params.List {
		for _, nm := range f.Names {
			if _, ok := sc.params[nm.Name]; !ok {
				sc.params[nm.Name] = nil
				sc.ptypes[nm.Name] = f.Type
			}
		}
	}
}

// recordResults notes the names that x assigns the results of one call.
func (sc *scope) recordResults(x *ast.AssignStmt, call *ast.CallExpr) {
	for i, lhs := range x.Lhs {
		if id, ok := lhs.(*ast.Ident); ok && id.Name != "_" {
			sc.multis[id.Name] = append(sc.multis[id.Name], multiAssign{call: call, idx: i, n: len(x.Lhs), pos: x.Pos()})
		}
	}
}

// recordAssign binds each name (or field) assigned one value of its own;
// several names from one call (a, b := f()) are kept apart, as the results
// of that call (multis), which only a group's lookup follows.
func (sc *scope) recordAssign(x *ast.AssignStmt) {
	if call, isCall := x.Rhs[0].(*ast.CallExpr); isCall && len(x.Rhs) == 1 && len(x.Lhs) > 1 {
		sc.recordResults(x, call)
		return
	}
	if len(x.Lhs) != len(x.Rhs) {
		return
	}
	for i, lhs := range x.Lhs {
		rhs := x.Rhs[i]
		if x.Tok != token.ASSIGN && x.Tok != token.DEFINE {
			// x op= y is x = x op y, read with x's earlier value
			// (before, x += y read as x = y).
			rhs = &ast.BinaryExpr{X: lhs, OpPos: x.TokPos, Op: x.Tok - token.ADD_ASSIGN + token.ADD, Y: rhs}
		}
		switch l := lhs.(type) {
		case *ast.Ident:
			sc.locals[l.Name] = append(sc.locals[l.Name], assign{rhs: rhs, pos: x.Pos()})
		case *ast.SelectorExpr:
			if id, ok := l.X.(*ast.Ident); ok {
				sc.fields[id.Name] = append(sc.fields[id.Name], fieldAssign{field: l.Sel.Name, rhs: rhs, pos: x.Pos()})
			}
		}
	}
}

// recordUse notes the middlewares of a group's Use call.
func (sc *scope) recordUse(x *ast.CallExpr) {
	sel, ok := x.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Use" {
		return
	}
	id, isIdent := sel.X.(*ast.Ident)
	if !isIdent {
		return
	}
	for _, a := range x.Args {
		sc.uses[id.Name] = append(sc.uses[id.Name], assign{rhs: a, pos: x.Pos()})
	}
}

// multi is the last assignment to name, as one of several results of a
// call, before sc.at (a group's lookup, the one reader, always sets it).
func (sc *scope) multi(name string) (multiAssign, bool) {
	var best multiAssign
	found := false
	for _, m := range sc.multis[name] {
		if m.pos < sc.at {
			best, found = m, true
		}
	}
	return best, found
}

// local is the last assignment to name before sc.at.
func (sc *scope) local(name string) (assign, bool) {
	var best assign
	found := false
	for _, a := range sc.locals[name] {
		if a.pos < sc.at || sc.at == token.NoPos {
			best, found = a, true
		}
	}
	return best, found
}

const maxDepth = 12

// --- strings ---

// str evaluates e to a string. exact is false when a part could not be
// resolved: that part is written as {name}.
func (ix *index) str(e ast.Expr, sc *scope) (s string, exact bool) {
	if sc.depth > maxDepth {
		return "{?}", false
	}
	switch x := e.(type) {
	case *ast.BasicLit:
		if x.Kind == token.STRING {
			v, err := strconv.Unquote(x.Value)
			return v, err == nil
		}
		return x.Value, true
	case *ast.ParenExpr:
		return ix.str(x.X, sc)
	case *ast.BinaryExpr:
		if x.Op != token.ADD {
			return "{?}", false
		}
		a, okA := ix.str(x.X, sc)
		b, okB := ix.str(x.Y, sc)
		return a + b, okA && okB
	case *ast.Ident:
		return ix.identStr(x, sc)
	case *ast.SelectorExpr:
		return ix.selectorStr(x, sc)
	case *ast.CallExpr:
		if isLowerCall(x, sc) {
			v, ok := ix.str(x.Args[0], sc)
			if ok {
				v = strings.ToLower(v)
			}
			return v, ok
		}
	}
	return "{?}", false
}

// isLowerCall reports a call of the standard library's strings.ToLower
// (Arcane v3.5.0 names its plugin-http operations "plugin-http-" +
// strings.ToLower(method)), the one call str evaluates: not a function or a
// method of that name, nor one of a value that hides the import.
func isLowerCall(call *ast.CallExpr, sc *scope) bool {
	sel, isSelector := call.Fun.(*ast.SelectorExpr)
	if !isSelector || sel.Sel.Name != "ToLower" || len(call.Args) != 1 {
		return false
	}
	id, isIdent := sel.X.(*ast.Ident)
	if !isIdent || sc.file.imports[id.Name] != "strings" || sc.isLocalName(id.Name) {
		return false
	}
	_, isRange := sc.ranges[id.Name]
	return !isRange
}

// boolean evaluates e to a bool: true and false, a comparison (== or !=)
// of two booleans or of two strings str resolves exactly, a negation,
// parentheses, and
// what a bound parameter, a range value, a local or a package-level
// constant holds. known is false for anything else.
func (ix *index) boolean(e ast.Expr, sc *scope) (v, known bool) {
	if sc.depth > maxDepth {
		return false, false
	}
	switch x := e.(type) {
	case *ast.ParenExpr:
		return ix.boolean(x.X, sc)
	case *ast.UnaryExpr:
		if x.Op == token.NOT {
			v, known = ix.boolean(x.X, sc)
			return !v, known
		}
	case *ast.BinaryExpr:
		if x.Op != token.EQL && x.Op != token.NEQ {
			return false, false
		}
		if p, okP := ix.boolean(x.X, sc); okP {
			q, okQ := ix.boolean(x.Y, sc)
			return (p == q) == (x.Op == token.EQL), okQ
		}
		a, okA := ix.str(x.X, sc)
		b, okB := ix.str(x.Y, sc)
		if !okA || !okB {
			return false, false
		}
		return (a == b) == (x.Op == token.EQL), true
	case *ast.Ident:
		return ix.identBool(x, sc)
	}
	return false, false
}

func (ix *index) identBool(x *ast.Ident, sc *scope) (v, known bool) {
	if b, isValue := sc.values[x.Name]; isValue && sc.inRange(x) {
		return ix.boolean(b.expr, deeper(b.sc))
	}
	if b, isParam := sc.params[x.Name]; isParam {
		if b == nil {
			return false, false
		}
		return ix.boolean(b.expr, deeper(b.sc))
	}
	if a, ok := sc.local(x.Name); ok {
		return ix.boolean(a.rhs, deeper(sc.with(a.pos)))
	}
	if _, isRange := sc.ranges[x.Name]; isRange {
		return false, false
	}
	if ref, ok := ix.consts[sc.file.pkg+"."+x.Name]; ok {
		// The depth carries over: constants that name each other end at
		// the limit, unknown.
		return ix.boolean(ref.expr, deeper(&scope{file: ref.file, depth: sc.depth}))
	}
	switch x.Name {
	case "true":
		return true, true
	case "false":
		return false, true
	}
	return false, false
}

func (ix *index) identStr(x *ast.Ident, sc *scope) (string, bool) {
	// A range variable bound to the element of this expansion (expand),
	// where Go reads that variable (inRange): before the parameters, which
	// hold every function literal's parameter of the function by name,
	// unbound.
	if b, isValue := sc.values[x.Name]; isValue && sc.inRange(x) {
		return ix.str(b.expr, deeper(b.sc))
	}
	if b, isParam := sc.params[x.Name]; isParam {
		if b == nil {
			return "{" + x.Name + "}", false
		}
		return ix.str(b.expr, deeper(b.sc))
	}
	if a, ok := sc.local(x.Name); ok {
		return ix.str(a.rhs, deeper(sc.with(a.pos)))
	}
	if _, isRange := sc.ranges[x.Name]; isRange {
		return "{" + x.Name + "}", false
	}
	if v, ok := ix.constString(sc.file.pkg + "." + x.Name); ok {
		return v, true
	}
	return "{" + x.Name + "}", false
}

func (ix *index) selectorStr(x *ast.SelectorExpr, sc *scope) (string, bool) {
	id, ok := x.X.(*ast.Ident)
	if !ok {
		return "{" + x.Sel.Name + "}", false
	}
	if el, bound := sc.elems[id.Name]; bound && sc.inRange(id) {
		if b, has := el[x.Sel.Name]; has {
			return ix.str(b.expr, deeper(b.sc))
		}
	}
	if ip, isImport := sc.file.imports[id.Name]; isImport && !sc.isLocalName(id.Name) {
		if ip == httpPkg {
			if m, isMethod := strings.CutPrefix(x.Sel.Name, "Method"); isMethod {
				return strings.ToUpper(m), true
			}
		}
		if v, found := ix.constString(ip + "." + x.Sel.Name); found {
			return v, true
		}
	}
	return "{" + x.Sel.Name + "}", false
}

func (sc *scope) isLocalName(name string) bool {
	if _, ok := sc.params[name]; ok {
		return true
	}
	_, ok := sc.locals[name]
	return ok
}

func deeper(sc *scope) *scope {
	c := *sc
	c.depth++
	return &c
}

// --- callees ---

// callee resolves a call's function to its package and name.
func callee(fun ast.Expr, sc *scope) (pkg, name string) {
	switch f := fun.(type) {
	case *ast.IndexExpr:
		return callee(f.X, sc)
	case *ast.IndexListExpr:
		return callee(f.X, sc)
	case *ast.ParenExpr:
		return callee(f.X, sc)
	case *ast.Ident:
		return sc.file.pkg, f.Name
	case *ast.SelectorExpr:
		if id, ok := f.X.(*ast.Ident); ok {
			if ip, isImport := sc.file.imports[id.Name]; isImport && !sc.isLocalName(id.Name) {
				return ip, f.Sel.Name
			}
		}
		// A method: looked up by name in the caller's package.
		return sc.file.pkg, f.Sel.Name
	}
	return "", ""
}

func (ix *index) funcDecl(pkg, name string) (funcRef, bool) {
	refs := ix.funcs[pkg+"."+name]
	if len(refs) != 1 || refs[0].decl.Body == nil {
		return funcRef{}, false
	}
	return refs[0], true
}

// calleeScope binds the arguments of call to the parameters of fn.
func calleeScope(fn funcRef, call *ast.CallExpr, sc *scope) *scope {
	c := newScope(fn.file, fn.decl.Name.Name, fn.decl.Type.Params.List, fn.decl.Body)
	c.depth = sc.depth + 1
	i := 0
	for _, f := range fn.decl.Type.Params.List {
		for _, n := range f.Names {
			if i < len(call.Args) {
				c.params[n.Name] = &binding{expr: call.Args[i], sc: sc}
			}
			i++
		}
	}
	return c
}

// returned is the expression of fn's last return statement, and its
// position.
func returned(fn *ast.FuncDecl) (ast.Expr, token.Pos) {
	var out ast.Expr
	var at token.Pos
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		if _, isLit := n.(*ast.FuncLit); isLit {
			return false
		}
		if r, ok := n.(*ast.ReturnStmt); ok && len(r.Results) == 1 {
			out, at = r.Results[0], r.Pos()
		}
		return true
	})
	return out, at
}

func exprText(fset *token.FileSet, e ast.Node) string {
	var b bytes.Buffer
	_ = printer.Fprint(&b, fset, e)
	return strings.Join(strings.Fields(b.String()), " ")
}

// --- per file ---

// readsSites reports a file whose checks are sites: the backend's, but
// pkg/authz's, which defines the checks. Every lookup that accepts a
// destination for a checking helper's value reads these files only, so a
// value is accepted only where its calls are looked at.
func readsSites(pf *pkgFile) bool {
	return strings.HasPrefix(pf.rel, "backend/") && !strings.HasPrefix(pf.rel, "backend/pkg/authz/")
}

func (ix *index) scanFile(pf *pkgFile) (routes []Route, sites []Site, errs []error) {
	for _, d := range pf.f.Decls {
		fn, ok := d.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		fnRoutes, fnSites, fnErrs := ix.scanFunc(pf, fn)
		routes = append(routes, fnRoutes...)
		sites = append(sites, fnSites...)
		errs = append(errs, fnErrs...)
	}
	if readsSites(pf) {
		sites = append(sites, ix.packageLevelSites(pf)...)
	}
	return routes, sites, errs
}

// scanFunc reads one function of pf: the routes its calls register, its
// checks where pf's are sites, and the assignments of the API's default
// Security.
func (ix *index) scanFunc(pf *pkgFile, fn *ast.FuncDecl) (routes []Route, sites []Site, errs []error) {
	authzDir := !readsSites(pf)
	sc := newScope(pf, funcName(fn), fn.Type.Params.List, fn.Body)
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		if as, isAssign := n.(*ast.AssignStmt); isAssign {
			ix.recordAPISecurity(pf, sc, as)
			return true
		}
		if sel, isSel := n.(*ast.SelectorExpr); isSel && sel.Sel.Name == "Sudo" && !authzDir {
			// A read of PermissionSet.Sudo: a check only Arcane's own
			// agent identity passes.
			sites = append(sites, Site{Source: ix.source(pf, sel.Pos()), Func: sc.fn, Expr: exprText(ix.fset, sel)})
			return true
		}
		call, isCall := n.(*ast.CallExpr)
		if !isCall {
			return true
		}
		rs, handled, err := ix.callRoutes(pf, sc, fn, call)
		switch {
		case err != nil:
			errs = append(errs, err)
		case !handled && !authzDir && ix.siteAt(call, sc.with(call.Pos()), fn):
			sites = append(sites, Site{Source: ix.source(pf, call.Pos()), Func: sc.fn, Expr: truncate(exprText(ix.fset, call), 160)})
		}
		routes = append(routes, rs...)
		return true
	})
	return routes, sites, errs
}

// packageLevelSites are the checks made in function literals a
// package-level variable holds (var check = func(ctx ...) error {...}):
// each read as in a function of the variable's name that takes no
// parameter, so a check there is a site where it is written. Routes are
// not looked for there.
func (ix *index) packageLevelSites(pf *pkgFile) []Site {
	var sites []Site
	for _, d := range pf.f.Decls {
		gd, isGen := d.(*ast.GenDecl)
		if !isGen || gd.Tok != token.VAR {
			continue
		}
		for _, spec := range gd.Specs {
			vs, _ := spec.(*ast.ValueSpec) // the only spec of a var declaration
			sites = append(sites, ix.variableSites(pf, vs)...)
		}
	}
	return sites
}

// variableSites are the checks in the values of one package-level var
// declaration, read under the name of its first variable
// (packageLevelSites).
func (ix *index) variableSites(pf *pkgFile, vs *ast.ValueSpec) []Site {
	var sites []Site
	name := vs.Names[0].Name
	fn := &ast.FuncDecl{Name: ast.NewIdent(name), Type: &ast.FuncType{Params: &ast.FieldList{}}}
	sc := newScope(pf, name, nil, nil)
	ast.Inspect(vs, func(n ast.Node) bool {
		sc.record(n)
		return true
	})
	ast.Inspect(vs, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.SelectorExpr:
			if x.Sel.Name == "Sudo" {
				sites = append(sites, Site{Source: ix.source(pf, x.Pos()), Func: name, Expr: exprText(ix.fset, x)})
			}
		case *ast.CallExpr:
			if ix.siteAt(x, sc.with(x.Pos()), fn) {
				sites = append(sites, Site{Source: ix.source(pf, x.Pos()), Func: name, Expr: truncate(exprText(ix.fset, x), 160)})
			}
		}
		return true
	})
	return sites
}

// recordAPISecurity notes an assignment of the API's default Security:
// x.Security = ... where x holds a huma.DefaultConfig.
func (ix *index) recordAPISecurity(pf *pkgFile, sc *scope, as *ast.AssignStmt) {
	if len(as.Lhs) != len(as.Rhs) {
		return
	}
	for i, lhs := range as.Lhs {
		sel, ok := lhs.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "Security" {
			continue
		}
		id, isIdent := sel.X.(*ast.Ident)
		if !isIdent {
			continue
		}
		at := sc.with(as.Pos())
		a, isLocal := at.local(id.Name)
		call, isCall := a.rhs.(*ast.CallExpr)
		if !isLocal || !isCall {
			continue
		}
		if pkg, name := callee(call.Fun, at); pkg != humaPkg || name != "DefaultConfig" {
			continue
		}
		ix.apiSecurity[ix.source(pf, as.Pos())] = ix.security(as.Rhs[i], at)
	}
}

// inheritedCredentials gives the operations without a Security of their
// own the API's credentials; it refuses when the API's Security is not
// found once, or cannot be read.
func (ix *index) inheritedCredentials(routes []Route) error {
	var inherit []int
	for i := range routes {
		if routes[i].inheritsSecurity {
			inherit = append(inherit, i)
		}
	}
	if len(inherit) == 0 {
		return nil
	}
	if len(ix.apiSecurity) != 1 {
		where := make([]string, 0, len(ix.apiSecurity))
		for k := range ix.apiSecurity {
			where = append(where, k)
		}
		sort.Strings(where)
		return fmt.Errorf("arcanescan: %d operations inherit the API's Security, which is assigned %d times (huma.DefaultConfig's Security: %v)", len(inherit), len(where), where)
	}
	var sec *security
	var where string
	for k, v := range ix.apiSecurity {
		where, sec = k, v
	}
	if sec == nil {
		return fmt.Errorf("arcanescan: cannot read the API's Security at %s", where)
	}
	creds, err := sec.credentials()
	if err != nil {
		return fmt.Errorf("arcanescan: the API's Security at %s: %w", where, err)
	}
	for _, i := range inherit {
		routes[i].Auth.Public, routes[i].Auth.Credentials = creds == nil, creds
	}
	return nil
}

// callRoutes reports whether call registers routes (a Huma operation or
// Echo routes), and the routes, each with its source.
func (ix *index) callRoutes(pf *pkgFile, sc *scope, fn *ast.FuncDecl, call *ast.CallExpr) ([]Route, bool, error) {
	at := sc.with(call.Pos())
	// A registration in a range over a slice literal (Arcane v3.2.0's
	// pprof operations) registers one operation per element, cited at
	// the element.
	var humaRoutes []Route
	for _, esc := range ix.expand(call, at) {
		r, handled, err := ix.humaRoute(call, esc, fn)
		if !handled {
			break
		}
		if err != nil || r == nil {
			return nil, true, err
		}
		r.Source = cmpOr(esc.elemSource, ix.source(pf, call.Pos()))
		humaRoutes = append(humaRoutes, *r)
	}
	if humaRoutes != nil {
		return humaRoutes, true, nil
	}
	if rs, handled, err := ix.echoTable(pf, fn, call, at); handled {
		return rs, true, err
	}
	rs, handled, err := ix.echoRoutes(call, at)
	for i := range rs {
		if rs[i].Source == "" {
			rs[i].Source = ix.source(pf, call.Pos())
		}
	}
	return rs, handled, err
}

// cmpOr is the first of a and b that is not empty.
func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func funcName(fn *ast.FuncDecl) string {
	if fn.Recv == nil || len(fn.Recv.List) == 0 {
		return fn.Name.Name
	}
	return typeName(fn.Recv.List[0].Type) + "." + fn.Name.Name
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

// isAuthzHelper reports a call of a pkg/authz function that takes a
// *PermissionSet (CanAccessSettingsCategory, CanAccessCustomizeCategory...):
// a check made through Arcane's own helper, which isSite would not see.
func (ix *index) isAuthzHelper(call *ast.CallExpr, sc *scope) bool {
	pkg, name := callee(call.Fun, sc)
	if pkg != ix.backendModule+"/pkg/authz" {
		return false
	}
	for _, ref := range ix.funcs[pkg+"."+name] {
		if ref.decl.Recv == nil && takesPermissionSet(ref.decl) {
			return true
		}
	}
	return false
}

func takesPermissionSet(fn *ast.FuncDecl) bool {
	for _, f := range fn.Type.Params.List {
		if star, ok := f.Type.(*ast.StarExpr); ok && typeName(star.X) == "PermissionSet" {
			return true
		}
	}
	return false
}

var requireInternal = regexp.MustCompile(`^require[A-Za-z]*Permissions?Internal$`)

// siteMethods are the PermissionSet methods a check calls: Allows,
// AllowsAny, IsGlobalAdmin, AccessibleEnvironmentIDs and
// ForwardedPermissions, and since Arcane v3.2.0 the resource-level
// AllowsResource, AllowsAnyResource, AllowsRoute and ResourceIDs.
var siteMethods = map[string]bool{
	"Allows": true, "AllowsAny": true, "IsGlobalAdmin": true, "AccessibleEnvironmentIDs": true, "ForwardedPermissions": true,
	"AllowsResource": true, "AllowsAnyResource": true, "AllowsRoute": true, "ResourceIDs": true,
}

// siteAt reports whether call, in fn, is an in-handler site: a check
// (isSite) whose permission fn does not merely receive from its caller, a
// pkg/authz helper taking a *PermissionSet, or a call of a checking helper
// with a permission the caller chooses (isHelperCall).
func (ix *index) siteAt(call *ast.CallExpr, sc *scope, fn *ast.FuncDecl) bool {
	if ix.isSite(call, sc) {
		return !ix.handsOn(call, sc, fn)
	}
	return ix.isAuthzHelper(call, sc) || ix.isHelperCall(call, sc, fn)
}

// isSite reports a call of a PermissionSet method a check makes (on a
// receiver the scan cannot tell is of another type: a container
// selection policy's Allows, Arcane v3.2.0, is no check) or of a
// require...Permission(s)Internal helper.
func (ix *index) isSite(call *ast.CallExpr, sc *scope) bool {
	switch f := call.Fun.(type) {
	case *ast.SelectorExpr:
		if siteMethods[f.Sel.Name] {
			return !ix.notPermissionSet(f.X, sc)
		}
		return requireInternal.MatchString(f.Sel.Name)
	case *ast.Ident:
		return requireInternal.MatchString(f.Name)
	}
	return false
}
