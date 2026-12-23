// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

// Scenarios of the passkey domain on Arcane v3.2.1, beyond the happy path of
// TestIdentity_Passkeys: what each ceremony refuses and what it changes.
// Every passkey belongs to a user of the scenario's own
// (mcpe2e-passkey-<run>-<surface>-<label>) and to the software WebAuthn
// authenticators of identityNewAuthenticator, never to the estate admin:
// passkey MFA on the admin would stop the suite's next login at
// mfa_required. Logins and the rate-limited public passkey routes go through
// identityAs callers, whose requests carry a random X-Forwarded-For.

import (
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"
)

// pkRecoveryCode is the shape of a v3.2.1 recovery code: 16 random bytes in
// unpadded base32 (26 characters) grouped by four.
var pkRecoveryCode = regexp.MustCompile(`^[A-Z2-7]{4}(-[A-Z2-7]{4}){5}-[A-Z2-7]{2}$`)

// pkZeroAAGUID is the AAGUID of identityNewAuthenticator's credentials.
const pkZeroAAGUID = "00000000-0000-0000-0000-000000000000"

// pkNewUser creates a local user named mcpe2e-passkey-<run>-<surface>-<label>
// through the admin and deletes it (and with it its passkeys, recovery codes
// and sessions) at the end of the scenario.
func pkNewUser(t *T, label string) identityUser {
	t.Helper()
	name := fmt.Sprintf("mcpe2e-passkey-%s-%s-%s", runID, t.Surface[:3], label)
	data := t.Must("user.create", map[string]any{
		"username": name, "password": identityPassword,
		"displayName": "E2E passkey " + label, "email": name + "@example.test",
	})
	id := Str(data, "id")
	if id == "" || Str(data, "username") != name {
		t.Fatalf("user.create returned %v", data)
	}
	t.Cleanup("user.delete", map[string]any{"userId": id})
	return identityUser{ID: id, Username: name, Password: identityPassword}
}

// pkFails runs a call through c that must fail and checks that its message
// carries every one of want (Arcane's own text).
func pkFails(c *T, id string, params map[string]any, confirm bool, want ...string) {
	c.Helper()
	msg := c.MustFail(id, params, confirm)
	for _, w := range want {
		if !strings.Contains(msg, w) {
			c.Fatalf("%s(%v): want %q in %s", id, params, w, msg)
		}
	}
}

// pkRefused checks the refusal of a destructive call through c without
// confirm: it names the action and carries the action's ConfirmNote.
func pkRefused(c *T, id string, params map[string]any, note string) {
	c.Helper()
	pkFails(c, id, params, false, id+" is destructive", note)
}

// pkForeign answers assertion options made up for another challenge: the
// signature is valid, the challenge is not the ceremony's.
func pkForeign(t *T, a *identityAuthenticator) map[string]any {
	t.Helper()
	raw := make([]byte, 32)
	_, _ = rand.Read(raw)
	return a.Assert(t, map[string]any{"challenge": b64u.EncodeToString(raw)})
}

// pkCaps checks passkey.capabilities field by field.
func pkCaps(t, as *T, when string, want map[string]string) {
	t.Helper()
	caps := as.Must("passkey.capabilities", nil)
	for k, v := range want {
		if got := Str(caps, k); got != v {
			t.Fatalf("passkey.capabilities %s: %s = %q, want %q (%v)", when, k, got, v, caps)
		}
	}
}

// pkStatus checks passkey.mfa_status.
func pkStatus(t, as *T, when, enabled, remaining string) {
	t.Helper()
	st := as.Must("passkey.mfa_status", nil)
	if Str(st, "enabled") != enabled || Str(st, "recoveryCodesRemaining") != remaining {
		t.Fatalf("passkey.mfa_status %s = %v, want enabled %s and %s codes", when, st, enabled, remaining)
	}
}

// pkV3 is the state TestPasskeyV3_Lifecycle's steps share.
type pkV3 struct {
	pub, as  *T
	u        identityUser
	a1, a2   *identityAuthenticator
	id1, id2 string
	password string // step-up token of passkey.step_up_password
	stepUp   string // step-up token of passkey.step_up_finish
	refresh  string // refresh token of a session made by passkey.mfa_finish
}

// TestPasskeyV3_Lifecycle walks one user through every passkey action with
// two software authenticators and checks each refusal and state change
// Arcane v3.2.1 documents: capabilities before and after enrolment, spent
// ceremonies, duplicate and excluded credentials, step-up rules, name
// rules, MFA with recovery codes, the last-passkey rules, and the session
// revocation of passkey.mfa_disable.
func TestPasskeyV3_Lifecycle(t *testing.T) {
	EachSurface(t, func(t *T) {
		u := pkNewUser(t, "life")
		k := &pkV3{
			pub: identityAdmin(t), as: identitySession(t, u), u: u,
			a1: identityNewAuthenticator(t), a2: identityNewAuthenticator(t),
		}
		k.fresh(t)
		k.enroll(t)
		k.stepUpAndRename(t)
		k.mfaOn(t)
		k.mfaLogins(t)
		k.recovery(t)
		k.publicLogins(t)
		k.lastPasskey(t)
		k.mfaOff(t)
	})
}

// fresh: a user without passkeys can enroll without step-up, has nothing to
// step up with, and cannot turn MFA on.
func (k *pkV3) fresh(t *T) {
	as := k.as
	pkCaps(t, as, "of a new user", map[string]string{
		"passkeyCount": "0", "passkeyMfaEnabled": "false", "hasLocalPassword": "true", "hasOidcFallback": "false",
		"canEnrollWithActiveSession": "true", "canDeleteLastPasskey": "false", "requiresStepUp": "false",
	})
	pkStatus(t, as, "of a new user", "false", "0")
	pkFails(as, "passkey.step_up_begin", nil, false, "no passkeys are registered")

	// The password step-up: refused for a wrong password, a 5-minute token
	// otherwise.
	pkFails(as, "passkey.step_up_password", map[string]any{"password": "Wrong-" + k.u.Password}, false, "password is incorrect")
	pw := as.Must("passkey.step_up_password", map[string]any{"password": k.u.Password})
	k.password = Str(pw, "token")
	exp, err := time.Parse(time.RFC3339Nano, Str(pw, "expiresAt"))
	if k.password == "" || err != nil {
		t.Fatalf("passkey.step_up_password = %v (%v)", pw, err)
	}
	if left := time.Until(exp); left < 4*time.Minute || left > 6*time.Minute {
		t.Fatalf("passkey.step_up_password expires in %s, want about 5 minutes", left)
	}
	pkFails(as, "passkey.mfa_enable", map[string]any{"stepUpToken": k.password}, false, "no passkeys are registered")
	pkStatus(t, as, "after a refused enable", "false", "0")
}

// enroll registers a1 without step-up and unnamed, then a2 with the
// password step-up, checking the spent ceremony, the excluded duplicate and
// the trimmed name.
func (k *pkV3) enroll(t *T) {
	as := k.as
	begin := as.Must("passkey.registration_begin", map[string]any{})
	cred := k.a1.Register(t, begin)
	pk := as.Must("passkey.registration_finish", map[string]any{"ceremonyId": Str(begin, "ceremonyId"), "credential": cred})
	k.id1 = Str(pk, "id")
	if k.id1 == "" || Str(pk, "name") != "New Passkey" || Str(pk, "aaguid") != pkZeroAAGUID || Str(pk, "rpId") != "localhost" {
		t.Fatalf("passkey.registration_finish without a name = %v", pk)
	}
	// The ceremony is spent: the same answer again is refused.
	pkFails(as, "passkey.registration_finish", map[string]any{"ceremonyId": Str(begin, "ceremonyId"), "credential": cred},
		false, "invalid or expired passkey authentication attempt")

	got := FindItem(Items(as.Must("passkey.list", nil)), "id", k.id1)
	if got == nil || Str(got, "authenticatorAttachment") != "platform" || Str(got, "transports") != `["internal"]` ||
		Str(got, "backupEligible") != "false" || Str(got, "backupState") != "false" || Str(got, "cloneWarning") != "false" ||
		Str(got, "createdAt") == "" || Str(got, "lastUsedAt") != "" {
		t.Fatalf("passkey.list entry of the new passkey = %v", got)
	}
	pkCaps(t, as, "with one passkey", map[string]string{
		"passkeyCount": "1", "canEnrollWithActiveSession": "false", "requiresStepUp": "true", "canDeleteLastPasskey": "true",
	})
	// Another account does not see it.
	if FindItem(Items(k.pub.Must("passkey.list", nil)), "id", k.id1) != nil {
		t.Fatal("the admin's passkey.list shows the user's passkey")
	}

	// The second enrolment needs a step-up and excludes the first credential.
	pkFails(as, "passkey.registration_begin", map[string]any{}, false, "fresh step-up authentication is required")
	dup := as.Must("passkey.registration_begin", map[string]any{"stepUpToken": k.password})
	if ex := Str(identityPublicKey(t, dup["options"]), "excludeCredentials"); !strings.Contains(ex, b64u.EncodeToString(k.a1.credID)) {
		t.Fatalf("passkey.registration_begin excludeCredentials = %s, want the first credential", ex)
	}
	pkFails(as, "passkey.registration_finish", map[string]any{"ceremonyId": Str(dup, "ceremonyId"), "credential": k.a1.Register(t, dup)},
		false, "passkey is already registered")
	second := as.Must("passkey.registration_begin", map[string]any{"stepUpToken": k.password})
	pk2 := as.Must("passkey.registration_finish", map[string]any{
		"ceremonyId": Str(second, "ceremonyId"), "credential": k.a2.Register(t, second), "name": "  second key  ",
	})
	k.id2 = Str(pk2, "id")
	if k.id2 == "" || Str(pk2, "name") != "second key" {
		t.Fatalf("passkey.registration_finish with a padded name = %v", pk2)
	}
	if items := Items(as.Must("passkey.list", nil)); len(items) != 2 || Str(items[0], "id") != k.id1 || Str(items[1], "id") != k.id2 {
		t.Fatalf("passkey.list after two enrolments (oldest first) = %v", items)
	}
	pkCaps(t, as, "with two passkeys", map[string]string{"passkeyCount": "2", "canDeleteLastPasskey": "false"})
}

// stepUpAndRename: a refused step-up answer spends its ceremony, a new one
// succeeds; renames check the id and the name.
func (k *pkV3) stepUpAndRename(t *T) {
	as := k.as
	sb := as.Must("passkey.step_up_begin", nil)
	allow := Str(identityPublicKey(t, sb["options"]), "allowCredentials")
	if Str(sb, "transactionId") == "" || !strings.Contains(allow, b64u.EncodeToString(k.a1.credID)) || !strings.Contains(allow, b64u.EncodeToString(k.a2.credID)) {
		t.Fatalf("passkey.step_up_begin = %v", sb)
	}
	tx := Str(sb, "transactionId")
	pkFails(as, "passkey.step_up_finish", map[string]any{"transactionId": tx, "credential": pkForeign(t, k.a1)},
		false, "invalid or expired passkey authentication attempt")
	pkFails(as, "passkey.step_up_finish", map[string]any{"transactionId": tx, "credential": k.a1.Assert(t, sb["options"])},
		false, "invalid or expired passkey authentication attempt")
	sb2 := as.Must("passkey.step_up_begin", nil)
	grant := as.Must("passkey.step_up_finish", map[string]any{"transactionId": Str(sb2, "transactionId"), "credential": k.a1.Assert(t, sb2["options"])})
	if k.stepUp = Str(grant, "token"); k.stepUp == "" || Str(grant, "expiresAt") == "" {
		t.Fatalf("passkey.step_up_finish = %v", grant)
	}
	if got := FindItem(Items(as.Must("passkey.list", nil)), "id", k.id1); Str(got, "lastUsedAt") == "" {
		t.Fatalf("passkey.list after a step-up with the passkey: lastUsedAt unset in %v", got)
	}

	pkFails(as, "passkey.rename", map[string]any{"id": k.id1, "name": "no step-up"}, false, "fresh step-up authentication is required")
	pkFails(as, "passkey.rename", map[string]any{"id": "00000000-0000-0000-0000-000000000000", "name": "ghost", "stepUpToken": k.stepUp},
		false, "passkey not found")
	pkFails(as, "passkey.rename", map[string]any{"id": k.id1, "name": "   ", "stepUpToken": k.stepUp}, false, "invalid passkey name")
	// A step-up token is reusable until it expires: the password one too.
	r := as.Must("passkey.rename", map[string]any{"id": k.id1, "name": " first key ", "stepUpToken": k.password})
	if Str(r, "name") != "first key" || Str(r, "updatedAt") == "" {
		t.Fatalf("passkey.rename = %v", r)
	}
	if got := FindItem(Items(as.Must("passkey.list", nil)), "id", k.id1); Str(got, "name") != "first key" {
		t.Fatalf("passkey.list after the rename = %v", got)
	}
}

// mfaOn enables passkey MFA: ten well-formed codes, a second enable
// refused.
func (k *pkV3) mfaOn(t *T) {
	as := k.as
	codes := identityCodes(t, as.Must("passkey.mfa_enable", map[string]any{"stepUpToken": k.stepUp}))
	if len(codes) != 10 {
		t.Fatalf("passkey.mfa_enable returned %d codes, want 10", len(codes))
	}
	for _, c := range codes {
		if !pkRecoveryCode.MatchString(c) {
			t.Fatalf("passkey.mfa_enable code %q has not the v3.2.1 shape", c)
		}
	}
	pkStatus(t, as, "after enable", "true", "10")
	pkCaps(t, as, "with MFA on", map[string]string{"passkeyMfaEnabled": "true"})
	pkFails(as, "passkey.mfa_enable", map[string]any{"stepUpToken": k.stepUp}, false, "passkey MFA is already enabled")
	pkStatus(t, as, "after a refused second enable", "true", "10")
}

// mfaLogins: a password login stops at mfa_required; a refused answer
// spends the options, passkey.mfa_begin issues new ones.
func (k *pkV3) mfaLogins(t *T) {
	pub := k.pub
	pkFails(pub, "passkey.mfa_begin", map[string]any{"transactionId": "00000000-0000-0000-0000-000000000000"},
		false, "invalid or expired passkey authentication attempt")
	login := pub.Must("auth.login", map[string]any{"username": k.u.Username, "password": k.u.Password})
	tx := Str(login, "mfa.transactionId")
	if Str(login, "status") != "mfa_required" || Str(login, "token") != "" || tx == "" {
		t.Fatalf("auth.login with MFA on = %v", login)
	}
	mfa, _ := login["mfa"].(map[string]any)
	opts := mfa["options"]
	pkFails(pub, "passkey.mfa_finish", map[string]any{"transactionId": tx, "credential": pkForeign(t, k.a2)},
		false, "invalid or expired passkey authentication attempt")
	pkFails(pub, "passkey.mfa_finish", map[string]any{"transactionId": tx, "credential": k.a2.Assert(t, opts)},
		false, "invalid or expired passkey authentication attempt")
	ch := pub.Must("passkey.mfa_begin", map[string]any{"transactionId": tx})
	if Str(ch, "transactionId") != tx || Str(ch, "method") != "passkey" {
		t.Fatalf("passkey.mfa_begin = %v", ch)
	}
	done := pub.Must("passkey.mfa_finish", map[string]any{"transactionId": tx, "credential": k.a2.Assert(t, ch["options"])})
	if Str(done, "status") != "authenticated" || Str(done, "token") == "" || Str(done, "user.id") != k.u.ID {
		t.Fatalf("passkey.mfa_finish = %v", done)
	}
	// The completed transaction takes nothing more.
	pkFails(pub, "passkey.mfa_begin", map[string]any{"transactionId": tx}, false, "invalid or expired passkey authentication attempt")
	// The new session is live (its refresh token rotates).
	ref := pub.Must("auth.refresh", map[string]any{"refreshToken": Str(done, "refreshToken")})
	if k.refresh = Str(ref, "refreshToken"); k.refresh == "" {
		t.Fatalf("auth.refresh of the MFA session = %v", ref)
	}
}

// recovery: a code works once, in any case and without dashes; a wrong code
// leaves the transaction open; regenerating voids every older code.
func (k *pkV3) recovery(t *T) {
	as, pub := k.as, k.pub
	tx := Str(pub.Must("auth.login", map[string]any{"username": k.u.Username, "password": k.u.Password}), "mfa.transactionId")
	pkFails(pub, "passkey.recovery_code_use", map[string]any{"transactionId": tx, "code": "AAAA-BBBB-CCCC-DDDD-EEEE-FFFF-GG"},
		false, "invalid recovery code")

	pkRefused(as, "passkey.recovery_codes_regenerate", map[string]any{"stepUpToken": k.stepUp}, "Every recovery code issued before stops working")
	pkStatus(t, as, "after a refused regenerate", "true", "10")
	old := identityCodes(t, as.MustConfirm("passkey.recovery_codes_regenerate", map[string]any{"stepUpToken": k.stepUp}))
	codes := identityCodes(t, as.MustConfirm("passkey.recovery_codes_regenerate", map[string]any{"stepUpToken": k.stepUp}))
	if len(codes) != 10 || codes[0] == old[0] {
		t.Fatalf("passkey.recovery_codes_regenerate = %v (before %v)", codes, old)
	}
	pkFails(pub, "passkey.recovery_code_use", map[string]any{"transactionId": tx, "code": old[0]}, false, "invalid recovery code")

	plain := strings.ToLower(strings.ReplaceAll(codes[0], "-", ""))
	rc := pub.Must("passkey.recovery_code_use", map[string]any{"transactionId": tx, "code": plain})
	if Str(rc, "status") != "authenticated" || Str(rc, "token") == "" || Str(rc, "user.id") != k.u.ID {
		t.Fatalf("passkey.recovery_code_use = %v", rc)
	}
	pkStatus(t, as, "after one recovery code", "true", "9")
}

// pkVerifier returns a PKCE verifier and its S256 challenge.
func pkVerifier() (verifier, challenge string) {
	raw := make([]byte, 32)
	_, _ = rand.Read(raw)
	verifier = b64u.EncodeToString(raw)
	sum := sha256.Sum256([]byte(verifier))
	return verifier, b64u.EncodeToString(sum[:])
}

// publicLogins: a discoverable passkey login is complete even with MFA on;
// a refused answer spends the login ceremony; a mobile transaction is
// exchanged once.
func (k *pkV3) publicLogins(t *T) {
	pub := k.pub
	if av := pub.Must("passkey.login_availability", nil); Str(av, "available") != "true" {
		t.Fatalf("passkey.login_availability with registered passkeys = %v", av)
	}
	lb := pub.Must("passkey.login_begin", nil)
	if Str(lb, "ceremonyId") == "" || Str(identityPublicKey(t, lb["options"]), "allowCredentials") != "" {
		t.Fatalf("passkey.login_begin (discoverable, no allowCredentials) = %v", lb)
	}
	pkFails(pub, "passkey.login_finish", map[string]any{"ceremonyId": Str(lb, "ceremonyId"), "credential": pkForeign(t, k.a1)},
		false, "invalid or expired passkey authentication attempt")
	pkFails(pub, "passkey.login_finish", map[string]any{"ceremonyId": Str(lb, "ceremonyId"), "credential": k.a1.Assert(t, lb["options"])},
		false, "invalid or expired passkey authentication attempt")
	lb2 := pub.Must("passkey.login_begin", nil)
	lf := pub.Must("passkey.login_finish", map[string]any{"ceremonyId": Str(lb2, "ceremonyId"), "credential": k.a1.Assert(t, lb2["options"])})
	if Str(lf, "status") != "authenticated" || Str(lf, "token") == "" || Str(lf, "refreshToken") == "" || Str(lf, "user.id") != k.u.ID {
		t.Fatalf("passkey.login_finish with MFA on = %v", lf)
	}

	verifier, challenge := pkVerifier()
	mb := pub.Must("passkey.login_begin", nil)
	mf := pub.Must("passkey.mobile_login_finish", map[string]any{
		"ceremonyId": Str(mb, "ceremonyId"), "codeChallenge": challenge, "credential": k.a2.Assert(t, mb["options"]),
	})
	mtx := Str(mf, "transactionId")
	if mtx == "" || Str(mf, "expiresAt") == "" {
		t.Fatalf("passkey.mobile_login_finish = %v", mf)
	}
	other, _ := pkVerifier()
	pkFails(pub, "passkey.mobile_login_exchange", map[string]any{"transactionId": mtx, "codeVerifier": other},
		false, "invalid or expired passkey authentication attempt")
	mx := pub.Must("passkey.mobile_login_exchange", map[string]any{"transactionId": mtx, "codeVerifier": verifier})
	if Str(mx, "status") != "authenticated" || Str(mx, "token") == "" || Str(mx, "user.id") != k.u.ID {
		t.Fatalf("passkey.mobile_login_exchange = %v", mx)
	}
	pkFails(pub, "passkey.mobile_login_exchange", map[string]any{"transactionId": mtx, "codeVerifier": verifier},
		false, "invalid or expired passkey authentication attempt")
}

// lastPasskey: with two passkeys an unknown id is 404 and a2 goes; the last
// one is refused while MFA is on, whatever the id.
func (k *pkV3) lastPasskey(t *T) {
	as, pub := k.as, k.pub
	ghost := "00000000-0000-0000-0000-000000000000"
	pkRefused(as, "passkey.delete", map[string]any{"id": k.id2, "stepUpToken": k.stepUp}, "Arcane forgets the passkey at once")
	pkFails(as, "passkey.delete", map[string]any{"id": ghost, "stepUpToken": k.stepUp}, true, "passkey not found")
	pkFails(as, "passkey.delete", map[string]any{"id": k.id2}, true, "fresh step-up authentication is required")
	as.MustConfirm("passkey.delete", map[string]any{"id": k.id2, "stepUpToken": k.stepUp})
	if items := Items(as.Must("passkey.list", nil)); len(items) != 1 || Str(items[0], "id") != k.id1 {
		t.Fatalf("passkey.list after deleting the second passkey = %v", items)
	}
	// The deleted passkey no longer signs in.
	lb := pub.Must("passkey.login_begin", nil)
	pkFails(pub, "passkey.login_finish", map[string]any{"ceremonyId": Str(lb, "ceremonyId"), "credential": k.a2.Assert(t, lb["options"])},
		false, "invalid or expired passkey authentication attempt")

	pkCaps(t, as, "with one passkey and MFA on", map[string]string{"passkeyCount": "1", "canDeleteLastPasskey": "false"})
	pkFails(as, "passkey.delete", map[string]any{"id": k.id1, "stepUpToken": k.stepUp}, true,
		"disable passkey MFA before deleting the last passkey")
	pkFails(as, "passkey.delete", map[string]any{"id": ghost, "stepUpToken": k.stepUp}, true,
		"disable passkey MFA before deleting the last passkey")
}

// mfaOff disables MFA: codes gone, other sessions revoked, the caller's kept
// (its step-up token, bound to the session, still works), then the last
// passkey can go.
func (k *pkV3) mfaOff(t *T) {
	as, pub := k.as, k.pub
	pkRefused(as, "passkey.mfa_disable", map[string]any{"stepUpToken": k.stepUp}, "deletes every recovery code")
	pkStatus(t, as, "after a refused disable", "true", "9")
	as.MustConfirm("passkey.mfa_disable", map[string]any{"stepUpToken": k.stepUp})
	pkStatus(t, as, "after disable", "false", "0")
	pkFails(pub, "auth.refresh", map[string]any{"refreshToken": k.refresh}, false)
	pkFails(as, "passkey.mfa_disable", map[string]any{"stepUpToken": k.stepUp}, true, "passkey MFA is not enabled")
	pkFails(as, "passkey.recovery_codes_regenerate", map[string]any{"stepUpToken": k.stepUp}, true, "passkey MFA is not enabled")

	pkCaps(t, as, "with one passkey and MFA off", map[string]string{"passkeyMfaEnabled": "false", "canDeleteLastPasskey": "true"})
	as.MustConfirm("passkey.delete", map[string]any{"id": k.id1, "stepUpToken": k.stepUp})
	if n := len(Items(as.Must("passkey.list", nil))); n != 0 {
		t.Fatalf("passkey.list after deleting the last passkey shows %d", n)
	}
	pkCaps(t, as, "after the last delete", map[string]string{"passkeyCount": "0", "canEnrollWithActiveSession": "true", "requiresStepUp": "false"})
	if l := pub.Must("auth.login", map[string]any{"username": k.u.Username, "password": k.u.Password}); Str(l, "status") != "authenticated" {
		t.Fatalf("password login after MFA disable = %v", l)
	}
}
