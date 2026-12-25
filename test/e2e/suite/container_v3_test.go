// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"fmt"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
)

// Scenarios of the container domain for what Arcane v3.2.0 added or changed:
// the terminal's user and auto shell (#4936), Swarm task hostnames (#5012),
// the include mode of auto-update (#4947), and the arguments that make
// container.lifecycle and container.delete need confirmation.

// ctrName is a resource name of this domain's v3 scenarios, unique to the
// run and surface: mcpe2e-container-<run>-<surface>-<label>.
func ctrName(t *T, label string) string {
	return fmt.Sprintf("mcpe2e-container-%s-%s-%s", runID, t.Surface[:3], label)
}

// ctrStart creates and starts a long-running busybox container named name
// (busybox pulled by the caller) with extra create arguments, and returns
// its ID. It is deleted at the end of the scenario.
func ctrStart(t *T, name string, extra map[string]any) string {
	t.Helper()
	params := map[string]any{
		"name":   name,
		"image":  testImage,
		"cmd":    []any{"sh", "-c", "trap 'exit 0' TERM; echo ready-" + name + "; while true; do sleep 1; done"},
		"labels": map[string]any{"arcane-mcp-e2e": runID},
	}
	maps.Copy(params, extra)
	created := t.Must("container.create", params)
	id := Str(created, "id")
	if id == "" {
		t.Fatalf("container.create returned no id: %v", created)
	}
	t.Cleanup("container.delete", map[string]any{"containerId": id, "force": true, "volumes": true})
	coreWaitState(t, id, "running")
	return id
}

// TestContainerV3_StopReadsFirst: a stop or restart without confirm reads
// the container first, to know whether a .kube unit runs it. On a Docker host
// a systemd unit label changes nothing (Arcane answers that Podman was not
// detected). A caller that may stop a container may read it: Arcane v3.4.2
// stores a grant of containers:stop with the permissions its catalog says it
// requires (containers:read and containers:list, activities:read and
// activities:list), so the read that a 403 would turn into a question
// (unit tests only) succeeds, and such a key stops and restarts the
// container without being asked.
func TestContainerV3_StopReadsFirst(t *testing.T) {
	EachSurface(t, func(t *T) {
		pullTestImage(t)
		labels := map[string]any{"arcane-mcp-e2e": runID, "PODMAN_SYSTEMD_UNIT": "web.service"}
		labeled := ctrStart(t, ctrName(t, "unitlabel"), map[string]any{"labels": labels})
		t.Must("container.lifecycle", map[string]any{"containerId": labeled, "action": "restart"})
		coreWaitState(t, labeled, "running")
		t.Must("container.lifecycle", map[string]any{"containerId": labeled, "action": "stop"})
		coreWaitState(t, labeled, "exited")

		id := ctrStart(t, ctrName(t, "stoponly"), nil)
		env := t.EnvID()
		key := akCreate(t, map[string]any{"name": akName(t, "stoponly"), "permissions": []any{
			akGrant("containers:stop", env), akGrant("containers:restart", env),
		}})
		akWantGrants(t, "a key granted containers:stop and containers:restart", key, "activities:list@"+env, "activities:read@"+env,
			"containers:list@"+env, "containers:read@"+env, "containers:restart@"+env, "containers:stop@"+env)
		as := identityAs(t, arcane.Options{APIKey: Str(key, "key")})
		as.Must("container.lifecycle", map[string]any{"containerId": id, "action": "restart"})
		coreWaitState(t, id, "running")
		as.Must("container.lifecycle", map[string]any{"containerId": id, "action": "stop"})
		coreWaitState(t, id, "exited")
	})
}

// TestContainerV3_ExecKillDelete runs commands through the terminal as
// another user and with the auto shell, then checks which calls of
// container.lifecycle and container.delete need confirm: kill does, stop
// does not, and delete names the volumes it removes when volumes=true. The
// backup policies of the named volume go with it, those of the anonymous one
// stay.
func TestContainerV3_ExecKillDelete(t *testing.T) {
	EachSurface(t, func(t *T) {
		pullTestImage(t)
		name := ctrName(t, "exec")
		vol := ctrName(t, "exec-vol")
		t.Cleanup("volume.delete", map[string]any{"volumeName": vol, "force": true})
		id := ctrStart(t, name, map[string]any{"volumes": []any{vol + ":/data"}, "hostConfig": map[string]any{
			"mounts": []any{map[string]any{"type": "volume", "source": "", "target": "/anon"}},
		}})

		// user: busybox's nobody is uid 65534.
		if out := t.Must("container.exec", map[string]any{"containerId": id, "command": "id -u", "user": "nobody"}); Str(out, "output") != "65534" || Str(out, "exitCode") != "0" {
			t.Fatalf("container.exec as nobody = %v", out)
		}
		if out := t.Must("container.exec", map[string]any{"containerId": id, "command": "id -u"}); Str(out, "output") != "0" {
			t.Fatalf("container.exec as the container's user = %v", out)
		}
		// The shell's own command line: /bin/sh by default, and sh after
		// auto, which runs /bin/sh -c '... exec bash || exec sh' (busybox
		// has no bash). $$ is the shell's PID even in a subshell.
		probe := "tr '\\0' ' ' < /proc/$$/cmdline"
		if out := t.Must("container.exec", map[string]any{"containerId": id, "command": probe}); strings.TrimSpace(Str(out, "output")) != "/bin/sh" {
			t.Fatalf("default shell command line = %q", Str(out, "output"))
		}
		if out := t.Must("container.exec", map[string]any{"containerId": id, "command": probe, "shell": "auto"}); strings.TrimSpace(Str(out, "output")) != "sh" {
			t.Fatalf("auto shell command line = %q", Str(out, "output"))
		}

		// kill is destructive, the other lifecycle actions are not on a
		// container that no .kube unit runs.
		msg := t.MustFail("container.lifecycle", map[string]any{"containerId": id, "action": "kill"}, false)
		if !strings.Contains(msg, "destructive when") || !strings.Contains(msg, "kill") {
			t.Fatalf("unconfirmed kill refusal = %q", msg)
		}
		if s := coreState(t, id); s != "running" {
			t.Fatalf("the refused kill changed the container: state %q", s)
		}
		t.MustConfirm("container.lifecycle", map[string]any{"containerId": id, "action": "kill", "signal": "SIGKILL"})
		coreWaitState(t, id, "exited")
		t.Must("container.lifecycle", map[string]any{"containerId": id, "action": "start"})
		coreWaitState(t, id, "running")
		t.Must("container.lifecycle", map[string]any{"containerId": id, "action": "stop"})
		coreWaitState(t, id, "exited")

		// delete with volumes=true: the refusal carries the note on named
		// volumes, and the confirmed call removes the volume too.
		msg = t.MustFail("container.delete", map[string]any{"containerId": id, "volumes": true}, false)
		if !strings.Contains(msg, "named volumes") {
			t.Fatalf("unconfirmed delete with volumes has no note on named volumes: %q", msg)
		}
		if !strings.Contains(msg, "backup policies") {
			t.Fatalf("unconfirmed delete with volumes does not name the backup policies: %q", msg)
		}
		if msg = t.MustFail("container.delete", map[string]any{"containerId": id}, false); strings.Contains(msg, "named volumes") {
			t.Fatalf("unconfirmed plain delete names volumes: %q", msg)
		}
		ctrDeleteWithPolicies(t, id, vol)
	})
}

// ctrDeleteWithPolicies gives the named volume vol of container id and its
// anonymous volume on /anon a disabled backup policy each, deletes the
// container with volumes=true and checks that both volumes go. The policy of
// the named one goes with it. That of the anonymous one, which Docker removes
// together with the container, stays, and is cleared here.
func ctrDeleteWithPolicies(t *T, id, vol string) {
	t.Helper()
	var anon string
	got := t.Must("container.get", map[string]any{"containerId": id})
	for _, m := range platformList(got, "mounts") {
		if Str(m, "destination") == "/anon" {
			anon = Str(m, "name")
		}
	}
	if anon == "" {
		t.Fatalf("container.get shows no anonymous volume on /anon: %s", coreJSON(got))
	}
	policies := func(volume string) int {
		return len(platformList(t.Must("volume_backup.policy_get", map[string]any{"volumeName": volume}), "policies"))
	}
	for _, v := range []string{vol, anon} {
		platformCleanup(t, "volume_backup.policy_update", map[string]any{"volumeName": v, "policies": []any{}})
		t.Must("volume_backup.policy_update", map[string]any{"volumeName": v, "policies": []any{vbPolicy(nil)}})
		if n := policies(v); n != 1 {
			t.Fatalf("volume %s has %d backup policies before the delete, want 1", v, n)
		}
	}
	t.MustConfirm("container.delete", map[string]any{"containerId": id, "volumes": true})
	t.MustFail("container.get", map[string]any{"containerId": id}, false)
	for _, v := range []string{vol, anon} {
		t.Eventually(30*time.Second, "volume "+v+" to be removed with its container", func() bool {
			return FindItem(Items(t.Must("volume.list", map[string]any{"search": v, "limit": 100})), "name", v) == nil
		})
	}
	if n := policies(vol); n != 0 {
		t.Fatalf("the named volume %s left %d backup policies, want none", vol, n)
	}
	if n := policies(anon); n != 1 {
		t.Fatalf("the anonymous volume %s left %d backup policies, want its one", anon, n)
	}
	t.Must("volume_backup.policy_update", map[string]any{"volumeName": anon, "policies": []any{}})
	if n := policies(anon); n != 0 {
		t.Fatalf("clearing the policies of the deleted volume %s left %d", anon, n)
	}
}

// TestContainerV3_AutoUpdateInclude switches the environment's auto-update
// mode to include (restored afterwards) and checks that
// container.set_auto_update now lists a container to enable it, and that
// it refuses a container whose updater label decides.
func TestContainerV3_AutoUpdateInclude(t *testing.T) {
	EachSurface(t, func(t *T) {
		pullTestImage(t)
		name := ctrName(t, "au")
		id := ctrStart(t, name, nil)
		labeledName := ctrName(t, "au-label")
		lid := ctrStart(t, labeledName, map[string]any{"labels": map[string]any{"arcane-mcp-e2e": runID, "com.getarcaneapp.arcane.updater": "false"}})
		t.T.Cleanup(func() { coreDropAutoUpdateExclusion(t, name) })

		// The label decides in either mode.
		if msg := t.MustFail("container.set_auto_update", map[string]any{"containerId": lid, "enabled": true}, false); !strings.Contains(msg, "label") {
			t.Fatalf("set_auto_update on a label-controlled container = %q", msg)
		}

		coreWithSetting(t, "autoUpdateMode", "include")
		got := t.Must("container.get", map[string]any{"containerId": id})
		if got["autoUpdateInclude"] != true || got["autoUpdateEnabled"] == true {
			t.Fatalf("container.get in include mode before listing: autoUpdateInclude=%v autoUpdateEnabled=%v", got["autoUpdateInclude"], got["autoUpdateEnabled"])
		}
		t.Must("container.set_auto_update", map[string]any{"containerId": id, "enabled": true})
		if v, _ := coreSetting(t, "autoUpdateExcludedContainers"); !strings.Contains(v, name) {
			t.Fatalf("include mode: autoUpdateExcludedContainers = %q after enabling %s", v, name)
		}
		if got = t.Must("container.get", map[string]any{"containerId": id}); got["autoUpdateEnabled"] != true {
			t.Fatalf("include mode: autoUpdateEnabled = %v after enabling", got["autoUpdateEnabled"])
		}
		t.Must("container.set_auto_update", map[string]any{"containerId": id, "enabled": false})
		if v, _ := coreSetting(t, "autoUpdateExcludedContainers"); strings.Contains(v, name) {
			t.Fatalf("include mode: autoUpdateExcludedContainers = %q after disabling %s", v, name)
		}
	})
}

// TestContainerV3_SwarmTaskHostnames runs a Swarm service whose tasks get a
// hostname of their own on the Swarm environment, and maps its task's
// container, a standalone container and an unknown ID with
// container.swarm_task_hostnames.
func TestContainerV3_SwarmTaskHostnames(t *testing.T) {
	EachSurfaceWith(t, Options{Env: Swarm}, func(t *T) {
		swarmPull(t, "busybox", "1.37")
		svcName := ctrName(t, "svc")
		hostname := ctrName(t, "host")
		created := t.Must("swarm_service.create", map[string]any{"spec": map[string]any{
			"Name":   svcName,
			"Labels": map[string]any{"arcane-mcp-e2e": runID},
			"TaskTemplate": map[string]any{
				"ContainerSpec": map[string]any{
					"Image":           swarmBusybox,
					"Hostname":        hostname,
					"Command":         []any{"sh", "-c", "trap 'exit 0' TERM; while true; do sleep 1; done"},
					"StopGracePeriod": 2_000_000_000,
				},
			},
			"Mode": map[string]any{"Replicated": map[string]any{"Replicas": 1}},
		}})
		svcID := Str(created, "id")
		if svcID == "" {
			t.Fatalf("swarm_service.create = %v", created)
		}
		t.Cleanup("swarm_service.delete", map[string]any{"serviceId": svcID})
		swarmWaitService(t, svcID, 1)

		var taskCtr string
		t.Eventually(60*time.Second, "the task container of "+svcName, func() bool {
			list := t.Must("container.list", map[string]any{"label": "com.docker.swarm.service.name=" + svcName, "status": "running", "limit": 10})
			if items := Items(list); len(items) == 1 {
				taskCtr = Str(items[0], "id")
			}
			return taskCtr != ""
		})
		standalone := ctrStart(t, ctrName(t, "plain"), nil)
		unknown := ctrName(t, "missing")

		got := t.Must("container.swarm_task_hostnames", map[string]any{"containerIds": []any{taskCtr, standalone, unknown, taskCtr}})
		if v, ok := got[taskCtr]; !ok || v != hostname {
			t.Fatalf("hostname of the task container = %v (present %v), want %q: %v", v, ok, hostname, got)
		}
		if v, ok := got[standalone]; !ok || v != "" {
			t.Fatalf("hostname of a standalone container = %v (present %v), want an empty string: %v", v, ok, got)
		}
		if _, ok := got[unknown]; ok {
			t.Fatalf("an unknown ID is in the answer: %v", got)
		}
	})
}
