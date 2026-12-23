// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// imageUpdateGitHubSource is the source label of the image the scenario
// pushes: release_notes reads it from the local image and asks GitHub for
// the release named by imageUpdateVersion.
const (
	imageUpdateGitHubSource = "https://github.com/getarcaneapp/arcane"
	imageUpdateVersion      = "v3.2.0"
)

// imageUpdateFixture is one surface's image in the scenario's TLS registry.
type imageUpdateFixture struct {
	regs        platformRegistries
	repo        string // registry/repository
	ref, ref2   string // :v1 (pulled) and :v2 (pushed later, never pulled)
	imgID       string // local ID of ref
	firstDigest string // digest of the first push, the one pulled
	newDigest   string // digest of the second push under the same tag
	alias       string // repository of the local tags the registry lacks
}

// imageUpdateCred is one credentials entry of image_update.check_images and
// image.pull for the scenario's TLS registry.
func imageUpdateCred(addr, token string) map[string]any {
	return map[string]any{"url": addr, "username": platformRegistryUser, "token": token, "enabled": true}
}

// imageUpdatePush pushes a copy of the seeded busybox to ref through crane,
// relabelled (source, version and a revision unique to the push) so that
// every push has a digest of its own, and tags it extra when extra is set.
func imageUpdatePush(t *T, regs platformRegistries, label, ref, revision, extra string) {
	t.Helper()
	script := fmt.Sprintf("crane auth login %[1]s -u %[2]s -p %[3]s && "+
		"crane mutate --insecure --platform linux/amd64 --label org.opencontainers.image.source=%[4]s "+
		"--label org.opencontainers.image.version=%[5]s --label mcpe2e.revision=%[6]s %[7]s/mcpe2e/base:1.37 -t %[8]s",
		regs.TLS, platformRegistryUser, platformRegistryPass, imageUpdateGitHubSource, imageUpdateVersion, revision, regs.Plain, ref)
	if extra != "" {
		script += fmt.Sprintf(" && crane tag --insecure %s %s", ref, extra)
	}
	platformRunToExit(t, t.Name(label), map[string]any{
		"image":      platformCraneImage + ":debug",
		"entrypoint": []any{"/busybox/sh", "-c"},
		"cmd":        []any{script},
	})
}

// imageUpdateResult reads one reference's entry of a check_images answer.
func imageUpdateResult(t *T, batch map[string]any, ref string) map[string]any {
	t.Helper()
	got, ok := batch[ref].(map[string]any)
	if !ok {
		t.Fatalf("image_update.check_images has no entry for %s: %s", ref, coreJSON(batch))
	}
	return got
}

// TestImageUpdate_V3 drives the image_update domain of Arcane v3.2.1
// against a private registry inside the estate (the TLS registry of the
// registry scenario, with htpasswd auth): a check with per-call credentials
// (accepted and rejected), a real update found after a new push under the
// same tag (by reference, by image ID, stored and summed up), a reference
// resolved remotely but not pulled, a digest-pinned reference, release
// notes from the image's source label, Arcane's refusals, and since Arcane
// v3.4.1 a check by ID of an image with several tags.
func TestImageUpdate_V3(t *testing.T) {
	regs := platformStartRegistries(t)
	EachSurface(t, func(t *T) {
		pullTestImage(t)
		fx := imageUpdatePulled(t, regs)
		imageUpdateCredentials(t, fx)
		imageUpdateReleaseNotes(t, fx)
		imageUpdateNewPush(t, fx)
		imageUpdateStored(t, fx)
		imageUpdateRemote(t, fx)
		imageUpdateRefusals(t, fx)
		imageUpdateAliases(t, fx)
		imageUpdateAliasesOnly(t, fx)
	})
}

// imageUpdatePulled pushes the surface's first image and pulls it with
// per-call credentials.
func imageUpdatePulled(t *T, regs platformRegistries) *imageUpdateFixture {
	t.Helper()
	repo := regs.TLS + "/mcpe2e/image_update-" + t.Surface[:3]
	fx := &imageUpdateFixture{regs: regs, repo: repo, ref: repo + ":v1", ref2: repo + ":v2"}
	imageUpdatePush(t, regs, "image_update-push1", fx.ref, t.Name("rev1"), "")
	pulled := t.Must("image.pull", map[string]any{
		"imageName": repo, "tag": "v1", "credentials": []any{imageUpdateCred(regs.TLS, platformRegistryPass)},
	})
	if Str(pulled, "status") != "completed" {
		t.Fatalf("image.pull %s = %s", fx.ref, coreJSON(pulled))
	}
	t.Cleanup("image.delete", map[string]any{"imageId": fx.ref, "force": true})
	if fx.imgID = Str(t.Must("image.get", map[string]any{"imageId": fx.ref}), "id"); fx.imgID == "" {
		t.Fatalf("image.get %s returned no id", fx.ref)
	}
	return fx
}

// imageUpdateCredentials checks the pulled image with per-call logins: the
// right one is used and finds the image current, a wrong one is reported in
// the reference's error while the call succeeds.
func imageUpdateCredentials(t *T, fx *imageUpdateFixture) {
	t.Helper()
	ok := imageUpdateResult(t, t.Must("image_update.check_images", map[string]any{
		"action": "batch", "imageRefs": []any{fx.ref}, "credentials": []any{imageUpdateCred(fx.regs.TLS, platformRegistryPass)},
	}), fx.ref)
	fx.firstDigest = Str(ok, "latestDigest")
	if Str(ok, "error") != "" || Str(ok, "hasUpdate") != "false" || !strings.HasPrefix(fx.firstDigest, "sha256:") ||
		Str(ok, "currentDigest") != fx.firstDigest || Str(ok, "usedCredential") != "true" || Str(ok, "authUsername") != platformRegistryUser {
		t.Fatalf("check_images with the right login = %s", coreJSON(ok))
	}
	bad := imageUpdateResult(t, t.Must("image_update.check_images", map[string]any{
		"action": "batch", "imageRefs": []any{fx.ref}, "credentials": []any{imageUpdateCred(fx.regs.TLS, "wrong-password")},
	}), fx.ref)
	if Str(bad, "error") == "" || Str(bad, "hasUpdate") == "true" {
		t.Fatalf("check_images with a wrong login = %s", coreJSON(bad))
	}
}

// imageUpdateReleaseNotes reads release notes from the local image's
// labels (a GitHub source) and of an image without source labels.
func imageUpdateReleaseNotes(t *T, fx *imageUpdateFixture) {
	t.Helper()
	notes := t.Must("image_update.release_notes", map[string]any{"imageRef": fx.ref})
	status := Str(notes, "status")
	t.Logf("image_update.release_notes %s: status %s", fx.ref, status)
	if Str(notes, "sourceUrl") != imageUpdateGitHubSource || Str(notes, "version") != imageUpdateVersion || Str(notes, "imageRef") != fx.ref {
		t.Fatalf("image_update.release_notes %s = %s", fx.ref, coreJSON(notes))
	}
	switch status {
	case "found":
		if !strings.Contains(Str(notes, "releaseUrl"), "/releases/tag/") || Str(notes, "notes") == "" {
			t.Fatalf("release notes found without a release: %s", coreJSON(notes))
		}
	case "unavailable", "not_found":
		// GitHub unreachable or rate-limited from the estate: Arcane still
		// names the source and its releases page.
		if Str(notes, "releaseUrl") != imageUpdateGitHubSource+"/releases" {
			t.Fatalf("release notes %s without the releases page: %s", status, coreJSON(notes))
		}
	default:
		t.Fatalf("image_update.release_notes status = %s", coreJSON(notes))
	}
	// An image without a source label: no_source when the GitHub search
	// finds no repository named after it, since Arcane v3.3.1 (#5329)
	// not_found with the releases page of the repository it found, and
	// unavailable when the search fails (rate limit from the estate).
	bb := t.Must("image_update.release_notes", map[string]any{"imageRef": testImage, "version": "1.37"})
	switch st := Str(bb, "status"); {
	case Str(bb, "version") != "1.37":
		t.Fatalf("image_update.release_notes %s = %s", testImage, coreJSON(bb))
	case st == "not_found" && !strings.HasSuffix(Str(bb, "releaseUrl"), "/releases"):
		t.Fatalf("image_update.release_notes %s not_found without a releases page: %s", testImage, coreJSON(bb))
	case st != "no_source" && st != "not_found" && st != "unavailable":
		t.Fatalf("image_update.release_notes %s = %s", testImage, coreJSON(bb))
	}
}

// imageUpdateNewPush pushes a new image under the same tag (and a v2 tag
// never pulled), saves a login for the actions that take no credentials,
// and checks that check_ref finds the update with it.
func imageUpdateNewPush(t *T, fx *imageUpdateFixture) {
	t.Helper()
	imageUpdatePush(t, fx.regs, "image_update-push2", fx.ref, t.Name("rev2"), "v2")
	login := t.Must("registry.create", platformRegistryParams(fx.regs.TLS, platformRegistryPass, t.Name("image_update-login"), false))
	platformCleanup(t, "registry.delete", map[string]any{"id": Str(login, "id")})

	var upd map[string]any
	t.Eventually(60*time.Second, "check_ref to use the saved login", func() bool {
		res := t.Attempt("image_update.check_ref", map[string]any{"imageRef": fx.ref}, false)
		if res.IsError {
			t.Logf("check_ref %s: %s", fx.ref, res.Text)
			return false
		}
		upd = res.Data
		return true
	})
	first, second := fx.firstDigest, Str(upd, "latestDigest")
	if Str(upd, "hasUpdate") != "true" || Str(upd, "updateType") != "digest" || Str(upd, "currentDigest") != first ||
		!strings.HasPrefix(second, "sha256:") || second == first || Str(upd, "usedCredential") != "true" {
		t.Fatalf("image_update.check_ref after a new push = %s (first digest %s)", coreJSON(upd), first)
	}
	fx.newDigest = second
}

// imageUpdateStored checks the update by image ID, in the stored results
// and in the summary.
func imageUpdateStored(t *T, fx *imageUpdateFixture) {
	t.Helper()
	first, second := fx.firstDigest, fx.newDigest
	byID := map[string]map[string]any{
		"image_update.check_by_id":         t.Must("image_update.check_by_id", map[string]any{"imageId": fx.imgID}),
		"image_update.check_by_id_refresh": t.Must("image_update.check_by_id_refresh", map[string]any{"imageId": fx.imgID}),
	}
	for id, got := range byID {
		if Str(got, "hasUpdate") != "true" || Str(got, "latestDigest") != second || Str(got, "currentDigest") != first {
			t.Fatalf("%s %s = %s", id, fx.imgID, coreJSON(got))
		}
	}
	// The list is trimmed and de-duplicated. Only this scenario's own
	// reference is looked up: a stored record of any other image can be
	// removed at any time on the shared estate (every image.delete runs
	// Arcane's CleanupOrphanedRecords, image/service.go:433-436 at v3.2.1).
	info := t.Must("image_update.info_by_refs", map[string]any{"imageRefs": " " + fx.ref + ", " + fx.ref + " "})
	if in, _ := info[fx.ref].(map[string]any); len(info) != 1 || Str(in, "hasUpdate") != "true" || Str(in, "latestDigest") != second {
		t.Fatalf("image_update.info_by_refs = %s", coreJSON(info))
	}
	if sum := t.Must("image_update.summary", nil); coreNum(sum, "imagesWithUpdates") < 1 || coreNum(sum, "totalImages") < 2 {
		t.Fatalf("image_update.summary with a pending update = %v", sum)
	}
}

// imageUpdateAliases gives the pulled image a second tag, which sorts first
// and which the registry lacks, and checks that image_update.check_by_id
// asks for both (Arcane v3.4.1, #5473): it answers with the update of the
// real tag, and the failed lookup of the other one is stored with it.
func imageUpdateAliases(t *T, fx *imageUpdateFixture) {
	t.Helper()
	fx.alias = fx.regs.TLS + "/mcpe2e/aaa-" + t.Surface[:3]
	t.Must("image.tag", map[string]any{"name": fx.ref, "repository": fx.alias, "tag": "one"})
	t.Cleanup("image.delete", map[string]any{"imageId": fx.alias + ":one", "force": true})
	for _, id := range []string{"image_update.check_by_id", "image_update.check_by_id_refresh"} {
		got := t.Must(id, map[string]any{"imageId": fx.imgID})
		if Str(got, "hasUpdate") != "true" || Str(got, "latestDigest") != fx.newDigest || Str(got, "error") != "" {
			t.Fatalf("%s of an image with two tags = %s, want the update of %s", id, coreJSON(got), fx.ref)
		}
	}
	info := t.Must("image_update.info_by_refs", map[string]any{"imageRefs": fx.ref + "," + fx.alias + ":one"})
	pushed, _ := info[fx.ref].(map[string]any)
	missing, _ := info[fx.alias+":one"].(map[string]any)
	if Str(pushed, "hasUpdate") != "true" || Str(missing, "error") == "" {
		t.Fatalf("image_update.info_by_refs after a check of both tags = %s", coreJSON(info))
	}
}

// imageUpdateAliasesOnly removes the real tag, which leaves the image with
// tags the registry lacks, and checks how a failed check by image ID ends:
// with two tags in the result's error, with one as a failed call. The tag
// that replaces the real one keeps its repository, because Docker drops the
// image's digest with the last tag of a repository, and Arcane takes an
// image without one for a local build and asks no registry.
func imageUpdateAliasesOnly(t *T, fx *imageUpdateFixture) {
	t.Helper()
	t.Must("image.tag", map[string]any{"name": fx.ref, "repository": fx.repo, "tag": "gone"})
	t.Cleanup("image.delete", map[string]any{"imageId": fx.repo + ":gone", "force": true})
	t.MustConfirm("image.delete", map[string]any{"imageId": fx.ref})
	got := t.Must("image_update.check_by_id", map[string]any{"imageId": fx.imgID})
	if Str(got, "error") == "" || Str(got, "hasUpdate") != "false" {
		t.Fatalf("image_update.check_by_id with two tags the registry lacks = %s, want the failure in error", coreJSON(got))
	}
	t.MustConfirm("image.delete", map[string]any{"imageId": fx.alias + ":one"})
	if msg := t.MustFail("image_update.check_by_id", map[string]any{"imageId": fx.imgID}, false); !strings.Contains(msg, "404") {
		t.Fatalf("image_update.check_by_id with one tag the registry lacks = %q, want a 404", msg)
	}
}

// imageUpdateRemote checks a reference resolved remotely but never pulled
// and a digest-pinned one.
func imageUpdateRemote(t *T, fx *imageUpdateFixture) {
	t.Helper()
	first, second := fx.firstDigest, fx.newDigest
	// Resolved remotely, never pulled: nothing to compare.
	np := t.Must("image_update.check_ref", map[string]any{"imageRef": fx.ref2})
	if Str(np, "updateType") != "not_pulled" || Str(np, "latestDigest") != second || Str(np, "hasUpdate") != "false" {
		t.Fatalf("image_update.check_ref %s (not pulled) = %s", fx.ref2, coreJSON(np))
	}
	// Digest-pinned: answered without the registry.
	pinned := t.Must("image_update.check_ref", map[string]any{"imageRef": fx.repo + "@" + first})
	if Str(pinned, "currentDigest") != first || Str(pinned, "latestDigest") != first || Str(pinned, "hasUpdate") != "false" {
		t.Fatalf("image_update.check_ref pinned = %s", coreJSON(pinned))
	}
}

// imageUpdateRefusals checks what Arcane refuses.
func imageUpdateRefusals(t *T, fx *imageUpdateFixture) {
	t.Helper()
	if msg := t.MustFail("image_update.check_images", map[string]any{"action": "batch", "imageRefs": []any{}}, false); !strings.Contains(msg, "imageRefs is required") {
		t.Fatalf("check_images batch without references = %q", msg)
	}
	if msg := t.MustFail("image_update.check_by_id", map[string]any{"imageId": "sha256:" + strings.Repeat("0", 64)}, false); !strings.Contains(msg, "404") {
		t.Fatalf("check_by_id of a missing image = %q", msg)
	}
	if msg := t.MustFail("image_update.check_ref", map[string]any{"imageRef": ""}, false); !strings.Contains(msg, "400") {
		t.Fatalf("check_ref without a reference = %q", msg)
	}
	if msg := t.MustFail("image_update.release_notes", map[string]any{"imageRef": fx.ref, "digest": "not-a-digest"}, false); !strings.Contains(msg, "400") {
		t.Fatalf("release_notes with a bad digest = %q", msg)
	}
}
