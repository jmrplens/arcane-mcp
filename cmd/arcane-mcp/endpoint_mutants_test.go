// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

// Mutants of the endpoint mode code (D56) that no other test told from the
// original, each killed here.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/internal/config"
	"github.com/jmrplens/arcane-mcp/v3/internal/wiring"
)

// TestVersionWatch_FailedReadRetriedAfterThirtySeconds: a failed read is
// retried 30 s later, not sooner, and a version exactly maxAge old is read
// again.
func TestVersionWatch_FailedReadRetriedAfterThirtySeconds(t *testing.T) {
	f := newFakeVersioned(t, "500")
	vw := newVersionWatchWith("", f.srv.URL, f.srv.Client())
	now := time.Unix(1_700_000_000, 0)
	vw.now = func() time.Time { return now }
	vw.ArcaneVersion(context.Background(), 0)
	now = now.Add(29 * time.Second)
	vw.ArcaneVersion(context.Background(), 0)
	if f.versionCalls.Load() != 1 {
		t.Fatalf("a failed read was retried after 29 s: %d reads", f.versionCalls.Load())
	}
	f.version.Store("v2.17.3")
	now = now.Add(time.Second)
	if v := vw.ArcaneVersion(context.Background(), 0); v.String() != "v2.17.3" {
		t.Fatalf("not retried after 30 s: %q", v)
	}
	now = now.Add(time.Minute)
	vw.ArcaneVersion(context.Background(), time.Minute)
	if f.versionCalls.Load() != 3 {
		t.Fatalf("a version exactly maxAge old was not read again: %d reads", f.versionCalls.Load())
	}
}

// cardHeaders returns the X-Arcane-API-Key and X-Arcane-URL entries of the
// card cfg and served produce: whether each is listed, and required.
func cardHeaders(t *testing.T, cfg *config.Config, served []wiring.HTTPInstance) map[string]bool {
	t.Helper()
	h, err := serverCardHandler(cfg, served)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, wiring.ServerCardPath, http.NoBody))
	var card struct {
		Remotes []struct {
			Headers []struct {
				Name       string `json:"name"`
				IsRequired bool   `json:"isRequired"`
			} `json:"headers"`
		} `json:"remotes"`
	}
	if err = json.NewDecoder(rec.Body).Decode(&card); err != nil || len(card.Remotes) != 1 {
		t.Fatalf("card: %v", err)
	}
	out := map[string]bool{}
	for _, hd := range card.Remotes[0].Headers {
		if hd.Name == "X-Arcane-API-Key" || hd.Name == "X-Arcane-URL" {
			out[hd.Name] = hd.IsRequired
		}
	}
	return out
}

// TestServerCardHandler_WhoNeedsAKey: the card asks every client for its own
// key only when no served instance has a key or login of its own, and for
// the instance only with several.
func TestServerCardHandler_WhoNeedsAKey(t *testing.T) {
	cfg := &config.Config{HTTPAuth: config.HTTPAuthToken}
	for _, tc := range []struct {
		name        string
		served      []wiring.HTTPInstance
		keyRequired bool
		urlListed   bool
		urlRequired bool
	}{
		{"one instance with a key", []wiring.HTTPInstance{{DefaultKey: "op"}}, false, false, false},
		{"one instance with a login", []wiring.HTTPInstance{{HasLogin: true}}, false, false, false},
		{"one instance without", []wiring.HTTPInstance{{}}, true, false, false},
		{"several, the second keyed", []wiring.HTTPInstance{{Name: "a"}, {Name: "b", DefaultKey: "op"}}, false, true, true},
		{"several, the first with a login", []wiring.HTTPInstance{{Name: "a", HasLogin: true}, {Name: "b"}}, false, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := cardHeaders(t, cfg, tc.served)
			if got["X-Arcane-API-Key"] != tc.keyRequired {
				t.Errorf("X-Arcane-API-Key required %v, want %v", got["X-Arcane-API-Key"], tc.keyRequired)
			}
			if _, listed := got["X-Arcane-URL"]; listed != tc.urlListed || got["X-Arcane-URL"] != tc.urlRequired {
				t.Errorf("X-Arcane-URL listed %v required %v, want %v %v", listed, got["X-Arcane-URL"], tc.urlListed, tc.urlRequired)
			}
		})
	}
}

// TestConfigDigest_AnOperatorKeyWhereverItIs: the digest says whether the
// server has an operator key, the same whether it is ARCANE_API_KEY or an
// instance's, and differently from none.
func TestConfigDigest_AnOperatorKeyWhereverItIs(t *testing.T) {
	none := &config.Config{Instances: []config.Instance{{Name: "a"}, {Name: "b"}}}
	top := &config.Config{APIKey: "k", Instances: []config.Instance{{Name: "a"}, {Name: "b"}}}
	second := &config.Config{Instances: []config.Instance{{Name: "a"}, {Name: "b", APIKey: "k"}}}
	first := &config.Config{Instances: []config.Instance{{Name: "a", APIKey: "k"}, {Name: "b"}}}
	if configDigest(top) != configDigest(second) || configDigest(top) != configDigest(first) {
		t.Error("an operator key gives different digests depending on where it is")
	}
	if configDigest(none) == configDigest(top) {
		t.Error("the digest does not say whether there is an operator key")
	}
}

// TestKeyVerifier_EnvironmentAccessToken: /api/auth/me's 500 "Failed to get
// user information" (an environment access token, which Arcane's middleware
// accepts) passes the check in token mode without a token, where such a
// token built a server before client keys were checked, and stays refused
// where the key is a user's identity (apikey mode).
func TestKeyVerifier_EnvironmentAccessToken(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"title":"Internal Server Error","status":500,"detail":"Failed to get user information"}`))
	}))
	t.Cleanup(srv.Close)
	token := &config.Config{ArcaneURL: srv.URL, Timeout: 5 * time.Second, Instances: []config.Instance{{URL: srv.URL}}}
	if err := keyVerifier(token, nil, nil)(context.Background(), "", "arc_env_token"); err != nil {
		t.Errorf("token mode: %v, want the token accepted", err)
	}
	apikey := apikeyConfig(srv.URL)
	if err := keyVerifier(apikey, nil, nil)(context.Background(), "", "arc_env_token"); !errors.Is(err, wiring.ErrKeyRejected) {
		t.Errorf("apikey mode: %v, want it refused", err)
	}
}

// TestEndpointParts_CheckTimeout: endpoint mode's key checks are bounded at
// 3 s; otherwise the gate keeps its own default.
func TestEndpointParts_CheckTimeout(t *testing.T) {
	ep, err := newEndpointParts(endpointConfig("loopback"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := ep.checkTimeout(); got != 3*time.Second {
		t.Errorf("endpoint mode: %s, want 3s", got)
	}
	if got := (endpointParts{}).checkTimeout(); got != 0 {
		t.Errorf("outside endpoint mode: %s, want the gate's default (0)", got)
	}
}
