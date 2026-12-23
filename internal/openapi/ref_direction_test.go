// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package openapi_test

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/openapi"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/jsontree"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// refDirectionDoc marks whole components readOnly (Ro*) or writeOnly
// (Wo*) at their root, and reaches them through $ref, chains of $ref and
// allOf: as a whole request body, a parameter, a nested property, a
// response wrapped as items or value, and an envelope's members. Each
// component is also used where its keyword means nothing (an array's
// items) or in the other direction, so its shared definition must keep the
// keyword. Holder's and Inner's properties carry the keyword the way Huma
// writes it (beside the $ref: stamped, hidden) and the ways it does not
// (only through the $ref target, an allOf branch or an anyOf branch), as
// do in-form's form fields. WeirdRef and WeirdOwn each have a field named
// "properties", and WeirdMaps an entry of that name in every other keyword
// that maps names to schemas.
const refDirectionDoc = `{
  "openapi": "3.1.0",
  "paths": {
    "/in/whole": {"post": {"operationId": "in-whole", "requestBody": {"required": true, "content": {"application/json": {"schema": {"$ref": "#/components/schemas/RoList"}}}}}},
    "/in/alias": {"post": {"operationId": "in-alias", "requestBody": {"content": {"application/json": {"schema": {"$ref": "#/components/schemas/RoAlias"}}}}}},
    "/in/allof": {"post": {"operationId": "in-allof", "requestBody": {"content": {"application/json": {"schema": {"allOf": [true, {"type": "string", "readOnly": true}]}}}}}},
    "/in/allofref": {"post": {"operationId": "in-allofref", "requestBody": {"content": {"application/json": {"schema": {"allOf": [{"$ref": "#/components/schemas/RoString"}, {"minLength": 1}]}}}}}},
    "/in/anyof": {"post": {"operationId": "in-anyof", "requestBody": {"content": {"application/json": {"schema": {"anyOf": [{"$ref": "#/components/schemas/RoString"}, {"type": "null"}]}}}}}},
    "/in/cycle": {"post": {"operationId": "in-cycle", "requestBody": {"content": {"application/json": {"schema": {"$ref": "#/components/schemas/RoCycle"}}}}}},
    "/in/param": {"get": {"operationId": "in-param", "parameters": [
      {"name": "q", "in": "query", "required": true, "schema": {"$ref": "#/components/schemas/RoString"}},
      {"name": "d", "in": "query", "schema": {"$ref": "#/components/schemas/RoString", "description": "Beside the reference."}},
      {"name": "m", "in": "query", "schema": {"$ref": "#/components/schemas/RoString", "minLength": 1}},
      {"name": "o", "in": "query", "schema": {"$ref": "#/components/schemas/RoObject", "description": "Filter."}},
      {"name": "c", "in": "query", "schema": {"$ref": "#/components/schemas/RoComposed"}},
      {"name": "p", "in": "query", "schema": {"$ref": "#/components/schemas/PlainComposed"}},
      {"name": "w", "in": "query", "schema": {"$ref": "#/components/schemas/Writable"}}]}},
    "/in/nested": {"post": {"operationId": "in-nested", "requestBody": {"required": true, "content": {"application/json": {"schema": {"$ref": "#/components/schemas/Holder"}}}},
      "responses": {"200": {"content": {"application/json": {"schema": {"$ref": "#/components/schemas/RoList"}}}}}}},
    "/in/secret": {"post": {"operationId": "in-secret", "requestBody": {"content": {"application/json": {"schema": {"$ref": "#/components/schemas/WoList"}}}}}},
    "/in/form": {"post": {"operationId": "in-form", "requestBody": {"content": {"multipart/form-data": {"schema": {"type": "object", "required": ["f", "g", "s"], "properties": {
      "f": {"$ref": "#/components/schemas/RoString"},
      "g": {"$ref": "#/components/schemas/RoComposed"},
      "s": {"$ref": "#/components/schemas/RoString", "readOnly": true}}}}}}}},
    "/out/list": {"get": {"operationId": "out-list", "responses": {"200": {"content": {"application/json": {"schema": {"$ref": "#/components/schemas/WoList"}}}}}}},
    "/out/scalar": {"get": {"operationId": "out-scalar", "responses": {"200": {"content": {"application/json": {"schema": {"$ref": "#/components/schemas/WoAlias"}}}}}}},
    "/out/envelope": {"get": {"operationId": "out-envelope", "responses": {"200": {"content": {"application/json": {"schema": {"type": "object", "properties": {
      "success": {"type": "boolean"},
      "data": {"$ref": "#/components/schemas/WoList"},
      "token": {"$ref": "#/components/schemas/WoInt"},
      "hidden": {"$ref": "#/components/schemas/WoInt", "writeOnly": true},
      "note": {"type": "string"}}}}}}}}},
    "/out/nested": {"get": {"operationId": "out-nested", "responses": {"200": {"content": {"application/json": {"schema": {"$ref": "#/components/schemas/Holder"}}}}}}}
  },
  "components": {
    "schemas": {
      "RoList": {"type": "array", "readOnly": true, "items": {"type": "string"}},
      "RoAlias": {"$ref": "#/components/schemas/RoList"},
      "RoString": {"type": "string", "readOnly": true, "description": "Server-owned."},
      "RoObject": {"type": "object", "readOnly": true, "properties": {"at": {"type": "string"}}},
      "RoCycle": {"type": "string", "readOnly": true, "allOf": [{"$ref": "#/components/schemas/RoCycle"}]},
      "RoWo": {"type": "string", "readOnly": true, "writeOnly": true},
      "RoComposed": {"description": "Composed.", "allOf": [{"type": "string"}, {"$ref": "#/components/schemas/RoString"}]},
      "PlainComposed": {"allOf": [{"type": "string"}, {"$ref": "#/components/schemas/Writable"}]},
      "Writable": {"type": "string", "description": "Writable."},
      "WoList": {"type": "array", "writeOnly": true, "items": {"type": "string"}},
      "WoInt": {"type": "integer", "writeOnly": true},
      "WoAlias": {"$ref": "#/components/schemas/WoInt"},
      "Holder": {
        "type": "object",
        "required": ["name", "owned", "composed", "aliased", "inner", "secret", "stamped", "nullable"],
        "properties": {
          "name": {"type": "string"},
          "owned": {"$ref": "#/components/schemas/RoObject"},
          "composed": {"allOf": [{"$ref": "#/components/schemas/RoString"}]},
          "aliased": {"$ref": "#/components/schemas/RoAlias"},
          "nullable": {"anyOf": [{"$ref": "#/components/schemas/RoString"}, {"type": "null"}]},
          "stamped": {"$ref": "#/components/schemas/RoObject", "readOnly": true},
          "inner": {"$ref": "#/components/schemas/Inner"},
          "list": {"type": "array", "items": {"$ref": "#/components/schemas/RoString"}},
          "secret": {"$ref": "#/components/schemas/WoInt"},
          "sealed": {"allOf": [{"$ref": "#/components/schemas/WoAlias"}]},
          "hidden": {"$ref": "#/components/schemas/WoInt", "writeOnly": true},
          "weirdRef": {"$ref": "#/components/schemas/WeirdRef"},
          "weirdOwn": {"$ref": "#/components/schemas/WeirdOwn"},
          "weirdMaps": {"$ref": "#/components/schemas/WeirdMaps"}
        }
      },
      "Inner": {
        "type": "object",
        "required": ["owned", "label", "secret", "stamped"],
        "properties": {
          "owned": {"$ref": "#/components/schemas/RoObject"},
          "stamped": {"$ref": "#/components/schemas/RoObject", "readOnly": true},
          "label": {"type": "string"},
          "secret": {"$ref": "#/components/schemas/WoList"},
          "hidden": {"$ref": "#/components/schemas/WoList", "writeOnly": true}
        }
      },
      "WeirdRef": {"type": "object", "properties": {"properties": {"type": "object", "additionalProperties": {"$ref": "#/components/schemas/RoWo"}}}},
      "WeirdOwn": {"type": "object", "properties": {"properties": {"type": "object", "additionalProperties": {"type": "string", "readOnly": true, "writeOnly": true}}}},
      "WeirdMaps": {
        "type": "object",
        "patternProperties": {"properties": {"additionalProperties": {"type": "string", "readOnly": true, "writeOnly": true}}},
        "$defs": {"properties": {"additionalProperties": {"type": "string", "readOnly": true, "writeOnly": true}}},
        "definitions": {"properties": {"additionalProperties": {"type": "string", "readOnly": true, "writeOnly": true}}},
        "dependentSchemas": {"properties": {"additionalProperties": {"type": "string", "readOnly": true, "writeOnly": true}}}
      }
    }
  }
}`

func refDirectionSpec(t *testing.T) *openapi.Spec {
	t.Helper()
	s, err := openapi.Parse([]byte(refDirectionDoc))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	return s
}

// servedMarked reports whether keyword applies to the root that property
// prop of a served schema carries, on its own keys, through its $defs
// references (looked up by name) or in its allOf (markedBy).
func servedMarked(t *testing.T, schema map[string]any, prop, keyword string) bool {
	t.Helper()
	defs, _ := schema["$defs"].(map[string]any)
	return markedBy(keyword, jsontree.Obj(t, schema, "properties", prop), defs, nil)
}

// branchOf is the object at index i of a decoded array, nil when it is none.
func branchOf(arr []any, i int) map[string]any {
	m, _ := arr[i].(map[string]any)
	return m
}

// TestParse_RefRootReadOnly_LeavesNoReadOnlyInput: a component whose root
// is readOnly, reached through $ref, a chain of $ref or allOf, becomes the
// whole body or a parameter. That root names no property, so the input
// property that carries it must not be readOnly in what a client resolves,
// and the component's own definition keeps the keyword for its other uses.
func TestParse_RefRootReadOnly_LeavesNoReadOnlyInput(t *testing.T) {
	s := refDirectionSpec(t)
	tests := []struct {
		id, prop, required string
		want               map[string]any // keys the served property carries
	}{
		{id: "in-whole", prop: "body", required: "[body]", want: map[string]any{"type": "array"}},
		{id: "in-alias", prop: "body", required: "[]", want: map[string]any{"type": "array"}},
		{id: "in-allof", prop: "body", required: "[]"},
		{id: "in-allofref", prop: "body", required: "[]"},
		{id: "in-cycle", prop: "body", required: "[]", want: map[string]any{"type": "string"}},
		{id: "in-param", prop: "q", required: "[q]", want: map[string]any{"type": "string", "description": "Server-owned."}},
		{id: "in-param", prop: "d", required: "[q]", want: map[string]any{"type": "string", "description": "Beside the reference."}},
		{id: "in-param", prop: "m", required: "[q]", want: map[string]any{"minLength": float64(1)}},
		{id: "in-param", prop: "o", required: "[q]", want: map[string]any{"type": "object", "description": "Filter."}},
		{id: "in-param", prop: "c", required: "[q]", want: map[string]any{"description": "Composed."}},
	}
	for _, tt := range tests {
		t.Run(tt.id+"/"+tt.prop, func(t *testing.T) {
			op, _ := s.Operation(tt.id)
			sch := op.InputSchema()
			if b := bindingOf(op, tt.prop); b == nil {
				t.Fatalf("%s not bound", tt.prop)
			}
			if servedMarked(t, sch, tt.prop, "readOnly") {
				t.Errorf("input property %q is readOnly as served: %v (defs %v)", tt.prop, jsontree.Obj(t, sch, "properties", tt.prop), sch["$defs"])
			}
			ps := jsontree.Obj(t, sch, "properties", tt.prop)
			for k, v := range tt.want {
				if ps[k] != v {
					t.Errorf("%s.%s = %v, want %v", tt.prop, k, ps[k], v)
				}
			}
			if got := fmt.Sprint(requiredOf(sch)); got != tt.required {
				t.Errorf("required = %s, want %s", got, tt.required)
			}
		})
	}
}

// TestParse_RefRootReadOnly_InlinedCopy: the copy a readOnly root becomes
// keeps everything else, the array's items, the allOf's other branches
// (boolean ones as they are).
func TestParse_RefRootReadOnly_InlinedCopy(t *testing.T) {
	s := refDirectionSpec(t)
	whole, _ := s.Operation("in-whole")
	if items := jsontree.Obj(t, whole.InputSchema(), "properties", "body", "items"); items["type"] != "string" {
		t.Errorf("in-whole body items = %v, want strings", items)
	}
	allof, _ := s.Operation("in-allof")
	if branches := jsontree.Arr(t, allof.InputSchema(), "properties", "body", "allOf"); len(branches) != 2 || branches[0] != true || branchOf(branches, 1)["type"] != "string" {
		t.Errorf("in-allof allOf = %v, want the boolean branch kept and the string", branches)
	}
	allofref, _ := s.Operation("in-allofref")
	branches := jsontree.Arr(t, allofref.InputSchema(), "properties", "body", "allOf")
	if len(branches) != 2 || branchOf(branches, 1)["minLength"] != float64(1) || branchOf(branches, 0)["type"] != "string" {
		t.Errorf("in-allofref allOf = %v, want the string copy and minLength", branches)
	}
}

// TestParse_RefRootReadOnly_ReferenceSiblings: the copy that replaces a
// parameter's $ref keeps the reference's own text beside it. Siblings that
// only annotate (a description) are merged over the copy, so walkers that
// follow $ref and never allOf (toolutil.SchemaParams, the tool reference,
// the parameter help) still see the object's properties; a sibling that
// asserts (minLength) keeps the copy beside it in allOf. A component the
// keyword does not apply to stays a reference, and one that is inlined is
// not pulled into $defs as well.
func TestParse_RefRootReadOnly_ReferenceSiblings(t *testing.T) {
	param, _ := refDirectionSpec(t).Operation("in-param")
	in := param.InputSchema()
	if d := jsontree.Obj(t, in, "properties", "d"); d["allOf"] != nil || d["$ref"] != nil {
		t.Errorf("in-param d = %v, want the string copy with the description merged over it", d)
	}
	if m := jsontree.Arr(t, in, "properties", "m", "allOf"); len(m) != 1 || branchOf(m, 0)["type"] != "string" {
		t.Errorf("in-param m allOf = %v, want the string copy beside minLength", m)
	}
	if at := jsontree.Obj(t, in, "properties", "o", "properties", "at"); at["type"] != "string" {
		t.Errorf("in-param o.at = %v, want the inlined object's property", at)
	}
	var paths []string
	for _, p := range toolutil.SchemaParams(in) {
		paths = append(paths, p.Path)
	}
	if !slices.Contains(paths, "o") || !slices.Contains(paths, "o.at") {
		t.Errorf("SchemaParams = %v, want o and o.at", paths)
	}
	if w := jsontree.Obj(t, in, "properties", "w"); w["$ref"] != "#/$defs/Writable" {
		t.Errorf("in-param w = %v, want the reference to Writable", w)
	}
	// A component readOnly only in an allOf branch is inlined too; one
	// whose branches are all writable stays a reference.
	if c := jsontree.Arr(t, in, "properties", "c", "allOf"); len(c) != 2 || branchOf(c, 1)["description"] != "Server-owned." {
		t.Errorf("in-param c allOf = %v, want the string branch and RoString's copy", c)
	}
	if p := jsontree.Obj(t, in, "properties", "p"); p["$ref"] != "#/$defs/PlainComposed" {
		t.Errorf("in-param p = %v, want the reference to PlainComposed", p)
	}
	for _, name := range []string{"RoString", "RoObject", "RoComposed"} {
		if _, ok := jsontree.Obj(t, in, "$defs")[name]; ok {
			t.Errorf("in-param pulled %s, which it inlines", name)
		}
	}
}

// TestParse_RefRootAnyOf_NotFollowed pins a decision: rootCopy follows a
// root's $ref and allOf, never its anyOf or oneOf, whose branches describe
// the value only when they match it. The nullable reference keeps its
// branch as a reference to the shared definition.
func TestParse_RefRootAnyOf_NotFollowed(t *testing.T) {
	op, _ := refDirectionSpec(t).Operation("in-anyof")
	branches := jsontree.Arr(t, op.InputSchema(), "properties", "body", "anyOf")
	if len(branches) != 2 || branchOf(branches, 0)["$ref"] != "#/$defs/RoString" {
		t.Errorf("in-anyof anyOf = %v, want the reference kept", branches)
	}
}

// TestParse_RefReadOnlyProperty_StaysAnInput: a nested property is no
// input only when readOnly sits on its own keys, beside its $ref included
// (stamped), which is where Huma's generator writes it and the only place
// Arcane's validator reads it: Huma v2.41.0 validate.go takes a property's
// readOnly before following its $ref and never reads allOf or anyOf, so it
// still requires a property readOnly only through its $ref target, an
// allOf branch or an anyOf branch (owned, composed, aliased, nullable).
// Dropping such a property, from a closed object, would leave an action
// Arcane answers with 422. That holds at the body's level and inside a
// definition, and the shared definition keeps its readOnly.
func TestParse_RefReadOnlyProperty_StaysAnInput(t *testing.T) {
	op, _ := refDirectionSpec(t).Operation("in-nested")
	sch := op.InputSchema()
	props := jsontree.Obj(t, sch, "properties")
	if _, ok := props["stamped"]; ok || bindingOf(op, "stamped") != nil {
		t.Error("stamped, readOnly beside its reference, offered as input")
	}
	for _, kept := range []string{"name", "owned", "composed", "aliased", "nullable", "inner", "list", "secret", "sealed", "hidden"} {
		if _, ok := props[kept]; !ok || bindingOf(op, kept) == nil {
			t.Errorf("%q missing from the input", kept)
		}
	}
	if got := fmt.Sprint(requiredOf(sch)); got != "[aliased composed inner name nullable owned secret]" {
		t.Errorf("required = %s, want [aliased composed inner name nullable owned secret]", got)
	}
	// A kept field of the flattened body is an input property of its own,
	// required by Arcane, so it is served without the readOnly that reaches
	// it through its reference (rootCopy): a client honoring the keyword
	// would omit it, and Arcane answer 422.
	for name := range props {
		if servedMarked(t, sch, name, "readOnly") {
			t.Errorf("the kept field %q is readOnly as served: %v", name, props[name])
		}
	}
	if at := jsontree.Obj(t, sch, "properties", "owned", "properties", "at"); at["type"] != "string" {
		t.Errorf("owned.at = %v, want RoObject's property in the inlined copy", at)
	}
	inner := jsontree.Obj(t, sch, "$defs", "Inner")
	innerProps := jsontree.Obj(t, inner, "properties")
	if _, ok := innerProps["stamped"]; ok {
		t.Error("Inner keeps stamped, readOnly beside its reference")
	}
	if _, ok := innerProps["owned"]; !ok {
		t.Error("Inner lost owned, readOnly only through its reference")
	}
	if got := fmt.Sprint(requiredOf(inner)); got != "[owned label secret]" {
		t.Errorf("Inner required = %s, want [owned label secret]", got)
	}
	// The accepted cost of a shared definition: a nested property marked
	// only through its component stays required but points at the $defs
	// entry that keeps the keyword (Huma's generator never marks a
	// component's root, so the case is latent).
	if owned := jsontree.Obj(t, innerProps, "owned"); owned["$ref"] != "#/$defs/RoObject" {
		t.Errorf("Inner.owned = %v, want the reference to RoObject", owned)
	}
	if ro := jsontree.Obj(t, sch, "$defs", "RoString"); ro["readOnly"] != true {
		t.Errorf("the shared RoString definition lost its readOnly: %v", ro)
	}
	// The other direction is the output's: readOnly fields are returned.
	if out := op.OutputSchema(); !servedMarked(t, out, "items", "readOnly") {
		t.Errorf("in-nested output items lost the readOnly of RoList: %v", out)
	}
}

// TestParse_RefFormField_StaysAnInput: a form field follows the same rules
// as a flattened body's. One readOnly beside its reference (s) is no
// input; one readOnly only through its component, at its root (f) or in an
// allOf branch (g), stays a required input and is served without the
// keyword: Huma requires a form field by the form's required list and
// reads no readOnly of it.
func TestParse_RefFormField_StaysAnInput(t *testing.T) {
	op, _ := refDirectionSpec(t).Operation("in-form")
	sch := op.InputSchema()
	if _, ok := jsontree.Obj(t, sch, "properties")["s"]; ok || bindingOf(op, "s") != nil {
		t.Error("s, readOnly beside its reference, offered as input")
	}
	for _, name := range []string{"f", "g"} {
		if b := bindingOf(op, name); b == nil || b.In != openapi.InForm {
			t.Errorf("%s bound as %v, want a form field", name, b)
		}
		if servedMarked(t, sch, name, "readOnly") {
			t.Errorf("form field %q is readOnly as served: %v", name, jsontree.Obj(t, sch, "properties", name))
		}
	}
	if f := jsontree.Obj(t, sch, "properties", "f"); f["type"] != "string" || f["description"] != "Server-owned." {
		t.Errorf("f = %v, want RoString's copy", f)
	}
	if got := fmt.Sprint(requiredOf(sch)); got != "[f g]" {
		t.Errorf("required = %s, want [f g]", got)
	}
}

// TestParse_RefWriteOnly_LeavesTheOutput: the output twins. A response
// whose root is a writeOnly component (through $ref or a chain of $ref) is
// wrapped as items or value, which carries the response itself and must
// not be writeOnly as served. An envelope member or a nested property is
// not returned only when writeOnly sits on its own keys (hidden), which is
// where Huma's generator writes it; Arcane validates no response and
// returns what its handler sets, so one writeOnly only through its $ref
// target or an allOf (token, secret, sealed) stays described, and at the
// top level it is served without the keyword. The input direction keeps
// writeOnly, and the shared definition keeps the keyword.
func TestParse_RefWriteOnly_LeavesTheOutput(t *testing.T) {
	s := refDirectionSpec(t)
	tests := []struct{ id, prop, typ string }{
		{id: "out-list", prop: "items", typ: "array"},
		{id: "out-scalar", prop: "value", typ: "integer"},
		{id: "out-envelope", prop: "items", typ: "array"},
	}
	for _, tt := range tests {
		t.Run(tt.id, func(t *testing.T) {
			op, _ := s.Operation(tt.id)
			out := op.OutputSchema()
			if servedMarked(t, out, tt.prop, "writeOnly") {
				t.Errorf("output property %q is writeOnly as served: %v (defs %v)", tt.prop, jsontree.Obj(t, out, "properties", tt.prop), out["$defs"])
			}
			if typ := fmt.Sprint(jsontree.Obj(t, out, "properties", tt.prop)["type"]); typ != "["+tt.typ+" null]" {
				t.Errorf("%s type = %s, want [%s null]", tt.prop, typ, tt.typ)
			}
		})
	}
	envelope, _ := s.Operation("out-envelope")
	props := jsontree.Obj(t, envelope.OutputSchema(), "properties")
	if _, ok := props["hidden"]; ok {
		t.Error("the envelope's hidden, writeOnly beside its reference, is in the output")
	}
	for _, kept := range []string{"token", "note"} {
		if _, ok := props[kept]; !ok {
			t.Errorf("the envelope's %s is missing from the output", kept)
		}
	}
	if servedMarked(t, envelope.OutputSchema(), "token", "writeOnly") {
		t.Errorf("the envelope's token, returned, is writeOnly as served: %v", props["token"])
	}

	nested, _ := s.Operation("out-nested")
	out := nested.OutputSchema()
	props = jsontree.Obj(t, out, "properties")
	if _, ok := props["hidden"]; ok {
		t.Error("hidden, writeOnly beside its reference, in the output")
	}
	for _, kept := range []string{"name", "owned", "composed", "aliased", "nullable", "stamped", "inner", "list", "secret", "sealed"} {
		if _, ok := props[kept]; !ok {
			t.Errorf("%q missing from the output", kept)
		}
	}
	for name := range props {
		if servedMarked(t, out, name, "writeOnly") {
			t.Errorf("the returned member %q is writeOnly as served: %v", name, props[name])
		}
	}
	inner := jsontree.Obj(t, out, "$defs", "Inner", "properties")
	if _, ok := inner["hidden"]; ok {
		t.Error("Inner keeps hidden, writeOnly beside its reference, in the output")
	}
	for _, kept := range []string{"secret", "owned", "stamped"} {
		if _, ok := inner[kept]; !ok {
			t.Errorf("Inner lost %s from the output", kept)
		}
	}

	secret, _ := s.Operation("in-secret")
	in := secret.InputSchema()
	if !servedMarked(t, in, "body", "writeOnly") {
		t.Errorf("in-secret body lost the writeOnly of WoList, an input: %v", in)
	}
	if wo := jsontree.Obj(t, in, "$defs", "WoList"); wo["writeOnly"] != true {
		t.Errorf("the shared WoList definition lost its writeOnly: %v", wo)
	}
}

// TestParse_FieldNamedProperties_IsAField: an object whose field is named
// "properties" holds that field's schema under its properties map, and the
// map is no schema: the field's own keywords (additionalProperties) are
// not properties to judge, in either direction, whether the keyword sits
// on their own keys (WeirdOwn) or reaches them through a $ref (WeirdRef).
// The same holds for an entry named "properties" in each of the other
// keywords whose value maps names to schemas (WeirdMaps).
func TestParse_FieldNamedProperties_IsAField(t *testing.T) {
	s := refDirectionSpec(t)
	in, _ := s.Operation("in-nested")
	out, _ := s.Operation("out-nested")
	for dir, sch := range map[string]map[string]any{"input": in.InputSchema(), "output": out.OutputSchema()} {
		for _, name := range []string{"WeirdRef", "WeirdOwn"} {
			field := jsontree.Obj(t, sch, "$defs", name, "properties", "properties")
			if _, ok := field["additionalProperties"].(map[string]any); !ok {
				t.Errorf("%s: %s's field named properties lost its additionalProperties: %v", dir, name, field)
			}
		}
		for _, keyword := range []string{"patternProperties", "$defs", "definitions", "dependentSchemas"} {
			entry := jsontree.Obj(t, sch, "$defs", "WeirdMaps", keyword, "properties")
			if _, ok := entry["additionalProperties"].(map[string]any); !ok {
				t.Errorf("%s: WeirdMaps' %s entry named properties lost its additionalProperties: %v", dir, keyword, entry)
			}
		}
	}
}

// TestParse_RefRootReadOnly_AnnotationSiblings: every keyword that only
// annotates (refAnnotations, and an OpenAPI "x-" extension), written beside
// the $ref of a parameter whose component is inlined, is merged over the
// copy rather than making it an allOf branch, so walkers that follow $ref
// and never allOf (toolutil.SchemaParams) still see the object's
// properties; the reference's own value wins. The other direction's keyword
// is one of them (its output twin is TestParse_RefRootWriteOnly_ReadOnlySibling).
// $anchor (like $id) is not merged.
func TestParse_RefRootReadOnly_AnnotationSiblings(t *testing.T) {
	tests := []struct {
		kw, value string
		merged    bool
	}{
		{kw: "title", value: `"Own."`, merged: true},
		{kw: "description", value: `"Own."`, merged: true},
		{kw: "default", value: `{"at": "x"}`, merged: true},
		{kw: "examples", value: `[{"at": "x"}]`, merged: true},
		{kw: "example", value: `{"at": "x"}`, merged: true},
		{kw: "deprecated", value: `true`, merged: true},
		{kw: "$comment", value: `"Own."`, merged: true},
		{kw: "writeOnly", value: `true`, merged: true},
		{kw: "x-ext", value: `1`, merged: true},
		{kw: "$anchor", value: `"own"`, merged: false},
	}
	for _, tt := range tests {
		t.Run(tt.kw, func(t *testing.T) {
			checkAnnotationSibling(t, tt.kw, tt.value, tt.merged)
		})
	}
}

// annotationComponents are the components of the annotation sibling tests.
const annotationComponents = `"components": {"schemas": {
  "RoObject": {"type": "object", "readOnly": true, "title": "Component.", "properties": {"at": {"type": "string"}}},
  "WoList": {"type": "array", "writeOnly": true, "items": {"type": "string"}}}}`

// checkAnnotationSibling parses a parameter {"$ref": RoObject, kw: value}
// and checks that the inlined copy has the sibling merged over it (merged)
// or sits under allOf beside it.
func checkAnnotationSibling(t *testing.T, kw, value string, merged bool) {
	t.Helper()
	doc := `{"openapi": "3.1.0", "paths": {"/p": {"get": {"operationId": "p", "parameters": [
	  {"name": "o", "in": "query", "schema": {"$ref": "#/components/schemas/RoObject", "` + kw + `": ` + value + `}}]}}}, ` + annotationComponents + `}`
	s, err := openapi.Parse([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	op, _ := s.Operation("p")
	in := op.InputSchema()
	o := jsontree.Obj(t, in, "properties", "o")
	if o["$ref"] != nil {
		t.Errorf("o = %v, want RoObject inlined", o)
	}
	if _, isAllOf := o["allOf"]; isAllOf == merged {
		t.Errorf("o = %v, merged over the copy = %v, want %v", o, !isAllOf, merged)
	}
	if !merged {
		return
	}
	var want any
	if err = json.Unmarshal([]byte(value), &want); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(o[kw], want) {
		t.Errorf("o.%s = %v, want the reference's own %s", kw, o[kw], value)
	}
	var paths []string
	for _, p := range toolutil.SchemaParams(in) {
		paths = append(paths, p.Path)
	}
	if !slices.Contains(paths, "o.at") {
		t.Errorf("SchemaParams = %v, want o.at", paths)
	}
}

// TestParse_RefRootWriteOnly_ReadOnlySibling: the output twin of
// TestParse_RefRootReadOnly_AnnotationSiblings. A readOnly beside a
// writeOnly component's reference at a wrapped root is merged over the
// copy.
func TestParse_RefRootWriteOnly_ReadOnlySibling(t *testing.T) {
	doc := `{"openapi": "3.1.0", "paths": {"/r": {"get": {"operationId": "r", "responses": {"200": {"content": {"application/json": {"schema":
	  {"$ref": "#/components/schemas/WoList", "readOnly": true}}}}}}}}, ` + annotationComponents + `}`
	s, err := openapi.Parse([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	op, _ := s.Operation("r")
	items := jsontree.Obj(t, op.OutputSchema(), "properties", "items")
	if _, isAllOf := items["allOf"]; isAllOf || items["$ref"] != nil || items["readOnly"] != true {
		t.Errorf("items = %v, want WoList's copy with readOnly merged over it", items)
	}
}

// TestParse_RequiredNotAList_PassesThrough: dropRequired edits only a
// required that is a list. Parse repairs no keyword of the document it does
// not rewrite, so a required that is no list (Huma never writes one) is
// served as the document wrote it, even when a property beside it is
// dropped, and an empty list stays an empty list.
func TestParse_RequiredNotAList_PassesThrough(t *testing.T) {
	const doc = `{"openapi": "3.1.0", "paths": {
	  "/a": {"post": {"operationId": "a", "requestBody": {"content": {"application/json": {"schema": {"type": "array", "items": {"$ref": "#/components/schemas/O"}}}}}}},
	  "/b": {"post": {"operationId": "b", "requestBody": {"content": {"application/json": {"schema": {"type": "array", "items": {"$ref": "#/components/schemas/E"}}}}}}}},
	 "components": {"schemas": {
	  "O": {"type": "object", "required": "name", "properties": {"id": {"type": "string", "readOnly": true}, "name": {"type": "string"}}},
	  "E": {"type": "object", "required": [], "properties": {"name": {"type": "string"}}}}}}`
	s, err := openapi.Parse([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	a, _ := s.Operation("a")
	o := jsontree.Obj(t, a.InputSchema(), "$defs", "O")
	if _, ok := jsontree.Obj(t, o, "properties")["id"]; ok {
		t.Error("O keeps the readOnly id")
	}
	if o["required"] != "name" {
		t.Errorf("O required = %v, want the document's \"name\"", o["required"])
	}
	b, _ := s.Operation("b")
	e := jsontree.Obj(t, b.InputSchema(), "$defs", "E")
	if req, ok := e["required"].([]any); !ok || len(req) != 0 {
		t.Errorf("E required = %v, want the document's empty list", e["required"])
	}
}
