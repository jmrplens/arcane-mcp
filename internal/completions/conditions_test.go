// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package completions

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/prompts"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// The tests in this file close the conditions gobco showed evaluated one way
// only and the mutants gremlins showed living (make coverage-conditions /
// coverage-mutants PKG=./internal/completions).

func TestComplete_UnknownReferenceType_GivesAnEmptyList(t *testing.T) {
	f := newFake(t)
	h, _ := newHandler(t, f)
	req := &mcp.CompleteRequest{Params: &mcp.CompleteParams{
		Ref:      &mcp.CompleteReference{Type: "ref/other", Name: "diagnose_container", URI: containerTemplate},
		Argument: mcp.CompleteParamsArgument{Name: "containerId"},
	}}
	if got := complete(t, h, req); len(got.Values) != 0 {
		t.Errorf("values = %q, want none", got.Values)
	}
	if seen := f.requests(); len(seen) != 0 {
		t.Errorf("requests = %v, want none", seen)
	}
}

func TestMatch_LabelContainingTheText_RanksAsContains(t *testing.T) {
	items := []item{
		{value: "proxy", labels: []string{"my-webfront"}},
		{value: "web"},
		{value: "other", labels: []string{"nothing"}},
		{value: "db-web", labels: []string{"database", "postgres"}},
	}
	got := match(items, "web")
	if want := []string{"web", "proxy", "db-web"}; !slices.Equal(got, want) {
		t.Errorf("match = %q, want %q", got, want)
	}
}

func TestForArg_UnknownNames_HaveNoCompleter(t *testing.T) {
	cat := catalog(t)
	tests := []struct {
		name string
		got  *completer
	}{
		{"prompt ID argument without a source", forPromptArg(cat, prompts.Arg{Name: "noSuchId", Kind: prompts.KindID})},
		{"prompt list argument without a source", forPromptArg(cat, prompts.Arg{Name: "noSuchIds", Kind: prompts.KindIDList})},
		{"template variable without a source", forTemplateVar(cat, "noSuchVar")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.got != nil {
				t.Errorf("completer = %+v, want nil", tt.got)
			}
		})
	}
	if c := forPromptArg(cat, prompts.Arg{Name: prompts.ArgContainerID, Kind: prompts.KindIDList}); c == nil || !c.list {
		t.Errorf("list argument with a source = %+v, want a list completer", c)
	}
}

func TestSplitList_EmptyItems(t *testing.T) {
	c := &completer{list: true, upper: true}
	tests := []struct {
		typed    string
		wantHead string
		wantLast string
		chosen   []string
	}{
		{",c", "", "c", nil},
		{" , ,c", "", "c", nil},
		{"high,,c", "HIGH,", "c", []string{"HIGH"}},
		{"high, low ,", "HIGH,LOW,", "", []string{"HIGH", "LOW"}},
	}
	for _, tt := range tests {
		t.Run(tt.typed, func(t *testing.T) {
			head, chosen, last, ok := c.splitList(tt.typed)
			if !ok || head != tt.wantHead || last != tt.wantLast || len(chosen) != len(tt.chosen) {
				t.Fatalf("splitList(%q) = %q, %v, %q, %v", tt.typed, head, chosen, last, ok)
			}
			for _, v := range tt.chosen {
				if !chosen[v] {
					t.Errorf("%q not chosen: %v", v, chosen)
				}
			}
		})
	}
}

func TestFetchTimeout_FollowsAShorterActionDeadline(t *testing.T) {
	tests := []struct {
		name   string
		action time.Duration
		want   time.Duration
	}{
		{"unset", 0, FetchTimeout},
		{"shorter", FetchTimeout / 2, FetchTimeout / 2},
		{"equal", FetchTimeout, FetchTimeout},
		{"longer", 2 * FetchTimeout, FetchTimeout},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := &Handler{policy: toolutil.Policy{ActionTimeout: tt.action}}
			if got := h.fetchTimeout(); got != tt.want {
				t.Errorf("fetchTimeout = %v, want %v", got, tt.want)
			}
		})
	}
}

// customSource is a source over a handler-run spec that records the
// arguments it was called with.
func customSource(ctxArgs []string, data map[string]any, seen *[]map[string]any) *source {
	spec := &toolutil.ActionSpec{
		ID: "x.list", Domain: "x", Action: "list",
		InputSchema: map[string]any{"type": "object"},
		Handler: func(_ context.Context, _ *toolutil.Deps, _ *toolutil.ActionSpec, args map[string]any) (*toolutil.Result, error) {
			*seen = append(*seen, args)
			if data == nil {
				return nil, nil //nolint:nilnil // a nil result is the case under test
			}
			return &toolutil.Result{Data: data}, nil
		},
	}
	return &source{spec: spec, context: ctxArgs, items: func(d map[string]any) []item {
		var out []item
		for _, v := range strs(d, "values") {
			out = append(out, item{value: v})
		}
		out = append(out, item{value: ""})
		return out
	}}
}

func TestLookup_ContextLeftOut_KeysTheCache(t *testing.T) {
	data := map[string]any{"values": []any{"a", "", 3, "b"}}
	tests := []struct {
		name    string
		context []string
		given   map[string]string
		wantKey string
	}{
		{"environment left out is the server's default", []string{argEnvironmentID}, nil, "x.list\x000"},
		{"another optional argument left out stays empty", []string{argProjectID}, nil, "x.list\x00"},
		{"a given argument is passed", []string{argProjectID}, map[string]string{argProjectID: "p1"}, "x.list\x00p1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var seen []map[string]any
			h := New(catalog(t), &toolutil.Deps{Client: testDeps(t, "http://127.0.0.1:1", "k").Client, EnvironmentID: "0"}, quiet)
			items, ok := h.lookup(context.Background(), customSource(tt.context, data, &seen), tt.given)
			if !ok {
				t.Fatal("lookup failed")
			}
			var values []string
			for _, it := range items {
				values = append(values, it.value)
			}
			if !slices.Equal(values, []string{"a", "b"}) {
				t.Errorf("values = %q, want [a b] (empty and non-string values dropped)", values)
			}
			h.cache.mu.Lock()
			_, cached := h.cache.entries[tt.wantKey]
			h.cache.mu.Unlock()
			if !cached {
				t.Errorf("no cache entry %q", tt.wantKey)
			}
			if len(seen) != 1 {
				t.Fatalf("calls = %d", len(seen))
			}
			if v, set := seen[0][argEnvironmentID]; set {
				t.Errorf("environmentId passed as %v; a left-out argument is not sent", v)
			}
		})
	}
}

func TestRun_FailuresAndEmptyAnswers(t *testing.T) {
	client := testDeps(t, "http://127.0.0.1:1", "k").Client
	var seen []map[string]any
	tests := []struct {
		name    string
		deps    *toolutil.Deps
		src     *source
		wantErr error
		anyErr  bool
	}{
		{"no deps", nil, customSource(nil, nil, &seen), errNoClient, true},
		{"no client", &toolutil.Deps{}, customSource(nil, nil, &seen), errNoClient, true},
		{"nil result", &toolutil.Deps{Client: client}, customSource(nil, nil, &seen), nil, false},
		{"nil data", &toolutil.Deps{Client: client}, func() *source {
			s := customSource(nil, nil, &seen)
			s.spec.Handler = func(context.Context, *toolutil.Deps, *toolutil.ActionSpec, map[string]any) (*toolutil.Result, error) {
				return &toolutil.Result{}, nil
			}
			return s
		}(), nil, false},
		{"invalid arguments", &toolutil.Deps{Client: client}, func() *source {
			s := customSource(nil, nil, &seen)
			s.spec.InputSchema = map[string]any{"type": "object", "required": []any{"must"}, "properties": map[string]any{"must": map[string]any{"type": "string"}}}
			return s
		}(), nil, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := &Handler{deps: tt.deps}
			items, err := h.run(context.Background(), tt.src, map[string]any{})
			if (err != nil) != tt.anyErr || (tt.wantErr != nil && !errors.Is(err, tt.wantErr)) {
				t.Fatalf("err = %v, want %v (any: %v)", err, tt.wantErr, tt.anyErr)
			}
			if len(items) != 0 {
				t.Errorf("items = %+v, want none", items)
			}
			if tt.anyErr && tt.wantErr == nil && !strings.Contains(err.Error(), "must") {
				t.Errorf("err = %v, want the validation failure", err)
			}
		})
	}
}

func TestMatch_BareDigestPrefix_RanksAboveContains(t *testing.T) {
	items := []item{{value: "x-bdf5"}, {value: "sha256:bdf5aa"}}
	if got, want := match(items, "bdf5"), []string{"sha256:bdf5aa", "x-bdf5"}; !slices.Equal(got, want) {
		t.Errorf("match = %q, want %q", got, want)
	}
}

func TestResult_ExactlyMaxValues_HasNoMore(t *testing.T) {
	tests := []struct {
		n       int
		hasMore bool
	}{
		{MaxValues - 1, false},
		{MaxValues, false},
		{MaxValues + 1, true},
	}
	for _, tt := range tests {
		values := make([]string, tt.n)
		got := result(values).Completion
		if got.HasMore != tt.hasMore || len(got.Values) != min(tt.n, MaxValues) {
			t.Errorf("result(%d values) = %d values, hasMore %v, total %d", tt.n, len(got.Values), got.HasMore, got.Total)
		}
	}
}

func TestStrs_KeepsOnlyNonEmptyStrings(t *testing.T) {
	got := strs(map[string]any{"k": []any{"a", "", 3, nil, "b"}}, "k")
	if want := []string{"a", "b"}; !slices.Equal(got, want) {
		t.Errorf("strs = %q, want %q", got, want)
	}
}

func TestCache_BelowTheCap_KeepsEveryList(t *testing.T) {
	c := newCache(time.Minute)
	fetch := func(context.Context) ([]item, error) { return nil, nil }
	for i := range maxEntries {
		if _, err := c.get(context.Background(), strconv.Itoa(i), fetch, time.Second); err != nil {
			t.Fatal(err)
		}
	}
	c.mu.Lock()
	n := len(c.entries)
	c.mu.Unlock()
	if n != maxEntries {
		t.Errorf("entries = %d, want %d: nothing is dropped before the cache is full", n, maxEntries)
	}
}
