// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package arcane_test

// Cases for conditions gobco reported as evaluated only one way, and for
// mutants gremlins reported as surviving (make coverage-conditions /
// coverage-mutants PKG=./internal/arcane).

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
)

func TestClient_HasSession_APIKeyWithUsernameOnly_NoSession(t *testing.T) {
	c := mustClient(t, arcane.Options{BaseURL: "http://a", APIKey: "k", Username: "u"})
	if c.HasSession() {
		t.Fatal("a username without a password reports a session")
	}
	err := doErr(c, arcane.Request{Path: "/x", Session: true})
	if err == nil || !strings.Contains(err.Error(), "accepts only a logged-in session") {
		t.Fatalf("err = %v", err)
	}
}

func TestJSON_ExplicitMethod_Kept(t *testing.T) {
	f := newFake(t)
	c := mustClient(t, arcane.Options{BaseURL: f.srv.URL, APIKey: "k"})
	if err := c.JSON(context.Background(), arcane.Request{Method: http.MethodPost, Path: "/x"}, nil); err != nil {
		t.Fatalf("JSON: %v", err)
	}
	if got := f.last().Method; got != http.MethodPost {
		t.Fatalf("method = %q, want POST", got)
	}
}

func TestURL_InvalidEscape_KeptRaw(t *testing.T) {
	c := mustClient(t, arcane.Options{BaseURL: "http://h", APIKey: "k"})
	if got := c.URL("/x/%zz", nil); got != "http://h/api/x/%25zz" {
		t.Fatalf("URL() = %q", got)
	}
}

// TestDo_ConcurrentSession401_RenewsOnce sends two requests with the same
// token and answers the first one's 401 only after the second has been
// refused, renewed and replayed. The first must then reuse that renewal: the
// token it was refused with is stale, the client's current one is not.
// Before the stale token was taken from the refused request itself, the
// client's current token (already the replacement) was read as stale and the
// session was renewed a second time.
func TestDo_ConcurrentSession401_RenewsOnce(t *testing.T) {
	var (
		mu                sync.Mutex
		logins, refreshes int
		refused           int
	)
	replayed := make(chan struct{})
	var replayOnce sync.Once
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/auth/login":
			mu.Lock()
			logins++
			mu.Unlock()
			_, _ = io.WriteString(w, `{"success":true,"data":{"token":"t1","refreshToken":"r1"}}`)
		case "/api/auth/refresh":
			mu.Lock()
			refreshes++
			mu.Unlock()
			_, _ = io.WriteString(w, `{"success":true,"data":{"token":"t2","refreshToken":"r2"}}`)
		default:
			if r.Header.Get("Authorization") == "Bearer t2" {
				replayOnce.Do(func() { close(replayed) })
				_, _ = io.WriteString(w, `{"success":true}`)
				return
			}
			mu.Lock()
			refused++
			first := refused == 1
			mu.Unlock()
			if first {
				select {
				case <-replayed:
				case <-r.Context().Done():
				}
			}
			w.WriteHeader(http.StatusUnauthorized)
		}
	}))
	t.Cleanup(srv.Close)
	c := mustClient(t, arcane.Options{BaseURL: srv.URL, Username: "u", Password: "p"})
	var wg sync.WaitGroup
	for _, p := range []string{"/a", "/b"} {
		wg.Go(func() {
			if err := doErr(c, arcane.Request{Path: p}); err != nil {
				t.Errorf("Do(%s): %v", p, err)
			}
		})
	}
	wg.Wait()
	mu.Lock()
	defer mu.Unlock()
	if logins != 1 || refreshes != 1 {
		t.Fatalf("logins=%d refreshes=%d, want 1/1: the second refused request must reuse the first renewal", logins, refreshes)
	}
}

// roundTripFunc is an http.RoundTripper, for responses no real server sends
// (a response without its Request).
type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestDo_Session401WithoutRequest_RenewsByRefresh(t *testing.T) {
	var refreshes int
	reply := func(status int, body string) *http.Response {
		return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}
	}
	rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/api/auth/login":
			return reply(200, `{"success":true,"data":{"token":"t1","refreshToken":"r1"}}`), nil
		case "/api/auth/refresh":
			refreshes++
			return reply(200, `{"success":true,"data":{"token":"t2"}}`), nil
		}
		if r.Header.Get("Authorization") == "Bearer t2" {
			return reply(200, `{"success":true}`), nil
		}
		return reply(http.StatusUnauthorized, ``), nil
	})
	c := mustClient(t, arcane.Options{BaseURL: "http://arcane", Username: "u", Password: "p", HTTPClient: &http.Client{Transport: rt}})
	doOK(t, c, arcane.Request{Path: "/x"})
	if refreshes != 1 {
		t.Fatalf("refreshes = %d, want 1", refreshes)
	}
}

func TestDo_Session401WithoutRefreshToken_LogsInAgain(t *testing.T) {
	f := newFake(t)
	f.loginBody = `{"success":true,"data":{"token":"t1"}}`
	f.valid = "t1"
	c := mustClient(t, arcane.Options{BaseURL: f.srv.URL, Username: "u", Password: "p"})
	doOK(t, c, arcane.Request{Path: "/warmup"})
	f.mu.Lock()
	f.valid = "expired"
	f.mu.Unlock()
	err := doErr(c, arcane.Request{Path: "/x"})
	if arcane.StatusOf(err) != http.StatusUnauthorized {
		t.Fatalf("err = %v, want the replay's 401", err)
	}
	if l, r := f.counts(); l != 2 || r != 0 {
		t.Fatalf("logins=%d refreshes=%d, want 2/0: without a refresh token the renewal is a login", l, r)
	}
}

func TestAPIError_MessagePrecedence(t *testing.T) {
	tests := []struct {
		name, body, want string
	}{
		{"message wins over error string", `{"message":"m","error":"e"}`, "m"},
		{"message wins over error object", `{"message":"m","error":{"message":"inner"}}`, "m"},
		{"data message wins over error string", `{"data":{"message":"dm"},"error":"e"}`, "dm"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFake(t)
			f.resource = func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = io.WriteString(w, tt.body)
			}
			c := mustClient(t, arcane.Options{BaseURL: f.srv.URL, APIKey: "k"})
			var ae *arcane.APIError
			if err := doErr(c, arcane.Request{Path: "/p"}); !errors.As(err, &ae) || ae.Message != tt.want {
				t.Fatalf("err = %v, want message %q", err, tt.want)
			}
		})
	}
}

// TestDialWebSocket_ConcurrentSession401_RenewsOnce is the WebSocket twin of
// TestDo_ConcurrentSession401_RenewsOnce: the first dial's 401 is answered
// only after the second dial has been refused, renewed and redialled.
func TestDialWebSocket_ConcurrentSession401_RenewsOnce(t *testing.T) {
	var (
		mu                sync.Mutex
		logins, refreshes int
		refused           int
	)
	redialled := make(chan struct{})
	var once sync.Once
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/auth/login":
			mu.Lock()
			logins++
			mu.Unlock()
			_, _ = io.WriteString(w, `{"success":true,"data":{"token":"t1","refreshToken":"r1"}}`)
			return
		case "/api/auth/refresh":
			mu.Lock()
			refreshes++
			mu.Unlock()
			_, _ = io.WriteString(w, `{"success":true,"data":{"token":"t2","refreshToken":"r2"}}`)
			return
		}
		if r.Header.Get("Authorization") == "Bearer t2" {
			once.Do(func() { close(redialled) })
			wsEcho(t)(w, r)
			return
		}
		mu.Lock()
		refused++
		first := refused == 1
		mu.Unlock()
		if first {
			select {
			case <-redialled:
			case <-r.Context().Done():
			}
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	t.Cleanup(srv.Close)
	c := mustClient(t, arcane.Options{BaseURL: srv.URL, Username: "u", Password: "p"})
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			// Bounded, so a client that never redials fails instead of
			// waiting on the held 401 forever.
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			conn, err := c.DialWebSocket(ctx, "/ws/x", nil, false)
			if err != nil {
				t.Errorf("DialWebSocket: %v", err)
				return
			}
			defer func() { _ = conn.CloseNow() }()
			if _, _, err = conn.Read(context.Background()); err != nil {
				t.Errorf("Read: %v", err)
			}
		})
	}
	wg.Wait()
	mu.Lock()
	defer mu.Unlock()
	if logins != 1 || refreshes != 1 {
		t.Fatalf("logins=%d refreshes=%d, want 1/1", logins, refreshes)
	}
}

func TestStatusBoundary_400IsAnAPIError(t *testing.T) {
	t.Run("login", func(t *testing.T) {
		f := newFake(t)
		f.loginStatus = http.StatusBadRequest
		c := mustClient(t, arcane.Options{BaseURL: f.srv.URL, Username: "u", Password: "p"})
		if err := doErr(c, arcane.Request{Path: "/x"}); arcane.StatusOf(err) != http.StatusBadRequest {
			t.Fatalf("err = %v, want the login's 400 as an APIError", err)
		}
	})
	t.Run("websocket handshake", func(t *testing.T) {
		f := newFake(t)
		f.resource = func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"title":"Bad Request"}`)
		}
		c := mustClient(t, arcane.Options{BaseURL: f.srv.URL, APIKey: "k"})
		conn, err := c.DialWebSocket(context.Background(), "/ws/x", nil, false)
		if err == nil {
			_ = conn.CloseNow()
		}
		var ae *arcane.APIError
		if !errors.As(err, &ae) || ae.Status != http.StatusBadRequest || ae.Title != "Bad Request" {
			t.Fatalf("err = %v, want a 400 APIError", err)
		}
	})
	t.Run("websocket handshake below 400", func(t *testing.T) {
		f := newFake(t)
		f.resource = func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }
		c := mustClient(t, arcane.Options{BaseURL: f.srv.URL, APIKey: "k"})
		conn, err := c.DialWebSocket(context.Background(), "/ws/x", nil, false)
		if err == nil {
			_ = conn.CloseNow()
		}
		if err == nil || arcane.StatusOf(err) != 0 || !strings.Contains(err.Error(), "arcane: websocket /ws/x") {
			t.Fatalf("err = %v, want a handshake failure that is not an APIError", err)
		}
	})
}
