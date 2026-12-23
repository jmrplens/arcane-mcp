// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package config_test

import (
	"maps"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/config"
)

// TestLoad_Icons reads ARCANE_MCP_ICONS: on when unset, off when asked, and
// a value that is not on or off stops the server like the other switches.
func TestLoad_Icons(t *testing.T) {
	base := map[string]string{"ARCANE_URL": "http://a", "ARCANE_API_KEY": "k"}
	for _, tc := range []struct {
		value   string
		disable bool
	}{{"", false}, {"on", false}, {"true", false}, {"off", true}, {"0", true}, {"No", true}} {
		env := map[string]string{"ARCANE_MCP_ICONS": tc.value}
		maps.Copy(env, base)
		isolate(t, env, "")
		c, err := config.Load(nil)
		if err != nil {
			t.Fatalf("ARCANE_MCP_ICONS=%q: %v", tc.value, err)
		}
		if c.DisableIcons != tc.disable {
			t.Errorf("ARCANE_MCP_ICONS=%q: DisableIcons %v, want %v", tc.value, c.DisableIcons, tc.disable)
		}
	}
	env := map[string]string{"ARCANE_MCP_ICONS": "hidden"}
	maps.Copy(env, base)
	isolate(t, env, "")
	if _, err := config.Load(nil); err == nil || !strings.Contains(err.Error(), `ARCANE_MCP_ICONS="hidden" is not on or off`) {
		t.Fatalf("an unreadable ARCANE_MCP_ICONS: %v", err)
	}
	var help strings.Builder
	config.Usage(&help)
	if !strings.Contains(help.String(), "ARCANE_MCP_ICONS\n") || !strings.Contains(help.String(), "(default true)") {
		t.Errorf("--help does not document ARCANE_MCP_ICONS:\n%s", help.String())
	}
}
