// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package openapi_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"

	"github.com/jmrplens/arcane-mcp/v3/api"
	"github.com/jmrplens/arcane-mcp/v3/internal/openapi"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/jsontree"
)

func mustSpec(t *testing.T) *openapi.Spec {
	t.Helper()
	s, err := openapi.Parse(api.OpenAPI)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	return s
}

func TestParse_VendoredDocument_EveryInputSchemaResolves(t *testing.T) {
	s := mustSpec(t)
	ops := s.Operations()
	if len(ops) < 400 {
		t.Fatalf("got %d operations, want the full Arcane surface (>400)", len(ops))
	}
	for _, op := range ops {
		t.Run(op.ID, func(t *testing.T) {
			raw, err := json.Marshal(op.InputSchema())
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			var sch jsonschema.Schema
			if err = json.Unmarshal(raw, &sch); err != nil {
				t.Fatalf("unmarshal into jsonschema.Schema: %v", err)
			}
			if _, err = sch.Resolve(nil); err != nil {
				t.Fatalf("Resolve: %v", err)
			}
		})
	}
}

func TestOperation_EnvironmentScoped_EnvironmentIDOptional(t *testing.T) {
	s := mustSpec(t)
	op, ok := s.Operation("list-containers")
	if !ok {
		t.Fatal("list-containers missing")
	}
	sch := op.InputSchema()
	props := jsontree.Obj(t, sch, "properties")
	if _, ok = props[openapi.EnvironmentProperty]; !ok {
		t.Fatalf("environmentId property missing: %v", props)
	}
	if req, hasRequired := sch["required"].([]any); hasRequired {
		for _, r := range req {
			if r == openapi.EnvironmentProperty {
				t.Fatal("environmentId must be optional on environment sub-resources")
			}
		}
	}
	var envBinding *openapi.Binding
	for i := range op.Bindings {
		if op.Bindings[i].Property == openapi.EnvironmentProperty {
			envBinding = &op.Bindings[i]
		}
	}
	if envBinding == nil || !envBinding.EnvironmentDefault || envBinding.Wire != "id" || envBinding.In != openapi.InPath {
		t.Fatalf("environment binding = %+v", envBinding)
	}
}

func TestOperation_EnvironmentCRUD_EnvironmentIDRequired(t *testing.T) {
	s := mustSpec(t)
	op, _ := s.Operation("deleteEnvironment")
	req, _ := op.InputSchema()["required"].([]any)
	found := false
	for _, r := range req {
		if r == openapi.EnvironmentProperty {
			found = true
		}
	}
	if !found {
		t.Fatalf("deleteEnvironment must require environmentId; required=%v", req)
	}
}

func TestOperation_JSONBody_Flattened(t *testing.T) {
	s := mustSpec(t)
	op, _ := s.Operation("create-network")
	props := jsontree.Obj(t, op.InputSchema(), "properties")
	if _, ok := props["body"]; ok {
		t.Fatalf("create-network body should be flattened, got body property")
	}
	if _, ok := props["name"]; !ok {
		t.Fatalf("create-network should expose name, got %v", keysOf(props))
	}
}

func TestOperation_Multipart_FileParts(t *testing.T) {
	s := mustSpec(t)
	op, _ := s.Operation("create-project")
	if op.BodyContentType != "multipart/form-data" {
		t.Fatalf("content type = %q", op.BodyContentType)
	}
	var files *openapi.Binding
	for i := range op.Bindings {
		if op.Bindings[i].Property == "files" {
			files = &op.Bindings[i]
		}
	}
	if files == nil || !files.File || !files.Array {
		t.Fatalf("files binding = %+v", files)
	}
}

func TestOperation_SessionOnly(t *testing.T) {
	s := mustSpec(t)
	op, _ := s.Operation("enable-passkey-mfa")
	if !op.SessionOnly {
		t.Fatal("enable-passkey-mfa accepts only Bearer sessions")
	}
	op, _ = s.Operation("list-containers")
	if op.SessionOnly || op.Public {
		t.Fatalf("list-containers: SessionOnly=%v Public=%v", op.SessionOnly, op.Public)
	}
}

func keysOf(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func bindingOf(op *openapi.Operation, prop string) *openapi.Binding {
	for i := range op.Bindings {
		if op.Bindings[i].Property == prop {
			return &op.Bindings[i]
		}
	}
	return nil
}

func TestOperation_HeaderAndCookieNames_CamelCased(t *testing.T) {
	s := mustSpec(t)
	tests := []struct {
		op, prop, in, wire string
	}{
		{"disable-passkey-mfa", "stepUpToken", openapi.InHeader, "X-Step-Up-Token"},
		{"pairEnvironment", "apiKey", openapi.InHeader, "X-API-Key"},
		{"dispatch-notification", "apiKey", openapi.InHeader, "X-API-Key"},
		{"job-action", "idempotencyKey", openapi.InHeader, "Idempotency-Key"},
		{"handle-oidc-callback", "oidcState", openapi.InCookie, "oidc_state"},
	}
	for _, tt := range tests {
		t.Run(tt.op+"/"+tt.prop, func(t *testing.T) {
			op, ok := s.Operation(tt.op)
			if !ok {
				t.Fatalf("%s missing", tt.op)
			}
			b := bindingOf(op, tt.prop)
			if b == nil || b.In != tt.in || b.Wire != tt.wire {
				t.Fatalf("binding = %+v, want %s %s", b, tt.in, tt.wire)
			}
			props := jsontree.Obj(t, op.InputSchema(), "properties")
			if _, ok = props[tt.prop]; !ok {
				t.Fatalf("schema lacks %q: %v", tt.prop, keysOf(props))
			}
		})
	}
}

func TestOperation_TransportHeaders_Excluded(t *testing.T) {
	s := mustSpec(t)
	transport := map[string]bool{"User-Agent": true, "Origin": true, "Host": true, "X-Forwarded-Host": true, "X-Forwarded-Proto": true}
	excluded := 0
	for _, op := range s.Operations() {
		for _, b := range op.Bindings {
			if b.In == openapi.InHeader && transport[b.Wire] {
				t.Errorf("%s exposes transport header %s as %q", op.ID, b.Wire, b.Property)
			}
		}
		props := jsontree.Obj(t, op.InputSchema(), "properties")
		for _, p := range []string{"userAgent", "origin", "host", "forwardedHost", "forwardedProto"} {
			// A field of the body may have such a name: the host of a saved
			// Git credential (Arcane v3.4.0).
			if b := bindingOf(op, p); b != nil && b.In == openapi.InBody {
				continue
			}
			if _, ok := props[p]; ok {
				t.Errorf("%s schema has %q", op.ID, p)
			}
		}
		if op.ID == "handle-oidc-callback" {
			excluded++
		}
	}
	if excluded != 1 {
		t.Fatal("handle-oidc-callback (which declares every transport header) not checked")
	}
}

func TestOperation_BodyFieldCollidesWithParameter_NestedUnderBody(t *testing.T) {
	s := mustSpec(t)
	op, _ := s.Operation("prune-images")
	if b := bindingOf(op, "dangling"); b == nil || b.In != openapi.InQuery {
		t.Fatalf("dangling binding = %+v, want the query parameter", b)
	}
	if b := bindingOf(op, "body"); b == nil || b.In != openapi.InBodyWhole {
		t.Fatalf("body binding = %+v", b)
	}
	body := jsontree.Obj(t, op.InputSchema(), "properties", "body")
	if body["$ref"] != "#/$defs/PruneImagesInputBody" || body["description"] != "Request body." {
		t.Fatalf("body schema = %v", body)
	}
	def := jsontree.Obj(t, op.InputSchema(), "$defs", "PruneImagesInputBody")
	if _, ok := jsontree.Obj(t, def, "properties")["$schema"]; ok {
		t.Fatal("$schema not stripped from the pulled definition")
	}
}

func TestOperation_NonObjectBody_RequiredWholeBody(t *testing.T) {
	s := mustSpec(t)
	op, _ := s.Operation("importGitOpsSyncs")
	if b := bindingOf(op, "body"); b == nil || b.In != openapi.InBodyWhole {
		t.Fatalf("body binding = %+v", b)
	}
	req, _ := op.InputSchema()["required"].([]any)
	if len(req) != 1 || req[0] != "body" {
		t.Fatalf("required = %v", req)
	}
}

func TestOperation_OctetStreamBody_ContentProperties(t *testing.T) {
	s := mustSpec(t)
	op, _ := s.Operation("upload-chunk")
	for _, p := range []string{openapi.FileContent, openapi.FileContentBase64} {
		if b := bindingOf(op, p); b == nil || b.In != openapi.InRaw {
			t.Fatalf("%s binding = %+v", p, b)
		}
	}
	if op.BodyContentType != "application/octet-stream" {
		t.Fatalf("content type = %q", op.BodyContentType)
	}
}

// collectRefs returns every $ref string in v.
func collectRefs(v any, out *[]string) {
	switch t := v.(type) {
	case map[string]any:
		for k, vv := range t {
			if s, ok := vv.(string); ok && k == "$ref" {
				*out = append(*out, s)
				continue
			}
			collectRefs(vv, out)
		}
	case []any:
		for _, vv := range t {
			collectRefs(vv, out)
		}
	}
}

func TestOperation_VendoredRefs_PointIntoDefs(t *testing.T) {
	s := mustSpec(t)
	for _, op := range s.Operations() {
		sch := op.InputSchema()
		defs, _ := sch["$defs"].(map[string]any)
		var refs []string
		collectRefs(sch, &refs)
		for _, r := range refs {
			name, ok := strings.CutPrefix(r, "#/$defs/")
			if !ok {
				t.Errorf("%s: $ref %q not rewritten", op.ID, r)
				continue
			}
			if _, defined := defs[name]; !defined {
				t.Errorf("%s: $ref %q has no definition", op.ID, r)
			}
		}
	}
}

func TestOperation_InputSchema_IsACopy(t *testing.T) {
	s := mustSpec(t)
	op, _ := s.Operation("list-containers")
	sch := op.InputSchema()
	jsontree.Obj(t, sch, "properties", "search")["description"] = "mutated"
	again := jsontree.Obj(t, op.InputSchema(), "properties", "search")
	if again["description"] == "mutated" {
		t.Fatal("InputSchema returned shared state")
	}
}

func TestSpec_Component_CopyAndMissing(t *testing.T) {
	s := mustSpec(t)
	c, ok := s.Component("PruneImagesInputBody")
	if !ok || c["type"] != "object" {
		t.Fatalf("Component = %v, %v", c, ok)
	}
	c["type"] = "mutated"
	if c2, _ := s.Component("PruneImagesInputBody"); c2["type"] != "object" {
		t.Fatal("Component returned shared state")
	}
	if _, ok = s.Component("NoSuchComponent"); ok {
		t.Fatal("missing component reported present")
	}
}

func TestDefault_ParsesOnce(t *testing.T) {
	a, err := openapi.Default(api.OpenAPI)
	if err != nil {
		t.Fatalf("Default: %v", err)
	}
	b, _ := openapi.Default([]byte("ignored after the first call"))
	if a != b {
		t.Fatal("Default parsed twice")
	}
}

func TestSpec_Operations_SortedByPathThenMethod(t *testing.T) {
	s := mustSpec(t)
	ops := s.Operations()
	for i := 1; i < len(ops); i++ {
		a, b := ops[i-1], ops[i]
		if a.Path > b.Path || (a.Path == b.Path && a.Method >= b.Method) {
			t.Fatalf("not sorted at %d: %s %s then %s %s", i, a.Method, a.Path, b.Method, b.Path)
		}
	}
}

// miniDoc is a minimal Huma-style document exercising the schema builder.
const miniDoc = `{
  "openapi": "3.1.0",
  "paths": {
    "/agents/{id}/trees/{treeId}": {
      "parameters": [{"name": "ignored", "in": "query"}],
      "put": {
        "operationId": "put-tree",
        "summary": "  Put a tree  ",
        "description": " Replaces it. ",
        "tags": ["Trees", "Other"],
        "parameters": [
          {"name": "id", "in": "path", "required": true, "schema": {"type": "string"}},
          {"name": "treeId", "in": "path", "required": true},
          {"name": "X-Arcane-Api-Token", "in": "header", "schema": {"type": "string"}},
          {"name": "session_id", "in": "cookie", "schema": {"type": "string"}}
        ],
        "requestBody": {"required": true, "content": {"application/json": {"schema": {"$ref": "#/components/schemas/TreeAlias"}}}},
        "responses": {
          "200": {"content": {"application/json": {"schema": {"$ref": "#/components/schemas/Node"}}}},
          "default": {"content": {"text/event-stream": {}}}
        },
        "security": [{"BearerAuth": []}, {"ApiKeyAuth": []}]
      }
    },
    "/agents/{id}": {
      "get": {
        "operationId": "watch-tree",
        "parameters": [{"name": "id", "in": "path", "required": true}],
        "responses": {"200": {"content": {"text/event-stream": {}}}},
        "security": [{"BearerAuth": []}]
      }
    },
    "/files": {
      "post": {
        "operationId": "upload-files",
        "requestBody": {"content": {"multipart/form-data": {"schema": {"$ref": "#/components/schemas/Upload"}}}},
        "responses": {"204": {}}
      }
    }
  },
  "components": {
    "schemas": {
      "TreeAlias": {"$ref": "#/components/schemas/Tree"},
      "Tree": {
        "type": ["object", "null"],
        "required": ["root"],
        "properties": {
          "$schema": {"type": "string", "readOnly": true},
          "root": {"$ref": "#/components/schemas/Node"},
          "label": {"type": "string"},
          "ghost": {"$ref": "#/components/schemas/Missing"}
        }
      },
      "Node": {
        "type": "object",
        "properties": {
          "$schema": {"type": "string"},
          "name": {"type": "string"},
          "children": {"type": ["array", "null"], "items": {"$ref": "#/components/schemas/Node"}}
        }
      },
      "Upload": {
        "type": "object",
        "required": ["file", "meta"],
        "properties": {
          "file": {"type": "string", "format": "binary", "description": "The archive."},
          "extra": {"type": "array", "items": {"type": "string", "contentMediaType": "application/octet-stream"}},
          "plain": {"type": "string", "contentMediaType": "application/octet-stream"},
          "meta": {"type": "string"},
          "tags": {"type": "array", "items": {"type": "string"}}
        }
      }
    }
  }
}`

func TestParse_MiniDocument_BuildsOperations(t *testing.T) {
	s, err := openapi.Parse([]byte(miniDoc))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if n := len(s.Operations()); n != 3 {
		t.Fatalf("operations = %d, want 3 (path-level parameters key skipped)", n)
	}
	op, _ := s.Operation("put-tree")
	if op.Method != http.MethodPut || op.Tag != "Trees" || op.Summary != "Put a tree" || op.Description != "Replaces it." {
		t.Fatalf("metadata = %+v", op)
	}
	if op.Public || op.SessionOnly || !op.JSONResponse || op.EventStream {
		t.Fatalf("flags: public=%v session=%v json=%v sse=%v (non-2xx responses must be ignored)", op.Public, op.SessionOnly, op.JSONResponse, op.EventStream)
	}
	checkTreeBindings(t, op)
	checkTreeSchema(t, op)

	watch, _ := s.Operation("watch-tree")
	if !watch.SessionOnly || !watch.EventStream || watch.JSONResponse {
		t.Fatalf("watch-tree flags = %+v", watch)
	}
	if b := bindingOf(watch, openapi.EnvironmentProperty); b == nil || b.EnvironmentDefault {
		t.Fatalf("environment's own route binding = %+v, want no default", b)
	}
	if req, _ := watch.InputSchema()["required"].([]any); fmt.Sprint(req) != "[environmentId]" {
		t.Fatalf("environment's own route required = %v", req)
	}
}

// checkTreeBindings checks the header, cookie and environment bindings of
// miniDoc's put-tree.
func checkTreeBindings(t *testing.T, op *openapi.Operation) {
	t.Helper()
	if b := bindingOf(op, "arcaneApiToken"); b == nil || b.Wire != "X-Arcane-Api-Token" {
		t.Fatalf("header binding = %+v", b)
	}
	if b := bindingOf(op, "sessionId"); b == nil || b.In != openapi.InCookie {
		t.Fatalf("cookie binding = %+v", b)
	}
	if b := bindingOf(op, openapi.EnvironmentProperty); b == nil || !b.EnvironmentDefault {
		t.Fatalf("environment binding = %+v", b)
	}
}

// checkTreeSchema checks the input schema of miniDoc's put-tree: its
// parameters, the flattened body and the definitions it references.
func checkTreeSchema(t *testing.T, op *openapi.Operation) {
	t.Helper()
	sch := op.InputSchema()
	props := jsontree.Obj(t, sch, "properties")
	if tree := jsontree.Obj(t, props, "treeId"); tree["type"] != "string" {
		t.Fatalf("schema-less parameter = %v, want string", tree)
	}
	// The aliased, nullable object body is flattened.
	for _, p := range []string{"root", "label", "ghost"} {
		if b := bindingOf(op, p); b == nil || b.In != openapi.InBody {
			t.Fatalf("%s binding = %+v", p, b)
		}
	}
	if _, ok := props["$schema"]; ok {
		t.Fatal("$schema offered as input")
	}
	req, _ := sch["required"].([]any)
	if fmt.Sprint(req) != "[treeId root]" {
		t.Fatalf("required = %v", req)
	}
	if jsontree.Obj(t, props, "root")["$ref"] != "#/$defs/Node" {
		t.Fatalf("root = %v", props["root"])
	}
	defs := jsontree.Obj(t, sch, "$defs")
	node := jsontree.Obj(t, defs, "Node")
	nodeProps := jsontree.Obj(t, node, "properties")
	if _, ok := nodeProps["$schema"]; ok {
		t.Fatal("$schema kept in a definition")
	}
	if items := jsontree.Obj(t, nodeProps, "children", "items"); items["$ref"] != "#/$defs/Node" {
		t.Fatalf("self reference = %v", items)
	}
	if missing, ok := defs["Missing"].(map[string]any); !ok || len(missing) != 0 {
		t.Fatalf("missing component def = %v, want empty placeholder", defs["Missing"])
	}
	// The whole thing must be a usable JSON Schema.
	raw, err := json.Marshal(sch)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var js jsonschema.Schema
	if err = json.Unmarshal(raw, &js); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if _, err = js.Resolve(nil); err != nil {
		t.Fatalf("Resolve: %v", err)
	}
}

func TestParse_MiniDocument_Multipart(t *testing.T) {
	s, err := openapi.Parse([]byte(miniDoc))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	op, _ := s.Operation("upload-files")
	if !op.Public || op.SessionOnly || op.JSONResponse || op.BodyContentType != "multipart/form-data" {
		t.Fatalf("flags = %+v", op)
	}
	want := map[string][2]bool{ // File, Array
		"file": {true, false}, "extra": {true, true}, "plain": {true, false}, "meta": {false, false}, "tags": {false, false},
	}
	for prop, w := range want {
		b := bindingOf(op, prop)
		if b == nil || b.In != openapi.InForm || b.Wire != prop || b.File != w[0] || b.Array != w[1] {
			t.Errorf("%s binding = %+v, want File=%v Array=%v", prop, b, w[0], w[1])
		}
	}
	props := jsontree.Obj(t, op.InputSchema(), "properties")
	file := jsontree.Obj(t, props, "file")
	if file["type"] != "object" || !strings.HasPrefix(jsontree.Str(t, file, "description"), "The archive.") {
		t.Fatalf("file schema = %v", file)
	}
	fileProps := jsontree.Obj(t, file, "properties")
	for _, p := range []string{openapi.FileName, openapi.FileContent, openapi.FileContentBase64} {
		if _, ok := fileProps[p]; !ok {
			t.Errorf("file object lacks %q", p)
		}
	}
	extra := jsontree.Obj(t, props, "extra")
	if extra["type"] != "array" || extra["description"] != "Files to upload." {
		t.Fatalf("extra schema = %v", extra)
	}
	if plain := jsontree.Obj(t, props, "plain"); plain["description"] == nil {
		t.Fatalf("plain schema = %v", plain)
	}
	if req, _ := op.InputSchema()["required"].([]any); fmt.Sprint(req) != "[file meta]" {
		t.Fatalf("required = %v", req)
	}
}

// A query parameter is exploded as OpenAPI says: its explode when the
// document gives one, true for the form style otherwise; a parameter in the
// path, a header or a cookie, whatever its explode, is not.
func TestParse_QueryExplode_FromTheDocumentOrTheFormDefault(t *testing.T) {
	doc := `{"paths":{"/x/{p}":{"get":{"operationId":"o","parameters":[
	  {"name":"p","in":"path","required":true,"explode":true},
	  {"name":"exploded","in":"query","explode":true,"schema":{"type":"array","items":{"type":"string"}}},
	  {"name":"joined","in":"query","explode":false,"schema":{"type":"array","items":{"type":"string"}}},
	  {"name":"formJoined","in":"query","style":"form","explode":false},
	  {"name":"formDefault","in":"query","style":"form"},
	  {"name":"bare","in":"query"},
	  {"name":"X-H","in":"header","explode":true},
	  {"name":"c","in":"cookie","style":"form","explode":true}
	]}}}}`
	s, err := openapi.Parse([]byte(doc))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	op, _ := s.Operation("o")
	want := map[string]bool{"p": false, "exploded": true, "joined": false, "formJoined": false, "formDefault": true, "bare": true, "h": false, "c": false}
	for prop, explode := range want {
		b := bindingOf(op, prop)
		if b == nil {
			t.Fatalf("no binding for %q in %+v", prop, op.Bindings)
		}
		if b.Explode != explode {
			t.Errorf("%s: Explode = %v, want %v", prop, b.Explode, explode)
		}
	}
}

// A required query parameter whose one allowed value is the empty string is
// no constant (an empty value would be sent on every call): it stays an
// input, bound like any other.
func TestParse_EmptySingleValueQuery_StaysAnInput(t *testing.T) {
	doc := `{"paths":{"/x":{"get":{"operationId":"o","parameters":[
	  {"name":"blank","in":"query","required":true,"schema":{"type":"string","enum":[""]}}
	]}}}}`
	s, err := openapi.Parse([]byte(doc))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	op, _ := s.Operation("o")
	if op.Constants != nil {
		t.Fatalf("constants = %v, want none", op.Constants)
	}
	if b := bindingOf(op, "blank"); b == nil || b.In != openapi.InQuery {
		t.Fatalf("binding = %+v, want the query input", b)
	}
}

// Every array query parameter of the vendored document is bound as Arcane
// v3.2.1 reads it: the fields tagged explode in its Go source (event type,
// quadlet name and status, project.action services) one value per element,
// the pod stats names comma-joined. A new one fails here until it is added.
func TestParse_VendoredArrayQueryParameters_Explode(t *testing.T) {
	want := map[string]bool{
		"listRecentEnvironmentEvents type": true,
		"list-podman-quadlets name":        true,
		"list-podman-quadlets status":      true,
		"project-action services":          true,
		"get-podman-pod-stats names":       false,
		"search-resources environments":    false,
		"search-resources types":           false,
	}
	got := map[string]bool{}
	for _, op := range mustSpec(t).Operations() {
		props, _ := op.InputSchema()["properties"].(map[string]any)
		for _, b := range op.Bindings {
			if b.In != openapi.InQuery {
				continue
			}
			prop, _ := props[b.Property].(map[string]any)
			if !strings.Contains(fmt.Sprint(prop["type"]), "array") {
				continue // Huma says explode false for a scalar, which changes nothing
			}
			got[op.ID+" "+b.Wire] = b.Explode
		}
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("array query parameters = %v, want %v", got, want)
	}
}

func TestParse_InvalidDocuments_ReturnError(t *testing.T) {
	op := func(path, method, body string) string {
		return `{"paths":{"` + path + `":{"` + method + `":` + body + `}}}`
	}
	tests := []struct {
		name string
		doc  string
		want string
	}{
		{"bad json", `{"paths":`, "decode document"},
		{"operation not an object", op("/x", "get", `"nope"`), "decode GET /x"},
		{"missing operationId", op("/x", "get", `{"summary":"s"}`), "GET /x has no operationId"},
		{"duplicate operationId", `{"paths":{"/a":{"get":{"operationId":"dup"}},"/b":{"get":{"operationId":"dup"}}}}`, `duplicate operationId "dup"`},
		{"unsupported body", op("/x", "post", `{"operationId":"o","requestBody":{"content":{"text/plain":{}}}}`), "unsupported request body types [text/plain]"},
		{"duplicate parameter", op("/x/{a}", "get", `{"operationId":"o","parameters":[{"name":"a","in":"path"},{"name":"a","in":"query"}]}`), `input property "a" declared twice`},
		{"multipart field collides", op("/x/{meta}", "post", `{"operationId":"o","parameters":[{"name":"meta","in":"path"}],"requestBody":{"content":{"multipart/form-data":{"schema":{"type":"object","properties":{"meta":{"type":"string"}}}}}}}`), `input property "meta" declared twice`},
		{"body property collides with body", op("/x", "post", `{"operationId":"o","parameters":[{"name":"body","in":"query"}],"requestBody":{"content":{"application/json":{"schema":{"type":"string"}}}}}`), `input property "body" declared twice`},
		{"raw body collides", op("/x", "put", `{"operationId":"o","parameters":[{"name":"content","in":"query"}],"requestBody":{"content":{"application/octet-stream":{}}}}`), `input property "content" declared twice`},
		{"raw body base64 collides", op("/x", "put", `{"operationId":"o","parameters":[{"name":"contentBase64","in":"query"}],"requestBody":{"content":{"application/octet-stream":{}}}}`), `input property "contentBase64" declared twice`},
		{"query style spaceDelimited", op("/x", "get", `{"operationId":"o","parameters":[{"name":"ids","in":"query","style":"spaceDelimited","schema":{"type":"array","items":{"type":"string"}}}]}`), `openapi: o: query parameter "ids" has style "spaceDelimited", only form is supported`},
		{"query style deepObject", op("/x", "get", `{"operationId":"o","parameters":[{"name":"f","in":"query","style":"deepObject","explode":true}]}`), `query parameter "f" has style "deepObject"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := openapi.Parse([]byte(tt.doc))
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want containing %q", err, tt.want)
			}
		})
	}
}

func TestIsRawBody(t *testing.T) {
	for ct, want := range map[string]bool{
		"application/octet-stream": true, "application/zip": true,
		"application/json": false, "multipart/form-data": false, "text/plain": false, "": false,
	} {
		if got := openapi.IsRawBody(ct); got != want {
			t.Errorf("IsRawBody(%q) = %v, want %v", ct, got, want)
		}
	}
}

// Every raw body type takes its bytes as content or contentBase64 and keeps
// the type to send them under, and JSON wins when an operation takes both.
func TestParse_RawBodies(t *testing.T) {
	for _, ct := range []string{"application/octet-stream", "application/zip"} {
		doc := `{"paths":{"/x":{"post":{"operationId":"raw","requestBody":{"required":true,"content":{"` + ct + `":{"schema":{"type":"string","format":"binary"}}}}},
		  "put":{"operationId":"both","requestBody":{"content":{"` + ct + `":{},"application/json":{"schema":{"type":"string"}}}}}}}}`
		s, err := openapi.Parse([]byte(doc))
		if err != nil {
			t.Fatalf("%s: Parse: %v", ct, err)
		}
		op, _ := s.Operation("raw")
		if op.BodyContentType != ct || !op.BodyRequired {
			t.Errorf("%s: body type = %q, required %v", ct, op.BodyContentType, op.BodyRequired)
		}
		for _, name := range []string{openapi.FileContent, openapi.FileContentBase64} {
			if b := bindingOf(op, name); b == nil || b.In != openapi.InRaw {
				t.Errorf("%s: %s binding = %+v, want a raw body", ct, name, b)
			}
			jsontree.Obj(t, op.InputSchema(), "properties", name)
		}
		if both, _ := s.Operation("both"); both.BodyContentType != "application/json" {
			t.Errorf("%s beside JSON: body type = %q, want JSON", ct, both.BodyContentType)
		}
	}
	s, err := openapi.Parse([]byte(`{"paths":{"/x":{"post":{"operationId":"either","requestBody":{"content":{"application/zip":{},"application/octet-stream":{}}}}}}}`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if op, _ := s.Operation("either"); op.BodyContentType != "application/octet-stream" {
		t.Errorf("both raw types: body type = %q, want the plain stream", op.BodyContentType)
	}
}

func TestParse_BodyEdgeCases(t *testing.T) {
	doc := `{"paths":{
	  "/a/{name}": {"post": {"operationId": "collide", "parameters": [{"name": "name", "in": "path", "required": true}],
	    "requestBody": {"content": {"application/json": {"schema": {"type": "object", "description": "Keep me.", "properties": {"name": {"type": "string"}}}}}}}},
	  "/b": {"post": {"operationId": "empty-object", "requestBody": {"content": {"application/json": {"schema": {"type": "object"}}}}}},
	  "/c": {"post": {"operationId": "loop", "requestBody": {"content": {"application/json": {"schema": {"$ref": "#/components/schemas/L1"}}}}}},
	  "/e": {"post": {"operationId": "missing-ref", "requestBody": {"content": {"application/json": {"schema": {"$ref": "#/components/schemas/Nope"}}}}}},
	  "/d": {"post": {"operationId": "foreign-ref", "requestBody": {"content": {"application/json": {"schema": {"$ref": "https://example.com/s.json"}}}}}},
	  "/f": {"post": {"operationId": "no-schema", "requestBody": {"content": {"application/json": {}}}}}
	},
	"components": {"schemas": {"L1": {"$ref": "#/components/schemas/L2"}, "L2": {"$ref": "#/components/schemas/L1"}}}}`
	s, err := openapi.Parse([]byte(doc))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	for id, wantDesc := range map[string]string{"collide": "Keep me.", "empty-object": "Request body.", "loop": "Request body.", "foreign-ref": "Request body.", "missing-ref": "Request body.", "no-schema": "Request body."} {
		op, _ := s.Operation(id)
		b := bindingOf(op, "body")
		if b == nil || b.In != openapi.InBodyWhole {
			t.Errorf("%s: body binding = %+v", id, b)
			continue
		}
		body := jsontree.Obj(t, op.InputSchema(), "properties", "body")
		if body["description"] != wantDesc {
			t.Errorf("%s: description = %v, want %q", id, body["description"], wantDesc)
		}
		if req, _ := op.InputSchema()["required"].([]any); id != "collide" && len(req) != 0 {
			t.Errorf("%s: optional body marked required: %v", id, req)
		}
	}
}

func TestParse_Security_PublicAndInherited(t *testing.T) {
	const doc = `{
  "security": [{"BearerAuth": []}, {"ApiKeyAuth": []}],
  "paths": {
    "/inherits": {"get": {"operationId": "inherits", "responses": {"200": {}}}},
    "/null": {"get": {"operationId": "null-security", "security": null, "responses": {"200": {}}}},
    "/public": {"get": {"operationId": "public", "security": [], "responses": {"200": {}}}},
    "/optional": {"get": {"operationId": "optional", "security": [{}, {"BearerAuth": []}], "responses": {"200": {}}}},
    "/session": {"get": {"operationId": "session", "security": [{"BearerAuth": []}], "responses": {"200": {}}}}
  }
}`
	s, err := openapi.Parse([]byte(doc))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	tests := []struct {
		id              string
		public, session bool
	}{
		{"inherits", false, false},
		{"null-security", false, false},
		{"public", true, false},
		{"optional", true, false},
		{"session", false, true},
	}
	for _, tt := range tests {
		t.Run(tt.id, func(t *testing.T) {
			op, _ := s.Operation(tt.id)
			if op.Public != tt.public || op.SessionOnly != tt.session {
				t.Fatalf("Public=%v SessionOnly=%v, want %v %v", op.Public, op.SessionOnly, tt.public, tt.session)
			}
		})
	}
}

func TestOperation_Public_Vendored(t *testing.T) {
	s := mustSpec(t)
	for id, want := range map[string]bool{
		"login": true, "health-check": true, "get-public-settings": true, "pairEnvironment": true,
		// No security of their own: Arcane's document-level requirement applies.
		"listTemplatesPaginated": false, "list-system-backups": false, "dispatch-notification": false,
		"list-containers": false,
	} {
		op, ok := s.Operation(id)
		if !ok || op.Public != want {
			t.Errorf("%s: Public = %v, want %v", id, ok && op.Public, want)
		}
	}
}

// TestParse_HeadOperations_Kept reads Arcane's two HEAD operations: the
// Docker ping of an environment and the HEAD twin of the health check. They
// declare no response content, so they stream nothing and return no JSON.
func TestParse_HeadOperations_Kept(t *testing.T) {
	s := mustSpec(t)
	for id, want := range map[string]struct {
		path   string
		public bool
	}{
		"system-health":     {"/agents/{id}/system/health", false},
		"health-check-head": {"/health", true},
	} {
		op, ok := s.Operation(id)
		if !ok {
			t.Fatalf("%s not parsed", id)
		}
		if op.Method != http.MethodHead || op.Path != want.path || op.Public != want.public || op.JSONResponse || op.EventStream {
			t.Errorf("%s = %s %s public=%v json=%v stream=%v", id, op.Method, op.Path, op.Public, op.JSONResponse, op.EventStream)
		}
	}
	// A HEAD sorts with its path, after a GET of the same path; methods
	// Arcane does not serve are skipped.
	doc := `{"paths":{"/h":{"get":{"operationId":"g"},"head":{"operationId":"h"},"options":{"operationId":"o"},"trace":{"operationId":"t"}}}}`
	mini, err := openapi.Parse([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, op := range mini.Operations() {
		got = append(got, op.Method+" "+op.ID)
	}
	if strings.Join(got, ",") != "GET g,HEAD h" {
		t.Errorf("operations = %v, want GET g then HEAD h (OPTIONS and TRACE are not Arcane's)", got)
	}
}
