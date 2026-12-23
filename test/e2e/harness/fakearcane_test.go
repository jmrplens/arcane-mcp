// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package harness

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/api"
)

// fakeCall sends one request to the fake and decodes its JSON answer.
func fakeCall(t *testing.T, f *FakeArcane, method, path string, header map[string]string, body string) (status int, answer map[string]any) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, f.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range header {
		req.Header.Set(k, v)
	}
	resp, err := f.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err = json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("%s %s: answer %q is no JSON object: %v", method, path, raw, err)
	}
	return resp.StatusCode, out
}

// Every route of the fake, the public version read, the session calls and
// the credential gate, with what each answers and whether it is recorded.
func TestFakeArcane_Routes(t *testing.T) {
	key := map[string]string{"X-API-Key": "key-1"}
	tests := []struct {
		name         string
		method, path string
		header       map[string]string
		body         string
		wantStatus   int
		wantRecorded bool
		// check, when set, looks at the decoded answer.
		check func(map[string]any) bool
	}{
		{name: "public version", method: http.MethodGet, path: "/api/version", wantStatus: 200, check: func(m map[string]any) bool {
			return m["currentVersion"] == strings.TrimSpace(api.ArcaneVersion)
		}},
		{name: "version with a key", method: http.MethodGet, path: "/api/version", header: key, wantStatus: 400, wantRecorded: true},
		{name: "version with a bearer", method: http.MethodGet, path: "/api/version", header: map[string]string{"Authorization": "Bearer x"}, wantStatus: 400, wantRecorded: true},
		{name: "version with a cookie", method: http.MethodGet, path: "/api/version", header: map[string]string{"Cookie": "token=x"}, wantStatus: 400, wantRecorded: true},
		{name: "version posted", method: http.MethodPost, path: "/api/version", wantStatus: 400, wantRecorded: true},
		{name: "login, bad JSON", method: http.MethodPost, path: "/api/auth/login", body: "{", wantStatus: 400, wantRecorded: true},
		{name: "login, wrong password", method: http.MethodPost, path: "/api/auth/login", body: `{"username":"arcane","password":"no"}`, wantStatus: 401, wantRecorded: true},
		{name: "login, wrong user", method: http.MethodPost, path: "/api/auth/login", body: `{"username":"root","password":"arcane-admin"}`, wantStatus: 401, wantRecorded: true},
		{name: "refresh, bad JSON", method: http.MethodPost, path: "/api/auth/refresh", body: "{", wantStatus: 400, wantRecorded: true},
		{name: "refresh, empty token", method: http.MethodPost, path: "/api/auth/refresh", body: `{"refreshToken":""}`, wantStatus: 401, wantRecorded: true},
		{name: "refresh, unknown token", method: http.MethodPost, path: "/api/auth/refresh", body: `{"refreshToken":"refresh-9"}`, wantStatus: 401, wantRecorded: true},
		{name: "no credential", method: http.MethodGet, path: "/api/agents/0/containers", wantStatus: 401, wantRecorded: true},
		{name: "unknown key", method: http.MethodGet, path: "/api/agents/0/containers", header: map[string]string{"X-API-Key": "nope"}, wantStatus: 401, wantRecorded: true},
		{name: "unknown bearer", method: http.MethodGet, path: "/api/agents/0/containers", header: map[string]string{"Authorization": "Bearer nope"}, wantStatus: 401, wantRecorded: true},
		{name: "me", method: http.MethodGet, path: "/api/auth/me", header: key, wantStatus: 200, wantRecorded: true},
		{name: "me posted", method: http.MethodPost, path: "/api/auth/me", header: key, wantStatus: 404, wantRecorded: true},
		{name: "container list", method: http.MethodGet, path: "/api/agents/7/containers", header: key, wantStatus: 200, wantRecorded: true, check: func(m map[string]any) bool {
			data, _ := m["data"].([]any)
			first, _ := data[0].(map[string]any)
			return len(data) == 2 && first["environmentId"] == "7"
		}},
		{name: "container get", method: http.MethodGet, path: "/api/agents/7/containers/c1", header: key, wantStatus: 200, wantRecorded: true, check: func(m map[string]any) bool {
			data, _ := m["data"].(map[string]any)
			return data["id"] == "c1" && data["environmentId"] == "7"
		}},
		{name: "container delete", method: http.MethodDelete, path: "/api/agents/7/containers/c1", header: key, wantStatus: 200, wantRecorded: true, check: func(m map[string]any) bool {
			data, _ := m["data"].(map[string]any)
			return data["message"] == "Container c1 deleted"
		}},
		{name: "list deleted", method: http.MethodDelete, path: "/api/agents/7/containers", header: key, wantStatus: 405, wantRecorded: true},
		{name: "container posted", method: http.MethodPost, path: "/api/agents/7/containers/c1", header: key, wantStatus: 405, wantRecorded: true},
		{name: "v2 path", method: http.MethodGet, path: "/api/environments/7/containers", header: key, wantStatus: 404, wantRecorded: true},
		{name: "too short", method: http.MethodGet, path: "/api/agents/7", header: key, wantStatus: 404, wantRecorded: true},
		{name: "too long", method: http.MethodGet, path: "/api/agents/7/containers/c1/logs", header: key, wantStatus: 404, wantRecorded: true},
		{name: "not under api", method: http.MethodGet, path: "/web/agents/7/containers", header: key, wantStatus: 404, wantRecorded: true},
		{name: "another collection", method: http.MethodGet, path: "/api/agents/7/images", header: key, wantStatus: 404, wantRecorded: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := NewFakeArcane("key-1")
			defer f.Close()
			status, answer := fakeCall(t, f, tt.method, tt.path, tt.header, tt.body)
			if status != tt.wantStatus {
				t.Fatalf("status %d, want %d: %v", status, tt.wantStatus, answer)
			}
			if tt.check != nil && !tt.check(answer) {
				t.Fatalf("answer %v", answer)
			}
			reqs := f.Requests()
			if recorded := len(reqs) == 1; recorded != tt.wantRecorded {
				t.Fatalf("recorded %v, want %v: %+v", recorded, tt.wantRecorded, reqs)
			}
			if tt.wantRecorded && (reqs[0].Status != tt.wantStatus || reqs[0].Method != tt.method || reqs[0].Path != tt.path) {
				t.Fatalf("recorded %+v", reqs[0])
			}
		})
	}
}

// A login issues a session whose bearer is accepted until Expire, and a
// refresh issues the next one; the counters follow.
func TestFakeArcane_Session(t *testing.T) {
	f := NewFakeArcane()
	defer f.Close()
	if f.SlowDelay != 30*time.Second {
		t.Fatalf("SlowDelay %v", f.SlowDelay)
	}
	status, answer := fakeCall(t, f, http.MethodPost, "/api/auth/login", nil, `{"username":"arcane","password":"arcane-admin"}`)
	data, _ := answer["data"].(map[string]any)
	if status != 200 || data["token"] != "access-1" || data["refreshToken"] != "refresh-1" || f.Logins() != 1 {
		t.Fatalf("login %d %v, logins %d", status, answer, f.Logins())
	}
	bearer := map[string]string{"Authorization": "Bearer access-1"}
	if status, _ = fakeCall(t, f, http.MethodGet, "/api/auth/me", bearer, ""); status != 200 {
		t.Fatalf("bearer refused: %d", status)
	}
	status, answer = fakeCall(t, f, http.MethodPost, "/api/auth/refresh", nil, `{"refreshToken":"refresh-1"}`)
	data, _ = answer["data"].(map[string]any)
	if status != 200 || data["token"] != "access-2" || f.Refreshes() != 1 {
		t.Fatalf("refresh %d %v, refreshes %d", status, answer, f.Refreshes())
	}
	if status, _ = fakeCall(t, f, http.MethodGet, "/api/auth/me", bearer, ""); status != 401 {
		t.Fatalf("the replaced bearer answered %d", status)
	}
	f.Expire()
	if status, _ = fakeCall(t, f, http.MethodGet, "/api/auth/me", map[string]string{"Authorization": "Bearer access-2"}, ""); status != 401 {
		t.Fatalf("an expired bearer answered %d", status)
	}
	if got := f.Requests(); len(got) != 5 || got[1].Bearer != "access-1" {
		t.Fatalf("requests %+v", got)
	}
}

// The "slow" container is held until Release or SlowDelay, and a client that
// leaves is recorded as 499.
func TestFakeArcane_SlowContainer(t *testing.T) {
	const path = "/api/agents/0/containers/slow"
	key := map[string]string{"X-API-Key": "k"}
	t.Run("released", func(t *testing.T) {
		f := NewFakeArcane("k")
		defer f.Close()
		close(f.Release)
		if status, _ := fakeCall(t, f, http.MethodGet, path, key, ""); status != 200 {
			t.Fatalf("status %d", status)
		}
		if got := <-f.Entered; got != path {
			t.Fatalf("entered %q", got)
		}
	})
	t.Run("delay passed", func(t *testing.T) {
		f := NewFakeArcane("k")
		defer f.Close()
		f.SlowDelay = time.Millisecond
		if status, _ := fakeCall(t, f, http.MethodGet, path, key, ""); status != 200 {
			t.Fatalf("status %d", status)
		}
	})
	t.Run("client gone", func(t *testing.T) {
		f := NewFakeArcane("k")
		defer f.Close()
		ctx, cancel := context.WithCancel(t.Context())
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, f.URL+path, http.NoBody)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("X-API-Key", "k")
		done := make(chan error, 1)
		go func() {
			resp, doErr := f.Client().Do(req)
			if doErr == nil {
				_ = resp.Body.Close()
			}
			done <- doErr
		}()
		<-f.Entered
		cancel()
		if err = <-done; !errors.Is(err, context.Canceled) {
			t.Fatalf("client error %v", err)
		}
		// The handler records once it sees the client gone.
		deadline := time.After(30 * time.Second)
		for len(f.Requests()) == 0 {
			select {
			case <-deadline:
				t.Fatal("the abandoned request was never recorded")
			case <-time.After(time.Millisecond):
			}
		}
		if got := f.Requests()[0]; got.Status != 499 {
			t.Fatalf("recorded %+v", got)
		}
	})
}
