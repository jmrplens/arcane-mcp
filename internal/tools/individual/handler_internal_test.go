// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package individual

import (
	"context"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// A call that carries no arguments at all (a client may leave them out;
// the Go client sends {}) runs the action with no parameters, rather than
// failing as arguments that do not decode.
func TestHandler_NoArgumentsAtAll(t *testing.T) {
	var got map[string]any
	spec := toolutil.ActionSpec{
		ID: "widget.list", Domain: "widget", Action: "list", OperationID: "op-list", Title: "List", Description: "List",
		InputSchema: map[string]any{"type": "object"},
		Handler: func(_ context.Context, _ *toolutil.Deps, _ *toolutil.ActionSpec, args map[string]any) (*toolutil.Result, error) {
			got = args
			return &toolutil.Result{Text: "ran"}, nil
		},
		OutputSchema: toolutil.AnswerOutputSchema(),
	}
	cat, err := actioncatalog.Build([]toolutil.ActionSpec{spec}, actioncatalog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	s, _ := cat.Lookup("widget.list")
	h := handler(s, &toolutil.Deps{}, toolutil.Policy{}, nil, renderOptions(cat))
	res, err := h(context.Background(), &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Name: "arcane_widget_list"}})
	if err != nil {
		t.Fatal(err)
	}
	if res.IsError || got == nil || len(got) != 0 {
		t.Fatalf("answer %+v, args %v", res.Content, got)
	}
}
