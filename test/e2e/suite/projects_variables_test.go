// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"strings"
	"testing"
)

// TestProjects_Variables manages a global variable scoped to the local
// environment, proves a project resolves it, then syncs and deletes it.
func TestProjects_Variables(t *testing.T) {
	EachSurface(t, func(t *T) {
		key := strings.ToUpper(strings.ReplaceAll(t.Name("var"), "-", "_"))
		created := t.Must("variable.create", map[string]any{
			"key": key, "value": "first", "environmentIds": []any{"0"},
		})
		id := Str(created, "variable.id")
		if id == "" || Str(created, "variable.key") != key {
			t.Fatalf("variable.create = %v", created)
		}
		vrDrop(t, id)

		list := t.Must("variable.list", nil)
		v := FindItem(Items(list), "id", id)
		if v == nil || Str(v, "value") != "first" || Str(v, "environmentIds") != `["0"]` {
			t.Fatalf("variable.list = %v", list)
		}

		// A value replaces a stored one no action reads back once secret,
		// so variable.update with value asks for confirmation.
		upd := t.MustConfirm("variable.update", map[string]any{"id": id, "value": "second", "isSecret": true})
		if Str(upd, "variable.isSecret") != "true" {
			t.Fatalf("variable.update = %v", upd)
		}
		v = FindItem(Items(t.Must("variable.list", nil)), "id", id)
		if v == nil || Str(v, "isSecret") != "true" {
			t.Fatalf("variable after update = %v", v)
		}

		// A project on the local environment interpolates the variable.
		pullTestImage(t)
		name := t.Name("proj-var")
		compose := "services:\n  web:\n    image: busybox:1.37\n    command: [\"sh\", \"-c\", \"echo var-${" + key + ":-unset}; trap 'exit 0' TERM; while true; do sleep 1; done\"]\n"
		proj := projCreate(t, name, compose, "", nil, nil)
		pid := Str(proj, "id")
		t.Must("project.deploy", map[string]any{"action": "up", "projectId": pid})
		t.Cleanup("project.lifecycle", map[string]any{"action": "down", "projectId": pid})
		projWaitLogs(t, pid, "var-second")

		// Other scenarios may register unreachable environments, so only the
		// estate's local environment is asserted.
		synced := t.Must("variable.sync", nil)
		if st := FindItem(Items(synced), "environmentId", "0"); st == nil || Str(st, "status") != "synced" {
			t.Fatalf("variable.sync = %v", synced)
		}
		status := t.Must("variable.sync_status", nil)
		if st := FindItem(Items(status), "environmentId", "0"); st == nil || Str(st, "status") != "synced" {
			t.Fatalf("variable.sync_status = %v", status)
		}

		t.MustConfirm("variable.delete", map[string]any{"id": id})
		if FindItem(Items(t.Must("variable.list", nil)), "id", id) != nil {
			t.Fatalf("variable %s still listed after delete", id)
		}
	})
}
