// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package user

import "github.com/jmrplens/arcane-mcp/v3/internal/toolutil"

// actionRoleUserAssignmentsSet grants roles to a user, who has none when
// created. A domain package imports no other one, so the ID is written here.
const actionRoleUserAssignmentsSet = "role.user_assignments_set"

// Example values the examples share, in the shapes Arcane v3.2.1 accepts
// (backend/internal/user, types/user.go): user IDs are version 4 UUIDs
// (uuid.New in database.BaseModel), a username has no @, and the password
// meets the default password policy (authPasswordMinLength 12 with an upper
// case letter, a lower case letter, a number and a symbol required,
// settings/model.go:136-140). None is real.
const (
	exampleUserID      = "3f6c2a8e-5b1d-4c7a-9e42-8d0b7f1a6c35"
	exampleUsername    = "jdoe"
	exampleDisplayName = "Jane Doe"
	exampleEmail       = "jane.doe@example.com"
	examplePassword    = "Example-Password-42!"
	// exampleLocale is one of the web UI's translation codes (Arcane's own
	// schema example, en-US, is not one).
	exampleLocale = "de"
)

// keepsCurrent ends a user.update field note. Arcane v3.2.1 applies the
// fields present in the body (SubmittedFields, types/base.go:139-149, read
// field by field at user/handler.go:156-189),
// so a field left out keeps its value.
const keepsCurrent = " Left out, the current one stays."

// policyRules is the rule a password is checked against
// (validation.PasswordPolicy.Validate, settings/model.go:418-426), after
// the words naming where the policy is read: policyUsage in a usage note,
// policyNote (the action in backticks) in a parameter note.
const (
	policyRules = ": at least authPasswordMinLength characters (12 by default, never fewer than 8), with an upper case letter, a lower case letter, a number and a symbol while authPasswordRequireUppercase, authPasswordRequireLowercase, authPasswordRequireNumber and authPasswordRequireSymbol are on (all are by default). A password that fails it is refused with 400 naming the rules."
	policyUsage = "the password policy of settings.authentication_get" + policyRules
	policyNote  = "the password policy of `settings.authentication_get`" + policyRules
)

// overlay refines the generated declarations of the user domain: discovery
// hints, narrative, and the input schemas of create and update.
var overlay = toolutil.Overlay{
	ActionList: {
		// ListUsersPaginated (service.go:723-745): service accounts left
		// out, LIKE on three columns, PaginateAndSortDB sorts by a sortable
		// field (username, display_name, email, last_login, created_at).
		Usage:          "Paginated user accounts of this manager (users belong to the manager, not to an environment), needs users:list. Service accounts (the users that federated credentials log in as) are left out: federated_credential.list names them. search matches username, email or display name, with start/limit/sort/order paging. Each item carries the id that user.get, user.update, user.delete and role.user_assignments_set take as userId, plus isGlobalAdmin, disabled (set by the LDAP sync or by an identity provider over SCIM), ldapId (set on a user synced from LDAP), roleAssignments (roleId, environmentId, resourceType, resourceId, source manual, oidc or ldap), groups, permissionsByEnv (permissions per environment ID, global for all), resourcePermissionsByEnv and canDelete (false for the only global admin). For the account behind this server's own credential use auth.me.",
		Aliases:        []string{"list accounts", "who has access"},
		RelatedActions: []string{ActionGet, ActionCreate, "auth.me", "role.user_assignments_get"},
		Params: map[string]toolutil.ParamNote{
			"search": {Description: "Text matched as a substring of the username, email or display name, with a plain LIKE that ignores ASCII case on SQLite but not on Postgres. Service accounts are never listed."},
			"sort":   {Description: "Field to sort by: username, displayName, email, lastLogin or createdAt. Any other value is ignored and the order falls back to the user id."},
			"limit":  {Description: "Users per page, 20 by default and at most 100 (a larger value is cut to 100). -1 returns every user in one page."},
		},
		Example:   map[string]any{"search": "jdoe", "sort": "username", "limit": 50},
		NextSteps: []string{"Pass an item's id as userId to `user.update` to edit the account, or to `role.user_assignments_set` to change its roles. When pagination.totalItems exceeds the users shown, call `user.list` again with start moved by limit."},
	},
	ActionGet: {
		// GetUser (handler.go:136-153) and ToUserResponseDto
		// (service.go:747-757): canDelete is false when no other global
		// admin remains.
		Usage:          "One user by userId (from user.list), needs users:read: the same record as a user.list item, with roleAssignments, groups, the resolved permissionsByEnv and resourcePermissionsByEnv, isGlobalAdmin, disabled, ldapId, preferences, avatarUrl when the user has a custom picture, and canDelete (false for the only global admin). 404 for an unknown ID. For yourself use auth.me, which needs only a login.",
		RelatedActions: []string{ActionList, "auth.me", "role.user_assignments_get", ActionUpdate},
		Example:        map[string]any{"userId": exampleUserID},
		NoNextSteps:    "The answer is the user's record with its roles and resolved permissions, read for information: nothing in it calls for a follow-up.",
	},
	ActionCreate: {
		// CreateUser (handler.go:82-134, service.go:192-227): the handler
		// reads username, password, displayName, email, locale and
		// timeFormat only, so preferences and fontSize are no input here.
		Usage:          "Creates a local account (needs users:create). username (no @, trimmed, 409 when another user has it, compared case-insensitively since Arcane v3.5.0 and exactly before) and password are required, and the password must meet " + policyUsage + " displayName, email (trimmed and checked, 409 when another user has it, compared case-insensitively), locale and timeFormat (auto when left out) are optional. Preferences and the font size are each user's own, set with auth.profile_update. The account starts without any role and can do almost nothing until it is granted one with role.user_assignments_set (role IDs from role.list). The result's id is the userId for that call.",
		Aliases:        []string{"add account", "new user"},
		RelatedActions: []string{"role.list", actionRoleUserAssignmentsSet, ActionGet},
		InputSchema:    createSchema(),
		Params: map[string]toolutil.ParamNote{
			"username":    {Description: "Login name of the new account, without @. Arcane trims surrounding spaces and answers 409 when another user already has it, compared case-insensitively since Arcane v3.5.0 (Bob is taken when bob exists) and exactly before.", Example: exampleUsername},
			"password":    {Description: "Initial password, checked against " + policyNote, Example: examplePassword},
			"email":       {Description: "Email address, trimmed and checked for a valid form (400 otherwise). Compared case-insensitively with other users', 409 when taken. Empty or left out stores no email.", Example: exampleEmail},
			"displayName": {Description: "Name shown in the UI instead of the username, up to 255 characters, trimmed.", Example: exampleDisplayName},
			"locale":      {Description: toolutil.CommonParamDescriptions["locale"], Example: exampleLocale},
			"timeFormat":  {Description: toolutil.CommonParamDescriptions["timeFormat"]},
		},
		Example:   map[string]any{"username": exampleUsername, "password": examplePassword, "displayName": exampleDisplayName, "email": exampleEmail},
		NextSteps: []string{"The new account has no role yet: grant one with `role.user_assignments_set`, passing the answer's id as userId and role IDs from `role.list`."},
	},
	ActionUpdate: {
		// UpdateUser (handler.go:155-243) applies the submitted fields
		// only, keeps fontSize and preferences (:190-191), checks
		// privileges (checkUpdateUserPrivileges, handler.go:300-319) and sets a password with
		// SetPasswordAndRevokeSessionsExcept(..., "") (service.go:478-521).
		// The service (service.go:314-391) clears an empty email, refuses
		// an email change under oidcMergeAccounts and a profile change of
		// an LDAP user while LDAP is on.
		Usage:          "Admin edit of any user by userId (from user.list), needs users:update. Only the fields you pass change among username, displayName, email, locale and timeFormat, and an empty displayName or email clears it. A password replaces the user's password (checked against the password policy of settings.authentication_get), clears requiresPasswordChange and revokes every session of the user, so a call with one needs confirm=true. Refused with 403: a password for your own user (since Arcane v3.2.1, use auth.change_password), another user's password or any edit of a global admin by a caller who is not a global admin, an email change while the oidcMergeAccounts setting is on, a change of username, displayName, email or password of a user synced from LDAP while LDAP is on, and a password for a service account (the user a federated credential logs in as), which never signs in with one. 409 when the username or email is taken, 404 for an unknown userId. An identity provider that provisions the user over SCIM may set username, displayName and email again on its next update. Roles change through role.user_assignments_set, your own profile and preferences through auth.profile_update.",
		Aliases:        []string{"reset user password", "rename user", "edit account"},
		RelatedActions: []string{ActionGet, actionRoleUserAssignmentsSet, "auth.profile_update", "auth.change_password"},
		InputSchema:    updateSchema(),
		// A password replaces a credential and ends every session of the
		// user, as auth.change_password does (D10). The rule cannot tell
		// "" (ignored) from a value, so it asks whenever one is passed.
		Destructive:     new(true),
		DestructiveWhen: []toolutil.DestructiveCondition{{Param: "password", Present: true}},
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "A non-empty password replaces the user's password and revokes every session of the user, who has to sign in again with the new one. The user's API keys keep working (revoke them with api_key.delete). An empty password changes nothing.",
		},
		Params: map[string]toolutil.ParamNote{
			"username":    {Description: "New login name, without @. Trimmed, and refused with 409 when another user has it (compared case-insensitively since Arcane v3.5.0, exactly before)." + keepsCurrent, Example: exampleUsername},
			"password":    {Description: "New password, checked against " + policyNote + " Setting it clears requiresPasswordChange and revokes every session of the user, but the user's API keys keep working: list them with `api_key.list` and revoke them with `api_key.delete`. Refused with 403 for your own user since Arcane v3.2.1: change your own password with `auth.change_password`. Refused with 403 for a service account too (service accounts cannot have local passwords), whatever the password. Empty or left out, the password stays.", Example: examplePassword},
			"email":       {Description: "New email address, trimmed and checked for a valid form (400 otherwise), 409 when another user has it (compared case-insensitively). An empty string removes the email. 403 for a change while the oidcMergeAccounts setting is on." + keepsCurrent, Example: exampleEmail},
			"displayName": {Description: "New name shown in the UI instead of the username, up to 255 characters, trimmed. An empty string clears it." + keepsCurrent, Example: exampleDisplayName},
			"locale":      {Description: toolutil.CommonParamDescriptions["locale"] + keepsCurrent, Example: exampleLocale},
			"timeFormat":  {Description: toolutil.CommonParamDescriptions["timeFormat"] + keepsCurrent},
		},
		Example:     map[string]any{"userId": exampleUserID, "displayName": exampleDisplayName, "timeFormat": "24h"},
		NoNextSteps: "The answer is the updated user record, which already shows the changed fields: nothing follows from it.",
	},
	ActionDelete: {
		// DeleteUser (handler.go:245-277, service.go:690-721). The rows
		// that reference users cascade (migrations/baseline/sqlite.sql:302,
		// 308, 337, 421, 452, 473, 529, 634, 00124_user_groups.go:20).
		Usage:          "Permanently deletes the account by userId (from user.list), needs users:delete. Its sessions, API keys, passkeys, federated credentials, role assignments, group memberships and avatar go with it. Refused with 409 for the last global admin (canDelete=false in user.get), with 403 when a caller who is not a global admin targets a global admin, and with 403 for a user synced from LDAP that is not disabled while LDAP is on (user.ldap_sync disables or deletes those). 404 for an unknown userId.",
		Aliases:        []string{"remove account"},
		RelatedActions: []string{ActionList, ActionGet, actionRoleUserAssignmentsSet},
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "The account is deleted for good with its sessions, API keys, passkeys, federated credentials, role assignments and group memberships, and nothing can restore them.",
		},
		Example:     map[string]any{"userId": exampleUserID},
		NoNextSteps: "The answer is only a confirmation message: the account is gone and nothing carries over.",
	},
	ActionLdapSync: {
		// SyncAll (ldap/service.go:156-241): upsertUsers (:404-460),
		// assignRoles (:501-573) only when group memberships are read
		// (:349-356), deprovisionUsers (:462-499). The ldap-sync job runs
		// it on ldapSyncInterval (scheduler/ldap_sync_job.go).
		Usage:          "Synchronizes this manager's users with the LDAP directory configured in settings.authentication_get now, as the ldap-sync job does on the ldapSyncInterval schedule (hourly by default). It creates the directory's users, overwrites the username, email and display name of those already synced (skipping one whose username or email another account holds), re-enables a disabled one found again and, when ldapAttributeUserProfilePicture is set, loads their profile pictures. When ldapAttributeGroupName is set it also replaces their LDAP role assignments from the role mappings (oidc.role_mapping_list) and their LDAP group memberships from the group mappings (group.idp_mapping_list). LDAP users missing from the directory are disabled, with their sessions revoked and their LDAP roles and groups cleared, while ldapSoftDeleteUsers is on (the default), or deleted when it is off. A change that would leave no global admin is skipped. Refused with 400 when ldapEnabled is off or the unique-ID or username attribute is not set, 409 when the directory returns no usable user while LDAP users exist, and 503 when the directory cannot be reached, bound or searched. Needs a global admin with settings:update.",
		ConfirmNote:    &toolutil.ConfirmNote{Text: "Users that came from LDAP and are no longer in the directory are disabled (ldapSoftDeleteUsers, on by default) or deleted when that setting is off. The directory overwrites the username, email and display name of every synced user, and its LDAP roles and groups when ldapAttributeGroupName is set."},
		Aliases:        []string{"ldap sync", "sync directory users"},
		RelatedActions: []string{ActionList, "settings.authentication_get", "oidc.role_mapping_list", "group.idp_mapping_list"},
		NextSteps:      []string{"Check the result with `user.list`: LDAP users carry an ldapId, and a removed one shows disabled while soft delete is on."},
	},
	ActionAvatar: {
		// GetUserAvatar (handler.go:279-298, module.go:92-102): no
		// security, 404 for an unknown user and for one without a custom
		// avatar (service.go:942-955).
		Usage:          "Downloads a user's custom profile picture by userId (from user.list). The route is public, so no permission is needed, and the result gives contentType and bytes (the size) with the image as an embedded resource. 404 when the user has no custom avatar (no avatarUrl in user.get) or does not exist: fall back to app_image.get_default_profile. Users set or remove their own with auth.avatar_upload and auth.avatar_delete, and user.ldap_sync loads the pictures of LDAP users.",
		Aliases:        []string{"profile picture"},
		RelatedActions: []string{ActionGet, "app_image.get_default_profile", "auth.avatar_upload", "auth.avatar_delete"},
		Example:        map[string]any{"userId": exampleUserID},
		NoNextSteps:    "The answer is the image itself, the end of the request: nothing follows from it.",
	},
}

// profileProperties are the account fields user.create and user.update
// send, with the bounds of Arcane v3.2.1's types.User (types/user.go:122-147):
// the fields the two handlers read, without preferences and fontSize,
// which they drop. Bounds are float64, as in a schema decoded from JSON.
func profileProperties() map[string]any {
	return map[string]any{
		"username":    map[string]any{"type": "string", "minLength": 1.0, "maxLength": 255.0, "pattern": "^[^@]+$"},
		"password":    map[string]any{"type": "string", "minLength": 8.0},
		"displayName": map[string]any{"type": "string", "maxLength": 255.0},
		"email":       map[string]any{"type": "string"},
		"locale":      map[string]any{"type": "string"},
		"timeFormat":  map[string]any{"type": "string", "enum": []any{"auto", "12h", "24h"}},
	}
}

// createSchema is user.create's closed input schema. Arcane's schema
// requires no field (types.User serves both directions), and CreateUser
// refuses a call without a username or a valid password with 400, which
// the usage note says: the schema keeps Arcane's required list.
func createSchema() map[string]any {
	return map[string]any{
		"type":                 "object",
		"properties":           profileProperties(),
		"additionalProperties": false,
	}
}

// updateSchema is user.update's closed input schema: the user's ID and the
// fields to change.
func updateSchema() map[string]any {
	props := profileProperties()
	props["userId"] = map[string]any{"type": "string"}
	return map[string]any{
		"type":                 "object",
		"properties":           props,
		"required":             []any{"userId"},
		"additionalProperties": false,
	}
}

// Specs returns the user domain's catalog actions.
func Specs() []toolutil.ActionSpec {
	return overlay.MustApply(generatedSpecs())
}
