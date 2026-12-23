// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package estate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestParseAPIError(t *testing.T) {
	problem := ParseAPIError("POST", "/auth/login", 401, []byte(`{"title":"Unauthorized","status":401,"detail":"Invalid username or password"}`))
	if problem.Detail != "Invalid username or password" || !strings.Contains(problem.Error(), "http 401: Invalid username") {
		t.Errorf("problem document: %+v / %q", problem, problem.Error())
	}
	titleOnly := ParseAPIError("GET", "/x", 404, []byte(`{"title":"Not Found"}`))
	if !strings.HasSuffix(titleOnly.Error(), "Not Found") {
		t.Errorf("title-only error = %q", titleOnly.Error())
	}
	proxied := ParseAPIError("GET", "/agents/e/containers", 502, []byte(`{"success":false,"data":{"error":"Remote environment rejected the manager's credentials"}}`))
	if !strings.Contains(proxied.Error(), "rejected the manager's credentials") {
		t.Errorf("non-problem body not kept: %q", proxied.Error())
	}
	long := ParseAPIError("GET", "/x", 500, []byte(strings.Repeat("z", 2000)))
	if len(long.Body) > 600 || !strings.HasSuffix(long.Body, "...") {
		t.Errorf("long body not truncated: %d bytes", len(long.Body))
	}
}

func TestDecodeEnvelope(t *testing.T) {
	got, err := DecodeEnvelope[CreatedAPIKey]([]byte(`{"success":true,"data":{"id":"i","key":"arc_k","name":"n"}}`))
	if err != nil || got.Key != "arc_k" || got.ID != "i" {
		t.Errorf("DecodeEnvelope = %+v, %v", got, err)
	}
	if _, err = DecodeEnvelope[CreatedAPIKey]([]byte(`{"success":false,"data":{}}`)); err == nil {
		t.Error("success=false must be an error")
	}
	if _, err = DecodeEnvelope[CreatedAPIKey]([]byte(`not json`)); err == nil {
		t.Error("garbage must be an error")
	}
}

func TestEnvironmentOnline(t *testing.T) {
	yes, no := true, false
	tests := []struct {
		env  Environment
		want string
	}{
		{Environment{ID: "0", Status: "online"}, ""},
		{Environment{ID: "d", Status: "pending"}, `status "pending"`},
		{Environment{ID: "e", Status: "online", Connected: &yes}, ""},
		{Environment{ID: "e", Status: "online", Connected: &no}, "no tunnel"},
		{Environment{ID: "e", Status: "online"}, "no tunnel"},
	}
	for _, tt := range tests {
		err := EnvironmentOnline(tt.env)
		if (tt.want == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), tt.want)) {
			t.Errorf("EnvironmentOnline(%+v) = %v, want %q", tt.env, err, tt.want)
		}
	}
}

func TestFormatAgentEnv(t *testing.T) {
	got, err := FormatAgentEnv(AgentTokens{"AGENT_TOKEN_SWARM": "arc_s", "AGENT_TOKEN_AGENT": "arc_d"})
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(got), "\n")
	if len(lines) != 3 || !strings.HasPrefix(lines[0], "#") || lines[1] != "AGENT_TOKEN_AGENT=arc_d" || lines[2] != "AGENT_TOKEN_SWARM=arc_s" {
		t.Errorf("FormatAgentEnv = %q, want a comment then sorted KEY=VALUE lines", got)
	}
	for _, bad := range []AgentTokens{{"A B": "x"}, {"": "x"}, {"A": ""}, {"A": "has space"}, {"A": "$dollar"}} {
		if _, err = FormatAgentEnv(bad); err == nil {
			t.Errorf("FormatAgentEnv(%v) should fail", bad)
		}
	}
}

// fakeArcane is a just-big-enough Arcane v3 manager: an agent environment
// stays pending until it has an enrollment token and has then been read a
// few times (the agent enrolling and connecting), when it is online with a
// tunnel attached.
type fakeArcane struct {
	mu             sync.Mutex
	envs           map[string]*Environment
	order          []string
	enrolled       map[string]bool
	reads          map[string]int
	settings       map[string]map[string]string
	key            string
	passwordChange bool
	// version is the Arcane version the manager reports, v3.0.1 when empty.
	version string
	// patches counts the settings changes received.
	patches int
}

func newFakeArcane() *fakeArcane {
	f := &fakeArcane{
		envs: map[string]*Environment{}, enrolled: map[string]bool{}, reads: map[string]int{},
		settings: map[string]map[string]string{}, key: "arc_test",
	}
	f.envs["0"] = &Environment{ID: "0", Name: "Local Docker", Status: "online"}
	f.order = []string{"0"}
	return f
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	body, err := json.Marshal(v)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

func ok(w http.ResponseWriter, data any) {
	writeJSON(w, http.StatusOK, map[string]any{"success": true, "data": data})
}

func (f *fakeArcane) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p := strings.TrimPrefix(r.URL.Path, "/api")
	switch p {
	case "/health":
		w.WriteHeader(http.StatusOK)
		return
	case "/app/version":
		version := f.version
		if version == "" {
			version = "v3.0.1"
		}
		writeJSON(w, 200, map[string]any{"currentVersion": version})
		return
	case "/auth/login":
		var in map[string]string
		_ = json.NewDecoder(r.Body).Decode(&in)
		if in["password"] != DefaultAdminPassword {
			writeJSON(w, 401, map[string]any{"title": "Unauthorized", "status": 401, "detail": "Invalid username or password"})
			return
		}
		ok(w, map[string]any{"status": "authenticated", "token": "jwt", "user": map[string]any{"requiresPasswordChange": f.passwordChange}})
		return
	case "/auth/me/apikeys":
		if r.Header.Get("Authorization") != "Bearer jwt" {
			writeJSON(w, 401, map[string]any{"title": "Unauthorized"})
			return
		}
		ok(w, map[string]any{"id": "key-id", "key": f.key})
		return
	}
	if r.Header.Get("X-API-Key") != f.key {
		writeJSON(w, 401, map[string]any{"title": "Unauthorized"})
		return
	}
	f.serveAgents(w, r, p)
}

// serveAgents answers the API-key routes under /agents.
func (f *fakeArcane) serveAgents(w http.ResponseWriter, r *http.Request, p string) {
	parts := strings.Split(strings.Trim(p, "/"), "/")
	switch {
	case p == "/agents" && r.Method == http.MethodPost:
		var in struct {
			Name string `json:"name"`
		}
		dec := json.NewDecoder(r.Body)
		dec.DisallowUnknownFields()
		if err := dec.Decode(&in); err != nil {
			writeJSON(w, 422, map[string]any{"title": "Unprocessable Entity", "detail": err.Error()})
			return
		}
		id := fmt.Sprintf("env-%d", len(f.order))
		f.envs[id] = &Environment{ID: id, Name: in.Name, APIURL: "edge://" + in.Name, Status: "pending"}
		f.order = append(f.order, id)
		ok(w, f.envs[id])
	case p == "/agents" && r.Method == http.MethodGet:
		list := make([]Environment, 0, len(f.order))
		for _, id := range f.order {
			list = append(list, *f.envs[id])
		}
		ok(w, list)
	case len(parts) >= 2 && parts[0] == "agents":
		env, found := f.envs[parts[1]]
		if !found {
			writeJSON(w, 404, map[string]any{"title": "Not Found"})
			return
		}
		f.serveAgent(w, r, env, parts[2:])
	default:
		writeJSON(w, 404, map[string]any{"title": "Not Found"})
	}
}

// serveAgent answers the routes of one environment; rest is the path after
// /agents/{id}.
func (f *fakeArcane) serveAgent(w http.ResponseWriter, r *http.Request, env *Environment, rest []string) {
	switch {
	case len(rest) == 0 && r.Method == http.MethodGet:
		if f.enrolled[env.ID] {
			f.reads[env.ID]++
			if f.reads[env.ID] >= 3 {
				yes, grpc := true, "grpc"
				env.Status, env.Connected, env.AgentTransport = "online", &yes, &grpc
			}
		}
		ok(w, env)
	case len(rest) == 1 && rest[0] == "deployment" && r.Method == http.MethodPost && env.ID != "0":
		f.enrolled[env.ID] = true
		ok(w, map[string]any{"dockerRun": "docker run ...", "dockerCompose": "services: ...", "enrollmentToken": "arc_enr_" + env.ID})
	case len(rest) == 1 && rest[0] == "containers":
		ok(w, []any{})
	case len(rest) == 1 && rest[0] == "settings" && r.Method == http.MethodPatch:
		var in map[string]string
		_ = json.NewDecoder(r.Body).Decode(&in)
		f.settings[env.ID] = in
		f.patches++
		writeJSON(w, 200, map[string]any{"settings": []any{}, "runtime": map[string]any{}, "readOnly": false})
	default:
		writeJSON(w, 404, map[string]any{"title": "Not Found"})
	}
}

func TestRegisterAndAwaitAgainstFake(t *testing.T) {
	fake := newFakeArcane()
	srv := httptest.NewServer(fake)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var logs []string
	logf := func(format string, args ...any) { logs = append(logs, fmt.Sprintf(format, args...)) }
	estate, tokens, err := Register(ctx, RegisterOptions{
		Managers:   []ManagerTarget{{Name: ManagerA, BaseURL: srv.URL + "/", Legs: DefaultAgentLegs}},
		Username:   DefaultAdminUsername,
		Password:   DefaultAdminPassword,
		APIKeyName: "e2e",
		Backoff:    fast,
		Logf:       logf,
	})
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	a := estate.Managers[ManagerA]
	if a.BaseURL != srv.URL || a.APIKey != "arc_test" || estate.ArcaneVersion != "v3.0.1" {
		t.Errorf("manager a = %+v (version %q)", a, estate.ArcaneVersion)
	}
	for _, role := range []string{RoleLocal, RoleAgent, RoleEdge, RoleSwarm, RolePodman} {
		if a.Environments[role] == "" {
			t.Errorf("role %s not registered: %v", role, a.Environments)
		}
	}
	if len(tokens) != 4 || tokens["AGENT_TOKEN_EDGE"] != "arc_enr_"+a.Environments[RoleEdge] {
		t.Errorf("tokens = %v", tokens)
	}
	if len(logs) == 0 {
		t.Error("no progress logged")
	}

	if err = Await(ctx, estate, AwaitOptions{Backoff: fast, Settings: Settings(true), Logf: logf}); err != nil {
		t.Fatalf("Await: %v", err)
	}
	for id, env := range fake.envs {
		if env.Status != "online" {
			t.Errorf("environment %s left %q", id, env.Status)
		}
		if got := fake.settings[id]; got["trivyNetwork"] != "host" || !strings.Contains(got["trivyConfig"], "insecure: true") {
			t.Errorf("environment %s settings = %v", id, got)
		}
	}

	if !strings.Contains(strings.Join(logs, "\n"), "online over grpc") {
		t.Errorf("Await did not log the tunnel transport: %q", logs)
	}

	// A second Register against the same manager must refuse: enrollment
	// tokens are shown once, so an old estate cannot be resumed.
	_, _, err = Register(ctx, RegisterOptions{
		Managers: []ManagerTarget{{Name: ManagerA, BaseURL: srv.URL, Legs: DefaultAgentLegs}},
		Username: DefaultAdminUsername, Password: DefaultAdminPassword, APIKeyName: "e2e", Backoff: fast,
	})
	if err == nil || !strings.Contains(err.Error(), "down.sh") {
		t.Errorf("second Register error = %v, want a pointer to down.sh", err)
	}
}

func TestRegisterWrongPassword(t *testing.T) {
	srv := httptest.NewServer(newFakeArcane())
	defer srv.Close()
	_, _, err := Register(context.Background(), RegisterOptions{
		Managers: []ManagerTarget{{Name: ManagerB, BaseURL: srv.URL}},
		Username: "arcane", Password: "wrong", APIKeyName: "e2e", Backoff: fast,
	})
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Status != 401 {
		t.Fatalf("Register error = %v, want an APIError 401", err)
	}
}

func TestRegisterRefusesPendingPasswordChange(t *testing.T) {
	fake := newFakeArcane()
	fake.passwordChange = true
	srv := httptest.NewServer(fake)
	defer srv.Close()
	_, _, err := Register(context.Background(), RegisterOptions{
		Managers: []ManagerTarget{{Name: ManagerA, BaseURL: srv.URL}},
		Username: DefaultAdminUsername, Password: DefaultAdminPassword, APIKeyName: "e2e", Backoff: fast,
	})
	if err == nil || !strings.Contains(err.Error(), "ARCANE_DEFAULT_ADMIN_PASSWORD") {
		t.Fatalf("Register error = %v, want a pointer to ARCANE_DEFAULT_ADMIN_PASSWORD", err)
	}
}

func TestAwaitStopsOnRejectedKey(t *testing.T) {
	srv := httptest.NewServer(newFakeArcane())
	defer srv.Close()
	estate := validEstate()
	estate.Managers = map[string]Manager{ManagerA: {BaseURL: srv.URL, APIKey: "arc_wrong", Environments: map[string]string{RoleLocal: "0"}}}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	start := time.Now()
	err := Await(ctx, estate, AwaitOptions{Backoff: fast})
	if err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("Await error = %v, want the 401", err)
	}
	if time.Since(start) > 2*time.Second {
		t.Error("Await kept retrying a rejected API key instead of failing fast")
	}
}

func TestWriteAgentEnvPermissions(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".edge.env")
	if err := WriteAgentEnv(path, AgentTokens{"AGENT_TOKEN_EDGE": "arc_e"}); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 && runtime.GOOS != "windows" { // Windows keeps no POSIX permission bits
		t.Errorf("mode = %o, want 600", info.Mode().Perm())
	}
	if err = WriteAgentEnv(path, AgentTokens{"BAD KEY": "x"}); err == nil {
		t.Error("invalid tokens should not be written")
	}
}
