// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package openapi

import (
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
)

const componentRefPrefix = "#/components/schemas/"

// schemaBuilder accumulates one operation's input schema, or (response.go)
// its output schema.
type schemaBuilder struct {
	components map[string]any
	props      map[string]any
	order      []string
	required   []string
	defs       map[string]any
	// drop is the keyword ("readOnly" or "writeOnly") marking the
	// properties this direction leaves out, at every depth: Huma marks the
	// fields the server owns readOnly (an input never carries them, and
	// Huma does not require them of a request) and the secrets a client
	// sends writeOnly (Arcane never returns them). A property is marked
	// by the keyword on its own keys only, beside its $ref included, where
	// Huma's generator writes it (dropped). A schema served as a top-level
	// property of its own (a whole body, a parameter, a flattened body's or
	// a form's field, a response's member or wrapped value) is also served
	// without the keyword through its references (rootCopy).
	drop string
	// output marks an output schema's builder.
	output bool
	// keepReadOnly keeps readOnly properties in an input (fullRecordBodies)
	// but still drops them from required: Huma never requires them of a
	// request.
	keepReadOnly bool
}

// newSchemaBuilder starts an input schema: readOnly properties are left out.
func newSchemaBuilder(components map[string]any) *schemaBuilder {
	return &schemaBuilder{components: components, props: map[string]any{}, defs: map[string]any{}, drop: "readOnly"}
}

// newOutputBuilder starts an output schema: writeOnly properties are left
// out.
func newOutputBuilder(components map[string]any) *schemaBuilder {
	b := newSchemaBuilder(components)
	b.drop, b.output = "writeOnly", true
	return b
}

// isEnvelopeDecoration reports the members of Arcane's multi-environment
// envelope that v3.1.1 also puts into a few entities answered whole
// (types/jobschedule.go, settings.go, system.go: JobScheduleConfig,
// SettingsSnapshot, UpgradeCheckResult, JobListResponse), by their
// documented text: environments ("Per-environment ... behind a
// multi-environment response") and failedEnvironments. A request body that
// reuses such an entity (update-job-schedules) takes them as no input: they
// report per-environment results and no handler reads them.
func isEnvelopeDecoration(name string, m map[string]any) bool {
	desc, _ := m["description"].(string)
	switch name {
	case "environments":
		return strings.HasPrefix(desc, "Per-environment ") && strings.HasSuffix(desc, " behind a multi-environment response")
	case "failedEnvironments":
		return desc == "Environments whose results are missing from a multi-environment response"
	}
	return false
}

// dropped reports a property schema this builder's direction leaves out.
// Huma's "$schema" link is output decoration and never an input. The row
// decoration of a listed entity (types.EnvironmentTag's environmentId and
// environmentName) is readOnly since Arcane v3.2.1 (#5170), so the readOnly
// rule leaves it out of every input.
//
// The keyword counts on the property's own keys only, beside a $ref
// included, which is where Huma's generator writes it (Huma v2.41.0
// schema.go, on the field's schema, beside its $ref). For readOnly that is
// also the only place Arcane's validator reads it (validate.go: a
// property's readOnly is taken before its $ref is followed, and allOf is
// never consulted), so a property readOnly only through its $ref target or
// an allOf branch is still required of a request and stays an input. Huma
// reads writeOnly only when it validates a response, which Arcane never
// does: Arcane returns whatever its handler sets, so the output rule
// follows where the generator writes the keyword, and a property writeOnly
// only through its $ref target or an allOf branch stays in the output.
func (b *schemaBuilder) dropped(name string, schema any) bool {
	m, _ := schema.(map[string]any)
	if !b.output {
		if name == "$schema" {
			return true
		}
		if isEnvelopeDecoration(name, m) {
			return true
		}
	}
	return !b.keepReadOnly && m[b.drop] == true
}

// rootMarked reports whether this builder's keyword applies to a schema of
// the document that rootCopy copies: on its own keys, on the component its
// $ref names (a chain of them included), or on a branch of its allOf. All
// of these describe the same value, so a client that honors the keyword
// reads it on the value (JSON Schema Validation 2020-12, section 9.4: one
// true among several occurrences makes it true). anyOf and oneOf are not
// followed: their branches describe the value only when they match it, and
// stripping the keyword there would take a copy of each branch's
// components; Arcane's document has no anyOf, and oneOf only in event
// stream items, which are never shaped. Each component is read once per
// call, so a cycle of references ends.
func (b *schemaBuilder) rootMarked(schema any) bool {
	return b.rootMarkedFrom(schema, map[string]bool{})
}

func (b *schemaBuilder) rootMarkedFrom(schema any, seen map[string]bool) bool {
	m, _ := schema.(map[string]any)
	if m[b.drop] == true {
		return true
	}
	if name, ok := componentName(m); ok && !seen[name] {
		seen[name] = true
		if b.rootMarkedFrom(b.components[name], seen) {
			return true
		}
	}
	all, _ := m["allOf"].([]any)
	for _, branch := range all {
		if b.rootMarkedFrom(branch, seen) {
			return true
		}
	}
	return false
}

// refAnnotations are the keywords that, beside a $ref rootCopy inlines,
// describe the value without asserting anything of it, so they are merged
// over the inlined copy (the reference's own text wins) instead of making
// it an allOf branch, which schema walkers that follow only $ref
// (toolutil.SchemaParams) would not descend.
var refAnnotations = map[string]bool{
	"title": true, "description": true, "default": true, "examples": true, "example": true,
	"deprecated": true, "readOnly": true, "writeOnly": true, "$comment": true,
}

// componentName is the component a schema's $ref names, if it names one.
func componentName(schema map[string]any) (string, bool) {
	ref, _ := schema["$ref"].(string)
	return strings.CutPrefix(ref, componentRefPrefix)
}

// rootCopy copies a schema that becomes an input or output property of its
// own (a whole request body, a parameter, the items or value of a wrapped
// response; and, once the property rule has kept them, a flattened body's
// field, a form field, a response's member) so that this builder's keyword
// applies nowhere on its root. A whole value's root names no property, so
// the keyword there would mark the property that carries it as one never to
// send, or never returned; a kept field's keyword reaches it only through a
// reference Arcane does not read for it (dropped). It is
// removed from the root's own keys and from its allOf branches
// (rootMarked), and a component it applies to through the root's
// $ref is inlined as a copy without it: the shared $defs entry keeps the
// keyword for its other uses (an array's items, a property, the other
// direction). The inlined copy replaces the $ref; the $ref's siblings are
// merged over it when they are annotations only (refAnnotations), and
// otherwise sit beside it in allOf, which is what a $ref with siblings
// means. A component the keyword does not apply to stays a reference. Only
// the root is copied: the properties inside it follow the property rule
// (dropped).
func (b *schemaBuilder) rootCopy(schema map[string]any) map[string]any {
	return b.rootCopyFrom(schema, map[string]bool{})
}

// rootCopyFrom is rootCopy with the components already inlined into this
// root. Every schema it reaches (allOf branches, $ref targets) describes
// the same value, so a component met again adds nothing that its first copy
// does not already ask of the value, and becomes the schema that accepts
// everything: that is how a cycle of references ends.
func (b *schemaBuilder) rootCopyFrom(schema map[string]any, seen map[string]bool) map[string]any {
	out := deepCopy(schema)
	delete(out, b.drop)
	all, _ := out["allOf"].([]any)
	for i, branch := range all {
		if m, ok := branch.(map[string]any); ok {
			all[i] = b.rootCopyFrom(m, seen)
		}
	}
	name, ok := componentName(out)
	if !ok || !b.rootMarked(b.components[name]) {
		return out
	}
	delete(out, "$ref")
	inlined := map[string]any{}
	if !seen[name] {
		seen[name] = true
		comp, _ := b.components[name].(map[string]any)
		inlined = b.rootCopyFrom(comp, seen)
	}
	if annotationsOnly(out) {
		maps.Copy(inlined, out)
		return inlined
	}
	out["allOf"] = append(all, inlined)
	return out
}

// annotationsOnly reports whether every keyword of a schema is one of
// refAnnotations or an OpenAPI extension ("x-" prefix, which asserts
// nothing of the value), true for none. $id and $anchor are not merged:
// $id would change the base the inlined copy's own references resolve
// against.
func annotationsOnly(schema map[string]any) bool {
	for k := range schema {
		if !refAnnotations[k] && !strings.HasPrefix(k, "x-") {
			return false
		}
	}
	return true
}

// fullRecordBodies are the operations whose request body carries whole
// records, the fields Huma marks readOnly included, because the handler
// reads them, each with the evidence. Their inputs keep readOnly fields.
var fullRecordBodies = map[string]string{
	// The manager pushes its S3 destinations to an agent as they are:
	// S3DestinationService.SyncS3Destinations (Arcane v3.0.1
	// backend/internal/s3/service.go:283-330) refuses an item without
	// id ("S3 destination ID is required") and keeps createdAt and
	// updatedAt, all three readOnly in the S3Destination it reuses.
	"sync-s3-destinations": "the S3 destination sync reads id, createdAt and updatedAt",
}

func (b *schemaBuilder) addProperty(name string, schema map[string]any, required bool) error {
	if _, dup := b.props[name]; dup {
		return fmt.Errorf("input property %q declared twice", name)
	}
	b.props[name] = b.rewriteRefs(schema)
	b.order = append(b.order, name)
	if required {
		b.required = append(b.required, name)
	}
	return nil
}

// addBody adds the request body's properties and returns their bindings.
func (b *schemaBuilder) addBody(contentType string, schema map[string]any, required bool) ([]Binding, error) {
	switch {
	case contentType == "application/json":
		return b.addJSONBody(schema, required)
	case contentType == "multipart/form-data":
		return b.addMultipartBody(schema)
	case IsRawBody(contentType):
		return b.addRawBody(required)
	}
	return nil, fmt.Errorf("unsupported request body type %q", contentType)
}

func (b *schemaBuilder) addJSONBody(schema map[string]any, required bool) ([]Binding, error) {
	resolved := b.resolve(schema)
	props, _ := resolved["properties"].(map[string]any)
	names := b.inputNames(props)
	if !typeIs(resolved, "object") || len(props) == 0 || slices.ContainsFunc(names, b.declared) {
		return b.addWholeBody(schema, required)
	}

	bodyRequired := map[string]bool{}
	for _, r := range asStrings(resolved["required"]) {
		bodyRequired[r] = true
	}
	bindings := make([]Binding, 0, len(names))
	for _, name := range names {
		ps, _ := props[name].(map[string]any)
		// The property rule (dropped, and the field's own keys here) decides
		// whether a field is kept and required; once kept, the field is an
		// input property of its own, so its served form follows the root
		// rule: a readOnly that reaches it only through its $ref or an allOf
		// branch would tell a client to omit a field Arcane requires.
		if err := b.addProperty(name, b.rootCopy(ps), required && bodyRequired[name] && ps[b.drop] != true); err != nil {
			return nil, err
		}
		bindings = append(bindings, Binding{Property: name, In: InBody, Wire: name})
	}
	return bindings, nil
}

// inputNames are the names of a body's properties that are inputs, sorted.
// Huma adds a read-only "$schema" link to every body schema, and marks the
// fields the server owns readOnly: never inputs (dropped).
func (b *schemaBuilder) inputNames(props map[string]any) []string {
	names := make([]string, 0, len(props))
	for name, ps := range props {
		if !b.dropped(name, ps) {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names
}

// declared reports whether the input schema has the property name already.
func (b *schemaBuilder) declared(name string) bool {
	_, has := b.props[name]
	return has
}

// addWholeBody adds the request body as one property, body: a body that is
// no object with properties, or with one that another input has the name of.
func (b *schemaBuilder) addWholeBody(schema map[string]any, required bool) ([]Binding, error) {
	// The body's root names no property, so a readOnly there (which
	// a flattened body ignores), on its own keys, through its $ref or
	// in its allOf, would mark the property that carries the body as
	// one never to send (rootCopy).
	body := b.rootCopy(schema)
	if body == nil {
		// A media type without a schema takes any JSON value.
		body = map[string]any{}
	}
	if _, ok := body["description"]; !ok {
		body["description"] = "Request body."
	}
	if err := b.addProperty("body", body, required); err != nil {
		return nil, err
	}
	return []Binding{{Property: "body", In: InBodyWhole}}, nil
}

func (b *schemaBuilder) addMultipartBody(schema map[string]any) ([]Binding, error) {
	resolved := b.resolve(schema)
	props, _ := resolved["properties"].(map[string]any)
	req := map[string]bool{}
	for _, r := range asStrings(resolved["required"]) {
		req[r] = true
	}
	var bindings []Binding
	for _, name := range b.inputNames(props) {
		ps, _ := props[name].(map[string]any)
		ps = b.resolve(ps)
		binding := Binding{Property: name, In: InForm, Wire: name}
		switch {
		case isBinary(ps):
			binding.File = true
			ps = fileObjectSchema(stringOr(ps["description"], "File to upload."))
		case typeIs(ps, "array") && isBinary(asMap(ps["items"])):
			binding.File, binding.Array = true, true
			ps = map[string]any{
				"type":        "array",
				"description": stringOr(ps["description"], "Files to upload."),
				"items":       fileObjectSchema("One file."),
			}
		default:
			// A kept form field is an input property of its own. The
			// component its $ref resolved to may be readOnly at its root
			// or in an allOf branch, where Huma reads it of no form field
			// (it validates the field's value against that schema, whose
			// root readOnly asserts nothing, and requires the field by the
			// form's required list), so the served copy loses the keyword
			// there (rootCopy).
			ps = b.rootCopy(ps)
		}
		if err := b.addProperty(name, ps, req[name]); err != nil {
			return nil, err
		}
		bindings = append(bindings, binding)
	}
	return bindings, nil
}

func (b *schemaBuilder) addRawBody(required bool) ([]Binding, error) {
	if err := b.addProperty(FileContent, map[string]any{
		"type":        "string",
		"description": "Request body as UTF-8 text. Use contentBase64 instead for binary data.",
	}, false); err != nil {
		return nil, err
	}
	if err := b.addProperty(FileContentBase64, map[string]any{
		"type":            "string",
		"contentEncoding": "base64",
		"description":     "Request body as base64. Exactly one of content or contentBase64 is required.",
	}, false); err != nil {
		return nil, err
	}
	_ = required // one of two properties is required; enforced by the executor
	return []Binding{{Property: FileContent, In: InRaw}, {Property: FileContentBase64, In: InRaw}}, nil
}

// fileObjectSchema is how a model passes one file part.
func fileObjectSchema(desc string) map[string]any {
	return map[string]any{
		"type":        "object",
		"description": desc + " Pass the content as UTF-8 text in content, or as base64 in contentBase64.",
		"properties": map[string]any{
			FileName:          map[string]any{"type": "string", "description": "File name sent with the part."},
			FileContent:       map[string]any{"type": "string", "description": "File content as UTF-8 text."},
			FileContentBase64: map[string]any{"type": "string", "contentEncoding": "base64", "description": "File content as base64."},
		},
		"additionalProperties": false,
	}
}

func (b *schemaBuilder) build() map[string]any {
	props := make(map[string]any, len(b.props))
	maps.Copy(props, b.props)
	out := map[string]any{
		"type":                 "object",
		"properties":           props,
		"additionalProperties": false,
	}
	if len(b.required) > 0 {
		req := make([]any, len(b.required))
		for i, r := range b.required {
			req[i] = r
		}
		out["required"] = req
	}
	if len(b.defs) > 0 {
		out["$defs"] = b.defs
	}
	return out
}

// resolve follows a top-level component $ref; the result is not rewritten
// and must not be mutated.
func (b *schemaBuilder) resolve(schema map[string]any) map[string]any {
	for range 8 {
		ref, ok := schema["$ref"].(string)
		if !ok || !strings.HasPrefix(ref, componentRefPrefix) {
			return schema
		}
		next, ok := b.components[strings.TrimPrefix(ref, componentRefPrefix)].(map[string]any)
		if !ok {
			return schema
		}
		schema = next
	}
	return schema
}

// rewriteRefs copies schema, pointing every component reference at $defs and
// pulling the referenced components (transitively) into b.defs.
func (b *schemaBuilder) rewriteRefs(schema map[string]any) map[string]any {
	out, _ := b.rewriteValue(schema).(map[string]any)
	return out
}

// nameMaps are the keywords whose value maps names to schemas. The map
// itself is no schema: its keys are field names, so a field called
// "properties" or "$ref" is a field like any other there.
var nameMaps = map[string]bool{"properties": true, "patternProperties": true, "$defs": true, "definitions": true, "dependentSchemas": true}

// dataKeywords are the keywords whose value is instance data, not a schema
// (JSON Schema 2020-12 const, enum, default and examples, and OpenAPI 3.0's
// example): an object there is a value the schema describes, so its keys
// are copied as they are, never read as keywords ("properties", "$ref").
var dataKeywords = map[string]bool{"const": true, "enum": true, "default": true, "examples": true, "example": true}

// rewriteValue rewrites a schema, or any value under one of its keywords.
func (b *schemaBuilder) rewriteValue(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, vv := range t {
			out[k] = b.rewriteKeyword(k, vv)
		}
		b.dropRequired(out, t)
		return out
	case []any:
		out := make([]any, len(t))
		for i, vv := range t {
			out[i] = b.rewriteValue(vv)
		}
		return out
	default:
		return v
	}
}

// rewriteKeyword rewrites the value v of a schema's keyword k: data is copied
// as it is, a component $ref points into $defs (pulling the definition in),
// a map of named schemas has each rewritten (properties leaving out the
// dropped ones), and anything else is rewritten as a schema or a value.
func (b *schemaBuilder) rewriteKeyword(k string, v any) any {
	if dataKeywords[k] {
		return copyValue(v)
	}
	if ref, ok := v.(string); ok && k == "$ref" && strings.HasPrefix(ref, componentRefPrefix) {
		name := strings.TrimPrefix(ref, componentRefPrefix)
		b.pullDef(name)
		return "#/$defs/" + name
	}
	if named, ok := v.(map[string]any); ok && nameMaps[k] {
		if k == "properties" {
			return b.rewriteProperties(named)
		}
		return b.rewriteNamed(named)
	}
	return b.rewriteValue(v)
}

// rewriteNamed rewrites the value of a nameMaps keyword: every entry is a
// schema, the map holding them is none.
func (b *schemaBuilder) rewriteNamed(named map[string]any) map[string]any {
	out := make(map[string]any, len(named))
	for name, schema := range named {
		out[name] = b.rewriteValue(schema)
	}
	return out
}

// rewriteProperties rewrites the value of a properties keyword without the
// properties this builder's direction leaves out (dropped) and the
// "$schema" link Huma adds to every object, which is left out in both
// directions: inputs never carry it and outputs name it nowhere. They are
// left out before their schemas are rewritten, so a component that only a
// left-out property refers to is not pulled into $defs (Group's writeOnly
// roleAssignments and its UserRoleAssignmentInput, in an output).
func (b *schemaBuilder) rewriteProperties(props map[string]any) map[string]any {
	out := make(map[string]any, len(props))
	for name, schema := range props {
		if name == "$schema" || b.dropped(name, schema) {
			continue
		}
		out[name] = b.rewriteValue(schema)
	}
	return out
}

// dropRequired removes, from one rewritten object schema out, the required
// entries of the properties of its source src that rewriteProperties left
// out, and of those an input keeps but never requires (keepReadOnly). A
// property is judged by its own keys (dropped).
func (b *schemaBuilder) dropRequired(out, src map[string]any) {
	props, ok := src["properties"].(map[string]any)
	if !ok {
		return
	}
	gone := map[string]bool{}
	for name, ps := range props {
		if m, _ := ps.(map[string]any); b.dropped(name, ps) || (b.keepReadOnly && m[b.drop] == true) {
			gone[name] = true
		}
	}
	req, ok := out["required"].([]any)
	if !ok || len(gone) == 0 {
		return
	}
	kept := make([]any, 0, len(req))
	for _, r := range req {
		if name, isString := r.(string); !isString || !gone[name] {
			kept = append(kept, r)
		}
	}
	if len(kept) == 0 {
		delete(out, "required")
		return
	}
	out["required"] = kept
}

func (b *schemaBuilder) pullDef(name string) {
	if _, done := b.defs[name]; done {
		return
	}
	comp, ok := b.components[name].(map[string]any)
	if !ok {
		b.defs[name] = map[string]any{}
		return
	}
	b.defs[name] = map[string]any{} // placeholder breaks reference cycles
	b.defs[name] = b.rewriteValue(comp)
}

func typeIs(schema map[string]any, want string) bool {
	switch t := schema["type"].(type) {
	case string:
		return t == want
	case []any:
		for _, x := range t {
			if x == want {
				return true
			}
		}
	}
	return false
}

func isBinary(schema map[string]any) bool {
	return typeIs(schema, "string") && (schema["format"] == "binary" || schema["contentMediaType"] == "application/octet-stream")
}

func asMap(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

func asStrings(v any) []string {
	arr, _ := v.([]any)
	out := make([]string, 0, len(arr))
	for _, x := range arr {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func stringOr(v any, fallback string) string {
	if s, ok := v.(string); ok && s != "" {
		return s
	}
	return fallback
}
