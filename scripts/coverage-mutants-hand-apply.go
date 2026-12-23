// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build ignore

// coverage-mutants-hand-apply applies one gremlins mutant to a Go file the
// way gremlins (v0.6.0 to v0.8.0) does: it sets the operator token on the AST
// node at the position and writes the file back with go/printer, which adds
// the parentheses the new precedence needs (a && b && c with its first && turned
// into || becomes (a || b) && c, not a || b && c).
//
// usage: go run scripts/coverage-mutants-hand-apply.go <file> <line> <col> <MUTATOR>
//
// gremlins mutates the token wherever it is: a unary minus is mutated by
// INVERT_NEGATIVES and by ARITHMETIC_BASE alike (-1 becomes +1), a binary one
// by both too (a-1 becomes a+1).
//
// Exit status: 0 applied; 3 no node of that mutator at the position; 1 the
// file cannot be read, parsed or written. scripts/coverage-mutants-hand.py
// builds and runs it.
package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"os"
	"strconv"
)

// swaps are the operator each mutator replaces, and with what.
var swaps = map[string]map[token.Token]token.Token{
	"CONDITIONALS_NEGATION": {token.EQL: token.NEQ, token.NEQ: token.EQL, token.LSS: token.GEQ, token.GEQ: token.LSS, token.GTR: token.LEQ, token.LEQ: token.GTR},
	"CONDITIONALS_BOUNDARY": {token.LSS: token.LEQ, token.LEQ: token.LSS, token.GTR: token.GEQ, token.GEQ: token.GTR},
	"INVERT_LOGICAL":        {token.LAND: token.LOR, token.LOR: token.LAND},
	"ARITHMETIC_BASE": {
		token.ADD: token.SUB, token.SUB: token.ADD, token.MUL: token.QUO, token.QUO: token.MUL, token.REM: token.MUL,
		token.ADD_ASSIGN: token.SUB_ASSIGN, token.SUB_ASSIGN: token.ADD_ASSIGN, token.MUL_ASSIGN: token.QUO_ASSIGN,
		token.QUO_ASSIGN: token.MUL_ASSIGN, token.REM_ASSIGN: token.MUL_ASSIGN,
	},
	"INVERT_NEGATIVES":    {token.SUB: token.ADD},
	"INCREMENT_DECREMENT": {token.INC: token.DEC, token.DEC: token.INC},
}

func main() {
	os.Exit(run())
}

func run() int {
	if len(os.Args) != 5 {
		fmt.Fprintln(os.Stderr, "usage: coverage-mutants-hand-apply <file> <line> <col> <MUTATOR>")
		return 1
	}
	path, mutator := os.Args[1], os.Args[4]
	line, errL := strconv.Atoi(os.Args[2])
	col, errC := strconv.Atoi(os.Args[3])
	table, known := swaps[mutator]
	if errL != nil || errC != nil || !known {
		fmt.Fprintln(os.Stderr, "coverage-mutants-hand-apply: bad line, column or mutator")
		return 1
	}
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, nil, parser.ParseComments)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	at := func(p token.Pos) bool {
		pos := fset.Position(p)
		return pos.Line == line && pos.Column == col
	}
	applied := false
	ast.Inspect(file, func(n ast.Node) bool {
		if applied {
			return false
		}
		switch x := n.(type) {
		case *ast.BinaryExpr:
			if to, ok := table[x.Op]; ok && at(x.OpPos) {
				x.Op, applied = to, true
			}
		case *ast.UnaryExpr:
			if to, ok := table[x.Op]; ok && at(x.OpPos) {
				x.Op, applied = to, true
			}
		case *ast.AssignStmt:
			if to, ok := table[x.Tok]; ok && at(x.TokPos) {
				x.Tok, applied = to, true
			}
		case *ast.IncDecStmt:
			if to, ok := table[x.Tok]; ok && at(x.TokPos) {
				x.Tok, applied = to, true
			}
		}
		return true
	})
	if !applied {
		fmt.Fprintf(os.Stderr, "coverage-mutants-hand-apply: no %s at %s:%d:%d\n", mutator, path, line, col)
		return 3
	}
	out, err := os.Create(path)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	cfg := printer.Config{Mode: printer.UseSpaces | printer.TabIndent, Tabwidth: 8}
	if err = cfg.Fprint(out, fset, file); err != nil {
		_ = out.Close()
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if err = out.Close(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}
