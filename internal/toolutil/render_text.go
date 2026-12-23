// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"
)

// Text primitives of the result renderer. Every value that reaches the text
// comes from Arcane, which stores what Docker, compose files, image labels,
// registries and users put there, so it is untrusted: it may carry terminal
// escape sequences, control bytes, raw HTML, links or emphasis that would
// change what the rest of the text means. The rules are:
//
//   - NormalizeText (control bytes and ANSI escape sequences out) runs on
//     every value before it is escaped, and once more on the finished text;
//   - EscapeInline runs on every value and key written on a field line, a
//     bullet, a table cell (with EscapeCell) or a heading (EscapeHeading),
//     and keeps the value exact for a model that copies it from the raw
//     text: plain when Markdown would read it as plain text, a code span
//     for a single token that would not, backslashes only where a construct
//     would really form;
//   - Fenced writes multi-line text verbatim, apart from NormalizeText, in a
//     fence longer than any backtick run in it.
//
// None of this touches the structured content, which is Arcane's value as it
// arrived.

// NormalizeText strips from s what has no place in a text a model reads: ANSI
// escape sequences (CSI, OSC and nF escapes, in their 7-bit and 8-bit forms),
// C0 control bytes other than tab and line feed, DEL, C1 controls, the
// Unicode bidirectional marks, embeddings, overrides and isolates, and the
// invisible zero-width characters (ZWSP, ZWNJ, ZWJ, word joiner, BOM), all of
// which can make text read differently from what it holds. A carriage return
// is kept before a line feed (CRLF text stays CRLF); a lone one, which a
// terminal uses to overwrite the line, becomes a line feed, as do the Unicode
// line and paragraph separators. Invalid UTF-8 becomes U+FFFD. Everything
// else is kept.
func NormalizeText(s string) string {
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "\uFFFD")
	}
	if !strings.ContainsFunc(s, isStripped) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == 0x1b:
			i += skipEscape(&b, s[i+size:]) + size
			continue
		case r == 0x9b: // 8-bit CSI
			i += skipCSI(&b, s[i+size:]) + size
			continue
		case r == 0x9d: // 8-bit OSC
			i += oscLength(s[i+size:]) + size
			continue
		case r == '\r' && strings.HasPrefix(s[i+size:], "\n"):
			b.WriteRune(r)
		case r == '\r' || r == 0x2028 || r == 0x2029:
			b.WriteByte('\n')
		case !isStripped(r):
			b.WriteRune(r)
		}
		i += size
	}
	return b.String()
}

// isStripped reports a rune NormalizeText removes (or that opens a sequence
// it removes).
func isStripped(r rune) bool {
	switch {
	case r == '\t' || r == '\n':
		return false
	case r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f):
		return true
	case r >= 0x202a && r <= 0x202e, r >= 0x2066 && r <= 0x2069, r == 0x200e, r == 0x200f, r == 0x061c:
		return true // bidirectional controls
	case r >= 0x200b && r <= 0x200d, r == 0x2060, r == 0xfeff, r == 0x2028, r == 0x2029:
		return true // zero-width characters and Unicode line separators
	}
	return false
}

// inSequence reports a byte a terminal handles inside an escape sequence
// without ending it: a C0 control other than a line break, CAN, SUB and ESC
// (it is executed, and a tab moves the cursor), or DEL (ignored). ESC NUL
// [31m and ESC [3 NUL 1m are both red text on a terminal, so the stripper
// steps over these bytes too, writing the tabs to b, rather than ending the
// sequence early and leaving "[31m" or "1m" behind as text. A line break
// still ends a sequence, so none spans lines; CAN and SUB cancel one, and
// ESC starts the next.
func inSequence(b *strings.Builder, c byte) bool {
	switch c {
	case '\n', '\r', 0x18, 0x1a, 0x1b:
		return false
	case '\t':
		b.WriteByte(c)
		return true
	}
	return c < 0x20 || c == 0x7f
}

// skipEscape is the length of the escape sequence that follows an ESC byte
// in s: a CSI ("[" ... final byte), an OSC ("]" ... BEL or ST), or an nF
// escape (intermediate bytes, then one final character); see inSequence for
// the control bytes inside it.
func skipEscape(b *strings.Builder, s string) int {
	i := 0
	for i < len(s) && (inSequence(b, s[i]) || (s[i] >= 0x20 && s[i] <= 0x2f)) {
		i++
	}
	if i == len(s) {
		return i
	}
	switch {
	case s[i] == '[' && !hasIntermediate(s[:i]):
		return i + 1 + skipCSI(b, s[i+1:])
	case s[i] == ']' && !hasIntermediate(s[:i]):
		return i + 1 + oscLength(s[i+1:])
	case s[i] < 0x20:
		return i // a line break, CAN, SUB or ESC ends the sequence
	}
	_, size := utf8.DecodeRuneInString(s[i:])
	return i + size
}

// hasIntermediate reports an nF intermediate byte (0x20-0x2f) in s.
func hasIntermediate(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool { return r >= 0x20 && r <= 0x2f })
}

// skipCSI is the length of a CSI sequence's parameters and final byte
// (0x40-0x7e); an unfinished sequence runs to the end of s. See inSequence
// for the control bytes inside it.
func skipCSI(b *strings.Builder, s string) int {
	for i := range len(s) {
		if s[i] >= 0x40 && s[i] <= 0x7e {
			return i + 1
		}
		if inSequence(b, s[i]) {
			continue
		}
		if s[i] < 0x20 || s[i] > 0x3f {
			// Not a parameter or intermediate byte: the sequence is broken,
			// stop here and let the byte be judged on its own.
			return i
		}
	}
	return len(s)
}

// oscLength is the length of an OSC sequence's text and terminator (BEL, ESC
// "\" or the 8-bit ST); an unfinished sequence runs to the end of the line.
func oscLength(s string) int {
	for i := range len(s) {
		switch {
		case s[i] == 0x07:
			return i + 1
		case s[i] == 0x1b && i+1 < len(s) && s[i+1] == '\\':
			return i + 2
		case s[i] == '\n':
			return i
		case strings.HasPrefix(s[i:], "\u009c"):
			return i + len("\u009c")
		}
	}
	return len(s)
}

// EscapeInline makes s safe to write inline on one line of Markdown (a field
// line's value, a bullet, a table cell, a heading) while keeping it exact for
// a model that reads the raw text and copies the value back. Line breaks fold
// into spaces and NormalizeText runs first. Then:
//
//   - a value Markdown would read as plain text is written as it is:
//     <none>:<none> is not, but my_container, /var/lib/docker/volumes/x/_data,
//     app_, nginx@sha256:… and */5 * * * * are;
//   - a single token (no spaces) that would form a construct is written as a
//     code span, whose content Markdown never interprets, with a fence longer
//     than any backtick run in it: `<none>:<none>`;
//   - text with spaces gets a backslash only where Markdown would really form
//     a construct: a "<" that opens a tag, a comment or an autolink, a "["
//     followed later by "](" or "][", emphasis delimiters ("*", "_") that
//     have a matching closer, and backtick runs that have a matching run.
//     A backslash right before an escaped character is doubled so the escape
//     holds; any other backslash (C:\data) is left alone.
func EscapeInline(s string) string {
	return inlineText(oneLine(NormalizeText(s)), false)
}

// inlineText applies EscapeInline's rule to a normalized, single-line s; in a
// table cell, pipes are escaped too, and a token with a backslash right
// before a pipe gets backslash escapes rather than a code span (see
// codeSpan).
func inlineText(s string, cell bool) string {
	esc := escapeConstructs(s)
	spanFits := !cell || !strings.Contains(s, `\|`)
	switch {
	case esc != s && isToken(s) && spanFits:
		return codeSpan(s, cell)
	case cell:
		return escapeCell(esc)
	}
	return esc
}

// isToken reports a non-empty text without spaces.
func isToken(s string) bool {
	return s != "" && !strings.ContainsAny(s, " \t")
}

// codeSpan writes s as a code span with a fence longer than any backtick run
// in s, padded with a space when s starts or ends with a backtick. In a table
// cell every pipe gets one backslash, which GFM's table parser removes again
// before it reads the span. A cell value with a backslash right before a pipe
// never gets here (see inlineText): its span would hold \\|, which a parser
// that counts the backslash run reads as an escaped backslash and a live
// pipe that splits the cell, and inside a span the backslash itself cannot
// be escaped. Such a value is written with backslash escapes instead.
func codeSpan(s string, cell bool) string {
	if cell {
		s = strings.ReplaceAll(s, "|", `\|`)
	}
	fence := strings.Repeat("`", longestRun(s, '`')+1)
	pad := ""
	if strings.HasPrefix(s, "`") || strings.HasSuffix(s, "`") {
		pad = " "
	}
	return fence + pad + s + pad + fence
}

// longestRun is the length of the longest run of c in s.
func longestRun(s string, c byte) int {
	longest, run := 0, 0
	for i := range len(s) {
		if s[i] != c {
			run = 0
			continue
		}
		run++
		longest = max(longest, run)
	}
	return longest
}

// escapeName makes s safe where its neighbors on the line could pair with
// it: a bold field key (**key**), one value of an inline array joined with
// commas, a field name in a list. Besides what EscapeInline escapes, any
// "*", backtick, "[" and an underscore at a word edge counts, since its
// partner may be in the next value. A token that has one is a code span;
// other text gets backslashes.
func escapeName(s string) string {
	s = oneLine(NormalizeText(s))
	constructs := constructMarks(s)
	esc := backslashMarked(s, func(i int) bool {
		if constructs[i] {
			return true
		}
		switch s[i] {
		case '*', '`', '[':
			return true
		case '_':
			return i == 0 || i == len(s)-1 || !isWordByte(s[i-1]) || !isWordByte(s[i+1])
		}
		return false
	})
	if esc != s && isToken(s) {
		return codeSpan(s, false)
	}
	return esc
}

// isWordByte reports a letter, a digit, or a byte of a multi-byte character.
func isWordByte(c byte) bool {
	return c >= 0x80 || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

// backslashMarked puts a backslash before each character of s at which
// marked holds, doubling the backslashes right before it so the escape
// holds; it returns s itself when nothing is marked.
func backslashMarked(s string, marked func(i int) bool) string {
	var b strings.Builder
	run, found := 0, false
	for i := range len(s) {
		if s[i] == '\\' {
			run++
			b.WriteByte('\\')
			continue
		}
		if marked(i) {
			found = true
			b.WriteString(strings.Repeat(`\`, run+1))
		}
		run = 0
		b.WriteByte(s[i])
	}
	if !found {
		return s
	}
	return b.String()
}

// escapeConstructs puts a backslash before each character of s that would
// open a Markdown construct (see EscapeInline), and returns s itself when
// there is none.
func escapeConstructs(s string) string {
	mark := constructMarks(s)
	return backslashMarked(s, func(i int) bool { return mark[i] })
}

// constructMarks marks the characters of s that open a Markdown construct: a
// "<" before a tag or autolink, a "[" before a later "](" or "][", every
// emphasis delimiter of a kind that pairs, every backtick when two runs
// pair.
func constructMarks(s string) []bool {
	mark := make([]bool, len(s))
	// A "[" opens a link when a "](" or "][" follows it anywhere later.
	linkEnd := max(strings.LastIndex(s, "]("), strings.LastIndex(s, "]["))
	for i := range len(s) {
		switch s[i] {
		case '<':
			mark[i] = i+1 < len(s) && opensTag(s[i+1])
		case '[':
			mark[i] = i < linkEnd
		}
	}
	for _, c := range []byte{'*', '_', '`'} {
		pairs := hasCodeSpan(s)
		if c != '`' {
			pairs = hasEmphasis(s, c)
		}
		if !pairs {
			continue
		}
		for i := range len(s) {
			if s[i] == c {
				mark[i] = true
			}
		}
	}
	return mark
}

// opensTag reports a character after "<" that starts raw HTML (a tag, a
// closing tag, a comment, a declaration, a processing instruction) or an
// autolink (a URI scheme or an e-mail address both start with a letter).
func opensTag(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '/' || c == '!' || c == '?'
}

// hasEmphasis reports a delimiter run of c (* or _) that can open emphasis
// followed by one that can close it, by CommonMark's flanking rules.
func hasEmphasis(s string, c byte) bool {
	opened := false
	for i := 0; i < len(s); {
		if s[i] != c {
			i++
			continue
		}
		end, canOpen, canClose := delimiterRun(s, i)
		if opened && canClose {
			return true
		}
		opened = opened || canOpen
		i = end
	}
	return false
}

// delimiterRun reads the run of s[i] (* or _) that starts at i and returns
// where it ends and whether it can open or close emphasis.
func delimiterRun(s string, i int) (end int, canOpen, canClose bool) {
	c := s[i]
	end = i
	for end < len(s) && s[end] == c {
		end++
	}
	prev, next := byte(' '), byte(' ')
	if i > 0 {
		prev = s[i-1]
	}
	if end < len(s) {
		next = s[end]
	}
	left := !isSpace(next) && (!isPunct(next) || isSpace(prev) || isPunct(prev))
	right := !isSpace(prev) && (!isPunct(prev) || isSpace(next) || isPunct(next))
	if c == '_' {
		return end, left && (!right || isPunct(prev)), right && (!left || isPunct(next))
	}
	return end, left, right
}

// hasCodeSpan reports a backtick run followed later by a run of the same
// length, which Markdown reads as a code span.
func hasCodeSpan(s string) bool {
	seen := map[int]bool{}
	for i := 0; i < len(s); {
		if s[i] != '`' {
			i++
			continue
		}
		j := i
		for j < len(s) && s[j] == '`' {
			j++
		}
		if seen[j-i] {
			return true
		}
		seen[j-i] = true
		i = j
	}
	return false
}

// isSpace reports a space or a tab (the only whitespace left on a line).
func isSpace(c byte) bool { return c == ' ' || c == '\t' }

// isPunct reports ASCII punctuation; bytes of multi-byte characters count as
// letters.
func isPunct(c byte) bool {
	return strings.IndexByte("!\"#$%&'()*+,-./:;<=>?@[\\]^_`{|}~", c) >= 0
}

// EscapeHeading makes s safe as the text of a heading: EscapeInline, and a
// closing run of "#", which a heading would drop, is kept literal (a token
// becomes a code span, other text gets a backslash before the run).
func EscapeHeading(s string) string {
	t := EscapeInline(s)
	trimmed := strings.TrimRight(t, "#")
	if trimmed == t || (trimmed != "" && !strings.HasSuffix(trimmed, " ")) {
		return t
	}
	if norm := oneLine(NormalizeText(s)); isToken(norm) {
		return codeSpan(norm, false)
	}
	return trimmed + `\` + t[len(trimmed):]
}

// escapeBullet makes s safe as the text of a "- " bullet: EscapeInline, and
// text that would open a block of its own inside the item (a heading, a
// quote, a nested list, a rule, a fence, a task box or a link definition)
// is kept literal: a token becomes a code span, other text gets a backslash
// in front.
func escapeBullet(s string) string {
	t := EscapeInline(s)
	if t == "" || !opensBlock(t) {
		return t
	}
	if norm := oneLine(NormalizeText(s)); isToken(norm) {
		return codeSpan(norm, false)
	}
	return `\` + t
}

// opensBlock reports a line that Markdown would read as the start of a block
// rather than a paragraph.
func opensBlock(t string) bool {
	afterRun := func(c byte) (int, bool) {
		n := 0
		for n < len(t) && t[n] == c {
			n++
		}
		return n, n == len(t) || isSpace(t[n])
	}
	switch t[0] {
	case '>', '[':
		return true
	case '#':
		n, spaced := afterRun('#')
		return n <= 6 && spaced
	case '-', '+', '*':
		if _, spaced := afterRun(t[0]); spaced {
			return true
		}
	case '~', '`':
		n, _ := afterRun(t[0])
		return n >= 3
	}
	if r := strings.ReplaceAll(t, " ", ""); len(r) >= 3 && strings.Trim(r, "_") == "" {
		return true // a rule of underscores ("-" and "*" ones are lists above)
	}
	return orderedMarker(t)
}

// orderedMarker reports text that opens with an ordered-list marker: one to
// nine digits, then "." or ")" and a space or the end.
func orderedMarker(s string) bool {
	i := 0
	for i < len(s) && i < 9 && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i == 0 || i >= len(s) || (s[i] != '.' && s[i] != ')') {
		return false
	}
	return i+1 == len(s) || isSpace(s[i+1])
}

// EscapeCell makes s safe as a table cell: EscapeInline, and every pipe is
// escaped. GFM reads a backslash before a pipe as escaping it, so outside a
// code span a run of backslashes in front of a pipe is doubled first: `a\|b`
// stays one cell that reads a\|b, not two cells. Such a value is never a
// code span, where the run could not be doubled (see codeSpan): _\|_ is
// written \_\\\|\_, not as a span.
func EscapeCell(s string) string {
	return inlineText(oneLine(NormalizeText(s)), true)
}

// escapeCell escapes the pipes of an inline-escaped, single-line s.
func escapeCell(s string) string {
	if !strings.Contains(s, "|") {
		return s
	}
	var b strings.Builder
	run := 0
	for _, r := range s {
		switch r {
		case '\\':
			run++
			continue
		case '|':
			b.WriteString(strings.Repeat(`\`, 2*run+1))
			b.WriteRune('|')
		default:
			b.WriteString(strings.Repeat(`\`, run))
			b.WriteRune(r)
		}
		run = 0
	}
	b.WriteString(strings.Repeat(`\`, run))
	return b.String()
}

// oneLine folds line breaks into spaces.
func oneLine(s string) string {
	if !strings.ContainsAny(s, "\r\n") {
		return s
	}
	return strings.Join(strings.Fields(strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ").Replace(s)), " ")
}

// ellipsis marks text a server-written cut shortened: three ASCII dots, so
// result text stays printable ASCII (D47).
const ellipsis = "..."

// cut shortens s to n runes, the last three of them the ellipsis.
func cut(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:max(n-len(ellipsis), 0)]) + ellipsis
}

// Fenced returns content in a fenced code block tagged lang, verbatim apart
// from NormalizeText, with a fence longer than any backtick run inside it, so
// nothing in the content can close the block early.
func Fenced(lang, content string) string {
	var b strings.Builder
	writeFenced(&b, lang, content)
	return b.String()
}

// writeFenced is Fenced writing to b.
func writeFenced(b *strings.Builder, lang, content string) {
	content = NormalizeText(content)
	fence := "```"
	for strings.Contains(content, fence) {
		fence += "`"
	}
	b.WriteString(fence + lang + "\n")
	b.WriteString(content)
	if !strings.HasSuffix(content, "\n") {
		b.WriteString("\n")
	}
	b.WriteString(fence + "\n")
}

// indentedJSON encodes v indented, without HTML escaping; a value JSON
// cannot encode is written with %v.
func indentedJSON(v any) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return fmt.Sprintf("%v\n", v)
	}
	return buf.String()
}
