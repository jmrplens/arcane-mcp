// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package build_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/outputfit"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/build"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// TestWorkspaceFileGet_SendsRelativePath: Arcane v3 returns a workspace
// file's content as text in JSON (WorkspaceFileContent), so the generic
// executor serves it: the call names the file by relativePath and the answer
// fits the action's output schema.
func TestWorkspaceFileGet_SendsRelativePath(t *testing.T) {
	cat, err := tools.BuildCatalog(actioncatalog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	spec, ok := cat.Lookup(build.ActionWorkspaceFileGet)
	if !ok {
		t.Fatal("build.workspace_file_get missing")
	}
	tests := []struct {
		name    string
		status  int
		body    string
		wantErr string
	}{
		{"text", 200, `{"success":true,"data":{"content":"FROM alpine\n","mimeType":"text/plain","name":"Dockerfile","relativePath":"myapp/Dockerfile","editable":true,"size":12}}`, ""},
		{"binary without content", 200, `{"success":true,"data":{"mimeType":"application/octet-stream","name":"a.bin","relativePath":"a.bin","editable":false,"readOnlyReason":"binary","size":3}}`, ""},
		{"api error", 404, `{"title":"Not Found"}`, "404"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api/agents/0/builds/workspace/file" || r.URL.Query().Get("relativePath") != "myapp/Dockerfile" {
					t.Errorf("request = %s", r.URL)
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tt.status)
				_, _ = io.WriteString(w, tt.body)
			}))
			defer srv.Close()
			c, _ := arcane.New(arcane.Options{BaseURL: srv.URL, APIKey: "k"})
			res, runErr := spec.Run(context.Background(), &toolutil.Deps{Client: c, EnvironmentID: "0"}, map[string]any{"relativePath": "myapp/Dockerfile"})
			if tt.wantErr != "" {
				if runErr == nil || !strings.Contains(runErr.Error(), tt.wantErr) {
					t.Fatalf("err = %v", runErr)
				}
				return
			}
			if runErr != nil {
				t.Fatalf("Run: %v", runErr)
			}
			if _, has := res.Data["mimeType"]; !has {
				t.Fatalf("data = %v", res.Data)
			}
			outputfit.Check(t, build.ActionWorkspaceFileGet, res.Data)
		})
	}
}

func spec(t *testing.T, id string) *toolutil.ActionSpec {
	t.Helper()
	for _, s := range build.Specs() {
		if s.ID == id {
			return &s
		}
	}
	t.Fatalf("%s not declared", id)
	return nil
}

// workspace_update asks for confirmation whatever the manifest holds: its
// delete and update_file changes remove or overwrite files and the
// manifest is one JSON string no argument condition can look into.
// workspace_upload replaces a file of the same name, as every upload of the
// catalog does, and asks for none. The three reads write nothing.
func TestDestructive_BuildActions(t *testing.T) {
	cases := []struct {
		id                    string
		mutating, destructive bool
		args                  map[string]any
	}{
		{build.ActionWorkspaceGet, false, false, map[string]any{"environmentId": "0"}},
		{build.ActionWorkspaceFileGet, false, false, map[string]any{"relativePath": "myapp/Dockerfile"}},
		{build.ActionWorkspaceFileDownload, false, false, map[string]any{"relativePath": "myapp/Dockerfile"}},
		{build.ActionWorkspaceUpdate, true, true, map[string]any{"manifest": `{"fileTreeRevision":"ab","fileChanges":[{"operation":"create_folder","relativePath":"myapp"}]}`}},
		{build.ActionWorkspaceUpload, true, false, map[string]any{"uploadId": "3f9c2a7e1b0d4c58", "parentPath": "myapp"}},
	}
	for _, c := range cases {
		s := spec(t, c.id)
		if s.Mutating != c.mutating || s.Destructive != c.destructive {
			t.Errorf("%s Mutating=%v Destructive=%v, want %v %v", c.id, s.Mutating, s.Destructive, c.mutating, c.destructive)
		}
		if s.DestructiveWhen != nil {
			t.Errorf("%s DestructiveWhen = %v, want none", c.id, s.DestructiveWhen)
		}
		for _, args := range []map[string]any{{}, c.args} {
			if got := s.DestructiveFor(args); got != c.destructive {
				t.Errorf("%s DestructiveFor(%v) = %v, want %v", c.id, args, got, c.destructive)
			}
		}
	}
}

// The refusal of workspace_update without confirm says what is lost and
// that an Arcane older than v3.5.0 keeps the changes before a failed one,
// and no other action has a note.
func TestConfirmNotes(t *testing.T) {
	note := spec(t, build.ActionWorkspaceUpdate).ConfirmNoteFor(map[string]any{"manifest": "{}"})
	for _, w := range []string{"delete removes files and folders", "update_file overwrites a file", "with no way back once the call succeeds", "On an Arcane older than v3.5.0 a change that fails leaves the earlier ones applied"} {
		if !strings.Contains(note, w) {
			t.Errorf("confirm note %q lacks %q", note, w)
		}
	}
	for _, id := range []string{build.ActionWorkspaceGet, build.ActionWorkspaceFileGet, build.ActionWorkspaceFileDownload, build.ActionWorkspaceUpload} {
		if s := spec(t, id); s.ConfirmNote != nil {
			t.Errorf("%s has a confirm note %q", id, s.ConfirmNote.Text)
		}
	}
}

// The sentences that carry what Arcane does and an older reading got wrong:
// the build workspace undoes a call that fails since v3.5.0
// (pkg/workspace/tree.go Apply) and did not before, its revision hashes paths and kinds only, the tree's path field is
// the contextDir image.build takes, an upload replaces a file of its name,
// and the root is created on demand under the buildsDirectory setting.
func TestUsage_KeySentences(t *testing.T) {
	want := map[string][]string{
		build.ActionWorkspaceGet: {
			"path (the absolute path on the host, which image.build takes as contextDir for a folder)",
			"Folders named in the projectScanSkipDirs setting",
			"a digest of the listed paths and their kinds (not of sizes or contents)",
			"the buildsDirectory setting names (/builds by default)",
			"500 failed to ensure builds directory",
		},
		build.ActionWorkspaceFileGet: {
			"no larger than the projectWorkspaceMaxFileSizeMb setting (default 10 MiB) has content",
			"A directory is refused with 400",
			// The download stops at 4 MiB by default, below the 10 MiB
			// too_large threshold.
			"up to the server's ARCANE_MCP_MAX_DOWNLOAD_BYTES (4 MiB by default): a too large file needs that limit raised above its size",
			"a symlink whose target is inside the workspace (one that points outside is refused with 403)",
		},
		build.ActionWorkspaceFileDownload: {
			"A symlink gives its target's bytes when the target is inside the workspace and is refused with 403 when it points outside",
			"a larger binary file is not returned",
			"An empty file answers status ok without content",
		},
		build.ActionWorkspaceUpdate: {
			"answers the new tree with its new fileTreeRevision",
			"a stale one fails with 409",
			"since Arcane v3.5.0 a change that fails undoes the ones before it",
			"An Arcane older than v3.5.0 keeps the earlier changes",
			"refuses a file whose current content is over the projectWorkspaceMaxFileSizeMb setting",
			"The revision covers paths and kinds only",
			"create_file and create_folder fail with 409 on an existing path",
			// A manifest that only creates is refused without confirm too
			// (TestBuild_WorkspaceOnV3, bldRefusal).
			"Every call needs confirm=true, even one that only creates",
			// baselineIndex on create_file is refused with 400
			// (pkg/workspace/workspace.go:76-78).
			`{"operation": "create_file", "relativePath", "uploadIndex"} | {"operation": "update_file", "relativePath", "uploadIndex", "baselineIndex"?}`,
		},
		build.ActionWorkspaceUpload: {
			// upload.session_create refuses size 0 (upload/service.go:112-114).
			"Writes one file of any size above zero",
			"an empty file can only be made there, with a create_file change",
			"replaces a file of that name in the folder without asking",
			"the session is used up even when the write then fails",
			"No fileTreeRevision is needed",
		},
	}
	for id, sentences := range want {
		usage := spec(t, id).Usage
		for _, w := range sentences {
			if !strings.Contains(usage, w) {
				t.Errorf("%s usage lacks %q", id, w)
			}
		}
	}
	if u := spec(t, build.ActionWorkspaceFileDownload).Usage; strings.Contains(u, "whatever its size") {
		t.Errorf("workspace_file_download usage promises any size past the download cap: %s", u)
	}
	if u := spec(t, build.ActionWorkspaceUpdate).Usage; strings.Contains(u, "atomically") || strings.Contains(u, "not rolled back") {
		t.Errorf("workspace_update usage says the same for every Arcane release: %s", u)
	}
}
