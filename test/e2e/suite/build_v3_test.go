// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Scenarios of the build domain on Arcane v3.2.1: the build workspace, one
// file tree under the buildsDirectory setting (internal/build/children/
// workspace, pkg/workspace). Each surface run points buildsDirectory at a
// root of its own under coreBuildsParent (the default /builds does not exist
// in the estate and uid 65532 cannot create it), works in it and removes it
// at the end. TestCore_BuildWorkspaceAndImageRoundTrip (core_build_test.go)
// builds an image from the workspace and pins the rollback; these
// scenarios pin the tree, the reads, every kind of change and its refusals,
// the uploads, the per-change permissions and the proxy to an agent.

// bldRevision is the shape of fileTreeRevision, a hex SHA-256 digest.
var bldRevision = regexp.MustCompile(`^[0-9a-f]{64}$`)

// bldConfirmNote is part of build.workspace_update's ConfirmNote, which the
// refusal without confirm carries.
const bldConfirmNote = "a change that fails leaves the earlier ones applied"

// bldName is a resource name of this domain's v3 scenarios, unique to the
// run and surface: mcpe2e-build-<run>-<surface>-<label>.
func bldName(t *T, label string) string {
	return fmt.Sprintf("mcpe2e-build-%s-%s-%s", runID, t.Surface[:3], label)
}

// bldRoot points the environment's buildsDirectory at a root of its own and
// registers its removal (before coreWithSetting's restore runs). It returns
// the root's absolute path.
func bldRoot(t *T, label string) string {
	t.Helper()
	name := bldName(t, label)
	coreWithSetting(t, "buildsDirectory", coreBuildsParent+"/"+name)
	t.T.Cleanup(func() { bldDropRoot(t, name) })
	return coreBuildsParent + "/" + name
}

// bldDropRoot removes a root that bldRoot made: the setting moves to the
// parent for one recursive delete, retried on 409 while other scenarios'
// project files change the parent's revision. A failure is reported but
// does not stop the other cleanups.
func bldDropRoot(t *T, name string) {
	_, sc, _ := findSetting(t, "buildsDirectory")
	if res := t.Attempt(sc.update, settingUpdate("buildsDirectory", coreBuildsParent), false); res.IsError {
		t.Errorf("cleanup: buildsDirectory to %s: %s", coreBuildsParent, res.Text)
		return
	}
	var last string
	for range 5 {
		got := t.Attempt("build.workspace_get", nil, false)
		if got.IsError {
			last = got.Text
			continue
		}
		if FindItem(platformList(got.Data, "files"), "relativePath", name) == nil {
			return
		}
		res := t.Attempt("build.workspace_update", map[string]any{"manifest": coreJSON(map[string]any{
			"fileTreeRevision": Str(got.Data, "fileTreeRevision"),
			"fileChanges":      []any{map[string]any{"operation": "delete", "relativePath": name, "recursive": true}},
		})}, true)
		if !res.IsError {
			return
		}
		last = res.Text
		if statusOf(last) != 409 {
			break
		}
	}
	t.Errorf("cleanup: could not delete the builds root %s/%s: %s", coreBuildsParent, name, last)
}

// bldTree is build.workspace_get's answer: the entries by relativePath and
// the revision, after checking the answer's shape.
func bldTree(t *T, data map[string]any) (entries map[string]map[string]any, rev string) {
	t.Helper()
	rev = Str(data, "fileTreeRevision")
	if !bldRevision.MatchString(rev) {
		t.Fatalf("build workspace tree has fileTreeRevision %q: %s", rev, coreJSON(data))
	}
	entries = map[string]map[string]any{}
	for _, e := range platformList(data, "files") {
		entries[Str(e, "relativePath")] = e
	}
	return entries, rev
}

// bldGet reads the tree with build.workspace_get.
func bldGet(t *T) (entries map[string]map[string]any, rev string) {
	t.Helper()
	return bldTree(t, t.Must("build.workspace_get", nil))
}

// bldManifest is build.workspace_update's arguments for the changes at rev,
// with the file parts given (content strings, or []byte sent as
// contentBase64).
func bldManifest(rev string, changes []any, parts ...any) map[string]any {
	args := map[string]any{"manifest": coreJSON(map[string]any{"fileTreeRevision": rev, "fileChanges": changes})}
	if len(parts) > 0 {
		files := make([]any, 0, len(parts))
		for i, p := range parts {
			part := map[string]any{"filename": "part" + strconv.Itoa(i)}
			switch v := p.(type) {
			case []byte:
				part["contentBase64"] = base64.StdEncoding.EncodeToString(v)
			default:
				part["content"] = v
			}
			files = append(files, part)
		}
		args["files"] = files
	}
	return args
}

// bldApply applies the changes at the current revision and returns the
// answered tree.
func bldApply(t *T, changes []any, parts ...any) (entries map[string]map[string]any, rev string) {
	t.Helper()
	_, current := bldGet(t)
	return bldTree(t, t.MustConfirm("build.workspace_update", bldManifest(current, changes, parts...)))
}

// bldRefused applies the changes at the current revision and expects Arcane
// to refuse them with status (and want in the message, when given).
func bldRefused(t *T, status int, want string, changes []any, parts ...any) {
	t.Helper()
	_, rev := bldGet(t)
	msg := t.MustFail("build.workspace_update", bldManifest(rev, changes, parts...), true)
	if statusOf(msg) != status || !strings.Contains(msg, want) {
		t.Fatalf("build.workspace_update %s = %s, want HTTP %d with %q", coreJSON(changes), msg, status, want)
	}
}

// bldChange is one file change of a manifest, with extra fields given as
// name, value pairs.
func bldChange(op, rel string, kv ...any) map[string]any {
	c := map[string]any{"operation": op, "relativePath": rel}
	for i := 0; i+1 < len(kv); i += 2 {
		if k, ok := kv[i].(string); ok {
			c[k] = kv[i+1]
		}
	}
	return c
}

// bldContent is build.workspace_file_get's content of rel.
func bldContent(t *T, rel string) string {
	t.Helper()
	return Str(t.Must("build.workspace_file_get", map[string]any{"relativePath": rel}), "content")
}

// TestBuild_WorkspaceOnV3 runs every build workspace action on its own
// root: the empty tree, the refusal without confirm, a manifest that writes
// text, binary and empty files, the reads of each, the revision's scope,
// every change kind with its refusals, the folders the walk leaves out, the
// uploads and their session errors, a file over the read limit, and the
// per-change permissions of a user with a role.
func TestBuild_WorkspaceOnV3(t *testing.T) {
	EachSurface(t, func(t *T) {
		root := bldRoot(t, "root")
		empty := bldEmpty(t)
		bldRefusal(t, empty)
		bldCreate(t, root, empty)
		bldReads(t)
		bldRevisionScope(t, empty)
		bldRenameMove(t)
		bldSkipped(t)
		bldDeleteFolder(t)
		bldUploads(t)
		bldTooLarge(t)
		bldPermissions(t)
	})
}

// bldEmpty checks the new root's tree: no entries, a revision, not
// truncated. It returns the revision.
func bldEmpty(t *T) string {
	t.Helper()
	data := t.Must("build.workspace_get", nil)
	entries, rev := bldTree(t, data)
	if len(entries) != 0 || data["fileTreeTruncated"] == true {
		t.Fatalf("build.workspace_get on a new root = %s", coreJSON(data))
	}
	return rev
}

// bldRefusal checks that build.workspace_update without confirm is refused
// with its ConfirmNote and changes nothing.
func bldRefusal(t *T, empty string) {
	t.Helper()
	args := bldManifest(empty, []any{bldChange("create_folder", "refused")})
	msg := t.MustFail("build.workspace_update", args, false)
	if !strings.Contains(msg, "build.workspace_update is destructive") || !strings.Contains(msg, bldConfirmNote) {
		t.Fatalf("build.workspace_update without confirm: %s", msg)
	}
	if entries, rev := bldGet(t); len(entries) != 0 || rev != empty {
		t.Fatalf("build.workspace_update without confirm changed the tree: %v", entries)
	}
}

// bldBinary is a binary file's content: NUL bytes make it binary for Arcane.
var bldBinary = []byte{0x00, 0x01, 0x02, 'b', 'i', 'n', 0x00, 0xff}

// bldCreate writes a folder, a text file, a binary file in a folder the
// change makes, and an empty file in one manifest, and checks the answered
// tree: a new revision, absolute paths under root, sizes, directories first.
func bldCreate(t *T, root, empty string) {
	t.Helper()
	entries, rev := bldApply(t, []any{
		bldChange("create_folder", "ctx"),
		bldChange("create_file", "ctx/a.txt", "uploadIndex", 0),
		bldChange("create_file", "ctx/sub/bin.dat", "uploadIndex", 1),
		bldChange("create_file", "ctx/empty.txt", "uploadIndex", 2),
	}, "alpha\n", bldBinary, "")
	if rev == empty {
		t.Fatalf("build.workspace_update kept the empty tree's revision %s", rev)
	}
	for rel, want := range map[string]struct {
		dir  bool
		size int
	}{"ctx": {true, 0}, "ctx/sub": {true, 0}, "ctx/a.txt": {false, 6}, "ctx/sub/bin.dat": {false, len(bldBinary)}, "ctx/empty.txt": {false, 0}} {
		e := entries[rel]
		if e == nil || (e["isDirectory"] == true) != want.dir || coreNum(e, "size") != float64(want.size) || Str(e, "path") != root+"/"+rel {
			t.Fatalf("build.workspace_update tree entry %s = %s, want dir=%v size=%d under %s", rel, coreJSON(e), want.dir, want.size, root)
		}
	}
	// Directories come first, then the files.
	seenFile := false
	for _, e := range platformList(t.Must("build.workspace_get", nil), "files") {
		if e["isDirectory"] != true {
			seenFile = true
		} else if seenFile {
			t.Fatalf("build.workspace_get lists folder %s after a file", Str(e, "relativePath"))
		}
	}
}

// bldReads checks build.workspace_file_get and build.workspace_file_download
// on the text, binary and empty files, and the path refusals.
func bldReads(t *T) {
	t.Helper()
	txt := t.Must("build.workspace_file_get", map[string]any{"relativePath": "ctx/a.txt"})
	if Str(txt, "content") != "alpha\n" || txt["editable"] != true || Str(txt, "readOnlyReason") != "" ||
		!strings.HasPrefix(Str(txt, "mimeType"), "text/plain") || Str(txt, "name") != "a.txt" {
		t.Fatalf("build.workspace_file_get of a text file = %s", coreJSON(txt))
	}
	bin := t.Must("build.workspace_file_get", map[string]any{"relativePath": "ctx/sub/bin.dat"})
	if _, has := bin["content"]; (has && Str(bin, "content") != "") || Str(bin, "readOnlyReason") != "binary" ||
		bin["editable"] == true || Str(bin, "mimeType") == "" {
		t.Fatalf("build.workspace_file_get of a binary file = %s", coreJSON(bin))
	}

	dl := t.Must("build.workspace_file_download", map[string]any{"relativePath": "ctx/a.txt"})
	if Str(dl, "content") != "alpha\n" || Str(dl, "filename") != "a.txt" || dl["truncated"] == true {
		t.Fatalf("build.workspace_file_download of a text file = %s", coreJSON(dl))
	}
	blob, meta := coreBlob(t, "build.workspace_file_download", map[string]any{"relativePath": "ctx/sub/bin.dat"})
	if !bytes.Equal(blob, bldBinary) || meta["encoding"] != "base64" || Str(meta, "filename") != "bin.dat" {
		t.Fatalf("build.workspace_file_download of a binary file = %v (%x)", meta, blob)
	}
	if e := t.Must("build.workspace_file_download", map[string]any{"relativePath": "ctx/empty.txt"}); Str(e, "status") != "ok" || e["content"] != nil {
		t.Fatalf("build.workspace_file_download of an empty file = %s", coreJSON(e))
	}

	for _, rel := range []string{"/etc/passwd", "../outside.txt"} {
		mustFailWithStatus(t, "build.workspace_file_get", map[string]any{"relativePath": rel}, false, 403)
		mustFailWithStatus(t, "build.workspace_file_download", map[string]any{"relativePath": rel}, false, 403)
	}
}

// bldRevisionScope checks what the revision covers and the manifest's
// refusals: a content edit keeps the revision, update_file with a matching
// baseline goes and with another one is refused, and a stale or empty
// revision, no changes, an unknown operation and an existing path are
// refused before or without changing anything.
func bldRevisionScope(t *T, empty string) {
	t.Helper()
	before, rev := bldGet(t)
	_, after := bldApply(t, []any{bldChange("update_file", "ctx/a.txt", "uploadIndex", 0, "baselineIndex", 1)}, "beta\n", "alpha\n")
	if after != rev {
		t.Fatalf("a content edit changed fileTreeRevision from %s to %s", rev, after)
	}
	if got := bldContent(t, "ctx/a.txt"); got != "beta\n" {
		t.Fatalf("ctx/a.txt after update_file = %q", got)
	}
	bldRefused(t, 409, "changed since it was loaded", []any{bldChange("update_file", "ctx/a.txt", "uploadIndex", 0, "baselineIndex", 1)}, "gamma\n", "alpha\n")
	if got := bldContent(t, "ctx/a.txt"); got != "beta\n" {
		t.Fatalf("a refused update_file changed ctx/a.txt to %q", got)
	}
	bldRefused(t, 400, "not found", []any{bldChange("update_file", "ctx/missing.txt", "uploadIndex", 0)}, "x")
	bldRefused(t, 409, "", []any{bldChange("create_file", "ctx/a.txt", "uploadIndex", 0)}, "x")
	bldRefused(t, 409, "", []any{bldChange("create_folder", "ctx/sub")})
	bldRefused(t, 400, "unsupported build workspace operation", []any{bldChange("chmod", "ctx/a.txt")})
	bldRefused(t, 400, "", []any{bldChange("create_folder", "unused")}, "never used")
	bldRefused(t, 400, "", []any{bldChange("create_file", "ctx/out-of-range.txt", "uploadIndex", 3)}, "x")

	stale := bldManifest(empty, []any{bldChange("create_folder", "stale")})
	mustFailWithStatus(t, "build.workspace_update", stale, true, 409)
	mustFailWithStatus(t, "build.workspace_update", bldManifest("", []any{bldChange("create_folder", "norev")}), true, 400)
	mustFailWithStatus(t, "build.workspace_update", bldManifest(rev, []any{}), true, 400)

	if now, nowRev := bldGet(t); nowRev != rev || len(now) != len(before) {
		t.Fatalf("refused manifests changed the tree: %d entries at %s, was %d at %s", len(now), nowRev, len(before), rev)
	}
}

// bldRenameMove checks rename and move and their refusals.
func bldRenameMove(t *T) {
	t.Helper()
	entries, _ := bldApply(t, []any{bldChange("rename", "ctx/a.txt", "newName", "renamed.txt")})
	if entries["ctx/renamed.txt"] == nil || entries["ctx/a.txt"] != nil {
		t.Fatalf("rename left the tree %v", bldKeys(entries))
	}
	bldRefused(t, 400, "already exists", []any{bldChange("rename", "ctx/renamed.txt", "newName", "empty.txt")})

	entries, _ = bldApply(t, []any{bldChange("move", "ctx/renamed.txt", "newParentPath", "ctx/sub")})
	if entries["ctx/sub/renamed.txt"] == nil || entries["ctx/renamed.txt"] != nil {
		t.Fatalf("move into ctx/sub left the tree %v", bldKeys(entries))
	}
	entries, _ = bldApply(t, []any{bldChange("move", "ctx/sub/renamed.txt", "newParentPath", "")})
	if entries["renamed.txt"] == nil || entries["ctx/sub/renamed.txt"] != nil {
		t.Fatalf("move to the root left the tree %v", bldKeys(entries))
	}
	if got := bldContent(t, "renamed.txt"); got != "beta\n" {
		t.Fatalf("renamed.txt after rename and moves = %q", got)
	}
	bldApply(t, []any{bldChange("create_file", "ctx/renamed.txt", "uploadIndex", 0)}, "second\n")
	bldRefused(t, 400, "already exists", []any{bldChange("move", "ctx/renamed.txt", "newParentPath", "")})
	bldRefused(t, 400, "into itself", []any{bldChange("move", "ctx", "newParentPath", "ctx/sub")})
}

// bldKeys lists a tree's relativePaths, for messages.
func bldKeys(entries map[string]map[string]any) []string {
	keys := make([]string, 0, len(entries))
	for k := range entries {
		keys = append(keys, k)
	}
	return keys
}

// bldSkipped checks the folders the walk leaves out: one named in
// projectScanSkipDirs (node_modules) with its content, without changing the
// revision, and a file deeper than projectWorkspaceMaxDepth.
func bldSkipped(t *T) {
	t.Helper()
	_, rev := bldGet(t)
	entries, after := bldApply(t, []any{bldChange("create_file", "node_modules/dep/index.js", "uploadIndex", 0)}, "module.exports = 1\n")
	for rel := range entries {
		if strings.HasPrefix(rel, "node_modules") {
			t.Fatalf("build.workspace_get lists %s inside a skipped folder", rel)
		}
	}
	if after != rev {
		t.Fatalf("a change inside node_modules changed fileTreeRevision from %s to %s", rev, after)
	}
	if got := bldContent(t, "node_modules/dep/index.js"); got != "module.exports = 1\n" {
		t.Fatalf("a file in a skipped folder reads %q", got)
	}

	depthValue, _ := coreSetting(t, "projectWorkspaceMaxDepth")
	depth, err := strconv.Atoi(depthValue)
	if err != nil || depth < 1 || depth > 40 {
		t.Logf("projectWorkspaceMaxDepth = %q: the depth check needs a small positive value", depthValue)
		return
	}
	dirs := make([]string, depth)
	for i := range dirs {
		dirs[i] = "d" + strconv.Itoa(i)
	}
	parent := strings.Join(dirs, "/")
	entries, _ = bldApply(t, []any{bldChange("create_file", parent+"/deep.txt", "uploadIndex", 0)}, "deep\n")
	if entries[parent] == nil || entries[parent+"/deep.txt"] != nil {
		t.Fatalf("with projectWorkspaceMaxDepth %d: folder at depth %d listed %v, file below it listed %v",
			depth, depth, entries[parent] != nil, entries[parent+"/deep.txt"] != nil)
	}
	if got := bldContent(t, parent+"/deep.txt"); got != "deep\n" {
		t.Fatalf("the file below projectWorkspaceMaxDepth reads %q", got)
	}
}

// bldDeleteFolder checks that a non-empty folder needs recursive.
func bldDeleteFolder(t *T) {
	t.Helper()
	bldRefused(t, 400, "folder is not empty", []any{bldChange("delete", "ctx/sub")})
	if entries, _ := bldGet(t); entries["ctx/sub/bin.dat"] == nil {
		t.Fatalf("a refused delete removed ctx/sub/bin.dat")
	}
	entries, _ := bldApply(t, []any{bldChange("delete", "ctx/sub", "recursive", true), bldChange("delete", "ctx/empty.txt")})
	for _, rel := range []string{"ctx/sub", "ctx/sub/bin.dat", "ctx/empty.txt"} {
		if entries[rel] != nil {
			t.Fatalf("delete left %s", rel)
		}
	}
	if entries["ctx"] == nil {
		t.Fatalf("delete of ctx/sub removed ctx")
	}
}

// bldUploads checks build.workspace_upload: missing folders are made, the
// root is the default, a second upload of a name replaces the file, and the
// session errors (used, another kind, incomplete, a bad parentPath that
// still uses the session up).
func bldUploads(t *T) {
	t.Helper()
	up := coreUpload(t, "build-workspace", "up.txt", []byte("one\n"))
	entries, _ := bldTree(t, t.Must("build.workspace_upload", map[string]any{"uploadId": up, "parentPath": "new/deeper"}))
	if entries["new"] == nil || entries["new/deeper"] == nil || entries["new/deeper/up.txt"] == nil {
		t.Fatalf("build.workspace_upload into new/deeper left the tree %v", bldKeys(entries))
	}
	mustFailWithStatus(t, "build.workspace_upload", map[string]any{"uploadId": up, "parentPath": "new"}, false, 404)

	again := coreUpload(t, "build-workspace", "up.txt", []byte("two\n"))
	t.Must("build.workspace_upload", map[string]any{"uploadId": again, "parentPath": "new/deeper"})
	if got := bldContent(t, "new/deeper/up.txt"); got != "two\n" {
		t.Fatalf("a second upload of up.txt left %q", got)
	}

	top := coreUpload(t, "build-workspace", "top.txt", []byte("top\n"))
	if atRoot, _ := bldTree(t, t.Must("build.workspace_upload", map[string]any{"uploadId": top})); atRoot["top.txt"] == nil {
		t.Fatalf("build.workspace_upload without parentPath left the tree %v", bldKeys(atRoot))
	}

	other := coreUpload(t, "image", "other.tar", []byte("not an image"))
	t.Cleanup("upload.session_delete", map[string]any{"kind": "image", "uploadId": other})
	mustFailWithStatus(t, "build.workspace_upload", map[string]any{"uploadId": other}, false, 400)

	sess := t.Must("upload.session_create", map[string]any{"kind": "build-workspace", "filename": "partial.txt", "size": 10})
	partial := Str(sess, "id")
	t.Cleanup("upload.session_delete", map[string]any{"kind": "build-workspace", "uploadId": partial})
	mustFailWithStatus(t, "build.workspace_upload", map[string]any{"uploadId": partial}, false, 409)

	for _, parent := range []string{"../outside", "/abs"} {
		bad := coreUpload(t, "build-workspace", "bad.txt", []byte("bad\n"))
		mustFailWithStatus(t, "build.workspace_upload", map[string]any{"uploadId": bad, "parentPath": parent}, false, 403)
		mustFailWithStatus(t, "build.workspace_upload", map[string]any{"uploadId": bad}, false, 404)
	}
}

// bldTooLarge uploads a text file one byte over projectWorkspaceMaxFileSizeMb
// in 1 MiB chunks: the upload takes it (no workspace size limit there), the
// tree marks it too_large, and build.workspace_file_get answers too_large
// without content or mimeType.
func bldTooLarge(t *T) {
	t.Helper()
	mbValue, _ := coreSetting(t, "projectWorkspaceMaxFileSizeMb")
	mb, err := strconv.Atoi(mbValue)
	if err != nil || mb < 1 || mb > 16 {
		t.Logf("projectWorkspaceMaxFileSizeMb = %q: the too_large check needs at most 16 MiB", mbValue)
		return
	}
	data := bytes.Repeat([]byte("0123456789abcdef"), mb<<16)
	data = append(data, '\n')
	const chunk = 1 << 20
	sess := t.Must("upload.session_create", map[string]any{
		"kind": "build-workspace", "filename": "large.txt", "size": len(data), "chunkSize": chunk,
	})
	id := Str(sess, "id")
	for i, off := 0, 0; off < len(data); i, off = i+1, off+chunk {
		t.Must("upload.chunk_put", map[string]any{
			"kind": "build-workspace", "uploadId": id, "index": i,
			"contentBase64": base64.StdEncoding.EncodeToString(data[off:min(off+chunk, len(data))]),
		})
	}
	entries, _ := bldTree(t, t.Must("build.workspace_upload", map[string]any{"uploadId": id, "parentPath": "big"}))
	if e := entries["big/large.txt"]; e == nil || coreNum(e, "size") != float64(len(data)) || Str(e, "readOnlyReason") != "too_large" {
		t.Fatalf("build.workspace_upload of %d bytes: entry %s", len(data), coreJSON(e))
	}
	got := t.Must("build.workspace_file_get", map[string]any{"relativePath": "big/large.txt"})
	if Str(got, "readOnlyReason") != "too_large" || Str(got, "content") != "" || Str(got, "mimeType") != "" || got["editable"] == true {
		t.Fatalf("build.workspace_file_get of a file over %d MiB = %s", mb, bldShort(got))
	}
	// Arcane v3.5.0 keeps the content an update_file replaces, to undo it,
	// and refuses one over the limit (#5869).
	bldRefused(t, 400, "replace big/large.txt", []any{bldChange("update_file", "big/large.txt", "uploadIndex", 0)}, "small\n")
	// No build.workspace_file_download of it here: cut at the harness's 8 MiB
	// download cap, the text answer (content in the text and in the
	// structured content) exceeds the SDK client's 16 MiB stdio frame.
	bldApply(t, []any{bldChange("delete", "big", "recursive", true)})
}

// bldShort is a JSON rendering cut for messages.
func bldShort(v any) string {
	s := coreJSON(v)
	if len(s) > 400 {
		s = s[:400] + "..."
	}
	return s
}

// bldPermissions checks the per-change permissions of build.workspace_update
// (authz.BuildWorkspaceConditions) with a user whose role grants
// build-workspaces list, read and create but not delete: create_folder and
// an upload go, delete and rename (which needs create and delete) are
// refused with 403 and change nothing.
func bldPermissions(t *T) {
	t.Helper()
	role := t.Must("role.create", map[string]any{"name": bldName(t, "role"), "permissions": []any{
		"build-workspaces:list", "build-workspaces:read", "build-workspaces:create",
	}})
	roleID := Str(role, "id")
	if roleID == "" {
		t.Fatalf("role.create = %v", role)
	}
	t.Cleanup("role.delete", map[string]any{"id": roleID})
	u := identityNewUser(t, "build-user")
	t.MustConfirm("role.user_assignments_set", map[string]any{"userId": u.ID, "assignments": []any{map[string]any{
		"roleId": roleID, "environmentId": t.EnvID(),
	}}})
	as := identitySession(t, u)

	var rev string
	t.Eventually(15*time.Second, "the role's grant to list the build workspace", func() bool {
		res := as.Attempt("build.workspace_get", nil, false)
		rev = Str(res.Data, "fileTreeRevision")
		return !res.IsError && rev != ""
	})
	entries, _ := bldTree(t, as.MustConfirm("build.workspace_update", bldManifest(rev, []any{bldChange("create_folder", "byrole")})))
	if entries["byrole"] == nil {
		t.Fatalf("create_folder by a user with build-workspaces:create left the tree %v", bldKeys(entries))
	}
	_, rev = bldTree(t, as.Must("build.workspace_get", nil))
	for _, c := range []map[string]any{bldChange("delete", "byrole"), bldChange("rename", "byrole", "newName", "renamed-byrole")} {
		msg := as.MustFail("build.workspace_update", bldManifest(rev, []any{c}), true)
		if statusOf(msg) != 403 || !strings.Contains(msg, "insufficient permissions") {
			t.Fatalf("%s by a user without build-workspaces:delete = %s", c["operation"], msg)
		}
	}
	up := coreUpload(as, "build-workspace", "role.txt", []byte("by role\n"))
	if uploaded, _ := bldTree(t, as.Must("build.workspace_upload", map[string]any{"uploadId": up, "parentPath": "byrole"})); uploaded["byrole/role.txt"] == nil {
		t.Fatalf("build.workspace_upload by a user with build-workspaces:create left the tree %v", bldKeys(uploaded))
	}
	if after, _ := bldGet(t); after["byrole"] == nil || after["renamed-byrole"] != nil {
		t.Fatalf("refused changes altered the tree: %v", bldKeys(after))
	}
	t.MustConfirm("role.user_assignments_set", map[string]any{"userId": u.ID, "assignments": []any{}})
}

// TestBuild_WorkspaceOnAgent runs the build workspace on the agent
// environment, where Arcane proxies every route to the agent
// (/api/agents/{id}/builds/workspace), which keeps its own buildsDirectory
// setting and filesystem: a manifest, an upload, the reads and a delete on a
// root of its own there.
func TestBuild_WorkspaceOnAgent(t *testing.T) {
	EachSurfaceWith(t, Options{Env: Agent}, func(t *T) {
		root := bldRoot(t, "agent-root")
		entries, _ := bldApply(t, []any{
			bldChange("create_folder", "ctx"),
			bldChange("create_file", "ctx/Dockerfile", "uploadIndex", 0),
		}, "FROM scratch\n")
		if e := entries["ctx/Dockerfile"]; e == nil || Str(e, "path") != root+"/ctx/Dockerfile" {
			t.Fatalf("build.workspace_update on the agent: %s", coreJSON(entries))
		}
		up := coreUpload(t, "build-workspace", "hello.txt", []byte("hello agent\n"))
		if uploaded, _ := bldTree(t, t.Must("build.workspace_upload", map[string]any{"uploadId": up, "parentPath": "ctx"})); uploaded["ctx/hello.txt"] == nil {
			t.Fatalf("build.workspace_upload on the agent left the tree %v", bldKeys(uploaded))
		}
		if got := bldContent(t, "ctx/Dockerfile"); got != "FROM scratch\n" {
			t.Fatalf("build.workspace_file_get on the agent = %q", got)
		}
		if dl := t.Must("build.workspace_file_download", map[string]any{"relativePath": "ctx/hello.txt"}); Str(dl, "content") != "hello agent\n" {
			t.Fatalf("build.workspace_file_download on the agent = %s", coreJSON(dl))
		}
		if left, _ := bldApply(t, []any{bldChange("delete", "ctx", "recursive", true)}); len(left) != 0 {
			t.Fatalf("delete on the agent left %v", bldKeys(left))
		}
	})
}
