// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package wiring

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// decodeError decodes a JSON-RPC error answer.
func decodeError(t *testing.T, body string) (id any, code int, message string) {
	t.Helper()
	var m struct {
		JSONRPC string `json:"jsonrpc"`
		ID      any    `json:"id"`
		Error   struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(body), &m); err != nil || m.JSONRPC != "2.0" {
		t.Fatalf("not a JSON-RPC error: %q", body)
	}
	return m.ID, m.Error.Code, m.Error.Message
}

func TestRefuseWithID_CarriesTheRequestID(t *testing.T) {
	tests := []struct {
		name, method, body string
		id                 any
	}{
		{"a request with a numeric id", http.MethodPost, `{"jsonrpc":"2.0","id":7,"method":"ping"}`, float64(7)},
		{"a request with a string id", http.MethodPost, ` {"jsonrpc":"2.0","id":"a-1","method":"ping"} `, "a-1"},
		{"a notification", http.MethodPost, `{"jsonrpc":"2.0","method":"notifications/initialized"}`, nil},
		{"a batch", http.MethodPost, `[{"jsonrpc":"2.0","id":1,"method":"ping"}]`, nil},
		{"not JSON", http.MethodPost, `{nope`, nil},
		{"a body over the probe limit", http.MethodPost, `{"jsonrpc":"2.0","id":3,"method":"ping","params":{"x":"` + strings.Repeat("a", maxIDProbeBytes) + `"}}`, nil},
		{"a GET", http.MethodGet, "", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			var body io.Reader = http.NoBody
			if tt.body != "" {
				body = strings.NewReader(tt.body)
			}
			rec.Header().Set("Content-Length", "99")
			RefuseWithID(rec, httptest.NewRequestWithContext(t.Context(), tt.method, "/mcp", body), http.StatusForbidden, "no")
			if rec.Code != http.StatusForbidden || rec.Header().Get("Content-Type") != "application/json" || rec.Header().Get("Content-Length") != "" {
				t.Fatalf("%d %v", rec.Code, rec.Header())
			}
			id, code, msg := decodeError(t, rec.Body.String())
			if id != tt.id || code != -40300 || msg != "no" {
				t.Fatalf("id %v code %d message %q", id, code, msg)
			}
		})
	}
}

// endlessReader yields bytes forever, counting them; with block set it
// blocks instead, as a client that stalls its body.
type endlessReader struct {
	read  int
	block chan struct{}
}

func (e *endlessReader) Read(p []byte) (int, error) {
	if e.block != nil {
		<-e.block
		return 0, io.ErrUnexpectedEOF
	}
	for i := range p {
		p[i] = ' '
	}
	e.read += len(p)
	return len(p), nil
}

func (e *endlessReader) Close() error { return nil }

func TestRefuse_NeverReadsTheBody(t *testing.T) {
	stalled := &endlessReader{block: make(chan struct{})}
	defer close(stalled.block)
	r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp", stalled)
	r.ContentLength = 1 << 30
	rec := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		Refuse(rec, r, http.StatusUnauthorized, "no")
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Refuse waited on a stalled body")
	}
	id, code, _ := decodeError(t, rec.Body.String())
	if id != nil || code != -40100 || rec.Header().Get("Connection") != "close" {
		t.Fatalf("id %v code %d header %v", id, code, rec.Header())
	}
	// No body announced: the connection is kept.
	rec = httptest.NewRecorder()
	Refuse(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/mcp", http.NoBody), http.StatusForbidden, "no")
	if rec.Header().Get("Connection") != "" {
		t.Fatalf("header %v", rec.Header())
	}
}

func TestRefuseWithID_ReadsAtMostTheProbe(t *testing.T) {
	endless := &endlessReader{}
	rec := httptest.NewRecorder()
	RefuseWithID(rec, httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp", endless), http.StatusServiceUnavailable, "busy")
	if endless.read > maxIDProbeBytes+64<<10 {
		t.Fatalf("read %d bytes of an endless body", endless.read)
	}
	id, code, _ := decodeError(t, rec.Body.String())
	if id != nil || code != -50300 || rec.Header().Get("Connection") != "close" {
		t.Fatalf("id %v code %d header %v", id, code, rec.Header())
	}
	// A body that fails midway is not taken for whole.
	broken := &bodyCapture{ReadCloser: io.NopCloser(io.MultiReader(strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`), iotestErr{}))}
	if _, whole := broken.complete(httptest.NewRecorder()); whole {
		t.Fatal("a broken body is whole")
	}
}

// iotestErr fails every read.
type iotestErr struct{}

func (iotestErr) Read([]byte) (int, error) { return 0, errors.New("connection reset") }

func TestErrorBody_NullIDWhenUnknown(t *testing.T) {
	got := string(errorBody(nil, codeParseError, "Parse error"))
	if got != `{"jsonrpc":"2.0","id":null,"error":{"code":-32700,"message":"Parse error"}}`+"\n" {
		t.Fatalf("errorBody = %q", got)
	}
}

func TestRPCErrorWriter_ConvertsPlainTextErrors(t *testing.T) {
	tests := []struct {
		name   string
		status int
		text   string
		body   string
		code   int
		id     any
	}{
		{"not JSON", http.StatusBadRequest, "malformed payload: invalid character", `{nope`, codeParseError, nil},
		{"JSON that is not a message", http.StatusBadRequest, "malformed payload: missing method", `{"a":1}`, codeInvalidRequest, nil},
		{"not JSON, too large to check", http.StatusBadRequest, "malformed payload: invalid character 'x'", "{" + strings.Repeat("x", 5000), codeParseError, nil},
		{"truncated JSON, too large to check", http.StatusBadRequest, "malformed payload: unexpected end of JSON input", `{"a":"` + strings.Repeat("x", 5000), codeParseError, nil},
		{"too large JSON that is not a message", http.StatusBadRequest, "malformed payload: missing method", `{"a":"` + strings.Repeat("x", 5000) + `"}`, codeInvalidRequest, nil},
		{"an unknown method", http.StatusBadRequest, `JSON RPC not handled: "x" unsupported`, `{"jsonrpc":"2.0","id":2,"method":"x"}`, codeMethodNotFound, float64(2)},
		{"an invalid request", http.StatusBadRequest, "invalid request: missing id", `{"jsonrpc":"2.0","method":"ping"}`, codeInvalidRequest, nil},
		{"a batch", http.StatusBadRequest, "JSON-RPC batching is not supported in 2025-06-18 and later", `[]`, codeInvalidRequest, nil},
		{"an empty body", http.StatusBadRequest, "POST requires a non-empty body", ``, codeInvalidRequest, nil},
		{"another 400", http.StatusBadRequest, "Accept must contain both", `{"jsonrpc":"2.0","id":"q","method":"ping"}`, -40000, "q"},
		{"a 403", http.StatusForbidden, "Forbidden: invalid Host header", ``, -40300, nil},
		{"an empty text", http.StatusConflict, "", ``, -40900, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			w := &rpcErrorWriter{ResponseWriter: rec, body: &bodyCapture{ReadCloser: io.NopCloser(strings.NewReader(tt.body))}}
			_, _ = io.ReadAll(w.body)
			http.Error(w, tt.text, tt.status)
			if rec.Body.Len() != 0 {
				t.Fatalf("the plain text went out: %q", rec.Body.String())
			}
			w.finish()
			if rec.Code != tt.status || rec.Header().Get("Content-Type") != "application/json" || rec.Header().Get("X-Content-Type-Options") != "nosniff" {
				t.Fatalf("%d %v", rec.Code, rec.Header())
			}
			id, code, msg := decodeError(t, rec.Body.String())
			want := tt.text
			if want == "" {
				want = http.StatusText(tt.status)
			}
			if code != tt.code || id != tt.id || msg != want {
				t.Fatalf("id %v code %d message %q", id, code, msg)
			}
		})
	}
}

func TestRPCErrorWriter_LongErrorTextBounded(t *testing.T) {
	rec := httptest.NewRecorder()
	w := &rpcErrorWriter{ResponseWriter: rec}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusBadRequest)
	for range 3 {
		if n, err := w.Write([]byte(strings.Repeat("é", maxErrorTextBytes/2))); err != nil || n != maxErrorTextBytes {
			t.Fatalf("Write = %d %v", n, err)
		}
	}
	w.finish()
	_, _, msg := decodeError(t, rec.Body.String())
	if len(msg) > maxErrorTextBytes || !strings.HasPrefix(msg, "éé") {
		t.Fatalf("message of %d bytes", len(msg))
	}
}

func TestRPCErrorWriter_PassesThroughWhatIsNotAPlainTextError(t *testing.T) {
	tests := []struct {
		name        string
		status      int
		contentType string
	}{
		{"an event stream", http.StatusOK, "text/event-stream"},
		{"an accepted notification", http.StatusAccepted, ""},
		{"a deleted session", http.StatusNoContent, ""},
		{"an unknown session", http.StatusNotFound, "text/plain; charset=utf-8"},
		{"an error already in JSON", http.StatusBadRequest, "application/json"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			var seen int
			w := &rpcErrorWriter{ResponseWriter: rec, onHeader: func(status int, _ http.Header) { seen = status }}
			if tt.contentType != "" {
				w.Header().Set("Content-Type", tt.contentType)
			}
			w.WriteHeader(tt.status)
			w.WriteHeader(http.StatusTeapot) // ignored, as net/http does
			_, _ = io.WriteString(w, "payload")
			w.finish()
			if rec.Code != tt.status || rec.Body.String() != "payload" || seen != tt.status {
				t.Fatalf("%d %q (onHeader saw %d)", rec.Code, rec.Body.String(), seen)
			}
		})
	}
}

func TestRPCErrorWriter_FlushesThroughResponseController(t *testing.T) {
	rec := httptest.NewRecorder()
	w := &rpcErrorWriter{ResponseWriter: rec}
	if err := http.NewResponseController(w).Flush(); err != nil {
		t.Fatal(err)
	}
	if !rec.Flushed || rec.Code != http.StatusOK {
		t.Fatalf("flushed %v, code %d", rec.Flushed, rec.Code)
	}
	if w.Unwrap() != rec {
		t.Fatal("Unwrap does not return the underlying writer")
	}
	// Deadlines reach the connection through Unwrap.
	if err := http.NewResponseController(w).SetWriteDeadline(time.Time{}); !errors.Is(err, http.ErrNotSupported) {
		t.Fatalf("SetWriteDeadline on a recorder = %v, want ErrNotSupported from the recorder itself", err)
	}

	// An intercepted error is not flushed before it is rewritten.
	rec = httptest.NewRecorder()
	w = &rpcErrorWriter{ResponseWriter: rec}
	w.Header().Set("Content-Type", "text/plain")
	w.WriteHeader(http.StatusBadRequest)
	if err := w.FlushError(); err != nil || rec.Flushed {
		t.Fatalf("flush of an intercepted error: %v, flushed %v", err, rec.Flushed)
	}
	w.finish()
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("code %d", rec.Code)
	}
}

func TestRPCErrorWriter_WriteWithoutHeaderIs200(t *testing.T) {
	rec := httptest.NewRecorder()
	w := &rpcErrorWriter{ResponseWriter: rec}
	_, _ = io.WriteString(w, "x")
	if rec.Code != http.StatusOK || rec.Body.String() != "x" {
		t.Fatalf("%d %q", rec.Code, rec.Body.String())
	}
}

func TestBodyCapture_ReadsTheRestForTheID(t *testing.T) {
	c := &bodyCapture{ReadCloser: io.NopCloser(strings.NewReader(`{"jsonrpc":"2.0","id":4,"method":"ping"}`))}
	body, ok := c.complete(httptest.NewRecorder())
	if !ok || requestID(body) == nil {
		t.Fatalf("complete = %q %v", body, ok)
	}
	var nilCapture *bodyCapture
	if _, ok = nilCapture.complete(nil); ok {
		t.Fatal("a nil capture is complete")
	}
	big := &bodyCapture{ReadCloser: io.NopCloser(strings.NewReader(strings.Repeat(" ", maxIDProbeBytes+10)))}
	if _, ok = big.complete(httptest.NewRecorder()); ok {
		t.Fatal("a body over the probe limit is complete")
	}
}

func TestRequestID_OnlyForRequests(t *testing.T) {
	tests := []struct {
		body string
		want string
	}{
		{`{"jsonrpc":"2.0","id":1,"method":"ping"}`, "1"},
		{`{"jsonrpc":"2.0","id":"x","method":"ping"}`, `"x"`},
		{`{"jsonrpc":"2.0","method":"ping"}`, ""},
		{`{"jsonrpc":"2.0","id":1,"result":{}}`, ""},
		{`[{"jsonrpc":"2.0","id":1,"method":"ping"}]`, ""},
		{`nope`, ""},
		{`{"jsonrpc":"2.0","id":0,"method":""}0`, ""},
		{` {"jsonrpc":"2.0","id":2,"method":"x"} {"jsonrpc":"2.0","id":3,"method":"y"}`, ""},
	}
	for _, tt := range tests {
		if got := string(requestID([]byte(tt.body))); got != tt.want {
			t.Errorf("requestID(%s) = %q, want %q", tt.body, got, tt.want)
		}
	}
}
