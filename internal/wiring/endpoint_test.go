// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package wiring

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
)

// Endpoint mode (D56): no configured instance, each request names its own
// Arcane in X-Arcane-URL and brings its key, checked against that Arcane.

const (
	urlA = "https://a.example.com"
	urlB = "https://b.example.com/arcane"
)

// endpointPolicy refuses what "public" refuses at the gate.
func endpointPolicy(t *testing.T) *arcane.DestinationPolicy {
	t.Helper()
	p, err := arcane.ParseNetworks([]string{"public"})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// endpointVerifier accepts "<canonical URL>/<key>" pairs in valid, answers
// an Arcane that cannot be reached for down, and a refused destination for
// refused URLs.
func endpointVerifier(valid ...string) (v *fakeVerifier, verify func(ctx context.Context, instance, key string) error, refused map[string]bool) {
	v = newFakeVerifier(valid...)
	refused = map[string]bool{}
	return v, func(ctx context.Context, instance, key string) error {
		if refused[instance] {
			v.mu.Lock()
			v.calls[instance+"/"+key]++
			v.mu.Unlock()
			return fmt.Errorf("dial tcp 10.0.0.5:443: %w", arcane.ErrDestinationRefused)
		}
		return v.verify(ctx, instance, key)
	}, refused
}

// newEndpointGate is a gate of endpoint mode in front of a real handler's
// instance resolution.
func newEndpointGate(t *testing.T, verify func(context.Context, string, string) error) *AuthGate {
	t.Helper()
	h := NewHTTPHandler(HTTPOptions{Endpoint: true, CheckURLHost: endpointPolicy(t).CheckHost, NewInstanceServer: (&instanceBackend{}).build})
	t.Cleanup(h.Close)
	g, _ := newTestGate(t, AuthOptions{Mode: AuthModeAPIKey, Endpoint: true, Verify: verify, Instance: h.ResolveInstance, CacheTTL: time.Minute, MaxFailures: 3, FailureWindow: time.Minute})
	return g
}

// TestAuthGate_Endpoint_WhereTheKeyTravels: the key comes from
// X-Arcane-API-Key or the Bearer (the same if both), is checked against the
// canonical URL the request names, and runs as itself; the refusals of a
// missing or unusable URL and of a missing key are not counted, and nothing
// reads the body.
func TestAuthGate_Endpoint_WhereTheKeyTravels(t *testing.T) {
	v, verify, _ := endpointVerifier(urlA + "/arc_alice")
	g := newEndpointGate(t, verify)
	for _, h := range []map[string]string{
		{InstanceHeader: urlA, APIKeyHeader: "arc_alice"},
		{InstanceHeader: "HTTPS://A.example.com:443/api/", "Authorization": "Bearer arc_alice"},
		{InstanceHeader: urlA + "/", "Authorization": "bearer arc_alice", APIKeyHeader: "arc_alice"},
	} {
		if w := call(t, g, gateAddr, h); w.Code != http.StatusOK || w.Body.String() != "arc_alice" {
			t.Fatalf("%v: %d %q", h, w.Code, w.Body.String())
		}
	}
	if n := v.callsOf(urlA + "/arc_alice"); n != 1 {
		t.Fatalf("checked %d times, want once for every spelling of one URL", n)
	}
	for _, tc := range []struct {
		h      map[string]string
		status int
		has    string
	}{
		{map[string]string{InstanceHeader: urlA}, http.StatusUnauthorized, "send your Arcane API key in the X-Arcane-API-Key header"},
		{map[string]string{APIKeyHeader: "arc_alice"}, http.StatusBadRequest, "send its base URL in the X-Arcane-URL header"},
		{map[string]string{InstanceHeader: "ftp://a.example.com", APIKeyHeader: "arc_alice"}, http.StatusBadRequest, "must be the http or https base URL"},
		{map[string]string{InstanceHeader: "https://u:p@a.example.com", APIKeyHeader: "arc_alice"}, http.StatusBadRequest, "without credentials"},
		{map[string]string{InstanceHeader: urlA, APIKeyHeader: "arc_alice", "Authorization": "Bearer arc_bob"}, http.StatusBadRequest, "carry different keys"},
	} {
		w := call(t, g, "192.0.2.99:1", tc.h)
		checkRefusal(t, w, tc.status, "", "")
		if !strings.Contains(w.Body.String(), tc.has) || strings.Contains(w.Body.String(), "u:p@") {
			t.Errorf("%v: %q, want %q", tc.h, w.Body.String(), tc.has)
		}
	}
	// The one check of alice's key was charged when it started (endpoint
	// mode charges every check); the refusals above charged nothing.
	if g.budget.size() != 1 {
		t.Fatalf("budget entries %d, want the one address whose key was checked", g.budget.size())
	}
}

// TestAuthGate_Endpoint_EveryNonAcceptanceIsCounted: a key Arcane refuses
// (401), a URL spelled as an address the policy refuses (403 before any
// check), one that resolves to such an address (403) and an Arcane that
// cannot be asked (503) all cost the client address; past the budget it is
// refused before anything is asked.
func TestAuthGate_Endpoint_EveryNonAcceptanceIsCounted(t *testing.T) {
	v, verify, refused := endpointVerifier()
	refused["https://internal.example.com"] = true
	v.down[urlB+"/arc_alice"] = true
	g := newEndpointGate(t, verify)
	key := func(url string) map[string]string {
		return map[string]string{InstanceHeader: url, APIKeyHeader: "arc_alice"}
	}
	checkRefusal(t, call(t, g, gateAddr, key(urlA)), http.StatusUnauthorized, "WWW-Authenticate", `Bearer error="invalid_token"`)
	w := call(t, g, gateAddr, key("http://10.0.0.5:3552"))
	checkRefusal(t, w, http.StatusForbidden, "", "")
	if v.callsOf("http://10.0.0.5:3552/arc_alice") != 0 || strings.Contains(w.Body.String(), "10.0.0.5") {
		t.Fatalf("a literal private address was checked, or echoed: %q", w.Body.String())
	}
	checkRefusal(t, call(t, g, "192.0.2.7:1", key("https://internal.example.com")), http.StatusForbidden, "", "")
	checkRefusal(t, call(t, g, "192.0.2.7:1", key(urlB)), http.StatusServiceUnavailable, "Retry-After", retryAfterSeconds)
	if g.budget.size() != 2 {
		t.Fatalf("budget entries %d, want the two client addresses", g.budget.size())
	}
	// gateAddr has spent two of three; the third refusal blocks it.
	checkRefusal(t, call(t, g, gateAddr, key("http://[::1]:3552")), http.StatusForbidden, "", "")
	checkRefusal(t, call(t, g, gateAddr, key(urlA)), http.StatusTooManyRequests, "", "")
	if n := v.callsOf(urlA + "/arc_alice"); n != 1 {
		t.Fatalf("a blocked address reached Arcane: %d checks", n)
	}
}

// TestHTTPHandler_Endpoint_PerURLAndKey: behind the gate, the same key on
// two URLs is two servers and two sessions, a session opened on one is
// refused on the other, and the server is named by the canonical URL.
func TestHTTPHandler_Endpoint_PerURLAndKey(t *testing.T) {
	ib := &instanceBackend{}
	h := NewHTTPHandler(HTTPOptions{Endpoint: true, CheckURLHost: endpointPolicy(t).CheckHost, NewInstanceServer: ib.build})
	_, verify, _ := endpointVerifier(urlA+"/arc_alice", urlB+"/arc_alice", urlA+"/arc_bob")
	g, err := NewAuthGate(AuthOptions{Mode: AuthModeAPIKey, Endpoint: true, Verify: verify, Instance: h.ResolveInstance, CacheTTL: time.Minute}, h)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(g)
	t.Cleanup(func() { h.Close(); srv.Close() })
	on := func(url, key string) map[string]string {
		return map[string]string{InstanceHeader: url, APIKeyHeader: key}
	}
	sidA := open(t, srv.URL, on(urlA, "arc_alice"))
	sidB := open(t, srv.URL, on("https://B.example.com/arcane/api", "arc_alice"))
	if text, a := whoami(t, srv.URL, sidA, on(urlA, "arc_alice")); text != urlA+"/arc_alice" {
		t.Fatalf("A: %q (%d %q)", text, a.status, a.body)
	}
	if text, a := whoami(t, srv.URL, sidB, on(urlB, "arc_alice")); text != urlB+"/arc_alice" {
		t.Fatalf("B: %q (%d %q)", text, a.status, a.body)
	}
	for _, tc := range []map[string]string{on(urlB, "arc_alice"), on(urlA, "arc_bob")} {
		_, a := whoami(t, srv.URL, sidA, tc)
		if a.status != http.StatusForbidden || !strings.Contains(a.body, "another Arcane API key or Arcane URL") {
			t.Fatalf("session A presented with %v: %d %q", tc, a.status, a.body)
		}
	}
	if len(ib.builds) != 2 {
		t.Fatalf("builds %q, want one per (URL, key)", ib.builds)
	}
	if !h.multiInstance() {
		t.Error("endpoint mode is not multi-instance")
	}
}

// TestHTTPHandler_Endpoint_ConfiguredInstancesIgnored: endpoint mode never
// serves a configured instance, even one given in code.
func TestHTTPHandler_Endpoint_ConfiguredInstancesIgnored(t *testing.T) {
	h := NewHTTPHandler(HTTPOptions{Endpoint: true, Instances: twoInstances(), NewInstanceServer: (&instanceBackend{}).build})
	t.Cleanup(h.Close)
	r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp", http.NoBody)
	r.Header.Set(InstanceHeader, "home")
	if _, refuse, _ := h.ResolveInstance(r); refuse == nil {
		t.Fatal("a configured instance name was served in endpoint mode")
	}
	r.Header.Set(InstanceHeader, "http://nas:3552")
	if name, refuse, _ := h.ResolveInstance(r); refuse != nil || name != "http://nas:3552" {
		t.Fatalf("a URL: %q", name)
	}
	if urlHost("::nonsense") != "" {
		t.Error("urlHost of no URL")
	}
}

// TestAuthGate_TokenModeOpen_ChecksClientKeys: without a token, a client's
// own X-Arcane-API-Key is checked against its instance before anything is
// built (D56), and only that: a request without one, with the instance's
// configured key, or for an instance the endpoint refuses anyway, passes
// as before. A refused key costs the budget, an Arcane that cannot be
// asked is 503, too many checks at once 503; with a token nothing changes.
func TestAuthGate_TokenModeOpen_ChecksClientKeys(t *testing.T) {
	v := newFakeVerifier("home/arc_alice")
	v.down["home/arc_down"] = true
	h := NewHTTPHandler(HTTPOptions{Instances: twoInstances(), NewInstanceServer: (&instanceBackend{}).build})
	t.Cleanup(h.Close)
	configured := func(instance string) string {
		if instance == "home" {
			return "home-op"
		}
		return ""
	}
	g, _ := newTestGate(t, AuthOptions{Verify: v.verify, ConfiguredKey: configured, Instance: h.ResolveInstance, CacheTTL: time.Minute, MaxFailures: 2, FailureWindow: time.Minute})
	on := func(inst, key string) map[string]string {
		m := map[string]string{InstanceHeader: inst}
		if key != "" {
			m[APIKeyHeader] = key
		}
		return m
	}
	for _, pass := range []map[string]string{on("home", ""), on("home", "home-op"), on("work", "arc_anything"), on("home", "arc_alice"), on("home", "arc_alice")} {
		if w := call(t, g, gateAddr, pass); w.Code != http.StatusOK || w.Body.String() != "-" {
			t.Fatalf("%v: %d %q", pass, w.Code, w.Body.String())
		}
	}
	if v.callsOf("home/arc_alice") != 1 || v.callsOf("home/home-op") != 0 || v.callsOf("work/arc_anything") != 0 {
		t.Fatalf("checks: %v", v.calls)
	}
	checkRefusal(t, call(t, g, gateAddr, on("home", "arc_down")), http.StatusServiceUnavailable, "Retry-After", retryAfterSeconds)
	if g.budget.size() != 0 {
		t.Fatal("an Arcane that could not be asked was counted")
	}
	checkRefusal(t, call(t, g, gateAddr, on("lab", "arc_guess1")), http.StatusUnauthorized, "", "")
	checkRefusal(t, call(t, g, gateAddr, on("lab", "arc_guess2")), http.StatusUnauthorized, "", "")
	checkRefusal(t, call(t, g, gateAddr, on("lab", "arc_guess3")), http.StatusTooManyRequests, "", "")
	if v.callsOf("lab/arc_guess3") != 0 {
		t.Fatal("a blocked address reached Arcane")
	}
	// Too many checks in flight.
	v.gate = make(chan struct{})
	for i := range maxConcurrentVerifications {
		go call(t, g, "192.0.2.50:1", on("home", fmt.Sprintf("arc_slow%d", i)))
	}
	for range maxConcurrentVerifications {
		<-v.entered
	}
	checkRefusal(t, call(t, g, "192.0.2.51:1", on("home", "arc_one_more")), http.StatusServiceUnavailable, "Retry-After", retryAfterSeconds)
	close(v.gate)
}

// TestAuthGate_TokenModeOpen_WhenNothingIsChecked: with a token, without a
// configured-key source or without a cache TTL, a client key is not
// checked; one unnamed instance (no resolver) is checked against itself.
func TestAuthGate_TokenModeOpen_WhenNothingIsChecked(t *testing.T) {
	v := newFakeVerifier()
	h := NewHTTPHandler(HTTPOptions{Instances: twoInstances(), NewInstanceServer: (&instanceBackend{}).build})
	t.Cleanup(h.Close)
	configured := func(string) string { return "home-op" }
	on := func(inst, key string) map[string]string {
		return map[string]string{InstanceHeader: inst, APIKeyHeader: key}
	}
	// With a token, a client key is not checked.
	tg, _ := newTestGate(t, AuthOptions{Token: "tok", Verify: v.verify, ConfiguredKey: configured, Instance: h.ResolveInstance, CacheTTL: time.Minute})
	if w := call(t, tg, gateAddr, with(on("home", "arc_unchecked"), "Authorization", "Bearer tok")); w.Code != http.StatusOK || v.callsOf("home/arc_unchecked") != 0 {
		t.Fatalf("token mode with a token: %d, %d checks", w.Code, v.callsOf("home/arc_unchecked"))
	}
	// Without a configured-key source, the open gate checks nothing.
	og, _ := newTestGate(t, AuthOptions{Verify: v.verify, Instance: h.ResolveInstance, CacheTTL: time.Minute})
	if w := call(t, og, gateAddr, on("home", "arc_unchecked")); w.Code != http.StatusOK || v.callsOf("home/arc_unchecked") != 0 {
		t.Fatalf("open gate without ConfiguredKey: %d", w.Code)
	}
	// Without a cache TTL (a configuration built in code), nothing is checked.
	zg, _ := newTestGate(t, AuthOptions{Verify: v.verify, ConfiguredKey: configured, Instance: h.ResolveInstance})
	if w := call(t, zg, gateAddr, on("home", "arc_unchecked")); w.Code != http.StatusOK || v.callsOf("home/arc_unchecked") != 0 {
		t.Fatalf("open gate without a TTL: %d", w.Code)
	}
	// An unnamed instance (no resolver).
	ug, _ := newTestGate(t, AuthOptions{Verify: v.verify, ConfiguredKey: func(string) string { return "op" }, CacheTTL: time.Minute})
	v.valid["arc_plain"] = true
	if w := call(t, ug, gateAddr, map[string]string{APIKeyHeader: "arc_plain"}); w.Code != http.StatusOK || v.callsOf("arc_plain") != 1 {
		t.Fatalf("one unnamed instance: %d, %d checks", w.Code, v.callsOf("arc_plain"))
	}
}

func TestNewAuthGate_EndpointNeedsAPIKeyMode(t *testing.T) {
	if _, err := NewAuthGate(AuthOptions{Mode: AuthModeToken, Endpoint: true}, echoKey); err == nil {
		t.Fatal("endpoint mode in token mode was accepted")
	}
}

// TestRefuseEndpointCheck_IsADestinationRefusal pins the classification of a
// wrapped refusal.
func TestRefuseEndpointCheck_IsADestinationRefusal(t *testing.T) {
	g := newEndpointGate(t, func(context.Context, string, string) error {
		return fmt.Errorf("arcane: %w", errors.Join(errors.New("x"), arcane.ErrDestinationRefused))
	})
	checkRefusal(t, call(t, g, gateAddr, map[string]string{InstanceHeader: urlA, APIKeyHeader: "arc_x"}), http.StatusForbidden, "", "")
}

// TestHTTPHandler_Endpoint_RateLimitPerURL: one client's Arcane URL does not
// spend another's tokens, the same key included (stateless, behind the gate).
func TestHTTPHandler_Endpoint_RateLimitPerURL(t *testing.T) {
	ib := &instanceBackend{}
	h := NewHTTPHandler(HTTPOptions{Endpoint: true, NewInstanceServer: ib.build, Stateless: true, RateLimitRPS: slowRate, RateLimitBurst: 1})
	_, verify, _ := endpointVerifier(urlA+"/arc_alice", urlB+"/arc_alice")
	g, err := NewAuthGate(AuthOptions{Mode: AuthModeAPIKey, Endpoint: true, Verify: verify, Instance: h.ResolveInstance, CacheTTL: time.Minute}, h)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(g)
	t.Cleanup(func() { h.Close(); srv.Close() })
	alice := func(url string) map[string]string {
		return map[string]string{InstanceHeader: url, APIKeyHeader: "arc_alice"}
	}
	statelessCall(t, srv.URL, 1, "whoami", alice(urlA))
	if a := statelessCall(t, srv.URL, 2, "whoami", alice(urlA)); a.status != http.StatusTooManyRequests {
		t.Fatalf("A past its burst: %d", a.status)
	}
	if text := resultText(t, statelessCall(t, srv.URL, 3, "whoami", alice(urlB))); text != urlB+"/arc_alice" {
		t.Fatalf("B: %q", text)
	}
}

// TestAuthGate_Endpoint_ChecksAreBoundedPerAddressAndTimed: one address has
// at most two checks in flight (a third gets 429 at once, another address
// is not affected), every check costs the budget when it starts, and a
// check that hangs ends at the gate's timeout.
func TestAuthGate_Endpoint_ChecksAreBoundedPerAddressAndTimed(t *testing.T) {
	release := make(chan struct{})
	started := make(chan string, 8)
	verify := func(ctx context.Context, _, key string) error {
		started <- key
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	h := NewHTTPHandler(HTTPOptions{Endpoint: true, NewInstanceServer: (&instanceBackend{}).build})
	t.Cleanup(h.Close)
	g, _ := newTestGate(t, AuthOptions{
		Mode: AuthModeAPIKey, Endpoint: true, Verify: verify, Instance: h.ResolveInstance,
		CacheTTL: time.Minute, VerifyTimeout: 200 * time.Millisecond, MaxFailures: 10, FailureWindow: time.Minute,
	})
	key := func(k string) map[string]string { return map[string]string{InstanceHeader: urlA, APIKeyHeader: k} }
	done := make(chan *httptest.ResponseRecorder, 2)
	for _, k := range []string{"arc_slow1", "arc_slow2"} {
		go func() { done <- call(t, g, gateAddr, key(k)) }()
	}
	<-started
	<-started
	checkRefusal(t, call(t, g, gateAddr, key("arc_third")), http.StatusTooManyRequests, "Retry-After", retryAfterSeconds)
	go func() { done <- call(t, g, "192.0.2.77:1", key("arc_other_address")) }()
	<-started
	close(release)
	for range 2 {
		if w := <-done; w.Code != http.StatusOK {
			t.Errorf("a check in flight: %d", w.Code)
		}
	}
	if w := <-done; w.Code != http.StatusOK {
		t.Errorf("another address's check: %d", w.Code)
	}
	// Two accepted checks from gateAddr cost two of its ten, the refused
	// third nothing.
	g.mu.Lock()
	inFlight := len(g.checking)
	g.mu.Unlock()
	if inFlight != 0 {
		t.Errorf("%d addresses still counted as checking", inFlight)
	}
	// A check that hangs ends at the gate's timeout, as 503.
	hang, _ := newTestGate(t, AuthOptions{
		Mode: AuthModeAPIKey, Endpoint: true, Instance: h.ResolveInstance, CacheTTL: time.Minute, VerifyTimeout: 50 * time.Millisecond,
		Verify: func(ctx context.Context, _, _ string) error { <-ctx.Done(); return ctx.Err() },
	})
	start := time.Now()
	checkRefusal(t, call(t, hang, gateAddr, key("arc_tarpit")), http.StatusServiceUnavailable, "", "")
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("a hanging check took %s", took)
	}
}

// TestAuthGate_Endpoint_EveryCheckCostsTheBudget: accepted keys too, so one
// address checks at most MaxFailures new keys a window.
func TestAuthGate_Endpoint_EveryCheckCostsTheBudget(t *testing.T) {
	_, verify, _ := endpointVerifier(urlA+"/arc_1", urlA+"/arc_2", urlA+"/arc_3")
	g := newEndpointGate(t, verify)
	for _, k := range []string{"arc_1", "arc_2", "arc_3"} {
		if w := call(t, g, gateAddr, map[string]string{InstanceHeader: urlA, APIKeyHeader: k}); w.Code != http.StatusOK {
			t.Fatalf("%s: %d", k, w.Code)
		}
	}
	checkRefusal(t, call(t, g, gateAddr, map[string]string{InstanceHeader: urlA, APIKeyHeader: "arc_4"}), http.StatusTooManyRequests, "", "")
	// A key already accepted is served from memory, uncharged.
	if w := call(t, g, gateAddr, map[string]string{InstanceHeader: urlA, APIKeyHeader: "arc_1"}); w.Code != http.StatusOK {
		t.Fatalf("an accepted key from a blocked address: %d", w.Code)
	}
}

// TestHTTPHandler_Endpoint_ServersPerClientAddress: one client address
// holds at most MaxAPIKeysPerClient servers in use; its own unused server
// makes room first, and another address is not affected.
func TestHTTPHandler_Endpoint_ServersPerClientAddress(t *testing.T) {
	ib := &instanceBackend{}
	h := NewHTTPHandler(HTTPOptions{Endpoint: true, NewInstanceServer: ib.build, MaxAPIKeys: 10, MaxAPIKeysPerClient: 2})
	_, verify, _ := endpointVerifier(urlA+"/arc_1", urlA+"/arc_2", urlA+"/arc_3", urlA+"/arc_4")
	g, err := NewAuthGate(AuthOptions{Mode: AuthModeAPIKey, Endpoint: true, Verify: verify, Instance: h.ResolveInstance, CacheTTL: time.Minute}, h)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(g)
	t.Cleanup(func() { h.Close(); srv.Close() })
	on := func(k string) map[string]string { return map[string]string{InstanceHeader: urlA, APIKeyHeader: k} }
	// Two sessions hold two servers.
	open(t, srv.URL, on("arc_1"))
	open(t, srv.URL, on("arc_2"))
	a := send(t, http.MethodPost, srv.URL, initBody(1), on("arc_3"))
	if a.status != http.StatusTooManyRequests || !strings.Contains(a.body, "ARCANE_MCP_HTTP_MAX_API_KEYS_PER_CLIENT") {
		t.Fatalf("a third key from the same address: %d %s", a.status, a.body)
	}
	// Another address (the pool sees the gate's address) is not affected.
	if _, err = h.pool.acquire("other", "k", "192.0.2.200"); err != nil {
		t.Fatalf("another address: %v", err)
	}
	// An unused server of the address makes room for its next key.
	e, err := h.pool.acquire("x", "k", "192.0.2.201")
	if err != nil {
		t.Fatal(err)
	}
	h.pool.release(e)
	h.pool.maxPerOwner = 1
	if _, err = h.pool.acquire("y", "k", "192.0.2.201"); err != nil {
		t.Fatalf("an unused server of the address did not make room: %v", err)
	}
	if !strings.Contains(strings.Join(ib.builds, ","), urlA+"/arc_2") {
		t.Errorf("builds %q", ib.builds)
	}
}

// TestServerPool_PerOwner: a server being built counts for its owner, a
// server built for no address counts for nobody, and another owner is not
// affected.
func TestServerPool_PerOwner(t *testing.T) {
	gate := make(chan struct{})
	p := newServerPool(10, 0, 0, func(key string) (*mcp.Server, error) {
		if key == "slow" {
			<-gate
		}
		return mcp.NewServer(&mcp.Implementation{Name: "t", Version: "t"}, nil), nil
	})
	p.maxPerOwner = 1
	t.Cleanup(p.close)
	p.start()
	done := make(chan error, 1)
	go func() {
		_, err := p.acquire("a", "slow", "192.0.2.1")
		done <- err
	}()
	waitFor(t, "the build to start", func() bool {
		p.mu.Lock()
		defer p.mu.Unlock()
		return len(p.building) == 1
	})
	if _, err := p.acquire("b", "k", "192.0.2.1"); !errors.Is(err, errOwnerFull) {
		t.Fatalf("a second key of the owner while its first builds: %v", err)
	}
	if _, err := p.acquire("c", "k", "192.0.2.2"); err != nil {
		t.Fatalf("another owner: %v", err)
	}
	for _, id := range []string{"d", "e"} {
		if _, err := p.acquire(id, "k", ""); err != nil {
			t.Fatalf("no owner: %v", err)
		}
	}
	close(gate)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

// TestAuthGate_Endpoint_ChargeBlocksAnIPv6Network: endpoint mode's charges
// count toward the /48 aggregate like refusals.
func TestAuthGate_Endpoint_ChargeBlocksAnIPv6Network(t *testing.T) {
	_, verify, _ := endpointVerifier(urlA + "/arc_1")
	h := NewHTTPHandler(HTTPOptions{Endpoint: true, NewInstanceServer: (&instanceBackend{}).build})
	t.Cleanup(h.Close)
	g, _ := newTestGate(t, AuthOptions{
		Mode: AuthModeAPIKey, Endpoint: true, Verify: verify, Instance: h.ResolveInstance,
		CacheTTL: time.Minute, MaxFailures: 1, FailureWindow: time.Minute, NetworkFactor: 1,
	})
	if w := call(t, g, "[2001:db8:1:1::5]:1", map[string]string{InstanceHeader: urlA, APIKeyHeader: "arc_1"}); w.Code != http.StatusOK {
		t.Fatalf("the check: %d", w.Code)
	}
	checkRefusal(t, call(t, g, "[2001:db8:1:2::5]:1", map[string]string{InstanceHeader: urlA, APIKeyHeader: "arc_2"}), http.StatusTooManyRequests, "", "")
}

// TestServerPool_AFullPoolReclaimsAnyOwnersUnusedServer: at the global cap
// the least recently used unused server makes room whoever owns it.
func TestServerPool_AFullPoolReclaimsAnyOwnersUnusedServer(t *testing.T) {
	p := newServerPool(1, 0, 0, func(string) (*mcp.Server, error) {
		return mcp.NewServer(&mcp.Implementation{Name: "t", Version: "t"}, nil), nil
	})
	p.maxPerOwner = 5
	t.Cleanup(p.close)
	p.start()
	e, err := p.acquire("a", "k", "192.0.2.1")
	if err != nil {
		t.Fatal(err)
	}
	p.release(e)
	if _, err = p.acquire("b", "k", "192.0.2.2"); err != nil {
		t.Fatalf("another owner at a full pool with an unused server: %v", err)
	}
}

// TestAuthGate_Endpoint_AcceptedWithoutAPinIsCheckedAgain: a key the gate
// holds as accepted but whose pinned address is gone is checked again at
// the gate, through the per-address limit and the budget, not by the
// server's build.
func TestAuthGate_Endpoint_AcceptedWithoutAPinIsCheckedAgain(t *testing.T) {
	v, verify, _ := endpointVerifier(urlA + "/arc_1")
	pinned := map[string]bool{}
	pinVerify := func(ctx context.Context, instance, key string) error {
		err := verify(ctx, instance, key)
		if err == nil {
			pinned[instance+"/"+key] = true
		}
		return err
	}
	h := NewHTTPHandler(HTTPOptions{Endpoint: true, NewInstanceServer: (&instanceBackend{}).build})
	t.Cleanup(h.Close)
	g, _ := newTestGate(t, AuthOptions{
		Mode: AuthModeAPIKey, Endpoint: true, Verify: pinVerify, Instance: h.ResolveInstance,
		CacheTTL: time.Minute, MaxFailures: 2, FailureWindow: time.Minute,
		Pinned: func(instance, key string) bool { return pinned[instance+"/"+key] },
	})
	on := map[string]string{InstanceHeader: urlA, APIKeyHeader: "arc_1"}
	for range 2 {
		if w := call(t, g, gateAddr, on); w.Code != http.StatusOK {
			t.Fatalf("%d", w.Code)
		}
	}
	if n := v.callsOf(urlA + "/arc_1"); n != 1 {
		t.Fatalf("checked %d times while pinned", n)
	}
	delete(pinned, urlA+"/arc_1")
	if w := call(t, g, gateAddr, on); w.Code != http.StatusOK || v.callsOf(urlA+"/arc_1") != 2 {
		t.Fatalf("an accepted key without a pin: %d, %d checks", w.Code, v.callsOf(urlA+"/arc_1"))
	}
	// Both checks were charged: the budget of 2 is spent.
	delete(pinned, urlA+"/arc_1")
	checkRefusal(t, call(t, g, gateAddr, on), http.StatusTooManyRequests, "", "")
}
