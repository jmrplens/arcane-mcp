// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package federatedcredential_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/api"
	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/openapi"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/outputfit"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/federatedcredential"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// spec returns the federated_credential action id from the domain's own
// declarations.
func spec(t *testing.T, id string) *toolutil.ActionSpec {
	t.Helper()
	for _, s := range federatedcredential.Specs() {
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

// TestDestructive_FederatedCredentialActions: delete needs confirmation on
// every call (the rule goes with its service user, so the tokens issued
// stop working), update only when it sets enabled false (Arcane v3.2.1
// Update revokes every live session of the rule, service.go:264 and
// :273-280, which nothing restores), and the others never: create adds a
// rule, the reads change nothing, the exchange issues a token, and the
// other update fields set values a later call can set back.
func TestDestructive_FederatedCredentialActions(t *testing.T) {
	id := map[string]any{"id": "f"}
	cases := []struct {
		id   string
		args map[string]any
		want bool
	}{
		{federatedcredential.ActionDelete, id, true},
		{federatedcredential.ActionUpdate, map[string]any{"id": "f", "enabled": false}, true},
		{federatedcredential.ActionUpdate, map[string]any{"id": "f", "enabled": true}, false},
		{federatedcredential.ActionUpdate, map[string]any{"id": "f"}, false},
		{federatedcredential.ActionUpdate, map[string]any{"id": "f", "roleId": "r", "environmentId": nil, "expiresAt": nil}, false},
		{federatedcredential.ActionUpdate, map[string]any{"id": "f", "audiences": []any{"a"}, "subjectMatch": "s"}, false},
		{federatedcredential.ActionCreate, map[string]any{"name": "n", "enabled": false}, false},
		{federatedcredential.ActionGet, id, false},
		{federatedcredential.ActionList, map[string]any{}, false},
		{federatedcredential.ActionTokenExchange, map[string]any{"subjectToken": "jwt"}, false},
	}
	for _, c := range cases {
		if got := spec(t, c.id).DestructiveFor(c.args); got != c.want {
			t.Errorf("%s %v destructive = %v, want %v", c.id, c.args, got, c.want)
		}
	}
	if spec(t, federatedcredential.ActionDelete).ConditionallyDestructive() {
		t.Error("delete should be destructive on every call")
	}
	up := spec(t, federatedcredential.ActionUpdate)
	if !up.ConditionallyDestructive() || up.DestructiveWhenText() != "enabled is false" {
		t.Errorf("update destructive when %q, want only when enabled is false", up.DestructiveWhenText())
	}
	if ex := spec(t, federatedcredential.ActionTokenExchange); !ex.Mutating || ex.Destructive {
		t.Errorf("token_exchange mutating = %v, destructive = %v", ex.Mutating, ex.Destructive)
	}
}

// TestConfirmNotes: each destructive call says what stops working, and no
// other action or call carries a note.
func TestConfirmNotes(t *testing.T) {
	cases := []struct {
		id   string
		args map[string]any
		want []string
	}{
		{federatedcredential.ActionDelete, map[string]any{"id": "f"}, []string{"service user", "stops working at once", "another enabled rule"}},
		{federatedcredential.ActionUpdate, map[string]any{"id": "f", "enabled": false}, []string{"revokes every session", "stop working at once", "does not restore them"}},
	}
	for _, c := range cases {
		note := spec(t, c.id).ConfirmNoteFor(c.args)
		for _, w := range c.want {
			if !strings.Contains(note, w) {
				t.Errorf("%s note lacks %q: %q", c.id, w, note)
			}
		}
	}
	if note := spec(t, federatedcredential.ActionUpdate).ConfirmNoteFor(map[string]any{"id": "f", "enabled": true}); note != "" {
		t.Errorf("update with enabled true shows a confirm note: %q", note)
	}
	for _, id := range []string{federatedcredential.ActionCreate, federatedcredential.ActionGet, federatedcredential.ActionList, federatedcredential.ActionTokenExchange} {
		if s := spec(t, id); s.ConfirmNote != nil {
			t.Errorf("%s has a confirm note: %q", id, s.ConfirmNote.Text)
		}
	}
}

// TestUsage_ArcaneV321 holds the usage notes to what Arcane v3.2.1 does
// (backend/internal/federated/handler.go, service.go, helpers.go and
// module.go, seen live on manager b) and away from what the earlier text
// said: a global admin requirement (the routes need federated:* and
// validateRoleGrant refuses a role above the caller with 403), tokens
// whose iss ends with a slash never matching (fixed in v3.1.0, #4811).
func TestUsage_ArcaneV321(t *testing.T) {
	cases := []struct {
		id   string
		want []string
		not  []string
	}{
		{federatedcredential.ActionCreate, []string{"federated:create", "403 permission denied", "enabled defaults to false", "an environmentId that names no environment", "name, issuerUrl, audiences, subjectMatch and roleId are needed", "unreachable one is accepted"}, []string{"Global admin", "never match", "fails with 500"}},
		{federatedcredential.ActionUpdate, []string{"Partial update", "an environmentId that names no environment or a glob that is only * answers 400", "a field left out keeps its value", "null clears description, removes expiresAt", "federated:update", "403 permission denied", "asks for confirmation", "404"}, []string{"Global admin", "cannot remove an expiry"}},
		{federatedcredential.ActionList, []string{"environmentName", "identityUserId", "expiresAt", "role_viewer"}, nil},
		{federatedcredential.ActionGet, []string{"environmentName", "not listed by user.list", "404"}, nil},
		{federatedcredential.ActionDelete, []string{"federated:delete", "stop working", "404"}, []string{"Global admin"}},
		{federatedcredential.ActionTokenExchange, []string{"oldest rule", "a trailing slash aside", "only once", "10 calls per minute", "federated.exchange"}, nil},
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

// TestParamNotes_ArcaneV321 holds the parameter notes v3.2.1 needs: the
// trailing slash dropped from a token's iss, issuerUrl sortable (the
// pagination falls back to the json name), enabled false by default, null
// taken on update, the 400 of an unknown environment and the 422 of a blank
// name (both seen live).
func TestParamNotes_ArcaneV321(t *testing.T) {
	cases := []struct {
		id, param string
		want      []string
		not       []string
	}{
		{federatedcredential.ActionCreate, "issuerUrl", []string{"either spelling matches", "first exchange", "issuer_not_allowed", "token_verification_failed"}, []string{"never match"}},
		{federatedcredential.ActionCreate, "enabled", []string{"Left out, false"}, nil},
		{federatedcredential.ActionCreate, "name", []string{"422", "Left out, the call answers 400"}, nil},
		{federatedcredential.ActionCreate, "roleId", []string{"403 permission denied", "409"}, nil},
		{federatedcredential.ActionCreate, "environmentId", []string{"answers 400 invalid federated credential", "deletes this rule"}, []string{"fails with 500"}},
		{federatedcredential.ActionUpdate, "expiresAt", []string{"null removes it"}, []string{"cannot remove", "null keeps"}},
		{federatedcredential.ActionUpdate, "description", []string{"null clears it"}, nil},
		{federatedcredential.ActionUpdate, "environmentId", []string{"empty string or null removes the scope", "names no environment answers 400"}, []string{"fails with 500"}},
		{federatedcredential.ActionUpdate, "audiences", []string{"null or an empty list answers 400"}, nil},
		{federatedcredential.ActionUpdate, "enabled", []string{"revokes every session", "asks for confirmation"}, nil},
		{federatedcredential.ActionList, "sort", []string{"issuerUrl", "IssuerURL answers 500"}, []string{"issuerUrl included"}},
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

// TestUpdateInput_TakesNull: federated_credential.update takes null for
// description, environmentId and expiresAt, as Arcane v3.2.1 does, and
// still refuses a null or blank name and an unknown field.
func TestUpdateInput_TakesNull(t *testing.T) {
	s := spec(t, federatedcredential.ActionUpdate)
	ok := []map[string]any{
		{"id": "f", "expiresAt": nil},
		{"id": "f", "description": nil},
		{"id": "f", "environmentId": nil},
		{"id": "f", "audiences": nil},
		{"id": "f", "expiresAt": "2027-06-30T23:59:59Z", "environmentId": "0", "tokenTtlSeconds": 600},
	}
	for _, args := range ok {
		if err := s.ValidateArgs(args); err != nil {
			t.Errorf("%v refused: %v", args, err)
		}
	}
	bad := []map[string]any{
		{"expiresAt": nil},
		{"id": "f", "name": nil},
		{"id": "f", "name": ""},
		{"id": "f", "enabled": nil},
		{"id": "f", "matchType": "regex"},
		{"id": "f", "tokenTtlSeconds": 30},
		{"id": "f", "description": strings.Repeat("d", 1001)},
		{"id": "f", "unknown": 1},
	}
	for _, args := range bad {
		if err := s.ValidateArgs(args); err == nil {
			t.Errorf("%v accepted", args)
		}
	}
}

// updateOperation returns Arcane's update-federated-credential operation,
// parsed from the vendored spec.
func updateOperation(t *testing.T) *openapi.Operation {
	t.Helper()
	doc, err := openapi.Default(api.OpenAPI)
	if err != nil {
		t.Fatal(err)
	}
	op, ok := doc.Operation("update-federated-credential")
	if !ok {
		t.Fatal("update-federated-credential not in the vendored spec")
	}
	return op
}

// withoutProse returns the schema node with descriptions and examples
// removed at every depth. The keys of a properties object are names (the
// body has a property called description), never prose.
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

// TestUpdateInputSchema_MatchesOperation: the hand schema is the one
// openapi.Parse derives from update-federated-credential, prose aside,
// with only description, environmentId and expiresAt widened to take
// null. A later Arcane release that changes the body fails here, so the
// hand schema is brought along.
func TestUpdateInputSchema_MatchesOperation(t *testing.T) {
	want, ok := withoutProse(updateOperation(t).InputSchema()).(map[string]any)
	if !ok {
		t.Fatal("the operation's input schema is not an object")
	}
	got, ok := withoutProse(spec(t, federatedcredential.ActionUpdate).InputSchema).(map[string]any)
	if !ok {
		t.Fatal("the hand input schema is not an object")
	}
	wantProps, _ := want["properties"].(map[string]any)
	gotProps, _ := got["properties"].(map[string]any)
	if w, g := slices.Sorted(maps.Keys(wantProps)), slices.Sorted(maps.Keys(gotProps)); !slices.Equal(w, g) {
		t.Fatalf("properties = %v, the operation has %v", g, w)
	}
	for _, name := range []string{"description", "environmentId", "expiresAt"} {
		p, _ := gotProps[name].(map[string]any)
		if !reflect.DeepEqual(p["type"], []any{"string", "null"}) {
			t.Errorf("%s type = %v, want string or null", name, p["type"])
		}
		wp, _ := wantProps[name].(map[string]any)
		wp["type"] = p["type"]
	}
	if !reflect.DeepEqual(roundTrip(t, got), roundTrip(t, want)) {
		t.Errorf("hand schema departs from the operation's beyond the three nullable types:\n got %v\nwant %v", roundTrip(t, got), roundTrip(t, want))
	}
}

// TestUpdate_SendsNull: the generic executor sends a null expiresAt,
// description and environmentId in the PATCH body (what removes them in
// Arcane), and leaves out what the call does not give, so the other fields
// are kept.
func TestUpdate_SendsNull(t *testing.T) {
	s := spec(t, federatedcredential.ActionUpdate)
	s.Operation = updateOperation(t)
	req, err := toolutil.BuildRequest(&toolutil.Deps{}, s, map[string]any{"id": "f1", "expiresAt": nil, "description": nil, "environmentId": nil, "enabled": false})
	if err != nil {
		t.Fatal(err)
	}
	if req.Method != http.MethodPatch || req.Path != "/federated/credentials/f1" {
		t.Errorf("request = %s %s, want PATCH /federated/credentials/f1", req.Method, req.Path)
	}
	var body map[string]any
	if err = json.Unmarshal(req.Body, &body); err != nil {
		t.Fatalf("body %q: %v", req.Body, err)
	}
	want := map[string]any{"expiresAt": nil, "description": nil, "environmentId": nil, "enabled": false}
	if !reflect.DeepEqual(body, want) {
		t.Errorf("body = %v, want %v", body, want)
	}
}

// TestServedText_D47 holds every text the overlay serves (title,
// description, usage, aliases, confirm notes, parameter notes, next steps)
// to printable ASCII without a semicolon.
func TestServedText_D47(t *testing.T) {
	for _, s := range federatedcredential.Specs() {
		texts := append([]string{s.Title, s.Description, s.Usage, s.NoNextSteps}, s.Aliases...)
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

func TestTokenExchange_PostsAnonymousForm(t *testing.T) {
	var spec *toolutil.ActionSpec
	for _, s := range federatedcredential.Specs() {
		if s.ID == federatedcredential.ActionTokenExchange {
			spec = &s
		}
	}
	if spec == nil || spec.Handler == nil {
		t.Fatal("token_exchange has no handler")
	}
	tests := []struct {
		name string
		args map[string]any
		want url.Values
	}{
		{"defaults", map[string]any{"subjectToken": "jwt"}, url.Values{
			"grant_type":         {"urn:ietf:params:oauth:grant-type:token-exchange"},
			"subject_token":      {"jwt"},
			"subject_token_type": {"urn:ietf:params:oauth:token-type:jwt"},
		}},
		{"everything", map[string]any{"subjectToken": "jwt", "subjectTokenType": "t", "grantType": "g", "audience": "a", "scope": "s", "requestedTokenType": "r"}, url.Values{
			"grant_type": {"g"}, "subject_token": {"jwt"}, "subject_token_type": {"t"},
			"audience": {"a"}, "scope": {"s"}, "requested_token_type": {"r"},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				form, _ := url.ParseQuery(string(body))
				if r.Method != http.MethodPost || r.URL.Path != "/api/auth/federated/token" ||
					r.Header.Get("Content-Type") != "application/x-www-form-urlencoded" || r.Header.Get("X-API-Key") != "" {
					t.Errorf("request = %s %s %v", r.Method, r.URL.Path, r.Header)
				}
				if form.Encode() != tt.want.Encode() {
					t.Errorf("form = %v, want %v", form, tt.want)
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"access_token":"arcane-token","token_type":"Bearer"}`)
			}))
			defer srv.Close()
			c, _ := arcane.New(arcane.Options{BaseURL: srv.URL, APIKey: "k"})
			res, err := spec.Run(context.Background(), &toolutil.Deps{Client: c}, tt.args)
			if err != nil || res.Data["access_token"] != "arcane-token" {
				t.Fatalf("res = %v, err = %v", res, err)
			}
			outputfit.Check(t, federatedcredential.ActionTokenExchange, res.Data)
		})
	}
	if _, err := spec.Run(context.Background(), &toolutil.Deps{}, map[string]any{"subjectToken": 5}); err == nil {
		t.Fatal("bad args accepted")
	}
}

// TestSubjectTokenExample: the subjectToken example is a JWT with the issuer
// and the audience of the trust rule federated_credential.create shows, whose
// subject the rule matches, and a signature of zero bytes that no key makes.
func TestSubjectTokenExample(t *testing.T) {
	token, _ := spec(t, federatedcredential.ActionTokenExchange).Example["subjectToken"].(string)
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatalf("subjectToken example %q is not a compact JWT", token)
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		t.Fatal(err)
	}
	var claims struct{ Iss, Aud, Sub string }
	if err = json.Unmarshal(payload, &claims); err != nil {
		t.Fatal(err)
	}
	rule := spec(t, federatedcredential.ActionCreate).Example
	if claims.Iss != rule["issuerUrl"] || !reflect.DeepEqual([]any{claims.Aud}, rule["audiences"]) {
		t.Errorf("claims %+v do not fit the rule %v", claims, rule)
	}
	glob, _ := rule["subjectMatch"].(string)
	if prefix, ok := strings.CutSuffix(glob, "*"); !ok || !strings.HasPrefix(claims.Sub, prefix) {
		t.Errorf("sub %q does not match %q", claims.Sub, glob)
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || !bytes.Equal(signature, make([]byte, 256)) {
		t.Errorf("signature = %x (%v), want 256 zero bytes, the size of RS256 with a 2048-bit key", signature, err)
	}
}
