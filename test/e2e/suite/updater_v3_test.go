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

// updName names a resource of the updater scenarios with the updater
// domain's prefix, unique to this run and surface.
func updName(t *T, label string) string {
	return fmt.Sprintf("mcpe2e-updater-%s-%s-%s", runID, t.Surface[:3], label)
}

// updStale is the stale image reference of the scenarios.
const updStale = "busybox:" + projStaleTag

// updStaleTag points busybox:<projStaleTag> at the local busybox:1.37 image,
// so a container or service created from it runs an image that the
// registry's busybox:<projStaleTag> no longer matches. TestUpdater_V3
// removes the tag at the end.
func updStaleTag(t *T) string {
	t.Helper()
	t.Must("image.tag", map[string]any{"name": testImage, "repository": "busybox", "tag": projStaleTag})
	return updStale
}

// TestUpdater_V3 covers the updater domain on Arcane v3.2.0 on every
// surface, except updater.run, which acts on the whole shared daemon
// and lives in zz_global_test.go: the live view and the history, a
// project check that finds a running service on an older image than its
// tag (new in v3.2.0) and skips a service with the update-check label, and
// an asynchronous single-container update followed through its activity.
func TestUpdater_V3(t *testing.T) {
	EachSurface(t, func(t *T) {
		pullTestImage(t)
		t.Cleanup("image.delete", map[string]any{"imageId": updStale, "force": true})
		updReadState(t)
		updContainerAsync(t)
		updProjectCheck(t)
		updOverview(t)
	})
}

// updOverview checks updater.overview (Arcane v3.3.0, GetOverview in
// internal/updater/service.go): the totals add up to the trend's days,
// which fall within the window, oldest first, the lists keep to ten
// entries, and a days value outside 1-365 is refused.
func updOverview(t *T) {
	t.Helper()
	const days = 7
	ov := t.Must("updater.overview", map[string]any{"environmentId": t.EnvID(), "days": days})
	totals := swarmMap(ov, "totals")
	for _, k := range []string{"updated", "failed", "blocked", "containers", "projects"} {
		if n, ok := totals[k].(float64); !ok || n < 0 {
			t.Fatalf("updater.overview totals.%s = %v: %s", k, totals[k], coreJSON(ov))
		}
	}
	trend := platformList(ov, "trend")
	var updated, failed, blocked float64
	// A day of slack: the call and this clock may sit on either side of a
	// UTC midnight.
	oldest := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, -days).Format(time.DateOnly)
	prev := ""
	for _, p := range trend {
		d := Str(p, "date")
		if d < oldest || d <= prev {
			t.Fatalf("updater.overview trend day %q out of order or before %s: %s", d, oldest, coreJSON(ov))
		}
		prev = d
		updated += platformNum(p, "updated")
		failed += platformNum(p, "failed")
		blocked += platformNum(p, "blocked")
	}
	if updated != platformNum(totals, "updated") || failed != platformNum(totals, "failed") || blocked != platformNum(totals, "blocked") {
		t.Fatalf("updater.overview totals %s do not match the trend (updated %v, failed %v, blocked %v)", coreJSON(totals), updated, failed, blocked)
	}
	for _, f := range platformList(ov, "failures") {
		if Str(f, "name") == "" || Str(f, "failedAt") == "" {
			t.Fatalf("updater.overview failure without a name or a time: %s", coreJSON(f))
		}
	}
	for _, k := range []string{"recent", "failures", "topContainers", "topProjects"} {
		if n := len(platformList(ov, k)); n > 10 {
			t.Fatalf("updater.overview %s has %d entries, want at most 10", k, n)
		}
	}
	if n := len(platformList(ov, "topContainers")); float64(n) > platformNum(totals, "containers") {
		t.Fatalf("updater.overview lists %d top containers of %v updated", n, platformNum(totals, "containers"))
	}
	if msg := t.MustFail("updater.overview", map[string]any{"environmentId": t.EnvID(), "days": 366}, false); !strings.Contains(msg, "days") {
		t.Fatalf("updater.overview days=366: %s", msg)
	}
}

// updReadState reads the live status and a bounded history.
func updReadState(t *T) {
	t.Helper()
	status := t.Must("updater.status", map[string]any{"environmentId": t.EnvID()})
	if _, ok := status["updatingContainers"].(float64); !ok {
		t.Fatalf("updater.status = %v", status)
	}
	if _, ok := status["containerIds"].([]any); !ok {
		t.Fatalf("updater.status containerIds = %v", status)
	}
	hist := t.Must("updater.history", map[string]any{"limit": 1})
	items, ok := hist["items"].([]any)
	if !ok || len(items) > 1 {
		t.Fatalf("updater.history limit=1 = %v", hist)
	}
}

// updContainerAsync updates a stale container with async=true: the answer
// is the accepted activity, which ends with the container recreated under
// a new ID from the image the registry serves for its tag.
func updContainerAsync(t *T) {
	t.Helper()
	stale := updStaleTag(t)
	name := updName(t, "async")
	created := t.Must("container.create", map[string]any{
		"name":   name,
		"image":  stale,
		"cmd":    []any{"sh", "-c", "trap 'exit 0' TERM; while true; do sleep 1; done"},
		"labels": map[string]any{"arcane-mcp-e2e": runID},
	})
	oldID := Str(created, "id")
	t.Cleanup("container.delete", map[string]any{"containerId": name, "force": true})
	t.Cleanup("container.delete", map[string]any{"containerId": oldID, "force": true})

	act := t.MustConfirm("updater.container_update", map[string]any{"containerId": oldID, "async": true})
	actID := Str(act, "id")
	if actID == "" {
		t.Fatalf("updater.container_update async=true = %v", act)
	}
	var last map[string]any
	t.Eventually(3*time.Minute, "the container update activity to end", func() bool {
		last = t.Must("activity.get", map[string]any{"activityId": actID})
		switch strings.ToLower(Str(last, "activity.status") + Str(last, "status")) {
		case "succeeded", "completed", "success":
			return true
		case "failed", "cancelled", "canceled":
			t.Fatalf("container update activity failed: %v", last)
		}
		return false
	})
	got := t.Must("container.get", map[string]any{"containerId": name})
	if Str(got, "id") == oldID || Str(got, "id") == "" {
		t.Fatalf("container after the async update kept its ID: %v (activity %v)", got, last)
	}
}

// updProjectCheck checks a deployed project whose service runs the
// busybox:1.37 image under the stale tag: first while the local tag still
// points at it, then after the tag was pulled, so only the running container
// is out of date (the case Arcane v3.2.0 added). A service with the
// update-check label set to false is never reported. The check replaces
// the project's stored records, which project.updates then returns.
func updProjectCheck(t *T) {
	t.Helper()
	stale := updStaleTag(t)
	name := updName(t, "proj")
	compose := "services:\n" +
		"  app:\n" +
		"    image: " + stale + "\n" +
		"    command: [\"sh\", \"-c\", \"trap 'exit 0' TERM; while true; do sleep 1; done\"]\n" +
		"    labels:\n" +
		"      arcane-mcp-e2e: \"" + runID + "\"\n" +
		"  quiet:\n" +
		"    image: " + stale + "\n" +
		"    command: [\"sh\", \"-c\", \"trap 'exit 0' TERM; while true; do sleep 1; done\"]\n" +
		"    labels:\n" +
		"      arcane-mcp-e2e: \"" + runID + "\"\n" +
		"      com.getarcaneapp.arcane.update-check: \"false\"\n"
	created := projCreate(t, name, compose, "", nil, nil)
	id := Str(created, "id")
	t.Must("project.deploy", map[string]any{"action": "up", "projectId": id, "pullPolicy": "never"})
	t.Cleanup("project.lifecycle", map[string]any{"action": "down", "projectId": id})

	check := func(when string) {
		chk := t.Must("updater.project_check", map[string]any{"projectId": id})
		t.Logf("updater.project_check %s = %v", when, chk)
		if Str(chk, "hasUpdate") != "true" || Str(chk, "serviceUpdates.app.updateInfo.hasUpdate") != "true" {
			t.Fatalf("updater.project_check %s found no update for app: %v", when, chk)
		}
		if Str(chk, "serviceUpdates.quiet.updateInfo.hasUpdate") == "true" {
			t.Fatalf("updater.project_check %s reported the service with update-check=false: %v", when, chk)
		}
	}
	check("with the stale local tag")
	if pl := mustPull(t, map[string]any{"imageName": "busybox", "tag": projStaleTag}); Str(pl, "status") != "completed" {
		t.Fatalf("image.pull busybox:%s = %v", projStaleTag, pl)
	}
	check("with a current local tag and the old image running")

	stored := t.Must("project.updates", map[string]any{"projectId": id})
	if !strings.Contains(fmt.Sprint(stored), "hasUpdate:true") {
		t.Fatalf("project.updates after the check = %v", stored)
	}
	// A discovered compose project is not a project Arcane manages.
	if msg := t.MustFail("updater.project_check", map[string]any{"projectId": "compose:" + name}, false); !strings.Contains(strings.ToLower(msg), "not found") {
		t.Fatalf("updater.project_check on compose:%s = %q", name, msg)
	}
}
