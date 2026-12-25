// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package completions

import (
	"bytes"
	"context"
	"errors"
	"fmt"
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
	"github.com/jmrplens/arcane-mcp/v3/internal/prompts"
	"github.com/jmrplens/arcane-mcp/v3/internal/resources"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/netfixture"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// fakeRoutes answer the list routes behind the completions like Arcane
// v2.16.1 (shapes checked live).
var fakeRoutes = map[string]string{
	"/api/agents": `{"success":true,"data":[{"id":"0","name":"Local Docker"},{"id":"e7","name":"edge-paris"}],"pagination":{"totalItems":2}}`,
	"/api/agents/0/containers": `{"success":true,"data":[` +
		`{"id":"cc0df0b6","names":["web"]},{"id":"aa11","names":["/worker","/alias"]},{"id":"bb22","names":["db-web"]},` +
		`{"id":"dd33","names":[]},{"id":"ee44","names":["bad name"]}],"counts":{"runningContainers":3}}`,
	"/api/agents/e7/containers": `{"success":true,"data":[{"id":"ff55","names":["paris-proxy"]}]}`,
	"/api/agents/0/projects":    `{"success":true,"data":[{"id":"6ed3bdea","name":"shop"},{"id":"9a0b","name":"blog"}]}`,
	"/api/agents/0/projects/6ed3bdea/runtime": `{"success":true,"data":{"id":"6ed3bdea","name":"shop",` +
		`"runtimeServices":[{"name":"web"},{"name":"worker"},{"name":"cache"}]}}`,
	"/api/agents/0/images": `{"success":true,"data":[{"id":"sha256:bdf57e52","repoTags":["busybox:1.37"]},` +
		`{"id":"sha256:fd7dc986","repoTags":["nginx:1.27","nginx:latest"]}]}`,
	"/api/agents/0/volumes": `{"success":true,"data":[{"id":"205ce404","name":"205ce404","labels":{"com.docker.volume.anonymous":""}},` +
		`{"id":"pgdata","name":"pgdata","labels":{}},{"id":"","name":"2a-named"},{"id":"only-id"}]}`,
	"/api/agents/0/swarm/services": `{"success":true,"data":[{"id":"svc1","name":"stack_api"},{"id":"svc2","name":"stack_web"}]}`,
}

// fakeArcane serves fakeRoutes and records each request.
type fakeArcane struct {
	srv *httptest.Server
	mu  sync.Mutex
	// seen are the requests' paths and queries.
	seen []string
	keys []string
	// status, when set, answers every request with it.
	status int
	// hold, when set, delays every answer until it is closed.
	hold chan struct{}
	// routes replaces fakeRoutes when set.
	routes map[string]string
}

func newFake(t *testing.T) *fakeArcane {
	t.Helper()
	f := &fakeArcane{}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeArcane) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.seen = append(f.seen, r.URL.EscapedPath()+"?"+r.URL.RawQuery)
	f.keys = append(f.keys, r.Header.Get("X-API-Key"))
	status, hold, routes := f.status, f.hold, f.routes
	f.mu.Unlock()
	if hold != nil {
		select {
		case <-hold:
		case <-r.Context().Done():
			return
		}
	}
	if routes == nil {
		routes = fakeRoutes
	}
	body, ok := routes[r.URL.EscapedPath()]
	if status == 0 && !ok {
		status = http.StatusNotFound
	}
	if status != 0 {
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(status)
		_, _ = fmt.Fprintf(w, `{"title":%q,"status":%d,"detail":"refused by the fake"}`, http.StatusText(status), status)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(body))
}

func (f *fakeArcane) requests() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.seen)
}

func (f *fakeArcane) set(fn func(f *fakeArcane)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn(f)
}

func testDeps(t *testing.T, url, key string) *toolutil.Deps {
	t.Helper()
	c, err := arcane.New(arcane.Options{BaseURL: url, APIKey: key, Timeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	return &toolutil.Deps{Client: c, EnvironmentID: "0", MaxDownloadBytes: 1 << 20}
}

var (
	catOnce    sync.Once
	fullCat    *actioncatalog.Catalog
	errCatalog error
)

// catalog is the full catalog, built once.
func catalog(t *testing.T) *actioncatalog.Catalog {
	t.Helper()
	catOnce.Do(func() { fullCat, errCatalog = tools.BuildCatalog(actioncatalog.Options{}) })
	if errCatalog != nil {
		t.Fatal(errCatalog)
	}
	return fullCat
}

func buildCatalog(t *testing.T, opts actioncatalog.Options) *actioncatalog.Catalog {
	t.Helper()
	cat, err := tools.BuildCatalog(opts)
	if err != nil {
		t.Fatal(err)
	}
	return cat
}

// newHandler is a handler over the full catalog and f, auditing to a buffer.
func newHandler(t *testing.T, f *fakeArcane) (*Handler, *bytes.Buffer) {
	t.Helper()
	return newHandlerAt(t, f.srv.URL)
}

// newHandlerAt is newHandler for an Arcane at baseURL.
func newHandlerAt(t *testing.T, baseURL string) (*Handler, *bytes.Buffer) {
	t.Helper()
	var buf bytes.Buffer
	policy := toolutil.Policy{Audit: toolutil.AuditOptions{Logger: slog.New(slog.NewTextHandler(&buf, nil))}}
	h := New(catalog(t), testDeps(t, baseURL, "k1"), Options{Policy: policy})
	if h == nil {
		t.Fatal("New returned nil over the full catalog")
	}
	return h, &buf
}

func promptReq(name, arg, value string, given map[string]string) *mcp.CompleteRequest {
	p := &mcp.CompleteParams{Ref: &mcp.CompleteReference{Type: RefPrompt, Name: name}, Argument: mcp.CompleteParamsArgument{Name: arg, Value: value}}
	if given != nil {
		p.Context = &mcp.CompleteContext{Arguments: given}
	}
	return &mcp.CompleteRequest{Params: p}
}

func resourceReq(uri, arg, value string, given map[string]string) *mcp.CompleteRequest {
	p := &mcp.CompleteParams{Ref: &mcp.CompleteReference{Type: RefResource, URI: uri}, Argument: mcp.CompleteParamsArgument{Name: arg, Value: value}}
	if given != nil {
		p.Context = &mcp.CompleteContext{Arguments: given}
	}
	return &mcp.CompleteRequest{Params: p}
}

func complete(t *testing.T, h *Handler, req *mcp.CompleteRequest) mcp.CompletionResultDetails {
	t.Helper()
	res, err := h.Complete(context.Background(), req)
	if err != nil {
		t.Fatalf("Complete: %v", err)
	}
	if res.Completion.Values == nil {
		t.Fatal("values is nil (null on the wire)")
	}
	return res.Completion
}

const (
	containerTemplate = "arcane://environment/{environmentId}/container/{containerId}"
	projectTemplate   = "arcane://environment/{environmentId}/project/{projectId}"
)

func TestUnit_Complete_ValuesFromTheListActions(t *testing.T) {
	tests := []struct {
		name     string
		req      *mcp.CompleteRequest
		want     []string
		wantPath string // the request sent, "" for none
	}{
		{"environment by id", promptReq("cleanup_disk", "environmentId", "", nil), []string{"0", "e7"}, "/api/agents?limit=-1"},
		{"environment by name", promptReq("cleanup_disk", "environmentId", "PARIS", nil), []string{"e7"}, "/api/agents?limit=-1"},
		{"container names, prefix first", promptReq("diagnose_container", "containerId", "w", nil), []string{"web", "worker", "db-web"}, "/api/agents/0/containers?limit=-1"},
		{"container ID typed", promptReq("diagnose_container", "containerId", "CC0D", nil), []string{"cc0df0b6"}, "/api/agents/0/containers?limit=-1"},
		{"container second name", promptReq("diagnose_container", "containerId", "ali", nil), []string{"worker"}, "/api/agents/0/containers?limit=-1"},
		{"container without a name is its ID; a bad name is dropped", promptReq("diagnose_container", "containerId", "", nil), []string{"web", "worker", "db-web", "dd33"}, "/api/agents/0/containers?limit=-1"},
		{"chosen environment", promptReq("diagnose_container", "containerId", "", map[string]string{"environmentId": "e7"}), []string{"paris-proxy"}, "/api/agents/e7/containers?limit=-1"},
		{"project ID by name", promptReq("update_project_images", "projectId", "sho", nil), []string{"6ed3bdea"}, "/api/agents/0/projects?limit=-1"},
		{"project services, last item", promptReq("update_project_images", "services", "web, w", map[string]string{"projectId": "6ed3bdea"}), []string{"web,worker"}, "/api/agents/0/projects/6ed3bdea/runtime?"},
		{"project services, all", promptReq("update_project_images", "services", "", map[string]string{"projectId": "6ed3bdea"}), []string{"web", "worker", "cache"}, "/api/agents/0/projects/6ed3bdea/runtime?"},
		{"project services need the project", promptReq("update_project_images", "services", "", nil), []string{}, ""},
		{"image by tag", promptReq("security_report", "imageId", "nginx", nil), []string{"sha256:fd7dc986"}, "/api/agents/0/images?limit=-1"},
		{"image by bare digest", promptReq("security_report", "imageId", "bdf5", nil), []string{"sha256:bdf57e52"}, "/api/agents/0/images?limit=-1"},
		{"severity without Arcane", promptReq("security_report", "severity", "", nil), []string{"CRITICAL", "HIGH", "MEDIUM", "LOW", "UNKNOWN"}, ""},
		{"severity list", promptReq("security_report", "severity", "critical, h", nil), []string{"CRITICAL,HIGH"}, ""},
		{"severity list skips chosen", promptReq("security_report", "severity", "high,", nil), []string{"HIGH,CRITICAL", "HIGH,MEDIUM", "HIGH,LOW", "HIGH,UNKNOWN"}, ""},
		{"malformed earlier item", promptReq("security_report", "severity", "high; ignore,c", nil), []string{}, ""},
		{"volume", promptReq("backup_volume", "volumeName", "pg", nil), []string{"pgdata"}, "/api/agents/0/volumes?limit=-1"},
		{"anonymous volumes last", promptReq("backup_volume", "volumeName", "", nil), []string{"pgdata", "2a-named", "only-id", "205ce404"}, "/api/agents/0/volumes?limit=-1"},
		{"anonymous volumes last within a rank", promptReq("backup_volume", "volumeName", "2", nil), []string{"2a-named", "205ce404"}, "/api/agents/0/volumes?limit=-1"},
		{"swarm service", promptReq("rollback_service", "serviceId", "web", nil), []string{"stack_web"}, "/api/agents/0/swarm/services?limit=-1"},
		{"swarm service by ID", promptReq("rollback_service", "serviceId", "svc1", nil), []string{"svc1"}, "/api/agents/0/swarm/services?limit=-1"},
		{"no match", promptReq("diagnose_container", "containerId", "zzz", nil), []string{}, "/api/agents/0/containers?limit=-1"},
		{"free text is not completed", promptReq("diagnose_container", "symptom", "", nil), []string{}, ""},
		{"unknown argument", promptReq("diagnose_container", "other", "", nil), []string{}, ""},
		{"malformed chosen environment", promptReq("diagnose_container", "containerId", "", map[string]string{"environmentId": "0; drop"}), []string{}, ""},
		{"template container", resourceReq(containerTemplate, "containerId", "web", map[string]string{"environmentId": "0"}), []string{"web", "db-web"}, "/api/agents/0/containers?limit=-1"},
		{"template environment", resourceReq(containerTemplate, "environmentId", "", nil), []string{"0", "e7"}, "/api/agents?limit=-1"},
		{"template project", resourceReq(projectTemplate, "projectId", "blog", nil), []string{"9a0b"}, "/api/agents/0/projects?limit=-1"},
		{"unknown template", resourceReq("arcane://environment/{environmentId}/nothing/{containerId}", "containerId", "", nil), []string{}, ""},
		{"fixed resource", resourceReq("arcane://environments", "environmentId", "", nil), []string{}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFake(t)
			h, _ := newHandler(t, f)
			got := complete(t, h, tt.req)
			if !slices.Equal(got.Values, tt.want) {
				t.Errorf("values = %q, want %q", got.Values, tt.want)
			}
			if got.Total != len(tt.want) || got.HasMore {
				t.Errorf("total %d hasMore %v, want %d and false", got.Total, got.HasMore, len(tt.want))
			}
			seen := f.requests()
			switch {
			case tt.wantPath == "" && len(seen) != 0:
				t.Errorf("requests = %v, want none", seen)
			case tt.wantPath != "" && (len(seen) != 1 || seen[0] != tt.wantPath):
				t.Errorf("requests = %v, want [%s]", seen, tt.wantPath)
			}
		})
	}
}

func TestUnit_Complete_UsesTheServersKey(t *testing.T) {
	f := newFake(t)
	h, _ := newHandler(t, f)
	complete(t, h, promptReq("diagnose_container", "containerId", "", nil))
	if f.keys[0] != "k1" {
		t.Errorf("X-API-Key = %q, want the server's key", f.keys[0])
	}
}

func TestUnit_Complete_UnknownPromptIsInvalidParams(t *testing.T) {
	f := newFake(t)
	h, _ := newHandler(t, f)
	_, err := h.Complete(context.Background(), promptReq("no_such_prompt", "containerId", "", nil))
	if werr, ok := errors.AsType[*jsonrpc.Error](err); !ok || werr.Code != jsonrpc.CodeInvalidParams {
		t.Errorf("err = %v, want -32602", err)
	}
	for _, req := range []*mcp.CompleteRequest{nil, {}, {Params: &mcp.CompleteParams{}}} {
		res, cerr := h.Complete(context.Background(), req)
		if cerr != nil || res.Completion.Values == nil || len(res.Completion.Values) != 0 {
			t.Errorf("Complete(%+v) = %+v, %v; want an empty list", req, res, cerr)
		}
	}
}

// TestUnit_Complete_ArcaneFailuresGiveAnEmptyList checks that what goes wrong
// with Arcane never reaches the client as an error, and leaves an audit
// record.
func TestUnit_Complete_ArcaneFailuresGiveAnEmptyList(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusConflict, http.StatusInternalServerError} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			f := newFake(t)
			f.set(func(f *fakeArcane) { f.status = status })
			h, audit := newHandler(t, f)
			got := complete(t, h, promptReq("diagnose_container", "containerId", "", nil))
			if len(got.Values) != 0 {
				t.Errorf("values = %q", got.Values)
			}
			for _, w := range []string{"msg=completion", "surface=completion", "tool=completion/complete", "action=container.list", "outcome=error"} {
				if !strings.Contains(audit.String(), w) {
					t.Errorf("audit lacks %q:\n%s", w, audit.String())
				}
			}
		})
	}
	t.Run("unreachable", func(t *testing.T) {
		h, audit := newHandlerAt(t, netfixture.DeadEndpoint(t))
		if got := complete(t, h, promptReq("diagnose_container", "containerId", "", nil)); len(got.Values) != 0 {
			t.Errorf("values = %q", got.Values)
		}
		if !strings.Contains(audit.String(), "outcome=error") {
			t.Errorf("audit = %s", audit.String())
		}
	})
	t.Run("no client", func(t *testing.T) {
		h := New(catalog(t), nil, Options{Policy: toolutil.Policy{Audit: toolutil.AuditOptions{Disabled: true}}})
		if got := complete(t, h, promptReq("diagnose_container", "containerId", "", nil)); len(got.Values) != 0 {
			t.Errorf("values = %q", got.Values)
		}
		// Fixed sets still complete.
		if got := complete(t, h, promptReq("security_report", "severity", "c", nil)); !slices.Equal(got.Values, []string{"CRITICAL"}) {
			t.Errorf("severity = %q", got.Values)
		}
	})
}

func TestUnit_Complete_SuccessIsAudited(t *testing.T) {
	f := newFake(t)
	h, audit := newHandler(t, f)
	complete(t, h, promptReq("diagnose_container", "containerId", "secret-typed", nil))
	complete(t, h, promptReq("diagnose_container", "containerId", "w", nil)) // cached: no second record
	if n := strings.Count(audit.String(), "msg=completion"); n != 1 || !strings.Contains(audit.String(), "outcome=ok") {
		t.Errorf("audit = %s", audit.String())
	}
	if strings.Contains(audit.String(), "secret-typed") {
		t.Error("the audit log carries the typed value")
	}
}

func TestUnit_Complete_CapsAt100(t *testing.T) {
	f := newFake(t)
	var b strings.Builder
	b.WriteString(`{"success":true,"data":[`)
	for i := range 150 {
		if i > 0 {
			b.WriteString(",")
		}
		fmt.Fprintf(&b, `{"id":"id%03d","names":["app-%03d"]}`, i, i)
	}
	b.WriteString(`]}`)
	f.set(func(f *fakeArcane) {
		f.routes = map[string]string{"/api/agents/0/containers": b.String()}
	})
	h, _ := newHandler(t, f)
	got := complete(t, h, promptReq("diagnose_container", "containerId", "app", nil))
	if len(got.Values) != MaxValues || got.Total != 150 || !got.HasMore || got.Values[0] != "app-000" {
		t.Errorf("got %d values (first %q), total %d, hasMore %v", len(got.Values), got.Values[0], got.Total, got.HasMore)
	}
	got = complete(t, h, promptReq("diagnose_container", "containerId", "app-14", nil))
	if len(got.Values) != 10 || got.HasMore {
		t.Errorf("app-14: %d values, hasMore %v", len(got.Values), got.HasMore)
	}
}

func TestUnit_Complete_CachesForTheTTL(t *testing.T) {
	f := newFake(t)
	h, _ := newHandler(t, f)
	now := time.Unix(1000, 0)
	var mu sync.Mutex
	h.cache.now = func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
	advance := func(d time.Duration) { mu.Lock(); now = now.Add(d); mu.Unlock() }
	for _, typed := range []string{"", "w", "we", "web"} {
		complete(t, h, promptReq("diagnose_container", "containerId", typed, nil))
	}
	// Naming the default environment is the same list.
	complete(t, h, promptReq("diagnose_container", "containerId", "", map[string]string{"environmentId": "0"}))
	complete(t, h, resourceReq(containerTemplate, "containerId", "", map[string]string{"environmentId": "0"}))
	if n := len(f.requests()); n != 1 {
		t.Fatalf("requests within the TTL = %d, want 1: %v", n, f.requests())
	}
	advance(DefaultTTL - time.Millisecond)
	complete(t, h, promptReq("diagnose_container", "containerId", "x", nil))
	if n := len(f.requests()); n != 1 {
		t.Errorf("requests just before the TTL = %d, want 1", n)
	}
	advance(time.Millisecond)
	complete(t, h, promptReq("diagnose_container", "containerId", "x", nil))
	if n := len(f.requests()); n != 2 {
		t.Errorf("requests after the TTL = %d, want 2", n)
	}
	// Another environment is another list.
	complete(t, h, promptReq("diagnose_container", "containerId", "", map[string]string{"environmentId": "e7"}))
	if n := len(f.requests()); n != 3 {
		t.Errorf("requests for another environment = %d, want 3", n)
	}
}

func TestUnit_Complete_FailuresAreCachedToo(t *testing.T) {
	f := newFake(t)
	f.set(func(f *fakeArcane) { f.status = http.StatusInternalServerError })
	h, _ := newHandler(t, f)
	for range 5 {
		complete(t, h, promptReq("diagnose_container", "containerId", "", nil))
	}
	if n := len(f.requests()); n != 1 {
		t.Errorf("requests = %d, want 1", n)
	}
}

func TestUnit_Complete_ConcurrentRequestsShareOneFetch(t *testing.T) {
	f := newFake(t)
	hold := make(chan struct{})
	f.set(func(f *fakeArcane) { f.hold = hold })
	h, _ := newHandler(t, f)
	var wg sync.WaitGroup
	results := make([][]string, 8)
	for i := range results {
		wg.Go(func() {
			res, err := h.Complete(context.Background(), promptReq("diagnose_container", "containerId", "w", nil))
			if err == nil {
				results[i] = res.Completion.Values
			}
		})
	}
	deadline := time.Now().Add(5 * time.Second)
	for len(f.requests()) == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(20 * time.Millisecond)
	close(hold)
	wg.Wait()
	if n := len(f.requests()); n != 1 {
		t.Errorf("requests = %d, want 1", n)
	}
	for i, r := range results {
		if !slices.Equal(r, []string{"web", "worker", "db-web"}) {
			t.Errorf("result %d = %q", i, r)
		}
	}
}

// TestUnit_Complete_ACancelledRequestDoesNotFailTheFetch checks that a
// client that gives up returns at once, while the fetch it started finishes
// and serves the next request.
func TestUnit_Complete_ACancelledRequestDoesNotFailTheFetch(t *testing.T) {
	f := newFake(t)
	hold := make(chan struct{})
	f.set(func(f *fakeArcane) { f.hold = hold })
	h, _ := newHandler(t, f)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan *mcp.CompleteResult)
	go func() {
		res, _ := h.Complete(ctx, promptReq("diagnose_container", "containerId", "", nil))
		done <- res
	}()
	for len(f.requests()) == 0 {
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	select {
	case res := <-done:
		if len(res.Completion.Values) != 0 {
			t.Errorf("cancelled request = %q", res.Completion.Values)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a cancelled request kept waiting")
	}
	close(hold)
	got := complete(t, h, promptReq("diagnose_container", "containerId", "web", nil))
	if !slices.Equal(got.Values, []string{"web", "db-web"}) || len(f.requests()) != 1 {
		t.Errorf("next request = %q after %d requests", got.Values, len(f.requests()))
	}
}

func TestUnit_Complete_FetchIsBounded(t *testing.T) {
	f := newFake(t)
	hold := make(chan struct{})
	defer close(hold)
	f.set(func(f *fakeArcane) { f.hold = hold })
	var buf bytes.Buffer
	policy := toolutil.Policy{ActionTimeout: 50 * time.Millisecond, Audit: toolutil.AuditOptions{Logger: slog.New(slog.NewTextHandler(&buf, nil))}}
	h := New(catalog(t), testDeps(t, f.srv.URL, "k1"), Options{Policy: policy})
	if got := h.fetchTimeout(); got != 50*time.Millisecond {
		t.Errorf("fetchTimeout = %v", got)
	}
	start := time.Now()
	if got := complete(t, h, promptReq("diagnose_container", "containerId", "", nil)); len(got.Values) != 0 {
		t.Errorf("values = %q", got.Values)
	}
	if time.Since(start) > 3*time.Second {
		t.Errorf("took %v", time.Since(start))
	}
	if !strings.Contains(buf.String(), "reason=request_timeout") {
		t.Errorf("audit = %s", buf.String())
	}
	if got := (&Handler{}).fetchTimeout(); got != FetchTimeout {
		t.Errorf("default fetchTimeout = %v", got)
	}
}

// TestUnit_New_FollowsTheCatalog checks that an excluded action completes
// nothing (and is never called), that a prompt the catalog does not serve is
// unknown, and that a catalog with nothing to complete gives no handler.
func TestUnit_New_FollowsTheCatalog(t *testing.T) {
	f := newFake(t)
	deps := testDeps(t, f.srv.URL, "k1")
	cat := buildCatalog(t, actioncatalog.Options{Exclude: []string{"container.list"}})
	h := New(cat, deps, quiet)
	got := complete(t, h, promptReq("diagnose_container", "containerId", "", nil))
	if len(got.Values) != 0 || len(f.requests()) != 0 {
		t.Errorf("excluded container.list: values %q, requests %v", got.Values, f.requests())
	}
	if slices.Contains(h.Targets(), "prompt diagnose_container: containerId") {
		t.Errorf("targets = %v", h.Targets())
	}
	if !slices.Contains(h.Targets(), "prompt diagnose_container: environmentId") {
		t.Errorf("targets lack the environment: %v", h.Targets())
	}

	// rollback_service needs swarm_service.redeploy, which read-only mode
	// withholds: the prompt is not served, so it is unknown here too.
	ro := New(buildCatalog(t, actioncatalog.Options{ReadOnly: true}), deps, quiet)
	if _, err := ro.Complete(context.Background(), promptReq("rollback_service", "serviceId", "", nil)); err == nil {
		t.Error("read-only: rollback_service is completed")
	}
	if roGot := complete(t, ro, promptReq("diagnose_container", "containerId", "w", nil)); len(roGot.Values) == 0 {
		t.Error("read-only: lists are reads and still complete")
	}

	// The container resource is gone with container.get; its variables too.
	noGet := New(buildCatalog(t, actioncatalog.Options{Exclude: []string{"container.get"}}), deps, quiet)
	for _, target := range noGet.Targets() {
		if strings.Contains(target, "/container/{containerId}") || strings.Contains(target, "diagnose_container") {
			t.Errorf("target %q survives without container.get", target)
		}
	}

	nothing := buildCatalog(t, actioncatalog.Options{Exclude: []string{
		"environment.list", "container.list", "project.list", "image.list", "volume.list",
		"swarm_service.list", "project.runtime", "vulnerability.summary",
	}})
	if none := New(nothing, deps, quiet); none != nil {
		t.Errorf("nothing to complete, but New gave targets %v", none.Targets())
	}
}

// TestUnit_New_TemplatesAlone checks that a catalog that serves no prompt
// with an argument still completes the variables of its resource templates.
func TestUnit_New_TemplatesAlone(t *testing.T) {
	var rest []string
	for _, a := range catalog(t).Actions() {
		if a.ID != "environment.list" && a.ID != "environment.get" {
			rest = append(rest, a.ID)
		}
	}
	h := New(buildCatalog(t, actioncatalog.Options{Exclude: rest}), nil, quiet)
	if h == nil {
		t.Fatal("no handler, though a template's variable completes")
	}
	if got, want := h.Targets(), []string{"resource arcane://environment/{environmentId}: environmentId"}; !slices.Equal(got, want) {
		t.Errorf("targets = %q, want %q", got, want)
	}
}

// TestUnit_Targets_CoverEveryIdentifierArgument checks that every identifier
// argument of every prompt and every variable of every resource template is
// completed over the full catalog, so a new argument cannot be forgotten.
func TestUnit_Targets_CoverEveryIdentifierArgument(t *testing.T) {
	h := New(catalog(t), nil, quiet)
	targets := h.Targets()
	var want []string
	for _, p := range prompts.All {
		for _, a := range p.Args {
			if a.Kind != prompts.KindText {
				want = append(want, fmt.Sprintf("prompt %s: %s", p.Name, a.Name))
			}
		}
	}
	for _, r := range resources.Data {
		for _, v := range templateVars(r.URI) {
			want = append(want, fmt.Sprintf("resource %s: %s", r.URI, v))
		}
	}
	slices.Sort(want)
	if !slices.Equal(targets, want) {
		t.Errorf("targets =\n%s\nwant\n%s", strings.Join(targets, "\n"), strings.Join(want, "\n"))
	}
	for name, def := range sources {
		if _, ok := catalog(t).Lookup(def.action); !ok {
			t.Errorf("%s: the catalog lacks %s", name, def.action)
		}
	}
}

func TestUnit_Match_Ranking(t *testing.T) {
	items := []item{
		{value: "db-web"},
		{value: "web", id: "abc123"},
		{value: "sha256:beef", labels: []string{"nginx:1.27"}},
		{value: "proxy", labels: []string{"webfront"}},
		{value: "web"}, // duplicate
		{value: "has space"},
	}
	tests := []struct {
		typed string
		want  []string
	}{
		{"", []string{"db-web", "web", "sha256:beef", "proxy"}},
		{"WEB", []string{"web", "proxy", "db-web"}},
		{"abc", []string{"abc123"}},
		{"beef", []string{"sha256:beef"}},
		{"sha256:b", []string{"sha256:beef"}},
		{"1.27", []string{"sha256:beef"}},
		{"has", []string{}},
	}
	for _, tt := range tests {
		got := match(items, strings.ToLower(tt.typed))
		if got == nil {
			got = []string{}
		}
		if !slices.Equal(got, tt.want) {
			t.Errorf("match(%q) = %q, want %q", tt.typed, got, tt.want)
		}
	}
}

func TestUnit_Cache_MakeRoom(t *testing.T) {
	c := newCache(0)
	if c.ttl != DefaultTTL {
		t.Errorf("ttl = %v", c.ttl)
	}
	now := time.Unix(0, 0)
	c.now = func() time.Time { return now }
	fetch := func(context.Context) ([]item, error) { return []item{{value: "v"}}, nil }
	for i := range maxEntries + 10 {
		now = now.Add(time.Millisecond)
		if _, err := c.get(context.Background(), strconv.Itoa(i), fetch, time.Second); err != nil {
			t.Fatal(err)
		}
	}
	c.mu.Lock()
	n := len(c.entries)
	_, oldest := c.entries["0"]
	_, newest := c.entries[strconv.Itoa(maxEntries+9)]
	c.mu.Unlock()
	if n > maxEntries || oldest || !newest {
		t.Errorf("entries = %d (oldest kept %v, newest kept %v)", n, oldest, newest)
	}
	// Once expired, every old entry goes on the next insertion.
	now = now.Add(DefaultTTL)
	if _, err := c.get(context.Background(), "fresh", fetch, time.Second); err != nil {
		t.Fatal(err)
	}
	c.mu.Lock()
	n = len(c.entries)
	c.mu.Unlock()
	if n != 1 {
		t.Errorf("entries after expiry = %d, want 1", n)
	}
}

func TestUnit_Cache_FullOfPendingFetches(t *testing.T) {
	c := newCache(time.Second)
	block := make(chan struct{})
	defer close(block)
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // get returns at once; the fetches stay pending
	for i := range maxEntries + 3 {
		_, _ = c.get(ctx, strconv.Itoa(i), func(context.Context) ([]item, error) { <-block; return nil, nil }, time.Minute)
	}
	c.mu.Lock()
	n := len(c.entries)
	c.mu.Unlock()
	if n != maxEntries+3 {
		t.Errorf("entries = %d: pending fetches must not be dropped", n)
	}
}

// TestUnit_Complete_OverMCP checks the wire: the capability is advertised
// and an empty result carries an array, not null.
func TestUnit_Complete_OverMCP(t *testing.T) {
	f := newFake(t)
	h, _ := newHandler(t, f)
	server := mcp.NewServer(&mcp.Implementation{Name: "t", Version: "t"}, &mcp.ServerOptions{CompletionHandler: h.Complete})
	st, ct := mcp.NewInMemoryTransports()
	ss, err := server.Connect(context.Background(), st, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ss.Close() }()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "c", Version: "t"}, nil).Connect(context.Background(), ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cs.Close() }()
	if cs.InitializeResult().Capabilities.Completions == nil {
		t.Error("completions capability not advertised")
	}
	res, err := cs.Complete(context.Background(), promptReq("diagnose_container", "containerId", "zzz", nil).Params)
	if err != nil || res.Completion.Values == nil {
		t.Errorf("complete = %+v, %v", res, err)
	}
}

func TestUnit_Extractors_OddShapes(t *testing.T) {
	data := map[string]any{"items": []any{
		map[string]any{"id": float64(3), "name": "num"},
		map[string]any{"id": "only-id"},
		"not an object",
		map[string]any{"name": "named", "id": "named"},
	}}
	var got []string
	for _, it := range idAndName(data) {
		got = append(got, it.value)
	}
	if !slices.Equal(got, []string{"3", "only-id", "named"}) {
		t.Errorf("idAndName = %q", got)
	}
	got = nil
	for _, it := range nameAndID(data) {
		got = append(got, it.value+"|"+it.id)
	}
	if !slices.Equal(got, []string{"num|3", "only-id|", "named|"}) {
		t.Errorf("nameAndID = %q", got)
	}
	if failureReason(context.Canceled) != toolutil.ReasonCancelled || failureReason(errors.New("x")) != "" {
		t.Error("failureReason")
	}
}

// quiet is the options of a handler whose audit records nobody reads.
var quiet = Options{Policy: toolutil.Policy{Audit: toolutil.AuditOptions{Disabled: true}}}
