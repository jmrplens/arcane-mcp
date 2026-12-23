// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package passkey_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/passkey"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// catalog is built once: every test reads it, none changes it.
var catalog = sync.OnceValues(func() (*actioncatalog.Catalog, error) {
	return tools.BuildCatalog(actioncatalog.Options{})
})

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
	return spec
}

// seen is what the fake Arcane got for the passkey route.
type seen struct {
	method, path, query  string
	auth, apiKey, stepUp string
	body                 map[string]any
}

// arcaneAt serves Arcane's login (for the session routes) and one passkey
// route, records what that route got into got and answers it with answer.
func arcaneAt(t *testing.T, method, path, answer string, got *seen) *arcane.Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/auth/login" {
			_, _ = io.WriteString(w, `{"success":true,"data":{"status":"authenticated","token":"session-token","refreshToken":"refresh-token"}}`)
			return
		}
		if r.Method != method || r.URL.Path != path {
			t.Errorf("request = %s %s, want %s %s", r.Method, r.URL.Path, method, path)
		}
		*got = seen{
			method: r.Method, path: r.URL.Path, query: r.URL.RawQuery,
			auth: r.Header.Get("Authorization"), apiKey: r.Header.Get("X-API-Key"), stepUp: r.Header.Get("X-Step-Up-Token"),
		}
		if raw, _ := io.ReadAll(r.Body); len(raw) > 0 {
			if err := json.Unmarshal(raw, &got.body); err != nil {
				t.Errorf("body %q: %v", raw, err)
			}
		}
		_, _ = io.WriteString(w, answer)
	}))
	t.Cleanup(srv.Close)
	c, err := arcane.New(arcane.Options{BaseURL: srv.URL, APIKey: "operator-key", Username: "jdoe", Password: "Harbor-Lantern-42!"})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func run(t *testing.T, id string, c *arcane.Client, args map[string]any) {
	t.Helper()
	spec := lookup(t, id)
	if err := spec.ValidateArgs(args); err != nil {
		t.Fatalf("%s ValidateArgs: %v", id, err)
	}
	if _, err := spec.Run(context.Background(), &toolutil.Deps{Client: c, EnvironmentID: "0"}, args); err != nil {
		t.Fatalf("%s Run: %v", id, err)
	}
}

// TestDestructiveClassification: delete, mfa_disable and
// recovery_codes_regenerate delete or replace state and always ask for
// confirmation, each with a note on what goes. mfa_enable deletes nothing
// that exists (no recovery code survives MFA off) and stays a plain write.
func TestDestructiveClassification(t *testing.T) {
	destructive := map[string]bool{passkey.ActionDelete: true, passkey.ActionMfaDisable: true, passkey.ActionRecoveryCodesRegenerate: true}
	for _, spec := range passkey.Specs() {
		if spec.Destructive != destructive[spec.ID] {
			t.Errorf("%s destructive = %v, want %v", spec.ID, spec.Destructive, destructive[spec.ID])
		}
		if len(spec.DestructiveWhen) > 0 {
			t.Errorf("%s DestructiveWhen = %v, want none", spec.ID, spec.DestructiveWhen)
		}
		if spec.Destructive != (spec.ConfirmNote != nil && spec.ConfirmNote.Text != "") {
			t.Errorf("%s destructive = %v with ConfirmNote %v", spec.ID, spec.Destructive, spec.ConfirmNote)
		}
	}
}

// TestConfirmNotes: each destructive action names what goes beyond its
// arguments.
func TestConfirmNotes(t *testing.T) {
	for _, c := range []struct {
		id   string
		args map[string]any
		want []string
	}{
		{passkey.ActionDelete, map[string]any{"id": "p1", "stepUpToken": "s"}, []string{"can no longer sign in, step up or answer MFA", "only a new registration brings it back"}},
		{passkey.ActionMfaDisable, map[string]any{"stepUpToken": "s"}, []string{"deletes every recovery code", "signs it out of all its other sessions", "this server's own session stays"}},
		{passkey.ActionRecoveryCodesRegenerate, map[string]any{"stepUpToken": "s"}, []string{"Every recovery code issued before stops working", "shown only in this answer"}},
	} {
		note := lookup(t, c.id).ConfirmNoteFor(c.args)
		for _, w := range c.want {
			if !strings.Contains(note, w) {
				t.Errorf("%s ConfirmNote = %q, want %q", c.id, note, w)
			}
		}
	}
}

// TestUsage_V321Facts pins the sentences checked against Arcane v3.2.1's
// passkey handler and service, each a fact the v2.17.3 notes lacked or
// got wrong.
func TestUsage_V321Facts(t *testing.T) {
	for _, c := range []struct{ id, want string }{
		// requireInteractiveSession (handler.go:508-518).
		{passkey.ActionCapabilities, "an API key alone is refused"},
		{passkey.ActionCapabilities, "canDeleteLastPasskey (exactly one passkey, MFA off and a password or OIDC login left)"},
		// ListPasskeys filters by rpId (service.go:793-806), PasskeySummary.
		{passkey.ActionList, "only those of the WebAuthn domain (rpId) of Arcane's current APP_URL"},
		{passkey.ActionList, "aaguid (the authenticator model), authenticatorAttachment"},
		{passkey.ActionList, "cloneWarning (true once an assertion was refused because its signature counter went backwards"},
		// authorizeManagement without first enrolment (service.go:1211-1223).
		{passkey.ActionRename, "Always needs stepUpToken"},
		{passkey.ActionRename, "401 'fresh step-up authentication is required'"},
		// DeletePasskey checks the last-passkey rules first (service.go:862-894).
		{passkey.ActionDelete, "with one passkey left an unknown id gets the same 409, otherwise 404"},
		{passkey.ActionDelete, "neither a local password nor a linked OIDC login with OIDC enabled"},
		// webauthn.Config and BeginRegistration (service.go:184-199, :453-486).
		{passkey.ActionRegistrationBegin, "a discoverable credential with user verification, excludes the caller's existing passkeys"},
		// consumeCeremony before verification (service.go:1094-1117).
		{passkey.ActionRegistrationFinish, "single use even when the credential is refused"},
		{passkey.ActionRegistrationFinish, "A credential already registered, by any user, is refused with 409"},
		{passkey.ActionStepUpFinish, "A refused assertion spends the attempt"},
		{passkey.ActionMfaFinish, "A refused assertion spends those options"},
		{passkey.ActionLoginFinish, "The ceremony is spent even when the assertion is refused"},
		// CompleteLogin (auth/service.go:304-315).
		{passkey.ActionLoginFinish, "A passkey login counts as both factors"},
		// Arcane v3.3.0 (#5280) refuses a disabled account in the passkey
		// service, passkeyHTTPError answering 403.
		{passkey.ActionLoginFinish, "a disabled account fails with 403 'user account is disabled' (500 'authentication failed' before Arcane v3.3.0)"},
		// PasswordStepUp (handler.go:419-439), rate limit new in v3.2.1
		// (bootstrap/manager_bootstrap.go:176-189).
		{passkey.ActionStepUpPassword, "A wrong password answers 401 'password is incorrect'"},
		{passkey.ActionStepUpPassword, "Arcane allows 5 calls per minute per client IP (429 'rate limit exceeded')"},
		{passkey.ActionStepUpPassword, "sends a call refused for a wrong password once, without renewing its session"},
		{passkey.ActionStepUpBegin, "409 'no passkeys are registered'"},
		// EnableMFA, DisableMFA, RegenerateRecoveryCodes (service.go:915-1018).
		{passkey.ActionMfaEnable, "a passkey login already counts as both factors. Sessions already open stay open"},
		{passkey.ActionMfaEnable, "409 'passkey MFA is already enabled'"},
		{passkey.ActionMfaEnable, "`arcane admin reset-mfa`"},
		{passkey.ActionMfaDisable, "The passkeys stay registered"},
		{passkey.ActionMfaDisable, "409 'passkey MFA is not enabled'"},
		{passkey.ActionRecoveryCodesRegenerate, "Every earlier code, used or not, is deleted"},
		{passkey.ActionMfaStatus, "0 while MFA is off"},
		// FinishRecoveryCode rolls back on a wrong code (service.go:662-739).
		{passkey.ActionRecoveryCodeUse, "401 'invalid recovery code' and leaves the transaction usable"},
		{passkey.ActionLoginAvailability, "it is not rate-limited"},
		{passkey.ActionLoginBegin, "as many on each of the other public passkey login and MFA routes"},
		{passkey.ActionMobileLoginFinish, "Issues no tokens and opens no session"},
		{passkey.ActionMobileLoginExchange, "A wrong verifier answers 400"},
	} {
		if got := lookup(t, c.id).Usage; !strings.Contains(got, c.want) {
			t.Errorf("%s usage lacks %q:\n%s", c.id, c.want, got)
		}
	}
}

// TestStepUpTokenNote: every action that verifies a step-up token says it
// is needed and what Arcane answers without it.
func TestStepUpTokenNote(t *testing.T) {
	for _, id := range []string{passkey.ActionRename, passkey.ActionDelete, passkey.ActionMfaEnable, passkey.ActionMfaDisable, passkey.ActionRecoveryCodesRegenerate} {
		prop, _ := toolutil.SchemaProperties(lookup(t, id).InputSchema)["stepUpToken"].(map[string]any)
		desc, _ := prop["description"].(string)
		if !strings.Contains(desc, "Needed: without a valid one Arcane answers 401") {
			t.Errorf("%s stepUpToken note = %q", id, desc)
		}
	}
}

// TestRegenerate_SendsActionAndStepUpToken: the route needs the query
// action=regenerate (handler.go:162-165), which the catalog sends by
// itself, the token goes in X-Step-Up-Token, and the call uses the session,
// not the API key.
func TestRegenerate_SendsActionAndStepUpToken(t *testing.T) {
	var got seen
	c := arcaneAt(t, http.MethodPost, "/api/auth/me/mfa/recovery", `{"success":true,"data":{"codes":["AAAA-BBBB"]}}`, &got)
	run(t, passkey.ActionRecoveryCodesRegenerate, c, map[string]any{"stepUpToken": "step-up"})
	if got.query != "action=regenerate" || got.stepUp != "step-up" || got.auth != "Bearer session-token" || got.apiKey != "" {
		t.Fatalf("request = %+v", got)
	}
}

// TestRename_SendsNameAndStepUpToken: the id goes into the path, the name
// is the whole body and the token a header.
func TestRename_SendsNameAndStepUpToken(t *testing.T) {
	var got seen
	c := arcaneAt(t, http.MethodPatch, "/api/auth/me/passkeys/p1", `{"success":true,"data":{"id":"p1","name":"Work laptop"}}`, &got)
	run(t, passkey.ActionRename, c, map[string]any{"id": "p1", "name": "Work laptop", "stepUpToken": "step-up"})
	if !reflect.DeepEqual(got.body, map[string]any{"name": "Work laptop"}) || got.stepUp != "step-up" || got.auth != "Bearer session-token" {
		t.Fatalf("request = %+v", got)
	}
}

// TestLoginBegin_SendsNoCredential: the public login routes carry neither
// the operator's key nor its session.
func TestLoginBegin_SendsNoCredential(t *testing.T) {
	var got seen
	c := arcaneAt(t, http.MethodPost, "/api/auth/passkey/login/begin", `{"success":true,"data":{"ceremonyId":"c1","options":{}}}`, &got)
	run(t, passkey.ActionLoginBegin, c, map[string]any{})
	if got.auth != "" || got.apiKey != "" {
		t.Fatalf("request = %+v", got)
	}
}

// TestStepUpRefusals_SentOnce: Arcane answers a missing, expired or foreign
// stepUpToken with 401 'fresh step-up authentication is required'
// (passkey/handler.go:533 at v3.4.2), and a wrong step-up password with 401
// 'password is incorrect' (handler.go:430-432), both after accepting the
// session. Each such call reaches its route once: renewing the session and
// replaying would be refused the same way, and a renewal that falls back
// to a fresh login starts a new session, which voids every step-up token
// of the old one (a live run in CI lost its token that way). The
// hint says the argument was refused, not the server's credentials. A 401
// in other words (an expired session) is still renewed and replayed once,
// and so is step_up_password's 'fresh step-up authentication is required':
// it means the session row is gone (ensureActiveSession, passkey/service.go
// :1272-1285), and renewing is that action's way out.
func TestStepUpRefusals_SentOnce(t *testing.T) {
	const stepUp = "fresh step-up authentication is required"
	const expired = "Invalid or expired token"
	for _, tc := range []struct {
		id, detail, hint string
		renewed          []string
		args             map[string]any
	}{
		{passkey.ActionRename, stepUp, "refused the stepUpToken", []string{expired}, map[string]any{"id": "p1", "name": "n", "stepUpToken": "old"}},
		{passkey.ActionDelete, stepUp, "refused the stepUpToken", []string{expired}, map[string]any{"id": "p1", "stepUpToken": "old"}},
		{passkey.ActionRegistrationBegin, stepUp, "refused the stepUpToken", []string{expired}, map[string]any{"stepUpToken": "old"}},
		{passkey.ActionMfaEnable, stepUp, "refused the stepUpToken", []string{expired}, map[string]any{"stepUpToken": "old"}},
		{passkey.ActionMfaDisable, stepUp, "refused the stepUpToken", []string{expired}, map[string]any{"stepUpToken": "old"}},
		{passkey.ActionRecoveryCodesRegenerate, stepUp, "refused the stepUpToken", []string{expired}, map[string]any{"stepUpToken": "old"}},
		{passkey.ActionStepUpPassword, "password is incorrect", "refused the password passed", []string{expired, stepUp}, map[string]any{"password": "Wrong-1"}},
	} {
		t.Run(tc.id+"/"+tc.detail, func(t *testing.T) {
			hits, renewals, text := stepUpCall(t, tc.id, tc.detail, tc.args)
			if hits != 1 || renewals != 1 {
				t.Fatalf("route reached %d times, logins and refreshes %d, want 1 and 1", hits, renewals)
			}
			if !strings.Contains(text, tc.hint) || !strings.Contains(text, "without renewing its session") || strings.Contains(text, "Check ARCANE_API_KEY") {
				t.Errorf("hint of the refused argument = %q", text)
			}
		})
		for _, detail := range tc.renewed {
			t.Run(tc.id+"/"+detail, func(t *testing.T) {
				hits, renewals, text := stepUpCall(t, tc.id, detail, tc.args)
				if hits != 2 || renewals != 2 {
					t.Fatalf("route reached %d times, logins and refreshes %d, want 2 and 2", hits, renewals)
				}
				if !strings.Contains(text, "Check ARCANE_API_KEY") {
					t.Errorf("a renewed 401 lost the credential hint: %q", text)
				}
			})
		}
	}
}

// stepUpCall dispatches id against a fake Arcane that answers every call
// with 401 detail and every login or refresh with a session, and returns how
// often the route and the renewals were reached and the result's text.
func stepUpCall(t *testing.T, id, detail string, args map[string]any) (hits, renewals int, text string) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/auth/login", "/api/auth/refresh":
			renewals++
			_, _ = io.WriteString(w, `{"success":true,"data":{"status":"authenticated","token":"tok","refreshToken":"ref"}}`)
		default:
			hits++
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"title":"Unauthorized","status":401,"detail":"`+detail+`"}`)
		}
	}))
	defer srv.Close()
	c, err := arcane.New(arcane.Options{BaseURL: srv.URL, Username: "u", Password: "p"})
	if err != nil {
		t.Fatal(err)
	}
	res := toolutil.Dispatch(context.Background(), &toolutil.Deps{Client: c, EnvironmentID: "0"}, toolutil.Policy{},
		toolutil.Call{Spec: lookup(t, id), Args: args, Confirm: true})
	if !res.IsError {
		t.Fatalf("result is not an error: %+v", res)
	}
	var b strings.Builder
	for _, content := range res.Content {
		if tc, ok := content.(*mcp.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	return hits, renewals, b.String()
}
