// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package openapi

import "maps"

// outputOverride widens the type of one component property in output
// schemas only, where Arcane is known to send another JSON type than its
// document declares. Input schemas keep the declared type.
type outputOverride struct {
	Component, Property string
	// Types replaces the property's type (relaxSchema adds null).
	Types []any
	// Reason says why, with the evidence.
	Reason string
}

// composeUnitBytes is why the compose-go byte sizes are widened: Arcane
// serves compose services as compose-go's types (v2.16.1 in Arcane v2.16.1
// and v2.17.0, v2.16.2 in Arcane v2.17.1 to v3.1.0, v2.17.0 in v3.1.1 to
// v3.3.1, v2.18.0 in v3.4.1 and v3.4.2, unchanged on this point), whose UnitBytes (an int64, so Huma declares "integer") marshals
// itself as a JSON string (compose-go types/bytes.go, UnitBytes.MarshalJSON writes "%d" in
// quotes). Arcane even reads strings back (types/project/marshal_utils.go).
// The live e2e record (E2E_VALIDATE_OUTPUT, 2026-10-20) saw "0" for
// mem_limit, mem_reservation, mem_swappiness, memswap_limit and shm_size in
// project.compose, project.runtime, project.update and project.updates; the
// other UnitBytes fields (build shm_size, deploy resources memory, tmpfs
// size) are the same Go type, not yet seen live.
const composeUnitBytes = "compose-go UnitBytes marshals as a JSON string; Arcane's document says integer"

// outputOverrides is the table, one row per component property. Arcane
// v3's document names the compose-go service config ServiceConfig and
// its pre_start hook containers PreStartHook (v2 had three names), so each
// gets its rows.
var outputOverrides = func() []outputOverride {
	var rows []outputOverride
	stringOrInteger := []any{"integer", "string"}
	for _, c := range []string{"ServiceConfig", "PreStartHook"} {
		for _, p := range []string{"mem_limit", "mem_reservation", "mem_swappiness", "memswap_limit", "shm_size"} {
			rows = append(rows, outputOverride{Component: c, Property: p, Types: stringOrInteger, Reason: composeUnitBytes})
		}
	}
	return append(rows,
		outputOverride{Component: "BuildConfig", Property: "shm_size", Types: stringOrInteger, Reason: composeUnitBytes},
		outputOverride{Component: "Resource", Property: "memory", Types: stringOrInteger, Reason: composeUnitBytes},
		outputOverride{Component: "ServiceVolumeTmpfs", Property: "size", Types: stringOrInteger, Reason: composeUnitBytes},
	)
}()

// outputComponents returns the components output schemas are derived from:
// the document's, with the overridden properties' types replaced in copies
// of their components. Built once per Spec.
func (s *Spec) outputComponents() map[string]any {
	if s.outComponents != nil {
		return s.outComponents
	}
	out := maps.Clone(s.components)
	if out == nil {
		out = map[string]any{}
	}
	for _, o := range outputOverrides {
		comp, ok := out[o.Component].(map[string]any)
		if !ok {
			continue
		}
		props, ok := comp["properties"].(map[string]any)
		if !ok {
			continue
		}
		prop, ok := props[o.Property].(map[string]any)
		if !ok {
			continue
		}
		if _, copied := s.copiedComponents[o.Component]; !copied {
			comp = deepCopy(comp)
			out[o.Component] = comp
			props, _ = comp["properties"].(map[string]any)
			prop, _ = props[o.Property].(map[string]any)
			if s.copiedComponents == nil {
				s.copiedComponents = map[string]bool{}
			}
			s.copiedComponents[o.Component] = true
		}
		prop["type"] = append([]any{}, o.Types...)
		delete(prop, "format")
	}
	s.outComponents = out
	return out
}
