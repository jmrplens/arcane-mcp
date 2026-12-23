// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package podman_test

import (
	"context"
	"maps"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/podman"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

const (
	podmanEnv = "6952e9d5-0409-4e75-8617-36a99f793b71"
	kubeYAML  = "apiVersion: v1\nkind: Pod\nmetadata:\n  name: web\n"

	autoUpdateNote = "Every container of the host with an auto-update label is considered, not only those this conversation created (filters narrows that on Podman 6.2 or later), and each one with a newer image is restarted on it. Through the systemd unit (Podman before 6.2) the stock unit also prunes every dangling image of the host."
	kubePlayNote   = "This server does not inspect the manifest, so every podman.kube_play asks. A Podman secret named like a Secret the manifest declares, or whose ID starts with that name, is deleted and replaced by the manifest's, with or without replace and whoever created it (an immutable one is kept and the call fails). With replace=true every pod and container that already holds a name of the manifest is force-removed first, running or not and whoever created it. Podman plays Secrets and volumes before the pods and keeps what it played when a later document fails, so a call that fails may still have replaced secrets and pods."
	kubeSecretYAML = "apiVersion: v1\nkind: Secret\nmetadata:\n  name: db-token\ntype: Opaque\ndata:\n  token: c2VjcmV0\n---\n" + kubeYAML
	kubeDownNote   = "Every pod the manifest names is force-removed with its containers, whoever created it, and every Podman secret named like a Secret the manifest declares, or whose ID starts with such a name, is removed even without force."
)

func spec(t *testing.T, id string) *toolutil.ActionSpec {
	t.Helper()
	for _, s := range podman.Specs() {
		if s.ID == id {
			return &s
		}
	}
	t.Fatalf("%s not declared", id)
	return nil
}

// The reads never ask for confirmation and carry no note, whatever the
// arguments: kube_generate only writes YAML from what exists.
func TestReads_NeverDestructive(t *testing.T) {
	for id, args := range map[string]map[string]any{
		podman.ActionStatus:       {"environmentId": podmanEnv},
		podman.ActionInfo:         {"environmentId": podmanEnv},
		podman.ActionKubeGenerate: {"environmentId": podmanEnv, "names": []any{"web"}, "type": "deployment", "service": true},
	} {
		s := spec(t, id)
		if s.Mutating || s.Destructive || !s.Idempotent {
			t.Errorf("%s Mutating=%v Destructive=%v Idempotent=%v, want a read", id, s.Mutating, s.Destructive, s.Idempotent)
		}
		if s.DestructiveWhen != nil || s.ConfirmNote != nil {
			t.Errorf("%s has DestructiveWhen=%v ConfirmNote=%v, want none", id, s.DestructiveWhen, s.ConfirmNote)
		}
		if s.DestructiveFor(args) || s.ConfirmNoteFor(args) != "" {
			t.Errorf("%s DestructiveFor=%v ConfirmNoteFor=%q, want false and none", id, s.DestructiveFor(args), s.ConfirmNoteFor(args))
		}
	}
}

// podman.auto_update_run is destructive unless it is a dry run, and its
// note says that every labeled container of the host is in scope.
// podman.kube_play and podman.kube_down always are: kube_play replaces the
// Podman secret named like a Secret of the manifest whatever replace says,
// and this server does not inspect the manifest (D10).
func TestDestructiveClassification(t *testing.T) {
	for _, tc := range []struct {
		id   string
		args map[string]any
		want bool
		note string
	}{
		{podman.ActionAutoUpdateRun, map[string]any{}, true, autoUpdateNote},
		{podman.ActionAutoUpdateRun, map[string]any{"dryRun": false, "filters": map[string]any{"label": []any{"app=web"}}}, true, autoUpdateNote},
		{podman.ActionAutoUpdateRun, map[string]any{"dryRun": true}, false, ""},
		{podman.ActionKubePlay, map[string]any{"yaml": kubeYAML}, true, kubePlayNote},
		{podman.ActionKubePlay, map[string]any{"yaml": kubeYAML, "replace": false, "start": false}, true, kubePlayNote},
		{podman.ActionKubePlay, map[string]any{"yaml": kubeYAML, "replace": true}, true, kubePlayNote},
		{podman.ActionKubePlay, map[string]any{"yaml": kubeSecretYAML}, true, kubePlayNote},
		{podman.ActionKubePlay, map[string]any{"yaml": "kind: [\n"}, true, kubePlayNote},
		{podman.ActionKubePlay, map[string]any{}, true, kubePlayNote},
		{podman.ActionKubeDown, map[string]any{"yaml": kubeYAML}, true, kubeDownNote},
		{podman.ActionKubeDown, map[string]any{"yaml": kubeYAML, "force": true}, true, kubeDownNote},
	} {
		s := spec(t, tc.id)
		if !s.Mutating || !s.Destructive {
			t.Errorf("%s Mutating=%v Destructive=%v, want both true", tc.id, s.Mutating, s.Destructive)
		}
		if got := s.DestructiveFor(tc.args); got != tc.want {
			t.Errorf("%s DestructiveFor(%v) = %v, want %v", tc.id, tc.args, got, tc.want)
		}
		if got := s.ConfirmNoteFor(tc.args); got != tc.note {
			t.Errorf("%s ConfirmNoteFor(%v) = %q, want %q", tc.id, tc.args, got, tc.note)
		}
	}
	for _, id := range []string{podman.ActionKubePlay, podman.ActionKubeDown} {
		if s := spec(t, id); s.DestructiveWhen != nil {
			t.Errorf("%s DestructiveWhen = %v, want none (always destructive)", id, s.DestructiveWhen)
		}
	}
}

// An unconfirmed podman.kube_play is refused whatever its manifest and
// replace say, a plain Pod without replace included, with the note that
// tells the approver what any play can replace. The refusal names no
// condition, since there is none to meet.
func TestKubePlay_AlwaysRefusedUnconfirmed(t *testing.T) {
	all, err := tools.AllSpecs()
	if err != nil {
		t.Fatal(err)
	}
	var s *toolutil.ActionSpec
	for i := range all {
		if all[i].ID == podman.ActionKubePlay {
			s = &all[i]
		}
	}
	if s == nil {
		t.Fatal("podman.kube_play not in the catalog")
	}
	if got := s.DestructiveWhenText(); got != "" {
		t.Errorf("DestructiveWhenText = %q, want none", got)
	}
	for _, extra := range []map[string]any{
		{"yaml": kubeYAML},
		{"yaml": kubeYAML, "replace": false, "start": false},
		{"yaml": kubeSecretYAML},
		{"yaml": kubeSecretYAML, "replace": true},
		{"yaml": "kind: [\n"},
	} {
		args := map[string]any{"environmentId": podmanEnv}
		maps.Copy(args, extra)
		res := toolutil.Dispatch(context.Background(), &toolutil.Deps{}, toolutil.Policy{}, toolutil.Call{Spec: s, Args: args})
		text := ""
		if len(res.Content) > 0 {
			if c, ok := res.Content[0].(*mcp.TextContent); ok {
				text = c.Text
			}
		}
		if !res.IsError || !strings.HasPrefix(text, "podman.kube_play is destructive (") || !strings.Contains(text, kubePlayNote) || strings.Contains(text, "destructive when") {
			t.Errorf("refusal for %v = %q, want the unconditional refusal with the note", extra, text)
		}
	}
}

// The sentences that hold what Arcane v3.2.1 does (internal/podman
// module.go, handler.go, service.go, children/kube, pkg/podman, and
// Podman's own play, generate and auto-update code).
func TestUsage_V321Notes(t *testing.T) {
	for id, wants := range map[string][]string{
		podman.ActionStatus: {
			// Status fills PodCount, SystemdScope and Reason (service.go:83-114).
			"detected, version, apiVersion, rootless, podCount",
			"systemdScope (system, or user for rootless Podman)",
			"When the engine is Podman but its libpod API cannot be reached, detected is false too and reason says why (those actions then fail with 503)",
			"on a Docker engine detected is false, autoUpdateMode unavailable and podCount 0",
			"Arcane keeps a detection for 30 seconds",
			"Needs podman:read.",
		},
		podman.ActionInfo: {
			"400 'Podman was not detected on this environment' on a Docker engine",
			"503 when Podman's libpod API cannot be reached",
			"Needs podman:read.",
		},
		podman.ActionAutoUpdateRun: {
			"How depends on autoUpdateMode in podman.status",
			"updated: true, false, pending, failed or rolled back",
			"authfile is sent too but Podman's endpoint ignores it",
			"Arcane starts podman-auto-update.service and waits for it to finish",
			"'podman-auto-update.service failed: ' and the unit's subState",
			"The stock unit then runs podman image prune -f, which removes every dangling image of the host, and no notification is sent",
			"unavailable: 409",
			"Arcane records the run in its event log",
			"Needs podman:autoupdate.",
		},
		podman.ActionKubePlay: {
			"replace=true first force-removes the pods and containers that already hold the manifest's names, running or not",
			// playKubeSecret deletes the same-named secret before storing
			// (play.go:1840-1890), and an immutable one fails the call.
			"Podman first deletes the secret already found under that name (or whose ID starts with it), with or without replace (an immutable one is kept and the call fails)",
			"Every call needs confirm=true, whatever its arguments: this server does not inspect the manifest",
			// splitMultiDocYAML decodes every document before anything is
			// played (play.go:1546-1597), sortKubeKinds (:1612-1630), the
			// play loop (:323-482), no undo in the libpod handler
			// (kube.go:213-217).
			"Podman first decodes every document in full and reads its kind, so YAML that does not parse, or a kind it cannot read, fails the call before anything is played",
			"Secrets, PersistentVolumeClaims and the other kinds before Pods, Deployments, DaemonSets and Jobs, decoding each into its kind's fields as it plays it, and does not undo what it played when a later document fails",
			"a Deployment, DaemonSet or Job makes one pod named after it with -pod appended",
			"each container is named after its pod and its own name joined by a dash",
			"pods (id, containers, initContainers, logs, containerErrors)",
			"Arcane records a podman.kube.play event",
			"Needs podman-kube:create.",
		},
		podman.ActionKubeDown: {
			"a Deployment, DaemonSet or Job by its name with -pod appended), whoever created them",
			// PlayKubeDown: SecretRm by name or ID prefix (play.go:1813),
			// volumes from Pod documents and claims only (:1711-1767).
			"removes the Podman secrets named like the documents of kind Secret the YAML declares, or whose ID starts with such a name, with or without force",
			"the volumes named like its PersistentVolumeClaims and like the claims, ConfigMaps and Secrets its Pod documents mount (Podman does not read the volumes of a Deployment, DaemonSet or Job template)",
			// VolumeRm (abi/volumes.go:71-72) resolves each name with
			// LookupVolume, which falls back to the only volume whose name
			// starts with it (sqlite_state.go:2219-2243).
			"Job template), or the single volume whose name starts with such a name when no volume has that name.",
			"Arcane records a podman.kube.down event",
			"Needs podman-kube:delete.",
		},
		podman.ActionKubeGenerate: {
			"a container that belongs to a pod being refused",
			"Needs podman-kube:read.",
		},
	} {
		s := spec(t, id)
		for _, want := range wants {
			if !strings.Contains(s.Usage, want) {
				t.Errorf("%s usage lacks %q", id, want)
			}
		}
	}
	for path, want := range map[string]string{
		"replace":  "Force-remove the pods and containers that already hold the manifest's names, running or not",
		"networks": "Podman puts every pod that does not use hostNetwork on its podman-default-kube-network",
	} {
		if got := spec(t, podman.ActionKubePlay).ParamNotes[path].Description; !strings.Contains(got, want) {
			t.Errorf("podman.kube_play %s note %q lacks %q", path, got, want)
		}
	}
	if got := spec(t, podman.ActionKubeDown).ParamNotes["yaml"].Description; !strings.Contains(got, "by its name with -pod appended") {
		t.Errorf("podman.kube_down yaml note %q lacks the derived pod name", got)
	}
	if got := spec(t, podman.ActionKubeDown).ParamNotes["force"].Description; !strings.Contains(got, "each found by its exact name or, when no volume has it, as the single volume whose name starts with it") {
		t.Errorf("podman.kube_down force note %q lacks the volume prefix lookup", got)
	}
}

// On v3.2.1 detected false is also the answer of a Podman engine whose
// libpod API is out of reach (service.go:83-90): the next step tells the two
// apart by reason, and kube_down is said to keep volumes without force.
func TestNextSteps_V321Notes(t *testing.T) {
	for id, wants := range map[string][]string{
		podman.ActionStatus: {
			"When detected is false and reason is empty, the engine is not Podman and the podman actions fail with 400",
			"When reason is set, the engine is Podman but Arcane cannot reach its libpod API, and the podman actions answer 503",
		},
		podman.ActionKubePlay: {
			"stops and removes its pods and Secrets (with force, its volumes too)",
		},
	} {
		joined := strings.Join(spec(t, id).NextSteps, "\n")
		for _, want := range wants {
			if !strings.Contains(joined, want) {
				t.Errorf("%s next steps lack %q", id, want)
			}
		}
	}
	if got := spec(t, podman.ActionKubePlay).ParamNotes["yaml"].Description; !strings.Contains(got, "stop and remove its pods and Secrets (with force, its volumes too)") {
		t.Errorf("podman.kube_play yaml note %q does not say what kube_down removes", got)
	}
}

// No earlier claim stays: the v2 permission name, the notification sent in
// every mode, the always-200 status, the default network, detected false as
// a sure sign of Docker, kube_down removing everything kube_play made, and
// kube_play asking only with replace or for a manifest a check reads.
func TestUsage_NoStaleClaims(t *testing.T) {
	for _, stale := range []string{"podman:kube.", "Always answers 200", "Sends Arcane's update notifications for containers it updated", "instead of Podman's default network", "the pod names kube play derived", "v2.17", "When detected is false the engine is Docker", "remove what it created", "removes what this call created", "only that needs confirm", "Only true needs confirm", "true needs confirm", "cannot be read as kube documents", "the check", "reads every document before it plays any"} {
		for _, s := range podman.Specs() {
			if strings.Contains(s.Usage, stale) {
				t.Errorf("%s usage still says %q", s.ID, stale)
			}
			for _, step := range s.NextSteps {
				if strings.Contains(step, stale) {
					t.Errorf("%s next step still says %q", s.ID, stale)
				}
			}
			for name, p := range s.ParamNotes {
				if strings.Contains(p.Description, stale) {
					t.Errorf("%s %s still says %q", s.ID, name, stale)
				}
			}
		}
	}
}

// Served text (D47): printable ASCII without a semicolon.
func TestServedText_PrintableASCII(t *testing.T) {
	for _, s := range podman.Specs() {
		texts := append([]string{s.Usage, s.Description, s.Title}, s.NextSteps...)
		texts = append(texts, s.Aliases...)
		if s.ConfirmNote != nil {
			texts = append(texts, s.ConfirmNote.Text)
		}
		for _, p := range s.ParamNotes {
			texts = append(texts, p.Description)
		}
		for _, text := range texts {
			for _, r := range text {
				if r < 0x20 || r > 0x7e || r == ';' {
					t.Errorf("%s served text has %q: %q", s.ID, r, text)
					break
				}
			}
		}
	}
}
