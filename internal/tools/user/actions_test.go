// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package user_test

import (
	"context"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/user"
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

// arcaneAt serves one route and copies the JSON body it got into body.
func arcaneAt(t *testing.T, method, path, answer string, body map[string]any) *arcane.Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != method || r.URL.Path != path {
			t.Errorf("request = %s %s, want %s %s", r.Method, r.URL.Path, method, path)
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

// TestDestructiveClassification: delete and ldap_sync always ask for
// confirmation, update only when it carries a password, and every
// destructive action names what is lost.
func TestDestructiveClassification(t *testing.T) {
	destructive := map[string]bool{user.ActionDelete: true, user.ActionLdapSync: true, user.ActionUpdate: true}
	for _, spec := range user.Specs() {
		if spec.Destructive != destructive[spec.ID] {
			t.Errorf("%s destructive = %v, want %v", spec.ID, spec.Destructive, destructive[spec.ID])
		}
		if conditional := len(spec.DestructiveWhen) > 0; conditional != (spec.ID == user.ActionUpdate) {
			t.Errorf("%s DestructiveWhen = %v", spec.ID, spec.DestructiveWhen)
		}
		if spec.Destructive && (spec.ConfirmNote == nil || spec.ConfirmNote.Text == "") {
			t.Errorf("%s is destructive without a ConfirmNote", spec.ID)
		}
	}
}

// TestUpdate_ConfirmsOnlyAPassword: a password replaces a credential and
// revokes every session of the user, so only a call with one confirms,
// an empty one included (the rule cannot tell it from a value).
func TestUpdate_ConfirmsOnlyAPassword(t *testing.T) {
	spec := lookup(t, user.ActionUpdate)
	for _, c := range []struct {
		args map[string]any
		want bool
	}{
		{map[string]any{"userId": "u1", "displayName": "Jane", "email": "", "timeFormat": "24h"}, false},
		{map[string]any{"userId": "u1", "password": "Harbor-Lantern-42!"}, true},
		{map[string]any{"userId": "u1", "password": ""}, true},
	} {
		if got := spec.DestructiveFor(c.args); got != c.want {
			t.Errorf("DestructiveFor(%v) = %v, want %v", c.args, got, c.want)
		}
	}
	note := spec.ConfirmNoteFor(map[string]any{"userId": "u1", "password": "Harbor-Lantern-42!"})
	for _, w := range []string{"replaces the user's password", "revokes every session", "An empty password changes nothing"} {
		if !strings.Contains(note, w) {
			t.Errorf("ConfirmNote = %q, want %q", note, w)
		}
	}
	if got := spec.DestructiveWhenText(); !strings.Contains(got, "password") {
		t.Errorf("DestructiveWhenText = %q, want password", got)
	}
}

// TestConfirmNotes: delete and ldap_sync name what goes.
func TestConfirmNotes(t *testing.T) {
	for _, c := range []struct {
		id   string
		want []string
	}{
		{user.ActionDelete, []string{"API keys, passkeys", "nothing can restore them"}},
		{user.ActionLdapSync, []string{"disabled (ldapSoftDeleteUsers, on by default) or deleted", "its LDAP roles and groups when ldapAttributeGroupName is set"}},
	} {
		note := lookup(t, c.id).ConfirmNoteFor(map[string]any{"userId": "u1"})
		for _, w := range c.want {
			if !strings.Contains(note, w) {
				t.Errorf("%s ConfirmNote = %q, want %q", c.id, note, w)
			}
		}
	}
}

// TestSchemas_LeaveOutTheFieldsArcaneDrops: Arcane v3.2.1's create and
// update handlers drop preferences and fontSize (user/handler.go:101-108,
// :190-191), so the closed schemas do not offer them, and keep Arcane's
// bounds on the rest.
func TestSchemas_LeaveOutTheFieldsArcaneDrops(t *testing.T) {
	want := []string{"displayName", "email", "locale", "password", "timeFormat", "username"}
	for _, c := range []struct {
		id       string
		extra    []string
		required []string
	}{
		{user.ActionCreate, nil, nil},
		{user.ActionUpdate, []string{"userId"}, []string{"userId"}},
	} {
		spec := lookup(t, c.id)
		props := toolutil.SchemaProperties(spec.InputSchema)
		got := slices.Sorted(maps.Keys(props))
		if exp := slices.Sorted(slices.Values(append(slices.Clone(want), c.extra...))); !slices.Equal(got, exp) {
			t.Errorf("%s inputs = %v, want %v", c.id, got, exp)
		}
		if spec.InputSchema["additionalProperties"] != false {
			t.Errorf("%s schema is open", c.id)
		}
		if req := toolutil.RequiredParams(spec.InputSchema); !slices.Equal(req, c.required) {
			t.Errorf("%s required = %v, want %v", c.id, req, c.required)
		}
		username, _ := props["username"].(map[string]any)
		if username["pattern"] != "^[^@]+$" || username["maxLength"] != 255.0 || username["minLength"] != 1.0 {
			t.Errorf("%s username = %v", c.id, username)
		}
		if p, _ := props["password"].(map[string]any); p["minLength"] != 8.0 {
			t.Errorf("%s password = %v", c.id, p)
		}
		if d, _ := props["displayName"].(map[string]any); d["maxLength"] != 255.0 {
			t.Errorf("%s displayName = %v", c.id, d)
		}
		if tf, _ := props["timeFormat"].(map[string]any); !reflect.DeepEqual(tf["enum"], []any{"auto", "12h", "24h"}) {
			t.Errorf("%s timeFormat = %v", c.id, tf)
		}
		for _, args := range []map[string]any{
			{"username": "jdoe", "password": "Harbor-Lantern-42!", "preferences": map[string]any{"themeMode": "dark"}},
			{"username": "jdoe", "password": "Harbor-Lantern-42!", "fontSize": 16},
		} {
			if c.id == user.ActionUpdate {
				args["userId"] = "u1"
			}
			if err := spec.ValidateArgs(args); err == nil {
				t.Errorf("%s accepted %v", c.id, args)
			}
		}
	}
}

// TestCreate_SendsTheAccount: user.create posts the given fields as the body.
func TestCreate_SendsTheAccount(t *testing.T) {
	spec := lookup(t, user.ActionCreate)
	body := map[string]any{}
	c := arcaneAt(t, http.MethodPost, "/api/users", `{"success":true,"data":{"id":"u1","username":"jdoe"}}`, body)
	args := map[string]any{"username": "jdoe", "password": "Harbor-Lantern-42!", "email": "jane.doe@example.com", "timeFormat": "12h"}
	if err := spec.ValidateArgs(args); err != nil {
		t.Fatalf("ValidateArgs: %v", err)
	}
	if _, err := spec.Run(context.Background(), &toolutil.Deps{Client: c, EnvironmentID: "0"}, args); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !reflect.DeepEqual(body, args) {
		t.Fatalf("body = %v, want %v", body, args)
	}
}

// TestUpdate_SendsOnlyThePassedFields: userId goes into the path and only
// the fields passed reach the body, an empty email included (it clears).
func TestUpdate_SendsOnlyThePassedFields(t *testing.T) {
	spec := lookup(t, user.ActionUpdate)
	body := map[string]any{}
	c := arcaneAt(t, http.MethodPatch, "/api/users/u1", `{"success":true,"data":{"id":"u1"}}`, body)
	args := map[string]any{"userId": "u1", "displayName": "Jane Doe", "email": ""}
	if err := spec.ValidateArgs(args); err != nil {
		t.Fatalf("ValidateArgs: %v", err)
	}
	if _, err := spec.Run(context.Background(), &toolutil.Deps{Client: c, EnvironmentID: "0"}, args); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if want := map[string]any{"displayName": "Jane Doe", "email": ""}; !reflect.DeepEqual(body, want) {
		t.Fatalf("body = %v, want %v", body, want)
	}
}

// paramNote returns the description the schema gives a top-level parameter.
func paramNote(t *testing.T, id, param string) string {
	t.Helper()
	prop, _ := toolutil.SchemaProperties(lookup(t, id).InputSchema)[param].(map[string]any)
	desc, _ := prop["description"].(string)
	return desc
}

// TestUsage_V321Facts pins the sentences checked against Arcane v3.2.1's
// source, each a fact a v2 or v3.0 note got wrong.
func TestUsage_V321Facts(t *testing.T) {
	for _, c := range []struct{ id, want string }{
		// The granular password policy (settings/model.go:136-140)
		// replaced authPasswordPolicy, in the authentication settings.
		{user.ActionCreate, "the password policy of settings.authentication_get: at least authPasswordMinLength characters (12 by default, never fewer than 8)"},
		{user.ActionCreate, "Preferences and the font size are each user's own, set with auth.profile_update"},
		// SubmittedFields: an empty email clears it (service.go:346-357).
		{user.ActionUpdate, "an empty displayName or email clears it"},
		// ClaimUsername compares LOWER(username).
		{user.ActionCreate, "409 when another user has it, compared case-insensitively since Arcane v3.5.0 and exactly before"},
		// scim/service.go ReplaceUser and PatchUser write what the provider
		// sends, through user/service.go UpdateProvisionedUser.
		{user.ActionUpdate, "over SCIM may set username, displayName and email again"},
		{user.ActionList, "disabled (set by the LDAP sync or by an identity provider over SCIM)"},
		{user.ActionUpdate, "revokes every session of the user, so a call with one needs confirm=true"},
		{user.ActionUpdate, "a password for your own user (since Arcane v3.2.1, use auth.change_password)"},
		{user.ActionUpdate, "an email change while the oidcMergeAccounts setting is on"},
		{user.ActionUpdate, "a user synced from LDAP while LDAP is on"},
		// SetPasswordAndRevokeSessionsExcept, ErrServiceAccountPassword
		// (v3.4.0), and ListUsersPaginated leaves service accounts out.
		{user.ActionUpdate, "a password for a service account (the user a federated credential logs in as)"},
		{user.ActionList, "Service accounts (the users that federated credentials log in as) are left out: federated_credential.list names them"},
		{user.ActionDelete, "Its sessions, API keys, passkeys, federated credentials, role assignments, group memberships and avatar go with it"},
		{user.ActionDelete, "403 for a user synced from LDAP that is not disabled while LDAP is on"},
		// ErrNoDirectoryUsers is a conflict, a directory failure unavailable
		// (ldap/service.go:104-107, :140-151).
		{user.ActionLdapSync, "409 when the directory returns no usable user while LDAP users exist, and 503 when the directory cannot be reached"},
		{user.ActionLdapSync, "while ldapSoftDeleteUsers is on (the default), or deleted when it is off"},
		{user.ActionLdapSync, "When ldapAttributeGroupName is set"},
		{user.ActionList, "users belong to the manager, not to an environment"},
		{user.ActionGet, "canDelete (false for the only global admin)"},
		{user.ActionAvatar, "The route is public, so no permission is needed"},
	} {
		if got := lookup(t, c.id).Usage; !strings.Contains(got, c.want) {
			t.Errorf("%s usage lacks %q:\n%s", c.id, c.want, got)
		}
	}
	for _, id := range []string{user.ActionCreate, user.ActionUpdate} {
		if got := lookup(t, id).Usage; strings.Contains(got, "authPasswordPolicy") {
			t.Errorf("%s usage still names authPasswordPolicy: %s", id, got)
		}
		if got := paramNote(t, id, "password"); !strings.Contains(got, "authPasswordRequireSymbol") || strings.Contains(got, "authPasswordPolicy") {
			t.Errorf("%s password note = %q", id, got)
		}
	}
	if got := paramNote(t, user.ActionUpdate, "email"); !strings.Contains(got, "An empty string removes the email") || strings.Contains(got, "unchanged") {
		t.Errorf("user.update email note = %q", got)
	}
	if got := lookup(t, user.ActionLdapSync).Usage; strings.Contains(got, "settings.get") {
		t.Errorf("user.ldap_sync usage names settings.get: %s", got)
	}
}
