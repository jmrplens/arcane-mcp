// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/test/e2e/harness"
)

// TestSwarm_Cluster reads the estate's shared Swarm environment, the one
// single-node swarm every swarm_* scenario uses: status,
// info, the node identity of manager a's own engine, the join tokens, the
// unlock key and the Easy Join candidates, plus the manager node and the
// task list as the cluster reads show them. Nothing here changes that
// swarm: every cluster mutation (init, join, leave, spec update, token
// rotation, unlock) runs on the private swarm of TestSwarmV3_PrivateSwarm.
func TestSwarm_Cluster(t *testing.T) {
	EachSurfaceWith(t, Options{Env: Swarm}, func(t *T) {
		st := t.Must("swarm.status", nil)
		info := t.Must("swarm.info", nil)
		// clusterId is filled on a manager only, and is swarm.info's id.
		if st["enabled"] != true || Str(st, "clusterId") == "" || Str(st, "clusterId") != Str(info, "id") {
			t.Fatalf("swarm.status on the Swarm environment = %s, swarm.info id %q", coreJSON(st), Str(info, "id"))
		}
		// managerNodeId is the engine's own node, for swarm_node.get.
		if node := t.Must("swarm_node.get", map[string]any{"nodeId": Str(st, "managerNodeId")}); Str(node, "role") != "manager" {
			t.Fatalf("swarm_node.get of swarm.status's managerNodeId = %s", coreJSON(node))
		}
		if Str(info, "spec.Name") != "default" || Str(info, "createdAt") == "" {
			t.Fatalf("swarm.info = %s", coreJSON(info))
		}
		// No version index and no join tokens in the answer (types.NewSwarmInfo).
		for _, key := range []string{"version", "joinTokens", "JoinTokens"} {
			if _, ok := info[key]; ok {
				t.Fatalf("swarm.info has %s: %s", key, coreJSON(info))
			}
		}

		// Only the Swarm environment's daemon is in a swarm.
		if loc := t.Must("swarm.status", map[string]any{"environmentId": "0"}); loc["enabled"] != false || Str(loc, "clusterId") != "" || Str(loc, "managerNodeId") != "" {
			t.Fatalf("swarm.status on the local environment = %s", coreJSON(loc))
		}
		swv3Want(t, "swarm.info on the local environment", t.MustFail("swarm.info", map[string]any{"environmentId": "0"}, false),
			"409", "Swarm mode is not enabled")
		// Arcane would aggregate a comma-separated list: this server refuses
		// it before any request.
		swv3Want(t, "swarm.status on two environments",
			t.MustFail("swarm.status", map[string]any{"environmentId": "0," + t.EnvID()}, false),
			"environmentId names one environment, and a comma lists several")

		// node_identity is not environment-scoped: it describes the engine
		// of the manager serving the request (manager a's local daemon,
		// which is not a swarm member).
		ident := t.Must("swarm.node_identity", nil)
		if ident["swarmActive"] != false || Str(ident, "role") != "" || Str(ident, "swarmNodeId") != "" ||
			Str(ident, "engineVersion") == "" || Str(ident, "hostname") == "" {
			t.Fatalf("swarm.node_identity = %s", coreJSON(ident))
		}

		swarmClusterSecrets(t)
		swarmClusterCandidates(t)
		swarmClusterReads(t)
	})
}

// swarmClusterSecrets reads the join tokens and the (empty) unlock key.
func swarmClusterSecrets(t *T) {
	t.Helper()
	tokens := t.Must("swarm.join_tokens", nil)
	if !strings.HasPrefix(Str(tokens, "worker"), "SWMTKN-1-") || !strings.HasPrefix(Str(tokens, "manager"), "SWMTKN-1-") ||
		Str(tokens, "worker") == Str(tokens, "manager") {
		t.Fatalf("swarm.join_tokens = %v", tokens)
	}
	// No autolock on the estate's swarm, so no unlock key.
	if k := t.Must("swarm.unlock_key", nil); Str(k, "unlockKey") != "" {
		t.Fatalf("swarm.unlock_key = %v, want empty (autolock is off)", k)
	}
}

// swarmClusterCandidates checks the estate's other remote environments are
// Easy Join candidates, typed agent, and the manager itself and the local
// environment are not. Read only: they are never passed to
// swarm.join_environments.
func swarmClusterCandidates(t *T) {
	t.Helper()
	cands := Items(t.Must("swarm.join_candidates", nil))
	for _, role := range []string{harness.RoleAgent, harness.RoleEdge} {
		c := FindItem(cands, "environmentId", pv3EnvID(t, role))
		if c == nil || Str(c, "environmentType") != "agent" || Str(c, "environmentName") == "" {
			t.Fatalf("swarm.join_candidates lacks the %s environment as an agent: %s", role, coreJSON(cands))
		}
	}
	for _, not := range []string{t.EnvID(), "0"} {
		if FindItem(cands, "environmentId", not) != nil {
			t.Fatalf("swarm.join_candidates lists environment %s: %s", not, coreJSON(cands))
		}
	}
}

// swarmClusterReads reads the manager node and the cluster-wide task list,
// as the swarm reads describe them: the leader is the manager whose
// managerAddress swarm.join takes.
func swarmClusterReads(t *T) {
	t.Helper()
	nodes := Items(t.Must("swarm_node.list", map[string]any{"limit": 100}))
	var mgr map[string]any
	for _, n := range nodes {
		if Str(n, "role") == "manager" && Str(n, "managerStatus") == "leader" {
			mgr = n
		}
	}
	if mgr == nil || !strings.HasSuffix(Str(mgr, "managerAddress"), ":2377") {
		t.Fatalf("swarm_node.list shows no leader with a managerAddress: %s", coreJSON(nodes))
	}
	got := t.Must("swarm_node.get", map[string]any{"nodeId": Str(mgr, "id")})
	if Str(got, "role") != "manager" || Str(got, "status") != "ready" || Str(got, "engineVersion") == "" {
		t.Fatalf("swarm_node.get(manager) = %s", coreJSON(got))
	}
	t.MustFail("swarm_node.get", map[string]any{"nodeId": "nonexistentnode0000000000"}, false)
	if tasks := t.Must("swarm_task.list", map[string]any{"limit": 5}); !swv3IsList(tasks["items"]) {
		t.Fatalf("swarm_task.list = %s", coreJSON(tasks))
	}
}
