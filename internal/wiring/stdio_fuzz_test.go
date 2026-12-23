// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package wiring

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// FuzzStdioTransport feeds arbitrary stdin to the stdio transport and checks
// the filter's contract line by line:
//
//   - every non-blank input line is either passed to the SDK, trimmed and
//     byte for byte (a batch with notifications as the batch without them
//     and the notifications on lines of their own), or answered with exactly
//     one JSON-RPC error, in order;
//   - an answer is -32700 exactly when the line is not one JSON value, and
//     -32600 otherwise, and carries a null id or the line's own id;
//   - every passed line is one the SDK decodes: reading the transport the
//     way the SDK's session does yields every message and then io.EOF, never
//     an error that would end the session;
//   - with a drain, stdin's end reaches the SDK once every request passed
//     has its answer written.
func FuzzStdioTransport(f *testing.F) {
	for _, seed := range []string{
		ping + "\n" + pingTwo + "\n" + notified + "\n",
		ping + "\r\n" + pingTwo,
		"\n  \n\t" + ping + "  \n\n",
		"[" + ping + "," + notified + "]\n",
		"{this is not json\n" + ping + ping + "\n" + ping + " x\n",
		"42\n" + `{"hello":"world"}` + "\n",
		`{"id":5,"method":"ping"}` + "\n" + `{"jsonrpc":"1.0","id":"s","method":"ping"}` + "\n",
		`{"jsonrpc":"2.0","id":{},"method":"ping"}` + "\n[]\n",
		"[" + ping + `,{"x":1}]` + "\n[" + ping + "," + ping + "]\n",
		"[" + notified + "," + notified + "]\n",
		initLine("2025-11-25") + "\n[" + ping + "]\n",
		initLine("2024-11-05") + "\n[" + ping + "]\n",
		"[" + initLine("2025-03-26") + "]\n[" + ping + "]\n",
		`{"jsonrpc":"2.0","id":0,"method":"initialize","params":{}}` + "\n[" + ping + "]\n",
		`{"jsonrpc":"2.0","id":1,"result":{}}` + "\n" + `{"jsonrpc":"2.0","id":1.5,"method":"x"}` + "\n",
		"\x00\xff\xfe\n\u2028" + ping + "\n",
	} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, input []byte) {
		var out bytes.Buffer
		tr, ok := NewStdioTransport(bytes.NewReader(input), &out, 0).(*mcp.IOTransport)
		if !ok {
			t.Fatal("NewStdioTransport is not an *mcp.IOTransport")
		}
		passedRaw, err := io.ReadAll(tr.Reader)
		if err != nil {
			t.Fatalf("the filter failed: %v", err)
		}
		passed := splitLines(passedRaw)
		answered := splitLines(out.Bytes())
		checkLines(t, input, passed, answered)
		checkEOFOnceAnswered(t, input, passedRaw, passed)

		// The SDK's own read loop over the same input: every passed message
		// arrives, then io.EOF.
		out.Reset()
		conn, err := NewStdioTransport(bytes.NewReader(input), &out, 0).Connect(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = conn.Close() }()
		want := 0
		for _, line := range passed {
			want += messagesIn(t, line)
		}
		for got := 0; ; got++ {
			_, err = conn.Read(t.Context())
			if errors.Is(err, io.EOF) {
				if got != want {
					t.Fatalf("the SDK read %d messages, the filter passed %d", got, want)
				}
				return
			}
			if err != nil {
				t.Fatalf("the SDK ended the session after %d messages: %v\npassed: %q", got, err, passedRaw)
			}
		}
	})
}

// checkEOFOnceAnswered runs input through a transport that holds stdin's
// end for the answers owed: once everything is passed and an answer to every
// passed request is written, the EOF arrives.
func checkEOFOnceAnswered(t *testing.T, input, passedRaw []byte, passed [][]byte) {
	t.Helper()
	tr, ok := NewStdioTransport(bytes.NewReader(input), io.Discard, time.Hour).(*mcp.IOTransport)
	if !ok {
		t.Fatal("NewStdioTransport is not an *mcp.IOTransport")
	}
	got := make([]byte, len(passedRaw))
	if _, err := io.ReadFull(tr.Reader, got); err != nil {
		t.Fatalf("reading what the filter passes: %v", err)
	}
	for _, line := range passed {
		raws, _ := messagesOf(line)
		for _, raw := range raws {
			req, isRequest := decodeMessage(raw).(*jsonrpc.Request)
			if !isRequest || !req.ID.IsValid() {
				continue
			}
			answer, err := jsonrpc.EncodeMessage(&jsonrpc.Response{ID: req.ID, Result: json.RawMessage("{}")})
			if err != nil {
				t.Fatal(err)
			}
			if _, err = tr.Writer.Write(append(answer, '\n')); err != nil {
				t.Fatal(err)
			}
		}
	}
	eof := make(chan error, 1)
	go func() {
		_, err := tr.Reader.Read(make([]byte, 1))
		eof <- err
	}()
	select {
	case err := <-eof:
		if !errors.Is(err, io.EOF) {
			t.Fatalf("after every answer: %v, want io.EOF", err)
		}
	case <-time.After(10 * time.Second):
		_ = tr.Reader.Close()
		t.Fatalf("stdin's end was held with every request answered; passed %q", passedRaw)
	}
}

// checkLines matches the non-blank input lines, in order, to what was passed
// and what was answered.
func checkLines(t *testing.T, input []byte, passed, answered [][]byte) {
	t.Helper()
	p, a := 0, 0
	for line := range bytes.SplitSeq(input, []byte("\n")) {
		frame := bytes.TrimSpace(line)
		if len(frame) == 0 {
			continue
		}
		// State only changes on a passed line, so a refused line never
		// equals the next passed one: matching greedily is exact.
		if want := passedAs(frame); p+len(want) <= len(passed) && equalLines(passed[p:p+len(want)], want) {
			p += len(want)
			continue
		}
		if a >= len(answered) {
			t.Fatalf("line %q was neither passed nor answered", frame)
		}
		checkAnswer(t, frame, answered[a])
		a++
	}
	if p != len(passed) || a != len(answered) {
		t.Fatalf("%d of %d passed and %d of %d answered lines match the input", p, len(passed), a, len(answered))
	}
}

// passedAs is what a frame the SDK decodes is passed as: the frame, or for a
// batch with notifications the batch without them (unless nothing is left)
// followed by each notification on its own line.
func passedAs(frame []byte) [][]byte {
	var batch []json.RawMessage
	if frame[0] != '[' || json.Unmarshal(frame, &batch) != nil {
		return [][]byte{frame}
	}
	var calls, notes [][]byte
	for _, raw := range batch {
		if req, ok := decodeMessage(raw).(*jsonrpc.Request); ok && !req.ID.IsValid() {
			notes = append(notes, raw)
		} else {
			calls = append(calls, raw)
		}
	}
	if len(notes) == 0 {
		return [][]byte{frame}
	}
	var lines [][]byte
	if len(calls) > 0 {
		lines = append(lines, []byte("["+string(bytes.Join(calls, []byte(",")))+"]"))
	}
	return append(lines, notes...)
}

func equalLines(a, b [][]byte) bool {
	for i := range a {
		if !bytes.Equal(a[i], b[i]) {
			return false
		}
	}
	return len(a) == len(b)
}

// checkAnswer checks the answer to one refused frame.
func checkAnswer(t *testing.T, frame, answer []byte) {
	t.Helper()
	var m struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Error   struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(answer, &m); err != nil || m.JSONRPC != "2.0" || m.Error.Message == "" {
		t.Fatalf("answer %q to %q is not a JSON-RPC error", answer, frame)
	}
	wantCode := codeInvalidRequest
	if !json.Valid(frame) {
		wantCode = codeParseError
	}
	if m.Error.Code != wantCode {
		t.Fatalf("answer %q to %q: code %d, want %d", answer, frame, m.Error.Code, wantCode)
	}
	if string(m.ID) == "null" {
		return
	}
	var members map[string]json.RawMessage
	if json.Unmarshal(frame, &members) != nil || members["method"] == nil {
		t.Fatalf("answer %q carries an id, but %q is not a request", answer, frame)
	}
	var got, want any
	if json.Unmarshal(m.ID, &got) != nil || json.Unmarshal(members["id"], &want) != nil || got != want {
		t.Fatalf("answer %q carries id %s, the request %q has %s", answer, m.ID, frame, members["id"])
	}
	switch got.(type) {
	case string, float64:
	default:
		t.Fatalf("answer %q carries id %s, not a string or a number", answer, m.ID)
	}
}

// messagesIn is how many messages a passed line holds, as the SDK decodes it.
func messagesIn(t *testing.T, line []byte) int {
	t.Helper()
	if line[0] != '[' {
		if _, err := jsonrpc.DecodeMessage(line); err != nil {
			t.Fatalf("passed %q, which the SDK does not decode: %v", line, err)
		}
		return 1
	}
	var batch []json.RawMessage
	if err := json.Unmarshal(line, &batch); err != nil || len(batch) == 0 {
		t.Fatalf("passed %q, not a batch", line)
	}
	return len(batch)
}

// splitLines splits newline-terminated output into its lines.
func splitLines(b []byte) [][]byte {
	if len(b) == 0 {
		return nil
	}
	return bytes.Split(bytes.TrimSuffix(b, []byte("\n")), []byte("\n"))
}
