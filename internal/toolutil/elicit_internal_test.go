// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// TestRoundTrip_DeclaredVersion holds roundTrip to the version a call
// declares in its _meta when no session recorded one: only 2026-07-28 and
// later put the question in the result. A call without params or _meta, or
// with a version that is not a string, declares none. Sessions are covered
// through real ones (elicit_test.go, test/e2e/stdio/elicitation_mrtr_test.go).
func TestRoundTrip_DeclaredVersion(t *testing.T) {
	tests := []struct {
		name string
		req  *mcp.CallToolRequest
		want bool
	}{
		{"no params", &mcp.CallToolRequest{}, false},
		{"no _meta", &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Name: "act"}}, false},
		{"not a string", &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Meta: mcp.Meta{mcp.MetaKeyProtocolVersion: 20260728}}}, false},
		{"older", &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Meta: mcp.Meta{mcp.MetaKeyProtocolVersion: "2025-11-25"}}}, false},
		{"2026-07-28", &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Meta: mcp.Meta{mcp.MetaKeyProtocolVersion: mrtrProtocolVersion}}}, true},
		{"later", &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Meta: mcp.Meta{mcp.MetaKeyProtocolVersion: "2027-01-01"}}}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := roundTrip(tt.req); got != tt.want {
				t.Errorf("roundTrip = %v, want %v", got, tt.want)
			}
		})
	}
}
