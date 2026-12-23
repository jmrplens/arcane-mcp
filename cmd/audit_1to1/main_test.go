// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/inventory"
	"github.com/jmrplens/arcane-mcp/v3/internal/openapi"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

func TestRealMain_VendoredInventory_Parity(t *testing.T) {
	var out, errb bytes.Buffer
	if code := realMain(nil, &out, &errb); code != 0 {
		t.Fatalf("code = %d\n%s%s", code, out.String(), errb.String())
	}
	if !strings.Contains(out.String(), "OK: 1:1 parity") || !strings.Contains(out.String(), "OpenAPI operations") {
		t.Fatalf("output = %q", out.String())
	}
}

func TestRealMain_Markdown_Table(t *testing.T) {
	var out bytes.Buffer
	if code := realMain([]string{"-markdown"}, &out, &bytes.Buffer{}); code != 0 {
		t.Fatalf("code = %d", code)
	}
	md := out.String()
	for _, want := range []string{
		"| Action | Arcane route | Source | Meta tool | Individual tool | Kind |",
		"| `container.delete` | `DELETE /api/agents/{id}/containers/{containerId}` | openapi:delete-container | `arcane_container` | `arcane_container_delete` | destructive |",
		"| `container.list` | `GET /api/agents/{id}/containers` | openapi:list-containers | `arcane_container` | `arcane_container_list` | read |",
		"| write |",
		"route:ws-container-logs",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("markdown lacks %q", want)
		}
	}
}

func TestRealMain_BadFlag_ExitsTwo(t *testing.T) {
	var errb bytes.Buffer
	if code := realMain([]string{"-nope"}, &bytes.Buffer{}, &errb); code != 2 {
		t.Fatalf("code = %d", code)
	}
}

const miniSpec = `{"paths":{
  "/a": {"get": {"operationId": "list-a"}},
  "/a/{id}": {"get": {"operationId": "get-a"}, "delete": {"operationId": "delete-a"}}
}}`

func action(id, opID string) toolutil.ActionSpec {
	domain, act, _ := strings.Cut(id, ".")
	return toolutil.ActionSpec{
		ID: id, Domain: domain, Action: act, OperationID: opID, Title: "T", Description: "D",
		InputSchema: map[string]any{"type": "object"},
		Handler: func(context.Context, *toolutil.Deps, *toolutil.ActionSpec, map[string]any) (*toolutil.Result, error) {
			return nil, nil
		},
	}
}

func TestAuditOf_Gaps_Reported(t *testing.T) {
	spec, err := openapi.Parse([]byte(miniSpec))
	if err != nil {
		t.Fatal(err)
	}
	inv, err := inventory.LoadFrom(spec,
		[]byte("list-a: {domain: x, action: list}\nget-a: {domain: x, action: get}\ndelete-a: {domain: x, action: delete}\n"),
		[]byte("routes:\n  - {id: ws-logs, method: GET, path: /ws/logs, domain: x, action: logs, params: []}\n  - {id: ws-gone, method: GET, path: /ws/gone, domain: x, action: gone, params: []}\n  - {id: tunnel, method: GET, path: /tunnel}\n"),
		[]byte("allow:\n  - {id: tunnel, reason: wire protocol}\n"),
	)
	if err != nil {
		t.Fatalf("LoadFrom: %v", err)
	}
	long := "y." + strings.Repeat("a", 70)
	destructive := action("x.list", "list-a")
	destructive.Mutating, destructive.Destructive = true, true
	cat, err := actioncatalog.Build([]toolutil.ActionSpec{
		destructive,
		action("x.get", "not-get-a"),
		action("x.logs", "ws-logs"),
		action("x.orphan", "orphan"),
		action(long, "long"),
	}, actioncatalog.Options{})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	r := auditOf(inv, cat)
	if r.Operations != 3 || r.ExtraRoutes != 3 || r.Allowlisted != 1 || r.Actions != 5 || r.Domains != 2 {
		t.Fatalf("counts = %+v", r)
	}
	want := []string{
		"operation delete-a (DELETE /a/{id}) maps to x.delete, which is not in the catalog",
		"x.get declares OperationID not-get-a, expected get-a",
		"extra route ws-gone (GET /ws/gone) maps to x.gone, which is not in the catalog",
		"catalog action x.orphan covers no Arcane route",
		"exceeds 64 characters",
	}
	all := strings.Join(r.Gaps, "\n")
	for _, w := range want {
		if !strings.Contains(all, w) {
			t.Errorf("gaps lack %q:\n%s", w, all)
		}
	}
	var out bytes.Buffer
	if code := r.Print(&out); code != 1 || !strings.Contains(out.String(), "GAPS:\n  - ") {
		t.Fatalf("Print = %d\n%s", code, out.String())
	}
	if md := r.Markdown(); !strings.Contains(md, "| `x.list` | `GET /api/a` | openapi:list-a | `arcane_x` | `arcane_x_list` | destructive |") {
		t.Fatalf("markdown = %s", md)
	}
}

// TestAuditOf_AllowlistedOperation_CountedNotAGap allowlists a HEAD twin by
// its operationId: it is counted, needs no action and is no gap, and an
// entry naming an operation the spec no longer has, or one that is also
// mapped, stops the audit before it runs.
func TestAuditOf_AllowlistedOperation_CountedNotAGap(t *testing.T) {
	spec, err := openapi.Parse([]byte(`{"paths":{
  "/a": {"get": {"operationId": "list-a"}, "head": {"operationId": "list-a-head"}}
}}`))
	if err != nil {
		t.Fatal(err)
	}
	actions := []byte("list-a: {domain: x, action: list}\n")
	inv, err := inventory.LoadFrom(spec, actions, []byte("routes: []\n"),
		[]byte("allow:\n  - {id: list-a-head, reason: HEAD twin of list-a}\n"))
	if err != nil {
		t.Fatalf("LoadFrom: %v", err)
	}
	cat, err := actioncatalog.Build([]toolutil.ActionSpec{action("x.list", "list-a")}, actioncatalog.Options{})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	r := auditOf(inv, cat)
	if len(r.Gaps) != 0 || r.Operations != 2 || r.AllowlistedOps != 1 || r.Allowlisted != 0 {
		t.Fatalf("report = %+v", r)
	}
	var out bytes.Buffer
	if code := r.Print(&out); code != 0 || !strings.Contains(out.String(), ": 2 OpenAPI operations (1 allowlisted), 0 extra routes (0 allowlisted)") {
		t.Fatalf("Print = %d\n%s", code, out.String())
	}
	if strings.Contains(r.Markdown(), "list-a-head") {
		t.Fatalf("an allowlisted operation is in the inventory table:\n%s", r.Markdown())
	}

	for name, c := range map[string]struct{ actions, allow, want string }{
		"stale": {
			string(actions), "allow:\n  - {id: list-a-head, reason: twin}\n  - {id: gone-head, reason: twin}\n",
			`names "gone-head", which is neither an extra route nor an operation of the vendored spec: a stale entry`,
		},
		"mapped too": {
			string(actions) + "list-a-head: {domain: x, action: list_head}\n", "allow:\n  - {id: list-a-head, reason: twin}\n",
			`operation "list-a-head" (HEAD /a) is both mapped in api/actions.yaml and allowlisted`,
		},
	} {
		if _, loadErr := inventory.LoadFrom(spec, []byte(c.actions), []byte("routes: []\n"), []byte(c.allow)); loadErr == nil || !strings.Contains(loadErr.Error(), c.want) {
			t.Errorf("%s: err = %v, want %q", name, loadErr, c.want)
		}
	}
}
