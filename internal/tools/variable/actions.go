// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package variable

import "github.com/jmrplens/arcane-mcp/v3/internal/toolutil"

// Actions of other domains: the environments a variable applies to, and the
// deploy that reads it. A domain package imports no other one, so their IDs
// are written here.
const (
	actionEnvironmentList = "environment.list"
	actionProjectDeploy   = "project.deploy"
)

// Example values the examples share, with the shapes Arcane v3.2.1 uses: a
// variable ID is a random version 4 UUID (database.BaseModel.BeforeCreate,
// uuid.New), the key matches envKeyPattern [A-Za-z_][A-Za-z0-9_]*
// (backend/internal/variable/service.go:77) and "0" is the local
// environment (environment.LocalEnvironmentID). None is a real instance.
const (
	exampleVariableID    = "3f6c2a91-8d4e-4b7a-9c15-62e0d7a4b8f3"
	exampleKey           = "SMTP_HOST"
	exampleValue         = "smtp.example.com"
	exampleEnvironmentID = "0"
	exampleProviderID    = "c81e5f3d-06b7-4a29-8e4c-7f92d1b0a635"
	exampleProviderName  = "team-vault"
	examplePresetID      = "vault-kv2"
	exampleProviderPath  = "apps/web"
	exampleDefinition    = "version: 1\nid: acme-secrets\nname: Acme secrets\nkind: http\ninputs:\n  baseUrl:\n    label: URL\n    required: true\ncredentials:\n  token:\n    label: Token\n    required: true\nfetch:\n  method: GET\n  path: /v1/secrets\n  headers:\n    Authorization: \"Bearer {{ .credentials.token }}\"\nextract:\n  - from: data\n    object: true\n"
)

// The inputs and credentials of the vault-kv2 preset (backend/resources/
// providers/vault-kv2.yaml at Arcane v3.4.1). The token is made up and
// opens nothing.
var (
	exampleProviderInputs      = map[string]any{"baseUrl": "https://vault.example.com:8200", "mount": "secret", "authMethod": "token"}
	exampleProviderCredentials = map[string]any{"token": "made-up-vault-token-41d8"}
)

// Notes the provider actions share (types/provider.go and pkg/providers at
// Arcane v3.4.1).
//
//nolint:gosec // G101: notes about credentials, not credentials
const (
	// pkg/providers/template.go ValidateValues and resolveFields, httpx
	// ValidateOutboundHTTPURL and privateNetworkPolicy.
	providerInputsNote      = "Values of the definition's inputs, a map from input key (inputs[].key in `variable.provider_presets`) to text. An empty one takes the input's default, and a key the definition does not declare fails with 400. The http kind takes the source's address in baseUrl: http or https, reached from the manager, with no user or password in it. Secrets go in credentials."
	providerCredentialsNote = "Values of the definition's credentials, a map from credential key (credentials[].key in `variable.provider_presets`) to text. A key the definition does not declare fails with 400. Stored encrypted and never returned: credentialKeys shows which keys have a value."
	providerPathNote        = "Where in the source to read, for a definition that uses a path (pathRequired in `variable.provider_presets` says when it must be set): the path of the secret in a vault, without the mount for vault-kv2."
	providerPrefixNote      = "Text put before every key the provider yields, so that two providers do not collide: letters, digits and underscores, not starting with a digit (400 otherwise)."
	// unusedByTestNote: variable.provider_test takes the whole provider body
	// and reads only what reaching the source needs.
	unusedByTestNote = "Not used by the test."
)

// Notes several actions share. Sources are Arcane v3.2.1's
// backend/internal/variable (module.go, handler.go, service.go, model.go),
// types/env.go and types/base.go (SubmittedFields), pkg/projects/env.go
// (LoadEnvironment, loadAndMergeGlobalEnv, ParseNoInjectDirectives) and
// pkg/projects/load.go:560-592 (injectServiceConfiguration).
const (
	// service.go:79-84 validateVariableKey after strings.TrimSpace
	// (service.go:112, 165), classified ErrInvalidEnvKey, a 400.
	keyNote = "Name the variable takes in .env.global and that Compose files substitute as ${KEY}. Arcane trims surrounding whitespace, then requires [A-Za-z_][A-Za-z0-9_]* (400 otherwise)."
	// service.go:123-127 and 289-298: encrypted in the database,
	// globalVariableToDTO (service.go:807-808) reads it back empty. Up to
	// v3.4.1 resolveEffectiveVariables decrypted it into every .env.global.
	// Since v3.4.2 (#5573, ee62e23) explicitVariables marks it InMemory
	// (variable/service.go:341), WriteLocalEnvFile leaves it out of the file
	// and hands it to projects.SetRuntimeGlobalEnv (:719-723, :762). The
	// push carries the flag as types.Env's inMemory, which an agent's
	// WriteLocalEnvFile honors since v3.4.0 (for provider values,
	// variable/service.go:678 at v3.4.1), so only an older agent writes it.
	// bootstrap.go:291-300 refuses deploys until the manager's first SyncAll
	// (an agent waits for its manager), and a reconnected agent is pushed
	// again (environment/service.go:1240-1250).
	secretValueNote = "A secret value is stored encrypted and read back as an empty string. Since Arcane v3.4.2 each environment the variable applies to keeps it decrypted in memory only, never in its .env.global (older managers, and agents older than v3.4.0 under any manager, write it there in plain text). After a restart Arcane refuses deploys until its first sync has loaded it again: the manager's startup sync, or for an agent the push it gets when it connects again."
	// mergeVariableLayers and syncEnvironment (variable/service.go),
	// agentIP (builtins.go) and mergeRuntimeGlobalEnv
	// (pkg/projects/runtime_env.go) at Arcane v3.5.0 (#5475): a layer under
	// every other one, memory only, never injected, and left out of the push
	// to an agent that does not announce the capability. A remote agentIP is
	// the tunnel's RemoteAddr, which GRPCTunnelHandler (pkg/agent/server.go)
	// takes from the request, as agentHostInfo's publicIp is.
	builtinsNote = "Since Arcane v3.5.0 Compose files can also use two variables nobody defines: ${ARCANE_AGENT_NAME}, the environment's name, and ${ARCANE_AGENT_IP}. On a remote environment that is the address the agent's connection to the manager comes from (agentHost.publicIp in `environment.get`), which behind NAT, a proxy or a Docker bridge is not the host's own, and on the manager's own environment the address its Docker host's name resolves to. It stays unset when Arcane finds none. They are only substituted, never added to a container's environment by themselves, and an agent older than v3.5.0 does not get them."
	// service.go:697-731 normalizeScope.
	environmentsNote = "IDs of the environments the variable applies to, from `environment.list` (\"0\" is the local environment). Arcane trims them, drops empty and repeated ones, and fails with 400 when one does not exist."
	// WriteLocalEnvFile (service.go:548-552) writes "# arcane:noinject
	// KEY" for every variable with InjectIntoContainers false, and
	// loadAndMergeGlobalEnv (pkg/projects/env.go:188-206) keeps such keys
	// out of injectionVars, which injectServiceConfiguration adds to each
	// service and job that does not set the key itself.
	injectNote = "When true, every service and job of the projects (and since Arcane v3.3.0 of the Swarm stacks) on the environments it applies to also gets the variable in its container environment on the next deploy, unless the service sets that key itself. When false the variable is only substituted into Compose files as ${KEY}."

	// SyncAllBackground (service.go:383-399) writes the local file at
	// once, marks every remote target pending and pushes them in a
	// goroutine.
	backgroundSyncStep = "Remote environments show as pending in syncResults while the push runs in the background: read the outcome later with `variable.sync_status` and resend with `variable.sync` where it shows error or stays pending."
)

// overlay refines the generated declarations of the variable domain: discovery
// hints, narrative, and handlers for actions with behavior of their own.
var overlay = toolutil.Overlay{
	ActionList: {
		// handler.go:44-56, service.go:98-109 and loadVariables
		// (service.go:689-695, ordered by created_at, key, no paging),
		// globalVariableToDTO (service.go:807-820), PermVariablesList
		// (module.go:247), importVariables (service.go:641-687).
		// Provider values are a layer under these (service.go
		// resolveEffectiveVariables at v3.4.1) and never among them.
		Usage:          "Lists every global variable stored in Arcane (Compose projects, and since Arcane v3.3.0 Swarm stacks, read them from .env.global), oldest first and not paginated, each with id, key, value, isSecret, allEnvironments, environmentIds (empty when it applies to all environments), injectIntoContainers, createdAt and updatedAt. A secret's value reads as an empty string, never decrypted. It also lists the variables Arcane imported from a remote environment's own .env.global on its first sync, scoped to that environment. The variables a provider gives (Arcane v3.4.0 or later) are not in this list: variable.provider_list names them in lastKeys, they reach projects without being written to .env.global, and a variable of this list wins over a provider's of the same key. " + builtinsNote + " This list does not show them. The id is what variable.update and variable.delete take. Needs variables:list.",
		Aliases:        []string{"global env vars", "env.global", "shared environment variables"},
		RelatedActions: []string{ActionCreate, ActionUpdate, ActionDelete, ActionSyncStatus, ActionProviderList},
		NextSteps:      []string{"Pass the id of the variable to change or remove to `variable.update` or `variable.delete`.", "A key that projects get and this list lacks comes from a provider or from the project's own .env: look for it in lastKeys of `variable.provider_list`."},
	},
	ActionCreate: {
		// handler.go:58-73, service.go:111-154 (normalizeScope,
		// validateScopeConflict service.go:733-770 in a transaction),
		// resolveEffectiveVariables (service.go:272-313: a scoped variable
		// wins over an all-environments one with the same key), the
		// project .env merged after .env.global (pkg/projects/env.go:126-164).
		Usage:          "Creates a global variable that every project, and since Arcane v3.3.0 every Swarm stack (deployed or redeployed after the change), on the environments it applies to can read. key is required in practice (trimmed, [A-Za-z_][A-Za-z0-9_]*, 400 otherwise). Set allEnvironments=true, or name environmentIds (from environment.list, \"0\" is the local environment): one of the two is required, and an unknown environment fails with 400. The same key twice in an overlapping scope fails with 409, but a key may exist once for all environments and again scoped to some, and the scoped one wins there. By default the variable is only substituted into Compose files as ${KEY}. injectIntoContainers=true also puts it in the environment of every service and job of those projects, unless the service sets that key itself. A project's own .env overrides it for substitution. isSecret=true stores the value encrypted and reads it back empty, and since Arcane v3.4.2 the hosts keep it in memory only, never in their .env.global files (older managers, and agents older than v3.4.0, write it there in plain text). A secret kept in a vault or another external source can be added with variable.provider_create (Arcane v3.4.0 or later) instead: then do not create a variable of the same key here, it would win over the provider's. " + builtinsNote + " A variable created here with one of those keys wins over it. The local environment's file is rewritten at once and remote environments are pushed in the background (pending in syncResults). Running projects see the variable only after project.deploy (action up or redeploy). Returns variable and syncResults. Needs variables:create.",
		Aliases:        []string{"add global variable", "set global env var"},
		RelatedActions: []string{actionEnvironmentList, ActionList, ActionSyncStatus, ActionProviderCreate, actionProjectDeploy},
		Params: map[string]toolutil.ParamNote{
			"key":                  {Description: keyNote + " Required in practice: a missing or empty key fails with 400. The same key may exist once for all environments and once more per environment, never twice in an overlapping scope (409).", Example: exampleKey},
			"value":                {Description: "Value the variable takes. Left out or empty, the variable holds an empty string. " + secretValueNote, Example: exampleValue},
			"isSecret":             {Description: "When true, Arcane stores the value encrypted and reads it back as an empty string, and since Arcane v3.4.2 each environment the variable applies to keeps it in memory only, not in its .env.global (older managers, and agents older than v3.4.0, write it there decrypted). Defaults to false."},
			"allEnvironments":      {Description: "When true the variable applies to every environment and environmentIds is ignored. Defaults to false, and then environmentIds must name at least one environment (400 otherwise)."},
			"environmentIds":       {Description: environmentsNote + " Required unless allEnvironments is true. A variable scoped this way wins over an all-environments one with the same key on these environments.", Example: []any{exampleEnvironmentID}},
			"injectIntoContainers": {Description: injectNote + " Defaults to false."},
		},
		Example: map[string]any{"key": exampleKey, "value": exampleValue, "environmentIds": []any{exampleEnvironmentID}},
		NextSteps: []string{
			"Keep the id of the created variable, in the answer, for `variable.update` and `variable.delete`.",
			backgroundSyncStep,
			"Running projects only see the new variable after `project.deploy` with action up or redeploy.",
		},
	},
	ActionUpdate: {
		// handler.go:75-95 (SubmittedFields, types/base.go:139-150: a key
		// present in the body counts as sent, null included),
		// service.go:156-204, resolveUpdatedValue (service.go:206-236),
		// resolveUpdatedScope (service.go:238-253), validateScopeConflict.
		Usage:          "Changes a global variable by id (from variable.list). Only the fields sent change (null counts as sent), the others keep their stored values. environmentIds replaces the whole scope list, but it is ignored while the variable applies to all environments unless allEnvironments=false is sent with it, and allEnvironments=false that leaves no environment fails with 400, as does an unknown environment. isSecret=true without a value encrypts the current value, and isSecret=false on a secret needs a new value (400 otherwise). Since Arcane v3.4.2 a secret is kept out of every .env.global, in the memory of each environment's Arcane (older managers, and agents older than v3.4.0, protect it in Arcane's database and API only and write it to .env.global in plain text). injectIntoContainers switches between substitution only and also adding the variable to every service's environment. A key that clashes in an overlapping scope fails with 409, an unknown id with 404. Like variable.create it rewrites the local .env.global at once and pushes remote environments in the background, and running projects see the change only after project.deploy. A value replaces the stored one, which no action can read back on a secret variable, so a call with value needs confirm=true. Returns variable and syncResults. Needs variables:update.",
		RelatedActions: []string{ActionList, actionEnvironmentList, ActionSyncStatus, actionProjectDeploy},
		// A value replaces the stored one (resolveUpdatedValue), and a
		// secret's stored value is never read back (globalVariableToDTO,
		// and the agent-only materialized routes are allowlisted, so no
		// action reads .env.global), as registry.update's token and
		// podman_secret.update's value (D10). The rule cannot see whether
		// the stored variable is secret, so it asks whenever value is sent.
		Destructive:     new(true),
		DestructiveWhen: []toolutil.DestructiveCondition{{Param: "value", Present: true}},
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "The value sent replaces the stored one. On a secret variable no action can read the old value back, while a readable one shows its old value in variable.list.",
		},
		Params: map[string]toolutil.ParamNote{
			"id":                   {Description: "ID of the global variable to change, from `variable.list` or variable.id in the answer of `variable.create`. An unknown id fails with 404.", Example: exampleVariableID},
			"key":                  {Description: keyNote + " Omit it to keep the current key. A new key that already exists in an overlapping scope fails with 409.", Example: exampleKey},
			"value":                {Description: "New value of the variable. Omit it to keep the current value, encrypted or not. Sending it needs confirm=true, since a secret's old value cannot be read back. " + secretValueNote, Example: exampleValue},
			"isSecret":             {Description: "Omit it to keep the current setting. true without a value encrypts the current value, false on a secret variable requires a new value (400 otherwise)."},
			"allEnvironments":      {Description: "Omit it to keep the current scope. true makes the variable apply to every environment and ignores environmentIds. false needs environmentIds, or the variable's current environment list when it already had one (400 when that leaves none)."},
			"environmentIds":       {Description: environmentsNote + " Replaces the whole list. Ignored while the variable applies to all environments unless allEnvironments=false is sent too. When it is not ignored, an empty list or null fails with 400.", Example: []any{exampleEnvironmentID}},
			"injectIntoContainers": {Description: injectNote + " Omit it to keep the current setting."},
		},
		Example: map[string]any{"id": exampleVariableID, "value": exampleValue},
		NextSteps: []string{
			backgroundSyncStep,
			"Running projects only see the change after `project.deploy` with action up or redeploy.",
		},
	},
	ActionDelete: {
		// handler.go:97-110 (the answer holds syncResults only),
		// service.go:255-270 (404 when no row was deleted, scope rows go
		// in the same transaction), resolveEffectiveVariables.
		Usage:          "Permanently deletes a global variable by id (from variable.list), a secret's value included, and rewrites .env.global for every environment (local at once, remote environments in the background). An unknown id fails with 404. On their next deploy, projects on those environments resolve the key from an all-environments variable with the same key if one exists, then from a provider that gives it (Arcane v3.4.0 or later), and otherwise from their own .env or the Compose default. To change its value or scope use variable.update instead. Returns syncResults only. Needs variables:delete.",
		RelatedActions: []string{ActionList, ActionUpdate, ActionSyncStatus},
		Params: map[string]toolutil.ParamNote{
			"id": {Description: "ID of the global variable to delete, from `variable.list` or variable.id in the answer of `variable.create`. An unknown id fails with 404.", Example: exampleVariableID},
		},
		Example: map[string]any{"id": exampleVariableID},
		NextSteps: []string{
			backgroundSyncStep,
			"Running projects keep the old value until `project.deploy` with action up or redeploy.",
		},
	},
	ActionSync: {
		// handler.go:112-119, SyncAll (service.go:372-381: ForgetSyncState
		// on every target, so the unchanged-payload gate does not skip),
		// syncTargets (service.go:364-370) over
		// ListEnabledRemoteEnvironmentIDs (environment/children/proxy/
		// service.go:133-144: enabled, not "0", with an access token),
		// syncEnvironments (service.go:401-419: in parallel, 15 s each,
		// TunnelRegistry.Acquire failing records pending),
		// importRemoteLegacyVarsOnce (service.go:610-639) and
		// importVariables (service.go:641-687: keys the manager already
		// defines for that environment are skipped), WriteLocalEnvFile
		// and the agent's PUT handler writing the whole file
		// (service.go:533-608, handler.go:152-166). At v3.4.1 deliver and
		// syncEnvironment give the tunnel, the import and the push 15 s
		// each, the provider values go to memory (WriteLocalEnvFile,
		// projects.SetRuntimeGlobalEnv) and scopedEntries reads a provider
		// only when no values of it are held and no read of it failed in the
		// last fetchRetryDelay (2 min). That read has a timeout of its own
		// (pkg/providers/engine.go fetchTimeout, 2 min), before the push's.
		Usage:          "Pushes each environment's effective global variables now, the values of the providers in scope included, to the local environment and to every enabled remote environment with an agent token, all in parallel, resending even when nothing changed, and waits for them (up to 15 s for an agent's tunnel and 15 s for its push). Each environment's .env.global is rewritten as a whole from the manager's variables, so hand edits to that file are lost, while provider values, and since Arcane v3.4.2 secret variables, are only kept in the memory of the environment's Arcane. A provider's source is not read again, unless Arcane holds no values of it and no read of it failed in the last 2 minutes (such a read can take up to 2 minutes more). To read it now, use variable.provider_refresh. Use variable.sync to repair an environment that variable.sync_status shows as error or pending, since create, update and delete already sync on their own. The first push to a remote environment imports the keys already in its .env.global as variables scoped to that environment, except keys the manager already defines for it, whose remote value is replaced. Returns every recorded per-environment status: synced, error with its message, or pending for an agent whose tunnel was not ready within the wait. Needs variables:sync.",
		RelatedActions: []string{ActionSyncStatus, actionEnvironmentList, ActionProviderRefresh},
		NextSteps: []string{
			"An environment left in error could not take the push: check that it is reachable with `environment.test`, then run `variable.sync` again.",
			"An environment left pending had no ready agent tunnel within the wait: run `variable.sync` again once `environment.test` shows it online.",
			"Projects that are already running pick up the synced values only after `project.deploy` with action up or redeploy.",
		},
	},
	ActionSyncStatus: {
		// handler.go:121-128, SyncStatuses (service.go:421-433, sorted by
		// environmentId, environmentName never set), recordSyncPending and
		// recordSyncStatus (service.go:435-462), the startup SyncAll
		// (bootstrap.go:271-278), the health check's SyncEnvironment
		// (environment/service.go:1083) and ForgetSyncState
		// (environment/service.go:207-210), called by environment.sync
		// (service.go:818), pairing (handler.go:569, 619), a volume
		// backup policy change (policies/handler.go:116) and a delete
		// (service.go:612). At v3.4.1 a reconnecting agent drops its entry
		// too and is synced at once (environment/service.go:1229-1257,
		// #5467), and a provider without values is logged, not an error of
		// the sync (EffectiveLayers, RequireRuntimeGlobalEnv).
		Usage:          "Read-only: returns the last recorded global-variable sync result per environment, sorted by environmentId (environmentId, status synced, pending or error, error, lastSyncedAt), without pushing anything. The record is held only in memory: it is empty right after an Arcane restart until the startup sync records results, and an environment's entry is dropped when Arcane resets its sync state (environment.sync, pairing an agent, a volume backup policy change on it, its agent connecting again, or deleting it) until the next sync, health check or variable change records it again. pending means a background push after a variable or provider change has not finished, or that the agent's tunnel was not ready, in which case it stays pending until a later sync: since Arcane v3.4.1 one runs as soon as the agent connects again. synced says the push arrived, not that every provider could be read: that is lastError in variable.provider_list. Needs variables:read.",
		RelatedActions: []string{ActionSync, ActionList, ActionProviderList},
		NextSteps:      []string{"Where an environment shows error, or stays pending long after the change, resend with `variable.sync`."},
	},
	// Variable providers (Arcane v3.4.0, #4861): backend/internal/variable/
	// children/provider/{module,handler,service}.go, types/provider.go and
	// pkg/providers at v3.4.1. Credentials are not writeOnly in Arcane's
	// document: their name hides them in previews and questions
	// (toolutil secretName), and no answer returns them.
	ActionProviderPresets: {
		Usage:          "Lists the provider definitions Arcane ships, each with definition (id, name, kind, and the inputs and credentials it takes, with which are required) and source, its YAML. An id is the presetId of variable.provider_create: vault-kv2, infisical, doppler and onepassword-connect read those services, generic-http-json a JSON object over HTTP, and generic-container what a command in an image prints. A field with when is asked for only while the inputs it names have those values (the roleId and secretId of vault-kv2 with authMethod approle). pathRequired says that path must be set. The source is a starting point for a definition of your own, for a service these do not read. Needs Arcane v3.4.0 or later.",
		Aliases:        []string{"vault provider", "external secret sources"},
		RelatedActions: []string{ActionProviderCreate, ActionProviderValidate, ActionProviderTest},
		NextSteps:      []string{"Pass a preset's definition.id as presetId, with a value for each required input and credential, to `variable.provider_test` and then `variable.provider_create`."},
	},
	ActionProviderValidate: {
		Usage:          "Parses a provider definition (YAML) and returns it as Arcane reads it, without storing it, contacting anything or running an image. A definition that does not parse or breaks a rule fails with 400 and what is wrong. It checks the form only: whether it can fetch values is what variable.provider_test shows. Start from the source of a preset in variable.provider_presets. Needs Arcane v3.4.0 or later.",
		RelatedActions: []string{ActionProviderPresets, ActionProviderTest, ActionProviderCreate},
		Params: map[string]toolutil.ParamNote{
			// pkg/providers/definition.go ParseDefinition and
			// validateDefinition, template.go templateData, extract.go.
			"definition": {Description: "The definition as YAML text, at most 256 KiB, in the form of the source of `variable.provider_presets`: version 1, id, name, kind, inputs and credentials by key, and extract. Kind http needs an input baseUrl and a fetch step (method GET, POST or PUT, path, query, headers, json or form), and takes a login step whose capture keeps fields of its answer. Kind container needs image, and takes args, env and format (json or dotenv). Texts are Go templates over .inputs, .credentials, .path and .login. Each extract rule reads from, a dotted path with * for every item, as object true (its members) or as list with the paths of key and value, and a later rule wins. Write no secret into it: values go in credentials.", Example: exampleDefinition},
		},
		Example:   map[string]any{"definition": exampleDefinition},
		NextSteps: []string{"Pass the same text as definition to `variable.provider_test`, with values for its inputs and credentials, before saving it with `variable.provider_create`."},
	},
	ActionProviderList: {
		// Arcane's titles of these routes say only "a provider". Order of
		// the layers: EffectiveLayers (children/provider/service.go) and
		// mergeVariableLayers. The refusal: pkg/projects/runtime_env.go
		// RequireRuntimeGlobalEnv, whose list also holds "startup sync in
		// progress" until the first sync (bootstrap.go).
		Title:          "List variable providers",
		Usage:          "Lists the variable providers of the manager, oldest first and not paged: the external sources (a vault, an HTTP API, a container) whose values Arcane adds to the global variables of projects and stacks. Each has id, name, kind, presetId, inputs, credentialKeys, scope (allEnvironments, environmentIds), enabled, and the last fetch (lastFetchedAt, lastKeys, lastKeyCount, lastSkippedKeyCount, lastError). Credential values and the fetched values are never returned. Arcane keeps the values in memory and never writes them to .env.global. For one key a global variable wins over any provider, then a provider scoped to the environment over one for all of them, then the newer provider. Deploys in scope fail (secret provider values are not loaded, with the provider's name) while Arcane holds no values of an enabled provider (the first read since it was saved or changed, or since Arcane started, failed). After a later read fails, lastError is set but the last values stay in use. Needs Arcane v3.4.0 or later.",
		Aliases:        []string{"secret providers", "list vault providers"},
		RelatedActions: []string{ActionProviderGet, ActionProviderCreate, ActionProviderRefresh, ActionList},
		NextSteps:      []string{"A provider with lastError could not be read: try it with `variable.provider_test` and its id. When the test works, the source is back, and `variable.provider_refresh` reads it and lets deploys in scope work again, which neither a deploy nor an update without changes does at once. When it fails, fix the settings with `variable.provider_update`."},
	},
	ActionProviderGet: {
		Title:          "Get a variable provider",
		Usage:          "Reads one variable provider by id (from variable.provider_list): its settings and full definition, credentialKeys (the names of the credentials that have a stored value, never the values), lastKeys (the names of the variables the last successful fetch gave, keyPrefix included), lastSkippedKeyCount (keys left out because they are no variable names) and lastError, empty when the last read worked. An unknown id fails with 404. Needs Arcane v3.4.0 or later.",
		RelatedActions: []string{ActionProviderList, ActionProviderUpdate, ActionProviderRefresh},
		Params: map[string]toolutil.ParamNote{
			"id": {Description: "ID of the provider, from `variable.provider_list`.", Example: exampleProviderID},
		},
		Example:     map[string]any{"id": exampleProviderID},
		NoNextSteps: "The answer is the provider's stored settings and last fetch, a read that calls for nothing by itself.",
	},
	ActionProviderCreate: {
		Title: "Create a variable provider",
		// service.go Create and refetch, handler.go CreateProvider: saved
		// first, then fetched, then every environment synced. The address
		// rules are the HTTP client's (pkg/httpx/safe_remote.go
		// NewPrivateNetworkHTTPClient), so they show as a failed read.
		Usage:          "Saves a variable provider and reads it at once: the keys it yields become variables of the projects and stacks of the environments in scope, as global variables do, but are kept in memory and never written to .env.global. Requires name (unique, 409), presetId (from variable.provider_presets) or a definition of your own, the inputs and credentials it marks required, and a scope: allEnvironments true or environmentIds. A failed first fetch does not fail the call: the provider is saved with lastError, and every project and stack deploy in scope fails until a read works (a deploy reads no source itself), so try the settings with variable.provider_test first. The manager reads the source, whatever the scope, and passes the values to the agents, which need Arcane v3.4.0 too: an HTTP source must be reachable from the manager, and is not read at a loopback, link-local or cloud metadata address or through a redirect to another host. The container kind runs its image on the manager's own Docker. Returns provider and syncResults. Needs Arcane v3.4.0 or later.",
		Aliases:        []string{"add vault provider", "connect infisical", "connect doppler"},
		RelatedActions: []string{ActionProviderPresets, ActionProviderTest, ActionProviderList, ActionSyncStatus, actionEnvironmentList, actionProjectDeploy},
		Params: map[string]toolutil.ParamNote{
			"name":                 {Description: "Name of the provider, unique, at most 255 characters. Needed: without it the call fails with 400.", Example: exampleProviderName},
			"presetId":             {Description: "ID of a definition Arcane ships, definition.id in `variable.provider_presets`. Not needed with definition, which wins.", Example: examplePresetID},
			"definition":           {Description: "A definition of your own as YAML, checked with `variable.provider_validate`. Wins over presetId. The values of the credentials it declares go in credentials."},
			"inputs":               {Description: providerInputsNote, Example: exampleProviderInputs},
			"credentials":          {Description: providerCredentialsNote, Example: exampleProviderCredentials},
			"path":                 {Description: providerPathNote, Example: exampleProviderPath},
			"keyPrefix":            {Description: providerPrefixNote + " A key that with it is no variable name is skipped and counted in lastSkippedKeyCount.", Example: "VAULT_"},
			"allEnvironments":      {Description: "When true the values apply to every environment and environmentIds is ignored. Defaults to false, and then environmentIds must name at least one environment (400 otherwise)."},
			"environmentIds":       {Description: "IDs of the environments the values apply to, from `environment.list` (\"0\" is the local environment). Required unless allEnvironments is true.", Example: []any{exampleEnvironmentID}},
			"injectIntoContainers": {Description: injectNote + " Defaults to false."},
			"enabled":              {Description: "Defaults to true. A disabled provider is saved but not read, and gives no values."},
		},
		Example: map[string]any{
			"name": exampleProviderName, "presetId": examplePresetID, "inputs": exampleProviderInputs,
			"credentials": exampleProviderCredentials, "path": exampleProviderPath, "environmentIds": []any{exampleEnvironmentID},
		},
		NextSteps: []string{
			"Read provider.lastError and provider.lastKeys in the answer: an error means no values arrived and deploys in scope now fail, so fix the settings with `variable.provider_update`, or send enabled false with it until the source works.",
			"When the settings were right and the source was down, call `variable.provider_refresh` once it answers again: that reads it at once and lets deploys in scope work again, which neither a deploy nor an update without changes does.",
			"A remote environment has the values once `variable.sync_status` shows it synced.",
			"Running projects only see the values after `project.deploy` with action up or redeploy.",
		},
	},
	ActionProviderUpdate: {
		// service.go mergeConfig (:523-600): a new presetId, definition or
		// baseUrl input, or any input of the container kind, drops every
		// stored credential, and inputs replaces the whole map. A required
		// credential missing after that is ValidateValues' 400 (pkg/
		// providers/template.go), before anything is stored. Update fetches
		// only when sameFetch is false, dropping the cached values first
		// (refetch), and answers the stored row otherwise. Arcane's
		// description says only that omitted credential keys are kept.
		Title:          "Update a variable provider",
		Description:    "Update the submitted fields of a provider. Omitted credential keys are kept, unless its preset, definition or source changes",
		Usage:          "Changes a variable provider by id (from variable.provider_list): only the fields sent change. inputs replaces the whole map, so send every input. credentials changes only the keys sent, and an empty value clears that key. Changing presetId, definition or the baseUrl input, or any input of a container provider, drops every stored credential, so send them all again in the same call: without a required one it fails with 400 and saves nothing, while an optional one (the token of generic-http-json or generic-container) is lost without an error, as credentialKeys in the answer shows. Arcane reads an enabled provider again only when its preset, definition, inputs, credentials, path or keyPrefix changed. A failed read is then in lastError, not an error of the call, and leaves no values: every deploy in scope fails until a read works. Trying the change first with variable.provider_test, the id and the same fields, avoids that. When the source was down and answers again, variable.provider_refresh reads it at once, while this action with no changed setting does not. After any other change (name, enabled, the scope, injectIntoContainers) lastError and lastKeys are those of an earlier read, and enabling a provider brings back the values Arcane last read from it, however old (it reads the source then only when it holds none and no read failed in the last 2 minutes). Every environment is synced in both cases. Stored credentials cannot be read back, and the scope, path and keyPrefix decide which projects get which variables, so every call needs confirm=true except one that sends only name, or injectIntoContainers=true. Sending injectIntoContainers=false asks too: the variables then leave the environment of every service and job in scope at the next deploy, and are only substituted into Compose files. An unknown id fails with 404, a name already used with 409. Returns provider and syncResults. Needs Arcane v3.4.0 or later.",
		Aliases:        []string{"rotate vault token", "disable secret provider"},
		RelatedActions: []string{ActionProviderGet, ActionProviderTest, ActionProviderRefresh},
		DestructiveWhen: []toolutil.DestructiveCondition{
			{Param: "credentials", Present: true},
			{Param: "presetId", Present: true},
			{Param: "definition", Present: true},
			{Param: "inputs", Present: true},
			{Param: "path", Present: true},
			{Param: "keyPrefix", Present: true},
			{Param: "enabled", Present: true},
			{Param: "allEnvironments", Present: true},
			{Param: "environmentIds", Present: true},
			// Turning it off takes the variables out of the containers
			// (D10). Default true stands for a call
			// that leaves it out, which keeps the current setting, not for
			// a value Arcane uses.
			{Param: "injectIntoContainers", Values: []any{false}, Default: true},
		},
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "Stored credentials cannot be read back: the ones sent replace them, and a new preset, definition or baseUrl input (any input of a container provider) drops all that are not sent. Projects in scope stop getting the provider's values at their next deploy when it is disabled, no longer covers their environment or yields other keys, as a new path can, and a new keyPrefix renames every variable. With injectIntoContainers=false its variables also leave the environment of every service and job at their next deploy, and are only substituted into Compose files.",
			// Ten arguments can each make the call destructive, and they
			// come first in the question: the provider's id could be cut.
			Values: []string{"id", "enabled", "allEnvironments", "injectIntoContainers"},
			Lists:  []string{"environmentIds"},
		},
		Params: map[string]toolutil.ParamNote{
			"id":                   {Description: "ID of the provider to change, from `variable.provider_list`.", Example: exampleProviderID},
			"name":                 {Description: "New name, unique, at most 255 characters.", Example: exampleProviderName},
			"presetId":             {Description: "Another definition Arcane ships, from `variable.provider_presets`. A change drops every stored credential, and needs inputs too when the new one takes other keys (400 otherwise).", Example: examplePresetID},
			"definition":           {Description: "New definition of your own as YAML, in the form `variable.provider_validate` describes and checks. A change drops every stored credential, and needs inputs too when the new one takes other keys (400 otherwise). Write no secret into it."},
			"inputs":               {Description: providerInputsNote + " Replaces the whole map.", Example: exampleProviderInputs},
			"credentials":          {Description: providerCredentialsNote + " Keys left out keep their stored value, unless the call drops them (see usage), and an empty value clears the key.", Example: exampleProviderCredentials},
			"path":                 {Description: providerPathNote, Example: exampleProviderPath},
			"keyPrefix":            {Description: providerPrefixNote + " A new one renames every variable the provider gives, and an empty one takes the prefix away.", Example: "VAULT_"},
			"allEnvironments":      {Description: "true applies the values to every environment. false needs environmentIds, or the provider's current list when it had one."},
			"environmentIds":       {Description: "IDs of the environments the values apply to, from `environment.list`. Replaces the whole list. Ignored while the provider applies to all environments unless allEnvironments=false is sent too.", Example: []any{exampleEnvironmentID}},
			"injectIntoContainers": {Description: injectNote + " Omit it to keep the current setting. false needs confirm=true."},
			"enabled":              {Description: "false takes its values out of the variables of every environment in scope and keeps the provider, credentials included. Arcane then reads it only when `variable.provider_refresh` or `variable.provider_test` asks."},
		},
		Example: map[string]any{"id": exampleProviderID, "credentials": exampleProviderCredentials},
		NextSteps: []string{
			"After a change of the preset, definition, inputs, credentials, path or keyPrefix of an enabled provider, read provider.lastError in the answer: an error means it gives no values and deploys in scope fail. Correct the settings, or call `variable.provider_refresh` once a source that was down answers again.",
			"After enabling it or changing its scope, lastError is from an earlier read, and the values can be too: `variable.provider_refresh` reads the source now and shows whether it works.",
			"Running projects only see the change after `project.deploy` with action up or redeploy.",
		},
	},
	ActionProviderDelete: {
		Title:          "Delete a variable provider",
		Usage:          "Deletes a variable provider by id (from variable.provider_list) with its stored credentials and syncs every environment. Projects and stacks that read its values get the Compose default or nothing at their next deploy, unless a global variable or another provider in scope gives the same key. Deploys that failed because this provider had no values work again. The external source is not touched. An unknown id fails with 404. To pause it instead, send enabled false with variable.provider_update. Returns syncResults only. Needs Arcane v3.4.0 or later.",
		RelatedActions: []string{ActionProviderList, ActionProviderUpdate, ActionCreate},
		Params: map[string]toolutil.ParamNote{
			"id": {Description: "ID of the provider to delete, from `variable.provider_list`.", Example: exampleProviderID},
		},
		Example:   map[string]any{"id": exampleProviderID},
		NextSteps: []string{"Running projects keep the old values until `project.deploy` with action up or redeploy."},
	},
	ActionProviderRefresh: {
		Title:          "Refresh a variable provider",
		Usage:          "Reads a provider (id from variable.provider_list) again now and syncs the new values to the environments. Use it after a secret changed at the source, instead of waiting for the provider-refresh job (since Arcane v3.4.1, hourly by default: on v3.4.0 nothing reads a provider again on a schedule), and once a source that could not be read answers again: the read gives Arcane the values it lacked, and deploys in scope that were refused work again. A failed read answers 503 with the reason, which lastError keeps, and the last values stay in use. A disabled provider is read too, without giving its values to any project. An unknown id fails with 404. Returns provider and syncResults. Needs Arcane v3.4.0 or later.",
		Aliases:        []string{"refresh secrets", "sync vault"},
		RelatedActions: []string{ActionProviderGet, ActionProviderTest, ActionSyncStatus, "job.run"},
		Params: map[string]toolutil.ParamNote{
			"id": {Description: "ID of the provider to read again, from `variable.provider_list`.", Example: exampleProviderID},
		},
		Example:   map[string]any{"id": exampleProviderID},
		NextSteps: []string{"Running projects only see new values after `project.deploy` with action up or redeploy."},
	},
	ActionProviderTest: {
		Title:          "Test a variable provider",
		Usage:          "Tries provider settings without saving them: Arcane reads the source once, sending the credentials to it (or, for the container kind, running its image on the manager's Docker), and returns success, the names of the keys it yields, keyCount and skippedKeyCount, never the values. Send id alone to test a saved provider, id with other fields to test a change to it (they combine as in variable.provider_update), or no id for settings that are not saved yet. A failed read is an answer with success false and error, while settings Arcane refuses fail with 400 and an unknown id with 404. Only text, numbers and booleans become variables: objects, lists and null are passed over, and skippedKeyCount counts the keys that with keyPrefix are no variable names. A read takes at most 2 minutes, 30 s for each HTTP request, and 1 MiB. Needs Arcane v3.4.0 or later.",
		Aliases:        []string{"test vault connection"},
		RelatedActions: []string{ActionProviderCreate, ActionProviderUpdate, ActionProviderPresets},
		Params: map[string]toolutil.ParamNote{
			"id":                   {Description: "ID of a saved provider to test, from `variable.provider_list`. Left out, the settings sent are tested on their own.", Example: exampleProviderID},
			"name":                 {Description: unusedByTestNote, Example: exampleProviderName},
			"presetId":             {Description: "ID of a definition Arcane ships, definition.id in `variable.provider_presets`. Not needed with definition, which wins.", Example: examplePresetID},
			"definition":           {Description: "A definition of your own as YAML, in the form `variable.provider_validate` describes, to test before saving it."},
			"inputs":               {Description: providerInputsNote, Example: exampleProviderInputs},
			"credentials":          {Description: providerCredentialsNote + " They are sent to the source and not stored.", Example: exampleProviderCredentials},
			"path":                 {Description: providerPathNote, Example: exampleProviderPath},
			"keyPrefix":            {Description: providerPrefixNote + " The keys of the answer carry it.", Example: "VAULT_"},
			"allEnvironments":      {Description: unusedByTestNote},
			"environmentIds":       {Description: "IDs from `environment.list`. Not used by the test.", Example: []any{exampleEnvironmentID}},
			"injectIntoContainers": {Description: unusedByTestNote},
			"enabled":              {Description: unusedByTestNote},
		},
		Example: map[string]any{
			"presetId": examplePresetID, "inputs": exampleProviderInputs, "credentials": exampleProviderCredentials, "path": exampleProviderPath,
		},
		NextSteps: []string{
			"When success is true, save the same settings with `variable.provider_create`, or with `variable.provider_update` for a saved provider.",
			"When success is false, error says which step failed (login, fetch or the container) and how the source answered: correct the settings and call `variable.provider_test` again before saving them.",
		},
	},
}

// Specs returns the variable domain's catalog actions.
func Specs() []toolutil.ActionSpec {
	return overlay.MustApply(generatedSpecs())
}
