// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package dynamic_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/dynamic"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// connectEliciting connects a client that answers every elicitation with
// answer, to a surface whose audit log goes to log.
func connectEliciting(t *testing.T, cat *actioncatalog.Catalog, answer string, log *bytes.Buffer) *mcp.ClientSession {
	t.Helper()
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "test"}, nil)
	policy := toolutil.Policy{Audit: toolutil.AuditOptions{Logger: slog.New(slog.NewJSONHandler(log, nil))}}
	dynamic.Register(server, cat, &toolutil.Deps{}, policy)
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

func TestRegister_ElicitsAndAudits(t *testing.T) {
	tests := []struct {
		name    string
		answer  string
		tool    string
		args    map[string]any
		wantRun bool
		want    map[string]any
	}{
		{
			"accepted", "accept", dynamic.ExecuteToolName,
			map[string]any{"action": "widget.delete"},
			true,
			map[string]any{"surface": "dynamic", "tool": "arcane_execute_action", "action": "widget.delete", "outcome": "ok", "confirmed": "user"},
		},
		{
			"cancelled", "cancel", dynamic.ExecuteToolName,
			map[string]any{"action": "widget.delete"},
			false,
			map[string]any{"outcome": "declined", "reason": "cancel"},
		},
		{
			"unknown action", "accept", dynamic.ExecuteToolName,
			map[string]any{"action": "zap.zap"},
			false,
			map[string]any{"surface": "dynamic", "outcome": "refused", "reason": "unknown_action"},
		},
		{
			"params not an object", "accept", dynamic.ExecuteToolName,
			map[string]any{"action": "widget.delete", "params": "{}"},
			false,
			map[string]any{"surface": "dynamic", "tool": "arcane_execute_action", "outcome": "refused", "reason": "bad_arguments"},
		},
		{
			"no action", "accept", dynamic.ExecuteToolName,
			map[string]any{"confirm": true},
			false,
			map[string]any{"outcome": "refused", "reason": "bad_arguments"},
		},
		{
			"find", "accept", dynamic.FindToolName,
			map[string]any{"query": "delete widget"},
			false,
			map[string]any{"surface": "dynamic", "tool": "arcane_find_action", "outcome": "ok"},
		},
		{
			"find without query", "accept", dynamic.FindToolName,
			map[string]any{"query": ""},
			false,
			map[string]any{"tool": "arcane_find_action", "outcome": "error"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var runs atomic.Int32
			del := toolutil.ActionSpec{
				ID: "widget.delete", Domain: "widget", Action: "delete", OperationID: "op-delete", Title: "Delete a widget", Description: "Delete a widget.",
				Mutating: true, Destructive: true, InputSchema: map[string]any{"type": "object"},
				Handler: func(context.Context, *toolutil.Deps, *toolutil.ActionSpec, map[string]any) (*toolutil.Result, error) {
					runs.Add(1)
					return &toolutil.Result{Text: "ran"}, nil
				},
			}
			cat, err := actioncatalog.Build([]toolutil.ActionSpec{del}, actioncatalog.Options{})
			if err != nil {
				t.Fatal(err)
			}
			var log bytes.Buffer
			cs := connectEliciting(t, cat, tt.answer, &log)
			res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: tt.tool, Arguments: tt.args})
			if err != nil {
				t.Fatal(err)
			}
			if ran := runs.Load() == 1; ran != tt.wantRun {
				t.Fatalf("ran = %v: %q", ran, text(t, res))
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

// TestExecute_RawArguments_Refused: a tools/call that leaves arguments out
// of the message (the Go client always sends {}, so the messages are written
// by hand) is refused by the tool's schema, which names the missing action,
// and arguments that are no JSON object are refused as such.
func TestExecute_RawArguments_Refused(t *testing.T) {
	cat, err := actioncatalog.Build(nil, actioncatalog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	var log bytes.Buffer
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "test"}, nil)
	dynamic.Register(server, cat, &toolutil.Deps{}, toolutil.Policy{Audit: toolutil.AuditOptions{Logger: slog.New(slog.NewJSONHandler(&log, nil))}})
	st, ct := mcp.NewInMemoryTransports()
	ctx := context.Background()
	ss, err := server.Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := ct.Connect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = conn.Close()
		_ = ss.Wait()
	})
	send := func(t *testing.T, raw string) {
		t.Helper()
		msg, decodeErr := jsonrpc.DecodeMessage([]byte(raw))
		if decodeErr != nil {
			t.Fatal(decodeErr)
		}
		if writeErr := conn.Write(ctx, msg); writeErr != nil {
			t.Fatal(writeErr)
		}
	}
	answer := func(t *testing.T) *jsonrpc.Response {
		t.Helper()
		msg, readErr := conn.Read(ctx)
		if readErr != nil {
			t.Fatal(readErr)
		}
		resp, ok := msg.(*jsonrpc.Response)
		if !ok || resp.Error != nil {
			t.Fatalf("message %#v, want a response", msg)
		}
		return resp
	}
	send(t, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"raw","version":"test"}}}`)
	answer(t)
	send(t, `{"jsonrpc":"2.0","method":"notifications/initialized","params":{}}`)
	for i, tt := range []struct {
		name, arguments, want, not string
	}{
		{"left out", "", `missing properties: ["action"]`, "arguments must be"},
		{"a list", `,"arguments":[1]`, "arguments must be {action, params, confirm}: json: cannot unmarshal array", "invalid params"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			send(t, fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":%q%s}}`, i+2, dynamic.ExecuteToolName, tt.arguments))
			var res mcp.CallToolResult
			if decodeErr := json.Unmarshal(answer(t).Result, &res); decodeErr != nil {
				t.Fatal(decodeErr)
			}
			got := text(t, &res)
			if !res.IsError || !strings.Contains(got, tt.want) || strings.Contains(got, tt.not) {
				t.Fatalf("result = %q (error %v), want containing %q", got, res.IsError, tt.want)
			}
			if rec := lastRecord(t, &log); rec["reason"] != "bad_arguments" {
				t.Fatalf("audit record %v, want reason bad_arguments", rec)
			}
		})
	}
}
