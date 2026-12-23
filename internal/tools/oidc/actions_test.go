// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package oidc_test

import (
	"encoding/base64"
	"encoding/json"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/api"
	"github.com/jmrplens/arcane-mcp/v3/internal/openapi"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/oidc"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// catalog builds the catalog once for every test of the package.
var catalog = sync.OnceValues(func() (*actioncatalog.Catalog, error) {
	return tools.BuildCatalog(actioncatalog.Options{})
})

// lookup returns a copy of an oidc action as the catalog serves it, input
// schema and parameter notes applied.
func lookup(t *testing.T, id string) *toolutil.ActionSpec {
	t.Helper()
	cat, err := catalog()
	if err != nil {
		t.Fatal(err)
	}
	spec, ok := cat.Lookup(id)
	if !ok {
		t.Fatalf("%s missing", id)
	}
	c := *spec
	return &c
}

// paramNote returns the description the served schema gives a top-level
// parameter.
func paramNote(t *testing.T, id, name string) string {
	t.Helper()
	prop, _ := toolutil.SchemaProperties(lookup(t, id).InputSchema)[name].(map[string]any)
	desc, _ := prop["description"].(string)
	return desc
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

// TestDestructive_OIDCActions: only role_mapping_delete needs confirmation,
// on every call, with a note. The logins create or link a user and replace
// what the provider's claims grant it by design, the creates and updates
// set values a later call sets back, and the reads change nothing.
func TestDestructive_OIDCActions(t *testing.T) {
	for _, s := range oidc.Specs() {
		want := s.ID == oidc.ActionRoleMappingDelete
		if s.Destructive != want {
			t.Errorf("%s destructive = %v, want %v", s.ID, s.Destructive, want)
		}
		if len(s.DestructiveWhen) > 0 {
			t.Errorf("%s has DestructiveWhen %v, want none", s.ID, s.DestructiveWhen)
		}
		if s.Destructive && (s.ConfirmNote == nil || s.ConfirmNote.Text == "") {
			t.Errorf("%s is destructive without a ConfirmNote", s.ID)
		}
	}
	del := lookup(t, oidc.ActionRoleMappingDelete)
	if !del.DestructiveFor(map[string]any{"id": "m1"}) {
		t.Error("role_mapping_delete is not destructive for a plain call")
	}
	note := del.ConfirmNoteFor(map[string]any{"id": "m1"})
	for _, w := range []string{"deleted at once", "until their next OIDC login or the next LDAP sync"} {
		if !strings.Contains(note, w) {
			t.Errorf("role_mapping_delete ConfirmNote = %q, want %q", note, w)
		}
	}
}

// TestUsage_ArcaneV321: the sentences that changed with Arcane v3.2.1 or
// were not true of it before.
func TestUsage_ArcaneV321(t *testing.T) {
	for _, c := range []struct {
		id     string
		want   []string
		reject []string
	}{
		{oidc.ActionStatus, []string{"mergeAccounts", "providerName and providerLogoUrl", "settings.authentication_get"}, []string{"envForced", "envConfigured", "settings.get"}},
		{oidc.ActionConfig, []string{"settings.authentication_get", "settings.authentication_update", "never the client secret"}, []string{"settings.update", "env-override"}},
		{oidc.ActionAuthUrl, []string{"signs with a key of its own", "cannot be built by hand", "within 10 minutes", "PKCE S256", "ARCANE_URL"}, []string{"stores in the state cookie"}},
		{oidc.ActionCallback, []string{"5 calls a minute", "nonce", "group.idp_mapping_list", "oidcMergeAccounts", "no global admin", "disabled user gets 403 user account is disabled"}, nil},
		{oidc.ActionDeviceAuthStart, []string{"30 calls a minute", "500 (Failed to generate OIDC auth URL)"}, nil},
		{oidc.ActionDeviceTokenExchange, []string{"30 calls a minute", "access_denied 403", "403 mfa_required", "no nonce in this flow"}, nil},
		{oidc.ActionRoleMappingCreate, []string{"keeps duplicates", "source ldap", "LDAP sync"}, []string{"OIDC_ROLE_MAPPINGS env"}},
		{oidc.ActionRoleMappingUpdate, []string{"Changes only the fields passed", "null makes the mapping global"}, []string{"Full replace", "omitting environmentId makes"}},
		{oidc.ActionRoleMappingDelete, []string{"ARCANE_OIDC_ROLE_MAPPINGS", "409", "404"}, nil},
		{oidc.ActionRoleMappingList, []string{"ARCANE_OIDC_ROLE_MAPPINGS", "sorted by claimValue then roleId", "LDAP syncs"}, nil},
	} {
		s := lookup(t, c.id)
		text := s.Usage + " " + strings.Join(s.NextSteps, " ")
		for _, w := range c.want {
			if !strings.Contains(text, w) {
				t.Errorf("%s usage lacks %q: %s", c.id, w, text)
			}
		}
		for _, r := range c.reject {
			if strings.Contains(text, r) {
				t.Errorf("%s usage still says %q: %s", c.id, r, text)
			}
		}
	}
}

// TestParamNotes_ArcaneV321: the parameter notes that changed with Arcane
// v3.2.1.
func TestParamNotes_ArcaneV321(t *testing.T) {
	for _, c := range []struct {
		id, name string
		want     []string
	}{
		{oidc.ActionAuthUrl, "redirectUri", []string{"ignored by Arcane v3.3.1", "send an empty string"}},
		{oidc.ActionAuthUrl, "mobileRedirectUri", []string{"ARCANE_OIDC_MOBILE_REDIRECT_URIS", "`settings.authentication_get`"}},
		{oidc.ActionCallback, "oidcState", []string{"state signature is invalid", "only the value it issued works"}},
		{oidc.ActionRoleMappingUpdate, "environmentId", []string{"Left out, the current scope stays", "null makes the mapping global"}},
		{oidc.ActionRoleMappingUpdate, "claimValue", []string{"Left out, the current one stays", "LDAP sync"}},
		{oidc.ActionRoleMappingDelete, "id", []string{"ARCANE_OIDC_ROLE_MAPPINGS"}},
	} {
		got := paramNote(t, c.id, c.name)
		for _, w := range c.want {
			if !strings.Contains(got, w) {
				t.Errorf("%s %s note = %q, want %q", c.id, c.name, got, w)
			}
		}
	}
}

// TestStateCookieExample: the callback's oidcState example has the shape
// Arcane v3.2.1 issues (GenerateAuthURL, internal/oidc/service.go:221-239):
// unpadded base64url JSON with state, nonce, code_verifier and created_at,
// a dot, and a 32-byte MAC, and its state matches the example's state.
func TestStateCookieExample(t *testing.T) {
	s := lookup(t, oidc.ActionCallback)
	cookie, _ := s.Example["oidcState"].(string)
	payload, mac, ok := strings.Cut(cookie, ".")
	if !ok || strings.ContainsAny(cookie, "=+/") {
		t.Fatalf("oidcState example %q is not payload.mac in unpadded base64url", cookie)
	}
	raw, err := base64URL(payload)
	if err != nil {
		t.Fatal(err)
	}
	var state map[string]any
	if err = json.Unmarshal(raw, &state); err != nil {
		t.Fatal(err)
	}
	if w, g := []string{"code_verifier", "created_at", "nonce", "state"}, slices.Sorted(maps.Keys(state)); !slices.Equal(w, g) {
		t.Errorf("state fields = %v, want %v", g, w)
	}
	if state["state"] != s.Example["state"] {
		t.Errorf("signed state %v differs from the example's state %v", state["state"], s.Example["state"])
	}
	sum, err := base64URL(mac)
	if err != nil || len(sum) != 32 {
		t.Errorf("mac %q is not an HMAC-SHA256 (%d bytes, %v)", mac, len(sum), err)
	}
}

// TestUpdateInput_TakesNull: role_mapping_update takes a null environmentId
// (the mapping becomes global), as Arcane v3.2.1 does, and still refuses a
// null claimValue or roleId and unknown fields.
func TestUpdateInput_TakesNull(t *testing.T) {
	s := lookup(t, oidc.ActionRoleMappingUpdate)
	for _, args := range []map[string]any{
		{"id": "m", "environmentId": nil},
		{"id": "m", "environmentId": "e1"},
		{"id": "m", "roleId": "role_viewer"},
		{"id": "m", "claimValue": "devs", "roleId": "role_viewer", "environmentId": nil},
	} {
		if err := s.ValidateArgs(args); err != nil {
			t.Errorf("%v refused: %v", args, err)
		}
	}
	for _, args := range []map[string]any{
		{"environmentId": nil},
		{"id": "m", "claimValue": nil},
		{"id": "m", "roleId": nil},
		{"id": "m", "source": "manual"},
	} {
		if err := s.ValidateArgs(args); err == nil {
			t.Errorf("%v accepted", args)
		}
	}
}

// updateOperation returns Arcane's update-oidc-role-mapping operation,
// parsed from the vendored spec.
func updateOperation(t *testing.T) *openapi.Operation {
	t.Helper()
	doc, err := openapi.Default(api.OpenAPI)
	if err != nil {
		t.Fatal(err)
	}
	op, ok := doc.Operation("update-oidc-role-mapping")
	if !ok {
		t.Fatal("update-oidc-role-mapping not in the vendored spec")
	}
	return op
}

// withoutProse returns the schema node with descriptions and examples
// removed at every depth. The keys of a properties object are names, never
// prose.
func withoutProse(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			switch k {
			case "description", "examples":
				continue
			case "properties":
				named, _ := e.(map[string]any)
				kept := make(map[string]any, len(named))
				for name, sub := range named {
					kept[name] = withoutProse(sub)
				}
				out[k] = kept
				continue
			}
			out[k] = withoutProse(e)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = withoutProse(e)
		}
		return out
	default:
		return v
	}
}

// roundTrip passes v through JSON, so values compare as the validator
// sees them.
func roundTrip(t *testing.T, v any) any {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out any
	if err = json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// TestUpdateInputSchema_MatchesOperation: the hand schema is the one
// openapi.Parse derives from update-oidc-role-mapping, prose aside, with
// only environmentId widened to take null. A later Arcane release that
// changes the body fails here, so the hand schema is brought along.
func TestUpdateInputSchema_MatchesOperation(t *testing.T) {
	want, ok := withoutProse(updateOperation(t).InputSchema()).(map[string]any)
	if !ok {
		t.Fatal("the operation's input schema is not an object")
	}
	var hand map[string]any
	for _, s := range oidc.Specs() {
		if s.ID == oidc.ActionRoleMappingUpdate {
			hand = s.InputSchema
		}
	}
	got, ok := withoutProse(hand).(map[string]any)
	if !ok {
		t.Fatal("the hand input schema is not an object")
	}
	wantProps, _ := want["properties"].(map[string]any)
	gotProps, _ := got["properties"].(map[string]any)
	if w, g := slices.Sorted(maps.Keys(wantProps)), slices.Sorted(maps.Keys(gotProps)); !slices.Equal(w, g) {
		t.Fatalf("properties = %v, the operation has %v", g, w)
	}
	p, _ := gotProps["environmentId"].(map[string]any)
	if !reflect.DeepEqual(p["type"], []any{"string", "null"}) {
		t.Errorf("environmentId type = %v, want string or null", p["type"])
	}
	wp, _ := wantProps["environmentId"].(map[string]any)
	wp["type"] = p["type"]
	if !reflect.DeepEqual(roundTrip(t, got), roundTrip(t, want)) {
		t.Errorf("hand schema departs from the operation's beyond the nullable environmentId:\n got %v\nwant %v", roundTrip(t, got), roundTrip(t, want))
	}
}

// TestUpdate_SendsNull: the generic executor sends a null environmentId in
// the PATCH body (what makes the mapping global in Arcane), and leaves out
// what the call does not give, so Arcane keeps those fields.
func TestUpdate_SendsNull(t *testing.T) {
	s := lookup(t, oidc.ActionRoleMappingUpdate)
	s.Operation = updateOperation(t)
	req, err := toolutil.BuildRequest(&toolutil.Deps{}, s, map[string]any{"id": "m1", "environmentId": nil})
	if err != nil {
		t.Fatal(err)
	}
	if req.Method != http.MethodPatch || req.Path != "/oidc/mappings/m1" {
		t.Errorf("request = %s %s, want PATCH /oidc/mappings/m1", req.Method, req.Path)
	}
	var body map[string]any
	if err = json.Unmarshal(req.Body, &body); err != nil {
		t.Fatalf("body %q: %v", req.Body, err)
	}
	if want := map[string]any{"environmentId": nil}; !reflect.DeepEqual(body, want) {
		t.Errorf("body = %v, want %v", body, want)
	}
}

// TestServedText_D47 holds every text the overlay serves (usage, aliases,
// confirm notes, parameter notes, next steps) to printable ASCII without a
// semicolon.
func TestServedText_D47(t *testing.T) {
	for _, s := range oidc.Specs() {
		texts := append([]string{s.Title, s.Usage, s.NoNextSteps}, s.Aliases...)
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

// base64URL decodes unpadded base64url, the encoding of Arcane's state
// cookie.
func base64URL(s string) ([]byte, error) {
	return base64.RawURLEncoding.DecodeString(s)
}
