// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package federatedcredential

import (
	"net/http"
	"net/url"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// TokenExchangeInput is the input of federated_credential.token_exchange
// (RFC 8693).
type TokenExchangeInput struct {
	SubjectToken       string `json:"subjectToken" jsonschema:"The workload identity token (an OIDC JWT issued by a CI provider or cloud) to exchange."`
	SubjectTokenType   string `json:"subjectTokenType,omitempty" jsonschema:"Type of the subject token. Defaults to urn:ietf:params:oauth:token-type:jwt."`
	GrantType          string `json:"grantType,omitempty" jsonschema:"Defaults to urn:ietf:params:oauth:grant-type:token-exchange."`
	Audience           string `json:"audience,omitempty" jsonschema:"Requested audience, when the trust rule requires one."`
	Scope              string `json:"scope,omitempty" jsonschema:"Requested scope."`
	RequestedTokenType string `json:"requestedTokenType,omitempty" jsonschema:"Requested token type."`
}

// Example values the examples share. Each has the shape Arcane v3.2.1
// issues or accepts and is none of a real instance: trust rule and
// environment IDs are version 4 UUIDs (database.BaseModel uses uuid.New;
// the rule's repeats one digit, so that it reads as an example),
// role_deployer is the fixed ID of a built-in role
// (backend/pkg/authz/permissions.go), the issuer is a self-hosted GitLab
// under example.com with a subject in GitLab's project_path claim format,
// and the subject token is a JWT whose header and claims decode to that
// issuer, audience and subject. Its signature is 256 zero bytes, the run of
// A at its end, so anybody sees that no key signed it.
//
//nolint:gosec // G101: example values, not credentials
const (
	exampleCredentialID   = "22222222-2222-4222-8222-222222222222"
	exampleEnvironmentID  = "b7994ac5-867b-4de3-b229-17f4cea56862"
	exampleRoleID         = "role_deployer"
	exampleCredentialName = "GitLab deploy pipeline"
	exampleDescription    = "Deploys from the main branch of platform/deploy"
	exampleIssuerURL      = "https://gitlab.example.com"
	exampleAudience       = "https://arcane.example.com"
	exampleSubjectGlob    = "project_path:platform/deploy:ref_type:branch:ref:*"
	exampleExpiresAt      = "2027-06-30T23:59:59Z"
	exampleSubjectToken   = "eyJhbGciOiJSUzI1NiIsImtpZCI6ImNpLXNpZ25pbmcta2V5LTEiLCJ0eXAiOiJKV1QifQ.eyJpc3MiOiJodHRwczovL2dpdGxhYi5leGFtcGxlLmNvbSIsImF1ZCI6Imh0dHBzOi8vYXJjYW5lLmV4YW1wbGUuY29tIiwic3ViIjoicHJvamVjdF9wYXRoOnBsYXRmb3JtL2RlcGxveTpyZWZfdHlwZTpicmFuY2g6cmVmOm1haW4iLCJqdGkiOiI2ZjFkMmM1NS0zYzFlLTRiOGEtOWYwZS03YTJiNGM5ZDFlMzMiLCJpYXQiOjE3OTMwMDAwMDAsIm5iZiI6MTc5MzAwMDAwMCwiZXhwIjoxNzkzMDAwMzAwfQ.AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
)

// Notes shared by create and update, which take the same trust rule
// fields (types/federated.go, normalized by
// backend/internal/federated/helpers.go normalizeFederatedCredential at
// Arcane v3.2.1).
const (
	issuerURLNote    = "HTTPS URL of the external OIDC issuer, the iss claim of the tokens to trust. Arcane stores it without a trailing slash and, since v3.1.0, also drops one from a token's iss before the lookup, so either spelling matches. Another scheme is refused with 400. Arcane does not contact the issuer when the rule is saved: it reads the issuer's OpenID discovery document (whose issuer must equal the token's iss exactly) and its signing keys at the first exchange, so a mistake shows only there, in the federated.exchange events of `event.list`: issuer_not_allowed when the token's iss is not issuerUrl (a typo), token_verification_failed when the issuer cannot be reached or its discovery document names another issuer."
	audiencesNote    = "Audiences the token's aud claim must contain at least one of, usually the value the CI job asks its provider to put in the token (for example the Arcane URL). Entries are trimmed, blank and repeated ones dropped, and at least one must remain (400 otherwise)."
	subjectClaimNote = "Claim of the token compared with subjectMatch, a dot-separated path for a nested claim (for example repository_owner, or a.b for the claim b inside the object a). Empty or left out means sub. A token that lacks the claim never matches."
	subjectMatchNote = "Value the subject claim must equal, case-sensitive (matchType exact), or a glob over the whole value (matchType glob: * matches any run of characters, ? one character, the rest is literal). Trimmed, and a blank one or a glob that is only * is refused with 400."
	matchTypeNote    = "How subjectMatch is compared: exact (the default when left out) or glob, which makes * and ? in subjectMatch wildcards."
	tokenTTLNote     = "Lifetime in seconds of each Arcane access token an exchange issues, 900 (15 minutes) when left out. There is no refresh token: the job exchanges a fresh OIDC token when it runs out."
	roleIDNote       = "ID of the role the rule's service user gets, from `role.list` (built-in roles have fixed IDs such as role_deployer). An unknown role answers 400 invalid federated credential, and a role granting a permission the caller lacks (in environmentId, when given) 403 permission denied. While a rule uses the role, `role.delete` refuses to delete it (409)."
)

// updateInputSchema is federated_credential.update's input, the generated
// one with null allowed where Arcane v3.2.1 takes it.
// UpdateFederatedCredential (backend/internal/federated/handler.go:101-126)
// passes the fields the body holds (types.SubmittedBody) to Update
// (service.go:223-308), which keeps a field only when the body leaves it
// out: a null expiresAt removes the expiry, a null description clears it and
// a null environmentId removes the scope (seen live on v3.2.1), as the web
// UI sends them (federated-credential-form-sheet.svelte), while the schema
// Arcane publishes types the three as plain strings, which refused null
// here and left no way to make a rule stop expiring. Everything else is the
// operation's schema as openapi.Parse derives it, so the catalog's input
// parity check excuses only the three types. The generic executor still
// sends the call (bindings of update-federated-credential, a null body
// field included).
var updateInputSchema = map[string]any{
	"type":                 "object",
	"additionalProperties": false,
	"required":             []any{"id"},
	"properties": map[string]any{
		"id":              map[string]any{"type": "string"},
		"name":            map[string]any{"type": "string", "minLength": 1.0, "maxLength": 255.0},
		"description":     map[string]any{"type": []any{"string", "null"}, "maxLength": 1000.0},
		"enabled":         map[string]any{"type": "boolean"},
		"issuerUrl":       map[string]any{"type": "string"},
		"audiences":       map[string]any{"type": []any{"array", "null"}, "items": map[string]any{"type": "string"}},
		"subjectClaim":    map[string]any{"type": "string"},
		"subjectMatch":    map[string]any{"type": "string"},
		"matchType":       map[string]any{"type": "string", "enum": []any{"exact", "glob"}},
		"roleId":          map[string]any{"type": "string"},
		"environmentId":   map[string]any{"type": []any{"string", "null"}},
		"tokenTtlSeconds": map[string]any{"type": "integer", "format": "int64", "minimum": 60.0, "maximum": 3600.0},
		"expiresAt":       map[string]any{"type": []any{"string", "null"}, "format": "date-time"},
	},
}

// overlay refines the generated declarations of the federated_credential
// domain.
var overlay = toolutil.Overlay{
	ActionCreate: {
		Usage: "Trusts tokens from an external OIDC issuer (a CI provider or cloud) as a keyless alternative to an API key for pipelines: a token whose iss is issuerUrl, whose aud holds one of audiences and whose subjectClaim (default sub) matches subjectMatch (matchType exact or glob) is exchanged by federated_credential.token_exchange for a short-lived Arcane token of a service user made for the rule (svc_federated_ and 32 hex digits), holding roleId in every environment or only in environmentId. " +
			"name, issuerUrl, audiences, subjectMatch and roleId are needed: one left out answers 400 invalid federated credential, as do a non-HTTPS issuerUrl, a glob that is only *, an unknown roleId, and an environmentId that names no environment. " +
			"enabled defaults to false, so pass enabled true for a rule that accepts exchanges at once. Needs federated:create (among the built-in roles only role_admin has it), and roleId must not grant a permission the caller lacks (403 permission denied). " +
			"Arcane does not contact the issuer here: an unreachable one is accepted, and only the exchange fails.",
		Aliases:        []string{"workload identity", "oidc trust for ci", "github actions login", "keyless ci access"},
		RelatedActions: []string{ActionTokenExchange, ActionList, "role.list", "role.create", "api_key.create"},
		Params: map[string]toolutil.ParamNote{
			"name":            {Description: "Display name of the trust rule, 1 to 255 characters after trimming (a blank one answers 422), matched by the search of `federated_credential.list`. Its service user is shown as Federated: followed by this name. Left out, the call answers 400.", Example: exampleCredentialName},
			"description":     {Description: "Free text shown with the rule, up to 1000 characters, trimmed, and matched by the search of `federated_credential.list`.", Example: exampleDescription},
			"enabled":         {Description: "Whether the rule accepts exchanges. Left out, false: the rule is saved but accepts no exchange until `federated_credential.update` sets enabled true."},
			"issuerUrl":       {Description: issuerURLNote, Example: exampleIssuerURL},
			"audiences":       {Description: audiencesNote, Example: []any{exampleAudience}},
			"subjectClaim":    {Description: subjectClaimNote},
			"subjectMatch":    {Description: subjectMatchNote, Example: exampleSubjectGlob},
			"matchType":       {Description: matchTypeNote},
			"roleId":          {Description: roleIDNote, Example: exampleRoleID},
			"environmentId":   {Description: "ID of an existing environment, from `environment.list` (0 is the local one): the role's permissions then apply in that environment only. Left out or empty, they apply in every environment. An ID that names no environment answers 400 invalid federated credential. Deleting that environment later deletes this rule and its service user too.", Example: exampleEnvironmentID},
			"tokenTtlSeconds": {Description: tokenTTLNote},
			"expiresAt":       {Description: "Date and time (RFC 3339) from which the rule stops matching, so exchanges fail (a time already past is accepted and the rule never matches). Tokens already issued run to their own expiry. Left out, the rule never expires.", Example: exampleExpiresAt},
		},
		Example: map[string]any{
			"name": exampleCredentialName, "enabled": true, "issuerUrl": exampleIssuerURL, "audiences": []any{exampleAudience},
			"subjectMatch": exampleSubjectGlob, "matchType": "glob", "roleId": exampleRoleID, "environmentId": exampleEnvironmentID,
		},
		NextSteps: []string{
			"The CI job then posts its OIDC token to Arcane's token endpoint, as `federated_credential.token_exchange` does, and uses the returned access_token as a Bearer token. Every refusal is a 400 with error invalid_request, invalid_grant or server_error and no reason: the reason (issuer_not_allowed, token_verification_failed for a bad signature, an unreachable issuer or an expired token, no_matching_credential, token_replay_rejected...) is in the federated.exchange events of `event.list`.",
			"A rule created without enabled true accepts no exchange until `federated_credential.update` sets enabled true.",
		},
	},
	ActionUpdate: {
		Usage: "Partial update of a trust rule (id from federated_credential.list): only the fields sent change, a field left out keeps its value. " +
			"The merged rule is checked as at create, so a blank subjectMatch or roleId, an empty audiences list, a non-HTTPS issuerUrl, an unknown roleId, an environmentId that names no environment or a glob that is only * answers 400, a blank name 422, and an unknown id 404. " +
			"null clears description, removes expiresAt (the rule then never expires) and removes the environmentId scope. Needs federated:update, and the rule's role, new or kept, must not grant a permission the caller lacks (403 permission denied). " +
			"enabled=false revokes every session the rule issued, so its tokens stop working at once, and asks for confirmation. A new roleId or environmentId replaces the service user's role assignment, which tokens already issued follow from their next request.",
		RelatedActions: []string{ActionGet, ActionList, ActionDelete},
		Params: map[string]toolutil.ParamNote{
			"id":              {Description: "ID of the trust rule to change, from `federated_credential.list` or the answer of `federated_credential.create`.", Example: exampleCredentialID},
			"name":            {Description: "New display name of the rule, 1 to 255 characters after trimming (a blank one answers 422). Left out, the name stays. The service user keeps the display name it got at creation."},
			"description":     {Description: "New description, up to 1000 characters, trimmed. Left out, it stays. An empty string or null clears it.", Example: exampleDescription},
			"enabled":         {Description: "false stops new exchanges and, when the rule was enabled, revokes every session it issued, so its tokens stop working at once (this call asks for confirmation). true allows exchanges again, and revoked tokens stay revoked. Left out, the state stays."},
			"issuerUrl":       {Description: issuerURLNote},
			"audiences":       {Description: "The complete new list, replacing the stored one. Left out, it stays, and null or an empty list answers 400. " + audiencesNote},
			"subjectClaim":    {Description: "Claim of the token compared with subjectMatch, a dot-separated path for a nested claim. An empty string resets it to sub, leaving it out keeps the current claim."},
			"subjectMatch":    {Description: subjectMatchNote + " Left out, it stays."},
			"matchType":       {Description: "New comparison for subjectMatch: exact, or glob, which makes * and ? in subjectMatch wildcards. Switching to glob is refused (400) while subjectMatch is only *."},
			"roleId":          {Description: roleIDNote + " A change (like one of environmentId) replaces the service user's role assignment, which tokens already issued follow from their next request.", Example: exampleRoleID},
			"environmentId":   {Description: "ID of an existing environment, from `environment.list`, to scope the role to (an ID that names no environment answers 400). An empty string or null removes the scope so the role applies in every environment, and leaving it out keeps the current one.", Example: exampleEnvironmentID},
			"tokenTtlSeconds": {Description: "Lifetime in seconds of the Arcane access tokens issued from now on. Tokens already issued keep their expiry. Left out, it stays."},
			"expiresAt":       {Description: "New date and time (RFC 3339) from which the rule stops matching. Left out, the current one stays, and null removes it so the rule never expires.", Example: exampleExpiresAt},
		},
		Example:     map[string]any{"id": exampleCredentialID, "audiences": []any{exampleAudience}, "expiresAt": exampleExpiresAt},
		InputSchema: updateInputSchema,
		// enabled false revokes every live session the rule issued
		// (service.go:264 and :273-280 at Arcane v3.2.1), which no later
		// call restores. The other fields only change values a later call
		// can set back: a new roleId re-creates the same assignment when
		// set back, and the audiences or subject only decide the next
		// exchanges. Absent, enabled keeps the rule's state, which revokes
		// nothing: Default true matches no destructive value (as
		// swarm_node.update's empty Default does).
		Destructive:     new(true),
		DestructiveWhen: []toolutil.DestructiveCondition{{Param: "enabled", Values: []any{false}, Default: true}},
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "enabled false revokes every session the rule issued: tokens already exchanged through it stop working at once, and enabling the rule again does not restore them.",
		},
		NoNextSteps: "The answer is the updated trust rule with the new values, and the call itself revokes sessions and re-assigns the role where needed.",
	},
	ActionList: {
		Usage:          "Returns the trust rules with id, name, description, enabled, issuerUrl, audiences, subjectClaim/subjectMatch/matchType, roleId and roleName, environmentId and environmentName, identityUserId and serviceUsername, tokenTtlSeconds, expiresAt and lastUsedAt, plus pagination. search matches name, description, issuerUrl or subjectMatch. Page with start/limit (default 20). Needs federated:list (role_admin, role_editor, role_no_shell_editor and role_viewer have it).",
		Aliases:        []string{"workload identity trust rules"},
		RelatedActions: []string{ActionGet, ActionCreate, ActionUpdate, ActionDelete},
		Params: map[string]toolutil.ParamNote{
			"search": {Description: "Text matched as a substring of name, description, issuerUrl or subjectMatch. Empty lists every rule."},
			"sort":   {Description: "Field to sort by: name, enabled, issuerUrl, createdAt, lastUsedAt or expiresAt. Any other value is ignored (the rules come in id order), but the Go spelling IssuerURL answers 500: use issuerUrl."},
		},
		Example:   map[string]any{"search": "gitlab.example.com", "sort": "lastUsedAt", "order": "desc"},
		NextSteps: []string{"Pass a rule's id to `federated_credential.update` to change it or pause it with enabled false, or to `federated_credential.delete` to remove it with its service user."},
	},
	ActionGet: {
		Usage:          "id from federated_credential.list. Returns one trust rule with its issuer, audiences, subject matching, roleId/roleName, environmentId/environmentName, the dedicated service user (identityUserId, serviceUsername, not listed by user.list), tokenTtlSeconds, expiresAt and lastUsedAt (written at most every 5 minutes). An unknown id answers 404. Needs federated:read.",
		RelatedActions: []string{ActionList, ActionUpdate},
		Params: map[string]toolutil.ParamNote{
			"id": {Description: "ID of the trust rule, from `federated_credential.list` or the answer of `federated_credential.create`.", Example: exampleCredentialID},
		},
		Example:   map[string]any{"id": exampleCredentialID},
		NextSteps: []string{"If lastUsedAt stays empty after a pipeline tried to exchange its token, read the federated.exchange events of `event.list` (type federated.exchange): their metadata gives the reason Arcane refused it."},
	},
	ActionDelete: {
		Usage:          "id from federated_credential.list. Removes the trust rule together with its svc_federated_ service user and that user's role assignment, so tokens already exchanged through it stop working and later exchanges fail unless another enabled rule for the same issuer matches. An unknown id answers 404. Needs federated:delete. To pause a rule instead, use federated_credential.update with enabled=false.",
		RelatedActions: []string{ActionList, ActionUpdate},
		Params: map[string]toolutil.ParamNote{
			"id": {Description: "ID of the trust rule to remove, from `federated_credential.list`.", Example: exampleCredentialID},
		},
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "The trust rule and its service user are deleted: every token already exchanged through it stops working at once, and pipelines that exchange tokens under it fail from then on unless another enabled rule matches.",
		},
		Example:     map[string]any{"id": exampleCredentialID},
		NoNextSteps: "The answer is only a confirmation message: the rule and its service user are gone and nothing carries over.",
	},
	ActionTokenExchange: {
		Title:       "Exchange a workload identity token",
		Description: "Exchange an external workload identity token (for example a CI job's OIDC token) for a short-lived Arcane access token, as allowed by a federated credential trust rule (RFC 8693 token exchange). Public endpoint: the subject token is the only credential",
		Usage: "Exchanges a CI or cloud OIDC token (subjectToken) for an Arcane access token of the matching trust rule's service user. " +
			"Arcane takes the enabled, unexpired rules whose issuerUrl is the token's iss (a trailing slash aside), verifies the signature with the issuer's published keys, and uses the oldest rule whose audiences and subject match. " +
			"Each subject token can be exchanged only once (replay guard on its jti, or on the whole token without one). Returns access_token (a Bearer token), token_type Bearer, expires_in (the rule's tokenTtlSeconds) and issued_token_type, with no refresh token. " +
			"Every refusal is a 400 with error invalid_request, invalid_grant or server_error and no reason: the reason is in event.list (type federated.exchange). audience and scope are not read. Rate-limited to 10 calls per minute per client IP (429 beyond).",
		RelatedActions: []string{ActionList, ActionCreate, "event.list"},
		Mutating:       new(true),
		Params: map[string]toolutil.ParamNote{
			"subjectToken":       {Description: "The workload's OIDC JWT, unexpired and signed by the issuer of an enabled trust rule (see `federated_credential.list`) whose audiences and subject match it. Each token is accepted once: Arcane records its jti (or the whole token) and refuses a replay. Every refusal is a 400 with error invalid_request, invalid_grant or server_error and no reason: the reason is in the federated.exchange events of `event.list`.", Example: exampleSubjectToken},
			"subjectTokenType":   {Description: "urn:ietf:params:oauth:token-type:jwt, the default this server sends, or urn:ietf:params:oauth:token-type:id_token. Arcane refuses any other value with invalid_request."},
			"grantType":          {Description: "Leave it out: Arcane accepts only urn:ietf:params:oauth:grant-type:token-exchange, the default this server sends, and refuses any other value with invalid_request."},
			"audience":           {Description: "Not read by Arcane: the rule is matched on the aud claim inside subjectToken, so the audience has to be requested from the CI provider when it issues the token. Leave it out."},
			"scope":              {Description: "Not read by Arcane: what the token may do comes from the role of the matching trust rule. Leave it out."},
			"requestedTokenType": {Description: "Left out, or urn:ietf:params:oauth:token-type:access_token, the only type Arcane issues. Arcane refuses any other value with invalid_request."},
		},
		Example:     map[string]any{"subjectToken": exampleSubjectToken},
		NoNextSteps: "The answer is the workload's access token for its own calls to Arcane, and nothing in this catalog takes it.",
		InputSchema: toolutil.SchemaFor[TokenExchangeInput](),
		Handler: toolutil.RequestHandler(func(_ *toolutil.Deps, args map[string]any) (arcane.Request, error) {
			in, err := toolutil.DecodeArgs[TokenExchangeInput](args)
			if err != nil {
				return arcane.Request{}, err
			}
			form := url.Values{}
			form.Set("grant_type", or(in.GrantType, "urn:ietf:params:oauth:grant-type:token-exchange"))
			form.Set("subject_token", in.SubjectToken)
			form.Set("subject_token_type", or(in.SubjectTokenType, "urn:ietf:params:oauth:token-type:jwt"))
			for k, v := range map[string]string{"audience": in.Audience, "scope": in.Scope, "requested_token_type": in.RequestedTokenType} {
				if v != "" {
					form.Set(k, v)
				}
			}
			return arcane.Request{
				Method: http.MethodPost, Path: "/auth/federated/token", Anonymous: true,
				Body: []byte(form.Encode()), ContentType: "application/x-www-form-urlencoded",
			}, nil
		}),
	},
}

func or(v, def string) string {
	if v != "" {
		return v
	}
	return def
}

// Specs returns the federated_credential domain's catalog actions.
func Specs() []toolutil.ActionSpec {
	return overlay.MustApply(generatedSpecs())
}
