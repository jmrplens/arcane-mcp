// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package event_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/netfixture"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/event"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

func spec(t *testing.T, id string) *toolutil.ActionSpec {
	t.Helper()
	for _, s := range event.Specs() {
		if s.ID == id {
			return &s
		}
	}
	t.Fatalf("%s not declared", id)
	return nil
}

// Only event.delete removes state: it always needs a confirmation and its
// note says the entry goes for everyone without a trace. Every other action
// reads, whatever the arguments.
func TestDestructiveClassification(t *testing.T) {
	del := spec(t, event.ActionDelete)
	if !del.Mutating || !del.Destructive {
		t.Fatalf("event.delete Mutating=%v Destructive=%v, want both true", del.Mutating, del.Destructive)
	}
	args := map[string]any{"eventId": "3f6c2b9e-8d41-4a7f-b2e5-91c0d7a4e6f8"}
	if !del.DestructiveFor(args) {
		t.Error("event.delete DestructiveFor = false, want true")
	}
	if got, want := del.ConfirmNoteFor(args), "The entry leaves the event log for every user, and Arcane records no event of its deletion."; got != want {
		t.Errorf("event.delete ConfirmNoteFor = %q, want %q", got, want)
	}
	reads := map[string]map[string]any{
		event.ActionList:              {"severity": "error", "type": "container", "search": "web", "sort": "timestamp", "order": "desc", "limit": -1, "includeTotal": true},
		event.ActionListByEnvironment: {"environmentId": "0", "type": "image", "limit": 5},
		event.ActionListRecent:        {"environmentId": "0", "type": []any{"container", "image"}, "limit": 10},
		event.ActionStats:             {},
		event.ActionWaitChanges:       {"environmentId": "0", "epoch": "e", "since": 4, "wait": 1},
	}
	for id, a := range reads {
		s := spec(t, id)
		if s.Mutating || s.Destructive || s.DestructiveFor(a) {
			t.Errorf("%s Mutating=%v Destructive=%v DestructiveFor=%v, want a read", id, s.Mutating, s.Destructive, s.DestructiveFor(a))
		}
		if note := s.ConfirmNoteFor(a); note != "" {
			t.Errorf("%s ConfirmNoteFor = %q, want none", id, note)
		}
	}
}

// TestDeleteAll_ConfirmNoteNamesEveryEnvironment: event.delete_all
// (Arcane v3.3.0 DeleteEvents) asks on every call, and its note says that
// every event of every environment goes whenever no environment filter is
// sent: absent, empty, blank or a value DeleteEvents cannot read. With one
// environment it asks without the note.
func TestDeleteAll_ConfirmNoteNamesEveryEnvironment(t *testing.T) {
	s := spec(t, event.ActionDeleteAll)
	if !s.Mutating || !s.Destructive {
		t.Fatalf("event.delete_all Mutating=%v Destructive=%v, want both true", s.Mutating, s.Destructive)
	}
	if s.Since != "v3.3.0" {
		t.Errorf("event.delete_all since %q, want v3.3.0", s.Since)
	}
	tests := []struct {
		name     string
		args     map[string]any
		wantNote bool
	}{
		{"no arguments", map[string]any{}, true},
		{"empty environmentId", map[string]any{"environmentId": ""}, true},
		{"blank environmentId", map[string]any{"environmentId": "  "}, true},
		{"environmentId not a string", map[string]any{"environmentId": 0}, true},
		{"null environmentId", map[string]any{"environmentId": nil}, true},
		{"the local environment", map[string]any{"environmentId": "0"}, false},
		{"a remote environment", map[string]any{"environmentId": "a3c1"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if !s.DestructiveFor(tt.args) {
				t.Errorf("DestructiveFor(%v) = false, want true", tt.args)
			}
			note := s.ConfirmNoteFor(tt.args)
			if got := strings.Contains(note, "every event of every environment"); got != tt.wantNote {
				t.Errorf("ConfirmNoteFor(%v) = %q, want the every-environment note %v", tt.args, note, tt.wantNote)
			}
		})
	}
	for _, want := range []string{"Arcane v3.3.0", "every event of every environment", "events tied to none stay", "without a count", "event.stats before and after"} {
		if !strings.Contains(s.Usage, want) {
			t.Errorf("usage lacks %q", want)
		}
	}
	if n := s.ParamNotes["environmentId"].Description; !strings.Contains(n, "A list is refused before the call") {
		t.Errorf("environmentId note does not refuse a list: %q", n)
	}
}

// The sentences that hold what Arcane v3.2.1 does (event/handler.go,
// event/service.go, pkg/pagination, middleware/environment.go), and none of
// the v2 claims they replaced.
func TestUsage_V321Notes(t *testing.T) {
	for id, wants := range map[string][]string{
		event.ActionList: {
			// mapDaemonEvent titles daemon events Docker <type> <action>: <name>.
			"titles such as Docker container die: <name>, metadata.source docker",
			// event_cleanup_job.go: "0 */6 * * *", 36 hours.
			"every 6 hours unless the eventCleanupInterval setting says otherwise) deletes events older than 36 hours",
			// search is one LIKE term, only severity and type split commas.
			"Filter with severity and type (each comma-separated for several), with search (one text matched as a substring)",
			// Arcane v3.3.0 adds the environmentId filter (ApplyFilter).
			"since Arcane v3.3.0",
			// SkipCount = !IncludeTotal: totals are -1 by default.
			"pagination.totalItems is -1 unless includeTotal is true",
		},
		event.ActionListRecent: {
			// GET /events is a manager-local path, so the manager's log answers.
			"from the event log of the Arcane this server talks to, also for a remote environment",
			// One ListEventsPaginated per filter, appended in order.
			"With type it runs one query per filter, in the order given",
			"the answer is not sorted as a whole, and an event two filters match comes twice",
			"Events tied to no environment, such as user logins, never appear, and an unknown environmentId answers an empty list",
		},
		event.ActionListByEnvironment: {
			// bootstrap/agent_bootstrap.go:52-75 and environment/service.go:648.
			"agent connected, disconnected or with its readiness unresponsive, environment updated",
			"Events not tied to an environment, such as user logins, never appear here",
		},
		event.ActionWaitChanges: {
			// PublishChange takes the head of the event type, with aliases.
			"A recorded event raises the kind its type starts with (a container start raises container, a git sync raises gitops), and event itself rises only when events are deleted",
			// The proxy rewrites the path to the agent's local id 0.
			"For a remote environment the agent answers from its own counters, with its own epoch and with environmentId 0",
			"An unknown environmentId fails with 404 Environment not found, and an agent that is not connected with 503",
			"(and 250 ms more, to fold changes made together)",
		},
		event.ActionStats: {
			"An event of any other severity counts as info",
		},
		event.ActionDelete: {
			"an unknown ID fails with 404 Failed to delete event: event not found",
			"Arcane records no event of the deletion",
		},
	} {
		s := spec(t, id)
		for _, want := range wants {
			if !strings.Contains(s.Usage, want) {
				t.Errorf("%s usage lacks %q", id, want)
			}
		}
	}
}

// The v2 and earlier claims the v3.2.1 notes replaced are gone from every
// usage and parameter note.
func TestUsage_NoStaleClaims(t *testing.T) {
	for _, stale := range []string{"carry the literal resource name 'name'", "Filter with severity, type and search, each comma-separated", "36 hours of history at most", "purged automatically after 36 hours"} {
		for _, s := range event.Specs() {
			if strings.Contains(s.Usage, stale) {
				t.Errorf("%s usage still says %q", s.ID, stale)
			}
			for name, p := range s.ParamNotes {
				if strings.Contains(p.Description, stale) {
					t.Errorf("%s %s still says %q", s.ID, name, stale)
				}
			}
		}
	}
}

// The parameter notes that hold Arcane v3.2.1's paging, sorting and long
// poll rules.
func TestParamNotes_V321(t *testing.T) {
	wait := spec(t, event.ActionWaitChanges)
	for param, want := range map[string]string{
		"wait":  "Arcane caps it at 55 seconds, and 0 or left out waits that long",
		"epoch": "Left out or different, the call answers at once without waiting",
		"since": "0 or left out answers at once whenever the environment has any revision",
	} {
		if got := wait.ParamNotes[param].Description; !strings.Contains(got, want) {
			t.Errorf("wait_changes %s description %q lacks %q", param, got, want)
		}
	}
	list := spec(t, event.ActionList)
	for param, want := range map[string]string{
		"search":       "without regard to letter case on Arcane's default SQLite database",
		"sort":         "resourceId, resourceName, userId or username",
		"order":        "DESC included, is taken as asc",
		"limit":        "20 when left out, 0 or below -1",
		"includeTotal": "With limit -1 the counts are always exact",
	} {
		if got := list.ParamNotes[param].Description; !strings.Contains(got, want) {
			t.Errorf("list %s description %q lacks %q", param, got, want)
		}
	}
	byEnv := spec(t, event.ActionListByEnvironment)
	if got := byEnv.ParamNotes["includeTotal"].Description; got != list.ParamNotes["includeTotal"].Description {
		t.Errorf("list_by_environment includeTotal = %q, want event.list's note", got)
	}
	if !strings.Contains(byEnv.ParamNotes["environmentId"].Description, "An ID that matches no environment returns an empty page, not an error") {
		t.Errorf("list_by_environment environmentId = %q", byEnv.ParamNotes["environmentId"].Description)
	}
}

// Served text (D47): printable ASCII without a semicolon.
func TestServedText_PrintableASCII(t *testing.T) {
	for _, s := range event.Specs() {
		texts := append([]string{s.Usage, s.NoNextSteps}, s.NextSteps...)
		texts = append(texts, s.Aliases...)
		if s.ConfirmNote != nil {
			texts = append(texts, s.ConfirmNote.Text)
		}
		for _, p := range s.ParamNotes {
			texts = append(texts, p.Description)
		}
		for _, text := range texts {
			for _, r := range text {
				if r < 0x20 || r > 0x7e || r == ';' {
					t.Errorf("%s served text has %q: %q", s.ID, r, text)
					break
				}
			}
		}
	}
}

// event.list_recent sends each type filter as its own query value, as
// Arcane reads the exploded parameter (one query per value), and keeps the
// commas inside one filter, which Arcane matches as any of them.
func TestListRecent_TypeFilters(t *testing.T) {
	cat, err := tools.BuildCatalog(actioncatalog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	s, ok := cat.Lookup(event.ActionListRecent)
	if !ok {
		t.Fatal("event.list_recent missing")
	}
	tests := []struct {
		name      string
		args      map[string]any
		env       string
		wantTypes []string
		wantLimit string
	}{
		{"two filters", map[string]any{"type": []any{"container", "image.pull,image.delete"}, "limit": float64(10)}, "0", []string{"container", "image.pull,image.delete"}, "10"},
		{"one filter on a named environment", map[string]any{"environmentId": "b7e1", "type": []any{"git.sync.run"}}, "b7e1", []string{"git.sync.run"}, ""},
		{"no type", map[string]any{"limit": float64(3)}, "0", nil, "3"},
		{"no arguments", map[string]any{}, "0", nil, ""},
		{"empty type list", map[string]any{"type": []any{}}, "0", nil, ""},
		{"null type", map[string]any{"type": nil}, "0", nil, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.Path != "/api/agents/"+tt.env+"/events" {
					t.Errorf("request = %s %s", r.Method, r.URL)
				}
				q := r.URL.Query()
				if got := q["type"]; !slices.Equal(got, tt.wantTypes) {
					t.Errorf("type = %q, want %q", got, tt.wantTypes)
				}
				if got := q.Get("limit"); got != tt.wantLimit {
					t.Errorf("limit = %q, want %q", got, tt.wantLimit)
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"success":true,"data":[{"id":"e1","type":"container.start"}]}`))
			}))
			defer srv.Close()
			c, _ := arcane.New(arcane.Options{BaseURL: srv.URL, APIKey: "k"})
			res, runErr := s.Run(context.Background(), &toolutil.Deps{Client: c, EnvironmentID: "0"}, tt.args)
			if runErr != nil {
				t.Fatalf("Run: %v", runErr)
			}
			if !strings.Contains(fmt.Sprint(res.Data), "container.start") {
				t.Fatalf("result = %+v, want the event Arcane answered", res)
			}
		})
	}
}

// event.list_recent fails as the generic executor does: a refused request is
// never sent, and Arcane's or the transport's error reaches the caller.
func TestListRecent_Errors(t *testing.T) {
	cat, err := tools.BuildCatalog(actioncatalog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	s, ok := cat.Lookup(event.ActionListRecent)
	if !ok {
		t.Fatal("event.list_recent missing")
	}
	t.Run("environment list refused", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			t.Errorf("request sent: %s", r.URL)
		}))
		defer srv.Close()
		c, _ := arcane.New(arcane.Options{BaseURL: srv.URL, APIKey: "k"})
		_, runErr := s.Run(context.Background(), &toolutil.Deps{Client: c, EnvironmentID: "0"}, map[string]any{"environmentId": "0,b7e1", "type": []any{"container"}})
		if runErr == nil || !strings.Contains(runErr.Error(), "a comma lists several") {
			t.Fatalf("err = %v, want the environment list refusal", runErr)
		}
	})
	t.Run("arcane error", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"title":"Internal Server Error","status":500,"detail":"Failed to list events: boom"}`))
		}))
		defer srv.Close()
		c, _ := arcane.New(arcane.Options{BaseURL: srv.URL, APIKey: "k"})
		_, runErr := s.Run(context.Background(), &toolutil.Deps{Client: c, EnvironmentID: "0"}, map[string]any{"type": []any{"container"}})
		if runErr == nil || !strings.Contains(runErr.Error(), "Failed to list events: boom") {
			t.Fatalf("err = %v, want Arcane's 500", runErr)
		}
	})
	t.Run("transport error", func(t *testing.T) {
		c, _ := arcane.New(arcane.Options{BaseURL: netfixture.DeadEndpoint(t), APIKey: "k"})
		_, runErr := s.Run(context.Background(), &toolutil.Deps{Client: c, EnvironmentID: "0"}, map[string]any{"type": []any{"container"}})
		if runErr == nil {
			t.Fatal("err = nil, want the connection failure")
		}
	})
}
