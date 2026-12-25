// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package group_test

import (
	"context"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/group"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

func lookup(t *testing.T, id string) *toolutil.ActionSpec {
	t.Helper()
	cat, err := tools.BuildCatalog(actioncatalog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	spec, ok := cat.Lookup(id)
	if !ok {
		t.Fatalf("%s missing", id)
	}
	return spec
}

// arcaneAt serves one route, copies the JSON body it got into body and the
// raw query into query.
func arcaneAt(t *testing.T, method, path, answer string, body map[string]any, query *string) *arcane.Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != method || r.URL.Path != path {
			t.Errorf("request = %s %s, want %s %s", r.Method, r.URL.Path, method, path)
		}
		if query != nil {
			*query = r.URL.RawQuery
		}
		raw, _ := io.ReadAll(r.Body)
		if body != nil && len(raw) > 0 {
			var got map[string]any
			if err := json.Unmarshal(raw, &got); err != nil {
				t.Errorf("body %q: %v", raw, err)
			}
			maps.Copy(body, got)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, answer)
	}))
	t.Cleanup(srv.Close)
	c, err := arcane.New(arcane.Options{BaseURL: srv.URL, APIKey: "k"})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// TestDestructiveClassification: delete, idp_mapping_delete, members_set
// and role_assignments_set delete or replace state whatever the arguments,
// group.update only when it carries memberUserIds or roleAssignments (null
// included: Arcane v3.2.1's UpdateGroup replaces on a submitted key), and
// every destructive call has a confirmation note.
func TestDestructiveClassification(t *testing.T) {
	always := map[string]bool{
		group.ActionDelete:             true,
		group.ActionIdpMappingDelete:   true,
		group.ActionMembersSet:         true,
		group.ActionRoleAssignmentsSet: true,
	}
	for _, spec := range group.Specs() {
		want := always[spec.ID] || spec.ID == group.ActionUpdate
		if spec.Destructive != want {
			t.Errorf("%s destructive = %v, want %v", spec.ID, spec.Destructive, want)
		}
		if spec.ID != group.ActionUpdate && len(spec.DestructiveWhen) > 0 {
			t.Errorf("%s has DestructiveWhen %v, want none", spec.ID, spec.DestructiveWhen)
		}
		if spec.Destructive && (spec.ConfirmNote == nil || spec.ConfirmNote.Text == "") {
			t.Errorf("%s is destructive without a ConfirmNote", spec.ID)
		}
	}
	update := lookup(t, group.ActionUpdate)
	for _, c := range []struct {
		args map[string]any
		want bool
	}{
		{map[string]any{"id": "g1", "name": "n"}, false},
		{map[string]any{"id": "g1", "description": ""}, false},
		{map[string]any{"id": "g1", "memberUserIds": []any{"u1"}}, true},
		{map[string]any{"id": "g1", "memberUserIds": []any{}}, true},
		{map[string]any{"id": "g1", "memberUserIds": nil}, true},
		{map[string]any{"id": "g1", "roleAssignments": []any{map[string]any{"roleId": "role_viewer"}}}, true},
		{map[string]any{"id": "g1", "roleAssignments": nil}, true},
	} {
		if got := update.DestructiveFor(c.args); got != c.want {
			t.Errorf("group.update %v destructive = %v, want %v", c.args, got, c.want)
		}
		if note := update.ConfirmNoteFor(c.args); (note != "") != c.want {
			t.Errorf("group.update %v ConfirmNote = %q, want shown %v", c.args, note, c.want)
		}
	}
	if got := update.DestructiveWhenText(); got != "memberUserIds is passed or roleAssignments is passed" {
		t.Errorf("group.update DestructiveWhenText = %q", got)
	}
}

// TestConfirmNotes: each destructive call's refusal names what goes.
func TestConfirmNotes(t *testing.T) {
	for _, c := range []struct {
		id   string
		args map[string]any
		want []string
	}{
		{group.ActionDelete, map[string]any{"id": "g1"}, []string{"memberships, role assignments and IdP claim mappings", "loses the permissions it granted"}},
		{group.ActionMembersSet, map[string]any{"id": "g1", "userIds": []any{}}, []string{"left out of userIds leaves the group", "unless an OIDC or LDAP claim or the identity provider's SCIM also makes them a member", "An empty or null list removes every manual member."}},
		{group.ActionRoleAssignmentsSet, map[string]any{"id": "g1", "assignments": []any{}}, []string{"left out of assignments is removed, for every member at once", "An empty or null list removes them all"}},
		{group.ActionUpdate, map[string]any{"id": "g1", "roleAssignments": []any{}}, []string{"memberUserIds replaces every manual member", "roleAssignments every role assignment it grants"}},
		{group.ActionIdpMappingDelete, map[string]any{"id": "m1"}, []string{"stay members until their next OIDC sign-in or the next LDAP sync"}},
	} {
		note := lookup(t, c.id).ConfirmNoteFor(c.args)
		for _, w := range c.want {
			if !strings.Contains(note, w) {
				t.Errorf("%s ConfirmNote = %q, want %q", c.id, note, w)
			}
		}
	}
}

// usageOf returns an action's usage note.
func usageOf(t *testing.T, id string) string {
	t.Helper()
	return lookup(t, id).Usage
}

// paramNote returns the description the schema gives a parameter, nested
// ones by their path below a top-level array (roleAssignments[].roleId).
func paramNote(t *testing.T, id, path string) string {
	t.Helper()
	spec := lookup(t, id)
	top, nested, isNested := strings.Cut(path, "[].")
	prop, _ := toolutil.SchemaProperties(spec.InputSchema)[top].(map[string]any)
	if isNested {
		items, _ := prop["items"].(map[string]any)
		if ref, ok := items["$ref"].(string); ok {
			defs, _ := spec.InputSchema["$defs"].(map[string]any)
			items, _ = defs[strings.TrimPrefix(ref, "#/$defs/")].(map[string]any)
		}
		props, _ := items["properties"].(map[string]any)
		prop, _ = props[nested].(map[string]any)
	}
	desc, _ := prop["description"].(string)
	return desc
}

// TestUsage_V321Facts pins the sentences checked against Arcane v3.2.1's
// internal/group, each a fact the v3.2.0 notes got wrong or left out.
func TestUsage_V321Facts(t *testing.T) {
	for _, c := range []struct {
		id, want string
	}{
		// CountMembers counts distinct user_id over every source.
		{group.ActionList, "memberCount (distinct users, manual or synced)"},
		// create runs in one transaction and refuses unknown IDs with
		// ErrInvalidRoleAssignment (400); empty lists are skipped (len > 0).
		{group.ActionCreate, "all or nothing: an unknown user, role or environment answers 400 and creates nothing"},
		{group.ActionCreate, "Empty lists set nothing."},
		{group.ActionCreate, "a name another group has answers 409"},
		// Only manual group assignments exist, so roleAssignments replaces all.
		{group.ActionUpdate, "roleAssignments every role assignment of the group"},
		{group.ActionUpdate, "even empty or null"},
		{group.ActionMembersGet, "listed once per source"},
		{group.ActionMembersGet, "ordered by username"},
		{group.ActionMembersGet, "scim for one an identity provider set over SCIM"},
		{group.ActionMembersSet, "Memberships an OIDC or LDAP claim synced or an identity provider set over SCIM stay"},
		{group.ActionUpdate, "or an identity provider set over SCIM stay"},
		{group.ActionMembersSet, "synced members included"},
		{group.ActionRoleAssignmentsGet, "source (manual: Arcane v3.3.1 creates no other)"},
		{group.ActionRoleAssignmentsGet, "environmentId with resourceType and resourceId for one resource in it"},
		{group.ActionRoleAssignmentsSet, "an incomplete resource scope, answers 400"},
		{group.ActionIdpMappingList, "source (manual: Arcane v3.3.1 creates no other)"},
		// LoadClaimGroupsInDB lowercases and trims, extractOidcGroups reads
		// the oidcGroupsClaim setting, LDAP syncs only in SyncAll.
		{group.ActionIdpMappingCreate, "compared trimmed and without regard to case"},
		{group.ActionIdpMappingCreate, "the oidcGroupsClaim setting names (groups by default)"},
		// The unique index refuses the row and v3.4.2 classifies it as a
		// conflict (group/service.go:505-508), v3.4.1 answered 500.
		{group.ActionIdpMappingCreate, "the same pair twice, claimValue compared trimmed, answers 409 Group IdP mapping already exists (since Arcane v3.4.2)"},
		{group.ActionIdpMappingDelete, "Arcane refuses with 409 a mapping of source env, but v3.2.1 creates none."},
		{group.ActionIdpMappingDelete, "An unknown id answers 404."},
	} {
		if got := usageOf(t, c.id); !strings.Contains(got, c.want) {
			t.Errorf("%s usage lacks %q:\n%s", c.id, c.want, got)
		}
	}
	// v3.2.0 notes claimed IdP-synced role assignments and env mappings.
	if got := usageOf(t, group.ActionUpdate); strings.Contains(got, "assignments are kept") {
		t.Errorf("group.update usage still claims synced assignments: %s", got)
	}
	if got := usageOf(t, group.ActionIdpMappingList); strings.Contains(got, "env for one Arcane's configuration manages") {
		t.Errorf("group.idp_mapping_list usage still claims env mappings: %s", got)
	}
	for _, c := range []struct {
		id, path, want string
	}{
		{group.ActionCreate, "name", "a call without it answers 400, and one of only spaces 422"},
		{group.ActionUpdate, "name", "one of only spaces answers 422"},
		{group.ActionRoleAssignmentsSet, "assignments[].environmentId", "comes earlier in the list, which makes it a repeat that is dropped"},
		{group.ActionCreate, "memberUserIds", "an ID that matches no user answers 400 with nothing changed"},
		{group.ActionCreate, "roleAssignments[].roleId", "An ID that matches no role answers 400"},
		{group.ActionUpdate, "roleAssignments[].environmentId", "an empty string is looked up as an environment and answers 400"},
		{group.ActionUpdate, "memberUserIds", "an empty or null list removes them all"},
		{group.ActionRoleAssignmentsSet, "assignments[].resourceType", "needs environmentId and resourceId too"},
		{group.ActionRoleAssignmentsSet, "assignments[].resourceId", "`gitops.list`"},
		{group.ActionMembersSet, "userIds", "Blank and repeated IDs are dropped"},
		{group.ActionIdpMappingList, "groupId", "gives an empty list, not an error"},
		{group.ActionIdpMappingCreate, "groupId", "Arcane needs it although the schema marks it optional"},
		{group.ActionList, "sort", "name or createdAt"},
	} {
		if got := paramNote(t, c.id, c.path); !strings.Contains(got, c.want) {
			t.Errorf("%s %s note = %q, want %q", c.id, c.path, got, c.want)
		}
	}
}

// TestUpdate_SendsOnlyTheSubmittedFields: Arcane v3.2.1's UpdateGroup tells
// a field left out from a submitted one by the raw body's keys, so the
// call sends exactly the arguments given, a null list as null.
func TestUpdate_SendsOnlyTheSubmittedFields(t *testing.T) {
	spec := lookup(t, group.ActionUpdate)
	for _, args := range []map[string]any{
		{"description": "Owns production"},
		{"memberUserIds": nil},
		{"name": "Platform", "roleAssignments": []any{map[string]any{"roleId": "role_viewer", "environmentId": "0"}}},
	} {
		body := map[string]any{}
		c := arcaneAt(t, http.MethodPatch, "/api/groups/g1", `{"success":true,"data":{"id":"g1","name":"Platform","memberCount":0,"roleAssignmentCount":0}}`, body, nil)
		call := map[string]any{"id": "g1"}
		maps.Copy(call, args)
		if _, err := spec.Run(context.Background(), &toolutil.Deps{Client: c, EnvironmentID: "0"}, call); err != nil {
			t.Fatalf("Run %v: %v", args, err)
		}
		if !reflect.DeepEqual(body, args) {
			t.Errorf("body = %#v, want %#v", body, args)
		}
	}
}

// TestIdpMappingList_FiltersByGroup: groupId goes in the query string of
// the global GET /groups/idp-mappings, and nothing else does.
func TestIdpMappingList_FiltersByGroup(t *testing.T) {
	spec := lookup(t, group.ActionIdpMappingList)
	if _, takes := toolutil.SchemaProperties(spec.InputSchema)["environmentId"]; takes {
		t.Fatal("group.idp_mapping_list takes environmentId: the route is global")
	}
	var query string
	c := arcaneAt(t, http.MethodGet, "/api/groups/idp-mappings", `{"success":true,"data":[]}`, nil, &query)
	if _, err := spec.Run(context.Background(), &toolutil.Deps{Client: c, EnvironmentID: "0"}, map[string]any{"groupId": "g1"}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if query != "groupId=g1" {
		t.Fatalf("query = %q, want groupId=g1", query)
	}
}
