// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"encoding/base64"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestSwarm_ServicesConfigsSecrets drives a replicated service that mounts a
// swarm config and a swarm secret through its whole life: create, list, get,
// tasks (per service, per node, cluster-wide), logs, scale, update, redeploy
// with action rollback and delete; and the configs and secrets it uses: create, list, get,
// delete (refused while in use). The service is pinned to the leader by a
// placement constraint: throwaway nodes of other scenarios would otherwise
// take its tasks, and an update that keeps the digest makes Arcane v3.2.1
// send a spec without Placement, on which dockerd 28's swarmkit can panic
// when the service had none (test/e2e/README.md, estate gotchas).
func TestSwarm_ServicesConfigsSecrets(t *testing.T) {
	EachSurfaceWith(t, Options{Env: Swarm}, func(t *T) {
		swarmPull(t, "busybox", "1.37")
		labels := map[string]any{"arcane-mcp-e2e": runID}

		cfgID, cfgName := swarmConfigLifecycle(t, labels)
		secID, secName := swarmSecretLifecycle(t, labels)
		cfgText, secValue := "hello-"+cfgName, "s3cret-"+runID // what the helpers stored

		// ---- service ----
		svcName := t.Name("svc")
		created := t.Must("swarm_service.create", map[string]any{"spec": map[string]any{
			"Name":   svcName,
			"Labels": map[string]any{"arcane-mcp-e2e": runID, "rev": "1"},
			"TaskTemplate": map[string]any{
				"ContainerSpec": map[string]any{
					"Image": swarmBusybox,
					"Command": []any{
						"sh", "-c",
						"echo cfg=$(cat /etc/mcp.cfg) secbytes=$(wc -c < /run/secrets/mcp) rev=$REV; trap 'exit 0' TERM; while true; do sleep 1; done",
					},
					"Env": []any{"REV=1"},
					// Durations are integer nanoseconds, as Docker returns
					// them.
					"StopGracePeriod": 5_000_000_000,
					"Configs": []any{map[string]any{
						"ConfigID": cfgID, "ConfigName": cfgName,
						"File": map[string]any{"Name": "/etc/mcp.cfg", "UID": "0", "GID": "0", "Mode": 0o444},
					}},
					"Secrets": []any{map[string]any{
						"SecretID": secID, "SecretName": secName,
						"File": map[string]any{"Name": "mcp", "UID": "0", "GID": "0", "Mode": 0o400},
					}},
				},
				"RestartPolicy": map[string]any{"Condition": "any", "Delay": 1_000_000_000},
				"Placement":     map[string]any{"Constraints": []any{"node.id==" + Str(swarmManager(t), "id")}},
			},
			"Mode": map[string]any{"Replicated": map[string]any{"Replicas": 1}},
		}})
		svcID := Str(created, "id")
		if svcID == "" {
			t.Fatalf("swarm_service.create = %v", created)
		}
		if full := t.Must("swarm_service.get", map[string]any{"serviceId": svcID}); swarmNum(full, "spec.TaskTemplate.ContainerSpec.StopGracePeriod") != 5_000_000_000 ||
			swarmNum(full, "spec.TaskTemplate.RestartPolicy.Delay") != 1_000_000_000 {
			t.Fatalf("swarm_service.create durations not kept: %v", full["spec"])
		}
		t.Cleanup("swarm_service.delete", map[string]any{"serviceId": svcID})

		list := t.Must("swarm_service.list", map[string]any{"search": svcName})
		item := swarmItem(t, list, "id", svcID)
		if Str(item, "name") != svcName || Str(item, "mode") != "replicated" || swarmNum(item, "replicas") != 1 {
			t.Fatalf("swarm_service.list item = %v", item)
		}
		swarmWaitService(t, svcID, 1)

		t.Eventually(60*time.Second, "the service's first log line", func() bool {
			logs := t.Must("swarm_service.logs", map[string]any{"serviceId": svcName, "tail": "20", "seconds": 3})
			text := Str(logs, "lines")
			return strings.Contains(text, "cfg="+cfgText) && strings.Contains(text, "secbytes="+strconv.Itoa(len(secValue))) && strings.Contains(text, "rev=1")
		})

		swarmServiceTasks(t, svcID, svcName)

		// A config in use cannot be removed.
		t.MustFail("swarm_config.delete", map[string]any{"configId": cfgID}, true)
		t.MustFail("swarm_secret.delete", map[string]any{"secretId": secID}, true)

		swarmServiceScaleUpdateRollback(t, svcID)

		// ---- delete ----
		t.MustFail("swarm_service.delete", map[string]any{"serviceId": svcID}, false) // needs confirm
		t.MustConfirm("swarm_service.delete", map[string]any{"serviceId": svcID})
		t.MustFail("swarm_service.get", map[string]any{"serviceId": svcID}, false)
		if l := t.Must("swarm_service.list", map[string]any{"search": svcName}); FindItem(Items(l), "id", svcID) != nil {
			t.Fatalf("deleted service still listed: %v", l)
		}

		// Now unused, the config and the secret go too.
		t.Eventually(60*time.Second, "the config to be released by the removed tasks", func() bool {
			return !t.Attempt("swarm_config.delete", map[string]any{"configId": cfgID}, true).IsError
		})
		t.MustFail("swarm_config.get", map[string]any{"configId": cfgID}, false)
		t.Eventually(60*time.Second, "the secret to be released by the removed tasks", func() bool {
			return !t.Attempt("swarm_secret.delete", map[string]any{"secretId": secID}, true).IsError
		})
		t.MustFail("swarm_secret.get", map[string]any{"secretId": secID}, false)
	})
}

// swarmServiceScaleUpdateRollback scales the service to two replicas,
// updates it with the spec as read back plus a new label and env, and rolls
// it back to the previous spec.
func swarmServiceScaleUpdateRollback(t *T, svcID string) {
	// ---- scale ----
	t.MustConfirm("swarm_service.scale", map[string]any{"serviceId": svcID, "replicas": 2})
	if got := t.Must("swarm_service.get", map[string]any{"serviceId": svcID}); swarmNum(got, "spec.Mode.Replicated.Replicas") != 2 {
		t.Fatalf("after scale spec = %v", got["spec"])
	}
	swarmWaitService(t, svcID, 2)

	// ---- update: the spec as read back, with a new label and env ----
	cur := t.Must("swarm_service.get", map[string]any{"serviceId": svcID})
	spec := swarmMap(cur, "spec")
	specLabels, cs := swarmMap(spec, "Labels"), swarmMap(spec, "TaskTemplate.ContainerSpec")
	if specLabels == nil || cs == nil {
		t.Fatalf("swarm_service.get spec has no Labels or ContainerSpec: %v", cur["spec"])
	}
	specLabels["rev"] = "2"
	cs["Env"] = []any{"REV=2"}
	t.MustConfirm("swarm_service.update", map[string]any{
		"serviceId": svcID, "version": swarmNum(cur, "version.Index"), "spec": spec,
	})
	t.Eventually(90*time.Second, "the update to complete", func() bool {
		g := t.Must("swarm_service.get", map[string]any{"serviceId": svcID})
		return Str(g, "spec.Labels.rev") == "2" && (Str(g, "updateStatus.State") == "completed" || Str(g, "updateStatus.State") == "")
	})
	t.Eventually(60*time.Second, "a log line of the updated tasks", func() bool {
		logs := t.Must("swarm_service.logs", map[string]any{"serviceId": svcID, "tail": "20", "seconds": 2})
		return strings.Contains(Str(logs, "lines"), "rev=2")
	})
	// A stale version is refused.
	t.MustFail("swarm_service.update", map[string]any{
		"serviceId": svcID, "version": swarmNum(cur, "version.Index"), "spec": spec,
	}, true)

	// ---- rollback to the previous spec ----
	t.MustConfirm("swarm_service.redeploy", map[string]any{"serviceId": svcID, "action": "rollback"})
	t.Eventually(90*time.Second, "the rollback to restore rev=1", func() bool {
		g := t.Must("swarm_service.get", map[string]any{"serviceId": svcID})
		env, _ := swarmMap(g, "spec.TaskTemplate.ContainerSpec")["Env"].([]any)
		return Str(g, "spec.Labels.rev") == "1" && len(env) == 1 && env[0] == "REV=1" &&
			strings.HasPrefix(Str(g, "updateStatus.State"), "rollback_completed")
	})
	swarmWaitService(t, svcID, 2)
}

// swarmServiceTasks finds the service's task per service, per node and
// cluster-wide.
func swarmServiceTasks(t *T, svcID, svcName string) {
	tasks := t.Must("swarm_service.tasks", map[string]any{"serviceId": svcID})
	if len(Items(tasks)) == 0 {
		t.Fatalf("swarm_service.tasks = %v", tasks)
	}
	task := Items(tasks)[0]
	taskID, nodeID := Str(task, "id"), Str(task, "nodeId")
	if Str(task, "serviceId") != svcID || nodeID == "" {
		t.Fatalf("service task = %v", task)
	}
	swarmItem(t, t.Must("swarm_node.tasks", map[string]any{"nodeId": nodeID, "search": svcName, "limit": 100}), "id", taskID)
	swarmItem(t, t.Must("swarm_task.list", map[string]any{"search": svcName, "limit": 100}), "id", taskID)
}

// swarmConfigLifecycle creates a swarm config, reads it back by ID and name,
// pages and searches the list and replaces its labels; it returns the
// config's ID and name.
func swarmConfigLifecycle(t *T, labels map[string]any) (cfgID, cfgName string) {
	// ---- config ----
	cfgName = t.Name("cfg")
	cfgText := "hello-" + cfgName
	cfg := t.Must("swarm_config.create", map[string]any{"spec": map[string]any{
		"Name": cfgName, "Labels": labels, "Data": base64.StdEncoding.EncodeToString([]byte(cfgText)),
	}})
	cfgID = Str(cfg, "id")
	if cfgID == "" || Str(cfg, "spec.Name") != cfgName {
		t.Fatalf("swarm_config.create = %v", cfg)
	}
	t.Cleanup("swarm_config.delete", map[string]any{"configId": cfgID})
	// Searched by name: an unfiltered first page can miss it on a swarm
	// that holds other scenarios' configs.
	swarmItem(t, t.Must("swarm_config.list", map[string]any{"search": cfgName}), "id", cfgID)
	got := t.Must("swarm_config.get", map[string]any{"configId": cfgName}) // by name
	if Str(got, "id") != cfgID || Str(got, "spec.Data") != base64.StdEncoding.EncodeToString([]byte(cfgText)) {
		t.Fatalf("swarm_config.get = %v", got)
	}
	// The list pages and searches, and labels can be replaced (the data
	// stays immutable).
	swarmItem(t, t.Must("swarm_config.list", map[string]any{"search": cfgName, "limit": 5}), "id", cfgID)
	cfgLabels := map[string]any{"arcane-mcp-e2e": runID, "rev": "2"}
	upd := t.Must("swarm_config.update", map[string]any{"configId": cfgID, "version": swarmNum(got, "version.Index"), "labels": cfgLabels})
	if Str(upd, "spec.Labels.rev") != "2" || Str(upd, "spec.Data") != Str(got, "spec.Data") {
		t.Fatalf("swarm_config.update = %v", upd)
	}
	t.MustFail("swarm_config.update", map[string]any{"configId": cfgID, "version": swarmNum(got, "version.Index"), "labels": cfgLabels}, false) // stale version
	return cfgID, cfgName
}

// swarmSecretLifecycle creates a swarm secret, checks that its value is never
// read back, pages and searches the list and replaces its labels; it returns
// the secret's ID and name.
func swarmSecretLifecycle(t *T, labels map[string]any) (secID, secName string) {
	// ---- secret ----
	secName = t.Name("sec")
	secValue := "s3cret-" + runID
	sec := t.Must("swarm_secret.create", map[string]any{"spec": map[string]any{
		"Name": secName, "Labels": labels, "Data": base64.StdEncoding.EncodeToString([]byte(secValue)),
	}})
	secID = Str(sec, "id")
	if secID == "" || Str(sec, "spec.Name") != secName {
		t.Fatalf("swarm_secret.create = %v", sec)
	}
	t.Cleanup("swarm_secret.delete", map[string]any{"secretId": secID})
	swarmItem(t, t.Must("swarm_secret.list", map[string]any{"search": secName}), "id", secID)
	got := t.Must("swarm_secret.get", map[string]any{"secretId": secID})
	if Str(got, "spec.Name") != secName || Str(got, "spec.Labels.arcane-mcp-e2e") != runID {
		t.Fatalf("swarm_secret.get = %v", got)
	}
	if Str(got, "spec.Data") != "" {
		t.Fatalf("swarm_secret.get exposes the secret's data: %v", got)
	}
	swarmItem(t, t.Must("swarm_secret.list", map[string]any{"search": secName, "limit": 5}), "id", secID)
	updSec := t.Must("swarm_secret.update", map[string]any{"secretId": secID, "version": swarmNum(got, "version.Index"), "labels": map[string]any{"arcane-mcp-e2e": runID, "rev": "2"}})
	if Str(updSec, "spec.Labels.rev") != "2" || Str(updSec, "spec.Name") != secName {
		t.Fatalf("swarm_secret.update = %v", updSec)
	}
	return secID, secName
}
