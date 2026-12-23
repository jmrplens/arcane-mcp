// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package livestream_test

import (
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools/livestream"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// FuzzReadSSE reads an arbitrary event stream and checks every event: a
// data member, an event name only when one was given (trimmed, never
// empty), no more events than the limit, and the stop reason that matches
// the limits.
func FuzzReadSSE(f *testing.F) {
	for _, seed := range []string{
		sseBody,
		"data: {\"a\":1}\n\n",
		"event:  spaced  \ndata:no space\ndata:  two spaces\n\n",
		"data: unterminated",
		"event: lonely\n\n: only a comment\n\n",
		"data: x\r\n\r\ndata: y\r\n",
		"data: \"str\"\ndata: [1]\n\nretry: 10\nid: 7\n\n",
	} {
		f.Add([]byte(seed), uint8(100), uint16(0))
	}
	f.Add([]byte(sseBody), uint8(1), uint16(5))
	f.Fuzz(func(t *testing.T, body []byte, maxEvents uint8, maxBytes uint16) {
		limit := int(maxEvents%20) + 1
		byteLimit := int64(maxBytes)
		if byteLimit == 0 {
			byteLimit = toolutil.DefaultMaxDownloadBytes
		}
		events, reason := livestream.ReadSSE(strings.NewReader(string(body)), limit, byteLimit)
		if len(events) > limit {
			t.Fatalf("%d events over a limit of %d", len(events), limit)
		}
		for _, e := range events {
			checkEvent(t, e)
		}
		switch reason {
		case toolutil.StopMaxMessages:
			if len(events) != limit {
				t.Fatalf("stopped on the event limit with %d of %d", len(events), limit)
			}
		case toolutil.StopMaxBytes, toolutil.StopClosed:
		default:
			t.Fatalf("stop reason %q", reason)
		}
	})
}

// checkEvent checks one collected event: an object with data, and an event
// name only when one was given, trimmed and not empty.
func checkEvent(t *testing.T, e any) {
	t.Helper()
	ev, ok := e.(map[string]any)
	if !ok {
		t.Fatalf("event %v is not an object", e)
	}
	if _, ok = ev["data"]; !ok {
		t.Fatalf("event %v has no data", ev)
	}
	if name, has := ev["event"]; has {
		if s, isString := name.(string); !isString || s == "" || s != strings.TrimSpace(s) {
			t.Fatalf("event name %q", name)
		}
	}
}

// FuzzReadSSE_RoundTrip writes one named event with a (multi-line) payload,
// after a comment, followed by a second event, and checks they come back:
// the payload as sent (decoded when it is JSON), the name trimmed.
func FuzzReadSSE_RoundTrip(f *testing.F) {
	f.Add("dashboard", `{"containers":3}`, "heartbeat")
	f.Add("  ", "line one\nline two", "")
	f.Add("x", " leading space\n\nblank line inside", "c")
	f.Add("e", `[1,"two"]`, "")
	f.Fuzz(func(t *testing.T, name, payload, comment string) {
		if strings.ContainsAny(name+comment, "\r\n") || strings.Contains(payload, "\r") {
			t.Skip("line breaks inside a field are framing")
		}
		var b strings.Builder
		b.WriteString(":" + comment + "\nevent:" + name + "\n")
		for line := range strings.SplitSeq(payload, "\n") {
			b.WriteString("data: " + line + "\n")
		}
		b.WriteString("\ndata: second\n\n")
		events, reason := livestream.ReadSSE(strings.NewReader(b.String()), 10, toolutil.DefaultMaxDownloadBytes)
		if reason != toolutil.StopClosed || len(events) != 2 {
			t.Fatalf("%d events, %s, from %q", len(events), reason, b.String())
		}
		var want any = payload
		var decoded any
		if json.Unmarshal([]byte(payload), &decoded) == nil {
			want = decoded
		}
		first, _ := events[0].(map[string]any)
		if !reflect.DeepEqual(first["data"], want) {
			t.Fatalf("data %#v, want %#v", first["data"], want)
		}
		if trimmed := strings.TrimSpace(name); trimmed != "" && first["event"] != trimmed || trimmed == "" && first["event"] != nil {
			t.Fatalf("event %v for name %q", first["event"], name)
		}
		if second, _ := events[1].(map[string]any); second["data"] != "second" || second["event"] != nil {
			t.Fatalf("second event %v", second)
		}
	})
}

// FuzzDecodeLogLine checks that a log frame always yields a message, never
// a sequence number, and that a frame that is not a JSON object with a
// message is the message itself.
func FuzzDecodeLogLine(f *testing.F) {
	for _, seed := range []string{
		`{"message":"hello","seq":3,"timestamp":"2024-01-01T00:00:00Z","service":"web"}`,
		`{"msg":"no message key"}`,
		`plain text line`,
		`{"message":null}`,
		`["message"]`,
		"\x1b[31mred\x1b[0m\r\n",
	} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, frame []byte) {
		line := livestream.DecodeLogLine(frame)
		if _, ok := line["message"]; !ok {
			t.Fatalf("no message in %v", line)
		}
		if _, ok := line["seq"]; ok {
			t.Fatalf("seq kept in %v", line)
		}
		var obj map[string]any
		if json.Unmarshal(frame, &obj) == nil {
			if _, has := obj["message"]; has {
				return
			}
		}
		if len(line) != 1 || line["message"] != string(frame) {
			t.Fatalf("frame %q decoded as %v", frame, line)
		}
	})
}

// FuzzStripANSI checks that stripping terminal sequences is idempotent (no
// sequence is left, or formed by what was removed) and keeps every line
// break.
func FuzzStripANSI(f *testing.F) {
	for _, seed := range []string{
		"\x1b[1;31mred\x1b[0m \x1b]0;title\x07plain \x1b(Bdone",
		"\x1b[?2004h\x1b[K\r\n",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, s string) {
		got := livestream.StripANSI(s)
		if again := livestream.StripANSI(got); again != got {
			t.Fatalf("StripANSI(%q) = %q, which still strips to %q", s, got, again)
		}
		if strings.Count(got, "\n") != strings.Count(s, "\n") {
			t.Fatalf("StripANSI(%q) = %q lost a line break", s, got)
		}
	})
}

// FuzzParseExec_RoundTrip frames output and an exit status between the
// markers, with terminal noise around them, and checks parseExec returns
// them: the output without carriage returns, terminal sequences or
// trailing line breaks, and the status.
func FuzzParseExec_RoundTrip(f *testing.F) {
	f.Add("noise", "out\r\n", int32(0), "exit\r\n")
	f.Add("", "", int32(-1), "\x1b[0m")
	f.Fuzz(func(t *testing.T, noise, output string, code int32, after string) {
		if strings.Contains(noise+output+after, "__ARCANE_MCP_") {
			t.Skip("the markers carry a nonce no output contains")
		}
		b, e := begin("n1"), end("n1")
		raw := noise + "\r\n" + b + "\r\n" + output + "\r\n" + e + ":" + strconv.Itoa(int(code)) + "\r\n" + after
		got, gotCode, complete := livestream.ParseExec(raw, b, e)
		want := strings.TrimRight(strings.ReplaceAll(livestream.StripANSI(output), "\r", ""), "\n")
		if !complete || gotCode != int(code) || got != want {
			t.Fatalf("ParseExec = %q, %d, %v; want %q, %d, true (raw %q)", got, gotCode, complete, want, code, raw)
		}
	})
}
