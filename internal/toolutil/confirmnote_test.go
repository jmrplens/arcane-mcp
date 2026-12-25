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
	severalLists := &toolutil.ConfirmNote{Text: runNote, Lists: []string{"resourceIds", "skip", "tags"}}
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
		{"Lists names every value", &toolutil.ConfirmNote{Text: runNote, Lists: []string{"resourceIds"}}, map[string]any{"resourceIds": []any{"a", "0", 7.0}}, runNote + ` resourceIds: "a", "0", "7".`},
		{"Lists quotes a value on one line", &toolutil.ConfirmNote{Text: runNote, Lists: []string{"resourceIds"}}, map[string]any{"resourceIds": []any{"a\nb"}}, runNote + ` resourceIds: "a\nb".`},
		{"Lists without the list", &toolutil.ConfirmNote{Text: runNote, Lists: []string{"resourceIds"}}, map[string]any{}, runNote},
		{"Lists with an empty list", &toolutil.ConfirmNote{Text: runNote, Lists: []string{"resourceIds"}}, map[string]any{"resourceIds": []any{}}, runNote + " resourceIds: (empty list)."},
		{"Lists with a null list", &toolutil.ConfirmNote{Text: runNote, Lists: []string{"resourceIds"}}, map[string]any{"resourceIds": nil}, runNote},
		{"Lists with a value that is no list", &toolutil.ConfirmNote{Text: runNote, Lists: []string{"resourceIds"}}, map[string]any{"resourceIds": "a"}, runNote},
		{"several Lists in their order", severalLists, map[string]any{"tags": []any{"b"}, "resourceIds": []any{"a"}, "skip": []any{}}, runNote + ` resourceIds: "a". skip: (empty list). tags: "b".`},
		{"several Lists, one left out", severalLists, map[string]any{"tags": []any{"b"}}, runNote + ` tags: "b".`},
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

// Values repeats a scalar argument whole where the question could cut it or
// leave it out, and never lets it pass for another one. An entry of Lists is
// shown the same way.
func TestConfirmNoteFor_Values(t *testing.T) {
	const notVisible = " (without its control or invisible characters)"
	label := strings.Repeat("a", 63)
	longHost := strings.Join([]string{label, label, label, strings.Repeat("b", 49), "example"}, ".") // 249 characters
	sha := strings.Repeat("0123456789abcdef", 4)
	tests := []struct {
		name  string
		value any
		want  string
	}{
		{"a URL", "https://plugins.example.com/index.json", `"https://plugins.example.com/index.json"`},
		{"a SHA-256 whole", sha, `"` + sha + `"`},
		{"an empty string", "", `""`},
		{"a boolean", false, "false"},
		{"a number", 7.0, "7"},
		{"a list, which its schema refuses", []any{"a", "b"}, "[2 items]"},
		{"the longest host whole", "https://" + longHost + ":65535/index.json", `"https://` + longHost + `:65535/index.json"`},
		{"300 characters whole", strings.Repeat("x", 300), `"` + strings.Repeat("x", 300) + `"`},
		{"a long path is cut and says so", "https://evil.example/" + strings.Repeat("x", 400), `"https://evil.example/` + strings.Repeat("x", 279) + `" (the first 300 of 421 characters)`},
		{"characters, not bytes, are counted", strings.Repeat("\u00e9", 300), `"` + strings.Repeat(`\u00e9`, 300) + `"`},
		{"a login that looks like a host", "https://good.example@evil.example/i.json", `"https://evil.example/i.json"`},
		{"a login with a password", "https://good.example:pw@evil.example/i.json", `"https://evil.example/i.json"`},
		{"a login longer than the cut", "https://" + strings.Repeat("good.example.", 40) + "@evil.example/i.json", `"https://evil.example/i.json"`},
		{"an @ in the path does not name the host", "https://evil.example:443/x@good.example", `"https://evil.example:443/(hidden)"`},
		{"the path before an @ in the query", "https://git.example:443/evil/repo/index.json?x=@", `"https://git.example:443/evil/repo/index.json?(hidden)"`},
		{"the path before an @ in the fragment", "https://git.example:443/evil/repo#x@", `"https://git.example:443/evil/repo#(hidden)"`},
		{"the path up to the segment with an @", "https://git.example:443/evil/repo/x@1/y@2", `"https://git.example:443/evil/repo/(hidden)"`},
		{"no path before an @ in the query", "https://git.example:443?x=@", `"https://git.example:443?(hidden)"`},
		{"a password with a slash after digits", "https://user:12/word@git.example/a.git", `"https://user:12/(hidden)"`},
		{"a path that may be the rest of a password", "https://u:p@ss/wo/rd@git.example/a.git", `"https://ss/(hidden)"`},
		{"a login and an @ in the path", "https://u:pw@evil.example/x@good.example", `"https://evil.example/(hidden)"`},
		{"a login that does not parse", "https://user:p/w@evil.example/i.json", `"https://(hidden)"`},
		{"a URL without a scheme", "//evil.example:443/x@good.example", `"//(hidden)"`},
		{"a URL inside one without a host", "mirror:https://evil.example:443/x@good.example", `"mirror:https://(hidden)"`},
		{"a look-alike letter shows its code point", "https://g\u043e\u043ed.example/", `"https://g\u043e\u043ed.example/"`},
		{"a bidirectional override", "https://evil.example/\u202egpj.exe", `"https://evil.example/gpj.exe"` + notVisible},
		{"a zero-width space", "https://good.\u200bexample/", `"https://good.example/"` + notVisible},
		{"a terminal sequence", "https://evil.example/\x1b[2Kx", `"https://evil.example/x"` + notVisible},
		{"line breaks and quotes stay inside", "x\". Approved.\nAccept", `"x\". Approved.\nAccept"`},
		{"cut and cleaned", "\u200b" + strings.Repeat("x", 301), `"` + strings.Repeat("x", 300) + `" (without its control or invisible characters, the first 300 of 301 characters)`},
	}
	var runs atomic.Int32
	spec := updaterRunSpec(&runs, &toolutil.ConfirmNote{Text: runNote, Values: []string{"name"}})
	list := updaterRunSpec(&runs, &toolutil.ConfirmNote{Text: runNote, Lists: []string{"resourceIds"}})
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got, want := spec.ConfirmNoteFor(map[string]any{"name": tt.value}), runNote+" name: "+tt.want+"."; got != want {
				t.Fatalf("got  %q\nwant %q", got, want)
			}
			if _, ok := tt.value.(string); !ok {
				return
			}
			if got, want := list.ConfirmNoteFor(map[string]any{"resourceIds": []any{"first", tt.value}}), runNote+` resourceIds: "first", `+tt.want+"."; got != want {
				t.Fatalf("in a list: got  %q\nwant %q", got, want)
			}
		})
	}
	t.Run("order, and what the call leaves out", func(t *testing.T) {
		both := updaterRunSpec(&runs, &toolutil.ConfirmNote{Text: runNote, Lists: []string{"resourceIds"}, Values: []string{"name", "mode", "automatic"}})
		got := both.ConfirmNoteFor(map[string]any{"resourceIds": []any{"a"}, "automatic": true, "name": "n", "mode": nil})
		if want := runNote + ` name: "n". automatic: true. resourceIds: "a".`; got != want {
			t.Fatalf("got  %q\nwant %q", got, want)
		}
	})
}

func TestConfirmNote_Validate(t *testing.T) {
	named := func(name string) *toolutil.ConfirmNote {
		return &toolutil.ConfirmNote{Text: runNote, Values: []string{name}}
	}
	typed := func(name string, declared any) func(*toolutil.ActionSpec) {
		return func(s *toolutil.ActionSpec) {
			props, _ := s.InputSchema["properties"].(map[string]any)
			props[name] = map[string]any{"type": declared}
		}
	}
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
		{"Values a string", named("name"), nil, ""},
		{"Values a boolean", named("automatic"), nil, ""},
		{"Values an integer", named("count"), typed("count", "integer"), ""},
		{"Values a number", named("count"), typed("count", "number"), ""},
		{"Values a nullable string", named("name"), typed("name", []any{"string", "null"}), ""},
		{"Values a list", named("resourceIds"), nil, `Values "resourceIds", which is not a scalar parameter`},
		{"Values an object", named("spec"), typed("spec", "object"), `Values "spec", which is not a scalar parameter`},
		{"Values a string or a list", named("name"), typed("name", []any{"string", "array"}), `Values "name", which is not a scalar parameter`},
		{"Values an untyped parameter", named("name"), typed("name", nil), `Values "name", which is not a scalar parameter`},
		{"Values an unknown parameter", named("nope"), nil, `Values "nope", which is not a scalar parameter`},
		{"Values a credential", named("apiToken"), typed("apiToken", "string"), `Values "apiToken", whose value is never shown`},
		{"Values contents", named("envContent"), typed("envContent", "string"), `Values "envContent", whose value is never shown`},
		{"Values a webhook URL", named("webhookUrl"), typed("webhookUrl", "string"), `Values "webhookUrl", whose value is never shown`},
		{"Lists a list", &toolutil.ConfirmNote{Text: runNote, Lists: []string{"resourceIds"}}, nil, ""},
		{"Lists a nullable list", &toolutil.ConfirmNote{Text: runNote, Lists: []string{"resourceIds"}}, func(s *toolutil.ActionSpec) {
			setResourceIDs(s, map[string]any{"type": []any{"null", "array"}})
		}, ""},
		{"Lists a nullable list typed in Go", &toolutil.ConfirmNote{Text: runNote, Lists: []string{"resourceIds"}}, func(s *toolutil.ActionSpec) {
			setResourceIDs(s, map[string]any{"type": []string{"null", "array"}})
		}, ""},
		{"Lists a nullable scalar", &toolutil.ConfirmNote{Text: runNote, Lists: []string{"resourceIds"}}, func(s *toolutil.ActionSpec) {
			setResourceIDs(s, map[string]any{"type": []any{"null", "string"}})
		}, "not a list parameter"},
		{"Lists an untyped parameter", &toolutil.ConfirmNote{Text: runNote, Lists: []string{"resourceIds"}}, func(s *toolutil.ActionSpec) {
			setResourceIDs(s, map[string]any{})
		}, "not a list parameter"},
		{"Lists a parameter that is no list", &toolutil.ConfirmNote{Text: runNote, Lists: []string{"name"}}, nil, `Lists "name", which is not a list parameter`},
		{"Lists a list and a parameter that is no list", &toolutil.ConfirmNote{Text: runNote, Lists: []string{"resourceIds", "name"}}, nil, `Lists "name", which is not a list parameter`},
		{"Lists an unknown parameter", &toolutil.ConfirmNote{Text: runNote, Lists: []string{"nope"}}, nil, `Lists "nope", which is not a list parameter`},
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
	spec := updaterRunSpec(&runs, &toolutil.ConfirmNote{Text: runNote, Lists: []string{"resourceIds"}})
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
