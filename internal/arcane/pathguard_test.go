// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package arcane_test

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
)

func TestHasDotSegment_Table(t *testing.T) {
	tests := []struct {
		text    string
		found   bool
		name    string
		decoded bool
	}{
		{text: "..", found: true, name: ".."},
		{text: ".", found: true, name: "."},
		{text: "a/../b", found: true, name: ".."},
		{text: `a\..\b`, found: true, name: ".."},
		{text: "a/./b", found: true, name: "."},
		{text: "/agents/0/volumes/..", found: true, name: ".."},
		{text: "../", found: true, name: ".."},
		{text: "%2e%2e", found: true, name: "..", decoded: true},
		{text: "%2E%2e/x", found: true, name: "..", decoded: true},
		{text: "%2e%2e%2f", found: true, name: "..", decoded: true},
		{text: "%2E", found: true, name: ".", decoded: true},
		{text: "a%2F..%2Fb", found: true, name: "..", decoded: true},
		{text: "a%2f.%2fb", found: true, name: ".", decoded: true},
		{text: "a%5C..%5cb", found: true, name: "..", decoded: true},
		{text: ".%2e", found: true, name: "..", decoded: true},
		{text: "%zz/..%2Fx", found: true, name: "..", decoded: true},
		// A dot inside a component names a resource.
		{text: "library/nginx:latest"},
		{text: "library%2Fnginx:latest"},
		{text: "sha256:0123abcd"},
		{text: "v1.2"},
		{text: "..a"},
		{text: "a.."},
		{text: "a..b"},
		{text: "..."},
		{text: ".hidden"},
		{text: "/debug/pprof/"},
		{text: ""},
		{text: "%252e%252e"},
		{text: "%2e%2e%2e"},
		{text: "%2ex"},
	}
	for _, tt := range tests {
		t.Run(tt.text, func(t *testing.T) {
			seg, found := arcane.HasDotSegment(tt.text)
			if found != tt.found || seg.Name != tt.name || seg.Decoded != tt.decoded {
				t.Fatalf("HasDotSegment(%q) = %+v, %v, want {%q %v}, %v", tt.text, seg, found, tt.name, tt.decoded, tt.found)
			}
		})
	}
}

func TestDotSegment_String(t *testing.T) {
	if got := (arcane.DotSegment{Name: ".."}).String(); got != `".."` {
		t.Fatalf("plain = %s", got)
	}
	if got := (arcane.DotSegment{Name: ".", Decoded: true}).String(); got != `"." once percent-decoded` {
		t.Fatalf("decoded = %s", got)
	}
}

func TestCheckPath_Message(t *testing.T) {
	if err := arcane.CheckPath("/agents/0/volumes/v1.2"); err != nil {
		t.Fatalf("allowed path refused: %v", err)
	}
	err := arcane.CheckPath("/agents/0/volumes/%2e%2e")
	if !errors.Is(err, arcane.ErrDotSegment) {
		t.Fatalf("err = %v, want ErrDotSegment", err)
	}
	want := `arcane: dot segment refused, nothing was sent to Arcane: the request path has the segment ".." once percent-decoded`
	if err.Error() != want {
		t.Fatalf("message\n got %s\nwant %s", err, want)
	}
}

// TestDo_DotSegmentPath_RefusedBeforeSending covers every way out of the
// client: Do (and JSON through it) with an API key or a session, streamed or
// not, and a WebSocket dial. Nothing reaches the server, not even a login.
func TestDo_DotSegmentPath_RefusedBeforeSending(t *testing.T) {
	paths := []string{
		"/agents/0/volumes/..",
		"/agents/0/images/.",
		"/agents/0/images/a%2F..%2Fb",
		"/agents/0/images/%2E%2e",
		"/webhooks/trigger/..",
	}
	clients := map[string]arcane.Options{
		"api key": {APIKey: "k"},
		"session": {Username: "u", Password: "p"},
	}
	for name, opts := range clients {
		for _, p := range paths {
			t.Run(name+" "+p, func(t *testing.T) {
				f := newFake(t)
				opts.BaseURL = f.srv.URL
				c := mustClient(t, opts)
				for _, stream := range []bool{false, true} {
					err := doErr(c, arcane.Request{Method: http.MethodDelete, Path: p, Stream: stream})
					if !errors.Is(err, arcane.ErrDotSegment) {
						t.Fatalf("Do stream=%v: err = %v, want ErrDotSegment", stream, err)
					}
				}
				if err := c.JSON(context.Background(), arcane.Request{Path: p}, nil); !errors.Is(err, arcane.ErrDotSegment) {
					t.Fatalf("JSON: err = %v, want ErrDotSegment", err)
				}
				conn, err := c.DialWebSocket(context.Background(), p, url.Values{"follow": {"true"}}, false)
				if conn != nil || !errors.Is(err, arcane.ErrDotSegment) {
					t.Fatalf("DialWebSocket: conn %v err %v, want ErrDotSegment", conn, err)
				}
				f.mu.Lock()
				n := len(f.requests)
				f.mu.Unlock()
				if n != 0 {
					t.Fatalf("%d requests reached the server", n)
				}
			})
		}
	}
}

func TestDo_DottedComponents_Sent(t *testing.T) {
	f := newFake(t)
	c := mustClient(t, arcane.Options{BaseURL: f.srv.URL, APIKey: "k"})
	for _, p := range []string{"/agents/0/images/v1.2", "/agents/0/images/..a", "/agents/0/images/a..b", "/agents/0/images/%252e%252e"} {
		doOK(t, c, arcane.Request{Path: p})
		if got := f.last().Raw; got != "/api"+p {
			t.Fatalf("sent %q, want %q", got, "/api"+p)
		}
	}
}

// FuzzHasDotSegment checks the rule against a reading through
// url.PathUnescape: on text that decodes, a dot segment is found exactly when
// one is a component of the text or of its decoded form, split on "/" and
// "\". Whatever the text, a reported segment is "." or "..", and one found in
// the text as written is reported as not decoded.
func FuzzHasDotSegment(f *testing.F) {
	for _, s := range []string{"..", ".", "a/../b", `a\..\b`, "%2e%2e", "%2E%2e/x", "%2e%2e%2f", "%zz/..%2Fx", "%252e", "v1.2", "..a", "a..b", "library/nginx:latest", "sha256:ab", ""} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, text string) {
		seg, found := arcane.HasDotSegment(text)
		if found && seg.Name != "." && seg.Name != ".." {
			t.Fatalf("%q: segment %q", text, seg.Name)
		}
		plain := oracleDot(text)
		if plain && (!found || seg.Decoded) {
			t.Fatalf("%q: written dot segment reported as %+v, %v", text, seg, found)
		}
		decoded, err := url.PathUnescape(text)
		if err != nil {
			return
		}
		if want := plain || oracleDot(decoded); found != want {
			t.Fatalf("%q (decoded %q): found %v, want %v", text, decoded, found, want)
		}
	})
}

func oracleDot(s string) bool {
	for _, c := range strings.FieldsFunc(s, func(r rune) bool { return r == '/' || r == '\\' }) {
		if c == "." || c == ".." {
			return true
		}
	}
	return false
}
