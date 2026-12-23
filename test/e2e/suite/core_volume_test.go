// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"strings"
	"testing"
	"time"
)

// TestCore_VolumeLifecycle creates a volume, mounts it in a container,
// edits its files through the volume workspace (and reads them back both
// through Arcane and from inside the container), checks usage, sizes, list
// and counts, renames it and deletes it.
func TestCore_VolumeLifecycle(t *testing.T) {
	EachSurface(t, func(t *T) {
		if !volImage(t) {
			return
		}
		vol := t.Name("vol")
		created := t.Must("volume.create", map[string]any{
			"name": vol, "driver": "local", "labels": map[string]any{"arcane-mcp-e2e": runID},
		})
		if Str(created, "name") != vol {
			t.Fatalf("volume.create = %v", created)
		}
		t.Cleanup("volume.delete", map[string]any{"volumeName": vol, "force": true})

		got := t.Must("volume.get", map[string]any{"volumeName": vol})
		if !strings.Contains(coreRaw(got), runID) {
			t.Fatalf("volume.get lacks the label: %s", coreJSON(got))
		}
		if FindItem(Items(t.Must("volume.list", map[string]any{"search": vol})), "name", vol) == nil {
			t.Fatalf("volume.list does not show %s", vol)
		}

		ctrID, _ := coreHelper(t, "volctr", map[string]any{"volumes": []any{vol + ":/data"}})
		t.Must("container.lifecycle", map[string]any{"action": "start", "containerId": ctrID})

		usage := t.Must("volume.usage", map[string]any{"volumeName": vol})
		if !strings.Contains(coreRaw(usage), ctrID) {
			t.Fatalf("volume.usage does not list container %s: %s", ctrID, coreJSON(usage))
		}
		counts := t.Must("volume.counts", nil)
		if coreNum(counts, "total") < 1 || coreNum(counts, "inuse") < 1 {
			t.Fatalf("volume.counts = %v", counts)
		}

		// Workspace: list, write a file and a folder, read it back.
		// Arcane v3.2.1 has no file tree revision (always ""), and the
		// manifest carries fileChanges only.
		ws := t.Must("volume.workspace_get", map[string]any{"volumeName": vol})
		volEntries(t, ws)
		if Str(ws, "fileTreeRevision") != "" {
			t.Fatalf("volume.workspace_get = %s", coreJSON(ws))
		}
		content := "written by " + t.Name("ws") + "\n"
		manifest := coreEncode(t, map[string]any{
			"fileChanges": []any{
				map[string]any{"operation": "create_folder", "relativePath": "sub"},
				map[string]any{"operation": "create_file", "relativePath": "sub/hello.txt", "uploadIndex": 0},
			},
		})
		t.MustFail("volume.workspace_update", map[string]any{
			"volumeName": vol, "manifest": string(manifest),
			"files": []any{map[string]any{"filename": "hello.txt", "content": content}},
		}, false)
		upd := t.MustConfirm("volume.workspace_update", map[string]any{
			"volumeName": vol, "manifest": string(manifest),
			"files": []any{map[string]any{"filename": "hello.txt", "content": content}},
		})
		if Str(upd, "activityId") == "" {
			t.Fatalf("volume.workspace_update answered no activityId: %s", coreJSON(upd))
		}
		file := t.Must("volume.workspace_file_get", map[string]any{"volumeName": vol, "relativePath": "sub/hello.txt"})
		if Str(file, "content") != content {
			t.Fatalf("volume.workspace_file_get = %s", coreJSON(file))
		}
		if dl := coreDownloadText(t, "volume.workspace_file_download", map[string]any{"volumeName": vol, "relativePath": "sub/hello.txt"}); dl != content {
			t.Fatalf("volume.workspace_file_download = %q, want %q", dl, content)
		}
		out := t.Must("container.exec", map[string]any{"containerId": ctrID, "command": "cat /data/sub/hello.txt"})
		if strings.TrimSpace(Str(out, "output")) != strings.TrimSpace(content) {
			t.Fatalf("file seen from the container = %v", out)
		}

		t.Eventually(60*time.Second, "volume.sizes to report "+vol, func() bool {
			return FindItem(Items(t.Must("volume.sizes", nil)), "name", vol) != nil
		})

		// Rename needs the volume unused.
		t.MustConfirm("container.delete", map[string]any{"containerId": ctrID, "force": true})
		renamed := vol + "-renamed"
		t.Cleanup("volume.delete", map[string]any{"volumeName": renamed, "force": true})
		t.Must("volume.rename", map[string]any{"volumeName": vol, "name": renamed})
		t.Eventually(60*time.Second, "the renamed volume", func() bool {
			res := t.Call("volume.get", map[string]any{"volumeName": renamed}, false)
			return !res.IsError
		})
		after := t.Must("volume.workspace_file_get", map[string]any{"volumeName": renamed, "relativePath": "sub/hello.txt"})
		if Str(after, "content") != content {
			t.Fatalf("renamed volume lost its data: %s", coreJSON(after))
		}
		t.Eventually(30*time.Second, "the old volume name to disappear", func() bool {
			return t.Call("volume.get", map[string]any{"volumeName": vol}, false).IsError
		})

		t.MustConfirm("volume.delete", map[string]any{"volumeName": renamed})
		t.MustFail("volume.get", map[string]any{"volumeName": renamed}, false)
	})
}

// coreDownloadText returns a download's content: inline text, or the
// embedded binary resource decoded as text.
func coreDownloadText(t *T, id string, params map[string]any) string {
	t.Helper()
	res := t.MustResult(id, params, false)
	if s, ok := res.Data["content"].(string); ok {
		return s
	}
	for _, c := range res.Raw.Content {
		if b := coreEmbeddedBlob(c); b != nil {
			return string(b)
		}
	}
	t.Fatalf("%s returned neither inline content nor a blob: %s", id, res.Text)
	return ""
}
