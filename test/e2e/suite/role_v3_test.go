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

// Scenarios of the role domain on Arcane v3.2.1: the permission manifest,
// custom roles created, listed, read, renamed and narrowed (role.update asks
// for confirmation only when it passes permissions), the permissions Arcane
// adds on save in the manifest's order, a user's manual assignments (global,
// environment and resource grants) and what they grant a signed-in user,
// assignedUserCount with a group, and role.delete's cascade over user and
// group assignments and OIDC role mappings, refused while a federated
// credential uses the role.
//
// Roles are manager-wide: the scenarios run on manager b, create roles,
// users, groups, mappings and credentials of their own named
// mcpe2e-role-<run>-<surface>-<label>, and never touch a built-in role, the
// estate admin or its keys (no refused update or delete of a built-in role
// is sent either).

// roleUnknownID is a UUID no role, user or assignment has.
const roleUnknownID = "00000000-0000-4000-8000-000000000000"

// roleName is a resource name of this domain's v3 scenarios, unique to the
// run and surface.
func roleName(t *T, label string) string {
	return fmt.Sprintf("mcpe2e-role-%s-%s-%s", runID, t.Surface[:3], label)
}

// roleWant fails unless msg contains every want, ignoring case.
func roleWant(t *T, what, msg string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(strings.ToLower(msg), strings.ToLower(w)) {
			t.Fatalf("%s: %q lacks %q", what, msg, w)
		}
	}
}

// roleStrings is a string list field of data.
func roleStrings(data map[string]any, field string) []string {
	raw, _ := data[field].([]any)
	out := make([]string, 0, len(raw))
	for _, r := range raw {
		if s, ok := r.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// roleAny is a string slice as the []any of a JSON argument.
func roleAny(s []string) []any {
	out := make([]any, len(s))
	for i, v := range s {
		out[i] = v
	}
	return out
}

// roleManifest is role.permissions read once: every permission string in
// manifest order and what each one requires.
type roleManifest struct {
	order    []string
	requires map[string][]string
}

// roleReadManifest reads role.permissions through t and checks its shape.
func roleReadManifest(t *T) roleManifest {
	t.Helper()
	data := t.Must("role.permissions", nil)
	m := roleManifest{requires: map[string][]string{}}
	resources, _ := data["resources"].([]any)
	for _, r := range resources {
		res, _ := r.(map[string]any)
		if scope := Str(res, "scope"); scope != "global" && scope != "env" {
			t.Fatalf("role.permissions: resource %s has scope %q", Str(res, "key"), scope)
		}
		actions, _ := res["actions"].([]any)
		for _, a := range actions {
			act, _ := a.(map[string]any)
			perm := Str(act, "permission")
			// The permission is the resource's key and a verb, which is not
			// always the action's key (projects:jobs:run has key jobs-run).
			if !strings.HasPrefix(perm, Str(res, "key")+":") || Str(act, "key") == "" {
				t.Fatalf("role.permissions: action %v of resource %s", act, Str(res, "key"))
			}
			m.order = append(m.order, perm)
			m.requires[perm] = roleStrings(act, "requires")
		}
	}
	if len(resources) < 30 || len(m.order) < 200 {
		t.Fatalf("role.permissions: only %d resources and %d permissions", len(resources), len(m.order))
	}
	if !slices.Contains(m.requires["users:read"], "users:list") {
		t.Fatalf("role.permissions: users:read requires %v, want users:list among them", m.requires["users:read"])
	}
	var presets []string
	raw, _ := data["presets"].([]any)
	for _, p := range raw {
		if pm, ok := p.(map[string]any); ok {
			presets = append(presets, Str(pm, "key"))
		}
	}
	if !slices.Contains(presets, "editor") || !slices.Contains(presets, "global-admin") {
		t.Fatalf("role.permissions: presets %v", presets)
	}
	if s, _ := data["accessSurfaces"].([]any); len(s) < 20 {
		t.Fatalf("role.permissions: %d access surfaces", len(s))
	}
	return m
}

// expand is what Arcane stores for perms: each permission with everything
// it requires, in manifest order.
func (m roleManifest) expand(perms ...string) []string {
	want := map[string]bool{}
	for _, p := range perms {
		want[p] = true
		for _, r := range m.requires[p] {
			want[r] = true
		}
	}
	var out []string
	for _, p := range m.order {
		if want[p] {
			out = append(out, p)
		}
	}
	return out
}

// roleCreate creates a custom role and deletes it at the end.
func roleCreate(t *T, label, description string, perms ...string) map[string]any {
	t.Helper()
	params := map[string]any{"name": roleName(t, label), "permissions": roleAny(perms)}
	if description != "" {
		params["description"] = description
	}
	r := t.Must("role.create", params)
	id := Str(r, "id")
	if len(id) != 36 || Str(r, "name") != roleName(t, label) {
		t.Fatalf("role.create = %v", r)
	}
	t.Cleanup("role.delete", map[string]any{"id": id})
	return r
}

// roleUser is a local user of the scenario, deleted at the end.
func roleUser(t *T, label string) identityUser {
	t.Helper()
	name := roleName(t, label)
	data := t.Must("user.create", map[string]any{
		"username": name, "password": identityPassword,
		"displayName": "E2E role " + label, "email": name + "@example.test",
	})
	id := Str(data, "id")
	if id == "" || Str(data, "username") != name {
		t.Fatalf("user.create returned %v", data)
	}
	t.Cleanup("user.delete", map[string]any{"userId": id})
	return identityUser{ID: id, Username: name, Password: identityPassword}
}

// roleAssignments is role.user_assignments_get's items for userID.
func roleAssignments(t *T, userID string) []map[string]any {
	t.Helper()
	return Items(t.Must("role.user_assignments_get", map[string]any{"userId": userID}))
}

// roleCanListUsers reports whether as may call user.list (users:list).
func roleCanListUsers(as *T) bool {
	return !as.Call("user.list", map[string]any{"limit": 1}, false).IsError
}

// roleRefusal is a call that must fail, and what its error must say.
type roleRefusal struct {
	what    string
	params  map[string]any
	confirm bool
	wants   []string
}

// roleRefuse runs every refusal of action id.
func roleRefuse(t *T, id string, refusals []roleRefusal) {
	t.Helper()
	for _, r := range refusals {
		roleWant(t, id+": "+r.what, t.MustFail(id, r.params, r.confirm), r.wants...)
	}
}

// TestRoleV3_Roles reads the manifest and runs a custom role through
// create, get, list, update and delete, with their refusals.
func TestRoleV3_Roles(t *testing.T) {
	EachSurfaceWith(t, Options{Env: BLocal}, func(t *T) {
		m := roleReadManifest(t)
		s := roleCheckCreate(t, m)
		roleCheckList(t, s)
		roleCheckUpdate(t, m, s)

		// delete asks for confirmation, then the role is gone.
		roleWant(t, "role.delete without confirm", t.MustFail("role.delete", map[string]any{"id": s.idB}, false), "Nothing restores the assignments")
		t.MustConfirm("role.delete", map[string]any{"id": s.idB})
		roleWant(t, "role.get after delete", t.MustFail("role.get", map[string]any{"id": s.idB}, false), "404", "not found")
		roleWant(t, "role.delete of an unknown id", t.MustFail("role.delete", map[string]any{"id": s.idB}, true), "404", "not found")
	})
}

// roleRoles is what TestRoleV3_Roles's steps share: role a (described with
// token) and role b.
type roleRoles struct {
	idA, idB string
	token    string
	wantA    []string
}

// roleCheckCreate creates roles a and b, reads a back and checks create's
// refusals.
func roleCheckCreate(t *T, m roleManifest) roleRoles {
	t.Helper()
	// Arcane adds what each permission requires, in manifest order.
	s := roleRoles{token: "rdesc" + runID + t.Surface[:3]}
	a := roleCreate(t, "a", "e2e role "+s.token, "containers:logs", "projects:deploy")
	s.idA = Str(a, "id")
	s.wantA = m.expand("containers:logs", "projects:deploy")
	if got := roleStrings(a, "permissions"); !slices.Equal(got, s.wantA) {
		t.Fatalf("role.create stored %v, want %v", got, s.wantA)
	}
	for _, p := range []string{"containers:read", "projects:read", "activities:list"} {
		if !slices.Contains(s.wantA, p) {
			t.Fatalf("expected %s among the added permissions: %v", p, s.wantA)
		}
	}
	if Str(a, "builtIn") != "false" || Str(a, "assignedUserCount") != "0" {
		t.Fatalf("role.create = %v", a)
	}
	s.idB = Str(roleCreate(t, "b", "", "settings:read"), "id")
	// A plugin's command can be granted before the plugin is installed, and
	// brings what running one requires. The commands are stored last, in
	// the order sent.
	run, apply := "plugin:mcpe2e-"+runID+":run", "plugin:mcpe2e-"+runID+":apply"
	c := t.Must("role.create", map[string]any{"name": roleName(t, "plugin"), "permissions": []any{run, "settings:read", apply}})
	t.MustConfirm("role.delete", map[string]any{"id": Str(c, "id")})
	got := roleStrings(c, "permissions")
	for _, p := range []string{"settings:read", "plugins:execute"} {
		if !slices.Contains(got, p) {
			t.Fatalf("role.create with %s stored %v, want %s in it", run, got, p)
		}
	}
	if last := got[max(len(got)-2, 0):]; !slices.Equal(last, []string{run, apply}) {
		t.Fatalf("role.create stored %v, want %s and %s last", got, run, apply)
	}

	g := t.Must("role.get", map[string]any{"id": s.idA})
	if Str(g, "name") != roleName(t, "a") || Str(g, "description") != "e2e role "+s.token ||
		!slices.Equal(roleStrings(g, "permissions"), s.wantA) || Str(g, "builtIn") != "false" {
		t.Fatalf("role.get = %v", g)
	}
	roleWant(t, "role.get of an unknown id", t.MustFail("role.get", map[string]any{"id": roleUnknownID}, false), "404", "not found")

	// create's refusals; none leaves a role behind.
	perm := []any{"settings:read"}
	roleRefuse(t, "role.create", []roleRefusal{
		{what: "no name", params: map[string]any{"permissions": perm}, wants: []string{"400"}},
		{what: "blank name", params: map[string]any{"name": "   ", "permissions": perm}, wants: []string{"422"}},
		{what: "no permissions", params: map[string]any{"name": roleName(t, "bad1")}, wants: []string{"400", "at least one permission"}},
		{what: "empty permissions", params: map[string]any{"name": roleName(t, "bad2"), "permissions": []any{}}, wants: []string{"400", "at least one permission"}},
		{what: "unknown permission", params: map[string]any{"name": roleName(t, "bad3"), "permissions": []any{"nope:x"}}, wants: []string{"400", "nope:x"}},
		{what: "long description", params: map[string]any{"name": roleName(t, "bad4"), "description": strings.Repeat("d", 501), "permissions": perm}, wants: []string{"invalid params", "maxLength"}},
		{what: "empty name", params: map[string]any{"name": "", "permissions": perm}, wants: []string{"invalid params", "minLength"}},
		{what: "long name", params: map[string]any{"name": strings.Repeat("n", 101), "permissions": perm}, wants: []string{"invalid params", "maxLength"}},
		{what: "duplicate name", params: map[string]any{"name": roleName(t, "a"), "permissions": perm}, wants: []string{"409", "already in use"}},
	})
	if n := len(Items(t.Must("role.list", map[string]any{"search": roleName(t, "bad"), "limit": -1}))); n != 0 {
		t.Fatalf("a refused role.create left %d roles", n)
	}
	return s
}

// roleCheckList checks role.list's search on name and description, its
// order and the built-in rows.
func roleCheckList(t *T, s roleRoles) {
	t.Helper()
	names := func(params map[string]any) []string {
		var out []string
		for _, it := range Items(t.Must("role.list", params)) {
			out = append(out, Str(it, "name"))
		}
		return out
	}
	prefix := roleName(t, "")
	ab, ba := []string{roleName(t, "a"), roleName(t, "b")}, []string{roleName(t, "b"), roleName(t, "a")}
	for _, c := range []struct {
		params map[string]any
		want   []string
	}{
		{map[string]any{"search": prefix, "sort": "name", "order": "asc"}, ab},
		{map[string]any{"search": prefix, "sort": "name", "order": "desc"}, ba},
		{map[string]any{"search": prefix, "sort": "createdAt", "order": "desc"}, ba},
		{map[string]any{"search": s.token}, ab[:1]},
	} {
		if got := names(c.params); !slices.Equal(got, c.want) {
			t.Fatalf("role.list(%v) = %v, want %v", c.params, got, c.want)
		}
	}
	all := Items(t.Must("role.list", map[string]any{"limit": -1}))
	if admin := FindItem(all, "id", "role_admin"); admin == nil || Str(admin, "builtIn") != "true" {
		t.Fatalf("role.list limit -1 lacks the built-in role_admin: %v", admin)
	}
	// The help names the seven built-in roles.
	var builtIn []string
	for _, it := range all {
		if Str(it, "builtIn") == "true" {
			builtIn = append(builtIn, Str(it, "name"))
		}
	}
	slices.Sort(builtIn)
	if want := []string{"Admin", "Deployer", "Editor", "Monitor", "No-Shell Editor", "Plugin User", "Viewer"}; !slices.Equal(builtIn, want) {
		t.Fatalf("role.list built-in roles = %v, want %v", builtIn, want)
	}
	plugin := roleStrings(FindItem(all, "id", "role_plugin_user"), "permissions")
	slices.Sort(plugin)
	if want := []string{"plugins:execute", "plugins:list", "plugins:read"}; !slices.Equal(plugin, want) {
		t.Fatalf("role_plugin_user grants %v, want %v", plugin, want)
	}
	if it := FindItem(all, "id", s.idB); it == nil || Str(it, "builtIn") != "false" {
		t.Fatalf("role.list limit -1 lacks %s", s.idB)
	}
}

// roleCheckUpdate renames role a, clears its description and replaces its
// permissions, and checks update's refusals.
func roleCheckUpdate(t *T, m roleManifest, s roleRoles) {
	t.Helper()
	// update is a PATCH: a rename keeps the rest, without confirmation.
	up := t.Must("role.update", map[string]any{"id": s.idA, "name": roleName(t, "a2")})
	if Str(up, "name") != roleName(t, "a2") || Str(up, "description") != "e2e role "+s.token || !slices.Equal(roleStrings(up, "permissions"), s.wantA) {
		t.Fatalf("role.update(name) = %v", up)
	}
	if up = t.Must("role.update", map[string]any{"id": s.idA, "description": ""}); Str(up, "description") != "" || Str(up, "name") != roleName(t, "a2") {
		t.Fatalf("role.update(description \"\") = %v", up)
	}
	// Passing permissions replaces the list: it needs confirmation.
	roleWant(t, "role.update permissions without confirm",
		t.MustFail("role.update", map[string]any{"id": s.idA, "permissions": []any{"users:read"}}, false),
		"destructive when", "whole permission list is replaced")
	if p := roleStrings(t.Must("role.get", map[string]any{"id": s.idA}), "permissions"); !slices.Equal(p, s.wantA) {
		t.Fatalf("a refused role.update changed the permissions: %v", p)
	}
	narrowed := m.expand("users:read")
	up = t.MustConfirm("role.update", map[string]any{"id": s.idA, "permissions": []any{"users:read"}})
	if got := roleStrings(up, "permissions"); !slices.Equal(got, narrowed) || !slices.Contains(got, "users:list") {
		t.Fatalf("role.update(permissions) stored %v, want %v", got, narrowed)
	}
	roleRefuse(t, "role.update", []roleRefusal{
		{what: "empty name", params: map[string]any{"id": s.idA, "name": ""}, wants: []string{"invalid params", "minLength"}},
		{what: "blank name", params: map[string]any{"id": s.idA, "name": "  "}, wants: []string{"422"}},
		{what: "taken name", params: map[string]any{"id": s.idA, "name": roleName(t, "b")}, wants: []string{"409", "already in use"}},
		{what: "empty permissions", params: map[string]any{"id": s.idA, "permissions": []any{}}, confirm: true, wants: []string{"400", "at least one permission"}},
		{what: "unknown permission", params: map[string]any{"id": s.idA, "permissions": []any{"nope:y"}}, confirm: true, wants: []string{"400", "nope:y"}},
		{what: "unknown id", params: map[string]any{"id": roleUnknownID, "name": roleName(t, "ghost")}, wants: []string{"404", "not found"}},
	})
	if g := t.Must("role.get", map[string]any{"id": s.idA}); Str(g, "name") != roleName(t, "a2") || !slices.Equal(roleStrings(g, "permissions"), narrowed) {
		t.Fatalf("refused updates changed the role: %v", g)
	}
}

// TestRoleV3_Assignments gives a user manual assignments and a group the
// same role, checks what they grant signed-in sessions, narrows the role,
// and deletes it with its user, group and OIDC mapping assignments.
func TestRoleV3_Assignments(t *testing.T) {
	EachSurfaceWith(t, Options{Env: BLocal}, func(t *T) {
		rid := Str(roleCreate(t, "reader", "e2e user reader", "users:list"), "id")
		u := roleUser(t, "u1")
		as := identitySession(t, u)
		if roleCanListUsers(as) {
			t.Fatal("a user without roles can call user.list")
		}
		// The manifest needs no permission: a user without roles reads it.
		if res, _ := as.Must("role.permissions", nil)["resources"].([]any); len(res) < 30 {
			t.Fatalf("role.permissions as a user without roles: only %d resources", len(res))
		}
		roleCheckUserGrants(t, rid, u, as)

		// A group member holds the role too: counted once per user, not
		// listed among the member's own assignments.
		u2 := roleUser(t, "u2")
		grp := t.Must("group.create", map[string]any{
			"name": roleName(t, "group"), "memberUserIds": []any{u.ID, u2.ID},
			"roleAssignments": []any{map[string]any{"roleId": rid}},
		})
		gid := Str(grp, "id")
		if gid == "" {
			t.Fatalf("group.create = %v", grp)
		}
		t.Cleanup("group.delete", map[string]any{"id": gid})
		if got := roleAssignments(t, u2.ID); len(got) != 0 {
			t.Fatalf("role.user_assignments_get lists a group grant: %v", got)
		}
		if n := Str(t.Must("role.get", map[string]any{"id": rid}), "assignedUserCount"); n != "2" {
			t.Fatalf("assignedUserCount = %s, want 2 (u1 directly and through the group, u2 through the group)", n)
		}
		if it := FindItem(Items(t.Must("role.list", map[string]any{"search": roleName(t, "reader")})), "id", rid); it == nil || Str(it, "assignedUserCount") != "2" {
			t.Fatalf("role.list row = %v", it)
		}
		as2 := identitySession(t, u2)
		t.Eventually(15*time.Second, "the group grant to let u2 list users", func() bool { return roleCanListUsers(as2) })

		// Narrowing the role reaches both holders on their next request.
		t.MustConfirm("role.update", map[string]any{"id": rid, "permissions": []any{"settings:read"}})
		t.Eventually(15*time.Second, "the narrowed role to reach both holders", func() bool {
			return !roleCanListUsers(as) && !roleCanListUsers(as2)
		})
		roleCheckCascade(t, rid, u.ID, gid)
	})
}

// roleCheckUserGrants gives u a global, an environment and a resource grant
// (and a repeat), checks set's refusals and that [] revokes, and leaves u
// with the global grant of role rid alone.
func roleCheckUserGrants(t *T, rid string, u identityUser, as *T) {
	t.Helper()
	env, proj := t.EnvID(), roleName(t, "proj")
	set := []any{
		map[string]any{"roleId": rid},
		map[string]any{"roleId": "role_viewer", "environmentId": env},
		map[string]any{"roleId": rid, "environmentId": env, "resourceType": "project", "resourceId": proj},
		map[string]any{"roleId": rid},
	}
	roleWant(t, "role.user_assignments_set without confirm",
		t.MustFail("role.user_assignments_set", map[string]any{"userId": u.ID, "assignments": set}, false),
		"Every manual role assignment")
	if got := roleAssignments(t, u.ID); len(got) != 0 {
		t.Fatalf("a refused role.user_assignments_set saved %v", got)
	}
	want := roleGrants{userID: u.ID, roleID: rid, env: env, project: proj}
	want.check(t, "role.user_assignments_set answer", Items(t.MustConfirm("role.user_assignments_set", map[string]any{"userId": u.ID, "assignments": set})))
	want.check(t, "role.user_assignments_get", roleAssignments(t, u.ID))
	t.Eventually(15*time.Second, "the global grant to let the user list users", func() bool { return roleCanListUsers(as) })

	// Refusals change nothing.
	one := func(item map[string]any) map[string]any {
		return map[string]any{"userId": u.ID, "assignments": []any{item}}
	}
	roleRefuse(t, "role.user_assignments_set", []roleRefusal{
		{what: "unknown resource kind", params: one(map[string]any{"roleId": rid, "environmentId": env, "resourceType": "stack", "resourceId": "x"}), confirm: true, wants: []string{"invalid params", "enum"}},
		{what: "resource kind without id", params: one(map[string]any{"roleId": rid, "environmentId": env, "resourceType": "project"}), confirm: true, wants: []string{"400"}},
		{what: "resource without environment", params: one(map[string]any{"roleId": rid, "resourceType": "project", "resourceId": proj}), confirm: true, wants: []string{"400"}},
		{what: "empty environment id", params: one(map[string]any{"roleId": rid, "environmentId": ""}), confirm: true, wants: []string{"400"}},
		{what: "unknown role", params: one(map[string]any{"roleId": roleUnknownID}), confirm: true, wants: []string{"400"}},
		{what: "valid item beside a refused one", params: map[string]any{"userId": u.ID, "assignments": []any{map[string]any{"roleId": rid}, map[string]any{"roleId": "nope-role"}}}, confirm: true, wants: []string{"400"}},
		{what: "assignments left out", params: map[string]any{"userId": u.ID}, confirm: true, wants: []string{"invalid params", "assignments"}},
		{what: "unknown user", params: map[string]any{"userId": roleUnknownID, "assignments": []any{map[string]any{"roleId": rid}}}, confirm: true, wants: []string{"404", "not found"}},
	})
	want.check(t, "role.user_assignments_get after refusals", roleAssignments(t, u.ID))
	if got := roleAssignments(t, roleUnknownID); len(got) != 0 {
		t.Fatalf("role.user_assignments_get of an unknown user = %v", got)
	}

	// [] removes every manual assignment, and the grant with them.
	if got := Items(t.MustConfirm("role.user_assignments_set", map[string]any{"userId": u.ID, "assignments": []any{}})); len(got) != 0 {
		t.Fatalf("role.user_assignments_set [] = %v", got)
	}
	if got := roleAssignments(t, u.ID); len(got) != 0 {
		t.Fatalf("assignments left after []: %v", got)
	}
	t.Eventually(15*time.Second, "the user to lose user.list", func() bool { return !roleCanListUsers(as) })
	t.MustConfirm("role.user_assignments_set", map[string]any{"userId": u.ID, "assignments": []any{map[string]any{"roleId": rid}}})
	t.Eventually(15*time.Second, "the user to regain user.list", func() bool { return roleCanListUsers(as) })
}

// roleGrants is the three assignments roleCheckUserGrants saves: role
// roleID globally and on project in env, and role_viewer on env.
type roleGrants struct {
	userID, roleID, env, project string
}

// check fails unless items are exactly those three, ordered by roleId.
func (g roleGrants) check(t *T, what string, items []map[string]any) {
	t.Helper()
	if len(items) != 3 {
		t.Fatalf("%s: %d assignments (the repeat is dropped), want 3: %v", what, len(items), items)
	}
	seen := map[string]bool{}
	for i, it := range items {
		if Str(it, "source") != "manual" || Str(it, "userId") != g.userID || Str(it, "id") == "" {
			t.Fatalf("%s: assignment %v", what, it)
		}
		if i > 0 && Str(items[i-1], "roleId") > Str(it, "roleId") {
			t.Fatalf("%s: not ordered by roleId: %v", what, items)
		}
		key := strings.Join([]string{Str(it, "roleId"), Str(it, "environmentId"), Str(it, "resourceType"), Str(it, "resourceId")}, "|")
		seen[key] = true
	}
	for _, k := range []string{
		g.roleID + "|||",
		"role_viewer|" + g.env + "||",
		g.roleID + "|" + g.env + "|project|" + g.project,
	} {
		if !seen[k] {
			t.Fatalf("%s: no assignment %s in %v", what, k, items)
		}
	}
}

// roleCheckCascade deletes role rid, held by user userID and group gid and
// used by an OIDC role mapping, and checks that all three went with it.
func roleCheckCascade(t *T, rid, userID, gid string) {
	t.Helper()
	mp := t.Must("oidc.role_mapping_create", map[string]any{"claimValue": roleName(t, "claim"), "roleId": rid})
	mid := Str(mp, "id")
	if mid == "" {
		t.Fatalf("oidc.role_mapping_create = %v", mp)
	}
	t.Cleanup("oidc.role_mapping_delete", map[string]any{"id": mid})
	t.MustConfirm("role.delete", map[string]any{"id": rid})
	t.MustFail("role.get", map[string]any{"id": rid}, false)
	if got := roleAssignments(t, userID); len(got) != 0 {
		t.Fatalf("the user's assignment survived role.delete: %v", got)
	}
	if FindItem(Items(t.Must("group.role_assignments_get", map[string]any{"id": gid})), "roleId", rid) != nil {
		t.Fatal("the group's assignment survived role.delete")
	}
	if FindItem(Items(t.Must("oidc.role_mapping_list", nil)), "id", mid) != nil {
		t.Fatal("the OIDC role mapping survived role.delete")
	}
}

// TestRoleV3_FederatedCredential checks that a federated credential holds
// its role (through its service user) and blocks role.delete until it goes.
func TestRoleV3_FederatedCredential(t *testing.T) {
	EachSurfaceWith(t, Options{Env: BLocal}, func(t *T) {
		rid := Str(roleCreate(t, "fed", "", "settings:read"), "id")
		fc := t.Must("federated_credential.create", map[string]any{
			"name": roleName(t, "fed"), "issuerUrl": "https://mcpe2e-role.invalid", "audiences": []any{"api"},
			"subjectMatch": "x", "roleId": rid, "enabled": true,
		})
		fid, svc := Str(fc, "id"), Str(fc, "identityUserId")
		if fid == "" || svc == "" || Str(fc, "roleId") != rid {
			t.Fatalf("federated_credential.create = %v", fc)
		}
		t.Cleanup("federated_credential.delete", map[string]any{"id": fid})

		// The credential's service user holds the role as a manual grant.
		if got := roleAssignments(t, svc); len(got) != 1 || Str(got[0], "roleId") != rid || Str(got[0], "source") != "manual" {
			t.Fatalf("service user's assignments = %v", got)
		}
		if n := Str(t.Must("role.get", map[string]any{"id": rid}), "assignedUserCount"); n != "1" {
			t.Fatalf("assignedUserCount = %s, want 1 (the credential's service user)", n)
		}
		roleWant(t, "role.delete while a federated credential uses it",
			t.MustFail("role.delete", map[string]any{"id": rid}, true), "409", "federated credential")
		t.Must("role.get", map[string]any{"id": rid})

		t.MustConfirm("federated_credential.delete", map[string]any{"id": fid})
		t.MustConfirm("role.delete", map[string]any{"id": rid})
		t.MustFail("role.get", map[string]any{"id": rid}, false)
	})
}
