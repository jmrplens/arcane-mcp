// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build httpe2e

package httpe2e

import (
	"context"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/surfacecall"
	"github.com/jmrplens/arcane-mcp/v3/test/e2e/harness"
)

// TestLauncher_ConnectWithElicitation drives the binary over Streamable
// HTTP through harness.Launcher.ConnectWith, as the live suite's
// elicitation scenario does with E2E_TRANSPORT=http (one pooled process per
// configuration, a session per ConnectWith): a client with an elicitation
// handler, asking for each protocol version, on each surface, declines and
// then accepts a destructive call without confirm. Decline sends nothing to
// Arcane, accept sends the DELETE, and the audit log on the process's
// stderr says which.
func TestLauncher_ConnectWithElicitation(t *testing.T) {
	t.Setenv(harness.ServerBinaryEnv, binary)
	l, err := harness.NewLauncher(context.Background(), harness.TransportHTTP)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := l.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	for _, protocol := range []string{harness.ProtocolInputRequired, harness.ProtocolServerRequest} {
		for _, surface := range surfacecall.Surfaces {
			t.Run(protocol+"/"+surface, func(t *testing.T) { connectWithElicitation(t, l, protocol, surface) })
		}
	}
}

// connectWithElicitation is one protocol and surface of
// TestLauncher_ConnectWithElicitation.
func connectWithElicitation(t *testing.T, l *harness.Launcher, protocol, surface string) {
	t.Helper()
	f := fake(t)
	cfg := config(f)
	cfg.Surface = surface
	answer := "decline"
	var asked atomic.Int32
	opts := &mcp.ClientOptions{ElicitationHandler: func(_ context.Context, req *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
		asked.Add(1)
		if !strings.Contains(req.Params.Message, "container.delete") {
			t.Errorf("question = %q", req.Params.Message)
		}
		return &mcp.ElicitResult{Action: answer}, nil
	}}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	s, err := l.ConnectWith(ctx, cfg, opts, &mcp.ClientSessionOptions{ProtocolVersion: protocol})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := s.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	// A stateful endpoint serves 2026-07-28 only when stateless
	// (SEP-2567), so the session falls back to 2025-11-25, where
	// the server asks while the call waits.
	if got := s.Caller.Session.InitializeResult().ProtocolVersion; got != harness.ProtocolServerRequest {
		t.Fatalf("negotiated %s, want %s", got, harness.ProtocolServerRequest)
	}
	audit := s.Audit()
	for i, tt := range []struct{ answer, text, outcome, reason string }{
		{"decline", "The user declined to run container.delete", "declined", "decline"},
		{"accept", "c9", "ok", ""},
	} {
		answer = tt.answer
		mark := audit.Mark()
		res, callErr := s.Caller.Call(ctx, "container.delete", map[string]any{"containerId": "c9"}, false)
		if callErr != nil || res.IsError || !strings.Contains(res.Text, tt.text) {
			t.Fatalf("%s: %v %+v", tt.answer, callErr, res)
		}
		if asked.Load() != int32(i+1) || fakeDeletes(f) != i {
			t.Fatalf("%s: asked %d times, %d DELETE(s)", tt.answer, asked.Load(), fakeDeletes(f))
		}
		rec, ok := audit.AwaitSettled(ctx, mark, surface, harness.ToolName(surface, "container.delete"), "container.delete", 5*time.Second)
		if !ok || rec.Outcome != tt.outcome || rec.Reason != tt.reason {
			t.Fatalf("%s: audit record %+v (found %v)", tt.answer, rec, ok)
		}
	}
}

// fakeDeletes counts the DELETE requests f received.
func fakeDeletes(f *harness.FakeArcane) int {
	n := 0
	for _, r := range f.Requests() {
		if r.Method == http.MethodDelete {
			n++
		}
	}
	return n
}
