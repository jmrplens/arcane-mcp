// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
)

// Scenarios of the event domain on Arcane v3.2.1: the log's filters,
// sorting and paging over events a volume of the scenario leaves (Arcane's
// own on the local environment and the daemon's, forwarded by the agent and
// the edge processes that watch the same daemon), the per-environment views,
// the severity counts, the deletion of one event and the long poll of the
// change revisions, bounded and woken by a change of the scenario's own.

// evName is a resource name of this domain's v3 scenarios, unique to the
// run and surface: mcpe2e-event-<run>-<surface>-<label>.
func evName(t *T, label string) string {
	return fmt.Sprintf("mcpe2e-event-%s-%s-%s", runID, t.Surface[:3], label)
}

// evEnv is the ID of one of manager a's environments.
func evEnv(role string) string { return estate.Managers["a"].Environments[role] }

// evTimes checks that items come newest first.
func evTimes(t *T, what string, items []map[string]any) {
	t.Helper()
	var prev time.Time
	for i, it := range items {
		ts, err := time.Parse(time.RFC3339Nano, Str(it, "timestamp"))
		if err != nil {
			t.Fatalf("%s: item %d has no timestamp: %s", what, i, coreJSON(it))
		}
		if i > 0 && ts.After(prev) {
			t.Fatalf("%s: item %d (%s) is newer than the one before (%s)", what, i, ts, prev)
		}
		prev = ts
	}
}

// evCreated returns the first volume.create item whose environmentId is
// env, or nil.
func evCreated(items []map[string]any, env string) map[string]any {
	for _, it := range items {
		if Str(it, "type") == "volume.create" && Str(it, "environmentId") == env {
			return it
		}
	}
	return nil
}

// evKinds returns the kinds map of a wait_changes answer and its highest
// revision.
func evKinds(t *T, ch map[string]any) (kinds map[string]float64, top float64) {
	t.Helper()
	raw, ok := ch["kinds"].(map[string]any)
	if !ok && ch["kinds"] != nil {
		t.Fatalf("event.wait_changes kinds is not a map: %s", coreJSON(ch))
	}
	kinds = map[string]float64{}
	for k, v := range raw {
		f, isNum := v.(float64)
		if !isNum {
			t.Fatalf("event.wait_changes kinds.%s = %v, want a number", k, v)
		}
		kinds[k] = f
		top = max(top, f)
	}
	return kinds, top
}

// evClient is a client straight to manager a, for a change made while an
// action call is still waiting.
func evClient(t *T) *arcane.Client {
	t.Helper()
	mgr, err := estate.Manager("a")
	if err != nil {
		t.Fatal(err)
	}
	c, err := arcane.New(arcane.Options{BaseURL: mgr.BaseURL, APIKey: mgr.APIKey, Timeout: time.Minute, UserAgent: "arcane-mcp-e2e-event"})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// TestEventV3_LogAndDelete creates and removes a volume on the local
// environment and reads the events it leaves through every list action:
// Arcane's own volume.create (environmentId 0, severity success) and the
// daemon's, which the agent and edge processes forward under their own
// environment IDs (metadata.source docker). Then it checks the counts and
// deletes Arcane's event, which raises the event revision.
func TestEventV3_LogAndDelete(t *testing.T) {
	agentID, edgeID := evEnv("agent"), evEnv("edge")
	EachSurface(t, func(t *T) {
		vol := evName(t, "log")
		t.Must("volume.create", map[string]any{"name": vol, "labels": map[string]any{"arcane-mcp-e2e": runID}})
		t.Cleanup("volume.delete", map[string]any{"volumeName": vol, "force": true})

		own := evList(t, vol, agentID, edgeID)
		evByEnvironment(t, vol, agentID)
		evEnvironmentFilter(t, vol, agentID)

		// event.stats: the counts add up.
		stats := t.Must("event.stats", nil)
		total := platformNum(stats, "total")
		if total <= 0 || total != platformNum(stats, "info")+platformNum(stats, "success")+platformNum(stats, "warning")+platformNum(stats, "error") {
			t.Fatalf("event.stats = %s, want total > 0 and the sum of the severities", coreJSON(stats))
		}

		evDelete(t, vol, Str(own, "id"))

		// event.list_recent, after the volume is gone.
		t.MustConfirm("volume.delete", map[string]any{"volumeName": vol})
		evRecent(t, vol, agentID)
	})
}

// evList checks event.list over the events of vol and returns Arcane's own
// volume.create event: the search finds it and the two forwarded ones, type
// keeps a category, an exact type or nothing for a partial path, severity
// keeps the success event, and the counts follow includeTotal.
func evList(t *T, vol, agentID, edgeID string) map[string]any {
	t.Helper()
	var mine []map[string]any
	t.Eventually(30*time.Second, "the volume.create events of "+vol, func() bool {
		mine = Items(t.Must("event.list", map[string]any{"search": vol, "limit": 50}))
		return evCreated(mine, "0") != nil && evCreated(mine, agentID) != nil && evCreated(mine, edgeID) != nil
	})
	own := evCreated(mine, "0")
	if Str(own, "severity") != "success" || Str(own, "resourceName") != vol || Str(own, "metadata.source") == "docker" {
		t.Fatalf("Arcane's volume.create event = %s", coreJSON(own))
	}
	if fwd := evCreated(mine, agentID); Str(fwd, "metadata.source") != "docker" || !strings.Contains(Str(fwd, "title"), vol) {
		t.Fatalf("the agent's forwarded volume.create event = %s", coreJSON(fwd))
	}

	evEvery(t, "type=volume", map[string]any{"search": vol, "type": "volume"}, func(it map[string]any) bool {
		return strings.HasPrefix(Str(it, "type"), "volume.")
	})
	if n := len(evEvery(t, "type=volume.create", map[string]any{"search": vol, "type": "volume.create"}, func(it map[string]any) bool {
		return Str(it, "type") == "volume.create"
	})); n < 3 {
		t.Fatalf("event.list type=volume.create search=%s found %d events, want 3", vol, n)
	}
	evEvery(t, "type=volume.backup (a partial path matches nothing)", map[string]any{"search": vol, "type": "volume.backup"}, nil)
	succ := evEvery(t, "severity=success", map[string]any{"search": vol, "severity": "success"}, func(it map[string]any) bool {
		return Str(it, "severity") == "success"
	})
	if FindItem(succ, "id", Str(own, "id")) == nil {
		t.Fatalf("event.list severity=success misses Arcane's event: %s", coreJSON(succ))
	}

	page := t.Must("event.list", map[string]any{"search": vol, "sort": "timestamp", "order": "desc", "limit": 2})
	evTimes(t, "event.list sort=timestamp order=desc", Items(page))
	if Str(page, "pagination.totalItems") != "-1" || Str(page, "pagination.hasNextPage") != "true" {
		t.Fatalf("event.list without includeTotal: pagination = %s, want totalItems -1 and a next page", coreJSON(page["pagination"]))
	}
	counted := t.Must("event.list", map[string]any{"search": vol, "includeTotal": true, "limit": 50})
	if n := platformNum(counted, "pagination.totalItems"); int(n) != len(Items(counted)) || n < 3 {
		t.Fatalf("event.list includeTotal: totalItems %v for %d items", n, len(Items(counted)))
	}
	return own
}

// evEvery runs event.list with params, checks every item with ok (none may
// come back when ok is nil) and returns the items.
func evEvery(t *T, what string, params map[string]any, ok func(map[string]any) bool) []map[string]any {
	t.Helper()
	params["limit"] = 50
	items := Items(t.Must("event.list", params))
	for _, it := range items {
		if ok == nil || !ok(it) {
			t.Fatalf("event.list %s returned %s", what, coreJSON(it))
		}
	}
	return items
}

// evByEnvironment checks that the agent's view holds its forwarded event of
// vol and nothing of another environment, and that an unknown environment
// answers an empty page.
func evByEnvironment(t *T, vol, agentID string) {
	t.Helper()
	byAgent := Items(t.Must("event.list_by_environment", map[string]any{"environmentId": agentID, "search": vol, "limit": 50}))
	if evCreated(byAgent, agentID) == nil {
		t.Fatalf("event.list_by_environment(agent) misses the forwarded volume.create: %s", coreJSON(byAgent))
	}
	for _, it := range byAgent {
		if Str(it, "environmentId") != agentID {
			t.Fatalf("event.list_by_environment(agent) returned an event of %q: %s", Str(it, "environmentId"), coreJSON(it))
		}
	}
	nope := t.Must("event.list_by_environment", map[string]any{"environmentId": evName(t, "nope"), "limit": 5})
	if got := Items(nope); len(got) != 0 {
		t.Fatalf("event.list_by_environment of an unknown environment = %s, want an empty page", coreJSON(got))
	}
}

// evDelete deletes the event evID of vol: refused without confirm, with its
// note, then gone from the log with the event revision raised, then 404.
func evDelete(t *T, vol, evID string) {
	t.Helper()
	if msg := t.MustFail("event.delete", map[string]any{"eventId": evID}, false); !strings.Contains(msg, "The entry leaves the event log for every user") {
		t.Fatalf("event.delete without confirm = %q, want the confirmation note", msg)
	}
	before := t.Must("event.wait_changes", map[string]any{"environmentId": "0"})
	_, top := evKinds(t, before)
	t.MustConfirm("event.delete", map[string]any{"eventId": evID})
	if FindItem(Items(t.Must("event.list", map[string]any{"search": vol, "limit": 50})), "id", evID) != nil {
		t.Fatalf("event %s still listed after event.delete", evID)
	}
	after := t.Must("event.wait_changes", map[string]any{"environmentId": "0", "epoch": Str(before, "epoch"), "since": top, "wait": 5})
	if kinds, _ := evKinds(t, after); kinds["event"] <= top {
		t.Fatalf("event.delete did not raise the event revision above %v: %s", top, coreJSON(after))
	}
	if msg := t.MustFail("event.delete", map[string]any{"eventId": evID}, true); !strings.Contains(msg, "event not found") {
		t.Fatalf("deleting the event again = %q, want event not found", msg)
	}
}

// evEnvironmentFilter checks the environmentId filter Arcane v3.3.0 added to
// event.list and event.stats (#5313): one environment's events alone, its
// counts within the global ones, and a list refused before the call.
func evEnvironmentFilter(t *T, vol, agentID string) {
	t.Helper()
	for _, env := range []string{"0", agentID} {
		items := Items(t.Must("event.list", map[string]any{"search": vol, "environmentId": env, "limit": 50}))
		if evCreated(items, env) == nil {
			t.Fatalf("event.list environmentId %s misses the volume.create event of %s: %s", env, vol, coreJSON(items))
		}
		for _, it := range items {
			if Str(it, "environmentId") != env {
				t.Fatalf("event.list environmentId %s returned an event of %q: %s", env, Str(it, "environmentId"), coreJSON(it))
			}
		}
	}
	all := t.Must("event.stats", nil)
	local := t.Must("event.stats", map[string]any{"environmentId": "0"})
	if lt := platformNum(local, "total"); lt <= 0 || lt > platformNum(all, "total") {
		t.Fatalf("event.stats environmentId 0 total %v, global %v", lt, platformNum(all, "total"))
	}
	for _, id := range []string{"event.list", "event.stats"} {
		if msg := t.MustFail(id, map[string]any{"environmentId": "0," + agentID}, false); !strings.Contains(msg, "environmentId") {
			t.Fatalf("%s with a comma-separated environmentId = %q, want the refusal", id, msg)
		}
	}
}

// TestEventV3_DeleteAll covers event.delete_all (Arcane v3.3.0) on manager
// b, whose event log no other scenario reads back: the refusals without
// confirm (the note when no environment is named), a list refused before
// the call, and a delete of the local environment's events, which leaves
// none of them while the events tied to no environment stay counted.
func TestEventV3_DeleteAll(t *testing.T) {
	EachSurfaceWith(t, Options{Env: BLocal}, func(t *T) {
		vol := evName(t, "all")
		t.Must("volume.create", map[string]any{"name": vol, "labels": map[string]any{"arcane-mcp-e2e": runID}})
		t.Cleanup("volume.delete", map[string]any{"volumeName": vol, "force": true})
		t.Eventually(30*time.Second, "the volume.create event of "+vol+" on manager b", func() bool {
			return evCreated(Items(t.Must("event.list", map[string]any{"search": vol, "environmentId": "0", "limit": 50})), "0") != nil
		})

		if msg := t.MustFail("event.delete_all", nil, false); !strings.Contains(msg, "every event of every environment") {
			t.Fatalf("event.delete_all without environmentId or confirm = %q, want the confirmation note", msg)
		}
		if msg := t.MustFail("event.delete_all", map[string]any{"environmentId": "0"}, false); !strings.Contains(msg, "event.delete_all is destructive") || strings.Contains(msg, "every event of every environment") {
			t.Fatalf("event.delete_all environmentId 0 without confirm = %q, want the refusal without the note", msg)
		}
		if msg := t.MustFail("event.delete_all", map[string]any{"environmentId": "0,0"}, true); !strings.Contains(msg, "environmentId") {
			t.Fatalf("event.delete_all with a comma-separated environmentId = %q, want the refusal", msg)
		}
		if FindItem(Items(t.Must("event.list", map[string]any{"search": vol, "limit": 50})), "type", "volume.create") == nil {
			t.Fatalf("a refused event.delete_all removed the events of %s", vol)
		}

		before := t.Must("event.stats", nil)
		res := t.MustConfirm("event.delete_all", map[string]any{"environmentId": "0"})
		if !strings.Contains(coreRaw(res), "Events deleted successfully") {
			t.Fatalf("event.delete_all = %v", res)
		}
		if left := Items(t.Must("event.list", map[string]any{"search": vol, "environmentId": "0", "limit": 50})); len(left) != 0 {
			t.Fatalf("event.list environmentId 0 after event.delete_all: %s", coreJSON(left))
		}
		local := t.Must("event.stats", map[string]any{"environmentId": "0"})
		after := t.Must("event.stats", nil)
		// The volume's own cleanup and other calls may add events between
		// the reads: the local count restarts near zero, the global one
		// keeps what is tied to no environment.
		if platformNum(local, "total") > 5 || platformNum(after, "total") > platformNum(before, "total") {
			t.Fatalf("event.stats after event.delete_all: local %s, global %s, before %s", coreJSON(local), coreJSON(after), coreJSON(before))
		}
	})
}

// evRecent checks event.list_recent: one query per type filter, a filter
// with commas, no filter, a remote environment and an unknown one.
func evRecent(t *T, vol, agentID string) {
	t.Helper()
	two := Items(t.Must("event.list_recent", map[string]any{"type": []any{"volume.delete", "volume"}, "limit": 1}))
	if len(two) != 2 || Str(two[0], "type") != "volume.delete" || !strings.HasPrefix(Str(two[1], "type"), "volume.") {
		t.Fatalf("event.list_recent type [volume.delete volume] limit 1 = %s, want one event per filter", coreJSON(two))
	}
	for _, it := range two {
		if Str(it, "environmentId") != "0" {
			t.Fatalf("event.list_recent on the local environment returned an event of %q", Str(it, "environmentId"))
		}
	}
	both := Items(t.Must("event.list_recent", map[string]any{"type": []any{"volume.create,volume.delete"}, "limit": 5}))
	if len(both) == 0 || len(both) > 5 {
		t.Fatalf("event.list_recent type [volume.create,volume.delete] limit 5 = %d events", len(both))
	}
	for _, it := range both {
		if typ := Str(it, "type"); typ != "volume.create" && typ != "volume.delete" {
			t.Fatalf("event.list_recent type [volume.create,volume.delete] returned %s", coreJSON(it))
		}
	}
	evTimes(t, "event.list_recent with one filter", both)
	latest := Items(t.Must("event.list_recent", map[string]any{"limit": 3}))
	if len(latest) == 0 || len(latest) > 3 {
		t.Fatalf("event.list_recent limit 3 = %d events", len(latest))
	}
	evTimes(t, "event.list_recent without type", latest)

	// The agent's view, from the manager's log: its forwarded destroy event.
	t.Eventually(30*time.Second, "the agent's forwarded volume.delete of "+vol, func() bool {
		for _, it := range Items(t.Must("event.list_recent", map[string]any{"environmentId": agentID, "type": []any{"volume.delete"}, "limit": 50})) {
			if Str(it, "environmentId") != agentID {
				t.Fatalf("event.list_recent(agent) returned an event of %q", Str(it, "environmentId"))
			}
			if strings.Contains(Str(it, "title"), vol) {
				return true
			}
		}
		return false
	})
	if got := Items(t.Must("event.list_recent", map[string]any{"environmentId": evName(t, "nope"), "limit": 5})); len(got) != 0 {
		t.Fatalf("event.list_recent of an unknown environment = %s, want an empty list", coreJSON(got))
	}
}

// TestEventV3_WaitChanges long-polls the change revisions, every wait
// bounded: the first call answers at once, a wait with Arcane's epoch and the
// highest revision is woken by a volume created meanwhile, a wrong epoch
// answers at once, a remote environment is answered by its agent and an
// unknown one is refused.
func TestEventV3_WaitChanges(t *testing.T) {
	agentID := evEnv("agent")
	EachSurface(t, func(t *T) {
		start := time.Now()
		first := t.Must("event.wait_changes", map[string]any{"wait": 10})
		if el := time.Since(start); el > 5*time.Second {
			t.Fatalf("event.wait_changes without epoch took %s, want an answer at once", el)
		}
		epoch := Str(first, "epoch")
		if Str(first, "environmentId") != "0" || epoch == "" {
			t.Fatalf("event.wait_changes on the local environment = %s", coreJSON(first))
		}
		_, top := evKinds(t, first)

		// A volume created two seconds into the wait wakes it.
		vol := evName(t, "wake")
		t.Cleanup("volume.delete", map[string]any{"volumeName": vol, "force": true})
		client := evClient(t)
		body := coreEncode(t, map[string]any{"name": vol, "labels": map[string]any{"arcane-mcp-e2e": runID}})
		created := make(chan error, 1)
		go func() {
			time.Sleep(2 * time.Second)
			created <- client.JSON(t.Ctx(), arcane.Request{Method: http.MethodPost, Path: "/agents/0/volumes", Body: body, ContentType: "application/json"}, nil)
		}()
		start = time.Now()
		woke := t.Must("event.wait_changes", map[string]any{"epoch": epoch, "since": top, "wait": 15})
		el := time.Since(start)
		if err := <-created; err != nil {
			t.Fatalf("creating %s during the wait: %v", vol, err)
		}
		if _, now := evKinds(t, woke); now <= top || el >= 15*time.Second {
			t.Fatalf("event.wait_changes since %v answered after %s with %s, want a newer revision before the 15 s bound", top, el, coreJSON(woke))
		}
		// The volume's own change is above the revision seen before the wait.
		t.Eventually(10*time.Second, "the volume revision of "+vol, func() bool {
			ch := t.Must("event.wait_changes", map[string]any{"epoch": epoch, "since": top, "wait": 1})
			kinds, _ := evKinds(t, ch)
			return kinds["volume"] > top
		})

		// A wrong epoch answers at once with Arcane's.
		start = time.Now()
		wrong := t.Must("event.wait_changes", map[string]any{"epoch": "mcpe2e-event", "since": 1 << 40, "wait": 15})
		if took := time.Since(start); took > 5*time.Second || Str(wrong, "epoch") != epoch {
			t.Fatalf("event.wait_changes with a wrong epoch took %s and answered %s, want epoch %s at once", took, coreJSON(wrong), epoch)
		}

		// A remote environment is answered by its agent.
		remote := t.Must("event.wait_changes", map[string]any{"environmentId": agentID, "wait": 5})
		if Str(remote, "environmentId") != "0" || Str(remote, "epoch") == "" || Str(remote, "epoch") == epoch {
			t.Fatalf("event.wait_changes on the agent = %s, want environmentId 0 and the agent's own epoch", coreJSON(remote))
		}
		evKinds(t, remote)

		if msg := t.MustFail("event.wait_changes", map[string]any{"environmentId": evName(t, "nope"), "wait": 1}, false); !strings.Contains(msg, "Environment not found") {
			t.Fatalf("event.wait_changes on an unknown environment = %q", msg)
		}
	})
}
