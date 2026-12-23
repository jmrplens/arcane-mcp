// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil_test

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

const runNote = "Opted-out containers are updated too; pass automatic=true to leave them alone."

// automaticFalse shows the note unless automatic=true (Arcane's default is
// false), as updater.run's overlay does.
var automaticFalse = toolutil.DestructiveCondition{Param: "automatic", Values: []any{false}, Default: false}

// updaterRunSpec is shaped like updater.run: destructive unless dryRun=true,
// with a note shown unless automatic=true.
func updaterRunSpec(runs *atomic.Int32, note *toolutil.ConfirmNote) *toolutil.ActionSpec {
	return &toolutil.ActionSpec{
		ID: "updater.run", Domain: "updater", Action: "run", Title: "Apply pending container updates", Description: "d",
		OperationID: "run-updater", Mutating: true, Destructive: true,
		DestructiveWhen: []toolutil.DestructiveCondition{notDryRun},
		ConfirmNote:     note,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"dryRun":      map[string]any{"type": "boolean"},
				"automatic":   map[string]any{"type": "boolean"},
				"resourceIds": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				"mode":        map[string]any{"type": "string", "enum": []any{"a", "b"}},
				"name":        map[string]any{"type": "string"},
			},
			"required": []any{"name"},
		},
		Handler: func(context.Context, *toolutil.Deps, *toolutil.ActionSpec, map[string]any) (*toolutil.Result, error) {
			runs.Add(1)
			return &toolutil.Result{Data: map[string]any{"status": "ok"}}, nil
		},
	}
}

func TestConfirmNoteFor(t *testing.T) {
	var runs atomic.Int32
	conditional := &toolutil.ConfirmNote{Text: runNote, When: []toolutil.DestructiveCondition{automaticFalse}}
	always := &toolutil.ConfirmNote{Text: runNote}
	tests := []struct {
		name string
		note *toolutil.ConfirmNote
		args map[string]any
		want string
	}{
		{"no note", nil, map[string]any{}, ""},
		{"empty text", &toolutil.ConfirmNote{}, map[string]any{}, ""},
		{"absent automatic uses the Default", conditional, map[string]any{}, runNote},
		{"automatic=false", conditional, map[string]any{"automatic": false}, runNote},
		{"automatic=true hides it", conditional, map[string]any{"automatic": true}, ""},
		{"a value that cannot be compared shows it", conditional, map[string]any{"automatic": "yes"}, runNote},
		{"a dry run is not destructive", conditional, map[string]any{"dryRun": true}, ""},
		{"unconditional note", always, map[string]any{"automatic": true}, runNote},
		{"unconditional note, dry run", always, map[string]any{"dryRun": true}, ""},
		{"Lists names every value", &toolutil.ConfirmNote{Text: runNote, Lists: "resourceIds"}, map[string]any{"resourceIds": []any{"a", "0", 7.0}}, runNote + ` resourceIds: "a", "0", "7".`},
		{"Lists folds and quotes a value", &toolutil.ConfirmNote{Text: runNote, Lists: "resourceIds"}, map[string]any{"resourceIds": []any{"a\nb"}}, runNote + ` resourceIds: "a b".`},
		{"Lists without the list", &toolutil.ConfirmNote{Text: runNote, Lists: "resourceIds"}, map[string]any{}, runNote},
		{"Lists with an empty list", &toolutil.ConfirmNote{Text: runNote, Lists: "resourceIds"}, map[string]any{"resourceIds": []any{}}, runNote},
		{"Lists with a value that is no list", &toolutil.ConfirmNote{Text: runNote, Lists: "resourceIds"}, map[string]any{"resourceIds": "a"}, runNote},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			spec := updaterRunSpec(&runs, tt.note)
			if got := spec.ConfirmNoteFor(tt.args); got != tt.want {
				t.Fatalf("ConfirmNoteFor(%v) = %q, want %q", tt.args, got, tt.want)
			}
		})
	}
}

func TestConfirmNote_Validate(t *testing.T) {
	var runs atomic.Int32
	tests := []struct {
		name string
		note *toolutil.ConfirmNote
		edit func(*toolutil.ActionSpec)
		want string
	}{
		{"valid conditional", &toolutil.ConfirmNote{Text: runNote, When: []toolutil.DestructiveCondition{automaticFalse}}, nil, ""},
		{"valid unconditional", &toolutil.ConfirmNote{Text: runNote}, nil, ""},
		{"required parameter needs no Default", &toolutil.ConfirmNote{Text: runNote, When: []toolutil.DestructiveCondition{{Param: "name", Values: []any{"x"}}}}, nil, ""},
		{"no text", &toolutil.ConfirmNote{}, nil, "ConfirmNote needs Text"},
		{"not destructive", &toolutil.ConfirmNote{Text: runNote}, func(s *toolutil.ActionSpec) {
			s.Destructive, s.DestructiveWhen = false, nil
		}, "ConfirmNote needs Destructive"},
		{"unknown parameter", &toolutil.ConfirmNote{Text: runNote, When: []toolutil.DestructiveCondition{{Param: "automatik", Values: []any{false}, Default: false}}}, nil, `"automatik", which is not a parameter`},
		{"no values", &toolutil.ConfirmNote{Text: runNote, When: []toolutil.DestructiveCondition{{Param: "automatic", Default: false}}}, nil, "lists no values"},
		{"value of another type", &toolutil.ConfirmNote{Text: runNote, When: []toolutil.DestructiveCondition{{Param: "automatic", Values: []any{"false"}, Default: false}}}, nil, "not of its type boolean"},
		{"value outside the enum", &toolutil.ConfirmNote{Text: runNote, When: []toolutil.DestructiveCondition{{Param: "mode", Values: []any{"c"}, Default: "a"}}}, nil, "not in its enum"},
		{"optional parameter without a Default", &toolutil.ConfirmNote{Text: runNote, When: []toolutil.DestructiveCondition{{Param: "automatic", Values: []any{false}}}}, nil, "needs a Default"},
		{"Lists a list", &toolutil.ConfirmNote{Text: runNote, Lists: "resourceIds"}, nil, ""},
		{"Lists a nullable list", &toolutil.ConfirmNote{Text: runNote, Lists: "resourceIds"}, func(s *toolutil.ActionSpec) {
			setResourceIDs(s, map[string]any{"type": []any{"null", "array"}})
		}, ""},
		{"Lists a nullable list typed in Go", &toolutil.ConfirmNote{Text: runNote, Lists: "resourceIds"}, func(s *toolutil.ActionSpec) {
			setResourceIDs(s, map[string]any{"type": []string{"null", "array"}})
		}, ""},
		{"Lists a nullable scalar", &toolutil.ConfirmNote{Text: runNote, Lists: "resourceIds"}, func(s *toolutil.ActionSpec) {
			setResourceIDs(s, map[string]any{"type": []any{"null", "string"}})
		}, "not a list parameter"},
		{"Lists an untyped parameter", &toolutil.ConfirmNote{Text: runNote, Lists: "resourceIds"}, func(s *toolutil.ActionSpec) {
			setResourceIDs(s, map[string]any{})
		}, "not a list parameter"},
		{"Lists a parameter that is no list", &toolutil.ConfirmNote{Text: runNote, Lists: "name"}, nil, `Lists "name", which is not a list parameter`},
		{"Lists an unknown parameter", &toolutil.ConfirmNote{Text: runNote, Lists: "nope"}, nil, `Lists "nope", which is not a list parameter`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			spec := updaterRunSpec(&runs, tt.note)
			if tt.edit != nil {
				tt.edit(spec)
			}
			err := spec.Validate()
			if tt.want == "" {
				if err != nil {
					t.Fatalf("Validate: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("Validate = %v, want %q", err, tt.want)
			}
		})
	}
}

// The note is in all three places a user or model learns that a call needs
// approval: the elicitation question, the refusal without confirm, and the
// safe-mode preview of a confirmed call; and in none of them when the
// condition does not hold.
func TestConfirmNote_ShownWhereConfirmationIs(t *testing.T) {
	note := &toolutil.ConfirmNote{Text: runNote, When: []toolutil.DestructiveCondition{automaticFalse}}
	tests := []struct {
		name     string
		path     string // ask, refuse, preview
		args     map[string]any
		wantNote bool
	}{
		{"question", "ask", map[string]any{"name": "n"}, true},
		{"question, automatic=true", "ask", map[string]any{"name": "n", "automatic": true}, false},
		{"refusal", "refuse", map[string]any{"name": "n"}, true},
		{"refusal, automatic=true", "refuse", map[string]any{"name": "n", "automatic": true}, false},
		{"preview", "preview", map[string]any{"name": "n"}, true},
		{"preview, automatic=true", "preview", map[string]any{"name": "n", "automatic": true}, false},
		{"preview of a dry run", "preview", map[string]any{"name": "n", "dryRun": true}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var runs, asked atomic.Int32
			var message atomic.Value
			spec := updaterRunSpec(&runs, note)
			var got string
			switch tt.path {
			case "ask":
				client := elicitClient{protocol: protocolLegacy, handler: answering("decline", &asked, &message)}
				callThroughSession(t, spec, toolutil.Policy{}, client, tt.args, false)
				got, _ = message.Load().(string)
				if asked.Load() != 1 || !strings.HasSuffix(got, "Accept to run it now, or decline to do nothing.") {
					t.Fatalf("asked %d times: %q", asked.Load(), got)
				}
			case "refuse":
				res := toolutil.Dispatch(context.Background(), &toolutil.Deps{}, toolutil.Policy{}, toolutil.Call{Spec: spec, Args: tt.args})
				if !res.IsError {
					t.Fatalf("not refused: %+v", res)
				}
				got = resultText(t, res)
			case "preview":
				res := toolutil.Dispatch(context.Background(), &toolutil.Deps{}, toolutil.Policy{SafeMode: true}, toolutil.Call{Spec: spec, Args: tt.args, Confirm: true})
				data := previewOf(t, res, &toolutil.Deps{}, spec, tt.args)
				got, _ = data["confirmNote"].(string)
				if got != "" && !strings.Contains(resultText(t, res), "- **Confirmation note**: ") {
					t.Fatalf("the text lacks the note: %q", resultText(t, res))
				}
			}
			if strings.Contains(got, runNote) != tt.wantNote {
				t.Fatalf("%s: note shown=%v, want %v: %q", tt.path, !tt.wantNote, tt.wantNote, got)
			}
			if runs.Load() != 0 {
				t.Fatal("the action ran")
			}
		})
	}
}

// A note that Lists a parameter names every value in the question and in
// the refusal, not "[2 items]" (system.upgrade_job_start).
func TestConfirmNote_ListsInQuestionAndRefusal(t *testing.T) {
	var runs, asked atomic.Int32
	var message atomic.Value
	spec := updaterRunSpec(&runs, &toolutil.ConfirmNote{Text: runNote, Lists: "resourceIds"})
	args := map[string]any{"name": "n", "resourceIds": []any{"env-a", "0"}}
	client := elicitClient{protocol: protocolLegacy, handler: answering("decline", &asked, &message)}
	callThroughSession(t, spec, toolutil.Policy{}, client, args, false)
	question, _ := message.Load().(string)
	refusal := resultText(t, toolutil.Dispatch(context.Background(), &toolutil.Deps{}, toolutil.Policy{}, toolutil.Call{Spec: spec, Args: args}))
	for _, got := range []string{question, refusal} {
		if !strings.Contains(got, `resourceIds: "env-a", "0".`) {
			t.Errorf("the IDs are not named: %q", got)
		}
	}
	if runs.Load() != 0 {
		t.Fatal("the action ran")
	}
}

// setResourceIDs replaces the schema of the resourceIds property of s.
func setResourceIDs(s *toolutil.ActionSpec, v any) {
	props, _ := s.InputSchema["properties"].(map[string]any)
	props["resourceIds"] = v
}

func TestOverlay_ConfirmNote(t *testing.T) {
	var runs atomic.Int32
	note := &toolutil.ConfirmNote{Text: runNote}
	specs := []toolutil.ActionSpec{*updaterRunSpec(&runs, nil)}
	out := toolutil.Overlay{"updater.run": {Usage: "u"}}.MustApply(specs)
	if out[0].ConfirmNote != nil {
		t.Fatalf("a refinement without a note set one: %+v", out[0].ConfirmNote)
	}
	out = toolutil.Overlay{"updater.run": {ConfirmNote: note}}.MustApply(specs)
	if out[0].ConfirmNote != note || specs[0].ConfirmNote != nil {
		t.Fatalf("ConfirmNote not applied to a copy: %+v / %+v", out[0].ConfirmNote, specs[0].ConfirmNote)
	}
}
