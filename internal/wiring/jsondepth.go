// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package wiring

// MaxJSONDepth is how deeply one JSON-RPC message may nest JSON objects and
// arrays, on stdio (a line) and over HTTP (a request body). No message this
// server takes comes near it (the deepest argument is a few objects inside a
// few arrays); a message past it is refused before anything decodes it,
// since decoding cost grows with depth faster than with size.
// gitlab-mcp-server bounds its inbound JSON at the same depth. A batch's own
// array is not counted: each message in it gets the whole bound.
const MaxJSONDepth = 100

// jsonDepth measures the nesting of a JSON text fed to it in chunks. It
// counts brackets and braces outside string literals, which is all nesting
// depth is, in one pass and without validating: a malformed text is refused
// by the decoder behind it anyway. The first significant byte decides
// whether the text is a batch, whose array adds one level to the bound.
type jsonDepth struct {
	limit    int
	depth    int
	started  bool
	inString bool
	escaped  bool
	exceeded bool
}

// newJSONDepth is a scanner that trips once one message nests past limit.
func newJSONDepth(limit int) *jsonDepth { return &jsonDepth{limit: limit} }

// scan folds chunk into the measurement and reports whether the bound has
// been passed (by this chunk or an earlier one).
func (d *jsonDepth) scan(chunk []byte) bool {
	if d.exceeded {
		return true
	}
	for _, c := range chunk {
		if d.inString {
			d.scanString(c)
			continue
		}
		if !d.started {
			d.start(c)
		}
		switch c {
		case '"':
			d.inString = true
		case '[', '{':
			d.depth++
			if d.depth > d.limit {
				d.exceeded = true
				return true
			}
		case ']', '}':
			// Never below zero: stray closers must not hide the openers
			// after them.
			d.depth = max(d.depth-1, 0)
		}
	}
	return false
}

// scanString takes a byte inside a string literal: only the quote that ends
// it matters, and a backslash hides the byte after it.
func (d *jsonDepth) scanString(c byte) {
	switch {
	case d.escaped:
		d.escaped = false
	case c == '\\':
		d.escaped = true
	case c == '"':
		d.inString = false
	}
}

// start takes a byte before the text has begun: the first that is not white
// space begins it, and allows one level more for a batch's array.
func (d *jsonDepth) start(c byte) {
	switch c {
	case ' ', '\t', '\r', '\n':
		return
	case '[':
		d.limit++
	}
	d.started = true
}

// exceedsJSONDepth reports whether raw nests objects and arrays deeper than
// limit, counting every level (a batch's array included).
func exceedsJSONDepth(raw []byte, limit int) bool {
	d := newJSONDepth(limit)
	d.started = true // no batch allowance
	return d.scan(raw)
}

// exceedsMessageDepth reports whether a JSON-RPC frame (one message or a
// batch) holds a message nested deeper than limit.
func exceedsMessageDepth(frame []byte, limit int) bool {
	return newJSONDepth(limit).scan(frame)
}
