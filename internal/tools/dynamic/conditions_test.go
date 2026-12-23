// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package dynamic_test

// Cases for conditions gobco reported as evaluated only one way, and for
// mutants gremlins reported as surviving (make coverage-conditions /
// coverage-mutants PKG=./internal/tools/dynamic).

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/dynamic"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

func noop(context.Context, *toolutil.Deps, *toolutil.ActionSpec, map[string]any) (*toolutil.Result, error) {
	return &toolutil.Result{Text: "ran"}, nil
}

// smallCatalog builds a catalog of hand-written actions; each entry is
// "domain.action" with an optional title after a space.
func smallCatalog(t *testing.T, entries ...string) *actioncatalog.Catalog {
	t.Helper()
	specs := make([]toolutil.ActionSpec, 0, len(entries))
	for _, e := range entries {
		id, title, _ := strings.Cut(e, " ")
		if title == "" {
			title = id
		}
		domain, action, _ := strings.Cut(id, ".")
		specs = append(specs, toolutil.ActionSpec{
			ID: id, Domain: domain, Action: action, OperationID: "op-" + domain + "-" + action,
			Title: title, Description: title + ".", InputSchema: map[string]any{"type": "object"}, Handler: noop,
		})
	}
	cat, err := actioncatalog.Build(specs, actioncatalog.Options{})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return cat
}

func findIDs(t *testing.T, r *dynamic.Registry, q string) []string {
	t.Helper()
	out, err := r.Find(dynamic.FindInput{Query: q, Limit: 50})
	if err != nil {
		t.Fatalf("Find(%q): %v", q, err)
	}
	ids := make([]string, len(out.Results))
	for i, m := range out.Results {
		ids[i] = m.ID
	}
	return ids
}

func TestFind_EqualScores_OrderedByID(t *testing.T) {
	r := dynamic.NewRegistry(smallCatalog(t, "beta.frob", "alpha.frob", "gamma.frob"))
	if got := strings.Join(findIDs(t, r, "frob"), ","); got != "alpha.frob,beta.frob,gamma.frob" {
		t.Fatalf("ties = %s, want ID order", got)
	}
}

func TestFind_RepeatedAndEquivalentWords_CountedOnce(t *testing.T) {
	r := registry(t)
	tests := []struct{ repeated, plain string }{
		{"container container", "container"},
		{"list containers containers", "list containers"},
		{"delete remove volume", "delete volume"},
	}
	for _, tt := range tests {
		t.Run(tt.repeated, func(t *testing.T) {
			got, want := strings.Join(findIDs(t, r, tt.repeated), ","), strings.Join(findIDs(t, r, tt.plain), ",")
			if got != want {
				t.Fatalf("Find(%q) =\n%s\nwant the same as Find(%q) =\n%s", tt.repeated, got, tt.plain, want)
			}
		})
	}
}

func TestFindTool_UnderLimit_NoNote(t *testing.T) {
	cat := smallCatalog(t, "alpha.frob", "beta.zap")
	cs := connect(t, cat, &toolutil.Deps{}, toolutil.Policy{})
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: dynamic.FindToolName, Arguments: map[string]any{"query": "frob"}})
	if err != nil {
		t.Fatalf("CallTool: %v", err)
	}
	got := text(t, res)
	if !strings.HasPrefix(got, "Found 1 action(s) for \"frob\".\n\n```json\n") {
		t.Fatalf("text = %q", got)
	}
}

func TestFind_PlainVerbPreferredOnTies(t *testing.T) {
	// "widget" names the domain only: the bare resource means its list/get.
	r := dynamic.NewRegistry(smallCatalog(t, "widget.archive", "widget.get", "widget.list", "widget.zap"))
	ids := findIDs(t, r, "widget")
	if len(ids) != 4 || ids[0] != "widget.get" || ids[1] != "widget.list" {
		t.Fatalf("Find(widget) = %v, want get and list first", ids)
	}
}

// act is a hand-written action whose title (and description) is title and
// whose input schema has props.
func act(id, title string, props map[string]any) toolutil.ActionSpec {
	domain, action, _ := strings.Cut(id, ".")
	schema := map[string]any{"type": "object"}
	if props != nil {
		schema["properties"] = props
	}
	return toolutil.ActionSpec{
		ID: id, Domain: domain, Action: action, OperationID: "op-" + strings.ReplaceAll(id, ".", "-"),
		Title: title, Description: title + ".", InputSchema: schema, Handler: noop,
	}
}

// withOperation gives spec the operation ID op and the aliases.
func withOperation(spec toolutil.ActionSpec, op string, aliases ...string) toolutil.ActionSpec {
	spec.OperationID = op
	spec.Aliases = aliases
	return spec
}

func registryOf(t *testing.T, specs ...toolutil.ActionSpec) *dynamic.Registry {
	t.Helper()
	cat, err := actioncatalog.Build(specs, actioncatalog.Options{})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return dynamic.NewRegistry(cat)
}

// TestFind_Ranking_Rules pins each scoring rule with two actions whose order
// that rule alone decides.
func TestFind_Ranking_Rules(t *testing.T) {
	tests := []struct {
		name  string
		specs []toolutil.ActionSpec
		query string
		want  string
	}{
		{
			// zap.alpha would lose the ID tie-break without the exact-ID bonus.
			"exact ID wins",
			[]toolutil.ActionSpec{act("alpha.zap", "alpha.zap", nil), act("zap.alpha", "zap.alpha", nil)},
			"zap.alpha", "zap.alpha,alpha.zap",
		},
		{
			"exact operation ID wins",
			[]toolutil.ActionSpec{act("alpha.zap", "alpha.zap", nil), act("zap.alpha", "zap.alpha", nil)},
			"op-zap-alpha", "zap.alpha,alpha.zap",
		},
		{
			// b.qux matches both words in its title (6+6, +16 for two query
			// words); a.frob matches one as its action (12, +4).
			"covering more query words wins",
			[]toolutil.ActionSpec{act("a.frob", "a.frob", nil), act("b.qux", "frob zork", nil)},
			"frob zork", "b.qux,a.frob",
		},
		{
			// b.qux: three title words, 18 + 3*3*4 = 54. frob.zork: domain and
			// action, 22 + 2*2*4 + 15 = 53. The squared bonus decides.
			"coverage bonus grows with the square",
			[]toolutil.ActionSpec{act("b.qux", "frob zork quux", nil), act("frob.zork", "frob.zork", nil)},
			"frob zork quux", "b.qux,frob.zork",
		},
		{
			// aaa_bbb.frob: action 12 + 4 + 20 (the rest is the action) = 36,
			// with no domain word named and so no penalty for its two.
			// frob.list: domain 10 + 4 + 20 (bare resource) + 1 (plain verb) = 35.
			"unnamed domain words cost nothing when no domain word matched",
			[]toolutil.ActionSpec{act("aaa_bbb.frob", "aaa_bbb.frob", nil), act("frob.list", "frob.list", nil)},
			"frob", "aaa_bbb.frob,frob.list",
		},
		{
			// frob.aaa_bbb: domain 10 + 4 = 14, no action word matched and so no
			// penalty for its two. zzz.get: title 6 + 4 + 1 (plain verb) = 11.
			"unnamed action words cost nothing when no action word matched",
			[]toolutil.ActionSpec{act("frob.aaa_bbb", "frob.aaa_bbb", nil), act("zzz.get", "frob", nil)},
			"frob", "frob.aaa_bbb,zzz.get",
		},
		{
			// w.frob: action 12 + 4 + 20 (the rest is the action) = 36, its one
			// action word matched and so not penalized. frob.list: 35.
			"matched action words cost nothing",
			[]toolutil.ActionSpec{act("frob.list", "frob.list", nil), act("w.frob", "w.frob", nil)},
			"frob", "w.frob,frob.list",
		},
		{
			// widget.list: 10 + 12 + 16 + 15 + 1. swarm_widget.list pays 5 for
			// the domain word the query did not name.
			"unnamed domain words cost when another matched",
			[]toolutil.ActionSpec{act("swarm_widget.list", "swarm_widget.list", nil), act("widget.list", "widget.list", nil)},
			"widget list", "widget.list,swarm_widget.list",
		},
		{
			// Both match by title (6 + 4); the plain verb list earns 1.
			"plain verb preferred",
			[]toolutil.ActionSpec{act("w.zap", "frob", nil), act("x.list", "frob", nil)},
			"frob", "x.list,w.zap",
		},
		{
			// Every query word is a stopword, so only the exact ID (do.it) and
			// the exact operation ID (zeta.list) score, 1000 each. do.it's
			// alias of stopwords alone equals the empty query (+20), and
			// zeta.list's plain verb earns 1: the bare-resource +20 needs a
			// matched domain word, which an empty query never has.
			"bare resource bonus needs a matched domain word",
			[]toolutil.ActionSpec{
				withOperation(act("do.it", "do.it", nil), "op-a", "the"),
				withOperation(act("zeta.list", "zeta.list", nil), "do.it"),
			},
			"do.it", "do.it,zeta.list",
		},
		{
			// The only match is the camel-case parameter fooBar's second word.
			"camel-case parameters split into words",
			[]toolutil.ActionSpec{act("w.zap", "w.zap", map[string]any{"fooBar": map[string]any{"type": "string"}})},
			"bar", "w.zap",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := strings.Join(findIDs(t, registryOf(t, tt.specs...), tt.query), ","); got != tt.want {
				t.Fatalf("Find(%q) = %s, want %s", tt.query, got, tt.want)
			}
		})
	}
}

func TestFind_ExactlyLimitMatches_NoNote(t *testing.T) {
	r := registryOf(t, act("a.frob", "a.frob", nil), act("b.frob", "b.frob", nil))
	out, err := r.Find(dynamic.FindInput{Query: "frob", Limit: 2})
	if err != nil {
		t.Fatalf("Find: %v", err)
	}
	if out.Matched != 2 || len(out.Results) != 2 || out.Note != "" {
		t.Fatalf("out = %+v, want both results and no note", out)
	}
}

func TestFind_ParamSummaryBeyondSchemaDetail(t *testing.T) {
	desc80 := strings.Repeat("d", 80)
	desc81 := strings.Repeat("e", 81)
	specs := []toolutil.ActionSpec{
		act("a.frob", "frob", nil), act("b.frob", "frob", nil), act("c.frob", "frob", nil),
		act("d.frob", "frob", nil), act("e.frob", "frob", nil),
		act("f.frob", "frob", map[string]any{
			"typed":   map[string]any{"type": "integer", "description": desc80},
			"untyped": map[string]any{"description": desc81},
			"bare":    map[string]any{"type": "string"},
		}),
		act("g.frob", "frob", nil),
	}
	out, err := registryOf(t, specs...).Find(dynamic.FindInput{Query: "frob"})
	if err != nil {
		t.Fatalf("Find: %v", err)
	}
	if len(out.Results) != 7 {
		t.Fatalf("results = %d", len(out.Results))
	}
	for i, m := range out.Results[:5] {
		if m.InputSchema == nil || m.Params != nil {
			t.Fatalf("result %d carries no schema: %+v", i, m)
		}
	}
	f, g := out.Results[5], out.Results[6]
	if f.ID != "f.frob" || f.InputSchema != nil {
		t.Fatalf("result 5 = %+v", f)
	}
	want := map[string]any{"typed": "integer: " + desc80, "untyped": "object: " + desc81[:77] + "...", "bare": "string:"}
	if toJSON(t, f.Params) != toJSON(t, want) {
		t.Fatalf("params = %v, want %v", f.Params, want)
	}
	if g.Params != nil {
		t.Fatalf("an action without parameters summarized as %v", g.Params)
	}
}

func toJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal %v: %v", v, err)
	}
	return string(b)
}

// A limit of 0 (left out) means the default, ten, not zero results.
func TestFind_ZeroLimitIsTheDefault(t *testing.T) {
	var specs []toolutil.ActionSpec
	for _, a := range []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k", "l"} {
		specs = append(specs, act("frob."+a, "frob "+a, nil))
	}
	out, err := registryOf(t, specs...).Find(dynamic.FindInput{Query: "frob"})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Results) != 10 || out.Matched != len(specs) {
		t.Fatalf("results = %d of %d matched, want 10 of %d", len(out.Results), out.Matched, len(specs))
	}
}
