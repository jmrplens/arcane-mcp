// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/internal/surfacecall"
)

// The updater scenarios that act on a whole daemon: the deployments of
// patched images (Arcane v3.4.0), which only the auto-patch job proposes and
// which need the containerd image store, the updates a vulnerability gate
// blocks, an unscoped updater.run, and the pruneAfterUpdating setting. They
// run on the throwaway daemon and agent of TestCore_ImagePatch
// (corePatchNode), whose environment is theirs alone, so its settings, its
// jobs and its updates touch nothing another scenario uses.

// Images of the node, all from Google's mirror of Docker Hub's official
// images. updNodeSource is the image the auto-patch job patches, and
// updNodeGated the same image under another tag of the same registry, which
// the gate refuses for its critical finding (vulnPreferredCVE).
const (
	updNodeAlpine  = corePatchMirror + coreVulnRepo
	updNodeBusybox = corePatchMirror + "busybox"
	updNodeSource  = updNodeAlpine + ":" + coreVulnTag
	updNodeGated   = updNodeAlpine + ":3.10.9"
	// updNodeBase is the content the stale tags point at, and the two others
	// are tags of other busybox releases, pointed at it or at Alpine so that
	// the registry has an update for them.
	updNodeBase   = "1.36.0"
	updNodeStale  = "1.36.1"
	updNodeBroken = "1.35.0"
	// updNodeOld is the content updNodePrune updates from: no container
	// keeps it once the update is done.
	updNodeOld = "1.37"
)

// updIdle keeps a container running and stops it at once on SIGTERM.
var updIdle = []any{"sh", "-c", "trap 'exit 0' TERM; while true; do sleep 1; done"}

// updNode is the environment the scenarios share.
type updNode struct {
	env string
	// source and patched are the image IDs of updNodeSource and of its
	// patched tag.
	source, patched string
}

// updNodeWorkload names a workload of surface on the node.
func updNodeWorkload(surface, label string) string {
	return fmt.Sprintf("mcpe2e-updater-%s-%s-%s", runID, surface[:3], label)
}

// params returns extra with the node's environmentId.
func (n *updNode) params(extra map[string]any) map[string]any {
	p := map[string]any{"environmentId": n.env}
	maps.Copy(p, extra)
	return p
}

// set changes settings of the node's environment.
func (n *updNode) set(t *T, values map[string]any) {
	t.Helper()
	t.Must("settings.environment_update", n.params(map[string]any{"body": values}))
}

// tag points repo:tag at the local image source.
func (n *updNode) tag(t *T, source, repo, tag string) {
	t.Helper()
	t.Must("image.tag", n.params(map[string]any{"name": source, "repository": repo, "tag": tag}))
}

// run creates and starts a container of image and returns its ID.
func (n *updNode) run(t *T, name, image string, cmd []any) string {
	t.Helper()
	created := t.Must("container.create", n.params(map[string]any{
		"name": name, "image": image, "cmd": cmd, "labels": map[string]any{"arcane-mcp-e2e": runID},
	}))
	id := Str(created, "id")
	if id == "" {
		t.Fatalf("container.create %s on the node = %s", name, coreJSON(created))
	}
	return id
}

// containers lists the node's containers whose name starts with prefix.
func (n *updNode) containers(t *T, prefix string) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, c := range Items(t.Must("container.list", n.params(map[string]any{"limit": 100}))) {
		names, _ := c["names"].([]any)
		for _, x := range names {
			if s, _ := x.(string); strings.HasPrefix(strings.TrimPrefix(s, "/"), prefix) {
				out = append(out, c)
				break
			}
		}
	}
	return out
}

// job runs the job id on the node to its end.
func (n *updNode) job(t *T, id string, confirm bool) map[string]any {
	t.Helper()
	p := n.params(map[string]any{"jobId": id, "action": "run"})
	var acc map[string]any
	if confirm {
		acc = t.MustConfirm("job.run", p)
	} else {
		acc = t.Must("job.run", p)
	}
	var run map[string]any
	t.Eventually(8*time.Minute, "the "+id+" run on the node to finish", func() bool {
		run = t.Must("job.get_run", n.params(map[string]any{"jobId": id, "runId": Str(acc, "runId")}))
		return slices.Contains([]string{"succeeded", "partial", "skipped", "failed", "canceled"}, Str(run, "status"))
	})
	return run
}

// row returns the deployment of workload in updater.patch_list, or nil.
func (n *updNode) row(t *T, workload string) map[string]any {
	t.Helper()
	return FindItem(Items(t.Must("updater.patch_list", n.params(nil))), "workload", workload)
}

// updExcused reports (off CI only) that text names a host outside the
// estate, as corePatchOnce excuses a patch that could not reach one.
func updExcused(t *testing.T, what, text string) bool {
	t.Helper()
	if os.Getenv("GITHUB_ACTIONS") == "true" || !corePatchNetErr.MatchString(text) {
		return false
	}
	fmt.Fprintf(os.Stderr, "e2e: %s: excused, %s could not reach a host outside the estate: %s\n", t.Name(), what, text)
	return true
}

// TestUpdater_Node covers, on a daemon and an agent of its own, what the
// updater does to a whole environment: the updates that failed or that the
// vulnerability gate blocked in updater.overview, the image pruneAfterUpdating
// removes after an update, and the deployments of patched images, from the
// auto-patch job that proposes them to approve, reject and roll back. It
// also stores an unpublished tools image version there, where no other
// scenario uses that image.
func TestUpdater_Node(t *testing.T) {
	envID := corePatchNode(t)
	if envID == "" {
		return
	}
	st := newT(t, "dynamic", Options{Env: Local})
	n := &updNode{env: envID}
	for _, ref := range [][2]string{{updNodeAlpine, coreVulnTag}, {updNodeBusybox, updNodeBase}} {
		if !pv3Pull(t, st, envID, ref[0], ref[1], false) {
			return
		}
	}
	n.source = Str(st.Must("image.get", n.params(map[string]any{"imageId": updNodeSource})), "id")
	// The scanner's containers reach the daemon at the agent's DOCKER_HOST
	// only from the daemon's own network, as on the estate.
	n.set(st, map[string]any{"trivyNetwork": "host", "pollingEnabled": "false"})
	if !updNodeScan(t, st, n) {
		return
	}
	updNodeBatch(st, n)
	if !updNodePropose(t, st, n) {
		return
	}
	EachSurface(t, func(t *T) {
		updNodeOverview(t, n)
		updNodePrune(t, n)
		updNodeRefusals(t, n)
		updNodeReject(t, n)
		updNodeStandalone(t, n)
		updNodeCompose(t, n)
		updNodeSettled(t, n)
		updNodeToolsVersion(t, n)
	})
}

// updNodeScan scans the source image, whose report the auto-patch job reads.
// It returns false when the scan could not reach the scanner's hosts.
func updNodeScan(t *testing.T, st *T, n *updNode) bool {
	t.Helper()
	for attempt := 1; ; attempt++ {
		st.Must("vulnerability.image_scan", n.params(map[string]any{"imageId": n.source}))
		var result map[string]any
		st.Eventually(5*time.Minute, "the scan of "+updNodeSource+" on the node", func() bool {
			result = st.Must("vulnerability.image_scan_result", n.params(map[string]any{"imageId": n.source}))
			s := Str(result, "status")
			return s == "completed" || s == "failed"
		})
		if Str(result, "status") == "completed" {
			return true
		}
		// The node's daemon is new, so this scan pulls the scanner's image.
		if vulnRescan(st, attempt, Str(result, "error")) {
			continue
		}
		if updExcused(t, "the scan", coreJSON(result)) {
			return false
		}
		t.Fatalf("the scan of %s on the node failed: %s", updNodeSource, coreJSON(result))
	}
}

// updNodeBatch runs updater.run over the node once, with the vulnerability
// gate on, for three containers whose tag has an update in the registry:
// one that is updated, one whose command the new image lacks, so that its
// update fails, and one whose new image the gate refuses.
func updNodeBatch(st *T, n *updNode) {
	st.Helper()
	base := updNodeBusybox + ":" + updNodeBase
	n.tag(st, base, updNodeBusybox, updNodeStale)
	n.tag(st, base, updNodeAlpine, "3.10.9")
	// Alpine's content under a busybox tag: its dynamic loader runs the
	// container now and does not exist in the image the tag really names.
	n.tag(st, updNodeSource, updNodeBusybox, updNodeBroken)
	n.run(st, updNodeBatchName("ok"), updNodeBusybox+":"+updNodeStale, updIdle)
	n.run(st, updNodeBatchName("broken"), updNodeBusybox+":"+updNodeBroken, []any{"/lib/ld-musl-x86_64.so.1", "/bin/busybox", "sleep", "3600"})
	n.run(st, updNodeBatchName("gated"), updNodeGated, updIdle)

	n.set(st, map[string]any{"vulnerabilityUpdateGateEnabled": "true"})
	refs := []string{updNodeBusybox + ":" + updNodeStale, updNodeBusybox + ":" + updNodeBroken, updNodeGated}
	checks := st.Must("image_update.check_images", n.params(map[string]any{"action": "batch", "imageRefs": refs}))
	for _, ref := range refs {
		if got := imageUpdateResult(st, checks, ref); Str(got, "hasUpdate") != "true" {
			st.Fatalf("image_update.check_images %s on the node = %s", ref, coreJSON(got))
		}
	}
	res := st.MustConfirm("updater.run", n.params(nil))
	st.Logf("updater.run on the node = %s", coreJSON(res))
	want := map[string]string{"ok": "updated", "broken": "failed", "gated": "blocked"}
	for label, status := range want {
		var item map[string]any
		for _, it := range platformList(res, "items") {
			if Str(it, "resourceName") == updNodeBatchName(label) {
				item = it
			}
		}
		if Str(item, "status") != status {
			st.Fatalf("updater.run: %s is %q, want %s: %s", label, Str(item, "status"), status, coreJSON(res))
		}
	}
	// The run counts the blocked update as failed too, unlike the overview.
	if platformNum(res, "updated") != 1 || platformNum(res, "failed") != 2 {
		st.Fatalf("updater.run counts updated %v and failed %v, want 1 and 2", platformNum(res, "updated"), platformNum(res, "failed"))
	}
	n.set(st, map[string]any{"vulnerabilityUpdateGateEnabled": "false"})
}

// updNodeBatchName names a container of updNodeBatch.
func updNodeBatchName(label string) string { return "mcpe2e-updater-" + runID + "-batch-" + label }

// updNodePropose runs the workloads of every surface on the source image and
// then the auto-patch job, which patches that image, verifies the result
// with a scan and, with imageAutoPatchApproval on, leaves one pending
// deployment per workload. It returns false when the run could not reach the
// hosts a patch needs.
func updNodePropose(t *testing.T, st *T, n *updNode) bool {
	t.Helper()
	for _, surface := range surfacecall.Surfaces {
		n.run(st, updNodeWorkload(surface, "rej"), updNodeSource, updIdle)
		n.run(st, updNodeWorkload(surface, "one"), updNodeSource, updIdle)
		n.compose(st, updNodeWorkload(surface, "web"))
	}
	n.set(st, map[string]any{
		"imageAutoPatchEnabled": "true", "imageAutoPatchDeploy": "true", "imageAutoPatchApproval": "true",
		"imageAutoPatchSources": updNodeSource,
	})
	run := n.job(st, "auto-patch", true)
	st.Logf("auto-patch on the node = %s", coreJSON(run))
	patches := Items(st.Must("image.patches", n.params(map[string]any{"limit": 100})))
	if Str(run, "status") != "succeeded" || len(patches) != 1 || Str(patches[0], "status") != "completed" {
		if updExcused(t, "the auto-patch job", coreJSON(run)+coreJSON(patches)) {
			return false
		}
		t.Fatalf("the auto-patch run on the node = %s, patches %s", coreJSON(run), coreJSON(patches))
	}
	n.patched = Str(patches[0], "patchedImageId")
	if n.patched == "" || n.patched == n.source {
		t.Fatalf("the patch of %s has patchedImageId %q (source %s)", updNodeSource, n.patched, n.source)
	}
	return true
}

// compose creates and deploys a project of one service, web, with two
// replicas of the source image.
func (n *updNode) compose(t *T, name string) {
	t.Helper()
	compose := "services:\n  web:\n    image: " + updNodeSource + "\n    deploy:\n      replicas: 2\n" +
		"    command: [\"sh\", \"-c\", \"trap 'exit 0' TERM; while true; do sleep 1; done\"]\n" +
		"    labels:\n      arcane-mcp-e2e: \"" + runID + "\"\n"
	created := t.Must("project.create", n.params(map[string]any{
		"project":  projJSON(t, map[string]any{"name": name, "composeContent": compose}),
		"manifest": projJSON(t, map[string]any{"fileChanges": []any{}}),
	}))
	t.Must("project.deploy", n.params(map[string]any{"action": "up", "projectId": Str(created, "id"), "pullPolicy": "never"}))
}

// updNodeOverview reads what updNodeBatch left: one update applied, one
// failed with its reason and one blocked, in the totals, the trend and the
// lists.
func updNodeOverview(t *T, n *updNode) {
	t.Helper()
	ov := t.Must("updater.overview", n.params(map[string]any{"days": 2}))
	t.Logf("updater.overview on the node = %s", coreJSON(ov))
	totals := swarmMap(ov, "totals")
	var blocked, failed float64
	for _, p := range platformList(ov, "trend") {
		blocked += platformNum(p, "blocked")
		failed += platformNum(p, "failed")
	}
	if platformNum(totals, "updated") < 1 || platformNum(totals, "failed") != 1 || platformNum(totals, "blocked") != 1 || failed != 1 || blocked != 1 {
		t.Fatalf("updater.overview on the node: totals %s, trend failed %v blocked %v", coreJSON(totals), failed, blocked)
	}
	failures := platformList(ov, "failures")
	if len(failures) != 1 || Str(failures[0], "name") != updNodeBatchName("broken") || Str(failures[0], "error") == "" || Str(failures[0], "failedAt") == "" {
		t.Fatalf("updater.overview failures = %s", coreJSON(failures))
	}
	hist := Items(t.Must("updater.history", n.params(map[string]any{"limit": 100})))
	gated := FindItem(hist, "resourceName", updNodeBatchName("gated"))
	if Str(gated, "status") != "blocked" || !strings.Contains(Str(gated, "error"), "critical") {
		t.Fatalf("updater.history of the blocked update = %s", coreJSON(gated))
	}
}

// updNodePrune replaces the image of a running container, first with
// pruneAfterUpdating off, which leaves the old image, and then with it on,
// which removes it after an update, a redeploy and an edit to another image
// (the old one still holds its tag then). An update of one container is also
// in the stored history (since Arcane v3.3.0).
func updNodePrune(t *T, n *updNode) {
	t.Helper()
	for _, c := range []struct {
		on, action string
		params     map[string]any
	}{
		{"false", "updater.container_update", nil},
		{"true", "updater.container_update", nil},
		{"true", "container.redeploy", nil},
		{"true", "container.edit", map[string]any{"image": updNodeBusybox + ":" + updNodeBase}},
	} {
		n.set(t, map[string]any{"pruneAfterUpdating": c.on})
		mustPull(t, n.params(map[string]any{"imageName": updNodeBusybox, "tag": updNodeOld}))
		old := Str(t.Must("image.get", n.params(map[string]any{"imageId": updNodeBusybox + ":" + updNodeOld})), "id")
		n.tag(t, updNodeBusybox+":"+updNodeOld, updNodeBusybox, updNodeStale)
		t.MustConfirm("image.delete", n.params(map[string]any{"imageId": updNodeBusybox + ":" + updNodeOld}))
		name := updNodeWorkload(t.Surface, "prune")
		id := n.run(t, name, updNodeBusybox+":"+updNodeStale, updIdle)
		p := n.params(c.params)
		p["containerId"] = id
		res := t.MustConfirm(c.action, p)
		if c.action == "updater.container_update" {
			if platformNum(res, "updated") != 1 {
				t.Fatalf("%s with pruneAfterUpdating=%s = %s", c.action, c.on, coreJSON(res))
			}
			rec := FindItem(Items(t.Must("updater.history", n.params(map[string]any{"limit": 1}))), "resourceName", name)
			if Str(rec, "status") != "updated" || Str(rec, "resourceId") != id {
				t.Fatalf("updater.history after %s of %s (%s) = %s", c.action, name, id, coreJSON(rec))
			}
		}
		// Only a 404 says the image is gone: another error says nothing of it.
		got := t.Attempt("image.get", n.params(map[string]any{"imageId": old}), false)
		gone := got.IsError && statusOf(got.Text) == 404
		if got.IsError != gone || gone != (c.on == "true") {
			t.Fatalf("after %s with pruneAfterUpdating=%s the old image %s is gone: %v (%s)", c.action, c.on, old, gone, got.Text)
		}
		t.MustConfirm("container.delete", n.params(map[string]any{"containerId": name, "force": true}))
	}
	n.set(t, map[string]any{"pruneAfterUpdating": "false"})
}

// updNodeRefusals checks the confirmation of approve and rollback, an
// unknown deployment, and an approve of a workload that does not run, which
// leaves its row pending.
func updNodeRefusals(t *T, n *updNode) {
	t.Helper()
	one := updNodeWorkload(t.Surface, "one")
	row := n.row(t, one)
	if Str(row, "status") != "pending" || Str(row, "previousRef") != updNodeSource || Str(row, "previousImageId") != n.source ||
		Str(row, "patchedImageId") != n.patched || Str(row, "rollbackRef") != "" || Str(row, "patchedRef") == "" {
		t.Fatalf("updater.patch_list row of %s = %s", one, coreJSON(row))
	}
	for _, action := range []string{"approve", "rollback"} {
		msg := t.MustFail("updater.patch_decide", n.params(map[string]any{"deploymentId": Str(row, "id"), "action": action}), false)
		if !strings.Contains(msg, "destructive when") || !strings.Contains(msg, "recreated on another image") {
			t.Fatalf("updater.patch_decide %s without confirm = %q", action, msg)
		}
	}
	decide := func(id, action string, status int, want string) {
		t.Helper()
		msg := t.MustFail("updater.patch_decide", n.params(map[string]any{"deploymentId": id, "action": action}), action != "reject")
		if statusOf(msg) != status || !strings.Contains(msg, want) {
			t.Fatalf("updater.patch_decide %s of %s = %q, want %d %q", action, id, msg, status, want)
		}
	}
	decide(platformUUID(t.Name("no-patch")), "approve", 404, "no longer exists")
	decide(Str(row, "id"), "rollback", 409, "no longer applies")
	t.Must("container.lifecycle", n.params(map[string]any{"containerId": one, "action": "stop"}))
	decide(Str(row, "id"), "approve", 409, "not running")
	t.Must("container.lifecycle", n.params(map[string]any{"containerId": one, "action": "start"}))
	if got := n.row(t, one); Str(got, "status") != "pending" {
		t.Fatalf("a refused approve changed the row: %s", coreJSON(got))
	}
}

// updNodeReject rejects a pending deployment, which needs no confirmation,
// changes no container and cannot be taken back.
func updNodeReject(t *T, n *updNode) {
	t.Helper()
	name := updNodeWorkload(t.Surface, "rej")
	before := n.containers(t, name)
	id := Str(n.row(t, name), "id")
	t.Must("updater.patch_decide", n.params(map[string]any{"deploymentId": id, "action": "reject"}))
	if row := n.row(t, name); Str(row, "id") != id || Str(row, "status") != "rejected" {
		t.Fatalf("the rejected deployment = %s", coreJSON(row))
	}
	if after := n.containers(t, name); len(before) != 1 || len(after) != 1 || Str(after[0], "id") != Str(before[0], "id") {
		t.Fatalf("reject changed the container: %s, before %s", coreJSON(after), coreJSON(before))
	}
	if msg := t.MustFail("updater.patch_decide", n.params(map[string]any{"deploymentId": id, "action": "approve"}), true); statusOf(msg) != 409 {
		t.Fatalf("approve of a rejected deployment = %q", msg)
	}
}

// updNodeStandalone approves the deployment of a standalone container and
// rolls it back.
func updNodeStandalone(t *T, n *updNode) {
	t.Helper()
	updNodeApproveRollback(t, n, updNodeWorkload(t.Surface, "one"), updNodeWorkload(t.Surface, "one"), 1)
}

// updNodeCompose does the same for a compose service, whose two replicas are
// one deployment.
func updNodeCompose(t *T, n *updNode) {
	t.Helper()
	project := updNodeWorkload(t.Surface, "web")
	updNodeApproveRollback(t, n, project+"/web", project, 2)
}

// updNodeApproveRollback approves the pending deployment of workload, whose
// count containers have names starting with prefix, checks that each runs
// the patched image under a new ID, and rolls back to the previous image.
func updNodeApproveRollback(t *T, n *updNode, workload, prefix string, count int) {
	t.Helper()
	id := Str(n.row(t, workload), "id")
	ids := func(want string) map[string]bool {
		t.Helper()
		list := n.containers(t, prefix)
		out := map[string]bool{}
		for _, c := range list {
			out[Str(c, "id")] = true
			if Str(c, "imageId") != want || Str(c, "state") != "running" {
				t.Fatalf("%s runs %s (%s), want image %s: %s", workload, Str(c, "imageId"), Str(c, "state"), want, coreJSON(list))
			}
		}
		if len(out) != count {
			t.Fatalf("%s has %d containers, want %d: %s", workload, len(out), count, coreJSON(list))
		}
		return out
	}
	before := ids(n.source)
	t.MustConfirm("updater.patch_decide", n.params(map[string]any{"deploymentId": id, "action": "approve"}))
	row := n.row(t, workload)
	if Str(row, "id") != id || Str(row, "status") != "deployed" || !strings.Contains(Str(row, "rollbackRef"), ":arcane-rollback-"+strings.TrimPrefix(n.source, "sha256:")) {
		t.Fatalf("the approved deployment = %s", coreJSON(row))
	}
	deployed := ids(n.patched)
	for c := range deployed {
		if before[c] {
			t.Fatalf("approve kept the container %s of %s", c, workload)
		}
	}
	t.MustConfirm("updater.patch_decide", n.params(map[string]any{"deploymentId": id, "action": "rollback"}))
	if row = n.row(t, workload); Str(row, "id") != id || Str(row, "status") != "rolled_back" || Str(row, "error") != "" {
		t.Fatalf("the rolled back deployment = %s", coreJSON(row))
	}
	for c := range ids(n.source) {
		if deployed[c] {
			t.Fatalf("rollback kept the container %s of %s", c, workload)
		}
	}
	t.Logf("after the rollback of %s: %s, containers %s", workload, coreJSON(row), coreJSON(n.containers(t, prefix)))
	// Neither step is an update to Arcane: nothing of it is in the records
	// updater.history lists and updater.overview counts.
	for _, r := range Items(t.Must("updater.history", n.params(map[string]any{"limit": 100}))) {
		if strings.HasPrefix(strings.TrimPrefix(Str(r, "resourceName"), "/"), prefix) {
			t.Fatalf("updater.history records the patch deployment of %s: %s", workload, coreJSON(r))
		}
	}
}

// updNodeToolsVersion stores a version of Arcane's tools image that nobody
// published: the setting checks only how a version is written, which is why
// registry.tools_versions says to take one it lists. Nothing on the node
// runs that image before the default is back.
func updNodeToolsVersion(t *T, n *updNode) {
	t.Helper()
	const unpublished = "99.0.0"
	stored := func() string {
		t.Helper()
		return Str(FindItem(SettingsItems(t.Must("settings.environment_get", n.params(nil))), "key", "toolsImageVersion"), "value")
	}
	if got := stored(); got != "latest" {
		t.Fatalf("toolsImageVersion of a new environment = %q, want latest", got)
	}
	n.set(t, map[string]any{"toolsImageVersion": unpublished})
	got := stored()
	n.set(t, map[string]any{"toolsImageVersion": "latest"})
	if got != unpublished {
		t.Fatalf("toolsImageVersion after setting %s = %q", unpublished, got)
	}
}

// updNodeSettled runs the auto-patch job again: it has nothing new to patch,
// and proposes no decided patch a second time.
func updNodeSettled(t *T, n *updNode) {
	t.Helper()
	if msg := t.MustFail("job.run", n.params(map[string]any{"jobId": "auto-patch", "action": "run"}), false); !strings.Contains(msg, "destructive when") || !strings.Contains(msg, "updater.patch_list") {
		t.Fatalf("job.run auto-patch without confirm = %q", msg)
	}
	before := map[string]string{}
	for _, r := range Items(t.Must("updater.patch_list", n.params(nil))) {
		before[Str(r, "id")] = Str(r, "status")
	}
	run := n.job(t, "auto-patch", true)
	if Str(run, "status") != "succeeded" || !strings.Contains(Str(run, "outcome.message"), "0 patched") {
		t.Fatalf("the second auto-patch run = %s", coreJSON(run))
	}
	after := Items(t.Must("updater.patch_list", n.params(nil)))
	if len(after) != len(before) {
		t.Fatalf("the second auto-patch run changed the deployments: %s", coreJSON(after))
	}
	for _, r := range after {
		if before[Str(r, "id")] != Str(r, "status") {
			t.Fatalf("the second auto-patch run changed %s, it was %q", coreJSON(r), before[Str(r, "id")])
		}
	}
}
