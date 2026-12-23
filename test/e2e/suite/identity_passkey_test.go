// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"crypto/rand"
	"crypto/sha256"
	"strconv"
	"testing"
)

// TestIdentity_Passkeys enrolls a software WebAuthn authenticator for a user
// of its own and drives every passkey ceremony with it: registration,
// step-up (passkey and password), rename, passkey MFA with recovery codes,
// discoverable login, the mobile login exchange, and removal.
func TestIdentity_Passkeys(t *testing.T) {
	EachSurface(t, func(t *T) {
		pub := identityAdmin(t)
		if av := pub.Must("passkey.login_availability", nil); av["available"] == nil {
			t.Fatalf("passkey.login_availability = %v", av)
		}
		u := pkNewUser(t, "happy")
		p := &identityPasskey{pub: pub, as: identitySession(t, u), u: u, auth: identityNewAuthenticator(t)}
		p.fresh(t)
		pkID := p.register(t)
		stepUp := p.stepUp(t, pkID)
		p.mfa(t, stepUp)
		p.discoverableLogin(t)
		p.mobileLogin(t)
		p.teardown(t, pkID, stepUp)
	})
}

// identityPasskey is the state TestIdentity_Passkeys's ceremonies share: the
// public and the user's sessions, the user, and its software authenticator.
type identityPasskey struct {
	pub, as *T
	u       identityUser
	auth    *identityAuthenticator
}

// fresh checks a new user's passkey state and the password step-up.
func (p *identityPasskey) fresh(t *T) {
	as := p.as
	caps := as.Must("passkey.capabilities", nil)
	if Str(caps, "passkeyCount") != "0" || Str(caps, "canEnrollWithActiveSession") != "true" || Str(caps, "hasLocalPassword") != "true" {
		t.Fatalf("passkey.capabilities = %v", caps)
	}
	if n := len(Items(as.Must("passkey.list", nil))); n != 0 {
		t.Fatalf("passkey.list shows %d passkeys for a new user", n)
	}
	if st := as.Must("passkey.mfa_status", nil); Str(st, "enabled") != "false" {
		t.Fatalf("passkey.mfa_status = %v", st)
	}

	// Password step-up.
	as.MustFail("passkey.step_up_password", map[string]any{"password": "wrong-" + p.u.Password}, false)
	pw := as.Must("passkey.step_up_password", map[string]any{"password": p.u.Password})
	if Str(pw, "token") == "" {
		t.Fatalf("passkey.step_up_password = %v", pw)
	}
}

// register enrolls the authenticator (the first passkey needs no step-up)
// and returns the passkey's ID.
func (p *identityPasskey) register(t *T) string {
	as := p.as
	begin := as.Must("passkey.registration_begin", map[string]any{})
	if Str(begin, "ceremonyId") == "" {
		t.Fatalf("passkey.registration_begin = %v", begin)
	}
	pk := as.Must("passkey.registration_finish", map[string]any{
		"ceremonyId": Str(begin, "ceremonyId"), "credential": p.auth.Register(t, begin), "name": "e2e key",
	})
	pkID := Str(pk, "id")
	if pkID == "" || Str(pk, "name") != "e2e key" || Str(pk, "rpId") != "localhost" {
		t.Fatalf("passkey.registration_finish = %v", pk)
	}
	if FindItem(Items(as.Must("passkey.list", nil)), "id", pkID) == nil {
		t.Fatal("passkey.list does not show the new passkey")
	}
	return pkID
}

// stepUp performs a passkey step-up, uses it to rename the passkey, and
// returns the step-up token.
func (p *identityPasskey) stepUp(t *T, pkID string) string {
	as := p.as
	sb := as.Must("passkey.step_up_begin", nil)
	grant := as.Must("passkey.step_up_finish", map[string]any{"transactionId": Str(sb, "transactionId"), "credential": p.auth.Assert(t, sb["options"])})
	stepUp := Str(grant, "token")
	if stepUp == "" {
		t.Fatalf("passkey.step_up_finish = %v (begin %v)", grant, sb)
	}

	as.MustFail("passkey.rename", map[string]any{"id": pkID, "name": "no step-up"}, false)
	if r := as.Must("passkey.rename", map[string]any{"id": pkID, "name": "renamed key", "stepUpToken": stepUp}); Str(r, "name") != "renamed key" {
		t.Fatalf("passkey.rename = %v", r)
	}
	return stepUp
}

// mfa enables passkey MFA, regenerates the recovery codes, and signs in
// with the passkey as second factor and with a recovery code (once).
func (p *identityPasskey) mfa(t *T, stepUp string) {
	as, pub, u := p.as, p.pub, p.u
	en := as.Must("passkey.mfa_enable", map[string]any{"stepUpToken": stepUp})
	first := identityCodes(t, en)
	if st := as.Must("passkey.mfa_status", nil); Str(st, "enabled") != "true" || Str(st, "recoveryCodesRemaining") != strconv.Itoa(len(first)) {
		t.Fatalf("passkey.mfa_status after enable = %v (%d codes)", st, len(first))
	}
	regen := identityCodes(t, as.MustConfirm("passkey.recovery_codes_regenerate", map[string]any{"stepUpToken": stepUp}))
	if regen[0] == first[0] {
		t.Fatal("passkey.recovery_codes_regenerate returned the old codes")
	}

	// A password login now stops at the second factor...
	login := pub.Must("auth.login", map[string]any{"username": u.Username, "password": u.Password})
	if Str(login, "status") == "authenticated" || Str(login, "token") != "" || Str(login, "mfa.transactionId") == "" {
		t.Fatalf("auth.login with MFA = %v", login)
	}
	tx := Str(login, "mfa.transactionId")
	ch := pub.Must("passkey.mfa_begin", map[string]any{"transactionId": tx})
	done := pub.Must("passkey.mfa_finish", map[string]any{"transactionId": tx, "credential": p.auth.Assert(t, ch["options"])})
	if Str(done, "status") != "authenticated" || Str(done, "token") == "" || Str(done, "user.id") != u.ID {
		t.Fatalf("passkey.mfa_finish = %v", done)
	}
	// ...or a recovery code, once.
	tx2 := Str(pub.Must("auth.login", map[string]any{"username": u.Username, "password": u.Password}), "mfa.transactionId")
	rc := pub.Must("passkey.recovery_code_use", map[string]any{"transactionId": tx2, "code": regen[0]})
	if Str(rc, "status") != "authenticated" || Str(rc, "user.id") != u.ID {
		t.Fatalf("passkey.recovery_code_use = %v", rc)
	}
	tx3 := Str(pub.Must("auth.login", map[string]any{"username": u.Username, "password": u.Password}), "mfa.transactionId")
	pub.MustFail("passkey.recovery_code_use", map[string]any{"transactionId": tx3, "code": regen[0]}, false)
	pub.MustFail("passkey.recovery_code_use", map[string]any{"transactionId": tx3, "code": first[1]}, false)
}

// discoverableLogin signs in without a username.
func (p *identityPasskey) discoverableLogin(t *T) {
	pub := p.pub
	lb := pub.Must("passkey.login_begin", nil)
	lf := pub.Must("passkey.login_finish", map[string]any{"ceremonyId": Str(lb, "ceremonyId"), "credential": p.auth.Assert(t, lb["options"])})
	if Str(lf, "status") != "authenticated" || Str(lf, "user.id") != p.u.ID {
		t.Fatalf("passkey.login_finish = %v", lf)
	}
	if av := pub.Must("passkey.login_availability", nil); Str(av, "available") != "true" {
		t.Fatalf("passkey.login_availability with a registered passkey = %v", av)
	}
}

// mobileLogin: the browser proves the passkey, the app redeems the one-time
// transaction with its PKCE verifier.
func (p *identityPasskey) mobileLogin(t *T) {
	pub := p.pub
	raw := make([]byte, 32)
	_, _ = rand.Read(raw)
	verifier := b64u.EncodeToString(raw)
	sum := sha256.Sum256([]byte(verifier))
	mb := pub.Must("passkey.login_begin", nil)
	mf := pub.Must("passkey.mobile_login_finish", map[string]any{
		"ceremonyId":    Str(mb, "ceremonyId"),
		"codeChallenge": b64u.EncodeToString(sum[:]), "credential": p.auth.Assert(t, mb["options"]),
	})
	if Str(mf, "transactionId") == "" {
		t.Fatalf("passkey.mobile_login_finish = %v", mf)
	}
	bad := make([]byte, 32)
	pub.MustFail("passkey.mobile_login_exchange", map[string]any{"transactionId": Str(mf, "transactionId"), "codeVerifier": b64u.EncodeToString(bad)}, false)
	mx := pub.Must("passkey.mobile_login_exchange", map[string]any{"transactionId": Str(mf, "transactionId"), "codeVerifier": verifier})
	if Str(mx, "status") != "authenticated" || Str(mx, "token") == "" || Str(mx, "user.id") != p.u.ID {
		t.Fatalf("passkey.mobile_login_exchange = %v", mx)
	}
}

// teardown turns MFA off and removes the passkey; password logins work
// again.
func (p *identityPasskey) teardown(t *T, pkID, stepUp string) {
	as, pub, u := p.as, p.pub, p.u
	as.MustConfirm("passkey.mfa_disable", map[string]any{"stepUpToken": stepUp})
	if st := as.Must("passkey.mfa_status", nil); Str(st, "enabled") != "false" {
		t.Fatalf("passkey.mfa_status after disable = %v", st)
	}
	as.MustConfirm("passkey.delete", map[string]any{"id": pkID, "stepUpToken": stepUp})
	if n := len(Items(as.Must("passkey.list", nil))); n != 0 {
		t.Fatalf("passkey.list after delete shows %d", n)
	}
	if l := pub.Must("auth.login", map[string]any{"username": u.Username, "password": u.Password}); Str(l, "status") != "authenticated" {
		t.Fatalf("password login after MFA disable = %v", l)
	}
}

// identityCodes returns the recovery codes of an mfa_enable/regenerate
// result.
func identityCodes(t *T, data map[string]any) []string {
	t.Helper()
	raw, _ := data["codes"].([]any)
	var out []string
	for _, c := range raw {
		if s, ok := c.(string); ok && s != "" {
			out = append(out, s)
		}
	}
	if len(out) < 2 {
		t.Fatalf("expected recovery codes, got %v", data)
	}
	return out
}
