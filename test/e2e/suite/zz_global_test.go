// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"maps"
	"slices"
	"strings"
	"testing"
	"time"
)

// The scenarios in this file act on the whole Docker daemon the estate's
// environments share (stop every container, prune every unused resource),
// so they live in one place, run after every other file (zz_ sorts last),
// and are the only callers of these actions.

func globalRunning(t *T, id string) bool {
	t.Helper()
	got := t.Must("container.get", map[string]any{"containerId": id})
	return Str(got, "state.running") == "true" || Str(got, "state.status") == "running" || Str(got, "status") == "running"
}

func globalContainer(t *T, label string) string {
	t.Helper()
	pullTestImage(t)
	created := t.Must("container.create", map[string]any{
		"name":   t.Name(label),
		"image":  testImage,
		"cmd":    []any{"sh", "-c", "trap 'exit 0' TERM; while true; do sleep 1; done"},
		"labels": map[string]any{"arcane-mcp-e2e": runID},
	})
	id := Str(created, "id")
	t.Cleanup("container.delete", map[string]any{"containerId": id, "force": true})
	t.Must("container.lifecycle", map[string]any{"action": "start", "containerId": id})
	return id
}

// TestZZGlobal_StartStopAll stops every container of the daemon and brings
// them back with both start variants.
func TestZZGlobal_StartStopAll(t *testing.T) {
	EachSurface(t, func(t *T) {
		id := globalContainer(t, "global-ss")

		t.MustConfirm("system.containers_lifecycle", map[string]any{"action": "stopall"})
		t.Eventually(60*time.Second, "the container to stop", func() bool { return !globalRunning(t, id) })

		t.Must("system.containers_lifecycle", map[string]any{"action": "startstopped"})
		t.Eventually(60*time.Second, "the container to start again", func() bool { return globalRunning(t, id) })

		t.MustConfirm("system.containers_lifecycle", map[string]any{"action": "stopall"})
		t.Eventually(60*time.Second, "the container to stop", func() bool { return !globalRunning(t, id) })

		t.Must("system.containers_lifecycle", map[string]any{"action": "startall"})
		t.Eventually(60*time.Second, "the container to start again", func() bool { return globalRunning(t, id) })
	})
}

// TestZZGlobal_Prune creates unused resources of each kind and prunes them,
// type by type and all at once, and checks what went and what stayed: an
// anonymous volume goes and a named one stays (volume.prune), the unused
// network goes (network.prune), an untagged image goes (image.prune
// dangling), and system.prune_all, once its activity has finished, has
// removed a stopped container, an unused network and an untagged image and
// kept a named volume (volumes mode none).
func TestZZGlobal_Prune(t *testing.T) {
	EachSurface(t, func(t *T) {
		pullTestImage(t)
		named := t.Name("prune-vol")
		t.Must("volume.create", map[string]any{"name": named, "labels": map[string]any{"arcane-mcp-e2e": runID}})
		t.Cleanup("volume.delete", map[string]any{"volumeName": named})
		anon := globalAnonymousVolume(t, "prune-anon")
		pruned := t.MustConfirm("volume.prune", nil)
		if !slices.Contains(globalStrings(pruned, "volumesDeleted"), anon) {
			t.Fatalf("volume.prune volumesDeleted = %v, want the unused anonymous volume %s", pruned["volumesDeleted"], anon)
		}
		if !sysGone(t, "volume.get", map[string]any{"volumeName": anon}) {
			t.Fatalf("the anonymous volume %s outlived volume.prune", anon)
		}
		if got := t.Must("volume.get", map[string]any{"volumeName": named}); Str(got, "name") != named {
			t.Fatalf("volume.prune removed the named volume %s: %v", named, got)
		}

		net := t.Name("prune-net")
		netID := Str(t.Must("network.create", map[string]any{"name": net, "options": map[string]any{"driver": "bridge"}}), "id")
		if netID == "" {
			t.Fatalf("network.create %s returned no id", net)
		}
		netPruned := t.MustConfirm("network.prune", nil)
		if !slices.Contains(globalStrings(netPruned, "networksDeleted"), net) {
			t.Fatalf("network.prune networksDeleted = %v, want %s", netPruned["networksDeleted"], net)
		}
		if !sysGone(t, "network.get", map[string]any{"networkId": netID}) {
			t.Fatalf("the unused network %s outlived network.prune", net)
		}

		dangling := globalDanglingImage(t, "prune-img")
		imgPruned := t.MustConfirm("image.prune", map[string]any{"dangling": true})
		if len(globalStrings(imgPruned, "imagesDeleted")) == 0 || !strings.Contains(coreJSON(imgPruned), strings.TrimPrefix(dangling, "sha256:")) {
			t.Fatalf("image.prune dangling = %s, want the untagged image %s deleted", coreJSON(imgPruned), dangling)
		}
		if !sysGone(t, "image.get", map[string]any{"imageId": dangling}) {
			t.Fatalf("the untagged image %s outlived image.prune dangling=true", dangling)
		}

		globalPruneAll(t, named)
	})
}

// globalPruneAll runs system.prune_all over a stopped container, an unused
// network and an untagged image of this surface, follows its activity and
// checks that the three went and the named volume kept stayed.
func globalPruneAll(t *T, kept string) {
	t.Helper()
	stopped := Str(t.Must("container.create", map[string]any{
		"name": t.Name("prune-all-ctr"), "image": testImage, "cmd": []any{"true"},
		"labels": map[string]any{"arcane-mcp-e2e": runID},
	}), "id")
	t.Cleanup("container.delete", map[string]any{"containerId": stopped, "force": true})
	net := t.Name("prune-all-net")
	netID := Str(t.Must("network.create", map[string]any{"name": net, "options": map[string]any{"driver": "bridge"}}), "id")
	img := globalDanglingImage(t, "prune-all-img")

	res := t.MustConfirm("system.prune_all", map[string]any{
		"containers": map[string]any{"mode": "stopped"},
		"networks":   map[string]any{"mode": "unused"},
		"images":     map[string]any{"mode": "dangling"},
		"volumes":    map[string]any{"mode": "none"},
		"buildCache": map[string]any{"mode": "unused"},
	})
	act := Str(res, "activityId")
	if act == "" {
		t.Fatalf("system.prune_all answered no activityId: %s", coreJSON(res))
	}
	if done := pv3WaitActivity(t, t.EnvID(), act, 3*time.Minute); Str(done, "activity.status") != "success" {
		t.Fatalf("system.prune_all activity %s = %s", act, coreJSON(done))
	}
	for _, gone := range []struct {
		id     string
		params map[string]any
	}{
		{"container.get", map[string]any{"containerId": stopped}},
		{"network.get", map[string]any{"networkId": netID}},
		{"image.get", map[string]any{"imageId": img}},
	} {
		if !sysGone(t, gone.id, gone.params) {
			t.Fatalf("system.prune_all left %s(%v)", gone.id, gone.params)
		}
	}
	if got := t.Must("volume.get", map[string]any{"volumeName": kept}); Str(got, "name") != kept {
		t.Fatalf("system.prune_all with volumes mode none removed %s: %v", kept, got)
	}
}

// globalAnonymousVolume leaves an unused anonymous volume behind: a
// container with an anonymous mount is created and deleted without its
// volumes. It returns the volume's generated name.
func globalAnonymousVolume(t *T, label string) string {
	t.Helper()
	ctr := Str(t.Must("container.create", map[string]any{
		"name": t.Name(label), "image": testImage, "cmd": []any{"true"},
		"labels":     map[string]any{"arcane-mcp-e2e": runID},
		"hostConfig": map[string]any{"mounts": []any{map[string]any{"type": "volume", "source": "", "target": "/data"}}},
	}), "id")
	t.Cleanup("container.delete", map[string]any{"containerId": ctr, "force": true, "volumes": true})
	mounts, _ := t.Must("container.get", map[string]any{"containerId": ctr})["mounts"].([]any)
	var name string
	if len(mounts) == 1 {
		m, _ := mounts[0].(map[string]any)
		name = Str(m, "name")
	}
	if name == "" {
		t.Fatalf("container %s has no anonymous volume: %v", ctr, mounts)
	}
	t.MustConfirm("container.delete", map[string]any{"containerId": ctr, "force": true})
	if got := t.Must("volume.get", map[string]any{"volumeName": name}); Str(got, "name") != name {
		t.Fatalf("the anonymous volume %s went with its container: %v", name, got)
	}
	t.Cleanup("volume.delete", map[string]any{"volumeName": name, "force": true})
	return name
}

// globalDanglingImage commits a stopped container of this surface without
// a repository, which leaves an untagged image no container uses, and
// returns its ID.
func globalDanglingImage(t *T, label string) string {
	t.Helper()
	ctr := Str(t.Must("container.create", map[string]any{
		"name": t.Name(label), "image": testImage, "cmd": []any{"true"},
		"labels": map[string]any{"arcane-mcp-e2e": runID},
	}), "id")
	img := Str(t.Must("container.commit", map[string]any{"containerId": ctr, "noPause": true, "comment": "arcane-mcp e2e " + label}), "id")
	t.MustConfirm("container.delete", map[string]any{"containerId": ctr, "force": true})
	if img == "" {
		t.Fatalf("container.commit of %s returned no image id", ctr)
	}
	t.Cleanup("image.delete", map[string]any{"imageId": img, "force": true})
	if got := t.Must("image.get", map[string]any{"imageId": img}); !strings.Contains(coreJSON(got), strings.TrimPrefix(img, "sha256:")) {
		t.Fatalf("image.get of the committed image %s = %s", img, coreJSON(got))
	}
	return img
}

// globalStrings reads a list of strings from data[key].
func globalStrings(data map[string]any, key string) []string {
	raw, _ := data[key].([]any)
	out := make([]string, 0, len(raw))
	for _, r := range raw {
		if s, ok := r.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// TestZZGlobal_UpdaterDryRun runs the updater over the environment without
// applying anything.
func TestZZGlobal_UpdaterDryRun(t *testing.T) {
	EachSurface(t, func(t *T) {
		globalContainer(t, "global-upd")
		// A dry run applies nothing, so it needs no confirm; a real run
		// does (refused here, never sent).
		t.Must("updater.run", map[string]any{"dryRun": true})
		// The refusal carries the confirmation note (opted-out containers
		// are updated too) unless automatic=true.
		const optOutNote = "kept out of automatic updates"
		if msg := t.MustFail("updater.run", map[string]any{"dryRun": false}, false); !strings.Contains(msg, "destructive when dryRun is false") || !strings.Contains(msg, optOutNote) {
			t.Fatalf("updater.run without confirm = %q", msg)
		}
		if msg := t.MustFail("updater.run", map[string]any{"automatic": true}, false); !strings.Contains(msg, "destructive when dryRun is false") || strings.Contains(msg, optOutNote) {
			t.Fatalf("updater.run automatic=true without confirm = %q", msg)
		}
		t.Must("updater.status", nil)
		t.Must("updater.history", nil)
		globalUpdaterOptOut(t)
	})
}

// globalUpdaterOptOut pins Arcane v2.17.1's manual-run rule (#4564) with
// scoped dry runs, which change nothing and need no confirm: a container
// that opted out with the updater label is skipped for that reason only
// when updater.run says automatic=true; a manual run (automatic absent)
// treats it like any other container and resolves the image it would pull.
func globalUpdaterOptOut(t *T) {
	t.Helper()
	created := t.Must("container.create", map[string]any{
		"name":  t.Name("global-optout"),
		"image": testImage,
		"cmd":   []any{"sh", "-c", "trap 'exit 0' TERM; while true; do sleep 1; done"},
		"labels": map[string]any{
			"arcane-mcp-e2e":                  runID,
			"com.getarcaneapp.arcane.updater": "false",
		},
	})
	id := Str(created, "id")
	t.Cleanup("container.delete", map[string]any{"containerId": id, "force": true})
	scoped := func(extra map[string]any) map[string]any {
		p := map[string]any{"dryRun": true, "type": "container", "resourceIds": []any{id}}
		maps.Copy(p, extra)
		return p
	}

	res := t.Must("updater.run", scoped(map[string]any{"automatic": true}))
	items := Items(res)
	if len(items) != 1 || Str(items[0], "status") != "skipped" || !strings.Contains(Str(items[0], "error"), "disabled by label") {
		t.Fatalf("updater.run automatic=true on an opted-out container = %v", res)
	}
	res = t.Must("updater.run", scoped(nil))
	items = Items(res)
	if len(items) != 1 || Str(items[0], "error") != "" || Str(items[0], "newImages") == "" {
		t.Fatalf("manual updater.run on an opted-out container did not plan its update = %v", res)
	}
	if got := t.Must("container.get", map[string]any{"containerId": id}); Str(got, "id") != id {
		t.Fatalf("a dry run replaced the container: %v", got)
	}
}
