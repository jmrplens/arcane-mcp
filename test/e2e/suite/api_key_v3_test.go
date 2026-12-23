// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
)

// Scenarios of the api_key domain on Arcane v3.4.1. API keys are manager
// wide (no /agents/{id} route) and they authenticate the suite itself: the
// estate's own key (a personal key of the admin named arcane-mcp-e2e on
// each manager) and the pairing keys of manager a's agent environments are
// only ever read, never updated or deleted. Every key, user and role a
// scenario creates is named mcpe2e-api_key-<run>-<surface>-<label> and
// deleted by its id at the end (a user's keys go with the user, ON DELETE
// CASCADE). The pairing key the scenarios refuse to change belongs to a
// pending environment of their own, enrolled once and deleted after the
// three surfaces. Secrets are never logged.

// akName is a resource name of this domain's scenarios, unique to the run
// and surface.
func akName(t *T, label string) string {
	return fmt.Sprintf("mcpe2e-api_key-%s-%s-%s", runID, t.Surface[:3], label)
}

// akUnknownID is a well-formed key ID no key has.
const akUnknownID = "00000000-dead-4bee-8000-0000000a0e3d"

// akPast is an expiry already gone.
const akPast = "2020-01-01T00:00:00Z"

// akWantFail runs a call that must fail and checks the error names every
// one of want.
func akWantFail(t *T, id string, params map[string]any, confirm bool, want ...string) {
	t.Helper()
	msg := t.MustFail(id, params, confirm)
	for _, w := range want {
		if !strings.Contains(msg, w) {
			t.Fatalf("%s(%v) failed with %q, want it to contain %q", id, params, msg, w)
		}
	}
}

// akGrant is one grant of a create or update call.
func akGrant(permission string, env ...string) map[string]any {
	g := map[string]any{"permission": permission}
	if len(env) > 0 {
		g["environmentId"] = env[0]
	}
	return g
}

// akGrants returns a key's stored grants as sorted permission@environment
// strings (permission@ for a grant tied to no environment).
func akGrants(key map[string]any) []string {
	raw, _ := key["permissions"].([]any)
	out := make([]string, 0, len(raw))
	for _, r := range raw {
		if g, ok := r.(map[string]any); ok {
			out = append(out, Str(g, "permission")+"@"+Str(g, "environmentId"))
		}
	}
	slices.Sort(out)
	return out
}

// akWantGrants fails unless key stores exactly want (any order).
func akWantGrants(t *T, what string, key map[string]any, want ...string) {
	t.Helper()
	slices.Sort(want)
	if got := akGrants(key); !slices.Equal(got, want) {
		t.Fatalf("%s grants = %v, want %v", what, got, want)
	}
}

// akNoSecret fails when a listed or read key carries its secret.
func akNoSecret(t *T, what string, keys ...map[string]any) {
	t.Helper()
	for _, k := range keys {
		if _, has := k["key"]; has {
			t.Fatalf("%s returns the secret of key %s", what, Str(k, "name"))
		}
	}
}

// akCreate creates a scoped key through t (owned by t's user), deletes it
// when the scenario ends and returns the answer: the id, the secret and the
// fields every new scoped key has are checked.
func akCreate(t *T, params map[string]any) map[string]any {
	t.Helper()
	created := t.Must("api_key.create", params)
	id, secret := Str(created, "id"), Str(created, "key")
	if id == "" {
		t.Fatalf("api_key.create(%v) returned no id", params["name"])
	}
	platformCleanup(t, "api_key.delete", map[string]any{"id": id})
	if len(secret) != 68 || !strings.HasPrefix(secret, "arc_") || Str(created, "keyPrefix") != secret[:12] {
		t.Fatalf("api_key.create %s: key of %d characters with prefix %q, keyPrefix %q", params["name"], len(secret), secret[:min(len(secret), 12)], Str(created, "keyPrefix"))
	}
	if Str(created, "kind") != "scoped" || Str(created, "isStatic") != "false" || Str(created, "isBootstrap") != "false" {
		t.Fatalf("api_key.create %s: kind %q isStatic %q isBootstrap %q", params["name"], Str(created, "kind"), Str(created, "isStatic"), Str(created, "isBootstrap"))
	}
	return created
}

// akSearch returns the keys whose name starts with prefix, every page at
// once (the _ of the prefix is a LIKE wildcard in Arcane's search, hence
// the filter), in Arcane's order.
func akSearch(t *T, prefix string, extra map[string]any) []map[string]any {
	t.Helper()
	params := map[string]any{"search": prefix, "limit": -1}
	maps.Copy(params, extra)
	var out []map[string]any
	for _, it := range Items(t.Must("api_key.list", params)) {
		if strings.HasPrefix(Str(it, "name"), prefix) {
			out = append(out, it)
		}
	}
	akNoSecret(t, "api_key.list", out...)
	return out
}

// akNames returns the name of every item, in order.
func akNames(items []map[string]any) []string {
	out := make([]string, 0, len(items))
	for _, it := range items {
		out = append(out, Str(it, "name"))
	}
	return out
}

// TestAPIKeyV3_Lifecycle drives the admin's scoped keys on each surface:
// create (grants expanded and merged, description trimmed, the secret once)
// and its refusals, get, list (search by name and description, sort both
// ways, every page, the expiry filter, pairing keys flagged, no secret),
// the key at work within its grants, partial updates (name, description
// cleared, expiry set in the past and removed with null) without confirm,
// a permissions list that needs confirm and applies at the key's next
// request, and delete, after which the key is refused at once.
func TestAPIKeyV3_Lifecycle(t *testing.T) {
	EachSurface(t, func(t *T) {
		adminID := Str(t.Must("auth.me", nil), "id")
		prefix := akName(t, "")
		name, descTag := akName(t, "scoped"), "desc-"+runID+"-"+t.Surface[:3]

		akCreateRefusals(t, prefix)
		akEmptyEnvMerge(t)
		created := akCreate(t, map[string]any{
			"name": name, "description": "  " + descTag + "  ",
			"permissions": []any{akGrant("users:read"), akGrant("users:read"), akGrant("containers:list", "0")},
		})
		id, secret := Str(created, "id"), Str(created, "key")
		if Str(created, "userId") != adminID || Str(created, "description") != descTag || Str(created, "name") != name {
			t.Fatalf("api_key.create: userId %q (admin %q), name %q, description %q", Str(created, "userId"), adminID, Str(created, "name"), Str(created, "description"))
		}
		// users:read requires users:list, and the repeat is stored once.
		akWantGrants(t, "api_key.create", created, "users:list@", "users:read@", "containers:list@0")

		expired := akCreate(t, map[string]any{"name": akName(t, "expired"), "expiresAt": akPast, "permissions": []any{akGrant("users:list")}})
		expiredID := Str(expired, "id")

		got := t.Must("api_key.get", map[string]any{"id": id})
		akNoSecret(t, "api_key.get", got)
		if Str(got, "name") != name || Str(got, "userId") != adminID || Str(got, "keyPrefix") != secret[:12] || Str(got, "expiresAt") != "" {
			t.Fatalf("api_key.get = name %q userId %q keyPrefix %q expiresAt %q", Str(got, "name"), Str(got, "userId"), Str(got, "keyPrefix"), Str(got, "expiresAt"))
		}
		akWantGrants(t, "api_key.get", got, "users:list@", "users:read@", "containers:list@0")
		akWantFail(t, "api_key.get", map[string]any{"id": akUnknownID}, false, "404", "API key not found")

		akList(t, prefix, id, expiredID, descTag)

		// The key works within its grants, and its first use is recorded.
		withKey := identityAs(t, arcane.Options{APIKey: secret})
		withKey.Must("user.list", map[string]any{"limit": 1})
		akWantFail(withKey, "role.list", nil, false, "403")
		t.Eventually(15*time.Second, "lastUsedAt after the key's first use", func() bool {
			return Str(t.Must("api_key.get", map[string]any{"id": id}), "lastUsedAt") != ""
		})
		// A key created already expired is refused from the start.
		akWantFail(identityAs(t, arcane.Options{APIKey: Str(expired, "key")}), "user.list", map[string]any{"limit": 1}, false, "401")

		akUpdateFields(t, withKey, id, name)
		akUpdateGrants(t, withKey, id)

		// delete asks for confirmation, with its note, and revokes at once.
		akWantFail(t, "api_key.delete", map[string]any{"id": id}, false, "destructive", "deleted at once", "ARCANE_API_KEY")
		if res := t.MustConfirm("api_key.delete", map[string]any{"id": id}); Str(res, "message") != "API key deleted successfully" {
			t.Fatalf("api_key.delete = %v", res)
		}
		akWantFail(t, "api_key.get", map[string]any{"id": id}, false, "404")
		akWantFail(withKey, "user.list", map[string]any{"limit": 1}, false, "401")
		t.MustConfirm("api_key.delete", map[string]any{"id": expiredID})
		if left := akSearch(t, prefix, nil); len(left) != 0 {
			t.Fatalf("keys left after delete: %v", akNames(left))
		}
		akWantFail(t, "api_key.delete", map[string]any{"id": akUnknownID}, true, "404", "API key not found")
	})
}

// akCreateRefusals checks what api_key.create refuses: no grant, an empty
// list, no name (400 since Arcane v3.4.0), a permission nobody holds and an
// environment that does not exist, the empty ID included. None leaves a
// key behind.
func akCreateRefusals(t *T, prefix string) {
	t.Helper()
	akWantFail(t, "api_key.create", map[string]any{"name": akName(t, "noperm")}, false, "400", "at least one permission is required")
	akWantFail(t, "api_key.create", map[string]any{"name": akName(t, "emptyperm"), "permissions": []any{}}, false, "400", "at least one permission is required")
	akWantFail(t, "api_key.create", map[string]any{"permissions": []any{akGrant("users:list")}}, false, "400", "name: must contain at least 1 characters")
	akWantFail(t, "api_key.create", map[string]any{"name": akName(t, "unknown"), "permissions": []any{akGrant("nothing:here")}}, false, "403", "cannot grant a permission you do not have")
	for _, env := range []string{akUnknownID, ""} {
		akWantFail(t, "api_key.create", map[string]any{"name": akName(t, "badenv"), "permissions": []any{akGrant("containers:list", env)}}, false,
			"400", "a permission grant references an environment that does not exist")
	}
	if left := akSearch(t, prefix, nil); len(left) != 0 {
		t.Fatalf("refused creates left keys: %v", akNames(left))
	}
}

// akEmptyEnvMerge shows why the help says to leave environmentId out
// rather than empty: after a grant without one, Arcane merges an empty ID
// into that grant (expandApiKeyGrants groups by the dereferenced pointer)
// and stores it tied to no environment, where alone or first it fails.
func akEmptyEnvMerge(t *T) {
	t.Helper()
	merged := akCreate(t, map[string]any{"name": akName(t, "emptymerge"), "permissions": []any{akGrant("users:list"), akGrant("containers:list", "")}})
	akWantGrants(t, "api_key.create with an empty environmentId after a global grant", merged, "containers:list@", "users:list@")
	t.MustConfirm("api_key.delete", map[string]any{"id": Str(merged, "id")})
}

// akList checks api_key.list on the scenario's two keys: the search matches
// names and descriptions, sort by name both ways, every page with
// limit -1, the expiry filter (the expired key in, the key without expiry
// out), and, on the whole instance, the flags of the pairing keys of
// manager a's agent environments, which are read and left alone.
func akList(t *T, prefix, id, expiredID, descTag string) {
	t.Helper()
	if got := akNames(akSearch(t, prefix, map[string]any{"sort": "name", "order": "asc"})); !slices.Equal(got, []string{akName(t, "expired"), akName(t, "scoped")}) {
		t.Fatalf("api_key.list sort=name asc = %v", got)
	}
	if got := akNames(akSearch(t, prefix, map[string]any{"sort": "name", "order": "desc"})); !slices.Equal(got, []string{akName(t, "scoped"), akName(t, "expired")}) {
		t.Fatalf("api_key.list sort=name desc = %v", got)
	}
	byDesc := Items(t.Must("api_key.list", map[string]any{"search": descTag}))
	if len(byDesc) != 1 || Str(byDesc[0], "id") != id {
		t.Fatalf("api_key.list search by description = %v", akNames(byDesc))
	}
	soon := akSearch(t, prefix, map[string]any{"expiresWithinDays": 1})
	if FindItem(soon, "id", expiredID) == nil || FindItem(soon, "id", id) != nil {
		t.Fatalf("api_key.list expiresWithinDays=1 = %v, want the expired key only", akNames(soon))
	}
	t.MustFail("api_key.list", map[string]any{"expiresWithinDays": -1}, false)

	page := t.Must("api_key.list", map[string]any{"limit": -1})
	all := Items(page)
	akNoSecret(t, "api_key.list", all...)
	if Str(page, "pagination.totalItems") != strconv.Itoa(len(all)) || FindItem(all, "id", id) == nil {
		t.Fatalf("api_key.list limit=-1: %d items, pagination %s", len(all), Str(page, "pagination"))
	}
	pairing := 0
	for _, it := range all {
		if Str(it, "isBootstrap") == "true" {
			pairing++
			if Str(it, "userId") != "" || !strings.HasPrefix(Str(it, "name"), "Environment Bootstrap Key - ") {
				t.Fatalf("pairing key %s has userId %q", Str(it, "name"), Str(it, "userId"))
			}
		}
	}
	if pairing == 0 {
		t.Fatal("api_key.list on manager a shows no pairing key of its agent environments")
	}
}

// akUpdateFields changes a key's name, description and expiry without
// confirm (no permissions in the call): only the fields sent change, an
// empty or null description clears it, a past expiry disables the key at
// once and a null expiry removes it, which enables the key again. A blank
// name and an unknown id are refused.
func akUpdateFields(t, withKey *T, id, name string) {
	t.Helper()
	upd := t.Must("api_key.update", map[string]any{"id": id, "name": name + "-v2", "description": "updated"})
	if Str(upd, "name") != name+"-v2" || Str(upd, "description") != "updated" {
		t.Fatalf("api_key.update name and description = name %q description %q", Str(upd, "name"), Str(upd, "description"))
	}
	akWantGrants(t, "api_key.update without permissions", upd, "users:list@", "users:read@", "containers:list@0")
	if upd = t.Must("api_key.update", map[string]any{"id": id, "description": ""}); Str(upd, "description") != "" || Str(upd, "name") != name+"-v2" {
		t.Fatalf("api_key.update description \"\" = name %q description %q", Str(upd, "name"), Str(upd, "description"))
	}
	t.Must("api_key.update", map[string]any{"id": id, "description": "again"})
	if upd = t.Must("api_key.update", map[string]any{"id": id, "description": nil}); Str(upd, "description") != "" {
		t.Fatalf("api_key.update description null kept %q", Str(upd, "description"))
	}

	if upd = t.Must("api_key.update", map[string]any{"id": id, "expiresAt": akPast}); Str(upd, "expiresAt") == "" {
		t.Fatalf("api_key.update expiresAt in the past stored no expiry: %v", upd)
	}
	akWantFail(withKey, "user.list", map[string]any{"limit": 1}, false, "401")
	if upd = t.Must("api_key.update", map[string]any{"id": id, "expiresAt": nil}); Str(upd, "expiresAt") != "" {
		t.Fatalf("api_key.update expiresAt null kept %q", Str(upd, "expiresAt"))
	}
	if got := t.Must("api_key.get", map[string]any{"id": id}); Str(got, "expiresAt") != "" || Str(got, "name") != name+"-v2" {
		t.Fatalf("api_key.get after expiresAt null = expiresAt %q name %q", Str(got, "expiresAt"), Str(got, "name"))
	}
	withKey.Must("user.list", map[string]any{"limit": 1})

	akWantFail(t, "api_key.update", map[string]any{"id": id, "name": "   "}, false, "422")
	akWantFail(t, "api_key.update", map[string]any{"id": akUnknownID, "name": "x"}, false, "404", "API key not found")
}

// akUpdateGrants replaces the key's grants: refused without confirm (the
// condition and the note named), then a new list, the empty list and a
// list again, each seen by the key's next requests.
func akUpdateGrants(t, withKey *T, id string) {
	t.Helper()
	roles := map[string]any{"id": id, "permissions": []any{akGrant("roles:list")}}
	akWantFail(t, "api_key.update", roles, false, "destructive when", "replaces every grant of the key")
	akWantGrants(t, "api_key.update permissions", t.MustConfirm("api_key.update", roles), "roles:list@")
	t.Eventually(15*time.Second, "the new grants to apply", func() bool {
		return !withKey.Call("role.list", nil, false).IsError && withKey.Call("user.list", nil, false).IsError
	})
	withKey.Must("role.list", nil)

	akWantGrants(t, "api_key.update permissions []", t.MustConfirm("api_key.update", map[string]any{"id": id, "permissions": []any{}}))
	t.Eventually(15*time.Second, "the empty grant list to apply", func() bool {
		return withKey.Call("role.list", nil, false).IsError
	})
	akWantGrants(t, "api_key.get after permissions []", t.Must("api_key.get", map[string]any{"id": id}))

	akWantGrants(t, "api_key.update permissions back", t.MustConfirm("api_key.update", map[string]any{"id": id, "permissions": []any{akGrant("users:list")}}), "users:list@")
	t.Eventually(15*time.Second, "users:list to apply again", func() bool {
		return !withKey.Call("user.list", nil, false).IsError
	})
}

// TestAPIKeyV3_Personal drives the keys of a user of the scenario's own,
// with a role that grants apikeys:create and users:list: my_list (empty,
// then the user's personal and scoped keys newest first), my_create (a
// personal key that ignores a grant list and acts as the user), create
// capped by the user's roles, update capped by the owner's roles and
// refused on a personal key, the session-only refusals through an API key,
// my_delete with confirm and its 404 on another user's key, and delete of
// the user's key by the admin.
func TestAPIKeyV3_Personal(t *testing.T) {
	EachSurface(t, func(t *T) {
		role := t.Must("role.create", map[string]any{"name": akName(t, "role"), "permissions": []any{"apikeys:create", "users:list"}})
		roleID := Str(role, "id")
		if roleID == "" {
			t.Fatalf("role.create = %v", role)
		}
		t.Cleanup("role.delete", map[string]any{"id": roleID})
		username := akName(t, "user")
		user := t.Must("user.create", map[string]any{"username": username, "password": identityPassword, "displayName": "E2E api_key", "email": username + "@example.test"})
		userID := Str(user, "id")
		if userID == "" {
			t.Fatalf("user.create = %v", user)
		}
		t.Cleanup("user.delete", map[string]any{"userId": userID})
		t.MustConfirm("role.user_assignments_set", map[string]any{"userId": userID, "assignments": []any{map[string]any{"roleId": roleID}}})
		as := identitySession(t, identityUser{ID: userID, Username: username, Password: identityPassword})

		if n := len(Items(as.Must("api_key.my_list", nil))); n != 0 {
			t.Fatalf("a new user's api_key.my_list has %d keys", n)
		}

		// A scoped key of the user, within its roles only.
		scoped := as.Must("api_key.create", map[string]any{"name": akName(t, "user-scoped"), "permissions": []any{akGrant("users:list")}})
		scopedID := Str(scoped, "id")
		platformCleanup(t, "api_key.delete", map[string]any{"id": scopedID})
		if Str(scoped, "userId") != userID || Str(scoped, "kind") != "scoped" {
			t.Fatalf("api_key.create by the user: userId %q kind %q", Str(scoped, "userId"), Str(scoped, "kind"))
		}
		akWantFail(as, "api_key.create", map[string]any{"name": akName(t, "user-escalate"), "permissions": []any{akGrant("users:delete")}}, false, "403", "cannot grant a permission you do not have")
		// The admin holds users:delete, the owner does not.
		akWantFail(t, "api_key.update", map[string]any{"id": scopedID, "permissions": []any{akGrant("users:delete")}}, true, "403", "owner's roles do not allow this grant")

		akWantFail(as, "api_key.my_create", map[string]any{"description": "no name"}, false, "400", "name: must contain at least 1 characters")
		mine := as.Must("api_key.my_create", map[string]any{"name": akName(t, "mine"), "description": "  personal  ", "permissions": []any{akGrant("users:delete")}})
		mineID, mineSecret := Str(mine, "id"), Str(mine, "key")
		if mineID == "" || Str(mine, "userId") != userID || Str(mine, "kind") != "personal" || Str(mine, "description") != "personal" || !strings.HasPrefix(mineSecret, "arc_") {
			t.Fatalf("api_key.my_create: id %q userId %q kind %q description %q", mineID, Str(mine, "userId"), Str(mine, "kind"), Str(mine, "description"))
		}
		akWantGrants(t, "api_key.my_create (a grant list is ignored)", mine)
		akWantFail(t, "api_key.update", map[string]any{"id": mineID, "permissions": []any{akGrant("users:list")}}, true, "400", "personal API keys inherit")

		mineList := Items(as.Must("api_key.my_list", nil))
		akNoSecret(t, "api_key.my_list", mineList...)
		if got := akNames(mineList); !slices.Equal(got, []string{akName(t, "mine"), akName(t, "user-scoped")}) {
			t.Fatalf("api_key.my_list = %v, want the personal then the scoped key", got)
		}

		// The personal key acts as the user, with the user's roles.
		withMine := identityAs(t, arcane.Options{APIKey: mineSecret})
		if me := withMine.Must("auth.me", nil); Str(me, "id") != userID {
			t.Fatalf("auth.me with the personal key = %q, want %q", Str(me, "id"), userID)
		}
		withMine.Must("user.list", map[string]any{"limit": 1})
		akWantFail(withMine, "role.list", nil, false, "403")
		// my_list takes any signed-in caller, the session-only actions do not.
		if FindItem(Items(withMine.Must("api_key.my_list", nil)), "id", mineID) == nil {
			t.Fatal("api_key.my_list through the personal key misses it")
		}
		akWantFail(withMine, "api_key.my_create", map[string]any{"name": akName(t, "via-key")}, false, "logged-in session")
		akWantFail(withMine, "api_key.my_delete", map[string]any{"id": mineID}, true, "logged-in session")

		// Another user's key answers 404 and stays.
		other := akCreate(t, map[string]any{"name": akName(t, "admin-own"), "permissions": []any{akGrant("users:list")}})
		akWantFail(as, "api_key.my_delete", map[string]any{"id": Str(other, "id")}, true, "404", "API key not found")
		t.Must("api_key.get", map[string]any{"id": Str(other, "id")})
		t.MustConfirm("api_key.delete", map[string]any{"id": Str(other, "id")})

		akWantFail(as, "api_key.my_delete", map[string]any{"id": mineID}, false, "destructive", "stops working at once")
		if res := as.MustConfirm("api_key.my_delete", map[string]any{"id": mineID}); Str(res, "message") != "API key deleted successfully" {
			t.Fatalf("api_key.my_delete = %v", res)
		}
		akWantFail(withMine, "user.list", map[string]any{"limit": 1}, false, "401")

		// The admin revokes any user's key.
		t.MustConfirm("api_key.delete", map[string]any{"id": scopedID})
		if left := Items(as.Must("api_key.my_list", nil)); len(left) != 0 {
			t.Fatalf("api_key.my_list after both deletes = %v", akNames(left))
		}
	})
}

// TestAPIKeyV3_PairingKey shows that api_key.update and api_key.delete
// refuse an environment's pairing key (403), on a pending environment of
// the scenario's own that it enrolls through its bound enrollment token
// (which gives the environment a pairing key), and that deleting the
// environment takes its pairing key along. Used as an API key, the secret
// (the environment's agent token) has the permissions of that environment
// alone (Arcane v3.4.0, #5359), so the manager refuses it only where a
// permission is asked for. The estate's own pairing keys are never touched.
func TestAPIKeyV3_PairingKey(t *testing.T) {
	h := newT(t, "dynamic", Options{Env: Local})
	name := fmt.Sprintf("mcpe2e-api_key-%s-pairing", runID)
	env := h.Must("environment.create", map[string]any{"name": name})
	envID := Str(env, "id")
	if envID == "" {
		t.Fatalf("environment.create = %v", env)
	}
	platformCleanup(h, "environment.delete", map[string]any{"environmentId": envID})
	token := Str(h.Must("environment.deployment_snippets", map[string]any{"environmentId": envID}), "enrollmentToken")
	gotID, secret := ev3MustEnroll(h, map[string]any{"arcaneEnrollmentToken": token, "hostname": name + "-host"})
	if gotID != envID {
		t.Fatalf("enrolling with the bound token of %s gave environment %s", envID, gotID)
	}
	keyName := "Environment Bootstrap Key - " + envID[:8]
	var keyID string
	for _, it := range Items(h.Must("api_key.list", map[string]any{"search": keyName, "limit": -1})) {
		if Str(it, "name") == keyName {
			keyID = Str(it, "id")
			if Str(it, "isBootstrap") != "true" || Str(it, "userId") != "" || Str(it, "kind") != "scoped" {
				t.Fatalf("pairing key of %s: isBootstrap %q userId %q kind %q", envID, Str(it, "isBootstrap"), Str(it, "userId"), Str(it, "kind"))
			}
		}
	}
	if keyID == "" {
		t.Fatalf("api_key.list shows no pairing key %q after the enrollment", keyName)
	}

	EachSurface(t, func(t *T) {
		got := t.Must("api_key.get", map[string]any{"id": keyID})
		if Str(got, "isBootstrap") != "true" || !strings.Contains(Str(got, "permissions"), envID) {
			t.Fatalf("api_key.get of the pairing key: isBootstrap %q", Str(got, "isBootstrap"))
		}
		akWantFail(t, "api_key.update", map[string]any{"id": keyID, "name": akName(t, "pairing")}, false, "403", "cannot be updated")
		akWantFail(t, "api_key.update", map[string]any{"id": keyID, "permissions": []any{}}, true, "403", "cannot be updated")
		akWantFail(t, "api_key.delete", map[string]any{"id": keyID}, true, "403", "cannot be deleted")
		if Str(t.Must("api_key.get", map[string]any{"id": keyID}), "name") != keyName {
			t.Fatal("the pairing key changed after the refusals")
		}

		asAgent := identityAs(t, arcane.Options{APIKey: secret})
		// The manager serves an environment's activities itself, so a pending
		// environment has them. Its record belongs to the manager.
		asAgent.Must("activity.list", map[string]any{"environmentId": envID})
		akWantFail(asAgent, "activity.list", map[string]any{"environmentId": "0"}, false, "403")
		akWantFail(asAgent, "environment.get", map[string]any{"environmentId": envID}, false, "403", "environments:read")
		akWantFail(asAgent, "container.list", map[string]any{"environmentId": "0"}, false, "403")
		akWantFail(asAgent, "user.list", map[string]any{"limit": 1}, false, "403")
		akWantFail(asAgent, "api_key.list", nil, false, "403")
		// A manager route that asks for no permission takes the token.
		if devices := mpDevices(asAgent); len(devices) != 0 {
			t.Fatalf("mobile_push.status with the pairing key lists %v, want no devices", devices)
		}
	})

	h.MustConfirm("environment.delete", map[string]any{"environmentId": envID})
	akWantFail(h, "api_key.get", map[string]any{"id": keyID}, false, "404")
}
