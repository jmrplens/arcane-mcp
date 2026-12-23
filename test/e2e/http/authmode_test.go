// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build httpe2e

package httpe2e

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/test/e2e/harness"
)

// meArcane is a fake Arcane for apikey mode: it answers GET /api/auth/me
// itself (200 for the keys the fake behind it accepts, 401 for any other)
// and forwards every other request to that fake.
type meArcane struct {
	URL   string
	fake  *harness.FakeArcane
	valid map[string]bool

	mu     sync.Mutex
	probes []string
}

func newMeArcane(t *testing.T) *meArcane {
	t.Helper()
	f := fake(t)
	target, err := url.Parse(f.URL)
	if err != nil {
		t.Fatal(err)
	}
	m := &meArcane{fake: f, valid: map[string]bool{testKey: true, clientKeyA: true, clientKeyB: true}}
	proxy := httputil.NewSingleHostReverseProxy(target)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/auth/me" {
			proxy.ServeHTTP(w, r)
			return
		}
		key := r.Header.Get("X-API-Key")
		m.mu.Lock()
		m.probes = append(m.probes, key)
		m.mu.Unlock()
		if !m.valid[key] {
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"title":"Unauthorized","status":401}`)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"success":true,"data":{"id":"u1"}}`)
	}))
	t.Cleanup(srv.Close)
	m.URL = srv.URL
	return m
}

// probeCount is the number of key checks Arcane has answered.
func (m *meArcane) probeCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.probes)
}

// apikeyConfig is a server in apikey mode against m, with no credential of
// its own and an auth-failure budget of maxFailures.
func apikeyConfig(m *meArcane, maxFailures string) harness.ServerConfig {
	return harness.ServerConfig{ArcaneURL: m.URL, Extra: map[string]string{
		"ARCANE_MCP_HTTP_AUTH": "apikey", "ARCANE_MCP_HTTP_AUTH_MAX_FAILURES": maxFailures,
	}}
}

// checkRefused checks a refusal's status, JSON-RPC code (status x -100) and
// header.
func checkRefused(t *testing.T, r reply, status int, header, value, what string) {
	t.Helper()
	if r.Status != status || r.errorCode() != -100*status || (header != "" && r.Header.Get(header) != value) {
		t.Errorf("%s: %d %v %q", what, r.Status, r.Header, r.Body)
	}
}

// TestAPIKeyMode_BearerIsTheArcaneKey checks ARCANE_MCP_HTTP_AUTH=apikey
// over the stateful transport: the Bearer token is the caller's Arcane key
// (checked once with /api/auth/me, then the calls run as it), the session is
// bound to it, a key Arcane refuses gets 401 with invalid_token, an
// X-Arcane-API-Key that disagrees is refused, and the SDK client connects
// with nothing but Authorization.
func TestAPIKeyMode_BearerIsTheArcaneKey(t *testing.T) {
	m := newMeArcane(t)
	p := start(t, apikeyConfig(m, "0"))
	if !strings.Contains(p.Stderr(), "auth=apikey") {
		t.Errorf("the start-up log does not name the mode:\n%s", p.Stderr())
	}
	alice := map[string]string{"Authorization": "Bearer " + clientKeyA}
	if got := arcaneKeyOf(t, m.fake, p, alice); got != clientKeyA {
		t.Errorf("Arcane saw key %q, want the Bearer", got)
	}
	if n := m.probeCount(); n != 1 {
		t.Errorf("the key was checked %d times, want once", n)
	}

	id := session(t, p, alice)
	bob := map[string]string{"Authorization": "Bearer " + clientKeyB}
	expectStatus(t, do(t, http.MethodPost, p.URL, listCall(3, ""), withSession(bob, id)), http.StatusForbidden, "another key on alice's session")

	r := do(t, http.MethodPost, p.URL, initBody(), map[string]string{"Authorization": "Bearer arc_wrong"})
	checkRefused(t, r, http.StatusUnauthorized, "WWW-Authenticate", `Bearer error="invalid_token"`, "a key Arcane refuses")
	if r.Messages[0]["id"] != nil {
		t.Errorf("the refusal read the body: %s", r.Body)
	}
	checkRefused(t, do(t, http.MethodPost, p.URL, initBody(), nil), http.StatusUnauthorized, "WWW-Authenticate", "Bearer", "no Bearer")
	checkRefused(t, do(t, http.MethodPost, p.URL, initBody(), map[string]string{APIKeyHeader(): clientKeyA}), http.StatusUnauthorized, "", "", "X-Arcane-API-Key alone")
	checkRefused(t, do(t, http.MethodPost, p.URL, initBody(), map[string]string{"Authorization": "Bearer " + clientKeyA, APIKeyHeader(): clientKeyB}), http.StatusBadRequest, "", "", "two different keys")
	sameTwice := map[string]string{"Authorization": "Bearer " + clientKeyA, APIKeyHeader(): clientKeyA}
	expectStatus(t, do(t, http.MethodPost, p.URL, initBody(), sameTwice), http.StatusOK, "the same key in both headers")

	rc := connect(t, p, "dynamic", http.Header{"Authorization": {"Bearer " + clientKeyB}})
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if res, err := rc.Call(ctx, "container.list", nil, false); err != nil || res.IsError {
		t.Errorf("SDK client with its key as Bearer: %v %+v", err, res)
	}
	for _, req := range m.fake.Requests() {
		if req.APIKey == testKey || req.Bearer != "" {
			t.Errorf("Arcane saw a credential that was not the caller's: %+v", req)
		}
	}
}

// TestAPIKeyMode_Stateless checks apikey mode on the stateless transport:
// each POST runs as its Bearer key.
func TestAPIKeyMode_Stateless(t *testing.T) {
	m := newMeArcane(t)
	p := startStateless(t, apikeyConfig(m, "0"))
	for i, key := range []string{clientKeyA, clientKeyB, clientKeyA} {
		before := len(m.fake.Requests())
		r := do(t, http.MethodPost, p.URL, listCall(i+1, ""), stateless(map[string]string{"Authorization": "Bearer " + key}))
		if res := r.result(); res == nil || res["isError"] == true {
			t.Fatalf("call as %s: %d %s", key, r.Status, r.Body)
		}
		if got := m.fake.Requests()[before:]; len(got) != 1 || got[0].APIKey != key {
			t.Errorf("Arcane saw %+v, want %s", got, key)
		}
	}
	if n := m.probeCount(); n != 2 {
		t.Errorf("%d key checks, want one per key", n)
	}
}

// TestAuthBudget_APIKeyMode checks the per-address auth-failure budget in
// apikey mode: keys Arcane refuses are counted, and once the budget is spent
// the address gets 429 with Retry-After and Arcane is no longer asked; a key
// accepted before keeps working from that address.
func TestAuthBudget_APIKeyMode(t *testing.T) {
	m := newMeArcane(t)
	p := start(t, apikeyConfig(m, "3"))
	alice := map[string]string{"Authorization": "Bearer " + clientKeyA}
	session(t, p, alice)
	for i := range 3 {
		checkRefused(t, do(t, http.MethodPost, p.URL, initBody(), map[string]string{"Authorization": "Bearer arc_guess_" + string(rune('a'+i))}), http.StatusUnauthorized, "", "", "a guess")
	}
	probes := m.probeCount()
	r := do(t, http.MethodPost, p.URL, initBody(), map[string]string{"Authorization": "Bearer arc_guess_z"})
	checkRefused(t, r, http.StatusTooManyRequests, "", "", "a guess after the budget")
	if ra := r.Header.Get("Retry-After"); ra == "" || ra == "0" {
		t.Errorf("Retry-After = %q", ra)
	}
	checkRefused(t, do(t, http.MethodPost, p.URL, initBody(), map[string]string{"Authorization": "Bearer " + clientKeyB}), http.StatusTooManyRequests, "", "", "a valid key not yet accepted")
	if m.probeCount() != probes {
		t.Error("a blocked address reached Arcane")
	}
	expectStatus(t, do(t, http.MethodPost, p.URL, initBody(), alice), http.StatusOK, "the key accepted before")
	if !strings.Contains(p.Stderr(), "spent its auth-failure budget") {
		t.Errorf("no log of the block:\n%s", p.Stderr())
	}
}

// TestAuthBudget_TokenModeAndTrustedProxy checks the budget on wrong shared
// tokens, and that behind a trusted proxy each client named by the header
// has its own budget while the header is ignored from anyone else.
func TestAuthBudget_TokenModeAndTrustedProxy(t *testing.T) {
	const token = "httpe2e-token"
	f := fake(t)
	cfg := config(f)
	cfg.HTTPToken = token
	cfg.Extra = map[string]string{
		"ARCANE_MCP_HTTP_AUTH_MAX_FAILURES": "2", "ARCANE_MCP_HTTP_TRUSTED_PROXIES": "127.0.0.1/32",
		"ARCANE_MCP_HTTP_TRUSTED_PROXY_HEADER": "X-Forwarded-For",
	}
	p := start(t, cfg)
	from := func(client, auth string) map[string]string {
		return map[string]string{"Authorization": auth, "X-Forwarded-For": client}
	}
	// A missing token is refused but not counted.
	for range 3 {
		checkRefused(t, do(t, http.MethodPost, p.URL, initBody(), from("198.51.100.1", "")), http.StatusUnauthorized, "", "", "no token")
	}
	for range 2 {
		checkRefused(t, do(t, http.MethodPost, p.URL, initBody(), from("198.51.100.1", "Bearer nope")), http.StatusUnauthorized, "", "", "a wrong token")
	}
	checkRefused(t, do(t, http.MethodPost, p.URL, initBody(), from("198.51.100.1", "Bearer "+token)), http.StatusTooManyRequests, "", "", "the right token from a blocked client")
	expectStatus(t, do(t, http.MethodPost, p.URL, initBody(), from("198.51.100.2", "Bearer "+token)), http.StatusOK, "another client behind the proxy")
	if n := len(f.Requests()); n != 0 {
		t.Errorf("refused requests reached Arcane (%d)", n)
	}
}

// TestRateLimit_PerKeyOnBothTransports checks ARCANE_MCP_HTTP_RATE_LIMIT_RPS
// and _BURST: a key past its burst is refused with 429, -42900, the
// request's id and Retry-After, notifications still pass, and another key
// is not affected; on the stateful and the stateless transport alike.
func TestRateLimit_PerKeyOnBothTransports(t *testing.T) {
	for _, mode := range []string{"stateful", "stateless"} {
		t.Run(mode, func(t *testing.T) {
			f := fake(t)
			cfg := config(f)
			cfg.Extra = map[string]string{"ARCANE_MCP_HTTP_RATE_LIMIT_RPS": "0.001", "ARCANE_MCP_HTTP_RATE_LIMIT_BURST": "2"}
			var p *harness.Process
			alice := map[string]string{APIKeyHeader(): clientKeyA}
			var headers map[string]string
			if mode == "stateless" {
				p = startStateless(t, cfg)
				headers = stateless(alice)
				// The burst: two calls.
				for i := range 2 {
					expectStatus(t, do(t, http.MethodPost, p.URL, listCall(i+1, ""), headers), http.StatusOK, "a call within the burst")
				}
			} else {
				p = start(t, cfg)
				// initialize and one call; notifications/initialized is not counted.
				id := session(t, p, alice)
				headers = withSession(alice, id)
				expectStatus(t, do(t, http.MethodPost, p.URL, listCall(2, ""), headers), http.StatusOK, "a call within the burst")
			}
			r := do(t, http.MethodPost, p.URL, listCall(9, ""), headers)
			if r.Status != http.StatusTooManyRequests || r.errorCode() != -42900 || r.Messages[0]["id"] != float64(9) || r.Header.Get("Retry-After") == "" {
				t.Fatalf("over the limit: %d %v %s", r.Status, r.Header, r.Body)
			}
			expectStatus(t, do(t, http.MethodPost, p.URL, `{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":9}}`, headers), http.StatusAccepted, "a notification over the limit")
			bob := map[string]string{APIKeyHeader(): clientKeyB}
			if mode == "stateless" {
				expectStatus(t, do(t, http.MethodPost, p.URL, listCall(10, ""), stateless(bob)), http.StatusOK, "another key")
			} else {
				session(t, p, bob)
			}
		})
	}
}

// APIKeyHeader is the per-client Arcane key header.
func APIKeyHeader() string { return "X-Arcane-API-Key" }

// TestRateLimit_BatchSpendsOnePerRequest: on protocol 2025-03-26, which
// allows batches, a batch spends one token per request it holds.
func TestRateLimit_BatchSpendsOnePerRequest(t *testing.T) {
	f := fake(t)
	cfg := config(f)
	cfg.Extra = map[string]string{"ARCANE_MCP_HTTP_RATE_LIMIT_RPS": "0.001", "ARCANE_MCP_HTTP_RATE_LIMIT_BURST": "2"}
	p := startStateless(t, cfg)
	h := map[string]string{"MCP-Protocol-Version": "2025-03-26"}
	batch := "[" + listCall(1, "") + "," + listCall(2, "") + "," + listCall(3, "") + "]"
	r := do(t, http.MethodPost, p.URL, batch, h)
	if r.Status != http.StatusTooManyRequests || r.errorCode() != -42900 || !strings.Contains(r.Body, "batch holds more requests") {
		t.Fatalf("a batch of 3 with a burst of 2: %d %s", r.Status, r.Body)
	}
	expectStatus(t, do(t, http.MethodPost, p.URL, "["+listCall(1, "")+","+listCall(2, "")+"]", h), http.StatusOK, "a batch of 2")
	expectStatus(t, do(t, http.MethodPost, p.URL, listCall(4, ""), h), http.StatusTooManyRequests, "a call after the batch spent the burst")
}

// TestRateLimit_BatchesCannotHideRequests: requests disguised from a count
// that reads JSON unlike the SDK (keys in another case, data after the
// batch, blanks before it) still spend their tokens.
func TestRateLimit_BatchesCannotHideRequests(t *testing.T) {
	f := fake(t)
	cfg := config(f)
	cfg.Extra = map[string]string{"ARCANE_MCP_HTTP_RATE_LIMIT_RPS": "0.001", "ARCANE_MCP_HTTP_RATE_LIMIT_BURST": "1"}
	p := startStateless(t, cfg)
	h := map[string]string{"MCP-Protocol-Version": "2025-03-26"}
	calls := func(extra string) string {
		out := make([]string, 20)
		for i := range out {
			out[i] = strings.TrimSuffix(listCall(i+1, ""), "}") + extra + "}"
		}
		return "[" + strings.Join(out, ",") + "]"
	}
	for name, body := range map[string]string{
		"keys in another case":    calls(`,"Method":"","ID":null`),
		"data after the batch":    calls("") + " x",
		"blanks before the batch": strings.Repeat(" ", 5000) + calls(""),
	} {
		if r := do(t, http.MethodPost, p.URL, body, h); r.Status != http.StatusTooManyRequests || r.errorCode() != -42900 {
			t.Errorf("%s: %d %.300s", name, r.Status, r.Body)
		}
	}
	if n := len(f.Requests()); n != 0 {
		t.Errorf("%d calls reached Arcane", n)
	}
}
