// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package openapi_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"

	"github.com/jmrplens/arcane-mcp/v3/internal/openapi"
)

// responseDoc is a one-operation document whose 200 response has the given
// content (JSON, keyed by media type), with a few components to refer to.
func responseDoc(t *testing.T, responses string) *openapi.Operation {
	t.Helper()
	doc := fmt.Sprintf(`{
	  "openapi": "3.1.0",
	  "paths": {"/things": {"get": {"operationId": "get-things", "responses": %s}}},
	  "components": {"schemas": {
	    "Thing": {"type": "object", "additionalProperties": false, "required": ["id"],
	      "properties": {"$schema": {"type": "string"}, "id": {"type": "string", "format": "uuid"},
	        "kind": {"type": "string", "enum": ["a", "b"]}, "size": {"type": "integer", "minimum": 0},
	        "child": {"$ref": "#/components/schemas/Thing"}}},
	    "Page": {"type": "object", "properties": {"totalItems": {"type": "integer"}}}
	  }}
	}`, responses)
	s, err := openapi.Parse([]byte(doc))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	op, ok := s.Operation("get-things")
	if !ok {
		t.Fatal("operation missing")
	}
	return op
}

func json200(schema string) string {
	return `{"200": {"description": "ok", "content": {"application/json": {"schema": ` + schema + `}}}}`
}

func props(t *testing.T, schema map[string]any) map[string]any {
	t.Helper()
	if schema == nil {
		t.Fatal("no output schema")
	}
	if schema["type"] != "object" {
		t.Fatalf("root type %v, want exactly \"object\"", schema["type"])
	}
	p, _ := schema["properties"].(map[string]any)
	return p
}

func names(m map[string]any) string {
	return strings.Join(slices.Sorted(maps.Keys(m)), ",")
}

// at is the object under key in m, failing t when there is none.
func at(t *testing.T, m map[string]any, key string) map[string]any {
	t.Helper()
	sub, ok := m[key].(map[string]any)
	if !ok {
		t.Fatalf("no object under %q in %v", key, m)
	}
	return sub
}

// TestOutputSchema_ShapesWhatUnwrapReturns covers every shape
// toolutil.Unwrap produces from a response body.
func TestOutputSchema_ShapesWhatUnwrapReturns(t *testing.T) {
	for _, tc := range []struct {
		name, schema, want string
	}{
		{"envelope with an object", `{"type": "object", "properties": {"success": {"type": "boolean"}, "data": {"$ref": "#/components/schemas/Thing"}}}`, "child,id,kind,size"},
		{"envelope with a list, pagination and other members", `{"type": "object", "properties": {"success": {"type": "boolean"},
			"data": {"type": ["array", "null"], "items": {"$ref": "#/components/schemas/Thing"}},
			"pagination": {"$ref": "#/components/schemas/Page"}, "failedEnvironments": {"type": "array"}}}`, "failedEnvironments,items,pagination"},
		{"envelope with a scalar", `{"type": "object", "properties": {"success": {"type": "boolean"}, "data": {"type": "integer"}}}`, "value"},
		{"envelope without data", `{"type": "object", "properties": {"success": {"type": "boolean"}, "message": {"type": "string"}}}`, "message"},
		{"envelope with untyped data", `{"type": "object", "properties": {"success": {"type": "boolean"}, "data": {"description": "anything"}}}`, ""},
		{"plain object", `{"$ref": "#/components/schemas/Thing"}`, "child,id,kind,size"},
		{"plain object without properties (a map)", `{"type": "object", "additionalProperties": {"type": "string"}}`, ""},
		{"plain array", `{"type": ["array", "null"], "items": {"type": "string"}}`, "items"},
		{"plain string", `{"type": "string"}`, "value"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := props(t, responseDoc(t, json200(tc.schema)).OutputSchema())
			if n := names(got); n != tc.want {
				t.Fatalf("properties %q, want %q", n, tc.want)
			}
		})
	}
}

// TestOutputSchema_None: no JSON success response, an event stream, or a
// body of unknown shape declare nothing.
func TestOutputSchema_None(t *testing.T) {
	for name, responses := range map[string]string{
		"download":     `{"200": {"description": "file", "content": {"application/octet-stream": {}}}}`,
		"no content":   `{"204": {"description": "none"}}`,
		"event stream": `{"200": {"description": "s", "content": {"text/event-stream": {"schema": {"type": "string"}}, "application/json": {"schema": {"type": "object"}}}}}`,
		"unknown body": json200(`{}`),
	} {
		t.Run(name, func(t *testing.T) {
			if s := responseDoc(t, responses).OutputSchema(); s != nil {
				t.Fatalf("got %v, want none", s)
			}
		})
	}
}

// TestOutputSchema_Relaxed: every type admits null, nothing is required,
// objects are open and value constraints are gone, in $defs too; the
// references still resolve.
func TestOutputSchema_Relaxed(t *testing.T) {
	s := responseDoc(t, json200(`{"type": "object", "properties": {"success": {"type": "boolean"}, "data": {"$ref": "#/components/schemas/Thing"},
		"mode": {"oneOf": [{"type": "string"}, {"type": "integer"}]}}}`)).OutputSchema()
	raw, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	for _, gone := range []string{`"required"`, `"enum"`, `"format"`, `"minimum"`, `"additionalProperties":false`, `"oneOf"`, `"$schema"`} {
		if strings.Contains(string(raw), gone) {
			t.Errorf("schema keeps %s: %s", gone, raw)
		}
	}
	p := props(t, s)
	if got := fmt.Sprint(at(t, p, "id")["type"]); got != "[string null]" {
		t.Errorf("id type %s, want [string null]", got)
	}
	if branches, _ := at(t, p, "mode")["anyOf"].([]any); len(branches) != 3 {
		t.Errorf("mode anyOf %v, want the two branches and null", branches)
	}
	thing := at(t, at(t, s, "$defs"), "Thing")
	if fmt.Sprint(thing["type"]) != "[object null]" {
		t.Errorf("$defs Thing type %v", thing["type"])
	}
	if v := openapi.Check(s, map[string]any{"id": nil, "child": map[string]any{"child": nil, "extra": 1}, "kind": "c"}); len(v) != 0 {
		t.Errorf("a null, an extra field and an unknown enum value are violations: %v", v)
	}
}

// TestOutputSchema_RelaxedTypesAndMaps: a type list gains null once (a
// list that has it is kept), and an additionalProperties schema (a map's
// values) is relaxed, not dropped like additionalProperties false.
func TestOutputSchema_RelaxedTypesAndMaps(t *testing.T) {
	s := responseDoc(t, json200(`{"type": "object", "properties": {
		"either": {"type": ["string", "integer"]},
		"maybe": {"type": ["string", "null"]},
		"labels": {"type": "object", "additionalProperties": {"type": "string"}}}}`)).OutputSchema()
	p := props(t, s)
	for name, want := range map[string]string{"either": "[string integer null]", "maybe": "[string null]"} {
		if got := fmt.Sprint(at(t, p, name)["type"]); got != want {
			t.Errorf("%s type %s, want %s", name, got, want)
		}
	}
	values := at(t, at(t, p, "labels"), "additionalProperties")
	if got := fmt.Sprint(values["type"]); got != "[string null]" {
		t.Errorf("labels additionalProperties type %s, want [string null]", got)
	}
}

// TestOutputSchema_EmptyComposites: an empty prefixItems or allOf stays
// empty, and an empty anyOf gains only the null branch.
func TestOutputSchema_EmptyComposites(t *testing.T) {
	p := props(t, responseDoc(t, json200(`{"type": "object", "properties": {
		"tuple": {"type": "array", "prefixItems": []},
		"every": {"allOf": []},
		"some": {"anyOf": []}}}`)).OutputSchema())
	for _, tc := range []struct{ prop, key, want string }{
		{"tuple", "prefixItems", "[]"},
		{"every", "allOf", "[]"},
		{"some", "anyOf", `[{"type":"null"}]`},
	} {
		t.Run(tc.prop, func(t *testing.T) {
			raw, err := json.Marshal(at(t, p, tc.prop)[tc.key])
			if err != nil {
				t.Fatal(err)
			}
			if string(raw) != tc.want {
				t.Fatalf("%s %s = %s, want %s", tc.prop, tc.key, raw, tc.want)
			}
		})
	}
}

// TestOutputSchema_NoDefsWithoutReferences: a schema that refers to no
// component carries no $defs, not an empty one.
func TestOutputSchema_NoDefsWithoutReferences(t *testing.T) {
	s := responseDoc(t, json200(`{"type": "object", "properties": {"name": {"type": "string"}}}`)).OutputSchema()
	if defs, has := s["$defs"]; has {
		t.Fatalf("$defs = %v, want none", defs)
	}
	withRef := responseDoc(t, json200(`{"$ref": "#/components/schemas/Thing"}`)).OutputSchema()
	if _, has := withRef["$defs"]; !has {
		t.Fatal("a schema with a reference lost its $defs")
	}
}

// TestOutputSchema_EnvelopeMemberBesideData: when data's object and the
// envelope both have a member, Unwrap keeps data's, except pagination,
// which is the envelope's.
func TestOutputSchema_EnvelopeMemberBesideData(t *testing.T) {
	s := responseDoc(t, json200(`{"type": "object", "properties": {"success": {"type": "boolean"},
		"data": {"type": "object", "properties": {"note": {"type": "string"}, "pagination": {"type": "string"}}},
		"note": {"type": "integer"}, "pagination": {"$ref": "#/components/schemas/Page"}}}`)).OutputSchema()
	p := props(t, s)
	if got := fmt.Sprint(at(t, p, "note")["type"]); got != "[string null]" {
		t.Errorf("note type %s, want data's [string null]", got)
	}
	if ref, _ := at(t, p, "pagination")["$ref"].(string); !strings.HasSuffix(ref, "/Page") {
		t.Errorf("pagination = %v, want the envelope's Page", p["pagination"])
	}
}

// TestOutputSchema_SeveralSuccessCodes: two 2xx JSON responses give an
// anyOf of both shapes under an object root.
func TestOutputSchema_SeveralSuccessCodes(t *testing.T) {
	s := responseDoc(t, `{"200": {"description": "a", "content": {"application/json": {"schema": {"type": "string"}}}},
		"202": {"description": "b", "content": {"application/json": {"schema": {"type": "integer"}}}}}`).OutputSchema()
	if s["type"] != "object" {
		t.Fatalf("root %v", s["type"])
	}
	branches, _ := s["anyOf"].([]any)
	if len(branches) != 2 {
		t.Fatalf("anyOf %v, want two branches", s["anyOf"])
	}
	// In the order of the status codes, whatever order the document's
	// responses map decodes in: the 200's string, then the 202's integer.
	for i, want := range []string{"[string null]", "[integer null]"} {
		branch, _ := branches[i].(map[string]any)
		if got := fmt.Sprint(at(t, at(t, branch, "properties"), "value")["type"]); got != want {
			t.Errorf("branch %d value type %s, want %s", i, got, want)
		}
	}
	if v := openapi.Check(s, map[string]any{"value": "x"}); len(v) != 0 {
		t.Errorf("a 200 value: %v", v)
	}
	if v := openapi.Check(s, map[string]any{"value": true}); len(v) == 0 {
		t.Error("a boolean value fits neither response")
	}
}

// TestOutputSchema_VendoredDocument: every derived output schema has an
// object root, resolves with google/jsonschema-go (the SDK's library), and
// accepts an empty object; OutputSchema hands out copies.
func TestOutputSchema_VendoredDocument(t *testing.T) {
	s := mustSpec(t)
	with := 0
	for _, op := range s.Operations() {
		out := op.OutputSchema()
		if out == nil {
			continue
		}
		with++
		if out["type"] != "object" {
			t.Errorf("%s: root type %v", op.ID, out["type"])
		}
		raw, err := json.Marshal(out)
		if err != nil {
			t.Fatalf("%s: %v", op.ID, err)
		}
		var sch jsonschema.Schema
		if err = json.Unmarshal(raw, &sch); err != nil {
			t.Fatalf("%s: unmarshal: %v", op.ID, err)
		}
		if _, err = sch.Resolve(nil); err != nil {
			t.Fatalf("%s: Resolve: %v", op.ID, err)
		}
		if v := openapi.Check(out, map[string]any{}); len(v) != 0 {
			t.Errorf("%s: an empty object violates: %v", op.ID, v)
		}
		out["type"] = "changed"
		if op.OutputSchema()["type"] != "object" {
			t.Fatalf("%s: OutputSchema hands out its own map", op.ID)
		}
	}
	if with < 350 {
		t.Errorf("only %d operations have an output schema", with)
	}
}
