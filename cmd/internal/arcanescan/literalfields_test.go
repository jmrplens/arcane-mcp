// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package arcanescan

import (
	"go/ast"
	"go/parser"
	"testing"
)

// The scanner reads source it does not compile, so a struct literal can
// have more values than its type has fields (or than it knows): what has
// no name is left out, and the named ones keep theirs.
func TestLiteralFields_MoreValuesThanNames_LeftOut(t *testing.T) {
	expr, err := parser.ParseExpr(`route{get, "/things", extra}`)
	if err != nil {
		t.Fatal(err)
	}
	lit, ok := expr.(*ast.CompositeLit)
	if !ok {
		t.Fatalf("%T, want a composite literal", expr)
	}
	fields := literalFields(lit, []string{"Method", "Path"}, nil)
	if len(fields) != 2 || fields["Method"].expr != lit.Elts[0] || fields["Path"].expr != lit.Elts[1] {
		t.Errorf("fields %v, want Method and Path, each with its own value", fields)
	}
}
