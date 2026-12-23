// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package openapi_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/openapi"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/jsontree"
)

// directionDoc is an Arcane v3 shaped document: request bodies reuse the
// entity (types.Create[T]) whose server-owned fields Huma marks readOnly,
// secrets are writeOnly, single-value ?action= operations, an ETag route's
// conditional headers, and the /agents/{id} environment paths beside the
// literal /agents/enroll.
const directionDoc = `{
  "openapi": "3.1.0",
  "paths": {
    "/agents/{id}/keys": {
      "post": {
        "operationId": "create-key",
        "parameters": [{"name": "id", "in": "path", "required": true}],
        "requestBody": {"required": true, "content": {"application/json": {"schema": {"$ref": "#/components/schemas/Key"}}}},
        "responses": {"200": {"content": {"application/json": {"schema": {"$ref": "#/components/schemas/KeyEnvelope"}}}}}
      }
    },
    "/agents/{id}/keys/{keyId}": {
      "post": {
        "operationId": "key-action",
        "parameters": [
          {"name": "id", "in": "path", "required": true},
          {"name": "keyId", "in": "path", "required": true},
          {"name": "action", "in": "query", "required": true, "schema": {"type": "string", "enum": ["test"]}},
          {"name": "mode", "in": "query", "required": true, "schema": {"type": "string", "enum": ["a", "b"]}},
          {"name": "optional", "in": "query", "schema": {"type": "string", "enum": ["only"]}},
          {"name": "number", "in": "query", "required": true, "schema": {"type": "integer", "enum": [1]}}
        ],
        "responses": {"204": {}}
      }
    },
    "/agents/{id}": {
      "patch": {
        "operationId": "update-agent",
        "parameters": [{"name": "id", "in": "path", "required": true}],
        "requestBody": {"content": {"application/json": {"schema": {"$ref": "#/components/schemas/OnlyServerOwned"}}}},
        "responses": {"204": {}}
      }
    },
    "/agents/enroll": {
      "post": {
        "operationId": "enroll",
        "parameters": [{"name": "X-Arcane-Enrollment-Token", "in": "header"}],
        "responses": {"204": {}},
        "security": []
      }
    },
    "/manifest": {
      "get": {
        "operationId": "manifest",
        "parameters": [
          {"name": "If-None-Match", "in": "header"},
          {"name": "If-Match", "in": "header"},
          {"name": "If-Modified-Since", "in": "header"},
          {"name": "If-Unmodified-Since", "in": "header"},
          {"name": "X-Trace", "in": "header"}
        ],
        "responses": {"204": {}}
      }
    },
    "/avatar": {
      "post": {
        "operationId": "upload-avatar",
        "requestBody": {"content": {"multipart/form-data": {"schema": {
          "type": "object",
          "properties": {
            "file": {"type": "string", "format": "binary"},
            "uploadedAt": {"type": "string", "readOnly": true}
          }
        }}}},
        "responses": {"204": {}}
      }
    }
  },
  "components": {
    "schemas": {
      "Key": {
        "type": "object",
        "additionalProperties": false,
        "required": ["id", "createdAt", "name", "owner"],
        "properties": {
          "$schema": {"type": "string", "readOnly": true},
          "id": {"type": "string", "readOnly": true},
          "createdAt": {"type": "string", "readOnly": true},
          "name": {"type": "string"},
          "secret": {"type": "string", "writeOnly": true},
          "owner": {"$ref": "#/components/schemas/Owner"},
          "stats": {"$ref": "#/components/schemas/Stats", "readOnly": true},
          "environmentId": {"type": "string", "readOnly": true, "description": "Environment the row came from in a multi-environment list"},
          "environmentName": {"type": "string", "readOnly": true, "description": "Display name of the environment the row came from"},
          "grants": {"type": "array", "items": {"oneOf": [{"$ref": "#/components/schemas/Grant"}, {"type": "string"}]}}
        }
      },
      "Owner": {
        "type": "object",
        "required": ["userId", "label"],
        "properties": {
          "userId": {"type": "string", "readOnly": true},
          "label": {"type": "string"},
          "password": {"type": "string", "writeOnly": true}
        }
      },
      "Stats": {"type": "object", "properties": {"uses": {"type": "integer"}}},
      "Grant": {
        "type": "object",
        "required": ["grantedAt"],
        "properties": {
          "grantedAt": {"type": "string", "readOnly": true},
          "permission": {"type": "string"}
        }
      },
      "OnlyServerOwned": {
        "type": "object",
        "properties": {"id": {"type": "string", "readOnly": true}}
      },
      "KeyEnvelope": {
        "type": "object",
        "properties": {
          "success": {"type": "boolean"},
          "data": {"$ref": "#/components/schemas/Key"},
          "token": {"type": "string", "writeOnly": true}
        }
      }
    }
  }
}`

func directionSpec(t *testing.T) *openapi.Spec {
	t.Helper()
	s, err := openapi.Parse([]byte(directionDoc))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	return s
}

func requiredOf(schema map[string]any) []string {
	var out []string
	req, _ := schema["required"].([]any)
	for _, r := range req {
		if s, ok := r.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// TestParse_ReadOnlyLeavesTheInput: Huma requires the entity's readOnly
// fields of a response, never of a request, so an input offers none of
// them and requires none, at the top level and in every definition.
func TestParse_ReadOnlyLeavesTheInput(t *testing.T) {
	op, _ := directionSpec(t).Operation("create-key")
	sch := op.InputSchema()
	props := jsontree.Obj(t, sch, "properties")
	for _, gone := range []string{"id", "createdAt", "stats", "$schema", "environmentName"} {
		if _, ok := props[gone]; ok {
			t.Errorf("readOnly %q offered as input", gone)
		}
		if bindingOf(op, gone) != nil {
			t.Errorf("readOnly %q bound", gone)
		}
	}
	for _, kept := range []string{"name", "secret", "owner", "grants"} {
		if _, ok := props[kept]; !ok {
			t.Errorf("%q missing from the input", kept)
		}
	}
	if got := fmt.Sprint(requiredOf(sch)); got != "[name owner]" {
		t.Errorf("required = %s, want [name owner]", got)
	}
	defs := jsontree.Obj(t, sch, "$defs")
	owner := jsontree.Obj(t, defs, "Owner")
	if _, ok := jsontree.Obj(t, owner, "properties")["userId"]; ok {
		t.Error("readOnly userId kept in the Owner definition")
	}
	if got := fmt.Sprint(requiredOf(owner)); got != "[label]" {
		t.Errorf("Owner required = %s, want [label]", got)
	}
	grant := jsontree.Obj(t, defs, "Grant")
	if _, ok := grant["required"]; ok {
		t.Errorf("Grant keeps a required list with only readOnly names: %v", grant["required"])
	}
	if _, ok := jsontree.Obj(t, grant, "properties")["permission"]; !ok {
		t.Error("Grant lost its writable permission")
	}
	if _, ok := defs["Stats"]; ok {
		t.Error("the definition of a readOnly property was pulled into the input")
	}
}

// TestParse_BodyWithOnlyServerOwnedFields: nothing is left to send, so the
// operation takes no body property at all and keeps its environment.
func TestParse_BodyWithOnlyServerOwnedFields(t *testing.T) {
	op, _ := directionSpec(t).Operation("update-agent")
	props := jsontree.Obj(t, op.InputSchema(), "properties")
	if len(props) != 1 || props[openapi.EnvironmentProperty] == nil {
		t.Fatalf("properties = %v, want only environmentId", keysOf(props))
	}
	if b := bindingOf(op, openapi.EnvironmentProperty); b == nil || b.EnvironmentDefault {
		t.Fatalf("/agents/{id} itself: binding %+v, want a required environment without default", b)
	}
}

// TestParse_MultipartReadOnlyField: a readOnly form field is no input.
func TestParse_MultipartReadOnlyField(t *testing.T) {
	op, _ := directionSpec(t).Operation("upload-avatar")
	props := jsontree.Obj(t, op.InputSchema(), "properties")
	if _, ok := props["uploadedAt"]; ok || bindingOf(op, "uploadedAt") != nil {
		t.Fatal("readOnly form field offered")
	}
	if b := bindingOf(op, "file"); b == nil || !b.File {
		t.Fatalf("file binding = %+v", b)
	}
}

// TestParse_WriteOnlyLeavesTheOutput: a secret the client sends is never
// part of what an action returns; readOnly fields are.
func TestParse_WriteOnlyLeavesTheOutput(t *testing.T) {
	op, _ := directionSpec(t).Operation("create-key")
	out := op.OutputSchema()
	props := jsontree.Obj(t, out, "properties")
	for _, kept := range []string{"environmentId", "environmentName"} {
		if _, ok := props[kept]; !ok {
			t.Errorf("row decoration %q missing from the output schema", kept)
		}
	}
	for _, gone := range []string{"secret", "token"} {
		if _, ok := props[gone]; ok {
			t.Errorf("writeOnly %q in the output schema", gone)
		}
	}
	for _, kept := range []string{"id", "createdAt", "name", "owner", "stats"} {
		if _, ok := props[kept]; !ok {
			t.Errorf("%q missing from the output schema", kept)
		}
	}
	owner := jsontree.Obj(t, out, "$defs", "Owner", "properties")
	if _, ok := owner["password"]; ok {
		t.Error("writeOnly password kept in the output's Owner definition")
	}
	if _, ok := owner["userId"]; !ok {
		t.Error("readOnly userId dropped from the output")
	}
}

// TestParse_SingleValueQueryIsAConstant: a required query parameter that
// allows one string is sent, never asked for; anything else stays an input.
func TestParse_SingleValueQueryIsAConstant(t *testing.T) {
	op, _ := directionSpec(t).Operation("key-action")
	if got := fmt.Sprint(op.Constants); got != "map[action:test]" {
		t.Fatalf("constants = %s, want map[action:test]", got)
	}
	props := jsontree.Obj(t, op.InputSchema(), "properties")
	if _, ok := props["action"]; ok || bindingOf(op, "action") != nil {
		t.Fatal("the constant is offered as an input")
	}
	for _, input := range []string{"mode", "optional", "number"} {
		if _, ok := props[input]; !ok {
			t.Errorf("%q is no input (several values, optional or not a string)", input)
		}
	}
	if got := requiredOf(op.InputSchema()); !slices.Contains(got, "mode") || slices.Contains(got, "action") {
		t.Errorf("required = %v", got)
	}
	other, _ := directionSpec(t).Operation("create-key")
	if other.Constants != nil {
		t.Errorf("create-key constants = %v, want none", other.Constants)
	}
}

// TestParse_SeveralConstants: every single-value required query parameter
// of an operation is kept, not only the last one.
func TestParse_SeveralConstants(t *testing.T) {
	const doc = `{"openapi": "3.1.0", "paths": {"/things": {"post": {"operationId": "two",
	  "parameters": [
	    {"name": "action", "in": "query", "required": true, "schema": {"type": "string", "enum": ["test"]}},
	    {"name": "scope", "in": "query", "required": true, "schema": {"type": "string", "enum": ["all"]}}
	  ], "responses": {"204": {}}}}}}`
	s, err := openapi.Parse([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	op, _ := s.Operation("two")
	if got := fmt.Sprint(op.Constants); got != "map[action:test scope:all]" {
		t.Fatalf("constants = %s, want map[action:test scope:all]", got)
	}
}

// TestParse_ConditionalHeadersDropped: the If-* headers of an ETag route
// are no input; other headers are.
func TestParse_ConditionalHeadersDropped(t *testing.T) {
	op, _ := directionSpec(t).Operation("manifest")
	props := jsontree.Obj(t, op.InputSchema(), "properties")
	if len(props) != 1 || props["trace"] == nil {
		t.Fatalf("properties = %v, want only trace", keysOf(props))
	}
}

// TestParse_AgentsPaths: /agents/{id} sub-resources default their
// environment, /agents/{id} itself requires it, and a literal segment such
// as /agents/enroll has no environment at all.
func TestParse_AgentsPaths(t *testing.T) {
	s := directionSpec(t)
	sub, _ := s.Operation("create-key")
	if b := bindingOf(sub, openapi.EnvironmentProperty); b == nil || !b.EnvironmentDefault || b.Wire != "id" {
		t.Fatalf("sub-resource environment binding = %+v", b)
	}
	if slices.Contains(requiredOf(sub.InputSchema()), openapi.EnvironmentProperty) {
		t.Fatal("a sub-resource requires its environment")
	}
	enroll, _ := s.Operation("enroll")
	if bindingOf(enroll, openapi.EnvironmentProperty) != nil || !enroll.Public {
		t.Fatalf("enroll = %+v", enroll)
	}
	if b := bindingOf(enroll, "arcaneEnrollmentToken"); b == nil || b.Wire != "X-Arcane-Enrollment-Token" {
		t.Fatalf("enrollment token binding = %+v", b)
	}
	// An {id} that is not the environment's keeps its name: /agentsx/{id}
	// and /other/{id} are no environment routes.
	doc := `{"paths":{"/agentsx/{id}":{"get":{"operationId":"x","parameters":[{"name":"id","in":"path","required":true}]}},` +
		`"/other/{id}/sub":{"get":{"operationId":"y","parameters":[{"name":"id","in":"path","required":true}]}}}}`
	mini, err := openapi.Parse([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"x", "y"} {
		op, _ := mini.Operation(id)
		if bindingOf(op, "id") == nil || bindingOf(op, openapi.EnvironmentProperty) != nil {
			t.Errorf("%s: %+v", id, op.Bindings)
		}
	}
}

// TestParse_VendoredDocument_V3Constants: a required query parameter with
// one allowed value is a constant of its operation in Arcane's document.
func TestParse_VendoredDocument_V3Constants(t *testing.T) {
	s := mustSpec(t)
	constants := map[string]string{
		"activity-action": "cancel", "apns-device-action": "test", "containerRegistryAction": "test",
		"gitRepositoryAction": "test", "notification-settings-action": "test", "s3-destination-action": "test",
		"gitOpsSyncAction": "sync", "swarm-join-tokens-action": "rotate",
		"templateAction": "download", "regenerate-passkey-recovery-codes": "regenerate",
		"generate-system-backup-recovery-key": "generate",
	}
	n := 0
	for _, op := range s.Operations() {
		if len(op.Constants) == 0 {
			continue
		}
		n++
		if want, ok := constants[op.ID]; !ok || op.Constants["action"] != want || len(op.Constants) != 1 {
			t.Errorf("%s: constants %v, want action=%q", op.ID, op.Constants, want)
		}
	}
	if n != len(constants) {
		t.Errorf("%d operations with constants, want %d", n, len(constants))
	}
}

// TestParse_VendoredDocument_V3ReadOnlyInputs: readOnly fields leave the
// inputs, the row decoration is no body input, and a body environmentId
// that means something else stays.
func TestParse_VendoredDocument_V3ReadOnlyInputs(t *testing.T) {
	s := mustSpec(t)
	key, _ := s.Operation("create-api-key")
	props := jsontree.Obj(t, key.InputSchema(), "properties")
	for _, gone := range []string{"id", "createdAt", "keyPrefix", "kind", "isStatic", "isBootstrap"} {
		if _, ok := props[gone]; ok {
			t.Errorf("create-api-key offers the readOnly %q", gone)
		}
	}
	if _, ok := props["name"]; !ok {
		t.Error("create-api-key lost name")
	}
	// The row decoration of a listed entity (types.EnvironmentTag), readOnly
	// since v3.2.1, is no body input, so these bodies stay flattened beside
	// the path's environment.
	for _, id := range []string{"update-project", "create-volume", "create-swarm-secret", "ignore-vulnerability", "create-webhook"} {
		op, _ := s.Operation(id)
		if b := bindingOf(op, "body"); b != nil {
			t.Errorf("%s: whole body bound, want the body flattened", id)
		}
		if b := bindingOf(op, openapi.EnvironmentProperty); b == nil || b.In != openapi.InPath {
			t.Errorf("%s: environmentId binding = %+v, want the path's", id, b)
		}
		if bindingOf(op, "environmentName") != nil {
			t.Errorf("%s: environmentName offered", id)
		}
	}
	// A body environmentId that means something else stays an input.
	mapping, _ := s.Operation("create-oidc-role-mapping")
	if b := bindingOf(mapping, openapi.EnvironmentProperty); b == nil || b.In != openapi.InBody {
		t.Errorf("create-oidc-role-mapping environmentId = %+v, want the body's", b)
	}
	manifest, _ := s.Operation("get-permissions-manifest")
	if p := jsontree.Obj(t, manifest.InputSchema(), "properties"); len(p) != 0 {
		t.Errorf("get-permissions-manifest inputs = %v, want none", keysOf(p))
	}
}

// TestParse_VendoredDocument_V3FullRecordBodies: the S3 destination sync
// reads the ids and times Huma marks readOnly, so its records keep them,
// required by none.
func TestParse_VendoredDocument_V3FullRecordBodies(t *testing.T) {
	s := mustSpec(t)
	sync, _ := s.Operation("sync-s3-destinations")
	dest := jsontree.Obj(t, sync.InputSchema(), "$defs", "S3Destination", "properties")
	for _, kept := range []string{"id", "createdAt", "updatedAt"} {
		if _, ok := dest[kept]; !ok {
			t.Errorf("sync-s3-destinations lost the readOnly %q its handler reads", kept)
		}
	}
	if _, ok := dest["$schema"]; ok {
		t.Error("sync-s3-destinations offers $schema")
	}
	if req := requiredOf(jsontree.Obj(t, sync.InputSchema(), "$defs", "S3Destination")); slices.ContainsFunc(req, func(n string) bool {
		return n == "id" || n == "createdAt" || n == "secretConfigured"
	}) {
		t.Errorf("sync-s3-destinations requires readOnly fields %v, which Huma never requires of a request", req)
	}
}

// TestParse_FullRecordBody_KeepsWritableRequired: an operation whose body
// is a whole record (fullRecordBodies) keeps the readOnly fields, required
// by none, while a writable field stays required. Only readOnly on a
// field's own keys counts: one that reaches it through a $ref or an allOf
// only is no readOnly to Arcane's validator (Huma v2.41.0 validate.go
// takes the keyword before following the $ref and never reads allOf), so
// such a field stays required, as Arcane requires it.
func TestParse_FullRecordBody_KeepsWritableRequired(t *testing.T) {
	const doc = `{"openapi": "3.1.0", "paths": {"/agents/{id}/s3/sync": {"post": {"operationId": "sync-s3-destinations",
	  "parameters": [{"name": "id", "in": "path", "required": true, "schema": {"type": "string"}}],
	  "requestBody": {"required": true, "content": {"application/json": {"schema": {"$ref": "#/components/schemas/Sync"}}}}}}},
	 "components": {"schemas": {
	  "Stamp": {"type": "string", "readOnly": true},
	  "Sync": {"type": "object", "required": ["destinations", "revision"], "properties": {"destinations": {"type": "array", "items": {"$ref": "#/components/schemas/Dest"}}, "revision": REVISION}},
	  "Dest": {"type": "object", "required": ["id", "name"], "properties": {"id": ID, "name": {"type": "string"}}}}}}`
	for _, tt := range []struct{ name, revision, id, required, destRequired string }{
		{name: "own keys", revision: `{"type": "integer", "readOnly": true}`, id: `{"type": "string", "readOnly": true}`, required: "[destinations]", destRequired: "[name]"},
		{name: "beside the reference", revision: `{"$ref": "#/components/schemas/Stamp", "readOnly": true}`, id: `{"allOf": [{"$ref": "#/components/schemas/Stamp"}], "readOnly": true}`, required: "[destinations]", destRequired: "[name]"},
		{name: "by reference only", revision: `{"$ref": "#/components/schemas/Stamp"}`, id: `{"allOf": [{"$ref": "#/components/schemas/Stamp"}]}`, required: "[destinations revision]", destRequired: "[id name]"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			checkFullRecordBody(t, strings.NewReplacer("REVISION", tt.revision, "ID", tt.id).Replace(doc), tt.required, tt.destRequired)
		})
	}
}

func checkFullRecordBody(t *testing.T, doc, required, destRequired string) {
	t.Helper()
	s, err := openapi.Parse([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	op, _ := s.Operation("sync-s3-destinations")
	// The body's own fields are flattened into the input: the revision is
	// kept, destinations stays required.
	if _, ok := jsontree.Obj(t, op.InputSchema(), "properties")["revision"]; !ok {
		t.Error("the readOnly revision of a full record body was dropped")
	}
	if got := fmt.Sprint(requiredOf(op.InputSchema())); got != required {
		t.Errorf("input required = %s, want %s", got, required)
	}
	dest := jsontree.Obj(t, op.InputSchema(), "$defs", "Dest")
	if _, ok := jsontree.Obj(t, dest, "properties")["id"]; !ok {
		t.Error("the readOnly id of a full record was dropped")
	}
	if got := fmt.Sprint(requiredOf(dest)); got != destRequired {
		t.Errorf("Dest required = %s, want %s", got, destRequired)
	}
}

// TestParse_RootReadOnly_LeavesNoReadOnlyInput: readOnly marks a property
// the server owns. On the root of a request body or a parameter schema it
// names no property, and a flattened body already ignores it there. The
// input property that carries such a root (the whole "body", or the
// parameter) is still sent, so it keeps no readOnly of its own, whichever
// way the body is bound.
func TestParse_RootReadOnly_LeavesNoReadOnlyInput(t *testing.T) {
	const doc = `{"openapi": "3.1.0", "paths": {
	  "/whole": {"post": {"operationId": "whole", "requestBody": {"required": true, "content": {"application/json": {"schema": {"type": "string", "readOnly": true}}}}}},
	  "/collide/{name}": {"post": {"operationId": "collide",
	    "parameters": [{"name": "name", "in": "path", "required": true, "schema": {"type": "string"}}],
	    "requestBody": {"content": {"application/json": {"schema": {"type": "object", "readOnly": true, "properties": {"name": {"type": "string"}}}}}}}},
	  "/flat": {"post": {"operationId": "flat", "requestBody": {"content": {"application/json": {"schema": {"type": "object", "readOnly": true, "properties": {"name": {"type": "string"}}}}}}}},
	  "/ref": {"post": {"operationId": "ref", "requestBody": {"content": {"application/json": {"schema": {"$ref": "#/components/schemas/List", "readOnly": true}}}}}},
	  "/param": {"get": {"operationId": "param", "parameters": [{"name": "q", "in": "query", "required": true, "schema": {"type": "string", "readOnly": true}}]}}},
	 "components": {"schemas": {"List": {"type": "array", "items": {"type": "string"}}}}}`
	s, err := openapi.Parse([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		id, prop, in, required string
	}{
		{id: "whole", prop: "body", in: openapi.InBodyWhole, required: "[body]"},
		{id: "collide", prop: "body", in: openapi.InBodyWhole, required: "[name]"},
		{id: "flat", prop: "name", in: openapi.InBody, required: "[]"},
		{id: "ref", prop: "body", in: openapi.InBodyWhole, required: "[]"},
		{id: "param", prop: "q", in: openapi.InQuery, required: "[q]"},
	}
	for _, tt := range tests {
		t.Run(tt.id, func(t *testing.T) {
			op, _ := s.Operation(tt.id)
			if b := bindingOf(op, tt.prop); b == nil || b.In != tt.in {
				t.Fatalf("%s binding = %+v, want in %s", tt.prop, b, tt.in)
			}
			ps := jsontree.Obj(t, op.InputSchema(), "properties", tt.prop)
			if _, ok := ps["readOnly"]; ok {
				t.Errorf("input property %q keeps readOnly: %v", tt.prop, ps)
			}
			if got := fmt.Sprint(requiredOf(op.InputSchema())); got != tt.required {
				t.Errorf("required = %s, want %s", got, tt.required)
			}
		})
	}
	collide, _ := s.Operation("collide")
	if _, ok := jsontree.Obj(t, collide.InputSchema(), "properties", "body", "properties")["name"]; !ok {
		t.Error("the colliding body lost its writable name")
	}
}

// TestParse_RootWriteOnly_LeavesNoWriteOnlyOutput: writeOnly marks a
// property Arcane never returns. On the root of an array or scalar
// response, bare or under an envelope's data, it names no property, yet
// the output carries that value as its items or value property, which is
// the response itself and keeps no writeOnly of its own.
func TestParse_RootWriteOnly_LeavesNoWriteOnlyOutput(t *testing.T) {
	const doc = `{"openapi": "3.1.0", "paths": {
	  "/array": {"get": {"operationId": "array", "responses": {"200": {"content": {"application/json": {"schema": {"type": "array", "writeOnly": true, "items": {"type": "string"}}}}}}}},
	  "/scalar": {"get": {"operationId": "scalar", "responses": {"200": {"content": {"application/json": {"schema": {"type": "integer", "writeOnly": true}}}}}}},
	  "/ref": {"get": {"operationId": "ref", "responses": {"200": {"content": {"application/json": {"schema": {"$ref": "#/components/schemas/List", "writeOnly": true}}}}}}},
	  "/envelope": {"get": {"operationId": "envelope", "responses": {"200": {"content": {"application/json": {"schema": {"type": "object", "properties": {
	    "success": {"type": "boolean"}, "data": {"type": "array", "writeOnly": true, "items": {"type": "string"}}}}}}}}}}},
	 "components": {"schemas": {"List": {"type": "array", "items": {"type": "string"}}}}}`
	s, err := openapi.Parse([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct{ id, prop string }{
		{id: "array", prop: "items"},
		{id: "scalar", prop: "value"},
		{id: "ref", prop: "items"},
		{id: "envelope", prop: "items"},
	}
	for _, tt := range tests {
		t.Run(tt.id, func(t *testing.T) {
			op, _ := s.Operation(tt.id)
			ps := jsontree.Obj(t, op.OutputSchema(), "properties", tt.prop)
			if _, ok := ps["writeOnly"]; ok {
				t.Errorf("output property %q keeps writeOnly: %v", tt.prop, ps)
			}
		})
	}
}
