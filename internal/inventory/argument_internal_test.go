// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package inventory

import (
	"slices"
	"testing"
)

func TestInputEnum(t *testing.T) {
	schema := map[string]any{"properties": map[string]any{
		"action":  map[string]any{"enum": []any{"stop", "kill"}},
		"number":  map[string]any{"enum": []any{"a", 1}},
		"empty":   map[string]any{"enum": []any{}},
		"no-enum": map[string]any{"type": "string"},
	}}
	if got, ok := inputEnum(schema, "action"); !ok || !slices.Equal(got, []string{"kill", "stop"}) {
		t.Errorf("action: %v %v", got, ok)
	}
	for _, name := range []string{"number", "empty", "no-enum", "missing"} {
		if got, ok := inputEnum(schema, name); ok || got != nil {
			t.Errorf("%s: %v %v", name, got, ok)
		}
	}
	if _, ok := inputEnum(map[string]any{}, "action"); ok {
		t.Error("a schema without properties has an enum")
	}
}

func TestNamesEnvironment(t *testing.T) {
	for path, want := range map[string]bool{
		"/agents/0/containers": true,
		"/agents/0":            false,
		"/agents":              false,
		"/environments/0/x":    false,
		"/users/0/roles":       false,
	} {
		if got := namesEnvironment(path); got != want {
			t.Errorf("namesEnvironment(%q) = %v, want %v", path, got, want)
		}
	}
}
