// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package variable_test

import (
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools/variable"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// spec returns the variable action id from the domain's own declarations.
func spec(t *testing.T, id string) *toolutil.ActionSpec {
	t.Helper()
	for _, s := range variable.Specs() {
		if s.ID == id {
			return &s
		}
	}
	t.Fatalf("%s not declared", id)
	return nil
}

// d47 reports the first rune of s outside D47 text (printable ASCII, no
// semicolon), or -1.
func d47(s string) rune {
	for _, r := range s {
		if r < 0x20 || r > 0x7e || r == ';' {
			return r
		}
	}
	return -1
}

// TestDestructive_VariableActions: delete needs confirmation on every call
// (the variable and a secret's value are gone), update only when it sends
// value (on a secret variable it replaces a value no action reads back, and
// the arguments cannot tell a secret, D10), and the others never: create
// adds, sync rewrites each .env.global from the variables the manager
// keeps, and the reads change nothing.
func TestDestructive_VariableActions(t *testing.T) {
	cases := []struct {
		id   string
		args map[string]any
		want bool
	}{
		{variable.ActionDelete, map[string]any{"id": "v"}, true},
		{variable.ActionUpdate, map[string]any{"id": "v", "value": "x"}, true},
		{variable.ActionUpdate, map[string]any{"id": "v", "value": ""}, true},
		{variable.ActionUpdate, map[string]any{"id": "v", "value": nil}, true},
		{variable.ActionUpdate, map[string]any{"id": "v", "value": "x", "isSecret": false}, true},
		{variable.ActionUpdate, map[string]any{"id": "v", "isSecret": true}, false},
		{variable.ActionUpdate, map[string]any{"id": "v", "key": "K", "allEnvironments": true}, false},
		{variable.ActionUpdate, map[string]any{"id": "v", "environmentIds": []any{"0"}, "allEnvironments": false, "injectIntoContainers": true}, false},
		{variable.ActionCreate, map[string]any{"key": "K", "value": "x", "isSecret": true, "allEnvironments": true}, false},
		{variable.ActionSync, map[string]any{}, false},
		{variable.ActionSyncStatus, map[string]any{}, false},
		{variable.ActionList, map[string]any{}, false},
		// Providers (Arcane v3.4.0): an update asks when it can drop or
		// replace a credential nobody can read back, or change who gets
		// the values.
		{variable.ActionProviderDelete, map[string]any{"id": "p"}, true},
		{variable.ActionProviderUpdate, map[string]any{"id": "p", "credentials": map[string]any{"token": "t"}}, true},
		{variable.ActionProviderUpdate, map[string]any{"id": "p", "credentials": map[string]any{}}, true},
		{variable.ActionProviderUpdate, map[string]any{"id": "p", "presetId": "doppler"}, true},
		{variable.ActionProviderUpdate, map[string]any{"id": "p", "definition": "version: 1"}, true},
		{variable.ActionProviderUpdate, map[string]any{"id": "p", "inputs": map[string]any{"mount": "kv"}}, true},
		{variable.ActionProviderUpdate, map[string]any{"id": "p", "enabled": true}, true},
		{variable.ActionProviderUpdate, map[string]any{"id": "p", "allEnvironments": true}, true},
		{variable.ActionProviderUpdate, map[string]any{"id": "p", "environmentIds": []any{"0"}}, true},
		{variable.ActionProviderUpdate, map[string]any{"id": "p", "path": "a/b"}, true},
		{variable.ActionProviderUpdate, map[string]any{"id": "p", "path": ""}, true},
		{variable.ActionProviderUpdate, map[string]any{"id": "p", "keyPrefix": "X_"}, true},
		// Turning the injection off takes the variables out of every
		// container at the next deploy. Turning it on, or leaving it as it
		// is, takes nothing away.
		{variable.ActionProviderUpdate, map[string]any{"id": "p", "injectIntoContainers": false}, true},
		{variable.ActionProviderUpdate, map[string]any{"id": "p", "name": "n", "injectIntoContainers": false}, true},
		{variable.ActionProviderUpdate, map[string]any{"id": "p", "name": "n", "injectIntoContainers": true}, false},
		{variable.ActionProviderUpdate, map[string]any{"id": "p", "name": "n"}, false},
		{variable.ActionProviderCreate, map[string]any{"name": "n", "presetId": "doppler", "credentials": map[string]any{"token": "t"}, "allEnvironments": true}, false},
		{variable.ActionProviderTest, map[string]any{"id": "p"}, false},
		{variable.ActionProviderRefresh, map[string]any{"id": "p"}, false},
	}
	for _, c := range cases {
		if got := spec(t, c.id).DestructiveFor(c.args); got != c.want {
			t.Errorf("%s %v destructive = %v, want %v", c.id, c.args, got, c.want)
		}
	}
	if spec(t, variable.ActionDelete).ConditionallyDestructive() {
		t.Errorf("%s should be destructive on every call", variable.ActionDelete)
	}
	if !spec(t, variable.ActionUpdate).ConditionallyDestructive() {
		t.Errorf("%s should be destructive only with value", variable.ActionUpdate)
	}
	for _, id := range []string{variable.ActionCreate, variable.ActionSync} {
		if s := spec(t, id); s.Destructive || !s.Mutating {
			t.Errorf("%s destructive = %v, mutating = %v, want a plain write", id, s.Destructive, s.Mutating)
		}
	}
}

// TestConfirmNotes: update's note says the value is replaced and that a
// secret's old value cannot be read back, shown only when value is sent,
// and no other action carries a note.
func TestConfirmNotes(t *testing.T) {
	note := spec(t, variable.ActionUpdate).ConfirmNoteFor(map[string]any{"id": "v", "value": "x"})
	for _, w := range []string{"replaces the stored one", "secret variable no action can read the old value back", "readable one shows its old value in variable.list"} {
		if !strings.Contains(note, w) {
			t.Errorf("update note lacks %q: %q", w, note)
		}
	}
	if plain := spec(t, variable.ActionUpdate).ConfirmNoteFor(map[string]any{"id": "v", "isSecret": true}); plain != "" {
		t.Errorf("update without value shows a confirm note: %q", plain)
	}
	note = spec(t, variable.ActionProviderUpdate).ConfirmNoteFor(map[string]any{"id": "p", "inputs": map[string]any{}})
	for _, w := range []string{"Stored credentials cannot be read back", "drops all that are not sent", "stop getting the provider's values at their next deploy", "a new keyPrefix renames every variable"} {
		if !strings.Contains(note, w) {
			t.Errorf("provider_update note lacks %q: %q", w, note)
		}
	}
	for _, args := range []map[string]any{{"id": "p", "name": "n"}, {"id": "p", "injectIntoContainers": true}} {
		if plain := spec(t, variable.ActionProviderUpdate).ConfirmNoteFor(args); plain != "" {
			t.Errorf("provider_update %v shows a confirm note: %q", args, plain)
		}
	}
	const uninjected = "With injectIntoContainers=false its variables also leave the environment of every service and job at their next deploy"
	if note = spec(t, variable.ActionProviderUpdate).ConfirmNoteFor(map[string]any{"id": "p", "injectIntoContainers": false}); !strings.Contains(note, uninjected) {
		t.Errorf("the note of injectIntoContainers=false lacks %q: %q", uninjected, note)
	}
	// Null never reaches Arcane: the schema takes a boolean only.
	if err := spec(t, variable.ActionProviderUpdate).ValidateArgs(map[string]any{"id": "p", "injectIntoContainers": nil}); err == nil {
		t.Error("injectIntoContainers=null passed validation")
	}
	// The reads, and validate, which only parses, change nothing. test
	// stores nothing but sends credentials out or runs an image.
	for id, mutating := range map[string]bool{
		variable.ActionProviderList: false, variable.ActionProviderGet: false, variable.ActionProviderPresets: false,
		variable.ActionProviderValidate: false, variable.ActionProviderTest: true, variable.ActionProviderRefresh: true,
	} {
		if got := spec(t, id).Mutating; got != mutating {
			t.Errorf("%s mutating = %v, want %v", id, got, mutating)
		}
	}
	for _, id := range []string{variable.ActionCreate, variable.ActionDelete, variable.ActionList, variable.ActionSync, variable.ActionSyncStatus} {
		if s := spec(t, id); s.ConfirmNote != nil {
			t.Errorf("%s has a confirm note: %q", id, s.ConfirmNote.Text)
		}
	}
}

// TestUsage_ArcaneV321 holds the usage notes to what Arcane v3.2.1 does
// (backend/internal/variable handler.go, service.go and module.go, the
// tunnel readiness of pkg/agent/lease.go, ForgetSyncState in
// internal/environment) and away from what the v2.17 text said: list under
// variables:read, a pending status only for edge environments, a sequential
// sync, and nothing on injectIntoContainers.
func TestUsage_ArcaneV321(t *testing.T) {
	cases := []struct {
		id   string
		want []string
		not  []string
	}{
		{variable.ActionList, []string{"oldest first and not paginated", "injectIntoContainers", "value", "reads as an empty string", "imported from a remote environment", "Needs variables:list"}, []string{"variables:read"}},
		{variable.ActionCreate, []string{"required in practice", "one of the two is required", "unknown environment fails with 400", "409", "the scoped one wins there", "only substituted into Compose files", "injectIntoContainers=true", "unless the service sets that key itself", "since Arcane v3.4.2 the hosts keep it in memory only", "older managers, and agents older than v3.4.0, write it there in plain text", "pending in syncResults", "project.deploy", "Needs variables:create"}, nil},
		{variable.ActionUpdate, []string{"Only the fields sent change", "null counts as sent", "ignored while the variable applies to all environments", "isSecret=false on a secret needs a new value", "injectIntoContainers", "409", "404", "needs confirm=true", "Needs variables:update"}, nil},
		{variable.ActionDelete, []string{"Permanently deletes", "404", "Returns syncResults only", "Needs variables:delete"}, nil},
		{variable.ActionSync, []string{"all in parallel", "up to 15 s for an agent's tunnel and 15 s for its push", "resending even when nothing changed", "rewritten as a whole", "hand edits to that file are lost", "except keys the manager already defines for it", "tunnel was not ready", "Needs variables:sync"}, []string{"edge environment", "up to 15 s per environment"}},
		{variable.ActionSyncStatus, []string{"Read-only", "sorted by environmentId", "held only in memory", "environment.sync", "tunnel was not ready", "Needs variables:read"}, nil},
	}
	for _, c := range cases {
		s := spec(t, c.id)
		for _, w := range c.want {
			if !strings.Contains(s.Usage, w) {
				t.Errorf("%s usage lacks %q: %s", c.id, w, s.Usage)
			}
		}
		for _, n := range c.not {
			if strings.Contains(s.Usage, n) {
				t.Errorf("%s usage still says %q", c.id, n)
			}
		}
	}
}

// TestProviderTexts_ArcaneV341 holds the provider texts to when Arcane reads
// the source (children/provider/service.go at v3.4.1: Update returns the
// stored row when sameFetch holds, scopedEntries uses the last values while
// there are any, ValidateValues refuses a missing credential before
// anything is saved) and the refresh job to the release that added it.
func TestProviderTexts_ArcaneV341(t *testing.T) {
	update := spec(t, variable.ActionProviderUpdate)
	cases := []struct {
		name, text string
		want       []string
		not        []string
	}{
		{"update usage", update.Usage, []string{"reads an enabled provider again only when its preset, definition, inputs, credentials, path or keyPrefix changed", "are those of an earlier read", "fails with 400 and saves nothing", "except one that sends only name, or injectIntoContainers=true", "Sending injectIntoContainers=false asks too"}, []string{"Arcane then reads the provider again"}},
		{"update next steps", strings.Join(update.NextSteps, "\n"), []string{"lastError is from an earlier read", "`variable.provider_refresh`"}, []string{"credentialKeys", "missing from the keys"}},
		{"list usage", spec(t, variable.ActionProviderList).Usage, []string{"while Arcane holds no values of an enabled provider", "the last values stay in use"}, []string{"cannot be read, deploys there fail"}},
		{"refresh usage", spec(t, variable.ActionProviderRefresh).Usage, []string{"provider-refresh job (since Arcane v3.4.1", "the last values stay in use", "A disabled provider is read too", "Needs Arcane v3.4.0 or later", "once a source that could not be read answers again", "deploys in scope that were refused work again"}, nil},
		// The way out when the source, not the settings, was at fault:
		// a deploy only reads the recorded list (RequireRuntimeGlobalEnv),
		// and an update whose sameFetch holds leaves scopedEntries to the
		// failure it keeps for fetchRetryDelay.
		{"create after an outage", strings.Join(spec(t, variable.ActionProviderCreate).NextSteps, "\n"), []string{"call `variable.provider_refresh` once it answers again", "neither a deploy nor an update without changes"}, nil},
		{"list after an outage", strings.Join(spec(t, variable.ActionProviderList).NextSteps, "\n"), []string{"`variable.provider_refresh` reads it", "neither a deploy nor an update without changes"}, nil},
		{"update after an outage", update.Usage, []string{"variable.provider_refresh reads it at once, while this action with no changed setting does not", "only when it holds none and no read failed in the last 2 minutes"}, nil},
		// Measured on the estate (TestVariableProviderV3).
		{"update drops an optional credential", update.Usage, []string{"is lost without an error", "every deploy in scope fails until a read works", "brings back the values Arcane last read from it"}, nil},
		{"create usage", spec(t, variable.ActionProviderCreate).Usage, []string{"never written to .env.global", "The manager reads the source, whatever the scope", "redirect to another host"}, []string{"become global variables", "Arcane refuses an HTTP provider"}},
		{"list precedence", spec(t, variable.ActionProviderList).Usage, []string{"a global variable wins over any provider", "scoped to the environment over one for all of them", "secret provider values are not loaded"}, nil},
		{"test usage", spec(t, variable.ActionProviderTest).Usage, []string{"Only text, numbers and booleans become variables", "success false", "fail with 400"}, nil},
	}
	for _, c := range cases {
		for _, w := range c.want {
			if !strings.Contains(c.text, w) {
				t.Errorf("%s lacks %q: %s", c.name, w, c.text)
			}
		}
		for _, n := range c.not {
			if strings.Contains(c.text, n) {
				t.Errorf("%s still says %q", c.name, n)
			}
		}
	}
}

// TestVariableTexts_ProviderLayer holds the older variable texts to Arcane
// v3.4.1, where not every value a project gets is stored here or reaches
// .env.global (#4861): provider values are a layer under the global
// variables, kept in memory.
func TestVariableTexts_ProviderLayer(t *testing.T) {
	cases := []struct {
		id   string
		want []string
		not  []string
	}{
		{variable.ActionList, []string{"are not in this list", "without being written to .env.global", "wins over a provider's of the same key"}, []string{"Lists every global variable of the manager (the values"}},
		{variable.ActionCreate, []string{"variable.provider_create", "it would win over the provider's"}, nil},
		{variable.ActionDelete, []string{"then from a provider that gives it"}, nil},
		{variable.ActionSync, []string{"the values of the providers in scope included", "and since Arcane v3.4.2 secret variables, are only kept in the memory", "source is not read again, unless Arcane holds no values of it and no read of it failed in the last 2 minutes (such a read can take up to 2 minutes more)", "To read it now, use variable.provider_refresh"}, nil},
		{variable.ActionSyncStatus, []string{"not that every provider could be read", "since Arcane v3.4.1 one runs as soon as the agent connects again"}, nil},
	}
	for _, c := range cases {
		usage := spec(t, c.id).Usage
		for _, w := range c.want {
			if !strings.Contains(usage, w) {
				t.Errorf("%s usage lacks %q: %s", c.id, w, usage)
			}
		}
		for _, n := range c.not {
			if strings.Contains(usage, n) {
				t.Errorf("%s usage still says %q", c.id, n)
			}
		}
	}
}

// TestUsage_BuiltinVariables: list and create say which two variables Arcane
// v3.5.0 gives every Compose file without a row of its own (#5475), and
// whether list shows them or a created one replaces them.
func TestUsage_BuiltinVariables(t *testing.T) {
	for id, own := range map[string]string{
		variable.ActionList:   "This list does not show them",
		variable.ActionCreate: "A variable created here with one of those keys wins over it",
	} {
		usage := spec(t, id).Usage
		for _, w := range []string{
			"Since Arcane v3.5.0", "${ARCANE_AGENT_NAME}, the environment's name", "${ARCANE_AGENT_IP}",
			"the address the agent's connection to the manager comes from (agentHost.publicIp in `environment.get`)", "behind NAT, a proxy or a Docker bridge is not the host's own",
			"on the manager's own environment the address its Docker host's name resolves to", "stays unset when Arcane finds none", "never added to a container's environment by themselves",
			"an agent older than v3.5.0 does not get them", own,
		} {
			if !strings.Contains(usage, w) {
				t.Errorf("%s usage lacks %q: %s", id, w, usage)
			}
		}
	}
}

// TestParamNotes_ArcaneV321 holds the parameter notes v3.2.1 needs:
// injectIntoContainers on create and update (false by default, substitution
// only), the key required in practice, value needing confirmation on
// update, and null counting as an empty scope list.
func TestParamNotes_ArcaneV321(t *testing.T) {
	cases := []struct {
		id, param string
		want      []string
	}{
		{variable.ActionCreate, "injectIntoContainers", []string{"container environment", "unless the service sets that key itself", "only substituted", "Defaults to false"}},
		{variable.ActionUpdate, "injectIntoContainers", []string{"container environment", "Omit it to keep the current setting"}},
		{variable.ActionCreate, "key", []string{"Required in practice", "409"}},
		{variable.ActionCreate, "value", []string{"holds an empty string", "keeps it decrypted in memory only", "refuses deploys until its first sync"}},
		{variable.ActionUpdate, "value", []string{"needs confirm=true", "Omit it to keep the current value"}},
		{variable.ActionUpdate, "environmentIds", []string{"Replaces the whole list", "an empty list or null fails with 400"}},
		{variable.ActionUpdate, "isSecret", []string{"requires a new value (400 otherwise)"}},
		{variable.ActionUpdate, "id", []string{"`variable.list`", "404"}},
		{variable.ActionDelete, "id", []string{"`variable.list`", "404"}},
	}
	for _, c := range cases {
		note, ok := spec(t, c.id).ParamNotes[c.param]
		if !ok {
			t.Errorf("%s has no note on %s", c.id, c.param)
			continue
		}
		for _, w := range c.want {
			if !strings.Contains(note.Description, w) {
				t.Errorf("%s %s lacks %q: %s", c.id, c.param, w, note.Description)
			}
		}
	}
}

// TestServedText_D47 holds every text the overlay serves (usage, aliases,
// confirm notes, parameter notes, next steps) to printable ASCII without a
// semicolon.
func TestServedText_D47(t *testing.T) {
	for _, s := range variable.Specs() {
		texts := append([]string{s.Usage, s.NoNextSteps}, s.Aliases...)
		texts = append(texts, s.NextSteps...)
		if s.ConfirmNote != nil {
			texts = append(texts, s.ConfirmNote.Text)
		}
		for _, n := range s.ParamNotes {
			texts = append(texts, n.Description, n.ExternalID)
		}
		for _, text := range texts {
			if r := d47(text); r != -1 {
				t.Errorf("%s serves %q outside D47 in %q", s.ID, r, text)
			}
		}
	}
}
