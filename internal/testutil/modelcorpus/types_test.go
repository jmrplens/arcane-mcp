// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package modelcorpus

import (
	"maps"
	"testing"
)

// LiteralArgs keeps the arguments the prompt states, each with its first
// literal, a nested field (options.driver) inside its object, and leaves
// out an argument that comes from a fact or an earlier result, and one the
// model composes. A whole argument the prompt states wins over its fields.
func TestStep_LiteralArgs(t *testing.T) {
	s := step("network.create",
		req("action", literal("kill", "stop")),
		req("options.driver", literal("bridge")),
		req("options.scope", literal("swarm")),
		req("options.ipam", fact(FactNewNetwork)),
		req("name", fact(FactNewNetwork)),
		req("replicas", literal("3")),
		req("labels.app", literal("web")),
		req("labels", literal("app=web")),
		Arg{Name: "content", Truth: Truth{Authored: true}},
	)
	got := s.LiteralArgs()
	if len(got) != 4 || got["action"] != "kill" || got["replicas"] != "3" || got["labels"] != "app=web" {
		t.Fatalf("LiteralArgs = %v", got)
	}
	if opts, _ := got["options"].(map[string]any); !maps.Equal(opts, map[string]any{"driver": "bridge", "scope": "swarm"}) {
		t.Fatalf("LiteralArgs options = %v", got["options"])
	}
	if none := step("network.list").LiteralArgs(); len(none) != 0 {
		t.Fatalf("LiteralArgs of a step without arguments = %v, want none", none)
	}
}

// A field deeper than one level goes into the objects on its path, so a Key
// condition on spec.Labels sees spec.Labels.team, and a whole object stated
// on the way wins whichever comes first.
func TestStep_LiteralArgs_Deep(t *testing.T) {
	got := step("swarm.service_update",
		req("spec.Labels.team", literal("db")),
		req("spec.Labels.tier", literal("back")),
		req("spec.Name", literal("web")),
		req("spec.Mode.Replicated.Replicas", literal("3")),
	).LiteralArgs()
	spec, _ := got["spec"].(map[string]any)
	labels, _ := spec["Labels"].(map[string]any)
	replicated, _ := spec["Mode"].(map[string]any)["Replicated"].(map[string]any)
	if !maps.Equal(labels, map[string]any{"team": "db", "tier": "back"}) || spec["Name"] != "web" || replicated["Replicas"] != "3" || len(spec) != 3 {
		t.Fatalf("LiteralArgs = %v", got)
	}
	for _, order := range [][]Arg{
		{req("spec.Labels", literal("team=db")), req("spec.Labels.team", literal("x"))},
		{req("spec.Labels.team", literal("x")), req("spec.Labels", literal("team=db"))},
	} {
		stated := step("swarm.service_update", order...).LiteralArgs()
		if s, _ := stated["spec"].(map[string]any); s["Labels"] != "team=db" {
			t.Fatalf("LiteralArgs(%v) = %v, want the stated Labels", order, stated)
		}
	}
	got = step("swarm.service_update", req("spec", literal("{}")), req("spec.Labels.team", literal("x"))).LiteralArgs()
	if got["spec"] != "{}" {
		t.Fatalf("LiteralArgs with the whole spec stated first = %v", got)
	}
}
