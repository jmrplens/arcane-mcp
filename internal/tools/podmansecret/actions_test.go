// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package podmansecret_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools/podmansecret"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

func spec(t *testing.T, id string) *toolutil.ActionSpec {
	t.Helper()
	for _, s := range podmansecret.Specs() {
		if s.ID == id {
			return &s
		}
	}
	t.Fatalf("%s not declared", id)
	return nil
}

// update and delete ask for confirmation whatever the arguments: update
// overwrites a value that can never be read back (and creates a secret
// under a name no secret has), delete removes it for good. create refuses
// a name already in use instead of replacing it.
func TestDestructive_PodmanSecretActions(t *testing.T) {
	cases := []struct {
		id                    string
		mutating, destructive bool
		args                  map[string]any
	}{
		{podmansecret.ActionList, false, false, map[string]any{"search": "db-", "limit": -1}},
		{podmansecret.ActionGet, false, false, map[string]any{"secretId": "db-password"}},
		{podmansecret.ActionCreate, true, false, map[string]any{"name": "db-password", "data": "x", "labels": map[string]any{}}},
		{podmansecret.ActionUpdate, true, true, map[string]any{"secretId": "db-password", "data": "x"}},
		{podmansecret.ActionDelete, true, true, map[string]any{"secretId": "db-password"}},
	}
	for _, c := range cases {
		s := spec(t, c.id)
		if s.Mutating != c.mutating || s.Destructive != c.destructive {
			t.Errorf("%s Mutating=%v Destructive=%v, want %v %v", c.id, s.Mutating, s.Destructive, c.mutating, c.destructive)
		}
		if s.DestructiveWhen != nil {
			t.Errorf("%s DestructiveWhen = %v, want none", c.id, s.DestructiveWhen)
		}
		for _, args := range []map[string]any{{}, c.args} {
			if got := s.DestructiveFor(args); got != c.destructive {
				t.Errorf("%s DestructiveFor(%v) = %v, want %v", c.id, args, got, c.destructive)
			}
		}
	}
}

// The refusals without confirm carry their notes, and the other actions
// have none.
func TestConfirmNotes(t *testing.T) {
	want := map[string][]string{
		podmansecret.ActionUpdate: {
			"current value is overwritten and can never be read back or restored",
			"labels, driver options and a driver not sent again are dropped",
			"A secretId that is neither a secret's name nor its full ID creates a new secret instead, and a full ID replaces that secret but answers 404",
		},
		podmansecret.ActionDelete: {
			"deleted for good even while containers use it",
			"it can only be created again from a copy kept elsewhere",
		},
	}
	for id, sentences := range want {
		note := spec(t, id).ConfirmNoteFor(map[string]any{"secretId": "db-password", "data": "x"})
		for _, w := range sentences {
			if !strings.Contains(note, w) {
				t.Errorf("%s confirm note %q lacks %q", id, note, w)
			}
		}
	}
	for _, id := range []string{podmansecret.ActionList, podmansecret.ActionGet, podmansecret.ActionCreate} {
		if n := spec(t, id).ConfirmNote; n != nil {
			t.Errorf("%s has a confirm note %q", id, n.Text)
		}
	}
}

// The sentences that hold what Arcane v3.2.1 and Podman 5.8 do
// (children/secrets handler.go and service.go, pkg/podman/secrets.go,
// Podman's secrets manager and container creation, and what the live
// estate answered), and none of the claims they replaced.
func TestUsage_ArcaneV321(t *testing.T) {
	notDetected := "On a Docker environment Arcane answers 400 Podman was not detected on this environment, and 503 when the Podman engine's API cannot be reached."
	want := map[string][]string{
		podmansecret.ActionList: {
			"id (25 hex digits), createdAt, updatedAt and spec: name, driver (name, and options such as the file driver's path) and labels when it has any",
			"The value is never included.",
			"search matches the name, ID or driver name, sort takes name, driver, createdAt or updatedAt",
			"pagination.totalItems counts the secrets search matched, grandTotalItems every secret",
			"a Secret document of a podman.kube_play manifest is stored here under its metadata.name (replacing a secret of that name), and podman.kube_down removes it again",
			notDetected,
			"Needs podman-secrets:list.",
		},
		podmansecret.ActionGet: {
			"The value can never be read back: Arcane does not ask Podman for it.",
			"secretId takes the name, the full ID or a unique prefix of the ID",
			"An unknown secret gives 404 (no such secret).",
			notDetected,
			"Needs podman-secrets:read.",
		},
		podmansecret.ActionCreate: {
			"Returns only its id.",
			"Podman refuses with 500 a name already in use (secret name in use",
			"a name with =, / or , or of more than 253 characters (invalid secret name), a value of 512000 bytes or more and an unknown driver",
			"a container that mounts it as a file holds the copy Podman made when the container was created, and one that takes it as an environment variable (type=env) reads it again at each start",
			"Arcane records the change in its event log.",
			notDetected,
			"Needs podman-secrets:create.",
		},
		podmansecret.ActionUpdate: {
			"data becomes the new value and driver, driverOptions and labels are replaced too, so labels not sent again are dropped",
			"Podman keeps the name and createdAt and gives the secret a new id and updatedAt",
			"The old value cannot be recovered, hence destructive.",
			"a name no secret has creates a new secret (no 404), a full ID replaces that secret but answers 404 because the ID is gone, and part of an ID creates a secret named after it",
			"so the file keeps the old value until the container is created again",
			notDetected,
			"Needs podman-secrets:update.",
		},
		podmansecret.ActionDelete: {
			"Podman does not check whether containers use it",
			"a file mount keeps working while a container that takes it as an environment variable no longer starts, and creating a container with it fails",
			"An unknown secret gives 404 (no such secret).",
			notDetected,
			"Needs podman-secrets:delete.",
		},
	}
	// v2 permission names, the default driver stated as fixed, and the
	// earlier phrasing of what containers keep.
	gone := []string{"podman:read", "podman:secrets", "(default file)", "Running containers keep the value they mounted", "new ones cannot mount it", "Replaces a secret in place"}
	for id, sentences := range want {
		s := spec(t, id)
		for _, w := range sentences {
			if !strings.Contains(s.Usage, w) {
				t.Errorf("%s usage lacks %q", id, w)
			}
		}
		for _, g := range gone {
			if strings.Contains(s.Usage, g) {
				t.Errorf("%s usage still says %q", id, g)
			}
		}
	}
}

func TestParamNotes_ArcaneV321(t *testing.T) {
	cases := []struct{ id, param, want string }{
		{podmansecret.ActionList, "search", "matched within each secret's name, ID or driver name"},
		{podmansecret.ActionList, "sort", "name (also used when sort is left out or unknown), driver, createdAt or updatedAt"},
		{podmansecret.ActionList, "order", "any other value, DESC included, sorts ascending"},
		{podmansecret.ActionList, "limit", "0 or -1 returns every secret, and a value below -1 falls back to 20"},
		{podmansecret.ActionList, "start", "it is ignored when limit is 0 or -1"},
		{podmansecret.ActionGet, "secretId", "Podman also takes a unique prefix of the ID, but not part of a name"},
		{podmansecret.ActionDelete, "secretId", "Podman also takes a unique prefix of the ID, but not part of a name"},
		{podmansecret.ActionCreate, "name", "1 to 253 characters without =, / or ,"},
		{podmansecret.ActionCreate, "name", "A name already in use is refused with 500 secret name in use"},
		{podmansecret.ActionCreate, "data", "from 1 to 511999 bytes (Podman answers 500 for 512000 or more)"},
		{podmansecret.ActionCreate, "driver", "file, pass or shell (Podman answers 500 invalid driver for any other)"},
		{podmansecret.ActionCreate, "driver", "the default driver of the host's containers.conf, file unless it says otherwise"},
		{podmansecret.ActionCreate, "driverOptions", "The file driver always gets a path"},
		{podmansecret.ActionCreate, "driverOptions", "shell commands that Podman runs on its host as its own user"},
		{podmansecret.ActionCreate, "labels", "the secret has no labels and spec.labels is absent"},
		{podmansecret.ActionUpdate, "secretId", "Pass the name, not the id: a name no secret has creates a new secret, a full ID replaces that secret but the answer is 404"},
		{podmansecret.ActionUpdate, "data", "The old value is overwritten."},
		{podmansecret.ActionUpdate, "driver", "The old secret's driver is not kept: send it again."},
		{podmansecret.ActionUpdate, "driverOptions", "Options of the old secret are not kept."},
		{podmansecret.ActionUpdate, "labels", "left out or empty, the secret ends with no labels"},
	}
	for _, c := range cases {
		if got := spec(t, c.id).ParamNotes[c.param].Description; !strings.Contains(got, c.want) {
			t.Errorf("%s %s note %q lacks %q", c.id, c.param, got, c.want)
		}
	}
	if got := spec(t, podmansecret.ActionCreate).ParamNotes["driverOptions"].Description; strings.Contains(got, "none are sent") {
		t.Errorf("create driverOptions note still says none are sent: %q", got)
	}
}

func TestNextSteps(t *testing.T) {
	if s := spec(t, podmansecret.ActionList); len(s.NextSteps) != 1 || !strings.Contains(s.NextSteps[0], "pass its spec.name (not its id) as secretId to `podman_secret.update`") {
		t.Errorf("list next steps = %q", s.NextSteps)
	}
	if s := spec(t, podmansecret.ActionCreate); len(s.NextSteps) != 1 || !strings.Contains(s.NextSteps[0], "Secret=db-password,type=env,target=DB_PASSWORD") {
		t.Errorf("create next steps = %q", s.NextSteps)
	}
	if s := spec(t, podmansecret.ActionUpdate); len(s.NextSteps) != 1 || !strings.Contains(s.NextSteps[0], "restart its unit with `podman_quadlet.lifecycle` (action restart), which creates the container again") {
		t.Errorf("update next steps = %q", s.NextSteps)
	}
	if !slices.Contains(spec(t, podmansecret.ActionUpdate).RelatedActions, "podman_quadlet.lifecycle") {
		t.Errorf("update related actions lack podman_quadlet.lifecycle")
	}
	for _, id := range []string{podmansecret.ActionGet, podmansecret.ActionDelete} {
		if s := spec(t, id); len(s.NextSteps) != 0 || s.NoNextSteps == "" {
			t.Errorf("%s NextSteps=%q NoNextSteps=%q, want a reason for none", id, s.NextSteps, s.NoNextSteps)
		}
	}
}

// Served text (D47): printable ASCII without a semicolon.
func TestServedText_D47(t *testing.T) {
	for _, s := range podmansecret.Specs() {
		texts := append([]string{s.Usage}, s.NextSteps...)
		texts = append(texts, s.Aliases...)
		if s.ConfirmNote != nil {
			texts = append(texts, s.ConfirmNote.Text)
		}
		for _, p := range s.ParamNotes {
			texts = append(texts, p.Description)
		}
		for _, text := range texts {
			for _, r := range text {
				if r < 0x20 || r > 0x7e || r == ';' {
					t.Errorf("%s served text has %q: %q", s.ID, r, text)
					break
				}
			}
		}
	}
}
