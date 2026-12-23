// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/config"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
	"github.com/jmrplens/arcane-mcp/v3/internal/wiring"
)

// TestNewDeps_OperatorLogin_NeverLentToAClientsKey: the operator's login
// goes only with the operator's key, never in apikey mode over HTTP (every
// key is then a client's Bearer, even one equal to the configured key, for a
// Config built in code that Load would have refused) and never with several
// instances over HTTP. In token mode a client that sends the operator's key
// gets what a client that sends none gets (see configuration.md, HTTP
// authentication).
func TestNewDeps_OperatorLogin_NeverLentToAClientsKey(t *testing.T) {
	home := config.Instance{Name: "home", URL: "http://home", APIKey: "home-op", EnvironmentID: "0"}
	lab := config.Instance{Name: "lab", URL: "http://lab", APIKey: "lab-op", EnvironmentID: "0"}
	single := func(mode string) *config.Config {
		return &config.Config{ArcaneURL: "http://arcane", APIKey: "operator", Username: "admin", Password: "pw", HTTPAuth: mode}
	}
	several := func(mode string) *config.Config {
		return &config.Config{Username: "admin", Password: "pw", HTTPAuth: mode, Instances: []config.Instance{home, lab}}
	}
	tests := []struct {
		name     string
		cfg      *config.Config
		inst     config.Instance // zero: instancesOf(cfg)[0]
		key      string
		overHTTP bool
		want     bool
	}{
		{name: "apikey mode, the configured key as a Bearer", cfg: single(config.HTTPAuthAPIKey), key: "operator", overHTTP: true},
		{name: "apikey mode, another key", cfg: single(config.HTTPAuthAPIKey), key: "alice", overHTTP: true},
		// newDeps cannot tell the operator's key in X-Arcane-API-Key from
		// no key (the default key): keyOf resolves both to it.
		{name: "token mode, the operator's key in the header or no key", cfg: single(config.HTTPAuthToken), key: "operator", overHTTP: true, want: true},
		{name: "token mode, a client's own key", cfg: single(config.HTTPAuthToken), key: "alice", overHTTP: true},
		{name: "mode unset is token", cfg: single(""), key: "operator", overHTTP: true, want: true},
		{
			name: "token mode, no key and no configured key: the login alone",
			cfg:  &config.Config{ArcaneURL: "http://arcane", Username: "admin", Password: "pw"}, key: "", overHTTP: true, want: true,
		},
		{name: "several instances, apikey mode, an instance's key", cfg: several(config.HTTPAuthAPIKey), inst: home, key: "home-op", overHTTP: true},
		{name: "several instances, token mode, an instance's key", cfg: several(config.HTTPAuthToken), inst: lab, key: "lab-op", overHTTP: true},
		{name: "several instances, token mode, a client's key", cfg: several(config.HTTPAuthToken), inst: home, key: "alice", overHTTP: true},
		{name: "stdio ignores the HTTP auth mode", cfg: single(config.HTTPAuthAPIKey), key: "operator", want: true},
		{name: "stdio serving one of several instances", cfg: several(config.HTTPAuthToken), inst: home, key: "home-op", want: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			inst := tt.inst
			if inst.URL == "" {
				inst = instancesOf(tt.cfg)[0]
			}
			deps, err := newDeps(tt.cfg, inst, tt.key, tt.overHTTP, nil)
			if err != nil {
				t.Fatal(err)
			}
			if got := deps.Client.HasSession(); got != tt.want {
				t.Fatalf("login lent = %v, want %v", got, tt.want)
			}
		})
	}
}

// loginArcane is a fake Arcane that knows some API keys (GET /api/auth/me
// answers 200 for them, 401 for others), records every session login by
// username and every logout by its credential, and answers the container
// list to anything else.
type loginArcane struct {
	srv   *httptest.Server
	valid map[string]bool

	mu     sync.Mutex
	events []string
}

func newLoginArcane(t *testing.T, valid ...string) *loginArcane {
	t.Helper()
	f := &loginArcane{valid: map[string]bool{}}
	for _, k := range valid {
		f.valid[k] = true
	}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if answerVersion(t, w, r) {
			return
		}
		key := r.Header.Get("X-API-Key")
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/auth/login":
			var body struct{ Username, Password string }
			_ = json.NewDecoder(r.Body).Decode(&body)
			f.record("login " + body.Username)
			_, _ = io.WriteString(w, `{"success":true,"data":{"status":"authenticated","token":"session-token"}}`)
		case "/api/auth/logout":
			f.record("logout key=" + key + " bearer=" + strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
			_, _ = io.WriteString(w, `{"success":true,"data":{"message":"Logged out"}}`)
		case "/api/auth/me":
			if !f.valid[key] {
				w.Header().Set("Content-Type", "application/problem+json")
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = io.WriteString(w, `{"title":"Unauthorized","status":401}`)
				return
			}
			_, _ = io.WriteString(w, `{"success":true,"data":{"id":"u1","username":"alice"}}`)
		default:
			f.record("list key=" + key)
			_, _ = io.WriteString(w, `{"success":true,"data":[{"id":"c1"}]}`)
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *loginArcane) record(e string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.events = append(f.events, e)
}

func (f *loginArcane) seen() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.events...)
}

// writableHTTPServer is httpServer with every action (auth.logout writes).
func writableHTTPServer(t *testing.T, cfg *config.Config) *httptest.Server {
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
	t.Cleanup(func() {
		release()
		srv.Close()
	})
	return srv
}

// logout calls auth.logout, which sends the server's session when it has a
// login (logging in first) and nothing otherwise: the observable trace of
// whether the pooled server was built with the operator's login.
func logout(t *testing.T, cs *mcp.ClientSession) {
	t.Helper()
	res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{
		Name:      "arcane_execute_action",
		Arguments: map[string]any{"action": "auth.logout"},
	})
	if err != nil {
		t.Fatalf("CallTool: %v", err)
	}
	if res.IsError {
		t.Fatalf("auth.logout failed: %+v", res.Content)
	}
}

// TestHTTPHandler_APIKeyMode_PooledServersNeverGetTheLogin: the pool keeps
// one server per instance and key, and the first request of a key decides
// how it is built. In apikey mode none is built with the operator's login,
// whichever client comes first, the one whose Bearer equals the configured
// key included (a Config built in code; Load refuses a key or a login in
// apikey mode).
func TestHTTPHandler_APIKeyMode_PooledServersNeverGetTheLogin(t *testing.T) {
	for _, order := range [][]string{{"operator", "alice", "operator"}, {"alice", "operator", "alice"}} {
		t.Run(strings.Join(order, ","), func(t *testing.T) {
			arcane := newLoginArcane(t, "operator", "alice")
			cfg := apikeyConfig(arcane.srv.URL)
			cfg.APIKey, cfg.Username, cfg.Password = "operator", "admin", "pw"
			srv := writableHTTPServer(t, cfg)
			for _, key := range order {
				cs, err := connectHTTP(t, srv.URL, http.Header{"Authorization": {"Bearer " + key}})
				if err != nil {
					t.Fatalf("connect as %s: %v", key, err)
				}
				logout(t, cs)
			}
			got := arcane.seen()
			if slices.ContainsFunc(got, func(e string) bool {
				return strings.HasPrefix(e, "login ") || strings.Contains(e, "bearer=session-token")
			}) {
				t.Fatalf("a pooled server used the operator's login: %q", got)
			}
			if n := len(got); n != len(order) {
				t.Fatalf("Arcane saw %q, want %d anonymous logouts", got, len(order))
			}
		})
	}
}

// TestHTTPHandler_TokenMode_PoolSharesTheOperatorsServerOnly: in token mode
// the operator's key in X-Arcane-API-Key and no key at all run on one
// server, which has the login (it logs in once for both), while two clients'
// keys run on servers of their own, without it.
func TestHTTPHandler_TokenMode_PoolSharesTheOperatorsServerOnly(t *testing.T) {
	arcane := newLoginArcane(t)
	cfg := &config.Config{ArcaneURL: arcane.srv.URL, APIKey: "operator", Username: "admin", Password: "pw", EnvironmentID: "0", Timeout: 5 * time.Second}
	srv := writableHTTPServer(t, cfg)
	for _, h := range []http.Header{
		{wiring.APIKeyHeader: {"alice"}},
		{wiring.APIKeyHeader: {"operator"}},
		{},
		{wiring.APIKeyHeader: {"bob"}},
	} {
		cs, err := connectHTTP(t, srv.URL, h)
		if err != nil {
			t.Fatalf("connect %v: %v", h, err)
		}
		logout(t, cs)
		callList(t, cs)
	}
	want := []string{
		"logout key= bearer=", "list key=alice",
		"login admin", "logout key= bearer=session-token", "list key=operator",
		// The same server: its session is reused, no second login.
		"logout key= bearer=session-token", "list key=operator",
		"logout key= bearer=", "list key=bob",
	}
	if got := arcane.seen(); !slices.Equal(got, want) {
		t.Fatalf("Arcane saw\n%q\nwant\n%q", got, want)
	}
}

// TestHTTPHandler_SeveralInstances_LoginNeverSent: a Config built in code
// with several instances and a login (Load refuses it) never sends the login
// to any instance, and an instance with no key of its own refuses a request
// that brings none rather than serve it without credentials.
func TestHTTPHandler_SeveralInstances_LoginNeverSent(t *testing.T) {
	home, lab := newLoginArcane(t), newLoginArcane(t)
	cfg := &config.Config{
		Timeout: 5 * time.Second, Username: "admin", Password: "pw",
		Instances: []config.Instance{
			{Name: "home", URL: home.srv.URL, APIKey: "home-op", EnvironmentID: "0"},
			{Name: "lab", URL: lab.srv.URL, EnvironmentID: "0"},
		},
	}
	srv := writableHTTPServer(t, cfg)
	cs, err := connectHTTP(t, srv.URL, http.Header{wiring.InstanceHeader: {"home"}})
	if err != nil {
		t.Fatal(err)
	}
	logout(t, cs)
	if got := home.seen(); !slices.Equal(got, []string{"logout key= bearer="}) {
		t.Fatalf("home saw %q", got)
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, srv.URL+"/mcp",
		strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"t"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set(wiring.InstanceHeader, "lab")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), "no Arcane credential") {
		t.Fatalf("lab without a credential: %d %s", resp.StatusCode, body)
	}
	if got := lab.seen(); len(got) != 0 {
		t.Fatalf("lab saw %q", got)
	}
}

// TestNewDeps_CredentialSource: the 401 hint names the credential a server
// sends: a client's Bearer in apikey mode over HTTP, a client's
// X-Arcane-API-Key in token mode when it is not the instance's configured
// key, the operator's otherwise (and always on stdio).
func TestNewDeps_CredentialSource(t *testing.T) {
	home := config.Instance{Name: "home", URL: "http://home", APIKey: "home-op", EnvironmentID: "0"}
	lab := config.Instance{Name: "lab", URL: "http://lab", APIKey: "lab-op", EnvironmentID: "0"}
	single := func(mode string) *config.Config {
		return &config.Config{ArcaneURL: "http://arcane", APIKey: "operator", HTTPAuth: mode}
	}
	several := &config.Config{HTTPAuth: config.HTTPAuthToken, Instances: []config.Instance{home, lab}}
	tests := []struct {
		name     string
		cfg      *config.Config
		inst     config.Instance // zero: instancesOf(cfg)[0]
		key      string
		overHTTP bool
		want     toolutil.CredentialSource
	}{
		{name: "apikey mode, another key", cfg: single(config.HTTPAuthAPIKey), key: "alice", overHTTP: true, want: toolutil.CredentialClientBearer},
		{name: "apikey mode, the configured key as a Bearer", cfg: single(config.HTTPAuthAPIKey), key: "operator", overHTTP: true, want: toolutil.CredentialClientBearer},
		{name: "token mode, a client's own key", cfg: single(config.HTTPAuthToken), key: "alice", overHTTP: true, want: toolutil.CredentialClientHeader},
		{name: "token mode, the configured key or none", cfg: single(config.HTTPAuthToken), key: "operator", overHTTP: true, want: toolutil.CredentialOperator},
		{name: "mode unset is token", cfg: single(""), key: "alice", overHTTP: true, want: toolutil.CredentialClientHeader},
		{name: "token mode, login only", cfg: &config.Config{ArcaneURL: "http://arcane", Username: "admin", Password: "pw"}, key: "", overHTTP: true, want: toolutil.CredentialOperator},
		{name: "several instances, the instance's key", cfg: several, inst: lab, key: "lab-op", overHTTP: true, want: toolutil.CredentialOperator},
		{name: "several instances, another instance's key", cfg: several, inst: lab, key: "home-op", overHTTP: true, want: toolutil.CredentialClientHeader},
		{name: "stdio in apikey mode", cfg: single(config.HTTPAuthAPIKey), key: "operator", want: toolutil.CredentialOperator},
		{name: "stdio with an unexpected key", cfg: single(config.HTTPAuthToken), key: "alice", want: toolutil.CredentialOperator},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			inst := tt.inst
			if inst.URL == "" {
				inst = instancesOf(tt.cfg)[0]
			}
			deps, err := newDeps(tt.cfg, inst, tt.key, tt.overHTTP, nil)
			if err != nil {
				t.Fatal(err)
			}
			if deps.Credential != tt.want {
				t.Fatalf("Credential = %q, want %q", deps.Credential, tt.want)
			}
		})
	}
}

// TestHTTPHandler_Unauthorized_HintNamesTheClientsCredential: over HTTP a
// 401 from Arcane names the credential the client sent, not the server's
// ARCANE_API_KEY, in both authentication modes.
func TestHTTPHandler_Unauthorized_HintNamesTheClientsCredential(t *testing.T) {
	// Arcane knows alice's key (the apikey-mode gate's check passes) but
	// refuses every other request.
	arcane := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/auth/me" && r.Header.Get("X-API-Key") == "alice" {
			_, _ = io.WriteString(w, `{"success":true,"data":{"id":"u1","username":"alice"}}`)
			return
		}
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"title":"Unauthorized","status":401}`)
	}))
	t.Cleanup(arcane.Close)
	token := &config.Config{ArcaneURL: arcane.URL, APIKey: "operator", EnvironmentID: "0", Timeout: 5 * time.Second}
	tests := []struct {
		name    string
		cfg     *config.Config
		header  http.Header
		want    string
		notWant string
	}{
		{"token mode, the client's key", token, http.Header{wiring.APIKeyHeader: {"alice"}}, "X-Arcane-API-Key header", "Check ARCANE_API_KEY"},
		{"token mode, no key", token, http.Header{}, "Check ARCANE_API_KEY", "X-Arcane-API-Key"},
		{"apikey mode", apikeyConfig(arcane.URL), http.Header{"Authorization": {"Bearer alice"}}, "Authorization Bearer token", "Check ARCANE_API_KEY"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cs, err := connectHTTP(t, httpServer(t, tt.cfg, wiring.Options{}).URL, tt.header)
			if err != nil {
				t.Fatal(err)
			}
			res := callList(t, cs)
			var b strings.Builder
			for _, c := range res.Content {
				if tc, ok := c.(*mcp.TextContent); ok {
					b.WriteString(tc.Text)
				}
			}
			text := b.String()
			if !res.IsError || !strings.Contains(text, tt.want) || strings.Contains(text, tt.notWant) {
				t.Fatalf("result = %q, want an error with %q and without %q", text, tt.want, tt.notWant)
			}
		})
	}
}
