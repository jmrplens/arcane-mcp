// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil_test

import (
	"bytes"
	"context"
	"log/slog"
	"maps"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// settingsLikeSpec is shaped like settings.environment_update: body is a
// map of setting key to string value (additionalProperties), and opts an
// object with declared properties, for conditions on a property of an
// object argument (DestructiveCondition.Key).
func settingsLikeSpec(runs *atomic.Int32, when ...toolutil.DestructiveCondition) *toolutil.ActionSpec {
	return &toolutil.ActionSpec{
		ID: "settings.environment_update", Domain: "settings", Action: "environment_update", Title: "Update environment settings", Description: "d",
		OperationID: "update-environment-settings", Mutating: true, Destructive: true,
		DestructiveWhen: when,
		InputSchema: map[string]any{
			"type":     "object",
			"required": []any{"body", "spec"},
			"properties": map[string]any{
				"body": map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "string"}},
				"opts": map[string]any{"type": "object", "properties": map[string]any{
					"mode":  map[string]any{"type": "string", "enum": []any{"keep", "wipe"}},
					"level": map[string]any{"type": "integer", "default": 1.0},
				}},
				"spec": map[string]any{"type": "object", "required": []any{"kind"}, "properties": map[string]any{
					"kind": map[string]any{"type": "string"},
				}},
				"free": map[string]any{"type": "object"},
				"yaml": map[string]any{"type": "string"},
				"name": map[string]any{"type": "string"},
			},
		},
		Handler: func(context.Context, *toolutil.Deps, *toolutil.ActionSpec, map[string]any) (*toolutil.Result, error) {
			runs.Add(1)
			return &toolutil.Result{Data: map[string]any{"status": "ok"}}, nil
		},
	}
}

var (
	tokenPassed  = toolutil.DestructiveCondition{Param: "body", Key: "githubToken", Present: true}
	secretPassed = toolutil.DestructiveCondition{Param: "body", Key: "depotToken", Present: true}
	modeWipe     = toolutil.DestructiveCondition{Param: "opts", Key: "mode", Values: []any{"wipe"}, Default: "keep"}
)

// A Key condition judges one property of an object argument with the
// semantics of a top-level one, and fails safe on an argument it cannot
// look into.
func TestDestructiveFor_Key(t *testing.T) {
	var runs atomic.Int32
	tests := []struct {
		name string
		when []toolutil.DestructiveCondition
		args map[string]any
		want bool
	}{
		{"object absent", []toolutil.DestructiveCondition{tokenPassed}, map[string]any{}, false},
		{"object null", []toolutil.DestructiveCondition{tokenPassed}, map[string]any{"body": nil}, false},
		{"object without the key", []toolutil.DestructiveCondition{tokenPassed}, map[string]any{"body": map[string]any{"autoUpdate": "true"}}, false},
		{"key with a value", []toolutil.DestructiveCondition{tokenPassed}, map[string]any{"body": map[string]any{"githubToken": "ghp_x"}}, true},
		{"key empty, which clears", []toolutil.DestructiveCondition{tokenPassed}, map[string]any{"body": map[string]any{"githubToken": ""}}, true},
		{"key null", []toolutil.DestructiveCondition{tokenPassed}, map[string]any{"body": map[string]any{"githubToken": nil}}, true},
		{"key of another letter case is another key", []toolutil.DestructiveCondition{tokenPassed}, map[string]any{"body": map[string]any{"GithubToken": "x"}}, false},
		{"second condition", []toolutil.DestructiveCondition{tokenPassed, secretPassed}, map[string]any{"body": map[string]any{"depotToken": "d"}}, true},
		{"the key at the top level is not the key", []toolutil.DestructiveCondition{tokenPassed}, map[string]any{"githubToken": "x", "body": map[string]any{}}, false},
		{"object a string: fail safe", []toolutil.DestructiveCondition{tokenPassed}, map[string]any{"body": "githubToken=x"}, true},
		{"object a list: fail safe", []toolutil.DestructiveCondition{tokenPassed}, map[string]any{"body": []any{"githubToken"}}, true},
		{"values: listed", []toolutil.DestructiveCondition{modeWipe}, map[string]any{"opts": map[string]any{"mode": " Wipe"}}, true},
		{"values: other", []toolutil.DestructiveCondition{modeWipe}, map[string]any{"opts": map[string]any{"mode": "keep"}}, false},
		{"values: key absent is its Default", []toolutil.DestructiveCondition{modeWipe}, map[string]any{"opts": map[string]any{}}, false},
		// Validate refuses an undeclared parameter; judged anyway, it has no
		// schema to narrow the comparison.
		{"undeclared parameter: listed", []toolutil.DestructiveCondition{{Param: "ghost", Key: "mode", Values: []any{"wipe"}, Default: "keep"}}, map[string]any{"ghost": map[string]any{"mode": "wipe"}}, true},
		{"undeclared parameter: other", []toolutil.DestructiveCondition{{Param: "ghost", Key: "mode", Values: []any{"wipe"}, Default: "keep"}}, map[string]any{"ghost": map[string]any{"mode": "keep"}}, false},
		{"values: object absent is the Default", []toolutil.DestructiveCondition{modeWipe}, map[string]any{}, false},
		{"values: outside the key's enum fails safe", []toolutil.DestructiveCondition{modeWipe}, map[string]any{"opts": map[string]any{"mode": "shred"}}, true},
		{"values: not the key's type fails safe", []toolutil.DestructiveCondition{modeWipe}, map[string]any{"opts": map[string]any{"mode": 2.0}}, true},
		{"values: a Default that destroys", []toolutil.DestructiveCondition{{Param: "opts", Key: "mode", Values: []any{"wipe"}, Default: "wipe"}}, map[string]any{"opts": map[string]any{}}, true},
		{"values: the key's schema default", []toolutil.DestructiveCondition{{Param: "opts", Key: "level", Values: []any{1.0}}}, map[string]any{}, true},
		{"prefix on a key", []toolutil.DestructiveCondition{{Param: "body", Key: "projectsDirectory", Prefix: "/etc", Default: ""}}, map[string]any{"body": map[string]any{"projectsDirectory": "/ETC/x"}}, true},
		{"prefix on a key, other value", []toolutil.DestructiveCondition{{Param: "body", Key: "projectsDirectory", Prefix: "/etc", Default: ""}}, map[string]any{"body": map[string]any{"projectsDirectory": "/srv"}}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := settingsLikeSpec(&runs, tt.when...).DestructiveFor(tt.args); got != tt.want {
				t.Fatalf("DestructiveFor(%v) = %v, want %v", tt.args, got, tt.want)
			}
		})
	}
}

// The served texts name a Key condition's argument Param.Key.
func TestDestructiveWhenText_Key(t *testing.T) {
	var runs atomic.Int32
	for _, tt := range []struct {
		when []toolutil.DestructiveCondition
		want string
	}{
		{[]toolutil.DestructiveCondition{tokenPassed, secretPassed}, "body.githubToken is passed or body.depotToken is passed"},
		{[]toolutil.DestructiveCondition{modeWipe}, "opts.mode is wipe"},
		{[]toolutil.DestructiveCondition{{Param: "opts", Key: "mode", Values: []any{"wipe"}, Default: "wipe"}}, "opts.mode is wipe or absent"},
		{[]toolutil.DestructiveCondition{{Param: "body", Key: "projectsDirectory", Prefix: "/etc", Default: ""}}, `body.projectsDirectory starts with "/etc"`},
		{[]toolutil.DestructiveCondition{{Param: "opts", Key: "level", Values: []any{1.0}}}, "opts.level is 1 or absent"},
	} {
		if got := settingsLikeSpec(&runs, tt.when...).DestructiveWhenText(); got != tt.want {
			t.Errorf("DestructiveWhenText = %q, want %q", got, tt.want)
		}
	}
}

// declaresSecret is a Holds predicate for the tests: a string holding
// "kind: Secret", and anything that is not a string (it cannot be read).
func declaresSecret(v any) bool {
	s, ok := v.(string)
	return !ok || strings.Contains(s, "kind: Secret")
}

var yamlSecret = toolutil.DestructiveCondition{Param: "yaml", Holds: declaresSecret, Says: "declares a document of kind Secret"}

// A Holds condition is decided by its predicate, absent arguments
// included, and described by Says.
func TestDestructiveFor_Holds(t *testing.T) {
	var runs atomic.Int32
	spec := settingsLikeSpec(&runs, yamlSecret)
	for _, tt := range []struct {
		args map[string]any
		want bool
	}{
		{map[string]any{"yaml": "kind: Pod"}, false},
		{map[string]any{"yaml": "kind: Pod\n---\nkind: Secret"}, true},
		{map[string]any{"yaml": 3.0}, true},
		{map[string]any{}, true}, // Holds(nil): not a string here
	} {
		if got := spec.DestructiveFor(tt.args); got != tt.want {
			t.Errorf("DestructiveFor(%v) = %v, want %v", tt.args, got, tt.want)
		}
	}
	// The texts say "or is absent" when Holds(nil) is true, as the value
	// lists do, so a call without the argument is not described as one
	// that declares a Secret.
	spec = settingsLikeSpec(&runs, yamlSecret, modeWipe)
	if got := spec.DestructiveWhenText(); got != "yaml declares a document of kind Secret or is absent or opts.mode is wipe" {
		t.Fatalf("DestructiveWhenText = %q", got)
	}
	readable := toolutil.DestructiveCondition{Param: "yaml", Holds: func(v any) bool { return v != nil && declaresSecret(v) }, Says: "declares a document of kind Secret"}
	spec = settingsLikeSpec(&runs, readable, modeWipe)
	if got := spec.DestructiveWhenText(); got != "yaml declares a document of kind Secret or opts.mode is wipe" {
		t.Fatalf("DestructiveWhenText without absent = %q", got)
	}
	if spec.DestructiveFor(map[string]any{}) {
		t.Fatal("DestructiveFor without yaml = true, want false")
	}
	// The predicate is asked for the value, not for a Default.
	var seen []any
	spy := toolutil.DestructiveCondition{Param: "name", Holds: func(v any) bool { seen = append(seen, v); return false }, Says: "is odd"}
	settingsLikeSpec(&runs, spy).DestructiveFor(map[string]any{"name": "n"})
	if len(seen) != 1 || seen[0] != "n" {
		t.Fatalf("Holds saw %v, want [n]", seen)
	}
}

// Key and Holds conditions are checked at declaration, so a misspelled key, an
// object that cannot have it, or text that cannot be served is caught.
func TestDestructiveWhen_ValidateKeyAndHolds(t *testing.T) {
	var runs atomic.Int32
	tests := []struct {
		name string
		c    toolutil.DestructiveCondition
		want string
	}{
		{"present key on a map", tokenPassed, ""},
		{"values key with a Default", modeWipe, ""},
		{"key on an object of any keys", toolutil.DestructiveCondition{Param: "free", Key: "x", Present: true}, ""},
		{"required key of a required object needs no Default", toolutil.DestructiveCondition{Param: "spec", Key: "kind", Values: []any{"Secret"}}, ""},
		{"the key's schema default stands in", toolutil.DestructiveCondition{Param: "opts", Key: "level", Values: []any{1.0}}, ""},
		{"holds with says", yamlSecret, ""},
		{"key with a semicolon", toolutil.DestructiveCondition{Param: "body", Key: "a;b", Present: true}, `DestructiveWhen on "body" has Key "a;b", which may hold only letters, digits, '_' and '-' (D47)`},
		{"key with a dot", toolutil.DestructiveCondition{Param: "body", Key: "a.b", Present: true}, `has Key "a.b"`},
		{"key with a space", toolutil.DestructiveCondition{Param: "body", Key: "a b", Present: true}, `has Key "a b"`},
		{"key on a string parameter", toolutil.DestructiveCondition{Param: "name", Key: "x", Present: true}, `DestructiveWhen Key "x" needs "name" to be an object parameter, which its type string is not`},
		{"key not declared", toolutil.DestructiveCondition{Param: "opts", Key: "mdoe", Values: []any{"wipe"}, Default: "keep"}, `DestructiveWhen Key "mdoe" is not a property of "opts"`},
		{"key value outside its enum", toolutil.DestructiveCondition{Param: "opts", Key: "mode", Values: []any{"wpie"}, Default: "keep"}, `DestructiveWhen value wpie of "opts.mode" is not in its enum`},
		{"key value of another type", toolutil.DestructiveCondition{Param: "body", Key: "x", Values: []any{true}, Default: ""}, `value true of "body.x" is not of its type string`},
		{"key optional without a Default", toolutil.DestructiveCondition{Param: "opts", Key: "mode", Values: []any{"wipe"}}, `DestructiveWhen on optional "opts.mode" needs a Default`},
		{"key of a required object, optional itself", toolutil.DestructiveCondition{Param: "body", Key: "x", Values: []any{"y"}}, `on optional "body.x" needs a Default`},
		{"key prefix with spaces", toolutil.DestructiveCondition{Param: "body", Key: "x", Prefix: " /etc", Default: ""}, `Prefix " /etc" of "body.x" has spaces around it`},
		{"key present with values", toolutil.DestructiveCondition{Param: "body", Key: "x", Present: true, Values: []any{"y"}}, `on "body.x" is Present, which takes no Values, Prefix or Default`},
		{"key with no values", toolutil.DestructiveCondition{Param: "body", Key: "x"}, `on "body.x" lists no values`},
		{"holds without says", toolutil.DestructiveCondition{Param: "yaml", Holds: declaresSecret}, `DestructiveWhen on "yaml" has Holds without Says`},
		{"says without holds", toolutil.DestructiveCondition{Param: "yaml", Says: "declares a Secret", Present: true}, `DestructiveWhen on "yaml" has Says without Holds`},
		{"holds with values", toolutil.DestructiveCondition{Param: "yaml", Holds: declaresSecret, Says: "x", Values: []any{"a"}}, `is decided by Holds, which takes no Values, Default, Present, Prefix or Key`},
		{"holds with a default", toolutil.DestructiveCondition{Param: "yaml", Holds: declaresSecret, Says: "x", Default: "a"}, "is decided by Holds"},
		{"holds with present", toolutil.DestructiveCondition{Param: "yaml", Holds: declaresSecret, Says: "x", Present: true}, "is decided by Holds"},
		{"holds with a prefix", toolutil.DestructiveCondition{Param: "yaml", Holds: declaresSecret, Says: "x", Prefix: "a"}, "is decided by Holds"},
		{"holds with a key", toolutil.DestructiveCondition{Param: "body", Holds: declaresSecret, Says: "x", Key: "a"}, "is decided by Holds"},
		{"says with a semicolon", toolutil.DestructiveCondition{Param: "yaml", Holds: declaresSecret, Says: "declares a; Secret"}, `DestructiveWhen on "yaml" has a Says that holds ';'`},
		{"says not ASCII", toolutil.DestructiveCondition{Param: "yaml", Holds: declaresSecret, Says: "declares a Secret…"}, `has a Says that holds '…'`},
		{"says blank", toolutil.DestructiveCondition{Param: "yaml", Holds: declaresSecret, Says: " "}, `has a Says that is empty`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := settingsLikeSpec(&runs, tt.c).Validate()
			switch {
			case tt.want == "" && err != nil:
				t.Fatalf("Validate: %v", err)
			case tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)):
				t.Fatalf("Validate = %v, want %q", err, tt.want)
			}
		})
	}
}

// An object schema that refuses other keys (additionalProperties false)
// has no schema for an undeclared key, and one that declares the key gives
// it its own.
func TestDestructiveWhen_ValidateKeyAdditionalProperties(t *testing.T) {
	var runs atomic.Int32
	spec := settingsLikeSpec(&runs, toolutil.DestructiveCondition{Param: "free", Key: "x", Present: true})
	props, _ := spec.InputSchema["properties"].(map[string]any)
	props["free"] = map[string]any{"type": "object", "additionalProperties": false}
	if err := spec.Validate(); err == nil || !strings.Contains(err.Error(), `Key "x" is not a property of "free"`) {
		t.Fatalf("Validate = %v", err)
	}
	props["free"] = map[string]any{"type": []any{"object", "null"}, "additionalProperties": false, "properties": map[string]any{"x": map[string]any{"type": "string"}}}
	if err := spec.Validate(); err != nil {
		t.Fatalf("Validate with the key declared: %v", err)
	}
	props["free"] = map[string]any{"type": []string{"object"}, "additionalProperties": true}
	if err := spec.Validate(); err != nil {
		t.Fatalf("Validate with any key allowed: %v", err)
	}
	props["free"] = map[string]any{"additionalProperties": true}
	if err := spec.Validate(); err == nil || !strings.Contains(err.Error(), `which its type <nil> is not`) {
		t.Fatalf("Validate without a type = %v", err)
	}
}

// ConfirmNote.When takes Key and Holds conditions, checked the same way.
func TestConfirmNote_KeyAndHolds(t *testing.T) {
	var runs atomic.Int32
	spec := settingsLikeSpec(&runs, tokenPassed, modeWipe)
	spec.ConfirmNote = &toolutil.ConfirmNote{Text: "The stored token is replaced.", When: []toolutil.DestructiveCondition{tokenPassed}}
	if err := spec.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if got := spec.ConfirmNoteFor(map[string]any{"body": map[string]any{"githubToken": ""}}); got != "The stored token is replaced." {
		t.Fatalf("note for a token = %q", got)
	}
	if got := spec.ConfirmNoteFor(map[string]any{"opts": map[string]any{"mode": "wipe"}}); got != "" {
		t.Fatalf("note for a wipe without a token = %q", got)
	}
	spec.ConfirmNote.When = []toolutil.DestructiveCondition{yamlSecret}
	spec.DestructiveWhen = append(spec.DestructiveWhen, yamlSecret)
	if got := spec.ConfirmNoteFor(map[string]any{"yaml": "kind: Secret"}); got != "The stored token is replaced." {
		t.Fatalf("note for a Holds condition = %q", got)
	}
	for _, tt := range []struct {
		c    toolutil.DestructiveCondition
		want string
	}{
		{toolutil.DestructiveCondition{Param: "opts", Key: "mdoe", Present: true}, `ConfirmNote condition Key "mdoe" is not a property of "opts"`},
		{toolutil.DestructiveCondition{Param: "body", Key: "a;b", Present: true}, `ConfirmNote condition on "body" has Key "a;b"`},
		{toolutil.DestructiveCondition{Param: "opts", Key: "mode", Values: []any{"wipe"}}, `ConfirmNote condition on optional "opts.mode" needs a Default`},
		// The key is optional although its object is required: an absent
		// body.x would match nothing and the note would never be shown.
		{toolutil.DestructiveCondition{Param: "body", Key: "x", Values: []any{"y"}}, `ConfirmNote condition on optional "body.x" needs a Default`},
		{toolutil.DestructiveCondition{Param: "body", Key: "x", Values: []any{"y"}, Default: ""}, ""},
		{toolutil.DestructiveCondition{Param: "opts", Key: "mode", Values: []any{"wpie"}, Default: "keep"}, `ConfirmNote: DestructiveWhen value wpie of "opts.mode" is not in its enum`},
		{toolutil.DestructiveCondition{Param: "spec", Key: "kind", Values: []any{"Secret"}}, ""},
		{yamlSecret, ""}, // Holds decides: no Values or Default to check
		{toolutil.DestructiveCondition{Param: "yaml", Holds: declaresSecret}, `ConfirmNote condition on "yaml" has Holds without Says`},
	} {
		spec.ConfirmNote.When = []toolutil.DestructiveCondition{tt.c}
		err := spec.Validate()
		switch {
		case tt.want == "" && err != nil:
			t.Errorf("Validate(%+v): %v", tt.c, err)
		case tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)):
			t.Errorf("Validate(%+v) = %v, want %q", tt.c, err, tt.want)
		}
	}
}

// A key its object requires is still absent when the object is optional
// and left out, and an absent key matches nothing: so a Values condition
// on it needs a Default, in DestructiveWhen and in ConfirmNote.When, as
// one on an optional key does. Only a required key of a required object
// is always passed.
func TestDestructiveWhen_RequiredKeyOfOptionalObject(t *testing.T) {
	var runs atomic.Int32
	strict := map[string]any{"type": "object", "required": []any{"mode"}, "properties": map[string]any{
		"mode": map[string]any{"type": "string", "enum": []any{"keep", "wipe"}},
	}}
	wipe := toolutil.DestructiveCondition{Param: "strict", Key: "mode", Values: []any{"wipe"}}
	withStrict := func(when ...toolutil.DestructiveCondition) *toolutil.ActionSpec {
		spec := settingsLikeSpec(&runs, when...)
		props, _ := spec.InputSchema["properties"].(map[string]any)
		props["strict"] = strict
		return spec
	}
	if err := withStrict(wipe).Validate(); err == nil || !strings.Contains(err.Error(), `DestructiveWhen on optional "strict.mode" needs a Default`) {
		t.Errorf("DestructiveWhen Validate = %v", err)
	}
	spec := withStrict(tokenPassed)
	spec.ConfirmNote = &toolutil.ConfirmNote{Text: "Wiped.", When: []toolutil.DestructiveCondition{wipe}}
	if err := spec.Validate(); err == nil || !strings.Contains(err.Error(), `ConfirmNote condition on optional "strict.mode" needs a Default`) {
		t.Errorf("ConfirmNote Validate = %v", err)
	}
	// With a Default the absent object is judged by it.
	wipe.Default = "wipe"
	spec = withStrict(wipe)
	if err := spec.Validate(); err != nil {
		t.Fatalf("Validate with a Default: %v", err)
	}
	if !spec.DestructiveFor(map[string]any{"body": map[string]any{}, "spec": map[string]any{"kind": "k"}}) {
		t.Fatal("DestructiveFor without strict = false, want the Default to decide")
	}
}

// Dispatch asks only for the calls whose object argument carries the key,
// says so with the key named, and records which kind each call was.
func TestDispatch_KeyCondition(t *testing.T) {
	var runs atomic.Int32
	spec := settingsLikeSpec(&runs, tokenPassed, secretPassed)
	spec.ConfirmNote = &toolutil.ConfirmNote{Text: "A value replaces the stored secret."}
	var logBuf bytes.Buffer
	audit := toolutil.AuditOptions{Logger: slog.New(slog.NewTextHandler(&logBuf, nil))}

	res := toolutil.Dispatch(context.Background(), &toolutil.Deps{}, toolutil.Policy{Audit: audit}, toolutil.Call{Spec: spec, Args: map[string]any{"body": map[string]any{"autoUpdate": "true"}, "spec": map[string]any{"kind": "k"}}})
	if res.IsError || runs.Load() != 1 || !strings.Contains(logBuf.String(), "destructive=false") {
		t.Fatalf("harmless call: IsError=%v runs=%d %q audit=%s", res.IsError, runs.Load(), resultText(t, res), logBuf.String())
	}
	logBuf.Reset()
	res = toolutil.Dispatch(context.Background(), &toolutil.Deps{}, toolutil.Policy{Audit: audit}, toolutil.Call{Spec: spec, Args: map[string]any{"body": map[string]any{"depotToken": ""}, "spec": map[string]any{"kind": "k"}}})
	if !res.IsError || runs.Load() != 1 {
		t.Fatalf("secret call without confirm ran: runs=%d", runs.Load())
	}
	text := resultText(t, res)
	// The refusal names the condition the call meets, not the others.
	if !strings.Contains(text, "is destructive when body.depotToken is passed, as in this call") || strings.Contains(text, "githubToken") || !strings.Contains(text, "A value replaces the stored secret.") {
		t.Fatalf("refusal = %q", text)
	}
	if !strings.Contains(logBuf.String(), "destructive=true") {
		t.Fatalf("audit = %s", logBuf.String())
	}
	if d := toolutil.ActionDescription(spec, "confirm"); !strings.Contains(d, "Destructive when body.githubToken is passed or body.depotToken is passed: such calls require confirm=true") {
		t.Fatalf("description = %q", d)
	}
}

// The confirmation question shows the argument and the keys of an object
// that made the call destructive, first and however many other keys the
// object holds, so the user does not approve a hidden secret key.
func TestDispatch_KeyCondition_QuestionShowsTheKey(t *testing.T) {
	many := map[string]any{"autoUpdate": "true", "autoUpdateInterval": "60", "containerOperationTimeout": "30", "dockerApiTimeout": "30", "trivyServerToken": "t0k"}
	tests := []struct {
		name    string
		when    []toolutil.DestructiveCondition
		args    map[string]any
		want    string
		without []string
	}{
		{
			"the key past the first four comes first, its value hidden",
			[]toolutil.DestructiveCondition{{Param: "body", Key: "trivyServerToken", Present: true}},
			map[string]any{"body": many, "spec": map[string]any{"kind": "k"}},
			`on body={trivyServerToken=(hidden), autoUpdate="true", autoUpdateInterval="60", containerOperationTimeout="30", +1 more}, spec={kind="k"}`,
			[]string{"t0k"},
		},
		{
			"every met key is shown, beyond the cap",
			[]toolutil.DestructiveCondition{
				{Param: "body", Key: "e5", Present: true},
				{Param: "body", Key: "e6", Present: true},
				{Param: "body", Key: "e7", Present: true},
				{Param: "body", Key: "e8", Present: true},
				{Param: "body", Key: "e9", Present: true},
				{Param: "body", Key: "zz", Present: true},
			},
			map[string]any{"body": map[string]any{"a": "1", "e5": "5", "e6": "6", "e7": "7", "e8": "8", "e9": "9"}, "spec": map[string]any{"kind": "k"}},
			`body={e5="5", e6="6", e7="7", e8="8", e9="9", +1 more}`,
			[]string{`a="1"`},
		},
		{
			"an argument a met condition judges comes before the required ones",
			[]toolutil.DestructiveCondition{{Param: "opts", Key: "mode", Values: []any{"wipe"}, Default: "keep"}},
			map[string]any{"body": map[string]any{"a": "1"}, "spec": map[string]any{"kind": "k"}, "opts": map[string]any{"mode": "wipe"}},
			`on opts={mode="wipe"}, body={a="1"}, spec={kind="k"}`,
			nil,
		},
		{
			// The refusal says "grants is passed": the question shows it
			// is null (every grant removed), first. A null argument no
			// condition judges stays out, as one not passed (one only an
			// unmet condition judges: the next case).
			"an argument passed as null that a met condition judges",
			[]toolutil.DestructiveCondition{{Param: "grants", Present: true}},
			map[string]any{"body": map[string]any{"a": "1"}, "spec": map[string]any{"kind": "k"}, "grants": nil, "note": nil},
			`on grants=null, body={a="1"}, spec={kind="k"}?`,
			[]string{"note"},
		},
		{
			// Only the conditions the call meets count: opts and name are
			// judged by conditions it does not meet, so opts keeps its
			// place after the required arguments and name, passed as
			// null, stays out. Counting every condition would put
			// name=null and opts before spec.
			"arguments only an unmet condition judges are not ranked first",
			[]toolutil.DestructiveCondition{tokenPassed, modeWipe, {Param: "name", Values: []any{"x"}, Default: ""}},
			map[string]any{"body": map[string]any{"githubToken": "s3cret"}, "spec": map[string]any{"kind": "k"}, "opts": map[string]any{"mode": "keep"}, "name": nil},
			`on body={githubToken=(hidden)}, spec={kind="k"}, opts={mode="keep"}?`,
			[]string{"name=null", "s3cret"},
		},
		{
			"a null credential is shown as null",
			[]toolutil.DestructiveCondition{{Param: "token", Present: true}},
			map[string]any{"body": map[string]any{"a": "1"}, "spec": map[string]any{"kind": "k"}, "token": nil},
			`on token=null, body=`,
			[]string{"(hidden)"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var runs atomic.Int32
			spec := settingsLikeSpec(&runs, tt.when...)
			nullable := map[string]any{"type": []any{"array", "null"}, "items": map[string]any{"type": "string"}}
			props, _ := spec.InputSchema["properties"].(map[string]any)
			for _, name := range []string{"grants", "token", "note"} {
				props[name] = nullable
			}
			props["name"] = map[string]any{"type": []any{"string", "null"}}
			res := toolutil.Dispatch(t.Context(), &toolutil.Deps{}, toolutil.Policy{}, toolutil.Call{Spec: spec, Args: tt.args, Request: mrtrRequest(nil, "")})
			q, ok := res.InputRequests["arcane_confirm"].(*mcp.ElicitParams)
			if !ok {
				t.Fatalf("no question: %+v", res)
			}
			if !strings.Contains(q.Message, tt.want) {
				t.Fatalf("question %q lacks %q", q.Message, tt.want)
			}
			for _, w := range tt.without {
				if strings.Contains(q.Message, w) {
					t.Fatalf("question %q contains %q", q.Message, w)
				}
			}
		})
	}
}

// A call that meets a condition only by failing safe (a value the check
// cannot compare, an argument it cannot look into) is refused for what the
// check could not read, not for a value the call does not have.
func TestDispatch_FailSafeRefusalSaysSo(t *testing.T) {
	mode := toolutil.DestructiveCondition{Param: "free", Key: "mode", Values: []any{"wipe"}, Default: "keep"}
	syncID := toolutil.DestructiveCondition{Param: "free", Key: "id", Prefix: "gitops-sync:"}
	tok := toolutil.DestructiveCondition{Param: "blob", Key: "tok", Present: true}
	// A predicate judges any value, an object too: what it says stands.
	kindK := toolutil.DestructiveCondition{Param: "spec", Holds: func(v any) bool {
		m, _ := v.(map[string]any)
		return m["kind"] == "k"
	}, Says: "has kind k"}
	// A Present condition met by a list, and a condition met by an absent
	// argument through its Default, are met as such: neither value is one
	// the check failed to compare.
	grants := toolutil.DestructiveCondition{Param: "grants", Present: true}
	dry := toolutil.DestructiveCondition{Param: "dry", Values: []any{false}, Default: false}
	for _, tc := range []struct {
		name    string
		when    toolutil.DestructiveCondition
		value   map[string]any
		want    string
		without string
	}{
		{"an object where a scalar is compared", mode, map[string]any{"free": map[string]any{"mode": map[string]any{"a": 1.0}}}, "when free.mode holds a value this check cannot compare, as in this call", "is wipe"},
		{"a value that matches", mode, map[string]any{"free": map[string]any{"mode": "wipe"}}, "when free.mode is wipe, as in this call", "cannot compare"},
		{"a number where a prefix is compared", syncID, map[string]any{"free": map[string]any{"id": 5.0}}, "when free.id holds a value this check cannot compare, as in this call", "starts with"},
		{"a string that has the prefix", syncID, map[string]any{"free": map[string]any{"id": "gitops-sync:1"}}, `when free.id starts with "gitops-sync:", as in this call`, "cannot compare"},
		{"a string where an object is looked into", tok, map[string]any{"blob": "tok=x"}, "when blob is not an object this check can look into, as in this call", "is passed"},
		{"an object with the key", tok, map[string]any{"blob": map[string]any{"tok": "x"}}, "when blob.tok is passed, as in this call", "look into"},
		{"an object a predicate judges", kindK, nil, "when spec has kind k, as in this call", "cannot compare"},
		{"a list where a Present condition looks", grants, map[string]any{"grants": []any{"u1"}}, "when grants is passed, as in this call", "cannot compare"},
		{"an absent argument met by its default", dry, nil, "when dry is false or absent, as in this call", "cannot compare"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var runs atomic.Int32
			spec := settingsLikeSpec(&runs, tc.when)
			props, _ := spec.InputSchema["properties"].(map[string]any)
			props["blob"] = map[string]any{"type": []any{"object", "string"}}
			props["grants"] = map[string]any{"type": "array", "items": map[string]any{"type": "string"}}
			props["dry"] = map[string]any{"type": "boolean"}
			args := map[string]any{"body": map[string]any{}, "spec": map[string]any{"kind": "k"}}
			maps.Copy(args, tc.value)
			res := toolutil.Dispatch(t.Context(), &toolutil.Deps{}, toolutil.Policy{}, toolutil.Call{Spec: spec, Args: args})
			text := resultText(t, res)
			if !res.IsError || runs.Load() != 0 || !strings.Contains(text, tc.want) || strings.Contains(text, tc.without) {
				t.Fatalf("result %q, runs %d, want %q without %q", text, runs.Load(), tc.want, tc.without)
			}
		})
	}
	// Two Key conditions on an argument that is not an object say so once.
	var runs atomic.Int32
	spec := settingsLikeSpec(&runs, tok, toolutil.DestructiveCondition{Param: "blob", Key: "other", Present: true})
	props, _ := spec.InputSchema["properties"].(map[string]any)
	props["blob"] = map[string]any{"type": []any{"object", "string"}}
	args := map[string]any{"body": map[string]any{}, "spec": map[string]any{"kind": "k"}, "blob": "tok=x"}
	res := toolutil.Dispatch(t.Context(), &toolutil.Deps{}, toolutil.Policy{}, toolutil.Call{Spec: spec, Args: args})
	if text := resultText(t, res); !res.IsError || strings.Count(text, "blob is not an object this check can look into") != 1 {
		t.Fatalf("two Key conditions on a string: %q", text)
	}
}
