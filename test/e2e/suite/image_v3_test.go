// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/surfacecall"
	"github.com/jmrplens/arcane-mcp/v3/test/e2e/harness"
)

// This file holds the image scenarios of Arcane v3.2.1: the list filters,
// the inspection of an image through every environment kind (references
// with a slash included, upstream #4807), Docker Hub reads, builds and their
// history, export and upload, tagging, deleting, and pulls with per-call
// logins tried in order (#5080). image.patch runs in core_patch_test.go,
// image.prune only in zz_global_test.go. Resources are named
// mcpe2e-image-<run>-<surface>-<label>.

// imageName names a resource of this file's scenarios.
func imageName(t *T, label string) string {
	return fmt.Sprintf("mcpe2e-image-%s-%s-%s", runID, t.Surface[:3], label)
}

// imageBuildContext is a directory every Arcane manager and agent image
// has, small and holding one file (ca-certificates.crt): a build context
// without the build workspace. /tmp cannot serve: Arcane stages the build
// under it, and the context then holds its own staging directory, which
// fails with "file name too long".
const imageBuildContext = "/etc/ssl/certs"

// imageHub reports whether res, a call that reads Docker Hub, succeeded.
// A failure reaching Docker Hub (its anonymous rate limit, a name lookup:
// corePatchNetErr) is excused with a line on stderr, as pv3Pull excuses a
// pull; any other failure fails t.
func imageHub(t *T, id string, res *surfacecall.Result) bool {
	t.Helper()
	if !res.IsError {
		return true
	}
	if !corePatchNetErr.MatchString(res.Text) {
		t.Fatalf("%s: %s", id, res.Text)
	}
	fmt.Fprintf(os.Stderr, "e2e: %s: excused, %s could not reach Docker Hub: %s\n", t.T.Name(), id, res.Text)
	return false
}

// imageTestID is the ID of testImage, which the estate's daemon has (every
// scenario of the suite pulls it), pulled here only when it is missing.
func imageTestID(t *T) string {
	t.Helper()
	res := t.Call("image.get", map[string]any{"imageId": testImage}, false)
	if res.IsError {
		pullTestImage(t)
		res = t.MustResult("image.get", map[string]any{"imageId": testImage}, false)
	}
	id := Str(res.Data, "id")
	if !strings.HasPrefix(id, "sha256:") {
		t.Fatalf("image.get %s returned id %q", testImage, id)
	}
	return id
}

// TestImageV3_Reads lists, inspects and counts the estate's images: the
// list filters of v3.2.1 (hardened, label through TestImageV3_Build), the
// detail Arcane returns, the six counters, the layers, attestations and a
// Docker Hub search, a reference with a slash read through the agent and
// edge environments, and Arcane's refusals.
func TestImageV3_Reads(t *testing.T) {
	EachSurface(t, func(t *T) {
		imgID := imageTestID(t)
		imageReadList(t, imgID)
		imageReadDetail(t, imgID)
		imageReadRemote(t, imgID)
		imageReadHub(t)
		targets := t.Must("image.patch_targets", map[string]any{"limit": 100})
		if _, ok := targets["pagination"]; !ok || targets["items"] == nil {
			t.Fatalf("image.patch_targets = %s", coreJSON(targets))
		}
	})
}

// imageReadList checks the list: search, the hardened filter, and inUse.
func imageReadList(t *T, imgID string) {
	t.Helper()
	item := FindItem(Items(t.Must("image.list", map[string]any{"search": "busybox", "limit": 100})), "id", imgID)
	if item == nil || Str(item, "repo") != "busybox" || Str(item, "tag") != "1.37" || !strings.Contains(coreRaw(item["repoTags"]), testImage) {
		t.Fatalf("image.list search busybox lacks %s: %s", testImage, coreJSON(item))
	}
	// The estate has no Docker Hardened Image (no com.docker.dhi.name label).
	if hardened := Items(t.Must("image.list", map[string]any{"hardened": "true", "limit": 100})); FindItem(hardened, "id", imgID) != nil {
		t.Fatalf("image.list hardened=true lists %s: %s", testImage, coreJSON(hardened))
	}
	if FindItem(Items(t.Must("image.list", map[string]any{"hardened": "false", "search": "busybox", "limit": 100})), "id", imgID) == nil {
		t.Fatalf("image.list hardened=false lacks %s", testImage)
	}
	inUse := Str(item, "inUse")
	other := map[string]string{"true": "false", "false": "true"}[inUse]
	if FindItem(Items(t.Must("image.list", map[string]any{"inUse": other, "search": "busybox", "limit": 100})), "id", imgID) != nil {
		t.Fatalf("image.list inUse=%s lists %s, whose inUse is %s", other, testImage, inUse)
	}
}

// imageReadDetail checks image.get, image.counts and image.history.
func imageReadDetail(t *T, imgID string) {
	t.Helper()
	got := t.Must("image.get", map[string]any{"imageId": imgID})
	cfg, _ := got["config"].(map[string]any)
	if Str(got, "id") != imgID || !strings.Contains(coreRaw(got["repoTags"]), testImage) || cfg == nil || cfg["env"] == nil {
		t.Fatalf("image.get %s = %s", imgID, coreJSON(got))
	}
	// The usage says config has no entrypoint or labels (NewImageDetailSummary).
	for _, k := range []string{"entrypoint", "labels"} {
		if _, ok := cfg[k]; ok {
			t.Fatalf("image.get config now carries %s: update the usage of image.get: %s", k, coreJSON(cfg))
		}
	}
	if byRef := t.Must("image.get", map[string]any{"imageId": testImage}); Str(byRef, "id") != imgID {
		t.Fatalf("image.get %s = id %q, want %q", testImage, Str(byRef, "id"), imgID)
	}
	if msg := t.MustFail("image.get", map[string]any{"imageId": imageName(t, "missing") + ":v1"}, false); !strings.Contains(msg, "not found") {
		t.Fatalf("image.get of a missing image = %q", msg)
	}
	counts := t.Must("image.counts", nil)
	for _, k := range []string{"imagesInuse", "imagesUnused", "totalImages", "totalImageSize", "hardenedEndingSoon", "hardenedEndOfLife"} {
		if _, ok := counts[k]; !ok {
			t.Fatalf("image.counts lacks %s: %s", k, coreJSON(counts))
		}
	}
	if coreNum(counts, "totalImages") < 1 || coreNum(counts, "imagesInuse")+coreNum(counts, "imagesUnused") != coreNum(counts, "totalImages") ||
		coreNum(counts, "hardenedEndingSoon") != 0 || coreNum(counts, "hardenedEndOfLife") != 0 {
		t.Fatalf("image.counts = %s", coreJSON(counts))
	}
	hist := Items(t.Must("image.history", map[string]any{"name": testImage}))
	if len(hist) == 0 || !strings.Contains(coreRaw(hist), "BusyBox") || Str(hist[0], "createdBy") == "" {
		t.Fatalf("image.history %s = %s", testImage, coreJSON(hist))
	}
}

// imageReadRemote tags the test image under a repository with a slash on
// the shared daemon and reads it through the agent and edge environments,
// which manage the same daemon: v2 answered 403 there (upstream #4807).
func imageReadRemote(t *T, imgID string) {
	t.Helper()
	repo := "mcpe2e-image/" + runID + "-" + t.Surface[:3]
	ref := repo + ":slash"
	t.Cleanup("image.delete", map[string]any{"imageId": ref})
	t.Must("image.tag", map[string]any{"name": testImage, "repository": repo, "tag": "slash"})
	for _, role := range []string{harness.RoleAgent, harness.RoleEdge} {
		envID := pv3EnvID(t, role)
		if got := t.Must("image.get", map[string]any{"environmentId": envID, "imageId": ref}); Str(got, "id") != imgID {
			t.Fatalf("image.get %s on %s = %s", ref, role, coreJSON(got))
		}
		if hist := Items(t.Must("image.history", map[string]any{"environmentId": envID, "name": ref})); len(hist) == 0 {
			t.Fatalf("image.history %s on %s is empty", ref, role)
		}
		if c := t.Must("image.counts", map[string]any{"environmentId": envID}); coreNum(c, "totalImages") < 1 {
			t.Fatalf("image.counts on %s = %s", role, coreJSON(c))
		}
	}
	t.MustConfirm("image.delete", map[string]any{"imageId": ref})
	t.MustFail("image.get", map[string]any{"imageId": ref}, false)
	if Str(t.Must("image.get", map[string]any{"imageId": testImage}), "id") != imgID {
		t.Fatalf("untagging %s removed %s", ref, testImage)
	}
}

// imageReadHub reads Docker Hub: the attestations of the test image and a
// search, and the refusals that never reach it.
func imageReadHub(t *T) {
	t.Helper()
	att := t.Attempt("image.attestations", map[string]any{"name": testImage, "platform": "linux/amd64"}, false)
	if imageHub(t, "image.attestations", att) {
		if Str(att.Data, "source") != "registry" || Str(att.Data, "platform") != "linux/amd64" ||
			!strings.HasPrefix(Str(att.Data, "subjectDigest"), "sha256:") || len(Items(map[string]any{"items": att.Data["attestations"]})) == 0 {
			t.Fatalf("image.attestations %s = %s", testImage, coreJSON(att.Data))
		}
	}
	unknown := "sha256:" + strings.Repeat("0", 64)
	if msg := t.MustFail("image.attestations", map[string]any{"name": unknown}, false); !strings.Contains(msg, "does not have a registry reference") {
		t.Fatalf("image.attestations of an unknown ID = %q", msg)
	}
	found := t.Attempt("image.search", map[string]any{"term": "busybox"}, false)
	if imageHub(t, "image.search", found) {
		it := FindItem(Items(found.Data), "name", "busybox")
		if it == nil || Str(it, "official") != "true" || Str(it, "automated") != "false" {
			t.Fatalf("image.search busybox = %s", coreJSON(found.Data))
		}
	}
}

// TestImageV3_Build builds a small image from a directory of the manager
// (FROM scratch, one file), finds it by its label, reads its build record,
// tags it and moves the tag, is refused deleting it while a container uses
// it, exports it, deletes it and loads the export back; plus the build
// refusals and a failed build in the history.
func TestImageV3_Build(t *testing.T) {
	EachSurface(t, func(t *T) {
		ref := imageName(t, "built") + ":v1"
		imgID := imageBuild(t, ref)
		imageBuildHistory(t, ref)
		imageTagMove(t, imgID)
		imageDeleteRefusals(t, imgID)
		imageExportUpload(t, ref, imgID)
	})
}

// imageBuild builds ref, checks the result and finds the image with the
// label filter of image.list, and returns its ID.
func imageBuild(t *T, ref string) string {
	t.Helper()
	label := imageName(t, "label")
	t.Cleanup("image.delete", map[string]any{"imageId": ref, "force": true})
	dockerfile := "FROM scratch\nCOPY ca-certificates.crt /ca.crt\nLABEL mcpe2e.image=" + label + "\n"
	built := t.Must("image.build", map[string]any{
		"contextDir": imageBuildContext, "dockerfileInline": dockerfile, "tags": []any{ref},
		"labels": map[string]any{"arcane-mcp-e2e": runID},
	})
	if Str(built, "status") != "completed" || Str(built, "activityId") == "" {
		t.Fatalf("image.build = %s", coreJSON(built))
	}
	imgID := Str(t.Must("image.get", map[string]any{"imageId": ref}), "id")
	if !strings.HasPrefix(imgID, "sha256:") {
		t.Fatalf("image.get %s returned id %q", ref, imgID)
	}
	// The Dockerfile's label and the build's own, through the label filter.
	for _, l := range []string{"mcpe2e.image=" + label, "mcpe2e.image", "arcane-mcp-e2e=" + runID} {
		if FindItem(Items(t.Must("image.list", map[string]any{"label": l, "limit": 100})), "id", imgID) == nil {
			t.Fatalf("image.list label=%s lacks the built image %s", l, ref)
		}
	}
	if items := Items(t.Must("image.list", map[string]any{"label": "mcpe2e.image=" + label + "-other", "limit": 100})); len(items) != 0 {
		t.Fatalf("image.list with a label value nobody has = %s", coreJSON(items))
	}

	// Refusals: no tag, and a Dockerfile given twice.
	t.MustFail("image.build", map[string]any{"contextDir": imageBuildContext, "dockerfileInline": dockerfile}, false)
	t.MustFail("image.build", map[string]any{"contextDir": imageBuildContext, "dockerfileInline": dockerfile, "dockerfile": "Dockerfile", "tags": []any{ref}}, false)
	return imgID
}

// imageBuildHistory reads the build of ref in the history and its record,
// and finds a failed build with the status filter.
func imageBuildHistory(t *T, ref string) {
	t.Helper()
	failRef := imageName(t, "fail") + ":v1"
	t.MustFail("image.build", map[string]any{
		"contextDir": imageBuildContext, "dockerfileInline": "FROM scratch\nCOPY mcpe2e-missing-file /x\n", "tags": []any{failRef},
	}, false)

	page := t.Must("image.build_list", map[string]any{"limit": 100})
	if coreNum(page, "pagination.totalItems") != -1 {
		t.Fatalf("image.build_list without includeTotal: pagination = %s", coreJSON(page["pagination"]))
	}
	// The refused builds of imageBuild are recorded too, as failed builds
	// of the same tag: the successful one is older.
	var rec map[string]any
	for _, b := range Items(page) {
		if strings.Contains(coreRaw(b["tags"]), ref) && Str(b, "status") == "success" {
			rec = b
			break
		}
	}
	if rec == nil || Str(rec, "status") != "success" || Str(rec, "contextDir") != imageBuildContext {
		t.Fatalf("image.build_list has no successful build of %s: %s", ref, coreJSON(rec))
	}
	if _, ok := rec["output"]; ok {
		t.Fatalf("image.build_list items carry the output: %s", coreJSON(rec))
	}
	if total := t.Must("image.build_list", map[string]any{"limit": 1, "includeTotal": true}); coreNum(total, "pagination.totalItems") < 2 {
		t.Fatalf("image.build_list includeTotal: pagination = %s", coreJSON(total["pagination"]))
	}
	failedID := imageFailedBuild(t, failRef)

	got := t.Must("image.build_get", map[string]any{"buildId": Str(rec, "id")})
	if Str(got, "id") != Str(rec, "id") || Str(got, "status") != "success" || Str(got, "output") == "" || Str(got, "outputTruncated") != "false" {
		t.Fatalf("image.build_get %s = %s", Str(rec, "id"), coreJSON(got))
	}
	if bad := t.Must("image.build_get", map[string]any{"buildId": failedID}); Str(bad, "errorMessage") == "" {
		t.Fatalf("image.build_get of the failed build = %s", coreJSON(bad))
	}
	if msg := t.MustFail("image.build_get", map[string]any{"buildId": "6b265938-8924-4f67-8ffe-a1f2ecd164ac"}, false); !strings.Contains(msg, "build not found") {
		t.Fatalf("image.build_get of an unknown build = %q", msg)
	}
	// Records are per environment: the agent's history lacks this build.
	if strings.Contains(coreRaw(t.Must("image.build_list", map[string]any{"environmentId": pv3EnvID(t, harness.RoleAgent), "limit": 100})), Str(rec, "id")) {
		t.Fatalf("the agent's build history lists the build %s of the local environment", Str(rec, "id"))
	}
}

// imageFailedBuild finds the failed build of ref with the status filter
// of image.build_list and returns its ID.
func imageFailedBuild(t *T, ref string) string {
	t.Helper()
	var id string
	for _, b := range Items(t.Must("image.build_list", map[string]any{"status": "failed", "limit": 100})) {
		if Str(b, "status") != "failed" {
			t.Fatalf("image.build_list status=failed lists %s", coreJSON(b))
		}
		if strings.Contains(coreRaw(b["tags"]), ref) {
			id = Str(b, "id")
		}
	}
	if id == "" {
		t.Fatalf("image.build_list status=failed lacks the failed build of %s", ref)
	}
	return id
}

// imageTagMove tags the built image, moves the tag to the test image and
// removes it, and checks the refusal without a repository.
func imageTagMove(t *T, imgID string) {
	t.Helper()
	repo := imageName(t, "moved")
	ref := repo + ":v1"
	t.Cleanup("image.delete", map[string]any{"imageId": ref})
	t.Must("image.tag", map[string]any{"name": imgID, "repository": repo, "tag": "v1"})
	if Str(t.Must("image.get", map[string]any{"imageId": ref}), "id") != imgID {
		t.Fatalf("image.tag did not point %s at %s", ref, imgID)
	}
	busybox := imageTestID(t)
	t.Must("image.tag", map[string]any{"name": testImage, "repository": repo, "tag": "v1"})
	if got := Str(t.Must("image.get", map[string]any{"imageId": ref}), "id"); got != busybox {
		t.Fatalf("moving %s to %s left it at %s", ref, testImage, got)
	}
	if strings.Contains(coreRaw(t.Must("image.get", map[string]any{"imageId": imgID})["repoTags"]), ref) {
		t.Fatalf("the built image still carries %s after the tag moved", ref)
	}
	t.MustConfirm("image.delete", map[string]any{"imageId": ref})
	if Str(t.Must("image.get", map[string]any{"imageId": testImage}), "id") != busybox {
		t.Fatalf("untagging %s removed %s", ref, testImage)
	}
	t.MustFail("image.tag", map[string]any{"name": testImage, "repository": "", "tag": "v1"}, false)
}

// imageDeleteRefusals checks image.delete's confirmation (the note only
// with force=true) and Docker's refusal of an image a container uses.
func imageDeleteRefusals(t *T, imgID string) {
	t.Helper()
	const note = "every tag of an image several tags name"
	msg := t.MustFail("image.delete", map[string]any{"imageId": imgID, "force": true}, false)
	if !strings.Contains(msg, "confirm") || !strings.Contains(msg, note) {
		t.Fatalf("image.delete force=true without confirm = %q", msg)
	}
	if msg = t.MustFail("image.delete", map[string]any{"imageId": imgID}, false); !strings.Contains(msg, "confirm") || strings.Contains(msg, note) {
		t.Fatalf("image.delete without force or confirm = %q", msg)
	}

	// Docker refuses (409) without force to remove an image a container
	// uses. The built image has nothing to run, so the used one is built
	// from the test image, which BuildKit finds on the daemon.
	used := imageName(t, "used") + ":v1"
	t.Cleanup("image.delete", map[string]any{"imageId": used, "force": true})
	if b := t.Must("image.build", map[string]any{
		"contextDir": imageBuildContext, "dockerfileInline": "FROM " + testImage + "\nLABEL mcpe2e.image=" + imageName(t, "used") + "\n", "tags": []any{used},
	}); Str(b, "status") != "completed" {
		t.Fatalf("image.build %s = %s", used, coreJSON(b))
	}
	usedID := Str(t.Must("image.get", map[string]any{"imageId": used}), "id")
	ctr := t.Must("container.create", map[string]any{
		"name": imageName(t, "user"), "image": used, "cmd": []any{"sleep", "3600"},
		"labels": map[string]any{"arcane-mcp-e2e": runID},
	})
	ctrID := Str(ctr, "id")
	if ctrID == "" {
		t.Fatalf("container.create from %s = %s", used, coreJSON(ctr))
	}
	t.Cleanup("container.delete", map[string]any{"containerId": ctrID, "force": true})
	if msg = t.MustFail("image.delete", map[string]any{"imageId": used}, true); statusOf(msg) != 409 && !strings.Contains(strings.ToLower(msg), "conflict") {
		t.Fatalf("image.delete of a reference a container uses = %q", msg)
	}
	if Str(t.Must("image.get", map[string]any{"imageId": used}), "id") != usedID {
		t.Fatalf("the refused image.delete removed %s", used)
	}
	t.MustConfirm("container.delete", map[string]any{"containerId": ctrID, "force": true})
	t.MustConfirm("image.delete", map[string]any{"imageId": used})
	t.MustFail("image.get", map[string]any{"imageId": usedID}, false)
	// Its parent keeps its tag, so it stays.
	t.Must("image.get", map[string]any{"imageId": testImage})
}

// imageExportUpload exports ref, deletes it, loads the archive back through
// an upload session, and checks that the session is used up.
func imageExportUpload(t *T, ref, imgID string) {
	t.Helper()
	tarball, meta := coreBlob(t, "image.export", map[string]any{"name": ref})
	if meta["encoding"] != "base64" || coreNum(meta, "bytes") != float64(len(tarball)) || !coreTarHas(tarball, "manifest.json") {
		t.Fatalf("image.export %s = %v (blob %d bytes)", ref, meta, len(tarball))
	}
	t.MustConfirm("image.delete", map[string]any{"imageId": ref, "force": true})
	t.MustFail("image.get", map[string]any{"imageId": ref}, false)

	up := coreUpload(t, "image", imageName(t, "built")+".tar", tarball)
	t.Must("image.upload", map[string]any{"uploadId": up})
	if back := t.Must("image.get", map[string]any{"imageId": ref}); Str(back, "id") != imgID {
		t.Fatalf("the uploaded image is %q, want %q", Str(back, "id"), imgID)
	}
	if msg := t.MustFail("image.upload", map[string]any{"uploadId": up}, false); statusOf(msg) != 404 && !strings.Contains(msg, "not found") {
		t.Fatalf("image.upload of a used session = %q", msg)
	}
}

// TestImageV3_Pull pulls the test image from Docker Hub, and an image of a
// private registry inside the estate (the TLS registry with htpasswd auth,
// platformStartRegistries) with per-call logins: a rejected one alone fails
// with that rejection, and one rejected before a right one does not stop
// the pull (Arcane v3.2.1, #5080). A registry on a private address is
// refused to image.attestations for a reference not pulled.
func TestImageV3_Pull(t *testing.T) {
	regs := platformStartRegistries(t)
	EachSurface(t, func(t *T) {
		hub := pullImage(t, map[string]any{"imageName": "busybox", "tag": "1.37"})
		if imageHub(t, "image.pull", hub) && (Str(hub.Data, "status") != "completed" || Str(hub.Data, "activityId") == "") {
			t.Fatalf("image.pull %s = %s", testImage, coreJSON(hub.Data))
		}

		repo := regs.TLS + "/mcpe2e/image-" + t.Surface[:3]
		ref := repo + ":v1"
		imageUpdatePush(t, regs, "image-push", ref, imageName(t, "rev"), "")
		t.Cleanup("image.delete", map[string]any{"imageId": ref, "force": true})
		if msg := t.MustFail("image.attestations", map[string]any{"name": ref}, false); !strings.Contains(msg, "not allowed") {
			t.Fatalf("image.attestations of a private registry's reference = %q", msg)
		}

		wrong, right := imageUpdateCred(regs.TLS, "wrong-password"), imageUpdateCred(regs.TLS, platformRegistryPass)
		msg := t.MustFail("image.pull", map[string]any{"imageName": repo, "tag": "v1", "credentials": []any{wrong}}, false)
		if !strings.Contains(strings.ToLower(msg), "unauthorized") && !strings.Contains(strings.ToLower(msg), "authentication") {
			t.Fatalf("image.pull with a wrong login = %q", msg)
		}
		t.MustFail("image.get", map[string]any{"imageId": ref}, false)
		pulled := t.Must("image.pull", map[string]any{"imageName": repo, "tag": "v1", "credentials": []any{wrong, right}})
		if Str(pulled, "status") != "completed" {
			t.Fatalf("image.pull %s with a wrong then a right login = %s", ref, coreJSON(pulled))
		}
		got := t.Must("image.get", map[string]any{"imageId": ref})
		if !strings.Contains(coreRaw(got["repoDigests"]), repo+"@sha256:") {
			t.Fatalf("image.get %s after the pull = %s", ref, coreJSON(got))
		}
		t.MustConfirm("image.delete", map[string]any{"imageId": ref, "force": true})
	})
}
