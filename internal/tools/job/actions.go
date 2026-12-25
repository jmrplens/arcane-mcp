// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package job

import "github.com/jmrplens/arcane-mcp/v3/internal/toolutil"

// Example values the examples share, with the shapes Arcane v3.2.1 uses:
// environment "0" is the local manager, job IDs are the fixed IDs of
// types/meta.go (jobMetadataRegistry, docker-client-refresh here),
// a run ID is a version 4 UUID (uuid.New in
// backend/internal/scheduler/runs/coordinator.go:85, which refuses any value
// uuid.Parse does not read, :86-88), and a schedule is a standard five-field
// cron expression (schedule.Normalize, internal/scheduler/schedule/cron.go:13,
// called by internal/job/service.go:196). The run ID is made up for these
// examples. docker-client-refresh is the example job because a manual run of
// it changes nothing but a cached Docker API version.
const (
	exampleEnvironmentID = "0"
	exampleJobID         = "docker-client-refresh"
	exampleRunID         = "5b3e9c7a-2f14-4d8b-a6e1-90c4f7d2b358"
)

// destructiveJobs are the jobs whose run deletes or replaces state across the
// environment, classified as the catalog actions doing the same are:
// scheduled-prune prunes what the prune settings select
// (internal/scheduler/scheduled_prune_job.go:55-117, PruneScheduled, like
// system.prune_all), and auto-update plans and applies container updates
// (auto_update_job.go:18-31, the auto-update workflow of
// internal/updater/service.go:2414, like updater.run). auto-patch builds
// patched images and, since Arcane v3.4.0 with the imageAutoPatchDeploy
// setting on, recreates the containers that run them (internal/image/
// service.go:244-262 at v3.4.1): no argument shows the setting, so every
// run of it asks (D10). The other fixed jobs are
// not: auto-heal restarts containers (container.lifecycle restart asks only
// for a container of a .kube quadlet or a podman-kube@ unit, and a job names
// none), provider-refresh reads the variable providers again
// (variable.provider_refresh), the backup children delete only what their retention says
// (volume_backup.create with a policyId is not destructive), and the cleanup
// jobs delete only what is past its retention, which the schedule deletes
// anyway. A gitops-sync:<syncId> child runs a GitOps sync, as gitops.sync
// does (destructive), so destructiveWhen names that family by its prefix
// (entityjobs.GitOpsSyncJobPrefix, internal/scheduler/entityjobs/
// entityjobs.go:30, which internal/job/service.go:486 compares with a
// case-sensitive strings.HasPrefix). The volume-backup:<policyId> and
// system-backup:<policyId> children are backups, like the fixed backup jobs.
//
// Since Arcane v3.5.0 a plugin with background access registers each of its
// scheduled commands as the job plugin-<pluginId>.<command>
// (internal/plugin/hooks.go:359-368). job.list does not show it, and the
// manager runs it by id like any registered job (validateLocalJob,
// internal/job/service.go:506-535). Only the plugin knows what its command
// does, so a run of one asks, as plugin.call does: a plugin's command asks
// whichever action starts it. No fixed job's id starts with plugin-
// (types/meta.go).
var destructiveJobs = []any{"scheduled-prune", "auto-update", "auto-patch"}

// destructiveWhen is the condition job.run and job.run_lifecycle share: a
// fixed job of destructiveJobs, a gitops-sync child or a plugin's command.
var destructiveWhen = []toolutil.DestructiveCondition{
	{Param: "jobId", Values: destructiveJobs},
	{Param: "jobId", Prefix: "gitops-sync:"},
	{Param: "jobId", Prefix: "plugin-"},
}

// destructiveJobsNote is the confirmation note of a run (or a retry) of one
// of destructiveJobs, of a gitops-sync child or of a plugin's command. The prune defaults are
// those of internal/settings/model.go:95-102 (pruneContainerMode stopped,
// pruneImageMode dangling, pruneNetworkMode unused, volumes and build cache
// none). A gitops-sync child runs the sync step of the gitops-sync
// workflow (internal/gitops/service.go:278-334): skipped when the sync has
// autoSync off (:302-304) or its repository is disabled (:318-325 and
// SkipRunFn :363-365), and, whatever the trigger, when a deploy sync's
// branch head is still its last synced commit with no redeploy pending
// (SkipRunFn :357-371, gitops/children/sync/service.go:126-141), otherwise
// PerformSync as gitops.sync runs it (the note repeats that action's).
const destructiveJobsNote = "scheduled-prune removes from the whole environment what the prune settings select (by default stopped containers, dangling images and unused networks), not only what this conversation created. auto-update pulls newer images and recreates every container with a pending update that automatic updates cover. auto-patch builds patched images and, when the imageAutoPatchDeploy setting is on, recreates the containers that run the originals (those that need approval wait in updater.patch_list). A gitops-sync:<syncId> child runs that GitOps sync unless it is skipped (auto sync off, repository disabled, or a deploy sync whose branch is unchanged since its last successful run): a deploy sync writes the branch's files over the project's and redeploys it when it is running or redeployAfterSync is on, a backup sync pushes a commit to the repository, and a bidirectional sync does both. A plugin-<pluginId>.<command> job runs a scheduled command of an installed plugin, which can do anything the plugin can: Arcane does not say what it does."

// cronRules is the sentence every interval of job.schedules_update shares.
// JobService.UpdateJobSchedules (internal/job/service.go:132-233) checks each
// submitted non-empty value with schedule.Normalize before saving anything,
// SettingsService.prepareUpdateValues (internal/settings/service.go:601-640)
// stores an empty value as the field's default (cmp.Or, :616) and refuses a
// key set by an environment variable (:621-627). Schedules run in the time
// zone of Arcane's TZ variable (config.GetLocation, config.go:345, reported
// as timezone by job.list).
const cronRules = " A standard five-field cron expression (minute hour day-of-month month day-of-week, Arcane v3 dropped the seconds field) or a descriptor such as @hourly or @every 30m, in the time zone of the Arcane instance (the timezone field of `job.list`). An expression the parser refuses, six fields included, fails the whole request, and an empty string restores the default."

// overlay refines the generated declarations of the job domain: discovery
// hints, narrative, and handlers for actions with behavior of their own.
var overlay = toolutil.Overlay{
	ActionList: {
		Usage: "Start here: lists every background job of the environment, sorted by id, with its id (the jobId of the other job actions), name, category, schedule, nextRun, enabled, canRunManually, isContinuous, managerOnly, prerequisites (each with isMet), currentRun, lastRun, lastSuccess, lastError and workerHealth (for the image-polling worker, and status needs_attention for a job whose schedule is not installed). " +
			"Per-entity jobs are listed as children of their parent: gitops-sync:<syncId> for a GitOps sync with auto sync, volume-backup:<policyId> and system-backup:<policyId> for backup policies, each with its own id to pass as jobId. On the local environment environment-health is listed as environment-health:0. The scheduled commands of installed plugins are jobs too, plugin-<pluginId>.<command>, and are not listed here: plugin.list names them. " +
			"The answer also has timezone (the zone schedules run in) and isAgent. For a remote environment the agent's catalog is returned (isAgent true) with the manager's delivery records applied. It lists the managerOnly jobs too, which only the manager runs (provider-refresh, since Arcane v3.4.1, is one: it reads the variable providers again and sends their values to the environments). When the agent cannot be reached the last catalog seen comes back with offline true.",
		Aliases:        []string{"scheduled tasks", "cron jobs", "background tasks"},
		RelatedActions: []string{ActionRun, ActionListRuns, ActionSchedulesGet, ActionRunLifecycle},
		Example:        map[string]any{"environmentId": exampleEnvironmentID},
		NextSteps:      []string{"Pass a job's id (or a child's) as jobId to `job.run` to run it now (only when canRunManually is true, the job is enabled and every prerequisite isMet), or to `job.list_runs` for its run history."},
	},
	ActionRun: {
		Usage: "Starts a job now (jobId from job.list, a child's id included), as action says. action run queues a run and answers 202 with runId and status (queued for a new run), the job running in the background. runId is optional: Arcane assigns a UUID when it is omitted, and passing your own UUID (as runId or idempotencyKey, which must agree) makes a repeated call return the same run instead of queuing another. A manual run never joins another queued run of the job. " +
			"On the local environment the job must have canRunManually true, be enabled and have every prerequisite met, or the call fails with 400 (job cannot be run manually, job is disabled, job prerequisites are not met, and job is not registered for an unknown id). Registered per-entity jobs that job.list does not show, such as project-backup:<policyId>, run by id too. So does plugin-<pluginId>.<command>, a scheduled command of an installed plugin (its schedules are the names after schedule. in the hooks of plugin.list): it exists only while the plugin has background access, it can be started only on environment 0 (job is not remotely runnable elsewhere), and its runs need confirm=true, because Arcane does not say what the command does. " +
			"On a remote environment the manager queues the run and delivers it to the agent: the environment must be enabled, and only jobs that are not managerOnly and can run manually (and gitops-sync or volume-backup children) are accepted, others fail with job is not remotely runnable. A job disabled on the agent, or one whose prerequisites are not met there, ends canceled. " +
			"The run is checked again when it starts: it fails when its requester no longer holds jobs:run. scheduled-prune, auto-update and auto-patch can change the environment (a prune, container recreation), so those runs need confirm=true. auto-patch needs the imageAutoPatchEnabled setting on, Docker's containerd image store and a stored vulnerability scan with fixable findings, and what it proposes for approval is in updater.patch_list. provider-refresh runs on the manager only (environment 0). One provider that cannot be read makes the run end failed, with that provider's error in outcome.message, although it keeps its last values and the environments still get them and those of the other providers. partial means every provider was read but some environments did not get the values. A gitops-sync child runs that sync the way its schedule does: it ends skipped when the repository is disabled, auto sync was switched off, or (for a deploy sync) the branch head is still the commit of the last successful sync and no redeploy is pending (since Arcane v3.4.0 a sync on the local environment whose redeployPolicy is always is not skipped for that, and redeploys its project), and otherwise it syncs as gitops.sync does, which can redeploy the project, so its runs need confirm=true too. " +
			"action restart restarts a worker of an instance with local Docker, an agent included, and queues no run: image-polling, or since Arcane v3.4.0 metrics-sampler, which records the metrics history, is not in job.list and cannot be run. Any other jobId fails with watcher not found.",
		Aliases:         []string{"trigger job", "run job now", "restart job worker"},
		RelatedActions:  []string{ActionList, ActionGetRun, ActionListRuns, ActionRunLifecycle, "gitops.sync", "updater.patch_list", "variable.provider_refresh"},
		Destructive:     new(true),
		DestructiveWhen: destructiveWhen,
		// A plugin's job can have a longer id than the question shows.
		ConfirmNote: &toolutil.ConfirmNote{Text: destructiveJobsNote, Values: []string{"jobId"}},
		Params: map[string]toolutil.ParamNote{
			"jobId":          {Description: "ID of the job, the id of an entry of `job.list` or of one of its children (gitops-sync:<syncId>, volume-backup:<policyId>, system-backup:<policyId>), or plugin-<pluginId>.<command> for a schedule of a plugin in `plugin.list`. Runs of scheduled-prune, auto-update, auto-patch, any gitops-sync:<syncId> child and any plugin- job need confirmation.", Example: exampleJobID},
			"action":         {Description: "run queues a run of the job, restart restarts the image-polling or metrics-sampler worker without queuing a run.", Example: "run"},
			"runId":          {Description: "With action run, a UUID of your own for the new run (the runId that `job.get_run` then takes), so that repeating the call returns the existing run with that ID, in whatever state, instead of queuing another. Arcane makes a random one when it is left out, refuses a value that is not a UUID (invalid run ID) and one that differs from idempotencyKey (Conflicting run IDs).", Example: exampleRunID},
			"idempotencyKey": {Description: "Sent as the Idempotency-Key header and used as the run's ID when runId is left out: a UUID that makes a repeated call return the existing run of this job with that ID instead of queuing another. Pass it, runId, or both with the same value.", Example: exampleRunID},
		},
		Example:   map[string]any{"jobId": exampleJobID, "action": "run"},
		NextSteps: []string{"Poll `job.get_run` with this jobId and the returned runId until the status is succeeded, partial, skipped, failed or canceled.", "While the run is still queued and never attempted, `job.run_lifecycle` with action cancel withdraws it.", "After action restart, the workerHealth of image-polling in `job.list` shows whether the worker runs again."},
	},
	ActionGetRun: {
		Usage: "Reads one run: status (queued, waiting, running, retrying, succeeded, partial, skipped, failed or canceled), trigger (manual, scheduled, startup, watcher, remote, internal or save), attemptCount, attempts, outcome (message, targets, steps), activityId (for activity.get, set on manual runs and on the runs of auto-update, auto-patch, auto-heal, scheduled-prune, vulnerability-scan and the gitops-sync, volume-backup and system-backup children), timestamps and the remote delivery flags (remoteAccepted, remoteSettled and others). " +
			"runId comes from job.run or job.list_runs. A manual or remote run that retention dropped from job.list_runs can still be read here, without its attempts and targets. On a remote environment a run the manager has no record of is read from the agent. Poll this after job.run until the status is terminal.",
		RelatedActions: []string{ActionRun, ActionListRuns, ActionRunLifecycle, "activity.get"},
		Example:        map[string]any{"jobId": exampleJobID, "runId": exampleRunID},
		NextSteps:      []string{"When the status is failed or partial, requeue the same run with `job.run_lifecycle` and action retry once its cause is fixed.", "When activityId is set, `activity.get` with that ID shows the run's progress messages."},
	},
	ActionListRuns: {
		Usage: "Paginated run history of one job (jobId from job.list), newest first: page (default 1) and limit (default 20, max 100). The result has runs, total, page and limit. " +
			"Arcane keeps the 50 newest finished runs of a job for at most 7 days (and remote runs until their delivery is settled), so older runs drop out, and past the 10 newest a succeeded, skipped or canceled run loses its attempts and targets. For a remote environment it merges the agent's history with the manager's delivery records. Use it to find a runId for job.get_run or job.run_lifecycle.",
		RelatedActions: []string{ActionList, ActionGetRun, ActionRunLifecycle},
		Params: map[string]toolutil.ParamNote{
			"page": {Description: "Page of the run history, newest run first, counted from 1 (default 1). A page past the last one returns an empty runs list with the full total.", Example: 2},
		},
		Example:   map[string]any{"jobId": exampleJobID, "limit": 10},
		NextSteps: []string{"Pass a run's id as runId to `job.get_run` for its attempts and outcome, or to `job.run_lifecycle` with action retry when its status is failed or partial."},
	},
	ActionRunLifecycle: {
		Usage: "Acts on an existing run (jobId and runId from job.run or job.list_runs), as action says, and returns the run. " +
			"retry requeues the run under the same runId, keeping its outcome and target progress: only failed or partial runs are eligible (run is not eligible for retry), on the local environment the job must still be manually runnable, enabled and with its prerequisites met, remote work whose outcome is not yet confirmed is refused, and a run that retention already dropped from job.list_runs cannot be restarted. " +
			"cancel withdraws a run only while it is queued and never attempted or delivered (only unstarted pending runs can be canceled): it cannot stop a running job. " +
			"ack marks a finished run as settled (remoteSettled true, refused with run is not terminal before it ends) so retention can drop a delivered remote run, without changing its status. On a remote environment retry and cancel of a run the manager has no record of go to the agent, and ack needs the manager's record (404 otherwise). " +
			"Calls on a run of scheduled-prune, auto-update, auto-patch, a gitops-sync:<syncId> child or a plugin-<pluginId>.<command> job need confirm=true, because a retry runs that job again. To start a fresh run use job.run.",
		Aliases:         []string{"retry job run", "cancel job run", "acknowledge job run"},
		RelatedActions:  []string{ActionListRuns, ActionGetRun, ActionRun},
		Destructive:     new(true),
		DestructiveWhen: destructiveWhen,
		// One condition cannot say "jobId is one of these and action is
		// retry" (conditions are OR-ed), so cancel and ack of such a run ask
		// too, and the note says they change nothing.
		ConfirmNote: &toolutil.ConfirmNote{
			Text:   "A retry runs the job again. " + destructiveJobsNote + " A cancel or an ack only changes the run record.",
			Values: []string{"jobId"},
		},
		Params: map[string]toolutil.ParamNote{
			"action": {Description: "retry requeues a failed or partial run, cancel withdraws a run still queued and never attempted, ack settles a finished run.", Example: "retry"},
		},
		Example:   map[string]any{"jobId": exampleJobID, "runId": exampleRunID, "action": "retry"},
		NextSteps: []string{"After a retry, poll `job.get_run` with the same runId until the status is terminal again: attemptCount grows with each attempt."},
	},
	ActionSchedulesGet: {
		Usage: "Returns the cron expressions of the ten configurable job intervals (environmentHealthInterval, eventCleanupInterval, expiredSessionsCleanupInterval, autoUpdateInterval, dockerClientRefreshInterval, pollingInterval, scheduledPruneInterval, vulnerabilityScanInterval, imageAutoPatchInterval and autoHealInterval). " +
			"For a remote environment they are the agent's own. Read it before job.schedules_update. job.list shows each job's effective schedule and nextRun, also of the jobs whose schedule is a setting outside these ten, such as provider-refresh (providerRefreshInterval, hourly by default, with providerRefreshEnabled to switch it, both changed with settings.update).",
		RelatedActions: []string{ActionSchedulesUpdate, ActionList, "settings.environment_update", "settings.update"},
		Example:        map[string]any{"environmentId": exampleEnvironmentID},
		NextSteps:      []string{"To change an interval, pass only that field, with a new cron expression, to `job.schedules_update`."},
	},
	ActionSchedulesUpdate: {
		// Arcane's summary offers a comma-separated environment list, which
		// this server refuses (one environment per call).
		Description: "Update background job cron schedules and reschedule running jobs",
		Usage: "Changes only the interval fields you pass (omit the others). Each value is a standard five-field cron expression (e.g. '30 */6 * * *', Arcane v3 dropped the seconds field, so six fields are refused with expected five fields) or a descriptor such as '@every 5m', and an invalid one rejects the whole request with 400 before anything is saved. " +
			"Affected jobs are rescheduled immediately and the full schedule config is returned. For a remote environment the agent's own schedules change. Refused when Arcane's UI configuration is disabled or when the interval is set by an environment variable.",
		Aliases:        []string{"change cron schedule", "set job interval"},
		RelatedActions: []string{ActionSchedulesGet, ActionList},
		Params: map[string]toolutil.ParamNote{
			"autoHealInterval":               {Description: "When the auto-heal job checks container health and restarts unhealthy containers, default */5 * * * * (every 5 minutes). It runs only while the autoHealEnabled setting is true (`settings.environment_update`)." + cronRules, Example: "*/2 * * * *"},
			"autoUpdateInterval":             {Description: "When the auto-update job updates containers whose images have a newer version, default 0 0 * * * (daily at midnight). It runs only while the autoUpdate and pollingEnabled settings are true (`settings.environment_update`)." + cronRules, Example: "0 4 * * *"},
			"dockerClientRefreshInterval":    {Description: "When the docker-client-refresh job refreshes the cached Docker API version (after a daemon restart or upgrade), default */5 * * * * (every 5 minutes)." + cronRules, Example: "*/10 * * * *"},
			"environmentHealthInterval":      {Description: "When the environment-health job checks the connectivity of every enabled environment, default */2 * * * * (every 2 minutes). Only the manager runs it, so it matters on environment 0 only." + cronRules, Example: "*/5 * * * *"},
			"eventCleanupInterval":           {Description: "When the event-cleanup job deletes events older than 36 hours and prunes the activity, build, auto-update and image patch history past their retention settings, default 0 */6 * * * (every 6 hours)." + cronRules, Example: "30 */12 * * *"},
			"expiredSessionsCleanupInterval": {Description: "When the expired-sessions-cleanup job deletes expired sessions and sessions revoked more than 7 days ago, default 0 0 * * * (daily at midnight). Only the manager runs it, so it matters on environment 0 only." + cronRules, Example: "@daily"},
			"imageAutoPatchInterval":         {Description: "When the auto-patch job patches images whose latest scan found fixable OS package vulnerabilities (and, with the imageAutoPatchDeploy setting on, recreates their containers), default 0 3 * * * (daily at 03:00). It runs only while the imageAutoPatchEnabled and featureVulnerabilityManagementEnabled settings are true (`settings.environment_update`)." + cronRules, Example: "0 5 * * 0"},
			"pollingInterval":                {Description: "When the image-polling job checks registries for image updates (it also checks after Docker image changes), default 0 * * * * (hourly). It runs only while the pollingEnabled setting is true (`settings.environment_update`)." + cronRules, Example: "0 */6 * * *"},
			"scheduledPruneInterval":         {Description: "When the scheduled-prune job prunes what the prune settings select (by default stopped containers, dangling images and unused networks, and volumes or build cache only once pruneVolumeMode or pruneBuildCacheMode is set with `settings.environment_update`), default 0 0 * * * (daily at midnight). It runs only while the scheduledPruneEnabled setting is true (`settings.environment_update`)." + cronRules, Example: "0 2 * * 6"},
			"vulnerabilityScanInterval":      {Description: "When the vulnerability-scan job scans every image with Trivy, default 0 0 * * * (daily at midnight). It runs only while the vulnerabilityScanEnabled and featureVulnerabilityManagementEnabled settings are true (`settings.environment_update`)." + cronRules, Example: "0 1 * * *"},
		},
		Example:   map[string]any{"environmentId": exampleEnvironmentID, "pollingInterval": "0 */6 * * *", "autoHealInterval": "@every 2m"},
		NextSteps: []string{"`job.list` shows each rescheduled job's schedule and its nextRun in the new timing."},
	},
}

// Specs returns the job domain's catalog actions.
func Specs() []toolutil.ActionSpec {
	return overlay.MustApply(generatedSpecs())
}
