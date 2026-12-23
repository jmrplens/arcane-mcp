// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package harness

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// TestLauncher_ConnectWith_Stdio: over stdio, ConnectWith starts the binary
// (here the test binary as an MCP server, see TestMain) with the client the
// test configured: the session negotiates the protocol version asked for,
// the caller is on cfg's surface (dynamic when unset), and Close ends the
// process. The live behavior (an elicitation answered) is tested against
// the real binary in test/e2e/stdio and test/e2e/http.
func TestLauncher_ConnectWith_Stdio(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(ServerBinaryEnv, exe)
	l, err := NewLauncher(context.Background(), TransportStdio)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for _, tc := range []struct{ surface, want, protocol string }{
		{"", "dynamic", ProtocolServerRequest},
		{"individual", "individual", ProtocolInputRequired},
	} {
		s, connErr := l.ConnectWith(ctx, ServerConfig{Surface: tc.surface, Extra: map[string]string{mcpHelperEnv: "1"}},
			&mcp.ClientOptions{}, &mcp.ClientSessionOptions{ProtocolVersion: tc.protocol})
		if connErr != nil {
			t.Fatal(connErr)
		}
		if s.Caller.Surface != tc.want {
			t.Errorf("surface = %q, want %q", s.Caller.Surface, tc.want)
		}
		if got := s.Caller.Session.InitializeResult().ProtocolVersion; got != tc.protocol {
			t.Errorf("protocol = %q, want %q", got, tc.protocol)
		}
		if _, listErr := s.Caller.Session.ListTools(ctx, nil); listErr != nil {
			t.Errorf("list tools: %v", listErr)
		}
		if s.Stderr() != "" {
			t.Errorf("stderr = %q", s.Stderr())
		}
		if closeErr := s.Close(); closeErr != nil {
			t.Errorf("close: %v", closeErr)
		}
	}
}

// TestLauncher_ConnectWith_Failures: over HTTP, a process that never
// serves fails the connection; and the pool exists only over HTTP.
func TestLauncher_ConnectWith_Failures(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(ServerBinaryEnv, exe)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	stdio, err := NewLauncher(ctx, TransportStdio)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = stdio.Close() })
	if _, _, procErr := stdio.process(ctx, ServerConfig{}); procErr == nil || !strings.Contains(procErr.Error(), "only over http") {
		t.Errorf("process over stdio: %v", procErr)
	}

	httpL, err := NewLauncher(ctx, TransportHTTP)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = httpL.Close() })
	short, cancelShort := context.WithTimeout(ctx, 3*time.Second)
	defer cancelShort()
	if _, connErr := httpL.ConnectWith(short, ServerConfig{Extra: map[string]string{mcpHelperEnv: "1"}}, nil, nil); connErr == nil {
		t.Error("ConnectWith over HTTP to a process that serves no HTTP succeeded")
	}
}
