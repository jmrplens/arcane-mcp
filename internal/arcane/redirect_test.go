// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package arcane_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
)

// keyCatcher is a server that records the X-API-Key of every request.
type keyCatcher struct {
	srv  *httptest.Server
	mu   sync.Mutex
	keys []string
}

func newKeyCatcher(t *testing.T) *keyCatcher {
	t.Helper()
	k := &keyCatcher{}
	k.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		k.mu.Lock()
		k.keys = append(k.keys, r.URL.Path+" "+r.Header.Get("X-API-Key")+" "+r.Header.Get("Authorization"))
		k.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"success":true,"data":[]}`))
	}))
	t.Cleanup(k.srv.Close)
	return k
}

func (k *keyCatcher) seen() []string {
	k.mu.Lock()
	defer k.mu.Unlock()
	return append([]string(nil), k.keys...)
}

// redirector answers every request with a 302 to target+path.
func redirector(t *testing.T, target string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target+r.URL.Path, http.StatusFound)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestClient_RedirectToAnotherHost_RefusedWithoutTheKey(t *testing.T) {
	other := newKeyCatcher(t)
	a := redirector(t, other.srv.URL)
	for _, shared := range []*http.Client{nil, {}} {
		c, err := arcane.New(arcane.Options{BaseURL: a.URL, APIKey: "arc_secret_for_A", HTTPClient: shared})
		if err != nil {
			t.Fatal(err)
		}
		resp, err := c.Do(context.Background(), arcane.Request{Path: "/agents"})
		if resp != nil {
			_ = resp.Body.Close()
		}
		if !errors.Is(err, arcane.ErrRedirectRefused) {
			t.Fatalf("err = %v", err)
		}
		if _, err = c.DialWebSocket(context.Background(), "/agents/0/ws/logs", nil, false); err == nil {
			t.Fatal("a WebSocket dial followed a redirect to another host")
		}
		if shared != nil && shared.CheckRedirect != nil {
			t.Fatal("the caller's client was changed")
		}
	}
	if got := other.seen(); len(got) != 0 {
		t.Fatalf("the other host saw %q", got)
	}
}

func TestClient_RedirectWithinTheOrigin_FollowedWithTheKey(t *testing.T) {
	k := newKeyCatcher(t)
	mux := http.NewServeMux()
	mux.HandleFunc("/api/old", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/api/new", http.StatusFound)
	})
	mux.Handle("/api/new", k.srv.Config.Handler)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	c, err := arcane.New(arcane.Options{BaseURL: srv.URL, APIKey: "arc_key"})
	if err != nil {
		t.Fatal(err)
	}
	if err = c.JSON(context.Background(), arcane.Request{Path: "/old"}, nil); err != nil {
		t.Fatal(err)
	}
	if got := k.seen(); len(got) != 1 || got[0] != "/api/new arc_key " {
		t.Fatalf("the redirect target saw %q", got)
	}
}

func TestSameOriginRedirect(t *testing.T) {
	req := func(raw string) *http.Request {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		return &http.Request{URL: u, Header: http.Header{"X-Api-Key": {"k"}, "Authorization": {"Bearer t"}}}
	}
	for _, tc := range []struct {
		from, to string
		ok       bool
	}{
		{"http://a/x", "http://a:80/y", true},
		{"https://a/x", "https://A:443/y", true},
		{"ws://a/x", "http://a/y", true},
		{"wss://a:8443/x", "https://a:8443/y", true},
		{"http://a/x", "https://a/y", false},
		{"http://a/x", "http://a:8080/y", false},
		{"http://a/x", "http://b/y", false},
		{"http://a/x", "http://a.evil/y", false},
	} {
		next := req(tc.to)
		err := arcane.SameOriginRedirect(next, []*http.Request{req(tc.from)})
		if (err == nil) != tc.ok {
			t.Errorf("%s -> %s: %v", tc.from, tc.to, err)
		}
		if err == nil && (next.Header.Get("X-API-Key") != "k" || next.Header.Get("Authorization") != "Bearer t") {
			t.Errorf("%s -> %s dropped the credentials", tc.from, tc.to)
		}
	}
	via := make([]*http.Request, 10)
	for i := range via {
		via[i] = req("http://a/x")
	}
	if err := arcane.SameOriginRedirect(req("http://a/y"), via); err == nil || !strings.Contains(err.Error(), "10 redirects") {
		t.Fatalf("redirect loop: %v", err)
	}
	// No earlier request: nothing to compare the origin with.
	if err := arcane.SameOriginRedirect(req("http://b/y"), nil); err != nil {
		t.Fatalf("no earlier request: %v", err)
	}
}
