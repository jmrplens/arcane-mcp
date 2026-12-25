// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package image

import "github.com/jmrplens/arcane-mcp/v3/internal/toolutil"

// Example values the examples share, each in the shape Arcane v3.2.1 (or
// the Docker daemon behind it) issues and none of a real instance: an image
// ID is sha256: and 64 hex digits (Docker's content digest), a build record
// ID a version 4 UUID (database.BaseModel, uuid.New), and an upload session
// ID the name of the session directory upload.CreateSession makes with
// acfs.MkdirTemp (internal/upload/service.go:104 at v3.2.1). References
// live under example.com, and the registry token says what it is: its
// format is the registry's own, not Arcane's.
const (
	exampleImageID       = "sha256:b73e6c72d6e76cdf18b5d47eb5a01ab76c8da3ecfabaf015a595df8b859764c0"
	exampleImageRef      = "nginx:1.27-alpine"
	exampleBuildID       = "6b265938-8924-4f67-8ffe-a1f2ecd164ac"
	exampleUploadID      = "56071bd5d5c85cc5"
	exampleRepository    = "registry.example.com/team/web"
	exampleBuildTag      = "registry.example.com/team/web:1.4.0"
	exampleBuildContext  = "/builds/web"
	exampleRegistryHost  = "registry.example.com"
	exampleRegistryUser  = "deploy-bot"
	exampleRegistryToken = "example-registry-token"
)

// actionVulnerabilityImageScan scans an image these actions show or patch.
const actionVulnerabilityImageScan = "vulnerability.image_scan"

// exampleCredential is one registry credential of image.pull, as Arcane's
// containerregistry.Credential takes it.
var exampleCredential = map[string]any{
	"url": exampleRegistryHost, "username": exampleRegistryUser, "token": exampleRegistryToken, "enabled": true,
}

// overlay refines the generated declarations of the image domain: discovery
// hints, narrative, and handlers for actions with behavior of their own.
var overlay = toolutil.Overlay{
	ActionList: {
		Rendering:      toolutil.RenderHint{Columns: []string{"id", "repoTags", "size", "inUse", "created"}, Empty: "No images match. If search, inUse, updates, hardened or label was set, drop it to widen the list. Otherwise this environment has no local images, and `image.pull` fetches one."},
		Usage:          "Pages through the environment's local images (start, limit, default 20). Search matches repo, tag, ID, the first repo tag and pinned references, sort takes repo, tag, size, created, inUse or vulnerabilities. inUse=true/false filters by container use, updates reads the stored results of image_update checks, hardened keeps Docker Hardened Images (true/false or a support status) and label keeps images with a label key or key=value. Each item gives id (sha256), repo, tag, repoTags, size, labels, inUse, usedBy and, when recorded or present, updateInfo, vulnerabilityScan and hardened (the image's Docker Hardened Image metadata).",
		Aliases:        []string{"docker images", "docker image ls"},
		RelatedActions: []string{ActionGet, ActionCounts, ActionDelete, "image_update.check_images", actionVulnerabilityImageScan},
		Params: map[string]toolutil.ParamNote{
			"updates":  {Description: "Keeps images by the stored result of their update check (`image_update.check_images`): true or has_update (an update is available), false (none found, never checked included), up_to_date (checked, no update, no error), error, or unknown (never checked). Several values separated by commas match any of them.", Example: "has_update"},
			"hardened": {Description: "Keeps Docker Hardened Images (those with a com.docker.dhi.name label): true or false, or a support status read from their end-of-life date: supported, ending_soon (within 30 days), end_of_life, or unknown (no date). Several values separated by commas match any of them.", Example: "ending_soon"},
			"label":    {Description: "Keeps images with this label: a key alone, or key=value for an exact value. A comma is part of the value, not a list separator.", Example: "org.opencontainers.image.vendor=Example"},
		},
		Example:   map[string]any{"inUse": "false", "sort": "size", "order": "desc"},
		NextSteps: []string{"Pass an item's id to `image.get` to inspect it or to `image.delete` to remove it."},
	},
	ActionGet: {
		Rendering:      toolutil.RenderHint{KeyFields: []string{"id", "repoTags", "size", "created", "architecture", "os"}},
		Usage:          "Inspects one local image. imageId takes the ID from image.list or a reference such as busybox:1.37 or ghcr.io/org/app:1 (references with a slash work through agent and edge environments too), and an unknown image gives 404. Returns the full sha256 id, repoTags, repoDigests (empty for images never pulled or pushed), created, author, config (env, cmd, workingDir, volumes and exposedPorts only: no entrypoint or labels, which image.list gives), architecture, os, size, rootFs layers, the pinnedReferences containers use, updateInfo when an update check is stored, and hardened for a Docker Hardened Image.",
		Aliases:        []string{"docker image inspect", "docker inspect image"},
		RelatedActions: []string{ActionList, ActionHistory, ActionAttestations, actionVulnerabilityImageScan},
		Params: map[string]toolutil.ParamNote{
			"imageId": {Description: "Image to inspect: its id from `image.list` (sha256: and 64 hex digits, or a unique prefix) or a reference such as nginx:1.27-alpine.", Example: exampleImageID},
		},
		Example:     map[string]any{"imageId": exampleImageRef},
		NoNextSteps: "The answer is the image's inspection, read-only data. Its id is the value the other image and vulnerability actions take, already listed as related actions.",
	},
	ActionCounts: {
		Usage:          "Returns imagesInuse, imagesUnused, totalImages, totalImageSize (bytes), hardenedEndingSoon and hardenedEndOfLife (Docker Hardened Images whose end of life is within 30 days, or past) for the environment, a cheap overview before image.prune. Use image.list for the images themselves.",
		RelatedActions: []string{ActionList, ActionPrune},
		Example:        map[string]any{},
		NextSteps:      []string{"When imagesUnused is high, `image.prune` removes unused images (dangling=true only the untagged ones) and reports the bytes reclaimed."},
	},
	ActionPull: {
		Usage:          "Pulls imageName (e.g. nginx or ghcr.io/org/app) at tag (Docker uses latest when no tag is given) and waits for the pull to finish, within the dockerImagePullTimeout setting (600 seconds by default). The result has status completed, activityId and the last progress lines, and a failed pull is an error. Logins are tried in order: the credentials (or auth) of this call whose url host matches the image's registry, each {url, username, token, enabled: true}, then the registries saved with registry.create for that host, each group with the url whose path matches the image's repository most closely first, then anonymous. The next login is tried only when one is rejected (unauthorized or denied), and when the anonymous attempt then fails too the first rejection is reported. A completed pull marks the stored update record of that reference up to date.",
		Aliases:        []string{"docker pull", "download image"},
		RelatedActions: []string{ActionSearch, ActionGet, "registry.list", "activity.get"},
		Params: map[string]toolutil.ParamNote{
			"auth":          {Description: "One registry credential for this pull, the older single form of credentials. Ignored when credentials has an entry."},
			"credentials":   {Description: "Registry credentials for this pull only, not saved. Every enabled entry with a username and token whose url host matches the image's registry is tried, before the registries saved with `registry.create`, the one whose url path matches the image's repository most closely first. A rejected login moves on to the next one.", Example: []any{exampleCredential}},
			"auth.url":      {Description: "Registry the credential is for, such as ghcr.io or https://registry.example.com/team. Its host must match the image's registry (docker.io for a name without one, and index.docker.io or registry-1.docker.io count as docker.io). A path after the host only orders the matching entries: the longest one the image's repository starts with is tried first.", Example: exampleRegistryHost},
			"auth.username": {Description: "User name to log in to the registry with. An entry with an empty username is skipped.", Example: exampleRegistryUser},
			"auth.token":    {Description: "Password or access token of that registry user. An entry with an empty token is skipped.", Example: exampleRegistryToken},
			"auth.enabled":  {Description: "Must be true for the credential to be used: a disabled entry is skipped."},
		},
		Example:   map[string]any{"imageName": "nginx", "tag": "1.27-alpine"},
		NextSteps: []string{"Inspect the pulled image with `image.get` (imageName:tag as imageId), or scan it with `vulnerability.image_scan` using the id `image.get` returns."},
	},
	ActionDelete: {
		Usage:          "Removes one image (docker rmi). imageId takes an ID from image.list or a reference, and removing a reference of an image with other tags only untags it. Without force Docker refuses (409) an image used by a container, or an image ID referenced by several tags. force=true overrides that, but an image a running container uses still cannot be removed. Untagged parent images left unused go too. Arcane then drops the stored update records and vulnerability scan results of images no longer present. Each Docker call is bounded by the imageOperationTimeout setting (30 seconds by default). Use image.prune to remove unused images in bulk.",
		Aliases:        []string{"docker rmi", "docker image rm", "delete image"},
		RelatedActions: []string{ActionList, ActionPrune, "container.list"},
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "force=true also removes an image a stopped container uses, and every tag of an image several tags name.",
			When: []toolutil.DestructiveCondition{{Param: "force", Values: []any{true}, Default: false}},
		},
		Params: map[string]toolutil.ParamNote{
			"imageId": {Description: "Image or tag to remove: an id from `image.list` removes the image, a reference such as nginx:1.27-alpine removes that tag, and the image too once no tag is left and no container uses it.", Example: exampleImageID},
			"force":   {Description: "Passed to Docker as force. Given an image ID, it also removes an image a stopped container uses, or an image with several tags (all of them). An image a running container uses still fails with 409. Given a reference, force removes the tag even while a container uses the image, and the image stays as an untagged (dangling) image. Default false."},
		},
		Example:     map[string]any{"imageId": exampleImageRef},
		NoNextSteps: "The answer is only a confirmation message: the image or tag is gone and nothing carries over.",
	},
	ActionPrune: {
		// Arcane's summary offers a comma-separated environment list, which
		// this server refuses (one environment per call).
		//
		// image/service.go PruneImages and removeImageRefs at Arcane v3.5.0:
		// it lists the images and removes them one by one. From Docker API
		// 1.44 on the until filter of Docker's image list decides what is
		// old: the classic store compares the image's Created date
		// (daemon/images/image_list.go at moby v28.5.2), the containerd one
		// the CreatedAt of each reference it holds
		// (daemon/containerd/image_list.go). On an older API Arcane compares
		// Created itself (docker/service.go PruneCutoff).
		//
		// An image with one tag is removed by ID, one with more tag by tag.
		// The classic store refuses an ID that has child images, but a tag
		// goes first and the conflict is then ignored
		// (daemon/images/image_delete.go ImageDelete, imageDeleteHelper).
		Description:    "Remove unused Docker images",
		Usage:          "Removes images no container uses, not even a stopped one, and returns imagesDeleted and spaceReclaimed (bytes). Pass dangling=true to remove only untagged (dangling) images: without it, and without body.mode, body.dangling or body.filters.dangling, Arcane removes every unused image, tagged ones included. body.mode (dangling, all, or olderThan with body.until such as 24h) wins, then body.dangling, then body.filters.dangling (body.filters.until stands in for body.until), then dangling, and olderThan removes every unused image, tagged ones included, that is older than until (body.until says what counts as its age). Since Arcane v3.5.0 the images go one by one: Arcane's own helper images (volume tools, backups) are kept, an image Docker refuses to remove is skipped, and any other failure ends the call with an error although the images before it are gone. On Docker's classic image store the base of an image that stays is not removed either, but with two or more tags it loses them all and is left untagged. Use system.prune_all to prune containers, networks, volumes and build cache too.",
		Aliases:        []string{"docker image prune", "clean images"},
		RelatedActions: []string{ActionCounts, ActionDelete, "system.prune_all"},
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "Unless dangling=true, body.dangling=true, body.filters.dangling=true or body.mode dangling limits it to untagged images, every image no container uses is removed, tagged ones included (with body.mode olderThan, only those older than body.until, and one pulled a moment ago can count as old by its build date).",
		},
		Params: map[string]toolutil.ParamNote{
			"dangling":      {Description: "true removes only untagged (dangling) images, false or left out every unused image, tagged ones included. Any of body.mode, body.dangling or body.filters.dangling overrides it."},
			"body":          {Description: "Optional prune options, read in this order: body.mode, then body.dangling, then body.filters.dangling, then the top-level dangling flag."},
			"body.mode":     {Description: "dangling (untagged images only), all (every unused image) or olderThan (every unused image older than body.until, which it requires). Other values, none included, fail.", Example: "olderThan"},
			"body.until":    {Description: "Cut-off for mode olderThan, as Docker's until filter takes it: a duration before now such as 24h or 30m, an RFC 3339 date or a Unix timestamp. Docker's classic image store compares the date the image was built, so an old image pulled a moment ago goes too. Its containerd store compares when each tag was stored on the host, and only the older tags of an image go. A Docker with an API older than 1.44 compares the build date, and there Arcane v3.5.0 or later reads a date without a time zone in its own. Ignored by the other modes.", Example: "168h"},
			"body.dangling": {Description: "Used when body.mode is empty: true acts as mode dangling, false as mode all. Overrides the top-level dangling flag."},
			"body.filters":  {Description: "Docker-style filters, filter name to values. Only dangling (true or false, when body.mode and body.dangling are unset) and until (its first value, when body.until is unset) are read, other names are ignored.", Example: map[string]any{"until": []any{"24h"}}},
		},
		Example:     map[string]any{"dangling": true},
		NoNextSteps: "The answer is the final report, imagesDeleted and spaceReclaimed in bytes: the images are gone and nothing follows.",
	},
	ActionBuild: {
		Usage:          "Builds with BuildKit (or the provider setting, local or depot) and waits for the result: status completed, activityId and the last output lines. A failed build is an error. contextDir is an absolute directory on the Arcane host (e.g. the buildsDirectory setting plus a build.workspace_get path, filled with build.workspace_update and build.workspace_upload) or a Git repository URL, cloned with saved git_repository credentials when they match. Set tags to name the image (required in practice: every build is loaded into Docker or pushed, and Arcane refuses either without a tag), and dockerfile or dockerfileInline, buildArgs, target, platforms, noCache, pull and push as needed. Every build is recorded: find its id with image.build_list for image.build_get.",
		Aliases:        []string{"docker build", "docker buildx build"},
		RelatedActions: []string{"build.workspace_get", "build.workspace_upload", ActionBuildList, ActionBuildGet, ActionGet},
		Params: map[string]toolutil.ParamNote{
			"contextDir":   {Description: "Build context: a directory on the environment's host (a workspace is the buildsDirectory setting, /builds by default, plus the path given to `build.workspace_upload`), or a Git repository URL (https, http, ssh, git or git@) with an optional #ref or #ref:subdir, cloned with the credentials of a matching `git_repository.create` entry.", Example: exampleBuildContext},
			"tags":         {Description: "Image references to name the result, such as registry.example.com/team/web:1.4.0. At least one is required in practice: every build is loaded into Docker or pushed, and both need a tag. Duplicates are dropped.", Example: []any{exampleBuildTag}},
			"dockerfile":   {Description: "Path of the Dockerfile, relative to contextDir or absolute on the host. Defaults to Dockerfile in contextDir, must exist, and cannot be combined with dockerfileInline.", Example: "docker/Dockerfile.prod"},
			"buildArgs":    {Description: "Values for the Dockerfile's ARG instructions, name to value (docker build --build-arg). Stored in the build record, so pass no secrets.", Example: map[string]any{"APP_VERSION": "1.4.0"}},
			"labels":       {Description: "Labels to set on the built image, key to value (docker build --label). Entries with an empty key are skipped.", Example: map[string]any{"org.opencontainers.image.source": "https://git.example.com/team/web"}},
			"target":       {Description: "Build stage to stop at, the name of a FROM ... AS stage line of a multi-stage Dockerfile (docker build --target). Empty builds the last stage.", Example: "runtime"},
			"platforms":    {Description: "Target platforms as os/arch or os/arch/variant, such as linux/amd64 or linux/arm64. The local provider takes at most one, the depot provider several.", Example: []any{"linux/amd64"}},
			"noCache":      {Description: "true builds every step again without reusing cached layers (docker build --no-cache). Default false."},
			"push":         {Description: "true pushes every tag to its registry after the build, with the credentials saved by `registry.create`. Default false: the local provider then only loads the image into the environment's Docker. The depot provider always pushes, so it fails with load true and push false."},
			"cacheFrom":    {Description: "Cache sources to reuse layers from (docker build --cache-from): image references such as registry.example.com/team/web:cache. Through BuildKit directly (the depot provider, or a local build whose Dockerfile has a # syntax= line or uses RUN --mount, --network or --security, or COPY/ADD --link) an entry may also be a spec such as type=registry,ref=registry.example.com/team/web:cache.", Example: []any{"registry.example.com/team/web:cache"}},
			"cacheTo":      {Description: "Cache export targets in BuildKit form, such as type=registry,ref=registry.example.com/team/web:cache,mode=max (a bare reference is a registry ref). The local provider refuses them, so only the depot provider takes them.", Example: []any{"type=registry,ref=registry.example.com/team/web:cache,mode=max"}},
			"entitlements": {Description: "BuildKit entitlements to allow, such as network.host or security.insecure (privileged true adds security.insecure). The local provider refuses them, so only the depot provider takes them.", Example: []any{"network.host"}},
			"network":      {Description: "Network mode of the RUN steps (docker build --network), such as default, host or none. The depot provider refuses it. Ignored when the local provider builds through BuildKit directly (a Dockerfile with a # syntax= line, or RUN --mount, --network or --security, or COPY/ADD --link).", Example: "host"},
			"ulimits":      {Description: "Resource limits of the build containers, ulimit name to soft or soft:hard (docker build --ulimit), such as nofile to 1024:2048. The depot provider refuses them. Ignored when the local provider builds through BuildKit directly (a Dockerfile with a # syntax= line, or RUN --mount, --network or --security, or COPY/ADD --link).", Example: map[string]any{"nofile": "1024:2048"}},
		},
		Example:   map[string]any{"contextDir": exampleBuildContext, "tags": []any{exampleBuildTag}, "buildArgs": map[string]any{"APP_VERSION": "1.4.0"}},
		NextSteps: []string{"Inspect the new image with `image.get`, passing one of the tags as imageId (with the local provider and push false it is in the environment's Docker).", "The build's record, with its full output, is the newest item of `image.build_list` and opens with `image.build_get`."},
	},
	ActionBuildList: {
		Rendering:      toolutil.RenderHint{Columns: []string{"id", "status", "tags", "contextDir", "durationMs", "errorMessage"}},
		Usage:          "Pages through the environment's build history, newest first (start, limit, default 20). Filter with status (running, success, failed) or provider, and search, which matches contextDir, dockerfile, username, provider and errorMessage but not tags. Items carry id, status, tags, contextDir, durationMs and errorMessage but no output. Pass the id to image.build_get for the log. limit is at most 100, and totalItems is -1 unless includeTotal=true. The scheduled event cleanup deletes finished builds older than the buildHistoryRetentionDays setting (30 days by default).",
		RelatedActions: []string{ActionBuildGet, ActionBuild},
		Params: map[string]toolutil.ParamNote{
			"status":   {Description: "Keeps builds in this state: running, success or failed (exact match, or several separated by commas, such as running,failed).", Example: "failed"},
			"provider": {Description: "Keeps builds made by this provider, local or depot (exact match, or both separated by a comma: local,depot). A build still running may carry an empty provider until it ends.", Example: "local"},
		},
		Example:   map[string]any{"status": "failed", "limit": 20},
		NextSteps: []string{"Pass an item's id to `image.build_get` to read its full output and errorMessage, which the list leaves out."},
	},
	ActionBuildGet: {
		Usage:          "Returns one build record (buildId from image.build_list) with its full settings, status, errorMessage, digest and the captured build output (outputTruncated is true beyond 2 MiB). A build of another environment gives 404.",
		RelatedActions: []string{ActionBuildList, ActionBuild},
		Params: map[string]toolutil.ParamNote{
			"buildId": {Description: "ID of the build record (a UUID), the id of an item of `image.build_list`. Records are per environment.", Example: exampleBuildID},
		},
		Example:     map[string]any{"buildId": exampleBuildID},
		NoNextSteps: "The answer is the complete build record with its captured output, read-only and final for a finished build.",
	},
	ActionTag: {
		Usage:          "Adds a tag to an existing local image (docker tag): name is the source image ID or reference, repository the target name (e.g. registry.example.com/team/app) and tag the target tag (Docker uses latest when omitted). repository is required (400 without it). The source keeps its tags. A target reference that already names another image moves to this one, and that image keeps only its other tags. Remove a tag with image.delete on the reference.",
		Aliases:        []string{"docker tag", "retag image"},
		RelatedActions: []string{ActionGet, ActionList, ActionDelete},
		Params: map[string]toolutil.ParamNote{
			"tag": {Description: "Tag of the new reference, such as 1.4.0. Left out, the target is the bare repository, which Docker tags latest.", Example: "1.4.0"},
		},
		Example:     map[string]any{"name": exampleImageRef, "repository": exampleRepository, "tag": "1.4.0"},
		NoNextSteps: "The answer is only a confirmation message, and the new reference repository:tag works at once as an imageId or name.",
	},
	ActionHistory: {
		Usage:          "Lists the layers of a local image (name is an ID or reference), newest first, each with id, created, createdBy (the Dockerfile instruction), size and tags. Use image.get for the image configuration.",
		Aliases:        []string{"docker history", "image layers"},
		RelatedActions: []string{ActionGet, ActionList},
		Example:        map[string]any{"name": exampleImageRef},
		NoNextSteps:    "The answer is the layer list itself, read-only data that leads to no follow-up call.",
	},
	ActionAttestations: {
		Usage:          "Reads the in-toto attestations (SBOM, provenance) of an image. name is a local image ID or reference, or a registry reference not pulled locally. For a local image Arcane first asks the Docker daemon for the attestations it keeps (containerd image store, source daemon), else reads them from the registry through the image's repo digest (source registry), with the saved registry credential that matches it best. A local image without a repo digest (built or loaded, never pushed) yields an empty list, and a full image ID (sha256:... or 64 hex digits) that is not local gives 404 (a short ID is read as a Docker Hub reference). A reference not pulled locally is read from its registry, which must not resolve to a private or loopback address (400). platform (e.g. linux/amd64) selects one manifest of a multi-platform image, predicateType keeps one exact predicate URI, and statement=true adds the statement JSON bodies. Returns imageRef, subjectDigest, platform, source and attestations with predicateType, statementType, digest, platform, size and subject. A registry that refuses the credentials gives 400, an image missing there 404, an unreachable registry 503.",
		Aliases:        []string{"image sbom", "image provenance", "docker buildx imagetools inspect"},
		RelatedActions: []string{ActionGet, actionVulnerabilityImageScan},
		Example:        map[string]any{"name": exampleImageRef, "platform": "linux/amd64"},
		NoNextSteps:    "The answer is the attestation list itself, read-only data that leads to no follow-up call.",
	},
	ActionExport: {
		Usage:          "Returns the image (name is an ID or reference) as a docker save tar archive, embedded as a base64 blob. Archives larger than ARCANE_MCP_MAX_DOWNLOAD_BYTES (4 MiB by default) are not returned. Load it back with image.upload.",
		Aliases:        []string{"docker save"},
		RelatedActions: []string{ActionUpload, ActionGet},
		Example:        map[string]any{"name": exampleImageRef},
		NextSteps:      []string{"To load the archive into another environment, send it with `upload.session_create` (kind image) and `upload.chunk_put`, then pass the session id to `image.upload`."},
	},
	ActionUpload: {
		Usage:          "Loads a docker save archive (.tar, .tar.gz, .tgz, .tar.xz) into the environment: create a session with upload.session_create (kind image), send it with upload.chunk_put until complete, then pass its id as uploadId. The session is used up. Archives above the maxImageUploadSize setting (500 MB by default) fail with 413, and the result's stream holds Docker's load output naming the loaded images. An unknown session gives 404, an incomplete one 409 and a session of another kind 400.",
		Aliases:        []string{"docker load", "import image"},
		RelatedActions: []string{"upload.session_create", "upload.chunk_put", ActionExport, ActionGet},
		Params: map[string]toolutil.ParamNote{
			"uploadId": {Description: "ID of an upload session of kind image (16 hex digits), from `upload.session_create`, with every chunk sent by `upload.chunk_put`. This call uses it up, even when the load then fails.", Example: exampleUploadID},
		},
		Example:   map[string]any{"uploadId": exampleUploadID},
		NextSteps: []string{"The loaded image names are in Docker's load output: inspect one with `image.get`."},
	},
	ActionPatch: {
		Usage:          "Patches the OS packages of a tagged, registry-pulled image (imageId from image.list, image.get or image.patch_targets) with Copacetic in the background and returns the patch record at status patching with patchedRef and activityId. Follow it with image.patches or activity.get. scanId set to the same image ID patches only the fixable OS findings of its stored vulnerability.image_scan report (mode report, needs vulnerability management enabled). Without it every outdated OS package is updated (mode update-all), for the image's own platform only unless the imagePatchAllPlatforms setting is on. The output tag is patchedTag, or the source tag plus -suffix (suffix defaults to the imagePatchSuffix setting, else patched). Patches run one at a time, timeoutSeconds defaults to the imagePatchTimeoutSec setting (600), and ignoreErrors=true goes on past packages that fail to update. Once completed, with vulnerability management on, the patched image is scanned again. Requires images:patch. Refused with 400 before anything starts on a Docker daemon without the containerd image store, for an untagged image, for an image never pulled or pushed, and for a scanId of another image, and with 404 when no stored report exists for scanId.",
		Aliases:        []string{"copa patch", "fix image vulnerabilities"},
		RelatedActions: []string{ActionPatchTargets, ActionPatches, actionVulnerabilityImageScan, "activity.get"},
		Params: map[string]toolutil.ParamNote{
			"imageId": {Description: "Image to patch: its id from `image.list` or `image.patch_targets`, or a reference. It needs a tag and a repo digest (pulled from or pushed to a registry), else the call fails.", Example: exampleImageID},
			"scanId":  {Description: "Set it to the image's full id (as `image.get` returns it) to patch only the fixable OS findings of its `vulnerability.image_scan` report (mode report). The scan must have been started with that same id, and any other value fails. Needs vulnerability management enabled. Empty updates every outdated OS package (mode update-all).", Example: exampleImageID},
		},
		Example:   map[string]any{"imageId": exampleImageID, "scanId": exampleImageID},
		NextSteps: []string{"The patch runs in the background: follow it with `activity.get` and the returned activityId, or find the record by its id in `image.patches` (order desc lists the newest run first) until status is completed or failed.", "Once completed, the patched image is at patchedRef: check it with `image.get` or scan it again with `vulnerability.image_scan`."},
	},
	ActionPatchTargets: {
		Usage:          "Lists images whose completed vulnerability scan kept a report and has fixable findings, or that were patched before, with imageId, imageRef, fixableCount, totalCount, scanTime, localOnly (never pulled, so not patchable), lastPatch and lastPatchScan (the latest scan of the patched output). Patch outputs themselves, and scans named by a bare image ID or <none>, are left out. Needs vulnerability management enabled (403 otherwise) and vulnerabilities:list. Pages with start and limit (default 20, at most 100), newest scan first, and search matches the image name.",
		RelatedActions: []string{ActionPatch, ActionPatches, actionVulnerabilityImageScan},
		Example:        map[string]any{"limit": 20},
		NextSteps:      []string{"Pass the imageId of an item with localOnly false to `image.patch`, with scanId set to the same imageId to fix only the reported findings."},
	},
	ActionPatches: {
		Usage:          "Pages through the environment's patch runs (start, limit, default 20, at most 100), oldest first unless order=desc, each with id, originalRef, originalImageId, patchedRef, mode (update-all or report), status (patching, completed, failed), packagesUpdated, durationMs, activityId and error. Filter with status, and search matches originalRef and patchedRef. totalItems is -1 unless includeTotal=true. Use it to follow an image.patch run. Since Arcane v3.2.1 the scheduled event cleanup deletes finished runs older than the activityHistoryRetentionDays setting, keeping each image's latest run and the latest completed run per image and per patchedRef.",
		RelatedActions: []string{ActionPatch, ActionPatchTargets},
		Params: map[string]toolutil.ParamNote{
			"status": {Description: "Keeps runs in this state: patching, completed or failed (exact match, or several separated by commas, such as patching,failed).", Example: "failed"},
			"order":  {Description: "Sort direction: asc (the default here, oldest run first) or desc (newest first).", Example: "desc"},
		},
		Example:     map[string]any{"status": "failed", "order": "desc", "limit": 20},
		NoNextSteps: "The answer is the patch history itself, each run with its status, patchedRef and error. It is the call one repeats to follow a run, so nothing new follows from it.",
	},
	ActionSearch: {
		Usage:          "Searches Docker Hub through the Docker daemon (docker search) by term, which is required. Results give name, description, starCount and official (automated is always false, Arcane does not fill it), and the call is bounded by the imageOperationTimeout setting (30 seconds by default). Pass a name to image.pull. It does not list tags (use registry.repositories and registry.tags to browse a saved registry).",
		Aliases:        []string{"docker search", "find image"},
		RelatedActions: []string{ActionPull, "registry.repositories", "registry.tags"},
		Params: map[string]toolutil.ParamNote{
			"term": {Description: "Text to search Docker Hub for, as docker search takes it, such as nginx or bitnami/redis. Required in practice: an empty term fails with 400.", Example: "nginx"},
		},
		Example:   map[string]any{"term": "nginx"},
		NextSteps: []string{"Pass a result's name as imageName to `image.pull`, with a tag (Docker pulls latest otherwise)."},
	},
}

// Specs returns the image domain's catalog actions.
func Specs() []toolutil.ActionSpec {
	return overlay.MustApply(generatedSpecs())
}
