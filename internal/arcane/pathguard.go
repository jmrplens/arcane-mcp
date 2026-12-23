// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package arcane

import (
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// ErrDotSegment reports a request path, or an argument headed for one, that
// has a "." or ".." segment. Nothing was sent: the client refuses such a path
// before any request leaves, and the executor refuses such an argument before
// the request is built (D51).
//
// A dot segment changes the route once something resolves the path: "."
// drops out and ".." removes the segment before it, so
// DELETE /agents/0/volumes/.. names DELETE /agents/0, the
// environment itself. Arcane's own router does not resolve dot segments, but
// a reverse proxy in front of it may (Traefik's default path sanitizing,
// nginx with a URI in proxy_pass). The path is refused, never rewritten: a
// rewritten path would not be the request the action built.
var ErrDotSegment = errors.New("dot segment refused, nothing was sent to Arcane")

// DotSegment is a "." or ".." component found by HasDotSegment.
type DotSegment struct {
	// Name is the component itself, "." or "..".
	Name string
	// Decoded is true when the component appears only once the
	// percent-encoding of the text is undone, as in "%2e%2e" or "..%2F".
	Decoded bool
}

// String describes the segment for a message: its quoted name, followed by
// "once percent-decoded" when that is the only form it appears in.
func (s DotSegment) String() string {
	if s.Decoded {
		return strconv.Quote(s.Name) + " once percent-decoded"
	}
	return strconv.Quote(s.Name)
}

// HasDotSegment reports whether text, a request path or a value headed for
// one, has a "." or ".." component, and returns the first one found.
//
// The text is read as given first and, when nothing is found there, once the
// escapes that can make a dot segment are undone (dotSegmentEscapes), in
// either case of hex digits. It is decoded once: a value encoded twice
// ("%252e") names the escape, not the dot. Components are split on "/" and
// "\" (a backslash is a separator to some proxies and to Windows file
// servers). A component is a dot segment only when it is exactly "." or "..",
// so a component that names a resource ("v1.2", "..a", "a..b", "...") is
// never reported.
//
// It is the one statement of the rule: the client applies it to every
// escaped request path (checkedURL), and the executor to every path argument
// as the caller wrote it, so the two cannot come to differ.
func HasDotSegment(text string) (DotSegment, bool) {
	if name, found := dotComponent(text); found {
		return DotSegment{Name: name}, true
	}
	if name, found := dotComponent(dotSegmentEscapes.Replace(text)); found {
		return DotSegment{Name: name, Decoded: true}, true
	}
	return DotSegment{}, false
}

// dotComponent returns the first component of text that is exactly "." or
// "..", and whether there is one.
func dotComponent(text string) (string, bool) {
	for _, component := range strings.FieldsFunc(text, isPathSeparator) {
		if component == "." || component == ".." {
			return component, true
		}
	}
	return "", false
}

// isPathSeparator reports whether r separates path components.
func isPathSeparator(r rune) bool { return r == '/' || r == '\\' }

// dotSegmentEscapes undoes the escapes that can make a dot segment: a dot and
// either separator, with either case of hex digits.
//
// HasDotSegment reads the decoded form through it rather than through
// url.PathUnescape, so that an escape that cannot be undone ("%zz") does not
// hide one that can elsewhere in the text: url.PathUnescape fails on the
// whole text and decodes nothing. Only these six escapes produce a dot or a
// separator, and a component is a dot segment only when it is made of dots,
// so on text url.PathUnescape can decode this finds the same segments. The
// replacement is one pass, so an escaped escape stays an escape.
var dotSegmentEscapes = strings.NewReplacer(
	"%2e", ".", "%2E", ".",
	"%2f", "/", "%2F", "/",
	"%5c", `\`, "%5C", `\`,
)

// CheckPath returns an error wrapping ErrDotSegment when path, an API path
// relative to /api in its escaped form (Request.Path), has a dot segment.
// The message names the segment only, never the path: the path carries
// every argument of the request (a webhook token among them), and quoting it
// would keep whatever a hand-built path failed to escape (D47).
func CheckPath(path string) error {
	if seg, found := HasDotSegment(path); found {
		return fmt.Errorf("arcane: %w: the request path has the segment %s", ErrDotSegment, seg)
	}
	return nil
}

// checkedURL is URL for a request about to leave: it refuses a path with a
// dot segment (CheckPath) before anything is sent. Every request the client
// makes, WebSocket dials and the session's token calls included, builds its
// URL here, so the rule also covers paths a handler builds by hand.
func (c *Client) checkedURL(path string, query url.Values) (string, error) {
	if err := CheckPath(path); err != nil {
		return "", err
	}
	return c.URL(path, query), nil
}
