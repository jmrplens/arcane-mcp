// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// Scenarios of the search domain (Arcane v3.3.0, search/children/resources/
// service.go): one search over the resource types, environment types in
// the environments named alone, manager-wide types always.

// TestSearchV3_Resources searches a volume of the scenario on manager a's
// local environment and on the agent, which watches the same daemon and so
// finds it too, filters by type and limit, reads a manager-wide type (the
// caller's own user) without environments, and checks the refusals.
func TestSearchV3_Resources(t *testing.T) {
	agentID := estate.Managers["a"].Environments["agent"]
	EachSurface(t, func(t *T) {
		vol := fmt.Sprintf("mcpe2e-search-%s-%s-vol", runID, t.Surface[:3])
		t.Must("volume.create", map[string]any{"name": vol, "labels": map[string]any{"arcane-mcp-e2e": runID}})
		t.Cleanup("volume.delete", map[string]any{"volumeName": vol, "force": true})

		var rows []map[string]any
		t.Eventually(30*time.Second, "search.resources to find "+vol+" on both environments", func() bool {
			rows = Items(t.Must("search.resources", map[string]any{"query": vol, "environments": []any{"0", agentID}, "types": []any{"volume"}}))
			return srFind(rows, "0", vol) != nil && srFind(rows, agentID, vol) != nil
		})
		for _, r := range rows {
			if Str(r, "type") != "volume" {
				t.Fatalf("search.resources types [volume] returned %s", coreJSON(r))
			}
		}
		if r := srFind(rows, "0", vol); Str(r, "id") != vol {
			t.Fatalf("search.resources volume row = %s, want its name as id", coreJSON(r))
		}

		// Only the environments named are searched, and limit caps each type.
		if got := Items(t.Must("search.resources", map[string]any{"query": vol, "environments": []any{"0"}, "types": []any{"volume"}, "limit": 1})); len(got) != 1 || Str(got[0], "environmentId") != "0" {
			t.Fatalf("search.resources environments [0] limit 1 = %s", coreJSON(got))
		}
		// Without environments, environment types are not searched.
		if got := Items(t.Must("search.resources", map[string]any{"query": vol, "types": []any{"volume"}})); len(got) != 0 {
			t.Fatalf("search.resources without environments found environment resources: %s", coreJSON(got))
		}
		// An unknown type finds nothing and is not an error.
		if got := Items(t.Must("search.resources", map[string]any{"query": vol, "environments": []any{"0"}, "types": []any{"mcpe2e-nope"}})); len(got) != 0 {
			t.Fatalf("search.resources types [unknown] = %s", coreJSON(got))
		}
		srManagerWideAndRefusals(t, vol)
	})
}

// srManagerWideAndRefusals searches a manager-wide type (the caller's own
// user, found without environments) and checks the refusals of an empty
// query and a limit over 50.
func srManagerWideAndRefusals(t *T, vol string) {
	t.Helper()
	me := Str(t.Must("auth.me", nil), "username")
	users := Items(t.Must("search.resources", map[string]any{"query": me, "types": []any{"user"}}))
	found := false
	for _, u := range users {
		if Str(u, "type") != "user" || Str(u, "environmentId") != "" {
			t.Fatalf("search.resources types [user] returned %s", coreJSON(u))
		}
		found = found || Str(u, "name") == me
	}
	if !found {
		t.Fatalf("search.resources types [user] query %s = %s, want the caller's user", me, coreJSON(users))
	}

	if msg := t.MustFail("search.resources", map[string]any{"query": ""}, false); !strings.Contains(msg, "query") {
		t.Fatalf("search.resources with an empty query = %q", msg)
	}
	if msg := t.MustFail("search.resources", map[string]any{"query": vol, "limit": 51}, false); !strings.Contains(msg, "limit") {
		t.Fatalf("search.resources limit 51 = %q", msg)
	}
}

// srFind returns the row of rows for name on environment env, or nil.
func srFind(rows []map[string]any, env, name string) map[string]any {
	for _, r := range rows {
		if Str(r, "environmentId") == env && Str(r, "name") == name {
			return r
		}
	}
	return nil
}
