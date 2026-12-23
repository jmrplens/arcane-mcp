// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package estate

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// A non-problem body is kept up to 512 bytes and cut, marked, past that.
func TestParseAPIError_BodyCut(t *testing.T) {
	tests := []struct {
		name string
		body string
		want string
	}{
		{"at the limit", strings.Repeat("a", 512), strings.Repeat("a", 512)},
		{"past the limit", strings.Repeat("a", 513), strings.Repeat("a", 512) + "..."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ParseAPIError("GET", "/x", 502, []byte(tt.body)).Body; got != tt.want {
				t.Fatalf("Body has %d bytes, want %d", len(got), len(tt.want))
			}
		})
	}
}

// The client a Client makes for itself gives up after 30 seconds.
func TestClient_DefaultHTTPTimeout(t *testing.T) {
	if got := (&Client{}).httpClient().Timeout; got != 30*time.Second {
		t.Fatalf("timeout %v", got)
	}
	own := &http.Client{}
	if (&Client{HTTP: own}).httpClient() != own {
		t.Fatal("the given client was not used")
	}
}

// DefaultBackoff starts at 200 ms and settles at two seconds; a zero cur
// yields Initial even when Initial is above Max.
func TestBackoff_DefaultAndFirstStep(t *testing.T) {
	if DefaultBackoff != (Backoff{Initial: 200 * time.Millisecond, Max: 2 * time.Second, Factor: 2}) {
		t.Fatalf("DefaultBackoff %+v", DefaultBackoff)
	}
	if got := (Backoff{Initial: 5 * time.Second, Max: time.Second, Factor: 2}).Next(0); got != 5*time.Second {
		t.Fatalf("Next(0) = %v, want Initial", got)
	}
}

// An environment role mapped to an empty ID is as missing as an absent one.
func TestManager_EnvironmentID_EmptyIsMissing(t *testing.T) {
	m := Manager{Environments: map[string]string{RoleLocal: "0", RoleEdge: ""}}
	for _, role := range []string{RoleEdge, RoleSwarm} {
		if id, err := m.EnvironmentID(role); err == nil {
			t.Errorf("%s: got %q, want an error", role, id)
		}
	}
	if id, err := m.EnvironmentID(RoleLocal); err != nil || id != "0" {
		t.Errorf("local: %q %v", id, err)
	}
}

// recorder answers every request with status and body and keeps what it
// received.
type recorder struct {
	mu      sync.Mutex
	status  int
	body    string
	headers []http.Header
	bodies  []map[string]any
}

func (r *recorder) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	var in map[string]any
	_ = json.NewDecoder(req.Body).Decode(&in)
	r.mu.Lock()
	r.headers = append(r.headers, req.Header.Clone())
	r.bodies = append(r.bodies, in)
	r.mu.Unlock()
	w.WriteHeader(r.status)
	_, _ = w.Write([]byte(r.body))
}

func newRecorder(t *testing.T, status int, body string) (*recorder, *Client) {
	t.Helper()
	rec := &recorder{status: status, body: body}
	srv := httptest.NewServer(rec)
	t.Cleanup(srv.Close)
	return rec, &Client{BaseURL: srv.URL, APIKey: "k"}
}

// A request with a body says it is JSON, one without says nothing; any 2xx
// answer is a success.
func TestClient_Do_ContentTypeAndSuccessRange(t *testing.T) {
	tests := []struct {
		name    string
		method  string
		in      any
		status  int
		wantCT  string
		wantErr bool
	}{
		{"post with a body", http.MethodPost, map[string]string{"a": "b"}, 200, "application/json", false},
		{"get without one", http.MethodGet, nil, 200, "", false},
		{"299 is a success", http.MethodGet, nil, 299, "", false},
		{"300 is not", http.MethodGet, nil, 300, "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec, c := newRecorder(t, tt.status, `{}`)
			_, err := c.do(t.Context(), tt.method, "/x", tt.in)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err %v, want error %v", err, tt.wantErr)
			}
			if got := rec.headers[0].Get("Content-Type"); got != tt.wantCT {
				t.Fatalf("Content-Type %q, want %q", got, tt.wantCT)
			}
		})
	}
}

// The description is sent only when given, and an answer without an id or
// a key is refused.
func TestClient_CreateMyAPIKey(t *testing.T) {
	tests := []struct {
		name, description, answer string
		wantDescription           bool
		wantErr                   bool
	}{
		{"with a description", "e2e", `{"success":true,"data":{"id":"i","key":"k"}}`, true, false},
		{"without one", "", `{"success":true,"data":{"id":"i","key":"k"}}`, false, false},
		{"no id", "", `{"success":true,"data":{"key":"k"}}`, false, true},
		{"no key", "", `{"success":true,"data":{"id":"i"}}`, false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec, c := newRecorder(t, 200, tt.answer)
			key, err := c.CreateMyAPIKey(t.Context(), "name", tt.description)
			if (err != nil) != tt.wantErr {
				t.Fatalf("key %+v, err %v", key, err)
			}
			if _, sent := rec.bodies[0]["description"]; sent != tt.wantDescription {
				t.Fatalf("body %v", rec.bodies[0])
			}
		})
	}
}

// A refused container listing is the API's error, with its status.
func TestClient_ContainersReachable_KeepsTheStatus(t *testing.T) {
	_, c := newRecorder(t, 401, `{"title":"Unauthorized"}`)
	var apiErr *APIError
	if err := c.ContainersReachable(t.Context(), "0"); !errors.As(err, &apiErr) || apiErr.Status != 401 {
		t.Fatalf("err %v", err)
	}
}

// The estate's Arcane version is manager a's when a is registered, else the
// first manager's.
func TestRegister_ArcaneVersionIsManagerAs(t *testing.T) {
	tests := []struct {
		name  string
		order []string
		want  string
	}{
		{"b only", []string{ManagerB}, "v3.0.0"},
		{"a then b", []string{ManagerA, ManagerB}, "v3.0.1"},
		{"b then a", []string{ManagerB, ManagerA}, "v3.0.1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			versions := map[string]string{ManagerA: "v3.0.1", ManagerB: "v3.0.0"}
			var targets []ManagerTarget
			for _, name := range tt.order {
				fake := newFakeArcane()
				fake.version = versions[name]
				srv := httptest.NewServer(fake)
				t.Cleanup(srv.Close)
				targets = append(targets, ManagerTarget{Name: name, BaseURL: srv.URL})
			}
			got, _, err := Register(t.Context(), RegisterOptions{
				Managers: targets, Username: DefaultAdminUsername, Password: DefaultAdminPassword, APIKeyName: "e2e", Backoff: fast,
			})
			if err != nil || got.ArcaneVersion != tt.want {
				t.Fatalf("version %q, err %v; want %q", got.ArcaneVersion, err, tt.want)
			}
		})
	}
}

// counting answers GET /api/agents/{id} with status, counting the calls.
func counting(t *testing.T, status int) (calls *atomic.Int32, url string) {
	t.Helper()
	calls = &atomic.Int32{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"title":"` + http.StatusText(status) + `"}`))
	}))
	t.Cleanup(srv.Close)
	return calls, srv.URL
}

// A given backoff paces the polling: with an hour's first wait nothing is
// asked twice before the deadline, for Await as for Register.
func TestBackoff_GivenOneIsUsed(t *testing.T) {
	slow := Backoff{Initial: time.Hour, Max: time.Hour, Factor: 2}
	t.Run("await", func(t *testing.T) {
		calls, url := counting(t, http.StatusServiceUnavailable)
		e := &Estate{Version: SchemaVersion, Managers: map[string]Manager{ManagerA: {BaseURL: url, APIKey: "k", Environments: map[string]string{RoleLocal: "0"}}}}
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		if err := Await(ctx, e, AwaitOptions{Backoff: slow}); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("err %v", err)
		}
		if n := calls.Load(); n != 1 {
			t.Fatalf("asked %d times", n)
		}
	})
	t.Run("register", func(t *testing.T) {
		calls, url := counting(t, http.StatusServiceUnavailable)
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		_, _, err := Register(ctx, RegisterOptions{Managers: []ManagerTarget{{Name: ManagerA, BaseURL: url}}, Backoff: slow})
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("err %v", err)
		}
		if n := calls.Load(); n != 1 {
			t.Fatalf("asked %d times", n)
		}
	})
}

// 403 stops Await at once like 401; another API error is retried.
func TestAwait_WhichErrorsStop(t *testing.T) {
	t.Run("403 stops", func(t *testing.T) {
		calls, url := counting(t, http.StatusForbidden)
		e := &Estate{Version: SchemaVersion, Managers: map[string]Manager{ManagerA: {BaseURL: url, APIKey: "k", Environments: map[string]string{RoleLocal: "0"}}}}
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		if err := Await(ctx, e, AwaitOptions{Backoff: fast}); err == nil || errors.Is(err, context.DeadlineExceeded) || calls.Load() != 1 {
			t.Fatalf("err %v after %d calls, want the 403 at once", err, calls.Load())
		}
	})
	t.Run("500 is retried", func(t *testing.T) {
		calls, url := counting(t, http.StatusInternalServerError)
		e := &Estate{Version: SchemaVersion, Managers: map[string]Manager{ManagerA: {BaseURL: url, APIKey: "k", Environments: map[string]string{RoleLocal: "0"}}}}
		ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
		defer cancel()
		if err := Await(ctx, e, AwaitOptions{Backoff: fast}); !errors.Is(err, context.DeadlineExceeded) || calls.Load() < 2 {
			t.Fatalf("err %v after %d calls, want retries until the deadline", err, calls.Load())
		}
	})
}

// Without settings Await changes none.
func TestAwait_NoSettingsNoPatch(t *testing.T) {
	fake := newFakeArcane()
	srv := httptest.NewServer(fake)
	defer srv.Close()
	e := &Estate{Version: SchemaVersion, Managers: map[string]Manager{ManagerA: {BaseURL: srv.URL, APIKey: fake.key, Environments: map[string]string{RoleLocal: "0"}}}}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	if err := Await(ctx, e, AwaitOptions{Backoff: fast}); err != nil {
		t.Fatal(err)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if fake.patches != 0 {
		t.Fatalf("%d settings changes", fake.patches)
	}
}
