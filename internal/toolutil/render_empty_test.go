// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// An action's RenderHint.Empty replaces the generic "No items." of an empty
// list, with its action IDs spelled for the calling surface; the generic
// line stays when the action has none or names one that is not served.
func TestFinish_EmptyListText(t *testing.T) {
	served := func(ids ...string) func(string) (*toolutil.ActionSpec, bool) {
		return func(id string) (*toolutil.ActionSpec, bool) {
			if slices.Contains(ids, id) {
				return &toolutil.ActionSpec{ID: id}, true
			}
			return nil, false
		}
	}
	individual := toolutil.RenderOptions{
		Surface: toolutil.SurfaceIndividual, Lookup: served("environment.list"),
		IndividualToolName: func(id string) string { return "arcane_" + strings.ReplaceAll(id, ".", "_") },
	}
	tests := []struct {
		name    string
		empty   string
		items   any
		opts    toolutil.RenderOptions
		want    string
		notWant string
	}{
		{"generic without a hint", "", []any{}, toolutil.RenderOptions{}, "0 item(s)\n\nNo items.\n", ""},
		{"hint, canonical IDs", "No things match. Check `environment.list`.", []any{}, toolutil.RenderOptions{}, "0 item(s)\n\nNo things match. Check `environment.list`.\n", "No items."},
		{"hint, null items", "No things match.", nil, toolutil.RenderOptions{}, "No things match.\n", "No items."},
		{"hint spelled for the individual surface", "No things match. Check `environment.list`.", []any{}, individual, "No things match. Check `arcane_environment_list`.\n", ""},
		{"hint naming an unserved action falls back", "Make one with `thing.create`.", []any{}, individual, "No items.\n", "thing.create"},
		{"hint on one line", "  No things\nmatch.  ", []any{}, toolutil.RenderOptions{}, "No things match.\n", ""},
		{"items present, hint unused", "No things match.", []any{map[string]any{"id": "1", "name": "a"}}, toolutil.RenderOptions{}, "1 item(s)", "No things match."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			spec := &toolutil.ActionSpec{ID: "thing.list", Domain: "thing", Action: "list", Title: "List things", Rendering: toolutil.RenderHint{Empty: tt.empty}}
			res := toolutil.Finish(spec, data(map[string]any{"items": tt.items}), tt.opts)
			text := resultText(t, res)
			if !strings.Contains(text, tt.want) {
				t.Errorf("text %q\nmissing %q", text, tt.want)
			}
			if tt.notWant != "" && strings.Contains(text, tt.notWant) {
				t.Errorf("text %q\ncontains %q", text, tt.notWant)
			}
		})
	}
}

// An overlay sets Empty without touching the other rendering fields, and
// ValidateRendering refuses an empty-list text that names an undeclared
// action.
func TestRenderHintEmpty_OverlayAndValidation(t *testing.T) {
	out, err := toolutil.Overlay{"a.list": {Rendering: toolutil.RenderHint{Empty: "None."}}}.Apply([]toolutil.ActionSpec{
		{ID: "a.list", Rendering: toolutil.RenderHint{Columns: []string{"id", "name"}}},
	})
	if err != nil || out[0].Rendering.Empty != "None." || len(out[0].Rendering.Columns) != 2 {
		t.Fatalf("Apply = %+v, %v", out, err)
	}
	tests := []struct {
		name  string
		empty string
		want  string
	}{
		{"declared", "Use `a.list`.", ""},
		{"undeclared", "Use `gone.create`.", `a.list: empty-list text names "gone.create", which is not a declared action`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			verr := toolutil.ValidateRendering([]toolutil.ActionSpec{{ID: "a.list", Rendering: toolutil.RenderHint{Empty: tt.empty}}})
			switch {
			case tt.want == "" && verr != nil:
				t.Fatalf("err = %v", verr)
			case tt.want != "" && (verr == nil || !strings.Contains(verr.Error(), tt.want)):
				t.Fatalf("err = %v, want %q", verr, tt.want)
			}
		})
	}
}
