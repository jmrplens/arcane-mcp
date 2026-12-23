// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build httpe2e

package httpe2e

import (
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/test/e2e/harness"
)

// healthyArcane is a fake Arcane behind a front that answers its health
// check while healthy is set.
type healthyArcane struct {
	URL     string
	fake    *harness.FakeArcane
	healthy atomic.Bool
}

func newHealthyArcane(t *testing.T) *healthyArcane {
	t.Helper()
	h := &healthyArcane{fake: fake(t)}
	h.healthy.Store(true)
	target, err := url.Parse(h.fake.URL)
	if err != nil {
		t.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(target)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/health" {
			if !h.healthy.Load() {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			_, _ = w.Write([]byte(`{"status":"UP"}`))
			return
		}
		proxy.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	h.URL = srv.URL
	return h
}

// containerCalls are the requests a fake saw outside /api/auth/.
func containerCalls(f *harness.FakeArcane) []harness.FakeRequest {
	var out []harness.FakeRequest
	for _, r := range f.Requests() {
		if !strings.HasPrefix(r.Path, "/api/auth/") {
			out = append(out, r)
		}
	}
	return out
}

// TestInstances_RoutedByHeader checks ARCANE_URL as a name=url list over
// HTTP: X-Arcane-URL (a name or a listed URL) sends the call to that
// instance with that instance's operator key, a missing header is 400 and
// an unlisted one 403 (JSON-RPC errors with a null id: the body is not
// read), a session stays on its instance, and /readyz reports each.
func TestInstances_RoutedByHeader(t *testing.T) {
	home, lab := newHealthyArcane(t), newHealthyArcane(t)
	cfg := harness.ServerConfig{
		ArcaneURL: "home=" + home.URL + ",lab=" + lab.URL,
		APIKey:    "home=" + testKey + ",lab=" + clientKeyA,
	}
	p := start(t, cfg)

	for _, tc := range []struct {
		header string
		to     *healthyArcane
		key    string
	}{{"home", home, testKey}, {lab.URL + "/", lab, clientKeyA}} {
		before := len(containerCalls(tc.to.fake))
		h := map[string]string{"X-Arcane-URL": tc.header}
		id := session(t, p, h)
		if r := do(t, http.MethodPost, p.URL, listCall(2, ""), withSession(h, id)); r.result() == nil || r.result()["isError"] == true {
			t.Fatalf("call on %s: %d %s", tc.header, r.Status, r.Body)
		}
		got := containerCalls(tc.to.fake)[before:]
		if len(got) != 1 || got[0].APIKey != tc.key {
			t.Errorf("%s: Arcane saw %+v", tc.header, got)
		}
		// The session is bound to its instance.
		other := map[string]string{"X-Arcane-URL": "lab"}
		if tc.header != "home" {
			other["X-Arcane-URL"] = "home"
		}
		expectStatus(t, do(t, http.MethodPost, p.URL, listCall(3, ""), withSession(other, id)), http.StatusForbidden, "the session on another instance")
	}

	for _, tc := range []struct {
		name   string
		header map[string]string
		status int
	}{
		{"missing", nil, http.StatusBadRequest},
		{"unlisted name", map[string]string{"X-Arcane-URL": "work"}, http.StatusForbidden},
		{"unlisted URL", map[string]string{"X-Arcane-URL": "http://169.254.169.254/latest"}, http.StatusForbidden},
	} {
		r := do(t, http.MethodPost, p.URL, initBody(), tc.header)
		if r.Status != tc.status || r.errorCode() != -100*tc.status || r.Messages[0]["id"] != nil {
			t.Errorf("%s: %d %s", tc.name, r.Status, r.Body)
		}
	}

	checkReadyzDegraded(t, p, lab)
	if !strings.Contains(p.Stderr(), "instance=home") || !strings.Contains(p.Stderr(), "instance=lab") {
		t.Errorf("the audit records do not name the instances:\n%s", p.Stderr())
	}
}

// checkReadyzDegraded checks /readyz with home and lab up, then with lab
// down.
func checkReadyzDegraded(t *testing.T, p *harness.Process, lab *healthyArcane) {
	t.Helper()
	if r := do(t, http.MethodGet, p.Base+"/readyz", "", nil); r.Status != http.StatusOK || r.Body != "ready\nhome: ok\nlab: ok\n" {
		t.Fatalf("/readyz: %d %q", r.Status, r.Body)
	}
	lab.healthy.Store(false)
	deadline := time.Now().Add(15 * time.Second)
	for {
		r := do(t, http.MethodGet, p.Base+"/readyz", "", nil)
		if r.Status == http.StatusOK && strings.HasPrefix(r.Body, "degraded\n") {
			if !strings.Contains(r.Body, "home: ok\n") || !strings.Contains(r.Body, "lab: arcane health check answered 503") {
				t.Errorf("degraded body %q", r.Body)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("/readyz never reported lab down: %d %q", r.Status, r.Body)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// TestInstances_StatelessAndAPIKeyMode: on the stateless transport in apikey
// mode each POST's key is checked on, and runs against, the instance it
// names.
func TestInstances_StatelessAndAPIKeyMode(t *testing.T) {
	home, lab := newMeArcane(t), newMeArcane(t)
	lab.valid = map[string]bool{clientKeyB: true}
	cfg := harness.ServerConfig{ArcaneURL: "home=" + home.URL + ",lab=" + lab.URL, Extra: map[string]string{"ARCANE_MCP_HTTP_AUTH": "apikey"}}
	p := startStateless(t, cfg)
	on := func(inst, key string) map[string]string {
		return stateless(map[string]string{"X-Arcane-URL": inst, "Authorization": "Bearer " + key})
	}
	if r := do(t, http.MethodPost, p.URL, listCall(1, ""), on("home", clientKeyA)); r.result() == nil {
		t.Fatalf("alice on home: %d %s", r.Status, r.Body)
	}
	checkRefused(t, do(t, http.MethodPost, p.URL, listCall(2, ""), on("lab", clientKeyA)), http.StatusUnauthorized, "", "", "alice on lab, which does not know her key")
	if r := do(t, http.MethodPost, p.URL, listCall(3, ""), on("lab", clientKeyB)); r.result() == nil {
		t.Fatalf("bob on lab: %d %s", r.Status, r.Body)
	}
	if got := containerCalls(lab.fake); len(got) != 1 || got[0].APIKey != clientKeyB {
		t.Errorf("lab saw %+v", got)
	}
	if got := containerCalls(home.fake); len(got) != 1 || got[0].APIKey != clientKeyA {
		t.Errorf("home saw %+v", got)
	}
}
