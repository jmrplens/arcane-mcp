// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"fmt"
	"strings"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/openapi"
)

// maxFieldErrors caps the field lines a validation error lists.
const maxFieldErrors = 10

// maxFieldValueRunes cuts the rejected value a field line echoes.
const maxFieldValueRunes = 80

// fieldErrorLines renders the entries of a Huma validation error
// (problem+json errors[] with location, message and value) as one line per
// field, named the way the caller passed it: Huma's location ("body.name",
// "path.id", "query.limit") is mapped back to the action's argument through
// the operation's bindings. The rejected value is echoed, cut, unless the
// argument or the field holds a credential or a file's contents, and without
// what hideCredentials hides. A URL in the message, which quotes the value
// when it does not parse, loses its login too. It returns "" when the error
// has no entries.
func fieldErrorLines(spec *ActionSpec, details []arcane.ProblemDetail) string {
	if len(details) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\nFields Arcane rejected:")
	for i, d := range details {
		if i == maxFieldErrors {
			fmt.Fprintf(&b, "\n- (%d more)", len(details)-maxFieldErrors)
			break
		}
		arg := argumentFor(spec, d.Location)
		b.WriteString("\n- ")
		switch {
		case arg != "" && d.Location != "" && arg != d.Location:
			fmt.Fprintf(&b, "%s (%s): ", arg, d.Location)
		case arg != "":
			b.WriteString(arg + ": ")
		case d.Location != "":
			b.WriteString(d.Location + ": ")
		}
		msg := strings.TrimSpace(d.Message)
		if msg == "" {
			msg = "rejected"
		}
		b.WriteString(hideURLLogins(msg))
		if v := fieldValue(arg, d); v != "" {
			b.WriteString(" (got " + v + ")")
		}
	}
	return b.String()
}

// argumentFor maps a Huma error location to the argument path the caller
// passed: "path.imageId" to the path parameter's property, "body.name.x" to
// the flattened body property plus the rest, "body.items[0]" under a whole
// body argument to that argument plus the rest. It returns "" when nothing
// matches (a handler action, an unknown location).
func argumentFor(spec *ActionSpec, location string) string {
	if spec == nil || spec.Operation == nil || location == "" {
		return ""
	}
	where, rest, _ := strings.Cut(location, ".")
	for _, bnd := range spec.Operation.Bindings {
		switch {
		case bnd.In == openapi.InBodyWhole && where == "body":
			if rest == "" {
				return bnd.Property
			}
			return bnd.Property + "." + rest
		case bnd.In == openapi.InBody && where == "body":
			head, tail := splitFieldPath(rest)
			if head == bnd.Wire {
				return bnd.Property + tail
			}
		case bnd.In == where && bnd.In != openapi.InBody && rest == bnd.Wire:
			return bnd.Property
		}
	}
	return ""
}

// splitFieldPath splits "name.sub[0]" into "name" and ".sub[0]".
func splitFieldPath(p string) (head, tail string) {
	if i := strings.IndexAny(p, ".["); i >= 0 {
		return p[:i], p[i:]
	}
	return p, ""
}

// fieldValue is the rejected value as compact JSON, cut, or "" when there is
// none or it must not be echoed (a credential or a file's contents, judged
// by the argument and by every segment of the location).
func fieldValue(arg string, d arcane.ProblemDetail) string {
	if d.Value == nil {
		return ""
	}
	for _, name := range append(pathNames(arg), pathNames(d.Location)...) {
		if secretName(name) || contentName(name) || webhookURLName(name) {
			return ""
		}
	}
	return truncateRunes(JSONText(hideCredentials(d.Value), ""), maxFieldValueRunes)
}

// pathNames are the names in a field path: "body.items[3].tags" gives body,
// items and tags.
func pathNames(p string) []string {
	var out []string
	for _, f := range strings.FieldsFunc(p, func(r rune) bool { return r == '.' || r == '[' || r == ']' }) {
		if strings.Trim(f, "0123456789") != "" {
			out = append(out, f)
		}
	}
	return out
}
