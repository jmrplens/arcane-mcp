// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package openapi_test

import (
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/api"
	"github.com/jmrplens/arcane-mcp/v3/internal/openapi"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/jsontree"
)

// droppedDefsDoc has a property this direction leaves out that refers to a
// component nothing else uses (OnlyDropped), and one that refers to a
// component a kept property uses too (Shared), in each direction; Shared's
// $comment is a string that reads like a reference under another keyword,
// text that is neither rewritten nor followed. Data
// carries objects shaped like schemas under const, enum, default, examples
// and example: their "$ref" and "properties" are values, not keywords.
const droppedDefsDoc = `{
  "openapi": "3.1.0",
  "paths": {
    "/x": {"post": {"operationId": "x",
      "requestBody": {"required": true, "content": {"application/json": {"schema": {"type": "object", "properties": {"item": {"$ref": "#/components/schemas/In"}}}}}},
      "responses": {"200": {"content": {"application/json": {"schema": {"type": "object", "properties": {"item": {"$ref": "#/components/schemas/Out"}}}}}}}}},
    "/d": {"post": {"operationId": "d",
      "requestBody": {"required": true, "content": {"application/json": {"schema": {"$ref": "#/components/schemas/Data"}}}},
      "responses": {"200": {"content": {"application/json": {"schema": {"$ref": "#/components/schemas/Data"}}}}}}}
  },
  "components": {"schemas": {
    "In": {"type": "object", "required": ["name", "owned", "shared"], "properties": {
      "name": {"type": "string"},
      "owned": {"type": "array", "readOnly": true, "items": {"$ref": "#/components/schemas/OnlyDropped"}},
      "ownedShared": {"readOnly": true, "$ref": "#/components/schemas/Shared"},
      "shared": {"$ref": "#/components/schemas/Shared"}}},
    "Out": {"type": "object", "required": ["name", "secret"], "properties": {
      "name": {"type": "string"},
      "secret": {"type": "array", "writeOnly": true, "items": {"$ref": "#/components/schemas/OnlyDropped"}},
      "secretShared": {"writeOnly": true, "$ref": "#/components/schemas/Shared"},
      "shared": {"$ref": "#/components/schemas/Shared"}}},
    "OnlyDropped": {"type": "object", "properties": {"role": {"type": "string"}}},
    "Shared": {"type": "object", "$comment": "#/components/schemas/OnlyDropped", "properties": {"id": {"type": "string"}}},
    "Data": {"type": "object", "properties": {
      "mode": {"type": "object",
        "const": {"$ref": "#/components/schemas/Never", "properties": {"x": {"readOnly": true}}},
        "enum": [{"$ref": "#/components/schemas/Never"}, {"properties": {"y": {"writeOnly": true}}}],
        "default": {"$ref": "#/components/schemas/Never", "$schema": "kept", "properties": {"z": {"readOnly": true, "writeOnly": true}}, "required": ["z"]},
        "examples": [{"$ref": "#/components/schemas/Never", "properties": {"w": {"writeOnly": true}}}],
        "example": {"$ref": "#/components/schemas/Never"}}}},
    "Never": {"type": "string"}
  }}
}`

// mustDecode decodes a JSON document.
func mustDecode(t *testing.T, doc string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(doc), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// TestParse_DroppedProperty_PullsNoDefinition: a property an input (readOnly)
// or an output (writeOnly) leaves out does not bring the component it refers
// to into $defs, while a component a kept property refers to stays; the
// left-out properties leave required too.
func TestParse_DroppedProperty_PullsNoDefinition(t *testing.T) {
	s, err := openapi.Parse([]byte(droppedDefsDoc))
	if err != nil {
		t.Fatal(err)
	}
	op, _ := s.Operation("x")
	for dir, sch := range map[string]map[string]any{"input": op.InputSchema(), "output": op.OutputSchema()} {
		defs := jsontree.Obj(t, sch, "$defs")
		if _, ok := defs["OnlyDropped"]; ok {
			t.Errorf("%s: $defs has OnlyDropped, which only a left-out property refers to", dir)
		}
		if _, ok := defs["Shared"]; !ok {
			t.Errorf("%s: $defs lost Shared, which a kept property refers to", dir)
		}
		if got := jsontree.Obj(t, defs, "Shared")["$comment"]; got != "#/components/schemas/OnlyDropped" {
			t.Errorf("%s: Shared's $comment = %v, want the document's text", dir, got)
		}
	}
	in := jsontree.Obj(t, op.InputSchema(), "$defs", "In")
	if got := slices.Sorted(maps.Keys(jsontree.Obj(t, in, "properties"))); !reflect.DeepEqual(got, []string{"name", "shared"}) {
		t.Errorf("In properties = %v", got)
	}
	if !reflect.DeepEqual(in["required"], []any{"name", "shared"}) {
		t.Errorf("In required = %v", in["required"])
	}
	out := jsontree.Obj(t, op.OutputSchema(), "$defs", "Out")
	if got := slices.Sorted(maps.Keys(jsontree.Obj(t, out, "properties"))); !reflect.DeepEqual(got, []string{"name", "shared"}) {
		t.Errorf("Out properties = %v", got)
	}
}

// TestParse_DataKeywords_CopiedAsData: what const, enum, default, examples
// and example hold is copied as the document wrote it, in both directions:
// no "$ref" there is rewritten or pulls a definition, and no "properties",
// "$schema" or "required" there is judged as a schema's.
func TestParse_DataKeywords_CopiedAsData(t *testing.T) {
	raw := jsontree.Obj(t, mustDecode(t, droppedDefsDoc), "components", "schemas", "Data", "properties", "mode")
	s, err := openapi.Parse([]byte(droppedDefsDoc))
	if err != nil {
		t.Fatal(err)
	}
	op, _ := s.Operation("d")
	// An output is relaxed, which drops const and enum (relaxSchema).
	for dir, sch := range map[string]map[string]any{"input": op.InputSchema(), "output": op.OutputSchema()} {
		if sch["$defs"] != nil {
			t.Errorf("%s: a $ref in data pulled a definition: %v", dir, sch["$defs"])
		}
		mode := jsontree.Obj(t, sch, "properties", "mode")
		kws := []string{"default", "examples", "example"}
		if dir == "input" {
			kws = append(kws, "const", "enum")
		}
		for _, kw := range kws {
			if !reflect.DeepEqual(mode[kw], raw[kw]) {
				t.Errorf("%s: %s = %v, want the document's %v", dir, kw, mode[kw], raw[kw])
			}
		}
	}
}

// TestParse_GroupOutputs_NoRoleAssignmentInput: in the vendored document,
// Group's roleAssignments is writeOnly and the only reference to
// UserRoleAssignmentInput an output would reach, so no group output schema
// serves that definition; the inputs that take assignments keep it.
func TestParse_GroupOutputs_NoRoleAssignmentInput(t *testing.T) {
	s, err := openapi.Default(api.OpenAPI)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"create-group", "get-group", "list-groups", "update-group"} {
		op, ok := s.Operation(id)
		if !ok {
			t.Fatalf("no operation %s", id)
		}
		if defs, _ := op.OutputSchema()["$defs"].(map[string]any); defs["UserRoleAssignmentInput"] != nil {
			t.Errorf("%s: the output serves UserRoleAssignmentInput", id)
		}
		if defs, _ := op.OutputSchema()["$defs"].(map[string]any); defs["Group"] == nil {
			t.Errorf("%s: the output lost Group", id)
		}
	}
	op, _ := s.Operation("create-group")
	if defs, _ := op.InputSchema()["$defs"].(map[string]any); defs["UserRoleAssignmentInput"] == nil {
		t.Error("create-group's input lost UserRoleAssignmentInput")
	}
}
