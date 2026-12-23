// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package volume_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools/volume"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

func spec(t *testing.T, id string) *toolutil.ActionSpec {
	t.Helper()
	for _, s := range volume.Specs() {
		if s.ID == id {
			return &s
		}
	}
	t.Fatalf("%s not declared", id)
	return nil
}

// Deleting, pruning and a workspace update (which overwrites and deletes
// files) need confirmation on every call, each with a note saying what goes.
// Every other action of the domain runs without one, rename included: it
// moves the data to the new name (the catalog's write classification, model
// corpus case W-13).
func TestDestructive_Classification(t *testing.T) {
	destructive := map[string]string{
		volume.ActionDelete:          "removed for good",
		volume.ActionPrune:           "Every unused anonymous volume",
		volume.ActionWorkspaceUpdate: "overwrite or remove files",
	}
	args := map[string]any{"volumeName": "v", "name": "w", "manifest": "{}"}
	for _, s := range volume.Specs() {
		want, isDestructive := destructive[s.ID]
		if got := s.DestructiveFor(args); got != isDestructive {
			t.Errorf("%s DestructiveFor = %v, want %v", s.ID, got, isDestructive)
		}
		note := s.ConfirmNoteFor(args)
		if isDestructive && !strings.Contains(note, want) {
			t.Errorf("%s ConfirmNoteFor = %q, want %q", s.ID, note, want)
		}
		if !isDestructive && note != "" {
			t.Errorf("%s has a confirm note but needs no confirmation: %q", s.ID, note)
		}
	}
}

// TestUsage_V321Notes: the texts follow what Arcane v3.2.1 does, not what
// v3.0 and v3.1 did. workspace_get lists one folder and returns an empty
// fileTreeRevision (decodeVolumeWorkspaceList never sets it), the update
// manifest has no revision and guards edits with baselineIndex, its answer
// is a message, the browse helper counts as a user of the volume only while
// it serves a request or when another Arcane started it (since v3.4.2,
// volume/helpers.go:308-322), and delete and rename refuse every internal
// volume.
func TestUsage_V321Notes(t *testing.T) {
	for id, wants := range map[string][]string{
		volume.ActionWorkspaceGet:    {"Lists one folder", "fileTreeRevision is always empty", "volumeWorkspaceMaxEntries"},
		volume.ActionWorkspaceUpdate: {"no file tree revision", "baselineIndex", "answers a message with the activityId", "applies whole or not at all"},
		volume.ActionUsage:           {"running or stopped", "volumeHelperIdleTimeout", "`volume.workspace_update` starts a helper", "0 keeps it", "Since Arcane v3.4.2 an idle helper does not count as a container that uses the volume", "one started by another Arcane on the same Docker daemon"},
		volume.ActionDelete:          {"com.getarcaneapp.internal.resource=true", "refused with 400"},
		volume.ActionRename:          {"rolled back", "409", "507"},
		volume.ActionGet:             {"since Arcane v3.4.1, containerNames"},
		volume.ActionList:            {"label", "volumes:list only on some volumes", "not narrowed by search, inUse or label"},
		volume.ActionExport:          {"<volumeName>.tar.gz", "since Arcane v3.4.0 the file of a volume-backup session cannot be read back", "403", "read its .tar.gz with volume_backup.download", "restore it with volume_backup.upload"},
	} {
		u := spec(t, id).Usage
		for _, want := range wants {
			if !strings.Contains(u, want) {
				t.Errorf("%s usage lacks %q: %s", id, want, u)
			}
		}
	}
	if note := spec(t, volume.ActionWorkspaceGet).ParamNotes["path"].Description; !strings.Contains(note, "root is listed") {
		t.Errorf("workspace_get path note = %q", note)
	}
}

// No text of the domain keeps the v3.0 workspace contract (a revision to
// copy, a tree in the update's answer) or the environment variable name the
// file size limit never had.
func TestTexts_NoStaleWorkspaceContract(t *testing.T) {
	stale := []string{"stale revision", "new fileTreeRevision", "returned fileTreeRevision", "required by volume.workspace_update", "VOLUME_WORKSPACE_MAX_FILE_SIZE_MB", "after reading its fileTreeRevision"}
	for _, s := range volume.Specs() {
		texts := append([]string{s.Usage, s.NoNextSteps}, s.NextSteps...)
		for _, p := range s.ParamNotes {
			texts = append(texts, p.Description)
		}
		for _, text := range texts {
			for _, old := range stale {
				if strings.Contains(text, old) {
					t.Errorf("%s keeps %q: %s", s.ID, old, text)
				}
			}
		}
	}
}

// The example manifest is the JSON Arcane v3.2.1 decodes into
// VolumeWorkspaceUpdateManifest: fileChanges only, with the create_file
// pointing at the one file part of the example call.
func TestWorkspaceUpdate_ExampleManifest(t *testing.T) {
	s := spec(t, volume.ActionWorkspaceUpdate)
	raw, ok := s.Example["manifest"].(string)
	if !ok {
		t.Fatalf("example manifest = %#v", s.Example["manifest"])
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		t.Fatalf("example manifest is not JSON: %v", err)
	}
	if len(m) != 1 || m["fileChanges"] == nil {
		t.Fatalf("example manifest keys = %v", m)
	}
	changes, _ := m["fileChanges"].([]any)
	uploads := 0
	for _, c := range changes {
		change, _ := c.(map[string]any)
		if _, has := change["uploadIndex"]; has {
			uploads++
		}
	}
	if files, _ := s.Example["files"].([]any); uploads != len(files) || uploads == 0 {
		t.Fatalf("example uses %d uploads for %d files", uploads, len(files))
	}
}

// Served text (D47): printable ASCII and no semicolon in every text the
// overlay writes.
func TestTexts_D47(t *testing.T) {
	for _, s := range volume.Specs() {
		texts := append([]string{s.Usage, s.NoNextSteps, s.Rendering.Empty}, s.NextSteps...)
		if s.ConfirmNote != nil {
			texts = append(texts, s.ConfirmNote.Text)
		}
		for _, p := range s.ParamNotes {
			texts = append(texts, p.Description)
		}
		for _, text := range texts {
			for _, r := range text {
				if r < 0x20 || r > 0x7e || r == ';' {
					t.Errorf("%s has %q outside D47 text: %s", s.ID, r, text)
					break
				}
			}
		}
	}
}
