// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"context"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

// Scenarios of the podman_secret domain on Arcane v3.2.1 (create, list,
// get, update and delete). They run on the estate's Podman environment
// (Podman 5.8 with systemd, the agent beside it), whose secrets are
// host-wide and shared with the other agents' scenarios: every secret is
// named psPrefix+label, every list passes search, and the values are short
// fake ones that never appear in a message.

// psPrefix is the name prefix of this run and surface's secrets,
// mcpe2e-podman_secret-<run>-<surface>-.
func psPrefix(t *T) string {
	return fmt.Sprintf("mcpe2e-podman_secret-%s-%s-", runID, t.Surface[:3])
}

// psValue is a short fake secret value.
func psValue(label string) string {
	return "fake-value-" + label
}

// psID is the shape of a Podman secret ID: 25 hex digits.
var psID = regexp.MustCompile(`^[0-9a-f]{25}$`)

// psDrop deletes the secret name at the end of the scenario. The scenario
// deletes its secrets itself, so a 404 (already gone) is not logged.
func psDrop(t *T, name string) {
	params := map[string]any{"secretId": name}
	t.T.Cleanup(func() {
		res, err := t.caller.Call(context.Background(), "podman_secret.delete", params, true)
		switch {
		case err != nil:
			t.Logf("cleanup podman_secret.delete(%s): %v", name, err)
		case !res.IsError:
			ledger.cleanup(t, "podman_secret.delete", t.Surface)
		case !strings.Contains(res.Text, "no such secret"):
			t.Logf("cleanup podman_secret.delete(%s) failed: %s", name, res.Text)
		}
	})
}

// psCreate creates psPrefix+label with the fake value of label and the
// extra fields given, deletes it in a Cleanup and returns its ID.
func psCreate(t *T, label string, extra map[string]any) string {
	t.Helper()
	name := psPrefix(t) + label
	params := map[string]any{"name": name, "data": psValue(label)}
	maps.Copy(params, extra)
	created := t.Must("podman_secret.create", params)
	psDrop(t, name)
	id := Str(created, "id")
	if !psID.MatchString(id) || len(created) != 1 {
		t.Fatalf("podman_secret.create %s = %s, want only an id of 25 hex digits", name, coreRaw(created))
	}
	return id
}

// psWantFail runs an action that must fail and checks that the error holds
// every one of wants.
func psWantFail(t *T, id string, params map[string]any, confirm bool, wants ...string) {
	t.Helper()
	msg := t.MustFail(id, params, confirm)
	for _, w := range wants {
		if !strings.Contains(msg, w) {
			t.Fatalf("%s(%v) confirm=%v = %q, want it to hold %q", id, params, confirm, msg, w)
		}
	}
}

// psNoValue fails when a secret or list answer carries one of the
// scenario's fake values or a value field.
func psNoValue(t *T, what string, data map[string]any) {
	t.Helper()
	raw := coreRaw(data)
	if strings.Contains(raw, "fake-value-") || strings.Contains(raw, `"data"`) || strings.Contains(raw, `"value"`) {
		t.Fatalf("%s carries a secret value field", what)
	}
}

// psList runs podman_secret.list (asserted) and returns its data and items.
func psList(t *T, params map[string]any) (data map[string]any, items []map[string]any) {
	t.Helper()
	data = t.Must("podman_secret.list", params)
	if _, ok := data["items"].([]any); !ok {
		t.Fatalf("podman_secret.list(%v) has no items list: %.2000s", params, coreRaw(data))
	}
	psNoValue(t, fmt.Sprintf("podman_secret.list(%v)", params), data)
	return data, Items(data)
}

// psNames lists the items' names in order.
func psNames(items []map[string]any) []string {
	out := make([]string, 0, len(items))
	for _, it := range items {
		out = append(out, Str(it, "spec.name"))
	}
	return out
}

// psLabels checks that a secret's spec.labels is exactly want (absent when
// want is empty).
func psLabels(t *T, what string, sec map[string]any, want map[string]string) {
	t.Helper()
	got, has := swarmMap(sec, "spec")["labels"]
	if len(want) == 0 {
		if has {
			t.Fatalf("%s spec.labels = %v, want it absent", what, got)
		}
		return
	}
	m, _ := got.(map[string]any)
	if len(m) != len(want) {
		t.Fatalf("%s spec.labels = %v, want %v", what, got, want)
	}
	for k, v := range want {
		if fmt.Sprint(m[k]) != v {
			t.Fatalf("%s spec.labels = %v, want %v", what, got, want)
		}
	}
}

// psTime parses a secret's time field.
func psTime(t *T, sec map[string]any, field string) time.Time {
	t.Helper()
	ts, err := time.Parse(time.RFC3339Nano, Str(sec, field))
	if err != nil {
		t.Fatalf("%s %q: %v", field, Str(sec, field), err)
	}
	return ts
}

// TestPodmanSecretV3 drives every podman_secret action on each surface:
// the Docker environment's refusals, create with labels and driver options
// and Podman's refusals, get by name, ID and ID prefix, list with search
// and pagination, update (a replace by name, the upsert of an unknown name
// and the 404 after a replace by ID) and delete with its confirmation.
func TestPodmanSecretV3(t *testing.T) {
	EachSurfaceWith(t, Options{Env: Podman}, func(t *T) {
		pfx := psPrefix(t)
		psCheckDocker(t, pfx)
		aID := psCreate(t, "a", map[string]any{"labels": map[string]any{"k1": "v1", "k2": "v2"}})
		bID := psCreate(t, "b", map[string]any{"driverOptions": map[string]any{"note": "x"}})
		psCheckGet(t, pfx, aID, bID)
		psCheckCreateRefusals(t, pfx)
		psCheckList(t, pfx, aID)
		psCheckDelete(t, pfx, psCheckUpdate(t, pfx, aID, bID))
	})
}

// psCheckDocker checks that a Docker environment refuses the routes.
func psCheckDocker(t *T, pfx string) {
	t.Helper()
	psWantFail(t, "podman_secret.list", map[string]any{"environmentId": "0", "search": pfx}, false, "400", "Podman was not detected")
	psWantFail(t, "podman_secret.create", map[string]any{"environmentId": "0", "name": pfx + "docker", "data": psValue("docker")}, false,
		"400", "Podman was not detected")
	psWantFail(t, "podman_secret.get", map[string]any{"environmentId": "0", "secretId": pfx + "docker"}, false, "Podman was not detected")
}

// psCheckGet reads the two secrets by name, full ID and ID prefix, and
// checks the 404 of a name prefix and of an unknown name.
func psCheckGet(t *T, pfx, aID, bID string) {
	t.Helper()
	a := t.Must("podman_secret.get", map[string]any{"secretId": pfx + "a"})
	psNoValue(t, "podman_secret.get a", a)
	if Str(a, "id") != aID || Str(a, "spec.name") != pfx+"a" || Str(a, "spec.driver.name") != "file" ||
		Str(a, "spec.driver.options.path") == "" || Str(a, "createdAt") == "" || Str(a, "updatedAt") == "" {
		t.Fatalf("podman_secret.get a = %s", coreRaw(a))
	}
	psLabels(t, "podman_secret.get a", a, map[string]string{"k1": "v1", "k2": "v2"})

	b := t.Must("podman_secret.get", map[string]any{"secretId": bID})
	if Str(b, "id") != bID || Str(b, "spec.name") != pfx+"b" || Str(b, "spec.driver.options.note") != "x" ||
		Str(b, "spec.driver.options.path") == "" {
		t.Fatalf("podman_secret.get b by id = %s", coreRaw(b))
	}
	psLabels(t, "podman_secret.get b", b, nil)

	if got := t.Must("podman_secret.get", map[string]any{"secretId": aID[:10]}); Str(got, "id") != aID {
		t.Fatalf("podman_secret.get by the id prefix %s = %s, want %s", aID[:10], Str(got, "id"), aID)
	}
	psWantFail(t, "podman_secret.get", map[string]any{"secretId": pfx}, false, "404", "no such secret")
	psWantFail(t, "podman_secret.get", map[string]any{"secretId": pfx + "unknown"}, false, "404", "no such secret")
}

// psCheckCreateRefusals checks Podman's refusals of a create (500, not
// 409) and this server's refusal of an empty value, and that none of them
// stored a secret.
func psCheckCreateRefusals(t *T, pfx string) {
	t.Helper()
	psDrop(t, pfx+"bogus") // only should a refusal not refuse
	psWantFail(t, "podman_secret.create", map[string]any{"name": pfx + "a", "data": psValue("dup")}, false, "secret name in use")
	psWantFail(t, "podman_secret.create", map[string]any{"name": pfx + "eq=x", "data": psValue("eq")}, false, "invalid secret name")
	psWantFail(t, "podman_secret.create", map[string]any{"name": pfx + "bogus", "data": psValue("bogus"), "driver": "bogus"}, false, "invalid driver")
	t.MustFail("podman_secret.create", map[string]any{"name": pfx + "empty", "data": ""}, false)
	if _, items := psList(t, map[string]any{"search": pfx, "sort": "name"}); !slices.Equal(psNames(items), []string{pfx + "a", pfx + "b"}) {
		t.Fatalf("search=%s after the refused creates = %v, want only a and b", pfx, psNames(items))
	}
}

// psCheckList checks search (case-insensitive, by part of an ID, by driver
// name) and the pagination and sort of this surface's two secrets.
func psCheckList(t *T, pfx, aID string) {
	t.Helper()
	data, upper := psList(t, map[string]any{"search": strings.ToUpper(pfx)})
	if len(upper) != 2 || FindItem(upper, "id", aID) == nil || swarmNum(data, "pagination.grandTotalItems") < 2 {
		t.Fatalf("search=%s = %v, pagination %v", strings.ToUpper(pfx), psNames(upper), data["pagination"])
	}
	for _, it := range upper {
		if Str(it, "id") == "" || Str(it, "spec.driver.name") != "file" || Str(it, "createdAt") == "" || Str(it, "updatedAt") == "" {
			t.Fatalf("list item = %s", coreRaw(it))
		}
	}
	if _, items := psList(t, map[string]any{"search": aID[3:15]}); FindItem(items, "id", aID) == nil {
		t.Fatalf("search=%s (part of a's id) = %v, want a", aID[3:15], psNames(items))
	}
	if _, items := psList(t, map[string]any{"search": "file", "limit": -1}); FindItem(items, "id", aID) == nil {
		t.Fatalf("search=file limit=-1 lacks a")
	}
	// Only a lower-case desc reverses (Arcane's pkg/pagination/sort.go).
	if _, items := psList(t, map[string]any{"search": pfx, "sort": "name", "order": "DESC"}); !slices.Equal(psNames(items), []string{pfx + "a", pfx + "b"}) {
		t.Fatalf("sort=name order=DESC = %v, want a then b (ascending)", psNames(items))
	}

	first, one := psList(t, map[string]any{"search": pfx, "sort": "name", "limit": 1})
	if !slices.Equal(psNames(one), []string{pfx + "a"}) || swarmNum(first, "pagination.totalItems") != 2 ||
		Str(first, "pagination.hasNextPage") != "true" {
		t.Fatalf("first page of 1 = %v, pagination %v", psNames(one), first["pagination"])
	}
	second, two := psList(t, map[string]any{"search": pfx, "sort": "name", "start": 1, "limit": 1})
	if !slices.Equal(psNames(two), []string{pfx + "b"}) || Str(second, "pagination.hasNextPage") != "false" {
		t.Fatalf("page start=1 limit=1 = %v, pagination %v", psNames(two), second["pagination"])
	}
	if _, items := psList(t, map[string]any{"search": pfx, "sort": "name", "order": "desc"}); !slices.Equal(psNames(items), []string{pfx + "b", pfx + "a"}) {
		t.Fatalf("sort=name order=desc = %v, want b then a", psNames(items))
	}
}

// psCheckUpdate checks the confirmation, the replace by name (labels
// replaced or dropped, a new ID, the same name and createdAt), the upsert
// of an unknown name and the replace by full ID that answers 404, and the
// Docker refusal. It returns a's new ID.
func psCheckUpdate(t *T, pfx, aID, bID string) string {
	t.Helper()
	upd := map[string]any{"secretId": pfx + "a", "data": psValue("a2"), "labels": map[string]any{"k3": "v3"}}
	psWantFail(t, "podman_secret.update", upd, false, "can never be read back or restored")
	before := t.Must("podman_secret.get", map[string]any{"secretId": pfx + "a"})

	replaced := t.MustConfirm("podman_secret.update", upd)
	psNoValue(t, "podman_secret.update a", replaced)
	newA := Str(replaced, "id")
	if Str(replaced, "spec.name") != pfx+"a" || !psID.MatchString(newA) || newA == aID ||
		Str(replaced, "createdAt") != Str(before, "createdAt") || !psTime(t, replaced, "updatedAt").After(psTime(t, before, "updatedAt")) {
		t.Fatalf("podman_secret.update a by name = %s, before %s", coreRaw(replaced), coreRaw(before))
	}
	psLabels(t, "podman_secret.update a", replaced, map[string]string{"k3": "v3"})

	bare := t.MustConfirm("podman_secret.update", map[string]any{"secretId": pfx + "a", "data": psValue("a3")})
	if Str(bare, "spec.name") != pfx+"a" || Str(bare, "id") == newA {
		t.Fatalf("podman_secret.update a with data only = %s", coreRaw(bare))
	}
	psLabels(t, "podman_secret.update a with data only", bare, nil)
	newA = Str(bare, "id")
	if got := t.Must("podman_secret.get", map[string]any{"secretId": pfx + "a"}); Str(got, "id") != newA {
		t.Fatalf("podman_secret.get a after the updates = %s, want id %s", coreRaw(got), newA)
	}

	// A name no secret has: the update creates it.
	psDrop(t, pfx+"upsert")
	up := t.MustConfirm("podman_secret.update", map[string]any{"secretId": pfx + "upsert", "data": psValue("upsert")})
	if Str(up, "spec.name") != pfx+"upsert" || !psID.MatchString(Str(up, "id")) {
		t.Fatalf("podman_secret.update of an unknown name = %s", coreRaw(up))
	}
	if got := t.Must("podman_secret.get", map[string]any{"secretId": pfx + "upsert"}); Str(got, "id") != Str(up, "id") {
		t.Fatalf("podman_secret.get of the upserted secret = %s", coreRaw(got))
	}

	// A full ID: Podman replaces the secret, Arcane reads it back by the old
	// ID and answers 404.
	psWantFail(t, "podman_secret.update", map[string]any{"secretId": bID, "data": psValue("b2"), "labels": map[string]any{"k4": "v4"}}, true,
		"404", "no such secret")
	b := t.Must("podman_secret.get", map[string]any{"secretId": pfx + "b"})
	if Str(b, "id") == bID || !psID.MatchString(Str(b, "id")) {
		t.Fatalf("podman_secret.get b after the update by id = %s, want a new id", coreRaw(b))
	}
	psLabels(t, "podman_secret.get b after the update by id", b, map[string]string{"k4": "v4"})

	// b was replaced last, a first.
	if _, items := psList(t, map[string]any{"search": pfx, "sort": "updatedAt", "order": "desc"}); !slices.Equal(psNames(items), []string{pfx + "b", pfx + "upsert", pfx + "a"}) {
		t.Fatalf("sort=updatedAt order=desc = %v, want b, upsert, a", psNames(items))
	}

	psWantFail(t, "podman_secret.update", map[string]any{"environmentId": "0", "secretId": pfx + "a", "data": psValue("docker")}, true,
		"400", "Podman was not detected")
	return newA
}

// psCheckDelete checks the confirmation, the delete by ID prefix and by
// name, the 404 of a second delete and the Docker refusal.
func psCheckDelete(t *T, pfx, aID string) {
	t.Helper()
	psWantFail(t, "podman_secret.delete", map[string]any{"secretId": pfx + "a"}, false, "copy kept elsewhere")
	t.Must("podman_secret.get", map[string]any{"secretId": pfx + "a"})

	if res := t.MustResult("podman_secret.delete", map[string]any{"secretId": aID[:10]}, true); !strings.Contains(res.Text, "Podman secret removed") {
		t.Fatalf("podman_secret.delete by id prefix = %q", res.Text)
	}
	psWantFail(t, "podman_secret.get", map[string]any{"secretId": pfx + "a"}, false, "404", "no such secret")
	for _, label := range []string{"b", "upsert"} {
		if res := t.MustResult("podman_secret.delete", map[string]any{"secretId": pfx + label}, true); !strings.Contains(res.Text, "Podman secret removed") {
			t.Fatalf("podman_secret.delete %s by name = %q", label, res.Text)
		}
	}
	if _, items := psList(t, map[string]any{"search": pfx}); len(items) != 0 {
		t.Fatalf("search=%s after the deletes = %v, want none", pfx, psNames(items))
	}
	psWantFail(t, "podman_secret.delete", map[string]any{"secretId": pfx + "a"}, true, "404", "no such secret")
	psWantFail(t, "podman_secret.delete", map[string]any{"environmentId": "0", "secretId": pfx + "a"}, true, "400", "Podman was not detected")
}
