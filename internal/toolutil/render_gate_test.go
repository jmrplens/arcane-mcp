// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/api"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// hostileStrings are the string values the populated fixtures cycle through:
// everything an Arcane value could carry that would break Markdown or a
// terminal (HTML, links, emphasis, code spans, pipes, backslashes, ANSI and
// OSC sequences, C0/C1 controls, bidi overrides, fences, line breaks), and a
// plain identifier.
var hostileStrings = []string{
	"evil <script>alert(1)</script> [link](http://x.invalid) **b** _i_ `c` | pipe \\ \x1b[31mred\x1b[0m \x07\x00\u009b1m \u202egnp",
	"line1\nline2 ``` fence\r\n<b>\x1b]8;;http://x.invalid\x07osc\x1b]8;;\x07",
	"plain_value-1",
	"# heading\t* star > quote",
}

// identifiers are values a model copies from the text into its next call;
// each must appear in the text exactly as it is, wherever it lands (a field
// line, an array, a table cell, a bullet).
var identifiers = []string{
	"nginx@sha256:3f1a0c9e8b7d6a5f4e3d2c1b0a9f8e7d6c5b4a3f2e1d0c9b8a7f6e5d4c3b2a1f",
	"<none>:<none>",
	"/var/lib/docker/volumes/x/_data",
	"app_",
	"_private",
	"*/5 * * * *",
	"0 */2 * * 1-5",
	"my_container",
	"__init__",
	`C:\data\x`,
	"registry.example.com:5000/team/app:1.2",
	"web_1",
	"[ok]",
	"a*b",
}

// fixtureGen builds a value for a JSON Schema of the vendored document.
type fixtureGen struct {
	schemas map[string]any
	empty   bool
	n       int
}

const fixtureDepth = 6

func (g *fixtureGen) value(schema map[string]any, depth int) any {
	if ref, ok := schema["$ref"].(string); ok {
		name := strings.TrimPrefix(ref, "#/components/schemas/")
		target, _ := g.schemas[name].(map[string]any)
		if depth > fixtureDepth || target == nil {
			return nil
		}
		return g.value(target, depth+1)
	}
	for _, k := range []string{"oneOf", "anyOf", "allOf"} {
		if alts, ok := schema[k].([]any); ok && len(alts) > 0 {
			first, _ := alts[0].(map[string]any)
			return g.value(first, depth+1)
		}
	}
	if enum, ok := schema["enum"].([]any); ok && len(enum) > 0 {
		return enum[0]
	}
	switch schemaType(schema) {
	case "object":
		return g.object(schema, depth)
	case "array":
		if g.empty || depth > fixtureDepth {
			return []any{}
		}
		item, _ := schema["items"].(map[string]any)
		out := make([]any, 3)
		for i := range out {
			out[i] = g.value(item, depth+1)
		}
		return out
	case "string":
		g.n++
		return hostileStrings[g.n%len(hostileStrings)]
	case "integer":
		return 1234567
	case "number":
		return 2.5e9
	case "boolean":
		return true
	}
	return nil
}

func (g *fixtureGen) object(schema map[string]any, depth int) any {
	out := map[string]any{}
	if g.empty && depth > 0 {
		return out
	}
	props, _ := schema["properties"].(map[string]any)
	for name, p := range props {
		ps, _ := p.(map[string]any)
		if g.empty && name != "success" && name != "data" {
			continue
		}
		if g.empty && name == "data" {
			out[name] = g.zero(ps)
			continue
		}
		out[name] = g.value(ps, depth+1)
	}
	if extra, ok := schema["additionalProperties"].(map[string]any); ok && !g.empty && depth <= fixtureDepth {
		out["<b>key*"+strconv.Itoa(depth)+"</b>"] = g.value(extra, depth+1)
	}
	return out
}

// zero is the empty value of a data member: {} or [] by its schema.
func (g *fixtureGen) zero(schema map[string]any) any {
	if ref, ok := schema["$ref"].(string); ok {
		target, _ := g.schemas[strings.TrimPrefix(ref, "#/components/schemas/")].(map[string]any)
		return g.zero(target)
	}
	switch schemaType(schema) {
	case "array":
		return []any{}
	case "object":
		return map[string]any{}
	}
	return nil
}

func schemaType(schema map[string]any) string {
	switch t := schema["type"].(type) {
	case string:
		return t
	case []any:
		for _, x := range t {
			if s, _ := x.(string); s != "null" {
				return s
			}
		}
	}
	if _, ok := schema["properties"]; ok {
		return "object"
	}
	return ""
}

// responseSchemas maps operationId to the JSON success response schema.
func responseSchemas(t *testing.T) (byOperation map[string]map[string]any, components map[string]any) {
	t.Helper()
	var doc struct {
		Paths      map[string]map[string]json.RawMessage `json:"paths"`
		Components struct {
			Schemas map[string]any `json:"schemas"`
		} `json:"components"`
	}
	if err := json.Unmarshal(api.OpenAPI, &doc); err != nil {
		t.Fatal(err)
	}
	byOperation = map[string]map[string]any{}
	for _, methods := range doc.Paths {
		for _, raw := range methods {
			var op struct {
				OperationID string `json:"operationId"`
				Responses   map[string]struct {
					Content map[string]struct {
						Schema map[string]any `json:"schema"`
					} `json:"content"`
				} `json:"responses"`
			}
			if json.Unmarshal(raw, &op) != nil || op.OperationID == "" {
				continue
			}
			for _, code := range []string{"200", "201", "202"} {
				if c, ok := op.Responses[code].Content["application/json"]; ok {
					byOperation[op.OperationID] = c.Schema
					break
				}
			}
		}
	}
	return byOperation, doc.Components.Schemas
}

// fixtureResult runs a generated response body through Unwrap, as
// ReadResponse does with Arcane's answer.
func fixtureResult(t *testing.T, body any) *toolutil.Result {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err = dec.Decode(&v); err != nil {
		t.Fatal(err)
	}
	res, err := toolutil.Unwrap(v)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// genericFixtures are the shapes every action is also rendered with, whatever
// its schema: handlers' and downloads' results have none in the document.
func genericFixtures() map[string]map[string]any {
	return map[string]map[string]any{
		"status":        {"status": hostileStrings[0]},
		"text download": {"content": hostileStrings[1], "contentType": "text/plain", "bytes": json.Number("12"), "filename": hostileStrings[0], "note": hostileStrings[0]},
		"scalar list":   {"items": []any{hostileStrings[0], hostileStrings[3], "1. ordered", "- dash"}},
		"empty":         {},
		"identifiers":   identifierObject(),
		"identifier list": {"items": func() []any {
			out := make([]any, len(identifiers))
			for i, id := range identifiers {
				out[i] = map[string]any{"id": id, "name": identifiers[(i+1)%len(identifiers)]}
			}
			return out
		}()},
		"identifier bullets": {"items": stringsToAny(identifiers)},
	}
}

// identifierObject puts every identifier in a field of its own and all of
// them in one array field.
func identifierObject() map[string]any {
	out := map[string]any{"tags": stringsToAny(identifiers[:5])}
	for i, id := range identifiers {
		out[fmt.Sprintf("field%02d", i)] = id
	}
	return out
}

func stringsToAny(in []string) []any {
	out := make([]any, len(in))
	for i, s := range in {
		out[i] = s
	}
	return out
}

// TestRenderGate renders every catalog action, on every surface, with
// fixtures generated from its OpenAPI response schema (empty and populated,
// values full of hostile text) and with generic shapes (hostile text and
// common identifiers), and checks the text: no panic, the heading, no raw
// control byte or ANSI leftover, no tag or link Markdown would form outside
// fences and code spans, table rows as wide as their header, every fence
// closed, every identifier present exactly as it is, and the structured
// content untouched.
func TestRenderGate(t *testing.T) {
	specs, err := tools.AllSpecs()
	if err != nil {
		t.Fatal(err)
	}
	if err = toolutil.ValidateRendering(specs); err != nil {
		t.Fatalf("ValidateRendering: %v", err)
	}
	cat, err := actioncatalog.Build(specs, actioncatalog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	schemas, components := responseSchemas(t)
	surfaces := []toolutil.RenderOptions{
		{Surface: toolutil.SurfaceDynamic, Lookup: cat.Lookup},
		{Surface: toolutil.SurfaceMeta, Lookup: cat.Lookup, MetaToolName: actioncatalog.MetaToolName, IndividualToolName: actioncatalog.IndividualToolName},
		{Surface: toolutil.SurfaceIndividual, Lookup: cat.Lookup, MetaToolName: actioncatalog.MetaToolName, IndividualToolName: actioncatalog.IndividualToolName},
	}
	withSchema := 0
	for _, spec := range cat.Actions() {
		fixtures := genericFixtures()
		if schema, ok := schemas[spec.OperationID]; ok {
			withSchema++
			for _, empty := range []bool{true, false} {
				g := &fixtureGen{schemas: components, empty: empty}
				fixtures[fmt.Sprintf("schema empty=%v", empty)] = fixtureResult(t, g.value(schema, 0)).Data
			}
		}
		for name, fixture := range fixtures {
			for _, opts := range surfaces {
				checkRendering(t, spec, name, fixture, opts)
			}
		}
	}
	if withSchema < 300 {
		t.Fatalf("only %d actions had a response schema; the fixture generator lost track of the document", withSchema)
	}
}

// checkRendering renders one fixture for one surface and checks the text and
// the structured content.
func checkRendering(t *testing.T, spec *toolutil.ActionSpec, name string, fixture map[string]any, opts toolutil.RenderOptions) {
	t.Helper()
	label := fmt.Sprintf("%s/%s/%s", spec.ID, name, opts.Surface)
	before := toolutil.JSONText(fixture, "")
	res := toolutil.Finish(spec, &toolutil.Result{Data: fixture}, opts)
	if got := toolutil.JSONText(res.StructuredContent, ""); got != before {
		t.Fatalf("%s: structured content changed", label)
	}
	text := resultText(t, res)
	assertSafeText(t, label, text)
	if !strings.HasPrefix(name, "identifier") {
		return
	}
	for _, id := range identifiers {
		if !strings.Contains(text, id) {
			t.Errorf("%s: identifier %q not in the text as it is:\n%s", label, id, text)
		}
	}
}

// assertSafeText checks the envelope of a rendered text.
func assertSafeText(t *testing.T, label, text string) {
	t.Helper()
	if !strings.HasPrefix(text, "## ") {
		t.Errorf("%s: no heading:\n%s", label, text)
	}
	if problem := textProblem(text); problem != "" {
		t.Errorf("%s: %s:\n%s", label, problem, text)
	}
}

// textProblem describes what is unsafe in text, or returns "": a raw control
// character (a carriage return only before a line feed), an unclosed fence,
// what is left of an ANSI or OSC sequence outside fences (a JSON block spells
// ESC as \u001b), and outside fences and code spans
// a "<" that opens a tag or an autolink, a "[" that opens a link, or a table
// row whose cell count differs from its header's.
func textProblem(text string) string {
	return textProblemFor(text, "")
}

// textProblemFor is textProblem for a text rendered from input: what looks
// like an ANSI leftover but is already in input as it is (a value holding
// "[31m" without an ESC) is the value, not a leftover.
func textProblemFor(text, input string) string {
	if problem := rawProblem(text); problem != "" {
		return problem
	}
	fence := ""
	headerCells := -1
	for i, line := range strings.Split(text, "\n") {
		if fence != "" {
			if strings.TrimRight(line, "`") == "" && len(line) >= len(fence) {
				fence = ""
			}
			continue
		}
		if strings.HasPrefix(line, "```") {
			fence = line[:len(line)-len(strings.TrimLeft(line, "`"))]
			continue
		}
		if problem := lineProblemFor(line, input); problem != "" {
			return fmt.Sprintf("%s on line %d", problem, i+1)
		}
		switch {
		case !strings.HasPrefix(line, "| "):
			headerCells = -1
		case headerCells < 0:
			headerCells = cellCount(line)
		case cellCount(line) != headerCells:
			// GFM splits a row on its unescaped pipes before it reads code
			// spans, so the raw line is what counts.
			return fmt.Sprintf("table row on line %d has %d cells, header %d", i+1, cellCount(line), headerCells)
		}
	}
	if fence != "" {
		return "fence " + fence + " not closed"
	}
	return ""
}

// rawProblem finds a control or invisible character in text; a carriage
// return is allowed before a line feed.
func rawProblem(text string) string {
	for i, r := range text {
		if r == '\r' && strings.HasPrefix(text[i+1:], "\n") {
			continue
		}
		if (r < 0x20 && r != '\n' && r != '\t') || r == 0x7f || (r >= 0x80 && r <= 0x9f) || (r >= 0x202a && r <= 0x202e) || (r >= 0x2066 && r <= 0x2069) || (r >= 0x200b && r <= 0x200f) || r == 0x2028 || r == 0x2029 || r == 0xfeff {
			return fmt.Sprintf("raw control character %U", r)
		}
	}
	return ""
}

// lineProblemFor finds, on a line outside fences, an ANSI leftover that is
// not in input as it is (see textProblemFor), or outside code spans a "<"
// opening a tag or a "[" opening a link.
func lineProblemFor(line, input string) string {
	literal := literalText(input)
	for _, leftover := range []string{"[31m", "[0m", "]8;;"} {
		if strings.Contains(line, leftover) && !strings.Contains(literal, leftover) {
			return "ANSI leftover " + leftover
		}
	}
	// GFM splits a table row into cells before it reads their inlines, so
	// a construct cannot span cells.
	segments := []string{line}
	if strings.HasPrefix(line, "| ") {
		segments = splitCells(line)
	}
	for _, segment := range segments {
		plain := withoutCodeSpans(segment)
		if p := unescapedAt(plain, '<'); p >= 0 && p+1 < len(plain) && strings.ContainsAny(plain[p+1:p+2], "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ/!?") {
			return "unescaped < opening a tag"
		}
		if p := unescapedAt(plain, '['); p >= 0 && strings.Contains(plain[p:], "](") {
			return "unescaped [ opening a link"
		}
	}
	return ""
}

// sequence matches, independently of NormalizeText, an escape sequence a
// terminal would act on: ESC or the 8-bit CSI or OSC, with the C0 controls
// (but LF, CR, CAN, SUB and ESC) and DEL anywhere inside, then a CSI, an OSC
// or, after any intermediate bytes, a single final character. LF, CR, CAN,
// SUB or ESC is never that final character: by NormalizeText's own rule LF
// and CR end the sequence (a terminal would run them and go on), CAN and SUB
// cancel it and ESC starts the next one, so ESC ESC "0m" is the escape
// ESC "0" and leaves "m". U+2028, U+2029 and NEL can be a final character,
// for NormalizeText and the oracle alike.
var sequence = regexp.MustCompile(`(?:\x1b[\x00-\x09\x0b\x0c\x0e-\x17\x19\x1c-\x1f\x7f]*\[|\x{9b})[\x00-\x09\x0b\x0c\x0e-\x17\x19\x1c-\x1f\x7f\x20-\x3f]*[\x40-\x7e]?` +
	`|(?:\x1b[\x00-\x09\x0b\x0c\x0e-\x17\x19\x1c-\x1f\x7f]*\]|\x{9d})[^\x07\n]*?(?:\x07|\x1b\\|\x{9c}|(?m:$))` +
	`|\x1b[\x00-\x09\x0b\x0c\x0e-\x17\x19\x1c-\x1f\x7f\x20-\x2f]*[^\n\r\x18\x1a\x1b]?`)

// literalText is what input says as text, read as NormalizeText's contract
// reads it: each run of invalid UTF-8 one U+FFFD (strings.ToValidUTF8, so
// ESC followed by invalid bytes is ESC and one character, an nF escape),
// its escape sequences (sequence) removed, then its other control
// characters and the invisible ones (bidi controls, zero-width characters)
// but tabs and line breaks. Line breaks (a lone carriage return and the Unicode line
// and paragraph separators included) become line feeds, which keep the
// pieces of a joined input apart (no rendered line turns "[3\n1m" into
// "[31m": a value's line break becomes a space or a fence line). What looks
// like an ANSI leftover but is in it is the value: "00000000[31\x00m" and
// "[31\u200bm" hold no ESC, so the "[31m" they show once the NUL or the ZWSP
// is gone is literal text, which the value could have held as it is, while
// ESC NUL "[31m" is a red-text sequence a terminal would run and must leave
// nothing.
func literalText(input string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\t':
			return r
		case r == '\n' || r == '\r' || r == 0x2028 || r == 0x2029:
			return '\n'
		case r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f):
			return -1
		case (r >= 0x202a && r <= 0x202e) || (r >= 0x2066 && r <= 0x2069) || (r >= 0x200b && r <= 0x200f) || r == 0x061c || r == 0x2060 || r == 0xfeff:
			return -1
		}
		return r
	}, sequence.ReplaceAllString(strings.ToValidUTF8(input, "\uFFFD"), ""))
}

// TestLiteralText_ReadsInputAsNormalizeTextDoes pins the leftover oracle the
// fuzz targets rely on: what NormalizeText removes without an escape
// sequence (a control, an invisible character, invalid bytes after an ESC)
// can join its neighbors into text that looks like a leftover, and that
// text is the value's own; a real sequence leaves nothing.
func TestLiteralText_ReadsInputAsNormalizeTextDoes(t *testing.T) {
	for _, tc := range []struct{ input, want string }{
		{"[0\x1b\xc1\xe3m", "[0m"}, // one invalid run is one U+FFFD, ESC's final (FuzzEscapeInline seed 7a43b9238ae5c41f)
		{"[0\x1b\xc1m", "[0m"},
		{"[0\x1b\uFFFD\uFFFDm", "[0\uFFFDm"}, // two characters: ESC takes one
		{"[0\x1b\xc1\x1b\xe3m", "[0m"},       // two ESCs, two runs
		{"[3\x1b[m1m", "[31m"},
		{"[31\x00m", "[31m"},
		{"[31\u200bm", "[31m"},
		{"]8;\u202e;", "]8;;"},
		{"[0\u2060m\ufeff", "[0m"},
		{"[3\r1m", "[3\n1m"},
		{"[3\u20281m", "[3\n1m"},
		{"\x1b\x00[31m", ""},
		{"\x1b]8;;x\x07", ""},
		{"\u009b31m", ""},
		{"a\tb\xff", "a\tb\uFFFD"},
		{"[0\x1b\x1b0m", "[0m"},  // ESC starts the next escape (FuzzEscapeInline seed aa6dc89535c53d91)
		{"[0\x1b(\x1b0m", "[0m"}, // after an intermediate too
		{"[0\x1b(\x00Bm", "[0m"}, // a control between intermediate and final is stepped over
		{"[0\x1b\x18m", "[0m"},   // CAN cancels, and goes as a control
		{"[0\x1b\rm", "[0\nm"},   // a line break ends the escape and stays
		{"[0\x1b(\n1m", "[0\n1m"},
	} {
		if got := literalText(tc.input); got != tc.want {
			t.Errorf("literalText(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
}

// splitCells splits a table row on its unescaped pipes.
func splitCells(row string) []string {
	var cells []string
	start := 0
	for i := range len(row) {
		if row[i] == '|' && !escaped(row, i) {
			cells = append(cells, row[start:i])
			start = i + 1
		}
	}
	return append(cells, row[start:])
}

// withoutCodeSpans blanks the content of the code spans of line: a backtick
// run closed by the next later run of exactly the same length. A run of
// another length, longer included, neither closes it nor holds its closer, so
// "<`0“" has no span (its runs are one and two backticks long) and its "<"
// is plain text.
func withoutCodeSpans(line string) string {
	var b strings.Builder
	for i := 0; i < len(line); {
		if line[i] != '`' || escaped(line, i) {
			b.WriteByte(line[i])
			i++
			continue
		}
		j := backtickRunEnd(line, i)
		closer := -1
		for k := j; k < len(line); {
			if line[k] != '`' {
				k++
				continue
			}
			end := backtickRunEnd(line, k)
			if end-k == j-i {
				closer = end
				break
			}
			k = end
		}
		if closer < 0 {
			b.WriteString(line[i:j])
			i = j
			continue
		}
		b.WriteString("CODE")
		i = closer
	}
	return b.String()
}

// TestWithoutCodeSpans_RunLengths_CloseOnlyAnEqualRun pins the oracle the
// fuzz targets rely on to CommonMark's code span rule: a run is closed only
// by a later run of the same length, never by the tail of a longer one.
func TestWithoutCodeSpans_RunLengths_CloseOnlyAnEqualRun(t *testing.T) {
	for _, tc := range []struct{ line, want string }{
		{"<`0``", "<`0``"},     // runs of 1 and 2: no span (FuzzEscapeInline seed d4be269c96ae960d)
		{"`a``b`", "CODE"},     // the run of 2 is inside the span of 1
		{"``a`b``", "CODE"},    // the run of 1 is inside the span of 2
		{"`a`` <b", "`a`` <b"}, // the run of 2 does not close the run of 1
		{"x `a` <b", "x CODE <b"},
		{"\\`a` <b", "\\`a` <b"}, // an escaped backtick opens nothing
		{"``", "``"},
		{"", ""},
	} {
		t.Run(tc.line, func(t *testing.T) {
			if got := withoutCodeSpans(tc.line); got != tc.want {
				t.Fatalf("withoutCodeSpans(%q) = %q, want %q", tc.line, got, tc.want)
			}
		})
	}
}

// backtickRunEnd is the end of the run of backticks that starts at i.
func backtickRunEnd(line string, i int) int {
	for i < len(line) && line[i] == '`' {
		i++
	}
	return i
}

// cellCount is the number of cells of a table row: its unescaped pipes less
// one.
func cellCount(row string) int {
	n := 0
	for i := range len(row) {
		if row[i] == '|' && !escaped(row, i) {
			n++
		}
	}
	return n - 1
}

// escaped reports a character preceded by an odd run of backslashes.
func escaped(line string, i int) bool {
	run := 0
	for j := i - 1; j >= 0 && line[j] == '\\'; j-- {
		run++
	}
	return run%2 == 1
}

// unescapedAt is the position of the first c in line not preceded by an odd
// run of backslashes, or -1.
func unescapedAt(line string, c byte) int {
	for i := range len(line) {
		if line[i] == c && !escaped(line, i) {
			return i
		}
	}
	return -1
}
