// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package config_test

import (
	"strconv"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/config"
)

// TestLoad_CountOutOfRange: a count the platform's int cannot hold is refused
// as out of range and never wrapped into another number (4294967296 would be
// 0 in 32 bits, which turns several of these limits off). The 32-bit rows
// only mean something in a run with GOARCH=386.
func TestLoad_CountOutOfRange(t *testing.T) {
	values := []string{"9223372036854775808", "-9223372036854775809"}
	if strconv.IntSize == 32 {
		values = append(values, "2147483648", "4294967296", "4294967297")
	}
	for _, name := range []string{
		"ARCANE_MCP_STDIO_MAX_LINE_BYTES",
		"ARCANE_MCP_HTTP_MAX_API_KEYS",
		"ARCANE_MCP_HTTP_MAX_API_KEYS_PER_CLIENT",
		"ARCANE_MCP_HTTP_MAX_SESSIONS",
		"ARCANE_MCP_HTTP_MAX_CONCURRENT_REQUESTS",
		"ARCANE_MCP_HTTP_AUTH_MAX_FAILURES",
		"ARCANE_MCP_HTTP_AUTH_NETWORK_FACTOR",
		"ARCANE_MCP_HTTP_RATE_LIMIT_BURST",
		"ARCANE_MCP_HTTP_DISCOVERY_RATE_LIMIT_BURST",
	} {
		for _, value := range values {
			t.Run(name+"="+value, func(t *testing.T) {
				isolate(t, map[string]string{
					"ARCANE_URL": "http://a", "ARCANE_API_KEY": "k", "ARCANE_MCP_HTTP_ADDR": "127.0.0.1:8080", name: value,
				}, "")
				_, err := config.Load(nil)
				if want := name + "=" + strconv.Quote(value) + " is out of range"; err == nil || !strings.Contains(err.Error(), want) {
					t.Fatalf("Load = %v, want %q", err, want)
				}
			})
		}
	}
}
