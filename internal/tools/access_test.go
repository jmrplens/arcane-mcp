// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package tools

import (
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

func accessTable() *accessData {
	return &accessData{
		Arcane: "v1",
		Permissions: []toolutil.Permission{
			{Name: "things:read", Scope: "environment", Roles: []string{"role_admin", "role_viewer"}},
			{Name: "things:write", Scope: "environment", Roles: []string{"role_admin"}},
			{Name: "users:list", Scope: "global", Roles: []string{"role_admin"}},
		},
		Actions: []accessEntry{
			{ID: "auth.me", Class: toolutil.AccessAuthenticated, Credentials: []string{toolutil.CredentialSession}},
			{ID: "thing.boot", Class: toolutil.AccessAdmin, Credentials: allCredentials()},
			{ID: "thing.list", Class: toolutil.AccessPermission, Permissions: []string{"things:read", "users:list"}, Credentials: allCredentials()},
			{ID: "thing.peek", Class: toolutil.AccessPermission, Permissions: []string{"things:read", "things:write"}, Global: []string{"things:write"}, Credentials: allCredentials()},
			{ID: "thing.ping", Class: toolutil.AccessPublic},
		},
		Notes: []accessNote{{Action: "thing.list", Note: "Also checks a thing."}},
	}
}

func allCredentials() []string {
	return []string{toolutil.CredentialAPIKey, toolutil.CredentialEnvironmentToken, toolutil.CredentialSession}
}

func accessSpecs() []toolutil.ActionSpec {
	return []toolutil.ActionSpec{{ID: "auth.me"}, {ID: "thing.boot"}, {ID: "thing.list"}, {ID: "thing.peek"}, {ID: "thing.ping"}}
}

// Credentials and where each permission's grant resolves.
func TestAttachAccess_CredentialsAndResolution(t *testing.T) {
	specs := accessSpecs()
	if err := attachAccess(specs, accessTable()); err != nil {
		t.Fatalf("attachAccess: %v", err)
	}
	if a := specs[4].Access; a.Class != toolutil.AccessPublic || a.Credentials != nil {
		t.Errorf("thing.ping: %+v", a)
	}
	if a := specs[2].Access; strings.Join(a.Credentials, ",") != "api_key,environment_token,session" {
		t.Errorf("thing.list: %+v", a.Credentials)
	}
	// An environment permission resolves against the path's environment,
	// unless the entry lists it as global; a global permission is global.
	if p := specs[3].Access.Permissions; len(p) != 2 || p[0].Resolved != toolutil.ResolvedEnvironment || p[1].Resolved != toolutil.ResolvedGlobal {
		t.Errorf("thing.peek: %+v", p)
	}
}

func TestAttachAccess_EverySpecGetsItsEntry(t *testing.T) {
	specs := accessSpecs()
	table := accessTable()
	if err := attachAccess(specs, table); err != nil {
		t.Fatalf("attachAccess: %v", err)
	}
	if a := specs[0].Access; a.Class != toolutil.AccessAuthenticated || a.Permissions != nil || a.Note != "" || strings.Join(a.Credentials, ",") != "session" {
		t.Errorf("auth.me: %+v", a)
	}
	if a := specs[1].Access; a.Class != toolutil.AccessAdmin || len(a.Permissions) != 0 {
		t.Errorf("thing.boot: %+v", a)
	}
	a := specs[2].Access
	if a.Class != toolutil.AccessPermission || a.Note != "Also checks a thing." || len(a.Permissions) != 2 {
		t.Fatalf("thing.list: %+v", a)
	}
	if p := a.Permissions[0]; p.Name != "things:read" || p.Scope != "environment" || p.Resolved != toolutil.ResolvedEnvironment || strings.Join(p.Roles, ",") != "role_admin,role_viewer" {
		t.Errorf("things:read: %+v", p)
	}
	if p := a.Permissions[1]; p.Name != "users:list" || p.Scope != "global" || p.Resolved != toolutil.ResolvedGlobal {
		t.Errorf("users:list: %+v", p)
	}
	a.Credentials[0] = "cookie"
	if table.Actions[2].Credentials[0] != toolutil.CredentialAPIKey {
		t.Errorf("a spec writes through to the table's credentials: %v", table.Actions[2].Credentials)
	}
	// A spec's roles are its own: writing through them leaves the table
	// (shared by every catalog built in the process) as generated.
	a.Permissions[0].Roles[0] = "role_nobody"
	if table.Permissions[0].Roles[0] != "role_admin" {
		t.Errorf("a spec writes through to the table: %v", table.Permissions[0].Roles)
	}
}

// The attack: an action added to the catalog without an entry would be
// served with no access at all. The catalog refuses to build.
func TestAttachAccess_RefusesAnActionWithoutAnEntry(t *testing.T) {
	specs := append(accessSpecs(), toolutil.ActionSpec{ID: "thing.delete"})
	err := attachAccess(specs, accessTable())
	if err == nil || !strings.Contains(err.Error(), "thing.delete has no entry in api/permissions.yaml") {
		t.Errorf("err = %v", err)
	}
}

func TestAttachAccess_Refusals(t *testing.T) {
	cases := map[string]struct {
		specs []toolutil.ActionSpec
		edit  func(*accessData)
		want  string
	}{
		"an entry for no spec": {accessSpecs()[:2], func(*accessData) {}, "an entry for thing.list, which no domain declares"},
		"a note for no spec": {accessSpecs(), func(d *accessData) {
			d.Notes = append(d.Notes, accessNote{Action: "thing.gone", Note: "x"})
		}, "a note for thing.gone, which no domain declares"},
		"an unknown permission": {accessSpecs(), func(d *accessData) {
			d.Actions[2].Permissions = []string{"things:fly"}
		}, `thing.list needs "things:fly"`},
		"an unknown class": {accessSpecs(), func(d *accessData) {
			d.Actions[1].Class = "root"
		}, `thing.boot has access "root", which is no access class`},
		"two entries": {accessSpecs(), func(d *accessData) {
			d.Actions = append(d.Actions, accessEntry{ID: "auth.me", Class: toolutil.AccessPublic})
		}, "two entries for auth.me"},
		"an unknown credential": {accessSpecs(), func(d *accessData) {
			d.Actions[0].Credentials = []string{"cookie"}
		}, `auth.me takes credential "cookie", which is no credential`},
		"no credentials": {accessSpecs(), func(d *accessData) {
			d.Actions[1].Credentials = nil
		}, "thing.boot has access admin and credentials [] (a public action takes none, any other some)"},
		"a public action with credentials": {accessSpecs(), func(d *accessData) {
			d.Actions[4].Credentials = []string{toolutil.CredentialSession}
		}, "thing.ping has access public and credentials [session]"},
		"a global that is not its permission": {accessSpecs(), func(d *accessData) {
			d.Actions[3].Global = []string{"users:list"}
		}, `thing.peek resolves "users:list" globally, which is none of its environment-scoped permissions`},
		"a global environment permission it does not need": {accessSpecs(), func(d *accessData) {
			d.Actions[2].Global = []string{"things:write"}
		}, `thing.list resolves "things:write" globally`},
		"a global that is a global permission": {accessSpecs(), func(d *accessData) {
			d.Actions[2].Global = []string{"users:list"}
		}, `thing.list resolves "users:list" globally`},
		"a global that is no permission": {accessSpecs(), func(d *accessData) {
			d.Actions[3].Permissions = []string{"things:read", "things:gone"}
			d.Actions[3].Global = []string{"things:gone"}
		}, `thing.peek resolves "things:gone" globally`},
		"two notes": {accessSpecs(), func(d *accessData) {
			d.Notes = append(d.Notes, accessNote{Action: "thing.list", Note: "y"})
		}, "two notes for thing.list"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			table := accessTable()
			c.edit(table)
			err := attachAccess(c.specs, table)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("err = %v\nwant %q", err, c.want)
			}
		})
	}
}

// A class the table does not know leaves the spec without access, never
// with the class: the spec is refused, not served as if it were known.
func TestAttachAccess_UnknownClassIsNotAttached(t *testing.T) {
	specs := accessSpecs()
	table := accessTable()
	table.Actions[0].Class = "root"
	_ = attachAccess(specs, table)
	if specs[0].Access.Class != "" {
		t.Errorf("auth.me: %+v", specs[0].Access)
	}
}

func TestAllSpecs_EveryActionHasAccess(t *testing.T) {
	specs, err := AllSpecs()
	if err != nil {
		t.Fatalf("AllSpecs: %v", err)
	}
	classes := map[string]int{}
	for _, s := range specs {
		classes[s.Access.Class]++
		switch s.Access.Class {
		case toolutil.AccessPermission:
			if len(s.Access.Permissions) == 0 {
				t.Errorf("%s needs a permission and names none", s.ID)
			}
		case toolutil.AccessAdmin, toolutil.AccessAuthenticated, toolutil.AccessPublic:
		default:
			t.Errorf("%s has access %q", s.ID, s.Access.Class)
		}
		if s.Operation != nil && s.Operation.Public != (s.Access.Class == toolutil.AccessPublic) {
			t.Errorf("%s: public operation %v, access %s", s.ID, s.Operation.Public, s.Access.Class)
		}
	}
	if classes[""] != 0 || len(classes) != 4 {
		t.Errorf("classes %v", classes)
	}
	byID := map[string]toolutil.ActionSpec{}
	for _, s := range specs {
		byID[s.ID] = s
	}
	if a := byID["volume.workspace_update"].Access; a.Note == "" || a.Permissions[0].Name != "volumes:read" {
		t.Errorf("volume.workspace_update: %+v", a)
	}
	if a := byID["backup.discover"].Access; a.Class != toolutil.AccessAdmin || len(a.Permissions) != 1 {
		t.Errorf("backup.discover (admin and a permission): %+v", a)
	}
}

// Checked against a live Arcane: passkey management takes a session
// only, notification.dispatch an environment token only, and
// swarm.node_identity's environment permission needs a global grant.
func TestAllSpecs_CredentialsAndResolution(t *testing.T) {
	specs, err := AllSpecs()
	if err != nil {
		t.Fatalf("AllSpecs: %v", err)
	}
	byID := map[string]toolutil.ActionSpec{}
	for _, s := range specs {
		byID[s.ID] = s
		if (s.Access.Class == toolutil.AccessPublic) != (len(s.Access.Credentials) == 0) {
			t.Errorf("%s: %s with credentials %v", s.ID, s.Access.Class, s.Access.Credentials)
		}
	}
	if a := byID["passkey.list"].Access; strings.Join(a.Credentials, ",") != "session" {
		t.Errorf("passkey.list: %v", a.Credentials)
	}
	if a := byID["notification.dispatch"].Access; strings.Join(a.Credentials, ",") != "environment_token" || a.Note == "" {
		t.Errorf("notification.dispatch: %+v", a)
	}
	if a := byID["swarm.node_identity"].Access; len(a.Permissions) != 1 || a.Permissions[0].Scope != "environment" || a.Permissions[0].Resolved != toolutil.ResolvedGlobal {
		t.Errorf("swarm.node_identity: %+v", a.Permissions)
	}
	// An environment token cannot pass an admin route, a global
	// permission or a global-only grant.
	for _, id := range []string{"swarm.node_identity", "role.create", "user.list", "diagnostics.pprof_index"} {
		if a := byID[id].Access; strings.Join(a.Credentials, ",") != "api_key,session" {
			t.Errorf("%s: %v", id, a.Credentials)
		}
	}
	if a := byID["container.list"].Access; a.Permissions[0].Resolved != toolutil.ResolvedEnvironment || len(a.Credentials) != 3 {
		t.Errorf("container.list: %+v", a)
	}
}

// AllSpecs returns the catalog in ID order, the order every surface lists.
func TestAllSpecs_InIDOrder(t *testing.T) {
	specs, err := AllSpecs()
	if err != nil {
		t.Fatalf("AllSpecs: %v", err)
	}
	for i := 1; i < len(specs); i++ {
		if specs[i-1].ID >= specs[i].ID {
			t.Fatalf("%s before %s", specs[i-1].ID, specs[i].ID)
		}
	}
}

// Every action's served access (the description line, the meta tag and
// the 403 hint) is written, printable ASCII and free of ';' (D47), so the
// gateway rule holds for the detail of every action, which the wiring
// test reads only for the fixed resources.
func TestAllSpecs_ServedAccessIsGatewaySafe(t *testing.T) {
	specs, err := AllSpecs()
	if err != nil {
		t.Fatalf("AllSpecs: %v", err)
	}
	spell := func(id string) string { return "`" + id + "`" }
	for _, s := range specs {
		for what, text := range map[string]string{
			"line": s.Access.Line(), "tag": s.Access.Tag(), "403 hint": s.Access.ForbiddenHint(s.ID, spell),
		} {
			if strings.TrimSpace(text) == "" {
				t.Errorf("%s serves no access %s", s.ID, what)
			}
			for i, r := range strings.TrimPrefix(text, "\n") {
				if r < 0x20 || r > 0x7e || r == ';' {
					t.Errorf("%s access %s holds %q at %d: %q", s.ID, what, r, i, text)
					break
				}
			}
		}
		if s.Access.Note != "" && !strings.HasSuffix(s.Access.Line(), " "+s.Access.Note) {
			t.Errorf("%s: the line does not end with the note: %q", s.ID, s.Access.Line())
		}
	}
}

// A whole-environment action's 403 hint does not offer a grant on one
// resource, which its note then refuses, and a list action that takes
// such a grant still offers it.
func TestAllSpecs_WholeEnvironmentHint(t *testing.T) {
	specs, err := AllSpecs()
	if err != nil {
		t.Fatalf("AllSpecs: %v", err)
	}
	const offer = "A role assignment scoped to one resource also counts"
	byID := map[string]toolutil.ActionSpec{}
	for _, s := range specs {
		byID[s.ID] = s
	}
	for _, id := range []string{"container.counts", "volume.sizes", "network.counts", "network.topology", "port.list", "image.counts", "image.build_list", "image.build_get", "image.patches", "volume_backup.discover"} {
		s := byID[id]
		hint := s.Access.ForbiddenHint(id, func(string) string { return "" })
		if !s.Access.WholeEnvironment || strings.Contains(hint, offer) || !strings.Contains(hint, "whole environment") {
			t.Errorf("%s hint: %q", id, hint)
		}
	}
	if s := byID["container.list"]; s.Access.WholeEnvironment || !strings.Contains(s.Access.ForbiddenHint("container.list", func(string) string { return "" }), offer) {
		t.Errorf("container.list no longer offers a resource grant")
	}
}

// The served access of a few actions, as the model reads it.
func TestAllSpecs_ServedAccessExamples(t *testing.T) {
	specs, err := AllSpecs()
	if err != nil {
		t.Fatalf("AllSpecs: %v", err)
	}
	byID := map[string]toolutil.ActionSpec{}
	for _, s := range specs {
		byID[s.ID] = s
	}
	for id, want := range map[string]string{
		"container.delete":    "Needs the Arcane permission containers:delete in the environment it acts on.",
		"oidc.config":         "Needs no Arcane authentication.",
		"role.create":         "Needs an Arcane global administrator.",
		"environment.create":  "Needs the Arcane permission environments:create granted globally.",
		"swarm.node_identity": "Needs the Arcane permission swarm:read granted globally (its route names no environment, so a grant in one does not count).",
		"passkey.list":        "Needs a signed-in Arcane caller, the route checks no permission. Only a logged-in session (ARCANE_USERNAME and ARCANE_PASSWORD) can run it.",
	} {
		if got := byID[id].Access.Line(); got != want {
			t.Errorf("%s line =\n%q\nwant\n%q", id, got, want)
		}
	}
	if got := byID["container.list"].Access.Tag(); got != "containers:list, see note" {
		t.Errorf("container.list tag = %q", got)
	}
}
