// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"context"
	"encoding/base64"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"
)

// Scenarios of the swarm_stack domain on Arcane v3.2.1 that TestSwarm_Stacks
// does not cover: the confirmation refusals, deploy's prune and resolveImage,
// down and up (new in v3.0.1), delete of a stack that only has a saved
// source, and what a deploy refused for its name leaves behind. Every stack
// goes on the estate's Swarm environment and is named swsName.

// swsName is a stack name unique to this run and surface:
// mcpe2e-swarm_stack-<run>-<surface>-<label>. Arcane names a stack's
// configs <stack>_<key>_<12 hex> and Docker caps them at 64 characters, so
// the label and the config keys stay short.
func swsName(t *T, label string) string {
	return fmt.Sprintf("mcpe2e-swarm_stack-%s-%s-%s", runID, t.Surface[:3], label)
}

// swsFilePaths returns the sorted relativePath of a saved source's files.
func swsFilePaths(src map[string]any) []string {
	raw, _ := src["files"].([]any)
	paths := make([]string, 0, len(raw))
	for _, f := range raw {
		if m, ok := f.(map[string]any); ok {
			paths = append(paths, Str(m, "relativePath"))
		}
	}
	slices.Sort(paths)
	return paths
}

// swsSourceFiles reads the stack's saved source and returns its file paths.
func swsSourceFiles(t *T, name string) []string {
	t.Helper()
	return swsFilePaths(t.Must("swarm_stack.source_get", map[string]any{"name": name}))
}

// swsRefused calls a destructive action without confirm and checks that the
// refusal names it as destructive and carries its ConfirmNote.
func swsRefused(t *T, id string, params map[string]any, note string) {
	t.Helper()
	msg := t.MustFail(id, params, false)
	if !strings.Contains(msg, id+" is destructive") || !strings.Contains(msg, "Nothing was done") || !strings.Contains(msg, note) {
		t.Fatalf("%s without confirm = %q, want the refusal with its ConfirmNote (%q)", id, msg, note)
	}
}

// swsCompose is the lifecycle stack: a web service that prints its .env
// value and a config read from an extra file and mounts a named volume
// (driver local, so Arcane creates it with the stack label), plus (withAPI)
// a second service. No service has a placement constraint: since Arcane
// v3.3.0 (getarcaneapp/arcane #5214) an update that keeps the digest keeps
// the platforms Docker set at create, so it no longer sends the nil
// Placement that crashed the Swarm manager's dockerd 28 on v3.2.1.
func swsCompose(withAPI bool) string {
	c := `services:
  web:
    image: ` + swarmStackImage + `
    command: ["sh", "-c", "echo greeting=$${MSG} conf=$$(cat /etc/app.conf); trap 'exit 0' TERM; while true; do sleep 1; done"]
    environment:
      MSG: ${GREETING}
    configs:
      - source: appconf
        target: /etc/app.conf
    volumes:
      - data:/data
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
volumes:
  data:
    driver: local
`
}

// swsServiceNames returns the sorted names of the stack's services.
func swsServiceNames(t *T, name string) []string {
	t.Helper()
	var names []string
	for _, s := range Items(t.Must("swarm_stack.services", map[string]any{"name": name})) {
		names = append(names, Str(s, "name"))
	}
	slices.Sort(names)
	return names
}

// swsPlatforms returns how many placement platforms the service's spec
// carries (spec.TaskTemplate.Placement.Platforms, as Docker returns it).
func swsPlatforms(t *T, serviceID string) int {
	t.Helper()
	svc := t.Must("swarm_service.get", map[string]any{"serviceId": serviceID})
	placement := swarmMap(svc, "spec.TaskTemplate.Placement")
	p, _ := placement["Platforms"].([]any)
	return len(p)
}

// swsWaitLog waits until the stack's web service prints the greeting and
// the config content.
func swsWaitLog(t *T, name, greeting, conf string) {
	t.Helper()
	t.Eventually(90*time.Second, "the stack's web log line greeting="+greeting, func() bool {
		logs := t.Must("swarm_service.logs", map[string]any{"serviceId": name + "_web", "tail": "10", "seconds": 2})
		s := Str(logs, "lines")
		return strings.Contains(s, "greeting="+greeting) && strings.Contains(s, "conf="+conf)
	})
}

// TestSwarmStackV3_Lifecycle deploys a stack, updates it with prune false,
// resolveImage never and a refused resolveImage, prunes a service, brings
// it down and up again, and deletes it once only its source is left.
func TestSwarmStackV3_Lifecycle(t *testing.T) {
	EachSurfaceWith(t, Options{Env: Swarm}, func(t *T) {
		swarmPull(t, "mirror.gcr.io/library/busybox", "1.37")
		conf := "life-" + runID
		s := swsLife{
			name: swsName(t, "life"), env: "GREETING=hola-" + runID + "\n", greeting: "hola-" + runID, conf: conf,
			files: []any{map[string]any{"relativePath": "app.conf", "content": base64.StdEncoding.EncodeToString([]byte(conf))}},
			full:  swsCompose(true), webOnly: swsCompose(false),
		}
		s.vol = s.name + "_data"

		// ---- every destructive action refuses without confirm ----
		swsRefused(t, "swarm_stack.deploy", map[string]any{"name": s.name, "composeContent": s.full}, "updated in place")
		swsRefused(t, "swarm_stack.source_update", map[string]any{"name": s.name, "envContent": s.env}, "redeployed from the changed source")
		swsRefused(t, "swarm_stack.up", map[string]any{"name": s.name}, "not in the saved source are removed")
		swsRefused(t, "swarm_stack.down", map[string]any{"name": s.name}, "until the stack is brought up again")
		swsRefused(t, "swarm_stack.delete", map[string]any{"name": s.name}, "cannot be brought up again")
		t.MustFail("swarm_stack.get", map[string]any{"name": s.name}, false)

		webID, platforms := swsFirstDeploy(t, s)
		swsUpdates(t, s, webID, platforms)
		swsDown(t, s)
		swsForceUpdateDown(t, s)
		swsUp(t, s)
		swsForceUpdate(t, s)
		swsDeleteSourceOnly(t, s)
	})
}

// swsLife is the lifecycle stack: its name, .env (and the greeting it
// sets), config content and file, composes with and without the api
// service, and its named volume.
type swsLife struct {
	name, env, greeting, conf string
	files                     []any
	full, webOnly, vol        string
}

// swsDropVolume removes vol at the end of the scenario. A stack's last task
// container can outlive swarm_stack.delete by several seconds and keeps the
// volume in use (409), so it retries for 60s and ignores a volume already
// gone (the scenario removes it itself when it gets that far).
func swsDropVolume(t *T, vol string) {
	t.T.Cleanup(func() {
		args := map[string]any{"volumeName": vol, "force": true}
		for deadline := time.Now().Add(60 * time.Second); ; {
			res, err := t.caller.Call(context.Background(), "volume.delete", args, true)
			switch {
			case err == nil && !res.IsError:
				ledger.cleanup(t, "volume.delete", t.Surface)
				return
			case err == nil && strings.Contains(res.Text, "in use") && time.Now().Before(deadline):
				time.Sleep(time.Second)
				continue
			case err != nil:
				t.Logf("cleanup volume.delete(%s): %v", vol, err)
			case !strings.Contains(res.Text, "404") && !strings.Contains(res.Text, "No such"):
				t.Logf("cleanup volume.delete(%s) failed: %s", vol, res.Text)
			}
			return
		}
	})
}

// swsFirstDeploy deploys the stack with two services, a config and a volume,
// checks list, services, tasks and the volume, and returns the web
// service's ID and how many placement platforms Docker set on it.
func swsFirstDeploy(t *T, s swsLife) (webID string, platforms int) {
	t.Helper()
	// Cleanups run last first: the volume goes after the stack.
	swsDropVolume(t, s.vol)
	dep := t.MustConfirm("swarm_stack.deploy", map[string]any{"name": s.name, "composeContent": s.full, "envContent": s.env, "files": s.files})
	if Str(dep, "name") != s.name {
		t.Fatalf("swarm_stack.deploy = %v", dep)
	}
	t.Cleanup("swarm_stack.delete", map[string]any{"name": s.name})
	if got := swsServiceNames(t, s.name); !slices.Equal(got, []string{s.name + "_api", s.name + "_web"}) {
		t.Fatalf("services after deploy = %v", got)
	}
	svcs := t.Must("swarm_stack.services", map[string]any{"name": s.name})
	webID = Str(swarmItem(t, svcs, "name", s.name+"_web"), "id")
	apiID := Str(swarmItem(t, svcs, "name", s.name+"_api"), "id")
	swarmWaitService(t, webID, 1)
	swarmWaitService(t, apiID, 1)
	swsWaitLog(t, s.name, s.greeting, s.conf)

	l := t.Must("swarm_stack.list", map[string]any{"search": s.name})
	row := swarmItem(t, l, "name", s.name)
	if len(Items(l)) != 1 || swarmNum(row, "services") != 2 || row["hasSource"] != true || Str(row, "clusterId") == "" {
		t.Fatalf("swarm_stack.list after deploy = %v", l)
	}
	tasks := Items(t.Must("swarm_stack.tasks", map[string]any{"name": s.name}))
	if len(tasks) < 2 {
		t.Fatalf("swarm_stack.tasks after deploy = %v", tasks)
	}
	for _, task := range tasks {
		sn, sid := Str(task, "serviceName"), Str(task, "serviceId")
		if (sn != s.name+"_web" || sid != webID) && (sn != s.name+"_api" || sid != apiID) {
			t.Fatalf("swarm_stack.tasks has a task of another service: %v", task)
		}
	}
	if v := t.Must("volume.list", map[string]any{"search": s.vol}); FindItem(Items(v), "name", s.vol) == nil {
		t.Fatalf("the stack's volume %s is missing: %v", s.vol, v)
	}
	// A deploy with resolveImage always asks the registry, and Docker sets
	// the image's platforms: without them the #5214 check below holds
	// vacuously.
	if platforms = swsPlatforms(t, webID); platforms == 0 {
		t.Fatalf("%s_web has no placement platforms after a deploy with resolveImage always", s.name)
	}
	return webID, platforms
}

// swsUpdates redeploys the stack without the api service: with prune false
// and resolveImage never (the service stays, the platforms go), with a
// refused resolveImage (no service changes, the saved source unchanged) and with
// prune true (the service goes).
func swsUpdates(t *T, s swsLife, webID string, platforms int) {
	t.Helper()
	both := []string{s.name + "_api", s.name + "_web"}
	t.MustConfirm("swarm_stack.deploy", map[string]any{"name": s.name, "composeContent": s.webOnly, "envContent": s.env, "files": s.files, "resolveImage": "Never"})
	if got := swsServiceNames(t, s.name); !slices.Equal(got, both) {
		t.Fatalf("a deploy with prune false removed a service: %v", got)
	}
	// Arcane keeps the pinned digest without asking the registry, and
	// since v3.3.0 (getarcaneapp/arcane #5214) keeps the platforms Docker
	// set at create too (v3.2.1 dropped them).
	if after := swsPlatforms(t, webID); after != platforms {
		t.Fatalf("a resolveImage never update left %d platforms, want the %d Docker set at create (#5214)", after, platforms)
	}

	envBogus := "GREETING=bogus-" + runID + "\n"
	msg := t.MustFail("swarm_stack.deploy", map[string]any{"name": s.name, "composeContent": s.webOnly, "envContent": envBogus, "files": s.files, "resolveImage": "bogus"}, true)
	if !strings.Contains(msg, "resolve image") {
		t.Fatalf("swarm_stack.deploy resolveImage bogus = %q", msg)
	}
	if got := swsServiceNames(t, s.name); !slices.Equal(got, both) {
		t.Fatalf("services after a refused deploy = %v", got)
	}
	// Since v3.4.2 (#5547) the mode is refused before the source is saved,
	// so the saved one is the last deploy's. v3.4.1 had saved envBogus.
	if src := t.Must("swarm_stack.source_get", map[string]any{"name": s.name}); Str(src, "envContent") != s.env || Str(src, "composeContent") != s.webOnly {
		t.Fatalf("a deploy refused for its resolveImage changed the saved source: %v", src)
	}

	swsFailedDeploy(t, s, both)

	t.MustConfirm("swarm_stack.deploy", map[string]any{"name": s.name, "composeContent": s.webOnly, "envContent": s.env, "files": s.files, "prune": true, "resolveImage": "changed"})
	if got := swsServiceNames(t, s.name); !slices.Equal(got, []string{s.name + "_web"}) {
		t.Fatalf("services after a deploy with prune = %v", got)
	}
	if l := t.Must("swarm_service.list", map[string]any{"search": s.name + "_api"}); len(Items(l)) != 0 {
		t.Fatalf("the pruned service is still listed: %v", l)
	}
}

// swsFailedDeploy deploys an invalid compose over the running stack: it is
// refused with 400 and, since Arcane v3.5.0 (#5685, stacks/service.go
// DeployStack), the source saved before the call is put back whole, .env and
// extra file included. The services stay.
func swsFailedDeploy(t *T, s swsLife, services []string) {
	t.Helper()
	before := t.Must("swarm_stack.source_get", map[string]any{"name": s.name})
	msg := t.MustFail("swarm_stack.deploy", map[string]any{
		"name": s.name, "composeContent": "services:\n  web:\n    image: [\n", "envContent": "GREETING=failed-" + runID + "\n",
		"overrideContent": "services: {}\n",
		"files":           []any{map[string]any{"relativePath": "other.conf", "content": base64.StdEncoding.EncodeToString([]byte("x"))}},
	}, true)
	if statusOf(msg) != 400 {
		t.Fatalf("swarm_stack.deploy of an invalid compose = %q, want 400", msg)
	}
	after := t.Must("swarm_stack.source_get", map[string]any{"name": s.name})
	if Str(after, "composeContent") != s.webOnly || Str(after, "envContent") != s.env || Str(after, "overrideContent") != "" ||
		!slices.Equal(swsFilePaths(after), []string{"app.conf"}) || coreJSON(after) != coreJSON(before) {
		t.Fatalf("a failed deploy changed the saved source: %s, was %s", coreJSON(after), coreJSON(before))
	}
	if got := swsServiceNames(t, s.name); !slices.Equal(got, services) {
		t.Fatalf("services after a failed deploy = %v, want %v", got, services)
	}
}

// TestSwarmStackV3_FailedNewDeploy deploys a new stack that fails, once for
// a compose that does not parse and once for a config file it does not send.
// Since Arcane v3.5.0 (#5685) neither leaves a saved source, so the stack is
// not listed and get, source_get and delete answer 404. The second one fails
// after Docker made the stack's network, which stays.
func TestSwarmStackV3_FailedNewDeploy(t *testing.T) {
	EachSurfaceWith(t, Options{Env: Swarm}, func(t *T) {
		parse, noFile := swsName(t, "parse"), swsName(t, "nofile")
		network := noFile + "_default"
		t.Cleanup("network.delete", map[string]any{"networkId": network})
		for name, compose := range map[string]string{
			parse: "services:\n  web:\n    image: [\n",
			noFile: "services:\n  web:\n    image: " + swarmStackImage + "\n    configs: [absent]\n" +
				"configs:\n  absent:\n    file: ./absent.conf\n",
		} {
			// A regression that keeps the source leaves it removable.
			t.Cleanup("swarm_stack.delete", map[string]any{"name": name})
			if msg := t.MustFail("swarm_stack.deploy", map[string]any{"name": name, "composeContent": compose}, true); statusOf(msg) != 400 {
				t.Fatalf("swarm_stack.deploy of %s = %q, want 400", name, msg)
			}
			if l := t.Must("swarm_stack.list", map[string]any{"search": name}); len(Items(l)) != 0 {
				t.Fatalf("the failed stack %s is listed: %v", name, l)
			}
			for _, id := range []string{"swarm_stack.get", "swarm_stack.source_get", "swarm_stack.delete"} {
				if msg := t.MustFail(id, map[string]any{"name": name}, id == "swarm_stack.delete"); statusOf(msg) != 404 {
					t.Fatalf("%s of the failed stack %s = %q, want 404", id, name, msg)
				}
			}
		}
		if n := t.Must("network.list", map[string]any{"search": network}); FindItem(Items(n), "name", network) == nil {
			t.Fatalf("the network of the failed stack is gone: %v", n)
		}
		t.MustConfirm("network.delete", map[string]any{"networkId": network})
	})
}

// swsNames lists the items' names in order, without the prefix pre.
func swsNames(items []map[string]any, pre string) []string {
	out := make([]string, 0, len(items))
	for _, it := range items {
		out = append(out, strings.TrimPrefix(Str(it, "name"), pre))
	}
	return out
}

// TestSwarmStackV3_SortKeys checks the sort keys Arcane v3.5.0 added whose
// order the other scenarios cannot tell from the default one: Arcane sorts
// an unknown key by the list's first key without an error. The data here
// makes both orders differ: stack zb is older than stack aa, the service zz
// is in no stack, and zb's one service has two tasks (a default sort, by
// service, leaves them in one same order for asc and desc).
func TestSwarmStackV3_SortKeys(t *testing.T) {
	EachSurfaceWith(t, Options{Env: Swarm}, func(t *T) {
		swarmPull(t, "mirror.gcr.io/library/busybox", "1.37")
		pre, node := swsName(t, ""), Str(swarmManager(t), "id")
		for _, s := range []struct {
			label    string
			replicas int
		}{{"zb", 2}, {"aa", 0}} {
			compose := fmt.Sprintf(`services:
  app:
    image: %s
    command: ["sh", "-c", "trap 'exit 0' TERM; while true; do sleep 1; done"]
    deploy:
      replicas: %d
      placement:
        constraints: ["node.id==%s"]
`, swarmStackImage, s.replicas, node)
			t.Cleanup("swarm_stack.delete", map[string]any{"name": pre + s.label})
			t.MustConfirm("swarm_stack.deploy", map[string]any{"name": pre + s.label, "composeContent": compose})
		}
		alone := Str(t.Must("swarm_service.create", map[string]any{"spec": map[string]any{
			"Name":         pre + "zz",
			"Labels":       map[string]any{"arcane-mcp-e2e": runID},
			"TaskTemplate": map[string]any{"ContainerSpec": map[string]any{"Image": swarmStackImage, "Command": []any{"sleep", "3600"}}},
			"Mode":         map[string]any{"Replicated": map[string]any{"Replicas": 0}},
		}}), "id")
		t.Cleanup("swarm_service.delete", map[string]any{"serviceId": alone})

		service := Str(swarmItem(t, t.Must("swarm_stack.services", map[string]any{"name": pre + "zb"}), "name", pre+"zb_app"), "id")
		swarmWaitService(t, service, 2)
		tasks := []string{"zb_app.1", "zb_app.2"}
		for _, c := range []struct {
			id, sort string
			args     map[string]any
			asc      []string
		}{
			{"swarm_stack.list", "createdAt", map[string]any{"search": pre}, []string{"zb", "aa"}},
			{"swarm_stack.list", "updatedAt", map[string]any{"search": pre}, []string{"zb", "aa"}},
			// Equal keys fall back to the name, and zz has no stackName.
			{"swarm_service.list", "stackName", map[string]any{"search": pre}, []string{"zz", "aa_app", "zb_app"}},
			{"swarm_stack.tasks", "name", map[string]any{"name": pre + "zb"}, tasks},
			{"swarm_service.tasks", "name", map[string]any{"serviceId": service}, tasks},
			{"swarm_node.tasks", "name", map[string]any{"nodeId": node, "search": pre}, tasks},
			{"swarm_task.list", "name", map[string]any{"search": pre}, tasks},
		} {
			desc := slices.Clone(c.asc)
			slices.Reverse(desc)
			for order, want := range map[string][]string{"asc": c.asc, "desc": desc} {
				args := map[string]any{"sort": c.sort, "order": order}
				maps.Copy(args, c.args)
				if got := swsNames(Items(t.Must(c.id, args)), pre); !slices.Equal(got, want) {
					t.Fatalf("%s sort=%s order=%s = %v, want %v", c.id, c.sort, order, got, want)
				}
			}
		}

		t.MustConfirm("swarm_service.delete", map[string]any{"serviceId": alone})
		for _, label := range []string{"zb", "aa"} {
			t.MustConfirm("swarm_stack.delete", map[string]any{"name": pre + label})
		}
	})
}

// swsDeleteSourceOnly brings the stack down again and deletes it with only
// its source left, then removes the volume delete keeps.
func swsDeleteSourceOnly(t *T, s swsLife) {
	t.Helper()
	down := t.MustConfirm("swarm_stack.down", map[string]any{"name": s.name})
	if !strings.Contains(coreRaw(down), "brought down") {
		t.Fatalf("swarm_stack.down (second time) = %v", down)
	}
	swarmStackDelete(t, s.name)
	t.MustFail("swarm_stack.services", map[string]any{"name": s.name}, false)
	t.MustFail("swarm_stack.tasks", map[string]any{"name": s.name}, false)
	if l := t.Must("swarm_stack.list", map[string]any{"search": s.name}); len(Items(l)) != 0 {
		t.Fatalf("deleted stack still listed: %v", l)
	}
	// Volumes stay: the scenario removes it itself, once Docker has
	// reaped the last task container, which holds it for a few seconds
	// after the delete returns (409 "volume is in use").
	if v := t.Must("volume.list", map[string]any{"search": s.vol}); FindItem(Items(v), "name", s.vol) == nil {
		t.Fatalf("swarm_stack.delete removed the volume %s: %v", s.vol, v)
	}
	t.Eventually(60*time.Second, "the stack's volume to be removable", func() bool {
		return !t.Call("volume.delete", map[string]any{"volumeName": s.vol, "force": true}, true).IsError
	})
}

// swsDown brings the running stack down and checks what is gone (services,
// tasks, configs, networks) and what stays (the listed source, the volume).
func swsDown(t *T, s swsLife) {
	t.Helper()
	name := s.name
	down := t.MustConfirm("swarm_stack.down", map[string]any{"name": name})
	if !strings.Contains(coreRaw(down), "brought down") {
		t.Fatalf("swarm_stack.down = %v", down)
	}
	if page := t.Must("swarm_stack.services", map[string]any{"name": name}); len(Items(page)) != 0 {
		t.Fatalf("swarm_stack.services after down = %v", page)
	}
	if page := t.Must("swarm_stack.tasks", map[string]any{"name": name}); len(Items(page)) != 0 {
		t.Fatalf("swarm_stack.tasks after down = %v", page)
	}
	if g := t.Must("swarm_stack.get", map[string]any{"name": name}); swarmNum(g, "services") != 0 || Str(g, "name") != name {
		t.Fatalf("swarm_stack.get after down = %v", g)
	}
	row := swarmItem(t, t.Must("swarm_stack.list", map[string]any{"search": name}), "name", name)
	if swarmNum(row, "services") != 0 || row["hasSource"] != true {
		t.Fatalf("swarm_stack.list row after down = %v", row)
	}
	if page := t.Must("swarm_service.list", map[string]any{"search": name}); len(Items(page)) != 0 {
		t.Fatalf("services left after down: %v", page)
	}
	if c := t.Must("swarm_config.list", map[string]any{"search": name}); strings.Contains(coreRaw(c), name+"_appconf_") {
		t.Fatalf("configs left after down: %v", c)
	}
	// Docker removes a swarm-scoped overlay network asynchronously: the
	// manager's local copy can stay listed (inUse true) for a few seconds
	// after down returned, while the last task containers detach.
	t.Eventually(30*time.Second, "the stack's network to be gone after down", func() bool {
		return !strings.Contains(coreRaw(t.Must("network.list", map[string]any{"search": name})), name+"_default")
	})
	if v := t.Must("volume.list", map[string]any{"search": name + "_data"}); FindItem(Items(v), "name", name+"_data") == nil {
		t.Fatalf("down removed the stack's volume: %v", v)
	}
	src := t.Must("swarm_stack.source_get", map[string]any{"name": name})
	if Str(src, "composeContent") != s.webOnly || Str(src, "envContent") != s.env || !slices.Equal(swsFilePaths(src), []string{"app.conf"}) {
		t.Fatalf("down changed the saved source: %v", src)
	}
}

// swsForceUpdateDown checks that swarm_stack.force_update (Arcane v3.3.0,
// ForceUpdateStack) refuses a stack with no running service.
func swsForceUpdateDown(t *T, s swsLife) {
	t.Helper()
	// Since Arcane v3.5.0 (#5628) the refusal is a 400 with its reason.
	msg := t.MustFail("swarm_stack.force_update", map[string]any{"name": s.name}, true)
	if statusOf(msg) != 400 || !strings.Contains(msg, "swarm stack "+s.name+" is not running") {
		t.Fatalf("swarm_stack.force_update of a stack that is down = %q", msg)
	}
}

// swsForceUpdate force-updates the running stack: refused without
// confirm, then every service's TaskTemplate.ForceUpdate goes up by one,
// its image keeps its tag, its task is replaced and the saved source stays.
func swsForceUpdate(t *T, s swsLife) {
	t.Helper()
	swsRefused(t, "swarm_stack.force_update", map[string]any{"name": s.name}, "replaced on the newest image its tag resolves to now")
	web := swarmItem(t, t.Must("swarm_stack.services", map[string]any{"name": s.name}), "name", s.name+"_web")
	id := Str(web, "id")
	_, before := svcGet(t, id)
	running := func() []string {
		var ids []string
		for _, task := range Items(t.Must("swarm_service.tasks", map[string]any{"serviceId": id, "limit": 100})) {
			if Str(task, "currentState") == "running" && Str(task, "desiredState") == "running" {
				ids = append(ids, Str(task, "id"))
			}
		}
		return ids
	}
	old := running()
	res := t.MustConfirm("swarm_stack.force_update", map[string]any{"name": s.name})
	if !strings.Contains(coreRaw(res), "force update started") {
		t.Fatalf("swarm_stack.force_update = %v", res)
	}
	_, after := svcGet(t, id)
	if got, was := swarmNum(after, "TaskTemplate.ForceUpdate"), swarmNum(before, "TaskTemplate.ForceUpdate"); got != was+1 {
		t.Fatalf("swarm_stack.force_update: TaskTemplate.ForceUpdate = %d, before %d", got, was)
	}
	if img := Str(after, "TaskTemplate.ContainerSpec.Image"); !strings.Contains(img, "busybox:1.37") {
		t.Fatalf("swarm_stack.force_update: image %q, want the busybox:1.37 tag", img)
	}
	t.Eventually(120*time.Second, "a new running task of "+s.name+"_web in place of "+strings.Join(old, ","), func() bool {
		now := running()
		return len(now) == 1 && !slices.Contains(old, now[0])
	})
	swsWaitLog(t, s.name, s.greeting, s.conf)
	if src := t.Must("swarm_stack.source_get", map[string]any{"name": s.name}); Str(src, "composeContent") != s.webOnly || Str(src, "envContent") != s.env {
		t.Fatalf("swarm_stack.force_update changed the saved source: %v", src)
	}
}

// swsUp checks the refusals of down and up, then brings the stack up again
// from its saved source.
func swsUp(t *T, s swsLife) {
	t.Helper()
	name := s.name
	// Down needs running services, and a saved source: since Arcane v3.5.0
	// (#5628) both refusals are a 400 with the reason.
	if msg := t.MustFail("swarm_stack.down", map[string]any{"name": name}, true); statusOf(msg) != 400 || !strings.Contains(msg, "swarm stack "+name+" is not running") {
		t.Fatalf("swarm_stack.down of a stack already down = %q", msg)
	}
	none := swsName(t, "none")
	if msg := t.MustFail("swarm_stack.down", map[string]any{"name": none}, true); statusOf(msg) != 400 || !strings.Contains(msg, "has no saved source to bring it back up") {
		t.Fatalf("swarm_stack.down of a stack with no source = %q", msg)
	}
	if msg := t.MustFail("swarm_stack.up", map[string]any{"name": none}, true); !strings.Contains(msg, ": 404") {
		t.Fatalf("swarm_stack.up of a stack with no source = %q", msg)
	}

	// ---- up deploys the saved source again ----
	up := t.MustConfirm("swarm_stack.up", map[string]any{"name": name})
	if !strings.Contains(coreRaw(up), "brought up") {
		t.Fatalf("swarm_stack.up = %v", up)
	}
	web := swarmItem(t, t.Must("swarm_stack.services", map[string]any{"name": name}), "name", name+"_web")
	swarmWaitService(t, Str(web, "id"), 1)
	swsWaitLog(t, name, s.greeting, s.conf)
	if row := swarmItem(t, t.Must("swarm_stack.list", map[string]any{"search": name}), "name", name); swarmNum(row, "services") != 1 || row["hasSource"] != true {
		t.Fatalf("swarm_stack.list row after up = %v", row)
	}
}

// TestSwarmStackV3_InvalidName deploys under a name the stack-name rule
// refuses and with a resolveImage mode Arcane does not know. Since Arcane
// v3.4.2 (#5547, stacks/service.go DeployStack) both are refused with 400
// before the source is saved, so nothing is left: no list row, and get and
// source_get answer 404. v3.4.1 saved the source first, so the refused
// name was listed with services 0 until swarm_stack.delete.
func TestSwarmStackV3_InvalidName(t *testing.T) {
	EachSurfaceWith(t, Options{Env: Swarm}, func(t *T) {
		compose := "services:\n  web:\n    image: " + swarmStackImage + "\n    command: [\"sleep\", \"3600\"]\n"
		bad, badMode := swsName(t, "Bad"), swsName(t, "mode")
		for _, c := range []struct {
			name, want string
			args       map[string]any
		}{
			{bad, "invalid stack name", map[string]any{"name": bad, "composeContent": compose}},
			{badMode, "invalid resolve image mode", map[string]any{"name": badMode, "composeContent": compose, "resolveImage": "sometimes"}},
		} {
			// A regression that saves the source again leaves it removable.
			t.Cleanup("swarm_stack.delete", map[string]any{"name": c.name})
			if msg := t.MustFail("swarm_stack.deploy", c.args, true); !strings.Contains(msg, ": 400") || !strings.Contains(msg, c.want) {
				t.Fatalf("swarm_stack.deploy of %s = %q, want 400 %q", c.name, msg, c.want)
			}
			if l := t.Must("swarm_stack.list", map[string]any{"search": c.name}); FindItem(Items(l), "name", c.name) != nil {
				t.Fatalf("the refused stack %s is listed: %v", c.name, l)
			}
			if msg := t.MustFail("swarm_stack.get", map[string]any{"name": c.name}, false); !strings.Contains(msg, "404") {
				t.Fatalf("swarm_stack.get of the refused stack %s = %q, want 404", c.name, msg)
			}
			if msg := t.MustFail("swarm_stack.source_get", map[string]any{"name": c.name}, false); !strings.Contains(msg, "404") {
				t.Fatalf("swarm_stack.source_get of the refused stack %s = %q, want 404", c.name, msg)
			}
		}
		t.MustFail("swarm_stack.render_config", map[string]any{"name": bad, "composeContent": compose}, false)
	})
}
