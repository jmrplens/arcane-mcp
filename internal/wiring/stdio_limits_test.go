// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package wiring

import (
	"bytes"
	"io"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// nested is a ping whose params nest depth levels of arrays inside the
// message's own two objects (the message and params).
func nested(id string, depth int) string {
	return `{"jsonrpc":"2.0","id":` + id + `,"method":"ping","params":{"x":` +
		strings.Repeat("[", depth-2) + strings.Repeat("]", depth-2) + `}}`
}

func TestExceedsJSONDepth(t *testing.T) {
	tests := []struct {
		name  string
		raw   string
		limit int
		want  bool
	}{
		{"flat", `{"a":1}`, 1, false},
		{"at the limit", `{"a":[{"b":[]}]}`, 4, false},
		{"past the limit", `{"a":[{"b":[[]]}]}`, 4, true},
		{"brackets in a string do not count", `{"a":"[[[[[[{{{{"}`, 2, false},
		{"an escaped quote does not end the string", `{"a":"\"[[[[[["}`, 2, false},
		{"an escaped backslash does end it", `{"a":"\\"}`, 1, false},
		{"siblings do not add up", `[[],[],[],[]]`, 2, false},
		{"malformed closers never undercount the opener", `]]]][[[[`, 3, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := exceedsJSONDepth([]byte(tt.raw), tt.limit); got != tt.want {
				t.Fatalf("exceedsJSONDepth(%s, %d) = %v, want %v", tt.raw, tt.limit, got, tt.want)
			}
		})
	}
}

// A line nesting deeper than MaxStdioJSONDepth is answered with -32600 and
// a null id, never decoded or passed on, and the session goes on; one at the
// limit passes. A deep line that is not JSON is TestNewStdioTransport_DeepMalformedLine_ParseError's.
func TestNewStdioTransport_DeepLineAnsweredSessionGoesOn(t *testing.T) {
	deep := nested("7", MaxStdioJSONDepth+1)
	atLimit := nested("8", MaxStdioJSONDepth)
	var out syncBuffer
	tr, ok := NewStdioTransport(strings.NewReader(deep+"\n"+atLimit+"\n"+ping+"\n"), &out, 0).(*mcp.IOTransport)
	if !ok {
		t.Fatal("not an IOTransport")
	}
	passed, err := io.ReadAll(tr.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if string(passed) != atLimit+"\n"+ping+"\n" {
		t.Fatalf("passed %q", passed)
	}
	got := answers(t, out.String())
	if len(got) != 1 || codeOf(got[0]) != codeInvalidRequest || got[0]["id"] != nil ||
		!strings.Contains(out.String(), "nests JSON deeper than 100 levels") {
		t.Fatalf("answered %q", out.String())
	}
}

// A line past MaxStdioJSONDepth that is not JSON either is answered with
// -32700, as a shallow one is: JSON-RPC keeps -32600 for valid JSON that is
// not a valid request, and json.Valid only scans, so the depth bound still
// keeps the line from being decoded. The session goes on.
func TestNewStdioTransport_DeepMalformedLine_ParseError(t *testing.T) {
	deep := MaxStdioJSONDepth + 1
	for _, tc := range []struct{ name, line string }{
		{"open braces (weekly fuzz run of 2026-11-01)", strings.Repeat("{", deep)},
		{"open brackets", strings.Repeat("[", deep+1)}, // a batch's array is not counted
		{"deep message then garbage", nested("7", deep) + " x"},
		{"deep message cut short", nested("7", deep)[:len(nested("7", deep))-1]},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if !exceedsMessageDepth([]byte(tc.line), MaxStdioJSONDepth) {
				t.Fatalf("%q does not pass the bound", tc.line)
			}
			var out syncBuffer
			tr, ok := NewStdioTransport(strings.NewReader(tc.line+"\n"+ping+"\n"), &out, 0).(*mcp.IOTransport)
			if !ok {
				t.Fatal("not an IOTransport")
			}
			passed, err := io.ReadAll(tr.Reader)
			if err != nil {
				t.Fatal(err)
			}
			if string(passed) != ping+"\n" {
				t.Fatalf("passed %q", passed)
			}
			got := answers(t, out.String())
			if len(got) != 1 || codeOf(got[0]) != codeParseError || got[0]["id"] != nil {
				t.Fatalf("answered %q", out.String())
			}
		})
	}
}

// MaxLineBytes sets the line limit (ARCANE_MCP_STDIO_MAX_LINE_BYTES); zero
// keeps the SDK's 16 MiB.
func TestNewStdioTransportWith_MaxLineBytes(t *testing.T) {
	long := `{"jsonrpc":"2.0","id":3,"method":"ping","params":{"pad":"` + strings.Repeat("p", 200) + `"}}`
	tests := []struct {
		name     string
		maxLine  int
		wantMax  int
		wantLong bool
		wantMsg  string
	}{
		{"default", 0, mcp.DefaultMaxLineLength, true, ""},
		{"small", 100, 100, false, "exceeds the 100 byte limit"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out syncBuffer
			tr, ok := NewStdioTransportWith(bytes.NewReader([]byte(long+"\n"+ping+"\n")), &out, StdioOptions{MaxLineBytes: tt.maxLine}).(*mcp.IOTransport)
			if !ok {
				t.Fatal("not an IOTransport")
			}
			f, ok := tr.Reader.(*stdinFilter)
			if !ok {
				t.Fatal("not a stdinFilter")
			}
			if f.maxLine != tt.wantMax {
				t.Fatalf("maxLine = %d, want %d", f.maxLine, tt.wantMax)
			}
			passed, err := io.ReadAll(tr.Reader)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(passed), long) != tt.wantLong || !strings.HasSuffix(string(passed), ping+"\n") {
				t.Fatalf("passed %q", passed)
			}
			if !strings.Contains(out.String(), tt.wantMsg) {
				t.Fatalf("answered %q", out.String())
			}
		})
	}
}

// A batch's own array is not counted: a batch of messages at the limit
// passes, one with a message past it is refused.
func TestNewStdioTransport_BatchDepthCountsPerMessage(t *testing.T) {
	atLimit := "[" + nested("1", MaxJSONDepth) + "]"
	past := "[" + nested("2", MaxJSONDepth+1) + "]"
	var out syncBuffer
	tr, ok := NewStdioTransport(strings.NewReader(atLimit+"\n"+past+"\n"), &out, 0).(*mcp.IOTransport)
	if !ok {
		t.Fatal("not an IOTransport")
	}
	passed, err := io.ReadAll(tr.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if string(passed) != atLimit+"\n" || !strings.Contains(out.String(), "nests JSON deeper than 100 levels") {
		t.Fatalf("passed %q, answered %q", passed, out.String())
	}
}
