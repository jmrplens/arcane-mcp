// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package port_test

import (
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools/port"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

func spec(t *testing.T, id string) *toolutil.ActionSpec {
	t.Helper()
	for _, s := range port.Specs() {
		if s.ID == id {
			return &s
		}
	}
	t.Fatalf("%s not declared", id)
	return nil
}

// port.list only reads: whatever the arguments, it needs no confirmation.
func TestList_NeverDestructive(t *testing.T) {
	s := spec(t, port.ActionList)
	if s.Mutating || s.Destructive {
		t.Fatalf("port.list Mutating=%v Destructive=%v, want both false", s.Mutating, s.Destructive)
	}
	for _, args := range []map[string]any{
		{},
		{"search": "8443", "sort": "hostPort", "order": "desc", "start": 20, "limit": -1},
	} {
		if s.DestructiveFor(args) {
			t.Errorf("DestructiveFor(%v) = true, want false", args)
		}
		if note := s.ConfirmNoteFor(args); note != "" {
			t.Errorf("ConfirmNoteFor(%v) = %q, want none", args, note)
		}
	}
}

// The sentences that hold what Arcane v3.2.1 does (port/service.go and
// pkg/pagination), and none of the v2 claims they replaced.
func TestUsage_V321Notes(t *testing.T) {
	s := spec(t, port.ActionList)
	for _, want := range []string{
		// ListPortsPaginated builds the row id from these five fields.
		"id (containerId:hostIp:hostPort:containerPort:protocol)",
		// container.get maps only NetworkSettings.Ports and a hostConfig
		// without portBindings, so a stopped container's bindings are read
		// with container.edit_config (checked live on v3.2.1).
		"container.get reports none for them either: use container.edit_config for a stopped container's configured bindings (hostConfig.portBindings)",
		// Docker lists no port for an ingress-published service port.
		"a service port published in ingress mode (the default) has no row",
		"grandTotalItems counts every row",
	} {
		if !strings.Contains(s.Usage, want) {
			t.Errorf("usage lacks %q", want)
		}
	}
	if strings.Contains(s.Usage, "use container.get for a stopped container") {
		t.Error("usage still sends a stopped container to container.get, which reports no bindings for it")
	}
	for param, want := range map[string]string{
		"search": "(not containerId)",
		"sort":   "Ties on hostPort are broken by containerName, then by row id",
		"order":  "DESC included, sorts ascending",
		"start":  "Ignored when limit is 0 or -1",
		"limit":  "A value below -1 counts as 20",
	} {
		if got := s.ParamNotes[param].Description; !strings.Contains(got, want) {
			t.Errorf("%s description %q lacks %q", param, got, want)
		}
	}
	// The limit example is the value that returns every row in one page.
	if got := s.ParamNotes["limit"].Example; got != -1 {
		t.Errorf("limit example = %v, want -1 (every row in one page)", got)
	}
	for _, id := range []string{"container.edit_config", "swarm_service.get"} {
		found := false
		for _, r := range s.RelatedActions {
			found = found || r == id
		}
		if !found {
			t.Errorf("related actions %v lack %s", s.RelatedActions, id)
		}
	}
}

// Served text (D47): printable ASCII without a semicolon.
func TestServedText_PrintableASCII(t *testing.T) {
	s := spec(t, port.ActionList)
	texts := append([]string{s.Usage}, s.NextSteps...)
	texts = append(texts, s.Aliases...)
	for _, p := range s.ParamNotes {
		texts = append(texts, p.Description)
	}
	for _, text := range texts {
		for _, r := range text {
			if r < 0x20 || r > 0x7e || r == ';' {
				t.Errorf("served text has %q: %q", r, text)
				break
			}
		}
	}
}
