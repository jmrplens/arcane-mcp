// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package meta

import (
	"context"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// A call that carries no arguments at all (a client may leave them out;
// the Go client sends {}) is an empty input, answered as an unknown
// action, not as arguments that fail to decode.
func TestHandler_NoArgumentsAtAll(t *testing.T) {
	spec := toolutil.ActionSpec{
		ID: "widget.get", Domain: "widget", Action: "get", OperationID: "op-get", Title: "Get", Description: "Get",
		InputSchema: map[string]any{"type": "object"},
		Handler: func(context.Context, *toolutil.Deps, *toolutil.ActionSpec, map[string]any) (*toolutil.Result, error) {
			return &toolutil.Result{}, nil
		},
	}
	cat, err := actioncatalog.Build([]toolutil.ActionSpec{spec}, actioncatalog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	h := handler("widget", cat.ByDomain("widget"), cat, &toolutil.Deps{}, toolutil.Policy{}, nil, renderOptions(cat))
	res, err := h(context.Background(), &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Name: "arcane_widget"}})
	if err != nil {
		t.Fatal(err)
	}
	text, ok := res.Content[0].(*mcp.TextContent)
	if !ok || !res.IsError || !strings.HasPrefix(text.Text, `unknown widget action "".`) {
		t.Fatalf("answer = %+v", res.Content)
	}
}
