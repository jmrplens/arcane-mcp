// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/resources"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// envOf is config.env of a container's details.
func envOf(details map[string]any) []any {
	config, _ := details["config"].(map[string]any)
	env, _ := config["env"].([]any)
	return env
}

// wantEnv checks that config.env of details holds every one of entries.
func wantEnv(t *T, what string, details map[string]any, entries ...string) {
	t.Helper()
	env := envOf(details)
	for _, entry := range entries {
		if !slices.Contains(env, any(entry)) {
			t.Fatalf("%s config.env = %s, want the entry %q", what, coreRaw(env), entry)
		}
	}
}

// wantRecreated checks the answer of a call that recreated a container
// (container.edit, container.redeploy): a new id, and in config.env, when the
// answer has one, the entry hidden. Arcane v3.4.2 answers both calls with the
// new id and activityId and every other field of the details empty (its
// recreatedContainerOutput falls back to them when it cannot inspect the new
// container, which it did not on the estate), so that config.env is null and
// the scenario reads the new container with container.get. It returns the
// new id.
func wantRecreated(t *T, what string, details map[string]any, old, hidden string) string {
	t.Helper()
	id := Str(details, "id")
	if id == "" || id == old {
		t.Fatalf("%s answered the id %q, want a new one (was %s): %s", what, id, old, coreRaw(details))
	}
	if envOf(details) != nil {
		wantEnv(t, what, details, hidden, "PLAIN=shown")
	}
	return id
}

// TestContainerV3_SecretEnv runs a standalone container whose environment
// holds the value of a secret global variable, which Arcane names in
// secretEnvKeys since v3.4.2, on manager b. container.get, container.edit
// and container.redeploy hide it and keep the plain variable next to it,
// includeSecretValues and container.edit_config return it, the container
// resource keeps it hidden, and an edit that sends the hidden list back is
// refused before the container is recreated. An edit of a label alone
// leaves the real value in the container.
func TestContainerV3_SecretEnv(t *testing.T) {
	EachSurfaceWith(t, Options{Env: BLocal}, func(t *T) {
		pullTestImage(t)
		key := vrKey(t, "SECRETENV")
		const value = "mcpe2e-secret-env-value"
		vrCreate(t, map[string]any{"key": key, "value": value, "isSecret": true, "environmentIds": []any{"0"}}, "", true, `["0"]`, false)

		name := ctrName(t, "secretenv")
		id := ctrStart(t, name, map[string]any{"env": []any{key + "=" + value, "PLAIN=shown"}})
		t.Cleanup("container.delete", map[string]any{"containerId": name, "force": true})
		hidden, shown := key+"="+toolutil.HiddenSecretValue, key+"="+value

		got := t.MustResult("container.get", map[string]any{"containerId": id}, false)
		wantEnv(t, "container.get", got.Data, hidden, "PLAIN=shown")
		if strings.Contains(got.Text+coreRaw(got.Data), value) || !strings.Contains(Str(got.Data, "secretEnvNote"), "config.env: 1,") {
			t.Fatalf("container.get does not hide the value or count it: %s", coreRaw(got.Data))
		}
		wantEnv(t, "container.get includeSecretValues", t.Must("container.get", map[string]any{"containerId": id, "includeSecretValues": true}), shown, "PLAIN=shown")
		wantEnv(t, "the container resource", t.mustRead("arcane://environment/0/container/"+id), hidden, "PLAIN="+resources.Marker("container.get"))

		msg := t.MustFail("container.edit", map[string]any{"containerId": id, "environment": envOf(got.Data)}, true)
		if !strings.Contains(msg, "environment holds a marker") || !strings.Contains(msg, "Nothing was done") {
			t.Fatalf("container.edit with the hidden list = %q, want the marker refusal", msg)
		}
		if after := t.Must("container.get", map[string]any{"containerId": name}); Str(after, "id") != id {
			t.Fatalf("container.edit was refused but the container was recreated: %s, was %s", Str(after, "id"), id)
		}

		edited := t.MustResult("container.edit", map[string]any{
			"containerId": id, "labels": map[string]any{"arcane-mcp-e2e": runID, "edited": "yes"},
		}, true)
		editedID := wantRecreated(t, "container.edit", edited.Data, id, hidden)
		wantEnv(t, "container.get after container.edit", t.Must("container.get", map[string]any{"containerId": name}), hidden, "PLAIN=shown")
		redeployed := t.MustResult("container.redeploy", map[string]any{"containerId": name}, true)
		wantRecreated(t, "container.redeploy", redeployed.Data, editedID, hidden)
		wantEnv(t, "container.get after container.redeploy", t.Must("container.get", map[string]any{"containerId": name}), hidden, "PLAIN=shown")
		if strings.Contains(edited.Text+coreRaw(edited.Data)+redeployed.Text+coreRaw(redeployed.Data), value) {
			t.Fatal("container.edit or container.redeploy answered the value it should hide")
		}
		cfg := t.Must("container.edit_config", map[string]any{"containerId": name})
		if !strings.Contains(coreRaw(cfg), shown) {
			t.Fatalf("container.edit_config after an edit and a redeploy = %s, want %s", coreRaw(cfg), shown)
		}
	})
}
