// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package openapi

import (
	"fmt"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/api"
)

func vendored(t *testing.T) *Spec {
	t.Helper()
	s, err := Parse(api.OpenAPI)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// TestOutputOverrides_StillNeeded fails when Arcane's document stops
// declaring an overridden property as a plain integer (it was fixed, or the
// component was renamed): the row is then unnecessary, or no longer applies,
// and must be removed or updated.
func TestOutputOverrides_StillNeeded(t *testing.T) {
	s := vendored(t)
	for _, o := range outputOverrides {
		comp, ok := s.Component(o.Component)
		if !ok {
			t.Errorf("%s.%s: the document has no component %s; drop or update the override", o.Component, o.Property, o.Component)
			continue
		}
		props, _ := comp["properties"].(map[string]any)
		prop, _ := props[o.Property].(map[string]any)
		if prop == nil || prop["type"] != "integer" {
			t.Errorf("%s.%s is declared %v now, not integer; the override (%s) may no longer be needed", o.Component, o.Property, prop["type"], o.Reason)
		}
	}
}

// TestOutputOverrides_AcceptWhatArcaneSends replays the live divergence on
// the four actions it was seen in: a string byte size fits their output
// schemas, a boolean still does not, and the input side keeps "integer".
func TestOutputOverrides_AcceptWhatArcaneSends(t *testing.T) {
	s := vendored(t)
	service := func(v any) map[string]any {
		return map[string]any{
			"mem_limit": v, "mem_reservation": v, "mem_swappiness": v, "memswap_limit": v, "shm_size": v,
			"build": map[string]any{"shm_size": v}, "deploy": map[string]any{"resources": map[string]any{"limits": map[string]any{"memory": v}}},
		}
	}
	values := func(v any) map[string]any {
		return map[string]any{
			"services":        []any{service(v)},
			"runtimeServices": []any{map[string]any{"serviceConfig": service(v)}},
		}
	}
	for _, id := range []string{"get-project-compose", "get-project-runtime", "update-project", "get-project-updates"} {
		t.Run(id, func(t *testing.T) {
			op, ok := s.Operation(id)
			if !ok || op.OutputSchema() == nil {
				t.Fatalf("%s: no output schema", id)
			}
			out := op.OutputSchema()
			if v := Check(out, values("512m")); len(v) != 0 {
				t.Errorf("string byte sizes violate: %v", v)
			}
			if v := Check(out, values(json512())); len(v) != 0 {
				t.Errorf("integer byte sizes violate: %v", v)
			}
			if v := Check(out, values(true)); len(v) == 0 {
				t.Error("a boolean byte size fits: the override is wider than integer|string")
			}
		})
	}
	comp, _ := s.Component("ServiceConfig")
	props, _ := comp["properties"].(map[string]any)
	memLimit, _ := props["mem_limit"].(map[string]any)
	if got := fmt.Sprint(memLimit["type"]); got != "integer" {
		t.Errorf("the document's component changed: mem_limit type %s", got)
	}
}

func json512() any { return 536870912 }

// The multi-environment members are recognized by name and text only: an
// environments or failedEnvironments of another meaning stays an input.
func TestIsEnvelopeDecoration(t *testing.T) {
	tests := []struct {
		name, desc string
		want       bool
	}{
		{"environments", "Per-environment job schedules behind a multi-environment response", true},
		{"environments", "Per-environment data behind a multi-environment response", true},
		{"environments", "Environments the token may enroll into", false},
		{"environments", "Per-environment settings", false},
		{"failedEnvironments", "Environments whose results are missing from a multi-environment response", true},
		{"failedEnvironments", "Something else", false},
		{"other", "Per-environment data behind a multi-environment response", false},
	}
	for _, tt := range tests {
		if got := isEnvelopeDecoration(tt.name, map[string]any{"description": tt.desc}); got != tt.want {
			t.Errorf("isEnvelopeDecoration(%q, %q) = %v", tt.name, tt.desc, got)
		}
	}
	s := vendored(t)
	op, ok := s.Operation("update-job-schedules")
	if !ok {
		t.Fatal("no update-job-schedules")
	}
	props, _ := op.InputSchema()["properties"].(map[string]any)
	for _, gone := range []string{"environments", "failedEnvironments"} {
		if _, has := props[gone]; has {
			t.Errorf("update-job-schedules offers %s", gone)
		}
	}
	if _, has := props["eventCleanupInterval"]; !has {
		t.Errorf("update-job-schedules lost eventCleanupInterval: %v", props)
	}
}
