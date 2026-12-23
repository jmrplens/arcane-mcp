// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package individual_test

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// On the individual surface a withheld action has no tool: tools/list does
// not offer it and a call to its name is the SDK's unknown-tool protocol
// error, answered before any handler of this server runs, so no audit
// record is written (unlike dynamic and meta, which refuse with the reason).
func TestRegister_WithheldActionHasNoTool(t *testing.T) {
	ok := func(context.Context, *toolutil.Deps, *toolutil.ActionSpec, map[string]any) (*toolutil.Result, error) {
		return &toolutil.Result{Text: "ran"}, nil
	}
	mk := func(act string, mutating bool) toolutil.ActionSpec {
		return toolutil.ActionSpec{
			ID: "widget." + act, Domain: "widget", Action: act, OperationID: "op-" + act, Title: act, Description: act + ".",
			Mutating: mutating, InputSchema: map[string]any{"type": "object"}, Handler: ok,
			OutputSchema: toolutil.AnswerOutputSchema(),
		}
	}
	cat, err := actioncatalog.Build([]toolutil.ActionSpec{mk("get", false), mk("list", false), mk("update", true)},
		actioncatalog.Options{ReadOnly: true, Exclude: []string{"widget.list"}})
	if err != nil {
		t.Fatal(err)
	}
	var log bytes.Buffer
	cs := connectEliciting(t, cat, "accept", &log)
	ctx := context.Background()
	tools, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	var names []string
	for _, tool := range tools.Tools {
		names = append(names, tool.Name)
	}
	if len(names) != 1 || names[0] != "arcane_widget_get" {
		t.Fatalf("tools = %v, want only arcane_widget_get", names)
	}
	for _, name := range []string{"arcane_widget_update", "arcane_widget_list"} {
		_, callErr := cs.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: map[string]any{}})
		if callErr == nil || !strings.Contains(callErr.Error(), "unknown tool") {
			t.Errorf("CallTool(%s) error = %v, want the unknown-tool protocol error", name, callErr)
		}
	}
	if log.Len() != 0 {
		t.Fatalf("audit log = %q, want nothing for calls no handler received", log.String())
	}
}
