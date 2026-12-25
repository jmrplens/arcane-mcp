// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// suiteDir is the e2e suite, relative to the repository root.
const suiteDir = "test/e2e/suite"

// actionShape is what an action ID looks like: domain.action.
var actionShape = regexp.MustCompile(`^([a-z][a-z0-9_]*)\.[a-z][a-z0-9_]*$`)

// successVerbs assert that the call succeeded; a helper that forwards its id
// parameter to one of them is one too.
var successVerbs = []string{"Must", "MustConfirm", "MustResult", "Attempt", "platformMust"}

// staticResult is what the scan found.
type staticResult struct {
	// References maps every referenced action to its literal sites.
	References map[string][]string
	// Tests maps every referenced action to the Test functions that reach a
	// literal naming it, directly or through the package's helpers.
	Tests map[string][]string
	// TestFuncs lists every Test function of the suite.
	TestFuncs []string
	// Dynamic lists the call sites whose action ID is not a literal.
	Dynamic  []string
	Findings []string
	Notes    []string
}

// failed reports whether the scan found anything to fail on.
func (r *staticResult) failed() bool { return len(r.Findings) > 0 }

// verbSite is a literal action ID passed to a call verb.
type verbSite struct {
	callee, id, pos string
}

// scanner holds the state of one scan.
type scanner struct {
	fset    *token.FileSet
	cat     catalogInfo
	domains map[string]bool
	// decls is every function and method, keyed by scope (Recv.name for
	// methods); byName the scopes that share a name, since a call site only
	// spells the name.
	decls  map[string]declInfo
	byName map[string][]string
	// verbs maps a scope that takes an action ID to that argument's index.
	verbs map[string]int
	raw   []rawCall
	// calls is the call graph (scope -> callee names); literals the IDs
	// each scope names.
	calls    map[string]map[string]bool
	literals map[string]map[string]bool
	// forwards maps a helper to the verbs it passes its id parameter to.
	forwards map[string]map[string]bool
	sites    []verbSite
	res      *staticResult
}

// declInfo is one function or method.
type declInfo struct {
	name    string
	method  bool
	nparams int
	// idIdx is the index of its `id string` parameter, or -1.
	idIdx int
}

// packageScope is the pseudo-function of package-level declarations.
const packageScope = "(package)"

// scanSuite scans the suite's Go files against the catalog and the
// declarations.
func scanSuite(dir string, cat catalogInfo, untested []untestedEntry, env []environmentSkip) (*staticResult, error) {
	files, err := parseDir(dir)
	if err != nil {
		return nil, err
	}
	s := &scanner{
		fset: files.fset, cat: cat, domains: map[string]bool{}, verbs: map[string]int{},
		decls: map[string]declInfo{}, byName: map[string][]string{},
		calls: map[string]map[string]bool{}, literals: map[string]map[string]bool{},
		forwards: map[string]map[string]bool{},
		res:      &staticResult{References: map[string][]string{}, Tests: map[string][]string{}},
	}
	for _, id := range cat.ids {
		s.domains[cat.domain[id]] = true
	}
	for _, f := range files.files {
		s.declare(f)
	}
	for _, f := range files.files {
		for _, decl := range f.Decls {
			s.walkDecl(decl)
		}
	}
	s.resolveVerbs()
	s.judgeCalls()
	s.attribute()
	s.judge(untested, env)
	s.judgeRawSkips(files.files)
	return s.res, nil
}

// parsed is the suite's files.
type parsed struct {
	fset  *token.FileSet
	files []*ast.File
}

// parseDir parses every .go file of dir.
func parseDir(dir string) (*parsed, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("read suite: %w", err)
	}
	p := &parsed{fset: token.NewFileSet()}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") {
			continue
		}
		f, parseErr := parser.ParseFile(p.fset, filepath.Join(dir, e.Name()), nil, parser.SkipObjectResolution)
		if parseErr != nil {
			return nil, fmt.Errorf("parse suite: %w", parseErr)
		}
		p.files = append(p.files, f)
	}
	if len(p.files) == 0 {
		return nil, fmt.Errorf("parse suite: no Go files in %s", dir)
	}
	return p, nil
}

// declare records every function and method with its id parameter.
func (s *scanner) declare(f *ast.File) {
	for _, decl := range f.Decls {
		fd, ok := decl.(*ast.FuncDecl)
		if !ok {
			continue
		}
		key := scopeKey(fd)
		info := declInfo{name: fd.Name.Name, method: fd.Recv != nil}
		info.nparams, info.idIdx = idParam(fd.Type.Params)
		s.decls[key] = info
		s.byName[info.name] = append(s.byName[info.name], key)
	}
}

// idParam returns how many parameters a function takes and the index of its
// first `id string` one, or -1.
func idParam(params *ast.FieldList) (nparams, idIdx int) {
	idIdx = -1
	for _, field := range params.List {
		typ, _ := field.Type.(*ast.Ident)
		if len(field.Names) == 0 {
			nparams++
			continue
		}
		for _, n := range field.Names {
			if n.Name == "id" && typ != nil && typ.Name == "string" && idIdx < 0 {
				idIdx = nparams
			}
			nparams++
		}
	}
	return nparams, idIdx
}

// scopeKey names a declaration: Recv.name for a method, name for a function.
func scopeKey(fd *ast.FuncDecl) string {
	if fd.Recv == nil || len(fd.Recv.List) == 0 {
		return fd.Name.Name
	}
	t := fd.Recv.List[0].Type
	if star, ok := t.(*ast.StarExpr); ok {
		t = star.X
	}
	if id, ok := t.(*ast.Ident); ok {
		return id.Name + "." + fd.Name.Name
	}
	return fd.Name.Name
}

// rawCall is one call expression, judged once the verbs are known.
type rawCall struct {
	scope, callee string
	args          []ast.Expr
	pos           ast.Node
}

// walkDecl collects the literals and calls of one declaration.
func (s *scanner) walkDecl(decl ast.Decl) {
	scope := packageScope
	if fd, ok := decl.(*ast.FuncDecl); ok {
		scope = scopeKey(fd)
	}
	ast.Inspect(decl, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.BasicLit:
			s.literal(scope, n)
		case *ast.CallExpr:
			s.call(scope, n)
		}
		return true
	})
}

// literal records a string literal that names a catalog action.
func (s *scanner) literal(scope string, lit *ast.BasicLit) {
	if lit.Kind != token.STRING {
		return
	}
	v, err := strconv.Unquote(lit.Value)
	if err != nil || !s.cat.has(v) {
		return
	}
	s.res.References[v] = append(s.res.References[v], s.pos(lit))
	set(s.literals, scope, v)
}

// call records an edge of the call graph and keeps the call for judging.
func (s *scanner) call(scope string, ce *ast.CallExpr) {
	var name string
	switch fn := ce.Fun.(type) {
	case *ast.Ident:
		name = fn.Name
	case *ast.SelectorExpr:
		name = fn.Sel.Name
	default:
		return
	}
	if len(s.byName[name]) > 0 {
		set(s.calls, scope, name)
	}
	s.raw = append(s.raw, rawCall{scope: scope, callee: name, args: ce.Args, pos: ce})
}

// verbArg returns the index of the action ID argument of a call to callee
// with n arguments, or -1 when the call is not an action call.
func (s *scanner) verbArg(callee string, n int) int {
	switch {
	case callee == "Call" && n == 4:
		return 1 // surfacecall's Caller.Call takes the context first, then the ID
	case callee == "Call" && n == 3, callee == "Cleanup" && n == 2:
		return 0 // T.Call(id, params, confirm), T.Cleanup(id, params)
	case callee == "Cleanup":
		return -1 // testing.T's own Cleanup, which takes a function and no ID
	}
	for _, key := range s.byName[callee] {
		if i, ok := s.verbs[key]; ok && s.decls[key].nparams == n {
			return i
		}
	}
	return -1
}

// forwardsID reports whether arg is the id parameter of scope.
func (s *scanner) forwardsID(scope string, arg ast.Expr) bool {
	ident, ok := arg.(*ast.Ident)
	return ok && s.decls[scope].idIdx >= 0 && ident.Name == "id"
}

// resolveVerbs finds the helpers that take an action ID: a function whose id
// parameter reaches an action call.
func (s *scanner) resolveVerbs() {
	for _, v := range []string{"T.Must", "T.MustConfirm", "T.MustFail"} {
		if _, ok := s.decls[v]; ok {
			s.verbs[v] = 0
		}
	}
	for changed := true; changed; {
		changed = false
		for _, c := range s.raw {
			if _, known := s.verbs[c.scope]; known {
				continue
			}
			if s.passesID(c) {
				s.verbs[c.scope] = s.decls[c.scope].idIdx
				set(s.forwards, c.scope, c.callee)
				changed = true
			}
		}
	}
	for _, c := range s.raw {
		if s.passesID(c) {
			set(s.forwards, c.scope, c.callee)
		}
	}
}

// passesID reports an action call, by the verbs known so far, whose action
// ID is the id parameter of the function that makes it.
func (s *scanner) passesID(c rawCall) bool {
	i := s.verbArg(c.callee, len(c.args))
	return i >= 0 && s.forwardsID(c.scope, c.args[i])
}

// judgeCalls checks the action ID argument of every action call.
func (s *scanner) judgeCalls() {
	for _, c := range s.raw {
		idx := s.verbArg(c.callee, len(c.args))
		if idx < 0 {
			continue
		}
		switch arg := c.args[idx].(type) {
		case *ast.BasicLit:
			s.judgeLiteral(c.callee, arg)
		default:
			if !s.forwardsID(c.scope, arg) {
				s.res.Dynamic = append(s.res.Dynamic, fmt.Sprintf("%s: %s(%s, ...) in %s", s.pos(arg), c.callee, exprString(arg), c.scope))
			}
		}
	}
}

// judgeLiteral checks a literal action ID given to callee, and keeps the
// call when the catalog has the action.
func (s *scanner) judgeLiteral(callee string, arg *ast.BasicLit) {
	v, err := strconv.Unquote(arg.Value)
	if err != nil {
		return // a number, which names no action, as one character names none
	}
	if s.cat.has(v) {
		s.sites = append(s.sites, verbSite{callee: callee, id: v, pos: s.pos(arg)})
		return
	}
	// Any action-shaped ID in an action call's ID position must be a catalog
	// action, whatever its domain: an action of a domain the catalog lost
	// (dashboard.get after Arcane v3) is as dead as one of a domain it kept.
	m := actionShape.FindStringSubmatch(v)
	switch {
	case len(m) < 2:
	case !s.domains[m[1]]:
		s.res.Findings = append(s.res.Findings, fmt.Sprintf("%s: unknown-action: %s(%q): the catalog has no domain %s", s.pos(arg), callee, v, m[1]))
	default:
		s.res.Findings = append(s.res.Findings, fmt.Sprintf("%s: unknown-action: %s(%q): the catalog has no action %s", s.pos(arg), callee, v, v))
	}
}

// exprString spells a simple expression for a note.
func exprString(e ast.Expr) string {
	switch e := e.(type) {
	case *ast.SelectorExpr:
		return exprString(e.X) + "." + e.Sel.Name
	case *ast.Ident:
		return e.Name
	default:
		return fmt.Sprintf("%T", e)
	}
}

// pos is file:line, the file relative to its directory.
func (s *scanner) pos(n ast.Node) string {
	p := s.fset.Position(n.Pos())
	return fmt.Sprintf("%s:%d", filepath.Base(p.Filename), p.Line)
}

// set adds v to m[k].
func set(m map[string]map[string]bool, k, v string) {
	if m[k] == nil {
		m[k] = map[string]bool{}
	}
	m[k][v] = true
}

// attribute walks the call graph from every Test function.
func (s *scanner) attribute() {
	tests := map[string]map[string]bool{}
	for key, info := range s.decls {
		name := key
		if info.method || !strings.HasPrefix(name, "Test") || name == "TestMain" {
			continue
		}
		s.res.TestFuncs = append(s.res.TestFuncs, name)
		for scope := range s.reached(name) {
			for id := range s.literals[scope] {
				set(tests, id, name)
			}
		}
	}
	sort.Strings(s.res.TestFuncs)
	for id, byTest := range tests {
		s.res.Tests[id] = sortedKeys(byTest)
	}
}

// reached is the scopes a call of the function from may run, itself among
// them: a callee stands for every scope of its name.
func (s *scanner) reached(from string) map[string]bool {
	seen := map[string]bool{from: true}
	queue := []string{from}
	for len(queue) > 0 {
		scope := queue[0]
		queue = queue[1:]
		for callee := range s.calls[scope] {
			for _, key := range s.byName[callee] {
				if !seen[key] {
					seen[key] = true
					queue = append(queue, key)
				}
			}
		}
	}
	return seen
}

// successVerbSet closes successVerbs over the helpers that forward to them.
func (s *scanner) successVerbSet() map[string]bool {
	out := map[string]bool{}
	for _, v := range successVerbs {
		out[v] = true
	}
	for changed := true; changed; {
		changed = false
		for helper, callees := range s.forwards {
			name := s.decls[helper].name
			if out[name] {
				continue
			}
			for callee := range callees {
				if out[callee] {
					out[name], changed = true, true
					break
				}
			}
		}
	}
	return out
}

// judgeUntested holds every entry of untested.yaml to the catalog, to one
// entry per action and to a reason, and returns the actions it lists.
func (s *scanner) judgeUntested(untested []untestedEntry) map[string]bool {
	r := s.res
	listed := map[string]bool{}
	for _, u := range untested {
		switch {
		case !s.cat.has(u.ID):
			r.Findings = append(r.Findings, fmt.Sprintf("untested-unknown: untested.yaml lists %s, which is not a catalog action", u.ID))
		case listed[u.ID]:
			r.Findings = append(r.Findings, fmt.Sprintf("untested-duplicate: untested.yaml lists %s twice", u.ID))
		case u.Reason == "":
			r.Findings = append(r.Findings, fmt.Sprintf("untested-reason: untested.yaml lists %s without a reason", u.ID))
		}
		listed[u.ID] = true
	}
	return listed
}

// judgeEnvironment holds every environmentSkips declaration to the catalog
// and to a cgroup version that exists.
func (s *scanner) judgeEnvironment(env []environmentSkip) {
	r := s.res
	for _, e := range env {
		if !s.cat.has(e.Action) {
			r.Findings = append(r.Findings, fmt.Sprintf("environment-unknown: environmentSkips declares %s, which is not a catalog action", e.Action))
		}
		if e.CgroupVersion != "" && e.CgroupVersion != "1" && e.CgroupVersion != "2" {
			r.Findings = append(r.Findings, fmt.Sprintf("environment-host: environmentSkips limits %s to cgroup version %q: want 1, 2 or nothing", e.Action, e.CgroupVersion))
		}
	}
}

// judge turns what was collected into findings and notes.
func (s *scanner) judge(untested []untestedEntry, env []environmentSkip) {
	r := s.res
	listed := s.judgeUntested(untested)
	s.judgeEnvironment(env)
	success := s.successVerbSet()
	for _, site := range s.sites {
		if listed[site.id] && success[site.callee] {
			r.Findings = append(r.Findings, fmt.Sprintf("%s: untested-asserted: %s(%q) asserts success, but untested.yaml lists %s as impossible to exercise: drop the entry once the run shows it covered",
				site.pos, site.callee, site.id, site.id))
		}
	}
	for _, id := range s.cat.ids {
		if len(r.References[id]) == 0 && !listed[id] {
			r.Findings = append(r.Findings, fmt.Sprintf("unreferenced-action: no scenario names %s and untested.yaml does not list it", id))
		}
	}
	sort.Strings(r.Dynamic)
	for _, d := range r.Dynamic {
		r.Notes = append(r.Notes, "dynamic call site (its IDs count where they are spelled as literals): "+d)
	}
}
