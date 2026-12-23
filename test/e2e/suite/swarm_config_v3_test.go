// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"encoding/base64"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"
)

// Scenarios of the swarm_config domain on Arcane v3.2.1. They run on the
// estate's Swarm environment only (one shared single-node swarm), name
// every config mcpe2e-swarm_config-<run>-<surface>-<label>, always pass
// search to the list (other scenarios hold configs of their own there) and
// pin the one service they create to the Swarm leader.

// cfgUnknownID has the shape of a swarmkit object ID (25 lowercase base36
// characters) and names no config: no ID, name or prefix matches it.
const cfgUnknownID = "mcpe2eunknowncfg000000000"

// cfgPrefix is the name prefix of this domain's configs on one surface:
// about 31 characters, so a label of up to 30 keeps a name within Docker's
// 64.
func cfgPrefix(t *T) string {
	return fmt.Sprintf("mcpe2e-swarm_config-%s-%s-", runID, t.Surface[:3])
}

// cfgB64 is text in the padded standard base64 spec.Data takes.
func cfgB64(text string) string { return base64.StdEncoding.EncodeToString([]byte(text)) }

// cfgCreate creates a config with the given name, content and labels
// (extra spec fields merged in), registers its delete and returns it.
func cfgCreate(t *T, name, text string, labels, extra map[string]any) map[string]any {
	t.Helper()
	spec := map[string]any{"Name": name, "Data": cfgB64(text), "Labels": labels}
	maps.Copy(spec, extra)
	cfg := t.Must("swarm_config.create", map[string]any{"spec": spec})
	id := Str(cfg, "id")
	if len(id) != 25 || Str(cfg, "spec.Name") != name || Str(cfg, "spec.Data") != cfgB64(text) || swarmNum(cfg, "version.Index") <= 0 {
		t.Fatalf("swarm_config.create %s = %s", name, coreJSON(cfg))
	}
	for k, v := range labels {
		if Str(cfg, "spec.Labels."+k) != v {
			t.Fatalf("swarm_config.create %s labels = %s, want %v", name, coreJSON(cfg["spec"]), labels)
		}
	}
	t.Cleanup("swarm_config.delete", map[string]any{"configId": id})
	return cfg
}

// cfgUniquePrefix returns the shortest prefix of id, 8 characters or more,
// that no other config of the swarm shares (Docker resolves a unique ID
// prefix, and answers an ambiguous one with 400).
func cfgUniquePrefix(t *T, id string) string {
	t.Helper()
	all := Items(t.Must("swarm_config.list", map[string]any{"limit": -1}))
	for n := 8; n < len(id); n++ {
		p, shared := id[:n], false
		for _, it := range all {
			if other := Str(it, "id"); other != id && strings.HasPrefix(other, p) {
				shared = true
				break
			}
		}
		if !shared {
			return p
		}
	}
	return id
}

// cfgIDs is the ids of a list answer's items, in order.
func cfgIDs(data map[string]any) []string {
	var ids []string
	for _, it := range Items(data) {
		ids = append(ids, Str(it, "id"))
	}
	return ids
}

// TestSwarmConfigV3_Lifecycle drives every action of the domain on every
// surface: create (labels, templating, every refusal Docker, Arcane and
// this server's schema check give), list (search, sort, paging, outside a
// swarm), get (by ID, name and ID prefix, unknown), update (labels
// replaced as a whole, stale version, version 0, empty labels, by name,
// refusals) and delete (the confirmation and its note, by ID, name and
// prefix, what is gone after).
func TestSwarmConfigV3_Lifecycle(t *testing.T) {
	EachSurfaceWith(t, Options{Env: Swarm}, func(t *T) {
		pre := cfgPrefix(t)
		nameA, nameB, nameT := pre+"a", pre+"b", pre+"t"
		textA, textB := "alpha-"+runID+"\n", "bravo-"+runID+"\n"
		// Created t, a, b: an order that differs from the names' (a, b, t),
		// so the sorts below tell createdAt from name.
		tpl := cfgCreate(t, nameT, "svc={{.Service.Name}}", map[string]any{"arcane-mcp-e2e": runID},
			map[string]any{"Templating": map[string]any{"Name": "golang"}})
		a := cfgCreate(t, nameA, textA, map[string]any{"arcane-mcp-e2e": runID, "rev": "1"}, nil)
		b := cfgCreate(t, nameB, textB, map[string]any{}, nil)
		idA, idB, idT := Str(a, "id"), Str(b, "id"), Str(tpl, "id")

		cfgCreateRefusals(t, pre, nameA)
		cfgList(t, pre, idA, idB, idT)
		cfgGet(t, a, textA, idT)
		cfgUpdate(t, idA, nameA)
		cfgDelete(t, idA, nameB, idB, idT)
	})
}

// cfgCreateRefusals checks what swarm_config.create refuses and who
// refuses it.
func cfgCreateRefusals(t *T, pre, existing string) {
	t.Helper()
	data := cfgB64("x")
	refuse := func(what string, spec map[string]any, wants ...string) {
		t.Helper()
		snWant(t, "swarm_config.create "+what, t.MustFail("swarm_config.create", map[string]any{"spec": spec}, false), wants...)
	}
	// This server's schema check, before the call: Labels is required by
	// Arcane's schema, and keys are case-sensitive.
	refuse("without Labels", map[string]any{"Name": pre + "nolabels", "Data": data}, "invalid params", "Labels")
	refuse("with lower-case keys", map[string]any{"name": pre + "lower", "data": data, "labels": map[string]any{}}, "invalid params")
	// Arcane.
	refuse("without Name", map[string]any{"Data": data, "Labels": map[string]any{}}, "config spec name is required")
	refuse("with unpadded base64", map[string]any{"Name": pre + "unpad", "Data": "aGVsbG8", "Labels": map[string]any{}}, "422", "illegal base64 data")
	refuse("with data that is not base64", map[string]any{"Name": pre + "nob64", "Data": "not base64!", "Labels": map[string]any{}}, "422", "base64")
	// Docker.
	refuse("with empty data", map[string]any{"Name": pre + "empty", "Data": "", "Labels": map[string]any{}}, "400", "config data must be larger than 0")
	refuse("of a name that exists", map[string]any{"Name": existing, "Data": data, "Labels": map[string]any{}}, "409", "already exists")
	refuse("of a name with a space", map[string]any{"Name": pre + "bad name", "Data": data, "Labels": map[string]any{}}, "400", "invalid name")
	// None of them left a config behind.
	left := t.Must("swarm_config.list", map[string]any{"search": pre, "limit": -1})
	for _, it := range Items(left) {
		if n := Str(it, "spec.Name"); n != pre+"a" && n != pre+"b" && n != pre+"t" {
			t.Fatalf("a refused swarm_config.create left %s behind: %s", n, coreJSON(left))
		}
	}
}

// cfgList checks search, sort and paging of swarm_config.list, and its
// refusal outside a swarm.
func cfgList(t *T, pre, idA, idB, idT string) {
	t.Helper()
	cfgListSearch(t, pre, idA, idB, idT)
	cfgListSort(t, pre, idA, idB, idT)
	cfgListPaging(t, pre, idB)
	snWant(t, "swarm_config.list outside a swarm", t.MustFail("swarm_config.list", snOn("0", nil), false), "409", "Swarm mode is not enabled")
}

// cfgSameIDs reports whether a list answer's ids are want, in that order.
func cfgSameIDs(ids []string, want ...string) bool { return slices.Equal(ids, want) }

// cfgListSearch checks that search is a case-insensitive, trimmed
// substring of the name or the ID, what each item carries, and the
// default order by name.
func cfgListSearch(t *T, pre, idA, idB, idT string) {
	t.Helper()
	all := t.Must("swarm_config.list", map[string]any{"search": "  " + strings.ToUpper(pre) + "  "})
	if len(cfgIDs(all)) != 3 || swarmNum(all, "pagination.totalItems") != 3 ||
		swarmNum(all, "pagination.grandTotalItems") < 3 {
		t.Fatalf("swarm_config.list search %s = %s, want the three configs", strings.ToUpper(pre), coreJSON(all))
	}
	for _, it := range Items(all) {
		if Str(it, "spec.Data") == "" || swarmNum(it, "version.Index") <= 0 || Str(it, "createdAt") == "" {
			t.Fatalf("swarm_config.list item lacks data, version or createdAt: %s", coreJSON(it))
		}
	}
	// The default sort is by name: a, b, t.
	if ids := cfgIDs(all); !cfgSameIDs(ids, idA, idB, idT) {
		t.Fatalf("swarm_config.list default order = %v, want a, b, t by name", ids)
	}
	// Searching by ID works too.
	if ids := cfgIDs(t.Must("swarm_config.list", map[string]any{"search": idB})); !cfgSameIDs(ids, idB) {
		t.Fatalf("swarm_config.list search by id %s = %v", idB, ids)
	}
}

// cfgListSort checks createdAt desc and an unknown sort key (by name).
func cfgListSort(t *T, pre, idA, idB, idT string) {
	t.Helper()
	// createdAt desc: the last created first (created t, a, b).
	if ids := cfgIDs(t.Must("swarm_config.list", map[string]any{"search": pre, "sort": "createdAt", "order": "desc"})); !cfgSameIDs(ids, idB, idA, idT) {
		t.Fatalf("swarm_config.list sort createdAt desc = %v, want b, a, t", ids)
	}
	// An unknown sort is by name.
	if ids := cfgIDs(t.Must("swarm_config.list", map[string]any{"search": pre, "sort": "bogus", "order": "desc"})); !cfgSameIDs(ids, idT, idB, idA) {
		t.Fatalf("swarm_config.list sort bogus desc = %v, want t, b, a by name", ids)
	}
}

// cfgListPaging checks limit 1 start 1, and limit 0 and -1 (one page).
func cfgListPaging(t *T, pre, idB string) {
	t.Helper()
	page := t.Must("swarm_config.list", map[string]any{"search": pre, "limit": 1, "start": 1})
	if !cfgSameIDs(cfgIDs(page), idB) || swarmNum(page, "pagination.totalItems") != 3 ||
		swarmNum(page, "pagination.totalPages") != 3 || Str(page, "pagination.hasNextPage") != "true" {
		t.Fatalf("swarm_config.list limit 1 start 1 = %s, want b of three pages", coreJSON(page))
	}
	for _, limit := range []int{0, -1} {
		if ids := cfgIDs(t.Must("swarm_config.list", map[string]any{"search": pre, "limit": limit})); len(ids) != 3 {
			t.Fatalf("swarm_config.list limit %d = %v, want every config on one page", limit, ids)
		}
	}
}

// cfgGet reads a config by ID, exact name and unique ID prefix, the
// templating of another, and an unknown one.
func cfgGet(t *T, a map[string]any, textA, idT string) {
	t.Helper()
	idA, nameA := Str(a, "id"), Str(a, "spec.Name")
	for _, ref := range []string{idA, nameA, cfgUniquePrefix(t, idA)} {
		got := t.Must("swarm_config.get", map[string]any{"configId": ref})
		if Str(got, "id") != idA || Str(got, "spec.Name") != nameA || Str(got, "spec.Data") != cfgB64(textA) ||
			Str(got, "spec.Labels.rev") != "1" || swarmNum(got, "version.Index") != swarmNum(a, "version.Index") {
			t.Fatalf("swarm_config.get %s = %s, want %s", ref, coreJSON(got), coreJSON(a))
		}
	}
	if got := t.Must("swarm_config.get", map[string]any{"configId": idT}); Str(got, "spec.Templating.Name") != "golang" {
		t.Fatalf("swarm_config.get of the templated config = %s, want Templating.Name golang", coreJSON(got))
	}
	snWant(t, "swarm_config.get of an unknown config",
		t.MustFail("swarm_config.get", map[string]any{"configId": cfgUnknownID}, false), "404", "Swarm config not found")
}

// cfgUpdate replaces a config's labels and checks what changes, what
// stays and what is refused.
func cfgUpdate(t *T, id, name string) {
	t.Helper()
	before := t.Must("swarm_config.get", map[string]any{"configId": id})
	v0 := swarmNum(before, "version.Index")
	upd := t.Must("swarm_config.update", map[string]any{"configId": id, "version": v0, "labels": map[string]any{"rev": "2", "new": "yes"}})
	if Str(upd, "id") != id || Str(upd, "spec.Labels.rev") != "2" || Str(upd, "spec.Labels.new") != "yes" ||
		Str(upd, "spec.Labels.arcane-mcp-e2e") != "" || Str(upd, "spec.Name") != name ||
		Str(upd, "spec.Data") != Str(before, "spec.Data") || swarmNum(upd, "version.Index") <= v0 ||
		Str(upd, "updatedAt") == Str(before, "updatedAt") {
		t.Fatalf("swarm_config.update = %s, want labels {rev 2, new yes} only and a new version, from %s", coreJSON(upd), coreJSON(before))
	}
	if got := t.Must("swarm_config.get", map[string]any{"configId": id}); Str(got, "spec.Labels.rev") != "2" || Str(got, "spec.Labels.arcane-mcp-e2e") != "" {
		t.Fatalf("swarm_config.get after update = %s", coreJSON(got))
	}
	// The old version, and one ahead, are refused (Docker's out of
	// sequence, a bare 500 from Arcane), and nothing changes.
	for _, v := range []int64{v0, swarmNum(upd, "version.Index") + 1000} {
		snWant(t, fmt.Sprintf("swarm_config.update with version %d", v),
			t.MustFail("swarm_config.update", map[string]any{"configId": id, "version": v, "labels": map[string]any{"rev": "stale"}}, false),
			"Failed to update swarm config")
	}
	if got := t.Must("swarm_config.get", map[string]any{"configId": id}); Str(got, "spec.Labels.rev") != "2" {
		t.Fatalf("a refused swarm_config.update changed the labels: %s", coreJSON(got))
	}
	// version 0 takes the current index, by name; {} clears the labels.
	cleared := t.Must("swarm_config.update", map[string]any{"configId": name, "version": 0, "labels": map[string]any{}})
	spec, _ := cleared["spec"].(map[string]any)
	if l, _ := spec["Labels"].(map[string]any); spec == nil || len(l) != 0 || Str(cleared, "id") != id ||
		swarmNum(cleared, "version.Index") <= swarmNum(upd, "version.Index") {
		t.Fatalf("swarm_config.update by name with version 0 and labels {} = %s", coreJSON(cleared))
	}
	snWant(t, "swarm_config.update without labels",
		t.MustFail("swarm_config.update", map[string]any{"configId": id, "version": 0}, false), "invalid params", "labels")
	snWant(t, "swarm_config.update of an unknown config",
		t.MustFail("swarm_config.update", map[string]any{"configId": cfgUnknownID, "version": 0, "labels": map[string]any{}}, false),
		"404", "Swarm config not found")
}

// cfgDelete checks the confirmation of swarm_config.delete and removes the
// three configs by ID, by name and by unique ID prefix.
func cfgDelete(t *T, idA, nameB, idB, idT string) {
	t.Helper()
	snWant(t, "swarm_config.delete without confirm",
		t.MustFail("swarm_config.delete", map[string]any{"configId": idA}, false), "confirm", "Docker keeps no copy")
	if got := t.Must("swarm_config.get", map[string]any{"configId": idA}); Str(got, "id") != idA {
		t.Fatalf("a refused swarm_config.delete removed the config: %s", coreJSON(got))
	}
	prefixT := cfgUniquePrefix(t, idT)
	for _, del := range []struct{ ref, id string }{{idA, idA}, {nameB, idB}, {prefixT, idT}} {
		res := t.MustResult("swarm_config.delete", map[string]any{"configId": del.ref}, true)
		if !strings.Contains(res.Text, "Swarm config removed successfully") {
			t.Fatalf("swarm_config.delete %s = %s", del.ref, res.Text)
		}
		snWant(t, "swarm_config.get after delete",
			t.MustFail("swarm_config.get", map[string]any{"configId": del.id}, false), "404", "Swarm config not found")
	}
	snWant(t, "swarm_config.delete of an unknown config",
		t.MustFail("swarm_config.delete", map[string]any{"configId": cfgUnknownID}, true), "404", "Swarm config not found")
}

// TestSwarmConfigV3_InUse mounts a config in a service with no replicas
// (Docker counts the services that reference a config, not their tasks):
// the delete is refused and names the service, and once the service is
// gone the config deletes.
func TestSwarmConfigV3_InUse(t *testing.T) {
	EachSurfaceWith(t, Options{Env: Swarm}, func(t *T) {
		pre := cfgPrefix(t)
		name, svc := pre+"used", pre+"svc"
		cfg := cfgCreate(t, name, "used-"+runID, map[string]any{"arcane-mcp-e2e": runID}, nil)
		id := Str(cfg, "id")
		created := t.Must("swarm_service.create", map[string]any{"spec": map[string]any{
			"Name": svc,
			"Mode": map[string]any{"Replicated": map[string]any{"Replicas": 0}},
			"TaskTemplate": map[string]any{
				"ContainerSpec": map[string]any{
					"Image":   swarmBusybox,
					"Command": []any{"sleep", "3600"},
					"Labels":  map[string]any{"arcane-mcp-e2e": runID},
					"Configs": []any{map[string]any{
						"ConfigID": id, "ConfigName": name,
						"File": map[string]any{"Name": "/etc/mcpe2e.conf", "UID": "0", "GID": "0", "Mode": 292},
					}},
				},
				"Placement": map[string]any{"Constraints": []any{"node.id==" + Str(swarmManager(t), "id")}},
			},
		}})
		svcID := Str(created, "id")
		if svcID == "" {
			t.Fatalf("swarm_service.create = %s", coreJSON(created))
		}
		// Cleanups run last first: the service goes before the config.
		t.Cleanup("swarm_service.delete", map[string]any{"serviceId": svcID})

		snWant(t, "swarm_config.delete of a config in use",
			t.MustFail("swarm_config.delete", map[string]any{"configId": id}, true), "400", "is in use by the following service", svc)
		if got := t.Must("swarm_config.get", map[string]any{"configId": id}); Str(got, "id") != id {
			t.Fatalf("a refused swarm_config.delete removed the config: %s", coreJSON(got))
		}

		t.MustConfirm("swarm_service.delete", map[string]any{"serviceId": svcID})
		var last string
		t.Eventually(30*time.Second, "the config to be free once its service is gone", func() bool {
			res := t.Attempt("swarm_config.delete", map[string]any{"configId": id}, true)
			last = res.Text
			return !res.IsError
		})
		if !strings.Contains(last, "Swarm config removed successfully") {
			t.Fatalf("swarm_config.delete after the service = %s", last)
		}
		snWant(t, "swarm_config.get after delete",
			t.MustFail("swarm_config.get", map[string]any{"configId": id}, false), "404", "Swarm config not found")
	})
}
