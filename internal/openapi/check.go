// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package openapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// Violation is one place where a value does not fit a schema.
type Violation struct {
	// Pointer is the JSON Pointer (RFC 6901) of the value; "" is the root.
	Pointer string `json:"pointer"`
	// Expected says what the schema asks for there ("string|null",
	// "anyOf", "required name").
	Expected string `json:"expected"`
	// Got is the JSON type of the value found ("integer", "object"...), or
	// "missing".
	Got string `json:"got"`
}

func (v Violation) String() string {
	ptr := v.Pointer
	if ptr == "" {
		ptr = "/"
	}
	return fmt.Sprintf("%s: expected %s, got %s", ptr, v.Expected, v.Got)
}

// maxCheckDepth bounds $ref chains and nesting, so a malformed schema
// cannot recurse without end.
const maxCheckDepth = 64

// Check validates value against schema, a JSON Schema as OutputSchema
// returns it, and returns every violation in a stable order. It covers the
// keywords output schemas use: $ref into $defs, type, enum, const,
// required, properties, additionalProperties, items, prefixItems, anyOf,
// oneOf (as anyOf) and allOf; other keywords are ignored. value is a
// decoded JSON value (json.Number or any Go number, string, bool, nil,
// map[string]any, []any); anything else is read through its JSON encoding.
func Check(schema map[string]any, value any) []Violation {
	c := &checker{root: schema}
	c.walk(schema, normalize(value), "", 0, false)
	return c.sorted()
}

// Conform returns a copy of value in which every part that does not fit
// schema is replaced by null, and the violations it replaced. A relaxed
// output schema admits null everywhere below its root, so the copy fits it;
// value itself is never modified. A root that is not an object is returned
// as an empty object.
func Conform(schema map[string]any, value any) (map[string]any, []Violation) {
	c := &checker{root: schema}
	v := normalize(value)
	fixed := c.walk(schema, v, "", 0, true)
	out, ok := fixed.(map[string]any)
	if !ok {
		out = map[string]any{}
	}
	return out, c.sorted()
}

type checker struct {
	root map[string]any
	out  []Violation
}

func (c *checker) sorted() []Violation {
	sort.SliceStable(c.out, func(i, j int) bool { return c.out[i].Pointer < c.out[j].Pointer })
	return c.out
}

func (c *checker) add(ptr, expected, got string) {
	c.out = append(c.out, Violation{Pointer: ptr, Expected: expected, Got: got})
}

// fits reports whether v fits node, without recording anything.
func (c *checker) fits(node, v any, depth int) bool {
	probe := &checker{root: c.root}
	probe.walk(node, v, "", depth, false)
	return len(probe.out) == 0
}

// walk checks v against node at ptr and returns v, or with fix the value
// with every misfit part replaced by nil (maps and slices are edited in
// place; Conform passes its own copy).
func (c *checker) walk(node, v any, ptr string, depth int, fix bool) any {
	if depth > maxCheckDepth {
		return v
	}
	switch n := node.(type) {
	case bool:
		if !n {
			c.add(ptr, "nothing (false schema)", jsonType(v))
			return fixed(v, fix)
		}
		return v
	case map[string]any:
		return c.walkSchema(n, v, ptr, depth, fix)
	}
	return v
}

func (c *checker) walkSchema(n map[string]any, v any, ptr string, depth int, fix bool) any {
	if ref, ok := n["$ref"].(string); ok {
		target, found := c.resolve(ref)
		if !found {
			return v // an unknown reference says nothing
		}
		v = c.walk(target, v, ptr, depth+1, fix)
	}
	if expected := c.unmet(n, v, depth); expected != "" {
		c.add(ptr, expected, jsonType(v))
		return fixed(v, fix)
	}
	if all, ok := n["allOf"].([]any); ok {
		for _, b := range all {
			v = c.walk(b, v, ptr, depth+1, fix)
		}
	}
	switch t := v.(type) {
	case map[string]any:
		c.walkObject(n, t, ptr, depth, fix)
	case []any:
		c.walkArray(n, t, ptr, depth, fix)
	}
	return v
}

// unmet is what schema n asks of v itself, not of its parts, and v is not:
// the first of its types, its enum, its const and its anyOf and oneOf that
// v does not fit, as a Violation's Expected says it, or "".
func (c *checker) unmet(n map[string]any, v any, depth int) string {
	if types := schemaTypes(n["type"]); len(types) > 0 && !typeAllowed(types, v) {
		return strings.Join(types, "|")
	}
	if enum, ok := n["enum"].([]any); ok && !inEnum(enum, v) {
		return "one of the enum values"
	}
	if cv, ok := n["const"]; ok && !sameJSON(cv, v) {
		return "the const value"
	}
	fits := func(branch any) bool { return c.fits(branch, v, depth+1) }
	for _, k := range []string{"anyOf", "oneOf"} {
		if branches, ok := n[k].([]any); ok && !slices.ContainsFunc(branches, fits) {
			return k
		}
	}
	return ""
}

func (c *checker) walkObject(n, obj map[string]any, ptr string, depth int, fix bool) {
	for _, r := range asStrings(n["required"]) {
		if _, ok := obj[r]; !ok {
			c.add(ptr+"/"+escapePointer(r), "required "+r, "missing")
		}
	}
	props, _ := n["properties"].(map[string]any)
	additional, hasAdditional := n["additionalProperties"]
	for _, k := range keys(obj) {
		sub, declared := props[k]
		if !declared {
			if !hasAdditional {
				continue
			}
			sub = additional
		}
		got := c.walk(sub, obj[k], ptr+"/"+escapePointer(k), depth+1, fix)
		if fix {
			obj[k] = got
		}
	}
}

func (c *checker) walkArray(n map[string]any, arr []any, ptr string, depth int, fix bool) {
	prefix, _ := n["prefixItems"].([]any)
	items, hasItems := n["items"]
	for i := range arr {
		var sub any
		switch {
		case i < len(prefix):
			sub = prefix[i]
		case hasItems:
			sub = items
		default:
			continue
		}
		got := c.walk(sub, arr[i], ptr+"/"+strconv.Itoa(i), depth+1, fix)
		if fix {
			arr[i] = got
		}
	}
}

// resolve finds a local reference: "#/$defs/name" or "#".
func (c *checker) resolve(ref string) (any, bool) {
	if ref == "#" {
		return c.root, true
	}
	name, ok := strings.CutPrefix(ref, "#/$defs/")
	if !ok {
		return nil, false
	}
	defs, _ := c.root["$defs"].(map[string]any)
	d, found := defs[unescapePointer(name)]
	return d, found
}

func fixed(v any, fix bool) any {
	if fix {
		return nil
	}
	return v
}

func schemaTypes(t any) []string {
	switch x := t.(type) {
	case string:
		return []string{x}
	case []any:
		return asStrings(x)
	}
	return nil
}

func typeAllowed(types []string, v any) bool {
	got := jsonType(v)
	for _, t := range types {
		if t == got || (t == "number" && got == "integer") {
			return true
		}
	}
	return false
}

// jsonType is the JSON Schema type of a normalized value; integral numbers
// are "integer".
func jsonType(v any) string {
	switch t := v.(type) {
	case nil:
		return "null"
	case bool:
		return "boolean"
	case string:
		return "string"
	case map[string]any:
		return "object"
	case []any:
		return "array"
	case json.Number:
		if _, err := t.Int64(); err == nil {
			return "integer"
		}
		if f, err := t.Float64(); err == nil && f == math.Trunc(f) && !math.IsInf(f, 0) {
			return "integer"
		}
		return "number"
	}
	return "unknown"
}

func inEnum(enum []any, v any) bool {
	for _, e := range enum {
		if sameJSON(e, v) {
			return true
		}
	}
	return false
}

func sameJSON(a, b any) bool {
	ja, errA := json.Marshal(normalize(a))
	jb, errB := json.Marshal(b)
	return errA == nil && errB == nil && bytes.Equal(ja, jb)
}

// normalize returns v as freshly decoded JSON (numbers as json.Number), a
// copy the caller may edit.
func normalize(v any) any {
	data, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var out any
	if dec.Decode(&out) != nil {
		return nil
	}
	return out
}

func escapePointer(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "~", "~0"), "/", "~1")
}

func unescapePointer(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "~1", "/"), "~0", "~")
}

// ValueAt returns the value at a JSON Pointer (RFC 6901) in a decoded JSON
// value (maps and []any), and whether there is one; "" is v itself.
func ValueAt(v any, pointer string) (any, bool) {
	if pointer == "" {
		return v, true
	}
	if !strings.HasPrefix(pointer, "/") {
		return nil, false
	}
	cur := v
	for tok := range strings.SplitSeq(pointer[1:], "/") {
		tok = unescapePointer(tok)
		switch c := cur.(type) {
		case map[string]any:
			next, ok := c[tok]
			if !ok {
				return nil, false
			}
			cur = next
		case []any:
			i, err := strconv.Atoi(tok)
			if err != nil || i < 0 || i >= len(c) {
				return nil, false
			}
			cur = c[i]
		default:
			return nil, false
		}
	}
	return cur, true
}
