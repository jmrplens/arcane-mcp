// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil_test

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// membersSpec is shaped like group.update (Arcane v3.2.0): passing
// memberUserIds at all, even empty or null, replaces the manual members.
func membersSpec(runs *atomic.Int32, when ...toolutil.DestructiveCondition) *toolutil.ActionSpec {
	s := lifecycleSpec(runs, when...)
	props, _ := s.InputSchema["properties"].(map[string]any)
	props["memberUserIds"] = map[string]any{"type": []any{"array", "null"}, "items": map[string]any{"type": "string"}}
	return s
}

var membersPassed = toolutil.DestructiveCondition{Param: "memberUserIds", Present: true}

func TestDestructiveWhen_Present(t *testing.T) {
	var runs atomic.Int32
	spec := membersSpec(&runs, membersPassed)
	if err := spec.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	for _, tc := range []struct {
		name string
		args map[string]any
		want bool
	}{
		{"absent", map[string]any{"podId": "p", "action": "start"}, false},
		{"a list", map[string]any{"podId": "p", "action": "start", "memberUserIds": []any{"u"}}, true},
		{"an empty list", map[string]any{"podId": "p", "action": "start", "memberUserIds": []any{}}, true},
		{"null", map[string]any{"podId": "p", "action": "start", "memberUserIds": nil}, true},
	} {
		if got := spec.DestructiveFor(tc.args); got != tc.want {
			t.Errorf("%s: DestructiveFor = %v, want %v", tc.name, got, tc.want)
		}
	}
	if got := spec.DestructiveWhenText(); got != "memberUserIds is passed" {
		t.Errorf("DestructiveWhenText = %q", got)
	}
	spec.ConfirmNote = &toolutil.ConfirmNote{Text: "Replaces every manual member.", When: []toolutil.DestructiveCondition{membersPassed}}
	if err := spec.Validate(); err != nil {
		t.Fatalf("Validate with a Present ConfirmNote: %v", err)
	}
	if spec.ConfirmNoteFor(map[string]any{"memberUserIds": []any{}}) == "" || spec.ConfirmNoteFor(map[string]any{"action": "kill"}) != "" {
		t.Error("the ConfirmNote follows the Present condition")
	}
	for name, c := range map[string]toolutil.DestructiveCondition{
		"values":  {Param: "memberUserIds", Present: true, Values: []any{"x"}},
		"default": {Param: "memberUserIds", Present: true, Default: "x"},
		"prefix":  {Param: "memberUserIds", Present: true, Prefix: "x"},
	} {
		bad := membersSpec(&runs, c)
		if err := bad.Validate(); err == nil || !strings.Contains(err.Error(), `DestructiveWhen on "memberUserIds" is Present, which takes no Values, Prefix or Default`) {
			t.Errorf("Present with %s: %v", name, err)
		}
		bad = membersSpec(&runs, membersPassed)
		bad.ConfirmNote = &toolutil.ConfirmNote{Text: "t.", When: []toolutil.DestructiveCondition{c}}
		if err := bad.Validate(); err == nil || !strings.Contains(err.Error(), "ConfirmNote condition on \"memberUserIds\" is Present") {
			t.Errorf("ConfirmNote Present with %s: %v", name, err)
		}
	}
}

// TestEnvironmentID_Lists: an environmentId with a comma (Arcane v3.2.0
// reads it as a list of environments) is refused before anything runs,
// from the argument, the configured default and a handler's lookup alike.
func TestEnvironmentID_Lists(t *testing.T) {
	if err := toolutil.EnvironmentIDError("0"); err != nil {
		t.Errorf("one environment: %v", err)
	}
	if err := toolutil.EnvironmentIDError("0,2"); !errors.Is(err, toolutil.ErrEnvironmentList) || strings.ContainsAny(err.Error(), ";") {
		t.Errorf("a list: %v", err)
	}
	if err := toolutil.EnvironmentArgError(map[string]any{"environmentId": 3}); err != nil {
		t.Errorf("a non-string argument is the schema's to refuse: %v", err)
	}
	if _, err := (&toolutil.Deps{}).Environment("1,2"); !errors.Is(err, toolutil.ErrEnvironmentList) {
		t.Errorf("Environment(list): %v", err)
	}
	if _, err := (&toolutil.Deps{EnvironmentID: "1,2"}).Environment(""); !errors.Is(err, toolutil.ErrEnvironmentList) {
		t.Errorf("a configured list: %v", err)
	}
	var runs atomic.Int32
	spec := lifecycleSpec(&runs)
	props, _ := spec.InputSchema["properties"].(map[string]any)
	props["environmentId"] = map[string]any{"type": "string"}
	res := toolutil.Dispatch(context.Background(), &toolutil.Deps{}, toolutil.Policy{}, toolutil.Call{Spec: spec, Args: map[string]any{"podId": "p", "action": "kill", "environmentId": "0,2"}, Confirm: true})
	if !res.IsError || runs.Load() != 0 || !strings.Contains(resultText(t, res), "call the action once per environment") {
		t.Fatalf("a confirmed call on a list ran or was not refused: runs=%d %q", runs.Load(), resultText(t, res))
	}
}
