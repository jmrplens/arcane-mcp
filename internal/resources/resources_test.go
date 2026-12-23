// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package resources

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/config"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/netfixture"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// fakeArcane answers the routes behind the data resources like Arcane
// v2.16.1, and records each request's path, query and API key.
type fakeArcane struct {
	srv  *httptest.Server
	mu   sync.Mutex
	seen []string
	keys []string
	// status, when set, answers every request with it.
	status int
	delay  time.Duration
}

func newFake(t *testing.T) *fakeArcane {
	t.Helper()
	f := &fakeArcane{}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

var fakeRoutes = map[string]string{
	"/api/agents":                       `{"success":true,"data":[{"id":"0","name":"local","status":"online"}],"pagination":{"totalItems":1}}`,
	"/api/agents/0":                     `{"success":true,"data":{"id":"0","name":"local","status":"online"}}`,
	"/api/agents/0/containers":          `{"success":true,"data":[{"id":"c1","names":["web"],"state":"running"}],"counts":{"runningContainers":1},"pagination":{"totalItems":1}}`,
	"/api/agents/0/containers/web":      `{"success":true,"data":{"id":"c1","name":"web","state":{"status":"running","health":{"status":"healthy","failingStreak":0}}}}`,
	"/api/agents/0/projects":            `{"success":true,"data":[{"id":"p1","name":"shop","status":"running"}],"pagination":{"totalItems":1}}`,
	"/api/agents/0/projects/p1":         `{"success":true,"data":{"id":"p1","name":"shop","status":"running"}}`,
	"/api/agents/0/images":              `{"success":true,"data":[{"id":"sha256:1","repoTags":["busybox:1.37"]}],"pagination":{"totalItems":1}}`,
	"/api/app/version":                  `{"currentVersion":"v2.16.1","revision":"32f0cfe58"}`,
	"/api/agents/0/containers/my%20app": `{"success":true,"data":{"id":"c2","name":"my app"}}`,
}

func (f *fakeArcane) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.seen = append(f.seen, r.URL.EscapedPath()+"?"+r.URL.RawQuery)
	f.keys = append(f.keys, r.Header.Get("X-API-Key"))
	status, delay := f.status, f.delay
	f.mu.Unlock()
	if delay > 0 {
		select {
		case <-time.After(delay):
		case <-r.Context().Done():
			return
		}
	}
	if status != 0 {
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"title":"` + http.StatusText(status) + `","status":` + jsonInt(status) + `,"detail":"refused by the fake"}`))
		return
	}
	body, ok := fakeRoutes[r.URL.EscapedPath()]
	if !ok {
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"title":"Not Found","status":404,"detail":"Environment not found"}`))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(body))
}

func jsonInt(n int) string { return strconv.Itoa(n) }

func (f *fakeArcane) requests() (seen, keys []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.seen), slices.Clone(f.keys)
}

func testDeps(t *testing.T, url, key string) *toolutil.Deps {
	t.Helper()
	c, err := arcane.New(arcane.Options{BaseURL: url, APIKey: key, Timeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	return &toolutil.Deps{Client: c, EnvironmentID: "0", MaxDownloadBytes: 1 << 20}
}

// connect registers the resources over cat on a fresh server and returns a
// connected client.
func connect(t *testing.T, cat *actioncatalog.Catalog, deps *toolutil.Deps, opts Options) *mcp.ClientSession {
	t.Helper()
	server := mcp.NewServer(&mcp.Implementation{Name: "t", Version: "t"}, nil)
	Register(server, cat, deps, opts)
	st, ct := mcp.NewInMemoryTransports()
	ss, err := server.Connect(context.Background(), st, nil)
	if err != nil {
		t.Fatal(err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "c", Version: "t"}, nil).Connect(context.Background(), ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cs.Close()
		_ = ss.Wait()
	})
	return cs
}

func buildCatalog(t *testing.T, opts actioncatalog.Options) *actioncatalog.Catalog {
	t.Helper()
	cat, err := tools.BuildCatalog(opts)
	if err != nil {
		t.Fatal(err)
	}
	return cat
}

func readJSON(t *testing.T, cs *mcp.ClientSession, uri string) (map[string]any, error) {
	t.Helper()
	res, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: uri})
	if err != nil {
		return nil, err
	}
	if len(res.Contents) != 1 || res.Contents[0].MIMEType != JSONType || res.Contents[0].URI != uri {
		t.Fatalf("%s: contents = %+v", uri, res.Contents)
	}
	if res.CacheScope != CacheScopePrivate || res.TTLMs != 0 {
		t.Errorf("%s: cache %+v, want private and stale at once", uri, res.Cacheable)
	}
	var out map[string]any
	if err = json.Unmarshal([]byte(res.Contents[0].Text), &out); err != nil {
		t.Fatalf("%s is not JSON: %v", uri, err)
	}
	return out, nil
}

func TestUnit_Read_EveryDataResource_ReturnsTheActionValue(t *testing.T) {
	f := newFake(t)
	cs := connect(t, buildCatalog(t, actioncatalog.Options{}), testDeps(t, f.srv.URL, "k1"), Options{})
	tests := []struct {
		uri       string
		wantPath  string
		wantQuery string
		check     func(map[string]any) bool
	}{
		{"arcane://environments", "/api/agents", "limit=-1", func(m map[string]any) bool { return len(items(m)) == 1 && m["pagination"] != nil }},
		{"arcane://version", "/api/app/version", "", func(m map[string]any) bool { return m["currentVersion"] == "v2.16.1" }},
		{"arcane://environment/0", "/api/agents/0", "", func(m map[string]any) bool { return m["name"] == "local" }},
		{"arcane://environment/0/containers", "/api/agents/0/containers", "limit=-1", func(m map[string]any) bool { return len(items(m)) == 1 }},
		{"arcane://environment/0/container/web", "/api/agents/0/containers/web", "", func(m map[string]any) bool {
			state, _ := m["state"].(map[string]any)
			return state != nil && state["health"] != nil
		}},
		{"arcane://environment/0/container/my%20app", "/api/agents/0/containers/my%20app", "", func(m map[string]any) bool { return m["name"] == "my app" }},
		{"arcane://environment/0/projects", "/api/agents/0/projects", "limit=-1", func(m map[string]any) bool { return len(items(m)) == 1 }},
		{"arcane://environment/0/project/p1", "/api/agents/0/projects/p1", "", func(m map[string]any) bool { return m["name"] == "shop" }},
		{"arcane://environment/0/images", "/api/agents/0/images", "limit=-1", func(m map[string]any) bool { return len(items(m)) == 1 }},
	}
	for _, tt := range tests {
		t.Run(tt.uri, func(t *testing.T) {
			before, _ := f.requests()
			got, err := readJSON(t, cs, tt.uri)
			if err != nil {
				t.Fatalf("read: %v", err)
			}
			if !tt.check(got) {
				t.Errorf("value = %v", got)
			}
			seen, keys := f.requests()
			if len(seen) != len(before)+1 {
				t.Fatalf("requests = %v", seen[len(before):])
			}
			path, query, _ := strings.Cut(seen[len(seen)-1], "?")
			if path != tt.wantPath || !strings.Contains(query, tt.wantQuery) {
				t.Errorf("request = %s, want %s?%s", seen[len(seen)-1], tt.wantPath, tt.wantQuery)
			}
			if tt.uri != "arcane://version" && keys[len(keys)-1] != "k1" {
				// server.app_version is a public route: no credential (D19).
				t.Errorf("X-API-Key = %q, want the server's key", keys[len(keys)-1])
			}
		})
	}
}

func items(m map[string]any) []any {
	v, _ := m["items"].([]any)
	return v
}

func TestUnit_Read_ArcaneErrors_AreJSONRPCErrors(t *testing.T) {
	tests := []struct {
		name     string
		status   int
		uri      string
		wantCode int64
		wantMsg  string
	}{
		{"unknown environment is not found", 0, "arcane://environment/nope", jsonrpc.CodeInvalidParams, "Resource not found"},
		{"unknown container is not found", 0, "arcane://environment/0/container/ghost", jsonrpc.CodeInvalidParams, "container.get"},
		{"401 keeps its status", http.StatusUnauthorized, "arcane://environments", -40100, "ARCANE_API_KEY"},
		{"403 keeps its status", http.StatusForbidden, "arcane://environment/0/containers", -40300, "permission"},
		{"500 keeps its status", http.StatusInternalServerError, "arcane://environment/0/images", -50000, "image.list failed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFake(t)
			f.status = tt.status
			cs := connect(t, buildCatalog(t, actioncatalog.Options{}), testDeps(t, f.srv.URL, "k"), Options{})
			_, err := readJSON(t, cs, tt.uri)
			werr, ok := errors.AsType[*jsonrpc.Error](err)
			if !ok || werr.Code != tt.wantCode || !strings.Contains(werr.Message, tt.wantMsg) {
				t.Fatalf("err = %v (%T), want code %d with %q", err, err, tt.wantCode, tt.wantMsg)
			}
			if !strings.Contains(string(werr.Data), tt.uri) {
				t.Errorf("data = %s, want the URI", werr.Data)
			}
		})
	}
}

func TestUnit_Read_ArcaneUnreachable_InternalError(t *testing.T) {
	cs := connect(t, buildCatalog(t, actioncatalog.Options{}), testDeps(t, netfixture.DeadEndpoint(t), "k"), Options{})
	_, err := readJSON(t, cs, "arcane://environments")
	werr, ok := errors.AsType[*jsonrpc.Error](err)
	if !ok || werr.Code != jsonrpc.CodeInternalError || !strings.Contains(werr.Message, "environment.list failed") {
		t.Fatalf("err = %v", err)
	}
}

func TestUnit_Read_ActionDeadline_EndsTheRead_AuditsTimeout(t *testing.T) {
	f := newFake(t)
	f.delay = 2 * time.Second
	var logs bytes.Buffer
	policy := toolutil.Policy{
		ActionTimeout: 50 * time.Millisecond,
		Audit:         toolutil.AuditOptions{Logger: slog.New(slog.NewTextHandler(&logs, nil))},
	}
	cs := connect(t, buildCatalog(t, actioncatalog.Options{}), testDeps(t, f.srv.URL, "k"), Options{Policy: policy})
	start := time.Now()
	_, err := readJSON(t, cs, "arcane://environments")
	if werr, ok := errors.AsType[*jsonrpc.Error](err); !ok || werr.Code != jsonrpc.CodeInternalError {
		t.Fatalf("err = %v", err)
	}
	if time.Since(start) > time.Second {
		t.Errorf("the read was not bounded by the action deadline: %s", time.Since(start))
	}
	if !strings.Contains(logs.String(), "reason="+toolutil.ReasonRequestTimeout) {
		t.Errorf("audit = %s", logs.String())
	}
}

func TestUnit_Read_AuditLog_OneRecordPerRead(t *testing.T) {
	f := newFake(t)
	var logs bytes.Buffer
	policy := toolutil.Policy{Audit: toolutil.AuditOptions{KeyFingerprint: "abc123", Logger: slog.New(slog.NewTextHandler(&logs, nil))}}
	cs := connect(t, buildCatalog(t, actioncatalog.Options{}), testDeps(t, f.srv.URL, "k"), Options{Policy: policy})
	if _, err := readJSON(t, cs, "arcane://environment/0/containers"); err != nil {
		t.Fatal(err)
	}
	_, _ = readJSON(t, cs, "arcane://environment/nope")
	if _, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: Guides[0].URI()}); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(logs.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("audit records = %d (guides are not audited):\n%s", len(lines), logs.String())
	}
	for i, want := range []string{"action=container.list outcome=ok", "action=environment.get outcome=error"} {
		for _, w := range []string{`msg="resource read"`, "surface=resource", "tool=resources/read", want, "key=abc123"} {
			if !strings.Contains(lines[i], w) {
				t.Errorf("record %d lacks %q: %s", i, w, lines[i])
			}
		}
	}
}

func TestUnit_Read_AuditLogOff_NothingWritten(t *testing.T) {
	f := newFake(t)
	var logs bytes.Buffer
	policy := toolutil.Policy{Audit: toolutil.AuditOptions{Disabled: true, Logger: slog.New(slog.NewTextHandler(&logs, nil))}}
	cs := connect(t, buildCatalog(t, actioncatalog.Options{}), testDeps(t, f.srv.URL, "k"), Options{Policy: policy})
	if _, err := readJSON(t, cs, "arcane://environments"); err != nil {
		t.Fatal(err)
	}
	if logs.Len() != 0 {
		t.Errorf("audit off wrote %s", logs.String())
	}
}

func TestUnit_Read_NoClient_InternalError(t *testing.T) {
	cs := connect(t, buildCatalog(t, actioncatalog.Options{}), nil, Options{})
	_, err := readJSON(t, cs, "arcane://environments")
	if werr, ok := errors.AsType[*jsonrpc.Error](err); !ok || werr.Code != jsonrpc.CodeInternalError {
		t.Fatalf("err = %v", err)
	}
}

// listed returns the resource URIs and template URIs a client sees.
func listed(t *testing.T, cs *mcp.ClientSession) (uris, templates []string) {
	t.Helper()
	for r, err := range cs.Resources(context.Background(), nil) {
		if err != nil {
			t.Fatal(err)
		}
		uris = append(uris, r.URI)
	}
	for r, err := range cs.ResourceTemplates(context.Background(), nil) {
		if err != nil {
			t.Fatal(err)
		}
		templates = append(templates, r.URITemplate)
	}
	return uris, templates
}

func TestUnit_Register_CatalogOptions_DecideTheDataResources(t *testing.T) {
	all := func(DataResource) bool { return true }
	tests := []struct {
		name string
		opts actioncatalog.Options
		want func(DataResource) bool
	}{
		{"full catalog", actioncatalog.Options{}, all},
		{"read-only keeps every read", actioncatalog.Options{ReadOnly: true}, all},
		{
			"an excluded action takes its resource with it",
			actioncatalog.Options{Exclude: []string{"container.get", "arcane_image_list", "server"}},
			func(r DataResource) bool {
				return r.Action != "container.get" && r.Action != "image.list" && r.Action != "server.app_version"
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cs := connect(t, buildCatalog(t, tt.opts), nil, Options{})
			uris, templates := listed(t, cs)
			for _, r := range Data {
				in := slices.Contains(uris, r.URI) || slices.Contains(templates, r.URI)
				if in != tt.want(r) {
					t.Errorf("%s listed = %v, want %v", r.URI, in, tt.want(r))
				}
			}
			for _, g := range Guides {
				if !slices.Contains(uris, g.URI()) {
					t.Errorf("guide %s not listed", g.URI())
				}
			}
		})
	}
}

func TestUnit_Data_EveryActionIsARead_AndTemplatesNameItsParameters(t *testing.T) {
	cat := buildCatalog(t, actioncatalog.Options{})
	names := map[string]bool{}
	for _, r := range Data {
		if names[r.Name] {
			t.Errorf("duplicate name %s", r.Name)
		}
		names[r.Name] = true
		spec, ok := cat.Lookup(r.Action)
		if !ok {
			t.Errorf("%s: action %s is not in the catalog", r.URI, r.Action)
			continue
		}
		if spec.Mutating || spec.Destructive {
			t.Errorf("%s: %s changes state", r.URI, r.Action)
		}
		props, _ := spec.InputSchema["properties"].(map[string]any)
		vars, ok := Match(r.URI, r.URI)
		if !ok {
			t.Fatalf("%s does not match itself", r.URI)
		}
		for v := range vars {
			if _, has := props[strings.Trim(v, "{}")]; !has {
				t.Errorf("%s: variable %s is not a parameter of %s", r.URI, v, r.Action)
			}
		}
		for k := range r.Fixed {
			if _, has := props[k]; !has {
				t.Errorf("%s: fixed argument %s is not a parameter of %s", r.URI, k, r.Action)
			}
		}
		if !strings.Contains(r.Description, r.Action) {
			t.Errorf("%s: the description does not name %s", r.URI, r.Action)
		}
	}
}

func TestUnit_Match_Templates(t *testing.T) {
	tests := []struct {
		template, uri string
		want          map[string]string
	}{
		{"arcane://environments", "arcane://environments", map[string]string{}},
		{"arcane://environment/{environmentId}", "arcane://environment/0", map[string]string{"environmentId": "0"}},
		{"arcane://environment/{environmentId}/container/{containerId}", "arcane://environment/e1/container/a%2Fb", map[string]string{"environmentId": "e1", "containerId": "a/b"}},
		{"arcane://environment/{environmentId}", "arcane://environment/", nil},
		{"arcane://environment/{environmentId}", "arcane://environment/0/containers", nil},
		{"arcane://environment/{environmentId}/containers", "arcane://environment/0/images", nil},
		{"arcane://environment/{environmentId}", "arcane://environment/%zz", nil},
	}
	for _, tt := range tests {
		t.Run(tt.uri, func(t *testing.T) {
			got, ok := Match(tt.template, tt.uri)
			if ok != (tt.want != nil) {
				t.Fatalf("Match ok = %v, want %v", ok, tt.want != nil)
			}
			for k, v := range tt.want {
				if got[k] != v {
					t.Errorf("%s = %q, want %q", k, got[k], v)
				}
			}
		})
	}
}

func TestUnit_Run_URIOutsideTheTemplate_NotFound(t *testing.T) {
	cat := buildCatalog(t, actioncatalog.Options{})
	spec, _ := cat.Lookup("environment.get")
	r := &reader{res: Data[2], spec: spec, deps: testDeps(t, "http://127.0.0.1:1", "k")}
	_, err := r.read(context.Background(), &mcp.ReadResourceRequest{Params: &mcp.ReadResourceParams{URI: "arcane://other/0"}})
	if werr, ok := errors.AsType[*jsonrpc.Error](err); !ok || werr.Code != jsonrpc.CodeInvalidParams {
		t.Fatalf("err = %v", err)
	}
}

func TestUnit_Run_InvalidArguments_InvalidParams(t *testing.T) {
	cat := buildCatalog(t, actioncatalog.Options{})
	spec, _ := cat.Lookup("environment.list")
	res := DataResource{URI: "arcane://environments", Action: spec.ID, Fixed: map[string]any{"limit": "many"}}
	r := &reader{res: res, spec: spec, deps: testDeps(t, "http://127.0.0.1:1", "k")}
	_, err := r.read(context.Background(), &mcp.ReadResourceRequest{Params: &mcp.ReadResourceParams{URI: "arcane://environments"}})
	if werr, ok := errors.AsType[*jsonrpc.Error](err); !ok || werr.Code != jsonrpc.CodeInvalidParams {
		t.Fatalf("err = %v", err)
	}
}

func TestUnit_Run_EmptyResult_EmptyObject(t *testing.T) {
	spec := &toolutil.ActionSpec{
		ID: "x.get", Domain: "x", Action: "get", InputSchema: map[string]any{"type": "object"},
		Handler: func(context.Context, *toolutil.Deps, *toolutil.ActionSpec, map[string]any) (*toolutil.Result, error) {
			return &toolutil.Result{}, nil
		},
	}
	r := &reader{res: DataResource{URI: "arcane://x", Action: "x.get"}, spec: spec, deps: testDeps(t, "http://127.0.0.1:1", "k")}
	got, err := r.read(context.Background(), &mcp.ReadResourceRequest{Params: &mcp.ReadResourceParams{URI: "arcane://x"}})
	if err != nil || got.Contents[0].Text != "{}" {
		t.Fatalf("read = %+v, %v", got, err)
	}
}

func TestUnit_Run_UnencodableValue_InternalError(t *testing.T) {
	spec := &toolutil.ActionSpec{
		ID: "x.get", Domain: "x", Action: "get", InputSchema: map[string]any{"type": "object"},
		Handler: func(context.Context, *toolutil.Deps, *toolutil.ActionSpec, map[string]any) (*toolutil.Result, error) {
			return &toolutil.Result{Data: map[string]any{"bad": make(chan int)}}, nil
		},
	}
	r := &reader{res: DataResource{URI: "arcane://x", Action: "x.get"}, spec: spec, deps: testDeps(t, "http://127.0.0.1:1", "k")}
	_, err := r.read(context.Background(), &mcp.ReadResourceRequest{Params: &mcp.ReadResourceParams{URI: "arcane://x"}})
	if werr, ok := errors.AsType[*jsonrpc.Error](err); !ok || werr.Code != jsonrpc.CodeInternalError {
		t.Fatalf("err = %v", err)
	}
}

func TestUnit_FailureReason_ClosedSet(t *testing.T) {
	tests := []struct {
		err  error
		want string
	}{
		{context.DeadlineExceeded, toolutil.ReasonRequestTimeout},
		{context.Canceled, toolutil.ReasonCancelled},
		{errors.New("boom"), ""},
	}
	for _, tt := range tests {
		if got := failureReason(tt.err); got != tt.want {
			t.Errorf("failureReason(%v) = %q, want %q", tt.err, got, tt.want)
		}
	}
}

func TestUnit_Register_SurfaceIsKept(t *testing.T) {
	cs := connect(t, buildCatalog(t, actioncatalog.Options{}), nil, Options{Surface: config.SurfaceMeta})
	res, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: Guides[0].URI()})
	if err != nil || !strings.Contains(res.Contents[0].Text, "arcane_project `{\"action\": \"deploy\"") {
		t.Fatalf("guide on meta = %v, %v", res, err)
	}
}

// A failed read carries the hint a tool call would: the credential the
// server actually sent, and no suggestion of an action it withholds.
func TestUnit_ReadError_HintFollowsCredentialAndCatalog(t *testing.T) {
	failing := func(err error) *toolutil.ActionSpec {
		return &toolutil.ActionSpec{
			ID: "x.get", Domain: "x", Action: "get", InputSchema: map[string]any{"type": "object"},
			Handler: func(context.Context, *toolutil.Deps, *toolutil.ActionSpec, map[string]any) (*toolutil.Result, error) {
				return nil, err
			},
		}
	}
	readOnly := buildCatalog(t, actioncatalog.Options{ReadOnly: true})
	tests := []struct {
		name    string
		err     error
		source  toolutil.CredentialSource
		render  toolutil.RenderOptions
		want    string
		notWant string
	}{
		{"401 header", &arcane.APIError{Status: 401}, toolutil.CredentialClientHeader, toolutil.RenderOptions{}, "X-Arcane-API-Key header", "Check ARCANE_API_KEY"},
		{"401 operator", &arcane.APIError{Status: 401}, toolutil.CredentialOperator, toolutil.RenderOptions{}, "Check ARCANE_API_KEY", "X-Arcane-API-Key"},
		{
			"daemon down, read-only", &arcane.APIError{Status: 404, Detail: "Failed to retrieve container: failed to connect to Docker: x"}, "",
			toolutil.RenderOptions{Lookup: readOnly.Lookup},
			"Check the environment's status with `environment.get`", "environment.test",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			deps := testDeps(t, "http://127.0.0.1:1", "k")
			deps.Credential = tt.source
			r := &reader{res: DataResource{URI: "arcane://x", Action: "x.get"}, spec: failing(tt.err), deps: deps, render: tt.render}
			_, err := r.read(context.Background(), &mcp.ReadResourceRequest{Params: &mcp.ReadResourceParams{URI: "arcane://x"}})
			werr, ok := errors.AsType[*jsonrpc.Error](err)
			if !ok || !strings.Contains(werr.Message, tt.want) || strings.Contains(werr.Message, tt.notWant) {
				t.Fatalf("err = %v, want %q and not %q", err, tt.want, tt.notWant)
			}
		})
	}
}

// Through Register: a read's error hint spells actions as the active
// surface's tools do.
func TestRegister_ReadError_HintSpelledForTheSurface(t *testing.T) {
	arcaneSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"title":"Not Found","status":404,"detail":"Failed to retrieve container: failed to connect to Docker: failed to create Docker client: x"}`))
	}))
	t.Cleanup(arcaneSrv.Close)
	tests := []struct{ surface, want string }{
		{"dynamic", "`environment.test`"},
		{"meta", "`arcane_environment` (action `test`)"},
		{"individual", "`arcane_environment_test`"},
	}
	for _, tt := range tests {
		t.Run(tt.surface, func(t *testing.T) {
			cs := connect(t, buildCatalog(t, actioncatalog.Options{}), testDeps(t, arcaneSrv.URL, "k"), Options{Surface: tt.surface})
			_, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: "arcane://environment/0/container/x"})
			if err == nil || !strings.Contains(err.Error(), "could not reach the Docker daemon") || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want the daemon hint naming %s", err, tt.want)
			}
		})
	}
}
