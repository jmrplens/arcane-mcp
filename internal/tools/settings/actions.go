// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package settings

import "github.com/jmrplens/arcane-mcp/v3/internal/toolutil"

// actionOidcStatus shows what the authentication settings of OIDC come to. A
// domain package imports no other one, so the ID is written here.
const actionOidcStatus = "oidc.status"

// Example values the examples share. Arcane v3.2.1 splits the settings by
// scope (settings/model.go settingScope: a key tagged manager with category
// authentication is authentication, any other manager key is manager, the
// rest environment), each scope with its own get and update, and takes an
// update as a map of key to string (types.SettingsUpdate).
// avatarMaxUploadSizeMb is a manager key (1 to 50), enableGravatar and
// containerOperationTimeout (seconds) environment ones.
const (
	exampleEnvironmentID    = "0"
	exampleContainerTimeout = "120"
	exampleSearchQuery      = "gravatar"
	exampleAvatarSize       = "5"
)

// jobScheduleNote names the cron keys settings.environment_get lists and no
// settings update takes (settings/service.go:131-142 and :428-429 at Arcane
// v3.5.0: refused before the value is compared with the current one). They
// are every cron key of the environment scope: providerRefreshInterval
// (manager) and ldapSyncInterval (authentication) are not among them.
const jobScheduleNote = " The job intervals settings.environment_get lists (autoUpdateInterval, pollingInterval, scheduledPruneInterval, autoHealInterval, vulnerabilityScanInterval, imageAutoPatchInterval, eventCleanupInterval, expiredSessionsCleanupInterval, dockerClientRefreshInterval and environmentHealthInterval) are refused with 400 even with their current value or an empty one: job.schedules_update changes them (an environment whose Arcane is older than v3.5.0 takes them here too)."

// snapshotNote describes what every settings get returns
// (types.SettingState, SettingsService.SettingsSnapshot at
// settings/service.go:761-789, the masked value of model.go:287).
const snapshotNote = "Each item of settings has key, value (always a string), type (boolean, integer, number, text, textarea, select, cron, password or json), default, source (default, db or env), scope, envName (the environment variable that sets it, ARCANE_ and the key in upper snake case unless Arcane names another such as DOCKER_HOST), locked with lockReason (env when that variable is set, readOnly when the instance runs with ARCANE_UI_CONFIGURATION_DISABLED) and sensitive (a secret, read back as a fixed mask of ten X when set and empty when not). runtime describes the instance (backupVolumeName, the frontend telemetry flags, depotConfigured and agentMTLSManagerCAAvailable when true) and readOnly is true when no setting can be changed."

// updateNote describes the body every settings update takes and how
// Arcane v3.2.1 applies it (SettingsService.UpdateSettings and
// prepareUpdateValues, settings/service.go:389-643, validateValue at
// settings/model.go:377-416, which parses number keys as floats and
// refuses an empty projectsDirectories as not a JSON array at
// settings/helpers.go:135-138, 400 from common/api_error.go:103-108).
const updateNote = "body is an object of setting key to new value, every value a string (booleans as \"true\" or \"false\", numbers as decimal strings such as \"2\" or \"1.5\"), and only the keys sent change, all or nothing: one refused key changes none. A key of another scope, an unknown key and an internal one are refused with 400, and so is a value of the wrong type, outside a select's values or out of bounds. A value equal to the current one is skipped, so a locked key sent with its current value passes, while a new value for a locked key is refused with 400 naming the environment variable that sets it. An empty value resets a text or textarea key to its default (an empty secret clears it), and booleans, numbers, selects and the JSON key projectsDirectories refuse it. The masked value a sensitive key reads back as is ignored, so sending it back keeps the stored secret. The answer is the scope's settings read back after the change."

// The secrets an update can replace or clear, by the scope that holds them
// in Arcane v3.2.1 (settings/model.go settingScope, :361-370): githubToken,
// depotToken and trivyServerToken carry no manager tag, so they are
// environment keys (model.go:79, :133, :164), and oidcClientSecret and
// ldapBindPassword are manager keys of category authentication
// (model.go:176, :194). No manager key is a secret, and a key of another
// scope is refused with 400 before anything changes (ValidateScope,
// service.go:376-387), so settings.update has none. A value replaces the
// stored secret, which every read answers masked (service.go:774), and an
// empty value stores the key's empty default (cmp.Or, service.go:616,
// persisted at :645-672), which clears githubToken, oidcClientSecret,
// ldapBindPassword and, since Arcane v3.4.0 (#5445), trivyServerToken, while
// an empty depotToken is skipped (service.go:620 at v3.4.1). The mask sent back is dropped (:406). As for
// registry.update's token and s3_destination.update's secretAccessKey (D10),
// a condition cannot tell a value from "" or the mask, so passing the key
// at all asks.
var (
	environmentSecrets = []toolutil.DestructiveCondition{
		{Param: "body", Key: "githubToken", Present: true},
		{Param: "body", Key: "depotToken", Present: true},
		{Param: "body", Key: "trivyServerToken", Present: true},
	}
	authenticationSecrets = []toolutil.DestructiveCondition{
		{Param: "body", Key: "oidcClientSecret", Present: true},
		{Param: "body", Key: "ldapBindPassword", Present: true},
	}
)

// pushOff is the one manager key whose new value destroys state: apnsEnabled
// set to "false" (D10). Arcane v3.4.1 accepts only
// "true" or "false" for a boolean (settings/model.go:426) and publishes a
// change only for a value that differs from the stored one
// (settings/service.go:630, published at :582-587), and the apnsEnabled subscriber
// (bootstrap/jobs_bootstrap.go:335) runs ApnsService.ApplyEnabledUpdates,
// which revokes the channel for any value but "true" (apns/service.go:238-252).
// RevokeChannel (apns/service.go:255-290) deletes the channel at the relay,
// returning before anything else when the relay refuses, then clears the
// signing key and deletes every Device and OutboxEntry row. Values compare
// folded, so a "FALSE" Arcane refuses with 400 asks too, which only asks
// more often. A body without the key leaves the stored value as it is, so
// absence is judged as "", which matches nothing (as swarm_node.update's
// availability).
var pushOff = []toolutil.DestructiveCondition{
	{Param: "body", Key: "apnsEnabled", Values: []any{"false"}, Default: ""},
}

// pushOffNote is settings.update's confirmation note, for a body that turns
// mobile push off.
const pushOffNote = "apnsEnabled set to false turns mobile push off. When push was on, Arcane then revokes its channel at the push relay in the background and deletes every registered device of every user, the push signing key and the queued pushes (the outbox), so each phone must be paired and registered again once push is back on. If the relay refuses the revocation nothing is deleted, and false sent while push is already off changes nothing."

// secretMaskNote ends the confirmation notes of the updates that take a
// secret: what the masked value does when it is sent back.
//
//nolint:gosec // G101: a sentence about the mask, not a credential
const secretMaskNote = " The masked value of ten X a read answers is ignored, so sending it back keeps the stored secret."

// overlay refines the generated declarations of the settings domain: discovery
// hints, narrative, and handlers for actions with behavior of their own.
var overlay = toolutil.Overlay{
	ActionGet: {
		// GetManagerSettings -> scopedSnapshot(manager), settings/handler.go:134-136,
		// :150-157. The four branding hashes are internal but public, so
		// SettingsSnapshot lists them (service.go:767) while UpdateSettings
		// refuses them as unknown (service.go:404-405). app_image writes them
		// (appimages/service.go:221, :237).
		Usage:          "The app-wide settings the manager owns (scope manager): avatarMaxUploadSizeMb, experimentalFeaturesEnabled, developmentBrandingEnabled, allEnvironmentsLimit, frontendCacheMinutes, upgradeMaxParallelAgents, analyticsEnabled, updateCheckEnabled, apnsEnabled, notificationsIncludeReleaseLinks and, since Arcane v3.4.1, providerRefreshEnabled and providerRefreshInterval (when variable providers are read again), plus the read-only hashes of the custom logo, full logo, favicon and PWA icon that the app_image uploads set. Authentication, OIDC and LDAP keys are in settings.authentication_get, and everything an environment holds for itself (storage paths, Docker, prune, auto-update, scanning, builds, timeouts) in settings.environment_get. " + snapshotNote,
		Aliases:        []string{"arcane configuration", "app settings"},
		RelatedActions: []string{ActionUpdate, ActionEnvironmentGet, ActionAuthenticationGet, ActionSearch},
		NextSteps:      []string{"To change a key, send only that key to `settings.update`."},
	},
	ActionUpdate: {
		// UpdateManagerSettings -> updateScoped(manager): ValidateScope, then
		// UpdateSettings, then the scope read back (handler.go:138-140,
		// :159-167, service.go:376-387).
		Usage:           "Changes app-wide settings (scope manager, the keys settings.get lists, global settings:update). " + updateNote + " providerRefreshInterval takes a cron expression, or an empty value for its default. Environment keys (enableGravatar, projectsDirectory, the timeouts...) go to settings.environment_update and authentication keys to settings.authentication_update. The branding hashes are refused here: app_image sets them. A body that sets apnsEnabled to \"false\" needs confirm=true: turning mobile push off deletes every user's registered devices and the queued pushes (mobile_push.status lists the caller's).",
		Aliases:         []string{"change arcane configuration"},
		RelatedActions:  []string{ActionGet, ActionSearch, ActionEnvironmentUpdate, ActionAuthenticationUpdate, "mobile_push.status"},
		Destructive:     new(true),
		DestructiveWhen: pushOff,
		ConfirmNote:     &toolutil.ConfirmNote{Text: pushOffNote},
		Params: map[string]toolutil.ParamNote{
			"body": {Description: "Setting key to new value, every value a string, for the manager keys `settings.get` lists, such as avatarMaxUploadSizeMb (1 to 50) or experimentalFeaturesEnabled.", Example: map[string]any{"avatarMaxUploadSizeMb": exampleAvatarSize}},
		},
		Example:     map[string]any{"body": map[string]any{"avatarMaxUploadSizeMb": exampleAvatarSize}},
		NoNextSteps: "The answer is every manager setting read back after the change, the changed keys with source db, so nothing needs reading again.",
	},
	ActionEnvironmentGet: {
		// GetEnvironmentSettings, handler.go:96-108: environment 0 is the
		// manager's own scopedSnapshot(environment), any other ID is proxied
		// to the agent's /api/agents/0/settings (the route is manager-local,
		// middleware/environment.go:72-79, :355-358).
		Usage:          "The settings of one environment (scope environment): what each environment holds for itself, such as its storage paths and limits (projectsDirectory, buildsDirectory...), Docker defaults and prune modes, auto-update, auto-heal, polling and scheduled prune, vulnerability scanning and Trivy, builds, activity retention, timeouts, agent tunnel windows and job intervals (job.schedules_update changes these). Arcane v3.4.0 added the metrics history and its alerts (metricsEnabled and the other metrics keys), pruneAfterUpdating, composeHistoryLimit, the build defaults and what auto-patch does with a patched image (the imageAutoPatch keys), and v3.4.1 toolsImageVersion and toolsImageAlwaysPull. On environment 0 these are the manager's own, a remote environment answers with its agent's, read through the tunnel, and fails when the agent cannot be reached. Needs environment-settings:read in that environment. " + snapshotNote,
		Aliases:        []string{"environment settings"},
		RelatedActions: []string{ActionEnvironmentUpdate, ActionGet, "environment.list", "job.schedules_update"},
		Example:        map[string]any{"environmentId": exampleEnvironmentID},
		NextSteps:      []string{"To change a key, send only that key to `settings.environment_update` with the same environmentId, or to `job.schedules_update` when it is a job interval such as autoUpdateInterval."},
	},
	ActionEnvironmentUpdate: {
		// UpdateEnvironmentSettings, handler.go:110-124: the manager checks
		// the scope first, then environment 0 updates locally and a remote
		// environment gets the PATCH on its agent, read back with GET, its
		// refusals answered with the agent's own status and detail
		// (handlerutil/remote_proxy.go:50-72 at v3.5.0). The path,
		// YAML, builds and Trivy checks are service.go:427-460, :551-560,
		// :613-615, :634-638, :982-1010.
		Usage:           "Changes the settings of one environment (scope environment, the keys settings.environment_get lists). " + updateNote + " Manager and authentication keys are refused here. projectsDirectory must be an absolute path (or host:container with an absolute container path) Arcane can read, swarmStackSourcesDirectory absolute, buildsDirectory absolute and outside Arcane's data directory, trivyConfig a YAML mapping, and changing trivyServerUrl while a token is stored needs trivyServerToken in the same call. toolsImageVersion takes latest or a release version that registry.tools_versions lists. Once saved, even at their default value, the Git sync limits (gitSyncMaxFiles, gitSyncMaxTotalSizeMb and gitSyncMaxBinarySizeMb) apply to every GitOps sync of the environment instead of its own limits (since Arcane v3.4.0), except that gitSyncMaxBinarySizeMb never applies to a bidirectional sync. An empty depotToken keeps the stored one, while since Arcane v3.4.0 an empty trivyServerToken clears it. A body that carries githubToken, depotToken or trivyServerToken needs confirm=true, since a value replaces a secret no action reads back. dockerApiTimeout bounds only shared list and system calls: containers, images, volumes, networks, projects and Swarm have their own operation timeout keys (containerOperationTimeout and so on, in seconds)." + jobScheduleNote + " On a remote environment the manager checks the scope, the agent applies the change to its own settings and refuses what it locks or finds wrong (answered with the agent's status and reason), and the answer is the agent's settings read back. Needs environment-settings:update in that environment.",
		Aliases:         []string{"change environment settings"},
		RelatedActions:  []string{ActionEnvironmentGet, ActionUpdate, "environment.list", "container.set_auto_update", "job.schedules_update", "registry.tools_versions"},
		Destructive:     new(true),
		DestructiveWhen: environmentSecrets,
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "A value for githubToken, depotToken or trivyServerToken replaces the stored secret, which no action can read back, and an empty githubToken or trivyServerToken clears it (an empty depotToken keeps the stored one)." + secretMaskNote,
		},
		Params: map[string]toolutil.ParamNote{
			"body": {Description: "Setting key to new value, every value a string, for the environment keys `settings.environment_get` lists, such as autoUpdate or containerOperationTimeout in seconds, but not its job intervals (autoUpdateInterval and the like), which `job.schedules_update` changes.", Example: map[string]any{"containerOperationTimeout": exampleContainerTimeout}},
		},
		Example:   map[string]any{"environmentId": exampleEnvironmentID, "body": map[string]any{"autoUpdate": "true", "containerOperationTimeout": exampleContainerTimeout}},
		NextSteps: []string{"The answer is every setting of the environment read back after the change, so nothing needs reading again. To change when an automation runs after turning it on here, such as autoUpdate, pass its interval to `job.schedules_update` with the same environmentId."},
	},
	ActionAuthenticationGet: {
		// GetAuthenticationSettings, handler.go:142-144, RequireGlobalAdmin
		// (module.go:117-125).
		Usage:          "The authentication settings (scope authentication), global administrators only: local login (authLocalEnabled), the session timeout in minutes, the password policy, HSTS, every OIDC key, every LDAP key and, since Arcane v3.5.0, scimEnabled (off by default), which lets an identity provider manage users over SCIM with the token scim.token_rotate issues. The OIDC client secret and the LDAP bind password are sensitive. " + snapshotNote,
		Aliases:        []string{"oidc settings", "login settings", "ldap settings"},
		RelatedActions: []string{ActionAuthenticationUpdate, ActionGet, actionOidcStatus, "scim.config"},
		NextSteps:      []string{"To change a key, send only that key to `settings.authentication_update`."},
	},
	ActionAuthenticationUpdate: {
		// UpdateAuthenticationSettings -> updateScoped(authentication),
		// handler.go:146-148. Credential target checks service.go:470-523
		// (validation/password.go:96-140), the all-off refusal :525-530,
		// required keys :532-549, provider name normalized :649-651.
		Usage:           "Changes the authentication settings (scope authentication, the keys settings.authentication_get lists), global administrators only. " + updateNote + " ldapSyncInterval takes a cron expression, or an empty value for its default. Arcane refuses with 400 a change that leaves local login, OIDC and LDAP all off, oidcEnabled true without oidcClientId, oidcClientSecret and oidcIssuerUrl (stored or sent), ldapEnabled true without ldapUrl, ldapBindDn, ldapBindPassword, ldapBase and the unique identifier and username attributes, and a new OIDC issuer or endpoint URL, or a new ldapUrl, while a secret is stored unless the call sends that secret again. It cannot tell whether the provider that stays on works: turning local login off with a broken OIDC or LDAP setup locks every user out of password login. oidcProviderName is stored trimmed. scimEnabled \"false\" refuses every SCIM request of the identity provider until it is \"true\" again, and keeps its token. A body that carries oidcClientSecret or ldapBindPassword needs confirm=true, since a value replaces a secret no action reads back and an empty one clears it, which Arcane allows only while that provider is off (oidcEnabled or ldapEnabled, stored or sent): with it on, an empty or blank secret is refused with 400 like a missing one.",
		Aliases:         []string{"configure oidc", "change login settings", "configure ldap"},
		RelatedActions:  []string{ActionAuthenticationGet, actionOidcStatus, "user.ldap_sync", "scim.token_rotate", ActionUpdate},
		Destructive:     new(true),
		DestructiveWhen: authenticationSecrets,
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "A value for oidcClientSecret or ldapBindPassword replaces the stored secret, which no action can read back, and an empty one clears it (Arcane refuses that while the secret's provider, oidcEnabled or ldapEnabled, stays on)." + secretMaskNote,
		},
		Params: map[string]toolutil.ParamNote{
			"body": {Description: "Setting key to new value, every value a string, for the authentication keys `settings.authentication_get` lists, such as oidcScopes or authSessionTimeout in minutes.", Example: map[string]any{"oidcScopes": "openid email profile groups"}},
		},
		Example:   map[string]any{"body": map[string]any{"oidcScopes": "openid email profile groups"}},
		NextSteps: []string{"After an OIDC change, check what the login page offers with `oidc.config`. After an LDAP change, run `user.ldap_sync` to import the directory now instead of at the next ldapSyncInterval."},
	},
	ActionPublic: {
		// GetPublicSettings, handler.go:83-94: every scope, visibility by
		// caller, runtime of an anonymous caller. Public routes learn the
		// caller from a bearer token only (auth/handler.go:740-750), so an
		// API key reads the public set. A remote ID is proxied (the route is
		// not manager-local), which needs a credential
		// (middleware/environment.go:117-121), and the agent sees its sudo
		// user (auth/handler.go:777-791).
		Usage:          "The settings the UI needs before and after sign-in, of every scope, as a settings snapshot with runtime limited to the frontend telemetry flags and never a secret. On environment 0 a caller without a session (anonymous, or signed with an API key, which Arcane does not read on this route) gets the public keys only: which login methods are on, the OIDC provider's name and logo, auto-redirect, feature flags, branding hashes and a few limits. A session also gets the non-admin keys (password policy, OIDC client ID, issuer and scopes, Gravatar, build and Git sync limits, dockerHost...). A remote environmentId needs a credential (401 without one) and answers with that agent's public and non-admin keys.",
		RelatedActions: []string{ActionGet, actionOidcStatus},
		Example:        map[string]any{"environmentId": exampleEnvironmentID},
		NoNextSteps:    "The answer is a short list of flags to read, such as which login methods are on, and holds no ID or handle to act on.",
	},
	ActionSearch: {
		// Search, handler.go:185-196 -> search.Search (search/service.go:74-110)
		// over the categories GetCategories returns. Categories are built by
		// search.BuildCategories, which skips category internal (:33-36).
		Usage:          "Finds the settings categories and keys matching a query when you do not know a key's name. The answer has query (trimmed and lower-cased), count and results, the matching categories by relevanceScore, highest first, each with its settings and matchingSettings (key, label, type, description, keywords). A category whose own title, description or keywords match is returned even without matchingSettings. It searches only the categories settings.categories returns to the caller, so keys outside them (Arcane's internal and general ones such as autoUpdate, pollingInterval, scheduledPruneEnabled, analyticsEnabled, the feature flags and the cleanup intervals) never appear, and it returns no values: read them with settings.get, settings.environment_get or settings.authentication_get.",
		RelatedActions: []string{ActionGet, ActionCategories, ActionUpdate},
		Params: map[string]toolutil.ParamNote{
			"query": {Description: "Text matched without regard to case, as one substring, against category titles, descriptions and keywords and each setting's key, label, description and keywords, so one word (gravatar, timeout) finds the most. A blank query is refused with 400.", Example: exampleSearchQuery},
		},
		Example:   map[string]any{"query": exampleSearchQuery},
		NextSteps: []string{"The results carry no values or scopes: read a key's current value and scope with `settings.environment_get`, `settings.get` or `settings.authentication_get` before changing it."},
	},
	ActionCategories: {
		// GetCategories, handler.go:198-211: one access surface per category
		// (pkg/authz/access_policy.go:113-160), checked globally and in each
		// environment the caller holds a grant in.
		Usage:          "Every settings category the caller may reach (id, title, description, icon, url, keywords) with the metadata of its settings (key, label, type, description, keywords), no values. Each category has a permission of its own: environment-settings:read for storage, docker, security, timeouts, tunnel, activity, build and metrics, jobs:list with it for jobschedule, and webhooks:list for webhooks, each held globally or in any environment the caller has a grant in, and held globally every permission for authentication, users:list or users:read for users, and the list or read permission of notifications, API keys, S3 destinations and system backups. A caller without any of them gets an empty list. Some categories hold only a placeholder key of type internal (usersCategory, apiKeysCategory...) that names the page, not a setting. Arcane's internal and general keys (autoUpdate, pollingInterval, analyticsEnabled, the feature flags, the cleanup intervals...) belong to no category: settings.get and settings.environment_get list every key.",
		RelatedActions: []string{ActionSearch, ActionGet, ActionEnvironmentGet},
		NextSteps:      []string{"The categories carry no values or scopes: read a key's current value and scope with `settings.environment_get`, `settings.get` or `settings.authentication_get` before changing it."},
	},
}

// Specs returns the settings domain's catalog actions.
func Specs() []toolutil.ActionSpec {
	return overlay.MustApply(generatedSpecs())
}
