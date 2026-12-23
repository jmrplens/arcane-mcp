// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package meta_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/jsontree"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/meta"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

func noop(context.Context, *toolutil.Deps, *toolutil.ActionSpec, map[string]any) (*toolutil.Result, error) {
	return &toolutil.Result{Text: "ran"}, nil
}

type flags struct{ mutating, destructive, idempotent bool }

func action(id, title string, f flags, required ...string) *toolutil.ActionSpec {
	domain, act, _ := strings.Cut(id, ".")
	schema := map[string]any{"type": "object"}
	if len(required) > 0 {
		props := map[string]any{}
		req := make([]any, len(required))
		for i, r := range required {
			props[r] = map[string]any{"type": "string"}
			req[i] = r
		}
		schema["properties"], schema["required"] = props, req
	}
	return &toolutil.ActionSpec{
		ID: id, Domain: domain, Action: act, OperationID: "op-" + act, Title: title, Description: title,
		Mutating: f.mutating, Destructive: f.destructive, Idempotent: f.idempotent,
		InputSchema: schema, Handler: noop,
	}
}

func TestTool_Annotations_AggregateOverActions(t *testing.T) {
	ro := flags{idempotent: true}
	tests := []struct {
		name                              string
		actions                           []*toolutil.ActionSpec
		readOnly, destructive, idempotent bool
	}{
		{"all read-only and idempotent", []*toolutil.ActionSpec{action("w.get", "Get", ro), action("w.list", "List", ro)}, true, false, true},
		{"one mutating", []*toolutil.ActionSpec{action("w.get", "Get", ro), action("w.start", "Start", flags{mutating: true, idempotent: true})}, false, false, true},
		{"one destructive", []*toolutil.ActionSpec{action("w.delete", "Delete", flags{mutating: true, destructive: true, idempotent: true}), action("w.get", "Get", ro)}, false, true, true},
		{"one not idempotent", []*toolutil.ActionSpec{action("w.get", "Get", ro), action("w.list", "List", flags{})}, true, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tool := meta.Tool("swarm_widget", tt.actions)
			a := tool.Annotations
			if a.ReadOnlyHint != tt.readOnly || *a.DestructiveHint != tt.destructive || a.IdempotentHint != tt.idempotent || !*a.OpenWorldHint {
				t.Fatalf("annotations = %+v", a)
			}
			if tool.Name != "arcane_swarm_widget" || tool.Title != "Arcane swarm widget" || a.Title != tool.Title {
				t.Fatalf("name=%q title=%q", tool.Name, tool.Title)
			}
			schema := jsontree.Obj(t, tool.InputSchema)
			enum := jsontree.Arr(t, schema, "properties", "action", "enum")
			if len(enum) != len(tt.actions) || enum[0] != tt.actions[0].Action {
				t.Fatalf("enum = %v", enum)
			}
		})
	}
}

func TestDescription_ListsActionsWithMarkers(t *testing.T) {
	got := meta.Description("swarm_widget", []*toolutil.ActionSpec{
		action("w.delete", "Delete a widget.", flags{mutating: true, destructive: true}, "widgetId"),
		action("w.get", "Get a widget", flags{}, "widgetId", "environmentId"),
		action("w.start", "Start", flags{mutating: true}),
	})
	want := "Arcane swarm widget actions. Call with {\"action\": ..., \"params\": {...}}. Destructive actions also need top-level \"confirm\": true. environmentId defaults to the configured environment where an action's description says so, and is otherwise a filter sent only when given. " + accessLegend + "\n" +
		"- delete: Delete a widget (widgetId) [destructive]\n" +
		"- get: Get a widget (widgetId, environmentId) [read-only]\n" +
		"- start: Start"
	if got != want {
		t.Fatalf("Description =\n%q\nwant\n%q", got, want)
	}
}

// accessLegend is the sentence of a meta description that explains the
// access brackets (D59).
const accessLegend = "The last bracket is the Arcane access it needs."

// Each action's line ends with its access tag, after its kind, and an
// action without one (a spec built outside the catalog) has none.
func TestDescription_AccessTags(t *testing.T) {
	del := action("w.delete", "Delete a widget.", flags{mutating: true, destructive: true}, "widgetId")
	del.Access = toolutil.Access{Class: toolutil.AccessPermission, Permissions: []toolutil.Permission{{Name: "widgets:delete", Scope: "environment", Resolved: toolutil.ResolvedEnvironment}}, Credentials: []string{toolutil.CredentialAPIKey, toolutil.CredentialEnvironmentToken, toolutil.CredentialSession}}
	pub := action("w.config", "Widget config", flags{})
	pub.Access = toolutil.Access{Class: toolutil.AccessPublic}
	got := meta.Description("swarm_widget", []*toolutil.ActionSpec{del, pub, action("w.start", "Start", flags{mutating: true})})
	for _, line := range []string{
		"\n- delete: Delete a widget (widgetId) [destructive] [widgets:delete]\n",
		"\n- config: Widget config [read-only] [no auth]\n",
		"\n- start: Start",
	} {
		if !strings.Contains(got, line) {
			t.Errorf("Description lacks %q:\n%s", line, got)
		}
	}
	if strings.HasSuffix(got, "]") {
		t.Errorf("an action without access got a bracket:\n%s", got)
	}
}

// arcaneFake records the requests it answers with an empty success.
type arcaneFake struct {
	mu   sync.Mutex
	hits []string
}

func newArcane(t *testing.T) (*arcaneFake, *toolutil.Deps) {
	t.Helper()
	f := &arcaneFake{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.hits = append(f.hits, r.Method+" "+r.URL.Path)
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"success":true,"data":[]}`)
	}))
	t.Cleanup(srv.Close)
	c, err := arcane.New(arcane.Options{BaseURL: srv.URL, APIKey: "k"})
	if err != nil {
		t.Fatal(err)
	}
	return f, &toolutil.Deps{Client: c, EnvironmentID: "0"}
}

func connect(t *testing.T, cat *actioncatalog.Catalog, deps *toolutil.Deps) *mcp.ClientSession {
	t.Helper()
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "test"}, nil)
	meta.Register(server, cat, deps, toolutil.Policy{})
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

func catalog(t *testing.T, specs ...*toolutil.ActionSpec) *actioncatalog.Catalog {
	t.Helper()
	list := make([]toolutil.ActionSpec, len(specs))
	for i, s := range specs {
		list[i] = *s
	}
	cat, err := actioncatalog.Build(list, actioncatalog.Options{})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return cat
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

func TestRegister_OneToolPerDomain(t *testing.T) {
	_, deps := newArcane(t)
	cat := catalog(t, action("widget.get", "Get", flags{}), action("widget.list", "List", flags{}), action("gadget.list", "List", flags{}))
	cs := connect(t, cat, deps)
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	var names []string
	for _, tl := range res.Tools {
		names = append(names, tl.Name)
	}
	if strings.Join(names, ",") != "arcane_gadget,arcane_widget" {
		t.Fatalf("tools = %v", names)
	}
}

func TestHandler_ResolvesActionAndDispatches(t *testing.T) {
	ran := map[string]int{}
	var mu sync.Mutex
	counting := func(_ context.Context, _ *toolutil.Deps, s *toolutil.ActionSpec, _ map[string]any) (*toolutil.Result, error) {
		mu.Lock()
		ran[s.ID]++
		mu.Unlock()
		return &toolutil.Result{Text: "ran " + s.ID}, nil
	}
	get := action("widget.get", "Get", flags{}, "widgetId")
	get.Handler = counting
	del := action("widget.delete", "Delete", flags{mutating: true, destructive: true})
	del.Handler = counting
	other := action("gadget.list", "List", flags{})
	other.Handler = counting
	_, deps := newArcane(t)
	cs := connect(t, catalog(t, get, del, other), deps)

	tests := []struct {
		name    string
		tool    string
		args    any
		isError bool
		want    string
	}{
		{"short action name", "arcane_widget", map[string]any{"action": "get", "params": map[string]any{"widgetId": "w1"}}, false, "ran widget.get"},
		{"padded action name", "arcane_widget", map[string]any{"action": " get ", "params": map[string]any{"widgetId": "w1"}}, false, "ran widget.get"},
		{"canonical ID", "arcane_widget", map[string]any{"action": "widget.get", "params": map[string]any{"widgetId": "w1"}}, false, "ran widget.get"},
		{"individual tool name", "arcane_widget", map[string]any{"action": "arcane_widget_get", "params": map[string]any{"widgetId": "w1"}}, false, "ran widget.get"},
		{"another domain's action", "arcane_widget", map[string]any{"action": "gadget.list"}, true, `unknown widget action "gadget.list". Valid actions: delete, get.`},
		{"unknown action", "arcane_widget", map[string]any{"action": "zap"}, true, `unknown widget action "zap". Valid actions: delete, get.`},
		{"no arguments", "arcane_widget", nil, true, `unknown widget action "". Valid actions: delete, get.`},
		{"arguments not an object", "arcane_widget", []any{1, 2}, true, "arguments must be {action, params, confirm}"},
		{"params validated", "arcane_widget", map[string]any{"action": "get"}, true, "invalid params for widget.get"},
		{"a parameter beside params", "arcane_widget", map[string]any{"action": "get", "widgetId": "w1"}, true, `and "widgetId" is not one of them: nothing was done. The action's parameters go inside params, as {"action": "get", "params": {"widgetId": ...}}, with confirm beside params.`},
		{"a stray key without an action", "arcane_widget", map[string]any{"widgetId": "w1"}, true, `{"action": "...", "params": {"widgetId": ...}}`},
		{"a stray key with an action of 64 bytes", "arcane_widget", map[string]any{"action": strings.Repeat("b", 64), "x": 1}, true, `{"action": "` + strings.Repeat("b", 64) + `", "params"`},
		{"a stray key with a long action", "arcane_widget", map[string]any{"action": strings.Repeat("a", 65), "x\u00e9": 1}, true, `"x\u00e9" is not one of them`},
		{"two stray keys", "arcane_widget", map[string]any{"action": "get", "params": map[string]any{"widgetId": "w1"}, "widgetId": "w1", "env": "0"}, true, `and "env", "widgetId" are not among them: nothing was done. The action's parameters go inside params, as {"action": "get", "params": {"env": ...}}`},
		{"params spelled in another case", "arcane_widget", map[string]any{"action": "get", "Params": map[string]any{"widgetId": "w1"}}, true, `"Params" is not one of them: nothing was done. Keys are case-sensitive: write params, not "Params". The action's parameters go inside params, as {"action": "get", "params": {...}}, with confirm beside params.`},
		{"confirm misspelled beside a parameter", "arcane_widget", map[string]any{"action": "delete", "CONFIRM": true, "widgetId": "w1"}, true, `Keys are case-sensitive: write confirm, not "CONFIRM". The action's parameters go inside params, as {"action": "delete", "params": {"widgetId": ...}}`},
		{"two keys misspelled", "arcane_widget", map[string]any{"Action": "get", "Params": map[string]any{}}, true, `Keys are case-sensitive: write action, not "Action", and params, not "Params". The action's parameters go inside params, as {"action": "get", "params": {...}}`},
		{"an action that is no string", "arcane_widget", map[string]any{"action": 5}, true, "arguments must be {action, params, confirm}: json: cannot unmarshal number"},
		{"a stray confirmed destructive call", "arcane_widget", map[string]any{"action": "delete", "confirm": true, "force": true}, true, `"force" is not one of them`},
		{"destructive needs confirm", "arcane_widget", map[string]any{"action": "delete"}, true, "is destructive"},
		{"destructive confirmed", "arcane_widget", map[string]any{"action": "delete", "confirm": true}, false, "ran widget.delete"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: tt.tool, Arguments: tt.args})
			if err != nil {
				t.Fatalf("CallTool: %v", err)
			}
			got := resultText(res)
			if res.IsError != tt.isError || !strings.Contains(got, tt.want) {
				t.Fatalf("IsError=%v text=%q, want %v containing %q", res.IsError, got, tt.isError, tt.want)
			}
		})
	}
	if ran["gadget.list"] != 0 || ran["widget.delete"] != 1 {
		t.Fatalf("another domain's action or a refused call ran: %v", ran)
	}
}

func TestHandler_NotFound_HintNamesListAction(t *testing.T) {
	notFound := func(context.Context, *toolutil.Deps, *toolutil.ActionSpec, map[string]any) (*toolutil.Result, error) {
		return nil, &arcane.APIError{Status: http.StatusNotFound}
	}
	get := action("widget.get", "Get", flags{})
	get.Handler = notFound
	_, deps := newArcane(t)
	cs := connect(t, catalog(t, get, action("widget.list", "List", flags{})), deps)
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "arcane_widget", Arguments: map[string]any{"action": "get"}})
	if err != nil {
		t.Fatalf("CallTool: %v", err)
	}
	if got := resultText(res); !res.IsError || !strings.Contains(got, "Use widget.list to find valid IDs") {
		t.Fatalf("text = %q", got)
	}
}

func TestHandler_GenericAction_ReachesArcane(t *testing.T) {
	f, deps := newArcane(t)
	cat, err := actioncatalog.Build([]toolutil.ActionSpec{{
		ID: "widget.list", Domain: "widget", Action: "list", OperationID: "list-widgets", Title: "List", Description: "List.",
		InputSchema: map[string]any{"type": "object"},
		Handler: toolutil.RequestHandler(func(*toolutil.Deps, map[string]any) (arcane.Request, error) {
			return arcane.Request{Path: "/widgets"}, nil
		}),
	}}, actioncatalog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	cs := connect(t, cat, deps)
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "arcane_widget", Arguments: map[string]any{"action": "list"}})
	if err != nil || res.IsError {
		t.Fatalf("CallTool = %v, %v", res, err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.hits) != 1 || f.hits[0] != "GET /api/widgets" {
		t.Fatalf("Arcane saw %v", f.hits)
	}
}

// Output schemas (D59): every meta tool declares the dispatch schema, and
// with output schemas off none does.
func TestRegister_OutputSchemas_OnAndOff(t *testing.T) {
	cat := catalog(t, action("widget.get", "Get", flags{}), action("gadget.list", "List", flags{}))
	want, err := json.Marshal(toolutil.DispatchOutputSchema())
	if err != nil {
		t.Fatal(err)
	}
	for _, off := range []bool{false, true} {
		res, listErr := connectPolicy(t, cat, toolutil.Policy{NoOutputSchemas: off}).ListTools(context.Background(), nil)
		if listErr != nil || len(res.Tools) != 2 {
			t.Fatalf("ListTools: %v %v", res, listErr)
		}
		for _, tl := range res.Tools {
			got, marshalErr := json.Marshal(tl.OutputSchema)
			if marshalErr != nil {
				t.Fatal(marshalErr)
			}
			if off != (tl.OutputSchema == nil) || (!off && !bytes.Equal(got, want)) {
				t.Errorf("off=%v: %s output schema %s", off, tl.Name, got)
			}
		}
	}
}
