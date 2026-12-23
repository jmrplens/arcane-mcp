// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build httpe2e

package httpe2e

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/test/e2e/harness"
)

// TestHarness_StartHTTPSAndSessions drives the binary through the helpers
// the live HTTP mode scenarios use, against the fake Arcane: StartHTTPS
// serves HTTPS with a certificate SelfSigned writes, a session over
// TLSClient's transport calls through it, plain HTTP gets no MCP answer;
// and ConnectHTTPSession with MaxRetries -1 calls through a stateless
// server.
func TestHarness_StartHTTPSAndSessions(t *testing.T) {
	f := fake(t)
	certFile, keyFile, pool, err := harness.SelfSigned(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	client := harness.TLSClient(pool)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	p, err := harness.StartHTTPS(ctx, binary, t.TempDir(), config(f), certFile, keyFile, client)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if stopErr := p.Stop(15 * time.Second); stopErr != nil {
			t.Errorf("stop: %v", stopErr)
		}
	})
	if !strings.HasPrefix(p.URL, "https://127.0.0.1:") {
		t.Fatalf("URL = %s", p.URL)
	}
	sessionList(t, p, harness.HTTPSession{Base: client.Transport})
	plain, err := http.Post("http"+strings.TrimPrefix(p.URL, "https"), "application/json", strings.NewReader(initBody())) //nolint:noctx // a one-off probe
	if err == nil {
		_ = plain.Body.Close()
		if plain.StatusCode == http.StatusOK {
			t.Error("plain HTTP answered on the TLS listener")
		}
	}

	stateless := start(t, harness.ServerConfig{ArcaneURL: f.URL, APIKey: testKey, Extra: map[string]string{"ARCANE_MCP_HTTP_STATELESS": "true"}})
	sessionList(t, stateless, harness.HTTPSession{MaxRetries: -1})
	if _, err = harness.StartHTTPS(ctx, binary, t.TempDir(), harness.ServerConfig{ArcaneURL: f.URL, APIKey: testKey, Extra: map[string]string{"ARCANE_MCP_HTTP_STATELESS": "maybe"}}, certFile, keyFile, client); err == nil || !strings.Contains(err.Error(), "exited before serving") {
		t.Errorf("a configuration the binary refuses: %v", err)
	}
}

// sessionList opens a session on p with s and lists containers through it.
func sessionList(t *testing.T, p *harness.Process, s harness.HTTPSession) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	rc, err := harness.ConnectHTTPSession(ctx, p, "dynamic", s)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := rc.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	res, err := rc.Call(ctx, "container.list", nil, false)
	if err != nil || res.IsError {
		t.Fatalf("container.list: %v %+v", err, res)
	}
}
