// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package dynamic_test

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// withheldCatalog serves widget.get only: widget.update and widget.delete
// are withheld by read-only mode and widget.list by an exclusion.
func withheldCatalog(t *testing.T) *actioncatalog.Catalog {
	t.Helper()
	mk := func(id string, mutating, destructive bool) toolutil.ActionSpec {
		domain, act, _ := strings.Cut(id, ".")
		return toolutil.ActionSpec{
			ID: id, Domain: domain, Action: act, OperationID: "op-" + domain + "-" + act, Title: id, Description: id + ".",
			Mutating: mutating, Destructive: destructive, InputSchema: map[string]any{"type": "object"}, Handler: noop,
		}
	}
	cat, err := actioncatalog.Build([]toolutil.ActionSpec{
		mk("widget.get", false, false), mk("widget.list", false, false),
		mk("widget.update", true, false), mk("widget.delete", true, true),
	}, actioncatalog.Options{ReadOnly: true, Exclude: []string{"widget.list"}})
	if err != nil {
		t.Fatal(err)
	}
	return cat
}

func auditRecords(t *testing.T, log *bytes.Buffer) []map[string]any {
	t.Helper()
	var recs []map[string]any
	for line := range strings.SplitSeq(strings.TrimSpace(log.String()), "\n") {
		if line == "" {
			continue
		}
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("audit record %q: %v", line, err)
		}
		recs = append(recs, rec)
	}
	return recs
}

func TestExecute_WithheldAction_ReasonGivenAndAudited(t *testing.T) {
	readOnly := `action "widget.update" is not available: the server runs in read-only mode (ARCANE_MCP_READ_ONLY)`
	tests := []struct {
		name       string
		action     string
		wantText   string
		wantReason string
		wantAction string
	}{
		{"canonical ID", "widget.update", readOnly, toolutil.ReasonReadOnly, "widget.update"},
		{"individual tool name, reported by ID", "arcane_widget_update", readOnly, toolutil.ReasonReadOnly, "widget.update"},
		{"meta tool and action", "arcane_widget.update", readOnly, toolutil.ReasonReadOnly, "widget.update"},
		{"operation ID", "op-widget-update", readOnly, toolutil.ReasonReadOnly, "widget.update"},
		{"destructive", "widget.delete", `action "widget.delete" is not available: the server runs in read-only mode`, toolutil.ReasonReadOnly, "widget.delete"},
		{"excluded", "widget.list", `action "widget.list" is not available: excluded by the server configuration (ARCANE_MCP_EXCLUDE_TOOLS)`, toolutil.ReasonExcluded, "widget.list"},
		{"unknown", "widget.zap", `unknown action "widget.zap".`, toolutil.ReasonUnknownAction, ""},
		{"empty", "", "action is required", toolutil.ReasonUnknownAction, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var log bytes.Buffer
			cs := connectEliciting(t, withheldCatalog(t), "accept", &log)
			res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
				Name: "arcane_execute_action", Arguments: map[string]any{"action": tt.action, "confirm": true},
			})
			if err != nil {
				t.Fatalf("CallTool: %v", err)
			}
			if got := textOf(res); !res.IsError || !strings.Contains(got, tt.wantText) {
				t.Fatalf("result = %q (isError %v), want an error containing %q", got, res.IsError, tt.wantText)
			}
			recs := auditRecords(t, &log)
			if len(recs) != 1 {
				t.Fatalf("audit records = %v, want exactly one", recs)
			}
			rec := recs[0]
			want := map[string]any{"surface": "dynamic", "tool": "arcane_execute_action", "outcome": "refused", "reason": tt.wantReason}
			for k, v := range want {
				if rec[k] != v {
					t.Errorf("audit %s = %v, want %v (record %v)", k, rec[k], v, rec)
				}
			}
			if got, _ := rec["action"].(string); got != tt.wantAction {
				t.Errorf("audit action = %q, want %q", got, tt.wantAction)
			}
		})
	}
}
