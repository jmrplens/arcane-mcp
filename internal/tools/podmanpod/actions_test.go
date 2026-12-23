// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package podmanpod_test

import (
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools/podmanpod"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// spec returns the podman_pod action id from the domain's own declarations.
func spec(t *testing.T, id string) *toolutil.ActionSpec {
	t.Helper()
	for _, s := range podmanpod.Specs() {
		if s.ID == id {
			return &s
		}
	}
	t.Fatalf("%s not declared", id)
	return nil
}

// d47 reports the first rune of s outside D47 text (printable ASCII, no
// semicolon), or -1.
func d47(s string) rune {
	for _, r := range s {
		if r < 0x20 || r > 0x7e || r == ';' {
			return r
		}
	}
	return -1
}

// TestDestructive_PodmanPodActions: which calls need confirmation on Arcane
// v3.2.1. delete removes the pod, its containers and their anonymous volumes
// (pkg/podman/pods.go PodRemove, seen live with a kube play emptyDir), and
// prune removes every stopped pod with no filter (PodPrune), so both always
// confirm. lifecycle confirms only for kill: stop is graceful and changes
// nothing on a pod that is not Running (that it ends a .kube unit whose last
// pod it stops is documented, not asked, unlike container.lifecycle's stop).
// create and the reads never confirm.
func TestDestructive_PodmanPodActions(t *testing.T) {
	pod := map[string]any{"podId": "p"}
	act := func(action string) map[string]any {
		return map[string]any{"podId": "p", "action": action}
	}
	cases := []struct {
		id   string
		args map[string]any
		want bool
	}{
		{podmanpod.ActionDelete, pod, true},
		{podmanpod.ActionDelete, map[string]any{"podId": "p", "force": true}, true},
		{podmanpod.ActionPrune, map[string]any{}, true},
		{podmanpod.ActionLifecycle, act("kill"), true},
		{podmanpod.ActionLifecycle, act(" Kill"), true},
		{podmanpod.ActionLifecycle, map[string]any{"podId": "p", "action": "kill", "signal": "SIGTERM"}, true},
		{podmanpod.ActionLifecycle, act("start"), false},
		{podmanpod.ActionLifecycle, act("stop"), false},
		{podmanpod.ActionLifecycle, map[string]any{"podId": "p", "action": "stop", "timeout": 5}, false},
		{podmanpod.ActionLifecycle, act("restart"), false},
		{podmanpod.ActionLifecycle, act("pause"), false},
		{podmanpod.ActionLifecycle, act("unpause"), false},
		{podmanpod.ActionCreate, map[string]any{"name": "web-pod"}, false},
		{podmanpod.ActionList, map[string]any{}, false},
		{podmanpod.ActionGet, pod, false},
		{podmanpod.ActionStats, map[string]any{"names": []any{"web-pod"}}, false},
		{podmanpod.ActionTop, pod, false},
	}
	for _, c := range cases {
		if got := spec(t, c.id).DestructiveFor(c.args); got != c.want {
			t.Errorf("%s %v destructive = %v, want %v", c.id, c.args, got, c.want)
		}
	}
	if !spec(t, podmanpod.ActionLifecycle).ConditionallyDestructive() {
		t.Errorf("%s should be destructive only for kill", podmanpod.ActionLifecycle)
	}
	for _, id := range []string{podmanpod.ActionDelete, podmanpod.ActionPrune} {
		if spec(t, id).ConditionallyDestructive() {
			t.Errorf("%s should be destructive on every call", id)
		}
	}
}

// TestConfirmNotes: what the user reads before approving each destructive
// call, none for a call that needs no confirmation, every note D47 text.
func TestConfirmNotes(t *testing.T) {
	cases := []struct {
		id   string
		args map[string]any
		want []string
	}{
		{podmanpod.ActionLifecycle, map[string]any{"podId": "p", "action": "kill"}, []string{"every running container of the pod, the infra container included", "SIGKILL unless signal names another", "no graceful shutdown", "created with --rm", "its stop runs podman kube down", "deletes the Podman secrets named like the Secrets it declares, or whose ID starts with such a name", "the claims, ConfigMaps and Secrets its Pod documents mount, or the single volume whose name starts with such a name when no volume has that name, data included"}},
		{podmanpod.ActionLifecycle, map[string]any{"podId": "p", "action": "stop"}, nil},
		{podmanpod.ActionLifecycle, map[string]any{"podId": "p", "action": "restart"}, nil},
		{podmanpod.ActionDelete, map[string]any{"podId": "p"}, []string{"every container in it", "anonymous volumes", "emptyDir", "Named volumes stay (except those a .kube quadlet's stop removes, below), and so do host paths", "With force=true running containers are stopped first", "or a delete removes the last of them", "with KubeDownForce=true in [Kube] also the volumes named like its PersistentVolumeClaims"}},
		{podmanpod.ActionPrune, map[string]any{}, []string{"Every stopped pod of the environment", "not only the pods this conversation created", "Arcane cannot filter the prune", "List the pods in state Exited or Stopped first"}},
		{podmanpod.ActionCreate, map[string]any{"name": "web-pod"}, nil},
	}
	for _, c := range cases {
		note := spec(t, c.id).ConfirmNoteFor(c.args)
		if len(c.want) == 0 {
			if note != "" {
				t.Errorf("%s %v note = %q, want none", c.id, c.args, note)
			}
			continue
		}
		for _, w := range c.want {
			if !strings.Contains(note, w) {
				t.Errorf("%s %v note lacks %q: %q", c.id, c.args, w, note)
			}
		}
		if r := d47(note); r >= 0 {
			t.Errorf("%s note has %q, outside D47 text", c.id, r)
		}
	}
}

// TestUsage_ArcaneV321 holds the usage notes to what Arcane v3.2.1 and the
// Podman 5.8 behind it do (internal/podman/children/pods/handler.go,
// service.go, helpers.go and module.go, pkg/podman/pods.go and client.go,
// pkg/authz/permissions.go:184-193), seen live on the estate's Podman
// environment, and away from the v3.0 permission names (podman:read,
// podman:pods) and the claim that delete refuses every running pod.
func TestUsage_ArcaneV321(t *testing.T) {
	cases := []struct {
		id   string
		want []string
		not  []string
	}{
		{podmanpod.ActionList, []string{"The starting point for every podId", "Created (never started), Running, Degraded", "Stopped (some exited, none running)", "Error (a container in an unknown state)", "search matches name, ID, status or a network name", "sort by name, status or created", "Needs podman-pods:list."}, nil},
		{podmanpod.ActionGet, []string{"sharedNamespaces", "isInfra", "An unknown pod answers 404", "Needs podman-pods:read."}, nil},
		{podmanpod.ActionCreate, []string{"with no container but its infra container", "A name already taken answers 409", "else 400", "Nothing runs until podman_pod.lifecycle start", "Needs podman-pods:create."}, nil},
		{podmanpod.ActionLifecycle, []string{"the infra container included", "Podman stops only a pod whose state is Running", "still reports completed", "only action that needs confirm=true", "answers 409", "turns Degraded", "--rm (autoRemove)", "once a stop or kill leaves none of the manifest's pods running", "and so is one a podman-kube@ unit runs", "for a .kube quadlet with KubeDownForce=true", "A stop does not ask for confirmation even then", "Needs podman-pods:start, stop, restart, pause (for pause and unpause) or kill, by action."}, []string{"quadlet .pod unit"}},
		{podmanpod.ActionDelete, []string{"only running container is the infra container is removed", "fails with 500 and nothing is removed", "anonymous volumes", "named volumes stay (except those a .kube quadlet's stop removes, below), and so do bind-mounted host paths", "its stop runs podman kube down", "A second call answers 404", "Needs podman-pods:delete."}, []string{"Volumes are kept", "refused unless force"}},
		{podmanpod.ActionPrune, []string{"Arcane sends Podman no filter", "whoever created them", "Exited (every container exited, killed ones included) or Stopped (some containers exited and none running, the others never started or paused)", "never started (Created)", "Arcane drops Podman's per-pod error", "Needs podman-pods:prune."}, []string{"Returns the removed pods"}},
		{podmanpod.ActionStats, []string{"comma-joined", "12-character short IDs", "shows -- in memUsage", "0.00% in cpu and mem", "no row", "An unknown name answers 404", "Needs podman-pods:read."}, []string{"for its usage"}},
		{podmanpod.ActionTop, []string{"pause process included", "empty titles and processes", "500 unknown descriptor", "Needs podman-pods:read."}, nil},
	}
	for _, c := range cases {
		s := spec(t, c.id)
		for _, w := range c.want {
			if !strings.Contains(s.Usage, w) {
				t.Errorf("%s usage lacks %q: %s", c.id, w, s.Usage)
			}
		}
		for _, n := range append(c.not, "podman:read", "podman:pods") {
			if strings.Contains(s.Usage, n) {
				t.Errorf("%s usage still says %q", c.id, n)
			}
		}
		if !strings.HasSuffix(s.Usage, "(where podman.status reports detected true), elsewhere 400 Podman was not detected on this environment.") {
			t.Errorf("%s usage does not end with the Podman-only sentence: %s", c.id, s.Usage)
		}
	}
}

// TestParamNotes_ArcaneV321 holds the parameter notes to Arcane's own
// checks and rewrites at v3.2.1 (helpers.go, service.go Create and Action,
// pkg/podman/pods.go PodAction).
func TestParamNotes_ArcaneV321(t *testing.T) {
	cases := []struct {
		id, param string
		want      []string
	}{
		{podmanpod.ActionCreate, "name", []string{"a letter or digit", "after trimming surrounding spaces, else 400", "answers 409"}},
		{podmanpod.ActionCreate, "memory", []string{"512m", "else 400 invalid size"}},
		{podmanpod.ActionCreate, "cpusetCpus", []string{"400 invalid cpuset"}},
		{podmanpod.ActionCreate, "blkioWeightDevices[].value", []string{"not a whole number from 0 to 65535", "leaves the 10 to 1000 range to Podman"}},
		{podmanpod.ActionCreate, "uidMap", []string{"CONTAINER:HOST:SIZE", "When gidMap is left out"}},
		{podmanpod.ActionCreate, "gpus", []string{"nvidia.com/gpu=ITEM"}},
		{podmanpod.ActionCreate, "networkOptions", []string{"drops them when neither networkMode nor networks is set"}},
		{podmanpod.ActionCreate, "networks", []string{"Arcane uses networkMode bridge", "keep the last one"}},
		{podmanpod.ActionCreate, "volumes[].source", []string{"no slash or backslash is a named volume", "refused with a 400"}},
		{podmanpod.ActionCreate, "pid", []string{"ns:PATH joins the namespace at that path"}},
		{podmanpod.ActionCreate, "sharedNamespaces", []string{"Left out, Podman shares ipc, net and uts"}},
		{podmanpod.ActionLifecycle, "timeout", []string{"for action stop only", "10 seconds"}},
		{podmanpod.ActionLifecycle, "signal", []string{"Arcane drops it for every other action", "SIGKILL", "500 invalid signal"}},
		{podmanpod.ActionDelete, "force", []string{"running and paused containers", "other than the infra container"}},
		{podmanpod.ActionStats, "names", []string{"`podman_pod.list`", "fails the whole call with 404"}},
		{podmanpod.ActionTop, "psArgs", []string{"format descriptors joined by commas", "USER, PID, PPID"}},
		{podmanpod.ActionGet, "podId", []string{"`podman_pod.list`", "answers 404"}},
	}
	for _, c := range cases {
		note := spec(t, c.id).ParamNotes[c.param].Description
		for _, w := range c.want {
			if !strings.Contains(note, w) {
				t.Errorf("%s %s note lacks %q: %s", c.id, c.param, w, note)
			}
		}
	}
}

// TestServedText_D47: every text the overlay writes is printable ASCII
// without a semicolon.
func TestServedText_D47(t *testing.T) {
	for _, s := range podmanpod.Specs() {
		texts := []string{s.Usage, s.NoNextSteps, s.Description}
		texts = append(texts, s.NextSteps...)
		for _, n := range s.ParamNotes {
			texts = append(texts, n.Description)
		}
		if s.ConfirmNote != nil {
			texts = append(texts, s.ConfirmNote.Text)
		}
		for _, text := range texts {
			if r := d47(text); r >= 0 {
				t.Errorf("%s has %q outside D47 text in %q", s.ID, r, text)
			}
		}
	}
}
