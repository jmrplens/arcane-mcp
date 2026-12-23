// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package wiring

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// syncBuffer is a bytes.Buffer safe for the filter and the SDK writing at
// once.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// filterAll runs input through a stdinFilter with a line limit of maxLine
// and returns what the SDK would read and what was answered on stdout.
func filterAll(t *testing.T, input string, maxLine int) (passed, answered string) {
	t.Helper()
	var out syncBuffer
	f := &stdinFilter{in: bufio.NewReader(strings.NewReader(input)), out: &out, maxLine: maxLine}
	got, err := io.ReadAll(f)
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	return string(got), out.String()
}

// answers decodes the newline-separated JSON-RPC answers.
func answers(t *testing.T, s string) []map[string]any {
	t.Helper()
	var out []map[string]any
	for line := range strings.SplitSeq(strings.TrimSuffix(s, "\n"), "\n") {
		if line == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("an answer that is not JSON: %q", line)
		}
		out = append(out, m)
	}
	return out
}

func codeOf(m map[string]any) int {
	e, _ := m["error"].(map[string]any)
	c, _ := e["code"].(float64)
	return int(c)
}

const (
	ping     = `{"jsonrpc":"2.0","id":1,"method":"ping"}`
	pingTwo  = `{"jsonrpc":"2.0","id":"two","method":"ping","params":{"_meta":{"note":"ünïcode \u00e9 \" spaces  inside"}}}`
	notified = `{"jsonrpc":"2.0","method":"notifications/initialized"}`
)

func initLine(revision string) string {
	return `{"jsonrpc":"2.0","id":0,"method":"initialize","params":{"protocolVersion":"` + revision + `","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`
}

func TestStdinFilter_ValidMessagesPassByteIdentical(t *testing.T) {
	long := `{"jsonrpc":"2.0","id":9,"method":"ping","params":{"_meta":{"pad":"` + strings.Repeat("x", 1<<20) + `"}}}`
	tests := []struct {
		name, input, want string
	}{
		{"one message", ping + "\n", ping + "\n"},
		{"several messages", ping + "\n" + pingTwo + "\n" + notified + "\n", ping + "\n" + pingTwo + "\n" + notified + "\n"},
		{"a final line without a newline", ping + "\n" + pingTwo, ping + "\n" + pingTwo + "\n"},
		{"CRLF line ends", ping + "\r\n" + pingTwo + "\r\n", ping + "\n" + pingTwo + "\n"},
		{"blank lines and padding dropped", "\n  \n\t" + ping + "  \n\n", ping + "\n"},
		{"a line far over the read buffer", long + "\n" + ping + "\n", long + "\n" + ping + "\n"},
		{"a batch before initialize", "[" + ping + "," + pingTwo + "]\n", "[" + ping + "," + pingTwo + "]\n"},
		{"nothing", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			passed, answered := filterAll(t, tt.input, mcp.DefaultMaxLineLength)
			if passed != tt.want {
				t.Fatalf("passed %d bytes, want %d:\n%.200q\n%.200q", len(passed), len(tt.want), passed, tt.want)
			}
			if answered != "" {
				t.Fatalf("answered %q", answered)
			}
		})
	}
}

func TestStdinFilter_UnreadableLinesAnsweredAndDropped(t *testing.T) {
	tests := []struct {
		name, line string
		code       int
		id         any
	}{
		{"not JSON", `{this is not json`, codeParseError, nil},
		{"two values on a line", ping + ping, codeParseError, nil},
		{"trailing garbage", ping + ` x`, codeParseError, nil},
		{"a scalar", `42`, codeInvalidRequest, nil},
		{"an object that is not a message", `{"hello":"world"}`, codeInvalidRequest, nil},
		{"a request without jsonrpc", `{"id":5,"method":"ping"}`, codeInvalidRequest, float64(5)},
		{"a request with a string id", `{"jsonrpc":"1.0","id":"s","method":"ping"}`, codeInvalidRequest, "s"},
		{"a request with an object id", `{"jsonrpc":"2.0","id":{},"method":"ping"}`, codeInvalidRequest, nil},
		{"an empty batch", `[]`, codeInvalidRequest, nil},
		{"a batch with a bad element", `[` + ping + `,{"x":1}]`, codeInvalidRequest, nil},
		{"a batch repeating an id", `[` + ping + `,` + ping + `]`, codeInvalidRequest, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			passed, answered := filterAll(t, tt.line+"\n"+pingTwo+"\n", mcp.DefaultMaxLineLength)
			if passed != pingTwo+"\n" {
				t.Fatalf("passed %q", passed)
			}
			got := answers(t, answered)
			if len(got) != 1 || codeOf(got[0]) != tt.code || got[0]["id"] != tt.id || got[0]["jsonrpc"] != "2.0" {
				t.Fatalf("answered %q", answered)
			}
		})
	}
}

func TestStdinFilter_BatchNotifications_PassedOnTheirOwnLines(t *testing.T) {
	cancelled := `{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":9}}`
	tests := []struct {
		name, input, want string
	}{
		{
			"requests and notifications", "[" + notified + "," + ping + "," + cancelled + "," + pingTwo + "]\n",
			"[" + ping + "," + pingTwo + "]\n" + notified + "\n" + cancelled + "\n",
		},
		{"only notifications", "[" + notified + "," + notified + "]\n", notified + "\n" + notified + "\n"},
		{"a notification in every batch", "[" + notified + "]\n[" + cancelled + "]\n", notified + "\n" + cancelled + "\n"},
		{
			"a response and a notification", `[{"jsonrpc":"2.0","id":4,"result":{}},` + notified + "]\n",
			`[{"jsonrpc":"2.0","id":4,"result":{}}]` + "\n" + notified + "\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			passed, answered := filterAll(t, tt.input, mcp.DefaultMaxLineLength)
			if passed != tt.want || answered != "" {
				t.Fatalf("passed %q, answered %q; want %q", passed, answered, tt.want)
			}
		})
	}
}

func TestStdinFilter_BatchReusingAnUnansweredID_Refused(t *testing.T) {
	batch := "[" + ping + "," + pingTwo + "]"
	pr, pw := io.Pipe()
	defer func() { _ = pw.Close() }()
	var out syncBuffer
	tr, ok := NewStdioTransport(pr, &out, 0).(*mcp.IOTransport)
	if !ok {
		t.Fatal("not an IOTransport")
	}
	write := func(s string) {
		go func() { _, _ = io.WriteString(pw, s) }()
	}
	read := func() <-chan string {
		got := make(chan string, 1)
		go func() {
			buf := make([]byte, 4096)
			n, _ := tr.Reader.Read(buf)
			got <- string(buf[:n])
		}()
		return got
	}
	write(batch + "\n")
	if got := <-read(); got != batch+"\n" {
		t.Fatalf("first batch passed as %q", got)
	}
	// The next batch repeats id 1 while the first is unanswered.
	next := read()
	write("[" + ping + "]\n")
	waitFor(t, "the refusal", func() bool { return strings.Contains(out.String(), "not answered yet") })
	// Once the SDK writes the first batch's answer, id 1 is free again.
	if _, err := tr.Writer.Write([]byte(`[{"jsonrpc":"2.0","id":1,"result":{}},{"jsonrpc":"2.0","id":"two","result":{}}]` + "\n")); err != nil {
		t.Fatal(err)
	}
	write("[" + ping + "]\n")
	if got := <-next; got != "["+ping+"]\n" {
		t.Fatalf("the batch after the answer passed as %q", got)
	}
	if n := strings.Count(out.String(), "\n"); n != 2 { // the refusal and the answer written
		t.Fatalf("stdout %q", out.String())
	}
}

func TestBatchIDs_AnsweredIgnoresWhatIsNotAnAnswer(t *testing.T) {
	b := &batchIDs{}
	id, err := jsonrpc.MakeID(float64(1))
	if err != nil {
		t.Fatal(err)
	}
	ids := []jsonrpc.ID{id}
	b.add(ids)
	for _, written := range []string{`[not json`, `[{"jsonrpc":"2.0","id":1,"method":"ping"}]`, `[{"x":1}]`} {
		b.answered([]byte(written))
		if !b.pending(ids) {
			t.Fatalf("%s forgot id 1", written)
		}
	}
}

func TestStdinFilter_OversizeLineAnsweredAndSkippedWhole(t *testing.T) {
	const maxLine = 64
	over := `{"jsonrpc":"2.0","id":1,"method":"ping","params":{"pad":"` + strings.Repeat("y", 8192) + `"}}`
	exact := `{"jsonrpc":"2.0","id":2,"method":"ping","params":{"p":"` + strings.Repeat("z", maxLine-58) + `"}}`
	if len(exact) != maxLine {
		t.Fatalf("exact is %d bytes", len(exact))
	}
	passed, answered := filterAll(t, over+"\n"+exact+"\n"+over, maxLine)
	if passed != exact+"\n" {
		t.Fatalf("passed %q", passed)
	}
	got := answers(t, answered)
	if len(got) != 2 || codeOf(got[0]) != codeInvalidRequest || !strings.Contains(answered, "64 byte limit") {
		t.Fatalf("answered %q", answered)
	}
}

func TestStdinFilter_BatchesFollowTheNegotiatedRevision(t *testing.T) {
	batch := "[" + ping + "]"
	tests := []struct {
		name, init string
		pass       bool
	}{
		{"2024-11-05 has batches", initLine("2024-11-05"), true},
		{"2025-03-26 has batches", initLine("2025-03-26"), true},
		{"2025-06-18 has none", initLine("2025-06-18"), false},
		{"2025-11-25 has none", initLine("2025-11-25"), false},
		{"an unknown revision negotiates the latest", initLine("1999-01-01"), false},
		{"no revision at all", `{"jsonrpc":"2.0","id":0,"method":"initialize","params":{}}`, false},
		{"initialize inside a batch", "[" + initLine("2025-11-25") + "]", false},
		{"initialize inside a batch on an old revision", "[" + initLine("2025-03-26") + "]", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			passed, answered := filterAll(t, tt.init+"\n"+batch+"\n", mcp.DefaultMaxLineLength)
			if got := strings.HasSuffix(passed, batch+"\n"); got != tt.pass {
				t.Fatalf("batch passed %v, want %v (answered %q)", got, tt.pass, answered)
			}
			if !tt.pass && codeOf(answers(t, answered)[0]) != codeInvalidRequest {
				t.Fatalf("answered %q", answered)
			}
		})
	}
}

// errReader fails its first read after the given data.
type errReader struct {
	data string
	err  error
}

func (r *errReader) Read(p []byte) (int, error) {
	if r.data == "" {
		return 0, r.err
	}
	n := copy(p, r.data)
	r.data = r.data[n:]
	return n, nil
}

func TestStdinFilter_ReadErrorReachesTheSDK(t *testing.T) {
	boom := errors.New("pipe broke")
	f := &stdinFilter{in: bufio.NewReader(&errReader{data: ping + "\n" + pingTwo, err: boom}), out: io.Discard, maxLine: 1 << 20}
	got, err := io.ReadAll(f)
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
	// The partial last line before the error is still a whole message.
	if string(got) != ping+"\n"+pingTwo+"\n" {
		t.Fatalf("got %q", got)
	}
}

// closeRecorder records Close.
type closeRecorder struct {
	io.Reader
	closed bool
}

func (c *closeRecorder) Close() error {
	c.closed = true
	return nil
}

func TestStdinFilter_CloseClosesStdin(t *testing.T) {
	src := &closeRecorder{Reader: strings.NewReader("")}
	f := &stdinFilter{in: bufio.NewReader(src), src: src}
	if err := f.Close(); err != nil || !src.closed {
		t.Fatalf("Close = %v, closed %v", err, src.closed)
	}
	plain := &stdinFilter{src: strings.NewReader("")}
	if err := plain.Close(); err != nil {
		t.Fatalf("Close of a reader without Close = %v", err)
	}
	if err := (&lockedWriter{}).Close(); err != nil {
		t.Fatal(err)
	}
}

// TestNewStdioTransport_SessionSurvivesMalformedInput runs a real server over
// the transport: a malformed line is answered with -32700 and the session
// goes on, the answers never interleave, and stdin's EOF ends the server
// cleanly once the last request is answered.
func TestNewStdioTransport_SessionSurvivesMalformedInput(t *testing.T) {
	inR, inW := io.Pipe()
	var out syncBuffer
	server := mcp.NewServer(&mcp.Implementation{Name: "t", Version: "t"}, nil)
	done := make(chan error, 1)
	go func() { done <- server.Run(context.Background(), NewStdioTransport(inR, &out, time.Minute)) }()

	write := func(line string) {
		t.Helper()
		if _, err := io.WriteString(inW, line); err != nil {
			t.Fatal(err)
		}
	}
	waitLines := func(n int) []map[string]any {
		t.Helper()
		var got []map[string]any
		waitFor(t, "the answers", func() bool {
			got = answers(t, out.String())
			return len(got) >= n
		})
		return got
	}
	write(initLine("2025-11-25") + "\n")
	waitLines(1)
	write(notified + "\n")
	write("{this is not json\n")
	write("[" + ping + "]\n")
	write(`{"jsonrpc":"2.0","id":2,"method":"ping"}` + "\n")
	got := waitLines(4)
	if codeOf(got[1]) != codeParseError || codeOf(got[2]) != codeInvalidRequest {
		t.Fatalf("answers %q", out.String())
	}
	if got[3]["id"] != float64(2) || got[3]["result"] == nil {
		t.Fatalf("the ping after the errors: %v", got[3])
	}
	// A last line without a newline reaches the server with the EOF, and is
	// answered before the session ends.
	write(`{"jsonrpc":"2.0","id":3,"method":"ping"}`)
	if err := inW.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run on stdin EOF = %v, want nil", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the server did not end on stdin EOF")
	}
	if all := answers(t, out.String()); len(all) != 5 || all[4]["id"] != float64(3) {
		t.Fatalf("the last ping was not answered: %q", out.String())
	}
}

// TestNewStdioTransport_BatchedNotificationsKeepTheSession is the session
// the SDK used to end: on a revision with batches, a second batch holding a
// notification repeated the first one's (never answered) absent id.
func TestNewStdioTransport_BatchedNotificationsKeepTheSession(t *testing.T) {
	inR, inW := io.Pipe()
	var out syncBuffer
	server := mcp.NewServer(&mcp.Implementation{Name: "t", Version: "t"}, nil)
	done := make(chan error, 1)
	go func() { done <- server.Run(context.Background(), NewStdioTransport(inR, &out, time.Minute)) }()
	for _, line := range []string{
		initLine("2025-03-26"),
		"[" + notified + "]",
		`[{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":9}},{"jsonrpc":"2.0","id":4,"method":"ping"}]`,
		`{"jsonrpc":"2.0","id":5,"method":"ping"}`,
	} {
		if _, err := io.WriteString(inW, line+"\n"); err != nil {
			t.Fatal(err)
		}
	}
	waitFor(t, "the answer to ping 5", func() bool { return strings.Contains(out.String(), `"id":5,"result"`) })
	if !strings.Contains(out.String(), `[{"jsonrpc":"2.0","id":4,"result"`) {
		t.Fatalf("the batch's ping was not answered as a batch: %q", out.String())
	}
	if err := inW.Close(); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatalf("Run = %v", err)
	}
}
