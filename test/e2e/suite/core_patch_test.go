// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"context"
	"fmt"
	"math/rand/v2"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/internal/surfacecall"
)

// image.patch needs a Docker daemon on the containerd image store: Arcane
// checks `docker info` for the containerd snapshotter, and Copacetic exports
// the patched image through BuildKit's docker exporter, which only that
// store has. The estate's daemons use overlay2 (TestCore_VulnerabilityScan
// asserts the refusal there), so this scenario starts a throwaway daemon
// that does, inside the estate's primary daemon, with an agent of its own
// enrolled on manager a, the way pv3JobsAgent runs a daemon with jobs.

const (
	// corePatchMirror is Google's mirror of Docker Hub's official images,
	// which has no anonymous pull limit: the image the patch node patches
	// comes from it (and its daemon's image, on an estate daemon without
	// the estate's own: scenarioDind), so that Docker Hub's limit, which
	// the shared estate often reaches, does not end the scenario.
	corePatchMirror = "mirror.gcr.io/library/"
	// corePatchCA is the daemon's trust store. The inner daemon and the agent
	// get the outer daemon's, which on a TLS-intercepting network is the
	// estate's extra CA bundle (docker-compose.ca.yml) and elsewhere the
	// dind image's own.
	corePatchCA = "/etc/ssl/certs/ca-certificates.crt"
)

// corePatchNetErr matches a failed patch run whose cause is a host
// outside the estate: Alpine's mirror (apk names it, or says "temporary
// error (try again later)"), Docker Hub, or a name lookup. Nothing the
// estate wires (BuildKit, the CA mount, Arcane's own timeout) matches.
var corePatchNetErr = regexp.MustCompile(`(?i)(dl-cdn\.alpinelinux\.org|registry-1\.docker\.io|mirror\.gcr\.io|auth\.docker\.io|toomanyrequests|temporary error \(try again later\)|no such host)`)

// corePatchDNS is the inner daemon's DNS servers: E2E_PATCH_DNS
// (comma-separated) or Docker's own IPv4 fallbacks.
func corePatchDNS() string {
	servers := []string{"8.8.8.8", "8.8.4.4"}
	if v := strings.TrimSpace(os.Getenv("E2E_PATCH_DNS")); v != "" {
		servers = strings.Split(v, ",")
	}
	quoted := make([]string, 0, len(servers))
	for _, sv := range servers {
		quoted = append(quoted, strconv.Quote(strings.TrimSpace(sv)))
	}
	return "[" + strings.Join(quoted, ",") + "]"
}

// corePatchNode starts the containerd-store daemon inside the estate's
// primary daemon, publishes its API on a port of that daemon, enrolls an
// agent for it (pv3Agent, the way pv3JobsAgent does) and returns the agent's
// environment ID on manager a, or "" when a pull was excused (pv3Pull).
// Everything is removed when t ends, the images too when the daemon did not
// have them.
func corePatchNode(t *testing.T) string {
	t.Helper()
	h := newT(t, "dynamic", Options{Env: Local})
	image, ok := scenarioDind(t, h)
	if !ok {
		return ""
	}
	// The containerd image store is a daemon.json feature; the inner
	// bridge and pools stay off the outer daemon's 172.16/12 networks.
	// The DNS servers are Docker's own IPv4 fallbacks: on a user network
	// the daemon's resolv.conf names only the embedded 127.0.0.11, so
	// BuildKit gives its RUN steps the fallbacks, IPv6 ones included, and
	// musl's resolver (Alpine's apk) then fails every lookup, "apk update"
	// with exit code 2 (measured). Naming them keeps BuildKit to IPv4.
	// E2E_PATCH_DNS overrides them where public DNS is blocked.
	daemonJSON := `{"dns":` + corePatchDNS() + `,"features":{"containerd-snapshotter":true}}`
	// Three ports of the estate's daemon, off Linux's ephemeral range and
	// pv3JobsAgent's: the daemon's API and the agent's two listeners. The
	// daemon listens on the port it is published under, so that the agent's
	// DOCKER_HOST, which Arcane hands to the Trivy containers it runs on this
	// daemon, also works in that daemon's own network (trivyNetwork=host).
	port := 36000 + 3*rand.IntN(500)
	created := h.Call("container.create", map[string]any{
		"name": fmt.Sprintf("mcpe2e-image-%s-patchd", runID), "image": image, "privileged": true,
		"env":        []any{"DOCKER_TLS_CERTDIR="},
		"entrypoint": []any{"sh", "-c", fmt.Sprintf(`mkdir -p /etc/docker && printf '%%s' '%s' > /etc/docker/daemon.json && exec dockerd-entrypoint.sh dockerd "$@"`, daemonJSON), "dind"},
		"cmd": []any{
			"--host=unix:///var/run/docker.sock", fmt.Sprintf("--host=tcp://0.0.0.0:%d", port), "--tls=false",
			"--bip=10.241.0.1/24", "--default-address-pool", "base=10.242.0.0/16,size=24",
		},
		"ports":      map[string]any{strconv.Itoa(port): strconv.Itoa(port)},
		"hostConfig": map[string]any{"binds": []any{corePatchCA + ":" + corePatchCA + ":ro"}},
		"labels":     map[string]any{"arcane-mcp-e2e": runID},
	}, false)
	id := Str(created.Data, "id")
	if created.IsError || id == "" {
		t.Fatalf("container.create (containerd dind): %s", created.Text)
	}
	h.Cleanup("container.delete", map[string]any{"containerId": id, "force": true, "volumes": true})
	deadline := time.Now().Add(90 * time.Second)
	for {
		res := h.Call("container.exec", map[string]any{"containerId": id, "command": "docker info --format '{{.DriverStatus}}'"}, false)
		if !res.IsError && Str(res.Data, "exitCode") == "0" && strings.Contains(Str(res.Data, "output"), "io.containerd.snapshotter.v1") {
			break
		}
		if time.Now().After(deadline) {
			logs := h.Call("container.logs", map[string]any{"containerId": id, "tail": "30"}, false)
			t.Fatalf("the containerd daemon did not start: %s\nlogs: %s", res.Text, logs.Text)
		}
		time.Sleep(time.Second)
	}
	envID := corePatchAgent(t, h, port)
	if envID == "" {
		return ""
	}
	if info := h.Must("system.docker_info", map[string]any{"environmentId": envID}); !strings.Contains(coreJSON(info), "io.containerd.snapshotter.v1") {
		t.Fatalf("the patch node's daemon is not on the containerd image store: %s", coreJSON(info))
	}
	return envID
}

// corePatchAgent enrolls an agent of its own for the daemon whose API is on
// port of the estate's daemon and returns its environment ID, or "" when
// pulling the agent's image was excused (pv3Pull). The agent shares that
// daemon's network namespace, to reach the daemon on 127.0.0.1 and manager
// a by its compose name, so it listens on port+1 (HTTP) and port+2 (the
// actor runtime's loopback UDP): with the defaults (3552, 3551) a second
// agent sharing the namespace (pv3Agent of another scenario) fails to start
// with "bind: address already in use". Its data and temporary directories
// are on tmpfs mounts, and it trusts the estate's CA bundle as the daemon
// does.
func corePatchAgent(t *testing.T, h *T, port int) string {
	t.Helper()
	const repo = "ghcr.io/getarcaneapp/agent"
	if !pv3Pull(t, h, "", repo, estate.ArcaneVersion, true) {
		return ""
	}
	name := fmt.Sprintf("mcpe2e-image-%s-patch", runID)
	env := h.Must("environment.create", map[string]any{"name": name})
	envID := Str(env, "id")
	h.Cleanup("environment.delete", map[string]any{"environmentId": envID})
	token := Str(h.Must("environment.deployment_snippets", map[string]any{"environmentId": envID}), "enrollmentToken")
	if envID == "" || token == "" {
		t.Fatalf("environment %q has no enrollment token", envID)
	}
	tmpfs := func(target string) map[string]any {
		return map[string]any{"type": "tmpfs", "source": "", "target": target}
	}
	ctrID := Str(h.Must("container.create", map[string]any{
		"name": name, "image": repo + ":" + estate.ArcaneVersion,
		"env": []any{
			"ARCANE_AGENT=true", "ARCANE_AGENT_TOKEN=" + token, "ARCANE_MANAGER_API_URL=http://arcane-a:3552",
			fmt.Sprintf("ARCANE_PORT=%d", port+1), fmt.Sprintf("ARCANE_ACTOR_PORT=%d", port+2),
			fmt.Sprintf("DOCKER_HOST=tcp://127.0.0.1:%d", port),
			"ARCANE_ANALYTICS_ENABLED=false", "ARCANE_UPDATE_CHECK_ENABLED=false",
		},
		"labels": map[string]any{"arcane-mcp-e2e": runID},
		"hostConfig": map[string]any{
			"networkMode": "host",
			"binds":       []any{corePatchCA + ":" + corePatchCA + ":ro"},
			"mounts":      []any{tmpfs("/app/data"), tmpfs("/tmp")},
		},
	}), "id")
	h.Cleanup("container.delete", map[string]any{"containerId": ctrID, "force": true, "volumes": true})
	var got *surfacecall.Result
	t.Cleanup(func() {
		if t.Failed() && got != nil {
			t.Logf("last environment.get of the patch node: %s", got.Text)
		}
	})
	h.Eventually(90*time.Second, "the patch node's agent to come online", func() bool {
		got = h.Call("environment.get", map[string]any{"environmentId": envID}, false)
		return !got.IsError && Str(got.Data, "status") == "online" && Str(got.Data, "connected") == "true"
	})
	return envID
}

// corePatchFind returns the image of environment envID tagged tag (a
// familiar name such as alpine:3.10-x, or docker.io/library/ before it), or
// nil.
func corePatchFind(t *T, envID, tag string) map[string]any {
	t.Helper()
	for _, it := range Items(t.Must("image.list", map[string]any{"environmentId": envID, "search": coreVulnRepo, "limit": 100})) {
		tags, _ := it["repoTags"].([]any)
		for _, x := range tags {
			if s, _ := x.(string); s == tag || strings.HasSuffix(s, "/"+tag) {
				return it
			}
		}
	}
	return nil
}

// corePatchRemove deletes the image tagged tag on envID if it is there, as
// a cleanup: errors are logged, never fatal.
func corePatchRemove(t *T, envID, tag string) {
	res, err := t.caller.Call(context.Background(), "image.list", map[string]any{"environmentId": envID, "search": coreVulnRepo, "limit": 100}, false)
	if err != nil || res.IsError {
		t.Logf("cleanup: listing images of %s: %v %v", envID, err, res)
		return
	}
	for _, it := range Items(res.Data) {
		tags, _ := it["repoTags"].([]any)
		for _, x := range tags {
			if s, _ := x.(string); s == tag || strings.HasSuffix(s, "/"+tag) {
				if r, dErr := t.caller.Call(context.Background(), "image.delete", map[string]any{"environmentId": envID, "imageId": Str(it, "id"), "force": true}, true); dErr != nil || r.IsError {
					t.Logf("cleanup: deleting %s: %v %v", tag, dErr, r)
				}
				return
			}
		}
	}
}

// TestCore_ImagePatch patches the OS packages of an old Alpine image on a
// containerd-store daemon, on every surface. The call must return the
// pending record (status patching, the patched reference built from the
// suffix, an activity) and the run must settle. Whether it completes
// depends on Alpine's package mirror and Docker Hub, which the suite does
// not control: a completed run must have produced the patched image; a
// failed one is accepted only with an error naming such a host, and never
// for the image store, which this daemon has. On CI it is retried once and
// then fails, so the canonical record counts only a completed patch.
func TestCore_ImagePatch(t *testing.T) {
	envID := corePatchNode(t)
	// A dynamic-surface caller on the parent test for the shared image, so
	// its calls are recorded under the surface they go through. The node
	// starts empty: alpine comes from Docker Hub once, and goes with it.
	st := newT(t, "dynamic", Options{Env: Local})
	if envID == "" || !pv3Pull(t, st, envID, corePatchMirror+coreVulnRepo, coreVulnTag, false) {
		return
	}
	imgID := Str(st.Must("image.get", map[string]any{"environmentId": envID, "imageId": corePatchMirror + coreVulnRef}), "id")
	if !strings.HasPrefix(imgID, "sha256:") {
		st.Fatalf("image.get %s on the patch node returned id %q", coreVulnRef, imgID)
	}
	EachSurface(t, func(t *T) {
		suffix := "mcpe2e-" + t.Surface[:3]
		tag := coreVulnRepo + ":" + coreVulnTag + "-" + suffix
		t.T.Cleanup(func() { corePatchRemove(t, envID, tag) })
		// Past the image store check: a scanId of another image.
		other := "sha256:" + strings.Repeat("0", 64)
		if msg := t.MustFail("image.patch", map[string]any{"environmentId": envID, "imageId": imgID, "scanId": other}, false); statusOf(msg) != 400 {
			t.Fatalf("image.patch with the scanId of another image = %q", msg)
		}
		corePatchRun(t, envID, imgID, suffix, tag)
		corePatchViews(t, envID)
	})
}

// corePatchRun patches imgID until a run completes or is excused. On CI,
// whose record is canonical, a run that could not reach the mirror is
// retried once and then fails: image.patch counts there only when a patch
// completed. Elsewhere it is excused, loudly.
func corePatchRun(t *T, envID, imgID, suffix, tag string) {
	t.Helper()
	onCI := os.Getenv("GITHUB_ACTIONS") == "true"
	for attempt := 1; ; attempt++ {
		msg, ok := corePatchOnce(t, envID, imgID, suffix, tag)
		switch {
		case ok:
			return
		case onCI && attempt < 2:
			t.Logf("patch attempt %d could not reach a mirror or registry, retrying: %s", attempt, msg)
		case onCI:
			t.Fatalf("image.patch could not complete on CI after %d attempts: %s", attempt, msg)
		default:
			fmt.Fprintf(os.Stderr, "e2e: %s: image.patch excused, the run could not reach a mirror or registry: %s\n", t.T.Name(), msg)
			return
		}
	}
}

// corePatchViews reads the node's patch runs in both orders (oldest first
// unless order=desc, Arcane v3.2.1) and by status, and its patch targets.
func corePatchViews(t *T, envID string) {
	t.Helper()
	asc := Items(t.Must("image.patches", map[string]any{"environmentId": envID, "limit": 100}))
	desc := Items(t.Must("image.patches", map[string]any{"environmentId": envID, "limit": 100, "order": "desc"}))
	if len(asc) == 0 || len(asc) != len(desc) {
		t.Fatalf("image.patches: %d runs, %d with order=desc", len(asc), len(desc))
	}
	for i := range asc {
		if Str(asc[i], "id") != Str(desc[len(desc)-1-i], "id") {
			t.Fatalf("image.patches order=desc is not the default order reversed: %s / %s", coreJSON(asc), coreJSON(desc))
		}
	}
	if len(asc) > 1 && Str(asc[0], "createdAt") > Str(asc[len(asc)-1], "createdAt") {
		t.Fatalf("image.patches does not list the oldest run first: %s", coreJSON(asc))
	}
	for _, st := range []string{"completed", "failed"} {
		for _, r := range Items(t.Must("image.patches", map[string]any{"environmentId": envID, "status": st, "limit": 100})) {
			if Str(r, "status") != st {
				t.Fatalf("image.patches status=%s lists %s", st, coreJSON(r))
			}
		}
	}
	// A target needs a stored scan report, and this scenario scans nothing
	// (TestUpdater_Node does): only the shape is checked, and that a patch
	// output is never a target.
	targets := t.Must("image.patch_targets", map[string]any{"environmentId": envID, "limit": 100})
	if _, ok := targets["pagination"]; !ok {
		t.Fatalf("image.patch_targets on the patch node = %s", coreJSON(targets))
	}
	for _, it := range Items(targets) {
		if strings.Contains(Str(it, "imageRef"), "-mcpe2e-") {
			t.Fatalf("image.patch_targets lists a patch output: %s", coreJSON(it))
		}
	}
}

// corePatchOnce patches imgID once and waits for the run. It returns true
// when the patch completed (the patched image checked and removed), or the
// error of a run that failed reaching a host outside the estate; any other
// outcome fails the test.
func corePatchOnce(t *T, envID, imgID, suffix, tag string) (string, bool) {
	t.Helper()
	rec := t.Must("image.patch", map[string]any{"environmentId": envID, "imageId": imgID, "suffix": suffix, "timeoutSeconds": 240})
	id := Str(rec, "id")
	if id == "" || Str(rec, "status") != "patching" || Str(rec, "mode") != "update-all" || Str(rec, "activityId") == "" ||
		!strings.HasSuffix(Str(rec, "patchedRef"), tag) || Str(rec, "originalImageId") != imgID {
		t.Fatalf("image.patch = %s", coreJSON(rec))
	}
	var run map[string]any
	t.Eventually(5*time.Minute, "the patch run to settle", func() bool {
		run = FindItem(Items(t.Must("image.patches", map[string]any{"environmentId": envID, "limit": 100})), "id", id)
		return run != nil && Str(run, "status") != "patching"
	})
	msg := Str(run, "error")
	switch Str(run, "status") {
	case "completed":
		got := corePatchFind(t, envID, tag)
		if got == nil || Str(got, "id") == imgID {
			t.Fatalf("patch %s completed but %s is %v (source %s)", id, tag, got, imgID)
		}
		t.MustConfirm("image.delete", map[string]any{"environmentId": envID, "imageId": Str(got, "id"), "force": true})
		if corePatchFind(t, envID, tag) != nil {
			t.Fatalf("image.delete left the patched image %s", tag)
		}
		return "", true
	case "failed":
		if strings.Contains(msg, "containerd image store") || !corePatchNetErr.MatchString(msg) {
			t.Fatalf("patch %s failed for a reason other than reaching a host outside the estate: %s", id, coreJSON(run))
		}
		return msg, false
	default:
		t.Fatalf("patch %s settled at an unknown status: %s", id, coreJSON(run))
	}
	return "", false
}
