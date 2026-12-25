// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"archive/tar"
	"bytes"
	"io"
	"strings"
	"testing"
)

// coreBuildsParent holds the scenario's builds workspace roots. The default
// /builds does not exist in the estate's manager and uid 65532 cannot create
// it (500 failed to ensure builds directory), and Arcane v3 refuses a root
// under /app/data as overlapping its data directory (400). The projects
// volume's root is owned by 65532 (docker-compose.yml, init-projects) and
// lies outside every Arcane process's projects directory.
const coreBuildsParent = "/e2e-projects"

// TestCore_BuildWorkspaceAndImageRoundTrip points the buildsDirectory
// setting at a root of its own, creates a build context in the build
// workspace (a folder through the workspace manifest, files through chunked
// uploads, the tree, a file read and a download), builds an image from it
// with the folder entry's path as contextDir, inspects the build record,
// exports the image, deletes it, uploads the export back, removes the
// workspace folder and finally the root itself.
func TestCore_BuildWorkspaceAndImageRoundTrip(t *testing.T) {
	EachSurface(t, func(t *T) {
		root := t.Name("build-ws")
		coreWithSetting(t, "buildsDirectory", coreBuildsParent+"/"+root)
		// The root goes even when a step fails before coreBuildRemoveRoot,
		// before coreWithSetting's restore (cleanups run last in first out).
		// After a passing run it is already gone and the cleanup only checks.
		t.T.Cleanup(func() { bldDropRoot(t, root) })
		dir := coreBuildWorkspace(t)
		tag := t.Name("build-img") + ":v1"
		imgID := coreBuildImage(t, coreBuildContext(t, coreBuildsParent+"/"+root, dir), tag)
		coreBuildRecord(t, tag)
		coreBuildExportRoundTrip(t, tag, imgID)

		coreBuildWorkspaceErrors(t, dir)
		coreBuildRollback(t, dir)

		// Remove the workspace folder.
		coreBuildChange(t, map[string]any{"operation": "delete", "relativePath": dir, "recursive": true})
		if FindItem(coreBuildFiles(t), "relativePath", dir) != nil {
			t.Fatalf("build.workspace_update delete left %s", dir)
		}
		coreBuildRemoveRoot(t, root)
	})
}

// coreBuildContext returns the path field of the folder dir in the build
// workspace tree, which image.build takes as contextDir, after checking
// that it is the absolute path under root.
func coreBuildContext(t *T, root, dir string) string {
	t.Helper()
	entry := FindItem(coreBuildFiles(t), "relativePath", dir)
	if entry == nil || entry["isDirectory"] != true {
		t.Fatalf("build.workspace_get has no folder %s", dir)
	}
	if p := Str(entry, "path"); p != root+"/"+dir {
		t.Fatalf("build.workspace_get path of %s = %q, want %q", dir, p, root+"/"+dir)
	}
	return Str(entry, "path")
}

// coreBuildRemoveRoot removes the scenario's own builds root, which Arcane
// created and which no build action can delete from inside (the workspace
// root cannot be modified): the setting moves to the parent for one delete,
// retried while other scenarios' project files change the parent's
// revision, and coreWithSetting's cleanup restores it afterwards.
func coreBuildRemoveRoot(t *T, root string) {
	t.Helper()
	_, sc, _ := findSetting(t, "buildsDirectory")
	t.Must(sc.update, settingUpdate("buildsDirectory", coreBuildsParent))
	manifest := func() map[string]any {
		rev := Str(t.Must("build.workspace_get", nil), "fileTreeRevision")
		return map[string]any{"manifest": coreJSON(map[string]any{"fileTreeRevision": rev, "fileChanges": []any{
			map[string]any{"operation": "delete", "relativePath": root, "recursive": true},
		}})}
	}
	var last string
	for range 5 {
		res := t.Attempt("build.workspace_update", manifest(), true)
		if !res.IsError {
			return
		}
		if last = res.Text; statusOf(last) != 409 {
			break
		}
	}
	t.Fatalf("build.workspace_update could not delete the builds root %s/%s: %s", coreBuildsParent, root, last)
}

// coreBuildFiles is the build workspace's file tree (build.workspace_get).
func coreBuildFiles(t *T) []map[string]any {
	return platformList(t.Must("build.workspace_get", nil), "files")
}

// coreBuildChange applies one file change to the build workspace at its
// current revision (build.workspace_update, destructive).
func coreBuildChange(t *T, change map[string]any) {
	rev := Str(t.Must("build.workspace_get", nil), "fileTreeRevision")
	manifest := coreJSON(map[string]any{"fileTreeRevision": rev, "fileChanges": []any{change}})
	t.MustConfirm("build.workspace_update", map[string]any{"manifest": manifest})
}

// coreBuildWorkspace creates a build context folder in the build workspace
// (a create_folder change, chunked uploads), reads it back, and returns its
// relativePath.
func coreBuildWorkspace(t *T) string {
	dir := t.Name("build-ctx")
	coreBuildChange(t, map[string]any{"operation": "create_folder", "relativePath": dir})

	dockerfile := "FROM scratch\nCOPY hello.txt /hello.txt\nLABEL org.arcane-mcp.e2e=" + runID + "\n"
	hello := "hello from " + dir + "\n"
	for name, content := range map[string]string{"Dockerfile": dockerfile, "hello.txt": hello} {
		up := coreUpload(t, "build-workspace", name, []byte(content))
		// The answer is the new tree, as build.workspace_get returns it.
		tree := t.Must("build.workspace_upload", map[string]any{"uploadId": up, "parentPath": dir})
		if FindItem(platformList(tree, "files"), "relativePath", dir+"/"+name) == nil || Str(tree, "fileTreeRevision") == "" {
			t.Fatalf("build.workspace_upload %s answered no tree holding it: %s", name, coreJSON(tree))
		}
	}

	files := coreBuildFiles(t)
	for _, want := range []string{dir, dir + "/Dockerfile", dir + "/hello.txt"} {
		if FindItem(files, "relativePath", want) == nil {
			t.Fatalf("build.workspace_get does not list %s: %s", want, coreJSON(files))
		}
	}
	got := t.Must("build.workspace_file_get", map[string]any{"relativePath": dir + "/Dockerfile"})
	if Str(got, "content") != dockerfile {
		t.Fatalf("build.workspace_file_get Dockerfile = %s", coreJSON(got))
	}
	if dl := t.Must("build.workspace_file_download", map[string]any{"relativePath": dir + "/hello.txt"}); Str(dl, "content") != hello {
		t.Fatalf("build.workspace_file_download hello.txt = %s", coreJSON(dl))
	}
	return dir
}

// coreBuildWorkspaceErrors pins the client errors of the build workspace
// reads: a missing file 404 and a directory read as a file 400.
func coreBuildWorkspaceErrors(t *T, dir string) {
	for _, c := range []struct {
		id     string
		params map[string]any
		code   int
	}{
		{"build.workspace_file_get", map[string]any{"relativePath": dir + "/missing.txt"}, 404},
		{"build.workspace_file_get", map[string]any{"relativePath": dir}, 400},
		{"build.workspace_file_download", map[string]any{"relativePath": dir}, 400},
	} {
		destructive := false
		if s, ok := catalog.Lookup(c.id); ok {
			destructive = s.Destructive
		}
		mustFailWithStatus(t, c.id, c.params, destructive, c.code)
	}
}

// coreBuildRollback pins that Arcane v3.5.0 undoes a build workspace
// manifest that fails (pkg/workspace/tree.go Apply, #5869): the second of
// two create_folder changes of one path fails with 409 and the first is
// gone, and so is a file's new content written before a failing change.
func coreBuildRollback(t *T, dir string) {
	t.Helper()
	sub := dir + "/twice"
	rev := Str(t.Must("build.workspace_get", nil), "fileTreeRevision")
	change := map[string]any{"operation": "create_folder", "relativePath": sub}
	manifest := coreJSON(map[string]any{"fileTreeRevision": rev, "fileChanges": []any{change, change}})
	mustFailWithStatus(t, "build.workspace_update", map[string]any{"manifest": manifest}, true, 409)
	if FindItem(coreBuildFiles(t), "relativePath", sub) != nil {
		t.Fatalf("a refused build.workspace_update left %s, want its changes undone", sub)
	}

	hello := map[string]any{"relativePath": dir + "/hello.txt"}
	before := Str(t.Must("build.workspace_file_get", hello), "content")
	manifest = coreJSON(map[string]any{"fileTreeRevision": rev, "fileChanges": []any{
		map[string]any{"operation": "update_file", "relativePath": dir + "/hello.txt", "uploadIndex": 0},
		map[string]any{"operation": "create_folder", "relativePath": dir},
	}})
	files := []any{map[string]any{"filename": "hello.txt", "content": "overwritten\n"}}
	mustFailWithStatus(t, "build.workspace_update", map[string]any{"manifest": manifest, "files": files}, true, 409)
	if after := Str(t.Must("build.workspace_file_get", hello), "content"); before == "" || after != before {
		t.Fatalf("hello.txt after a refused build.workspace_update = %q, want %q", after, before)
	}
}

// coreBuildImage builds tag from the absolute context directory contextDir
// and returns the image's ID.
func coreBuildImage(t *T, contextDir, tag string) string {
	built := t.Must("image.build", map[string]any{
		"contextDir": contextDir,
		"tags":       []any{tag},
		"labels":     map[string]any{"arcane-mcp-e2e": runID},
	})
	if Str(built, "status") != "completed" {
		t.Fatalf("image.build = %s", coreJSON(built))
	}
	img := t.Must("image.get", map[string]any{"imageId": tag})
	imgID := Str(img, "id")
	if imgID == "" {
		t.Fatalf("image.get %s returned no id: %s", tag, coreJSON(img))
	}
	t.Cleanup("image.delete", map[string]any{"imageId": tag, "force": true})
	if !strings.Contains(coreRaw(img), runID) {
		t.Fatalf("built image does not carry the Dockerfile label: %s", coreJSON(img))
	}
	return imgID
}

// coreBuildRecord finds the build of tag in the build history and reads it.
func coreBuildRecord(t *T, tag string) {
	builds := Items(t.Must("image.build_list", map[string]any{"limit": 100}))
	var buildID string
	for _, b := range builds {
		if strings.Contains(coreRaw(b["tags"]), tag) {
			buildID = Str(b, "id")
			break
		}
	}
	if buildID == "" {
		t.Fatalf("image.build_list has no build tagged %s: %s", tag, coreJSON(builds))
	}
	rec := t.Must("image.build_get", map[string]any{"buildId": buildID})
	if Str(rec, "id") != buildID || !strings.Contains(coreRaw(rec), tag) {
		t.Fatalf("image.build_get %s = %s", buildID, coreJSON(rec))
	}
}

// coreBuildExportRoundTrip exports tag (binary download), deletes it, and
// uploads the archive back, expecting the same image ID.
func coreBuildExportRoundTrip(t *T, tag, imgID string) {
	tarball, meta := coreBlob(t, "image.export", map[string]any{"name": tag})
	if meta["encoding"] != "base64" || coreNum(meta, "bytes") != float64(len(tarball)) {
		t.Fatalf("image.export metadata = %v (blob %d bytes)", meta, len(tarball))
	}
	if !coreTarHas(tarball, "manifest.json") {
		t.Fatalf("image.export archive has no manifest.json")
	}
	t.MustConfirm("image.delete", map[string]any{"imageId": tag, "force": true})
	t.MustFail("image.get", map[string]any{"imageId": tag}, false)

	up := coreUpload(t, "image", t.Name("built")+".tar", tarball)
	t.Must("image.upload", map[string]any{"uploadId": up})
	back := t.Must("image.get", map[string]any{"imageId": tag})
	if Str(back, "id") != imgID {
		t.Fatalf("uploaded image id = %q, want %q", Str(back, "id"), imgID)
	}
}

// coreTarHas reports whether a tar archive contains the named entry.
func coreTarHas(archive []byte, name string) bool {
	tr := tar.NewReader(bytes.NewReader(archive))
	for {
		h, err := tr.Next()
		if err == io.EOF || err != nil {
			return false
		}
		if strings.TrimPrefix(h.Name, "./") == name {
			return true
		}
	}
}
