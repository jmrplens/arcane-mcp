// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package openapi_test

import (
	"bytes"
	"encoding/json"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/api"
	"github.com/jmrplens/arcane-mcp/v3/internal/openapi"
)

// FuzzParse parses arbitrary documents and checks that Parse either fails
// or returns operations whose derived schemas and bindings agree:
//
//   - operations are sorted by path then method, each found by its ID;
//   - every input schema is a closed object whose properties are exactly
//     the properties of the operation's bindings, one binding each, with
//     every required name among them;
//   - every component reference is rewritten to a $defs entry that exists,
//     no nested properties object keeps Huma's "$schema" link, no
//     property at any depth keeps readOnly on its own keys, and no
//     top-level input property (a whole body, a parameter, a flattened
//     body's or a form's field) is readOnly as served: on its own keys,
//     through a $defs reference or in its allOf;
//   - the environment binding is the optional {id} of an environment
//     sub-resource; a session-only operation is never public;
//   - a constant query parameter has a value and is no input property;
//   - InputSchema hands out copies, and a second Parse derives the same.
func FuzzParse(f *testing.F) {
	for _, seed := range parseSeeds(f) {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, doc []byte) {
		s, err := openapi.Parse(doc)
		if err != nil {
			return
		}
		sv := readServed(doc)
		ops := s.Operations()
		if !sort.SliceIsSorted(ops, func(i, j int) bool {
			return ops[i].Path < ops[j].Path || (ops[i].Path == ops[j].Path && ops[i].Method < ops[j].Method)
		}) {
			t.Fatal("operations are not sorted by path then method")
		}
		again, err := openapi.Parse(doc)
		if err != nil {
			t.Fatalf("a second Parse failed: %v", err)
		}
		for _, op := range ops {
			if got, ok := s.Operation(op.ID); !ok || got != op {
				t.Fatalf("Operation(%q) does not return the operation", op.ID)
			}
			checkOperation(t, op, sv)
			other, _ := again.Operation(op.ID)
			if other == nil || !reflect.DeepEqual(other.InputSchema(), op.InputSchema()) || !reflect.DeepEqual(other.Bindings, op.Bindings) {
				t.Fatalf("%s: a second Parse derives something else", op.ID)
			}
		}
	})
}

// checkOperation checks one derived operation (see FuzzParse).
func checkOperation(t *testing.T, op *openapi.Operation, sv served) {
	t.Helper()
	if !slices.Contains([]string{"GET", "POST", "PUT", "PATCH", "DELETE"}, op.Method) {
		t.Fatalf("%s: method %q", op.ID, op.Method)
	}
	if op.SessionOnly && op.Public {
		t.Fatalf("%s: public and session-only", op.ID)
	}
	schema := op.InputSchema()
	before, err := json.Marshal(schema)
	if err != nil {
		t.Fatalf("%s: schema does not encode: %v", op.ID, err)
	}
	props, ok := schema["properties"].(map[string]any)
	if schema["type"] != "object" || !ok || schema["additionalProperties"] != false {
		t.Fatalf("%s: not a closed object schema: %v", op.ID, schema)
	}
	checkBindings(t, op, props)
	checkRequired(t, op, schema, props)
	checkRefs(t, op.ID, schema, sv)
	checkInputRoots(t, op, schema, sv)
	// A copy: changing it changes nothing the operation hands out next.
	props["fuzz-mutation"] = true
	schema["required"] = "changed"
	after, err := json.Marshal(op.InputSchema())
	if err != nil || !bytes.Equal(after, before) {
		t.Fatalf("%s: InputSchema is not a copy", op.ID)
	}
}

// checkBindings checks that the properties are exactly the bindings'
// properties, one binding each, and the environment binding's shape.
func checkBindings(t *testing.T, op *openapi.Operation, props map[string]any) {
	t.Helper()
	bound := map[string]bool{}
	for _, b := range op.Bindings {
		if bound[b.Property] {
			t.Fatalf("%s: property %q bound twice", op.ID, b.Property)
		}
		bound[b.Property] = true
		if _, ok := props[b.Property]; !ok {
			t.Fatalf("%s: binding %+v has no property", op.ID, b)
		}
		if b.EnvironmentDefault && (b.In != openapi.InPath || b.Wire != "id" || b.Property != openapi.EnvironmentProperty || !strings.HasPrefix(op.Path, openapi.EnvironmentPathPrefix+"/")) {
			t.Fatalf("%s: environment binding %+v on %s", op.ID, b, op.Path)
		}
	}
	if len(bound) != len(props) {
		t.Fatalf("%s: %d properties, %d bindings", op.ID, len(props), len(bound))
	}
	for name, v := range op.Constants {
		if v == "" {
			t.Fatalf("%s: constant %q has no value", op.ID, name)
		}
		for _, b := range op.Bindings {
			if b.In == openapi.InQuery && b.Wire == name {
				t.Fatalf("%s: constant %q is also bound to %q", op.ID, name, b.Property)
			}
		}
	}
}

// checkRequired checks that every required name is a property, and never
// the defaulted environment.
func checkRequired(t *testing.T, op *openapi.Operation, schema, props map[string]any) {
	t.Helper()
	defaulted := map[string]bool{}
	for _, b := range op.Bindings {
		defaulted[b.Property] = b.EnvironmentDefault
	}
	required, _ := schema["required"].([]any)
	for _, r := range required {
		name, _ := r.(string)
		if _, ok := props[name]; !ok {
			t.Fatalf("%s: required %v is not a property", op.ID, r)
		}
		if defaulted[name] {
			t.Fatalf("%s: the defaulted environment is required", op.ID)
		}
	}
}

// checkRefs checks that every component reference points into $defs at an
// entry that exists (unless the document wrote that $defs reference
// itself), that no nested properties object keeps a "$schema" link, and
// that no property keeps readOnly on its own keys (ownMarkedProperty).
func checkRefs(t *testing.T, id string, schema map[string]any, sv served) {
	t.Helper()
	defs, _ := schema["$defs"].(map[string]any)
	walk(schema, "", func(key string, v any) {
		ref, isString := v.(string)
		if !isString || key != "$ref" {
			return
		}
		if strings.HasPrefix(ref, "#/components/schemas/") {
			t.Fatalf("%s: reference %q not rewritten", id, ref)
		}
		if name, local := strings.CutPrefix(ref, "#/$defs/"); local && !sv.ownDefs[name] && defs[name] == nil {
			t.Fatalf("%s: reference %q has no $defs entry", id, ref)
		}
	})
	props, _ := schema["properties"].(map[string]any)
	for name, p := range props {
		walk(p, "", func(key string, v any) {
			if m, isMap := v.(map[string]any); isMap && key == "properties" && m["$schema"] != nil {
				t.Fatalf("%s: property %q keeps a nested $schema", id, name)
			}
		})
	}
	if id == "sync-s3-destinations" {
		return // a full-record body keeps its readOnly fields (fullRecordBodies)
	}
	if name, ok := ownMarkedProperty("readOnly", schema); ok {
		t.Fatalf("%s: input keeps the readOnly property %q", id, name)
	}
}

// checkInputRoots checks that no top-level input property is readOnly as
// served (markedBy). A whole body's or a parameter's root names no
// property, so the keyword there would mark the input itself as one never
// to send; a flattened body's or a form's field that is kept (no readOnly
// on its own keys) is one Arcane requires when its body does, so a keyword
// that reaches it through a reference would tell a client to omit it. That
// holds for a full-record body too (fullRecordBodies), whose kept readOnly
// fields are inputs.
func checkInputRoots(t *testing.T, op *openapi.Operation, schema map[string]any, sv served) {
	t.Helper()
	props, _ := schema["properties"].(map[string]any)
	defs, _ := schema["$defs"].(map[string]any)
	for name, ps := range props {
		if markedBy("readOnly", ps, defs, sv.ownDefs) {
			t.Fatalf("%s: the input %q is readOnly as served", op.ID, name)
		}
	}
}

// ownMarkedProperty returns a property, at any depth of a served schema
// (its own properties, those of its definitions and of every schema inside
// them, walkSchemas), whose own keys carry keyword. That is the property
// rule: Arcane's validator (Huma v2.41.0 validate.go) reads a property's
// readOnly and writeOnly there and nowhere else, beside its $ref included,
// so a property marked only through its $ref target or an allOf is still an
// input and still returned, and is not judged here.
func ownMarkedProperty(keyword string, schema map[string]any) (string, bool) {
	found, at := false, ""
	walkSchemas(schema, func(obj map[string]any) {
		props, _ := obj["properties"].(map[string]any)
		for name, ps := range props {
			if m, _ := ps.(map[string]any); !found && m[keyword] == true {
				found, at = true, name
			}
		}
	})
	return at, found
}

// schemaMaps are the keywords whose value maps names to schemas: the map
// itself is no schema, so a member named "properties" there is a field.
var schemaMaps = map[string]bool{"properties": true, "patternProperties": true, "$defs": true, "definitions": true, "dependentSchemas": true}

// walkSchemas calls fn for v and every schema under it: every object
// value, except the value of a schemaMaps keyword, whose entries are the
// schemas.
func walkSchemas(v any, fn func(map[string]any)) {
	switch t := v.(type) {
	case map[string]any:
		fn(t)
		for k, vv := range t {
			if named, ok := vv.(map[string]any); ok && schemaMaps[k] {
				for _, s := range named {
					walkSchemas(s, fn)
				}
				continue
			}
			walkSchemas(vv, fn)
		}
	case []any:
		for _, vv := range t {
			walkSchemas(vv, fn)
		}
	}
}

// markedBy reports whether keyword (readOnly or writeOnly) applies to a
// served root schema: on its own keys, through a "#/$defs/<name>"
// reference, or on a branch of its allOf, all of which describe the same
// value. The name is looked up in defs as written, the way Parse writes
// its references (it escapes no "/" or "~" of a component name), and a
// reference to a name the document wrote itself (own) is not followed.
// anyOf and oneOf are not followed, as rootCopy follows neither. It reads
// the served schema only, never the document Parse read.
func markedBy(keyword string, schema any, defs map[string]any, own map[string]bool) bool {
	seen := map[string]bool{}
	var marked func(v any) bool
	marked = func(v any) bool {
		m, _ := v.(map[string]any)
		if m[keyword] == true {
			return true
		}
		ref, _ := m["$ref"].(string)
		if name, local := strings.CutPrefix(ref, "#/$defs/"); local && !own[name] && !seen[name] {
			seen[name] = true
			if marked(defs[name]) {
				return true
			}
		}
		all, _ := m["allOf"].([]any)
		return slices.ContainsFunc(all, marked)
	}
	return marked(schema)
}

// walk calls fn for every value under v with the key it is stored under
// ("" for array elements and the root).
func walk(v any, key string, fn func(key string, v any)) {
	fn(key, v)
	switch t := v.(type) {
	case map[string]any:
		for k, vv := range t {
			walk(vv, k, fn)
		}
	case []any:
		for _, vv := range t {
			walk(vv, "", fn)
		}
	}
}

// served is what the oracles need to know of the document a served schema
// came from, read from the decoded document itself.
type served struct {
	// ownDefs are the names the document writes #/$defs references to
	// itself (a string that is exactly "#/$defs/<name>"). Parse leaves such
	// a reference alone and inlines nothing through it, so the oracles
	// neither require its entry nor follow references to the name.
	ownDefs map[string]bool
}

// readServed reads what served holds from a document.
func readServed(doc []byte) served {
	var decoded any
	_ = json.Unmarshal(doc, &decoded)
	sv := served{ownDefs: map[string]bool{}}
	walk(decoded, "", func(_ string, v any) {
		if s, ok := v.(string); ok {
			if name, local := strings.CutPrefix(s, "#/$defs/"); local {
				sv.ownDefs[name] = true
			}
		}
	})
	return sv
}

// parseSeeds are the documents of the package's tests and, cut from the
// vendored document, one small document per kind of operation (a JSON body,
// multipart files, an octet-stream body, a ZIP body, header and cookie parameters, an
// environment sub-resource, a public route) with the components it
// references.
func parseSeeds(tb testing.TB) [][]byte {
	tb.Helper()
	seeds := [][]byte{
		[]byte(miniDoc),
		[]byte(refDirectionDoc),
		[]byte(`{"paths":{"/a/{name}":{"post":{"operationId":"collide","parameters":[{"name":"name","in":"path","required":true}],"requestBody":{"content":{"application/json":{"schema":{"type":"object","properties":{"name":{"type":"string"}}}}}}}}},"components":{"schemas":{"L1":{"$ref":"#/components/schemas/L2"},"L2":{"$ref":"#/components/schemas/L1"}}}}`),
		[]byte(`{"security":[{"BearerAuth":[]}],"paths":{"/p":{"get":{"operationId":"p","security":[{}]}},"/s":{"get":{"operationId":"s"}}}}`),
		[]byte(`{"paths":{"/x":{"put":{"operationId":"o","parameters":[{"name":"X-Forwarded-For","in":"header"}],"requestBody":{"required":true,"content":{"application/octet-stream":{}}}}}}}`),
		[]byte(`{"paths":{"/agents/{id}/r/{rid}":{"post":{"operationId":"act","parameters":[{"name":"id","in":"path","required":true},{"name":"rid","in":"path","required":true},{"name":"action","in":"query","required":true,"schema":{"type":"string","enum":["test"]}},{"name":"If-None-Match","in":"header"}],"requestBody":{"content":{"application/json":{"schema":{"$ref":"#/components/schemas/E"}}}}}}},"components":{"schemas":{"E":{"type":"object","additionalProperties":false,"required":["id","name"],"properties":{"id":{"type":"string","readOnly":true},"name":{"type":"string"},"inner":{"type":"object","required":["at"],"properties":{"at":{"type":"string","readOnly":true}}}}}}}}`),
	}
	var doc struct {
		Paths      map[string]map[string]map[string]any `json:"paths"`
		Components struct {
			Schemas map[string]any `json:"schemas"`
		} `json:"components"`
	}
	if err := json.Unmarshal(api.OpenAPI, &doc); err != nil {
		tb.Fatal(err)
	}
	kinds := map[string]func(path string, op map[string]any) bool{
		"json":      func(_ string, op map[string]any) bool { return bodyType(op) == "application/json" },
		"multipart": func(_ string, op map[string]any) bool { return bodyType(op) == "multipart/form-data" },
		"raw":       func(_ string, op map[string]any) bool { return bodyType(op) == "application/octet-stream" },
		"zip":       func(_ string, op map[string]any) bool { return bodyType(op) == "application/zip" },
		"header":    func(_ string, op map[string]any) bool { return paramIn(op, "header") },
		"cookie":    func(_ string, op map[string]any) bool { return paramIn(op, "cookie") },
		"env": func(path string, _ map[string]any) bool {
			return strings.HasPrefix(path, openapi.EnvironmentPathPrefix+"/")
		},
		"public": func(_ string, op map[string]any) bool { s, ok := op["security"].([]any); return ok && len(s) == 0 },
	}
	paths := make([]string, 0, len(doc.Paths))
	for p := range doc.Paths {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, kind := range []string{"json", "multipart", "raw", "zip", "header", "cookie", "env", "public"} {
		for _, path := range paths {
			method, op := firstMatch(doc.Paths[path], func(op map[string]any) bool { return kinds[kind](path, op) })
			if op == nil {
				continue
			}
			comps := map[string]any{}
			collectComponents(op, doc.Components.Schemas, comps)
			mini, err := json.Marshal(map[string]any{
				"paths":      map[string]any{path: map[string]any{method: op}},
				"components": map[string]any{"schemas": comps},
			})
			if err != nil {
				tb.Fatal(err)
			}
			seeds = append(seeds, mini)
			break
		}
	}
	if len(seeds) < 12 {
		tb.Fatalf("only %d seeds: the vendored document lost a kind of operation", len(seeds))
	}
	return seeds
}

func firstMatch(item map[string]map[string]any, match func(map[string]any) bool) (method string, op map[string]any) {
	for _, m := range []string{"get", "post", "put", "patch", "delete"} {
		if o, ok := item[m]; ok && match(o) {
			return m, o
		}
	}
	return "", nil
}

func bodyType(op map[string]any) string {
	body, _ := op["requestBody"].(map[string]any)
	content, _ := body["content"].(map[string]any)
	for ct := range content {
		return ct
	}
	return ""
}

func paramIn(op map[string]any, in string) bool {
	params, _ := op["parameters"].([]any)
	for _, p := range params {
		if m, _ := p.(map[string]any); m["in"] == in {
			return true
		}
	}
	return false
}

// collectComponents copies into out every component v references, transitively.
func collectComponents(v any, components, out map[string]any) {
	walk(v, "", func(key string, x any) {
		ref, ok := x.(string)
		name, isComponent := strings.CutPrefix(ref, "#/components/schemas/")
		if !ok || key != "$ref" || !isComponent {
			return
		}
		if _, done := out[name]; done {
			return
		}
		out[name] = components[name]
		collectComponents(components[name], components, out)
	})
}
