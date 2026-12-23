// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"encoding/base64"
	"strings"
	"testing"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
)

// identityPNG is a 1x1 transparent PNG.
var identityPNG, _ = base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg==")

// TestIdentity_UsersAndRoles manages a user and a custom role, and checks
// that a role assignment grants (and its removal revokes) what it says.
func TestIdentity_UsersAndRoles(t *testing.T) {
	EachSurface(t, func(t *T) {
		u := identityNewUser(t, "rbac")
		as := identitySession(t, u)

		got := t.Must("user.get", map[string]any{"userId": u.ID})
		if Str(got, "username") != u.Username || Str(got, "isGlobalAdmin") != "false" {
			t.Fatalf("user.get = %v", got)
		}
		list := t.Must("user.list", map[string]any{"search": u.Username})
		if FindItem(Items(list), "id", u.ID) == nil {
			t.Fatalf("user.list(search) misses %s: %v", u.Username, list)
		}
		upd := t.Must("user.update", map[string]any{"userId": u.ID, "displayName": "Renamed " + t.Surface, "timeFormat": "24h"})
		if Str(upd, "displayName") != "Renamed "+t.Surface || Str(upd, "timeFormat") != "24h" {
			t.Fatalf("user.update = %v", upd)
		}

		// The permission manifest drives role.create.
		manifest := t.Must("role.permissions", nil)
		if !strings.Contains(Str(manifest, "resources"), `"users:list"`) {
			t.Fatalf("role.permissions lacks users:list: %v", manifest)
		}
		roleName := t.Name("role")
		role := t.Must("role.create", map[string]any{
			"name": roleName, "description": "e2e user reader",
			"permissions": []any{"users:list", "users:read", "settings:read"},
		})
		roleID := Str(role, "id")
		if roleID == "" {
			t.Fatalf("role.create = %v", role)
		}
		t.Cleanup("role.delete", map[string]any{"id": roleID})
		if r := t.Must("role.get", map[string]any{"id": roleID}); Str(r, "name") != roleName {
			t.Fatalf("role.get = %v", r)
		}
		if FindItem(Items(t.Must("role.list", map[string]any{"search": roleName})), "id", roleID) == nil {
			t.Fatalf("role.list does not show %s", roleName)
		}

		// Without a role the user cannot list users.
		as.MustFail("user.list", nil, false)

		t.MustConfirm("role.user_assignments_set", map[string]any{
			"userId": u.ID, "assignments": []any{map[string]any{"roleId": roleID}},
		})
		asg := t.Must("role.user_assignments_get", map[string]any{"userId": u.ID})
		if !strings.Contains(Str(asg, "items"), roleID) {
			t.Fatalf("role.user_assignments_get = %v", asg)
		}
		if FindItem(Items(as.Must("user.list", map[string]any{"search": u.Username})), "id", u.ID) == nil {
			t.Fatal("user with the reader role cannot see itself in user.list")
		}
		as.MustFail("user.delete", map[string]any{"userId": u.ID}, true)

		// Narrow the role: users:list goes, the grant follows.
		r2 := t.MustConfirm("role.update", map[string]any{"id": roleID, "name": roleName + "-v2", "permissions": []any{"settings:read"}})
		if Str(r2, "name") != roleName+"-v2" || strings.Contains(Str(r2, "permissions"), "users:list") {
			t.Fatalf("role.update = %v", r2)
		}
		t.Eventually(15*time.Second, "the narrowed role to take effect", func() bool {
			return as.Call("user.list", nil, false).IsError
		})

		t.MustConfirm("role.user_assignments_set", map[string]any{"userId": u.ID, "assignments": []any{}})
		if asg = t.Must("role.user_assignments_get", map[string]any{"userId": u.ID}); strings.Contains(Str(asg, "items"), roleID) {
			t.Fatalf("assignment still present: %v", asg)
		}
		t.MustConfirm("role.delete", map[string]any{"id": roleID})
		t.MustFail("role.get", map[string]any{"id": roleID}, false)

		t.MustConfirm("user.delete", map[string]any{"userId": u.ID})
		t.MustFail("user.get", map[string]any{"userId": u.ID}, false)
	})
}

// TestIdentity_APIKeys manages admin API keys and the personal keys of a
// user, and uses a scoped key.
func TestIdentity_APIKeys(t *testing.T) {
	EachSurface(t, func(t *T) {
		name := t.Name("key")
		created := t.Must("api_key.create", map[string]any{
			"name": name, "description": "e2e scoped key",
			"permissions": []any{map[string]any{"permission": "users:list"}, map[string]any{"permission": "settings:read"}},
		})
		id, secret := Str(created, "id"), Str(created, "key")
		if id == "" || !strings.HasPrefix(secret, "arc_") {
			t.Fatalf("api_key.create = %v", created)
		}
		platformCleanup(t, "api_key.delete", map[string]any{"id": id}) // the scenario deletes it itself, a 404 here is quiet

		if g := t.Must("api_key.get", map[string]any{"id": id}); Str(g, "name") != name || Str(g, "key") != "" {
			t.Fatalf("api_key.get = %v (the secret must not be returned again)", g)
		}
		if FindItem(Items(t.Must("api_key.list", map[string]any{"search": name})), "id", id) == nil {
			t.Fatalf("api_key.list does not show %s", name)
		}

		// The key works, within its grants only.
		withKey := identityAs(t, arcane.Options{APIKey: secret})
		withKey.Must("user.list", map[string]any{"limit": 1})
		withKey.MustFail("role.list", nil, false)

		// A permissions list replaces every grant, so the update asks for confirmation.
		upd := t.MustConfirm("api_key.update", map[string]any{
			"id": id, "name": name + "-v2", "description": "updated",
			"permissions": []any{map[string]any{"permission": "roles:list"}, map[string]any{"permission": "settings:read"}},
		})
		if Str(upd, "name") != name+"-v2" || Str(upd, "description") != "updated" {
			t.Fatalf("api_key.update = %v", upd)
		}
		t.Eventually(15*time.Second, "the new grants to apply", func() bool {
			return !withKey.Call("role.list", nil, false).IsError && withKey.Call("user.list", nil, false).IsError
		})

		t.MustConfirm("api_key.delete", map[string]any{"id": id})
		t.MustFail("api_key.get", map[string]any{"id": id}, false)
		withKey.MustFail("role.list", nil, false)

		// Personal keys of an ordinary user.
		u := identityNewUser(t, "keys")
		as := identitySession(t, u)
		if n := len(Items(as.Must("api_key.my_list", nil))); n != 0 {
			t.Fatalf("new user already has %d keys", n)
		}
		mine := as.Must("api_key.my_create", map[string]any{"name": t.Name("mine"), "description": "personal"})
		myID := Str(mine, "id")
		if myID == "" || Str(mine, "userId") != u.ID || !strings.HasPrefix(Str(mine, "key"), "arc_") {
			t.Fatalf("api_key.my_create = %v", mine)
		}
		if FindItem(Items(as.Must("api_key.my_list", nil)), "id", myID) == nil {
			t.Fatal("api_key.my_list does not show the new key")
		}
		me := identityAs(t, arcane.Options{APIKey: Str(mine, "key")}).Must("auth.me", nil)
		if Str(me, "id") != u.ID {
			t.Fatalf("auth.me with the personal key = %v", me)
		}
		as.MustConfirm("api_key.my_delete", map[string]any{"id": myID})
		if len(Items(as.Must("api_key.my_list", nil))) != 0 {
			t.Fatal("api_key.my_delete left the key")
		}
	})
}

// TestIdentity_AuthSelfService covers login, refresh, logout, profile,
// avatar, password change and session revocation, as a user of its own.
func TestIdentity_AuthSelfService(t *testing.T) {
	EachSurface(t, func(t *T) {
		u := identityNewUser(t, "self")
		as := identitySession(t, u)
		pub := identityAdmin(t)

		login := pub.Must("auth.login", map[string]any{"username": u.Username, "password": u.Password})
		if Str(login, "status") != "authenticated" || Str(login, "token") == "" || Str(login, "refreshToken") == "" {
			t.Fatalf("auth.login = %v", login)
		}
		if Str(login, "user.id") != u.ID {
			t.Fatalf("auth.login user = %v", login["user"])
		}
		pub.MustFail("auth.login", map[string]any{"username": u.Username, "password": "wrong-" + u.Password}, false)

		ref := pub.Must("auth.refresh", map[string]any{"refreshToken": Str(login, "refreshToken")})
		if Str(ref, "token") == "" || Str(ref, "refreshToken") == "" {
			t.Fatalf("auth.refresh = %v", ref)
		}
		otherRefresh := Str(ref, "refreshToken")

		// Profile.
		prof := as.Must("auth.profile_update", map[string]any{
			"displayName": "Self " + t.Surface, "locale": "es-ES", "timeFormat": "12h",
			"preferences": map[string]any{"themeMode": "dark"},
		})
		if Str(prof, "displayName") != "Self "+t.Surface {
			t.Fatalf("auth.profile_update = %v", prof)
		}
		me := as.Must("auth.me", nil)
		if Str(me, "id") != u.ID || Str(me, "displayName") != "Self "+t.Surface || Str(me, "locale") != "es-ES" {
			t.Fatalf("auth.me after profile update = %v", me)
		}

		// Avatar.
		up := as.Must("auth.avatar_upload", map[string]any{"file": map[string]any{
			"filename": "avatar.png", "contentBase64": base64.StdEncoding.EncodeToString(identityPNG),
		}})
		if Str(up, "id") != u.ID {
			t.Fatalf("auth.avatar_upload = %v", up)
		}
		av := t.Must("user.avatar", map[string]any{"userId": u.ID})
		if !strings.HasPrefix(Str(av, "contentType"), "image/") {
			t.Fatalf("user.avatar = %v", av)
		}
		as.MustConfirm("auth.avatar_delete", nil)

		// Revoke the other session: its refresh token stops working.
		as.MustConfirm("auth.logout_other_sessions", nil)
		pub.MustFail("auth.refresh", map[string]any{"refreshToken": otherRefresh}, false)

		// Password change, then back.
		const newPassword = "Mcp-E2e-Changed-2026?"
		as.MustConfirm("auth.change_password", map[string]any{"currentPassword": u.Password, "newPassword": newPassword})
		pub.MustFail("auth.login", map[string]any{"username": u.Username, "password": u.Password}, false)
		if l := pub.Must("auth.login", map[string]any{"username": u.Username, "password": newPassword}); Str(l, "status") != "authenticated" {
			t.Fatalf("login with the new password = %v", l)
		}
		as.MustConfirm("auth.change_password", map[string]any{"currentPassword": newPassword, "newPassword": u.Password})

		// Logout ends the caller's session; the client logs in again.
		out := as.Must("auth.logout", nil)
		if !strings.Contains(strings.ToLower(Str(out, "message")), "logged out") {
			t.Fatalf("auth.logout = %v", out)
		}
		if Str(as.Must("auth.me", nil), "id") != u.ID {
			t.Fatal("auth.me after logout and re-login")
		}
	})
}
