// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package registry

import "github.com/jmrplens/arcane-mcp/v3/internal/toolutil"

// Example values the examples share, with the shapes Arcane v3.2.1 uses
// (backend/internal/registry): a registry ID is a random version 4 UUID
// (database.BaseModel, uuid.New), a repository a path under the registry
// host as the catalog API lists it, and the ECR values the formats Arcane
// validates (helpers.go:34 ecrRegistryEndpointPattern: a 12-digit account in
// a private ECR endpoint) with the access key pair AWS documents as an
// example. None is a real instance or credential.
//
//nolint:gosec // G101: example values, not credentials
const (
	exampleRegistryID    = "3f6d2a8e-5b1c-4e7a-9d2f-8c4b6a1e0f37"
	exampleRegistryURL   = "registry.example.com"
	exampleRegistryUser  = "ci-bot"
	exampleRegistryToken = "example-registry-token"
	exampleRepository    = "acme/web"
	exampleTag           = "1.4.2"
	exampleECRURL        = "123456789012.dkr.ecr.eu-west-1.amazonaws.com"
	exampleAWSKeyID      = "AKIAIOSFODNN7EXAMPLE"
	exampleAWSSecret     = "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY"
	exampleAWSRegion     = "eu-west-1"
	exampleDescription   = "Private images built by CI"
	exampleTimestamp     = "2026-01-01T00:00:00Z"
)

// awsKeySource is where the access key ID of an ECR registry comes from: no
// action of the catalog issues it.
const awsKeySource = "issued by AWS IAM for a user allowed to call ecr:GetAuthorizationToken"

// Notes several actions share. Sources are Arcane v3.2.1's
// backend/internal/registry (module.go, handler.go, service.go, helpers.go,
// model.go), its children/browse (module.go, handler.go, service.go),
// pkg/registry/auth.go, pkg/pagination, pkg/handlerutil, types
// containerregistry.go, and the remote fan-out in internal/di/di.go:276-279,
// internal/environment/service.go:1302-1355 and
// internal/environment/children/proxy/service.go:253-288.
const (
	registryIDNote = "ID of the stored registry, from `registry.list` (the id of an item)."
	repositoryNote = "Full repository path on the registry host, as `registry.repositories` lists it (acme/web). When the registry URL carries a namespace path, the repository must start with it, or Arcane refuses it with 400."
	// browse/service.go:411-431 paginateNames over pkg/pagination
	// search.go (lower-cased substring) and sort.go (the one binding,
	// name, is also the fallback).
	browseSearch = "Case-insensitive substring matched against the names before paging. Empty lists them all."
	browseSort   = "Ignored in practice: the names are always sorted by name, in the direction order sets."
	// handlerutil.PaginationParams turns a limit below -1 into 20, then
	// paginateNames turns 0, -1 or above 100 into 100.
	browseLimit = "Page size, default 20 and at most 100. A value above 100, 0 or -1 gives 100, and one below -1 gives 20."

	// fanOutNote: handler.go:208-211 queues QueueRemoteSync, which pushes
	// the whole set to every remote environment with an access token and
	// only logs failures (environment/service.go:1302-1355).
	fanOutNote = " Arcane then pushes the manager's whole registry set to every remote environment in the background, whose pulls use their copy. A failure there is only logged: environment.sync pushes again."

	// browseErrorsNote: browse/service.go:251-273 classifyBrowseError,
	// mapped by common.ToAPIError (rejected credentials are 400, not 401,
	// since v3.2.0), and the lookup timeout of service.go:298-300.
	browseErrorsNote = " A registry that refuses the stored credentials answers 400 (the registry denied access with the configured credentials), a missing repository or tag 404, and an unreachable registry 503. The lookup is bounded by the registryTagTimeout setting (120 seconds by default)."

	// usedForNote: enabled registries only (loadEnabledRegistryEntries,
	// service.go:555). Pulls (image/service.go:835-855, PullImage callers
	// such as project deploys and the updater) walk GetRegistryAuthsForImage
	// (service.go:613-640) in the order of pkg/registry/auth.go:46-62
	// MatchingForImage, then pull anonymously. Update checks
	// (registryOperationWithCredentials, service.go:1266-1364) use the same
	// order and retry anonymously except on docker.io. Swarm deploys
	// (swarm/service.go:130) take only the first candidate
	// (GetRegistryAuthForImage, service.go:606-611). Project builds, the
	// compose step of deploys and vulnerability scans (project/service.go:1484,
	// vulnerability/service.go:301) get one AuthConfig per host key from
	// GetAllRegistryAuthConfigs (service.go:642-668), the query (no ORDER BY)
	// deciding which registry of a host wins.
	usedForNote = "Arcane uses an enabled registry's credentials for every image on its host: pulls, project deploys and builds, Swarm service deploys, image update checks and vulnerability scans. When several registries share a host, pulls and update checks try the one whose namespace path best matches the image first, then the others, then anonymously (except an update check on docker.io), while Swarm service deploys use only that best match, and project builds and vulnerability scans one login per host, whichever of them the database returns last."
)

// overlay refines the generated declarations of the registry domain: discovery
// hints, narrative, and handlers for actions with behavior of their own.
// Every route is manager-wide (not under /environments/{id}), registered in
// module.go:54-136 and browse/module.go:11-41.
var overlay = toolutil.Overlay{
	ActionList: {
		// handler.go:63-76, service.go:315-332: LIKE search on url,
		// username and description, sort by any sortable column of
		// model.go, pagination.PaginateAndSortDB (reflect.go:15-62).
		Usage: "Lists the registry credentials stored in Arcane. They are global to the Arcane manager, not per environment, and remote environments hold a copy. " +
			"Each item has id, url, host and namespace (the url split into its host and namespace path), username, description, registryType, insecure, enabled, repositoryNames, awsAccessKeyId and awsRegion, plus createdAt and updatedAt. " +
			"Each item's id is the registry id every other registry.* action takes. Tokens and AWS secrets are never returned. Needs registries:list.",
		Aliases:        []string{"private registries", "registry credentials"},
		RelatedActions: []string{ActionGet, ActionCreate, ActionRepositories, ActionPullUsage},
		Params: map[string]toolutil.ParamNote{
			"search": {Description: "Text matched with SQL LIKE within the url, username or description (case-insensitive for ASCII on the default SQLite database). Empty lists them all.", Example: "example.com"},
			"sort":   {Description: "Field to sort by: url, username, description, registryType, insecure, enabled, createdAt or updatedAt. Left out or any other value keeps the default order by id, which is random.", Example: "url"},
			"order":  {Description: "Sort direction, asc when left out. Only asc and desc in lower case count: any other value sorts ascending.", Example: "desc"},
			"limit":  {Description: "Registries per page, 20 when left out and at most 100. -1 returns every registry, and 0 or a value below -1 gives 20.", Example: 50},
		},
		Example:   map[string]any{"search": "example.com", "limit": 50},
		NextSteps: []string{"Pass an item's id to `registry.test` to check its stored login, or to `registry.repositories` to browse what the registry holds."},
	},
	ActionGet: {
		// handler.go:116-131, model_test.go: host and namespace are mapped
		// from the url (model.go Host and Namespace).
		Usage: "Returns one registry's stored settings, id from registry.list: url, host and namespace (the url split into its host and namespace path), username, description, insecure, enabled, registryType, repositoryNames, awsAccessKeyId and awsRegion, plus createdAt and updatedAt. " +
			"The token and AWS secret are never returned. An unknown id answers 404 Container registry not found. Read it before registry.update to see the stored values. Needs registries:read.",
		RelatedActions: []string{ActionList, ActionUpdate, ActionTest},
		Params: map[string]toolutil.ParamNote{
			"id": {Description: registryIDNote, Example: exampleRegistryID},
		},
		Example:   map[string]any{"id": exampleRegistryID},
		NextSteps: []string{"To change a setting, call `registry.update` with this id: send only the fields to change: the others, the token and AWS secret (not returned here) included, keep their stored values."},
	},
	ActionCreate: {
		// handler.go:92-114, service.go:345-413, helpers.go:34 and :62-71.
		Usage: "Stores a registry login. " + usedForNote + " Browsing with registry.repositories and registry.tags works even while it is disabled. " +
			`For registryType "generic" pass a non-empty username and token. For "ecr" pass awsRegion plus awsAccessKeyId and awsSecretAccessKey together, ` +
			"or both empty to use the default AWS credential chain of the Arcane host. An ecr url must be a private ECR endpoint over HTTPS (see url) with insecure: false. " +
			"Arcane does not refuse a second registry for the same url. A refused field answers 400 naming it. " +
			"insecure: true lets Arcane browse a plain-HTTP registry, while pulls follow the Docker daemon's own insecure-registries setting. repositoryNames are the namespaces offered as push targets for builds. " +
			"Returns the stored registry with its id, without the token." + fanOutNote + " Needs registries:create.",
		Aliases:        []string{"add registry", "add registry credentials"},
		RelatedActions: []string{ActionTest, ActionRepositories, ActionList, "image.pull"},
		Params: map[string]toolutil.ParamNote{
			"url": {
				Description: "Registry address: a host (with a port if needed) with an optional https:// or http:// scheme and an optional namespace path (ghcr.io/acme). Arcane uses the credentials for every image on that host, preferring the registry whose namespace path matches the image, and a namespace path also limits `registry.repositories` to repositories under it. Docker Hub is docker.io (index.docker.io and registry-1.docker.io are the same host). For ecr it must be a private ECR endpoint: 12-digit-account.dkr.ecr.region.amazonaws.com (also dkr.ecr-fips and .amazonaws.com.cn) or the dual-stack 12-digit-account.dkr-ecr.region.on.aws, with no scheme or https://, optionally :443, and no path.",
				Example:     exampleRegistryURL,
			},
			"username": {Description: "Login user name. Required (non-empty) for generic, ignored and stored empty for ecr.", Example: exampleRegistryUser},
			"token":    {Description: "Password or access token for the login. Required (non-empty) for generic, ignored for ecr. Stored encrypted and never returned."},
			"description": {
				Description: "Free text shown with the registry, trimmed. Left out stores none.",
				Example:     exampleDescription,
			},
			"insecure": {Description: "true lets Arcane browse the registry over plain HTTP (repositories, tags, tag deletes). Pulls and `registry.test` go through the Docker daemon, which follows its own insecure-registries setting. Left out means false. An ecr registry refuses true."},
			"enabled":  {Description: "Whether Arcane uses the credentials for pulls, update checks and the Docker Hub rate-limit check. Left out means true."},
			"registryType": {
				Description: "generic (user name and token) or ecr (Amazon ECR, logged in with AWS credentials), case-insensitive. Left out or an empty string means generic, another value answers 400. It cannot change after creation.",
				Example:     "generic",
			},
			"repositoryNames": {
				Description: "Repository namespaces offered as push targets when building images. Entries are trimmed, empty ones dropped and duplicates removed, and each must be a valid repository path (lower case). Left out, null or an empty array stores none.",
				Example:     []any{exampleRepository},
			},
			"awsAccessKeyId": {
				Description: "AWS access key ID for ecr, paired with awsSecretAccessKey: both set, or both empty to use the default AWS credential chain of the Arcane host (environment, shared config, task role, instance profile). Ignored for generic.",
				Example:     exampleAWSKeyID,
				ExternalID:  awsKeySource,
			},
			"awsSecretAccessKey": {
				Description: "AWS secret access key for ecr, paired with awsAccessKeyId (both or neither). Stored encrypted and never returned. Ignored for generic.",
			},
			"awsRegion": {
				Description: "AWS region of the ECR registry. Required (non-empty) for ecr, ignored for generic.",
				Example:     exampleAWSRegion,
			},
		},
		Example: map[string]any{
			"url": exampleRegistryURL, "username": exampleRegistryUser, "token": exampleRegistryToken,
			"description": exampleDescription, "insecure": false, "enabled": true, "registryType": "generic",
			"repositoryNames": []any{exampleRepository},
		},
		NextSteps: []string{"Check the stored login with `registry.test`, using the id in the answer."},
	},
	ActionUpdate: {
		// handler.go:133-155, service.go:415-530 (fields by
		// SubmittedFields, types/base.go:139), pkg/validation
		// ValidateCredentialTargetChange compared by host only
		// (normalizeRegistryServerAddress, kit registry.Normalize).
		Usage: "Changes a registry (id from registry.list). Only the fields sent change (Arcane v3 updates by the fields submitted), the others keep their stored values. " +
			`token: "" also keeps the stored token, but moving url to another host requires the token again (the AWS keys for ecr), while a new namespace path on the same host does not. registryType cannot change. ` +
			"A value for description or repositoryNames replaces the stored one (an empty string, [] or null clears it). enabled: false stops Arcane using the credentials without deleting them. " +
			"A refused field answers 400 naming it, an unknown id 404. Returns the updated registry." + fanOutNote + " Needs registries:update.",
		RelatedActions: []string{ActionGet, ActionTest, ActionList, "environment.sync"},
		// A token or AWS secret replaces a stored value no action reads
		// back, and awsAccessKeyId "" drops the stored AWS secret
		// (service.go:481-510), as podman_secret.update replaces a value
		// no route reads back (D10). The rule cannot see the registry's
		// type or tell "" from a value, so it asks whenever one is passed.
		Destructive: new(true),
		DestructiveWhen: []toolutil.DestructiveCondition{
			{Param: "token", Present: true},
			{Param: "awsSecretAccessKey", Present: true},
			{Param: "awsAccessKeyId", Present: true},
		},
		ConfirmNote: &toolutil.ConfirmNote{
			Text: `A non-empty token or awsSecretAccessKey replaces the stored one, which no action can read back, and awsAccessKeyId "" drops the stored AWS secret. An empty token or secret keeps the stored one, and the AWS fields are ignored on a generic registry.`,
			// The host the new secret goes to.
			Values: []string{"url"},
		},
		Params: map[string]toolutil.ParamNote{
			"id": {Description: registryIDNote, Example: exampleRegistryID},
			"url": {
				Description: "New registry address (host, optional scheme and namespace path). Left out keeps the stored one, an empty string is refused. Moving to another host needs the token again (generic) or both AWS keys (ecr) when such a secret is stored, and an ecr url must stay a private ECR endpoint.",
				Example:     exampleRegistryURL,
			},
			"username": {Description: "Login user name for generic. Left out keeps the stored one, and the result may not be empty. Ignored for ecr."},
			"token":    {Description: "New password or access token for generic, replacing the stored one. Left out or an empty string keeps the stored token. Ignored for ecr."},
			"description": {
				Description: "Free text shown with the registry, trimmed. Left out keeps the stored text, an empty string clears it.",
				Example:     exampleDescription,
			},
			"insecure":     {Description: "true lets Arcane browse the registry over plain HTTP. Left out keeps the stored value. An ecr registry refuses true."},
			"enabled":      {Description: "false stops Arcane using the credentials for pulls and update checks without deleting them. Left out keeps the stored value."},
			"registryType": {Description: "Must match the stored type (generic or ecr, case-insensitive), which cannot change: another value answers 400. Left out skips the check, an empty string means generic."},
			"repositoryNames": {
				Description: "Repository namespaces offered as push targets when building images, replacing the stored list. Left out keeps it, an empty array or null clears it. Each entry must be a valid repository path.",
				Example:     []any{exampleRepository},
			},
			"awsAccessKeyId": {
				Description: "AWS access key ID for ecr. Left out keeps the stored one. An empty string switches to the default AWS credential chain and drops the stored secret. Setting one needs a secret, sent or already stored. Ignored for generic.",
				Example:     exampleAWSKeyID,
				ExternalID:  awsKeySource,
			},
			"awsSecretAccessKey": {Description: "New AWS secret access key for ecr, replacing the stored one. Left out or an empty string keeps the stored secret while an access key ID remains set (without one the secret is dropped). Ignored for generic."},
			"awsRegion":          {Description: "AWS region of the ECR registry. Left out keeps the stored one, and the result may not be empty for ecr. Ignored for generic.", Example: exampleAWSRegion},
		},
		Example: map[string]any{
			"id": exampleRegistryID, "description": exampleDescription, "enabled": false, "repositoryNames": []any{exampleRepository},
		},
		NextSteps: []string{"After a new url, token or AWS key, check the login with `registry.test`."},
	},
	ActionDelete: {
		// handler.go:157-166, service.go:532-542.
		Usage: "Deletes stored registry credentials (id from registry.list). Arcane then tries the other stored registries of that host, if any, and otherwise pulls from it anonymously. An unknown id answers 404 Container registry not found. " +
			"To stop using the credentials but keep them, set enabled: false with registry.update instead." + fanOutNote + " Needs registries:delete.",
		RelatedActions: []string{ActionList, ActionUpdate},
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "The registry and its stored token or AWS secret are deleted for good, on this manager and on every remote environment at the next push. No action reads the secret back, so creating it again needs the credentials from their source.",
		},
		Params: map[string]toolutil.ParamNote{
			"id": {Description: registryIDNote, Example: exampleRegistryID},
		},
		Example:     map[string]any{"id": exampleRegistryID},
		NoNextSteps: "The answer is only a confirmation message: the credentials are gone and nothing carries over.",
	},
	ActionTest: {
		// handler.go:168-197, service.go:845-877 (RegistryLogin on the
		// manager's own daemon, username and token trimmed).
		Usage: "Logs in through the Arcane manager's local Docker daemon (not a remote environment's) with the stored credentials (id from registry.list), so the registry must be reachable " +
			"from that daemon, over TLS the daemon trusts (Docker uses plain HTTP only for 127.0.0.0/8 and its configured insecure registries). The daemon keeps no login. " +
			`ECR registries first obtain a token from AWS, which Arcane stores encrypted in the registry for reuse. Success returns "Authentication succeeded" ("ECR authentication succeeded" for ECR). A registry without a user name and token (only possible through registry.sync) answers "Registry saved (no credentials to test)" without a login. ` +
			`A refused login or an unreachable registry answers 400 Registry test failed: registry login failed, a failed AWS token 400 failed to obtain ECR token, an unknown id 404. Needs registries:test.`,
		Aliases:        []string{"docker login", "check registry credentials"},
		RelatedActions: []string{ActionList, ActionUpdate, ActionCreate},
		Params: map[string]toolutil.ParamNote{
			"id": {Description: "ID of the stored registry whose login to try, from `registry.list`.", Example: exampleRegistryID},
		},
		Example:     map[string]any{"id": exampleRegistryID},
		NoNextSteps: "The answer is only the login result message: it hands nothing on, and a failed login comes back as an error instead.",
	},
	ActionPullUsage: {
		// handler.go:78-90, service.go:670-817; RecordImagePull is called
		// only by internal/image/service.go:544 PullImage on this
		// instance's daemon.
		Usage: "Takes no parameters and returns one entry per configured registry with registryId, provider (dockerhub, ecr or generic), registry (its host), displayName and observedPulls, " +
			"the successful pulls from that host through this manager's own Docker daemon (image.pull, project deploys, container creates, the updater and backups on the local environment). Pulls on a remote environment are counted by that agent, not here. " +
			"Live Docker Hub rate-limit figures (limit, remaining, used, windowSeconds, source) are fetched only for enabled docker.io registries, with their credentials (authMethod credential) or anonymously (authMethod anonymous), " +
			`and cached for 30 minutes (see checkedAt). Other registries report authMethod "unknown" and no limits, and a failed check is reported in error. Needs registries:read.`,
		Aliases:        []string{"docker hub rate limit", "pull rate limit"},
		RelatedActions: []string{ActionList, "image.pull"},
		NextSteps:      []string{"When remaining runs low on a docker.io entry probed anonymously (authMethod anonymous), add a Docker Hub user name and token to that registry with `registry.update`, so Arcane authenticates its pulls."},
	},
	ActionToolsVersions: {
		// registry/service.go:1661-1679 ListToolsImageVersions (Arcane
		// v3.4.1): the image's tags that are versions, newest first, and
		// the version label of the image tagged latest. Settings.ToolsImage
		// (settings/model.go:447) is what volume helpers and workspaces,
		// project and volume backups and Trivy scans run. The setting is
		// checked for its syntax alone (settings/model.go:424, IsToolsVersion
		// in pkg/volumes/helper.go:66), and a failed pull ends in Arcane's
		// own image (ResolveHelperImage there, getVolumeHelperImage in
		// volume/helpers.go:96) or in an error (EnsureImage of the Trivy
		// service). All three use a local copy unless toolsImageAlwaysPull
		// (off by default) is on.
		Usage:          "Lists the published versions of Arcane's tools image, the helper image Arcane runs on each environment for volume browsing and volume workspaces, volume and project backups and Trivy scans. versions holds the stable releases (such as 1.4.0, no v, no pre-releases), newest first, and latest the version the latest tag stands for now (empty when it cannot be read). registry picks where to look, ghcr.io (the default) or docker.io, asked by the Arcane instance of environmentId, so it also shows whether that instance reaches the registry: one that cannot be reached or refuses fails with 502. Use it to choose a value for the toolsImageVersion setting of that environment. It does not say which version is in use (read the setting with settings.environment_get). For the tags of your own registries use registry.tags. Needs Arcane v3.4.1 or later.",
		Aliases:        []string{"arcane tools image versions", "helper image versions"},
		RelatedActions: []string{"settings.environment_get", "settings.environment_update", ActionTags},
		Params: map[string]toolutil.ParamNote{
			"registry": {Description: "Registry to ask: ghcr.io (the default) or docker.io, the two Arcane publishes the image to. Ask the one the environment's toolsImageRegistry setting names.", Example: "ghcr.io"},
		},
		Example:   map[string]any{"registry": "ghcr.io"},
		NextSteps: []string{"To pin one of the versions, set toolsImageVersion to it with `settings.environment_update`. The setting takes latest or any release version written like 1.4.0, and Arcane does not check that the version is published, so use one this list holds: when the image cannot be pulled, Trivy scans fail, and volume and backup helpers run on Arcane's own image instead. With latest, a copy already on the host is reused, however old, until the toolsImageAlwaysPull setting is on."},
	},
	ActionRepositories: {
		// browse/handler.go:89-105, browse/service.go:90-119 (names cached
		// 30 seconds, browseListCacheTTL), resolve at service.go:281-297.
		Usage: "Lists repository names through the registry's catalog API (/v2/_catalog) with the stored credentials (an ECR token for ecr), or anonymously without them, even while the registry is disabled. id from registry.list. " +
			"Only repositories under the namespace path of the registry URL are returned, and registries without a catalog API (Docker Hub, for one) fail. The names are cached for 30 seconds, so a repository pushed meanwhile may show late." + browseErrorsNote + " " +
			"Pass a returned name as repository to registry.tags or registry.tag_delete. Needs registries:browse.",
		Aliases:        []string{"registry catalog"},
		RelatedActions: []string{ActionList, ActionTags},
		Params: map[string]toolutil.ParamNote{
			"id":     {Description: "ID of the stored registry to browse, from `registry.list`.", Example: exampleRegistryID},
			"search": {Description: browseSearch},
			"sort":   {Description: browseSort},
			"limit":  {Description: browseLimit},
		},
		Example:   map[string]any{"id": exampleRegistryID, "search": "acme/", "limit": 100},
		NextSteps: []string{"Pass a returned name as repository to `registry.tags` to see its tags and digests."},
	},
	ActionTags: {
		// browse/service.go:122-168 and tagDetails :321-409.
		Usage: "Lists the tags of one repository (a full name from registry.repositories, including any namespace of the registry URL, id from registry.list) " +
			"with digest, mediaType, size (the sum of the platforms' config and layers), platforms (os, architecture, variant, digest and size, sorted, attestation entries left out), and created for single-platform images. " +
			"Manifest details are fetched only for the current page (limit, default 20). A tag whose manifest cannot be read carries error instead of failing the list. Tags with the same digest are one manifest, which registry.tag_delete removes together. " +
			"The tag names are cached for 30 seconds, except that registry.tag_delete refreshes them." + browseErrorsNote + " Needs registries:browse.",
		Aliases:        []string{"crane ls"},
		RelatedActions: []string{ActionRepositories, ActionTagDelete},
		Params: map[string]toolutil.ParamNote{
			"id":         {Description: "ID of the stored registry to browse, from `registry.list`.", Example: exampleRegistryID},
			"repository": {Description: repositoryNote, Example: exampleRepository},
			"search":     {Description: browseSearch},
			"sort":       {Description: browseSort},
			"limit":      {Description: browseLimit},
		},
		Example:   map[string]any{"id": exampleRegistryID, "repository": exampleRepository},
		NextSteps: []string{"To remove an image from the registry, pass its tag to `registry.tag_delete`. Every tag with the same digest goes with it, so compare the digests first."},
	},
	ActionTagDelete: {
		// browse/service.go:170-206: HEAD the tag, then DELETE the
		// manifest by digest.
		Usage: "Deletes the manifest by digest in the remote registry, so every other tag of the same image disappears too. Irreversible. " +
			"repository from registry.repositories, tag from registry.tags. The registry must allow deletes (a registry that refuses them answers 400 the registry does not allow this operation) and the stored credentials need delete rights. " +
			"Returns the deleted digest. The blobs stay in the registry's storage until its own garbage collection runs. It does not touch images on any Docker host: use image.delete for those." + browseErrorsNote + " Needs registries:delete-tags.",
		Aliases:        []string{"delete image from registry"},
		RelatedActions: []string{ActionTags, ActionRepositories, "image.delete"},
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "The manifest is deleted from the registry by digest, so every tag on the same digest goes with it, and the image can only come back by pushing it again.",
		},
		Params: map[string]toolutil.ParamNote{
			"id":         {Description: "ID of the stored registry that holds the repository, from `registry.list`.", Example: exampleRegistryID},
			"repository": {Description: repositoryNote, Example: exampleRepository},
			"tag": {
				Description: "Tag whose manifest to delete, from `registry.tags`. Arcane resolves it to its digest and deletes that, so every tag on the same digest goes too.",
				Example:     exampleTag,
			},
		},
		Example:     map[string]any{"id": exampleRegistryID, "repository": exampleRepository, "tag": exampleTag},
		NoNextSteps: "The answer is the deleted digest: the manifest and every tag on it are gone, and nothing follows from it.",
	},
	ActionSync: {
		// handler.go:199-206, service.go:1446-1531. Unlike create and
		// update it checks no ECR endpoint and no required credential, and
		// getOrRefreshECRToken (service.go:1620-1623) refuses a bad ECR
		// endpoint when the token is first needed.
		Usage: "Agent-side endpoint a manager uses to push its registries: the given list REPLACES this instance's registries, matched by id, " +
			"and every registry not in it is deleted (an empty list or null deletes them all). Each item needs id, url, username, the plain-text token (an empty token clears the stored one), insecure, enabled, registryType, repositoryNames, createdAt and updatedAt. " +
			"An item equal to the stored registry is left untouched. Unlike registry.create, nothing checks that a generic item has credentials or that an ecr url is an ECR endpoint (such an ecr registry is refused later, when Arcane first needs its token). " +
			"To push registries to an environment use environment.sync instead. registry.create, update and delete already propagate in the background. Needs registries:update.",
		RelatedActions: []string{"environment.sync", ActionList},
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "Every registry of this instance missing from the list is deleted with its stored secret, and each listed one is overwritten with the values sent, an empty token or AWS secret clearing the stored one.",
		},
		Params: map[string]toolutil.ParamNote{
			"registries": {Description: "The complete set of registries this instance must hold, as the manager stores them, with secrets in plain text. Registries not in it are deleted, and an empty array or null deletes them all."},
			"registries[].id": {
				Description: "ID the registry keeps on this instance, normally the manager's from `registry.list`. An existing registry with this ID is overwritten, otherwise one is created with it.",
				Example:     exampleRegistryID,
			},
			"registries[].url":         {Description: "Registry address (host, optional scheme and namespace path), stored as sent.", Example: exampleRegistryURL},
			"registries[].username":    {Description: "Login user name for generic, stored as sent. Ignored and stored empty for ecr."},
			"registries[].token":       {Description: "Plain-text password or token for generic, stored encrypted. An empty string clears the stored token. Ignored for ecr."},
			"registries[].description": {Description: "Free text shown with the registry, trimmed. null or leaving it out stores none.", Example: exampleDescription},
			"registries[].insecure":    {Description: "true lets Arcane browse the registry over plain HTTP. Stored as sent."},
			"registries[].enabled":     {Description: "Whether this instance uses the credentials for pulls. Stored as sent."},
			"registries[].registryType": {
				Description: "generic or ecr, case-insensitive. An empty string means generic, another value answers 400. Unlike `registry.update`, a sync may change it.",
				Example:     "generic",
			},
			"registries[].repositoryNames": {Description: "Repository namespaces offered as push targets when building images, replacing the stored list. Each entry must be a valid repository path, and null stores none.", Example: []any{exampleRepository}},
			"registries[].awsAccessKeyId": {
				Description: "AWS access key ID for ecr. Empty means the default AWS credential chain of this instance. Ignored for generic.",
				Example:     exampleAWSKeyID,
				ExternalID:  awsKeySource,
			},
			"registries[].awsSecretAccessKey": {Description: "Plain-text AWS secret access key for ecr, stored encrypted. Empty clears the stored secret. Ignored for generic."},
			"registries[].awsRegion":          {Description: "AWS region of the ECR registry. Ignored for generic.", Example: exampleAWSRegion},
			"registries[].createdAt":          {Description: "Required by the schema but not stored: Arcane keeps the existing creation time, or the current time for a new registry.", Example: exampleTimestamp},
			"registries[].updatedAt":          {Description: "Required by the schema but not stored: Arcane sets the current time whenever it saves a changed registry.", Example: exampleTimestamp},
		},
		Example: map[string]any{"registries": []any{map[string]any{
			"id": exampleRegistryID, "url": exampleRegistryURL, "username": exampleRegistryUser, "token": exampleRegistryToken,
			"description": exampleDescription, "insecure": false, "enabled": true, "registryType": "generic", "repositoryNames": []any{},
			"createdAt": exampleTimestamp, "updatedAt": exampleTimestamp,
		}}},
		NoNextSteps: "The answer is only a confirmation message: the instance now holds exactly the registries sent.",
	},
}

// Specs returns the registry domain's catalog actions.
func Specs() []toolutil.ActionSpec {
	return overlay.MustApply(generatedSpecs())
}
