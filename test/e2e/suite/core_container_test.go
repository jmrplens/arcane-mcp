// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"context"
	"strings"
	"testing"
	"time"
)

// coreGenerateCompose generates a Compose file from the busybox container
// id, named by its ID, its name and its short ID, and checks that a name no
// container has answers 404.
func coreGenerateCompose(t *T, id, name string) {
	t.Helper()
	for _, ref := range []string{id, name, id[:12]} {
		compose := t.Must("container.generate_compose", map[string]any{"containerIds": []any{ref}})
		if !strings.Contains(coreRaw(compose), "services") || !strings.Contains(coreRaw(compose), "busybox") {
			t.Fatalf("container.generate_compose of %s = %s", ref, coreJSON(compose))
		}
	}
	msg := t.MustFail("container.generate_compose", map[string]any{"containerIds": []any{name + "-none"}}, false)
	if statusOf(msg) != 404 || !strings.Contains(msg, "Failed to generate compose file") {
		t.Fatalf("container.generate_compose of an unknown container = %s", msg)
	}
}

// TestCore_ContainerOperations covers the container actions beyond the
// basic lifecycle: counts, pause/unpause, kill, edit_config/edit, redeploy,
// commit, generate_compose, logs_download, stats_all, set_auto_update, and
// the published-port listing (port.list).
func TestCore_ContainerOperations(t *testing.T) {
	EachSurface(t, func(t *T) {
		pullTestImage(t)
		id, name := coreHelper(t, "ops", map[string]any{"ports": map[string]any{"8080": ""}})
		t.Must("container.lifecycle", map[string]any{"action": "start", "containerId": id})
		coreWaitState(t, id, "running")

		counts := t.Must("container.counts", nil)
		if coreNum(counts, "runningContainers") < 1 || coreNum(counts, "totalContainers") < coreNum(counts, "runningContainers") {
			t.Fatalf("container.counts = %v", counts)
		}
		for _, k := range []string{"stoppedContainers", "unhealthyContainers", "updatesAvailable"} {
			if _, ok := counts[k]; !ok {
				t.Fatalf("container.counts has no %s: %v", k, counts)
			}
		}
		labeled := t.Must("container.list", map[string]any{"label": "arcane-mcp-e2e=" + runID, "limit": 100})
		if FindItem(Items(labeled), "names", name) == nil {
			t.Fatalf("container.list label filter misses %s: %s", name, coreJSON(labeled))
		}

		// Published ports.
		t.Eventually(30*time.Second, "port.list to show "+name, func() bool {
			ports := Items(t.Must("port.list", map[string]any{"search": name, "limit": 100}))
			return strings.Contains(coreRaw(ports), "8080")
		})

		// Pause / unpause.
		t.Must("container.lifecycle", map[string]any{"action": "pause", "containerId": id})
		coreWaitState(t, id, "paused")
		// The status filter (Arcane v3.2.0): paused matches, running does not.
		if FindItem(Items(t.Must("container.list", map[string]any{"label": "arcane-mcp-e2e=" + runID, "status": "paused", "limit": 100})), "names", name) == nil {
			t.Fatalf("container.list status=paused misses %s", name)
		}
		if FindItem(Items(t.Must("container.list", map[string]any{"label": "arcane-mcp-e2e=" + runID, "status": "running", "limit": 100})), "names", name) != nil {
			t.Fatalf("container.list status=running shows the paused %s", name)
		}
		t.Must("container.lifecycle", map[string]any{"action": "unpause", "containerId": id})
		coreWaitState(t, id, "running")

		// Logs as a download (text inline).
		t.Eventually(30*time.Second, "the log download to contain the first line", func() bool {
			dl := t.Must("container.logs_download", map[string]any{"containerId": id})
			return strings.Contains(Str(dl, "content"), "ready-"+name)
		})

		// Live stats of every container: ours is among them.
		all := t.Must("container.stats_all", map[string]any{"seconds": 20})
		if _, ok := swarmMap(all, "sample.samples")[id]; !ok {
			t.Fatalf("container.stats_all has no sample for %s: %s", id, coreJSON(all))
		}

		// Compose generation from the running container.
		coreGenerateCompose(t, id, name)

		// Commit to a new image.
		repo := t.Name("commit")
		t.Cleanup("image.delete", map[string]any{"imageId": repo + ":v1", "force": true})
		committed := t.Must("container.commit", map[string]any{
			"containerId": id, "repository": repo, "tag": "v1",
			"comment": "arcane-mcp e2e", "author": "arcane-mcp", "changes": []any{"ENV COMMITTED=" + runID},
		})
		img := t.Must("image.get", map[string]any{"imageId": repo + ":v1"})
		if !strings.Contains(coreRaw(img), "COMMITTED="+runID) {
			t.Fatalf("committed image lacks the ENV change (commit returned %s): %s", coreJSON(committed), coreJSON(img))
		}

		// Auto-update exclusion lives in the autoUpdateExcludedContainers setting.
		t.Must("container.set_auto_update", map[string]any{"containerId": id, "enabled": false})
		t.T.Cleanup(func() { coreDropAutoUpdateExclusion(t, name) })
		if v, _ := coreSetting(t, "autoUpdateExcludedContainers"); !strings.Contains(v, name) {
			t.Fatalf("autoUpdateExcludedContainers = %q after disabling auto-update of %s", v, name)
		}
		t.Must("container.set_auto_update", map[string]any{"containerId": id, "enabled": true})
		if v, _ := coreSetting(t, "autoUpdateExcludedContainers"); strings.Contains(v, name) {
			t.Fatalf("autoUpdateExcludedContainers = %q after re-enabling auto-update of %s", v, name)
		}

		coreContainerEditRedeployKill(t, id, name)
	})
}

// coreContainerEditRedeployKill edits the helper container (it is
// recreated), redeploys it under the same name, and kills it.
func coreContainerEditRedeployKill(t *T, id, name string) {
	// Edit: read the editable config, add a label, recreate.
	cfg := t.Must("container.edit_config", map[string]any{"containerId": id})
	if !strings.Contains(coreRaw(cfg), "busybox") {
		t.Fatalf("container.edit_config = %s", coreJSON(cfg))
	}
	t.Cleanup("container.delete", map[string]any{"containerId": name, "force": true})
	t.MustFail("container.edit", map[string]any{"containerId": id, "labels": map[string]any{"x": "y"}}, false)
	edited := t.MustConfirm("container.edit", map[string]any{
		"containerId": id,
		"labels":      map[string]any{"arcane-mcp-e2e": runID, "edited": "yes"},
	})
	editedID := Str(edited, "id")
	if editedID == "" {
		editedID = name
	}
	got := t.Must("container.get", map[string]any{"containerId": editedID})
	if !strings.Contains(coreRaw(got), `"edited":"yes"`) {
		t.Fatalf("container.edit did not apply the label: %s", coreJSON(got))
	}

	// Redeploy recreates it under the same name.
	redeployed := t.MustConfirm("container.redeploy", map[string]any{"containerId": editedID})
	newID := Str(redeployed, "id")
	if newID == "" {
		newID = name
	}
	coreWaitState(t, newID, "running")
	again := t.Must("container.get", map[string]any{"containerId": name})
	if !strings.Contains(Str(again, "name"), name) {
		t.Fatalf("container.get after redeploy = %s", coreJSON(again))
	}

	// Kill: immediate stop.
	t.MustConfirm("container.lifecycle", map[string]any{"action": "kill", "containerId": name})
	coreWaitState(t, name, "exited")
}

// coreDropAutoUpdateExclusion removes name from autoUpdateExcludedContainers
// if a failed scenario left it there (the container itself may be gone, so
// container.set_auto_update cannot be used).
func coreDropAutoUpdateExclusion(t *T, name string) {
	res, err := t.caller.Call(context.Background(), "settings.environment_get", nil, false)
	if err != nil || res.IsError {
		return
	}
	for _, it := range SettingsItems(res.Data) {
		if Str(it, "key") != "autoUpdateExcludedContainers" || !strings.Contains(Str(it, "value"), name) {
			continue
		}
		var keep []string
		for n := range strings.SplitSeq(Str(it, "value"), ",") {
			if n = strings.TrimSpace(n); n != "" && n != name {
				keep = append(keep, n)
			}
		}
		_, _ = t.caller.Call(context.Background(), "settings.environment_update",
			settingUpdate("autoUpdateExcludedContainers", strings.Join(keep, ",")), false)
	}
}
