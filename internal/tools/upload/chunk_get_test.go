// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package upload_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/upload"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
	"github.com/jmrplens/arcane-mcp/v3/internal/wiring"
)

// TestChunkGet_OverTheCap holds what upload.chunk_get's usage says of a
// chunk over ARCANE_MCP_MAX_DOWNLOAD_BYTES (Arcane v3.2.1 sends every chunk
// as application/octet-stream, upload/handler.go ReadChunk): a binary one
// comes back with no bytes and a note, a text one cut at the limit with
// truncated true.
func TestChunkGet_OverTheCap(t *testing.T) {
	cat, err := wiring.BuildCatalog(wiring.Options{})
	if err != nil {
		t.Fatalf("BuildCatalog: %v", err)
	}
	spec, ok := cat.Lookup(upload.ActionChunkGet)
	if !ok {
		t.Fatal("upload.chunk_get missing")
	}
	for name, tc := range map[string]struct {
		body        string
		wantContent any
		wantNote    string
	}{
		"binary": {body: "\x00\x01\x02\x03\x04\x05\x06\x07", wantContent: nil, wantNote: "Binary download exceeds 4 bytes"},
		"text":   {body: "abcdefgh", wantContent: "abcd", wantNote: "Output truncated at 4 bytes"},
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api/agents/0/uploads/image/3f9a1c7e5b2d8046/chunks/0" {
					t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
				}
				w.Header().Set("Content-Type", "application/octet-stream")
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			c, _ := arcane.New(arcane.Options{BaseURL: srv.URL, APIKey: "k"})
			deps := &toolutil.Deps{Client: c, EnvironmentID: "0", MaxDownloadBytes: 4}
			res, runErr := spec.Run(context.Background(), deps, map[string]any{"kind": "image", "uploadId": "3f9a1c7e5b2d8046", "index": 0})
			if runErr != nil {
				t.Fatalf("Run: %v", runErr)
			}
			note, _ := res.Data["note"].(string)
			if res.Data["truncated"] != true || res.Data["content"] != tc.wantContent || !strings.Contains(note, tc.wantNote) || len(res.Extra) != 0 {
				t.Fatalf("result = %v, %d extra blocks", res.Data, len(res.Extra))
			}
		})
	}
}
