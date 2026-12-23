// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/surfacecall"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
	"github.com/jmrplens/arcane-mcp/v3/test/e2e/harness"
)

// The mode sweeps: every mutating action of the catalog, on each
// surface, against manager a's local environment, through the transport
// the run uses (the real binary over stdio by default). In read-only mode
// each is withheld as the safety page documents; in safe mode each answers
// the preview, an error result that says NOT EXECUTED. Neither mode may let
// a mutating request reach Arcane, which is checked where Arcane receives
// them: every request the server sends goes through a counting proxy in
// front of the manager, which fails on any request other than GET or HEAD
// and on any request of a mutating action's route (a few send a GET), and
// Arcane's own event log must show no event of the sweep's user (Arcane
// writes no access log of its own).
//
// The calls are not recorded in the ledger: they are refusals and previews,
// not coverage of the actions. The scenarios' pass or fail is what counts.

// unpreviewable are the mutating actions safe mode cannot preview in the
// sweep, with the reason: the sweep sends each action's written example
// call, and an action listed here has none, so the call stops at argument
// validation before safe mode answers. None since registry.create got its
// example call.
var unpreviewable = map[string]string{}

// TestModes_ReadOnly: with ARCANE_MCP_READ_ONLY every mutating action is
// withheld: on dynamic and meta the call is refused with the read-only
// reason (meta answers the unknown-tool protocol error for a domain whose
// every action changes state, since its tool is not listed); on individual
// no tool exists, so the call is the unknown-tool protocol error and
// tools/list offers no mutating tool. Reads still run.
func TestModes_ReadOnly(t *testing.T) {
	sweep := newModeSweep(t)
	for _, surface := range surfacecall.Surfaces {
		t.Run(surface, func(tt *testing.T) {
			tt.Cleanup(func() { ledger.testDone(tt) })
			c := sweep.caller(tt, surface, false, true)
			listed := listedTools(tt, c)
			for _, spec := range sweep.mutating {
				res, err := c.Call(sweep.ctx, spec.ID, exampleOf(spec), spec.Destructive)
				if why := readOnlyRefusal(surface, spec, listed, res, err); why != "" {
					tt.Errorf("%s: %s", spec.ID, why)
				}
			}
			if res, err := c.Call(sweep.ctx, "container.list", map[string]any{"limit": 1}, false); err != nil || res.IsError {
				tt.Errorf("a read failed in read-only mode: %v %+v", err, res)
			}
		})
	}
	sweep.noMutatingRequest(t)
}

// readOnlyRefusal says why a read-only answer is not the documented
// refusal, or "".
func readOnlyRefusal(surface string, spec *toolutil.ActionSpec, listed map[string]bool, res *surfacecall.Result, err error) string {
	tool := toolOf(surface, spec)
	if !listed[tool] {
		if err == nil || !strings.Contains(err.Error(), "unknown tool") {
			return fmt.Sprintf("%s is not listed, but the call answered %v %+v instead of the unknown-tool error", tool, err, res)
		}
		return ""
	}
	if surface == "individual" {
		return tool + " is listed in read-only mode"
	}
	want := fmt.Sprintf("action %q is not available: the server runs in read-only mode", spec.ID)
	if err != nil || !res.IsError || !strings.Contains(res.Text, want) {
		return fmt.Sprintf("answered %v %+v, want the read-only refusal", err, res)
	}
	return ""
}

// TestModes_SafeMode: with ARCANE_MCP_SAFE_MODE every mutating action
// answers the preview on every surface, confirmed when destructive: an
// error result without structured content that says NOT EXECUTED and names
// the action. Reads still run.
func TestModes_SafeMode(t *testing.T) {
	sweep := newModeSweep(t)
	for _, surface := range surfacecall.Surfaces {
		t.Run(surface, func(tt *testing.T) {
			tt.Cleanup(func() { ledger.testDone(tt) })
			c := sweep.caller(tt, surface, true, false)
			checkDeclaredOutputSchemas(tt, c)
			previewed := 0
			for _, spec := range sweep.mutating {
				res, err := c.Call(sweep.ctx, spec.ID, exampleOf(spec), spec.Destructive)
				if err != nil {
					tt.Errorf("%s: protocol error: %v", spec.ID, err)
					continue
				}
				isPreview := res.IsError && res.Data == nil && strings.Contains(res.Text, "**NOT EXECUTED.**") && strings.Contains(res.Text, "("+spec.ID+")")
				_, excused := unpreviewable[spec.ID]
				switch {
				case isPreview && !excused:
					previewed++
				case isPreview:
					tt.Errorf("%s previews now: drop it from unpreviewable", spec.ID)
				case excused && res.IsError && strings.Contains(res.Text, "invalid params for "+spec.ID):
				default:
					tt.Errorf("%s: answered %+v, want the safe-mode preview", spec.ID, res)
				}
			}
			if want := len(sweep.mutating) - len(unpreviewable); previewed != want {
				tt.Errorf("%d previews, want %d", previewed, want)
			}
			tt.Logf("%d of %d mutating actions previewed", previewed, len(sweep.mutating))
			if res, err := c.Call(sweep.ctx, "container.list", map[string]any{"limit": 1}, false); err != nil || res.IsError {
				tt.Errorf("a read failed in safe mode: %v %+v", err, res)
			}
		})
	}
	sweep.noMutatingRequest(t)
}

// checkDeclaredOutputSchemas: in safe mode too every tool declares its
// output schema (D59), and the previews are error results beside them; the
// validator's servers (ARCANE_MCP_OUTPUT_SCHEMAS off) declare none, not even
// arcane_find_action.
func checkDeclaredOutputSchemas(t *testing.T, c *surfacecall.Caller) {
	t.Helper()
	with, all := 0, 0
	for tool, err := range c.Session.Tools(context.Background(), nil) {
		if err != nil {
			t.Fatalf("tools/list: %v", err)
		}
		all++
		if tool.OutputSchema != nil {
			with++
		}
	}
	want := all
	if outputs.Validating() {
		want = 0
	}
	if with != want {
		t.Errorf("%d of %d tools declare an output schema, want %d", with, all, want)
	}
}

// modeSweep is one mode test's shared state: the mutating actions, the
// manager behind a counting proxy, and the events Arcane had already
// recorded.
type modeSweep struct {
	ctx      context.Context
	mgr      harness.Manager
	envID    string
	mutating []*toolutil.ActionSpec
	proxy    *countingProxy
	// before are the IDs of Arcane's newest events when the sweep started.
	before map[string]bool
	// routes are the Arcane routes of the mutating actions.
	routes []mutatingRoute
	client *arcane.Client
}

func newModeSweep(t *testing.T) *modeSweep {
	t.Helper()
	t.Cleanup(func() { ledger.testDone(t) })
	mgr, err := estate.Manager(harness.ManagerA)
	if err != nil {
		t.Fatal(err)
	}
	envID, err := mgr.EnvironmentID(harness.RoleLocal)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	t.Cleanup(cancel)
	s := &modeSweep{ctx: ctx, mgr: mgr, envID: envID}
	for _, spec := range catalog.Actions() {
		if spec.Mutating {
			s.mutating = append(s.mutating, spec)
		}
	}
	if s.routes, err = mutatingRoutes(s.mutating); err != nil {
		t.Fatal(err)
	}
	if s.proxy, err = startCountingProxy(mgr.BaseURL); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := s.proxy.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if s.client, err = arcane.New(arcane.Options{BaseURL: mgr.BaseURL, APIKey: mgr.APIKey, Timeout: time.Minute, UserAgent: "arcane-mcp-e2e-modes"}); err != nil {
		t.Fatal(err)
	}
	events, err := s.events()
	if err != nil {
		t.Fatal(err)
	}
	s.before = map[string]bool{}
	for _, e := range events {
		s.before[e.ID] = true
	}
	return s
}

// caller connects to a server on surface in safe or read-only mode that
// reaches Arcane through the proxy, with the API key only: no session
// login, so every request it sends is one an action or the version probe
// asked for.
func (s *modeSweep) caller(t *testing.T, surface string, safe, readOnly bool) *surfacecall.Caller {
	t.Helper()
	// As every scenario's server: output schemas off while the validator
	// runs (newT).
	policy := toolutil.Policy{SafeMode: safe, NoOutputSchemas: outputs.Validating()}
	if launcher != nil {
		cfg := harness.ServerConfig{
			ArcaneURL: s.proxy.URL, APIKey: s.mgr.APIKey, EnvironmentID: s.envID, Surface: surface,
			SafeMode: safe, ReadOnly: readOnly, MaxDownloadBytes: 8 << 20, Timeout: 120 * time.Second,
		}
		if policy.NoOutputSchemas {
			cfg.Extra = map[string]string{"ARCANE_MCP_OUTPUT_SCHEMAS": "off"}
		}
		return remoteCaller(s.ctx, t, cfg).Caller
	}
	client, err := arcane.New(arcane.Options{BaseURL: s.proxy.URL, APIKey: s.mgr.APIKey, Timeout: 120 * time.Second, UserAgent: "arcane-mcp-e2e"})
	if err != nil {
		t.Fatal(err)
	}
	cat := catalog
	if readOnly {
		specs, specsErr := tools.AllSpecs()
		if specsErr != nil {
			t.Fatal(specsErr)
		}
		if cat, err = actioncatalog.Build(specs, actioncatalog.Options{ReadOnly: true}); err != nil {
			t.Fatal(err)
		}
	}
	deps := &toolutil.Deps{Client: client, EnvironmentID: s.envID, MaxDownloadBytes: 8 << 20}
	c, err := surfacecall.Connect(s.ctx, surface, cat, deps, policy)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

// noMutatingRequest fails t when a request other than GET or HEAD, or a
// request of a mutating action's route, reached Arcane through the proxy,
// or Arcane's event log gained an event of the sweep's user since the sweep
// started (its API key acts as the estate's administrator, and Arcane
// writes the requesting user into the events a request causes, as an image
// pull showed; the events of Arcane's own jobs name System).
func (s *modeSweep) noMutatingRequest(t *testing.T) {
	t.Helper()
	reads, writes := s.proxy.Requests()
	for _, w := range writes {
		t.Errorf("a mutating request reached Arcane: %s", w)
	}
	for _, r := range s.proxy.All() {
		if ids := matchingActions(s.routes, r); len(ids) > 0 {
			t.Errorf("a request of a mutating action reached Arcane: %s (%s)", r, strings.Join(ids, ", "))
		}
	}
	t.Logf("Arcane received %d read request(s) and %d other(s) from the sweep's servers", reads, len(writes))
	events, err := s.events()
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range events {
		if !s.before[e.ID] && strings.EqualFold(e.Username, s.mgr.Username) {
			t.Errorf("Arcane recorded an event of %s during the sweep: %s %q at %s", e.Username, e.Type, e.Title, e.Timestamp.Format(time.RFC3339))
		}
	}
}

// mutatingRoute is the Arcane route a mutating action sends: its method and
// its path as a pattern.
type mutatingRoute struct {
	id     string
	method string
	path   *regexp.Regexp
}

// mutatingRoutes is the route of each mutating action, from the catalog
// (ActionSpec.Method and Path, which a handler's action declares too:
// container.exec's WebSocket terminal), so the list follows the catalog. A
// few mutating actions send a GET (the image update checks store their
// result, the terminal is a WebSocket upgrade), which the method alone does
// not tell from a read. An action without a route is refused: the sweep
// could not see it reach Arcane.
func mutatingRoutes(specs []*toolutil.ActionSpec) ([]mutatingRoute, error) {
	param := regexp.MustCompile(`\\\{[^/]+?\\\}`)
	out := make([]mutatingRoute, 0, len(specs))
	for _, spec := range specs {
		if spec.Method == "" || spec.Path == "" {
			return nil, fmt.Errorf("%s declares no Arcane route (Method, Path)", spec.ID)
		}
		pattern := "^/api" + param.ReplaceAllString(regexp.QuoteMeta(spec.Path), "[^/]+") + "$"
		out = append(out, mutatingRoute{id: spec.ID, method: spec.Method, path: regexp.MustCompile(pattern)})
	}
	return out, nil
}

// matchingActions lists the mutating actions whose route request, "METHOD
// /path", is.
func matchingActions(routes []mutatingRoute, request string) []string {
	method, path, _ := strings.Cut(request, " ")
	var ids []string
	for _, r := range routes {
		if r.method == method && r.path.MatchString(path) {
			ids = append(ids, r.id)
		}
	}
	return ids
}

// arcaneEvent is the part of an Arcane event the sweep reads.
type arcaneEvent struct {
	ID        string    `json:"id"`
	Type      string    `json:"type"`
	Title     string    `json:"title"`
	Username  string    `json:"username"`
	Timestamp time.Time `json:"timestamp"`
}

// events reads Arcane's newest events, straight from the manager.
func (s *modeSweep) events() ([]arcaneEvent, error) {
	var page struct {
		Data []arcaneEvent `json:"data"`
	}
	q := url.Values{"sort": {"timestamp"}, "order": {"desc"}, "limit": {"200"}}
	if err := s.client.JSON(s.ctx, arcane.Request{Method: http.MethodGet, Path: "/events", Query: q}, &page); err != nil {
		return nil, fmt.Errorf("event.list: %w", err)
	}
	return page.Data, nil
}

// exampleOf is a copy of the action's example call ({} when it has none):
// a preview takes no real IDs, only arguments that pass validation.
func exampleOf(spec *toolutil.ActionSpec) map[string]any {
	if spec.Example == nil {
		return map[string]any{}
	}
	return maps.Clone(spec.Example)
}

// toolOf is the tool a call of spec reaches on surface.
func toolOf(surface string, spec *toolutil.ActionSpec) string {
	switch surface {
	case "meta":
		return actioncatalog.MetaToolName(spec.Domain)
	case "individual":
		return actioncatalog.IndividualToolName(spec.ID)
	}
	return "arcane_execute_action"
}

// listedTools is the set of tools c's server lists.
func listedTools(t *testing.T, c *surfacecall.Caller) map[string]bool {
	t.Helper()
	out := map[string]bool{}
	for tool, err := range c.Session.Tools(context.Background(), nil) {
		if err != nil {
			t.Fatalf("tools/list: %v", err)
		}
		out[tool.Name] = true
	}
	return out
}

// countingProxy is a reverse proxy in front of a manager that remembers the
// method and path of every request it passes on.
type countingProxy struct {
	URL  string
	srv  *http.Server
	done chan struct{}
	mu   sync.Mutex
	seen []string
}

func startCountingProxy(target string) (*countingProxy, error) {
	u, err := url.Parse(target)
	if err != nil {
		return nil, fmt.Errorf("counting proxy target: %w", err)
	}
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("counting proxy: %w", err)
	}
	p := &countingProxy{URL: "http://" + ln.Addr().String(), done: make(chan struct{})}
	rp := &httputil.ReverseProxy{Rewrite: func(pr *httputil.ProxyRequest) { pr.SetURL(u) }, FlushInterval: -1}
	p.srv = &http.Server{ReadHeaderTimeout: 30 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.mu.Lock()
		p.seen = append(p.seen, r.Method+" "+r.URL.Path)
		p.mu.Unlock()
		rp.ServeHTTP(w, r)
	})}
	go func() {
		defer close(p.done)
		_ = p.srv.Serve(ln)
	}()
	return p, nil
}

// Requests counts the GET and HEAD requests passed on and lists the
// others, sorted.
func (p *countingProxy) Requests() (reads int, others []string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, r := range p.seen {
		if strings.HasPrefix(r, http.MethodGet+" ") || strings.HasPrefix(r, http.MethodHead+" ") {
			reads++
			continue
		}
		others = append(others, r)
	}
	slices.Sort(others)
	return reads, others
}

// All lists every request passed on, "METHOD /path", in order.
func (p *countingProxy) All() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.seen)
}

// Close stops the proxy.
func (p *countingProxy) Close() error {
	err := p.srv.Close()
	<-p.done
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("counting proxy: %w", err)
	}
	return nil
}
