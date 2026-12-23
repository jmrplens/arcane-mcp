// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// renderList writes the count, the pagination line and the items, then says
// what the text leaves out: the fields no column shows and the rows past
// MaxListRows, with where to find them.
func renderList(b *strings.Builder, spec *ActionSpec, items []any, pageLine string, ref func(id string) string) {
	fmt.Fprintf(b, "%d item(s)", len(items))
	if pageLine != "" {
		b.WriteString(" - " + pageLine)
	}
	b.WriteString("\n\n")
	if len(items) == 0 {
		b.WriteString(emptyListText(spec, ref) + "\n")
		return
	}
	shown := items
	if len(shown) > MaxListRows {
		shown = shown[:MaxListRows]
	}
	rows, ok := objectRows(shown)
	switch {
	case ok:
		cols, repeated := listColumns(spec.Rendering.Columns, rows)
		hidden := renderTable(b, rows, cols, repeated)
		writeHiddenNote(b, spec, hidden, ref)
	case allScalars(shown):
		for _, it := range shown {
			b.WriteString("- " + escapeBullet(scalarText(it)) + "\n")
		}
	default:
		writeFenced(b, "json", indentedJSON(shown))
	}
	if len(items) > len(shown) {
		fmt.Fprintf(b, "\nOnly the first %d of the %d items of this page are shown. The structured content has them all.", len(shown), len(items))
		if hasParam(spec, "limit") {
			fmt.Fprintf(b, " To read the rest as text, page with start and limit (limit %d or less).\n", MaxListRows)
		} else {
			b.WriteString(" To read the rest as text, narrow the list with its filters.\n")
		}
	}
}

// emptyListText is the line of a list without items: the action's
// RenderHint.Empty, its action IDs spelled by ref, or "No items." when it
// has none or names an action ref says is not served.
func emptyListText(spec *ActionSpec, ref func(id string) string) string {
	const generic = "No items."
	text := strings.TrimSpace(spec.Rendering.Empty)
	if text == "" {
		return generic
	}
	served := true
	out := actionRef.ReplaceAllStringFunc(text, func(m string) string {
		r := ref(strings.Trim(m, "`"))
		if r == "" {
			served = false
		}
		return r
	})
	if !served {
		return generic
	}
	return oneLine(out)
}

// maxHiddenNames caps the field names the note on hidden columns lists.
const maxHiddenNames = 12

// writeHiddenNote names the fields the table leaves out, and where they are:
// the structured content, and the action that returns one item in full,
// spelled by ref (left out when ref says the action is not served).
func writeHiddenNote(b *strings.Builder, spec *ActionSpec, hidden []string, ref func(id string) string) {
	if len(hidden) == 0 {
		return
	}
	names := hidden
	more := ""
	if len(names) > maxHiddenNames {
		more = fmt.Sprintf(" (+%d more)", len(names)-maxHiddenNames)
		names = names[:maxHiddenNames]
	}
	names = escapeAll(names, escapeName)
	fmt.Fprintf(b, "\nFields not shown in the table: %s%s. The structured content has every field of every item", strings.Join(names, ", "), more)
	if get := getAction(spec); get != "" {
		if r := ref(get); r != "" {
			b.WriteString(". " + r + " returns one item in full")
		}
	}
	b.WriteString(".\n")
}

// getAction is the related action that returns one item of spec's list in
// full: <domain>.<prefix>get for an action <prefix>list (image.build_get for
// image.build_list), else <domain>.get, when spec names it as related.
func getAction(spec *ActionSpec) string {
	var candidates []string
	if prefix, isList := strings.CutSuffix(spec.Action, "list"); isList && prefix != "" {
		candidates = append(candidates, spec.Domain+"."+prefix+"get")
	}
	candidates = append(candidates, spec.Domain+".get")
	for _, c := range candidates {
		if c != spec.ID && slices.Contains(spec.RelatedActions, c) {
			return c
		}
	}
	return ""
}

// hasParam reports whether the action's input schema has a property name.
func hasParam(spec *ActionSpec, name string) bool {
	props, _ := spec.InputSchema["properties"].(map[string]any)
	_, ok := props[name]
	return ok
}

// objectRows returns items as objects, or false when one is not an object.
func objectRows(items []any) ([]map[string]any, bool) {
	rows := make([]map[string]any, 0, len(items))
	for _, it := range items {
		m, ok := it.(map[string]any)
		if !ok {
			return nil, false
		}
		rows = append(rows, m)
	}
	return rows, true
}

// allScalars reports whether every item is a JSON scalar.
func allScalars(items []any) bool {
	for _, it := range items {
		if !isScalar(it) {
			return false
		}
	}
	return true
}

// listColumns chooses a table's columns: the hint's columns some row has, or
// else the identity and state fields present, filled up with other fields
// that fit in a cell; then pruneColumns drops the ones that add nothing, and
// the identity columns it dropped as repeats are returned too.
func listColumns(hint []string, rows []map[string]any) (cols, repeated []string) {
	sample := rows
	if len(sample) > columnSample {
		sample = sample[:columnSample]
	}
	cols = presentColumns(hint, sample, len(hint))
	if len(cols) < 2 {
		// The items are not the shape the hint was written for.
		cols = presentColumns(slices.Concat(identityFields, describeFields), sample, maxColumns)
		if len(cols) < minColumns {
			cols = append(cols, presentColumns(otherKeys(sample, cols), sample, minColumns-len(cols))...)
		}
	}
	return pruneColumns(cols, rows)
}

// presentColumns is the first max of candidates that some row of sample has
// with a value a cell can show.
func presentColumns(candidates []string, sample []map[string]any, limit int) []string {
	var cols []string
	for _, c := range candidates {
		if len(cols) == limit {
			break
		}
		for _, r := range sample {
			if v, ok := lookupPath(r, c); ok && cellable(v) {
				cols = append(cols, c)
				break
			}
		}
	}
	return cols
}

// otherKeys is every key of rows not in taken, sorted.
func otherKeys(rows []map[string]any, taken []string) []string {
	seen := map[string]bool{}
	for _, r := range rows {
		for k := range r {
			if !slices.Contains(taken, k) {
				seen[k] = true
			}
		}
	}
	return SortedKeys(seen)
}

// pruneColumns drops a column that is empty in every row, and an identity
// column (id, name...) that repeats an earlier identity column in every row
// (a volume's id and name), which it returns as repeated. Only identity
// columns are compared: two flags or counts that happen to agree on a short
// page are still different fields.
func pruneColumns(cols []string, rows []map[string]any) (out, repeated []string) {
	text := func(c string, r map[string]any) string {
		v, _ := lookupPath(r, c)
		return cellText(c, v)
	}
	for _, c := range cols {
		empty := true
		for _, r := range rows {
			if text(c, r) != "" {
				empty = false
				break
			}
		}
		switch {
		case empty:
		case slices.Contains(identityFields, c) && repeatsColumn(c, out, rows, text):
			repeated = append(repeated, c)
		default:
			out = append(out, c)
		}
	}
	return out, repeated
}

// repeatsColumn reports whether c shows, in every row, the same text as one
// of the identity columns in prev.
func repeatsColumn(c string, prev []string, rows []map[string]any, text func(string, map[string]any) string) bool {
	for _, p := range prev {
		if !slices.Contains(identityFields, p) {
			continue
		}
		same := true
		for _, r := range rows {
			if text(p, r) != text(c, r) {
				same = false
				break
			}
		}
		if same {
			return true
		}
	}
	return false
}

// renderTable writes rows as a Markdown table and returns, sorted, the
// top-level fields some row has with a value that no column shows (repeated
// columns show what another column does, so they count as shown). A column
// on a dotted path shows only that leaf, so its parent counts as not shown.
func renderTable(b *strings.Builder, rows []map[string]any, cols, repeated []string) (hidden []string) {
	if len(cols) == 0 {
		writeFenced(b, "json", indentedJSON(rows))
		return nil
	}
	b.WriteString("| " + strings.Join(escapeAll(cols, EscapeCell), " | ") + " |\n")
	b.WriteString("|" + strings.Repeat(" --- |", len(cols)) + "\n")
	notShown := map[string]bool{}
	for _, r := range rows {
		cells := make([]string, len(cols))
		for i, c := range cols {
			v, _ := lookupPath(r, c)
			cells[i] = cellText(c, v)
		}
		b.WriteString("| " + strings.Join(cells, " | ") + " |\n")
		for k, v := range r {
			if !slices.Contains(cols, k) && !slices.Contains(repeated, k) && !emptyValue(v) {
				notShown[k] = true
			}
		}
	}
	return SortedKeys(notShown)
}

// emptyValue reports a value that carries nothing: null, "", [] or {}.
func emptyValue(v any) bool {
	switch t := v.(type) {
	case nil:
		return true
	case string:
		return t == ""
	case []any:
		return len(t) == 0
	case map[string]any:
		return len(t) == 0
	}
	return false
}

// escapeAll applies escape to each of values.
func escapeAll(values []string, escape func(string) string) []string {
	out := make([]string, len(values))
	for i, v := range values {
		out[i] = escape(v)
	}
	return out
}

// paginationSummary is the one-line summary of a list's pagination. A
// negative count is one Arcane did not compute (project_backup.list answers
// -1 without includeTotal), shown as not counted rather than as -1.
func paginationSummary(p map[string]any) string {
	get := func(k string) (int64, bool) {
		switch v := p[k].(type) {
		case json.Number:
			n, err := v.Int64()
			return n, err == nil
		case float64:
			return int64(v), true
		}
		return 0, false
	}
	total, okT := get("totalItems")
	page, okP := get("currentPage")
	pages, okPs := get("totalPages")
	if !okT {
		return ""
	}
	s := fmt.Sprintf("%d total", total)
	if total < 0 {
		s = "total not counted"
	}
	switch {
	case okP && okPs && pages >= 0:
		s += fmt.Sprintf(", page %d of %d", page, pages)
		if page < pages {
			s += " (use start/limit to page)"
		}
	case okP && okPs:
		s += fmt.Sprintf(", page %d", page)
		if next, _ := p["hasNextPage"].(bool); next {
			s += " (more pages, use start/limit to page)"
		}
	}
	return s
}
