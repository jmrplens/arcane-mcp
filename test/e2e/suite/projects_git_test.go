// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"crypto/rand"
	"fmt"
	"strings"
	"testing"
)

// TestProjects_Git covers git repositories and GitOps syncs (deploy and
// backup) against a git smart-HTTP server run inside the estate's daemon.
func TestProjects_Git(t *testing.T) {
	g := projGitServer(t)
	t.Run("repository", func(t *testing.T) {
		EachSurface(t, func(t *T) { projRepository(t, g) })
	})
	// git_repository.sync, which replaces a manager's whole repository set,
	// runs on manager b in TestGitRepository_V3 (git_repository_v3_test.go).
	for _, env := range []Env{Local, Agent} {
		t.Run("gitops_"+env.Role, func(t *testing.T) {
			EachSurfaceWith(t, Options{Env: env}, func(t *T) { projGitOpsDeploy(t, g, env) })
		})
	}
	t.Run("gitops_backup", func(t *testing.T) {
		EachSurface(t, func(t *T) { projGitOpsBackup(t, g) })
	})
}

// projRepoCreate registers the git server as a repository with HTTP auth.
func projRepoCreate(t *T, g *projGit, label string) map[string]any {
	t.Helper()
	name := t.Name(label)
	repo := t.Must("git_repository.create", map[string]any{
		"name": name, "url": g.URL, "authType": "http", "username": projGitUser, "token": projGitToken,
		"description": "e2e git server", "commitAuthorName": "arcane-e2e", "commitAuthorEmail": "e2e@example.com",
	})
	if Str(repo, "id") == "" || Str(repo, "hasToken") != "true" || Str(repo, "url") != g.URL {
		t.Fatalf("git_repository.create = %v", repo)
	}
	gitrepoDropLater(t, Str(repo, "id"))
	return repo
}

func projRepository(t *T, g *projGit) {
	// Created with gitrepoCreate rather than projRepoCreate: the scenario
	// deletes the repository itself, so its cleanup must not try again.
	repo := gitrepoCreate(t, g, "repo", nil)
	id, name := Str(repo, "id"), Str(repo, "name")

	if list := t.Must("git_repository.list", map[string]any{"search": name}); FindItem(Items(list), "id", id) == nil {
		t.Fatalf("git_repository.list misses %s: %v", name, list)
	}
	if got := t.Must("git_repository.get", map[string]any{"id": id}); Str(got, "name") != name || Str(got, "username") != projGitUser {
		t.Fatalf("git_repository.get = %v", got)
	}
	if res := t.Must("git_repository.test", map[string]any{"id": id}); !strings.Contains(Str(res, "message"), "successful") {
		t.Fatalf("git_repository.test = %v", res)
	}
	t.Must("git_repository.test", map[string]any{"id": id, "branch": "dev"})

	branches := projItems(t.Must("git_repository.branches", map[string]any{"id": id}), "branches")
	main, dev := FindItem(branches, "name", "main"), FindItem(branches, "name", "dev")
	if main == nil || dev == nil || Str(main, "isDefault") != "true" {
		t.Fatalf("git_repository.branches = %v", branches)
	}
	root := projItems(t.Must("git_repository.browse_files", map[string]any{"id": id, "branch": "main"}), "files")
	if FindItem(root, "name", "stack") == nil {
		t.Fatalf("git_repository.browse_files main = %v", root)
	}
	stack := projItems(t.Must("git_repository.browse_files", map[string]any{"id": id, "branch": "dev", "path": "stack"}), "files")
	if FindItem(stack, "path", "stack/DEV") == nil || FindItem(stack, "path", "stack/compose.yaml") == nil {
		t.Fatalf("git_repository.browse_files dev/stack = %v", stack)
	}

	// A wrong token makes the connection test fail; the right one fixes it.
	t.MustConfirm("git_repository.update", map[string]any{"id": id, "token": "wrong", "description": "updated"})
	if got := t.Must("git_repository.get", map[string]any{"id": id}); Str(got, "description") != "updated" {
		t.Fatalf("git_repository.get after update = %v", got)
	}
	if msg := t.MustFail("git_repository.test", map[string]any{"id": id}, false); statusOf(msg) != 400 || !strings.Contains(strings.ToLower(msg), "auth") {
		t.Fatalf("git_repository.test with a wrong token = %s, want 400 naming the authentication", msg)
	}
	// branches and browse_files name themselves in the same failure since
	// Arcane v3.5.0 (#5853).
	if msg := t.MustFail("git_repository.branches", map[string]any{"id": id}, false); statusOf(msg) != 400 || !strings.Contains(msg, "Failed to list git repository branches: ") {
		t.Fatalf("git_repository.branches with a wrong token = %s", msg)
	}
	if msg := t.MustFail("git_repository.browse_files", map[string]any{"id": id, "branch": "main"}, false); statusOf(msg) != 400 || !strings.Contains(msg, "Failed to browse git repository files: ") {
		t.Fatalf("git_repository.browse_files with a wrong token = %s", msg)
	}
	t.MustConfirm("git_repository.update", map[string]any{"id": id, "token": projGitToken})
	t.Must("git_repository.test", map[string]any{"id": id})

	t.MustConfirm("git_repository.delete", map[string]any{"id": id})
	// Arcane v2.17.2 answers an unknown repository 404 (500 before, #4596).
	mustFailWithStatus(t, "git_repository.get", map[string]any{"id": id}, false, 404)
	mustFailWithStatus(t, "git_repository.delete", map[string]any{"id": id}, true, 404)
}

func projUUID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// projFindProject returns the project named name, or nil.
func projFindProject(t *T, name string) map[string]any {
	t.Helper()
	return FindItem(Items(t.Must("project.list", map[string]any{"search": name, "archived": "all"})), "name", name)
}

func projGitOpsDeploy(t *T, g *projGit, env Env) {
	pullTestImage(t)
	remote := env != Local
	if remote {
		// Runs last: drop the deleted repository from the agent again.
		t.Cleanup("environment.sync", nil)
	}
	repo := projRepoCreate(t, g, "gitops-repo-"+env.Role)
	repoID := Str(repo, "id")
	if remote {
		// Repositories live on the manager; a sync on an agent reads the
		// agent's copy, which only a resource sync (environment.sync) pushes.
		t.Must("environment.sync", nil)
	}
	name := t.Name("gitops-" + env.Role)
	pname := name + "-p"
	// Destroy the project the sync creates (registered first so it runs after
	// the sync is deleted).
	t.T.Cleanup(func() {
		if p := projFindProject(t, pname); p != nil {
			t.Call("project.lifecycle", map[string]any{"action": "down", "projectId": Str(p, "id")}, true)
			t.Call("project.destroy", map[string]any{"projectId": Str(p, "id"), "removeFiles": true, "removeVolumes": true}, true)
		}
	})
	created := t.Must("gitops.create", map[string]any{
		"name": name, "repositoryId": repoID, "branch": "main", "composePath": "stack/compose.yaml",
		"projectName": pname, "autoSync": false, "syncInterval": 60, "targetType": "project", "syncDirectory": true,
	})
	// Creating a deploy sync performs the first sync and creates the project.
	syncID := Str(created, "id")
	if syncID == "" || Str(created, "lastSyncStatus") != "success" || Str(created, "projectId") == "" {
		t.Fatalf("gitops.create = %v", created)
	}
	t.Cleanup("gitops.delete", map[string]any{"syncId": syncID})
	if !remote {
		// A sync stored on this manager holds the repository: 409 since
		// Arcane v2.17.2 (500 before, #4596), still with a generic message.
		mustFailWithStatus(t, "git_repository.delete", map[string]any{"id": repoID}, true, 409)
	}

	projGitOpsReads(t, syncID, repoID)

	p := projFindProject(t, pname)
	if p == nil || Str(p, "id") != Str(created, "projectId") {
		t.Fatalf("gitops sync project %s = %v", pname, p)
	}
	pid := Str(p, "id")
	t.Must("project.deploy", map[string]any{"action": "up", "projectId": pid})
	projWaitLogs(t, pid, "gitops-hello")

	if upd := t.Must("gitops.update", map[string]any{"syncId": syncID, "branch": "dev", "syncInterval": 120}); Str(upd, "syncInterval") != "120" {
		t.Fatalf("gitops.update = %v", upd)
	}
	if got := t.Must("gitops.get", map[string]any{"syncId": syncID}); Str(got, "branch") != "dev" {
		t.Fatalf("gitops.get after update = %v", got)
	}
	// The dev branch adds stack/DEV, which the directory sync brings in.
	t.MustConfirm("gitops.sync", map[string]any{"syncId": syncID})
	ws := t.Must("project.workspace_get", map[string]any{"projectId": pid})
	if f := FindItem(projItems(ws, "files"), "relativePath", "DEV"); f == nil || Str(f, "readOnlyReason") != "gitops_managed" {
		t.Fatalf("project workspace after the dev sync = %v", ws)
	}

	t.MustConfirm("gitops.delete", map[string]any{"syncId": syncID})
	t.MustFail("gitops.get", map[string]any{"syncId": syncID}, false)

	projGitOpsImport(t, Str(repo, "name"), env)
}

// projGitOpsReads reads the deploy sync syncID of repository repoID back
// (get, list, status, files) and syncs it once more.
func projGitOpsReads(t *T, syncID, repoID string) {
	if got := t.Must("gitops.get", map[string]any{"syncId": syncID}); Str(got, "branch") != "main" || Str(got, "repositoryId") != repoID {
		t.Fatalf("gitops.get = %v", got)
	}
	if list := t.Must("gitops.list", map[string]any{"repositoryId": repoID}); FindItem(Items(list), "id", syncID) == nil {
		t.Fatalf("gitops.list misses %s: %v", syncID, list)
	}
	if res := t.MustConfirm("gitops.sync", map[string]any{"syncId": syncID}); Str(res, "success") != "true" {
		t.Fatalf("gitops.sync = %v", res)
	}
	if st := t.Must("gitops.status", map[string]any{"syncId": syncID}); Str(st, "lastSyncStatus") != "success" || Str(st, "lastSyncCommit") == "" {
		t.Fatalf("gitops.status = %v", st)
	}
	if files := t.Must("gitops.browse_files", map[string]any{"syncId": syncID}); FindItem(projItems(files, "files"), "name", "stack") == nil {
		t.Fatalf("gitops.browse_files = %v", files)
	}
	if files := t.Must("gitops.browse_files", map[string]any{"syncId": syncID, "path": "stack"}); FindItem(projItems(files, "files"), "path", "stack/compose.yaml") == nil {
		t.Fatalf("gitops.browse_files stack = %v", files)
	}
}

// projGitOpsImport imports a sync described by repository name.
func projGitOpsImport(t *T, repoName string, env Env) {
	iname := t.Name("gitops-import-" + env.Role)
	ipname := iname + "-p"
	t.T.Cleanup(func() {
		if imported := projFindProject(t, ipname); imported != nil {
			t.Call("project.destroy", map[string]any{"projectId": Str(imported, "id"), "removeFiles": true, "removeVolumes": true}, true)
		}
	})
	imp := t.Must("gitops.import", map[string]any{"body": []any{map[string]any{
		"syncName": iname, "gitRepo": repoName, "branch": "main", "dockerComposePath": "stack/compose.yaml",
		"autoSync": false, "syncInterval": 60, "projectName": ipname,
	}}})
	if Str(imp, "successCount") != "1" {
		t.Fatalf("gitops.import = %v", imp)
	}
	isync := FindItem(Items(t.Must("gitops.list", map[string]any{"search": iname})), "name", iname)
	if isync == nil {
		t.Fatalf("gitops.import created no sync %s: %v", iname, imp)
	}
	t.MustConfirm("gitops.delete", map[string]any{"syncId": Str(isync, "id")})
}

func projGitOpsBackup(t *T, g *projGit) {
	repo := projRepoCreate(t, g, "backup-repo")
	name := t.Name("backup")
	dir := "backups/" + name
	proj := projCreate(t, name, projCompose("backup-"+name), "GREETING=backup\n", nil, map[string]string{"data/hello.txt": "backup\n"})
	pid := Str(proj, "id")

	// Creating a backup sync performs the first backup. projectId makes the
	// call need confirmation (gitops.create is destructive when it is sent).
	created := t.MustConfirm("gitops.create", map[string]any{
		"name": name, "repositoryId": Str(repo, "id"), "branch": "main", "mode": "backup",
		"projectId": pid, "backupDirectory": dir, "backupPaths": []any{"data"}, "autoSync": false, "backupOnSave": false,
	})
	syncID := Str(created, "id")
	// backupOnSave false is stored on create since Arcane v3.2.1 (#5168).
	if syncID == "" || Str(created, "mode") != "backup" || Str(created, "lastSyncStatus") != "success" || Str(created, "backupOnSave") != "false" {
		t.Fatalf("gitops.create backup = %v", created)
	}
	t.Cleanup("gitops.delete", map[string]any{"syncId": syncID})
	if prev := t.Must("gitops.backup_preview", map[string]any{"syncId": syncID}); Str(prev, "state") != "clean" {
		t.Fatalf("gitops.backup_preview after create = %v", prev)
	}

	// A change in Arcane shows in the preview and is committed by a sync.
	t.MustConfirm("project.update", map[string]any{"projectId": pid, "composeContent": projCompose("backup2-" + name)})
	prev := t.Must("gitops.backup_preview", map[string]any{"syncId": syncID})
	if Str(prev, "state") != "changes" || FindItem(projItems(prev, "changes"), "path", "compose.yaml") == nil {
		t.Fatalf("gitops.backup_preview after a change = %v", prev)
	}
	if res := t.MustConfirm("gitops.sync", map[string]any{"syncId": syncID}); Str(res, "success") != "true" {
		t.Fatalf("gitops.sync backup = %v", res)
	}
	entries := projItems(t.Must("gitops.backup_history", map[string]any{"syncId": syncID, "limit": 5}), "entries")
	if len(entries) != 2 {
		t.Fatalf("gitops.backup_history = %v", entries)
	}
	rev := t.Must("gitops.backup_revision", map[string]any{"syncId": syncID, "commit": Str(entries[0], "commit")})
	if d := FindItem(projItems(rev, "diffs"), "path", "compose.yaml"); d == nil || !strings.Contains(Str(d, "patch"), "+    command: [\"sh\", \"-c\", \"echo backup2-") {
		t.Fatalf("gitops.backup_revision = %v", rev)
	}

	// Someone edits the backup in the repository: a conflict, resolved by
	// keeping Arcane's files.
	out := t.Must("container.exec", map[string]any{"containerId": g.ContainerID, "command": "set -e; d=$(mktemp -d); git clone -q /srv/git/repo.git $d; cd $d; echo theirs > " + dir + "/data/hello.txt; git commit -qam theirs; git push -q origin main; echo pushed"})
	if !strings.Contains(Str(out, "output"), "pushed") {
		t.Fatalf("pushing a conflicting commit: %v", out)
	}
	prev = t.Must("gitops.backup_preview", map[string]any{"syncId": syncID})
	if Str(prev, "state") != "conflict" || FindItem(projItems(prev, "conflicts"), "path", "data/hello.txt") == nil {
		t.Fatalf("gitops.backup_preview after a remote edit = %v", prev)
	}
	rc := t.MustConfirm("gitops.backup_resolve_conflict", map[string]any{"syncId": syncID, "strategy": "use_arcane"})
	if Str(rc, "success") != "true" {
		t.Fatalf("gitops.backup_resolve_conflict = %v", rc)
	}
	if prev = t.Must("gitops.backup_preview", map[string]any{"syncId": syncID}); Str(prev, "state") != "clean" {
		t.Fatalf("gitops.backup_preview after resolving = %v", prev)
	}
	t.MustConfirm("gitops.delete", map[string]any{"syncId": syncID})
}
