// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package wiring

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
)

// errBodyTooDeep is the read error of a body past MaxJSONDepth: the SDK
// refuses a body it cannot read (a plain-text 400 that serveSDK replaces with
// refuseTooDeep), and allowRate's look ahead stops at it.
var errBodyTooDeep = errors.New("request body nests JSON too deeply")

// depthBody measures the JSON of a request body as it is read, by whoever
// reads it first (allowRate's look ahead or the SDK), and fails the read
// that passes MaxJSONDepth, so nothing decodes a body nested past it. It
// streams: the body is never held for the check. head keeps the first
// maxIDProbeBytes, for the refusal's id.
type depthBody struct {
	io.ReadCloser
	depth *jsonDepth
	head  []byte
}

func (b *depthBody) Read(p []byte) (int, error) {
	if b.depth.exceeded {
		return 0, errBodyTooDeep
	}
	n, err := b.ReadCloser.Read(p)
	if room := maxIDProbeBytes - len(b.head); room > 0 {
		b.head = append(b.head, p[:min(n, room)]...)
	}
	if b.depth.scan(p[:n]) {
		// What was read is dropped with the error: handing back a prefix
		// would leave the decoder a truncated document to complain about.
		return 0, errBodyTooDeep
	}
	return n, err //nolint:wrapcheck // the body's own errors, io.EOF included, go through as they are
}

// depthKey is the context key of a request's depthBody.
type depthKey struct{}

// limitDepth wraps the body of a POST with a depthBody, reachable from the
// request's context (depthOf). It reads nothing itself; it runs after
// authentication, since HTTPHandler is behind the gate.
func limitDepth(r *http.Request) *http.Request {
	if r.Method != http.MethodPost || r.Body == nil || r.Body == http.NoBody {
		return r
	}
	b := &depthBody{ReadCloser: r.Body, depth: newJSONDepth(MaxJSONDepth)}
	r = r.WithContext(context.WithValue(r.Context(), depthKey{}, b))
	r.Body = b
	return r
}

// tooDeep reports whether r's body was found nested past MaxJSONDepth.
func tooDeep(r *http.Request) (*depthBody, bool) {
	b, _ := r.Context().Value(depthKey{}).(*depthBody)
	return b, b != nil && b.depth.exceeded
}

// refuseTooDeep answers a body nested past MaxJSONDepth: 400 with -40000
// (D21's status × -100), the id when the start of the body names one, and
// the connection closed, since the rest of the body is not read.
func refuseTooDeep(w http.ResponseWriter, b *depthBody) {
	slog.Warn("HTTP request refused: the body nests JSON too deeply", "maxDepth", MaxJSONDepth)
	w.Header().Set("Connection", "close")
	writeRPCError(w, http.StatusBadRequest, leadingID(b.head), transportCode(http.StatusBadRequest),
		fmt.Sprintf("Invalid Request: a message nests JSON deeper than %d levels", MaxJSONDepth))
}

// leadingID is the id of a single request whose body starts with head, when
// the id comes before the point the body was cut (a request's id usually
// precedes its params): a top-level "id" string or number. Anything else,
// a batch included, gives nil, which is written as null.
func leadingID(head []byte) json.RawMessage {
	dec := json.NewDecoder(bytes.NewReader(head))
	dec.UseNumber()
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return nil
	}
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return nil
		}
		if key != "id" {
			var skip json.RawMessage
			if dec.Decode(&skip) != nil {
				return nil
			}
			continue
		}
		val, err := dec.Token()
		if err != nil {
			return nil
		}
		switch v := val.(type) {
		case string:
			raw, _ := json.Marshal(v) //nolint:errchkjson // a string always encodes
			return raw
		case json.Number:
			return json.RawMessage(v.String())
		}
		return nil
	}
	return nil
}
