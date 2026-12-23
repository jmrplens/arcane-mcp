// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package config_test

import (
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/config"
)

// TestLoad_OutputSchemas reads ARCANE_MCP_OUTPUT_SCHEMAS: on when unset (an
// off switch, as ARCANE_MCP_ICONS), off when asked, and a value that is not
// on or off stops the server.
func TestLoad_OutputSchemas(t *testing.T) {
	for value, want := range map[string]bool{"": true, "  ": true, "off": false, "false": false, "0": false, "on": true, "1": true, "Yes": true} {
		isolate(t, map[string]string{"ARCANE_URL": "http://a", "ARCANE_API_KEY": "k", "ARCANE_MCP_OUTPUT_SCHEMAS": value}, "")
		c, err := config.Load(nil)
		if err != nil {
			t.Fatalf("ARCANE_MCP_OUTPUT_SCHEMAS=%q: %v", value, err)
		}
		if got := !c.DisableOutputSchemas; got != want {
			t.Errorf("ARCANE_MCP_OUTPUT_SCHEMAS=%q: on %v, want %v", value, got, want)
		}
	}
	isolate(t, map[string]string{"ARCANE_URL": "http://a", "ARCANE_API_KEY": "k", "ARCANE_MCP_OUTPUT_SCHEMAS": "sometimes"}, "")
	if _, err := config.Load(nil); err == nil || !strings.Contains(err.Error(), `ARCANE_MCP_OUTPUT_SCHEMAS="sometimes" is not on or off`) {
		t.Fatalf("an unreadable value: %v", err)
	}
	var help strings.Builder
	config.Usage(&help)
	if !strings.Contains(help.String(), "ARCANE_MCP_OUTPUT_SCHEMAS\n") {
		t.Error("--help does not list ARCANE_MCP_OUTPUT_SCHEMAS")
	}
	if _, after, _ := strings.Cut(help.String(), "ARCANE_MCP_OUTPUT_SCHEMAS\n"); !strings.Contains(strings.SplitN(after, "\n  ARCANE", 2)[0], "(default true)") {
		t.Errorf("--help does not give the default true:\n%s", after)
	}
}

// The home dotenv file turns output schemas off like the environment
// (D55), and the environment wins over it.
func TestLoad_OutputSchemas_FromTheHomeFile(t *testing.T) {
	env := map[string]string{"ARCANE_URL": "http://a", "ARCANE_API_KEY": "k"}
	isolate(t, env, "ARCANE_MCP_OUTPUT_SCHEMAS=off\n")
	c, err := config.Load(nil)
	if err != nil || !c.DisableOutputSchemas {
		t.Fatalf("home file off: %v, disabled %v", err, c != nil && c.DisableOutputSchemas)
	}
	env["ARCANE_MCP_OUTPUT_SCHEMAS"] = "on"
	isolate(t, env, "ARCANE_MCP_OUTPUT_SCHEMAS=off\n")
	if c, err = config.Load(nil); err != nil || c.DisableOutputSchemas {
		t.Fatalf("the environment did not win: %v, disabled %v", err, c != nil && c.DisableOutputSchemas)
	}
}
