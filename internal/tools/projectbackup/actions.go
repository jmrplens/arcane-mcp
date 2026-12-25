// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package projectbackup

import "github.com/jmrplens/arcane-mcp/v3/internal/toolutil"

// Example values the examples share. Arcane v3.2.1 gives projects, backups,
// policies and S3 destinations random version 4 UUIDs (database.BaseModel,
// uuid.New in project/children/backup/service.go resolvePlan), and the
// local environment the ID 0. A schedule is the five-field cron that
// schedule.Normalize accepts (backup.ValidatePolicyUpdate,
// backend/internal/backup/service.go:1088). None is a real instance's.
const (
	exampleEnvironmentID   = "0"
	exampleProjectID       = "6a1d9e43-2b7c-4f85-a0e3-9c5b8d17f246"
	exampleBackupID        = "d29b4f61-7e3a-4c08-b5f1-3a8e6c0d2b97"
	examplePolicyID        = "8c3f1a5e-9d27-4b60-a4e8-1f7b2c9d0e53"
	exampleS3DestinationID = "4b8e2c6a-1f9d-4a73-8e05-b7d3c9f1a264"
	exampleVolumeKey       = "db-data"
	exampleSchedule        = "0 3 * * *"
	exampleNewProject      = "shop-restored"
)

// Notes several actions share, read in Arcane v3.2.1
// (backend/internal/project/children/backup/service.go): a backup is loaded
// by its ID and is not found (404) when it belongs to another project (Get,
// Delete, restorable), only a backup that succeeded and still has a snapshot
// can be restored (restorable), one backup or restore runs per project at a
// time (admit, errAlreadyRunning, 409), and project backups are written to
// the same repository as volume backups (VolumeRepository.Local). On a
// remote environment the manager forwards the call to the environment's
// agent, which keeps its own backups and policies.
const (
	projectIDNote  = "ID of the project, from `project.list`."
	backupIDNote   = "ID of the backup, from `project_backup.list`. A backup of another project is not found (404)."
	notFoundNote   = " A backup of another project, or an unknown one, gives 404 project backup not found."
	busyNote       = "409 a backup or restore of this project is already running"
	succeededNote  = " Only a backup whose status is succeeded can be restored: a running or failed one is refused with 400 only a backup that succeeded can be restored."
	remoteEnvNote  = " On a remote environment the call runs on that environment's agent, which keeps its own backups."
	volumeKeysNote = "Compose keys (the names under volumes: in the compose file), as `project_backup.options` lists them, not Docker volume names."
	repositoryNote = " Project and volume backups share the environment's backup repository."
	// needsReadNote and needsBackupNote close the usage with the permission
	// the route asks for.
	needsReadNote   = " Needs projects:read."
	needsBackupNote = " Needs projects:backup."
	// bindKeysNote follows volumeKeysNote: a bind mount (Arcane v3.4.0) has
	// no compose key, bundle/service.go gives it its source path as key.
	bindKeysNote = " A bind mount (since Arcane v3.4.0) is named by its key there, the absolute host path."
)

// overlay refines the generated declarations of the project_backup domain
// (Arcane v3.2.1, with the bind mounts of v3.4.0 read in v3.4.1's
// children/backup/helpers.go binds, children/backup/service.go and
// children/bundle/service.go RestoreAsNew): snapshots of a project's files
// and of the data of its volumes, taken by hand or by the project's
// policies, restored over the project or into a new one.
var overlay = toolutil.Overlay{
	ActionList: {
		Usage: "The project's backups, newest first (limit defaults to 20, includeTotal returns exact totals), each with id, status (running, succeeded or failed), " +
			"trigger (manual, scheduled, safety for the backup a restore takes first, or discovered for one `backup.project_discover` recorded), destination (local, s3 or local_s3), " +
			"policyId of the policy that scheduled it (a project policy's id, or global-project:<policy>:<project> for a global one), localSnapshotId, remoteSnapshotId, " +
			"s3DestinationName and remoteAvailable (whether S3 still holds the copy, left out when unknown), the volumes it lists with included true for those whose data it holds (kind bind is a host directory, its key the host path), " +
			"files (whether it holds the project files), size, stoppedContainers, error and completedAt. " +
			"The project is not looked up: an unknown projectId gives an empty list, and the backups of a destroyed project stay listed under its old ID." + remoteEnvNote + needsReadNote,
		RelatedActions: []string{ActionGet, ActionCreate, ActionRestore, ActionRestoreAsNew, "project.list"},
		Params:         map[string]toolutil.ParamNote{"projectId": {Description: "ID of the project, from `project.list`. An unknown ID gives an empty list, not 404.", Example: exampleProjectID}},
		Example:        map[string]any{"environmentId": exampleEnvironmentID, "projectId": exampleProjectID},
		NextSteps:      []string{"Restore a succeeded backup over the project with `project_backup.restore`, or into a new project with `project_backup.restore_as_new`."},
	},
	ActionGet: {
		Usage: "One backup of the project as Arcane stores it: status (running, succeeded or failed), error, trigger, destination, policyId, the snapshot IDs, the volumes it lists (included true for those whose data it holds, kind bind for a host directory), " +
			"files, size, stoppedContainers, createdAt and completedAt. Unlike `project_backup.list` it leaves out s3DestinationName and remoteAvailable, and unlike `project_backup.create` the activityId." +
			notFoundNote + remoteEnvNote + needsReadNote,
		RelatedActions: []string{ActionList, ActionRestore, ActionDelete},
		Params:         map[string]toolutil.ParamNote{"projectId": {Description: projectIDNote, Example: exampleProjectID}, "backupId": {Description: backupIDNote, Example: exampleBackupID}},
		Example:        map[string]any{"environmentId": exampleEnvironmentID, "projectId": exampleProjectID, "backupId": exampleBackupID},
		NextSteps:      []string{"While status is running, read it again until it is succeeded or failed (error says why it failed)."},
	},
	ActionCreate: {
		Usage: "Backs up the project's files (always) and the data of its volumes as one snapshot and answers 202 at once with the new backup: id, status running and the activityId of its run. " +
			"volumes picks compose keys: left out, every volume that exists and keeps its data in Docker (included true in `project_backup.options`), [] none, so only the files. " +
			"A key the project does not have, a volume not created yet, one whose data is outside Docker (an external or driver-options volume) and the volume holding Arcane's backups are refused with 400. " +
			"A host directory the project bind mounts is never backed up unless volumes names its absolute path, as `project_backup.options` lists it (kind bind, since Arcane v3.4.0): name the volumes to keep beside it too, since the list replaces the default. " +
			"stopContainers defaults to true: the project's running containers are stopped for the snapshot and started again afterwards (other containers keep running, and so do Arcane's own and, since Arcane v3.5.0, the Docker socket proxy Arcane connects through when the project holds it), which also needs projects:down and projects:deploy while they run, 403 otherwise. " +
			"With false the backup is taken live, and data a running container writes meanwhile may be captured inconsistently. " +
			"destination is local by default, s3 or local_s3 with s3DestinationId (400 without it, and for any other destination). " +
			"A local_s3 backup whose S3 copy fails still ends succeeded, with destination local and the error kept. " +
			"The files are read through the project folder as Arcane's own container mounts it: an Arcane that runs in a container the Docker daemon it manages does not hold (DOCKER_HOST pointing at another daemon) " +
			"finds no container of its own, and every backup it starts ends failed with failed to inspect Arcane container mounts. " +
			"Refused with 400 when the project's compose files cannot be loaded, and with " + busyNote + "." + repositoryNote + remoteEnvNote + needsBackupNote,
		Aliases:        []string{"backup project", "snapshot project"},
		RelatedActions: []string{ActionOptions, ActionGet, ActionList, "activity.get", "s3_destination.list"},
		Params: map[string]toolutil.ParamNote{
			"projectId":       {Description: projectIDNote, Example: exampleProjectID},
			"volumes":         {Description: volumeKeysNote + bindKeysNote + " Left out, every volume that exists and keeps its data in Docker is included, and no bind mount. An empty list backs up only the project files.", Example: []any{exampleVolumeKey}},
			"s3DestinationId": {Description: "ID of the S3 destination, from `s3_destination.list`. Required for destination s3 or local_s3 (400 without it) and ignored for a local backup.", Example: exampleS3DestinationID},
		},
		Example:   map[string]any{"environmentId": exampleEnvironmentID, "projectId": exampleProjectID, "volumes": []any{exampleVolumeKey}, "stopContainers": false},
		NextSteps: []string{"The backup runs in the background: read it with `project_backup.get` until status is succeeded or failed (error says why), or follow its activityId with `activity.get`."},
	},
	ActionDelete: {
		Usage: "Deletes one backup of the project and forgets its snapshots in the local repository and on S3, so it can no longer be restored. " +
			"The S3 copy of a backup another Arcane instance wrote (recorded by `backup.project_discover`) is left on S3, and when the S3 repository is gone only the reference is dropped. " +
			"When a snapshot cannot be forgotten the call fails and the backup stays, with destination narrowed to the copy that is left." +
			notFoundNote + " Refused with " + busyNote + "." + remoteEnvNote + needsBackupNote,
		Aliases:        []string{"remove project backup"},
		RelatedActions: []string{ActionList, ActionGet},
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "The backup and its snapshots are forgotten locally and on S3, so the project can no longer be restored to this point in time.",
		},
		Params:      map[string]toolutil.ParamNote{"projectId": {Description: projectIDNote, Example: exampleProjectID}, "backupId": {Description: backupIDNote, Example: exampleBackupID}},
		Example:     map[string]any{"environmentId": exampleEnvironmentID, "projectId": exampleProjectID, "backupId": exampleBackupID},
		NoNextSteps: "The answer is only a confirmation message: the backup and its snapshots are gone.",
	},
	ActionRestore: {
		Usage: "Puts the project's files and the data of the selected volumes back to the backup's point in time, over the live project, and answers 202 at once with an activity whose messages report each step. " +
			"files defaults to whether the backup holds them, volumes to every Docker volume whose data the backup holds ([] none), and a call that selects neither is refused with 400. " +
			"The restore is exact: files and volume data the backup does not hold are deleted. " +
			"A bind mount the backup holds (since Arcane v3.4.0) is restored only when volumes names its host path, and that directory of the host is then overwritten in place. The project must still have a container that mounts it, running or stopped (400 otherwise, as after project.lifecycle down: deploy it first). " +
			"A running project is stopped first, then Arcane takes a local safety backup of the files and volumes it replaces (trigger safety in `project_backup.list`, kept until deleted) and rolls back to it when the restore fails. " +
			"redeploy defaults to whether the project was running: false leaves a running project stopped, true also deploys a stopped one. A volume of the project not created yet is created. " +
			"Refused with 400 for a volume the backup does not hold or the project no longer has and for files the backup does not hold, with 409 for an archived project, and with " + busyNote + ". " +
			"The call still answers 202 when a GitOps sync manages the files, the project runs Arcane itself, its folder holds other mounts, a container of it is paused, " +
			"a running container outside the project mounts one of the volumes (or a path that overlaps a selected bind mount, as Arcane's own container does for one inside its projects directory) or the project started after the call: the restore's activity then fails before anything is changed." +
			succeededNote + notFoundNote + remoteEnvNote + " Needs projects:restore. " +
			"Restoring the files also needs projects:update, and creating a missing volume needs volumes:create (403 otherwise).",
		Aliases:        []string{"roll back project", "restore project files and volumes"},
		RelatedActions: []string{ActionList, ActionRestoreAsNew, "activity.get", "project.get"},
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "The project's files and the data of the selected volumes are replaced by the backup's, and files and data the backup does not hold are deleted. A host path in volumes is a bind mount: that directory of the host is overwritten in place. A running project is stopped for the restore. A local safety backup is taken first and a failed restore rolls back to it.",
		},
		Params: map[string]toolutil.ParamNote{
			"projectId": {Description: projectIDNote, Example: exampleProjectID},
			"backupId":  {Description: backupIDNote + " Its status must be succeeded.", Example: exampleBackupID},
			"volumes":   {Description: volumeKeysNote + bindKeysNote + " Each must be a volume whose data the backup holds and the project still has. Left out, every Docker volume the backup holds is restored, and no bind mount. An empty list restores only the files.", Example: []any{exampleVolumeKey}},
		},
		Example:   map[string]any{"environmentId": exampleEnvironmentID, "projectId": exampleProjectID, "backupId": exampleBackupID, "volumes": []any{exampleVolumeKey}},
		NextSteps: []string{"Follow the activity with `activity.get` until it ends, then check the project with `project.get`. To undo the restore, restore the safety backup it took (trigger safety, the newest in `project_backup.list`)."},
	},
	ActionRestoreAsNew: {
		// Not destructive: it creates a project and volumes and refuses
		// every existing one (bundle/service.go RestoreAsNew,
		// checkComposeNameFree, checkVolumeTargets, and the project folder
		// check of project/service.go importArchive). The generator marks
		// it destructive for the word restore alone.
		Destructive: new(false),
		// Arcane's description says "Requires projects:read", but the route
		// is registered with projects:create (backend/internal/project/
		// module.go:417 at v3.2.1, as api/permissions.yaml has it), and
		// projects:read on the backed up project is what the handler checks
		// beyond it (handler.go:609).
		Description: "Create a project from the backup's files and the data of the selected volumes, restored into new volumes. The backed up project is left as it is. " +
			"Requires projects:create, and projects:read on the backed up project, and volumes:create when volumes are restored. Start deploys the project and requires projects:deploy.",
		Usage: "Creates a new project named name from the backup's files and restores the data of the selected volumes into new Docker volumes of the new project, leaving the backed up project as it is. " +
			"It runs to the end before answering and returns the new project (id, name, path, status, activityId). " +
			"volumes defaults to every volume whose data the backup holds except external ones (a key the backup does not hold is refused with 400), and restoring any volume needs volumes:create (403 otherwise). " +
			"External volumes it does not restore, and bind mounts into the original project's folder, would be shared with the original project: refused with 400 unless shareExternalVolumes is true. " +
			"Since Arcane v3.4.0 that holds for every other host directory the backup lists as a bind mount too: its data is never restored here (its path in volumes is refused with 400), so the new project would use the original's directory. " +
			"Nothing existing is replaced: a name whose Compose project already has containers (running or not), an existing project folder and volumes that already exist are refused with 409, and a failure after the project was created removes the new project and its volumes. " +
			"start deploys it afterwards (projects:deploy), and a failed deploy answers with an error but leaves the restored project in place." +
			succeededNote + notFoundNote + " Refused with " + busyNote + "." + remoteEnvNote + " Needs projects:create, and projects:read on the backed up project.",
		Aliases:        []string{"clone project from backup", "restore project backup to new project"},
		RelatedActions: []string{ActionList, ActionRestore, "project.get", "project.deploy"},
		Params: map[string]toolutil.ParamNote{
			"projectId": {Description: "ID of the backed up project, from `project.list`.", Example: exampleProjectID},
			"backupId":  {Description: backupIDNote + " Its status must be succeeded.", Example: exampleBackupID},
			"name":      {Description: "Name of the new project. Its Compose project name and folder come from it, and neither may exist yet (409).", Example: exampleNewProject},
			"volumes":   {Description: volumeKeysNote + " Each must be a volume whose data the backup holds, restored into a new volume. A bind mount cannot be named. Left out, every such volume except external ones. An empty list restores only the files.", Example: []any{exampleVolumeKey}},
		},
		Example:   map[string]any{"environmentId": exampleEnvironmentID, "projectId": exampleProjectID, "backupId": exampleBackupID, "name": exampleNewProject},
		NextSteps: []string{"Read the new project with `project.get`, and deploy it with `project.deploy` unless start was true."},
	},
	ActionPoliciesGet: {
		Usage: "The project's own scheduled backup policies, each with id, schedule, enabled, retentionCount, localEnabled, s3Enabled, s3DestinationId and s3DestinationName, stopContainers, " +
			"volumes (left out when the policy takes every volume) and lastRun, the newest backup it took. s3Available says whether any S3 destination exists. " +
			"The project is not looked up: an unknown projectId gives an empty list. Global policies that cover every or selected projects are `backup.project_config_get`'s." +
			remoteEnvNote + needsReadNote,
		RelatedActions: []string{ActionPoliciesUpdate, "backup.project_config_get"},
		Params:         map[string]toolutil.ParamNote{"projectId": {Description: projectIDNote, Example: exampleProjectID}},
		Example:        map[string]any{"environmentId": exampleEnvironmentID, "projectId": exampleProjectID},
		NextSteps:      []string{"To change them, call `project_backup.policies_update` with every policy to keep, each with its id, since the list it takes replaces the stored one."},
	},
	ActionPoliciesUpdate: {
		Usage: "Replaces the project's whole list of scheduled backup policies: an entry with an id from `project_backup.policies_get` updates that policy, one without id creates a policy, and policies left out are deleted with their schedules ([] removes all). " +
			"Their backups are not deleted by this call: after each scheduled run a policy keeps its newest retentionCount succeeded and newest retentionCount failed backups and deletes older ones, " +
			"and the scheduled backups of a deleted policy are deleted unmanagedBackupRetentionDays days later (a setting, 0 keeps them). " +
			"Each policy needs schedule (five-field cron), retentionCount, enabled, localEnabled and s3Enabled. An invalid schedule, a retentionCount outside 0 to 3650, no target, s3Enabled without a valid s3DestinationId, " +
			"and a volume key the project does not have or whose data is outside Docker are refused with 400. " +
			"A bind mount is backed up only when volumes names its host path (since Arcane v3.4.0), and a run that finds it no longer mounted skips it and backs up the rest. " +
			"stopContainers defaults to true and then also needs projects:down and projects:deploy (403 otherwise). An id that is no policy of this project, or the same id twice, is refused with 400 (500 on Arcane older than v3.5.0). " +
			"An unknown project gives 404. An enabled project policy makes the global project policies skip this project. Returns the resulting policies." + remoteEnvNote + needsBackupNote,
		RelatedActions: []string{ActionPoliciesGet, ActionOptions, "s3_destination.list", "backup.project_config_update"},
		Params: map[string]toolutil.ParamNote{
			"projectId":                  {Description: projectIDNote, Example: exampleProjectID},
			"policies":                   {Description: "The project's complete list of policies, replacing the stored one: an entry with id updates that policy, one without id creates one, and stored policies left out are deleted (their backups stay). An empty list deletes them all."},
			"policies[].id":              {Description: "ID of the policy to update, from `project_backup.policies_get`. Leave it out to create a new policy. An ID of no policy of this project, or the same ID twice, is refused with 400 (500 on Arcane older than v3.5.0) and changes nothing.", Example: examplePolicyID},
			"policies[].enabled":         {Description: "Whether the schedule runs. A disabled policy is kept with its settings. An enabled one makes the global project backup policies skip this project."},
			"policies[].schedule":        {Description: "When the policy runs: a standard cron expression of exactly five fields, minute first (0 3 * * * runs at 03:00 every day), or a descriptor such as @daily. Six-field expressions with seconds are refused.", Example: exampleSchedule},
			"policies[].retentionCount":  {Description: "How many backups of this policy to keep, 0 to 3650. After each scheduled run, succeeded and failed backups beyond the newest retentionCount of each are deleted, but never one of the newest retentionCount that have an S3 copy. While s3Enabled is false, the S3 copies stay (Arcane older than v3.5.0 deletes them too). 0 keeps them all.", Example: 7},
			"policies[].localEnabled":    {Description: "Keep each backup in the environment's local repository. At least one of localEnabled and s3Enabled must be true."},
			"policies[].s3Enabled":       {Description: "Also store each backup on S3, in the destination s3DestinationId names. At least one of localEnabled and s3Enabled must be true."},
			"policies[].s3DestinationId": {Description: "ID of the S3 destination, from `s3_destination.list`. Required with s3Enabled true (400 without a valid one) and dropped when s3Enabled is false.", Example: exampleS3DestinationID},
			"policies[].volumes":         {Description: volumeKeysNote + bindKeysNote + " Left out, every volume that exists and keeps its data in Docker at each run, so volumes added later are included, and no bind mount. An empty list backs up only the project files.", Example: []any{exampleVolumeKey}},
		},
		Example: map[string]any{"environmentId": exampleEnvironmentID, "projectId": exampleProjectID, "policies": []any{map[string]any{
			"schedule": exampleSchedule, "retentionCount": 7, "enabled": true, "localEnabled": true, "s3Enabled": true, "s3DestinationId": exampleS3DestinationID, "stopContainers": false,
		}}},
		NoNextSteps: "The answer is the project's resulting policies, with the ids of new ones, which run on their schedules.",
	},
	ActionOptions: {
		Usage: "The project's volumes, each with key (the compose key `project_backup.create` takes), name (the Docker volume), kind (named, external or driverOpts), included " +
			"(true for a volume that exists and keeps its data in Docker, which a backup includes by default), missing (not created yet), inUse (a running container outside the project mounts it) " +
			"and backupStore (the volume holding Arcane's backups, never backed up), and running, whether the project has running or restarting containers. " +
			"Since Arcane v3.4.0 it also lists the host directories the project bind mounts (kind bind, key and name the absolute host path, included false since only naming the path backs one up): " +
			"those the compose file declares writable and a container of the project mounts, running or stopped, so none before the first deploy. " +
			"Their inUse is never true, so it does not show that a container outside the project uses the directory, which makes a restore of it fail. " +
			"Arcane's own container counts as one: a directory inside the projects directory it mounts is backed up but cannot be restored in place. " +
			"Left out, together with any directory inside them or holding them, are the project folder (backed up with the files), the host directory of Arcane's own backups and system paths such as /etc, /run and /var/lib/docker. " +
			"So are read-only ones, sockets and a directory inside another listed one (backed up with it). Naming one of these in volumes is refused with 400. " +
			"`project.export_options` is the same answer without the bind mounts." + remoteEnvNote + needsBackupNote,
		RelatedActions: []string{ActionCreate, ActionPoliciesUpdate, "project.export_options"},
		Params:         map[string]toolutil.ParamNote{"projectId": {Description: projectIDNote, Example: exampleProjectID}},
		Example:        map[string]any{"environmentId": exampleEnvironmentID, "projectId": exampleProjectID},
		NextSteps:      []string{"Pass the keys of the volumes to back up as volumes to `project_backup.create`, and set stopContainers false there if the project must keep running."},
	},
}

// Specs returns the project_backup domain's catalog actions.
func Specs() []toolutil.ActionSpec {
	return overlay.MustApply(generatedSpecs())
}
