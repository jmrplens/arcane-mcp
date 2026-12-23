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

// jobRunSpec is shaped like job.run: jobId (required, a string) names the
// job, scheduled-prune destroys, and so does every gitops-sync:<syncId>
// child. kind (optional, Arcane's default "gitops-sync:x") and level (an
// enum) and mixed (a string or an integer) exercise the other shapes a
// Prefix condition can meet.
func jobRunSpec(runs *atomic.Int32, when ...toolutil.DestructiveCondition) *toolutil.ActionSpec {
	return &toolutil.ActionSpec{
		ID: "job.run", Domain: "job", Action: "run", Title: "Run a job", Description: "d",
		OperationID: "job-action", Mutating: true, Destructive: true,
		DestructiveWhen: when,
		InputSchema: map[string]any{
			"type":     "object",
			"required": []any{"jobId"},
			"properties": map[string]any{
				"jobId": map[string]any{"type": "string"},
				"kind":  map[string]any{"type": "string"},
				"level": map[string]any{"type": "string", "enum": []any{"low", "gitops-sync:all", "high"}},
				"mixed": map[string]any{"type": []any{"string", "integer"}},
				"count": map[string]any{"type": "integer"},
				"code":  map[string]any{"type": []any{"string", "integer"}, "enum": []any{1.0, "gitops-sync:all"}},
				"tier":  map[string]any{"type": "string", "enum": []any{"a", "b"}, "default": "zzz"},
			},
		},
		Handler: func(context.Context, *toolutil.Deps, *toolutil.ActionSpec, map[string]any) (*toolutil.Result, error) {
			runs.Add(1)
			return &toolutil.Result{Data: map[string]any{"status": "ok"}}, nil
		},
	}
}

var (
	gitopsChild = toolutil.DestructiveCondition{Param: "jobId", Prefix: "gitops-sync:"}
	pruneJob    = toolutil.DestructiveCondition{Param: "jobId", Values: []any{"scheduled-prune"}}
)

func TestDestructiveFor_Prefix(t *testing.T) {
	var runs atomic.Int32
	tests := []struct {
		name string
		when []toolutil.DestructiveCondition
		args map[string]any
		want bool
	}{
		{"a child", []toolutil.DestructiveCondition{gitopsChild}, map[string]any{"jobId": "gitops-sync:3f6c2b9e"}, true},
		{"the prefix alone", []toolutil.DestructiveCondition{gitopsChild}, map[string]any{"jobId": "gitops-sync:"}, true},
		{"upper case folded", []toolutil.DestructiveCondition{gitopsChild}, map[string]any{"jobId": "GitOps-Sync:abc"}, true},
		{"spaces trimmed", []toolutil.DestructiveCondition{gitopsChild}, map[string]any{"jobId": "  gitops-sync:abc "}, true},
		{"without the colon", []toolutil.DestructiveCondition{gitopsChild}, map[string]any{"jobId": "gitops-sync"}, false},
		{"another child family", []toolutil.DestructiveCondition{gitopsChild}, map[string]any{"jobId": "volume-backup:abc"}, false},
		{"the prefix inside, not at the start", []toolutil.DestructiveCondition{gitopsChild}, map[string]any{"jobId": "x-gitops-sync:abc"}, false},
		{"a fixed job", []toolutil.DestructiveCondition{gitopsChild}, map[string]any{"jobId": "docker-client-refresh"}, false},
		{"missing, no default", []toolutil.DestructiveCondition{gitopsChild}, map[string]any{}, false},
		{"a number on a string fails safe", []toolutil.DestructiveCondition{gitopsChild}, map[string]any{"jobId": 3.0}, true},
		{"an object fails safe", []toolutil.DestructiveCondition{gitopsChild}, map[string]any{"jobId": map[string]any{"id": "x"}}, true},
		{"a number the type admits fails safe", []toolutil.DestructiveCondition{{Param: "mixed", Prefix: "gitops-sync:", Default: "x"}}, map[string]any{"mixed": 7.0}, true},
		{"a string of a mixed type compared", []toolutil.DestructiveCondition{{Param: "mixed", Prefix: "gitops-sync:", Default: "x"}}, map[string]any{"mixed": "other"}, false},
		{"absent judged as its Default", []toolutil.DestructiveCondition{{Param: "kind", Prefix: "gitops-sync:", Default: "gitops-sync:x"}}, map[string]any{}, true},
		{"absent with a Default that does not start with it", []toolutil.DestructiveCondition{{Param: "kind", Prefix: "gitops-sync:", Default: "scheduled-prune"}}, map[string]any{}, false},
		{"enum value that starts with it", []toolutil.DestructiveCondition{{Param: "level", Prefix: "gitops-sync:", Default: "low"}}, map[string]any{"level": "gitops-sync:all"}, true},
		{"enum value that does not", []toolutil.DestructiveCondition{{Param: "level", Prefix: "gitops-sync:", Default: "low"}}, map[string]any{"level": "high"}, false},
		{"value outside the enum fails safe", []toolutil.DestructiveCondition{{Param: "level", Prefix: "gitops-sync:", Default: "low"}}, map[string]any{"level": "medium"}, true},
		{"with values: the value", []toolutil.DestructiveCondition{pruneJob, gitopsChild}, map[string]any{"jobId": "scheduled-prune"}, true},
		{"with values: the prefix", []toolutil.DestructiveCondition{pruneJob, gitopsChild}, map[string]any{"jobId": "gitops-sync:a"}, true},
		{"with values: neither", []toolutil.DestructiveCondition{pruneJob, gitopsChild}, map[string]any{"jobId": "auto-heal"}, false},
		{"absent with a Default that is not a string fails safe", []toolutil.DestructiveCondition{{Param: "mixed", Prefix: "gitops-sync:", Default: 7.0}}, map[string]any{}, true},
		{"a number in a mixed enum fails safe", []toolutil.DestructiveCondition{{Param: "code", Prefix: "gitops-sync:", Default: "gitops-sync:all"}}, map[string]any{"code": 1.0}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			spec := jobRunSpec(&runs, tt.when...)
			if err := spec.Validate(); err != nil {
				t.Fatalf("Validate: %v", err)
			}
			if got := spec.DestructiveFor(tt.args); got != tt.want {
				t.Fatalf("DestructiveFor(%v) = %v, want %v", tt.args, got, tt.want)
			}
		})
	}
}

func TestDestructiveWhenText_Prefix(t *testing.T) {
	var runs atomic.Int32
	tests := []struct {
		when []toolutil.DestructiveCondition
		want string
	}{
		{[]toolutil.DestructiveCondition{gitopsChild}, `jobId starts with "gitops-sync:"`},
		{[]toolutil.DestructiveCondition{pruneJob, gitopsChild}, `jobId is scheduled-prune or jobId starts with "gitops-sync:"`},
		{[]toolutil.DestructiveCondition{{Param: "kind", Prefix: "gitops-sync:", Default: "gitops-sync:x"}}, `kind starts with "gitops-sync:" or is absent`},
		{[]toolutil.DestructiveCondition{{Param: "kind", Prefix: "gitops-sync:", Default: "other"}}, `kind starts with "gitops-sync:"`},
		// The text says what DestructiveFor does with an absent argument,
		// fail-safe cases included: a Default the prefix cannot compare,
		// and a schema default outside the enum.
		{[]toolutil.DestructiveCondition{{Param: "mixed", Prefix: "gitops-sync:", Default: 7.0}}, `mixed starts with "gitops-sync:" or is absent`},
		{[]toolutil.DestructiveCondition{{Param: "tier", Values: []any{"a"}}}, "tier is a or absent"},
	}
	for _, tt := range tests {
		spec := jobRunSpec(&runs, tt.when...)
		if got := spec.DestructiveWhenText(); got != tt.want {
			t.Errorf("DestructiveWhenText(%+v) = %q, want %q", tt.when, got, tt.want)
		}
		if absent := spec.DestructiveFor(map[string]any{"jobId": "docker-client-refresh"}); absent != strings.Contains(tt.want, "absent") {
			t.Errorf("DestructiveFor with %s absent = %v, but the text is %q", tt.when[0].Param, absent, tt.want)
		}
	}
	if d := toolutil.ActionDescription(jobRunSpec(&runs, pruneJob, gitopsChild), "confirm"); !strings.Contains(d, `Destructive when jobId is scheduled-prune or jobId starts with "gitops-sync:": such calls require confirm=true`) {
		t.Fatalf("description = %q", d)
	}
}

func TestDestructiveWhen_Validate_Prefix(t *testing.T) {
	var runs atomic.Int32
	tests := []struct {
		name string
		c    toolutil.DestructiveCondition
		want string
	}{
		{"valid", gitopsChild, ""},
		{"values with a prefix", toolutil.DestructiveCondition{Param: "jobId", Prefix: "gitops-sync:", Values: []any{"x"}}, `DestructiveWhen on "jobId" has a Prefix, which takes no Values`},
		{"present with a prefix", toolutil.DestructiveCondition{Param: "jobId", Present: true, Prefix: "gitops-sync:"}, `DestructiveWhen on "jobId" is Present, which takes no Values, Prefix or Default`},
		{"leading space", toolutil.DestructiveCondition{Param: "jobId", Prefix: " gitops-sync:"}, `DestructiveWhen Prefix " gitops-sync:" of "jobId" has spaces around it`},
		{"trailing space", toolutil.DestructiveCondition{Param: "jobId", Prefix: "gitops-sync: "}, "has spaces around it"},
		{"only spaces", toolutil.DestructiveCondition{Param: "jobId", Prefix: "  "}, "has spaces around it"},
		{"not a string parameter", toolutil.DestructiveCondition{Param: "count", Prefix: "1", Default: 0.0}, `DestructiveWhen Prefix "1" of "count" compares strings, which its type integer does not take`},
		{"an enum it starts none of", toolutil.DestructiveCondition{Param: "level", Prefix: "gitopz-sync:", Default: "low"}, `DestructiveWhen Prefix "gitopz-sync:" of "level" starts none of its enum`},
		{"an enum value it starts, in another case", toolutil.DestructiveCondition{Param: "level", Prefix: "GITOPS-SYNC:", Default: "low"}, ""},
		{"optional without a Default", toolutil.DestructiveCondition{Param: "kind", Prefix: "gitops-sync:"}, `DestructiveWhen on optional "kind" needs a Default`},
		{"a Default of another type", toolutil.DestructiveCondition{Param: "kind", Prefix: "gitops-sync:", Default: 1.0}, `Default 1 of "kind" is not of its type string`},
		{"a Default outside the enum", toolutil.DestructiveCondition{Param: "level", Prefix: "gitops-sync:", Default: "medium"}, `Default medium of "level" is not in its enum`},
		{"a string Default on a mixed type", toolutil.DestructiveCondition{Param: "mixed", Prefix: "gitops-sync:", Default: "x"}, ""},
		{"a mixed enum with a string value it starts", toolutil.DestructiveCondition{Param: "code", Prefix: "gitops-sync:", Default: 1.0}, ""},
		{"a mixed enum with no string value it starts", toolutil.DestructiveCondition{Param: "code", Prefix: "1", Default: 1.0}, `DestructiveWhen Prefix "1" of "code" starts none of its enum`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := jobRunSpec(&runs, tt.c).Validate()
			switch {
			case tt.want == "" && err != nil:
				t.Fatalf("Validate: %v", err)
			case tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)):
				t.Fatalf("Validate = %v, want %q", err, tt.want)
			}
		})
	}
}

// A ConfirmNote narrowed by a Prefix condition is shown for the calls the
// prefix matches, and its conditions are checked as DestructiveWhen's are.
func TestConfirmNote_Prefix(t *testing.T) {
	var runs atomic.Int32
	spec := jobRunSpec(&runs, pruneJob, gitopsChild)
	spec.ConfirmNote = &toolutil.ConfirmNote{Text: "A sync runs.", When: []toolutil.DestructiveCondition{gitopsChild}}
	if err := spec.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	for args, want := range map[string]string{"gitops-sync:a": "A sync runs.", "GITOPS-SYNC:a": "A sync runs.", "scheduled-prune": "", "auto-heal": ""} {
		if got := spec.ConfirmNoteFor(map[string]any{"jobId": args}); got != want {
			t.Errorf("ConfirmNoteFor(jobId %q) = %q, want %q", args, got, want)
		}
	}
	for name, tt := range map[string]struct {
		c    toolutil.DestructiveCondition
		want string
	}{
		"values with a prefix":  {toolutil.DestructiveCondition{Param: "jobId", Prefix: "gitops-sync:", Values: []any{"x"}}, `ConfirmNote condition on "jobId" has a Prefix, which takes no Values`},
		"present with a prefix": {toolutil.DestructiveCondition{Param: "jobId", Present: true, Prefix: "gitops-sync:"}, `ConfirmNote condition on "jobId" is Present, which takes no Values, Prefix or Default`},
		"spaces":                {toolutil.DestructiveCondition{Param: "jobId", Prefix: "gitops-sync: "}, `ConfirmNote: Prefix "gitops-sync: " of "jobId" has spaces around it`},
		"enum":                  {toolutil.DestructiveCondition{Param: "level", Prefix: "nope", Default: "low"}, `ConfirmNote: Prefix "nope" of "level" starts none of its enum`},
		"optional":              {toolutil.DestructiveCondition{Param: "kind", Prefix: "gitops-sync:"}, `ConfirmNote condition on optional "kind" needs a Default`},
		"default type":          {toolutil.DestructiveCondition{Param: "kind", Prefix: "gitops-sync:", Default: true}, `ConfirmNote: DestructiveWhen Default true of "kind" is not of its type string`},
	} {
		bad := jobRunSpec(&runs, pruneJob, gitopsChild)
		bad.ConfirmNote = &toolutil.ConfirmNote{Text: "t.", When: []toolutil.DestructiveCondition{tt.c}}
		if err := bad.Validate(); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: Validate = %v, want %q", name, err, tt.want)
		}
	}
}

// A call the prefix matches is refused without confirm, names the
// condition, and runs with it; one it does not match runs without.
func TestDispatch_Prefix(t *testing.T) {
	var runs atomic.Int32
	spec := jobRunSpec(&runs, pruneJob, gitopsChild)
	res := toolutil.Dispatch(context.Background(), &toolutil.Deps{}, toolutil.Policy{}, toolutil.Call{Spec: spec, Args: map[string]any{"jobId": "gitops-sync:abc"}})
	if !res.IsError || runs.Load() != 0 {
		t.Fatalf("a gitops-sync child ran without confirm: runs=%d", runs.Load())
	}
	if text := resultText(t, res); !strings.Contains(text, `is destructive when jobId starts with "gitops-sync:", as in this call`) || strings.Contains(text, "scheduled-prune") || !strings.Contains(text, "confirm: true") {
		t.Fatalf("refusal = %q", text)
	}
	res = toolutil.Dispatch(context.Background(), &toolutil.Deps{}, toolutil.Policy{}, toolutil.Call{Spec: spec, Args: map[string]any{"jobId": "gitops-sync:abc"}, Confirm: true})
	if res.IsError || runs.Load() != 1 {
		t.Fatalf("with confirm: IsError=%v runs=%d", res.IsError, runs.Load())
	}
	res = toolutil.Dispatch(context.Background(), &toolutil.Deps{}, toolutil.Policy{}, toolutil.Call{Spec: spec, Args: map[string]any{"jobId": "volume-backup:abc"}})
	if res.IsError || runs.Load() != 2 {
		t.Fatalf("another child: IsError=%v runs=%d", res.IsError, runs.Load())
	}
}
