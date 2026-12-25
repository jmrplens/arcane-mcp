// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package openapi

import (
	"encoding/json"
	"testing"
)

// TestInputOverrides_StillNeeded fails when a row no longer applies: its
// component, property or replacement is gone (renamed), or Arcane's
// document declares the property with a type or a reference again (fixed
// upstream), so the row must be removed or updated.
func TestInputOverrides_StillNeeded(t *testing.T) {
	s := vendored(t)
	for _, o := range inputOverrides {
		if o.Reason == "" {
			t.Errorf("%s.%s: the override gives no reason", o.Component, o.Property)
		}
		if _, ok := s.Component(o.Ref); !ok {
			t.Errorf("%s.%s: the document has no component %s to refer to; drop or update the override", o.Component, o.Property, o.Ref)
		}
		comp, ok := s.Component(o.Component)
		if !ok {
			t.Errorf("%s.%s: the document has no component %s; drop or update the override", o.Component, o.Property, o.Component)
			continue
		}
		props, _ := comp["properties"].(map[string]any)
		prop, ok := props[o.Property].(map[string]any)
		if !ok {
			t.Errorf("%s.%s: the component has no such property; drop or update the override", o.Component, o.Property)
			continue
		}
		_, typed := prop["type"]
		_, ref := prop["$ref"]
		if typed || ref {
			t.Errorf("%s.%s is declared %v now; the override (%s) may no longer be needed", o.Component, o.Property, prop, o.Reason)
		}
	}
}

// TestInputOverrides_ServiceSpec checks the one row on the action it is
// for: swarm_service.update's spec is the SwarmServiceSpec component
// again in its input schema, keeps its description, refuses a string duration as
// Arcane's decoder does, while the document's component itself is
// untouched (other readers of the document still see what Arcane serves).
func TestInputOverrides_ServiceSpec(t *testing.T) {
	s := vendored(t)
	op, ok := s.Operation("update-swarm-service")
	if !ok {
		t.Fatal("no update-swarm-service")
	}
	in := op.InputSchema()
	props, _ := in["properties"].(map[string]any)
	spec, _ := props["spec"].(map[string]any)
	if spec["$ref"] != "#/$defs/SwarmServiceSpec" {
		t.Fatalf("spec = %v, want the SwarmServiceSpec definition", spec)
	}
	if spec["description"] == nil {
		t.Error("spec lost its description")
	}
	defs, _ := in["$defs"].(map[string]any)
	if _, hasDef := defs["SwarmServiceSpec"]; !hasDef {
		t.Fatalf("$defs lacks SwarmServiceSpec: %v", keysOf(defs))
	}
	withGrace := func(grace any) map[string]any {
		return map[string]any{"serviceId": "web", "spec": map[string]any{
			"Name": "web", "Labels": map[string]any{},
			"TaskTemplate": map[string]any{"ForceUpdate": 0, "ContainerSpec": map[string]any{"Image": "nginx", "StopGracePeriod": grace}},
		}}
	}
	if v := Check(in, withGrace(10000000000)); len(v) != 0 {
		t.Errorf("a valid spec violates: %v", v)
	}
	if v := Check(in, withGrace("10s")); len(v) == 0 {
		t.Error("a string duration fits the typed spec")
	}
	notObject := map[string]any{"serviceId": "web", "spec": "web"}
	if v := Check(in, notObject); len(v) == 0 {
		t.Error("a string spec fits the typed spec")
	}
	comp, _ := s.Component("SwarmServiceUpdateRequest")
	if _, ref := specOf(t, comp)["$ref"]; ref {
		raw, err := json.Marshal(specOf(t, comp))
		if err != nil {
			t.Fatal(err)
		}
		t.Errorf("the document's own component was changed: %s", raw)
	}
}

// specOf is the spec property of a component, failing the test when the
// component has none.
func specOf(t *testing.T, comp any) map[string]any {
	t.Helper()
	c, _ := comp.(map[string]any)
	props, _ := c["properties"].(map[string]any)
	spec, ok := props["spec"].(map[string]any)
	if !ok {
		t.Fatalf("no spec property in %v", comp)
	}
	return spec
}

// TestInputOverrides_SkipsWhatTheDocumentLacks: a row naming a missing
// component, property or replacement leaves the components as they are.
func TestInputOverrides_SkipsWhatTheDocumentLacks(t *testing.T) {
	saved := inputOverrides
	t.Cleanup(func() { inputOverrides = saved })
	inputOverrides = []inputOverride{
		{Component: "Missing", Property: "spec", Ref: "Target"},
		{Component: "Req", Property: "missing", Ref: "Target"},
		{Component: "Req", Property: "spec", Ref: "MissingTarget"},
	}
	req := map[string]any{"properties": map[string]any{"spec": map[string]any{"description": "d"}}}
	s := &Spec{components: map[string]any{"Req": req, "Target": map[string]any{"type": "object"}}}
	got := s.inputComponents()
	if specOf(t, got["Req"])["$ref"] != nil {
		t.Errorf("a row that does not apply changed the component: %v", got["Req"])
	}
	if _, created := got["Missing"]; created {
		t.Error("a missing component was created")
	}
	inputOverrides = []inputOverride{{Component: "Req", Property: "spec", Ref: "Target"}}
	s = &Spec{components: map[string]any{"Req": req, "Target": map[string]any{"type": "object"}}}
	got = s.inputComponents()
	spec := specOf(t, got["Req"])
	if spec["$ref"] != "#/components/schemas/Target" || spec["description"] != "d" {
		t.Errorf("spec = %v", spec)
	}
	if specOf(t, req)["$ref"] != nil {
		t.Error("the document's component was changed in place")
	}
	s.inComponents["Marker"] = true
	if again := s.inputComponents(); again["Marker"] != true {
		t.Error("the components were built again instead of cached")
	}
	noDesc := map[string]any{"properties": map[string]any{"spec": map[string]any{}}}
	s = &Spec{components: map[string]any{"Req": noDesc, "Target": map[string]any{"type": "object"}}}
	spec = specOf(t, s.inputComponents()["Req"])
	if _, has := spec["description"]; has {
		t.Errorf("a description was invented: %v", spec)
	}
	if (&Spec{}).inputComponents() == nil {
		t.Error("a document without components gave nil")
	}
}

func keysOf(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
