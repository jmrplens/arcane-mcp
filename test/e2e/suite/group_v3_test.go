// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

// Scenarios of the group domain for Arcane v3.2.1 on manager a: groups with
// their manual members and role assignments, the replace-the-list calls and
// their refusals, IdP claim mappings with fake claims, the permission a
// group grants its members, and the delete that takes everything with it,
// on every surface.
//
// Groups, users, roles and IdP mappings are manager-wide: every resource
// here is named mcpe2e-group-<run>-<surface>-<label>, only users and a role
// of the scenario's own join its groups (beside the read-only built-in
// role_viewer), and every read filters by those names or ids.

// grViewer is the read-only built-in role (groups:list and groups:read among
// its permissions).
const grViewer = "role_viewer"

// grName is a resource name of this domain's scenarios, unique to the run
// and surface: mcpe2e-group-<run>-<surface>-<label>.
func grName(t *T, label string) string {
	return fmt.Sprintf("mcpe2e-group-%s-%s-%s", runID, t.Surface[:3], label)
}

// grFail runs an action that must fail and checks the error says every want
// (case-insensitive).
func grFail(t *T, id string, params map[string]any, confirm bool, want ...string) {
	t.Helper()
	msg := t.MustFail(id, params, confirm)
	for _, w := range want {
		if !strings.Contains(strings.ToLower(msg), strings.ToLower(w)) {
			t.Fatalf("%s(%v) = %s, want it to say %q", id, params, msg, w)
		}
	}
}

// grFixture is what one surface's scenario shares: three users and a role of
// its own, and two groups.
type grFixture struct {
	u1, u2, u3 identityUser
	roleID     string
	a, b       string // group IDs
}

// grNewUser creates a local user named grName(label) and deletes it at the
// end of the scenario (its memberships go with it).
func grNewUser(t *T, label string) identityUser {
	t.Helper()
	name := grName(t, label)
	data := t.Must("user.create", map[string]any{
		"username": name, "password": identityPassword,
		"displayName": "E2E group " + label, "email": name + "@example.test",
	})
	id := Str(data, "id")
	if id == "" || Str(data, "username") != name {
		t.Fatalf("user.create returned %v", data)
	}
	t.Cleanup("user.delete", map[string]any{"userId": id})
	return identityUser{ID: id, Username: name, Password: identityPassword}
}

// grUsernames returns the username of every member item, in order.
func grUsernames(items []map[string]any) []string {
	out := make([]string, 0, len(items))
	for _, it := range items {
		out = append(out, Str(it, "username"))
	}
	return out
}

// grMembers reads a group's members.
func grMembers(t *T, groupID string) []map[string]any {
	t.Helper()
	return Items(t.Must("group.members_get", map[string]any{"id": groupID}))
}

// grRoles reads a group's role assignments.
func grRoles(t *T, groupID string) []map[string]any {
	t.Helper()
	return Items(t.Must("group.role_assignments_get", map[string]any{"id": groupID}))
}

// grScope renders an assignment as roleId/environmentId/resourceType/resourceId.
func grScope(it map[string]any) string {
	return strings.Join([]string{Str(it, "roleId"), Str(it, "environmentId"), Str(it, "resourceType"), Str(it, "resourceId")}, "/")
}

// grScopes renders every assignment, sorted.
func grScopes(items []map[string]any) []string {
	out := make([]string, 0, len(items))
	for _, it := range items {
		out = append(out, grScope(it))
	}
	slices.Sort(out)
	return out
}

// TestGroupV3 runs every group action with the effects and refusals the
// v3.2.1 text names.
func TestGroupV3(t *testing.T) {
	EachSurface(t, func(t *T) {
		fx := grSetup(t)
		grCreate(t, fx)
		grGet(t, fx)
		grList(t, fx)
		grUpdate(t, fx)
		grMembersSet(t, fx)
		grRolesSet(t, fx)
		grAccess(t, fx)
		grMappings(t, fx)
		grDelete(t, fx)
	})
}

// grSetup creates the scenario's users and its custom role.
func grSetup(t *T) *grFixture {
	t.Helper()
	fx := &grFixture{u1: grNewUser(t, "u1"), u2: grNewUser(t, "u2"), u3: grNewUser(t, "u3")}
	role := t.Must("role.create", map[string]any{"name": grName(t, "role"), "permissions": []any{"groups:list", "groups:read"}})
	fx.roleID = Str(role, "id")
	if fx.roleID == "" {
		t.Fatalf("role.create = %v", role)
	}
	t.Cleanup("role.delete", map[string]any{"id": fx.roleID})
	return fx
}

// grCreate: the service needs a name, one transaction creates nothing on an
// unknown member, a taken name answers 409, and the answer carries counts,
// never the lists.
func grCreate(t *T, fx *grFixture) {
	t.Helper()
	// A missing name: 400 from the service's normalisation ("name: must
	// contain at least 1 characters"). Only spaces: Arcane trims the body
	// before its schema check, which answers 422.
	grFail(t, "group.create", map[string]any{"description": "no name"}, false, "400", "name")
	grFail(t, "group.create", map[string]any{"name": "   "}, false, "422", "body.name")
	ghost := grName(t, "ghost")
	grFail(t, "group.create", map[string]any{"name": ghost, "memberUserIds": []any{fx.u1.ID, grName(t, "nouser")}}, false,
		"does not exist")
	if got := Items(t.Must("group.list", map[string]any{"search": ghost})); len(got) != 0 {
		t.Fatalf("group.create refused for an unknown member still created %v", got)
	}

	a := t.Must("group.create", map[string]any{
		"name": grName(t, "a"), "description": "mcpe2e alpha " + t.Surface,
		"memberUserIds":   []any{fx.u1.ID},
		"roleAssignments": []any{map[string]any{"roleId": grViewer}},
	})
	fx.a = Str(a, "id")
	if fx.a == "" {
		t.Fatalf("group.create = %v", a)
	}
	t.Cleanup("group.delete", map[string]any{"id": fx.a})
	if Str(a, "name") != grName(t, "a") || coreNum(a, "memberCount") != 1 || coreNum(a, "roleAssignmentCount") != 1 {
		t.Fatalf("group.create = %s, want the name with memberCount 1 and roleAssignmentCount 1", coreJSON(a))
	}
	if _, ok := a["memberUserIds"]; ok {
		t.Fatalf("group.create answered the member list: %s", coreJSON(a))
	}

	b := t.Must("group.create", map[string]any{"name": grName(t, "b"), "memberUserIds": []any{}, "roleAssignments": []any{}})
	fx.b = Str(b, "id")
	if fx.b == "" {
		t.Fatalf("group.create = %v", b)
	}
	t.Cleanup("group.delete", map[string]any{"id": fx.b})
	if coreNum(b, "memberCount") != 0 || coreNum(b, "roleAssignmentCount") != 0 {
		t.Fatalf("group.create with empty lists = %s, want both counts 0", coreJSON(b))
	}
	grFail(t, "group.create", map[string]any{"name": grName(t, "a")}, false, "already in use")
}

// grGet: group A as created, with its member and its grant, and 404 for an
// unknown id.
func grGet(t *T, fx *grFixture) {
	t.Helper()
	got := t.Must("group.get", map[string]any{"id": fx.a})
	if Str(got, "name") != grName(t, "a") || Str(got, "description") != "mcpe2e alpha "+t.Surface ||
		coreNum(got, "memberCount") != 1 || coreNum(got, "roleAssignmentCount") != 1 || Str(got, "createdAt") == "" {
		t.Fatalf("group.get = %s", coreJSON(got))
	}
	grFail(t, "group.get", map[string]any{"id": grName(t, "nogroup")}, false, "not found")
	if m := grMembers(t, fx.a); len(m) != 1 || Str(m[0], "userId") != fx.u1.ID || Str(m[0], "source") != "manual" ||
		Str(m[0], "username") != fx.u1.Username || Str(m[0], "email") != fx.u1.Username+"@example.test" {
		t.Fatalf("group.members_get after create = %s", coreJSON(m))
	}
	if r := grRoles(t, fx.a); len(r) != 1 || grScope(r[0]) != grViewer+"///" || Str(r[0], "source") != "manual" {
		t.Fatalf("group.role_assignments_get after create = %s", coreJSON(r))
	}
}

// grList: search on name or description, sort by name both ways.
func grList(t *T, fx *grFixture) {
	t.Helper()
	prefix := grName(t, "")
	names := func(params map[string]any) []string {
		var out []string
		for _, it := range Items(t.Must("group.list", params)) {
			out = append(out, Str(it, "name"))
		}
		return out
	}
	if got := names(map[string]any{"search": prefix, "sort": "name", "order": "asc"}); !slices.Equal(got, []string{grName(t, "a"), grName(t, "b")}) {
		t.Fatalf("group.list sorted by name asc = %v", got)
	}
	if got := names(map[string]any{"search": prefix, "sort": "name", "order": "desc"}); !slices.Equal(got, []string{grName(t, "b"), grName(t, "a")}) {
		t.Fatalf("group.list sorted by name desc = %v", got)
	}
	// The description matches too.
	if got := names(map[string]any{"search": "mcpe2e alpha " + t.Surface}); !slices.Equal(got, []string{grName(t, "a")}) {
		t.Fatalf("group.list searching the description = %v", got)
	}
	row := FindItem(Items(t.Must("group.list", map[string]any{"search": prefix})), "id", fx.a)
	if row == nil || coreNum(row, "memberCount") != 1 || coreNum(row, "roleAssignmentCount") != 1 {
		t.Fatalf("group.list row of A = %v", row)
	}
}

// grUpdate: a plain call changes only the fields passed; a member or role
// list needs confirm, replaces the whole list, and null empties it.
func grUpdate(t *T, fx *grFixture) {
	t.Helper()
	up := t.Must("group.update", map[string]any{"id": fx.a, "description": "mcpe2e changed"})
	if Str(up, "name") != grName(t, "a") || Str(up, "description") != "mcpe2e changed" || coreNum(up, "memberCount") != 1 {
		t.Fatalf("group.update of the description = %s", coreJSON(up))
	}
	grFail(t, "group.update", map[string]any{"id": fx.a, "memberUserIds": []any{fx.u2.ID}}, false,
		"destructive when", "replaces every manual member")
	grFail(t, "group.update", map[string]any{"id": fx.a, "roleAssignments": []any{}}, false, "destructive when")
	if m := grUsernames(grMembers(t, fx.a)); !slices.Equal(m, []string{fx.u1.Username}) {
		t.Fatalf("a refused group.update changed the members: %v", m)
	}

	t.MustConfirm("group.update", map[string]any{"id": fx.a, "memberUserIds": []any{fx.u2.ID}})
	if m := grUsernames(grMembers(t, fx.a)); !slices.Equal(m, []string{fx.u2.Username}) {
		t.Fatalf("group.update memberUserIds [u2] left members %v, want u2 alone", m)
	}
	if r := grRoles(t, fx.a); len(r) != 1 {
		t.Fatalf("group.update of the members changed the role assignments: %s", coreJSON(r))
	}
	up = t.MustConfirm("group.update", map[string]any{"id": fx.a, "roleAssignments": []any{}})
	if coreNum(up, "roleAssignmentCount") != 0 || coreNum(up, "memberCount") != 1 || len(grRoles(t, fx.a)) != 0 {
		t.Fatalf("group.update roleAssignments [] = %s", coreJSON(up))
	}
	up = t.MustConfirm("group.update", map[string]any{"id": fx.a, "memberUserIds": nil})
	if coreNum(up, "memberCount") != 0 || len(grMembers(t, fx.a)) != 0 {
		t.Fatalf("group.update memberUserIds null = %s, want no member left", coreJSON(up))
	}
	// Name: taken 409, only spaces 400, renamed keeps the description.
	grFail(t, "group.update", map[string]any{"id": fx.a, "name": grName(t, "b")}, false, "already in use")
	grFail(t, "group.update", map[string]any{"id": fx.a, "name": "   "}, false, "422", "body.name")
	up = t.Must("group.update", map[string]any{"id": fx.b, "name": grName(t, "b2")})
	if Str(up, "name") != grName(t, "b2") {
		t.Fatalf("group.update of the name = %s", coreJSON(up))
	}
	if got := t.Must("group.get", map[string]any{"id": fx.a}); Str(got, "name") != grName(t, "a") || Str(got, "description") != "mcpe2e changed" {
		t.Fatalf("group.get after the refused renames = %s", coreJSON(got))
	}
}

// grMembersSet: always confirmed, trims and drops repeats, refuses an
// unknown user with nothing changed, and [] empties the group.
func grMembersSet(t *T, fx *grFixture) {
	t.Helper()
	grFail(t, "group.members_set", map[string]any{"id": fx.b, "userIds": []any{fx.u1.ID}}, false, "left out of userIds")
	set := Items(t.MustConfirm("group.members_set", map[string]any{"id": fx.b, "userIds": []any{fx.u2.ID, fx.u1.ID, " " + fx.u1.ID + " ", " "}}))
	if got := grUsernames(set); !slices.Equal(got, []string{fx.u1.Username, fx.u2.Username}) {
		t.Fatalf("group.members_set [u2 u1 u1 blank] = %s, want u1 and u2 by username", coreJSON(set))
	}
	for _, m := range set {
		if Str(m, "source") != "manual" || Str(m, "groupId") != fx.b || Str(m, "displayName") == "" {
			t.Fatalf("group.members_set member = %s", coreJSON(m))
		}
	}
	if got := t.Must("group.get", map[string]any{"id": fx.b}); coreNum(got, "memberCount") != 2 {
		t.Fatalf("group.get after two members = %s", coreJSON(got))
	}
	t.MustConfirm("group.members_set", map[string]any{"id": fx.b, "userIds": []any{fx.u2.ID}})
	if got := grUsernames(grMembers(t, fx.b)); !slices.Equal(got, []string{fx.u2.Username}) {
		t.Fatalf("group.members_set [u2] left %v", got)
	}
	grFail(t, "group.members_set", map[string]any{"id": fx.b, "userIds": []any{fx.u1.ID, grName(t, "nouser")}}, true, "does not exist")
	if got := grUsernames(grMembers(t, fx.b)); !slices.Equal(got, []string{fx.u2.Username}) {
		t.Fatalf("a refused group.members_set changed the members to %v", got)
	}
	if set = Items(t.MustConfirm("group.members_set", map[string]any{"id": fx.b, "userIds": []any{}})); len(set) != 0 {
		t.Fatalf("group.members_set [] = %s", coreJSON(set))
	}
	if got := t.Must("group.get", map[string]any{"id": fx.b}); coreNum(got, "memberCount") != 0 {
		t.Fatalf("group.get after members_set [] = %s", coreJSON(got))
	}
}

// grRolesSet: always confirmed, every scope kept, repeats dropped, each
// invalid scope refused with nothing changed, and [] removes them all.
func grRolesSet(t *T, fx *grFixture) {
	t.Helper()
	env := t.EnvID()
	fake := grName(t, "proj")
	grFail(t, "group.role_assignments_set", map[string]any{"id": fx.b, "assignments": []any{}}, false, "left out of assignments")
	set := Items(t.MustConfirm("group.role_assignments_set", map[string]any{"id": fx.b, "assignments": []any{
		map[string]any{"roleId": grViewer},
		map[string]any{"roleId": grViewer, "environmentId": env},
		map[string]any{"roleId": grViewer, "environmentId": env, "resourceType": "project", "resourceId": fake},
		map[string]any{"roleId": grViewer, "environmentId": env},
		map[string]any{"roleId": fx.roleID},
	}}))
	want := []string{
		fx.roleID + "///",
		grViewer + "///",
		grViewer + "/" + env + "//",
		grViewer + "/" + env + "/project/" + fake,
	}
	slices.Sort(want)
	if got := grScopes(set); !slices.Equal(got, want) {
		t.Fatalf("group.role_assignments_set = %v, want %v (repeat dropped)", got, want)
	}
	if got := grScopes(grRoles(t, fx.b)); !slices.Equal(got, want) {
		t.Fatalf("group.role_assignments_get = %v, want %v", got, want)
	}
	for _, bad := range []struct {
		a    map[string]any
		want string
	}{
		{map[string]any{"roleId": grName(t, "norole")}, "does not exist"},
		{map[string]any{"roleId": grViewer, "environmentId": grName(t, "noenv")}, "does not exist"},
		{map[string]any{"roleId": grViewer, "environmentId": ""}, `environment "" does not exist`},
		{map[string]any{"roleId": grViewer, "environmentId": env, "resourceType": "project"}, "must both be set"},
		{map[string]any{"roleId": grViewer, "resourceType": "project", "resourceId": fake}, "require an environmentId"},
	} {
		grFail(t, "group.role_assignments_set", map[string]any{"id": fx.b, "assignments": []any{bad.a, map[string]any{"roleId": grViewer}}}, true, bad.want)
	}
	if got := grScopes(grRoles(t, fx.b)); !slices.Equal(got, want) {
		t.Fatalf("refused group.role_assignments_set calls changed the assignments to %v", got)
	}
	// Arcane drops repeats before it checks the environments, and its repeat
	// key reads an empty environmentId as none: after the same global grant,
	// "" is dropped instead of refused.
	set = Items(t.MustConfirm("group.role_assignments_set", map[string]any{"id": fx.b, "assignments": []any{
		map[string]any{"roleId": grViewer}, map[string]any{"roleId": grViewer, "environmentId": ""},
	}}))
	if got := grScopes(set); !slices.Equal(got, []string{grViewer + "///"}) {
		t.Fatalf("group.role_assignments_set [global, environmentId \"\"] = %v, want the global grant alone", got)
	}
	if set = Items(t.MustConfirm("group.role_assignments_set", map[string]any{"id": fx.b, "assignments": []any{}})); len(set) != 0 {
		t.Fatalf("group.role_assignments_set [] = %s", coreJSON(set))
	}
	if got := t.Must("group.get", map[string]any{"id": fx.b}); coreNum(got, "roleAssignmentCount") != 0 {
		t.Fatalf("group.get after role_assignments_set [] = %s", coreJSON(got))
	}
}

// grAccess: a user of its own, with no assignment, is refused group.list
// until it is a member of a group granting the scenario's role
// (groups:list, groups:read) globally, and refused again once it leaves.
func grAccess(t *T, fx *grFixture) {
	t.Helper()
	if asg := Items(t.Must("role.user_assignments_get", map[string]any{"userId": fx.u3.ID})); len(asg) != 0 {
		t.Fatalf("a new user already holds role assignments %s: the refusal below would mean nothing", coreJSON(asg))
	}
	as := identitySession(t, fx.u3)
	grFail(as, "group.list", map[string]any{"search": grName(t, "")}, false, "groups:list")

	t.MustConfirm("group.role_assignments_set", map[string]any{"id": fx.b, "assignments": []any{map[string]any{"roleId": fx.roleID}}})
	t.MustConfirm("group.members_set", map[string]any{"id": fx.b, "userIds": []any{fx.u3.ID}})
	t.Eventually(15*time.Second, "the group's role to let its member list groups", func() bool {
		res := as.Attempt("group.list", map[string]any{"search": grName(t, "")}, false)
		return !res.IsError && FindItem(Items(res.Data), "id", fx.b) != nil
	})
	if got := as.Must("group.get", map[string]any{"id": fx.b}); Str(got, "name") != grName(t, "b2") {
		t.Fatalf("group.get as the member = %s", coreJSON(got))
	}
	if got := grUsernames(Items(as.Must("group.members_get", map[string]any{"id": fx.b}))); !slices.Equal(got, []string{fx.u3.Username}) {
		t.Fatalf("group.members_get as the member = %v", got)
	}
	// Writes stay a global admin's.
	as.MustFail("group.update", map[string]any{"id": fx.b, "description": "not mine"}, false)

	t.MustConfirm("group.members_set", map[string]any{"id": fx.b, "userIds": []any{}})
	t.Eventually(15*time.Second, "the former member to lose groups:list", func() bool {
		res := as.Attempt("group.list", map[string]any{"search": grName(t, "")}, false)
		return res.IsError && strings.Contains(res.Text, "groups:list")
	})
	t.MustConfirm("group.role_assignments_set", map[string]any{"id": fx.b, "assignments": []any{}})
}

// grMappings: fake claims mapped to the scenario's groups, the refusals,
// the filtered list and the delete.
func grMappings(t *T, fx *grFixture) {
	t.Helper()
	c1, c2 := grName(t, "claim-a"), grName(t, "claim-b")
	mk := func(claim, group string) string {
		m := t.Must("group.idp_mapping_create", map[string]any{"claimValue": claim, "groupId": group})
		id := Str(m, "id")
		if id == "" || Str(m, "claimValue") != claim || Str(m, "groupId") != group || Str(m, "source") != "manual" {
			t.Fatalf("group.idp_mapping_create(%s, %s) = %s", claim, group, coreJSON(m))
		}
		// No cleanup of its own: the group's delete takes its mappings.
		return id
	}
	m1, m2, m3 := mk(c1, fx.a), mk(c1, fx.b), mk(c2, fx.a)

	// The same pair twice, the claim value compared trimmed, is a conflict
	// (group/service.go:505-508). v3.4.1 answered 500 with the database's
	// UNIQUE constraint text.
	if msg := t.MustFail("group.idp_mapping_create", map[string]any{"claimValue": "  " + c1 + " ", "groupId": fx.a}, false); statusOf(msg) != 409 ||
		!strings.Contains(msg, "Group IdP mapping already exists") {
		t.Fatalf("group.idp_mapping_create of a mapping that exists = %s, want 409 Group IdP mapping already exists", msg)
	}
	// An unknown group: 400, worded as a role assignment (role.VerifyIDsExist).
	grFail(t, "group.idp_mapping_create", map[string]any{"claimValue": c1, "groupId": grName(t, "nogroup")}, false, "400", "does not exist")
	grFail(t, "group.idp_mapping_create", map[string]any{"groupId": fx.a}, false, "claim value is required")
	// The claim value is stored trimmed.
	m4 := t.Must("group.idp_mapping_create", map[string]any{"claimValue": " " + c2 + "  ", "groupId": fx.b})
	if Str(m4, "claimValue") != c2 {
		t.Fatalf("group.idp_mapping_create with spaces around the claim = %s, want it trimmed", coreJSON(m4))
	}

	ids := func(params map[string]any) []string {
		var out []string
		for _, it := range Items(t.Must("group.idp_mapping_list", params)) {
			out = append(out, Str(it, "id"))
		}
		return out
	}
	if got := ids(map[string]any{"groupId": fx.a}); !slices.Equal(got, []string{m1, m3}) {
		t.Fatalf("group.idp_mapping_list of A = %v, want [%s %s] by claimValue", got, m1, m3)
	}
	if got := ids(map[string]any{"groupId": fx.b}); !slices.Equal(got, []string{m2, Str(m4, "id")}) {
		t.Fatalf("group.idp_mapping_list of B = %v, want [%s %s] by claimValue", got, m2, Str(m4, "id"))
	}
	if got := ids(map[string]any{"groupId": grName(t, "nogroup")}); len(got) != 0 {
		t.Fatalf("group.idp_mapping_list of an unknown group = %v, want none", got)
	}
	// Without groupId it is the manager's whole list (other agents' mappings
	// too): only check ours are in it.
	all := ids(nil)
	for _, id := range []string{m1, m2, m3} {
		if !slices.Contains(all, id) {
			t.Fatalf("group.idp_mapping_list without groupId misses %s", id)
		}
	}

	grFail(t, "group.idp_mapping_delete", map[string]any{"id": m3}, false, "next OIDC sign-in")
	if got := t.MustConfirm("group.idp_mapping_delete", map[string]any{"id": m3}); !strings.Contains(Str(got, "message"), "deleted") {
		t.Fatalf("group.idp_mapping_delete = %s", coreJSON(got))
	}
	if got := ids(map[string]any{"groupId": fx.a}); !slices.Equal(got, []string{m1}) {
		t.Fatalf("group.idp_mapping_list of A after the delete = %v", got)
	}
	grFail(t, "group.idp_mapping_delete", map[string]any{"id": m3}, true, "not found")
}

// grDelete: the delete takes the group's members, assignments and mappings
// with it.
func grDelete(t *T, fx *grFixture) {
	t.Helper()
	t.MustConfirm("group.update", map[string]any{"id": fx.a, "memberUserIds": []any{fx.u1.ID}, "roleAssignments": []any{map[string]any{"roleId": grViewer}}})
	grFail(t, "group.delete", map[string]any{"id": fx.a}, false, "memberships, role assignments and IdP claim mappings")
	if got := t.MustConfirm("group.delete", map[string]any{"id": fx.a}); Str(got, "message") != "group deleted" {
		t.Fatalf("group.delete = %s", coreJSON(got))
	}
	grFail(t, "group.get", map[string]any{"id": fx.a}, false, "not found")
	if FindItem(Items(t.Must("group.list", map[string]any{"search": grName(t, "")})), "id", fx.a) != nil {
		t.Fatalf("group.list still lists the deleted group %s", fx.a)
	}
	if got := Items(t.Must("group.idp_mapping_list", map[string]any{"groupId": fx.a})); len(got) != 0 {
		t.Fatalf("the deleted group's IdP mappings stayed: %s", coreJSON(got))
	}
	grFail(t, "group.delete", map[string]any{"id": fx.a}, true, "not found")
}
