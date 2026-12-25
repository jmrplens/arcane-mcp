// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package imageupdate

import "github.com/jmrplens/arcane-mcp/v3/internal/toolutil"

// Example values the examples share, each in the shape Arcane v3.2.1 (or
// the Docker daemon behind it) uses and none of a real instance: an image ID
// is sha256: and 64 hex digits (Docker's content digest, as image.list
// returns it), references are Docker references ([registry/]repository:tag,
// parsed with distribution/reference) on a registry under example.com, and
// a credential has the four fields of types.ContainerRegistryCredential
// (types/containerregistry.go) with a token that says what it is: its
// format is the registry's own, not Arcane's.
const (
	exampleImageID       = "sha256:7c67776c20afc0f8778cedc01936e5559dfcbf0c1ea95f5ee46f122cec214128"
	exampleImageRef      = "registry.example.com/acme/web:1.4.2"
	exampleHubRef        = "nginx:1.27-alpine"
	exampleRegistryHost  = "registry.example.com"
	exampleRegistryUser  = "ci-bot"
	exampleRegistryToken = "example-registry-token"
	exampleTargetDigest  = "sha256:3f57d9401f8d42f986df300f0c69192fc41da28ccc8d797829467780db3dd741"
	exampleTargetVersion = "1.5.0"
)

// actionUpdaterContainerUpdate applies the update a check found.
const actionUpdaterContainerUpdate = "updater.container_update"

// exampleCredential is one entry of credentials, as Arcane's
// containerregistry.Credential takes it.
var exampleCredential = map[string]any{
	"url": exampleRegistryHost, "username": exampleRegistryUser, "token": exampleRegistryToken, "enabled": true,
}

// Notes the check actions share. The credential rules are
// ImageUpdateService.CheckImages (backend/internal/imageupdate/service.go),
// which drops unusable entries and hands the rest to every lookup of the
// check, and registryOperationWithCredentials
// (backend/internal/registry/service.go, Arcane v3.2.1, #5080 and #5053):
// per-call entries are listed first, saved enabled registries (generic and Amazon
// ECR, whose token Arcane refreshes) follow unless a per-call entry names the
// same host and namespace, the candidates of the image's host are tried in
// order of the longest matching namespace until one is accepted, and a lookup
// every candidate was refused on is retried anonymously except on Docker Hub. The error statuses are the handlers'
// (backend/internal/imageupdate/handler.go): check_ref maps only a
// validation error to 400, check_by_id keeps the kind classifyDigestError
// gave the registry failure.
//
//nolint:gosec // G101: descriptions, not credentials
const (
	credentialsNote = "Registry logins for this check only, not saved. Entries that are not enabled or have an empty url, username or token are dropped. " +
		"The remaining entries join the saved enabled logins of `registry.list` (Amazon ECR ones included) for the whole check (digest lookups and container tag policies alike), " +
		"replacing a saved login whose host and path an entry names. The logins for an image's registry are tried in turn, the one whose path matches the most of the image's repository first " +
		"(per-call entries ahead of saved ones of the same path, a login whose path does not match the repository last), until one is accepted, " +
		"and when all are rejected the lookup is retried anonymously, except on Docker Hub, where it fails. Left out or empty, only the saved logins apply."
	credentialURLNote = "Registry the login is for, such as ghcr.io or https://registry.example.com/team. The login is offered for every image on that host (scheme ignored, docker.io, index.docker.io and registry-1.docker.io count as one host). " +
		"A path orders it ahead of logins with a shorter matching path for images under that path, and it replaces the saved login with the same host and path."
	credentialUsernameNote = "User name to log in to the registry with. An entry with an empty username is dropped."
	credentialTokenNote    = "Password or access token of that registry user, used for this check only. An entry with an empty token is dropped."
	credentialEnabledNote  = "Must be true for the login to be used: an entry with enabled false is dropped."
	imageIDNote            = "Image to check: its id from `image.list` (sha256: prefix optional, a unique short ID works too) or a local reference such as nginx:1.27-alpine. " +
		"Arcane checks every local tag of the image (only the first one before v3.4.1). Without a tag it checks its repository with :latest, and for an image that is gone (full ID only) the references of the containers created from it. It answers 404 when it finds none."
	applyUpdateStep = "When hasUpdate is true, `updater.container_update` pulls the new image and recreates one container that uses it, while `image.pull` only fetches it."
)

// overlay refines the generated declarations of the image_update domain: discovery
// hints, narrative, and handlers for actions with behavior of their own.
var overlay = toolutil.Overlay{
	ActionCheckRef: {
		Usage:          "Asks the registry now whether one image reference has a newer version, logging in with the saved enabled registry logins of registry.list (Amazon ECR ones with a refreshed token, each login for the image's registry tried in turn, then anonymous access except on Docker Hub). This action takes no per-call credentials, image_update.check_images does. imageRef (e.g. nginx:1.27, from image.list or container.list) is required although the schema marks it optional. The result (hasUpdate, updateType digest, local or not_pulled (the ref resolves remotely but is not pulled locally, so nothing is compared), currentDigest/latestDigest, currentVersion/latestVersion from the org.opencontainers.image.version label, authMethod/authUsername/usedCredential, activityId, containerUpdates keyed by container ID for containers with their own tag policy) is stored, logged as an activity and may trigger update notifications. Digest-pinned refs (name@sha256:...) and locally built images are answered without asking the registry. Since Arcane v3.3.0 an image Arcane built from a Git repository (`image.build` with a Git context) that still carries a tag of that build answers updateType source: Arcane asks the repository instead, currentVersion and latestVersion are the built and the newest commit of its ref (12 characters), hasUpdate is true when the ref moved on, and an update (`updater.run`) rebuilds the image from that source instead of pulling it. An unparsable reference is refused with 400 (since Arcane v3.1.0, getarcaneapp/arcane#4815), and a registry lookup failure (tag missing, login rejected, registry unreachable) fails the call with 500 (Failed to check image update). For a local image ID use image_update.check_by_id, for several refs or per-call logins image_update.check_images, for stored results without a registry call image_update.info_by_refs.",
		Aliases:        []string{"is there a newer image", "is my image outdated"},
		RelatedActions: []string{ActionCheckById, ActionCheckImages, ActionInfoByRefs, "image.pull", actionUpdaterContainerUpdate},
		Params: map[string]toolutil.ParamNote{
			"imageRef": {Description: "Image reference to check, [registry/]repository[:tag] or name@sha256:digest, as repoTags in `image.list` or the image of a container in `container.list` show it. Without a tag Arcane checks :latest, without a registry Docker Hub. Required: an empty value is refused with 400.", Example: exampleImageRef},
		},
		Example:   map[string]any{"imageRef": exampleImageRef},
		NextSteps: []string{applyUpdateStep},
	},
	ActionCheckById: {
		// getImageRefsByID and CheckImageUpdateByID
		// (backend/internal/imageupdate/service.go:676-713 and 850-914,
		// Arcane v3.4.1, #5473).
		Usage: "Runs the image_update.check_ref check for a local image: imageId is an image ID from image.list (sha256: prefix optional) or a name:tag. " +
			"Since Arcane v3.4.1 it checks every local tag of the image, not only the first. An image without a tag is checked as its pinned name or its repository with :latest, a pruned one under every tag reference its containers (running or stopped) still use, and 404 means there is none. " +
			"The answer is one result, in the shape of image_update.check_ref, and does not name its tag: with several tags it is the newer tag a container's tag policy selects, else one with an update (hasUpdate true), else one whose check failed, else the first. The result of each tag is stored, so image_update.info_by_refs with the image's repoTags says which of them has the update, and image.list and image_update.summary reflect it. " +
			"A registry failure shows in two ways. With one reference the call fails and keeps the kind of failure, unlike image_update.check_ref: 404 when the tag is not in the registry, 400 when the registry refuses the login (since Arcane v3.2.0, getarcaneapp/arcane#4968), 503 when it is unreachable or rate-limits the lookup, 504 when it is too slow. With several the call succeeds, and the message is in error when no tag has an update.",
		Aliases:        []string{"check every tag of an image"},
		RelatedActions: []string{"image.list", ActionCheckRef, ActionInfoByRefs, ActionSummary},
		Params: map[string]toolutil.ParamNote{
			"imageId": {Description: imageIDNote, Example: exampleImageID},
		},
		Example: map[string]any{"imageId": exampleImageID},
		NextSteps: []string{
			applyUpdateStep,
			"For an image with several tags, pass its repoTags from `image.list`, joined by commas, to `image_update.info_by_refs` to read the stored result of each: a failed check of one tag does not show when another has an update.",
		},
	},
	ActionCheckByIdRefresh: {
		Usage:          "POST twin of image_update.check_by_id: Arcane runs the very same handler (same imageId, every local tag checked, same stored results), so prefer image_update.check_by_id.",
		RelatedActions: []string{ActionCheckById, ActionInfoByRefs, "image.list"},
		Params: map[string]toolutil.ParamNote{
			"imageId": {Description: imageIDNote, Example: exampleImageID},
		},
		Example:   map[string]any{"imageId": exampleImageID},
		NextSteps: []string{applyUpdateStep},
	},
	ActionCheckImages: {
		// Arcane's summary offers a comma-separated environment list, which
		// this server refuses (one environment per call).
		Description:    "Check images for updates",
		Usage:          "Checks images against their registries in one background workflow, waits for it and stores the results. action all checks every tagged local image plus the references containers (running or stopped) use, skipping images whose containers all opted out with the label com.getarcaneapp.arcane.update-check=false, and deletes stored records of images that no longer exist (slow with many images). action batch checks only imageRefs, without the opt-out label, and needs at least one (an empty or missing imageRefs is refused with 400, imageRefs is required for action=batch). The answer maps each reference to its result (same shape as image_update.check_ref, with the workflow's activityId), and a reference whose check failed has its message in its error field instead of failing the call (a registry that refuses the login says the credential was rejected). Optional credentials join the saved registry logins of registry.list for this check only, tried ahead of saved logins for the same registry path.",
		Aliases:        []string{"check for image updates", "outdated images", "scan all images for updates", "check multiple images"},
		RelatedActions: []string{ActionCheckRef, ActionSummary, ActionInfoByRefs, "updater.run", "registry.list"},
		Params: map[string]toolutil.ParamNote{
			"action": {Description: "all checks every image of the environment, batch only the references in imageRefs (at least one).", Example: "batch"},
			"imageRefs": {
				Description: "With action batch, the references to check (at least one, or Arcane answers 400), each written as for `image_update.check_ref` (repoTags of `image.list`, the image of a container in `container.list`). Spellings of the same registry, repository and tag are checked once and each keeps its own key in the answer. Digest-pinned references are answered without a registry call. Ignored by action all.",
				Example:     []any{exampleImageRef, exampleHubRef},
			},
			"credentials":            {Description: credentialsNote, Example: []any{exampleCredential}},
			"credentials[].url":      {Description: credentialURLNote, Example: exampleRegistryHost},
			"credentials[].username": {Description: credentialUsernameNote, Example: exampleRegistryUser},
			"credentials[].token":    {Description: credentialTokenNote, Example: exampleRegistryToken},
			"credentials[].enabled":  {Description: credentialEnabledNote},
		},
		Example: map[string]any{"action": "batch", "imageRefs": []any{exampleImageRef, exampleHubRef}, "credentials": []any{exampleCredential}},
		NextSteps: []string{
			"`image_update.summary` gives the totals of the stored results. For references with hasUpdate true, `updater.container_update` applies the update to one container, and `updater.run` applies the pending updates the checks stored (dryRun true shows what it would change).",
			"A reference whose error says the registry refused access needs a login: pass it in credentials or save it with `registry.create`.",
		},
	},
	ActionInfoByRefs: {
		Usage:          "Reads the stored results of earlier checks without contacting any registry: imageRefs is one comma-separated string (e.g. nginx:1.27,redis:7), not an array. The answer maps each given reference to its last image-level result. References never checked are simply absent, so run image_update.check_ref or image_update.check_images for those or for fresher data. Needs only the image-updates:list permission, unlike the check actions (image-updates:check).",
		RelatedActions: []string{ActionCheckRef, ActionCheckImages, ActionSummary},
		Params: map[string]toolutil.ParamNote{
			"imageRefs": {Description: "References joined by commas, such as nginx:1.27-alpine,redis:7 (spaces around each are trimmed, repeats dropped). A reference without a tag reads the :latest result, a digest-pinned reference (name@sha256:...) also reads the repository's :latest result, not the pinned digest's, and one that does not parse as a Docker reference is left out of the answer. Empty or left out, the answer is an empty map.", Example: exampleImageRef + "," + exampleHubRef},
		},
		Example:   map[string]any{"imageRefs": exampleImageRef + "," + exampleHubRef},
		NextSteps: []string{"For a reference missing from the answer, or one whose checkTime is old, run `image_update.check_images` with action batch to ask its registry now."},
	},
	ActionReleaseNotes: {
		Usage: "Release notes of the version an image update would move to (new in Arcane v3.0.0). Arcane finds the image's source in its org.opencontainers.image.source, url or documentation label (the local image's, else the target's read from the registry) and the version in version, else the target's org.opencontainers.image.version label, else (without digest) the local image's label or a tag with a digit. " +
			"A GitHub source has its releases read from the GitHub API (the githubToken environment setting raises the rate limit, results are cached for an hour), and when the labeled GitHub repository has no matching release, or there is no GitHub source, Arcane also searches GitHub for a repository named after the image and owned by its name or namespace (only when a version is known, or since Arcane v3.3.1 also without one when the image has no source label at all: the repository found then gives the releases page). " +
			"status says what came back: found (releaseName, notes in Markdown, releaseUrl, publishedAt), not_found or unavailable (a GitHub source, or since Arcane v3.3.1 a repository the search found, with no matching release, or the API failed or hit its rate limit, releaseUrl is the releases page), link (a source outside GitHub and no release found by the search, given as sourceUrl and releaseUrl) or no_source (no source and no repository found, or unavailable when the search failed). " +
			"Read only: nothing is stored. A reference or digest that does not parse is refused with 400.",
		Aliases:        []string{"changelog of image update", "what changed in the new image"},
		RelatedActions: []string{ActionCheckRef, ActionInfoByRefs, actionUpdaterContainerUpdate},
		Params: map[string]toolutil.ParamNote{
			"imageRef": {Description: "Image reference the update is for, such as repoTags in `image.list` show it or imageRef in a check's result. Arcane reads the source and version labels of the local image of that name when there is one. A value that does not parse as a Docker reference is refused with 400.", Example: exampleImageRef},
			"version":  {Description: "Version the update moves to, such as latestVersion in the result of `image_update.check_ref` or a release tag (1.5.0 and v1.5.0 match the same release). Takes precedence over every label. Left out, Arcane uses the target's version label (with digest) or the local image's label or tag.", Example: exampleTargetVersion},
			"digest":   {Description: "Manifest digest the update moves to, sha256: and 64 hex digits, as latestDigest in the result of `image_update.check_ref`. Used only without version: Arcane reads that manifest's labels from the registry for the source and version. A value that is not a digest is refused with 400.", Example: exampleTargetDigest},
		},
		Example: map[string]any{"imageRef": exampleImageRef, "version": exampleTargetVersion},
		NextSteps: []string{
			"To apply the update the notes describe, `updater.container_update` recreates one container on the new image.",
			"When status is unavailable because of the GitHub rate limit, save a GitHub token in the githubToken environment setting with `settings.environment_update` and ask again.",
		},
	},
	ActionSummary: {
		Usage:          "Totals for the environment: totalImages counts the current local images, imagesWithUpdates, digestUpdates and errorsCount come from stored check results for those images. No registry is contacted, so run image_update.check_images with action all first for fresh numbers. To apply updates use updater.run (all) or updater.container_update (one container).",
		Aliases:        []string{"how many images need updates"},
		RelatedActions: []string{ActionCheckImages, ActionInfoByRefs, "updater.run", actionUpdaterContainerUpdate},
		Example:        map[string]any{},
		NextSteps: []string{
			"When imagesWithUpdates is above 0, `image.list` with updates has_update shows which images, and `updater.run` applies the pending updates.",
			"When errorsCount is above 0, `image.list` with updates error lists the images whose last check failed.",
		},
	},
}

// Specs returns the image_update domain's catalog actions.
func Specs() []toolutil.ActionSpec {
	return overlay.MustApply(generatedSpecs())
}
