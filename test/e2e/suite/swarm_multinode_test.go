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
)

// snUnknownNode is a node ID of the right shape that no swarm has.
const snUnknownNode = "mcpe2eunknownnode00000000"

// snFixture is TestSwarm_MultiNode's swarm of its own: node a, its only
// manager, and node b, a worker, each a swarmNode (a docker:28-dind on the
// Swarm daemon behind a tunnel agent of the test's own), with a global
// service that puts a task on every node. The three surfaces share it.
type snFixture struct {
	a, b    *swarmNode
	aNode   string // a's swarm node ID
	bNode   string // b's swarm node ID, a new one after every surface's delete and join
	mgrAddr string // a's managerAddress, which b joins
	service string // the global service's name
}

// snOn returns args with environmentId set to envID: every call of the
// scenario names its environment, so none reaches the estate's own swarm.
func snOn(envID string, args map[string]any) map[string]any {
	out := map[string]any{"environmentId": envID}
	maps.Copy(out, args)
	return out
}

// snWant fails t unless msg holds every one of wants.
func snWant(t *T, what, msg string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(msg, w) {
			t.Fatalf("%s: %q lacks %q", what, msg, w)
		}
	}
}

// snCandidates is the environment IDs of a node's agent.candidates, joined
// with commas.
func snCandidates(node map[string]any) string {
	raw, _ := swarmMap(node, "agent")["candidates"].([]any)
	ids := make([]string, 0, len(raw))
	for _, c := range raw {
		if m, ok := c.(map[string]any); ok {
			ids = append(ids, Str(m, "environmentId"))
		}
	}
	return strings.Join(ids, ",")
}

// snStart builds the fixture, or returns nil when an image pull was
// excused (startSwarmNode). Everything goes when t ends.
func snStart(t *testing.T) *snFixture {
	t.Helper()
	h := newT(t, "dynamic", Options{Env: Swarm})
	fx := &snFixture{a: startSwarmNode(h, "a")}
	if fx.a == nil {
		return nil
	}
	if fx.b = startSwarmNode(h, "b"); fx.b == nil {
		return nil
	}
	initRes := h.Call("swarm.init", snOn(fx.a.EnvID, map[string]any{
		"spec": map[string]any{}, "advertiseAddr": "eth0", "defaultAddrPool": []any{"10.235.0.0/16"}, "subnetSize": 24,
	}), false)
	if fx.aNode = Str(initRes.Data, "nodeId"); initRes.IsError || fx.aNode == "" {
		t.Fatalf("swarm.init on node a: %s", initRes.Text)
	}
	mgr := FindItem(Items(h.Must("swarm_node.list", snOn(fx.a.EnvID, nil))), "id", fx.aNode)
	if fx.mgrAddr = Str(mgr, "managerAddress"); fx.mgrAddr == "" {
		t.Fatalf("node a %s has no managerAddress: %s", fx.aNode, coreJSON(mgr))
	}
	fx.join(h)
	fx.service = fmt.Sprintf("mcpe2e-swarm_node-%s-global", runID)
	svc := h.Call("swarm_service.create", snOn(fx.a.EnvID, map[string]any{"spec": map[string]any{
		"Name":   fx.service,
		"Labels": map[string]any{"arcane-mcp-e2e": runID},
		"Mode":   map[string]any{"Global": map[string]any{}},
		"TaskTemplate": map[string]any{"ContainerSpec": map[string]any{
			"Image": "mirror.gcr.io/library/" + swarmBusybox, "Command": []any{"sleep", "3600"},
		}},
	}}), false)
	if svc.IsError {
		t.Fatalf("swarm_service.create (global) on node a: %s", svc.Text)
	}
	return fx
}

// localState is node n's own swarm state (inactive, pending, active,
// locked), "" while its daemon does not answer.
func (fx *snFixture) localState(t *T, n *swarmNode) string {
	t.Helper()
	res := t.Call("container.exec", map[string]any{"containerId": n.ContainerID, "command": "docker info --format '{{.Swarm.LocalNodeState}}'"}, false)
	if res.IsError || Str(res.Data, "exitCode") != "0" {
		return ""
	}
	return strings.TrimSpace(Str(res.Data, "output"))
}

// join makes b join a's swarm as a worker with the worker join token and
// records b's new node ID once a lists it ready.
func (fx *snFixture) join(t *T) {
	t.Helper()
	old := fx.bNode
	tokens := t.Must("swarm.join_tokens", snOn(fx.a.EnvID, nil))
	t.Must("swarm.join", snOn(fx.b.EnvID, map[string]any{
		"joinToken": Str(tokens, "worker"), "remoteAddrs": []any{fx.mgrAddr}, "advertiseAddr": "eth0",
	}))
	t.Eventually(60*time.Second, "node b listed ready on node a", func() bool {
		res := t.Call("swarm_node.list", snOn(fx.a.EnvID, map[string]any{"limit": 100}), false)
		for _, n := range Items(res.Data) {
			if id := Str(n, "id"); id != old && Str(n, "hostname") == fx.b.Hostname && Str(n, "status") == "ready" {
				fx.bNode = id
				return true
			}
		}
		return false
	})
}

// reset brings the swarm back to the state every surface starts from,
// after a surface that failed half-way: b a worker of a's swarm, both
// nodes active, no environment bound to either node. Plain calls: nothing
// here is asserted.
func (fx *snFixture) reset(t *T) {
	t.Helper()
	switch fx.localState(t, fx.b) {
	case "active":
	case "inactive":
		fx.join(t)
	default:
		t.Call("container.exec", map[string]any{"containerId": fx.b.ContainerID, "command": "docker swarm leave --force"}, false)
		fx.join(t)
	}
	a := fx.a.EnvID
	t.Call("swarm_node.update", snOn(a, map[string]any{"nodeId": fx.bNode, "availability": "active", "role": "worker"}), true)
	t.Call("swarm_node.update", snOn(a, map[string]any{"nodeId": fx.aNode, "availability": "active"}), false)
	for _, n := range []string{fx.aNode, fx.bNode} {
		t.Call("swarm_node.agent_binding_delete", snOn(a, map[string]any{"nodeId": n}), true)
	}
}

// node is swarm_node.get of id on a's environment.
func (fx *snFixture) node(t *T, id string) map[string]any {
	t.Helper()
	return t.Must("swarm_node.get", snOn(fx.a.EnvID, map[string]any{"nodeId": id}))
}

// TestSwarm_MultiNode drives every swarm_node action on a two-node swarm of
// the test's own (snStart), never on the estate's shared swarm, whose node
// it neither updates, binds nor removes. On every surface: the node reads
// and their refusals (outside a swarm, on a worker, an unknown node), the
// agent bindings (reconcile, delete, set and its refusals), the agent
// deployment (the environment and single-use token it makes, the hidden
// registration delete that leaves it), the tasks of a node, update (labels,
// name, availability, role, a stale version, the drain that confirms),
// promote and demote, and the removal of a node with what it refuses, after
// which b joins again and the binding left on the removed node needs
// rebind. The swarm domain's own mutations (init, join, leave, Easy Join,
// autolock) are TestSwarmV3_PrivateSwarm's: here they are only fixture.
func TestSwarm_MultiNode(t *testing.T) {
	fx := snStart(t)
	if fx == nil {
		return
	}
	EachSurfaceWith(t, Options{Env: Swarm}, func(t *T) {
		fx.reset(t)
		snReads(t, fx)
		snReconcile(t, fx)
		snBindings(t, fx)
		snDeployment(t, fx)
		snTasks(t, fx)
		snUpdate(t, fx)
		snRoleChange(t, fx)
		snDelete(t, fx)
	})
}

// snReads checks list, get and their refusals, and waits until Arcane sees
// node b's agent report its node (agent.candidates): it caches an
// environment's swarm identity for 30 s, and other scenarios' reads of any
// swarm probe every agent environment, so the cache may still hold a state
// from before the last join. Node a never lists its own environment, the
// one these calls name, as a candidate: that environment covers it.
func snReads(t *T, fx *snFixture) {
	t.Helper()
	a := fx.a.EnvID
	items := Items(t.Must("swarm_node.list", snOn(a, map[string]any{"limit": 100})))
	na, nb := FindItem(items, "id", fx.aNode), FindItem(items, "id", fx.bNode)
	if len(items) != 2 || na == nil || nb == nil {
		t.Fatalf("swarm_node.list on node a = %s, want nodes %s and %s", coreJSON(items), fx.aNode, fx.bNode)
	}
	snCheckNodes(t, fx, na, nb)
	snListQueries(t, fx)

	got := fx.node(t, fx.bNode)
	if Str(got, "id") != fx.bNode || Str(got, "hostname") != fx.b.Hostname || Str(got, "role") != "worker" ||
		swarmNum(got, "version") != swarmNum(nb, "version") || Str(got, "engineVersion") != Str(nb, "engineVersion") {
		t.Fatalf("swarm_node.get of node b = %s, want what the list shows: %s", coreJSON(got), coreJSON(nb))
	}
	t.Eventually(45*time.Second, "node b's agent reported as its candidate", func() bool {
		return snCandidates(fx.node(t, fx.bNode)) == fx.b.EnvID
	})
	if na = fx.node(t, fx.aNode); snCandidates(na) != "" {
		t.Fatalf("node a's agent = %s, want no candidate: its own environment covers it", coreJSON(na["agent"]))
	}

	snWant(t, "swarm_node.get of an unknown node",
		t.MustFail("swarm_node.get", snOn(a, map[string]any{"nodeId": snUnknownNode}), false), "not found")
	snWant(t, "swarm_node.list outside a swarm",
		t.MustFail("swarm_node.list", snOn("0", nil), false), "409", "Swarm mode is not enabled")
	snWant(t, "swarm_node.list on a worker",
		t.MustFail("swarm_node.list", snOn(fx.b.EnvID, nil), false), "403", "Swarm manager access required")
}

// snCheckNodes checks the fields of nodes a and b as swarm_node.list
// shows them.
func snCheckNodes(t *T, fx *snFixture, na, nb map[string]any) {
	t.Helper()
	if Str(na, "hostname") != fx.a.Hostname || Str(na, "role") != "manager" || Str(na, "managerStatus") != "leader" ||
		Str(na, "reachability") != "reachable" || Str(na, "status") != "ready" || Str(na, "availability") != "active" ||
		Str(na, "engineVersion") == "" || Str(na, "platform") == "" || swarmNum(na, "version") <= 0 || Str(na, "managerAddress") != fx.mgrAddr {
		t.Fatalf("node a in swarm_node.list = %s", coreJSON(na))
	}
	if Str(nb, "hostname") != fx.b.Hostname || Str(nb, "role") != "worker" || Str(nb, "managerStatus") != "" || Str(nb, "status") != "ready" {
		t.Fatalf("node b in swarm_node.list = %s", coreJSON(nb))
	}
	fx.wantOwnNode(t, "in swarm_node.list", na)
}

// wantOwnNode fails t unless node, node a as a call on a's environment
// shows it, is covered by that environment itself: bindingKind local with
// the environment's own ID.
func (fx *snFixture) wantOwnNode(t *T, when string, node map[string]any) {
	t.Helper()
	if Str(node, "agent.bindingKind") != "local" || Str(node, "agent.environmentId") != fx.a.EnvID ||
		Str(node, "agent.environmentType") != "agent" || Str(node, "agent.state") != "connected" {
		t.Fatalf("node a's agent %s = %s, want connected, bindingKind local, environmentId %s", when, coreJSON(node["agent"]), fx.a.EnvID)
	}
}

// snListQueries checks swarm_node.list's search, sort and paging.
func snListQueries(t *T, fx *snFixture) {
	t.Helper()
	a := fx.a.EnvID
	found := Items(t.Must("swarm_node.list", snOn(a, map[string]any{"search": fx.b.Hostname})))
	if len(found) != 1 || Str(found[0], "id") != fx.bNode {
		t.Fatalf("swarm_node.list search %s = %s, want only node b", fx.b.Hostname, coreJSON(found))
	}
	asc := Items(t.Must("swarm_node.list", snOn(a, map[string]any{"sort": "hostname", "order": "asc"})))
	desc := Items(t.Must("swarm_node.list", snOn(a, map[string]any{"sort": "hostname", "order": "desc"})))
	if len(asc) != 2 || len(desc) != 2 || Str(asc[0], "hostname") > Str(asc[1], "hostname") ||
		Str(desc[0], "hostname") != Str(asc[1], "hostname") {
		t.Fatalf("swarm_node.list by hostname: asc %s, desc %s", coreJSON(asc), coreJSON(desc))
	}
	page := t.Must("swarm_node.list", snOn(a, map[string]any{"sort": "hostname", "order": "asc", "limit": 1}))
	if p := Items(page); len(p) != 1 || Str(p[0], "id") != Str(asc[0], "id") || swarmNum(page, "pagination.totalItems") != 2 {
		t.Fatalf("swarm_node.list limit 1 = %s, want the first of two", coreJSON(page))
	}
}

// snResults indexes an agents_reconcile answer's results by nodeId.
func snResults(t *T, res map[string]any) map[string]map[string]any {
	t.Helper()
	raw, _ := res["results"].([]any)
	out := map[string]map[string]any{}
	for _, r := range raw {
		if m, ok := r.(map[string]any); ok {
			out[Str(m, "nodeId")] = m
		}
	}
	if len(out) != 2 {
		t.Fatalf("swarm_node.agents_reconcile = %s, want a result per node", coreJSON(res))
	}
	return out
}

// snReconcile binds node b to the one agent that reports it and leaves node
// a, whose result names a's own environment, unbound. A second reconcile
// finds nothing left to bind.
func snReconcile(t *T, fx *snFixture) {
	t.Helper()
	a := fx.a.EnvID
	want := map[string]string{fx.aNode: fx.a.EnvID, fx.bNode: fx.b.EnvID}
	results := snResults(t, t.Must("swarm_node.agents_reconcile", snOn(a, nil)))
	for node, env := range want {
		if r := results[node]; Str(r, "state") != "connected" || Str(r, "environmentId") != env || r["candidates"] != nil {
			t.Fatalf("swarm_node.agents_reconcile result of %s = %s, want connected to %s", node, coreJSON(r), env)
		}
	}
	if got := fx.node(t, fx.bNode); Str(got, "agent.bindingKind") != "environment" || Str(got, "agent.environmentId") != fx.b.EnvID ||
		Str(got, "agent.state") != "connected" || snCandidates(got) != "" {
		t.Fatalf("node b after reconcile: agent %s, want bound to %s", coreJSON(got["agent"]), fx.b.EnvID)
	}
	fx.wantOwnNode(t, "after reconcile", fx.node(t, fx.aNode))
	// Neither node has a candidate left: nothing changes.
	again := snResults(t, t.Must("swarm_node.agents_reconcile", snOn(a, nil)))
	for node, env := range want {
		if r := again[node]; Str(r, "environmentId") != env || r["candidates"] != nil {
			t.Fatalf("second swarm_node.agents_reconcile result of %s = %s", node, coreJSON(r))
		}
	}
}

// snBindings detaches the reconciled binding, then binds b's environment
// again with agent_binding_set after its refusals, with a detach by
// hostname in between.
func snBindings(t *T, fx *snFixture) {
	t.Helper()
	a, b := fx.a.EnvID, fx.b.EnvID
	del := snOn(a, map[string]any{"nodeId": fx.bNode})
	snWant(t, "swarm_node.agent_binding_delete without confirm", t.MustFail("swarm_node.agent_binding_delete", del, false), "is destructive")
	snWant(t, "swarm_node.agent_binding_delete", Str(t.MustConfirm("swarm_node.agent_binding_delete", del), "message"), "Swarm node environment detached")
	got := fx.node(t, fx.bNode)
	if Str(got, "agent.environmentId") != "" || Str(got, "agent.bindingKind") != "" || snCandidates(got) != b {
		t.Fatalf("node b after agent_binding_delete: agent %s, want unbound with candidate %s", coreJSON(got["agent"]), b)
	}
	if env := t.Must("environment.get", map[string]any{"environmentId": b}); Str(env, "connected") != "true" {
		t.Fatalf("node b's environment after agent_binding_delete = %s, want it kept and connected", coreJSON(env))
	}
	// A detach of nothing succeeds too: a node with no binding, one its own
	// environment covers and one the swarm does not know.
	for _, n := range []string{fx.bNode, fx.aNode, snUnknownNode} {
		t.MustConfirm("swarm_node.agent_binding_delete", snOn(a, map[string]any{"nodeId": n}))
	}
	fx.wantOwnNode(t, "after agent_binding_delete", fx.node(t, fx.aNode))
	// An environment that cannot look the node up refuses the call.
	snWant(t, "swarm_node.agent_binding_delete outside a swarm",
		t.MustFail("swarm_node.agent_binding_delete", snOn("0", map[string]any{"nodeId": fx.bNode}), true), "409", "Swarm mode is not enabled")
	snWant(t, "swarm_node.agent_binding_delete on a worker",
		t.MustFail("swarm_node.agent_binding_delete", snOn(b, map[string]any{"nodeId": fx.bNode}), true), "403", "Swarm manager access required")

	set := func(env string, extra map[string]any) map[string]any {
		body := map[string]any{"environmentId": env}
		maps.Copy(body, extra)
		return snOn(a, map[string]any{"nodeId": fx.bNode, "body": body})
	}
	snWant(t, "swarm_node.agent_binding_set without confirm", t.MustFail("swarm_node.agent_binding_set", set(b, nil), false),
		"is destructive", "A call with neither only adds the binding.")
	snWant(t, "swarm_node.agent_binding_set of node a's environment to node b",
		t.MustFail("swarm_node.agent_binding_set", set(a, nil), true), "400", "environment reports swarm node "+fx.aNode+" instead of "+fx.bNode)
	snWant(t, "swarm_node.agent_binding_set of the local environment",
		t.MustFail("swarm_node.agent_binding_set", set("0", nil), true), "400", "did not report an active swarm identity")
	// agent_binding_set compares nodeId as given, agent_binding_delete
	// resolves a hostname and an ID prefix.
	byHost := set(b, nil)
	byHost["nodeId"] = fx.b.Hostname
	snWant(t, "swarm_node.agent_binding_set by hostname",
		t.MustFail("swarm_node.agent_binding_set", byHost, true), "400", "environment reports swarm node "+fx.bNode+" instead of "+fx.b.Hostname)
	for _, short := range []string{fx.b.Hostname, fx.bNode[:12]} {
		t.MustConfirm("swarm_node.agent_binding_set", set(b, nil))
		t.MustConfirm("swarm_node.agent_binding_delete", snOn(a, map[string]any{"nodeId": short}))
		if got = fx.node(t, fx.bNode); Str(got, "agent.environmentId") != "" {
			t.Fatalf("node b after agent_binding_delete by %s: agent %s, want unbound", short, coreJSON(got["agent"]))
		}
	}
	bound := t.MustConfirm("swarm_node.agent_binding_set", set(b, nil))
	if Str(bound, "id") != fx.bNode || Str(bound, "agent.environmentId") != b || Str(bound, "agent.bindingKind") != "environment" {
		t.Fatalf("swarm_node.agent_binding_set = %s, want node b bound to %s", coreJSON(bound), b)
	}
	// replaceDeployment with no hidden registration deletes nothing.
	again := t.MustConfirm("swarm_node.agent_binding_set", set(b, map[string]any{"replaceDeployment": true}))
	if Str(again, "agent.environmentId") != b {
		t.Fatalf("swarm_node.agent_binding_set replaceDeployment = %s", coreJSON(again))
	}
	for _, env := range []string{a, b} {
		t.Must("environment.get", map[string]any{"environmentId": env})
	}
}

// snTokensFor is the enrollment tokens bound to env.
func snTokensFor(t *T, env string) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, tok := range Items(t.Must("environment.enrollment_token_list", nil)) {
		if Str(tok, "environmentId") == env {
			out = append(out, tok)
		}
	}
	return out
}

// snDeploymentBound mints deployments for b's bound node, by its ID and by
// its hostname: they reuse its own environment.
func snDeploymentBound(t *T, fx *snFixture) {
	t.Helper()
	a, b := fx.a.EnvID, fx.b.EnvID
	dep := t.Must("swarm_node.agent_deployment_create", snOn(a, map[string]any{"nodeId": fx.bNode}))
	token := Str(dep, "enrollmentToken")
	if Str(dep, "environmentId") != b || !strings.HasPrefix(token, "arc_etkn_") || !strings.Contains(Str(dep, "dockerRun"), "docker run") ||
		!strings.Contains(Str(dep, "dockerRun"), token) || Str(dep, "agent.environmentId") != b {
		t.Fatalf("swarm_node.agent_deployment_create for bound node b = %s, want b's environment %s", coreJSON(dep), b)
	}
	// The hostname names the same node, so the same environment is reused.
	if dep = t.Must("swarm_node.agent_deployment_create", snOn(a, map[string]any{"nodeId": fx.b.Hostname})); Str(dep, "environmentId") != b {
		t.Fatalf("swarm_node.agent_deployment_create by node b's hostname = %s, want b's environment %s", coreJSON(dep), b)
	}
	if toks := snTokensFor(t, b); len(toks) != 1 || swarmNum(toks[0], "maxUses") != 1 {
		t.Fatalf("enrollment tokens of b's environment = %s, want one single-use token", coreJSON(toks))
	}
	// b's agent keeps its own agent token.
	if env := t.Must("environment.get", map[string]any{"environmentId": b}); Str(env, "connected") != "true" {
		t.Fatalf("b's environment after a new enrollment token = %s, want still connected", coreJSON(env))
	}
}

// snDeployment mints deployments for b's bound node (its own environment)
// and for a's unbound node (a new visible environment), then deletes the
// hidden registration that does not exist and that environment by hand.
func snDeployment(t *T, fx *snFixture) {
	t.Helper()
	a, b := fx.a.EnvID, fx.b.EnvID
	snDeploymentBound(t, fx)

	first := t.Must("swarm_node.agent_deployment_create", snOn(a, map[string]any{"nodeId": fx.aNode}))
	envC := Str(first, "environmentId")
	if envC == "" || envC == a || envC == b {
		t.Fatalf("swarm_node.agent_deployment_create for node a = %s, want a new environment", coreJSON(first))
	}
	t.Cleanup("environment.delete", map[string]any{"environmentId": envC})
	snOwnNodeBound(t, fx, envC)
	envGot := t.Must("environment.get", map[string]any{"environmentId": envC})
	if Str(envGot, "name") != fx.a.Hostname || Str(envGot, "apiUrl") != "agent://swarm-node-"+fx.aNode[:12] || Str(envGot, "status") != "pending" {
		t.Fatalf("the environment agent_deployment_create made = %s, want %s, agent://swarm-node-%s, pending", coreJSON(envGot), fx.a.Hostname, fx.aNode[:12])
	}
	second := t.Must("swarm_node.agent_deployment_create", snOn(a, map[string]any{"nodeId": fx.aNode}))
	if Str(second, "environmentId") != envC || Str(second, "enrollmentToken") == Str(first, "enrollmentToken") {
		t.Fatalf("second swarm_node.agent_deployment_create for node a = %s, want %s with a new token", coreJSON(second), envC)
	}
	if toks := snTokensFor(t, envC); len(toks) != 1 || swarmNum(toks[0], "maxUses") != 1 || Str(toks[0], "name") != fx.a.Hostname {
		t.Fatalf("enrollment tokens of %s = %s, want only the last one, single-use", envC, coreJSON(toks))
	}
	snWant(t, "swarm_node.agent_deployment_create for an unknown node",
		t.MustFail("swarm_node.agent_deployment_create", snOn(a, map[string]any{"nodeId": snUnknownNode}), false), "not found")

	ddel := snOn(a, map[string]any{"nodeId": fx.aNode})
	snWant(t, "swarm_node.agent_deployment_delete without confirm", t.MustFail("swarm_node.agent_deployment_delete", ddel, false),
		"is destructive", "hidden agent environment, if any")
	snWant(t, "swarm_node.agent_deployment_delete", Str(t.MustConfirm("swarm_node.agent_deployment_delete", ddel), "message"),
		"Dedicated swarm node agent registration removed")
	// The visible environment stays: it goes with environment.delete.
	t.Must("environment.get", map[string]any{"environmentId": envC})
	t.MustConfirm("environment.delete", map[string]any{"environmentId": envC})
	fx.wantOwnNode(t, "after environment.delete of the one bound to it", fx.node(t, fx.aNode))
}

// snOwnNodeBound checks node a once env, whose agent never enrolled, is
// bound to it: list, get and reconcile on a's environment name env, not a's
// environment, and the reconcile leaves the binding as it is.
func snOwnNodeBound(t *T, fx *snFixture, env string) {
	t.Helper()
	want := func(when string, node map[string]any) {
		t.Helper()
		if Str(node, "agent.bindingKind") != "environment" || Str(node, "agent.environmentId") != env ||
			Str(node, "agent.state") != "pending" || snCandidates(node) != "" {
			t.Fatalf("node a's agent %s = %s, want pending, bound to %s", when, coreJSON(node["agent"]), env)
		}
	}
	want("in swarm_node.list", swarmItem(t, t.Must("swarm_node.list", snOn(fx.a.EnvID, nil)), "id", fx.aNode))
	r := snResults(t, t.Must("swarm_node.agents_reconcile", snOn(fx.a.EnvID, nil)))[fx.aNode]
	if Str(r, "environmentId") != env || Str(r, "state") != "pending" || r["candidates"] != nil {
		t.Fatalf("swarm_node.agents_reconcile result of node a = %s, want pending, %s", coreJSON(r), env)
	}
	want("after a reconcile", fx.node(t, fx.aNode))
}

// snTasks lists the global service's task on node b.
func snTasks(t *T, fx *snFixture) {
	t.Helper()
	a := fx.a.EnvID
	var task map[string]any
	t.Eventually(90*time.Second, "the global service's task on node b", func() bool {
		items := Items(t.Must("swarm_node.tasks", snOn(a, map[string]any{"nodeId": fx.bNode, "search": fx.service, "limit": 100})))
		for _, it := range items {
			if Str(it, "nodeId") == fx.bNode && Str(it, "serviceName") == fx.service && Str(it, "desiredState") == "running" {
				task = it
				return true
			}
		}
		return false
	})
	if Str(task, "id") == "" || Str(task, "serviceId") == "" {
		t.Fatalf("swarm_node.tasks item = %s", coreJSON(task))
	}
	for _, it := range Items(t.Must("swarm_node.tasks", snOn(a, map[string]any{"nodeId": fx.bNode, "sort": "service", "order": "asc", "limit": 100}))) {
		if Str(it, "nodeId") != fx.bNode {
			t.Fatalf("swarm_node.tasks of node b lists a task of node %s: %s", Str(it, "nodeId"), coreJSON(it))
		}
	}
	if none := Items(t.Must("swarm_node.tasks", snOn(a, map[string]any{"nodeId": fx.bNode, "search": "mcpe2e-no-such-task"}))); len(none) != 0 {
		t.Fatalf("swarm_node.tasks search for nothing = %s", coreJSON(none))
	}
}

// snUpdate changes node b's labels, name, availability and role with
// update, a stale version refused, and the drain and demotion that confirm.
func snUpdate(t *T, fx *snFixture) {
	t.Helper()
	a := fx.a.EnvID
	on := func(args map[string]any) map[string]any {
		out := snOn(a, map[string]any{"nodeId": fx.bNode})
		maps.Copy(out, args)
		return out
	}
	v0 := swarmNum(fx.node(t, fx.bNode), "version")
	label := t.Name("lbl")
	snWant(t, "swarm_node.update", Str(t.Must("swarm_node.update", on(map[string]any{"labels": map[string]any{"mcpe2e": label}})), "message"),
		"Swarm node updated successfully")
	got := fx.node(t, fx.bNode)
	if lbl := swarmMap(got, "labels"); len(lbl) != 1 || lbl["mcpe2e"] != label || swarmNum(got, "version") <= v0 {
		t.Fatalf("node b after a labels update = %s, want only mcpe2e=%s and a version above %d", coreJSON(got), label, v0)
	}
	// labels replace the whole set.
	t.Must("swarm_node.update", on(map[string]any{"labels": map[string]any{"zone": "eu"}, "name": label}))
	got = fx.node(t, fx.bNode)
	if lbl := swarmMap(got, "labels"); len(lbl) != 1 || lbl["zone"] != "eu" || Str(got, "name") != label || Str(got, "hostname") != fx.b.Hostname {
		t.Fatalf("node b after labels zone and name = %s", coreJSON(got))
	}
	// A field left out keeps its value.
	t.Must("swarm_node.update", on(map[string]any{"availability": "pause"}))
	if got = fx.node(t, fx.bNode); Str(got, "availability") != "pause" || Str(got, "labels.zone") != "eu" || Str(got, "name") != label {
		t.Fatalf("node b after availability pause = %s, want pause with labels and name kept", coreJSON(got))
	}
	stale := swarmNum(got, "version")
	t.Must("swarm_node.update", on(map[string]any{"availability": "active", "labels": map[string]any{}, "name": ""}))
	if got = fx.node(t, fx.bNode); Str(got, "availability") != "active" || len(swarmMap(got, "labels")) != 0 || Str(got, "name") != "" {
		t.Fatalf("node b after availability active, labels {} and name empty = %s", coreJSON(got))
	}
	snWant(t, "swarm_node.update with a stale version",
		t.MustFail("swarm_node.update", on(map[string]any{"availability": "pause", "version": stale}), false), "out of sequence")

	drain := on(map[string]any{"availability": "drain"})
	snWant(t, "swarm_node.update drain without confirm", t.MustFail("swarm_node.update", drain, false),
		"destructive when", "availability drain shuts down every task on the node")
	t.MustConfirm("swarm_node.update", drain)
	if got = fx.node(t, fx.bNode); Str(got, "availability") != "drain" {
		t.Fatalf("node b after drain = %s", coreJSON(got))
	}
	t.Eventually(60*time.Second, "node b's tasks shut down by the drain", func() bool {
		for _, it := range Items(t.Must("swarm_node.tasks", snOn(a, map[string]any{"nodeId": fx.bNode, "limit": 100}))) {
			if Str(it, "desiredState") == "running" {
				return false
			}
		}
		return true
	})
	t.Must("swarm_node.update", on(map[string]any{"availability": "active"}))

	// role manager promotes without confirm, role worker demotes with it.
	t.Must("swarm_node.update", on(map[string]any{"role": "manager"}))
	snWaitRole(t, fx, "manager")
	worker := on(map[string]any{"role": "worker"})
	snWant(t, "swarm_node.update role worker without confirm", t.MustFail("swarm_node.update", worker, false),
		"destructive when", "role worker demotes a manager")
	t.MustConfirm("swarm_node.update", worker)
	snWaitRole(t, fx, "worker")
}

// snWaitRole waits until node b has role and Docker has finished the
// change: a reachable manager, or a worker without managerStatus.
func snWaitRole(t *T, fx *snFixture, role string) {
	t.Helper()
	t.Eventually(90*time.Second, "node b a "+role, func() bool {
		n := fx.node(t, fx.bNode)
		if role == "manager" {
			return Str(n, "role") == "manager" && Str(n, "reachability") == "reachable"
		}
		return Str(n, "role") == "worker" && Str(n, "managerStatus") == ""
	})
}

// snRoleChange promotes node b and demotes it again, and has Docker refuse
// to demote the last manager.
func snRoleChange(t *T, fx *snFixture) {
	t.Helper()
	a := fx.a.EnvID
	// Never leave the swarm with two managers, which need both for quorum.
	t.Cleanup("swarm_node.role_change", snOn(a, map[string]any{"nodeId": fx.bNode, "action": "demote"}))
	// Arcane reads the node's version and then updates it. While node b
	// settles after the demotion before this, Docker writes its status in
	// between now and then and refuses the stale version: only that refusal
	// is tried again.
	promote := snOn(a, map[string]any{"nodeId": fx.bNode, "action": "promote"})
	t.Eventually(60*time.Second, "node b promoted", func() bool {
		res := t.Attempt("swarm_node.role_change", promote, false)
		if res.IsError && strings.Contains(res.Text, "update out of sequence") {
			return false
		}
		if res.IsError {
			t.Fatalf("swarm_node.role_change promote: %s", res.Text)
		}
		snWant(t, "swarm_node.role_change promote", Str(res.Data, "message"), "Swarm node promoted successfully")
		return true
	})
	snWaitRole(t, fx, "manager")
	demote := snOn(a, map[string]any{"nodeId": fx.bNode, "action": "demote"})
	snWant(t, "swarm_node.role_change demote without confirm", t.MustFail("swarm_node.role_change", demote, false),
		"destructive when", "Raft quorum")
	snWant(t, "swarm_node.role_change demote", Str(t.MustConfirm("swarm_node.role_change", demote), "message"),
		"Swarm node demoted successfully")
	snWaitRole(t, fx, "worker")
	msg := t.MustFail("swarm_node.role_change", snOn(a, map[string]any{"nodeId": fx.aNode, "action": "demote"}), true)
	// Docker's reason depends on whether b has left the Raft membership
	// yet: "attempting to demote the last manager of the swarm" once it
	// has, "can't remove member from the raft: this would result in a loss
	// of quorum" while its removal is still under way.
	if !strings.Contains(msg, "400") || (!strings.Contains(msg, "attempting to demote the last manager") && !strings.Contains(msg, "loss of quorum")) {
		t.Fatalf("swarm_node.role_change demote of the last manager = %q", msg)
	}
	if n := fx.node(t, fx.aNode); Str(n, "role") != "manager" || Str(n, "managerStatus") != "leader" {
		t.Fatalf("node a after a refused demote = %s", coreJSON(n))
	}
}

// snDelete removes node b after the refusals, has b join again, and moves
// the binding its environment kept on the removed node with rebind.
func snDelete(t *T, fx *snFixture) {
	t.Helper()
	a, b := fx.a.EnvID, fx.b.EnvID
	old := fx.bNode
	del := snOn(a, map[string]any{"nodeId": old})
	snWant(t, "swarm_node.delete without confirm", t.MustFail("swarm_node.delete", del, false), "is destructive")
	snWant(t, "swarm_node.delete of a node that is up", t.MustFail("swarm_node.delete", del, true), "is not down and can't be removed")
	snWant(t, "swarm_node.delete of a manager", t.MustFail("swarm_node.delete", snOn(a, map[string]any{"nodeId": fx.aNode, "force": true}), true),
		"must be demoted to worker before removal")

	t.MustConfirm("swarm.leave", snOn(b, map[string]any{"force": true}))
	t.Eventually(90*time.Second, "node b down after it left", func() bool {
		return Str(fx.node(t, old), "status") == "down"
	})
	snWant(t, "swarm_node.delete", Str(t.MustConfirm("swarm_node.delete", del), "message"), "Swarm node removed successfully")
	snWant(t, "swarm_node.get of the removed node", t.MustFail("swarm_node.get", del, false), "not found")

	// b joins again as a new node; its environment is still bound to the
	// removed one, so reconcile leaves it and a plain bind is refused.
	fx.join(t)
	t.Eventually(45*time.Second, "b's environment reported as the new node's candidate", func() bool {
		return snCandidates(fx.node(t, fx.bNode)) == b
	})
	r := snResults(t, t.Must("swarm_node.agents_reconcile", snOn(a, nil)))[fx.bNode]
	if Str(r, "state") == "connected" || Str(r, "environmentId") != "" || snCandidates(map[string]any{"agent": r}) != b {
		t.Fatalf("swarm_node.agents_reconcile of the new node b = %s, want it unbound with candidate %s", coreJSON(r), b)
	}
	set := snOn(a, map[string]any{"nodeId": fx.bNode, "body": map[string]any{"environmentId": b}})
	snWant(t, "swarm_node.agent_binding_set of an environment bound to a removed node",
		t.MustFail("swarm_node.agent_binding_set", set, true), "400", "already bound to another swarm node")
	set["body"] = map[string]any{"environmentId": b, "rebind": true}
	if bound := t.MustConfirm("swarm_node.agent_binding_set", set); Str(bound, "agent.environmentId") != b {
		t.Fatalf("swarm_node.agent_binding_set rebind = %s, want the new node b bound to %s", coreJSON(bound), b)
	}
	t.MustConfirm("swarm_node.agent_binding_delete", snOn(a, map[string]any{"nodeId": fx.bNode}))
}
