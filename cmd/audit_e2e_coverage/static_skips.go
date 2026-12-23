// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"fmt"
	"go/ast"
	"maps"
	"sort"
)

// The skip gate (skips.go) judges the skips the ledger recorded, and the
// ledger learns a skip's reason from T.Skip and T.Skipf (test/e2e/suite
// main_test.go) and its status from the subtests newT registers. A skip
// through a *testing.T, in a top-level Test before EachSurface or in a
// nested t.Run, reaches neither, so the static scan refuses it: Skip, Skipf
// or SkipNow called on a *testing.T parameter, or on a T's embedded
// testing.T (t.T.Skip), anywhere but in T's own Skip and Skipf.

// skipMethods are testing.T's ways to skip.
var skipMethods = map[string]bool{"Skip": true, "Skipf": true, "SkipNow": true}

// rawSkipScopes are the functions that may skip through testing.T: T's own
// Skip and Skipf, which record the reason first.
var rawSkipScopes = map[string]bool{"T.Skip": true, "T.Skipf": true}

// rawSkipAllowed declares any other function that must skip through
// testing.T, with the reason; none does.
var rawSkipAllowed = map[string]string{}

// judgeRawSkips adds a finding per skip through a *testing.T in files.
func (s *scanner) judgeRawSkips(files []*ast.File) {
	var found []string
	for _, f := range files {
		for _, decl := range f.Decls {
			fd, ok := decl.(*ast.FuncDecl)
			if !ok || fd.Body == nil {
				continue
			}
			scope := scopeKey(fd)
			if rawSkipScopes[scope] || rawSkipAllowed[scope] != "" {
				continue
			}
			found = append(found, s.rawSkipsIn(scope, fd)...)
		}
	}
	sort.Strings(found)
	s.res.Findings = append(s.res.Findings, found...)
}

// rawSkipsIn lists the skips through a *testing.T in one declaration,
// function literals included, each with its own parameters: a literal's
// parameter shadows an outer one of the same name (EachSurface's t *T
// inside a Test's t *testing.T).
func (s *scanner) rawSkipsIn(scope string, fd *ast.FuncDecl) []string {
	var out []string
	var walk func(body ast.Node, testingTS map[string]bool)
	walk = func(body ast.Node, testingTS map[string]bool) {
		ast.Inspect(body, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.FuncLit:
				walk(n.Body, withParams(testingTS, n.Type))
				return false
			case *ast.CallExpr:
				sel, ok := n.Fun.(*ast.SelectorExpr)
				if !ok || !skipMethods[sel.Sel.Name] {
					return true
				}
				if raw := rawReceiver(sel.X, testingTS); raw != "" {
					out = append(out, fmt.Sprintf("%s: skip-raw: %s.%s in %s skips through testing.T, so the skip gate never sees its reason: call the scenario's T.Skip or T.Skipf, or declare the function in rawSkipAllowed with why",
						s.pos(n), raw, sel.Sel.Name, scope))
				}
			}
			return true
		})
	}
	walk(fd.Body, withParams(nil, fd.Type))
	return out
}

// withParams is outer's *testing.T names with ft's parameters applied: a
// *testing.T parameter is added, any other one of the same name hides it.
func withParams(outer map[string]bool, ft *ast.FuncType) map[string]bool {
	inner := make(map[string]bool, len(outer))
	maps.Copy(inner, outer)
	for _, field := range ft.Params.List {
		for _, n := range field.Names {
			inner[n.Name] = isTestingT(field.Type)
		}
	}
	return inner
}

// rawReceiver names x when it is a *testing.T: a parameter of that type,
// or a T's embedded testing.T (t.T); "" otherwise.
func rawReceiver(x ast.Expr, testingTS map[string]bool) string {
	switch x := x.(type) {
	case *ast.Ident:
		if testingTS[x.Name] {
			return x.Name
		}
	case *ast.SelectorExpr:
		if id, ok := x.X.(*ast.Ident); ok && x.Sel.Name == "T" {
			return id.Name + ".T"
		}
	}
	return ""
}

// isTestingT reports whether typ is *testing.T.
func isTestingT(typ ast.Expr) bool {
	star, ok := typ.(*ast.StarExpr)
	return ok && exprString(star.X) == "testing.T"
}
