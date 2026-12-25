// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package role_test

import (
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools/role"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// spec returns the role action id from the domain's own declarations.
func spec(t *testing.T, id string) *toolutil.ActionSpec {
	t.Helper()
	for _, s := range role.Specs() {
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

// TestDestructive_RoleActions: delete and user_assignments_set need
// confirmation on every call (delete drops the role with every assignment
// and OIDC mapping using it, the set replaces every manual assignment),
// update only when it passes permissions (the list sent replaces the
// stored one and can revoke what holders had, backend/internal/role/
// service.go UpdateRole), and the others never.
func TestDestructive_RoleActions(t *testing.T) {
	id := map[string]any{"id": "r"}
	cases := []struct {
		id   string
		args map[string]any
		want bool
	}{
		{role.ActionDelete, id, true},
		{role.ActionUserAssignmentsSet, map[string]any{"userId": "u", "assignments": []any{}}, true},
		{role.ActionUpdate, map[string]any{"id": "r", "permissions": []any{"users:list"}}, true},
		{role.ActionUpdate, map[string]any{"id": "r", "permissions": nil}, true},
		{role.ActionUpdate, map[string]any{"id": "r", "name": "n"}, false},
		{role.ActionUpdate, map[string]any{"id": "r", "description": ""}, false},
		{role.ActionCreate, map[string]any{"name": "n", "permissions": []any{"users:list"}}, false},
		{role.ActionGet, id, false},
		{role.ActionList, map[string]any{}, false},
		{role.ActionPermissions, map[string]any{}, false},
		{role.ActionUserAssignmentsGet, map[string]any{"userId": "u"}, false},
	}
	for _, c := range cases {
		if got := spec(t, c.id).DestructiveFor(c.args); got != c.want {
			t.Errorf("%s %v destructive = %v, want %v", c.id, c.args, got, c.want)
		}
	}
	for _, id := range []string{role.ActionDelete, role.ActionUserAssignmentsSet} {
		if spec(t, id).ConditionallyDestructive() {
			t.Errorf("%s should be destructive on every call", id)
		}
	}
	if !spec(t, role.ActionUpdate).ConditionallyDestructive() {
		t.Errorf("%s should be destructive only with permissions", role.ActionUpdate)
	}
}

// TestConfirmNotes: each destructive call says what goes and who loses
// access, and no other action or call carries a note.
func TestConfirmNotes(t *testing.T) {
	cases := []struct {
		id   string
		args map[string]any
		want []string
	}{
		{role.ActionDelete, map[string]any{"id": "r"}, []string{"user role assignment, group role assignment and OIDC role mapping", "loses its permissions", "Nothing restores"}},
		{role.ActionUserAssignmentsSet, map[string]any{"userId": "u", "assignments": []any{}}, []string{"Every manual role assignment", "an empty list removes them all", "oidc or ldap", "through a group stay"}},
		{role.ActionUpdate, map[string]any{"id": "r", "permissions": []any{"users:list"}}, []string{"whole permission list is replaced", "what each permission requires", "group member", "leaves out"}},
	}
	for _, c := range cases {
		note := spec(t, c.id).ConfirmNoteFor(c.args)
		for _, w := range c.want {
			if !strings.Contains(note, w) {
				t.Errorf("%s note lacks %q: %q", c.id, w, note)
			}
		}
	}
	if note := spec(t, role.ActionUpdate).ConfirmNoteFor(map[string]any{"id": "r", "name": "n"}); note != "" {
		t.Errorf("update without permissions shows a confirm note: %q", note)
	}
	for _, id := range []string{role.ActionCreate, role.ActionGet, role.ActionList, role.ActionPermissions, role.ActionUserAssignmentsGet} {
		if s := spec(t, id); s.ConfirmNote != nil {
			t.Errorf("%s has a confirm note: %q", id, s.ConfirmNote.Text)
		}
	}
}

// TestUsage_ArcaneV321 holds the usage notes to what Arcane v3.2.1 does
// (backend/internal/role/handler.go and service.go, the baseline and 00124
// migrations' ON DELETE CASCADE, seen live on manager b) and away from what
// the earlier text said: update replacing name and permissions and
// clearing a description left out, permissions stored as sent, delete
// leaving group assignments out, the oidc source alone.
func TestUsage_ArcaneV321(t *testing.T) {
	cases := []struct {
		id   string
		want []string
		not  []string
	}{
		{role.ActionList, []string{"seven built-in", "Plugin User", "directly or through a group", "manager-wide", "group.role_assignments_set"}, nil},
		{role.ActionGet, []string{"stored permissions", "directly or through a group", "404"}, nil},
		{role.ActionPermissions, []string{"transitively", "accessSurfaces", "signed-in caller", "plugin:<plugin id>:<command>", "add the required permissions themselves"}, nil},
		{role.ActionCreate, []string{"name left out answers 400", "adds the permissions each one requires", "group.role_assignments_set", "OIDC or LDAP"}, nil},
		{role.ActionUpdate, []string{"Partial update", "a field left out keeps its value", "replaces the whole list", "confirm=true", "404", "through a group"}, []string{"both required", "omitting it clears"}},
		{role.ActionDelete, []string{"group role assignment", "federated credential", "409", "404"}, nil},
		{role.ActionUserAssignmentsGet, []string{"oidc or ldap", "resourceType and resourceId", "through a group are not listed", "ordered by source then roleId"}, []string{"(manual or oidc)"}},
		{role.ActionUserAssignmentsSet, []string{"oidc or ldap", "through a group", "incomplete resource scope", "409"}, []string{"OIDC-sourced assignments stay"}},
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
// expanded permission list (authz.ExpandPermissions on save), the kept
// fields of the partial update, the 422 and 400 of names (seen live), the
// resource scope rules of ValidateResourceScope, and what the input schema
// refuses before the call (an empty or long name, a long description, an
// unknown resource kind: seen live, never Arcane's 422).
func TestParamNotes_ArcaneV321(t *testing.T) {
	cases := []struct {
		id, param string
		want      []string
		not       []string
	}{
		{role.ActionCreate, "name", []string{"only whitespace", "422", "409", "Left out, the call answers 400", "an empty or a longer name is refused before the call is sent"}, []string{"a longer one answers 422"}},
		{role.ActionCreate, "description", []string{"a longer one is refused before the call is sent"}, []string{"answers 422"}},
		{role.ActionUpdate, "description", []string{"a longer one is refused before the call is sent"}, nil},
		{role.ActionCreate, "permissions", []string{"Arcane adds every permission each one requires", "manifest's order, with plugin commands last in the order sent", "an empty list answers 400"}, []string{"Stored exactly as sent"}},
		{role.ActionUpdate, "name", []string{"Left out, the name is kept"}, []string{"Send the current name"}},
		{role.ActionUpdate, "description", []string{"Left out, the stored one is kept", "empty string empties it"}, []string{"is cleared"}},
		{role.ActionUpdate, "permissions", []string{"Left out, the stored list is kept", "null or an empty list answers 400", "Arcane adds every permission"}, []string{"Stored exactly as sent"}},
		{role.ActionUserAssignmentsSet, "assignments", []string{"oidc or ldap items"}, nil},
		{role.ActionUserAssignmentsSet, "assignments[].resourceType", []string{"answers 400", "another kind is refused before the call is sent", "A project grant"}, []string{"another kind 422"}},
		{role.ActionUserAssignmentsSet, "assignments[].resourceId", []string{"full container ID", "network ID or name", "repo digest", "does not check that the resource exists"}, nil},
		{role.ActionUserAssignmentsSet, "assignments[].environmentId", []string{"empty string", "answers 400"}, nil},
	}
	for _, c := range cases {
		note, ok := spec(t, c.id).ParamNotes[c.param]
		if !ok {
			t.Errorf("%s has no note on %s", c.id, c.param)
			continue
		}
		for _, w := range c.want {
			if !strings.Contains(note.Description, w) {
				t.Errorf("%s %s lacks %q: %s", c.id, c.param, w, note.Description)
			}
		}
		for _, n := range c.not {
			if strings.Contains(note.Description, n) {
				t.Errorf("%s %s still says %q", c.id, c.param, n)
			}
		}
	}
}

// TestNextSteps_ArcaneV321: get no longer tells a model that leaving the
// description out clears it, and permissions says Arcane adds the
// required ones.
func TestNextSteps_ArcaneV321(t *testing.T) {
	get := strings.Join(spec(t, role.ActionGet).NextSteps, " ")
	if strings.Contains(get, "clears") || !strings.Contains(get, "only the fields to change") {
		t.Errorf("get next steps: %s", get)
	}
	if perms := strings.Join(spec(t, role.ActionPermissions).NextSteps, " "); !strings.Contains(perms, "Arcane adds them on save") {
		t.Errorf("permissions next steps: %s", perms)
	}
}

// TestServedText_D47 holds every text the overlay serves (usage, aliases,
// confirm notes, parameter notes, next steps) to printable ASCII without a
// semicolon.
func TestServedText_D47(t *testing.T) {
	for _, s := range role.Specs() {
		texts := append([]string{s.Usage, s.NoNextSteps}, s.Aliases...)
		texts = append(texts, s.NextSteps...)
		if s.ConfirmNote != nil {
			texts = append(texts, s.ConfirmNote.Text)
		}
		for _, n := range s.ParamNotes {
			texts = append(texts, n.Description, n.ExternalID)
		}
		for _, text := range texts {
			if r := d47(text); r != -1 {
				t.Errorf("%s serves %q outside D47 in %q", s.ID, r, text)
			}
		}
	}
}
