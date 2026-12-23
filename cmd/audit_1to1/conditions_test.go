// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

// Cases for conditions gobco reported as evaluated only one way
// (make coverage-conditions PKG=./cmd/audit_1to1).

import (
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/inventory"
	"github.com/jmrplens/arcane-mcp/v3/internal/openapi"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

func TestAuditOf_RoutesOfOneAction_OrderedByRoute(t *testing.T) {
	post := "  - {id: sym-post, method: POST, path: /sym, domain: x, action: sym, params: []}\n"
	get := "  - {id: sym-get, method: GET, path: /sym, domain: x, action: sym, params: []}\n"
	// Whichever is declared first, the table lists GET before POST.
	for name, routes := range map[string]string{"POST first": post + get, "GET first": get + post} {
		t.Run(name, func(t *testing.T) { auditRouteOrder(t, routes) })
	}
}

func auditRouteOrder(t *testing.T, routes string) {
	t.Helper()
	spec, err := openapi.Parse([]byte(miniSpec))
	if err != nil {
		t.Fatal(err)
	}
	inv, err := inventory.LoadFrom(spec,
		[]byte("list-a: {domain: x, action: list}\nget-a: {domain: x, action: get}\ndelete-a: {domain: x, action: delete}\n"),
		[]byte("routes:\n"+routes),
		[]byte("allow: []\n"),
	)
	if err != nil {
		t.Fatalf("LoadFrom: %v", err)
	}
	cat, err := actioncatalog.Build([]toolutil.ActionSpec{
		action("x.list", "list-a"), action("x.get", "get-a"), action("x.delete", "delete-a"), action("x.sym", "sym-get"),
	}, actioncatalog.Options{})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	r := auditOf(inv, cat)
	if len(r.Gaps) != 0 {
		t.Fatalf("gaps = %v", r.Gaps)
	}
	md := r.Markdown()
	get, post := strings.Index(md, "`GET /api/sym`"), strings.Index(md, "`POST /api/sym`")
	if get < 0 || post < 0 || get > post {
		t.Fatalf("markdown rows out of order:\n%s", md)
	}
	if x := strings.Index(md, "`x.delete`"); x < 0 || x > strings.Index(md, "`x.get`") {
		t.Fatalf("actions out of ID order:\n%s", md)
	}
}

func TestSurfaceCheck_ToolNameLengthBoundary(t *testing.T) {
	// arcane_ + domain + _ + action: 7 + 1 + 1 + n characters.
	at := action("x."+strings.Repeat("a", 64-9), "op")
	over := action("x."+strings.Repeat("a", 65-9), "op")
	if err := surfaceCheck(&at); err != nil {
		t.Fatalf("64-character tool name refused: %v", err)
	}
	if err := surfaceCheck(&over); err == nil || !strings.Contains(err.Error(), "exceeds 64 characters") {
		t.Fatalf("65-character tool name: err = %v", err)
	}
}
