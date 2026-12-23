// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil_test

import (
	"context"
	"math"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/openapi"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

func validSpec() toolutil.ActionSpec {
	return toolutil.ActionSpec{
		ID: "container.list", Domain: "container", Action: "list", OperationID: "list-containers",
		Title: "List containers", Description: "List containers.",
		Operation:   &openapi.Operation{ID: "list-containers"},
		InputSchema: map[string]any{"type": "object"},
	}
}

func TestActionSpecValidate_Failures(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(s *toolutil.ActionSpec)
		want   string
	}{
		{"valid", func(*toolutil.ActionSpec) {}, ""},
		{"valid with handler only", func(s *toolutil.ActionSpec) {
			s.Operation = nil
			s.Handler = func(context.Context, *toolutil.Deps, *toolutil.ActionSpec, map[string]any) (*toolutil.Result, error) {
				return &toolutil.Result{}, nil
			}
		}, ""},
		{"no domain", func(s *toolutil.ActionSpec) { s.Domain, s.ID = "", "" }, "(unnamed): domain and action are required"},
		{"no action", func(s *toolutil.ActionSpec) { s.Action = "" }, "container.list: domain and action are required"},
		{"ID mismatch", func(s *toolutil.ActionSpec) { s.ID = "container.get" }, `ID must be "container.list"`},
		{"uppercase", func(s *toolutil.ActionSpec) { s.Domain, s.ID = "Container", "Container.list" }, "only lowercase letters"},
		{"hyphen", func(s *toolutil.ActionSpec) { s.Action, s.ID = "list-all", "container.list-all" }, "only lowercase letters"},
		{"two dots", func(s *toolutil.ActionSpec) { s.Action, s.ID = "list.all", "container.list.all" }, "exactly one dot"},
		{"no operation ID", func(s *toolutil.ActionSpec) { s.OperationID = "" }, "OperationID is required"},
		{"no title", func(s *toolutil.ActionSpec) { s.Title = "" }, "Title and Description are required"},
		{"no description", func(s *toolutil.ActionSpec) { s.Description = "" }, "Title and Description are required"},
		{"destructive not mutating", func(s *toolutil.ActionSpec) { s.Destructive = true }, "Destructive implies Mutating"},
		{"no operation nor handler", func(s *toolutil.ActionSpec) { s.Operation = nil }, "either Operation (generic executor) or Handler is required"},
		{"no input schema", func(s *toolutil.ActionSpec) { s.InputSchema = nil }, "InputSchema is required"},
		{"non-object schema", func(s *toolutil.ActionSpec) { s.InputSchema = map[string]any{"type": "array"} }, "InputSchema must be an object schema"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := validSpec()
			tt.mutate(&s)
			err := s.Validate()
			if tt.want == "" {
				if err != nil {
					t.Fatalf("Validate: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want containing %q", err, tt.want)
			}
		})
	}
}

func TestOverlayApply_RefinesFields(t *testing.T) {
	handler := func(context.Context, *toolutil.Deps, *toolutil.ActionSpec, map[string]any) (*toolutil.Result, error) {
		return &toolutil.Result{Text: "custom"}, nil
	}
	base := []toolutil.ActionSpec{
		{ID: "a.x", Title: "X", Description: "dx", Usage: "ux", Aliases: []string{"old"}, Mutating: true, Destructive: true, Idempotent: true},
		{ID: "a.y", Title: "Y", Description: "dy"},
	}
	o := toolutil.Overlay{
		"a.x": {
			Destructive: new(false), Mutating: new(true), Idempotent: new(false),
			Aliases: []string{"new"}, Tags: []string{"t"}, RelatedActions: []string{"a.y"},
		},
		"a.y": {
			Title: "Y2", Description: "dy2", Usage: "uy", Mutating: new(true),
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}}, Handler: handler,
		},
	}
	out, err := o.Apply(base)
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	x, y := out[0], out[1]
	// Zero values keep the generated value; pointers allow an explicit false.
	if x.Title != "X" || x.Description != "dx" || x.Usage != "ux" {
		t.Errorf("x text fields changed: %+v", x)
	}
	if x.Destructive || !x.Mutating || x.Idempotent {
		t.Errorf("x flags = mutating %v destructive %v idempotent %v", x.Mutating, x.Destructive, x.Idempotent)
	}
	if strings.Join(x.Aliases, ",") != "old,new" || strings.Join(x.Tags, ",") != "t" || strings.Join(x.RelatedActions, ",") != "a.y" {
		t.Errorf("x lists = %v %v %v", x.Aliases, x.Tags, x.RelatedActions)
	}
	type refined struct {
		title, description, usage                    string
		mutating, destructive, hasSchema, hasHandler bool
	}
	gotY := refined{y.Title, y.Description, y.Usage, y.Mutating, y.Destructive, y.InputSchema != nil, y.Handler != nil}
	if want := (refined{"Y2", "dy2", "uy", true, false, true, true}); gotY != want {
		t.Errorf("y = %+v, want %+v", gotY, want)
	}
	// The input slice is not modified.
	if base[1].Title != "Y" || base[0].Destructive != true {
		t.Errorf("Apply mutated its input: %+v", base)
	}
}

func TestOverlayApply_UnknownID_ReturnsError(t *testing.T) {
	o := toolutil.Overlay{"a.missing": {Title: "T"}}
	if _, err := o.Apply([]toolutil.ActionSpec{{ID: "a.x"}}); err == nil || !strings.Contains(err.Error(), `"a.missing", which is not a declared action`) {
		t.Fatalf("err = %v", err)
	}
	defer func() {
		if r := recover(); r == nil {
			t.Fatal("MustApply did not panic")
		}
	}()
	o.MustApply([]toolutil.ActionSpec{{ID: "a.x"}})
}

func TestOverlayMustApply_Valid_Returns(t *testing.T) {
	out := toolutil.Overlay{"a.x": {Title: "T"}}.MustApply([]toolutil.ActionSpec{{ID: "a.x"}})
	if out[0].Title != "T" {
		t.Fatalf("out = %+v", out)
	}
}

func TestJSONText_EncodableOrNot(t *testing.T) {
	tests := []struct {
		name   string
		v      any
		indent string
		want   string
	}{
		{"compact", map[string]any{"a": []int{1}, "h": "<&>"}, "", `{"a":[1],"h":"\u003c\u0026\u003e"}`},
		{"indented", map[string]any{"a": 1}, "  ", "{\n  \"a\": 1\n}"},
		{"not encodable", map[string]any{"c": math.Inf(1)}, "", "map[c:+Inf]"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := toolutil.JSONText(tt.v, tt.indent); got != tt.want {
				t.Fatalf("JSONText = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestSortedKeys(t *testing.T) {
	if got := toolutil.SortedKeys(map[string]int{"b": 1, "a": 2, "c": 3}); strings.Join(got, ",") != "a,b,c" {
		t.Fatalf("SortedKeys = %v", got)
	}
}

func TestValidateArgs_SchemaChecks(t *testing.T) {
	spec := opSpec(t, "get-image")
	tests := []struct {
		name string
		args map[string]any
		want string
	}{
		{"valid", map[string]any{"imageId": "x"}, ""},
		{"nil args missing required", nil, "invalid params for test.get_image"},
		{"wrong type", map[string]any{"imageId": 5}, "invalid params"},
		{"unknown property", map[string]any{"imageId": "x", "nope": 1}, "Accepted: environmentId, imageId."},
		{"unencodable", map[string]any{"imageId": make(chan int)}, "encode params"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := spec.ValidateArgs(tt.args)
			if tt.want == "" {
				if err != nil {
					t.Fatalf("ValidateArgs: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want containing %q", err, tt.want)
			}
		})
	}
}

// TestValidateArgs_HidesSecrets: a refused value that is, or may hold, a
// credential or a file's contents is never repeated, while the argument and
// the expected type are still named. Other values are shown as before.
func TestValidateArgs_HidesSecrets(t *testing.T) {
	const leak = "SUPERSECRET77"
	str := map[string]any{"type": "string"}
	spec := &toolutil.ActionSpec{ID: "a.b", InputSchema: map[string]any{
		"type": "object", "additionalProperties": false,
		"$defs": map[string]any{"credential": map[string]any{
			"type": "object", "additionalProperties": false, "required": []any{"token"},
			"properties": map[string]any{"token": str, "note": str, "properties": str, "mode": map[string]any{"type": "string", "enum": []any{"http", "ssh"}}},
		}},
		"properties": map[string]any{
			"limit":          map[string]any{"type": "integer"},
			"name":           str,
			"token":          str,
			"pin":            map[string]any{"type": "string", "maxLength": 3},
			"apiKey":         map[string]any{"type": "string", "maxLength": 3},
			"secretLong":     map[string]any{"type": "string", "minLength": 20},
			"secretLower":    map[string]any{"type": "string", "pattern": "^[a-z]+$"},
			"tokenMin":       map[string]any{"type": "integer", "minimum": 100},
			"tokenMax":       map[string]any{"type": "integer", "maximum": 5},
			"keys":           map[string]any{"type": "array", "items": str, "minItems": 2, "maxItems": 3},
			"composeContent": str,
			"credentials":    map[string]any{"type": "object", "additionalProperties": str},
			"repositories":   map[string]any{"type": "array", "items": map[string]any{"$ref": "#/$defs/credential"}},
			"nullableToken":  map[string]any{"type": []any{"string", "null"}},
			"either":         map[string]any{"anyOf": []any{map[string]any{"$ref": "#/$defs/credential"}, map[string]any{"type": "null"}}},
		},
	}}
	tests := []struct {
		name string
		args map[string]any
		want string
	}{
		{"a map sent as a string", map[string]any{"credentials": leak}, `/properties/credentials: type: the value has type "string", want "object" (not shown: it may be a credential). Accepted: `},
		{"an empty string for a map", map[string]any{"credentials": ""}, `/properties/credentials: type: the value has type "string", want "object" (not shown: it may be a credential)`},
		{"a value in the map", map[string]any{"credentials": map[string]any{"roleId": map[string]any{"v": leak}}}, `/properties/credentials/additionalProperties: type: the value has type "object", want "string"`},
		{"a token as an object", map[string]any{"token": map[string]any{"value": leak}}, `/properties/token: type: the value has type "object", want "string"`},
		{"a value that imitates the message", map[string]any{"token": []any{leak + ` has type "x", want "y"`, leak}}, `type: the value has type "array", want "string"`},
		{"several types accepted", map[string]any{"nullableToken": []any{leak}}, `the value has type "array", want one of "string, null"`},
		{"contents", map[string]any{"composeContent": map[string]any{"services": leak}}, `/properties/composeContent: type: the value has type "object", want "string"`},
		{"a credential over its length", map[string]any{"apiKey": leak}, "/properties/apiKey: the value does not fit maxLength 3 (not shown: it may be a credential)"},
		{"a credential under its length", map[string]any{"secretLong": leak}, "/properties/secretLong: the value does not fit minLength 20 (not shown"},
		{"a credential off its pattern", map[string]any{"secretLower": leak}, `/properties/secretLower: the value does not fit pattern "^[a-z]+$" (not shown`},
		{"a number under its minimum", map[string]any{"tokenMin": 77}, "/properties/tokenMin: the value does not fit minimum 100 (not shown"},
		{"a number over its maximum", map[string]any{"tokenMax": 77}, "/properties/tokenMax: the value does not fit maximum 5 (not shown"},
		{"too few items", map[string]any{"keys": []any{leak}}, "/properties/keys: the value does not fit minItems 2 (not shown"},
		{"too many items", map[string]any{"keys": []any{leak, "b", "c", "d"}}, "/properties/keys: the value does not fit maxItems 3 (not shown"},
		{"not an accepted value", map[string]any{"repositories": []any{map[string]any{"token": "t", "mode": leak}}}, `/$defs/credential/properties/mode: enum: the value is none of ["http","ssh"] (not shown`},
		{"a list sent as a JSON string", map[string]any{"repositories": `[{"token":"` + leak + `"}]`}, `/properties/repositories: type: the value has type "string", want "array" (not shown`},
		{"a list of JSON strings", map[string]any{"repositories": []any{`{"token":"` + leak + `"}`}}, `/$defs/credential: type: the value has type "string", want "object" (not shown`},
		{"a list sent as text that is no JSON", map[string]any{"repositories": "token: " + leak}, `/properties/repositories: type: the value has type "string", want "array" (not shown`},
		{"JSON with one under a plain argument", map[string]any{"limit": `{"password":"` + leak + `"}`}, `/properties/limit: type: the value has type "string", want "integer" (not shown`},
		{"a plain value that is a URL with a login", map[string]any{"pin": "https://bob:" + leak + "@h/x"}, "/properties/pin: the value does not fit maxLength 3 (not shown: it may be a credential)"},
		{"a URL with a login in a list", map[string]any{"name": []any{"https://bob:" + leak + "@h/x"}}, `/properties/name: type: the value has type "array", want "string" (not shown`},
		{"nested in a list", map[string]any{"repositories": []any{map[string]any{"token": []any{leak}}}}, `/$defs/credential/properties/token: type: the value has type "array", want "string"`},
		{"a list sent as an object", map[string]any{"repositories": map[string]any{"token": leak}}, `/properties/repositories: type: the value has type "object", want "array"`},
		{"an item holding one, deep in lists", map[string]any{"name": []any{[]any{map[string]any{"a": 1, "sshKey": leak}}}}, `/properties/name: type: the value has type "array", want "string"`},
		{"an item holding contents", map[string]any{"name": map[string]any{"a": map[string]any{"envContent": leak}}}, `the value has type "object", want "string"`},
		{"no alternative fits", map[string]any{"either": map[string]any{"token": []any{leak}}}, "/properties/either: the value does not fit the schema"},
		{"an unknown key beside one", map[string]any{"repositories": []any{map[string]any{"token": "t", leak: "x"}}}, "/$defs/credential: unexpected additional properties (not shown: it may be a credential), it accepts mode, note, properties, token. Accepted: "},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := spec.ValidateArgs(tt.args)
			if err == nil || !strings.Contains(err.Error(), tt.want) || !strings.HasPrefix(err.Error(), "invalid params for a.b: ") {
				t.Fatalf("err = %v, want containing %q", err, tt.want)
			}
			if strings.Contains(err.Error(), leak) {
				t.Fatalf("the value is shown: %v", err)
			}
		})
	}
	shown := []struct {
		name string
		args map[string]any
		want string
	}{
		{"a plain value", map[string]any{"name": 5}, `type: 5 has type "integer", want "string"`},
		{"a plain value over its length", map[string]any{"pin": "abcd"}, `maxLength: "abcd" contains 4`},
		{"a plain list", map[string]any{"name": []any{"x", map[string]any{"a": true}}}, `has type "array", want "string"`},
		{"a number sent as JSON text", map[string]any{"limit": "5"}, `type: 5 has type "string", want "integer"`},
		{"a key the schema requires", map[string]any{"repositories": []any{map[string]any{"note": "n"}, map[string]any{"token": "t"}}}, `required: missing properties: ["token"]`},
		{"an unknown argument", map[string]any{"token": "t", "nope": 1}, `unexpected additional properties ["nope"]`},
	}
	for _, tt := range shown {
		t.Run(tt.name, func(t *testing.T) {
			if err := spec.ValidateArgs(tt.args); err == nil || !strings.Contains(err.Error(), tt.want) || strings.Contains(err.Error(), "not shown") {
				t.Fatalf("err = %v, want containing %q", err, tt.want)
			}
		})
	}
}

func TestResolved_InvalidSchemas_ReturnError(t *testing.T) {
	tests := []struct {
		name   string
		schema map[string]any
		want   string
	}{
		{"undecodable", map[string]any{"type": 5}, "decode schema"},
		{"unencodable", map[string]any{"type": "object", "x": make(chan int)}, "encode schema"},
		{"unresolvable ref", map[string]any{"type": "object", "properties": map[string]any{"a": map[string]any{"$ref": "#/$defs/missing"}}}, "resolve input schema"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &toolutil.ActionSpec{ID: "a.b", InputSchema: tt.schema}
			if _, err := s.Resolved(); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("Resolved err = %v, want containing %q", err, tt.want)
			}
			if err := s.ValidateArgs(map[string]any{}); err == nil {
				t.Fatal("ValidateArgs succeeded on an invalid schema")
			}
		})
	}
}

func TestResolved_Cached(t *testing.T) {
	s := &toolutil.ActionSpec{ID: "a.b", InputSchema: map[string]any{"type": "object"}}
	r1, err1 := s.Resolved()
	r2, err2 := s.Resolved()
	if err1 != nil || err2 != nil || r1 != r2 {
		t.Fatalf("Resolved not cached: %p %p %v %v", r1, r2, err1, err2)
	}
}

func TestParamsHintAndRequiredParams(t *testing.T) {
	none := &toolutil.ActionSpec{InputSchema: map[string]any{"type": "object"}}
	if got := none.ParamsHint(); got != "This action takes no parameters." {
		t.Errorf("ParamsHint = %q", got)
	}
	typed := map[string]any{"required": []string{"a", "b"}}
	if got := toolutil.RequiredParams(typed); strings.Join(got, ",") != "a,b" {
		t.Errorf("RequiredParams([]string) = %v", got)
	}
	mixed := map[string]any{"required": []any{"a", 3}}
	if got := toolutil.RequiredParams(mixed); strings.Join(got, ",") != "a" {
		t.Errorf("RequiredParams([]any) = %v", got)
	}
	if got := toolutil.RequiredParams(map[string]any{}); got != nil {
		t.Errorf("RequiredParams(none) = %v", got)
	}
}

func TestAnnotations(t *testing.T) {
	a := toolutil.Annotations("T", true, false, true)
	if a.Title != "T" || !a.ReadOnlyHint || *a.DestructiveHint || !a.IdempotentHint || !*a.OpenWorldHint {
		t.Fatalf("annotations = %+v", a)
	}
}

func TestActionDescription(t *testing.T) {
	tests := []struct {
		name string
		spec *toolutil.ActionSpec
		want string
	}{
		{"read-only with env and related", &toolutil.ActionSpec{
			Description: " List containers ", Usage: "Use for X.", RelatedActions: []string{"container.get"},
			Operation:   &openapi.Operation{Bindings: []openapi.Binding{{Property: "environmentId", EnvironmentDefault: true}}},
			InputSchema: map[string]any{"properties": map[string]any{"environmentId": map[string]any{}}, "required": []any{"q"}},
		}, "List containers. Use for X. Required: q. environmentId defaults to the configured environment. Read-only. Related: container.get."},
		// An environmentId that is only a query filter (event.delete_all's)
		// is sent only when given: the description must not promise a default.
		{"environmentId filter without a default", &toolutil.ActionSpec{
			Description: "Delete every event.", Mutating: true, Destructive: true,
			Operation:   &openapi.Operation{Bindings: []openapi.Binding{{Property: "environmentId"}}},
			InputSchema: map[string]any{"properties": map[string]any{"environmentId": map[string]any{}}},
		}, "Delete every event. Destructive: requires confirm=true."},
		{
			"destructive", &toolutil.ActionSpec{Description: "Delete it.", Mutating: true, Destructive: true, InputSchema: map[string]any{}},
			"Delete it. Destructive: requires confirm=true.",
		},
		{"mutating", &toolutil.ActionSpec{Description: "Start it.", Mutating: true, InputSchema: map[string]any{}}, "Start it."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := toolutil.ActionDescription(tt.spec, "confirm"); got != tt.want {
				t.Fatalf("ActionDescription = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestListActionFinder(t *testing.T) {
	specs := map[string]*toolutil.ActionSpec{
		"container.list":    {ID: "container.list"},
		"template.list_all": {ID: "template.list_all"},
	}
	find := toolutil.ListActionFinder(func(id string) (*toolutil.ActionSpec, bool) {
		s, ok := specs[id]
		return s, ok
	})
	for domain, want := range map[string]string{"container": "container.list", "template": "template.list_all", "auth": ""} {
		if got := find(domain); got != want {
			t.Errorf("find(%q) = %q, want %q", domain, got, want)
		}
	}
}

type sampleInput struct {
	Name  string `json:"name" jsonschema:"The name."`
	Count int    `json:"count,omitempty"`
}

func TestSchemaForAndDecodeArgs(t *testing.T) {
	sch := toolutil.SchemaFor[sampleInput]()
	props, _ := sch["properties"].(map[string]any)
	if sch["type"] != "object" || props["name"] == nil {
		t.Fatalf("schema = %v", sch)
	}
	in, err := toolutil.DecodeArgs[sampleInput](map[string]any{"name": "n", "count": float64(2)})
	if err != nil || in.Name != "n" || in.Count != 2 {
		t.Fatalf("DecodeArgs = %+v, %v", in, err)
	}
	if _, err = toolutil.DecodeArgs[sampleInput](map[string]any{"count": "two"}); err == nil || !strings.Contains(err.Error(), "decode params") {
		t.Fatalf("type mismatch err = %v", err)
	}
	if _, err = toolutil.DecodeArgs[sampleInput](map[string]any{"x": make(chan int)}); err == nil || !strings.Contains(err.Error(), "encode params") {
		t.Fatalf("unencodable err = %v", err)
	}
}

func TestSchemaProperties_PresentOrMissing_ReturnsLiveMap(t *testing.T) {
	tests := []struct {
		name   string
		schema map[string]any
		want   int
	}{
		{"present", map[string]any{"properties": map[string]any{"a": true}}, 1},
		{"missing", map[string]any{"type": "object"}, 0},
		{"wrong type", map[string]any{"properties": []any{}}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			props := toolutil.SchemaProperties(tt.schema)
			if len(props) != tt.want {
				t.Fatalf("properties = %v, want %d entries", props, tt.want)
			}
			props["added"] = true
			if again := toolutil.SchemaProperties(tt.schema); again["added"] != true {
				t.Fatalf("schema = %v, want the returned map stored in it", tt.schema)
			}
		})
	}
}

func TestSchemaFor_Unreflectable_Panics(t *testing.T) {
	defer func() {
		if r := recover(); r == nil {
			t.Fatal("SchemaFor[chan int] did not panic")
		}
	}()
	toolutil.SchemaFor[chan int]()
}

func TestDepsEnvironment(t *testing.T) {
	tests := []struct {
		name, configured, id, want, wantErr string
	}{
		{"explicit", "0", "4", "4", ""},
		{"default", "2", "", "2", ""},
		{"none", "", "", "", "no default environment is configured"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := (&toolutil.Deps{EnvironmentID: tt.configured}).Environment(tt.id)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v", err)
				}
				return
			}
			if err != nil || got != tt.want {
				t.Fatalf("Environment = %q, %v; want %q", got, err, tt.want)
			}
		})
	}
}
