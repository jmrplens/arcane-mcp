// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package harness

import (
	"context"
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// TestSelfSigned: the certificate SelfSigned writes serves TLS for
// 127.0.0.1, and TLSClient trusts it while a default client does not.
func TestSelfSigned(t *testing.T) {
	certFile, keyFile, pool, err := SelfSigned(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cert, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) }))
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}
	srv.StartTLS()
	defer srv.Close()
	resp, err := TLSClient(pool).Get(srv.URL) //nolint:noctx // a test server
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusTeapot {
		t.Errorf("status %d", resp.StatusCode)
	}
	if resp, err = http.Get(srv.URL); err == nil { //nolint:noctx // a test server
		_ = resp.Body.Close()
		t.Error("a client that does not trust the certificate connected")
	}
	if _, _, _, err = SelfSigned(t.TempDir() + "/missing"); err == nil {
		t.Error("SelfSigned wrote into a missing directory")
	}
}

// TestStartHTTPS_Failures: a binary that exits without serving fails the
// start with its stderr, and so does one still starting when ctx ends; a
// session on an endpoint that answers nothing fails; Binary and Workdir
// name the launcher's.
func TestStartHTTPS_Failures(t *testing.T) {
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
	if l.Binary() != exe || l.Workdir() == "" {
		t.Fatalf("binary %q, workdir %q", l.Binary(), l.Workdir())
	}
	certFile, keyFile, pool, err := SelfSigned(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	// The helper serves MCP on stdin, which is empty: it exits at once.
	cfg := ServerConfig{Extra: map[string]string{mcpHelperEnv: "1"}}
	if _, err = StartHTTPS(ctx, l.Binary(), l.Workdir(), cfg, certFile, keyFile, TLSClient(pool)); err == nil || !strings.Contains(err.Error(), "exited before serving") {
		t.Errorf("a binary that exits: %v", err)
	}
	done, cancelDone := context.WithCancel(ctx)
	cancelDone()
	if _, err = StartHTTPS(done, l.Binary(), l.Workdir(), cfg, certFile, keyFile, TLSClient(pool)); err == nil {
		t.Error("a start with an ended context succeeded")
	}
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	p := &Process{URL: srv.URL + "/mcp", stderr: &SyncBuffer{}}
	if _, err = ConnectHTTPSession(ctx, p, "dynamic", HTTPSession{MaxRetries: -1}); err == nil || !strings.Contains(err.Error(), "connect over HTTP") {
		t.Errorf("a session on an endpoint that is no MCP server: %v", err)
	}
}

// TestAwaitHealthy waits through an unhealthy answer for a healthy one.
func TestAwaitHealthy(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/healthz" || calls.Add(1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	p := &Process{Base: srv.URL, stderr: &SyncBuffer{}, done: make(chan struct{})}
	if err := awaitHealthy(ctx, p, srv.Client()); err != nil || calls.Load() != 2 {
		t.Fatalf("awaitHealthy = %v after %d calls", err, calls.Load())
	}
}

// TestConnectHTTPSession sends the session's headers over its base
// transport to an MCP server and closes the session.
func TestConnectHTTPSession(t *testing.T) {
	var sawHeader atomic.Bool
	server := mcp.NewServer(&mcp.Implementation{Name: "harness-modes", Version: "0"}, nil)
	handler := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		if r.Header.Get("X-Arcane-URL") == "a" {
			sawHeader.Store(true)
		}
		return server
	}, nil)
	srv := httptest.NewServer(handler)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	p := &Process{URL: srv.URL, stderr: &SyncBuffer{}}
	rc, err := ConnectHTTPSession(ctx, p, "meta", HTTPSession{Header: http.Header{"X-Arcane-URL": {"a"}}, Base: srv.Client().Transport})
	if err != nil {
		t.Fatal(err)
	}
	if rc.Surface != "meta" || !sawHeader.Load() {
		t.Errorf("surface %q, header seen %v", rc.Surface, sawHeader.Load())
	}
	if err = rc.Close(); err != nil {
		t.Errorf("close: %v", err)
	}
}
