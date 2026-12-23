// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package wiring

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
)

// getCard asks h for the card with method from remote, with extra headers.
func getCard(t *testing.T, h http.Handler, method, remote string, header map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), method, MCPServerCardPath, http.NoBody)
	req.RemoteAddr = remote
	for k, v := range header {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func newCard(t *testing.T, opts ServerCardOptions) http.Handler {
	t.Helper()
	h, err := NewServerCardHandler(opts)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

// cardOf decodes a card answer.
func cardOf(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var card map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &card); err != nil {
		t.Fatalf("card is not JSON: %v: %s", err, rec.Body.String())
	}
	return card
}

// The card has the shape SEP-2127's schema asks for, and nothing secret or
// about Arcane.
func TestServerCard_Shape(t *testing.T) {
	rec := getCard(t, newCard(t, ServerCardOptions{}), http.MethodGet, "192.0.2.1:1234", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	h := rec.Header()
	want := map[string]string{
		"Content-Type": ServerCardMediaType, "Cache-Control": "public, max-age=3600",
		"Access-Control-Allow-Origin": "*", "Access-Control-Expose-Headers": "ETag", "X-Content-Type-Options": "nosniff",
	}
	for k, v := range want {
		if h.Get(k) != v {
			t.Errorf("%s = %q, want %q", k, h.Get(k), v)
		}
	}
	if !strings.HasPrefix(h.Get("ETag"), `"`) || h.Get("Last-Modified") != "" {
		t.Errorf("ETag %q, Last-Modified %q", h.Get("ETag"), h.Get("Last-Modified"))
	}
	card := cardOf(t, rec)
	if card["$schema"] != "https://static.modelcontextprotocol.io/schemas/v1/server-card.schema.json" ||
		card["name"] != "io.github.jmrplens/arcane-mcp" || card["version"] == "" {
		t.Errorf("identity: %v", card)
	}
	if d, _ := card["description"].(string); d == "" || len(d) > 100 {
		t.Errorf("description %q must be 1 to 100 characters", d)
	}
	for _, forbidden := range []string{"tools", "resources", "prompts", "capabilities", "_meta"} {
		if _, has := card[forbidden]; has {
			t.Errorf("the card carries %q, which SEP-2127 leaves to the live listing", forbidden)
		}
	}
	remotes, _ := card["remotes"].([]any)
	if len(remotes) != 1 {
		t.Fatalf("remotes = %v", card["remotes"])
	}
	remote, _ := remotes[0].(map[string]any)
	if remote["type"] != "streamable-http" || remote["url"] != "{baseUrl}/mcp" {
		t.Errorf("remote = %v", remote)
	}
	vars, _ := remote["variables"].(map[string]any)
	if base, _ := vars["baseUrl"].(map[string]any); base["isRequired"] != true {
		t.Errorf("variables = %v", remote["variables"])
	}
}

// The protocol revisions are the ones the SDK's transport serves: 2026-07-28
// only when stateless.
func TestServerCard_ProtocolVersionsFollowTheTransport(t *testing.T) {
	tests := []struct {
		stateless bool
		want      bool
	}{{false, false}, {true, true}}
	for _, tt := range tests {
		versions := servedProtocolVersions(tt.stateless)
		if len(versions) < 2 || slices.Contains(versions, any("2026-07-28")) != tt.want || !slices.Contains(versions, any("2025-11-25")) {
			t.Errorf("stateless=%v: %v", tt.stateless, versions)
		}
	}
}

// The headers say what the authentication mode needs, never a value.
func TestServerCard_HeadersFollowTheAuthentication(t *testing.T) {
	type hdr struct {
		required, secret bool
	}
	tests := []struct {
		name string
		opts ServerCardOptions
		want map[string]hdr
	}{
		{"open token mode", ServerCardOptions{}, map[string]hdr{"X-Arcane-API-Key": {false, true}}},
		{"token", ServerCardOptions{TokenRequired: true}, map[string]hdr{"Authorization": {true, true}, "X-Arcane-API-Key": {false, true}, "X-Arcane-URL": {false, false}}},
		{"no server credential behind a token", ServerCardOptions{TokenRequired: true, ClientKeyRequired: true}, map[string]hdr{"Authorization": {true, true}, "X-Arcane-API-Key": {false, true}, "X-Arcane-URL": {false, false}}},
		{"several instances behind a token", ServerCardOptions{TokenRequired: true, SeveralInstances: true}, map[string]hdr{"Authorization": {true, true}, "X-Arcane-API-Key": {false, true}, "X-Arcane-URL": {false, false}}},
		{"several instances, open", ServerCardOptions{SeveralInstances: true}, map[string]hdr{"X-Arcane-API-Key": {false, true}, "X-Arcane-URL": {true, false}}},
		{"no server credential, open", ServerCardOptions{ClientKeyRequired: true}, map[string]hdr{"X-Arcane-API-Key": {true, true}}},
		{"apikey", ServerCardOptions{APIKeyAuth: true}, map[string]hdr{"Authorization": {true, true}}},
		{"several instances", ServerCardOptions{APIKeyAuth: true, SeveralInstances: true}, map[string]hdr{"Authorization": {true, true}, "X-Arcane-URL": {true, false}}},
		{"endpoint mode", ServerCardOptions{APIKeyAuth: true, Endpoint: true}, map[string]hdr{"X-Arcane-URL": {true, false}, "X-Arcane-API-Key": {true, true}, "Authorization": {false, true}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := map[string]hdr{}
			for _, raw := range serverCardHeaders(tt.opts) {
				h, _ := raw.(map[string]any)
				name, _ := h["name"].(string)
				req, _ := h["isRequired"].(bool)
				sec, _ := h["isSecret"].(bool)
				if _, has := h["value"]; has {
					t.Errorf("%s carries a value", name)
				}
				got[name] = hdr{req, sec}
			}
			if len(got) != len(tt.want) {
				t.Fatalf("headers %v, want %v", got, tt.want)
			}
			for k, v := range tt.want {
				if got[k] != v {
					t.Errorf("%s = %+v, want %+v", k, got[k], v)
				}
			}
		})
	}
}

// A revalidation with the ETag is answered 304, a weak or listed one too;
// HEAD has no body; OPTIONS is the CORS preflight; anything else is 405 in
// the refusal convention.
func TestServerCard_ConditionalAndMethods(t *testing.T) {
	h := newCard(t, ServerCardOptions{})
	etag := getCard(t, h, http.MethodGet, "192.0.2.1:1", nil).Header().Get("ETag")
	tests := []struct {
		name     string
		method   string
		header   map[string]string
		status   int
		wantBody bool
		check    func(t *testing.T, rec *httptest.ResponseRecorder)
	}{
		{"matching tag", http.MethodGet, map[string]string{"If-None-Match": etag}, http.StatusNotModified, false, nil},
		{"weak tag", http.MethodGet, map[string]string{"If-None-Match": "W/" + etag}, http.StatusNotModified, false, nil},
		{"a list", http.MethodGet, map[string]string{"If-None-Match": `"other", ` + etag}, http.StatusNotModified, false, nil},
		{"another tag", http.MethodGet, map[string]string{"If-None-Match": `"other"`}, http.StatusOK, true, nil},
		{"HEAD", http.MethodHead, nil, http.StatusOK, false, nil},
		{"preflight", http.MethodOptions, nil, http.StatusNoContent, false, func(t *testing.T, rec *httptest.ResponseRecorder) {
			t.Helper()
			if rec.Header().Get("Access-Control-Allow-Methods") != "GET" || !strings.Contains(rec.Header().Get("Access-Control-Allow-Headers"), "If-None-Match") {
				t.Errorf("preflight headers %v", rec.Header())
			}
		}},
		{"POST", http.MethodPost, nil, http.StatusMethodNotAllowed, true, func(t *testing.T, rec *httptest.ResponseRecorder) {
			t.Helper()
			if rec.Header().Get("Allow") != "GET, HEAD, OPTIONS" || !strings.Contains(rec.Body.String(), `"code":-40500`) {
				t.Errorf("405: %v %s", rec.Header(), rec.Body.String())
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := getCard(t, h, tt.method, "192.0.2.1:1", tt.header)
			if rec.Code != tt.status || (rec.Body.Len() > 0) != tt.wantBody {
				t.Fatalf("status %d body %q", rec.Code, rec.Body.String())
			}
			if rec.Header().Get("Access-Control-Allow-Origin") != "*" {
				t.Errorf("no CORS origin")
			}
			if tt.check != nil {
				tt.check(t, rec)
			}
		})
	}
}

// Each client address has its own bucket: past it, 429 with Retry-After in
// the refusal convention, readable cross-origin; another address, or the
// address a trusted proxy names, is not charged.
func TestServerCard_RateLimitPerAddress(t *testing.T) {
	h := newCard(t, ServerCardOptions{RateLimitRPS: 0.01, RateLimitBurst: 2, TrustedProxies: []string{"10.0.0.1"}, TrustedProxyHeader: "X-Real-IP"})
	for i := range 2 {
		if rec := getCard(t, h, http.MethodGet, "192.0.2.1:1", nil); rec.Code != http.StatusOK {
			t.Fatalf("request %d: %d", i, rec.Code)
		}
	}
	rec := getCard(t, h, http.MethodGet, "192.0.2.1:2", nil)
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" || rec.Header().Get("Retry-After") == "0" ||
		rec.Header().Get("Access-Control-Expose-Headers") != "Retry-After" || !strings.Contains(rec.Body.String(), `"code":-42900`) ||
		!strings.Contains(rec.Body.String(), "ARCANE_MCP_HTTP_DISCOVERY_RATE_LIMIT_RPS") {
		t.Fatalf("third request: %d %v %s", rec.Code, rec.Header(), rec.Body.String())
	}
	if got := getCard(t, h, http.MethodOptions, "192.0.2.1:3", nil); got.Code != http.StatusTooManyRequests {
		t.Errorf("a preflight was not charged: %d", got.Code)
	}
	if got := getCard(t, h, http.MethodGet, "192.0.2.2:1", nil); got.Code != http.StatusOK {
		t.Errorf("another address was refused: %d", got.Code)
	}
	for i := range 2 {
		if got := getCard(t, h, http.MethodGet, "10.0.0.1:1", map[string]string{"X-Real-IP": "198.51.100.7"}); got.Code != http.StatusOK {
			t.Fatalf("proxied request %d: %d", i, got.Code)
		}
	}
	if got := getCard(t, h, http.MethodGet, "10.0.0.1:1", map[string]string{"X-Real-IP": "198.51.100.8"}); got.Code != http.StatusOK {
		t.Errorf("the proxy's other client was charged for the first: %d", got.Code)
	}
	// Off: no bucket at all.
	off := newCard(t, ServerCardOptions{RateLimitRPS: 1, RateLimitBurst: 0})
	for i := range 5 {
		if got := getCard(t, off, http.MethodGet, "192.0.2.1:1", nil); got.Code != http.StatusOK {
			t.Fatalf("unlimited request %d: %d", i, got.Code)
		}
	}
}

func TestNewServerCardHandler_BadProxy(t *testing.T) {
	if _, err := NewServerCardHandler(ServerCardOptions{TrustedProxies: []string{"proxy.local"}, TrustedProxyHeader: "X-Real-IP"}); err == nil {
		t.Fatal("a malformed trusted proxy was accepted")
	}
}

// The card's identity is server.json's, the MCP Registry entry.
func TestServerCard_AgreesWithServerJSON(t *testing.T) {
	raw, err := os.ReadFile("../../server.json")
	if err != nil {
		t.Fatal(err)
	}
	var sj struct {
		Name, Title, Description, WebsiteURL string
		Repository                           struct{ URL, Source, ID string }
		Icons                                []struct {
			Src, MimeType string
			Sizes         []string
		}
	}
	if err = json.Unmarshal(raw, &sj); err != nil {
		t.Fatal(err)
	}
	card := buildServerCard(ServerCardOptions{})
	repo, _ := card["repository"].(map[string]any)
	if card["name"] != sj.Name || card["title"] != sj.Title || card["description"] != sj.Description || card["websiteUrl"] != sj.WebsiteURL ||
		repo["url"] != sj.Repository.URL || repo["source"] != sj.Repository.Source || repo["id"] != sj.Repository.ID {
		t.Errorf("card %v\nserver.json %+v", card, sj)
	}
	icons, _ := card["icons"].([]any)
	if len(icons) != len(sj.Icons) {
		t.Fatalf("icons %v, server.json %+v", icons, sj.Icons)
	}
	for i, ic := range icons {
		m, _ := ic.(map[string]any)
		if m["src"] != sj.Icons[i].Src || m["mimeType"] != sj.Icons[i].MimeType {
			t.Errorf("icon %d: %v, server.json %+v", i, m, sj.Icons[i])
		}
	}
}

// Behind a token, the card is the same whether or not the server holds an
// Arcane credential of its own and however many instances it serves: an
// unauthenticated reader learns neither.
func TestServerCard_TokenHidesTheServerCredential(t *testing.T) {
	base, err := json.Marshal(serverCardHeaders(ServerCardOptions{TokenRequired: true}))
	if err != nil {
		t.Fatal(err)
	}
	for _, opts := range []ServerCardOptions{
		{TokenRequired: true, ClientKeyRequired: true},
		{TokenRequired: true, SeveralInstances: true},
		{TokenRequired: true, ClientKeyRequired: true, SeveralInstances: true},
	} {
		got, merr := json.Marshal(serverCardHeaders(opts))
		if merr != nil {
			t.Fatal(merr)
		}
		if !bytes.Equal(got, base) {
			t.Errorf("%+v: the card differs:\n%s\n%s", opts, got, base)
		}
	}
}

// Nothing the card serves to clients uses a semicolon (D47's gateway rule).
func TestServerCard_NoSemicolons(t *testing.T) {
	for _, opts := range []ServerCardOptions{{}, {TokenRequired: true}, {ClientKeyRequired: true}, {APIKeyAuth: true, SeveralInstances: true}, {APIKeyAuth: true, Endpoint: true}} {
		raw, err := json.Marshal(buildServerCard(opts))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), ";") {
			t.Errorf("%+v: the card has a semicolon: %s", opts, raw)
		}
	}
}

// TestServerCard_RemoteCarriesTheHeaders: the remote of the card lists the
// headers of every mode (every mode has at least one).
func TestServerCard_RemoteCarriesTheHeaders(t *testing.T) {
	for _, opts := range []ServerCardOptions{{}, {TokenRequired: true}, {APIKeyAuth: true}, {APIKeyAuth: true, Endpoint: true}} {
		remotes, _ := buildServerCard(opts)["remotes"].([]any)
		remote, _ := remotes[0].(map[string]any)
		headers, _ := remote["headers"].([]any)
		if len(headers) == 0 || len(headers) != len(serverCardHeaders(opts)) {
			t.Errorf("%+v: the remote's headers are %v", opts, remote["headers"])
		}
	}
}
