// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// recordGuard bounds the wait for a record to go once its session ended. It
// is a guard against a leak, never a timing assertion.
const recordGuard = 30 * time.Second

// recorded reports whether ss holds an initialize record.
func recorded(ss *mcp.ServerSession) bool {
	_, ok := initialized.Load(ss)
	return ok
}

// waitForgotten fails unless the record of ss goes within the guard.
func waitForgotten(t *testing.T, ss *mcp.ServerSession) {
	t.Helper()
	deadline := time.Now().Add(recordGuard)
	for recorded(ss) {
		if time.Now().After(deadline) {
			t.Fatalf("the initialize record of an ended session is still there after %s", recordGuard)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// sessionCatcher is a server with RecordInitialize installed that hands out
// each session that ran initialize, read after RecordInitialize ran.
func sessionCatcher(t *testing.T) (server *mcp.Server, caughtSessions <-chan *mcp.ServerSession) {
	t.Helper()
	server = mcp.NewServer(&mcp.Implementation{Name: "test", Version: "v"}, nil)
	sessions := make(chan *mcp.ServerSession, 8)
	catch := func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			res, err := next(ctx, method, req)
			if ss, ok := req.GetSession().(*mcp.ServerSession); ok && method == methodInitialize {
				sessions <- ss
			}
			return res, err
		}
	}
	server.AddReceivingMiddleware(catch, RecordInitialize)
	return server, sessions
}

// caught is the next session sessionCatcher handed out.
func caught(t *testing.T, sessions <-chan *mcp.ServerSession) *mcp.ServerSession {
	t.Helper()
	select {
	case ss := <-sessions:
		return ss
	case <-time.After(recordGuard):
		t.Fatalf("no session ran initialize within %s (hang guard)", recordGuard)
	}
	return nil
}

// TestRecordInitialize_RecordsTheResultAndForgetsTheEndedSession: an SDK
// client asking for 2025-11-25 leaves the version initialize settled on, and
// the record goes when the session ends (stdio, in-memory, HTTP alike).
func TestRecordInitialize_RecordsTheResultAndForgetsTheEndedSession(t *testing.T) {
	server, sessions := sessionCatcher(t)
	st, ct := mcp.NewInMemoryTransports()
	if _, err := server.Connect(t.Context(), st, nil); err != nil {
		t.Fatal(err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "c", Version: "v"}, nil).Connect(t.Context(), ct, &mcp.ClientSessionOptions{ProtocolVersion: "2025-11-25"})
	if err != nil {
		t.Fatal(err)
	}
	ss := caught(t, sessions)
	if got := negotiatedVersion(ss); got != "2025-11-25" || !recorded(ss) {
		t.Fatalf("negotiatedVersion = %q (recorded %v), want 2025-11-25 from the record", got, recorded(ss))
	}
	if closeErr := cs.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	waitForgotten(t, ss)
}

// TestRecordInitialize_HTTPSessionsAreForgotten: over Streamable HTTP the
// record of a stateful session goes when the client ends it (DELETE), and a
// stateless POST's session, which ends with its answer, leaves none behind.
// A stateful session's call that claims 2026-07-28 in _meta is refused by
// the SDK before it reaches a handler (-32022), so over HTTP no input-required
// result can be fulfilled by the SDK on a session initialize negotiated.
func TestRecordInitialize_HTTPSessionsAreForgotten(t *testing.T) {
	const initialize = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2026-07-28","capabilities":{"elicitation":{"form":{}}},"clientInfo":{"name":"raw","version":"1"}}}`
	for _, stateless := range []bool{false, true} {
		t.Run(map[bool]string{false: "stateful", true: "stateless"}[stateless], func(t *testing.T) {
			server, sessions := sessionCatcher(t)
			srv := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server },
				&mcp.StreamableHTTPOptions{Stateless: stateless}))
			t.Cleanup(srv.Close)
			status, sessionID, body := exchange(t, http.MethodPost, srv.URL, initialize, nil)
			if status != http.StatusOK || !strings.Contains(body, `"protocolVersion":"2025-11-25"`) {
				t.Fatalf("initialize: %d %s", status, body)
			}
			ss := caught(t, sessions)
			if stateless {
				waitForgotten(t, ss)
				return
			}
			h := map[string]string{"Mcp-Session-Id": sessionID, "MCP-Protocol-Version": "2026-07-28"}
			call := `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"act","arguments":{},"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{"elicitation":{"form":{}}}}}}`
			if s, _, b := exchange(t, http.MethodPost, srv.URL, call, h); s != http.StatusBadRequest || !strings.Contains(b, "-32022") {
				t.Fatalf("a stateful call claiming 2026-07-28: %d %s, want the SDK's -32022", s, b)
			}
			if !recorded(ss) {
				t.Fatal("the live stateful session lost its record")
			}
			if s, _, b := exchange(t, http.MethodDelete, srv.URL, "", h); s != http.StatusNoContent {
				t.Fatalf("DELETE of the session: %d %s", s, b)
			}
			waitForgotten(t, ss)
		})
	}
}

// exchange sends a request (a JSON-RPC message, or no body) to url and
// returns the answer's status, session ID and body.
func exchange(t *testing.T, method, url, body string, header map[string]string) (status int, sessionID, answer string) {
	t.Helper()
	var rd io.ReadCloser = http.NoBody
	if body != "" {
		rd = io.NopCloser(strings.NewReader(body))
	}
	req, err := http.NewRequestWithContext(t.Context(), method, url, rd)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	for k, v := range header {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, resp.Header.Get("Mcp-Session-Id"), string(b)
}

// TestRecordInitialize_OnlyAnsweredInitialize: other methods, a failed
// initialize, an answer that is not an InitializeResult and a request that
// is not a server's initialize leave no record; the record holds the
// request's own parameters, not what the session holds when it is made; a
// second record of the same session does not replace the first.
func TestRecordInitialize_OnlyAnsweredInitialize(t *testing.T) {
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "v"}, nil)
	st, _ := mcp.NewInMemoryTransports()
	ss, err := server.Connect(t.Context(), st, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ss.Close() })
	params := &mcp.InitializeParams{ProtocolVersion: "2026-07-28"}
	req := &mcp.ServerRequest[*mcp.InitializeParams]{Session: ss, Params: params}
	result := &mcp.InitializeResult{ProtocolVersion: "2025-11-25"}
	tests := []struct {
		name   string
		method string
		req    mcp.Request
		res    mcp.Result
		err    error
	}{
		{"another method", "tools/list", req, result, nil},
		{"failed initialize", methodInitialize, req, result, errors.New("duplicate")},
		{"not an initialize result", methodInitialize, req, &mcp.ListToolsResult{}, nil},
		{"nil initialize result", methodInitialize, req, (*mcp.InitializeResult)(nil), nil},
		{"not an initialize request", methodInitialize, &mcp.ListToolsRequest{Session: ss}, result, nil},
		{"a client's session", methodInitialize, &mcp.InitializeRequest{}, result, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			next := func(context.Context, string, mcp.Request) (mcp.Result, error) { return tt.res, tt.err }
			res, nextErr := RecordInitialize(next)(t.Context(), tt.method, tt.req)
			if res != tt.res || !errors.Is(nextErr, tt.err) {
				t.Fatalf("the middleware changed the answer: %v, %v", res, nextErr)
			}
			if recorded(ss) {
				t.Fatal("recorded")
			}
		})
	}
	if _, initErr := RecordInitialize(func(context.Context, string, mcp.Request) (mcp.Result, error) {
		return result, nil
	})(t.Context(), methodInitialize, req); initErr != nil || !recorded(ss) {
		t.Fatalf("an answered initialize left no record (err %v)", initErr)
	}
	recordInitialize(ss, &mcp.InitializeParams{}, "2026-07-28")
	v, _ := initialized.Load(ss)
	if rec, ok := v.(initialization); !ok || rec.version != "2025-11-25" || rec.params != params {
		t.Fatalf("the record is %+v, want the first one: the request's own parameters and 2025-11-25", v)
	}
	if got := negotiatedVersion(ss); got != "" {
		t.Fatalf("negotiatedVersion of a session with no InitializeParams = %q, want \"\"", got)
	}
	_ = ss.Close()
	waitForgotten(t, ss)
}
