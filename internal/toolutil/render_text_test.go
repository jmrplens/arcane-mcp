// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil_test

import (
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

func TestNormalizeText(t *testing.T) {
	tests := []struct {
		name, in, want string
	}{
		{"plain kept", "café ☕ 日本\ttab\nline", "café ☕ 日本\ttab\nline"},
		{"CSI color", "\x1b[1;31mred\x1b[0m!", "red!"},
		{"CSI with intermediate", "a\x1b[?25lb", "ab"},
		{"broken CSI stops at the bad byte", "a\x1b[12\nb", "a\nb"},
		{"unfinished CSI runs to the end", "a\x1b[12", "a"},
		{"OSC ended by BEL", "\x1b]0;title\x07text", "text"},
		{"OSC ended by ST", "\x1b]8;;http://x\x1b\\link\x1b]8;;\x1b\\", "link"},
		{"OSC ended by 8-bit ST", "\x1b]0;t\u009ctext", "text"},
		{"unfinished OSC runs to the line end", "\x1b]0;title\nnext", "\nnext"},
		{"unfinished OSC at the end", "a\x1b]0;title", "a"},
		{"two-byte escape", "a\x1b(Bb\x1bMc", "abc"},
		{"ESC alone at the end", "a\x1b", "a"},
		{"unfinished two-byte escape", "a\x1b(", "a"},
		{"8-bit CSI", "a\u009b31mb", "ab"},
		{"8-bit OSC", "a\u009d0;t\x07b", "ab"},
		{"C0 and DEL", "a\x00b\x07c\x7fe", "abce"},
		{"CRLF kept, lone CR is a line feed", "a\r\nb\rc", "a\r\nb\nc"},
		{"line and paragraph separators are line feeds", "a\u2028b\u2029c", "a\nb\nc"},
		{"zero-width characters and marks", "\ufeffa\u200bb\u200cc\u200dd\u2060e\ufefff\u200eg\u200fh\u061ci", "abcdefghi"},
		{"C1", "a\u0085b\u009fc", "abc"},
		{"bidi controls", "a\u202eb\u2066c\u2069d\u202ae", "abcde"},
		{"invalid UTF-8", "a\xffb", "a\uFFFDb"},
		{"a run of invalid UTF-8 is one U+FFFD", "a\xc1\xe3b", "a\uFFFDb"},
		// ESC and the one U+FFFD of an invalid run are an nF escape: what
		// is left, "[0m" here, is text the value could have held as it is,
		// with no ESC a terminal would act on (FuzzEscapeInline seed
		// 7a43b9238ae5c41f).
		{"ESC takes an invalid run as its final character", "[0\x1b\xc1\xe3m", "[0m"},
	}
	runStringCases(t, toolutil.NormalizeText, tests)
}

// TestNormalizeText_ControlInsideEscape_LeavesNoLeftover covers the
// FuzzFinish finding: a terminal steps over most C0 controls inside an
// escape sequence (ESC NUL [31m is red text), so the stripper does too,
// while text that holds no ESC stays literal once its control bytes go.
func TestNormalizeText_ControlInsideEscape_LeavesNoLeftover(t *testing.T) {
	runStringCases(t, toolutil.NormalizeText, []struct{ name, in, want string }{
		{"NUL between ESC and CSI", "a\x1b\x00[31mb", "ab"},
		{"controls and DEL between ESC and CSI", "a\x1b\x01\x7f\x00[0mb", "ab"},
		{"NUL inside CSI parameters", "a\x1b[3\x001mb", "ab"},
		{"NUL inside 8-bit CSI parameters", "a\u009b3\x001mb", "ab"},
		{"NUL between ESC and OSC", "a\x1b\x00]8;;http://x\x07b", "ab"},
		{"NUL inside an nF escape", "a\x1b(\x00Bb", "ab"},
		{"tab inside CSI is kept", "a\x1b[3\t1mb", "a\tb"},
		{"tab between ESC and CSI is kept", "a\x1b\t[31mb", "a\tb"},
		{"line feed after ESC is kept", "a\x1b\nb", "a\nb"},
		{"CAN cancels a CSI", "a\x1b[3\x181mb", "a1mb"},
		{"SUB after ESC cancels it", "a\x1b\x1a[31m", "a[31m"},
		{"ESC inside CSI starts a new sequence", "a\x1b[3\x1b[1mb", "ab"},
		{"ESC after ESC starts the next escape", "[0\x1b\x1b0m", "[0m"},
		{"ESC after an intermediate starts the next escape", "a\x1b(\x1b0b", "ab"},
		{"ESC then intermediate then bracket is nF", "a\x1b([b", "ab"},
		{"unfinished escape of controls", "a\x1b\x00\x01", "a"},
		{"no ESC: literal text stays", "00000000[31\x00m", "00000000[31m"},
	})
}

// TestEscapers_JoinedByStripping_EscapeAsWritten checks every family
// NormalizeText strips without leaving a separator (escape sequences of
// each kind, C0, DEL, C1, invisible characters, invalid bytes after an ESC):
// the neighbors it joins are escaped as if the value had held the joined
// text, because the escapers judge the normalized text. Joining by stripping
// gives a value nothing it could not write as plain text, so it cannot form
// a construct the escapers miss.
func TestEscapers_JoinedByStripping_EscapeAsWritten(t *testing.T) {
	stripped := []string{
		"\x00", "\x7f", "\u0085", "\x1b(B", "\x1b[0m", "\x1b]0;t\x07", "\u009b1m", "\u009d0;t\x07",
		"\u200b", "\u202e", "\u2066", "\ufeff", "\u061c", "\x1b\xc1\xe3", "\x1b\xff",
	}
	pairs := [][2]string{
		{"<", "a"}, {"x [y]", "(z)"}, {"*a", "*"}, {"x _a", "_ b"}, {"`a", "`"}, {"a\\", "|b"}, {"[0", "m"}, {"## x #", "#"},
	}
	escapers := map[string]func(string) string{
		"EscapeInline": toolutil.EscapeInline, "EscapeCell": toolutil.EscapeCell, "EscapeHeading": toolutil.EscapeHeading,
		"Fenced": func(s string) string { return toolutil.Fenced("", s) },
	}
	for _, x := range stripped {
		for _, p := range pairs {
			for name, fn := range escapers {
				if got, want := fn(p[0]+x+p[1]), fn(p[0]+p[1]); got != want {
					t.Errorf("%s(%q) = %q, want %q as for %q", name, p[0]+x+p[1], got, want, p[0]+p[1])
				}
			}
		}
	}
	for _, fenced := range []string{"``" + "\u200b" + "`", "``\x00`", "``\x1b[0m`"} {
		if got := toolutil.Fenced("", fenced); !strings.HasPrefix(got, "````\n") {
			t.Errorf("Fenced(%q) = %q, want a fence longer than the joined run", fenced, got)
		}
	}
}

// runStringCases checks fn on each case.
func runStringCases(t *testing.T, fn func(string) string, tests []struct{ name, in, want string }) {
	t.Helper()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := fn(tt.in); got != tt.want {
				t.Fatalf("got %q for %q, want %q", got, tt.in, tt.want)
			}
		})
	}
}

func TestEscapeInline(t *testing.T) {
	tests := []struct {
		name, in, want string
	}{
		{"plain", "nginx:1.25", "nginx:1.25"},
		{"dangling image tag is a code span", "<none>:<none>", "`<none>:<none>`"},
		{"volume mountpoint kept", "/var/lib/docker/volumes/x/_data", "/var/lib/docker/volumes/x/_data"},
		{"underscores without a partner kept", "app_ _private my_container", "app_ _private my_container"},
		{"cron kept", "*/5 * * * *", "*/5 * * * *"},
		{"digest kept", "nginx@sha256:abc", "nginx@sha256:abc"},
		{"windows path kept", `C:\data\x\`, `C:\data\x\`},
		{"lone constructs kept", "a < b, [x], 2*3, a_b, x`y", "a < b, [x], 2*3, a_b, x`y"},
		{"token with a tag is a code span", "<b>x</b>", "`<b>x</b>`"},
		{"token with backticks gets a longer fence", "a`b`c", "``a`b`c``"},
		{"token starting with a backtick is padded", "`x`", "`` `x` ``"},
		{"html in text", "say <b>hi</b> now", `say \<b>hi\</b> now`},
		{"autolink and comment in text", "go <http://x> <!-- c --> <?p", `go \<http://x> \<!-- c --> \<?p`},
		{"link and image in text", "see ![a](u) and [b](v) or [c][d]", `see !\[a](u) and \[b](v) or \[c][d]`},
		{"emphasis pairs in text", "a **b** _c_ *d", `a \*\*b\*\* \_c\_ \*d`},
		{"intraword underscores do not pair", "a_b c_d", "a_b c_d"},
		{"code span pair in text", "run `ls` now", "run \\`ls\\` now"},
		{"backslash before an escaped character doubled", `x \<b> y`, `x \\\<b> y`},
		{"line breaks fold", "a\nb\r\nc", "a b c"},
		{"controls stripped before escaping", "a \x01<b> c", `a \<b> c`},
		{"ANSI stripped", "\x1b[31m<x>\x1b[0m", "`<x>`"},
		{"empty", "", ""},
	}
	runStringCases(t, toolutil.EscapeInline, tests)
}

func TestEscapeHeadingAndCell(t *testing.T) {
	tests := []struct {
		name string
		fn   func(string) string
		in   string
		want string
	}{
		{"heading inner hashes kept", toolutil.EscapeHeading, "# a #b", "# a #b"},
		{"heading closing hashes escaped", toolutil.EscapeHeading, "a ##", `a \##`},
		{"heading of hashes only is a code span", toolutil.EscapeHeading, "##", "`##`"},
		{"heading token ending in a hash kept", toolutil.EscapeHeading, "C#", "C#"},
		{"heading html", toolutil.EscapeHeading, "<i>t</i>\nx", `\<i>t\</i> x`},
		{"cell pipe", toolutil.EscapeCell, "a|b", `a\|b`},
		{"cell backslash pipe", toolutil.EscapeCell, `a\|b`, `a\\\|b`},
		{"cell code span escapes its pipes once", toolutil.EscapeCell, "<x>|y", "`<x>\\|y`"},
		{"cell text with a tag", toolutil.EscapeCell, "a <x> | b", `a \<x> \| b`},
		{"cell control bytes", toolutil.EscapeCell, "a\x1b[2Kb\x00|", `ab\|`},
		{"cell two backslashes pipe", toolutil.EscapeCell, `a\\|b`, `a\\\\\|b`},
		{"cell trailing backslash", toolutil.EscapeCell, `a|b\`, `a\|b\`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.fn(tt.in); got != tt.want {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
		})
	}
}

// TestEscapeCell_BackslashBeforePipe_StaysOneCell covers the
// FuzzEscapeInline and FuzzRender finding: a token that would be a code span
// put \\| in the span for "\|", which splits the cell (a parser that counts
// the run reads an escaped backslash and a live pipe) and cannot be fixed
// inside a span, so such a token gets backslash escapes instead.
func TestEscapeCell_BackslashBeforePipe_StaysOneCell(t *testing.T) {
	tests := []struct {
		name, in, want string
	}{
		{"fuzz input with emphasis", `_\|_`, `\_\\\|\_`},
		{"fuzz input from the list table", `\|_0_`, `\\\|\_0\_`},
		{"tag before an escaped pipe", `<a>\|b`, `\<a>\\\|b`},
		{"two backslashes before a pipe", `<a>\\|b`, `\<a>\\\\\|b`},
		{"backslash and pipe apart stay a span", `<a>\x|b`, "`<a>\\x\\|b`"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := toolutil.EscapeCell(tt.in)
			if got != tt.want {
				t.Fatalf("EscapeCell(%q) = %q, want %q", tt.in, got, tt.want)
			}
			if n := cellCount("| " + got + " |"); n != 1 {
				t.Fatalf("EscapeCell(%q) = %q makes %d cells", tt.in, got, n)
			}
		})
	}
	spec := &toolutil.ActionSpec{ID: "a.list", Domain: "a", Action: "list"}
	text := toolutil.Render(spec, &toolutil.Result{Data: map[string]any{"items": []any{map[string]any{"id": `\|_0_`, "0": `\|_0_`}}}})
	if problem := textProblem(text); problem != "" {
		t.Fatalf("%s:\n%s", problem, text)
	}
}

// TestTextProblemFor_ANSILeftover_NeedsAnEscape checks the gate's leftover
// rule: "[31m" is a leftover only when the input would not show it as text
// once its escape sequences and control bytes are gone.
func TestTextProblemFor_ANSILeftover_NeedsAnEscape(t *testing.T) {
	tests := []struct {
		name, text, input string
		leftover          bool
	}{
		{"literal text with a NUL", "## x\n00000000[31m\n", "00000000[31\x00m", false},
		{"literal text", "## x\n[31m\n", "[31m", false},
		{"JSON spelling of ESC", "## x\n\\u001b[31m\n", `"\u001b[31m"`, false},
		{"ESC NUL CSI", "## x\n[31m\n", "\x1b\x00[31m", true},
		{"ESC CSI", "## x\n[31m\n", "\x1b[31m", true},
		{"8-bit CSI", "## x\n[0m\n", "a\u009b0m", true},
		{"OSC", "## x\n]8;;\n", "\x1b\x00]8;;http://x\x07", true},
		{"unrelated input", "## x\n[0m\n", "abc", true},
		{"pieces joined by a line feed stay apart", "## x\n- ****: [31m\n", "\x1b[00\n[31m", false},
		{"pieces run together make one sequence", "## x\n- ****: [31m\n", "\x1b[00[31m", true},
		{"literal halves across a line feed stay apart", "## x\n- **a**: [31m\n", "x[3\n1m\x1b[31m", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			problem := textProblemFor(tt.text, tt.input)
			if got := strings.HasPrefix(problem, "ANSI leftover"); got != tt.leftover {
				t.Fatalf("textProblemFor(%q, %q) = %q, want a leftover: %v", tt.text, tt.input, problem, tt.leftover)
			}
		})
	}
}

func TestFenced(t *testing.T) {
	tests := []struct {
		name, lang, in, want string
	}{
		{"plain", "", "a", "```\na\n```\n"},
		{"lang and trailing newline", "json", "{}\n", "```json\n{}\n```\n"},
		{"backtick run lengthens the fence", "", "x ```` y", "`````\nx ```` y\n`````\n"},
		{"control bytes cannot hide a backtick run", "", "``\x00`", "````\n```\n````\n"},
		{"ANSI stripped, markup verbatim", "", "\x1b[31m<b>[l](u)**\x1b[0m", "```\n<b>[l](u)**\n```\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := toolutil.Fenced(tt.lang, tt.in); got != tt.want {
				t.Fatalf("Fenced = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestRender_UntrustedValues renders hostile keys and values in every place
// a value can land and checks they are escaped there.
func TestRender_UntrustedValues(t *testing.T) {
	evil := "<img src=x> [l](http://x.invalid) **b** \x1b[31m\x07"
	runRenderCases(t, []renderCase{
		{"field key and value", nil, data(map[string]any{"**k<": evil}), []string{"- **`**k<`**: \\<img src=x> \\[l](http://x.invalid) \\*\\*b\\*\\* \n"}, []string{"\x1b", "\x07"}},
		{"key with spaces gets backslashes", nil, data(map[string]any{"a *b": "v"}), []string{"- **a \\*b**: v\n"}, nil},
		{"array values that could pair across commas", nil, data(map[string]any{"tags": []any{"<a>", "*x", "y*", "a_b", "app_", "a b*"}}), []string{"- **tags**: `<a>`, `*x`, `y*`, a_b, `app_`, a b\\*\n"}, nil},
		{"sub-list key", nil, data(map[string]any{"m": map[string]any{"<k>": "v", "<e>": map[string]any{}}}), []string{"  - **`<e>`**: {}\n  - **`<k>`**: v\n"}, nil},
		{"nested sub-list key", nil, data(map[string]any{"m": map[string]any{"<n>": map[string]any{"a": "b"}}}), []string{"  - **`<n>`**:\n    - **a**: b\n"}, nil},
		{"section heading", nil, data(map[string]any{"# <k> #": "a\nb"}), []string{"### # \\<k> \\#\n\n```\na\nb\n```\n"}, nil},
		{
			"table cells and headers", &toolutil.ActionSpec{ID: "a.list", Domain: "a", Action: "list", Rendering: toolutil.RenderHint{Columns: []string{"id", "<c>"}}},
			data(map[string]any{"items": []any{map[string]any{"id": "*1*", "<c>": "[x](y)|z", "<h>": "v"}}}),
			[]string{"| id | `<c>` |\n", "| `*1*` | `[x](y)\\|z` |\n", "Fields not shown in the table: `<h>`."},
			nil,
		},
		{
			"bullets keep block markers literal", nil, data(map[string]any{"items": []any{"# h", "> q", "- d", "+ p", "1. o", "2) o", "12", "~~~", "---", "* * *", "___", "_ _ _", "[ ] task", "#tag", "-x", "=", "<x>", "1.", ""}}),
			[]string{"- \\# h\n- \\> q\n- \\- d\n- \\+ p\n- \\1. o\n- \\2) o\n- 12\n- `~~~`\n- `---`\n- \\* * *\n- `___`\n- \\_ _ _\n- \\[ ] task\n- #tag\n- -x\n- =\n- `<x>`\n- `1.`\n- \n"},
			nil,
		},
		{"ordered marker needs a space", nil, data(map[string]any{"items": []any{"1.5", "1234567890. x"}}), []string{"- 1.5\n- 1234567890. x\n"}, nil},
		{
			"download file name and note", nil, data(map[string]any{"content": "<raw>\x1b[1m\r\nCRLF kept", "contentType": "text/plain", "bytes": float64(5), "filename": "<f>.log", "note": "a *n* b"}),
			[]string{"File: `<f>.log`\n", "```\n<raw>\r\nCRLF kept\n```\na \\*n\\* b\n"},
			[]string{"\x1b"},
		},
		{"handler text normalized only", nil, &toolutil.Result{Text: "<kept>\x1b[31m\x00"}, []string{"<kept>"}, []string{"\x1b", "\x00", "\\<"}},
		{"title escaped", &toolutil.ActionSpec{ID: "a.b", Title: "<T> 1 #"}, data(map[string]any{"x": "y"}), []string{"## \\<T> 1 # (a.b)\n"}, nil},
	})
}

// FuzzRender renders arbitrary keys and values in an object and a list and
// checks that no control byte survives and no "<" outside a fence is left
// unescaped.
func FuzzRender(f *testing.F) {
	for _, s := range []string{"<b>", "a\x1b[31mb", "```", "\\<", "x\n<y>", "\u009b<", "_*[`"} {
		f.Add(s, s)
	}
	f.Fuzz(func(t *testing.T, key, value string) {
		spec := &toolutil.ActionSpec{ID: "a.list", Domain: "a", Action: "list"}
		for _, d := range []map[string]any{
			{key: value, "multi": value + "\n" + value},
			{"items": []any{map[string]any{"id": value, key: value}}},
			{"items": []any{value}},
			{"content": value, "contentType": "text/plain", "bytes": float64(1), "filename": value},
		} {
			got := toolutil.Render(spec, &toolutil.Result{Data: d})
			// Key and value are normalized apart, so a line feed keeps an
			// escape at the end of key from swallowing the start of value
			// in the oracle (key "\x1b[00", value "[31m": the value is
			// literal text, found by fuzzing).
			if problem := textProblemFor(got, key+"\n"+value); problem != "" {
				t.Fatalf("%s:\n%s", problem, got)
			}
		}
	})
}

// The C1 range is stripped from its first code point to its last, U+0080
// and U+009F included, and the characters just outside it are kept.
func TestNormalizeText_C1Bounds(t *testing.T) {
	for in, want := range map[string]string{"a\u0080b": "ab", "a\u009fb": "ab", "a\u007eb": "a\u007eb", "a\u00a0b": "a\u00a0b"} {
		if got := toolutil.NormalizeText(in); got != want {
			t.Errorf("NormalizeText(%q) = %q, want %q", in, got, want)
		}
	}
}
