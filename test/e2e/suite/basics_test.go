// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"slices"
	"strings"
	"testing"
	"time"
)

// testImage is small, has /bin/sh, and is pulled once per environment.
const testImage = "busybox:1.37"

func pullTestImage(t *T) {
	t.Helper()
	data := mustPull(t, map[string]any{"imageName": "busybox", "tag": "1.37"})
	if s := Str(data, "status"); s != "completed" {
		t.Fatalf("image.pull status = %q: %v", s, data)
	}
}

// TestContainer_Lifecycle drives a container from creation to deletion on
// every environment kind: local, direct agent and edge agent.
func TestContainer_Lifecycle(t *testing.T) {
	for _, env := range []Env{Local, Agent, Edge} {
		t.Run(env.Role, func(t *testing.T) {
			EachSurfaceWith(t, Options{Env: env}, func(t *T) { containerLifecycle(t, env) })
		})
	}
}

// containerLifecycle is TestContainer_Lifecycle on one environment.
func containerLifecycle(t *T, env Env) {
	pullTestImage(t)
	name := t.Name("ctr-" + env.Role)
	created := t.Must("container.create", map[string]any{
		"name":   name,
		"image":  testImage,
		"cmd":    []any{"sh", "-c", "trap 'exit 0' TERM; echo started-" + name + "; while true; do sleep 1; done"},
		"labels": map[string]any{"arcane-mcp-e2e": runID},
	})
	id := Str(created, "id")
	if id == "" {
		t.Fatalf("container.create returned no id: %v", created)
	}
	t.Cleanup("container.delete", map[string]any{"containerId": id, "force": true})

	t.Must("container.lifecycle", map[string]any{"action": "start", "containerId": id})
	got := t.Must("container.get", map[string]any{"containerId": id})
	if !strings.Contains(Str(got, "name"), name) {
		t.Fatalf("container.get name = %q, want %q", Str(got, "name"), name)
	}

	list := t.Must("container.list", map[string]any{"search": name})
	if FindItem(Items(list), "names", name) == nil {
		t.Fatalf("container.list does not show %s: %v", name, list)
	}

	t.Eventually(30*time.Second, "the container's first log line", func() bool {
		logs := t.Must("container.logs", map[string]any{"containerId": id, "tail": "10", "seconds": 2})
		return strings.Contains(Str(logs, "lines"), "started-"+name)
	})

	out := t.Must("container.exec", map[string]any{"containerId": id, "command": "echo hi-$((40+2)); exit 7"})
	if Str(out, "output") != "hi-42" || Str(out, "exitCode") != "7" {
		t.Fatalf("container.exec = %v", out)
	}

	// The sample is Docker's stats payload of this container.
	stats := t.Must("container.stats", map[string]any{"containerId": id})
	sample, _ := stats["sample"].(map[string]any)
	if sample == nil || (Str(sample, "id") != id && !strings.Contains(Str(sample, "name"), name)) || sample["memory_stats"] == nil || sample["cpu_stats"] == nil {
		t.Fatalf("container.stats sample of %s = %s", name, coreJSON(stats))
	}
	// docker top: the container's shell loop, whose command line carries
	// the scenario's name, is one of the processes.
	if procs := t.Must("container.processes", map[string]any{"containerId": id}); !strings.Contains(coreJSON(procs["processes"]), "started-"+name) || !slices.Contains(globalStrings(procs, "titles"), "PID") {
		t.Fatalf("container.processes of %s = %s", name, coreJSON(procs))
	}

	// The start above found the container running (create starts it): stop
	// it, start it, and stop it again so that start and restart each bring
	// a stopped container up.
	stop := func() {
		t.Must("container.lifecycle", map[string]any{"action": "stop", "containerId": id})
		if stopped := t.Must("container.get", map[string]any{"containerId": id}); Str(stopped, "state.running") != "false" {
			t.Fatalf("container %s still running after container.lifecycle stop: %s", name, Str(stopped, "state.status"))
		}
	}
	stop()
	t.Must("container.lifecycle", map[string]any{"action": "start", "containerId": id})
	if started := t.Must("container.get", map[string]any{"containerId": id}); Str(started, "state.running") != "true" {
		t.Fatalf("container %s not running after container.lifecycle start: %s", name, Str(started, "state.status"))
	}
	stop()
	t.Must("container.lifecycle", map[string]any{"action": "restart", "containerId": id})
	if restarted := t.Must("container.get", map[string]any{"containerId": id}); Str(restarted, "state.running") != "true" {
		t.Fatalf("container %s not running after container.lifecycle restart: %s", name, Str(restarted, "state.status"))
	}

	// Destructive: refused without confirm, then performed.
	msg := t.MustFail("container.delete", map[string]any{"containerId": id, "force": true}, false)
	if !strings.Contains(msg, "confirm") {
		t.Fatalf("unconfirmed delete message = %q", msg)
	}
	t.MustConfirm("container.delete", map[string]any{"containerId": id, "force": true})
	t.MustFail("container.get", map[string]any{"containerId": id}, false)
}

// TestServer_ReadOnlyBasics checks the instance-level read actions (the
// server.* reads are in server_v3_test.go).
func TestServer_ReadOnlyBasics(t *testing.T) {
	EachSurface(t, func(t *T) {
		envs := t.Must("environment.list", nil)
		if len(Items(envs)) < 4 {
			t.Fatalf("environment.list shows %d environments, want the estate's 4", len(Items(envs)))
		}
		t.Must("system.docker_info", nil)
		// A HEAD: the result is the status, there is no body.
		if h := t.Must("system.health", nil); Str(h, "status") != "ok" {
			t.Fatalf("system.health = %v", h)
		}
		t.Must("system.stats", nil)
		t.Must("auth.me", nil)
	})
}
