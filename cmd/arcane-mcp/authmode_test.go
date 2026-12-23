// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/config"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/netfixture"
	"github.com/jmrplens/arcane-mcp/v3/internal/wiring"
)

func init() {
	configKeys = append(configKeys,
		"ARCANE_MCP_HTTP_AUTH", "ARCANE_MCP_HTTP_AUTH_CACHE_TTL", "ARCANE_MCP_HTTP_AUTH_MAX_FAILURES",
		"ARCANE_MCP_HTTP_AUTH_FAILURE_WINDOW", "ARCANE_MCP_HTTP_TRUSTED_PROXIES", "ARCANE_MCP_HTTP_TRUSTED_PROXY_HEADER",
		"ARCANE_MCP_HTTP_RATE_LIMIT_RPS", "ARCANE_MCP_HTTP_RATE_LIMIT_BURST", "ARCANE_MCP_HTTP_AUTH_NETWORK_FACTOR")
}

// keyedArcane is a fake Arcane that knows some user API keys: GET
// /api/auth/me answers 200 for them and 401 for anything else, and every
// other route answers the container list to a known key. It records the
// key of every request by path.
type keyedArcane struct {
	srv   *httptest.Server
	valid map[string]bool

	mu   sync.Mutex
	seen []string // "path key"
}

func newKeyedArcane(t *testing.T, valid ...string) *keyedArcane {
	t.Helper()
	f := &keyedArcane{valid: map[string]bool{}}
	for _, k := range valid {
		f.valid[k] = true
	}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if answerVersion(t, w, r) {
			return
		}
		key := r.Header.Get("X-API-Key")
		f.mu.Lock()
		f.seen = append(f.seen, r.URL.Path+" "+key)
		valid := f.valid[key]
		f.mu.Unlock()
		if !valid {
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"title":"Unauthorized","status":401,"detail":"Invalid or expired API key"}`)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/auth/me" {
			_, _ = io.WriteString(w, `{"success":true,"data":{"id":"u1","username":"alice"}}`)
			return
		}
		_, _ = io.WriteString(w, `{"success":true,"data":[{"id":"c1"}]}`)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *keyedArcane) requests() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.seen...)
}

func apikeyConfig(url string) *config.Config {
	return &config.Config{
		ArcaneURL: url, EnvironmentID: "0", Timeout: 5 * time.Second,
		HTTPAuth: config.HTTPAuthAPIKey, HTTPAuthCacheTTL: time.Minute, HTTPAuthMaxFailures: 2, HTTPAuthFailureWindow: time.Minute,
	}
}

func TestKeyVerifier_MapsArcanesAnswers(t *testing.T) {
	type answer struct {
		status   int
		header   map[string]string
		body     string
		accepted bool
		rejected bool
	}
	const user = `{"success":true,"data":{"id":"u1","username":"alice"}}`
	var mu sync.Mutex
	var current answer
	var paths []string
	srv := netfixture.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.Method+" "+r.URL.Path+" "+r.Header.Get("X-API-Key"))
		a := current
		mu.Unlock()
		for k, v := range a.header {
			w.Header().Set(k, v)
		}
		w.WriteHeader(a.status)
		_, _ = io.WriteString(w, a.body)
	}))
	verify := keyVerifier(apikeyConfig(srv.URL), nil, nil)
	for name, a := range map[string]answer{
		"a user":                  {status: http.StatusOK, body: user, accepted: true},
		"401":                     {status: http.StatusUnauthorized, body: `{"title":"Unauthorized","status":401}`, rejected: true},
		"an environment token":    {status: http.StatusInternalServerError, header: map[string]string{"Content-Type": "application/problem+json"}, body: `{"title":"Internal Server Error","status":500,"detail":"Failed to get user information"}`, rejected: true},
		"another 500":             {status: http.StatusInternalServerError, body: `{"title":"Internal Server Error","status":500,"detail":"database is locked"}`},
		"403 from something else": {status: http.StatusForbidden, body: "blocked by the firewall"},
		"a redirect to a login":   {status: http.StatusFound, header: map[string]string{"Location": "/login"}},
		"200 that is a web page":  {status: http.StatusOK, body: "<html>login</html>"},
		"200 without a user":      {status: http.StatusOK, body: `{"success":true,"data":{}}`},
		"200 not a success":       {status: http.StatusOK, body: `{"success":false,"data":{"id":"u1"}}`},
		"201 with a user":         {status: http.StatusCreated, body: user},
		"203 with a user":         {status: http.StatusNonAuthoritativeInfo, body: user},
		"302 with a user":         {status: http.StatusFound, header: map[string]string{"Location": "/elsewhere"}, body: user},
		"204":                     {status: http.StatusNoContent},
		"404":                     {status: http.StatusNotFound},
	} {
		mu.Lock()
		current = a
		mu.Unlock()
		err := verify(context.Background(), "", "arc_key")
		if (err == nil) != a.accepted || errors.Is(err, wiring.ErrKeyRejected) != a.rejected {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	for _, p := range paths {
		if p != "GET /api/auth/me arc_key" {
			t.Fatalf("checked with %q (a redirect followed?)", p)
		}
	}
	srv.Stop()
	if err := verify(context.Background(), "", "arc_key"); err == nil || errors.Is(err, wiring.ErrKeyRejected) {
		t.Fatalf("Arcane down: err = %v", err)
	}
	if keyVerifier(&config.Config{HTTPToken: strings.Repeat("t", 32)}, nil, nil) != nil {
		t.Fatal("a key check in token mode with a token")
	}
	bad := apikeyConfig("ftp://arcane")
	bad.SkipTLSVerify = true
	if err := keyVerifier(bad, nil, nil)(context.Background(), "", "k"); err == nil {
		t.Fatal("a check against a URL that is not HTTP")
	}
}

// TestHTTPHandler_APIKeyMode_ForgetsAKeyArcaneRefusesOnACall: a key Arcane
// stops accepting during a call is checked again on its next request (and
// refused), not served until its cache entry expires.
func TestHTTPHandler_APIKeyMode_ForgetsAKeyArcaneRefusesOnACall(t *testing.T) {
	arcane := newKeyedArcane(t, "arc_alice")
	srv := httpServer(t, apikeyConfig(arcane.srv.URL), wiring.Options{})
	cs, err := connectHTTP(t, srv.URL, http.Header{"Authorization": {"Bearer arc_alice"}})
	if err != nil {
		t.Fatal(err)
	}
	// Revoked in Arcane: the next call is refused there.
	arcane.mu.Lock()
	arcane.valid["arc_alice"] = false
	arcane.mu.Unlock()
	if res := callList(t, cs); !res.IsError {
		t.Fatal("a call with a revoked key succeeded")
	}
	_, err = cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "arcane_execute_action", Arguments: map[string]any{"action": "container.list"}})
	if err == nil || !strings.Contains(err.Error(), "Unauthorized") {
		t.Fatalf("the next request: %v", err)
	}
	var checks int
	for _, r := range arcane.requests() {
		if strings.HasPrefix(r, "/api/auth/me ") {
			checks++
		}
	}
	// One to connect, then again after the refused call (the SDK client may
	// send one more request, which is checked and refused too).
	if checks < 2 {
		t.Fatalf("%d key checks, want the key checked again after the refused call", checks)
	}
}

func TestForgetOnUnauthorized_OnlyForItsOwnKey(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusUnauthorized) }))
	t.Cleanup(srv.Close)
	forgot := 0
	hc := &http.Client{Transport: &forgetOnUnauthorized{base: http.DefaultTransport, key: "mine", forget: func() { forgot++ }}}
	for _, key := range []string{"mine", "pairing-token"} {
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL, http.NoBody)
		req.Header.Set("X-API-Key", key)
		resp, err := hc.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
	}
	if forgot != 1 {
		t.Fatalf("forgot %d times", forgot)
	}
}

// TestHTTPHandler_APIKeyMode_BearerIsTheArcaneKey drives the whole HTTP
// stack in apikey mode with the SDK client: a key Arcane accepts runs as
// itself (checked once with /api/auth/me), a key it refuses cannot
// connect, and the address that keeps trying is refused with 429.
func TestHTTPHandler_APIKeyMode_BearerIsTheArcaneKey(t *testing.T) {
	arcane := newKeyedArcane(t, "arc_alice")
	srv := httpServer(t, apikeyConfig(arcane.srv.URL), wiring.Options{})
	cs, err := connectHTTP(t, srv.URL, http.Header{"Authorization": {"Bearer arc_alice"}})
	if err != nil {
		t.Fatalf("connect with a valid key: %v", err)
	}
	if res := callList(t, cs); res.IsError {
		t.Fatalf("call: %+v", res.Content)
	}
	got := strings.Join(arcane.requests(), ",")
	if got != "/api/auth/me arc_alice,/api/agents/0/containers arc_alice" {
		t.Fatalf("Arcane saw %q", got)
	}
	for range 2 {
		if _, err = connectHTTP(t, srv.URL, http.Header{"Authorization": {"Bearer arc_mallory"}}); err == nil {
			t.Fatal("connected with a key Arcane refuses")
		}
	}
	before := len(arcane.requests())
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, srv.URL+"/mcp", strings.NewReader("{}"))
	req.Header.Set("Authorization", "Bearer arc_guess")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusTooManyRequests || resp.Header.Get("Retry-After") == "" || !bytes.Contains(body, []byte(`"code":-42900`)) {
		t.Fatalf("after the budget: %d %v %q", resp.StatusCode, resp.Header, body)
	}
	if len(arcane.requests()) != before {
		t.Fatal("a blocked address reached Arcane")
	}
	// The key already accepted still works from the blocked address.
	if _, err = connectHTTP(t, srv.URL, http.Header{"Authorization": {"Bearer arc_alice"}}); err != nil {
		t.Fatalf("an accepted key from a blocked address: %v", err)
	}
}

func TestHTTPHandler_RateLimitFromTheConfiguration(t *testing.T) {
	arcane := newFakeArcane(t)
	cfg := &config.Config{
		ArcaneURL: arcane.srv.URL, APIKey: "operator", EnvironmentID: "0",
		HTTPRateLimitRPS: 0.001, HTTPRateLimitBurst: 3,
	}
	srv := httpServer(t, cfg, wiring.Options{})
	// The SDK client's connect spends one or two of the three (server/discover
	// first on this SDK, then initialize); the calls get the rest.
	cs, err := connectHTTP(t, srv.URL, http.Header{})
	if err != nil {
		t.Fatal(err)
	}
	params := &mcp.CallToolParams{Name: "arcane_execute_action", Arguments: map[string]any{"action": "container.list"}}
	ok := 0
	for range 3 {
		if _, err = cs.CallTool(context.Background(), params); err != nil {
			break
		}
		ok++
	}
	if ok == 0 || err == nil || !strings.Contains(err.Error(), "Too Many Requests") {
		t.Fatalf("%d calls, then %v", ok, err)
	}
}

func TestHTTPHandler_BadAuthSettings_ServeHTTPFails(t *testing.T) {
	cfg := &config.Config{
		ArcaneURL: "http://arcane", HTTPAddr: "127.0.0.1:0",
		HTTPTrustedProxies: []string{"nope"}, HTTPTrustedProxyHeader: "X-Real-IP",
	}
	err := serveHTTP(context.Background(), cfg, nil, wiring.Options{})
	if err == nil || !strings.Contains(err.Error(), "trusted proxy") {
		t.Fatalf("err = %v", err)
	}
}

func TestWarnExposure_APIKeyModeIsNotOpen(t *testing.T) {
	var logs bytes.Buffer
	setLogger(t, &logs)
	warnExposure(&config.Config{HTTPAuth: config.HTTPAuthAPIKey}, &net.TCPAddr{IP: net.IPv6unspecified, Port: 1})
	if logs.Len() != 0 {
		t.Fatalf("warned:\n%s", logs.String())
	}
}

func TestRealMain_APIKeyModeWithTheSharedToken_ExitsTwo(t *testing.T) {
	isolate(t, map[string]string{"ARCANE_URL": "http://arcane", "ARCANE_MCP_HTTP_AUTH": "apikey", "ARCANE_MCP_HTTP_TOKEN": "t"})
	var errb bytes.Buffer
	if code := realMain(context.Background(), []string{"--http", "127.0.0.1:0"}, io.Discard, &errb, nil); code != 2 {
		t.Fatalf("code = %d", code)
	}
	if !strings.Contains(errb.String(), "ARCANE_MCP_HTTP_TOKEN cannot be used with ARCANE_MCP_HTTP_AUTH=apikey") {
		t.Fatalf("stderr = %q", errb.String())
	}
}

// TestHTTPHandler_NetworkFactorReachesTheBudget: ARCANE_MCP_HTTP_AUTH_NETWORK_FACTOR
// sizes the IPv6 /48 aggregate the gate applies. With a factor of 1 and two
// failures per address, two wrong tokens from two /64s of one /48 block a
// third /64 of it, the right token included; with 0 they do not.
func TestHTTPHandler_NetworkFactorReachesTheBudget(t *testing.T) {
	for _, tt := range []struct {
		factor int
		want   int
	}{{factor: 1, want: http.StatusTooManyRequests}, {factor: 0, want: http.StatusOK}} {
		cfg := &config.Config{ArcaneURL: "http://arcane", APIKey: "k", HTTPToken: "secret"}
		cfg.HTTPAuthMaxFailures, cfg.HTTPAuthFailureWindow, cfg.HTTPAuthNetworkFactor = 2, time.Minute, tt.factor
		cat, err := wiring.BuildCatalog(wiring.Options{})
		if err != nil {
			t.Fatal(err)
		}
		handler, release, err := httpHandler(cfg, cat, wiring.Options{}, make(chan struct{}))
		if err != nil {
			t.Fatal(err)
		}
		call := func(remote, token string) int {
			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp",
				strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`))
			req.RemoteAddr = remote
			req.Header.Set("Authorization", "Bearer "+token)
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Accept", "application/json, text/event-stream")
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			return rec.Code
		}
		for _, remote := range []string{"[2001:db8:1:1::1]:5000", "[2001:db8:1:2::1]:5000"} {
			if code := call(remote, "guess"); code != http.StatusUnauthorized {
				t.Fatalf("factor %d: a wrong token from %s: %d", tt.factor, remote, code)
			}
		}
		if code := call("[2001:db8:1:3::1]:5000", "secret"); code != tt.want {
			t.Errorf("factor %d: the right token from a third /64 of the /48: %d, want %d", tt.factor, code, tt.want)
		}
		release()
	}
}
