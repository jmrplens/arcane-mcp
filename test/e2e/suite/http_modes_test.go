// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"context"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/test/e2e/harness"
)

// The HTTP deployment modes against the live estate (D23, D24,
// D28, D32, D56): one carriage scenario per mode, each starting the real
// binary over Streamable HTTP with that mode's settings (whatever
// E2E_TRANSPORT the run uses, since the mode is the point) and calling
// actions through it on the dynamic surface. The calls go into the ledger
// under each scenario's name, and `audit_e2e_coverage` requires every one of
// these Test functions in the suite (-static) and calls of each in the
// record (-check-record): see cmd/audit_e2e_coverage/modes.go.
//
// In process (E2E_TRANSPORT=inproc) there is no binary, so they skip.

// modeSurface is the surface the mode scenarios call through: the modes
// are about the HTTP carriage, which is the same on every surface.
const modeSurface = "dynamic"

// modeStartWait bounds a mode server's start.
const modeStartWait = 30 * time.Second

// modeBinary is the binary under test, or a skip in process.
func modeBinary(t *testing.T) (bin, workdir string) {
	t.Helper()
	if launcher == nil {
		// Through T's Skip, which keeps the reason for the skip gate.
		(&T{T: t}).Skip("the HTTP modes run the binary (E2E_TRANSPORT stdio or http), not the in-process server")
	}
	return launcher.Binary(), launcher.Workdir()
}

// modeManager is a manager of the estate.
func modeManager(t *testing.T, name string) harness.Manager {
	t.Helper()
	m, err := estate.Manager(name)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// modeStart starts the binary over HTTP with cfg; the cleanup stops it and
// requires a clean exit.
func modeStart(t *testing.T, cfg harness.ServerConfig) *harness.Process {
	t.Helper()
	bin, dir := modeBinary(t)
	ctx, cancel := context.WithTimeout(context.Background(), modeStartWait)
	defer cancel()
	p, err := harness.StartHTTP(ctx, bin, dir, cfg)
	if err != nil {
		t.Fatal(err)
	}
	modeStopAtEnd(t, p)
	return p
}

// modeStopAtEnd stops p when t ends, logging its stderr if t failed.
func modeStopAtEnd(t *testing.T, p *harness.Process) {
	t.Helper()
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("arcane-mcp stderr:\n%s", tail(p.Stderr(), 8000))
		}
		if err := p.Stop(15 * time.Second); err != nil {
			t.Errorf("stop: %v", err)
		}
	})
}

// tail is the last n bytes of s.
func tail(s string, n int) string {
	if len(s) > n {
		return "..." + s[len(s)-n:]
	}
	return s
}

// modeSession opens a session on p and wraps it as a scenario on envID of
// manager mgr, so its calls go into the ledger under t's name.
func modeSession(t *testing.T, p *harness.Process, s harness.HTTPSession, env Env) *T {
	t.Helper()
	mgr := modeManager(t, env.Manager)
	envID, err := mgr.EnvironmentID(env.Role)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	t.Cleanup(cancel)
	rc, err := harness.ConnectHTTPSession(ctx, p, modeSurface, s)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := rc.Close(); closeErr != nil {
			t.Errorf("close: %v", closeErr)
		}
	})
	t.Cleanup(func() { ledger.testDone(t) })
	return &T{T: t, Surface: modeSurface, caller: rc.Caller, audit: rc.Audit(), env: env, envID: envID, ctx: ctx}
}

// modeInitialize POSTs an initialize with header to p's endpoint, as a
// client does before it has a session, and returns the HTTP status.
func modeInitialize(t *testing.T, client *http.Client, url string, header http.Header) int {
	t.Helper()
	status, _ := modeInitializeBody(t, client, url, header)
	return status
}

// modeInitializeBody is modeInitialize with the answer's body.
func modeInitializeBody(t *testing.T, client *http.Client, url string, header http.Header) (status int, body string) {
	t.Helper()
	request := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"arcane-mcp-e2e","version":"test"}}}`
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, strings.NewReader(request))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	for k, vs := range header {
		for _, v := range vs {
			req.Header.Add(k, v)
		}
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("initialize: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("initialize: %v", err)
	}
	return resp.StatusCode, string(raw)
}

// modeNoCredential fails unless cfg gives the server no Arcane credential
// of its own, so a call that answers as a user answers as the client's key.
func modeNoCredential(t *testing.T, cfg harness.ServerConfig) {
	t.Helper()
	for _, kv := range cfg.Environ() {
		for _, name := range []string{"ARCANE_API_KEY=", "ARCANE_USERNAME=", "ARCANE_PASSWORD="} {
			if strings.HasPrefix(kv, name) {
				t.Fatalf("the server's environment carries %s...: the scenario must prove the client's key alone", name)
			}
		}
	}
}

// modeUser is the username auth.me answers through t.
func modeUser(t *T) string {
	t.Helper()
	return Str(t.Must("auth.me", nil), "username")
}

// modeEnvironments is the IDs environment.list answers through t.
func modeEnvironments(t *T) []string {
	t.Helper()
	var ids []string
	for _, e := range Items(t.Must("environment.list", map[string]any{"limit": 100})) {
		ids = append(ids, Str(e, "id"))
	}
	slices.Sort(ids)
	return ids
}

// bearer is an Authorization header with key.
func bearer(key string) http.Header { return http.Header{"Authorization": {"Bearer " + key}} }

// TestHTTPMode_APIKey: ARCANE_MCP_HTTP_AUTH=apikey against manager a. The
// Bearer is the estate's real API key, checked against Arcane, and the
// calls answer as its user; a key Arcane does not know is refused with 401,
// and refused keys are counted per client address: past
// ARCANE_MCP_HTTP_AUTH_MAX_FAILURES the next attempt is 429 (D24).
func TestHTTPMode_APIKey(t *testing.T) {
	a := modeManager(t, harness.ManagerA)
	cfg := harness.ServerConfig{ArcaneURL: a.BaseURL, Extra: map[string]string{
		"ARCANE_MCP_HTTP_AUTH": "apikey", "ARCANE_MCP_HTTP_AUTH_MAX_FAILURES": "2",
	}}
	modeNoCredential(t, cfg)
	p := modeStart(t, cfg)
	st := modeSession(t, p, harness.HTTPSession{Header: bearer(a.APIKey)}, Local)
	if got := modeUser(st); got != a.Username {
		t.Fatalf("auth.me through the apikey session = %q, want %q", got, a.Username)
	}
	st.Must("container.list", map[string]any{"limit": 1})

	bad := bearer("arc_mcpe2e_not_a_key_" + runID)
	for i, want := range []int{http.StatusUnauthorized, http.StatusUnauthorized, http.StatusTooManyRequests} {
		if got := modeInitialize(t, http.DefaultClient, p.URL, bad); got != want {
			t.Fatalf("unknown key, attempt %d: HTTP %d, want %d", i+1, got, want)
		}
	}
	if !strings.Contains(p.Stderr(), "apikey") {
		t.Errorf("no apikey mode in the startup log:\n%s", tail(p.Stderr(), 4000))
	}
}

// TestHTTPMode_Instances: one server with ARCANE_URL=a=...,b=... and a key
// per instance (D28). X-Arcane-URL routes a session to its manager, which
// environment.list shows (manager a has its agent environments, manager b
// only its local one); a missing header is 400 and an unlisted name 403.
func TestHTTPMode_Instances(t *testing.T) {
	a, b := modeManager(t, harness.ManagerA), modeManager(t, harness.ManagerB)
	p := modeStart(t, harness.ServerConfig{
		ArcaneURL: "a=" + a.BaseURL + ",b=" + b.BaseURL,
		APIKey:    "a=" + a.APIKey + ",b=" + b.APIKey,
	})
	onA := modeSession(t, p, harness.HTTPSession{Header: http.Header{"X-Arcane-URL": {"a"}}}, Local)
	onB := modeSession(t, p, harness.HTTPSession{Header: http.Header{"X-Arcane-URL": {b.BaseURL}}}, BLocal)
	envA, envB := modeEnvironments(onA), modeEnvironments(onB)
	agent, err := a.EnvironmentID(harness.RoleAgent)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(envA, agent) || slices.Contains(envB, agent) || slices.Equal(envA, envB) {
		t.Fatalf("environment.list: instance a %v, instance b %v; a's agent environment %s must be a's only", envA, envB, agent)
	}
	for _, tc := range []struct {
		name   string
		header http.Header
		want   int
	}{
		{"no X-Arcane-URL", nil, http.StatusBadRequest},
		{"an unlisted instance", http.Header{"X-Arcane-URL": {"c"}}, http.StatusForbidden},
	} {
		if got := modeInitialize(t, http.DefaultClient, p.URL, tc.header); got != tc.want {
			t.Errorf("%s: HTTP %d, want %d", tc.name, got, tc.want)
		}
	}
}

// TestHTTPMode_Endpoint: no ARCANE_URL, so endpoint mode (D56): the client
// names manager a in X-Arcane-URL and brings its key, which manager a
// checks, and the calls go there as its user. The network allowlist
// (loopback, where the estate publishes its managers) admits it and refuses
// a private address before anything is dialed (403); manager a's key named
// with manager b is refused by b (401).
func TestHTTPMode_Endpoint(t *testing.T) {
	a, b := modeManager(t, harness.ManagerA), modeManager(t, harness.ManagerB)
	cfg := harness.ServerConfig{Extra: map[string]string{"ARCANE_MCP_HTTP_ARCANE_NETWORKS": "loopback"}}
	modeNoCredential(t, cfg)
	p := modeStart(t, cfg)
	st := modeSession(t, p, harness.HTTPSession{Header: http.Header{"X-Arcane-URL": {a.BaseURL}, "X-Arcane-API-Key": {a.APIKey}}}, Local)
	if got := modeUser(st); got != a.Username {
		t.Fatalf("auth.me through endpoint mode = %q, want %q", got, a.Username)
	}
	st.Must("container.list", map[string]any{"limit": 1})
	for _, tc := range []struct {
		name, url, body string
		want            int
	}{
		// The destination guard's refusal, not a failed dial's 503.
		{"a private address outside the allowlist", "http://192.168.255.254:3552", "X-Arcane-URL names an address this server does not connect to", http.StatusForbidden},
		{"manager a's key on manager b", b.BaseURL, "", http.StatusUnauthorized},
	} {
		h := http.Header{"X-Arcane-URL": {tc.url}, "X-Arcane-API-Key": {a.APIKey}}
		if got, body := modeInitializeBody(t, http.DefaultClient, p.URL, h); got != tc.want || !strings.Contains(body, tc.body) {
			t.Errorf("%s: HTTP %d %q, want %d with %q", tc.name, got, body, tc.want, tc.body)
		}
	}
	if logs := p.Stderr(); !strings.Contains(logs, "endpoint mode") || !strings.Contains(logs, "arcaneNetworks=loopback") {
		t.Errorf("no endpoint mode startup line:\n%s", tail(logs, 4000))
	}
}

// TestHTTPMode_Stateless: ARCANE_MCP_HTTP_STATELESS (D23): no sessions,
// each POST stands alone; calls work against manager a and the GET stream
// is 405.
func TestHTTPMode_Stateless(t *testing.T) {
	a := modeManager(t, harness.ManagerA)
	p := modeStart(t, harness.ServerConfig{ArcaneURL: a.BaseURL, APIKey: a.APIKey, Extra: map[string]string{"ARCANE_MCP_HTTP_STATELESS": "true"}})
	st := modeSession(t, p, harness.HTTPSession{MaxRetries: -1}, Local)
	if ids := modeEnvironments(st); !slices.Contains(ids, st.EnvID()) {
		t.Fatalf("environment.list = %v", ids)
	}
	st.Must("container.list", map[string]any{"limit": 1})
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.URL, http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Accept", "text/event-stream")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("GET on a stateless endpoint: HTTP %d, want 405", resp.StatusCode)
	}
}

// TestHTTPMode_TLS: HTTPS with a certificate generated for the run (D32):
// a client that trusts it calls manager a through it; plain HTTP on the
// same address gets no MCP answer.
func TestHTTPMode_TLS(t *testing.T) {
	a := modeManager(t, harness.ManagerA)
	bin, dir := modeBinary(t)
	certFile, keyFile, pool, err := harness.SelfSigned(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	client := harness.TLSClient(pool)
	ctx, cancel := context.WithTimeout(context.Background(), modeStartWait)
	defer cancel()
	p, err := harness.StartHTTPS(ctx, bin, dir, harness.ServerConfig{ArcaneURL: a.BaseURL, APIKey: a.APIKey}, certFile, keyFile, client)
	if err != nil {
		t.Fatal(err)
	}
	modeStopAtEnd(t, p)
	st := modeSession(t, p, harness.HTTPSession{Base: client.Transport}, Local)
	if ids := modeEnvironments(st); !slices.Contains(ids, st.EnvID()) {
		t.Fatalf("environment.list over TLS = %v", ids)
	}
	plain := "http" + strings.TrimPrefix(p.URL, "https")
	if got := modeInitializeErr(plain); got == http.StatusOK {
		t.Errorf("plain HTTP on the TLS listener answered %d", got)
	}
}

// modeInitializeErr is modeInitialize's status, or 0 when the request
// fails (a TLS listener drops a plain HTTP request or answers 400).
func modeInitializeErr(url string) int {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`))
	if err != nil {
		return 0
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}
