// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// SortedKeys returns m's keys in order.
func SortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// JSONText encodes v as json.Marshal does, or as json.MarshalIndent does
// with indent when indent is not empty, for messages and renderings; a value
// JSON cannot encode is written with %v instead.
func JSONText(v any, indent string) string {
	var data []byte
	var err error
	if indent == "" {
		data, err = json.Marshal(v)
	} else {
		data, err = json.MarshalIndent(v, "", indent)
	}
	if err != nil {
		return fmt.Sprintf("%v", v)
	}
	return string(data)
}

// Rendering limits.
const (
	// MaxListRows is how many items a list table shows; the rest stay in
	// the structured content.
	MaxListRows = 50
	// maxColumns caps the columns the heuristics choose for a table.
	maxColumns = 6
	// minColumns is how many columns the heuristics fill up to with other
	// fields when too few of the preferred ones are present.
	minColumns = 4
	// maxCellRunes cuts a long table cell; identifiers are never cut.
	maxCellRunes = 80
	// maxCellListItems is how many values of an array a table cell shows.
	maxCellListItems = 3
	// maxInlineArray is the longest array of scalars a field line shows
	// inline; a longer one goes to the JSON block.
	maxInlineArray = 10
	// columnSample is how many items the column heuristics inspect.
	columnSample = 20
)

// identityFields name an item, in the order a table shows them; describeFields
// say what it is and what state it is in. Both order the columns of a table
// and the first lines of an object, after the action's own hint.
var (
	identityFields = []string{
		"id", "name", "names", "displayName", "username", "title", "key", "repoTags", "ref",
	}
	describeFields = []string{
		"image", "type", "kind", "driver", "scope", "mode", "state", "status", "health",
		"enabled", "inUse", "connected", "running", "replicas", "runningCount", "serviceCount",
		"size", "version", "email", "url", "apiUrl", "createdAt", "created", "updatedAt", "lastSeen",
		"description",
	}
)

// Render produces the text content of a result as Markdown, the way
// gitlab-mcp-server's formatters do, but driven by the shape of the data:
//
//   - a list (an "items" array) is a heading, a count and pagination line,
//     and a table of the fields that identify and describe an item (the
//     action's RenderHint.Columns, or heuristics), capped at MaxListRows;
//     whenever the table leaves something out, a closing note names the
//     fields it does not show and the rows past the cap, and says where
//     they are (the structured content, the action's get sibling, start
//     and limit);
//   - one object is a heading and one "- **field**: value" line per scalar
//     field, key fields first (RenderHint.KeyFields, then identity and
//     state fields), the rest in order, multi-line text in fenced blocks,
//     and nested objects and arrays in one JSON block, so nothing but null
//     fields is left out;
//   - a text download (the shape ReadResponse gives one: content,
//     contentType, bytes) is its other fields, then the text itself; any
//     other result with a content field is an object like the rest.
//
// A handler's own Result.Text wins, then a renderer registered for the
// action (RegisterRenderer), then the generic rendering above. Every value is
// escaped where it is written and the finished text goes through
// NormalizeText (see render_text.go). Action IDs in the text are canonical;
// Finish spells them for the calling surface and adds the next steps.
//
// The structured content is the complete value either way, and errors never
// come here (Dispatch returns them through ErrorResult). See "Result text"
// in docs/architecture.md for why the text is Markdown rather than JSON.
func Render(spec *ActionSpec, res *Result) string {
	return render(spec, res, canonicalRef)
}

// render is Render with action references spelled by ref.
func render(spec *ActionSpec, res *Result, ref func(id string) string) string {
	if res == nil {
		return ""
	}
	if res.Text != "" {
		return NormalizeText(res.Text)
	}
	if fn := registeredRenderer(spec.ID); fn != nil {
		if text := fn(spec, res); text != "" {
			return NormalizeText(text)
		}
	}
	return NormalizeText(renderGeneric(spec, res, ref))
}

// listItems are the items of a list result, and whether data is one. Arcane
// encodes some empty lists as null.
func listItems(data map[string]any) (items []any, isList bool) {
	v, has := data["items"]
	if has && v == nil {
		return []any{}, true
	}
	items, isList = v.([]any)
	return items, isList
}

// renderGeneric is the rendering driven by the shape of the data.
func renderGeneric(spec *ActionSpec, res *Result, ref func(id string) string) string {
	var b strings.Builder
	title := spec.ID
	if spec.Title != "" {
		title = spec.Title + " (" + spec.ID + ")"
	}
	fmt.Fprintf(&b, "## %s\n\n", EscapeHeading(title))
	data := res.Data
	if content, ok := textDownload(data); ok {
		renderTextDownload(&b, data, content)
		return b.String()
	}
	items, isList := listItems(data)
	pageLine := ""
	if p, ok := data["pagination"].(map[string]any); ok {
		pageLine = paginationSummary(p)
	}
	rest := make(map[string]any, len(data))
	for k, v := range data {
		if (k == "items" && isList) || (k == "pagination" && pageLine != "") {
			continue
		}
		rest[k] = v
	}
	if isList {
		renderList(&b, spec, items, pageLine, ref)
		if len(rest) > 0 {
			b.WriteString("\n")
			renderObject(&b, rest, nil)
		}
		return b.String()
	}
	if pageLine != "" {
		b.WriteString(pageLine + "\n\n")
	}
	if len(rest) == 0 {
		b.WriteString("No data.\n")
		return b.String()
	}
	renderObject(&b, rest, spec.Rendering.KeyFields)
	return b.String()
}
