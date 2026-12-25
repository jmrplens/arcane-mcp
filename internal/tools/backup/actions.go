// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package backup

import "github.com/jmrplens/arcane-mcp/v3/internal/toolutil"

// Example values the examples share, with the shapes Arcane v3.2.1 issues
// (backend/internal/system/children/backup/service.go and
// backend/internal/backup/service.go): a system backup run ID is system-
// followed by a version 4 UUID (prepareBackup, service.go:452), policy and
// S3 destination IDs are version 4 UUIDs (database.BaseModel, uuid.New),
// and a recovery key is 30 random bytes in unpadded base32, 8
// dash-separated groups of 6 characters (GenerateRecoveryKey,
// formatRecoveryKey, backup/service.go:959-980). None is a real instance's
// value.
const (
	exampleBackupID         = "system-3f1c9a52-8d47-4b0e-9a6f-2c71e5d84b19"
	exampleS3DestinationID  = "b6e2d0f4-1a3c-4e8b-9d27-5f80c4a1e963"
	examplePolicyID         = "7d4e91a2-c35b-4f60-8e1d-a29b06f3c847"
	exampleVolumePolicyID   = "e0a5c3f8-62d1-4b9e-a74c-1f38d92b5e06"
	exampleRecoveryKey      = "QW3RTY-7ABCDE-KLM2N4-PQRS56-UVWXY7-ZA2B3C-D4E5F6-G7H2J3"
	exampleSystemSchedule   = "0 3 * * *"
	exampleVolumeSchedule   = "0 2 * * *"
	exampleRemoteEnvID      = "259558cc-cab6-4c04-9844-cec1354aa172"
	exampleProjectID        = "6a1d9e43-2b7c-4f85-a0e3-9c5b8d17f246"
	exampleVolumeName       = "postgres-data"
	exampleProjectFilePath  = "my-app/compose.yaml"
	exampleRetentionCount   = 7
	exampleProjectDirectory = "my-app"
)

// Actions of other domains that several actions here relate to.
const (
	actionS3DestinationList = "s3_destination.list"
	actionProjectBackupList = "project_backup.list"
)

// Paths of the policy fields that the system, the project and the volume
// backup configurations share.
const (
	paramPolicyID             = "policies[].id"
	paramPolicyEnabled        = "policies[].enabled"
	paramPolicySchedule       = "policies[].schedule"
	paramPolicyRetention      = "policies[].retentionCount"
	paramPolicyLocal          = "policies[].localEnabled"
	paramPolicyS3             = "policies[].s3Enabled"
	paramPolicyS3Destination  = "policies[].s3DestinationId"
	paramPolicyStopContainers = "policies[].stopContainers"
	paramPolicySelectionMode  = "policies[].selectionMode"
)

// Parameter notes several actions share. Arcane resolves a recovery key in
// Service.recoveryKey: a non-blank value must match RecoveryKeyFormat, a
// blank one falls back to the stored key and is refused when none is stored.
const (
	requiredRecoveryKeyNote = "Recovery key the backup was made with: 8 groups of 6 characters (A to Z and 2 to 7) joined by dashes, as `backup.recovery_key_generate` returns. The field is required, but an empty string uses the key stored with `backup.recovery_key_set` (refused when none is stored)." + remoteKeyNote
	// remoteKeyNote: a manager sends each agent a key derived from its own
	// (EnvironmentRecoveryKey, backup/service.go:967, sent at
	// system/children/backup/service.go:676), and the agent stores it as
	// its recovery key before backing up (StartBackup, service.go:1940-1944).
	// A per-backup route of a remote environment is proxied to that agent
	// (middleware/environment.go:101-185), whose recoveryKey falls back to
	// that stored key (service.go:404-419).
	remoteKeyNote = " For a backup of a remote environment send an empty string: its agent encrypted it with a key derived from this manager's recovery key, which the agent keeps as its own stored key."
	// envBackupNote: the per-backup routes live under /agents/{id}, so a
	// remote environment's ID reaches that agent's own system backups. The
	// server writes environmentId's own description, so this is usage text.
	envBackupNote           = " environmentId names the environment that holds the backup: 0 for one from backup.list, a remote environment's ID for one its agent took when a manager run included it (backup.environment_history lists them with resourceType system)."
	systemCronNote          = "When the policy runs: a standard cron expression of exactly five fields, minute first (0 3 * * * runs at 03:00 every day), or a descriptor such as @daily. Six-field expressions with seconds are refused."
	volumeCronNote          = "When the policy runs: a standard cron expression of exactly five fields, minute first (0 2 * * * runs at 02:00 every day), or a descriptor such as @daily. Six-field expressions with seconds are refused."
	envSelectionModeNote    = "How environmentIds selects the environments whose Arcane data is backed up: all (the default when empty: this manager, environment 0, and every enabled remote environment, environmentIds ignored), allowlist (only the listed ones) or blocklist (every one but the listed ones). Any other value is refused."
	envIDsNote              = "Environment IDs for allowlist or blocklist, from `backup.options`: 0 is this manager's own database, any other ID a remote environment whose agent backs up its own Arcane data under the same run id. Blank and repeated IDs are dropped, and an ID that names no enabled environment selects nothing."
	localEnabledNote        = "Whether each run keeps a snapshot in Arcane's local backup storage. At least one of localEnabled and s3Enabled must be true."
	s3EnabledNote           = "Whether each run stores a snapshot on the S3 destination in s3DestinationId (copied from the local one when localEnabled is also true). If that S3 storage goes missing, a scheduled run turns this off, or disables the policy when it backs up to S3 only."
	policyS3DestinationNote = "ID of the S3 destination, from `s3_destination.list`. Required when s3Enabled is true, must name a configured destination, and is dropped when s3Enabled is false."
	stopContainersNote      = "Stops the running containers that use a volume while that volume is backed up, and starts them again afterwards. Containers Arcane itself manages are left running."
	selectionModeNote       = "How volumeNames selects among the volumes `backup.volume_options` lists: all (every volume, volumeNames ignored), allowlist (only the named volumes) or blocklist (every volume but the named ones). Any other value is refused."
	ignoreAnonymousNote     = "Skips anonymous volumes (labeled com.docker.volume.anonymous, or named with 64 lowercase hex characters) whatever selectionMode selects."
)

// overlay refines the generated declarations of the backup domain: discovery
// hints, narrative, and handlers for actions with behavior of their own.
var overlay = toolutil.Overlay{
	ActionCreate: {
		// StartBackup, runManualBackup and backUpRemoteEnvironments
		// (system/children/backup/service.go:1901-2029, :2311-2406, :637-701):
		// the agents are asked after this manager's own backup succeeded and
		// are not waited for, a selection without environment 0 saves no run
		// (prepareRemoteOnlyBackup, :2054-2096), and the route needs
		// system-backups:create, not a global administrator (module.go:134).
		// How the activity ends: remoteBackupSummary.outcome (:709-734 at
		// v3.5.0).
		Usage:          "Backs up Arcane itself (its data directory with the SQLite database or, since Arcane v3.3.0, a dump of its PostgreSQL database, encrypted with the recovery key), then asks each selected remote environment's agent to back up its own Arcane data under the same run id, with a key derived from the recovery key for that environment (the agent stores it as its own). Since Arcane v3.2.1 selectionMode and environmentIds choose the environments (backup.options lists them, 0 is this manager), all of them by default. Since Arcane v3.2.0 it holds no project files (project_backup.create or backup.project_run back up projects) and no Docker volume data (volume_backup.create or backup.volume_run). destination is local (default), s3 or local_s3, the S3 ones with s3DestinationId from s3_destination.list. policyId runs a saved policy's targets and environment selection instead. recoveryKey may be omitted once one is stored (backup.recovery_key_set). Needs system-backups:create. Accepted in the background, it returns the run (id system-..., status running, activityId): when the selection includes environment 0, poll backup.list until status is succeeded or failed. The agents are asked only once this manager's own backup succeeded, and their backups are not waited for: read each in backup.environment_history with that environment's ID. When the selection leaves out environment 0 nothing is backed up on this manager and the run is never listed in backup.list: follow activityId with activity.get. That activity ends failed when an agent could not be asked (since Arcane v3.5.0 also when the selection includes environment 0 and this manager's own run in backup.list is succeeded). A selection that matches no environment backs up nothing and ends success (since Arcane v3.5.0 with the message No environment matched the backup selection). Only one system backup operation or system-managed volume run at a time. Refused unless Arcane uses the SQLite database provider (or since Arcane v3.3.0 PostgreSQL), and when the selection includes environment 0 while this manager's local Docker is disabled. A containerised Arcane must also find its own container on the Docker host it manages, otherwise the accepted run fails (error could not detect Arcane container).",
		Aliases:        []string{"backup arcane", "disaster recovery backup"},
		RelatedActions: []string{ActionList, ActionOptions, ActionRecoveryKeySet, actionS3DestinationList, ActionUploadToS3, "volume_backup.create"},
		Params: map[string]toolutil.ParamNote{
			"destination":     {Description: "Where the backup goes: local (the default when empty), s3, or local_s3 (local, then copied to S3). s3 and local_s3 need s3DestinationId. Any other value is refused, and the field is ignored when policyId is set.", Example: "local_s3"},
			"environmentIds":  {Description: envIDsNote + " Ignored with selectionMode all and with policyId.", Example: []any{"0", exampleRemoteEnvID}},
			"id":              {Description: "Read only by an agent, to which a manager sends the run id it chose (system- and a UUID, as `backup.list` shows). A manager ignores it and names the run itself, so leave it out."},
			"policyId":        {Description: "ID of a system backup policy, from `backup.policies_get`. The backup then uses that policy's local and S3 targets and its environment selection, whether the policy is enabled or not, instead of destination, s3DestinationId, selectionMode and environmentIds.", Example: examplePolicyID},
			"selectionMode":   {Description: envSelectionModeNote + " Ignored with policyId.", Example: "allowlist"},
			"recoveryKey":     {Description: "Recovery key to encrypt the backup with: 8 groups of 6 characters (A to Z and 2 to 7) joined by dashes, as `backup.recovery_key_generate` returns. Omit it to use the key stored with `backup.recovery_key_set`. Required when no key is stored.", Example: exampleRecoveryKey},
			"s3DestinationId": {Description: "ID of the S3 destination, from `s3_destination.list`. Required with destination s3 or local_s3, unused with local.", Example: exampleS3DestinationID},
		},
		Example:   map[string]any{"destination": "local_s3", "s3DestinationId": exampleS3DestinationID},
		NextSteps: []string{"When the selection includes environment 0, poll `backup.list` until this run's status is succeeded or failed (error says why a run failed). A succeeded run's id then works with `backup.upload_to_s3`, `backup.restore` and `backup.delete`.", "Read each remote environment's backup with `backup.environment_history` and that environment's ID, and when environment 0 was left out follow activityId with `activity.get`."},
	},
	ActionOptions: {
		Usage:          "The environments a system backup can cover (Arcane v3.2.1), for selectionMode and environmentIds of backup.create and backup.policies_update: id, name and available. The first is this manager (id 0, available only while its local Docker is enabled), then every enabled remote environment (available true), then the IDs a saved policy still lists that match neither (available false, skipped by runs). Needs system-backups:read.",
		Aliases:        []string{"system backup environments", "which environments can be backed up"},
		RelatedActions: []string{ActionCreate, ActionPoliciesUpdate, ActionPoliciesGet, "environment.list"},
		NextSteps:      []string{"Pass the chosen ids as environmentIds, with selectionMode allowlist or blocklist, to `backup.create` or to a policy of `backup.policies_update`."},
	},
	ActionList: {
		// ListRuns (system/service.go:578-593), discoveredRun
		// (system/children/backup/service.go:1064-1086).
		Usage:          "Paginated system backups of this manager (id system-..., or one imported by backup.discover: remote-<s3DestinationId>-<snapshot> from S3, and from local storage the original id or local-<snapshot>) with status (running, succeeded, failed), trigger (manual, scheduled, safety, and manual for an imported one), destination, localSnapshotId/remoteSnapshotId, s3DestinationName, remoteAvailable, policyId and error. The id feeds backup.restore, backup.upload_to_s3, backup.delete and backup.browse_files. search matches status, trigger, destination or error. Volume and project backups are not here: use backup.history. A remote environment's own system backups are in backup.environment_history.",
		RelatedActions: []string{ActionCreate, ActionHistory, ActionBrowseFiles, ActionRestore, ActionDelete},
		Example:        map[string]any{"search": "failed", "limit": 20},
		NextSteps:      []string{"Pass a succeeded backup's id as backupId to `backup.restore`, `backup.upload_to_s3` or `backup.delete`, or to `backup.browse_files` for one taken before Arcane v3.2.0. A run still in status running is not finished: list again later."},
	},
	ActionHistory: {
		// systemBackupHistoryUnion (system/service.go:123-132) reads this
		// instance's own tables: a remote environment's records stay on its
		// agent (handler.go:145-154).
		Usage:          "One paginated list of every backup record this manager holds: its Arcane system backups, the Docker volume backups of environment 0 and since Arcane v3.2.0 its project backups, each with type and resourceType (system, volume or project, the same value) and resourceName (Arcane, the volume or the project), plus resourceId and resourceMissing for a project. type filters by what was backed up. A volume backup made by backup.volume_run or a system-managed policy has type volume like a per-volume one, and its policyId starts with system-volume: (system-volume:manual: for a custom run). A project backup of a global policy has policyId global-project:<policyId>:<projectId>. search matches id, status, trigger, destination, error, resource name or type. Use it to follow backup.volume_run results. A remote environment's backups are kept by its agent: read them with backup.environment_history.",
		Aliases:        []string{"all backups", "backup log"},
		RelatedActions: []string{ActionList, ActionEnvironmentHistory, ActionVolumeRun, "volume_backup.list"},
		Params: map[string]toolutil.ParamNote{
			"type": {Description: "Filters by what was backed up: system (Arcane system backups), volume (every volume backup, per-volume ones and those of `backup.volume_run` or a system-managed policy alike) or project (project backups). Empty lists all, and a comma-separated list matches any of its values.", Example: "volume"},
		},
		Example:   map[string]any{"type": "volume", "search": exampleVolumeName, "limit": 50},
		NextSteps: []string{"An entry with resourceType system is a system backup: use its id with `backup.restore` or `backup.delete`. An entry with resourceType volume is a backup of the volume named in resourceName: use its id as backupId and resourceName as volumeName with `volume_backup.restore` in environment 0."},
	},
	ActionEnvironmentHistory: {
		// ListEnvironmentHistory (handler.go:145-154): one environment is
		// either this manager (ListHistory) or a remote one, whose request is
		// proxied to the agent and answered by its own ListHistory. A comma
		// list would aggregate, which this server refuses. ListHistory forces
		// resourceType volume without system-backups:list (handler.go:131),
		// and the route needs only volumes:read (module.go:45-60). An agent
		// records a manager-started backup with trigger manager and the
		// manager's run id (service.go:1952, :452).
		Usage:          "The backup records one environment holds (environmentId, defaulting to the configured one), paginated, each with type and resourceType (system, volume or project) and resourceName. For 0 it is this manager's list, the one backup.history gives. For a remote environment it is the agent's own: the system backups it took when a manager run included it (trigger manager, with the manager run's id), its volume backups and its project backups. type and resourceType both filter by what was backed up, search matches id, status, trigger, destination, error, resource name or type. Needs volumes:read in that environment, and on environment 0 a caller without system-backups:list sees only volume backups (resourceType is forced to volume).",
		Aliases:        []string{"environment backups", "remote environment system backups"},
		RelatedActions: []string{ActionHistory, ActionList, ActionCreate, "volume_backup.list"},
		Params: map[string]toolutil.ParamNote{
			"type":         {Description: "Filters by what was backed up: system, volume or project, as resourceType does. Empty lists all, and a comma-separated list matches any of its values.", Example: "project"},
			"resourceType": {Description: "Filters by what was backed up, as type does: system, volume or project, or a comma-separated list of them. On environment 0 a caller without system-backups:list gets volume whatever is sent.", Example: "system"},
		},
		Example:   map[string]any{"resourceType": "system", "limit": 20},
		NextSteps: []string{"An entry with resourceType system is a system backup: pass its id as backupId to `backup.restore` or `backup.delete` with this environmentId (on a remote environment with an empty recoveryKey). An entry with resourceType volume is a backup of the volume named in resourceName: use it with `volume_backup.restore` in this environment."},
	},
	ActionBrowseFiles: {
		// BrowseBackupFiles (service.go:755-776) and snapshots.Browse
		// (children/snapshots/service.go:351-383): a snapshot whose manifest
		// has no projects path answers errArcaneOnlyBackup (:152-154). Since
		// v3.2.0 only safetyBackup(..., true) of RestoreBackupFiles
		// (service.go:799-806) captures projects.
		Usage:          "Lists the project files inside a succeeded system backup (backupId from backup.list) one folder at a time: path is the folder relative to the backup root (empty for the top, where each project is a directory), search switches to a case-insensitive search over all paths, start/limit page. Only a backup that holds project files can be browsed: one taken before Arcane v3.2.0, or the safety backup a restorefiles takes. Any other is refused with 400 this system backup covers Arcane only, restore project files from the project's backups (project_backup.list). The recoveryKey field must be sent, but an empty string falls back to the stored key. Entries carry path, name and isDirectory, and the paths feed backup.restore with action restorefiles. Running and failed backups are refused." + envBackupNote,
		RelatedActions: []string{ActionList, ActionRestore, actionProjectBackupList},
		Params: map[string]toolutil.ParamNote{
			"backupId":    {Description: "ID of a succeeded system backup that holds project files, from `backup.list`. Running and failed backups are refused, and so is a backup taken since Arcane v3.2.0 other than a restorefiles safety backup.", Example: exampleBackupID},
			"recoveryKey": {Description: requiredRecoveryKeyNote, Example: exampleRecoveryKey},
			"search":      {Description: "Case-insensitive text matched against the full path of every file and folder in the backup. When set, the whole tree is searched and path is ignored."},
		},
		Example:   map[string]any{"backupId": exampleBackupID, "recoveryKey": exampleRecoveryKey, "path": exampleProjectDirectory},
		NextSteps: []string{"Pass a folder entry's path back as path to list inside it, or restore entries by their paths with `backup.restore` and action restorefiles."},
	},
	ActionRestore: {
		// RestoreBackup (service.go:1149-1319): a local safety backup, then a
		// detached helper replaces the data directory (restoreStages,
		// children/snapshots/service.go:1148-1202; a backup since v3.2.0 has
		// no projects path, so stagedRestoreStages swaps the data directory
		// preserving the project roots in it, :1204-1250). RestoreBackupFiles
		// (service.go:778-806) and snapshots.RestoreFiles (:526-578): the
		// safety backup goes to the source's repository, a folder is
		// restored with DeleteExtra and a failure rolls back. Both routes
		// need a global administrator (module.go:163-181).
		Usage:          "Restores a succeeded system backup (backupId from backup.list), after a safety backup, as action says. restore rolls the whole Arcane instance back: after a local safety backup, a helper container stops Arcane, replaces its data directory with the backup's (the SQLite database, or since Arcane v3.3.0 the PostgreSQL database restored from the backup's dump in one transaction, and the other files Arcane keeps there, keeping the project folders inside it unless the backup was taken before Arcane v3.2.0, which held them) and restarts it, so Arcane is unreachable for a while and everything else created since the backup (settings, S3 destinations, users...) is gone, and the call returns once the helper has started (Arcane running in Docker with /app/data mounted). restorefiles overwrites selected project files in Arcane's projects directory instead, leaving the database alone, and works only on a backup that holds project files (one taken before Arcane v3.2.0, or an earlier restorefiles' safety backup): any other answers that it covers Arcane only (restore projects with project_backup.restore). Select with paths (from backup.browse_files), or selectAll (not with paths) optionally narrowed by search. The safety backup goes to the repository the backup is read from (S3 for an S3-only backup). A restored directory is mirrored, so files added to it since the backup are deleted. It waits for the restore to finish and rolls back on failure. Both need a global administrator and refuse while another system backup operation runs. recoveryKey must be sent (empty uses the stored key)." + envBackupNote + " A remote environment's backup restores that agent's own Arcane data.",
		Aliases:        []string{"restore files", "restore project files from backup"},
		RelatedActions: []string{ActionList, ActionBrowseFiles, ActionCreate, "project.get"},
		ConfirmNote: &toolutil.ConfirmNote{
			Text:   "action restore stops Arcane and replaces its data directory with the backup's (the project folders in it too only for a backup taken before Arcane v3.2.0), so what Arcane stored since the backup is lost, then restarts it. action restorefiles overwrites the chosen project files and deletes the files a restored folder gained since. A safety backup is taken first.",
			Values: []string{"selectAll"},
		},
		Params: map[string]toolutil.ParamNote{
			"backupId":    {Description: "ID of the succeeded system backup to restore, from `backup.list`.", Example: exampleBackupID},
			"action":      {Description: "What to restore: restore rolls the whole Arcane instance back to the backup, restorefiles only the project files named by paths or selectAll. Both need confirm=true.", Example: "restorefiles"},
			"paths":       {Description: "With action restorefiles, the entries to restore, as path values from `backup.browse_files` (a project folder such as my-app, or a file inside it). Each must exist in the backup, and a trailing slash requires a folder. A folder is restored whole, deleting files added to it since the backup. Not with selectAll.", Example: []any{exampleProjectFilePath}},
			"recoveryKey": {Description: requiredRecoveryKeyNote, Example: exampleRecoveryKey},
			"search":      {Description: "With action restorefiles and selectAll, restores only the files and folders whose path contains this text, case-insensitive. Ignored with paths."},
			"selectAll":   {Description: "With action restorefiles, restores every entry of the backup instead of paths, which must then be empty, or only the entries matching search. Without search it mirrors the whole projects directory, deleting projects added since the backup."},
		},
		Example:   map[string]any{"backupId": exampleBackupID, "action": "restorefiles", "recoveryKey": exampleRecoveryKey, "paths": []any{exampleProjectFilePath}},
		NextSteps: []string{"After action restore, Arcane stops and restarts: wait until it answers again, then check `backup.list`, where the safety backup taken just before is listed with trigger safety."},
	},
	ActionUploadToS3: {
		// UploadBackup (service.go:1088-1147): 400 without a succeeded local
		// snapshot, 409 when already uploaded (common/errors.go:120-121).
		Usage:          "Copies a succeeded system backup that has a local snapshot (backupId from backup.list) to an S3 destination (s3DestinationId from s3_destination.list). recoveryKey must be sent (empty uses the stored key). Waits for the copy and returns the run with remoteSnapshotId, s3DestinationId and destination local_s3. A backup without a local snapshot is refused with 400, one already uploaded with 409, and so is a call while another system backup operation runs." + envBackupNote,
		RelatedActions: []string{ActionList, actionS3DestinationList, ActionDiscover},
		Params: map[string]toolutil.ParamNote{
			"backupId":        {Description: "ID of a succeeded system backup with a local snapshot and no S3 copy yet, from `backup.list`.", Example: exampleBackupID},
			"recoveryKey":     {Description: requiredRecoveryKeyNote, Example: exampleRecoveryKey},
			"s3DestinationId": {Description: "ID of the S3 destination to copy the backup to, from `s3_destination.list`.", Example: exampleS3DestinationID},
		},
		Example:     map[string]any{"backupId": exampleBackupID, "s3DestinationId": exampleS3DestinationID, "recoveryKey": exampleRecoveryKey},
		NoNextSteps: "The answer is the updated backup run, which already shows remoteSnapshotId and destination local_s3.",
	},
	ActionDiscover: {
		// DiscoverBackups and discoveredRun (service.go:1005-1086), Discover
		// (handler.go:244-267): destination defaults to s3, the run lease
		// gives 409 while another system operation runs, and a missing
		// repository counts 0.
		Usage:          "Imports the system backups found in a repository that this manager has no record of, after a reinstall or a database restore for example, and returns how many were added (0 when all are known or the repository does not exist). destination s3 (the default) scans the S3 destination in s3DestinationId (from s3_destination.list) and records remote-<s3DestinationId>-<snapshot> entries, destination local scans this manager's local backup storage and records each under its original run id (local-<snapshot> when the snapshot has none). They appear in backup.list as succeeded with trigger manual. recoveryKey must be the key they were made with (empty uses the stored key). Global admin only, and refused with 409 while another system backup operation runs. Volume backups are discovered with volume_backup.discover, project backups with backup.project_discover.",
		RelatedActions: []string{actionS3DestinationList, ActionList, ActionRestore, "volume_backup.discover", ActionProjectDiscover},
		Params: map[string]toolutil.ParamNote{
			"destination":     {Description: "Repository to scan: s3 (the default when empty) for the S3 destination in s3DestinationId, or local for this manager's local backup storage.", Example: "s3"},
			"s3DestinationId": {Description: "ID of the S3 destination to scan for Arcane system backups, from `s3_destination.list`. The field is required: with destination local send an empty string, which is ignored.", Example: exampleS3DestinationID},
			"recoveryKey":     {Description: "Recovery key the backups in that repository were made with: 8 groups of 6 characters (A to Z and 2 to 7) joined by dashes. The field is required, but an empty string uses the key stored with `backup.recovery_key_set` (refused when none is stored).", Example: exampleRecoveryKey},
		},
		Example:   map[string]any{"destination": "s3", "s3DestinationId": exampleS3DestinationID, "recoveryKey": exampleRecoveryKey},
		NextSteps: []string{"When the count is above 0, the imported backups are in `backup.list` (ids starting remote- for S3), ready for `backup.restore` or `backup.delete`."},
	},
	ActionDelete: {
		// DeleteBackup and deleteRuns (service.go:821-976): an S3 repository
		// that no longer exists only drops the references.
		Usage:          "Permanently deletes a system backup (backupId from backup.list): forgets its local and S3 snapshots and removes its record. recoveryKey is optional (the stored key is used), and a failed backup without snapshots needs no key at all. If a snapshot cannot be forgotten the record stays with the remaining one, and a snapshot whose S3 repository no longer exists is just dropped. Refused while another system backup operation runs." + envBackupNote,
		RelatedActions: []string{ActionList, ActionHistory},
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "The backup's local and S3 snapshots are forgotten and its record removed, so it can no longer be restored.",
		},
		Params: map[string]toolutil.ParamNote{
			"backupId":    {Description: "ID of the system backup to delete, from `backup.list`.", Example: exampleBackupID},
			"recoveryKey": {Description: "Recovery key that opens the backup's snapshots, 8 groups of 6 characters joined by dashes. Omit it to use the key stored with `backup.recovery_key_set`, as for a backup of a remote environment, whose agent keeps its own key. A backup without snapshots, such as a failed one, needs no key.", Example: exampleRecoveryKey},
		},
		Example:     map[string]any{"backupId": exampleBackupID},
		NoNextSteps: "The answer is only a confirmation message: the backup and its snapshots are gone and nothing carries over.",
	},
	ActionRecoveryKeyGenerate: {
		Usage:          "Only returns a fresh random recoveryKey (8 dash-separated groups of 6 characters). Nothing is stored until backup.recovery_key_set. Give the key to the user to keep: system, volume and project backups cannot be opened without it. Global admin only.",
		RelatedActions: []string{ActionRecoveryKeySet, ActionPoliciesGet},
		NextSteps:      []string{"Give the key to the user to keep somewhere safe, then store it with `backup.recovery_key_set` so backups can use it."},
	},
	ActionRecoveryKeySet: {
		// SetRecoveryKey and rekeyRepositories (service.go:1350-1454): the
		// run lease, a running volume or project backup refuses
		// (CountRunningVolumeBackups counts both, system/service.go:651-658;
		// classified ErrConflict, yet the handler answers 400 for anything
		// but ErrValidation, handler.go:235-239), and project backups share
		// the volume repository (:640-649).
		Usage:          "Stores the recovery key (from backup.recovery_key_generate, other formats are refused) that encrypts system, volume and project backups, and is needed before enabling scheduled system backups. Replacing a stored key with a different one re-keys the existing system backup repositories and the volume repository project backups share (local and every S3 destination) to the new key, rolling back if one fails. It is refused with 400 while another system backup operation runs, while a volume or project backup is running (wait for the running volume backups to finish), and when a repository opens with neither the old nor the new key. Global admin only. Returns configured true, and backup.policies_get reports recoveryKeyStored.",
		RelatedActions: []string{ActionRecoveryKeyGenerate, ActionPoliciesGet},
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "Existing system, volume and project backups are re-keyed to this key and open only with it from then on, so the user must keep it.",
		},
		Params: map[string]toolutil.ParamNote{
			"recoveryKey": {Description: "The recovery key to store, as `backup.recovery_key_generate` returns it: 8 groups of 6 characters (A to Z and 2 to 7) joined by dashes, other formats are refused. When backups already exist, Arcane changes their repositories' password to this key (refused while volume or project backups are running), and with no key stored before, they must already open with this one.", Example: exampleRecoveryKey},
		},
		Example:   map[string]any{"recoveryKey": exampleRecoveryKey},
		NextSteps: []string{"With a key stored, scheduled system backup policies can be enabled with `backup.policies_update`, and recoveryKey can be left out of `backup.create`."},
	},
	ActionRecoveryKeyVerify: {
		// VerifyRecoveryKey (system/children/backup/service.go:1622-1702
		// at Arcane v3.3.1): the system run lease (409 while a system
		// backup operation runs, ErrSystemBackupAlreadyRunning :184), the
		// key from recoveryKey (blank: the stored one), 409 while a volume
		// or project backup runs, then each repository opened read-only
		// with ListSnapshots. The handler maps errors with ToAPIError
		// (handler.go:252-259), so a validation error is 400.
		Usage:          "Since Arcane v3.3.0, checks that a recovery key opens every backup repository of this manager, read-only and storing nothing: the local system and volume repositories and, on each S3 destination, its system repository and every volume repository root (this instance first, then those of other instances, with instanceId). Each entry of repositories has kind (system or volumes), destination (local or s3), s3DestinationId and s3DestinationName, status (valid, invalid for a key that does not open it, missing for one that does not exist yet, error with the cause in error) and snapshots, the snapshot count it holds. Use it before `backup.recovery_key_set` replaces a key, or to confirm that a key kept by the user still restores. It is refused with 409 while another system backup operation or a volume or project backup is running, and with 400 for a key in another format. Though it changes nothing, it holds the system backup lease and the local volume repository for its whole run (VerifyRecoveryKey, system/children/backup/service.go), so system and volume backups started meanwhile are held back or refused with 409 until it ends: avoid it while scheduled backups are due. Global admin only.",
		Aliases:        []string{"check recovery key", "test backup recovery key"},
		RelatedActions: []string{ActionRecoveryKeySet, ActionRecoveryKeyGenerate, ActionPoliciesGet, ActionList},
		Params: map[string]toolutil.ParamNote{
			"recoveryKey": {Description: "The recovery key to check: 8 groups of 6 characters (A to Z and 2 to 7) joined by dashes, as `backup.recovery_key_generate` returns it, other formats are refused with 400. The field is required, but an empty string checks the key stored with `backup.recovery_key_set` (refused when none is stored).", Example: exampleRecoveryKey},
		},
		Example: map[string]any{"recoveryKey": exampleRecoveryKey},
		NextSteps: []string{
			"Every repository valid or missing: the key opens all the backups there are, and `backup.recovery_key_set` can store it without a failed re-key. A repository invalid was made with another key: keep that key too, or `backup.recovery_key_set` refuses to re-key it.",
			"A repository with status error could not be read (the cause is in error, such as an S3 destination that does not answer): check it with `s3_destination.test` before trusting the result.",
		},
	},
	ActionStorageStats: {
		// Service.Get (system/children/backup/children/stats/service.go:62-109
		// at Arcane v3.3.1): the figures saved by the last refresh,
		// repositories of a deleted S3 destination or of another instance
		// left out, lastBackup the newest succeeded entry of the history
		// union. The route is an environment aggregate under /agents/{id}
		// (module.go:14-29): a remote environment's agent answers for its
		// own repositories.
		Usage:          "Since Arcane v3.3.0, the saved size and snapshot count of each backup repository of an environment: repositories (kind system or volumes, destination local or s3 with s3DestinationId and s3DestinationName, snapshotCount, storedBytes the space it occupies, rawBytes its unique data uncompressed, logicalBytes every snapshot before deduplication, updatedAt when the figures were read) and lastBackup, the newest succeeded entry of `backup.history`. The figures are those of the last refresh and may be old or absent: `backup.storage_stats_refresh` reads the repositories again. Repositories of a deleted S3 destination or of another Arcane instance are left out. environmentId 0 is this manager, a remote environment's ID its agent's own repositories.",
		Aliases:        []string{"backup storage usage", "backup repository size"},
		RelatedActions: []string{ActionStorageStatsRefresh, ActionHistory, ActionList, actionS3DestinationList},
		Example:        map[string]any{"environmentId": "0"},
		NextSteps:      []string{"When updatedAt is old or a repository is missing from the list, read the repositories again with `backup.storage_stats_refresh`."},
	},
	ActionStorageStatsRefresh: {
		// Service.Refresh (stats/service.go:135-177 at Arcane v3.3.1): the
		// saved figures without a refresh when local Docker is disabled or
		// within refreshCooldown (30 s) of the last one, a repository held
		// by a backup skipped (ErrRepositoryBusy), one missing skipped, any
		// other failure 500 for the whole call (handler.go:27-49).
		Usage:          "Since Arcane v3.3.0, reads every backup repository of the environment again (a helper container per repository, 4 at a time) and saves its size and snapshot count, then returns the figures as `backup.storage_stats` does. Nothing is deleted. The system backup repositories are read only while a recovery key is stored. A repository a running backup holds is skipped and keeps its old figures, a call within 30 seconds of the last refresh, or on a manager whose local Docker is disabled, returns the saved figures without reading anything, and one repository that cannot be read fails the whole call with 500 Failed to refresh backup storage stats and the repository's ID.",
		Aliases:        []string{"recalculate backup storage"},
		RelatedActions: []string{ActionStorageStats, ActionList, "s3_destination.test"},
		Example:        map[string]any{"environmentId": "0"},
		NoNextSteps:    "The answer holds the refreshed figures themselves, as `backup.storage_stats` returns them, and nothing in it is a handle for a further call.",
	},
	ActionPoliciesGet: {
		Usage:          "Scheduled system backup policies (id, enabled, schedule, retentionCount, localEnabled, s3Enabled, s3DestinationId, lastRun, and since Arcane v3.2.1 selectionMode and environmentIds, the environments each run covers), whether a recovery key is stored (recoveryKeyStored) and whether this manager's local Docker is enabled (localDockerEnabled, which a run covering environment 0 needs). Read it before backup.policies_update, which replaces the whole list.",
		RelatedActions: []string{ActionPoliciesUpdate, ActionRecoveryKeySet, ActionList},
		NextSteps:      []string{"To change the policies, send the whole edited list to `backup.policies_update`, keeping each policy's id. While recoveryKeyStored is false, store a key with `backup.recovery_key_set` before enabling any policy."},
	},
	ActionPoliciesUpdate: {
		Usage:          "Replaces the whole list of scheduled system backup policies: keep a policy by sending its id from backup.policies_get, add one by omitting id. Omitted policies are deleted ([] removes them all). Each needs enabled, schedule (five-field cron, e.g. 0 3 * * *), retentionCount (0-3650, the newest succeeded backups kept after each scheduled run, failed runs that left snapshots kept to the same count separately, 0 keeps all), localEnabled and/or s3Enabled, plus s3DestinationId when s3Enabled. Since Arcane v3.2.1 selectionMode and environmentIds (from backup.options) choose the environments a run covers, as in backup.create: a policy that leaves out environment 0 only asks the selected agents to back up and runs even while this manager's local Docker is off. Enabling needs a stored recovery key. An enabled policy becomes job system-backup:<policyId>, runnable now with job.run.",
		RelatedActions: []string{ActionPoliciesGet, ActionOptions, ActionRecoveryKeySet, actionS3DestinationList, "job.run"},
		Params: map[string]toolutil.ParamNote{
			"policies":                  {Description: "The complete new list of system backup policies. An entry with an id updates that policy, one without creates a policy, and stored policies left out are deleted, so an empty list removes them all."},
			paramPolicyID:               {Description: "ID of the stored policy this entry updates, from `backup.policies_get`. Omit it to create a policy. An unknown id, or the same id twice, is refused.", Example: examplePolicyID},
			paramPolicyEnabled:          {Description: "Whether the policy runs on its schedule, as job system-backup: followed by the policy id. Enabling needs a recovery key stored with `backup.recovery_key_set` and Arcane on SQLite or, since Arcane v3.3.0, PostgreSQL."},
			paramPolicySchedule:         {Description: systemCronNote, Example: exampleSystemSchedule},
			paramPolicyRetention:        {Description: "How many of this policy's newest succeeded backups are kept, from 0 to 3650. Older ones are deleted with their snapshots after each scheduled run, and failed runs that left snapshots are kept to the same count separately. S3 copies are removed only while s3Enabled is true. 0 keeps every backup.", Example: exampleRetentionCount},
			paramPolicyLocal:            {Description: localEnabledNote},
			paramPolicyS3:               {Description: s3EnabledNote},
			paramPolicyS3Destination:    {Description: policyS3DestinationNote, Example: exampleS3DestinationID},
			paramPolicyStopContainers:   {Description: "Has no effect here: system backup policies do not store it. It applies to volume backup policies only."},
			paramPolicySelectionMode:    {Description: envSelectionModeNote, Example: "blocklist"},
			"policies[].environmentIds": {Description: envIDsNote + " Stored empty with selectionMode all.", Example: []any{exampleRemoteEnvID}},
		},
		Example: map[string]any{"policies": []any{
			map[string]any{"id": examplePolicyID, "enabled": true, "schedule": exampleSystemSchedule, "retentionCount": exampleRetentionCount, "localEnabled": true, "s3Enabled": false},
			map[string]any{"enabled": true, "schedule": "30 4 * * 0", "retentionCount": 4, "localEnabled": false, "s3Enabled": true, "s3DestinationId": exampleS3DestinationID, "selectionMode": "blocklist", "environmentIds": []any{exampleRemoteEnvID}},
		}},
		NextSteps: []string{"To run an enabled policy now instead of waiting for its schedule, call `job.run` with jobId system-backup: followed by the policy id from the answer."},
	},
	ActionProjectConfigGet: {
		Usage:          "The global project backup policies (Arcane v3.2.0), each backing up every project (selectionMode all) or those projectIds allows or blocks, and since Arcane v3.2.1 every volume of them (volumeSelectionMode all) or those volumes allows or blocks, with schedule, retentionCount, stopContainers, local/S3 targets and the latest backup it took. Since v3.2.1 they cover the projects of every enabled remote environment too: the manager copies them to each agent. A project's own enabled policy (project_backup.policies_get) replaces them for that project. Read it before backup.project_config_update, which replaces the whole list.",
		RelatedActions: []string{ActionProjectConfigUpdate, ActionProjectRun, ActionProjectOptions, "project_backup.policies_get"},
		NextSteps:      []string{"To change the policies, send the whole edited list to `backup.project_config_update`, keeping each policy's id. To run one now, pass its id as policyId to `backup.project_run`."},
	},
	ActionProjectConfigUpdate: {
		Usage:          "Replaces the whole list of global project backup policies: keep one by sending its id from backup.project_config_get, add one by omitting id, a policy left out is removed. Each selects projects with selectionMode all, allowlist or blocklist plus projectIds (from backup.project_options, an empty allowlist backs up nothing), since Arcane v3.2.1 their volumes with volumeSelectionMode and volumes, and needs enabled, schedule (five-field cron), retentionCount and localEnabled and/or s3Enabled (with s3DestinationId). Since v3.2.1 the policies also cover the projects of every enabled remote environment: this call copies the new list to each agent (an unreachable one is only logged), and a project of a remote environment is named environmentId:projectId in projectIds. stopContainers (default true) needs projects:down and projects:deploy. An id that is no stored policy, or the same id twice, is refused. Each project keeps its newest retentionCount backups of each policy, and the backups of a removed policy are deleted once they have been unmanaged for the unmanaged backup retention, not by this call. An enabled policy becomes job project-backup:global-project:<policyId>.",
		RelatedActions: []string{ActionProjectConfigGet, ActionProjectOptions, ActionProjectRun, "project_backup.policies_update"},
		Params: map[string]toolutil.ParamNote{
			"policies":                           {Description: "The complete new list of global project backup policies. An entry with an id updates that policy, one without creates a policy, and stored policies left out are removed, so an empty list removes them all."},
			paramPolicyID:                        {Description: "ID of the stored policy this entry updates, from `backup.project_config_get`. Omit it to create a policy. An unknown id, or the same id twice, is refused.", Example: exampleVolumePolicyID},
			paramPolicySelectionMode:             {Description: "all backs up every project (this manager's and, since Arcane v3.2.1, those of every enabled remote environment), allowlist only the projects of projectIds, blocklist every project but those.", Example: "allowlist"},
			"policies[].projectIds":              {Description: "Projects the allowlist includes or the blocklist excludes, from `backup.project_options`: a bare id is a project of this manager (environment 0), environmentId:projectId one of a remote environment (Arcane v3.2.1). An empty allowlist backs up nothing, and all ignores the list.", Example: []any{exampleProjectID, exampleRemoteEnvID + ":" + exampleProjectID}},
			"policies[].volumeSelectionMode":     {Description: "Since Arcane v3.2.1, which volumes of each selected project are backed up with its files: all (the default when empty, also volumes added later), allowlist (only those in volumes) or blocklist (every one but those). Any other value is refused. A bind mount (kind bind, since Arcane v3.4.0) is backed up only when an allowlist names it.", Example: "blocklist"},
			"policies[].volumes":                 {Description: "Volumes for volumeSelectionMode allowlist or blocklist, each a project's compose volume key as `backup.project_options` lists it under volumes. Stored empty with all. An empty allowlist backs up the project files only."},
			"policies[].volumes[].environmentId": {Description: "Environment of the project, as `backup.project_options` gives it. Empty or 0 means this manager."},
			"policies[].volumes[].projectId":     {Description: "ID of the project the volume belongs to, from `backup.project_options`.", Example: exampleProjectID},
			"policies[].volumes[].key":           {Description: "The volume's key in the project's compose file, as listed under volumes in `backup.project_options`. Of a bind mount (since Arcane v3.4.0) it is the absolute host path.", Example: exampleVolumeName},
			paramPolicyStopContainers:            {Description: "Stops each project's running containers during its snapshot and starts them again, the default when left out. Needs projects:down and projects:deploy, in every remote environment it covers when the policy runs there."},
			paramPolicyEnabled:                   {Description: "Whether the policy runs on its schedule. `backup.project_run` refuses a disabled one."},
			paramPolicySchedule:                  {Description: volumeCronNote, Example: exampleVolumeSchedule},
			paramPolicyRetention:                 {Description: "How many of the policy's backups each project keeps, from 0 to 3650: after a run the older ones beyond it are deleted with their snapshots, and 0 keeps every backup. While s3Enabled is false, the S3 copies stay (Arcane older than v3.5.0 deletes them too).", Example: 7},
			paramPolicyLocal:                     {Description: "Keep each backup on this server. At least one of localEnabled and s3Enabled must be true."},
			paramPolicyS3:                        {Description: "Also store each backup on the S3 destination s3DestinationId names."},
			paramPolicyS3Destination:             {Description: "ID of the S3 destination, from `s3_destination.list`. Required with s3Enabled.", Example: exampleS3DestinationID},
		},
		Example: map[string]any{"policies": []any{map[string]any{
			"selectionMode": "all", "projectIds": []any{}, "schedule": exampleVolumeSchedule, "retentionCount": 7, "enabled": true, "localEnabled": true, "s3Enabled": false,
		}}},
		NoNextSteps: "The answer is the resulting policies, which run on their schedules.",
	},
	ActionProjectOptions: {
		Usage:          "The projects backup.project_config_update can select by projectIds: this manager's (while its local Docker is enabled), and since Arcane v3.2.1 those of every enabled remote environment (each row with environmentId and environmentName, an unreachable agent left out), followed by the projects a policy still lists that no longer exist. Since v3.2.1 each row also lists under volumes the compose volumes a backup can include (missing true for one not created yet) and since v3.4.0 the writable host directories its containers bind mount (kind bind, included false since only an allowlist backs them up), and available is false when they could not be read. Needs system-backups:read granted globally.",
		RelatedActions: []string{ActionProjectConfigUpdate, ActionProjectConfigGet, "project.list"},
		NextSteps:      []string{"Pass the chosen project IDs as projectIds of a policy to `backup.project_config_update`, prefixed with environmentId and a colon for a remote environment, and volume keys as its volumes."},
	},
	ActionProjectRun: {
		Usage:          "Runs one enabled global project backup policy now (policyId from backup.project_config_get), backing up every project it selects as its schedule would, and returns an activity at once (202). Since Arcane v3.2.1 that includes the selected projects of every enabled remote environment, whose agents back them up. Each project then keeps its newest retentionCount backups of the policy, so older ones are deleted. Needs system-backups:create, and with stopContainers projects:down and projects:deploy in each remote environment it covers.",
		RelatedActions: []string{ActionProjectConfigGet, "activity.get", actionProjectBackupList},
		Params: map[string]toolutil.ParamNote{
			"policyId": {Description: "ID of a global project backup policy, from `backup.project_config_get`. A disabled policy is refused (enable it first), and while the policy already runs the call fails.", Example: exampleVolumePolicyID},
		},
		// Arcane's request also takes policy, the snapshot a manager forwards
		// to an agent (read only in agent mode, policies/service.go:738 at
		// v3.2.1): a manager ignores it, so it is no input here.
		InputSchema: projectRunSchema(),
		Example:     map[string]any{"policyId": exampleVolumePolicyID},
		NextSteps:   []string{"Follow the activity with `activity.get`, then read each project's backups with `project_backup.list`."},
	},
	ActionProjectDiscover: {
		// Discover (project/children/backup/handler.go:120-145) and
		// DiscoverBackups/importSnapshots (service.go:1189-1264,
		// :1292-): an S3 scan reads every instance root under the volume
		// root that opens with this instance's key (RepositoryPassword,
		// backup/service.go:1700-1716), skipping the others.
		Usage:          "Records the project backups found on a destination whose rows are missing, as after a system restore (backup.restore), and adds a copy a recorded backup lacks: destination local, or s3 (the default) with s3DestinationId from s3_destination.list. On S3 it also reads the repositories other Arcane instances wrote there when they open with this instance's key, and skips the others. Nothing is deleted. Returns count (the backups recorded or completed) and errors (the sources it could not read). Needs system-backups:update.",
		RelatedActions: []string{actionProjectBackupList, ActionRestore, actionS3DestinationList, ActionDiscover},
		Params: map[string]toolutil.ParamNote{
			"destination":     {Description: "Repository to scan: s3 (the default when empty) for the S3 destination in s3DestinationId, or local for this instance's local backup storage.", Example: "local"},
			"s3DestinationId": {Description: "ID of the S3 destination to scan, from `s3_destination.list`. Required with destination s3 (400 select an S3 destination to discover without it), unused with local.", Example: exampleS3DestinationID},
		},
		Example:   map[string]any{"destination": "local"},
		NextSteps: []string{"Read the recovered backups of a project with `project_backup.list`, or all of them with `backup.history` and type project."},
	},
	ActionVolumeOptions: {
		Usage:          "Volume names a system-managed volume backup policy or backup.volume_run can select: the local Docker volumes minus internal ones, Arcane's own and since Arcane v3.2.1 buildx state volumes (buildx_buildkit_*_state), each with anonymous, plus names saved in policies that no longer exist (available false, skipped by runs).",
		RelatedActions: []string{ActionVolumeConfigUpdate, ActionVolumeRun, "volume.list"},
		NextSteps:      []string{"Use the names in volumeNames of `backup.volume_config_update`, or of custom in `backup.volume_run`."},
	},
	ActionVolumeConfigGet: {
		Usage:          "System-managed volume backup policies, each selecting many volumes at once (unlike the per-volume policies of volume_backup.policy_get): id, enabled, schedule, retentionCount, stopContainers, local/S3 targets, selectionMode, volumeNames, ignoreAnonymous and lastRun. Read it before backup.volume_config_update, which replaces the whole list. An id feeds backup.volume_run policyId.",
		RelatedActions: []string{ActionVolumeConfigUpdate, ActionVolumeRun, "volume_backup.policy_get"},
		NextSteps:      []string{"To change the policies, send the whole edited list to `backup.volume_config_update`, keeping each policy's id. To run one now, pass its id as policyId to `backup.volume_run`."},
	},
	ActionVolumeConfigUpdate: {
		Usage:          "Replaces the whole list of system-managed volume backup policies: keep one by sending its id from backup.volume_config_get, add one by omitting id. Omitted policies are deleted ([] removes them all). Each selects volumes with selectionMode all, allowlist or blocklist plus volumeNames (from backup.volume_options) and ignoreAnonymous, and needs enabled, schedule (five-field cron), retentionCount, localEnabled and/or s3Enabled (with s3DestinationId). stopContainers stops the volumes' containers during the backup. Volumes with an enabled per-volume policy (volume_backup.policy_update) are skipped. An enabled policy becomes job system-backup:volumes:<policyId>.",
		RelatedActions: []string{ActionVolumeConfigGet, ActionVolumeOptions, ActionVolumeRun, "volume_backup.policy_update"},
		Params: map[string]toolutil.ParamNote{
			"policies":                   {Description: "The complete new list of system-managed volume backup policies. An entry with an id updates that policy, one without creates a policy with a new ID, and stored policies left out are deleted, so an empty list removes them all."},
			paramPolicyID:                {Description: "ID of the stored policy this entry updates, from `backup.volume_config_get`. Omit it to create a policy. An unknown id, or the same id twice, is refused.", Example: exampleVolumePolicyID},
			paramPolicyEnabled:           {Description: "Whether the policy runs on its schedule, as job system-backup:volumes: followed by the policy id. A disabled policy can still be run with `backup.volume_run`."},
			paramPolicySchedule:          {Description: volumeCronNote, Example: exampleVolumeSchedule},
			paramPolicyRetention:         {Description: "How many of the newest succeeded backups of each selected volume this policy keeps, from 0 to 3650. Older ones are deleted with their snapshots after each successful backup the policy makes, and failed runs that left snapshots are kept to the same count separately. 0 keeps every backup.", Example: exampleRetentionCount},
			paramPolicyLocal:             {Description: localEnabledNote},
			paramPolicyS3:                {Description: s3EnabledNote},
			paramPolicyS3Destination:     {Description: policyS3DestinationNote, Example: exampleS3DestinationID},
			paramPolicyStopContainers:    {Description: stopContainersNote},
			paramPolicySelectionMode:     {Description: selectionModeNote, Example: "allowlist"},
			"policies[].volumeNames":     {Description: "Volume names for allowlist or blocklist, from `backup.volume_options`. Blank and repeated names are dropped, and the list is stored empty with selectionMode all. A named volume that no longer exists is kept in the list but skipped by runs.", Example: []any{exampleVolumeName}},
			"policies[].ignoreAnonymous": {Description: ignoreAnonymousNote},
		},
		Example: map[string]any{"policies": []any{map[string]any{
			"selectionMode": "allowlist", "volumeNames": []any{exampleVolumeName}, "ignoreAnonymous": true,
			"enabled": true, "schedule": exampleVolumeSchedule, "retentionCount": exampleRetentionCount, "stopContainers": true, "localEnabled": true, "s3Enabled": false,
		}}},
		NextSteps: []string{"To back up a policy's volumes now instead of waiting for its schedule, pass its id from the answer as policyId to `backup.volume_run`."},
	},
	ActionVolumeRun: {
		Usage:          "Backs up many local Docker volumes now, from either policyId (backup.volume_config_get) or custom {destination local|s3|local_s3, s3DestinationId, stopContainers, selectionMode, volumeNames, ignoreAnonymous}, not both. With neither it backs up every non-anonymous volume locally. Runs in the background and returns activityId (follow with activity.get in environment 0). Each volume's backup then appears in backup.history with type volume and a policyId starting system-volume: (system-volume:manual: for a custom run). Volumes with an enabled per-volume policy (volume_backup.policy_update) are skipped. Refused while a system backup or another such run is in progress.",
		RelatedActions: []string{ActionVolumeOptions, ActionVolumeConfigGet, ActionHistory, "activity.get", "volume_backup.create"},
		Params: map[string]toolutil.ParamNote{
			"policyId":               {Description: "ID of a system-managed volume backup policy, from `backup.volume_config_get`. The run uses its selection, targets, stopContainers and retention, whether the policy is enabled or not. Not with custom.", Example: exampleVolumePolicyID},
			"custom":                 {Description: "A one-off selection and target instead of a saved policy, not with policyId. With neither, the run backs up every non-anonymous volume locally."},
			"custom.destination":     {Description: "Where the backups go: local, s3, or local_s3 (local, then copied to S3). s3 and local_s3 need s3DestinationId. Any other value, empty included, is refused.", Example: "local"},
			"custom.s3DestinationId": {Description: "ID of the S3 destination, from `s3_destination.list`. Required with destination s3 or local_s3, unused with local.", Example: exampleS3DestinationID},
			"custom.stopContainers":  {Description: stopContainersNote},
			"custom.selectionMode":   {Description: selectionModeNote, Example: "allowlist"},
			"custom.volumeNames":     {Description: "Volume names for allowlist or blocklist, from `backup.volume_options`. Ignored with selectionMode all. A name that is not a current volume is skipped.", Example: []any{exampleVolumeName}},
			"custom.ignoreAnonymous": {Description: ignoreAnonymousNote},
		},
		Example: map[string]any{"custom": map[string]any{
			"destination": "local", "stopContainers": true, "selectionMode": "allowlist", "volumeNames": []any{exampleVolumeName}, "ignoreAnonymous": true,
		}},
		NextSteps: []string{"Follow the returned activityId with `activity.get` in environment 0 until it finishes. Each volume's backup then appears in `backup.history` with type volume and a policyId starting system-volume: (system-volume:manual: for a custom run)."},
	},
}

// projectRunInput is backup.project_run's input: the policy to run.
type projectRunInput struct {
	PolicyID string `json:"policyId" jsonschema:"ID of the global project backup policy to run"`
}

// projectRunSchema is backup.project_run's closed input schema, without
// the policy snapshot only an agent reads.
func projectRunSchema() map[string]any {
	s := toolutil.SchemaFor[projectRunInput]()
	s["additionalProperties"] = false
	return s
}

// Specs returns the backup domain's catalog actions.
func Specs() []toolutil.ActionSpec {
	return overlay.MustApply(generatedSpecs())
}
