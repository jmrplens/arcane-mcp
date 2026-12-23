// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package arcane_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/netfixture"
)

// recorded is one request the fake Arcane saw.
type recorded struct {
	Method string
	Path   string
	Raw    string // escaped path
	Query  url.Values
	Header http.Header
	Body   string
}

// fakeArcane is a minimal Arcane: /api/auth/login and /api/auth/refresh issue
// tokens, every other route answers with resource().
type fakeArcane struct {
	t   *testing.T
	srv *httptest.Server

	mu       sync.Mutex
	requests []recorded
	logins   int
	refreshs int
	// valid is the access token resource routes accept; "" accepts any.
	valid string
	// next is the token sequence handed out by login/refresh.
	next []string
	// loginStatus/refreshStatus force an error status when non-zero.
	loginStatus   int
	refreshStatus int
	// loginBody and refreshBody replace the responses when set.
	loginBody   string
	refreshBody string
	// resource answers non-auth routes; nil means 200 {"success":true}.
	resource http.HandlerFunc
}

func newFake(t *testing.T) *fakeArcane {
	t.Helper()
	f := &fakeArcane{t: t}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeArcane) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	f.requests = append(f.requests, recorded{
		Method: r.Method, Path: r.URL.Path, Raw: r.URL.EscapedPath(), Query: r.URL.Query(),
		Header: r.Header.Clone(), Body: string(body),
	})
	f.mu.Unlock()
	switch r.URL.Path {
	case "/api/auth/login":
		f.mu.Lock()
		f.logins++
		status, override := f.loginStatus, f.loginBody
		f.mu.Unlock()
		if status != 0 {
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(status)
			_, _ = io.WriteString(w, `{"title":"Unauthorized","detail":"invalid credentials"}`)
			return
		}
		if override != "" {
			_, _ = io.WriteString(w, override)
			return
		}
		f.issue(w)
	case "/api/auth/refresh":
		f.mu.Lock()
		f.refreshs++
		status, override := f.refreshStatus, f.refreshBody
		f.mu.Unlock()
		if status != 0 {
			w.WriteHeader(status)
			return
		}
		if override != "" {
			_, _ = io.WriteString(w, override)
			return
		}
		f.issue(w)
	default:
		f.mu.Lock()
		valid := f.valid
		f.mu.Unlock()
		if valid != "" && r.Header.Get("X-API-Key") == "" && r.Header.Get("Authorization") != "Bearer "+valid {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if f.resource != nil {
			f.resource(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"success":true}`)
	}
}

func (f *fakeArcane) issue(w http.ResponseWriter) {
	f.mu.Lock()
	tok := "tok"
	if len(f.next) > 0 {
		tok, f.next = f.next[0], f.next[1:]
	}
	f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(map[string]any{
		"success": true,
		"data":    map[string]any{"token": tok, "refreshToken": "refresh-" + tok},
	}); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

func (f *fakeArcane) resourceRequests() []recorded {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []recorded
	for _, r := range f.requests {
		if !strings.HasPrefix(r.Path, "/api/auth/") {
			out = append(out, r)
		}
	}
	return out
}

func (f *fakeArcane) last() recorded {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.requests[len(f.requests)-1]
}

func (f *fakeArcane) counts() (logins, refreshes int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.logins, f.refreshs
}

func mustClient(t *testing.T, opts arcane.Options) *arcane.Client {
	t.Helper()
	c, err := arcane.New(opts)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return c
}

// doErr sends req and returns only its error, closing any response.
func doErr(c *arcane.Client, req arcane.Request) error {
	resp, err := c.Do(context.Background(), req)
	if resp != nil {
		_ = resp.Body.Close()
	}
	return err
}

func doOK(t *testing.T, c *arcane.Client, req arcane.Request) {
	t.Helper()
	resp, err := c.Do(context.Background(), req)
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	_ = resp.Body.Close()
}

func TestNew_InvalidOptions_ReturnsError(t *testing.T) {
	tests := []struct {
		name string
		opts arcane.Options
		want string
	}{
		{"empty URL", arcane.Options{BaseURL: "  ", APIKey: "k"}, "base URL is required"},
		{"unparsable URL", arcane.Options{BaseURL: "http://[::1", APIKey: "k"}, "parse base URL"},
		{"non-http scheme", arcane.Options{BaseURL: "ftp://arcane", APIKey: "k"}, "must be http or https"},
		{"query", arcane.Options{BaseURL: "http://arcane/?tenant=a", APIKey: "k"}, "no query or fragment"},
		{"empty query", arcane.Options{BaseURL: "http://arcane?", APIKey: "k"}, "no query or fragment"},
		{"fragment", arcane.Options{BaseURL: "http://arcane#top", APIKey: "k"}, "no query or fragment"},
		{"no credentials", arcane.Options{BaseURL: "http://arcane"}, "API key or a username and password"},
		{"username without password", arcane.Options{BaseURL: "http://arcane", Username: "u"}, "API key or a username and password"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := arcane.New(tt.opts)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want containing %q", err, tt.want)
			}
		})
	}
}

func TestNew_BaseURLWithAPISuffix_Stripped(t *testing.T) {
	tests := []struct {
		in, want string
	}{
		{"https://arcane.example.com/api", "https://arcane.example.com"},
		{"https://arcane.example.com/api/", "https://arcane.example.com"},
		{"https://arcane.example.com/", "https://arcane.example.com"},
		{"https://example.com/arcane/api", "https://example.com/arcane"},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			c := mustClient(t, arcane.Options{BaseURL: tt.in, APIKey: "k", InsecureSkipVerify: true})
			if got := c.BaseURL(); got != tt.want {
				t.Fatalf("BaseURL() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestNew_DefaultTransportReplaced_UsesOwnTransport(t *testing.T) {
	// Not parallel: it swaps a process-wide variable.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"success":true}`)
	}))
	defer srv.Close()
	replaced := roundTripperFunc(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("the replaced default transport was used")
	})
	orig := http.DefaultTransport
	http.DefaultTransport = replaced
	t.Cleanup(func() { http.DefaultTransport = orig })

	c := mustClient(t, arcane.Options{BaseURL: srv.URL, APIKey: "k", InsecureSkipVerify: true})
	resp, err := c.Do(context.Background(), arcane.Request{Path: "/x"})
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	_ = resp.Body.Close()
}

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestClient_HasSession_ReflectsCredentials(t *testing.T) {
	if mustClient(t, arcane.Options{BaseURL: "http://a", APIKey: "k"}).HasSession() {
		t.Fatal("API-key-only client reports a session")
	}
	if !mustClient(t, arcane.Options{BaseURL: "http://a", Username: "u", Password: "p"}).HasSession() {
		t.Fatal("username/password client reports no session")
	}
}

func TestURL_PathsAndQueries_Encoded(t *testing.T) {
	tests := []struct {
		name  string
		base  string
		path  string
		query url.Values
		want  string
	}{
		{"plain", "http://h", "/agents/0/containers", nil, "http://h/api/agents/0/containers"},
		{"base path", "http://h/arcane/", "/health", nil, "http://h/arcane/api/health"},
		{"escaped slash survives", "http://h", "/agents/0/images/library%2Fnginx:latest", nil, "http://h/api/agents/0/images/library%2Fnginx:latest"},
		{"escaped base and path", "http://h/a%20b", "/x/y%2Fz", nil, "http://h/a%20b/api/x/y%2Fz"},
		{"query", "http://h", "/containers", url.Values{"limit": {"5"}, "search": {"a b"}}, "http://h/api/containers?limit=5&search=a+b"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := mustClient(t, arcane.Options{BaseURL: tt.base, APIKey: "k"})
			if got := c.URL(tt.path, tt.query); got != tt.want {
				t.Fatalf("URL() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestDo_EscapedPathSegment_ReachesServerEscaped(t *testing.T) {
	f := newFake(t)
	c := mustClient(t, arcane.Options{BaseURL: f.srv.URL, APIKey: "k"})
	doOK(t, c, arcane.Request{Path: "/agents/0/images/library%2Fnginx:latest"})
	got := f.last()
	if got.Raw != "/api/agents/0/images/library%2Fnginx:latest" {
		t.Fatalf("escaped path = %q", got.Raw)
	}
	if got.Path != "/api/agents/0/images/library/nginx:latest" {
		t.Fatalf("decoded path = %q", got.Path)
	}
}

func TestDo_APIKey_SendsHeadersAndBody(t *testing.T) {
	f := newFake(t)
	c := mustClient(t, arcane.Options{BaseURL: f.srv.URL + "/api", APIKey: "secret", UserAgent: "test-agent"})
	resp, err := c.Do(context.Background(), arcane.Request{
		Method:      http.MethodPost,
		Path:        "/agents/0/networks",
		Query:       url.Values{"force": {"true"}},
		Header:      http.Header{"Idempotency-Key": {"abc"}},
		Cookies:     []*http.Cookie{{Name: "oidc_state", Value: "s1"}},
		Body:        []byte(`{"name":"n"}`),
		ContentType: "application/json",
	})
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	_ = resp.Body.Close()
	got := f.last()
	checks := map[string][2]string{
		"method":          {got.Method, http.MethodPost},
		"path":            {got.Path, "/api/agents/0/networks"},
		"query":           {got.Query.Get("force"), "true"},
		"X-API-Key":       {got.Header.Get("X-API-Key"), "secret"},
		"Authorization":   {got.Header.Get("Authorization"), ""},
		"User-Agent":      {got.Header.Get("User-Agent"), "test-agent"},
		"Idempotency-Key": {got.Header.Get("Idempotency-Key"), "abc"},
		"Content-Type":    {got.Header.Get("Content-Type"), "application/json"},
		"Cookie":          {got.Header.Get("Cookie"), "oidc_state=s1"},
		"body":            {got.Body, `{"name":"n"}`},
	}
	for name, c := range checks {
		if c[0] != c[1] {
			t.Errorf("%s = %q, want %q", name, c[0], c[1])
		}
	}
	if !strings.Contains(got.Header.Get("Accept"), "application/json") {
		t.Errorf("Accept = %q", got.Header.Get("Accept"))
	}
}

func TestDo_DefaultsAndExplicitAccept_Respected(t *testing.T) {
	f := newFake(t)
	c := mustClient(t, arcane.Options{BaseURL: f.srv.URL, APIKey: "k"})
	doOK(t, c, arcane.Request{Path: "/x", Header: http.Header{"Accept": {"text/plain"}}})
	got := f.last()
	if got.Method != http.MethodGet {
		t.Errorf("method = %q, want GET by default", got.Method)
	}
	if got.Header.Get("Accept") != "text/plain" {
		t.Errorf("Accept = %q, want caller's", got.Header.Get("Accept"))
	}
	if got.Header.Get("User-Agent") != "arcane-mcp" {
		t.Errorf("User-Agent = %q, want default", got.Header.Get("User-Agent"))
	}
}

func TestDo_ExplicitAPIKeyHeader_WinsOverConfigured(t *testing.T) {
	tests := []struct {
		name string
		opts arcane.Options
	}{
		{"api key client", arcane.Options{APIKey: "configured"}},
		{"session client", arcane.Options{Username: "u", Password: "p"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFake(t)
			tt.opts.BaseURL = f.srv.URL
			c := mustClient(t, tt.opts)
			doOK(t, c, arcane.Request{Method: http.MethodPost, Path: "/agents/pair", Header: http.Header{"X-API-Key": {"pairing-token"}}})
			got := f.last()
			if v := got.Header.Values("X-API-Key"); len(v) != 1 || v[0] != "pairing-token" {
				t.Fatalf("X-API-Key = %v, want only the explicit one", v)
			}
			if got.Header.Get("Authorization") != "" {
				t.Fatalf("Authorization = %q, want none", got.Header.Get("Authorization"))
			}
			if l, _ := f.counts(); l != 0 {
				t.Fatalf("logins = %d, want 0", l)
			}
		})
	}
}

func TestDo_Anonymous_SendsNoCredentials(t *testing.T) {
	f := newFake(t)
	c := mustClient(t, arcane.Options{BaseURL: f.srv.URL, APIKey: "k", Username: "u", Password: "p"})
	doOK(t, c, arcane.Request{Method: http.MethodPost, Path: "/webhooks/trigger/tok", Anonymous: true})
	got := f.last()
	if got.Header.Get("X-API-Key") != "" || got.Header.Get("Authorization") != "" {
		t.Fatalf("credentials sent: X-API-Key=%q Authorization=%q", got.Header.Get("X-API-Key"), got.Header.Get("Authorization"))
	}
	if l, _ := f.counts(); l != 0 {
		t.Fatalf("logins = %d, want 0", l)
	}
}

func TestDo_Anonymous401_NotRetried(t *testing.T) {
	f := newFake(t)
	f.resource = func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusUnauthorized) }
	c := mustClient(t, arcane.Options{BaseURL: f.srv.URL, Username: "u", Password: "p"})
	err := doErr(c, arcane.Request{Path: "/x", Anonymous: true})
	if arcane.StatusOf(err) != http.StatusUnauthorized {
		t.Fatalf("err = %v", err)
	}
	if n := len(f.resourceRequests()); n != 1 {
		t.Fatalf("resource requests = %d, want 1", n)
	}
}

func TestDo_SessionLogin_TokenReused(t *testing.T) {
	f := newFake(t)
	f.next = []string{"t1"}
	f.valid = "t1"
	c := mustClient(t, arcane.Options{BaseURL: f.srv.URL, Username: "admin", Password: "pw"})
	doOK(t, c, arcane.Request{Path: "/a"})
	doOK(t, c, arcane.Request{Path: "/b"})
	logins, refreshes := f.counts()
	if logins != 1 || refreshes != 0 {
		t.Fatalf("logins=%d refreshes=%d, want 1/0", logins, refreshes)
	}
	for _, r := range f.resourceRequests() {
		if r.Header.Get("Authorization") != "Bearer t1" || r.Header.Get("X-API-Key") != "" {
			t.Fatalf("%s: Authorization=%q X-API-Key=%q", r.Path, r.Header.Get("Authorization"), r.Header.Get("X-API-Key"))
		}
	}
	f.mu.Lock()
	login := f.requests[0]
	f.mu.Unlock()
	var creds map[string]string
	if err := json.Unmarshal([]byte(login.Body), &creds); err != nil || creds["username"] != "admin" || creds["password"] != "pw" {
		t.Fatalf("login body = %q", login.Body)
	}
}

func TestDo_Session401_RefreshesAndReplaysSameBody(t *testing.T) {
	f := newFake(t)
	f.next = []string{"t1", "t2"}
	f.valid = "t1"
	c := mustClient(t, arcane.Options{BaseURL: f.srv.URL, Username: "u", Password: "p"})
	doOK(t, c, arcane.Request{Path: "/warmup"})

	f.mu.Lock()
	f.valid = "t2" // t1 expired
	f.mu.Unlock()
	body := []byte(`{"name":"replayed"}`)
	doOK(t, c, arcane.Request{Method: http.MethodPut, Path: "/thing", Body: body, ContentType: "application/json"})

	logins, refreshes := f.counts()
	if logins != 1 || refreshes != 1 {
		t.Fatalf("logins=%d refreshes=%d, want 1/1", logins, refreshes)
	}
	reqs := f.resourceRequests()
	if len(reqs) != 3 {
		t.Fatalf("resource requests = %d, want warmup + rejected + replay", len(reqs))
	}
	rejected, replay := reqs[1], reqs[2]
	if rejected.Header.Get("Authorization") != "Bearer t1" || replay.Header.Get("Authorization") != "Bearer t2" {
		t.Fatalf("tokens: rejected=%q replay=%q", rejected.Header.Get("Authorization"), replay.Header.Get("Authorization"))
	}
	if rejected.Body != string(body) || replay.Body != string(body) {
		t.Fatalf("bodies: rejected=%q replay=%q", rejected.Body, replay.Body)
	}
	f.mu.Lock()
	var refreshBody string
	for _, r := range f.requests {
		if r.Path == "/api/auth/refresh" {
			refreshBody = r.Body
		}
	}
	f.mu.Unlock()
	if !strings.Contains(refreshBody, `"refreshToken":"refresh-t1"`) {
		t.Fatalf("refresh body = %q", refreshBody)
	}
}

func TestDo_RefreshFails_FallsBackToLogin(t *testing.T) {
	f := newFake(t)
	f.next = []string{"t1", "t2"}
	f.valid = "t1"
	f.refreshStatus = http.StatusUnauthorized
	c := mustClient(t, arcane.Options{BaseURL: f.srv.URL, Username: "u", Password: "p"})
	doOK(t, c, arcane.Request{Path: "/warmup"})
	f.mu.Lock()
	f.valid = "t2"
	f.mu.Unlock()
	doOK(t, c, arcane.Request{Path: "/after"})
	logins, refreshes := f.counts()
	if logins != 2 || refreshes != 1 {
		t.Fatalf("logins=%d refreshes=%d, want 2/1", logins, refreshes)
	}
	if got := f.last().Header.Get("Authorization"); got != "Bearer t2" {
		t.Fatalf("replay Authorization = %q", got)
	}
}

func TestDo_ReplayStill401_ReturnsAPIError(t *testing.T) {
	f := newFake(t)
	f.valid = "never"
	c := mustClient(t, arcane.Options{BaseURL: f.srv.URL, Username: "u", Password: "p"})
	err := doErr(c, arcane.Request{Path: "/x"})
	if arcane.StatusOf(err) != http.StatusUnauthorized {
		t.Fatalf("err = %v, want 401 APIError", err)
	}
	if n := len(f.resourceRequests()); n != 2 {
		t.Fatalf("resource requests = %d, want exactly one replay", n)
	}
}

// requestsTo counts the requests the fake saw for path.
func (f *fakeArcane) requestsTo(path string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, r := range f.requests {
		if r.Path == path {
			n++
		}
	}
	return n
}

// A 401 the request declares final (Arcane refused an argument after it
// accepted the session) is answered as it is: one POST, no renewal, no
// replay, so a rate-limited route spends one attempt per call. Any other
// 401 of the same request still renews and replays once.
func TestDo_FinalUnauthorized_NotReplayed(t *testing.T) {
	const wrong = "Current password is incorrect"
	for _, tc := range []struct {
		name, body  string
		final       []string
		wantPosts   int
		wantRenewal bool
	}{
		{"problem detail", `{"title":"Unauthorized","detail":"` + wrong + `"}`, []string{wrong}, 1, false},
		{"envelope message with spaces", `{"success":false,"message":"  ` + wrong + ` "}`, []string{wrong}, 1, false},
		{"another refusal of the route", `{"title":"Unauthorized","detail":"token expired"}`, []string{wrong}, 2, true},
		{"a look-alike wording", `{"title":"Unauthorized","detail":"` + wrong + `."}`, []string{wrong}, 2, true},
		{"a request that declares none", `{"title":"Unauthorized","detail":"` + wrong + `"}`, nil, 2, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFake(t)
			f.resource = func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/problem+json")
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = io.WriteString(w, tc.body)
			}
			c := mustClient(t, arcane.Options{BaseURL: f.srv.URL, Username: "u", Password: "p"})
			err := doErr(c, arcane.Request{Method: http.MethodPut, Path: "/auth/password", Body: []byte(`{"currentPassword":"x"}`), FinalUnauthorized: tc.final})
			ae, ok := errors.AsType[*arcane.APIError](err)
			if !ok || ae.Status != http.StatusUnauthorized {
				t.Fatalf("err = %v, want a 401 APIError", err)
			}
			if tc.wantPosts == 1 && !ae.Says(wrong) {
				t.Fatalf("APIError lost the refusal: %+v", ae)
			}
			if n := f.requestsTo("/api/auth/password"); n != tc.wantPosts {
				t.Fatalf("requests to the route = %d, want %d", n, tc.wantPosts)
			}
			f.mu.Lock()
			renewals := f.logins + f.refreshs
			f.mu.Unlock()
			// The first request logs in; only a replay renews again.
			if got := renewals > 1; got != tc.wantRenewal {
				t.Fatalf("logins+refreshes = %d, want renewal %v", renewals, tc.wantRenewal)
			}
		})
	}
}

// With an API key no 401 is replayed, declared final or not.
func TestDo_FinalUnauthorized_APIKey(t *testing.T) {
	f := newFake(t)
	f.resource = func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"detail":"Current password is incorrect"}`)
	}
	c := mustClient(t, arcane.Options{BaseURL: f.srv.URL, APIKey: "k"})
	err := doErr(c, arcane.Request{Method: http.MethodPut, Path: "/auth/password", FinalUnauthorized: []string{"Current password is incorrect"}})
	if ae, ok := errors.AsType[*arcane.APIError](err); !ok || !ae.Says("Current password is incorrect") {
		t.Fatalf("err = %v", err)
	}
	if n := f.requestsTo("/api/auth/password"); n != 1 {
		t.Fatalf("requests = %d, want 1", n)
	}
}

func TestDo_SessionFlagWithAPIKey_UsesSession(t *testing.T) {
	f := newFake(t)
	f.next = []string{"s1"}
	c := mustClient(t, arcane.Options{BaseURL: f.srv.URL, APIKey: "k", Username: "u", Password: "p"})
	doOK(t, c, arcane.Request{Path: "/account/api-keys", Session: true})
	got := f.last()
	if got.Header.Get("Authorization") != "Bearer s1" || got.Header.Get("X-API-Key") != "" {
		t.Fatalf("Authorization=%q X-API-Key=%q, want session only", got.Header.Get("Authorization"), got.Header.Get("X-API-Key"))
	}
	// Without the flag the API key is preferred.
	doOK(t, c, arcane.Request{Path: "/containers"})
	got = f.last()
	if got.Header.Get("X-API-Key") != "k" || got.Header.Get("Authorization") != "" {
		t.Fatalf("Authorization=%q X-API-Key=%q, want API key only", got.Header.Get("Authorization"), got.Header.Get("X-API-Key"))
	}
}

func TestDo_APIKey401_NotRetried(t *testing.T) {
	f := newFake(t)
	f.resource = func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusUnauthorized) }
	c := mustClient(t, arcane.Options{BaseURL: f.srv.URL, APIKey: "k", Username: "u", Password: "p"})
	err := doErr(c, arcane.Request{Path: "/x"})
	if arcane.StatusOf(err) != http.StatusUnauthorized {
		t.Fatalf("err = %v", err)
	}
	if l, _ := f.counts(); l != 0 || len(f.resourceRequests()) != 1 {
		t.Fatalf("logins=%d requests=%d, want no session renewal", l, len(f.resourceRequests()))
	}
}

func TestDo_SessionOnlyWithOnlyAPIKey_ReturnsErrorWithoutRequest(t *testing.T) {
	f := newFake(t)
	c := mustClient(t, arcane.Options{BaseURL: f.srv.URL, APIKey: "k"})
	err := doErr(c, arcane.Request{Method: http.MethodPost, Path: "/account/api-keys", Session: true})
	if err == nil || !strings.Contains(err.Error(), "ARCANE_USERNAME and ARCANE_PASSWORD") {
		t.Fatalf("err = %v, want session-required error", err)
	}
	if n := len(f.resourceRequests()); n != 0 {
		t.Fatalf("server saw %d requests, want 0", n)
	}
}

func TestDo_LoginFailures_ReturnError(t *testing.T) {
	tests := []struct {
		name       string
		status     int
		body       string
		wantStatus int
		want       string
	}{
		{"rejected credentials", http.StatusUnauthorized, "", http.StatusUnauthorized, "invalid credentials"},
		{"second factor required", 0, `{"success":true,"data":{"status":"mfa_required"}}`, 0, "mfa_required"},
		{"no token", 0, `{"success":true,"data":{}}`, 0, "no token returned"},
		{"bad json", 0, `not json`, 0, "decode /auth/login"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFake(t)
			f.loginStatus, f.loginBody = tt.status, tt.body
			c := mustClient(t, arcane.Options{BaseURL: f.srv.URL, Username: "u", Password: "p"})
			err := doErr(c, arcane.Request{Path: "/x"})
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want containing %q", err, tt.want)
			}
			if got := arcane.StatusOf(err); got != tt.wantStatus {
				t.Fatalf("StatusOf = %d, want %d", got, tt.wantStatus)
			}
			if n := len(f.resourceRequests()); n != 0 {
				t.Fatalf("resource requests = %d, want 0", n)
			}
		})
	}
}

func TestDo_RefreshWithoutNewRefreshToken_KeepsPrevious(t *testing.T) {
	f := newFake(t)
	f.valid = "t1"
	f.next = []string{"t1"}
	f.refreshBody = `{"success":true,"data":{"token":"t2"}}`
	c := mustClient(t, arcane.Options{BaseURL: f.srv.URL, Username: "u", Password: "p"})
	doOK(t, c, arcane.Request{Path: "/warmup"})
	setValid := func(tok string) {
		f.mu.Lock()
		f.valid = tok
		f.mu.Unlock()
	}
	setValid("t2")
	doOK(t, c, arcane.Request{Path: "/x"})
	if got := f.last().Header.Get("Authorization"); got != "Bearer t2" {
		t.Fatalf("Authorization = %q", got)
	}
	// A second expiry refreshes again with the original refresh token.
	setValid("t3")
	f.mu.Lock()
	f.refreshBody = `{"success":true,"data":{"token":"t3"}}`
	f.mu.Unlock()
	doOK(t, c, arcane.Request{Path: "/y"})
	f.mu.Lock()
	defer f.mu.Unlock()
	var bodies []string
	for _, r := range f.requests {
		if r.Path == "/api/auth/refresh" {
			bodies = append(bodies, r.Body)
		}
	}
	if len(bodies) != 2 || !strings.Contains(bodies[1], "refresh-t1") || f.logins != 1 {
		t.Fatalf("refresh bodies = %v, logins = %d", bodies, f.logins)
	}
}

func TestDo_ErrorStatus_ReturnsAPIError(t *testing.T) {
	f := newFake(t)
	f.resource = func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"title":"Not Found","detail":"container abc not found"}`)
	}
	c := mustClient(t, arcane.Options{BaseURL: f.srv.URL, APIKey: "k"})
	err := doErr(c, arcane.Request{Method: http.MethodDelete, Path: "/agents/0/containers/abc"})
	var ae *arcane.APIError
	if !errors.As(err, &ae) {
		t.Fatalf("err = %T %v, want *APIError", err, err)
	}
	if ae.Status != 404 || ae.Method != http.MethodDelete || ae.Path != "/agents/0/containers/abc" || ae.Detail != "container abc not found" {
		t.Fatalf("APIError = %+v", ae)
	}
}

func TestDo_TransportAndBuildErrors_Returned(t *testing.T) {
	dead := netfixture.DeadEndpoint(t)
	tests := []struct {
		name string
		base string
		req  arcane.Request
		want string
	}{
		{"connection fails", dead, arcane.Request{Path: "/x"}, "arcane: GET /x"},
		{"connection fails streaming", dead, arcane.Request{Path: "/x", Stream: true}, "arcane: GET /x"},
		{"invalid method", "http://127.0.0.1:1", arcane.Request{Method: "BAD METHOD", Path: "/x"}, "arcane: build BAD METHOD /x"},
		{"invalid method streaming", "http://127.0.0.1:1", arcane.Request{Method: "BAD METHOD", Path: "/x", Stream: true}, "arcane: build BAD METHOD /x"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := mustClient(t, arcane.Options{BaseURL: tt.base, APIKey: "k"})
			err := doErr(c, tt.req)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want containing %q", err, tt.want)
			}
		})
	}
}

func TestDo_LoginTransportError_Returned(t *testing.T) {
	c := mustClient(t, arcane.Options{BaseURL: netfixture.DeadEndpoint(t), Username: "u", Password: "p"})
	err := doErr(c, arcane.Request{Path: "/x"})
	if err == nil || !strings.Contains(err.Error(), "POST /auth/login") {
		t.Fatalf("err = %v", err)
	}
}

func TestDo_Timeout_AppliesOnlyToNonStreaming(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/slow" {
			select {
			case <-r.Context().Done():
			case <-release:
			}
			return
		}
		w.Header().Set("Content-Type", "text/plain")
		_ = http.NewResponseController(w).Flush()
		select {
		case <-release:
			_, _ = io.WriteString(w, "done")
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer close(release)
	c := mustClient(t, arcane.Options{BaseURL: srv.URL, APIKey: "k", Timeout: 20 * time.Millisecond})

	err := doErr(c, arcane.Request{Path: "/slow"})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("non-streaming err = %v, want deadline exceeded", err)
	}

	resp, err := c.Do(context.Background(), arcane.Request{Path: "/stream", Stream: true})
	if err != nil {
		t.Fatalf("streaming Do: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	// Well past the per-request timeout, the streaming body is still alive.
	timer := time.NewTimer(60 * time.Millisecond)
	<-timer.C
	release <- struct{}{}
	data, err := io.ReadAll(resp.Body)
	if err != nil || string(data) != "done" {
		t.Fatalf("streaming body = %q, %v", data, err)
	}
}

func TestJSON_Decoding(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		body    string
		out     bool
		want    string
		wantErr string
	}{
		{"object", 200, `{"success":true,"data":{"name":"x"}}`, true, "x", ""},
		{"empty body", 200, ``, true, "", ""},
		{"nil out", 200, `garbage`, false, "", ""},
		{"bad json", 200, `{"success":`, true, "", "decode GET /x"},
		{"error status", 500, `boom`, true, "", "500 boom"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFake(t)
			f.resource = func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tt.status)
				_, _ = io.WriteString(w, tt.body)
			}
			c := mustClient(t, arcane.Options{BaseURL: f.srv.URL, APIKey: "k"})
			var out struct {
				Data struct {
					Name string `json:"name"`
				} `json:"data"`
			}
			var target any
			if tt.out {
				target = &out
			}
			err := c.JSON(context.Background(), arcane.Request{Path: "/x"}, target)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want containing %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("JSON: %v", err)
			}
			if out.Data.Name != tt.want {
				t.Fatalf("name = %q, want %q", out.Data.Name, tt.want)
			}
		})
	}
}

func TestDo_ConcurrentSessionRequests_SingleLogin(t *testing.T) {
	f := newFake(t)
	c := mustClient(t, arcane.Options{BaseURL: f.srv.URL, Username: "u", Password: "p"})
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			resp, err := c.Do(context.Background(), arcane.Request{Path: fmt.Sprintf("/r%d", i)})
			if err != nil {
				t.Errorf("Do: %v", err)
				return
			}
			_ = resp.Body.Close()
		})
	}
	wg.Wait()
	if l, _ := f.counts(); l != 1 {
		t.Fatalf("logins = %d, want 1", l)
	}
}

func TestDo_RenewalFails_ReturnsLoginError(t *testing.T) {
	f := newFake(t)
	f.refreshStatus = http.StatusUnauthorized
	f.resource = func(w http.ResponseWriter, _ *http.Request) {
		// The session is revoked and the account locked meanwhile.
		f.mu.Lock()
		f.loginStatus = http.StatusUnauthorized
		f.mu.Unlock()
		w.WriteHeader(http.StatusUnauthorized)
	}
	c := mustClient(t, arcane.Options{BaseURL: f.srv.URL, Username: "u", Password: "p"})
	err := doErr(c, arcane.Request{Path: "/x"})
	if err == nil || !strings.Contains(err.Error(), "POST /auth/login: 401") {
		t.Fatalf("err = %v, want the failed re-login", err)
	}
	if l, r := f.counts(); l != 2 || r != 1 {
		t.Fatalf("logins=%d refreshes=%d, want 2/1", l, r)
	}
}
