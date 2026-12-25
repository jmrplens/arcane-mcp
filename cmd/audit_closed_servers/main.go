// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Command audit_closed_servers refuses tests that close an httptest server
// and then use its URL.
//
// A closed httptest server hands its port back to the kernel at once. A
// parallel test, or another package's test binary under `make cover`, can be
// given the same port and answer the request that was meant to fail, so a
// test built on "the server is gone" passes or fails by luck. Such a test
// takes internal/testutil/netfixture instead: DeadEndpoint for a URL that
// never answers, NewServer and Stop for a server that goes away mid-test;
// both keep the port bound until the test ends.
//
// The audit parses every Go file of the repository (all build tags) and, in
// each function, looks for a value s whose s.Close() is called as a
// statement of the function (not deferred, not inside a closure such as a
// t.Cleanup), followed by a use of s.URL or of a variable whose value was
// computed from s.URL before the close (url := s.URL; cfg := config(s.URL)).
// Any closed value with a URL is taken for a server, whether httptest or a
// helper built it (f := newFake(t); f.srv.Close()).
//
//	go run ./cmd/audit_closed_servers        # make check
package main

import (
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
)

func main() {
	root := flag.String("root", ".", "repository root")
	flag.Parse()
	os.Exit(run(*root, os.Stdout, os.Stderr))
}

func run(root string, out, errOut io.Writer) int {
	findings, files, err := audit(root)
	if err != nil {
		_, _ = fmt.Fprintln(errOut, "audit_closed_servers:", err)
		return 1
	}
	if len(findings) > 0 {
		for _, f := range findings {
			_, _ = fmt.Fprintln(errOut, f)
		}
		_, _ = fmt.Fprintf(errOut, "audit_closed_servers: %d use(s) of a closed httptest server's URL; use internal/testutil/netfixture (DeadEndpoint, NewServer and Stop)\n", len(findings))
		return 1
	}
	_, _ = fmt.Fprintf(out, "audit_closed_servers: %d Go files, no closed httptest server's URL in use\n", files)
	return 0
}

// skipDirs are directories the audit does not enter.
var skipDirs = map[string]bool{".git": true, "node_modules": true, "vendor": true, "testdata": true, "site": true, "dist": true}

// audit checks every Go file under root and returns the findings, sorted,
// and the number of files read.
func audit(root string) (findings []string, files int, err error) {
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != root && skipDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		src, err := os.ReadFile(path) //nolint:gosec // the audit reads the repository it is pointed at
		if err != nil {
			return fmt.Errorf("read %s: %w", path, err)
		}
		rel, _ := filepath.Rel(root, path)
		found, err := check(filepath.ToSlash(rel), src)
		if err != nil {
			return err
		}
		files++
		findings = append(findings, found...)
		return nil
	})
	sort.Strings(findings)
	if err != nil {
		return nil, files, fmt.Errorf("walk %s: %w", root, err)
	}
	return findings, files, nil
}

// check returns the findings in one file's source, named name.
func check(name string, src []byte) ([]string, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution)
	if err != nil {
		return nil, fmt.Errorf("parse: %w", err)
	}
	var findings []string
	ast.Inspect(file, func(n ast.Node) bool {
		var body *ast.BlockStmt
		switch fn := n.(type) {
		case *ast.FuncDecl:
			body = fn.Body
		case *ast.FuncLit:
			body = fn.Body
		}
		if body != nil {
			seen := map[string]bool{}
			for _, pos := range checkBody(body) {
				p := fset.Position(pos.use)
				key := fmt.Sprint(p.Line, pos.what)
				if seen[key] {
					continue
				}
				seen[key] = true
				findings = append(findings, fmt.Sprintf("%s:%d: %s used after %s.Close() on line %d", p.Filename, p.Line, pos.what, pos.server, fset.Position(pos.close).Line))
			}
		}
		return true
	})
	return findings, nil
}

// finding is one use of a closed server's URL.
type finding struct {
	server     string
	what       string
	close, use token.Pos
}

// checkBody finds, in one function body, the uses of a server's URL after
// the server is closed, in source order. Servers whose URLs meet in one
// variable have uses at one position, and those come in the servers' name
// order.
func checkBody(body *ast.BlockStmt) []finding {
	closes := firstCloses(body)
	var findings []finding
	for _, name := range slices.Sorted(maps.Keys(closes)) {
		findings = append(findings, usesAfter(body, name, closes[name])...)
	}
	sort.SliceStable(findings, func(i, j int) bool { return findings[i].use < findings[j].use })
	return findings
}

// firstCloses maps each name closed by a statement of the function itself
// (x.Close()) to the first such statement. A name whose .URL the function
// never reads (a file, a response body) has no use to find.
func firstCloses(body *ast.BlockStmt) map[string]token.Pos {
	closes := map[string]token.Pos{}
	walkOwn(body, func(n ast.Node) {
		s, ok := n.(*ast.ExprStmt)
		if !ok {
			return
		}
		if name, isClose := closeCall(s.X); isClose {
			if _, seen := closes[name]; !seen {
				closes[name] = s.Pos()
			}
		}
	})
	return closes
}

// usesAfter lists the uses of name.URL, or of a variable derived from it,
// after closedAt.
func usesAfter(body *ast.BlockStmt, name string, closedAt token.Pos) []finding {
	derived := derivedNames(body, name, closedAt)
	var findings []finding
	ast.Inspect(body, func(n ast.Node) bool {
		if n == nil || n.Pos() < closedAt {
			return true
		}
		switch e := n.(type) {
		case *ast.SelectorExpr:
			if isURLOf(e, name) {
				findings = append(findings, finding{name, name + ".URL", closedAt, e.Pos()})
				return false
			}
		case *ast.Ident:
			if derived[e.Name] {
				findings = append(findings, finding{name, e.Name + " (from " + name + ".URL)", closedAt, e.Pos()})
			}
		}
		return true
	})
	return findings
}

// isURLOf reports e as name.URL.
func isURLOf(e *ast.SelectorExpr, name string) bool {
	return e.Sel.Name == "URL" && exprName(e.X) == name
}

// walkOwn calls visit on every node of body that belongs to the function
// itself: closures and deferred calls are left out, since what they do runs
// at another time.
func walkOwn(body *ast.BlockStmt, visit func(ast.Node)) {
	ast.Inspect(body, func(n ast.Node) bool {
		switch n.(type) {
		case *ast.FuncLit, *ast.DeferStmt, *ast.GoStmt:
			return false
		case nil:
			return true
		}
		visit(n)
		return true
	})
}

// derivedNames are the variables assigned, before closedAt, a value
// computed from server.URL or from another such variable.
func derivedNames(body *ast.BlockStmt, server string, closedAt token.Pos) map[string]bool {
	derived := map[string]bool{}
	mark := func(id *ast.Ident, value ast.Expr) {
		if id.Name != "_" && fromURL(value, server, derived) {
			derived[id.Name] = true
		}
	}
	walkOwn(body, func(n ast.Node) {
		if n.Pos() >= closedAt {
			return
		}
		switch s := n.(type) {
		case *ast.AssignStmt:
			assigned(s, mark)
		case *ast.ValueSpec:
			declared(s, mark)
		}
	})
	return derived
}

// assigned calls visit on every plain variable an assignment writes, with
// the expression its value comes from: the one of its position, or the only
// one there is (v, err := f()).
func assigned(s *ast.AssignStmt, visit func(*ast.Ident, ast.Expr)) {
	for i, lhs := range s.Lhs {
		rhs := s.Rhs[0]
		if len(s.Rhs) == len(s.Lhs) {
			rhs = s.Rhs[i]
		}
		if id, ok := lhs.(*ast.Ident); ok {
			visit(id, rhs)
		}
	}
}

// declared calls visit on every variable a var declaration gives a value of
// its own, with that value.
func declared(s *ast.ValueSpec, visit func(*ast.Ident, ast.Expr)) {
	for i, id := range s.Names {
		if i < len(s.Values) {
			visit(id, s.Values[i])
		}
	}
}

// fromURL reports whether e is computed from server.URL or from a variable
// in derived. What a derived function returns (err := verify()) is not the
// URL: in a call of a derived function only the arguments count.
func fromURL(e ast.Expr, server string, derived map[string]bool) bool {
	found := false
	ast.Inspect(e, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.SelectorExpr:
			found = found || isURLOf(x, server)
		case *ast.CallExpr:
			if id, isIdent := x.Fun.(*ast.Ident); isIdent && derived[id.Name] {
				found = found || slices.ContainsFunc(x.Args, func(a ast.Expr) bool { return fromURL(a, server, derived) })
				return false
			}
		case *ast.Ident:
			found = found || derived[x.Name]
		}
		return !found
	})
	return found
}

// closeCall reports a call x.Close() and returns x's name.
func closeCall(e ast.Expr) (string, bool) {
	call, ok := e.(*ast.CallExpr)
	if !ok || len(call.Args) != 0 {
		return "", false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Close" {
		return "", false
	}
	name := exprName(sel.X)
	return name, name != ""
}

// exprName spells an identifier or a chain of field selectors (f.srv), or
// returns "" for any other expression.
func exprName(e ast.Expr) string {
	switch x := e.(type) {
	case *ast.Ident:
		return x.Name
	case *ast.SelectorExpr:
		if base := exprName(x.X); base != "" {
			return base + "." + x.Sel.Name
		}
	}
	return ""
}
