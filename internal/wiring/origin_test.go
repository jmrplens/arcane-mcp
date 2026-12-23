// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package wiring

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// originCase is one request through ProtectOrigin.
type originCase struct {
	name    string
	trusted []string
	method  string
	header  map[string]string
	// passed: the request reached the endpoint; status: what came back.
	passed bool
	status int
	// allowOrigin is the Access-Control-Allow-Origin of the answer.
	allowOrigin string
}

func TestProtectOrigin(t *testing.T) {
	const evil = "https://evil.example"
	const app = "https://app.example"
	cross := func(origin string) map[string]string {
		return map[string]string{"Origin": origin, "Sec-Fetch-Site": "cross-site"}
	}
	preflight := func(origin string) map[string]string {
		return map[string]string{"Origin": origin, "Access-Control-Request-Method": "POST"}
	}
	tests := []originCase{
		{name: "a non-browser client (no Origin)", method: http.MethodPost, passed: true, status: http.StatusOK},
		{name: "a non-browser GET", method: http.MethodGet, passed: true, status: http.StatusOK},
		{name: "same origin by Sec-Fetch-Site", method: http.MethodPost, header: map[string]string{"Origin": "http://mcp.local", "Sec-Fetch-Site": "same-origin"}, passed: true, status: http.StatusOK},
		{name: "same origin by Host (no Sec-Fetch-Site)", method: http.MethodPost, header: map[string]string{"Origin": "http://mcp.local"}, passed: true, status: http.StatusOK},
		{name: "a user-typed request (Sec-Fetch-Site none)", method: http.MethodGet, header: map[string]string{"Sec-Fetch-Site": "none"}, passed: true, status: http.StatusOK},
		{name: "cross-site POST", method: http.MethodPost, header: cross(evil), status: http.StatusForbidden},
		{name: "cross-site GET (an event stream)", method: http.MethodGet, header: cross(evil), status: http.StatusForbidden},
		{name: "cross-site DELETE", method: http.MethodDelete, header: cross(evil), status: http.StatusForbidden},
		{name: "same-site but another origin", method: http.MethodPost, header: map[string]string{"Origin": "https://other.mcp.local", "Sec-Fetch-Site": "same-site"}, status: http.StatusForbidden},
		{name: "an old browser with a foreign Origin", method: http.MethodPost, header: map[string]string{"Origin": evil}, status: http.StatusForbidden},
		{name: "a trusted origin", trusted: []string{app}, method: http.MethodPost, header: cross(app), passed: true, status: http.StatusOK, allowOrigin: app},
		{name: "an untrusted origin next to a trusted one", trusted: []string{app}, method: http.MethodPost, header: cross(evil), status: http.StatusForbidden},
		{name: "a trusted preflight is answered here", trusted: []string{app}, method: http.MethodOptions, header: preflight(app), status: http.StatusNoContent, allowOrigin: app},
		{name: "a trusted OPTIONS that is not a preflight goes on", trusted: []string{app}, method: http.MethodOptions, header: cross(app), passed: true, status: http.StatusOK, allowOrigin: app},
		{name: "an untrusted preflight goes on unanswered", trusted: []string{app}, method: http.MethodOptions, header: preflight(evil), passed: true, status: http.StatusOK},
		{name: "every origin trusted", trusted: []string{"*"}, method: http.MethodPost, header: cross(evil), passed: true, status: http.StatusOK, allowOrigin: evil},
		{name: "every origin trusted, preflight", trusted: []string{"*"}, method: http.MethodOptions, header: preflight(evil), status: http.StatusNoContent, allowOrigin: evil},
	}
	for _, tt := range tests {
		t.Run(tt.name, tt.check)
	}
}

func (tt originCase) check(t *testing.T) {
	t.Helper()
	passed := false
	h := ProtectOrigin(tt.trusted, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		passed = true
		w.WriteHeader(http.StatusOK)
	}))
	body := strings.NewReader(`{"jsonrpc":"2.0","id":3,"method":"ping"}`)
	r := httptest.NewRequestWithContext(t.Context(), tt.method, "http://mcp.local/mcp", body)
	for k, v := range tt.header {
		r.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	if passed != tt.passed || rec.Code != tt.status {
		t.Fatalf("passed %v status %d, want %v %d: %s", passed, rec.Code, tt.passed, tt.status, rec.Body.String())
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != tt.allowOrigin {
		t.Errorf("Access-Control-Allow-Origin %q, want %q", got, tt.allowOrigin)
	}
	if tt.header["Origin"] != "" && !strings.Contains(strings.Join(rec.Header().Values("Vary"), ","), "Origin") {
		t.Errorf("no Vary: Origin on an answer that depends on it")
	}
	switch rec.Code {
	case http.StatusForbidden:
		id, code, msg := decodeError(t, rec.Body.String())
		if code != -40300 || !strings.Contains(msg, "ARCANE_MCP_HTTP_TRUSTED_ORIGINS") {
			t.Errorf("refusal %d %q", code, msg)
		}
		if id != nil {
			t.Errorf("refusal id %v: a refusal before authentication does not read the body", id)
		}
	case http.StatusNoContent:
		if rec.Header().Get("Access-Control-Allow-Headers") == "" || !strings.Contains(rec.Header().Get("Access-Control-Allow-Headers"), APIKeyHeader) ||
			!strings.Contains(rec.Header().Get("Access-Control-Allow-Headers"), InstanceHeader) ||
			rec.Header().Get("Access-Control-Allow-Methods") == "" || rec.Header().Get("Access-Control-Max-Age") == "" {
			t.Errorf("preflight headers %v", rec.Header())
		}
	}
	if tt.allowOrigin != "" && !strings.Contains(rec.Header().Get("Access-Control-Expose-Headers"), "Mcp-Session-Id") {
		t.Errorf("Mcp-Session-Id not exposed to the trusted origin: %v", rec.Header())
	}
}

func TestTruncate(t *testing.T) {
	if got := truncate("short", 10); got != "short" {
		t.Fatalf("truncate = %q", got)
	}
	if got := truncate("exact", 5); got != "exact" {
		t.Fatalf("truncate of exactly the limit = %q", got)
	}
	if got := truncate(strings.Repeat("é", 10), 5); got != "éé…" {
		t.Fatalf("truncate cut a rune: %q", got)
	}
}

func TestProtectHost(t *testing.T) {
	allowed := []string{"MCP.example.com.", "10.0.0.5:8080", "::1", "arcane-mcp"}
	tests := []struct {
		host   string
		passed bool
	}{
		{"mcp.example.com", true},
		{"mcp.example.com:8080", true},
		{"Mcp.Example.Com.:443", true},
		{"10.0.0.5:8080", true},
		{"10.0.0.5", false},
		{"10.0.0.5:9090", false},
		{"[::1]:8080", true},
		{"arcane-mcp:8080", true},
		{"evil.example", false},
		{"mcp.example.com.evil.example", false},
		{"", false},
	}
	for _, tt := range tests {
		t.Run(tt.host, func(t *testing.T) {
			passed := false
			h := ProtectHost(allowed, http.HandlerFunc(func(http.ResponseWriter, *http.Request) { passed = true }))
			r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
			r.Host = tt.host
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, r)
			if passed != tt.passed {
				t.Fatalf("passed %v, want %v", passed, tt.passed)
			}
			if !tt.passed {
				id, code, msg := decodeError(t, rec.Body.String())
				if rec.Code != http.StatusForbidden || code != -40300 || id != nil || !strings.Contains(msg, "ARCANE_MCP_HTTP_ALLOWED_HOSTS") {
					t.Fatalf("%d %s", rec.Code, rec.Body.String())
				}
			}
		})
	}
	called := false
	ProtectHost(nil, http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true })).
		ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(t.Context(), http.MethodGet, "http://anything/mcp", http.NoBody))
	if !called {
		t.Fatal("no allowed hosts refused a request")
	}
}
