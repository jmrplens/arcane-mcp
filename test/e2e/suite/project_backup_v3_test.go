// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"fmt"
	"maps"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Scenarios of the project_backup domain for Arcane v3.2.1: what the served
// text claims of each action (create answering 202 with the running backup,
// volume selection and its refusals, stopContainers, list and get and what
// each leaves out, policy validation and the 400 of an unknown policy id,
// the exact restore with its safety backup and redeploy, restore_as_new
// creating a project and refusing to share the original's folder or reuse a
// name, delete forgetting the backup), on every surface.
//
// They run on an Arcane agent of their own (pbAgent), not on the estate's
// managers or agents. A project backup always holds the project's files,
// which Arcane reads through a helper container binding the project folder
// as its own container mounts it (backup.CurrentMounts, SourceMounts):
// manager b runs in a container of the host's daemon, not of the daemon it
// manages, so it finds no container of its own there and every project
// backup it takes fails with "failed to inspect Arcane container mounts:
// could not detect Arcane container". And project backups go to the same
// Rustic repository as volume backups, which every estate Arcane keeps on
// the one volume arcane-backups with its own key (see
// volume_backup_v3_test.go). pbAgent runs inside the estate's primary
// daemon, with its backup repository on a volume of its own and its
// projects directory bound at the same path as in that daemon.

// pbName is a resource name of this domain's scenarios, unique to the run
// and surface: mcpe2e-project_backup-<run>-<surface>-<label>.
func pbName(t *T, label string) string {
	return fmt.Sprintf("mcpe2e-project_backup-%s-%s-%s", runID, t.Surface[:3], label)
}

// pbSeq numbers the one-shot helper containers, whose names must differ.
var pbSeq atomic.Int64

// pbProjectsRoot is the estate daemon's projects volume (docker-compose.yml,
// projects:/e2e-projects), where pbAgent's projects directory is made.
const pbProjectsRoot = "/e2e-projects"

// pbRunOnce runs a shell script in a one-shot busybox container on the
// estate's primary daemon (through manager a's local environment) with
// hostConfig, waits for it to exit and removes it. It reports the exit code
// and the output; usable in a cleanup, it never fails the test itself.
func pbRunOnce(h *T, name string, hostConfig map[string]any, script string) (code, out string) {
	res, err := h.caller.Call(h.ctx, "container.create", map[string]any{
		"name": name, "image": platformBusybox, "cmd": []any{"sh", "-c", script},
		"labels": map[string]any{platformLabel: runID}, "hostConfig": hostConfig,
	}, false)
	if err != nil || res.IsError {
		return "create failed", fmt.Sprint(err, res)
	}
	id := Str(res.Data, "id")
	defer func() {
		_, _ = h.caller.Call(h.ctx, "container.delete", map[string]any{"containerId": id, "force": true}, true)
	}()
	for deadline := time.Now().Add(60 * time.Second); time.Now().Before(deadline); time.Sleep(time.Second) {
		got, getErr := h.caller.Call(h.ctx, "container.get", map[string]any{"containerId": id}, false)
		if getErr == nil && !got.IsError && Str(got.Data, "state.running") == "false" {
			logs, _ := h.caller.Call(h.ctx, "container.logs", map[string]any{"containerId": id, "tail": "50"}, false)
			return Str(got.Data, "state.exitCode"), Str(logs.Data, "lines")
		}
	}
	return "timeout", ""
}

// pbAddrRe matches an IPv4 address nslookup answers.
var pbAddrRe = regexp.MustCompile(`Address(?: \d+)?:\s*(\d+\.\d+\.\d+\.\d+)([^\d.]|$)`)

// pbAgentName is the name of pbAgent's container and environment, and of
// its projects directory under pbProjectsRoot.
func pbAgentName() string {
	return fmt.Sprintf("mcpe2e-project_backup-%s-agent", runID)
}

// pbAgent enrolls an agent environment of this test's own on manager a and
// returns its ID, or "" when pulling the agent image was excused (pv3Pull).
// Its Arcane agent runs in the estate's primary daemon (the shared one),
// /app/data and /tmp on tmpfs, its backup repository on a volume of its own
// mounted at /backups, and its projects directory /e2e-projects/<name>
// bound at the same path as in the daemon, made first and owned by the user
// Arcane drops to (65532), as the estate's own projects directories are.
// It runs on the daemon's default bridge, not the host network, where every
// project backup fails (see the file comment). On the bridge the compose name arcane-a does not
// resolve, so it dials manager a by the address a host-network nslookup
// gives. Everything goes when t ends.
func pbAgent(t *testing.T) string {
	t.Helper()
	h := newT(t, "dynamic", Options{Env: Local})
	const repo = "ghcr.io/getarcaneapp/agent"
	if !pv3Pull(t, h, "", repo, estate.ArcaneVersion, true) {
		return ""
	}
	platformPull(h, "busybox", "1.37")
	name := pbAgentName()
	projects := pbProjectsRoot + "/" + name
	root := map[string]any{"binds": []any{pbProjectsRoot + ":/e"}}
	if code, out := pbRunOnce(h, name+"-mkdir", root, "mkdir -p /e/"+name+" && chown 65532:65532 /e/"+name); code != "0" {
		t.Fatalf("making the agent's projects directory %s: exit %s: %s", projects, code, out)
	}
	// Registered first, so it runs last, once the agent is gone.
	t.Cleanup(func() {
		if code, out := pbRunOnce(h, name+"-rmdir", root, "rm -rf /e/"+name); code != "0" {
			t.Logf("cleanup: removing %s: exit %s: %s", projects, code, out)
		}
	})
	// The trailing dot makes the name fully qualified. Busybox's nslookup
	// asks only <name>.<domain> for each search domain of resolv.conf when
	// the name has no dot, never the bare name, and a GitHub runner's
	// search domain reaches the daemon and its host-network containers:
	// there "nslookup arcane-a" fails with NXDOMAIN for
	// arcane-a.<runner domain> although arcane-a resolves (measured).
	code, out := pbRunOnce(h, name+"-lookup", map[string]any{"networkMode": "host"}, "nslookup arcane-a.")
	var manager string
	for _, m := range pbAddrRe.FindAllStringSubmatch(out, -1) {
		if !strings.HasPrefix(m[1], "127.") {
			manager = m[1]
		}
	}
	if code != "0" || manager == "" {
		t.Fatalf("nslookup arcane-a. in the estate daemon: exit %s: %s", code, out)
	}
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
			"ARCANE_AGENT=true", "ARCANE_AGENT_TOKEN=" + token, "ARCANE_MANAGER_API_URL=http://" + manager + ":3552",
			"ARCANE_ANALYTICS_ENABLED=false", "ARCANE_UPDATE_CHECK_ENABLED=false",
			"ARCANE_BACKUP_VOLUME_NAME=" + name + "-backups", "ARCANE_PROJECTS_DIRECTORY=" + projects,
		},
		"labels": map[string]any{platformLabel: runID},
		"hostConfig": map[string]any{
			"binds": []any{"/var/run/docker.sock:/var/run/docker.sock", projects + ":" + projects},
			"mounts": []any{
				map[string]any{"type": "tmpfs", "source": "", "target": "/app/data"},
				map[string]any{"type": "tmpfs", "source": "", "target": "/tmp"},
				map[string]any{"type": "volume", "source": name + "-backups", "target": "/backups"},
			},
		},
	}, false)
	ctrID := Str(ctr.Data, "id")
	if ctr.IsError || ctrID == "" {
		t.Fatalf("container.create (agent): %s", ctr.Text)
	}
	// volumes=true removes the /backups volume with the container.
	h.Cleanup("container.delete", map[string]any{"containerId": ctrID, "force": true, "volumes": true})
	deadline := time.Now().Add(90 * time.Second)
	for {
		got := h.Call("environment.get", map[string]any{"environmentId": envID}, false)
		if !got.IsError && Str(got.Data, "status") == "online" && Str(got.Data, "connected") == "true" {
			return envID
		}
		if time.Now().After(deadline) {
			logs := h.Call("container.logs", map[string]any{"containerId": ctrID, "tail": "30"}, false)
			t.Fatalf("the project_backup agent did not come online: %s\nagent logs: %s", got.Text, logs.Text)
		}
		time.Sleep(time.Second)
	}
}

// pbCompose is the project of the scenarios: one busybox service that logs
// its marker and sleeps, with a named volume store at /data and, when dir
// is set, the project's own folder dir bound read-only at /files (an
// absolute bind into the project's folder).
func pbCompose(marker, dir string) string {
	bind := ""
	if dir != "" {
		bind = "\n      - " + dir + ":/files:ro"
	}
	return `services:
  app:
    image: busybox:1.37
    command: ["sh", "-c", "echo ` + marker + `; trap 'exit 0' TERM; while true; do sleep 1; done"]
    volumes:
      - store:/data` + bind + `
    labels:
      arcane-mcp-e2e: "` + runID + `"
volumes:
  store: {}
`
}

// pbShell runs a shell command in a one-shot busybox container with vol at
// /data and returns its output. It runs through manager a's local
// environment, on the daemon the agent manages.
func pbShell(t *T, vol, script string) string {
	t.Helper()
	return platformRunToExit(t, pbName(t, fmt.Sprintf("sh%d", pbSeq.Add(1))), map[string]any{
		"cmd":        []any{"sh", "-c", script},
		"hostConfig": map[string]any{"binds": []any{vol + ":/data"}},
	})
}

// pbFiles reads every regular file of vol, as path (relative to the volume
// root) to content.
func pbFiles(t *T, vol string) map[string]string {
	t.Helper()
	out := pbShell(t, vol, `cd /data && find . -type f | while read f; do printf 'PBF:%s:%s:PBE\n' "$f" "$(cat "$f")"; done`)
	files := map[string]string{}
	for _, m := range pbFileRe.FindAllStringSubmatch(out, -1) {
		files[m[1]] = m[2]
	}
	return files
}

// pbFileRe matches a line of pbFiles' output, in the log text or the JSON
// array of lines container.logs returns.
var pbFileRe = regexp.MustCompile(`PBF:\./([^:]+):([^:"\\]*):PBE`)

// pbFinished waits for a backup of project to leave status running and
// returns it as get answers it.
func pbFinished(t *T, env, project, id string) map[string]any {
	t.Helper()
	var b map[string]any
	t.Eventually(150*time.Second, "project backup "+id+" to finish", func() bool {
		b = t.Must("project_backup.get", vbOn(env, map[string]any{"projectId": project, "backupId": id}))
		return Str(b, "status") != "running"
	})
	return b
}

// pbCreate starts a backup, checks the 202 answer (the running manual
// backup with its activityId) and returns the finished backup, which must
// have succeeded. Since Arcane v3.3.0 (#5262) another Arcane on the shared
// daemon keeps this one's Rustic helpers at startup, so a backup that lost
// its helper is no longer made again.
func pbCreate(t *T, env string, params map[string]any) map[string]any {
	t.Helper()
	project := Str(params, "projectId")
	created := pbRun(t, "project_backup.create", vbOn(env, maps.Clone(params)), false)
	id := Str(created, "id")
	if id == "" || Str(created, "projectId") != project || Str(created, "status") != "running" || Str(created, "activityId") == "" ||
		Str(created, "trigger") != "manual" {
		t.Fatalf("project_backup.create(%v) = %v, want the running manual backup with an activityId", params, created)
	}
	b := pbFinished(t, env, project, id)
	if Str(b, "status") != "succeeded" {
		t.Fatalf("project backup %s = %v", id, b)
	}
	return b
}

// pbBusy is how a call is refused while the project's previous backup or
// restore still holds it: Arcane marks a backup finished and ends a
// restore's activity a moment before it releases the project (the watcher
// goroutine of StartBackup), so a call made right after may get 409.
const pbBusy = "a backup or restore of this project is already running"

// pbRun runs a project_backup action that must succeed and that follows
// another run: the project still held by the run before (pbBusy) is
// retried, for 60s at most; any other failure fails the scenario.
func pbRun(t *T, id string, params map[string]any, confirm bool) map[string]any {
	t.Helper()
	for deadline := time.Now().Add(60 * time.Second); ; {
		res := t.Attempt(id, params, confirm)
		if !res.IsError {
			return res.Data
		}
		if time.Now().After(deadline) || !strings.Contains(res.Text, pbBusy) {
			t.Fatalf("%s(%v) failed: %s", id, params, res.Text)
		}
		t.Logf("%s: retrying: %s", id, res.Text)
		time.Sleep(2 * time.Second)
	}
}

// pbFail runs an action that must fail with Arcane answering status (0: any
// failure, e.g. one the server refuses itself) and a text holding want, as
// vbFail does.
func pbFail(t *T, id string, params map[string]any, confirm bool, status int, want string) {
	t.Helper()
	vbFail(t, id, params, confirm, status, want)
}

// pbStore returns the entry of the store volume in a backup or options
// answer.
func pbStore(data map[string]any) map[string]any {
	return FindItem(platformList(data, "volumes"), "key", "store")
}

// pbDropBackups deletes, at the end of the scenario and before the project
// is destroyed, every backup of project still listed (manual ones and the
// safety backups restores take).
func pbDropBackups(t *T, env, project string) {
	t.T.Cleanup(func() {
		res, err := t.caller.Call(t.ctx, "project_backup.list", vbOn(env, map[string]any{"projectId": project, "limit": -1}), false)
		if err != nil || res.IsError {
			t.Logf("cleanup project_backup.list(%s): %v %v", project, err, res)
			return
		}
		for _, b := range Items(res.Data) {
			args := vbOn(env, map[string]any{"projectId": project, "backupId": Str(b, "id")})
			for attempt := 1; attempt <= 3; attempt++ {
				del, delErr := t.caller.Call(t.ctx, "project_backup.delete", args, true)
				if delErr == nil && !del.IsError {
					ledger.cleanup(t, "project_backup.delete", t.Surface)
					break
				}
				if delErr != nil || attempt == 3 || !strings.Contains(del.Text, pbBusy) {
					t.Logf("cleanup project_backup.delete(%v): %v %v", args, delErr, del)
					break
				}
				time.Sleep(3 * time.Second)
			}
		}
	})
}

// pbProject creates the scenario's project on env: pbCompose with the
// project's own folder bound at /files (the path project.create answers)
// and an .env. Its backups are deleted and it is destroyed with its files
// and volumes at the end.
func pbProject(t *T, env string) (id, path string) {
	t.Helper()
	name := pbName(t, "app")
	created := t.Must("project.create", vbOn(env, map[string]any{
		"project":  projJSON(t, map[string]any{"name": name, "composeContent": pbCompose("v1-"+name, ""), "envContent": "MARK=v1\n"}),
		"manifest": projJSON(t, map[string]any{"fileChanges": []any{}}),
	}))
	id, path = Str(created, "id"), Str(created, "path")
	if id == "" || Str(created, "name") != name || path == "" {
		t.Fatalf("project.create = %v", created)
	}
	t.Cleanup("project.destroy", vbOn(env, map[string]any{"projectId": id, "removeFiles": true, "removeVolumes": true}))
	pbDropBackups(t, env, id)
	t.MustConfirm("project.update", vbOn(env, map[string]any{"projectId": id, "composeContent": pbCompose("v1-"+name, path)}))
	return id, path
}

// TestProjectBackupV3_Lifecycle runs every project_backup action on an
// agent of its own (pbAgent, see the file comment), with the refusals and
// effects the v3.2.1 text names.
func TestProjectBackupV3_Lifecycle(t *testing.T) {
	env := pbAgent(t)
	if env == "" {
		return
	}
	EachSurface(t, func(t *T) {
		id, path := pbProject(t, env)
		vol := pbOptionsBeforeDeploy(t, env, id)

		if up := t.Must("project.deploy", vbOn(env, map[string]any{"action": "up", "projectId": id})); Str(up, "status") != "completed" {
			t.Fatalf("project.deploy up = %v", up)
		}
		pbShell(t, vol, "echo keep-v1 > /data/keep.txt")
		pbOptionsDeployed(t, env, id, vol)
		pbPolicies(t, env, id)

		files, full := pbCreateAndRead(t, env, id)
		pbRestore(t, env, id, vol, path, Str(files, "id"), Str(full, "id"))
		pbRestoreAsNew(t, env, id, path, Str(full, "id"))
		pbDelete(t, env, id, Str(files, "id"))
	})
}

// pbOptionsBeforeDeploy reads the options of the project before its first
// deploy (store not created yet, the project not running), checks that a
// backup of the missing volume is refused, and returns the volume's Docker
// name.
func pbOptionsBeforeDeploy(t *T, env, id string) string {
	t.Helper()
	opts := t.Must("project_backup.options", vbOn(env, map[string]any{"projectId": id}))
	store := pbStore(opts)
	vol := Str(store, "name")
	if store == nil || !strings.HasSuffix(vol, "_store") || Str(store, "kind") != "named" || store["missing"] != true || store["included"] != false || opts["running"] != false {
		t.Fatalf("project_backup.options before the first deploy = %v, want store named, missing, not included, and running false", opts)
	}
	pbFail(t, "project_backup.create", vbOn(env, map[string]any{"projectId": id, "volumes": []any{"store"}}), false, 400, "has not been created yet")
	return vol
}

// pbOptionsDeployed reads the options of the running project: store
// included, running true, the same answer as project.export_options.
func pbOptionsDeployed(t *T, env, id, vol string) {
	t.Helper()
	opts := t.Must("project_backup.options", vbOn(env, map[string]any{"projectId": id}))
	store := pbStore(opts)
	if store == nil || Str(store, "name") != vol || store["included"] != true || store["missing"] == true || store["backupStore"] == true || opts["running"] != true {
		t.Fatalf("project_backup.options of the running project = %v, want store included and running true", opts)
	}
	exp := t.Must("project.export_options", vbOn(env, map[string]any{"projectId": id}))
	if fmt.Sprint(exp["volumes"]) != fmt.Sprint(opts["volumes"]) || exp["running"] != opts["running"] {
		t.Fatalf("project.export_options = %v, project_backup.options = %v: want the same answer", exp, opts)
	}
}

// pbPolicy is a valid disabled local policy of the store volume, plus
// extra fields. A policy is never left enabled: its schedule would back up
// on its own.
func pbPolicy(extra map[string]any) map[string]any {
	p := map[string]any{
		"enabled": false, "schedule": "0 3 * * *", "retentionCount": 7, "localEnabled": true, "s3Enabled": false,
		"stopContainers": false, "volumes": []any{"store"},
	}
	maps.Copy(p, extra)
	return p
}

// pbGhost is a project ID no project has.
const pbGhost = "0f6e2d4c-8a1b-4c3d-9e5f-7a6b5c4d3e2f"

// pbPolicies creates, updates and removes a disabled policy and checks the
// refusals of policies_update and the unknown project answers.
func pbPolicies(t *T, env, id string) {
	t.Helper()
	on := func(args map[string]any) map[string]any { return vbOn(env, args) }
	pol := t.Must("project_backup.policies_get", on(map[string]any{"projectId": id}))
	if _, ok := pol["s3Available"].(bool); !ok || len(platformList(pol, "policies")) != 0 {
		t.Fatalf("project_backup.policies_get of a fresh project = %v, want no policies and s3Available", pol)
	}
	set := platformList(t.Must("project_backup.policies_update", on(map[string]any{"projectId": id, "policies": []any{pbPolicy(nil)}})), "policies")
	if len(set) != 1 || Str(set[0], "id") == "" || platformNum(set[0], "retentionCount") != 7 || set[0]["enabled"] != false ||
		set[0]["stopContainers"] != false || set[0]["localEnabled"] != true || Str(set[0], "schedule") != "0 3 * * *" || fmt.Sprint(set[0]["volumes"]) != "[store]" {
		t.Fatalf("project_backup.policies_update = %v, want the new disabled policy as sent", set)
	}
	pid := Str(set[0], "id")
	platformCleanup(t, "project_backup.policies_update", on(map[string]any{"projectId": id, "policies": []any{}}))
	if got := platformList(t.Must("project_backup.policies_get", on(map[string]any{"projectId": id})), "policies"); len(got) != 1 || Str(got[0], "id") != pid {
		t.Fatalf("project_backup.policies_get after the update = %v, want %s", got, pid)
	}
	pbPolicyRefusals(t, env, id, pid)

	upd := platformList(t.Must("project_backup.policies_update", on(map[string]any{"projectId": id, "policies": []any{pbPolicy(map[string]any{"id": pid, "retentionCount": 3})}})), "policies")
	if len(upd) != 1 || Str(upd[0], "id") != pid || platformNum(upd[0], "retentionCount") != 3 {
		t.Fatalf("project_backup.policies_update in place = %v, want %s with retentionCount 3", upd, pid)
	}
	if got := platformList(t.Must("project_backup.policies_update", on(map[string]any{"projectId": id, "policies": []any{}})), "policies"); len(got) != 0 {
		t.Fatalf("project_backup.policies_update [] = %v", got)
	}
	if got := platformList(t.Must("project_backup.policies_get", on(map[string]any{"projectId": id})), "policies"); len(got) != 0 {
		t.Fatalf("project_backup.policies_get after [] = %v", got)
	}
}

// pbPolicyRefusals checks that policies_update refuses invalid lists (400,
// an id of no policy of the project and a repeated one among them) and an
// unknown project (404), that policies_get answers an unknown project with an empty list,
// and that the project's one policy pid is left as it was.
func pbPolicyRefusals(t *T, env, id, pid string) {
	t.Helper()
	on := func(args map[string]any) map[string]any { return vbOn(env, args) }
	bad := map[string]map[string]any{
		"a six-field cron":         pbPolicy(map[string]any{"schedule": "0 0 3 * * *"}),
		"retentionCount 4000":      pbPolicy(map[string]any{"retentionCount": 4000}),
		"no target":                pbPolicy(map[string]any{"localEnabled": false}),
		"s3 without a destination": pbPolicy(map[string]any{"s3Enabled": true}),
	}
	for what, p := range bad {
		if msg := t.MustFail("project_backup.policies_update", on(map[string]any{"projectId": id, "policies": []any{p}}), false); statusOf(msg) != 400 {
			t.Fatalf("project_backup.policies_update with %s = %s, want HTTP 400", what, msg)
		}
	}
	pbFail(t, "project_backup.policies_update", on(map[string]any{"projectId": id, "policies": []any{pbPolicy(map[string]any{"volumes": []any{"nope"}})}}),
		false, 400, "has no volume nope")
	// An id of no policy of the project, and the same id twice (Reconcile,
	// backend/internal/backup/service.go:1296 and :1301 at v3.5.0).
	pbFail(t, "project_backup.policies_update", on(map[string]any{"projectId": id, "policies": []any{pbPolicy(map[string]any{"id": "b3e1f0a2-6c4d-4e8f-9a7b-2d5c8e1f4a90"})}}),
		false, 400, "project backup policy not found")
	pbFail(t, "project_backup.policies_update", on(map[string]any{"projectId": id, "policies": []any{pbPolicy(map[string]any{"id": pid}), pbPolicy(map[string]any{"id": pid})}}),
		false, 400, "duplicate project backup policy")
	pbFail(t, "project_backup.policies_update", on(map[string]any{"projectId": pbGhost, "policies": []any{pbPolicy(nil)}}), false, 404, "")
	if got := platformList(t.Must("project_backup.policies_get", on(map[string]any{"projectId": pbGhost})), "policies"); len(got) != 0 {
		t.Fatalf("project_backup.policies_get of an unknown project = %v, want an empty list", got)
	}
	if got := platformList(t.Must("project_backup.policies_get", on(map[string]any{"projectId": id})), "policies"); len(got) != 1 || Str(got[0], "id") != pid || platformNum(got[0], "retentionCount") != 7 {
		t.Fatalf("policies after refused updates = %v, want only %s as created", got, pid)
	}
}

// pbStartedAt is when the one container of Compose project compose last
// started (read through manager a's local environment, on the same daemon).
func pbStartedAt(t *T, compose string) string {
	t.Helper()
	ctrs := Items(t.Must("container.list", map[string]any{"label": "com.docker.compose.project=" + compose, "limit": 10}))
	if len(ctrs) != 1 {
		t.Fatalf("Compose project %s has %d containers, want 1: %v", compose, len(ctrs), ctrs)
	}
	got := t.Must("container.get", map[string]any{"containerId": Str(ctrs[0], "id")})
	if Str(got, "state.running") != "true" {
		t.Fatalf("the container of Compose project %s is not running: %v", compose, got)
	}
	return Str(got, "state.startedAt")
}

// pbCreateAndRead checks the refusals of create, makes a files-only backup
// taken live and a full one that stops the project, and checks what list
// and get say of them.
func pbCreateAndRead(t *T, env, id string) (files, full map[string]any) {
	t.Helper()
	on := func(args map[string]any) map[string]any { return vbOn(env, args) }
	pbFail(t, "project_backup.create", on(map[string]any{"projectId": id, "volumes": []any{"nope"}}), false, 400, "has no volume nope")
	pbFail(t, "project_backup.create", on(map[string]any{"projectId": id, "destination": "s3"}), false, 400, "select an S3 destination")

	compose := pbName(t, "app")
	started := pbStartedAt(t, compose)
	files = pbCreate(t, env, map[string]any{"projectId": id, "volumes": []any{}, "stopContainers": false})
	if files["files"] != true || files["stoppedContainers"] != false || Str(files, "destination") != "local" {
		t.Fatalf("files-only live backup = %v, want files true, stoppedContainers false, destination local", files)
	}
	if v := pbStore(files); v != nil && v["included"] == true {
		t.Fatalf("files-only backup includes store: %v", files)
	}
	if got := pbStartedAt(t, compose); got != started {
		t.Fatalf("a backup with stopContainers false restarted the container (started %s, then %s)", started, got)
	}

	full = pbCreate(t, env, map[string]any{"projectId": id})
	if full["files"] != true || full["stoppedContainers"] != true || pbStore(full)["included"] != true {
		t.Fatalf("default backup of the running project = %v, want files, store included and stoppedContainers true", full)
	}
	if got := pbStartedAt(t, compose); got == started {
		t.Fatalf("the default backup did not stop and start the container again (started %s)", got)
	}

	list := Items(t.Must("project_backup.list", on(map[string]any{"projectId": id})))
	if len(list) != 2 || Str(list[0], "id") != Str(full, "id") || Str(list[1], "id") != Str(files, "id") {
		t.Fatalf("project_backup.list = %v, want %s then %s (newest first)", list, Str(full, "id"), Str(files, "id"))
	}
	if Str(list[0], "status") != "succeeded" || Str(list[0], "localSnapshotId") == "" || Str(list[0], "localSnapshotId") != Str(full, "localSnapshotId") {
		t.Fatalf("listed backup %v differs from get %v", list[0], full)
	}
	for _, field := range []string{"activityId", "remoteAvailable", "s3DestinationName"} {
		if _, ok := full[field]; ok {
			t.Fatalf("project_backup.get answers %s: %v", field, full)
		}
	}
	if got := Items(t.Must("project_backup.list", on(map[string]any{"projectId": pbGhost}))); len(got) != 0 {
		t.Fatalf("project_backup.list of an unknown project = %v, want an empty list", got)
	}
	pbFail(t, "project_backup.get", on(map[string]any{"projectId": pbGhost, "backupId": Str(full, "id")}), false, 404, "project backup not found")
	pbFail(t, "project_backup.get", on(map[string]any{"projectId": id, "backupId": "7c1d3e5f-2a4b-4c6d-8e0f-1a2b3c4d5e6f"}), false, 404, "project backup not found")
	return files, full
}

// pbRestoreAndWait restores a backup with confirm, checks the 202 answer and
// waits for its activity to end, which must have succeeded. It returns the
// number of restores made (one), each of which took a safety backup.
func pbRestoreAndWait(t *T, env string, params map[string]any) int {
	t.Helper()
	res := pbRun(t, "project_backup.restore", vbOn(env, maps.Clone(params)), true)
	actID := Str(res, "activityId")
	if Str(res, "message") != "Project restore started" || actID == "" {
		t.Fatalf("project_backup.restore(%v) = %v, want Project restore started with an activityId", params, res)
	}
	if got := pv3WaitActivity(t, env, actID, 3*time.Minute); Str(got, "activity.status") != "success" {
		t.Fatalf("restore activity %s = %v", actID, got)
	}
	return 1
}

// pbTriggers counts the backups of project by trigger.
func pbTriggers(t *T, env, project string) map[string]int {
	t.Helper()
	out := map[string]int{}
	for _, b := range Items(t.Must("project_backup.list", vbOn(env, map[string]any{"projectId": project, "limit": -1}))) {
		out[Str(b, "trigger")]++
	}
	return out
}

// pbRestore changes the volume and the project files, then restores the
// full backup over the running project (exact, a safety backup first,
// running again afterwards), then the files of the files-only backup with
// redeploy false (left stopped), with the refusals of restore.
func pbRestore(t *T, env, id, vol, path, filesID, fullID string) {
	t.Helper()
	on := func(args map[string]any) map[string]any { return vbOn(env, args) }
	pbFail(t, "project_backup.restore", on(map[string]any{"projectId": id, "backupId": fullID}), false, 0,
		"files and data the backup does not hold are deleted")
	pbFail(t, "project_backup.restore", on(map[string]any{"projectId": id, "backupId": fullID, "files": false, "volumes": []any{}}), true, 400,
		"select the project files or at least one volume to restore")
	pbFail(t, "project_backup.restore", on(map[string]any{"projectId": id, "backupId": fullID, "volumes": []any{"nope"}}), true, 400,
		"the backup does not include the data of volume nope")
	pbFail(t, "project_backup.restore", on(map[string]any{"projectId": id, "backupId": filesID, "volumes": []any{"store"}}), true, 400,
		"the backup does not include the data of volume store")

	name := pbName(t, "app")
	pbShell(t, vol, "echo keep-v2 > /data/keep.txt && echo extra > /data/extra.txt")
	t.MustConfirm("project.update", on(map[string]any{"projectId": id, "composeContent": pbCompose("v2-"+name, path), "envContent": "MARK=v2\n"}))
	safety := pbTriggers(t, env, id)["safety"]

	restores := pbRestoreAndWait(t, env, map[string]any{"projectId": id, "backupId": fullID})
	if got := pbFiles(t, vol); got["keep.txt"] != "keep-v1" || got["extra.txt"] != "" {
		t.Fatalf("%s after restoring backup %s holds %v, want keep.txt keep-v1 and no extra.txt", vol, fullID, got)
	}
	compose := t.Must("project.compose", on(map[string]any{"projectId": id}))
	if !strings.Contains(Str(compose, "composeContent"), "v1-"+name) || Str(compose, "envContent") != "MARK=v1\n" {
		t.Fatalf("project files after the restore = %v, want the v1 compose and .env", compose)
	}
	// One safety backup per restore that got that far: a retried restore
	// may have failed before taking one.
	if n := pbTriggers(t, env, id)["safety"]; n <= safety || n > safety+restores {
		t.Fatalf("%d safety backups after %d restores, had %d", n, restores, safety)
	}
	t.Eventually(60*time.Second, "the restored project to run again", func() bool {
		return Str(t.Must("project.get", on(map[string]any{"projectId": id})), "status") == "running"
	})

	// redeploy false: a restore of the running project leaves it stopped.
	t.MustConfirm("project.update", on(map[string]any{"projectId": id, "composeContent": pbCompose("v3-"+name, path)}))
	pbRestoreAndWait(t, env, map[string]any{"projectId": id, "backupId": filesID, "volumes": []any{}, "redeploy": false})
	if c := Str(t.Must("project.compose", on(map[string]any{"projectId": id})), "composeContent"); !strings.Contains(c, "v1-"+name) {
		t.Fatalf("compose after the files restore = %q, want the v1 marker", c)
	}
	if got := pbFiles(t, vol); got["keep.txt"] != "keep-v1" {
		t.Fatalf("a files-only restore changed %s: %v", vol, got)
	}
	if st := Str(t.Must("project.get", on(map[string]any{"projectId": id})), "status"); st == "running" {
		t.Fatalf("project status after a restore with redeploy false = %s, want it stopped", st)
	}
}

// pbRestoreAsNew restores the full backup into new projects: refused while
// the new project would bind-mount the original's folder, done with
// shareExternalVolumes (a new project with its own volume holding the
// backed-up data), and refused again for the same name.
func pbRestoreAsNew(t *T, env, id, path, fullID string) {
	t.Helper()
	on := func(args map[string]any) map[string]any { return vbOn(env, args) }
	pbFail(t, "project_backup.restore_as_new", on(map[string]any{"projectId": id, "backupId": fullID, "name": pbName(t, "nope"), "volumes": []any{"nope"}}), false, 400,
		"nope")
	shared := pbName(t, "shared")
	pbFail(t, "project_backup.restore_as_new", on(map[string]any{"projectId": id, "backupId": fullID, "name": shared}), false, 400,
		"from the original project's folder")
	if FindItem(Items(t.Must("project.list", on(map[string]any{"search": shared}))), "name", shared) != nil {
		t.Fatalf("a refused restore_as_new left project %s", shared)
	}

	name := pbName(t, "copy")
	cp := pbRun(t, "project_backup.restore_as_new", on(map[string]any{"projectId": id, "backupId": fullID, "name": name, "shareExternalVolumes": true}), false)
	cpID := Str(cp, "id")
	if cpID != "" {
		t.Cleanup("project.destroy", on(map[string]any{"projectId": cpID, "removeFiles": true, "removeVolumes": true}))
	}
	if cpID == "" || cpID == id || Str(cp, "name") != name || Str(cp, "path") == "" || Str(cp, "path") == path || Str(cp, "activityId") == "" {
		t.Fatalf("project_backup.restore_as_new = %v, want the new project with its path and activityId", cp)
	}
	if FindItem(Items(t.Must("project.list", on(map[string]any{"search": name}))), "id", cpID) == nil {
		t.Fatalf("project.list does not show the restored project %s", name)
	}
	cpVol := Str(pbStore(t.Must("project_backup.options", on(map[string]any{"projectId": cpID}))), "name")
	if cpVol == "" || cpVol == pbName(t, "app")+"_store" {
		t.Fatalf("restored project's store volume = %q, want a volume of its own", cpVol)
	}
	if got := pbFiles(t, cpVol); got["keep.txt"] != "keep-v1" {
		t.Fatalf("restored project's volume %s holds %v, want keep.txt keep-v1", cpVol, got)
	}
	if c := Str(t.Must("project.compose", on(map[string]any{"projectId": cpID})), "composeContent"); !strings.Contains(c, "v1-"+pbName(t, "app")) {
		t.Fatalf("restored project's compose = %q, want the backed-up one", c)
	}
	if b := t.Must("project_backup.list", on(map[string]any{"projectId": cpID})); len(Items(b)) != 0 {
		t.Fatalf("the restored project has backups: %v", b)
	}
	pbFail(t, "project_backup.restore_as_new", on(map[string]any{"projectId": id, "backupId": fullID, "name": name, "shareExternalVolumes": true}), false, 409, "")
	// A backup of another project is not found, even over a project of the
	// scenario's own.
	pbFail(t, "project_backup.restore", on(map[string]any{"projectId": cpID, "backupId": fullID}), true, 404, "project backup not found")
}

// pbDelete deletes the files-only backup: refused without confirm, then
// gone from list and get, and a second delete answers 404.
func pbDelete(t *T, env, id, bkID string) {
	t.Helper()
	args := vbOn(env, map[string]any{"projectId": id, "backupId": bkID})
	pbFail(t, "project_backup.delete", args, false, 0, "can no longer be restored to this point in time")
	if res := pbRun(t, "project_backup.delete", args, true); Str(res, "message") != "Project backup deleted successfully" {
		t.Fatalf("project_backup.delete = %v", res)
	}
	if FindItem(Items(t.Must("project_backup.list", vbOn(env, map[string]any{"projectId": id, "limit": -1}))), "id", bkID) != nil {
		t.Fatalf("project backup %s still listed after delete", bkID)
	}
	pbFail(t, "project_backup.get", args, false, 404, "project backup not found")
	pbFail(t, "project_backup.delete", args, true, 404, "project backup not found")
}
