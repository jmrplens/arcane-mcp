// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"
	"testing"
)

// Scenarios of the podman domain on Arcane v3.2.1 (status, info, kube
// play / generate / down, auto-update). They run on the estate's Podman
// environment (Podman 5.8 with systemd, the agent beside it), which the
// podman_pod and podman_quadlet scenarios share: everything is named
// pmPrefix+label and every assertion is about this surface's own pods,
// containers, secrets and volumes.

// pmPrefix is the name prefix of this run and surface's resources,
// mcpe2e-podman-<run>-<surface>-.
func pmPrefix(t *T) string {
	return fmt.Sprintf("mcpe2e-podman-%s-%s-", runID, t.Surface[:3])
}

// pmHostPort is the host port of the pod the kube scenario publishes, one
// per surface (inside the Podman leg's own network namespace).
func pmHostPort(t *T) int {
	return map[string]int{"dynamic": 18471, "meta": 18472, "individual": 18473}[t.Surface]
}

// pmPodYAML is a pod with one app container, main, running busybox's
// sleep, which publishes containerPort 8080 on hostPort.
func pmPodYAML(name string, hostPort int) string {
	return "apiVersion: v1\nkind: Pod\nmetadata:\n  name: " + name + "\n  labels:\n    arcane-mcp-e2e: " + runID +
		"\nspec:\n  containers:\n  - name: main\n    image: " + podmanBusybox +
		"\n    command: [\"sleep\", \"3600\"]\n    ports:\n    - containerPort: 8080\n      hostPort: " + strconv.Itoa(hostPort) + "\n"
}

// pmBundleYAML is a Secret, a PersistentVolumeClaim and a Deployment whose
// pod mounts the claim: Podman plays the Deployment as one pod named
// <deploy>-pod.
func pmBundleYAML(deploy, secret, claim string) string {
	token := base64.StdEncoding.EncodeToString([]byte("token-" + runID))
	return "apiVersion: v1\nkind: Secret\nmetadata:\n  name: " + secret + "\ntype: Opaque\ndata:\n  token: " + token + "\n" +
		"---\napiVersion: v1\nkind: PersistentVolumeClaim\nmetadata:\n  name: " + claim +
		"\nspec:\n  accessModes: [ReadWriteOnce]\n  resources:\n    requests:\n      storage: 1Mi\n" +
		"---\napiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: " + deploy + "\n  labels:\n    app: " + deploy +
		"\nspec:\n  selector:\n    matchLabels:\n      app: " + deploy + "\n  template:\n    metadata:\n      labels:\n        app: " + deploy +
		"\n        arcane-mcp-e2e: " + runID + "\n    spec:\n      containers:\n      - name: main\n        image: " + podmanBusybox +
		"\n        command: [\"sleep\", \"3600\"]\n        volumeMounts:\n        - name: data\n          mountPath: /data\n" +
		"      volumes:\n      - name: data\n        persistentVolumeClaim:\n          claimName: " + claim + "\n"
}

// pmWantFail runs an action that must fail and checks that the error
// holds every one of wants.
func pmWantFail(t *T, id string, params map[string]any, confirm bool, wants ...string) {
	t.Helper()
	msg := t.MustFail(id, params, confirm)
	for _, w := range wants {
		if !strings.Contains(msg, w) {
			t.Fatalf("%s(%v) confirm=%v = %q, want it to hold %q", id, params, confirm, msg, w)
		}
	}
}

// pmIDs is the id of every entry of a kube_down report list.
func pmIDs(data map[string]any, key string) []string {
	var ids []string
	for _, e := range platformList(data, key) {
		ids = append(ids, Str(e, "id"))
	}
	return ids
}

// pmSecretListed reports whether podman_secret.list lists the secret name.
func pmSecretListed(t *T, name string) bool {
	t.Helper()
	for _, it := range Items(t.Must("podman_secret.list", map[string]any{"search": name})) {
		if Str(it, "spec.name") == name {
			return true
		}
	}
	return false
}

// pmSecretID is the ID podman_secret.list gives the secret name, "" when
// it lists none.
func pmSecretID(t *T, name string) string {
	t.Helper()
	for _, it := range Items(t.Must("podman_secret.list", map[string]any{"search": name})) {
		if Str(it, "spec.name") == name {
			return Str(it, "id")
		}
	}
	return ""
}

// TestPodman_V3Engine reads podman.status and podman.info on the Podman
// environment and on a Docker one: status answers on both (detected or
// not), info and every other Podman route refuse the Docker environment.
func TestPodman_V3Engine(t *testing.T) {
	EachSurfaceWith(t, Options{Env: Podman}, func(t *T) {
		st := t.Must("podman.status", nil)
		if st["detected"] != true || !strings.HasPrefix(Str(st, "version"), "5.8") || Str(st, "apiVersion") == "" ||
			st["quadletsSupported"] != true || st["quadletAppsSupported"] != false || st["rootless"] != false ||
			Str(st, "autoUpdateMode") != "systemd" || st["systemdAvailable"] != true || Str(st, "systemdScope") != "system" ||
			Str(st, "podCount") == "" || Str(st, "reason") != "" {
			t.Fatalf("podman.status on the Podman environment = %s", coreJSON(st))
		}
		info := t.Must("podman.info", nil)
		registries, _ := info["registries"].(map[string]any)
		if Str(info, "version.version") != Str(st, "version") || Str(info, "host.arch") == "" ||
			Str(info, "store.graphDriverName") != "overlay" || Str(info, "store.graphRoot") != "/var/lib/containers/storage" ||
			Str(info, "host.security.rootless") != "false" || pmLen(registries, "search") < 1 {
			t.Fatalf("podman.info on the Podman environment = %.2000s", coreJSON(info))
		}
		pmDockerRefusals(t)
	})
}

// pmLen is the length of the array at data[key], -1 when it is not one.
func pmLen(data map[string]any, key string) int {
	if a, ok := data[key].([]any); ok {
		return len(a)
	}
	return -1
}

// pmDockerRefusals runs the podman actions on a Docker environment: status
// says Podman is not there (a success), every other action is refused with
// Arcane's 400 before anything reaches an engine.
func pmDockerRefusals(t *T) {
	docker := map[string]any{"environmentId": "0"}
	ds := t.Must("podman.status", docker)
	if ds["detected"] != false || Str(ds, "autoUpdateMode") != "unavailable" || Str(ds, "podCount") != "0" || Str(ds, "version") != "" {
		t.Fatalf("podman.status on the Docker environment = %s", coreJSON(ds))
	}
	pmWantFail(t, "podman.info", docker, false, "not detected")
	yaml := pmPodYAML(pmPrefix(t)+"docker", pmHostPort(t))
	pmWantFail(t, "podman.kube_play", map[string]any{"environmentId": "0", "yaml": yaml}, true, "not detected")
	pmWantFail(t, "podman.kube_generate", map[string]any{"environmentId": "0", "names": []any{pmPrefix(t) + "docker"}}, false, "not detected")
	pmWantFail(t, "podman.kube_down", map[string]any{"environmentId": "0", "yaml": yaml}, true, "not detected")
	pmWantFail(t, "podman.auto_update_run", docker, true, "not detected")
}

// TestPodman_V3Kube plays a pod from Kubernetes YAML (refused without
// confirm, as every kube_play is, then played; again: refused by Podman
// without replace, then a new pod with replace), generates YAML back from
// it in every way Podman 5.8 allows (and the ways it refuses), tears it
// down (refused without confirm), then plays a Secret, a claim and a
// Deployment unstarted over a Podman secret of the same name, which the
// play replaces (also when a later document fails), and checks what kube
// down removes without force and with it.
func TestPodman_V3Kube(t *testing.T) {
	EachSurfaceWith(t, Options{Env: Podman}, func(t *T) {
		pmKubePod(t)
		pmKubeBundle(t)
	})
}

// pmKubePod is the pod half of TestPodman_V3Kube.
func pmKubePod(t *T) {
	pod := pmPrefix(t) + "kube"
	yaml := pmPodYAML(pod, pmHostPort(t))
	podID := pmKubePlay(t, pod, yaml)
	pmKubeGenerate(t, pod)
	pmKubeDown(t, pod, podID, yaml)
}

// pmKubePlayAsks is the start of kube_play's ConfirmNote: the server does
// not inspect the manifest, so every call asks.
const pmKubePlayAsks = "This server does not inspect the manifest, so every podman.kube_play asks."

// pmKubePlay plays the pod (refused without confirm, then confirmed),
// checks it runs, is refused a second play, refuses replace without
// confirm and replaces it with confirm. It returns the new pod's ID.
func pmKubePlay(t *T, pod, yaml string) string {
	// A plain pod without replace asks too, and the refusal names no
	// condition: nothing reached Podman, so the pod does not exist.
	pmWantFail(t, "podman.kube_play", map[string]any{"yaml": yaml}, false,
		"podman.kube_play is destructive (", pmKubePlayAsks)
	pmWantFail(t, "podman_pod.get", map[string]any{"podId": pod}, false, pod)
	played := t.MustConfirm("podman.kube_play", map[string]any{"yaml": yaml})
	t.Cleanup("podman.kube_down", map[string]any{"yaml": yaml})
	pods := platformList(played, "pods")
	if len(pods) != 1 || Str(pods[0], "id") == "" || pmLen(pods[0], "containers") != 1 || len(platformList(pods[0], "containerErrors")) != 0 {
		t.Fatalf("podman.kube_play = %s", coreJSON(played))
	}
	firstID := Str(pods[0], "id")
	got := t.Must("podman_pod.get", map[string]any{"podId": pod})
	if Str(got, "id") != firstID || Str(got, "state") != "Running" || FindItem(platformList(got, "containers"), "name", pod+"-main") == nil {
		t.Fatalf("podman_pod.get after kube_play = %.2000s", coreJSON(got))
	}
	if n := platformNum(t.Must("podman.status", nil), "podCount"); n < 1 {
		t.Fatalf("podman.status podCount = %v with this surface's pod running", n)
	}
	// Without networks the pod joins Podman's kube network, created if
	// missing (shared: never removed here).
	if FindItem(Items(t.Must("network.list", map[string]any{"search": "podman-default-kube-network"})), "name", "podman-default-kube-network") == nil {
		t.Fatal("network.list on the Podman environment lacks podman-default-kube-network after a kube play")
	}

	// The same names again without replace, confirmed: Podman refuses
	// (name in use). replace=true is refused without confirm with the
	// ConfirmNote, and the pod is untouched; with confirm a new pod.
	pmWantFail(t, "podman.kube_play", map[string]any{"yaml": yaml}, true, pod)
	pmWantFail(t, "podman.kube_play", map[string]any{"yaml": yaml, "replace": true}, false,
		"podman.kube_play is destructive (", "With replace=true every pod and container that already holds a name of the manifest is force-removed first")
	if id := Str(t.Must("podman_pod.get", map[string]any{"podId": pod}), "id"); id != firstID {
		t.Fatalf("a refused replace changed the pod: %s, was %s", id, firstID)
	}
	replayed := t.MustConfirm("podman.kube_play", map[string]any{"yaml": yaml, "replace": true})
	rp := platformList(replayed, "pods")
	if len(rp) != 1 || Str(rp[0], "id") == "" || Str(rp[0], "id") == firstID {
		t.Fatalf("podman.kube_play replace=true = %s (first pod %s)", coreJSON(replayed), firstID)
	}
	return Str(rp[0], "id")
}

// pmKubeGenerate writes YAML from the pod: a Pod by default, a Deployment
// by type, a Service beside it with service=true (the pod publishes a
// host port), and three inputs that are refused.
func pmKubeGenerate(t *T, pod string) {
	gen := Str(t.Must("podman.kube_generate", map[string]any{"names": []any{pod}}), "yaml")
	if !strings.Contains(gen, "kind: Pod") || !strings.Contains(gen, "name: "+pod) || !strings.Contains(gen, podmanBusybox) {
		t.Fatalf("podman.kube_generate = %s", gen)
	}
	if dep := Str(t.Must("podman.kube_generate", map[string]any{"names": []any{pod}, "type": "deployment"}), "yaml"); !strings.Contains(dep, "kind: Deployment") {
		t.Fatalf("podman.kube_generate type deployment = %s", dep)
	}
	svc := Str(t.Must("podman.kube_generate", map[string]any{"names": []any{pod}, "service": true}), "yaml")
	if !strings.Contains(svc, "kind: Service") || !strings.Contains(svc, "type: NodePort") || !strings.Contains(svc, "kind: Pod") {
		t.Fatalf("podman.kube_generate service=true = %s", svc)
	}
	// Refused: type service, which left Arcane's kinds in v3.4.0 (the
	// schema refuses it before the call), and by Podman a container of a
	// pod and a name that is nothing.
	pmWantFail(t, "podman.kube_generate", map[string]any{"names": []any{pod}, "type": "service"}, false, "type", "daemonset")
	pmWantFail(t, "podman.kube_generate", map[string]any{"names": []any{pod + "-main"}}, false, "associated with pod")
	pmWantFail(t, "podman.kube_generate", map[string]any{"names": []any{pmPrefix(t) + "nothing"}}, false, pmPrefix(t)+"nothing")
}

// pmKubeDown tears the pod down: always destructive, so refused without
// confirm with the ConfirmNote (the pod stays), then the pod is stopped
// and removed, and a second down finds nothing to report.
func pmKubeDown(t *T, pod, podID, yaml string) {
	pmWantFail(t, "podman.kube_down", map[string]any{"yaml": yaml}, false,
		"Every pod the manifest names is force-removed with its containers")
	if id := Str(t.Must("podman_pod.get", map[string]any{"podId": pod}), "id"); id != podID {
		t.Fatalf("a refused kube_down changed the pod: %s, want %s", id, podID)
	}
	down := t.MustConfirm("podman.kube_down", map[string]any{"yaml": yaml})
	if rm := pmIDs(down, "rmReport"); len(rm) != 1 || rm[0] != podID {
		t.Fatalf("podman.kube_down rmReport = %s, want [%s]", coreJSON(down), podID)
	}
	if st := pmIDs(down, "stopReport"); len(st) != 1 || st[0] != podID {
		t.Fatalf("podman.kube_down stopReport = %s, want [%s]", coreJSON(down), podID)
	}
	pmWantFail(t, "podman_pod.get", map[string]any{"podId": pod}, false, pod)
	// Names that match nothing: Podman skips them, nothing to report.
	none := t.MustConfirm("podman.kube_down", map[string]any{"yaml": yaml})
	if len(platformList(none, "rmReport")) != 0 || len(platformList(none, "stopReport")) != 0 {
		t.Fatalf("podman.kube_down of a manifest naming nothing = %s", coreJSON(none))
	}
}

// pmKubeBundle is the Secret, claim and Deployment half of
// TestPodman_V3Kube.
func pmKubeBundle(t *T) {
	pfx := pmPrefix(t)
	deploy, secret, claim := pfx+"deploy", pfx+"secret", pfx+"claim"
	pod := deploy + "-pod"
	yaml := pmBundleYAML(deploy, secret, claim)
	oldID, replacedID := pmKubeSecretReplaced(t, secret, yaml)

	played := t.MustConfirm("podman.kube_play", map[string]any{"yaml": yaml, "start": false})
	t.Cleanup("podman.kube_down", map[string]any{"yaml": yaml, "force": true})
	t.Cleanup("volume.delete", map[string]any{"volumeName": claim, "force": true})
	pods := platformList(played, "pods")
	if len(pods) != 1 || Str(pods[0], "id") == "" || FindItem(platformList(played, "volumes"), "name", claim) == nil {
		t.Fatalf("podman.kube_play of the bundle = %s", coreJSON(played))
	}
	podID := Str(pods[0], "id")
	// start=false: the Deployment's one pod, <deploy>-pod, created and not
	// running, its container <pod>-main.
	got := t.Must("podman_pod.get", map[string]any{"podId": pod})
	if Str(got, "id") != podID || Str(got, "state") != "Created" || FindItem(platformList(got, "containers"), "name", pod+"-main") == nil {
		t.Fatalf("podman_pod.get of the unstarted Deployment pod = %.2000s", coreJSON(got))
	}
	// The confirmed play replaced the secret again, as its note says.
	if id := pmSecretID(t, secret); id == "" || id == replacedID || id == oldID {
		t.Fatalf("podman.kube_play left the secret %s as %q (before: %q, first: %q), want the manifest's", secret, id, replacedID, oldID)
	}
	if FindItem(Items(t.Must("volume.list", map[string]any{"search": claim, "limit": 100})), "name", claim) == nil {
		t.Fatalf("volume.list lacks the manifest's claim %s", claim)
	}
	if g := Str(t.Must("podman.kube_generate", map[string]any{"names": []any{claim}}), "yaml"); !strings.Contains(g, "kind: PersistentVolumeClaim") || !strings.Contains(g, "name: "+claim) {
		t.Fatalf("podman.kube_generate of a volume = %s", g)
	}
	pmKubeBundleDown(t, yaml, pod, podID, secret, claim)
}

// pmKubeSecretReplaced puts a Podman secret under the name of the
// bundle's Secret, shows that an unconfirmed kube_play leaves it alone and
// that a confirmed play which fails after its Secret has replaced it. It
// returns the first secret's ID and the replaced one's.
func pmKubeSecretReplaced(t *T, secret, yaml string) (oldID, replacedID string) {
	pfx := pmPrefix(t)
	// A Podman secret already holds the name of the manifest's Secret.
	oldID = Str(t.Must("podman_secret.create", map[string]any{"name": secret, "data": "old-" + runID}), "id")
	psDrop(t, secret)
	if oldID == "" || pmSecretID(t, secret) != oldID {
		t.Fatalf("podman_secret.create %s = %q, not the listed secret", secret, oldID)
	}
	// Every kube_play asks: without confirm it is refused before it
	// reaches Podman, with the note that the secret would be replaced,
	// and the stored secret is untouched.
	pmWantFail(t, "podman.kube_play", map[string]any{"yaml": yaml, "start": false}, false,
		"podman.kube_play is destructive (", pmKubePlayAsks, "is deleted and replaced by the manifest's, with or without replace")
	if id := pmSecretID(t, secret); id != oldID {
		t.Fatalf("an unconfirmed podman.kube_play changed the secret %s: %q, was %q", secret, id, oldID)
	}
	// Podman plays the Secret before the Pod and keeps it when the Pod,
	// whose spec is not an object, fails (Podman v5.8.0 play.go: kinds
	// sorted, then each document decoded as it is played): the call fails,
	// no pod is made, and the stored secret is already replaced.
	failing := "apiVersion: v1\nkind: Pod\nmetadata:\n  name: " + pfx + "broken\nspec: broken\n---\n" +
		"apiVersion: v1\nkind: Secret\nmetadata:\n  name: " + secret + "\ntype: Opaque\nstringData:\n  token: failed-" + runID + "\n"
	pmWantFail(t, "podman.kube_play", map[string]any{"yaml": failing, "start": false}, true)
	pmWantFail(t, "podman_pod.get", map[string]any{"podId": pfx + "broken"}, false, pfx+"broken")
	replacedID = pmSecretID(t, secret)
	if replacedID == "" || replacedID == oldID {
		t.Fatalf("a podman.kube_play that failed after its Secret left the secret %s as %q (was %q), want it replaced", secret, replacedID, oldID)
	}
	return oldID, replacedID
}

// pmKubeBundleDown takes the bundle down: without force the pod and the
// secret go and the volume stays, with force the volume goes too.
func pmKubeBundleDown(t *T, yaml, pod, podID, secret, claim string) {
	// Without force: the pod and the secret go, the volume stays.
	down := t.MustConfirm("podman.kube_down", map[string]any{"yaml": yaml})
	if rm := pmIDs(down, "rmReport"); len(rm) != 1 || rm[0] != podID {
		t.Fatalf("podman.kube_down rmReport = %s, want [%s]", coreJSON(down), podID)
	}
	pmWantFail(t, "podman_pod.get", map[string]any{"podId": pod}, false, pod)
	if pmSecretListed(t, secret) {
		t.Fatalf("podman.kube_down without force left the secret %s", secret)
	}
	if Str(t.Must("volume.get", map[string]any{"volumeName": claim}), "name") != claim {
		t.Fatalf("podman.kube_down without force removed the volume %s", claim)
	}
	// With force the volume goes too.
	t.MustConfirm("podman.kube_down", map[string]any{"yaml": yaml, "force": true})
	if FindItem(Items(t.Must("volume.list", map[string]any{"search": claim, "limit": 100})), "name", claim) != nil {
		t.Fatalf("podman.kube_down force=true left the volume %s", claim)
	}
}

// TestPodman_V3AutoUpdate runs podman auto-update on the Podman
// environment, where Podman 5.8 runs it through podman-auto-update.service:
// refused without confirm (with the ConfirmNote), a dry run and every
// option refused by Arcane below Podman 6.2, then a real run that waits
// for the unit. No container of the estate carries an auto-update label,
// so the run updates nothing (the stock unit's image prune removes only
// dangling images).
func TestPodman_V3AutoUpdate(t *testing.T) {
	EachSurfaceWith(t, Options{Env: Podman}, func(t *T) {
		pmWantFail(t, "podman.auto_update_run", nil, false,
			"destructive when dryRun is false", "Every container of the host with an auto-update label is considered")
		pmWantFail(t, "podman.auto_update_run", map[string]any{"dryRun": true}, false, "dry run requires Podman 6.2 or later")
		for _, opt := range []map[string]any{
			{"filters": map[string]any{"label": []any{"arcane-mcp-e2e=" + runID}}},
			{"rollback": false},
			{"tlsVerify": true},
		} {
			pmWantFail(t, "podman.auto_update_run", opt, true, "require Podman 6.2 or later")
		}
		up := t.MustConfirm("podman.auto_update_run", nil)
		if Str(up, "mode") != "systemd" || pmLen(up, "reports") != 0 || pmLen(up, "errors") != 0 ||
			Str(up, "unit.name") != "podman-auto-update.service" || Str(up, "unit.activeState") == "activating" || Str(up, "unit.activeState") == "failed" {
			t.Fatalf("podman.auto_update_run = %s", coreJSON(up))
		}
	})
}
