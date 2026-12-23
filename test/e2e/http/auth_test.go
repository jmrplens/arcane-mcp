// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build httpe2e

package httpe2e

import (
	"context"
	"maps"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/test/e2e/harness"
)

// TestAuth_BearerToken checks ARCANE_MCP_HTTP_TOKEN in token mode (apikey
// mode is in authmode_test.go): /mcp refuses every method without
// "Bearer <token>" (the scheme in any case) with a 401 whose body is a JSON-RPC
// error (code -40100, null id: the body is not read before authentication) and a
// WWW-Authenticate challenge, accepts it, and /healthz stays open (probes
// carry no token).
func TestAuth_BearerToken(t *testing.T) {
	const token = "httpe2e-token"
	f := fake(t)
	cfg := config(f)
	cfg.HTTPToken = token
	// Fifteen wrong tokens from one address follow: without this the
	// auth-failure budget (covered by TestAuthBudget_* in authmode_test.go)
	// would answer the later ones 429.
	cfg.Extra = map[string]string{"ARCANE_MCP_HTTP_AUTH_MAX_FAILURES": "0"}
	p := start(t, cfg)

	for _, tc := range []struct {
		name, auth string
	}{
		{"missing", ""},
		{"wrong token", "Bearer nope"},
		{"no scheme", token},
		{"basic scheme", "Basic " + token},
		{"another scheme spelled like it", "Bearertoken " + token},
		{"token with suffix", "Bearer " + token + "x"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, method := range []string{http.MethodPost, http.MethodGet, http.MethodDelete} {
				checkUnauthorized(t, p.URL, method, tc.auth, token)
			}
		})
	}
	if n := len(f.Requests()); n != 0 {
		t.Errorf("refused requests reached Arcane (%d)", n)
	}

	t.Run("accepted", func(t *testing.T) {
		auth := map[string]string{"Authorization": "Bearer " + token}
		// The scheme is case-insensitive (RFC 9110 section 11.1).
		session(t, p, map[string]string{"Authorization": "bearer " + token})
		id := session(t, p, auth)
		if r := do(t, http.MethodPost, p.URL, listCall(2, ""), withSession(auth, id)); r.result() == nil || r.result()["isError"] == true {
			t.Errorf("a call with the token: %d %s", r.Status, r.Body)
		}
		// The session ID alone is not a credential.
		if r := do(t, http.MethodPost, p.URL, listCall(3, ""), withSession(nil, id)); r.Status != http.StatusUnauthorized {
			t.Errorf("a call on the session without the token: %d %s", r.Status, r.Body)
		}
	})
	t.Run("sdk-client", func(t *testing.T) {
		rc := connect(t, p, "dynamic", http.Header{"Authorization": {"Bearer " + token}})
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if res, err := rc.Call(ctx, "container.list", nil, false); err != nil || res.IsError {
			t.Errorf("SDK client with the token: %v %+v", err, res)
		}
	})
	t.Run("healthz-open", func(t *testing.T) {
		if r := do(t, http.MethodGet, p.Base+"/healthz", "", nil); r.Status != http.StatusOK || r.Body != "ok\n" {
			t.Errorf("/healthz without a token: %d %q", r.Status, r.Body)
		}
	})
}

// checkUnauthorized sends method with Authorization auth and requires the
// token refusal: 401, a Bearer challenge, a JSON-RPC error -40100 with a
// null id (the body of an unauthenticated request is never read), no
// session, and no echo of the token.
func checkUnauthorized(t *testing.T, url, method, auth, token string) {
	t.Helper()
	body := ""
	var wantID any
	if method == http.MethodPost {
		body = initBody()
	}
	r := do(t, method, url, body, map[string]string{"Authorization": auth})
	if r.Status != http.StatusUnauthorized || r.errorCode() != -40100 || r.Header.Get("WWW-Authenticate") != "Bearer" || r.Header.Get("Mcp-Session-Id") != "" {
		t.Errorf("%s with Authorization %q: %d %v %q", method, auth, r.Status, r.Header, r.Body)
	}
	if len(r.Messages) != 1 || r.Messages[0]["id"] != wantID || strings.Contains(r.Body, token) {
		t.Errorf("%s: messages %v, body %q", method, r.Messages, r.Body)
	}
}

// TestAuth_NoTokenConfigured checks the default: without
// ARCANE_MCP_HTTP_TOKEN the endpoint is open and ignores Authorization.
func TestAuth_NoTokenConfigured(t *testing.T) {
	f := fake(t)
	p := start(t, config(f))
	id := session(t, p, map[string]string{"Authorization": "Bearer anything"})
	if r := do(t, http.MethodPost, p.URL, listCall(2, ""), withSession(nil, id)); r.result() == nil {
		t.Errorf("open endpoint: %d %s", r.Status, r.Body)
	}
}

// TestAuth_PerClientArcaneKey checks X-Arcane-API-Key: each client's own
// key reaches Arcane instead of the server's, a server with no credential
// of its own refuses a client that brings none, and a per-client key is
// never mixed with the operator's session login.
func TestAuth_PerClientArcaneKey(t *testing.T) {
	f := fake(t)
	alice := map[string]string{"X-Arcane-API-Key": clientKeyA}
	t.Run("client-key-wins", func(t *testing.T) {
		p := start(t, config(f))
		if got := arcaneKeyOf(t, f, p, alice); got != clientKeyA {
			t.Errorf("Arcane saw key %q, want the client's", got)
		}
		if got := arcaneKeyOf(t, f, p, nil); got != testKey {
			t.Errorf("without a client key Arcane saw %q, want the server's", got)
		}
	})
	t.Run("no-credential-anywhere", func(t *testing.T) {
		p := start(t, harness.ServerConfig{ArcaneURL: f.URL})
		r := do(t, http.MethodPost, p.URL, initBody(), nil)
		if r.Status != http.StatusBadRequest || r.Header.Get("Mcp-Session-Id") != "" {
			t.Errorf("initialize with no key anywhere: %d %q, want 400", r.Status, r.Body)
		}
		bob := map[string]string{"X-Arcane-API-Key": clientKeyB}
		if got := arcaneKeyOf(t, f, p, bob); got != clientKeyB {
			t.Errorf("Arcane saw key %q, want the client's", got)
		}
	})
	t.Run("never-mixed-with-the-operator-session", func(t *testing.T) {
		p := start(t, harness.ServerConfig{ArcaneURL: f.URL, Username: f.Username, Password: f.Password})
		logins := f.Logins()
		if got := arcaneKeyOf(t, f, p, alice); got != clientKeyA {
			t.Errorf("Arcane saw key %q, want the client's", got)
		}
		if f.Logins() != logins {
			t.Errorf("a client with its own key made the server log in as the operator")
		}
		// A client without a key uses the operator's session.
		before := len(f.Requests())
		if got := arcaneKeyOf(t, f, p, nil); got != "" {
			t.Errorf("an operator-session request carried the API key %q", got)
		}
		for _, r := range f.Requests()[before:] {
			if !strings.HasPrefix(r.Path, "/api/auth/") && r.Bearer == "" {
				t.Errorf("an operator-session request carried no bearer: %+v", r)
			}
		}
	})
}

// arcaneKeyOf opens a session with header, calls container.list on it and
// returns the X-API-Key of the one Arcane request it made (logins aside).
func arcaneKeyOf(t *testing.T, f *harness.FakeArcane, p *harness.Process, header map[string]string) string {
	t.Helper()
	id := session(t, p, header)
	before := len(f.Requests())
	r := do(t, http.MethodPost, p.URL, listCall(2, ""), withSession(header, id))
	if res := r.result(); res == nil || res["isError"] == true {
		t.Fatalf("container.list: %d %s", r.Status, r.Body)
	}
	var calls []harness.FakeRequest
	for _, req := range f.Requests()[before:] {
		if !strings.HasPrefix(req.Path, "/api/auth/") {
			calls = append(calls, req)
		}
	}
	if len(calls) != 1 {
		t.Fatalf("Arcane saw %+v", calls)
	}
	return calls[0].APIKey
}

// TestOrigin_HostHeaderAndCrossOrigin checks the request-origin checks. The
// SDK's DNS-rebinding guard answers 403 to a request reaching the loopback
// listener with a non-loopback Host. A cross-origin browser request
// (Sec-Fetch-Site, or an Origin naming another host) is refused with a
// JSON-RPC 403 on every method unless ARCANE_MCP_HTTP_TRUSTED_ORIGINS trusts
// its origin; a client that sends no Origin (every non-browser MCP client)
// is not affected.
func TestOrigin_HostHeaderAndCrossOrigin(t *testing.T) {
	f := fake(t)
	p := start(t, config(f), "--http-trusted-origins", "https://app.example")
	for _, host := range []string{"evil.example", "evil.example:80", "127.0.0.1.nip.io"} {
		r := do(t, http.MethodPost, p.URL, initBody(), map[string]string{"Host": host})
		if r.Status != http.StatusForbidden || r.Header.Get("Mcp-Session-Id") != "" {
			t.Errorf("Host %s: %d %q, want 403", host, r.Status, r.Body)
		}
	}
	for _, host := range []string{"localhost", "127.0.0.1", strings.TrimPrefix(p.Base, "http://")} {
		if r := do(t, http.MethodPost, p.URL, initBody(), map[string]string{"Host": host}); r.Status != http.StatusOK {
			t.Errorf("Host %s: %d %q, want 200", host, r.Status, r.Body)
		}
	}
	id := session(t, p, nil)
	for _, tc := range []struct {
		name   string
		header map[string]string
		status int
	}{
		{"cross-site", map[string]string{"Origin": "https://evil.example", "Sec-Fetch-Site": "cross-site"}, http.StatusForbidden},
		{"foreign Origin without Sec-Fetch-Site", map[string]string{"Origin": "https://evil.example"}, http.StatusForbidden},
		{"same origin", map[string]string{"Origin": p.Base, "Sec-Fetch-Site": "same-origin"}, http.StatusOK},
		{"trusted origin", map[string]string{"Origin": "https://app.example", "Sec-Fetch-Site": "cross-site"}, http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) { checkOrigin(t, p.URL, id, tc.header, tc.status) })
	}
	// A trusted origin's preflight is answered with what a browser needs.
	pre := do(t, http.MethodOptions, p.URL, "", map[string]string{"Origin": "https://app.example", "Access-Control-Request-Method": "POST", "Content-Type": ""})
	if pre.Status != http.StatusNoContent || pre.Header.Get("Access-Control-Allow-Origin") != "https://app.example" ||
		!strings.Contains(pre.Header.Get("Access-Control-Allow-Headers"), "Mcp-Session-Id") {
		t.Errorf("preflight: %d %v", pre.Status, pre.Header)
	}
	// The session survived it all.
	if r := do(t, http.MethodPost, p.URL, listCall(2, ""), withSession(nil, id)); r.result() == nil {
		t.Errorf("the session after the refusals: %d %s", r.Status, r.Body)
	}
}

// checkOrigin initializes with header and requires status; a refusal must
// be a JSON-RPC 403 that opens no session, and must guard the session's
// event stream and DELETE as well.
func checkOrigin(t *testing.T, url, id string, header map[string]string, status int) {
	t.Helper()
	r := do(t, http.MethodPost, url, initBody(), header)
	if r.Status != status {
		t.Fatalf("initialize: %d %q, want %d", r.Status, r.Body, status)
	}
	if status != http.StatusForbidden {
		return
	}
	if r.errorCode() != -40300 || r.Header.Get("Mcp-Session-Id") != "" {
		t.Errorf("refusal %q", r.Body)
	}
	get := do(t, http.MethodGet, url, "", withSession(mergeHeader(header, map[string]string{"Accept": "text/event-stream"}), id))
	del := do(t, http.MethodDelete, url, "", withSession(header, id))
	if get.Status != http.StatusForbidden || del.Status != http.StatusForbidden {
		t.Errorf("GET %d, DELETE %d", get.Status, del.Status)
	}
}

// mergeHeader returns a with b's entries over it.
func mergeHeader(a, b map[string]string) map[string]string {
	out := map[string]string{}
	maps.Copy(out, a)
	maps.Copy(out, b)
	return out
}
