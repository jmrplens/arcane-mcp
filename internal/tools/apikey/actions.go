// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package apikey

import "github.com/jmrplens/arcane-mcp/v3/internal/toolutil"

// Example values the examples share, with the shapes Arcane v3.2.1 uses
// (backend/internal/apikey, types/apikey.go): a key ID and an environment
// ID are version 4 UUIDs (database.BaseModel BeforeCreate, uuid.New; the
// key's repeats one digit, so that it reads as an example), a permission a
// resource:action string of backend/pkg/authz/catalog.go, an expiry an
// RFC 3339 date-time. None is a real instance.
const (
	exampleAPIKeyID       = "11111111-1111-4111-8111-111111111111"
	exampleEnvironmentID  = "e1a9d6c3-2b7f-4d50-8e4a-93c6f1b20d7e"
	exampleKeyName        = "CI deploy pipeline"
	examplePersonalName   = "Laptop scripts"
	exampleExpiresAt      = "2027-06-30T23:59:59Z"
	exampleGlobalPerm     = "containers:list"
	exampleEnvScopedPerm  = "projects:deploy"
	exampleKeyDescription = "Redeploys the web project from the runner at ci.example.com"
)

// exampleGrants is a permissions list as api_key.create and api_key.update
// take it: one grant in every environment, one limited to one environment.
var exampleGrants = []any{
	map[string]any{"permission": exampleGlobalPerm},
	map[string]any{"permission": exampleEnvScopedPerm, "environmentId": exampleEnvironmentID},
}

// Paths of a grant's fields, which api_key.create, api_key.my_create and
// api_key.update all take.
const (
	paramPermission            = "permissions[].permission"
	paramPermissionEnvironment = "permissions[].environmentId"
)

// Notes several actions share. The grant checks are CreateApiKey and
// UpdateApiKey in backend/internal/apikey/service.go at v3.4.1:
// expandApiKeyGrants adds what each permission requires
// (authz.ExpandPermissions) and merges repeats per environment, then
// validateGrantsAgainstPermissionSet and validateGrantsAgainstOwner check
// every expanded grant with authz.PermissionSet.Allows (403). The rows go
// to api_key_permissions, whose environment_id references environments ON
// DELETE CASCADE (baseline/sqlite.sql), so an unknown environment is a
// foreign key error that RoleService.SetApiKeyPermissionsInDB turns into a
// 400. At request time role.resolveApiKeyPermissionsInDB keeps a grant only
// where the owner still holds it.
const (
	permissionNote = "A permission name as `role.permissions` lists it, resource:action such as containers:list. " +
		"Arcane adds every permission it requires (its requires list there) in the same scope and stores a name given twice for one scope once. " +
		"It answers 403 unless both the caller and the key's owner hold all of them, globally or, for a grant with environmentId, in that environment, so a misspelled name is refused too. A command of a plugin is the exception: a global admin may also grant plugin:<plugin id>:<command> before that plugin is installed. " +
		"The key only ever uses a grant where its owner still holds the permission."
	environmentIDNote = "ID of the environment the grant is limited to, from `environment.list` (the local environment is 0). " +
		"Leave it out, not empty, for a grant tied to no environment: that needs the permission held globally by both the caller and the owner, else 403. Otherwise list one grant per environment. " +
		"It only matters for permissions of scope env in `role.permissions` (containers, images, projects and the like): a global permission such as users:list given an environmentId never applies. " +
		"An ID that names no environment fails the call with 400, and the grant is removed when its environment is deleted. " +
		"The empty string is not a way to say no environment: alone or first in the list it fails with 400, but after a grant without environmentId Arcane merges it into that grant and stores it tied to no environment. So leave the field out."
	expiresAtNote = "When the key stops working, an RFC 3339 date-time. Omitted, the key never expires. " +
		"Arcane does not refuse a time in the past: such a key is expired from the start and Arcane refuses every request made with it."
	keyIDNote = "ID of the key, from `api_key.list` or `api_key.my_list` (the id of an item), or the id in the answer of `api_key.create` or `api_key.my_create`."
	// The secret is arc_ and 32 random bytes in hex (generateApiKey), kept
	// only as a SHA-256 digest (hashAPIKey).
	storeSecretStep = "Store the returned key (arc_ followed by 64 hex digits) now: Arcane keeps only its hash, so no action shows it again. A client sends it in the X-API-Key header"
)

// updateInputSchema is api_key.update's input, the generated one with null
// allowed where Arcane v3.4.1 takes it. UpdateApiKey (service.go) keeps a
// field only when the body leaves it out (types.SubmittedBody), so a null
// expiresAt removes the expiry and a null description clears it, as the
// web UI sends them (api-key-form-sheet.svelte), while the schema Arcane
// publishes types both as plain strings, which refused null here and left
// no way to make a key stop expiring. name stays a string: Arcane refuses a
// null one as an empty name (400 since v3.4.0). Everything else is the operation's schema as
// openapi.Parse derives it (numbers as JSON decodes them), so the
// catalog's input parity check excuses only the two types. The generic
// executor still sends the call (bindings of update-api-key, a null body
// field included).
var updateInputSchema = map[string]any{
	"type":                 "object",
	"additionalProperties": false,
	"required":             []any{"id"},
	"properties": map[string]any{
		"id":          map[string]any{"type": "string"},
		"name":        map[string]any{"type": "string", "minLength": 1.0, "maxLength": 255.0},
		"description": map[string]any{"type": []any{"string", "null"}, "maxLength": 1000.0},
		"expiresAt":   map[string]any{"type": []any{"string", "null"}, "format": "date-time"},
		"permissions": map[string]any{
			"type":  []any{"array", "null"},
			"items": map[string]any{"$ref": "#/$defs/ApiKeyPermissionGrant"},
		},
	},
	"$defs": map[string]any{
		"ApiKeyPermissionGrant": map[string]any{
			"type":                 "object",
			"additionalProperties": false,
			"required":             []any{"permission"},
			"properties": map[string]any{
				"environmentId": map[string]any{"type": "string"},
				"permission":    map[string]any{"type": "string", "minLength": 1.0},
			},
		},
	},
}

// overlay refines the generated declarations of the api_key domain: discovery
// hints, narrative, and handlers for actions with behavior of their own.
var overlay = toolutil.Overlay{
	ActionCreate: {
		Usage: "Creates a scoped key owned by the calling user, with an explicit permissions list ([{permission, environmentId?}], names from role.permissions). " +
			"name and at least one grant are needed, else it answers 400. " +
			"Each grant is capped by the calling credential (for a scoped API key, its own grants) and by the caller's roles (403), and Arcane stores it with the permissions it requires. " +
			"The secret (key, arc_...) is returned only in this answer. For a key that simply carries your own role permissions use api_key.my_create.",
		Aliases:        []string{"new api token", "ci api key"},
		RelatedActions: []string{ActionMyCreate, "role.permissions", ActionUpdate, "federated_credential.create"},
		Params: map[string]toolutil.ParamNote{
			"name":        {Description: "Display name of the key, 1 to 255 characters, shown by `api_key.list` and matched by its search. Needed: left out or blank, the call is refused. Spaces around it are trimmed, and names need not be unique.", Example: exampleKeyName},
			"description": {Description: "Free text shown with the key, up to 1000 characters, trimmed, and matched by the search of `api_key.list`.", Example: exampleKeyDescription},
			"expiresAt":   {Description: expiresAtNote, Example: exampleExpiresAt},
			"permissions": {Description: "The key's grants, at least one: an empty or missing list fails with 400. " +
				"The answer lists what was stored, the permissions each grant requires included."},
			paramPermission:            {Description: permissionNote, Example: exampleEnvScopedPerm},
			paramPermissionEnvironment: {Description: environmentIDNote, Example: exampleEnvironmentID},
		},
		Example: map[string]any{"name": exampleKeyName, "description": exampleKeyDescription, "expiresAt": exampleExpiresAt, "permissions": exampleGrants},
		NextSteps: []string{
			storeSecretStep + ".",
			"To change the grants or the expiry later, call `api_key.update` with the returned id, and revoke the key with `api_key.delete` when it is no longer needed or has leaked.",
		},
	},
	ActionMyCreate: {
		Usage: "Creates a personal key owned by the caller that inherits the caller's role permissions, now and as they change (no grants of its own). " +
			"name is needed (400 without one). The secret is returned only once. " +
			"Arcane accepts this only from a logged-in session (an API key gets 401): it needs ARCANE_USERNAME and ARCANE_PASSWORD, which this server then uses for this action even when an API key is configured too. " +
			"A service account (the user a federated credential logs in as) has no personal keys: it is refused with 403. " +
			"The key then belongs to the ARCANE_USERNAME user, while `api_key.my_list` answers for the owner of ARCANE_API_KEY when one is set, so set both for the same user.",
		Aliases:        []string{"personal access token"},
		RelatedActions: []string{ActionMyList, ActionCreate},
		Params: map[string]toolutil.ParamNote{
			"name":                     {Description: "Display name of the personal key, 1 to 255 characters, shown by `api_key.my_list`. Needed: left out or blank, the call is refused. Spaces around it are trimmed, and names need not be unique.", Example: examplePersonalName},
			"description":              {Description: "Free text shown with the key, up to 1000 characters, trimmed.", Example: "Scripts on my workstation"},
			"expiresAt":                {Description: expiresAtNote, Example: exampleExpiresAt},
			"permissions":              {Description: "Ignored: a personal key carries no grants and acts with its owner's current role permissions. Use `api_key.create` for a key limited to a list."},
			paramPermission:            {Description: "Ignored, as the whole list is: nothing is stored or checked for a personal key."},
			paramPermissionEnvironment: {Description: "Ignored, as the whole list is: a personal key acts in every environment of `environment.list` where its owner's roles reach."},
		},
		Example: map[string]any{"name": examplePersonalName, "expiresAt": exampleExpiresAt},
		NextSteps: []string{
			storeSecretStep + " and gets the owner's current role permissions.",
			"When the key is no longer needed or has leaked, revoke it with `api_key.my_delete` and the returned id.",
		},
	},
	ActionMyList: {
		Usage: "The caller's own keys, personal and scoped, newest first, each with its grants (none for a personal key). " +
			"The static admin key and environment pairing keys are left out. Any signed-in caller may call it, with an API key too. Not paginated. api_key.list shows every key of the instance.",
		Aliases:        []string{"my api keys", "list my keys"},
		RelatedActions: []string{ActionMyCreate, ActionMyDelete, ActionList},
		NextSteps:      []string{"To revoke one of these keys, pass its id to `api_key.my_delete` (from a logged-in session, not through an API key)."},
	},
	ActionMyDelete: {
		Usage: "Deletes one of the caller's own keys, personal or scoped (IDs from api_key.my_list), session-only like api_key.my_create (an API key gets 401). " +
			"The key of another user answers 404 as if it did not exist, and the caller's static admin key 403. api_key.delete removes any user's key (needs apikeys:delete).",
		RelatedActions: []string{ActionMyList, ActionDelete},
		Params: map[string]toolutil.ParamNote{
			"id": {Description: "ID of one of the caller's own keys, from `api_key.my_list` or the answer of `api_key.my_create`. The ID of another user's key answers 404, as if it did not exist.", Example: exampleAPIKeyID},
		},
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "The key stops working at once, and every client still sending it gets 401 from then on.",
		},
		Example:     map[string]any{"id": exampleAPIKeyID},
		NoNextSteps: "The answer is only a confirmation message: the key is revoked at once and nothing carries over.",
	},
	ActionList: {
		Usage: "Every API key of the instance, whoever owns it, with its grants (needs apikeys:list): personal and scoped keys, " +
			"the static admin key (isStatic), environment pairing keys (isBootstrap, no userId) and the SCIM token (no userId, neither flag set, id in the token of scim.config) included. A pairing key is the agent token of one environment, and its permissions cover that environment alone: an action that needs a permission in another environment or on the manager answers 403, while notification.dispatch takes it as the environment's token. Secrets are never returned. For your own keys use api_key.my_list.",
		RelatedActions: []string{ActionGet, ActionMyList, "scim.config"},
		Params: map[string]toolutil.ParamNote{
			"search":            {Description: "Substring matched against each key's name and description, trimmed. Case-insensitive for ASCII letters on SQLite, case-sensitive on PostgreSQL. Empty lists every key.", Example: "deploy"},
			"sort":              {Description: "Field to sort by: name, createdAt, expiresAt or lastUsedAt. Any other value is ignored and the keys come in id order.", Example: "lastUsedAt"},
			"limit":             {Description: "Page size, default 20 and at most 100 (a larger value gives 100). -1 returns every key, and 0 or a value below -1 gives 20.", Example: 50},
			"expiresWithinDays": {Description: "Only keys whose expiry is at most this many days away, those already expired included. Keys that never expire are left out. 0, the default, turns the filter off.", Example: 30},
		},
		Example:   map[string]any{"search": "deploy", "sort": "lastUsedAt", "order": "desc"},
		NextSteps: []string{"Pass an item's id to `api_key.update` to change its grants or expiry, or to `api_key.delete` to revoke it. Both refuse a key whose isStatic or isBootstrap is true, but not the SCIM token an identity provider uses: check its id with `scim.config` before you touch a key without a userId."},
	},
	ActionGet: {
		Usage: "One key by id (from api_key.list, api_key.my_list or the create answer). Needs apikeys:read. " +
			"Returns name, description, keyPrefix, owner userId, kind (scoped, or personal which carries no grants and inherits the owner's roles), expiresAt, lastUsedAt (written at most once every 5 minutes), permissions, " +
			"and isStatic/isBootstrap (true means api_key.update and api_key.delete refuse it). The secret is never shown again after creation, and an unknown id answers 404.",
		RelatedActions: []string{ActionList, ActionUpdate, ActionDelete},
		Params: map[string]toolutil.ParamNote{
			"id": {Description: keyIDNote, Example: exampleAPIKeyID},
		},
		Example:   map[string]any{"id": exampleAPIKeyID},
		NextSteps: []string{"To change the key's grants, call `api_key.update` with this id and the whole list shown here, edited, since a list replaces the stored one. Leave permissions out when changing only the name, description or expiry."},
	},
	ActionUpdate: {
		Usage: "Changes only the fields sent: name, description, expiry, or the whole permissions list (omit permissions to keep the grants). " +
			"A null expiresAt removes the expiry. Grants cannot exceed your own nor the owner's role permissions (403). " +
			"A personal key refuses a permissions list (400), and the static admin key or an environment pairing key (isStatic/isBootstrap in api_key.get) cannot be updated at all (403), nor can a key with no owner (no userId) take a list (403). " +
			"The SCIM token (id in scim.config) has no owner but takes a name, description and expiry: once expired, the identity provider is refused. " +
			"An unknown id answers 404. Changes apply to the key's next request. Sending permissions asks for confirmation, since the list replaces every stored grant.",
		RelatedActions: []string{ActionGet, "role.permissions"},
		Params: map[string]toolutil.ParamNote{
			"id":          {Description: keyIDNote, Example: exampleAPIKeyID},
			"name":        {Description: "New display name, 1 to 255 characters, trimmed. Omitted, the current name stays. It cannot be emptied: a blank name is refused.", Example: exampleKeyName},
			"description": {Description: "New description, up to 1000 characters, trimmed. Omitted, the current one stays. An empty string or null clears it.", Example: exampleKeyDescription},
			"expiresAt":   {Description: "New expiry, an RFC 3339 date-time. Omitted, the current expiry stays. null removes it, so the key never expires. A time in the past disables the key at once.", Example: exampleExpiresAt},
			"permissions": {Description: "The complete new list of grants, replacing the stored one (read it with `api_key.get` and send it back with your change). " +
				"Omitted, the grants stay. An empty list or null removes them all, leaving the key with no permission. A personal key (kind personal) refuses any list with 400, a key with no owner (no userId) with 403."},
			paramPermission:            {Description: permissionNote, Example: exampleEnvScopedPerm},
			paramPermissionEnvironment: {Description: environmentIDNote, Example: exampleEnvironmentID},
		},
		Example: map[string]any{"id": exampleAPIKeyID, "expiresAt": exampleExpiresAt, "permissions": exampleGrants},
		// A permissions list, even empty or null, replaces every grant of
		// the key (UpdateApiKey: Submitted["permissions"], then
		// SetApiKeyPermissionsInDB deletes the rows and writes the new ones),
		// as group.update's member lists do. The other fields only change
		// values a later call can set back.
		Destructive:     new(true),
		DestructiveWhen: []toolutil.DestructiveCondition{{Param: "permissions", Present: true}},
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "permissions replaces every grant of the key with the list sent: a grant left out is removed at once, and an empty list or null leaves the key with no permission.",
		},
		InputSchema: updateInputSchema,
		NoNextSteps: "The answer is the updated key with its stored grants, which already shows the change, and Arcane drops its cached copy of the key so the next request made with it uses the change.",
	},
	ActionDelete: {
		Usage: "Revokes any key by id (from api_key.list, needs apikeys:delete) at once: anything authenticating with it starts failing. " +
			"The static admin key (isStatic, from ARCANE_ADMIN_STATIC_API_KEY) and keys an environment uses as its pairing key (isBootstrap) are refused with 403, and an unknown id answers 404. " +
			"The SCIM token (no userId, id in the token of scim.config) is not refused: deleting it cuts the identity provider off, as scim.token_revoke does.",
		RelatedActions: []string{ActionList, ActionMyDelete, "scim.token_revoke"},
		Params: map[string]toolutil.ParamNote{
			"id": {Description: "ID of the key to revoke, from `api_key.list` (the id of an item) or the answer of `api_key.create`.", Example: exampleAPIKeyID},
		},
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "The key and its grants are deleted at once: every client still sending it, this server too if it is the key in ARCANE_API_KEY, gets 401 from then on. If it is the SCIM token (its id is in scim.config), the identity provider can no longer provision users and groups until scim.token_rotate makes a new one.",
		},
		Example:     map[string]any{"id": exampleAPIKeyID},
		NoNextSteps: "The answer is only a confirmation message: the key and its grants are gone at once and nothing carries over. If it was the key this server uses (ARCANE_API_KEY), the calls it makes with that key answer 401 from then on.",
	},
}

// Specs returns the api_key domain's catalog actions.
func Specs() []toolutil.ActionSpec {
	return overlay.MustApply(generatedSpecs())
}
