// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"encoding/base64"
	"strings"
	"testing"
	"time"
)

// swarmStackImage is the stacks' image. The compose names it with its
// registry: a deploy (resolveImage always) and swarm_stack.up query the
// image's registry for its digest at every deploy, so a bare busybox:1.37
// would ask Docker Hub even with the image present.
const swarmStackImage = "mirror.gcr.io/library/busybox:1.37"

// TestSwarm_Stacks renders, deploys, inspects, edits and removes a Swarm
// stack that uses an .env file and an extra source file (a stack config).
func TestSwarm_Stacks(t *testing.T) {
	EachSurfaceWith(t, Options{Env: Swarm}, func(t *T) {
		swarmPull(t, "mirror.gcr.io/library/busybox", "1.37")
		name := swsName(t, "stk")
		compose := swarmStackCompose(false)
		env := "GREETING=hello-" + runID + "\n"
		conf := "conf-" + runID
		files := []any{map[string]any{"relativePath": "app.conf", "content": base64.StdEncoding.EncodeToString([]byte(conf))}}

		// ---- deploy ----
		dep := t.MustConfirm("swarm_stack.deploy", map[string]any{
			"name": name, "composeContent": compose, "envContent": env, "files": files,
		})
		if Str(dep, "name") != name {
			t.Fatalf("swarm_stack.deploy = %v", dep)
		}
		t.Cleanup("swarm_stack.delete", map[string]any{"name": name})

		item := swarmItem(t, t.Must("swarm_stack.list", map[string]any{"search": name}), "name", name)
		if swarmNum(item, "services") != 1 {
			t.Fatalf("swarm_stack.list item = %v", item)
		}
		got := t.Must("swarm_stack.get", map[string]any{"name": name})
		if Str(got, "namespace") != name || swarmNum(got, "services") != 1 {
			t.Fatalf("swarm_stack.get = %v", got)
		}
		svcs := t.Must("swarm_stack.services", map[string]any{"name": name})
		web := swarmItem(t, svcs, "name", name+"_web")
		if Str(web, "stackName") != name {
			t.Fatalf("stack service = %v", web)
		}
		swarmWaitService(t, Str(web, "id"), 1)
		t.Eventually(60*time.Second, "the stack service's log line", func() bool {
			logs := t.Must("swarm_service.logs", map[string]any{"serviceId": name + "_web", "tail": "10", "seconds": 2})
			s := Str(logs, "lines")
			return strings.Contains(s, "greeting=hello-"+runID) && strings.Contains(s, "conf="+conf)
		})
		tasks := t.Must("swarm_stack.tasks", map[string]any{"name": name})
		if len(Items(tasks)) == 0 || Str(Items(tasks)[0], "serviceName") != name+"_web" {
			t.Fatalf("swarm_stack.tasks = %v", tasks)
		}

		swarmStackRenderAndSource(t, name, compose, env)
		swarmStackEditSource(t, name, files)

		// ---- delete ----
		swarmStackDelete(t, name)
		t.MustFail("swarm_stack.get", map[string]any{"name": name}, false)
		t.MustFail("swarm_stack.source_get", map[string]any{"name": name}, false)
		if l := t.Must("swarm_stack.list", map[string]any{"search": name}); FindItem(Items(l), "name", name) != nil {
			t.Fatalf("deleted stack still listed: %v", l)
		}
		if s := t.Must("swarm_service.list", map[string]any{"search": name}); len(Items(s)) != 0 {
			t.Fatalf("deleted stack's services still listed: %v", s)
		}
	})
}

// swarmStackRenderAndSource renders the stack's configuration and reads
// its saved source back.
func swarmStackRenderAndSource(t *T, name, compose, env string) {
	// ---- render ----
	// render_config takes no files: a file-based config resolves
	// against the saved source, so it renders once the stack exists.
	r := t.Must("swarm_stack.render_config", map[string]any{"name": name, "composeContent": compose, "envContent": env})
	if !strings.Contains(Str(r, "renderedCompose"), "MSG: hello-"+runID) || !strings.Contains(Str(r, "services"), name+"_web") ||
		!strings.Contains(Str(r, "configs"), "appconf") {
		t.Fatalf("swarm_stack.render_config = %v", r)
	}
	t.MustFail("swarm_stack.render_config", map[string]any{"name": name, "composeContent": "services: [unclosed"}, false)

	src := t.Must("swarm_stack.source_get", map[string]any{"name": name})
	if Str(src, "composeContent") != compose || Str(src, "envContent") != env {
		t.Fatalf("swarm_stack.source_get = %v", src)
	}
	srcFiles, _ := src["files"].([]any)
	var first map[string]any
	if len(srcFiles) == 1 {
		first, _ = srcFiles[0].(map[string]any)
	}
	if len(srcFiles) != 1 || Str(first, "relativePath") != "app.conf" {
		t.Fatalf("swarm_stack.source_get files = %v", src["files"])
	}
}

// swarmStackEditSource edits the stack's source, which Arcane redeploys
// (with prune), and checks that an invalid edit is refused.
func swarmStackEditSource(t *T, name string, files []any) {
	// ---- edit the source: Arcane redeploys it (with prune) ----
	compose2 := swarmStackCompose(true)
	env2 := "GREETING=bonjour-" + runID + "\n"
	upd := t.MustConfirm("swarm_stack.source_update", map[string]any{
		"name": name, "composeContent": compose2, "envContent": env2, "files": files,
	})
	if Str(upd, "composeContent") != compose2 {
		t.Fatalf("swarm_stack.source_update = %v", upd)
	}
	t.Eventually(60*time.Second, "the edited stack to have two services", func() bool {
		s := t.Must("swarm_stack.services", map[string]any{"name": name})
		return FindItem(Items(s), "name", name+"_api") != nil && FindItem(Items(s), "name", name+"_web") != nil
	})
	if src := t.Must("swarm_stack.source_get", map[string]any{"name": name}); Str(src, "envContent") != env2 {
		t.Fatalf("source after update = %v", src)
	}
	t.Eventually(90*time.Second, "the web service to pick up the new .env", func() bool {
		logs := t.Must("swarm_service.logs", map[string]any{"serviceId": name + "_web", "tail": "10", "seconds": 2})
		return strings.Contains(Str(logs, "lines"), "greeting=bonjour-"+runID)
	})
	swarmStackPartialEdit(t, name, compose2, files)
	// An invalid edit is refused and the saved source stays as it was.
	t.MustFail("swarm_stack.source_update", map[string]any{"name": name, "composeContent": "services:\n  x:\n    image: [\n"}, true)
	if src := t.Must("swarm_stack.source_get", map[string]any{"name": name}); Str(src, "composeContent") != compose2 {
		t.Fatalf("a failed source_update changed the saved source: %v", src)
	}
}

// swarmStackPartialEdit checks source_update's partial semantics (Arcane
// v3.2.1 handler.go:142-159, service.go:397-450): a field left out keeps its
// saved value, and files, when sent, replace every saved extra file.
func swarmStackPartialEdit(t *T, name, compose string, files []any) {
	t.Helper()
	// Only envContent: the compose and the extra file stay as saved.
	env3 := "GREETING=salut-" + runID + "\n"
	upd := t.MustConfirm("swarm_stack.source_update", map[string]any{"name": name, "envContent": env3})
	if Str(upd, "composeContent") != compose || Str(upd, "envContent") != env3 {
		t.Fatalf("swarm_stack.source_update with only envContent = %v", upd)
	}
	if got := swsSourceFiles(t, name); len(got) != 1 || got[0] != "app.conf" {
		t.Fatalf("source_update with only envContent changed the extra files: %v", got)
	}
	t.Eventually(90*time.Second, "the web service to pick up the .env of a partial edit", func() bool {
		logs := t.Must("swarm_service.logs", map[string]any{"serviceId": name + "_web", "tail": "10", "seconds": 2})
		return strings.Contains(Str(logs, "lines"), "greeting=salut-"+runID)
	})

	// Only files, with one more: it is saved, the .env stays.
	extra := map[string]any{"relativePath": "notes/extra.txt", "content": base64.StdEncoding.EncodeToString([]byte("extra-" + runID))}
	t.MustConfirm("swarm_stack.source_update", map[string]any{"name": name, "files": append(append([]any{}, files...), extra)})
	src := t.Must("swarm_stack.source_get", map[string]any{"name": name})
	if got := swsFilePaths(src); len(got) != 2 || got[0] != "app.conf" || got[1] != "notes/extra.txt" || Str(src, "envContent") != env3 || Str(src, "composeContent") != compose {
		t.Fatalf("source after a files-only edit = %v", src)
	}
	// The files sent replace the saved ones: the extra file is deleted.
	t.MustConfirm("swarm_stack.source_update", map[string]any{"name": name, "files": files})
	if got := swsSourceFiles(t, name); len(got) != 1 || got[0] != "app.conf" {
		t.Fatalf("source_update with fewer files kept the others: %v", got)
	}
}

// swarmStackCompose is the test stack: a web service that prints its .env
// value and a config read from an extra source file, plus (withAPI) a second
// service.
func swarmStackCompose(withAPI bool) string {
	c := `services:
  web:
    image: ` + swarmStackImage + `
    command: ["sh", "-c", "echo greeting=$${MSG} conf=$$(cat /etc/app.conf); trap 'exit 0' TERM; while true; do sleep 1; done"]
    environment:
      MSG: ${GREETING}
    configs:
      - source: appconf
        target: /etc/app.conf
`
	if withAPI {
		c += `  api:
    image: ` + swarmStackImage + `
    command: ["sh", "-c", "trap 'exit 0' TERM; while true; do sleep 1; done"]
`
	}
	return c + `configs:
  appconf:
    file: ./app.conf
`
}

// swarmStackDelete removes a stack in one call and checks that nothing of
// it is left: Arcane v2.16.1 answered the first call 404 "Swarm stack not
// found" after removing the services and left networks, configs and the
// saved source behind (#4410, fixed in v2.17.0 by #4505).
func swarmStackDelete(t *T, name string) {
	t.Helper()
	t.MustConfirm("swarm_stack.delete", map[string]any{"name": name})
	t.MustFail("swarm_stack.get", map[string]any{"name": name}, false)
	t.MustFail("swarm_stack.source_get", map[string]any{"name": name}, false)
}
