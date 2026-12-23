// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package openapi_test

// Cases for conditions gobco reported as evaluated only one way, and for
// mutants gremlins reported as surviving (make coverage-conditions /
// coverage-mutants PKG=./internal/openapi).

import (
	"fmt"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/openapi"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/jsontree"
)

func TestParse_ResponseContentTypes_Classified(t *testing.T) {
	doc := `{"paths":{
	  "/download": {"get": {"operationId": "download", "responses": {"200": {"content": {"application/octet-stream": {}}}}}},
	  "/mixed": {"get": {"operationId": "mixed", "responses": {"200": {"content": {"text/plain": {}, "application/problem+json": {}}}}}},
	  "/stream": {"get": {"operationId": "stream", "responses": {"201": {"content": {"text/event-stream": {}}}, "400": {"content": {"application/json": {}}}}}}
	}}`
	s, err := openapi.Parse([]byte(doc))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	tests := []struct {
		id              string
		wantJSON, wantS bool
	}{
		{"download", false, false},
		{"mixed", true, false},
		{"stream", false, true},
	}
	for _, tt := range tests {
		t.Run(tt.id, func(t *testing.T) {
			op, _ := s.Operation(tt.id)
			if op.JSONResponse != tt.wantJSON || op.EventStream != tt.wantS {
				t.Fatalf("JSONResponse=%v EventStream=%v, want %v/%v", op.JSONResponse, op.EventStream, tt.wantJSON, tt.wantS)
			}
		})
	}
}

func TestParse_RefsThatAreNotComponents_KeptAsIs(t *testing.T) {
	doc := `{"paths":{"/x": {"get": {"operationId": "x", "parameters": [
	  {"name": "a", "in": "query", "schema": {"$ref": 5}},
	  {"name": "b", "in": "query", "schema": {"$ref": "#/other/B"}}
	]}}}}`
	s, err := openapi.Parse([]byte(doc))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	op, _ := s.Operation("x")
	sch := op.InputSchema()
	props := jsontree.Obj(t, sch, "properties")
	if a := jsontree.Obj(t, props, "a"); a["$ref"] != float64(5) {
		t.Fatalf("a = %v, want the non-string $ref untouched", a)
	}
	if b := jsontree.Obj(t, props, "b"); b["$ref"] != "#/other/B" {
		t.Fatalf("b = %v, want the foreign $ref untouched", b)
	}
	if _, ok := sch["$defs"]; ok {
		t.Fatalf("$defs = %v, want none", sch["$defs"])
	}
}

func TestParse_RequiredWithNonStrings_Ignored(t *testing.T) {
	doc := `{"paths":{"/x": {"post": {"operationId": "x", "requestBody": {"required": true, "content": {"application/json": {"schema":
	  {"type": "object", "required": ["a", 3, null], "properties": {"a": {"type": "string"}, "b": {"type": "string"}}}}}}}}}}`
	s, err := openapi.Parse([]byte(doc))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	op, _ := s.Operation("x")
	if req, _ := op.InputSchema()["required"].([]any); fmt.Sprint(req) != "[a]" {
		t.Fatalf("required = %v, want [a]", req)
	}
}

func TestParse_JSONBodyFieldsRequiredOnlyWhenBodyRequired(t *testing.T) {
	doc := `{"paths":{"/x": {"post": {"operationId": "x", "requestBody": {"content": {"application/json": {"schema":
	  {"type": "object", "required": ["a"], "properties": {"a": {"type": "string"}}}}}}}}}}`
	s, err := openapi.Parse([]byte(doc))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	op, _ := s.Operation("x")
	if req, ok := op.InputSchema()["required"]; ok {
		t.Fatalf("required = %v, want none for an optional body", req)
	}
}

func TestParse_MultipartEmptyDescriptions_FallBack(t *testing.T) {
	doc := `{"paths":{"/x": {"post": {"operationId": "x", "requestBody": {"content": {"multipart/form-data": {"schema":
	  {"type": "object", "properties": {
	    "file": {"type": "string", "format": "binary", "description": ""},
	    "files": {"type": "array", "description": "", "items": {"type": "string", "format": "binary"}},
	    "notfile": {"type": "integer", "format": "binary"}
	  }}}}}}}}}`
	s, err := openapi.Parse([]byte(doc))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	op, _ := s.Operation("x")
	props := jsontree.Obj(t, op.InputSchema(), "properties")
	if d, _ := props["file"].(map[string]any)["description"].(string); d[:len("File to upload.")] != "File to upload." {
		t.Fatalf("file description = %q", d)
	}
	if d := jsontree.Obj(t, props, "files")["description"]; d != "Files to upload." {
		t.Fatalf("files description = %v", d)
	}
	if b := bindingOf(op, "notfile"); b == nil || b.File {
		t.Fatalf("notfile binding = %+v, want a plain field", b)
	}
}

func TestParse_TypeLists_Matched(t *testing.T) {
	doc := `{"paths":{"/x": {"post": {"operationId": "x", "requestBody": {"content": {"application/json": {"schema":
	  {"type": ["null", "object"], "properties": {"a": {"type": "string"}}}}}}}},
	  "/y": {"post": {"operationId": "y", "requestBody": {"content": {"application/json": {"schema":
	  {"type": ["null", "array"], "properties": {"a": {"type": "string"}}}}}}}},
	  "/z": {"post": {"operationId": "z", "requestBody": {"content": {"application/json": {"schema":
	  {"type": 7, "properties": {"a": {"type": "string"}}}}}}}}}}`
	s, err := openapi.Parse([]byte(doc))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	for id, want := range map[string]string{"x": openapi.InBody, "y": openapi.InBodyWhole, "z": openapi.InBodyWhole} {
		op, _ := s.Operation(id)
		prop := "a"
		if want == openapi.InBodyWhole {
			prop = "body"
		}
		if b := bindingOf(op, prop); b == nil || b.In != want {
			t.Errorf("%s: %s binding = %+v, want %s", id, prop, b, want)
		}
	}
}

func TestParse_ParameterDescriptions_OnlyWhenGiven(t *testing.T) {
	doc := `{"paths":{"/x": {"get": {"operationId": "x", "parameters": [
	  {"name": "a", "in": "query", "description": "The a.", "schema": {"type": "string"}},
	  {"name": "b", "in": "query", "schema": {"type": "string"}}
	]}}}}`
	s, err := openapi.Parse([]byte(doc))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	op, _ := s.Operation("x")
	props := jsontree.Obj(t, op.InputSchema(), "properties")
	if d := jsontree.Obj(t, props, "a")["description"]; d != "The a." {
		t.Fatalf("a description = %v", d)
	}
	if d, ok := jsontree.Obj(t, props, "b")["description"]; ok {
		t.Fatalf("b description = %q, want none", d)
	}
}

func TestParse_BareRefName_NotResolved(t *testing.T) {
	// Only "#/components/schemas/..." references are followed: a bare name
	// that happens to match a component is not one.
	doc := `{"paths":{"/x": {"post": {"operationId": "x", "requestBody": {"content": {"application/json": {"schema": {"$ref": "Obj"}}}}}}},
	  "components": {"schemas": {"Obj": {"type": "object", "properties": {"a": {"type": "string"}}}}}}`
	s, err := openapi.Parse([]byte(doc))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	op, _ := s.Operation("x")
	if b := bindingOf(op, "body"); b == nil || b.In != openapi.InBodyWhole {
		t.Fatalf("body binding = %+v, want the whole body", b)
	}
	if b := bindingOf(op, "a"); b != nil {
		t.Fatalf("a binding = %+v, want none", b)
	}
}
