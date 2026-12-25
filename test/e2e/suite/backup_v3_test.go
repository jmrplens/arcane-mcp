// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
)

// Scenarios of the backup domain for Arcane v3.2.1 on manager b: what the
// served text claims of each action (the refusals of a failed system backup,
// replace-the-list policies and their refusals, the environment selection,
// system-managed volume runs, global project policies and their runs with
// retention, discovery, and the history filters, including the volume-only
// view of a caller without system-backups:list), on every surface.
//
// Every backup scenario runs on manager b only: all Arcane processes of the
// estate keep their backup repositories at the same paths of the same named
// volume (arcane-backups), each with its own key. Manager b runs beside its
// daemon, so a system backup there is accepted and then fails (Arcane cannot
// find its own container): what needs a succeeded system backup runs on the
// private manager (TestPlatform_PrivateManager). Nothing here stores a
// recovery key on manager b (there is no way to remove one): every call that
// needs one sends platformRecoveryKey.

// bkName is a resource name of this domain's scenarios, unique to the run
// and surface: mcpe2e-backup-<run>-<surface>-<label>.
func bkName(t *T, label string) string {
	return fmt.Sprintf("mcpe2e-backup-%s-%s-%s", runID, t.Surface[:3], label)
}

// bkFail runs an action that must fail and checks the error says want
// (case-insensitive).
func bkFail(t *T, id string, params map[string]any, confirm bool, want string) {
	t.Helper()
	msg := t.MustFail(id, params, confirm)
	if !strings.Contains(strings.ToLower(msg), strings.ToLower(want)) {
		t.Fatalf("%s(%v) = %s, want it to say %q", id, params, msg, want)
	}
}

// bkCount reads the number a count-only answer (backup.discover) carries.
func bkCount(t *T, id string, data map[string]any) float64 {
	t.Helper()
	v, ok := data["value"].(float64)
	if !ok {
		t.Fatalf("%s answered no count: %v", id, data)
	}
	return v
}

// bkActivity waits until an activity of the caller's Arcane ends.
func bkActivity(t *T, activityID string, timeout time.Duration) {
	t.Helper()
	t.Eventually(timeout, "activity "+activityID+" to finish", func() bool {
		switch Str(t.Must("activity.get", map[string]any{"activityId": activityID}), "activity.status") {
		case "queued", "running", "":
			return false
		}
		return true
	})
}

// bkSystemRun waits until system backup id leaves status running on the
// caller's Arcane and returns its row.
func bkSystemRun(t *T, id string, timeout time.Duration) map[string]any {
	t.Helper()
	var row map[string]any
	t.Eventually(timeout, "system backup "+id+" to finish", func() bool {
		row = FindItem(Items(t.Must("backup.list", map[string]any{"limit": 100})), "id", id)
		return row != nil && Str(row, "status") != "running"
	})
	return row
}

// bkIDs returns the id of every item.
func bkIDs(items []map[string]any) []string {
	ids := make([]string, 0, len(items))
	for _, it := range items {
		ids = append(ids, Str(it, "id"))
	}
	slices.Sort(ids)
	return ids
}

// TestBackupV3_Manager runs the backup actions manager b allows, with the
// refusals and effects the v3.2.1 text names.
func TestBackupV3_Manager(t *testing.T) {
	s3 := platformStartS3(t)
	EachSurfaceWith(t, Options{Env: BLocal}, func(t *T) {
		platformPull(t, "busybox", "1.37")
		keyStored := bkReads(t)
		bkFailedRun(t, keyStored)
		bkSystemPolicies(t, keyStored)
		destID := bkDiscover(t, s3, keyStored)
		volBackup := bkVolumeRun(t)
		bkStorage(t)
		bkKeyVerify(t)
		bkProjects(t, destID, volBackup)
	})
}

// bkStorage checks backup.storage_stats and backup.storage_stats_refresh
// (Arcane v3.3.0, stats/service.go): every repository entry carries its id,
// kind and destination with counts that are not negative, and a refresh
// answers the same shape (within its 30 s cooldown, the stored figures).
func bkStorage(t *T) {
	t.Helper()
	check := func(what string, data map[string]any) map[string]bool {
		t.Helper()
		ids := map[string]bool{}
		for _, r := range platformList(data, "repositories") {
			if Str(r, "id") == "" || Str(r, "kind") == "" || Str(r, "destination") == "" ||
				platformNum(r, "snapshotCount") < 0 || platformNum(r, "storedBytes") < 0 || platformNum(r, "rawBytes") < 0 {
				t.Fatalf("%s repository entry = %s", what, coreJSON(r))
			}
			ids[Str(r, "id")] = true
		}
		return ids
	}
	stats := t.Must("backup.storage_stats", map[string]any{"environmentId": "0"})
	check("backup.storage_stats", stats)
	fresh := t.Must("backup.storage_stats_refresh", map[string]any{"environmentId": "0"})
	got := check("backup.storage_stats_refresh", fresh)
	again := check("backup.storage_stats_refresh within its cooldown", t.Must("backup.storage_stats_refresh", map[string]any{"environmentId": "0"}))
	if len(again) != len(got) {
		t.Fatalf("backup.storage_stats_refresh twice: %d then %d repositories", len(got), len(again))
	}
	if msg := t.MustFail("backup.storage_stats", map[string]any{"environmentId": "0,0"}, false); !strings.Contains(msg, "environmentId") {
		t.Fatalf("backup.storage_stats with a comma-separated environmentId = %q", msg)
	}
}

// bkKeyVerify checks backup.recovery_key_verify (Arcane v3.3.0,
// VerifyRecoveryKey): the local system and volume repositories are always
// listed, each with a known status, a repository that platformRecoveryKey
// opens with snapshots is invalid for another key, a key in another format
// is refused with 400, and nothing is stored.
func bkKeyVerify(t *T) {
	t.Helper()
	stored := t.Must("backup.policies_get", nil)["recoveryKeyStored"]
	statuses := func(key string) map[string]map[string]any {
		t.Helper()
		out := map[string]map[string]any{}
		for _, r := range platformList(t.Must("backup.recovery_key_verify", map[string]any{"recoveryKey": key}), "repositories") {
			switch Str(r, "status") {
			case "valid", "invalid", "missing", "error":
			default:
				t.Fatalf("backup.recovery_key_verify repository status %s", coreJSON(r))
			}
			out[Str(r, "kind")+"/"+Str(r, "destination")+"/"+Str(r, "s3DestinationId")+"/"+Str(r, "instanceId")] = r
		}
		return out
	}
	mine := statuses(platformRecoveryKey)
	for _, k := range []string{"system/local//", "volumes/local//"} {
		if mine[k] == nil {
			t.Fatalf("backup.recovery_key_verify lists no %s repository: %v", k, mine)
		}
	}
	other := statuses(Str(t.Must("backup.recovery_key_generate", nil), "recoveryKey"))
	for k, r := range mine {
		if Str(r, "status") == "valid" && platformNum(r, "snapshots") > 0 && Str(other[k], "status") != "invalid" {
			t.Fatalf("repository %s opens with platformRecoveryKey (%s) but another key gives %s", k, coreJSON(r), coreJSON(other[k]))
		}
	}
	bkFail(t, "backup.recovery_key_verify", map[string]any{"recoveryKey": "not-a-key"}, false, "8 groups of 6 characters")
	if after := t.Must("backup.policies_get", nil)["recoveryKeyStored"]; after != stored {
		t.Fatalf("backup.recovery_key_verify changed recoveryKeyStored from %v to %v", stored, after)
	}
}

// bkReads checks the reads that need no fixture and returns whether manager
// b stores a recovery key.
func bkReads(t *T) bool {
	t.Helper()
	pol := t.Must("backup.policies_get", nil)
	if len(platformList(pol, "policies")) != 0 {
		t.Fatalf("manager b already has system backup policies (%v); refusing to replace them", pol)
	}
	if pol["localDockerEnabled"] != true {
		t.Fatalf("backup.policies_get on manager b = %v, want localDockerEnabled true", pol)
	}
	stored := pol["recoveryKeyStored"] == true

	// A generated key follows the format and is never stored.
	first := Str(t.Must("backup.recovery_key_generate", nil), "recoveryKey")
	second := Str(t.Must("backup.recovery_key_generate", nil), "recoveryKey")
	if !platformRecoveryKeyRe.MatchString(first) || !platformRecoveryKeyRe.MatchString(second) || first == second {
		t.Fatalf("backup.recovery_key_generate = %q then %q, want two different keys of 8 groups of 6", first, second)
	}
	if again := t.Must("backup.policies_get", nil); (again["recoveryKeyStored"] == true) != stored {
		t.Fatalf("backup.recovery_key_generate changed recoveryKeyStored: %v", again)
	}
	// recovery_key_set needs confirm (its note says why), and Arcane checks
	// the format before anything else.
	bkFail(t, "backup.recovery_key_set", map[string]any{"recoveryKey": first}, false, "re-keyed")
	bkFail(t, "backup.recovery_key_set", map[string]any{"recoveryKey": "not-a-key"}, true, "8 groups of 6 characters")

	if opts := Items(t.Must("backup.options", nil)); len(opts) != 1 || Str(opts[0], "id") != "0" || opts[0]["available"] != true {
		t.Fatalf("backup.options on manager b = %v, want environment 0 alone, available", opts)
	}
	// Volume options leave out buildx state volumes and come sorted
	// case-insensitively.
	vols := Items(t.Must("backup.volume_options", nil))
	for i, v := range vols {
		name := Str(v, "name")
		if strings.HasPrefix(name, "buildx_buildkit_") && strings.HasSuffix(name, "_state") {
			t.Fatalf("backup.volume_options offers the buildx state volume %s", name)
		}
		if i > 0 && strings.ToLower(Str(vols[i-1], "name")) > strings.ToLower(name) {
			t.Fatalf("backup.volume_options is not sorted: %s before %s", Str(vols[i-1], "name"), name)
		}
	}
	return stored
}

// bkFailedRun starts a system backup on manager b, which fails there, and
// checks what every action says of a backup without snapshots.
func bkFailedRun(t *T, keyStored bool) {
	t.Helper()
	bkFail(t, "backup.create", map[string]any{"destination": "local", "recoveryKey": platformRecoveryKey, "selectionMode": "some"}, false,
		"selectionMode must be all, allowlist, or blocklist")
	bkFail(t, "backup.create", map[string]any{"destination": "s3", "recoveryKey": platformRecoveryKey}, false, "select an S3 destination")
	if !keyStored {
		bkFail(t, "backup.create", map[string]any{"destination": "local"}, false, "enter the recovery key")
	}

	started := t.Must("backup.create", map[string]any{"destination": "local", "recoveryKey": platformRecoveryKey})
	id := Str(started, "id")
	if !strings.HasPrefix(id, "system-") || Str(started, "status") != "running" || Str(started, "trigger") != "manual" || Str(started, "activityId") == "" {
		t.Fatalf("backup.create = %v, want system-<uuid>, running, trigger manual, an activity", started)
	}
	platformCleanup(t, "backup.delete", map[string]any{"backupId": id})
	row := bkSystemRun(t, id, 90*time.Second)
	if Str(row, "status") != "failed" || Str(row, "localSnapshotId") != "" {
		t.Fatalf("system backup on manager b = %v, want failed without a snapshot (Arcane runs beside its daemon)", row)
	}
	if !strings.Contains(Str(row, "error"), "could not detect Arcane container") {
		t.Logf("system backup failure text changed (was: could not detect Arcane container): %v", row)
	}

	// list: search matches the error, includeTotal counts.
	if FindItem(Items(t.Must("backup.list", map[string]any{"search": "failed", "limit": 100})), "id", id) == nil {
		t.Fatalf("backup.list search=failed does not show %s", id)
	}
	if res := t.Must("backup.list", map[string]any{"limit": 100}); platformNum(res, "pagination.totalItems") != -1 {
		t.Fatalf("backup.list without includeTotal = %v, want totalItems -1", res["pagination"])
	}
	if res := t.Must("backup.list", map[string]any{"limit": 100, "includeTotal": true}); platformNum(res, "pagination.totalItems") < 1 {
		t.Fatalf("backup.list includeTotal = %v", res["pagination"])
	}
	// history: the run is a system row; type filters, and a comma list
	// matches any of its values.
	sys := FindItem(Items(t.Must("backup.history", map[string]any{"type": "system", "limit": 100})), "id", id)
	if sys == nil || Str(sys, "resourceType") != "system" || Str(sys, "type") != "system" {
		t.Fatalf("backup.history type=system: %s = %v", id, sys)
	}
	if FindItem(Items(t.Must("backup.history", map[string]any{"type": "volume", "limit": 100})), "id", id) != nil {
		t.Fatalf("backup.history type=volume lists the system backup %s", id)
	}
	if FindItem(Items(t.Must("backup.history", map[string]any{"type": "volume,system", "limit": 100})), "id", id) == nil {
		t.Fatalf("backup.history type=volume,system does not list %s", id)
	}

	// Nothing opens, restores or uploads a backup without snapshots.
	bkFail(t, "backup.browse_files", map[string]any{"backupId": id, "recoveryKey": platformRecoveryKey}, false, "only successful system backups can be opened")
	bkFail(t, "backup.restore", map[string]any{"action": "restore", "backupId": id, "recoveryKey": platformRecoveryKey}, false, "replaces its data directory with the backup's")
	bkFail(t, "backup.restore", map[string]any{"action": "restorefiles", "backupId": id, "recoveryKey": platformRecoveryKey}, true, "restorefiles requires paths or selectAll")
	bkFail(t, "backup.restore", map[string]any{"action": "restorefiles", "backupId": id, "recoveryKey": platformRecoveryKey, "paths": []any{"app/compose.yaml"}}, true,
		"only successful system backups can be restored")
	bkFail(t, "backup.restore", map[string]any{"action": "restore", "backupId": id, "recoveryKey": platformRecoveryKey}, true, "only successful system backups can be restored")
	bkFail(t, "backup.upload_to_s3", map[string]any{"backupId": id, "recoveryKey": platformRecoveryKey, "s3DestinationId": "b6e2d0f4-1a3c-4e8b-9d27-5f80c4a1e963"}, false,
		"only successful local system backups can be uploaded")

	// Deleting it needs confirm, but no key; then it is gone.
	bkFail(t, "backup.delete", map[string]any{"backupId": id}, false, "can no longer be restored")
	t.MustConfirm("backup.delete", map[string]any{"backupId": id})
	if FindItem(Items(t.Must("backup.list", map[string]any{"limit": 100})), "id", id) != nil {
		t.Fatalf("system backup %s still listed after backup.delete", id)
	}
	bkFail(t, "backup.delete", map[string]any{"backupId": id}, true, "not found")
}

// bkSystemPolicies covers replace-the-list system backup policies: the
// refusals, a run of a disabled policy (allowed) and its lastRun.
func bkSystemPolicies(t *T, keyStored bool) {
	t.Helper()
	platformCleanup(t, "backup.policies_update", map[string]any{"policies": []any{}})
	policy := func(extra map[string]any) map[string]any {
		p := map[string]any{"enabled": false, "schedule": "0 3 1 1 *", "retentionCount": 2, "localEnabled": true, "s3Enabled": false}
		maps.Copy(p, extra)
		return p
	}
	set := platformList(t.Must("backup.policies_update", map[string]any{"policies": []any{policy(nil)}}), "policies")
	if len(set) != 1 || Str(set[0], "id") == "" || set[0]["enabled"] != false || platformNum(set[0], "retentionCount") != 2 {
		t.Fatalf("backup.policies_update = %v", set)
	}
	pid := Str(set[0], "id")
	// selectionMode all stores no environment IDs.
	if ids, _ := set[0]["environmentIds"].([]any); len(ids) != 0 {
		t.Fatalf("a policy without a selection stores environmentIds %v", ids)
	}
	if !keyStored {
		bkFail(t, "backup.policies_update", map[string]any{"policies": []any{policy(map[string]any{"id": pid, "enabled": true})}}, false,
			"configure a recovery key before enabling scheduled system backups")
	}
	bkFail(t, "backup.policies_update", map[string]any{"policies": []any{policy(map[string]any{"id": "7d4e91a2-c35b-4f60-8e1d-a29b06f3c847"})}}, false,
		"system backup policy not found")
	bkFail(t, "backup.policies_update", map[string]any{"policies": []any{policy(map[string]any{"id": pid}), policy(map[string]any{"id": pid})}}, false,
		"duplicate")
	bkFail(t, "backup.policies_update", map[string]any{"policies": []any{policy(map[string]any{"id": pid, "retentionCount": 3651})}}, false,
		"retentionCount must be between 0 and 3650")
	if got := platformList(t.Must("backup.policies_get", nil), "policies"); len(got) != 1 || Str(got[0], "id") != pid {
		t.Fatalf("a refused update changed the policies: %v", got)
	}

	// A disabled policy runs on demand: the run carries its policyId and
	// becomes its lastRun.
	started := t.Must("backup.create", map[string]any{"policyId": pid, "recoveryKey": platformRecoveryKey})
	runID := Str(started, "id")
	platformCleanup(t, "backup.delete", map[string]any{"backupId": runID})
	row := bkSystemRun(t, runID, 90*time.Second)
	if Str(row, "policyId") != pid {
		t.Fatalf("run of policy %s = %v, want its policyId", pid, row)
	}
	if got := platformList(t.Must("backup.policies_get", nil), "policies"); len(got) != 1 || Str(got[0], "lastRun.id") != runID {
		t.Fatalf("backup.policies_get lastRun after a run of the policy = %v, want %s", got, runID)
	}
	t.MustConfirm("backup.delete", map[string]any{"backupId": runID})
	if got := platformList(t.Must("backup.policies_update", map[string]any{"policies": []any{}}), "policies"); len(got) != 0 {
		t.Fatalf("backup.policies_update with an empty list left %v", got)
	}
}

// bkDiscover creates this surface's S3 destination on the scenario's S3
// server, discovers the system backups there (none: the repository does
// not exist yet) and in manager b's local storage, and returns the
// destination.
func bkDiscover(t *T, s3 platformS3, keyStored bool) string {
	t.Helper()
	dest := t.Must("s3_destination.create", s3.destination(bkName(t, "s3"), "mcpe2e-"+t.Surface[:3], "backup-"+runID))
	destID := Str(dest, "id")
	if destID == "" {
		t.Fatalf("s3_destination.create = %v", dest)
	}
	platformCleanup(t, "s3_destination.delete", map[string]any{"id": destID})
	if n := bkCount(t, "backup.discover", t.Must("backup.discover", map[string]any{
		"destination": "s3", "s3DestinationId": destID, "recoveryKey": platformRecoveryKey,
	})); n != 0 {
		t.Fatalf("backup.discover on an empty S3 destination found %v backups", n)
	}
	if n := bkCount(t, "backup.discover", t.Must("backup.discover", map[string]any{
		"destination": "local", "s3DestinationId": "", "recoveryKey": platformRecoveryKey,
	})); n != 0 {
		// Every system backup on b fails without a snapshot: local
		// storage holds nothing to import.
		t.Fatalf("backup.discover local on manager b imported %v backups", n)
	}
	if !keyStored {
		bkFail(t, "backup.discover", map[string]any{"destination": "s3", "s3DestinationId": destID, "recoveryKey": ""}, false, "enter the recovery key")
	}
	return destID
}

// bkVolumeRun covers system-managed volume backups: a policy selecting one
// volume of this scenario (blank and repeated names dropped), its refusals,
// a run of the disabled policy and its lastRun. It returns the backup the
// run made.
func bkVolumeRun(t *T) string {
	t.Helper()
	vol := bkName(t, "vol")
	t.Must("volume.create", map[string]any{"name": vol, "labels": map[string]any{platformLabel: runID}})
	platformCleanup(t, "volume.delete", map[string]any{"volumeName": vol, "force": true})
	platformCleanupVolumeBackups(t, vol)
	opt := FindItem(Items(t.Must("backup.volume_options", nil)), "name", vol)
	if opt == nil || opt["anonymous"] != false || opt["available"] != true {
		t.Fatalf("backup.volume_options: %s = %v", vol, opt)
	}

	platformRestoreVolumeConfig(t, platformList(t.Must("backup.volume_config_get", nil), "policies"))
	policy := map[string]any{
		"selectionMode": "allowlist", "volumeNames": []any{vol, " ", vol}, "ignoreAnonymous": true, "stopContainers": false,
		"enabled": false, "schedule": "0 4 1 1 *", "retentionCount": 1, "localEnabled": true, "s3Enabled": false,
	}
	set := platformList(t.Must("backup.volume_config_update", map[string]any{"policies": []any{policy}}), "policies")
	if len(set) != 1 || Str(set[0], "id") == "" || fmt.Sprint(set[0]["volumeNames"]) != fmt.Sprint([]any{vol}) || set[0]["stopContainers"] != false {
		t.Fatalf("backup.volume_config_update = %v, want one policy with volumeNames [%s] and stopContainers false", set, vol)
	}
	pid := Str(set[0], "id")
	bad := maps.Clone(policy)
	bad["selectionMode"] = "some"
	bkFail(t, "backup.volume_config_update", map[string]any{"policies": []any{bad}}, false, "selectionMode must be all, allowlist, or blocklist")
	bad["selectionMode"], bad["id"] = "allowlist", "e0a5c3f8-62d1-4b9e-a74c-1f38d92b5e06"
	bkFail(t, "backup.volume_config_update", map[string]any{"policies": []any{bad}}, false, "policy not found")

	custom := map[string]any{"destination": "local", "stopContainers": false, "selectionMode": "allowlist", "volumeNames": []any{vol}, "ignoreAnonymous": true}
	bkFail(t, "backup.volume_run", map[string]any{"policyId": pid, "custom": custom}, false, "select a saved policy or custom configuration, not both")
	noDest := map[string]any{"destination": "", "stopContainers": false, "selectionMode": "allowlist", "volumeNames": []any{vol}, "ignoreAnonymous": true}
	bkFail(t, "backup.volume_run", map[string]any{"custom": noDest}, false, "destination must be local, s3, or local_s3")
	bkFail(t, "backup.volume_run", map[string]any{"policyId": "e0a5c3f8-62d1-4b9e-a74c-1f38d92b5e06"}, false, "policy not found")

	// The policy is disabled, and runs on demand all the same.
	run := t.Must("backup.volume_run", map[string]any{"policyId": pid})
	actID := Str(run, "activityId")
	if actID == "" {
		t.Fatalf("backup.volume_run = %v", run)
	}
	bkActivity(t, actID, 3*time.Minute)
	var made map[string]any
	t.Eventually(60*time.Second, "the system-managed backup of "+vol, func() bool {
		for _, h := range Items(t.Must("backup.history", map[string]any{"search": vol, "type": "volume", "limit": 50})) {
			if Str(h, "resourceName") == vol && strings.HasPrefix(Str(h, "policyId"), "system-volume:"+pid+":") && Str(h, "status") == "succeeded" {
				made = h
				return true
			}
		}
		return false
	})
	if got := platformList(t.Must("backup.volume_config_get", nil), "policies"); len(got) != 1 || Str(got[0], "lastRun.id") != Str(made, "id") {
		t.Fatalf("backup.volume_config_get lastRun = %v, want %s", got, Str(made, "id"))
	}
	t.Must("backup.volume_config_update", map[string]any{"policies": []any{}})
	return Str(made, "id")
}

// bkProjects covers global project backup policies: options before and
// after the project's volume exists, replace-the-list updates and their
// refusals, runs (refused while disabled, retention after two runs), the
// project rows of backup.history and backup.environment_history (and the
// volume-only view of a key without system-backups:list), and project
// discovery.
func bkProjects(t *T, destID, volBackup string) {
	t.Helper()
	if conf := platformList(t.Must("backup.project_config_get", nil), "policies"); len(conf) != 0 {
		t.Fatalf("manager b already has global project backup policies (%v); refusing to replace them", conf)
	}
	platformCleanup(t, "backup.project_config_update", map[string]any{"policies": []any{}})
	name, projID := bkProject(t)
	pid := bkProjectPolicy(t, projID)

	// The run backs up the selected project with the selected volume. Manager
	// b runs beside its daemon, so the backup is recorded and then fails to
	// find Arcane's container (TestPlatform_PrivateManager runs one that
	// succeeds, with retention).
	series := "global-project:" + pid + ":" + projID
	made := bkProjectRun(t, pid, projID, series, "")
	if Str(made, "trigger") != "scheduled" || Str(made, "status") != "failed" || made["files"] != true {
		t.Fatalf("project backup of policy %s on manager b = %v, want trigger scheduled, files, failed (Arcane runs beside its daemon)", pid, made)
	}
	if !strings.Contains(Str(made, "error"), "could not detect Arcane container") {
		t.Logf("project backup failure text changed (was: could not detect Arcane container): %v", made)
	}
	if store := FindItem(platformList(made, "volumes"), "key", "store"); store == nil || store["included"] != true {
		t.Fatalf("project backup of policy %s holds volumes %v, want store included", pid, made["volumes"])
	}
	backupID := Str(made, "id")
	if got := platformList(t.Must("backup.project_config_get", nil), "policies"); len(got) != 1 || Str(got[0], "lastRun.id") != backupID {
		t.Fatalf("backup.project_config_get lastRun = %v, want %s", got, backupID)
	}
	bkProjectHistory(t, name, projID, series, backupID, volBackup)

	// Discovery: every backup is already recorded.
	disc := t.Must("backup.project_discover", map[string]any{"destination": "local"})
	if n, ok := disc["count"].(float64); !ok || n != 0 {
		t.Fatalf("backup.project_discover local = %v, want count 0 (every local project backup is recorded)", disc)
	}
	bkFail(t, "backup.project_discover", map[string]any{"destination": "s3"}, false, "select an S3 destination to discover")
	if res := t.Must("backup.project_discover", map[string]any{"destination": "s3", "s3DestinationId": destID}); res["count"] == nil {
		t.Fatalf("backup.project_discover s3 = %v", res)
	}

	if got := platformList(t.Must("backup.project_config_update", map[string]any{"policies": []any{}}), "policies"); len(got) != 0 {
		t.Fatalf("backup.project_config_update with an empty list left %v", got)
	}
}

// bkProject creates this scenario's project on manager b (one service
// keeping a file in its named volume store) and checks backup.project_options
// before the project is up (store missing) and after; it returns the
// project's name and ID.
func bkProject(t *T) (name, projID string) {
	t.Helper()
	name = bkName(t, "proj")
	compose := "services:\n  app:\n    image: busybox:1.37\n    command: [\"sh\", \"-c\", \"echo kept > /data/f; trap 'exit 0' TERM; while true; do sleep 1; done\"]\n" +
		"    volumes:\n      - store:/data\n    labels:\n      arcane-mcp-e2e: \"" + runID + "\"\nvolumes:\n  store: {}\n"
	created := t.Must("project.create", map[string]any{
		"project":  projJSON(t, map[string]any{"name": name, "composeContent": compose}),
		"manifest": projJSON(t, map[string]any{"fileChanges": []any{}}),
	})
	projID = Str(created, "id")
	if projID == "" {
		t.Fatalf("project.create = %v", created)
	}
	t.Cleanup("project.destroy", map[string]any{"projectId": projID, "removeFiles": true, "removeVolumes": true})
	bkCleanupProjectBackups(t, projID)

	store := func() map[string]any {
		row := FindItem(Items(t.Must("backup.project_options", nil)), "id", projID)
		if row == nil || Str(row, "environmentId") != "0" || Str(row, "name") != name || row["available"] != true {
			t.Fatalf("backup.project_options: project %s = %v", projID, row)
		}
		return FindItem(platformList(row, "volumes"), "key", "store")
	}
	if vol := store(); vol == nil || vol["missing"] != true {
		t.Fatalf("backup.project_options before the project is up: volume store = %v, want missing true", vol)
	}
	if up := t.Must("project.deploy", map[string]any{"action": "up", "projectId": projID}); Str(up, "status") != "completed" {
		t.Fatalf("project.deploy up = %v", up)
	}
	if vol := store(); vol == nil || vol["missing"] == true {
		t.Fatalf("backup.project_options once the project is up: volume store = %v, want it created", vol)
	}
	return name, projID
}

// bkProjectPolicy checks the refusals of backup.project_config_update, sets
// one allowlist policy over the project and its store volume (blank and
// repeated project IDs dropped), checks backup.project_run refuses it while
// disabled, enables it and returns its ID.
func bkProjectPolicy(t *T, projID string) string {
	t.Helper()
	policy := func(extra map[string]any) map[string]any {
		p := map[string]any{
			"selectionMode": "allowlist", "projectIds": []any{projID, " ", projID},
			"volumeSelectionMode": "allowlist", "volumes": []any{map[string]any{"projectId": projID, "key": "store"}},
			"stopContainers": false, "enabled": false, "schedule": "0 3 1 1 *", "retentionCount": 1, "localEnabled": true, "s3Enabled": false,
		}
		maps.Copy(p, extra)
		return p
	}
	upd := func(ps ...map[string]any) []any {
		out := make([]any, len(ps))
		for i, p := range ps {
			out[i] = p
		}
		return out
	}
	// The input schema enumerates both modes, so the server refuses an
	// unknown one before Arcane sees it. A field of policies reads as a
	// credential by its name (volumes[].key, the compose key), so the
	// refusal names the accepted values, not the value sent
	// (internal/toolutil/refused_value.go).
	bkFail(t, "backup.project_config_update", map[string]any{"policies": upd(policy(map[string]any{"selectionMode": "some"}))}, false,
		`selectionMode: enum: the value is none of ["all","allowlist","blocklist"]`)
	bkFail(t, "backup.project_config_update", map[string]any{"policies": upd(policy(map[string]any{"volumeSelectionMode": "some"}))}, false,
		`volumeSelectionMode: enum: the value is none of ["all","allowlist","blocklist"]`)
	bkFail(t, "backup.project_config_update", map[string]any{"policies": upd(policy(map[string]any{"schedule": "0 0 3 * * *"}))}, false, "five fields")
	vbFail(t, "backup.project_config_update", map[string]any{"policies": upd(policy(map[string]any{"id": "e0a5c3f8-62d1-4b9e-a74c-1f38d92b5e06"}))}, false, 400,
		"global project backup policy not found")

	set := platformList(t.Must("backup.project_config_update", map[string]any{"policies": upd(policy(nil))}), "policies")
	if len(set) != 1 || fmt.Sprint(set[0]["projectIds"]) != fmt.Sprint([]any{projID}) || Str(set[0], "volumeSelectionMode") != "allowlist" ||
		len(platformList(set[0], "volumes")) != 1 || set[0]["stopContainers"] != false || set[0]["enabled"] != false {
		t.Fatalf("backup.project_config_update = %v, want projectIds [%s] (blank and repeat dropped), one volume, stopContainers false", set, projID)
	}
	pid := Str(set[0], "id")
	vbFail(t, "backup.project_config_update", map[string]any{"policies": upd(policy(map[string]any{"id": pid}), policy(map[string]any{"id": pid}))}, false, 400, "duplicate")
	if got := platformList(t.Must("backup.project_config_get", nil), "policies"); len(got) != 1 || Str(got[0], "id") != pid {
		t.Fatalf("backup.project_config_get = %v", got)
	}

	bkFail(t, "backup.project_run", map[string]any{"policyId": pid}, false, "enable the backup policy before running it")
	t.Must("backup.project_config_update", map[string]any{"policies": upd(policy(map[string]any{"id": pid, "enabled": true}))})
	return pid
}

// bkProjectHistory finds the project backup second in both histories,
// filtered by type and by resourceType, and checks the volume-only view of
// a key without system-backups:list.
func bkProjectHistory(t *T, name, projID, series, second, volBackup string) {
	t.Helper()
	row := FindItem(Items(t.Must("backup.history", map[string]any{"type": "project", "search": name, "limit": 100})), "id", second)
	if row == nil || Str(row, "resourceType") != "project" || Str(row, "resourceId") != projID || Str(row, "resourceName") != name ||
		row["resourceMissing"] != false || Str(row, "policyId") != series {
		t.Fatalf("backup.history type=project: %s = %v", second, row)
	}
	hist := bkIDs(Items(t.Must("backup.history", map[string]any{"type": "project", "limit": 200})))
	envHist := bkIDs(Items(t.Must("backup.environment_history", map[string]any{"environmentId": "0", "type": "project", "limit": 200})))
	if !slices.Equal(hist, envHist) || !slices.Contains(envHist, second) {
		t.Fatalf("backup.environment_history 0 type=project = %v, want backup.history's %v", envHist, hist)
	}
	byResource := Items(t.Must("backup.environment_history", map[string]any{"environmentId": "0", "resourceType": "project", "limit": 200}))
	if FindItem(byResource, "id", second) == nil || FindItem(byResource, "id", volBackup) != nil {
		t.Fatalf("backup.environment_history resourceType=project = %v, want %s and not the volume backup %s", byResource, second, volBackup)
	}
	bkVolumeReader(t, second, volBackup)
}

// bkProjectRun runs a global project policy, waits for its activity, and
// returns the project's newest backup of the policy (series is its
// policyId, global-project:<policy>:<project>) other than prev, once it
// left status running.
func bkProjectRun(t *T, pid, projID, series, prev string) map[string]any {
	t.Helper()
	run := t.Must("backup.project_run", map[string]any{"policyId": pid})
	if Str(run, "activityId") == "" || Str(run, "status") != "running" {
		t.Fatalf("backup.project_run = %v, want an activity, running", run)
	}
	bkActivity(t, Str(run, "activityId"), 4*time.Minute)
	var made map[string]any
	t.Eventually(90*time.Second, "the policy's project backup", func() bool {
		made = nil
		for _, b := range bkSeries(t, projID, series) {
			if Str(b, "id") != prev && (made == nil || Str(b, "createdAt") > Str(made, "createdAt")) {
				made = b
			}
		}
		return made != nil && Str(made, "status") != "running"
	})
	return made
}

// bkSeries returns a project's backups whose policyId is series.
func bkSeries(t *T, projID, series string) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, b := range Items(t.Must("project_backup.list", map[string]any{"projectId": projID, "limit": 100})) {
		if Str(b, "policyId") == series {
			out = append(out, b)
		}
	}
	return out
}

// bkVolumeReader checks backup.environment_history with an API key holding
// volumes:read alone: on environment 0 it gets volume rows whatever
// resourceType it asks for.
func bkVolumeReader(t *T, projectBackup, volBackup string) {
	t.Helper()
	created := t.Must("api_key.create", map[string]any{
		"name": bkName(t, "reader"), "description": "e2e backup history reader",
		"permissions": []any{map[string]any{"permission": "volumes:read"}},
	})
	id, secret := Str(created, "id"), Str(created, "key")
	if id == "" || secret == "" {
		t.Fatalf("api_key.create = %v", created)
	}
	t.Cleanup("api_key.delete", map[string]any{"id": id})
	as := identityAs(t, arcane.Options{APIKey: secret})
	rows := Items(as.Must("backup.environment_history", map[string]any{"environmentId": "0", "resourceType": "project", "limit": 200}))
	for _, r := range rows {
		if Str(r, "resourceType") != "volume" {
			t.Fatalf("backup.environment_history for a volumes:read key shows a %s row: %v", Str(r, "resourceType"), r)
		}
	}
	if FindItem(rows, "id", volBackup) == nil || FindItem(rows, "id", projectBackup) != nil {
		t.Fatalf("backup.environment_history for a volumes:read key = %v, want the volume backup %s only", rows, volBackup)
	}
}

// bkCleanupProjectBackups deletes, at the end of the scenario, every backup
// of a project (before the project goes: cleanups run in reverse).
func bkCleanupProjectBackups(t *T, projID string) {
	t.T.Cleanup(func() {
		res, err := t.caller.Call(t.Ctx(), "project_backup.list", map[string]any{"projectId": projID, "limit": 100}, false)
		if err != nil || res.IsError {
			return
		}
		for _, b := range Items(res.Data) {
			args := map[string]any{"projectId": projID, "backupId": Str(b, "id")}
			if r, delErr := t.caller.Call(t.Ctx(), "project_backup.delete", args, true); delErr == nil && !r.IsError {
				ledger.cleanup(t, "project_backup.delete", t.Surface)
			} else {
				t.Logf("cleanup project_backup.delete(%v): %v %v", args, delErr, r)
			}
		}
	})
}
