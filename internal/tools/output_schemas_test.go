// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package tools_test

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/openapi"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/dynamic"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// outputGen builds a populated value for an output schema: every property
// set, arrays of two items, the first branch of an anyOf, the first
// non-null type, references resolved through the schema's $defs.
type outputGen struct {
	defs map[string]any
	n    int
}

const outputFixtureDepth = 8

func (g *outputGen) value(schema map[string]any, depth int) any {
	if depth > outputFixtureDepth {
		return nil
	}
	if ref, ok := schema["$ref"].(string); ok {
		target, _ := g.defs[strings.TrimPrefix(ref, "#/$defs/")].(map[string]any)
		if target == nil {
			return nil
		}
		return g.value(target, depth+1)
	}
	if v, ok := g.combined(schema, depth); ok {
		return v
	}
	switch outputType(schema) {
	case "object":
		return g.object(schema, depth)
	case "array":
		item, _ := schema["items"].(map[string]any)
		return []any{g.value(item, depth+1), g.value(item, depth+1)}
	case "string":
		g.n++
		return "value-" + strconv.Itoa(g.n)
	case "integer":
		return 42
	case "number":
		return 2.5
	case "boolean":
		return true
	case "null":
		return nil
	}
	g.n++
	return "untyped-" + strconv.Itoa(g.n)
}

// combined is the value of an anyOf or allOf schema: its first branch's,
// with the schema's own properties set on an object; false when schema has
// neither.
func (g *outputGen) combined(schema map[string]any, depth int) (any, bool) {
	for _, k := range []string{"anyOf", "allOf"} {
		alts, ok := schema[k].([]any)
		if !ok || len(alts) == 0 {
			continue
		}
		first, _ := alts[0].(map[string]any)
		v := g.value(first, depth+1)
		if obj, isObj := v.(map[string]any); isObj {
			g.setProps(obj, schema, depth)
		}
		return v, true
	}
	return nil, false
}

// object is an object schema's value: every property set, and one extra
// member when additionalProperties is a schema.
func (g *outputGen) object(schema map[string]any, depth int) map[string]any {
	out := map[string]any{}
	g.setProps(out, schema, depth)
	if extra, ok := schema["additionalProperties"].(map[string]any); ok {
		out["extra"+strconv.Itoa(depth)] = g.value(extra, depth+1)
	}
	return out
}

// setProps sets every property of schema on obj.
func (g *outputGen) setProps(obj, schema map[string]any, depth int) {
	props, _ := schema["properties"].(map[string]any)
	for name, p := range props {
		ps, _ := p.(map[string]any)
		obj[name] = g.value(ps, depth+1)
	}
}

// outputType is a schema's first type that is not null, "null" when null
// is its only type, "" when it states none.
func outputType(schema map[string]any) string {
	switch t := schema["type"].(type) {
	case string:
		return t
	case []any:
		for _, x := range t {
			if s, ok := x.(string); ok && s != "null" {
				return s
			}
		}
		return "null"
	}
	if schema["properties"] != nil {
		return "object"
	}
	return ""
}

// resolveWithSDK resolves schema with the JSON Schema library the MCP SDK
// uses.
func resolveWithSDK(t *testing.T, id string, schema map[string]any) *jsonschema.Resolved {
	t.Helper()
	sch, err := toolutil.SchemaFromMap(schema)
	if err != nil {
		t.Fatalf("%s: %v", id, err)
	}
	resolved, err := sch.Resolve(&jsonschema.ResolveOptions{ValidateDefaults: false})
	if err != nil {
		t.Fatalf("%s: the output schema does not resolve: %v", id, err)
	}
	return resolved
}

// validateWithSDK validates value against a resolved schema after a JSON
// round trip, as a client reads it.
func validateWithSDK(t *testing.T, id string, resolved *jsonschema.Resolved, value any) {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("%s: %v", id, err)
	}
	var decoded any
	if err = json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("%s: %v", id, err)
	}
	if err = resolved.Validate(decoded); err != nil {
		t.Errorf("%s: %s does not validate: %v", id, raw, err)
	}
}

// Every action declares an output schema (D59) with an object root, which
// the SDK's library resolves; its zero value and a fully populated value
// validate against it (gitlab-mcp-server's gate) and against the dispatch
// schema the meta tools and arcane_execute_action declare, so a value that
// fits its action fits the multiplexing tool too; and the answer to a
// declined confirmation, which Dispatch does not conform, fits it as well.
func TestCatalog_EveryOutputSchema_ZeroAndPopulatedValidate(t *testing.T) {
	specs, err := tools.AllSpecs()
	if err != nil {
		t.Fatal(err)
	}
	dispatch := toolutil.DispatchOutputSchema()
	for i := range specs {
		s := &specs[i]
		if s.OutputSchema == nil {
			t.Errorf("%s declares no output schema", s.ID)
			continue
		}
		if s.OutputSchema["type"] != "object" {
			t.Errorf("%s: output schema root type %v, want object", s.ID, s.OutputSchema["type"])
		}
		defs, _ := s.OutputSchema["$defs"].(map[string]any)
		populated, _ := (&outputGen{defs: defs}).value(s.OutputSchema, 0).(map[string]any)
		if len(populated) == 0 && len(propsOf(s.OutputSchema)) > 0 {
			t.Errorf("%s: the populated fixture is empty", s.ID)
		}
		declined := map[string]any{"action": s.ID, "executed": false, "confirmation": "decline"}
		resolved := resolveWithSDK(t, s.ID, s.OutputSchema)
		for name, value := range map[string]map[string]any{"zero": {}, "populated": populated, "declined": declined} {
			if v := openapi.Check(s.OutputSchema, value); len(v) > 0 {
				t.Errorf("%s: the %s value does not fit its schema: %v", s.ID, name, v)
			}
			if v := openapi.Check(dispatch, value); len(v) > 0 {
				t.Errorf("%s: the %s value does not fit the dispatch schema: %v", s.ID, name, v)
			}
			validateWithSDK(t, s.ID+" "+name, resolved, value)
		}
	}
	validateWithSDK(t, "dispatch", resolveWithSDK(t, "dispatch", dispatch), map[string]any{})
}

func propsOf(schema map[string]any) map[string]any {
	props, _ := schema["properties"].(map[string]any)
	return props
}

// The hand-written schemas: one per action whose value arcane-mcp builds,
// none for an action that does not exist, and a handler without one is
// refused, as is an action left without a schema and an addition for an
// action not marked fromOperation.
func TestAttachOutputSchemas(t *testing.T) {
	run := func(context.Context, *toolutil.Deps, *toolutil.ActionSpec, map[string]any) (*toolutil.Result, error) {
		return &toolutil.Result{}, nil
	}
	h := toolutil.ActionSpec{ID: "x.run", Handler: run}
	type builders = map[string]func() map[string]any
	added := builders{"x.run": func() map[string]any { return map[string]any{"extra": toolutil.Nullable("string", "e")} }}
	cases := []struct {
		name  string
		specs []toolutil.ActionSpec
		built builders
		adds  builders
		want  []string
	}{
		{"handler without an entry", []toolutil.ActionSpec{h}, nil, nil, []string{"x.run has a handler: name its output schema"}},
		{"action without a schema", []toolutil.ActionSpec{{ID: "x.get"}}, nil, nil, []string{"x.get declares no output schema"}},
		{"entry for no action", nil, builders{"x.gone": toolutil.StatusOutputSchema}, nil, []string{"builtOutputs names x.gone, which no domain declares"}},
		{"from the operation, which has none", []toolutil.ActionSpec{h}, builders{"x.run": tools.FromOperation}, added, []string{"x.run declares no output schema"}},
		{"an addition without fromOperation", []toolutil.ActionSpec{h}, builders{"x.run": toolutil.StatusOutputSchema}, added, []string{"operationAdds names x.run, which builtOutputs does not mark fromOperation"}},
		{"an addition for no entry", nil, nil, added, []string{"operationAdds names x.run, which builtOutputs does not mark fromOperation"}},
		{"an entry wins", []toolutil.ActionSpec{h}, builders{"x.run": toolutil.StatusOutputSchema}, nil, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tools.AttachOutputSchemas(tc.specs, tc.built, tc.adds)
			if len(tc.want) == 0 {
				if err != nil {
					t.Fatalf("err = %v", err)
				}
				if tc.specs[0].OutputSchema == nil {
					t.Fatal("no schema attached")
				}
				return
			}
			for _, w := range tc.want {
				if err == nil || !strings.Contains(err.Error(), w) {
					t.Errorf("err = %v, want %q", err, w)
				}
			}
		})
	}
}

// withAdds joins an addition to the operation's properties, or makes them,
// and makes no schema where there is none.
func TestWithAdds(t *testing.T) {
	add := func() map[string]any { return map[string]any{"extra": toolutil.Nullable("string", "e")} }
	for name, op := range map[string]map[string]any{
		"joins": toolutil.OutputObject("o", map[string]any{"own": toolutil.Nullable("integer", "o")}),
		"makes": {"type": "object"},
	} {
		props, _ := tools.WithAdds(op, add)["properties"].(map[string]any)
		if props["extra"] == nil || (name == "joins" && props["own"] == nil) {
			t.Errorf("%s: %v", name, op)
		}
	}
	if tools.WithAdds(nil, add) != nil {
		t.Error("an addition made a schema")
	}
	if props, _ := tools.WithAdds(toolutil.StatusOutputSchema(), nil)["properties"].(map[string]any); len(props) != 2 {
		t.Errorf("no addition changed the schema: %v", props)
	}
}

// conformKeywords are the keywords openapi.Check reads that a conformable
// output schema may use, and conformAnnotations those that describe and
// never constrain. Anything else is refused: Check would ignore it, so
// Conform could leave a value the schema refuses (patternProperties), or it
// is a constraint that null cannot satisfy (enum, const, required).
var (
	conformKeywords    = map[string]bool{"$ref": true, "$defs": true, "type": true, "properties": true, "additionalProperties": true, "items": true, "prefixItems": true, "anyOf": true, "oneOf": true, "allOf": true}
	conformAnnotations = map[string]bool{"description": true, "title": true, "examples": true, "deprecated": true, "readOnly": true, "writeOnly": true, "$comment": true}
)

// conformProblems lists why openapi.Conform could not promise a value that
// fits schema. Conform sends a misfit part as null, so every position below
// the root must admit null (no type or a type list with null, a combinator
// with a branch that admits it, a reference to a definition that does);
// and only the keywords Check reads may appear (conformKeywords,
// conformAnnotations), additionalProperties false among the refused. The
// root is exempt from null (MCP makes it an object), and so is a
// combinator's branch, a whole alternative its parent answers for.
func conformProblems(schema map[string]any) []string {
	w := &conformWalk{}
	w.defs, _ = schema["$defs"].(map[string]any)
	w.node(schema, "", false)
	for _, name := range slices.Sorted(maps.Keys(w.defs)) {
		w.node(w.defs[name], "/$defs/"+name, true)
	}
	return w.problems
}

type conformWalk struct {
	defs     map[string]any
	problems []string
}

func (w *conformWalk) addf(path, format string, args ...any) {
	if path == "" {
		path = "/"
	}
	w.problems = append(w.problems, path+": "+fmt.Sprintf(format, args...))
}

// node checks the schema at path, which must admit null when needNull.
func (w *conformWalk) node(n any, path string, needNull bool) {
	m, ok := n.(map[string]any)
	if !ok {
		if b, isBool := n.(bool); !isBool || !b {
			w.addf(path, "a schema that is not an object or true: %v", n)
		}
		return
	}
	for _, k := range slices.Sorted(maps.Keys(m)) {
		if !conformKeywords[k] && !conformAnnotations[k] {
			w.addf(path, "keyword %s, which openapi.Check does not read or null cannot satisfy", k)
		}
	}
	if _, has := m["$defs"]; has && path != "" {
		w.addf(path, "$defs below the root, which openapi.Check does not resolve")
	}
	if ap, isBool := m["additionalProperties"].(bool); isBool && !ap {
		w.addf(path, "additionalProperties false")
	}
	if needNull && !w.admitsNull(m, 0) {
		w.addf(path, "does not admit null, so a misfit sent as null would not fit")
	}
	props, _ := m["properties"].(map[string]any)
	for _, name := range slices.Sorted(maps.Keys(props)) {
		w.node(props[name], path+"/properties/"+name, true)
	}
	for _, k := range []string{"additionalProperties", "items"} {
		if sub, isMap := m[k].(map[string]any); isMap {
			w.node(sub, path+"/"+k, true)
		}
	}
	for _, k := range []string{"prefixItems", "anyOf", "oneOf", "allOf"} {
		list, _ := m[k].([]any)
		for i, sub := range list {
			w.node(sub, path+"/"+k+"/"+strconv.Itoa(i), k == "prefixItems")
		}
	}
}

// admitsNull reports whether null fits m: no type or a type list with
// null, a reference whose definition admits it, a combinator with a branch
// (anyOf, oneOf) or only branches (allOf) that admit it.
func (w *conformWalk) admitsNull(m map[string]any, depth int) bool {
	if depth > 16 {
		return false
	}
	if ref, ok := m["$ref"].(string); ok {
		target, _ := w.defs[strings.TrimPrefix(ref, "#/$defs/")].(map[string]any)
		if target == nil || !w.admitsNull(target, depth+1) {
			return false
		}
	}
	if t, has := m["type"]; has && !slices.Contains(schemaTypeList(t), "null") {
		return false
	}
	branch := func(b any) bool {
		if bm, ok := b.(map[string]any); ok {
			return w.admitsNull(bm, depth+1)
		}
		v, _ := b.(bool)
		return v
	}
	for _, k := range []string{"anyOf", "oneOf"} {
		if list, ok := m[k].([]any); ok && !slices.ContainsFunc(list, branch) {
			return false
		}
	}
	if list, ok := m["allOf"].([]any); ok && slices.ContainsFunc(list, func(b any) bool { return !branch(b) }) {
		return false
	}
	return true
}

// schemaTypeList is a schema's type as a list.
func schemaTypeList(t any) []string {
	switch v := t.(type) {
	case string:
		return []string{v}
	case []any:
		out := make([]string, 0, len(v))
		for _, x := range v {
			s, _ := x.(string)
			out = append(out, s)
		}
		return out
	}
	return nil
}

// Every output schema arcane-mcp conforms results to (each action's, the
// dispatch schema) holds the rules Conform's promise rests on
// (conformProblems), so a result conformed to it always fits it.
// arcane_find_action's schema is not conformed: it is the SDK's, inferred
// from FindOutput, which the SDK validates on every call (as
// gitlab-mcp-server's typed tools); it is held to the keywords Check reads
// only, since the matches' outputSchema it carries are the actions'.
func TestCatalog_EveryOutputSchema_Conformable(t *testing.T) {
	specs, err := tools.AllSpecs()
	if err != nil {
		t.Fatal(err)
	}
	for i := range specs {
		for _, p := range conformProblems(specs[i].OutputSchema) {
			t.Errorf("%s: %s", specs[i].ID, p)
		}
	}
	for _, p := range conformProblems(toolutil.DispatchOutputSchema()) {
		t.Errorf("dispatch schema: %s", p)
	}
	for _, p := range conformProblems(findOutputSchema(t)) {
		if !strings.Contains(p, "does not admit null") && !strings.Contains(p, "keyword required") && !strings.Contains(p, "additionalProperties false") {
			t.Errorf("arcane_find_action: %s", p)
		}
	}
}

// findOutputSchema is the output schema arcane_find_action declares.
func findOutputSchema(t *testing.T) map[string]any {
	t.Helper()
	cat, err := tools.BuildCatalog(actioncatalog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "t", Version: "t"}, nil)
	dynamic.Register(server, cat, &toolutil.Deps{}, toolutil.Policy{})
	st, ct := mcp.NewInMemoryTransports()
	ss, err := server.Connect(t.Context(), st, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ss.Close() })
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "c", Version: "t"}, nil).Connect(t.Context(), ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	list, err := cs.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tl := range list.Tools {
		if tl.Name == dynamic.FindToolName {
			schema, _ := tl.OutputSchema.(map[string]any)
			if schema == nil {
				t.Fatal("arcane_find_action declares no output schema")
			}
			return schema
		}
	}
	t.Fatal("no arcane_find_action")
	return nil
}

// conformProblems catches each way a schema can break Conform's promise,
// and passes the shapes the catalog uses.
func TestConformProblems(t *testing.T) {
	obj := func(props map[string]any) map[string]any {
		return map[string]any{"type": "object", "properties": props}
	}
	null := toolutil.Nullable("string", "d")
	cases := []struct {
		name   string
		schema map[string]any
		want   string
	}{
		{"fine", map[string]any{"type": "object", "description": "d", "examples": []any{}, "properties": map[string]any{
			"a": null, "b": map[string]any{"description": "untyped"}, "c": map[string]any{"$ref": "#/$defs/D"},
			"d": map[string]any{"anyOf": []any{map[string]any{"type": "object"}, map[string]any{"type": "null"}}},
			"e": map[string]any{"allOf": []any{null}}, "f": map[string]any{"type": []any{"array", "null"}, "items": null, "prefixItems": []any{null}},
			"g": map[string]any{"type": []any{"object", "null"}, "additionalProperties": true},
		}, "$defs": map[string]any{"D": map[string]any{"type": []any{"object", "null"}, "additionalProperties": null}}}, ""},
		{"a type without null", obj(map[string]any{"n": map[string]any{"type": "integer"}}), "/properties/n: does not admit null"},
		{"an item without null", obj(map[string]any{"n": map[string]any{"type": []any{"array", "null"}, "items": map[string]any{"type": "string"}}}), "/properties/n/items: does not admit null"},
		{"a definition without null", map[string]any{"type": "object", "properties": map[string]any{"r": map[string]any{"$ref": "#/$defs/D"}}, "$defs": map[string]any{"D": map[string]any{"type": "object"}}}, "/properties/r: does not admit null"},
		{"an unknown reference", obj(map[string]any{"r": map[string]any{"$ref": "#/$defs/Gone"}}), "/properties/r: does not admit null"},
		{"anyOf with a true branch", obj(map[string]any{"a": map[string]any{"anyOf": []any{map[string]any{"type": "string"}, true}}}), ""},
		{"anyOf without a null branch", obj(map[string]any{"a": map[string]any{"anyOf": []any{map[string]any{"type": "string"}}}}), "/properties/a: does not admit null"},
		{"oneOf without a null branch", obj(map[string]any{"a": map[string]any{"oneOf": []any{map[string]any{"type": "string"}, false}}}), "/properties/a: does not admit null"},
		{"allOf with one non-null branch", obj(map[string]any{"a": map[string]any{"allOf": []any{null, map[string]any{"type": "string"}}}}), "/properties/a: does not admit null"},
		{"a prefix item without null", obj(map[string]any{"a": map[string]any{"prefixItems": []any{map[string]any{"type": "string"}}}}), "/properties/a/prefixItems/0: does not admit null"},
		{"patternProperties", obj(map[string]any{"a": map[string]any{"patternProperties": map[string]any{}}}), "keyword patternProperties"},
		{"enum", obj(map[string]any{"a": map[string]any{"enum": []any{"x", nil}}}), "keyword enum"},
		{"const", obj(map[string]any{"a": map[string]any{"const": nil}}), "keyword const"},
		{"required", map[string]any{"type": "object", "required": []any{"a"}}, "/: keyword required"},
		{"additionalProperties false", map[string]any{"type": "object", "additionalProperties": false}, "/: additionalProperties false"},
		{"a false schema", obj(map[string]any{"a": false}), "/properties/a: a schema that is not an object or true"},
		{"$defs below the root", obj(map[string]any{"a": map[string]any{"$defs": map[string]any{}}}), "/properties/a: $defs below the root"},
		{"a reference cycle", map[string]any{"type": "object", "properties": map[string]any{"r": map[string]any{"$ref": "#/$defs/A"}}, "$defs": map[string]any{"A": map[string]any{"$ref": "#/$defs/A"}}}, "/properties/r: does not admit null"},
	}
	for _, tc := range cases {
		got := strings.Join(conformProblems(tc.schema), "\n")
		if (tc.want == "") != (got == "") || !strings.Contains(got, tc.want) {
			t.Errorf("%s: problems %q, want %q", tc.name, got, tc.want)
		}
	}
}
