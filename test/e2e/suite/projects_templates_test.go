// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"regexp"
	"strings"
	"testing"
)

// templateHostDown matches Arcane's error for a template download whose
// compose file the template host did not serve: a 5xx, a failed request
// (connection, timeout) or a failed name lookup (Arcane v3.2.1,
// internal/template/service.go FetchRaw and pkg/httpx/safe_remote.go). The same
// pattern narrows the host-dependent declaration in
// cmd/audit_e2e_coverage/declarations.go.
var templateHostDown = regexp.MustCompile(`failed to fetch compose content from \S+: (HTTP status 5\d\d for URL|failed to fetch |Remote URL is not allowed: lookup )`)

// projTemplateRegistryURL is Arcane's public community registry, read from
// its GitHub source (byte-identical to https://registry.getarcane.app/
// registry.json, which answered GitHub Actions runners 502). Arcane refuses
// registry and template URLs that resolve to private addresses
// (httpx.ValidateSafeRemoteURL), so a registry served from inside the estate
// cannot be used.
const projTemplateRegistryURL = "https://raw.githubusercontent.com/getarcaneapp/templates/main/registry.json"

// TestProjects_Templates covers custom templates, the default templates and
// template registries, including downloading a remote template.
func TestProjects_Templates(t *testing.T) {
	EachSurface(t, func(t *T) {
		projTemplateDefaults(t)
		projTemplateCRUD(t)
		regID := projTemplateRegistry(t)
		projTemplateDownload(t, regID)

		t.MustConfirm("template.registry_delete", map[string]any{"id": regID})
		if regs := t.Must("template.registry_list", nil); FindItem(Items(regs), "id", regID) != nil {
			t.Fatalf("registry %s still listed after delete", regID)
		}
	})
}

// projTemplateDefaults changes the default templates and restores them.
func projTemplateDefaults(t *T) {
	def := t.Must("template.default_get", nil)
	origCompose, origEnv := Str(def, "composeTemplate"), Str(def, "envTemplate")
	if origCompose == "" {
		t.Fatalf("template.default_get = %v", def)
	}
	t.Cleanup("template.default_save", map[string]any{"composeContent": origCompose, "envContent": origEnv})
	marker := "# " + t.Name("default") + "\n"
	t.MustConfirm("template.default_save", map[string]any{"composeContent": marker + origCompose, "envContent": origEnv + marker})
	def = t.Must("template.default_get", nil)
	if !strings.HasPrefix(Str(def, "composeTemplate"), marker) || !strings.HasSuffix(Str(def, "envTemplate"), marker) {
		t.Fatalf("template.default_get after save = %v", def)
	}
	t.MustConfirm("template.default_save", map[string]any{"composeContent": origCompose, "envContent": origEnv})
}

// projTemplateCRUD creates, reads, lists, updates and deletes a custom
// template.
func projTemplateCRUD(t *T) {
	name := t.Name("tpl")
	content := "services:\n  web:\n    image: busybox:1.37\n    environment:\n      - GREETING=${GREETING}\n"
	created := t.Must("template.create", map[string]any{
		"name": name, "description": "e2e template", "content": content, "envContent": "GREETING=hi\n",
	})
	id := Str(created, "id")
	if id == "" || Str(created, "name") != name {
		t.Fatalf("template.create = %v", created)
	}
	t.Cleanup("template.delete", map[string]any{"id": id})
	got := t.Must("template.get", map[string]any{"id": id})
	if Str(got, "content") != content || Str(got, "isCustom") != "true" {
		t.Fatalf("template.get = %v", got)
	}
	tc := t.Must("template.content", map[string]any{"id": id})
	if Str(tc, "content") != content || !strings.Contains(Str(tc, "envVariables"), "GREETING") || !strings.Contains(Str(tc, "services"), "web") {
		t.Fatalf("template.content = %v", tc)
	}
	if list := t.Must("template.list", map[string]any{"search": name}); FindItem(Items(list), "id", id) == nil {
		t.Fatalf("template.list misses %s: %v", name, list)
	}
	if all := t.Must("template.list_all", nil); FindItem(Items(all), "id", id) == nil {
		t.Fatalf("template.list_all misses %s", name)
	}
	// Sending content or envContent replaces stored text, so the update
	// needs confirm (DestructiveWhen, Arcane v3.2.1 partial update).
	t.MustConfirm("template.update", map[string]any{
		"id": id, "name": name, "description": "e2e template updated", "content": content, "envContent": "GREETING=bye\n",
	})
	got = t.Must("template.get", map[string]any{"id": id})
	if Str(got, "description") != "e2e template updated" || Str(got, "envContent") != "GREETING=bye\n" {
		t.Fatalf("template.get after update = %v", got)
	}
	t.MustConfirm("template.delete", map[string]any{"id": id})
	t.MustFail("template.get", map[string]any{"id": id}, false)
}

// projTemplateRegistry fetches the community registry, adds it, updates it,
// and returns its ID.
func projTemplateRegistry(t *T) string {
	fetched := t.Must("template.registry_fetch", map[string]any{"url": projTemplateRegistryURL})
	remote := projItems(fetched, "templates")
	if Str(fetched, "name") == "" || len(remote) == 0 {
		t.Fatalf("template.registry_fetch = %v", fetched)
	}
	regName := t.Name("registry")
	reg := t.Must("template.registry_create", map[string]any{
		"name": regName, "description": "e2e registry", "url": projTemplateRegistryURL, "enabled": true,
	})
	regID := Str(reg, "id")
	if regID == "" {
		t.Fatalf("template.registry_create = %v", reg)
	}
	t.Cleanup("template.registry_delete", map[string]any{"id": regID})
	if regs := t.Must("template.registry_list", nil); FindItem(Items(regs), "id", regID) == nil {
		t.Fatalf("template.registry_list misses %s: %v", regID, regs)
	}
	t.Must("template.registry_update", map[string]any{
		"id": regID, "name": regName, "description": "e2e registry updated", "url": projTemplateRegistryURL, "enabled": true,
	})
	r := FindItem(Items(t.Must("template.registry_list", nil)), "id", regID)
	if r == nil || Str(r, "description") != "e2e registry updated" {
		t.Fatalf("registry after update = %v", r)
	}
	return regID
}

// projTemplateDownload finds a remote template of registry regID and
// downloads it.
func projTemplateDownload(t *T, regID string) {
	var remoteID string
	for _, tpl := range Items(t.Must("template.list_all", nil)) {
		if Str(tpl, "registryId") == regID && Str(tpl, "isRemote") == "true" {
			remoteID = Str(tpl, "id")
			break
		}
	}
	if remoteID == "" {
		t.Fatalf("template.list_all shows no template of registry %s", regID)
	}
	// The compose file lives on registry.getarcane.app, which fails to
	// answer now and then (GitHub's runners got 502 on 2026-10-24). A 5xx,
	// a failed connection or a failed name lookup is that service, not the
	// action, so only the download half is skipped then; anything else (a
	// 404 for a wrong reference, a refused address) fails the scenario.
	// A download overwrites an earlier local copy, so every call needs
	// confirm.
	if res := t.Attempt("template.download", map[string]any{"id": remoteID}, true); res.IsError && templateHostDown.MatchString(res.Text) {
		t.Logf("template.download skipped: the template host failed to answer: %s", res.Text)
	} else {
		if res.IsError {
			t.Fatalf("template.download: %s", res.Text)
		}
		dl := res.Data
		localID := Str(dl, "id")
		if localID == "" || localID == remoteID || Str(dl, "isRemote") == "true" || Str(dl, "content") == "" {
			t.Fatalf("template.download = %v", dl)
		}
		t.Cleanup("template.delete", map[string]any{"id": localID})
		if got := t.Must("template.get", map[string]any{"id": localID}); Str(got, "content") != Str(dl, "content") {
			t.Fatalf("downloaded template = %v", got)
		}
		t.MustConfirm("template.delete", map[string]any{"id": localID})
	}
}
