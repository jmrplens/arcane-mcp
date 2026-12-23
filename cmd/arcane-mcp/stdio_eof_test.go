// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/config"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
	"github.com/jmrplens/arcane-mcp/v3/internal/wiring"
)

const (
	eofInit     = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`
	eofNotified = `{"jsonrpc":"2.0","method":"notifications/initialized"}`
	eofList     = `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"arcane_execute_action","arguments":{"action":"container.list"}}}`
)

// slowArcane answers the container list once release is closed, and reports
// each request on entered.
func slowArcane(t *testing.T) (url string, entered <-chan struct{}, release func()) {
	t.Helper()
	in, gate := make(chan struct{}, 4), make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		in <- struct{}{}
		select {
		case <-gate:
		case <-r.Context().Done():
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"success":true,"data":[{"id":"c1","names":["/answered-after-eof"]}]}`)
	}))
	open := sync.OnceFunc(func() { close(gate) })
	t.Cleanup(func() {
		open()
		srv.Close()
	})
	return srv.URL, in, open
}

// stdioServe runs the stdio server of cfg over a pipe, as run does, and
// returns stdin's writer, stdout and the end of serveStdio.
func stdioServe(ctx context.Context, t *testing.T, cfg *config.Config, drain, grace time.Duration) (stdin io.WriteCloser, stdout *syncBuffer, done <-chan error) {
	t.Helper()
	cat, err := wiring.BuildCatalog(wiring.Options{})
	if err != nil {
		t.Fatal(err)
	}
	deps, err := newDeps(cfg, stdioInstance(cfg), cfg.APIKey, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	// No audit records: a call a signal left behind ends after the test,
	// and would write into a later test's logger.
	server, err := wiring.NewServer(cat, deps, wiring.Options{Policy: toolutil.Policy{Audit: toolutil.AuditOptions{Disabled: true}}})
	if err != nil {
		t.Fatal(err)
	}
	inR, inW := io.Pipe()
	out := &syncBuffer{}
	errc := make(chan error, 1)
	go func() { errc <- serveStdio(ctx, server, wiring.NewStdioTransport(inR, out, drain), grace) }()
	t.Cleanup(func() { _ = inW.Close() })
	return inW, out, errc
}

func stdioConfig(url string) *config.Config {
	return &config.Config{ArcaneURL: url, APIKey: "k", EnvironmentID: "0", Timeout: time.Minute, MaxDownloadBytes: 1 << 20}
}

func writeLines(t *testing.T, w io.Writer, lines ...string) {
	t.Helper()
	for _, l := range lines {
		if _, err := io.WriteString(w, l+"\n"); err != nil {
			t.Fatal(err)
		}
	}
}

// TestServeStdio_EOFWithACallInFlight_AnswersBeforeLeaving: a client that
// writes its requests and closes stdin (echo '...' | arcane-mcp) gets the
// answer of a call still running on Arcane when the EOF arrives, written
// before serveStdio returns.
func TestServeStdio_EOFWithACallInFlight_AnswersBeforeLeaving(t *testing.T) {
	url, entered, release := slowArcane(t)
	stdin, stdout, done := stdioServe(context.Background(), t, stdioConfig(url), time.Minute, stdioStopGrace)
	writeLines(t, stdin, eofInit, eofNotified, eofList)
	<-entered
	if err := stdin.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		t.Fatalf("serveStdio returned (%v) with the call in flight; stdout:\n%s", err, stdout)
	case <-time.After(100 * time.Millisecond):
	}
	release()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("serveStdio = %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("serveStdio did not return once the call was answered")
	}
	if out := stdout.String(); !strings.Contains(out, `"id":2,"result"`) || !strings.Contains(out, "answered-after-eof") {
		t.Fatalf("the call's answer is missing from stdout:\n%s", out)
	}
}

// TestServeStdio_SignalWhileWaitingAtEOF: a signal during the wait for
// answers at stdin's end still leaves after the stop grace, as without it.
func TestServeStdio_SignalWhileWaitingAtEOF(t *testing.T) {
	url, entered, _ := slowArcane(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stdin, _, done := stdioServe(ctx, t, stdioConfig(url), time.Hour, 50*time.Millisecond)
	writeLines(t, stdin, eofInit, eofNotified, eofList)
	<-entered
	if err := stdin.Close(); err != nil {
		t.Fatal(err)
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("serveStdio = %v, want the cancellation", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("a signal did not end the wait for answers")
	}
}

// TestStdioTransport_OverTheProcessStdio: realMain without a transport
// serves the process's stdin and stdout.
func TestStdioTransport_OverTheProcessStdio(t *testing.T) {
	tr, ok := stdioTransport(&config.Config{ActionTimeout: time.Minute}).(*mcp.IOTransport)
	if !ok || tr.Reader == nil || tr.Writer == nil {
		t.Fatalf("stdioTransport = %#v", tr)
	}
}
