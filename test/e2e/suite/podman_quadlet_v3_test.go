// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"
)

// Scenarios of the podman_quadlet domain on Arcane v3.2.1 (seven actions)
// against the estate's Podman leg (Podman 5.8 with systemd as PID 1, the
// agent beside it over gRPC). The leg is shared with the podman and
// podman_pod scenarios, so every quadlet, unit and container is named
// pqPrefix and every assertion is about this surface's own quadlets. No
// scenario installs a template quadlet (name@.container): on Podman 5.8 one
// makes list, get, update and lifecycle of every quadlet on the host answer
// 500, and it cannot be deleted through Arcane. Extra files are named to
// sort after their quadlet's file name (stem.env beside stem.container):
// Podman 5.8 refuses one that sorts before it yet installs the quadlet.

// pqPrefix is the name prefix of this run and surface's quadlets and
// containers (letters, digits and dashes only: Podman reads the name
// filter as a regular expression).
func pqPrefix(t *T) string {
	return fmt.Sprintf("mcpe2e-podman_quadlet-%s-%s", runID, t.Surface[:3])
}

// pqContainer is a .container quadlet that runs busybox under its own
// ContainerName, with extra unit lines after the [Container] section.
func pqContainer(stem, desc string, extra ...string) string {
	return "[Unit]\nDescription=" + desc + "\n[Container]\nImage=" + podmanBusybox +
		"\nContainerName=" + stem + "\nExec=sleep 3600\nLabel=arcane-mcp-e2e=" + runID + "\n" + strings.Join(extra, "")
}

// pqCreate installs a quadlet (asserted) and removes it at the end of the
// scenario. The scenario deletes its quadlets itself, so a cleanup that
// finds one gone is not logged as a failure.
func pqCreate(t *T, params map[string]any) map[string]any {
	t.Helper()
	got := t.Must("podman_quadlet.create", params)
	name, _ := params["name"].(string)
	pqDeleteLater(t, name)
	return got
}

// pqDeleteLater registers the cleanup delete of a quadlet, quiet when the
// scenario already removed it.
func pqDeleteLater(t *T, name string) {
	t.Helper()
	t.T.Cleanup(func() {
		res, err := t.caller.Call(context.Background(), "podman_quadlet.delete", map[string]any{"name": name}, true)
		switch {
		case err != nil:
			t.Logf("cleanup podman_quadlet.delete(%s): %v", name, err)
		case !res.IsError:
			ledger.cleanup(t, "podman_quadlet.delete", t.Surface)
		case !strings.Contains(res.Text, "not found") && !strings.Contains(res.Text, "no such quadlet"):
			t.Logf("cleanup podman_quadlet.delete(%s) failed: %s", name, res.Text)
		}
	})
}

// pqWantFail runs an action that must fail and checks its error text has
// every fragment.
func pqWantFail(t *T, id string, params map[string]any, confirm bool, fragments ...string) string {
	t.Helper()
	msg := t.MustFail(id, params, confirm)
	for _, f := range fragments {
		if !strings.Contains(msg, f) {
			t.Fatalf("%s(%v): error %q lacks %q", id, params, msg, f)
		}
	}
	return msg
}

// pqNames runs podman_quadlet.list (asserted) with params plus a search on
// this surface's prefix and returns the sorted names it kept.
func pqNames(t *T, params map[string]any) []string {
	t.Helper()
	p := map[string]any{"search": pqPrefix(t), "limit": 50}
	maps.Copy(p, params)
	var names []string
	for _, it := range Items(t.Must("podman_quadlet.list", p)) {
		names = append(names, Str(it, "name"))
	}
	slices.Sort(names)
	return names
}

// pqWantNames checks a filtered list keeps exactly want.
func pqWantNames(t *T, what string, params map[string]any, want ...string) {
	t.Helper()
	slices.Sort(want)
	if got := pqNames(t, params); !slices.Equal(got, want) {
		t.Fatalf("podman_quadlet.list %s (%v) = %v, want %v", what, params, got, want)
	}
}

// pqRunning returns the ID of the one container a running quadlet's unit
// runs, from podman_quadlet.get (asserted).
func pqRunning(t *T, name string) string {
	t.Helper()
	got := t.Must("podman_quadlet.get", map[string]any{"name": name})
	cs := platformList(got, "containers")
	if Str(got, "unitStatus.activeState") != "active" || len(cs) != 1 || Str(cs[0], "id") == "" {
		t.Fatalf("podman_quadlet.get of a running quadlet = %.1500v", got)
	}
	return Str(cs[0], "id")
}

// pqStopped checks podman_quadlet.get of a stopped .container quadlet: the
// unit is not active and its --rm container is gone.
func pqStopped(t *T, name string) {
	t.Helper()
	got := t.Must("podman_quadlet.get", map[string]any{"name": name})
	if Str(got, "unitStatus.activeState") == "active" || len(platformList(got, "containers")) != 0 {
		t.Fatalf("podman_quadlet.get of a stopped quadlet = %.1500v", got)
	}
}

// pqEnvHas checks the container's inspect data holds an environment entry.
func pqEnvHas(t *T, cid, entry string) {
	t.Helper()
	if c := t.Must("container.get", map[string]any{"containerId": cid}); !strings.Contains(coreRaw(c), entry) {
		t.Fatalf("container.get of the quadlet's container lacks %s: %.2000v", entry, c)
	}
}

// pqRemoved checks podman_quadlet.delete removed name.
func pqRemoved(t *T, name string) map[string]any {
	t.Helper()
	del := t.MustConfirm("podman_quadlet.delete", map[string]any{"name": name})
	if removed, _ := del["removed"].([]any); !slices.Contains(removed, any(name)) {
		t.Fatalf("podman_quadlet.delete(%s) = %v", name, del)
	}
	return del
}

// pqLeftovers is the names of this surface's containers on the Podman
// environment.
func pqLeftovers(t *T) []string {
	t.Helper()
	var names []string
	for _, c := range Items(t.Must("container.list", map[string]any{"search": pqPrefix(t), "limit": 50})) {
		names = append(names, coreRaw(c["names"]))
	}
	return names
}

// pqFixture names one surface's quadlets: A runs with an extra file (an
// environment file), B is plain, X is a file systemd cannot load (no
// Image=), and none is a name that is not installed.
type pqFixture struct {
	pfx, stemA, qa, qb, qx, none string
	envName, envPath, unitA      string
	// longA is A's first text, longer than the update sends.
	longA string
}

// pqDescA is quadlet A's [Unit] Description.
const pqDescA = "arcane-mcp e2e quadlet A"

func newPQFixture(t *T) *pqFixture {
	pfx := pqPrefix(t)
	f := &pqFixture{pfx: pfx, stemA: pfx + "-a", qb: pfx + "-b.container", qx: pfx + "-x.container", none: pfx + "-none.container"}
	f.qa, f.unitA, f.envName = f.stemA+".container", f.stemA+".service", f.stemA+".env"
	f.envPath = "/etc/containers/systemd/" + f.envName
	f.longA = pqContainer(f.stemA, pqDescA,
		"EnvironmentFile="+f.envPath+"\n# a long comment line that the shorter update below leaves out of the file\n")
	return f
}

// TestPodmanQuadletV3 drives every podman_quadlet action on the Podman leg:
// create (with an extra file, its five refusals, and an extra file sorting
// before the quadlet, refused while the quadlet installs), list with the name
// and status filters (repeated query values), get of a running and of an
// unparseable quadlet, file_get, update (the padding of a shorter content,
// the confirmation and its note with extraFiles, a running unit keeping its
// definition until restart), lifecycle (start unconfirmed, stop and restart
// confirmed by argument, and container.lifecycle of the quadlet's container
// going through its unit while container.redeploy refuses it) and delete (a
// running quadlet and its container gone, a stopped one, one systemd never
// loaded).
func TestPodmanQuadletV3(t *testing.T) {
	EachSurfaceWith(t, Options{Env: Podman}, func(t *T) {
		st := t.Must("podman.status", nil)
		if st["detected"] != true || st["quadletsSupported"] != true || st["systemdAvailable"] != true {
			t.Fatalf("the estate's Podman leg cannot run quadlets: podman.status = %v", st)
		}
		f := newPQFixture(t)
		pqCreatePhase(t, f)
		pqListPhase(t, f)
		cid := pqStartGetPhase(t, f)
		pqUpdatePhase(t, f, cid)
		pqContainerPhase(t, f)
		pqDeletePhase(t, f)
	})
}

// pqCreatePhase installs the three quadlets and checks create's refusals.
func pqCreatePhase(t *T, f *pqFixture) {
	// The quadlet and its extra file are installed beside each other,
	// nothing refused. installedQuadlets is keyed by the temporary path
	// Podman unpacked each uploaded file to, and gives the path it was
	// installed at.
	inst := pqCreate(t, map[string]any{
		"name": f.qa, "content": f.longA,
		"extraFiles": []any{map[string]any{"name": f.envName, "content": "GREETING=hello\n"}},
	})
	installed, _ := inst["installedQuadlets"].(map[string]any)
	var dests []string
	for src, dst := range installed {
		if !strings.HasSuffix(src, "/"+f.qa) && !strings.HasSuffix(src, "/"+f.envName) {
			t.Fatalf("podman_quadlet.create: installedQuadlets key %q is not an uploaded file", src)
		}
		dests = append(dests, fmt.Sprint(dst))
	}
	slices.Sort(dests)
	if errs, _ := inst["quadletErrors"].(map[string]any); len(errs) != 0 ||
		!slices.Equal(dests, []string{"/etc/containers/systemd/" + f.qa, f.envPath}) {
		t.Fatalf("podman_quadlet.create with an extra file = %v", inst)
	}
	pqCreate(t, map[string]any{"name": f.qb, "content": pqContainer(f.pfx+"-b", "arcane-mcp e2e quadlet B")})
	// A file systemd cannot load (no Image=) installs, and lists as Not
	// loaded.
	pqCreate(t, map[string]any{"name": f.qx, "content": "[Container]\nContainerName=" + f.pfx + "-x\nExec=sleep 3600\n"})

	r, rc := f.pfx+"-r.container", pqContainer(f.pfx+"-r", "r")
	pqWantFail(t, "podman_quadlet.create", map[string]any{"name": f.pfx + "-b.service", "content": "[Service]\nExecStart=/bin/true\n"}, false, "unsupported quadlet file")
	pqWantFail(t, "podman_quadlet.create", map[string]any{
		"name": r, "content": rc,
		"extraFiles": []any{map[string]any{"name": "../" + f.pfx + "-r.env", "content": "A=1\n"}},
	}, false, "path separators")
	pqWantFail(t, "podman_quadlet.create", map[string]any{
		"name": r, "content": rc,
		"extraFiles": []any{map[string]any{"name": r, "content": "A=1\n"}},
	}, false, "duplicate file name")
	pqWantFail(t, "podman_quadlet.create", map[string]any{"name": r, "content": rc, "app": f.pfx + "-app"}, false, "Podman 6.1")
	// An extra file whose name sorts before the quadlet's (Podman 5.8
	// handles the files in name order) is refused with 400, yet the
	// quadlet file is installed without it: a retry answers already
	// exists, and delete removes the quadlet.
	pqDeleteLater(t, r)
	pqWantFail(t, "podman_quadlet.create", map[string]any{
		"name": r, "content": rc,
		"extraFiles": []any{map[string]any{"name": f.pfx + "-0.env", "content": "A=1\n"}},
	}, false, "400", "not a supported Quadlet file type")
	pqWantFail(t, "podman_quadlet.create", map[string]any{"name": r, "content": rc}, false, "already exists")
	pqWantNames(t, "after an extra file sorting first", map[string]any{"name": []any{"-r\\.container$"}}, r)
	pqRemoved(t, r)
	pqWantFail(t, "podman_quadlet.create", map[string]any{"name": f.qa, "content": f.longA}, false, "already exists")
	pqWantNames(t, "after the refused creates", nil, f.qa, f.qb, f.qx)
}

// pqListPhase checks the list items (nothing started yet), the name filter
// and file_get.
func pqListPhase(t *T, f *pqFixture) {
	items := Items(t.Must("podman_quadlet.list", map[string]any{"search": f.pfx, "limit": 50}))
	ia, ix := FindItem(items, "name", f.qa), FindItem(items, "name", f.qx)
	if ia == nil || Str(ia, "unitName") != f.unitA || Str(ia, "path") != "/etc/containers/systemd/"+f.qa ||
		Str(ia, "type") != "container" || ia["template"] != false || Str(ia, "status") != "inactive/dead" {
		t.Fatalf("podman_quadlet.list item of %s = %v", f.qa, ia)
	}
	if ix == nil || Str(ix, "status") != "Not loaded" {
		t.Fatalf("podman_quadlet.list item of the unloadable %s = %v", f.qx, ix)
	}
	// name: repeated values, each an unanchored regular expression matched
	// by Podman, any of which keeps a quadlet.
	pqWantNames(t, "by two names", map[string]any{"name": []any{f.qa, f.qb}}, f.qa, f.qb)
	pqWantNames(t, "by one name", map[string]any{"name": []any{f.qb}}, f.qb)
	pqWantNames(t, "by an unanchored pattern", map[string]any{"name": []any{f.pfx + "-"}}, f.qa, f.qb, f.qx)
	pqWantNames(t, "by an anchored pattern", map[string]any{"name": []any{"-x\\.container$"}}, f.qx)
	pqWantNames(t, "by one value with a comma", map[string]any{"name": []any{f.qa + "," + f.qb}})

	// file_get: the text create sent, quadlet files only.
	if got := t.Must("podman_quadlet.file_get", map[string]any{"name": f.qa}); Str(got, "name") != f.qa || Str(got, "content") != f.longA {
		t.Fatalf("podman_quadlet.file_get = %v", got)
	}
	pqWantFail(t, "podman_quadlet.file_get", map[string]any{"name": f.envName}, false, "not a supported quadlet file type")
	pqWantFail(t, "podman_quadlet.file_get", map[string]any{"name": f.none}, false, "404", "no such quadlet")
}

// pqStartGetPhase starts A, checks the status filter and get, and returns
// the ID of A's container.
func pqStartGetPhase(t *T, f *pqFixture) string {
	// lifecycle start needs no confirm and returns the unit's state.
	us := t.Must("podman_quadlet.lifecycle", map[string]any{"name": f.qa, "action": "start"})
	if Str(us, "name") != f.unitA || Str(us, "loadState") != "loaded" || Str(us, "activeState") != "active" ||
		Str(us, "subState") != "running" || Str(us, "description") != pqDescA {
		t.Fatalf("podman_quadlet.lifecycle start = %v", us)
	}
	pqWantFail(t, "podman_quadlet.lifecycle", map[string]any{"name": f.qx, "action": "start"}, false, "has no systemd unit", "even after a systemd daemon-reload")
	pqWantFail(t, "podman_quadlet.lifecycle", map[string]any{"name": f.none, "action": "start"}, false, "not found")
	// A .kube quadlet's start plays its manifest with kube play --replace,
	// so it asks first: refused before it reaches Arcane, and confirmed it
	// reaches Arcane, which does not find the name.
	kube := f.pfx + "-none.kube"
	pqWantFail(t, "podman_quadlet.lifecycle", map[string]any{"name": kube, "action": "start"}, false,
		"is destructive when name ends in .kube, as in this call", "plays its manifest with podman kube play --replace")
	pqWantFail(t, "podman_quadlet.lifecycle", map[string]any{"name": kube, "action": "start"}, true, "not found")

	// status: whole strings, case ignored, matched by Arcane.
	pqWantNames(t, "by two statuses", map[string]any{"status": []any{"active/running", "inactive/dead"}}, f.qa, f.qb)
	pqWantNames(t, "by one status", map[string]any{"status": []any{"active/running"}}, f.qa)
	pqWantNames(t, "by an upper-case status", map[string]any{"status": []any{"ACTIVE/RUNNING"}}, f.qa)
	pqWantNames(t, "by part of a status", map[string]any{"status": []any{"active"}})
	pqWantNames(t, "by Not loaded", map[string]any{"status": []any{"Not loaded"}}, f.qx)

	// get: the unit and the container it runs, labeled with the unit.
	got := t.Must("podman_quadlet.get", map[string]any{"name": f.qa})
	cs := platformList(got, "containers")
	if Str(got, "unitStatus.name") != f.unitA || Str(got, "unitStatus.loadState") != "loaded" ||
		Str(got, "unitStatus.activeState") != "active" || Str(got, "unitStatus.subState") != "running" ||
		Str(got, "unitStatus.description") != pqDescA || len(cs) != 1 ||
		Str(cs[0], "labels.PODMAN_SYSTEMD_UNIT") != f.unitA || !strings.Contains(coreRaw(cs[0]["names"]), f.stemA) {
		t.Fatalf("podman_quadlet.get of a running quadlet = %.2000v", got)
	}
	cid := Str(cs[0], "id")
	// The extra file reached the container through EnvironmentFile=.
	pqEnvHas(t, cid, "GREETING=hello")
	gx := t.Must("podman_quadlet.get", map[string]any{"name": f.qx})
	if Str(gx, "status") != "Not loaded" || gx["unitStatus"] != nil || len(platformList(gx, "containers")) != 0 {
		t.Fatalf("podman_quadlet.get of an unloadable quadlet = %.1500v", gx)
	}
	pqWantFail(t, "podman_quadlet.get", map[string]any{"name": f.unitA}, false, "not found")
	pqWantFail(t, "podman_quadlet.get", map[string]any{"name": f.none}, false, "not found")
	return cid
}

// pqUpdatePhase updates the running A: the confirmation and its note, the
// padding of a shorter content, the old container kept until a restart,
// then a longer content and extra file stored as sent.
func pqUpdatePhase(t *T, f *pqFixture, cid string) {
	shortA := pqContainer(f.stemA, pqDescA, "EnvironmentFile="+f.envPath+"\nEnvironment=REV=2\n")
	if len(shortA) >= len(f.longA) {
		t.Fatalf("the update fixture is not shorter: %d >= %d", len(shortA), len(f.longA))
	}
	extra := []any{map[string]any{"name": f.envName, "content": "GREETING=hello-again\n"}}
	msg := pqWantFail(t, "podman_quadlet.update", map[string]any{"name": f.qa, "content": shortA}, false, "confirm")
	if strings.Contains(msg, "without truncating it") {
		t.Fatalf("podman_quadlet.update without extraFiles carries the extraFiles note: %q", msg)
	}
	pqWantFail(t, "podman_quadlet.update", map[string]any{"name": f.qa, "content": shortA, "extraFiles": extra}, false, "confirm", "without truncating it")
	if got := t.Must("podman_quadlet.file_get", map[string]any{"name": f.qa}); Str(got, "content") != f.longA {
		t.Fatalf("a refused update changed the file: %v", got)
	}
	// A shorter content is padded with newlines to the old length, so
	// nothing of the old file's tail is left.
	up := t.MustConfirm("podman_quadlet.update", map[string]any{"name": f.qa, "content": shortA})
	if errs, _ := up["quadletErrors"].(map[string]any); len(errs) != 0 {
		t.Fatalf("podman_quadlet.update = %v", up)
	}
	file := Str(t.Must("podman_quadlet.file_get", map[string]any{"name": f.qa}), "content")
	if len(file) != len(f.longA) || strings.TrimRight(file, "\n") != strings.TrimRight(shortA, "\n") {
		t.Fatalf("podman_quadlet.file_get after a shorter update = %q", file)
	}
	// The running unit keeps its container until it is restarted.
	if now := pqRunning(t, f.qa); now != cid {
		t.Fatalf("an update replaced the running container: %s -> %s", cid, now)
	}
	pqWantFail(t, "podman_quadlet.lifecycle", map[string]any{"name": f.qa, "action": "restart"}, false,
		"destructive when action is stop or restart", "removes its container with its anonymous volumes")
	if now := pqRunning(t, f.qa); now != cid {
		t.Fatal("a refused restart replaced the quadlet's container")
	}
	us := t.MustConfirm("podman_quadlet.lifecycle", map[string]any{"name": f.qa, "action": "restart"})
	if Str(us, "activeState") != "active" || Str(us, "subState") != "running" {
		t.Fatalf("podman_quadlet.lifecycle restart = %v", us)
	}
	cid2 := pqRunning(t, f.qa)
	if cid2 == cid {
		t.Fatal("podman_quadlet.lifecycle restart kept the old container")
	}
	pqEnvHas(t, cid2, "REV=2")
	// A longer content and a longer extra file are stored as sent.
	longer := shortA + "# " + strings.Repeat("x", len(f.longA)) + "\n"
	t.MustConfirm("podman_quadlet.update", map[string]any{"name": f.qa, "content": longer, "extraFiles": extra})
	if got := Str(t.Must("podman_quadlet.file_get", map[string]any{"name": f.qa}), "content"); got != longer {
		t.Fatalf("podman_quadlet.file_get after a longer update = %q", got)
	}
	t.MustConfirm("podman_quadlet.lifecycle", map[string]any{"name": f.qa, "action": "restart"})
	pqEnvHas(t, pqRunning(t, f.qa), "GREETING=hello-again")
	pqWantFail(t, "podman_quadlet.update", map[string]any{"name": f.none, "content": shortA}, true, "404", "no such quadlet")
}

// pqContainerPhase drives A's container through the container domain, then
// stops A through its unit.
func pqContainerPhase(t *T, f *pqFixture) {
	// container.lifecycle of a quadlet's container goes through its unit
	// (a restart brings a new container), container.redeploy is refused
	// (manage it through the unit), and container.lifecycle stop removes
	// it as the unit's stop does.
	cid := pqRunning(t, f.qa)
	t.Must("container.lifecycle", map[string]any{"action": "restart", "containerId": cid})
	t.Eventually(60*time.Second, "the quadlet's container to be replaced after container.lifecycle restart", func() bool {
		g := t.Must("podman_quadlet.get", map[string]any{"name": f.qa})
		cs := platformList(g, "containers")
		return Str(g, "unitStatus.activeState") == "active" && len(cs) == 1 && Str(cs[0], "id") != cid
	})
	pqWantFail(t, "container.redeploy", map[string]any{"containerId": pqRunning(t, f.qa)}, true, "409")
	t.Must("container.lifecycle", map[string]any{"action": "stop", "containerId": pqRunning(t, f.qa)})
	pqStopped(t, f.qa)
	t.Must("podman_quadlet.lifecycle", map[string]any{"name": f.qa, "action": "start"})
	pqRunning(t, f.qa)

	// lifecycle stop: confirmed, and the --rm container goes with it.
	pqWantFail(t, "podman_quadlet.lifecycle", map[string]any{"name": f.qa, "action": "stop"}, false,
		"destructive when action is stop or restart", "removes its container with its anonymous volumes")
	if us := t.MustConfirm("podman_quadlet.lifecycle", map[string]any{"name": f.qa, "action": "stop"}); Str(us, "activeState") == "active" {
		t.Fatalf("podman_quadlet.lifecycle stop = %v", us)
	}
	pqStopped(t, f.qa)
}

// pqDeletePhase removes the three quadlets: B running (its container goes
// too), A stopped, X never loaded.
func pqDeletePhase(t *T, f *pqFixture) {
	t.Must("podman_quadlet.lifecycle", map[string]any{"name": f.qb, "action": "start"})
	pqRunning(t, f.qb)
	pqWantFail(t, "podman_quadlet.delete", map[string]any{"name": f.qb}, false, "confirm", "extra files installed with the quadlet are deleted too",
		"A .kube quadlet's stop runs podman kube down, which removes the manifest's pods and deletes the Podman secrets")
	pqRunning(t, f.qb)
	if del := pqRemoved(t, f.qb); len(platformList(del, "errors")) != 0 {
		t.Fatalf("podman_quadlet.delete of a running quadlet = %v", del)
	}
	pqWantFail(t, "podman_quadlet.get", map[string]any{"name": f.qb}, false, "not found")
	pqRemoved(t, f.qa)
	pqWantFail(t, "podman_quadlet.delete", map[string]any{"name": f.none}, true, "404", "no such quadlet")
	// A quadlet systemd never loaded (no Image=, valid syntax) is removed
	// like any other: Podman's own parser accepts the file.
	pqRemoved(t, f.qx)
	t.Eventually(30*time.Second, "the quadlets to be gone", func() bool { return len(pqNames(t, nil)) == 0 })
	if left := pqLeftovers(t); len(left) != 0 {
		t.Fatalf("containers left on the Podman leg after the deletes: %v", left)
	}
}

// pqKube is a .kube quadlet whose manifest declares a Secret and a pod of
// one container.
type pqKube struct {
	quadlet, unit, pod, main, secret string
	// service is the manifest's service container: Podman names it by the
	// first 12 hex digits of the manifest's SHA-256 and -service.
	service string
}

// pqKubeManifest is the manifest of a pod named pfx-pod, of one container,
// and a Secret named pfx-secret, with what Podman names after it.
func pqKubeManifest(pfx string) (k *pqKube, manifest string) {
	k = &pqKube{pod: pfx + "-pod", main: pfx + "-pod-main", secret: pfx + "-secret"}
	manifest = "apiVersion: v1\nkind: Secret\nmetadata:\n  name: " + k.secret + "\ntype: Opaque\nstringData:\n  token: t\n" +
		"---\napiVersion: v1\nkind: Pod\nmetadata:\n  name: " + k.pod + "\n  labels:\n    arcane-mcp-e2e: " + runID +
		"\nspec:\n  containers:\n  - name: main\n    image: " + podmanBusybox + "\n    command: [\"sleep\", \"3600\"]\n"
	sum := sha256.Sum256([]byte(manifest))
	k.service = hex.EncodeToString(sum[:])[:12] + "-service"
	return k, manifest
}

// pqKubeInstall installs a .kube quadlet named pfx.kube with its manifest as
// an extra file, without starting it.
func pqKubeInstall(t *T, pfx string) *pqKube {
	t.Helper()
	k, manifest := pqKubeManifest(pfx)
	k.quadlet, k.unit = pfx+".kube", pfx+".service"
	yamlName := pfx + ".yaml"
	pqCreate(t, map[string]any{
		"name":       k.quadlet,
		"content":    "[Unit]\nDescription=arcane-mcp e2e kube quadlet\n[Kube]\nYaml=/etc/containers/systemd/" + yamlName + "\n",
		"extraFiles": []any{map[string]any{"name": yamlName, "content": manifest}},
	})
	return k
}

// played reports whether the pod runs and Podman holds the secret.
func (k *pqKube) played(t *T) bool {
	t.Helper()
	res := t.Attempt("podman_pod.get", map[string]any{"podId": k.pod}, false)
	return !res.IsError && Str(res.Data, "state") == "Running" && pmSecretListed(t, k.secret)
}

// start starts the quadlet and waits for its pod and secret.
func (k *pqKube) start(t *T) {
	t.Helper()
	t.MustConfirm("podman_quadlet.lifecycle", map[string]any{"name": k.quadlet, "action": "start"})
	t.Eventually(60*time.Second, "the .kube quadlet's pod to run with its secret", func() bool { return k.played(t) })
}

// ended waits for the unit to stop and its podman kube down to remove the
// pod and the secret, after what.
func (k *pqKube) ended(t *T, what string) {
	t.Helper()
	t.Eventually(60*time.Second, "the unit to stop and podman kube down to remove the pod and the secret after "+what, func() bool {
		unit := Str(t.Must("podman_quadlet.get", map[string]any{"name": k.quadlet}), "unitStatus.activeState")
		return unit != "active" && unit != "deactivating" && !pmSecretListed(t, k.secret) &&
			t.Attempt("podman_pod.get", map[string]any{"podId": k.pod}, false).IsError
	})
	ppGone(t, k.pod, what)
}

// TestPodmanQuadletV3KubeContainerStop: container.lifecycle stop and restart
// of a .kube quadlet's container reach its unit (podman kube down, and for a
// restart the play again), so they ask first, naming the unit and the
// quadlet, and refused they change nothing. The service container asks too.
// Confirmed, a restart replaces the container and a stop takes the pod and
// the manifest's secret away, which is what the question says. The
// container of a .container quadlet does not ask (pqContainerPhase).
func TestPodmanQuadletV3KubeContainerStop(t *testing.T) {
	EachSurfaceWith(t, Options{Env: Podman}, func(t *T) {
		k := pqKubeInstall(t, fmt.Sprintf("mcpe2e-podman_kubes-%s-%s", runID, t.Surface[:3]))
		k.start(t)
		cid := Str(t.Must("container.get", map[string]any{"containerId": k.main}), "id")
		if cid == "" {
			t.Fatalf("container.get %s has no id", k.main)
		}
		for _, name := range []string{k.main, k.service} {
			for _, action := range []string{"stop", "restart"} {
				pqWantFail(t, "container.lifecycle", map[string]any{"containerId": name, "action": action}, false,
					"is destructive in this call", fmt.Sprintf("the systemd unit %q of the quadlet %q", k.unit, k.quadlet), "podman kube down removes every pod of the manifest and deletes the Podman secrets")
			}
		}
		if now := Str(t.Must("container.get", map[string]any{"containerId": k.main}), "id"); now != cid || !k.played(t) {
			t.Fatalf("a refused stop or restart changed the .kube quadlet: container %s, was %s", now, cid)
		}

		t.MustConfirm("container.lifecycle", map[string]any{"containerId": k.main, "action": "restart"})
		t.Eventually(60*time.Second, "the confirmed restart to play the manifest again", func() bool {
			res := t.Attempt("container.get", map[string]any{"containerId": k.main}, false)
			return !res.IsError && Str(res.Data, "id") != cid && k.played(t)
		})

		t.MustConfirm("container.lifecycle", map[string]any{"containerId": k.main, "action": "stop"})
		k.ended(t, "the confirmed stop of its container")
		pqRemoved(t, k.quadlet)
	})
}

// pqPlainStopRestart checks that container.lifecycle stop and restart of a
// container that no unit runs, on the Podman host, ask for nothing: the stop
// leaves it exited and the restart runs it again, the same container.
func pqPlainStopRestart(t *T, name string) {
	t.Helper()
	mustPull(t, map[string]any{"imageName": "docker.io/library/busybox", "tag": "1.37"})
	id := Str(t.Must("container.create", map[string]any{
		"name": name, "image": podmanBusybox,
		"cmd":    []any{"sh", "-c", "trap 'exit 0' TERM; while true; do sleep 1; done"},
		"labels": map[string]any{"arcane-mcp-e2e": runID},
	}), "id")
	if id == "" {
		t.Fatal("container.create returned no id for the plain container")
	}
	t.Cleanup("container.delete", map[string]any{"containerId": id, "force": true})
	coreWaitState(t, id, "running")
	if unit := Str(t.Must("container.get", map[string]any{"containerId": id}), "labels.PODMAN_SYSTEMD_UNIT"); unit != "" {
		t.Fatalf("the plain container is labeled with the unit %q", unit)
	}
	t.Must("container.lifecycle", map[string]any{"containerId": id, "action": "stop"})
	coreWaitState(t, id, "exited")
	t.Must("container.lifecycle", map[string]any{"containerId": id, "action": "start"})
	coreWaitState(t, id, "running")
	before := Str(t.Must("container.get", map[string]any{"containerId": id}), "state.startedAt")
	t.Must("container.lifecycle", map[string]any{"containerId": id, "action": "restart"})
	t.Eventually(60*time.Second, "the plain container to run again after its restart", func() bool {
		got := t.Must("container.get", map[string]any{"containerId": id})
		after := Str(got, "state.startedAt")
		return coreState(t, id) == "running" && before != "" && after != "" && after != before && Str(got, "id") == id
	})
}

// TestPodmanQuadletV3KubeTemplateStop: container.lifecycle stop and restart
// of a container that a unit of Podman's podman-kube@ template played ask
// first, naming the unit, as for a .kube quadlet, and refused they change
// nothing. No Arcane route starts such a unit by name, so a .container
// quadlet that Wants= it starts it (the manifest's file is named without
// dashes, which systemd would escape in the unit's name). Confirmed, a
// restart plays the manifest again and a stop runs podman kube down, while
// the .container quadlet's own unit, which only wants it, keeps running. A
// plain container of the Podman host asks for nothing (pqPlainStopRestart).
// Names start with mcpe2e-podman_kubet- and mcpe2e_kubet_.
func TestPodmanQuadletV3KubeTemplateStop(t *testing.T) {
	EachSurfaceWith(t, Options{Env: Podman}, func(t *T) {
		pfx := fmt.Sprintf("mcpe2e-podman_kubet-%s-%s", runID, t.Surface[:3])
		pqPlainStopRestart(t, pfx+"-plain")

		yamlName := fmt.Sprintf("mcpe2e_kubet_%s_%s.yaml", runID, t.Surface[:3])
		k, manifest := pqKubeManifest(pfx)
		k.quadlet, k.unit = pfx+".container", "podman-kube@-etc-containers-systemd-"+yamlName+".service"
		pqCreate(t, map[string]any{
			"name": k.quadlet,
			"content": "[Unit]\nDescription=arcane-mcp e2e podman-kube@ starter\nWants=" + k.unit + "\nAfter=" + k.unit +
				"\n[Container]\nImage=" + podmanBusybox + "\nContainerName=" + pfx + "-starter\nExec=sleep 3600\nLabel=arcane-mcp-e2e=" + runID + "\n",
			"extraFiles": []any{map[string]any{"name": yamlName, "content": manifest}},
		})
		// Should the scenario stop half-way, the unit's pod and secret go.
		t.T.Cleanup(func() {
			if res, err := t.caller.Call(context.Background(), "podman.kube_down", map[string]any{"yaml": manifest}, true); err != nil || res.IsError {
				t.Logf("cleanup podman.kube_down of the podman-kube@ manifest: %v %v", err, res)
			}
		})
		t.Must("podman_quadlet.lifecycle", map[string]any{"name": k.quadlet, "action": "start"})
		t.Eventually(60*time.Second, "the podman-kube@ unit's pod to run with its secret", func() bool { return k.played(t) })
		starter := pqRunning(t, k.quadlet)
		got := t.Must("container.get", map[string]any{"containerId": k.main})
		cid, sid := Str(got, "id"), Str(t.Must("container.get", map[string]any{"containerId": k.service}), "id")
		if unit := Str(got, "labels.PODMAN_SYSTEMD_UNIT"); unit != k.unit || cid == "" || sid == "" {
			t.Fatalf("container.get %s: id %q, unit label %q, want %q (service container %q)", k.main, cid, unit, k.unit, sid)
		}

		for _, name := range []string{k.main, k.service} {
			for _, action := range []string{"stop", "restart"} {
				pqWantFail(t, "container.lifecycle", map[string]any{"containerId": name, "action": action}, false,
					"is destructive in this call", fmt.Sprintf("the systemd unit %q, of Podman's podman-kube@ template", k.unit),
					"podman kube down removes every pod of the manifest and deletes the Podman secrets")
			}
		}
		if now := Str(t.Must("container.get", map[string]any{"containerId": k.main}), "id"); now != cid || !k.played(t) {
			t.Fatalf("a refused stop or restart changed the podman-kube@ unit: container %s, was %s", now, cid)
		}

		t.MustConfirm("container.lifecycle", map[string]any{"containerId": k.main, "action": "restart"})
		t.Eventually(60*time.Second, "the confirmed restart to play the manifest again", func() bool {
			c := t.Attempt("container.get", map[string]any{"containerId": k.main}, false)
			s := t.Attempt("container.get", map[string]any{"containerId": k.service}, false)
			return !c.IsError && !s.IsError && Str(c.Data, "id") != cid && Str(s.Data, "id") != sid && k.played(t)
		})

		t.MustConfirm("container.lifecycle", map[string]any{"containerId": k.main, "action": "stop"})
		t.Eventually(60*time.Second, "podman kube down to remove the pod, its containers and the secret", func() bool {
			return !pmSecretListed(t, k.secret) && t.Attempt("podman_pod.get", map[string]any{"podId": k.pod}, false).IsError &&
				t.Attempt("container.get", map[string]any{"containerId": k.main}, false).IsError &&
				t.Attempt("container.get", map[string]any{"containerId": k.service}, false).IsError
		})
		ppGone(t, k.pod, "the confirmed stop of the podman-kube@ unit's container")
		if now := pqRunning(t, k.quadlet); now != starter {
			t.Fatalf("the stop of the podman-kube@ unit changed the starter quadlet's container: %s, was %s", now, starter)
		}
		pqRemoved(t, k.quadlet)
	})
}

// TestPodmanQuadletV3KubePodStop records a gap the docs name (safety, the
// podman_pod and podman_quadlet usages): podman_pod.lifecycle stop of the
// last running pod of a .kube quadlet runs without confirm, and Podman then
// ends the quadlet's service container, the unit stops, and its stop runs
// podman kube down, which removes the pod and the manifest's Podman secret.
// A kill of the same pod asks first. So does a container.lifecycle kill of
// the pod's container, which ends the unit the same way, through the pod's
// exit policy, and one of the manifest's service container, which ends it
// at once.
func TestPodmanQuadletV3KubePodStop(t *testing.T) {
	EachSurfaceWith(t, Options{Env: Podman}, func(t *T) {
		k := pqKubeInstall(t, fmt.Sprintf("mcpe2e-podman_kubeq-%s-%s", runID, t.Surface[:3]))
		k.start(t)
		if st := Str(t.Must("podman_quadlet.get", map[string]any{"name": k.quadlet}), "unitStatus.activeState"); st != "active" {
			t.Fatalf("the started .kube quadlet's unit is %q, want active", st)
		}
		pqWantFail(t, "podman_pod.lifecycle", map[string]any{"podId": k.pod, "action": "kill"}, false,
			"is destructive when action is kill", "A pod a .kube quadlet runs is different")
		// The gap: the stop needs no confirm, and it ends the unit, whose
		// stop runs podman kube down.
		ppLifecycle(t, k.pod, "stop", nil)
		k.ended(t, "the stop of its pod")

		// A container.lifecycle kill of the pod's only container goes to
		// Podman, not to the unit, but the pod's exit policy stops the pod,
		// which ends the unit the same way. The kill asks first and its
		// question names that.
		k.start(t)
		pqWantFail(t, "container.lifecycle", map[string]any{"containerId": k.main, "action": "kill"}, false,
			"is destructive when action is kill", "or the last container (other than the infra one) of the last running pod a .kube quadlet or a podman-kube@ unit played, ends the unit, which runs podman kube down")
		t.MustConfirm("container.lifecycle", map[string]any{"containerId": k.main, "action": "kill"})
		k.ended(t, "the kill of its pod's container")

		// A container.lifecycle kill of the manifest's service container,
		// which the unit waits on, ends the unit at once, with the pod
		// still running. The kill asks first and its question names that.
		k.start(t)
		t.Must("container.get", map[string]any{"containerId": k.service})
		pqWantFail(t, "container.lifecycle", map[string]any{"containerId": k.service, "action": "kill"}, false,
			"is destructive when action is kill", "killing the service container of a .kube quadlet (named by a 12-character hash and -service)")
		t.MustConfirm("container.lifecycle", map[string]any{"containerId": k.service, "action": "kill"})
		k.ended(t, "the kill of its service container")
		pqRemoved(t, k.quadlet)
	})
}

// TestPodmanQuadletV3NotPodman: a quadlet action on an environment that is
// not Podman is refused.
func TestPodmanQuadletV3NotPodman(t *testing.T) {
	EachSurface(t, func(t *T) {
		pqWantFail(t, "podman_quadlet.list", map[string]any{"environmentId": t.EnvID()}, false, "Podman was not detected")
	})
}
