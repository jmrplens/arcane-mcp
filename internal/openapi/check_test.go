// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package openapi_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"

	"github.com/jmrplens/arcane-mcp/v3/internal/openapi"
)

func decodeJSON(tb testing.TB, s string) any {
	tb.Helper()
	var v any
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		tb.Fatalf("decode %s: %v", s, err)
	}
	return v
}

// checkCases are schema, value and the violations Check must report, as
// "pointer expected got" lines. ok cases have none.
var checkCases = []struct {
	name, schema, value string
	want                []string
}{
	{"type ok", `{"type": "object", "properties": {"a": {"type": ["string", "null"]}}}`, `{"a": null}`, nil},
	{"wrong type", `{"type": "object", "properties": {"a": {"type": "string"}}}`, `{"a": 1}`, []string{"/a string integer"}},
	{"number admits integers", `{"type": "object", "properties": {"a": {"type": "number"}}}`, `{"a": 3}`, nil},
	{"integer refuses fractions", `{"type": "object", "properties": {"a": {"type": "integer"}}}`, `{"a": 1.5}`, []string{"/a integer number"}},
	{"integer admits 2.0", `{"type": "object", "properties": {"a": {"type": "integer"}}}`, `{"a": 2.0}`, nil},
	{
		"nested array", `{"type": "object", "properties": {"items": {"type": "array", "items": {"type": "object", "properties": {"id": {"type": "string"}}}}}}`,
		`{"items": [{"id": "x"}, {"id": 2}, "z"]}`,
		[]string{"/items/1/id string integer", "/items/2 object string"},
	},
	{"ref", `{"type": "object", "properties": {"t": {"$ref": "#/$defs/T"}}, "$defs": {"T": {"type": "boolean"}}}`, `{"t": "no"}`, []string{"/t boolean string"}},
	{"unknown ref says nothing", `{"type": "object", "properties": {"t": {"$ref": "#/$defs/Missing"}}}`, `{"t": 1}`, nil},
	{"root ref", `{"type": "object", "properties": {"self": {"$ref": "#"}}}`, `{"self": {"self": 1}}`, []string{"/self/self object integer"}},
	{"required", `{"type": "object", "required": ["id"]}`, `{}`, []string{"/id required id missing"}},
	{"enum", `{"type": "object", "properties": {"k": {"enum": ["a", "b"]}}}`, `{"k": "c"}`, []string{"/k one of the enum values string"}},
	{"enum member", `{"type": "object", "properties": {"k": {"enum": ["a", "b"]}}}`, `{"k": "b"}`, nil},
	{"enum member number", `{"type": "object", "properties": {"k": {"enum": [1, 2.5]}}}`, `{"k": 2.5}`, nil},
	{"integer past int64", `{"type": "object", "properties": {"a": {"type": "integer"}}}`, `{"a": 1e20}`, nil},
	{"true schema", `{"type": "object", "properties": {"p": {"type": "array", "items": true}}}`, `{"p": [1, "a", null]}`, nil},
	{"prefixItems without items", `{"type": "object", "properties": {"p": {"type": "array", "prefixItems": [{"type": "string"}]}}}`, `{"p": ["a", 1, true]}`, nil},
	{"unknown ref outside $defs says nothing", `{"type": "object", "properties": {"t": {"$ref": "#/components/schemas/T"}}}`, `{"t": 1}`, nil},
	{"const", `{"type": "object", "properties": {"k": {"const": 1}}}`, `{"k": 2}`, []string{"/k the const value integer"}},
	{"const met", `{"type": "object", "properties": {"k": {"const": {"a": [1]}}}}`, `{"k": {"a": [1]}}`, nil},
	{"number admits fractions", `{"type": "object", "properties": {"a": {"type": "number"}}}`, `{"a": 1.5}`, nil},
	{
		"violations at one pointer keep their order", `{"type": "object", "properties": {"t": {"$ref": "#/$defs/T", "type": "string"}}, "$defs": {"T": {"type": "boolean"}}}`,
		`{"t": 1}`,
		[]string{"/t boolean integer", "/t string integer"},
	},
	{"violations sorted by pointer", `{"type": "object", "required": ["z"], "properties": {"a": {"type": "string"}}}`, `{"a": 1}`, []string{"/a string integer", "/z required z missing"}},
	{"anyOf", `{"type": "object", "properties": {"k": {"anyOf": [{"type": "string"}, {"type": "integer"}]}}}`, `{"k": true}`, []string{"/k anyOf boolean"}},
	{"oneOf as anyOf", `{"type": "object", "properties": {"k": {"oneOf": [{"type": "number"}, {"type": "integer"}]}}}`, `{"k": 1}`, nil},
	{"allOf", `{"type": "object", "allOf": [{"properties": {"a": {"type": "string"}}}, {"properties": {"b": {"type": "string"}}}]}`, `{"a": 1, "b": 2}`, []string{"/a string integer", "/b string integer"}},
	{"additionalProperties schema", `{"type": "object", "properties": {"a": {}}, "additionalProperties": {"type": "integer"}}`, `{"a": "x", "b": "y"}`, []string{"/b integer string"}},
	{"false schema", `{"type": "object", "additionalProperties": false}`, `{"b": 1}`, []string{"/b nothing (false schema) integer"}},
	{"prefixItems", `{"type": "object", "properties": {"p": {"type": "array", "prefixItems": [{"type": "string"}], "items": {"type": "integer"}}}}`, `{"p": ["a", "b"]}`, []string{"/p/1 integer string"}},
	{"pointer escaping", `{"type": "object", "additionalProperties": {"type": "string"}}`, `{"a/b~c": 1}`, []string{"/a~1b~0c string integer"}},
}

func violationLines(vs []openapi.Violation) []string {
	var out []string
	for _, v := range vs {
		out = append(out, v.Pointer+" "+v.Expected+" "+v.Got)
	}
	return out
}

func TestCheck_Cases(t *testing.T) {
	for _, tc := range checkCases {
		t.Run(tc.name, func(t *testing.T) {
			schema, _ := decodeJSON(t, tc.schema).(map[string]any)
			got := violationLines(openapi.Check(schema, decodeJSON(t, tc.value)))
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

// TestCheck_AgreesWithJSONSchemaGo: on every case, Check finds a violation
// exactly when google/jsonschema-go (the SDK's validator) does.
func TestCheck_AgreesWithJSONSchemaGo(t *testing.T) {
	for _, tc := range checkCases {
		if strings.Contains(tc.name, "oneOf") || strings.Contains(tc.name, "unknown ref") {
			continue // deliberate departures: oneOf is read as anyOf; an unknown $ref does not resolve there
		}
		t.Run(tc.name, func(t *testing.T) {
			var sch jsonschema.Schema
			if err := json.Unmarshal([]byte(tc.schema), &sch); err != nil {
				t.Fatal(err)
			}
			resolved, err := sch.Resolve(nil)
			if err != nil {
				t.Fatalf("Resolve: %v", err)
			}
			theirs := resolved.Validate(decodeJSON(t, tc.value)) == nil
			schema, _ := decodeJSON(t, tc.schema).(map[string]any)
			ours := len(openapi.Check(schema, decodeJSON(t, tc.value))) == 0
			if theirs != ours {
				t.Fatalf("jsonschema-go valid=%v, Check valid=%v", theirs, ours)
			}
		})
	}
}

// TestConform_NullsTheMisfitsOfACopy: the misfit parts become null, the
// rest is kept, the input is not modified, and the result fits.
func TestConform_NullsTheMisfitsOfACopy(t *testing.T) {
	schema, _ := decodeJSON(t, `{"type": "object", "properties": {
		"name": {"type": ["string", "null"]},
		"items": {"type": ["array", "null"], "items": {"type": ["object", "null"], "properties": {"n": {"type": ["integer", "null"]}}}}}}`).(map[string]any)
	in := map[string]any{"name": 7, "items": []any{map[string]any{"n": "x"}, map[string]any{"n": 2}}, "extra": []string{"kept"}}
	fixed, violations := openapi.Conform(schema, in)
	if want := []string{"/items/0/n integer|null string", "/name string|null integer"}; !reflect.DeepEqual(violationLines(violations), want) {
		t.Fatalf("violations %q, want %q", violationLines(violations), want)
	}
	got, err := json.Marshal(fixed)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != `{"extra":["kept"],"items":[{"n":null},{"n":2}],"name":null}` {
		t.Fatalf("fixed %s", got)
	}
	if after, _ := json.Marshal(in); string(after) != `{"extra":["kept"],"items":[{"n":"x"},{"n":2}],"name":7}` { //nolint:errchkjson // a test value that encodes
		t.Fatalf("Conform modified its input: %s", after)
	}
	if v := openapi.Check(schema, fixed); len(v) != 0 {
		t.Fatalf("the conformed value still violates: %v", v)
	}
	if root, v := openapi.Conform(schema, "not an object"); len(root) != 0 || len(v) != 1 {
		t.Fatalf("a non-object root: %v %v", root, v)
	}
	if root, _ := openapi.Conform(map[string]any{"type": "object"}, func() {}); len(root) != 0 {
		t.Fatalf("an unencodable value: %v", root)
	}
}

func TestViolation_String(t *testing.T) {
	if s := (openapi.Violation{Expected: "object", Got: "string"}).String(); s != "/: expected object, got string" {
		t.Errorf("root: %q", s)
	}
	if s := (openapi.Violation{Pointer: "/a", Expected: "x", Got: "y"}).String(); s != "/a: expected x, got y" {
		t.Errorf("%q", s)
	}
}

// TestCheck_DeepSchemaStops: a reference chain longer than the depth bound
// ends the walk instead of recursing.
func TestCheck_DeepSchemaStops(t *testing.T) {
	schema := map[string]any{"$ref": "#/$defs/A", "$defs": map[string]any{"A": map[string]any{"$ref": "#/$defs/A"}}}
	if v := openapi.Check(schema, map[string]any{}); len(v) != 0 {
		t.Fatalf("%v", v)
	}
}

// checkDepth is check.go's maxCheckDepth: the walk judges a node at this
// depth and stops below it.
const checkDepth = 64

// nested wraps leaf in levels object properties "a" (or array items), and
// value likewise; the leaf sits at depth levels.
func nested(levels int, array bool, leaf map[string]any, leafValue any) (schema map[string]any, value any) {
	schema, value = leaf, leafValue
	for range levels {
		if array {
			schema = map[string]any{"type": "array", "items": schema}
			value = []any{value}
		} else {
			schema = map[string]any{"type": "object", "properties": map[string]any{"a": schema}}
			value = map[string]any{"a": value}
		}
	}
	return schema, value
}

// TestCheck_DepthBound: a violation at the bound is reported, one below it
// is not, through properties and items alike.
func TestCheck_DepthBound(t *testing.T) {
	leaf := map[string]any{"type": "string"}
	for _, array := range []bool{false, true} {
		at, value := nested(checkDepth, array, leaf, 1)
		got := openapi.Check(at, value)
		want := strings.Repeat("/a", checkDepth)
		if array {
			want = strings.Repeat("/0", checkDepth)
		}
		if len(got) != 1 || got[0].Pointer != want {
			t.Errorf("array %v: at the bound got %v, want one at %s", array, got, want)
		}
		past, value := nested(checkDepth+1, array, leaf, 1)
		if got = openapi.Check(past, value); len(got) != 0 {
			t.Errorf("array %v: past the bound got %v", array, got)
		}
	}
}

// TestCheck_DepthBound_ThroughBranches: each anyOf and allOf branch is a
// level of its own, so a value nested through them is judged to the same
// bound and not past it.
func TestCheck_DepthBound_ThroughBranches(t *testing.T) {
	for _, k := range []string{"anyOf", "allOf"} {
		// N = {k: [{type object, properties {a: N}}]}: three levels per
		// nesting (the branch, the property, the reference).
		schema := map[string]any{
			"$ref": "#/$defs/N",
			"$defs": map[string]any{"N": map[string]any{k: []any{map[string]any{
				"type": "object", "properties": map[string]any{"a": map[string]any{"$ref": "#/$defs/N"}},
			}}}},
		}
		var value any = map[string]any{"a": 1} // 1 is not an object: a violation at the bottom
		for range checkDepth / 3 {
			value = map[string]any{"a": value}
		}
		if got := openapi.Check(schema, value); len(got) != 0 {
			t.Errorf("%s: a violation past the bound was reported: %v", k, got)
		}
		shallow := map[string]any{"a": map[string]any{"a": 1}}
		if got := openapi.Check(schema, shallow); len(got) != 1 {
			t.Errorf("%s: a violation within the bound: %v", k, got)
		}
	}
}

// TestCheck_MalformedSubschemaSaysNothing: a subschema that is neither an
// object nor a boolean (which jsonschema-go would refuse to load) constrains
// nothing, and Conform keeps the value under it.
func TestCheck_MalformedSubschemaSaysNothing(t *testing.T) {
	schema := map[string]any{"type": "object", "properties": map[string]any{"a": "string"}}
	value := map[string]any{"a": 1.0}
	if v := openapi.Check(schema, value); len(v) != 0 {
		t.Fatalf("Check = %v", v)
	}
	fixed, v := openapi.Conform(schema, value)
	if len(v) != 0 || fixed["a"] == nil {
		t.Fatalf("Conform = %v, %v", fixed, v)
	}
}

func TestValueAt(t *testing.T) {
	v := decodeJSON(t, `{"a/b": [1, {"c~d": "x"}]}`)
	for ptr, want := range map[string]any{"/a~1b/1/c~0d": "x", "/a~1b/0": 1.0} {
		if got, ok := openapi.ValueAt(v, ptr); !ok || got != want {
			t.Errorf("ValueAt(%q) = %v, %v; want %v", ptr, got, ok, want)
		}
	}
	if got, ok := openapi.ValueAt(v, ""); !ok || !reflect.DeepEqual(got, v) {
		t.Error(`ValueAt("") is not the value itself`)
	}
	for _, ptr := range []string{"a", "/missing", "/a~1b/9", "/a~1b/2", "/a~1b/-1", "/a~1b/x", "/a~1b/0/deeper"} {
		if _, ok := openapi.ValueAt(v, ptr); ok {
			t.Errorf("ValueAt(%q) found something", ptr)
		}
	}
}
