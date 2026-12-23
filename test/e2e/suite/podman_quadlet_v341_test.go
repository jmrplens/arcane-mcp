// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
)

// Scenarios of what Arcane v3.4.0 added and changed for quadlets, on the
// estate's Podman leg: podman_quadlet.preview (#5390), podman_quadlet.journal
// (#5390), the refusal to update a quadlet stored outside the install
// directory (#5411) and the systemd reload of a start (#5432). Names use the
// prefixes mcpe2e-podman_pqp-, _pqs-, _pqj- and _pqo-.

// pqHostDir and pqHostRun are where pqHostHelper mounts the host's quadlet
// directory and its /run.
const (
	pqHostDir = "/quadlets"
	pqHostRun = "/host-run"
)

// pqJournalLink is where a containerized Arcane reads the host's journal.
// The leg's agent runs inside the podman-agent container, so it counts as
// containerized, and the leg has no such directory of its own.
const pqJournalLink = pqHostRun + "/arcane-journal"

// pqHostHelper starts a busybox container on the Podman leg with the host's
// quadlet directory and /run mounted, through which a scenario does what a
// person would do on the host. It returns the container's ID.
func pqHostHelper(t *T, name string) string {
	t.Helper()
	mustPull(t, map[string]any{"imageName": "docker.io/library/busybox", "tag": "1.37"})
	id := Str(t.Must("container.create", map[string]any{
		"name": name, "image": podmanBusybox,
		"cmd":        []any{"sh", "-c", "trap 'exit 0' TERM; while true; do sleep 1; done"},
		"labels":     map[string]any{"arcane-mcp-e2e": runID},
		"hostConfig": map[string]any{"binds": []any{"/etc/containers/systemd:" + pqHostDir, "/run:" + pqHostRun}},
	}), "id")
	if id == "" {
		t.Fatal("container.create returned no id for the host helper")
	}
	t.Cleanup("container.delete", map[string]any{"containerId": id, "force": true})
	coreWaitState(t, id, "running")
	return id
}

// pqHost runs a command in the host helper, which must exit 0, and returns
// its output.
func pqHost(t *T, helper, command string) string {
	t.Helper()
	out := t.Must("container.exec", map[string]any{"containerId": helper, "command": command})
	if Str(out, "exitCode") != "0" {
		t.Fatalf("host command %q = %v", command, out)
	}
	return Str(out, "output")
}

// pqHostLater runs a command in the host helper at the end of the scenario.
func pqHostLater(t *T, helper, command string) {
	t.Helper()
	t.T.Cleanup(func() {
		res, err := t.caller.Call(context.Background(), "container.exec", map[string]any{"containerId": helper, "command": command}, false)
		if err != nil || res.IsError || Str(res.Data, "exitCode") != "0" {
			t.Logf("cleanup on the Podman host (%s): %v %v", command, err, res)
		}
	})
}

// pqShell is a .container quadlet that runs a shell script (without double
// quotes) in busybox and stops cleanly on SIGTERM.
func pqShell(stem, desc, script string) string {
	return "[Unit]\nDescription=" + desc + "\n[Container]\nImage=" + podmanBusybox + "\nContainerName=" + stem +
		"\nLabel=arcane-mcp-e2e=" + runID + "\nExec=sh -c \"trap 'exit 0' TERM; " + script + "; while true; do sleep 1; done\"\n"
}

// pqPreview runs podman_quadlet.preview (asserted) and checks valid.
func pqPreview(t *T, params map[string]any, valid bool) map[string]any {
	t.Helper()
	p := t.Must("podman_quadlet.preview", params)
	if p["valid"] != valid || Str(p, "diagnostics") == "" {
		t.Fatalf("podman_quadlet.preview(%v) = %v, want valid=%v with diagnostics", params, p, valid)
	}
	for _, k := range []string{"generated", "diagnostics"} {
		if strings.Contains(Str(p, k), "arcane-quadlet-") && valid {
			t.Fatalf("podman_quadlet.preview %s names the temporary directory: %v", k, p)
		}
	}
	return p
}

// pqHas fails unless text holds every fragment.
func pqHas(t *T, what, text string, fragments ...string) {
	t.Helper()
	for _, f := range fragments {
		if !strings.Contains(text, f) {
			t.Fatalf("%s lacks %q: %s", what, f, text)
		}
	}
}

// TestPodmanQuadletV3Preview previews drafts on the Podman leg, whose agent
// has the generator of the engine's version beside it: a valid one with the
// units it makes, the faults the generator names, a draft that refers to
// another quadlet, what it does not check, and its refusals. Nothing is
// installed by any of them.
func TestPodmanQuadletV3Preview(t *testing.T) {
	EachSurfaceWith(t, Options{Env: Podman}, func(t *T) {
		stem := fmt.Sprintf("mcpe2e-podman_pqp-%s-%s", runID, t.Surface[:3])
		name, env := stem+".container", stem+".env"
		draft := func(content string, extra ...any) map[string]any {
			p := map[string]any{"intent": "create", "name": name, "content": content}
			if len(extra) > 0 {
				p["extraFiles"] = extra
			}
			return p
		}
		file := func(name, content string) any { return map[string]any{"name": name, "content": content} }
		base := pqContainer(stem, "arcane-mcp e2e preview", "EnvironmentFile="+env+"\n")

		// Valid: the unit with the podman command it would run. intent
		// changes nothing in the answer but the generator's process ID.
		p := pqPreview(t, draft(base, file(env, "GREETING=hello\n")), true)
		pqHas(t, "generated", Str(p, "generated"), "---"+stem+".service---", "Description=arcane-mcp e2e preview",
			"ExecStart=/usr/bin/podman run --name "+stem, podmanBusybox, "--env-file ./"+env, "SourcePath=./"+name)
		pqHas(t, "diagnostics", Str(p, "diagnostics"), "Loading source unit file ./"+name)
		up := draft(base, file(env, "GREETING=hello\n"))
		up["intent"] = "update"
		if u := pqPreview(t, up, true); Str(u, "generated") != Str(p, "generated") {
			t.Fatalf("preview with intent update = %v, with create %v", u, p)
		}
		// The text a client without structured content reads has them too.
		pqHas(t, "the preview's text", t.MustResult("podman_quadlet.preview", draft(base), false).Text, "---"+stem+".service---", "Loading source unit file")

		pqPreviewFaults(t, stem, base, draft, file)

		// Not checked: the order create refuses, values only systemd reads,
		// a missing environment file, a template.
		pqPreview(t, draft(base, file(stem+"-0.env", "A=1\n")), true)
		pqPreview(t, draft(base+"[Service]\nRestart=sometimes\n"), true)
		pqPreview(t, map[string]any{"intent": "create", "name": stem + "@.container", "content": base}, true)

		pqWantFail(t, "podman_quadlet.preview", map[string]any{"intent": "create", "name": stem + ".service", "content": base}, false, "400", "unsupported quadlet file")
		pqWantFail(t, "podman_quadlet.preview", draft(base, file("../"+env, "A=1\n")), false, "400", "path separators")
		pqWantFail(t, "podman_quadlet.preview", draft(base, file(name, "A=1\n")), false, "400", "duplicate file name")
		pqWantFail(t, "podman_quadlet.preview", map[string]any{"name": name, "content": base}, false, "intent")
		bad := draft(base)
		bad["intent"] = "delete"
		pqWantFail(t, "podman_quadlet.preview", bad, false, "intent")
		docker := draft(base)
		docker["environmentId"] = "0"
		pqWantFail(t, "podman_quadlet.preview", docker, false, "Podman was not detected")

		if items := Items(t.Must("podman_quadlet.list", map[string]any{"search": stem, "limit": 50})); len(items) != 0 {
			t.Fatalf("a preview installed something: %v", items)
		}
	})
}

// pqPreviewFaults previews drafts the generator refuses or warns about.
func pqPreviewFaults(t *T, stem, base string, draft func(string, ...any) map[string]any, file func(string, string) any) {
	t.Helper()
	p := pqPreview(t, draft("[Container]\nExec=sleep 1\n"), false)
	pqHas(t, "diagnostics without Image=", Str(p, "diagnostics"), "no Image or Rootfs key specified")
	if Str(p, "generated") != "" {
		t.Fatalf("a draft that is not valid generated %v", p)
	}
	p = pqPreview(t, draft(base+"Imagen=x\n"), false)
	pqHas(t, "diagnostics of an unknown key", Str(p, "diagnostics"), "unsupported key 'Imagen' in group 'Container'")
	p = pqPreview(t, draft("hello\n"), false)
	pqHas(t, "diagnostics of a syntax error", Str(p, "diagnostics"), "error loading", "line 1")
	// The two [Service] keys the generator limits, and a [Unit] dependency.
	p = pqPreview(t, draft(base+"[Service]\nKillMode=process\n"), false)
	pqHas(t, "diagnostics of a KillMode=", Str(p, "diagnostics"), "invalid KillMode 'process'")
	p = pqPreview(t, draft(base+"[Service]\nType=simple\n"), false)
	pqHas(t, "diagnostics of a Type=", Str(p, "diagnostics"), "invalid service Type 'simple'")
	p = pqPreview(t, draft("[Unit]\nRequires="+stem+"-db.container\n"+base), false)
	pqHas(t, "diagnostics of a missing dependency", Str(p, "diagnostics"), "unable to translate dependency for "+stem+"-db.container")
	p = pqPreview(t, draft("[Container]\nImage=busybox\n"), true)
	pqHas(t, "diagnostics of a short image name", Str(p, "diagnostics"), "Warning", "fully qualified image name")

	// Another quadlet the draft names has to be in the call.
	network := stem + ".network"
	joined := base + "Network=" + network + "\n"
	p = pqPreview(t, draft(joined), false)
	pqHas(t, "diagnostics of a missing network", Str(p, "diagnostics"), network+" was not found")
	p = pqPreview(t, draft(joined, file(network, "[Network]\n")), true)
	pqHas(t, "generated with the network", Str(p, "generated"), "---"+stem+"-network.service---", "--network systemd-"+stem, "Requires="+stem+"-network.service")
}

// TestPodmanQuadletV3Syntax installs a file that is not unit syntax: create
// takes it, list and get show Podman's parse error as its status and no
// unit, a start answers 409, and an update with a right text makes it a
// quadlet whose status is its unit's state.
func TestPodmanQuadletV3Syntax(t *testing.T) {
	EachSurfaceWith(t, Options{Env: Podman}, func(t *T) {
		stem := fmt.Sprintf("mcpe2e-podman_pqs-%s-%s", runID, t.Surface[:3])
		name := stem + ".container"
		pqCreate(t, map[string]any{"name": name, "content": "hello\n"})
		it := FindItem(Items(t.Must("podman_quadlet.list", map[string]any{"search": stem, "limit": 50})), "name", name)
		got := t.Must("podman_quadlet.get", map[string]any{"name": name})
		for what, status := range map[string]string{"list": Str(it, "status"), "get": Str(got, "status")} {
			if !strings.HasPrefix(status, "parsing Quadlet file /etc/containers/systemd/"+name) || !strings.Contains(status, "line 1") {
				t.Fatalf("podman_quadlet.%s status of a syntax error = %q", what, status)
			}
		}
		if got["unitStatus"] != nil {
			t.Fatalf("podman_quadlet.get of a syntax error has a unit: %v", got)
		}
		pqWantFail(t, "podman_quadlet.lifecycle", map[string]any{"name": name, "action": "start"}, false, "409", "has no systemd unit", "even after a systemd daemon-reload")
		t.MustConfirm("podman_quadlet.update", map[string]any{"name": name, "content": pqContainer(stem, "arcane-mcp e2e syntax")})
		if got = t.Must("podman_quadlet.get", map[string]any{"name": name}); Str(got, "status") != "inactive/dead" {
			t.Fatalf("podman_quadlet.get after the fix = %v", got)
		}
		pqRemoved(t, name)
	})
}

// TestPodmanQuadletV3Journal reads a quadlet's journal on the Podman leg:
// unavailable (503, and journalAvailable false) while Arcane has no journal
// directory, for a unit that never started and after a clean stop, and
// readable for a running unit, after a restart (the new run only), for a
// start that failed, after the clean stop of a unit its [Install] section
// keeps loaded, and, with another log driver, without the container's lines.
func TestPodmanQuadletV3Journal(t *testing.T) {
	EachSurfaceWith(t, Options{Env: Podman}, func(t *T) {
		pfx := fmt.Sprintf("mcpe2e-podman_pqj-%s-%s", runID, t.Surface[:3])
		run, bad := pfx+"-run.container", pfx+"-bad.container"
		helper := pqHostHelper(t, pfx+"-host")
		// A link a broken run left behind would hide the first 503.
		pqHost(t, helper, "rm -f "+pqJournalLink)

		unavailable := func(name, why string) {
			t.Helper()
			if got := t.Must("podman_quadlet.get", map[string]any{"name": name}); got["journalAvailable"] != false {
				t.Fatalf("podman_quadlet.get(%s) %s: journalAvailable = %v", name, why, got["journalAvailable"])
			}
			pqWantFail(t, "podman_quadlet.journal", map[string]any{"name": name}, false, "503", "journal unavailable")
		}
		// hostname prints the container's short ID, so each run's line is its own.
		pqCreate(t, map[string]any{"name": run, "content": pqShell(pfx+"-run", "arcane-mcp e2e journal", "echo journal-marker; hostname")})
		t.Must("podman_quadlet.lifecycle", map[string]any{"name": run, "action": "start"})
		first := pqRunning(t, run)[:12]
		unavailable(run, "without the journal directory")

		pqHost(t, helper, "ln -s /var/log/journal "+pqJournalLink)
		pqHostLater(t, helper, "rm -f "+pqJournalLink)
		pqJournalHas(t, run, "journal-marker", "]: "+first)
		// The list never says: only get works journalAvailable out.
		if it := FindItem(Items(t.Must("podman_quadlet.list", map[string]any{"search": pfx, "limit": 50})), "name", run); it == nil || it["journalAvailable"] != false {
			t.Fatalf("podman_quadlet.list item of a quadlet with a readable journal = %v", it)
		}

		// A restart is a new run: the first container's line is gone.
		t.MustConfirm("podman_quadlet.lifecycle", map[string]any{"name": run, "action": "restart"})
		second := pqRunning(t, run)[:12]
		if text := pqJournalHas(t, run, "journal-marker", "]: "+second); strings.Contains(text, first) {
			t.Fatalf("podman_quadlet.journal after a restart still holds the first run: %s", text)
		}

		// A start that fails leaves no container to read, but its journal.
		pqCreate(t, map[string]any{"name": bad, "content": "[Container]\nImage=localhost/" + pfx + ":none\nPull=never\nContainerName=" + pfx + "-bad\n"})
		pqWantFail(t, "podman_quadlet.lifecycle", map[string]any{"name": bad, "action": "start"}, false, "409", "job failed")
		pqJournalHas(t, bad, "image not known")

		// A clean stop: systemd unloads the unit and forgets the run.
		us := t.MustConfirm("podman_quadlet.lifecycle", map[string]any{"name": run, "action": "stop"})
		if Str(us, "activeState") != "inactive" {
			t.Fatalf("podman_quadlet.lifecycle stop = %v, want a clean stop", us)
		}
		unavailable(run, "after a clean stop")
		pqJournalKept(t, pfx, unavailable)

		pqWantFail(t, "podman_quadlet.journal", map[string]any{"name": pfx + "-none.container"}, false, "404", "not found")
		pqWantFail(t, "podman_quadlet.journal", map[string]any{"name": run, "environmentId": "0"}, false, "Podman was not detected")
		pqRemoved(t, bad)
		pqRemoved(t, run)
	})
}

// pqJournalKept drives, with the journal within Arcane's reach, a quadlet
// with an [Install] section and a file log driver: no journal before its
// first start, then one that holds Podman's lines and not the container's,
// which container.logs has, and that a clean stop leaves readable.
func pqJournalKept(t *T, pfx string, unavailable func(name, why string)) {
	t.Helper()
	stem := pfx + "-keep"
	name := stem + ".container"
	pqCreate(t, map[string]any{"name": name, "content": pqShell(stem, "arcane-mcp e2e journal kept", "echo keep-marker") +
		"LogDriver=k8s-file\n[Install]\nWantedBy=multi-user.target\n"})
	unavailable(name, "before the first start")
	t.Must("podman_quadlet.lifecycle", map[string]any{"name": name, "action": "start"})
	cid := pqRunning(t, name)
	if logs := t.MustResult("container.logs", map[string]any{"containerId": cid, "tail": "10", "seconds": 2}, false).Text; !strings.Contains(logs, "keep-marker") {
		t.Fatalf("container.logs of a quadlet with a file log driver = %s", logs)
	}
	us := t.MustConfirm("podman_quadlet.lifecycle", map[string]any{"name": name, "action": "stop"})
	if Str(us, "activeState") != "inactive" {
		t.Fatalf("podman_quadlet.lifecycle stop = %v, want a clean stop", us)
	}
	if text := pqJournalHas(t, name, cid); strings.Contains(text, "keep-marker") {
		t.Fatalf("podman_quadlet.journal has the container's lines with a file log driver: %s", text)
	}
	pqRemoved(t, name)
}

// pqJournalHas checks podman_quadlet.get calls the quadlet's journal
// readable, reads it (asserted) and returns its text, which must hold every
// fragment.
func pqJournalHas(t *T, name string, fragments ...string) string {
	t.Helper()
	if got := t.Must("podman_quadlet.get", map[string]any{"name": name}); got["journalAvailable"] != true {
		t.Fatalf("podman_quadlet.get(%s): journalAvailable = %v, want true", name, got["journalAvailable"])
	}
	text := t.MustResult("podman_quadlet.journal", map[string]any{"name": name}, false).Text
	pqHas(t, "podman_quadlet.journal of "+name, text, fragments...)
	return text
}

// pqTwoFiles checks what Arcane shows of a name with a file in the install
// directory and one outside it: a second row without a name, get on the
// outside file, and update refused as before the create.
func pqTwoFiles(t *T, pfx, name, outside, content string) {
	t.Helper()
	rows := Items(t.Must("podman_quadlet.list", map[string]any{"search": pfx, "limit": 50}))
	if len(rows) != 2 || FindItem(rows, "name", name) == nil || !slices.ContainsFunc(rows, func(r map[string]any) bool {
		return Str(r, "name") == "" && Str(r, "type") == ""
	}) {
		t.Fatalf("podman_quadlet.list of two files of one name = %v", rows)
	}
	if got := t.Must("podman_quadlet.get", map[string]any{"name": name}); Str(got, "path") != outside || got["journalAvailable"] != false {
		t.Fatalf("podman_quadlet.get of two files of one name = %v", got)
	}
	pqWantFail(t, "podman_quadlet.update", map[string]any{"name": name, "content": content}, true, "409", outside)
}

// TestPodmanQuadletV3Outside puts a quadlet in a subfolder of the host's
// quadlet directory by hand, as a person would: listed as Not loaded and
// readable, refused by update with the path (the file untouched), started
// with the systemd reload Arcane does by itself, not refused by create,
// which writes a second file, and deleted one file at a time.
func TestPodmanQuadletV3Outside(t *testing.T) {
	EachSurfaceWith(t, Options{Env: Podman}, func(t *T) {
		pfx := fmt.Sprintf("mcpe2e-podman_pqo-%s-%s", runID, t.Surface[:3])
		name := pfx + "-a.container"
		outside := "/etc/containers/systemd/" + pfx + "/" + name
		content := pqShell(pfx+"-a", "arcane-mcp e2e outside", "echo outside")
		helper := pqHostHelper(t, pfx+"-host")
		pqHostLater(t, helper, "rm -rf "+pqHostDir+"/"+pfx)
		// Twice: the second file create writes below, and this one.
		pqDeleteLater(t, name)
		pqDeleteLater(t, name)
		quoted := "'" + strings.ReplaceAll(content, "'", "'\\''") + "'"
		pqHost(t, helper, "mkdir "+pqHostDir+"/"+pfx+" && printf '%s' "+quoted+" > "+pqHostDir+"/"+pfx+"/"+name)

		it := FindItem(Items(t.Must("podman_quadlet.list", map[string]any{"search": pfx, "limit": 50})), "name", name)
		if it == nil || Str(it, "path") != outside || Str(it, "status") != "Not loaded" {
			t.Fatalf("podman_quadlet.list item of a file put on the host = %v", it)
		}
		read := func() string {
			return Str(t.Must("podman_quadlet.file_get", map[string]any{"name": name}), "content")
		}
		if got := read(); got != content {
			t.Fatalf("podman_quadlet.file_get outside the install directory = %q", got)
		}
		pqWantFail(t, "podman_quadlet.update", map[string]any{"name": name, "content": content + "# edited\n"}, true,
			"409", outside, "outside the Podman quadlet install directory", "systemctl daemon-reload")
		if got := read(); got != content {
			t.Fatalf("a refused update changed the file: %q", got)
		}
		files := func() []string {
			return strings.Fields(pqHost(t, helper, "cd "+pqHostDir+" && find . -name "+name))
		}
		if got := files(); !slices.Equal(got, []string{"./" + pfx + "/" + name}) {
			t.Fatalf("quadlet files after a refused update = %v", got)
		}

		// systemd has no unit for the file: the start reloads it.
		us := t.Must("podman_quadlet.lifecycle", map[string]any{"name": name, "action": "start"})
		if Str(us, "activeState") != "active" || Str(us, "description") != "arcane-mcp e2e outside" {
			t.Fatalf("podman_quadlet.lifecycle start of a file systemd had not read = %v", us)
		}
		pqRunning(t, name)

		// create looks at the install directory only: a second file.
		t.Must("podman_quadlet.create", map[string]any{"name": name, "content": content})
		if got := files(); len(got) != 2 {
			t.Fatalf("quadlet files after a create of the same name = %v, want two", got)
		}
		pqTwoFiles(t, pfx, name, outside, content)

		// Each delete removes one file, the install directory's first.
		pqRemoved(t, name)
		if got := files(); !slices.Equal(got, []string{"./" + pfx + "/" + name}) {
			t.Fatalf("quadlet files after the first delete = %v", got)
		}
		it = FindItem(Items(t.Must("podman_quadlet.list", map[string]any{"search": pfx, "limit": 50})), "name", name)
		if it == nil || Str(it, "path") != outside {
			t.Fatalf("podman_quadlet.list item after the first delete = %v", it)
		}
		pqRemoved(t, name)
		if got := files(); len(got) != 0 {
			t.Fatalf("quadlet files after two deletes = %v", got)
		}
		pqWantFail(t, "podman_quadlet.get", map[string]any{"name": name}, false, "404", "not found")
	})
}
