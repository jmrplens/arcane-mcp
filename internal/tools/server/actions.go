// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package server

import "github.com/jmrplens/arcane-mcp/v3/internal/toolutil"

// actionEnvironmentVersion reads the version of an agent, where this domain
// reads the manager's. A domain package imports no other one, so the ID is
// written here.
const actionEnvironmentVersion = "environment.version"

// exampleCompareVersion is an older Arcane release number to compare against
// the latest GitHub release, written as Arcane's release tags are (vMAJOR.MINOR.PATCH,
// backend/internal/version/service.go normalizeVersion adds the v when it is missing).
const exampleCompareVersion = "v3.0.0"

// overlay refines the generated declarations of the server domain: discovery
// hints, narrative, and handlers for actions with behavior of their own.
var overlay = toolutil.Overlay{
	ActionHealth: {
		Usage: "Liveness check of the Arcane manager itself. It needs no credentials and takes no parameters, and it touches neither the database nor Docker. " +
			"Returns status UP while the server runs. Once its internal runtime has stopped (the server is shutting down) Arcane answers 503 with status DOWN and the call fails with that body. " +
			"So it tells an unreachable or stopping server from a credentials problem. It says nothing about remote environments: environment.version asks an agent through its tunnel, and environment.test probes it and records the result.",
		Aliases:        []string{"ping", "is arcane up", "is arcane running"},
		RelatedActions: []string{ActionReady, ActionVersion, ActionAppVersion, actionEnvironmentVersion, "environment.test"},
		NextSteps:      []string{"UP only says the manager's process runs: when its database or local Docker daemon is in doubt (calls failing with server errors), ask `server.ready`, which pings both."},
	},
	ActionReady: {
		Title:       "Check whether the Arcane manager is ready",
		Description: "Readiness of the Arcane manager: whether its database and its local Docker daemon answer, as Arcane's own readiness probe reports it",
		Usage: "Arcane's readiness probe, public: it needs no credentials and takes no parameters. " +
			"Arcane pings its database and its local Docker daemon, 2 seconds each, and returns status ready with checks {database: ok, docker: ok}. " +
			"docker reads disabled, still ready, when the manager runs with its local Docker turned off (ARCANE_LOCAL_DOCKER_ENABLED=false). " +
			"When a check fails Arcane answers 503 and the call fails with the body: status not_ready, each check with ok or its error. " +
			"While the server shuts down the 503 body holds one check, shutdown: in progress. " +
			"server.health only says the process is up, and system.health pings the Docker daemon of any environment, remote ones included.",
		Aliases:        []string{"is arcane ready", "readiness probe", "arcane database reachable"},
		RelatedActions: []string{ActionHealth, "system.health", ActionAppVersion},
		NoNextSteps:    "A successful answer only says ready with every check ok (docker possibly disabled) and hands no ID or handle on: a failing check comes back as an error instead.",
	},
	ActionVersion: {
		Usage: "Lightweight check of the manager's version against the latest GitHub release, which the manager itself fetches from api.github.com. It needs no credentials. " +
			"Returns currentVersion (v-prefixed when it starts with a digit, after an optional v), updateAvailable, and newestVersion with its release's releaseUrl when the release lookup succeeded and the latest release is not older than currentVersion (without newestVersion, releaseUrl points at the releases/latest page). " +
			"If update checks are disabled (the updateCheckEnabled setting, ARCANE_UPDATE_CHECK_ENABLED=false) Arcane makes no lookup, and if GitHub is unreachable it still answers: either way updateAvailable is false with no newestVersion, so a missing newestVersion means unknown, not up to date. " +
			"The GitHub lookup is cached for 3 hours, a failed one too, so after an outage newestVersion can stay missing that long, and the call that refreshes it waits up to 15 seconds for GitHub. " +
			"Optional current compares that version instead of the running one. For build details, release notes or digest-based updates of non-release tags use server.app_version.",
		Aliases:        []string{"arcane update available", "arcane version"},
		RelatedActions: []string{ActionAppVersion, actionEnvironmentVersion, "system.upgrade_check", "system.upgrade"},
		Params: map[string]toolutil.ParamNote{
			"current": {
				Description: "Version to compare with the latest release instead of the running one, such as 3.0.0 or v3.0.0 (a missing v is added, and a fourth number or a suffix that breaks semver is cut, so 3.0.0.1 reads v3.0.0). It comes back as currentVersion. Left out or blank, the running version is compared. A value that does not start with a digit (after an optional v), such as latest, is kept as given and is not semver, so any release counts as newer.",
				Example:     exampleCompareVersion,
			},
		},
		Example: map[string]any{"current": exampleCompareVersion},
		NextSteps: []string{
			"When updateAvailable is true for the running version (no current given), read the release notes in releaseNotes of `server.app_version`, then upgrade the manager with `system.upgrade` on environment 0 once `system.upgrade_check` on environment 0 says self-upgrade is possible.",
		},
	},
	ActionAppVersion: {
		Usage: "Full version and build details of the manager, no credentials or parameters: currentVersion, displayVersion, revision and shortRevision, goVersion, nodeVersion, svelteKitVersion, buildTime, isSemverVersion, isStableVersion, enabledFeatures (mobile-push-v1 always among them), since Arcane v3.5.0 buildables (the features compiled into the image, absent when there are none) and signInProvider (the ID of the plugin that signs visitors in, absent when none is in effect: none selected, or the selected plugin is disabled or could not be loaded, see plugin.sign_in_provider_set), " +
			"and the running image's currentTag/currentDigest when Arcane finds its own container on the Docker daemon it manages (both are absent when it runs elsewhere, as when its Docker host is another machine). Its update fields (updateAvailable, newestVersion, newestDigest, releaseUrl, releaseNotes, releasedAt) also cover digest-tracking builds (next channel or a non-release tag such as latest), where updateAvailable comes from the image digest and newestVersion may be absent. For a manager started from a digest-pinned image (name@sha256:...), or when the updateCheckRegistry setting points the check at another registry, they come from a live registry lookup of the image's tag (latest when the reference names none), never from Arcane's stored image-update record. server.version never looks at digests. For a release build newestVersion, releaseNotes and releasedAt come from the same GitHub release lookup as server.version. All update fields stay empty (updateAvailable false) when update checks are disabled. For an agent or remote environment's version use environment.version (environmentId from environment.list), which returns the same fields.",
		Aliases:        []string{"arcane build info"},
		RelatedActions: []string{ActionVersion, actionEnvironmentVersion, "system.upgrade_check"},
		NextSteps: []string{
			"When updateAvailable is true, check with `system.upgrade_check` on environment 0 that this manager can upgrade itself (it must run in a container with the Docker socket), then call `system.upgrade` on environment 0, which with no targetVersion picks its target from this same version check.",
		},
	},
}

// Specs returns the server domain's catalog actions.
func Specs() []toolutil.ActionSpec {
	return overlay.MustApply(generatedSpecs())
}
