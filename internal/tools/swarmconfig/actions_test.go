// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package swarmconfig_test

import (
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools/swarmconfig"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// spec returns the swarm_config action id from the domain's own declarations.
func spec(t *testing.T, id string) *toolutil.ActionSpec {
	t.Helper()
	for _, s := range swarmconfig.Specs() {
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

// TestDestructive_SwarmConfigActions: only delete needs confirmation, on
// every call. update replaces only the labels, which stay readable from
// get and list before the call (as swarm_node's and swarm_secret's label
// updates), and create adds a config without touching another.
func TestDestructive_SwarmConfigActions(t *testing.T) {
	id := map[string]any{"configId": "c"}
	cases := []struct {
		id   string
		args map[string]any
		want bool
	}{
		{swarmconfig.ActionDelete, id, true},
		{swarmconfig.ActionUpdate, map[string]any{"configId": "c", "labels": map[string]any{}, "version": 0}, false},
		{swarmconfig.ActionCreate, map[string]any{"spec": map[string]any{"Name": "n", "Labels": map[string]any{}}}, false},
		{swarmconfig.ActionGet, id, false},
		{swarmconfig.ActionList, map[string]any{}, false},
	}
	for _, c := range cases {
		if got := spec(t, c.id).DestructiveFor(c.args); got != c.want {
			t.Errorf("%s %v destructive = %v, want %v", c.id, c.args, got, c.want)
		}
	}
	if spec(t, swarmconfig.ActionDelete).ConditionallyDestructive() {
		t.Errorf("%s should be destructive on every call", swarmconfig.ActionDelete)
	}
}

// TestConfirmNotes: the delete note says the content goes with the config,
// and no other action carries one.
func TestConfirmNotes(t *testing.T) {
	note := spec(t, swarmconfig.ActionDelete).ConfirmNoteFor(map[string]any{"configId": "c"})
	for _, w := range []string{"leave the swarm for good", "Docker keeps no copy", "swarm_config.get"} {
		if !strings.Contains(note, w) {
			t.Errorf("delete note lacks %q: %q", w, note)
		}
	}
	for _, id := range []string{swarmconfig.ActionCreate, swarmconfig.ActionUpdate, swarmconfig.ActionGet, swarmconfig.ActionList} {
		if s := spec(t, id); s.ConfirmNote != nil {
			t.Errorf("%s has a confirm note: %q", id, s.ConfirmNote.Text)
		}
	}
}

// TestUsage_ArcaneV321 holds the usage notes to what Arcane v3.2.1 does
// (backend/internal/swarm/children/configs/handler.go and service.go,
// internal/swarm/handler.go:264-293, types/swarm.go:25-48) and Docker
// behind it (daemon/cluster/helpers.go getConfig, swarmkit
// manager/controlapi/config.go), checked live on the estate, and away from
// what v2 said: the v2 permission names, keys silently ignored, a 500 for
// bad base64, and old tasks holding a config.
func TestUsage_ArcaneV321(t *testing.T) {
	cases := []struct {
		id   string
		want []string
		not  []string
	}{
		{swarmconfig.ActionList, []string{"limit default 20", "Data as base64", "grandTotalItems counts every config before search", "named <stack>_<key> plus a hash unless the stack file names them", "labeled com.docker.stack.namespace=<stack>", "409 Swarm mode is not enabled", "403 Swarm manager access required", "swarmOperationTimeout"}, []string{"swarm:read"}},
		{swarmconfig.ActionGet, []string{"the exact name or a unique ID prefix", "unknown answers 404", "ambiguous prefix 400", "409 Swarm mode is not enabled"}, nil},
		{swarmconfig.ActionCreate, []string{"Labels, Templating}, the last two optional (an Arcane older than v3.5.0 requires Labels, {} for none)", "(409)", "64 characters of [a-zA-Z0-9-_.]", "1024000 bytes", "immutable apart from their labels", "swarm_secret.create"}, []string{"swarm:configs", "Docker refuses empty data,", "for none, required"}},
		{swarmconfig.ActionUpdate, []string{"the field is required", "Docker allows only label changes", "0 uses the one Arcane reads", "stale or ahead", "500 Failed to update swarm config", "new version.Index"}, []string{"swarm:configs"}},
		{swarmconfig.ActionDelete, []string{"400 config is in use by the following service", "whatever its replica count", "swarm_stack.down or swarm_stack.delete"}, []string{"swarm:configs", "old tasks"}},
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

// TestParamNotes_ArcaneV321 holds the parameter notes v3.2.1 needs: Labels
// optional since v3.5.0, unknown keys checked by this server before the call, padded base64
// refused with 422, the golang templating driver, and the version check.
func TestParamNotes_ArcaneV321(t *testing.T) {
	cases := []struct {
		id, param string
		want      []string
		not       []string
	}{
		{swarmconfig.ActionCreate, "spec", []string{"Labels and Templating are optional", "refused before the call is sent", "400 config spec name is required", "answers 422"}, []string{"silently ignored", "500", "Labels is required"}},
		{swarmconfig.ActionCreate, "spec.Data", []string{"padding", "refused with 422", "1024000 bytes"}, nil},
		{swarmconfig.ActionCreate, "spec.Labels", []string{"Leave it out for none, or send {} to an Arcane older than v3.5.0"}, []string{"Required"}},
		{swarmconfig.ActionCreate, "spec.Name", []string{"64 characters", "ConfigName"}, nil},
		{swarmconfig.ActionCreate, "spec.Templating.Name", []string{"golang is the only one Docker renders", "unrecognized template type"}, nil},
		{swarmconfig.ActionCreate, "spec.Templating.Options", []string{"reads none"}, nil},
		{swarmconfig.ActionUpdate, "labels", []string{"replaces spec.Labels as a whole", "null is refused"}, nil},
		{swarmconfig.ActionUpdate, "version", []string{"Docker refuses any other index", "bare 500", "skips that check"}, []string{"stale index."}},
		{swarmconfig.ActionList, "limit", []string{"0 or -1 returns every config"}, nil},
		{swarmconfig.ActionList, "sort", []string{"Ties fall back to name ascending"}, nil},
	}
	for _, c := range cases {
		note := spec(t, c.id).ParamNotes[c.param].Description
		for _, w := range c.want {
			if !strings.Contains(note, w) {
				t.Errorf("%s %s note lacks %q: %s", c.id, c.param, w, note)
			}
		}
		for _, n := range c.not {
			if strings.Contains(note, n) {
				t.Errorf("%s %s note still says %q", c.id, c.param, n)
			}
		}
	}
	for _, id := range []string{swarmconfig.ActionGet, swarmconfig.ActionUpdate, swarmconfig.ActionDelete} {
		if note := spec(t, id).ParamNotes["configId"].Description; !strings.Contains(note, "unique prefix of the ID") || !strings.Contains(note, "`swarm_config.list`") {
			t.Errorf("%s configId note = %q", id, note)
		}
	}
}

// TestServedText_D47: every text the overlay writes is printable ASCII
// without a semicolon.
func TestServedText_D47(t *testing.T) {
	for _, s := range swarmconfig.Specs() {
		texts := []string{s.Usage, s.NoNextSteps}
		texts = append(texts, s.NextSteps...)
		for _, n := range s.ParamNotes {
			texts = append(texts, n.Description)
		}
		if s.ConfirmNote != nil {
			texts = append(texts, s.ConfirmNote.Text)
		}
		for _, text := range texts {
			if r := d47(text); r >= 0 {
				t.Errorf("%s has %q outside D47 text in %q", s.ID, r, text)
			}
		}
	}
}
