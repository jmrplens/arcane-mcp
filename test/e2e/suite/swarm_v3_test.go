// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"encoding/json"
	"fmt"
	"maps"
	"math/rand/v2"
	"strconv"
	"strings"
	"testing"
	"time"
)

// swv3Node is one Docker daemon of TestSwarmV3_PrivateSwarm: a
// docker:28-dind container on the estate's Swarm daemon behind a tunnel
// agent of the test's own.
type swv3Node struct {
	label string // p (the manager) or w (the worker)
	ctr   string // the dind container's ID on the Swarm daemon
	host  string // its hostname, the swarm node's hostname
	env   string // the agent environment's ID
}

// swv3Fixture is the private swarm's two daemons, shared by every surface.
type swv3Fixture struct {
	p, w swv3Node
}

// swv3Want fails t unless msg holds every one of wants.
func swv3Want(t *T, what, msg string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(msg, w) {
			t.Fatalf("%s: %q lacks %q", what, msg, w)
		}
	}
}

// swv3IsList reports whether v is a JSON array.
func swv3IsList(v any) bool {
	_, ok := v.([]any)
	return ok
}

// swv3On returns args with environmentId set to envID.
func swv3On(envID string, args map[string]any) map[string]any {
	out := map[string]any{"environmentId": envID}
	maps.Copy(out, args)
	return out
}

// swv3Clone deep-copies a JSON object.
func swv3Clone(t *T, v any) map[string]any {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err = json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// swv3Start runs the private swarm's two daemons and their agents, or
// returns nil when an image pull was excused (pv3Pull). Everything goes
// when t ends: the daemons are deleted with their volumes, so no swarm
// state outlives the test.
func swv3Start(t *testing.T) *swv3Fixture {
	t.Helper()
	h := newT(t, "dynamic", Options{Env: Swarm})
	image, ok := scenarioDind(t, h)
	if !ok {
		return nil
	}
	if !pv3Pull(t, h, "", "ghcr.io/getarcaneapp/agent", estate.ArcaneVersion, true) {
		return nil
	}
	port := 40600 + 2*rand.IntN(400)
	agentPort := 51000 + 4*rand.IntN(1000)
	fx := &swv3Fixture{
		p: swv3Daemon(t, h, image, "p", port, 241),
		w: swv3Daemon(t, h, image, "w", port+1, 243),
	}
	for _, n := range []*swv3Node{&fx.p, &fx.w} {
		swv3WaitDaemon(h, n.ctr)
	}
	fx.p.env = swv3Agent(t, h, "p", port, agentPort)
	fx.w.env = swv3Agent(t, h, "w", port+1, agentPort+2)
	return fx
}

// swv3Daemon creates a dind daemon on the Swarm daemon, its API published
// on port, its bridge and local pools in 10.<net>.0.0/24 and
// 10.<net+1>.0.0/16, clear of the outer daemon's 172.16.0.0/12 networks.
func swv3Daemon(t *testing.T, h *T, image, label string, port, net int) swv3Node {
	t.Helper()
	created := h.Call("container.create", map[string]any{
		"name":       fmt.Sprintf("mcpe2e-swarm-%s-%s-daemon", runID, label),
		"image":      image,
		"privileged": true,
		"env":        []any{"DOCKER_TLS_CERTDIR="},
		"cmd": []any{
			"--host=unix:///var/run/docker.sock", "--host=tcp://0.0.0.0:2375", "--tls=false",
			fmt.Sprintf("--bip=10.%d.0.1/24", net), "--default-address-pool", fmt.Sprintf("base=10.%d.0.0/16,size=24", net+1),
		},
		"ports":  map[string]any{"2375": strconv.Itoa(port)},
		"labels": map[string]any{"arcane-mcp-e2e": runID},
	}, false)
	id := Str(created.Data, "id")
	if created.IsError || len(id) < 12 {
		t.Fatalf("container.create (swarm daemon %s): %s", label, created.Text)
	}
	h.Cleanup("container.delete", map[string]any{"containerId": id, "force": true, "volumes": true})
	return swv3Node{label: label, ctr: id, host: id[:12]}
}

// swv3WaitDaemon waits until the dind container's daemon answers.
func swv3WaitDaemon(h *T, ctr string) {
	h.Helper()
	h.Eventually(90*time.Second, "the private Docker daemon to start", func() bool {
		return swv3LocalState(h, ctr) != ""
	})
}

// swv3LocalState is the dind daemon's own swarm state (inactive, pending,
// active, locked), "" while it does not answer.
func swv3LocalState(h *T, ctr string) string {
	h.Helper()
	res := h.Call("container.exec", map[string]any{"containerId": ctr, "command": "docker info --format '{{.Swarm.LocalNodeState}}'"}, false)
	if res.IsError || Str(res.Data, "exitCode") != "0" {
		return ""
	}
	return strings.TrimSpace(Str(res.Data, "output"))
}

// swv3Agent enrolls an agent environment for the daemon published on
// dockerPort, its Arcane agent on the Swarm daemon's host network with
// ports of its own (port and port+1) and its data on tmpfs, and returns the
// environment's ID once it is online.
func swv3Agent(t *testing.T, h *T, label string, dockerPort, port int) string {
	t.Helper()
	name := fmt.Sprintf("mcpe2e-swarm-%s-%s-agent", runID, label)
	env := h.Call("environment.create", map[string]any{"name": name}, false)
	envID := Str(env.Data, "id")
	if env.IsError || envID == "" {
		t.Fatalf("environment.create: %s", env.Text)
	}
	h.Cleanup("environment.delete", map[string]any{"environmentId": envID})
	snip := h.Call("environment.deployment_snippets", map[string]any{"environmentId": envID}, false)
	token := Str(snip.Data, "enrollmentToken")
	if snip.IsError || token == "" {
		t.Fatalf("environment.deployment_snippets: %s", snip.Text)
	}
	ctr := h.Call("container.create", map[string]any{
		"name":  name,
		"image": "ghcr.io/getarcaneapp/agent:" + estate.ArcaneVersion,
		"env": []any{
			"ARCANE_AGENT=true", "ARCANE_AGENT_TOKEN=" + token, "ARCANE_MANAGER_API_URL=http://arcane-a:3552",
			"ARCANE_ANALYTICS_ENABLED=false", "ARCANE_UPDATE_CHECK_ENABLED=false",
			fmt.Sprintf("DOCKER_HOST=tcp://127.0.0.1:%d", dockerPort),
			fmt.Sprintf("ARCANE_PORT=%d", port), fmt.Sprintf("ARCANE_ACTOR_PORT=%d", port+1),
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
	ctrID := Str(ctr.Data, "id")
	if ctr.IsError || ctrID == "" {
		t.Fatalf("container.create (agent %s): %s", label, ctr.Text)
	}
	h.Cleanup("container.delete", map[string]any{"containerId": ctrID, "force": true, "volumes": true})
	deadline := time.Now().Add(90 * time.Second)
	for {
		got := h.Call("environment.get", map[string]any{"environmentId": envID}, false)
		if !got.IsError && Str(got.Data, "status") == "online" && Str(got.Data, "connected") == "true" {
			return envID
		}
		if time.Now().After(deadline) {
			logs := h.Call("container.logs", map[string]any{"containerId": ctrID, "tail": "30"}, false)
			t.Fatalf("the swarm agent %s did not come online: %s\nagent logs: %s", label, got.Text, logs.Text)
		}
		time.Sleep(time.Second)
	}
}

// swv3Status is swarm.status of envID. A manager node ID goes with a
// cluster ID and the other way round: both come from a manager alone.
func swv3Status(t *T, envID string) (enabled bool, clusterID string) {
	t.Helper()
	st := t.Must("swarm.status", map[string]any{"environmentId": envID})
	if (Str(st, "clusterId") == "") != (Str(st, "managerNodeId") == "") {
		t.Fatalf("swarm.status of %s = %s, want clusterId and managerNodeId together", envID, coreJSON(st))
	}
	return st["enabled"] == true, Str(st, "clusterId")
}

// swv3Docker runs a docker command on the dind daemon itself, behind
// Arcane's back, and returns its output.
func swv3Docker(t *T, ctr, command string) string {
	t.Helper()
	res := t.Must("container.exec", map[string]any{"containerId": ctr, "command": command})
	if Str(res, "exitCode") != "0" {
		t.Fatalf("%s: %s", command, coreJSON(res))
	}
	return strings.TrimSpace(Str(res, "output"))
}

// reset puts both daemons outside any swarm, after a surface that failed
// half-way. An active node leaves through Arcane, which then forgets the
// swarm identity it remembers of the environment for 30 s and Easy Join
// trusts; a locked or pending node, or one whose leave failed, leaves on
// the daemon itself.
func (fx *swv3Fixture) reset(t *T) {
	t.Helper()
	for _, n := range []swv3Node{fx.w, fx.p} {
		if swv3LocalState(t, n.ctr) == "active" {
			t.Attempt("swarm.leave", map[string]any{"environmentId": n.env, "force": true}, true)
		}
		if swv3LocalState(t, n.ctr) != "inactive" {
			t.Call("container.exec", map[string]any{"containerId": n.ctr, "command": "docker swarm leave --force"}, false)
		}
		if st := swv3LocalState(t, n.ctr); st != "inactive" {
			t.Fatalf("the private daemon %s is %q, not outside any swarm", n.label, st)
		}
	}
}

// swv3LiveStatus checks that swarm.status reads the engine (Arcane v3.4.0,
// #5372): a swarm made and left with the docker CLI shows at once, with
// the cluster's and the node's own IDs.
func swv3LiveStatus(t *T, fx *swv3Fixture) {
	t.Helper()
	p := map[string]any{"environmentId": fx.p.env}
	swv3Docker(t, fx.p.ctr, "docker swarm init --advertise-addr eth0")
	ids := strings.Fields(swv3Docker(t, fx.p.ctr, "docker info --format '{{.Swarm.Cluster.ID}} {{.Swarm.NodeID}}'"))
	st := t.Must("swarm.status", p)
	if len(ids) != 2 || st["enabled"] != true || Str(st, "clusterId") != ids[0] || Str(st, "managerNodeId") != ids[1] {
		t.Fatalf("swarm.status after a docker swarm init = %s, want enabled with the engine's IDs %v", coreJSON(st), ids)
	}
	swv3Docker(t, fx.p.ctr, "docker swarm leave --force")
	if st = t.Must("swarm.status", p); st["enabled"] != false || Str(st, "clusterId") != "" || Str(st, "managerNodeId") != "" {
		t.Fatalf("swarm.status after a docker swarm leave = %s, want only enabled false", coreJSON(st))
	}
}

// TestSwarmV3_PrivateSwarm drives every cluster mutation of the swarm
// domain on a swarm of the test's own (swv3Start: a manager daemon p and a
// worker daemon w, each behind an agent), never on the estate's shared
// swarm. On every surface: the status of a swarm made and left with the
// docker CLI, init and its refusals, forceNewCluster with its
// confirmation, Easy Join (candidates, join_environments and its refusals,
// the rebind of a member), a token join with the worker's refusals, leave
// and its refusals, join token rotation (worker only, both, the replaced
// token refused), the spec update round trip with what a left-out field
// resets, the autolock unlock key, a restart that locks the manager and
// unlock with a wrong and the right key, and the manager's forced leave.
func TestSwarmV3_PrivateSwarm(t *testing.T) {
	fx := swv3Start(t)
	if fx == nil {
		return
	}
	EachSurfaceWith(t, Options{Env: Swarm}, func(t *T) {
		fx.reset(t)
		swv3LiveStatus(t, fx)
		mgrAddr := swv3Init(t, fx)
		swv3EasyJoin(t, fx)
		swv3TokenJoin(t, fx, mgrAddr)
		swv3Rotate(t, fx, mgrAddr)
		key := swv3Spec(t, fx)
		swv3Unlock(t, fx, key)
		swv3LeaveManager(t, fx)
	})
}

// swv3Init makes p the manager of a new swarm after init's refusals on w,
// and returns p's managerAddress.
func swv3Init(t *T, fx *swv3Fixture) string {
	t.Helper()
	p, w := fx.p.env, fx.w.env
	if on, cid := swv3Status(t, p); on || cid != "" {
		t.Fatalf("swarm.status of p before init: enabled %v, clusterId %q", on, cid)
	}
	// Refused before Docker changes anything: w stays outside. Since v3.4.2
	// (#5576) the manager keeps the status code of the agent's refusal and
	// its reason (mapSwarmServiceError over nodes.RemoteAction). v3.4.1
	// answered each of these 400 Failed to initialize swarm.
	swv3Want(t, "swarm.init without a spec", t.MustFail("swarm.init", swv3On(w, map[string]any{"spec": nil}), false),
		"400", "swarm spec is required")
	swv3Want(t, "swarm.init with a bad pool", t.MustFail("swarm.init", swv3On(w, map[string]any{"spec": map[string]any{}, "defaultAddrPool": []any{"nope"}}), false),
		"400", `failed to parse default address pool "nope"`)
	swv3Want(t, "swarm.init with another name", t.MustFail("swarm.init", swv3On(w, map[string]any{"spec": map[string]any{"Name": "other"}, "advertiseAddr": "eth0"}), false),
		"400", `swarm spec must be named "default"`)
	if on, _ := swv3Status(t, w); on || swv3LocalState(t, fx.w.ctr) != "inactive" {
		t.Fatalf("w is in a swarm after refused inits")
	}

	initArgs := swv3On(p, map[string]any{"spec": map[string]any{}, "advertiseAddr": "eth0", "defaultAddrPool": []any{"10.245.0.0/16"}, "subnetSize": 26})
	nodeID := Str(t.Must("swarm.init", initArgs), "nodeId")
	on, cid := swv3Status(t, p)
	info := t.Must("swarm.info", map[string]any{"environmentId": p})
	if nodeID == "" || !on || cid == "" || Str(info, "id") != cid || Str(info, "spec.Name") != "default" {
		t.Fatalf("after swarm.init: nodeId %q, enabled %v, clusterId %q, info %s", nodeID, on, cid, coreJSON(info))
	}
	if st := t.Must("swarm.status", map[string]any{"environmentId": p}); Str(st, "managerNodeId") != nodeID {
		t.Fatalf("swarm.status of p = %s, want managerNodeId %s, the node swarm.init made", coreJSON(st), nodeID)
	}
	nodes := Items(t.Must("swarm_node.list", map[string]any{"environmentId": p, "limit": 100}))
	mgr := FindItem(nodes, "id", nodeID)
	if len(nodes) != 1 || mgr == nil || Str(mgr, "role") != "manager" || Str(mgr, "hostname") != fx.p.host || Str(mgr, "managerAddress") == "" {
		t.Fatalf("swarm_node.list of the new swarm = %s, want only p (%s) as manager", coreJSON(nodes), nodeID)
	}

	// v3.4.1: 409 Failed to initialize swarm.
	swv3Want(t, "a second swarm.init", t.MustFail("swarm.init", swv3On(p, map[string]any{"spec": map[string]any{}}), false),
		"409", "this node is already part of a swarm")
	force := swv3On(p, map[string]any{"spec": map[string]any{}, "advertiseAddr": "eth0", "forceNewCluster": true})
	swv3Want(t, "swarm.init forceNewCluster without confirm", t.MustFail("swarm.init", force, false),
		"destructive when", "every other manager is dropped from the cluster and has to join again")
	if again := Str(swv3ForceNewCluster(t, fx, force), "nodeId"); again != nodeID {
		t.Fatalf("swarm.init forceNewCluster answered node %q, want p's %q", again, nodeID)
	}
	if got := t.Must("swarm.info", map[string]any{"environmentId": p}); Str(got, "id") == "" {
		t.Fatalf("swarm.info after forceNewCluster = %s", coreJSON(got))
	}
	return Str(mgr, "managerAddress")
}

// swv3ForceNewCluster runs swarm.init with forceNewCluster (confirmed) on
// p and returns its answer. Docker stops p's node and starts it again from
// its state, and once in a few runs the new manager starts before the old
// one has released its port ("failed to listen on remote API address:
// listen tcp 0.0.0.0:2377: bind: address already in use" in the daemon's
// log), which Arcane answers with an error that since v3.4.2 carries the
// agent's reason (v3.4.1: 500 Failed to initialize swarm without it): the
// error and the daemon's log are kept and the call is tried once more,
// which starts from the state the failed attempt kept.
func swv3ForceNewCluster(t *T, fx *swv3Fixture, force map[string]any) map[string]any {
	t.Helper()
	res := t.Attempt("swarm.init", force, true)
	if res.IsError {
		logs := t.Call("container.logs", map[string]any{"containerId": fx.p.ctr, "tail": "15"}, false)
		t.Logf("swarm.init forceNewCluster failed, trying once more: %s\np's daemon log: %s", res.Text, logs.Text)
		time.Sleep(5 * time.Second)
		res = t.MustResult("swarm.init", force, true)
	}
	return res.Data
}

// swv3JoinResult is the one result of a swarm.join_environments answer.
func swv3JoinResult(t *T, res map[string]any) map[string]any {
	t.Helper()
	results, _ := res["results"].([]any)
	if len(results) != 1 {
		t.Fatalf("swarm.join_environments results = %s", coreJSON(res))
	}
	r, _ := results[0].(map[string]any)
	return r
}

// swv3Candidates checks the Easy Join candidates before w joins: none on
// w, which is no manager, and w online on p, which lists neither itself
// nor the local environment.
func swv3Candidates(t *T, fx *swv3Fixture) {
	t.Helper()
	p, w := fx.p.env, fx.w.env
	if c := t.Must("swarm.join_candidates", map[string]any{"environmentId": w}); len(Items(c)) != 0 {
		t.Fatalf("swarm.join_candidates on w (outside any swarm) = %s, want none", coreJSON(c))
	}
	cands := Items(t.Must("swarm.join_candidates", map[string]any{"environmentId": p}))
	if c := FindItem(cands, "environmentId", w); c == nil || Str(c, "environmentType") != "agent" || Str(c, "status") != "online" {
		t.Fatalf("swarm.join_candidates on p lacks w online: %s", coreJSON(cands))
	}
	if FindItem(cands, "environmentId", p) != nil || FindItem(cands, "environmentId", "0") != nil {
		t.Fatalf("swarm.join_candidates on p lists p or the local environment: %s", coreJSON(cands))
	}
}

// swv3EasyJoin joins w to p's swarm with Easy Join, checks the binding and
// the rebind of a member, and has w leave again.
func swv3EasyJoin(t *T, fx *swv3Fixture) {
	t.Helper()
	p, w := fx.p.env, fx.w.env
	swv3Candidates(t, fx)

	// Refused for the whole call before anything joins.
	swv3Want(t, "swarm.join_environments with the manager as target",
		t.MustFail("swarm.join_environments", swv3On(p, map[string]any{"remoteAddrs": []any{}, "targets": []any{map[string]any{"environmentId": p, "role": "worker"}}}), true),
		"400", "selected swarm manager cannot also be a join target")
	swv3Want(t, "swarm.join_environments with role admin",
		t.MustFail("swarm.join_environments", swv3On(p, map[string]any{"remoteAddrs": []any{}, "targets": []any{map[string]any{"environmentId": w, "role": "admin"}}}), true),
		"400", "join target role must be worker or manager")
	// Every call asks first, since the binding can move from another
	// environment.
	join := swv3On(p, map[string]any{"remoteAddrs": []any{}, "targets": []any{map[string]any{"environmentId": w, "role": "worker", "advertiseAddr": "eth0"}}})
	swv3Want(t, "swarm.join_environments without confirm", t.MustFail("swarm.join_environments", join, false),
		"swarm.join_environments is destructive", "Nothing was done", "another visible environment of this manager bound to the same node")
	if on, _ := swv3Status(t, w); on {
		t.Fatalf("w joined after refused Easy Joins")
	}

	res := swv3JoinResult(t, t.MustConfirm("swarm.join_environments", join))
	nodeID := Str(res, "nodeId")
	if Str(res, "state") != "joined" || nodeID == "" || Str(res, "environmentId") != w {
		t.Fatalf("swarm.join_environments result = %s, want w joined with a nodeId", coreJSON(res))
	}
	t.Eventually(60*time.Second, "w's node ready and bound on p", func() bool {
		got := t.Call("swarm_node.get", map[string]any{"environmentId": p, "nodeId": nodeID}, false)
		return !got.IsError && Str(got.Data, "status") == "ready" && Str(got.Data, "role") == "worker" &&
			Str(got.Data, "hostname") == fx.w.host && Str(got.Data, "agent.environmentId") == w
	})
	if on, cid := swv3Status(t, w); !on || cid != "" {
		t.Fatalf("swarm.status of the worker w: enabled %v, clusterId %q, want enabled and no clusterId", on, cid)
	}
	// A member is bound again, not joined twice.
	again := swv3JoinResult(t, t.MustConfirm("swarm.join_environments", join))
	if Str(again, "state") != "already_member" || Str(again, "nodeId") != nodeID {
		t.Fatalf("second swarm.join_environments = %s, want already_member %s", coreJSON(again), nodeID)
	}
	if c := Items(t.Must("swarm.join_candidates", map[string]any{"environmentId": p})); FindItem(c, "environmentId", w) != nil {
		t.Fatalf("swarm.join_candidates still lists w once bound: %s", coreJSON(c))
	}
	swv3Leave(t, fx, nodeID)

	// Arcane forgets the swarm identity it remembered of w when it makes w
	// leave (nodes.RemoteAction, since v3.4.0), so w joins again at once.
	back := swv3JoinResult(t, t.MustConfirm("swarm.join_environments", join))
	if Str(back, "state") != "joined" || Str(back, "nodeId") == "" || Str(back, "nodeId") == nodeID {
		t.Fatalf("swarm.join_environments right after a leave = %s, want w joined as a new node", coreJSON(back))
	}
	swv3Leave(t, fx, Str(back, "nodeId"))
}

// swv3TokenJoin joins w to p's swarm with the worker token, checks what a
// worker refuses, and has w leave again.
func swv3TokenJoin(t *T, fx *swv3Fixture, mgrAddr string) {
	t.Helper()
	p, w := fx.p.env, fx.w.env
	tokens := t.Must("swarm.join_tokens", map[string]any{"environmentId": p})
	worker := Str(tokens, "worker")
	if !strings.HasPrefix(worker, "SWMTKN-1-") || !strings.HasPrefix(Str(tokens, "manager"), "SWMTKN-1-") {
		t.Fatalf("swarm.join_tokens on p = %v", tokens)
	}
	before := map[string]bool{}
	for _, n := range Items(t.Must("swarm_node.list", map[string]any{"environmentId": p, "limit": 100})) {
		before[Str(n, "id")] = true
	}
	join := swv3On(w, map[string]any{"joinToken": worker, "remoteAddrs": []any{mgrAddr}, "advertiseAddr": "eth0"})
	swv3Want(t, "swarm.join", Str(t.Must("swarm.join", join), "message"), "Joined swarm successfully")
	var nodeID string
	t.Eventually(60*time.Second, "w's new node ready on p", func() bool {
		res := t.Call("swarm_node.list", map[string]any{"environmentId": p, "limit": 100}, false)
		for _, n := range Items(res.Data) {
			if !before[Str(n, "id")] && Str(n, "hostname") == fx.w.host && Str(n, "status") == "ready" && Str(n, "role") == "worker" {
				nodeID = Str(n, "id")
				return true
			}
		}
		return false
	})
	if on, cid := swv3Status(t, w); !on || cid != "" {
		t.Fatalf("swarm.status of the worker w: enabled %v, clusterId %q", on, cid)
	}
	// A worker reads no cluster data.
	onW := map[string]any{"environmentId": w}
	swv3Want(t, "swarm.info on a worker", t.MustFail("swarm.info", onW, false), "403", "Swarm manager access required")
	swv3Want(t, "swarm.join_tokens on a worker", t.MustFail("swarm.join_tokens", onW, false), "403", "Swarm manager access required")
	swv3Want(t, "swarm.unlock_key on a worker", t.MustFail("swarm.unlock_key", onW, false), "403", "Swarm manager access required")
	swv3Want(t, "a second swarm.join", t.MustFail("swarm.join", join, false), "409", "already part of a swarm")
	// Docker's errNoManager is Unavailable, 503 with its text since v3.4.2
	// (#5576). v3.4.1: 500 Failed to unlock swarm.
	notLocked := swv3On(w, map[string]any{"key": "SWMKEY-1-" + strings.Repeat("A", 43)})
	swv3Want(t, "swarm.unlock on a worker", t.MustFail("swarm.unlock", notLocked, true), "503", "This node is not a swarm manager")
	swv3Leave(t, fx, nodeID)
}

// swv3Leave has the worker w leave p's swarm and checks the node goes down
// there, with leave's refusals.
func swv3Leave(t *T, fx *swv3Fixture, nodeID string) {
	t.Helper()
	p, w := fx.p.env, fx.w.env
	swv3Want(t, "swarm.leave without confirm", t.MustFail("swarm.leave", map[string]any{"environmentId": w}, false),
		"Docker force-removes the containers of this node's swarm tasks")
	t.MustConfirm("swarm.leave", map[string]any{"environmentId": w})
	if on, _ := swv3Status(t, w); on || swv3LocalState(t, fx.w.ctr) != "inactive" {
		t.Fatalf("w still in a swarm after swarm.leave")
	}
	t.Eventually(60*time.Second, "w's node down on p", func() bool {
		got := t.Call("swarm_node.get", map[string]any{"environmentId": p, "nodeId": nodeID}, false)
		return !got.IsError && Str(got.Data, "status") == "down"
	})
	// v3.4.1: 409 Failed to leave swarm.
	swv3Want(t, "swarm.leave outside a swarm", t.MustFail("swarm.leave", map[string]any{"environmentId": w}, true),
		"409", "Swarm mode is not enabled")
}

// swv3Rotate rotates p's join tokens, the worker's alone and then both,
// and checks the replaced worker token no longer admits w.
func swv3Rotate(t *T, fx *swv3Fixture, mgrAddr string) {
	t.Helper()
	p, w := fx.p.env, fx.w.env
	before := t.Must("swarm.join_tokens", map[string]any{"environmentId": p})
	workerOnly := map[string]any{"environmentId": p, "rotateWorkerToken": true}
	swv3Want(t, "swarm.join_tokens_rotate without confirm", t.MustFail("swarm.join_tokens_rotate", workerOnly, false),
		"The replaced join tokens stop admitting nodes at once")
	swv3Want(t, "swarm.join_tokens_rotate", Str(t.MustConfirm("swarm.join_tokens_rotate", workerOnly), "message"),
		"Swarm join tokens rotated successfully")
	after := t.Must("swarm.join_tokens", map[string]any{"environmentId": p})
	if Str(after, "worker") == Str(before, "worker") || Str(after, "manager") != Str(before, "manager") {
		t.Fatalf("worker-only rotation: before %v, after %v", before, after)
	}
	// Neither flag: Arcane rotates both.
	t.MustConfirm("swarm.join_tokens_rotate", map[string]any{"environmentId": p})
	both := t.Must("swarm.join_tokens", map[string]any{"environmentId": p})
	if Str(both, "worker") == Str(after, "worker") || Str(both, "manager") == Str(after, "manager") {
		t.Fatalf("default rotation kept a token: before %v, after %v", after, both)
	}
	msg := t.MustFail("swarm.join", swv3On(w, map[string]any{"joinToken": Str(before, "worker"), "remoteAddrs": []any{mgrAddr}, "advertiseAddr": "eth0"}), false)
	swv3Want(t, "swarm.join with a replaced token", msg, "400", "A valid join token is necessary to join this cluster")
	if strings.Contains(msg, Str(before, "worker")) {
		t.Fatalf("the refused join echoes its token: %s", msg)
	}
	if on, _ := swv3Status(t, w); on || swv3LocalState(t, fx.w.ctr) != "inactive" {
		t.Fatalf("w is in a swarm after a join with a replaced token")
	}
}

// swv3Spec updates p's spec with labels, a task history limit and
// autolock, checks what a spec that leaves fields out resets, and leaves
// autolock on; it returns the unlock key.
func swv3Spec(t *T, fx *swv3Fixture) string {
	t.Helper()
	p := fx.p.env
	info := t.Must("swarm.info", map[string]any{"environmentId": p})
	if k := t.Must("swarm.unlock_key", map[string]any{"environmentId": p}); Str(k, "unlockKey") != "" {
		t.Fatalf("swarm.unlock_key without autolock = %v", k)
	}
	spec := swv3Clone(t, info["spec"])
	label := t.Name("spec")
	spec["Labels"] = map[string]any{"arcane-mcp-e2e": label}
	spec["Orchestration"] = map[string]any{"TaskHistoryRetentionLimit": 3}
	spec["EncryptionConfig"] = map[string]any{"AutoLockManagers": true}
	update := map[string]any{"environmentId": p, "spec": spec}
	swv3Want(t, "swarm.spec_update without confirm", t.MustFail("swarm.spec_update", update, false),
		"The whole swarm spec is replaced by the one sent")
	t.MustConfirm("swarm.spec_update", update)
	got := t.Must("swarm.info", map[string]any{"environmentId": p})
	if Str(got, "spec.Labels.arcane-mcp-e2e") != label || Str(got, "spec.Orchestration.TaskHistoryRetentionLimit") != "3" ||
		Str(got, "spec.EncryptionConfig.AutoLockManagers") != "true" ||
		Str(got, "spec.Dispatcher.HeartbeatPeriod") != Str(info, "spec.Dispatcher.HeartbeatPeriod") {
		t.Fatalf("swarm.info after swarm.spec_update = %s", coreJSON(got["spec"]))
	}
	if k := Str(t.Must("swarm.unlock_key", map[string]any{"environmentId": p}), "unlockKey"); !strings.HasPrefix(k, "SWMKEY-1-") {
		t.Fatalf("swarm.unlock_key with autolock = %q", k)
	}

	// What the spec leaves out is reset.
	bare := map[string]any{"Name": "default", "Orchestration": spec["Orchestration"], "Raft": spec["Raft"], "CAConfig": spec["CAConfig"]}
	t.MustConfirm("swarm.spec_update", map[string]any{"environmentId": p, "spec": bare})
	reset := t.Must("swarm.info", map[string]any{"environmentId": p})
	if Str(reset, "spec.Labels.arcane-mcp-e2e") != "" || Str(reset, "spec.EncryptionConfig.AutoLockManagers") == "true" ||
		Str(reset, "spec.Dispatcher.HeartbeatPeriod") != "0" {
		t.Fatalf("swarm.info after a bare spec = %s, want no labels, no autolock and a zero heartbeat", coreJSON(reset["spec"]))
	}
	if k := t.Must("swarm.unlock_key", map[string]any{"environmentId": p}); Str(k, "unlockKey") != "" {
		t.Fatalf("swarm.unlock_key once autolock is off = %v", k)
	}
	other := swv3Clone(t, spec)
	other["Name"] = "other"
	swv3Want(t, "swarm.spec_update with another name", t.MustFail("swarm.spec_update", map[string]any{"environmentId": p, "spec": other}, true),
		"400", `swarm spec must be named "default"`)

	t.MustConfirm("swarm.spec_update", update)
	key := Str(t.Must("swarm.unlock_key", map[string]any{"environmentId": p}), "unlockKey")
	if !strings.HasPrefix(key, "SWMKEY-1-") {
		t.Fatalf("swarm.unlock_key with autolock on again = %q", key)
	}
	return key
}

// swv3Unlock restarts p's daemon, which comes back locked, checks what a
// locked manager refuses, and unlocks it with a wrong and the right key.
func swv3Unlock(t *T, fx *swv3Fixture, key string) {
	t.Helper()
	p := fx.p.env
	t.Must("container.lifecycle", map[string]any{"containerId": fx.p.ctr, "action": "restart"})
	t.Eventually(120*time.Second, "p's daemon back and locked", func() bool { return swv3LocalState(t, fx.p.ctr) == "locked" })
	t.Eventually(90*time.Second, "p's agent to reach its daemon again", func() bool {
		return !t.Call("swarm.status", map[string]any{"environmentId": p}, false).IsError
	})
	swv3Want(t, "swarm.info on a locked manager", t.MustFail("swarm.info", map[string]any{"environmentId": p}, false), "409", "Swarm mode is not enabled")
	// v3.4.1: 409 Failed to leave swarm.
	swv3Want(t, "swarm.leave on a locked manager", t.MustFail("swarm.leave", map[string]any{"environmentId": p, "force": true}, true), "409", "Swarm mode is not enabled")
	if on, cid := swv3Status(t, p); on || cid != "" {
		t.Fatalf("swarm.status of the locked p: enabled %v, clusterId %q, want only enabled false", on, cid)
	}

	unlock := map[string]any{"environmentId": p, "key": key}
	swv3Want(t, "swarm.unlock without confirm", t.MustFail("swarm.unlock", unlock, false), "swarm.unlock is destructive", "Nothing was done")
	bad := map[string]any{"environmentId": p, "key": "SWMKEY-1-" + strings.Repeat("A", 43)}
	swv3Want(t, "swarm.unlock with a wrong key", t.MustFail("swarm.unlock", bad, true), "400", "invalid key provided")
	swv3Want(t, "swarm.unlock", Str(t.MustConfirm("swarm.unlock", unlock), "message"), "Swarm unlocked successfully")
	t.Eventually(60*time.Second, "p active again", func() bool { return swv3LocalState(t, fx.p.ctr) == "active" })
	if got := t.Must("swarm.info", map[string]any{"environmentId": p}); Str(got, "spec.EncryptionConfig.AutoLockManagers") != "true" {
		t.Fatalf("swarm.info after unlock = %s", coreJSON(got))
	}
	if on, cid := swv3Status(t, p); !on || cid == "" {
		t.Fatalf("swarm.status of p after unlock: not enabled")
	}
	swv3Want(t, "swarm.unlock on an unlocked manager", t.MustFail("swarm.unlock", unlock, true), "409", "swarm is not locked")
}

// swv3LeaveManager checks Docker refuses the manager p's leave without
// force and forces p out, which ends the private swarm.
func swv3LeaveManager(t *T, fx *swv3Fixture) {
	t.Helper()
	p := fx.p.env
	// Docker's own refusal, which names --force (v3.4.1: 500 Failed to
	// leave swarm without it).
	swv3Want(t, "swarm.leave of a manager without force", t.MustFail("swarm.leave", map[string]any{"environmentId": p}, true),
		"503", "--force")
	t.MustConfirm("swarm.leave", map[string]any{"environmentId": p, "force": true})
	if on, cid := swv3Status(t, p); on || cid != "" || swv3LocalState(t, fx.p.ctr) != "inactive" {
		t.Fatalf("p still in a swarm after a forced leave: enabled %v, clusterId %q", on, cid)
	}
}
