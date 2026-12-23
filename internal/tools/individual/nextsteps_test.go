// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package individual_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/individual"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// nextStepsCatalog is widget.get, whose results suggest widget.list and
// widget.delete, plus widget.update (mutating) and widget.fail (an error).
func nextStepsCatalog(t *testing.T) *actioncatalog.Catalog {
	t.Helper()
	ok := func(context.Context, *toolutil.Deps, *toolutil.ActionSpec, map[string]any) (*toolutil.Result, error) {
		return &toolutil.Result{Data: map[string]any{"id": "w1", "name": "one"}}, nil
	}
	mk := func(act, title string, mutating, destructive bool) toolutil.ActionSpec {
		return toolutil.ActionSpec{
			ID: "widget." + act, Domain: "widget", Action: act, OperationID: "op-" + act, Title: title, Description: title + ".",
			Mutating: mutating, Destructive: destructive, InputSchema: map[string]any{"type": "object"}, Handler: ok,
			OutputSchema: toolutil.AnswerOutputSchema(),
		}
	}
	get := mk("get", "Get a widget", false, false)
	get.NextSteps = []string{"List the others with `widget.list`."}
	get.RelatedActions = []string{"widget.delete"}
	update := mk("update", "Update a widget", true, false)
	update.RelatedActions = []string{"widget.get"}
	fail := mk("fail", "Fail", false, false)
	fail.RelatedActions = []string{"widget.get"}
	fail.Handler = func(context.Context, *toolutil.Deps, *toolutil.ActionSpec, map[string]any) (*toolutil.Result, error) {
		return nil, errors.New("boom")
	}
	cat, err := actioncatalog.Build([]toolutil.ActionSpec{
		get, update, fail, mk("list", "List widgets", false, false), mk("delete", "Delete a widget", true, true),
	}, actioncatalog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	return cat
}

func connectPolicy(t *testing.T, cat *actioncatalog.Catalog, policy toolutil.Policy) *mcp.ClientSession {
	t.Helper()
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "test"}, nil)
	if err := individual.Register(server, cat, &toolutil.Deps{}, policy); err != nil {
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

// callFor is the call of a widget action on this surface.
var callFor = func(a string) *mcp.CallToolParams {
	return &mcp.CallToolParams{Name: "arcane_widget_" + a, Arguments: map[string]any{}}
}

// textOf joins a result's text blocks.
func textOf(res *mcp.CallToolResult) string {
	var b strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	return b.String()
}

func TestRegister_NextStepsSpelledForTheSurface(t *testing.T) {
	quiet := toolutil.Policy{Audit: toolutil.AuditOptions{Disabled: true}}
	safe := quiet
	safe.SafeMode = true
	tests := []struct {
		name    string
		policy  toolutil.Policy
		action  string
		isError bool
		want    []string // empty: no Next steps section
	}{
		{"successful read", quiet, "get", false, []string{"- List the others with `arcane_widget_list`.", "- `arcane_widget_delete`: Delete a widget (destructive: needs confirm)"}},
		{"safe-mode preview", safe, "update", true, nil},
		{"error", quiet, "fail", true, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cs := connectPolicy(t, nextStepsCatalog(t), tt.policy)
			res, err := cs.CallTool(context.Background(), callFor(tt.action))
			if err != nil {
				t.Fatal(err)
			}
			text := textOf(res)
			if res.IsError != tt.isError {
				t.Fatalf("IsError = %v: %q", res.IsError, text)
			}
			if len(tt.want) == 0 {
				if strings.Contains(text, "Next steps") {
					t.Fatalf("unexpected next steps:\n%s", text)
				}
				return
			}
			_, section, found := strings.Cut(text, "### Next steps\n\n")
			if !found {
				t.Fatalf("no next steps:\n%s", text)
			}
			if got := strings.TrimSpace(section); got != strings.Join(tt.want, "\n") {
				t.Fatalf("next steps:\n%s\nwant:\n%s", got, strings.Join(tt.want, "\n"))
			}
		})
	}
}
