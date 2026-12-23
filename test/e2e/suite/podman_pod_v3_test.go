// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"
)

// Scenarios of the podman_pod domain on Arcane v3.2.1 (list, get, create,
// lifecycle, delete, prune, stats, top). They run on the estate's Podman
// environment, which the podman and podman_quadlet scenarios share, so
// every pod is named ppPrefix+label and every assertion is about this
// surface's own pods.

// ppBusybox is the image of the pods' app container (already on the
// Podman engine: the Podman scenarios run it).
const ppBusybox = "docker.io/library/busybox:1.37"

// ppPrefix is the name prefix of this run and surface's pods,
// mcpe2e-podman_pod-<run>-<surface>-: a search for it scopes
// podman_pod.list to them.
func ppPrefix(t *T) string {
	return fmt.Sprintf("mcpe2e-podman_pod-%s-%s-", runID, t.Surface[:3])
}

// ppKubeYAML is a pod with one app container, main, running busybox's
// sleep 3600 (PID 1 in its container, so it ignores SIGTERM).
func ppKubeYAML(name string) string {
	return "apiVersion: v1\nkind: Pod\nmetadata:\n  name: " + name + "\n  labels:\n    arcane-mcp-e2e: " + runID +
		"\nspec:\n  containers:\n  - name: main\n    image: " + ppBusybox + "\n    command: [\"sleep\", \"3600\"]\n"
}

// ppDrop removes a pod (force) at the end of the scenario. The scenario
// removes most of its pods itself, so a pod already gone is not logged as
// a failed cleanup.
func ppDrop(t *T, name string) {
	params := map[string]any{"podId": name, "force": true}
	t.T.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		res, err := t.caller.Call(ctx, "podman_pod.delete", params, true)
		switch {
		case err != nil:
			t.Logf("cleanup podman_pod.delete(%s): %v", name, err)
		case !res.IsError:
			ledger.cleanup(t, "podman_pod.delete", t.Surface)
		case !strings.Contains(res.Text, "no such pod") && !strings.Contains(res.Text, "404"):
			t.Logf("cleanup podman_pod.delete(%s) failed: %s", name, res.Text)
		}
	})
}

// ppKube plays a running pod named ppPrefix+label with podman.kube_play,
// confirmed (every play asks), and returns its name and ID.
func ppKube(t *T, label string) (name, id string) {
	t.Helper()
	name = ppPrefix(t) + label
	played := t.MustConfirm("podman.kube_play", map[string]any{"yaml": ppKubeYAML(name)})
	ppDrop(t, name)
	pods := platformList(played, "pods")
	if len(pods) != 1 || Str(pods[0], "id") == "" || len(platformList(pods[0], "containerErrors")) != 0 {
		t.Fatalf("podman.kube_play %s = %v", name, played)
	}
	return name, Str(pods[0], "id")
}

// ppCreate creates a pod named ppPrefix+label with extra fields, labeled
// with the run, and returns its name and ID.
func ppCreate(t *T, label string, extra map[string]any) (name, id string) {
	t.Helper()
	name = ppPrefix(t) + label
	params := map[string]any{"name": name, "labels": map[string]any{"arcane-mcp-e2e": runID, "pp": label}}
	maps.Copy(params, extra)
	created := t.Must("podman_pod.create", params)
	ppDrop(t, name)
	id = Str(created, "id")
	if len(id) != 64 {
		t.Fatalf("podman_pod.create %s = %v, want a 64-character id", name, created)
	}
	return name, id
}

// ppGet inspects a pod (asserted).
func ppGet(t *T, pod string) map[string]any {
	t.Helper()
	return t.Must("podman_pod.get", map[string]any{"podId": pod})
}

// ppGone checks that a pod no longer exists.
func ppGone(t *T, pod, after string) {
	t.Helper()
	if msg := t.MustFail("podman_pod.get", map[string]any{"podId": pod}, false); !strings.Contains(msg, "no such pod") {
		t.Fatalf("podman_pod.get %s after %s = %q", pod, after, msg)
	}
}

// ppMember finds a pod's member container whose name ends with suffix (the
// app container of a kube pod is <pod>-main), or its infra container when
// suffix is empty.
func ppMember(t *T, got map[string]any, suffix string) map[string]any {
	t.Helper()
	for _, c := range platformList(got, "containers") {
		if (suffix == "" && c["isInfra"] == true) || (suffix != "" && c["isInfra"] != true && strings.HasSuffix(Str(c, "name"), suffix)) {
			return c
		}
	}
	t.Fatalf("pod %s has no member %q: %s", Str(got, "name"), suffix, coreJSON(got["containers"]))
	return nil
}

// ppWaitState waits until the pod's state (podman_pod.get) is want.
func ppWaitState(t *T, pod, want string) map[string]any {
	t.Helper()
	var got map[string]any
	t.Eventually(30*time.Second, "pod "+pod+" in state "+want, func() bool {
		got = ppGet(t, pod)
		return Str(got, "state") == want
	})
	return got
}

// ppLifecycle runs one lifecycle action that needs no confirm and checks
// Arcane's message.
func ppLifecycle(t *T, pod, action string, extra map[string]any) {
	t.Helper()
	params := map[string]any{"podId": pod, "action": action}
	maps.Copy(params, extra)
	if res := t.Must("podman_pod.lifecycle", params); Str(res, "message") != "Pod "+action+" completed" {
		t.Fatalf("podman_pod.lifecycle %s on %s = %v", action, pod, res)
	}
}

// ppAllPods lists every pod of the Podman engine, whoever made it.
func ppAllPods(t *T) []map[string]any {
	t.Helper()
	var all []map[string]any
	for start := 0; ; {
		page := t.Must("podman_pod.list", map[string]any{"start": start, "limit": 100})
		items := Items(page)
		all = append(all, items...)
		if len(items) < 100 {
			return all
		}
		start += len(items)
	}
}

// ppForeignStopped names the pods podman pod prune would remove (state
// Exited or Stopped, libpod's PrunePods) that are not this surface's.
func ppForeignStopped(t *T) []string {
	t.Helper()
	var foreign []string
	for _, p := range ppAllPods(t) {
		if st := Str(p, "status"); (st == "Exited" || st == "Stopped") && !strings.HasPrefix(Str(p, "name"), ppPrefix(t)) {
			foreign = append(foreign, Str(p, "name")+" ("+st+")")
		}
	}
	return foreign
}

// ppFixture is one surface's pods: two played from Kubernetes YAML with a
// running app container, two created with only their infra container.
type ppFixture struct {
	pfx          string
	kube, kubeID string // played: the lifecycle and the prune
	gone, goneID string // played: the deletes of a running app
	web, webID   string // created with a hostname and a port, started later
	idle, idleID string // created, never started
}

// TestPodmanPod_V3 drives every podman_pod action on the Podman
// environment: create (labels, hostname, ports, the duplicate and invalid
// names), list (search, sort, status), get, top and stats (two pods, names
// comma-joined), every lifecycle action with its effect on the pod's state
// (stop on a Paused pod a no-op, kill refused without confirm), delete
// (refused without confirm, without force on a running app container, with
// force, and without force on an infra-only pod) and prune (bounded: only
// when every stopped pod of the engine is this surface's).
func TestPodmanPod_V3(t *testing.T) {
	EachSurfaceWith(t, Options{Env: Podman}, func(t *T) {
		f := &ppFixture{pfx: ppPrefix(t)}
		f.kube, f.kubeID = ppKube(t, "kube")
		f.gone, f.goneID = ppKube(t, "gone")
		f.web, f.webID = ppCreate(t, "web", map[string]any{
			"hostname":     "  pp-web  ",
			"portMappings": []any{map[string]any{"containerPort": 8080, "protocol": "tcp"}},
		})
		f.idle, f.idleID = ppCreate(t, "idle", nil)

		ppCreateAndGet(t, f)
		ppList(t, f)
		ppTopAndStats(t, f)
		ppLifecycleRun(t, f)
		ppDeleteRunning(t, f)
		foreign := ppPrune(t, f)

		// An infra-only running pod and a created one go without force.
		t.MustConfirm("podman_pod.delete", map[string]any{"podId": f.webID})
		t.MustConfirm("podman_pod.delete", map[string]any{"podId": f.idleID})
		left := Items(t.Must("podman_pod.list", map[string]any{"search": f.pfx}))
		if len(foreign) == 0 {
			if len(left) != 0 {
				t.Fatalf("pods left after prune and delete: %s", coreJSON(left))
			}
			return
		}
		// Not pruned: only the Exited kube pod is left, for the cleanup.
		if len(left) != 1 || Str(left[0], "id") != f.kubeID {
			t.Fatalf("pods left after delete: %s", coreJSON(left))
		}
		t.Skipf("podman_pod.prune not run: stopped pods of other writers on the shared Podman engine (%s), and Arcane cannot filter the prune", strings.Join(foreign, ", "))
	})
}

// ppCreateAndGet checks create's refusals and what get shows of the pods.
func ppCreateAndGet(t *T, f *ppFixture) {
	t.Helper()
	if msg := t.MustFail("podman_pod.create", map[string]any{"name": f.web}, false); !strings.Contains(msg, "already exists") {
		t.Fatalf("podman_pod.create with a taken name = %q", msg)
	}
	if msg := t.MustFail("podman_pod.create", map[string]any{"name": "-" + f.pfx + "bad name"}, false); !strings.Contains(strings.ToLower(msg), "name") {
		t.Fatalf("podman_pod.create with an invalid name = %q", msg)
	}

	// What create stored (the hostname trimmed), the infra container.
	g := ppGet(t, f.web)
	if Str(g, "id") != f.webID || Str(g, "state") != "Created" || Str(g, "hostname") != "pp-web" ||
		Str(g, "labels.arcane-mcp-e2e") != runID || Str(g, "labels.pp") != "web" || Str(g, "exitPolicy") != "continue" {
		t.Fatalf("podman_pod.get %s = %s", f.web, coreJSON(g))
	}
	if bind, _ := g["infraConfig"].(map[string]any)["portBindings"].(map[string]any); bind["8080/tcp"] == nil {
		t.Fatalf("podman_pod.get %s has no 8080/tcp binding: %s", f.web, coreJSON(g["infraConfig"]))
	}
	if infra := ppMember(t, g, ""); Str(infra, "id") != Str(g, "infraContainerId") || Str(g, "numContainers") != "1" {
		t.Fatalf("podman_pod.get %s infra = %s", f.web, coreJSON(g))
	}
	// A kube pod's app container.
	k := ppGet(t, f.kube)
	if app := ppMember(t, k, "-main"); Str(k, "state") != "Running" || Str(app, "image") != ppBusybox || Str(app, "state") != "running" {
		t.Fatalf("podman_pod.get %s = %s", f.kube, coreJSON(k))
	}
	ppGone(t, f.pfx+"missing", "nothing")
}

// ppList checks that search scopes the list to this surface's pods, with
// Podman's status, and that sort by name orders them both ways.
func ppList(t *T, f *ppFixture) {
	t.Helper()
	listed := Items(t.Must("podman_pod.list", map[string]any{"search": f.pfx, "limit": 50}))
	if len(listed) != 4 {
		t.Fatalf("podman_pod.list search %s = %d pods, want 4: %s", f.pfx, len(listed), coreJSON(listed))
	}
	for name, want := range map[string]string{f.kube: "Running", f.gone: "Running", f.web: "Created", f.idle: "Created"} {
		if it := FindItem(listed, "name", name); it == nil || Str(it, "status") != want {
			t.Fatalf("podman_pod.list item %s = %v, want status %s", name, it, want)
		}
	}
	if it := FindItem(listed, "id", f.kubeID); len(platformList(it, "containers")) != 2 || Str(it, "infraId") == "" {
		t.Fatalf("podman_pod.list kube pod = %s", coreJSON(it))
	}
	names := func(order string) []string {
		var out []string
		for _, it := range Items(t.Must("podman_pod.list", map[string]any{"search": f.pfx, "sort": "name", "order": order})) {
			out = append(out, Str(it, "name"))
		}
		return out
	}
	asc, desc := names("asc"), names("desc")
	slices.Reverse(desc)
	if len(asc) != 4 || !slices.IsSorted(asc) || !slices.Equal(asc, desc) {
		t.Fatalf("podman_pod.list sort name: asc %v desc %v", asc, desc)
	}
}

// ppTopAndStats checks top's rows and psArgs, and stats of two pods in one
// call (names sent comma-joined).
func ppTopAndStats(t *T, f *ppFixture) {
	t.Helper()
	top := t.Must("podman_pod.top", map[string]any{"podId": f.kube})
	if raw := coreRaw(top["processes"]); !strings.Contains(raw, "sleep 3600") || !strings.Contains(raw, "catatonit") {
		t.Fatalf("podman_pod.top %s = %s", f.kube, coreJSON(top))
	}
	if cols, _ := t.Must("podman_pod.top", map[string]any{"podId": f.kube, "psArgs": "pid,comm"})["titles"].([]any); len(cols) != 2 {
		t.Fatalf("podman_pod.top psArgs pid,comm titles = %v", cols)
	}
	if msg := t.MustFail("podman_pod.top", map[string]any{"podId": f.kube, "psArgs": "-ef"}, false); !strings.Contains(msg, "unknown descriptor") {
		t.Fatalf("podman_pod.top psArgs -ef = %q", msg)
	}

	// A row per container; the never-started pod's infra shows -- for its
	// usage (cpu and mem read 0.00%).
	rows := Items(t.Must("podman_pod.stats", map[string]any{"names": []any{f.kube, f.web}}))
	perPod := map[string][]map[string]any{}
	for _, r := range rows {
		perPod[Str(r, "pod")] = append(perPod[Str(r, "pod")], r)
	}
	kubeRows, webRows := perPod[f.kubeID[:12]], perPod[f.webID[:12]]
	if len(perPod) != 2 || len(kubeRows) != 2 || len(webRows) != 1 || Str(webRows[0], "memUsage") != "-- / --" ||
		Str(webRows[0], "pids") != "--" || len(Str(kubeRows[0], "cid")) != 12 {
		t.Fatalf("podman_pod.stats [%s %s] = %s", f.kube, f.web, coreJSON(rows))
	}
	// Podman names the one unknown pod, not the joined list: Arcane split
	// names=a,b (explode false) into two.
	if msg := t.MustFail("podman_pod.stats", map[string]any{"names": []any{f.kube, f.pfx + "missing"}}, false); !strings.Contains(msg, "no such pod") ||
		!strings.Contains(msg, "ID "+f.pfx+"missing found") {
		t.Fatalf("podman_pod.stats with an unknown name = %q", msg)
	}
}

// ppLifecycleRun drives the kube pod through pause, a stop on the Paused
// pod that changes nothing (Podman's 304, reported as completed), unpause,
// a stop past the timeout that kills the app (137), restart and kill
// (refused without confirm), and starts the created pod.
func ppLifecycleRun(t *T, f *ppFixture) {
	t.Helper()
	ppLifecycle(t, f.kube, "pause", nil)
	ppWaitState(t, f.kube, "Paused")
	ppLifecycle(t, f.kube, "stop", map[string]any{"timeout": 2})
	if g := ppGet(t, f.kube); Str(g, "state") != "Paused" || Str(ppMember(t, g, "-main"), "state") != "paused" {
		t.Fatalf("stop on a Paused pod changed it: %s", coreJSON(g))
	}
	ppLifecycle(t, f.kube, "unpause", nil)
	ppWaitState(t, f.kube, "Running")
	ppLifecycle(t, f.kube, "stop", map[string]any{"timeout": 2})
	if app := ppMember(t, ppWaitState(t, f.kube, "Exited"), "-main"); Str(app, "state") != "exited" || Str(app, "exitCode") != "137" {
		t.Fatalf("app container after stop past the timeout = %v, want exited 137", app)
	}
	ppLifecycle(t, f.kube, "restart", nil)
	ppWaitState(t, f.kube, "Running")
	ppLifecycle(t, f.web, "start", nil)
	if g := ppWaitState(t, f.web, "Running"); Str(ppMember(t, g, ""), "state") != "running" {
		t.Fatalf("infra container after start = %s", coreJSON(g))
	}
	kill := map[string]any{"podId": f.kube, "action": "kill"}
	if msg := t.MustFail("podman_pod.lifecycle", kill, false); !strings.Contains(msg, "destructive when action is kill") || !strings.Contains(msg, "the infra container included") {
		t.Fatalf("podman_pod.lifecycle kill without confirm = %q", msg)
	}
	if st := Str(ppGet(t, f.kube), "state"); st != "Running" {
		t.Fatalf("the refused kill changed the pod: state %q", st)
	}
	if res := t.MustConfirm("podman_pod.lifecycle", kill); Str(res, "message") != "Pod kill completed" {
		t.Fatalf("podman_pod.lifecycle kill = %v", res)
	}
	g := ppWaitState(t, f.kube, "Exited")
	if Str(ppMember(t, g, "-main"), "exitCode") != "137" || Str(ppMember(t, g, ""), "exitCode") != "137" {
		t.Fatalf("containers after kill = %s, want exit code 137", coreJSON(g["containers"]))
	}
}

// ppDeleteRunning checks delete on a pod with a running app container:
// refused without confirm, failing without force (the pod stays), removed
// with force.
func ppDeleteRunning(t *T, f *ppFixture) {
	t.Helper()
	del := map[string]any{"podId": f.gone}
	if msg := t.MustFail("podman_pod.delete", del, false); !strings.Contains(msg, "anonymous volumes") {
		t.Fatalf("podman_pod.delete without confirm = %q", msg)
	}
	if msg := t.MustFail("podman_pod.delete", del, true); !strings.Contains(msg, "without force") {
		t.Fatalf("podman_pod.delete without force on a running app = %q", msg)
	}
	if st := Str(ppGet(t, f.gone), "state"); st != "Running" {
		t.Fatalf("pod %s after the failed delete: state %q", f.gone, st)
	}
	t.MustConfirm("podman_pod.delete", map[string]any{"podId": f.gone, "force": true})
	ppGone(t, f.gone, "delete")
}

// ppPrune removes the Exited kube pod with podman_pod.prune and checks that
// the Running and the Created pod stay. Arcane cannot filter the prune, so
// it runs only when every stopped pod of the shared engine is this
// surface's, waiting two minutes for others to go; it returns the foreign
// stopped pods that kept it from running (none when it ran).
func ppPrune(t *T, f *ppFixture) []string {
	t.Helper()
	if msg := t.MustFail("podman_pod.prune", nil, false); !strings.Contains(msg, "Arcane cannot filter the prune") {
		t.Fatalf("podman_pod.prune without confirm = %q", msg)
	}
	var foreign []string
	for deadline := time.Now().Add(2 * time.Minute); ; time.Sleep(5 * time.Second) {
		if foreign = ppForeignStopped(t); len(foreign) == 0 || time.Now().After(deadline) {
			break
		}
	}
	if len(foreign) != 0 {
		return foreign
	}
	pruned := Items(t.MustConfirm("podman_pod.prune", nil))
	if FindItem(pruned, "id", f.kubeID) == nil {
		t.Fatalf("podman_pod.prune did not remove the Exited pod %s: %s", f.kubeID, coreJSON(pruned))
	}
	for _, p := range pruned {
		if id := Str(p, "id"); id != f.kubeID && id != f.goneID {
			t.Errorf("podman_pod.prune removed %s, not one of this surface's pods (a pod of another writer stopped during the run)", id)
		}
	}
	ppGone(t, f.kube, "prune")
	if Str(ppGet(t, f.web), "state") != "Running" || Str(ppGet(t, f.idle), "state") != "Created" {
		t.Fatalf("podman_pod.prune touched a Running or Created pod")
	}
	return nil
}
