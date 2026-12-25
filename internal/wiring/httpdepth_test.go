// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package wiring

import (
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// deepCall is a tools/call whose message nests depth levels: the message,
// params and arguments, then arrays. Its id comes before the deep part.
func deepCall(id, depth int) string {
	return fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":"whoami","arguments":{"x":%s%s}}}`,
		id, strings.Repeat("[", depth-3), strings.Repeat("]", depth-3))
}

func TestJSONDepth_BatchesAndChunks(t *testing.T) {
	msg := func(depth int) string { return deepCall(1, depth) }
	tests := []struct {
		name string
		body string
		want bool
	}{
		{"a message at the limit", msg(MaxJSONDepth), false},
		{"a message past it", msg(MaxJSONDepth + 1), true},
		{"a batch of messages at the limit", "[" + msg(MaxJSONDepth) + "," + msg(MaxJSONDepth) + "]", false},
		{"a batch with one past it", " \n[" + msg(MaxJSONDepth) + "," + msg(MaxJSONDepth+1) + "]", true},
		{"a batch after every kind of blank", " \t\r\n[" + msg(MaxJSONDepth) + "]", false},
		{"a leading array counts as a batch", strings.Repeat("[", MaxJSONDepth+1), false},
		{"one level more", strings.Repeat("[", MaxJSONDepth+2), true},
		{"brackets in strings", `{"a":"` + strings.Repeat("[", 500) + `"}`, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := exceedsMessageDepth([]byte(tt.body), MaxJSONDepth); got != tt.want {
				t.Fatalf("whole: %v, want %v", got, tt.want)
			}
			// Fed a byte at a time, the answer is the same.
			d := newJSONDepth(MaxJSONDepth)
			got := false
			for i := range len(tt.body) {
				got = d.scan([]byte{tt.body[i]})
			}
			if got != tt.want {
				t.Fatalf("by bytes: %v, want %v", got, tt.want)
			}
		})
	}
}

func TestLeadingID(t *testing.T) {
	tests := []struct {
		head string
		want string
	}{
		{`{"jsonrpc":"2.0","id":7,"method":"x","params":{"a":[[[`, "7"},
		{`{"jsonrpc":"2.0","id":"abc","params":[[`, `"abc"`},
		{`{"jsonrpc":"2.0","meta":{"k":[1,2]},"id":-3.5,"params":[[`, "-3.5"},
		{`{"jsonrpc":"2.0","params":[[[`, ""},
		{`{"id":null}`, ""},
		{`{"id":{"x":1}}`, ""},
		{`[{"id":1}]`, ""},
		{`not json`, ""},
		{`{"id"`, ""},
		{`{"a":`, ""},
		{`{"id":true}`, ""},
	}
	for _, tt := range tests {
		if got := string(leadingID([]byte(tt.head))); got != tt.want {
			t.Errorf("leadingID(%s) = %q, want %q", tt.head, got, tt.want)
		}
	}
}

// A POST past MaxJSONDepth is refused with 400 and -40000, its id kept, on
// the stateful and the stateless transport, with or without the rate limit
// (whose look ahead reads the body first); at the limit it reaches the
// server.
func TestHTTPHandler_DeepBodyRefused(t *testing.T) {
	tests := []struct {
		name string
		opts HTTPOptions
	}{
		{"stateful", HTTPOptions{}},
		{"stateful with a rate limit", HTTPOptions{RateLimitRPS: 100, RateLimitBurst: 100}},
		{"stateless", HTTPOptions{Stateless: true}},
		{"stateless with a rate limit", HTTPOptions{Stateless: true, RateLimitRPS: 100, RateLimitBurst: 100}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, url := newTestHandler(t, newTestBackend(), tt.opts)
			header := keyHeader("a")
			if tt.opts.Stateless {
				header["MCP-Protocol-Version"] = protocolVersion
			} else {
				header = on(header, open(t, url, header))
			}
			deep := send(t, http.MethodPost, url, deepCall(7, MaxJSONDepth+1), header)
			if deep.status != http.StatusBadRequest || deep.errorCode(t) != -40000 || deep.rpc(t)["id"] != float64(7) ||
				!strings.Contains(deep.body, "deeper than 100 levels") {
				t.Fatalf("deep call: %d %q", deep.status, deep.body)
			}
			batch := send(t, http.MethodPost, url, "["+deepCall(8, MaxJSONDepth+1)+"]", header)
			if batch.status != http.StatusBadRequest || batch.errorCode(t) != -40000 || batch.rpc(t)["id"] != nil {
				t.Fatalf("deep batch: %d %q", batch.status, batch.body)
			}
			ok := send(t, http.MethodPost, url, deepCall(9, MaxJSONDepth), header)
			if strings.Contains(ok.body, "-40000") {
				t.Fatalf("a call at the limit was refused: %d %q", ok.status, ok.body)
			}
			okBatch := send(t, http.MethodPost, url, "["+deepCall(10, MaxJSONDepth)+"]", maps.Clone(header))
			if strings.Contains(okBatch.body, "-40000") {
				t.Fatalf("a batch at the limit was refused: %d %q", okBatch.status, okBatch.body)
			}
		})
	}
}

// The refusal closes the connection (the rest of the body is not read), and
// limitDepth leaves bodiless requests alone.
func TestRefuseTooDeep_ClosesAndLimitDepthSkips(t *testing.T) {
	rec := httptest.NewRecorder()
	refuseTooDeep(rec, &depthBody{head: []byte(`{"id":"q","params":[[`)})
	if rec.Code != http.StatusBadRequest || rec.Header().Get("Connection") != "close" || !strings.Contains(rec.Body.String(), `"id":"q"`) {
		t.Fatalf("%d %v %s", rec.Code, rec.Header(), rec.Body.String())
	}
	for _, r := range []*http.Request{
		httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/mcp", http.NoBody),
		httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp", http.NoBody),
	} {
		if limitDepth(r) != r {
			t.Errorf("%s with no body was wrapped", r.Method)
		}
		if _, deep := tooDeep(r); deep {
			t.Errorf("%s is too deep", r.Method)
		}
	}
	// A read after the bound was passed keeps failing.
	b := &depthBody{ReadCloser: httptestBody(strings.Repeat("[", MaxJSONDepth+2)), depth: newJSONDepth(MaxJSONDepth)}
	buf := make([]byte, 4096)
	if _, err := b.Read(buf); !errors.Is(err, errBodyTooDeep) {
		t.Fatalf("first read: %v", err)
	}
	if _, err := b.Read(buf); !errors.Is(err, errBodyTooDeep) {
		t.Fatalf("second read: %v", err)
	}
}

// The refusal echoes the id only when the cut head names a string or
// number id at the top level of one object; anything else is null.
func TestRefuseTooDeep_EchoesOnlyALeadingID(t *testing.T) {
	tests := []struct {
		name, head, id string
	}{
		{"string id", `{"jsonrpc":"2.0","id":"q","params":[[`, `"q"`},
		{"number id after a skipped member", `{"jsonrpc":"2.0","method":"tools/call","id":12,"params":[[`, `12`},
		{"id after the cut", `{"jsonrpc":"2.0","params":[[[`, `null`},
		{"object id", `{"id":{"a":[[`, `null`},
		{"id cut at its value", `{"id":`, `null`},
		{"null id", `{"id":null,"params":[[`, `null`},
		{"a batch", `[{"id":1,"params":[[`, `null`},
		{"not a key", `{1:[[`, `null`},
		{"one object without an id, then more", `{"method":"x"}[[[`, `null`},
		{"not JSON", `}`, `null`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			refuseTooDeep(rec, &depthBody{head: []byte(tt.head)})
			if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"id":`+tt.id+`,`) {
				t.Fatalf("%d %s, want id %s", rec.Code, rec.Body.String(), tt.id)
			}
		})
	}
}

// httptestBody is a ReadCloser over s.
func httptestBody(s string) *closer { return &closer{Reader: strings.NewReader(s)} }

type closer struct{ *strings.Reader }

func (*closer) Close() error { return nil }
