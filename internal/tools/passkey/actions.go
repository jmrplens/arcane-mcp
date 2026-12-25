// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package passkey

import "github.com/jmrplens/arcane-mcp/v3/internal/toolutil"

// stepUpTokenNote describes the step-up token every passkey management and
// MFA change takes. Arcane v3.2.1 reads it from the X-Step-Up-Token header
// (passkey/handler.go:126-161) and accepts a completed step-up transaction
// of the same user and session that has not expired
// (VerifyStepUpToken, passkey/service.go:772-791), so it is reusable.
const stepUpTokenNote = "Step-up token from `passkey.step_up_password` or `passkey.step_up_finish`, proving a fresh re-authentication of this session. Reusable until it expires, 5 minutes after the re-authentication started. Needed: without a valid one Arcane answers 401 'fresh step-up authentication is required'." //nolint:gosec // G101: a description, not a credential

// stepUpRefused is the 401 every action taking a stepUpToken answers when
// the token is missing, expired or of another session
// (passkeyHTTPError, passkey/handler.go:533 at v3.4.2, for
// ErrPasskeyStepUpRequired of VerifyStepUpToken and ensureActiveSession,
// passkey/service.go). Arcane gives it after accepting the session, so it
// is final: renewing the session and replaying would refuse the token
// again, and a renewal that falls back to a fresh login (when the refresh
// fails) starts a new session and voids every token of the old one.
var stepUpRefused = toolutil.ArgumentRefusal{
	Detail: "fresh step-up authentication is required",
	Hint:   "Arcane accepted this server's session and refused the stepUpToken: it is missing, expired (5 minutes after its re-authentication began) or was made in an earlier session of this server, or Arcane has just ended that session. Get a new one with passkey.step_up_password (which also renews an ended session) or passkey.step_up_finish and repeat the call with it. This server sends such a refused call once, without renewing its session.",
}

// sessionOnly closes the usage of the routes that need the caller's own
// session: Arcane v3.2.1 answers 403 without one
// (requireInteractiveSession, passkey/handler.go:508-518), and this server
// refuses such a call itself when it has only an API key.
const sessionOnly = "Needs a logged-in session (ARCANE_USERNAME/ARCANE_PASSWORD), an API key alone is refused."

// Actions of the auth domain that a passkey login starts from and hands on
// to. A domain package imports no other one, so their IDs are written here.
const (
	actionAuthLogin   = "auth.login"
	actionAuthRefresh = "auth.refresh"
)

// Example values the examples share. Each has the shape Arcane v3.2.1
// issues or accepts (backend/internal/passkey/service.go) and is none of a
// real instance: IDs are random version 4 UUIDs (uuid.New), the step-up
// token 43 base64url characters (kit.RandomString(43)) that say what they
// are, a recovery code 16 random bytes in unpadded base32, grouped by four,
// and the PKCE pair the example of RFC 7636 appendix B (a 32-byte verifier
// and its S256 challenge, as Arcane checks them). exampleRawID is what the
// authenticator calls the passkey, the id and rawId of its answers: 16
// bytes in base64url.
//
//nolint:gosec // G101: example values, not credentials
const (
	examplePasskeyID     = "090ccc36-4f47-463f-83d5-cdc8229692d6"
	exampleRawID         = "bxa7ZyhUA-HchOHr6ZyYsQ"
	exampleStepUpToken   = "example-step-up-token-of-43-characters-only"
	exampleCeremonyID    = "795afdde-a7f3-4124-b8ae-0c6ad54fe083"
	exampleTransactionID = "6864a977-095c-4a17-b4cd-b49207836dd4"
	exampleRecoveryCode  = "YH2M-PN34-4KA5-CJSJ-OUQP-23BL-AQ"
	exampleCodeVerifier  = "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
	exampleCodeChallenge = "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"
	examplePasskeyName   = "Work laptop"
	examplePassword      = "Example-Password-42!"
)

// exampleAttestation and exampleAssertion are the PublicKeyCredential JSON
// a platform authenticator returns (navigator.credentials.create and .get,
// serialized), for a relying party at https://arcane.example.com: binary
// fields in unpadded base64url, a "none" attestation with a P-256 key, and
// an assertion signed by that key for the user handle of a user ID. Both
// parse and verify (against the challenges they carry) with
// go-webauthn/webauthn v0.18.2, the library Arcane v3.2.1 decodes them
// with (backend/go.mod). The key was made for these examples and thrown
// away.
var (
	exampleAttestation = map[string]any{
		"id": exampleRawID, "rawId": exampleRawID, "type": "public-key",
		"authenticatorAttachment": "platform",
		"response": map[string]any{
			"clientDataJSON":    "eyJ0eXBlIjoid2ViYXV0aG4uY3JlYXRlIiwiY2hhbGxlbmdlIjoiSzVrQVJJa095bmdGNWlMeFBUUy1PN00zSnBETzdEZlMyZUEwS1hOS0pQQSIsIm9yaWdpbiI6Imh0dHBzOi8vYXJjYW5lLmV4YW1wbGUuY29tIiwiY3Jvc3NPcmlnaW4iOmZhbHNlfQ",
			"attestationObject": "o2NmbXRkbm9uZWdhdHRTdG10oGhhdXRoRGF0YViUXIsurXbg-wLFm2WSHqpRaYJFyRG1ZWtpu4WE9-ccUmFFAAAAAAAAAAAAAAAAAAAAAAAAAAAAEG8Wu2coVAPh3ITh6-mcmLGlAQIDJiABIVgg4zuXN73SXMBSjGaw-uBwIKrKZTsNDLyvwGdj9HrT2ZkiWCBSROGajD9rjycy8djK_2ZI6ssAzK-iNRgPLNb9YrFCng",
			"transports":        []any{"internal", "hybrid"},
		},
		"clientExtensionResults": map[string]any{},
	}
	exampleAssertion = map[string]any{
		"id": exampleRawID, "rawId": exampleRawID, "type": "public-key",
		"authenticatorAttachment": "platform",
		"response": map[string]any{
			"clientDataJSON":    "eyJ0eXBlIjoid2ViYXV0aG4uZ2V0IiwiY2hhbGxlbmdlIjoiWHVOaHBvU3RqS3Z6NmI5QWlIUDNZYW5sWTRmaWh4MU1seUZLeVBTVzYwWSIsIm9yaWdpbiI6Imh0dHBzOi8vYXJjYW5lLmV4YW1wbGUuY29tIiwiY3Jvc3NPcmlnaW4iOmZhbHNlfQ",
			"authenticatorData": "XIsurXbg-wLFm2WSHqpRaYJFyRG1ZWtpu4WE9-ccUmEFAAAAAQ",
			"signature":         "MEUCICaLGtrCk-zzoMtaVEMMT8eT1CUNCr1e8F6RV6JDTbCMAiEAtLg9DMMoHaICCZxWNsw_AXEHgUm8IiUE4UUHYB-hDCM",
			"userHandle":        "N2MxZTlmNDItM2I4ZC00YTZlLTlmMDUtMmQ0YzhiMWE2ZTkz",
		},
		"clientExtensionResults": map[string]any{},
	}
)

// attestationNote and assertionNote describe the credential an
// authenticator returns, for registration and for the assertions (login,
// step-up and MFA).
const (
	attestationNote = "The authenticator's answer to the creation options, the PublicKeyCredential that navigator.credentials.create returns, serialized as JSON: id, rawId, type public-key and response with clientDataJSON and attestationObject, binary fields in base64url."
	assertionNote   = "The passkey's answer to the assertion options, the PublicKeyCredential that navigator.credentials.get returns, serialized as JSON: id, rawId, type public-key and response with clientDataJSON, authenticatorData, signature and userHandle, binary fields in base64url."
)

// overlay refines the generated declarations of the passkey domain: discovery
// hints, narrative, and handlers for actions with behavior of their own.
var overlay = toolutil.Overlay{
	ActionCapabilities: {
		Usage: "What the caller's own account can do with passkeys: passkeyCount, passkeyMfaEnabled, hasLocalPassword, hasOidcFallback (OIDC is on and the account is linked to an OIDC identity), " +
			"canEnrollWithActiveSession (true only with no passkey yet, so the first registration needs no step-up), canDeleteLastPasskey (exactly one passkey, MFA off and a password or OIDC login left) and requiresStepUp (true once a passkey exists). " +
			"Counts only the passkeys of the WebAuthn domain of Arcane's APP_URL. " + sessionOnly,
		RelatedActions: []string{ActionList, ActionMfaStatus, ActionRegistrationBegin, ActionStepUpPassword},
		NextSteps:      []string{"To add a passkey, start with `passkey.registration_begin` (with a stepUpToken from `passkey.step_up_password` once a passkey exists)."},
	},
	ActionList: {
		Usage: "Lists the caller's own passkeys, oldest first, only those of the WebAuthn domain (rpId) of Arcane's current APP_URL: id (the id for passkey.rename and passkey.delete), name, rpId, aaguid (the authenticator model), authenticatorAttachment, transports, " +
			"backupEligible, backupState, cloneWarning (true once an assertion was refused because its signature counter went backwards, a sign of a cloned authenticator), createdAt, updatedAt and lastUsedAt. " +
			"Other users' passkeys are not visible. " + sessionOnly,
		Aliases:        []string{"my security keys", "my webauthn credentials"},
		RelatedActions: []string{ActionRename, ActionDelete, ActionRegistrationBegin, ActionCapabilities},
		NextSteps:      []string{"Pass a passkey's id to `passkey.rename` or `passkey.delete`, each with a stepUpToken from `passkey.step_up_password`."},
	},
	ActionRename: {
		Usage: "Renames one of the caller's passkeys: id from passkey.list, name 1-128 characters (spaces around it are trimmed). " +
			"Always needs stepUpToken from passkey.step_up_password or passkey.step_up_finish, without which Arcane answers 401 'fresh step-up authentication is required'. " +
			"An id that is not one of the caller's passkeys answers 404. Returns the updated passkey summary. " + sessionOnly,
		RelatedActions:   []string{ActionList, ActionStepUpPassword, ActionStepUpFinish},
		ArgumentRefusals: []toolutil.ArgumentRefusal{stepUpRefused},
		Params: map[string]toolutil.ParamNote{
			"id":          {Description: "ID of the passkey to rename, from `passkey.list`.", Example: examplePasskeyID},
			"name":        {Description: "New display name of the passkey, 1 to 128 characters.", Example: examplePasskeyName},
			"stepUpToken": {Description: stepUpTokenNote, Example: exampleStepUpToken},
		},
		Example:     map[string]any{"id": examplePasskeyID, "name": examplePasskeyName, "stepUpToken": exampleStepUpToken},
		NoNextSteps: "The answer is the renamed passkey's summary, which already shows the new name.",
	},
	ActionDelete: {
		Usage: "Permanently removes one of the caller's passkeys (id from passkey.list). Always needs stepUpToken from passkey.step_up_password or passkey.step_up_finish (401 'fresh step-up authentication is required' without a valid one). " +
			"The last passkey is refused with 409 while passkey MFA is on (run passkey.mfa_disable first) or when the account has neither a local password nor a linked OIDC login with OIDC enabled, and passkey.capabilities reports canDeleteLastPasskey. " +
			"Arcane checks this before it looks the id up, so with one passkey left an unknown id gets the same 409, otherwise 404. " + sessionOnly,
		Aliases:          []string{"remove passkey", "revoke security key"},
		RelatedActions:   []string{ActionList, ActionStepUpPassword, ActionCapabilities, ActionMfaDisable},
		ArgumentRefusals: []toolutil.ArgumentRefusal{stepUpRefused},
		Params: map[string]toolutil.ParamNote{
			"id":          {Description: "ID of the passkey to delete, from `passkey.list`.", Example: examplePasskeyID},
			"stepUpToken": {Description: stepUpTokenNote, Example: exampleStepUpToken},
		},
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "Arcane forgets the passkey at once: it can no longer sign in, step up or answer MFA for this account, and only a new registration brings it back (the credential left on the authenticator stays unusable).",
		},
		Example:     map[string]any{"id": examplePasskeyID, "stepUpToken": exampleStepUpToken},
		NoNextSteps: "The answer is only a confirmation message: the passkey is gone and nothing carries over.",
	},
	ActionRegistrationBegin: {
		Usage: "Starts enrolling a new passkey for the caller. The first passkey of an account needs no stepUpToken. Once one exists, pass stepUpToken from passkey.step_up_password or passkey.step_up_finish (401 'fresh step-up authentication is required' without it). " +
			"Returns ceremonyId, expiresAt and options, the WebAuthn creation options (valid 5 minutes) a WebAuthn authenticator must answer: Arcane asks for a discoverable credential with user verification, excludes the caller's existing passkeys and accepts only an answer made for the origin of its APP_URL. " +
			"Send the credential to passkey.registration_finish. " + sessionOnly,
		Aliases:          []string{"add passkey", "register security key"},
		RelatedActions:   []string{ActionRegistrationFinish, ActionCapabilities, ActionStepUpPassword},
		ArgumentRefusals: []toolutil.ArgumentRefusal{stepUpRefused},
		Params: map[string]toolutil.ParamNote{
			"stepUpToken": {Description: "Step-up token from `passkey.step_up_password` or `passkey.step_up_finish`. Needed once the account has a passkey, not for its first one.", Example: exampleStepUpToken},
		},
		Example:   map[string]any{"stepUpToken": exampleStepUpToken},
		NextSteps: []string{"Have a WebAuthn authenticator answer the returned options within 5 minutes, then send its credential and the ceremonyId to `passkey.registration_finish`."},
	},
	ActionRegistrationFinish: {
		Usage: "Completes enrolment: ceremonyId from passkey.registration_begin (same session, within 5 minutes, single use even when the credential is refused, so begin again after a failure) and credential, the authenticator's WebAuthn attestation response as a JSON object. " +
			"Optional name (up to 128 characters, trimmed) defaults to '<authenticator model> Passkey' when Arcane knows the authenticator's AAGUID, else 'New Passkey'. " +
			"A credential already registered, by any user, is refused with 409, and a wrong, expired or spent attempt with 400 'invalid or expired passkey authentication attempt'. Returns the stored passkey summary with its id. " + sessionOnly,
		RelatedActions: []string{ActionRegistrationBegin, ActionList, ActionMfaEnable},
		Params: map[string]toolutil.ParamNote{
			"ceremonyId": {Description: "Ceremony ID that `passkey.registration_begin` returned. Single use, from the same session, within 5 minutes.", Example: exampleCeremonyID},
			"credential": {Description: attestationNote},
			"name":       {Description: "Display name of the new passkey, up to 128 characters. Defaults to the authenticator's model followed by Passkey when Arcane knows it, else New Passkey.", Example: examplePasskeyName},
		},
		Example:   map[string]any{"ceremonyId": exampleCeremonyID, "credential": exampleAttestation, "name": examplePasskeyName},
		NextSteps: []string{"To require the passkey at every login, turn on passkey MFA with `passkey.mfa_enable` (it takes a stepUpToken)."},
	},
	ActionStepUpPassword: {
		Usage: "Re-authenticates with the caller's own password and returns a step-up token (token, expiresAt 5 minutes ahead), reusable until it expires but bound to this server's session: after a fresh login of this server the token is refused with 401 'fresh step-up authentication is required', so run this again. " +
			"Pass it as stepUpToken to passkey.rename, passkey.delete, passkey.registration_begin, passkey.mfa_enable, passkey.mfa_disable and passkey.recovery_codes_regenerate. " +
			"A wrong password answers 401 'password is incorrect', and an account without a local password 400 (use passkey.step_up_begin instead). " +
			"Arcane allows 5 calls per minute per client IP (429 'rate limit exceeded'), and this server sends a call refused for a wrong password once, without renewing its session. " + sessionOnly,
		Aliases:        []string{"reauthenticate", "sudo mode"},
		RelatedActions: []string{ActionStepUpBegin, ActionMfaEnable, ActionDelete, ActionRename},
		// PasswordStepUp (passkey/handler.go:430-432 at v3.4.2) answers a
		// wrong password with this 401 after the session was accepted.
		// The route's other 401, 'fresh step-up authentication is
		// required' for a session Arcane no longer holds, still renews.
		ArgumentRefusals: []toolutil.ArgumentRefusal{{
			Detail: "password is incorrect",
			Hint:   "Arcane accepted this server's session and refused the password passed: it is not the present password of the account this server is logged in as. Ask the user for that password and repeat the call (Arcane allows 5 calls per minute per client IP, and this server sends such a refused call once, without renewing its session).",
		}},
		Params: map[string]toolutil.ParamNote{
			"password": {Description: "The caller's own account password (the account this server is logged in as)."},
		},
		Example:   map[string]any{"password": examplePassword},
		NextSteps: []string{"Pass the returned token as stepUpToken within 5 minutes, for example to `passkey.registration_begin` or `passkey.mfa_enable`."},
	},
	ActionStepUpBegin: {
		Usage: "Starts re-authentication with one of the caller's passkeys, the alternative to passkey.step_up_password. Needs at least one registered passkey (409 'no passkeys are registered' otherwise). " +
			"Returns transactionId (for passkey.step_up_finish), ceremonyId, expiresAt and options, the WebAuthn assertion options (valid 5 minutes) listing the caller's passkeys, for an authenticator to answer. " + sessionOnly,
		RelatedActions: []string{ActionStepUpFinish, ActionStepUpPassword},
		NextSteps:      []string{"Have one of the caller's passkeys answer the returned options within 5 minutes, then send its credential and the transactionId to `passkey.step_up_finish`."},
	},
	ActionStepUpFinish: {
		Usage: "Completes passkey re-authentication: transactionId from passkey.step_up_begin (same session) and credential, the authenticator's WebAuthn assertion as a JSON object. " +
			"Returns the step-up token (token, expiresAt) to pass as stepUpToken to passkey management and MFA actions. It is reusable until it expires, which is 5 minutes after passkey.step_up_begin, not after this call. " +
			"A refused assertion spends the attempt (400 'invalid or expired passkey authentication attempt'), so start again with passkey.step_up_begin. " + sessionOnly,
		RelatedActions: []string{ActionStepUpBegin, ActionRename, ActionDelete, ActionMfaEnable},
		Params: map[string]toolutil.ParamNote{
			"transactionId": {Description: "Transaction ID that `passkey.step_up_begin` returned, from the same session, within 5 minutes.", Example: exampleTransactionID},
			"credential":    {Description: assertionNote},
		},
		Example:   map[string]any{"transactionId": exampleTransactionID, "credential": exampleAssertion},
		NextSteps: []string{"Pass the returned token as stepUpToken before it expires, for example to `passkey.rename`, `passkey.delete` or `passkey.mfa_enable`."},
	},
	ActionMfaStatus: {
		Usage:          "Whether passkey MFA is on for the caller's own account (enabled), with passkeyCount and recoveryCodesRemaining (unused recovery codes, 0 while MFA is off). " + sessionOnly,
		RelatedActions: []string{ActionMfaEnable, ActionMfaDisable, ActionRecoveryCodesRegenerate, ActionCapabilities},
		NextSteps:      []string{"When recoveryCodesRemaining runs low, issue a fresh set with `passkey.recovery_codes_regenerate` (it takes a stepUpToken)."},
	},
	ActionMfaEnable: {
		Usage: "Turns on passkey MFA for the caller: from then on a password or OIDC login answers status mfa_required and is completed with passkey.mfa_finish or passkey.recovery_code_use, while a passkey login already counts as both factors. Sessions already open stay open. " +
			"Needs at least one registered passkey (409 'no passkeys are registered'), stepUpToken from passkey.step_up_password or passkey.step_up_finish, and MFA off (409 'passkey MFA is already enabled'). " +
			"Returns codes, 10 recovery codes shown only this once, so store them. A user left without passkey and codes needs the manager's `arcane admin reset-mfa` command. " +
			"Do not enable it on the account this server logs in with (ARCANE_USERNAME): its next fresh login would stop at mfa_required and fail. " + sessionOnly,
		Aliases:          []string{"enable 2fa", "turn on two-factor"},
		RelatedActions:   []string{ActionStepUpPassword, ActionRegistrationBegin, ActionMfaStatus, ActionRecoveryCodesRegenerate},
		ArgumentRefusals: []toolutil.ArgumentRefusal{stepUpRefused},
		Params: map[string]toolutil.ParamNote{
			"stepUpToken": {Description: stepUpTokenNote, Example: exampleStepUpToken},
		},
		Example:   map[string]any{"stepUpToken": exampleStepUpToken},
		NextSteps: []string{"Store the 10 recovery codes now, they are not shown again. `passkey.mfa_status` shows how many remain."},
	},
	ActionMfaDisable: {
		Usage: "Turns off passkey MFA for the caller, deletes all their recovery codes and revokes every other session of the account (this server's session stays). The passkeys stay registered. " +
			"Needs stepUpToken from passkey.step_up_password or passkey.step_up_finish. Refused with 409 'passkey MFA is not enabled' when MFA is off. " + sessionOnly,
		Aliases:          []string{"disable 2fa", "turn off two-factor"},
		RelatedActions:   []string{ActionStepUpPassword, ActionMfaStatus, ActionMfaEnable},
		ArgumentRefusals: []toolutil.ArgumentRefusal{stepUpRefused},
		Params: map[string]toolutil.ParamNote{
			"stepUpToken": {Description: stepUpTokenNote, Example: exampleStepUpToken},
		},
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "Besides turning MFA off, this deletes every recovery code of the account and signs it out of all its other sessions at once (this server's own session stays).",
		},
		Example:     map[string]any{"stepUpToken": exampleStepUpToken},
		NoNextSteps: "The answer is only a confirmation message: MFA is off and the recovery codes are gone.",
	},
	ActionRecoveryCodesRegenerate: {
		Usage: "Replaces all of the caller's MFA recovery codes with 10 new ones (codes), returned only this once. Every earlier code, used or not, is deleted. " +
			"Only while passkey MFA is on (409 'passkey MFA is not enabled' otherwise). Needs stepUpToken from passkey.step_up_password or passkey.step_up_finish. " + sessionOnly,
		Aliases:          []string{"new backup codes"},
		RelatedActions:   []string{ActionMfaStatus, ActionStepUpPassword, ActionRecoveryCodeUse},
		ArgumentRefusals: []toolutil.ArgumentRefusal{stepUpRefused},
		Params: map[string]toolutil.ParamNote{
			"stepUpToken": {Description: stepUpTokenNote, Example: exampleStepUpToken},
		},
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "Every recovery code issued before stops working at once, and the 10 new ones are shown only in this answer.",
		},
		Example:   map[string]any{"stepUpToken": exampleStepUpToken},
		NextSteps: []string{"Store the new codes now, the old ones no longer work. `passkey.mfa_status` shows how many remain."},
	},
	ActionMfaBegin: {
		Usage: "Second step of a login that answered status mfa_required (auth.login): auth.login already returns mfa.options, so call this only for a fresh challenge, for example after a refused passkey.mfa_finish. " +
			"Pass mfa.transactionId to get new WebAuthn assertion options (transactionId, method passkey, options, expiresAt), which invalidates the earlier options of that transaction. " +
			"Answer them with the user's passkey and call passkey.mfa_finish, or use passkey.recovery_code_use instead. Needs no credentials. " +
			"The transaction expires 5 minutes after the login, after which this answers 400 'invalid or expired passkey authentication attempt'. Arcane allows 5 calls per minute per client IP (429).",
		RelatedActions: []string{actionAuthLogin, ActionMfaFinish, ActionRecoveryCodeUse},
		Params: map[string]toolutil.ParamNote{
			"transactionId": {Description: "The login's MFA transaction ID, mfa.transactionId in the answer of `auth.login` that said mfa_required. It expires 5 minutes after the login.", Example: exampleTransactionID},
		},
		Example:   map[string]any{"transactionId": exampleTransactionID},
		NextSteps: []string{"Have the user's passkey answer the new options, then call `passkey.mfa_finish` with the same transactionId, or `passkey.recovery_code_use` without the passkey."},
	},
	ActionMfaFinish: {
		Usage: "Completes an mfa_required login: transactionId from auth.login (mfa.transactionId) and credential, the passkey's WebAuthn assertion to the latest options (mfa.options from auth.login, or from passkey.mfa_begin if it was called). " +
			"Returns status authenticated with token, refreshToken, expiresAt and user. The tokens are only returned, this server keeps its own credentials. " +
			"A refused assertion spends those options (400 'invalid or expired passkey authentication attempt'): get new ones with passkey.mfa_begin, the transaction stays usable until it expires. Since Arcane v3.3.0 an account disabled after the password step fails with 403 'user account is disabled'. Arcane allows 5 calls per minute per client IP (429).",
		RelatedActions: []string{ActionMfaBegin, ActionRecoveryCodeUse, actionAuthLogin, actionAuthRefresh},
		Params: map[string]toolutil.ParamNote{
			"transactionId": {Description: "The login's MFA transaction ID, mfa.transactionId in the answer of `auth.login` that said mfa_required.", Example: exampleTransactionID},
			"credential":    {Description: "The passkey's answer to the latest MFA options (mfa.options from `auth.login`, or the options of `passkey.mfa_begin` if it was called), serialized as for any assertion: id, rawId, type public-key and response with clientDataJSON, authenticatorData, signature and userHandle, in base64url."},
		},
		Example:   map[string]any{"transactionId": exampleTransactionID, "credential": exampleAssertion},
		NextSteps: []string{"The returned token and refreshToken belong to the user who logged in. Renew them with `auth.refresh`, this server keeps its own credentials."},
	},
	ActionRecoveryCodeUse: {
		Usage: "Completes an mfa_required login without the passkey: transactionId from auth.login (mfa.transactionId) and one unused recovery code (dashes and case are ignored). Each code works once. " +
			"Returns status authenticated with token, refreshToken, expiresAt and user. A wrong or used code answers 401 'invalid recovery code' and leaves the transaction usable. Since Arcane v3.3.0 an account disabled after the password step fails with 403 'user account is disabled'. " +
			"Rate-limited to 5 attempts per minute per client IP (429).",
		Aliases:        []string{"backup code"},
		RelatedActions: []string{actionAuthLogin, ActionMfaBegin, ActionRecoveryCodesRegenerate, ActionMfaStatus},
		Params: map[string]toolutil.ParamNote{
			"transactionId": {Description: "The login's MFA transaction ID, mfa.transactionId in the answer of `auth.login` that said mfa_required.", Example: exampleTransactionID},
			"code":          {Description: "One unused recovery code from `passkey.mfa_enable` or `passkey.recovery_codes_regenerate`: 26 letters and digits in groups of four. Dashes, spaces around it and letter case do not matter, and each code works once.", Example: exampleRecoveryCode},
		},
		Example:   map[string]any{"transactionId": exampleTransactionID, "code": exampleRecoveryCode},
		NextSteps: []string{"One code is spent: `passkey.mfa_status` shows how many remain, and `passkey.recovery_codes_regenerate` issues a fresh set."},
	},
	ActionLoginAvailability: {
		Usage: "Public check (no credentials) whether any passkey is registered on this Arcane instance's WebAuthn domain (the host of its APP_URL), i.e. whether a passkey login can work at all. It does not say which user, and it is not rate-limited. " +
			"It is also false (not an error) when Arcane's APP_URL is invalid, in which case every other passkey action fails with 500 'passkey service is unavailable'.",
		RelatedActions: []string{ActionLoginBegin},
		NextSteps:      []string{"When available is true, a passkey login starts with `passkey.login_begin`."},
	},
	ActionLoginBegin: {
		Usage: "Starts a username-less (discoverable) passkey login. Needs no credentials. Returns ceremonyId, expiresAt and WebAuthn assertion options (valid 5 minutes, single use, with user verification required) for an authenticator to answer. " +
			"Send the result to passkey.login_finish, or to passkey.mobile_login_finish for the mobile-app flow. For password login use auth.login. " +
			"Arcane allows 5 calls per minute per client IP on this route, and as many on each of the other public passkey login and MFA routes (429 'rate limit exceeded').",
		RelatedActions: []string{ActionLoginFinish, ActionMobileLoginFinish, ActionLoginAvailability, actionAuthLogin},
		NextSteps:      []string{"Have a passkey answer the returned options within 5 minutes, then send its credential and the ceremonyId to `passkey.login_finish` (or `passkey.mobile_login_finish` for the mobile app)."},
	},
	ActionLoginFinish: {
		Usage: "Completes a passkey login: ceremonyId from passkey.login_begin and credential, the authenticator's WebAuthn assertion as a JSON object. " +
			"Returns status authenticated with token, refreshToken, expiresAt and the user the passkey belongs to. A passkey login counts as both factors, so it never stops at mfa_required. The tokens are only returned, this server keeps its own credentials. " +
			"The ceremony is spent even when the assertion is refused (400 'invalid or expired passkey authentication attempt'), and a disabled account fails with 403 'user account is disabled' (500 'authentication failed' before Arcane v3.3.0). Arcane allows 5 calls per minute per client IP (429).",
		RelatedActions: []string{ActionLoginBegin, actionAuthRefresh},
		Params: map[string]toolutil.ParamNote{
			"ceremonyId": {Description: "Ceremony ID that `passkey.login_begin` returned. Single use, within 5 minutes.", Example: exampleCeremonyID},
			"credential": {Description: assertionNote},
			"name":       {Description: "Not read by the login: Arcane's request body is shared with `passkey.registration_finish`, where it names a new passkey. Leave it out."},
		},
		Example:   map[string]any{"ceremonyId": exampleCeremonyID, "credential": exampleAssertion},
		NextSteps: []string{"The returned token and refreshToken belong to the user who logged in. Renew them with `auth.refresh`, this server keeps its own credentials."},
	},
	ActionMobileLoginFinish: {
		Usage: "Browser half of the mobile-app passkey login: ceremonyId from passkey.login_begin, credential (the WebAuthn assertion) and codeChallenge, the 43-character base64url SHA-256 of the app's PKCE code verifier. " +
			"Issues no tokens and opens no session. Returns a one-time transactionId and its expiresAt (5 minutes) that the app redeems with passkey.mobile_login_exchange. " +
			"A malformed codeChallenge or a refused assertion answers 400 'invalid or expired passkey authentication attempt'. Arcane allows 5 calls per minute per client IP (429).",
		RelatedActions: []string{ActionLoginBegin, ActionMobileLoginExchange},
		Params: map[string]toolutil.ParamNote{
			"ceremonyId":    {Description: "Ceremony ID that `passkey.login_begin` returned. Single use, within 5 minutes.", Example: exampleCeremonyID},
			"credential":    {Description: assertionNote},
			"codeChallenge": {Description: "The app's PKCE code challenge: the unpadded base64url SHA-256 of its code verifier, 43 characters.", Example: exampleCodeChallenge},
		},
		Example:   map[string]any{"ceremonyId": exampleCeremonyID, "credential": exampleAssertion, "codeChallenge": exampleCodeChallenge},
		NextSteps: []string{"Hand the returned transactionId to the app, which redeems it with its code verifier through `passkey.mobile_login_exchange` within 5 minutes."},
	},
	ActionMobileLoginExchange: {
		Usage: "App half of the mobile passkey login: transactionId from passkey.mobile_login_finish and codeVerifier, the PKCE verifier (exactly 32 random bytes, unpadded base64url, 43 characters) whose SHA-256 was sent as codeChallenge. " +
			"Single use. Returns status authenticated with token, refreshToken, expiresAt and user (no cookie). " +
			"A wrong verifier answers 400 'invalid or expired passkey authentication attempt' and leaves the transaction usable until it expires. Arcane allows 5 calls per minute per client IP (429).",
		RelatedActions: []string{ActionMobileLoginFinish, actionAuthRefresh},
		Params: map[string]toolutil.ParamNote{
			"transactionId": {Description: "One-time transaction ID that `passkey.mobile_login_finish` returned, valid 5 minutes.", Example: exampleTransactionID},
			"codeVerifier":  {Description: "The app's PKCE code verifier: 32 random bytes as unpadded base64url, 43 characters, whose SHA-256 was sent as codeChallenge.", Example: exampleCodeVerifier},
		},
		Example:   map[string]any{"transactionId": exampleTransactionID, "codeVerifier": exampleCodeVerifier},
		NextSteps: []string{"The returned token and refreshToken belong to the user who logged in. Renew them with `auth.refresh`."},
	},
}

// Specs returns the passkey domain's catalog actions.
func Specs() []toolutil.ActionSpec {
	return overlay.MustApply(generatedSpecs())
}
