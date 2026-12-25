// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package arcanescan

import (
	"fmt"
	"go/ast"
	"strings"
)

// roleLists reads the permissions Arcane's source writes in place for a
// built-in role: an entry keyed by a BuiltInRole* constant whose value holds
// a []string literal, by the role's id. Arcane v3.5.0 seeds one role so (the
// plugin user), where every other has a function in pkg/authz the dumper
// calls; dumpSource repeats that list by hand, and cmd/gen_permissions holds
// the copy to what is read here. A literal handed to a call (append) is only
// part of a list, so it is not read, and one with an element the scan cannot
// resolve is refused.
func (ix *index) roleLists(pf *pkgFile) (map[string][]string, []error) {
	out := map[string][]string{}
	var errs []error
	sc := &scope{file: pf}
	ast.Inspect(pf.f, func(n ast.Node) bool {
		kv, isEntry := n.(*ast.KeyValueExpr)
		if !isEntry || !strings.HasPrefix(lastName(kv.Key), "BuiltInRole") {
			return true
		}
		role, exact := ix.str(kv.Key, sc)
		if !exact {
			return true
		}
		ast.Inspect(kv.Value, func(n ast.Node) bool {
			if _, isCall := n.(*ast.CallExpr); isCall {
				return false
			}
			lit, isLit := n.(*ast.CompositeLit)
			if !isLit || !isStringSlice(lit.Type) {
				return true
			}
			perms, permErrs := ix.rolePermissions(lit, role, sc)
			errs = append(errs, permErrs...)
			out[role] = perms
			return false
		})
		return false
	})
	return out, errs
}

// rolePermissions reads the []string literal of role's permissions, with an
// error for each element the scan cannot resolve.
func (ix *index) rolePermissions(lit *ast.CompositeLit, role string, sc *scope) (perms []string, errs []error) {
	perms = make([]string, 0, len(lit.Elts))
	for _, e := range lit.Elts {
		p, ok := ix.str(e, sc)
		if !ok {
			errs = append(errs, fmt.Errorf("%s: cannot resolve a permission of the built-in role %s (%s)", ix.pos(e.Pos()), role, exprText(ix.fset, e)))
		}
		perms = append(perms, p)
	}
	return perms, errs
}

// lastName is the name of an identifier or of a selector's last part, ""
// for any other expression.
func lastName(e ast.Expr) string {
	switch x := e.(type) {
	case *ast.Ident:
		return x.Name
	case *ast.SelectorExpr:
		return x.Sel.Name
	}
	return ""
}

// isStringSlice reports whether t is written []string.
func isStringSlice(t ast.Expr) bool {
	arr, isArray := t.(*ast.ArrayType)
	return isArray && arr.Len == nil && lastName(arr.Elt) == "string"
}
