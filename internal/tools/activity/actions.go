// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package activity

import "github.com/jmrplens/arcane-mcp/v3/internal/toolutil"

// Example values the examples share, with the shapes Arcane v3.2.1 uses
// (backend/internal/activity): most activity IDs are random version 4 UUIDs
// (activity/service.go StartActivity, job/service.go:391 ActivityID), a
// workflow's carry the workflow name (an image update check is
// image-check-<uuid v7>, or image-check-<runId>-<attempt> inside a job run,
// scheduler/flow/flow.go:311-314), environment "0" is the
// manager's local environment, and the filters take Arcane's own status and
// type names (types/activity.go).
const (
	exampleActivityID    = "0ebb0471-65a3-4e5f-8940-c4bf524e25f0"
	exampleEnvironmentID = "0"
)

// activityIDSource says where an activityId comes from and which environment
// it must be read in: Arcane looks the activity up by ID and environment
// (ActivityService.GetActivityDetail and CancelActivity) and, for a remote
// environment, asks its agent when the manager has no copy.
const activityIDSource = "the id of an entry of `activity.list`, or the activityId that a long-running action such as `image.pull`, `project.deploy` with action up or `system.prune_all` returns. Pass the environmentId the activity was listed or started in, else Arcane answers 'activity not found'."

// activityTypes are the type values Arcane v3.2.1 records
// (types/activity.go:76-106). resource_action covers volume, network and
// project file changes, backups, restores, transfers and environment syncs.
const activityTypes = "image_pull, image_build, image_update_check, image_patch, project_pull, project_build, project_deploy, project_redeploy, project_down, project_restart, project_destroy, project_job_run, container_start, container_stop, container_restart, container_redeploy, container_edit, container_delete, container_kill, container_pause, container_unpause, vulnerability_scan, auto_update, system_prune, resource_action or job_run"

// overlay refines the generated declarations of the activity domain: discovery
// hints, narrative, and handlers for actions with behavior of their own.
var overlay = toolutil.Overlay{
	ActionList: {
		Usage:          "Background tasks of one environment: image pulls, builds and update checks, project and container lifecycle actions (also the container ones a webhook triggers, while a project or GitOps webhook is a job_run whose messages give each target's outcome, and only on a remote environment does its project up, down, restart or redeploy also have an activity of its own, recorded by the agent), volume, network and project changes, backups, transfers, scans, prunes and job runs. By default queued or running ones come first, then finished ones newest first (sort overrides this). Each has id, type, status, progress, step, latestMessage, error, resourceType, resourceId, resourceName, startedBy (System for scheduled and webhook work, and on a remote environment, since Arcane v3.4.0, the manager user whose request the agent runs, while 'agent' is left for what the manager forwards without a user, such as a webhook's action, and for every forwarded request on older agents) and durationMs. queued means it waits for a free slot (maxConcurrentActivities, 5 per environment by default, 0 for no limit), or for a job_run that its run waits or retries. A failed one has its reason in error. Filter by status, type or resourceType. Search matches type, resource name, latest message and error. totalItems and totalPages are counted only with includeTotal. For a remote environment the agent's activities are merged with those the manager records for that environment itself (such as job runs and environment syncs), and only the manager's are listed while the agent is unreachable. Finished activities are deleted after activityHistoryRetentionDays (30) and beyond activityHistoryMaxEntries (1000) per environment by the event cleanup job. For the audit log of what happened use event.list.",
		Aliases:        []string{"background tasks", "running operations", "task progress", "activity center"},
		RelatedActions: []string{ActionGet, ActionCancel, ActionClearHistory, "event.list"},
		Params: map[string]toolutil.ParamNote{
			"search":       {Description: "Text matched as a substring of each activity's type (such as image_pull), resource name, latest message or error text. The step is not searched.", Example: "nginx"},
			"sort":         {Description: "Field to sort by: type, status, resourceType, resourceName, startedAt, endedAt, durationMs or createdAt. Empty keeps the default order (queued and running first, then finished ones newest first). Any other name drops that default and orders by id ascending alone.", Example: "startedAt"},
			"order":        {Description: "Direction for sort: asc or desc (default desc, any other value sorts ascending). Ignored when sort is empty."},
			"start":        {Description: "Index of the first activity to return (0 is the first), for paging with limit. Ignored when limit is -1."},
			"limit":        {Description: "Page size: default 50, at most 100 (a larger value returns 100). 0 or below -1 means 20, and -1 returns every matching activity."},
			"includeTotal": {Description: "true counts every matching activity so totalItems and totalPages are exact. Without it they are not counted (Arcane sends -1) and hasNextPage says whether more activities follow."},
			"status":       {Description: "One status or several comma-separated, matched exactly: queued, running, success, failed or cancelled. Empty lists every status.", Example: "queued,running"},
			"type":         {Description: "One activity type or several comma-separated, matched exactly: " + activityTypes + ". resource_action covers volume, network and project changes, backups, restores, transfers and environment syncs.", Example: "image_pull"},
			"resourceType": {Description: "Kind of object the activity is about, one or several comma-separated, matched exactly: for example container, image, images (several images in one run), project, volume, network, environment, system, system_backup, volume_backup or job.", Example: "project"},
		},
		Example: map[string]any{"status": "failed", "type": "project_deploy,project_redeploy", "limit": 20},
		NextSteps: []string{
			"Pass an activity's id as activityId to `activity.get` for its message log (the list carries only latestMessage), or to `activity.cancel` while its status is queued or running.",
			"For a job_run activity, metadata.jobId and metadata.runId are the jobId and runId of `job.get_run`, and metadata.domainActivityId, when set, is the activity of the work the run started (a system_prune, for example), with its own messages in `activity.get`. `activity.cancel` refuses the job_run itself, and `job.run_lifecycle` with action cancel stops such a run only while it is queued and not yet attempted: a running job run cannot be stopped.",
		},
	},
	ActionGet: {
		Usage:          "One activity (activityId from activity.list, or the activityId returned by long-running actions such as environment.sync) with its output messages (level info, success, warning or error) in chronological order. limit keeps only the newest N messages (default and maximum 500). For a remote environment Arcane asks the agent when the manager has no record of it. Poll it until activity.status is success, failed or cancelled to follow progress: a failed one has the reason in the error field of activity.",
		Aliases:        []string{"task status"},
		RelatedActions: []string{ActionList, ActionCancel, "environment.sync"},
		Params: map[string]toolutil.ParamNote{
			"activityId": {Description: "ID of the activity to read: " + activityIDSource, Example: exampleActivityID},
			"limit":      {Description: "Keeps only the newest N messages, still returned oldest first. Default 500, and 0 or less or more than 500 also returns 500.", Example: 100},
		},
		Example: map[string]any{"activityId": exampleActivityID, "limit": 100},
		NextSteps: []string{
			"While activity.status is queued or running, call `activity.get` again to follow step, progress and new messages, or stop the work with `activity.cancel` (not a job_run activity).",
			"For a job_run activity, metadata.jobId and metadata.runId lead to `job.get_run`, which shows the run's attempts and outcome.",
		},
	},
	ActionCancel: {
		Usage:          "Cancels a queued or running activity (activityId from activity.list). A finished one, or any job_run activity, is refused with 409 'activity is not running' (job.run_lifecycle (action cancel) cancels a job run only while it is queued and not yet attempted). When the work is still running in Arcane the returned activity is the snapshot from before the cancellation (still queued or running), so poll activity.get until it reaches a final status. The action that started it then fails with a cancellation and the activity ends cancelled, with latestMessage 'Cancelled by user' or a text of its type such as 'System prune cancelled', unless the work finished first. Work no runner holds (e.g. after a restart) is marked cancelled directly with 'Cancelled by user' and returned as cancelled. Either way a warning message 'Cancellation requested by <name>' is added, naming the caller, on a remote environment's agent too since Arcane v3.4.2 (older agents name their synthetic user 'agent'). For a remote environment Arcane cancels the manager's own record of it when it has one, else asks the agent.",
		RelatedActions: []string{ActionList, ActionGet, "job.run_lifecycle"},
		Params: map[string]toolutil.ParamNote{
			"activityId":  {Description: "ID of the queued or running activity to cancel: " + activityIDSource + " A job_run activity is refused: `job.run_lifecycle` with action cancel cancels its run only while it is queued and not yet attempted.", Example: exampleActivityID},
			"requestedBy": {Description: "Meant to name the canceller in the activity's 'Cancellation requested by' message (empty means 'a user'), but in practice ignored: Arcane prefers the caller's display name, else username, and every authenticated request carries a user (the API key's or login's owner, also on an agent the manager forwards to since Arcane v3.4.2, where older agents name their synthetic user 'agent')."},
		},
		Example:   map[string]any{"activityId": exampleActivityID},
		NextSteps: []string{"When the returned status is still queued or running the work is unwinding: poll `activity.get` until the status leaves queued and running (usually cancelled, but work that was already finishing can still end success or failed)."},
	},
	ActionClearHistory: {
		Usage:          "Deletes the finished (success, failed, cancelled) activities of this one environment, those of every user and of scheduled work, with their messages, and returns the deleted count. For a remote environment it clears the manager's own records for it first, then the agent's, and returns the sum: when the agent is unreachable the call fails although the manager's records are already gone. Queued and running activities and the event log (event.list) are untouched.",
		RelatedActions: []string{ActionList, "event.list"},
		ConfirmNote:    &toolutil.ConfirmNote{Text: "Every finished activity of the environment is deleted with its messages, those of every user and of scheduled work, not only the ones this conversation started."},
		Example:        map[string]any{"environmentId": exampleEnvironmentID},
		NoNextSteps:    "The answer is only the count of deleted activities: the finished history is gone and nothing carries over.",
	},
}

// Specs returns the activity domain's catalog actions.
func Specs() []toolutil.ActionSpec {
	return overlay.MustApply(generatedSpecs())
}
