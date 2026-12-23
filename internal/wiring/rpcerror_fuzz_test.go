// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package wiring

import (
	"bytes"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// refusal is a decoded JSON-RPC error body.
type refusal struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Error   struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// refuse runs RefuseWithID on a POST with body and decodes the answer,
// checking its envelope: the status, the JSON headers, one newline-terminated
// JSON-RPC error with the transport code and the message as JSON spells it.
func refuse(t *testing.T, body []byte, message string) refusal {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp", bytes.NewReader(body))
	RefuseWithID(rec, req, http.StatusForbidden, message)
	if rec.Code != http.StatusForbidden || rec.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("status %d, headers %v", rec.Code, rec.Header())
	}
	raw := rec.Body.Bytes()
	if !bytes.HasSuffix(raw, []byte("\n")) || bytes.Count(raw, []byte("\n")) != 1 {
		t.Fatalf("the answer is not one line: %q", raw)
	}
	var r refusal
	if err := json.Unmarshal(raw, &r); err != nil || r.JSONRPC != "2.0" {
		t.Fatalf("the answer is not a JSON-RPC error: %q", raw)
	}
	if r.Error.Code != transportCode(http.StatusForbidden) {
		t.Fatalf("code %d", r.Error.Code)
	}
	if want := jsonString(message); r.Error.Message != want {
		t.Fatalf("message %q, want %q", r.Error.Message, want)
	}
	return r
}

// jsonString is s as encoding/json writes it back: each byte of invalid
// UTF-8 becomes U+FFFD.
func jsonString(s string) string {
	data, err := json.Marshal(s)
	if err != nil {
		panic(err) // a string always encodes
	}
	var out string
	if err = json.Unmarshal(data, &out); err != nil {
		panic(err)
	}
	return out
}

// FuzzRefuseWithID checks that a refusal of an arbitrary body is always a
// well-formed JSON-RPC error, and that an id it carries is the id of the
// body, read from a body within the probe limit that is a request (it has a
// method): the same string, or the same integer.
func FuzzRefuseWithID(f *testing.F) {
	for _, body := range []string{
		`{"jsonrpc":"2.0","id":7,"method":"ping"}`,
		` {"jsonrpc":"2.0","id":"a-1","method":"ping"} `,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`[{"jsonrpc":"2.0","id":1,"method":"ping"}]`,
		`{nope`,
		`{"jsonrpc":"2.0","id":1,"result":{}}`,
		`{"jsonrpc":"2.0","id":1.5,"method":"ping"}`,
		`{"jsonrpc":"2.0","id":-0,"method":"ping"}`,
		`{"jsonrpc":"2.0","id":1e3,"method":"ping"}`,
		`{"jsonrpc":"2.0","id":{},"method":"ping"}`,
		`{"jsonrpc":"2.0","id":"\u00e9\ud800","method":"ping"}`,
		`{"jsonrpc":"2.0","ID":3,"Method":"ping"}`,
		`{"jsonrpc":"2.0","id":1,"id":2,"method":"ping"}`,
		`{"jsonrpc":"2.0","id":3,"method":"ping","params":{"x":"` + strings.Repeat("a", maxIDProbeBytes) + `"}}`,
		"",
	} {
		f.Add([]byte(body), "no")
	}
	f.Add([]byte(`{"jsonrpc":"2.0","id":2,"method":"x"}`), "session \"x\" belongs to another key\n\xff")
	f.Fuzz(func(t *testing.T, body []byte, message string) {
		r := refuse(t, body, message)
		if string(r.ID) == "null" {
			return
		}
		if len(body) > maxIDProbeBytes {
			t.Fatalf("id %s read from a body over the probe limit", r.ID)
		}
		var members map[string]json.RawMessage
		if json.Unmarshal(bytes.TrimSpace(body), &members) != nil || members["method"] == nil {
			t.Fatalf("id %s read from %q, which is not a request", r.ID, body)
		}
		var got, sent any
		if json.Unmarshal(r.ID, &got) != nil || json.Unmarshal(members["id"], &sent) != nil {
			t.Fatalf("id %s or the body's id %s does not decode", r.ID, members["id"])
		}
		switch g := got.(type) {
		case string:
			if g != sent {
				t.Fatalf("id %q, the body has %s", g, members["id"])
			}
		case float64:
			n, isNumber := sent.(float64)
			if !isNumber || g != math.Trunc(g) {
				t.Fatalf("id %s for the body's id %s", r.ID, members["id"])
			}
			// The SDK holds integer ids: an integral id within float64's
			// exact range comes back as it was sent.
			if n == math.Trunc(n) && math.Abs(n) <= 1<<53 && g != n {
				t.Fatalf("id %s, the body has %s", r.ID, members["id"])
			}
		default:
			t.Fatalf("id %s is neither a string nor a number", r.ID)
		}
	})
}

// FuzzRefuseWithID_RoundTrip builds a JSON-RPC request with a string or an
// integer id and checks that a refusal carries exactly that id whenever the
// body fits the probe.
func FuzzRefuseWithID_RoundTrip(f *testing.F) {
	f.Add("a-1", int64(0), false, "ping", "")
	f.Add("", int64(7), true, "tools/call", `{"name":"arcane_find_action","arguments":{"query":"logs"}}`)
	f.Add("", int64(-1<<53), true, "initialize", `{"protocolVersion":"2025-11-25"}`)
	f.Add("\u2028\"\\", int64(0), false, "", `[1,2]`)
	f.Add("x", int64(0), false, "ping", strings.Repeat(" ", maxIDProbeBytes))
	f.Fuzz(func(t *testing.T, sid string, nid int64, numeric bool, method, params string) {
		var id any = sid
		if numeric {
			if nid > 1<<53 || nid < -1<<53 {
				t.Skip("an id float64 cannot hold exactly; the SDK decodes ids as float64")
			}
			id = nid
		}
		msg := map[string]any{"jsonrpc": "2.0", "id": id, "method": method}
		if json.Valid([]byte(params)) {
			msg["params"] = json.RawMessage(params)
		}
		body, err := json.Marshal(msg)
		if err != nil {
			t.Fatal(err)
		}
		r := refuse(t, body, "refused")
		if len(body) > maxIDProbeBytes {
			if string(r.ID) != "null" {
				t.Fatalf("id %s from a body over the probe limit", r.ID)
			}
			return
		}
		var want any = jsonString(sid)
		if numeric {
			want = float64(nid)
		}
		var got any
		if json.Unmarshal(r.ID, &got) != nil || got != want {
			t.Fatalf("id %s, want %v (body %s)", r.ID, want, body)
		}
	})
}
