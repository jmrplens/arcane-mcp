// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"strings"
	"testing"
	"time"
)

// Scenarios of the project domain for what Arcane v3.5.0 changed: a service
// whose pull_policy is never keeps its local image in updateservices
// (#5626), restart and updateservices of an unknown project are a 404
// (#5855), and a directory that holds another project is neither set aside
// by a destroy that keeps the files nor moved by a rename (#5646).

// TestProjectV350_ServiceUpdates updates a service whose image no registry
// serves (port 1 refuses every pull) and whose pull_policy is never.
func TestProjectV350_ServiceUpdates(t *testing.T) {
	EachSurface(t, func(t *T) {
		pullTestImage(t)
		repo := "127.0.0.1:1/" + t.Name("sd-never")
		t.Must("image.tag", map[string]any{"name": testImage, "repository": repo, "tag": "v1"})
		t.Cleanup("image.delete", map[string]any{"imageId": repo + ":v1"})
		withPolicy := func(policy string) string {
			return strings.Replace(u5Compose(repo+":v1", "never-"+t.Surface), "    command:", "    pull_policy: "+policy+"\n    command:", 1)
		}
		id := Str(projCreate(t, t.Name("sd-never"), withPolicy("never"), "", nil, nil), "id")
		u5Up(t, "", id)
		before := u5Container(t, t.EnvID(), id)

		update := map[string]any{"action": "updateservices", "projectId": id, "services": []any{"app"}}
		t.MustConfirm("project.lifecycle", update)
		after := u5Container(t, t.EnvID(), id)
		if after == before {
			t.Fatalf("updateservices left the container %s of a pull_policy never service, want it recreated", before)
		}

		// The same service under another policy is pulled, and fails.
		t.MustConfirm("project.update", map[string]any{"projectId": id, "composeContent": withPolicy("missing")})
		if msg := t.MustFail("project.lifecycle", update, true); statusOf(msg) != 400 || !strings.Contains(msg, "Failed to update project: ") {
			t.Fatalf("updateservices over an image no registry serves = %s, want 400 with the failed pull", msg)
		}
		if now := u5Container(t, t.EnvID(), id); now != after {
			t.Fatalf("the failed updateservices replaced the container: %s, was %s", now, after)
		}

		unknown := projUUID()
		for action, prefix := range map[string]string{"restart": "Failed to restart project: ", "updateservices": "Failed to update project: "} {
			msg := t.MustFail("project.lifecycle", map[string]any{"action": action, "projectId": unknown}, action == "updateservices")
			if statusOf(msg) != 404 || !strings.Contains(msg, prefix) {
				t.Fatalf("project.lifecycle %s of an unknown project = %s, want 404 %q", action, msg, prefix)
			}
		}
	})
}

// TestProjectV350_SharedDirectory runs on an agent of its own, whose
// projects directory the scenario can write to behind Arcane's back.
func TestProjectV350_SharedDirectory(t *testing.T) {
	env := pbAgent(t)
	if env == "" {
		return
	}
	EachSurface(t, func(t *T) { sharedDirectory(t, env) })
}

// sharedDirectory makes a project directory that holds another project:
// Arcane finds the inner one first, and the outer one once it has a compose
// file of its own.
func sharedDirectory(t *T, env string) {
	outer, inner := t.Name("sd-outer"), t.Name("sd-inner")
	root := pbProjectsRoot + "/" + pbAgentName()
	write := func(label, dir string) {
		code, out := pbRunOnce(t, t.Name(label), map[string]any{"binds": []any{root + ":/p"}},
			"mkdir -p /p/"+dir+" && printf 'services:\\n  app:\\n    image: busybox:1.37\\n' > /p/"+dir+"/compose.yaml && chown -R 65532:65532 /p/"+outer)
		if code != "0" {
			t.Fatalf("writing %s: exit %s: %s", dir, code, out)
		}
	}
	find := func(name string) string {
		return Str(FindItem(Items(t.Must("project.list", pv3On(env, map[string]any{"search": name}))), "name", name), "id")
	}
	found := func(name string) string {
		var id string
		t.Eventually(120*time.Second, "Arcane to find project "+name, func() bool {
			id = find(name)
			return id != ""
		})
		return id
	}
	write("sd-mk-inner", outer+"/"+inner)
	innerID := found(inner)
	write("sd-mk-outer", outer)
	outerID := found(outer)
	if find(inner) != innerID {
		t.Fatalf("project %s is gone once %s was found", inner, outer)
	}

	const shared = "so its files are shared with another project"
	for _, removeFiles := range []bool{true, false} {
		msg := t.MustFail("project.destroy", pv3On(env, map[string]any{"projectId": outerID, "removeFiles": removeFiles}), true)
		if statusOf(msg) != 400 || !strings.Contains(msg, shared) {
			t.Fatalf("project.destroy removeFiles=%v of a directory that holds another project = %s, want 400 %q", removeFiles, msg, shared)
		}
	}
	if msg := t.MustFail("project.update", pv3On(env, map[string]any{"projectId": outerID, "name": outer + "-moved"}), true); !strings.Contains(msg, shared) {
		t.Fatalf("project.update renaming a directory that holds another project = %s, want %q", msg, shared)
	}
	for id, name := range map[string]string{outerID: outer, innerID: inner} {
		if got := t.Must("project.get", pv3On(env, map[string]any{"projectId": id})); Str(got, "name") != name {
			t.Fatalf("project.get after the refusals = %v, want %s", got, name)
		}
	}

	// The way out the help names: the inner project first.
	t.MustConfirm("project.destroy", pv3On(env, map[string]any{"projectId": innerID, "removeFiles": true}))
	t.MustConfirm("project.destroy", pv3On(env, map[string]any{"projectId": outerID, "removeFiles": false}))
	mustFailWithStatus(t, "project.get", pv3On(env, map[string]any{"projectId": outerID}), false, 404)
}
