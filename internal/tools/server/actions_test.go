// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package server_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/jsontree"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/outputfit"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/server"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// TestReady_PublicProbe runs server.ready: a GET of Arcane's hidden
// readiness probe with no credential, its body as the result when Arcane is
// ready, and its 503 body (the failing check) in the error when it is not.
func TestReady_PublicProbe(t *testing.T) {
	cat, err := tools.BuildCatalog(actioncatalog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	spec, ok := cat.Lookup(server.ActionReady)
	if !ok {
		t.Fatal("server.ready missing")
	}
	// The route is at the since floor (v3.0.0), which is never checked.
	if spec.Mutating || spec.Destructive || !spec.Idempotent || spec.Since != "" {
		t.Fatalf("server.ready: mutating=%v destructive=%v idempotent=%v since=%q", spec.Mutating, spec.Destructive, spec.Idempotent, spec.Since)
	}
	tests := []struct {
		name    string
		status  int
		body    string
		wantErr string
	}{
		{"ready", http.StatusOK, `{"status":"ready","checks":{"database":"ok","docker":"ok"}}`, ""},
		{"docker down", http.StatusServiceUnavailable, `{"status":"not_ready","checks":{"database":"ok","docker":"connect to Docker: refused"}}`, `503 {"status":"not_ready","checks":{"database":"ok","docker":"connect to Docker: refused"}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.Path != "/api/health/ready" || r.Header.Get("X-API-Key") != "" || r.Header.Get("Authorization") != "" {
					t.Errorf("request = %s %s with credentials %q %q", r.Method, r.URL, r.Header.Get("X-API-Key"), r.Header.Get("Authorization"))
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tt.status)
				_, _ = io.WriteString(w, tt.body)
			}))
			defer srv.Close()
			c, _ := arcane.New(arcane.Options{BaseURL: srv.URL, APIKey: "k"})
			res, runErr := spec.Run(context.Background(), &toolutil.Deps{Client: c, EnvironmentID: "0"}, map[string]any{})
			if tt.wantErr != "" {
				if runErr == nil || !strings.Contains(runErr.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want %q", runErr, tt.wantErr)
				}
				return
			}
			if runErr != nil {
				t.Fatalf("Run: %v", runErr)
			}
			if res.Data["status"] != "ready" || jsontree.Obj(t, res.Data, "checks")["docker"] != "ok" {
				t.Fatalf("data = %v", res.Data)
			}
			outputfit.Check(t, server.ActionReady, res.Data)
		})
	}
}

// buildCatalog builds the full catalog once for the tests that read it.
var buildCatalog = sync.OnceValues(func() (*actioncatalog.Catalog, error) {
	return tools.BuildCatalog(actioncatalog.Options{})
})

// catalogSpec returns id from the built catalog, where the access class and
// the input schema are attached.
func catalogSpec(t *testing.T, id string) *toolutil.ActionSpec {
	t.Helper()
	cat, err := buildCatalog()
	if err != nil {
		t.Fatal(err)
	}
	spec, ok := cat.Lookup(id)
	if !ok {
		t.Fatalf("%s missing", id)
	}
	return spec
}

// TestServerActions_PublicReads: every server action is a public read of the
// manager, never destructive or mutating whatever the arguments, with no
// confirm note.
func TestServerActions_PublicReads(t *testing.T) {
	specs := server.Specs()
	if len(specs) != 4 {
		t.Fatalf("server declares %d actions, want 4", len(specs))
	}
	for _, s := range specs {
		cs := catalogSpec(t, s.ID)
		if cs.Mutating || cs.Destructive || !cs.Idempotent || cs.ConditionallyDestructive() || cs.ConfirmNote != nil {
			t.Errorf("%s: mutating=%v destructive=%v idempotent=%v conditional=%v note=%v", s.ID, cs.Mutating, cs.Destructive, cs.Idempotent, cs.ConditionallyDestructive(), cs.ConfirmNote)
		}
		if cs.DestructiveFor(map[string]any{"current": "latest"}) {
			t.Errorf("%s is destructive for an argument", s.ID)
		}
		if cs.Access.Class != toolutil.AccessPublic {
			t.Errorf("%s access = %q, want public", s.ID, cs.Access.Class)
		}
	}
}

// TestUsage_ArcaneV321 holds the usage notes to Arcane v3.2.1's
// backend/internal/health and backend/internal/version: the 503 answers,
// the disabled docker check, the update check switch and the GitHub cache,
// and the app_version fields.
func TestUsage_ArcaneV321(t *testing.T) {
	cases := []struct {
		id   string
		want []string
	}{
		{server.ActionHealth, []string{"needs no credentials", "touches neither the database nor Docker", "503 with status DOWN", "the call fails with that body", "environment.version asks an agent"}},
		{server.ActionReady, []string{"2 seconds each", "docker reads disabled, still ready", "ARCANE_LOCAL_DOCKER_ENABLED=false", "503", "status not_ready", "shutdown: in progress"}},
		{server.ActionVersion, []string{"api.github.com", "ARCANE_UPDATE_CHECK_ENABLED=false", "makes no lookup", "unknown, not up to date", "cached for 3 hours, a failed one too", "up to 15 seconds", "releases/latest"}},
		{server.ActionAppVersion, []string{"shortRevision", "isStableVersion", "mobile-push-v1", "since Arcane v3.5.0 buildables", "signInProvider (the ID of the plugin that signs visitors in, absent when none is in effect: none selected, or the selected plugin is disabled", "finds its own container on the Docker daemon it manages", "updateCheckRegistry", "digest-pinned", "never from Arcane's stored image-update record", "stay empty (updateAvailable false)", "environment.version"}},
	}
	for _, c := range cases {
		s := catalogSpec(t, c.id)
		for _, w := range c.want {
			if !strings.Contains(s.Usage, w) {
				t.Errorf("%s usage lacks %q: %s", c.id, w, s.Usage)
			}
		}
	}
	note := catalogSpec(t, server.ActionVersion).ParamNotes["current"].Description
	for _, w := range []string{"a missing v is added", "3.0.0.1 reads v3.0.0", "comes back as currentVersion", "Left out or blank", "kept as given", "any release counts as newer"} {
		if !strings.Contains(note, w) {
			t.Errorf("version current note lacks %q: %s", w, note)
		}
	}
}

// TestServedText_D47 holds every text the overlay serves to printable ASCII
// without a semicolon.
func TestServedText_D47(t *testing.T) {
	for _, s := range server.Specs() {
		texts := append([]string{s.Title, s.Description, s.Usage, s.NoNextSteps}, s.Aliases...)
		texts = append(texts, s.NextSteps...)
		for _, n := range s.ParamNotes {
			texts = append(texts, n.Description)
		}
		for _, text := range texts {
			for _, r := range text {
				if r < 0x20 || r > 0x7e || r == ';' {
					t.Errorf("%s serves %q outside D47 in %q", s.ID, r, text)
					break
				}
			}
		}
	}
}

// runAgainst runs id with args against a stub Arcane served by h, closed
// before it returns.
func runAgainst(t *testing.T, id string, args map[string]any, h http.HandlerFunc) (*toolutil.Result, error) {
	t.Helper()
	srv := httptest.NewServer(h)
	defer srv.Close()
	c, _ := arcane.New(arcane.Options{BaseURL: srv.URL, APIKey: "k"})
	return catalogSpec(t, id).Run(context.Background(), &toolutil.Deps{Client: c, EnvironmentID: "0"}, args)
}

// TestHealth_DownFails: a 503 DOWN from a stopping server fails the call with
// its body, sent with no credential, and UP is the result.
func TestHealth_DownFails(t *testing.T) {
	for _, tt := range []struct {
		status  int
		body    string
		wantErr string
	}{
		{http.StatusOK, `{"status":"UP"}`, ""},
		{http.StatusServiceUnavailable, `{"status":"DOWN"}`, `503 {"status":"DOWN"}`},
	} {
		res, err := runAgainst(t, server.ActionHealth, map[string]any{}, func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet || r.URL.Path != "/api/health" || r.Header.Get("X-API-Key") != "" {
				t.Errorf("request = %s %s key %q", r.Method, r.URL, r.Header.Get("X-API-Key"))
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(tt.status)
			_, _ = io.WriteString(w, tt.body)
		})
		if tt.wantErr != "" {
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("status %d: err = %v, want %q", tt.status, err, tt.wantErr)
			}
			continue
		}
		if err != nil || res.Data["status"] != "UP" {
			t.Errorf("status %d: data = %v, err = %v", tt.status, res, err)
		}
	}
}

// TestVersion_CurrentQuery: current goes out as the query parameter, left
// out it is not sent, and the answer is relayed.
func TestVersion_CurrentQuery(t *testing.T) {
	for _, tt := range []struct {
		args map[string]any
		want string
		has  bool
	}{
		{map[string]any{"current": "v3.0.0"}, "v3.0.0", true},
		{map[string]any{}, "", false},
	} {
		res, err := runAgainst(t, server.ActionVersion, tt.args, func(w http.ResponseWriter, r *http.Request) {
			got, has := r.URL.Query()["current"]
			if r.URL.Path != "/api/version" || has != tt.has || (has && got[0] != tt.want) {
				t.Errorf("request = %s, want current %q (sent %v)", r.URL, tt.want, tt.has)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"currentVersion":"v3.0.0","updateAvailable":false,"releaseUrl":"https://github.com/getarcaneapp/arcane/releases/latest"}`)
		})
		if err != nil || res.Data["currentVersion"] != "v3.0.0" || res.Data["updateAvailable"] != false {
			t.Errorf("args %v: data = %v, err = %v", tt.args, res, err)
			continue
		}
		outputfit.Check(t, server.ActionVersion, res.Data)
	}
}
