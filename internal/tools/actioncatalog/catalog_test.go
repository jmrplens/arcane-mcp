// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package actioncatalog_test

import (
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

func TestWithheld_AnySurfaceName_ReportsReason(t *testing.T) {
	specs, err := tools.AllSpecs()
	if err != nil {
		t.Fatal(err)
	}
	cat, err := actioncatalog.Build(specs, actioncatalog.Options{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"container.delete", "arcane_container_delete", "arcane_container.delete", "delete-container"} {
		reason, ok := cat.Withheld(name)
		if !ok || reason == "" {
			t.Errorf("Withheld(%q) = %q, %v; want the read-only reason", name, reason, ok)
		}
	}
	if _, ok := cat.Withheld("container.list"); ok {
		t.Error("container.list is not withheld")
	}
}

func TestWithheldAction_CanonicalIDReasonAndAuditReason(t *testing.T) {
	specs, err := tools.AllSpecs()
	if err != nil {
		t.Fatal(err)
	}
	cat, err := actioncatalog.Build(specs, actioncatalog.Options{ReadOnly: true, Exclude: []string{"volume.list"}})
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name, wantID, wantReason, wantAudit string
		wantOK                              bool
	}{
		{" arcane_container_delete ", "container.delete", actioncatalog.WithheldReadOnly, toolutil.ReasonReadOnly, true},
		{"delete-container", "container.delete", actioncatalog.WithheldReadOnly, toolutil.ReasonReadOnly, true},
		{"arcane_volume.list", "volume.list", actioncatalog.WithheldExcluded, toolutil.ReasonExcluded, true},
		{"volume.list", "volume.list", actioncatalog.WithheldExcluded, toolutil.ReasonExcluded, true},
		{"container.list", "", "", "", false},
		{"no.such", "", "", "", false},
	}
	for _, tt := range tests {
		id, reason, ok := cat.WithheldAction(tt.name)
		if id != tt.wantID || reason != tt.wantReason || ok != tt.wantOK {
			t.Errorf("WithheldAction(%q) = %q, %q, %v; want %q, %q, %v", tt.name, id, reason, ok, tt.wantID, tt.wantReason, tt.wantOK)
		}
		if ok {
			if got := actioncatalog.WithheldAuditReason(reason); got != tt.wantAudit {
				t.Errorf("WithheldAuditReason(%q) = %q, want %q", reason, got, tt.wantAudit)
			}
			want := `action "` + tt.wantID + `" is not available: ` + tt.wantReason
			if got := actioncatalog.WithheldMessage(id, reason); got != want {
				t.Errorf("WithheldMessage = %q, want %q", got, want)
			}
		}
	}
}
