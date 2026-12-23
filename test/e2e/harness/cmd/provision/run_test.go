// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/test/e2e/estate"
)

// fakeManager is the least of an Arcane v3 manager provision talks to: an
// agent environment is online with its tunnel attached as soon as it is
// created, so await has nothing to wait for.
type fakeManager struct {
	mu       sync.Mutex
	envs     []estate.Environment
	logins   int
	settings map[string]map[string]string
}

func newFakeManager(t *testing.T) (*fakeManager, *httptest.Server) {
	t.Helper()
	f := &fakeManager{envs: []estate.Environment{{ID: "0", Name: "Local Docker", Status: "online"}}, settings: map[string]map[string]string{}}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return f, srv
}

// answer writes Arcane's success envelope around data.
func answer(w http.ResponseWriter, data any) {
	writeBody(w, map[string]any{"success": true, "data": data})
}

// writeBody writes v as JSON.
func writeBody(w http.ResponseWriter, v any) {
	body, err := json.Marshal(v)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(body)
}

func (f *fakeManager) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p := strings.TrimPrefix(r.URL.Path, "/api")
	parts := strings.Split(strings.Trim(p, "/"), "/")
	switch {
	case p == "/health":
		w.WriteHeader(http.StatusOK)
	case p == "/app/version":
		writeBody(w, map[string]any{"currentVersion": "v3.0.1"})
	case p == "/auth/login":
		f.logins++
		answer(w, map[string]any{"status": "authenticated", "token": "jwt", "user": map[string]any{}})
	case p == "/auth/me/apikeys":
		answer(w, map[string]any{"id": "key-id", "key": "arc_test"})
	case p == "/agents" && r.Method == http.MethodGet:
		answer(w, f.envs)
	case p == "/agents" && r.Method == http.MethodPost:
		var in struct {
			Name string `json:"name"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		yes := true
		env := estate.Environment{ID: fmt.Sprintf("env-%d", len(f.envs)), Name: in.Name, Status: "online", Connected: &yes}
		f.envs = append(f.envs, env)
		answer(w, env)
	case len(parts) == 3 && parts[2] == "deployment":
		answer(w, map[string]any{"enrollmentToken": "arc_enr_" + parts[1]})
	case len(parts) == 2 && parts[0] == "agents":
		for _, env := range f.envs {
			if env.ID == parts[1] {
				answer(w, env)
				return
			}
		}
		http.NotFound(w, r)
	case len(parts) == 3 && parts[2] == "containers":
		answer(w, []any{})
	case len(parts) == 3 && parts[2] == "settings":
		var in map[string]string
		_ = json.NewDecoder(r.Body).Decode(&in)
		f.settings[parts[1]] = in
		answer(w, map[string]any{})
	default:
		http.NotFound(w, r)
	}
}

// register writes the estate (both managers) and the agent env file, and
// await then finds every environment online and applies the settings.
func TestRun_RegisterThenAwait(t *testing.T) {
	a, srvA := newFakeManager(t)
	b, srvB := newFakeManager(t)
	dir := t.TempDir()
	estatePath, envPath := filepath.Join(dir, "estate.json"), filepath.Join(dir, "agents.env")
	var logs strings.Builder
	args := []string{"-estate", estatePath, "-agent-env", envPath, "-manager-a", srvA.URL, "-manager-b", srvB.URL, "-timeout", "30s"}
	if err := run(t.Context(), append([]string{"register"}, args...), &logs); err != nil {
		t.Fatalf("register: %v\n%s", err, logs.String())
	}
	saved, err := estate.Load(estatePath)
	if err != nil {
		t.Fatal(err)
	}
	if len(saved.Managers) != 2 || saved.Managers[estate.ManagerB].BaseURL != srvB.URL || b.logins != 1 {
		t.Fatalf("estate managers %v, logins on b %d", saved.Managers, b.logins)
	}
	env, err := os.ReadFile(envPath)
	if err != nil || !strings.Contains(string(env), "=arc_enr_env-") {
		t.Fatalf("agent env file %q: %v", env, err)
	}
	if !strings.Contains(logs.String(), "provision: registered in ") {
		t.Fatalf("log:\n%s", logs.String())
	}
	logs.Reset()
	if err = run(t.Context(), append([]string{"await", "-trivy-insecure"}, args...), &logs); err != nil {
		t.Fatalf("await: %v\n%s", err, logs.String())
	}
	if !strings.Contains(logs.String(), "provision: every environment online after ") {
		t.Fatalf("log:\n%s", logs.String())
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.settings) != len(a.envs) || !strings.Contains(a.settings["0"]["trivyConfig"], "insecure: true") {
		t.Fatalf("settings applied on a: %v", a.settings)
	}
}

func TestRun_Errors(t *testing.T) {
	dir := t.TempDir()
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"no command", nil, "usage: provision register|await"},
		{"await without an estate", []string{"await", "-estate", filepath.Join(dir, "none.json")}, "await: "},
		// Nothing listens on port 1: the wait for the manager runs out.
		{"register, manager down", []string{"register", "-manager-a", "http://127.0.0.1:1", "-manager-b", "", "-timeout", "300ms", "-estate", filepath.Join(dir, "e.json")}, "register: "},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			err := run(ctx, tt.args, &strings.Builder{})
			if err == nil || !strings.HasPrefix(err.Error(), tt.want) {
				t.Fatalf("err = %v, want prefix %q", err, tt.want)
			}
		})
	}
	if _, err := os.Stat(filepath.Join(dir, "e.json")); !os.IsNotExist(err) {
		t.Fatalf("a failed register wrote the estate: %v", err)
	}
}

// mainHelperEnv makes TestMain_FailedRunExitsOne's child call main().
const mainHelperEnv = "PROVISION_TEST_MAIN_HELPER"

// main reports a failed run and exits 1. The test runs its own binary
// again: the child calls main() with a bad command, which must not return.
func TestMain_FailedRunExitsOne(t *testing.T) {
	if os.Getenv(mainHelperEnv) == "1" {
		os.Args = []string{"provision", "bogus"}
		main()
		return // a main that returns lets the child pass with exit code 0
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestMain_FailedRunExitsOne$") // #nosec G204 -- the test binary itself.
	cmd.Env = append(os.Environ(), mainHelperEnv+"=1")
	out, err := cmd.CombinedOutput()
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 1 {
		t.Fatalf("child err %v, want exit code 1, output:\n%s", err, out)
	}
	if want := "provision: usage: provision register|await"; !strings.Contains(string(out), want) {
		t.Fatalf("child output lacks %q:\n%s", want, out)
	}
}

// The overall deadline defaults to three minutes.
func TestParseArgs_DefaultTimeout(t *testing.T) {
	_, o, err := parseArgs([]string{"await"}, &strings.Builder{})
	if err != nil || o.timeout != 3*time.Minute {
		t.Fatalf("timeout %v, err %v", o.timeout, err)
	}
}
