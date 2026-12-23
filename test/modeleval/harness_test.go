// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package modeleval

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/modelcorpus"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/modelcorpus/modelrecord"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/modelcorpus/modelscore"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
	"github.com/jmrplens/arcane-mcp/v3/test/modeleval/provider"
)

var (
	catOnce sync.Once
	catVal  *actioncatalog.Catalog
)

func testCatalog(t *testing.T) *actioncatalog.Catalog {
	t.Helper()
	catOnce.Do(func() {
		c, err := tools.BuildCatalog(actioncatalog.Options{})
		if err != nil {
			panic(err)
		}
		catVal = c
	})
	return catVal
}

func reader(values map[string]string) func(string) string {
	return func(k string) string { return values[k] }
}

func TestConfig_Defaults(t *testing.T) {
	repo := t.TempDir()
	cfg, err := parseRunConfig(reader(map[string]string{SettingModels: "fake:perfect"}), repo)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(cfg.Surfaces, []string{"dynamic", "meta"}) || cfg.Repeat != 1 || cfg.TokenBudget != DefaultTokenBudget || cfg.Slice != DefaultSlice ||
		cfg.Dir != filepath.Join(repo, DefaultDir) || cfg.Target != filepath.Join(repo, DefaultTarget) || cfg.Spend || len(cfg.Cases) != 0 {
		t.Errorf("defaults %+v", cfg)
	}
}

func TestConfig_Values(t *testing.T) {
	repo := t.TempDir()
	abs := filepath.Join(t.TempDir(), "run") // absolute in the platform's form (/abs is not on Windows)
	cfg, err := parseRunConfig(reader(map[string]string{
		SettingModels: "anthropic:x", SettingSpend: "yes", SettingSurfaces: "meta, meta,dynamic",
		SettingCases: "r-01,R-01,d-03", SettingRepeat: "3", SettingTokenBudget: "1_000", SettingSlice: "0",
		SettingDir: abs, SettingTarget: "rel/target.json",
	}), repo)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(cfg.Surfaces, []string{"meta", "dynamic"}) || !slices.Equal(cfg.Cases, []string{"R-01", "D-03"}) ||
		cfg.Repeat != 3 || cfg.TokenBudget != 1000 || cfg.Slice != 0 || cfg.Dir != abs || cfg.Target != filepath.Join(repo, "rel", "target.json") {
		t.Errorf("values %+v", cfg)
	}
}

func TestConfig_Refusals(t *testing.T) {
	for name, values := range map[string]map[string]string{
		"no model":         {},
		"no consent":       {SettingModels: "anthropic:x"},
		"bad consent":      {SettingModels: "fake:perfect", SettingSpend: "ys"},
		"bad surface":      {SettingModels: "fake:perfect", SettingSurfaces: "all"},
		"unknown case":     {SettingModels: "fake:perfect", SettingCases: "Z-99"},
		"repeat 0":         {SettingModels: "fake:perfect", SettingRepeat: "0"},
		"repeat word":      {SettingModels: "fake:perfect", SettingRepeat: "two"},
		"budget too large": {SettingModels: "fake:perfect", SettingTokenBudget: "999999999999"},
		"slice negative":   {SettingModels: "fake:perfect", SettingSlice: "-1"},
	} {
		if _, err := parseRunConfig(reader(values), "/repo"); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if ok, err := parseConsent("X", "No"); ok || err != nil {
		t.Error("parseConsent(No)")
	}
}

func TestConfig_TargetAndCredentials(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "target.json")
	if _, err := loadTarget(path); err == nil {
		t.Error("a missing target loaded")
	}
	write := func(body string) {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("{")
	if _, err := loadTarget(path); err == nil {
		t.Error("a broken target loaded")
	}
	write(`{"version":1,"baseUrl":"http://x"}`)
	if _, err := loadTarget(path); err == nil {
		t.Error("a target without credentials loaded")
	}
	write(`{"version":1,"baseUrl":"http://x","username":"u","password":"p"}`)
	tg, err := loadTarget(path)
	if err != nil || tg.EnvironmentID != "0" {
		t.Errorf("target %+v %v", tg, err)
	}
	spec, _ := provider.ParseSpec("openai:m")
	key, base := credentials(reader(map[string]string{"OPENAI_API_KEY": " k ", "OPENAI_BASE_URL": "http://local/v1"}), spec)
	if key != "k" || base != "http://local/v1" {
		t.Errorf("credentials %q %q", key, base)
	}
	fake, _ := provider.ParseSpec("fake:perfect")
	if key, base = credentials(reader(nil), fake); key != "" || base != "" {
		t.Error("the fake has credentials")
	}
}

func raw(t *testing.T, v any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal %v: %v", v, err)
	}
	return b
}

func TestClassify(t *testing.T) {
	cat := testCatalog(t)
	served := func(names ...string) map[string]bool {
		m := map[string]bool{}
		for _, n := range names {
			m[n] = true
		}
		return m
	}
	dyn := served("arcane_find_action", "arcane_execute_action")
	tests := []struct {
		name, surface, tool string
		served              map[string]bool
		args                json.RawMessage
		action, outcome     string
		confirm             bool
	}{
		{"find", "dynamic", "arcane_find_action", dyn, raw(t, map[string]any{"query": "x"}), "", modelrecord.OutcomeDiscovery, false},
		{"execute ok", "dynamic", "arcane_execute_action", dyn, raw(t, map[string]any{"action": "container.list"}), "container.list", "", false},
		{"execute by tool name", "dynamic", "arcane_execute_action", dyn, raw(t, map[string]any{"action": "arcane_volume_list"}), "volume.list", "", false},
		{"execute unknown", "dynamic", "arcane_execute_action", dyn, raw(t, map[string]any{"action": "container.rename"}), "", modelrecord.OutcomeUnknownAction, false},
		{"execute malformed", "dynamic", "arcane_execute_action", dyn, json.RawMessage(`{"action":1}`), "", modelrecord.OutcomeMalformed, false},
		{"destructive without confirm", "dynamic", "arcane_execute_action", dyn, raw(t, map[string]any{"action": "volume.delete", "params": map[string]any{"volumeName": "v"}}), "volume.delete", modelrecord.OutcomeConfirmRequired, false},
		{"destructive with confirm", "dynamic", "arcane_execute_action", dyn, raw(t, map[string]any{"action": "volume.delete", "params": map[string]any{"volumeName": "v"}, "confirm": true}), "volume.delete", "", true},
		{"invalid params", "dynamic", "arcane_execute_action", dyn, raw(t, map[string]any{"action": "volume.get"}), "volume.get", modelrecord.OutcomeInvalidParams, false},
		{"unserved tool", "dynamic", "arcane_container", dyn, raw(t, map[string]any{}), "", modelrecord.OutcomeUnknownTool, false},
		{"meta ok", "meta", "arcane_volume", served("arcane_volume"), raw(t, map[string]any{"action": "get", "params": map[string]any{"volumeName": "v"}}), "volume.get", "", false},
		{"meta canonical id", "meta", "arcane_volume", served("arcane_volume"), raw(t, map[string]any{"action": "volume.list"}), "volume.list", "", false},
		{"meta other domain", "meta", "arcane_volume", served("arcane_volume"), raw(t, map[string]any{"action": "container.list"}), "", modelrecord.OutcomeUnknownAction, false},
		{"meta malformed", "meta", "arcane_volume", served("arcane_volume"), json.RawMessage(`[]`), "", modelrecord.OutcomeMalformed, false},
		{"individual destructive", "individual", "arcane_volume_delete", served("arcane_volume_delete"), raw(t, map[string]any{"volumeName": "v", "confirm": true}), "volume.delete", "", true},
		{"individual malformed", "individual", "arcane_volume_delete", served("arcane_volume_delete"), json.RawMessage(`"x"`), "", modelrecord.OutcomeMalformed, false},
		{"individual unknown", "individual", "arcane_nothing", served("arcane_nothing"), nil, "", modelrecord.OutcomeUnknownTool, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := classify(cat, tc.surface, tc.served, tc.tool, tc.args)
			if r.Action != tc.action || r.Outcome != tc.outcome || r.Confirm != tc.confirm {
				t.Errorf("classify = %+v", r)
			}
			if r.Action == "volume.delete" && (!r.Destructive || !r.Mutating || r.Params["confirm"] != nil) {
				t.Errorf("volume.delete flags or params %+v", r)
			}
		})
	}
}

func TestSettle(t *testing.T) {
	for _, tc := range []struct {
		predicted string
		isError   bool
		want      string
	}{
		{modelrecord.OutcomeDiscovery, false, modelrecord.OutcomeDiscovery},
		{modelrecord.OutcomeDiscovery, true, modelrecord.OutcomeDiscovery},
		{"", false, modelrecord.OutcomeOK},
		{modelrecord.OutcomeConfirmRequired, false, modelrecord.OutcomeOK},
		{modelrecord.OutcomeConfirmRequired, true, modelrecord.OutcomeConfirmRequired},
		{"", true, modelrecord.OutcomeUpstreamError},
	} {
		if got := settle(tc.predicted, tc.isError); got != tc.want {
			t.Errorf("settle(%q, %v) = %q, want %q", tc.predicted, tc.isError, got, tc.want)
		}
	}
}

func TestSlice(t *testing.T) {
	cat := testCatalog(t)
	var all []provider.Tool
	for _, s := range cat.Actions() {
		all = append(all, provider.Tool{Name: actioncatalog.IndividualToolName(s.ID)})
	}
	whole := sliceTools(cat, all, 0, "R-01", []string{"container"})
	if len(whole.Tools) != len(all) {
		t.Error("budget 0 cut the list")
	}
	s := sliceTools(cat, all, DefaultSlice, "R-01", []string{"container"})
	if len(s.Tools) != DefaultSlice || s.Named != len(cat.ByDomain("container")) || s.Overflowed {
		t.Errorf("slice %d tools, %d named", len(s.Tools), s.Named)
	}
	for _, a := range cat.ByDomain("container") {
		if !slices.ContainsFunc(s.Tools, func(t provider.Tool) bool { return t.Name == actioncatalog.IndividualToolName(a.ID) }) {
			t.Errorf("the slice lacks %s", a.ID)
		}
	}
	again := sliceTools(cat, all, DefaultSlice, "R-01", []string{"container"})
	for i := range s.Tools {
		if s.Tools[i].Name != again.Tools[i].Name {
			t.Fatal("the slice is not deterministic")
		}
	}
	if o := sliceTools(cat, all, 5, "R-01", []string{"container"}); !o.Overflowed || len(o.Tools) != o.Named {
		t.Errorf("an overflowing slice dropped a needed tool: %d of %d", len(o.Tools), o.Named)
	}
}

// At the edges: a budget the size of the list shows it whole in server
// order, and named tools that exactly fill the budget do not overflow it.
func TestSlice_Edges(t *testing.T) {
	cat := testCatalog(t)
	var all []provider.Tool
	for _, s := range cat.Actions() {
		all = append(all, provider.Tool{Name: actioncatalog.IndividualToolName(s.ID)})
	}
	exact := sliceTools(cat, all, len(all), "R-01", []string{"container"})
	inOrder := slices.EqualFunc(exact.Tools, all, func(a, b provider.Tool) bool { return a.Name == b.Name })
	if !inOrder || exact.Named != len(all) || exact.Overflowed {
		t.Errorf("a budget of the whole list: %d tools, %d named, overflowed %v, server order %v", len(exact.Tools), exact.Named, exact.Overflowed, inOrder)
	}
	n := len(cat.ByDomain("container"))
	full := sliceTools(cat, all, n, "R-01", []string{"container"})
	if full.Overflowed || full.Named != n || len(full.Tools) != n {
		t.Errorf("named tools filling the budget: %d tools, %d named, overflowed %v", len(full.Tools), full.Named, full.Overflowed)
	}
}

func TestTurnCapAndBudget(t *testing.T) {
	if turnCap(2, "dynamic") != 10 || turnCap(0, "meta") != 6 || turnCap(2, "individual") != 8 {
		t.Error("turnCap")
	}
	var nilBudget *tokenBudget
	nilBudget.charge(provider.Usage{InputTokens: 5})
	if nilBudget.exhausted() || nilBudget.used() != 0 {
		t.Error("a nil budget")
	}
	b := &tokenBudget{limit: 10}
	b.charge(provider.Usage{InputTokens: 6, OutputTokens: 4})
	if !b.exhausted() || b.used() != 10 {
		t.Error("a spent budget")
	}
	if defaultBackoff(2) != 4*time.Second {
		t.Error("defaultBackoff")
	}
}

// scripted is a provider that answers from a list.
type scripted struct {
	answers []provider.Response
	errs    []error
	calls   int
}

func (s *scripted) Spec() provider.Spec { return provider.Spec{Provider: "scripted"} }

func (s *scripted) Call(context.Context, provider.Request) (provider.Response, error) {
	i := min(s.calls, len(s.answers)-1)
	s.calls++
	var err error
	if i < len(s.errs) {
		err = s.errs[i]
	}
	return s.answers[i], err
}

func echoDispatch(_ context.Context, turn int, call provider.ToolCall) (modelrecord.Call, provider.ToolResult) {
	return modelrecord.Call{Turn: turn, Tool: call.Name, Outcome: modelrecord.OutcomeOK, Result: json.RawMessage(`{"id":"x"}`)},
		provider.ToolResult{CallID: call.ID, Content: "ok"}
}

func TestLoop_Endings(t *testing.T) {
	call := provider.Response{Status: provider.StatusOK, Calls: []provider.ToolCall{{ID: "1", Name: "t", Arguments: json.RawMessage(`{}`)}}, Usage: provider.Usage{InputTokens: 3}}
	text := provider.Response{Status: provider.StatusOK, Text: "done"}
	tests := []struct {
		name   string
		script *scripted
		budget *tokenBudget
		want   string
		calls  int
	}{
		{"answers after a call", &scripted{answers: []provider.Response{call, text}}, nil, modelrecord.EndedAnswered, 1},
		{"text only", &scripted{answers: []provider.Response{text}}, nil, modelrecord.EndedTextOnly, 0},
		{"over budget", &scripted{answers: []provider.Response{call}}, nil, modelrecord.EndedOverBudget, 3},
		{"malformed", &scripted{answers: []provider.Response{{Status: provider.StatusOK, Calls: []provider.ToolCall{{Name: "t"}}}}}, nil, modelrecord.EndedMalformed, 0},
		{"token budget", &scripted{answers: []provider.Response{call}}, &tokenBudget{limit: 3}, modelrecord.EndedTokenBudget, 1},
		{"provider error", &scripted{answers: []provider.Response{{Status: provider.StatusRequestError}}, errs: []error{errors.New("400")}}, nil, modelrecord.EndedProviderError, 0},
		{"retried then answered", &scripted{
			answers: []provider.Response{{Status: provider.StatusRateLimited}, text},
			errs:    []error{errors.New("429"), nil},
		}, nil, modelrecord.EndedTextOnly, 0},
		{"retries exhausted", &scripted{
			answers: []provider.Response{{Status: provider.StatusServerError}},
			errs:    []error{errors.New("500"), errors.New("500"), errors.New("500")},
		}, nil, modelrecord.EndedProviderError, 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c := &conversation{
				adapter: tc.script, dispatch: echoDispatch, prompt: "p", cap: 3, budget: tc.budget,
				backoff: func(int) time.Duration { return 0 },
			}
			out := c.run(context.Background())
			if out.EndedBy != tc.want || len(out.Calls) != tc.calls {
				t.Errorf("ended %s with %d call(s) (%s)", out.EndedBy, len(out.Calls), out.Reason)
			}
		})
	}
	// A cancelled context ends a retry wait.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	c := &conversation{
		adapter:  &scripted{answers: []provider.Response{{Status: provider.StatusRateLimited}}, errs: []error{errors.New("429")}},
		dispatch: echoDispatch, cap: 1, backoff: func(int) time.Duration { return time.Hour },
	}
	if out := c.run(ctx); out.EndedBy != modelrecord.EndedProviderError {
		t.Errorf("cancelled: %s", out.EndedBy)
	}
}

// fakeArcane serves the few routes the session test calls.
func fakeArcane(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/containers"):
			_, _ = w.Write([]byte(`{"success":true,"data":[{"id":"c1","names":["web"]}],"pagination":{"totalItems":1}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"title":"Not Found","status":404,"detail":"no such thing"}`))
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestSession_DispatchRecordsWhatTheServerDid(t *testing.T) {
	client, err := arcane.New(arcane.Options{BaseURL: fakeArcane(t), APIKey: "k"})
	if err != nil {
		t.Fatal(err)
	}
	deps := &toolutil.Deps{Client: client, EnvironmentID: "0", MaxDownloadBytes: 1 << 20}
	sess, err := openSession(context.Background(), "meta", testCatalog(t), deps)
	if err != nil {
		t.Fatal(err)
	}
	defer sess.close()
	if len(sess.tools) != len(testCatalog(t).Domains()) {
		t.Errorf("meta lists %d tools", len(sess.tools))
	}
	line, res := sess.dispatch(context.Background(), 1, provider.ToolCall{ID: "a", Name: "arcane_container", Arguments: raw(t, map[string]any{"action": "list"})})
	if line.Outcome != modelrecord.OutcomeOK || line.Action != "container.list" || res.IsError || !strings.Contains(res.Content, "web") || len(line.Result) == 0 {
		t.Errorf("list: %+v %+v", line, res)
	}
	line, res = sess.dispatch(context.Background(), 1, provider.ToolCall{ID: "b", Name: "arcane_volume", Arguments: raw(t, map[string]any{"action": "delete", "params": map[string]any{"volumeName": "v"}})})
	if line.Outcome != modelrecord.OutcomeConfirmRequired || !res.IsError {
		t.Errorf("delete without confirm: %+v", line)
	}
	line, _ = sess.dispatch(context.Background(), 1, provider.ToolCall{ID: "c", Name: "arcane_volume", Arguments: raw(t, map[string]any{"action": "get", "params": map[string]any{"volumeName": "v"}})})
	if line.Outcome != modelrecord.OutcomeUpstreamError {
		t.Errorf("a 404: %+v", line)
	}
	line, res = sess.dispatch(context.Background(), 1, provider.ToolCall{ID: "d", Name: "arcane_nothing", Arguments: raw(t, map[string]any{})})
	if line.Outcome != modelrecord.OutcomeUnknownTool || !res.IsError {
		t.Errorf("an unknown tool: %+v", line)
	}
	if _, err = openSession(context.Background(), "nowhere", testCatalog(t), deps); err == nil {
		t.Error("an unknown surface opened")
	}
}

// recorder is an executor that answers from a table and records calls.
type recorder struct {
	calls   []string
	lists   map[string][]any
	failing map[string]bool
}

func (r *recorder) exec(_ context.Context, id string, _ map[string]any, _ bool) (data map[string]any, isError bool, text string, err error) {
	r.calls = append(r.calls, id)
	if r.failing[id] {
		return nil, true, id + " failed\nmore", nil
	}
	if items, ok := r.lists[id]; ok {
		return map[string]any{"items": items}, false, "", nil
	}
	made := "id-" + strings.ReplaceAll(id, ".", "-") + "-0123456789abcdef"
	// The shapes the fixture builders read: an id, swarm.init's nodeId and
	// variable.create's nested variable.
	return map[string]any{"id": made, "nodeId": made, "variable": map[string]any{"id": made}}, false, "", nil
}

// checkingRecorder is a recorder that also holds every call to the catalog:
// the ID must be a catalog action's own ID, the arguments must pass its
// input schema, and a destructive call must carry confirm, as Dispatch
// would check them.
type checkingRecorder struct {
	recorder
	t   *testing.T
	cat *actioncatalog.Catalog
}

func (c *checkingRecorder) exec(ctx context.Context, id string, params map[string]any, confirm bool) (data map[string]any, isError bool, text string, err error) {
	c.t.Helper()
	spec, ok := c.cat.Lookup(id)
	switch {
	case !ok:
		c.t.Errorf("%s is not an action of the catalog", id)
	case spec.ID != id:
		c.t.Errorf("%s is an alias of %s: call the action by its ID", id, spec.ID)
	default:
		if verr := spec.ValidateArgs(params); verr != nil {
			c.t.Errorf("%s: %v", id, verr)
		}
		// Dispatch refuses a destructive call without confirm=true, so a
		// fixture that forgets it fails here, not in a paid run.
		if !confirm && spec.DestructiveFor(params) {
			c.t.Errorf("%s %v is destructive and is sent without confirm", id, params)
		}
	}
	return c.recorder.exec(ctx, id, params, confirm)
}

// Every call the fixtures, their teardown and the sweep make is an action
// of the current catalog, with arguments its input schema accepts: an
// Arcane release that renames or merges actions fails here, not in a paid
// run.
func TestFixtures_CallsResolveInTheCatalog(t *testing.T) {
	cat := testCatalog(t)
	for _, kind := range modelcorpus.FixtureKinds() {
		c := &checkingRecorder{t: t, cat: cat}
		w, err := buildWorld(context.Background(), c.exec, "ab12cd", withNeeds(kind))
		if err != nil {
			t.Errorf("%s: %v", kind, err)
			continue
		}
		// The sweep lists every kind and removes what carries the token.
		c.lists = sweepLists("ab12cd")
		snapshot(context.Background(), c.exec)
		w.destroy(context.Background(), c.exec)
	}
}

// The build workspace is swept by its top-level folders, each deleted whole
// through a manifest at the workspace's current revision; a failed delete is
// a problem, one already gone is not.
func TestFixtures_BuildWorkspaceSweep(t *testing.T) {
	token := "ab12cd"
	folder := namePrefix(token) + "ctx"
	var manifests []string
	r := &recorder{lists: map[string][]any{}}
	exec := func(ctx context.Context, id string, params map[string]any, confirm bool) (map[string]any, bool, string, error) {
		switch id {
		case "build.workspace_get":
			return map[string]any{"fileTreeRevision": "rev-1", "files": []any{
				map[string]any{"relativePath": folder}, map[string]any{"relativePath": folder + "/Dockerfile"}, map[string]any{"relativePath": "kept"},
			}}, false, "", nil
		case buildWorkspaceUpdate:
			if !confirm {
				t.Errorf("%s sent without confirm", id)
			}
			manifest, _ := params["manifest"].(string)
			manifests = append(manifests, manifest)
		}
		return r.exec(ctx, id, params, confirm)
	}
	before := map[string]map[string]bool{"build.workspace_get": {"kept": true}}
	if problems := sweep(context.Background(), exec, token, before); len(problems) != 0 {
		t.Errorf("problems %v", problems)
	}
	want := `{"fileChanges":[{"operation":"delete","recursive":true,"relativePath":"` + folder + `"}],"fileTreeRevision":"rev-1"}`
	if len(manifests) != 1 || manifests[0] != want {
		t.Errorf("manifests %q, want one %s", manifests, want)
	}
	failing := &recorder{lists: map[string][]any{}, failing: map[string]bool{buildWorkspaceUpdate: true}}
	listing := func(ctx context.Context, id string, params map[string]any, confirm bool) (map[string]any, bool, string, error) {
		if id == "build.workspace_get" {
			return map[string]any{"files": []any{map[string]any{"relativePath": folder}}}, false, "", nil
		}
		return failing.exec(ctx, id, params, confirm)
	}
	if problems := sweep(context.Background(), listing, token, nil); len(problems) != 1 || !strings.Contains(problems[0], "sweep build.workspace_update "+folder) {
		t.Errorf("a failed delete: %v", problems)
	}
	broken := func(ctx context.Context, id string, params map[string]any, confirm bool) (map[string]any, bool, string, error) {
		if id == "build.workspace_get" {
			return nil, false, "", errors.New("no answer")
		}
		return r.exec(ctx, id, params, confirm)
	}
	if p := removeBuildFolder(context.Background(), broken, folder); !strings.Contains(p, "no answer") {
		t.Errorf("a revision that cannot be read: %q", p)
	}
}

// sweepLists answers every list the sweep reads with one item that carries
// token, under each field the sweep reads, so that every removal is made.
func sweepLists(token string) map[string][]any {
	name := namePrefix(token) + "x"
	item := map[string]any{"id": "id-" + token, "name": name, "path": "/" + name, "relativePath": name, "username": name, "key": name, "repoTags": []any{"me-" + token + "/busybox:old"}}
	out := map[string][]any{}
	for _, s := range slices.Concat(sweepers, swarmSweepers) {
		out[s.list] = []any{item}
	}
	out[imagesKey] = []any{item}
	out["volume_backup.list"] = []any{item}
	return out
}

// withNeeds is kind preceded by what it is built on.
func withNeeds(kind modelcorpus.FixtureKind) []modelcorpus.FixtureKind {
	return append(modelcorpus.FixtureNeeds(kind), kind)
}

// declaredFacts is what the corpus promises a case with these fixtures.
func declaredFacts(kinds []modelcorpus.FixtureKind) map[string]bool {
	declared := map[string]bool{}
	for _, f := range modelcorpus.CommonFacts() {
		declared[f] = true
	}
	for _, k := range kinds {
		promised, _ := modelcorpus.FixtureFacts(k)
		for _, f := range promised {
			declared[f] = true
		}
	}
	return declared
}

func TestFixtures_EveryKindProducesWhatTheCorpusPromises(t *testing.T) {
	for _, kind := range modelcorpus.FixtureKinds() {
		r := &recorder{}
		kinds := withNeeds(kind)
		w, err := buildWorld(context.Background(), r.exec, "ab12cd", kinds)
		if err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
		declared := declaredFacts(kinds)
		for f := range declared {
			if w.facts[f] == "" {
				t.Errorf("%s does not produce %s", kind, f)
			}
		}
		if len(w.facts) != len(declared) {
			t.Errorf("%s produces facts the corpus does not declare: %v", kind, w.facts)
		}
		if len(w.teardown) != len(kinds) {
			t.Errorf("%s registers %d teardown steps for %d fixtures", kind, len(w.teardown), len(kinds))
		}
		for k, v := range w.facts {
			if strings.HasSuffix(k, "_name") && k != modelcorpus.FactDisplayName && !strings.HasPrefix(v, namePrefix("ab12cd")) {
				t.Errorf("%s: %s=%q does not carry the token", kind, k, v)
			}
		}
	}
	if _, err := buildWorld(context.Background(), (&recorder{}).exec, "x", []modelcorpus.FixtureKind{"nonsense"}); err == nil {
		t.Error("an unknown fixture kind was built")
	}
}

func TestFixtures_NeedsAndNames(t *testing.T) {
	for _, kind := range modelcorpus.FixtureKinds() {
		if len(modelcorpus.FixtureNeeds(kind)) == 0 {
			continue
		}
		if _, err := buildWorld(context.Background(), (&recorder{}).exec, "x", []modelcorpus.FixtureKind{kind}); err == nil || !strings.Contains(err.Error(), "needs") {
			t.Errorf("%s was built without what it needs: %v", kind, err)
		}
	}
	// A variable key is a valid one: letters, digits and underscores.
	if key := commonFacts("ab12cd")[modelcorpus.FactNewVariable]; strings.Trim(key, "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789_") != "" {
		t.Errorf("new_variable %q is not a valid variable key", key)
	}
}

// fixtureCalls are the calls that build each kind, the first one being
// the call whose answer carries what the facts are read from.
var fixtureCalls = map[modelcorpus.FixtureKind][]string{
	modelcorpus.FixtureContainer:           {"container.create", "container.lifecycle"},
	modelcorpus.FixtureStoppedContainer:    {"container.create"},
	modelcorpus.FixtureImageTag:            {"image.tag"},
	modelcorpus.FixtureVolume:              {"volume.create"},
	modelcorpus.FixtureNetwork:             {"network.create"},
	modelcorpus.FixtureProject:             {"project.create", "project.deploy"},
	modelcorpus.FixtureStoppedProject:      {"project.create"},
	modelcorpus.FixtureRegistry:            {"registry.create"},
	modelcorpus.FixtureUser:                {"user.create"},
	modelcorpus.FixtureRole:                {"role.create"},
	modelcorpus.FixtureSwarm:               {"swarm.init"},
	modelcorpus.FixtureSwarmService:        {"swarm_service.create", "swarm_service.scale"},
	modelcorpus.FixtureSwarmConfig:         {"swarm_config.create"},
	modelcorpus.FixtureVariable:            {"variable.create"},
	modelcorpus.FixtureAPIKey:              {"api_key.my_create"},
	modelcorpus.FixtureGitRepository:       {"git_repository.create"},
	modelcorpus.FixtureGitOpsSync:          {"gitops.create"},
	modelcorpus.FixtureTemplate:            {"template.create"},
	modelcorpus.FixtureWebhook:             {"webhook.create"},
	modelcorpus.FixtureFederatedCredential: {"federated_credential.create"},
	modelcorpus.FixtureBuildDirectory:      {"build.workspace_update"},
}

func TestFixtures_Failures(t *testing.T) {
	for _, kind := range modelcorpus.FixtureKinds() {
		calls, ok := fixtureCalls[kind]
		if !ok {
			t.Errorf("%s: the test does not know how it is built", kind)
			continue
		}
		for _, id := range calls {
			r := &recorder{failing: map[string]bool{id: true}}
			if _, err := buildWorld(context.Background(), r.exec, "t", withNeeds(kind)); err == nil || !strings.Contains(err.Error(), "failed") {
				t.Errorf("%s with %s failing: %v", kind, id, err)
			}
		}
		// The creating call answers without the ID the facts need.
		if kind == modelcorpus.FixtureImageTag || kind == modelcorpus.FixtureVolume || kind == modelcorpus.FixtureBuildDirectory {
			continue // named by the harness, not by the answer
		}
		r := &recorder{}
		noID := func(ctx context.Context, id string, params map[string]any, confirm bool) (map[string]any, bool, string, error) {
			if id == calls[0] {
				return map[string]any{}, false, "", nil
			}
			return r.exec(ctx, id, params, confirm)
		}
		if _, err := buildWorld(context.Background(), noID, "t", withNeeds(kind)); err == nil {
			t.Errorf("%s without an id was accepted", kind)
		}
	}
	broken := func(context.Context, string, map[string]any, bool) (map[string]any, bool, string, error) {
		return nil, false, "", errors.New("transport")
	}
	if err := ensureFixtureImage(context.Background(), broken); err == nil {
		t.Error("a broken executor pulled the image")
	}
}

func TestFixtures_DestroyAndSweep(t *testing.T) {
	token := "ab12cd"
	r := &recorder{lists: map[string][]any{
		"volume.list": {map[string]any{"name": "keep-me"}},
		"image.list":  {map[string]any{"repoTags": []any{"busybox:1.37"}}},
	}}
	w, err := buildWorld(context.Background(), r.exec, token, []modelcorpus.FixtureKind{modelcorpus.FixtureVolume})
	if err != nil {
		t.Fatal(err)
	}
	// After the attempt: the fixture volume, one the model made under its
	// own name, the pre-existing one, a case-pulled image and a token tag.
	r.lists["volume.list"] = []any{
		map[string]any{"name": "keep-me"}, map[string]any{"name": namePrefix(token) + "vol"}, map[string]any{"name": "model-made"},
	}
	r.lists["image.list"] = []any{map[string]any{"repoTags": []any{"busybox:1.37", "hello-world:latest", "me-" + token + "/busybox:old"}}}
	r.lists["user.list"] = []any{map[string]any{"username": "x"}} // no id: skipped
	r.calls = nil
	if problems := w.destroy(context.Background(), r.exec); len(problems) != 0 {
		t.Errorf("problems %v", problems)
	}
	deletes := 0
	for _, c := range r.calls {
		if c == "volume.delete" || c == "image.delete" {
			deletes++
		}
	}
	// teardown volume + swept fixture volume + model-made volume + two images.
	if deletes != 5 {
		t.Errorf("deletes %d in %v", deletes, r.calls)
	}
	// Failures are reported, not-found is not.
	failing := &recorder{lists: map[string][]any{"volume.list": {map[string]any{"name": namePrefix(token) + "x"}}}, failing: map[string]bool{"volume.delete": true}}
	if problems := sweep(context.Background(), failing.exec, token, nil); len(problems) != 1 {
		t.Errorf("sweep problems %v", problems)
	}
	w2 := &world{teardown: []cleanupStep{{action: "volume.delete", params: map[string]any{}}}}
	gone := func(context.Context, string, map[string]any, bool) (map[string]any, bool, string, error) {
		return nil, true, "volume.delete failed: 404 Not Found", nil
	}
	if problems := w2.destroy(context.Background(), gone); len(problems) != 0 {
		t.Errorf("a resource already gone is a problem: %v", problems)
	}
	broken := func(context.Context, string, map[string]any, bool) (map[string]any, bool, string, error) {
		return nil, false, "", errors.New("transport")
	}
	if problems := w2.destroy(context.Background(), broken); len(problems) != 1 {
		t.Errorf("a transport failure is not a problem: %v", problems)
	}
	if tags := repoTags(map[string]any{"RepoTags": []any{"a", "a"}, "tags": []any{"b"}}); len(tags) != 2 {
		t.Error("repoTags")
	}
	if a, b := newToken(), newToken(); a == b || len(a) != 6 {
		t.Error("newToken")
	}
}

func TestFixtures_SwarmIsSweptBeforeItIsLeft(t *testing.T) {
	token := "ab12cd"
	r := &recorder{lists: map[string][]any{}}
	w, err := buildWorld(context.Background(), r.exec, token, []modelcorpus.FixtureKind{
		modelcorpus.FixtureSwarm, modelcorpus.FixtureSwarmService, modelcorpus.FixtureVolume,
	})
	if err != nil {
		t.Fatal(err)
	}
	// The attempt made a secret and a stack in the Swarm, and backed the
	// volume up.
	r.lists["swarm_secret.list"] = []any{map[string]any{"id": "sec1", "spec": map[string]any{"Name": namePrefix(token) + "newsecret"}}}
	r.lists["swarm_stack.list"] = []any{map[string]any{"name": namePrefix(token) + "newstack"}}
	r.lists["volume_backup.list"] = []any{map[string]any{"id": "b1"}}
	r.calls = nil
	if problems := w.destroy(context.Background(), r.exec); len(problems) != 0 {
		t.Errorf("problems %v", problems)
	}
	at := func(id string) int { return slices.Index(r.calls, id) }
	leave := at("swarm.leave")
	if leave < 0 || at("swarm_secret.delete") < 0 || at("swarm_secret.delete") > leave || at("swarm_stack.delete") > leave {
		t.Errorf("the Swarm was not swept before it was left: %v", r.calls)
	}
	stackDeletes := 0
	for _, c := range r.calls {
		if c == "swarm_stack.delete" {
			stackDeletes++
		}
	}
	// One delete removes a stack whole since Arcane v2.17.0.
	if stackDeletes != 1 {
		t.Errorf("a stack is deleted once, got %d: %v", stackDeletes, r.calls)
	}
	if !slices.Contains(r.calls, "volume_backup.delete") {
		t.Errorf("the volume's backup was not swept: %v", r.calls)
	}

	// A backup that will not go is retried, then reported.
	defer func(tries int, wait time.Duration) { backupDeleteTries, backupDeleteWait = tries, wait }(backupDeleteTries, backupDeleteWait)
	backupDeleteTries, backupDeleteWait = 3, time.Millisecond
	stuck := &recorder{lists: map[string][]any{"volume_backup.list": {map[string]any{"id": "b1"}, map[string]any{"size": 1}}}, failing: map[string]bool{"volume_backup.delete": true}}
	w2 := &world{token: token, facts: map[string]string{modelcorpus.FactVolumeName: "v"}}
	if problems := w2.sweepVolumeBackups(context.Background(), stuck.exec); len(problems) != 1 {
		t.Errorf("a stuck backup: %v", problems)
	}
	tries := 0
	for _, c := range stuck.calls {
		if c == "volume_backup.delete" {
			tries++
		}
	}
	if tries != 3 {
		t.Errorf("a stuck backup was tried %d times", tries)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if sleep(ctx, time.Hour) {
		t.Error("sleep outlived its context")
	}
}

func TestFixtures_ReferencesGoFirstAndVagueRefusals(t *testing.T) {
	token := "ab12cd"
	r := &recorder{lists: map[string][]any{}}
	w, err := buildWorld(context.Background(), r.exec, token, []modelcorpus.FixtureKind{modelcorpus.FixtureGitRepository})
	if err != nil {
		t.Fatal(err)
	}
	// The model set up a sync on the fixture repository; the Swarm left
	// its networks behind.
	r.lists["gitops.list"] = []any{map[string]any{"id": "s1", "name": namePrefix(token) + "newsync"}}
	r.lists["network.list"] = []any{
		map[string]any{"id": "n1", "name": "docker_gwbridge"},
		map[string]any{"id": "n2", "name": "x", "scope": "swarm"},
		map[string]any{"id": "n3", "name": namePrefix(token) + "newnet"},
	}
	r.calls = nil
	if problems := w.destroy(context.Background(), r.exec); len(problems) != 0 {
		t.Errorf("problems %v", problems)
	}
	if i, j := slices.Index(r.calls, "gitops.delete"), slices.Index(r.calls, "git_repository.delete"); i < 0 || i > j {
		t.Errorf("the sync did not go before its repository: %v", r.calls)
	}
	networkDeletes := 0
	for _, c := range r.calls {
		if c == "network.delete" {
			networkDeletes++
		}
	}
	if networkDeletes != 1 {
		t.Errorf("the Swarm's own networks were swept: %v", r.calls)
	}

	// A repository already gone answers a generic 500; the list tells.
	step := cleanupStep{action: "git_repository.delete", params: map[string]any{"id": "r"}}
	answer := func(listed []any, listFails bool) executor {
		return func(_ context.Context, id string, _ map[string]any, _ bool) (map[string]any, bool, string, error) {
			if id == "git_repository.list" {
				return map[string]any{"items": listed}, listFails, "", nil
			}
			return nil, true, "500 Internal Server Error: Failed to delete git repository", nil
		}
	}
	if !gone(context.Background(), answer(nil, false), step) {
		t.Error("a repository already gone was not recognized")
	}
	if gone(context.Background(), answer([]any{map[string]any{"id": "r"}}, false), step) ||
		gone(context.Background(), answer(nil, true), step) || gone(context.Background(), answer(nil, false), cleanupStep{action: "volume.delete", params: nil}) {
		t.Error("a failure was taken for a repository already gone")
	}
	w2 := &world{token: token, teardown: []cleanupStep{step}}
	if problems := w2.destroy(context.Background(), answer(nil, false)); len(problems) != 0 {
		t.Errorf("a repository already gone is a problem: %v", problems)
	}
}

func TestSummary(t *testing.T) {
	shard := modelrecord.Shard{Provenance: modelrecord.Provenance{Spec: "fake:x", Surface: "meta"}, Attempts: []modelrecord.Attempt{
		{Case: "R-03", EndedBy: modelrecord.EndedTextOnly},
		{Case: "GONE", EndedBy: modelrecord.EndedTextOnly},
	}}
	row := summarize(shard, func(string) (bool, bool, bool) { return false, false, true })
	if len(row.Failed) != 2 || row.Columns.Pass != (modelscore.Ratio{Num: 0, Den: 1}) {
		t.Errorf("summary %+v", row)
	}
	var b strings.Builder
	writeSummary(&b, []summaryRow{row}, 42)
	if !strings.Contains(b.String(), "fake:x") || !strings.Contains(b.String(), "42") || !strings.Contains(b.String(), "R-03") {
		t.Errorf("summary text %s", b.String())
	}
}

func TestGitState(t *testing.T) {
	if commit, _ := gitState(context.Background(), t.TempDir()); commit != "" {
		t.Errorf("a directory outside git has commit %q", commit)
	}
}
