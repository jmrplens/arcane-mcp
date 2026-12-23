// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build httpe2e

package httpe2e

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/test/e2e/harness"
)

// TestProtocol_MalformedAndWrongRequests checks how the endpoint answers
// what is not a valid Streamable HTTP request: the HTTP status the SDK
// chose, with a JSON-RPC error body (the standard -32700, -32600 and -32601
// when the message itself is at fault, the status times -100 otherwise),
// and no session created for any of them. An unknown session keeps the
// SDK's plain 404, which is how a client learns to initialize again.
func TestProtocol_MalformedAndWrongRequests(t *testing.T) {
	f := fake(t)
	p := start(t, config(f))
	id := session(t, p, nil)
	h := withSession(nil, id)

	for _, tc := range []protocolCase{
		{name: "PUT", method: http.MethodPut, url: p.URL, body: initBody(), status: http.StatusMethodNotAllowed, rpcCode: -40500},
		{name: "PATCH", method: http.MethodPatch, url: p.URL, body: initBody(), status: http.StatusMethodNotAllowed, rpcCode: -40500},
		{name: "GET without session", method: http.MethodGet, url: p.URL, header: map[string]string{"Accept": "text/event-stream"}, status: http.StatusBadRequest, bodyHas: "Mcp-Session-Id"},
		{name: "GET without event-stream", method: http.MethodGet, url: p.URL, header: withSession(map[string]string{"Accept": "application/json"}, id), status: http.StatusBadRequest, bodyHas: "text/event-stream"},
		{name: "DELETE without session", method: http.MethodDelete, url: p.URL, status: http.StatusBadRequest, bodyHas: "Mcp-Session-Id"},
		{name: "unknown session", method: http.MethodPost, url: p.URL, body: listCall(2, ""), header: withSession(nil, "no-such-session"), status: http.StatusNotFound},
		{name: "text/plain body", method: http.MethodPost, url: p.URL, body: initBody(), header: map[string]string{"Content-Type": "text/plain"}, status: http.StatusUnsupportedMediaType, rpcCode: -41500, id: 1},
		{name: "Accept without event-stream", method: http.MethodPost, url: p.URL, body: initBody(), header: map[string]string{"Accept": "application/json"}, status: http.StatusBadRequest, bodyHas: "Accept"},
		{name: "unsupported protocol version", method: http.MethodPost, url: p.URL, body: listCall(2, ""), header: map[string]string{"Mcp-Session-Id": id, "MCP-Protocol-Version": "1999-01-01"}, status: http.StatusBadRequest, bodyHas: "protocol version"},
		{name: "not JSON on the session", method: http.MethodPost, url: p.URL, body: `{not json`, header: h, status: http.StatusBadRequest, rpcCode: -32700},
		{name: "not JSON without session", method: http.MethodPost, url: p.URL, body: `{not json`, status: http.StatusBadRequest, rpcCode: -32700},
		{name: "JSON that is not JSON-RPC", method: http.MethodPost, url: p.URL, body: `{"hello":1}`, header: h, status: http.StatusBadRequest, rpcCode: -32600},
		{name: "a batch on 2025-11-25", method: http.MethodPost, url: p.URL, body: "[" + listCall(4, "") + "]", header: h, status: http.StatusBadRequest, rpcCode: -32600},
		{name: "unknown method", method: http.MethodPost, url: p.URL, body: request(5, "no/such/method", ""), header: h, status: http.StatusBadRequest, rpcCode: -32601, id: 5},
		{name: "unknown tool", method: http.MethodPost, url: p.URL, body: request(6, "tools/call", `{"name":"arcane_nope","arguments":{}}`), header: h, status: http.StatusOK, rpcCode: -32602},
		{name: "unknown path", method: http.MethodPost, url: p.Base + "/nope", body: initBody(), status: http.StatusNotFound},
	} {
		t.Run(tc.name, tc.check)
	}
	// The session survived all of it.
	if r := do(t, http.MethodPost, p.URL, listCall(9, ""), h); r.result() == nil || r.result()["isError"] == true {
		t.Errorf("the session after the errors: %d %s", r.Status, r.Body)
	}
}

// protocolCase is one request TestProtocol_MalformedAndWrongRequests sends.
type protocolCase struct {
	name, method, url, body string
	header                  map[string]string
	status                  int
	bodyHas                 string
	rpcCode                 int
	// id is the JSON-RPC id the error must carry (0: null).
	id int
}

func (tc protocolCase) check(t *testing.T) {
	t.Helper()
	r := do(t, tc.method, tc.url, tc.body, tc.header)
	if r.Status != tc.status {
		t.Errorf("status %d, want %d: %q", r.Status, tc.status, r.Body)
	}
	if tc.bodyHas != "" && !strings.Contains(r.Body, tc.bodyHas) {
		t.Errorf("body %q lacks %q", r.Body, tc.bodyHas)
	}
	if tc.rpcCode != 0 && r.errorCode() != tc.rpcCode {
		t.Errorf("JSON-RPC error %d, want %d: %q", r.errorCode(), tc.rpcCode, r.Body)
	}
	if tc.rpcCode != 0 && tc.rpcCode != -32602 {
		var want any
		if tc.id != 0 {
			want = float64(tc.id)
		}
		if len(r.Messages) != 1 || r.Messages[0]["id"] != want {
			t.Errorf("JSON-RPC id %v, want %v: %q", r.Messages, want, r.Body)
		}
	}
	if r.Status == http.StatusMethodNotAllowed && r.Header.Get("Allow") != "GET, POST, DELETE" {
		t.Errorf("405 without the Allow header: %v", r.Header)
	}
	if tc.header["Mcp-Session-Id"] == "" && r.Header.Get("Mcp-Session-Id") != "" {
		t.Errorf("a refused request opened session %s", r.Header.Get("Mcp-Session-Id"))
	}
}

// TestProtocol_CallBeforeInitialize checks a request on no session that is
// not initialize: the server must not run it as if a session existed.
func TestProtocol_CallBeforeInitialize(t *testing.T) {
	f := fake(t)
	p := start(t, config(f))
	r := do(t, http.MethodPost, p.URL, listCall(1, ""), nil)
	if r.Status == http.StatusOK && r.result() != nil {
		t.Errorf("a tools/call with no session was served: %s", r.Body)
	}
	if n := len(f.Requests()); n != 0 {
		t.Errorf("a call with no session reached Arcane (%d requests)", n)
	}
	t.Logf("tools/call before initialize: %d %q", r.Status, strings.TrimSpace(r.Body))
}

// TestHealthz checks the liveness endpoint: open, cheap, any method, and
// independent of Arcane (it answers with the fake gone).
func TestHealthz(t *testing.T) {
	f := fake(t)
	p := start(t, config(f))
	f.Close()
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		r := do(t, method, p.Base+"/healthz", "", nil)
		if r.Status != http.StatusOK {
			t.Errorf("%s /healthz: %d", method, r.Status)
		}
	}
}

// TestReadyz checks the readiness endpoint: open without the token, 200 while
// Arcane answers its health check, 503 when it does not.
func TestReadyz(t *testing.T) {
	var healthy atomic.Bool
	healthy.Store(true)
	arcane := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/health" || !healthy.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte(`{"status":"UP"}`))
	}))
	t.Cleanup(arcane.Close)
	p := start(t, harness.ServerConfig{ArcaneURL: arcane.URL, APIKey: testKey, HTTPToken: "readyz-token"})
	if r := do(t, http.MethodGet, p.Base+"/readyz", "", nil); r.Status != http.StatusOK || r.Body != "ready\n" {
		t.Fatalf("/readyz with Arcane up: %d %q", r.Status, r.Body)
	}
	healthy.Store(false)
	// The result is cached for a few seconds; it turns within them.
	deadline := time.Now().Add(15 * time.Second)
	for {
		r := do(t, http.MethodGet, p.Base+"/readyz", "", nil)
		if r.Status == http.StatusServiceUnavailable {
			if !strings.HasPrefix(r.Body, "not ready: ") {
				t.Errorf("body %q", r.Body)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("/readyz still %d with Arcane failing", r.Status)
		}
		time.Sleep(250 * time.Millisecond)
	}
}
