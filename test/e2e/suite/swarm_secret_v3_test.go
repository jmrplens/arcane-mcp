// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"context"
	"encoding/base64"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/test/e2e/harness"
)

// Scenarios of the swarm_secret domain on Arcane v3.2.1 (create, list, get,
// update and delete). They run on the estate's Swarm environment, a single
// node swarm other agents use too, so every assertion is about this
// surface's own secrets, found by their name prefix. The values are short
// fake ones and never appear in a message.

// secPrefix is the name prefix of this run and surface's secrets.
func secPrefix(t *T) string {
	return fmt.Sprintf("mcpe2e-swarm_secret-%s-%s-", runID, t.Surface[:3])
}

// secValue is a fake secret value in padded standard base64.
func secValue(label string) string {
	return base64.StdEncoding.EncodeToString([]byte("fake-value-" + label))
}

// secCreate creates the secret secPrefix+label with the labels and the
// extra spec fields given, deletes it in a Cleanup and returns it.
func secCreate(t *T, label string, labels, extra map[string]any) map[string]any {
	t.Helper()
	spec := map[string]any{"Name": secPrefix(t) + label, "Data": secValue(label), "Labels": labels}
	maps.Copy(spec, extra)
	created := t.Must("swarm_secret.create", map[string]any{"spec": spec})
	id := Str(created, "id")
	if id == "" {
		t.Fatalf("swarm_secret.create %s returned no id: %v", secPrefix(t)+label, created)
	}
	secDrop(t, "swarm_secret.delete", map[string]any{"secretId": id})
	return created
}

// secDrop runs a destructive delete at the end of the scenario. The
// scenario deletes its resources itself, so a 404 (already gone) is not
// logged as a failed cleanup.
func secDrop(t *T, id string, params map[string]any) {
	t.T.Cleanup(func() {
		res, err := t.caller.Call(context.Background(), id, params, platformConfirm(id))
		switch {
		case err != nil:
			t.Logf("cleanup %s(%v): %v", id, params, err)
		case !res.IsError:
			ledger.cleanup(t, id, t.Surface)
		case !strings.Contains(res.Text, "404"):
			t.Logf("cleanup %s(%v) failed: %s", id, params, res.Text)
		}
	})
}

// secList runs swarm_secret.list (asserted) and returns its data and items,
// failing when an item carries a value.
func secList(t *T, params map[string]any) (data map[string]any, items []map[string]any) {
	t.Helper()
	data = t.Must("swarm_secret.list", params)
	if _, ok := data["items"].([]any); !ok {
		t.Fatalf("swarm_secret.list(%v) has no items list: %.2000s", params, coreRaw(data))
	}
	items = Items(data)
	for _, it := range items {
		if _, has := swarmMap(it, "spec")["Data"]; has {
			t.Fatalf("swarm_secret.list(%v) item %s carries spec.Data", params, Str(it, "id"))
		}
	}
	return data, items
}

// secNames lists the items' names in order.
func secNames(items []map[string]any) []string {
	out := make([]string, 0, len(items))
	for _, it := range items {
		out = append(out, Str(it, "spec.Name"))
	}
	return out
}

// secCheckShape checks a secret as Arcane v3.2.1 returns it: the ID, the
// name and labels, a version, the times and no value.
func secCheckShape(t *T, what string, sec map[string]any, name string, labels map[string]any) {
	t.Helper()
	if len(Str(sec, "id")) != 25 || Str(sec, "spec.Name") != name || swarmNum(sec, "version.Index") <= 0 ||
		Str(sec, "createdAt") == "" || Str(sec, "updatedAt") == "" {
		t.Fatalf("%s = id %q, name %q, version %d, createdAt %q, updatedAt %q", what, Str(sec, "id"),
			Str(sec, "spec.Name"), swarmNum(sec, "version.Index"), Str(sec, "createdAt"), Str(sec, "updatedAt"))
	}
	if _, has := swarmMap(sec, "spec")["Data"]; has {
		t.Fatalf("%s carries spec.Data", what)
	}
	got := swarmMap(sec, "spec.Labels")
	if len(got) != len(labels) {
		t.Fatalf("%s spec.Labels = %v, want %v", what, got, labels)
	}
	for k, v := range labels {
		if fmt.Sprint(got[k]) != fmt.Sprint(v) {
			t.Fatalf("%s spec.Labels = %v, want %v", what, got, labels)
		}
	}
}

// secFixture is one surface's two secrets.
type secFixture struct {
	prefix     string
	aID, aName string // labels k1 and k2
	bID, bName string // no labels, a golang template
	aVersion   int64
	aUpdatedAt string
}

// TestSwarmSecretV3_Lifecycle drives every swarm_secret action over this
// surface's own secrets on the Swarm environment: create (fields, no value,
// templating, the refusals of the input schema, Arcane and Docker), list
// (search, sort and order, pages), get (ID, ID prefix, name), update (the
// label set replaced, version 0 and the current index, a stale index, by
// name, templating kept), delete (the refusal without confirm with its
// ConfirmNote, the refusal while a service references the secret, gone
// afterwards, a second delete) and the 409 of an environment outside a
// swarm.
func TestSwarmSecretV3_Lifecycle(t *testing.T) {
	EachSurfaceWith(t, Options{Env: Swarm}, func(t *T) {
		f := secSetup(t)
		secCheckCreateRefusals(t, f)
		secCheckList(t, f)
		secCheckGet(t, f)
		secCheckUpdate(t, f)
		secCheckDelete(t, f)
		secCheckOutsideSwarm(t)
	})
}

// secSetup creates the surface's two secrets and checks what create
// returns.
func secSetup(t *T) *secFixture {
	t.Helper()
	f := &secFixture{prefix: secPrefix(t)}
	a := secCreate(t, "a", map[string]any{"k1": "v1", "k2": "v2"}, nil)
	f.aID, f.aName = Str(a, "id"), f.prefix+"a"
	secCheckShape(t, "swarm_secret.create a", a, f.aName, map[string]any{"k1": "v1", "k2": "v2"})
	if _, has := swarmMap(a, "spec")["Templating"]; has {
		t.Fatalf("swarm_secret.create a without templating returned spec.Templating %v", swarmMap(a, "spec.Templating"))
	}
	f.aVersion, f.aUpdatedAt = swarmNum(a, "version.Index"), Str(a, "updatedAt")

	b := secCreate(t, "b", map[string]any{}, map[string]any{"Templating": map[string]any{"Name": "golang"}})
	f.bID, f.bName = Str(b, "id"), f.prefix+"b"
	secCheckShape(t, "swarm_secret.create b", b, f.bName, map[string]any{})
	if Str(b, "spec.Templating.Name") != "golang" {
		t.Fatalf("swarm_secret.create b spec.Templating = %v, want golang", swarmMap(b, "spec.Templating"))
	}
	return f
}

// secCheckCreateRefusals checks the creates refused by the input schema,
// by Arcane and by Docker. Each valid would-be name is under the prefix,
// so a create that wrongly succeeds is removed by its Cleanup.
func secCheckCreateRefusals(t *T, f *secFixture) {
	t.Helper()
	for _, label := range []string{"nolabels", "lower", "b64", "unpadded", "empty"} {
		secDrop(t, "swarm_secret.delete", map[string]any{"secretId": f.prefix + label})
	}
	refused := func(what string, spec map[string]any, want ...string) {
		t.Helper()
		msg := t.MustFail("swarm_secret.create", map[string]any{"spec": spec}, false)
		for _, w := range want {
			if !strings.Contains(msg, w) {
				t.Fatalf("swarm_secret.create %s = %q, want it to contain %q", what, msg, w)
			}
		}
	}
	// The input schema keeps Arcane's required Labels and refuses a key
	// in another case. spec holds the secret's Data, so that refusal does
	// not repeat the keys sent (one may be a value put in the wrong place)
	// and names the keys the spec accepts instead.
	refused("without Labels", map[string]any{"Name": f.prefix + "nolabels", "Data": secValue("x")}, "Labels")
	refused("with a lowercase key", map[string]any{"name": f.prefix + "lower", "Data": secValue("x"), "Labels": map[string]any{}},
		"unexpected additional properties (not shown: it may be a credential)", "it accepts Data, Driver, Labels, Name, Templating")
	// Arcane's own checks and Huma's base64 decoding.
	refused("without a name", map[string]any{"Labels": map[string]any{}, "Data": secValue("x")}, "400", "secret spec name is required")
	refused("not base64", map[string]any{"Name": f.prefix + "b64", "Data": "not base64!!", "Labels": map[string]any{}}, "422", "base64")
	refused("unpadded base64", map[string]any{"Name": f.prefix + "unpadded", "Data": "ZmFrZS12YWx1ZQ", "Labels": map[string]any{}}, "422", "illegal base64")
	// Docker's: a name in use, a bad name, no data.
	refused("with a name in use", map[string]any{"Name": f.aName, "Data": secValue("x"), "Labels": map[string]any{}}, "409", "already exists")
	refused("with a space in the name", map[string]any{"Name": f.prefix + "space x", "Data": secValue("x"), "Labels": map[string]any{}}, "400", "invalid name")
	refused("without data", map[string]any{"Name": f.prefix + "empty", "Labels": map[string]any{}}, "400", "secret data must be larger than 0")
}

// secCheckList checks search, sort and order and the pages over the two
// secrets.
func secCheckList(t *T, f *secFixture) {
	t.Helper()
	both := []string{f.aName, f.bName}
	_, items := secList(t, map[string]any{"search": f.prefix})
	if !slices.Equal(secNames(items), both) {
		t.Fatalf("search=%s = %v, want %v", f.prefix, secNames(items), both)
	}
	a := FindItem(items, "id", f.aID)
	if a == nil {
		t.Fatalf("search=%s has no item with the id of a (%s)", f.prefix, f.aID)
	}
	secCheckShape(t, "swarm_secret.list item a", a, f.aName, map[string]any{"k1": "v1", "k2": "v2"})

	// Case-insensitive, trimmed, and over the ID too.
	if _, got := secList(t, map[string]any{"search": " " + strings.ToUpper(f.prefix) + " "}); !slices.Equal(secNames(got), both) {
		t.Fatalf("search by the upper-cased, padded prefix = %v, want %v", secNames(got), both)
	}
	if _, got := secList(t, map[string]any{"search": f.bID[3:15]}); !slices.Equal(secNames(got), []string{f.bName}) {
		t.Fatalf("search by part of b's ID = %v, want [%s]", secNames(got), f.bName)
	}

	// Order: name ascending by default, desc reverses, DESC does not.
	reversed := []string{f.bName, f.aName}
	if _, got := secList(t, map[string]any{"search": f.prefix, "sort": "name", "order": "desc"}); !slices.Equal(secNames(got), reversed) {
		t.Fatalf("sort=name order=desc = %v, want %v", secNames(got), reversed)
	}
	if _, got := secList(t, map[string]any{"search": f.prefix, "sort": "name", "order": "DESC"}); !slices.Equal(secNames(got), both) {
		t.Fatalf("sort=name order=DESC (only lower-case desc reverses) = %v, want %v", secNames(got), both)
	}
	if _, got := secList(t, map[string]any{"search": f.prefix, "sort": "createdAt", "order": "desc"}); !slices.Equal(secNames(got), reversed) {
		t.Fatalf("sort=createdAt order=desc = %v, want %v (b is the newer)", secNames(got), reversed)
	}

	// Pages and their totals.
	first, one := secList(t, map[string]any{"search": f.prefix, "limit": 1})
	if !slices.Equal(secNames(one), []string{f.aName}) || swarmNum(first, "pagination.totalItems") != 2 ||
		swarmNum(first, "pagination.grandTotalItems") < 2 || Str(first, "pagination.hasNextPage") != "true" {
		t.Fatalf("first page of 1 = %v, pagination %v", secNames(one), first["pagination"])
	}
	second, two := secList(t, map[string]any{"search": f.prefix, "limit": 1, "start": 1})
	if !slices.Equal(secNames(two), []string{f.bName}) || Str(second, "pagination.hasNextPage") != "false" {
		t.Fatalf("page start=1 limit=1 = %v, pagination %v", secNames(two), second["pagination"])
	}
	if _, all := secList(t, map[string]any{"search": f.prefix, "limit": -1, "start": 1}); !slices.Equal(secNames(all), both) {
		t.Fatalf("limit=-1 (start ignored) = %v, want %v", secNames(all), both)
	}
}

// secCheckGet checks what a secretId resolves: the ID, a unique ID prefix
// and the exact name, never a name prefix.
func secCheckGet(t *T, f *secFixture) {
	t.Helper()
	for _, ref := range []string{f.aID, f.aID[:10], f.aName} {
		got := t.Must("swarm_secret.get", map[string]any{"secretId": ref})
		if Str(got, "id") != f.aID {
			t.Fatalf("swarm_secret.get(%s) = secret %s, want %s", ref, Str(got, "id"), f.aID)
		}
		secCheckShape(t, "swarm_secret.get("+ref+")", got, f.aName, map[string]any{"k1": "v1", "k2": "v2"})
	}
	b := t.Must("swarm_secret.get", map[string]any{"secretId": f.bID})
	if Str(b, "spec.Templating.Name") != "golang" {
		t.Fatalf("swarm_secret.get b spec.Templating = %v, want golang", swarmMap(b, "spec.Templating"))
	}
	for _, ref := range []string{f.prefix, "mcpe2e-swarm_secret-no-such-secret"} {
		if msg := t.MustFail("swarm_secret.get", map[string]any{"secretId": ref}, false); !strings.Contains(msg, "404") ||
			!strings.Contains(msg, "Swarm secret not found") {
			t.Fatalf("swarm_secret.get(%s) = %q, want 404 Swarm secret not found", ref, msg)
		}
	}
}

// secCheckUpdate checks that update replaces the label set and nothing
// else, with version 0, the current index and a stale one.
func secCheckUpdate(t *T, f *secFixture) {
	t.Helper()
	upd := t.Must("swarm_secret.update", map[string]any{"secretId": f.aID, "version": 0, "labels": map[string]any{"k3": "v3"}})
	secCheckShape(t, "swarm_secret.update a (version 0)", upd, f.aName, map[string]any{"k3": "v3"})
	if v := swarmNum(upd, "version.Index"); v <= f.aVersion || Str(upd, "updatedAt") == f.aUpdatedAt {
		t.Fatalf("swarm_secret.update a: version %d (was %d), updatedAt %q (was %q)", v, f.aVersion, Str(upd, "updatedAt"), f.aUpdatedAt)
	}
	got := t.Must("swarm_secret.get", map[string]any{"secretId": f.aID})
	secCheckShape(t, "swarm_secret.get a after the update", got, f.aName, map[string]any{"k3": "v3"})

	// The pre-update index is stale now: Docker's update out of sequence
	// comes back as Arcane's generic 500, and nothing changes.
	stale := map[string]any{"secretId": f.aID, "version": f.aVersion, "labels": map[string]any{"k4": "v4"}}
	if msg := t.MustFail("swarm_secret.update", stale, false); !strings.Contains(msg, "Failed to update swarm secret") {
		t.Fatalf("swarm_secret.update with a stale version = %q", msg)
	}
	got = t.Must("swarm_secret.get", map[string]any{"secretId": f.aID})
	secCheckShape(t, "swarm_secret.get a after the stale update", got, f.aName, map[string]any{"k3": "v3"})

	// The current index, by name: {} clears every label.
	cur := swarmNum(got, "version.Index")
	cleared := t.Must("swarm_secret.update", map[string]any{"secretId": f.aName, "version": cur, "labels": map[string]any{}})
	secCheckShape(t, "swarm_secret.update a by name with {}", cleared, f.aName, map[string]any{})
	if swarmNum(cleared, "version.Index") <= cur {
		t.Fatalf("swarm_secret.update a by name: version %d, was %d", swarmNum(cleared, "version.Index"), cur)
	}

	// A label change keeps the template.
	b := t.Must("swarm_secret.update", map[string]any{"secretId": f.bID, "version": 0, "labels": map[string]any{"k5": "v5"}})
	secCheckShape(t, "swarm_secret.update b", b, f.bName, map[string]any{"k5": "v5"})
	if Str(b, "spec.Templating.Name") != "golang" {
		t.Fatalf("swarm_secret.update b lost spec.Templating: %v", swarmMap(b, "spec.Templating"))
	}

	unknown := map[string]any{"secretId": "mcpe2e-swarm_secret-no-such-secret", "version": 0, "labels": map[string]any{}}
	if msg := t.MustFail("swarm_secret.update", unknown, false); !strings.Contains(msg, "404") || !strings.Contains(msg, "Swarm secret not found") {
		t.Fatalf("swarm_secret.update of an unknown secret = %q", msg)
	}
}

// secService creates a pinned service with no replicas whose spec
// references the secret, deletes it in a Cleanup and returns its ID and
// name. Docker checks the service specs, not their tasks, so no replica
// has to run.
func secService(t *T, f *secFixture, secretID, secretName string) (id, name string) {
	t.Helper()
	name = f.prefix + "svc"
	created := t.Must("swarm_service.create", map[string]any{"spec": map[string]any{
		"Name":   name,
		"Labels": map[string]any{"arcane-mcp-e2e": runID},
		"Mode":   map[string]any{"Replicated": map[string]any{"Replicas": 0}},
		"TaskTemplate": map[string]any{
			"Placement": map[string]any{"Constraints": []any{"node.id==" + Str(swarmManager(t), "id")}},
			"ContainerSpec": map[string]any{
				"Image":   swarmBusybox,
				"Command": []any{"sleep", "3600"},
				"Secrets": []any{map[string]any{
					"SecretID": secretID, "SecretName": secretName,
					"File": map[string]any{"Name": "mcp", "UID": "0", "GID": "0", "Mode": 292},
				}},
			},
		},
	}})
	id = Str(created, "id")
	if id == "" {
		t.Fatalf("swarm_service.create %s = %v", name, created)
	}
	secDrop(t, "swarm_service.delete", map[string]any{"serviceId": id})
	return id, name
}

// secCheckDelete checks the refusal without confirm, the refusal while a
// service references the secret, the delete by ID and by name, and a
// second delete.
func secCheckDelete(t *T, f *secFixture) {
	t.Helper()
	msg := t.MustFail("swarm_secret.delete", map[string]any{"secretId": f.aID}, false)
	if !strings.Contains(msg, "copy kept elsewhere") {
		t.Fatalf("swarm_secret.delete without confirm = %q, want the refusal with its ConfirmNote", msg)
	}
	t.Must("swarm_secret.get", map[string]any{"secretId": f.aID})

	svcID, svcName := secService(t, f, f.aID, f.aName)
	msg = t.MustFail("swarm_secret.delete", map[string]any{"secretId": f.aID}, true)
	if !strings.Contains(msg, "400") || !strings.Contains(msg, "is in use by the following service") || !strings.Contains(msg, svcName) {
		t.Fatalf("swarm_secret.delete while %s references it = %q", svcName, msg)
	}
	t.MustConfirm("swarm_service.delete", map[string]any{"serviceId": svcID})

	// Docker checks the services, not their tasks: the delete succeeds at
	// once.
	t.MustConfirm("swarm_secret.delete", map[string]any{"secretId": f.aID})
	if msg = t.MustFail("swarm_secret.get", map[string]any{"secretId": f.aID}, false); !strings.Contains(msg, "404") {
		t.Fatalf("swarm_secret.get after the delete = %q, want 404", msg)
	}
	if _, items := secList(t, map[string]any{"search": f.prefix}); !slices.Equal(secNames(items), []string{f.bName}) {
		t.Fatalf("search=%s after deleting a = %v, want [%s]", f.prefix, secNames(items), f.bName)
	}

	t.MustConfirm("swarm_secret.delete", map[string]any{"secretId": f.bName})
	if _, items := secList(t, map[string]any{"search": f.prefix}); len(items) != 0 {
		t.Fatalf("search=%s after deleting b by name = %v, want none", f.prefix, secNames(items))
	}
	if msg = t.MustFail("swarm_secret.delete", map[string]any{"secretId": f.bID}, true); !strings.Contains(msg, "404") ||
		!strings.Contains(msg, "Swarm secret not found") {
		t.Fatalf("second swarm_secret.delete = %q, want 404 Swarm secret not found", msg)
	}
}

// secCheckOutsideSwarm checks the 409 of engines outside a swarm (local 0
// and the Agent environment) and this server's refusal of a comma list.
func secCheckOutsideSwarm(t *T) {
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
		if msg := t.MustFail("swarm_secret.list", map[string]any{"environmentId": env}, false); !strings.Contains(msg, "409") ||
			!strings.Contains(msg, "Swarm mode is not enabled") {
			t.Fatalf("swarm_secret.list on environment %s outside a swarm = %q", env, msg)
		}
	}
	if msg := t.MustFail("swarm_secret.list", map[string]any{"environmentId": "0," + t.EnvID()}, false); !strings.Contains(msg, "environmentId names one environment") {
		t.Fatalf("swarm_secret.list on a comma list = %q", msg)
	}
}
