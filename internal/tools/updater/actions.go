// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package updater

import "github.com/jmrplens/arcane-mcp/v3/internal/toolutil"

// Example values the examples share, in the shapes Arcane v2.17.3 reads: a
// container ID is the 64 lower-case hex characters Docker assigns and
// container.list returns, a project ID the version 4 UUID Arcane gives a
// project it manages (uuid.New in backend/internal/database/model.go), and
// environment "0" the local manager. Both IDs are random, none belongs to
// a real instance.
const (
	exampleContainerID   = "d1d1043cadac271a0d9c50d7aac1d22e02cee19b01b4b26ea83474da3a4c16fb"
	exampleProjectID     = "7c99496e-67f5-4529-9757-369f3b7ef8bf"
	exampleEnvironmentID = "0"
	exampleHistoryLimit  = 20
	exampleOverviewDays  = 7
	// A patch deployment's ID is a version 7 UUID (updater/children/patch/
	// service.go schedule, Arcane v3.4.1).
	exampleDeploymentID = "019b3a5e-7c21-7f48-9d06-5b8e2f41a3c7"
)

// newContainerIDStep is the next step of every action that may recreate a
// container: the engine (go.getarcane.app/updater v0.11.13, container.go)
// reports an updated or restarted container under the ID it had before the
// recreate.
const newContainerIDStep = "An updated or restarted container was recreated under a new ID, but its item keeps the old one in resourceId: find the new ID by its resourceName with `container.list` before passing it to another action."

// pruneNote is what the pruneAfterUpdating setting does after an update
// (imagesBeforeUpdate and pruneUpdatedImages in updater/service.go:344-387,
// PruneAfterUpdate and RemoveImage in image/service.go:396-470, Arcane
// v3.4.1). Docker removes an image by ID without force only when it has at
// most one tag.
const pruneNote = " With the pruneAfterUpdating setting on (off by default, since Arcane v3.4.0), the image a container ran before is removed once its replacement runs, unless another container uses it, it has several tags or a rollback or rebuild-hold tag Arcane set, or the caller lacks images:delete. A removal that fails is only logged."

// blockedCountNote tells the two counts of a blocked update apart: the
// engine counts it as a failure and resultFromModule only renames the item's
// status (updater/service.go:1949-1980), while GetOverview counts the stored
// status (Arcane v3.4.1).
const blockedCountNote = " A blocked item also counts in failed, while updater.overview counts it in blocked alone."

// overlay refines the generated declarations of the updater domain: discovery
// hints, narrative, and handlers for actions with behavior of their own.
var overlay = toolutil.Overlay{
	ActionContainerUpdate: {
		Usage: "Pulls the container's image tag and, when the image changed, recreates the container (same name, new ID). The result counts checked/updated/skipped/failed and each item has status and updateApplied. containerId from container.list. Use instead of updater.run to touch one container. A compose service is better updated with project.lifecycle (action updateservices). It ignores the auto-update exclusion setting and opt-out label (and, with the autoUpdateMode setting include, updates a container that is not included), but skips a container run by a Podman quadlet (since Arcane v2.17.1, use podman.auto_update_run), a compose pre_start hook runner and a compose job run. With the vulnerabilityUpdateGateEnabled setting on (and vulnerability management enabled), the new image is scanned before the recreate and an image over the configured limits leaves the container as it was, with item status blocked." + blockedCountNote + pruneNote + " The outcome is also stored in updater.history. async=true returns the accepted activity at once (follow it with activity.get).",
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "The container is updated even when it is kept out of automatic updates: by the label com.getarcaneapp.arcane.updater=false, by the autoUpdateExcludedContainers setting, or, when the autoUpdateMode setting is include, because it is not included.",
		},
		RelatedActions: []string{ActionRun, ActionStatus, "container.list", "container.get", "image_update.check_ref", "activity.get"},
		Params: map[string]toolutil.ParamNote{
			"containerId": {Description: "Full ID of the container, the id field of `container.list`. A container name is not found (404 when synchronous): Arcane looks the container up with Docker's id filter, which matches IDs only.", Example: exampleContainerID},
		},
		Example: map[string]any{"containerId": exampleContainerID},
		NextSteps: []string{
			"With async=true the answer is the accepted activity: poll its id with `activity.get` until it ends, its metadata then holds updated, skipped, failed and updateOutcome.",
			newContainerIDStep,
		},
	},
	ActionHistory: {
		// Every result of the update engine goes to RecordUpdateRun
		// (updater/service.go:2166 at Arcane v3.4.1), UpdateContainer's
		// included since the engine of Arcane v3.3.0
		// (kit.getarcane.app/updater v0.14.4, container.go). PruneHistory
		// (:2153) runs in the event-cleanup job. Patch deployments go through
		// restartPatches (:1129) to RestartContainersUsingOldImages, whose
		// results the engine returns without recording them (v0.15.1,
		// restart.go).
		Usage:          "Stored per-resource update records (resourceId, the ID before the recreate, resourceName, status, old and new image, updateApplied, error), newest first, and limit defaults to 50. Written by updater.run (dry runs included), by the scheduled auto-update and the updater webhook and, since Arcane v3.3.0, by updater.container_update and the runs limited to containers. status is updated, restarted, up_to_date, skipped, failed (error says why) or blocked (the vulnerability gate refused the new image, error names the limit). Not recorded are the resources a scoped run turns away before it checks them (an ID that matches no container, a service that builds its image): read those in the run's own items. Deployments and rollbacks of patched images leave no record either (see updater.patch_list). The event-cleanup job deletes records older than the activityHistoryRetentionDays setting. Totals per day and container are in updater.overview.",
		Aliases:        []string{"update log", "past updates"},
		RelatedActions: []string{ActionRun, ActionOverview, "activity.list"},
		Params: map[string]toolutil.ParamNote{
			"limit": {Description: "How many of the newest records to return. 0, a negative value or leaving it out returns 50, and Arcane sets no upper bound. There is no paging.", Example: exampleHistoryLimit},
		},
		Example:     map[string]any{"limit": exampleHistoryLimit},
		NoNextSteps: "The answer is a list of finished records, each complete in itself, and nothing in it is a handle for a further call.",
	},
	ActionOverview: {
		// GetOverview (backend/internal/updater/service.go:916-1017 at
		// Arcane v3.4.1): container records since the start of the UTC day
		// days-1 days ago, projects read from the containers that still
		// exist (projectsUnavailable when Docker cannot list them), top
		// lists, recent and failures capped at overviewListLimit (10).
		Usage:          "Since Arcane v3.3.0, a summary of the container update records `updater.history` lists, over the last days (default 30, 1 to 365, counted in whole UTC days): totals (updated, failed, blocked by the vulnerability gate, distinct containers and projects updated), trend (one point per UTC day with an update, a failure or a blocked update, oldest first, each with updated, failed and, since Arcane v3.4.0, blocked), topContainers and topProjects (the 10 most updated, with updates and lastUpdatedAt), recent (the 10 newest applied updates with the new image) and, since Arcane v3.4.0, failures (the 10 newest failed updates with name, error and failedAt, null when there is none). Blocked updates are only counted here: their reason is the error of their record in updater.history. Deployments of patched images are not counted (see updater.patch_list). A container's project is read from the containers that still exist, so a removed container counts under no project, and projectsUnavailable true means Docker could not list them and the project figures are missing. Use `updater.history` for the records themselves and `updater.status` for runs in progress.",
		Aliases:        []string{"auto update summary", "update statistics", "failed updates"},
		RelatedActions: []string{ActionHistory, ActionStatus, ActionRun, ActionContainerUpdate},
		Params: map[string]toolutil.ParamNote{
			"days": {Description: "How many days of records to summarize, counted in whole UTC days with today the last: 1 is today only. 1 to 365, 30 when left out.", Example: exampleOverviewDays},
		},
		Example: map[string]any{"days": exampleOverviewDays},
		NextSteps: []string{
			"For a container in failures, fix what its error names, find its current ID by name with `container.list` and update it again with `updater.container_update`.",
			"When blocked is above 0, `updater.history` has the records with status blocked, whose error names the limit of the vulnerability gate the new image exceeds.",
		},
	},
	ActionPatchList: {
		// updater/children/patch at Arcane v3.4.1: service.go List (one row
		// per workload, the newest proposal) and deployment.go.
		Usage: "Lists the deployments of images Arcane patched for vulnerabilities, one per workload, newest first and not paged. A workload is a standalone container by name or a compose service as project/service, all its replicas together. " +
			"status is pending (waits for a decision), deployed, failed (error says why), rejected or rolled_back, with the image before (previousRef, previousImageId), the patched one (patchedRef, patchedImageId) and, for a deployed or rolled back row or a failed one left on the patched image, rollbackRef. " +
			"Only the auto-patch job adds rows, for running workloads that automatic updates cover, and only with the imageAutoPatchDeploy setting on: a patch made by hand with image.patch is not offered here. " +
			"Rows wait for updater.patch_decide when the imageAutoPatchApproval setting is on or imageAutoPatchProjects sets the project to approval, and are deployed by the job itself otherwise. An empty list means the job proposed nothing yet (it needs a stored vulnerability scan with fixable findings, see vulnerability.image_scan). Needs Arcane v3.4.0 or later.",
		Aliases:        []string{"patched image deployments", "pending patches"},
		RelatedActions: []string{ActionPatchDecide, "image.patches", "job.run", "settings.environment_update"},
		Example:        map[string]any{"environmentId": exampleEnvironmentID},
		NextSteps: []string{
			"Pass a row's id as deploymentId to `updater.patch_decide`: action approve for a pending row or a failed one without rollbackRef, reject for a pending one, rollback for a deployed one or a failed one with rollbackRef.",
			"To look for patches now instead of waiting for the schedule, run `job.run` with jobId auto-patch (the imageAutoPatchEnabled setting must be on) and list the deployments again when the run ends.",
		},
	},
	ActionPatchDecide: {
		// updater/children/patch/deployment.go decide, checkDeployment (a
		// 409 after the restart), rollbackRef and apply, which saves how an
		// approve ended, failures included, unless nothing was restarted.
		// decide saves a rollback only when it worked. service.go Run and
		// schedule, which skips a patch whose last row was rejected (Arcane
		// v3.4.1).
		Usage:          "Decides one patched-image deployment (deploymentId from updater.patch_list) and waits for the result. action approve deploys a pending row, or retries a failed one: Arcane tags the image in use (the tag is arcane-rollback- and the ID of that previous image, shown as rollbackRef in updater.patch_list) and recreates the workload's containers on the patched image. rollback recreates them on the previous image, for a deployed row or a failed one left on the patched image. reject marks a pending row, recreates nothing and needs no confirmation, but it is final for that patch: the row can no longer be approved, and nothing is proposed for the workload until a newer patch of the image exists. approve needs the vulnerability management feature and the imageAutoPatchDeploy setting on, and with the vulnerabilityUpdateGateEnabled setting on it scans the patched image again and fails with 403 when the image exceeds the limits. After a rollback the containers run the rollbackRef tag, which exists only on this host, until you put them back on their own reference (project.deploy for a compose service, container.edit with image for a standalone container). Neither removes an image, whatever pruneAfterUpdating says. An unknown id fails with 404. 409 before anything ran means another patch deployment is running, the workload is not running or is excluded from updates, it changed since the patch was proposed, the tag of the patched image points at another image now, or the action does not fit the row's status. 409 that names a container with its status and error, or says no matching workload was updated, comes after the attempt, when the containers may already have been recreated. After an approve, updater.patch_list then says how it ended (a deployed row means the patched image runs despite the error). After a rollback it does not: Arcane changes the row only when the rollback worked, so the reason is in this call's answer alone and the containers show what happened (container.list). Needs Arcane v3.4.0 or later.",
		Aliases:        []string{"approve patch", "roll back patched image", "reject patch"},
		RelatedActions: []string{ActionPatchList, "container.list", "project.get"},
		DestructiveWhen: []toolutil.DestructiveCondition{
			{Param: "action", Values: []any{"approve", "rollback"}},
		},
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "The workload's containers, every replica of a compose service included, are recreated on another image and are down meanwhile.",
		},
		Params: map[string]toolutil.ParamNote{
			"deploymentId": {Description: "ID of the deployment, the id field of `updater.patch_list`. A newer patch of the same workload replaces it with a row of another ID.", Example: exampleDeploymentID},
			"action":       {Description: "approve deploys the patched image, reject turns the proposal down for good (that patch is not proposed again) and changes no container, rollback goes back to the previous image.", Example: "approve"},
		},
		Example: map[string]any{"deploymentId": exampleDeploymentID, "action": "approve"},
		NextSteps: []string{
			"After approve, read the row with `updater.patch_list`, also when the call failed: deployed is done, failed has the reason in error (with a rollbackRef the workload was left on the patched image, and action rollback takes it back), and a row left as it was, pending or failed with its earlier error, means no container was recreated.",
			"After rollback, only rolled_back in `updater.patch_list` is done. A row still deployed or failed was not rolled back, and it keeps no error of the attempt: the reason is in this call's answer. See which image the workload's containers run, and whether they are up, with `container.list` before trying again.",
		},
	},
	ActionProjectCheck: {
		Usage:          "Checks each image service of a compose project against its registry, honoring the services' update-policy labels, and replaces the project's stored image-update records with the fresh results (read them later with project.updates). It asks the registries for current digests, not cached ones. Since Arcane v3.2.0 a service also has an update when its local tag is current but a running container of it still uses an older image, and a newer tag that an update policy selects counts only when the registry publishes it for the platform of the current image. Services that build their image, use the localhost registry (Podman) or carry the label com.getarcaneapp.arcane.update-check=false are not checked and report no update. Nothing is pulled or recreated. projectId from project.list. Returns updateInfo-style fields (status, hasUpdate, imageCount, imagesWithUpdates, serviceUpdates). Apply with project.lifecycle (action updateservices) or project.deploy (action redeploy).",
		Aliases:        []string{"check stack for updates"},
		RelatedActions: []string{"project.list", "project.updates", "project.lifecycle", "project.deploy"},
		Params: map[string]toolutil.ParamNote{
			"projectId": {Description: "ID of a project Arcane manages, the id field of `project.list` or of the answer of `project.create`. A discovered compose project (an id starting with compose:) is not found (404). Since Arcane v3.2.1 a project whose compose file cannot be loaded fails with failed to load compose project and the cause, and one whose compose file declares no services is checked with nothing to update.", Example: exampleProjectID},
		},
		Example:   map[string]any{"projectId": exampleProjectID},
		NextSteps: []string{"When hasUpdate is true, apply the services whose serviceUpdates entry has updateInfo.hasUpdate true with `project.lifecycle` with action updateservices (no services updates them all). `project.deploy` with action redeploy only re-pulls the tags already written, so it applies digest updates but not a newer tag that an update policy selected."},
	},
	ActionRun: {
		// Arcane's summary offers a comma-separated environment list, which
		// this server refuses (one environment per call).
		Description:     "Apply pending container updates",
		Usage:           "Applies updates across the environment and waits for the result (checked, updated, restarted, skipped, failed, items, activityId). Without resourceIds it applies the pending image updates (not tied to a project) found by earlier image_update checks, to standalone and compose containers alike. A pending update stored for a local image ID applies only to running containers without a tag policy whose configured image reference and image ID still match it (since Arcane v2.17.3, so one left over from an older image is dropped and can no longer roll a container back to an older digest). With resourceIds and type project (project ID or compose:<name>) or image it updates only the matching containers, and 400s when none match. With type container, an unknown container ID comes back as an item with status failed (success false) while the others still run. dryRun reports without changing anything, forceUpdate updates even when current. It waits up to 2 minutes for a running update of the same containers (or their compose project, or containers linked to them) and then fails with 504 (see updater.status). Unrelated updates do not block it. With or without resourceIds, a manual run updates opted-out containers too: those with the label com.getarcaneapp.arcane.updater=false or named in the autoUpdateExcludedContainers setting, and with the autoUpdateMode setting include those that are not included (Arcane v3.2.1 updater/handler.go:62 and updater/service.go:332), when they have a pending update (since Arcane v2.17.1. Without resourceIds that means every opted-out container with one. Containers only restarted as dependents still honor both.) automatic=true honors them, as the scheduled auto-update and the updater webhook do (project and container webhooks name their target and ignore them), compose services in the autoUpdateExcludedContainers setting included. Containers run by a Podman quadlet are always skipped (use podman.auto_update_run), and so are compose pre_start hook runners and job runs. When an update-policy label selects a newer tag for a compose service, the run first writes that tag into the project (into the .env variable when the image takes its tag from one, and since Arcane v3.2.0 the other services whose image uses that variable are updated with it). With the vulnerabilityUpdateGateEnabled setting on (and vulnerability management enabled), each new image is scanned first and one over the configured limits is not applied (item status blocked)." + blockedCountNote + pruneNote + " Only the scheduled auto-update waits for the autoUpdateDelay setting (hours since Arcane first saw the new image, and a container's com.getarcaneapp.arcane.updater.delay label overrides it, 0 included). A pull refused with one stored registry credential is retried with the next credential for that registry and then anonymously (since Arcane v3.2.1). This action applies at once. Needs confirm=true unless dryRun=true.",
		DestructiveWhen: []toolutil.DestructiveCondition{{Param: "dryRun", Values: []any{false}, Default: false}},
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "The run also recreates containers that have a pending update but are kept out of automatic updates: those with the label com.getarcaneapp.arcane.updater=false, those in the autoUpdateExcludedContainers setting and, when the autoUpdateMode setting is include, those not included. This holds with or without resourceIds. Pass automatic=true to leave them alone, compose services named in the setting included (without resourceIds the image such a service uses may still be pulled, but its container is not recreated).",
			When: []toolutil.DestructiveCondition{{Param: "automatic", Values: []any{false}, Default: false}},
		},
		Aliases:        []string{"auto update", "update all containers", "watchtower"},
		RelatedActions: []string{ActionStatus, ActionContainerUpdate, "image_update.check_images", "image_update.summary", "activity.get", "podman.auto_update_run"},
		Params: map[string]toolutil.ParamNote{
			"dryRun":      {Description: "Reports what the run would update without pulling, recreating or clearing any pending update: each candidate comes back as an item with status skipped and its old and new image. Default false. A dry run still writes its items to `updater.history`."},
			"forceUpdate": {Description: "Recreates the targeted containers even when the pulled image is unchanged (otherwise they are skipped or reported up_to_date). With type project or image it also pulls and recreates every matched container, not only those with a pending update. Without resourceIds it still acts only on pending updates. Default false."},
			"resourceIds": {Description: "Limits the run to these resources, read as type says: container IDs from `container.list`, project IDs from `project.list` or image references and IDs from `image.list`. Left out or empty, the run applies every pending update that `image_update` checks stored (not the per-project results of `updater.project_check`), to standalone and compose containers alike. Blank entries are dropped. With type project or image, no matching container fails the call with 400. With type container, an ID that matches no container comes back as an item with status failed and the result says success false, while the other IDs are still updated.", Example: []any{exampleProjectID}},
			"type":        {Description: "How resourceIds are read, in any letter case: container (the default when empty) takes full container IDs from `container.list`, project takes project IDs from `project.list` or compose: followed by a compose project name (a value that is no project ID counts as a compose project name too), and image takes image references such as nginx:1.27-alpine (docker.io/library/nginx:1.27-alpine matches the same) or full image IDs from `image.list`. With a project ID, services that build their image or set pull_policy never are skipped. Ignored without resourceIds. Any other value is refused with 400 (since Arcane v3.1.0, getarcaneapp/arcane#4814).", Example: "project"},
		},
		Example: map[string]any{"type": "project", "resourceIds": []any{exampleProjectID}, "dryRun": true},
		NextSteps: []string{
			"After a dryRun, call `updater.run` again with the same scope and without dryRun to apply what the items list.",
			"If a run without resourceIds checked nothing, earlier checks left no pending update it could apply: refresh them with `image_update.check_images` with action all and run again. Within `updater.run`, a compose project's results from `updater.project_check` are applied only with type project and the project ID (not compose: followed by a project name) in resourceIds. `project.lifecycle` with action updateservices applies them too.",
			newContainerIDStep,
		},
	},
	ActionStatus: {
		Usage:          "Live, in-memory view of updates in progress: updatingContainers and updatingProjects counts plus their containerIds and projectIds (compose project names, not project.list IDs). Check it before updater.run or updater.container_update: a synchronous call waits up to 2 minutes for an update of the same containers and then fails with 504, while updater.container_update with async=true returns its activity at once and its update is retried in the background until the other one ends. Since Arcane v3.2.1 auto-heal does not restart an unhealthy container listed here or belonging to a listed compose project.",
		RelatedActions: []string{ActionRun, ActionContainerUpdate},
		Example:        map[string]any{"environmentId": exampleEnvironmentID},
		NextSteps:      []string{"While containerIds lists a container you want to update, wait and call `updater.status` again: a synchronous `updater.run` or `updater.container_update` on it waits up to 2 minutes for that update and then fails with 504. projectIds holds compose project names, not `project.list` IDs."},
	},
}

// Specs returns the updater domain's catalog actions.
func Specs() []toolutil.ActionSpec {
	return overlay.MustApply(generatedSpecs())
}
