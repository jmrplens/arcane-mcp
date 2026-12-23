// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package harness

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/api"
)

// FakeArcane is an in-process stand-in for an Arcane manager with just the
// routes the transport modules need, so they run without the estate:
//
//   - POST /api/auth/login and /api/auth/refresh issue session tokens;
//   - GET /api/agents/{id}/containers (container.list) answers two
//     containers;
//   - GET /api/agents/{id}/containers/{cid} (container.get) answers
//     one; the container "slow" is held until Release is closed (or
//     SlowDelay passes), and Entered receives once the request arrived;
//   - DELETE /api/agents/{id}/containers/{cid} (container.delete);
//   - GET /api/version (server.version, public) answers the catalog's
//     version (api/ARCANE_VERSION). The server reads it in the background
//     at startup, so it is not recorded with the requests the tests
//     compare. One that carries a credential breaks
//     D19: it is answered 400 and recorded, so every test that compares
//     the requests it expects sees it;
//   - anything else is a 404 problem document.
//
// Requests authenticate with an X-API-Key in Keys or a bearer token the
// fake issued and has not expired (Expire); otherwise they get a 401.
type FakeArcane struct {
	*httptest.Server
	// Username and Password are the only accepted login.
	Username string
	Password string

	mu        sync.Mutex
	keys      map[string]bool
	token     string
	refresh   string
	issued    int
	logins    int
	refreshes int
	requests  []FakeRequest

	// Entered receives the path of every request for the "slow" container
	// once it has arrived.
	Entered chan string
	// Release, once closed, lets every held "slow" request answer.
	Release chan struct{}
	// SlowDelay bounds how long a "slow" request is held.
	SlowDelay time.Duration
}

// FakeRequest is one request the fake received.
type FakeRequest struct {
	Method string
	Path   string
	APIKey string
	Bearer string
	Status int
}

// NewFakeArcane starts a fake that accepts the API keys keys and the login
// arcane / arcane-admin. Close it when done.
func NewFakeArcane(keys ...string) *FakeArcane {
	f := &FakeArcane{
		Username: "arcane", Password: "arcane-admin",
		keys:    map[string]bool{},
		Entered: make(chan string, 16), Release: make(chan struct{}),
		SlowDelay: 30 * time.Second,
	}
	for _, k := range keys {
		f.keys[k] = true
	}
	f.Server = httptest.NewServer(http.HandlerFunc(f.serve))
	return f
}

// Requests returns what the fake has received so far.
func (f *FakeArcane) Requests() []FakeRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]FakeRequest(nil), f.requests...)
}

// hasCredential reports whether r carries an API key, a bearer or a cookie.
func hasCredential(r *http.Request) bool {
	return r.Header.Get("X-API-Key") != "" || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != ""
}

// Logins and Refreshes count the session calls.
func (f *FakeArcane) Logins() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.logins
}

// Refreshes counts successful /auth/refresh calls.
func (f *FakeArcane) Refreshes() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.refreshes
}

// Expire revokes the current access token: the next request carrying it is
// answered 401, as Arcane does once a session expires.
func (f *FakeArcane) Expire() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.token = ""
}

func (f *FakeArcane) issue() map[string]any {
	f.issued++
	f.token = fmt.Sprintf("access-%d", f.issued)
	f.refresh = fmt.Sprintf("refresh-%d", f.issued)
	return map[string]any{"token": f.token, "refreshToken": f.refresh}
}

// fakeWrite answers status with v as JSON of contentType.
func fakeWrite(w http.ResponseWriter, status int, contentType string, v any) int {
	body, err := json.Marshal(v)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return http.StatusInternalServerError
	}
	w.Header().Set("Content-Type", contentType)
	w.WriteHeader(status)
	_, _ = w.Write(body)
	return status
}

// fakeOK answers Arcane's success envelope around data.
func fakeOK(w http.ResponseWriter, data any) int {
	return fakeWrite(w, http.StatusOK, "application/json", map[string]any{"success": true, "data": data})
}

// fakeProblem answers an RFC 9457 problem document, as Arcane does.
func fakeProblem(w http.ResponseWriter, status int, detail string) int {
	return fakeWrite(w, status, "application/problem+json", map[string]any{"title": http.StatusText(status), "status": status, "detail": detail})
}

func (f *FakeArcane) serve(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet && r.URL.Path == "/api/version" && !hasCredential(r) {
		fakeWrite(w, http.StatusOK, "application/json", map[string]any{"currentVersion": strings.TrimSpace(api.ArcaneVersion), "updateAvailable": false})
		return
	}
	rec := FakeRequest{Method: r.Method, Path: r.URL.Path, APIKey: r.Header.Get("X-API-Key"), Bearer: strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")}
	switch {
	case r.URL.Path == "/api/version":
		rec.Status = fakeProblem(w, http.StatusBadRequest, "the public version route expects a GET without a credential (D19)")
	case r.Method == http.MethodPost && r.URL.Path == "/api/auth/login":
		rec.Status = f.login(w, r)
	case r.Method == http.MethodPost && r.URL.Path == "/api/auth/refresh":
		rec.Status = f.renew(w, r)
	case !f.authorized(rec):
		rec.Status = fakeProblem(w, http.StatusUnauthorized, "Authentication required")
	case r.Method == http.MethodGet && r.URL.Path == "/api/auth/me":
		// The read every user may make of itself: what the gate checks a
		// client's key with (apikey and endpoint mode, a client key in
		// token mode without a token).
		rec.Status = fakeOK(w, map[string]any{"id": "u1", "username": "fake"})
	default:
		rec.Status = f.containers(w, r)
	}
	f.mu.Lock()
	f.requests = append(f.requests, rec)
	f.mu.Unlock()
}

func (f *FakeArcane) login(w http.ResponseWriter, r *http.Request) int {
	var in struct{ Username, Password string }
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		return fakeProblem(w, http.StatusBadRequest, err.Error())
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if in.Username != f.Username || in.Password != f.Password {
		return fakeProblem(w, http.StatusUnauthorized, "Invalid username or password")
	}
	f.logins++
	return fakeOK(w, f.issue())
}

func (f *FakeArcane) renew(w http.ResponseWriter, r *http.Request) int {
	var in struct {
		RefreshToken string `json:"refreshToken"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		return fakeProblem(w, http.StatusBadRequest, err.Error())
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if in.RefreshToken == "" || in.RefreshToken != f.refresh {
		return fakeProblem(w, http.StatusUnauthorized, "Invalid refresh token")
	}
	f.refreshes++
	return fakeOK(w, f.issue())
}

// containers serves /api/agents/{id}/containers[/{cid}].
func (f *FakeArcane) containers(w http.ResponseWriter, r *http.Request) int {
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) < 4 || len(parts) > 5 || parts[0] != "api" || parts[1] != "agents" || parts[3] != "containers" {
		return fakeProblem(w, http.StatusNotFound, "no route "+r.Method+" "+r.URL.Path)
	}
	env := parts[2]
	switch {
	case len(parts) == 4 && r.Method == http.MethodGet:
		return fakeWrite(w, http.StatusOK, "application/json", map[string]any{
			"success": true,
			"data": []map[string]any{
				{"id": "c1", "names": []string{"/web"}, "image": "nginx:alpine", "state": "running", "environmentId": env},
				{"id": "c2", "names": []string{"/db"}, "image": "postgres:17", "state": "exited", "environmentId": env},
			},
			"pagination": map[string]any{"totalItems": 2, "currentPage": 1, "itemsPerPage": 20, "totalPages": 1},
		})
	case len(parts) == 5 && r.Method == http.MethodGet:
		if parts[4] == "slow" && !f.hold(r) {
			return 499 // the client went away
		}
		return fakeOK(w, map[string]any{"id": parts[4], "name": "web", "state": map[string]any{"status": "running"}, "environmentId": env})
	case len(parts) == 5 && r.Method == http.MethodDelete:
		return fakeOK(w, map[string]any{"message": "Container " + parts[4] + " deleted"})
	default:
		return fakeProblem(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// hold keeps a "slow" request until Release, SlowDelay or the client
// leaving (false).
func (f *FakeArcane) hold(r *http.Request) bool {
	select {
	case f.Entered <- r.URL.Path:
	default:
	}
	select {
	case <-f.Release:
	case <-time.After(f.SlowDelay):
	case <-r.Context().Done():
		return false
	}
	return true
}

func (f *FakeArcane) authorized(rec FakeRequest) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if rec.APIKey != "" {
		return f.keys[rec.APIKey]
	}
	return rec.Bearer != "" && rec.Bearer == f.token
}
