// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

// The bind mounts of project backups (Arcane v3.4.0, #5385), run by
// TestProjectV341_OwnAgent on its own agent: a host directory a project
// mounts is listed by options, backed up and restored only when volumes
// names its path, and a restore overwrites it in place.

// u5BindProjects is the agent's projects directory on the daemon, the one
// that holds the folder of every project of pbAgent.
func u5BindProjects() string {
	return pbProjectsRoot + "/" + pbAgentName()
}

// u5BindCompose mounts a named volume, the host directories dir and beside
// writable, dir's folder sub, dir-ro read-only, a folder of the project
// itself and the directory that holds the project's folder. Only dir and
// beside can be backed up as bind mounts.
func u5BindCompose(dir, beside string) string {
	return `services:
  app:
    image: ` + testImage + `
    command: ["sh", "-c", "trap 'exit 0' TERM; while true; do sleep 1; done"]
    volumes:
      - store:/data
      - ` + dir + `:/ext
      - ` + beside + `:/beside
      - ` + dir + `/sub:/sub
      - ` + dir + `-ro:/ro:ro
      - ./own:/own
      - ` + u5BindProjects() + `:/projects
    labels:
      arcane-mcp-e2e: "` + runID + `"
volumes:
  store: {}
`
}

// u5BindFileRe matches a line of u5HostFiles' output.
var u5BindFileRe = regexp.MustCompile(`U5F:([^:]+):([^:"\\]*):U5E`)

// u5HostShell runs a shell script on the estate daemon with its
// /e2e-projects at the same path, and returns the output.
func u5HostShell(t *T, script string) string {
	t.Helper()
	code, out := pbRunOnce(t, pbName(t, fmt.Sprintf("u5sh%d", pbSeq.Add(1))),
		map[string]any{"binds": []any{pbProjectsRoot + ":" + pbProjectsRoot}}, script)
	if code != "0" {
		t.Fatalf("%q on the estate daemon: exit %s: %s", script, code, out)
	}
	return out
}

// u5HostFiles reads the files of a host directory, name to content.
func u5HostFiles(t *T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	for _, m := range u5BindFileRe.FindAllStringSubmatch(u5HostShell(t, "cd "+dir+` && for f in *; do printf 'U5F:%s:%s:U5E\n' "$f" "$(cat "$f")"; done`), -1) {
		files[m[1]] = m[2]
	}
	return files
}

// u5BindKeys are the keys of the kind bind entries of an answer's volumes.
func u5BindKeys(data map[string]any) []string {
	var keys []string
	for _, v := range platformList(data, "volumes") {
		if Str(v, "kind") == "bind" {
			keys = append(keys, Str(v, "key"))
		}
	}
	return keys
}

// u5Binds backs up and restores a project that mounts two host directories
// outside its folder: dir outside the agent's projects directory, and beside
// inside it, next to the project's folder, which is backed up but cannot be
// restored in place because Arcane's own container mounts the projects
// directory whole.
func u5Binds(t *T, env string) {
	on := func(args map[string]any) map[string]any { return vbOn(env, args) }
	dir := pbProjectsRoot + "/" + pbName(t, "bind")
	beside := u5BindProjects() + "/" + pbName(t, "bind")
	t.T.Cleanup(func() {
		root := map[string]any{"binds": []any{pbProjectsRoot + ":" + pbProjectsRoot}}
		if code, out := pbRunOnce(t, pbName(t, "bind-rm"), root, "rm -rf "+dir+" "+dir+"-ro "+beside); code != "0" {
			t.Logf("cleanup: removing %s and %s: exit %s: %s", dir, beside, code, out)
		}
	})
	u5HostShell(t, "mkdir -p "+dir+"/sub "+dir+"-ro "+beside+" && echo one > "+dir+"/keep.txt && echo one > "+beside+"/keep.txt")

	id := pv3Create(t, env, pbName(t, "bindapp"), u5BindCompose(dir, beside), "")
	pbDropBackups(t, env, id)
	options := func() map[string]any {
		return t.Must("project_backup.options", on(map[string]any{"projectId": id}))
	}
	// Declared only: no container mounts it yet.
	if keys := u5BindKeys(options()); len(keys) != 0 {
		t.Fatalf("project_backup.options before the first deploy lists bind mounts %v, want none", keys)
	}
	u5Up(t, env, id)
	u5BindOptions(t, env, id, options(), dir, beside)
	for _, unlisted := range []string{dir + "-ro", dir + "/sub", u5BindProjects()} {
		pbFail(t, "project_backup.create", on(map[string]any{"projectId": id, "volumes": []any{unlisted}}), false, 400,
			unlisted+" is not a writable bind mount declared and deployed by project")
	}

	plain := pbCreate(t, env, map[string]any{"projectId": id, "stopContainers": false})
	if pbStore(plain)["included"] != true {
		t.Fatalf("a backup without volumes = %v, want the store volume", plain)
	}
	full := pbCreate(t, env, map[string]any{"projectId": id, "volumes": []any{"store", dir, beside}})
	if pbStore(full)["included"] != true {
		t.Fatalf("a backup naming the store = %v, want it included", full)
	}
	for _, key := range []string{dir, beside} {
		if b := FindItem(platformList(plain, "volumes"), "key", key); b != nil && b["included"] == true {
			t.Fatalf("a backup without volumes holds the bind mount %s: %v", key, plain)
		}
		if b := FindItem(platformList(full, "volumes"), "key", key); b == nil || Str(b, "kind") != "bind" || b["included"] != true {
			t.Fatalf("a backup naming the bind mount %s = %v, want it included", key, full)
		}
	}
	u5BindRestore(t, env, id, dir, Str(plain, "id"), Str(full, "id"))
	u5BindInUse(t, env, id, beside, Str(full, "id"))
	u5BindOutsideContainer(t, env, id, dir, Str(full, "id"))
	u5BindPolicy(t, env, id, dir)
	u5BindRestoreAsNew(t, env, id, dir, beside, Str(full, "id"))

	// Without a container that mounts it, the path is no longer the
	// project's.
	t.MustConfirm("project.lifecycle", on(map[string]any{"action": "down", "projectId": id}))
	if keys := u5BindKeys(options()); len(keys) != 0 {
		t.Fatalf("project_backup.options after down lists bind mounts %v, want none", keys)
	}
	pbFail(t, "project_backup.restore", on(map[string]any{"projectId": id, "backupId": Str(full, "id"), "files": false, "volumes": []any{dir}}), true, 400,
		"no longer has volume "+dir)
}

// u5BindOptions checks the deployed project's options: the writable
// external directories dirs alone, not included by default, which
// project.export_options leaves out and backup.project_options lists.
func u5BindOptions(t *T, env, id string, opts map[string]any, dirs ...string) {
	t.Helper()
	if keys := u5BindKeys(opts); len(keys) != len(dirs) {
		t.Fatalf("project_backup.options lists the bind mounts %v, want %v alone", keys, dirs)
	}
	for _, dir := range dirs {
		if bind := FindItem(platformList(opts, "volumes"), "key", dir); bind == nil || Str(bind, "name") != dir || bind["included"] != false {
			t.Fatalf("project_backup.options = %v, want the bind mount %s, not included", opts, dir)
		}
	}
	exp := t.Must("project.export_options", vbOn(env, map[string]any{"projectId": id}))
	if len(u5BindKeys(exp)) != 0 || pbStore(exp) == nil {
		t.Fatalf("project.export_options = %v, want the store volume and no bind mount", exp)
	}
	global := t.Must("backup.project_options", nil)
	row := FindItem(Items(global), "id", id)
	for _, dir := range dirs {
		if row == nil || FindItem(platformList(row, "volumes"), "key", dir) == nil {
			t.Fatalf("backup.project_options row of the project = %v, want the bind mount %s", row, dir)
		}
	}
}

// u5BindRestore changes the host directory and restores: a restore that
// does not name it leaves it alone, one that names it puts the backup's
// files back and deletes the others, after a safety backup that holds it.
func u5BindRestore(t *T, env, id, dir, plainID, fullID string) {
	t.Helper()
	u5HostShell(t, "echo two > "+dir+"/keep.txt && echo extra > "+dir+"/extra.txt")
	pbFail(t, "project_backup.restore", vbOn(env, map[string]any{"projectId": id, "backupId": fullID, "files": false, "volumes": []any{dir}}), false, 0,
		"that directory of the host is overwritten in place")
	pbFail(t, "project_backup.restore", vbOn(env, map[string]any{"projectId": id, "backupId": plainID, "files": false, "volumes": []any{dir}}), true, 400,
		"the backup does not include the data of volume "+dir)
	pbRestoreAndWait(t, env, map[string]any{"projectId": id, "backupId": fullID})
	if got := u5HostFiles(t, dir); got["keep.txt"] != "two" || got["extra.txt"] != "extra" {
		t.Fatalf("a restore that does not name the bind mount changed it: %v", got)
	}
	pbRestoreAndWait(t, env, map[string]any{"projectId": id, "backupId": fullID, "files": false, "volumes": []any{dir}})
	if got := u5HostFiles(t, dir); got["keep.txt"] != "one" || got["extra.txt"] != "" {
		t.Fatalf("%s after the restore holds %v, want keep.txt one and no extra.txt", dir, got)
	}
	for _, b := range Items(t.Must("project_backup.list", vbOn(env, map[string]any{"projectId": id}))) {
		if Str(b, "trigger") == "safety" {
			if v := FindItem(platformList(b, "volumes"), "key", dir); v == nil || v["included"] != true {
				t.Fatalf("the newest safety backup = %v, want it to hold the bind mount", b)
			}
			return
		}
	}
	t.Fatal("project_backup.list has no safety backup after the restores")
}

// u5BindInUse: a running container outside the project mounts the directory
// or one that holds it (Arcane's own container counts). options does not say
// so (inUse stays unset), and a restore of it is accepted but its activity
// fails before the directory is changed.
func u5BindInUse(t *T, env, id, dir, fullID string) {
	t.Helper()
	u5HostShell(t, "echo three > "+dir+"/keep.txt")
	opts := t.Must("project_backup.options", vbOn(env, map[string]any{"projectId": id}))
	if bind := FindItem(platformList(opts, "volumes"), "key", dir); bind == nil || bind["inUse"] == true {
		t.Fatalf("project_backup.options with %s mounted outside the project = %v, want it listed without inUse", dir, opts)
	}
	res := pbRun(t, "project_backup.restore", vbOn(env, map[string]any{"projectId": id, "backupId": fullID, "files": false, "volumes": []any{dir}}), true)
	act := pv3WaitActivity(t, env, Str(res, "activityId"), time.Minute)
	if Str(act, "activity.status") != "failed" || !strings.Contains(fmt.Sprint(act), dir+" is mounted by a running container outside project") {
		t.Fatalf("activity of a restore over a directory in use = %v, want it failed for the container outside the project", act)
	}
	if got := u5HostFiles(t, dir); got["keep.txt"] != "three" {
		t.Fatalf("the failed restore changed %s: %v", dir, got)
	}
}

// u5BindOutsideContainer runs u5BindInUse while a container of its own
// mounts the directory.
func u5BindOutsideContainer(t *T, env, id, dir, fullID string) {
	t.Helper()
	ctr := t.Must("container.create", map[string]any{
		"name": pbName(t, "outside"), "image": platformBusybox, "cmd": []any{"sh", "-c", "trap 'exit 0' TERM; while true; do sleep 1; done"},
		"labels": map[string]any{platformLabel: runID}, "hostConfig": map[string]any{"binds": []any{dir + ":/outside"}},
	})
	t.Cleanup("container.delete", map[string]any{"containerId": Str(ctr, "id"), "force": true})
	u5BindInUse(t, env, id, dir, fullID)
}

// u5BindPolicy stores a disabled policy that names the bind mount, and
// refuses one that names a path the project does not mount.
func u5BindPolicy(t *T, env, id, dir string) {
	t.Helper()
	update := func(volumes ...any) map[string]any {
		return vbOn(env, map[string]any{"projectId": id, "policies": []any{pbPolicy(map[string]any{"volumes": volumes})}})
	}
	pbFail(t, "project_backup.policies_update", update(dir+"-ro"), false, 400, dir+"-ro")
	t.Must("project_backup.policies_update", update("store", dir))
	got := platformList(t.Must("project_backup.policies_get", vbOn(env, map[string]any{"projectId": id})), "policies")
	if len(got) != 1 || !strings.Contains(fmt.Sprint(got[0]["volumes"]), dir) {
		t.Fatalf("project_backup.policies_get = %v, want one policy naming %s", got, dir)
	}
	t.Must("project_backup.policies_update", vbOn(env, map[string]any{"projectId": id, "policies": []any{}}))
}

// u5BindRestoreAsNew: the new project would mount the original's
// directories, so it is refused, and a bind mount cannot be restored there.
func u5BindRestoreAsNew(t *T, env, id, dir, beside, fullID string) {
	t.Helper()
	name := pbName(t, "bindcopy")
	args := map[string]any{"projectId": id, "backupId": fullID, "name": name}
	pbFail(t, "project_backup.restore_as_new", vbOn(env, args), false, 400, "would share external storage "+beside+", "+dir)
	args["volumes"] = []any{dir}
	pbFail(t, "project_backup.restore_as_new", vbOn(env, args), false, 400, "the backup does not include the data of volume "+dir)
	if FindItem(Items(t.Must("project.list", vbOn(env, map[string]any{"search": name}))), "name", name) != nil {
		t.Fatalf("a refused restore_as_new left project %s", name)
	}
}
