// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build httpe2e

package httpe2e

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/test/e2e/harness"
)

// Endpoint mode (D56): the binary started with --http and no ARCANE_URL,
// no credential and no token serves each client's own Arcane.

// endpointConfig is endpoint mode whose clients' Arcane may be on loopback
// (the fakes are), plus extra variables.
func endpointConfig(extra ...string) harness.ServerConfig {
	cfg := harness.ServerConfig{Extra: map[string]string{"ARCANE_MCP_HTTP_ARCANE_NETWORKS": "loopback"}}
	for i := 0; i+1 < len(extra); i += 2 {
		cfg.Extra[extra[i]] = extra[i+1]
	}
	return cfg
}

// listOn runs container.list through rc and fails on an error.
func listOn(t *testing.T, rc *harness.RemoteCaller) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	res, err := rc.Call(ctx, "container.list", nil, false)
	if err != nil || res.IsError {
		t.Fatalf("container.list: %v %+v", err, res)
	}
}

// onlyKey fails unless f was called, and only with key.
func onlyKey(t *testing.T, f *harness.FakeArcane, key string) {
	t.Helper()
	for _, r := range f.Requests() {
		if r.APIKey != key {
			t.Errorf("%s saw %+v", f.URL, r)
		}
	}
	if len(containerCalls(f)) == 0 {
		t.Fatalf("no call reached %s", f.URL)
	}
}

// TestEndpoint_TwoClientsTwoArcanes, stateful and stateless: each client's
// key is checked on its own Arcane and its calls go there alone; a key on
// the other's Arcane is refused; the startup line says what clients send.
func TestEndpoint_TwoClientsTwoArcanes(t *testing.T) {
	for _, stateless := range []string{"false", "true"} {
		t.Run("stateless="+stateless, func(t *testing.T) {
			a, b := harness.NewFakeArcane(clientKeyA), harness.NewFakeArcane(clientKeyB)
			t.Cleanup(a.Close)
			t.Cleanup(b.Close)
			p := start(t, endpointConfig("ARCANE_MCP_HTTP_STATELESS", stateless))
			listOn(t, connect(t, p, "dynamic", http.Header{"X-Arcane-URL": {a.URL}, "X-Arcane-API-Key": {clientKeyA}}))
			listOn(t, connect(t, p, "dynamic", http.Header{"X-Arcane-URL": {b.URL + "/"}, "Authorization": {"Bearer " + clientKeyB}}))
			onlyKey(t, a, clientKeyA)
			onlyKey(t, b, clientKeyB)
			crossed := do(t, http.MethodPost, p.URL, initBody(), map[string]string{"X-Arcane-URL": b.URL, "X-Arcane-API-Key": clientKeyA})
			if crossed.Status != http.StatusUnauthorized {
				t.Fatalf("A's key on B's Arcane: %d %s", crossed.Status, crossed.Body)
			}
			for _, r := range containerCalls(b) {
				if r.APIKey == clientKeyA {
					t.Fatalf("B served A's key: %+v", r)
				}
			}
			logs := p.Stderr()
			if !strings.Contains(logs, "endpoint mode") || !strings.Contains(logs, "arcaneNetworks=loopback") {
				t.Errorf("no endpoint mode startup line:\n%s", logs)
			}
			if strings.Contains(logs, clientKeyA) || strings.Contains(logs, clientKeyB) {
				t.Errorf("a key reached the log:\n%s", logs)
			}
		})
	}
}

// TestEndpoint_DefaultNetworksRefuseLoopback: with the default network list
// (public) a client's Arcane on loopback is refused, by address at the gate
// and by name at the dial, and never reached; a missing URL or key is
// refused before anything else.
func TestEndpoint_DefaultNetworksRefuseLoopback(t *testing.T) {
	a := harness.NewFakeArcane(clientKeyA)
	t.Cleanup(a.Close)
	p := start(t, harness.ServerConfig{})
	port := a.URL[strings.LastIndex(a.URL, ":")+1:]
	for _, u := range []string{a.URL, "http://localhost:" + port} {
		got := do(t, http.MethodPost, p.URL, initBody(), map[string]string{"X-Arcane-URL": u, "X-Arcane-API-Key": clientKeyA})
		if got.Status != http.StatusForbidden || strings.Contains(got.Body, port) {
			t.Errorf("%s: %d %s", u, got.Status, got.Body)
		}
	}
	if n := len(a.Requests()); n != 0 {
		t.Fatalf("the loopback Arcane was reached %d times", n)
	}
	if got := do(t, http.MethodPost, p.URL, initBody(), map[string]string{"X-Arcane-API-Key": clientKeyA}); got.Status != http.StatusBadRequest {
		t.Errorf("no URL: %d %s", got.Status, got.Body)
	}
	if got := do(t, http.MethodPost, p.URL, initBody(), map[string]string{"X-Arcane-URL": "https://arcane.example.com"}); got.Status != http.StatusUnauthorized {
		t.Errorf("no key: %d %s", got.Status, got.Body)
	}
	ready := do(t, http.MethodGet, p.Base+"/readyz", "", nil)
	if ready.Status != http.StatusOK {
		t.Errorf("/readyz: %d %s", ready.Status, ready.Body)
	}
}

// TestEndpoint_RefusedCombinations: endpoint mode refuses to start with what
// would hand a client's Arcane something of the operator's.
func TestEndpoint_RefusedCombinations(t *testing.T) {
	for name, extra := range map[string][]string{
		"token":         {"ARCANE_MCP_HTTP_TOKEN", strings.Repeat("t", 32)},
		"operator key":  {"ARCANE_API_KEY", testKey},
		"skip TLS":      {"ARCANE_SKIP_TLS_VERIFY", "true"},
		"token mode":    {"ARCANE_MCP_HTTP_AUTH", "token"},
		"bad networks":  {"ARCANE_MCP_HTTP_ARCANE_NETWORKS", "intranet"},
		"instance pick": {"ARCANE_MCP_INSTANCE", "home"},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if p, err := harness.StartHTTP(ctx, binary, t.TempDir(), endpointConfig(extra...)); err == nil {
				_ = p.Stop(5 * time.Second)
				t.Fatalf("started with %v", extra)
			} else if !strings.Contains(err.Error(), "without ARCANE_URL") && !strings.Contains(err.Error(), "ARCANE_MCP_HTTP_ARCANE_NETWORKS") {
				t.Errorf("%v: %v", extra, err)
			}
		})
	}
}
