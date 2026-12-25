// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package volumebackup_test

import (
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools/volumebackup"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

func spec(t *testing.T, id string) *toolutil.ActionSpec {
	t.Helper()
	for _, s := range volumebackup.Specs() {
		if s.ID == id {
			return &s
		}
	}
	t.Fatalf("%s not declared", id)
	return nil
}

// texts returns an action's usage and every parameter note.
func texts(s *toolutil.ActionSpec) []string {
	out := []string{s.Usage}
	for _, p := range s.ParamNotes {
		out = append(out, p.Description)
	}
	return out
}

// Restoring, replacing a volume with an upload and deleting a backup destroy
// data on every call, and the restore and upload confirmations say what they
// stop and overwrite. Creating, copying to S3, discovering and replacing the
// policy list (whose backups stay) need no confirmation.
func TestDestructiveClassification(t *testing.T) {
	for _, tc := range []struct {
		id   string
		args map[string]any
		want bool
		note string
	}{
		{volumebackup.ActionDelete, map[string]any{"backupId": "b"}, true, ""},
		{volumebackup.ActionRestore, map[string]any{"volumeName": "v", "backupId": "b", "action": "restore"}, true, "removes the files the backup lacks"},
		{volumebackup.ActionRestore, map[string]any{"volumeName": "v", "backupId": "b", "action": "restorefiles"}, true, "restorefiles replaces the chosen paths"},
		{volumebackup.ActionUpload, map[string]any{"volumeName": "v", "uploadId": "u"}, true, "are stopped and started again"},
		{volumebackup.ActionCreate, map[string]any{"volumeName": "v"}, false, ""},
		{volumebackup.ActionUploadToS3, map[string]any{"backupId": "b", "s3DestinationId": "d"}, false, ""},
		{volumebackup.ActionDiscover, map[string]any{"destination": "local"}, false, ""},
		{volumebackup.ActionPolicyUpdate, map[string]any{"volumeName": "v", "policies": []any{}}, false, ""},
	} {
		s := spec(t, tc.id)
		if got := s.DestructiveFor(tc.args); got != tc.want {
			t.Errorf("%s DestructiveFor(%v) = %v, want %v", tc.id, tc.args, got, tc.want)
		}
		if tc.note != "" {
			if note := s.ConfirmNoteFor(tc.args); !strings.Contains(note, tc.note) {
				t.Errorf("%s ConfirmNoteFor(%v) = %q, want %q", tc.id, tc.args, note, tc.note)
			}
		}
	}
}

// Key sentences of Arcane v3.2.1 behavior: a backup without a snapshot is a
// 400 (common.ErrVolumeBackupNoSnapshot), downloads and S3 copies refuse
// S3-only and failed backups with 400, the list ignores its type query and
// knows the discovered trigger, discovery needs the recovery key only for
// S3, and deleted policies keep their backups.
func TestUsage_V321Notes(t *testing.T) {
	for id, wants := range map[string][]string{
		volumebackup.ActionFiles:        {"400 volume backup has no Rustic snapshot"},
		volumebackup.ActionBrowseFiles:  {"400 volume backup has no Rustic snapshot"},
		volumebackup.ActionHasPath:      {"400 volume backup has no Rustic snapshot"},
		volumebackup.ActionRestore:      {"400 volume backup has no Rustic snapshot", "Arcane server or agent container", "Needs volumes:backup"},
		volumebackup.ActionDownload:     {"refused with 400 only local volume backups can be downloaded"},
		volumebackup.ActionUploadToS3:   {"400 only successful local volume backups can be uploaded", "already on S3 with 409"},
		volumebackup.ActionList:         {"Arcane v3.3.1 ignores it", "discovered", "system-volume:"},
		volumebackup.ActionDiscover:     {"refused with 400 when no key is set", "needs no key", "trigger discovered"},
		volumebackup.ActionPolicyUpdate: {"Their backups stay", "unmanagedBackupRetentionDays", "502"},
		volumebackup.ActionUpload: {
			"no stop and no safety backup then", "Needs volumes:upload", "403",
			"refused with 400 invalid archive before any container is stopped (500 on Arcane older than v3.5.0), and uses the session up",
			"label com.getarcaneapp.arcane or com.getarcaneapp.arcane.agent, and since Arcane v3.5.0 com.getarcaneapp.arcane.server",
		},
		// StartBackup inspects the volume after the access check
		// (volume/children/backup/service.go:1185-1193 at v3.4.2).
		volumebackup.ActionCreate: {"answers 202", "409 a backup is already running for this volume", "agent", "Since Arcane v3.4.2 a volume that does not exist answers 404 volume <name> not found before anything is queued"},
	} {
		u := spec(t, id).Usage
		for _, want := range wants {
			if !strings.Contains(u, want) {
				t.Errorf("%s usage misses %q: %s", id, want, u)
			}
		}
	}
	if u := spec(t, volumebackup.ActionCreate).Usage; strings.Contains(u, "existence is not checked") {
		t.Errorf("volume_backup.create usage keeps the v3.4.1 fact that existence is not checked: %s", u)
	}
	notes := spec(t, volumebackup.ActionList).ParamNotes
	if d := notes["limit"].Description; !strings.Contains(d, "-1 returns every backup") || !strings.Contains(d, "at most 100") {
		t.Errorf("volume_backup.list limit note: %s", d)
	}
	if d := notes["type"].Description; !strings.Contains(d, "ignored by Arcane v3.3.1") {
		t.Errorf("volume_backup.list type note: %s", d)
	}
}

// Texts carried over from Arcane v2 and v3.0 to v3.1 that v3.2.1 no longer
// supports must not come back.
func TestNoStaleTexts(t *testing.T) {
	stale := []string{
		"answers 500",
		"rather than a 4xx",
		"type=system keeps",
		"A negative value returns every backup",
		"Arcane-managed container",
		"0 0 3 * * *",
	}
	for _, s := range volumebackup.Specs() {
		for _, text := range texts(&s) {
			for _, bad := range stale {
				if strings.Contains(text, bad) {
					t.Errorf("%s keeps the stale text %q: %s", s.ID, bad, text)
				}
			}
		}
	}
}
