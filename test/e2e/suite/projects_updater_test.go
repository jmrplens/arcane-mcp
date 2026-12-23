// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"strings"
	"testing"
)

// projStaleTag is a real busybox tag that the scenario first points at the
// local busybox:1.37 image, so the container built from it is out of date
// and updater.container_update has something to apply.
const projStaleTag = "1.36.1-musl"

// TestProjects_Updater reads the updater's state and updates one specific,
// deliberately stale container (updater.run is reserved: it acts on the
// whole shared daemon).
func TestProjects_Updater(t *testing.T) {
	EachSurface(t, func(t *T) {
		pullTestImage(t)
		status := t.Must("updater.status", nil)
		if _, ok := status["updatingContainers"]; !ok {
			t.Fatalf("updater.status = %v", status)
		}

		stale := "busybox:" + projStaleTag
		t.Must("image.tag", map[string]any{"name": testImage, "repository": "busybox", "tag": projStaleTag})
		t.Cleanup("image.delete", map[string]any{"imageId": stale, "force": true})
		name := t.Name("upd-ctr")
		created := t.Must("container.create", map[string]any{
			"name":   name,
			"image":  stale,
			"cmd":    []any{"sh", "-c", "trap 'exit 0' TERM; while true; do sleep 1; done"},
			"labels": map[string]any{"arcane-mcp-e2e": runID},
		})
		oldID := Str(created, "id")
		// The update recreates the container under the same name.
		t.Cleanup("container.delete", map[string]any{"containerId": name, "force": true})
		t.Cleanup("container.delete", map[string]any{"containerId": oldID, "force": true})

		// Refused without confirm (never sent), with the opt-out note.
		if msg := t.MustFail("updater.container_update", map[string]any{"containerId": oldID}, false); !strings.Contains(msg, "even when it is kept out of automatic updates") {
			t.Fatalf("updater.container_update without confirm = %q", msg)
		}
		res := t.MustConfirm("updater.container_update", map[string]any{"containerId": oldID})
		items := Items(res)
		if Str(res, "checked") != "1" || len(items) != 1 || Str(items[0], "resourceName") != name {
			t.Fatalf("updater.container_update = %v", res)
		}
		if Str(items[0], "updateApplied") != "true" {
			t.Fatalf("updater.container_update did not apply the update: %v", res)
		}
		got := t.Must("container.get", map[string]any{"containerId": name})
		if Str(got, "id") == oldID || Str(got, "state.running") != "true" {
			t.Fatalf("container after update = %v", got)
		}
		// Only unscoped updater.run calls and the scheduled auto-update record
		// history (through the engine's RunRecorder); container_update does
		// not, so only the shape is checked here.
		hist := t.Must("updater.history", map[string]any{"limit": 20})
		if _, ok := hist["items"].([]any); !ok {
			t.Fatalf("updater.history = %v", hist)
		}
	})
}
