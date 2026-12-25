// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package swarmnode_test

import (
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools/swarmnode"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// spec returns the swarm_node action id from the domain's own declarations.
func spec(t *testing.T, id string) *toolutil.ActionSpec {
	t.Helper()
	for _, s := range swarmnode.Specs() {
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

// TestDestructive_SwarmNodeActions: which calls need confirmation in Arcane
// v3.2.1. delete, agent_binding_delete and agent_deployment_delete always
// (the last deletes an environment). agent_binding_set always: body.rebind
// clears other bindings and body.replaceDeployment deletes an environment,
// and a condition cannot reach into body. role_change only to demote, and
// update only for availability drain or role worker (labels stay readable
// from get, as swarm_config's and swarm_secret's do). agent_deployment_create
// replaces only an enrollment token (enrolled agents keep theirs),
// agents_reconcile never rebinds, and the reads never confirm.
func TestDestructive_SwarmNodeActions(t *testing.T) {
	node := map[string]any{"nodeId": "n"}
	with := func(kv ...any) map[string]any {
		args := map[string]any{"nodeId": "n"}
		for i := 0; i < len(kv); i += 2 {
			key, ok := kv[i].(string)
			if !ok {
				t.Fatalf("with: key %v is not a string", kv[i])
			}
			args[key] = kv[i+1]
		}
		return args
	}
	cases := []struct {
		id   string
		args map[string]any
		want bool
	}{
		{swarmnode.ActionDelete, node, true},
		{swarmnode.ActionDelete, with("force", true), true},
		{swarmnode.ActionAgentBindingDelete, node, true},
		{swarmnode.ActionAgentDeploymentDelete, node, true},
		{swarmnode.ActionAgentBindingSet, with("body", map[string]any{"environmentId": "e"}), true},
		{swarmnode.ActionAgentBindingSet, with("body", map[string]any{"environmentId": "e", "rebind": true, "replaceDeployment": true}), true},
		{swarmnode.ActionRoleChange, with("action", "demote"), true},
		{swarmnode.ActionRoleChange, with("action", " Demote"), true},
		{swarmnode.ActionRoleChange, with("action", "promote"), false},
		{swarmnode.ActionUpdate, with("availability", "drain"), true},
		{swarmnode.ActionUpdate, with("role", "worker"), true},
		{swarmnode.ActionUpdate, with("availability", "pause", "role", "worker"), true},
		{swarmnode.ActionUpdate, with("availability", "active"), false},
		{swarmnode.ActionUpdate, with("availability", "pause"), false},
		{swarmnode.ActionUpdate, with("role", "manager"), false},
		{swarmnode.ActionUpdate, with("labels", map[string]any{"zone": "eu"}, "name", "edge"), false},
		{swarmnode.ActionUpdate, node, false},
		{swarmnode.ActionAgentDeploymentCreate, node, false},
		{swarmnode.ActionAgentsReconcile, map[string]any{}, false},
		{swarmnode.ActionList, map[string]any{}, false},
		{swarmnode.ActionGet, node, false},
		{swarmnode.ActionTasks, node, false},
	}
	for _, c := range cases {
		if got := spec(t, c.id).DestructiveFor(c.args); got != c.want {
			t.Errorf("%s %v destructive = %v, want %v", c.id, c.args, got, c.want)
		}
	}
	for _, id := range []string{swarmnode.ActionUpdate, swarmnode.ActionRoleChange} {
		if !spec(t, id).ConditionallyDestructive() {
			t.Errorf("%s should be destructive only for some calls", id)
		}
	}
	for _, id := range []string{swarmnode.ActionAgentBindingSet, swarmnode.ActionDelete} {
		if spec(t, id).ConditionallyDestructive() {
			t.Errorf("%s should be destructive on every call", id)
		}
	}
}

// TestConfirmNotes: what the user reads before approving, for each
// destructive call that does more than its arguments show, none for a
// call that needs no confirmation, and every note D47 text.
func TestConfirmNotes(t *testing.T) {
	cases := []struct {
		id   string
		args map[string]any
		want []string
	}{
		{swarmnode.ActionUpdate, map[string]any{"nodeId": "n", "availability": "drain"}, []string{"shuts down every task on the node", "demotes a manager"}},
		{swarmnode.ActionUpdate, map[string]any{"nodeId": "n", "availability": "pause"}, nil},
		{swarmnode.ActionRoleChange, map[string]any{"nodeId": "n", "action": "demote"}, []string{"Raft quorum", "tolerates fewer failures"}},
		{swarmnode.ActionRoleChange, map[string]any{"nodeId": "n", "action": "promote"}, nil},
		{swarmnode.ActionDelete, map[string]any{"nodeId": "n"}, []string{"joining again with a join token", "believes it is in the swarm until it leaves"}},
		{swarmnode.ActionAgentBindingSet, map[string]any{"nodeId": "n", "body": map[string]any{"environmentId": "e"}}, []string{"With rebind", "With replaceDeployment", "GitOps syncs", "A call with neither only adds the binding."}},
		{swarmnode.ActionAgentDeploymentDelete, map[string]any{"nodeId": "n"}, []string{"hidden agent environment, if any", "federated credentials", "role assignments", "disconnects its agent for good"}},
		{swarmnode.ActionAgentBindingDelete, map[string]any{"nodeId": "n"}, nil},
		{swarmnode.ActionAgentDeploymentCreate, map[string]any{"nodeId": "n"}, nil},
	}
	for _, c := range cases {
		note := spec(t, c.id).ConfirmNoteFor(c.args)
		if len(c.want) == 0 {
			if note != "" {
				t.Errorf("%s %v note = %q, want none", c.id, c.args, note)
			}
			continue
		}
		for _, w := range c.want {
			if !strings.Contains(note, w) {
				t.Errorf("%s %v note lacks %q: %q", c.id, c.args, w, note)
			}
		}
		if r := d47(note); r >= 0 {
			t.Errorf("%s note has %q, outside D47 text", c.id, r)
		}
	}
}

// TestUsage_ArcaneV321 holds the usage notes to what Arcane v3.2.1 does
// (backend/internal/swarm/children/nodes/handler.go and service.go,
// backend/internal/environment/service.go:1427-1742,
// backend/internal/environment/children/enrollment/service.go:52-99 and
// backend/internal/middleware/environment.go:355-392), and away from what a
// hurried reading says: the node's name and version are shown, the permission
// is not swarm:nodes, the deployment token replaces the previous one, and a
// hidden environment is legacy only.
func TestUsage_ArcaneV321(t *testing.T) {
	cases := []struct {
		id   string
		want []string
		not  []string
	}{
		{swarmnode.ActionList, []string{"409 Swarm mode is not enabled", "403 Swarm manager access required", "name (the node spec's name", "version and agent", "mismatched or ambiguous", "local, environment or dedicated", "While no environment is bound to it, the node the named environment runs on shows bindingKind local with that environment's own ID in environmentId", "Once one is bound, as swarm_node.agent_deployment_create does, it shows that one instead", "except on the manager's local environment (0), whose own node always shows local and 0", "never listed as a candidate", "availability, created or updated, and since Arcane v3.5.0 by engineVersion"}, []string{"swarm:nodes", "with environmentId 0"}},
		{swarmnode.ActionGet, []string{"answers 404", "labels, name and version show the node spec"}, nil},
		{swarmnode.ActionTasks, []string{"desiredState", "nodeName", "image", "Sort by service, node, state, created or updated, and since Arcane v3.5.0 by name or desiredState"}, nil},
		{swarmnode.ActionUpdate, []string{"only the fields the call sends", "Two changes need confirm=true", "drain shuts down every task", "role worker demotes a manager", "{} clears them"}, []string{"swarm:nodes", "or null"}},
		{swarmnode.ActionRoleChange, []string{"needs confirm=true", "Docker refuses to demote the last manager"}, nil},
		{swarmnode.ActionDelete, []string{"refused unless force is true", "A manager is refused even with force", "stays bound"}, []string{"swarm:nodes"}},
		{swarmnode.ActionAgentBindingSet, []string{"cached for 30 seconds", "visible, enabled, connected", "answers 400 with its reason", "The local environment cannot be bound", "Every call needs confirm=true"}, nil},
		{swarmnode.ActionAgentBindingDelete, []string{"Clears every visible environment bound to the node", "A nodeId that no visible environment is bound to is looked up in the swarm first, so a hostname or an ID prefix finds its node", "a node the swarm does not know answer it too", "409 outside a swarm, 403 on a worker, 503 for an agent that is not connected"}, []string{"does not ask Docker"}},
		{swarmnode.ActionAgentDeploymentCreate, []string{"a visible one before a legacy hidden one", "else 404", "pending until its agent enrolls", "agent://swarm-node-", "first 12 characters", "even for a node another environment already covers", "replacing the environment's previous enrollment token", "keeps its own agent token"}, []string{"revokes nothing", "rotate"}},
		{swarmnode.ActionAgentDeploymentDelete, []string{"legacy hidden (dedicated)", "creates no hidden environments itself", "does not ask Docker"}, nil},
		{swarmnode.ActionAgentsReconcile, []string{"exactly one visible, enabled agent environment", "without rebinding", "already bound to another node", "which is never a candidate itself: this call does not bind the node it runs on, whose result names that environment", "unless another one is already bound to the node", "state connected for a node it just bound"}, []string{"swarm:nodes", "is bound to it"}},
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

// TestParamNotes_ArcaneV321 holds the parameter notes v3.2.1 needs: the
// name and version get shows, no null that the schema refuses, and the
// confirmations the destructive values need.
func TestParamNotes_ArcaneV321(t *testing.T) {
	cases := []struct {
		id, param string
		want      []string
		not       []string
	}{
		{swarmnode.ActionUpdate, "name", []string{"shown as name by `swarm_node.get`", "an empty string clears it"}, []string{"no swarm_node action shows it", "null"}},
		{swarmnode.ActionUpdate, "version", []string{"the version field of `swarm_node.get`", "Docker refuses"}, []string{"do not show it"}},
		{swarmnode.ActionUpdate, "availability", []string{"drain needs confirm=true"}, []string{"null"}},
		{swarmnode.ActionUpdate, "role", []string{"worker on a manager demotes it and needs confirm=true"}, []string{"null"}},
		{swarmnode.ActionUpdate, "labels", []string{"Replaces the whole set", "An empty object removes them all"}, nil},
		// Which nodeId forms each agent action takes, checked live.
		{swarmnode.ActionAgentBindingSet, "nodeId", []string{"Full ID", "a prefix or a hostname does not work here"}, nil},
		{swarmnode.ActionAgentDeploymentDelete, "nodeId", []string{"Full ID", "a prefix or a hostname does not work here"}, nil},
		{swarmnode.ActionAgentDeploymentCreate, "nodeId", []string{"Since Arcane v3.5.0 its hostname or a unique prefix of its ID works too", "Arcane asks Docker for the node and uses its full ID"}, []string{"does not work here"}},
		{swarmnode.ActionAgentBindingDelete, "nodeId", []string{"Since Arcane v3.5.0 its hostname or a unique prefix of its ID works too while the node is in the swarm", "For a node removed from the swarm pass the full ID"}, []string{"does not work here"}},
		{swarmnode.ActionAgentBindingSet, "body.rebind", []string{"leaves its other node"}, nil},
		{swarmnode.ActionAgentBindingSet, "body.environmentId", []string{"agent environment"}, nil},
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
}

// TestServedText_D47: every text the overlay writes is printable ASCII
// without a semicolon.
func TestServedText_D47(t *testing.T) {
	for _, s := range swarmnode.Specs() {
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
