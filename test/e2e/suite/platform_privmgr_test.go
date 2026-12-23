// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"context"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"maps"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/surfacecall"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
	"github.com/jmrplens/arcane-mcp/v3/test/e2e/harness"
)

// The private manager: an Arcane of the backup scenarios' own, run as a
// container inside the estate's primary daemon with that daemon's socket,
// i.e. Arcane running in the Docker it manages, the deployment Arcane's
// system backups assume and the one the estate's managers cannot offer (they
// run beside their daemon). Being private, it can be restored and restarted
// without touching anything the estate or other scenarios rely on. Its data
// and its backup repository (ARCANE_BACKUP_VOLUME_NAME) are volumes of its
// own, never the estate's arcane-backups.

const platformArcaneImage = "ghcr.io/getarcaneapp/manager"

// platformLegacyArcaneVersion is the last Arcane release whose manual system
// backups hold the projects directory (v3.2.0 dropped it, #4997). The
// private manager starts on it, takes one such backup, and moves on to the
// estate's version with the same volumes, so backup.browse_files and
// backup.restore restorefiles have a backup they accept.
const platformLegacyArcaneVersion = "v3.1.1"

type platformPrivate struct {
	BaseURL string // http://<daemon address>:<port>, reached from the test host
	S3      platformS3
	// Data is the volume mounted at /app/data, Project the folder seeded
	// under its projects directory with ProjectCompose as compose.yaml.
	Data, Project, ProjectCompose string
	// Legacy is the system backup taken on platformLegacyArcaneVersion,
	// which holds Project.
	Legacy string
	// Setup is a caller on manager a's local environment, whose daemon runs
	// the private manager: it reads and writes the data volume's files.
	Setup *T
}

// platformPrivateName names the private manager's resources:
// mcpe2e-backup-<run>-priv-<label>.
func platformPrivateName(label string) string {
	return fmt.Sprintf("mcpe2e-backup-%s-priv-%s", runID, label)
}

// platformStartPrivate starts the private manager on
// platformLegacyArcaneVersion with a project folder seeded in its data,
// stores platformRecoveryKey there and takes a system backup, then replaces
// the container with one on the estate's Arcane version (same data, backup
// volume and port), and starts an S3 server beside it. ok is false when an
// image pull was excused (pv3Pull).
func platformStartPrivate(t *testing.T) (priv platformPrivate, ok bool) {
	t.Helper()
	st := platformSetup(t, Local)
	ip := platformDindIP(st)
	for _, tag := range []string{platformLegacyArcaneVersion, estate.ArcaneVersion} {
		if !pv3Pull(t, st, "", platformArcaneImage, tag, true) {
			return priv, false
		}
	}
	platformPull(st, platformS3Image, "latest")
	platformPull(st, "busybox", "1.37")

	data, backups := platformPrivateName("data"), platformPrivateName("backups")
	for _, v := range []string{data, backups} {
		st.platformMust("volume.create", map[string]any{"name": v, "labels": map[string]any{platformLabel: runID}})
	}
	// Volumes go after the containers using them (cleanups run in reverse).
	for _, v := range []string{data, backups} {
		platformCleanup(st, "volume.delete", map[string]any{"volumeName": v, "force": true})
	}
	project := platformPrivateName("app")
	compose := "services:\n  app:\n    image: busybox:1.37\n    command: [\"true\"]\n"
	// Arcane drops to its runtime user (65532 by default) once started.
	platformRunToExit(st, platformPrivateName("seed"), map[string]any{
		"cmd": []any{"sh", "-c", fmt.Sprintf("mkdir -p /app/data/projects/%[1]s && printf '%%s' \"$COMPOSE\" > /app/data/projects/%[1]s/compose.yaml && "+
			"chown -R 65532:65532 /app/data && chmod -R a+rwX /app/data", project)},
		"env":        []any{"COMPOSE=" + compose},
		"hostConfig": map[string]any{"binds": []any{data + ":/app/data"}},
	})

	name := platformPrivateName("arcane")
	port := platformPrivatePort()
	base := "http://" + net.JoinHostPort(ip, strconv.Itoa(port))
	start := func(version string) string {
		id := platformContainer(st, map[string]any{
			"name": name, "image": platformArcaneImage + ":" + version,
			"env": []any{
				"ARCANE_ENCRYPTION_KEY=arcane-mcp-e2e-private-manager-32", "ARCANE_DEFAULT_ADMIN_PASSWORD=" + platformPrivatePassword,
				"ARCANE_ANALYTICS_ENABLED=false", "ARCANE_UPDATE_CHECK_ENABLED=false",
				"ARCANE_BACKUP_VOLUME_NAME=" + backups, "ARCANE_APP_URL=http://localhost:3552",
			},
			// A fixed host port: a restore restarts this container, and the
			// upgrade recreates it.
			"ports":      map[string]any{"3552": strconv.Itoa(port)},
			"hostConfig": map[string]any{"binds": []any{"/var/run/docker.sock:/var/run/docker.sock", data + ":/app/data"}},
		})
		if last, healthy := platformHealthy(st, base, 4*time.Minute); !healthy {
			logs := st.platformMust("container.logs", map[string]any{"containerId": id, "tail": "60"})
			t.Fatalf("private manager on Arcane %s not healthy after 4m (%s); its log:\n%s", version, last, Str(logs, "lines"))
		}
		return id
	}
	// A restore restarts the container; delete it by name too, should its
	// ID ever change.
	platformCleanup(st, "container.delete", map[string]any{"containerId": name, "force": true})

	legacyID := start(platformLegacyArcaneVersion)
	legacy := platformLegacyBackup(st, base)
	// Stopped, not killed: Arcane's actor runtime allows one host per data
	// directory, and a host that never deregisters blocks the next start
	// until its 150 s health deadline passes (pkg/francis/runtime.go).
	st.platformMust("container.lifecycle", map[string]any{"action": "stop", "containerId": legacyID})
	st.platformMust("container.delete", map[string]any{"containerId": legacyID, "force": true})
	start(estate.ArcaneVersion)

	s3id := platformContainer(st, map[string]any{
		"name": platformPrivateName("s3"), "image": platformS3Image + ":latest",
		"entrypoint": []any{"sh", "-c", "mkdir -p /data/mcpe2e-priv && exec versitygw --access " + platformS3Access +
			" --secret " + platformS3Secret + " --port :7070 posix /data"},
		"ports": map[string]any{"7070": ""},
	})
	s3 := platformS3{Endpoint: "http://" + net.JoinHostPort(ip, strconv.Itoa(platformPublicPort(st, s3id, 7070))), Server: s3id}
	return platformPrivate{
		BaseURL: base, S3: s3, Data: data, Project: project, ProjectCompose: compose, Legacy: legacy, Setup: st,
	}, true
}

// platformLegacyBackup stores platformRecoveryKey on the private manager
// while it runs platformLegacyArcaneVersion and takes a local system backup
// there, through Arcane's API (the catalog describes v3.2.1), and returns
// the backup's ID once it succeeded.
func platformLegacyBackup(t *T, base string) string {
	t.Helper()
	client, err := arcane.New(arcane.Options{
		BaseURL: base, Username: platformPrivateUser, Password: platformPrivatePassword,
		Timeout: 120 * time.Second, UserAgent: "arcane-mcp-e2e",
	})
	if err != nil {
		t.Fatal(err)
	}
	send := func(method, path string, body, out any) {
		t.Helper()
		req := arcane.Request{Method: method, Path: path, Session: true}
		if method == http.MethodGet {
			req.Query = url.Values{"limit": {"100"}}
		}
		if body != nil {
			var marshalErr error
			if req.Body, marshalErr = json.Marshal(body); marshalErr != nil {
				t.Fatal(marshalErr)
			}
			req.ContentType = "application/json"
		}
		if callErr := client.JSON(t.Ctx(), req, out); callErr != nil {
			t.Fatalf("Arcane %s %s %s: %v", platformLegacyArcaneVersion, method, path, callErr)
		}
	}
	send(http.MethodPut, "/backups/recovery/key", map[string]any{"recoveryKey": platformRecoveryKey}, nil)
	var run map[string]any
	send(http.MethodPost, "/backups", map[string]any{"destination": "local"}, &run)
	id := Str(run, "id")
	if id == "" {
		t.Fatalf("system backup on Arcane %s = %v", platformLegacyArcaneVersion, run)
	}
	var row map[string]any
	t.Eventually(3*time.Minute, "the system backup on Arcane "+platformLegacyArcaneVersion, func() bool {
		var page map[string]any
		send(http.MethodGet, "/backups", nil, &page)
		raw, _ := page["data"].([]any)
		for _, r := range raw {
			if m, isMap := r.(map[string]any); isMap && Str(m, "id") == id {
				row = m
			}
		}
		return row != nil && Str(row, "status") != "running"
	})
	if Str(row, "status") != "succeeded" || Str(row, "localSnapshotId") == "" {
		t.Fatalf("system backup on Arcane %s = %v", platformLegacyArcaneVersion, row)
	}
	return id
}

// platformPrivateEdgeMTLS covers the agent mTLS assets of a manager with
// ARCANE_AGENT_MTLS_MODE=optional (Arcane v3's name for v2's edge mTLS):
// the deployment snippets of a new agent environment list the generated
// ca.crt (agent.crt only once an agent enrolled with a signing request),
// and the manager's CA, the environment's zip bundle and its ca.crt
// download. An unknown file name answers 404. TestEnvironmentV3_MTLS runs
// it on a manager of its own.
func platformPrivateEdgeMTLS(t *T) {
	name := t.Name("mtls-agent")
	env := t.Must("environment.create", map[string]any{"name": name})
	envID := Str(env, "id")
	if envID == "" {
		t.Fatalf("environment.create = %v", env)
	}
	platformCleanup(t, "environment.delete", map[string]any{"environmentId": envID})
	snip := t.Must("environment.deployment_snippets", map[string]any{"environmentId": envID})
	mtls, _ := snip["mtls"].(map[string]any)
	file := FindItem(platformList(mtls, "files"), "name", "ca.crt")
	if file == nil || !strings.Contains(Str(file, "content"), "BEGIN CERTIFICATE") ||
		!strings.Contains(Str(mtls, "dockerRun"), "ARCANE_AGENT_MTLS_MODE=required") {
		t.Fatalf("deployment snippets with agent mTLS carry no ca.crt: %v", snip)
	}
	ca, _ := platformBlob(t, "environment.mtls_ca_download", nil)
	if !strings.Contains(string(ca), "BEGIN CERTIFICATE") || strings.TrimSpace(string(ca)) != strings.TrimSpace(Str(file, "content")) {
		t.Fatalf("environment.mtls_ca_download = %.80q, want the snippets' ca.crt", ca)
	}
	bundle, _ := platformBlob(t, "environment.mtls_bundle_download", map[string]any{"environmentId": envID})
	if len(bundle) < 4 || string(bundle[:2]) != "PK" {
		t.Fatalf("environment.mtls_bundle_download is not a zip (%d bytes)", len(bundle))
	}
	asset, _ := platformBlob(t, "environment.mtls_file_download", map[string]any{"environmentId": envID, "fileName": "ca.crt"})
	if strings.TrimSpace(string(asset)) != strings.TrimSpace(string(ca)) {
		t.Fatalf("environment.mtls_file_download ca.crt = %.80q, want the CA", asset)
	}
	if msg := t.MustFail("environment.mtls_file_download", map[string]any{"environmentId": envID, "fileName": "agent.key"}, false); !strings.Contains(msg, "not found") {
		t.Fatalf("environment.mtls_file_download of a file that is not generated = %q", msg)
	}
	t.MustConfirm("environment.delete", map[string]any{"environmentId": envID})
}

// platformPrivatePort is the private manager's host port on the estate
// daemon, derived from the run ID so concurrent runs rarely collide.
func platformPrivatePort() int {
	return 20000 + int(crc32.ChecksumIEEE([]byte(runID))%10000)
}

// platformAwaitHealth waits until base answers /api/health from the test
// host. The host reaches the estate daemon's published ports on its compose
// address; a host that cannot is reported plainly.
func platformAwaitHealth(t *T, base string, timeout time.Duration) {
	t.Helper()
	if last, ok := platformHealthy(t, base, timeout); !ok {
		t.Fatalf("private manager %s not healthy after %s (%s); the test host must reach the estate daemon's compose address", base, timeout, last)
	}
}

// platformHealthy is platformAwaitHealth without failing: it reports
// whether base answered, and the last answer or error otherwise.
func platformHealthy(t *T, base string, timeout time.Duration) (last string, ok bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		req, err := http.NewRequestWithContext(t.Ctx(), http.MethodGet, base+"/api/health", http.NoBody)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := http.DefaultClient.Do(req)
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return "", true
			}
			last = resp.Status
		} else {
			last = err.Error()
		}
		time.Sleep(time.Second)
	}
	return last, false
}

// platformPrivateUser and platformPrivatePassword are the private
// manager's default administrator. Arcane v3 has no default password: the
// managers set it with ARCANE_DEFAULT_ADMIN_PASSWORD, and it must pass the
// default password policy.
const (
	platformPrivateUser     = "arcane"
	platformPrivatePassword = "Arcane-e2e-private1" // #nosec G101 -- a throwaway manager's test password.
)

// platformPrivateInProc is platformEachPrivateSurface's in-process server.
func platformPrivateInProc(ctx context.Context, t *testing.T, base, surface string) (*surfacecall.Caller, *harness.AuditLog) {
	t.Helper()
	client, err := arcane.New(arcane.Options{
		BaseURL: base, Username: platformPrivateUser, Password: platformPrivatePassword,
		Timeout: 120 * time.Second, UserAgent: "arcane-mcp-e2e",
	})
	if err != nil {
		t.Fatal(err)
	}
	deps := &toolutil.Deps{Client: client, EnvironmentID: "0", MaxDownloadBytes: 8 << 20}
	var policy toolutil.Policy
	audit := inProcAudit(&policy)
	c, err := surfacecall.Connect(ctx, surface, catalog, deps, policy)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c, audit
}

// platformEachPrivateSurface is EachSurface against the private manager,
// authenticated with the default administrator's session, through the
// selected transport (in process, or the binary over stdio or HTTP).
func platformEachPrivateSurface(t *testing.T, base string, fn func(t *T)) {
	t.Helper()
	for _, surface := range surfacecall.Surfaces {
		t.Run(surface, func(tt *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
			tt.Cleanup(cancel)
			var c *surfacecall.Caller
			var audit *harness.AuditLog
			if launcher != nil {
				rc := remoteCaller(ctx, tt, harness.ServerConfig{
					ArcaneURL: base, Username: platformPrivateUser, Password: platformPrivatePassword,
					EnvironmentID: "0", Surface: surface, MaxDownloadBytes: 8 << 20, Timeout: 120 * time.Second,
				})
				c, audit = rc.Caller, rc.Audit()
			} else {
				c, audit = platformPrivateInProc(ctx, tt, base, surface)
			}
			fn(&T{T: tt, Surface: surface, caller: c, audit: audit, env: Env{"private", "local"}, envID: "0", ctx: ctx})
		})
	}
}

// platformHostCgroup names the estate host's cgroup version for a message.
func platformHostCgroup() string {
	if host == nil || host.CgroupVersion == "" {
		return "of unknown cgroup version"
	}
	return "on cgroup v" + host.CgroupVersion
}

// TestPlatform_PrivateManager covers what needs a succeeded system backup,
// so Arcane running inside the Docker daemon it manages: browsing and
// restoring project files of a backup that holds them (the one taken before
// the upgrade), and browsing the safety backup that restore took; a v3.2.x
// backup, which covers Arcane only; upload to S3 and the refusal of a second
// one; discovery on S3 (a known snapshot, then the same snapshot through a
// second destination) and locally; deleting a succeeded backup; and
// restoring the whole instance.
func TestPlatform_PrivateManager(t *testing.T) {
	priv, ok := platformStartPrivate(t)
	if !ok {
		return
	}
	platformEachPrivateSurface(t, priv.BaseURL, func(t *T) {
		platformPrivateKey(t)
		safety := platformPrivateRestoreFiles(t, priv)
		platformPrivateProjectRun(t, priv)
		bkID := platformPrivateBackup(t)
		platformPrivateS3(t, priv, bkID)
		// A succeeded backup with a local snapshot only: the restorefiles
		// safety backup goes.
		t.MustConfirm("backup.delete", map[string]any{"backupId": safety})
		if FindItem(Items(t.Must("backup.list", map[string]any{"limit": 100})), "id", safety) != nil {
			t.Fatalf("system backup %s still listed after backup.delete", safety)
		}
		bkFail(t, "backup.browse_files", map[string]any{"backupId": safety, "recoveryKey": platformRecoveryKey}, false, "not found")
		platformPrivateRestore(t, priv, bkID)
	})
}

// platformPrivateKey stores platformRecoveryKey, which the private manager
// already holds: the same key again is accepted at once.
func platformPrivateKey(t *T) {
	t.Helper()
	if res := t.MustConfirm("backup.recovery_key_set", map[string]any{"recoveryKey": platformRecoveryKey}); res["configured"] != true {
		t.Fatalf("backup.recovery_key_set = %v", res)
	}
	if pol := t.Must("backup.policies_get", nil); pol["recoveryKeyStored"] != true || pol["localDockerEnabled"] != true {
		t.Fatalf("backup.policies_get on the private manager = %v", pol)
	}
}

// platformPrivateBrowse lists a system backup's project files.
func platformPrivateBrowse(t *T, id string, extra map[string]any) []map[string]any {
	t.Helper()
	args := map[string]any{"backupId": id, "recoveryKey": platformRecoveryKey, "limit": 100}
	maps.Copy(args, extra)
	return Items(t.Must("backup.browse_files", args))
}

// platformPrivateRestoreFiles browses the legacy backup, restores the
// project's compose file from it after changing it, and browses the safety
// backup the restore took (which holds the projects directory too). It
// returns the safety backup.
func platformPrivateRestoreFiles(t *T, priv platformPrivate) string {
	t.Helper()
	legacy := FindItem(Items(t.Must("backup.list", map[string]any{"limit": 100})), "id", priv.Legacy)
	if legacy == nil || Str(legacy, "status") != "succeeded" {
		t.Fatalf("backup.list: the backup taken on Arcane %s = %v", platformLegacyArcaneVersion, legacy)
	}
	composePath := priv.Project + "/compose.yaml"
	top := platformPrivateBrowse(t, priv.Legacy, nil)
	if dir := FindItem(top, "path", priv.Project); dir == nil || Str(dir, "isDirectory") != "true" {
		t.Fatalf("backup.browse_files does not show the project folder %s: %v", priv.Project, top)
	}
	if FindItem(platformPrivateBrowse(t, priv.Legacy, map[string]any{"path": priv.Project}), "path", composePath) == nil {
		t.Fatalf("backup.browse_files %s does not show %s", priv.Project, composePath)
	}
	if FindItem(platformPrivateBrowse(t, priv.Legacy, map[string]any{"search": "compose.yaml"}), "path", composePath) == nil {
		t.Fatalf("backup.browse_files search=compose.yaml does not find %s", composePath)
	}

	file := "projects/" + composePath
	platformRunToExit(priv.Setup, platformPrivateName("mangle-"+t.Surface[:3]), map[string]any{
		"cmd":        []any{"sh", "-c", "echo changed > /app/data/" + file},
		"hostConfig": map[string]any{"binds": []any{priv.Data + ":/app/data"}},
	})
	if got := platformFile(priv.Setup, priv.Data, file); got != "changed\n" {
		t.Fatalf("%s before the restore = %q", file, got)
	}
	bkFail(t, "backup.restore", map[string]any{
		"action": "restorefiles", "backupId": priv.Legacy, "recoveryKey": platformRecoveryKey, "selectAll": true, "paths": []any{composePath},
	}, true, "selectAll cannot be combined with explicit paths")
	before := bkIDs(Items(t.Must("backup.list", map[string]any{"limit": 100})))
	t.MustConfirm("backup.restore", map[string]any{"action": "restorefiles", "backupId": priv.Legacy, "recoveryKey": platformRecoveryKey, "paths": []any{composePath}})
	t.Eventually(60*time.Second, file+" to be restored", func() bool { return platformFile(priv.Setup, priv.Data, file) == priv.ProjectCompose })

	safety := platformNewSafety(t, before)
	if FindItem(platformPrivateBrowse(t, safety, map[string]any{"path": priv.Project}), "path", composePath) == nil {
		t.Fatalf("the restorefiles safety backup %s does not hold %s", safety, composePath)
	}
	return safety
}

// platformNewSafety returns the succeeded safety backup backup.list shows
// that before (sorted IDs) does not hold.
func platformNewSafety(t *T, before []string) string {
	t.Helper()
	rows := Items(t.Must("backup.list", map[string]any{"limit": 100}))
	for _, r := range rows {
		if _, known := slices.BinarySearch(before, Str(r, "id")); !known && Str(r, "trigger") == "safety" && Str(r, "status") == "succeeded" {
			return Str(r, "id")
		}
	}
	t.Fatalf("backup.list shows no new succeeded safety backup: %v", rows)
	return ""
}

// platformPrivateProjectRun runs a global project backup policy over the
// seeded project twice (its files: the project has no volume). Arcane runs
// in its daemon here, so each run's backup succeeds, and with retention 1
// only the newest stays. Project discovery then finds nothing unrecorded.
// The policy and the backup go at the end.
func platformPrivateProjectRun(t *T, priv platformPrivate) {
	t.Helper()
	proj := FindItem(Items(t.Must("project.list", map[string]any{"search": priv.Project, "limit": 20})), "name", priv.Project)
	projID := Str(proj, "id")
	if projID == "" {
		t.Fatalf("project.list on the private manager does not show the seeded project %s", priv.Project)
	}
	bkCleanupProjectBackups(t, projID)
	platformCleanup(t, "backup.project_config_update", map[string]any{"policies": []any{}})
	set := platformList(t.Must("backup.project_config_update", map[string]any{"policies": []any{map[string]any{
		"selectionMode": "allowlist", "projectIds": []any{projID}, "stopContainers": false,
		"enabled": true, "schedule": "0 3 1 1 *", "retentionCount": 1, "localEnabled": true, "s3Enabled": false,
	}}}), "policies")
	// volumeSelectionMode left out is all, and stores no volumes.
	if len(set) != 1 || Str(set[0], "volumeSelectionMode") != "all" || len(platformList(set[0], "volumes")) != 0 {
		t.Fatalf("backup.project_config_update = %v, want one policy with volumeSelectionMode all and no volumes", set)
	}
	pid := Str(set[0], "id")
	series := "global-project:" + pid + ":" + projID
	run := func(prev string) map[string]any { return bkProjectRun(t, pid, projID, series, prev) }
	first := run("")
	if Str(first, "status") != "succeeded" || Str(first, "localSnapshotId") == "" || Str(first, "trigger") != "scheduled" {
		t.Fatalf("project backup of policy %s = %v, want succeeded with a local snapshot", pid, first)
	}
	second := run(Str(first, "id"))
	if Str(second, "status") != "succeeded" {
		t.Fatalf("second project backup of policy %s = %v", pid, second)
	}
	t.Eventually(60*time.Second, "retention 1 to drop the first backup", func() bool {
		var kept []string
		for _, b := range bkSeries(t, projID, series) {
			if Str(b, "status") == "succeeded" {
				kept = append(kept, Str(b, "id"))
			}
		}
		return len(kept) == 1 && kept[0] == Str(second, "id")
	})
	if got := platformList(t.Must("backup.project_config_get", nil), "policies"); len(got) != 1 || Str(got[0], "lastRun.id") != Str(second, "id") {
		t.Fatalf("backup.project_config_get lastRun = %v, want %s", got, Str(second, "id"))
	}
	disc := t.Must("backup.project_discover", map[string]any{"destination": "local"})
	if errs, _ := disc["errors"].([]any); len(errs) != 0 || disc["count"] != float64(0) {
		t.Fatalf("backup.project_discover local = %v, want count 0 and no errors (every backup is recorded)", disc)
	}
	t.Must("backup.project_config_update", map[string]any{"policies": []any{}})
}

// platformPrivateBackup takes a local system backup with the stored key,
// which since Arcane v3.2.0 covers Arcane only, and returns it.
func platformPrivateBackup(t *T) string {
	t.Helper()
	started := t.Must("backup.create", map[string]any{"destination": "local"})
	id := Str(started, "id")
	if !strings.HasPrefix(id, "system-") || Str(started, "trigger") != "manual" {
		t.Fatalf("backup.create = %v", started)
	}
	row := bkSystemRun(t, id, 3*time.Minute)
	if Str(row, "status") != "succeeded" || Str(row, "localSnapshotId") == "" || Str(row, "destination") != "local" {
		t.Fatalf("system backup = %v, want succeeded with a local snapshot", row)
	}
	bkFail(t, "backup.browse_files", map[string]any{"backupId": id, "recoveryKey": platformRecoveryKey}, false, "covers Arcane only")
	bkFail(t, "backup.restore", map[string]any{"action": "restorefiles", "backupId": id, "recoveryKey": platformRecoveryKey, "selectAll": true}, true,
		"covers Arcane only")
	return id
}

// platformPrivateS3 uploads the backup to a new S3 destination, checks a
// second upload is refused, discovers the destination (the snapshot is
// known) and a second destination on the same bucket and prefix (the
// snapshot is recorded again, for that destination), and the local storage.
func platformPrivateS3(t *T, priv platformPrivate, bkID string) {
	t.Helper()
	destination := func(label string) string {
		dest := t.Must("s3_destination.create", priv.S3.destination(bkName(t, label), "mcpe2e-priv", t.Surface[:3]))
		id := Str(dest, "id")
		if id == "" {
			t.Fatalf("s3_destination.create = %v", dest)
		}
		platformCleanup(t, "s3_destination.delete", map[string]any{"id": id})
		return id
	}
	destID := destination("priv-s3")
	up := t.Must("backup.upload_to_s3", map[string]any{"backupId": bkID, "recoveryKey": platformRecoveryKey, "s3DestinationId": destID})
	remote := Str(up, "remoteSnapshotId")
	if remote == "" || Str(up, "destination") != "local_s3" || Str(up, "s3DestinationId") != destID {
		t.Fatalf("backup.upload_to_s3 = %v", up)
	}
	bkFail(t, "backup.upload_to_s3", map[string]any{"backupId": bkID, "recoveryKey": platformRecoveryKey, "s3DestinationId": destID}, false,
		"system backup has already been uploaded")
	discover := func(args map[string]any) float64 {
		return bkCount(t, "backup.discover", t.Must("backup.discover", args))
	}
	if n := discover(map[string]any{"destination": "s3", "s3DestinationId": destID, "recoveryKey": platformRecoveryKey}); n != 0 {
		t.Fatalf("backup.discover re-imported a known snapshot: %v", n)
	}
	// Snapshots are known per destination: through a second destination on
	// the same bucket and prefix the snapshot is recorded once more.
	second := destination("priv-s3-again")
	if n := discover(map[string]any{"destination": "s3", "s3DestinationId": second, "recoveryKey": ""}); n != 1 {
		t.Fatalf("backup.discover through a second destination found %v snapshots, want 1", n)
	}
	imported := FindItem(Items(t.Must("backup.list", map[string]any{"limit": 100})), "id", "remote-"+second+"-"+remote)
	if imported == nil || Str(imported, "status") != "succeeded" || Str(imported, "remoteSnapshotId") != remote {
		t.Fatalf("backup.list: the discovered snapshot = %v", imported)
	}
	if n := discover(map[string]any{"destination": "local", "s3DestinationId": "", "recoveryKey": ""}); n != 0 {
		t.Fatalf("backup.discover local imported %v snapshots, want 0 (every local snapshot is recorded)", n)
	}
}

// platformPrivateRestore restores the whole instance to bkID: everything
// created after the backup (the S3 destinations) is gone, and the
// pre-restore safety backup is listed.
func platformPrivateRestore(t *T, priv platformPrivate, bkID string) {
	t.Helper()
	before := bkIDs(Items(t.Must("backup.list", map[string]any{"limit": 100})))
	dests := len(Items(t.Must("s3_destination.list", map[string]any{"limit": 100})))
	// On a cgroup v1 host, nested in the estate's Docker-in-Docker, the
	// restore stops before touching anything (the host-dependent declaration
	// in cmd/audit_e2e_coverage/declarations.go). Anywhere else it must work.
	args := map[string]any{"action": "restore", "backupId": bkID, "recoveryKey": platformRecoveryKey}
	res := t.Attempt("backup.restore", args, true)
	switch {
	case res.IsError && host != nil && host.CgroupVersion == "1" &&
		strings.Contains(res.Text, "inspect Arcane container") && strings.Contains(res.Text, "No such container"):
		t.Logf("backup.restore hit the declared limit of cgroup v1 hosts: %s", res.Text)
		return
	case res.IsError:
		t.Fatalf("backup.restore (host %s): %s", platformHostCgroup(), res.Text)
	}
	t.Eventually(4*time.Minute, "the restored instance without the post-backup S3 destinations", func() bool {
		r := t.Call("s3_destination.list", map[string]any{"limit": 100}, false)
		return !r.IsError && len(Items(r.Data)) < dests
	})
	platformAwaitHealth(t, priv.BaseURL, 2*time.Minute)
	rows := Items(t.Must("backup.list", map[string]any{"limit": 100}))
	if FindItem(rows, "id", bkID) == nil || FindItem(rows, "id", priv.Legacy) == nil {
		t.Fatalf("backup.list after the restore = %v, want %s and %s", rows, bkID, priv.Legacy)
	}
	platformNewSafety(t, before)
}
