// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package apikey_test

import (
	"encoding/json"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/api"
	"github.com/jmrplens/arcane-mcp/v3/internal/openapi"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/apikey"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// spec returns the api_key action id from the domain's own declarations.
func spec(t *testing.T, id string) *toolutil.ActionSpec {
	t.Helper()
	for _, s := range apikey.Specs() {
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

// TestDestructive_APIKeyActions: the two deletes need confirmation on every
// call (the key stops working at once), update only when it sends
// permissions, null and an empty list included (Arcane v3.2.1 UpdateApiKey
// replaces every stored grant with the list, as group.update's member
// lists), and the others never: the creates add a key, the reads change
// nothing, and a new name, description or expiry is set back by a later
// call.
func TestDestructive_APIKeyActions(t *testing.T) {
	id := map[string]any{"id": "k"}
	cases := []struct {
		id   string
		args map[string]any
		want bool
	}{
		{apikey.ActionDelete, id, true},
		{apikey.ActionMyDelete, id, true},
		{apikey.ActionUpdate, map[string]any{"id": "k", "permissions": []any{map[string]any{"permission": "users:list"}}}, true},
		{apikey.ActionUpdate, map[string]any{"id": "k", "permissions": []any{}}, true},
		{apikey.ActionUpdate, map[string]any{"id": "k", "permissions": nil}, true},
		{apikey.ActionUpdate, map[string]any{"id": "k", "name": "n", "description": nil, "expiresAt": nil}, false},
		{apikey.ActionUpdate, map[string]any{"id": "k", "expiresAt": "2020-01-01T00:00:00Z"}, false},
		{apikey.ActionCreate, map[string]any{"name": "n", "permissions": []any{map[string]any{"permission": "users:list"}}}, false},
		{apikey.ActionMyCreate, map[string]any{"name": "n"}, false},
		{apikey.ActionGet, id, false},
		{apikey.ActionList, map[string]any{}, false},
		{apikey.ActionMyList, map[string]any{}, false},
	}
	for _, c := range cases {
		if got := spec(t, c.id).DestructiveFor(c.args); got != c.want {
			t.Errorf("%s %v destructive = %v, want %v", c.id, c.args, got, c.want)
		}
	}
	for _, id := range []string{apikey.ActionDelete, apikey.ActionMyDelete} {
		if spec(t, id).ConditionallyDestructive() {
			t.Errorf("%s should be destructive on every call", id)
		}
	}
	if !spec(t, apikey.ActionUpdate).ConditionallyDestructive() {
		t.Errorf("%s should be destructive only with permissions", apikey.ActionUpdate)
	}
}

// TestConfirmNotes: the deletes say the key stops working (and, for the
// admin delete, that this server's own key is not spared), update that the
// list replaces every grant, and no other action carries a note.
func TestConfirmNotes(t *testing.T) {
	cases := []struct {
		id   string
		args map[string]any
		want []string
	}{
		{apikey.ActionDelete, map[string]any{"id": "k"}, []string{"deleted at once", "ARCANE_API_KEY", "401", "SCIM token", "scim.config", "until scim.token_rotate makes a new one"}},
		{apikey.ActionMyDelete, map[string]any{"id": "k"}, []string{"stops working at once", "401"}},
		{apikey.ActionUpdate, map[string]any{"id": "k", "permissions": []any{}}, []string{"replaces every grant", "removed at once", "empty list or null"}},
	}
	for _, c := range cases {
		note := spec(t, c.id).ConfirmNoteFor(c.args)
		for _, w := range c.want {
			if !strings.Contains(note, w) {
				t.Errorf("%s note lacks %q: %q", c.id, w, note)
			}
		}
	}
	if note := spec(t, apikey.ActionUpdate).ConfirmNoteFor(map[string]any{"id": "k", "expiresAt": nil}); note != "" {
		t.Errorf("update without permissions shows a confirm note: %q", note)
	}
	for _, id := range []string{apikey.ActionCreate, apikey.ActionMyCreate, apikey.ActionGet, apikey.ActionList, apikey.ActionMyList} {
		if s := spec(t, id); s.ConfirmNote != nil {
			t.Errorf("%s has a confirm note: %q", id, s.ConfirmNote.Text)
		}
	}
}

// TestUsage_ArcaneV341 holds the usage notes to what Arcane v3.4.1 does
// (backend/internal/apikey/handler.go, service.go and module.go,
// backend/internal/auth/handler.go NewHumaMiddleware, kit normalization,
// all checked live on the estate) and away from what the v2 text said: a
// create without grants, an expiry that cannot be removed, a 403 for an
// API key on the session-only routes.
func TestUsage_ArcaneV341(t *testing.T) {
	cases := []struct {
		id   string
		want []string
		not  []string
	}{
		{apikey.ActionCreate, []string{"name and at least one grant are needed, else it answers 400", "capped by the calling credential", "permissions it requires", "returned only in this answer"}, []string{"500"}},
		{apikey.ActionMyCreate, []string{"inherits the caller's role permissions", "400 without one", "A service account (the user a federated credential logs in as) has no personal keys: it is refused with 403", "an API key gets 401", "ARCANE_USERNAME and ARCANE_PASSWORD", "even when an API key is configured", "belongs to the ARCANE_USERNAME user", "owner of ARCANE_API_KEY"}, nil},
		{apikey.ActionMyList, []string{"personal and scoped", "newest first", "static admin key and environment pairing keys are left out", "with an API key too", "Not paginated"}, nil},
		{apikey.ActionMyDelete, []string{"personal or scoped", "an API key gets 401", "answers 404", "static admin key 403"}, nil},
		{apikey.ActionList, []string{"whoever owns it", "isStatic", "isBootstrap, no userId", "its permissions cover that environment alone", "notification.dispatch takes it as the environment's token", "never returned", "SCIM token (no userId, neither flag set"}, []string{"anything of the manager"}},
		{apikey.ActionGet, []string{"at most once every 5 minutes", "isStatic/isBootstrap", "unknown id answers 404"}, nil},
		{apikey.ActionUpdate, []string{"only the fields sent", "null expiresAt removes the expiry", "refuses a permissions list (400)", "cannot be updated at all (403)", "no owner", "unknown id answers 404", "asks for confirmation", "once expired, the identity provider is refused"}, []string{"can be moved but not removed"}},
		{apikey.ActionDelete, []string{"ARCANE_ADMIN_STATIC_API_KEY", "pairing key (isBootstrap)", "403", "unknown id answers 404", "cuts the identity provider off, as scim.token_revoke does"}, nil},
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

// TestParamNotes_ArcaneV321 holds the parameter notes v3.2.1 needs: grants
// expanded with what they require and merged per scope (not a failure on a
// repeat, as v2 did), the 400 of an unknown environment and how an empty
// one is taken (400 alone or first, merged into a global grant after one), the
// removable expiry, the blank name refused, the new expiresWithinDays
// filter, and the ignored list of a personal key.
func TestParamNotes_ArcaneV321(t *testing.T) {
	cases := []struct {
		id, param string
		want      []string
		not       []string
	}{
		{apikey.ActionCreate, "permissions", []string{"at least one", "fails with 400", "requires included"}, nil},
		{apikey.ActionCreate, "permissions[].permission", []string{"every permission it requires", "given twice for one scope once", "403", "misspelled", "plugin:<plugin id>:<command>"}, []string{"fails the call"}},
		{apikey.ActionCreate, "permissions[].environmentId", []string{"`environment.list`", "not empty", "never applies", "names no environment fails the call with 400", "removed when its environment is deleted", "alone or first in the list it fails with 400", "merges it into that grant", "leave the field out"}, []string{"empty string included"}},
		{apikey.ActionCreate, "name", []string{"left out or blank, the call is refused", "trimmed"}, []string{"500"}},
		{apikey.ActionMyCreate, "name", []string{"left out or blank, the call is refused"}, []string{"500"}},
		{apikey.ActionUpdate, "name", []string{"Omitted, the current name stays", "cannot be emptied"}, []string{"Omitted or empty"}},
		{apikey.ActionUpdate, "description", []string{"empty string or null clears it"}, nil},
		{apikey.ActionUpdate, "expiresAt", []string{"null removes it", "never expires", "disables the key at once"}, []string{"cannot be removed", "but not removed"}},
		{apikey.ActionUpdate, "permissions", []string{"replacing the stored one", "empty list or null removes them all", "400", "403"}, nil},
		{apikey.ActionList, "expiresWithinDays", []string{"already expired included", "never expire are left out", "turns the filter off"}, nil},
		{apikey.ActionList, "limit", []string{"at most 100", "-1 returns every key", "below -1 gives 20"}, nil},
		{apikey.ActionList, "sort", []string{"name, createdAt, expiresAt or lastUsedAt", "id order"}, nil},
		{apikey.ActionMyCreate, "permissions", []string{"Ignored", "`api_key.create`"}, nil},
		{apikey.ActionMyCreate, "permissions[].permission", []string{"Ignored"}, nil},
		{apikey.ActionMyCreate, "permissions[].environmentId", []string{"Ignored", "`environment.list`"}, nil},
		{apikey.ActionMyDelete, "id", []string{"answers 404"}, nil},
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

// TestUpdateInput_TakesNull: api_key.update takes null for expiresAt (no
// expiry) and description (cleared), as Arcane v3.2.1 does, and still
// refuses a null or blank name and a grant without a permission.
func TestUpdateInput_TakesNull(t *testing.T) {
	s := spec(t, apikey.ActionUpdate)
	ok := []map[string]any{
		{"id": "k", "expiresAt": nil},
		{"id": "k", "description": nil},
		{"id": "k", "permissions": nil},
		{"id": "k", "expiresAt": "2027-06-30T23:59:59Z", "permissions": []any{map[string]any{"permission": "users:list", "environmentId": "0"}}},
	}
	for _, args := range ok {
		if err := s.ValidateArgs(args); err != nil {
			t.Errorf("%v refused: %v", args, err)
		}
	}
	bad := []map[string]any{
		{"expiresAt": nil},
		{"id": "k", "name": nil},
		{"id": "k", "name": ""},
		{"id": "k", "description": strings.Repeat("d", 1001)},
		{"id": "k", "permissions": []any{map[string]any{"environmentId": "0"}}},
		{"id": "k", "permissions": []any{map[string]any{"permission": ""}}},
		{"id": "k", "permissions": []any{map[string]any{"permission": "users:list", "extra": true}}},
		{"id": "k", "unknown": 1},
	}
	for _, args := range bad {
		if err := s.ValidateArgs(args); err == nil {
			t.Errorf("%v accepted", args)
		}
	}
}

// updateOperation returns Arcane's update-api-key operation, parsed from the
// vendored spec.
func updateOperation(t *testing.T) *openapi.Operation {
	t.Helper()
	doc, err := openapi.Default(api.OpenAPI)
	if err != nil {
		t.Fatal(err)
	}
	op, ok := doc.Operation("update-api-key")
	if !ok {
		t.Fatal("update-api-key not in the vendored spec")
	}
	return op
}

// withoutProse returns the schema node with descriptions and examples
// removed at every depth, as the structural facets are compared. The keys
// of a properties or $defs object are names (api_key.update has a property
// called description), never prose.
func withoutProse(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			switch k {
			case "description", "examples":
				continue
			case "properties", "$defs":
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

// TestUpdateInputSchema_MatchesOperation: the hand schema is the one
// openapi.Parse derives from update-api-key, prose aside, with only
// expiresAt and description widened to take null. A later Arcane release
// that changes the body fails here, so the hand schema is brought along.
func TestUpdateInputSchema_MatchesOperation(t *testing.T) {
	op := updateOperation(t)
	want, ok := withoutProse(op.InputSchema()).(map[string]any)
	if !ok {
		t.Fatal("the operation's input schema is not an object")
	}
	got, ok := withoutProse(spec(t, apikey.ActionUpdate).InputSchema).(map[string]any)
	if !ok {
		t.Fatal("the hand input schema is not an object")
	}
	wantProps, _ := want["properties"].(map[string]any)
	gotProps, _ := got["properties"].(map[string]any)
	if w, g := slices.Sorted(maps.Keys(wantProps)), slices.Sorted(maps.Keys(gotProps)); !slices.Equal(w, g) {
		t.Fatalf("properties = %v, the operation has %v", g, w)
	}
	for _, name := range []string{"expiresAt", "description"} {
		p, _ := gotProps[name].(map[string]any)
		if !reflect.DeepEqual(p["type"], []any{"string", "null"}) {
			t.Errorf("%s type = %v, want string or null", name, p["type"])
		}
		wp, _ := wantProps[name].(map[string]any)
		wp["type"] = p["type"]
	}
	if !reflect.DeepEqual(roundTrip(t, got), roundTrip(t, want)) {
		t.Errorf("hand schema departs from the operation's beyond the two nullable types:\n got %v\nwant %v", roundTrip(t, got), roundTrip(t, want))
	}
}

// roundTrip passes v through JSON, so numbers and slices compare as the
// validator sees them.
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

// TestUpdate_SendsNull: the generic executor sends a null expiresAt and
// description in the PATCH body (what removes the expiry in Arcane), and
// leaves out what the call does not give, so the other fields are kept.
func TestUpdate_SendsNull(t *testing.T) {
	s := spec(t, apikey.ActionUpdate)
	s.Operation = updateOperation(t)
	req, err := toolutil.BuildRequest(&toolutil.Deps{}, s, map[string]any{"id": "k1", "expiresAt": nil, "description": nil})
	if err != nil {
		t.Fatal(err)
	}
	if req.Method != http.MethodPatch || req.Path != "/apikeys/k1" {
		t.Errorf("request = %s %s, want PATCH /apikeys/k1", req.Method, req.Path)
	}
	var body map[string]any
	if err = json.Unmarshal(req.Body, &body); err != nil {
		t.Fatalf("body %q: %v", req.Body, err)
	}
	want := map[string]any{"expiresAt": nil, "description": nil}
	if !reflect.DeepEqual(body, want) {
		t.Errorf("body = %v, want %v", body, want)
	}
}

// TestServedText_D47 holds every text the overlay serves (usage, aliases,
// confirm notes, parameter notes, next steps) to printable ASCII without a
// semicolon.
func TestServedText_D47(t *testing.T) {
	for _, s := range apikey.Specs() {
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
