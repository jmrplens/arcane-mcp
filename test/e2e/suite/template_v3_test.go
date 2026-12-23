// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
)

// Scenarios of the template domain on Arcane v3.2.1. Templates and
// template registries belong to manager a, not to an environment, and every
// scenario sees them all: each one names what it creates
// mcpe2e-template-<run>-<surface>-<label>, searches by that prefix and
// deletes everything at the end. template.download names its local copy
// after the remote slug (uptime-kuma), so its delete is registered by the
// id the download returns. A registry that fails to load changes the
// answer to an unknown id (arcane-findings item 1), so the one these
// scenarios add lives only for the few calls that check that.

// tplUnknownID is a random version 4 UUID no template or registry has.
const tplUnknownID = "7a0f3c1e-9b2d-4c55-8e61-0d2f4a6b8c90"

// tplRefusedURL is a registry URL Arcane refuses to fetch (a loopback
// address, httpx.ValidateSafeRemoteURL) without any outside request.
const tplRefusedURL = "http://127.0.0.1:9/r.json"

// tplCommunityName is the name in the community registry's manifest.
const tplCommunityName = "Arcane Community Templates"

// tplUUID is the shape of the IDs Arcane gives templates and registries.
var tplUUID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

// tplPrefix is the name prefix of this domain's objects on one surface.
func tplPrefix(t *T) string {
	return fmt.Sprintf("mcpe2e-template-%s-%s-", runID, t.Surface[:3])
}

// tplWant fails t unless msg holds every one of wants, ignoring case.
func tplWant(t *T, what, msg string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(strings.ToLower(msg), strings.ToLower(w)) {
			t.Fatalf("%s: %q lacks %q", what, msg, w)
		}
	}
}

// tplIDs is the ids of a list answer's items, in order.
func tplIDs(data map[string]any) []string {
	ids := []string{}
	for _, it := range Items(data) {
		ids = append(ids, Str(it, "id"))
	}
	return ids
}

// tplHasEnv reports whether data has an envContent key at all (Arcane
// leaves an empty one out of its answers).
func tplHasEnv(data map[string]any) bool {
	_, ok := data["envContent"]
	return ok
}

// tplCreate creates a template from body, checks the answer echoes it,
// registers its delete and returns its id.
func tplCreate(t *T, body map[string]any) string {
	t.Helper()
	created := t.Must("template.create", body)
	id := Str(created, "id")
	if !tplUUID.MatchString(id) || Str(created, "name") != body["name"] || Str(created, "isCustom") != "true" ||
		Str(created, "isRemote") != "false" {
		t.Fatalf("template.create %v = %s", body, coreJSON(created))
	}
	t.Cleanup("template.delete", map[string]any{"id": id})
	return id
}

// TestTemplateV3_Local drives the local half of the domain on every
// surface, without any outside service: create (every optional field, the
// refusals), get, content (services and env variables parsed, a compose
// that does not parse), list (search, type, sort, paging), list_all, the
// partial update and its confirmation, delete, and the default templates.
func TestTemplateV3_Local(t *testing.T) {
	EachSurface(t, func(t *T) {
		pre := tplPrefix(t)
		compose := "x-arcane:\n  icon: https://example.com/" + runID + ".png\nservices:\n  web:\n    image: busybox:1.37\n" +
			"    environment:\n      - GREETING=${GREETING}\n"
		// Names a, b, c and descriptions zulu, (none), alpha: the name and
		// description orders differ, so the sorts below tell them apart.
		idA := tplCreate(t, map[string]any{
			"name": pre + "a", "description": "zulu " + pre, "content": compose, "envContent": "GREETING=hi\nOTHER=2\n",
		})
		idB := tplCreate(t, map[string]any{"name": pre + "b"})
		idC := tplCreate(t, map[string]any{"name": pre + "c", "description": "alpha " + pre, "envContent": ""})

		tplCreateChecks(t, pre, idA, idB, idC, compose)
		tplListChecks(t, pre, idA, idB, idC)
		tplUpdateChecks(t, idA, idB, pre+"a", compose)
		tplDeleteChecks(t, idC)
		tplDefaultChecks(t)
	})
}

// tplCreateChecks reads the three templates back and checks what
// template.create refuses.
func tplCreateChecks(t *T, pre, idA, idB, idC, compose string) {
	t.Helper()
	a := t.Must("template.get", map[string]any{"id": idA})
	if Str(a, "content") != compose || Str(a, "envContent") != "GREETING=hi\nOTHER=2\n" || Str(a, "description") != "zulu "+pre ||
		Str(a, "metadata.iconUrl") != "https://example.com/"+runID+".png" {
		t.Fatalf("template.get %s = %s", idA, coreJSON(a))
	}
	// A name alone is a template (v3: every body field is optional): no
	// compose text and no env.
	if b := t.Must("template.get", map[string]any{"id": idB}); Str(b, "name") != pre+"b" || Str(b, "content") != "" || tplHasEnv(b) {
		t.Fatalf("template.get of a template created with a name alone = %s", coreJSON(b))
	}
	// An empty envContent stores none.
	if c := t.Must("template.get", map[string]any{"id": idC}); tplHasEnv(c) {
		t.Fatalf("template.get of a template created with envContent \"\" = %s", coreJSON(c))
	}
	tc := t.Must("template.content", map[string]any{"id": idA})
	if Str(tc, "template.id") != idA || Str(tc, "content") != compose || Str(tc, "services") != `["web"]` ||
		Str(tc, "isFolderTemplate") != "false" || Str(tc, "envContent") != "GREETING=hi\nOTHER=2\n" ||
		!strings.Contains(Str(tc, "envVariables"), `{"key":"GREETING","value":"hi"}`) ||
		!strings.Contains(Str(tc, "envVariables"), `{"key":"OTHER","value":"2"}`) {
		t.Fatalf("template.content %s = %s", idA, coreJSON(tc))
	}
	// Refusals: a missing name is Arcane's normalization (400 since
	// v3.4.0), an empty or blank one its schema check.
	tplWant(t, "template.create without a name", t.MustFail("template.create", map[string]any{"description": "x"}, false),
		"400", "must contain at least 1 characters")
	tplWant(t, "template.create with an empty name", t.MustFail("template.create", map[string]any{"name": ""}, false), "length")
	tplWant(t, "template.create with a blank name", t.MustFail("template.create", map[string]any{"name": "   "}, false), "length")
	// None of them left a template behind.
	if ids := tplIDs(t.Must("template.list", map[string]any{"search": pre, "limit": -1})); len(ids) != 3 {
		t.Fatalf("templates of %s after the refusals = %v, want the three created", pre, ids)
	}
}

// tplListChecks checks search, type, sort and paging of template.list,
// and template.list_all.
func tplListChecks(t *T, pre, idA, idB, idC string) {
	t.Helper()
	all := t.Must("template.list", map[string]any{"search": pre})
	if ids := tplIDs(all); strings.Join(ids, ",") != strings.Join([]string{idA, idB, idC}, ",") ||
		swarmNum(all, "pagination.totalItems") != 3 || swarmNum(all, "pagination.grandTotalItems") < 3 {
		t.Fatalf("template.list search %s = %s, want a, b, c by name", pre, coreJSON(all))
	}
	for _, it := range Items(all) {
		if Str(it, "content") != "" || tplHasEnv(it) {
			t.Fatalf("template.list item carries content: %s", coreJSON(it))
		}
	}
	order := func(params map[string]any, want ...string) {
		t.Helper()
		params["search"] = pre
		if ids := tplIDs(t.Must("template.list", params)); strings.Join(ids, ",") != strings.Join(want, ",") {
			t.Fatalf("template.list %v = %v, want %v", params, ids, want)
		}
	}
	// Descriptions: b has none, c alpha, a zulu.
	order(map[string]any{"sort": "description", "order": "asc"}, idB, idC, idA)
	order(map[string]any{"sort": "description", "order": "desc"}, idA, idC, idB)
	order(map[string]any{"sort": "name", "order": "desc"}, idC, idB, idA)
	order(map[string]any{"sort": "bogus", "order": "desc"}, idC, idB, idA)
	// type: false keeps the local ones, true only remote ones, a value
	// that is not a boolean filters nothing.
	order(map[string]any{"type": "false"}, idA, idB, idC)
	order(map[string]any{"type": "true"})
	order(map[string]any{"type": "false,true"}, idA, idB, idC)
	order(map[string]any{"type": "bogus"}, idA, idB, idC)
	// search matches the description too.
	if ids := tplIDs(t.Must("template.list", map[string]any{"search": "zulu " + pre})); len(ids) != 1 || ids[0] != idA {
		t.Fatalf("template.list search by description = %v, want only %s", ids, idA)
	}
	page := t.Must("template.list", map[string]any{"search": pre, "limit": 1, "start": 1})
	if ids := tplIDs(page); len(ids) != 1 || ids[0] != idB || Str(page, "pagination.hasNextPage") != "true" ||
		swarmNum(page, "pagination.totalPages") != 3 || swarmNum(page, "pagination.totalItems") != 3 {
		t.Fatalf("template.list limit 1 start 1 = %s, want b and a next page", coreJSON(page))
	}
	if ids := tplIDs(t.Must("template.list", map[string]any{"search": pre, "limit": -1})); len(ids) != 3 {
		t.Fatalf("template.list limit -1 = %v, want the three", ids)
	}
	listAll := Items(t.Must("template.list_all", nil))
	for _, id := range []string{idA, idB, idC} {
		it := FindItem(listAll, "id", id)
		if it == nil || Str(it, "content") != "" || Str(it, "isRemote") != "false" {
			t.Fatalf("template.list_all item %s = %v", id, it)
		}
	}
}

// tplUpdateChecks checks the partial update, its confirmation and its
// refusals.
func tplUpdateChecks(t *T, idA, idB, nameA, compose string) {
	t.Helper()
	get := func() map[string]any { t.Helper(); return t.Must("template.get", map[string]any{"id": idA}) }
	// A description alone needs no confirm and keeps the rest.
	upd := t.Must("template.update", map[string]any{"id": idA, "description": "zulu updated"})
	if Str(upd, "description") != "zulu updated" {
		t.Fatalf("template.update description = %s", coreJSON(upd))
	}
	if a := get(); Str(a, "name") != nameA || Str(a, "description") != "zulu updated" || Str(a, "content") != compose ||
		Str(a, "envContent") != "GREETING=hi\nOTHER=2\n" {
		t.Fatalf("template.get after a description update = %s", coreJSON(a))
	}
	// Sending content needs confirm, and the refusal carries the note.
	newCompose := "services:\n  web:\n    image: busybox:1.37\n  db:\n    image: busybox:1.37\n"
	tplWant(t, "template.update content without confirm",
		t.MustFail("template.update", map[string]any{"id": idA, "content": newCompose}, false),
		"destructive when", "content", "keeps no earlier version")
	if a := get(); Str(a, "content") != compose {
		t.Fatalf("a refused template.update changed the content: %s", coreJSON(a))
	}
	t.MustConfirm("template.update", map[string]any{"id": idA, "content": newCompose})
	if a := get(); Str(a, "content") != newCompose || Str(a, "description") != "zulu updated" || Str(a, "envContent") != "GREETING=hi\nOTHER=2\n" {
		t.Fatalf("template.get after a content update = %s", coreJSON(a))
	}
	if tc := t.Must("template.content", map[string]any{"id": idA}); Str(tc, "services") != `["db","web"]` && Str(tc, "services") != `["web","db"]` {
		t.Fatalf("template.content services after the update = %s", Str(tc, "services"))
	}
	// envContent "" empties the env.
	t.MustConfirm("template.update", map[string]any{"id": idA, "envContent": ""})
	if a := get(); tplHasEnv(a) || Str(a, "content") != newCompose {
		t.Fatalf("template.get after envContent \"\" = %s", coreJSON(a))
	}
	// The id alone changes nothing.
	t.Must("template.update", map[string]any{"id": idA})
	if a := get(); Str(a, "name") != nameA || Str(a, "description") != "zulu updated" || Str(a, "content") != newCompose {
		t.Fatalf("template.get after an update with the id alone = %s", coreJSON(a))
	}
	tplUpdateRefusals(t, idA, idB, nameA)
}

// tplUpdateRefusals checks a compose that does not parse and what
// template.update refuses.
func tplUpdateRefusals(t *T, idA, idB, nameA string) {
	t.Helper()
	// A compose that does not parse is stored and lists no services.
	t.MustConfirm("template.update", map[string]any{"id": idB, "content": "services: [unclosed\n"})
	if tc := t.Must("template.content", map[string]any{"id": idB}); Str(tc, "content") != "services: [unclosed\n" ||
		(Str(tc, "services") != "" && Str(tc, "services") != "[]") {
		t.Fatalf("template.content of a compose that does not parse = %s", coreJSON(tc))
	}
	tplWant(t, "template.update with an empty name", t.MustFail("template.update", map[string]any{"id": idA, "name": ""}, false), "length")
	tplWant(t, "template.update of an unknown id", t.MustFail("template.update", map[string]any{"id": tplUnknownID, "description": "x"}, false), "not found")
	tplWant(t, "template.update of a remote id",
		t.MustFail("template.update", map[string]any{"id": "remote:" + tplUnknownID + ":uptime-kuma", "description": "x"}, false), "template not found")
	if a := t.Must("template.get", map[string]any{"id": idA}); Str(a, "name") != nameA {
		t.Fatalf("a refused template.update renamed the template: %s", coreJSON(a))
	}
}

// tplDeleteChecks checks the delete's confirmation and what is gone after.
func tplDeleteChecks(t *T, id string) {
	t.Helper()
	tplWant(t, "template.delete without confirm", t.MustFail("template.delete", map[string]any{"id": id}, false), "Arcane keeps no copy")
	t.Must("template.get", map[string]any{"id": id})
	t.MustConfirm("template.delete", map[string]any{"id": id})
	tplWant(t, "template.get after delete", t.MustFail("template.get", map[string]any{"id": id}, false), "template not found")
	tplWant(t, "template.content after delete", t.MustFail("template.content", map[string]any{"id": id}, false), "not found")
	tplWant(t, "template.delete again", t.MustFail("template.delete", map[string]any{"id": id}, true), "not found")
	if FindItem(Items(t.Must("template.list_all", nil)), "id", id) != nil {
		t.Fatalf("template %s still in template.list_all after delete", id)
	}
	tplWant(t, "template.delete of a remote id",
		t.MustFail("template.delete", map[string]any{"id": "remote:" + tplUnknownID + ":uptime-kuma"}, true), "not found")
}

// tplDefaultChecks reads the default templates, refuses a save without
// confirm, saves a marked copy and restores the originals.
func tplDefaultChecks(t *T) {
	t.Helper()
	def := t.Must("template.default_get", nil)
	origCompose, origEnv := Str(def, "composeTemplate"), Str(def, "envTemplate")
	swarm, swarmEnv := Str(def, "swarmStackTemplate"), Str(def, "swarmStackEnvTemplate")
	if origCompose == "" || origEnv == "" || swarm == "" || swarmEnv == "" {
		t.Fatalf("template.default_get = %s, want the four defaults", coreJSON(def))
	}
	t.Cleanup("template.default_save", map[string]any{"composeContent": origCompose, "envContent": origEnv})
	marker := "# " + t.Name("template-default") + "\n"
	save := map[string]any{"composeContent": marker + origCompose, "envContent": origEnv + marker}
	tplWant(t, "template.default_save without confirm", t.MustFail("template.default_save", save, false),
		"every new project starts from")
	if got := t.Must("template.default_get", nil); Str(got, "composeTemplate") != origCompose {
		t.Fatalf("a refused template.default_save changed the default: %s", coreJSON(got))
	}
	t.MustConfirm("template.default_save", save)
	got := t.Must("template.default_get", nil)
	if Str(got, "composeTemplate") != marker+origCompose || Str(got, "envTemplate") != origEnv+marker ||
		Str(got, "swarmStackTemplate") != swarm || Str(got, "swarmStackEnvTemplate") != swarmEnv {
		t.Fatalf("template.default_get after save = %s", coreJSON(got))
	}
	t.MustConfirm("template.default_save", map[string]any{"composeContent": origCompose, "envContent": origEnv})
	if back := t.Must("template.default_get", nil); Str(back, "composeTemplate") != origCompose || Str(back, "envTemplate") != origEnv {
		t.Fatalf("template.default_get after the restore = %s", coreJSON(back))
	}
}

// TestTemplateV3_Registry drives the registry half of the domain on every
// surface with the community registry (projTemplateRegistryURL):
// registry_fetch and its failures, registry_create (manifest fill, enabled
// left out, refusals), registry_list (lastFetchError), registry_update
// (partial, refills, disable), registry_delete, the remote templates in
// list, list_all, get and content, and template.download (confirmation,
// a re-download, a folder-backed copy's update rules).
func TestTemplateV3_Registry(t *testing.T) {
	EachSurface(t, func(t *T) {
		pre := tplPrefix(t)
		tplFetchChecks(t)
		tplRegistryCreateChecks(t, pre)
		regID := tplRegistryEnabled(t, pre)
		remoteID := "remote:" + regID + ":uptime-kuma"
		tplRemoteChecks(t, pre, regID, remoteID)
		localID := tplDownloadChecks(t, regID, remoteID)
		tplRegistryUpdateChecks(t, pre, regID, remoteID)
		tplFailingRegistry(t, pre)
		tplRegistryDeleteChecks(t, regID, localID)
	})
}

// tplFetchChecks fetches the community manifest and three that fail.
func tplFetchChecks(t *T) {
	t.Helper()
	fetched := t.Must("template.registry_fetch", map[string]any{"url": projTemplateRegistryURL})
	remote := projItems(fetched, "templates")
	if Str(fetched, "name") != tplCommunityName || len(remote) < 10 || FindItem(remote, "id", "uptime-kuma") == nil {
		t.Fatalf("template.registry_fetch = %s", coreJSON(fetched))
	}
	if kuma := FindItem(remote, "id", "uptime-kuma"); !strings.HasPrefix(Str(kuma, "compose_url"), "https://") {
		t.Fatalf("template.registry_fetch uptime-kuma = %s", coreJSON(kuma))
	}
	base := strings.TrimSuffix(projTemplateRegistryURL, "registry.json")
	tplWant(t, "template.registry_fetch of a refused address",
		t.MustFail("template.registry_fetch", map[string]any{"url": tplRefusedURL}, false), "Failed to fetch registry")
	tplWant(t, "template.registry_fetch of a missing file",
		t.MustFail("template.registry_fetch", map[string]any{"url": base + "nonexistent-" + runID + ".json"}, false), "Failed to fetch registry")
	tplWant(t, "template.registry_fetch of a page that is not JSON",
		t.MustFail("template.registry_fetch", map[string]any{"url": base + "README.md"}, false), "Invalid JSON")
}

// tplRegistryCreateChecks checks registry_create's refusals, a registry
// created with enabled left out (saved enabled since Arcane v3.3.0,
// #5279) and one created with enabled false (its templates not listed),
// then deletes both.
func tplRegistryCreateChecks(t *T, pre string) {
	t.Helper()
	tplWant(t, "template.registry_create without url",
		t.MustFail("template.registry_create", map[string]any{"name": pre + "nourl", "description": "x"}, false), "registry URL is required")
	tplWant(t, "template.registry_create of a refused address without a name",
		t.MustFail("template.registry_create", map[string]any{"url": tplRefusedURL, "enabled": false}, false), "Remote URL is not allowed")
	def := t.Must("template.registry_create", map[string]any{"name": pre + "def", "description": "default", "url": projTemplateRegistryURL})
	defID := Str(def, "id")
	if !tplUUID.MatchString(defID) || Str(def, "enabled") != "true" {
		t.Fatalf("template.registry_create without enabled = %s", coreJSON(def))
	}
	t.Cleanup("template.registry_delete", map[string]any{"id": defID})
	if r := FindItem(Items(t.Must("template.registry_list", nil)), "id", defID); r == nil || Str(r, "enabled") != "true" {
		t.Fatalf("template.registry_list item of a registry created without enabled = %v", r)
	}
	t.MustConfirm("template.registry_delete", map[string]any{"id": defID})

	off := t.Must("template.registry_create", map[string]any{"name": pre + "off", "description": "disabled", "url": projTemplateRegistryURL, "enabled": false})
	offID := Str(off, "id")
	if !tplUUID.MatchString(offID) {
		t.Fatalf("template.registry_create = %s", coreJSON(off))
	}
	t.Cleanup("template.registry_delete", map[string]any{"id": offID})
	r := FindItem(Items(t.Must("template.registry_list", nil)), "id", offID)
	if r == nil || Str(r, "enabled") != "false" || Str(r, "name") != pre+"off" || Str(r, "url") != projTemplateRegistryURL {
		t.Fatalf("template.registry_list item of a registry created with enabled false = %v", r)
	}
	if FindItem(Items(t.Must("template.list_all", nil)), "registryId", offID) != nil {
		t.Fatalf("template.list_all lists templates of the disabled registry %s", offID)
	}
	tplWant(t, "template.registry_delete without confirm",
		t.MustFail("template.registry_delete", map[string]any{"id": offID}, false), "Local copies made with template.download stay")
	t.MustConfirm("template.registry_delete", map[string]any{"id": offID})
	if FindItem(Items(t.Must("template.registry_list", nil)), "id", offID) != nil {
		t.Fatalf("registry %s still listed after delete", offID)
	}
	tplWant(t, "template.registry_delete again", t.MustFail("template.registry_delete", map[string]any{"id": offID}, true), "registry not found")
}

// tplRegistryEnabled adds the community registry, enabled, without a
// description (Arcane takes the manifest's), and returns its id.
func tplRegistryEnabled(t *T, pre string) string {
	t.Helper()
	reg := t.Must("template.registry_create", map[string]any{"name": pre + "reg", "url": projTemplateRegistryURL, "enabled": true})
	regID := Str(reg, "id")
	if !tplUUID.MatchString(regID) || Str(reg, "name") != pre+"reg" || Str(reg, "description") == "" || Str(reg, "enabled") != "true" {
		t.Fatalf("template.registry_create without a description = %s", coreJSON(reg))
	}
	t.Cleanup("template.registry_delete", map[string]any{"id": regID})
	r := FindItem(Items(t.Must("template.registry_list", nil)), "id", regID)
	if r == nil || Str(r, "description") != Str(reg, "description") || Str(r, "enabled") != "true" || Str(r, "lastFetchError") != "" {
		t.Fatalf("template.registry_list item = %v", r)
	}
	return regID
}

// tplRemoteChecks checks the registry's templates in list_all, list, get
// and content.
func tplRemoteChecks(t *T, pre, regID, remoteID string) {
	t.Helper()
	var mine []map[string]any
	for _, it := range Items(t.Must("template.list_all", nil)) {
		if Str(it, "registryId") == regID {
			mine = append(mine, it)
		}
	}
	if len(mine) < 10 || FindItem(mine, "id", remoteID) == nil {
		t.Fatalf("template.list_all has %d templates of registry %s, none %s", len(mine), regID, remoteID)
	}
	for _, it := range mine {
		if Str(it, "isRemote") != "true" || !strings.HasPrefix(Str(it, "id"), "remote:"+regID+":") || Str(it, "content") != "" {
			t.Fatalf("template.list_all remote item = %s", coreJSON(it))
		}
	}
	// search reads the name (Uptime Kuma), not the id's slug.
	if ids := tplIDs(t.Must("template.list", map[string]any{"search": "uptime", "type": "true", "limit": -1})); !strings.Contains(strings.Join(ids, ","), remoteID) {
		t.Fatalf("template.list type=true search uptime = %v, want %s", ids, remoteID)
	}
	if ids := tplIDs(t.Must("template.list", map[string]any{"search": pre, "type": "true"})); len(ids) != 0 {
		t.Fatalf("template.list type=true search %s = %v, want none", pre, ids)
	}
	tplIsRemoteOrder(t)
	got := t.Must("template.get", map[string]any{"id": remoteID})
	if Str(got, "isRemote") != "true" || Str(got, "content") != "" || Str(got, "registry.name") != pre+"reg" ||
		Str(got, "registryId") != regID || !strings.HasPrefix(Str(got, "metadata.remoteUrl"), "https://") {
		t.Fatalf("template.get %s = %s", remoteID, coreJSON(got))
	}
	tplWant(t, "template.get of a slug no registry has",
		t.MustFail("template.get", map[string]any{"id": "remote:" + regID + ":no-such-" + runID}, false), "not found in any registered registry")
	tplWant(t, "template.get of an unknown id", t.MustFail("template.get", map[string]any{"id": tplUnknownID}, false), "template not found")
	tplWant(t, "template.update of a remote template",
		t.MustFail("template.update", map[string]any{"id": remoteID, "description": "x"}, false), "template not found")
	tplWant(t, "template.delete of a remote template",
		t.MustFail("template.delete", map[string]any{"id": remoteID}, true), "template not found")
}

// tplIsRemoteOrder checks sort isRemote ascending over every template:
// every local template before every remote one, and some remote ones.
func tplIsRemoteOrder(t *T) {
	t.Helper()
	sorted := Items(t.Must("template.list", map[string]any{"sort": "isRemote", "order": "asc", "limit": -1}))
	seenRemote := false
	for _, it := range sorted {
		remote := Str(it, "isRemote") == "true"
		if seenRemote && !remote {
			t.Fatalf("template.list sort isRemote asc puts a local template after a remote one: %s", coreJSON(it))
		}
		seenRemote = seenRemote || remote
	}
	if !seenRemote {
		t.Fatalf("template.list limit -1 shows no remote template")
	}
}

// tplRemoteContent reads the remote template's content, or reports false
// when the template host failed to answer (templateHostDown).
func tplRemoteContent(t *T, remoteID string) (map[string]any, bool) {
	t.Helper()
	res := t.Attempt("template.content", map[string]any{"id": remoteID}, false)
	if res.IsError {
		if templateHostDown.MatchString(res.Text) {
			t.Logf("template.content of %s excused: the template host failed to answer: %s", remoteID, res.Text)
			return nil, false
		}
		t.Fatalf("template.content %s: %s", remoteID, res.Text)
	}
	return res.Data, true
}

// tplDownloadChecks checks template.content of the remote template and
// template.download: the confirmation, the local copy, its update rules,
// a re-download and the refusals. It returns the copy's id, "" when the
// template host failed to answer.
func tplDownloadChecks(t *T, regID, remoteID string) string {
	t.Helper()
	tplWant(t, "template.download without confirm", t.MustFail("template.download", map[string]any{"id": remoteID}, false), "downloaded before")
	tplWant(t, "template.download of a slug no registry has",
		t.MustFail("template.download", map[string]any{"id": "remote:" + regID + ":no-such-" + runID}, true), "not found")
	rc, ok := tplRemoteContent(t, remoteID)
	if !ok {
		return ""
	}
	if Str(rc, "content") == "" || Str(rc, "services") != `["app"]` || Str(rc, "isFolderTemplate") != "false" ||
		!strings.Contains(Str(rc, "envVariables"), `"key":"APP_PORT"`) || Str(rc, "template.id") != remoteID {
		t.Fatalf("template.content %s = %s", remoteID, coreJSON(rc))
	}
	res := t.Attempt("template.download", map[string]any{"id": remoteID}, true)
	if res.IsError {
		if templateHostDown.MatchString(res.Text) {
			t.Logf("template.download excused: the template host failed to answer: %s", res.Text)
			return ""
		}
		t.Fatalf("template.download %s: %s", remoteID, res.Text)
	}
	dl := res.Data
	localID := Str(dl, "id")
	if tplUUID.MatchString(localID) {
		t.Cleanup("template.delete", map[string]any{"id": localID})
	}
	if !tplUUID.MatchString(localID) || !strings.HasPrefix(Str(dl, "name"), "uptime-kuma") || Str(dl, "isRemote") != "false" ||
		Str(dl, "isCustom") != "true" || !strings.HasPrefix(Str(dl, "description"), "Imported from ") ||
		Str(dl, "content") != Str(rc, "content") || Str(dl, "envContent") != Str(rc, "envContent") || Str(dl, "metadata.remoteUrl") == "" {
		t.Fatalf("template.download %s = %s", remoteID, coreJSON(dl))
	}
	if ids := tplIDs(t.Must("template.list", map[string]any{"search": Str(dl, "name"), "type": "false", "limit": -1})); !strings.Contains(strings.Join(ids, ","), localID) {
		t.Fatalf("template.list type=false misses the downloaded copy %s: %v", localID, ids)
	}
	tplDownloadedCopy(t, remoteID, localID, rc)
	return localID
}

// tplDownloadedCopy checks the update rules of a downloaded copy, a
// second download and the download of a local id. rc is the remote
// template's content.
func tplDownloadedCopy(t *T, remoteID, localID string, rc map[string]any) {
	t.Helper()
	// The copy is folder-backed: its name and description are locked, its
	// env edit is written to the folder.
	if tc := t.Must("template.content", map[string]any{"id": localID}); Str(tc, "isFolderTemplate") != "true" || Str(tc, "content") != Str(rc, "content") {
		t.Fatalf("template.content of the downloaded copy = %s", coreJSON(tc))
	}
	tplWant(t, "template.update renaming a downloaded copy",
		t.MustFail("template.update", map[string]any{"id": localID, "name": "other-" + runID}, false), "cannot be changed")
	t.MustConfirm("template.update", map[string]any{"id": localID, "envContent": "APP_PORT=3001\n"})
	if tc := t.Must("template.content", map[string]any{"id": localID}); Str(tc, "envContent") != "APP_PORT=3001\n" || Str(tc, "isFolderTemplate") != "true" {
		t.Fatalf("template.content after the env update = %s", coreJSON(tc))
	}
	// A second download keeps the id and brings the registry's env back.
	res := t.Attempt("template.download", map[string]any{"id": remoteID}, true)
	switch {
	case res.IsError && templateHostDown.MatchString(res.Text):
		t.Logf("second template.download excused: the template host failed to answer: %s", res.Text)
	case res.IsError:
		t.Fatalf("second template.download %s: %s", remoteID, res.Text)
	default:
		if Str(res.Data, "id") != localID || Str(res.Data, "envContent") != Str(rc, "envContent") {
			t.Fatalf("second template.download = %s, want id %s and the registry's env", coreJSON(res.Data), localID)
		}
		if got := t.Must("template.get", map[string]any{"id": localID}); Str(got, "envContent") != Str(rc, "envContent") {
			t.Fatalf("template.get after the second download = %s", coreJSON(got))
		}
	}
	tplWant(t, "template.download of a local template", t.MustFail("template.download", map[string]any{"id": localID}, true), "already local")
}

// tplRegistryUpdateChecks checks the partial registry update, its refills
// and refusals, and that disabling hides the registry's templates.
func tplRegistryUpdateChecks(t *T, pre, regID, remoteID string) {
	t.Helper()
	reg := func() map[string]any {
		t.Helper()
		r := FindItem(Items(t.Must("template.registry_list", nil)), "id", regID)
		if r == nil {
			t.Fatalf("template.registry_list misses %s", regID)
		}
		return r
	}
	t.Must("template.registry_update", map[string]any{"id": regID, "description": "e2e registry updated"})
	if r := reg(); Str(r, "description") != "e2e registry updated" || Str(r, "name") != pre+"reg" ||
		Str(r, "url") != projTemplateRegistryURL || Str(r, "enabled") != "true" {
		t.Fatalf("registry after a description update = %s", coreJSON(r))
	}
	// An empty name is refilled from the manifest.
	t.Must("template.registry_update", map[string]any{"id": regID, "name": ""})
	if r := reg(); Str(r, "name") != tplCommunityName || Str(r, "description") != "e2e registry updated" {
		t.Fatalf("registry after an empty name = %s", coreJSON(r))
	}
	t.Must("template.registry_update", map[string]any{"id": regID, "name": pre + "reg"})
	tplWant(t, "template.registry_update with an empty url",
		t.MustFail("template.registry_update", map[string]any{"id": regID, "url": ""}, false), "registry URL is required")
	tplWant(t, "template.registry_update of an unknown id",
		t.MustFail("template.registry_update", map[string]any{"id": tplUnknownID, "description": "x"}, false), "registry not found")
	// Disabled: the rest kept, its templates gone at once.
	t.Must("template.registry_update", map[string]any{"id": regID, "enabled": false})
	if r := reg(); Str(r, "enabled") != "false" || Str(r, "name") != pre+"reg" || Str(r, "url") != projTemplateRegistryURL ||
		Str(r, "description") != "e2e registry updated" {
		t.Fatalf("registry after enabled=false = %s", coreJSON(r))
	}
	if FindItem(Items(t.Must("template.list_all", nil)), "registryId", regID) != nil {
		t.Fatalf("template.list_all still lists templates of the disabled registry %s", regID)
	}
	tplWant(t, "template.get of a disabled registry's template",
		t.MustFail("template.get", map[string]any{"id": remoteID}, false), "not found")
	// A changed url is fetched, and a failed fetch fails the update only
	// when name or description must come from the manifest: with both set
	// even a refused address is saved. Done while disabled, so the refused
	// address is never loaded.
	tplWant(t, "template.registry_update to a refused url with an empty name",
		t.MustFail("template.registry_update", map[string]any{"id": regID, "url": tplRefusedURL, "name": ""}, false),
		"Remote URL is not allowed")
	if r := reg(); Str(r, "url") != projTemplateRegistryURL || Str(r, "name") != pre+"reg" {
		t.Fatalf("registry after a refused url update = %s", coreJSON(r))
	}
	t.Must("template.registry_update", map[string]any{"id": regID, "url": tplRefusedURL})
	if r := reg(); Str(r, "url") != tplRefusedURL || Str(r, "name") != pre+"reg" || Str(r, "description") != "e2e registry updated" {
		t.Fatalf("registry after a refused url with name and description set = %s", coreJSON(r))
	}
	t.Must("template.registry_update", map[string]any{"id": regID, "url": projTemplateRegistryURL})
	if r := reg(); Str(r, "url") != projTemplateRegistryURL || Str(r, "enabled") != "false" {
		t.Fatalf("registry after the url restore = %s", coreJSON(r))
	}
}

// tplFailingRegistry adds an enabled registry on a refused address while
// no other registry of these scenarios is enabled, checks its
// lastFetchError and the answer to an unknown id it causes, and deletes it
// at once.
func tplFailingRegistry(t *T, pre string) {
	t.Helper()
	bad := t.Must("template.registry_create", map[string]any{
		"name": pre + "bad", "description": "refused address", "url": tplRefusedURL, "enabled": true,
	})
	badID := Str(bad, "id")
	if !tplUUID.MatchString(badID) {
		t.Fatalf("template.registry_create of a refused address with a name = %s", coreJSON(bad))
	}
	t.Cleanup("template.registry_delete", map[string]any{"id": badID})
	// Asserted only after the delete below, so a failed check never
	// leaves the failing registry enabled for other scenarios.
	unknown := t.MustFail("template.get", map[string]any{"id": tplUnknownID}, false)
	t.Must("template.list_all", nil)
	r := FindItem(Items(t.Must("template.registry_list", nil)), "id", badID)
	t.MustConfirm("template.registry_delete", map[string]any{"id": badID})
	if r == nil || !strings.Contains(Str(r, "lastFetchError"), "blocked IP address 127.0.0.1") {
		t.Fatalf("template.registry_list item of a registry on a refused address = %v", r)
	}
	tplWant(t, "template.get of an unknown id while the only enabled registry fails", unknown, "registry refresh error", "Remote URL is not allowed")
	tplWant(t, "template.get of an unknown id after the failing registry left",
		t.MustFail("template.get", map[string]any{"id": tplUnknownID}, false), "template not found")
}

// tplRegistryDeleteChecks deletes the registry and checks that a
// downloaded copy of one of its templates stays.
func tplRegistryDeleteChecks(t *T, regID, localID string) {
	t.Helper()
	t.MustConfirm("template.registry_delete", map[string]any{"id": regID})
	if FindItem(Items(t.Must("template.registry_list", nil)), "id", regID) != nil {
		t.Fatalf("registry %s still listed after delete", regID)
	}
	all := Items(t.Must("template.list_all", nil))
	if FindItem(all, "registryId", regID) != nil {
		t.Fatalf("template.list_all lists templates of the deleted registry %s", regID)
	}
	tplWant(t, "template.registry_delete again", t.MustFail("template.registry_delete", map[string]any{"id": regID}, true), "registry not found")
	if localID == "" {
		return
	}
	if FindItem(all, "id", localID) == nil {
		t.Fatalf("the downloaded copy %s left template.list_all with its registry", localID)
	}
	t.MustConfirm("template.delete", map[string]any{"id": localID})
	tplWant(t, "template.get of the deleted copy", t.MustFail("template.get", map[string]any{"id": localID}, false), "template not found")
	if FindItem(Items(t.Must("template.list_all", nil)), "id", localID) != nil {
		t.Fatalf("the deleted copy %s came back in template.list_all", localID)
	}
}
