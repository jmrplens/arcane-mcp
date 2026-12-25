// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The system domain on Arcane v3.2.1. The reads run on every environment of
// manager a. The daemon-wide actions (system.prune_all,
// system.containers_lifecycle) and the disk usage they change run on a
// Docker daemon of the test's own (sysDaemon), never on the shared one.
// The self-upgrade and the upgrade jobs run only on the private upgrade
// manager (TestPlatform_PrivateManagerUpgrade, platform_upgrade_test.go).

// sysName names a resource of the system scenarios with the domain's
// prefix, unique to this run and surface.
func sysName(t *T, label string) string {
	return fmt.Sprintf("mcpe2e-system-%s-%s-%s", runID, t.Surface[:3], label)
}

// sysEnvID is the ID of an estate environment of manager a.
func sysEnvID(t *T, e Env) string {
	t.Helper()
	m, err := estate.Manager(e.Manager)
	if err != nil {
		t.Fatal(err)
	}
	id, err := m.EnvironmentID(e.Role)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// sysWant fails t unless msg holds every one of want (case ignored).
func sysWant(t *T, what, msg string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(strings.ToLower(msg), strings.ToLower(w)) {
			t.Fatalf("%s lacks %q: %s", what, w, msg)
		}
	}
}

// sysEvent is the payload of one event of an event stream action (each is
// {event, data}).
func sysEvent(e any) map[string]any {
	m, _ := e.(map[string]any)
	data, _ := m["data"].(map[string]any)
	return data
}

// sysDiskKeys are the four figures of system.disk_usage.
var sysDiskKeys = []string{"unusedImagesBytes", "buildCacheBytes", "unusedVolumesBytes", "stoppedContainersBytes"}

// sysDiskUsage reads system.disk_usage of envID and checks its shape: the
// four figures, each a number of bytes, none negative.
func sysDiskUsage(t *T, envID string) map[string]float64 {
	t.Helper()
	got := t.Must("system.disk_usage", map[string]any{"environmentId": envID})
	out := map[string]float64{}
	for _, k := range sysDiskKeys {
		s := Str(got, k)
		n, err := strconv.ParseFloat(s, 64)
		if err != nil || n < 0 {
			t.Fatalf("system.disk_usage on %s: %s = %q: %s", envID, k, s, coreJSON(got))
		}
		out[k] = n
	}
	return out
}

// TestSystemV3_Reads covers the read actions of the system domain on every
// surface: health and docker info on every environment of manager a (the
// Swarm daemon reports an active Swarm), host stats measured by the manager
// and by an agent, the docker run conversion and Arcane's parse refusal,
// the self-upgrade check of instances that run beside their daemon, no
// upgrade job on the estate's managers (404, the route stays on the
// manager), the progress stream of an instance that ran no upgrade (one
// replayed done event, at once), and the shape of the disk usage of the
// shared daemons (other agents change its figures).
func TestSystemV3_Reads(t *testing.T) {
	EachSurface(t, func(t *T) {
		for _, e := range []Env{Local, Agent, Edge, Swarm, Podman} {
			sysReadDaemon(t, e)
		}
		for _, e := range []Env{Local, Agent} {
			sysReadInstance(t, e)
		}
		sysReadConvert(t)
		// The shared daemons: only the shape, other scenarios change the
		// figures. The Swarm environment manages a daemon of its own.
		for _, e := range []Env{Local, Agent, Swarm} {
			sysDiskUsage(t, sysEnvID(t, e))
		}
	})
}

// sysReadDaemon checks the health and the docker info of environment e's
// daemon (an active Swarm only on the Swarm environment).
func sysReadDaemon(t *T, e Env) {
	t.Helper()
	id := sysEnvID(t, e)
	h := t.Must("system.health", map[string]any{"environmentId": id})
	if Str(h, "status") != "ok" || coreNum(h, "httpStatus") != 200 {
		t.Fatalf("system.health on %s = %s", e.Role, coreJSON(h))
	}
	info := t.Must("system.docker_info", map[string]any{"environmentId": id})
	if Str(info, "ServerVersion") == "" || Str(info, "apiVersion") == "" || Str(info, "os") != "linux" ||
		Str(info, "arch") == "" || coreNum(info, "NCPU") <= 0 || coreNum(info, "MemTotal") <= 0 {
		t.Fatalf("system.docker_info on %s = %s", e.Role, coreJSON(info))
	}
	if swarm := Str(info, "Swarm.LocalNodeState"); (e == Swarm) != (swarm == "active") {
		t.Fatalf("system.docker_info on %s: Swarm.LocalNodeState = %q", e.Role, swarm)
	}
}

// sysReadInstance checks what the Arcane instance serving environment e
// reports of itself: host stats, the self-upgrade check, no upgrade job and
// the progress stream of an instance that ran no upgrade.
func sysReadInstance(t *T, e Env) {
	t.Helper()
	id := sysEnvID(t, e)
	stats := t.Must("system.stats", map[string]any{"environmentId": id, "samples": 2, "intervalSeconds": 1, "seconds": 20})
	samples, _ := stats["samples"].([]any)
	if coreNum(stats, "count") != 2 || len(samples) != 2 {
		t.Fatalf("system.stats on %s with samples=2 = %s", e.Role, coreJSON(stats))
	}
	for _, s := range samples {
		m, _ := s.(map[string]any)
		if coreNum(m, "cpuCount") <= 0 || coreNum(m, "memoryTotal") <= 0 || coreNum(m, "memoryUsage") <= 0 || Str(m, "hostname") == "" {
			t.Fatalf("system.stats sample on %s = %s", e.Role, coreJSON(m))
		}
	}

	// An instance beside its daemon cannot upgrade itself: the check
	// answers, with the reason, and is no HTTP error. Arcane's label
	// fallback may find a private manager another scenario runs on
	// the daemon, so a positive answer is only checked for its shape.
	up := t.Must("system.upgrade_check", map[string]any{"environmentId": id})
	switch up["canUpgrade"] {
	case false:
		if up["error"] != true || !strings.HasPrefix(Str(up, "message"), "Failed to check for updates: ") {
			t.Fatalf("system.upgrade_check on %s = %s", e.Role, coreJSON(up))
		}
	case true:
		if up["error"] == true {
			t.Fatalf("system.upgrade_check on %s = %s", e.Role, coreJSON(up))
		}
	default:
		t.Fatalf("system.upgrade_check on %s has no canUpgrade: %s", e.Role, coreJSON(up))
	}

	// No upgrade job ever runs on the estate's managers, and the
	// route stays on the manager whatever the environment.
	sysWant(t, "system.upgrade_job_get on "+e.Role, t.MustFail("system.upgrade_job_get", map[string]any{"environmentId": id}, false),
		"404", "no upgrade job found")

	// No upgrade since the instance started: one replayed done event
	// with the running version, and the stream ends at once.
	start := time.Now()
	prog := t.Must("system.upgrade_progress", map[string]any{"environmentId": id, "seconds": 30})
	events, _ := prog["events"].([]any)
	if len(events) == 0 || time.Since(start) > 20*time.Second || Str(prog, "stopped") == "collection window elapsed" {
		t.Fatalf("system.upgrade_progress on %s did not end at once: %s", e.Role, coreJSON(prog))
	}
	last := sysEvent(events[len(events)-1])
	if Str(last, "type") != "done" || coreNum(last, "percent") != 100 || Str(last, "replay") != "true" || Str(last, "toVersion") != estate.ArcaneVersion {
		t.Fatalf("system.upgrade_progress on %s ends with %s, want a replayed done at %s", e.Role, coreJSON(last), estate.ArcaneVersion)
	}
}

// sysReadConvert converts a docker run command line and checks Arcane's
// refusal of command lines it cannot parse.
func sysReadConvert(t *T) {
	t.Helper()
	conv := t.Must("system.convert_docker_run", map[string]any{
		"dockerRunCommand": "docker run -d --name web -p 8080:80 -e GREETING=hi -v data:/data --restart unless-stopped nginx:1.27",
	})
	sysWant(t, "system.convert_docker_run dockerCompose", Str(conv, "dockerCompose"), "nginx:1.27", "8080:80", "GREETING=hi", "data:/data", "unless-stopped")
	if Str(conv, "serviceName") != "web" {
		t.Fatalf("system.convert_docker_run serviceName = %q: %s", Str(conv, "serviceName"), coreJSON(conv))
	}
	for _, bad := range []string{"docker ps", `docker run "nginx`, "ls -la"} {
		sysWant(t, "system.convert_docker_run of "+bad, t.MustFail("system.convert_docker_run", map[string]any{"dockerRunCommand": bad}, false),
			"400", "Failed to parse docker run command")
	}
}

// sysAlpine is the image of the private daemon's fixtures, from
// mirror.gcr.io (Docker's official images without Docker Hub's limit).
const (
	sysAlpineRepo = "mirror.gcr.io/library/alpine"
	sysAlpineTag  = "3.20"
	sysAlpine     = sysAlpineRepo + ":" + sysAlpineTag

	sysBusyboxRepo = "mirror.gcr.io/library/busybox"
	sysBusyboxTag  = "1.37"
	sysBusybox     = sysBusyboxRepo + ":" + sysBusyboxTag
)

// sysDaemon runs a Docker daemon of its own inside the estate's Swarm
// daemon, enrolls an agent for it (sysAgent) and returns the agent's
// environment ID, or "" when a pull was excused (pv3Pull). A prune or a
// stopall there touches nothing another scenario uses: the daemon holds
// only this test's containers, and its agent runs on the Swarm daemon's
// host network, outside it. Everything goes when t ends.
func sysDaemon(t *testing.T) string {
	t.Helper()
	h := newT(t, "dynamic", Options{Env: Swarm})
	image, ok := scenarioDind(t, h)
	if !ok {
		return ""
	}
	port := hostPorts.Take(1)
	created := h.Call("container.create", map[string]any{
		"name":       fmt.Sprintf("mcpe2e-system-%s-daemon", runID),
		"image":      image,
		"privileged": true,
		"env":        []any{"DOCKER_TLS_CERTDIR="},
		"cmd": []any{
			"--host=unix:///var/run/docker.sock", "--host=tcp://0.0.0.0:2375", "--tls=false",
			"--bip=10.237.0.1/24", "--default-address-pool", "base=10.238.0.0/16,size=24",
		},
		"ports":  map[string]any{"2375": strconv.Itoa(port)},
		"labels": map[string]any{"arcane-mcp-e2e": runID},
	}, false)
	id := Str(created.Data, "id")
	if created.IsError || id == "" {
		t.Fatalf("container.create (system daemon): %s", created.Text)
	}
	h.Cleanup("container.delete", map[string]any{"containerId": id, "force": true, "volumes": true})
	swarmWaitDind(h, id)
	return sysAgent(t, h, fmt.Sprintf("tcp://127.0.0.1:%d", port))
}

// sysAgent enrolls an agent environment for the daemon at dockerHost, its
// Arcane agent running on h's daemon's host network with ports of its own
// (two host-network agents collide on 3551 otherwise) and its data on
// tmpfs, and returns the environment ID once it is online.
func sysAgent(t *testing.T, h *T, dockerHost string) string {
	t.Helper()
	const repo = "ghcr.io/getarcaneapp/agent"
	if !pv3Pull(t, h, "", repo, estate.ArcaneVersion, true) {
		return ""
	}
	name := fmt.Sprintf("mcpe2e-system-%s-agent", runID)
	port := hostPorts.Take(2)
	env := h.Call("environment.create", map[string]any{"name": name}, false)
	envID := Str(env.Data, "id")
	if env.IsError || envID == "" {
		t.Fatalf("environment.create: %s", env.Text)
	}
	h.Cleanup("environment.delete", map[string]any{"environmentId": envID})
	snip := h.Call("environment.deployment_snippets", map[string]any{"environmentId": envID}, false)
	token := Str(snip.Data, "enrollmentToken")
	if snip.IsError || token == "" {
		t.Fatalf("environment.deployment_snippets: %s", snip.Text)
	}
	ctr := h.Call("container.create", map[string]any{
		"name":  name,
		"image": repo + ":" + estate.ArcaneVersion,
		"env": []any{
			"ARCANE_AGENT=true", "ARCANE_AGENT_TOKEN=" + token, "ARCANE_MANAGER_API_URL=http://arcane-a:3552",
			"ARCANE_ANALYTICS_ENABLED=false", "ARCANE_UPDATE_CHECK_ENABLED=false", "DOCKER_HOST=" + dockerHost,
			fmt.Sprintf("ARCANE_PORT=%d", port), fmt.Sprintf("ARCANE_ACTOR_PORT=%d", port+1),
		},
		"labels": map[string]any{"arcane-mcp-e2e": runID},
		"hostConfig": map[string]any{
			"networkMode": "host",
			"mounts": []any{
				map[string]any{"type": "tmpfs", "source": "", "target": "/app/data"},
				map[string]any{"type": "tmpfs", "source": "", "target": "/tmp"},
			},
		},
	}, false)
	ctrID := Str(ctr.Data, "id")
	if ctr.IsError || ctrID == "" {
		t.Fatalf("container.create (agent): %s", ctr.Text)
	}
	h.Cleanup("container.delete", map[string]any{"containerId": ctrID, "force": true, "volumes": true})
	deadline := time.Now().Add(90 * time.Second)
	for {
		got := h.Call("environment.get", map[string]any{"environmentId": envID}, false)
		if !got.IsError && Str(got.Data, "status") == "online" && Str(got.Data, "connected") == "true" {
			return envID
		}
		if time.Now().After(deadline) {
			logs := h.Call("container.logs", map[string]any{"containerId": ctrID, "tail": "30"}, false)
			t.Fatalf("the system agent did not come online: %s\nagent logs: %s", got.Text, logs.Text)
		}
		time.Sleep(time.Second)
	}
}

// sysRun creates a container on the private daemon envID (Arcane starts it
// at once) and returns its ID. The daemon goes with the test, so no
// cleanup is registered.
func sysRun(t *T, envID, name, cmd string, extra map[string]any) string {
	t.Helper()
	params := map[string]any{
		"environmentId": envID, "name": name, "image": sysAlpine,
		"cmd": []any{"sh", "-c", cmd}, "labels": map[string]any{"arcane-mcp-e2e": runID},
	}
	maps.Copy(params, extra)
	created := t.Must("container.create", params)
	id := Str(created, "id")
	if id == "" {
		t.Fatalf("container.create %s on the private daemon = %s", name, coreJSON(created))
	}
	return id
}

// sysState is the state of container id on envID, "" when it is gone.
func sysState(t *T, envID, id string) string {
	t.Helper()
	res := t.Call("container.get", map[string]any{"environmentId": envID, "containerId": id}, false)
	if res.IsError {
		if statusOf(res.Text) == 404 || strings.Contains(strings.ToLower(res.Text), "no such container") || strings.Contains(strings.ToLower(res.Text), "not found") {
			return ""
		}
		t.Fatalf("container.get %s: %s", id, res.Text)
	}
	if Str(res.Data, "state.running") == "true" {
		return "running"
	}
	return Str(res.Data, "state.status")
}

// sysWaitState waits until every container of ids is in state want.
func sysWaitState(t *T, envID, want string, ids ...string) {
	t.Helper()
	t.Eventually(90*time.Second, "containers "+want, func() bool {
		for _, id := range ids {
			if sysState(t, envID, id) != want {
				return false
			}
		}
		return true
	})
}

// sysHas fails t unless the list at key of res holds every one of ids.
func sysHas(t *T, what string, res map[string]any, key string, ids ...string) {
	t.Helper()
	list := coreRaw(res[key])
	for _, id := range ids {
		if !strings.Contains(list, id) {
			t.Fatalf("%s: %s lacks %s: %s", what, key, id[:12], coreJSON(res))
		}
	}
}

// sysPrivateFixture is what one surface creates on the private daemon.
type sysPrivateFixture struct {
	fat        string // exited, 8 MiB in its writable layer
	anonVolume string // anonymous, unused, 2 MiB
	named      string // named volume, unused, 4 MiB
	network    string // unused bridge network
	image      string // ID of the fixtures' image
}

// TestSystemV3_PrivateDaemon drives the daemon-wide actions on a Docker
// daemon of the test's own (sysDaemon) on every surface: the disk usage
// before and after a stopped container and unused volumes with data, all
// three bulk container actions with stopall's refusal without confirm, and
// system.prune_all with its refusals (no confirm, a mode Arcane does not
// know, olderThan without until), olderThan keeping what is younger, a
// full prune removing the stopped containers, the unused network, the
// anonymous volume and the unused image while the named volume stays, and
// volumes all removing it. image.prune then runs on the same daemon
// (sysPrivateImagePrune).
func TestSystemV3_PrivateDaemon(t *testing.T) {
	env := sysDaemon(t)
	if env == "" {
		return
	}
	EachSurface(t, func(t *T) {
		pulled := mustPull(t, map[string]any{"environmentId": env, "imageName": sysAlpineRepo, "tag": sysAlpineTag})
		if Str(pulled, "status") != "completed" {
			t.Fatalf("image.pull %s on the private daemon = %s", sysAlpine, coreJSON(pulled))
		}
		// By ID: image routes of remote environments refuse a reference
		// with a slash (README).
		image := pv3ImageID(t, env, sysAlpineRepo, sysAlpineTag)
		if image == "" {
			t.Fatalf("image.list on the private daemon misses %s after its pull", sysAlpine)
		}
		fx := sysPrivateDisk(t, env)
		fx.image = image
		s1, s2 := sysPrivateLifecycle(t, env)
		sysPrivatePrune(t, env, fx, s1, s2)
		sysPrivateImagePrune(t, env)
	})
}

// sysPrivateDisk creates the disk usage fixture and checks the figures
// grew by what it holds.
func sysPrivateDisk(t *T, env string) sysPrivateFixture {
	t.Helper()
	before := sysDiskUsage(t, env)
	fx := sysPrivateFixture{named: sysName(t, "named"), network: sysName(t, "net")}

	fx.fat = sysRun(t, env, sysName(t, "fat"), "dd if=/dev/zero of=/fat bs=1M count=8", nil)
	t.Must("volume.create", map[string]any{"environmentId": env, "name": fx.named})
	filler := sysRun(t, env, sysName(t, "fill-named"), "dd if=/dev/zero of=/v/data bs=1M count=4", map[string]any{
		"hostConfig": map[string]any{"binds": []any{fx.named + ":/v"}},
	})
	anon := sysRun(t, env, sysName(t, "fill-anon"), "dd if=/dev/zero of=/data/data bs=1M count=2", map[string]any{
		"hostConfig": map[string]any{"mounts": []any{map[string]any{"type": "volume", "source": "", "target": "/data"}}},
	})
	sysWaitState(t, env, "exited", fx.fat, filler, anon)
	got := t.Must("container.get", map[string]any{"environmentId": env, "containerId": anon})
	for _, m := range platformList(got, "mounts") {
		if Str(m, "destination") == "/data" {
			fx.anonVolume = Str(m, "name")
		}
	}
	if fx.anonVolume == "" {
		t.Fatalf("container.get shows no anonymous volume on /data: %s", coreJSON(got))
	}
	// Removed without their volumes: both volumes stay, unused.
	for _, id := range []string{filler, anon} {
		t.MustConfirm("container.delete", map[string]any{"environmentId": env, "containerId": id, "force": true})
	}
	created := t.Must("network.create", map[string]any{"environmentId": env, "name": fx.network, "options": map[string]any{"driver": "bridge"}})
	if Str(created, "id") == "" {
		t.Fatalf("network.create on the private daemon = %s", coreJSON(created))
	}

	after := sysDiskUsage(t, env)
	const mib = 1 << 20
	if after["stoppedContainersBytes"] < before["stoppedContainersBytes"]+8*mib {
		t.Fatalf("system.disk_usage stoppedContainersBytes %v -> %v after an exited container wrote 8 MiB", before["stoppedContainersBytes"], after["stoppedContainersBytes"])
	}
	if after["unusedVolumesBytes"] < before["unusedVolumesBytes"]+6*mib {
		t.Fatalf("system.disk_usage unusedVolumesBytes %v -> %v after two unused volumes got 6 MiB", before["unusedVolumesBytes"], after["unusedVolumesBytes"])
	}
	return fx
}

// sysPrivateLifecycle runs the three bulk container actions on two
// sleepers of the private daemon and returns them, stopped.
func sysPrivateLifecycle(t *T, env string) (s1, s2 string) {
	t.Helper()
	const sleeper = "trap 'exit 0' TERM; while true; do sleep 1; done"
	s1 = sysRun(t, env, sysName(t, "s1"), sleeper, nil)
	s2 = sysRun(t, env, sysName(t, "s2"), sleeper, nil)
	sysWaitState(t, env, "running", s1, s2)

	sysWant(t, "system.containers_lifecycle stopall without confirm",
		t.MustFail("system.containers_lifecycle", map[string]any{"environmentId": env, "action": "stopall"}, false),
		"destructive when", "except Arcane's own")

	stopped := t.MustConfirm("system.containers_lifecycle", map[string]any{"environmentId": env, "action": "stopall"})
	sysHas(t, "system.containers_lifecycle stopall", stopped, "stopped", s1, s2)
	if Str(stopped, "activityId") == "" || Str(stopped, "success") != "true" {
		t.Fatalf("system.containers_lifecycle stopall = %s", coreJSON(stopped))
	}
	sysWaitState(t, env, "exited", s1, s2)

	started := t.Must("system.containers_lifecycle", map[string]any{"environmentId": env, "action": "startstopped"})
	sysHas(t, "system.containers_lifecycle startstopped", started, "started", s1, s2)
	sysWaitState(t, env, "running", s1, s2)

	t.MustConfirm("system.containers_lifecycle", map[string]any{"environmentId": env, "action": "stopall"})
	sysWaitState(t, env, "exited", s1, s2)
	started = t.Must("system.containers_lifecycle", map[string]any{"environmentId": env, "action": "startall"})
	sysHas(t, "system.containers_lifecycle startall", started, "started", s1, s2)
	if Str(started, "activityId") == "" {
		t.Fatalf("system.containers_lifecycle startall = %s", coreJSON(started))
	}
	sysWaitState(t, env, "running", s1, s2)

	for _, id := range []string{s1, s2} {
		t.Must("container.lifecycle", map[string]any{"environmentId": env, "action": "stop", "containerId": id})
	}
	sysWaitState(t, env, "exited", s1, s2)
	return s1, s2
}

// sysPrune runs system.prune_all on the private daemon and waits for its
// activity to succeed.
func sysPrune(t *T, env string, opts map[string]any) {
	t.Helper()
	opts["environmentId"] = env
	res := t.MustConfirm("system.prune_all", opts)
	act := Str(res, "activityId")
	if act == "" {
		t.Fatalf("system.prune_all answered no activityId: %s", coreJSON(res))
	}
	done := pv3WaitActivity(t, env, act, 3*time.Minute)
	if Str(done, "activity.status") != "success" {
		t.Fatalf("system.prune_all activity %s = %s", act, coreJSON(done))
	}
}

// sysGone reports whether a get of what fails with not found.
func sysGone(t *T, id string, params map[string]any) bool {
	t.Helper()
	res := t.Call(id, params, false)
	return res.IsError && (statusOf(res.Text) == 404 || strings.Contains(strings.ToLower(res.Text), "not found") || strings.Contains(strings.ToLower(res.Text), "no such"))
}

// sysPrivatePrune prunes the private daemon: refusals first, then
// olderThan, a full prune and volumes all.
func sysPrivatePrune(t *T, env string, fx sysPrivateFixture, s1, s2 string) {
	t.Helper()
	sysWant(t, "system.prune_all without confirm",
		t.MustFail("system.prune_all", map[string]any{"environmentId": env, "containers": map[string]any{"mode": "stopped"}}, false),
		"is destructive", "pruned volumes lose their data")
	// Refused before Arcane is called (an Arcane older than v3.3.0 would
	// read an unknown volumes mode as all, v3.3.0 answers 422, #5261, and
	// Arcane fails olderThan without until only in its activity). Since the
	// v3.3.0 document declares the modes as enums, the input schema refuses
	// an unknown mode before the handler's own check.
	sysWant(t, "system.prune_all with volumes named",
		t.MustFail("system.prune_all", map[string]any{"environmentId": env, "volumes": map[string]any{"mode": "named"}}, true),
		"PruneVolumesOptions/properties/mode", "none anonymous all")
	sysWant(t, "system.prune_all with olderThan and no until",
		t.MustFail("system.prune_all", map[string]any{"environmentId": env, "containers": map[string]any{"mode": "olderThan"}}, true),
		"containers.mode olderThan needs until")

	// Every stopped container here is younger than an hour: all stay. The
	// bulk starts ran fat's dd again: let it end.
	sysWaitState(t, env, "exited", fx.fat)
	sysPrune(t, env, map[string]any{"containers": map[string]any{"mode": "olderThan", "until": "1h"}})
	for _, id := range []string{fx.fat, s1, s2} {
		if sysState(t, env, id) != "exited" {
			t.Fatalf("system.prune_all olderThan 1h removed container %s, created a minute ago", id[:12])
		}
	}

	sysPrune(t, env, map[string]any{
		"containers": map[string]any{"mode": "stopped"},
		"networks":   map[string]any{"mode": "unused"},
		"volumes":    map[string]any{"mode": "anonymous"},
		"images":     map[string]any{"mode": "all"},
		"buildCache": map[string]any{"mode": "unused"},
	})
	for _, id := range []string{fx.fat, s1, s2} {
		if st := sysState(t, env, id); st != "" {
			t.Fatalf("system.prune_all containers stopped left container %s (%s)", id[:12], st)
		}
	}
	if !sysGone(t, "network.get", map[string]any{"environmentId": env, "networkId": fx.network}) {
		t.Fatalf("system.prune_all networks unused left network %s", fx.network)
	}
	if !sysGone(t, "volume.get", map[string]any{"environmentId": env, "volumeName": fx.anonVolume}) {
		t.Fatalf("system.prune_all volumes anonymous left anonymous volume %s", fx.anonVolume)
	}
	if !sysGone(t, "image.get", map[string]any{"environmentId": env, "imageId": fx.image}) {
		t.Fatalf("system.prune_all images all left image %s, which no container uses", sysAlpine)
	}
	if got := t.Must("volume.get", map[string]any{"environmentId": env, "volumeName": fx.named}); Str(got, "name") != fx.named {
		t.Fatalf("system.prune_all volumes anonymous removed named volume %s: %s", fx.named, coreJSON(got))
	}
	left := sysDiskUsage(t, env)
	if left["stoppedContainersBytes"] != 0 || left["unusedImagesBytes"] != 0 || left["unusedVolumesBytes"] < 4<<20 {
		t.Fatalf("system.disk_usage after the prune = %v, want no stopped container or unused image and the named volume's 4 MiB", left)
	}

	sysPrune(t, env, map[string]any{"volumes": map[string]any{"mode": "all"}})
	if !sysGone(t, "volume.get", map[string]any{"environmentId": env, "volumeName": fx.named}) {
		t.Fatalf("system.prune_all volumes all left unused named volume %s", fx.named)
	}
	if left = sysDiskUsage(t, env); left["unusedVolumesBytes"] != 0 {
		t.Fatalf("system.disk_usage after volumes all = %v", left)
	}
}

// sysPrivateImagePrune runs image.prune with body.mode on the private
// daemon. An image a stopped container uses stays, whatever the mode. With
// olderThan the daemon's image store decides what until compares: this
// daemon keeps the classic store, which reads the build date, so alpine,
// built long ago and pulled a moment ago, goes, while an image committed a
// moment ago stays and so does its base, which Docker refuses to remove
// under it. With a second tag the base stays too, but loses both tags.
// Mode all then removes both images.
func sysPrivateImagePrune(t *T, env string) {
	t.Helper()
	for repo, tag := range map[string]string{sysAlpineRepo: sysAlpineTag, sysBusyboxRepo: sysBusyboxTag} {
		pulled := mustPull(t, map[string]any{"environmentId": env, "imageName": repo, "tag": tag})
		if Str(pulled, "status") != "completed" {
			t.Fatalf("image.pull %s:%s on the private daemon = %s", repo, tag, coreJSON(pulled))
		}
	}
	old, base := pv3ImageID(t, env, sysAlpineRepo, sysAlpineTag), pv3ImageID(t, env, sysBusyboxRepo, sysBusyboxTag)
	user := sysRun(t, env, sysName(t, "img-user"), "true", nil)
	source := sysRun(t, env, sysName(t, "img-source"), "echo young > /young", map[string]any{"image": sysBusybox})
	sysWaitState(t, env, "exited", user, source)
	young := Str(t.Must("container.commit", map[string]any{
		"environmentId": env, "containerId": source, "repository": sysName(t, "young"), "tag": "1", "noPause": true,
	}), "id")
	if old == "" || base == "" || young == "" {
		t.Fatalf("image.prune fixtures: alpine %q, busybox %q, committed %q", old, base, young)
	}
	t.MustConfirm("container.delete", map[string]any{"environmentId": env, "containerId": source, "force": true})
	gone := func(id string) bool {
		return sysGone(t, "image.get", map[string]any{"environmentId": env, "imageId": id})
	}
	prune := func(body map[string]any) map[string]any {
		return t.MustConfirm("image.prune", map[string]any{"environmentId": env, "body": body})
	}

	sysWant(t, "image.prune without confirm",
		t.MustFail("image.prune", map[string]any{"environmentId": env, "body": map[string]any{"mode": "all"}}, false),
		"is destructive", "tagged ones included")

	res := prune(map[string]any{"mode": "olderThan", "until": "24h"})
	if gone(old) || gone(base) || gone(young) {
		t.Fatalf("image.prune olderThan 24h = %s, removed an image that is in use, young or the base of another", coreJSON(res))
	}

	t.MustConfirm("container.delete", map[string]any{"environmentId": env, "containerId": user, "force": true})
	res = prune(map[string]any{"mode": "olderThan", "until": "24h"})
	if !gone(old) || !slices.Contains(globalStrings(res, "imagesDeleted"), old) || coreNum(res, "spaceReclaimed") <= 0 {
		t.Fatalf("image.prune olderThan 24h = %s, want the unused %s (%s) deleted", coreJSON(res), sysAlpine, old)
	}
	if gone(young) || pv3ImageID(t, env, sysBusyboxRepo, sysBusyboxTag) != base {
		t.Fatalf("image.prune olderThan 24h = %s, removed the image committed a moment ago or its base, or untagged the base", coreJSON(res))
	}

	second := sysName(t, "base")
	t.Must("image.tag", map[string]any{"environmentId": env, "name": base, "repository": second, "tag": "2"})
	baseTags := func() []string {
		return globalStrings(t.Must("image.get", map[string]any{"environmentId": env, "imageId": base}), "repoTags")
	}
	if tags := baseTags(); len(tags) != 2 || !slices.Contains(tags, second+":2") {
		t.Fatalf("image.get of the base after image.tag: repoTags %v, want two with %s:2", tags, second)
	}
	res = prune(map[string]any{"mode": "olderThan", "until": "24h"})
	if tags := baseTags(); len(tags) != 0 || gone(young) {
		t.Fatalf("image.prune olderThan 24h with a base of two tags = %s, want the base untagged (repoTags %v) and the image on it kept", coreJSON(res), tags)
	}

	res = prune(map[string]any{"mode": "all"})
	if !gone(young) || !gone(base) {
		t.Fatalf("image.prune all = %s, left %s or %s, which no container uses", coreJSON(res), young, base)
	}
}
