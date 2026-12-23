// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build stdioe2e

package stdioe2e

import (
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
)

// TestOutputSchemas_DefaultAndOff starts the binary on the individual
// surface: by default every tool declares an output schema (D59), and with
// ARCANE_MCP_OUTPUT_SCHEMAS=off none does. The live validator
// (E2E_VALIDATE_OUTPUT) relies on the off switch to read Arcane's values
// before the server conforms them.
func TestOutputSchemas_DefaultAndOff(t *testing.T) {
	f := fake(t)
	want := len(wantTools(t, "individual", actioncatalog.Options{}))
	for _, tc := range []struct {
		name  string
		extra map[string]string
		with  int
	}{
		{"default", nil, want},
		{"on", map[string]string{"ARCANE_MCP_OUTPUT_SCHEMAS": "on"}, want},
		{"off", map[string]string{"ARCANE_MCP_OUTPUT_SCHEMAS": "off"}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := config(f)
			cfg.Surface = "individual"
			cfg.Extra = tc.extra
			listed := listTools(t, connect(t, cfg).Session)
			with := 0
			for _, tool := range listed {
				schema, _ := tool.OutputSchema.(map[string]any)
				if schema != nil {
					if schema["type"] != "object" {
						t.Errorf("%s: output schema root %v", tool.Name, schema["type"])
					}
					with++
				}
			}
			if len(listed) != want || with != tc.with {
				t.Fatalf("%d tools, %d with an output schema; want %d and %d", len(listed), with, want, tc.with)
			}
		})
	}
}
