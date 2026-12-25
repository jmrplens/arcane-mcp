// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package openapi

import "maps"

// inputOverride replaces the schema of one component property in input
// schemas only, where Arcane's handler reads a typed value its document
// leaves untyped. Output schemas keep the declared schema.
type inputOverride struct {
	Component, Property string
	// Ref names the component that replaces the property's schema. The
	// property's description is kept.
	Ref string
	// Reason says why, with the evidence.
	Reason string
}

// serviceSpecUntyped is why swarm_service.update's spec is typed again.
// Arcane v3.3.0 (#5228, afa38c42e) changed SwarmServiceUpdateRequest.Spec
// from moby's swarm.ServiceSpec to a raw jsontext.Value only so that its
// own decoder reads durations as integer nanoseconds, which makes Huma
// declare the property without a type. The handler still decodes it into
// swarm.ServiceSpec (decodeServiceSpec, swarm/children/services/service.go
// at v3.3.1), so the input schema keeps the component the document also
// serves in SwarmServiceInspect.spec, as Arcane v3.2.1 declared it. Arcane
// v3.5.0 renamed that component from ServiceSpec to SwarmServiceSpec, with
// the same shape.
const serviceSpecUntyped = "Arcane v3.3.0 (#5228) declares spec untyped, but its handler decodes a Docker ServiceSpec"

// inputOverrides is the table, one row per component property.
var inputOverrides = []inputOverride{
	{Component: "SwarmServiceUpdateRequest", Property: "spec", Ref: "SwarmServiceSpec", Reason: serviceSpecUntyped},
}

// inputComponents returns the components input schemas are derived from:
// the document's, with the overridden properties replaced in copies of
// their components. A row whose component, property or replacement the
// document lacks changes nothing (TestInputOverrides_StillNeeded fails on
// it). Built once per Spec.
func (s *Spec) inputComponents() map[string]any {
	if s.inComponents != nil {
		return s.inComponents
	}
	out := maps.Clone(s.components)
	if out == nil {
		out = map[string]any{}
	}
	for _, o := range inputOverrides {
		comp, ok := out[o.Component].(map[string]any)
		if !ok {
			continue
		}
		if _, refOK := out[o.Ref].(map[string]any); !refOK {
			continue
		}
		props, _ := comp["properties"].(map[string]any)
		prop, ok := props[o.Property].(map[string]any)
		if !ok {
			continue
		}
		comp = deepCopy(comp)
		out[o.Component] = comp
		props, _ = comp["properties"].(map[string]any)
		replaced := map[string]any{"$ref": componentRefPrefix + o.Ref}
		if d, described := prop["description"]; described {
			replaced["description"] = d
		}
		props[o.Property] = replaced
	}
	s.inComponents = out
	return out
}
