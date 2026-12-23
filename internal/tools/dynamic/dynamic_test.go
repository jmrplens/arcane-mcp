// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package dynamic_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/dynamic"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// fullRegistry indexes the real, unfiltered catalog once per test binary.
var fullRegistry = sync.OnceValues(func() (*dynamic.Registry, error) {
	cat, err := tools.BuildCatalog(actioncatalog.Options{})
	if err != nil {
		return nil, err
	}
	return dynamic.NewRegistry(cat), nil
})

// registry indexes the real, unfiltered catalog once per test binary.
func registry(t *testing.T) *dynamic.Registry {
	t.Helper()
	r, err := fullRegistry()
	if err != nil {
		t.Fatalf("BuildCatalog: %v", err)
	}
	return r
}

func topIDs(t *testing.T, r *dynamic.Registry, q string, n int) []string {
	t.Helper()
	out, err := r.Find(dynamic.FindInput{Query: q, Limit: n})
	if err != nil {
		t.Fatalf("Find(%q): %v", q, err)
	}
	ids := make([]string, 0, len(out.Results))
	for _, m := range out.Results {
		ids = append(ids, m.ID)
	}
	return ids
}

func TestFind_RealisticQueries_RankExpectedActionFirst(t *testing.T) {
	tests := []struct {
		query string
		want  string
	}{
		{"list containers", "container.list"},
		{"restart container", "container.lifecycle"},
		{"kill container", "container.lifecycle"},
		{"pause container", "container.lifecycle"},
		{"delete container", "container.delete"},
		{"inspect container", "container.get"},
		{"container logs", "container.logs"},
		{"tail logs of container", "container.logs"},
		{"download container logs", "container.logs_download"},
		{"container stats", "container.stats"},
		{"cpu usage of containers", "container.stats"},
		{"exec command in container", "container.exec"},
		{"open shell in container", "container.exec"},
		{"pull image", "image.pull"},
		{"build image", "image.build"},
		{"tag image", "image.tag"},
		{"export image", "image.export"},
		{"delete image", "image.delete"},
		{"remove image", "image.delete"},
		{"prune images", "image.prune"},
		{"scan image for cves", "vulnerability.image_scan"},
		{"list volumes", "volume.list"},
		{"create volume", "volume.create"},
		{"rename volume", "volume.rename"},
		{"list networks", "network.list"},
		{"create network", "network.create"},
		{"delete network", "network.delete"},
		{"network prune", "network.prune"},
		{"list projects", "project.list"},
		{"project logs", "project.logs"},
		{"docker compose up", "project.deploy"},
		{"compose down", "project.lifecycle"},
		{"stop project", "project.lifecycle"},
		{"redeploy project", "project.deploy"},
		{"deploy stack", "swarm_stack.deploy"},
		{"scale swarm service", "swarm_service.scale"},
		{"list swarm services", "swarm_service.list"},
		{"service logs", "swarm_service.logs"},
		{"list swarm nodes", "swarm_node.list"},
		{"list secrets", "swarm_secret.list"},
		{"list podman secrets", "podman_secret.list"},
		{"list pods", "podman_pod.list"},
		{"install quadlet", "podman_quadlet.create"},
		{"podman kube play", "podman.kube_play"},
		{"update swarm config labels", "swarm_config.update"},
		{"add environment", "environment.create"},
		{"create api key", "api_key.create"},
		{"list api keys", "api_key.list"},
		{"list users", "user.list"},
		{"create user", "user.create"},
		{"delete user", "user.delete"},
		{"current user", "auth.me"},
		{"change password", "auth.change_password"},
		{"logout", "auth.logout"},
		{"system prune", "system.prune_all"},
		{"docker info", "system.docker_info"},
		{"health check", "server.health"},
		{"update settings", "settings.update"},
		{"git sync", "git_repository.sync"},
		{"list gitops syncs", "gitops.list"},
		{"list webhooks", "webhook.list"},
		{"list jobs", "job.list"},
		{"list events", "event.list"},
		// Exact IDs and operation IDs always win.
		{"container.list", "container.list"},
		{"list-containers", "container.list"},
		{"swarm_service.scale", "swarm_service.scale"},
	}
	r := registry(t)
	for _, tt := range tests {
		t.Run(tt.query, func(t *testing.T) {
			got := topIDs(t, r, tt.query, 3)
			if len(got) == 0 || got[0] != tt.want {
				t.Fatalf("top 3 for %q = %v, want %s first", tt.query, got, tt.want)
			}
		})
	}
}

func TestFind_RealisticQueries_ExpectedActionInTop3(t *testing.T) {
	// The plain action is reachable but a broader or neighboring action
	// currently ranks above it; see the ranking notes in the test report.
	tests := []struct {
		query string
		want  string
	}{
		{"stop container", "container.lifecycle"},
		{"start container", "container.lifecycle"},
		{"remove container", "container.delete"},
		{"list images", "image.list"},
		{"list environments", "environment.list"},
		{"list registries", "registry.list"},
		{"add registry", "registry.create"},
		{"list roles", "role.list"},
		{"server version", "server.version"},
		{"my profile", "auth.profile_update"},
	}
	r := registry(t)
	for _, tt := range tests {
		t.Run(tt.query, func(t *testing.T) {
			got := topIDs(t, r, tt.query, 3)
			if slices.Contains(got, tt.want) {
				return
			}
			t.Fatalf("top 3 for %q = %v, want %s among them", tt.query, got, tt.want)
		})
	}
}

func TestFind_InvalidQueries_ReturnError(t *testing.T) {
	r := registry(t)
	tests := []struct {
		name  string
		query string
		want  string
	}{
		{"empty", "", "query is required. Domains: "},
		{"blank", "   \t", "query is required"},
		{"oversized", strings.Repeat("a", 257), "query is 257 characters, but the limit is 256"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := r.Find(dynamic.FindInput{Query: tt.query})
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want containing %q", err, tt.want)
			}
		})
	}
	if err := func() error {
		_, err := r.Find(dynamic.FindInput{Query: "  " + strings.Repeat("a", 256) + "  "})
		return err
	}(); err != nil {
		t.Fatalf("256 characters after trimming rejected: %v", err)
	}
}

func TestFind_NoMatch_NoteListsDomains(t *testing.T) {
	out, err := registry(t).Find(dynamic.FindInput{Query: "xyzzy plugh"})
	if err != nil {
		t.Fatalf("Find: %v", err)
	}
	if out.Matched != 0 || len(out.Results) != 0 || out.Results == nil {
		t.Fatalf("out = %+v, want empty non-nil results", out)
	}
	if !strings.Contains(out.Note, "No action matched") || !strings.Contains(out.Note, "container") {
		t.Fatalf("note = %q", out.Note)
	}
}

func TestFind_Limits(t *testing.T) {
	r := registry(t)
	tests := []struct {
		name      string
		limit     int
		wantCount int
	}{
		{"default", 0, 10},
		{"negative", -3, 10},
		{"explicit", 7, 7},
		{"capped", 500, 50},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, err := r.Find(dynamic.FindInput{Query: "container", Limit: tt.limit})
			if err != nil {
				t.Fatalf("Find: %v", err)
			}
			if len(out.Results) != tt.wantCount {
				t.Fatalf("results = %d, want %d", len(out.Results), tt.wantCount)
			}
			if out.Matched <= tt.wantCount || !strings.Contains(out.Note, "Showing the best") {
				t.Fatalf("matched=%d note=%q", out.Matched, out.Note)
			}
		})
	}
	out, _ := r.Find(dynamic.FindInput{Query: "logout", Limit: 50})
	if out.Matched > 50 || out.Note != "" || len(out.Results) != out.Matched {
		t.Fatalf("a result set under the limit: matched=%d results=%d note=%q", out.Matched, len(out.Results), out.Note)
	}
}

func TestFind_TopMatchesCarrySchema_RestCarrySummary(t *testing.T) {
	out, err := registry(t).Find(dynamic.FindInput{Query: "container", Limit: 12})
	if err != nil {
		t.Fatalf("Find: %v", err)
	}
	for i, m := range out.Results {
		if m.SchemaURI != "arcane://tools/"+m.ID || m.Title == "" || m.Description == "" {
			t.Errorf("result %d = %+v", i, m)
		}
		if i < 5 {
			if m.InputSchema == nil || m.Params != nil {
				t.Errorf("result %d (%s): schema=%v params=%v, want full schema", i, m.ID, m.InputSchema != nil, m.Params)
			}
			continue
		}
		if m.InputSchema != nil {
			t.Errorf("result %d (%s) carries a full schema", i, m.ID)
		}
		for name, v := range m.Params {
			s, _ := v.(string)
			typ, desc, _ := strings.Cut(s, ": ")
			if typ == "" || typ == "<nil>" || len(desc) > 80 {
				t.Errorf("result %d (%s) param %s summary = %q", i, m.ID, name, s)
			}
		}
	}
	// The destructive delete reports itself as such, with its required params.
	out, _ = registry(t).Find(dynamic.FindInput{Query: "container.delete", Limit: 1})
	m := out.Results[0]
	if m.ID != "container.delete" || !m.Destructive || !m.Mutating || len(m.RequiredParams) == 0 {
		t.Fatalf("container.delete match = %+v", m)
	}
}

func TestResolve(t *testing.T) {
	full := registry(t)
	roCat, err := tools.BuildCatalog(actioncatalog.Options{ReadOnly: true, Exclude: []string{"volume"}})
	if err != nil {
		t.Fatalf("BuildCatalog: %v", err)
	}
	readOnly := dynamic.NewRegistry(roCat)
	tests := []struct {
		name    string
		reg     *dynamic.Registry
		in      string
		wantID  string
		wantMsg []string
	}{
		{"empty", full, "  ", "", []string{"action is required"}},
		{"canonical", full, "container.list", "container.list", nil},
		{"canonical with spaces", full, " container.list ", "container.list", nil},
		{"individual tool name", full, "arcane_container_list", "container.list", nil},
		{"meta tool and action", full, "arcane_swarm_service.scale", "swarm_service.scale", nil},
		{"operation ID", full, "list-containers", "container.list", nil},
		{"withheld in read-only mode", readOnly, "container.delete", "", []string{`action "container.delete" is not available`, "read-only mode (ARCANE_MCP_READ_ONLY)"}},
		{"withheld by exclusion", readOnly, "volume.list", "", []string{"excluded by the server configuration"}},
		{"read-only keeps reads", readOnly, "container.list", "container.list", nil},
		{"typo suggests", full, "container.lst", "", []string{`unknown action "container.lst".`, "Did you mean: ", "container.", "Use arcane_find_action"}},
		{"nothing similar", full, "qqqq", "", []string{`unknown action "qqqq". Use arcane_find_action to search.`}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			spec, msg := tt.reg.Resolve(tt.in)
			if tt.wantID != "" {
				if spec == nil || spec.ID != tt.wantID || msg != "" {
					t.Fatalf("Resolve(%q) = %v, %q; want %s", tt.in, spec, msg, tt.wantID)
				}
				return
			}
			if spec != nil {
				t.Fatalf("Resolve(%q) = %s, want nil", tt.in, spec.ID)
			}
			for _, w := range tt.wantMsg {
				if !strings.Contains(msg, w) {
					t.Errorf("msg = %q, want containing %q", msg, w)
				}
			}
		})
	}
	// At most five suggestions.
	_, msg := full.Resolve("container")
	if _, list, ok := strings.Cut(msg, "Did you mean: "); !ok || strings.Count(strings.SplitN(list, "?", 2)[0], ",") != 4 {
		t.Fatalf("suggestions = %q, want five", msg)
	}
}

// connect registers the dynamic surface on an in-memory server and returns
// a client session.
func connect(t *testing.T, cat *actioncatalog.Catalog, deps *toolutil.Deps, policy toolutil.Policy) *mcp.ClientSession {
	t.Helper()
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "test"}, nil)
	dynamic.Register(server, cat, deps, policy)
	st, ct := mcp.NewInMemoryTransports()
	ctx := context.Background()
	ss, err := server.Connect(ctx, st, nil)
	if err != nil {
		t.Fatalf("server connect: %v", err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "c", Version: "test"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() {
		_ = cs.Close()
		_ = ss.Wait()
	})
	return cs
}

func text(t *testing.T, r *mcp.CallToolResult) string {
	t.Helper()
	var b strings.Builder
	for _, c := range r.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	return b.String()
}

func TestRegister_FindAndExecuteTools(t *testing.T) {
	var (
		mu   sync.Mutex
		hits []string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits = append(hits, r.Method+" "+r.URL.Path)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"success":true,"data":[{"id":"c1","name":"web"}]}`)
	}))
	defer srv.Close()
	client, err := arcane.New(arcane.Options{BaseURL: srv.URL, APIKey: "k"})
	if err != nil {
		t.Fatal(err)
	}
	cat, err := tools.BuildCatalog(actioncatalog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	cs := connect(t, cat, &toolutil.Deps{Client: client, EnvironmentID: "0"}, toolutil.Policy{})
	ctx := context.Background()

	list, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	names := map[string]*mcp.Tool{}
	for _, tl := range list.Tools {
		names[tl.Name] = tl
	}
	if len(names) != 2 || names[dynamic.FindToolName] == nil || names[dynamic.ExecuteToolName] == nil {
		t.Fatalf("tools = %v", names)
	}
	if ex := names[dynamic.ExecuteToolName].Annotations; ex.ReadOnlyHint || !*ex.DestructiveHint {
		t.Fatalf("execute annotations over the full catalog = %+v", ex)
	}

	calls := []struct {
		name    string
		tool    string
		args    map[string]any
		isError bool
		want    []string
	}{
		{"find", dynamic.FindToolName, map[string]any{"query": "list containers", "limit": 2}, false, []string{`Found `, `"list containers"`, `"id":"container.list"`, "Showing the best 2"}},
		{"find empty", dynamic.FindToolName, map[string]any{"query": ""}, true, []string{"query is required"}},
		{"execute", dynamic.ExecuteToolName, map[string]any{"action": "arcane_container_list", "params": map[string]any{"limit": 5}}, false, []string{"1 item(s)", "| id | name |", "| c1 | web |"}},
		{"execute unknown", dynamic.ExecuteToolName, map[string]any{"action": "container.lst"}, true, []string{"Did you mean"}},
		{"execute destructive unconfirmed", dynamic.ExecuteToolName, map[string]any{"action": "container.delete", "params": map[string]any{"containerId": "c1"}}, true, []string{"is destructive", "confirm: true"}},
		{"execute bad params", dynamic.ExecuteToolName, map[string]any{"action": "container.list", "params": map[string]any{"nope": 1}}, true, []string{"invalid params for container.list"}},
	}
	for _, c := range calls {
		t.Run(c.name, func(t *testing.T) {
			res, callErr := cs.CallTool(ctx, &mcp.CallToolParams{Name: c.tool, Arguments: c.args})
			if callErr != nil {
				t.Fatalf("CallTool: %v", callErr)
			}
			got := text(t, res)
			if res.IsError != c.isError {
				t.Fatalf("IsError = %v, want %v: %s", res.IsError, c.isError, got)
			}
			for _, w := range c.want {
				if !strings.Contains(got, w) {
					t.Errorf("text missing %q:\n%s", w, got)
				}
			}
		})
	}
	mu.Lock()
	defer mu.Unlock()
	if len(hits) != 1 || hits[0] != "GET /api/agents/0/containers" {
		t.Fatalf("Arcane saw %v, want exactly the one list call", hits)
	}
}

func TestRegister_ReadOnlyCatalog_ExecuteAnnotatedReadOnly(t *testing.T) {
	cat, err := tools.BuildCatalog(actioncatalog.Options{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	cs := connect(t, cat, &toolutil.Deps{}, toolutil.Policy{})
	list, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	for _, tl := range list.Tools {
		if tl.Name == dynamic.ExecuteToolName && (!tl.Annotations.ReadOnlyHint || *tl.Annotations.DestructiveHint) {
			t.Fatalf("execute annotations in read-only mode = %+v", tl.Annotations)
		}
	}
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: dynamic.ExecuteToolName, Arguments: map[string]any{"action": "container.delete", "params": map[string]any{"containerId": "x"}, "confirm": true}})
	if err != nil {
		t.Fatalf("CallTool: %v", err)
	}
	if !res.IsError || !strings.Contains(text(t, res), "read-only mode") {
		t.Fatalf("result = %s", text(t, res))
	}
}

// TestFind_ServesExamples carries a match's example call when the action
// has one and the match carries its full input schema (the top matches),
// never on the summarized ones.
func TestFind_ServesExamples(t *testing.T) {
	out, err := registry(t).Find(dynamic.FindInput{Query: "passkey", Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	var withExample, summarizedWithExample int
	for _, m := range out.Results {
		switch {
		case m.InputSchema != nil && m.Example != nil:
			withExample++
		case m.InputSchema == nil && m.Example != nil:
			summarizedWithExample++
		}
	}
	if withExample == 0 || summarizedWithExample != 0 {
		t.Fatalf("matches with schema and example %d, summarized with example %d: %+v", withExample, summarizedWithExample, out.Results)
	}
	out, err = registry(t).Find(dynamic.FindInput{Query: "rename passkey", Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Results) == 0 || out.Results[0].ID != "passkey.rename" || out.Results[0].Example["name"] != "Work laptop" {
		t.Fatalf("passkey.rename is not first with its example: %+v", out.Results)
	}
}

// Every match, with its schema or summarized, carries what Arcane requires
// of the credential, with the note (D59).
func TestFind_ServesAccess(t *testing.T) {
	out, err := registry(t).Find(dynamic.FindInput{Query: "container", Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Results) <= 5 {
		t.Fatalf("too few matches to see summarized ones: %d", len(out.Results))
	}
	for _, m := range out.Results {
		if !strings.HasPrefix(m.Access, "Needs ") {
			t.Errorf("%s: access %q", m.ID, m.Access)
		}
		if m.ID == "container.list" && !strings.HasSuffix(m.Access, "also needs containers:read in the environment.") {
			t.Errorf("container.list access lacks its note: %q", m.Access)
		}
	}
}

// Output schemas (D59): arcane_execute_action declares the dispatch schema
// and the top find matches, those that carry inputSchema, carry their
// action's outputSchema; with output schemas off neither does.
func TestRegister_OutputSchemas_OnAndOff(t *testing.T) {
	cat, err := tools.BuildCatalog(actioncatalog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, off := range []bool{false, true} {
		cs := connect(t, cat, &toolutil.Deps{}, toolutil.Policy{NoOutputSchemas: off})
		checkExecuteOutputSchema(t, cs, off)
		checkFindToolOutputSchema(t, cs, off)
		checkFindOutputSchemas(t, cs, off)
	}
}

// checkFindToolOutputSchema checks arcane_find_action's own output schema:
// FindOutput's (results, matched...), or none when off.
func checkFindToolOutputSchema(t *testing.T, cs *mcp.ClientSession, off bool) {
	t.Helper()
	list, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tl := range list.Tools {
		if tl.Name != dynamic.FindToolName {
			continue
		}
		schema, _ := tl.OutputSchema.(map[string]any)
		props, _ := schema["properties"].(map[string]any)
		if off != (tl.OutputSchema == nil) || (!off && (props["results"] == nil || props["matched"] == nil)) {
			t.Errorf("off=%v: find's output schema %v", off, tl.OutputSchema)
		}
		return
	}
	t.Fatal("no find tool")
}

// checkExecuteOutputSchema checks arcane_execute_action's output schema:
// the dispatch schema, or none when off.
func checkExecuteOutputSchema(t *testing.T, cs *mcp.ClientSession, off bool) {
	t.Helper()
	list, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tl := range list.Tools {
		if tl.Name != dynamic.ExecuteToolName {
			continue
		}
		schema, _ := tl.OutputSchema.(map[string]any)
		if off != (schema == nil) || (!off && toJSON(t, schema) != toJSON(t, toolutil.DispatchOutputSchema())) {
			t.Errorf("off=%v: execute's output schema %v", off, tl.OutputSchema)
		}
	}
}

// checkFindOutputSchemas checks which find matches carry an output schema:
// the ones with inputSchema, inline or (project.compose's, over the inline
// bound) as outputSchemaUri, none when off.
func checkFindOutputSchemas(t *testing.T, cs *mcp.ClientSession, off bool) {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: dynamic.FindToolName, Arguments: map[string]any{"query": "project compose", "limit": 7}})
	if err != nil || res.IsError {
		t.Fatalf("find: %v %v", err, res)
	}
	var out dynamic.FindOutput
	if err = json.Unmarshal([]byte(toJSON(t, res.StructuredContent)), &out); err != nil {
		t.Fatal(err)
	}
	pointers := 0
	for i, m := range out.Results {
		carries := m.OutputSchema != nil || m.OutputSchemaURI != ""
		if want := !off && m.InputSchema != nil; carries != want || (m.OutputSchema != nil && m.OutputSchemaURI != "") {
			t.Errorf("off=%v: match %d (%s) outputSchema %v outputSchemaUri %q, want one of them %v", off, i, m.ID, m.OutputSchema != nil, m.OutputSchemaURI, want)
		}
		if m.OutputSchemaURI != "" {
			pointers++
		}
	}
	if len(out.Results) != 7 || out.Results[6].InputSchema != nil || out.Results[0].ID != "project.compose" {
		t.Fatalf("off=%v: %d results, the first %s, the last with an input schema: the check read nothing below the top", off, len(out.Results), out.Results[0].ID)
	}
	if !off && pointers == 0 {
		t.Fatalf("no match pointed to its output schema: project.compose's is over the inline bound")
	}
}
