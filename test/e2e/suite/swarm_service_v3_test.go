// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"encoding/json"
	"fmt"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/internal/surfacecall"
)

// Scenarios of the swarm_service domain on Arcane v3.2.1. They run on the
// estate's Swarm environment only, pin every service they create to the
// Swarm leader (other scenarios may join throwaway nodes meanwhile) and
// name everything mcpe2e-swarm_service-<run>-<surface>-<label>.

// svcSecond is one second in the integer nanoseconds Docker's durations use.
const svcSecond = int64(time.Second)

// svcLoop prints a tick with the spec's REV every second and stops at once
// on SIGTERM, so tasks are replaced fast.
const svcLoop = "trap 'exit 0' TERM; while true; do echo tick-$REV; sleep 1; done"

// svcDurations are the duration fields of a ServiceSpec, under spec. The
// lifecycle scenario sets every one of them at create and changes every
// one of them in an update (Arcane #5228, fixed on main after v3.2.1).
var svcDurations = []string{
	"TaskTemplate.ContainerSpec.StopGracePeriod",
	"TaskTemplate.ContainerSpec.Healthcheck.Interval",
	"TaskTemplate.ContainerSpec.Healthcheck.Timeout",
	"TaskTemplate.ContainerSpec.Healthcheck.StartPeriod",
	"TaskTemplate.ContainerSpec.Healthcheck.StartInterval",
	"TaskTemplate.RestartPolicy.Delay",
	"TaskTemplate.RestartPolicy.Window",
	"UpdateConfig.Delay",
	"UpdateConfig.Monitor",
	"RollbackConfig.Delay",
	"RollbackConfig.Monitor",
}

// svcPrefix is the name prefix of this domain's resources on one surface.
func svcPrefix(t *T) string {
	return fmt.Sprintf("mcpe2e-swarm_service-%s-%s-", runID, t.Surface[:3])
}

// svcName is a resource name of this domain's scenarios.
func svcName(t *T, label string) string { return svcPrefix(t) + label }

// svcPlacement pins a service to the Swarm leader.
func svcPlacement(t *T) map[string]any {
	t.Helper()
	return map[string]any{"Constraints": []any{"node.id==" + Str(swarmManager(t), "id")}}
}

// svcSpec is the lifecycle scenario's service: Mode and Labels left out
// (Docker makes one replica, Arcane answers Labels {}), every duration
// field set, an anonymous volume on /data and the named volume vol on
// /named.
func svcSpec(t *T, name, vol string) map[string]any {
	t.Helper()
	upd := func() map[string]any {
		return map[string]any{
			"Parallelism": 1, "Delay": svcSecond, "FailureAction": "pause",
			"Monitor": svcSecond, "MaxFailureRatio": 0, "Order": "stop-first",
		}
	}
	return map[string]any{
		"Name": name,
		"TaskTemplate": map[string]any{
			"ContainerSpec": map[string]any{
				"Image":           swarmBusybox,
				"Command":         []any{"sh", "-c", svcLoop},
				"Env":             []any{"REV=1"},
				"Labels":          map[string]any{"arcane-mcp-e2e": runID},
				"StopGracePeriod": 5 * svcSecond,
				"Healthcheck": map[string]any{
					"Test": []any{"CMD", "true"}, "Retries": 3,
					"Interval": 2 * svcSecond, "Timeout": svcSecond, "StartPeriod": svcSecond, "StartInterval": svcSecond,
				},
				"Mounts": []any{
					map[string]any{"Type": "volume", "Target": "/data"},
					map[string]any{
						"Type": "volume", "Source": vol, "Target": "/named",
						"VolumeOptions": map[string]any{"Labels": map[string]any{"arcane-mcp-e2e": runID}},
					},
				},
			},
			"RestartPolicy": map[string]any{"Condition": "any", "Delay": svcSecond, "Window": 10 * svcSecond},
			"Placement":     svcPlacement(t),
		},
		"UpdateConfig":   upd(),
		"RollbackConfig": upd(),
	}
}

// svcClone deep-copies a spec read back from swarm_service.get.
func svcClone(t *T, spec map[string]any) map[string]any {
	t.Helper()
	b, err := json.Marshal(spec)
	if err != nil {
		t.Fatalf("marshal spec: %v", err)
	}
	var out map[string]any
	if err = json.Unmarshal(b, &out); err != nil {
		t.Fatalf("unmarshal spec: %v", err)
	}
	return out
}

// svcSet sets a field by dotted path in a spec, creating the objects on
// the way.
func svcSet(m map[string]any, path string, v any) {
	parts := strings.Split(path, ".")
	for _, p := range parts[:len(parts)-1] {
		next, ok := m[p].(map[string]any)
		if !ok {
			next = map[string]any{}
			m[p] = next
		}
		m = next
	}
	m[parts[len(parts)-1]] = v
}

// svcGet reads the service and its spec.
func svcGet(t *T, id string) (got, spec map[string]any) {
	t.Helper()
	got = t.Must("swarm_service.get", map[string]any{"serviceId": id})
	spec = swarmMap(got, "spec")
	if spec == nil {
		t.Fatalf("swarm_service.get has no spec: %s", coreJSON(got))
	}
	return got, spec
}

// svcEnv is the first Env entry of the spec's container.
func svcEnv(spec map[string]any) string {
	env, _ := swarmMap(spec, "TaskTemplate.ContainerSpec")["Env"].([]any)
	if len(env) == 0 {
		return ""
	}
	s, _ := env[0].(string)
	return s
}

// svcTask is a running task of the service with its container's
// anonymous volume (the one on /data).
type svcTask struct {
	ID, ContainerID, AnonVolume string
}

// svcRunning lists the running tasks of the service, with the anonymous
// volume of each task's container read from container.get.
func svcRunning(t *T, id string) []svcTask {
	t.Helper()
	var out []svcTask
	for _, task := range Items(t.Must("swarm_service.tasks", map[string]any{"serviceId": id, "limit": 100})) {
		if Str(task, "currentState") != "running" || Str(task, "desiredState") != "running" {
			continue
		}
		st := svcTask{ID: Str(task, "id"), ContainerID: Str(task, "containerId")}
		c := t.Must("container.get", map[string]any{"containerId": st.ContainerID})
		mounts, _ := c["mounts"].([]any)
		for _, m := range mounts {
			if mm, ok := m.(map[string]any); ok && Str(mm, "destination") == "/data" {
				st.AnonVolume = Str(mm, "name")
			}
		}
		if st.ContainerID == "" || st.AnonVolume == "" {
			t.Fatalf("running task %s has no container or no /data volume: %s / %s", st.ID, coreJSON(task), coreJSON(c["mounts"]))
		}
		out = append(out, st)
	}
	return out
}

// svcGone waits until the task's container and its anonymous volume are
// both gone from the daemon: only a not-found answer counts, any other
// failure (a timeout, an agent hiccup) keeps waiting.
func svcGone(t *T, what string, task svcTask) {
	t.Helper()
	t.Eventually(90*time.Second, what+": container "+task.ContainerID+" and volume "+task.AnonVolume+" removed", func() bool {
		return svcMissing(t.Call("container.get", map[string]any{"containerId": task.ContainerID}, false)) &&
			svcMissing(t.Call("volume.get", map[string]any{"volumeName": task.AnonVolume}, false))
	})
}

// svcMissing reports whether a get failed because the object does not
// exist (404, not found or Docker's no such).
func svcMissing(res *surfacecall.Result) bool {
	if !res.IsError {
		return false
	}
	msg := strings.ToLower(res.Text)
	return statusOf(res.Text) == 404 || strings.Contains(msg, "not found") || strings.Contains(msg, "no such")
}

// TestSwarmServiceV3_Lifecycle drives one service through every action of
// the domain: create (every duration field, defaults for Mode and Labels),
// get, list, tasks, logs, update (every duration field changed, refusals),
// redeploy with action rollback (refusals, swap), scale (what a scale down
// removes, rollback of a scale, version bump), redeploy with action
// force-update (every task replaced, Arcane v3.3.0) and delete (what goes
// and what stays).
func TestSwarmServiceV3_Lifecycle(t *testing.T) {
	EachSurfaceWith(t, Options{Env: Swarm}, func(t *T) {
		swarmPull(t, "busybox", "1.37")
		name, vol := svcName(t, "life"), svcName(t, "named")
		spec := svcSpec(t, name, vol)
		created := t.Must("swarm_service.create", map[string]any{"spec": spec})
		id := Str(created, "id")
		if id == "" {
			t.Fatalf("swarm_service.create = %s", coreJSON(created))
		}
		// Cleanups run last first: the service goes before its named volume.
		t.Cleanup("volume.delete", map[string]any{"volumeName": vol, "force": true})
		t.Cleanup("swarm_service.delete", map[string]any{"serviceId": id})

		// A second service of the same name is refused.
		if msg := t.MustFail("swarm_service.create", map[string]any{"spec": spec}, false); !strings.Contains(msg, "conflicts with an existing object") {
			t.Fatalf("duplicate swarm_service.create: %s", msg)
		}

		svcCheckCreated(t, id, name)
		// A service never changed has no previous spec to roll back to.
		if msg := t.MustFail("swarm_service.redeploy", map[string]any{"serviceId": id, "action": "rollback"}, true); !strings.Contains(msg, "does not have a previous spec") {
			t.Fatalf("rollback of a new service: %s", msg)
		}
		swarmWaitService(t, id, 1)
		svcCheckNodes(t, id, name)
		svcCheckTasks(t, id, name)
		svcCheckLogs(t, name)

		svcUpdate(t, id)
		svcRollback(t, id)
		svcScale(t, id, name)
		svcForceUpdate(t, id)
		svcDelete(t, id, name, vol)
	})
}

// svcCheckCreated checks what create kept and what it defaulted, and the
// service's list item.
func svcCheckCreated(t *T, id, name string) {
	t.Helper()
	got, spec := svcGet(t, id)
	sent := svcSpec(t, name, "x")
	for _, p := range svcDurations {
		if n, w := swarmNum(spec, p), swarmNum(sent, p); n != w {
			t.Fatalf("swarm_service.create kept %s = %d, want %d: %s", p, n, w, coreJSON(spec))
		}
	}
	if l, ok := spec["Labels"].(map[string]any); !ok || len(l) != 0 {
		t.Fatalf("spec.Labels of a service created without = %v, want {}", spec["Labels"])
	}
	if swarmNum(spec, "Mode.Replicated.Replicas") != 1 {
		t.Fatalf("spec.Mode of a service created without = %v, want one replica", spec["Mode"])
	}
	if swarmNum(got, "version.Index") <= 0 || Str(got, "id") != id {
		t.Fatalf("swarm_service.get id/version = %s", coreJSON(got))
	}
	if _, has := got["updateStatus"]; has {
		t.Fatalf("a new service has an updateStatus: %v", got["updateStatus"])
	}

	item := swarmItem(t, t.Must("swarm_service.list", map[string]any{"search": name}), "id", id)
	if Str(item, "name") != name || Str(item, "mode") != "replicated" || swarmNum(item, "replicas") != 1 ||
		!strings.HasPrefix(Str(item, "image"), swarmBusybox) || Str(item, "createdAt") == "" || Str(item, "updatedAt") == "" {
		t.Fatalf("swarm_service.list item = %s", coreJSON(item))
	}
	if _, has := item["stackName"]; has {
		t.Fatalf("a service outside a stack has a stackName: %s", coreJSON(item))
	}
	if !strings.Contains(Str(item, "mounts"), "/data") {
		t.Fatalf("swarm_service.list item has no /data mount: %s", coreJSON(item))
	}
}

// svcCheckNodes: get by ID lists the node running the task, get by name
// leaves nodes out (Arcane v3.2.1 resolveServiceNodeNames compares the
// tasks' service ID with the argument).
func svcCheckNodes(t *T, id, name string) {
	t.Helper()
	leader := Str(swarmManager(t), "hostname")
	t.Eventually(60*time.Second, "the leader in nodes of swarm_service.get", func() bool {
		got := t.Must("swarm_service.get", map[string]any{"serviceId": id})
		return strings.Contains(Str(got, "nodes"), leader)
	})
	byName := t.Must("swarm_service.get", map[string]any{"serviceId": name})
	if Str(byName, "id") != id {
		t.Fatalf("swarm_service.get by name = %s", coreJSON(byName))
	}
	if n, _ := byName["nodes"].([]any); len(n) != 0 {
		t.Fatalf("swarm_service.get by name has nodes %v (Arcane v3.2.1 leaves them out)", n)
	}
	item := swarmItem(t, t.Must("swarm_service.list", map[string]any{"search": name}), "id", id)
	if swarmNum(item, "runningReplicas") != 1 || !strings.Contains(Str(item, "nodes"), leader) {
		t.Fatalf("swarm_service.list item after start = %s", coreJSON(item))
	}
}

// svcCheckTasks checks a running task's fields, by ID and by name, search
// and sort, and the refusal for an unknown service.
func svcCheckTasks(t *T, id, name string) {
	t.Helper()
	tasks := Items(t.Must("swarm_service.tasks", map[string]any{"serviceId": id}))
	var task map[string]any
	for _, it := range tasks {
		if Str(it, "currentState") == "running" {
			task = it
		}
	}
	if task == nil {
		t.Fatalf("swarm_service.tasks has no running task: %s", coreJSON(tasks))
	}
	if Str(task, "serviceId") != id || Str(task, "serviceName") != name || swarmNum(task, "slot") != 1 ||
		Str(task, "desiredState") != "running" || Str(task, "nodeId") == "" || Str(task, "nodeName") == "" ||
		Str(task, "containerId") == "" || !strings.HasPrefix(Str(task, "image"), swarmBusybox) ||
		Str(task, "createdAt") == "" || Str(task, "updatedAt") == "" || Str(task, "error") != "" {
		t.Fatalf("running task = %s", coreJSON(task))
	}
	// Since v3.4.2 (#5549) a task is named <service>.<slot> and a running
	// one has no error. v3.4.1 answered an empty name and error started.
	if n := Str(task, "name"); n != name+".1" {
		t.Fatalf("a service task's name = %q, want %q", n, name+".1")
	}
	swarmItem(t, t.Must("swarm_service.tasks", map[string]any{"serviceId": name, "limit": 100}), "id", Str(task, "id"))
	found := t.Must("swarm_service.tasks", map[string]any{"serviceId": id, "search": "running", "sort": "state", "limit": 100})
	for _, it := range Items(found) {
		if Str(it, "currentState") != "running" {
			t.Fatalf("swarm_service.tasks search=running returned %s", coreJSON(it))
		}
	}
	swarmItem(t, found, "id", Str(task, "id"))
	if msg := t.MustFail("swarm_service.tasks", map[string]any{"serviceId": svcName(t, "missing")}, false); !strings.Contains(strings.ToLower(msg), "not found") {
		t.Fatalf("swarm_service.tasks of an unknown service: %s", msg)
	}
}

// svcCheckLogs reads the service's output by name with tail, since and
// follow.
func svcCheckLogs(t *T, name string) {
	t.Helper()
	t.Eventually(60*time.Second, "tick lines in the service's logs", func() bool {
		logs := t.Must("swarm_service.logs", map[string]any{"serviceId": name, "tail": "3"})
		lines := svcLines(Str(logs, "lines"))
		return len(lines) > 0 && len(lines) <= 3 && strings.Contains(lines[len(lines)-1], "tick-1")
	})
	if logs := t.Must("swarm_service.logs", map[string]any{"serviceId": name, "tail": "all", "since": "10m"}); !strings.Contains(Str(logs, "lines"), "tick-1") {
		t.Fatalf("swarm_service.logs since 10m = %s", coreJSON(logs))
	}
	// Following for three seconds sees lines written meanwhile.
	logs := t.Must("swarm_service.logs", map[string]any{"serviceId": name, "tail": "1", "follow": true, "seconds": 4})
	if n := strings.Count(Str(logs, "lines"), "tick-1"); n < 2 {
		t.Fatalf("swarm_service.logs follow saw %d tick lines: %s", n, coreJSON(logs))
	}
}

// svcLines splits log text into its non-empty lines.
func svcLines(text string) []string {
	var out []string
	for l := range strings.SplitSeq(text, "\n") {
		if strings.TrimSpace(l) != "" {
			out = append(out, l)
		}
	}
	return out
}

// svcUpdate refuses an update without confirm, a renamed spec, another mode
// (both 400 since Arcane v3.5.0, #5832) and a string duration, then updates the spec as read back with every duration field
// doubled and a new Env, and checks that every duration round-trips (the
// #5228 check) and that a stale version is refused.
func svcUpdate(t *T, id string) {
	t.Helper()
	cur, spec := svcGet(t, id)
	version := swarmNum(cur, "version.Index")
	next := svcClone(t, spec)
	for _, p := range svcDurations {
		svcSet(next, p, 2*swarmNum(spec, p))
	}
	svcSet(next, "TaskTemplate.ContainerSpec.Env", []any{"REV=2"})
	args := map[string]any{"serviceId": id, "version": version, "spec": next}

	if msg := t.MustFail("swarm_service.update", args, false); !strings.Contains(msg, "whatever spec leaves out is dropped") {
		t.Fatalf("swarm_service.update without confirm: %s", msg)
	}
	renamed := svcClone(t, next)
	renamed["Name"] = Str(spec, "Name") + "-x"
	if msg := t.MustFail("swarm_service.update", map[string]any{"serviceId": id, "version": version, "spec": renamed}, true); statusOf(msg) != 400 || !strings.Contains(msg, "renaming services is not supported") {
		t.Fatalf("swarm_service.update with a new name: %s", msg)
	}
	remode := svcClone(t, next)
	remode["Mode"] = map[string]any{"Global": map[string]any{}}
	if msg := t.MustFail("swarm_service.update", map[string]any{"serviceId": id, "version": version, "spec": remode}, true); statusOf(msg) != 400 || !strings.Contains(msg, "service mode change is not allowed") {
		t.Fatalf("swarm_service.update from replicated to global: %s", msg)
	}
	str := svcClone(t, next)
	svcSet(str, "TaskTemplate.ContainerSpec.StopGracePeriod", "5s")
	// The server's input schema refuses it before Arcane sees it.
	msg := t.MustFail("swarm_service.update", map[string]any{"serviceId": id, "version": version, "spec": str}, true)
	if !strings.Contains(msg, "invalid params") || !strings.Contains(msg, "StopGracePeriod") || !strings.Contains(msg, `want "integer"`) {
		t.Fatalf("swarm_service.update with a string duration: %s", msg)
	}

	t.MustConfirm("swarm_service.update", args)
	t.Eventually(120*time.Second, "the update to complete", func() bool {
		g := t.Must("swarm_service.get", map[string]any{"serviceId": id})
		return svcEnv(swarmMap(g, "spec")) == "REV=2" && Str(g, "updateStatus.State") == "completed"
	})
	_, after := svcGet(t, id)
	for _, p := range svcDurations {
		if got, want := swarmNum(after, p), 2*swarmNum(spec, p); got != want {
			t.Fatalf("after update %s = %d, want %d", p, got, want)
		}
	}
	if stale := t.MustFail("swarm_service.update", args, true); !strings.Contains(stale, "out of sequence") {
		t.Fatalf("swarm_service.update with a stale version: %s", stale)
	}
	swarmWaitService(t, id, 1)
}

// svcRollback refuses a rollback without confirm, rolls back to REV=1 and
// the original durations, rolls back again to REV=2 (Docker swaps the two
// specs), then makes a labels-only update with version 0, which replaces
// no task and leaves no updateStatus.
func svcRollback(t *T, id string) {
	t.Helper()
	rollback := map[string]any{"serviceId": id, "action": "rollback"}
	if msg := t.MustFail("swarm_service.redeploy", rollback, false); !strings.Contains(msg, "rollback puts back the spec before the last update") {
		t.Fatalf("swarm_service.redeploy rollback without confirm: %s", msg)
	}
	for _, want := range []string{"REV=1", "REV=2"} {
		_, before := svcGet(t, id)
		t.MustConfirm("swarm_service.redeploy", rollback)
		t.Eventually(120*time.Second, "the rollback to "+want, func() bool {
			g := t.Must("swarm_service.get", map[string]any{"serviceId": id})
			return svcEnv(swarmMap(g, "spec")) == want && strings.HasPrefix(Str(g, "updateStatus.State"), "rollback_completed")
		})
		_, after := svcGet(t, id)
		p := svcDurations[0]
		if want == "REV=1" && swarmNum(after, p)*2 != swarmNum(before, p) {
			t.Fatalf("rollback to REV=1: %s = %d, before %d", p, swarmNum(after, p), swarmNum(before, p))
		}
		swarmWaitService(t, id, 1)
	}

	_, spec := svcGet(t, id)
	spec["Labels"] = map[string]any{"arcane-mcp-e2e": runID}
	t.MustConfirm("swarm_service.update", map[string]any{"serviceId": id, "version": 0, "spec": spec})
	g, after := svcGet(t, id)
	if Str(after, "Labels.arcane-mcp-e2e") != runID || svcEnv(after) != "REV=2" {
		t.Fatalf("labels-only update with version 0: %s", coreJSON(after))
	}
	if _, has := g["updateStatus"]; has {
		t.Fatalf("a labels-only update left updateStatus %v", g["updateStatus"])
	}
}

// svcScale refuses a scale without confirm (every scale asks, a lower count
// removes tasks), scales 1 to 2 and 2 to 1 (the removed task's container
// and anonymous volume go), rolls the scale back, and scales to the same
// count, which still writes a new version.
func svcScale(t *T, id, name string) {
	t.Helper()
	if msg := t.MustFail("swarm_service.scale", map[string]any{"serviceId": id, "replicas": 2}, false); !strings.Contains(msg, "confirm") || !strings.Contains(msg, "Raising the count, or keeping it, removes nothing.") {
		t.Fatalf("swarm_service.scale without confirm: %s", msg)
	}
	if _, spec := svcGet(t, id); swarmNum(spec, "Mode.Replicated.Replicas") != 1 {
		t.Fatalf("a refused scale changed spec.Mode to %v", spec["Mode"])
	}
	t.MustConfirm("swarm_service.scale", map[string]any{"serviceId": id, "replicas": 2})
	if _, spec := svcGet(t, id); swarmNum(spec, "Mode.Replicated.Replicas") != 2 {
		t.Fatalf("after scale to 2 spec.Mode = %v", spec["Mode"])
	}
	swarmWaitService(t, id, 2)
	t.Eventually(30*time.Second, "runningReplicas 2 in swarm_service.list", func() bool {
		item := swarmItem(t, t.Must("swarm_service.list", map[string]any{"search": name}), "id", id)
		return swarmNum(item, "replicas") == 2 && swarmNum(item, "runningReplicas") == 2
	})
	two := svcRunning(t, id)
	if len(two) != 2 {
		t.Fatalf("running tasks after scale to 2: %v", two)
	}

	t.MustConfirm("swarm_service.scale", map[string]any{"serviceId": id, "replicas": 1})
	swarmWaitService(t, id, 1)
	one := svcRunning(t, id)
	for _, task := range two {
		if task.ID != one[0].ID {
			svcGone(t, "the task removed by the scale down", task)
		}
	}

	// The scale is a change: a rollback restores two replicas.
	t.MustConfirm("swarm_service.redeploy", map[string]any{"serviceId": id, "action": "rollback"})
	t.Eventually(60*time.Second, "the rollback of the scale", func() bool {
		_, spec := svcGet(t, id)
		return swarmNum(spec, "Mode.Replicated.Replicas") == 2
	})
	swarmWaitService(t, id, 2)

	cur, _ := svcGet(t, id)
	t.MustConfirm("swarm_service.scale", map[string]any{"serviceId": id, "replicas": 2})
	if again, spec := svcGet(t, id); swarmNum(again, "version.Index") <= swarmNum(cur, "version.Index") || swarmNum(spec, "Mode.Replicated.Replicas") != 2 {
		t.Fatalf("scale to the same count: version %d -> %d, spec.Mode %v", swarmNum(cur, "version.Index"), swarmNum(again, "version.Index"), spec["Mode"])
	}
}

// svcForceUpdate refuses a force-update without confirm and an action
// Arcane does not know, then force-updates the service (Arcane v3.3.0
// ForceUpdateService): TaskTemplate.ForceUpdate goes up by one, the image
// keeps its tag, and every task is replaced: the old containers stop and
// stay as task history (or go, past the retention limit), never running.
func svcForceUpdate(t *T, id string) {
	t.Helper()
	force := map[string]any{"serviceId": id, "action": "force-update"}
	if msg := t.MustFail("swarm_service.redeploy", force, false); !strings.Contains(msg, "force-update replaces every task on the newest image its tag resolves to now") {
		t.Fatalf("swarm_service.redeploy force-update without confirm: %s", msg)
	}
	if msg := t.MustFail("swarm_service.redeploy", map[string]any{"serviceId": id, "action": "restart"}, true); !strings.Contains(msg, "action") {
		t.Fatalf("swarm_service.redeploy with an unknown action: %s", msg)
	}
	tasks := svcRunning(t, id)
	_, before := svcGet(t, id)
	t.MustConfirm("swarm_service.redeploy", force)
	_, after := svcGet(t, id)
	if got, was := swarmNum(after, "TaskTemplate.ForceUpdate"), swarmNum(before, "TaskTemplate.ForceUpdate"); got != was+1 {
		t.Fatalf("force-update: TaskTemplate.ForceUpdate = %d, before %d", got, was)
	}
	if img := Str(after, "TaskTemplate.ContainerSpec.Image"); !strings.HasPrefix(img, "busybox:1.37") {
		t.Fatalf("force-update: image %q, want busybox:1.37", img)
	}
	old := map[string]bool{}
	for _, task := range tasks {
		old[task.ID] = true
	}
	t.Eventually(120*time.Second, "every task replaced by the force-update", func() bool {
		running := svcRunning(t, id)
		if len(running) != len(tasks) {
			return false
		}
		for _, task := range running {
			if old[task.ID] {
				return false
			}
		}
		return true
	})
	// A replaced task is shut down, not removed: its container stays
	// stopped as task history unless the slot's history is already full.
	for _, task := range tasks {
		res := t.Call("container.get", map[string]any{"containerId": task.ContainerID}, false)
		if svcMissing(res) {
			continue
		}
		if res.IsError {
			t.Fatalf("container.get of the replaced task's container: %s", res.Text)
		}
		if Str(res.Data, "state.running") == "true" {
			t.Fatalf("the container of the task the force-update replaced still runs: %s", coreJSON(res.Data))
		}
	}
}

// svcDelete refuses a delete without confirm, deletes the service by name
// and checks that its task containers and their anonymous volumes go while
// the named volume stays, then removes the named volume.
func svcDelete(t *T, id, name, vol string) {
	t.Helper()
	tasks := svcRunning(t, id)
	if msg := t.MustFail("swarm_service.delete", map[string]any{"serviceId": id}, false); !strings.Contains(msg, "Named volumes, networks, configs and secrets stay") {
		t.Fatalf("swarm_service.delete without confirm: %s", msg)
	}
	t.MustConfirm("swarm_service.delete", map[string]any{"serviceId": name})
	if msg := t.MustFail("swarm_service.get", map[string]any{"serviceId": id}, false); !strings.Contains(strings.ToLower(msg), "not found") {
		t.Fatalf("swarm_service.get of a deleted service: %s", msg)
	}
	if l := t.Must("swarm_service.list", map[string]any{"search": name}); FindItem(Items(l), "id", id) != nil {
		t.Fatalf("deleted service still listed: %s", coreJSON(l))
	}
	for _, task := range tasks {
		svcGone(t, "the deleted service's task", task)
	}
	if v := t.Must("volume.get", map[string]any{"volumeName": vol}); Str(v, "name") != vol {
		t.Fatalf("the named volume after the service's delete: %s", coreJSON(v))
	}
	t.Eventually(60*time.Second, "the named volume to be released", func() bool {
		return !t.Attempt("volume.delete", map[string]any{"volumeName": vol}, true).IsError
	})
}

// TestSwarmServiceV3_ModesAndRefusals: a global service (mode global,
// refused by scale), a replicated job (scale sets TotalCompletions), list
// sorting and paging over both, and the refusals that need no service:
// a non-swarm environment, a create Arcane cannot decode, unknown IDs.
func TestSwarmServiceV3_ModesAndRefusals(t *testing.T) {
	EachSurfaceWith(t, Options{Env: Swarm}, func(t *T) {
		swarmPull(t, "busybox", "1.37")
		place := svcPlacement(t)
		image := map[string]any{"Image": swarmBusybox, "Labels": map[string]any{"arcane-mcp-e2e": runID}}

		globalName := svcName(t, "global")
		gspec := map[string]any{
			"Name": globalName, "Labels": map[string]any{"arcane-mcp-e2e": runID},
			"TaskTemplate": map[string]any{
				"ContainerSpec": svcWith(image, "Command", []any{"sh", "-c", "trap 'exit 0' TERM; while true; do sleep 1; done"}),
				"Placement":     place,
			},
			"Mode": map[string]any{"Global": map[string]any{}},
		}
		gid := Str(t.Must("swarm_service.create", map[string]any{"spec": gspec}), "id")
		if gid == "" {
			t.Fatal("swarm_service.create (global) returned no id")
		}
		t.Cleanup("swarm_service.delete", map[string]any{"serviceId": gid})

		jobName := svcName(t, "job")
		jspec := map[string]any{
			"Name": jobName, "Labels": map[string]any{"arcane-mcp-e2e": runID},
			"TaskTemplate": map[string]any{
				"ContainerSpec": svcWith(image, "Command", []any{"true"}),
				"RestartPolicy": map[string]any{"Condition": "none"},
				"Placement":     place,
			},
			"Mode": map[string]any{"ReplicatedJob": map[string]any{"MaxConcurrent": 1, "TotalCompletions": 1}},
		}
		jid := Str(t.Must("swarm_service.create", map[string]any{"spec": jspec}), "id")
		if jid == "" {
			t.Fatal("swarm_service.create (job) returned no id")
		}
		t.Cleanup("swarm_service.delete", map[string]any{"serviceId": jid})

		swarmWaitService(t, gid, 1)
		if msg := t.MustFail("swarm_service.scale", map[string]any{"serviceId": gid, "replicas": 2}, true); !strings.Contains(msg, "replicated or replicated-job") {
			t.Fatalf("scale of a global service: %s", msg)
		}
		t.MustConfirm("swarm_service.scale", map[string]any{"serviceId": jid, "replicas": 3})
		if _, spec := svcGet(t, jid); swarmNum(spec, "Mode.ReplicatedJob.TotalCompletions") != 3 {
			t.Fatalf("scale of a replicated job: spec.Mode = %v", spec["Mode"])
		}

		prefix := svcPrefix(t)
		all := t.Must("swarm_service.list", map[string]any{"search": prefix, "limit": 100})
		if len(Items(all)) != 2 {
			t.Fatalf("swarm_service.list search %s = %s", prefix, coreJSON(all))
		}
		if g := swarmItem(t, all, "id", gid); Str(g, "mode") != "global" || swarmNum(g, "replicas") != 1 {
			t.Fatalf("global service item = %s", coreJSON(g))
		}
		if j := swarmItem(t, all, "id", jid); Str(j, "mode") != "replicated-job" || swarmNum(j, "replicas") != 3 {
			t.Fatalf("replicated job item = %s", coreJSON(j))
		}
		for order, want := range map[string]string{"desc": jid, "asc": gid} {
			page := t.Must("swarm_service.list", map[string]any{"search": prefix, "sort": "replicas", "order": order, "limit": 1})
			if items := Items(page); len(items) != 1 || Str(items[0], "id") != want || coreNum(page, "pagination.totalItems") != 2 {
				t.Fatalf("swarm_service.list sort=replicas order=%s limit=1 = %s", order, coreJSON(page))
			}
		}
		svcGlobalRoundTrip(t, gid)
		t.MustConfirm("swarm_service.delete", map[string]any{"serviceId": jid})
		t.MustConfirm("swarm_service.delete", map[string]any{"serviceId": gid})
		if left := t.Must("swarm_service.list", map[string]any{"search": prefix}); len(Items(left)) != 0 {
			t.Fatalf("services left after delete: %s", coreJSON(left))
		}

		svcRefusals(t)
	})
}

// svcGlobalRoundTrip reads the spec of a global service, whose Mode.Global
// is empty and still there, and sends it back with one more label.
func svcGlobalRoundTrip(t *T, id string) {
	t.Helper()
	cur, spec := svcGet(t, id)
	if swarmMap(spec, "Mode.Global") == nil {
		t.Fatalf("swarm_service.get of a global service: spec.Mode = %v, want Global {}", spec["Mode"])
	}
	next := svcClone(t, spec)
	svcSet(next, "Labels.round", "trip")
	t.MustConfirm("swarm_service.update", map[string]any{"serviceId": id, "version": swarmNum(cur, "version.Index"), "spec": next})
	if _, after := svcGet(t, id); Str(after, "Labels.round") != "trip" || swarmMap(after, "Mode.Global") == nil {
		t.Fatalf("a global service after its own spec was sent back = %s", coreJSON(after))
	}
}

// svcWith copies m with one more field.
func svcWith(m map[string]any, k string, v any) map[string]any {
	out := make(map[string]any, len(m)+1)
	maps.Copy(out, m)
	out[k] = v
	return out
}

// svcRefusals: answers that need no service of the scenario.
func svcRefusals(t *T) {
	t.Helper()
	if msg := t.MustFail("swarm_service.list", map[string]any{"environmentId": "0"}, false); !strings.Contains(msg, "Swarm mode is not enabled") {
		t.Fatalf("swarm_service.list on the local environment: %s", msg)
	}
	lower := map[string]any{"name": svcName(t, "lower"), "taskTemplate": map[string]any{"containerSpec": map[string]any{"image": swarmBusybox}}}
	if msg := t.MustFail("swarm_service.create", map[string]any{"spec": lower}, false); !strings.Contains(msg, "image reference must be provided") {
		t.Fatalf("swarm_service.create with lower-case fields: %s", msg)
	}
	str := map[string]any{"Name": svcName(t, "strdur"), "TaskTemplate": map[string]any{"ContainerSpec": map[string]any{"Image": swarmBusybox, "StopGracePeriod": "5s"}}}
	if msg := t.MustFail("swarm_service.create", map[string]any{"spec": str}, false); !strings.Contains(msg, "failed to parse service spec") {
		t.Fatalf("swarm_service.create with a string duration: %s", msg)
	}
	if l := t.Must("swarm_service.list", map[string]any{"search": svcName(t, "")}); len(Items(l)) != 0 {
		t.Fatalf("a refused create left a service: %s", coreJSON(l))
	}
	missing := "mcpe2emissing0000000000000"
	for _, id := range []string{"swarm_service.get", "swarm_service.delete"} {
		if msg := t.MustFail(id, map[string]any{"serviceId": missing}, id == "swarm_service.delete"); !strings.Contains(strings.ToLower(msg), "not found") {
			t.Fatalf("%s of an unknown service: %s", id, msg)
		}
	}
}
