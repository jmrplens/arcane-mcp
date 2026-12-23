// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package config_test

import (
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/config"
)

func init() {
	configKeys = append(configKeys, "ARCANE_MCP_STDIO_MAX_LINE_BYTES")
	stdioVariables = append(stdioVariables, "ARCANE_MCP_STDIO_MAX_LINE_BYTES")
}

// ARCANE_MCP_STDIO_MAX_LINE_BYTES defaults to the SDK's 16 MiB frame, takes
// any positive size, and stops the server on anything else: a stdio line is
// always bounded.
func TestLoad_StdioMaxLineBytes(t *testing.T) {
	tests := []struct {
		value   string
		want    int
		wantErr string
	}{
		{"", config.DefaultStdioMaxLineBytes, ""},
		{"1048576", 1 << 20, ""},
		{"0", 0, "ARCANE_MCP_STDIO_MAX_LINE_BYTES must be positive"},
		{"-5", 0, "ARCANE_MCP_STDIO_MAX_LINE_BYTES must be positive"},
		{"4MiB", 0, "ARCANE_MCP_STDIO_MAX_LINE_BYTES"},
	}
	for _, tt := range tests {
		t.Run(tt.value, func(t *testing.T) {
			env := map[string]string{"ARCANE_URL": "http://a", "ARCANE_API_KEY": "k"}
			if tt.value != "" {
				env["ARCANE_MCP_STDIO_MAX_LINE_BYTES"] = tt.value
			}
			isolate(t, env, "")
			c, err := config.Load(nil)
			switch {
			case tt.wantErr != "":
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("Load = %v, want an error naming %q", err, tt.wantErr)
				}
			case err != nil:
				t.Fatalf("Load: %v", err)
			case c.StdioMaxLineBytes != tt.want:
				t.Fatalf("StdioMaxLineBytes = %d, want %d", c.StdioMaxLineBytes, tt.want)
			}
		})
	}
	if config.DefaultStdioMaxLineBytes != 16<<20 {
		t.Fatalf("DefaultStdioMaxLineBytes = %d, want the SDK's 16 MiB", config.DefaultStdioMaxLineBytes)
	}
}
