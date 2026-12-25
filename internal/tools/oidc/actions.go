// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package oidc

import "github.com/jmrplens/arcane-mcp/v3/internal/toolutil"

// The notes below describe Arcane v3.2.1 (backend/ in the release tree):
// routes in internal/oidc/module.go:28-123 (the six login routes public,
// the four mapping routes behind RequireGlobalAdmin), handlers in
// internal/oidc/handler.go, the login flows in internal/oidc/service.go,
// the local user's reconciliation in internal/auth/service.go:380-590 and
// the mappings in internal/role/service.go:500-512 and :865-1022, which
// the LDAP sync applies too (internal/ldap/service.go:185, :556). The rate
// limits are set in internal/bootstrap/manager_bootstrap.go:176-198.

// Example values the examples share. Each has the shape Arcane v3.2.1
// issues or accepts and is none of a real instance:
//   - exampleState is kit.RandomString(32) (32 base64url characters,
//     internal/oidc/service.go:206 GenerateAuthURL), and exampleStateCookie
//     the oidc_state cookie built from it (:221-239): the unpadded base64url
//     of the JSON OidcState (created_at, state, nonce, code_verifier of 128
//     characters), a dot, and the unpadded base64url of its HMAC-SHA256
//     under the instance's browser session key, here computed with a key
//     of no instance, so Arcane refuses it.
//   - exampleAuthCode stands for the authorization code of RFC 6749 section
//     4.1.2, and exampleDeviceCode is the device_code of RFC 8628 section
//     3.2: both are opaque strings the provider issues.
//   - exampleMobileRedirectURI is the default entry of Arcane's mobile
//     redirect allowlist (setting oidcMobileRedirectUris,
//     internal/settings/model.go:190).
//   - exampleMappingID and exampleEnvironmentID are random version 4 UUIDs
//     (uuid.New in database.BaseModel and the environment service).
//   - exampleRoleID is the ID of a built-in role (backend/pkg/authz/permissions.go).
const (
	exampleMobileRedirectURI = "arcane-mobile://oidc-callback"
	exampleState             = "D-qNZ0cdmN4gCmsAYQdqLwcWLhuEzkDT"
	exampleStateCookie       = "eyJjcmVhdGVkX2F0IjoiMjAyNi0xMS0xMFQwOToxNDowMy41MTI4NzQyMTFaIiwic3RhdGUiOiJELXFOWjBjZG1ONGdDbXNBWVFkcUx3Y1dMaHVFemtEVCIsIm5vbmNlIjoibHRrdmlJT0g4bjVRbmxVRng3c1doQjRqWmdaSTh4VzUiLCJjb2RlX3ZlcmlmaWVyIjoiT3FCaERNMlBEaGpTdVRrSjJtUzdESXBIRWU0dnpQdHl5SVdTc1EzbnYzT2Z4MlRsQmhvMGxVVEdzc2M2dkFtajduMm9NZkZHakdpTXNGcUZXYWk4MXBSZTVHV1ZnQ3ZhdTlIczU5bklDWXo4TFBKcDdidDVlLWZvXy0yd2MzMlYifQ.6oo8ZRY6kI6ZaphhHv3GjP6IY8F3cn1X1riQ2Wjk5DY"
	exampleAuthCode          = "example-authorization-code"
	exampleDeviceCode        = "GmRhmhcxhwAzkoEqiMEg_DnyEysNkuNhszIySk9eS"
	exampleMappingID         = "7fd3870f-844a-45fc-8297-2a32733a9d9c"
	exampleEnvironmentID     = "e39bfd8e-0e4f-4bde-a2c7-06f6a091c88e"
	exampleRoleID            = "role_deployer"
	exampleClaimValue        = "docker-deployers"
)

// actionRoleList lists the roles a mapping can grant.
const actionRoleList = "role.list"

// Notes more than one action shares.
const (
	mobileRedirectNote = "Redirect URI of a native app (a custom scheme such as arcane-mobile://oidc-callback), sent to the provider as the OAuth redirect_uri instead of the instance's /auth/oidc/callback. It must equal an entry of the comma-separated allowlist in the oidcMobileRedirectUris setting (`settings.authentication_get`, env ARCANE_OIDC_MOBILE_REDIRECT_URIS, default arcane-mobile://oidc-callback), or Arcane answers 400. Leave it out for a browser login."
	claimValueNote     = "Group name compared exactly, case included, with each entry of the user's groups claim (the claim the oidcGroupsClaim setting names, default groups) at every OIDC login, and with each LDAP group name at every LDAP sync. Arcane trims surrounding spaces and refuses a blank value with 400."
	roleIDNote         = "ID of the role to grant, from `role.list`: a built-in role such as role_admin or role_viewer, or the UUID of a custom role. A role that does not exist is refused with 400."
	mappingIDNote      = "ID of the mapping, from `oidc.role_mapping_list` or the answer of `oidc.role_mapping_create`. An unknown ID answers 404, and a row with source env (from ARCANE_OIDC_ROLE_MAPPINGS) answers 409."
	// loginSyncNote is what a successful OIDC login does to the local user,
	// browser or device flow alike (auth/service.go:379-590 at Arcane
	// v3.3.1): found by the sub claim or created, optionally merged by
	// email, then its oidc role assignments and oidc group memberships
	// replaced. Since v3.3.0 (#5256) updateOidcUser copies the name and the
	// email of every login (canSyncOidcEmail: a verified email, or one
	// without an email_verified claim while oidcMergeAccounts is off).
	loginSyncNote     = "The user is found by the sub claim or created (username from preferred_username, else from the email), or, with the oidcMergeAccounts setting on, linked to the local account with the same email, which the provider must mark verified (403 otherwise, 409 when that account is linked to another subject). Since Arcane v3.3.0 each login also copies the provider's display name (name, else given and family name) and email to the user, the email only when the provider marks it verified or, with oidcMergeAccounts off, sends no email_verified claim. Each login replaces the user's OIDC role assignments from the role mappings (oidc.role_mapping_list) and its OIDC group memberships from the group mappings (group.idp_mapping_list), unless the change would leave no global admin, while assignments and members set by hand stay."
	sessionTokensStep = "When status is authenticated, token and refreshToken belong to the user who signed in, not to this server, which keeps its own credentials. Renew them with `auth.refresh`."
)

// overlay refines the generated declarations of the oidc domain: discovery
// hints, narrative, and handlers for actions with behavior of their own.
var overlay = toolutil.Overlay{
	ActionAuthUrl: {
		// GetOidcAuthUrl (handler.go:157-185), GenerateAuthURL
		// (service.go:189-240), the redirect_uri (:151-169 and
		// pkg/httpx/request.go:100-121), the cookie
		// (pkg/cookie/cookie_util.go:141-143).
		Usage:          "Public, no session needed. Refused with 400 while the oidcEnabled setting is off. Builds the provider's authorization URL with a fresh state, nonce and PKCE S256 challenge, from the provider's discovery document (the issuer URL) or from the authorization and token endpoints set in settings. A missing issuer URL, a failed discovery or a missing endpoint answers 500. The OAuth redirect_uri is mobileRedirectUri or the instance's /auth/oidc/callback, on the host this server reaches Arcane at (ARCANE_URL) with the scheme of Arcane's app URL, so the provider must accept that address. The answer holds authUrl and, under cookies.oidc_state, the login state Arcane signs with a key of its own, so it cannot be built by hand. Pass it to oidc.callback as oidcState within 10 minutes. Nothing is stored in Arcane.",
		RelatedActions: []string{ActionCallback, ActionConfig, "settings.authentication_update"},
		Params: map[string]toolutil.ParamNote{
			"redirectUri":       {Description: "Required by Arcane's schema and ignored by Arcane v3.3.1, which neither stores nor reads it: send an empty string. It is not the OAuth redirect_uri, which is the instance's /auth/oidc/callback or mobileRedirectUri.", EmptyInExample: "GetOidcAuthUrl (internal/oidc/handler.go:157-185 at Arcane v3.2.1) never reads Body.RedirectUri, and the login state it signs holds only state, nonce, code verifier and time"},
			"mobileRedirectUri": {Description: mobileRedirectNote, Example: exampleMobileRedirectURI},
		},
		Example:   map[string]any{"redirectUri": ""},
		NextSteps: []string{"Have the user open authUrl and sign in at the provider, then within 10 minutes pass the code and state from the URL the provider redirects to, with cookies.oidc_state as oidcState, to `oidc.callback`. Without mobileRedirectUri that redirect lands on the instance's own web UI, which posts the code itself, fails for lack of the oidc_state cookie and moves to /login after 3 seconds, so ask the user for the full URL from the browser history: the code is still unused, because Arcane checks the cookie and state before it redeems the code."},
	},
	ActionCallback: {
		// HandleOidcCallback (handler.go:187-273), HandleCallback
		// (service.go:323-374), verifyIDToken (:376-430), the user and its
		// assignments (auth/service.go:380-590), CompleteLogin (:304-347).
		Usage:          "Public, no session needed, rate limited to 5 calls a minute per client IP (429 past that). Completes a browser authorization-code login: pass the code and state from the provider's redirect and, as oidcState, cookies.oidc_state from the oidc.auth_url call that started it. Arcane checks the state's signature, that state matches and is under 10 minutes old, redeems the code with the PKCE verifier and checks the ID token's signature, issuer, audience and nonce (a provider that sends none must serve the claims at its userinfo endpoint): each failure answers 400 (OIDC callback failed). " + loginSyncNote + " Returns status authenticated with token, refreshToken, expiresAt and user, or status mfa_required with a passkey challenge under mfa. Since Arcane v3.3.0 a disabled user gets 403 user account is disabled before anything of the account changes (500 after the reconciliation before).",
		RelatedActions: []string{ActionAuthUrl, ActionRoleMappingList, "group.idp_mapping_list"},
		Params: map[string]toolutil.ParamNote{
			"code":              {Description: "Authorization code the provider issued, the code query parameter of the URL it redirected the browser to after the login that `oidc.auth_url` started. Single use at the provider.", Example: exampleAuthCode},
			"state":             {Description: "The state query parameter of the same redirect URL. It must equal the state signed inside oidcState, or Arcane answers 400 (state parameter mismatch).", Example: exampleState},
			"oidcState":         {Description: "Value of cookies.oidc_state in the answer of `oidc.auth_url` for this login, sent back as the oidc_state cookie. Arcane signs it with a key of its own, so only the value it issued works: without it Arcane answers 400 (Missing or invalid OIDC state cookie), and an altered one 400 (state signature is invalid). It expires 10 minutes after `oidc.auth_url`.", Example: exampleStateCookie},
			"mobileRedirectUri": {Description: "The same mobileRedirectUri given to `oidc.auth_url`, because the provider requires the redirect_uri of the code exchange to match. Checked against the same allowlist (setting oidcMobileRedirectUris). Leave it out when `oidc.auth_url` had none: Arcane then also sets the browser session cookies, which this server returns under cookies.", Example: exampleMobileRedirectURI},
		},
		Example: map[string]any{"code": exampleAuthCode, "state": exampleState, "oidcState": exampleStateCookie},
		NextSteps: []string{
			"When status is mfa_required, answer mfa.options with the user's passkey and send the credential with mfa.transactionId to `passkey.mfa_finish`, or a recovery code to `passkey.recovery_code_use`, before mfa.expiresAt (5 minutes).",
			sessionTokensStep,
		},
	},
	ActionConfig: {
		// GetOidcConfig (handler.go:132-155, auth/service.go:215-234).
		Usage:          "Public, no session needed. Returns the client side of the OIDC settings: clientId, issuerUrl, redirectUri (the instance's /auth/oidc/callback, on the host this server reaches Arcane at with the scheme of Arcane's app URL), the authorization, token, userinfo and device authorization endpoints set in settings (empty when the discovery document provides them) and scopes, never the client secret. Fails with 400 (OIDC authentication is disabled) while the oidcEnabled setting is off or neither a client ID nor an issuer URL is set. settings.authentication_get shows every OIDC setting and which ones an environment variable locks, settings.authentication_update changes them.",
		RelatedActions: []string{ActionStatus, ActionAuthUrl, "settings.authentication_get", "settings.authentication_update"},
		NextSteps:      []string{"To sign a user in through a browser, call `oidc.auth_url`. Without a browser redirect, use `oidc.device_auth_start`, which needs deviceAuthorizationEndpoint here or a device_authorization_endpoint in the provider's discovery document."},
	},
	ActionDeviceAuthStart: {
		// InitiateDeviceAuth (handler.go:275-289, service.go:553-631).
		Usage:          "Public, no session needed, rate limited to 30 calls a minute per client IP. Refused with 400 while the oidcEnabled setting is off. Starts an RFC 8628 device login at the oidcDeviceAuthorizationEndpoint setting or the device_authorization_endpoint of the provider's discovery document, sending the client ID, the client secret when one is set, and the scopes. Any failure, the provider's own error included, answers 500 (Failed to generate OIDC auth URL). Returns deviceCode, userCode, verificationUri, verificationUriComplete when the provider gives one, expiresIn and interval.",
		RelatedActions: []string{ActionDeviceTokenExchange, ActionConfig},
		NextSteps:      []string{"Show the user userCode and verificationUri (or verificationUriComplete), then call `oidc.device_token_exchange` with deviceCode every interval seconds (Arcane fills 5 when the provider gives none) until it succeeds or expiresIn seconds pass, waiting 5 seconds longer after each slow_down."},
	},
	ActionDeviceTokenExchange: {
		// ExchangeDeviceToken (handler.go:291-354, service.go:633-716).
		Usage:          "Public, no session needed, rate limited to 30 calls a minute per client IP. Polls the provider's token endpoint with deviceCode from oidc.device_auth_start. The provider's authorization_pending and slow_down answer 400 (wait and retry), expired_token 400 (start again), access_denied 403, and any other failure 400 (OIDC callback failed), a disabled OIDC included. Once the user approved, Arcane checks the ID token's signature, issuer and audience (no nonce in this flow). " + loginSyncNote + " Returns status authenticated with token, refreshToken, expiresAt and user. A user with passkey MFA gets 403 mfa_required, as the device flow cannot ask for the passkey: such a user signs in through oidc.auth_url instead. Since Arcane v3.3.0 a disabled user gets 403 user account is disabled before anything of the account changes (500 before).",
		RelatedActions: []string{ActionDeviceAuthStart, "api_key.my_create"},
		Params: map[string]toolutil.ParamNote{
			"deviceCode": {Description: "The deviceCode in the answer of `oidc.device_auth_start`, the provider's opaque device_code. Reuse the same value on every poll until it succeeds or the provider answers expired_token. An empty one is refused with 400.", Example: exampleDeviceCode},
		},
		Example:   map[string]any{"deviceCode": exampleDeviceCode},
		NextSteps: []string{sessionTokensStep},
	},
	ActionRoleMappingCreate: {
		// CreateOidcRoleMapping (handler.go:373-385, role/service.go:877-906).
		Usage:          "Global admin only. Maps a group claim value to roleId (from role.list), optionally only in environmentId (from environment.list), otherwise on every environment. Arcane refuses a blank claimValue or roleId and an unknown role or environment with 400, and keeps duplicates. The mapping is created with source manual and applies from each user's next login, not to anyone already signed in: an OIDC login whose groups claim holds claimValue gives the user the role as an assignment with source oidc, and the next LDAP sync gives it, with source ldap, to every synced user in an LDAP group of that name.",
		RelatedActions: []string{ActionRoleMappingList, ActionRoleMappingUpdate, actionRoleList, "environment.list", "group.idp_mapping_create"},
		Params: map[string]toolutil.ParamNote{
			"claimValue":    {Description: claimValueNote, Example: exampleClaimValue},
			"roleId":        {Description: roleIDNote, Example: exampleRoleID},
			"environmentId": {Description: "ID of the environment the grant is limited to, from `environment.list`. Leave it out for a grant on every environment. An ID of no environment, the empty string included, is refused with 400. Deleting the environment deletes the mapping.", Example: exampleEnvironmentID},
		},
		Example:   map[string]any{"claimValue": exampleClaimValue, "roleId": exampleRoleID, "environmentId": exampleEnvironmentID},
		NextSteps: []string{"Users already signed in get the role only at their next OIDC login or LDAP sync. To grant it to one user now, use `role.user_assignments_set`: it replaces that user's whole set of manual assignments (read them first with `role.user_assignments_get`), and OIDC logins never remove a manual one."},
	},
	ActionRoleMappingDelete: {
		// DeleteOidcRoleMapping (handler.go:416-430, role/service.go:908-966).
		Usage:          "Global admin only. id from oidc.role_mapping_list. Rows with source env (declared by ARCANE_OIDC_ROLE_MAPPINGS) are read-only and answer 409, an unknown id 404. Role assignments users already received stay until their next OIDC login or LDAP sync replaces them.",
		RelatedActions: []string{ActionRoleMappingList, "role.user_assignments_get"},
		ConfirmNote:    &toolutil.ConfirmNote{Text: "The mapping is deleted at once and stops granting its role. Users keep the role it gave them until their next OIDC login or the next LDAP sync replaces their assignments, and then lose it unless another mapping grants it."},
		Params: map[string]toolutil.ParamNote{
			"id": {Description: mappingIDNote, Example: exampleMappingID},
		},
		Example:   map[string]any{"id": exampleMappingID},
		NextSteps: []string{"Users keep the role this mapping gave them until their next OIDC login or LDAP sync. `role.user_assignments_get` shows a user's assignments, those from OIDC with source oidc and those from LDAP with source ldap."},
	},
	ActionRoleMappingList: {
		// ListOidcRoleMappings (handler.go:356-371, role/service.go:865-871).
		Title:          "List OIDC group-to-role mappings",
		Usage:          "Global admin only. Every mapping, sorted by claimValue then roleId, each with id, claimValue, roleId, environmentId when it is limited to one environment, and source: manual (created here, editable) or env (declared by ARCANE_OIDC_ROLE_MAPPINGS, read-only). OIDC logins and LDAP syncs both apply them.",
		Aliases:        []string{"oidc group mappings", "sso group role mapping"},
		RelatedActions: []string{ActionRoleMappingCreate, ActionRoleMappingUpdate, ActionRoleMappingDelete, actionRoleList, "group.idp_mapping_list"},
		NextSteps:      []string{"Pass the id of a row with source manual to `oidc.role_mapping_update` or `oidc.role_mapping_delete`. Rows with source env change only by setting ARCANE_OIDC_ROLE_MAPPINGS to a new JSON array ([] removes them all) and restarting Arcane. An unset or empty variable leaves them as they are."},
	},
	ActionRoleMappingUpdate: {
		// UpdateOidcRoleMapping (handler.go:387-414: SubmittedFields keeps
		// what the body leaves out), role/service.go:922-953.
		Usage:          "Global admin only. id from oidc.role_mapping_list. Changes only the fields passed: claimValue, roleId, and environmentId, where null makes the mapping global. A blank claimValue or roleId and an unknown role or environment answer 400, a row with source env 409, an unknown id 404. Takes effect at each user's next OIDC login or LDAP sync.",
		RelatedActions: []string{ActionRoleMappingList, actionRoleList, "environment.list"},
		InputSchema:    updateInputSchema,
		Params: map[string]toolutil.ParamNote{
			"id":            {Description: mappingIDNote, Example: exampleMappingID},
			"claimValue":    {Description: claimValueNote + " Left out, the current one stays.", Example: exampleClaimValue},
			"roleId":        {Description: roleIDNote + " Left out, the current one stays.", Example: exampleRoleID},
			"environmentId": {Description: "ID of the environment the grant is limited to, from `environment.list`. Left out, the current scope stays. null makes the mapping global. An ID of no environment, the empty string included, is refused with 400.", Example: exampleEnvironmentID},
		},
		Example:   map[string]any{"id": exampleMappingID, "roleId": exampleRoleID, "environmentId": nil},
		NextSteps: []string{"Users keep the role the old mapping gave them until their next OIDC login or LDAP sync replaces it. `role.user_assignments_get` shows a user's current assignments."},
	},
	ActionStatus: {
		// GetOidcStatus (handler.go:121-130, auth/service.go:202-209).
		Usage:          "Public, no session needed. Returns what the login page shows: mergeAccounts (the oidcMergeAccounts setting), and providerName and providerLogoUrl when they are set. It does not say whether OIDC is on: oidc.config fails with 400 while it is off, and settings.authentication_get shows oidcEnabled.",
		RelatedActions: []string{ActionConfig, "settings.authentication_get"},
		NextSteps:      []string{"Whether OIDC is usable now shows in `oidc.config`, which fails with 400 while it is off. `settings.authentication_get` shows every OIDC setting, and an environment variable's lock on any of them."},
	},
}

// updateInputSchema is oidc.role_mapping_update's input, the generated one
// with null allowed for environmentId. UpdateOidcRoleMapping (Arcane v3.2.1
// internal/oidc/handler.go:387-414) keeps a field only when the body leaves
// it out (types.SubmittedBody), so a null environmentId makes the mapping
// global, as the web UI sends it when its form clears the environment
// (role-mappings-tab.svelte:54-56), while Arcane's schema types it as a
// plain string, which refused null here and left no way to make a scoped
// mapping global but deleting it. claimValue and roleId stay strings: Arcane
// refuses a null one as blank. Everything else is the operation's schema as
// openapi.Parse derives it, so the catalog's input parity check excuses
// only that type. The generic executor still sends the call (bindings of
// update-oidc-role-mapping, a null body field included).
var updateInputSchema = map[string]any{
	"type":                 "object",
	"additionalProperties": false,
	"required":             []any{"id"},
	"properties": map[string]any{
		"id":            map[string]any{"type": "string"},
		"claimValue":    map[string]any{"type": "string"},
		"roleId":        map[string]any{"type": "string"},
		"environmentId": map[string]any{"type": []any{"string", "null"}},
	},
}

// Specs returns the oidc domain's catalog actions.
func Specs() []toolutil.ActionSpec {
	return overlay.MustApply(generatedSpecs())
}
