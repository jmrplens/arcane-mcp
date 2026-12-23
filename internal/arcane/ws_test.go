// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package arcane_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/coder/websocket"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/netfixture"
)

// wsEcho upgrades, sends the request's credentials and query back as one
// text message, then closes normally.
func wsEcho(t *testing.T) http.HandlerFunc {
	t.Helper()
	return func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Errorf("Accept: %v", err)
			return
		}
		msg := "key=" + r.Header.Get("X-API-Key") + ";auth=" + r.Header.Get("Authorization") + ";ua=" + r.Header.Get("User-Agent") + ";q=" + r.URL.RawQuery
		_ = conn.Write(r.Context(), websocket.MessageText, []byte(msg))
		_ = conn.Close(websocket.StatusNormalClosure, "")
	}
}

func readOne(t *testing.T, conn *websocket.Conn) string {
	t.Helper()
	defer func() { _ = conn.CloseNow() }()
	_, data, err := conn.Read(context.Background())
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	return string(data)
}

func TestDialWebSocket_APIKey_SendsHeaderAndQuery(t *testing.T) {
	f := newFake(t)
	f.resource = wsEcho(t)
	c := mustClient(t, arcane.Options{BaseURL: f.srv.URL, APIKey: "k1", UserAgent: "ua1"})
	conn, err := c.DialWebSocket(context.Background(), "/agents/0/ws/containers/abc/logs", url.Values{"follow": {"true"}}, false)
	if err != nil {
		t.Fatalf("DialWebSocket: %v", err)
	}
	if got := readOne(t, conn); got != "key=k1;auth=;ua=ua1;q=follow=true" {
		t.Fatalf("server saw %q", got)
	}
}

func TestDialWebSocket_TLS_UsesWSS(t *testing.T) {
	srv := httptest.NewTLSServer(wsEcho(t))
	defer srv.Close()
	c := mustClient(t, arcane.Options{BaseURL: srv.URL, APIKey: "k", HTTPClient: srv.Client()})
	conn, err := c.DialWebSocket(context.Background(), "/ws/stats", nil, false)
	if err != nil {
		t.Fatalf("DialWebSocket: %v", err)
	}
	if got := readOne(t, conn); !strings.HasPrefix(got, "key=k;") {
		t.Fatalf("server saw %q", got)
	}
}

func TestDialWebSocket_Session_SendsBearer(t *testing.T) {
	f := newFake(t)
	f.next = []string{"t1"}
	f.resource = wsEcho(t)
	c := mustClient(t, arcane.Options{BaseURL: f.srv.URL, APIKey: "k", Username: "u", Password: "p"})
	conn, err := c.DialWebSocket(context.Background(), "/ws/x", nil, true)
	if err != nil {
		t.Fatalf("DialWebSocket: %v", err)
	}
	if got := readOne(t, conn); !strings.HasPrefix(got, "key=;auth=Bearer t1;") {
		t.Fatalf("server saw %q", got)
	}
}

func TestDialWebSocket_Session401_RenewsAndRedials(t *testing.T) {
	f := newFake(t)
	f.next = []string{"t1", "t2"}
	f.valid = "t2"
	f.resource = wsEcho(t)
	c := mustClient(t, arcane.Options{BaseURL: f.srv.URL, Username: "u", Password: "p"})
	conn, err := c.DialWebSocket(context.Background(), "/ws/x", nil, false)
	if err != nil {
		t.Fatalf("DialWebSocket: %v", err)
	}
	if got := readOne(t, conn); !strings.Contains(got, "auth=Bearer t2") {
		t.Fatalf("server saw %q", got)
	}
	if l, r := f.counts(); l != 1 || r != 1 {
		t.Fatalf("logins=%d refreshes=%d, want 1/1", l, r)
	}
}

func TestDialWebSocket_Unauthorized_ReturnsAPIError(t *testing.T) {
	f := newFake(t)
	f.resource = func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"title":"Unauthorized","detail":"invalid API key"}`)
	}
	c := mustClient(t, arcane.Options{BaseURL: f.srv.URL, APIKey: "bad"})
	_, err := c.DialWebSocket(context.Background(), "/ws/x", nil, false)
	var ae *arcane.APIError
	if !errors.As(err, &ae) {
		t.Fatalf("err = %T %v, want *APIError", err, err)
	}
	if ae.Status != http.StatusUnauthorized || ae.Detail != "invalid API key" || ae.Path != "/ws/x" {
		t.Fatalf("APIError = %+v", ae)
	}
	if n := len(f.resourceRequests()); n != 1 {
		t.Fatalf("dials = %d, want 1 (API keys are not renewed)", n)
	}
}

func TestDialWebSocket_Failures_ReturnError(t *testing.T) {
	dead := netfixture.DeadEndpoint(t)
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "not a websocket")
	}))
	defer plain.Close()
	loginFails := newFake(t)
	loginFails.loginStatus = http.StatusUnauthorized

	tests := []struct {
		name       string
		opts       arcane.Options
		session    bool
		want       string
		wantStatus int
	}{
		{"connection fails", arcane.Options{BaseURL: dead, APIKey: "k"}, false, "arcane: websocket /ws/x", 0},
		{"no upgrade", arcane.Options{BaseURL: plain.URL, APIKey: "k"}, false, "arcane: websocket /ws/x", 0},
		{"session only with API key", arcane.Options{BaseURL: plain.URL, APIKey: "k"}, true, "needs a logged-in session", 0},
		{"login rejected", arcane.Options{BaseURL: loginFails.srv.URL, Username: "u", Password: "p"}, false, "invalid credentials", http.StatusUnauthorized},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := mustClient(t, tt.opts)
			conn, err := c.DialWebSocket(context.Background(), "/ws/x", nil, tt.session)
			if err == nil {
				_ = conn.CloseNow()
				t.Fatal("DialWebSocket succeeded")
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want containing %q", err, tt.want)
			}
			if got := arcane.StatusOf(err); got != tt.wantStatus {
				t.Fatalf("StatusOf = %d, want %d", got, tt.wantStatus)
			}
		})
	}
}
