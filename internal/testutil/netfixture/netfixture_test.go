// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package netfixture_test

import (
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/coder/websocket"

	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/netfixture"
)

// get sends a GET to u with a fresh client, so no connection is reused
// across calls.
func get(t *testing.T, u string) (string, error) {
	t.Helper()
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, u, http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	return string(body), err
}

// assertBound fails when the port of base can be bound again.
func assertBound(t *testing.T, base string) {
	t.Helper()
	u, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	if l, listenErr := (&net.ListenConfig{}).Listen(t.Context(), "tcp", u.Host); listenErr == nil {
		_ = l.Close()
		t.Fatalf("port of %s is free again", base)
	}
}

func TestDeadEndpoint_EveryRequestFails_PortHeld(t *testing.T) {
	base := netfixture.DeadEndpoint(t)
	for range 3 {
		if body, err := get(t, base+"/x"); err == nil {
			t.Fatalf("GET answered %q", body)
		}
	}
	assertBound(t, base)
}

func TestServer_Stop_FailsRequests_KeepsPortAndURL(t *testing.T) {
	srv := netfixture.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "ok")
	}))
	if body, err := get(t, srv.URL); err != nil || body != "ok" {
		t.Fatalf("before Stop: %q, %v", body, err)
	}
	// A kept-alive connection opened before Stop is closed by it too.
	keep := srv.Client()
	resp, err := keep.Get(srv.URL) //nolint:noctx // test against a local httptest server
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	srv.Stop()
	if body, getErr := get(t, srv.URL); getErr == nil {
		t.Fatalf("after Stop: answered %q", body)
	}
	if again, againErr := keep.Get(srv.URL); againErr == nil { //nolint:noctx // test against a local httptest server
		_ = again.Body.Close()
		t.Fatal("after Stop: a kept-alive connection still answered")
	}
	assertBound(t, srv.URL)
}

func TestFailingWebSocket_DialSucceedsWritesFailReadsEnd(t *testing.T) {
	requests := make(chan *http.Request, 1)
	client := &http.Client{Transport: netfixture.FailingWebSocket{Requests: requests}}
	conn, _, err := websocket.Dial(t.Context(), "ws://arcane.invalid/api/x", &websocket.DialOptions{HTTPClient: client}) //nolint:bodyclose // coder/websocket closes the handshake response body itself
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer func() { _ = conn.CloseNow() }()
	if r := <-requests; r.URL.Path != "/api/x" || r.Header.Get("Sec-WebSocket-Key") == "" {
		t.Errorf("handshake %s %v", r.URL.Path, r.Header)
	}
	if err = conn.Write(t.Context(), websocket.MessageText, []byte("hi")); err == nil || !strings.Contains(err.Error(), netfixture.ErrPlantedWrite.Error()) {
		t.Errorf("Write = %v", err)
	}
	if _, _, err = conn.Read(t.Context()); err == nil {
		t.Error("Read succeeded")
	}
	// Without a channel the requests are not reported.
	other, _, err := websocket.Dial(t.Context(), "ws://arcane.invalid/", &websocket.DialOptions{HTTPClient: &http.Client{Transport: netfixture.FailingWebSocket{}}}) //nolint:bodyclose // coder/websocket closes the handshake response body itself
	if err != nil {
		t.Fatalf("Dial without a channel: %v", err)
	}
	_ = other.CloseNow()
}
