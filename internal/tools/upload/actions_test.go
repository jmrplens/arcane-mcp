// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package upload_test

import (
	"encoding/base64"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools/upload"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// spec returns the upload action id from the domain's own declarations.
func spec(t *testing.T, id string) *toolutil.ActionSpec {
	t.Helper()
	for _, s := range upload.Specs() {
		if s.ID == id {
			return &s
		}
	}
	t.Fatalf("%s not declared", id)
	return nil
}

// d47 reports the first rune of s outside D47 text (printable ASCII, no
// semicolon), or -1.
func d47(s string) rune {
	for _, r := range s {
		if r < 0x20 || r > 0x7e || r == ';' {
			return r
		}
	}
	return -1
}

var allActions = []string{
	upload.ActionSessionCreate, upload.ActionChunkPut, upload.ActionChunkGet,
	upload.ActionSessionGet, upload.ActionSessionDelete, upload.ActionSessionDownload,
}

// TestDestructive_UploadActions: session_delete removes the session and
// its chunks on every call (upload/service.go:305-315 at v3.2.1), so it
// always asks for confirmation. session_download also ends the session, but
// it hands the file over first, so it is mutating and not destructive.
// chunk_get and session_get read.
func TestDestructive_UploadActions(t *testing.T) {
	call := map[string]any{"kind": "image", "uploadId": "3f9a1c7e5b2d8046"}
	del := spec(t, upload.ActionSessionDelete)
	if !del.DestructiveFor(call) || !del.DestructiveFor(map[string]any{}) || del.ConditionallyDestructive() {
		t.Error("upload.session_delete should be destructive on every call")
	}
	for _, id := range []string{upload.ActionSessionCreate, upload.ActionChunkPut, upload.ActionChunkGet, upload.ActionSessionGet, upload.ActionSessionDownload} {
		if spec(t, id).DestructiveFor(call) {
			t.Errorf("%s should not be destructive", id)
		}
	}
	if dl := spec(t, upload.ActionSessionDownload); !dl.Mutating || dl.Idempotent {
		t.Errorf("upload.session_download should stay mutating and not idempotent: %+v", dl)
	}
	for _, id := range []string{upload.ActionChunkGet, upload.ActionSessionGet} {
		if spec(t, id).Mutating {
			t.Errorf("%s should be read-only", id)
		}
	}
}

// TestConfirmNote_SessionDelete: the note says the chunks go for good and
// what it takes to have the file again, and no other action has a note.
func TestConfirmNote_SessionDelete(t *testing.T) {
	note := spec(t, upload.ActionSessionDelete).ConfirmNoteFor(map[string]any{"kind": "project-archive", "uploadId": "3f9a1c7e5b2d8046"})
	for _, w := range []string{"every chunk received so far are deleted for good", "starts again with upload.session_create", "project.export or volume.export must be exported again"} {
		if !strings.Contains(note, w) {
			t.Errorf("session_delete note lacks %q: %q", w, note)
		}
	}
	for _, id := range allActions {
		if s := spec(t, id); id != upload.ActionSessionDelete && s.ConfirmNote != nil {
			t.Errorf("%s has a confirm note: %q", id, s.ConfirmNote.Text)
		}
	}
}

// TestUsage_ArcaneV321 holds the usage notes to what Arcane v3.2.1 does
// (backend/internal/upload handler.go and service.go, the consumers and
// middleware/environment.go:307-310), away from the claims they made
// before: a chunk not received answering 404, projects:export reading a
// project-archive session, and project.import not removing its session.
func TestUsage_ArcaneV321(t *testing.T) {
	cases := []struct {
		id      string
		want    []string
		without []string
	}{
		{upload.ActionSessionCreate, []string{"creates an empty session on the node that serves the environment", "500 MiB by default", "less a reserve of 5% of that disk and at least 1 GiB", "since Arcane v3.2.0", "chunkSize defaults to 10 MiB and must be 1 to 50 MiB", "with no chunk received yet", "purged 24 hours after its last write"}, []string{"500 MB"}},
		{upload.ActionChunkGet, []string{"of a complete project-archive session without changing the session", "Since Arcane v3.4.0 that is the only kind it reads: any other answers 403", "from the local or an agent environment", "projects:export in the environment or on the session's project", "409 while any chunk of the session is missing", "422 for an index out of range", "content text when it is valid UTF-8 without a NUL byte in its first 8 KiB", "A binary chunk over ARCANE_MCP_MAX_DOWNLOAD_BYTES (4 MiB by default) comes back with no bytes, only a note", "a text chunk over it comes back cut at the limit with truncated true (or with no bytes when the cut splits a character)", "to at least the session's chunkSize", "10485760 for the sessions project.export makes"}, []string{"not received yet fails with 404", "refuses this call for an agent environment", "Copy from the local environment"}},
		{upload.ActionChunkPut, []string{"exactly chunkSize bytes except the last", "overwrites it with the new bytes", "answer 409 while chunks are missing", "keep the session when they refuse the call before reading the file", "or a project bundle project.import refuses after reading its manifest", "once they read it the session is used up"}, nil},
		{upload.ActionSessionDownload, []string{"deletes the session once it has read the whole file", "chunks missing answers 409", "refused before the download, so the session stays", "needs projects:create", "Another kind answers 403", "projects:export in the environment or on the session's project"}, nil},
		{upload.ActionSessionGet, []string{"project.export or volume.export", "filename, size, chunkSize, target and createdAt", "consumed, downloaded, deleted or purged", "400 if kind differs"}, nil},
		{upload.ActionSessionDelete, []string{"project.import or upload.session_download, which remove the session themselves", "free the space of an export you have copied", "projects:export in the environment or on its project"}, nil},
	}
	for _, c := range cases {
		s := spec(t, c.id)
		for _, w := range c.want {
			if !strings.Contains(s.Usage, w) {
				t.Errorf("%s usage lacks %q: %s", c.id, w, s.Usage)
			}
		}
		for _, n := range append(c.without, "v2.17") {
			if strings.Contains(s.Usage, n) {
				t.Errorf("%s usage still says %q", c.id, n)
			}
		}
	}
}

// TestParamNotes_ArcaneV321: the shared kind note gives projects:export
// the delete, the one of the two calls that read a file back says that only
// project-archive can be (Arcane v3.4.0, #5341), the ID note names every
// action that makes a session, and target says what it does per kind.
func TestParamNotes_ArcaneV321(t *testing.T) {
	kind := spec(t, upload.ActionSessionGet).ParamNotes["kind"].Description
	if !strings.Contains(kind, "projects:export on the session's project also deletes it") || strings.Contains(kind, "reads") {
		t.Errorf("kind note: %s", kind)
	}
	for _, id := range []string{upload.ActionChunkGet, upload.ActionSessionDownload} {
		if note := spec(t, id).ParamNotes["kind"].Description; !strings.Contains(note, "the only kind whose file can be read back") || !strings.Contains(note, "another kind answers 403") {
			t.Errorf("%s kind note: %s", id, note)
		}
	}
	id := spec(t, upload.ActionChunkGet).ParamNotes["uploadId"].Description
	for _, w := range []string{"`upload.session_create`, `project.export` or `volume.export`", "consumed, downloaded, deleted or purged (24 hours after its last write, checked hourly)"} {
		if !strings.Contains(id, w) {
			t.Errorf("uploadId note lacks %q: %s", w, id)
		}
	}
	target := spec(t, upload.ActionSessionCreate).ParamNotes["target"].Description
	for _, w := range []string{"`volume_backup.upload` refuses with 403 to restore it into another volume", "For project-archive it names the project", "Image and build-workspace sessions keep it unused"} {
		if !strings.Contains(target, w) {
			t.Errorf("target note lacks %q: %s", w, target)
		}
	}
	if idx := spec(t, upload.ActionChunkGet).ParamNotes["index"].Description; !strings.Contains(idx, "out of range fails with 422") {
		t.Errorf("chunk_get index note: %s", idx)
	}
}

// TestExample_ChunkFitsItsSession: the chunk_put example sends the whole
// 67-byte Dockerfile the package comment describes, as one chunk.
func TestExample_ChunkFitsItsSession(t *testing.T) {
	b64, _ := spec(t, upload.ActionChunkPut).Example["contentBase64"].(string)
	data, err := base64.StdEncoding.DecodeString(b64)
	if err != nil || len(data) != 67 || !strings.HasPrefix(string(data), "FROM ") {
		t.Fatalf("chunk_put example: %d bytes, %v", len(data), err)
	}
}

// TestServedText_D47: every text this overlay serves is printable ASCII
// without a semicolon.
func TestServedText_D47(t *testing.T) {
	for _, s := range upload.Specs() {
		texts := append([]string{s.Usage}, s.Aliases...)
		if s.ConfirmNote != nil {
			texts = append(texts, s.ConfirmNote.Text)
		}
		for _, n := range s.ParamNotes {
			texts = append(texts, n.Description)
		}
		texts = append(texts, s.NextSteps...)
		for _, txt := range texts {
			if r := d47(txt); r != -1 {
				t.Errorf("%s serves %q in %q", s.ID, r, txt)
			}
		}
	}
}
