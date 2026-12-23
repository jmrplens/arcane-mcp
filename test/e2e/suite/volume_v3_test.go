// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"math/rand/v2"
	"strings"
	"testing"
	"time"
)

// Scenarios of the volume domain on Arcane v3.2.1: the list filters and
// Arcane's own volumes, the refusals of delete and rename, the workspace
// that lists one folder per call and takes a manifest without a revision
// (baselineIndex guards a concurrent edit, a failed batch is rolled back),
// and the export of a volume as an upload session restored elsewhere.
// volume.prune is global and lives in zz_global_test.go only.

// volInternalLabel marks a volume as Arcane's own.
const volInternalLabel = "com.getarcaneapp.internal.resource"

// volName is a resource name of this domain's v3 scenarios, unique to the
// run and surface: mcpe2e-volume-<run>-<surface>-<label>.
func volName(t *T, label string) string {
	return fmt.Sprintf("mcpe2e-volume-%s-%s-%s", runID, t.Surface[:3], label)
}

// volImage makes sure the test image is on the shared daemon, pulling it
// only when it is missing: a pull refused by Docker Hub (rate limit) is
// excused as pv3Pull does it, and the scenario ends.
func volImage(t *T) bool {
	t.Helper()
	if pv3ImageID(t, "", "busybox", "1.37") != "" {
		return true
	}
	return pv3Pull(t.T, t, "", "busybox", "1.37", false)
}

// volCreate creates a volume labeled with the run (plus extra labels) and
// deletes it at the end of the scenario.
func volCreate(t *T, name string, extra map[string]any) {
	t.Helper()
	labels := map[string]any{"arcane-mcp-e2e": runID}
	maps.Copy(labels, extra)
	created := t.Must("volume.create", map[string]any{"name": name, "labels": labels})
	if Str(created, "name") != name || Str(created, "driver") != "local" {
		t.Fatalf("volume.create = %v", created)
	}
	t.Cleanup("volume.delete", map[string]any{"volumeName": name, "force": true})
}

// volMount creates (without starting) a busybox container that mounts vol
// at /data and returns its ID. A created container already holds the
// volume for Docker. It is deleted at the end of the scenario.
func volMount(t *T, label, vol string) string {
	t.Helper()
	created := t.Must("container.create", map[string]any{
		"name": volName(t, label), "image": testImage, "cmd": []any{"true"},
		"labels":  map[string]any{"arcane-mcp-e2e": runID},
		"volumes": []any{vol + ":/data"},
	})
	id := Str(created, "id")
	if id == "" {
		t.Fatalf("container.create returned no id: %v", created)
	}
	t.Cleanup("container.delete", map[string]any{"containerId": id, "force": true})
	return id
}

// volContainers returns the containers list of a usage answer.
func volContainers(u map[string]any) []any {
	list, _ := u["containers"].([]any)
	return list
}

// volListed reports whether volume.list with params lists name.
func volListed(t *T, name string, params map[string]any) bool {
	t.Helper()
	p := map[string]any{"limit": 100}
	maps.Copy(p, params)
	return FindItem(Items(t.Must("volume.list", p)), "name", name) != nil
}

// volExists reports whether volume.get finds name.
func volExists(t *T, name string) bool {
	t.Helper()
	return !t.Call("volume.get", map[string]any{"volumeName": name}, false).IsError
}

// volEntries returns the entries of a workspace_get answer by relativePath.
func volEntries(t *T, ws map[string]any) map[string]map[string]any {
	t.Helper()
	files, ok := ws["files"].([]any)
	if !ok {
		t.Fatalf("volume.workspace_get has no files list: %s", coreJSON(ws))
	}
	out := map[string]map[string]any{}
	for _, f := range files {
		if m, isMap := f.(map[string]any); isMap {
			out[Str(m, "relativePath")] = m
		}
	}
	return out
}

// volManifest renders the manifest volume.workspace_update takes.
func volManifest(t *T, changes ...map[string]any) string {
	t.Helper()
	b, err := json.Marshal(struct {
		FileChanges []map[string]any `json:"fileChanges"`
	}{changes})
	if err != nil {
		t.Fatalf("manifest: %v", err)
	}
	return string(b)
}

// volUpdate applies a confirmed workspace update and checks its answer: a
// message with the activityId, not the file tree.
func volUpdate(t *T, vol, manifest string, files []any) {
	t.Helper()
	params := map[string]any{"volumeName": vol, "manifest": manifest}
	if files != nil {
		params["files"] = files
	}
	got := t.MustConfirm("volume.workspace_update", params)
	if Str(got, "activityId") == "" {
		t.Fatalf("volume.workspace_update answered no activityId: %s", coreJSON(got))
	}
	if _, hasTree := got["files"]; hasTree {
		t.Fatalf("volume.workspace_update answered a file tree, v3.2.1 answers a message: %s", coreJSON(got))
	}
}

// volFileContent reads a file's content through the workspace.
func volFileContent(t *T, vol, path string) string {
	t.Helper()
	return Str(t.Must("volume.workspace_file_get", map[string]any{"volumeName": vol, "relativePath": path}), "content")
}

// TestVolumeV3_ListGetDelete checks volume.get and volume.usage with a
// stopped container that mounts the volume, the list filters (search,
// label, inUse, includeInternal) and counts, and the refusals of
// volume.delete: without confirm, while a container holds the volume, and
// for a volume of Arcane's own, which even its container's delete keeps.
func TestVolumeV3_ListGetDelete(t *testing.T) {
	EachSurface(t, func(t *T) {
		if !volImage(t) {
			return
		}
		used := volName(t, "used")
		free := volName(t, "free")
		internal := volName(t, "internal")
		volCreate(t, used, map[string]any{"mcpe2e-volume-role": "used"})
		volCreate(t, free, nil)

		if msg := t.MustFail("volume.create", map[string]any{"name": ""}, false); !strings.Contains(strings.ToLower(msg), "name") {
			t.Fatalf("volume.create with a blank name = %q", msg)
		}
		t.MustFail("volume.get", map[string]any{"volumeName": volName(t, "missing")}, false)
		ctr := volUsageGet(t, used, free)
		volFilters(t, used, free)
		volInternal(t, internal)
		volDeleteRefusals(t, used, ctr)
	})
}

// volUsageGet checks volume.usage on an unmounted volume and, through
// usage and get, the stopped container that mounts used, whose ID it
// returns.
func volUsageGet(t *T, used, free string) string {
	t.Helper()
	// usage before any workspace read: Arcane's browse helper would
	// count as a user.
	if u := t.Must("volume.usage", map[string]any{"volumeName": free}); u["inUse"] != false || len(volContainers(u)) != 0 {
		t.Fatalf("volume.usage of an unmounted volume = %s", coreJSON(u))
	}
	ctr := volMount(t, "ctr", used)
	if u := t.Must("volume.usage", map[string]any{"volumeName": used}); u["inUse"] != true || !strings.Contains(coreRaw(u), ctr) {
		t.Fatalf("volume.usage does not list the stopped container %s: %s", ctr, coreJSON(u))
	}
	got := t.Must("volume.get", map[string]any{"volumeName": used})
	if Str(got, "driver") != "local" || Str(got, "labels.mcpe2e-volume-role") != "used" || !strings.Contains(coreRaw(got["containers"]), ctr) {
		t.Fatalf("volume.get = %s", coreJSON(got))
	}
	return ctr
}

// volFilters checks the list filters (search, label, inUse) and counts.
func volFilters(t *T, used, free string) {
	t.Helper()

	// Filters: search, label (key=value and key), inUse.
	if !volListed(t, used, map[string]any{"search": used}) || volListed(t, free, map[string]any{"search": used}) {
		t.Fatalf("volume.list search=%s does not narrow to it", used)
	}
	if !volListed(t, used, map[string]any{"search": runID, "label": "mcpe2e-volume-role=used"}) ||
		volListed(t, used, map[string]any{"search": runID, "label": "mcpe2e-volume-role=other"}) ||
		volListed(t, free, map[string]any{"search": runID, "label": "mcpe2e-volume-role"}) {
		t.Fatal("volume.list label filter does not select by label")
	}
	if !volListed(t, free, map[string]any{"search": runID, "inUse": "false"}) || volListed(t, used, map[string]any{"search": runID, "inUse": "false"}) {
		t.Fatal("volume.list inUse=false is wrong")
	}
	if !volListed(t, used, map[string]any{"search": runID, "inUse": "true"}) {
		t.Fatal("volume.list inUse=true does not list the mounted volume")
	}
	// The list's counts ignore search, inUse and label: a search that
	// leaves one volume still counts used and free (and every other).
	narrowed := t.Must("volume.list", map[string]any{"search": used, "limit": 100})
	if n := len(Items(narrowed)); n != 1 || coreNum(narrowed, "counts.total") < 2 {
		t.Fatalf("volume.list search=%s: %d items, counts %v (want 1 item, total >= 2)", used, n, narrowed["counts"])
	}
	counts := t.Must("volume.counts", nil)
	if coreNum(counts, "inuse") < 1 || coreNum(counts, "unused") < 1 || coreNum(counts, "total") < coreNum(counts, "inuse")+coreNum(counts, "unused") {
		t.Fatalf("volume.counts = %v", counts)
	}
}

// volInternal checks a volume of Arcane's own (labeled internal): hidden
// from list and counts without includeInternal, refused by delete and
// rename, and kept by its container's delete.
func volInternal(t *T, internal string) {
	t.Helper()

	// Arcane's own volumes: hidden by default, refused by delete.
	t.Must("volume.create", map[string]any{"name": internal, "labels": map[string]any{"arcane-mcp-e2e": runID, volInternalLabel: "true"}})
	repo, tag, _ := strings.Cut(estateDind, ":")
	platformEnsureImage(t, repo, tag)
	// No Arcane route deletes it, so a failure before the removal below
	// would leave it on the estate: registered before the container that
	// mounts it, this runs after that container's cleanup and removes the
	// volume (-f: nothing to do when the scenario removed it already).
	t.T.Cleanup(func() {
		params := map[string]any{
			"name": volName(t, "irm-cleanup"), "image": estateDind,
			"entrypoint": []any{"docker", "volume", "rm", "-f", internal},
			"env":        []any{"DOCKER_HOST=unix:///var/run/docker.sock"},
			"hostConfig": map[string]any{"binds": []any{"/var/run/docker.sock:/var/run/docker.sock"}},
			"labels":     map[string]any{platformLabel: runID}, "autoRemove": true,
		}
		if res, err := t.caller.Call(context.Background(), "container.create", params, false); err != nil || res.IsError {
			t.Logf("could not remove Arcane's own volume %s: %v %v", internal, err, res)
		}
	})
	ictr := volMount(t, "ictr", internal)
	if volListed(t, internal, map[string]any{"search": internal}) || !volListed(t, internal, map[string]any{"search": internal, "includeInternal": true}) {
		t.Fatal("volume.list shows Arcane's own volume without includeInternal, or hides it with it")
	}
	before := t.Must("volume.counts", nil)
	withInternal := t.Must("volume.counts", map[string]any{"includeInternal": true})
	if coreNum(withInternal, "total") <= coreNum(before, "total") {
		t.Fatalf("volume.counts includeInternal=true %v does not count more than %v", withInternal, before)
	}
	t.MustFail("volume.delete", map[string]any{"volumeName": internal}, true)
	t.MustFail("volume.rename", map[string]any{"volumeName": internal, "name": internal + "-x"}, false)
	// Since Arcane v3.3.0 container.delete with volumes=true keeps Arcane's
	// own volumes (container/service.go DeleteContainer, isInternalVolume),
	// as the action's usage says, and no Arcane route deletes one: a
	// one-shot Docker CLI on the estate's daemon removes it afterwards.
	t.MustConfirm("container.delete", map[string]any{"containerId": ictr, "force": true, "volumes": true})
	if !volExists(t, internal) {
		t.Fatal("container.delete volumes=true removed Arcane's own volume, which Arcane keeps since v3.3.0")
	}
	platformRunLong(t, volName(t, "irm"), 2*time.Minute, map[string]any{
		"image":      estateDind,
		"entrypoint": []any{"docker", "volume", "rm", internal},
		"env":        []any{"DOCKER_HOST=unix:///var/run/docker.sock"},
		"hostConfig": map[string]any{"binds": []any{"/var/run/docker.sock:/var/run/docker.sock"}},
	})
	if volExists(t, internal) {
		t.Fatalf("Arcane's own volume %s is still there after docker volume rm", internal)
	}
}

// volDeleteRefusals deletes used after the refusals: without confirm (with
// the note) and while the stopped container ctr still holds it.
func volDeleteRefusals(t *T, used, ctr string) {
	t.Helper()

	// delete: refused without confirm (with the note), refused while a
	// stopped container still holds the volume, then done.
	msg := t.MustFail("volume.delete", map[string]any{"volumeName": used}, false)
	if !strings.Contains(msg, "backup policies") {
		t.Fatalf("unconfirmed volume.delete lacks its confirm note: %q", msg)
	}
	t.MustFail("volume.delete", map[string]any{"volumeName": used}, true)
	if !volExists(t, used) {
		t.Fatal("a refused volume.delete removed the volume")
	}
	t.MustConfirm("container.delete", map[string]any{"containerId": ctr, "force": true})
	t.MustConfirm("volume.delete", map[string]any{"volumeName": used})
	t.MustFail("volume.get", map[string]any{"volumeName": used}, false)
	if volListed(t, used, map[string]any{"search": used}) {
		t.Fatal("volume.list still lists the deleted volume")
	}
}

// TestVolumeV3_Workspace browses and edits a volume: one folder per
// workspace_get (no revision), binary files, baselineIndex against a
// concurrent edit, rename, move, and a failed batch rolled back whole.
func TestVolumeV3_Workspace(t *testing.T) {
	EachSurface(t, func(t *T) {
		vol := volName(t, "ws")
		volCreate(t, vol, nil)
		hello := "hello from " + vol + "\n"
		bin := []byte{0x7f, 'E', 'L', 'F', 0, 1, 2, 0, 0xff, 0xfe}

		manifest := volManifest(t,
			map[string]any{"operation": "create_folder", "relativePath": "sub"},
			map[string]any{"operation": "create_file", "relativePath": "sub/hello.txt", "uploadIndex": 0},
			map[string]any{"operation": "create_file", "relativePath": "blob.bin", "uploadIndex": 1},
		)
		files := []any{
			map[string]any{"filename": "hello.txt", "content": hello},
			map[string]any{"filename": "blob.bin", "contentBase64": base64.StdEncoding.EncodeToString(bin)},
		}
		msg := t.MustFail("volume.workspace_update", map[string]any{"volumeName": vol, "manifest": manifest, "files": files}, false)
		if !strings.Contains(msg, "overwrite or remove files") {
			t.Fatalf("unconfirmed volume.workspace_update lacks its confirm note: %q", msg)
		}
		volUpdate(t, vol, manifest, files)
		volWsBrowse(t, vol, hello, bin)
		volWsBaseline(t, vol, hello)
		volWsMoveRollback(t, vol)
	})
}

// volWsBrowse lists the volume one folder at a time and reads its text
// and binary files.
func volWsBrowse(t *T, vol, hello string, bin []byte) {
	t.Helper()
	// The root lists sub and blob.bin, not what is inside sub.
	root := t.Must("volume.workspace_get", map[string]any{"volumeName": vol})
	entries := volEntries(t, root)
	if e := entries["sub"]; e == nil || e["isDirectory"] != true {
		t.Fatalf("workspace root lacks the folder sub: %s", coreJSON(root))
	}
	if entries["blob.bin"] == nil || entries["sub/hello.txt"] != nil || root["fileTreeTruncated"] != false {
		t.Fatalf("workspace root is not one folder: %s", coreJSON(root))
	}
	sub := volEntries(t, t.Must("volume.workspace_get", map[string]any{"volumeName": vol, "path": "sub"}))
	if e := sub["sub/hello.txt"]; e == nil || e["isDirectory"] != false || int(coreNum(e, "size")) != len(hello) || len(sub) != 1 {
		t.Fatalf("workspace folder sub = %s", coreJSON(sub))
	}
	t.MustFail("volume.workspace_get", map[string]any{"volumeName": vol, "path": "nothere"}, false)
	t.MustFail("volume.workspace_get", map[string]any{"volumeName": vol, "path": "../etc"}, false)
	t.MustFail("volume.workspace_get", map[string]any{"volumeName": volName(t, "missing")}, false)

	// Reads: text inline, binary only through the download.
	if got := volFileContent(t, vol, "sub/hello.txt"); got != hello {
		t.Fatalf("volume.workspace_file_get = %q, want %q", got, hello)
	}
	b := t.Must("volume.workspace_file_get", map[string]any{"volumeName": vol, "relativePath": "blob.bin"})
	if Str(b, "readOnlyReason") != "binary" || Str(b, "content") != "" || b["editable"] != false {
		t.Fatalf("volume.workspace_file_get of a binary file = %s", coreJSON(b))
	}
	t.MustFail("volume.workspace_file_get", map[string]any{"volumeName": vol, "relativePath": "sub"}, false)
	if dl := coreDownloadText(t, "volume.workspace_file_download", map[string]any{"volumeName": vol, "relativePath": "blob.bin"}); !bytes.Equal([]byte(dl), bin) {
		t.Fatalf("volume.workspace_file_download of blob.bin = %x, want %x", dl, bin)
	}
	if dl := coreDownloadText(t, "volume.workspace_file_download", map[string]any{"volumeName": vol, "relativePath": "sub/hello.txt"}); dl != hello {
		t.Fatalf("volume.workspace_file_download = %q, want %q", dl, hello)
	}
}

// volWsBaseline updates sub/hello.txt against the right baseline, then
// is refused against a stale one, which leaves the file as it was.
func volWsBaseline(t *T, vol, hello string) {
	t.Helper()

	// baselineIndex: the right baseline updates, a stale one is refused
	// with the file left as it was.
	v2 := "second version\n"
	volUpdate(t, vol, volManifest(t, map[string]any{"operation": "update_file", "relativePath": "sub/hello.txt", "uploadIndex": 0, "baselineIndex": 1}),
		[]any{map[string]any{"content": v2}, map[string]any{"content": hello}})
	if got := volFileContent(t, vol, "sub/hello.txt"); got != v2 {
		t.Fatalf("after update_file the file holds %q, want %q", got, v2)
	}
	msg := t.MustFail("volume.workspace_update", map[string]any{
		"volumeName": vol,
		"manifest":   volManifest(t, map[string]any{"operation": "update_file", "relativePath": "sub/hello.txt", "uploadIndex": 0, "baselineIndex": 1}),
		"files":      []any{map[string]any{"content": "lost edit\n"}, map[string]any{"content": hello}},
	}, true)
	if !strings.Contains(msg, "409") && !strings.Contains(strings.ToLower(msg), "changed") {
		t.Fatalf("update_file against a stale baseline = %q, want a 409 conflict", msg)
	}
	if got := volFileContent(t, vol, "sub/hello.txt"); got != v2 {
		t.Fatalf("a refused update_file changed the file to %q", got)
	}
}

// volWsMoveRollback renames and moves files, checks that a failing batch
// is rolled back whole, and deletes a folder recursively.
func volWsMoveRollback(t *T, vol string) {
	t.Helper()

	// rename and move.
	volUpdate(t, vol, volManifest(t,
		map[string]any{"operation": "rename", "relativePath": "sub/hello.txt", "newName": "greeting.txt"},
		map[string]any{"operation": "create_folder", "relativePath": "dest"},
		map[string]any{"operation": "move", "relativePath": "blob.bin", "newParentPath": "dest"},
	), nil)
	sub := volEntries(t, t.Must("volume.workspace_get", map[string]any{"volumeName": vol, "path": "sub"}))
	if sub["sub/greeting.txt"] == nil || sub["sub/hello.txt"] != nil {
		t.Fatalf("rename did not take: %s", coreJSON(sub))
	}
	if dest := volEntries(t, t.Must("volume.workspace_get", map[string]any{"volumeName": vol, "path": "dest"})); dest["dest/blob.bin"] == nil {
		t.Fatalf("move did not take: %s", coreJSON(dest))
	}

	// A batch whose last change fails (non-empty folder without
	// recursive) is rolled back whole: the new file is not there.
	t.MustFail("volume.workspace_update", map[string]any{
		"volumeName": vol,
		"manifest": volManifest(t,
			map[string]any{"operation": "create_file", "relativePath": "rolled.txt", "uploadIndex": 0},
			map[string]any{"operation": "delete", "relativePath": "sub"},
		),
		"files": []any{map[string]any{"content": "x"}},
	}, true)
	root := t.Must("volume.workspace_get", map[string]any{"volumeName": vol})
	if entries := volEntries(t, root); entries["sub"] == nil || entries["rolled.txt"] != nil {
		t.Fatalf("a failed batch was not rolled back: %s", coreJSON(root))
	}
	volUpdate(t, vol, volManifest(t, map[string]any{"operation": "delete", "relativePath": "sub", "recursive": true}), nil)
	if entries := volEntries(t, t.Must("volume.workspace_get", map[string]any{"volumeName": vol})); entries["sub"] != nil || entries["dest"] == nil {
		t.Fatalf("recursive delete of sub: root = %v", entries)
	}
}

// TestVolumeV3_Rename renames a volume with data, after the refusals for
// the same name, a taken name, an unknown volume and a mounted volume.
func TestVolumeV3_Rename(t *testing.T) {
	EachSurface(t, func(t *T) {
		if !volImage(t) {
			return
		}
		src := volName(t, "src")
		taken := volName(t, "taken")
		renamed := volName(t, "renamed")
		volCreate(t, src, map[string]any{"mcpe2e-volume-role": "src"})
		volCreate(t, taken, nil)
		t.Cleanup("volume.delete", map[string]any{"volumeName": renamed, "force": true})
		data := "data of " + src + "\n"
		volUpdate(t, src, volManifest(t,
			map[string]any{"operation": "create_folder", "relativePath": "d"},
			map[string]any{"operation": "create_file", "relativePath": "d/data.txt", "uploadIndex": 0},
		), []any{map[string]any{"content": data}})

		t.MustFail("volume.rename", map[string]any{"volumeName": src, "name": src}, false)
		t.MustFail("volume.rename", map[string]any{"volumeName": src, "name": taken}, false)
		t.MustFail("volume.rename", map[string]any{"volumeName": volName(t, "missing"), "name": renamed}, false)
		ctr := volMount(t, "ctr", src)
		t.MustFail("volume.rename", map[string]any{"volumeName": src, "name": renamed}, false)
		if !volExists(t, src) || volExists(t, renamed) {
			t.Fatal("a refused volume.rename changed the volumes")
		}
		t.MustConfirm("container.delete", map[string]any{"containerId": ctr, "force": true})

		// The browse helper of the reads above is stopped by rename itself.
		t.Must("volume.rename", map[string]any{"volumeName": src, "name": renamed})
		t.Eventually(60*time.Second, "the renamed volume", func() bool { return volExists(t, renamed) })
		if got := t.Must("volume.get", map[string]any{"volumeName": renamed}); Str(got, "labels.mcpe2e-volume-role") != "src" {
			t.Fatalf("the renamed volume lost its labels: %s", coreJSON(got))
		}
		if got := volFileContent(t, renamed, "d/data.txt"); got != data {
			t.Fatalf("the renamed volume holds %q, want %q", got, data)
		}
		t.Eventually(30*time.Second, "the old volume name to disappear", func() bool { return !volExists(t, src) })
	})
}

// volAgent enrolls an agent environment of this test's own, as
// pv3RoomyAgent does (data and temporary directories on tmpfs, so the upload
// space check measures a nearly empty 1 GiB tmpfs instead of the shared
// host's disk), and a backup volume of its own: Arcane keeps its Rustic
// repository in the volume it mounts on /backups or, on the host network,
// in ARCANE_BACKUP_VOLUME_NAME (internal/backup/service.go StorageVolume).
// Left alone, it would open the daemon's arcane-backups, whose repository
// the estate's managers created with another password. Everything is removed
// when t ends, the agent image too when the daemon did not have it. It
// returns "" when pulling the image was excused (pv3Pull): the test ends.
func volAgent(t *testing.T) string {
	t.Helper()
	h := newT(t, "dynamic", Options{Env: Local})
	const repo = "ghcr.io/getarcaneapp/agent"
	if !pv3Pull(t, h, "", repo, estate.ArcaneVersion, true) {
		return ""
	}
	name := fmt.Sprintf("mcpe2e-volume-%s-agent", runID)
	port := 41000 + 2*rand.IntN(3000)
	env := h.Call("environment.create", map[string]any{"name": name}, false)
	envID := Str(env.Data, "id")
	if env.IsError || envID == "" {
		t.Fatalf("environment.create: %s", env.Text)
	}
	h.Cleanup("environment.delete", map[string]any{"environmentId": envID})
	snip := h.Call("environment.deployment_snippets", map[string]any{"environmentId": envID}, false)
	token := Str(snip.Data, "enrollmentToken")
	if snip.IsError || token == "" {
		t.Fatalf("environment.deployment_snippets: %s", snip.Text)
	}
	ctr := h.Call("container.create", map[string]any{
		"name":  name,
		"image": repo + ":" + estate.ArcaneVersion,
		"env": []any{
			"ARCANE_AGENT=true", "ARCANE_AGENT_TOKEN=" + token, "ARCANE_MANAGER_API_URL=http://arcane-a:3552",
			"ARCANE_ANALYTICS_ENABLED=false", "ARCANE_UPDATE_CHECK_ENABLED=false",
			"ARCANE_BACKUP_VOLUME_NAME=" + name + "-backups",
			// On the host network, ports of its own: other agents of the
			// suite (and of parallel runs) bind 3551 and 3552 there too.
			fmt.Sprintf("ARCANE_PORT=%d", port), fmt.Sprintf("ARCANE_ACTOR_PORT=%d", port+1),
		},
		"labels": map[string]any{"arcane-mcp-e2e": runID},
		"hostConfig": map[string]any{
			"networkMode": "host",
			"binds":       []any{"/var/run/docker.sock:/var/run/docker.sock"},
			"mounts": []any{
				map[string]any{"type": "tmpfs", "source": "", "target": "/app/data"},
				map[string]any{"type": "tmpfs", "source": "", "target": "/tmp"},
				map[string]any{"type": "volume", "source": name + "-backups", "target": "/backups"},
			},
		},
	}, false)
	ctrID := Str(ctr.Data, "id")
	if ctr.IsError || ctrID == "" {
		t.Fatalf("container.create (agent): %s", ctr.Text)
	}
	// volumes=true removes the /backups volume with the container.
	h.Cleanup("container.delete", map[string]any{"containerId": ctrID, "force": true, "volumes": true})
	deadline := time.Now().Add(90 * time.Second)
	for {
		got := h.Call("environment.get", map[string]any{"environmentId": envID}, false)
		if !got.IsError && Str(got.Data, "status") == "online" && Str(got.Data, "connected") == "true" {
			return envID
		}
		if time.Now().After(deadline) {
			logs := h.Call("container.logs", map[string]any{"containerId": ctrID, "tail": "30"}, false)
			t.Fatalf("the volume agent did not come online: %s\nagent logs: %s", got.Text, logs.Text)
		}
		time.Sleep(time.Second)
	}
}

// TestVolumeV3_Export packs a volume into an upload session and restores it
// into a second volume with volume_backup.upload. Arcane stages the archive
// only while 5% of the disk stays free (pkg/projects.FreeSpaceBudget), which
// the shared host often is not, so it runs on an agent of its own
// (volAgent) that manages the same daemon.
func TestVolumeV3_Export(t *testing.T) {
	envID := volAgent(t)
	if envID == "" {
		return
	}
	EachSurface(t, func(t *T) {
		src := volName(t, "exp")
		restored := volName(t, "restored")
		volCreate(t, src, nil)
		volCreate(t, restored, nil)
		// The restore leaves the agent's browse helper on restored: delete
		// it through the agent first, which stops that helper.
		t.Cleanup("volume.delete", pv3On(envID, map[string]any{"volumeName": restored, "force": true}))
		data := "data of " + src + "\n"
		volUpdate(t, src, volManifest(t,
			map[string]any{"operation": "create_folder", "relativePath": "d"},
			map[string]any{"operation": "create_file", "relativePath": "d/data.txt", "uploadIndex": 0},
		), []any{map[string]any{"content": data}})

		t.MustFail("volume.export", pv3On(envID, map[string]any{"volumeName": volName(t, "missing")}), false)
		exp := t.Must("volume.export", pv3On(envID, map[string]any{"volumeName": src}))
		uploadID := Str(exp, "id")
		if uploadID == "" || Str(exp, "kind") != "volume-backup" || Str(exp, "filename") != src+".tar.gz" || exp["complete"] != true {
			t.Fatalf("volume.export = %s", coreJSON(exp))
		}
		// Its file stays here: only project archives can be read back.
		upNotReadable(t, "upload.chunk_get", pv3On(envID, map[string]any{"kind": "volume-backup", "uploadId": uploadID, "index": 0}))
		// volume_backup.upload consumes the session.
		t.MustConfirm("volume_backup.upload", pv3On(envID, map[string]any{"volumeName": restored, "uploadId": uploadID}))
		t.Eventually(60*time.Second, "the exported data in "+restored, func() bool {
			res := t.Call("volume.workspace_file_get", pv3On(envID, map[string]any{"volumeName": restored, "relativePath": "d/data.txt"}), false)
			return !res.IsError && Str(res.Data, "content") == data
		})
	})
}
