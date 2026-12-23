// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"encoding/base64"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// Scenarios of the registry domain on Arcane v3.2.1. Registries are manager
// wide and manager a pushes its whole set to every agent after each create,
// update and delete, so the scenarios use only the registries the suite
// starts inside the estate (platformStartRegistries, regStartLocked) with
// fake or estate-only credentials, describe every registry they store
// mcpe2e-registry-<run>-<surface>-<label> and delete it at the end.
// registry.sync replaces the whole set and runs only on manager b.

// regDesc is the description (and helper container name) of this run and
// surface's registry label.
func regDesc(t *T, label string) string {
	return fmt.Sprintf("mcpe2e-registry-%s-%s-%s", runID, t.Surface[:3], label)
}

// regUnknownID is a well-formed registry ID no registry has.
const regUnknownID = "00000000-0000-4000-8000-00000000e2e0"

// regNoSecret fails when a registry answer echoes a stored secret.
func regNoSecret(t *T, what string, reg map[string]any) {
	t.Helper()
	for _, k := range []string{"token", "awsSecretAccessKey"} {
		if _, has := reg[k]; has {
			t.Fatalf("%s carries %s: %v", what, k, reg)
		}
	}
}

// regCreate creates a registry (asserted), deletes it when the scenario
// ends and returns it, checking that no secret is echoed.
func regCreate(t *T, params map[string]any) map[string]any {
	t.Helper()
	created := t.Must("registry.create", params)
	id := Str(created, "id")
	if id == "" {
		t.Fatalf("registry.create(%v) returned no id: %v", params["description"], created)
	}
	platformCleanup(t, "registry.delete", map[string]any{"id": id})
	regNoSecret(t, "registry.create", created)
	return created
}

// regNames returns the name field of every item of a browse answer.
func regNames(data map[string]any) []string {
	var out []string
	for _, it := range Items(data) {
		out = append(out, Str(it, "name"))
	}
	return out
}

// regWantFail runs a call that must fail and checks the error names want.
func regWantFail(t *T, id string, params map[string]any, confirm bool, want ...string) {
	t.Helper()
	msg := t.MustFail(id, params, confirm)
	for _, w := range want {
		if !strings.Contains(msg, w) {
			t.Fatalf("%s(%v) failed with %q, want it to contain %q", id, params, msg, w)
		}
	}
}

// regStartLocked starts a third registry:2 for the browse refusals: plain
// HTTP with the estate htpasswd user and deletes left disabled (the
// default), seeded with mcpe2e/locked:v1 copied from the plain registry.
func regStartLocked(t *testing.T, plain string) string {
	t.Helper()
	st := platformSetup(t, Local)
	ip := platformDindIP(st)
	script := `mkdir -p /auth && printf '%s\n' "$HTPASSWD" > /auth/htpasswd && exec registry serve /etc/docker/registry/config.yml`
	id := platformContainer(st, map[string]any{
		"name": "mcpe2e-registry-" + runID + "-locked", "image": platformRegistryImage + ":2",
		"entrypoint": []any{"sh", "-c", script},
		"env": []any{
			"HTPASSWD=" + platformRegistryHtpasswd, "REGISTRY_AUTH=htpasswd",
			"REGISTRY_AUTH_HTPASSWD_REALM=mcpe2e", "REGISTRY_AUTH_HTPASSWD_PATH=/auth/htpasswd",
		},
		"ports": map[string]any{"5000": ""},
	})
	addr := fmt.Sprintf("%s:%d", ip, platformPublicPort(st, id, 5000))
	auth := base64.StdEncoding.EncodeToString([]byte(platformRegistryUser + ":" + platformRegistryPass))
	platformRunToExit(st, "mcpe2e-registry-"+runID+"-locked-seed", map[string]any{
		"image":      platformCraneImage + ":debug",
		"entrypoint": []any{"/busybox/sh", "-c"},
		"cmd":        []any{`mkdir -p /tmp/dc && printf '%s' "$CFG" > /tmp/dc/config.json && DOCKER_CONFIG=/tmp/dc crane copy --insecure "$SRC" "$DST"`},
		"env": []any{
			fmt.Sprintf(`CFG={"auths":{%q:{"auth":%q}}}`, addr, auth),
			"SRC=" + plain + "/mcpe2e/base:1.37", "DST=" + addr + "/mcpe2e/locked:v1",
		},
	})
	return addr
}

// TestRegistryV3_Registries drives every manager a registry action except
// sync on each surface: create and its refusals, get, list, partial
// updates with and without a secret, browsing (catalog with and without a
// namespace, tags, tag delete and its refusals), pull usage after a real
// pull, the credential test through the daemon, and delete.
func TestRegistryV3_Registries(t *testing.T) {
	regs := platformStartRegistries(t)
	locked := regStartLocked(t, regs.Plain)
	EachSurface(t, func(t *T) {
		repo := "mcpe2e/" + t.Surface[:3] + "-app"
		outside := "outside/" + t.Surface[:3] + "-app"
		// Pushed before the first browse of any registry of this surface:
		// Arcane caches catalog and tag names for 30 seconds.
		platformRunToExit(t, regDesc(t, "crane"), map[string]any{
			"image":      platformCraneImage + ":debug",
			"entrypoint": []any{"/busybox/sh", "-c"},
			"cmd": []any{fmt.Sprintf("crane copy --insecure %[1]s/mcpe2e/base:1.37 %[1]s/%[2]s:v1 && crane tag --insecure %[1]s/%[2]s:v1 v2 && "+
				"crane copy --insecure %[1]s/mcpe2e/base:1.37 %[1]s/%[3]s:v1", regs.Plain, repo, outside)},
		})
		regPlain(t, regs.Plain, repo, outside)
		regPullUsage(t, regs.Plain)
		regLogin(t, regs)
		regLocked(t, locked)
	})
}

// regPlain is the CRUD and browse flow on the anonymous plain registry.
func regPlain(t *T, plain, repo, outside string) {
	t.Helper()
	id := regPlainCreate(t, plain, repo, outside)
	regPlainUpdate(t, id, plain, repo, outside)
	regPlainTags(t, id, repo)

	regWantFail(t, "registry.delete", map[string]any{"id": id}, false, "No action reads the secret back")
	t.MustConfirm("registry.delete", map[string]any{"id": id})
	regWantFail(t, "registry.get", map[string]any{"id": id}, false, "not found")
	regWantFail(t, "registry.delete", map[string]any{"id": id}, true, "not found")
}

// regPlainCreate checks the create refusals, creates the plain registry
// with a partial body, reads it back with get, list and the catalog, and
// returns its id.
func regPlainCreate(t *T, plain, repo, outside string) string {
	t.Helper()
	desc := regDesc(t, "plain")

	// Refusals before anything is stored.
	regWantFail(t, "registry.create", map[string]any{"url": plain, "username": platformRegistryUser, "description": desc}, false, "token is required")
	regWantFail(t, "registry.create", map[string]any{"url": plain, "registryType": "ecr", "awsRegion": "eu-west-1", "description": desc},
		false, "ECR registry URL must be an AWS private ECR endpoint")

	// A partial body: enabled left out is true, registryType generic.
	created := regCreate(t, map[string]any{
		"url": plain, "username": platformRegistryUser, "token": "unused", "description": desc,
		"insecure": true, "repositoryNames": []any{repo},
	})
	id := Str(created, "id")
	if Str(created, "url") != plain || Str(created, "enabled") != "true" || Str(created, "registryType") != "generic" ||
		!strings.Contains(Str(created, "repositoryNames"), repo) {
		t.Fatalf("registry.create = %v", created)
	}

	got := t.Must("registry.get", map[string]any{"id": id})
	regNoSecret(t, "registry.get", got)
	if Str(got, "description") != desc || Str(got, "insecure") != "true" || Str(got, "username") != platformRegistryUser ||
		Str(got, "host") != plain || Str(got, "namespace") != "" {
		t.Fatalf("registry.get = %v", got)
	}
	regWantFail(t, "registry.get", map[string]any{"id": regUnknownID}, false, "not found")

	items := Items(t.Must("registry.list", map[string]any{"search": desc, "limit": 100}))
	if len(items) != 1 || Str(items[0], "id") != id || Str(items[0], "host") != plain {
		t.Fatalf("registry.list search %s = %v, want only %s", desc, items, id)
	}
	regNoSecret(t, "registry.list item", items[0])

	all := regNames(t.Must("registry.repositories", map[string]any{"id": id, "limit": 100}))
	if !slices.Contains(all, repo) || !slices.Contains(all, outside) {
		t.Fatalf("registry.repositories without a namespace = %v, want %s and %s", all, repo, outside)
	}
	return id
}

// regPlainUpdate checks a partial update without a secret (no confirm),
// the update refusals, and browsing the new namespace while disabled.
func regPlainUpdate(t *T, id, plain, repo, outside string) {
	t.Helper()
	// Without a secret the update needs no confirm. A namespace path on
	// the same host needs no token, and [] clears repositoryNames.
	newDesc := regDesc(t, "plain-ns")
	upd := t.Must("registry.update", map[string]any{
		"id": id, "url": plain + "/mcpe2e", "description": newDesc, "enabled": false, "repositoryNames": []any{},
	})
	if Str(upd, "description") != newDesc || Str(upd, "enabled") != "false" || Str(upd, "namespace") != "mcpe2e" {
		t.Fatalf("registry.update = %v", upd)
	}
	got := t.Must("registry.get", map[string]any{"id": id})
	if Str(got, "description") != newDesc || Str(got, "enabled") != "false" || Str(got, "insecure") != "true" ||
		Str(got, "username") != platformRegistryUser || len(regList(got["repositoryNames"])) != 0 {
		t.Fatalf("registry.get after the partial update = %v", got)
	}
	regWantFail(t, "registry.update", map[string]any{"id": id, "token": "another"}, false,
		"destructive when", "replaces the stored one, which no action can read back")
	regWantFail(t, "registry.update", map[string]any{"id": id, "registryType": "ecr"}, false, "registry type cannot be changed")

	// Browsing works while disabled and keeps to the namespace.
	scoped := regNames(t.Must("registry.repositories", map[string]any{"id": id, "limit": 100}))
	if !slices.Contains(scoped, repo) || slices.Contains(scoped, outside) {
		t.Fatalf("registry.repositories under mcpe2e = %v, want %s and not %s", scoped, repo, outside)
	}
	regWantFail(t, "registry.tags", map[string]any{"id": id, "repository": outside}, false, "outside the registry namespace")
}

// regPlainTags checks the two tags of repo share one manifest and that a
// confirmed tag delete removes both.
func regPlainTags(t *T, id, repo string) {
	t.Helper()
	tags := Items(t.Must("registry.tags", map[string]any{"id": id, "repository": repo}))
	v1, v2 := FindItem(tags, "name", "v1"), FindItem(tags, "name", "v2")
	if len(tags) != 2 || v1 == nil || v2 == nil {
		t.Fatalf("registry.tags(%s) = %v, want v1 and v2", repo, tags)
	}
	digest := Str(v1, "digest")
	if !strings.HasPrefix(digest, "sha256:") || Str(v2, "digest") != digest || platformNum(v1, "size") <= 0 ||
		len(regList(v1["platforms"])) == 0 {
		t.Fatalf("registry.tags(%s): v1 %v and v2 %v should share a digest and carry size and platforms", repo, v1, v2)
	}

	tagDel := map[string]any{"id": id, "repository": repo, "tag": "v1"}
	regWantFail(t, "registry.tag_delete", tagDel, false, "every tag on the same digest goes with it")
	if del := t.MustConfirm("registry.tag_delete", tagDel); Str(del, "digest") != digest {
		t.Fatalf("registry.tag_delete = %v, want digest %s", del, digest)
	}
	// The manifest is gone, and with it v2 (same digest), at once.
	if after := Items(t.Must("registry.tags", map[string]any{"id": id, "repository": repo})); len(after) != 0 {
		t.Fatalf("registry.tags after registry.tag_delete = %v", after)
	}
	regWantFail(t, "registry.tag_delete", tagDel, true, "resolve tag digest")
}

// regList returns v as a slice (nil when it is not one).
func regList(v any) []any {
	l, _ := v.([]any)
	return l
}

// regPullUsage pulls through manager a's daemon from the plain registry at
// its loopback address (Docker pulls over plain HTTP only from
// 127.0.0.0/8) and checks the pull count of a registry stored for that
// host grows.
func regPullUsage(t *T, plain string) {
	t.Helper()
	host := "127.0.0.1:" + plain[strings.LastIndex(plain, ":")+1:]
	reg := regCreate(t, map[string]any{
		"url": host, "username": platformRegistryUser, "token": "unused", "insecure": true, "description": regDesc(t, "loopback"),
	})
	id := Str(reg, "id")
	entry := func() map[string]any {
		usage := t.Must("registry.pull_usage", nil)
		e := FindItem(platformList(usage, "registries"), "registryId", id)
		if e == nil {
			t.Fatalf("registry.pull_usage has no entry for %s: %v", id, usage)
		}
		if Str(e, "provider") != "generic" || Str(e, "registry") != host || Str(e, "displayName") != host ||
			Str(e, "authMethod") != "unknown" || Str(e, "limit") != "" {
			t.Fatalf("registry.pull_usage entry = %v", e)
		}
		return e
	}
	before := platformNum(entry(), "observedPulls")
	ref := host + "/mcpe2e/base"
	t.Cleanup("image.delete", map[string]any{"imageId": ref + ":1.37"})
	if pulled := t.Must("image.pull", map[string]any{"imageName": ref, "tag": "1.37"}); Str(pulled, "status") != "completed" {
		t.Fatalf("image.pull %s:1.37 = %v", ref, pulled)
	}
	if after := platformNum(entry(), "observedPulls"); after < before+1 {
		t.Fatalf("registry.pull_usage observedPulls for %s went from %v to %v after a pull", host, before, after)
	}
}

// regLogin checks registry.test against the TLS registry, which the
// daemon trusts: the right password, a wrong one set by a partial update,
// the token required when the host changes, and an unknown id.
func regLogin(t *T, regs platformRegistries) {
	t.Helper()
	reg := regCreate(t, map[string]any{
		"url": regs.TLS, "username": platformRegistryUser, "token": platformRegistryPass, "description": regDesc(t, "tls"),
	})
	id := Str(reg, "id")
	if Str(reg, "insecure") != "false" {
		t.Fatalf("registry.create without insecure = %v", reg)
	}
	if ok := t.Must("registry.test", map[string]any{"id": id}); Str(ok, "message") != "Authentication succeeded" {
		t.Fatalf("registry.test with the right password = %v", ok)
	}
	regWantFail(t, "registry.update", map[string]any{"id": id, "url": regs.Plain}, false, "Changing registry URL requires re-entering the token")
	t.MustConfirm("registry.update", map[string]any{"id": id, "token": "wrong-password"})
	if got := t.Must("registry.get", map[string]any{"id": id}); Str(got, "url") != regs.TLS || Str(got, "username") != platformRegistryUser {
		t.Fatalf("registry.get after a token-only update = %v", got)
	}
	regWantFail(t, "registry.test", map[string]any{"id": id}, false, "Registry test failed", "login failed")
	regWantFail(t, "registry.test", map[string]any{"id": regUnknownID}, false, "not found")
}

// regLocked browses the htpasswd registry: a wrong token is denied, the
// right one set by a confirmed update lists the seeded repository, and a
// tag delete is refused because the registry does not allow deletes.
func regLocked(t *T, locked string) {
	t.Helper()
	reg := regCreate(t, map[string]any{
		"url": locked, "username": platformRegistryUser, "token": "wrong-password", "insecure": true, "description": regDesc(t, "locked"),
	})
	id := Str(reg, "id")
	regWantFail(t, "registry.repositories", map[string]any{"id": id}, false, "denied access with the configured credentials")
	t.MustConfirm("registry.update", map[string]any{"id": id, "token": platformRegistryPass})
	if names := regNames(t.Must("registry.repositories", map[string]any{"id": id, "limit": 100})); !slices.Contains(names, "mcpe2e/locked") {
		t.Fatalf("registry.repositories with the right token = %v", names)
	}
	regWantFail(t, "registry.tag_delete", map[string]any{"id": id, "repository": "mcpe2e/locked", "tag": "v1"}, true,
		"does not allow this operation")
	if tags := Items(t.Must("registry.tags", map[string]any{"id": id, "repository": "mcpe2e/locked"})); FindItem(tags, "name", "v1") == nil {
		t.Fatalf("registry.tags after a refused tag delete = %v", tags)
	}
}

// TestRegistryV3_ToolsVersions reads the published versions of Arcane's
// tools image (registry.tools_versions, Arcane v3.4.1) from both registries,
// through the manager and through an agent. It also checks the pair it is
// for: toolsImageVersion refuses a value that is no version, and the refused
// call stores nothing.
func TestRegistryV3_ToolsVersions(t *testing.T) {
	EachSurface(t, func(t *T) {
		agent := estate.Managers["a"].Environments["agent"]
		for _, p := range []map[string]any{
			nil,
			{"environmentId": agent, "registry": "ghcr.io"},
			{"registry": "docker.io"},
		} {
			got := t.Must("registry.tools_versions", p)
			raw, _ := got["versions"].([]any)
			latest := Str(got, "latest")
			if len(raw) == 0 || latest == "" || !slices.Contains(raw, any(latest)) {
				t.Fatalf("registry.tools_versions %v = %s, want versions and the one latest stands for", p, coreJSON(got))
			}
			for i, v := range raw {
				if !regToolsVersion.MatchString(fmt.Sprint(v)) {
					t.Fatalf("registry.tools_versions %v lists %v, which is no release version: %s", p, v, coreJSON(got))
				}
				if i > 0 && regVersionKey(raw[i-1]) <= regVersionKey(v) {
					t.Fatalf("registry.tools_versions %v is not newest first: %s", p, coreJSON(got))
				}
			}
		}
		regWantFail(t, "registry.tools_versions", map[string]any{"registry": "quay.io"}, false, "ghcr.io", "docker.io")

		before, _, ok := findSetting(t, "toolsImageVersion")
		if !ok {
			t.Fatalf("no setting toolsImageVersion")
		}
		regWantFail(t, "settings.environment_update", settingUpdate("toolsImageVersion", "newest"), false, "must be latest or a release version")
		if after, _, _ := findSetting(t, "toolsImageVersion"); after != before {
			t.Fatalf("a refused toolsImageVersion changed it from %q to %q", before, after)
		}
	})
}

// regToolsVersion matches the versions registry.tools_versions lists:
// complete, without a leading v, a pre-release or build metadata.
var regToolsVersion = regexp.MustCompile(`^\d+\.\d+\.\d+$`)

// regVersionKey is a version's sort key: its numbers padded to one width.
func regVersionKey(v any) string {
	var b strings.Builder
	for part := range strings.SplitSeq(fmt.Sprint(v), ".") {
		fmt.Fprintf(&b, "%08s", part)
	}
	return b.String()
}

// TestRegistryV3_Sync pushes registry sets into manager b the way a
// manager syncs its agents. Sync replaces the whole set (unlisted
// registries are deleted), so it refuses to run if b holds registries of
// anyone else.
func TestRegistryV3_Sync(t *testing.T) {
	EachSurfaceWith(t, Options{Env: BLocal}, func(t *T) {
		for _, it := range Items(t.Must("registry.list", map[string]any{"limit": -1})) {
			if !strings.HasPrefix(Str(it, "description"), "mcpe2e-") {
				t.Fatalf("manager b holds a registry this suite did not create (%v); registry.sync would delete it", it)
			}
		}
		item := func(label, user, token string) map[string]any {
			return map[string]any{
				"id": platformUUID(regDesc(t, "sync-"+label[:1])), "url": "registry.mcpe2e.invalid/" + label,
				"username": user, "token": token, "description": regDesc(t, "sync-"+label),
				"insecure": false, "enabled": true, "registryType": "generic", "repositoryNames": []any{},
				"createdAt": "2026-01-01T00:00:00Z", "updatedAt": "2026-01-01T00:00:00Z",
			}
		}
		// a has no credentials (only sync can store that), b has fake ones.
		a, b := item("a", "", ""), item("b", "u", "fake-token")
		idA, idB := Str(a, "id"), Str(b, "id")
		platformCleanup(t, "registry.delete", map[string]any{"id": idA})
		platformCleanup(t, "registry.delete", map[string]any{"id": idB})

		regWantFail(t, "registry.sync", map[string]any{"registries": []any{a, b}}, false,
			"Every registry of this instance missing from the list is deleted")
		t.MustConfirm("registry.sync", map[string]any{"registries": []any{a, b}})
		got := t.Must("registry.get", map[string]any{"id": idA})
		regNoSecret(t, "registry.get", got)
		if Str(got, "description") != Str(a, "description") || Str(got, "host") != "registry.mcpe2e.invalid" ||
			Str(got, "namespace") != "a" || Str(got, "username") != "" {
			t.Fatalf("registry a after sync = %v", got)
		}
		if gotB := t.Must("registry.get", map[string]any{"id": idB}); Str(gotB, "username") != "u" {
			t.Fatalf("registry b after sync = %v", gotB)
		}
		if ok := t.Must("registry.test", map[string]any{"id": idA}); Str(ok, "message") != "Registry saved (no credentials to test)" {
			t.Fatalf("registry.test without credentials = %v", ok)
		}

		// A second set: a changed, b left out (deleted).
		a2 := item("a2", "", "") // same id as a (from the label's first letter)
		a2["updatedAt"] = "2026-01-02T00:00:00Z"
		t.MustConfirm("registry.sync", map[string]any{"registries": []any{a2}})
		if got = t.Must("registry.get", map[string]any{"id": idA}); Str(got, "description") != Str(a2, "description") || Str(got, "namespace") != "a2" {
			t.Fatalf("registry a after the second sync = %v", got)
		}
		regWantFail(t, "registry.get", map[string]any{"id": idB}, false, "not found")

		t.MustConfirm("registry.sync", map[string]any{"registries": []any{}})
		if left := Items(t.Must("registry.list", map[string]any{"search": regDesc(t, "sync"), "limit": -1})); len(left) != 0 {
			t.Fatalf("registries left after an empty sync: %v", left)
		}
	})
}
