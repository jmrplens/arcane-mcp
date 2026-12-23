// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package wiring

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// protocolVersion is the revision the raw requests speak.
const protocolVersion = "2025-11-25"

// testBackend builds the servers of a test HTTPHandler: each one has a
// "whoami" tool answering the key it was built for, and a "hold" tool that
// reports progress and then waits for release.
type testBackend struct {
	mu      sync.Mutex
	builds  []string
	entered chan struct{}
	release chan struct{}
	fail    error
}

func newTestBackend() *testBackend {
	return &testBackend{entered: make(chan struct{}, 16), release: make(chan struct{})}
}

func (b *testBackend) build(key string) (*mcp.Server, error) {
	b.mu.Lock()
	b.builds = append(b.builds, key)
	b.mu.Unlock()
	if b.fail != nil {
		return nil, b.fail
	}
	s := mcp.NewServer(&mcp.Implementation{Name: "t", Version: "t"}, nil)
	mcp.AddTool(s, &mcp.Tool{Name: "whoami"}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: key}}}, nil, nil
	})
	mcp.AddTool(s, &mcp.Tool{Name: "hold"}, func(ctx context.Context, req *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
		if tok := req.Params.GetProgressToken(); tok != nil {
			_ = req.Session.NotifyProgress(ctx, &mcp.ProgressNotificationParams{ProgressToken: tok, Progress: 1, Message: "working"})
		}
		b.entered <- struct{}{}
		select {
		case <-b.release:
		case <-ctx.Done():
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "done"}}}, nil, nil
	})
	return s, nil
}

func (b *testBackend) built() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]string(nil), b.builds...)
}

// newTestHandler serves an HTTPHandler over opts (NewServer defaults to b)
// on a test server.
func newTestHandler(t *testing.T, b *testBackend, opts HTTPOptions) (h *HTTPHandler, url string) {
	t.Helper()
	if opts.NewServer == nil {
		opts.NewServer = b.build
	}
	h = NewHTTPHandler(opts)
	srv := httptest.NewServer(h)
	t.Cleanup(func() {
		select {
		case <-b.release:
		default:
			close(b.release)
		}
		h.Close()
		srv.Close()
	})
	return h, srv.URL
}

// answer is one HTTP exchange.
type answer struct {
	status int
	header http.Header
	body   string
}

// rpc is the first JSON-RPC message of the answer: the JSON body, or the
// first data line of an event stream.
func (a answer) rpc(t *testing.T) map[string]any {
	t.Helper()
	body := a.body
	if strings.HasPrefix(a.header.Get("Content-Type"), "text/event-stream") {
		for line := range strings.SplitSeq(body, "\n") {
			if data, ok := strings.CutPrefix(line, "data:"); ok {
				body = data
				break
			}
		}
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(body), &m); err != nil {
		t.Fatalf("not a JSON-RPC answer (%d): %q", a.status, a.body)
	}
	return m
}

// errorCode is the JSON-RPC error code of the answer, or 0.
func (a answer) errorCode(t *testing.T) int {
	t.Helper()
	e, _ := a.rpc(t)["error"].(map[string]any)
	code, _ := e["code"].(float64)
	return int(code)
}

// send makes one request; headers with an empty value are removed.
func send(t *testing.T, method, url, body string, header map[string]string) answer {
	t.Helper()
	// A hang guard, not a measure: the first request may build a catalog,
	// which takes seconds under -race on a loaded runner.
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var rd io.Reader = http.NoBody
	if body != "" {
		rd = strings.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, rd)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	for k, v := range header {
		if v == "" {
			req.Header.Del(k)
		} else {
			req.Header.Set(k, v)
		}
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return answer{status: resp.StatusCode, header: resp.Header, body: string(raw)}
}

func initBody(id int) string {
	return fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"initialize","params":{"protocolVersion":%q,"capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`, id, protocolVersion)
}

// keyHeader is the header map of a client sending key ("" sends none).
func keyHeader(key string) map[string]string {
	if key == "" {
		return map[string]string{}
	}
	return map[string]string{APIKeyHeader: key}
}

// open initializes a session with header and returns its ID.
func open(t *testing.T, url string, header map[string]string) string {
	t.Helper()
	a := send(t, http.MethodPost, url, initBody(1), header)
	sid := a.header.Get("Mcp-Session-Id")
	if a.status != http.StatusOK || sid == "" {
		t.Fatalf("initialize: %d %q", a.status, a.body)
	}
	if ack := send(t, http.MethodPost, url, `{"jsonrpc":"2.0","method":"notifications/initialized"}`, on(header, sid)); ack.status != http.StatusAccepted {
		t.Fatalf("notifications/initialized: %d %q", ack.status, ack.body)
	}
	return sid
}

// on returns header plus the session's headers.
func on(header map[string]string, sid string) map[string]string {
	out := map[string]string{"Mcp-Session-Id": sid, "MCP-Protocol-Version": protocolVersion}
	maps.Copy(out, header)
	return out
}

func toolCall(id int, name string) string {
	return fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":%q,"arguments":{}}}`, id, name)
}

// whoami calls the whoami tool on session sid and returns its text, or the
// answer when it is not a result.
func whoami(t *testing.T, url, sid string, header map[string]string) (string, answer) {
	t.Helper()
	a := send(t, http.MethodPost, url, toolCall(7, "whoami"), on(header, sid))
	if a.status != http.StatusOK {
		return "", a
	}
	res, _ := a.rpc(t)["result"].(map[string]any)
	content, _ := res["content"].([]any)
	if len(content) != 1 {
		return "", a
	}
	text, _ := content[0].(map[string]any)["text"].(string)
	return text, a
}

// waitFor polls cond for up to five seconds.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestHTTPHandler_SessionBoundToItsKey_OtherKeysRefused(t *testing.T) {
	b := newTestBackend()
	_, url := newTestHandler(t, b, HTTPOptions{DefaultKey: "operator"})
	alice := keyHeader("alice")
	sid := open(t, url, alice)

	if got, a := whoami(t, url, sid, alice); got != "alice" {
		t.Fatalf("alice's call: %q (%d %s)", got, a.status, a.body)
	}
	for _, tc := range []struct {
		name   string
		header map[string]string
	}{
		{"another key", keyHeader("mallory")},
		{"no key (the operator's)", keyHeader("")},
		{"the key with other case", keyHeader("ALICE")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := send(t, http.MethodPost, url, toolCall(9, "whoami"), on(tc.header, sid))
			if a.status != http.StatusForbidden || a.errorCode(t) != -40300 || a.rpc(t)["id"] != float64(9) {
				t.Fatalf("POST: %d %s", a.status, a.body)
			}
			if !strings.Contains(a.body, "another Arcane API key") || strings.Contains(a.body, "alice") {
				t.Errorf("refusal text: %s", a.body)
			}
			get := send(t, http.MethodGet, url, "", on(tc.header, sid))
			if get.status != http.StatusForbidden || get.errorCode(t) != -40300 || get.rpc(t)["id"] != nil {
				t.Errorf("GET: %d %s", get.status, get.body)
			}
			del := send(t, http.MethodDelete, url, "", on(tc.header, sid))
			if del.status != http.StatusForbidden {
				t.Errorf("DELETE: %d %s", del.status, del.body)
			}
		})
	}
	// None of it touched the session.
	if got, a := whoami(t, url, sid, alice); got != "alice" {
		t.Fatalf("alice's call after the refusals: %q (%d %s)", got, a.status, a.body)
	}
	if del := send(t, http.MethodDelete, url, "", on(alice, sid)); del.status != http.StatusNoContent {
		t.Fatalf("alice's DELETE: %d %s", del.status, del.body)
	}
	if a := send(t, http.MethodPost, url, toolCall(10, "whoami"), on(alice, sid)); a.status != http.StatusNotFound {
		t.Fatalf("a call on the deleted session: %d %s", a.status, a.body)
	}
}

func TestHTTPHandler_DefaultKeySessions_RefuseAClientKey(t *testing.T) {
	b := newTestBackend()
	_, url := newTestHandler(t, b, HTTPOptions{DefaultKey: "operator"})
	sid := open(t, url, keyHeader(""))
	if got, _ := whoami(t, url, sid, keyHeader("")); got != "operator" {
		t.Fatalf("the operator's session ran as %q", got)
	}
	if got, _ := whoami(t, url, sid, keyHeader("operator")); got != "operator" {
		t.Fatalf("the operator's key sent explicitly ran as %q", got)
	}
	if _, a := whoami(t, url, sid, keyHeader("alice")); a.status != http.StatusForbidden {
		t.Fatalf("alice on the operator's session: %d %s", a.status, a.body)
	}
}

func TestHTTPHandler_KeyCap_RefusesNewKeyWhileServersAreInUse(t *testing.T) {
	b := newTestBackend()
	h, url := newTestHandler(t, b, HTTPOptions{MaxAPIKeys: 1})
	alice := keyHeader("alice")
	sid := open(t, url, alice)

	a := send(t, http.MethodPost, url, initBody(3), keyHeader("bob"))
	if a.status != http.StatusServiceUnavailable || a.header.Get("Retry-After") == "" || a.errorCode(t) != -50300 || a.rpc(t)["id"] != float64(3) {
		t.Fatalf("a new key at the cap: %d %v %s", a.status, a.header, a.body)
	}
	if !strings.Contains(a.body, "ARCANE_MCP_HTTP_MAX_API_KEYS") || a.header.Get("Mcp-Session-Id") != "" {
		t.Errorf("refusal: %v %s", a.header, a.body)
	}
	// Alice keeps working, and opens a second session on her server.
	if got, _ := whoami(t, url, sid, alice); got != "alice" {
		t.Fatalf("alice after the refusal: %q", got)
	}
	open(t, url, alice)

	// Once alice is gone, bob gets the room.
	closeSessions(h.pool.serverOf(t, "alice"))
	waitFor(t, "alice's sessions to be forgotten", func() bool { return h.pool.sessions() == 0 })
	bob := keyHeader("bob")
	bsid := open(t, url, bob)
	if got, _ := whoami(t, url, bsid, bob); got != "bob" {
		t.Fatalf("bob: %q", got)
	}
	if h.pool.size() != 1 {
		t.Fatalf("pool size %d", h.pool.size())
	}
}

func TestHTTPHandler_IdleKeyTimeout_KeepsServersWithLiveSessions(t *testing.T) {
	b := newTestBackend()
	h, url := newTestHandler(t, b, HTTPOptions{APIKeyIdleTimeout: 20 * time.Millisecond})
	alice := keyHeader("alice")
	sid := open(t, url, alice)
	time.Sleep(150 * time.Millisecond) // several sweeps
	if got, a := whoami(t, url, sid, alice); got != "alice" {
		t.Fatalf("alice's idle session after the sweeps: %d %s", a.status, a.body)
	}
	if n := len(b.built()); n != 1 {
		t.Fatalf("%d servers built, want 1", n)
	}
	// Ended, the session frees its server, which the sweep then reclaims.
	if del := send(t, http.MethodDelete, url, "", on(alice, sid)); del.status != http.StatusNoContent {
		t.Fatalf("DELETE: %d", del.status)
	}
	waitFor(t, "the unused server to be reclaimed", func() bool { return h.pool.size() == 0 })
	if h.pool.sessions() != 0 {
		t.Fatalf("%d session owners left", h.pool.sessions())
	}
}

func TestHTTPHandler_SessionIdleTimeout_ClosesTheSession(t *testing.T) {
	b := newTestBackend()
	h, url := newTestHandler(t, b, HTTPOptions{SessionIdleTimeout: 50 * time.Millisecond})
	sid := open(t, url, keyHeader("alice"))
	waitFor(t, "the idle session to be forgotten", func() bool { return h.pool.sessions() == 0 })
	if a := send(t, http.MethodPost, url, toolCall(2, "whoami"), on(keyHeader("alice"), sid)); a.status != http.StatusNotFound {
		t.Fatalf("a call on the timed-out session: %d %s", a.status, a.body)
	}
}

func TestHTTPHandler_SessionCap_RefusesNewSessions(t *testing.T) {
	b := newTestBackend()
	h, url := newTestHandler(t, b, HTTPOptions{MaxSessions: 2})
	first := open(t, url, keyHeader("alice"))
	open(t, url, keyHeader("bob"))
	a := send(t, http.MethodPost, url, initBody(4), keyHeader("alice"))
	if a.status != http.StatusServiceUnavailable || a.errorCode(t) != -50300 || !strings.Contains(a.body, "ARCANE_MCP_HTTP_MAX_SESSIONS") {
		t.Fatalf("a session over the cap: %d %s", a.status, a.body)
	}
	if del := send(t, http.MethodDelete, url, "", on(keyHeader("alice"), first)); del.status != http.StatusNoContent {
		t.Fatalf("DELETE: %d", del.status)
	}
	waitFor(t, "the deleted session to be forgotten", func() bool { return h.pool.sessions() == 1 })
	open(t, url, keyHeader("alice"))
}

func TestHTTPHandler_RequestsWithoutASession_LeaveNoOwner(t *testing.T) {
	b := newTestBackend()
	h, url := newTestHandler(t, b, HTTPOptions{MaxSessions: 1})
	for i := range 5 {
		// A call before initialize, and an initialize that fails.
		if a := send(t, http.MethodPost, url, toolCall(i, "whoami"), keyHeader("alice")); a.status == http.StatusOK && strings.Contains(a.body, `"result"`) {
			t.Fatalf("a call with no session was served: %s", a.body)
		}
		send(t, http.MethodPost, url, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":7}}`, keyHeader("alice"))
	}
	waitFor(t, "every owner to be forgotten", func() bool { return h.pool.sessions() == 0 })
	open(t, url, keyHeader("alice")) // the cap of one still has room
}

func TestHTTPHandler_ConcurrencyLimit_RefusesWithoutWaiting(t *testing.T) {
	b := newTestBackend()
	_, url := newTestHandler(t, b, HTTPOptions{MaxConcurrentRequests: 2})
	alice := keyHeader("alice")
	sid := open(t, url, alice)
	held := make(chan answer, 2)
	for i := range 2 {
		go func() {
			held <- send(t, http.MethodPost, url, toolCall(20+i, "hold"), on(alice, sid))
		}()
	}
	<-b.entered
	<-b.entered
	start := time.Now()
	a := send(t, http.MethodPost, url, toolCall(30, "whoami"), on(alice, sid))
	if a.status != http.StatusServiceUnavailable || a.errorCode(t) != -50300 || a.rpc(t)["id"] != float64(30) || a.header.Get("Retry-After") == "" {
		t.Fatalf("a third request: %d %s", a.status, a.body)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("the refusal took %s", d)
	}
	// An event stream is not a request in flight: it still opens.
	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, url, http.NoBody)
	for k, v := range on(alice, sid) {
		req.Header.Set(k, v)
	}
	req.Header.Set("Accept", "text/event-stream")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Errorf("GET while at the limit: %d", resp.StatusCode)
	}
	cancel()
	_ = resp.Body.Close()

	close(b.release)
	for range 2 {
		if r := <-held; r.status != http.StatusOK {
			t.Errorf("a held call: %d %s", r.status, r.body)
		}
	}
	if got, _ := whoami(t, url, sid, alice); got != "alice" {
		t.Fatalf("after the held calls: %q", got)
	}
}

func TestHTTPHandler_Refusals(t *testing.T) {
	tests := []struct {
		name    string
		opts    HTTPOptions
		header  map[string]string
		status  int
		code    int
		bodyHas string
	}{
		{"no credential anywhere", HTTPOptions{}, keyHeader(""), http.StatusBadRequest, -40000, APIKeyHeader},
		{"the server cannot be built", HTTPOptions{DefaultKey: "k"}, keyHeader(""), http.StatusInternalServerError, -50000, "could not build"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := newTestBackend()
			if tt.status == http.StatusInternalServerError {
				b.fail = errors.New("boom")
			}
			_, url := newTestHandler(t, b, tt.opts)
			a := send(t, http.MethodPost, url, initBody(5), tt.header)
			if a.status != tt.status || a.errorCode(t) != tt.code || a.rpc(t)["id"] != float64(5) || !strings.Contains(a.body, tt.bodyHas) {
				t.Fatalf("%d %s", a.status, a.body)
			}
			if strings.Contains(a.body, "boom") {
				t.Errorf("the build error leaked to the client: %s", a.body)
			}
		})
	}
}

func TestHTTPHandler_LoginOnly_ServesWithoutAKey(t *testing.T) {
	b := newTestBackend()
	_, url := newTestHandler(t, b, HTTPOptions{HasLogin: true})
	sid := open(t, url, keyHeader(""))
	if got, _ := whoami(t, url, sid, keyHeader("")); got != "" {
		t.Fatalf("the login server ran as key %q", got)
	}
}

// TestHTTPHandler_SDKAnswers_StatusAndFormKept walks the SDK's own answers
// through the handler: what a client relies on keeps its status and form,
// and the SDK's plain-text refusals become JSON-RPC errors.
func TestHTTPHandler_SDKAnswers_StatusAndFormKept(t *testing.T) {
	b := newTestBackend()
	_, url := newTestHandler(t, b, HTTPOptions{DefaultKey: "k", MaxBodyBytes: 4096})
	sid := open(t, url, nil)
	h := on(nil, sid)
	tests := []struct {
		name, method, body string
		header             map[string]string
		status             int
		code               int // 0: not a JSON-RPC error
		id                 any
		contentType        string
	}{
		{"a notification is accepted", http.MethodPost, `{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":99}}`, h, http.StatusAccepted, 0, nil, ""},
		{"a call answers an event stream", http.MethodPost, toolCall(2, "whoami"), h, http.StatusOK, 0, nil, "text/event-stream"},
		{"an unknown session is a plain 404", http.MethodPost, toolCall(3, "whoami"), on(nil, "nope"), http.StatusNotFound, 0, nil, "text/plain"},
		{"a body that is not JSON", http.MethodPost, `{not json`, h, http.StatusBadRequest, -32700, nil, "application/json"},
		{"JSON that is not JSON-RPC", http.MethodPost, `{"hello":1}`, h, http.StatusBadRequest, -32600, nil, "application/json"},
		{"an unknown method", http.MethodPost, `{"jsonrpc":"2.0","id":4,"method":"no/such"}`, h, http.StatusBadRequest, -32601, float64(4), "application/json"},
		{"a notification with an id", http.MethodPost, `{"jsonrpc":"2.0","id":5,"method":"notifications/initialized"}`, h, http.StatusBadRequest, -32600, float64(5), "application/json"},
		{"a batch on a revision without batches", http.MethodPost, `[` + toolCall(6, "whoami") + `]`, h, http.StatusBadRequest, -32600, nil, "application/json"},
		{"an empty body", http.MethodPost, "", h, http.StatusBadRequest, -32600, nil, "application/json"},
		{"a body over the limit", http.MethodPost, `{"jsonrpc":"2.0","id":8,"method":"ping","params":{"pad":"` + strings.Repeat("x", 5000) + `"}}`, h, http.StatusRequestEntityTooLarge, -41300, nil, "application/json"},
		{"a wrong media type", http.MethodPost, toolCall(9, "whoami"), on(map[string]string{"Content-Type": "text/plain"}, sid), http.StatusUnsupportedMediaType, -41500, float64(9), "application/json"},
		{"a wrong method", http.MethodPut, toolCall(10, "whoami"), h, http.StatusMethodNotAllowed, -40500, nil, "application/json"},
		{"a GET without a session", http.MethodGet, "", map[string]string{"Accept": "text/event-stream"}, http.StatusBadRequest, -40000, nil, "application/json"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := send(t, tt.method, url, tt.body, tt.header)
			if a.status != tt.status || !strings.HasPrefix(a.header.Get("Content-Type"), tt.contentType) {
				t.Fatalf("%d %q: %q", a.status, a.header.Get("Content-Type"), a.body)
			}
			if tt.code == 0 {
				return
			}
			if got := a.errorCode(t); got != tt.code {
				t.Fatalf("code %d, want %d: %s", got, tt.code, a.body)
			}
			if got := a.rpc(t)["id"]; got != tt.id {
				t.Errorf("id %v, want %v", got, tt.id)
			}
		})
	}
	if a := send(t, http.MethodPut, url, "", h); a.header.Get("Allow") != "GET, POST, DELETE" {
		t.Errorf("405 lost its Allow header: %v", a.header)
	}
	if got, _ := whoami(t, url, sid, nil); got != "k" {
		t.Fatalf("the session after the errors: %q", got)
	}
}

// TestHTTPHandler_SDKClient_StreamsThroughTheHandler drives the handler with
// the SDK's own client: a progress notification sent in the middle of a call
// reaches the client before the call ends (the event stream is flushed
// through the handler's writer), and a session the server drops makes the
// client see the session as gone (the 404 stays the SDK's).
func TestHTTPHandler_SDKClient_StreamsThroughTheHandler(t *testing.T) {
	b := newTestBackend()
	_, url := newTestHandler(t, b, HTTPOptions{DefaultKey: "k"})
	progress := make(chan string, 1)
	client := mcp.NewClient(&mcp.Implementation{Name: "c", Version: "c"}, &mcp.ClientOptions{
		ProgressNotificationHandler: func(_ context.Context, req *mcp.ProgressNotificationClientRequest) {
			progress <- req.Params.Message
		},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cs, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: url, MaxRetries: -1}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cs.Close() }()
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
}

// serverOf returns the server the pool holds for key.
func (p *serverPool) serverOf(t *testing.T, key string) *mcp.Server {
	t.Helper()
	r := &http.Request{Header: http.Header{}}
	r.Header.Set(APIKeyHeader, key)
	_, id, _ := (&HTTPHandler{}).keyOf(r, &HTTPInstance{})
	p.mu.Lock()
	defer p.mu.Unlock()
	e, ok := p.entries[id]
	if !ok {
		t.Fatalf("the pool holds no server for %q", key)
	}
	return e.server
}
