// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"strings"
	"testing"
)

// TestGitOps_V350 covers what Arcane v3.5.0 changed for GitOps syncs, with
// and without syncDirectory: a variable of the sync deleted from the
// project's .env stays deleted and leaves the sync (#5837), at once through
// project.update and at the next run after an edit outside Arcane, and an
// archived project is refused (#5643).
func TestGitOps_V350(t *testing.T) {
	g := projGitServer(t)
	for name, directory := range map[string]bool{"file": false, "directory": true} {
		t.Run(name, func(t *testing.T) {
			EachSurface(t, func(t *T) { gitopsRemovedVariable(t, g, directory) })
		})
	}
}

func gitopsRemovedVariable(t *T, g *projGit, directory bool) {
	repo := projRepoCreate(t, g, "sync-env-repo")
	name := t.Name("sync-env")
	gitopsDestroyProject(t, name+"-p")
	created := t.Must("gitops.create", map[string]any{
		"name": name, "repositoryId": Str(repo, "id"), "branch": "main", "composePath": "stack/compose.yaml",
		"projectName": name + "-p", "autoSync": false, "syncDirectory": directory, "envContent": "SYNC_KEEP=1\nSYNC_DROP=2\nSYNC_DISK=3\n",
	})
	syncID, pid := Str(created, "id"), Str(created, "projectId")
	if syncID == "" || pid == "" || Str(created, "lastSyncStatus") != "success" {
		t.Fatalf("gitops.create = %v", created)
	}
	t.Cleanup("gitops.delete", map[string]any{"syncId": syncID})
	projectEnv := func() string {
		return Str(t.Must("project.compose", map[string]any{"projectId": pid}), "envContent")
	}
	sync := map[string]any{"syncId": syncID}
	// holds checks which of the three variables a text still has.
	holds := func(what, text string, drop, disk bool) {
		t.Helper()
		if !strings.Contains(text, "SYNC_KEEP=1") || strings.Contains(text, "SYNC_DROP") != drop || strings.Contains(text, "SYNC_DISK") != disk {
			t.Fatalf("%s = %q, want SYNC_KEEP, SYNC_DROP %v, SYNC_DISK %v", what, text, drop, disk)
		}
	}
	syncEnv := func() string { return Str(t.Must("gitops.get", sync), "envContent") }
	env := projectEnv()
	holds("the synced project's .env", env, true, true)

	// Deleted through Arcane: the save takes it out of the sync, no run needed.
	t.MustConfirm("project.update", map[string]any{"projectId": pid, "envContent": strings.Replace(env, "SYNC_DROP=2", "", 1)})
	holds("envContent of the sync after project.update", syncEnv(), false, true)

	// Deleted from the file outside Arcane: the next run does.
	dir := Str(t.Must("project.get", map[string]any{"projectId": pid}), "path")
	if !strings.HasPrefix(dir, pbProjectsRoot+"/") {
		t.Fatalf("project.get path = %q, want one under %s", dir, pbProjectsRoot)
	}
	platformPull(t, "busybox", "1.37")
	if code, out := pbRunOnce(t, t.Name("sync-env-edit"), map[string]any{"binds": []any{dir + ":/p"}},
		"grep -q SYNC_DISK /p/.env && grep -v SYNC_DISK /p/.env > /tmp/env && cat /tmp/env > /p/.env"); code != "0" {
		t.Fatalf("editing %s/.env: exit %s: %s", dir, code, out)
	}
	holds("envContent of the sync before the run", syncEnv(), false, true)
	if res := t.MustConfirm("gitops.sync", sync); Str(res, "success") != "true" {
		t.Fatalf("gitops.sync = %v", res)
	}
	holds("the project's .env after the run", projectEnv(), false, false)
	holds("envContent of the sync after the run", syncEnv(), false, false)

	t.Must("project.lifecycle", map[string]any{"action": "archive", "projectId": pid})
	if msg := t.MustFail("gitops.sync", sync, true); !strings.Contains(msg, "project is archived") {
		t.Fatalf("gitops.sync of an archived project = %s", msg)
	}
	t.Must("project.lifecycle", map[string]any{"action": "unarchive", "projectId": pid})
	if res := t.MustConfirm("gitops.sync", sync); Str(res, "success") != "true" {
		t.Fatalf("gitops.sync after unarchive = %v", res)
	}
	t.MustConfirm("gitops.delete", sync)
}
