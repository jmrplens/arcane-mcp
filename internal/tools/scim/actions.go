// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package scim

import "github.com/jmrplens/arcane-mcp/v3/internal/toolutil"

// The confirmation notes: what the identity provider loses. Arcane's answer
// does not say whether a token existed, so rotating always asks (D10).
const (
	rotateConfirmNote = "The current SCIM token, if there is one, stops working at once and nothing brings it back: until the new token is entered in the identity provider, it cannot create, update, disable or delete users and groups here."
	revokeConfirmNote = "The SCIM token stops working at once and nothing brings it back: the identity provider can no longer create, update, disable or delete users and groups here until scim.token_rotate makes a new token and it is entered there. What it already provisioned stays."
)

// overlay refines the generated declarations of the scim domain
// (backend/internal/scim/service.go and module.go at v3.5.0). The token is
// the one API key Arcane keeps with managed_by scim: ReplaceManagedApiKey
// deletes it and stores the new one in a single transaction, and
// Authenticate takes no other key on the SCIM routes. Those routes are the
// identity provider's and have no action (api/coverage-allowlist.yaml).
var overlay = toolutil.Overlay{
	ActionConfig: {
		Usage: "Global admins only. What an identity provider (Okta, Entra ID, Authentik and the like) needs to provision this manager's users and groups over SCIM 2.0: baseUrl, the address to enter there (built from the manager's ARCANE_APP_URL, so it must be one the provider can reach), and token, the metadata of the current SCIM token (id, name, keyPrefix, createdAt, lastUsedAt, permissions). " +
			"token is missing while there is none. The token itself is never in this answer: scim.token_rotate shows a new one once. " +
			"It does not say whether SCIM is on: that is the scimEnabled setting of settings.authentication_get, off by default.",
		Aliases:        []string{"scim provisioning", "scim base url", "identity provider provisioning"},
		RelatedActions: []string{ActionTokenRotate, ActionTokenRevoke, "settings.authentication_get", "user.list", "group.list"},
		NextSteps: []string{
			"When token is missing, make one with `scim.token_rotate` and enter it in the identity provider together with baseUrl.",
			"SCIM answers only while the scimEnabled setting is true: read it with `settings.authentication_get` and change it with `settings.authentication_update`.",
		},
	},
	ActionTokenRotate: {
		Usage: "Global admins only. Makes the bearer token an identity provider sends to provision users and groups over SCIM, and revokes the current one in the same step: there is only ever one. " +
			"The token (key, arc_...) is returned only in this answer, and it has no expiry. It opens the SCIM routes alone and is refused as an Arcane API key, just as no other API key opens those routes. " +
			"Arcane accepts this only from a logged-in session: it needs ARCANE_USERNAME and ARCANE_PASSWORD, which this server then uses for this action even when an API key is configured too. " +
			"The token does nothing while the scimEnabled setting is off (settings.authentication_get).",
		Aliases:        []string{"scim token", "new scim token", "generate scim token"},
		RelatedActions: []string{ActionConfig, ActionTokenRevoke, "settings.authentication_update"},
		ConfirmNote:    &toolutil.ConfirmNote{Text: rotateConfirmNote},
		NextSteps: []string{
			"Give the user the returned key (arc_ followed by 64 hex digits) now, to enter in the identity provider as its SCIM bearer token with the baseUrl of `scim.config`: Arcane keeps only its hash, so no action shows it again. Whoever holds it can manage the users and groups provisioned over SCIM, so keep it out of files and messages.",
			"If SCIM is not on yet, set scimEnabled to true with `settings.authentication_update`: until then the identity provider is refused with 403.",
		},
	},
	ActionTokenRevoke: {
		Usage: "Global admins only. Revokes the SCIM token, so the identity provider is refused with 401 from its next request. The users and groups it provisioned stay, and so does the scimEnabled setting. " +
			"With no token there is nothing to revoke and the call still succeeds. To replace a token that has leaked use scim.token_rotate, which revokes it too.",
		Aliases:        []string{"disable scim token", "stop scim provisioning"},
		RelatedActions: []string{ActionConfig, ActionTokenRotate, "settings.authentication_update"},
		ConfirmNote:    &toolutil.ConfirmNote{Text: revokeConfirmNote},
		NoNextSteps:    "The answer is only a confirmation message, the same whether or not there was a token: nothing carries over.",
	},
}

// Specs returns the scim domain's catalog actions.
func Specs() []toolutil.ActionSpec {
	return overlay.MustApply(generatedSpecs())
}
