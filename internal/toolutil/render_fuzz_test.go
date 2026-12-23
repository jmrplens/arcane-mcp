// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil_test

import (
	"bytes"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// fuzzCatalog is the served catalog the render fuzzers draw actions from,
// built once per process.
var fuzzCatalog = sync.OnceValues(func() (*actioncatalog.Catalog, error) {
	specs, err := tools.AllSpecs()
	if err != nil {
		return nil, err
	}
	return actioncatalog.Build(specs, actioncatalog.Options{})
})

// renderSeeds are response bodies as Arcane sends them (envelopes, lists,
// pagination, downloads) and the gate's generic fixtures, hostile text and
// identifiers included.
func renderSeeds(tb testing.TB) [][]byte {
	tb.Helper()
	seeds := []string{
		`{"success":true,"data":[{"id":"c1","names":["/web_1"],"image":"nginx:latest","state":"running","labels":{"a":"b"}}],"pagination":{"totalItems":12,"currentPage":1,"totalPages":6}}`,
		`{"success":true,"data":{"id":"v1","name":"data","mountpoint":"/var/lib/docker/volumes/x/_data","options":null}}`,
		`{"success":true,"data":null}`,
		`{"success":true}`,
		`[1,"two",null,{"three":3}]`,
		`"just text"`,
		`{"items":null,"pagination":{"totalItems":"4"}}`,
		`{"content":"line1\r\nline2\u001b[31m","contentType":"text/plain","bytes":12}`,
		`{"status":"ok","multi":"a\nb\n` + "```" + `c","nested":{"deep":[{"x":[]}]}}`,
	}
	out := make([][]byte, 0, len(seeds)+len(genericFixtures()))
	for _, s := range seeds {
		out = append(out, []byte(s))
	}
	for _, fixture := range genericFixtures() {
		data, err := json.Marshal(fixture)
		if err != nil {
			tb.Fatal(err)
		}
		out = append(out, data)
	}
	return out
}

// FuzzFinish renders an arbitrary JSON response, unwrapped as ReadResponse
// does, for an action of the catalog on one of the three surfaces, and
// checks what TestRenderGate checks on its fixtures: no panic, the heading,
// no raw control character or ANSI leftover, no tag or link outside fences
// and code spans, table rows as wide as their header, every fence closed,
// the structured content untouched; and also that the text is stable under
// NormalizeText and the same on a second rendering.
func FuzzFinish(f *testing.F) {
	cat, catErr := fuzzCatalog()
	if catErr != nil {
		f.Fatal(catErr)
	}
	actions := cat.Actions()
	for i, seed := range renderSeeds(f) {
		f.Add(uint16(i*37), uint8(i), seed)
	}
	surfaces := []toolutil.RenderOptions{
		{Surface: toolutil.SurfaceDynamic, Lookup: cat.Lookup},
		{Surface: toolutil.SurfaceMeta, Lookup: cat.Lookup, MetaToolName: actioncatalog.MetaToolName, IndividualToolName: actioncatalog.IndividualToolName},
		{Surface: toolutil.SurfaceIndividual, Lookup: cat.Lookup, MetaToolName: actioncatalog.MetaToolName, IndividualToolName: actioncatalog.IndividualToolName},
	}
	f.Fuzz(func(t *testing.T, action uint16, surface uint8, body []byte) {
		dec := json.NewDecoder(bytes.NewReader(body))
		dec.UseNumber()
		var v any
		if dec.Decode(&v) != nil {
			return
		}
		res, err := toolutil.Unwrap(v)
		if err != nil {
			return // a failure envelope is an error, never rendered
		}
		spec := actions[int(action)%len(actions)]
		opts := surfaces[int(surface)%len(surfaces)]
		before := toolutil.JSONText(res.Data, "")
		out := toolutil.Finish(spec, res, opts)
		if got := toolutil.JSONText(out.StructuredContent, ""); got != before {
			t.Fatalf("%s: structured content changed:\n%s\n%s", spec.ID, before, got)
		}
		text := resultText(t, out)
		if !strings.HasPrefix(text, "## ") {
			t.Fatalf("%s: no heading:\n%s", spec.ID, text)
		}
		// The input is the body as it is (a map in a table cell is written
		// as JSON, which spells ESC as \u001b) and its strings decoded.
		input := string(body) + "\n" + strings.Join(decodedStrings(v, nil), "\n")
		if problem := textProblemFor(text, input); problem != "" {
			t.Fatalf("%s: %s:\n%s", spec.ID, problem, text)
		}
		if !utf8.ValidString(text) {
			t.Fatalf("%s: invalid UTF-8 in the text", spec.ID)
		}
		if again := toolutil.NormalizeText(text); again != text {
			t.Fatalf("%s: the text changes under NormalizeText:\n%q\n%q", spec.ID, text, again)
		}
		if again := resultText(t, toolutil.Finish(spec, res, opts)); again != text {
			t.Fatalf("%s: two renderings differ:\n%s\n---\n%s", spec.ID, text, again)
		}
	})
}

// decodedStrings appends the keys and string values in v to out.
func decodedStrings(v any, out []string) []string {
	switch t := v.(type) {
	case string:
		out = append(out, t)
	case []any:
		for _, x := range t {
			out = decodedStrings(x, out)
		}
	case map[string]any:
		for k, x := range t {
			out = decodedStrings(x, append(out, k))
		}
	}
	return out
}

// FuzzNormalizeText checks NormalizeText on arbitrary text: valid UTF-8, no
// character it strips (a carriage return only before a line feed), and
// idempotent.
func FuzzNormalizeText(f *testing.F) {
	for _, s := range hostileStrings {
		f.Add(s)
	}
	for _, s := range []string{"a\r\nb\rc\u2028d", "\x1b[31;1mred\x1b[0m", "\x1b]8;;http://x\x1b\\link\x1b]8;;\x07", "\u009b1m\u009dtitle\u009c", "\x1b(B\x1b", "\xff\xfe", "\u200b\u202e\ufeff"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		got := toolutil.NormalizeText(s)
		if !utf8.ValidString(got) {
			t.Fatalf("invalid UTF-8: %q", got)
		}
		if problem := rawProblem(got); problem != "" {
			t.Fatalf("%s in %q (from %q)", problem, got, s)
		}
		if again := toolutil.NormalizeText(got); again != got {
			t.Fatalf("not idempotent: %q -> %q -> %q", s, got, again)
		}
		if len(got) > len(s)+2*countInvalid(s) {
			t.Fatalf("NormalizeText grew %q to %q", s, got)
		}
	})
}

// countInvalid counts the bytes of s that are not part of valid UTF-8 (each
// becomes part of one three-byte U+FFFD at most).
func countInvalid(s string) int {
	n := 0
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size == 1 {
			n++
		}
		i += size
	}
	return n
}

// FuzzEscapeInline checks the inline escapers on arbitrary values: one
// line, stable under NormalizeText, no tag or link Markdown would form
// outside code spans, a table cell as one cell, a heading without a closing
// "#" run; and a value made only of letters, digits and "-" is written as it
// is.
func FuzzEscapeInline(f *testing.F) {
	for _, s := range append(append([]string{}, hostileStrings...), identifiers...) {
		f.Add(s)
	}
	f.Add("a | b `c` [d](e) <f> *g* _h_ ## ")
	f.Fuzz(func(t *testing.T, s string) {
		for name, got := range map[string]string{
			"EscapeInline":  toolutil.EscapeInline(s),
			"EscapeCell":    toolutil.EscapeCell(s),
			"EscapeHeading": toolutil.EscapeHeading(s),
		} {
			if strings.ContainsAny(got, "\n\r") {
				t.Fatalf("%s(%q) = %q spans lines", name, s, got)
			}
			if again := toolutil.NormalizeText(got); again != got {
				t.Fatalf("%s(%q) = %q changes under NormalizeText", name, s, got)
			}
			if problem := lineProblemFor(got, s); problem != "" {
				t.Fatalf("%s(%q) = %q: %s", name, s, got, problem)
			}
		}
		if cells := cellCount("| " + toolutil.EscapeCell(s) + " |"); cells != 1 {
			t.Fatalf("EscapeCell(%q) = %q makes %d cells", s, toolutil.EscapeCell(s), cells)
		}
		if plain := strings.Trim(s, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-"); plain == "" && s != "" && s[0] != '-' {
			if got := toolutil.EscapeInline(s); got != s {
				t.Fatalf("EscapeInline(%q) = %q, want it as it is", s, got)
			}
		}
	})
}
