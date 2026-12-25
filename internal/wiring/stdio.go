// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package wiring

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// NewStdioTransport returns the stdio transport over in and out (os.Stdin
// and os.Stdout in production) with unreadable input answered rather than
// fatal.
//
// The SDK's stdio read loop ends the session on the first line it cannot
// decode, exactly as on a closed pipe: on stdio that ends the process, and
// the client is told nothing. The framing is one message per line, so the
// next line is an independent message and nothing is lost by going on. This
// transport filters stdin on the SDK's behalf, as gitlab-mcp-server does: a
// line the SDK would choke on is answered here with a JSON-RPC error (-32700
// for a line that is not one JSON value, -32600 for JSON that is not a
// JSON-RPC message, a line over the line limit, 16 MiB by default as in the
// SDK, or one that nests JSON deeper than MaxStdioJSONDepth) and dropped, and
// the SDK never sees it. Whether a line is a message is decided
// by the SDK's own decoder (jsonrpc.DecodeMessage), so the filter holds no
// second definition of the protocol. Blank lines are dropped silently.
//
// Batches (revisions before 2025-06-18) need two more rules, because the
// SDK remembers every request of a batch until it has written the batch's
// answer and ends the session on a batch that repeats one: a notification
// in a batch, which is never answered, is passed on its own line after the
// rest of the batch (JSON-RPC leaves the order inside a batch open), and a
// batch that reuses the id of a batch request still unanswered is refused.
//
// stdin's end is held back from the SDK while requests it was given are
// unanswered, for at most eofDrain (0: not at all). On a read error the SDK
// cancels every request in flight and refuses to write any answer
// (jsonrpc2's readIncoming and Connection.write), so a client that writes
// its requests and closes its end (echo '...' | arcane-mcp, a script, a
// pipeline) would get nothing for a call still running. The writer sees each
// answer go out; once none is owed, or eofDrain has passed, the EOF reaches
// the SDK and the session ends as before. Closing the transport (a signal)
// ends the wait at once. A subscriptions/listen request is never owed: the
// SDK answers it only when the client cancels it or stdin ends, so waiting
// for it would hold every client that leaves without canceling for the
// whole eofDrain.
func NewStdioTransport(in io.Reader, out io.Writer, eofDrain time.Duration) mcp.Transport {
	return NewStdioTransportWith(in, out, StdioOptions{EOFDrain: eofDrain})
}

// MaxStdioJSONDepth is MaxJSONDepth, the bound of a stdio line.
const MaxStdioJSONDepth = MaxJSONDepth

// StdioOptions tune NewStdioTransportWith.
type StdioOptions struct {
	// EOFDrain is how long stdin's end waits for the answers still owed
	// (0: not at all).
	EOFDrain time.Duration
	// MaxLineBytes is the longest line passed to the SDK; a longer one is
	// answered with -32600 and dropped. Zero means mcp.DefaultMaxLineLength
	// (16 MiB), ARCANE_MCP_STDIO_MAX_LINE_BYTES's default.
	MaxLineBytes int
}

// NewStdioTransportWith is NewStdioTransport with every option.
func NewStdioTransportWith(in io.Reader, out io.Writer, opts StdioOptions) mcp.Transport {
	pending := &batchIDs{}
	owed := newOwedAnswers()
	w := &lockedWriter{w: out, batches: pending, owed: owed}
	maxLine := opts.MaxLineBytes
	if maxLine <= 0 {
		maxLine = mcp.DefaultMaxLineLength
	}
	return &mcp.IOTransport{
		Reader: &stdinFilter{
			in: bufio.NewReader(in), src: in, out: w, writer: w, maxLine: maxLine, maxDepth: MaxStdioJSONDepth,
			batches: pending, owed: owed, eofDrain: opts.EOFDrain, closed: make(chan struct{}),
		},
		Writer: w,
		// The filter bounds every line it passes, and only passes whole ones.
		MaxLineLength: -1,
	}
}

// lockedWriter serializes the SDK's writes and the filter's answers: both go
// to stdout, and an answer written into the middle of a response would
// corrupt the stream. The SDK writes each message in one call.
type lockedWriter struct {
	mu sync.Mutex
	w  io.Writer
	// batches, when set, forgets the requests of each batch answer written.
	batches *batchIDs
	// owed, when set, forgets the request of every answer written.
	owed *owedAnswers
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.owed != nil {
		// Forgotten before the write, under mu: a request with this id that
		// arrives once the answer is out is a new one, never taken for the
		// answered one, and stdin's end waits for mu after the last answer
		// is forgotten, so the answer is written before the SDK sees the EOF.
		// Forgotten even when the write fails: no answer is owed on a
		// stdout that is gone.
		l.owed.answered(p)
	}
	n, err := l.w.Write(p)
	if l.batches != nil && len(p) > 0 && p[0] == '[' {
		// Only the SDK writes arrays: the answer to a batch. It has
		// forgotten the batch's requests already; forgetting them after
		// the write keeps the filter's set the larger one.
		l.batches.answered(p)
	}
	return n, err //nolint:wrapcheck // the SDK reports the writer's own error
}

// writeOwn writes one of the filter's own answers: it answers no request
// passed to the SDK, even when it echoes the id of one still running.
func (l *lockedWriter) writeOwn(p []byte) {
	l.mu.Lock()
	defer l.mu.Unlock()
	_, _ = l.w.Write(p)
}

// flushed returns once no write is in progress.
func (l *lockedWriter) flushed() {
	l.mu.Lock()
	l.mu.Unlock() //nolint:staticcheck,gocritic // SA2001/badLock: the empty critical section is the point: it waits for the write holding mu
}

// batchIDs are the request ids of the batches passed to the SDK that it has
// not answered yet: the SDK ends the session on a batch that repeats one.
type batchIDs struct {
	mu  sync.Mutex
	ids map[jsonrpc.ID]bool
}

// add records the requests of a batch passed to the SDK.
func (b *batchIDs) add(ids []jsonrpc.ID) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.ids == nil {
		b.ids = map[jsonrpc.ID]bool{}
	}
	for _, id := range ids {
		b.ids[id] = true
	}
}

// pending reports whether one of ids belongs to a batch not answered yet.
func (b *batchIDs) pending(ids []jsonrpc.ID) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, id := range ids {
		if b.ids[id] {
			return true
		}
	}
	return false
}

// answered forgets the requests a written batch answer responds to.
func (b *batchIDs) answered(answer []byte) {
	var batch []json.RawMessage
	if json.Unmarshal(answer, &batch) != nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, raw := range batch {
		if resp, ok := decodeMessage(raw).(*jsonrpc.Response); ok {
			delete(b.ids, resp.ID)
		}
	}
}

// owedAnswers is the set of request ids passed to the SDK whose answer is
// not written yet; idle is closed whenever it is empty. A set, not a count:
// an id is forgotten before its answer is written (lockedWriter.Write), so
// an id still owed when a request arrives with it again belongs to a request
// in flight, and the SDK drops that duplicate without an answer. (A
// duplicate passed just as the first is answered, before the SDK reads it,
// can still be answered after stdin's end has gone through; the client
// broke the protocol by reusing an id in flight.)
type owedAnswers struct {
	mu   sync.Mutex
	ids  map[jsonrpc.ID]bool
	idle chan struct{}
}

func newOwedAnswers() *owedAnswers {
	idle := make(chan struct{})
	close(idle)
	return &owedAnswers{ids: map[jsonrpc.ID]bool{}, idle: idle}
}

// add records requests passed to the SDK.
func (o *owedAnswers) add(ids ...jsonrpc.ID) {
	o.mu.Lock()
	defer o.mu.Unlock()
	for _, id := range ids {
		if len(o.ids) == 0 {
			o.idle = make(chan struct{})
		}
		o.ids[id] = true
	}
}

// forget drops ids, if owed.
func (o *owedAnswers) forget(ids ...jsonrpc.ID) {
	o.mu.Lock()
	defer o.mu.Unlock()
	for _, id := range ids {
		if !o.ids[id] {
			continue
		}
		delete(o.ids, id)
		if len(o.ids) == 0 {
			close(o.idle)
		}
	}
}

// answered forgets the requests a message written to stdout answers: a
// response, or a batch of them. Requests and notifications the SDK sends
// answer nothing. Nothing is decoded while nothing is owed.
func (o *owedAnswers) answered(p []byte) {
	select {
	case <-o.idleCh():
		return
	default:
	}
	frame := bytes.TrimSpace(p)
	if len(frame) == 0 {
		return
	}
	raws, isMessages := messagesOf(frame)
	if !isMessages {
		return
	}
	for _, raw := range raws {
		if resp, ok := decodeMessage(raw).(*jsonrpc.Response); ok {
			o.forget(resp.ID)
		}
	}
}

// messagesOf returns the messages of a frame: itself, or a batch's members
// (unmarshalled into a fresh slice: decoding into one that holds frame would
// overwrite frame's bytes).
func messagesOf(frame []byte) ([]json.RawMessage, bool) {
	if frame[0] != '[' {
		return []json.RawMessage{frame}, true
	}
	var batch []json.RawMessage
	if json.Unmarshal(frame, &batch) != nil {
		return nil, false
	}
	return batch, true
}

// idleCh is closed while no answer is owed.
func (o *owedAnswers) idleCh() <-chan struct{} {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.idle
}

// decodeMessage is jsonrpc.DecodeMessage without its error (nil instead).
func decodeMessage(raw []byte) jsonrpc.Message {
	msg, err := jsonrpc.DecodeMessage(raw)
	if err != nil {
		return nil
	}
	return msg
}

// Close is a no-op: stdout is not the transport's to close.
func (l *lockedWriter) Close() error { return nil }

// stdinFilter presents stdin to the SDK with the lines it cannot decode
// removed and answered.
type stdinFilter struct {
	in  *bufio.Reader
	src io.Reader
	out io.Writer
	// writer is out when it is the transport's own (see reply).
	writer  *lockedWriter
	maxLine int
	// maxDepth bounds the JSON nesting of a line; 0 does not check it.
	maxDepth int
	// pending is the rest of the line being handed over.
	pending []byte
	// revision is the protocol revision the client asked for in its
	// initialize request ("" before one).
	revision string
	// batches are the batch requests the SDK has not answered yet (shared
	// with the writer, which sees the answers).
	batches *batchIDs
	// owed are the requests passed to the SDK and not answered yet (shared
	// with the writer); stdin's end waits for them for up to eofDrain.
	// closed ends that wait (Close). A filter without owed never waits.
	owed      *owedAnswers
	eofDrain  time.Duration
	closed    chan struct{}
	closeOnce sync.Once
}

// batchRevisions are the revisions the SDK negotiates that still have
// JSON-RPC batches: the SDK ends the session on a batch once a later one is
// negotiated, and negotiates its latest for a revision it does not know.
var batchRevisions = map[string]bool{"2024-11-05": true, "2025-03-26": true}

// batchesOK reports whether the SDK accepts a batch now: before initialize,
// or after negotiating a revision that has them.
func (s *stdinFilter) batchesOK() bool {
	return s.revision == "" || batchRevisions[s.revision]
}

// noteInitialize records the revision an initialize request asks for, alone
// or in a batch.
func (s *stdinFilter) noteInitialize(frame []byte) {
	if frame[0] != '[' {
		s.noteInitializeMessage(frame)
		return
	}
	var batch []json.RawMessage
	_ = json.Unmarshal(frame, &batch) // refuseLine has decoded it already
	for _, raw := range batch {
		s.noteInitializeMessage(raw)
	}
}

func (s *stdinFilter) noteInitializeMessage(raw []byte) {
	var req struct {
		Method string `json:"method"`
		Params struct {
			ProtocolVersion string `json:"protocolVersion"`
		} `json:"params"`
	}
	if json.Unmarshal(raw, &req) == nil && req.Method == "initialize" {
		s.revision = req.Params.ProtocolVersion
		if s.revision == "" {
			s.revision = "unknown"
		}
	}
}

// Read implements io.Reader, yielding whole lines the SDK can decode.
func (s *stdinFilter) Read(p []byte) (int, error) {
	for len(s.pending) == 0 {
		line, oversize, err := s.readLine()
		switch {
		case oversize:
			s.reply(errorBody(nil, codeInvalidRequest,
				fmt.Sprintf("Invalid Request: message exceeds the %d byte limit", s.maxLine)))
		case len(line) > 0:
			s.accept(line)
		}
		if err != nil {
			if len(s.pending) == 0 {
				s.drain()
				return 0, err
			}
			break
		}
	}
	n := copy(p, s.pending)
	s.pending = s.pending[n:]
	return n, nil
}

// drain waits, at stdin's end, until every request passed to the SDK is
// answered, eofDrain passes or the transport is closed.
func (s *stdinFilter) drain() {
	if s.owed == nil || s.eofDrain <= 0 {
		return
	}
	idle := s.owed.idleCh()
	select {
	case <-idle:
		return
	default:
	}
	timer := time.NewTimer(s.eofDrain)
	defer timer.Stop()
	select {
	case <-idle:
		if s.writer != nil {
			s.writer.flushed()
		}
	case <-s.closed:
	case <-timer.C:
		slog.Warn("stdin closed: left with calls still unanswered", "waited", s.eofDrain)
	}
}

// reply writes one of the filter's own answers to stdout.
func (s *stdinFilter) reply(p []byte) {
	if s.writer != nil {
		s.writer.writeOwn(p)
		return
	}
	_, _ = s.out.Write(p)
}

// Close closes stdin, as the SDK's own stdio transport does, so that its read
// loop ends, and ends a wait for the answers owed at stdin's end.
func (s *stdinFilter) Close() error {
	if s.closed != nil {
		s.closeOnce.Do(func() { close(s.closed) })
	}
	if c, ok := s.src.(io.Closer); ok {
		return c.Close() //nolint:wrapcheck // the SDK reports the reader's own error
	}
	return nil
}

// readLine assembles the next line. One longer than maxLine is read to its
// end and discarded (oversize), so that its remainder is not taken for a
// message of its own.
func (s *stdinFilter) readLine() (line []byte, oversize bool, err error) {
	for {
		chunk, readErr := s.in.ReadSlice('\n')
		if !oversize {
			if len(line)+len(chunk) > s.maxLine+1 { // +1: the newline is framing
				oversize, line = true, nil
			} else {
				line = append(line, chunk...)
			}
		}
		if errors.Is(readErr, bufio.ErrBufferFull) {
			continue
		}
		return line, oversize, readErr //nolint:wrapcheck // io.EOF must reach the SDK as it is
	}
}

// accept hands a line to the SDK, or answers it here.
func (s *stdinFilter) accept(line []byte) {
	frame := bytes.TrimSpace(line)
	if len(frame) == 0 {
		return
	}
	answer := refuseLine(frame, s.maxDepth)
	if answer == nil && frame[0] == '[' && !s.batchesOK() {
		answer = errorBody(nil, codeInvalidRequest, "Invalid Request: JSON-RPC batches are not supported from protocol revision 2025-06-18 on")
	}
	var lines [][]byte
	if answer == nil {
		lines, answer = s.passLines(frame)
	}
	if answer != nil {
		s.reply(answer)
		return
	}
	s.noteInitialize(frame)
	s.noteOwed(lines)
	// The SDK ends the session on anything but a line break after a
	// message, trailing spaces included, so each line is passed trimmed.
	for _, line := range lines {
		s.pending = append(s.pending, line...)
		s.pending = append(s.pending, '\n')
	}
}

// methodSubscriptionsListen opens the stream of notifications a client
// subscribes to (protocol 2026-07-28); the SDK holds it open, unanswered,
// until the client cancels it or stdin ends. It is the only request the SDK
// keeps open on its own like that.
const methodSubscriptionsListen = "subscriptions/listen"

// noteOwed records the requests among lines as owed an answer, and forgets
// the one a notifications/cancelled names: the SDK need not answer a request
// its client cancelled.
func (s *stdinFilter) noteOwed(lines [][]byte) {
	if s.owed == nil {
		return
	}
	for _, line := range lines {
		raws, _ := messagesOf(line) // refuseLine has decoded it already
		for _, raw := range raws {
			req, ok := decodeMessage(raw).(*jsonrpc.Request)
			switch {
			case !ok:
			case req.ID.IsValid() && req.Method != methodSubscriptionsListen:
				s.owed.add(req.ID)
			case req.Method == "notifications/cancelled":
				s.forgetCancelled(req.Params)
			}
		}
	}
}

// forgetCancelled drops from what is owed the request the params of a
// notifications/cancelled name; params that name none change nothing.
func (s *stdinFilter) forgetCancelled(params json.RawMessage) {
	var p struct {
		RequestID any `json:"requestId"`
	}
	if json.Unmarshal(params, &p) != nil {
		return
	}
	if id, err := jsonrpc.MakeID(p.RequestID); err == nil {
		s.owed.forget(id)
	}
}

// passLines returns the lines a frame the SDK decodes is passed as: the
// frame itself, or for a batch with notifications the batch without them
// (when anything is left) and then each notification on its own line. A
// batch that reuses the id of an unanswered batch request is answered
// instead.
func (s *stdinFilter) passLines(frame []byte) (lines [][]byte, answer []byte) {
	if frame[0] != '[' {
		return [][]byte{frame}, nil
	}
	var batch []json.RawMessage
	_ = json.Unmarshal(frame, &batch) // refuseLine has decoded it already
	var calls, notes [][]byte
	var ids []jsonrpc.ID
	for _, raw := range batch {
		req, isRequest := decodeMessage(raw).(*jsonrpc.Request)
		switch {
		case isRequest && !req.ID.IsValid():
			notes = append(notes, raw)
		case isRequest:
			ids = append(ids, req.ID)
			calls = append(calls, raw)
		default:
			calls = append(calls, raw)
		}
	}
	if s.batches == nil {
		s.batches = &batchIDs{}
	}
	if s.batches.pending(ids) {
		return nil, errorBody(nil, codeInvalidRequest, "Invalid Request: the batch reuses the id of a batch request not answered yet")
	}
	s.batches.add(ids)
	if len(notes) == 0 {
		return [][]byte{frame}, nil
	}
	if len(calls) > 0 {
		lines = append(lines, append(append([]byte{'['}, bytes.Join(calls, []byte{','})...), ']'))
	}
	return append(lines, notes...), nil
}

// refuseLine returns the answer to a frame the SDK must not be given, or nil
// for one it decodes: a single message, or a batch of them (the SDK accepts
// batches from clients that negotiated a revision before 2025-06-18). A frame
// with a message nested deeper than maxDepth (0: no bound) is refused before
// anything decodes it.
func refuseLine(frame []byte, maxDepth int) []byte {
	// json.Valid only scans (linear, no recursion, no values built), so it
	// runs first: a line that is not JSON is -32700 at any depth, and
	// -32600 stays for JSON that is not a valid request.
	if !json.Valid(frame) {
		// Not JSON, or more than one value; the id cannot be read.
		return errorBody(nil, codeParseError, "Parse error")
	}
	if maxDepth > 0 && exceedsMessageDepth(frame, maxDepth) {
		// The id cannot be read without the decode the bound is there to
		// avoid, so it is null.
		return errorBody(nil, codeInvalidRequest, fmt.Sprintf("Invalid Request: message nests JSON deeper than %d levels", maxDepth))
	}
	if frame[0] == '[' {
		return refuseBatch(frame)
	}
	if _, err := jsonrpc.DecodeMessage(frame); err != nil {
		// Valid JSON, so -32600 rather than -32700. The id is echoed when the
		// frame is a request whose id can be read; a frame without a method
		// is a response, whose id is one of this server's own requests.
		return errorBody(lineRequestID(frame), codeInvalidRequest, "Invalid Request: "+err.Error())
	}
	return nil
}

// refuseBatch returns the answer to a batch the SDK must not be given, or nil.
func refuseBatch(frame []byte) []byte {
	var batch []json.RawMessage
	_ = json.Unmarshal(frame, &batch) // json.Valid and '[': an array
	if len(batch) == 0 {
		return errorBody(nil, codeInvalidRequest, "Invalid Request: empty batch")
	}
	ids := map[jsonrpc.ID]bool{}
	for _, raw := range batch {
		msg, err := jsonrpc.DecodeMessage(raw)
		if err != nil {
			return errorBody(nil, codeInvalidRequest, "Invalid Request: "+err.Error())
		}
		// The SDK ends the session on a batch that repeats a request id.
		// Notifications are passed outside the batch (passLines), so
		// their absent id repeats nothing.
		req, ok := msg.(*jsonrpc.Request)
		if !ok || !req.ID.IsValid() {
			continue
		}
		if ids[req.ID] {
			return errorBody(nil, codeInvalidRequest, "Invalid Request: the batch repeats a request id")
		}
		ids[req.ID] = true
	}
	return nil
}

// lineRequestID returns the id of a frame the SDK refused when the frame
// names a method and its id is one JSON-RPC allows (a string or a number).
func lineRequestID(frame []byte) json.RawMessage {
	var members map[string]json.RawMessage
	if json.Unmarshal(frame, &members) != nil {
		return nil
	}
	if _, isRequest := members["method"]; !isRequest {
		return nil
	}
	var id any
	if json.Unmarshal(members["id"], &id) != nil {
		return nil
	}
	switch id.(type) {
	case string, float64:
		return members["id"]
	}
	return nil
}
