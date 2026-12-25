// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

// Scenarios of the auth domain on Arcane v3.2.1: the session reads
// (auth.me, auth.bootstrap), login, refresh and logout, the password and
// session revocations, the profile and avatar, and the per-user background
// image. Every write acts as a user of the scenario's own
// (mcpe2e-auth-<run>-<surface>-<label>), never as the estate admin, whose
// password, sessions and keys stay as they are. Logins go through identityAs
// callers, whose requests carry a random X-Forwarded-For, because
// /api/auth/login and /api/auth/password are rate limited per client IP.

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/test/e2e/harness"
)

// authNewPassword meets Arcane's default password policy and differs from
// identityPassword.
const authNewPassword = "Mcp-E2e-Changed-2026?"

// authNewUser creates a local user named mcpe2e-auth-<run>-<surface>-<label>
// through the admin and deletes it at the end of the scenario.
func authNewUser(t *T, label string) identityUser {
	t.Helper()
	name := fmt.Sprintf("mcpe2e-auth-%s-%s-%s", runID, t.Surface[:3], label)
	data := t.Must("user.create", map[string]any{
		"username": name, "password": identityPassword,
		"displayName": "E2E auth " + label, "email": name + "@example.test",
	})
	id := Str(data, "id")
	if id == "" || Str(data, "username") != name {
		t.Fatalf("user.create returned %v", data)
	}
	t.Cleanup("user.delete", map[string]any{"userId": id})
	return identityUser{ID: id, Username: name, Password: identityPassword}
}

// authHas fails t unless msg contains every one of subs.
func authHas(t *T, what, msg string, subs ...string) {
	t.Helper()
	for _, s := range subs {
		if !strings.Contains(msg, s) {
			t.Fatalf("%s: %q does not contain %q", what, msg, s)
		}
	}
}

// authLogin logs u in through pub and returns the answer, which must be an
// authenticated login of u with both tokens.
func authLogin(t, pub *T, username, password, wantID string) map[string]any {
	t.Helper()
	l := pub.Must("auth.login", map[string]any{"username": username, "password": password})
	if Str(l, "status") != "authenticated" || Str(l, "token") == "" || Str(l, "refreshToken") == "" || Str(l, "user.id") != wantID {
		t.Fatalf("auth.login(%s) = %v", username, l)
	}
	return l
}

// authEnvIDs returns the environment IDs of auth.bootstrap's environments
// (a page: data and pagination).
func authEnvIDs(t *T, boot map[string]any) []string {
	t.Helper()
	page, ok := boot["environments"].(map[string]any)
	if !ok {
		t.Fatalf("auth.bootstrap environments is not a page: %v", boot["environments"])
	}
	raw, ok := page["data"].([]any)
	if !ok && page["data"] != nil {
		t.Fatalf("auth.bootstrap environments.data = %v", page["data"])
	}
	ids := make([]string, 0, len(raw))
	for _, r := range raw {
		if m, isMap := r.(map[string]any); isMap {
			ids = append(ids, Str(m, "id"))
		}
	}
	return ids
}

// authImage encodes a small solid image of c as PNG or JPEG.
func authImage(t *T, format string, c color.Color) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 8, 6))
	for x := range 8 {
		for y := range 6 {
			img.Set(x, y, c)
		}
	}
	var buf bytes.Buffer
	var err error
	if format == "png" {
		err = png.Encode(&buf, img)
	} else {
		err = jpeg.Encode(&buf, img, &jpeg.Options{Quality: 80})
	}
	if err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// authFile is the file parameter of an upload.
func authFile(name string, data []byte) map[string]any {
	return map[string]any{"file": map[string]any{"filename": name, "contentBase64": base64.StdEncoding.EncodeToString(data)}}
}

// authPalette is a custom theme palette with every token set to value.
func authPalette(value string) map[string]any {
	tokens := []string{
		"background", "foreground", "card", "card-foreground", "popover", "popover-foreground", "primary",
		"primary-foreground", "secondary", "secondary-foreground", "muted", "muted-foreground", "accent",
		"accent-foreground", "border", "input", "ring", "sidebar", "sidebar-foreground", "sidebar-primary",
		"sidebar-primary-foreground", "sidebar-accent", "sidebar-accent-foreground", "sidebar-border", "sidebar-ring",
		"surface", "glass-shadow-color", "syntax-comment", "syntax-keyword", "syntax-property", "syntax-string",
		"syntax-number", "syntax-operator",
	}
	p := make(map[string]any, len(tokens))
	for _, k := range tokens {
		p[k] = value
	}
	return p
}

// TestAuthV3_SessionReads covers auth.me and auth.bootstrap as the estate
// admin and as a user without roles.
func TestAuthV3_SessionReads(t *testing.T) {
	mgr, err := estate.Manager(harness.ManagerA)
	if err != nil {
		t.Fatal(err)
	}
	var estateEnvs []string
	for _, role := range []string{harness.RoleLocal, harness.RoleAgent, harness.RoleEdge, harness.RoleSwarm, harness.RolePodman} {
		id, idErr := mgr.EnvironmentID(role)
		if idErr != nil {
			t.Fatal(idErr)
		}
		estateEnvs = append(estateEnvs, id)
	}
	EachSurface(t, func(t *T) {
		authAdminReads(t, estateEnvs)
		authUserReads(t, estateEnvs)
	})
}

// authAdminReads checks auth.me and auth.bootstrap as the estate admin: a
// global administrator who reaches every environment of the estate.
func authAdminReads(t *T, estateEnvs []string) {
	t.Helper()
	me := t.Must("auth.me", nil)
	if me["isGlobalAdmin"] != true || Str(me, "id") == "" {
		t.Fatalf("auth.me as the estate admin = %v", me)
	}
	if perms, _ := me["permissionsByEnv"].(map[string]any); perms["global"] == nil {
		t.Fatalf("auth.me permissionsByEnv has no global entry: %v", me["permissionsByEnv"])
	}
	boot := t.Must("auth.bootstrap", nil)
	if Str(boot, "user.id") != Str(me, "id") || Str(boot, "user.username") != Str(me, "username") {
		t.Fatalf("auth.bootstrap user = %v, auth.me = %v", boot["user"], me)
	}
	if got := strings.TrimPrefix(Str(boot, "version.currentVersion"), "v"); got != strings.TrimPrefix(estate.ArcaneVersion, "v") {
		t.Fatalf("auth.bootstrap version.currentVersion = %q, the estate runs %s", got, estate.ArcaneVersion)
	}
	ids := authEnvIDs(t, boot)
	for _, id := range estateEnvs {
		if !slices.Contains(ids, id) {
			t.Fatalf("auth.bootstrap environments %v lack the estate environment %s", ids, id)
		}
	}
}

// authUserReads checks auth.me and auth.bootstrap as a user without roles:
// itself, no admin, no environment.
func authUserReads(t *T, estateEnvs []string) {
	t.Helper()
	u := authNewUser(t, "reads")
	as := identitySession(t, u)
	mine := as.Must("auth.me", nil)
	if Str(mine, "id") != u.ID || Str(mine, "username") != u.Username || mine["isGlobalAdmin"] == true ||
		mine["requiresPasswordChange"] == true || Str(mine, "avatarUrl") != "" || Str(mine, "backdropUrl") != "" {
		t.Fatalf("auth.me as a fresh user = %v", mine)
	}
	ub := as.Must("auth.bootstrap", nil)
	if Str(ub, "user.id") != u.ID || Str(ub, "version.currentVersion") == "" {
		t.Fatalf("auth.bootstrap as a fresh user = %v", ub)
	}
	for _, id := range authEnvIDs(t, ub) {
		if slices.Contains(estateEnvs, id) {
			t.Fatalf("auth.bootstrap gives a user without roles the environment %s", id)
		}
	}
}

// TestAuthV3_LoginRefreshLogout covers auth.login (by username and email,
// wrong password), auth.refresh (rotation, the cookie form) and auth.logout
// (the plain call, and with a refresh token, destructive only then).
func TestAuthV3_LoginRefreshLogout(t *testing.T) {
	EachSurface(t, func(t *T) {
		u := authNewUser(t, "login")
		as := identitySession(t, u)
		pub := identityAdmin(t)

		// By email, and a wrong password.
		l1 := authLogin(t, pub, u.Username+"@example.test", u.Password, u.ID)
		authHas(t, "auth.login with a wrong password",
			pub.MustFail("auth.login", map[string]any{"username": u.Username, "password": "Wrong-" + u.Password}, false),
			"Invalid username or password")

		// The refresh token rotates: the old one stops working, the new one works.
		r1 := Str(l1, "refreshToken")
		ref := pub.Must("auth.refresh", map[string]any{"refreshToken": r1})
		r2 := Str(ref, "refreshToken")
		if r2 == "" || r2 == r1 || Str(ref, "token") == "" || Str(ref, "token") == Str(l1, "token") {
			t.Fatalf("auth.refresh did not rotate: %v", ref)
		}
		pub.MustFail("auth.refresh", map[string]any{"refreshToken": r1}, false)
		if r3 := Str(pub.Must("auth.refresh", map[string]any{"refreshToken": r2}), "refreshToken"); r3 == "" || r3 == r2 {
			t.Fatalf("auth.refresh with the rotated token gave %q", r3)
		}

		// The browser's form: the refresh cookie of a login.
		l2 := authLogin(t, pub, u.Username, u.Password, u.ID)
		cookies, _ := l2["cookies"].(map[string]any)
		param, cookie := "refresh", Str(cookies, "refresh")
		if cookie == "" {
			param, cookie = "secureRefresh", Str(cookies, "__Secure-refresh")
		}
		if cookie == "" {
			t.Fatalf("auth.login sets no refresh cookie: %v", l2["cookies"])
		}
		if c := pub.Must("auth.refresh", map[string]any{param: cookie}); Str(c, "token") == "" {
			t.Fatalf("auth.refresh with the %s cookie = %v", param, c)
		}

		// With a refresh token, logout revokes that token's session: confirm first.
		l3 := authLogin(t, pub, u.Username, u.Password, u.ID)
		r := Str(l3, "refreshToken")
		authHas(t, "auth.logout with a refresh token, unconfirmed",
			as.MustFail("auth.logout", map[string]any{"refreshToken": r}, false),
			"destructive when", "Revokes the session the refresh token belongs to")
		if out := as.MustConfirm("auth.logout", map[string]any{"refreshToken": r}); !strings.Contains(strings.ToLower(Str(out, "message")), "logged out") {
			t.Fatalf("auth.logout with a refresh token = %v", out)
		}
		pub.MustFail("auth.refresh", map[string]any{"refreshToken": r}, false)
		// A token that does not verify is ignored.
		as.MustConfirm("auth.logout", map[string]any{"refreshToken": "not-a-refresh-token"})

		// Plain logout ends the caller's session, needs no confirmation, and the
		// client logs in again on its next call.
		if out := as.Must("auth.logout", nil); !strings.Contains(strings.ToLower(Str(out, "message")), "logged out") {
			t.Fatalf("auth.logout = %v", out)
		}
		if Str(as.Must("auth.me", nil), "id") != u.ID {
			t.Fatal("auth.me after logout")
		}
	})
}

// TestAuthV3_PasswordAndSessions covers auth.logout_other_sessions (with a
// session and with a personal API key) and auth.change_password (the
// refusals, the change and the sessions it ends).
func TestAuthV3_PasswordAndSessions(t *testing.T) {
	EachSurface(t, func(t *T) {
		u := authNewUser(t, "pass")
		as := identitySession(t, u)
		pub := identityAdmin(t)

		// Other sessions end, the caller's stays.
		s1 := Str(authLogin(t, pub, u.Username, u.Password, u.ID), "refreshToken")
		s2 := Str(authLogin(t, pub, u.Username, u.Password, u.ID), "refreshToken")
		authHas(t, "auth.logout_other_sessions unconfirmed", as.MustFail("auth.logout_other_sessions", nil, false),
			"Every other browser and client signed in to the account is signed out")
		as.MustConfirm("auth.logout_other_sessions", nil)
		pub.MustFail("auth.refresh", map[string]any{"refreshToken": s1}, false)
		pub.MustFail("auth.refresh", map[string]any{"refreshToken": s2}, false)
		if Str(as.Must("auth.me", nil), "id") != u.ID {
			t.Fatal("auth.me after logout_other_sessions")
		}

		// With a personal API key every session of the owner ends.
		key := as.Must("api_key.my_create", map[string]any{"name": fmt.Sprintf("mcpe2e-auth-%s-%s-key", runID, t.Surface[:3])})
		keyID, secret := Str(key, "id"), Str(key, "key")
		if keyID == "" || secret == "" {
			t.Fatalf("api_key.my_create = %v", key)
		}
		as.Cleanup("api_key.my_delete", map[string]any{"id": keyID})
		s3 := Str(authLogin(t, pub, u.Username, u.Password, u.ID), "refreshToken")
		identityAs(t, arcane.Options{APIKey: secret}).MustConfirm("auth.logout_other_sessions", nil)
		pub.MustFail("auth.refresh", map[string]any{"refreshToken": s3}, false)
		if Str(as.Must("auth.me", nil), "id") != u.ID { // its session ended too: it logs in again
			t.Fatal("auth.me after the key revoked every session")
		}

		// change_password: confirmation, policy, current password.
		authHas(t, "auth.change_password unconfirmed",
			as.MustFail("auth.change_password", map[string]any{"currentPassword": u.Password, "newPassword": authNewPassword}, false),
			"Every other session of the account is signed out", "ARCANE_PASSWORD")
		weak := as.MustFail("auth.change_password", map[string]any{"currentPassword": u.Password, "newPassword": "weakpassword"}, true)
		if !strings.Contains(weak, "must be at least") { // the PasswordPolicyProblem detail
			t.Fatalf("auth.change_password with a weak password: %s", weak)
		}
		wrong := as.MustFail("auth.change_password", map[string]any{"currentPassword": "Wrong-" + u.Password, "newPassword": authNewPassword}, true)
		// The hint names the password passed, not the server's credentials
		// (Arcane accepted those before it judged currentPassword).
		if !strings.Contains(wrong, "Current password is incorrect") || !strings.Contains(wrong, "refused the currentPassword passed") ||
			strings.Contains(wrong, "Check ARCANE_API_KEY") {
			t.Fatalf("auth.change_password with a wrong current password: %s", wrong)
		}
		authLogin(t, pub, u.Username, u.Password, u.ID) // the policy and wrong-password refusals changed nothing

		s4 := Str(authLogin(t, pub, u.Username, u.Password, u.ID), "refreshToken")
		as.MustConfirm("auth.change_password", map[string]any{"currentPassword": u.Password, "newPassword": authNewPassword})
		pub.MustFail("auth.refresh", map[string]any{"refreshToken": s4}, false)
		pub.MustFail("auth.login", map[string]any{"username": u.Username, "password": u.Password}, false)
		authLogin(t, pub, u.Username, authNewPassword, u.ID)
		if Str(as.Must("auth.me", nil), "id") != u.ID { // the caller's own session stays
			t.Fatal("auth.me after change_password")
		}
		as.MustConfirm("auth.change_password", map[string]any{"currentPassword": authNewPassword, "newPassword": u.Password})
	})
}

// TestAuthV3_ProfileAndAvatar covers auth.profile_update (merge, ignored
// username, validation, custom themes) and the avatar upload and delete.
func TestAuthV3_ProfileAndAvatar(t *testing.T) {
	EachSurface(t, func(t *T) {
		u := authNewUser(t, "prof")
		as := identitySession(t, u)

		display := "Auth " + t.Surface
		prof := as.Must("auth.profile_update", map[string]any{
			"displayName": display, "locale": "es-ES", "timeFormat": "24h", "username": u.Username + "-renamed",
			"preferences": map[string]any{"themeMode": "dark", "backdrop": "custom"},
		})
		if Str(prof, "displayName") != display || Str(prof, "username") != u.Username {
			t.Fatalf("auth.profile_update = %v (username must stay)", prof)
		}
		me := as.Must("auth.me", nil)
		if Str(me, "displayName") != display || Str(me, "locale") != "es-ES" || Str(me, "timeFormat") != "24h" ||
			Str(me, "username") != u.Username || Str(me, "preferences.themeMode") != "dark" || Str(me, "preferences.backdrop") != "custom" {
			t.Fatalf("auth.me after profile_update = %v", me)
		}
		// Only the fields sent change: preferences merge field by field.
		as.Must("auth.profile_update", map[string]any{"preferences": map[string]any{"accentColor": "#336699"}})
		if me = as.Must("auth.me", nil); Str(me, "preferences.accentColor") != "#336699" || Str(me, "preferences.themeMode") != "dark" || Str(me, "displayName") != display {
			t.Fatalf("auth.me after a preferences-only update = %v", me)
		}
		// The web UI's other settings live in the account since Arcane v3.3.0
		// (#5193): a flag kept as sent, and splitPaneSizes merged key by key.
		as.Must("auth.profile_update", map[string]any{"preferences": map[string]any{"sidebarPinned": true, "splitPaneSizes": map[string]any{"a": 30}}})
		as.Must("auth.profile_update", map[string]any{"preferences": map[string]any{"splitPaneSizes": map[string]any{"b": 40}}})
		if me = as.Must("auth.me", nil); Str(me, "preferences.sidebarPinned") != "true" || Str(me, "preferences.splitPaneSizes.a") != "30" ||
			Str(me, "preferences.splitPaneSizes.b") != "40" || Str(me, "preferences.accentColor") != "#336699" {
			t.Fatalf("auth.me after the v3.3.0 preferences = %v", me["preferences"])
		}

		authLayouts(t, as)

		authHas(t, "invalid accentColor",
			as.MustFail("auth.profile_update", map[string]any{"preferences": map[string]any{"accentColor": "url(javascript:x)"}}, false), "accentColor")
		authHas(t, "external defaultLandingPage",
			as.MustFail("auth.profile_update", map[string]any{"preferences": map[string]any{"defaultLandingPage": "https://example.test/"}}, false), "defaultLandingPage")
		themeID := "custom-mcpe2e-" + t.Surface[:3]
		bad := map[string]any{"id": themeID, "name": "E2E", "light": authPalette("red"), "dark": authPalette("#112233")}
		authHas(t, "custom theme with a named color",
			as.MustFail("auth.profile_update", map[string]any{"preferences": map[string]any{"customThemes": []any{bad}}}, false), "not a valid color")
		good := map[string]any{"id": themeID, "name": "E2E", "light": authPalette("#eeeeee"), "dark": authPalette("#112233")}
		as.Must("auth.profile_update", map[string]any{"preferences": map[string]any{"customThemes": []any{good}, "applicationTheme": themeID}})
		me = as.Must("auth.me", nil)
		if themes := Str(me, "preferences.customThemes"); !strings.Contains(themes, `"id":"`+themeID+`"`) || Str(me, "preferences.applicationTheme") != themeID {
			t.Fatalf("auth.me custom themes = %s, applicationTheme %q", themes, Str(me, "preferences.applicationTheme"))
		}

		authAvatar(t, as, u)
	})
}

// authLayouts sets the web UI's two layouts: the sidebar's is stored as
// sent (an unknown section too) and replaced whole, within the declared
// lengths, and the dashboard's keeps the network widget and several plugin
// widgets, and drops an unknown type.
func authLayouts(t, as *T) {
	t.Helper()
	sidebar := func(sections, hidden []any) map[string]any {
		return map[string]any{"preferences": map[string]any{"sidebarLayout": map[string]any{"sections": sections, "hidden": hidden}}}
	}
	section := func(id string, items ...any) map[string]any { return map[string]any{"id": id, "items": items} }
	preferences := func() map[string]any {
		prefs, _ := as.Must("auth.me", nil)["preferences"].(map[string]any)
		return prefs
	}
	stored := func() (sections, hidden string) {
		layout, _ := preferences()["sidebarLayout"].(map[string]any)
		var out []string
		for _, it := range platformList(layout, "sections") {
			out = append(out, Str(it, "id")+Str(it, "items"))
		}
		return strings.Join(out, " "), Str(layout, "hidden")
	}
	as.Must("auth.profile_update", sidebar([]any{section("resources", "/images", "/containers"), section("nosuch", "/nowhere")}, []any{"/events"}))
	if sections, hidden := stored(); sections != `resources["/images","/containers"] nosuch["/nowhere"]` || hidden != `["/events"]` {
		t.Fatalf("sidebarLayout stored as %q, hidden %s", sections, hidden)
	}
	as.Must("auth.profile_update", sidebar([]any{section("deploy", "/projects")}, []any{}))
	if sections, hidden := stored(); sections != `deploy["/projects"]` || hidden != "[]" {
		t.Fatalf("sidebarLayout replaced with %q, hidden %s", sections, hidden)
	}
	authHas(t, "a section id over 64 characters",
		as.MustFail("auth.profile_update", sidebar([]any{section(strings.Repeat("s", 65), "/projects")}, []any{}), false), "maxLength")

	widget := func(typ, id string) map[string]any {
		return map[string]any{"id": id, "type": typ, "x": 0, "y": 0, "w": 4, "h": 4}
	}
	// The IDs the web UI shows a plugin's widget under. This checks only
	// that Arcane stores them.
	as.Must("auth.profile_update", map[string]any{"preferences": map[string]any{"dashboardLayout": []any{
		widget("network", "network"), widget("plugin", "plugin:mcpe2e-one"), widget("plugin", "plugin:mcpe2e-two"), widget("nosuch", "nosuch"),
	}}})
	var kept []string
	for _, w := range platformList(preferences(), "dashboardLayout") {
		kept = append(kept, Str(w, "type")+"/"+Str(w, "id"))
	}
	if got := strings.Join(kept, " "); got != "network/network plugin/plugin:mcpe2e-one plugin/plugin:mcpe2e-two" {
		t.Fatalf("dashboardLayout stored as %s", got)
	}
}

// authAvatar uploads an avatar as u, reads it back through user.avatar and
// deletes it (always confirmed).
func authAvatar(t, as *T, u identityUser) {
	t.Helper()
	up := as.Must("auth.avatar_upload", authFile("avatar.png", authImage(t, "png", color.RGBA{R: 200, A: 255})))
	if Str(up, "id") != u.ID || !strings.Contains(Str(up, "avatarUrl"), u.ID) {
		t.Fatalf("auth.avatar_upload = %v", up)
	}
	if av := t.Must("user.avatar", map[string]any{"userId": u.ID}); !strings.HasPrefix(Str(av, "contentType"), "image/") {
		t.Fatalf("user.avatar = %v", av)
	}
	as.MustFail("auth.avatar_delete", nil, false)
	if del := as.MustConfirm("auth.avatar_delete", nil); Str(del, "id") != u.ID || Str(del, "avatarUrl") != "" {
		t.Fatalf("auth.avatar_delete = %v", del)
	}
	if Str(as.Must("auth.me", nil), "avatarUrl") != "" {
		t.Fatal("auth.me still has an avatarUrl after avatar_delete")
	}
}

// TestAuthV3_Backdrop covers the caller's own background image on manager
// b: none at first, a PNG then a JPEG, a refused text file, another user who
// does not see it, and the delete that leaves none, as the user started.
func TestAuthV3_Backdrop(t *testing.T) {
	EachSurfaceWith(t, Options{Env: BLocal}, func(t *T) {
		u := authNewUser(t, "bd")
		as := identitySession(t, u)

		authHas(t, "auth.backdrop_get before any upload", as.MustFail("auth.backdrop_get", nil, false), "no background image")

		pngData := authImage(t, "png", color.RGBA{G: 180, A: 255})
		up := as.Must("auth.backdrop_upload", authFile("backdrop.png", pngData))
		url1 := Str(up, "backdropUrl")
		if Str(up, "id") != u.ID || !strings.HasPrefix(url1, "/api/auth/me/backdrop?v=") {
			t.Fatalf("auth.backdrop_upload = %v", up)
		}
		got := as.MustResult("auth.backdrop_get", nil, false)
		if Str(got.Data, "contentType") != "image/png" || Str(got.Data, "bytes") != strconv.Itoa(len(pngData)) {
			t.Fatalf("auth.backdrop_get after a PNG = %v (sent %d bytes)", got.Data, len(pngData))
		}

		jpgData := authImage(t, "jpeg", color.RGBA{B: 180, A: 255})
		up = as.Must("auth.backdrop_upload", authFile("backdrop.jpg", jpgData))
		if url2 := Str(up, "backdropUrl"); url2 == "" || url2 == url1 {
			t.Fatalf("auth.backdrop_upload of another image kept backdropUrl %q", url2)
		}
		if g := as.Must("auth.backdrop_get", nil); Str(g, "contentType") != "image/jpeg" || Str(g, "bytes") != strconv.Itoa(len(jpgData)) {
			t.Fatalf("auth.backdrop_get after a JPEG = %v (sent %d bytes)", g, len(jpgData))
		}
		as.MustFail("auth.backdrop_upload", authFile("notes.txt", []byte("not an image at all\n")), false)
		if g := as.Must("auth.backdrop_get", nil); Str(g, "contentType") != "image/jpeg" {
			t.Fatalf("a refused upload replaced the image: %v", g)
		}

		// Per user: another user has none.
		other := identitySession(t, authNewUser(t, "bd2"))
		other.MustFail("auth.backdrop_get", nil, false)

		as.MustFail("auth.backdrop_delete", nil, false)
		if del := as.MustConfirm("auth.backdrop_delete", nil); Str(del, "id") != u.ID || Str(del, "backdropUrl") != "" {
			t.Fatalf("auth.backdrop_delete = %v", del)
		}
		as.MustFail("auth.backdrop_get", nil, false)
		if Str(as.Must("auth.me", nil), "backdropUrl") != "" {
			t.Fatal("auth.me still has a backdropUrl after backdrop_delete")
		}
	})
}
