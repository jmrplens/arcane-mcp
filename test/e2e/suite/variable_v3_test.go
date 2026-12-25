// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"context"
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Scenarios of the variable domain on Arcane v3.2.1 (list, create, update,
// delete, sync and sync_status). Global variables are manager-wide and read
// by every project of the environments they apply to, so the scenarios run
// on manager b, whose only environment is the local one "0": a write there
// is pushed nowhere else. Every key is vrKey(label), upper case
// MCPE2E_VARIABLE_<RUN>_<SUR>_<LABEL>, no other variable is read, changed or
// deleted, and each one is deleted by the scenario and again in a Cleanup.
// Projects are named mcpe2e-variable-<run>-<surface>-<label>.

// vrKey is the key of this run and surface's variable label.
func vrKey(t *T, label string) string {
	return strings.ToUpper(fmt.Sprintf("mcpe2e_variable_%s_%s_%s", runID, t.Surface[:3], label))
}

// vrName names a project of this file's scenarios.
func vrName(t *T, label string) string {
	return fmt.Sprintf("mcpe2e-variable-%s-%s-%s", runID, t.Surface[:3], label)
}

// vrDrop deletes the variable id at the end of the scenario. The scenario
// deletes its variables itself, so a 404 (already gone) is not logged.
func vrDrop(t *T, id string) {
	params := map[string]any{"id": id}
	t.T.Cleanup(func() {
		res, err := t.caller.Call(context.Background(), "variable.delete", params, true)
		switch {
		case err != nil:
			t.Logf("cleanup variable.delete(%s): %v", id, err)
		case !res.IsError:
			ledger.cleanup(t, "variable.delete", t.Surface)
		case !strings.Contains(res.Text, "global variable not found"):
			t.Logf("cleanup variable.delete(%s) failed: %s", id, res.Text)
		}
	})
}

// vrWantFail runs an action that must fail and checks that the error holds
// every one of wants.
func vrWantFail(t *T, id string, params map[string]any, confirm bool, wants ...string) {
	t.Helper()
	msg := t.MustFail(id, params, confirm)
	for _, w := range wants {
		if !strings.Contains(msg, w) {
			t.Fatalf("%s(%v) confirm=%v = %q, want it to hold %q", id, params, confirm, msg, w)
		}
	}
}

// vrStatuses returns the sync statuses in a list (a sync or sync_status
// answer's items, or a mutation's syncResults).
func vrStatuses(v any) []map[string]any {
	raw, _ := v.([]any)
	out := make([]map[string]any, 0, len(raw))
	for _, r := range raw {
		if m, ok := r.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

// vrCheckStatuses checks that statuses are sorted by environmentId, never
// carry environmentName (Arcane fills it nowhere) and record environment
// "0" as synced, and returns the entry of "0".
func vrCheckStatuses(t *T, what string, statuses []map[string]any) map[string]any {
	t.Helper()
	ids := make([]string, 0, len(statuses))
	for _, st := range statuses {
		ids = append(ids, Str(st, "environmentId"))
		if _, has := st["environmentName"]; has {
			t.Fatalf("%s: a status carries environmentName: %s", what, coreRaw(statuses))
		}
	}
	if !slices.IsSorted(ids) {
		t.Fatalf("%s: statuses not sorted by environmentId: %v", what, ids)
	}
	local := FindItem(statuses, "environmentId", "0")
	if local == nil || Str(local, "status") != "synced" || Str(local, "lastSyncedAt") == "" || Str(local, "error") != "" {
		t.Fatalf("%s: environment 0 is not synced: %s", what, coreRaw(statuses))
	}
	return local
}

// vrScope is a variable's scope as "all" or its environment list.
func vrScope(v map[string]any) string {
	ids := Str(v, "environmentIds")
	if Str(v, "allEnvironments") == "true" && (ids == "" || ids == "[]") {
		return "all"
	}
	if Str(v, "allEnvironments") == "false" {
		return ids
	}
	return "inconsistent: allEnvironments=" + Str(v, "allEnvironments") + " environmentIds=" + ids
}

// vrWant is what a variable must hold: its scope as vrScope spells it, and
// secret and inject as isSecret and injectIntoContainers.
type vrWant struct {
	key, value, scope string
	secret, inject    bool
}

// vrCheck checks what a variable holds against want, and that it carries its
// id and timestamps.
func vrCheck(t *T, what string, v map[string]any, want vrWant) {
	t.Helper()
	if v == nil {
		t.Fatalf("%s: variable missing", what)
	}
	if Str(v, "id") == "" || Str(v, "key") != want.key || Str(v, "value") != want.value ||
		Str(v, "isSecret") != strconv.FormatBool(want.secret) || vrScope(v) != want.scope ||
		Str(v, "injectIntoContainers") != strconv.FormatBool(want.inject) ||
		Str(v, "createdAt") == "" || Str(v, "updatedAt") == "" {
		t.Fatalf("%s = %s, want key %s value %q isSecret %v scope %s injectIntoContainers %v",
			what, coreRaw(v), want.key, want.value, want.secret, want.scope, want.inject)
	}
}

// vrCreate creates a variable, deletes it in a Cleanup, checks the answer
// (the variable and environment 0 synced in syncResults) and returns its id.
func vrCreate(t *T, params map[string]any, value string, secret bool, scope string, inject bool) string {
	t.Helper()
	created := t.Must("variable.create", params)
	v, _ := created["variable"].(map[string]any)
	id := Str(v, "id")
	if id == "" {
		t.Fatalf("variable.create(%v) = %s", params, coreRaw(created))
	}
	vrDrop(t, id)
	key, _ := params["key"].(string)
	key = strings.TrimSpace(key) // Arcane trims the key
	vrCheck(t, "variable.create "+key, v, vrWant{key: key, value: value, scope: scope, secret: secret, inject: inject})
	vrCheckStatuses(t, "variable.create syncResults", vrStatuses(created["syncResults"]))
	return id
}

// vrUpdate runs variable.update (with confirm when value is sent, as it
// asks) and returns the updated variable, checking environment 0 synced.
func vrUpdate(t *T, params map[string]any) map[string]any {
	t.Helper()
	_, withValue := params["value"]
	var res map[string]any
	if withValue {
		res = t.MustConfirm("variable.update", params)
	} else {
		res = t.Must("variable.update", params)
	}
	vrCheckStatuses(t, "variable.update syncResults", vrStatuses(res["syncResults"]))
	v, _ := res["variable"].(map[string]any)
	if Str(v, "id") != params["id"] {
		t.Fatalf("variable.update(%v) = %s", params, coreRaw(res))
	}
	return v
}

// vrList lists the variables and returns those of this scenario (keyed by
// id) among ids, failing when the list holds no items array.
func vrList(t *T, ids ...string) map[string]map[string]any {
	t.Helper()
	data := t.Must("variable.list", nil)
	if _, ok := data["items"].([]any); !ok {
		t.Fatalf("variable.list has no items list: %.2000s", coreRaw(data))
	}
	out := map[string]map[string]any{}
	for _, id := range ids {
		if v := FindItem(Items(data), "id", id); v != nil {
			out[id] = v
		}
	}
	return out
}

// vrOrder lists the variables (asserted) and returns their ids in the
// order variable.list gives them.
func vrOrder(t *T) []string {
	t.Helper()
	items := Items(t.Must("variable.list", nil))
	out := make([]string, 0, len(items))
	for _, it := range items {
		out = append(out, Str(it, "id"))
	}
	return out
}

// TestVariableV3 drives every variable action on each surface, on manager
// b: create and its refusals (key, scope, unknown environment, a clash),
// the same key once for all environments and once scoped, list, update of
// each field with its refusals and the confirmation a value asks for, a
// project that proves precedence, injection and secret interpolation,
// delete with its 404 and the project's fallback, sync and sync_status.
func TestVariableV3(t *testing.T) {
	EachSurfaceWith(t, Options{Env: BLocal}, func(t *T) {
		// k1 sorts before k2, so the list's order (created_at, key) puts a
		// and b before s even when their timestamps tie.
		k1, k2 := vrKey(t, "one"), vrKey(t, "two")
		vrCheckCreateRefusals(t, k1)

		// The same key once for all environments and once scoped to "0".
		aID := vrCreate(t, map[string]any{"key": k1, "value": "global", "allEnvironments": true}, "global", false, "all", false)
		bID := vrCreate(t, map[string]any{"key": k1, "value": "scoped", "environmentIds": []any{"0", " 0 "}}, "scoped", false, `["0"]`, false)
		vrWantFail(t, "variable.create", map[string]any{"key": k1, "value": "x", "allEnvironments": true}, false,
			"409", "already exists for an overlapping environment scope")
		vrWantFail(t, "variable.create", map[string]any{"key": k1, "value": "x", "environmentIds": []any{"0"}}, false,
			"409", "already exists for an overlapping environment scope")
		// Surrounding whitespace is trimmed from the key.
		sID := vrCreate(t, map[string]any{"key": " " + k2 + " ", "value": "plain-one", "environmentIds": []any{"0"}}, "plain-one", false, `["0"]`, false)

		got := vrList(t, aID, bID, sID)
		vrCheck(t, "variable.list a", got[aID], vrWant{key: k1, value: "global", scope: "all"})
		vrCheck(t, "variable.list b", got[bID], vrWant{key: k1, value: "scoped", scope: `["0"]`})
		vrCheck(t, "variable.list s", got[sID], vrWant{key: k2, value: "plain-one", scope: `["0"]`})
		if order := vrOrder(t); slices.Index(order, aID) > slices.Index(order, sID) || slices.Index(order, bID) > slices.Index(order, sID) {
			t.Fatalf("variable.list not oldest first: a %s, b %s, s %s in %v", aID, bID, sID, order)
		}

		vrCheckUpdateRefusals(t, k1, aID, sID)

		// Fields sent alone, none needing confirm: environmentIds is
		// ignored on an all-environments variable, injectIntoContainers and
		// isSecret change, the value is kept (encrypted for the secret).
		vrCheck(t, "variable.update a environmentIds", vrUpdate(t, map[string]any{"id": aID, "environmentIds": []any{"0"}}),
			vrWant{key: k1, value: "global", scope: "all"})
		vrCheck(t, "variable.update b inject", vrUpdate(t, map[string]any{"id": bID, "injectIntoContainers": true}),
			vrWant{key: k1, value: "scoped", scope: `["0"]`, inject: true})
		vrCheck(t, "variable.update s isSecret", vrUpdate(t, map[string]any{"id": sID, "isSecret": true}),
			vrWant{key: k2, scope: `["0"]`, secret: true})
		got = vrList(t, aID, bID, sID)
		vrCheck(t, "variable.list a after update", got[aID], vrWant{key: k1, value: "global", scope: "all"})
		vrCheck(t, "variable.list b after update", got[bID], vrWant{key: k1, value: "scoped", scope: `["0"]`, inject: true})
		vrCheck(t, "variable.list s after update", got[sID], vrWant{key: k2, scope: `["0"]`, secret: true})

		status := t.Must("variable.sync_status", nil)
		vrCheckStatuses(t, "variable.sync_status", Items(status))

		// A project: the scoped value wins over the all-environments one,
		// is injected into the container (the shell reads $K1), and the
		// secret interpolates its decrypted value.
		pullTestImage(t)
		compose := "services:\n  web:\n    image: busybox:1.37\n    command: [\"sh\", \"-c\", \"echo var-${" + k1 + ":-unset} inj-[$$" + k1 +
			"] sec-${" + k2 + ":-unset}; trap 'exit 0' TERM; while true; do sleep 1; done\"]\n"
		pid := Str(projCreate(t, vrName(t, "proj"), compose, "", nil, nil), "id")
		t.Must("project.deploy", map[string]any{"action": "up", "projectId": pid})
		t.Cleanup("project.lifecycle", map[string]any{"action": "down", "projectId": pid})
		projWaitLogs(t, pid, "var-scoped inj-[scoped] sec-plain-one")

		// A secret made readable needs a new value, which asks for confirm.
		vrWantFail(t, "variable.update", map[string]any{"id": sID, "isSecret": false}, false,
			"400", "a new value is required when making a secret variable readable")
		vrCheck(t, "variable.update s readable", vrUpdate(t, map[string]any{"id": sID, "isSecret": false, "value": "plain-two"}),
			vrWant{key: k2, value: "plain-two", scope: `["0"]`})
		vrCheck(t, "variable.list s readable", vrList(t, sID)[sID], vrWant{key: k2, value: "plain-two", scope: `["0"]`})

		vrCheckDelete(t, bID)
		if _, still := vrList(t, aID, bID, sID)[bID]; still {
			t.Fatalf("variable %s still listed after delete", bID)
		}

		// Without the scoped variable the project falls back to the
		// all-environments one, which is not injected.
		t.Must("project.deploy", map[string]any{"action": "up", "projectId": pid})
		projWaitLogs(t, pid, "var-global inj-[] sec-plain-two")

		// With the scoped one gone, narrowing a to "0" no longer clashes.
		vrCheck(t, "variable.update a narrowed", vrUpdate(t, map[string]any{"id": aID, "allEnvironments": false, "environmentIds": []any{"0"}}),
			vrWant{key: k1, value: "global", scope: `["0"]`})

		vrCheckSync(t, aID, sID)

		for _, id := range []string{aID, sID} {
			t.MustConfirm("variable.delete", map[string]any{"id": id})
		}
		if left := vrList(t, aID, sID); len(left) != 0 {
			t.Fatalf("variables still listed after delete: %s", coreRaw(left))
		}
	})
}

// TestVariableV350_Builtins deploys a project that uses the two variables
// Arcane v3.5.0 gives every Compose file (#5475), on manager b and on an
// agent: the environment's name, and an address or nothing (on the agent the
// one its connection comes from), substituted and not injected, with no row
// in variable.list. On manager b a variable of the same key replaces the name
// while it exists.
func TestVariableV350_Builtins(t *testing.T) {
	const nameKey, ipKey = "ARCANE_AGENT_NAME", "ARCANE_AGENT_IP"
	for _, env := range []Env{BLocal, Agent} {
		t.Run(env.Role, func(t *testing.T) {
			EachSurfaceWith(t, Options{Env: env}, func(t *T) {
				list := Items(t.Must("variable.list", nil))
				if FindItem(list, "key", nameKey) != nil || FindItem(list, "key", ipKey) != nil {
					t.Fatalf("variable.list shows a built-in variable: %s", coreRaw(list))
				}
				environment := t.Must("environment.get", map[string]any{"environmentId": t.EnvID()})
				envName := Str(environment, "name")
				if envName == "" {
					t.Fatal("environment.get gives no name")
				}
				p := vpNewProject(t, "builtin", nameKey)
				p.deploy(envName, "")

				ip := vpNewProject(t, "builtin-ip", ipKey)
				t.Must("project.deploy", map[string]any{"action": "up", "projectId": ip.id})
				projWaitLogs(t, ip.id, "sub-", "inj-[]")
				lines := Str(t.Must("project.logs", map[string]any{"projectId": ip.id, "tail": "50", "seconds": 1}), "lines")
				_, rest, _ := strings.Cut(lines, "sub-")
				value, _, _ := strings.Cut(rest, " ")
				if value != "unset" && net.ParseIP(value) == nil {
					t.Fatalf("%s = %q, want an address or nothing", ipKey, value)
				}
				t.Logf("%s on %s = %s", ipKey, env.Role, value)

				if env != BLocal {
					// The address the manager sees the agent's connection come from.
					if public := Str(environment, "agentHost.publicIp"); public == "" || value != public {
						t.Fatalf("%s = %q, want the publicIp %q of environment.get", ipKey, value, public)
					}
					return
				}
				vpCheckEnvFile(t, "arcane-b", false, nil, []string{nameKey, ipKey})
				id := vrCreate(t, map[string]any{"key": nameKey, "value": "own-" + t.Surface, "environmentIds": []any{"0"}}, "own-"+t.Surface, false, `["0"]`, false)
				p.deploy("own-"+t.Surface, "")
				t.MustConfirm("variable.delete", map[string]any{"id": id})
				p.deploy(envName, "")
			})
		})
	}
}

// vrCheckCreateRefusals checks the refusals of a create: an invalid key,
// no scope, an empty scope list and an unknown environment.
func vrCheckCreateRefusals(t *T, key string) {
	t.Helper()
	for _, bad := range []string{"", "   ", "1" + key, strings.ReplaceAll(key, "_", "-")} {
		vrWantFail(t, "variable.create", map[string]any{"key": bad, "value": "x", "allEnvironments": true}, false,
			"invalid key", "use letters, numbers, and underscores")
	}
	vrWantFail(t, "variable.create", map[string]any{"key": key, "value": "x"}, false,
		"400", "at least one environment is required")
	vrWantFail(t, "variable.create", map[string]any{"key": key, "value": "x", "environmentIds": []any{" ", ""}}, false,
		"400", "at least one environment is required")
	vrWantFail(t, "variable.create", map[string]any{"key": key, "value": "x", "environmentIds": []any{"0", vrName(t, "no-such-env")}}, false,
		"400", "one or more environments do not exist")
}

// vrCheckUpdateRefusals checks the refusals of an update: a value without
// confirm (destructive when value is sent, with the confirm note), an
// unknown id, a scope left empty, and a key or scope that clashes.
func vrCheckUpdateRefusals(t *T, k1, aID, sID string) {
	t.Helper()
	vrWantFail(t, "variable.update", map[string]any{"id": sID, "value": "unconfirmed"}, false,
		"destructive when", "The value sent replaces the stored one")
	vrWantFail(t, "variable.update", map[string]any{"id": "00000000-0000-4000-8000-000000000000", "injectIntoContainers": true}, false,
		"404", "global variable not found")
	vrWantFail(t, "variable.update", map[string]any{"id": aID, "allEnvironments": false}, false,
		"400", "at least one environment is required")
	// a narrowed to "0" would overlap the scoped variable with its key.
	vrWantFail(t, "variable.update", map[string]any{"id": aID, "allEnvironments": false, "environmentIds": []any{"0"}}, false,
		"409", "already exists for an overlapping environment scope")
	vrWantFail(t, "variable.update", map[string]any{"id": sID, "key": k1}, false,
		"409", "already exists for an overlapping environment scope")
	vrWantFail(t, "variable.update", map[string]any{"id": sID, "key": "bad-key"}, false,
		"invalid key")
}

// vrCheckDelete deletes a variable: without confirm it is refused, the
// answer holds syncResults and no variable, a second delete is a 404.
func vrCheckDelete(t *T, id string) {
	t.Helper()
	msg := t.MustFail("variable.delete", map[string]any{"id": id}, false)
	if !strings.Contains(strings.ToLower(msg), "confirm") {
		t.Fatalf("variable.delete without confirm = %q, want a confirmation refusal", msg)
	}
	res := t.MustConfirm("variable.delete", map[string]any{"id": id})
	if _, has := res["variable"]; has {
		t.Fatalf("variable.delete answer carries a variable: %s", coreRaw(res))
	}
	vrCheckStatuses(t, "variable.delete syncResults", vrStatuses(res["syncResults"]))
	vrWantFail(t, "variable.delete", map[string]any{"id": id}, true, "404", "global variable not found")
}

// vrCheckSync resends the variables: environment 0 is synced again, later
// than before the call, sync_status reads the same, and no variable is
// deleted or changed.
func vrCheckSync(t *T, ids ...string) {
	t.Helper()
	before := vrList(t, ids...)
	start := time.Now().Add(-2 * time.Second)
	synced := t.Must("variable.sync", nil)
	local := vrCheckStatuses(t, "variable.sync", Items(synced))
	at, err := time.Parse(time.RFC3339Nano, Str(local, "lastSyncedAt"))
	if err != nil || at.Before(start) {
		t.Fatalf("variable.sync lastSyncedAt of 0 = %q, want a time after %s (%v)", Str(local, "lastSyncedAt"), start.Format(time.RFC3339), err)
	}
	after := t.Must("variable.sync_status", nil)
	got := vrCheckStatuses(t, "variable.sync_status after sync", Items(after))
	if gotAt, gotErr := time.Parse(time.RFC3339Nano, Str(got, "lastSyncedAt")); gotErr != nil || gotAt.Before(at) {
		t.Fatalf("variable.sync_status lastSyncedAt of 0 = %s, variable.sync said %s", Str(got, "lastSyncedAt"), Str(local, "lastSyncedAt"))
	}
	now := vrList(t, ids...)
	for _, id := range ids {
		if coreRaw(before[id]) != coreRaw(now[id]) {
			t.Fatalf("variable %s changed by variable.sync: %s, then %s", id, coreRaw(before[id]), coreRaw(now[id]))
		}
	}
}
