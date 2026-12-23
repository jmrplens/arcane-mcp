// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/config"
	"github.com/jmrplens/arcane-mcp/v3/internal/wiring"
)

func init() {
	configKeys = append(configKeys, "ARCANE_MCP_INSTANCE",
		"ARCANE_MCP_HTTP_TLS_CERT", "ARCANE_MCP_HTTP_TLS_KEY", "ARCANE_MCP_HTTP_SOCKET_MODE", "ARCANE_MCP_HTTP_DRAIN_DELAY", "ARCANE_MCP_HTTP_ALLOW_PLAINTEXT")
}

// twoArcanes returns two fake Arcanes (home, lab), each recording keys, and
// a configuration listing them with per-instance operator keys.
func twoArcanes(t *testing.T) (home, lab *fakeArcane, cfg *config.Config) {
	t.Helper()
	home, lab = newFakeArcane(t), newFakeArcane(t)
	cfg = &config.Config{
		Timeout: 5 * time.Second,
		Instances: []config.Instance{
			{Name: "home", URL: home.srv.URL, APIKey: "home-op", EnvironmentID: "0"},
			{Name: "lab", URL: lab.srv.URL, EnvironmentID: "3"},
		},
	}
	return home, lab, cfg
}

func TestHTTPHandler_Instances_RoutedByHeader(t *testing.T) {
	home, lab, cfg := twoArcanes(t)
	var logs syncBuffer
	setLogger(t, &logs)
	srv := httpServer(t, cfg, wiring.Options{})
	for _, h := range []http.Header{
		{wiring.InstanceHeader: {"home"}},
		{wiring.InstanceHeader: {lab.srv.URL}, wiring.APIKeyHeader: {"alice"}},
	} {
		cs, err := connectHTTP(t, srv.URL, h)
		if err != nil {
			t.Fatalf("connect %v: %v", h, err)
		}
		if res := callList(t, cs); res.IsError {
			t.Fatalf("call %v: %+v", h, res.Content)
		}
	}
	if got := strings.Join(home.seen(), ","); got != "home-op" {
		t.Errorf("home saw %q", got)
	}
	if got := strings.Join(lab.seen(), ","); got != "alice" {
		t.Errorf("lab saw %q", got)
	}
	if _, err := connectHTTP(t, srv.URL, http.Header{}); err == nil {
		t.Error("connected without naming an instance")
	}
	if _, err := connectHTTP(t, srv.URL, http.Header{wiring.InstanceHeader: {"http://169.254.169.254"}}); err == nil {
		t.Error("connected to an unlisted URL")
	}
	for _, want := range []string{"instance=home", "instance=lab"} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("no audit record with %s:\n%s", want, logs.String())
		}
	}
}

// TestHTTPHandler_Instances_APIKeyModeChecksTheChosenInstance: the key is
// checked with /api/auth/me on the instance the request names.
func TestHTTPHandler_Instances_APIKeyModeChecksTheChosenInstance(t *testing.T) {
	home, lab := newKeyedArcane(t, "arc_alice"), newKeyedArcane(t)
	cfg := apikeyConfig("")
	cfg.Instances = []config.Instance{{Name: "home", URL: home.srv.URL, EnvironmentID: "0"}, {Name: "lab", URL: lab.srv.URL, EnvironmentID: "0"}}
	srv := httpServer(t, cfg, wiring.Options{})
	if _, err := connectHTTP(t, srv.URL, http.Header{"Authorization": {"Bearer arc_alice"}, wiring.InstanceHeader: {"home"}}); err != nil {
		t.Fatalf("home: %v", err)
	}
	if _, err := connectHTTP(t, srv.URL, http.Header{"Authorization": {"Bearer arc_alice"}, wiring.InstanceHeader: {"lab"}}); err == nil {
		t.Fatal("a key lab refuses connected to lab")
	}
	// Each request the SDK client made (server/discover, initialize) was
	// checked on lab, and refused there.
	got := lab.requests()
	if len(got) == 0 {
		t.Fatal("lab was never asked")
	}
	for _, r := range got {
		if r != "/api/auth/me arc_alice" {
			t.Fatalf("lab saw %q", got)
		}
	}
	// home checked the key once (then it was cached), and saw nothing of lab's.
	if seen := home.requests(); len(seen) != 1 || seen[0] != "/api/auth/me arc_alice" {
		t.Fatalf("home saw %q", seen)
	}
	if err := keyVerifier(cfg, nil, nil)(context.Background(), "work", "arc_alice"); err == nil {
		t.Fatal("a check against an unlisted instance")
	}
}

func TestReadinessSet_ReportsEachInstance(t *testing.T) {
	var okStatus, downStatus atomic.Int32
	okStatus.Store(http.StatusOK)
	downStatus.Store(http.StatusOK)
	home, _ := fakeHealth(t, &okStatus)
	lab, _ := fakeHealth(t, &downStatus)
	stopping := make(chan struct{})
	rs := newReadinessSet([]config.Instance{{Name: "home", URL: home.URL}, {Name: "lab", URL: lab.URL}}, false, stopping)
	if code, body := probe(t, rs); code != http.StatusOK || body != "ready\nhome: ok\nlab: ok\n" {
		t.Fatalf("both up: %d %q", code, body)
	}
	set, _ := rs.(*readinessSet)
	for _, rd := range set.checks {
		rd.now = func() time.Time { return time.Now().Add(time.Hour) }
	}
	downStatus.Store(http.StatusBadGateway)
	if code, body := probe(t, rs); code != http.StatusOK || body != "degraded\nhome: ok\nlab: arcane health check answered 502\n" {
		t.Fatalf("lab down: %d %q", code, body)
	}
	okStatus.Store(http.StatusBadGateway)
	for _, rd := range set.checks {
		rd.now = func() time.Time { return time.Now().Add(2 * time.Hour) }
	}
	if code, body := probe(t, rs); code != http.StatusServiceUnavailable || !strings.HasPrefix(body, "not ready: no Arcane instance answers\n") || strings.Contains(body, "127.0.0.1") {
		t.Fatalf("both down: %d %q", code, body)
	}
	close(stopping)
	if code, body := probe(t, rs); code != http.StatusServiceUnavailable || body != "not ready: shutting down\n" {
		t.Fatalf("stopping: %d %q", code, body)
	}
	if _, single := newReadinessSet([]config.Instance{{URL: home.URL}}, false, stopping).(*readiness); !single {
		t.Fatal("one instance does not get the single check")
	}
}

// TestRealMain_Stdio_ServesTheChosenInstance: with several instances a
// stdio server serves ARCANE_MCP_INSTANCE's, with its key, and names it in
// the audit log.
func TestRealMain_Stdio_ServesTheChosenInstance(t *testing.T) {
	home, lab := newFakeArcane(t), newFakeArcane(t)
	isolate(t, map[string]string{
		"ARCANE_URL": "home=" + home.srv.URL + ",lab=" + lab.srv.URL, "ARCANE_API_KEY": "home=k1,lab=k2", "ARCANE_MCP_INSTANCE": "lab",
	})
	st, ct := mcp.NewInMemoryTransports()
	var errb syncBuffer
	done := make(chan int, 1)
	go func() { done <- realMain(context.Background(), nil, io.Discard, &errb, st) }()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "t", Version: "t"}, nil).Connect(context.Background(), ct, nil)
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if res := callList(t, cs); res.IsError {
		t.Fatalf("call failed: %+v", res.Content)
	}
	_ = cs.Close()
	if code := <-done; code != 0 {
		t.Fatalf("code = %d, stderr = %s", code, errb.String())
	}
	if len(home.seen()) != 0 || strings.Join(lab.seen(), ",") != "k2" {
		t.Fatalf("home saw %v, lab saw %v", home.seen(), lab.seen())
	}
	if !strings.Contains(errb.String(), "instance=lab") {
		t.Fatalf("the audit record does not name the instance:\n%s", errb.String())
	}
}

func TestRealMain_Stdio_SeveralInstancesWithoutAChoice_ExitsTwo(t *testing.T) {
	isolate(t, map[string]string{"ARCANE_URL": "home=http://a,lab=http://b", "ARCANE_API_KEY": "home=k1"})
	var errb bytes.Buffer
	if code := realMain(context.Background(), nil, io.Discard, &errb, nil); code != 2 || !strings.Contains(errb.String(), "set ARCANE_MCP_INSTANCE") {
		t.Fatalf("code %d, stderr %q", code, errb.String())
	}
}

func TestInstancesOf_CodeBuiltConfiguration(t *testing.T) {
	got := instancesOf(&config.Config{ArcaneURL: "http://a", APIKey: "k", EnvironmentID: "2"})
	if len(got) != 1 || got[0] != (config.Instance{URL: "http://a", APIKey: "k", EnvironmentID: "2"}) {
		t.Fatalf("%+v", got)
	}
}

// TestHTTPHandler_Instances_ForgetsAKeyOnItsInstanceOnly: in apikey mode a
// key lab stops accepting during a call is checked again on lab only; home
// keeps serving it from the cache.
func TestHTTPHandler_Instances_ForgetsAKeyOnItsInstanceOnly(t *testing.T) {
	home, lab := newKeyedArcane(t, "arc_alice"), newKeyedArcane(t, "arc_alice")
	cfg := apikeyConfig("")
	cfg.Instances = []config.Instance{{Name: "home", URL: home.srv.URL, EnvironmentID: "0"}, {Name: "lab", URL: lab.srv.URL, EnvironmentID: "0"}}
	srv := httpServer(t, cfg, wiring.Options{})
	on := func(inst string) http.Header {
		return http.Header{"Authorization": {"Bearer arc_alice"}, wiring.InstanceHeader: {inst}}
	}
	sessions := map[string]*mcp.ClientSession{}
	for _, inst := range []string{"home", "lab"} {
		cs, err := connectHTTP(t, srv.URL, on(inst))
		if err != nil {
			t.Fatalf("%s: %v", inst, err)
		}
		sessions[inst] = cs
	}
	lab.mu.Lock()
	lab.valid["arc_alice"] = false
	lab.mu.Unlock()
	if res := callList(t, sessions["lab"]); !res.IsError {
		t.Fatal("a call with the key lab revoked succeeded")
	}
	if res := callList(t, sessions["home"]); res.IsError {
		t.Fatalf("home: %+v", res.Content)
	}
	checks := func(f *keyedArcane) int {
		n := 0
		for _, r := range f.requests() {
			if strings.HasPrefix(r, "/api/auth/me ") {
				n++
			}
		}
		return n
	}
	if _, err := sessions["lab"].CallTool(context.Background(), &mcp.CallToolParams{Name: "arcane_execute_action", Arguments: map[string]any{"action": "container.list"}}); err == nil {
		t.Fatal("lab served the key after Arcane refused it")
	}
	if checks(lab) < 2 || checks(home) != 1 {
		t.Fatalf("key checks: home %d (want 1), lab %d (want it checked again)", checks(home), checks(lab))
	}
}

// TestReadiness_RedirectToAnotherHost_NotFollowed: a health check that
// Arcane (or something in front of it) redirects elsewhere is not
// followed.
func TestReadiness_RedirectToAnotherHost_NotFollowed(t *testing.T) {
	var status atomic.Int32
	status.Store(http.StatusOK)
	other, calls := fakeHealth(t, &status)
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+r.URL.Path, http.StatusFound)
	}))
	t.Cleanup(redirect.Close)
	code, body := probe(t, newReadiness(redirect.URL, false, make(chan struct{})))
	if code != http.StatusServiceUnavailable || body != "not ready: arcane health check redirected to another host\n" || calls.Load() != 0 {
		t.Fatalf("%d %q, other host asked %d times", code, body, calls.Load())
	}
}
