// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package wiring

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// statelessCall is a tools/call of name with no session: what a client of
// the stateless transport sends, on protocolVersion.
func statelessCall(t *testing.T, url string, id int, name string, header map[string]string) answer {
	t.Helper()
	h := map[string]string{"MCP-Protocol-Version": protocolVersion}
	maps.Copy(h, header)
	return send(t, http.MethodPost, url, toolCall(id, name), h)
}

// resultText is the text of a tools/call answer, or "" when it is not a
// result with one text content.
func resultText(t *testing.T, a answer) string {
	t.Helper()
	if a.status != http.StatusOK {
		return ""
	}
	res, _ := a.rpc(t)["result"].(map[string]any)
	content, _ := res["content"].([]any)
	if len(content) != 1 {
		return ""
	}
	text, _ := content[0].(map[string]any)["text"].(string)
	return text
}

func TestHTTPHandler_Stateless_HandshakeAndCalls_WithoutSessions(t *testing.T) {
	b := newTestBackend()
	h, url := newTestHandler(t, b, HTTPOptions{DefaultKey: "operator", Stateless: true})
	init := send(t, http.MethodPost, url, initBody(1), nil)
	if init.status != http.StatusOK || init.header.Get("Mcp-Session-Id") != "" {
		t.Fatalf("initialize: %d session %q: %s", init.status, init.header.Get("Mcp-Session-Id"), init.body)
	}
	if ack := send(t, http.MethodPost, url, `{"jsonrpc":"2.0","method":"notifications/initialized"}`, nil); ack.status != http.StatusAccepted {
		t.Fatalf("notifications/initialized: %d %s", ack.status, ack.body)
	}
	tests := []struct {
		name   string
		header map[string]string
		want   string
	}{
		{"the configured key", nil, "operator"},
		{"a client key", keyHeader("alice"), "alice"},
		{"another client key on the next POST", keyHeader("bob"), "bob"},
		{"a session ID is ignored, not refused", map[string]string{CallerHeader: "alice", "Mcp-Session-Id": "from-an-old-server"}, "alice"},
		{"back to the configured key", map[string]string{"Mcp-Session-Id": "from-an-old-server"}, "operator"},
	}
	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := statelessCall(t, url, 10+i, "whoami", tt.header)
			if got := resultText(t, a); got != tt.want {
				t.Fatalf("ran as %q, want %q: %d %s", got, tt.want, a.status, a.body)
			}
			if a.header.Get("Mcp-Session-Id") != "" {
				t.Errorf("a stateless answer named a session: %v", a.header)
			}
		})
	}
	if n := h.pool.sessions(); n != 0 {
		t.Errorf("%d session owners recorded", n)
	}
	// Every POST's session ended with its answer: no server holds one.
	for _, key := range []string{"operator", "alice", "bob"} {
		if hasSessions(h.pool.serverOf(t, key)) {
			t.Errorf("the server of %q still holds a session", key)
		}
	}
}

func TestHTTPHandler_Stateless_Refusals(t *testing.T) {
	tests := []struct {
		name    string
		opts    HTTPOptions
		fail    bool
		method  string
		body    string
		header  map[string]string
		status  int
		code    int
		id      any
		bodyHas string
	}{
		{name: "GET", opts: HTTPOptions{DefaultKey: "k"}, method: http.MethodGet, header: map[string]string{"Accept": "text/event-stream"}, status: http.StatusMethodNotAllowed, code: -40500, bodyHas: "ARCANE_MCP_HTTP_STATELESS"},
		{name: "DELETE", opts: HTTPOptions{DefaultKey: "k"}, method: http.MethodDelete, header: map[string]string{"Mcp-Session-Id": "s"}, status: http.StatusMethodNotAllowed, code: -40500, bodyHas: "only serves POST"},
		{name: "PUT", opts: HTTPOptions{DefaultKey: "k"}, method: http.MethodPut, body: initBody(3), status: http.StatusMethodNotAllowed, code: -40500},
		{name: "no credential", method: http.MethodPost, body: toolCall(4, "whoami"), status: http.StatusBadRequest, code: -40000, id: float64(4), bodyHas: CallerHeader},
		{name: "the server cannot be built", opts: HTTPOptions{DefaultKey: "k"}, fail: true, method: http.MethodPost, body: toolCall(5, "whoami"), status: http.StatusInternalServerError, code: -50000, id: float64(5), bodyHas: "could not build"},
		{name: "a body over the limit", opts: HTTPOptions{DefaultKey: "k", MaxBodyBytes: 1024}, method: http.MethodPost, body: `{"jsonrpc":"2.0","id":6,"method":"ping","params":{"pad":"` + strings.Repeat("x", 2000) + `"}}`, status: http.StatusRequestEntityTooLarge, code: -41300, id: float64(6)},
		{name: "a wrong media type", opts: HTTPOptions{DefaultKey: "k"}, method: http.MethodPost, body: toolCall(7, "whoami"), header: map[string]string{"Content-Type": "text/plain"}, status: http.StatusUnsupportedMediaType, code: -41500, id: float64(7)},
		{name: "not JSON", opts: HTTPOptions{DefaultKey: "k"}, method: http.MethodPost, body: `{not json`, status: http.StatusBadRequest, code: -32700},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := newTestBackend()
			if tt.fail {
				b.fail = errors.New("boom")
			}
			tt.opts.Stateless = true
			_, url := newTestHandler(t, b, tt.opts)
			a := send(t, tt.method, url, tt.body, tt.header)
			if a.status != tt.status || a.errorCode(t) != tt.code || !strings.Contains(a.body, tt.bodyHas) {
				t.Fatalf("%d %s", a.status, a.body)
			}
			if got := a.rpc(t)["id"]; got != tt.id {
				t.Errorf("id %v, want %v", got, tt.id)
			}
			if strings.Contains(a.body, "boom") {
				t.Errorf("the build error leaked to the client: %s", a.body)
			}
			if tt.status == http.StatusMethodNotAllowed {
				if a.header.Get("Allow") != http.MethodPost {
					t.Errorf("Allow = %q", a.header.Get("Allow"))
				}
				if got := b.built(); len(got) != 0 {
					t.Errorf("a 405 built servers for %q", got)
				}
			}
		})
	}
}

// TestHTTPHandler_Stateless_KeyCap_InUseMeansInFlight checks the pool rule
// without sessions: a key's server is in use only while one of its POSTs
// runs, so a new key is refused while the only slot runs a call and served
// as soon as the call has ended.
func TestHTTPHandler_Stateless_KeyCap_InUseMeansInFlight(t *testing.T) {
	b := newTestBackend()
	h, url := newTestHandler(t, b, HTTPOptions{MaxAPIKeys: 1, Stateless: true})
	if got := resultText(t, statelessCall(t, url, 1, "whoami", keyHeader("alice"))); got != "alice" {
		t.Fatalf("alice: %q", got)
	}
	// Alice's server is idle: a new key takes its place.
	if got := resultText(t, statelessCall(t, url, 2, "whoami", keyHeader("bob"))); got != "bob" {
		t.Fatalf("bob after alice: %q", got)
	}
	held := make(chan answer, 1)
	go func() { held <- statelessCall(t, url, 3, "hold", keyHeader("bob")) }()
	<-b.entered
	a := statelessCall(t, url, 4, "whoami", keyHeader("alice"))
	if a.status != http.StatusServiceUnavailable || a.errorCode(t) != -50300 || a.rpc(t)["id"] != float64(4) || a.header.Get("Retry-After") == "" {
		t.Fatalf("a new key while the only server runs a call: %d %s", a.status, a.body)
	}
	// The key that holds the slot is still served.
	if got := resultText(t, statelessCall(t, url, 5, "whoami", keyHeader("bob"))); got != "bob" {
		t.Fatalf("bob while holding: %q", got)
	}
	close(b.release)
	if r := <-held; resultText(t, r) != "done" {
		t.Fatalf("the held call: %d %s", r.status, r.body)
	}
	if got := resultText(t, statelessCall(t, url, 6, "whoami", keyHeader("alice"))); got != "alice" {
		t.Fatalf("alice after the call ended: %q", got)
	}
	if n := h.pool.size(); n != 1 {
		t.Fatalf("pool size %d", n)
	}
}

func TestHTTPHandler_Stateless_IdleKeysReclaimed(t *testing.T) {
	b := newTestBackend()
	h, url := newTestHandler(t, b, HTTPOptions{DefaultKey: "k", Stateless: true, APIKeyIdleTimeout: 50 * time.Millisecond})
	if got := resultText(t, statelessCall(t, url, 1, "whoami", nil)); got != "k" {
		t.Fatalf("whoami: %q", got)
	}
	waitFor(t, "the idle server to be reclaimed", func() bool { return h.pool.size() == 0 })
}

func TestHTTPHandler_Stateless_ConcurrencyLimit(t *testing.T) {
	b := newTestBackend()
	_, url := newTestHandler(t, b, HTTPOptions{DefaultKey: "k", MaxConcurrentRequests: 1, Stateless: true})
	held := make(chan answer, 1)
	go func() { held <- statelessCall(t, url, 1, "hold", nil) }()
	<-b.entered
	a := statelessCall(t, url, 2, "whoami", nil)
	if a.status != http.StatusServiceUnavailable || a.errorCode(t) != -50300 || a.rpc(t)["id"] != float64(2) || a.header.Get("Retry-After") == "" {
		t.Fatalf("a second request: %d %s", a.status, a.body)
	}
	// A 405 takes no slot.
	if r := send(t, http.MethodGet, url, "", map[string]string{"Accept": "text/event-stream"}); r.status != http.StatusMethodNotAllowed {
		t.Fatalf("GET at the limit: %d %s", r.status, r.body)
	}
	close(b.release)
	if r := <-held; resultText(t, r) != "done" {
		t.Fatalf("the held call: %d %s", r.status, r.body)
	}
}

// TestHTTPHandler_Stateless_SDKClient drives the stateless handler with the
// SDK's client on the current revision (2026-07-28, no initialize) and on
// 2025-11-25 (initialize, no session ID): calls work on both, a progress
// notification reaches the client on the POST's own event stream while the
// call runs, and the client never learns a session ID.
func TestHTTPHandler_Stateless_SDKClient(t *testing.T) {
	for _, version := range []string{"", "2025-11-25"} {
		t.Run("protocol "+version, func(t *testing.T) {
			b := newTestBackend()
			_, url := newTestHandler(t, b, HTTPOptions{Stateless: true})
			progress := make(chan string, 1)
			client := mcp.NewClient(&mcp.Implementation{Name: "c", Version: "c"}, &mcp.ClientOptions{
				ProgressNotificationHandler: func(_ context.Context, req *mcp.ProgressNotificationClientRequest) {
					progress <- req.Params.Message
				},
			})
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			transport := &mcp.StreamableClientTransport{Endpoint: url, MaxRetries: -1, HTTPClient: &http.Client{Transport: withHeader(CallerHeader, "alice")}}
			cs, err := client.Connect(ctx, transport, &mcp.ClientSessionOptions{ProtocolVersion: version})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = cs.Close() }()
			if cs.ID() != "" {
				t.Errorf("session ID %q", cs.ID())
			}
			done := make(chan error, 1)
			go func() {
				params := &mcp.CallToolParams{Name: "hold", Arguments: map[string]any{}}
				params.SetProgressToken("p1")
				_, callErr := cs.CallTool(ctx, params)
				done <- callErr
			}()
			select {
			case msg := <-progress:
				if msg != "working" {
					t.Fatalf("progress %q", msg)
				}
			case <-ctx.Done():
				t.Fatal("the progress notification was not delivered while the call was running")
			}
			close(b.release)
			if err = <-done; err != nil {
				t.Fatal(err)
			}
			res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "whoami", Arguments: map[string]any{}})
			if err != nil || res.IsError {
				t.Fatalf("whoami: %v %+v", err, res)
			}
			if text, _ := res.Content[0].(*mcp.TextContent); text == nil || text.Text != "alice" {
				t.Fatalf("ran as %+v", res.Content[0])
			}
		})
	}
}

// headerTransport adds one header to every request.
type headerTransport struct{ name, value string }

func withHeader(name, value string) http.RoundTripper { return headerTransport{name, value} }

func (h headerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set(h.name, h.value)
	return http.DefaultTransport.RoundTrip(r)
}

// TestHTTPHandler_NegotiatedRevision_FollowsTheTransport pins what the
// default (stateful) transport means for a current client: the SDK client
// asks for 2026-07-28, is told that this revision needs a stateless server,
// and falls back to 2025-11-25 with a session; on the stateless transport it
// keeps 2026-07-28 and has no session.
func TestHTTPHandler_NegotiatedRevision_FollowsTheTransport(t *testing.T) {
	tests := []struct {
		name      string
		stateless bool
		version   string
		session   bool
	}{
		{"stateful", false, "2025-11-25", true},
		{"stateless", true, "2026-07-28", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := newTestBackend()
			_, url := newTestHandler(t, b, HTTPOptions{DefaultKey: "k", Stateless: tt.stateless})
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cs, err := mcp.NewClient(&mcp.Implementation{Name: "c", Version: "c"}, nil).
				Connect(ctx, &mcp.StreamableClientTransport{Endpoint: url, MaxRetries: -1}, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = cs.Close() }()
			if got := cs.InitializeResult().ProtocolVersion; got != tt.version {
				t.Errorf("negotiated %s, want %s", got, tt.version)
			}
			if got := cs.ID() != ""; got != tt.session {
				t.Errorf("session = %v (%q)", got, cs.ID())
			}
		})
	}
}
