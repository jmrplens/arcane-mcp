// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package wiring_test

import (
	"context"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/config"
	"github.com/jmrplens/arcane-mcp/v3/internal/wiring"
)

// TestHTTPHandler_Stateless_ElicitationConfirmation runs a destructive call
// without confirm through the stateless transport. On 2026-07-28 the
// question travels in an input-required result and the retried POST carries
// the answer, so elicitation works without a session. On 2025-11-25 it would
// need a server-to-client request, which a stateless POST cannot carry: the
// call falls back to the confirm refusal without asking.
func TestHTTPHandler_Stateless_ElicitationConfirmation(t *testing.T) {
	cat := catalog(t)
	tests := []struct {
		name    string
		version string
		action  string
		asked   bool
		deleted bool
		isError bool
		textHas string
	}{
		{name: "2026-07-28, accepted", action: "accept", asked: true, deleted: true},
		{name: "2026-07-28, declined", action: "decline", asked: true, textHas: "Nothing was done"},
		{name: "2025-11-25 falls back to confirm", version: "2025-11-25", action: "accept", isError: true, textHas: "confirm"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv, calls := fakeArcane(t)
			h := wiring.NewHTTPHandler(wiring.HTTPOptions{
				DefaultKey: "k",
				Stateless:  true,
				NewServer: func(string) (*mcp.Server, error) {
					return wiring.NewServer(cat, deps(t, srv.URL), wiring.Options{Surface: config.SurfaceDynamic})
				},
			})
			endpoint := httptest.NewServer(h)
			t.Cleanup(func() { h.Close(); endpoint.Close() })

			var asked atomic.Int32
			client := mcp.NewClient(&mcp.Implementation{Name: "c", Version: "c"}, &mcp.ClientOptions{
				ElicitationHandler: func(context.Context, *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
					asked.Add(1)
					return &mcp.ElicitResult{Action: tt.action}, nil
				},
			})
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cs, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: endpoint.URL, MaxRetries: -1}, &mcp.ClientSessionOptions{ProtocolVersion: tt.version})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = cs.Close() }()
			res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "arcane_execute_action", Arguments: map[string]any{
				"action": "container.delete", "params": map[string]any{"containerId": "c1"},
			}})
			if err != nil {
				t.Fatal(err)
			}
			text := resultText(res)
			if res.IsError != tt.isError || !strings.Contains(text, tt.textHas) {
				t.Fatalf("isError %v: %s", res.IsError, text)
			}
			if got := asked.Load() > 0; got != tt.asked {
				t.Errorf("asked = %v, want %v", got, tt.asked)
			}
			deleted := false
			for _, c := range *calls {
				deleted = deleted || strings.HasPrefix(c, "DELETE ")
			}
			if deleted != tt.deleted {
				t.Errorf("deleted = %v, want %v (Arcane saw %v)", deleted, tt.deleted, *calls)
			}
		})
	}
}
