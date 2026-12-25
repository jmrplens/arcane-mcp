// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// textDownload returns the text of a result shaped the way ReadResponse
// shapes a text download (content, contentType and bytes; filename,
// truncated and note when they apply). Any other result with a content field
// (template.content, workspace files, build.file_get) is an object like the
// rest, whose multi-line content gets a fenced section of its own.
func textDownload(data map[string]any) (string, bool) {
	content, ok := data["content"].(string)
	if !ok {
		return "", false
	}
	_, hasType := data["contentType"]
	_, hasBytes := data["bytes"]
	return content, hasType && hasBytes
}

// renderTextDownload writes a downloaded text as itself, not JSON-escaped:
// the file name, every other field as an object renders it (content type,
// size, truncation, and anything else, so nothing is dropped), the text in a
// fenced block, then the note.
func renderTextDownload(b *strings.Builder, data map[string]any, content string) {
	fn, hasName := data["filename"].(string)
	if hasName {
		fmt.Fprintf(b, "File: %s\n\n", EscapeInline(fn))
	}
	note, hasNote := data["note"].(string)
	rest := make(map[string]any, len(data))
	for k, v := range data {
		if k == "content" || (k == "filename" && hasName) || (k == "note" && hasNote) {
			continue
		}
		rest[k] = v
	}
	if len(rest) > 0 {
		renderObject(b, rest, nil)
		b.WriteString("\n")
	}
	writeFenced(b, "", content)
	if hasNote {
		b.WriteString(EscapeInline(note))
		b.WriteString("\n")
	}
}

// renderObject writes one object: the key fields, the other fields in order
// (small nested objects as sub-lists), the multi-line texts, then whatever
// is left (arrays of objects, large objects) as one JSON block. Null fields
// are left out; the structured content has them.
func renderObject(b *strings.Builder, obj map[string]any, keyFields []string) {
	lines, written := leadingLines(obj, keyFields)
	var texts, nested []string
	for _, k := range SortedKeys(obj) {
		v := obj[k]
		switch {
		case written[k] || v == nil:
		case isMultiline(v):
			texts = append(texts, k)
		case inlineField(v):
			lines = append(lines, fieldLine(0, k, v))
		case fitsSubList(v, 0):
			m, _ := v.(map[string]any) // fitsSubList holds only for objects
			lines = append(lines, subList(0, k, m)...)
		default:
			nested = append(nested, k)
		}
	}
	if len(lines) > 0 {
		b.WriteString(strings.Join(lines, "\n") + "\n")
	}
	for i, k := range texts {
		if len(lines) > 0 || i > 0 {
			b.WriteString("\n")
		}
		fmt.Fprintf(b, "### %s\n\n", EscapeHeading(k))
		text, _ := obj[k].(string) // isMultiline holds only for strings
		writeFenced(b, "", text)
	}
	if len(nested) > 0 {
		rest := make(map[string]any, len(nested))
		for _, k := range nested {
			rest[k] = obj[k]
		}
		if len(lines)+len(texts) > 0 {
			b.WriteString("\n")
		}
		writeFenced(b, "json", indentedJSON(rest))
	}
}

// leadingLines are the lines an object opens with, each field once: the key
// fields, then those that identify and describe it, as far as obj has them
// and a line can show them. written holds the fields they show.
func leadingLines(obj map[string]any, keyFields []string) (lines []string, written map[string]bool) {
	written = map[string]bool{}
	for _, k := range slices.Concat(keyFields, identityFields, describeFields) {
		if written[k] {
			continue
		}
		v, ok := lookupPath(obj, k)
		if !ok || v == nil || !inlineField(v) {
			continue
		}
		written[k] = true
		lines = append(lines, fieldLine(0, k, v))
	}
	return lines, written
}

// Sub-list limits: a nested object is written as a sub-list when it has at
// most maxSubListKeys fields, all of them inline or themselves such objects,
// nested at most maxSubListDepth deep.
const (
	maxSubListKeys  = 12
	maxSubListDepth = 2
)

// fitsSubList reports a nested object small and flat enough for a sub-list.
func fitsSubList(v any, depth int) bool {
	m, ok := v.(map[string]any)
	if !ok || len(m) > maxSubListKeys || depth >= maxSubListDepth {
		return false
	}
	for _, x := range m {
		if x != nil && !inlineField(x) && !fitsSubList(x, depth+1) {
			return false
		}
	}
	return true
}

// fieldLine is one "- **key**: value" line at a nesting depth.
func fieldLine(depth int, key string, v any) string {
	return strings.Repeat("  ", depth) + "- **" + escapeName(key) + "**: " + fieldText(key, v)
}

// subList is the lines of a nested object: its key, then its fields one
// level deeper; an empty object is "{}".
func subList(depth int, key string, m map[string]any) []string {
	if len(m) == 0 {
		return []string{strings.Repeat("  ", depth) + "- **" + escapeName(key) + "**: {}"}
	}
	lines := []string{strings.Repeat("  ", depth) + "- **" + escapeName(key) + "**:"}
	for _, k := range SortedKeys(m) {
		switch x := m[k].(type) {
		case nil:
		case map[string]any:
			lines = append(lines, subList(depth+1, k, x)...)
		default:
			lines = append(lines, fieldLine(depth+1, k, x))
		}
	}
	return lines
}

// inlineField reports a value one field line can show whole: a scalar on one
// line, or a short array of such scalars without commas.
func inlineField(v any) bool {
	if isScalar(v) {
		return !isMultiline(v)
	}
	arr, ok := v.([]any)
	if !ok || len(arr) > maxInlineArray {
		return false
	}
	for _, x := range arr {
		// A comma inside a value would blur where it ends once joined.
		if str, isString := x.(string); !isScalar(x) || isMultiline(x) || (isString && strings.Contains(str, ",")) {
			return false
		}
	}
	return true
}

func isMultiline(v any) bool {
	s, ok := v.(string)
	return ok && strings.ContainsAny(s, "\n\r")
}

// isScalar reports a JSON string, number, boolean or null.
func isScalar(v any) bool {
	switch v.(type) {
	case nil, string, bool, json.Number, float64, float32, int, int64, int32, uint, uint64:
		return true
	}
	return false
}

// cellable reports a value a table cell can show: a non-null scalar or an
// array of scalars.
func cellable(v any) bool {
	if v == nil {
		return false
	}
	if isScalar(v) {
		return true
	}
	arr, ok := v.([]any)
	if !ok {
		return false
	}
	for _, x := range arr {
		if !isScalar(x) {
			return false
		}
	}
	return true
}

// lookupPath reads a field, or a dotted path into nested objects.
func lookupPath(obj map[string]any, path string) (any, bool) {
	if v, ok := obj[path]; ok {
		return v, true
	}
	head, tail, found := strings.Cut(path, ".")
	if !found {
		return nil, false
	}
	inner, ok := obj[head].(map[string]any)
	if !ok {
		return nil, false
	}
	return lookupPath(inner, tail)
}

// fieldText is the whole value of a field line, escaped: a scalar, with a
// byte size also in human units, or a short array joined with commas.
func fieldText(key string, v any) string {
	if arr, ok := v.([]any); ok {
		if len(arr) == 0 {
			return "[]"
		}
		parts := make([]string, len(arr))
		for i, x := range arr {
			parts[i] = escapeName(scalarText(x))
		}
		return strings.Join(parts, ", ")
	}
	s := EscapeInline(scalarText(v))
	if h := humanBytes(key, v); h != "" {
		s += " (" + h + ")"
	}
	return s
}

// cellText is a table cell: escaped, an array cut after a few values, a byte
// size in human units, a long text cut unless it is an identifier.
func cellText(key string, v any) string {
	var s string
	switch t := v.(type) {
	case []any:
		parts := make([]string, 0, maxCellListItems)
		for i, x := range t {
			if i == maxCellListItems {
				parts = append(parts, fmt.Sprintf("+%d more", len(t)-i))
				break
			}
			parts = append(parts, scalarText(x))
		}
		s = strings.Join(parts, ", ")
	case map[string]any:
		s = JSONText(t, "")
	default:
		s = scalarText(v)
		if h := humanBytes(key, v); h != "" {
			s = h
		}
	}
	s = oneLine(NormalizeText(s))
	if !isIdentifier(key) {
		s = cut(s, maxCellRunes)
	}
	return inlineText(s, true)
}

// scalarText spells a scalar for Markdown: null as empty.
func scalarText(v any) string {
	if v == nil {
		return ""
	}
	return scalarString(v)
}

// isIdentifier reports a field whose value is an ID or a name a later call
// passes back, which a cell never cuts.
func isIdentifier(key string) bool {
	last := key[strings.LastIndex(key, ".")+1:]
	return last == "id" || last == "name" || strings.HasSuffix(last, "Id") || strings.HasSuffix(last, "ID")
}

// notByteSizes are fields named like a size that do not count bytes: a
// subnet prefix length, pixels, item counts, and Arcane's image upload limit
// (megabytes, types/image/image.go:26).
var notByteSizes = []string{"subnetsize", "fontsize", "pagesize", "batchsize", "poolsize", "maximageuploadsize"}

// isByteSize reports a field that holds a byte count by its name: size,
// bytes or spaceReclaimed, alone or as a suffix (SizeBytes, memoryUsageBytes,
// imageSpaceReclaimed, shm_size), except notByteSizes.
func isByteSize(key string) bool {
	last := strings.ToLower(key[strings.LastIndex(key, ".")+1:])
	if slices.Contains(notByteSizes, strings.ReplaceAll(last, "_", "")) {
		return false
	}
	return strings.HasSuffix(last, "size") || strings.HasSuffix(last, "bytes") || strings.HasSuffix(last, "spacereclaimed")
}

// humanBytes spells a byte count of 1000 or more in decimal units (as the
// Docker CLI does) for byte-size fields, or returns "".
func humanBytes(key string, v any) string {
	if !isByteSize(key) {
		return ""
	}
	var n float64
	switch t := v.(type) {
	case json.Number:
		f, err := t.Float64()
		if err != nil {
			return ""
		}
		n = f
	case float64:
		n = t
	case int:
		n = float64(t)
	case int64:
		n = float64(t)
	default:
		return ""
	}
	if n < 1000 {
		return ""
	}
	units := []string{"kB", "MB", "GB", "TB", "PB"}
	i := -1
	for n >= 1000 && i < len(units)-1 {
		n /= 1000
		i++
	}
	return fmt.Sprintf("%.1f %s", n, units[i]) //nolint:gosec // G602: n >= 1000 runs the loop once, and its condition keeps i below len(units)
}
