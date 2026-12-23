// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"encoding/base64"
	"testing"
)

// TestPlatform_EventsAndStream covers the event log, the live feed and the
// per-environment event views.
func TestPlatform_EventsAndStream(t *testing.T) {
	EachSurface(t, func(t *T) {
		stats := t.Must("event.stats", nil)
		if platformNum(stats, "total") <= 0 {
			t.Fatalf("event.stats reports no events on a live estate: %v", stats)
		}
		list := t.Must("event.list", map[string]any{"limit": 5, "sort": "timestamp", "order": "desc"})
		items := Items(list)
		if len(items) == 0 || Str(items[0], "id") == "" || Str(items[0], "type") == "" {
			t.Fatalf("event.list returned no usable events: %v", list)
		}
		if got := Str(list, "pagination.itemsPerPage"); got != "5" {
			t.Fatalf("event.list pagination.itemsPerPage = %s, want 5", got)
		}
		// Severity filter: every item is of the requested severity.
		for _, it := range Items(t.Must("event.list", map[string]any{"severity": "info", "limit": 10})) {
			if Str(it, "severity") != "info" {
				t.Fatalf("event.list severity=info returned %v", it)
			}
		}
		agentID := estate.Managers["a"].Environments["agent"]
		byEnv := t.Must("event.list_by_environment", map[string]any{"environmentId": agentID, "limit": 10})
		for _, it := range Items(byEnv) {
			if Str(it, "environmentId") != agentID {
				t.Fatalf("event.list_by_environment(%s) returned an event of %s", agentID, Str(it, "environmentId"))
			}
		}

		platformStreamSnapshot(t)
	})
}

// platformStreamSnapshot reads the live feed for a few seconds and checks
// the channel filter.
func platformStreamSnapshot(t *T) {
	feed := t.Must("stream.snapshot", map[string]any{"channels": "environments,version", "seconds": 3, "maxEvents": 10})
	events := platformList(feed, "events")
	if len(events) == 0 {
		t.Fatalf("stream.snapshot received nothing in 3 s: %v", feed)
	}
	sawEnv := false
	for _, ev := range events {
		ch := Str(ev, "data.channel")
		if ch != "environments" && ch != "version" {
			t.Fatalf("stream.snapshot channels=environments,version delivered channel %q", ch)
		}
		// Arcane v2.17.0 names the local environment after the host
		// ("Local Docker" before), so look for its fixed ID.
		if ch == "environments" {
			data, _ := ev["data"].(map[string]any)
			env, _ := data["environment"].(map[string]any)
			if FindItem(platformList(env, "environments"), "id", "0") != nil {
				sawEnv = true
			}
		}
	}
	if !sawEnv {
		t.Fatalf("stream.snapshot environments channel never listed the local environment: %v", feed)
	}
}

// TestPlatform_Activities drives a background activity on every surface: a
// container stop that the container ignores (actStubbornCmd traps SIGTERM,
// so Docker waits for its timeout) stays running long enough to be listed,
// inspected and cancelled. The checks of the running activity come between
// actStartStop and actAwaitTerm, so the cancel follows the container's
// SIGTERM mark at once: before the mark the cancel can reach the stored row
// ahead of the work's cancel function, and the stop then runs to its end
// (a flake seen in CI). actCancel checks the cancel's
// effect: the running snapshot, the stop's failure, the cancelled status
// and the refusal of a second cancel.
func TestPlatform_Activities(t *testing.T) {
	EachSurface(t, func(t *T) {
		platformPull(t, "busybox", "1.37")
		name := t.Name("stubborn")
		id := platformContainer(t, map[string]any{"name": name, "image": platformBusybox, "cmd": actStubbornCmd})

		act, done := actStartStop(t, "", id, name)
		actID := Str(act, "id")
		if Str(act, "resourceId") != id {
			t.Fatalf("running container_stop activity of %s = %s", name, coreJSON(act))
		}
		// The same row through the status and type filters alone.
		list := t.Must("activity.list", map[string]any{"status": "running", "type": "container_stop", "limit": 50})
		if FindItem(Items(list), "id", actID) == nil {
			t.Fatalf("activity.list status=running type=container_stop does not list %s: %s", actID, coreJSON(list))
		}
		got := t.Must("activity.get", map[string]any{"activityId": actID, "limit": 20})
		if Str(got, "activity.id") != actID || Str(got, "activity.type") != "container_stop" ||
			Str(got, "activity.status") != "running" || got["messages"] == nil {
			t.Fatalf("activity.get(%s) = %v", actID, got)
		}
		actAwaitTerm(t, "", id, name, done)
		actCancel(t, "", act, done)
	})
}

// platformB64 is base64 of s, for upload payloads.
func platformB64(b []byte) string { return base64.StdEncoding.EncodeToString(b) }
