// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil_test

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// lifecycleSpec is a conditionally destructive action shaped like
// podman_pod.lifecycle (an enum, kill destroys) with a podman.kube_play-like
// boolean (replace, Arcane's default false) and a dryRun-like inverted
// boolean (destructive unless true).
func lifecycleSpec(runs *atomic.Int32, when ...toolutil.DestructiveCondition) *toolutil.ActionSpec {
	return &toolutil.ActionSpec{
		ID: "podman_pod.lifecycle", Domain: "podman_pod", Action: "lifecycle", Title: "Run pod lifecycle action", Description: "d",
		OperationID: "podman-pod-action", Mutating: true, Destructive: true,
		DestructiveWhen: when,
		InputSchema: map[string]any{
			"type":     "object",
			"required": []any{"podId", "action"},
			"properties": map[string]any{
				"podId":   map[string]any{"type": "string"},
				"action":  map[string]any{"type": "string", "enum": []any{"start", "stop", "restart", "pause", "unpause", "kill"}},
				"replace": map[string]any{"type": "boolean"},
				"dryRun":  map[string]any{"type": "boolean"},
				"mode":    map[string]any{"type": "string", "default": "all"},
			},
		},
		Handler: func(context.Context, *toolutil.Deps, *toolutil.ActionSpec, map[string]any) (*toolutil.Result, error) {
			runs.Add(1)
			return &toolutil.Result{Data: map[string]any{"status": "ok"}}, nil
		},
	}
}

var (
	killOnly    = toolutil.DestructiveCondition{Param: "action", Values: []any{"kill"}}
	replaceTrue = toolutil.DestructiveCondition{Param: "replace", Values: []any{true}, Default: false}
	notDryRun   = toolutil.DestructiveCondition{Param: "dryRun", Values: []any{false}, Default: false}
	modeAll     = toolutil.DestructiveCondition{Param: "mode", Values: []any{"all"}}
)

func TestDestructiveFor_EdgeCases(t *testing.T) {
	var runs atomic.Int32
	tests := []struct {
		name string
		when []toolutil.DestructiveCondition
		args map[string]any
		want bool
	}{
		{"no condition: every call", nil, map[string]any{"action": "start"}, true},
		{"listed value", []toolutil.DestructiveCondition{killOnly}, map[string]any{"action": "kill"}, true},
		{"case and spaces folded", []toolutil.DestructiveCondition{killOnly}, map[string]any{"action": " KiLL "}, true},
		{"other enum value", []toolutil.DestructiveCondition{killOnly}, map[string]any{"action": "start"}, false},
		{"missing, no default", []toolutil.DestructiveCondition{killOnly}, map[string]any{}, false},
		{"explicit null is missing", []toolutil.DestructiveCondition{killOnly}, map[string]any{"action": nil}, false},
		{"value outside the enum fails safe", []toolutil.DestructiveCondition{killOnly}, map[string]any{"action": "explode"}, true},
		{"wrong type fails safe", []toolutil.DestructiveCondition{killOnly}, map[string]any{"action": 3.0}, true},
		{"object fails safe", []toolutil.DestructiveCondition{killOnly}, map[string]any{"action": map[string]any{"x": 1}}, true},
		{"list fails safe", []toolutil.DestructiveCondition{replaceTrue}, map[string]any{"replace": []any{true}}, true},
		{"boolean true", []toolutil.DestructiveCondition{replaceTrue}, map[string]any{"replace": true}, true},
		{"boolean false", []toolutil.DestructiveCondition{replaceTrue}, map[string]any{"replace": false}, false},
		{"boolean missing uses Default", []toolutil.DestructiveCondition{replaceTrue}, map[string]any{}, false},
		{"string where boolean declared fails safe", []toolutil.DestructiveCondition{replaceTrue}, map[string]any{"replace": "false"}, true},
		{"inverted: missing means the destructive default", []toolutil.DestructiveCondition{notDryRun}, map[string]any{}, true},
		{"inverted: dry run", []toolutil.DestructiveCondition{notDryRun}, map[string]any{"dryRun": true}, false},
		{"inverted: explicit false", []toolutil.DestructiveCondition{notDryRun}, map[string]any{"dryRun": false}, true},
		{"schema default used when Default is nil", []toolutil.DestructiveCondition{modeAll}, map[string]any{}, true},
		{"schema default overridden by the argument", []toolutil.DestructiveCondition{modeAll}, map[string]any{"mode": "dangling"}, false},
		{"any condition", []toolutil.DestructiveCondition{killOnly, replaceTrue}, map[string]any{"action": "start", "replace": true}, true},
		{"no condition matches", []toolutil.DestructiveCondition{killOnly, replaceTrue}, map[string]any{"action": "start", "replace": false}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			spec := lifecycleSpec(&runs, tt.when...)
			if got := spec.DestructiveFor(tt.args); got != tt.want {
				t.Fatalf("DestructiveFor(%v) = %v, want %v", tt.args, got, tt.want)
			}
		})
	}
	notDestructive := lifecycleSpec(&runs, killOnly)
	notDestructive.Destructive = false
	if notDestructive.DestructiveFor(map[string]any{"action": "kill"}) {
		t.Fatal("an action that is not Destructive judged destructive")
	}
}

func TestDestructiveWhen_Validate(t *testing.T) {
	var runs atomic.Int32
	tests := []struct {
		name   string
		mutate func(*toolutil.ActionSpec)
		want   string
	}{
		{"valid", func(*toolutil.ActionSpec) {}, ""},
		{"needs Destructive", func(s *toolutil.ActionSpec) { s.Destructive = false }, "DestructiveWhen needs Destructive"},
		{"unknown parameter", func(s *toolutil.ActionSpec) {
			s.DestructiveWhen = []toolutil.DestructiveCondition{{Param: "actoin", Values: []any{"kill"}}}
		}, `"actoin", which is not a parameter`},
		{"no values", func(s *toolutil.ActionSpec) {
			s.DestructiveWhen = []toolutil.DestructiveCondition{{Param: "action"}}
		}, "lists no values"},
		{"value outside the enum", func(s *toolutil.ActionSpec) {
			s.DestructiveWhen = []toolutil.DestructiveCondition{{Param: "action", Values: []any{"kil"}}}
		}, "not in its enum"},
		{"a string value on a boolean", func(s *toolutil.ActionSpec) {
			s.DestructiveWhen = []toolutil.DestructiveCondition{{Param: "replace", Values: []any{"true"}, Default: false}}
		}, `value "true" of "replace" is not of its type boolean`},
		{"a Default of another type", func(s *toolutil.ActionSpec) {
			s.DestructiveWhen = []toolutil.DestructiveCondition{{Param: "replace", Values: []any{true}, Default: "false"}}
		}, `Default "false" of "replace" is not of its type boolean`},
		{"a number on a string enum", func(s *toolutil.ActionSpec) {
			s.DestructiveWhen = []toolutil.DestructiveCondition{{Param: "action", Values: []any{1.0}}}
		}, "not of its type string"},
		{"an optional parameter without a Default", func(s *toolutil.ActionSpec) {
			s.DestructiveWhen = []toolutil.DestructiveCondition{{Param: "dryRun", Values: []any{false}}}
		}, `optional "dryRun" needs a Default`},
		{"the schema's default stands in for Default", func(s *toolutil.ActionSpec) {
			s.DestructiveWhen = []toolutil.DestructiveCondition{{Param: "mode", Values: []any{"all"}}}
		}, ""},
		{"Default on a required parameter is allowed", func(s *toolutil.ActionSpec) {
			s.DestructiveWhen = []toolutil.DestructiveCondition{{Param: "action", Values: []any{"kill"}, Default: "start"}}
		}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			spec := lifecycleSpec(&runs, killOnly)
			tt.mutate(spec)
			err := spec.Validate()
			switch {
			case tt.want == "" && err != nil:
				t.Fatalf("Validate: %v", err)
			case tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)):
				t.Fatalf("Validate = %v, want %q", err, tt.want)
			}
		})
	}
}

// Dispatch asks for confirmation only for the destructive calls of a
// conditionally destructive action, previews the others in safe mode, and
// records in the audit log which kind each call was.
func TestDispatch_DestructiveWhen(t *testing.T) {
	var runs atomic.Int32
	spec := lifecycleSpec(&runs, killOnly)
	var logBuf bytes.Buffer
	audit := toolutil.AuditOptions{Logger: slog.New(slog.NewTextHandler(&logBuf, nil))}

	res := toolutil.Dispatch(context.Background(), &toolutil.Deps{}, toolutil.Policy{Audit: audit}, toolutil.Call{Spec: spec, Args: map[string]any{"podId": "p", "action": "start"}})
	if res.IsError || runs.Load() != 1 {
		t.Fatalf("start without confirm: IsError=%v runs=%d %q", res.IsError, runs.Load(), resultText(t, res))
	}
	if !strings.Contains(logBuf.String(), "destructive=false") || strings.Contains(logBuf.String(), "confirmed=") {
		t.Fatalf("audit of a harmless call: %s", logBuf.String())
	}

	logBuf.Reset()
	res = toolutil.Dispatch(context.Background(), &toolutil.Deps{}, toolutil.Policy{Audit: audit}, toolutil.Call{Spec: spec, Args: map[string]any{"podId": "p", "action": "kill"}})
	if !res.IsError || runs.Load() != 1 {
		t.Fatalf("kill without confirm ran: runs=%d", runs.Load())
	}
	if text := resultText(t, res); !strings.Contains(text, "is destructive when action is kill, as in this call") || !strings.Contains(text, "confirm: true") {
		t.Fatalf("refusal = %q", text)
	}
	if !strings.Contains(logBuf.String(), "destructive=true") || !strings.Contains(logBuf.String(), "reason=needs_confirmation") {
		t.Fatalf("audit of a refused destructive call: %s", logBuf.String())
	}

	logBuf.Reset()
	res = toolutil.Dispatch(context.Background(), &toolutil.Deps{}, toolutil.Policy{Audit: audit}, toolutil.Call{Spec: spec, Args: map[string]any{"podId": "p", "action": "kill"}, Confirm: true})
	if res.IsError || runs.Load() != 2 || !strings.Contains(logBuf.String(), "confirmed=flag") {
		t.Fatalf("kill with confirm: IsError=%v runs=%d audit=%s", res.IsError, runs.Load(), logBuf.String())
	}

	// Safe mode: a harmless call is previewed, a destructive one without
	// confirm is refused as before; neither runs.
	res = toolutil.Dispatch(context.Background(), &toolutil.Deps{}, toolutil.Policy{SafeMode: true}, toolutil.Call{Spec: spec, Args: map[string]any{"podId": "p", "action": "stop"}})
	if !res.IsError || !strings.Contains(resultText(t, res), "**NOT EXECUTED.**") {
		t.Fatalf("safe mode stop = %q", resultText(t, res))
	}
	res = toolutil.Dispatch(context.Background(), &toolutil.Deps{}, toolutil.Policy{SafeMode: true}, toolutil.Call{Spec: spec, Args: map[string]any{"podId": "p", "action": "kill"}})
	if !res.IsError || !strings.Contains(resultText(t, res), "confirm: true") {
		t.Fatalf("safe mode kill without confirm = %q", resultText(t, res))
	}
	if runs.Load() != 2 {
		t.Fatalf("safe mode ran the action: runs=%d", runs.Load())
	}

	// An action that is always destructive records no destructive= field.
	logBuf.Reset()
	always := lifecycleSpec(&runs)
	toolutil.Dispatch(context.Background(), &toolutil.Deps{}, toolutil.Policy{Audit: audit}, toolutil.Call{Spec: always, Args: map[string]any{"podId": "p"}, Confirm: true})
	if strings.Contains(logBuf.String(), "destructive=") {
		t.Fatalf("audit of an always destructive action: %s", logBuf.String())
	}
}

func TestDescriptions_SayWhichCallsNeedConfirm(t *testing.T) {
	var runs atomic.Int32
	spec := lifecycleSpec(&runs, killOnly, replaceTrue)
	if got := spec.DestructiveWhenText(); got != "action is kill or replace is true" {
		t.Fatalf("DestructiveWhenText = %q", got)
	}
	if d := toolutil.ActionDescription(spec, "confirm"); !strings.Contains(d, "Destructive when action is kill or replace is true: such calls require confirm=true, and the others run without it.") {
		t.Fatalf("description = %q", d)
	}
	if got := lifecycleSpec(&runs, notDryRun).DestructiveWhenText(); got != "dryRun is false or absent" {
		t.Fatalf("DestructiveWhenText of a condition absence meets = %q", got)
	}
	if got := lifecycleSpec(&runs, modeAll).DestructiveWhenText(); got != "mode is all or absent" {
		t.Fatalf("DestructiveWhenText with a schema default = %q", got)
	}
	if lifecycleSpec(&runs).DestructiveWhenText() != "" {
		t.Fatal("an always destructive action has a condition text")
	}
}
