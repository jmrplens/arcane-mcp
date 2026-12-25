// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/test/e2e/harness"
)

// Scenarios of the swarm_task domain on Arcane v3.2.1 (one action,
// swarm_task.list). They run on the estate's Swarm environment, where other
// agents' services live too, so every assertion is about this surface's own
// services, found by their name prefix.

// stPrefix is the name prefix of this run and surface's services.
func stPrefix(t *T) string {
	return fmt.Sprintf("mcpe2e-swarm_task-%s-%s-", runID, t.Surface[:3])
}

// stService creates a busybox service named stPrefix+label with the given
// command, restart policy, mode and placement constraints, and deletes it
// in a Cleanup. It returns the service's ID and name.
func stService(t *T, label, cmd string, restart, mode map[string]any, constraints []any) (id, name string) {
	t.Helper()
	name = stPrefix(t) + label
	tmpl := map[string]any{
		"ContainerSpec": map[string]any{
			"Image":           swarmBusybox,
			"Command":         []any{"sh", "-c", cmd},
			"StopGracePeriod": 2_000_000_000,
		},
		"RestartPolicy": restart,
	}
	if constraints != nil {
		tmpl["Placement"] = map[string]any{"Constraints": constraints}
	}
	created := t.Must("swarm_service.create", map[string]any{"spec": map[string]any{
		"Name":         name,
		"Labels":       map[string]any{"arcane-mcp-e2e": runID},
		"TaskTemplate": tmpl,
		"Mode":         mode,
	}})
	id = Str(created, "id")
	if id == "" {
		t.Fatalf("swarm_service.create %s = %v", name, created)
	}
	stDropService(t, id)
	return id, name
}

// stDropService deletes a service at the end of the scenario. The scenario
// deletes one of its services itself, so a 404 (already gone) is not
// logged as a failed cleanup.
func stDropService(t *T, id string) {
	params := map[string]any{"serviceId": id}
	t.T.Cleanup(func() {
		res, err := t.caller.Call(context.Background(), "swarm_service.delete", params, platformConfirm("swarm_service.delete"))
		switch {
		case err != nil:
			t.Logf("cleanup swarm_service.delete(%s): %v", id, err)
		case !res.IsError:
			ledger.cleanup(t, "swarm_service.delete", t.Surface)
		case !strings.Contains(res.Text, "404"):
			t.Logf("cleanup swarm_service.delete(%s) failed: %s", id, res.Text)
		}
	})
}

// stList runs swarm_task.list (asserted) and returns its data and items.
func stList(t *T, params map[string]any) (data map[string]any, items []map[string]any) {
	t.Helper()
	data = t.Must("swarm_task.list", params)
	if _, ok := data["items"].([]any); !ok {
		t.Fatalf("swarm_task.list(%v) has no items list: %.2000s", params, coreRaw(data))
	}
	return data, Items(data)
}

// stOf keeps the tasks of one service.
func stOf(items []map[string]any, serviceID string) []map[string]any {
	var out []map[string]any
	for _, it := range items {
		if Str(it, "serviceId") == serviceID {
			out = append(out, it)
		}
	}
	return out
}

// stMine keeps the tasks of this surface's services.
func stMine(t *T, items []map[string]any) []map[string]any {
	var out []map[string]any
	for _, it := range items {
		if strings.HasPrefix(Str(it, "serviceName"), stPrefix(t)) {
			out = append(out, it)
		}
	}
	return out
}

// stIDs lists the tasks' IDs in order.
func stIDs(items []map[string]any) []string {
	out := make([]string, 0, len(items))
	for _, it := range items {
		out = append(out, Str(it, "id"))
	}
	return out
}

// stCount counts the tasks whose field equals value.
func stCount(items []map[string]any, field, value string) int {
	n := 0
	for _, it := range items {
		if Str(it, field) == value {
			n++
		}
	}
	return n
}

// stTime parses a task's createdAt.
func stTime(t *T, it map[string]any) time.Time {
	t.Helper()
	ts, err := time.Parse(time.RFC3339Nano, Str(it, "createdAt"))
	if err != nil {
		t.Fatalf("task createdAt %q: %v", Str(it, "createdAt"), err)
	}
	return ts
}

// stFixture is one surface's services on the Swarm environment and the
// manager node the pinned ones run on.
type stFixture struct {
	prefix            string
	mgrID, mgrHost    string
	okID, okName      string // replicated 1, pinned to the manager, running
	globID, globName  string // global, pinned to the manager, running
	failID, failName  string // exits 3, restarted once: two failed tasks
	pendID, pendName  string // unsatisfiable constraint: one pending task
	tasks             []map[string]any
	okTask            string // the running replica's task ID
	expectedTaskCount int
}

// stSetup creates the four services and waits until their tasks settle:
// ok and glob running, fail failed twice (the first try and its one
// restart), pend pending.
func stSetup(t *T) *stFixture {
	t.Helper()
	swarmPull(t, "busybox", "1.37")
	mgr := swarmManager(t)
	f := &stFixture{prefix: stPrefix(t), mgrID: Str(mgr, "id"), mgrHost: Str(mgr, "hostname"), expectedTaskCount: 5}
	if f.mgrID == "" || f.mgrHost == "" {
		t.Fatalf("swarm manager node without id or hostname: %v", mgr)
	}
	onMgr := []any{"node.id==" + f.mgrID}
	loop := "trap 'exit 0' TERM; while true; do sleep 1; done"
	always := map[string]any{"Condition": "any", "Delay": 1_000_000_000}
	replicated := map[string]any{"Replicated": map[string]any{"Replicas": 1}}
	f.okID, f.okName = stService(t, "ok", loop, always, replicated, onMgr)
	f.globID, f.globName = stService(t, "glob", loop, always, map[string]any{"Global": map[string]any{}}, onMgr)
	f.failID, f.failName = stService(t, "fail", "exit 3",
		map[string]any{"Condition": "on-failure", "Delay": 1_000_000_000, "MaxAttempts": 1}, replicated, onMgr)
	f.pendID, f.pendName = stService(t, "pend", loop, always, replicated,
		[]any{"node.labels.mcpe2e-swarm-task==never"})

	t.Eventually(120*time.Second, "this surface's tasks to settle", func() bool {
		_, items := stList(t, map[string]any{"search": f.prefix, "limit": -1})
		f.tasks = items
		ok, glob, fail, pend := stOf(items, f.okID), stOf(items, f.globID), stOf(items, f.failID), stOf(items, f.pendID)
		return len(ok) == 1 && Str(ok[0], "currentState") == "running" &&
			len(glob) == 1 && Str(glob[0], "currentState") == "running" &&
			len(fail) == 2 && stCount(fail, "currentState", "failed") == 2 &&
			len(pend) == 1 && Str(pend[0], "currentState") == "pending"
	})
	if got := stMine(t, f.tasks); len(got) != len(f.tasks) || len(f.tasks) != f.expectedTaskCount {
		t.Fatalf("search=%s gave tasks of other services or not %d tasks: %v", f.prefix, f.expectedTaskCount, stIDs(f.tasks))
	}
	f.okTask = Str(stOf(f.tasks, f.okID)[0], "id")
	return f
}

// TestSwarmTaskV3_List drives swarm_task.list over this surface's own
// services on the Swarm environment: a running replica (slot 1), a global
// task (no slot), a failing service that is restarted once (a failed task
// kept as history beside its replacement) and a service no node can run (a
// pending task with no node and no container). It checks each task's
// fields as Arcane v3.4.2 builds them, search (case, spaces, task ID and name,
// state, fields it does not match), sort and order, the pages and their
// totals, a deleted service's tasks going, and the 409 of an environment
// outside a swarm.
func TestSwarmTaskV3_List(t *testing.T) {
	EachSurfaceWith(t, Options{Env: Swarm}, func(t *T) {
		f := stSetup(t)
		stCheckFields(t, f)
		stCheckSearch(t, f)
		stCheckSort(t, f)
		stCheckPages(t, f)

		// A deleted service's tasks go.
		t.MustConfirm("swarm_service.delete", map[string]any{"serviceId": f.pendID})
		t.Eventually(60*time.Second, "the deleted service's task to go", func() bool {
			_, items := stList(t, map[string]any{"search": f.pendName, "limit": -1})
			return len(stOf(items, f.pendID)) == 0
		})

		stCheckRefusals(t)
	})
}

// stCheckReplica checks the running replica's task: the name
// <service>.<slot> and an empty error since Arcane v3.4.2 (#5549, v3.4.1
// answered Docker's empty name and the status message started), slot 1
// and the manager node.
func stCheckReplica(t *T, f *stFixture) {
	t.Helper()
	ok := stOf(f.tasks, f.okID)[0]
	want := map[string]string{
		"serviceName": f.okName, "nodeId": f.mgrID, "nodeName": f.mgrHost, "desiredState": "running",
		"currentState": "running", "image": swarmBusybox, "name": f.okName + ".1", "error": "",
	}
	for field, value := range want {
		if Str(ok, field) != value {
			t.Fatalf("running replica task %s = %q, want %q: %v", field, Str(ok, field), value, ok)
		}
	}
	if swarmNum(ok, "slot") != 1 || Str(ok, "containerId") == "" || Str(ok, "createdAt") == "" || Str(ok, "updatedAt") == "" {
		t.Fatalf("running replica task = %v", ok)
	}
	// Only the aggregate (comma) branch tags tasks with their environment.
	if _, has := ok["environmentId"]; has {
		t.Fatalf("single-environment task carries environmentId: %v", ok)
	}
}

// stCheckFields checks every task's fields as NewSwarmTaskSummary builds
// them.
func stCheckFields(t *T, f *stFixture) {
	t.Helper()
	stCheckReplica(t, f)

	// The global task: no slot, so named after its node (v3.4.2).
	glob := stOf(f.tasks, f.globID)[0]
	if Str(glob, "serviceName") != f.globName || Str(glob, "nodeId") != f.mgrID || Str(glob, "containerId") == "" ||
		swarmNum(glob, "slot") > 0 || Str(glob, "name") != f.globName+"."+f.mgrID {
		t.Fatalf("global task = %v", glob)
	}

	// The failed service: the failure and its restart are both kept, the
	// first as history (desiredState shutdown), under the slot's one name.
	fail := stOf(f.tasks, f.failID)
	for _, task := range fail {
		if Str(task, "serviceName") != f.failName || swarmNum(task, "slot") != 1 || Str(task, "name") != f.failName+".1" ||
			!strings.Contains(Str(task, "error"), "non-zero exit (3)") {
			t.Fatalf("failed task = %v", task)
		}
	}
	if stCount(fail, "desiredState", "shutdown") < 1 {
		t.Fatalf("the restarted task is not kept as history (desiredState shutdown): %v", fail)
	}

	// The pending task: no node, no container.
	pend := stOf(f.tasks, f.pendID)[0]
	if Str(pend, "serviceName") != f.pendName || Str(pend, "nodeId") != "" || Str(pend, "nodeName") != "" ||
		Str(pend, "containerId") != "" || !strings.Contains(Str(pend, "error"), "no suitable node") {
		t.Fatalf("pending task = %v", pend)
	}
}

// stCheckSearch checks what search matches: case-insensitive and trimmed,
// task ID, state and node hostname, never image or service ID.
func stCheckSearch(t *T, f *stFixture) {
	t.Helper()
	if _, items := stList(t, map[string]any{"search": "  " + strings.ToUpper(f.okName) + " ", "limit": -1}); !slices.Equal(stIDs(items), []string{f.okTask}) {
		t.Fatalf("search by the upper-cased, padded service name = %v, want [%s]", stIDs(items), f.okTask)
	}
	if _, items := stList(t, map[string]any{"search": f.okTask}); !slices.Equal(stIDs(items), []string{f.okTask}) {
		t.Fatalf("search by task ID = %v, want [%s]", stIDs(items), f.okTask)
	}
	// The task name, <service>.<slot> since v3.4.2.
	if _, items := stList(t, map[string]any{"search": f.okName + ".1", "limit": -1}); !slices.Equal(stIDs(items), []string{f.okTask}) {
		t.Fatalf("search by task name %s.1 = %v, want [%s]", f.okName, stIDs(items), f.okTask)
	}
	// A state (Docker's own word) finds the failed tasks of this surface.
	_, failed := stList(t, map[string]any{"search": "failed", "limit": -1})
	if len(stOf(failed, f.failID)) != 2 || len(stOf(failed, f.okID)) != 0 {
		t.Fatalf("search=failed: %d tasks of the failed service, %d of the running one", len(stOf(failed, f.failID)), len(stOf(failed, f.okID)))
	}
	// The node's hostname: the manager's tasks, not the unscheduled one.
	_, onNode := stList(t, map[string]any{"search": f.mgrHost, "limit": -1})
	if len(stOf(onNode, f.okID)) != 1 || len(stOf(onNode, f.globID)) != 1 || len(stOf(onNode, f.pendID)) != 0 {
		t.Fatalf("search by node hostname %s: ok %d, glob %d, pend %d task(s)", f.mgrHost,
			len(stOf(onNode, f.okID)), len(stOf(onNode, f.globID)), len(stOf(onNode, f.pendID)))
	}
	for _, q := range []string{swarmBusybox, f.okID} {
		if _, items := stList(t, map[string]any{"search": q, "limit": -1}); len(stMine(t, items)) != 0 {
			t.Fatalf("search=%s matched this surface's tasks: %v", q, stIDs(stMine(t, items)))
		}
	}
}

// stSorted lists this surface's tasks with extra parameters and checks that
// each item is not less than the one before it by less.
func stSorted(t *T, f *stFixture, extra map[string]any, less func(a, b map[string]any) bool) {
	t.Helper()
	p := map[string]any{"search": f.prefix, "limit": -1}
	maps.Copy(p, extra)
	_, items := stList(t, p)
	if len(items) != f.expectedTaskCount {
		t.Fatalf("swarm_task.list(%v) = %d tasks, want %d", p, len(items), f.expectedTaskCount)
	}
	for i := 1; i < len(items); i++ {
		if less(items[i], items[i-1]) {
			t.Fatalf("swarm_task.list(%v) out of order at %d: %v", p, i, stIDs(items))
		}
	}
}

// stCheckSort checks sort and order: created desc and DESC (ascending),
// state, service, nodeName, currentState, desiredState and an unknown key
// (by service name).
func stCheckSort(t *T, f *stFixture) {
	t.Helper()
	newer := func(a, b map[string]any) bool { return stTime(t, a).After(stTime(t, b)) }
	older := func(a, b map[string]any) bool { return stTime(t, a).Before(stTime(t, b)) }
	byField := func(field string) func(a, b map[string]any) bool {
		return func(a, b map[string]any) bool { return Str(a, field) < Str(b, field) }
	}
	stSorted(t, f, map[string]any{"sort": "created", "order": "desc"}, newer)
	stSorted(t, f, map[string]any{"sort": "created", "order": "DESC"}, older) // only lower-case desc reverses
	stSorted(t, f, map[string]any{"sort": "state"}, byField("currentState"))
	stSorted(t, f, map[string]any{"sort": "service"}, byField("serviceName"))
	// Keys Arcane v3.5.0 added. By service name these tasks are out of
	// order for each of them, so an unknown key would fail. That does not
	// hold for name: TestSwarmStackV3_SortKeys checks it.
	for _, field := range []string{"nodeName", "currentState", "desiredState"} {
		stSorted(t, f, map[string]any{"sort": field}, byField(field))
	}
	stSorted(t, f, map[string]any{"sort": "bogus"}, byField("serviceName"))
}

// stCheckPages checks the pages and their totals.
func stCheckPages(t *T, f *stFixture) {
	t.Helper()
	n := int64(f.expectedTaskCount)
	first, one := stList(t, map[string]any{"search": f.prefix, "limit": 1, "sort": "service"})
	if len(one) != 1 || swarmNum(first, "pagination.totalItems") != n ||
		swarmNum(first, "pagination.grandTotalItems") < n || Str(first, "pagination.hasNextPage") != "true" {
		t.Fatalf("first page of 1 = %d items, pagination %v", len(one), first["pagination"])
	}
	last, lastItems := stList(t, map[string]any{"search": f.prefix, "limit": 2, "start": n - 1, "sort": "service"})
	if len(lastItems) != 1 || Str(last, "pagination.hasNextPage") != "false" {
		t.Fatalf("page start=%d limit=2 = %d items, pagination %v", n-1, len(lastItems), last["pagination"])
	}
	if _, past := stList(t, map[string]any{"search": f.prefix, "start": n}); len(past) != 0 {
		t.Fatalf("page past the end = %v", stIDs(past))
	}
	if _, all := stList(t, map[string]any{"search": f.prefix, "limit": 0, "start": 3}); int64(len(all)) != n {
		t.Fatalf("limit=0 (start ignored) = %d tasks, want %d", len(all), n)
	}
}

// stCheckRefusals checks the 409 of engines outside a swarm (local 0 and
// the Agent environment) and this server's refusal of a comma list.
func stCheckRefusals(t *T) {
	t.Helper()
	a, err := estate.Manager(harness.ManagerA)
	if err != nil {
		t.Fatal(err)
	}
	agentEnv, err := a.EnvironmentID(harness.RoleAgent)
	if err != nil {
		t.Fatal(err)
	}
	for _, env := range []string{"0", agentEnv} {
		if msg := t.MustFail("swarm_task.list", map[string]any{"environmentId": env}, false); !strings.Contains(msg, "Swarm mode is not enabled") {
			t.Fatalf("swarm_task.list on environment %s outside a swarm: %s", env, msg)
		}
	}
	if msg := t.MustFail("swarm_task.list", map[string]any{"environmentId": "0," + t.EnvID()}, false); !strings.Contains(msg, "environmentId names one environment") {
		t.Fatalf("swarm_task.list on a comma list: %s", msg)
	}
}
