// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package meta_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/meta"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// connectEliciting connects a client that answers every elicitation with
// answer, to a surface whose audit log goes to log.
func connectEliciting(t *testing.T, cat *actioncatalog.Catalog, answer string, log *bytes.Buffer) *mcp.ClientSession {
	t.Helper()
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "test"}, nil)
	policy := toolutil.Policy{Audit: toolutil.AuditOptions{Logger: slog.New(slog.NewJSONHandler(log, nil))}}
	meta.Register(server, cat, &toolutil.Deps{}, policy)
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
			map[string]any{"action": "delete"},
			true,
			map[string]any{"surface": "meta", "tool": "arcane_widget", "action": "widget.delete", "outcome": "ok", "confirmed": "user"},
		},
		{
			"declined", "decline",
			map[string]any{"action": "delete"},
			false,
			map[string]any{"outcome": "declined", "reason": "decline"},
		},
		{
			"unknown action", "accept",
			map[string]any{"action": "zap"},
			false,
			map[string]any{"surface": "meta", "tool": "arcane_widget", "outcome": "refused", "reason": "unknown_action"},
		},
		{
			"arguments not an object", "accept",
			[]any{1},
			false,
			map[string]any{"surface": "meta", "outcome": "refused", "reason": "bad_arguments"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var runs atomic.Int32
			del := action("widget.delete", "Delete", flags{mutating: true, destructive: true})
			del.Handler = func(context.Context, *toolutil.Deps, *toolutil.ActionSpec, map[string]any) (*toolutil.Result, error) {
				runs.Add(1)
				return &toolutil.Result{Text: "ran"}, nil
			}
			var log bytes.Buffer
			cs := connectEliciting(t, catalog(t, del), tt.answer, &log)
			res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "arcane_widget", Arguments: tt.args})
			if err != nil {
				t.Fatal(err)
			}
			if ran := runs.Load() == 1; ran != tt.wantRun {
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
