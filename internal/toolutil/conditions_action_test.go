// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil_test

// Cases for the ActionSpec conditions gobco reported as evaluated only one
// way, and the mutants gremlins reported as surviving (D48).

import (
	"context"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// typedSpec is a conditionally destructive action whose conditions sit on
// an integer, an untyped and a multi-typed property.
func typedSpec(when ...toolutil.DestructiveCondition) *toolutil.ActionSpec {
	return &toolutil.ActionSpec{
		ID: "x.act", Domain: "x", Action: "act", Title: "Act", Description: "d", OperationID: "x-act",
		Mutating: true, Destructive: true, DestructiveWhen: when,
		InputSchema: map[string]any{"type": "object", "properties": map[string]any{
			"count": map[string]any{"type": "integer"},
			"any":   map[string]any{},
			"multi": map[string]any{"type": []any{"string", 5.0}},
		}},
		Handler: func(context.Context, *toolutil.Deps, *toolutil.ActionSpec, map[string]any) (*toolutil.Result, error) {
			return &toolutil.Result{}, nil
		},
	}
}

func TestDestructiveFor_NumbersAndUntypedValues(t *testing.T) {
	countTwo := toolutil.DestructiveCondition{Param: "count", Values: []any{2.0}}
	anyOne := toolutil.DestructiveCondition{Param: "any", Values: []any{1.0}}
	anyX := toolutil.DestructiveCondition{Param: "any", Values: []any{"x"}}
	anyTrue := toolutil.DestructiveCondition{Param: "any", Values: []any{true}}
	multiA := toolutil.DestructiveCondition{Param: "multi", Values: []any{"a"}}
	anyEmpty := toolutil.DestructiveCondition{Param: "any", Values: []any{""}}
	anyZero := toolutil.DestructiveCondition{Param: "any", Values: []any{0.0}}
	tests := []struct {
		name string
		when toolutil.DestructiveCondition
		args map[string]any
		want bool
	}{
		{"an int equal to a listed float", countTwo, map[string]any{"count": 2}, true},
		{"an int64 not listed", countTwo, map[string]any{"count": int64(3)}, false},
		{"an int64 listed", countTwo, map[string]any{"count": int64(2)}, true},
		{"an integer property takes a JSON number", countTwo, map[string]any{"count": 2.0}, true},
		{"a string is not a listed number", anyOne, map[string]any{"any": "1"}, false},
		{"a boolean is not a listed number", anyOne, map[string]any{"any": true}, false},
		{"an int equal to a listed number", anyOne, map[string]any{"any": 1}, true},
		{"a number is not a listed string", anyX, map[string]any{"any": 5.0}, false},
		{"a listed boolean", anyTrue, map[string]any{"any": true}, true},
		{"a number is not a listed boolean", anyTrue, map[string]any{"any": 1.0}, false},
		{"a string on an integer property fails safe", countTwo, map[string]any{"count": "2"}, true},
		{"another boolean", anyTrue, map[string]any{"any": false}, false},
		{"a type list with a stray entry", multiA, map[string]any{"multi": "a"}, true},
		{"a type list: another value", multiA, map[string]any{"multi": "b"}, false},
		// A value of one kind against a listed value of another never
		// matches, even where the other kind's zero would compare equal
		// (the empty string, the number 0).
		{"a number is not a listed empty string", anyEmpty, map[string]any{"any": 5.0}, false},
		{"false is not a listed zero", anyZero, map[string]any{"any": false}, false},
		{"a listed zero", anyZero, map[string]any{"any": 0}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := typedSpec(tt.when).DestructiveFor(tt.args); got != tt.want {
				t.Errorf("DestructiveFor(%v) = %v, want %v", tt.args, got, tt.want)
			}
		})
	}
}

func TestDestructiveWhen_Validate_GoIntegerValues(t *testing.T) {
	spec := typedSpec(toolutil.DestructiveCondition{Param: "count", Values: []any{2, int64(3)}, Default: 0})
	if err := spec.Validate(); err != nil {
		t.Errorf("Validate: %v", err)
	}
	if got := spec.DestructiveWhenText(); got != "count is 2 or 3" {
		t.Errorf("DestructiveWhenText = %q", got)
	}
	spec = typedSpec(toolutil.DestructiveCondition{Param: "count", Values: []any{[]any{2.0}}, Default: 0})
	if err := spec.Validate(); err == nil || !strings.Contains(err.Error(), "is not a scalar") {
		t.Errorf("Validate with a list value = %v", err)
	}
}
