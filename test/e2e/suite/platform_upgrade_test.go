// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"context"
	"fmt"
	"hash/crc32"
	"net"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The upgrade manager: a private manager of its own (see
// platform_privmgr_test.go) that system.upgrade and system.upgrade_job_start
// may replace, because it is not the server under test and nothing else uses
// it. Never point those two actions at the estate's managers: on manager a,
// an upgrade job listing the estate's agents upgrades them.
// platformUpgradeGuard enforces this before every call.
//
// It runs a copy of the estate's manager image under a mutable tag in a
// registry inside the estate daemon, so an upgrade resolves without a version
// check (ARCANE_UPDATE_CHECK_ENABLED=false): Arcane keeps a mutable tag, pulls
// it again, finds the image it already runs and leaves the container in
// place. Nothing outside the estate can move that tag, so the run is the
// same everywhere. ARCANE_UPGRADE_KEEP_CONTAINER keeps each upgrader
// container after it exits, so the scenario can read its exit code, and
// the upgrade job's manager step can too (an auto-removed upgrader that
// exits before Arcane waits on it leaves the job failed). Arcane v3.2.1
// refuses to start with a v2 variable name set (ENCRYPTION_KEY, APP_URL,
// ANALYTICS_DISABLED, UPDATE_CHECK_DISABLED), so the managers use the
// ARCANE_ names.

const (
	platformUpgradeRepo = "mcpe2e/manager"
	platformUpgradeTag  = "e2e"
	// platformUpgraderLabel marks Arcane's upgrader helper containers.
	platformUpgraderLabel = "com.getarcaneapp.arcane.upgrader"
	// platformArcaneLabel marks Arcane containers.
	platformArcaneLabel = "com.getarcaneapp.arcane"
)

type platformUpgradeManager struct {
	BaseURL string // http://<daemon address>:<port>
	Name    string // its container's name on the estate daemon
	ID      string // its container's ID
	Image   string // the mutable reference it runs
}

// platformStartUpgradeManager seeds the in-daemon registry with the manager
// image under a mutable tag and starts the upgrade manager from it.
func platformStartUpgradeManager(t *testing.T) platformUpgradeManager {
	t.Helper()
	st := platformSetup(t, Local)
	ip := platformDindIP(st)
	platformPull(st, platformRegistryImage, "2")
	platformEnsureImage(st, "docker", "28-dind") // estateDind, for its Docker CLI

	// Not platformContainer: the registry's storage is an anonymous volume,
	// removed with it.
	created := st.platformMust("container.create", map[string]any{
		"name": st.Name("upg-registry"), "image": platformRegistryImage + ":2",
		"ports": map[string]any{"5000": ""}, "labels": map[string]any{platformLabel: runID},
	})
	reg := Str(created, "id")
	if reg == "" {
		st.Fatalf("container.create (registry) returned no id: %v", created)
	}
	platformCleanup(st, "container.delete", map[string]any{"containerId": reg, "force": true, "volumes": true})
	regPort := platformPublicPort(st, reg, 5000)
	// Seed it from the manager image already on the daemon, not from ghcr
	// again: a one-shot Docker CLI on the daemon's socket tags it and
	// pushes it to the registry's port on the daemon's loopback, where the
	// daemon speaks plain HTTP.
	src := platformArcaneImage + ":" + estate.ArcaneVersion
	platformEnsureImage(st, platformArcaneImage, estate.ArcaneVersion)
	dst := fmt.Sprintf("127.0.0.1:%d/%s:%s", regPort, platformUpgradeRepo, platformUpgradeTag)
	platformRunLong(st, st.Name("upg-seed"), 5*time.Minute, map[string]any{
		"image":      estateDind,
		"entrypoint": []any{"sh", "-c", `docker tag "$SRC" "$DST" && docker push "$DST"`},
		"env":        []any{"SRC=" + src, "DST=" + dst, "DOCKER_HOST=unix:///var/run/docker.sock"},
		"hostConfig": map[string]any{"binds": []any{"/var/run/docker.sock:/var/run/docker.sock"}},
	})
	// The daemon pulls plain HTTP from loopback addresses only, and the
	// published port is on its loopback too.
	repo := fmt.Sprintf("127.0.0.1:%d/%s", regPort, platformUpgradeRepo)
	platformPull(st, repo, platformUpgradeTag)
	image := repo + ":" + platformUpgradeTag
	// Registered before the container, so it runs after its removal.
	platformCleanup(st, "image.delete", map[string]any{"imageId": image, "force": true})

	data := st.Name("upg-data")
	st.platformMust("volume.create", map[string]any{"name": data, "labels": map[string]any{platformLabel: runID}})
	platformCleanup(st, "volume.delete", map[string]any{"volumeName": data, "force": true})
	name := st.Name("upg-arcane")
	port := platformUpgradePort()
	id := platformContainer(st, map[string]any{
		"name": name, "image": image,
		"env": []any{
			"ARCANE_ENCRYPTION_KEY=arcane-mcp-e2e-private-manager-32", "ARCANE_ANALYTICS_ENABLED=false", "ARCANE_UPDATE_CHECK_ENABLED=false",
			"ARCANE_UPGRADE_KEEP_CONTAINER=true", "ARCANE_APP_URL=http://localhost:3552",
			"ARCANE_DEFAULT_ADMIN_PASSWORD=" + platformPrivatePassword,
		},
		// A fixed host port: a recreated container keeps it.
		"ports":      map[string]any{"3552": strconv.Itoa(port)},
		"hostConfig": map[string]any{"binds": []any{"/var/run/docker.sock:/var/run/docker.sock", data + ":/app/data"}},
	})
	platformCleanup(st, "container.delete", map[string]any{"containerId": name, "force": true})
	// Upgraders are kept (ARCANE_UPGRADE_KEEP_CONTAINER); remove whatever
	// the scenario did not.
	t.Cleanup(func() { platformRemoveUpgraders(st, name) })
	base := "http://" + net.JoinHostPort(ip, strconv.Itoa(port))
	platformAwaitHealth(st, base, 90*time.Second)
	return platformUpgradeManager{BaseURL: base, Name: name, ID: id, Image: image}
}

// platformUpgradePort is the upgrade manager's host port on the estate
// daemon: away from the private manager's range (20000-29999) and below
// Linux's ephemeral range (32768-60999), where Docker picks the host ports
// of the other helpers.
func platformUpgradePort() int {
	return 30000 + int(crc32.ChecksumIEEE([]byte(runID+"/upgrade"))%2700)
}

// platformEnsureImage pulls repo:tag onto the estate daemon unless it is
// already there, so a fixture reuses an image instead of fetching it again
// (the estate images, which up.sh loads, are: one that is not is noted).
func platformEnsureImage(t *T, repo, tag string) {
	t.Helper()
	res, err := t.caller.Call(t.ctx, "image.get", map[string]any{"imageId": repo + ":" + tag}, false)
	if err == nil && !res.IsError && Str(res.Data, "id") != "" {
		return
	}
	if estateImage(repo, tag) {
		estateNoteMissing(t, repo, tag)
	}
	platformPull(t, repo, tag)
}

// platformRunLong runs a one-shot helper container to a zero exit within
// timeout (platformRunToExit allows one minute) and removes it with its
// anonymous volumes.
func platformRunLong(t *T, name string, timeout time.Duration, params map[string]any) {
	t.Helper()
	params["name"] = name
	params["labels"] = map[string]any{platformLabel: runID}
	// Not platformContainer: an image may declare volumes (docker:dind
	// does), removed with the container.
	created := t.platformMust("container.create", params)
	id := Str(created, "id")
	if id == "" {
		t.Fatalf("container.create (%s) returned no id: %v", name, created)
	}
	platformCleanup(t, "container.delete", map[string]any{"containerId": id, "force": true, "volumes": true})
	t.Eventually(timeout, name+" to exit", func() bool {
		got := t.platformMust("container.get", map[string]any{"containerId": id})
		return Str(got, "state.running") == "false"
	})
	got := t.platformMust("container.get", map[string]any{"containerId": id})
	if code := Str(got, "state.exitCode"); code != "0" {
		logs := t.platformMust("container.logs", map[string]any{"containerId": id, "tail": "50"})
		t.Fatalf("%s exited with %s: %v", name, code, logs)
	}
}

// platformUpgraders lists the upgrader containers Arcane made for the
// container named name (it names them <name>-upgrader-<unix time>).
func platformUpgraders(t *T, name string) []map[string]any {
	t.Helper()
	list := t.Must("container.list", map[string]any{
		"label": platformUpgraderLabel + "=true", "includeInternal": true, "includeHidden": true, "limit": 100,
	})
	var out []map[string]any
	for _, c := range Items(list) {
		if strings.Contains(Str(c, "names"), name+"-upgrader-") {
			out = append(out, c)
		}
	}
	return out
}

// platformRemoveUpgraders deletes the upgrader containers of name, through
// the estate's local environment, logging what it cannot.
func platformRemoveUpgraders(t *T, name string) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	res, err := t.caller.Call(ctx, "container.list", map[string]any{
		"label": platformUpgraderLabel + "=true", "includeInternal": true, "includeHidden": true, "limit": 100,
	}, false)
	if err != nil || res.IsError {
		t.Logf("listing upgraders of %s: %v %v", name, err, res)
		return
	}
	for _, c := range Items(res.Data) {
		if !strings.Contains(Str(c, "names"), name+"-upgrader-") {
			continue
		}
		if r, dErr := t.caller.Call(ctx, "container.delete", map[string]any{"containerId": Str(c, "id"), "force": true}, true); dErr != nil || r.IsError {
			t.Logf("removing upgrader %s: %v %v", Str(c, "id"), dErr, r)
		}
	}
}

// platformUpgradeGuard fails the test unless t's server is the upgrade
// manager: not an estate manager by address, no environment but its own
// local one (manager a has agents), and its container the only running
// Arcane on the daemon.
func platformUpgradeGuard(t *T, mgr platformUpgradeManager) {
	t.Helper()
	if t.env.Manager != "private" {
		t.Fatalf("a/b guard: system.upgrade and system.upgrade_job_start may only target the upgrade manager, not %s/%s", t.env.Manager, t.env.Role)
	}
	target, err := url.Parse(mgr.BaseURL)
	if err != nil {
		t.Fatalf("a/b guard: upgrade manager URL %q: %v", mgr.BaseURL, err)
	}
	for _, key := range []string{"a", "b"} {
		m, mErr := estate.Manager(key)
		if mErr != nil {
			t.Fatalf("a/b guard: estate manager %s: %v", key, mErr)
		}
		u, uErr := url.Parse(m.BaseURL)
		if uErr == nil && u.Host == target.Host {
			t.Fatalf("a/b guard: the upgrade target %s is estate manager %s", mgr.BaseURL, key)
		}
	}
	envs := Items(t.Must("environment.list", map[string]any{"limit": 100}))
	for _, e := range envs {
		if Str(e, "id") != "0" {
			t.Fatalf("a/b guard: the upgrade target has remote environments, so it is not the upgrade manager: %v", envs)
		}
	}
	running := Items(t.Must("container.list", map[string]any{
		"label": platformArcaneLabel + "=true", "includeInternal": true, "includeHidden": true, "limit": 100,
	}))
	found := false
	for _, c := range running {
		labels, _ := c["labels"].(map[string]any)
		if Str(c, "state") != "running" || labels[platformUpgraderLabel] == "true" {
			continue
		}
		if Str(c, "id") != mgr.ID {
			t.Fatalf("a/b guard: another running Arcane container (%s %s) is on the upgrade manager's daemon, where it must be the only one. "+
				"A killed earlier run leaves such containers: list them with docker ps --filter label=%s on the estate daemon and remove them", Str(c, "id"), Str(c, "names"), platformLabel)
		}
		found = true
	}
	if !found {
		t.Fatalf("a/b guard: the upgrade manager's container %s is not among the running Arcane containers: %v", mgr.ID, running)
	}
}

// platformAwaitUpgrader waits for the single new upgrader of mgr (one not
// in seen) to exit, checks it exited 0, removes it and returns what
// container.get showed of it.
func platformAwaitUpgrader(t *T, mgr platformUpgradeManager, seen map[string]bool) map[string]any {
	t.Helper()
	var id string
	t.Eventually(5*time.Minute, "the upgrader container to exit", func() bool {
		for _, c := range platformUpgraders(t, mgr.Name) {
			if seen[Str(c, "id")] {
				continue
			}
			id = Str(c, "id")
			return Str(c, "state") == "exited"
		}
		return false
	})
	got := t.Must("container.get", map[string]any{"containerId": id})
	if code := Str(got, "state.exitCode"); code != "0" {
		logs := t.Must("container.logs", map[string]any{"containerId": id, "tail": "50"})
		t.Fatalf("upgrader %s exited with %s: %v", id, code, logs)
	}
	seen[id] = true
	t.MustConfirm("container.delete", map[string]any{"containerId": id, "force": true})
	return got
}

// platformUpgradeSame checks the upgrade left the manager's container in
// place: same ID, running, same image, healthy.
func platformUpgradeSame(t *T, mgr platformUpgradeManager) {
	t.Helper()
	platformAwaitHealth(t, mgr.BaseURL, 2*time.Minute)
	got := t.Must("container.get", map[string]any{"containerId": mgr.Name})
	if Str(got, "id") != mgr.ID || Str(got, "state.running") != "true" || Str(got, "image") != mgr.Image {
		t.Fatalf("the upgrade manager's container changed (want %s running %s): id=%s running=%s image=%s",
			mgr.ID, mgr.Image, Str(got, "id"), Str(got, "state.running"), Str(got, "image"))
	}
}

// TestPlatform_PrivateManagerUpgrade self-upgrades the upgrade manager
// (system.upgrade, followed with system.upgrade_progress) and runs an
// upgrade job on it (system.upgrade_job_start, then system.upgrade_job_get),
// each on every surface, with the refusals: no confirm, an unknown
// environment (400), a job while one runs (409), and no job yet (404). The
// manager already runs the image its mutable tag names, so every upgrader
// pulls it again, exits 0 and leaves the container in place, and every job
// completes with the manager up to date.
func TestPlatform_PrivateManagerUpgrade(t *testing.T) {
	mgr := platformStartUpgradeManager(t)
	seen := map[string]bool{}
	jobRan := false
	platformEachPrivateSurface(t, mgr.BaseURL, func(t *T) {
		platformUpgradeGuard(t, mgr)
		if can := t.Must("system.upgrade_check", nil); can["canUpgrade"] != true || can["error"] == true {
			t.Fatalf("system.upgrade_check on the upgrade manager = %v", can)
		}
		if !jobRan {
			// A fresh manager has run no upgrade job.
			if msg := t.MustFail("system.upgrade_job_get", nil, false); statusOf(msg) != 404 || !strings.Contains(msg, "no upgrade job found") {
				t.Fatalf("system.upgrade_job_get before any job = %s", msg)
			}
		}

		platformSelfUpgrade(t, mgr, seen)
		platformUpgradeJob(t, mgr, seen)
		jobRan = true
	})
}

// platformSelfUpgrade runs system.upgrade on the upgrade manager, after its
// refusal without confirm, follows it with system.upgrade_progress and
// checks the kept upgrader and the container left in place.
func platformSelfUpgrade(t *T, mgr platformUpgradeManager, seen map[string]bool) {
	t.Helper()
	if msg := t.MustFail("system.upgrade", nil, false); !strings.Contains(msg, "is destructive") || !strings.Contains(msg, "drop until the new one is up") {
		t.Fatalf("system.upgrade without confirm = %s", msg)
	}
	up := t.MustConfirm("system.upgrade", nil)
	if !strings.Contains(Str(up, "message"), "Upgrade initiated") || Str(up, "upToDate") != "false" {
		// With update checks off Arcane cannot know it is on the newest
		// image, so it announces a replacement it will not need.
		t.Fatalf("system.upgrade = %v", up)
	}
	platformUpgradeProgress(t)
	upgrader := platformAwaitUpgrader(t, mgr, seen)
	platformUpgraderShape(t, upgrader)
	platformUpgradeSame(t, mgr)
}

// platformUpgradeJob runs an upgrade job of the manager alone on the
// upgrade manager, with the refusals (no confirm, an unknown environment,
// a second job while one runs), and follows it with system.upgrade_job_get
// until it completes with the manager up to date.
func platformUpgradeJob(t *T, mgr platformUpgradeManager, seen map[string]bool) {
	t.Helper()
	platformUpgradeGuard(t, mgr)
	if msg := t.MustFail("system.upgrade_job_start", map[string]any{"environmentIds": []any{"0"}}, false); !strings.Contains(msg, "is destructive") || !strings.Contains(msg, `environmentIds: "0"`) {
		t.Fatalf("system.upgrade_job_start without confirm = %s", msg)
	}
	// An unknown environment refuses the whole list: no job starts.
	unknown := "mcpe2e-system-" + runID + "-nope"
	if msg := t.MustFail("system.upgrade_job_start", map[string]any{"environmentIds": []any{"0", unknown}}, true); statusOf(msg) != 400 || !strings.Contains(msg, unknown) {
		t.Fatalf("system.upgrade_job_start with an unknown environment = %s", msg)
	}
	// Arcane v3.2.0 takes the job's environments from the path: the
	// manager alone is environment 0.
	job := t.MustConfirm("system.upgrade_job_start", map[string]any{"environmentIds": []any{"0"}})
	jobID := Str(job, "id")
	if jobID == "" || Str(job, "status") != "running" {
		t.Fatalf("system.upgrade_job_start = %v", job)
	}
	results, _ := job["results"].([]any)
	if len(results) != 1 {
		t.Fatalf("system.upgrade_job_start of the manager alone lists %d environments: %v", len(results), job)
	}
	if row, _ := results[0].(map[string]any); Str(row, "environmentId") != "0" || Str(row, "status") != "pending" {
		t.Fatalf("system.upgrade_job_start manager row = %v", results[0])
	}
	// The job waits at least 15 s for the manager's upgrader.
	if msg := t.MustFail("system.upgrade_job_start", map[string]any{"environmentIds": []any{"0"}}, true); statusOf(msg) != 409 || !strings.Contains(msg, "an upgrade job is already in progress") {
		t.Fatalf("system.upgrade_job_start while a job runs = %s", msg)
	}
	// The manager step starts an upgrader too; Arcane waits for its exit
	// and settles the job 15 s later when the container stays in place.
	var status map[string]any
	t.Eventually(5*time.Minute, "the upgrade job to finish", func() bool {
		status = t.Must("system.upgrade_job_get", nil)
		if Str(status, "id") != jobID {
			t.Fatalf("system.upgrade_job_get shows job %s, want %s: %v", Str(status, "id"), jobID, status)
		}
		s := Str(status, "status")
		return s == "completed" || s == "failed"
	})
	rows, _ := status["results"].([]any)
	row, _ := func() (map[string]any, bool) {
		if len(rows) != 1 {
			return nil, false
		}
		r, ok := rows[0].(map[string]any)
		return r, ok
	}()
	if Str(status, "status") != "completed" || Str(row, "environmentId") != "0" || Str(row, "status") != "up_to_date" || Str(status, "completedAt") == "" {
		t.Fatalf("upgrade job %s = %v", jobID, status)
	}
	platformAwaitUpgrader(t, mgr, seen)
	platformUpgradeSame(t, mgr)
}

// platformUpgradeProgress follows the running self-upgrade of the upgrade
// manager to its end: the stage events pulling and upgrading, and the done
// event of an upgrader that left the container in place (Arcane settles it
// 15 s after the upgrader's exit).
func platformUpgradeProgress(t *T) {
	t.Helper()
	prog := t.Must("system.upgrade_progress", map[string]any{"seconds": 120, "maxEvents": 1000})
	events, _ := prog["events"].([]any)
	if len(events) == 0 {
		t.Fatalf("system.upgrade_progress during an upgrade = %s", coreJSON(prog))
	}
	stages := map[string]bool{}
	for _, e := range events {
		if m := sysEvent(e); Str(m, "type") == "stage" {
			stages[Str(m, "message")] = true
		}
	}
	last := sysEvent(events[len(events)-1])
	if !stages["pulling"] || !stages["upgrading"] || Str(last, "type") != "done" || Str(last, "message") != "Upgrader exited without restarting Arcane" {
		t.Fatalf("system.upgrade_progress of an upgrade that kept the container: stages %v, last %s (stopped: %s)", stages, coreJSON(last), Str(prog, "stopped"))
	}
}

// platformUpgraderShape checks the kept upgrader of the upgrade manager as
// Arcane v3.2.1 creates it for a manager on the daemon's socket: labeled as
// an upgrader, kept (ARCANE_UPGRADE_KEEP_CONTAINER), not privileged (the
// manager is not), and on the default network without the arcane-upgrader
// alias, which v3.2.1 gives only on a user-defined network reached over
// TCP. (Its security options, label=disable on SELinux hosts only, are not
// in container.get.)
func platformUpgraderShape(t *T, got map[string]any) {
	t.Helper()
	labels, _ := got["labels"].(map[string]any)
	if labels[platformUpgraderLabel] != "true" || Str(got, "hostConfig.autoRemove") == "true" || Str(got, "hostConfig.privileged") == "true" ||
		strings.Contains(coreJSON(got["networkSettings"]), "arcane-upgrader") {
		t.Fatalf("the kept upgrader = %s", coreJSON(got))
	}
}
