// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import "testing"

// TestSwarmNodeV3_EstateReads reads the estate's own single-node swarm
// (the Swarm environment, shared by every swarm scenario) on every surface:
// list with its fields, search and paging, get of the leader, the leader's
// tasks, and the refusals of an unknown node and of an environment outside
// any swarm. It never writes: node changes, bindings and deployments run on
// TestSwarm_MultiNode's swarm of its own.
func TestSwarmNodeV3_EstateReads(t *testing.T) {
	EachSurfaceWith(t, Options{Env: Swarm}, func(t *T) {
		leader := swarmManager(t)
		id, host := Str(leader, "id"), Str(leader, "hostname")
		if id == "" || host == "" || Str(leader, "status") != "ready" || Str(leader, "reachability") != "reachable" ||
			Str(leader, "engineVersion") == "" || Str(leader, "platform") == "" || swarmNum(leader, "version") <= 0 ||
			Str(leader, "managerAddress") == "" {
			t.Fatalf("the estate swarm's leader = %s", coreJSON(leader))
		}
		found := Items(t.Must("swarm_node.list", map[string]any{"search": host, "sort": "hostname", "order": "desc"}))
		if FindItem(found, "id", id) == nil {
			t.Fatalf("swarm_node.list search %s = %s, want the leader", host, coreJSON(found))
		}
		page := t.Must("swarm_node.list", map[string]any{"limit": 1})
		if len(Items(page)) != 1 || swarmNum(page, "pagination.totalItems") < 1 {
			t.Fatalf("swarm_node.list limit 1 = %s", coreJSON(page))
		}

		got := t.Must("swarm_node.get", map[string]any{"nodeId": id})
		if Str(got, "id") != id || Str(got, "hostname") != host || Str(got, "role") != "manager" ||
			swarmNum(got, "version") < swarmNum(leader, "version") {
			t.Fatalf("swarm_node.get of the leader = %s, want what the list shows: %s", coreJSON(got), coreJSON(leader))
		}
		tasks := t.Must("swarm_node.tasks", map[string]any{"nodeId": id, "limit": 100})
		if _, ok := tasks["items"].([]any); !ok {
			t.Fatalf("swarm_node.tasks of the leader = %s", coreJSON(tasks))
		}
		for _, task := range Items(tasks) {
			if Str(task, "nodeId") != id {
				t.Fatalf("swarm_node.tasks of the leader lists a task of node %s: %s", Str(task, "nodeId"), coreJSON(task))
			}
		}

		snWant(t, "swarm_node.get of an unknown node", t.MustFail("swarm_node.get", map[string]any{"nodeId": snUnknownNode}, false), "not found")
		snWant(t, "swarm_node.list outside a swarm", t.MustFail("swarm_node.list", snOn("0", nil), false), "409", "Swarm mode is not enabled")
		snWant(t, "swarm_node.tasks of an unknown node",
			t.MustFail("swarm_node.tasks", map[string]any{"nodeId": snUnknownNode}, false), "not found")
	})
}
