// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/internal/config"
	"github.com/jmrplens/arcane-mcp/v3/internal/wiring"
)

// rawPost writes a POST to addr announcing contentLength bytes of body but
// sending only sent, and returns the status line that comes back and how
// long it took.
func rawPost(t *testing.T, addr, path, host string, contentLength int, sent, extra string) (line string, took time.Duration) {
	t.Helper()
	conn, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	start := time.Now()
	_, _ = fmt.Fprintf(conn, "POST %s HTTP/1.1\r\nHost: %s\r\nContent-Type: application/json\r\nAccept: application/json, text/event-stream\r\n%sContent-Length: %d\r\n\r\n%s", path, host, extra, contentLength, sent)
	line, err = bufio.NewReader(conn).ReadString('\n')
	if err != nil {
		t.Fatalf("no answer: %v", err)
	}
	return strings.TrimSpace(line), time.Since(start)
}

// TestHTTPHandler_UnauthenticatedBody_RefusedAtOnce sends bodies that a
// client stalls or makes huge: the refusals made before authentication (the
// token, a foreign origin, a foreign host) answer at once without reading
// them.
func TestHTTPHandler_UnauthenticatedBody_RefusedAtOnce(t *testing.T) {
	cfg := &config.Config{ArcaneURL: "http://arcane", APIKey: "k", HTTPToken: "secret", HTTPAllowedHosts: []string{"127.0.0.1"}}
	srv := httpServer(t, cfg, wiring.Options{})
	addr := strings.TrimPrefix(srv.URL, "http://")
	tests := []struct {
		name, host, extra, want string
		length                  int
	}{
		{"no token, stalled small body", addr, "", "401", 1000},
		{"no token, a gigabyte announced", addr, "", "401", 1 << 30},
		{"foreign origin, stalled body", addr, "Origin: https://evil.example\r\nSec-Fetch-Site: cross-site\r\n", "403", 1000},
		{"foreign host, stalled body", "evil.example", "", "403", 1000},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			line, took := rawPost(t, addr, "/mcp", tt.host, tt.length, `{"jsonrpc":`, tt.extra)
			if !strings.Contains(line, " "+tt.want+" ") || took > time.Second {
				t.Fatalf("%q after %s", line, took)
			}
		})
	}
}

// TestServeHTTP_ReadTimeoutSparesLongAnswers pins what the server's
// ReadTimeout does: it cuts a client that stalls its body, and spares a
// call answered after it and an event stream that outlives it.
func TestServeHTTP_ReadTimeoutSparesLongAnswers(t *testing.T) {
	prev := httpReadTimeout
	httpReadTimeout = 300 * time.Millisecond
	t.Cleanup(func() { httpReadTimeout = prev })
	srv := newHTTPServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := io.ReadAll(r.Body); err != nil {
			w.WriteHeader(http.StatusRequestTimeout)
			return
		}
		for range 4 {
			select {
			case <-r.Context().Done():
				return
			case <-time.After(250 * time.Millisecond):
			}
			_, _ = io.WriteString(w, "tick\n")
			_ = http.NewResponseController(w).Flush()
		}
	}))
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	url := "http://" + ln.Addr().String()
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		req, _ := http.NewRequestWithContext(t.Context(), method, url, strings.NewReader("{}"))
		resp, doErr := http.DefaultClient.Do(req)
		if doErr != nil {
			t.Fatal(doErr)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if strings.Count(string(body), "tick") != 4 {
			t.Errorf("%s answered for 1s with a 300ms read timeout: %q", method, body)
		}
	}
	line, took := rawPost(t, ln.Addr().String(), "/", "x", 100, "{", "")
	if !strings.Contains(line, " 408 ") || took > 2*time.Second {
		t.Errorf("a stalled body: %q after %s", line, took)
	}
}

func TestWarnExposure(t *testing.T) {
	loopback := &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 8080}
	all := &net.TCPAddr{IP: net.IPv6unspecified, Port: 8080}
	tests := []struct {
		name               string
		cfg                *config.Config
		addr               net.Addr
		trusted, rebinding bool
	}{
		{"with a token", &config.Config{HTTPToken: "t"}, all, false, false},
		{"loopback without a token", &config.Config{}, loopback, true, false},
		{"every address without a token", &config.Config{}, all, true, true},
		{"every address with allowed hosts", &config.Config{HTTPAllowedHosts: []string{"mcp"}}, all, true, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var logs bytes.Buffer
			setLogger(t, &logs)
			warnExposure(tt.cfg, tt.addr)
			if got := strings.Contains(logs.String(), "trusted network"); got != tt.trusted {
				t.Errorf("trusted-network warning %v:\n%s", got, logs.String())
			}
			if got := strings.Contains(logs.String(), "DNS rebinding"); got != tt.rebinding {
				t.Errorf("rebinding warning %v:\n%s", got, logs.String())
			}
		})
	}
}

func TestHTTPHandler_AllowedHosts_GuardOnlyMCP(t *testing.T) {
	srv := httpServer(t, &config.Config{ArcaneURL: "http://arcane", APIKey: "k", HTTPAllowedHosts: []string{"mcp.example.com"}}, wiring.Options{})
	addr := strings.TrimPrefix(srv.URL, "http://")
	body := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`
	if line, _ := rawPost(t, addr, "/mcp", "mcp.example.com:8080", len(body), body, ""); !strings.Contains(line, " 200 ") {
		t.Errorf("an allowed host: %q", line)
	}
	if line, _ := rawPost(t, addr, "/mcp", addr, len(body), body, ""); !strings.Contains(line, " 403 ") {
		t.Errorf("a host not listed: %q", line)
	}
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, srv.URL+"/healthz", http.NoBody)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("/healthz by IP: %d", resp.StatusCode)
	}
}
