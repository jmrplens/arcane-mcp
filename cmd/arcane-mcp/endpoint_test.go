// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/config"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
	"github.com/jmrplens/arcane-mcp/v3/internal/wiring"
)

// clientArcane is one client's own Arcane in endpoint mode: it knows one
// key, reports a version, and records every request (path and key).
type clientArcane struct {
	srv     *httptest.Server
	key     string
	version string

	mu   sync.Mutex
	seen []string
}

func newClientArcane(t *testing.T, key, version string) *clientArcane {
	t.Helper()
	f := &clientArcane{key: key, version: version}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got := r.Header.Get("X-API-Key")
		f.mu.Lock()
		f.seen = append(f.seen, r.URL.Path+" "+got)
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/version":
			_, _ = fmt.Fprintf(w, `{"currentVersion":%q}`, f.version)
		case got != f.key:
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"title":"Unauthorized","status":401}`)
		case r.URL.Path == "/api/auth/me":
			_, _ = io.WriteString(w, `{"success":true,"data":{"id":"u1"}}`)
		default:
			_, _ = io.WriteString(w, `{"success":true,"data":[{"id":"c1"}]}`)
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *clientArcane) requests() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.seen...)
}

// endpointConfig is endpoint mode as Load leaves it, with networks.
func endpointConfig(networks ...string) *config.Config {
	return &config.Config{
		EnvironmentID: "0", Timeout: 5 * time.Second, HTTPMaxAPIKeys: 10,
		HTTPAuth: config.HTTPAuthAPIKey, HTTPAuthCacheTTL: time.Minute, HTTPAuthMaxFailures: 5, HTTPAuthFailureWindow: time.Minute,
		HTTPEndpoint: true, HTTPArcaneNetworks: networks,
	}
}

// endpointServer serves cfg with the whole catalog (D49 needs an action
// with a Since).
func endpointServer(t *testing.T, cfg *config.Config) *httptest.Server {
	t.Helper()
	cat, err := wiring.BuildCatalog(wiring.Options{})
	if err != nil {
		t.Fatal(err)
	}
	handler, release, err := httpHandler(cfg, cat, wiring.Options{}, make(chan struct{}))
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(handler)
	t.Cleanup(func() { release(); srv.Close() })
	return srv
}

// execute runs action on cs and returns its text.
func execute(t *testing.T, cs *mcp.ClientSession, action string) (string, bool) {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "arcane_execute_action", Arguments: map[string]any{"action": action},
	})
	if err != nil {
		t.Fatalf("%s: %v", action, err)
	}
	var b strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	return b.String(), res.IsError
}

// TestEndpoint_TwoClientsTwoArcanes_NothingCrosses: two clients, each with
// its own Arcane and key, through one endpoint: each key is checked and
// used only on its own Arcane, a key is refused on the other's Arcane, a
// session belongs to its URL and key, the audit names each client's Arcane
// by scheme and host only and each key by its keyed fingerprint, and each
// Arcane's version decides D49's check for its own client alone.
func TestEndpoint_TwoClientsTwoArcanes_NothingCrosses(t *testing.T) {
	a := newClientArcane(t, "arc_alice_0001", "v3.0.0")
	b := newClientArcane(t, "arc_bob_000002", "v3.0.1")
	var logs syncBuffer
	setLogger(t, &logs)
	srv := endpointServer(t, endpointConfig("loopback"))
	alice := http.Header{wiring.InstanceHeader: {a.srv.URL + "/api/"}, wiring.CallerHeader: {a.key}}
	bob := http.Header{wiring.InstanceHeader: {b.srv.URL}, "Authorization": {"Bearer " + b.key}}

	ca, err := connectHTTP(t, srv.URL, alice)
	if err != nil {
		t.Fatalf("alice: %v", err)
	}
	cb, err := connectHTTP(t, srv.URL, bob)
	if err != nil {
		t.Fatalf("bob: %v", err)
	}
	if text, isErr := execute(t, ca, "container.list"); isErr {
		t.Fatalf("alice's call: %s", text)
	}
	if text, isErr := execute(t, cb, "container.list"); isErr {
		t.Fatalf("bob's call: %s", text)
	}
	// D49 per client: alice's Arcane is older than podman.info, bob's is not.
	if text, isErr := execute(t, ca, "podman.info"); !isErr || !strings.Contains(text, "exists since Arcane v3.0.1") || !strings.Contains(text, "runs v3.0.0") {
		t.Errorf("alice's podman.info: %v %s", isErr, text)
	}
	if text, isErr := execute(t, cb, "podman.info"); isErr {
		t.Errorf("bob's podman.info: %s", text)
	}
	// A key on the other's Arcane is refused, and never reaches the wrong one.
	crossed := http.Header{wiring.InstanceHeader: {b.srv.URL}, wiring.CallerHeader: {a.key}}
	if _, err = connectHTTP(t, srv.URL, crossed); err == nil {
		t.Fatal("alice's key connected on bob's Arcane")
	}
	for _, r := range a.requests() {
		if strings.HasSuffix(r, " "+b.key) {
			t.Errorf("alice's Arcane saw bob's key: %q", r)
		}
	}
	for _, r := range b.requests() {
		if strings.HasSuffix(r, " "+a.key) && r != "/api/auth/me "+a.key {
			t.Errorf("bob's Arcane served alice's key: %q", r)
		}
	}
	out := logs.String()
	for _, want := range []string{"instance=" + a.srv.URL, "instance=" + b.srv.URL, "key=" + toolutil.KeyFingerprint(a.key), "key=" + toolutil.KeyFingerprint(b.key)} {
		if !strings.Contains(out, want) {
			t.Errorf("no audit record with %s", want)
		}
	}
	if strings.Contains(out, a.key) || strings.Contains(out, b.key) || strings.Contains(out, "/api/ ") {
		t.Errorf("the log carries a key or a client's path:\n%s", out)
	}
}

// TestEndpoint_SessionBoundToURLAndKey: a session one client opened is
// refused with another URL or another key, over the raw transport.
func TestEndpoint_SessionBoundToURLAndKey(t *testing.T) {
	a := newClientArcane(t, "arc_alice_0001", "v2.17.3")
	b := newClientArcane(t, "arc_alice_0001", "v2.17.3")
	srv := endpointServer(t, endpointConfig("loopback"))
	post := func(h http.Header, body string) (int, http.Header) {
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, srv.URL+"/mcp", strings.NewReader(body))
		req.Header = h.Clone()
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		return resp.StatusCode, resp.Header
	}
	onA := http.Header{wiring.InstanceHeader: {a.srv.URL}, wiring.CallerHeader: {"arc_alice_0001"}}
	status, header := post(onA, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"t"}}}`)
	sid := header.Get("Mcp-Session-Id")
	if status != http.StatusOK || sid == "" {
		t.Fatalf("initialize: %d", status)
	}
	onB := http.Header{wiring.InstanceHeader: {b.srv.URL}, wiring.CallerHeader: {"arc_alice_0001"}, "Mcp-Session-Id": {sid}}
	if status, _ = post(onB, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`); status != http.StatusForbidden {
		t.Fatalf("the session on another Arcane URL: %d", status)
	}
}

// TestEndpoint_DefaultNetworks_RefuseALoopbackArcane: with the default
// list (public), a client's Arcane on loopback is refused, spelled as an
// address at the gate and as a name at the dial, and never reached.
func TestEndpoint_DefaultNetworks_RefuseALoopbackArcane(t *testing.T) {
	a := newClientArcane(t, "arc_alice_0001", "v2.17.3")
	srv := endpointServer(t, endpointConfig())
	port := a.srv.URL[strings.LastIndex(a.srv.URL, ":")+1:]
	for _, url := range []string{a.srv.URL, "http://localhost:" + port} {
		if _, err := connectHTTP(t, srv.URL, http.Header{wiring.InstanceHeader: {url}, wiring.CallerHeader: {a.key}}); err == nil {
			t.Fatalf("%s: connected to a loopback Arcane under public", url)
		}
	}
	if got := a.requests(); len(got) != 0 {
		t.Fatalf("the loopback Arcane was reached: %q", got)
	}
}

// TestEndpoint_ReadyzReachesNothing: /readyz has no instance to check and
// never asks a client's Arcane, also after clients used the endpoint.
func TestEndpoint_ReadyzReachesNothing(t *testing.T) {
	a := newClientArcane(t, "arc_alice_0001", "v2.17.3")
	srv := endpointServer(t, endpointConfig("loopback"))
	if _, err := connectHTTP(t, srv.URL, http.Header{wiring.InstanceHeader: {a.srv.URL}, wiring.CallerHeader: {a.key}}); err != nil {
		t.Fatal(err)
	}
	before := len(a.requests())
	for _, path := range []string{"/readyz", "/readyz?format=json"} {
		resp, err := http.Get(srv.URL + path) //nolint:noctx // a test of the probe
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK || (!strings.HasPrefix(string(body), "ready") && !strings.Contains(string(body), `"instances":[]`)) {
			t.Fatalf("%s: %d %q", path, resp.StatusCode, body)
		}
	}
	if len(a.requests()) != before {
		t.Fatalf("/readyz reached a client's Arcane: %q", a.requests()[before:])
	}
}

// TestEndpointReadiness_Draining: 503 while the server drains, in both forms.
func TestEndpointReadiness_Draining(t *testing.T) {
	stopping := make(chan struct{})
	close(stopping)
	rd := endpointReadiness{stopping: stopping}
	for _, path := range []string{"/readyz", "/readyz?format=json"} {
		w := httptest.NewRecorder()
		rd.ServeHTTP(w, httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, http.NoBody))
		if w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "shutting down") {
			t.Fatalf("%s: %d %q", path, w.Code, w.Body.String())
		}
	}
	if rd.versionWatches() != nil {
		t.Fatal("endpoint readiness has version watches")
	}
}

// TestClientWatches_BoundedAndShared: one watch per URL and pinned
// address, shared, at most max kept, the least recently used dropped first,
// read through the guard at the pinned address.
func TestClientWatches_BoundedAndShared(t *testing.T) {
	p, err := arcane.ParseNetworks([]string{"public"})
	if err != nil {
		t.Fatal(err)
	}
	pub := netip.MustParseAddr("93.184.216.34")
	cw := newClientWatches(2, p)
	clock := time.Unix(1_700_000_000, 0)
	cw.now = func() time.Time { clock = clock.Add(time.Second); return clock }
	a := cw.get("https://a.example.com", pub)
	if cw.get("https://a.example.com", pub) != a || !a.quiet || a.name != "https://a.example.com" {
		t.Fatal("a URL's watch is not shared, or not quiet")
	}
	if cw.get("https://a.example.com", netip.MustParseAddr("93.184.216.35")) == a {
		t.Fatal("a URL pinned at another address shares the watch")
	}
	cw.get("https://a.example.com", pub) // a is now the most recent
	cw.get("https://c.example.com", pub)
	if cw.len() != 2 {
		t.Fatalf("%d watches, want 2", cw.len())
	}
	if cw.get("https://a.example.com", pub) != a {
		t.Fatal("the most recently used watch was dropped")
	}
	// A watch never reaches a refused address: the read fails, the version
	// stays unknown.
	local := newClientArcane(t, "k", "v2.17.3")
	if v := cw.get(local.srv.URL, netip.MustParseAddr("127.0.0.1")).ArcaneVersion(context.Background(), 0); v.Known() || len(local.requests()) != 0 {
		t.Fatalf("a loopback Arcane was read under public: %v", v)
	}
	if newClientWatches(0, p).max != 1 {
		t.Fatal("a watch map of size 0")
	}
}

// TestPinStore: a pin lasts the TTL, is per URL and key, and the store is
// bounded.
func TestPinStore(t *testing.T) {
	ps := newPinStore(time.Minute)
	now := time.Unix(1_700_000_000, 0)
	ps.now = func() time.Time { return now }
	a := netip.MustParseAddr("192.0.2.1")
	ps.put("https://a.example.com", "k", a)
	if got, ok := ps.get("https://a.example.com", "k"); !ok || got != a {
		t.Fatal("a pin was not kept")
	}
	if _, ok := ps.get("https://a.example.com", "other"); ok {
		t.Fatal("a pin served another key")
	}
	if _, ok := ps.get("https://b.example.com", "k"); ok {
		t.Fatal("a pin served another URL")
	}
	now = now.Add(time.Minute)
	if _, ok := ps.get("https://a.example.com", "k"); ok {
		t.Fatal("a pin outlived its TTL")
	}
	for i := range maxPins + 1 {
		ps.put("https://a.example.com", strconv.Itoa(i), a)
	}
	if len(ps.pins) > maxPins {
		t.Fatalf("%d pins kept", len(ps.pins))
	}
	now = now.Add(time.Hour)
	ps.put("https://a.example.com", "fresh", a)
	if len(ps.pins) != 1 {
		t.Fatalf("expired pins were not dropped to make room: %d", len(ps.pins))
	}
}

// TestEndpoint_TokenModeWithoutToken_ChecksClientKeys: the configured
// instance's own key passes unchecked, a client's other key is checked
// with /api/auth/me first and refused when Arcane refuses it.
func TestEndpoint_TokenModeWithoutToken_ChecksClientKeys(t *testing.T) {
	f := newKeyedArcane(t, "arc_alice", "op-key")
	cfg := &config.Config{
		ArcaneURL: f.srv.URL, APIKey: "op-key", EnvironmentID: "0", Timeout: 5 * time.Second,
		HTTPAuth: config.HTTPAuthToken, HTTPAuthCacheTTL: time.Minute, HTTPAuthMaxFailures: 5, HTTPAuthFailureWindow: time.Minute,
	}
	srv := httpServer(t, cfg, wiring.Options{})
	if _, err := connectHTTP(t, srv.URL, http.Header{}); err != nil {
		t.Fatalf("the configured key: %v", err)
	}
	if _, err := connectHTTP(t, srv.URL, http.Header{wiring.CallerHeader: {"arc_alice"}}); err != nil {
		t.Fatalf("a valid client key: %v", err)
	}
	if _, err := connectHTTP(t, srv.URL, http.Header{wiring.CallerHeader: {"arc_invented"}}); err == nil {
		t.Fatal("an invented key built a server")
	}
	var me, invented int
	for _, r := range f.requests() {
		switch r {
		case "/api/auth/me arc_alice":
			me++
		case "/api/auth/me op-key":
			t.Error("the configured key was checked")
		}
		if strings.HasSuffix(r, " arc_invented") && !strings.HasPrefix(r, "/api/auth/me ") {
			invented++
		}
	}
	if me != 1 || invented != 0 {
		t.Fatalf("checks of alice %d, requests with the invented key beyond the check %d: %q", me, invented, f.requests())
	}
	if !checksKeys(cfg, config.Instance{APIKey: "op-key"}, "arc_alice") || checksKeys(cfg, config.Instance{APIKey: "op-key"}, "op-key") {
		t.Error("checksKeys in open token mode")
	}
	cfg.HTTPToken = strings.Repeat("t", 32)
	if checksKeys(cfg, config.Instance{}, "arc_alice") {
		t.Error("checksKeys with a token")
	}
}

// TestEndpoint_CardAndStartupLine: the card asks for both headers, and the
// startup line says what clients send and which networks are reached.
func TestEndpoint_CardAndStartupLine(t *testing.T) {
	srv := endpointServer(t, endpointConfig("private", "loopback"))
	resp, err := http.Get(srv.URL + wiring.ServerCardPath) //nolint:noctx // a test of the card
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	for _, want := range []string{`"name": "X-Arcane-URL"`, `"name": "X-Arcane-API-Key"`} {
		if !strings.Contains(string(body), want) {
			t.Errorf("the card lacks %s: %s", want, body)
		}
	}
	var logs syncBuffer
	setLogger(t, &logs)
	logEndpointMode(endpointConfig("private", "loopback"))
	logEndpointMode(&config.Config{})
	logEndpointMode(endpointConfig("nonsense")) // Load refuses it: the line falls back to the default
	if out := logs.String(); strings.Count(out, "endpoint mode") != 2 || !strings.Contains(out, "arcaneNetworks=private,loopback") || !strings.Contains(out, "arcaneNetworks=public") || !strings.Contains(out, "X-Arcane-URL") || strings.Count(out, "level=WARN") != 2 || !strings.Contains(out, "open endpoint") || !strings.Contains(out, "set ARCANE_URL") {
		t.Errorf("startup line: %s", out)
	}
	if configDigest(endpointConfig("private")) == configDigest(endpointConfig("public")) {
		t.Error("the digest ignores the network list")
	}
	if _, err = newEndpointParts(endpointConfig("nonsense"), nil); err == nil {
		t.Error("a bad network list built the handler")
	}
}

// TestCredentialSource_Endpoint: a 401 hint in endpoint mode names the
// client's key sent with its URL.
func TestCredentialSource_Endpoint(t *testing.T) {
	if got := credentialSource(endpointConfig(), config.Instance{}, "arc_x", true); got != toolutil.CredentialClientEndpoint {
		t.Fatalf("credentialSource = %q", got)
	}
}

// TestEndpoint_ANameThatRebindsAfterTheCheck: a client whose URL's name
// answered the key check at one address keeps its server on that address
// when the name moves to another one: its calls
// and its version reads still reach the Arcane that was checked, never the
// new address, and nothing is built against an address that was not.
func TestEndpoint_ANameThatRebindsAfterTheCheck(t *testing.T) {
	a := newClientArcane(t, "arc_alice_0001", "v3.0.0")
	var mu sync.Mutex
	current := netip.MustParseAddr("127.0.0.1")
	asked := 0
	endpointResolver = func(_ context.Context, host string) ([]netip.Addr, error) {
		mu.Lock()
		defer mu.Unlock()
		if host != "arcane.test" {
			return nil, fmt.Errorf("no such host %s", host)
		}
		asked++
		return []netip.Addr{current}, nil
	}
	t.Cleanup(func() { endpointResolver = nil })
	srv := endpointServer(t, endpointConfig("loopback"))
	port := a.srv.URL[strings.LastIndex(a.srv.URL, ":")+1:]
	header := http.Header{wiring.InstanceHeader: {"http://arcane.test:" + port}, wiring.CallerHeader: {a.key}}
	cs, err := connectHTTP(t, srv.URL, header)
	if err != nil {
		t.Fatal(err)
	}
	if text, isErr := execute(t, cs, "container.list"); isErr {
		t.Fatalf("before the move: %s", text)
	}
	// Every connection the fake takes is closed after its answer, so each
	// later request dials again.
	a.srv.Config.SetKeepAlivesEnabled(false)
	mu.Lock()
	current = netip.MustParseAddr("127.0.0.2")
	before := asked
	mu.Unlock()
	before2 := len(a.requests())
	if text, isErr := execute(t, cs, "container.list"); isErr {
		t.Fatalf("after the move, the server followed the name: %s", text)
	}
	// D49's version read goes to the pinned address too: podman.info is
	// newer than the checked Arcane's v3.0.0.
	if text, isErr := execute(t, cs, "podman.info"); !isErr || !strings.Contains(text, "runs v3.0.0") {
		t.Fatalf("the version read did not reach the checked Arcane: %s", text)
	}
	if len(a.requests()) <= before2 {
		t.Fatal("the checked Arcane saw nothing after the move")
	}
	mu.Lock()
	defer mu.Unlock()
	if asked != before {
		t.Errorf("the name was resolved %d more times after the check", asked-before)
	}
}

// TestEndpointParts_PinnedRefusesWithoutAPin: a server is built only
// against a pinned address; without one the build is refused (the gate
// checks the key again on the retry, AuthOptions.Pinned), and hasPin is
// what the gate asks.
func TestEndpointParts_PinnedRefusesWithoutAPin(t *testing.T) {
	ep, err := newEndpointParts(endpointConfig("loopback"), nil)
	if err != nil {
		t.Fatal(err)
	}
	pinned := netip.MustParseAddr("127.0.0.1")
	if _, perr := ep.pinned("http://a.test", "k"); perr == nil {
		t.Fatal("a server was built with no pinned address")
	}
	has := ep.hasPin()
	if has("http://a.test", "k") {
		t.Fatal("hasPin without a pin")
	}
	ep.pins.put("http://a.test", "k", pinned)
	if addr, perr := ep.pinned("http://a.test", "k"); perr != nil || addr != pinned {
		t.Fatalf("pinned = %v, %v", addr, perr)
	}
	if !has("http://a.test", "k") || has("http://a.test", "other") {
		t.Fatal("hasPin does not follow the pins")
	}
	if (endpointParts{}).hasPin() != nil {
		t.Fatal("hasPin outside endpoint mode")
	}
	if ep.pins.ttl != endpointConfig().HTTPAuthCacheTTL+endpointCheckTimeout {
		t.Errorf("pin TTL %s, want the cache TTL plus a check's length", ep.pins.ttl)
	}
}

// TestWarnSharedClientAddress: endpoint mode on loopback or a unix socket
// without trusted proxies warns that every client shares one address; a
// routable listener, trusted proxies, or another mode say nothing.
func TestWarnSharedClientAddress(t *testing.T) {
	loopback := &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 8080}
	for _, tc := range []struct {
		name string
		cfg  *config.Config
		addr net.Addr
		warn bool
	}{
		{"loopback", endpointConfig(), loopback, true},
		{"IPv6 loopback", endpointConfig(), &net.TCPAddr{IP: net.IPv6loopback, Port: 8080}, true},
		{"unix socket", endpointConfig(), &net.UnixAddr{Name: "/run/arcane-mcp.sock", Net: "unix"}, true},
		{"routable", endpointConfig(), &net.TCPAddr{IP: net.IPv4(192, 0, 2, 1), Port: 8080}, false},
		{"wildcard", endpointConfig(), &net.TCPAddr{IP: net.IPv4zero, Port: 8080}, false},
		{"trusted proxies", func() *config.Config { c := endpointConfig(); c.HTTPTrustedProxies = []string{"127.0.0.1"}; return c }(), loopback, false},
		{"not endpoint mode", &config.Config{}, loopback, false},
		{"another address type", endpointConfig(), &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var logs syncBuffer
			setLogger(t, &logs)
			warnSharedClientAddress(tc.cfg, tc.addr)
			if got := strings.Contains(logs.String(), "level=WARN") && strings.Contains(logs.String(), "ARCANE_MCP_HTTP_TRUSTED_PROXIES"); got != tc.warn {
				t.Errorf("warned %v, want %v:\n%s", got, tc.warn, logs.String())
			}
		})
	}
}
