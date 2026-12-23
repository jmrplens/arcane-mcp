// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package wiring

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
)

// Standard JSON-RPC 2.0 error codes the transports answer with.
const (
	codeParseError     = -32700
	codeInvalidRequest = -32600
	codeMethodNotFound = -32601
)

// transportCode is the JSON-RPC error code of a refusal the transport itself
// makes: the HTTP status times -100 (403 is -40300), outside the range
// JSON-RPC and MCP reserve (-32768 to -32000), as gitlab-mcp-server does.
func transportCode(status int) int { return -100 * status }

// maxIDProbeBytes bounds how much of a request body is kept to recover the
// JSON-RPC id of a request that is being refused: an initialize or an
// ordinary call fits; a refusal of a larger body carries a null id, which
// JSON-RPC allows. It is kept small because a refusal is exactly what an
// abusive client gets, many times over.
const maxIDProbeBytes = 4 << 10

// probeTimeout bounds how long a refusal waits for the body it reads to find
// the id: a client that stalls its body gets the refusal (with a null id)
// rather than holding the connection.
const probeTimeout = time.Second

// maxErrorTextBytes bounds the SDK error text carried into a JSON-RPC error.
const maxErrorTextBytes = 4 << 10

// rpcError is a JSON-RPC 2.0 error response.
type rpcError struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Error   rpcErrorObject  `json:"error"`
}

type rpcErrorObject struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// errorBody is one JSON-RPC error response, newline-terminated. A nil id is
// written as null, which JSON-RPC prescribes when the id cannot be read.
func errorBody(id json.RawMessage, code int, message string) []byte {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	body, err := json.Marshal(rpcError{JSONRPC: "2.0", ID: id, Error: rpcErrorObject{Code: code, Message: message}})
	if err != nil {
		// Unreachable: id is either null or an id requestID re-encoded.
		body = []byte(`{"jsonrpc":"2.0","id":null,"error":{"code":-32603,"message":"internal error"}}`)
	}
	return append(body, '\n')
}

// writeRPCError answers with a JSON-RPC error. A Streamable HTTP client reads
// a 4xx whose body is a JSON-RPC error with the request's id as the answer to
// that request (the SDK client then keeps its connection); a plain-text body
// tells it nothing and, with the SDK client, fails the connection.
func writeRPCError(w http.ResponseWriter, status int, id json.RawMessage, code int, message string) {
	h := w.Header()
	h.Del("Content-Length")
	h.Set("Content-Type", "application/json")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_, _ = w.Write(errorBody(id, code, message))
}

// Refuse answers r with a JSON-RPC error carrying the HTTP status (the code
// is the status times -100) and a null id, without reading the body: it is
// for the refusals made before a client is authenticated (a missing token, a
// foreign origin or host), where reading a body an unknown client controls
// would cost memory and time. The connection is closed after the answer when
// a body was announced, so that net/http does not wait to drain it either.
func Refuse(w http.ResponseWriter, r *http.Request, status int, message string) {
	if r.ContentLength != 0 && r.Body != nil && r.Body != http.NoBody {
		w.Header().Set("Connection", "close")
	}
	writeRPCError(w, status, nil, transportCode(status), message)
}

// RefuseWithID is Refuse for a request the server has accepted as far as
// authentication: it reads at most maxIDProbeBytes of the body, for at most
// probeTimeout, to answer with the request's id.
func RefuseWithID(w http.ResponseWriter, r *http.Request, status int, message string) {
	var id json.RawMessage
	if r.Method == http.MethodPost && r.Body != nil {
		c := &bodyCapture{ReadCloser: r.Body}
		if body, whole := c.complete(w); whole {
			id = requestID(body)
		} else {
			w.Header().Set("Connection", "close")
		}
	}
	writeRPCError(w, status, id, transportCode(status), message)
}

// requestID returns the id of body when body is a single JSON-RPC request
// whose id the SDK can hold, and nil otherwise (a notification, a response, a
// batch, or not a JSON-RPC message). The SDK's own decoder decides.
func requestID(body []byte) json.RawMessage {
	body = bytes.TrimSpace(body)
	if !json.Valid(body) {
		// The SDK's decoder reads the first value and ignores what
		// follows; a body that is not one JSON value is a parse error,
		// whose answer carries a null id.
		return nil
	}
	msg, err := jsonrpc.DecodeMessage(body)
	if err != nil {
		return nil
	}
	req, ok := msg.(*jsonrpc.Request)
	if !ok || !req.ID.IsValid() {
		return nil
	}
	raw, err := json.Marshal(req.ID.Raw())
	if err != nil {
		return nil
	}
	return raw
}

// bodyCapture keeps the first maxIDProbeBytes of a request body as the SDK
// reads it, so a refusal the SDK writes can be given the request's id.
type bodyCapture struct {
	io.ReadCloser
	buf       []byte
	truncated bool
	ended     bool
}

func (c *bodyCapture) Read(p []byte) (int, error) {
	n, err := c.ReadCloser.Read(p)
	switch {
	case errors.Is(err, io.EOF):
		c.ended = true
	case err != nil:
		// A stalled or broken body: what was read is not all of it.
		c.truncated, c.buf = true, nil
	}
	if n > 0 && !c.truncated {
		if len(c.buf)+n > maxIDProbeBytes {
			c.truncated, c.buf = true, nil
		} else {
			c.buf = append(c.buf, p[:n]...)
		}
	}
	return n, err //nolint:wrapcheck // an io.Reader returns its source's errors as they are
}

// complete returns the body and whether it is whole (read to its end within
// maxIDProbeBytes). A body nobody has read to its end yet (a refusal the SDK
// made before reading it, such as a wrong media type) is read here, up to
// maxIDProbeBytes and for at most probeTimeout (a read deadline on w's
// connection, lifted afterwards), so that the refusal can carry the
// request's id too.
func (c *bodyCapture) complete(w http.ResponseWriter) ([]byte, bool) {
	if c == nil {
		return nil, false
	}
	if !c.ended && !c.truncated {
		rc := http.NewResponseController(w)
		// Not every writer has a connection (a test recorder); the read is
		// bounded in size either way.
		_ = rc.SetReadDeadline(time.Now().Add(probeTimeout))
		_, _ = io.Copy(io.Discard, io.LimitReader(c, maxIDProbeBytes+1))
		_ = rc.SetReadDeadline(time.Time{})
	}
	if c.truncated || !c.ended {
		return nil, false
	}
	return c.buf, true
}

// rpcErrorWriter turns the SDK's plain-text error answers (http.Error) into
// JSON-RPC errors with the same status, and lets ServeHTTP see the status
// line of every answer before it is sent (onHeader).
//
// A 404 is left as it is: it is how the transport says a session is gone,
// and the SDK client only takes it for that (and starts a new session) when
// its body is not a JSON-RPC error. A status below 400 (200 with an event
// stream, 202 for notifications, 204 for DELETE) and an error the SDK already
// wrote as JSON pass through untouched, and so does flushing.
type rpcErrorWriter struct {
	http.ResponseWriter
	body *bodyCapture
	// onHeader runs just before a status line that is not converted is
	// written.
	onHeader func(status int, h http.Header)

	wroteHeader bool
	intercepted bool
	status      int
	text        []byte
}

// WriteHeader implements http.ResponseWriter.
func (w *rpcErrorWriter) WriteHeader(status int) {
	if w.wroteHeader {
		return
	}
	w.wroteHeader = true
	if status >= http.StatusBadRequest && status != http.StatusNotFound &&
		strings.HasPrefix(w.Header().Get("Content-Type"), "text/plain") {
		w.intercepted, w.status = true, status
		return
	}
	if w.onHeader != nil {
		w.onHeader(status, w.Header())
	}
	w.ResponseWriter.WriteHeader(status)
}

// Write implements http.ResponseWriter.
func (w *rpcErrorWriter) Write(p []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	if w.intercepted {
		if room := maxErrorTextBytes - len(w.text); room > 0 {
			w.text = append(w.text, p[:min(len(p), room)]...)
		}
		return len(p), nil
	}
	return w.ResponseWriter.Write(p) //nolint:wrapcheck // a ResponseWriter returns its connection's errors as they are
}

// FlushError lets http.ResponseController flush through the wrapper (the
// SDK flushes every event of a stream).
func (w *rpcErrorWriter) FlushError() error {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	if w.intercepted {
		return nil
	}
	return http.NewResponseController(w.ResponseWriter).Flush() //nolint:wrapcheck // passed through as the connection reports it
}

// Unwrap gives http.ResponseController the underlying writer.
func (w *rpcErrorWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// finish writes the JSON-RPC form of an intercepted plain-text error.
func (w *rpcErrorWriter) finish() {
	if !w.intercepted {
		return
	}
	text := strings.TrimSpace(strings.ToValidUTF8(string(w.text), ""))
	if text == "" {
		text = http.StatusText(w.status)
	}
	body, complete := w.body.complete(w.ResponseWriter)
	if !complete && w.body != nil {
		w.Header().Set("Connection", "close")
	}
	var id json.RawMessage
	if complete {
		id = requestID(body)
	}
	writeRPCError(w.ResponseWriter, w.status, id, sdkErrorCode(w.status, text, body, complete), text)
}

// isSyntaxError reports whether the SDK's text is a JSON syntax error.
func isSyntaxError(text string) bool {
	return strings.Contains(text, "invalid character") || strings.Contains(text, "unexpected end of JSON input")
}

// sdkErrorCode is the JSON-RPC code of one of the SDK's plain-text refusals:
// the standard code when the SDK refused the message itself (-32700 for a body
// that is not JSON, -32600 for JSON that is not a valid request, an empty
// body or a batch the negotiated revision does not allow, -32601 for a method
// it does not know), the transport code otherwise.
func sdkErrorCode(status int, text string, body []byte, complete bool) int {
	if status == http.StatusBadRequest {
		switch {
		case strings.HasPrefix(text, "malformed payload"):
			if complete && !json.Valid(bytes.TrimSpace(body)) {
				return codeParseError
			}
			if !complete && isSyntaxError(text) {
				// Too large to check here: the SDK's own error says it.
				return codeParseError
			}
			return codeInvalidRequest
		case strings.Contains(text, "JSON RPC not handled"):
			return codeMethodNotFound
		case strings.HasPrefix(text, "invalid request"),
			strings.HasPrefix(text, "JSON-RPC batching is not supported"),
			strings.HasPrefix(text, "POST requires a non-empty body"):
			return codeInvalidRequest
		}
	}
	return transportCode(status)
}
