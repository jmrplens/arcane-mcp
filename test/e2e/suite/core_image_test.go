// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"strings"
	"testing"
)

// TestCore_ImageInspectAndTag covers the image read actions (list, get,
// history, attestations, counts, search), tagging and untagging.
func TestCore_ImageInspectAndTag(t *testing.T) {
	EachSurface(t, func(t *T) {
		pullTestImage(t)
		list := t.Must("image.list", map[string]any{"search": "busybox", "limit": 100})
		item := FindItem(Items(list), "repoTags", testImage)
		if item == nil {
			t.Fatalf("image.list does not show %s: %s", testImage, coreJSON(list))
		}
		imgID := Str(item, "id")
		got := t.Must("image.get", map[string]any{"imageId": imgID})
		if Str(got, "id") != imgID || !strings.Contains(coreRaw(got), testImage) {
			t.Fatalf("image.get %s = %s", imgID, coreJSON(got))
		}
		hist := Items(t.Must("image.history", map[string]any{"name": testImage}))
		if len(hist) == 0 || !strings.Contains(coreRaw(hist), "BusyBox") {
			t.Fatalf("image.history = %s", coreJSON(hist))
		}
		att := t.Must("image.attestations", map[string]any{"name": testImage, "platform": "linux/amd64"})
		if Str(att, "subjectDigest") == "" || !strings.Contains(coreRaw(att["attestations"]), "linux/amd64") {
			t.Fatalf("image.attestations = %s", coreJSON(att))
		}
		counts := t.Must("image.counts", nil)
		if coreNum(counts, "totalImages") < 1 || coreNum(counts, "totalImageSize") <= 0 {
			t.Fatalf("image.counts = %v", counts)
		}
		found := t.Must("image.search", map[string]any{"term": "busybox"})
		if FindItem(Items(found), "name", "busybox") == nil {
			t.Fatalf("image.search busybox = %s", coreJSON(found))
		}

		// Tag, then remove only the new tag.
		repo := t.Name("tagged")
		t.Cleanup("image.delete", map[string]any{"imageId": repo + ":v1"})
		t.Must("image.tag", map[string]any{"name": testImage, "repository": repo, "tag": "v1"})
		tagged := t.Must("image.get", map[string]any{"imageId": repo + ":v1"})
		if Str(tagged, "id") != imgID {
			t.Fatalf("tag %s:v1 points at %q, want %q", repo, Str(tagged, "id"), imgID)
		}
		t.MustConfirm("image.delete", map[string]any{"imageId": repo + ":v1"})
		t.MustFail("image.get", map[string]any{"imageId": repo + ":v1"}, false)
		if Str(t.Must("image.get", map[string]any{"imageId": testImage}), "id") != imgID {
			t.Fatalf("deleting the extra tag removed %s", testImage)
		}
	})
}

// TestCore_ImageUpdates checks registry update detection for the test
// image by reference, by ID, in batch, from the persisted records and for
// the whole environment.
func TestCore_ImageUpdates(t *testing.T) {
	EachSurface(t, func(t *T) {
		pullTestImage(t)
		digest := func(d map[string]any, what string) string {
			t.Helper()
			cur := Str(d, "currentDigest")
			if !strings.HasPrefix(cur, "sha256:") || Str(d, "authRegistry") != "docker.io" {
				t.Fatalf("%s = %s", what, coreJSON(d))
			}
			return cur
		}
		want := digest(t.Must("image_update.check_ref", map[string]any{"imageRef": testImage}), "image_update.check_ref")
		if got := digest(t.Must("image_update.check_by_id", map[string]any{"imageId": testImage}), "image_update.check_by_id"); got != want {
			t.Fatalf("check_by_id digest %s, check_ref %s", got, want)
		}
		if got := digest(t.Must("image_update.check_by_id_refresh", map[string]any{"imageId": testImage}), "image_update.check_by_id_refresh"); got != want {
			t.Fatalf("check_by_id_refresh digest %s, check_ref %s", got, want)
		}
		batch := t.Must("image_update.check_images", map[string]any{"action": "batch", "imageRefs": []any{testImage}})
		b, _ := batch[testImage].(map[string]any)
		if digest(b, "image_update.check_images["+testImage+"]") != want {
			t.Fatalf("check_images batch = %s", coreJSON(batch))
		}
		// Seen on v3.2.0: a stored record without authRegistry after a
		// reused digest (getarcaneapp/arcane#4972). Compare the digest only.
		info := t.Must("image_update.info_by_refs", map[string]any{"imageRefs": testImage})
		in, _ := info[testImage].(map[string]any)
		if Str(in, "currentDigest") != want {
			t.Fatalf("info_by_refs = %s", coreJSON(info))
		}
		all := t.Must("image_update.check_images", map[string]any{"action": "all"})
		if _, ok := all[testImage]; !ok {
			t.Fatalf("image_update.check_images all does not include %s: %s", testImage, coreJSON(all))
		}
		sum := t.Must("image_update.summary", nil)
		if coreNum(sum, "totalImages") < 1 {
			t.Fatalf("image_update.summary = %v", sum)
		}
	})
}

// TestCore_SystemAndPorts covers the environment-level reads of the
// system and port domains that basics_test.go does not.
func TestCore_SystemAndPorts(t *testing.T) {
	EachSurface(t, func(t *T) {
		conv := t.Must("system.convert_docker_run", map[string]any{
			"dockerRunCommand": "docker run -d --name web -p 8080:80 -e GREETING=hi -v data:/data nginx:1.27",
		})
		compose := Str(conv, "dockerCompose")
		for _, want := range []string{"nginx:1.27", "8080:80", "GREETING=hi", "data:/data"} {
			if !strings.Contains(compose, want) {
				t.Fatalf("system.convert_docker_run compose lacks %q: %s", want, compose)
			}
		}
		if Str(conv, "serviceName") != "web" {
			t.Fatalf("system.convert_docker_run serviceName = %q", Str(conv, "serviceName"))
		}

		// Arcane does not run inside the daemon it manages, so the check
		// reports it cannot upgrade, but the action answers (a private
		// manager on the daemon can turn the answer positive: see
		// TestSystemV3_Reads).
		up := t.Must("system.upgrade_check", nil)
		if _, ok := up["canUpgrade"]; !ok {
			t.Fatalf("system.upgrade_check = %v", up)
		}

		info := t.Must("system.docker_info", nil)
		if Str(info, "ServerVersion") == "" && Str(info, "serverVersion") == "" {
			t.Fatalf("system.docker_info has no server version: %s", coreJSON(info))
		}
		stats := t.Must("system.stats", map[string]any{"samples": 2, "intervalSeconds": 1, "seconds": 20})
		if coreNum(stats, "count") != 2 {
			t.Fatalf("system.stats with samples=2 = %s", coreJSON(stats))
		}

		// The current upgrade job exists only once one ran (system.upgrade_job_start
		// never runs on the estate's managers); before that Arcane answers 404.
		if msg := t.MustFail("system.upgrade_job_get", nil, false); statusOf(msg) != 404 || !strings.Contains(msg, "no upgrade job found") {
			t.Fatalf("system.upgrade_job_get on an estate manager = %s", msg)
		}

		ports := t.Must("port.list", map[string]any{"limit": 5})
		if _, ok := ports["pagination"]; !ok {
			t.Fatalf("port.list has no pagination: %s", coreJSON(ports))
		}
	})
}
