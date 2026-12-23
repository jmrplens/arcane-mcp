// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/rand"
	"io"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Backups run on manager b, and only there. All five Arcane processes of
// the estate share one Docker daemon, and each keeps its backup repositories
// on the same named volume (arcane-backups: Arcane cannot mirror its own
// mounts, as it does not run in that daemon). Two processes writing the same
// rustic repository with different keys would break each other.
const (
	platformS3Image  = "versity/versitygw"
	platformS3Access = "mcpe2e"
	platformS3Secret = "mcpe2e-s3-secret"
	// platformRecoveryKey is the system backup recovery key this group
	// stores on manager b. It is fixed so that reruns can set it again:
	// Arcane refuses to replace a stored key while backups exist.
	platformRecoveryKey = "F2MSWS-K3Y6SH-QAXDSO-AUP57E-7DDBMZ-7YDSXA-PRJIUM-GBCHLH"
)

var platformRecoveryKeyRe = regexp.MustCompile(`^[A-Z2-7]{6}(-[A-Z2-7]{6}){7}$`)

// platformS3 is the S3 server of the backup scenarios.
type platformS3 struct {
	Endpoint string // http://<daemon address>:<port>, reachable from Arcane and from its helpers
	Server   string // container ID
}

// platformStartS3 runs a Versity S3 gateway (posix backend) inside the
// estate daemon, with one bucket per surface. MinIO no longer publishes
// images to Docker Hub or quay.io; Versity's posix backend needs no setup
// beyond a directory per bucket.
func platformStartS3(t *testing.T) platformS3 {
	t.Helper()
	st := platformSetup(t, BLocal)
	ip := platformDindIP(st)
	platformPull(st, platformS3Image, "latest")
	buckets := "/data/mcpe2e-dyn /data/mcpe2e-met /data/mcpe2e-ind"
	id := platformContainer(st, map[string]any{
		"name": st.Name("s3"), "image": platformS3Image + ":latest",
		"entrypoint": []any{"sh", "-c", "mkdir -p " + buckets + " && exec versitygw --access " + platformS3Access +
			" --secret " + platformS3Secret + " --port :7070 posix /data"},
		"ports": map[string]any{"7070": ""},
	})
	s := platformS3{Endpoint: "http://" + net.JoinHostPort(ip, strconv.Itoa(platformPublicPort(st, id, 7070))), Server: id}
	platformAwaitS3(st, s.Endpoint)
	return s
}

// platformAwaitS3 waits until the gateway answers HTTP at endpoint from the
// test host (any status: an unsigned request gets an S3 error), so the first
// destination test does not race versitygw's start. The published port can
// accept connections before the gateway listens (Docker's userland proxy
// holds it), so only an HTTP answer says it is up. 60 seconds is a hang guard, not a
// timing assertion.
func platformAwaitS3(t *T, endpoint string) {
	t.Helper()
	client := &http.Client{Timeout: 5 * time.Second}
	t.Eventually(60*time.Second, "the S3 gateway at "+endpoint+" to answer", func() bool {
		req, err := http.NewRequestWithContext(t.Ctx(), http.MethodGet, endpoint+"/", http.NoBody)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := client.Do(req)
		if err != nil {
			return false
		}
		_ = resp.Body.Close()
		return true
	})
}

func (s platformS3) destination(name, bucket, prefix string) map[string]any {
	return map[string]any{
		"name": name, "bucket": bucket, "prefix": prefix, "region": "us-east-1", "endpoint": s.Endpoint,
		"accessKeyId": platformS3Access, "secretAccessKey": platformS3Secret, "useSsl": false, "forcePathStyle": true,
	}
}

// platformVolumeBackup waits for a volume backup to finish and returns it.
func platformVolumeBackup(t *T, volume, backupID string) map[string]any {
	t.Helper()
	var b map[string]any
	t.Eventually(120*time.Second, "volume backup "+backupID, func() bool {
		b = FindItem(Items(t.Must("volume_backup.list", map[string]any{"volumeName": volume, "limit": 100})), "id", backupID)
		return b != nil && Str(b, "status") != "running"
	})
	if Str(b, "status") != "succeeded" {
		t.Fatalf("volume backup %s = %v", backupID, b)
	}
	return b
}

// platformFile reads a file of a volume, or "" when it does not exist.
func platformFile(t *T, volume, path string) string {
	t.Helper()
	res := t.Call("volume.workspace_file_get", map[string]any{"volumeName": volume, "relativePath": path}, false)
	if res.IsError {
		return ""
	}
	return Str(res.Data, "content")
}

// platformTarGz returns the files of a .tar.gz archive.
func platformTarGz(t *T, data []byte) map[string]string {
	t.Helper()
	zr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("not a gzip archive: %v", err)
	}
	out := map[string]string{}
	tr := tar.NewReader(zr)
	for {
		h, nextErr := tr.Next()
		if nextErr == io.EOF {
			return out
		}
		if nextErr != nil {
			t.Fatalf("read tar: %v", nextErr)
		}
		if h.Typeflag == tar.TypeReg {
			b, _ := io.ReadAll(tr)
			out[strings.TrimPrefix(h.Name, "./")] = string(b)
		}
	}
}

// platformAddToTarGz returns a .tar.gz with the entries of data plus one
// file, named in the same style (with or without "./") as the original.
func platformAddToTarGz(t *T, data []byte, name string, content []byte) []byte {
	t.Helper()
	zr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("not a gzip archive: %v", err)
	}
	var out bytes.Buffer
	zw := gzip.NewWriter(&out)
	tw := tar.NewWriter(zw)
	tr := tar.NewReader(zr)
	prefix := ""
	for {
		h, nextErr := tr.Next()
		if nextErr == io.EOF {
			break
		}
		if nextErr != nil {
			t.Fatalf("read tar: %v", nextErr)
		}
		if strings.HasPrefix(h.Name, "./") {
			prefix = "./"
		}
		body, _ := io.ReadAll(tr)
		if err = tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if _, err = tw.Write(body); err != nil {
			t.Fatal(err)
		}
	}
	h := &tar.Header{Name: prefix + name, Mode: 0o644, Size: int64(len(content)), Typeflag: tar.TypeReg, ModTime: time.Now()}
	if err = tw.WriteHeader(h); err != nil {
		t.Fatal(err)
	}
	if _, err = tw.Write(content); err != nil {
		t.Fatal(err)
	}
	if err = tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err = zw.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// TestPlatform_Backups covers S3 destinations, volume backups (local and
// S3, browse, download, restore, upload of an archive through a chunked
// upload session, policies), system-managed volume backups, and what manager
// b allows of system backups (recovery key, policies, runs: a system
// snapshot needs Arcane to run inside its managed daemon, which
// TestPlatform_PrivateManager provides). A failed scheduled system backup
// also provides a genuinely failed job run, which job.retry_run requeues.
func TestPlatform_Backups(t *testing.T) {
	s3 := platformStartS3(t)
	EachSurfaceWith(t, Options{Env: BLocal}, func(t *T) {
		bucket := "mcpe2e-" + t.Surface[:3]

		destID := platformBackupDestination(t, s3, bucket)
		platformBackupRecoveryKey(t)
		vol, bkID, archive := platformBackupVolume(t)
		platformBackupRestore(t, vol, bkID)
		platformBackupReplicate(t, bkID, destID)
		platformBackupUpload(t, archive)
		platformBackupVolumePolicy(t, vol, destID)
		platformBackupSystemManaged(t, vol, bkID)

		// --- system backups ---
		platformSystemBackups(t, destID)

		// --- the destination can go once nothing uses it ---
		t.Must("volume_backup.policy_update", map[string]any{"volumeName": vol, "policies": []any{}})
		// The backup copied to it goes first (the restores' safety backups
		// stay for platformCleanupVolumeBackups).
		t.MustConfirm("volume_backup.delete", map[string]any{"backupId": bkID})
		if FindItem(Items(t.Must("volume_backup.list", map[string]any{"volumeName": vol, "limit": 100})), "id", bkID) != nil {
			t.Fatalf("volume backup %s still listed after volume_backup.delete", bkID)
		}
		// Arcane v2.17.2 answers an unknown backup 404 (500 before, #4596).
		mustFailWithStatus(t, "volume_backup.delete", map[string]any{"backupId": bkID}, true, 404)
		t.MustConfirm("s3_destination.delete", map[string]any{"id": destID})
		t.MustFail("s3_destination.get", map[string]any{"id": destID}, false)
	})
}

// platformBackupDestination creates an S3 destination on s3 (after testing good and bad
// configurations), reads, lists, renames and tests it, and returns its ID.
func platformBackupDestination(t *T, s3 platformS3, bucket string) string {
	cfg := s3.destination(t.Name("s3"), bucket, "arcane")
	if res := t.Must("s3_destination.test_configuration", cfg); !strings.Contains(Str(res, "message"), "succeeded") {
		t.Fatalf("s3_destination.test_configuration = %v", res)
	}
	bad := s3.destination(t.Name("s3-bad"), bucket, "")
	bad["secretAccessKey"] = "wrong"
	t.MustFail("s3_destination.test_configuration", bad, false)

	dest := t.Must("s3_destination.create", cfg)
	destID := Str(dest, "id")
	if destID == "" || dest["secretConfigured"] != true || Str(dest, "secretAccessKey") != "" {
		t.Fatalf("s3_destination.create = %v (the secret must not be echoed)", dest)
	}
	platformCleanup(t, "s3_destination.delete", map[string]any{"id": destID})
	if got := t.Must("s3_destination.get", map[string]any{"id": destID}); Str(got, "bucket") != bucket || Str(got, "endpoint") != s3.Endpoint {
		t.Fatalf("s3_destination.get = %v", got)
	}
	if FindItem(Items(t.Must("s3_destination.list", map[string]any{"search": t.Name("s3"), "limit": 100})), "id", destID) == nil {
		t.Fatalf("s3_destination.list does not show %s", destID)
	}
	if FindItem(Items(t.Must("s3_destination.options", nil)), "id", destID) == nil {
		t.Fatalf("s3_destination.options does not offer %s", destID)
	}
	renamed := s3.destination(t.Name("s3-renamed"), bucket, "arcane")
	renamed["id"] = destID
	// A rename needs no secret on v3.2.1, and sending secretAccessKey would
	// make the update ask for confirmation (it replaces a stored secret no
	// action reads back): the partial update keeps the saved one.
	delete(renamed, "secretAccessKey")
	if upd := t.Must("s3_destination.update", renamed); Str(upd, "name") != t.Name("s3-renamed") {
		t.Fatalf("s3_destination.update = %v", upd)
	}
	if res := t.Must("s3_destination.test", map[string]any{"id": destID}); !strings.Contains(Str(res, "message"), "succeeded") {
		t.Fatalf("s3_destination.test (saved configuration) = %v", res)
	}
	if res := t.Must("s3_destination.usage", map[string]any{"id": destID}); res["inUse"] != false {
		t.Fatalf("a fresh destination is reported in use: %v", res)
	}
	return destID
}

// platformBackupRecoveryKey generates and stores the recovery key that discovery and
// system backups need.
func platformBackupRecoveryKey(t *T) {
	gen := t.Must("backup.recovery_key_generate", nil)
	if !platformRecoveryKeyRe.MatchString(Str(gen, "recoveryKey")) {
		t.Fatalf("backup.recovery_key_generate = %v", gen)
	}
	if res := t.MustConfirm("backup.recovery_key_set", map[string]any{"recoveryKey": platformRecoveryKey}); res["configured"] != true {
		t.Fatalf("backup.recovery_key_set = %v", res)
	}
	if pol := t.Must("backup.policies_get", nil); pol["recoveryKeyStored"] != true {
		t.Fatalf("backup.policies_get after setting the key = %v", pol)
	}
	t.MustFail("backup.recovery_key_set", map[string]any{"recoveryKey": "not-a-key"}, true)
}

// platformBackupVolume fills a volume with known content, backs it up, browses
// the backup and downloads it; it returns the volume, the backup and the
// downloaded archive.
func platformBackupVolume(t *T) (vol, bkID string, archive []byte) {
	platformPull(t, "busybox", "1.37")
	vol = t.Name("bkvol")
	t.Must("volume.create", map[string]any{"name": vol, "labels": map[string]any{platformLabel: runID}})
	platformCleanup(t, "volume.delete", map[string]any{"volumeName": vol, "force": true})
	platformRunToExit(t, t.Name("bkfill"), map[string]any{
		"cmd":        []any{"sh", "-c", "mkdir -p /data/sub && echo hello > /data/a.txt && echo world > /data/sub/b.txt"},
		"hostConfig": map[string]any{"binds": []any{vol + ":/data"}},
	})

	// --- volume backup: create, browse, download ---
	created := t.Must("volume_backup.create", map[string]any{"volumeName": vol})
	bkID = Str(created, "id")
	if bkID == "" || Str(created, "volumeName") != vol {
		t.Fatalf("volume_backup.create = %v", created)
	}
	platformVolumeBackup(t, vol, bkID)
	platformCleanupVolumeBackups(t, vol)

	files := t.Must("volume_backup.files", map[string]any{"backupId": bkID})
	if !platformContains(Str(files, "items"), `"a.txt"`, `"sub/b.txt"`) {
		t.Fatalf("volume_backup.files = %v", files)
	}
	root := Items(t.Must("volume_backup.browse_files", map[string]any{"backupId": bkID}))
	if FindItem(root, "path", "a.txt") == nil || Str(FindItem(root, "path", "sub"), "isDirectory") != "true" {
		t.Fatalf("volume_backup.browse_files / = %v", root)
	}
	sub := Items(t.Must("volume_backup.browse_files", map[string]any{"backupId": bkID, "path": "sub"}))
	if len(sub) != 1 || Str(sub[0], "path") != "sub/b.txt" {
		t.Fatalf("volume_backup.browse_files sub = %v", sub)
	}
	if res := t.Must("volume_backup.has_path", map[string]any{"backupId": bkID, "path": "sub/b.txt"}); res["exists"] != true {
		t.Fatalf("volume_backup.has_path sub/b.txt = %v", res)
	}
	if res := t.Must("volume_backup.has_path", map[string]any{"backupId": bkID, "path": "missing.txt"}); res["exists"] != false {
		t.Fatalf("volume_backup.has_path missing.txt = %v", res)
	}
	archive, meta := platformBlob(t, "volume_backup.download", map[string]any{"backupId": bkID})
	if got := platformTarGz(t, archive); got["a.txt"] != "hello\n" || got["sub/b.txt"] != "world\n" {
		t.Fatalf("volume_backup.download archive holds %v (%v)", got, meta)
	}
	return vol, bkID, archive
}

// platformBackupRestore restores a selected file, then the whole volume.
func platformBackupRestore(t *T, vol, bkID string) {
	platformRunToExit(t, t.Name("bkmangle"), map[string]any{
		"cmd":        []any{"sh", "-c", "rm /data/a.txt && echo changed > /data/sub/b.txt"},
		"hostConfig": map[string]any{"binds": []any{vol + ":/data"}},
	})
	t.MustConfirm("volume_backup.restore", map[string]any{"action": "restorefiles", "volumeName": vol, "backupId": bkID, "paths": []any{"sub/b.txt"}})
	t.Eventually(60*time.Second, "sub/b.txt to be restored", func() bool { return platformFile(t, vol, "sub/b.txt") == "world\n" })
	if platformFile(t, vol, "a.txt") != "" {
		t.Fatalf("restore_files of sub/b.txt also restored a.txt")
	}
	t.MustConfirm("volume_backup.restore", map[string]any{"action": "restore", "volumeName": vol, "backupId": bkID})
	t.Eventually(60*time.Second, "a.txt to be restored", func() bool { return platformFile(t, vol, "a.txt") == "hello\n" })
}

// platformBackupReplicate replicates the local backup to S3 and discovers backups
// there.
func platformBackupReplicate(t *T, bkID, destID string) {
	up := t.Must("volume_backup.upload_to_s3", map[string]any{"backupId": bkID, "s3DestinationId": destID})
	if Str(up, "remoteSnapshotId") == "" || Str(up, "destination") != "local_s3" {
		t.Fatalf("volume_backup.upload_to_s3 = %v", up)
	}
	if res := t.Must("s3_destination.usage", map[string]any{"id": destID}); res["inUse"] != true {
		t.Fatalf("destination holding a backup is not reported in use: %v", res)
	}
	// The backup just replicated is this instance's own, so discovery finds
	// it already known (count counts new records only); what it must show
	// is a scan of the destination that read every repository there.
	disc := t.Must("volume_backup.discover", map[string]any{"s3DestinationId": destID})
	errs, _ := disc["errors"].([]any)
	if _, ok := disc["count"].(float64); !ok || len(errs) > 0 {
		t.Fatalf("volume_backup.discover = %v", disc)
	}
}

// platformBackupUpload restores an uploaded archive into a second volume.
func platformBackupUpload(t *T, archive []byte) {
	vol2 := t.Name("bkvol2")
	t.Must("volume.create", map[string]any{"name": vol2, "labels": map[string]any{platformLabel: runID}})
	platformCleanup(t, "volume.delete", map[string]any{"volumeName": vol2, "force": true})
	platformCleanupVolumeBackups(t, vol2)
	// Grow the archive past Arcane's 1 MiB minimum chunk, so it travels
	// as two chunks.
	big := make([]byte, 1536<<10)
	_, _ = rand.Read(big)
	upload := platformAddToTarGz(t, archive, "big.bin", big)
	uploadID := platformUploadSession(t, "volume-backup", vol2+".tar.gz", upload)
	// Arcane v2.16.1 refused every upload (its archive check ran GNU "find
	// -quit" in a busybox image, #4464); v2.17.0 restores it (#4487).
	t.MustConfirm("volume_backup.upload", map[string]any{"volumeName": vol2, "uploadId": uploadID})
	t.Eventually(60*time.Second, "the uploaded archive's content in "+vol2, func() bool {
		return platformFile(t, vol2, "a.txt") == "hello\n" && platformFile(t, vol2, "sub/b.txt") == "world\n"
	})
	if ws := t.Must("volume.workspace_get", map[string]any{"volumeName": vol2}); !strings.Contains(Str(ws, "files"), "big.bin") {
		t.Fatalf("%s lacks big.bin from the uploaded archive: %.500v", vol2, ws)
	}
}

// platformBackupVolumePolicy sets, reads and clears a per-volume backup policy.
func platformBackupVolumePolicy(t *T, vol, destID string) {
	if pol := t.Must("volume_backup.policy_get", map[string]any{"volumeName": vol}); len(platformList(pol, "policies")) != 0 {
		t.Fatalf("fresh volume has policies: %v", pol)
	}
	polSet := t.Must("volume_backup.policy_update", map[string]any{"volumeName": vol, "policies": []any{map[string]any{
		"enabled": false, "schedule": "0 3 * * *", "retentionCount": 3, "localEnabled": true, "s3Enabled": true, "s3DestinationId": destID,
	}}})
	ps := platformList(polSet, "policies")
	if len(ps) != 1 || Str(ps[0], "s3DestinationId") != destID || platformNum(ps[0], "retentionCount") != 3 {
		t.Fatalf("volume_backup.policy_update = %v", polSet)
	}
	if got := platformList(t.Must("volume_backup.policy_get", map[string]any{"volumeName": vol}), "policies"); len(got) != 1 {
		t.Fatalf("volume_backup.policy_get after update = %v", got)
	}
	t.Must("volume_backup.policy_update", map[string]any{"volumeName": vol, "policies": []any{}})
}

// platformBackupSystemManaged configures and runs a system-managed backup of vol.
func platformBackupSystemManaged(t *T, vol, bkID string) {
	if FindItem(Items(t.Must("backup.volume_options", nil)), "name", vol) == nil {
		t.Fatalf("backup.volume_options does not offer %s", vol)
	}
	origCfg := platformList(t.Must("backup.volume_config_get", nil), "policies")
	platformRestoreVolumeConfig(t, origCfg)
	cfgSet := t.Must("backup.volume_config_update", map[string]any{"policies": []any{map[string]any{
		"selectionMode": "allowlist", "volumeNames": []any{vol}, "ignoreAnonymous": true,
		"enabled": false, "schedule": "0 4 * * *", "retentionCount": 2, "localEnabled": true, "s3Enabled": false,
	}}})
	cp := platformList(cfgSet, "policies")
	if len(cp) != 1 || !strings.Contains(Str(cp[0], "volumeNames"), vol) || Str(cp[0], "selectionMode") != "allowlist" {
		t.Fatalf("backup.volume_config_update = %v", cfgSet)
	}
	if got := platformList(t.Must("backup.volume_config_get", nil), "policies"); len(got) != 1 || Str(got[0], "id") != Str(cp[0], "id") {
		t.Fatalf("backup.volume_config_get after update = %v", got)
	}
	run := t.Must("backup.volume_run", map[string]any{"custom": map[string]any{
		"destination": "local", "stopContainers": false, "selectionMode": "allowlist", "volumeNames": []any{vol}, "ignoreAnonymous": true,
	}})
	if Str(run, "activityId") == "" {
		t.Fatalf("backup.volume_run = %v", run)
	}
	t.Eventually(120*time.Second, "the system-managed backup of "+vol, func() bool {
		// Arcane v3 lists it with type volume, like a per-volume backup: its
		// policyId tells a system-managed run (system-volume:manual: for a
		// custom one).
		for _, h := range Items(t.Must("backup.history", map[string]any{"search": vol, "limit": 50})) {
			if Str(h, "resourceName") == vol && Str(h, "type") == "volume" && strings.HasPrefix(Str(h, "policyId"), "system-volume:") && Str(h, "status") == "succeeded" {
				return true
			}
		}
		return false
	})
	hist := Items(t.Must("backup.history", map[string]any{"search": vol, "type": "volume", "limit": 50}))
	if FindItem(hist, "id", bkID) == nil {
		t.Fatalf("backup.history type=volume does not list %s: %v", bkID, hist)
	}
}

// platformSystemBackups covers system backups as far as the estate allows.
func platformSystemBackups(t *T, _ string) {
	t.Helper()
	// A manual system backup is accepted, then fails: Arcane must inspect
	// its own container to read /app/data, and it does not run in the daemon
	// it manages.
	started := t.Must("backup.create", map[string]any{"destination": "local", "recoveryKey": platformRecoveryKey})
	sysID := Str(started, "id")
	if !strings.HasPrefix(sysID, "system-") || Str(started, "status") != "running" {
		t.Fatalf("backup.create = %v", started)
	}
	platformCleanup(t, "backup.delete", map[string]any{"backupId": sysID})
	var row map[string]any
	t.Eventually(60*time.Second, "the system backup to finish", func() bool {
		row = FindItem(Items(t.Must("backup.list", map[string]any{"limit": 100})), "id", sysID)
		return row != nil && Str(row, "status") != "running"
	})
	if Str(row, "status") != "failed" || !strings.Contains(Str(row, "error"), "could not detect Arcane container") {
		t.Logf("system backup outcome changed (was: failed, could not detect Arcane container): %v", row)
	}
	// Operations on a backup without a snapshot are refused...
	if msg := t.MustFail("backup.browse_files", map[string]any{"backupId": sysID, "recoveryKey": platformRecoveryKey}, false); msg == "" {
		t.Fatalf("browsing a failed system backup succeeded")
	}
	// ...but deleting the row needs no key.
	t.MustConfirm("backup.delete", map[string]any{"backupId": sysID})
	if FindItem(Items(t.Must("backup.list", map[string]any{"limit": 100})), "id", sysID) != nil {
		t.Fatalf("system backup %s still listed after backup.delete", sysID)
	}

	// Policies: an enabled policy with a yearly schedule registers a job,
	// whose run fails as above; retry requeues that same run.
	orig := platformList(t.Must("backup.policies_get", nil), "policies")
	if len(orig) != 0 {
		t.Fatalf("manager b already has system backup policies (%v); refusing to replace them", orig)
	}
	platformCleanup(t, "backup.policies_update", map[string]any{"policies": []any{}})
	set := t.Must("backup.policies_update", map[string]any{"policies": []any{map[string]any{
		"enabled": true, "schedule": "0 0 1 1 *", "retentionCount": 1, "localEnabled": true, "s3Enabled": false,
	}}})
	pols := platformList(set, "policies")
	if len(pols) != 1 || pols[0]["enabled"] != true || Str(pols[0], "schedule") != "0 0 1 1 *" {
		t.Fatalf("backup.policies_update = %v", set)
	}
	jobID := "system-backup:" + Str(pols[0], "id")
	jobRunID := Str(t.Must("job.run", map[string]any{"action": "run", "jobId": jobID}), "runId")
	first := platformRunTerminal(t, "0", jobID, jobRunID)
	if Str(first, "status") != "failed" {
		t.Fatalf("scheduled system backup run = %v (expected the estate's failure)", first)
	}
	retried := t.Must("job.run_lifecycle", map[string]any{"action": "retry", "jobId": jobID, "runId": jobRunID})
	if Str(retried, "id") != jobRunID || Str(retried, "status") != "queued" {
		t.Fatalf("job.retry_run = %v", retried)
	}
	again := platformRunTerminal(t, "0", jobID, jobRunID)
	if platformNum(again, "attemptCount") < 2 {
		t.Fatalf("retried run has %v attempts: %v", again["attemptCount"], again)
	}
	// Drop the policy and the failed runs it left.
	t.Must("backup.policies_update", map[string]any{"policies": []any{}})
	for _, r := range Items(t.Must("backup.list", map[string]any{"limit": 100})) {
		if Str(r, "policyId") == Str(pols[0], "id") {
			t.MustConfirm("backup.delete", map[string]any{"backupId": Str(r, "id")})
		}
	}
}

// platformCleanupVolumeBackups deletes, at the end of the scenario, every
// backup of a volume (restores leave safety backups behind).
func platformCleanupVolumeBackups(t *T, volume string) {
	t.T.Cleanup(func() {
		res, err := t.caller.Call(t.Ctx(), "volume_backup.list", map[string]any{"volumeName": volume, "limit": 100}, false)
		if err != nil || res.IsError {
			return
		}
		for _, b := range Items(res.Data) {
			if r, delErr := t.caller.Call(t.Ctx(), "volume_backup.delete", map[string]any{"backupId": Str(b, "id")}, true); delErr == nil && !r.IsError {
				ledger.record("volume_backup.delete", t.Surface, true)
			}
		}
	})
}

// platformRestoreVolumeConfig puts the system-managed volume backup
// policies back as they were.
func platformRestoreVolumeConfig(t *T, orig []map[string]any) {
	keep := []string{
		"id", "selectionMode", "volumeNames", "ignoreAnonymous", "enabled", "schedule", "retentionCount",
		"localEnabled", "s3Enabled", "s3DestinationId", "stopContainers",
	}
	policies := make([]any, 0, len(orig))
	for _, p := range orig {
		q := map[string]any{}
		for _, k := range keep {
			if v, ok := p[k]; ok {
				q[k] = v
			}
		}
		if q["volumeNames"] == nil {
			q["volumeNames"] = []any{}
		}
		policies = append(policies, q)
	}
	platformCleanup(t, "backup.volume_config_update", map[string]any{"policies": policies})
}

// platformUploadSession pushes data through a chunked upload session and
// returns the complete session's ID. Along the way it checks the session
// reports its missing chunks, and that an aborted session disappears.
func platformUploadSession(t *T, kind, filename string, data []byte) string {
	t.Helper()
	// An aborted session is gone.
	tmp := t.Must("upload.session_create", map[string]any{"kind": kind, "filename": filename, "size": len(data)})
	t.MustConfirm("upload.session_delete", map[string]any{"kind": kind, "uploadId": Str(tmp, "id")})
	t.MustFail("upload.session_get", map[string]any{"kind": kind, "uploadId": Str(tmp, "id")}, false)

	sess := t.Must("upload.session_create", map[string]any{"kind": kind, "filename": filename, "size": len(data), "chunkSize": 1 << 20})
	id := Str(sess, "id")
	size := int(platformNum(sess, "chunkSize"))
	if id == "" || size <= 0 {
		t.Fatalf("upload.session_create = %v", sess)
	}
	platformCleanup(t, "upload.session_delete", map[string]any{"kind": kind, "uploadId": id})
	for i, off := 0, 0; off < len(data); i, off = i+1, off+size {
		if i == 1 {
			got := t.Must("upload.session_get", map[string]any{"kind": kind, "uploadId": id})
			if got["complete"] == true {
				t.Fatalf("upload session complete after one chunk of several: %v", got)
			}
		}
		end := min(off+size, len(data))
		t.Must("upload.chunk_put", map[string]any{"kind": kind, "uploadId": id, "index": i, "contentBase64": platformB64(data[off:end])})
	}
	if got := t.Must("upload.session_get", map[string]any{"kind": kind, "uploadId": id}); got["complete"] != true {
		t.Fatalf("upload session not complete after every chunk: %v", got)
	}
	return id
}

// TestPlatform_S3DestinationSync pushes an S3 destination list into manager
// b the way a manager syncs its agents. Sync replaces the whole set
// (unlisted destinations are deleted), so it refuses to run if b holds
// destinations of anyone else.
func TestPlatform_S3DestinationSync(t *testing.T) {
	EachSurfaceWith(t, Options{Env: BLocal}, func(t *T) {
		for _, it := range Items(t.Must("s3_destination.list", map[string]any{"limit": 100})) {
			if !strings.HasPrefix(Str(it, "name"), "mcpe2e-") {
				t.Fatalf("manager b holds an S3 destination this test did not create (%v); s3_destination.sync would delete it", it)
			}
		}
		id := platformUUID(t.Name("synced-s3"))
		name := t.Name("synced-s3")
		item := map[string]any{
			"id": id, "name": name, "bucket": "synced", "region": "us-east-1", "endpoint": "http://s3.mcpe2e.invalid",
			"accessKeyId": "a", "secretAccessKey": "s", "useSsl": false, "forcePathStyle": true, "prefix": "p",
			"createdAt": "2026-01-01T00:00:00Z", "updatedAt": "2026-01-01T00:00:00Z",
		}
		platformCleanup(t, "s3_destination.delete", map[string]any{"id": id})
		t.MustConfirm("s3_destination.sync", map[string]any{"destinations": []any{item}})
		got := t.Must("s3_destination.get", map[string]any{"id": id})
		if Str(got, "name") != name || Str(got, "bucket") != "synced" || got["secretConfigured"] != true {
			t.Fatalf("S3 destination after sync = %v", got)
		}
		t.MustConfirm("s3_destination.sync", map[string]any{"destinations": []any{}})
		t.MustFail("s3_destination.get", map[string]any{"id": id}, false)

		platformS3ForgetLocalOnly(t)
	})
}

// platformS3ForgetLocalOnly deletes, with localOnly true (Arcane v3.3.0,
// ForgetS3Destination, #5281), a destination whose bucket does not exist:
// the confirmation note says what localOnly drops, the delete never
// contacts the bucket, and an unknown id answers 404. s3_destination.create
// tests the connection first, so the destination comes from
// s3_destination.sync, which does not (the caller checked that manager b
// holds no other destination). The destination holds no backup records,
// and a delete without localOnly would not contact the bucket either, so
// this checks that Arcane accepts localOnly and the confirmation, not that
// it deletes the S3-only records (read in ForgetS3Destination instead).
func platformS3ForgetLocalOnly(t *T) {
	t.Helper()
	id := platformUUID(t.Name("gone-s3"))
	item := map[string]any{
		"id": id, "name": t.Name("gone-s3"), "bucket": "gone", "region": "us-east-1", "endpoint": "http://s3.mcpe2e.invalid",
		"accessKeyId": "a", "secretAccessKey": "s", "useSsl": false, "forcePathStyle": true,
		"createdAt": "2026-01-01T00:00:00Z", "updatedAt": "2026-01-01T00:00:00Z",
	}
	platformCleanup(t, "s3_destination.delete", map[string]any{"id": id})
	t.MustConfirm("s3_destination.sync", map[string]any{"destinations": []any{item}})
	t.Must("s3_destination.get", map[string]any{"id": id})
	args := map[string]any{"id": id, "localOnly": true}
	if msg := t.MustFail("s3_destination.delete", args, false); !strings.Contains(msg, "With localOnly true") {
		t.Fatalf("s3_destination.delete localOnly without confirm = %q, want the confirmation note", msg)
	}
	t.MustConfirm("s3_destination.delete", args)
	mustFailWithStatus(t, "s3_destination.get", map[string]any{"id": id}, false, 404)
	mustFailWithStatus(t, "s3_destination.delete", args, true, 404)
}
