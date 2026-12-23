// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package individual_test

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/jsontree"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/individual"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// recorder is a handler that records the arguments it ran with.
type recorder struct {
	mu   sync.Mutex
	args []map[string]any
}

func (r *recorder) handle(_ context.Context, _ *toolutil.Deps, s *toolutil.ActionSpec, args map[string]any) (*toolutil.Result, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.args = append(r.args, args)
	return &toolutil.Result{Text: "ran " + s.ID}, nil
}

func spec(id string, destructive bool, h toolutil.Handler) toolutil.ActionSpec {
	domain, act, _ := strings.Cut(id, ".")
	return toolutil.ActionSpec{
		ID: id, Domain: domain, Action: act, OperationID: "op-" + act, Title: "T " + act, Description: "D " + act + ".",
		Mutating: destructive, Destructive: destructive, Idempotent: !destructive,
		InputSchema: map[string]any{
			"type":                 "object",
			"properties":           map[string]any{"widgetId": map[string]any{"type": "string"}},
			"additionalProperties": false,
		},
		Handler:      h,
		OutputSchema: toolutil.AnswerOutputSchema(),
	}
}

func TestTool_NonDestructive_SchemaAsDeclared(t *testing.T) {
	s := spec("widget.get", false, nil)
	tool := individual.Tool(&s)
	if tool.Name != "arcane_widget_get" || tool.Title != "T get" || !strings.HasPrefix(tool.Description, "D get.") {
		t.Fatalf("tool = %+v", tool)
	}
	props := jsontree.Obj(t, tool.InputSchema, "properties")
	if _, ok := props[individual.ConfirmProperty]; ok {
		t.Fatal("a non-destructive tool offers confirm")
	}
	a := tool.Annotations
	if !a.ReadOnlyHint || *a.DestructiveHint || !a.IdempotentHint || a.Title != "T get" {
		t.Fatalf("annotations = %+v", a)
	}
}

func TestTool_Destructive_AddsConfirmWithoutTouchingSpec(t *testing.T) {
	s := spec("widget.delete", true, nil)
	tool := individual.Tool(&s)
	schema := jsontree.Obj(t, tool.InputSchema)
	props := jsontree.Obj(t, schema, "properties")
	if c, ok := props[individual.ConfirmProperty].(map[string]any); !ok || c["type"] != "boolean" {
		t.Fatalf("confirm = %v", props[individual.ConfirmProperty])
	}
	if _, ok := props["widgetId"]; !ok || schema["additionalProperties"] != false || schema["type"] != "object" {
		t.Fatalf("schema = %v", schema)
	}
	if _, ok := jsontree.Obj(t, s.InputSchema, "properties")[individual.ConfirmProperty]; ok {
		t.Fatal("the spec's own schema gained confirm")
	}
	if a := tool.Annotations; a.ReadOnlyHint || !*a.DestructiveHint || a.IdempotentHint {
		t.Fatalf("annotations = %+v", a)
	}
	if !strings.Contains(tool.Description, "Destructive: requires confirm=true.") {
		t.Fatalf("description = %q", tool.Description)
	}

	bare := spec("widget.purge", true, nil)
	bare.InputSchema = map[string]any{"type": "object"}
	props = jsontree.Obj(t, individual.Tool(&bare).InputSchema, "properties")
	if len(props) != 1 || props[individual.ConfirmProperty] == nil {
		t.Fatalf("schema without properties: props = %v", props)
	}
}

func connect(t *testing.T, cat *actioncatalog.Catalog) *mcp.ClientSession {
	t.Helper()
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "test"}, nil)
	if err := individual.Register(server, cat, &toolutil.Deps{}, toolutil.Policy{}); err != nil {
		t.Fatal(err)
	}
	st, ct := mcp.NewInMemoryTransports()
	ctx := context.Background()
	ss, err := server.Connect(ctx, st, nil)
	if err != nil {
		t.Fatalf("server connect: %v", err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "c", Version: "test"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() {
		_ = cs.Close()
		_ = ss.Wait()
	})
	return cs
}

func resultText(r *mcp.CallToolResult) string {
	var b strings.Builder
	for _, c := range r.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	return b.String()
}

func TestHandler_ConfirmHandledPerSafety(t *testing.T) {
	rec := &recorder{}
	notFound := func(context.Context, *toolutil.Deps, *toolutil.ActionSpec, map[string]any) (*toolutil.Result, error) {
		return nil, &arcane.APIError{Status: http.StatusNotFound}
	}
	cat, err := actioncatalog.Build([]toolutil.ActionSpec{
		spec("widget.get", false, rec.handle),
		spec("widget.delete", true, rec.handle),
		spec("widget.list", false, rec.handle),
		spec("gadget.get", false, notFound),
		spec("gadget.list", false, rec.handle),
	}, actioncatalog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	cs := connect(t, cat)
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil || len(res.Tools) != 5 {
		t.Fatalf("ListTools = %d tools, %v", len(res.Tools), err)
	}
	tests := []struct {
		name     string
		tool     string
		args     any
		isError  bool
		want     string
		wantArgs map[string]any
	}{
		{"read-only call", "arcane_widget_get", map[string]any{"widgetId": "w"}, false, "ran widget.get", map[string]any{"widgetId": "w"}},
		{"no arguments", "arcane_widget_list", nil, false, "ran widget.list", map[string]any{}},
		{"confirm on a non-destructive tool is an unknown parameter", "arcane_widget_get", map[string]any{"widgetId": "w", "confirm": true}, true, "invalid params for widget.get", nil},
		{"destructive without confirm", "arcane_widget_delete", map[string]any{"widgetId": "w"}, true, "is destructive", nil},
		{"destructive with confirm false", "arcane_widget_delete", map[string]any{"widgetId": "w", "confirm": false}, true, "is destructive", nil},
		{"destructive confirmed, confirm not passed on", "arcane_widget_delete", map[string]any{"widgetId": "w", "confirm": true}, false, "ran widget.delete", map[string]any{"widgetId": "w"}},
		{"arguments not an object", "arcane_widget_get", []any{1}, true, "arguments must be a JSON object", nil},
		{"not found hint names the list action", "arcane_gadget_get", map[string]any{}, true, "Use gadget.list to find valid IDs", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec.mu.Lock()
			before := len(rec.args)
			rec.mu.Unlock()
			res, callErr := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: tt.tool, Arguments: tt.args})
			if callErr != nil {
				t.Fatalf("CallTool: %v", callErr)
			}
			got := resultText(res)
			if res.IsError != tt.isError || !strings.Contains(got, tt.want) {
				t.Fatalf("IsError=%v text=%q, want %v containing %q", res.IsError, got, tt.isError, tt.want)
			}
			rec.checkRan(t, before, tt.wantArgs)
		})
	}
}

// checkRan checks that the handler ran once more than before calls, with
// want, or did not run when want is nil.
func (r *recorder) checkRan(t *testing.T, before int, want map[string]any) {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	if want == nil {
		if len(r.args) != before {
			t.Fatalf("handler ran with %v", r.args[len(r.args)-1])
		}
		return
	}
	if len(r.args) != before+1 {
		t.Fatal("handler did not run")
	}
	last := r.args[len(r.args)-1]
	if len(last) != len(want) || (len(last) > 0 && last["widgetId"] != want["widgetId"]) {
		t.Fatalf("handler args = %v, want %v", last, want)
	}
}

// confirm's description names the calls that need it on an action only
// some of whose calls are destructive, and is plain otherwise.
func TestTool_Destructive_ConfirmDescribedByCondition(t *testing.T) {
	always := spec("widget.delete", true, nil)
	conditional := spec("widget.reset", true, nil)
	conditional.InputSchema = map[string]any{
		"type":       "object",
		"properties": map[string]any{"hard": map[string]any{"type": "boolean"}},
	}
	conditional.DestructiveWhen = []toolutil.DestructiveCondition{{Param: "hard", Values: []any{true}}}
	for s, want := range map[*toolutil.ActionSpec]string{
		&always:      "Set to true to approve this destructive action. Without it nothing is done.",
		&conditional: "Set to true to approve a destructive call (when hard is true). Without it such a call does nothing. The other calls do not need it.",
	} {
		confirm := jsontree.Obj(t, individual.Tool(s).InputSchema, "properties", individual.ConfirmProperty)
		if confirm["description"] != want {
			t.Errorf("%s: confirm = %q, want %q", s.ID, confirm["description"], want)
		}
	}
}
