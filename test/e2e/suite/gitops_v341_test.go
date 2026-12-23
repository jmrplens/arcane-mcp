// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"maps"
	"strings"
	"testing"
	"time"
)

// TestGitOps_V341 covers what Arcane v3.4.0 and v3.4.1 changed in GitOps
// syncs (backend/internal/gitops): an always policy that redeploys an
// unchanged sync run by hand, changedFilesOnly and its skipped answer, such
// a sync run by job.run and by a webhook on the local environment and on an
// agent, the drift a sync records and gitops.status checks on demand
// (#5389), a chosen override file with syncDirectory (#5350), the commit
// message of backups (#5444), and the saved gitSyncMax settings that take
// the place of every sync's own limits (#5458).
func TestGitOps_V341(t *testing.T) {
	g := projGitServer(t)
	t.Run("always_skip_drift", func(t *testing.T) {
		EachSurface(t, func(t *T) { gitopsAlways(t, g) })
	})
	t.Run("override_directory", func(t *testing.T) {
		EachSurface(t, func(t *T) { gitopsOverrideDirectory(t, g) })
	})
	for _, env := range []Env{Local, Agent} {
		t.Run("always_job_run_"+env.Role, func(t *testing.T) {
			EachSurfaceWith(t, Options{Env: env}, func(t *T) { gitopsAlwaysJobRun(t, g, env) })
		})
		t.Run("commit_message_"+env.Role, func(t *testing.T) {
			EachSurfaceWith(t, Options{Env: env}, func(t *T) { gitopsCommitMessage(t, g, env) })
		})
	}
	t.Run("stack_drift", func(t *testing.T) {
		EachSurfaceWith(t, Options{Env: Swarm}, func(t *T) { gitopsStackDrift(t, g) })
	})
	t.Run("own_agent", func(t *testing.T) {
		// A saved gitSyncMax setting cannot be unsaved and a project's files
		// cannot be edited behind Arcane's back on the estate's own
		// environments: both need an agent of this test's own.
		envID := pbAgent(t)
		if envID == "" {
			return
		}
		own := gitopsBridgeURL(t, g)
		t.Run("config_drift", func(t *testing.T) {
			EachSurface(t, func(t *T) { gitopsConfigDrift(t, own, envID) })
		})
		t.Run("saved_limits", func(t *testing.T) {
			EachSurface(t, func(t *T) { gitopsSavedLimits(t, own, envID) })
		})
	})
}

// gitopsBridgeURL is g as a container on the daemon's default bridge (pbAgent)
// reaches it: by the git server's address there, since the name docker
// resolves only on the estate's own network.
func gitopsBridgeURL(t *testing.T, g *projGit) *projGit {
	t.Helper()
	h := newT(t, "dynamic", Options{Env: Local})
	got := h.Must("container.get", map[string]any{"containerId": g.ContainerID})
	ip := Str(got, "networkSettings.networks.bridge.ipAddress")
	if ip == "" {
		t.Fatalf("the git server has no address on the default bridge: %v", got["networkSettings"])
	}
	own := *g
	own.Base = "http://" + ip + ":8080"
	own.URL = own.Base + "/repo.git"
	return &own
}

// gitopsCommit pushes a commit to branch that runs script in the clone.
func gitopsCommit(t *T, g *projGit, branch, script string) {
	t.Helper()
	gitopsPush(t, g, "git checkout -q "+branch+"; "+script+"; git add -A; git commit -qm u3; git push -q origin "+branch)
}

// gitopsDrift reads the drift of sync syncID with gitops.status, checking it
// now when check is set.
func gitopsDrift(t *T, envID, syncID string, check bool) map[string]any {
	t.Helper()
	args := map[string]any{"syncId": syncID}
	if check {
		args["checkDrift"] = true
	}
	drift, _ := t.Must("gitops.status", actOn(envID, args))["drift"].(map[string]any)
	return drift
}

// gitopsAwaitDrift checks the drift of sync syncID until its status is want,
// and returns it.
func gitopsAwaitDrift(t *T, envID, syncID, want string) map[string]any {
	t.Helper()
	var drift map[string]any
	t.Eventually(45*time.Second, "drift status "+want, func() bool {
		drift = gitopsDrift(t, envID, syncID, true)
		return Str(drift, "status") == want
	})
	if Str(drift, "checkedAt") == "" {
		t.Fatalf("a checked drift has no checkedAt: %v", drift)
	}
	return drift
}

// gitopsListed is the drift list (configuration or runtime) as one string.
func gitopsListed(drift map[string]any, field string) string {
	raw, _ := drift[field].([]any)
	out := make([]string, 0, len(raw))
	for _, r := range raw {
		s, _ := r.(string)
		out = append(out, s)
	}
	return strings.Join(out, "|")
}

// gitopsAppContainer is the container of project pid's service app.
func gitopsAppContainer(t *T, pid string) (id, status string) {
	t.Helper()
	rt := t.Must("project.runtime", map[string]any{"projectId": pid})
	svc := FindItem(projItems(rt, "runtimeServices"), "name", "app")
	if svc == nil {
		t.Fatalf("project.runtime has no service app: %v", rt)
	}
	return Str(svc, "containerId"), Str(svc, "status")
}

// gitopsDownAndDestroy takes the project named name down and destroys it when
// the scenario ends (registered before the sync's own cleanup, so it runs
// after the sync is deleted).
func gitopsDownAndDestroy(t *T, name string) {
	gitopsDestroyProject(t, name)
	t.T.Cleanup(func() {
		if p := projFindProject(t, name); p != nil {
			t.Call("project.lifecycle", map[string]any{"action": "down", "projectId": Str(p, "id")}, true)
		}
	})
}

// gitopsAlways runs a deploy sync with redeployPolicy always on a project
// whose container is stopped behind its back: a changedFilesOnly run of an
// unchanged branch skips and leaves it stopped, the same call without it
// redeploys although nothing changed, and drift follows at each step.
func gitopsAlways(t *T, g *projGit) {
	pullTestImage(t)
	branch := "u3-always-" + t.Surface
	gitopsBranch(t, g, branch)
	repo := projRepoCreate(t, g, "u3-always-repo")
	name := t.Name("u3-always")
	pname := name + "-p"
	gitopsDownAndDestroy(t, pname)
	created := t.Must("gitops.create", map[string]any{
		"name": name, "repositoryId": Str(repo, "id"), "branch": branch, "composePath": "stack/compose.yaml",
		"projectName": pname, "autoSync": false, "redeployPolicy": "always",
	})
	syncID, pid := Str(created, "id"), Str(created, "projectId")
	if syncID == "" || pid == "" || Str(created, "lastSyncStatus") != "success" || Str(created, "redeployPolicy") != "always" {
		t.Fatalf("gitops.create always = %v", created)
	}
	t.Cleanup("gitops.delete", map[string]any{"syncId": syncID})
	ctr, status := gitopsAppContainer(t, pid)
	if ctr == "" || status != "running" {
		t.Fatalf("the first run of an always sync left app %q %s", ctr, status)
	}
	gitopsAwaitDrift(t, "", syncID, "in_sync")
	gitopsStopped(t, name, syncID, ctr)
	gitopsUnchanged(t, syncID, pid)
	gitopsChangedFiles(t, g, branch, syncID, pid)
	gitopsClearedDrift(t, syncID, pid)
	if bad := t.MustFail("gitops.update", map[string]any{"syncId": syncID, "commitMessage": "u3"}, false); statusOf(bad) != 400 || !strings.Contains(bad, "backup options cannot be set on a deployment sync") {
		t.Fatalf("gitops.update commitMessage on a deploy sync = %s, want 400", bad)
	}
	t.MustConfirm("gitops.delete", map[string]any{"syncId": syncID})
}

// gitopsStopped stops the container ctr of the sync syncID, named name:
// gitops.status without checkDrift still shows the last check, with it the
// runtime drift, which is then what it and gitops.list show.
func gitopsStopped(t *T, name, syncID, ctr string) {
	actLifecycle(t, "", ctr, "stop")
	if d := gitopsDrift(t, "", syncID, false); Str(d, "status") != "in_sync" {
		t.Fatalf("gitops.status without checkDrift checked the drift: %v", d)
	}
	if d := gitopsDrift(t, "", syncID, true); Str(d, "status") != "runtime" || gitopsListed(d, "runtime") != "app: exited" || gitopsListed(d, "configuration") != "" {
		t.Fatalf("gitops.status checkDrift with a stopped container = %v", d)
	}
	if d := gitopsDrift(t, "", syncID, false); Str(d, "status") != "runtime" {
		t.Fatalf("gitops.status after a check = %v, want the stored runtime drift", d)
	}
	if it := FindItem(Items(t.Must("gitops.list", map[string]any{"search": name})), "id", syncID); Str(it, "drift.status") != "runtime" {
		t.Fatalf("gitops.list item drift = %v", it["drift"])
	}
}

// gitopsUnchanged runs the always sync syncID, its project pid stopped, on a
// branch that did not move: skipped with changedFilesOnly, redeployed
// without it.
func gitopsUnchanged(t *T, syncID, pid string) {
	skip := t.MustConfirm("gitops.sync", map[string]any{"syncId": syncID, "changedFilesOnly": true})
	if Str(skip, "skipped") != "true" || Str(skip, "success") != "true" || Str(skip, "message") != "No managed files changed" {
		t.Fatalf("gitops.sync changedFilesOnly on an unchanged branch = %v", skip)
	}
	if _, st := gitopsAppContainer(t, pid); st == "running" {
		t.Fatalf("a skipped run started the stopped project")
	}

	// The same branch without it: always redeploys, so app runs again.
	msg := t.MustFail("gitops.sync", map[string]any{"syncId": syncID}, false)
	if !strings.Contains(msg, "even when nothing changed") {
		t.Fatalf("gitops.sync without confirm = %s", msg)
	}
	if res := t.MustConfirm("gitops.sync", map[string]any{"syncId": syncID}); Str(res, "success") != "true" || Str(res, "skipped") == "true" {
		t.Fatalf("gitops.sync on an unchanged always sync = %v", res)
	}
	if _, st := gitopsAppContainer(t, pid); st != "running" {
		t.Fatalf("an unchanged always sync run by hand left app %s, want running", st)
	}
	gitopsAwaitDrift(t, "", syncID, "in_sync")
}

// gitopsRepoOn registers the git server under label and returns its id, the
// repository pushed to env when that is not the manager's own, and dropped
// there again when the scenario ends.
func gitopsRepoOn(t *T, g *projGit, env Env, label string) string {
	t.Helper()
	if env != Local {
		// Runs last, once the repository is deleted.
		t.Cleanup("environment.sync", nil)
	}
	repo := projRepoCreate(t, g, label+"-repo-"+env.Role)
	if env != Local {
		t.Must("environment.sync", nil)
	}
	return Str(repo, "id")
}

// gitopsAlwaysJobRun runs an always sync of a branch that does not move, its
// container stopped before each run: job.run redeploys it on the local
// environment and is skipped on an agent, which records the manager's run
// as remote, while gitops.sync and a webhook redeploy it on both.
func gitopsAlwaysJobRun(t *T, g *projGit, env Env) {
	pullTestImage(t)
	branch := "u3-jobrun-" + env.Role + "-" + t.Surface
	gitopsBranch(t, g, branch)
	repoID := gitopsRepoOn(t, g, env, "u3-jobrun")
	name := t.Name("u3-jobrun-" + env.Role)
	pname := name + "-p"
	gitopsDownAndDestroy(t, pname)
	// Only a sync with autoSync has a job, and a day between its runs keeps
	// the schedule out of the scenario.
	created := t.Must("gitops.create", map[string]any{
		"name": name, "repositoryId": repoID, "branch": branch, "composePath": "stack/compose.yaml",
		"projectName": pname, "autoSync": true, "syncInterval": 1440, "redeployPolicy": "always",
	})
	syncID, pid := Str(created, "id"), Str(created, "projectId")
	if syncID == "" || pid == "" || Str(created, "lastSyncStatus") != "success" {
		t.Fatalf("gitops.create always = %v", created)
	}
	t.Cleanup("gitops.delete", map[string]any{"syncId": syncID})
	stop := func() {
		t.Helper()
		ctr, status := gitopsAppContainer(t, pid)
		if status != "running" {
			t.Fatalf("app is %s before it is stopped, want running", status)
		}
		actLifecycle(t, "", ctr, "stop")
	}

	stop()
	jobID := "gitops-sync:" + syncID
	run := platformRunTerminal(t, t.envID, jobID, Str(t.MustConfirm("job.run", map[string]any{"action": "run", "jobId": jobID}), "runId"))
	_, status := gitopsAppContainer(t, pid)
	if env == Local {
		if Str(run, "status") != "succeeded" || status != "running" {
			t.Fatalf("job.run of an unchanged always sync = %v and left app %s, want it redeployed", run, status)
		}
	} else {
		if Str(run, "status") != "skipped" || !strings.Contains(Str(run, "outcome.message"), "is unchanged at") || status == "running" {
			t.Fatalf("job.run of an unchanged always sync on an agent = %v and left app %s, want it skipped", run, status)
		}
		t.Must("project.deploy", map[string]any{"action": "up", "projectId": pid})
	}

	stop()
	if res := t.MustConfirm("gitops.sync", map[string]any{"syncId": syncID}); Str(res, "success") != "true" {
		t.Fatalf("gitops.sync of an unchanged always sync = %v", res)
	}
	stop() // which checks that the run left app running
	whName := name + "-wh"
	_, token := whCreate(t, map[string]any{"name": whName, "targetType": "gitops", "targetId": syncID, "actionType": "sync"})
	whFireAndWait(t, whName, token, "success")
	if _, status = gitopsAppContainer(t, pid); status != "running" {
		t.Fatalf("a webhook run of an unchanged always sync left app %s, want running", status)
	}
	t.MustConfirm("gitops.delete", map[string]any{"syncId": syncID})
}

// gitopsChangedFiles checks which commits a changedFilesOnly run of sync
// syncID goes ahead for: not one outside the sync's files, which leaves
// lastSyncCommit where it was, but one to the compose file, and any run
// after a gitops.update.
func gitopsChangedFiles(t *T, g *projGit, branch, syncID, pid string) {
	args := map[string]any{"syncId": syncID, "changedFilesOnly": true}
	before := Str(t.Must("gitops.get", map[string]any{"syncId": syncID}), "lastSyncCommit")
	gitopsCommit(t, g, branch, "mkdir -p docs; echo note > docs/notes.txt")
	if res := t.MustConfirm("gitops.sync", args); Str(res, "skipped") != "true" {
		t.Fatalf("gitops.sync changedFilesOnly after a commit outside the sync's files = %v", res)
	}
	if got := t.Must("gitops.get", map[string]any{"syncId": syncID}); before == "" || Str(got, "lastSyncCommit") != before {
		t.Fatalf("a skipped run moved lastSyncCommit from %s to %s", before, Str(got, "lastSyncCommit"))
	}

	marker := "u3-changed-" + t.Surface
	// In place, so the service keeps its trap and stops at once.
	gitopsCommit(t, g, branch, "sed -i 's/echo gitops-/echo "+marker+"-/' stack/compose.yaml")
	if res := t.MustConfirm("gitops.sync", args); Str(res, "success") != "true" || Str(res, "skipped") == "true" {
		t.Fatalf("gitops.sync changedFilesOnly after a compose commit = %v", res)
	}
	if c := gitopsProjectCompose(t, pid); !strings.Contains(c, marker) {
		t.Fatalf("project compose after a changedFilesOnly run = %q", c)
	}
	if got := t.Must("gitops.get", map[string]any{"syncId": syncID}); Str(got, "lastSyncCommit") == before {
		t.Fatalf("a run that went ahead kept lastSyncCommit %s", before)
	}

	// A pending update is applied though the branch did not move.
	t.Must("gitops.update", map[string]any{"syncId": syncID, "envContent": "GREETING=u3"})
	if res := t.MustConfirm("gitops.sync", args); Str(res, "success") != "true" || Str(res, "skipped") == "true" {
		t.Fatalf("gitops.sync changedFilesOnly after a gitops.update = %v", res)
	}
}

// gitopsClearedDrift checks that a project deploy empties the recorded drift
// until the next check, and that a project taken down on purpose has none.
func gitopsClearedDrift(t *T, syncID, pid string) {
	gitopsAwaitDrift(t, "", syncID, "in_sync")
	t.Must("project.deploy", map[string]any{"action": "up", "projectId": pid})
	if d := gitopsDrift(t, "", syncID, false); d != nil {
		t.Fatalf("gitops.status drift after project.deploy = %v, want none until a check", d)
	}
	gitopsAwaitDrift(t, "", syncID, "in_sync")
	t.MustConfirm("project.lifecycle", map[string]any{"action": "down", "projectId": pid})
	gitopsAwaitDrift(t, "", syncID, "in_sync")
}

// gitopsOverrideDirectory creates a directory sync whose override file lives
// outside the compose file's directory, which Arcane refused before v3.4.0:
// the project gets the chosen override and not the standard one beside the
// compose file, and the file counts against the sync's limits.
func gitopsOverrideDirectory(t *T, g *projGit) {
	branch := "u3-override-" + t.Surface
	gitopsBranch(t, g, branch)
	gitopsCommit(t, g, branch, "mkdir -p overrides; "+
		"printf 'services:\\n  app:\\n    labels:\\n      u3: chosen\\n' > overrides/prod.yaml; "+
		"printf 'services:\\n  app:\\n    labels:\\n      u3: standard\\n' > stack/compose.override.yaml; echo extra > stack/extra.txt")
	repo := projRepoCreate(t, g, "u3-override-repo")
	name := t.Name("u3-override")
	pname := name + "-p"
	gitopsDestroyProject(t, pname)
	params := map[string]any{
		"name": name, "repositoryId": Str(repo, "id"), "branch": branch, "composePath": "stack/compose.yaml",
		"composeOverridePath": "overrides/prod.yaml", "syncDirectory": true, "projectName": pname, "autoSync": false,
	}
	created := t.Must("gitops.create", params)
	syncID, pid := Str(created, "id"), Str(created, "projectId")
	if syncID == "" || pid == "" || Str(created, "lastSyncStatus") != "success" || Str(created, "composeOverridePath") != "overrides/prod.yaml" ||
		Str(created, "syncDirectory") != "true" {
		t.Fatalf("gitops.create with an override and syncDirectory = %v", created)
	}
	t.Cleanup("gitops.delete", map[string]any{"syncId": syncID})
	got := t.Must("project.compose", map[string]any{"projectId": pid})
	if o := Str(got, "overrideContent"); !strings.Contains(o, "u3: chosen") || strings.Contains(o, "standard") {
		t.Fatalf("project override of the sync = %q, want the chosen file", o)
	}
	files := projItems(t.Must("project.workspace_get", map[string]any{"projectId": pid}), "files")
	if FindItem(files, "relativePath", "extra.txt") == nil {
		t.Fatalf("the directory sync did not copy extra.txt: %v", files)
	}

	// compose.yaml, .env and extra.txt are three files, the override a
	// fourth: a limit of three fails the run.
	t.Must("gitops.update", map[string]any{"syncId": syncID, "maxSyncFiles": 3})
	if msg := t.MustFail("gitops.sync", map[string]any{"syncId": syncID}, true); !strings.Contains(msg, "file count limit exceeded (max 3 files)") {
		t.Fatalf("gitops.sync over its file limit by the override = %s", msg)
	}
	t.Must("gitops.update", map[string]any{"syncId": syncID, "maxSyncFiles": 4})
	if res := t.MustConfirm("gitops.sync", map[string]any{"syncId": syncID}); Str(res, "success") != "true" {
		t.Fatalf("gitops.sync at its file limit = %v", res)
	}

	// Emptied, the standard override beside the compose file is back.
	t.Must("gitops.update", map[string]any{"syncId": syncID, "composeOverridePath": ""})
	if res := t.MustConfirm("gitops.sync", map[string]any{"syncId": syncID}); Str(res, "success") != "true" {
		t.Fatalf("gitops.sync without the chosen override = %v", res)
	}
	if o := Str(t.Must("project.compose", map[string]any{"projectId": pid}), "overrideContent"); !strings.Contains(o, "u3: standard") {
		t.Fatalf("project override after emptying composeOverridePath = %q", o)
	}

	// A bidirectional sync still refuses one.
	bidi := map[string]any{
		"name": name + "-b", "repositoryId": Str(repo, "id"), "branch": branch, "mode": "bidirectional", "backupDirectory": "stack",
		"projectName": pname + "-b", "autoSync": false, "composeOverridePath": "overrides/prod.yaml",
	}
	if msg := t.MustFail("gitops.create", bidi, false); statusOf(msg) != 400 || !strings.Contains(msg, "composeOverridePath") {
		t.Fatalf("gitops.create bidirectional with an override = %s, want 400", msg)
	}
	t.MustConfirm("gitops.delete", map[string]any{"syncId": syncID})
}

// gitopsCommitMessage backs a project up with a commit message of its own:
// {project} and {user} are replaced, an emptied message goes back to
// Arcane's, and a deploy sync, a message over 200 characters and a backup
// without a directory are refused. The user is the server's own on the
// local environment, and agent on an agent.
func gitopsCommitMessage(t *T, g *projGit, env Env) {
	want := "agent"
	if env == Local {
		if want = Str(t.Must("auth.me", nil), "username"); want == "" || want == "agent" {
			t.Fatalf("auth.me username = %q", want)
		}
	}
	branch := "u3-message-" + env.Role + "-" + t.Surface
	gitopsBranch(t, g, branch)
	repoID := gitopsRepoOn(t, g, env, "u3-message")
	name := t.Name("u3-message-" + env.Role)
	pid := Str(projCreate(t, name, gitopsCompose("one-"+t.Surface), "GREETING=one\n", nil, nil), "id")
	params := map[string]any{
		"name": name, "repositoryId": repoID, "branch": branch, "mode": "backup", "projectId": pid,
		"backupDirectory": "backups/" + name, "autoSync": false, "backupOnSave": false,
		"commitMessage": "u3 backup of {project} by {user}",
	}
	gitopsCommitMessageRefusals(t, params)

	created := t.MustConfirm("gitops.create", params)
	syncID := Str(created, "id")
	if syncID == "" || Str(created, "lastSyncStatus") != "success" || Str(created, "commitMessage") != "u3 backup of {project} by {user}" {
		t.Fatalf("gitops.create backup with a commitMessage = %v", created)
	}
	t.Cleanup("gitops.delete", map[string]any{"syncId": syncID})
	newest := func() string {
		t.Helper()
		entries := projItems(t.Must("gitops.backup_history", map[string]any{"syncId": syncID, "limit": 1}), "entries")
		if len(entries) != 1 {
			t.Fatalf("gitops.backup_history limit 1 = %v", entries)
		}
		return Str(entries[0], "message")
	}
	subject, body, _ := strings.Cut(newest(), "\n")
	if subject != "u3 backup of "+name+" by "+want {
		t.Fatalf("commit subject = %q, want {project} and {user} replaced, the user by %s", subject, want)
	}
	if !strings.Contains(body, "compose.yaml") {
		t.Fatalf("commit body = %q, want the changed files", body)
	}
	// A backup sync records no drift, asked or not.
	if d := gitopsDrift(t, "", syncID, true); d != nil {
		t.Fatalf("gitops.status checkDrift on a backup sync = %v", d)
	}

	if upd := t.Must("gitops.update", map[string]any{"syncId": syncID, "commitMessage": ""}); Str(upd, "commitMessage") != "" {
		t.Fatalf("gitops.update commitMessage \"\" = %v", upd)
	}
	t.MustConfirm("project.update", map[string]any{"projectId": pid, "composeContent": gitopsCompose("two-" + t.Surface)})
	if res := t.MustConfirm("gitops.sync", map[string]any{"syncId": syncID}); Str(res, "success") != "true" {
		t.Fatalf("gitops.sync backup = %v", res)
	}
	if m, _, _ := strings.Cut(newest(), "\n"); m != "Back up "+name+" from Arcane ("+want+")" {
		t.Fatalf("commit subject after emptying commitMessage = %q, want Arcane's with the user %s", m, want)
	}
	t.MustConfirm("gitops.delete", map[string]any{"syncId": syncID})
}

// gitopsCommitMessageRefusals checks what gitops.create refuses of params, a
// backup sync with a commit message: no backupDirectory, a message over 200
// characters, and a message on a deploy sync.
func gitopsCommitMessageRefusals(t *T, params map[string]any) {
	bare := maps.Clone(params)
	delete(bare, "backupDirectory")
	if msg := t.MustFail("gitops.create", bare, true); statusOf(msg) != 400 || !strings.Contains(msg, "backupDirectory") {
		t.Fatalf("gitops.create backup without a backupDirectory = %s, want 400", msg)
	}
	long := maps.Clone(params)
	long["commitMessage"] = strings.Repeat("x", 201)
	if msg := t.MustFail("gitops.create", long, true); !strings.Contains(msg, "commitMessage") {
		t.Fatalf("gitops.create with a commitMessage of 201 characters = %s", msg)
	}
	name := Str(params, "name") + "-d"
	deploy := map[string]any{
		"name": name, "repositoryId": params["repositoryId"], "branch": params["branch"], "composePath": "stack/compose.yaml",
		"projectName": name, "autoSync": false, "commitMessage": "u3",
	}
	if msg := t.MustFail("gitops.create", deploy, false); statusOf(msg) != 400 || !strings.Contains(msg, "backup options require mode") {
		t.Fatalf("gitops.create deploy with a commitMessage = %s, want 400", msg)
	}
}

// gitopsStackDrift checks the drift of a swarm_stack sync: in_sync once its
// service runs, runtime after the service is scaled by hand, and in_sync
// again after a run, which deploys a stack every time.
func gitopsStackDrift(t *T, g *projGit) {
	swarmPull(t, "busybox", "1.37")
	repo := projRepoCreate(t, g, "u3-stack-repo")
	t.Must("environment.sync", nil)
	t.Cleanup("environment.sync", nil)
	name := t.Name("u3-gstk")
	created := t.Must("gitops.create", map[string]any{
		"name": name, "repositoryId": Str(repo, "id"), "branch": "main", "composePath": "stack/compose.yaml",
		"targetType": "swarm_stack", "autoSync": false,
	})
	syncID := Str(created, "id")
	if syncID == "" || Str(created, "lastSyncStatus") != "success" {
		t.Fatalf("gitops.create swarm_stack = %v", created)
	}
	t.Cleanup("gitops.delete", map[string]any{"syncId": syncID, "removeStack": true})
	gitopsAwaitDrift(t, "", syncID, "in_sync")

	svc := FindItem(Items(t.Must("swarm_service.list", map[string]any{"search": name})), "name", name+"_app")
	if svc == nil {
		t.Fatalf("the synced stack has no service %s_app", name)
	}
	t.MustConfirm("swarm_service.scale", map[string]any{"serviceId": Str(svc, "id"), "replicas": 0})
	if d := gitopsAwaitDrift(t, "", syncID, "runtime"); !strings.Contains(gitopsListed(d, "runtime"), "app: 0 replicas, expected 1") {
		t.Fatalf("drift of a stack scaled by hand = %v", d)
	}
	if res := t.MustConfirm("gitops.sync", map[string]any{"syncId": syncID}); Str(res, "success") != "true" {
		t.Fatalf("gitops.sync of a drifted stack = %v", res)
	}
	gitopsAwaitDrift(t, "", syncID, "in_sync")
	t.MustConfirm("gitops.delete", map[string]any{"syncId": syncID, "removeStack": true})
}

// gitopsOwnSync creates on pbAgent's environment envID a directory sync of
// branch with extra, and returns it, the sync and its project removed when
// the scenario ends.
func gitopsOwnSync(t *T, g *projGit, envID, label, branch string, extra map[string]any) map[string]any {
	t.Helper()
	repo := projRepoCreate(t, g, label+"-repo")
	t.Must("environment.sync", map[string]any{"environmentId": envID})
	name := t.Name(label)
	params := map[string]any{
		"environmentId": envID, "name": name, "repositoryId": Str(repo, "id"), "branch": branch, "composePath": "stack/compose.yaml",
		"projectName": name + "-p", "autoSync": false, "syncDirectory": true,
	}
	maps.Copy(params, extra)
	created := t.Must("gitops.create", params)
	if Str(created, "id") == "" {
		t.Fatalf("gitops.create on the own agent = %v", created)
	}
	t.T.Cleanup(func() {
		if p := FindItem(Items(t.Call("project.list", map[string]any{"environmentId": envID, "search": name + "-p"}, false).Data), "name", name+"-p"); p != nil {
			t.Call("project.destroy", map[string]any{"environmentId": envID, "projectId": Str(p, "id"), "removeFiles": true, "removeVolumes": true}, true)
		}
	})
	t.Cleanup("gitops.delete", map[string]any{"environmentId": envID, "syncId": Str(created, "id")})
	return created
}

// gitopsConfigDrift edits a synced project's files on disk, which Arcane
// itself refuses: checkDrift names the modified and the missing file, and
// the next run writes both back.
func gitopsConfigDrift(t *T, g *projGit, envID string) {
	branch := "u3-drift-" + t.Surface
	gitopsBranch(t, g, branch)
	gitopsCommit(t, g, branch, "echo extra > stack/extra.txt")
	created := gitopsOwnSync(t, g, envID, "u3-drift", branch, nil)
	syncID, pid := Str(created, "id"), Str(created, "projectId")
	if pid == "" || Str(created, "lastSyncStatus") != "success" {
		t.Fatalf("gitops.create = %v", created)
	}
	// Never deployed and stopped under the running policy: in sync.
	gitopsAwaitDrift(t, envID, syncID, "in_sync")

	dir := Str(t.Must("project.get", map[string]any{"environmentId": envID, "projectId": pid}), "path")
	if !strings.HasPrefix(dir, pbProjectsRoot+"/") {
		t.Fatalf("project path = %q, want it under %s", dir, pbProjectsRoot)
	}
	code, out := pbRunOnce(t, t.Name("u3-edit"), map[string]any{"binds": []any{dir + ":/p"}},
		"echo '# edited by hand' >> /p/compose.yaml && rm /p/extra.txt && echo edited")
	if code != "0" {
		t.Fatalf("editing %s: exit %s: %s", dir, code, out)
	}
	d := gitopsDrift(t, envID, syncID, true)
	if Str(d, "status") != "configuration" || gitopsListed(d, "configuration") != "Missing: extra.txt|Modified: compose.yaml" || gitopsListed(d, "runtime") != "" {
		t.Fatalf("gitops.status checkDrift after the edit = %v", d)
	}
	if res := t.MustConfirm("gitops.sync", map[string]any{"environmentId": envID, "syncId": syncID}); Str(res, "success") != "true" {
		t.Fatalf("gitops.sync of a drifted project = %v", res)
	}
	if d = gitopsDrift(t, envID, syncID, false); Str(d, "status") != "in_sync" {
		t.Fatalf("drift after the run = %v", d)
	}
	if c := Str(t.Must("project.compose", map[string]any{"environmentId": envID, "projectId": pid}), "composeContent"); strings.Contains(c, "edited by hand") {
		t.Fatalf("project compose after the run = %q", c)
	}
}

// gitopsSavedLimits checks that a gitSyncMax setting takes the place of a
// sync's own limit as soon as it is saved, even with its default value. A
// saved setting cannot be unsaved, so each surface saves another one on the
// test's own agent.
func gitopsSavedLimits(t *T, g *projGit, envID string) {
	c := map[string]struct {
		field, own, setting, def, shown string
		skips                           bool // a binary file is skipped, the others fail the run
	}{
		"dynamic":    {field: "maxSyncFiles", own: "1", setting: "gitSyncMaxFiles", def: "500", shown: "500"},
		"meta":       {field: "maxSyncTotalSize", own: "1", setting: "gitSyncMaxTotalSizeMb", def: "50", shown: "52428800"},
		"individual": {field: "maxSyncBinarySize", own: "1", setting: "gitSyncMaxBinarySizeMb", def: "10", shown: "10485760", skips: true},
	}[t.Surface]
	branch := "u3-limits-" + t.Surface
	gitopsBranch(t, g, branch)
	gitopsCommit(t, g, branch, "printf '\\000\\001\\002\\003\\000' > stack/blob.bin")
	if v := Str(FindItem(SettingsItems(t.Must("settings.environment_get", map[string]any{"environmentId": envID})), "key", c.setting), "value"); v != c.def {
		t.Fatalf("setting %s of a fresh agent = %q, want its default %s", c.setting, v, c.def)
	}
	created := gitopsOwnSync(t, g, envID, "u3-limits", branch, map[string]any{c.field: 1})
	syncID := Str(created, "id")
	read := func() map[string]any {
		return t.Must("gitops.get", map[string]any{"environmentId": envID, "syncId": syncID})
	}
	hasBlob := func() bool {
		files := projItems(t.Must("project.workspace_get", map[string]any{"environmentId": envID, "projectId": Str(read(), "projectId")}), "files")
		return FindItem(files, "relativePath", "blob.bin") != nil
	}
	if got := read(); Str(got, c.field) != c.own {
		t.Fatalf("gitops.get %s = %s before the setting is saved, want the sync's own %s", c.field, Str(got, c.field), c.own)
	}
	if c.skips {
		if Str(created, "lastSyncStatus") != "success" || hasBlob() {
			t.Fatalf("a run over its own %s copied the file: %v", c.field, created)
		}
	} else if Str(created, "lastSyncStatus") != "failed" || !strings.Contains(Str(created, "lastSyncError"), "limit exceeded") {
		t.Fatalf("a run over its own %s = %v", c.field, created)
	}

	t.Must("settings.environment_update", map[string]any{"environmentId": envID, "body": map[string]any{c.setting: c.def}})
	if got := read(); Str(got, c.field) != c.shown {
		t.Fatalf("gitops.get %s = %s once %s is saved, want %s", c.field, Str(got, c.field), c.setting, c.shown)
	}
	if res := t.MustConfirm("gitops.sync", map[string]any{"environmentId": envID, "syncId": syncID}); Str(res, "success") != "true" {
		t.Fatalf("gitops.sync under the saved %s = %v", c.setting, res)
	}
	if !hasBlob() {
		t.Fatalf("the run under the saved %s did not copy blob.bin", c.setting)
	}
	// The sync's own limit, changed now, still does not count.
	if upd := t.Must("gitops.update", map[string]any{"environmentId": envID, "syncId": syncID, c.field: 2}); Str(upd, c.field) != c.shown {
		t.Fatalf("gitops.update %s under the saved %s = %s, want %s", c.field, c.setting, Str(upd, c.field), c.shown)
	}
}
