// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// appendText adds the note to the first text block, or as a block of its
// own when the result has none.
func TestAppendText(t *testing.T) {
	res := &mcp.CallToolResult{Content: []mcp.Content{&mcp.EmbeddedResource{}, &mcp.TextContent{Text: "body\n\n"}}}
	appendText(res, "note")
	if got, _ := res.Content[1].(*mcp.TextContent); got == nil || got.Text != "body\n\nnote" {
		t.Fatalf("text = %v", res.Content[1])
	}
	bare := &mcp.CallToolResult{Content: []mcp.Content{&mcp.EmbeddedResource{}}}
	appendText(bare, "note")
	if len(bare.Content) != 2 {
		t.Fatalf("content = %v", bare.Content)
	}
	if got, _ := bare.Content[1].(*mcp.TextContent); got == nil || got.Text != "note" {
		t.Fatalf("content = %v", bare.Content)
	}
}
