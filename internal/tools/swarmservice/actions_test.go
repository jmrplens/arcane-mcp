// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package swarmservice_test

import (
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools/swarmservice"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// spec returns the swarm_service action id from the domain's own
// declarations.
func spec(t *testing.T, id string) toolutil.ActionSpec {
	t.Helper()
	for _, s := range swarmservice.Specs() {
		if s.ID == id {
			return s
		}
	}
	t.Fatalf("%s missing", id)
	return toolutil.ActionSpec{}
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

// TestUsage_ArcaneV321 holds the usage notes to what Arcane v3.2.1 does
// (backend/internal/swarm/children/services at v3.2.1, and the live
// probes recorded with the domain's notes): the swarm-services
// permissions, the manager check, swarmOperationTimeout, the refusals of
// create and update, the rollback swap, and the tasks Docker removes
// taking their containers and anonymous volumes. Each note stays D47 text.
func TestUsage_ArcaneV321(t *testing.T) {
	manager := "409 Swarm mode is not enabled"
	cases := []struct {
		id   string
		want []string
		not  []string
	}{
		{swarmservice.ActionList, []string{"swarm-services:list", manager, "swarmOperationTimeout", "replicated-job", "com.docker.stack.namespace", "(since Arcane v3.5.0) stackName"}, []string{"swarm:services"}},
		{swarmservice.ActionGet, []string{"swarm-services:read", manager, "left out when called by name", "replaced no task"}, nil},
		{swarmservice.ActionCreate, []string{"swarm-services:create", manager, "decoded case-sensitively", "image reference must be provided", "400 failed to parse service spec", "409"}, nil},
		{swarmservice.ActionUpdate, []string{"swarm-services:update", manager, "500 update out of sequence", "400 renaming services is not supported", "400 service mode change is not allowed (both 500 before Arcane v3.5.0)", "every duration field round-trips", "refused as invalid params before the call", "anonymous volumes", "left out or 0"}, []string{"fails with 422", "(required"}},
		{swarmservice.ActionRedeploy, []string{"swarm-services:update", manager, "swaps the two specs", "400 does not have a previous spec", "anonymous volumes", "docker service update --force", "drops the pinned digest", "saved registries", "answers 422 to force-update"}, []string{"swarm:services"}},
		{swarmservice.ActionScale, []string{"swarm-services:update", manager, "When the count goes down", "every call needs confirm=true", "anonymous volumes", "even an unchanged one", "refused with 400"}, []string{"No confirmation is asked"}},
		{swarmservice.ActionTasks, []string{"swarm-services:read", manager, "Since Arcane v3.4.2 error holds only Docker's error, empty for a task that has not failed", "name is <service>.<slot> (or <service>.<nodeId> for a global service)"}, []string{"name is empty", "status message"}},
		{swarmservice.ActionDelete, []string{"swarm-services:delete", manager, "anonymous volumes", "Named volumes, networks, configs and secrets stay"}, []string{"swarm:services"}},
		{swarmservice.ActionLogs, []string{"swarm-services:logs"}, nil},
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
		if r := d47(s.Usage); r >= 0 {
			t.Errorf("%s usage has %q, outside D47 text", c.id, r)
		}
	}
}

// TestParamNotes_ArcaneV321 holds the parameter notes v3.2.1 needs.
func TestParamNotes_ArcaneV321(t *testing.T) {
	cases := []struct{ id, param, want string }{
		{swarmservice.ActionUpdate, "version", "update out of sequence"},
		{swarmservice.ActionUpdate, "version", "Left out or 0"},
		{swarmservice.ActionRedeploy, "action", "force-update replaces every task"},
		{swarmservice.ActionUpdate, "spec", "refused"},
		{swarmservice.ActionUpdate, "spec.Name", "answers 400 with renaming services is not supported (500 before Arcane v3.5.0)"},
		{swarmservice.ActionUpdate, "spec.Mode", "answers 400 with service mode change is not allowed (500 before Arcane v3.5.0)"},
		{swarmservice.ActionList, "sort", "since Arcane v3.5.0, stackName"},
		{swarmservice.ActionTasks, "sort", "Since Arcane v3.5.0 also name, desiredState, and nodeName and currentState"},
		{swarmservice.ActionUpdate, "spec.Mode.Replicated.Replicas", "removes every task"},
		{swarmservice.ActionCreate, "spec", "one replica"},
		{swarmservice.ActionScale, "replicas", "anonymous volumes"},
	}
	for _, c := range cases {
		note := spec(t, c.id).ParamNotes[c.param].Description
		if !strings.Contains(note, c.want) {
			t.Errorf("%s %s note lacks %q: %s", c.id, c.param, c.want, note)
		}
	}
}

// TestDestructive_SwarmServiceActions: what replaces the spec, removes the
// service or may remove tasks asks for confirm (update, rollback, delete,
// and every scale, since a lower count removes tasks and the arguments
// cannot tell one), never a create or a read.
func TestDestructive_SwarmServiceActions(t *testing.T) {
	svc := map[string]any{"serviceId": "s"}
	cases := []struct {
		id   string
		args map[string]any
		want bool
	}{
		{swarmservice.ActionUpdate, map[string]any{"serviceId": "s", "version": 1, "spec": map[string]any{"Labels": map[string]any{}}}, true},
		{swarmservice.ActionRedeploy, map[string]any{"serviceId": "s", "action": "rollback"}, true},
		{swarmservice.ActionRedeploy, map[string]any{"serviceId": "s", "action": "force-update"}, true},
		{swarmservice.ActionScale, map[string]any{"serviceId": "s", "replicas": 0}, true},
		{swarmservice.ActionScale, map[string]any{"serviceId": "s", "replicas": 5}, true},
		{swarmservice.ActionDelete, svc, true},
		{swarmservice.ActionCreate, map[string]any{"spec": map[string]any{}}, false},
		{swarmservice.ActionList, map[string]any{}, false},
		{swarmservice.ActionGet, svc, false},
		{swarmservice.ActionTasks, svc, false},
		{swarmservice.ActionLogs, svc, false},
	}
	for _, c := range cases {
		s := spec(t, c.id)
		if got := s.Destructive && s.DestructiveFor(c.args); got != c.want {
			t.Errorf("%s %v destructive = %v, want %v", c.id, c.args, got, c.want)
		}
		if s.ConditionallyDestructive() {
			t.Errorf("%s should not depend on its arguments", c.id)
		}
	}
	if s := spec(t, swarmservice.ActionLogs); s.Mutating {
		t.Error("swarm_service.logs should not be mutating")
	}
}

// TestConfirmNotes: each destructive action carries the note the user
// reads before approving, and every note is D47 text.
func TestConfirmNotes(t *testing.T) {
	svc := map[string]any{"serviceId": "s"}
	cases := []struct {
		id   string
		args map[string]any
		want string
	}{
		{swarmservice.ActionUpdate, svc, "whatever spec leaves out is dropped"},
		{swarmservice.ActionRedeploy, map[string]any{"serviceId": "s", "action": "rollback"}, "rollback puts back the spec before the last update"},
		{swarmservice.ActionRedeploy, map[string]any{"serviceId": "s", "action": "force-update"}, "force-update replaces every task on the newest image"},
		// A replaced task is shut down and kept as task history (checked
		// live on Arcane v3.3.1), unlike a removed one.
		{swarmservice.ActionRedeploy, map[string]any{"serviceId": "s", "action": "rollback"}, "The old containers stop and stay as task history"},
		{swarmservice.ActionUpdate, svc, "the old containers stop and stay as task history"},
		{swarmservice.ActionScale, map[string]any{"serviceId": "s", "replicas": 0}, "Raising the count, or keeping it, removes nothing."},
		{swarmservice.ActionScale, map[string]any{"serviceId": "s", "replicas": 5}, "A count below the current one makes Docker remove the surplus tasks"},
		{swarmservice.ActionDelete, svc, "Named volumes, networks, configs and secrets stay"},
		{swarmservice.ActionCreate, map[string]any{"spec": map[string]any{}}, ""},
	}
	for _, c := range cases {
		s := spec(t, c.id)
		note := s.ConfirmNoteFor(c.args)
		if c.want == "" {
			if note != "" {
				t.Errorf("%s note = %q, want none", c.id, note)
			}
			continue
		}
		if !strings.Contains(note, c.want) {
			t.Errorf("%s note = %q, want %q", c.id, note, c.want)
		}
		if !strings.Contains(note, "anonymous volumes") {
			t.Errorf("%s note does not say the anonymous volumes go: %q", c.id, note)
		}
		if (c.id == swarmservice.ActionUpdate || c.id == swarmservice.ActionRedeploy) && !strings.Contains(note, "a lower replica count removes the surplus tasks") {
			t.Errorf("%s note does not say a lower count removes tasks: %q", c.id, note)
		}
		if r := d47(note); r >= 0 {
			t.Errorf("%s note has %q, outside D47 text", c.id, r)
		}
	}
}
