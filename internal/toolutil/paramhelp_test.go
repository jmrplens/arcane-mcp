// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/openapi"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// known knows the actions the help text of these tests and the common
// descriptions name, and the domains x, container and s3_destination.
var known = toolutil.HelpCatalog{
	Action: func(id string) bool {
		return slices.Contains([]string{"x.list", "x.get", "job.list", "job.list_runs", "user.list", "user.create"}, id)
	},
	Domain: func(d string) bool { return d == "x" || d == "container" || d == "s3_destination" },
}

func helpSpec() *toolutil.ActionSpec {
	return &toolutil.ActionSpec{
		ID: "x.y",
		InputSchema: map[string]any{"type": "object", "properties": map[string]any{
			"id":     map[string]any{"type": "string"},
			"search": map[string]any{"type": "string"},
			"limit":  map[string]any{"type": "integer", "description": "Arcane's own page size, 1 or more.", "minimum": 1},
			"order":  map[string]any{"type": "string", "enum": []any{"asc", "desc"}},
			"tags":   map[string]any{"type": []any{"null", "array"}, "items": map[string]any{"type": "string"}},
			"n":      map[string]any{"type": "number"},
			"on":     map[string]any{"type": "boolean"},
			"obj":    map[string]any{"type": "object"},
			"free":   map[string]any{},
			"odd":    "not a schema",
		}},
	}
}

// nestedSpec has nested objects, an array of objects, a map of objects and
// a $defs schema two paths share.
func nestedSpec() *toolutil.ActionSpec {
	return &toolutil.ActionSpec{
		ID: "x.y",
		InputSchema: map[string]any{
			"type": "object", "additionalProperties": false, "required": []any{"config"},
			"properties": map[string]any{
				"config": map[string]any{"type": "object", "required": []any{"name"}, "properties": map[string]any{
					"name":   map[string]any{"type": "string", "minLength": 3},
					"policy": map[string]any{"$ref": "#/$defs/Policy"},
				}},
				"mounts": map[string]any{"type": "array", "items": map[string]any{"$ref": "#/$defs/Mount"}},
				"extra":  map[string]any{"type": "array", "items": map[string]any{"$ref": "#/$defs/Mount"}},
				"labels": map[string]any{"type": "object", "additionalProperties": map[string]any{
					"type": "object", "properties": map[string]any{"value": map[string]any{"type": "string"}},
				}},
			},
			"$defs": map[string]any{
				"Policy": map[string]any{"type": "object", "description": "Arcane's policy.", "properties": map[string]any{
					"maxRetries": map[string]any{"type": "integer", "minimum": 0},
				}},
				"Mount": map[string]any{"type": "object", "properties": map[string]any{
					"type": map[string]any{"type": "string", "enum": []any{"bind", "volume"}},
				}},
			},
		},
	}
}

func prop(t *testing.T, s *toolutil.ActionSpec, name string) map[string]any {
	t.Helper()
	p, ok := toolutil.SchemaProperties(s.InputSchema)[name].(map[string]any)
	if !ok {
		t.Fatalf("no property %s", name)
	}
	return p
}

func TestApplyParamHelp_NotesAndDefaults(t *testing.T) {
	s := helpSpec()
	original := s.InputSchema
	s.ParamNotes = map[string]toolutil.ParamNote{
		"id":    {Description: "ID of the thing, from `x.list`.", Example: "0b6f2c1e"},
		"order": {Description: "Direction of the sort, newest first with desc.", Example: "desc"},
		"limit": {Description: "Overrides Arcane's own description.", Example: 5},
		"tags":  {Description: "Labels the thing carries, any order.", Example: []string{"web"}},
		"n":     {Description: "Ratio between the two sizes.", Example: 1.5},
		"on":    {Description: "Whether the switch is turned on.", Example: true},
		"obj":   {Description: "Options passed through to Docker.", Example: map[string]any{"k": 1}},
		"free":  {Description: "Anything Arcane stores as given.", Example: 3},
	}
	defaults := map[string]string{"search": "Default search text.", "limit": "Default limit.", "id": "Default id."}
	if err := s.ApplyParamHelp(defaults, known); err != nil {
		t.Fatalf("ApplyParamHelp: %v", err)
	}
	for name, want := range map[string]string{
		"id": "ID of the thing, from `x.list`.", "limit": "Overrides Arcane's own description.", "search": "Default search text.",
		"order": "Direction of the sort, newest first with desc.",
	} {
		if got := prop(t, s, name)["description"]; got != want {
			t.Errorf("%s description = %v, want %q", name, got, want)
		}
	}
	if ex, _ := prop(t, s, "id")["examples"].([]any); len(ex) != 1 || ex[0] != "0b6f2c1e" {
		t.Errorf("id examples = %v", ex)
	}
	if ex, _ := prop(t, s, "tags")["examples"].([]any); len(ex) != 1 || fmt.Sprint(ex[0]) != "[web]" {
		t.Errorf("tags examples = %v", ex)
	}
	if _, has := prop(t, s, "search")["examples"]; has {
		t.Error("a property without a note has examples")
	}
	// The schema the spec had is not changed: it may be shared.
	if d := prop(t, &toolutil.ActionSpec{InputSchema: original}, "id")["description"]; d != nil {
		t.Errorf("the original schema was changed: %v", d)
	}
	// An Arcane description is kept when there is no note.
	s2 := helpSpec()
	if err := s2.ApplyParamHelp(defaults, known); err != nil {
		t.Fatal(err)
	}
	if got := prop(t, s2, "limit")["description"]; got != "Arcane's own page size, 1 or more." {
		t.Errorf("limit = %v, want Arcane's own description", got)
	}
	if got := prop(t, s2, "id")["description"]; got != "Default id." {
		t.Errorf("id = %v, want the default", got)
	}
}

func TestApplyParamHelp_NestedNotes(t *testing.T) {
	s := nestedSpec()
	original := s.InputSchema
	s.ParamNotes = map[string]toolutil.ParamNote{
		"config.name":              {Description: "Name of the configuration, 3 characters or more.", Example: "nightly"},
		"config.policy":            {Description: "Retry policy applied when a run fails.", Example: map[string]any{"maxRetries": 2}},
		"mounts[].type":            {Description: "Kind of mount: a host path or a named volume.", Example: "bind"},
		"labels{}.value":           {Description: "Text stored under the label's key."},
		"config.policy.maxRetries": {Description: "Attempts after the first failure, 0 for none.", Example: 3},
	}
	if err := s.ApplyParamHelp(map[string]string{"name": "Default name, never nested."}, known); err != nil {
		t.Fatalf("ApplyParamHelp: %v", err)
	}
	byPath := map[string]toolutil.SchemaParam{}
	for _, p := range toolutil.SchemaParams(s.InputSchema) {
		byPath[p.Path] = p
	}
	for path, want := range map[string]string{
		"config.name":              "Name of the configuration, 3 characters or more.",
		"config.policy":            "Retry policy applied when a run fails.",
		"mounts[].type":            "Kind of mount: a host path or a named volume.",
		"extra[].type":             "Kind of mount: a host path or a named volume.", // the same $defs property
		"labels{}.value":           "Text stored under the label's key.",
		"config.policy.maxRetries": "Attempts after the first failure, 0 for none.",
	} {
		if got := byPath[path].Prop["description"]; got != want {
			t.Errorf("%s description = %v, want %q", path, got, want)
		}
	}
	if ex, _ := byPath["config.policy.maxRetries"].Prop["examples"].([]any); len(ex) != 1 || ex[0] != float64(3) {
		t.Errorf("maxRetries examples = %v", ex)
	}
	// The note on the $ref property stays on the reference, the $defs
	// schema keeps Arcane's description.
	if got := byPath["config.policy"].Target["description"]; got != "Arcane's policy." {
		t.Errorf("the $defs schema's description = %v", got)
	}
	// The original schema, and its $defs, are not changed.
	for _, p := range toolutil.SchemaParams(original) {
		if d, has := p.Prop["description"]; has && p.Path != "config.policy" {
			t.Errorf("the original %s was changed: %v", p.Path, d)
		}
		if _, has := p.Prop["examples"]; has {
			t.Errorf("the original %s got examples", p.Path)
		}
	}
	if _, has := byPath["config.name"].Prop["description"]; !has {
		t.Fatal("no description")
	}
}

// TestApplyParamHelp_NoteNeverLeaksAcrossActions applies a note to one
// action of two that share one schema (with its $defs) and holds the other
// to Arcane's text.
func TestApplyParamHelp_NoteNeverLeaksAcrossActions(t *testing.T) {
	shared := nestedSpec().InputSchema
	a := &toolutil.ActionSpec{ID: "x.a", InputSchema: shared, ParamNotes: map[string]toolutil.ParamNote{
		"mounts[].type": {Description: "Kind of mount: a host path or a named volume."},
	}}
	b := &toolutil.ActionSpec{ID: "x.b", InputSchema: shared}
	for _, s := range []*toolutil.ActionSpec{a, b} {
		if err := s.ApplyParamHelp(nil, known); err != nil {
			t.Fatal(err)
		}
	}
	if got := toolutil.UndescribedParams(a.InputSchema); strings.Contains(strings.Join(got, ","), "type") {
		t.Errorf("x.a still lacks the note: %v", got)
	}
	if got := toolutil.UndescribedParams(b.InputSchema); !slices.Contains(got, "extra[].type") {
		t.Errorf("x.b got x.a's note: undescribed = %v", got)
	}
}

func TestApplyParamHelp_Refusals(t *testing.T) {
	const ok = "A description long enough to pass."
	tests := []struct {
		name string
		spec func() *toolutil.ActionSpec
		note map[string]toolutil.ParamNote
		want string
	}{
		{"unknown parameter", helpSpec, map[string]toolutil.ParamNote{"nope": {Description: ok}}, `x.y: ParamNotes describes "nope", which is not a parameter of the action (it takes free, id, limit, n, obj, on, order, search, tags)`},
		{"not a schema", helpSpec, map[string]toolutil.ParamNote{"odd": {Description: ok}}, `ParamNotes describes "odd", which is not a parameter`},
		{"unknown nested parameter", nestedSpec, map[string]toolutil.ParamNote{"config.nope": {Description: ok}}, `"config.nope", which is not a parameter of the action (it takes config.name, config.policy)`},
		{"unknown parent", nestedSpec, map[string]toolutil.ParamNote{"nope.x": {Description: ok}}, `(it takes config, extra, labels, mounts)`},
		{"array path without []", nestedSpec, map[string]toolutil.ParamNote{"mounts.type": {Description: ok}}, `"mounts.type", which is not a parameter`},
		{"two notes on one $defs property", nestedSpec, map[string]toolutil.ParamNote{"mounts[].type": {Description: ok}, "extra[].type": {Description: ok}}, "x.y: ParamNotes[mounts[].type] describes the same property as ParamNotes[extra[].type] (a shared $defs schema): write one note"},
		{"empty description", helpSpec, map[string]toolutil.ParamNote{"n": {Description: "  "}}, "x.y: ParamNotes[n].Description is empty"},
		{"semicolon", helpSpec, map[string]toolutil.ParamNote{"n": {Description: "a ratio between sizes; b"}}, "ParamNotes[n].Description holds ';'"},
		{"non-ASCII", helpSpec, map[string]toolutil.ParamNote{"n": {Description: "a ratio between sizes caf\u00e9"}}, "ParamNotes[n].Description holds 'é': served text is printable ASCII (D47)"},
		{"control character", helpSpec, map[string]toolutil.ParamNote{"n": {Description: "a ratio between\nsizes"}}, `holds '\n'`},
		{"DEL", helpSpec, map[string]toolutil.ParamNote{"n": {Description: "a ratio between\x7fsizes"}}, `holds '\x7f'`},
		{"too short", helpSpec, map[string]toolutil.ParamNote{"n": {Description: "The ratio used."}}, "ParamNotes[n].Description is 15 characters: write at least 20"},
		{"name restated", helpSpec, map[string]toolutil.ParamNote{"search": {Description: "The search parameter value."}}, "ParamNotes[search].Description only restates the name search"},
		{"ID without its action", helpSpec, map[string]toolutil.ParamNote{"id": {Description: "Identifier of the thing to read."}}, "ParamNotes[id].Description does not name the action that produces the ID id"},
		{"ID naming an unknown action", helpSpec, map[string]toolutil.ParamNote{"id": {Description: "ID of the thing, from `x.nope`."}}, `ParamNotes[id].Description names "x.nope", which is not an action`},
		{"note on environmentId", func() *toolutil.ActionSpec {
			s := helpSpec()
			toolutil.SchemaProperties(s.InputSchema)["environmentId"] = map[string]any{"type": "string", "description": "the server's"}
			s.Operation = &openapi.Operation{Bindings: []openapi.Binding{{Property: "environmentId", EnvironmentDefault: true}}}
			return s
		}, map[string]toolutil.ParamNote{"environmentId": {Description: "ID of the environment, from `x.list`."}}, "x.y: ParamNotes describes environmentId, whose description the server writes"},
		{"ExternalID on an ID named after a domain", func() *toolutil.ActionSpec {
			s := helpSpec()
			toolutil.SchemaProperties(s.InputSchema)["s3DestinationId"] = map[string]any{"type": "string"}
			return s
		}, map[string]toolutil.ParamNote{"s3DestinationId": {Description: "Identifier of the destination to use.", ExternalID: "issued by the S3 provider with the bucket"}}, "ParamNotes[s3DestinationId].ExternalID is set, but s3DestinationId is named after the domain s3_destination"},
		{"ExternalID on id", helpSpec, map[string]toolutil.ParamNote{"id": {Description: "Identifier of the thing to read.", ExternalID: "issued by the S3 provider with the bucket"}}, "ParamNotes[id].ExternalID is set on id, the ID of the domain's own objects"},
		{"ExternalID too short", func() *toolutil.ActionSpec {
			s := helpSpec()
			toolutil.SchemaProperties(s.InputSchema)["cveId"] = map[string]any{"type": "string"}
			return s
		}, map[string]toolutil.ParamNote{"cveId": {Description: "Identifier of the CVE to look up.", ExternalID: "external"}}, "ParamNotes[cveId].ExternalID is 8 characters"},
		{"placeholder text in a description", helpSpec, map[string]toolutil.ParamNote{"n": {Description: "TODO: write this description later."}}, "ParamNotes[n].Description holds placeholder text (TODO)"},
		{"TBD at the end", helpSpec, map[string]toolutil.ParamNote{"n": {Description: "Ratio between the two sizes, TBD"}}, "holds placeholder text (TBD)"},
		{"lower-case todo in a description", helpSpec, map[string]toolutil.ParamNote{"n": {Description: "Todo, fill in the ratio of the sizes."}}, "holds placeholder text (Todo)"},
		{"template slot as a value", helpSpec, map[string]toolutil.ParamNote{"search": {Description: ok, Example: "${KEY}"}}, `"${KEY}" (search) is a template slot`},
		{"nil UUID example", helpSpec, map[string]toolutil.ParamNote{"search": {Description: ok, Example: "00000000-0000-0000-0000-000000000000"}}, "is the nil UUID"},
		{"negative ID string", helpSpec, map[string]toolutil.ParamNote{"id": {Description: "ID of the thing, from `x.list`.", Example: "-1"}}, `"-1" (id) is no ID`},
		{"backtick in an example", helpSpec, map[string]toolutil.ParamNote{"search": {Description: ok, Example: "a `b` c"}}, "holds a backtick"},
		{"ExternalID on no ID", helpSpec, map[string]toolutil.ParamNote{"n": {Description: ok, ExternalID: "issued by the S3 provider with the bucket"}}, "ParamNotes[n].ExternalID is set, but n is not an ID"},
		{"example outside the enum", helpSpec, map[string]toolutil.ParamNote{"order": {Description: ok, Example: "up"}}, `ParamNotes[order].Example "up" does not satisfy the parameter's schema`},
		{"example of another type", helpSpec, map[string]toolutil.ParamNote{"n": {Description: ok, Example: "3"}}, `ParamNotes[n].Example "3" does not satisfy the parameter's schema`},
		{"integer given a fraction", helpSpec, map[string]toolutil.ParamNote{"limit": {Description: ok, Example: 1.5}}, "ParamNotes[limit].Example 1.5 does not satisfy"},
		{"below the minimum", helpSpec, map[string]toolutil.ParamNote{"limit": {Description: ok, Example: 0}}, "ParamNotes[limit].Example 0 does not satisfy"},
		{"array item of another type", helpSpec, map[string]toolutil.ParamNote{"tags": {Description: ok, Example: []any{1}}}, "ParamNotes[tags].Example [1] does not satisfy"},
		{"nested example too short", nestedSpec, map[string]toolutil.ParamNote{"config.name": {Description: ok, Example: "ab"}}, `ParamNotes[config.name].Example "ab" does not satisfy`},
		{"nested example through $ref", nestedSpec, map[string]toolutil.ParamNote{"config.policy": {Description: ok, Example: map[string]any{"maxRetries": -1}}}, "ParamNotes[config.policy].Example {\"maxRetries\":-1} does not satisfy"},
		{"nested example outside a $defs enum", nestedSpec, map[string]toolutil.ParamNote{"mounts[].type": {Description: ok, Example: "tmpfs"}}, `ParamNotes[mounts[].type].Example "tmpfs" does not satisfy`},
		{"example not served", helpSpec, map[string]toolutil.ParamNote{"search": {Description: ok, Example: "web; db"}}, `ParamNotes[search].Example encoded as "web; db" holds ';'`},
		{"example not ASCII", helpSpec, map[string]toolutil.ParamNote{"search": {Description: ok, Example: "caf\u00e9"}}, "ParamNotes[search].Example encoded as"},
		{"placeholder example", helpSpec, map[string]toolutil.ParamNote{"search": {Description: ok, Example: "foo"}}, `ParamNotes[search].Example "foo" (search) is a metasyntactic word`},
		{"placeholder outside the enum", helpSpec, map[string]toolutil.ParamNote{"order": {Description: ok, Example: "test"}}, `ParamNotes[order].Example "test" (order) is a word for testing`},
		{"placeholder in an array", helpSpec, map[string]toolutil.ParamNote{"tags": {Description: ok, Example: []any{"web", "TODO"}}}, `"TODO" (tags) is an unfinished note`},
		{"unencodable example", helpSpec, map[string]toolutil.ParamNote{"n": {Description: ok, Example: func() {}}}, "ParamNotes[n].Example does not encode as JSON"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := tt.spec()
			s.ParamNotes = tt.note
			err := s.ApplyParamHelp(nil, known)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestApplyParamHelp_EnumValueIsNoPlaceholder(t *testing.T) {
	s := &toolutil.ActionSpec{ID: "x.y", InputSchema: map[string]any{"type": "object", "properties": map[string]any{
		"mode": map[string]any{"type": "string", "enum": []any{"test", "live"}},
	}}}
	s.ParamNotes = map[string]toolutil.ParamNote{"mode": {Description: "Whether the run only rehearses.", Example: "test"}}
	s.Example = map[string]any{"mode": "test"}
	if err := s.ApplyParamHelp(nil, known); err != nil {
		t.Fatalf("an enum value is refused as a placeholder: %v", err)
	}
}

func TestApplyParamHelp_ExternalID(t *testing.T) {
	s := &toolutil.ActionSpec{ID: "x.y", InputSchema: map[string]any{"type": "object", "properties": map[string]any{
		"accessKeyId": map[string]any{"type": "string"},
	}}}
	s.ParamNotes = map[string]toolutil.ParamNote{"accessKeyId": {Description: "Access key ID the S3 provider issued for this bucket.", ExternalID: "issued by the S3 provider with the bucket"}}
	if err := s.ApplyParamHelp(nil, known); err != nil {
		t.Fatalf("an external ID needs no action: %v", err)
	}
}

func TestApplyParamHelp_Example(t *testing.T) {
	tests := []struct {
		name    string
		spec    func() *toolutil.ActionSpec
		example map[string]any
		want    string
	}{
		{"valid", nestedSpec, map[string]any{"config": map[string]any{"name": "nightly", "policy": map[string]any{"maxRetries": 2}}, "mounts": []any{map[string]any{"type": "volume"}}}, ""},
		{"missing required", nestedSpec, map[string]any{"mounts": []any{}}, "x.y: Example does not satisfy the input schema"},
		{"nested required", nestedSpec, map[string]any{"config": map[string]any{}}, "Example does not satisfy the input schema"},
		{"unknown parameter", nestedSpec, map[string]any{"config": map[string]any{"name": "nightly"}, "nope": 1}, "Example does not satisfy the input schema"},
		{"through $ref", nestedSpec, map[string]any{"config": map[string]any{"name": "nightly", "policy": map[string]any{"maxRetries": -1}}}, "Example does not satisfy the input schema"},
		{"not served", nestedSpec, map[string]any{"config": map[string]any{"name": "a;b;c"}}, `x.y: Example encoded as {"config":{"name":"a;b;c"}} holds ';'`},
		{"placeholder deep inside", nestedSpec, map[string]any{"config": map[string]any{"name": "<name>"}}, `x.y: Example "<name>" (name) is a template slot`},
		{"placeholder in a map value", nestedSpec, map[string]any{"config": map[string]any{"name": "nightly"}, "labels": map[string]any{"team": map[string]any{"value": "changeme"}}}, `"changeme" (value) is a default to replace`},
		{"zero for an ID", helpSpec, map[string]any{"id": "0b6f2c1e", "obj": map[string]any{"nodeId": 0}}, "0 (nodeId) is no ID"},
		{"unencodable", helpSpec, map[string]any{"id": func() {}}, "x.y: Example does not encode as JSON"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := tt.spec()
			s.Example = tt.example
			err := s.ApplyParamHelp(nil, known)
			if tt.want == "" {
				if err != nil {
					t.Fatalf("err = %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want %q", err, tt.want)
			}
		})
	}
	if err := (&toolutil.ActionSpec{ID: "x.y", Example: map[string]any{"a": 1}}).ApplyParamHelp(nil, known); err == nil ||
		!strings.Contains(err.Error(), "x.y: Example is set, but the action takes no parameters") {
		t.Errorf("an example without a schema: %v", err)
	}
}

func TestApplyParamHelp_NextStepsDecision(t *testing.T) {
	tests := []struct {
		name string
		spec toolutil.ActionSpec
		want string
	}{
		{"next steps", toolutil.ActionSpec{NextSteps: []string{"Follow it with `x.get`."}}, ""},
		{"a reason", toolutil.ActionSpec{NoNextSteps: "The answer is the whole state, nothing to follow."}, ""},
		{"neither", toolutil.ActionSpec{}, ""}, // the audit lists it
		{"both", toolutil.ActionSpec{NextSteps: []string{"Follow it with `x.get`."}, NoNextSteps: "The answer is the whole state."}, "x.y: declares both NextSteps and NoNextSteps: keep one"},
		{"short reason", toolutil.ActionSpec{NoNextSteps: "Nothing."}, "x.y: NoNextSteps is 8 characters"},
		{"reason of exactly 20 characters", toolutil.ActionSpec{NoNextSteps: "Nothing to follow up"}, ""},
		{"second action unknown", toolutil.ActionSpec{NoNextSteps: "See `x.list` and then `x.nope` too."}, `x.y: NoNextSteps names "x.nope"`},
		{"unknown action", toolutil.ActionSpec{NoNextSteps: "Everything is in `x.nope` already."}, `x.y: NoNextSteps names "x.nope"`},
		{"not served", toolutil.ActionSpec{NoNextSteps: "The answer is the whole state; nothing."}, "x.y: NoNextSteps holds ';'"},
		{"placeholder reason", toolutil.ActionSpec{NoNextSteps: "n/a n/a n/a n/a n/a n/a n/a"}, "x.y: NoNextSteps holds placeholder text (n/a)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := tt.spec
			s.ID = "x.y"
			err := s.ApplyParamHelp(nil, known)
			if tt.want == "" {
				if err != nil {
					t.Fatalf("err = %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestApplyParamHelp_NoSchemaAndNullType(t *testing.T) {
	if err := (&toolutil.ActionSpec{ID: "x.y"}).ApplyParamHelp(nil, known); err != nil {
		t.Fatal(err)
	}
	s := &toolutil.ActionSpec{ID: "x.y", InputSchema: map[string]any{"type": "object", "properties": map[string]any{
		"maybe": map[string]any{"type": []any{"null", "string"}},
		"empty": map[string]any{"type": "string", "description": "  "},
	}, "x": map[string]any(nil)}}
	s.ParamNotes = map[string]toolutil.ParamNote{"maybe": {Description: "Text kept as given, null to clear it.", Example: nil}}
	if err := s.ApplyParamHelp(map[string]string{"empty": "filled"}, toolutil.HelpCatalog{}); err != nil {
		t.Fatal(err)
	}
	if got := prop(t, s, "empty")["description"]; got != "filled" {
		t.Errorf("a blank description is not filled: %v", got)
	}
	if x, ok := s.InputSchema["x"].(map[string]any); !ok || x != nil {
		t.Errorf("a nil object was not kept nil: %#v", s.InputSchema["x"])
	}
	s.ParamNotes["maybe"] = toolutil.ParamNote{Description: "Text kept as given, null to clear it.", Example: "nightly"}
	if err := s.ApplyParamHelp(nil, toolutil.HelpCatalog{}); err != nil {
		t.Errorf("a string fits null or string: %v", err)
	}
}

func TestValidateCommonParamDescriptions(t *testing.T) {
	if err := toolutil.ValidateCommonParamDescriptions(toolutil.CommonParamDescriptions, known); err != nil {
		t.Errorf("the common descriptions break the rules: %v", err)
	}
	err := toolutil.ValidateCommonParamDescriptions(map[string]string{
		"search": "Search query", "nodeId": "ID of the node to read.", "sort": "Sort field value of the sort.",
	}, known)
	for _, want := range []string{
		"CommonParamDescriptions[search] is 12 characters",
		"CommonParamDescriptions[nodeId] does not name the action that produces the ID nodeId",
		"CommonParamDescriptions[sort] only restates the name sort",
	} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v, want %q", err, want)
		}
	}
}

func TestOverlay_ParamsExampleAndNoNextSteps(t *testing.T) {
	specs := []toolutil.ActionSpec{{ID: "x.y", ParamNotes: map[string]toolutil.ParamNote{"a": {Description: "generated"}, "b": {Description: "kept"}}}, {ID: "x.z"}}
	out, err := toolutil.Overlay{
		"x.y": {Params: map[string]toolutil.ParamNote{"a": {Description: "hand"}}, Example: map[string]any{"a": 1}, NoNextSteps: "why"},
		"x.z": {Params: map[string]toolutil.ParamNote{"c": {Description: "new"}}},
	}.Apply(specs)
	if err != nil {
		t.Fatal(err)
	}
	if out[0].ParamNotes["a"].Description != "hand" || out[0].ParamNotes["b"].Description != "kept" || out[0].Example["a"] != 1 || out[0].NoNextSteps != "why" {
		t.Errorf("x.y = %+v", out[0])
	}
	if out[1].ParamNotes["c"].Description != "new" || out[1].Example != nil || out[1].NoNextSteps != "" {
		t.Errorf("x.z = %+v", out[1])
	}
}

// TestApplyParamHelp_RuleEdges drives the rules' edges: ID names of every
// form, names with digits and runs of capitals, positive IDs in examples,
// an action reference without a catalog to check it against, a note on an
// action without parameters, and a schema that cannot be encoded.
func TestApplyParamHelp_RuleEdges(t *testing.T) {
	props := map[string]any{}
	for _, n := range []string{"ids", "ID", "s3Id", "containerIDs", "nodeId", "containerId"} {
		props[n] = map[string]any{"type": []any{"string", "array", "integer"}}
	}
	s := &toolutil.ActionSpec{ID: "x.y", InputSchema: map[string]any{"type": "object", "properties": props}}
	s.ParamNotes = map[string]toolutil.ParamNote{
		"ids":          {Description: "IDs of the things, from `x.list`."},
		"ID":           {Description: "Identifier of the thing, as typed."}, // "ID" alone is no name ending in ID
		"s3Id":         {Description: "The s3 id of the value, the s3 id."},
		"containerIDs": {Description: "The IDs of the container, its IDs."},
		"containerId":  {Description: "The container's ID, the ID of a container."},
	}
	err := s.ApplyParamHelp(nil, toolutil.HelpCatalog{})
	for _, want := range []string{
		"ParamNotes[s3Id].Description only restates the name s3Id",
		"ParamNotes[containerIDs].Description only restates the name containerIDs",
		"ParamNotes[containerId].Description only restates the name containerId",
	} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v, want %q", err, want)
		}
	}
	if err != nil && (strings.Contains(err.Error(), "ParamNotes[ids]") || strings.Contains(err.Error(), "ParamNotes[ID]")) {
		t.Errorf("an ID naming its action (no catalog to check it) is refused: %v", err)
	}
	s = &toolutil.ActionSpec{ID: "x.y", InputSchema: map[string]any{"type": "object", "properties": props}, Example: map[string]any{"nodeId": 5}}
	if err = s.ApplyParamHelp(nil, known); err != nil {
		t.Errorf("a positive ID is refused: %v", err)
	}
	s = &toolutil.ActionSpec{ID: "x.y", InputSchema: map[string]any{"type": "object"}, ParamNotes: map[string]toolutil.ParamNote{"a": {Description: "Any description long enough."}}}
	if err = s.ApplyParamHelp(nil, known); err == nil || !strings.Contains(err.Error(), `"a", which is not a parameter of the action (it takes none)`) {
		t.Errorf("a note on an action without parameters: %v", err)
	}
	s = &toolutil.ActionSpec{ID: "x.y", InputSchema: map[string]any{"type": "object", "properties": map[string]any{
		"a": map[string]any{"type": "string", "x-bad": func() {}},
	}}, ParamNotes: map[string]toolutil.ParamNote{"a": {Description: "Any description long enough.", Example: "nightly"}}}
	if err = s.ApplyParamHelp(nil, known); err == nil || !strings.Contains(err.Error(), "ParamNotes[a].Example \"nightly\" does not satisfy the parameter's schema: encode schema") {
		t.Errorf("a schema that cannot be encoded: %v", err)
	}
	s = &toolutil.ActionSpec{ID: "x.y", InputSchema: map[string]any{"type": "object", "properties": map[string]any{
		"a": map[string]any{"$ref": "#/$defs/Nope"},
	}}, ParamNotes: map[string]toolutil.ParamNote{"a": {Description: "Any description long enough.", Example: "nightly"}}}
	if err = s.ApplyParamHelp(nil, known); err == nil || !strings.Contains(err.Error(), "does not satisfy the parameter's schema: resolve") {
		t.Errorf("a schema that does not resolve: %v", err)
	}
}

// TestApplyParamHelp_DefaultsStayTopLevel fills a top-level limit from the
// common defaults and leaves a nested limit, which seldom means a page
// size, undescribed.
func TestApplyParamHelp_DefaultsStayTopLevel(t *testing.T) {
	s := &toolutil.ActionSpec{ID: "x.y", InputSchema: map[string]any{"type": "object", "properties": map[string]any{
		"limit": map[string]any{"type": "integer"},
		"cfg":   map[string]any{"type": "object", "description": "Configuration.", "properties": map[string]any{"limit": map[string]any{"type": "integer"}}},
	}}}
	if err := s.ApplyParamHelp(map[string]string{"limit": "Largest number of items in one page."}, known); err != nil {
		t.Fatal(err)
	}
	if got := toolutil.UndescribedParams(s.InputSchema); !slices.Equal(got, []string{"cfg.limit"}) {
		t.Errorf("undescribed = %v, want only the nested limit", got)
	}
}

// TestApplyParamHelp_ExampleThroughRefNeedsDefs validates a note's example
// on a property that is a "$ref": valid only with the root's $defs.
func TestApplyParamHelp_ExampleThroughRefNeedsDefs(t *testing.T) {
	for _, tt := range []struct {
		example any
		ok      bool
	}{{map[string]any{"maxRetries": 2}, true}, {map[string]any{"maxRetries": -1}, false}, {"nightly", false}} {
		s := nestedSpec()
		s.ParamNotes = map[string]toolutil.ParamNote{"config.policy": {Description: "Retry policy applied when a run fails.", Example: tt.example}}
		err := s.ApplyParamHelp(nil, known)
		if (err == nil) != tt.ok {
			t.Errorf("example %v: err = %v, want ok %v", tt.example, err, tt.ok)
		}
	}
}

// TestApplyParamHelp_ExternalIDEdges: ids is refused like id, and without
// a catalog of domains only the text rules judge the source.
func TestApplyParamHelp_ExternalIDEdges(t *testing.T) {
	props := map[string]any{"ids": map[string]any{"type": "array"}, "containerId": map[string]any{"type": "string"}}
	s := &toolutil.ActionSpec{ID: "x.y", InputSchema: map[string]any{"type": "object", "properties": props}, ParamNotes: map[string]toolutil.ParamNote{
		"ids": {Description: "Identifiers of the things to read.", ExternalID: "issued by the S3 provider with the bucket"},
	}}
	if err := s.ApplyParamHelp(nil, known); err == nil || !strings.Contains(err.Error(), "ParamNotes[ids].ExternalID is set on ids") {
		t.Errorf("ExternalID on ids: %v", err)
	}
	s = &toolutil.ActionSpec{ID: "x.y", InputSchema: map[string]any{"type": "object", "properties": props}, ParamNotes: map[string]toolutil.ParamNote{
		"containerId": {Description: "Identifier of the container, as typed.", ExternalID: "issued by the S3 provider with the bucket"},
	}}
	if err := s.ApplyParamHelp(nil, toolutil.HelpCatalog{}); err != nil {
		t.Errorf("without a catalog of domains: %v", err)
	}
}

// TestApplyParamHelp_DefaultReplacesFiller: a common default replaces
// Arcane's text when it is filler, never when it is good.
func TestApplyParamHelp_DefaultReplacesFiller(t *testing.T) {
	s := &toolutil.ActionSpec{ID: "x.y", InputSchema: map[string]any{"type": "object", "properties": map[string]any{
		"search": map[string]any{"type": "string", "description": "Search query"},
		"sort":   map[string]any{"type": "string", "description": "Column to sort by: name, created or size."},
		"order":  map[string]any{"type": "string", "description": "Sort order"},
	}}, ParamNotes: map[string]toolutil.ParamNote{"order": {Description: "Direction of the sort, newest first with desc."}}}
	defaults := map[string]string{"search": "Text to filter the results by.", "sort": "Field to sort the results by.", "order": "Sort direction: asc or desc."}
	if err := s.ApplyParamHelp(defaults, known); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{
		"search": "Text to filter the results by.", "sort": "Column to sort by: name, created or size.", "order": "Direction of the sort, newest first with desc.",
	} {
		if got := prop(t, s, name)["description"]; got != want {
			t.Errorf("%s = %v, want %q", name, got, want)
		}
	}
}

// TestServerDescribesEnvironment: only where the server writes the
// environmentId text (a defaulting binding, or a hand-written action's
// optional environmentId) may no note replace it.
func TestServerDescribesEnvironment(t *testing.T) {
	env := func(required bool) map[string]any {
		s := map[string]any{"type": "object", "properties": map[string]any{"environmentId": map[string]any{"type": "string"}}}
		if required {
			s["required"] = []any{"environmentId"}
		}
		return s
	}
	handler := func(context.Context, *toolutil.Deps, *toolutil.ActionSpec, map[string]any) (*toolutil.Result, error) {
		return &toolutil.Result{}, nil
	}
	for _, tt := range []struct {
		name string
		spec toolutil.ActionSpec
		want bool
	}{
		{"defaulting binding", toolutil.ActionSpec{InputSchema: env(false), Operation: &openapi.Operation{Bindings: []openapi.Binding{{Property: "path"}, {Property: "environmentId", EnvironmentDefault: true}}}}, true},
		{"the environment's own route", toolutil.ActionSpec{InputSchema: env(true), Operation: &openapi.Operation{Bindings: []openapi.Binding{{Property: "environmentId"}}}}, false},
		{"hand-written, optional", toolutil.ActionSpec{InputSchema: env(false), Handler: handler}, true},
		{"hand-written, required", toolutil.ActionSpec{InputSchema: env(true), Handler: handler}, false},
		{"hand-written, none", toolutil.ActionSpec{InputSchema: map[string]any{"type": "object"}, Handler: handler}, false},
		{"neither", toolutil.ActionSpec{InputSchema: env(false)}, false},
	} {
		if got := tt.spec.ServerDescribesEnvironment(); got != tt.want {
			t.Errorf("%s: %v, want %v", tt.name, got, tt.want)
		}
	}
	s := &toolutil.ActionSpec{ID: "environment.get", InputSchema: env(true), Operation: &openapi.Operation{}, ParamNotes: map[string]toolutil.ParamNote{
		"environmentId": {Description: "ID of the environment, from `x.list`."},
	}}
	if err := s.ApplyParamHelp(nil, known); err != nil {
		t.Errorf("a note on the environment's own ID: %v", err)
	}
}

// TestApplyParamHelp_RealSyntaxAndWords: prose may quote real template
// syntax, and the marker of an unfinished note inside an app's name is part
// of that name.
func TestApplyParamHelp_RealSyntaxAndWords(t *testing.T) {
	s := helpSpec()
	s.ParamNotes = map[string]toolutil.ParamNote{
		"search": {Description: "Project name, such as the todo-list app, matched as typed.", Example: "todo-list-app"},
		"n":      {Description: "Compose reads ${KEY} and Docker formats {{.Name}} as given."},
	}
	if err := s.ApplyParamHelp(nil, known); err != nil {
		t.Errorf("real syntax or a todo inside a name refused: %v", err)
	}
}

// TestApplyParamHelp_ExternalIDOnAPrefixedDomain: an ID whose stem ends
// with a domain (targetContainerId) is that domain's too.
func TestApplyParamHelp_ExternalIDOnAPrefixedDomain(t *testing.T) {
	for name, want := range map[string]string{
		"targetContainerId":       "named after the domain container",
		"sourceS3DestinationId":   "named after the domain s3_destination",
		"containerRegistryAuthId": "",
	} {
		s := &toolutil.ActionSpec{
			ID: "x.y", InputSchema: map[string]any{"type": "object", "properties": map[string]any{name: map[string]any{"type": "string"}}},
			ParamNotes: map[string]toolutil.ParamNote{name: {Description: "Identifier given by the provider of the service.", ExternalID: "issued by the S3 provider with the bucket"}},
		}
		err := s.ApplyParamHelp(nil, known)
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("%s: err = %v, want %q", name, err, want)
		}
	}
}

// emptySpec has required strings at the top, in array items and in map
// values, and the look-alikes an empty-string allowance is refused on.
func emptySpec() *toolutil.ActionSpec {
	str := map[string]any{"type": "string"}
	return &toolutil.ActionSpec{
		ID: "x.y",
		InputSchema: map[string]any{
			"type": "object", "additionalProperties": false,
			"required": []any{"region", "key", "nullable", "count", "items", "labels"},
			"properties": map[string]any{
				"region":   str,
				"key":      str,
				"optional": str,
				"nullable": map[string]any{"type": []any{"string", "null"}},
				"count":    map[string]any{"type": "integer"},
				"items": map[string]any{"type": "array", "items": map[string]any{
					"type": "object", "required": []any{"region"}, "properties": map[string]any{"region": str},
				}},
				"labels": map[string]any{"type": "object", "additionalProperties": map[string]any{
					"type": "object", "required": []any{"v"}, "properties": map[string]any{"v": str},
				}},
			},
		},
	}
}

// An example call may hold "" only at a path whose note declares why
// (ParamNote.EmptyInExample), on a required string that refuses null, and
// a declaration the example does not use fails (D59: registry.create's aws*
// fields for a generic registry).
func TestApplyParamHelp_EmptyInExample(t *testing.T) {
	const reason = "Arcane ignores it for this kind of call and stores it empty."
	const desc = "Where the thing lives, ignored for some calls."
	full := func(region, key, itemRegion, label string) map[string]any {
		return map[string]any{
			"region": region, "key": key, "nullable": nil, "count": 2,
			"items":  []any{map[string]any{"region": itemRegion}},
			"labels": map[string]any{"team": map[string]any{"v": label}},
		}
	}
	allow := func(paths ...string) map[string]toolutil.ParamNote {
		notes := map[string]toolutil.ParamNote{}
		for _, p := range paths {
			notes[p] = toolutil.ParamNote{Description: desc, EmptyInExample: reason}
		}
		return notes
	}
	tests := []struct {
		name    string
		notes   map[string]toolutil.ParamNote
		example map[string]any
		want    string
	}{
		{"declared paths", allow("region", "items[].region", "labels{}.v"), full("", "k1", "", ""), ""},
		{"undeclared top-level", allow("region"), full("", "", "eu", "a1"), `x.y: Example "" (key) is empty`},
		{"a top-level declaration is not the nested path", allow("region"), full("", "k1", "", "a1"), `x.y: Example "" (region) is empty`},
		{"a nested declaration is not the top-level path", allow("items[].region"), full("", "k1", "", "a1"), `x.y: Example "" (region) is empty`},
		{"undeclared map value", allow("region"), full("", "k1", "eu", ""), `x.y: Example "" (v) is empty`},
		{"unused", allow("region"), full("eu-west-1", "k1", "eu", "a1"), `x.y: ParamNotes[region].EmptyInExample is set, but the Example holds no "" there: remove it`},
		{"unused without an example", allow("key"), nil, `x.y: ParamNotes[key].EmptyInExample is set, but the Example holds no "" there: remove it`},
		{"another placeholder stays refused", allow("region"), full(" ", "k1", "eu", "a1"), `x.y: Example " " (region) is empty`},
		{"not required", allow("optional"), nil, "x.y: ParamNotes[optional].EmptyInExample is set, but optional is not required: leave it out of the Example instead"},
		{"nullable", allow("nullable"), nil, "x.y: ParamNotes[nullable].EmptyInExample is set, but nullable is not a string that refuses null (type [string null]): show null or a value instead"},
		{"not a string", allow("count"), nil, "x.y: ParamNotes[count].EmptyInExample is set, but count is not a string that refuses null (type integer): show null or a value instead"},
		{"short reason", map[string]toolutil.ParamNote{"region": {Description: desc, EmptyInExample: "ignored"}}, nil, "x.y: ParamNotes[region].EmptyInExample is 7 characters"},
		{"the note's own example", map[string]toolutil.ParamNote{"region": {Description: desc, EmptyInExample: reason, Example: ""}}, full("", "k1", "eu", "a1"), `x.y: ParamNotes[region].Example "" (region) is empty`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := emptySpec()
			s.ParamNotes = tt.notes
			if tt.example != nil {
				s.Example = tt.example
			}
			err := s.ApplyParamHelp(nil, known)
			if tt.want == "" {
				if err != nil {
					t.Fatalf("err = %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want %q", err, tt.want)
			}
		})
	}
}
