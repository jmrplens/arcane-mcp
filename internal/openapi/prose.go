// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package openapi

import (
	"slices"
	"strings"
	"unicode"
)

// proseASCII spells the typographic characters Arcane's API description
// uses in its prose (summaries, descriptions, titles) in ASCII. Served text
// stays ASCII because some MCP gateways refuse a catalog whose descriptions
// carry characters outside it. The test in internal/wiring checks every
// served string. NoSemicolons removes the semicolon, the other character
// a gateway refused.
var proseASCII = strings.NewReplacer(
	"\u2014", "-", // em dash
	"\u2013", "-", // en dash
	"\u2192", "->", // rightwards arrow
	"\u2190", "<-", // leftwards arrow
	"\u2026", "...", // ellipsis
	"\u2018", "'", "\u2019", "'", // single quotes
	"\u201c", `"`, "\u201d", `"`, // double quotes
	"\u00d7", "x", // multiplication sign
	"\u00a0", " ", // no-break space
	"\u2022", "*", // bullet
)

// ASCIIProse returns s with the typographic characters of proseASCII in
// ASCII. Other characters are kept.
func ASCIIProse(s string) string {
	for i := range len(s) {
		if s[i] >= 0x80 {
			return proseASCII.Replace(s)
		}
	}
	return s
}

// NoSemicolons rewrites every semicolon in prose, because some MCP gateways
// refused a catalog whose served text holds one (the gateway rule adopted from
// gitlab-mcp-server, D47). values lists words the text may name as literal
// values (the enum of the schema it describes); they are never recapitalized.
//
// The rule, applied to each semicolon in turn:
//   - inside an open parenthesis it becomes a comma: "(loader mode; animated
//     icon only)" -> "(loader mode, animated icon only)", since a sentence
//     break inside parentheses does not read;
//   - when the next word is a value of values or looks like an identifier
//     (an uppercase letter, digit or underscore after its first letter, as in
//     camelCase), it becomes a comma, so the word keeps its exact spelling:
//     "editor; auto keeps" -> "editor, auto keeps";
//   - when whitespace follows, it becomes a period and the next letter, if a
//     lowercase ASCII letter, is capitalized: "foo; bar" -> "foo. Bar",
//     "perms; 'env' for" -> "perms. 'env' for";
//   - at the end of the text it becomes a period;
//   - directly followed by anything else (no space, as in "a;b") it becomes a
//     comma.
func NoSemicolons(s string, values ...string) string {
	if !strings.Contains(s, ";") {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	depth := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch c {
		case '(':
			depth++
		case ')':
			depth = max(depth-1, 0)
		}
		if c != ';' {
			b.WriteByte(c)
			continue
		}
		rest := s[i+1:]
		trimmed := strings.TrimLeft(rest, " \t\n")
		switch {
		case depth > 0 || (len(trimmed) < len(rest) && valueWord(nextWord(trimmed), values)):
			b.WriteByte(',')
		case trimmed == "":
			b.WriteByte('.')
		case len(trimmed) == len(rest):
			b.WriteByte(',')
		default:
			b.WriteByte('.')
			b.WriteString(rest[:len(rest)-len(trimmed)])
			if f := trimmed[0]; f >= 'a' && f <= 'z' {
				b.WriteByte(f - 'a' + 'A')
				i++
			}
			i += len(rest) - len(trimmed)
		}
	}
	return b.String()
}

// nextWord returns the leading run of letters, digits, underscores and
// hyphens of s.
func nextWord(s string) string {
	for i, r := range s {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' && r != '-' {
			return s[:i]
		}
	}
	return s
}

// valueWord reports whether w must keep its spelling: it is one of values,
// or it reads as an identifier (an uppercase letter, a digit or an
// underscore after its first character).
func valueWord(w string, values []string) bool {
	if w == "" {
		return false
	}
	if slices.Contains(values, w) {
		return true
	}
	return strings.ContainsFunc(w[1:], func(r rune) bool {
		return unicode.IsUpper(r) || unicode.IsDigit(r) || r == '_'
	})
}

// foldProse is the whole fold of Arcane's prose: ASCIIProse, then
// NoSemicolons with values as the literal words to keep.
func foldProse(s string, values ...string) string {
	return NoSemicolons(ASCIIProse(s), values...)
}

// proseKeys are the schema keywords that hold prose, never a value.
var proseKeys = map[string]bool{"description": true, "title": true, "summary": true}

// foldSchemaProse rewrites, in place and at any depth, the prose keywords of
// a decoded schema with foldProse, passing the schema's own string enum as
// the values its prose may name. Values (enum, const, default, examples,
// pattern) are contract and never touched; a property named "description"
// is a schema, not a string, so it is walked, not rewritten.
func foldSchemaProse(v any) {
	switch t := v.(type) {
	case map[string]any:
		values := enumStrings(t["enum"])
		for k, x := range t {
			switch k {
			case "enum", "const", "default", "examples", "example", "pattern":
				continue
			}
			if s, ok := x.(string); ok && proseKeys[k] {
				t[k] = foldProse(s, values...)
				continue
			}
			foldSchemaProse(x)
		}
	case []any:
		for _, x := range t {
			foldSchemaProse(x)
		}
	}
}

// enumStrings returns the string members of a decoded enum, or nil.
func enumStrings(v any) []string {
	list, _ := v.([]any)
	var out []string
	for _, x := range list {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// foldOperationProse applies foldProse to an operation's prose: its
// summary and description, and the prose of its parameters (with the enum
// of the parameter's schema as its values) and of its request and response
// schemas.
func foldOperationProse(ro *rawOperation) {
	ro.Summary = foldProse(ro.Summary)
	ro.Description = foldProse(ro.Description)
	for i := range ro.Parameters {
		values := enumStrings(ro.Parameters[i].Schema["enum"])
		ro.Parameters[i].Description = foldProse(ro.Parameters[i].Description, values...)
		foldSchemaProse(ro.Parameters[i].Schema)
	}
	if ro.RequestBody != nil {
		for _, m := range ro.RequestBody.Content {
			foldSchemaProse(m.Schema)
		}
	}
	for _, r := range ro.Responses {
		for _, m := range r.Content {
			foldSchemaProse(m.Schema)
		}
	}
}
