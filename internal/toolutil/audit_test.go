// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// auditLog captures audit records as decoded JSON lines.
type auditLog struct{ buf bytes.Buffer }

func (l *auditLog) options() toolutil.AuditOptions {
	return toolutil.AuditOptions{Logger: slog.New(slog.NewJSONHandler(&l.buf, nil))}
}

func (l *auditLog) records(t *testing.T) []map[string]any {
	t.Helper()
	var out []map[string]any
	for line := range strings.SplitSeq(strings.TrimSpace(l.buf.String()), "\n") {
		if line == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("record %q: %v", line, err)
		}
		out = append(out, m)
	}
	return out
}

func (l *auditLog) only(t *testing.T) map[string]any {
	t.Helper()
	recs := l.records(t)
	if len(recs) != 1 {
		t.Fatalf("records = %v, want one", recs)
	}
	return recs[0]
}

func TestDispatch_Audit_OneRecordPerCall(t *testing.T) {
	_, deps := newArcaneServer(t, jsonHandler(404, `{"success":false,"error":"no such container"}`))
	var runs atomic.Int32
	failing := opSpec(t, "get-container")
	req := &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Name: "arcane_execute_action"}}
	tests := []struct {
		name   string
		spec   *toolutil.ActionSpec
		policy toolutil.Policy
		args   map[string]any
		conf   bool
		want   map[string]any
		absent []string
	}{
		{
			"ok after confirm flag", destructiveSpec(&runs),
			toolutil.Policy{},
			map[string]any{"volumeName": "secret-name"},
			true,
			map[string]any{"outcome": "ok", "action": "volume.delete", "confirmed": "flag", "surface": "test", "tool": "arcane_execute_action", "msg": "tool call", "level": "INFO"},
			[]string{"status", "reason", "args"},
		},
		{
			"refused without confirm", destructiveSpec(&runs),
			toolutil.Policy{},
			map[string]any{"volumeName": "v"},
			false,
			map[string]any{"outcome": "refused", "reason": "needs_confirmation"},
			[]string{"confirmed"},
		},
		{
			"refused invalid args", destructiveSpec(&runs),
			toolutil.Policy{},
			map[string]any{},
			true,
			map[string]any{"outcome": "refused", "reason": "invalid_args"},
			nil,
		},
		{
			"previewed", destructiveSpec(&runs),
			toolutil.Policy{SafeMode: true},
			map[string]any{"volumeName": "v"},
			true,
			map[string]any{"outcome": "previewed"},
			[]string{"confirmed"},
		},
		{
			"error with Arcane status", failing,
			toolutil.Policy{},
			map[string]any{"containerId": "c"},
			false,
			map[string]any{"outcome": "error", "status": float64(404)},
			nil,
		},
		{
			"argument names on request", destructiveSpec(&runs),
			toolutil.Policy{Audit: toolutil.AuditOptions{ArgNames: true, KeyFingerprint: "abc123"}},
			map[string]any{"volumeName": "v", "force": true},
			true,
			map[string]any{"args": "force,volumeName", "key": "abc123"},
			nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var log auditLog
			opts := log.options()
			opts.ArgNames = tt.policy.Audit.ArgNames
			opts.KeyFingerprint = tt.policy.Audit.KeyFingerprint
			tt.policy.Audit = opts
			toolutil.Dispatch(context.Background(), deps, tt.policy, toolutil.Call{Spec: tt.spec, Args: tt.args, Confirm: tt.conf, Render: toolutil.RenderOptions{Surface: "test"}, Request: req})
			rec := log.only(t)
			for k, v := range tt.want {
				if rec[k] != v {
					t.Fatalf("%s = %v, want %v (record %v)", k, rec[k], v, rec)
				}
			}
			for _, k := range tt.absent {
				if _, ok := rec[k]; ok {
					t.Fatalf("record has %s: %v", k, rec)
				}
			}
			if _, ok := rec["duration"]; !ok {
				t.Fatalf("no duration: %v", rec)
			}
			if strings.Contains(log.buf.String(), "secret-name") {
				t.Fatalf("an argument value was logged: %s", log.buf.String())
			}
		})
	}
}

func TestDispatch_Audit_ElicitationOutcomes(t *testing.T) {
	tests := []struct {
		action string
		want   map[string]any
	}{
		{"accept", map[string]any{"outcome": "ok", "confirmed": "user"}},
		{"decline", map[string]any{"outcome": "declined", "reason": "decline"}},
		{"cancel", map[string]any{"outcome": "declined", "reason": "cancel"}},
	}
	for _, tt := range tests {
		t.Run(tt.action, func(t *testing.T) {
			var log auditLog
			var runs, asked atomic.Int32
			var message atomic.Value
			callThroughSession(t, destructiveSpec(&runs), toolutil.Policy{Audit: log.options()},
				elicitClient{protocol: protocolLegacy, handler: answering(tt.action, &asked, &message)},
				map[string]any{"volumeName": "v"}, false)
			rec := log.only(t)
			for k, v := range tt.want {
				if rec[k] != v {
					t.Fatalf("%s = %v, want %v (record %v)", k, rec[k], v, rec)
				}
			}
		})
	}
}

func TestDispatch_Audit_RoundTripPendingThenOK(t *testing.T) {
	var log auditLog
	var runs, asked atomic.Int32
	var message atomic.Value
	callThroughSession(t, destructiveSpec(&runs), toolutil.Policy{Audit: log.options()},
		elicitClient{protocol: protocolMRTR, handler: answering("accept", &asked, &message)},
		map[string]any{"volumeName": "v"}, false)
	recs := log.records(t)
	if len(recs) != 2 || recs[0]["outcome"] != "pending" || recs[1]["outcome"] != "ok" || recs[1]["confirmed"] != "user" {
		t.Fatalf("records = %v", recs)
	}
}

func TestDispatch_Audit_ElicitationFailureDetail(t *testing.T) {
	var log auditLog
	var runs atomic.Int32
	callThroughSession(t, destructiveSpec(&runs), toolutil.Policy{Audit: log.options()},
		elicitClient{protocol: protocolLegacy, handler: func(context.Context, *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
			return nil, errors.New("no UI")
		}}, map[string]any{"volumeName": "v"}, false)
	rec := log.only(t)
	detail, _ := rec["detail"].(string)
	if rec["outcome"] != "refused" || rec["reason"] != "elicitation_failed" || !strings.Contains(detail, "no UI") {
		t.Fatalf("record = %v", rec)
	}
}

func TestAuditOptions_Disabled(t *testing.T) {
	var log auditLog
	opts := log.options()
	opts.Disabled = true
	var runs atomic.Int32
	toolutil.Dispatch(context.Background(), &toolutil.Deps{}, toolutil.Policy{Audit: opts}, toolutil.Call{Spec: destructiveSpec(&runs), Args: map[string]any{"volumeName": "v"}, Confirm: true})
	opts.Log(context.Background(), toolutil.AuditEntry{Surface: "meta", Tool: "arcane_volume", Outcome: "refused", Start: time.Now()})
	if log.buf.Len() != 0 {
		t.Fatalf("disabled audit wrote %q", log.buf.String())
	}
}

func TestAuditOptions_Log(t *testing.T) {
	tests := []struct {
		name   string
		entry  toolutil.AuditEntry
		want   map[string]any
		absent []string
	}{
		{
			"unknown action",
			toolutil.AuditEntry{Surface: "meta", Tool: "arcane_volume", Outcome: toolutil.OutcomeRefused, Reason: toolutil.ReasonUnknownAction},
			map[string]any{"surface": "meta", "tool": "arcane_volume", "outcome": "refused", "reason": "unknown_action", "key": "k1"},
			[]string{"action"},
		},
		{
			"find",
			toolutil.AuditEntry{Surface: "dynamic", Tool: "arcane_find_action", Action: "x.y", Outcome: toolutil.OutcomeOK},
			map[string]any{"action": "x.y", "outcome": "ok", "msg": toolutil.AuditMessageToolCall},
			[]string{"reason"},
		},
		{
			"resource read",
			toolutil.AuditEntry{Message: toolutil.AuditMessageResourceRead, Surface: "resource", Tool: "resources/read", Action: "container.list", Outcome: toolutil.OutcomeOK},
			map[string]any{"msg": "resource read", "surface": "resource", "tool": "resources/read", "action": "container.list", "outcome": "ok", "key": "k1"},
			[]string{"reason"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var log auditLog
			opts := log.options()
			opts.KeyFingerprint = "k1"
			tt.entry.Start = time.Now()
			opts.Log(context.Background(), tt.entry)
			rec := log.only(t)
			for k, v := range tt.want {
				if rec[k] != v {
					t.Fatalf("%s = %v, want %v (record %v)", k, rec[k], v, rec)
				}
			}
			for _, k := range tt.absent {
				if _, ok := rec[k]; ok {
					t.Fatalf("record has %s: %v", k, rec)
				}
			}
		})
	}
}

func TestKeyFingerprint(t *testing.T) {
	if toolutil.KeyFingerprint("") != "" {
		t.Fatal("empty key has a fingerprint")
	}
	fp := toolutil.KeyFingerprint("arc_secret")
	if len(fp) != 12 || strings.Contains(fp, "secret") || fp != toolutil.KeyFingerprint("arc_secret") || fp == toolutil.KeyFingerprint("arc_other") {
		t.Fatalf("fingerprint = %q", fp)
	}
	// Keyed per process (D56): a log reader cannot confirm a guessed key by
	// hashing it, so the fingerprint is not the plain SHA-256's prefix.
	sum := sha256.Sum256([]byte("arc_secret"))
	if fp == hex.EncodeToString(sum[:6]) {
		t.Error("the fingerprint is the key's plain SHA-256")
	}
}

func TestDispatch_ActionDeadline(t *testing.T) {
	blocking := &toolutil.ActionSpec{
		ID: "image.pull", Domain: "image", Action: "pull", Title: "Pull", Description: "d", Mutating: true,
		InputSchema: map[string]any{"type": "object"},
		Handler: func(ctx context.Context, _ *toolutil.Deps, _ *toolutil.ActionSpec, _ map[string]any) (*toolutil.Result, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		},
	}
	innerTimeout := &toolutil.ActionSpec{
		ID: "image.get", Domain: "image", Action: "get", Title: "Get", Description: "d",
		InputSchema: map[string]any{"type": "object"},
		Handler: func(ctx context.Context, _ *toolutil.Deps, _ *toolutil.ActionSpec, _ map[string]any) (*toolutil.Result, error) {
			// A per-request timeout inside the action, not the action deadline.
			rctx, cancel := context.WithTimeout(ctx, time.Millisecond)
			defer cancel()
			<-rctx.Done()
			return nil, rctx.Err()
		},
	}
	var log auditLog
	policy := toolutil.Policy{ActionTimeout: 30 * time.Millisecond, Audit: log.options()}
	res := toolutil.Dispatch(context.Background(), &toolutil.Deps{}, policy, toolutil.Call{Spec: blocking})
	text := resultText(t, res)
	if !res.IsError || !strings.Contains(text, "image.pull did not finish within the action deadline (30ms, ARCANE_MCP_ACTION_TIMEOUT)") {
		t.Fatalf("result = %q", text)
	}
	if rec := log.only(t); rec["outcome"] != "error" || rec["reason"] != "action_deadline" {
		t.Fatalf("record = %v", rec)
	}
	log.buf.Reset()
	res = toolutil.Dispatch(context.Background(), &toolutil.Deps{}, toolutil.Policy{Audit: log.options()}, toolutil.Call{Spec: innerTimeout})
	if text = resultText(t, res); !res.IsError || strings.Contains(text, "action deadline") || !strings.Contains(text, "image.get failed") {
		t.Fatalf("result = %q", text)
	}
	if rec := log.only(t); rec["reason"] != "request_timeout" {
		t.Fatalf("record = %v", rec)
	}
	log.buf.Reset()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	res = toolutil.Dispatch(ctx, &toolutil.Deps{}, toolutil.Policy{Audit: log.options()}, toolutil.Call{Spec: blocking})
	if text = resultText(t, res); !res.IsError || strings.Contains(text, "action deadline") {
		t.Fatalf("cancelled call = %q", text)
	}
	if rec := log.only(t); rec["reason"] != "cancelled" {
		t.Fatalf("record = %v", rec)
	}
}

func TestDispatch_Audit_PanicLeavesARecord(t *testing.T) {
	var log auditLog
	spec := &toolutil.ActionSpec{
		ID: "a.boom", Domain: "a", Action: "boom", Title: "Boom", Description: "d", Mutating: true, Destructive: true,
		InputSchema: map[string]any{"type": "object"},
		Handler: func(context.Context, *toolutil.Deps, *toolutil.ActionSpec, map[string]any) (*toolutil.Result, error) {
			panic("handler bug")
		},
	}
	func() {
		defer func() {
			if p := recover(); p != "handler bug" {
				t.Errorf("panic = %v, want it passed on", p)
			}
		}()
		toolutil.Dispatch(context.Background(), &toolutil.Deps{}, toolutil.Policy{Audit: log.options()}, toolutil.Call{Spec: spec, Confirm: true})
	}()
	if rec := log.only(t); rec["outcome"] != "panic" || rec["action"] != "a.boom" || rec["confirmed"] != "flag" {
		t.Fatalf("record = %v", rec)
	}
}

// TestDispatch_Audit_TextFormatContract pins the audit record as the binary
// writes it (cmd/arcane-mcp logs with slog's TextHandler at info): the live
// e2e suite credits a call as asserted only when such a line confirms it
// (test/e2e/harness/audit.go), so the message, the level and the
// order and spelling of the attributes it reads are a contract. A change
// here must change that reader, or the e2e coverage record loses its
// asserted credit; the line is compared whole, but for the time and the
// duration.
func TestDispatch_Audit_TextFormatContract(t *testing.T) {
	_, deps := newArcaneServer(t, jsonHandler(404, `{"success":false,"error":"no such container"}`))
	var runs atomic.Int32
	normalize := regexp.MustCompile(`^time=\S+ (.*) duration=\S+(.*)\n$`)
	tests := []struct {
		name   string
		spec   *toolutil.ActionSpec
		policy toolutil.Policy
		args   map[string]any
		tool   string
		want   string
	}{
		{
			"ran", destructiveSpec(&runs),
			toolutil.Policy{},
			map[string]any{"volumeName": "v"},
			"arcane_volume",
			`level=INFO msg="tool call" surface=meta tool=arcane_volume action=volume.delete outcome=ok confirmed=flag`,
		},
		{
			"previewed", destructiveSpec(&runs),
			toolutil.Policy{SafeMode: true},
			map[string]any{"volumeName": "v"},
			"arcane_volume_delete",
			`level=INFO msg="tool call" surface=meta tool=arcane_volume_delete action=volume.delete outcome=previewed`,
		},
		{
			"failed", opSpec(t, "get-container"),
			toolutil.Policy{Audit: toolutil.AuditOptions{KeyFingerprint: "0a1b2c"}},
			map[string]any{"containerId": "c"},
			"arcane_execute_action",
			`level=INFO msg="tool call" surface=meta tool=arcane_execute_action action=test.get_container outcome=error status=404 key=0a1b2c`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			tt.policy.Audit.Logger = slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelInfo}))
			req := &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Name: tt.tool}}
			toolutil.Dispatch(context.Background(), deps, tt.policy, toolutil.Call{Spec: tt.spec, Args: tt.args, Confirm: true, Render: toolutil.RenderOptions{Surface: "meta"}, Request: req})
			m := normalize.FindStringSubmatch(buf.String())
			if m == nil {
				t.Fatalf("not one text record with a time and a duration: %q", buf.String())
			}
			if got := m[1] + m[2]; got != tt.want {
				t.Fatalf("record =\n%s\nwant\n%s", got, tt.want)
			}
		})
	}
	// A call answered before Dispatch names no action.
	var buf bytes.Buffer
	opts := toolutil.AuditOptions{Logger: slog.New(slog.NewTextHandler(&buf, nil))}
	opts.Log(context.Background(), toolutil.AuditEntry{Surface: "dynamic", Tool: "arcane_execute_action", Outcome: toolutil.OutcomeRefused, Reason: "unknown_action", Start: time.Now()})
	m := normalize.FindStringSubmatch(buf.String())
	if want := `level=INFO msg="tool call" surface=dynamic tool=arcane_execute_action outcome=refused reason=unknown_action`; len(m) != 3 || m[1]+m[2] != want {
		t.Fatalf("record = %q, want %q", buf.String(), want)
	}
}
