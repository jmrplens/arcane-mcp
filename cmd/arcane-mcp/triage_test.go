// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"io"
	"net"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/internal/config"
	"github.com/jmrplens/arcane-mcp/v3/internal/wiring"
)

// The server's own timeouts and the stdio stop grace, held to what their
// comments state (D48: gremlins turns each product into a
// quotient, near zero, which no behavioral test waits long enough to see).
func TestHTTPServer_Timeouts(t *testing.T) {
	srv := newHTTPServer(nil)
	if srv.ReadHeaderTimeout != 10*time.Second || srv.IdleTimeout != 2*time.Minute || srv.ReadTimeout != httpReadTimeout {
		t.Fatalf("timeouts: header %s, idle %s, read %s", srv.ReadHeaderTimeout, srv.IdleTimeout, srv.ReadTimeout)
	}
	if httpReadTimeout != 2*time.Minute {
		t.Fatalf("httpReadTimeout = %s", httpReadTimeout)
	}
	if stdioStopGrace <= 0 || stdioStopGrace > 10*time.Second {
		t.Fatalf("stdioStopGrace = %s", stdioStopGrace)
	}
}

const initializeBody = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`

// A login serves a client that sends no key; half a login does not.
func TestHTTPHandler_LoginServesClientsWithoutAKey(t *testing.T) {
	for _, tc := range []struct {
		user, pass string
		want       string
	}{
		{"u", "p", " 200 "},
		{"u", "", " 400 "},
		{"", "p", " 400 "},
	} {
		srv := httpServer(t, &config.Config{ArcaneURL: "http://arcane", Username: tc.user, Password: tc.pass}, wiring.Options{})
		addr := strings.TrimPrefix(srv.URL, "http://")
		if line, _ := rawPost(t, addr, "/mcp", addr, len(initializeBody), initializeBody, ""); !strings.Contains(line, tc.want) {
			t.Errorf("login %q/%q: %q, want %q", tc.user, tc.pass, line, tc.want)
		}
	}
}

// Without ARCANE_MCP_HTTP_ALLOWED_HOSTS the SDK's own check stays on: a
// loopback listener answers only a loopback Host.
func TestHTTPHandler_NoHostList_KeepsTheLoopbackHostCheck(t *testing.T) {
	srv := httpServer(t, &config.Config{ArcaneURL: "http://arcane", APIKey: "k"}, wiring.Options{})
	addr := strings.TrimPrefix(srv.URL, "http://")
	if line, _ := rawPost(t, addr, "/mcp", "evil.example", len(initializeBody), initializeBody, ""); !strings.Contains(line, " 403 ") {
		t.Errorf("a foreign Host on loopback: %q", line)
	}
	if line, _ := rawPost(t, addr, "/mcp", addr, len(initializeBody), initializeBody, ""); !strings.Contains(line, " 200 ") {
		t.Errorf("a loopback Host: %q", line)
	}
}

// Shutdown waits for a request still arriving, then stops listening: the
// port refuses connections once realMain has returned (D48).
func TestRealMain_Shutdown_WaitsForARequestThenStopsListening(t *testing.T) {
	isolate(t, map[string]string{"ARCANE_URL": "http://arcane", "ARCANE_MCP_HTTP_TOKEN": "t"})
	var errb syncBuffer
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan int, 1)
	go func() { done <- realMain(ctx, []string{"--http", "127.0.0.1:0"}, io.Discard, &errb, nil) }()
	addrRe := regexp.MustCompile(`serving Streamable HTTP" addr=(127\.0\.0\.1:\d+)`)
	var addr string
	for deadline := time.Now().Add(startupWait); addr == "" && time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if m := addrRe.FindStringSubmatch(errb.String()); m != nil {
			addr = m[1]
		}
	}
	if addr == "" {
		t.Fatalf("never served:\n%s", errb.String())
	}
	conn, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	body := `{"jsonrpc":"2.0","id":1,"method":"ping"}`
	head := "POST /mcp HTTP/1.1\r\nHost: " + addr + "\r\nAuthorization: Bearer t\r\nContent-Type: application/json\r\nAccept: application/json, text/event-stream\r\nContent-Length: " + strconv.Itoa(len(body)) + "\r\n\r\n"
	if _, err = io.WriteString(conn, head+body[:5]); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	cancel()
	time.Sleep(300 * time.Millisecond)
	if _, err = io.WriteString(conn, body[5:]); err != nil {
		t.Fatal(err)
	}
	if code := <-done; code != 0 {
		t.Fatalf("exit %d:\n%s", code, errb.String())
	}
	if c, dialErr := (&net.Dialer{Timeout: time.Second}).DialContext(t.Context(), "tcp", addr); dialErr == nil {
		_ = c.Close()
		t.Fatal("the port still accepts connections after the server stopped")
	}
}
