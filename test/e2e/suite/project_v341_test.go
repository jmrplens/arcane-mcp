// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Scenarios of the project domain for what Arcane v3.4.0 and v3.4.1 added:
// compose revisions and their restore through project.update (#5382), the
// recorded metrics (#5254), pruneAfterUpdating, the rate-limited pulls, and
// the local image a container.redeploy keeps when its pull fails (#5349).
// The environment settings they change (composeHistoryLimit,
// pruneAfterUpdating) are those of an agent of their own (pbAgent), so no
// other scenario sees them.

// u5Compose is a one-service project whose log line is marker.
func u5Compose(image, marker string) string {
	return `services:
  app:
    image: ` + image + `
    command: ["sh", "-c", "echo ` + marker + `; trap 'exit 0' TERM; while true; do sleep 1; done"]
    labels:
      arcane-mcp-e2e: "` + runID + `"
`
}

// u5Override is the override file of the revision scenario.
const u5Override = "services:\n  app:\n    environment:\n      U5_OVERRIDE: \"yes\"\n"

// u5On adds environmentId to args, unless env is empty: the caller's own
// environment.
func u5On(env string, args map[string]any) map[string]any {
	if env == "" {
		return args
	}
	return pv3On(env, args)
}

// u5Up deploys project id of env with action up.
func u5Up(t *T, env, id string) {
	t.Helper()
	if up := t.Must("project.deploy", u5On(env, map[string]any{"action": "up", "projectId": id})); Str(up, "status") != "completed" {
		t.Fatalf("project.deploy up = %v", up)
	}
}

// u5Container is the ID of the container of the project's service app, as
// project.runtime gives it.
func u5Container(t *T, env, id string) string {
	t.Helper()
	rt := t.Must("project.runtime", pv3On(env, map[string]any{"projectId": id}))
	app := FindItem(projItems(rt, "runtimeServices"), "name", "app")
	if Str(app, "containerId") == "" {
		t.Fatalf("project.runtime = %v, want the containerId of service app", rt)
	}
	return Str(app, "containerId")
}

// u5Revisions is the revision list of a project.
func u5Revisions(t *T, env, id string) []map[string]any {
	t.Helper()
	return Items(t.Must("project.revision_list", u5On(env, map[string]any{"projectId": id})))
}

// TestProjectV341_Revisions edits a project's compose files, restores the
// first revision through project.update with its refusals, and reads the
// project's recorded metrics.
func TestProjectV341_Revisions(t *testing.T) {
	EachSurface(t, func(t *T) {
		pullTestImage(t)
		name := t.Name("u5-rev")
		v1, v2 := u5Compose(testImage, "v1-"+name), u5Compose(testImage, "v2-"+name)
		id := Str(projCreate(t, name, v1, "MARK=a\n", nil, nil), "id")
		u5Up(t, "", id)
		projWaitLogs(t, id, "v1-"+name)
		hash1 := u5ComposeHash(t, id)
		hash2 := u5Edit(t, id, v1, v2, hash1)
		u5RestoreRefusals(t, id, v2, hash1, hash2)
		u5Restore(t, id, name, v1, v2, hash1, hash2)
		u5Metrics(t, id)
		u5RevisionArchived(t, id)
	})
}

// u5ComposeHash checks that a project never edited has no revision and that
// project.compose alone shows the composeHash, and returns it.
func u5ComposeHash(t *T, id string) string {
	t.Helper()
	if revs := u5Revisions(t, "", id); len(revs) != 0 {
		t.Fatalf("project.revision_list of a project never edited = %v, want none", revs)
	}
	got := t.Must("project.get", map[string]any{"projectId": id})
	if Str(got, "composeHash") != "" || Str(got, "composeHistoryLimit") == "" {
		t.Fatalf("project.get = %v, want composeHistoryLimit and no composeHash", got)
	}
	hash := Str(t.Must("project.compose", map[string]any{"projectId": id}), "composeHash")
	if hash == "" {
		t.Fatal("project.compose has no composeHash")
	}
	return hash
}

// u5Edit replaces the compose file and adds an override with the hash read
// before, then edits the .env alone: the first saves the files as they were
// as a revision, the second saves none. It returns the new hash.
func u5Edit(t *T, id, v1, v2, hash1 string) string {
	t.Helper()
	up := t.MustConfirm("project.update", map[string]any{
		"projectId": id, "composeContent": v2, "overrideContent": u5Override, "expectedComposeHash": hash1,
	})
	hash2 := Str(up, "composeHash")
	if hash2 == "" || hash2 == hash1 {
		t.Fatalf("project.update answers composeHash %q, want a new one (was %s)", hash2, hash1)
	}
	t.MustConfirm("project.update", map[string]any{"projectId": id, "envContent": "MARK=b\n"})
	revs := u5Revisions(t, "", id)
	if len(revs) != 1 || Str(revs[0], "source") != "manual" || Str(revs[0], "createdBy") == "" || Str(revs[0], "createdAt") == "" {
		t.Fatalf("project.revision_list after one compose and one .env edit = %v, want one manual revision", revs)
	}
	if _, has := revs[0]["composeContent"]; has {
		t.Fatalf("project.revision_list carries the file contents: %v", revs[0])
	}
	rev := t.Must("project.revision_get", map[string]any{"projectId": id, "revisionId": Str(revs[0], "id")})
	if Str(rev, "composeContent") != v1 || rev["overrideContent"] != nil || rev["restoreSupported"] != true {
		t.Fatalf("project.revision_get = %v, want the first compose file, no override and restoreSupported", rev)
	}
	mustFailWithStatus(t, "project.revision_get", map[string]any{"projectId": id, "revisionId": projUUID()}, false, 404)
	return hash2
}

// u5RestoreRefusals makes the calls that restore nothing: a stale hash, a
// revision without the hash, and a revision without its contents, which
// only checks it.
func u5RestoreRefusals(t *T, id, v2, hash1, hash2 string) {
	t.Helper()
	rev := Str(u5Revisions(t, "", id)[0], "id")
	vbFail(t, "project.update", map[string]any{"projectId": id, "composeContent": v2 + "# late\n", "expectedComposeHash": hash1}, true, 409,
		"the Compose files changed since the editor was opened")
	vbFail(t, "project.update", map[string]any{"projectId": id, "composeContent": v2 + "# late\n", "restoreRevisionId": rev}, true, 409,
		"cannot restore this revision to the current Compose file selection")
	t.MustConfirm("project.update", map[string]any{"projectId": id, "restoreRevisionId": rev, "expectedComposeHash": hash2})
	c := t.Must("project.compose", map[string]any{"projectId": id})
	if Str(c, "composeContent") != v2 || Str(c, "composeHash") != hash2 || len(u5Revisions(t, "", id)) != 1 {
		t.Fatalf("after two refusals and a restore without contents project.compose = %v, want the second version untouched", c)
	}
}

// u5Restore deploys the second version, then restores the revision with its
// contents: the first files are back, the replaced ones are a revision of
// source restore, and a deploy runs the first version again.
func u5Restore(t *T, id, name, v1, v2, hash1, hash2 string) {
	t.Helper()
	u5Up(t, "", id)
	projWaitLogs(t, id, "v2-"+name)
	first := Str(u5Revisions(t, "", id)[0], "id")
	rev := t.Must("project.revision_get", map[string]any{"projectId": id, "revisionId": first})
	up := t.MustConfirm("project.update", map[string]any{
		"projectId": id, "composeContent": Str(rev, "composeContent"), "removeOverride": true,
		"restoreRevisionId": first, "expectedComposeHash": hash2,
	})
	if Str(up, "composeHash") != hash1 {
		t.Fatalf("composeHash after the restore = %s, want the first version's %s", Str(up, "composeHash"), hash1)
	}
	c := t.Must("project.compose", map[string]any{"projectId": id})
	if Str(c, "composeContent") != v1 || Str(c, "overrideContent") != "" || Str(c, "envContent") != "MARK=b\n" {
		t.Fatalf("project.compose after the restore = %v, want the first compose file, no override and the .env kept", c)
	}
	revs := u5Revisions(t, "", id)
	if len(revs) != 2 || Str(revs[0], "source") != "restore" || Str(revs[1], "id") != first {
		t.Fatalf("project.revision_list after the restore = %v, want a restore revision first", revs)
	}
	undo := t.Must("project.revision_get", map[string]any{"projectId": id, "revisionId": Str(revs[0], "id")})
	if Str(undo, "composeContent") != v2 || Str(undo, "overrideContent") != u5Override {
		t.Fatalf("the restore's revision = %v, want the replaced files", undo)
	}
	u5Up(t, "", id)
	projWaitLogs(t, id, "v1-"+name)
}

// u5Metrics waits for the first recorded sample of the running project and
// checks each range's window.
func u5Metrics(t *T, id string) {
	t.Helper()
	var m map[string]any
	t.Eventually(120*time.Second, "a metrics sample of the project", func() bool {
		m = t.Must("project.metrics", map[string]any{"projectId": id})
		return len(projItems(m, "points")) > 0
	})
	points := projItems(m, "points")
	last := points[len(points)-1]
	mem, _ := strconv.ParseFloat(Str(last, "memoryUsedBytes"), 64)
	if m["enabled"] != true || Str(last, "containers") != "1" || mem <= 0 || Str(last, "cpuPercent") == "" || Str(last, "timestamp") == "" {
		t.Fatalf("project.metrics = %v, want one container with memory in use", m)
	}
	for r, span := range map[string]int{"1h": 3600, "6h": 21600, "24h": 86400, "7d": 604800} {
		got := t.Must("project.metrics", map[string]any{"projectId": id, "range": r})
		sample, _ := strconv.Atoi(Str(got, "sampleIntervalSeconds"))
		if want := max(sample, span/300); sample < 10 || Str(got, "bucketSeconds") != strconv.Itoa(want) {
			t.Fatalf("project.metrics %s: bucketSeconds %s, sampleIntervalSeconds %d, want %d", r, Str(got, "bucketSeconds"), sample, want)
		}
	}
	mustFailWithStatus(t, "project.metrics", map[string]any{"projectId": projUUID()}, false, 404)
}

// u5RevisionArchived archives the stopped project: its revisions can be
// read and not restored until it is unarchived.
func u5RevisionArchived(t *T, id string) {
	t.Helper()
	t.MustConfirm("project.lifecycle", map[string]any{"action": "down", "projectId": id})
	t.Must("project.lifecycle", map[string]any{"action": "archive", "projectId": id})
	rev := map[string]any{"projectId": id, "revisionId": Str(u5Revisions(t, "", id)[0], "id")}
	if got := t.Must("project.revision_get", rev); got["restoreSupported"] != false || Str(got, "composeContent") == "" {
		t.Fatalf("project.revision_get of an archived project = %v, want its contents and restoreSupported false", got)
	}
	t.Must("project.lifecycle", map[string]any{"action": "unarchive", "projectId": id})
	if got := t.Must("project.revision_get", rev); got["restoreSupported"] != true {
		t.Fatalf("project.revision_get after unarchive = %v, want restoreSupported true", got)
	}
}

// TestProjectV341_OwnAgent runs on an agent of its own what needs its
// environment settings changed or its projects directory bound: the
// revision limit, pruneAfterUpdating with failed pulls, and the bind mounts
// of project backups (project_backup_v341_test.go).
func TestProjectV341_OwnAgent(t *testing.T) {
	env := pbAgent(t)
	if env == "" {
		return
	}
	t.Run("history_limit", func(t *testing.T) {
		EachSurface(t, func(t *T) { u5HistoryLimit(t, env) })
	})
	t.Run("prune_and_local_image", func(t *testing.T) {
		EachSurface(t, func(t *T) { u5PruneAfterUpdating(t, env) })
	})
	t.Run("bind_mounts", func(t *testing.T) {
		EachSurface(t, func(t *T) { u5Binds(t, env) })
	})
}

// u5Setting sets an environment setting of env and puts value back at the
// end.
func u5Setting(t *T, env, key, value, back string) {
	t.Helper()
	identityCleanup(t, "settings.environment_update", pv3On(env, settingUpdate(key, back)))
	t.Must("settings.environment_update", pv3On(env, settingUpdate(key, value)))
}

// u5HistoryLimit edits a project with composeHistoryLimit 1 (only the
// newest revision stays) and 0 (the next edit saves none and leaves the
// one there).
func u5HistoryLimit(t *T, env string) {
	u5Setting(t, env, "composeHistoryLimit", "1", "10")
	name := t.Name("u5-limit")
	id := pv3Create(t, env, name, u5Compose(testImage, "v1"), "")
	if got := Str(t.Must("project.get", pv3On(env, map[string]any{"projectId": id})), "composeHistoryLimit"); got != "1" {
		t.Fatalf("project.get composeHistoryLimit = %s, want 1", got)
	}
	for _, v := range []string{"v2", "v3"} {
		t.MustConfirm("project.update", pv3On(env, map[string]any{"projectId": id, "composeContent": u5Compose(testImage, v)}))
	}
	revs := u5Revisions(t, env, id)
	if len(revs) != 1 {
		t.Fatalf("project.revision_list with composeHistoryLimit 1 = %v, want one", revs)
	}
	got := t.Must("project.revision_get", pv3On(env, map[string]any{"projectId": id, "revisionId": Str(revs[0], "id")}))
	if Str(got, "composeContent") != u5Compose(testImage, "v2") {
		t.Fatalf("the revision kept = %v, want the second version", got)
	}
	t.Must("settings.environment_update", pv3On(env, settingUpdate("composeHistoryLimit", "0")))
	t.MustConfirm("project.update", pv3On(env, map[string]any{"projectId": id, "composeContent": u5Compose(testImage, "v4")}))
	if now := u5Revisions(t, env, id); len(now) != 1 || Str(now[0], "id") != Str(revs[0], "id") {
		t.Fatalf("project.revision_list after an edit with composeHistoryLimit 0 = %v, want only the revision there before", now)
	}
}

// u5HasImage reports whether env's daemon holds the image with this ID.
func u5HasImage(t *T, env, imageID string) bool {
	t.Helper()
	res := t.Call("image.get", pv3On(env, map[string]any{"imageId": imageID}), false)
	if res.IsError && statusOf(res.Text) != 404 && !strings.Contains(strings.ToLower(res.Text), "no such image") {
		t.Fatalf("image.get %s: %s", imageID, res.Text)
	}
	return !res.IsError
}

// u5Commit saves the container as repo:tag, an image of its own ID, and
// returns the ID.
func u5Commit(t *T, env, ctr, repo, tag, label string) string {
	t.Helper()
	t.Must("container.commit", pv3On(env, map[string]any{
		"containerId": ctr, "repository": repo, "tag": tag, "changes": []any{"LABEL u5=" + label},
	}))
	id := pv3ImageID(t, env, repo, tag)
	if id == "" {
		t.Fatalf("image.list misses the committed %s:%s", repo, tag)
	}
	return id
}

// u5PruneAfterUpdating deploys a project over images of its own, whose
// repository no registry serves (port 1 refuses every pull): off,
// pruneAfterUpdating keeps the replaced image, on it deletes it. With the
// pull refused, project.lifecycle updateservices fails and recreates
// nothing, while container.redeploy and project.deploy redeploy go on with
// the local image.
func u5PruneAfterUpdating(t *T, env string) {
	on := func(args map[string]any) map[string]any { return pv3On(env, args) }
	repo := "127.0.0.1:1/" + t.Name("u5-img")
	base := Str(t.Must("container.create", on(map[string]any{
		"name": t.Name("u5-base"), "image": testImage, "cmd": []any{"sleep", "3600"}, "labels": map[string]any{"arcane-mcp-e2e": runID},
	})), "id")
	t.Cleanup("container.delete", on(map[string]any{"containerId": base, "force": true}))
	ids := map[string]string{}
	for _, tag := range []string{"v1", "v2", "v3"} {
		ids[tag] = u5Commit(t, env, base, repo, tag, tag)
	}
	// Runs after the project is gone; an image already pruned fails there
	// and is only logged.
	t.Cleanup("image.delete", on(map[string]any{"imageId": ids["v1"], "force": true}))
	t.Cleanup("image.delete", on(map[string]any{"imageId": repo + ":v3", "force": true}))

	id := pv3Create(t, env, t.Name("u5-prune"), u5Compose(repo+":v1", "run"), "")
	u5Up(t, env, id)
	update := func(tag string) {
		t.MustConfirm("project.update", on(map[string]any{"projectId": id, "composeContent": u5Compose(repo+":"+tag, "run")}))
		u5Up(t, env, id)
	}
	update("v2")
	if !u5HasImage(t, env, ids["v1"]) {
		t.Fatal("the replaced image is gone with pruneAfterUpdating off")
	}
	u5Setting(t, env, "pruneAfterUpdating", "true", "false")
	update("v3")
	if u5HasImage(t, env, ids["v2"]) || !u5HasImage(t, env, ids["v1"]) || !u5HasImage(t, env, ids["v3"]) {
		t.Fatalf("with pruneAfterUpdating on, want only the replaced image %s gone", ids["v2"])
	}

	// The tag moves to a new image: only a pull or the local image counts.
	moved := u5Commit(t, env, base, repo, "v3", "v3b")
	before := u5Container(t, env, id)
	msg := t.MustFail("project.lifecycle", on(map[string]any{"action": "updateservices", "projectId": id, "services": []any{"app"}}), true)
	if !strings.Contains(msg, "pull updated service images") {
		t.Fatalf("updateservices over an image no registry serves = %s, want the failed pull", msg)
	}
	if now := u5Container(t, env, id); now != before {
		t.Fatalf("the failed updateservices replaced the container: %s, was %s", now, before)
	}
	t.MustConfirm("container.redeploy", on(map[string]any{"containerId": before}))
	after := u5Container(t, env, id)
	if after == before {
		t.Fatal("container.redeploy with an unreachable registry did not recreate the container")
	}
	if got := Str(t.Must("container.get", on(map[string]any{"containerId": after})), "imageId"); got != moved {
		t.Fatalf("the redeployed container runs %s, want the local image %s", got, moved)
	}
	if u5HasImage(t, env, ids["v3"]) {
		t.Fatalf("container.redeploy with pruneAfterUpdating on kept the replaced image %s", ids["v3"])
	}
	if res := t.MustConfirm("project.deploy", on(map[string]any{"action": "redeploy", "projectId": id})); Str(res, "status") != "completed" {
		t.Fatalf("project.deploy redeploy with an unreachable registry = %v, want it to go on with the local image", res)
	}
}

// u5Registry is a registry of one image, x:1, that answers 429 to a set
// number of pulls first.
type u5Registry struct{ *identityWeb }

// u5RegistryScript answers one connection (nc -e): /www/limit holds how
// many pulls still get 429 with the error of /www/error.json, and
// /www/requests.log gets a line per pull. Docker asks for a tag's manifest
// with HEAD and, refused, again with GET, so only GET counts as a pull. It
// tries HTTPS first on a registry of 127.0.0.0/8, so a request that is not
// HTTP ends at once.
const u5RegistryScript = `#!/bin/sh
read -r -t 5 method path proto || exit 0
case "$proto" in HTTP/*) ;; *) exit 0 ;; esac
while read -r -t 5 line; do [ "$line" = "$(printf '\r')" ] && break; done
send() {
  printf 'HTTP/1.0 %s\r\nContent-Type: %s\r\nContent-Length: %s\r\nDocker-Distribution-Api-Version: registry/2.0\r\n' "$1" "$2" "$(wc -c < "$3" | tr -d ' ')"
  [ -n "$4" ] && printf 'Docker-Content-Digest: %s\r\n' "$4"
  printf '\r\n'
  [ "$method" = HEAD ] || cat "$3"
}
case "$path" in
  */manifests/*)
    left=$(cat /www/limit)
    [ "$method" = GET ] && echo "$path" >> /www/requests.log
    if [ "$left" -gt 0 ]; then
      [ "$method" = GET ] && echo $((left - 1)) > /www/limit
      send '429 Too Many Requests' application/json /www/error.json
    else
      send '200 OK' application/vnd.docker.distribution.manifest.v2+json /www/manifest.json "$(cat /www/digest)"
    fi ;;
  */blobs/sha256:*) send '200 OK' application/octet-stream "/www/${path##*sha256:}" "sha256:${path##*sha256:}" ;;
  *) printf '{}' > /tmp/empty; send '200 OK' application/json /tmp/empty ;;
esac
`

// u5StartRegistry starts the registry with an image of its own.
func u5StartRegistry(t *T) u5Registry {
	t.Helper()
	w := identityStartHelper(t, "u5-registry", "",
		"mkdir -p /www; while [ ! -x /www/registry.sh ]; do sleep 0.2; done; exec nc -lk -p 8080 -e /www/registry.sh")
	sum := func(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }
	var layerTar, layer bytes.Buffer
	body := []byte(t.Name("u5-layer"))
	tw := tar.NewWriter(&layerTar)
	if err := tw.WriteHeader(&tar.Header{Name: "u5.txt", Mode: 0o644, Size: int64(len(body))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(body); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	zw := gzip.NewWriter(&layer)
	if _, err := zw.Write(layerTar.Bytes()); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	config := fmt.Appendf(nil, `{"architecture":"amd64","os":"linux","config":{},"rootfs":{"type":"layers","diff_ids":["sha256:%s"]}}`, sum(layerTar.Bytes()))
	manifest := fmt.Appendf(nil, `{"schemaVersion":2,"mediaType":"application/vnd.docker.distribution.manifest.v2+json",`+
		`"config":{"mediaType":"application/vnd.docker.container.image.v1+json","size":%d,"digest":"sha256:%s"},`+
		`"layers":[{"mediaType":"application/vnd.docker.image.rootfs.diff.tar.gzip","size":%d,"digest":"sha256:%s"}]}`,
		len(config), sum(config), layer.Len(), sum(layer.Bytes()))
	w.Put(sum(config), config, false)
	w.Put(sum(layer.Bytes()), layer.Bytes(), false)
	w.Put("manifest.json", manifest, false)
	w.Put("digest", []byte("sha256:"+sum(manifest)), false)
	w.Put("limit", []byte("0"), false)
	w.Put("registry.sh", []byte(u5RegistryScript), true)
	t.Eventually(15*time.Second, "the registry to listen", func() bool {
		return strings.Contains(w.Exec("netstat -ltn 2>/dev/null; true"), ":8080")
	})
	return u5Registry{w}
}

// limit makes the next n pulls answer 429 with message, and
// forgets the requests so far.
func (r u5Registry) limit(n int, message string) {
	r.t.Helper()
	r.PutJSON("error.json", map[string]any{"errors": []any{map[string]any{"code": "TOOMANYREQUESTS", "message": message}}})
	r.Put("limit", []byte(strconv.Itoa(n)), false)
	r.Exec("rm -f /www/requests.log")
}

// requests counts the pulls since the last limit.
func (r u5Registry) requests() int { return strings.Count(r.Read("requests.log"), "/manifests/") }

// TestProjectV341_PullRetries pulls a project's image from a registry that
// rate limits it: a short retry-after is retried until the pull succeeds,
// at most 5 times, and one too long, or none, fails at once.
func TestProjectV341_PullRetries(t *testing.T) {
	EachSurface(t, func(t *T) {
		reg := u5StartRegistry(t)
		repo := "127.0.0.1:" + reg.Port + "/x"
		id := Str(projCreate(t, t.Name("u5-pull"), u5Compose(repo+":1", "never"), "", nil, nil), "id")
		pull := map[string]any{"action": "pull", "projectId": id}
		const short = "retry-after: 1ms, allowed: 1/minute"

		for _, c := range []struct {
			message string
			tries   int
		}{{"rate limit exceeded", 1}, {"retry-after: 60s, allowed: 1/minute", 1}, {short, 5}} {
			reg.limit(100, c.message)
			msg := t.MustFail("project.deploy", pull, false)
			if !strings.Contains(strings.ToLower(msg), "toomanyrequests") {
				t.Fatalf("a pull the registry answers %q = %s, want its rate limit", c.message, msg)
			}
			if n := reg.requests(); n != c.tries {
				t.Fatalf("%d pulls for %q, want %d", n, c.message, c.tries)
			}
		}
		if pv3ImageID(t, "", repo, "1") != "" {
			t.Fatalf("the rate-limited pulls left an image %s:1", repo)
		}

		t.Cleanup("image.delete", map[string]any{"imageId": repo + ":1", "force": true})
		reg.limit(3, short)
		if res := t.Must("project.deploy", pull); Str(res, "status") != "completed" {
			t.Fatalf("project.deploy pull = %v", res)
		}
		if n := reg.requests(); n != 4 {
			t.Fatalf("%d pulls, want the three refused and the one answered", n)
		}
		if pv3ImageID(t, "", repo, "1") == "" {
			t.Fatalf("image.list misses %s:1 after the retried pull", repo)
		}
	})
}
