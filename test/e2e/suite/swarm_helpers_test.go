// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/internal/surfacecall"
)

// Helpers shared by the swarm_* scenarios. They run against the estate's
// Swarm environment (a single-node Swarm manager behind a tunnel agent),
// which no other group uses, or against daemons of a scenario's own started
// there (startSwarmNode).

const swarmBusybox = "busybox:1.37"

// swarmStreamCut is how a pull through the Swarm agent occasionally ends:
// "stream interrupted: unexpected EOF" after the first event (seen once in
// four runs, with the image already present). It is arcane-mcp's reading
// of Arcane's pull stream that breaks, a fault of the system under test, so
// only swarmPull retries it, where it was seen: pullWait does not.
var swarmStreamCut = regexp.MustCompile(`stream interrupted: unexpected EOF`)

// swarmPullWait is pullWait, and two retries, 2 seconds apart, of a pull
// whose stream was cut (swarmStreamCut).
func swarmPullWait(text string, n int) (time.Duration, bool) {
	if d, ok := pullWait(text, n); ok {
		return d, true
	}
	if n < 2 && swarmStreamCut.MatchString(text) {
		return 2 * time.Second, true
	}
	return 0, false
}

// swarmPull pulls repo:tag into the Swarm environment and fails unless the
// pull completed, retrying a registry's rate limit or a dropped connection
// (pullWait) and a cut stream (swarmPullWait).
func swarmPull(t *T, repo, tag string) {
	t.Helper()
	params := map[string]any{"imageName": repo, "tag": tag}
	res := pullRetrying(t, repo+":"+tag, swarmPullWait, func() *surfacecall.Result {
		return t.Attempt("image.pull", params, false)
	})
	if res.IsError || Str(res.Data, "status") != "completed" {
		t.Fatalf("image.pull %s:%s failed: %s", repo, tag, res.Text)
	}
}

// swarmItem finds an item whose field equals value, or fails.
func swarmItem(t *T, data map[string]any, field, value string) map[string]any {
	t.Helper()
	it := FindItem(Items(data), field, value)
	if it == nil {
		t.Fatalf("no item with %s=%q in %.2000s", field, value, coreRaw(data))
	}
	return it
}

// swarmManager returns the estate's Swarm manager node (the only node that is
// a manager when the scenarios start) as listed by swarm_node.list.
func swarmManager(t *T) map[string]any {
	t.Helper()
	nodes := t.Must("swarm_node.list", map[string]any{"limit": 100})
	for _, n := range Items(nodes) {
		if Str(n, "role") == "manager" && Str(n, "managerStatus") == "leader" {
			return n
		}
	}
	t.Fatalf("swarm_node.list shows no leader: %v", nodes)
	return nil
}

// swarmNum reads a numeric field by dotted path as an int64 (-1 when absent).
func swarmNum(data map[string]any, path string) int64 {
	var cur any = data
	for p := range strings.SplitSeq(path, ".") {
		m, ok := cur.(map[string]any)
		if !ok {
			return -1
		}
		cur = m[p]
	}
	switch v := cur.(type) {
	case float64:
		return int64(v)
	case json.Number:
		n, _ := v.Int64()
		return n
	case int64:
		return v
	case int:
		return int64(v)
	}
	return -1
}

// swarmMap reads an object field by dotted path.
func swarmMap(data map[string]any, path string) map[string]any {
	var cur any = data
	for p := range strings.SplitSeq(path, ".") {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur = m[p]
	}
	m, _ := cur.(map[string]any)
	return m
}

// swarmWaitService waits until the service has want running tasks.
func swarmWaitService(t *T, serviceID string, want int) {
	t.Helper()
	t.Eventually(90*time.Second, fmt.Sprintf("%d running task(s) of %s", want, serviceID), func() bool {
		tasks := t.Must("swarm_service.tasks", map[string]any{"serviceId": serviceID, "limit": 100})
		running := 0
		for _, task := range Items(tasks) {
			if Str(task, "currentState") == "running" && Str(task, "desiredState") == "running" {
				running++
			}
		}
		return running == want
	})
}

// swarmNode is a throwaway Docker daemon (docker:28-dind) running as a
// privileged container on the Swarm daemon, with an Arcane tunnel agent of
// its own in front of it, enrolled on manager a as an environment. It is
// what the multi-node scenarios init, join, promote, demote, bind and
// remove, without ever touching the estate's own environments or its swarm.
type swarmNode struct {
	ContainerID string // dind container (in the Swarm environment)
	Hostname    string // its Docker hostname (first 12 characters of the ID)
	EnvID       string // the Arcane environment of its agent
}

// startSwarmNode builds a swarmNode on t's environment (the Swarm one),
// named mcpe2e-swarm_node-<run>-<label>-*, or returns nil when its daemon
// image was missing and its pull from mirror.gcr.io could not reach the
// registry (scenarioDind, excused off CI): the caller ends its test then. Everything is removed in Cleanups, the
// daemon with its volumes, so no swarm state outlives the test.
//
// The daemon's API is published on a port of the Swarm daemon's own, and
// the agent runs on that daemon's host network with DOCKER_HOST pointing
// at it, ARCANE_PORT and ARCANE_ACTOR_PORT of its own (two host-network
// agents collide on 3551 otherwise), its data on tmpfs and
// ARCANE_MANAGER_API_URL set (the enrollment token names
// http://localhost:13552, which the agent cannot reach). Daemons sit on the
// Swarm daemon's default bridge and reach each other there (advertise
// eth0); their own bridge and pools are moved off 172.16/12 so that the
// outer bridge's route is not shadowed.
func startSwarmNode(t *T, label string) *swarmNode {
	t.Helper()
	image, ok := scenarioDind(t.T, t)
	if !ok {
		return nil
	}
	// up.sh loads the agent image into the daemon (estateHas). Should it be
	// missing, it is pulled: swarmPull retries the Swarm agent's
	// interrupted streams, and the image goes when t ends (without force:
	// one another container uses stays).
	const agentRepo = "ghcr.io/getarcaneapp/agent"
	if !estateHas(t, "", agentRepo, estate.ArcaneVersion) {
		swarmPull(t, agentRepo, estate.ArcaneVersion)
		if id := pv3ImageID(t, "", agentRepo, estate.ArcaneVersion); id != "" {
			t.Cleanup("image.delete", map[string]any{"imageId": id})
		}
	}
	name := fmt.Sprintf("mcpe2e-swarm_node-%s-%s", runID, label)
	// Ports of the Swarm daemon, below Linux's ephemeral range and clear of
	// the other scenarios' daemons and agents.
	dockerPort := 33000 + rand.IntN(1000)
	agentPort := 34000 + 2*rand.IntN(900)

	created := t.Call("container.create", map[string]any{
		"name":       name + "-daemon",
		"image":      image,
		"privileged": true,
		"env":        []any{"DOCKER_TLS_CERTDIR="},
		"cmd": []any{
			"--host=unix:///var/run/docker.sock", "--host=tcp://0.0.0.0:2375", "--tls=false",
			"--bip=10.233.0.1/24", "--default-address-pool", "base=10.234.0.0/16,size=24",
		},
		"ports": map[string]any{"2375": strconv.Itoa(dockerPort)},
		// The estate's trust store, so that the daemon's own pulls work on
		// a TLS-intercepting network too (TestCore_ImagePatch).
		"hostConfig": map[string]any{"binds": []any{corePatchCA + ":" + corePatchCA + ":ro"}},
		"labels":     map[string]any{"arcane-mcp-e2e": runID},
	}, false)
	dindID := Str(created.Data, "id")
	if created.IsError || len(dindID) < 12 {
		t.Fatalf("container.create (swarm node %s daemon): %s", label, created.Text)
	}
	t.Cleanup("container.delete", map[string]any{"containerId": dindID, "force": true, "volumes": true})
	swarmWaitDind(t, dindID)

	// The environment comes first: its enrollment token is minted for it.
	env := t.Call("environment.create", map[string]any{"name": name + "-agent"}, false)
	envID := Str(env.Data, "id")
	if env.IsError || envID == "" {
		t.Fatalf("environment.create (swarm node %s): %s", label, env.Text)
	}
	t.Cleanup("environment.delete", map[string]any{"environmentId": envID})
	snip := t.Call("environment.deployment_snippets", map[string]any{"environmentId": envID}, false)
	token := Str(snip.Data, "enrollmentToken")
	if snip.IsError || token == "" {
		t.Fatalf("environment.deployment_snippets (swarm node %s): %s", label, snip.Text)
	}
	agent := t.Call("container.create", map[string]any{
		"name":  name + "-agent",
		"image": "ghcr.io/getarcaneapp/agent:" + estate.ArcaneVersion,
		"env": []any{
			"ARCANE_AGENT=true", "ARCANE_AGENT_TOKEN=" + token, "ARCANE_MANAGER_API_URL=http://arcane-a:3552",
			"ARCANE_ANALYTICS_ENABLED=false", "ARCANE_UPDATE_CHECK_ENABLED=false",
			fmt.Sprintf("DOCKER_HOST=tcp://127.0.0.1:%d", dockerPort),
			fmt.Sprintf("ARCANE_PORT=%d", agentPort), fmt.Sprintf("ARCANE_ACTOR_PORT=%d", agentPort+1),
		},
		"labels": map[string]any{"arcane-mcp-e2e": runID},
		"hostConfig": map[string]any{
			"networkMode": "host",
			"mounts": []any{
				map[string]any{"type": "tmpfs", "source": "", "target": "/app/data"},
				map[string]any{"type": "tmpfs", "source": "", "target": "/tmp"},
			},
		},
	}, false)
	agentID := Str(agent.Data, "id")
	if agent.IsError || agentID == "" {
		t.Fatalf("container.create (swarm node %s agent): %s", label, agent.Text)
	}
	t.Cleanup("container.delete", map[string]any{"containerId": agentID, "force": true, "volumes": true})
	deadline := time.Now().Add(90 * time.Second)
	for {
		got := t.Call("environment.get", map[string]any{"environmentId": envID}, false)
		if !got.IsError && Str(got.Data, "status") == "online" && Str(got.Data, "connected") == "true" {
			break
		}
		if time.Now().After(deadline) {
			logs := t.Call("container.logs", map[string]any{"containerId": agentID, "tail": "30"}, false)
			t.Fatalf("the agent of swarm node %s did not come online: %s\nagent logs: %s", label, got.Text, logs.Text)
		}
		time.Sleep(time.Second)
	}
	return &swarmNode{ContainerID: dindID, Hostname: dindID[:12], EnvID: envID}
}

// swarmWaitDind waits until the dind container's daemon answers.
func swarmWaitDind(t *T, containerID string) {
	t.Helper()
	t.Eventually(60*time.Second, "the throwaway Docker daemon to start", func() bool {
		res := t.Call("container.exec", map[string]any{"containerId": containerID, "command": "docker info --format '{{.ServerVersion}}'"}, false)
		return !res.IsError && Str(res.Data, "exitCode") == "0" && Str(res.Data, "output") != ""
	})
}
