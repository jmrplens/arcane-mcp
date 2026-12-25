// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package auth_test

import (
	"bytes"
	"context"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/netfixture"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/auth"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// spec returns the auth action id from the domain's own declarations.
func spec(t *testing.T, id string) *toolutil.ActionSpec {
	t.Helper()
	for _, s := range auth.Specs() {
		if s.ID == id {
			return &s
		}
	}
	t.Fatalf("%s not declared", id)
	return nil
}

// TestDestructive_AuthActions: change_password and logout_other_sessions
// revoke the account's other sessions, the two deletes drop an image Arcane
// keeps no copy of, so they ask on every call. logout asks only when it is
// given a refresh token in any of its three forms, even an empty one (the
// condition is the argument's presence, D10), since that revokes the
// token's session whoever holds it (auth/service.go
// RevokeSessionByRefreshToken). Without one it ends this server's own
// session, which it opens again. The uploads replace an image, as
// app_image's uploads do, and stay non-destructive.
func TestDestructive_AuthActions(t *testing.T) {
	none := map[string]any{}
	file := map[string]any{"file": map[string]any{"filename": "a.png", "contentBase64": "iVBORw0KGgo="}}
	cases := []struct {
		id   string
		args map[string]any
		want bool
	}{
		{auth.ActionChangePassword, map[string]any{"currentPassword": "a", "newPassword": "b"}, true},
		{auth.ActionLogoutOtherSessions, none, true},
		{auth.ActionAvatarDelete, none, true},
		{auth.ActionBackdropDelete, none, true},
		{auth.ActionLogout, map[string]any{"refreshToken": "r"}, true},
		{auth.ActionLogout, map[string]any{"refreshToken": ""}, true},
		{auth.ActionLogout, map[string]any{"refresh": "r"}, true},
		{auth.ActionLogout, map[string]any{"secureRefresh": "r"}, true},
		{auth.ActionLogout, none, false},
		{auth.ActionLogin, map[string]any{"username": "u", "password": "p"}, false},
		{auth.ActionRefresh, map[string]any{"refreshToken": "r"}, false},
		{auth.ActionProfileUpdate, map[string]any{"preferences": map[string]any{"customThemes": []any{}}}, false},
		{auth.ActionAvatarUpload, file, false},
		{auth.ActionBackdropUpload, file, false},
		{auth.ActionBackdropGet, none, false},
		{auth.ActionMe, none, false},
		{auth.ActionBootstrap, none, false},
	}
	for _, c := range cases {
		if got := spec(t, c.id).DestructiveFor(c.args); got != c.want {
			t.Errorf("%s %v destructive = %v, want %v", c.id, c.args, got, c.want)
		}
	}
	for _, id := range []string{auth.ActionChangePassword, auth.ActionLogoutOtherSessions, auth.ActionAvatarDelete, auth.ActionBackdropDelete} {
		if spec(t, id).ConditionallyDestructive() {
			t.Errorf("%s should be destructive on every call", id)
		}
	}
	if !spec(t, auth.ActionLogout).ConditionallyDestructive() {
		t.Errorf("%s should be destructive only with a refresh token", auth.ActionLogout)
	}
}

// TestConfirmNotes: logout with a token says whose session goes,
// change_password that the other sessions end and ARCANE_PASSWORD must
// follow, logout_other_sessions that an API key ends every session, and no
// note shows on a logout without a token.
func TestConfirmNotes(t *testing.T) {
	cases := []struct {
		id   string
		args map[string]any
		want []string
	}{
		{auth.ActionLogout, map[string]any{"refreshToken": "r"}, []string{"Revokes the session the refresh token belongs to", "whichever account holds it", "tokens stop working"}},
		{auth.ActionChangePassword, map[string]any{"currentPassword": "a", "newPassword": "b"}, []string{"Every other session of the account is signed out", "API key", "ARCANE_PASSWORD must be updated"}},
		{auth.ActionLogoutOtherSessions, map[string]any{}, []string{"signed out", "every session of the key's owner ends"}},
	}
	for _, c := range cases {
		note := spec(t, c.id).ConfirmNoteFor(c.args)
		for _, w := range c.want {
			if !strings.Contains(note, w) {
				t.Errorf("%s note lacks %q: %q", c.id, w, note)
			}
		}
	}
	if note := spec(t, auth.ActionLogout).ConfirmNoteFor(map[string]any{}); note != "" {
		t.Errorf("logout without a token shows a confirm note: %q", note)
	}
}

// TestUsage_ArcaneV321 holds the usage notes to what Arcane v3.2.1 does
// (backend/internal/auth/handler.go, service.go, user/service.go,
// bootstrap/manager_bootstrap.go) and away from what v2 did and the earlier
// text said: the per-user background image, the bootstrap answer without a
// permission manifest, the LDAP sign-in, the password policy settings.
func TestUsage_ArcaneV321(t *testing.T) {
	cases := []struct {
		id   string
		want []string
		not  []string
	}{
		{auth.ActionMe, []string{"groups", "resourcePermissionsByEnv", "isGlobalAdmin", "backdropUrl"}, nil},
		{auth.ActionLogin, []string{"synced from LDAP", "authSessionTimeout", "disabled account with 403", "both off", "5 calls per minute"}, []string{"fails when local authentication is disabled"}},
		{auth.ActionRefresh, []string{"rotates", "account is disabled", "30 calls per minute"}, nil},
		{auth.ActionLogout, []string{"whichever account it belongs to", "ends nothing"}, nil},
		{auth.ActionLogoutOtherSessions, []string{"WebSocket streams close", "every session of the key's owner"}, nil},
		{auth.ActionChangePassword, []string{"authPasswordMinLength", "authPasswordRequireSymbol", "settings.public", "5 calls per minute", "ARCANE_PASSWORD"}, []string{"authPasswordPolicy"}},
		{auth.ActionProfileUpdate, []string{"replaces its whole stored value", "username and password are accepted but ignored", "synced from LDAP", "tablePreferences and splitPaneSizes merge key by key", "at most 200 tablePreferences entries", "256 KiB of preferences in all"}, nil},
		{auth.ActionBootstrap, []string{"no permission manifest", "role.permissions", "2 seconds", "empty while the account must change its password"}, []string{"and the permission manifest"}},
		{auth.ActionBackdropGet, []string{"preferences.backdrop is custom", "404 no background image uploaded", "Each user has their own", "ARCANE_MCP_MAX_DOWNLOAD_BYTES (4 MiB by default)", "truncated true"}, nil},
		{auth.ActionBackdropUpload, []string{"10 MB", "Other users keep their own", "backdropUrl changes with every different image", "preferences.backdrop is custom"}, nil},
		{auth.ActionBackdropDelete, []string{"Other users keep their own", "without backdropUrl"}, nil},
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
	me := spec(t, auth.ActionMe)
	if len(me.NextSteps) != 1 || !strings.Contains(me.NextSteps[0], "403 password change required") || strings.Contains(me.NextSteps[0], "does not insist") {
		t.Errorf("auth.me next steps miss the v3.2.1 password change gate: %q", me.NextSteps)
	}
	upload := spec(t, auth.ActionBackdropUpload)
	if len(upload.NextSteps) != 1 || !strings.Contains(upload.NextSteps[0], "`auth.profile_update`") {
		t.Errorf("auth.backdrop_upload next steps miss selecting the image: %q", upload.NextSteps)
	}
	for _, id := range []string{auth.ActionLogin, auth.ActionRefresh} {
		for _, text := range append(spec(t, id).NextSteps, spec(t, id).ParamNotes["refreshToken"].Description) {
			if strings.Contains(text, "JWT_REFRESH_EXPIRY") && !strings.Contains(text, "ARCANE_JWT_REFRESH_EXPIRY") {
				t.Errorf("%s names the v2 variable: %q", id, text)
			}
		}
	}
}

// TestParamNotes_ArcaneV321 holds the parameter notes v3.2.1 needs: the
// ignored username and password of the profile route, the custom theme
// palette (every token of types.ThemePalette described once), the
// dashboard layout as normalizeDashboardLayout keeps it, and the password
// policy that replaced authPasswordPolicy.
func TestParamNotes_ArcaneV321(t *testing.T) {
	cases := []struct {
		id, param string
		want      []string
		not       []string
	}{
		{auth.ActionProfileUpdate, "username", []string{"Ignored here", "`user.update`"}, nil},
		{auth.ActionProfileUpdate, "password", []string{"Ignored here", "`auth.change_password`"}, nil},
		{auth.ActionProfileUpdate, "displayName", []string{"at most 255 characters"}, []string{"no length limit"}},
		{auth.ActionProfileUpdate, "preferences.customThemes", []string{"at most 20", "replaces the whole stored list"}, nil},
		{auth.ActionProfileUpdate, "preferences.customThemes[].id", []string{"custom-", "48 characters", "`auth.me`"}, nil},
		{auth.ActionProfileUpdate, "preferences.customThemes[].dark", []string{"33 color tokens", "named color", "400"}, nil},
		{auth.ActionProfileUpdate, "preferences.customThemes[].light", []string{"33 color tokens", "oklch()"}, nil},
		{auth.ActionProfileUpdate, "preferences.dashboardLayout", []string{"first 50", "silently drops", "12-column", "memory, network)", "containerLogs and environment may repeat", "plugin takes one widget per plugin"}, []string{"environment and plugin may repeat"}},
		// all-environments-view.svelte gives a plugin's widget the ID
		// plugin:<id>, and resolveDashboardLayout drops the others.
		{auth.ActionProfileUpdate, "preferences.dashboardLayout[].id", []string{"new UUID", "`auth.me`", "For a plugin widget send plugin:<plugin id>, with the id from `plugin.list`", "the web UI does not show that widget"}, []string{"environment, plugin)"}},
		{auth.ActionProfileUpdate, "preferences", []string{"dashboardLayout, sidebarLayout, customThemes) are each replaced whole"}, nil},
		{auth.ActionProfileUpdate, "preferences.sidebarLayout", []string{"replaced as a whole", "stores it as sent", "default sidebar back"}, nil},
		{auth.ActionProfileUpdate, "preferences.sidebarLayout.sections", []string{"at most 20", "left out is not hidden"}, nil},
		{auth.ActionProfileUpdate, "preferences.sidebarLayout.sections[].id", []string{"overview, deploy, resources, swarm, podman, plugins or administration", "64 characters", "`auth.me`"}, nil},
		{auth.ActionProfileUpdate, "preferences.sidebarLayout.sections[].items", []string{"/containers", "at most 100", "not null"}, nil},
		{auth.ActionProfileUpdate, "preferences.sidebarLayout.hidden", []string{"at most 100", "no permission changes"}, nil},
		{auth.ActionProfileUpdate, "preferences.dashboardLayout[].config.environmentIds", []string{"`environment.list`", "only the first", "keeps 50"}, nil},
		{auth.ActionProfileUpdate, "preferences.dashboardLayout[].config.resourceId", []string{"`container.list`", "`project.list`", "256"}, nil},
		{auth.ActionProfileUpdate, "preferences.backdrop", []string{"`auth.backdrop_upload`", "ribbon", "none"}, nil},
		{auth.ActionChangePassword, "newPassword", []string{"authPasswordMinLength", "12 by default", "never fewer than 8", "`settings.public`"}, []string{"authPasswordPolicy", "basic"}},
		{auth.ActionChangePassword, "currentPassword", []string{"400", "401", "LDAP"}, nil},
		{auth.ActionLogin, "password", []string{"LDAP", "401"}, nil},
		{auth.ActionBackdropUpload, "file", []string{"10 MB", "PNG, JPEG or WebP"}, nil},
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
	var tokens int
	for param, note := range spec(t, auth.ActionProfileUpdate).ParamNotes {
		if strings.HasPrefix(param, "preferences.customThemes[].dark.") {
			tokens++
			if !strings.HasPrefix(note.Description, "Color of ") && !strings.Contains(note.Description, " color ") {
				t.Errorf("%s does not describe a color: %q", param, note.Description)
			}
		}
	}
	if tokens != 33 {
		t.Errorf("custom theme palette notes = %d, want the 33 tokens of types.ThemePalette", tokens)
	}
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

// TestServedText_D47 holds every text the overlay serves (usage, aliases,
// confirm notes, parameter notes, next steps) to printable ASCII without a
// semicolon.
func TestServedText_D47(t *testing.T) {
	for _, s := range auth.Specs() {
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

func logoutSpec(t *testing.T) *toolutil.ActionSpec {
	t.Helper()
	// The catalog attaches the OpenAPI operation the handler builds on.
	all, err := tools.AllSpecs()
	if err != nil {
		t.Fatal(err)
	}
	for i := range all {
		if all[i].ID == auth.ActionLogout {
			return &all[i]
		}
	}
	t.Fatal("auth.logout not found")
	return nil
}

func TestLogout_CredentialSent(t *testing.T) {
	tests := []struct {
		name       string
		opts       arcane.Options
		wantBearer bool
	}{
		{"api key and session uses the session", arcane.Options{APIKey: "k", Username: "u", Password: "p"}, true},
		{"session only uses the session", arcane.Options{Username: "u", Password: "p"}, true},
		{"api key only sends no credential", arcane.Options{APIKey: "k"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var gotKey, gotAuth string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/api/auth/login":
					_, _ = io.WriteString(w, `{"success":true,"data":{"status":"authenticated","token":"tok","refreshToken":"ref"}}`)
				case "/api/auth/logout":
					gotKey, gotAuth = r.Header.Get("X-API-Key"), r.Header.Get("Authorization")
					_, _ = io.WriteString(w, `{"success":true,"data":{"message":"Logged out successfully"}}`)
				default:
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()
			tt.opts.BaseURL = srv.URL
			c, err := arcane.New(tt.opts)
			if err != nil {
				t.Fatal(err)
			}
			res, err := logoutSpec(t).Run(context.Background(), &toolutil.Deps{Client: c}, map[string]any{})
			if err != nil || res.Data["message"] != "Logged out successfully" {
				t.Fatalf("res = %v, err = %v", res, err)
			}
			if tt.wantBearer && (gotAuth != "Bearer tok" || gotKey != "") {
				t.Errorf("want the session: Authorization=%q X-API-Key=%q", gotAuth, gotKey)
			}
			if !tt.wantBearer && (gotKey != "" || gotAuth != "") {
				t.Errorf("want no credential: Authorization=%q X-API-Key=%q", gotAuth, gotKey)
			}
		})
	}
}

// TestLogout_TransportError: a manager that cannot be reached is the
// handler's error, not an empty result.
func TestLogout_TransportError(t *testing.T) {
	c, err := arcane.New(arcane.Options{BaseURL: netfixture.DeadEndpoint(t), APIKey: "k"})
	if err != nil {
		t.Fatal(err)
	}
	if res, runErr := logoutSpec(t).Run(context.Background(), &toolutil.Deps{Client: c}, map[string]any{}); runErr == nil {
		t.Fatalf("logout against an endpoint that drops every connection: res = %v, want an error", res)
	}
}

// TestLogout_RequestNotBuilt_NothingSent: the handler builds its request
// from the operation the catalog attaches. A spec without one (the
// domain's own declaration, before the catalog joins the OpenAPI
// operation) fails the call naming the action, and neither the session
// nor anything else reaches Arcane.
func TestLogout_RequestNotBuilt_NothingSent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		t.Errorf("Arcane was called: %s %s", r.Method, r.URL)
	}))
	defer srv.Close()
	c, err := arcane.New(arcane.Options{BaseURL: srv.URL, Username: "u", Password: "p"})
	if err != nil {
		t.Fatal(err)
	}
	s := spec(t, auth.ActionLogout)
	if s.Operation != nil {
		t.Fatalf("the domain's declaration of %s already carries an operation", auth.ActionLogout)
	}
	res, runErr := s.Run(context.Background(), &toolutil.Deps{Client: c}, map[string]any{})
	if runErr == nil || !strings.Contains(runErr.Error(), "auth.logout has no OpenAPI operation") {
		t.Fatalf("res = %v, err = %v, want the missing operation named", res, runErr)
	}
}

// TestChangePassword_WrongCurrentPassword: Arcane v3.2.1 answers a wrong
// currentPassword with 401 "Current password is incorrect"
// (auth/handler.go:335-336), after the auth middleware accepted the call.
// The hint says the password passed was refused, not this server's
// credentials, while a 401 in other words (a refused key) keeps the
// credential hint.
func TestChangePassword_WrongCurrentPassword(t *testing.T) {
	s := spec(t, auth.ActionChangePassword)
	wrong := &arcane.APIError{Method: http.MethodPut, Path: "/api/auth/password", Status: http.StatusUnauthorized, Title: "Unauthorized", Detail: "Current password is incorrect"}
	got := toolutil.DescribeError(s, wrong, nil)
	for _, want := range []string{"Current password is incorrect", "refused the currentPassword passed", "those credentials are not at fault", "sends such a refused call once"} {
		if !strings.Contains(got, want) {
			t.Errorf("wrong password: %q lacks %q", got, want)
		}
	}
	if strings.Contains(got, "Check ARCANE_API_KEY") {
		t.Errorf("wrong password blames the server's credentials: %q", got)
	}
	for _, r := range s.ArgumentRefusals {
		if c := d47(r.Hint); c != -1 {
			t.Errorf("hint serves %q outside D47", c)
		}
	}
	key := &arcane.APIError{Method: http.MethodPut, Path: "/api/auth/password", Status: http.StatusUnauthorized, Title: "Unauthorized", Detail: "Invalid or expired API key"}
	if refused := toolutil.DescribeError(s, key, nil); !strings.Contains(refused, "Check ARCANE_API_KEY") || strings.Contains(refused, "currentPassword") {
		t.Errorf("refused key: %q", refused)
	}
}

// TestChangePassword_WrongCurrentPassword_SentOnce: with login credentials
// (a session), the wrong-password 401 reaches the route once: the server
// neither renews its session nor replays the call, so each call spends one
// of Arcane's 5 attempts per minute on /api/auth/password
// (bootstrap/manager_bootstrap.go:176-189), as the hint says. A 401 in
// other words (an expired session) is still renewed and replayed once.
func TestChangePassword_WrongCurrentPassword_SentOnce(t *testing.T) {
	for _, tc := range []struct {
		name, detail      string
		wantPuts, wantLog int
	}{
		{"wrong current password", "Current password is incorrect", 1, 1},
		{"expired session", "Invalid or expired token", 2, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var puts, logins, refreshes int
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/api/auth/login":
					logins++
					_, _ = io.WriteString(w, `{"success":true,"data":{"status":"authenticated","token":"tok","refreshToken":"ref"}}`)
				case "/api/auth/refresh":
					refreshes++
					_, _ = io.WriteString(w, `{"success":true,"data":{"token":"tok2","refreshToken":"ref2"}}`)
				case "/api/auth/password":
					puts++
					w.Header().Set("Content-Type", "application/problem+json")
					w.WriteHeader(http.StatusUnauthorized)
					_, _ = io.WriteString(w, `{"title":"Unauthorized","status":401,"detail":"`+tc.detail+`"}`)
				default:
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()
			c, err := arcane.New(arcane.Options{BaseURL: srv.URL, Username: "u", Password: "p"})
			if err != nil {
				t.Fatal(err)
			}
			s := catalogSpec(t, auth.ActionChangePassword)
			res := toolutil.Dispatch(context.Background(), &toolutil.Deps{Client: c}, toolutil.Policy{}, toolutil.Call{Spec: s, Args: map[string]any{"currentPassword": "Wrong-1", "newPassword": "N3w-Passw0rd!x"}, Confirm: true})
			if !res.IsError {
				t.Fatalf("result is not an error: %+v", res)
			}
			if puts != tc.wantPuts || logins+refreshes != tc.wantLog {
				t.Fatalf("requests to /api/auth/password = %d (want %d), logins %d + refreshes %d (want %d)", puts, tc.wantPuts, logins, refreshes, tc.wantLog)
			}
		})
	}
}

// catalogSpec returns the action as the catalog builds it, with its
// OpenAPI operation.
func catalogSpec(t *testing.T, id string) *toolutil.ActionSpec {
	t.Helper()
	all, err := tools.AllSpecs()
	if err != nil {
		t.Fatal(err)
	}
	for i := range all {
		if all[i].ID == id {
			return &all[i]
		}
	}
	t.Fatalf("%s not found", id)
	return nil
}

// TestRefreshTokenExample: the refreshToken example has the shape of the
// HS512 refresh token Arcane v3.2.1 signs (auth/service.go buildTokenPair),
// with its claims, and a signature of zero bytes that no key makes.
func TestRefreshTokenExample(t *testing.T) {
	token, _ := spec(t, auth.ActionRefresh).Example["refreshToken"].(string)
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatalf("refreshToken example %q is not a compact JWT", token)
	}
	decoded := make([][]byte, len(parts))
	for i, p := range parts {
		var err error
		if decoded[i], err = base64.RawURLEncoding.DecodeString(p); err != nil {
			t.Fatalf("part %d: %v", i, err)
		}
	}
	if got := string(decoded[0]); got != `{"alg":"HS512","typ":"JWT"}` {
		t.Errorf("header = %s", got)
	}
	var claims map[string]any
	if err := json.Unmarshal(decoded[1], &claims); err != nil {
		t.Fatal(err)
	}
	if want := []string{"app_version", "exp", "iat", "jti", "sid", "sub", "user_id"}; !slices.Equal(slices.Sorted(maps.Keys(claims)), want) {
		t.Errorf("claims = %v, want %v", claims, want)
	}
	if !bytes.Equal(decoded[2], make([]byte, sha512.Size)) {
		t.Errorf("signature = %x, want %d zero bytes", decoded[2], sha512.Size)
	}
}
