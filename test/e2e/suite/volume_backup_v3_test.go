// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"maps"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Scenarios of the volume_backup domain for Arcane v3.2.1: what the served
// text claims of each action (202 with an activity for create, the ignored
// type filter of list, 400 for a backup without a snapshot, policy
// validation and retention, restore and upload refusals, composeVolume, the
// S3 copy going with the backup), on every surface.
//
// Every backup scenario runs on manager b only, as TestPlatform_Backups
// does: all Arcane processes of the estate keep their volume backup
// repository at the same path (/repository/volumes) of the same named volume
// (arcane-backups), each with its own key, so a backup on manager a or on an
// estate agent would write into b's repository with another key.
// TestVolumeBackupV3_Upload runs on an agent of its own instead, with a
// backup volume of its own (ARCANE_BACKUP_VOLUME_NAME) and its temporary
// directory on tmpfs: an upload session needs 5% of the disk it is staged on
// free, which the shared host's disk is often below.
// TestVolumeBackupV3_RemotePolicy only sets and reads policies on the estate
// agent, which never touches a repository.

// vbName is a resource name of this domain's scenarios, unique to the run
// and surface: mcpe2e-volume_backup-<run>-<surface>-<label>.
func vbName(t *T, label string) string {
	return fmt.Sprintf("mcpe2e-volume_backup-%s-%s-%s", runID, t.Surface[:3], label)
}

// vbVolume creates a labeled volume and removes it, with its backups, at the
// end of the scenario.
func vbVolume(t *T, label string) string {
	t.Helper()
	vol := vbName(t, label)
	if got := t.Must("volume.create", map[string]any{"name": vol, "labels": map[string]any{platformLabel: runID}}); Str(got, "name") != vol {
		t.Fatalf("volume.create = %v", got)
	}
	vbDropVolume(t, vol)
	platformCleanupVolumeBackups(t, vol)
	return vol
}

// vbShell runs a shell command in a one-shot busybox container with vol at
// /data.
func vbShell(t *T, label, vol, script string) {
	t.Helper()
	platformRunToExit(t, vbName(t, label), map[string]any{
		"cmd":        []any{"sh", "-c", script},
		"hostConfig": map[string]any{"binds": []any{vol + ":/data"}},
	})
}

// vbFinished waits for a volume backup to leave status running and returns
// it. envID is the environment (the scenario's own when empty).
func vbFinished(t *T, envID, vol, id string) map[string]any {
	t.Helper()
	var b map[string]any
	t.Eventually(120*time.Second, "volume backup "+id+" to finish", func() bool {
		b = FindItem(Items(t.Must("volume_backup.list", vbOn(envID, map[string]any{"volumeName": vol, "limit": 100}))), "id", id)
		return b != nil && Str(b, "status") != "running"
	})
	return b
}

// vbCreate starts a backup, checks the 202 answer and returns the finished
// entry, which must have succeeded. Since Arcane v3.3.0 (#5262) another
// Arcane on the shared daemon keeps this one's Rustic helpers at startup,
// so a backup that lost its helper is no longer made again.
func vbCreate(t *T, params map[string]any) map[string]any {
	t.Helper()
	created := t.Must("volume_backup.create", params)
	id := Str(created, "id")
	if id == "" || Str(created, "volumeName") != params["volumeName"] || Str(created, "status") != "running" || Str(created, "activityId") == "" {
		t.Fatalf("volume_backup.create(%v) = %v, want the running entry with an activityId", params, created)
	}
	b := vbFinished(t, Str(params, "environmentId"), Str(params, "volumeName"), id)
	if Str(b, "status") != "succeeded" {
		t.Fatalf("volume backup %s = %v", id, b)
	}
	return b
}

// vbFail runs an action that must fail with Arcane answering status (0: any
// failure, e.g. one the server refuses itself) and a text holding want.
func vbFail(t *T, id string, params map[string]any, confirm bool, status int, want string) {
	t.Helper()
	msg := t.MustFail(id, params, confirm)
	if status != 0 && statusOf(msg) != status {
		t.Fatalf("%s(%v) = %s, want HTTP %d", id, params, msg, status)
	}
	if !strings.Contains(strings.ToLower(msg), strings.ToLower(want)) {
		t.Fatalf("%s(%v) = %s, want it to say %q", id, params, msg, want)
	}
}

// vbSession pushes a small archive (one chunk) through a volume-backup
// upload session for target and returns the complete session's ID.
func vbSession(t *T, envID, target string, data []byte) string {
	t.Helper()
	sess := t.Must("upload.session_create", vbOn(envID, map[string]any{
		"kind": "volume-backup", "filename": target + ".tar.gz", "size": len(data), "chunkSize": 1 << 20, "target": target,
	}))
	id := Str(sess, "id")
	if id == "" {
		t.Fatalf("upload.session_create = %v", sess)
	}
	platformCleanup(t, "upload.session_delete", vbOn(envID, map[string]any{"kind": "volume-backup", "uploadId": id}))
	t.Must("upload.chunk_put", vbOn(envID, map[string]any{"kind": "volume-backup", "uploadId": id, "index": 0, "contentBase64": platformB64(data)}))
	if got := t.Must("upload.session_get", vbOn(envID, map[string]any{"kind": "volume-backup", "uploadId": id})); got["complete"] != true {
		t.Fatalf("upload session not complete after its only chunk: %v", got)
	}
	return id
}

// vbDropVolume removes vol at the end of the scenario. volume.delete stops
// the idle browse helper (a sleep infinity container mounting the volume)
// only of the Arcane process it goes to, and the scenario's volumes may hold
// helpers of the scenario's environment and of envIDs (every one manages
// the same daemon), so on 409 volume is in use it tries each in turn, for
// 30s at most.
func vbDropVolume(t *T, vol string, envIDs ...string) {
	envs := append([]string{""}, envIDs...)
	t.T.Cleanup(func() {
		for i, deadline := 0, time.Now().Add(30*time.Second); ; i++ {
			args := vbOn(envs[i%len(envs)], map[string]any{"volumeName": vol, "force": true})
			res, err := t.caller.Call(context.Background(), "volume.delete", args, platformConfirm("volume.delete"))
			switch {
			case err == nil && !res.IsError:
				ledger.cleanup(t, "volume.delete", t.Surface)
				return
			case err == nil && strings.Contains(res.Text, "in use") && time.Now().Before(deadline):
				time.Sleep(time.Second)
				continue
			case err != nil:
				t.Logf("cleanup volume.delete(%s): %v", vol, err)
			case !strings.Contains(res.Text, "404") && !strings.Contains(res.Text, "No such"):
				t.Logf("cleanup volume.delete(%s) failed: %s", vol, res.Text)
			}
			return
		}
	})
}

// vbOn returns args with environmentId set to envID, or as they are when
// envID is empty (the scenario's own environment).
func vbOn(envID string, args map[string]any) map[string]any {
	if envID != "" {
		args["environmentId"] = envID
	}
	return args
}

// vbTriggers counts the backups of vol on envID by trigger.
func vbTriggers(t *T, envID, vol string) map[string]int {
	t.Helper()
	out := map[string]int{}
	for _, b := range Items(t.Must("volume_backup.list", vbOn(envID, map[string]any{"volumeName": vol, "limit": -1}))) {
		out[Str(b, "trigger")]++
	}
	return out
}

// TestVolumeBackupV3_Lifecycle runs every volume_backup action on manager
// b's local environment, with the refusals and effects the v3.2.1 text names.
func TestVolumeBackupV3_Lifecycle(t *testing.T) {
	s3 := platformStartS3(t)
	EachSurfaceWith(t, Options{Env: BLocal}, func(t *T) {
		platformPull(t, "busybox", "1.37")
		vbRecoveryKey(t)
		destID := vbDestination(t, s3)
		vol := vbVolume(t, "data")
		other := vbVolume(t, "other")
		vbShell(t, "fill", vol, "mkdir -p /data/sub /data/cfg && echo hello > /data/a.txt && echo world > /data/sub/b.txt && echo conf > /data/cfg/c.txt")

		vbConfirmRefusals(t, vol)
		bk := vbCreateAndList(t, vol)
		bkID := Str(bk, "id")
		vbBrowse(t, bkID)
		vbFailedBackup(t, s3, destID)
		vbPolicies(t, vol, other)
		vbRestore(t, vol, other, bkID)
		vbDownload(t, bkID)
		remoteSnap := vbS3(t, vol, bkID, destID)
		vbDelete(t, vol, bkID, destID)
		vbDiscoverImports(t, s3, vol, remoteSnap)
	})
}

// vbRecoveryKey makes sure manager b has the recovery key S3 discovery needs:
// the fixed key TestPlatform_Backups stores, set only when none is stored.
func vbRecoveryKey(t *T) {
	t.Helper()
	if pol := t.Must("backup.policies_get", nil); pol["recoveryKeyStored"] == true {
		return
	}
	if res := t.MustConfirm("backup.recovery_key_set", map[string]any{"recoveryKey": platformRecoveryKey}); res["configured"] != true {
		t.Fatalf("backup.recovery_key_set = %v", res)
	}
}

// vbDestination creates this surface's S3 destination (its own bucket on the
// scenario's S3 server) and returns its ID.
func vbDestination(t *T, s3 platformS3) string {
	t.Helper()
	dest := t.Must("s3_destination.create", s3.destination(vbName(t, "s3"), "mcpe2e-"+t.Surface[:3], "vb"))
	id := Str(dest, "id")
	if id == "" {
		t.Fatalf("s3_destination.create = %v", dest)
	}
	platformCleanup(t, "s3_destination.delete", map[string]any{"id": id})
	return id
}

// vbConfirmRefusals: delete, restore and upload always need confirm, and
// the refusals of restore and upload carry their ConfirmNote.
func vbConfirmRefusals(t *T, vol string) {
	t.Helper()
	fake := vol + "-1762675200123456789-5c1e9a7b"
	vbFail(t, "volume_backup.delete", map[string]any{"backupId": fake}, false, 0, "confirm")
	vbFail(t, "volume_backup.restore", map[string]any{"action": "restore", "volumeName": vol, "backupId": fake}, false, 0,
		"stopped while it is written")
	vbFail(t, "volume_backup.upload", map[string]any{"volumeName": vol, "uploadId": "3f9a1c7e5b2d8046"}, false, 0,
		"Every file of the volume is replaced")
}

// vbCreateAndList creates a local backup and checks what list says of it:
// its fields, search, limit -1, includeTotal, and that the type query is
// ignored (Arcane v3.2.1).
func vbCreateAndList(t *T, vol string) map[string]any {
	t.Helper()
	vbFail(t, "volume_backup.create", map[string]any{"volumeName": vol, "destination": "s3"}, false, 400, "select an S3 destination")
	vbFail(t, "volume_backup.create", map[string]any{"volumeName": vol, "destination": "bogus"}, false, 0, "destination")

	bk := vbCreate(t, map[string]any{"volumeName": vol})
	if Str(bk, "trigger") != "manual" || Str(bk, "destination") != "local" || Str(bk, "type") != "volume" || Str(bk, "policyId") != "" {
		t.Fatalf("manual local backup = %v, want trigger manual, destination local, type volume, no policyId", bk)
	}
	id := Str(bk, "id")
	if got := Items(t.Must("volume_backup.list", map[string]any{"volumeName": vol, "search": id})); len(got) != 1 || Str(got[0], "id") != id {
		t.Fatalf("volume_backup.list search=%s = %v", id, got)
	}
	all := t.Must("volume_backup.list", map[string]any{"volumeName": vol, "limit": -1, "includeTotal": true})
	if FindItem(Items(all), "id", id) == nil || platformNum(all, "pagination.totalItems") != float64(len(Items(all))) {
		t.Fatalf("volume_backup.list limit=-1 includeTotal = %v", all)
	}
	// The type query is accepted and ignored: a plain backup comes back
	// whatever type is asked for.
	for _, typ := range []string{"system", "volume"} {
		if FindItem(Items(t.Must("volume_backup.list", map[string]any{"volumeName": vol, "type": typ})), "id", id) == nil {
			t.Fatalf("volume_backup.list type=%s hides the plain backup %s: the type query filters again", typ, id)
		}
	}
	return bk
}

// vbBrowse reads the backup's files and checks the browse refusals.
func vbBrowse(t *T, bkID string) {
	t.Helper()
	files := t.Must("volume_backup.files", map[string]any{"backupId": bkID})
	if !platformContains(Str(files, "items"), `"a.txt"`, `"sub/b.txt"`, `"cfg/c.txt"`) {
		t.Fatalf("volume_backup.files = %v", files)
	}
	// search matches across folders, whatever path says.
	found := Items(t.Must("volume_backup.browse_files", map[string]any{"backupId": bkID, "path": "sub", "search": "c.txt"}))
	if FindItem(found, "path", "cfg/c.txt") == nil {
		t.Fatalf("volume_backup.browse_files path=sub search=c.txt = %v", found)
	}
	vbFail(t, "volume_backup.browse_files", map[string]any{"backupId": bkID, "path": "../x"}, false, 400, "")
	if res := t.Must("volume_backup.has_path", map[string]any{"backupId": bkID, "path": "cfg/c.txt"}); res["exists"] != true {
		t.Fatalf("volume_backup.has_path cfg/c.txt = %v", res)
	}
	if res := t.Must("volume_backup.has_path", map[string]any{"backupId": bkID, "path": "cfg/none.txt"}); res["exists"] != false {
		t.Fatalf("volume_backup.has_path cfg/none.txt = %v", res)
	}
}

// vbFailedBackup: a backup of a volume that does not exist is refused with
// 404 before anything is queued (volume/children/backup/service.go:1181-1193
// at v3.4.2, v3.4.1 queued one that ended failed). A failed backup comes
// instead from an S3-only backup to a destination with credentials the
// scenario's S3 server does not know: Rustic's first request gets a 403,
// which it does not retry, and the backup ends failed without a snapshot.
// Every action that needs a snapshot or a local copy refuses it with 400
// (helpers.go:57-66, service.go:577-578, :876-877). An endpoint that does
// not resolve also fails the backup, but only after Rustic's retries, past
// the two minutes vbFinished waits.
//
// s3_destination.create tests the connection, so the destination comes from
// s3_destination.sync, which does not (s3/service.go:403-487). sync deletes
// every destination it is not given, so it resends the surface's own
// (destID, unchanged, so it is not written again) and refuses to run when
// manager b holds any other.
func vbFailedBackup(t *T, s3 platformS3, destID string) {
	t.Helper()
	missing := vbName(t, "missing")
	vbFail(t, "volume_backup.create", map[string]any{"volumeName": missing}, false, 404, "volume "+missing+" not found")
	if got := Items(t.Must("volume_backup.list", map[string]any{"volumeName": missing, "limit": -1})); len(got) != 0 {
		t.Fatalf("volume_backup.create of a missing volume queued %v", got)
	}

	for _, it := range Items(t.Must("s3_destination.list", map[string]any{"limit": 100})) {
		if Str(it, "id") != destID {
			t.Fatalf("manager b holds an S3 destination this scenario did not create (%v): s3_destination.sync would delete it", it)
		}
	}
	own := t.Must("s3_destination.get", map[string]any{"id": destID})
	mine := s3.destination(vbName(t, "s3"), "mcpe2e-"+t.Surface[:3], "vb")
	mine["id"], mine["createdAt"], mine["updatedAt"] = destID, own["createdAt"], own["updatedAt"]
	badID, badName := platformUUID(vbName(t, "bad-s3")), vbName(t, "bad-s3")
	bad := s3.destination(badName, "mcpe2e-"+t.Surface[:3], "vb-bad")
	bad["id"], bad["accessKeyId"], bad["secretAccessKey"] = badID, "mcpe2e-unknown", "mcpe2e-unknown"
	bad["createdAt"], bad["updatedAt"] = "2026-01-01T00:00:00Z", "2026-01-01T00:00:00Z"
	platformCleanup(t, "s3_destination.delete", map[string]any{"id": badID})
	t.MustConfirm("s3_destination.sync", map[string]any{"destinations": []any{mine, bad}})
	if got := t.Must("s3_destination.get", map[string]any{"id": destID}); Str(got, "endpoint") != s3.Endpoint || Str(got, "updatedAt") != Str(own, "updatedAt") {
		t.Fatalf("the surface's S3 destination after s3_destination.sync = %v, want it unchanged: %v", got, own)
	}

	src := vbVolume(t, "failsrc")
	created := t.Must("volume_backup.create", map[string]any{"volumeName": src, "destination": "s3", "s3DestinationId": badID})
	id := Str(created, "id")
	if id == "" || Str(created, "status") != "running" {
		t.Fatalf("volume_backup.create to an unreachable S3 destination = %v, want it accepted", created)
	}
	b := vbFinished(t, "", src, id)
	if Str(b, "status") != "failed" || Str(b, "error") == "" || Str(b, "remoteSnapshotId") != "" || Str(b, "localSnapshotId") != "" {
		t.Fatalf("backup to an unreachable S3 destination = %v, want failed with an error and no snapshot", b)
	}
	const noSnap = "volume backup has no Rustic snapshot"
	vbFail(t, "volume_backup.files", map[string]any{"backupId": id}, false, 400, noSnap)
	vbFail(t, "volume_backup.browse_files", map[string]any{"backupId": id}, false, 400, noSnap)
	vbFail(t, "volume_backup.has_path", map[string]any{"backupId": id, "path": "a.txt"}, false, 400, noSnap)
	vbFail(t, "volume_backup.restore", map[string]any{"action": "restorefiles", "volumeName": src, "backupId": id, "selectAll": true}, true, 400, noSnap)
	vbFail(t, "volume_backup.download", map[string]any{"backupId": id}, false, 400, "only local volume backups can be downloaded")
	vbFail(t, "volume_backup.upload_to_s3", map[string]any{"backupId": id, "s3DestinationId": destID}, false, 400,
		"only successful local volume backups can be uploaded")
	t.MustConfirm("volume_backup.delete", map[string]any{"backupId": id})
	if got := Items(t.Must("volume_backup.list", map[string]any{"volumeName": src})); len(got) != 0 {
		t.Fatalf("failed backup still listed after delete: %v", got)
	}
	t.MustConfirm("s3_destination.delete", map[string]any{"id": badID})
	mustFailWithStatus(t, "s3_destination.get", map[string]any{"id": badID}, false, 404)
}

// vbPolicy is a valid disabled local policy, plus extra fields.
func vbPolicy(extra map[string]any) map[string]any {
	p := map[string]any{"enabled": false, "schedule": "0 3 * * *", "retentionCount": 1, "localEnabled": true, "s3Enabled": false}
	maps.Copy(p, extra)
	return p
}

// vbPolicies checks policy validation, update in place, retention applied by
// a backup made with the policy, a policy of another volume, and that
// clearing the policies keeps their backups.
func vbPolicies(t *T, vol, other string) {
	t.Helper()
	pol := t.Must("volume_backup.policy_get", map[string]any{"volumeName": vol})
	if len(platformList(pol, "policies")) != 0 || pol["s3Available"] != true {
		t.Fatalf("volume_backup.policy_get of a fresh volume = %v, want no policies and s3Available", pol)
	}
	set := platformList(t.Must("volume_backup.policy_update", map[string]any{"volumeName": vol, "policies": []any{vbPolicy(nil)}}), "policies")
	if len(set) != 1 || Str(set[0], "id") == "" || platformNum(set[0], "retentionCount") != 1 {
		t.Fatalf("volume_backup.policy_update = %v", set)
	}
	pid := Str(set[0], "id")
	platformCleanup(t, "volume_backup.policy_update", map[string]any{"volumeName": vol, "policies": []any{}})

	vbPolicyRefusals(t, vol, pid)
	upd := platformList(t.Must("volume_backup.policy_update", map[string]any{"volumeName": vol, "policies": []any{
		vbPolicy(map[string]any{"id": pid, "schedule": "0 4 * * *"}),
	}}), "policies")
	if len(upd) != 1 || Str(upd[0], "id") != pid || Str(upd[0], "schedule") != "0 4 * * *" {
		t.Fatalf("volume_backup.policy_update in place = %v, want %s with schedule 0 4 * * *", upd, pid)
	}

	// A disabled policy still drives a manual backup, and its retention
	// (1) keeps only the newest of its backups.
	first := vbCreate(t, map[string]any{"volumeName": vol, "policyId": pid})
	second := vbCreate(t, map[string]any{"volumeName": vol, "policyId": pid})
	if Str(first, "policyId") != pid || Str(second, "policyId") != pid {
		t.Fatalf("backups made with policy %s = %v, %v", pid, first, second)
	}
	t.Eventually(60*time.Second, "retention 1 of policy "+pid, func() bool {
		var ids []string
		for _, b := range Items(t.Must("volume_backup.list", map[string]any{"volumeName": vol, "limit": -1})) {
			if Str(b, "policyId") == pid {
				ids = append(ids, Str(b, "id"))
			}
		}
		return len(ids) == 1 && ids[0] == Str(second, "id")
	})
	if got := platformList(t.Must("volume_backup.policy_get", map[string]any{"volumeName": vol}), "policies"); len(got) != 1 || Str(got[0], "lastRun.id") == "" {
		t.Fatalf("volume_backup.policy_get after a backup with the policy = %v, want its lastRun", got)
	}
	vbFail(t, "volume_backup.create", map[string]any{"volumeName": other, "policyId": pid}, false, 404, "volume backup policy not found")

	// Clearing the policies keeps their backups.
	if got := platformList(t.Must("volume_backup.policy_update", map[string]any{"volumeName": vol, "policies": []any{}}), "policies"); len(got) != 0 {
		t.Fatalf("volume_backup.policy_update [] = %v", got)
	}
	if FindItem(Items(t.Must("volume_backup.list", map[string]any{"volumeName": vol, "limit": -1})), "id", Str(second, "id")) == nil {
		t.Fatalf("backup %s of the deleted policy is gone", Str(second, "id"))
	}
}

// vbPolicyRefusals checks that policy_update refuses invalid lists with
// 400 and leaves the volume's one policy pid as it was.
func vbPolicyRefusals(t *T, vol, pid string) {
	t.Helper()
	bad := map[string]map[string]any{
		"an unknown id":            {"policies": []any{vbPolicy(map[string]any{"id": "b3e1f0a2-6c4d-4e8f-9a7b-2d5c8e1f4a90"})}},
		"the same id twice":        {"policies": []any{vbPolicy(map[string]any{"id": pid}), vbPolicy(map[string]any{"id": pid})}},
		"a six-field cron":         {"policies": []any{vbPolicy(map[string]any{"schedule": "0 0 3 * * *"})}},
		"retentionCount 3651":      {"policies": []any{vbPolicy(map[string]any{"retentionCount": 3651})}},
		"no target":                {"policies": []any{vbPolicy(map[string]any{"localEnabled": false})}},
		"s3 without a destination": {"policies": []any{vbPolicy(map[string]any{"s3Enabled": true})}},
	}
	for what, params := range bad {
		params["volumeName"] = vol
		if msg := t.MustFail("volume_backup.policy_update", params, false); statusOf(msg) != 400 {
			t.Fatalf("volume_backup.policy_update with %s = %s, want HTTP 400", what, msg)
		}
	}
	if got := platformList(t.Must("volume_backup.policy_get", map[string]any{"volumeName": vol}), "policies"); len(got) != 1 || Str(got[0], "id") != pid {
		t.Fatalf("policies after refused updates = %v, want only %s", got, pid)
	}
}

// vbRestore restores selected files, then the whole volume, while a
// container uses it, and checks the refusals of restore.
func vbRestore(t *T, vol, other, bkID string) {
	t.Helper()
	user := platformContainer(t, map[string]any{
		"name": vbName(t, "user"), "image": platformBusybox,
		"cmd":        []any{"sh", "-c", "trap 'exit 0' TERM; while true; do sleep 1; done"},
		"hostConfig": map[string]any{"binds": []any{vol + ":/data"}},
	})
	vbShell(t, "mangle", vol, "rm /data/a.txt && echo changed > /data/sub/b.txt && echo extra > /data/extra.txt")
	safetyBefore := vbTriggers(t, "", vol)["safety"]

	vbFail(t, "volume_backup.restore", map[string]any{"action": "restorefiles", "volumeName": vol, "backupId": bkID}, true, 400,
		"restorefiles requires paths or selectAll")
	vbFail(t, "volume_backup.restore", map[string]any{"action": "restorefiles", "volumeName": vol, "backupId": bkID, "paths": []any{"a.txt"}, "selectAll": true}, true, 400,
		"cannot be combined")
	vbFail(t, "volume_backup.restore", map[string]any{"action": "restore", "volumeName": other, "backupId": bkID}, true, 400,
		"backup does not belong to volume")

	// selectAll with search: only the paths holding "sub".
	t.MustConfirm("volume_backup.restore", map[string]any{"action": "restorefiles", "volumeName": vol, "backupId": bkID, "selectAll": true, "search": "sub"})
	t.Eventually(60*time.Second, "sub/b.txt to be restored", func() bool { return platformFile(t, vol, "sub/b.txt") == "world\n" })
	if platformFile(t, vol, "a.txt") != "" || platformFile(t, vol, "extra.txt") != "extra\n" {
		t.Fatalf("restorefiles selectAll search=sub touched other files")
	}
	// restore: the whole volume as in the backup, extra files removed.
	t.MustConfirm("volume_backup.restore", map[string]any{"action": "restore", "volumeName": vol, "backupId": bkID})
	t.Eventually(60*time.Second, "the whole volume to be restored", func() bool {
		return platformFile(t, vol, "a.txt") == "hello\n" && platformFile(t, vol, "extra.txt") == ""
	})
	if got := vbTriggers(t, "", vol)["safety"]; got < safetyBefore+2 {
		t.Fatalf("%d safety backups after two restores, had %d", got, safetyBefore)
	}
	t.Eventually(60*time.Second, "the container using "+vol+" to run again", func() bool {
		return Str(t.Must("container.get", map[string]any{"containerId": user}), "state.running") == "true"
	})
}

// vbDownload downloads the backup and checks the archive's files.
func vbDownload(t *T, bkID string) {
	t.Helper()
	res := t.MustResult("volume_backup.download", map[string]any{"backupId": bkID}, false)
	var archive []byte
	for _, c := range res.Raw.Content {
		if er, ok := c.(*mcp.EmbeddedResource); ok && er.Resource != nil && len(er.Resource.Blob) > 0 {
			archive = er.Resource.Blob
		}
	}
	if archive == nil {
		t.Fatalf("volume_backup.download returned no archive: %v", res.Data)
	}
	meta := res.Data
	if got := platformTarGz(t, archive); got["a.txt"] != "hello\n" || got["sub/b.txt"] != "world\n" || got["cfg/c.txt"] != "conf\n" {
		t.Fatalf("volume_backup.download archive holds %v (%v)", got, meta)
	}
}

// vbS3 copies the backup to S3 (once only), backs up straight to S3 (which
// cannot be downloaded or copied again), discovers both repositories and
// returns the remoteSnapshotId of the backup made straight to S3.
func vbS3(t *T, vol, bkID, destID string) string {
	t.Helper()
	up := t.Must("volume_backup.upload_to_s3", map[string]any{"backupId": bkID, "s3DestinationId": destID})
	if Str(up, "remoteSnapshotId") == "" || Str(up, "destination") != "local_s3" {
		t.Fatalf("volume_backup.upload_to_s3 = %v", up)
	}
	vbFail(t, "volume_backup.upload_to_s3", map[string]any{"backupId": bkID, "s3DestinationId": destID}, false, 409, "already been uploaded")
	t.MustFail("volume_backup.upload_to_s3", map[string]any{"backupId": bkID, "s3DestinationId": ""}, false)

	remote := vbCreate(t, map[string]any{"volumeName": vol, "destination": "s3", "s3DestinationId": destID})
	if Str(remote, "destination") != "s3" || Str(remote, "remoteSnapshotId") == "" {
		t.Fatalf("backup straight to S3 = %v", remote)
	}
	vbFail(t, "volume_backup.download", map[string]any{"backupId": Str(remote, "id")}, false, 400, "only local volume backups can be downloaded")
	vbFail(t, "volume_backup.upload_to_s3", map[string]any{"backupId": Str(remote, "id"), "s3DestinationId": destID}, false, 400,
		"only successful local volume backups can be uploaded")

	// Every snapshot on the destination already has its record.
	disc := t.Must("volume_backup.discover", map[string]any{"destination": "s3", "s3DestinationId": destID})
	if errs, _ := disc["errors"].([]any); platformNum(disc, "count") != 0 || len(errs) > 0 {
		t.Fatalf("volume_backup.discover s3 = %v, want count 0 and no errors", disc)
	}
	vbFail(t, "volume_backup.discover", map[string]any{"destination": "s3"}, false, 400, "select an S3 destination")
	if local := t.Must("volume_backup.discover", map[string]any{"destination": "local"}); local["count"] == nil {
		t.Fatalf("volume_backup.discover local = %v, want a count", local)
	}
	return Str(remote, "remoteSnapshotId")
}

// vbDiscoverImports discovers the destination's snapshots through a second
// destination on the same bucket and prefix: snapshots are known per
// destination, so discovery records them as new backups of vol (the
// import a count of 0 never shows), and a second discovery imports nothing.
// It runs after vbDelete, whose delete forgot the S3 copy of the local
// backup, so the repository holds one snapshot only: remoteSnap, of the
// backup made straight to S3. The imported record is then deleted, which
// takes the shared snapshot with it (a last discovery through the second
// destination imports nothing again; the first destination's record then
// finds nothing to forget, which Arcane skips), so the second destination
// is free to go.
func vbDiscoverImports(t *T, s3 platformS3, vol, remoteSnap string) {
	t.Helper()
	second := Str(t.Must("s3_destination.create", s3.destination(vbName(t, "s3-again"), "mcpe2e-"+t.Surface[:3], "vb")), "id")
	if second == "" {
		t.Fatal("s3_destination.create of the second destination returned no id")
	}
	platformCleanup(t, "s3_destination.delete", map[string]any{"id": second})
	listed := func() map[string]map[string]any {
		byID := map[string]map[string]any{}
		for _, it := range Items(t.Must("volume_backup.list", map[string]any{"volumeName": vol, "limit": -1})) {
			byID[Str(it, "id")] = it
		}
		return byID
	}
	before := listed()
	disc := t.Must("volume_backup.discover", map[string]any{"destination": "s3", "s3DestinationId": second})
	if errs, _ := disc["errors"].([]any); platformNum(disc, "count") != 1 || len(errs) > 0 {
		t.Fatalf("volume_backup.discover through a second destination = %v, want the one snapshot %s imported", disc, remoteSnap)
	}
	var imported []map[string]any
	for id, it := range listed() {
		if before[id] == nil {
			imported = append(imported, it)
		}
	}
	if len(imported) != 1 {
		t.Fatalf("volume_backup.list of %s gained %v after volume_backup.discover imported 1", vol, imported)
	}
	rec, id := imported[0], Str(imported[0], "id")
	if Str(rec, "remoteSnapshotId") != remoteSnap || Str(rec, "s3DestinationId") != second || Str(rec, "destination") != "s3" {
		t.Fatalf("imported backup %v, want snapshot %s on destination %s", rec, remoteSnap, second)
	}
	if again := t.Must("volume_backup.discover", map[string]any{"destination": "s3", "s3DestinationId": second}); platformNum(again, "count") != 0 {
		t.Fatalf("a second discovery through the second destination = %v, want count 0", again)
	}
	t.MustConfirm("volume_backup.delete", map[string]any{"backupId": id})
	if listed()[id] != nil {
		t.Fatalf("the imported backup %s of %s outlived volume_backup.delete", id, vol)
	}
	// The delete forgot the shared snapshot too (a single delete forgets
	// the remote copy): had it stayed, no record of the second destination
	// would know it now, and this discovery would import it again.
	gone := t.Must("volume_backup.discover", map[string]any{"destination": "s3", "s3DestinationId": second})
	if errs, _ := gone["errors"].([]any); platformNum(gone, "count") != 0 || len(errs) > 0 {
		t.Fatalf("a discovery after deleting the imported backup = %v, want count 0: snapshot %s outlived the delete", gone, remoteSnap)
	}
}

// vbDelete deletes the backup that has an S3 copy: the record and both
// copies go (a discovery of the destination finds nothing to import), and a
// second delete answers 404.
func vbDelete(t *T, vol, bkID, destID string) {
	t.Helper()
	t.MustConfirm("volume_backup.delete", map[string]any{"backupId": bkID})
	if FindItem(Items(t.Must("volume_backup.list", map[string]any{"volumeName": vol, "limit": -1})), "id", bkID) != nil {
		t.Fatalf("volume backup %s still listed after volume_backup.delete", bkID)
	}
	mustFailWithStatus(t, "volume_backup.delete", map[string]any{"backupId": bkID}, true, 404)
	disc := t.Must("volume_backup.discover", map[string]any{"s3DestinationId": destID})
	if platformNum(disc, "count") != 0 {
		t.Fatalf("volume_backup.discover after delete = %v: the S3 copy of %s survived", disc, bkID)
	}
}

// TestVolumeBackupV3_RemotePolicy sets a policy on the agent environment:
// Arcane passes policy_update and policy_get to the agent, so the policy is
// the agent's and manager a's local environment, on the same daemon and
// volume, has none. Backups are not made there (see the file comment).
func TestVolumeBackupV3_RemotePolicy(t *testing.T) {
	EachSurfaceWith(t, Options{Env: Agent}, func(t *T) {
		vol := vbName(t, "remote")
		if got := t.Must("volume.create", map[string]any{"name": vol, "labels": map[string]any{platformLabel: runID}}); Str(got, "name") != vol {
			t.Fatalf("volume.create = %v", got)
		}
		platformCleanup(t, "volume.delete", map[string]any{"volumeName": vol, "force": true})
		platformCleanup(t, "volume_backup.policy_update", map[string]any{"volumeName": vol, "policies": []any{}})

		set := platformList(t.Must("volume_backup.policy_update", map[string]any{"volumeName": vol, "policies": []any{vbPolicy(nil)}}), "policies")
		if len(set) != 1 || Str(set[0], "id") == "" {
			t.Fatalf("volume_backup.policy_update on the agent = %v", set)
		}
		if got := platformList(t.Must("volume_backup.policy_get", map[string]any{"volumeName": vol}), "policies"); len(got) != 1 || Str(got[0], "id") != Str(set[0], "id") {
			t.Fatalf("volume_backup.policy_get on the agent = %v, want %s", got, Str(set[0], "id"))
		}
		if got := platformList(t.Must("volume_backup.policy_get", map[string]any{"volumeName": vol, "environmentId": "0"}), "policies"); len(got) != 0 {
			t.Fatalf("manager a's local environment shows the agent's policy: %v", got)
		}
		if got := Items(t.Must("volume_backup.list", map[string]any{"volumeName": vol})); len(got) != 0 {
			t.Fatalf("volume_backup.list on the agent for a fresh volume = %v", got)
		}
		if got := platformList(t.Must("volume_backup.policy_update", map[string]any{"volumeName": vol, "policies": []any{}}), "policies"); len(got) != 0 {
			t.Fatalf("volume_backup.policy_update [] on the agent = %v", got)
		}
	})
}

// vbFiles reads every regular file of vol with a one-shot busybox
// container, as path (relative to the volume root) to content. The upload
// scenario reads this way rather than through volume.workspace_file_get,
// whose browse helper on manager a outlived volume.delete there.
func vbFiles(t *T, label, vol string) map[string]string {
	t.Helper()
	out := platformRunToExit(t, vbName(t, label), map[string]any{
		"cmd":        []any{"sh", "-c", `cd /data && find . -type f | while read f; do printf 'VBF:%s:%s:VBE\n' "$f" "$(cat "$f")"; done`},
		"hostConfig": map[string]any{"binds": []any{vol + ":/data"}},
	})
	files := map[string]string{}
	for _, m := range vbFileRe.FindAllStringSubmatch(out, -1) {
		files[m[1]] = m[2] + "\n" // $(cat) dropped the file's last newline
	}
	return files
}

// vbFileRe matches a line of vbFiles' output, in the log text or the JSON
// array of lines container.logs returns.
var vbFileRe = regexp.MustCompile(`VBF:\./([^:]+):([^:"\\]*):VBE`)

// vbArchive is a .tar.gz with a.txt, sub/b.txt and cfg/c.txt, the content
// the lifecycle scenario backs up.
func vbArchive(t *T) []byte {
	t.Helper()
	var out bytes.Buffer
	zw := gzip.NewWriter(&out)
	tw := tar.NewWriter(zw)
	for _, d := range []string{"./", "./sub/", "./cfg/"} {
		if err := tw.WriteHeader(&tar.Header{Name: d, Mode: 0o755, Typeflag: tar.TypeDir, ModTime: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	for name, body := range map[string]string{"./a.txt": "hello\n", "./sub/b.txt": "world\n", "./cfg/c.txt": "conf\n"} {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg, ModTime: time.Now()}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// vbAgent enrolls an agent environment of this test's own on manager a, its
// Arcane agent running in the estate's primary daemon (the shared one) with
// /app/data and /tmp on tmpfs and a backup volume of its own, and returns
// its ID, or "" when pulling the agent image was excused (pv3Pull). The
// agent, its environment and its backup volume go when t ends.
func vbAgent(t *testing.T) string {
	t.Helper()
	h := newT(t, "dynamic", Options{Env: Local})
	const repo = "ghcr.io/getarcaneapp/agent"
	if !pv3Pull(t, h, "", repo, estate.ArcaneVersion, true) {
		return ""
	}
	name := fmt.Sprintf("mcpe2e-volume_backup-%s-agent", runID)
	repoVol := name + "-backups"
	// Created here, without Arcane's internal label, so that manager a may
	// delete it; the agent uses an existing backup volume as it is. Its
	// cleanup is registered first, so it runs after the agent is gone.
	if got := h.Call("volume.create", map[string]any{"name": repoVol, "labels": map[string]any{platformLabel: runID}}, false); got.IsError {
		t.Fatalf("volume.create %s: %s", repoVol, got.Text)
	}
	h.Cleanup("volume.delete", map[string]any{"volumeName": repoVol, "force": true})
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
			"ARCANE_ANALYTICS_ENABLED=false", "ARCANE_UPDATE_CHECK_ENABLED=false", "ARCANE_BACKUP_VOLUME_NAME=" + repoVol,
		},
		"labels": map[string]any{platformLabel: runID},
		"hostConfig": map[string]any{
			"networkMode": "host",
			"binds":       []any{"/var/run/docker.sock:/var/run/docker.sock"},
			"mounts": []any{
				map[string]any{"type": "tmpfs", "source": "", "target": "/app/data"},
				map[string]any{"type": "tmpfs", "source": "", "target": "/tmp"},
			},
		},
	}, false)
	ctrID := Str(ctr.Data, "id")
	if ctr.IsError || ctrID == "" {
		t.Fatalf("container.create (agent): %s", ctr.Text)
	}
	h.Cleanup("container.delete", map[string]any{"containerId": ctrID, "force": true, "volumes": true})
	// Runs before the agent is removed: a helper container the agent still
	// runs on its repository would outlive it and keep the volume in use.
	t.Cleanup(func() { vbAwaitHelpers(h, ctrID, repoVol) })
	deadline := time.Now().Add(90 * time.Second)
	for {
		got := h.Call("environment.get", map[string]any{"environmentId": envID}, false)
		if !got.IsError && Str(got.Data, "status") == "online" && Str(got.Data, "connected") == "true" {
			return envID
		}
		if time.Now().After(deadline) {
			logs := h.Call("container.logs", map[string]any{"containerId": ctrID, "tail": "30"}, false)
			t.Fatalf("the volume_backup agent did not come online: %s\nagent logs: %s", got.Text, logs.Text)
		}
		time.Sleep(time.Second)
	}
}

// vbAwaitHelpers waits, for a minute at most, until no container but ctrID
// mounts vol: twice in a row, since the agent runs its helpers one after
// another. It only logs what is left, as every cleanup does.
func vbAwaitHelpers(h *T, ctrID, vol string) {
	h.Helper()
	var left []string
	for free, tries := 0, 0; tries < 60; tries++ {
		got := h.Call("container.list", map[string]any{"includeInternal": true, "includeHidden": true, "limit": 100}, false)
		if got.IsError {
			h.Logf("container.list while waiting for the agent's helpers: %s", got.Text)
			return
		}
		left = nil
		for _, c := range Items(got.Data) {
			if Str(c, "id") != ctrID && strings.Contains(fmt.Sprint(c["mounts"]), vol) {
				left = append(left, Str(c, "id"))
			}
		}
		free++
		if len(left) > 0 {
			free = 0
		}
		if free == 2 {
			return
		}
		time.Sleep(time.Second)
	}
	h.Logf("containers still using %s: %v", vol, left)
}

// vbInvalidUploads uploads a file that is not gzip and a gzip that holds no
// tar archive into vol: each is refused with 400 before anything is
// touched (vol keeps old.txt, no safety backup is taken), and the refusal
// uses the upload session up.
func vbInvalidUploads(t *T, envID, vol string) {
	t.Helper()
	var zipped bytes.Buffer
	zw := gzip.NewWriter(&zipped)
	if _, err := zw.Write(bytes.Repeat([]byte("not a tar archive\n"), 64)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	for _, data := range [][]byte{[]byte("not an archive at all\n"), zipped.Bytes()} {
		upload := vbOn(envID, map[string]any{"volumeName": vol, "uploadId": vbSession(t, envID, vol, data)})
		vbFail(t, "volume_backup.upload", upload, true, 400, "invalid archive")
		vbFail(t, "volume_backup.upload", upload, true, 404, "")
	}
	if got := vbFiles(t, "up-invalid", vol); len(got) != 1 || got["old.txt"] != "old\n" {
		t.Fatalf("%s after the refused uploads holds %v, want old.txt alone", vol, got)
	}
	if n := vbTriggers(t, envID, vol)["safety"]; n != 0 {
		t.Fatalf("the refused uploads took %d safety backups of %s, want none", n, vol)
	}
}

// TestVolumeBackupV3_Upload restores uploaded archives on an agent of its
// own (see the file comment): into an existing volume (a session made for
// another volume and a file that is no .tar.gz archive refused, a safety
// backup first), and into volumes
// composeVolume creates (Compose labels, none when external, 409 when the
// volume exists). A backup made there is the agent's: manager a's local
// environment does not list it.
func TestVolumeBackupV3_Upload(t *testing.T) {
	envID := vbAgent(t)
	if envID == "" {
		return
	}
	EachSurface(t, func(t *T) {
		platformPull(t, "busybox", "1.37")
		archive := vbArchive(t)
		vol, other := vbName(t, "up"), vbName(t, "up-other")
		for _, v := range []string{vol, other} {
			t.Must("volume.create", vbOn(envID, map[string]any{"name": v, "labels": map[string]any{platformLabel: runID}}))
			vbDropVolume(t, v, envID)
		}
		vbShell(t, "up-old", vol, "echo old > /data/old.txt")

		sess := vbSession(t, envID, other, archive)
		vbFail(t, "volume_backup.upload", vbOn(envID, map[string]any{"volumeName": vol, "uploadId": sess}), true, 403, "targets volume "+other)
		vbInvalidUploads(t, envID, vol)
		sess = vbSession(t, envID, vol, archive)
		t.MustConfirm("volume_backup.upload", vbOn(envID, map[string]any{"volumeName": vol, "uploadId": sess}))
		if got := vbFiles(t, "up-read", vol); got["a.txt"] != "hello\n" || got["cfg/c.txt"] != "conf\n" || got["old.txt"] != "" {
			t.Fatalf("%s after volume_backup.upload holds %v, want the archive's files only", vol, got)
		}
		if vbTriggers(t, envID, vol)["safety"] != 1 {
			t.Fatalf("no safety backup of %s on the agent after volume_backup.upload", vol)
		}

		// A backup made on the agent is the agent's own.
		bk := vbCreate(t, vbOn(envID, map[string]any{"volumeName": other}))
		if FindItem(Items(t.Must("volume_backup.list", map[string]any{"volumeName": other})), "id", Str(bk, "id")) != nil {
			t.Fatalf("manager a's local environment lists the agent's backup %s", Str(bk, "id"))
		}

		project := vbName(t, "proj")
		composed := vbName(t, "composed")
		vbDropVolume(t, composed, envID)
		t.MustConfirm("volume_backup.upload", vbOn(envID, map[string]any{
			"volumeName": composed, "uploadId": vbSession(t, envID, composed, archive),
			"composeVolume": map[string]any{"project": project, "key": "data"},
		}))
		got := t.Must("volume.get", map[string]any{"volumeName": composed})
		if labels := fmt.Sprint(got["labels"]); !platformContains(labels, "com.docker.compose.project:"+project, "com.docker.compose.volume:data") {
			t.Fatalf("volume created by composeVolume = %v, want the Compose labels of project %s, key data", got, project)
		}
		if got := vbFiles(t, "composed-read", composed); got["sub/b.txt"] != "world\n" {
			t.Fatalf("volume created by composeVolume holds %v, want the archive's content", got)
		}
		if n := vbTriggers(t, envID, composed)["safety"]; n != 0 {
			t.Fatalf("%d safety backups of a volume composeVolume created, want none", n)
		}

		external := vbName(t, "external")
		vbDropVolume(t, external, envID)
		t.MustConfirm("volume_backup.upload", vbOn(envID, map[string]any{
			"volumeName": external, "uploadId": vbSession(t, envID, external, archive),
			"composeVolume": map[string]any{"project": project, "key": "ext", "external": true},
		}))
		if ext := t.Must("volume.get", map[string]any{"volumeName": external}); strings.Contains(fmt.Sprint(ext["labels"]), "com.docker.compose") {
			t.Fatalf("external volume created by composeVolume has Compose labels: %v", ext)
		}

		vbFail(t, "volume_backup.upload", vbOn(envID, map[string]any{
			"volumeName": other, "uploadId": vbSession(t, envID, other, archive),
			"composeVolume": map[string]any{"project": project, "key": "again"},
		}), true, 409, "already exists")
	})
}
