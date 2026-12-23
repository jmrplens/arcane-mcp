// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package config

import (
	"flag"
	"testing"
)

func TestFlagVariable_UsageShapes(t *testing.T) {
	tests := []struct {
		usage string
		want  string
	}{
		{"listen address (ARCANE_MCP_HTTP_ADDR)", "ARCANE_MCP_HTTP_ADDR"},
		{"(ARCANE_URL)", "ARCANE_URL"},
		{"an unclosed (ARCANE_URL", ""},
		{"no variable", ""},
		{"closed only)", ""},
	}
	for _, tt := range tests {
		t.Run(tt.usage, func(t *testing.T) {
			if got := flagVariable(&flag.Flag{Usage: tt.usage}); got != tt.want {
				t.Errorf("flagVariable(%q) = %q, want %q", tt.usage, got, tt.want)
			}
		})
	}
}
