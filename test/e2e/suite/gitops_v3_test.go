// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"strings"
	"testing"
	"time"
)

// TestGitOps_V3 covers what Arcane v3.2.0 added to GitOps syncs: the
// bidirectional mode (a project created by the sync itself, pulls, pushes
// and a conflict settled with use_repository), a deploy sync adopting an
// existing project (destructive when projectId is sent) with envContent,
// and a swarm_stack sync deleted with removeStack, and what v3.2.1 changed:
// explicit zero limits stored on create (#5168) and disabled repositories
// refused (#5172). Its own git server keeps the repository's branches apart
// from TestProjects_Git.
func TestGitOps_V3(t *testing.T) {
	g := projGitServer(t)
	t.Run("bidirectional", func(t *testing.T) {
		EachSurface(t, func(t *T) { gitopsBidirectional(t, g) })
	})
	t.Run("adopt", func(t *testing.T) {
		EachSurface(t, func(t *T) { gitopsAdopt(t, g) })
	})
	t.Run("disabled_repository", func(t *testing.T) {
		EachSurface(t, func(t *T) { gitopsDisabledRepository(t, g) })
	})
	t.Run("swarm_stack", func(t *testing.T) {
		EachSurfaceWith(t, Options{Env: Swarm}, func(t *T) { gitopsSwarmStack(t, g) })
	})
}

// gitopsPush runs script in a fresh clone of the git server's repository
// (on manager a's local daemon, whatever the scenario's environment) and
// fails unless it pushed.
func gitopsPush(t *T, g *projGit, script string) {
	t.Helper()
	out := t.Must("container.exec", map[string]any{
		"environmentId": "0", "containerId": g.ContainerID,
		"command": "set -e; d=$(mktemp -d); git clone -q /srv/git/repo.git $d; cd $d; " + script + "; echo pushed",
	})
	if !strings.Contains(Str(out, "output"), "pushed") {
		t.Fatalf("git push (%s): %v", script, out)
	}
}

// gitopsBranch pushes a new branch name, made from main, so each surface
// works on files of its own.
func gitopsBranch(t *T, g *projGit, name string) {
	t.Helper()
	gitopsPush(t, g, "git checkout -qb "+name+" origin/main; git push -q origin "+name)
}

// gitopsCommitCompose commits compose to stack/compose.yaml on branch.
func gitopsCommitCompose(t *T, g *projGit, branch, compose string) {
	t.Helper()
	quoted := "'" + strings.ReplaceAll(compose, "'", "'\\''") + "'"
	gitopsPush(t, g, "git checkout -q "+branch+"; printf '%s' "+quoted+" > stack/compose.yaml; git commit -qam remote; git push -q origin "+branch)
}

// gitopsCompose is the compose file the scenarios write, with marker in its
// command so a version can be told from another.
func gitopsCompose(marker string) string {
	return "services:\n  app:\n    image: busybox:1.37\n    command: [\"sh\", \"-c\", \"echo " + marker + "-${GREETING}; while true; do sleep 1; done\"]\n"
}

// gitopsProjectCompose reads a project's compose file back.
func gitopsProjectCompose(t *T, pid string) string {
	t.Helper()
	got := t.Must("project.compose", map[string]any{"projectId": pid})
	return Str(got, "composeContent")
}

// gitopsDestroyProject destroys the project named name when the scenario
// ends, whoever created it (registered before the sync's own cleanup, so it
// runs after the sync is deleted).
func gitopsDestroyProject(t *T, name string) {
	t.T.Cleanup(func() {
		if p := projFindProject(t, name); p != nil {
			t.Call("project.destroy", map[string]any{"projectId": Str(p, "id"), "removeFiles": true, "removeVolumes": true}, true)
		}
	})
}

func gitopsBidirectional(t *T, g *projGit) {
	branch := "bidi-" + t.Surface
	gitopsBranch(t, g, branch)
	repo := projRepoCreate(t, g, "bidi-repo")
	name := t.Name("bidi")
	pname := name + "-p"
	gitopsDestroyProject(t, pname)

	// Without projectId the first run creates the project from the
	// repository's stack directory (Arcane v3.2.0, #4987). Not destructive:
	// the plain call needs no confirm.
	created := t.Must("gitops.create", map[string]any{
		"name": name, "repositoryId": Str(repo, "id"), "branch": branch, "mode": "bidirectional",
		"backupDirectory": "stack", "projectName": pname, "autoSync": false,
	})
	syncID, pid := Str(created, "id"), Str(created, "projectId")
	if syncID == "" || pid == "" || Str(created, "mode") != "bidirectional" || Str(created, "lastSyncStatus") != "success" ||
		Str(created, "composePath") != "stack/compose.yaml" {
		t.Fatalf("gitops.create bidirectional = %v", created)
	}
	t.Cleanup("gitops.delete", map[string]any{"syncId": syncID})
	if Str(created, "maxSyncBinarySize") != "0" {
		// A bidirectional sync takes 0, stored as such since Arcane v3.2.1
		// (#5168, v3.2.0 stored the column default).
		t.Fatalf("gitops.create bidirectional maxSyncBinarySize = %s, want 0", Str(created, "maxSyncBinarySize"))
	}
	if c := gitopsProjectCompose(t, pid); !strings.Contains(c, "gitops-") {
		t.Fatalf("project created by the bidirectional sync has compose %q", c)
	}
	if l := t.Must("gitops.list", map[string]any{"mode": "bidirectional", "search": name}); FindItem(Items(l), "id", syncID) == nil {
		t.Fatalf("gitops.list mode=bidirectional misses %s: %v", syncID, l)
	}
	if st := t.Must("gitops.status", map[string]any{"syncId": syncID}); Str(st, "mode") != "bidirectional" {
		t.Fatalf("gitops.status = %v", st)
	}
	if prev := t.Must("gitops.backup_preview", map[string]any{"syncId": syncID}); Str(prev, "state") != "clean" {
		t.Fatalf("gitops.backup_preview after the first run = %v", prev)
	}
	// The first run created the project but recorded no baseline (Arcane
	// v3.2.1 still, see arcane-findings.md): a second run records it, else the
	// first edit on either side reads as a conflict.
	if res := t.MustConfirm("gitops.sync", map[string]any{"syncId": syncID}); Str(res, "success") != "true" {
		t.Fatalf("gitops.sync bidirectional baseline = %v", res)
	}

	gitopsBidirectionalPush(t, syncID, pid)

	// Repository side: a commit pushed by someone else is pulled into the
	// project.
	remote := "remote-" + t.Surface
	gitopsCommitCompose(t, g, branch, gitopsCompose(remote))
	if res := t.MustConfirm("gitops.sync", map[string]any{"syncId": syncID}); Str(res, "success") != "true" {
		t.Fatalf("gitops.sync bidirectional pull = %v", res)
	}
	if c := gitopsProjectCompose(t, pid); !strings.Contains(c, remote) {
		t.Fatalf("project compose after a pull = %q", c)
	}

	gitopsBidirectionalConflict(t, g, branch, syncID, pid)

	t.MustConfirm("gitops.delete", map[string]any{"syncId": syncID})
	if p := projFindProject(t, pname); p == nil {
		t.Fatalf("deleting the sync removed project %s", pname)
	}
}

// gitopsBidirectionalPush changes the project of the bidirectional sync
// syncID in Arcane and checks that a run pushes it to the repository.
func gitopsBidirectionalPush(t *T, syncID, pid string) {
	t.MustConfirm("project.update", map[string]any{"projectId": pid, "composeContent": gitopsCompose("arcane-" + t.Surface)})
	if prev := t.Must("gitops.backup_preview", map[string]any{"syncId": syncID}); Str(prev, "state") != "changes" ||
		FindItem(projItems(prev, "changes"), "path", "compose.yaml") == nil {
		t.Fatalf("gitops.backup_preview after a project change = %v", prev)
	}
	if res := t.MustConfirm("gitops.sync", map[string]any{"syncId": syncID}); Str(res, "success") != "true" {
		t.Fatalf("gitops.sync bidirectional push = %v", res)
	}
	entries := projItems(t.Must("gitops.backup_history", map[string]any{"syncId": syncID, "limit": 5}), "entries")
	if len(entries) == 0 || !strings.Contains(Str(entries[0], "message"), "from Arcane") {
		t.Fatalf("gitops.backup_history after a push = %v", entries)
	}
	rev := t.Must("gitops.backup_revision", map[string]any{"syncId": syncID, "commit": Str(entries[0], "commit")})
	if d := FindItem(projItems(rev, "diffs"), "path", "compose.yaml"); d == nil || !strings.Contains(Str(d, "patch"), "arcane-"+t.Surface) {
		t.Fatalf("gitops.backup_revision = %v", rev)
	}
}

// gitopsBidirectionalConflict changes compose.yaml on both sides of the
// bidirectional sync syncID: a conflict, settled with the repository's
// version.
func gitopsBidirectionalConflict(t *T, g *projGit, branch, syncID, pid string) {
	theirs := "theirs-" + t.Surface
	gitopsCommitCompose(t, g, branch, gitopsCompose(theirs))
	t.MustConfirm("project.update", map[string]any{"projectId": pid, "composeContent": gitopsCompose("ours-" + t.Surface)})
	prev := t.Must("gitops.backup_preview", map[string]any{"syncId": syncID})
	if Str(prev, "state") != "conflict" || FindItem(projItems(prev, "conflicts"), "path", "compose.yaml") == nil {
		t.Fatalf("gitops.backup_preview with both sides changed = %v", prev)
	}
	if msg := t.MustFail("gitops.sync", map[string]any{"syncId": syncID}, true); statusOf(msg) != 409 {
		t.Fatalf("gitops.sync on a conflict = %s, want HTTP 409", msg)
	}
	if st := t.Must("gitops.status", map[string]any{"syncId": syncID}); Str(st, "backupState") != "needs_attention" {
		t.Fatalf("gitops.status after a conflict = %v", st)
	}
	resolve := map[string]any{"syncId": syncID, "strategy": "use_repository"}
	if msg := t.MustFail("gitops.backup_resolve_conflict", resolve, false); !strings.Contains(msg, "use_repository writes the repository's files") {
		t.Fatalf("gitops.backup_resolve_conflict without confirm = %s", msg)
	}
	if rc := t.MustConfirm("gitops.backup_resolve_conflict", resolve); Str(rc, "success") != "true" {
		t.Fatalf("gitops.backup_resolve_conflict use_repository = %v", rc)
	}
	if c := gitopsProjectCompose(t, pid); !strings.Contains(c, theirs) {
		t.Fatalf("project compose after use_repository = %q", c)
	}
	if prev = t.Must("gitops.backup_preview", map[string]any{"syncId": syncID}); Str(prev, "state") != "clean" {
		t.Fatalf("gitops.backup_preview after resolving = %v", prev)
	}
}

func gitopsAdopt(t *T, g *projGit) {
	repo := projRepoCreate(t, g, "adopt-repo")
	name := t.Name("adopt")
	proj := projCreate(t, name, gitopsCompose("local-"+t.Surface), "GREETING=local\n", nil, nil)
	pid := Str(proj, "id")
	params := map[string]any{
		"name": name, "repositoryId": Str(repo, "id"), "branch": "main", "composePath": "stack/compose.yaml",
		"projectId": pid, "envContent": "GREETING=adopted", "autoSync": false, "maxSyncFiles": 0,
	}

	// Adopting a project rewrites its files from Git: destructive when
	// projectId is sent, with the confirmation note in the refusal.
	msg := t.MustFail("gitops.create", params, false)
	if !strings.Contains(msg, "destructive when") || !strings.Contains(msg, "writes the repository's files over that project's") {
		t.Fatalf("gitops.create with projectId without confirm = %s", msg)
	}
	created := t.MustConfirm("gitops.create", params)
	syncID := Str(created, "id")
	if syncID == "" || Str(created, "projectId") != pid || Str(created, "projectName") != name || Str(created, "lastSyncStatus") != "success" {
		t.Fatalf("gitops.create adopting %s = %v", pid, created)
	}
	t.Cleanup("gitops.delete", map[string]any{"syncId": syncID})
	if c := gitopsProjectCompose(t, pid); !strings.Contains(c, "gitops-") {
		t.Fatalf("adopted project compose = %q, want the repository's", c)
	}
	if got := t.Must("project.compose", map[string]any{"projectId": pid}); !strings.Contains(Str(got, "envContent"), "GREETING=adopted") {
		t.Fatalf("adopted project env = %q, want envContent merged in", Str(got, "envContent"))
	}
	if Str(created, "maxSyncFiles") != "0" {
		// An explicit 0 (no limit) is stored on create since Arcane v3.2.1
		// (#5168, v3.2.0 stored the column default 500).
		t.Fatalf("gitops.create maxSyncFiles 0 stored as %s", Str(created, "maxSyncFiles"))
	}
	upd := t.Must("gitops.update", map[string]any{"syncId": syncID, "maxSyncFiles": 7, "envContent": "GREETING=updated"})
	if Str(upd, "maxSyncFiles") != "7" || Str(upd, "envContent") != "GREETING=updated" || Str(upd, "lastSyncStatus") != "pending" {
		t.Fatalf("gitops.update = %v", upd)
	}
	if res := t.MustConfirm("gitops.sync", map[string]any{"syncId": syncID}); Str(res, "success") != "true" {
		t.Fatalf("gitops.sync after envContent = %v", res)
	}
	if got := t.Must("gitops.get", map[string]any{"syncId": syncID}); Str(got, "lastSyncStatus") != "success" || Str(got, "envContent") != "GREETING=updated" {
		t.Fatalf("gitops.get after the sync = %v", got)
	}
	gitopsRedeployPolicy(t, syncID)
	t.MustConfirm("gitops.delete", map[string]any{"syncId": syncID})
	t.MustFail("gitops.status", map[string]any{"syncId": syncID}, false)
}

// gitopsRedeployPolicy checks redeployPolicy (Arcane v3.3.0, #5202,
// resolveRedeployPolicy in gitops/helpers.go): never is stored, a
// redeployAfterSync true that contradicts it is refused with 400, and a
// value outside the enum is refused before the call.
func gitopsRedeployPolicy(t *T, syncID string) {
	t.Helper()
	if upd := t.Must("gitops.update", map[string]any{"syncId": syncID, "redeployPolicy": "never"}); Str(upd, "redeployPolicy") != "never" {
		t.Fatalf("gitops.update redeployPolicy never = %v", upd)
	}
	if got := t.Must("gitops.get", map[string]any{"syncId": syncID}); Str(got, "redeployPolicy") != "never" {
		t.Fatalf("gitops.get after redeployPolicy never = %v", got)
	}
	msg := t.MustFail("gitops.update", map[string]any{"syncId": syncID, "redeployPolicy": "never", "redeployAfterSync": true}, false)
	if statusOf(msg) != 400 || !strings.Contains(msg, "redeployPolicy conflicts with redeployAfterSync") {
		t.Fatalf("gitops.update redeployPolicy never with redeployAfterSync true = %s, want 400", msg)
	}
	if bad := t.MustFail("gitops.update", map[string]any{"syncId": syncID, "redeployPolicy": "sometimes"}, false); !strings.Contains(bad, "redeployPolicy") {
		t.Fatalf("gitops.update redeployPolicy sometimes = %s", bad)
	}
	if upd := t.Must("gitops.update", map[string]any{"syncId": syncID, "redeployPolicy": "running"}); Str(upd, "redeployPolicy") != "running" {
		t.Fatalf("gitops.update redeployPolicy running = %v", upd)
	}
}

func gitopsSwarmStack(t *T, g *projGit) {
	swarmPull(t, "busybox", "1.37")
	repo := projRepoCreate(t, g, "stack-repo")
	// The swarm agent reads its own copy of the repositories.
	t.Must("environment.sync", nil)
	t.Cleanup("environment.sync", nil)
	name := t.Name("gstk")
	// A files-only policy is refused for a stack (Arcane v3.3.0,
	// validateRedeployPolicyForTarget).
	if msg := t.MustFail("gitops.create", map[string]any{
		"name": name, "repositoryId": Str(repo, "id"), "branch": "main", "composePath": "stack/compose.yaml",
		"targetType": "swarm_stack", "autoSync": false, "redeployPolicy": "never",
	}, false); !strings.Contains(msg, "files-only redeploy policy is not supported for swarm stack syncs") {
		t.Fatalf("gitops.create swarm_stack redeployPolicy never = %s", msg)
	}
	created := t.Must("gitops.create", map[string]any{
		"name": name, "repositoryId": Str(repo, "id"), "branch": "main", "composePath": "stack/compose.yaml",
		"targetType": "swarm_stack", "autoSync": false,
	})
	syncID := Str(created, "id")
	if syncID == "" || Str(created, "targetType") != "swarm_stack" || Str(created, "lastSyncStatus") != "success" {
		t.Fatalf("gitops.create swarm_stack = %v", created)
	}
	t.Cleanup("swarm_stack.delete", map[string]any{"name": name})
	t.Cleanup("gitops.delete", map[string]any{"syncId": syncID, "removeStack": true})
	if s := t.Must("swarm_stack.get", map[string]any{"name": name}); Str(s, "namespace") != name {
		t.Fatalf("swarm_stack.get of the synced stack = %v", s)
	}

	del := map[string]any{"syncId": syncID, "removeStack": true}
	if msg := t.MustFail("gitops.delete", del, false); !strings.Contains(msg, "removeStack also removes the Swarm stack") {
		t.Fatalf("gitops.delete removeStack without confirm = %s", msg)
	}
	t.MustConfirm("gitops.delete", del)
	t.Eventually(60*time.Second, "the synced stack to go", func() bool {
		return t.Call("swarm_stack.get", map[string]any{"name": name}, false).IsError
	})
}

// gitopsDisabledRepository checks Arcane v3.2.1's refusal of a repository
// disabled with git_repository.update (#5172): gitops.create, gitops.import
// and gitops.sync answer 400 repository is disabled, and enabling it again
// lets the same sync run.
func gitopsDisabledRepository(t *T, g *projGit) {
	repo := projRepoCreate(t, g, "off-repo")
	repoID := Str(repo, "id")
	setEnabled := func(on bool) {
		t.Helper()
		t.Must("git_repository.update", map[string]any{"id": repoID, "enabled": on})
		if got := t.Must("git_repository.get", map[string]any{"id": repoID}); Str(got, "enabled") != map[bool]string{true: "true", false: "false"}[on] {
			t.Fatalf("git_repository.get after enabled=%v = %v", on, got)
		}
	}
	name := t.Name("off")
	pname := name + "-p"
	gitopsDestroyProject(t, pname)
	params := map[string]any{
		"name": name, "repositoryId": repoID, "branch": "main", "composePath": "stack/compose.yaml",
		"projectName": pname, "autoSync": false,
	}

	setEnabled(false)
	if msg := t.MustFail("gitops.create", params, false); !strings.Contains(msg, "repository is disabled") {
		t.Fatalf("gitops.create on a disabled repository = %s", msg)
	}
	if l := t.Must("gitops.list", map[string]any{"repositoryId": repoID}); len(Items(l)) != 0 {
		t.Fatalf("gitops.create on a disabled repository left a sync: %v", l)
	}
	iname := t.Name("off-import")
	imp := t.Must("gitops.import", map[string]any{"body": []any{map[string]any{
		"syncName": iname, "gitRepo": Str(repo, "name"), "branch": "main", "dockerComposePath": "stack/compose.yaml",
		"autoSync": false, "syncInterval": 60, "projectName": iname + "-p",
	}}})
	if Str(imp, "successCount") != "0" || Str(imp, "failedCount") != "1" || !strings.Contains(Str(imp, "errors"), "repository is disabled") {
		t.Fatalf("gitops.import on a disabled repository = %v", imp)
	}

	setEnabled(true)
	created := t.Must("gitops.create", params)
	syncID := Str(created, "id")
	if syncID == "" || Str(created, "lastSyncStatus") != "success" {
		t.Fatalf("gitops.create on the enabled repository = %v", created)
	}
	t.Cleanup("gitops.delete", map[string]any{"syncId": syncID})

	setEnabled(false)
	if msg := t.MustFail("gitops.sync", map[string]any{"syncId": syncID}, true); !strings.Contains(msg, "repository is disabled") || statusOf(msg) != 400 {
		t.Fatalf("gitops.sync on a disabled repository = %s", msg)
	}
	setEnabled(true)
	if res := t.MustConfirm("gitops.sync", map[string]any{"syncId": syncID}); Str(res, "success") != "true" {
		t.Fatalf("gitops.sync after enabling the repository again = %v", res)
	}
	t.MustConfirm("gitops.delete", map[string]any{"syncId": syncID})
}
