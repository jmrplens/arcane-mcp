// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package openapi

import (
	"maps"
	"sort"
	"strings"
)

// Output schemas. An action's structuredContent is not Arcane's response
// body: toolutil.Unwrap takes the payload out of Arcane's {success, data,
// pagination} envelope (objects as they are, arrays under "items", scalars
// under "value", with "pagination" and the envelope's other members beside
// them). OutputSchema describes that shape, derived from the operation's
// 2xx JSON response schema.
//
// Arcane does not always send what its document declares, and a client may
// reject a result that does not match a declared output schema, which would
// turn a successful call into an error. So the derived schema is relaxed: it
// states the types of the fields Arcane declares and nothing a divergent but
// harmless response could break. Every type also admits null, no field is
// required, objects stay open, and value constraints (enum, format, pattern,
// bounds) are dropped. Check reports where a value still does not fit, and
// Conform replaces those parts with null, which the relaxed schema always
// admits.

// responseMedia is one 2xx response's JSON schema, kept by Parse.
type responseMedia struct {
	code   string
	schema map[string]any
}

// addResponse keeps a 2xx response's JSON schema for the output schema.
func (o *Operation) addResponse(code string, content map[string]rawMedia) {
	for _, ct := range keys(content) {
		if strings.Contains(ct, "json") {
			o.responses = append(o.responses, responseMedia{code: code, schema: content[ct].Schema})
			return
		}
	}
}

// buildOutput derives the operation's output schema from the responses
// Parse kept; nil when there is no JSON success response or none whose
// shape can be stated.
func (s *Spec) buildOutput(o *Operation) map[string]any {
	if len(o.responses) == 0 || o.EventStream {
		return nil
	}
	sort.Slice(o.responses, func(i, j int) bool { return o.responses[i].code < o.responses[j].code })
	b := newOutputBuilder(s.outputComponents())
	var shapes []any
	for _, r := range o.responses {
		shape := b.shapeResponse(r.schema)
		if shape == nil {
			return nil
		}
		shapes = append(shapes, shape)
	}
	out, _ := shapes[0].(map[string]any)
	if len(shapes) > 1 {
		out = map[string]any{"type": "object", "anyOf": shapes}
	}
	out = relaxSchema(out)
	// The root is always an object (Unwrap makes one), and MCP requires an
	// output schema's type to be exactly "object": clients refuse a tool
	// list whose output schema says otherwise.
	out["type"] = "object"
	if branches, ok := out["anyOf"].([]any); ok {
		out["anyOf"] = branches[:len(branches)-1] // relaxSchema's null branch
	}
	if len(b.defs) > 0 {
		defs := make(map[string]any, len(b.defs))
		for name, d := range b.defs {
			defs[name] = relaxSub(d)
		}
		out["$defs"] = defs
	}
	return out
}

// shapeResponse returns the schema of what Unwrap makes of a body with the
// given schema, or nil when the body's shape cannot be told.
func (b *schemaBuilder) shapeResponse(schema map[string]any) map[string]any {
	body := b.resolve(schema)
	props, _ := body["properties"].(map[string]any)
	if _, envelope := props["success"]; envelope {
		return b.shapeEnvelope(props)
	}
	return b.shapeValue(schema)
}

// shapeEnvelope is Unwrap's result for an envelope: the data member's
// shape, plus pagination and every other member but success.
func (b *schemaBuilder) shapeEnvelope(props map[string]any) map[string]any {
	out := map[string]any{}
	if data, ok := props["data"].(map[string]any); ok {
		shaped := b.shapeValue(data)
		if shaped == nil {
			// Unknown data: an open object is all that can be said.
			shaped = map[string]any{"type": "object"}
		}
		if p, has := shaped["properties"].(map[string]any); has {
			maps.Copy(out, p)
		}
	}
	for name, ps := range props {
		switch {
		case name == "success", name == "data", name == "$schema", b.dropped(name, ps):
			continue
		}
		if _, taken := out[name]; taken && name != "pagination" {
			continue // Unwrap keeps data's member over the envelope's
		}
		out[name] = b.member(ps)
	}
	return objectSchema(out)
}

// shapeValue is wrapValue's result for a value of the given schema: an
// object's own properties, an array under items, a scalar under value.
func (b *schemaBuilder) shapeValue(schema map[string]any) map[string]any {
	resolved := b.resolve(schema)
	switch {
	case typeIs(resolved, "object") || resolved["properties"] != nil:
		out := map[string]any{}
		if p, ok := resolved["properties"].(map[string]any); ok {
			for name, ps := range p {
				if name != "$schema" && !b.dropped(name, ps) {
					out[name] = b.member(ps)
				}
			}
		}
		return objectSchema(out)
	case typeIs(resolved, "array"):
		return objectSchema(map[string]any{"items": b.wrappedRoot(schema)})
	case typeIs(resolved, "string"), typeIs(resolved, "integer"), typeIs(resolved, "number"), typeIs(resolved, "boolean"):
		return objectSchema(map[string]any{"value": b.wrappedRoot(schema)})
	}
	return nil
}

// wrappedRoot is the property that carries a whole array or scalar value.
// The value's root names no property, so a writeOnly there (which an
// object's own properties never inherit), on its own keys, through its
// $ref or in its allOf, would mark the property that carries the response
// as one Arcane never returns.
func (b *schemaBuilder) wrappedRoot(schema map[string]any) map[string]any {
	return b.rewriteRefs(b.rootCopy(schema))
}

// member is a response member the property rule kept (dropped: no
// writeOnly on its own keys), an output property of its own: a writeOnly
// that reaches it only through its $ref or an allOf branch would tell a
// client Arcane never returns a member it does return, so it is served
// without one there (rootCopy), as a wrapped value is.
func (b *schemaBuilder) member(ps any) map[string]any {
	return b.rewriteRefs(b.rootCopy(asMap(ps)))
}

func objectSchema(props map[string]any) map[string]any {
	return map[string]any{"type": "object", "properties": props}
}

// OutputSchema returns a deep copy of the operation's output schema: the
// relaxed JSON Schema of the action's structuredContent, with referenced
// components under $defs. Nil when the operation has none (no JSON success
// response, an event stream, or a body whose shape cannot be told).
func (o *Operation) OutputSchema() map[string]any {
	return deepCopy(o.output)
}

// constraintKeywords are dropped by relaxSchema: they check values, not
// shapes, and are where a divergent response is most likely to break.
var constraintKeywords = []string{
	"required", "enum", "const", "pattern", "format", "minimum", "maximum",
	"exclusiveMinimum", "exclusiveMaximum", "minLength", "maxLength", "minItems",
	"maxItems", "uniqueItems", "minProperties", "maxProperties", "multipleOf",
	"dependentRequired", "not", "if", "then", "else", "contentEncoding",
	"unevaluatedProperties", "unevaluatedItems", "propertyNames", "contains",
	// Huma's prose for a pattern, meaningless once the pattern is gone.
	"patternDescription",
}

// relaxSchema returns a relaxed copy of schema (see the package comment on
// output schemas). Subschemas under properties, additionalProperties,
// patternProperties, items, prefixItems and the combinators are relaxed too.
func relaxSchema(schema map[string]any) map[string]any {
	if schema == nil {
		return nil
	}
	out := maps.Clone(schema)
	for _, k := range constraintKeywords {
		delete(out, k)
	}
	if ap, ok := out["additionalProperties"].(bool); ok && !ap {
		delete(out, "additionalProperties")
	}
	if one, ok := out["oneOf"]; ok {
		// Exactly one is a constraint a null or a loose value can break.
		delete(out, "oneOf")
		out["anyOf"] = one
	}
	out["type"] = nullableType(out["type"])
	if out["type"] == nil {
		delete(out, "type")
	}
	relaxSubschemas(out)
	return out
}

// nullableType is a type keyword that also admits null; nil when there is
// none.
func nullableType(t any) any {
	switch x := t.(type) {
	case string:
		if x == "null" {
			return x
		}
		return []any{x, "null"}
	case []any:
		if containsString(x, "null") {
			return x
		}
		return append(append([]any{}, x...), "null")
	}
	return t
}

// relaxSubschemas relaxes, in place, the subschemas of a schema copy.
func relaxSubschemas(out map[string]any) {
	for _, k := range []string{"properties", "patternProperties"} {
		if m, ok := out[k].(map[string]any); ok {
			out[k] = relaxNamed(m)
		}
	}
	for _, k := range []string{"additionalProperties", "items"} {
		if m, ok := out[k].(map[string]any); ok {
			out[k] = relaxSchema(m)
		}
	}
	for _, k := range []string{"prefixItems", "anyOf", "allOf"} {
		arr, ok := out[k].([]any)
		if !ok {
			continue
		}
		r := make([]any, 0, len(arr)+1)
		for _, sub := range arr {
			r = append(r, relaxSub(sub))
		}
		if k == "anyOf" {
			r = append(r, map[string]any{"type": "null"})
		}
		out[k] = r
	}
}

// relaxNamed relaxes the subschemas a keyword holds by name, in a new map.
func relaxNamed(m map[string]any) map[string]any {
	r := make(map[string]any, len(m))
	for name, sub := range m {
		r[name] = relaxSub(sub)
	}
	return r
}

// relaxSub relaxes a subschema; a boolean schema stays as it is.
func relaxSub(sub any) any {
	if m, ok := sub.(map[string]any); ok {
		return relaxSchema(m)
	}
	return sub
}

func containsString(arr []any, s string) bool {
	for _, x := range arr {
		if x == s {
			return true
		}
	}
	return false
}
