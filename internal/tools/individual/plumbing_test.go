// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package individual_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/individual"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// connectEliciting connects a client that answers every elicitation with
// answer, to a surface whose audit log goes to log.
func connectEliciting(t *testing.T, cat *actioncatalog.Catalog, answer string, log *bytes.Buffer) *mcp.ClientSession {
	t.Helper()
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "test"}, nil)
	policy := toolutil.Policy{Audit: toolutil.AuditOptions{Logger: slog.New(slog.NewJSONHandler(log, nil))}}
	if err := individual.Register(server, cat, &toolutil.Deps{}, policy); err != nil {
		t.Fatal(err)
	}
	st, ct := mcp.NewInMemoryTransports()
	ctx := context.Background()
	ss, err := server.Connect(ctx, st, nil)
	if err != nil {
		t.Fatalf("server connect: %v", err)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "c", Version: "test"}, &mcp.ClientOptions{
		ElicitationHandler: func(context.Context, *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
			return &mcp.ElicitResult{Action: answer}, nil
		},
	})
	cs, err := client.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() {
		_ = cs.Close()
		_ = ss.Wait()
	})
	return cs
}

func lastRecord(t *testing.T, log *bytes.Buffer) map[string]any {
	t.Helper()
	lines := strings.Split(strings.TrimSpace(log.String()), "\n")
	var rec map[string]any
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &rec); err != nil {
		t.Fatalf("audit record %q: %v", lines[len(lines)-1], err)
	}
	return rec
}

func TestHandler_ElicitsAndAudits(t *testing.T) {
	tests := []struct {
		name    string
		answer  string
		args    any
		wantRun bool
		want    map[string]any
	}{
		{
			"accepted", "accept",
			map[string]any{"widgetId": "w"},
			true,
			map[string]any{"surface": "individual", "tool": "arcane_widget_delete", "action": "widget.delete", "outcome": "ok", "confirmed": "user"},
		},
		{
			"declined", "decline",
			map[string]any{"widgetId": "w"},
			false,
			map[string]any{"outcome": "declined", "reason": "decline"},
		},
		{
			"arguments not an object", "accept",
			[]any{1},
			false,
			map[string]any{"surface": "individual", "action": "widget.delete", "outcome": "refused", "reason": "bad_arguments"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := &recorder{}
			s := spec("widget.delete", true, rec.handle)
			cat, err := actioncatalog.Build([]toolutil.ActionSpec{s}, actioncatalog.Options{})
			if err != nil {
				t.Fatal(err)
			}
			var log bytes.Buffer
			cs := connectEliciting(t, cat, tt.answer, &log)
			res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "arcane_widget_delete", Arguments: tt.args})
			if err != nil {
				t.Fatal(err)
			}
			if ran := len(rec.args) == 1; ran != tt.wantRun {
				t.Fatalf("ran = %v: %q", ran, resultText(res))
			}
			got := lastRecord(t, &log)
			for k, v := range tt.want {
				if got[k] != v {
					t.Fatalf("%s = %v, want %v (record %v)", k, got[k], v, got)
				}
			}
		})
	}
}
