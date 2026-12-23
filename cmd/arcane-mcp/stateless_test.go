// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/internal/config"
	"github.com/jmrplens/arcane-mcp/v3/internal/wiring"
)

// TestHTTPHandler_Stateless_PerRequestKeysBehindTheToken serves the
// stateless transport behind the token: the token is still asked for first
// (a GET without it is a 401, not a 405), GET and DELETE with it are 405
// JSON-RPC errors, and each SDK client runs as the key it sends, with no
// session.
func TestHTTPHandler_Stateless_PerRequestKeysBehindTheToken(t *testing.T) {
	arcane := newFakeArcane(t)
	cfg := &config.Config{ArcaneURL: arcane.srv.URL, APIKey: "operator", EnvironmentID: "0", HTTPToken: "secret", HTTPStateless: true}
	srv := httpServer(t, cfg, wiring.Options{})
	tests := []struct {
		name   string
		method string
		token  string
		status int
		code   string
	}{
		{"GET without the token", http.MethodGet, "", http.StatusUnauthorized, `"code":-40100`},
		{"GET with the token", http.MethodGet, "secret", http.StatusMethodNotAllowed, `"code":-40500`},
		{"DELETE with the token", http.MethodDelete, "secret", http.StatusMethodNotAllowed, `"code":-40500`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req, _ := http.NewRequestWithContext(t.Context(), tt.method, srv.URL+"/mcp", http.NoBody)
			req.Header.Set("Accept", "text/event-stream")
			req.Header.Set("Mcp-Session-Id", "any")
			if tt.token != "" {
				req.Header.Set("Authorization", "Bearer "+tt.token)
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = resp.Body.Close() }()
			body, _ := io.ReadAll(resp.Body)
			if resp.StatusCode != tt.status || !strings.Contains(string(body), tt.code) {
				t.Fatalf("%d %s", resp.StatusCode, body)
			}
		})
	}
	for _, key := range []string{"client-a", "", "client-b"} {
		h := http.Header{"Authorization": {"Bearer secret"}}
		if key != "" {
			h.Set(wiring.APIKeyHeader, key)
		}
		cs, err := connectHTTP(t, srv.URL, h)
		if err != nil {
			t.Fatalf("connect: %v", err)
		}
		if cs.ID() != "" {
			t.Errorf("a stateless client got session %q", cs.ID())
		}
		if res := callList(t, cs); res.IsError {
			t.Fatalf("call failed: %+v", res.Content)
		}
	}
	if got := strings.Join(arcane.seen(), ","); got != "client-a,operator,client-b" {
		t.Fatalf("Arcane saw keys %s", got)
	}
}

// TestRealMain_LogsConfigWarningsAndStatelessMode starts the HTTP server
// with the deprecated LOG_LEVEL and the stateless transport: the
// deprecation warning reaches the log, and the start-up line says the
// transport is stateless.
func TestRealMain_LogsConfigWarningsAndStatelessMode(t *testing.T) {
	isolate(t, map[string]string{"ARCANE_URL": "http://arcane", "ARCANE_MCP_HTTP_TOKEN": "secret", "LOG_LEVEL": "debug"})
	var errb syncBuffer
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan int, 1)
	go func() {
		done <- realMain(ctx, []string{"--http", "127.0.0.1:0", "--http-stateless"}, io.Discard, &errb, nil)
	}()
	deadline := time.Now().Add(startupWait)
	for !strings.Contains(errb.String(), "serving Streamable HTTP") && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	if code := <-done; code != 0 {
		t.Fatalf("code = %d", code)
	}
	log := errb.String()
	for _, want := range []string{"LOG_LEVEL is deprecated: rename it to ARCANE_MCP_LOG_LEVEL", "stateless=true"} {
		if !strings.Contains(log, want) {
			t.Errorf("the log lacks %q:\n%s", want, log)
		}
	}
}

// TestNewLogger_Levels checks the level the logger is built at; a level the
// configuration did not validate (a Config built in code) is info.
func TestNewLogger_Levels(t *testing.T) {
	tests := []struct {
		level       string
		debug, info bool
	}{
		{"debug", true, true},
		{"WARN", false, false},
		{"", false, true},
		{"nonsense", false, true},
	}
	for _, tt := range tests {
		t.Run(tt.level, func(t *testing.T) {
			l := newLogger(io.Discard, tt.level)
			if got := l.Enabled(context.Background(), slog.LevelDebug); got != tt.debug {
				t.Errorf("debug enabled = %v", got)
			}
			if got := l.Enabled(context.Background(), slog.LevelInfo); got != tt.info {
				t.Errorf("info enabled = %v", got)
			}
		})
	}
}

// TestNewLogger_TextRecords pins the format of the binary's log, which the
// live e2e suite reads its audit records from (test/e2e/harness/audit.go):
// slog's text format, time first, then level and message. A JSON
// handler here would leave every call of the suite unconfirmed.
func TestNewLogger_TextRecords(t *testing.T) {
	var buf strings.Builder
	newLogger(&buf, "info").Info("tool call", "surface", "meta", "outcome", "ok")
	line := buf.String()
	if !strings.HasPrefix(line, "time=") || !strings.HasSuffix(line, ` level=INFO msg="tool call" surface=meta outcome=ok`+"\n") {
		t.Fatalf("log line = %q", line)
	}
}
