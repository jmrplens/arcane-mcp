// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package swarmsecret_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools/swarmsecret"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

func spec(t *testing.T, id string) *toolutil.ActionSpec {
	t.Helper()
	for _, s := range swarmsecret.Specs() {
		if s.ID == id {
			return &s
		}
	}
	t.Fatalf("%s not declared", id)
	return nil
}

// Only delete asks for confirmation, whatever the arguments: update
// replaces labels that stay readable from swarm_secret.get (D10), and
// create refuses a name already in use instead of replacing it.
func TestDestructive_SwarmSecretActions(t *testing.T) {
	cases := []struct {
		id                    string
		mutating, destructive bool
		args                  map[string]any
	}{
		{swarmsecret.ActionList, false, false, map[string]any{"search": "db_", "limit": -1}},
		{swarmsecret.ActionGet, false, false, map[string]any{"secretId": "web_db_password"}},
		{swarmsecret.ActionCreate, true, false, map[string]any{"spec": map[string]any{"Name": "web_db_password", "Data": "eA==", "Labels": map[string]any{}}}},
		{swarmsecret.ActionUpdate, true, false, map[string]any{"secretId": "web_db_password", "labels": map[string]any{}, "version": 0}},
		{swarmsecret.ActionDelete, true, true, map[string]any{"secretId": "web_db_password"}},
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

// The delete's refusal without confirm carries its note, and no other
// action has one.
func TestConfirmNotes(t *testing.T) {
	note := spec(t, swarmsecret.ActionDelete).ConfirmNoteFor(map[string]any{"secretId": "web_db_password"})
	if !strings.Contains(note, "Docker never returns its value, so it can only be created again from a copy kept elsewhere") {
		t.Errorf("delete confirm note = %q", note)
	}
	for _, id := range []string{swarmsecret.ActionList, swarmsecret.ActionGet, swarmsecret.ActionCreate, swarmsecret.ActionUpdate} {
		if n := spec(t, id).ConfirmNote; n != nil {
			t.Errorf("%s has a confirm note %q", id, n.Text)
		}
	}
}

// The sentences that hold what Arcane v3.2.1 does (children/secrets
// handler.go and service.go, internal/swarm mapSwarmServiceError and
// ensureSwarmManager, swarmkit controlapi secret.go, and what the live
// estate answered), and none of the claims they replaced.
func TestUsage_ArcaneV321(t *testing.T) {
	want := map[string][]string{
		swarmsecret.ActionList: {
			"spec (Name, Labels, and Driver or Templating when the secret has one)",
			"The value is never included: Docker does not return it.",
			"Arcane answers 409 Swarm mode is not enabled elsewhere, and 403 Swarm manager access required on a worker",
			"pagination.totalItems counts the secrets search matched, grandTotalItems every secret",
			"carry the label com.docker.stack.namespace",
			"Needs swarm-secrets:list.",
		},
		swarmsecret.ActionGet: {
			"Docker never returns the value (spec.Data)",
			"version.Index is what swarm_secret.update takes as version",
			"An unknown secret gives 404 Swarm secret not found.",
			"Needs swarm-secrets:read.",
		},
		swarmsecret.ActionCreate: {
			"optionally Labels (an Arcane older than v3.5.0 requires it, {} for none)",
			"A name already in use gives 409.",
			"create a secret under a new name, point the services at it (swarm_service.update) and delete the old one",
			"Needs swarm-secrets:create.",
		},
		swarmsecret.ActionUpdate: {
			"a label left out of it is removed, and {} removes them all",
			"Name, value, Driver and Templating stay as they are",
			"or 0 to let Arcane read the current one just before the update",
			"Any other index that is not the current one fails with only 500 Failed to update swarm secret.",
			"Needs swarm-secrets:update.",
		},
		swarmsecret.ActionDelete: {
			"Docker refuses with 400 while any service references it, naming the services",
			"the secret can be deleted right after",
			"An unknown secret gives 404 Swarm secret not found.",
			"Needs swarm-secrets:delete.",
		},
	}
	// v2 permission names, a 500 for bad base64, a refusal that names
	// Docker for a stale version, and tasks holding the secret after the
	// service let go of it.
	gone := []string{"which is required ({} for none)", "swarm:secrets", "swarm:read", "HTTP 500", "a stale version is refused by Docker", "old tasks may take a moment"}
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
		{swarmsecret.ActionList, "sort", "Ties are broken by name, ascending whatever the order"},
		{swarmsecret.ActionList, "order", "any other value, DESC included, sorts ascending"},
		{swarmsecret.ActionList, "limit", "0 or -1 returns every secret, and a value below -1 falls back to 20"},
		{swarmsecret.ActionList, "start", "it is ignored when limit is 0 or -1"},
		{swarmsecret.ActionGet, "secretId", "Docker also takes a unique prefix of the ID or the exact name, but not part of a name"},
		{swarmsecret.ActionCreate, "spec", "the input schema refuses any other key, a lowercase name included"},
		{swarmsecret.ActionCreate, "spec", "Without a Name Arcane answers 400 secret spec name is required"},
		{swarmsecret.ActionCreate, "spec.Name", "up to 64 letters, digits, hyphens, underscores or dots, starting and ending with a letter or digit"},
		{swarmsecret.ActionCreate, "spec.Data", "from 1 to 511999 bytes once decoded"},
		{swarmsecret.ActionCreate, "spec.Data", "Arcane answers 422 for anything that is not padded base64"},
		{swarmsecret.ActionCreate, "spec.Labels", "Leave it out for none, or pass {} to an Arcane older than v3.5.0"},
		{swarmsecret.ActionCreate, "spec.Driver", "The plugin must be installed on the manager"},
		{swarmsecret.ActionCreate, "spec.Driver.Name", "another name is accepted here but makes every task that uses the secret fail"},
		{swarmsecret.ActionCreate, "spec.Templating", "a Go template that Docker expands for each task"},
		{swarmsecret.ActionUpdate, "labels", "keep them, or the stack no longer finds the secret to remove it"},
		{swarmsecret.ActionUpdate, "version", "0 makes Arcane read the current index just before the update"},
	}
	for _, c := range cases {
		if got := spec(t, c.id).ParamNotes[c.param].Description; !strings.Contains(got, c.want) {
			t.Errorf("%s %s note %q lacks %q", c.id, c.param, got, c.want)
		}
	}
	if got := spec(t, swarmsecret.ActionCreate).ParamNotes["spec"].Description; strings.Contains(got, "is ignored") {
		t.Errorf("create spec note still says a lowercase key is ignored: %q", got)
	}
}

func TestNextSteps(t *testing.T) {
	list := spec(t, swarmsecret.ActionList)
	if len(list.NextSteps) != 2 || !strings.Contains(list.NextSteps[1], "UID, GID and Mode (0, 0 and 292, which is 0444") {
		t.Errorf("list next steps = %q", list.NextSteps)
	}
	if !slices.Contains(spec(t, swarmsecret.ActionGet).RelatedActions, swarmsecret.ActionUpdate) {
		t.Errorf("get related actions lack %s", swarmsecret.ActionUpdate)
	}
	for _, id := range []string{swarmsecret.ActionUpdate, swarmsecret.ActionDelete} {
		if s := spec(t, id); len(s.NextSteps) != 0 || s.NoNextSteps == "" {
			t.Errorf("%s NextSteps=%q NoNextSteps=%q, want a reason for none", id, s.NextSteps, s.NoNextSteps)
		}
	}
}

// Served text (D47): printable ASCII without a semicolon.
func TestServedText_D47(t *testing.T) {
	for _, s := range swarmsecret.Specs() {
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
