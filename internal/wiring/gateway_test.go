// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package wiring_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/config"
	"github.com/jmrplens/arcane-mcp/v3/internal/surfacecall"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
	"github.com/jmrplens/arcane-mcp/v3/internal/wiring"
)

// gatewayName is what a served name may hold: MCP gateways and clients
// accept tool names of letters, digits, underscore, hyphen and dot, and
// prompt and resource names the same.
var gatewayName = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,128}$`)

// gatewayProblem says why s is not gateway-safe prose, or "": printable
// ASCII, tab and newline only. Some gateways validate a catalog before
// admitting the server and refuse "unsafe characters" as a class, so served
// prose stays ASCII (gitlab-mcp-server's audit_gateway_chars policy).
func gatewayProblem(s string) string {
	for i, r := range s {
		if r == '\n' || r == '\t' || (r >= 0x20 && r < 0x7f) {
			continue
		}
		start := max(i-30, 0)
		return fmt.Sprintf("%q at byte %d in %q", r, i, s[start:min(i+30, len(s))])
	}
	return ""
}

// semicolonProblem says where s holds a semicolon, or "". The gateway rule
// adopted from gitlab-mcp-server (D47): no ';' in any text the server itself
// authors and sends to a client, because some MCP gateways refused it.
func semicolonProblem(s string) string {
	i := strings.IndexByte(s, ';')
	if i < 0 {
		return ""
	}
	start := max(i-40, 0)
	return fmt.Sprintf("%d ';' (first at byte %d in %q)", strings.Count(s, ";"), i, s[start:min(i+40, len(s))])
}

// schemaProse calls f with every description and title in schema, at any
// depth, after a JSON round trip, as a gateway reads it.
func schemaProse(schema any, f func(string)) {
	raw, err := json.Marshal(schema)
	if err != nil || schema == nil {
		return
	}
	var decoded any
	if json.Unmarshal(raw, &decoded) != nil {
		return
	}
	var walk func(any)
	walk = func(v any) {
		switch t := v.(type) {
		case map[string]any:
			for k, x := range t {
				if s, ok := x.(string); ok && (k == "description" || k == "title") {
					f(s)
					continue
				}
				walk(x)
			}
		case []any:
			for _, x := range t {
				walk(x)
			}
		}
	}
	walk(decoded)
}

// gatewayCheck reports what a surface serves that a gateway may refuse.
// semicolons counts the items that break the no-semicolon rule.
type gatewayCheck struct {
	t          *testing.T
	surface    string
	semicolons *int
}

func (g gatewayCheck) prose(where, s string) {
	g.t.Helper()
	if p := gatewayProblem(s); p != "" {
		g.t.Errorf("%s surface, %s: %s", g.surface, where, p)
	}
	if p := semicolonProblem(s); p != "" {
		*g.semicolons++
		g.t.Errorf("gateway rule (no ';' in served text, D47): %s surface, %s: %s", g.surface, where, p)
	}
}

func (g gatewayCheck) name(kind, n string) {
	g.t.Helper()
	if !gatewayName.MatchString(n) {
		g.t.Errorf("%s name %q is not gateway-safe", kind, n)
	}
}

// tools checks every tool's name, title, annotation title and description,
// and the prose of its input and output schemas.
func (g gatewayCheck) tools(ctx context.Context, cs *mcp.ClientSession) {
	g.t.Helper()
	res, err := cs.ListTools(ctx, &mcp.ListToolsParams{})
	if err != nil {
		g.t.Fatal(err)
	}
	for _, tool := range res.Tools {
		where := "tool " + tool.Name
		g.name("tool", tool.Name)
		g.prose(where+" title", tool.Title)
		g.prose(where+" description", tool.Description)
		if tool.Annotations != nil {
			g.prose(where+" annotation title", tool.Annotations.Title)
		}
		schemaProse(tool.InputSchema, func(s string) { g.prose(where+" input schema", s) })
		schemaProse(tool.OutputSchema, func(s string) { g.prose(where+" output schema", s) })
	}
}

// prompts checks every prompt and argument.
func (g gatewayCheck) prompts(ctx context.Context, cs *mcp.ClientSession) {
	g.t.Helper()
	res, err := cs.ListPrompts(ctx, &mcp.ListPromptsParams{})
	if err != nil {
		g.t.Fatal(err)
	}
	for _, p := range res.Prompts {
		g.name("prompt", p.Name)
		g.prose("prompt "+p.Name, p.Title+" "+p.Description)
		for _, a := range p.Arguments {
			g.name("prompt argument", a.Name)
			g.prose("prompt "+p.Name+" argument "+a.Name, a.Title+" "+a.Description)
		}
	}
}

// resources checks every resource and resource template.
func (g gatewayCheck) resources(ctx context.Context, cs *mcp.ClientSession) {
	g.t.Helper()
	res, err := cs.ListResources(ctx, &mcp.ListResourcesParams{})
	if err != nil {
		g.t.Fatal(err)
	}
	for _, r := range res.Resources {
		g.name("resource", r.Name)
		g.prose("resource "+r.Name, r.Title+" "+r.Description)
	}
	tpl, err := cs.ListResourceTemplates(ctx, &mcp.ListResourceTemplatesParams{})
	if err != nil {
		g.t.Fatal(err)
	}
	for _, r := range tpl.ResourceTemplates {
		g.name("resource template", r.Name)
		g.prose("resource template "+r.Name, r.Title+" "+r.Description)
	}
}

// contents checks the text of every fixed resource: the guides and the
// action manifest are the server's own prose. A read that fails (a data
// resource the fake Arcane does not answer) has nothing served to check.
func (g gatewayCheck) contents(ctx context.Context, cs *mcp.ClientSession) {
	g.t.Helper()
	res, err := cs.ListResources(ctx, &mcp.ListResourcesParams{})
	if err != nil {
		g.t.Fatal(err)
	}
	for _, r := range res.Resources {
		got, readErr := cs.ReadResource(ctx, &mcp.ReadResourceParams{URI: r.URI})
		if readErr != nil {
			continue
		}
		for _, c := range got.Contents {
			g.prose("resource "+r.Name+" contents", c.Text)
		}
	}
}

// Everything a client lists, on every surface and with output schemas on,
// is gateway-safe: names match gatewayName, and the server's instructions,
// every title and description (of tools, their input and output schemas,
// prompts and their arguments, resources and templates) and the text of
// every fixed resource are ASCII and hold no semicolon.
//
// The semicolon rule is gitlab-mcp-server's, adopted on 2026-10-27 after
// some MCP gateways refused ';' in served text (D47). Arcane's own prose is
// folded by openapi.Parse (openapi.NoSemicolons), the server's usage notes
// and texts are written without it. Each offending item is reported on its
// own, with its surface, and the count closes each surface.
func TestNewServer_ServedTextIsGatewaySafe(t *testing.T) {
	cat := catalog(t)
	srv, _ := fakeArcane(t)
	for _, surface := range surfacecall.Surfaces {
		t.Run(surface, func(t *testing.T) {
			server, err := wiring.NewServer(cat, deps(t, srv.URL), wiring.Options{Surface: surface, Policy: toolutil.Policy{SafeMode: true}})
			if err != nil {
				t.Fatal(err)
			}
			cs := connectServer(t, server)
			g := gatewayCheck{t: t, surface: surface, semicolons: new(int)}
			g.prose("instructions", cs.InitializeResult().Instructions)
			g.tools(t.Context(), cs)
			g.prompts(t.Context(), cs)
			g.resources(t.Context(), cs)
			g.contents(t.Context(), cs)
			if *g.semicolons > 0 {
				t.Errorf("gateway rule (no ';' in served text, D47): %s surface serves %d items with a semicolon", surface, *g.semicolons)
			}
		})
	}
}

// semicolonProblem itself: what passes and what is reported.
func TestSemicolonProblem(t *testing.T) {
	tests := []struct {
		name, in, want string
	}{
		{"none", "Plain text, with punctuation (ok).", ""},
		{"empty", "", ""},
		{"one", "a; b", `1 ';' (first at byte 1 in "a; b")`},
		{"two", "x;y;", `2 ';' (first at byte 1 in "x;y;")`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := semicolonProblem(tt.in); got != tt.want {
				t.Errorf("semicolonProblem(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

// gatewayProblem itself: what passes and what is reported.
func TestGatewayProblem(t *testing.T) {
	tests := []struct {
		in   string
		want bool
	}{
		{"Plain text; with punctuation (ok).\n\tIndented.", false},
		{"", false},
		{"group \u2192 role", true},
		{"token \u2014 store it", true},
		{"bell\a", true},
		{"del\x7f", true},
	}
	for _, tt := range tests {
		if got := gatewayProblem(tt.in) != ""; got != tt.want {
			t.Errorf("gatewayProblem(%q) reported %v, want %v", tt.in, got, tt.want)
		}
	}
}

// rootCombinators are the keywords some model APIs refuse at the root of a
// tool's input schema: the Anthropic Messages API answers 400 for the whole
// request ("input_schema does not support oneOf, allOf, or anyOf at the top
// level") when any one tool has one (gitlab-mcp-server 59a21430).
var rootCombinators = []string{"allOf", "anyOf", "oneOf", "not", "if", "then", "else"}

// schemaShapeProblems says what is wrong with the root of a tool's input and
// output schemas, as a client reads them after a JSON round trip: each must
// be type object, and the input schema holds no combinator at its root.
func schemaShapeProblems(tool *mcp.Tool) []string {
	var problems []string
	root := func(what string, schema any) map[string]any {
		raw, err := json.Marshal(schema)
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s: %v", what, err))
			return nil
		}
		var m map[string]any
		if json.Unmarshal(raw, &m) != nil {
			problems = append(problems, what+" is not a JSON object")
			return nil
		}
		if m["type"] != "object" {
			problems = append(problems, fmt.Sprintf("%s has type %v at its root, not object", what, m["type"]))
		}
		return m
	}
	if in := root("input schema", tool.InputSchema); in != nil {
		for _, k := range rootCombinators {
			if _, ok := in[k]; ok {
				problems = append(problems, "input schema has "+k+" at its root")
			}
		}
	}
	if tool.OutputSchema != nil {
		root("output schema", tool.OutputSchema)
	}
	return problems
}

// Every tool every surface serves keeps a schema root strict model APIs
// accept, with output schemas on and off, and on catalogs that withhold
// actions (read-only, exclusions), whose meta tools serve fewer actions.
func TestNewServer_ToolSchemaRootsAreObjects(t *testing.T) {
	srv, _ := fakeArcane(t)
	catalogs := map[string]wiring.Options{
		"full":      {},
		"read-only": {Catalog: actioncatalog.Options{ReadOnly: true}},
		"excluded":  {Catalog: actioncatalog.Options{Exclude: []string{"container.delete", "image", "arcane_volume_list"}}},
	}
	for name, opts := range catalogs {
		cat, err := wiring.BuildCatalog(opts)
		if err != nil {
			t.Fatal(err)
		}
		for _, surface := range surfacecall.Surfaces {
			for _, outputs := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/%s/outputs=%t", name, surface, outputs), func(t *testing.T) {
					checkSchemaRoots(t, cat, deps(t, srv.URL), surface, outputs)
				})
			}
		}
	}
}

// checkSchemaRoots lists the tools of cat on surface and reports every
// schema root strict model APIs refuse.
func checkSchemaRoots(t *testing.T, cat *actioncatalog.Catalog, d *toolutil.Deps, surface string, outputs bool) {
	t.Helper()
	server, err := wiring.NewServer(cat, d, wiring.Options{Surface: surface, Policy: toolutil.Policy{NoOutputSchemas: !outputs}})
	if err != nil {
		t.Fatal(err)
	}
	res, err := connectServer(t, server).ListTools(t.Context(), &mcp.ListToolsParams{})
	if err != nil {
		t.Fatal(err)
	}
	withOutput := 0
	for _, tool := range res.Tools {
		for _, p := range schemaShapeProblems(tool) {
			t.Errorf("%s: %s", tool.Name, p)
		}
		if tool.OutputSchema != nil {
			withOutput++
		}
	}
	if len(res.Tools) == 0 || (outputs && withOutput != len(res.Tools) && surface != config.SurfaceDynamic) || (outputs && surface == config.SurfaceDynamic && withOutput != 2) {
		t.Errorf("%d tools, %d with an output schema: the check read nothing", len(res.Tools), withOutput)
	}
}

// The check catches a hand-made overlay whose input schema has a root
// oneOf, on the surface that serves an action's schema as its own.
func TestSchemaShapeProblems_RootCombinatorCaught(t *testing.T) {
	spec := toolutil.ActionSpec{
		ID: "probe.pick", Domain: "probe", Action: "pick", OperationID: "op-probe-pick",
		Title: "Pick one", Description: "A synthetic action with a root oneOf.",
		InputSchema: map[string]any{
			"type":       "object",
			"properties": map[string]any{"a": map[string]any{"type": "string"}, "b": map[string]any{"type": "string"}},
			"oneOf":      []any{map[string]any{"required": []any{"a"}}, map[string]any{"required": []any{"b"}}},
		},
		Handler: func(context.Context, *toolutil.Deps, *toolutil.ActionSpec, map[string]any) (*toolutil.Result, error) {
			return &toolutil.Result{}, nil
		},
		OutputSchema: toolutil.AnswerOutputSchema(),
	}
	cat, err := actioncatalog.Build([]toolutil.ActionSpec{spec}, actioncatalog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	server, err := wiring.NewServer(cat, &toolutil.Deps{EnvironmentID: "0"}, wiring.Options{Surface: config.SurfaceIndividual})
	if err != nil {
		t.Fatal(err)
	}
	res, err := connectServer(t, server).ListTools(t.Context(), &mcp.ListToolsParams{})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Tools) != 1 {
		t.Fatalf("%d tools, want 1", len(res.Tools))
	}
	if got := schemaShapeProblems(res.Tools[0]); !slices.Equal(got, []string{"input schema has oneOf at its root"}) {
		t.Errorf("problems %q, want the root oneOf", got)
	}
	// And the shapes it reads besides: a root that is not an object, and an
	// output schema of another type.
	odd := &mcp.Tool{InputSchema: map[string]any{"type": "array", "anyOf": []any{}}, OutputSchema: map[string]any{"type": "string"}}
	want := []string{"input schema has type array at its root, not object", "input schema has anyOf at its root", "output schema has type string at its root, not object"}
	if got := schemaShapeProblems(odd); !slices.Equal(got, want) {
		t.Errorf("problems %q, want %q", got, want)
	}
	if got := schemaShapeProblems(&mcp.Tool{InputSchema: []any{}}); !slices.Equal(got, []string{"input schema is not a JSON object"}) {
		t.Errorf("a non-object schema: %q", got)
	}
}

// A catalog action without an output schema stops the individual surface's
// server (D59, gitlab-mcp-server's words), and only that surface: the meta
// and dynamic tools declare the dispatch schema whatever the action's.
func TestNewServer_IndividualRefusesAnActionWithoutAnOutputSchema(t *testing.T) {
	cat, err := actioncatalog.Build([]toolutil.ActionSpec{{
		ID: "probe.get", Domain: "probe", Action: "get", OperationID: "op-probe-get",
		Title: "Get probe", Description: "A synthetic action without an output schema.",
		InputSchema: map[string]any{"type": "object"},
		Handler: func(context.Context, *toolutil.Deps, *toolutil.ActionSpec, map[string]any) (*toolutil.Result, error) {
			return &toolutil.Result{}, nil
		},
	}}, actioncatalog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, surface := range []string{config.SurfaceDynamic, config.SurfaceMeta, config.SurfaceIndividual} {
		server, newErr := wiring.NewServer(cat, &toolutil.Deps{EnvironmentID: "0"}, wiring.Options{Surface: surface})
		if surface != config.SurfaceIndividual {
			if newErr != nil || server == nil {
				t.Errorf("%s: %v", surface, newErr)
			}
			continue
		}
		if server != nil || newErr == nil || newErr.Error() != `individual tool "arcane_probe_get" output schema is required` {
			t.Errorf("%s: server %v, err %v", surface, server, newErr)
		}
	}
}

// The text of a tool result the server writes is held to D47 too (printable
// ASCII, no ';'), on every surface, where its own marks show: the page line
// of a list, a table cell cut short, the note on parts of Arcane's answer
// sent as null with its values cut, a safe-mode preview with its body cut,
// and an error's hint. Arcane's data here is ASCII without ';', so anything
// else in the text is the server's. TestNewServer_ServedTextIsGatewaySafe
// reads what the server lists, never a call's answer, which is how a U+2026
// ellipsis and an em dash in result text went unnoticed until 2026-11-13.
func TestCall_ServedResultTextIsGatewaySafe(t *testing.T) {
	items := make([]string, 30)
	for i := range items {
		items[i] = fmt.Sprintf(`{"id":"c%d","names":["web%d"],"image":%q,"created":%q}`, i, i, strings.Repeat("i", 300), strings.Repeat("x", 300))
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/agents/0/containers" {
			_, _ = io.WriteString(w, `{"success":true,"data":[`+strings.Join(items, ",")+`],"pagination":{"totalItems":90,"currentPage":1,"totalPages":3,"itemsPerPage":30}}`)
			return
		}
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"title":"Not Found","status":404,"detail":"no such container"}`)
	}))
	t.Cleanup(srv.Close)
	cat := catalog(t)
	calls := []struct {
		name   string
		id     string
		args   map[string]any
		safe   bool
		marker string
	}{
		{"a list with pages, long cells and a cut conform note", "container.list", nil, false, "(cut at 4000 bytes)"},
		{"a preview with its body cut", "volume.create", map[string]any{"name": "v1", "labels": map[string]any{"big": strings.Repeat("y", 3000)}}, true, "NOT EXECUTED"},
		{"an error with its hint", "container.get", map[string]any{"containerId": "nope"}, false, "container.list"},
	}
	for _, surface := range surfacecall.Surfaces {
		for _, c := range calls {
			caller, err := surfacecall.Connect(t.Context(), surface, cat, deps(t, srv.URL), toolutil.Policy{SafeMode: c.safe})
			if err != nil {
				t.Fatal(err)
			}
			res, err := caller.Call(t.Context(), c.id, c.args, false)
			_ = caller.Close()
			if err != nil {
				t.Fatalf("%s %s: %v", surface, c.name, err)
			}
			if !strings.Contains(res.Text, c.marker) {
				t.Fatalf("%s %s: the text lacks %q, so the case does not test what it says:\n%s", surface, c.name, c.marker, res.Text)
			}
			if p := gatewayProblem(res.Text); p != "" {
				t.Errorf("%s %s: result text is not printable ASCII (D47): %s", surface, c.name, p)
			}
			if p := semicolonProblem(res.Text); p != "" {
				t.Errorf("%s %s: result text has %s (D47)", surface, c.name, p)
			}
		}
	}
}
