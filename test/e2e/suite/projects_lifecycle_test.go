// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/surfacecall"
)

// projCompose is a one-service project whose log line proves both the env
// file and the compose content reached the containers.
func projCompose(marker string) string {
	return `services:
  web:
    image: busybox:1.37
    command: ["sh", "-c", "echo ` + marker + `-${GREETING}; cat /data/hello.txt; trap 'exit 0' TERM; while true; do sleep 1; done"]
    volumes:
      - ./data:/data:ro
    labels:
      arcane-mcp-e2e: "` + runID + `"
`
}

// projJSON encodes a value as the JSON string a multipart part carries.
func projJSON(t *T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// projCreate creates a project with compose, env and a data/hello.txt file
// and registers its destruction.
func projCreate(t *T, name, compose, env string, tags []string, files map[string]string) map[string]any {
	t.Helper()
	changes := []any{}
	uploads := []any{}
	for path, content := range files {
		changes = append(changes, map[string]any{"operation": "create_file", "relativePath": path, "uploadIndex": len(uploads)})
		uploads = append(uploads, map[string]any{"filename": path[strings.LastIndex(path, "/")+1:], "content": content})
	}
	project := map[string]any{"name": name, "composeContent": compose, "envContent": env}
	if len(tags) > 0 {
		project["tags"] = tags
	}
	params := map[string]any{
		"project":  projJSON(t, project),
		"manifest": projJSON(t, map[string]any{"fileChanges": changes}),
	}
	if len(uploads) > 0 {
		params["files"] = uploads
	}
	created := t.Must("project.create", params)
	id := Str(created, "id")
	if id == "" || Str(created, "name") != name {
		t.Fatalf("project.create = %v", created)
	}
	t.Cleanup("project.destroy", map[string]any{"projectId": id, "removeFiles": true, "removeVolumes": true})
	return created
}

// projTagNames lists the names in a tags array.
func projTagNames(v any) []string {
	var out []string
	list, _ := v.([]any)
	for _, x := range list {
		switch tg := x.(type) {
		case string:
			out = append(out, tg)
		case map[string]any:
			out = append(out, Str(tg, "name"))
		}
	}
	return out
}

// projBlob returns the first embedded resource's content of a result.
func projBlob(res *surfacecall.Result) string {
	for _, c := range res.Raw.Content {
		if r, ok := c.(*mcp.EmbeddedResource); ok && r.Resource != nil {
			if r.Resource.Blob != nil {
				return string(r.Resource.Blob)
			}
			return r.Resource.Text
		}
	}
	if v, ok := res.Data["content"].(string); ok {
		return v
	}
	return ""
}

// projItems returns data[field] as a slice of objects.
func projItems(data map[string]any, field string) []map[string]any {
	return Items(map[string]any{"items": data[field]})
}

func projHas(list []string, s string) bool {
	return slices.Contains(list, s)
}

// TestProjects_Lifecycle drives a Compose project through its whole life on
// the local environment and on a direct agent.
func TestProjects_Lifecycle(t *testing.T) {
	for _, env := range []Env{Local, Agent} {
		t.Run(env.Role, func(t *testing.T) {
			EachSurfaceWith(t, Options{Env: env}, func(t *T) {
				projLifecycle(t, env)
			})
		})
	}
}

// TestProjects_ComposeFields reads back the two compose fields that Arcane
// v2.17.1's compose-go (v2.16.2) added to the six project responses: a
// service's umask (an integer, octal in the file) and a service network's
// use_service_name_alias. The output schema needs no override for them
// (compose-go marshals both as plain JSON); the validator mode checks that.
func TestProjects_ComposeFields(t *testing.T) {
	EachSurface(t, func(t *T) {
		name := t.Name("proj-fields")
		compose := `services:
  web:
    image: busybox:1.37
    umask: "0022"
    networks:
      default:
        use_service_name_alias: false
    labels:
      arcane-mcp-e2e: "` + runID + `"
`
		id := Str(projCreate(t, name, compose, "", nil, nil), "id")
		// project.get leaves services out (for a project that is not running);
		// project.compose always parses the file. Arcane's services list
		// carries no name field: this project has one service.
		got := t.Must("project.compose", map[string]any{"projectId": id})
		svcs := projItems(got, "services")
		if len(svcs) != 1 || Str(svcs[0], "umask") != "18" || Str(svcs[0], "networks.default.use_service_name_alias") != "false" {
			t.Fatalf("project.compose services = %v", got["services"])
		}
	})
}

func projLifecycle(t *T, env Env) {
	pullTestImage(t)
	name := t.Name("proj-" + env.Role)
	tag := "e2e-" + runID + "-" + t.Surface[:3]
	created := projCreate(t, name, projCompose("hello-"+name), "GREETING=world\n", []string{tag},
		map[string]string{"data/hello.txt": "file-" + name + "\n"})
	id := Str(created, "id")
	if names := projTagNames(created["tags"]); !projHas(names, tag) {
		t.Fatalf("project.create tags = %v, want %s", names, tag)
	}

	got := t.Must("project.get", map[string]any{"projectId": id})
	if Str(got, "name") != name || Str(got, "serviceCount") != "1" || Str(got, "status") != "stopped" {
		t.Fatalf("project.get = %v", got)
	}
	list := t.Must("project.list", map[string]any{"search": name})
	if FindItem(Items(list), "id", id) == nil {
		t.Fatalf("project.list does not show %s: %v", name, list)
	}
	counts := t.Must("project.counts", nil)
	if n, _ := counts["totalProjects"].(float64); n < 1 {
		t.Fatalf("project.counts = %v", counts)
	}
	if tags := t.Must("project.tags", nil); FindItem(Items(tags), "name", tag) == nil {
		t.Fatalf("project.tags misses %s: %v", tag, tags)
	}
	if refs := t.Must("project.references", nil); FindItem(Items(refs), "id", id) == nil {
		t.Fatalf("project.references misses %s: %v", id, refs)
	}
	compose := t.Must("project.compose", map[string]any{"projectId": id})
	if !strings.Contains(Str(compose, "composeContent"), "hello-"+name) || Str(compose, "envContent") != "GREETING=world\n" {
		t.Fatalf("project.compose = %v", compose)
	}

	projLifecycleWorkspace(t, id, name)

	up := t.Must("project.deploy", map[string]any{"action": "up", "projectId": id})
	if Str(up, "status") != "completed" {
		t.Fatalf("project.deploy up = %v", up)
	}
	// forceRecreate (like recreateVolumes and removeOrphans) recreates or
	// removes containers: refused without confirm, done with it.
	if msg := t.MustFail("project.deploy", map[string]any{"action": "up", "projectId": id, "forceRecreate": true}, false); !strings.Contains(msg, "destructive when") {
		t.Fatalf("project.deploy up forceRecreate without confirm = %q", msg)
	}
	if up = t.MustConfirm("project.deploy", map[string]any{"action": "up", "projectId": id, "forceRecreate": true}); Str(up, "status") != "completed" {
		t.Fatalf("project.deploy up forceRecreate = %v", up)
	}
	rt := t.Must("project.runtime", map[string]any{"projectId": id})
	if Str(rt, "status") != "running" || Str(rt, "runningCount") != "1" {
		t.Fatalf("project.runtime after up = %v", rt)
	}
	projWaitLogs(t, id, "hello-"+name+"-world", "updated-"+name)

	projLifecycleUpdate(t, id, name)

	projLifecycleTags(t, id, tag)

	// down, archive, unarchive.
	t.MustConfirm("project.lifecycle", map[string]any{"action": "down", "projectId": id})
	rt = t.Must("project.runtime", map[string]any{"projectId": id})
	if Str(rt, "runningCount") != "0" {
		t.Fatalf("project.runtime after down = %v", rt)
	}
	t.Must("project.lifecycle", map[string]any{"action": "archive", "projectId": id})
	if list = t.Must("project.list", map[string]any{"search": name}); FindItem(Items(list), "id", id) != nil {
		t.Fatalf("archived project still in the default list: %v", list)
	}
	if list = t.Must("project.list", map[string]any{"search": name, "archived": "true"}); FindItem(Items(list), "id", id) == nil {
		t.Fatalf("archived project missing from archived=true: %v", list)
	}
	t.Must("project.lifecycle", map[string]any{"action": "unarchive", "projectId": id})
	if got = t.Must("project.get", map[string]any{"projectId": id}); Str(got, "isArchived") != "false" {
		t.Fatalf("project.get after unarchive = %v", got)
	}

	t.MustConfirm("project.destroy", map[string]any{"projectId": id, "removeFiles": true, "removeVolumes": true})
	t.MustFail("project.get", map[string]any{"projectId": id}, false)
}

// projLifecycleWorkspace browses the workspace one folder at a time (Arcane
// v3 lists a folder per call, with no file tree revision), reads and
// downloads the uploaded file, then edits it against its baseline and adds
// another one in a single manifest. A stale baseline is a conflict.
func projLifecycleWorkspace(t *T, id, name string) {
	root := t.Must("project.workspace_get", map[string]any{"projectId": id})
	if dir := FindItem(projItems(root, "files"), "relativePath", "data"); dir == nil || Str(dir, "isDirectory") != "true" {
		t.Fatalf("project.workspace_get (top level) = %v", root)
	}
	data := t.Must("project.workspace_get", map[string]any{"projectId": id, "path": "data"})
	if FindItem(projItems(data, "files"), "relativePath", "data/hello.txt") == nil {
		t.Fatalf("project.workspace_get path=data = %v", data)
	}
	original := "file-" + name + "\n"
	file := t.Must("project.workspace_file_get", map[string]any{"projectId": id, "relativePath": "data/hello.txt"})
	if Str(file, "content") != original {
		t.Fatalf("project.workspace_file_get = %v", file)
	}
	// Arcane serves the file as application/octet-stream, so it arrives as
	// an embedded blob next to the metadata.
	dlRes := t.MustResult("project.workspace_file_download", map[string]any{"projectId": id, "relativePath": "data/hello.txt"}, false)
	if Str(dlRes.Data, "filename") != "hello.txt" || projBlob(dlRes) != original {
		t.Fatalf("project.workspace_file_download = %v (blob %q)", dlRes.Text, projBlob(dlRes))
	}
	update := func(baseline string) map[string]any {
		return map[string]any{
			"projectId": id,
			"manifest": projJSON(t, map[string]any{
				"fileChanges": []any{
					map[string]any{"operation": "update_file", "relativePath": "data/hello.txt", "uploadIndex": 0, "baselineIndex": 2},
					map[string]any{"operation": "create_file", "relativePath": "data/extra.txt", "uploadIndex": 1},
				},
			}),
			"files": []any{
				map[string]any{"filename": "hello.txt", "content": "updated-" + name + "\n"},
				map[string]any{"filename": "extra.txt", "content": "extra\n"},
				map[string]any{"filename": "baseline.txt", "content": baseline},
			},
		}
	}
	// A baseline that is not the file's content is a concurrent edit: the
	// whole manifest is refused and rolled back.
	if msg := t.MustFail("project.workspace_update", update("someone else's draft\n"), true); !strings.Contains(strings.ToLower(msg), "conflict") && !strings.Contains(strings.ToLower(msg), "changed") {
		t.Fatalf("project.workspace_update with a stale baseline = %q", msg)
	}
	if data = t.Must("project.workspace_get", map[string]any{"projectId": id, "path": "data"}); FindItem(projItems(data, "files"), "relativePath", "data/extra.txt") != nil {
		t.Fatalf("a refused workspace update left data/extra.txt: %v", data)
	}
	upd := t.MustConfirm("project.workspace_update", update(original))
	if !strings.Contains(Str(upd, "message"), "updated") {
		t.Fatalf("project.workspace_update = %v", upd)
	}
	if data = t.Must("project.workspace_get", map[string]any{"projectId": id, "path": "data"}); FindItem(projItems(data, "files"), "relativePath", "data/extra.txt") == nil {
		t.Fatalf("workspace after update = %v", data)
	}
	if file = t.Must("project.workspace_file_get", map[string]any{"projectId": id, "relativePath": "data/hello.txt"}); Str(file, "content") != "updated-"+name+"\n" {
		t.Fatalf("workspace file after update = %v", file)
	}
}

// projLifecycleUpdate gives the running project new compose content and env,
// applied by redeploy, then restarts, pulls and updates its service.
func projLifecycleUpdate(t *T, id, name string) {
	updated := t.MustConfirm("project.update", map[string]any{
		"projectId":      id,
		"composeContent": projCompose("changed-" + name),
		"envContent":     "GREETING=again\n",
	})
	if Str(updated, "envContent") != "GREETING=again\n" {
		t.Fatalf("project.update = %v", updated)
	}
	compose := t.Must("project.compose", map[string]any{"projectId": id})
	if !strings.Contains(Str(compose, "composeContent"), "changed-"+name) || Str(compose, "envContent") != "GREETING=again\n" {
		t.Fatalf("project.compose after update = %v", compose)
	}
	rd := t.MustConfirm("project.deploy", map[string]any{"action": "redeploy", "projectId": id, "pullPolicy": "never"})
	if Str(rd, "status") != "completed" {
		t.Fatalf("project.deploy redeploy = %v", rd)
	}
	projWaitLogs(t, id, "changed-"+name+"-again")

	t.Must("project.lifecycle", map[string]any{"action": "restart", "projectId": id, "services": []any{"web"}})
	pl := t.Must("project.deploy", map[string]any{"action": "pull", "projectId": id})
	if Str(pl, "status") != "completed" {
		t.Fatalf("project.deploy pull = %v", pl)
	}
	if updates := t.Must("project.updates", map[string]any{"projectId": id}); Str(updates, "id") != id {
		t.Fatalf("project.updates = %v", updates)
	}
	// busybox:1.37 was just pulled, so the check finds it current.
	chk := t.Must("updater.project_check", map[string]any{"projectId": id})
	if Str(chk, "hasUpdate") != "false" || Str(chk, "imageRefs") != `["busybox:1.37"]` {
		t.Fatalf("updater.project_check = %v", chk)
	}
	us := t.MustConfirm("project.lifecycle", map[string]any{"action": "updateservices", "projectId": id, "services": []any{"web"}})
	if !strings.Contains(Str(us, "message"), "updated") {
		t.Fatalf("project.lifecycle updateservices = %v", us)
	}
}

// projLifecycleTags attaches a second tag, then detaches the first.
func projLifecycleTags(t *T, id, tag string) {
	tag2 := tag + "-b"
	tu := t.Must("project.tags_update", map[string]any{"projectId": id, "name": tag2, "attached": true, "color": "blue"})
	if names := projTagNames(tu["tags"]); !projHas(names, tag2) {
		t.Fatalf("project.tags_update = %v", tu)
	}
	got := t.Must("project.get", map[string]any{"projectId": id})
	if names := projTagNames(got["tags"]); !projHas(names, tag) || !projHas(names, tag2) {
		t.Fatalf("project tags after attach = %v", names)
	}
	t.Must("project.tags_update", map[string]any{"projectId": id, "name": tag, "attached": false})
	got = t.Must("project.get", map[string]any{"projectId": id})
	if names := projTagNames(got["tags"]); projHas(names, tag) || !projHas(names, tag2) {
		t.Fatalf("project tags after detach = %v", names)
	}
	if list := t.Must("project.list", map[string]any{"tags": tag2}); FindItem(Items(list), "id", id) == nil {
		t.Fatalf("project.list tags=%s misses the project: %v", tag2, list)
	}
}

// projWaitLogs waits until the project's logs contain every marker.
func projWaitLogs(t *T, id string, markers ...string) {
	t.Helper()
	var last map[string]any
	t.Eventually(45*time.Second, "project logs "+strings.Join(markers, ", "), func() bool {
		last = t.Must("project.logs", map[string]any{"projectId": id, "tail": "50", "seconds": 1})
		lines := Str(last, "lines")
		for _, m := range markers {
			if !strings.Contains(lines, m) {
				return false
			}
		}
		return true
	})
}

// TestProjects_Build builds a project's image from a Dockerfile in its
// workspace.
func TestProjects_Build(t *testing.T) {
	EachSurface(t, func(t *T) {
		pullTestImage(t)
		name := t.Name("proj-build")
		image := name + "-img:e2e"
		compose := "services:\n  built:\n    build: ./ctx\n    image: " + image + "\n    pull_policy: build\n"
		created := projCreate(t, name, compose, "", nil, map[string]string{
			"ctx/Dockerfile": "FROM busybox:1.37\nRUN echo built-" + name + " > /built.txt\n",
		})
		id := Str(created, "id")
		t.Cleanup("image.delete", map[string]any{"imageId": image, "force": true})
		if got := t.Must("project.get", map[string]any{"projectId": id}); Str(got, "hasBuildDirective") != "true" {
			t.Fatalf("project.get hasBuildDirective = %v", got)
		}
		res := t.Must("project.build", map[string]any{"projectId": id, "services": []any{"built"}, "load": true})
		if Str(res, "status") != "completed" {
			t.Fatalf("project.build = %v", res)
		}
		imgs := t.Must("image.list", map[string]any{"search": name + "-img"})
		if FindItem(Items(imgs), "repoTags", image) == nil {
			t.Fatalf("built image %s not listed: %v", image, imgs)
		}
	})
}
