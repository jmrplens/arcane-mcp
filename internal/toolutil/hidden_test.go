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

// writeSpec is a destructive action that changes something, or, with
// mutating false, a read. It takes any argument and counts its runs.
func writeSpec(runs *atomic.Int32, mutating bool) *toolutil.ActionSpec {
	return &toolutil.ActionSpec{
		ID: "container.edit", Domain: "container", Action: "edit", Title: "Edit", Description: "Edit.",
		InputSchema: map[string]any{"type": "object"}, Mutating: mutating, Destructive: mutating,
		Handler: func(context.Context, *toolutil.Deps, *toolutil.ActionSpec, map[string]any) (*toolutil.Result, error) {
			runs.Add(1)
			return &toolutil.Result{Data: map[string]any{"ok": true}}, nil
		},
	}
}

// The markers are what the guard looks for: whoever changes one text
// changes the other.
func TestMarkers_Texts(t *testing.T) {
	for got, want := range map[string]string{
		toolutil.HiddenSecretValue:               "(hidden: container.get with includeSecretValues true shows it)",
		toolutil.RedactedMarker("container.get"): "[redacted: use container.get]",
	} {
		if got != want {
			t.Errorf("marker = %q, want %q", got, want)
		}
		if strings.ContainsAny(got, ",;") {
			t.Errorf("marker %q has a comma or ';'", got)
		}
	}
}

// A call that changes something is refused when an argument holds a marker
// of this server, wherever it sits and however it was cut or escaped,
// before anyone is asked and in safe mode too. The refusal names the
// argument and never repeats its value.
func TestDispatch_MarkerInAnArgument_Refused(t *testing.T) {
	hidden, redacted := toolutil.HiddenSecretValue, toolutil.RedactedMarker("project.get")
	tests := []struct {
		name string
		args map[string]any
		arg  string
	}{
		{"hidden value in a list", map[string]any{"containerId": "web", "environment": []any{"A=1", "TOKEN=" + hidden}}, "environment"},
		{"redacted value in a list", map[string]any{"environment": []any{"TOKEN=" + redacted}}, "environment"},
		{"a string", map[string]any{"value": hidden}, "value"},
		{"inside a file", map[string]any{"envContent": "A=plain-secret\nTOKEN=" + redacted + "\n"}, "envContent"},
		{"nested", map[string]any{"spec": map[string]any{"a": 1, "containers": []any{map[string]any{"env": map[string]any{"TOKEN": hidden}}}}}, "spec"},
		{"cut", map[string]any{"value": "(hidden: container.get with includeSecretValues"}, "value"},
		{"escaped by Markdown", map[string]any{"value": `\[redacted: use project\_file.get\]`}, "value"},
		{"the first by name", map[string]any{"b": hidden, "a": redacted, "c": hidden}, "a"},
	}
	for _, tt := range tests {
		for policyName, policy := range map[string]toolutil.Policy{"default": {}, "safe mode": {SafeMode: true}} {
			for _, confirm := range []bool{false, true} {
				t.Run(tt.name+"/"+policyName, func(t *testing.T) {
					var runs atomic.Int32
					var logBuf bytes.Buffer
					policy.Audit = toolutil.AuditOptions{Logger: slog.New(slog.NewTextHandler(&logBuf, nil))}
					res := toolutil.Dispatch(t.Context(), &toolutil.Deps{}, policy, toolutil.Call{Spec: writeSpec(&runs, true), Args: tt.args, Confirm: confirm})
					want := "invalid params for container.edit: " + tt.arg + " holds a marker this server writes in place of a value it hides, not the value itself. Nothing was done. Send the real value: container.get with includeSecretValues true returns those hidden in config.env, container.edit_config returns a container's whole environment, and any other marker names the action that returns the value."
					if got := resultText(t, res); !res.IsError || got != want {
						t.Errorf("result = %q (error %v)\nwant %q", got, res.IsError, want)
					}
					if runs.Load() != 0 {
						t.Errorf("the action ran")
					}
					wantAudit(t, logBuf.String(), []string{"outcome=refused", "reason=invalid_args"}, []string{"destructive=", "confirmed=", "plain-secret"})
				})
			}
		}
	}
}

// The user is not asked to confirm a call that will be refused.
func TestDispatch_MarkerInAnArgument_RefusedBeforeTheQuestion(t *testing.T) {
	var runs, asked atomic.Int32
	var question atomic.Value
	client := elicitClient{handler: answering("accept", &asked, &question)}
	res := callThroughSession(t, writeSpec(&runs, true), toolutil.Policy{}, client, map[string]any{"environment": []any{"T=" + toolutil.HiddenSecretValue}}, false)
	if got := resultText(t, res); !res.IsError || !strings.Contains(got, "environment holds a marker") {
		t.Fatalf("result = %q", got)
	}
	if asked.Load() != 0 || runs.Load() != 0 {
		t.Fatalf("asked %d times, ran %d times, want 0 and 0", asked.Load(), runs.Load())
	}
}

// A read is not refused for a marker (a search for one writes nothing), and
// neither is a write whose text only resembles one, an argument's name, or
// base64 content, which is not decoded.
func TestDispatch_NoMarker_Runs(t *testing.T) {
	tests := []struct {
		name     string
		mutating bool
		args     map[string]any
	}{
		{"a read", false, map[string]any{"search": toolutil.HiddenSecretValue}},
		{"hidden alone", true, map[string]any{"environment": []any{"A=(hidden)", "B=[redacted]", "C=***"}}},
		{"no text", true, map[string]any{"n": 1, "b": true, "z": nil, "l": []any{}, "m": map[string]any{}}},
		{"no arguments", true, nil},
		{"base64", true, map[string]any{"file": map[string]any{"contentBase64": "W3JlZGFjdGVkOiB1c2UgcHJvamVjdC5nZXRd"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var runs atomic.Int32
			res := toolutil.Dispatch(t.Context(), &toolutil.Deps{}, toolutil.Policy{}, toolutil.Call{Spec: writeSpec(&runs, tt.mutating), Args: tt.args, Confirm: true})
			if res.IsError || runs.Load() != 1 {
				t.Fatalf("result = %q, ran %d times", resultText(t, res), runs.Load())
			}
		})
	}
}
