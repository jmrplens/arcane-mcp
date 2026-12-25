// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package volumebackup

import "github.com/jmrplens/arcane-mcp/v3/internal/toolutil"

// actionS3DestinationList lists the destinations a volume backup can go to. A
// domain package imports no other one, so the ID is written here.
const actionS3DestinationList = "s3_destination.list"

// Example values the examples share, in the shapes Arcane v3.2.1 issues
// (backend/internal/volume/children/backup/service.go and
// backend/internal/upload/service.go) and none of a real instance: a volume
// backup ID is the volume name, time.Now().UnixNano() and the first 8
// characters of a uuid.New(), joined by dashes (prepareBackup, service.go:366).
// Policy and S3 destination IDs are version 4 UUIDs (database.BaseModel), an
// upload ID 16 lowercase hex characters (uploadIDPattern), and a schedule the
// five-field cron that schedule.Normalize accepts (backup.ValidatePolicyUpdate,
// backend/internal/backup/service.go:1088).
const (
	exampleVolumeName      = "app-data"
	exampleBackupID        = "app-data-1762675200123456789-5c1e9a7b"
	examplePolicyID        = "b3e1f0a2-6c4d-4e8f-9a7b-2d5c8e1f4a90"
	exampleS3DestinationID = "7d2f9c4e-1b3a-4f6d-8e5c-0a9b7c6d5e4f"
	exampleUploadID        = "3f9a1c7e5b2d8046"
	exampleSchedule        = "0 3 * * *"
	exampleFilePath        = "config/app.yml"
)

// Notes shared by several actions, read in Arcane v3.2.1:
// common.ErrVolumeBackupNoSnapshot is a bad request (internal/common/errors.go:113)
// that browser/handler.go and restore/service.go answer with 400, and
// backup.Containers.StopContainers refuses a volume that a container labeled
// com.getarcaneapp.arcane or com.getarcaneapp.arcane.agent, and since v3.5.0
// com.getarcaneapp.arcane.server, mounts (internal/backup/service.go:2082-2094
// and IsArcaneContainer of kit.getarcane.app/updater/labels at v3.5.0).
const (
	restoreVolumeNote = "Name of the volume the backup was taken of (its volumeName in `volume_backup.list`). Any other name is refused with 400 backup does not belong to volume."
	safetyBackupStep  = "Before restoring, Arcane took a safety backup of the volume (trigger safety, the newest entry in `volume_backup.list`): restore it with `volume_backup.restore` to undo this. It is deleted unmanagedBackupRetentionDays days later (a setting, 0 keeps it)."
	noSnapshotNote    = " A failed backup, which has no snapshot, is refused with 400 volume backup has no Rustic snapshot."
	busyVolumeNote    = "409 a backup is already running for this volume"
	arcaneWriterNote  = "Refused when a running Arcane server or agent container (label com.getarcaneapp.arcane or com.getarcaneapp.arcane.agent, and since Arcane v3.5.0 com.getarcaneapp.arcane.server) mounts the volume."
	remoteEnvNote     = " On a remote environment the call runs on that environment's agent, which keeps its own backups."
)

// overlay refines the generated declarations of the volume_backup domain: discovery
// hints, narrative, and handlers for actions with behavior of their own.
var overlay = toolutil.Overlay{
	ActionCreate: {
		Usage:          "Starts a backup of one volume (volumeName from volume.list) and answers 202 at once with the new entry (id, status running, activityId). Poll volume_backup.list until its status is succeeded or failed. With no body it backs up locally. policyId (from volume_backup.policy_get, enabled or not) uses that policy's local/S3 targets, S3 destination, stopContainers and retention (older backups of the policy beyond retentionCount are deleted after the backup succeeds), and destination local, s3 or local_s3 overrides the targets. Without policyId, s3 and local_s3 need s3DestinationId from s3_destination.list. With policyId the policy's S3 destination is used and s3DestinationId is ignored. A policyId of another volume answers 404 volume backup policy not found. Fails with " + busyVolumeNote + " while another backup, restore, S3 upload or delete of the volume runs. Since Arcane v3.4.2 a volume that does not exist answers 404 volume <name> not found before anything is queued (older releases queue a backup that ends failed)." + remoteEnvNote + " Needs volumes:backup. Not backup.create, which backs up Arcane itself.",
		Aliases:        []string{"backup volume", "snapshot volume data"},
		RelatedActions: []string{"volume.list", ActionList, ActionPolicyGet, actionS3DestinationList, "backup.volume_run"},
		Params: map[string]toolutil.ParamNote{
			"volumeName":      {Description: "Name of the volume to back up, from `volume.list`.", Example: exampleVolumeName},
			"destination":     {Description: "Where to store this backup: local (the default without policyId), s3, or local_s3 for both (the S3 copy is replicated from the local snapshot). With policyId it overrides the policy's targets. Any other value is refused with 400.", Example: "local_s3"},
			"policyId":        {Description: "ID of one of this volume's policies, from `volume_backup.policy_get`, enabled or disabled. The backup then uses its targets, S3 destination, stopContainers and retentionCount, and counts toward its retention. A policy of another volume is not found (404).", Example: examplePolicyID},
			"s3DestinationId": {Description: "ID of the S3 destination, from `s3_destination.list`. Required for destination s3 or local_s3 without policyId (400 without it). Ignored with policyId, which brings its own destination, and for a local backup.", Example: exampleS3DestinationID},
		},
		Example:   map[string]any{"volumeName": exampleVolumeName, "destination": "local_s3", "s3DestinationId": exampleS3DestinationID},
		NextSteps: []string{"The backup runs in the background: poll `volume_backup.list` until its status is succeeded or failed (the error field says why), or follow its activityId with `activity.get`."},
	},
	ActionList: {
		Usage:          "Paged backups of one volume (volumeName required, limit defaults to 20, newest first) with id, status (running, succeeded, failed), trigger (manual, scheduled, safety, or discovered for a local backup imported by volume_backup.discover), destination, format, size, snapshot IDs, policyId and type. The id is the backupId the other volume_backup actions take. Backups made by the centralized backup.volume_* policies have a policyId starting system-volume: and type volume like the rest, and a backup a global project policy made has type project. The type query is accepted but Arcane v3.3.1 ignores it, so filter on policyId instead. Restores leave trigger=safety backups here. warnings says when no host path is mounted at /backups in the Arcane container. For backups of every volume at once use backup.history.",
		RelatedActions: []string{ActionCreate, ActionBrowseFiles, ActionRestore, ActionDelete, "backup.history"},
		Params: map[string]toolutil.ParamNote{
			"volumeName":   {Description: "Name of the volume whose backups to list, from `volume.list`. Backups imported by `volume_backup.discover` are listed under the volume they were taken of.", Example: exampleVolumeName},
			"type":         {Description: "Accepted but ignored by Arcane v3.3.1: every backup of the volume comes back whatever the value. Each backup's own type is volume, or project for one a global project backup policy made. Backups of the centralized volume policies are told apart by a policyId starting with system-volume:."},
			"search":       {Description: "Text matched against each backup's id, status, trigger, destination, local and remote snapshot IDs and error message."},
			"sort":         {Description: "Field to sort by: createdAt, id, size, status, trigger, destination or remoteSnapshotId (any other value sorts by createdAt). Without sort the newest backup comes first.", Example: "size"},
			"order":        {Description: "Sort direction asc (the default) or desc, applied only together with sort. Without sort the list is newest first."},
			"start":        {Description: "Number of backups to skip before the page, for paging with limit. Default 0."},
			"limit":        {Description: "Page size, default 20 (also for 0 and for negative values other than -1), at most 100. -1 returns every backup of the volume."},
			"includeTotal": {Description: "true counts every matching backup so totalItems and totalPages are exact. Without it they are -1 and hasNextPage says whether more backups follow."},
		},
		Example:   map[string]any{"volumeName": exampleVolumeName, "limit": 10},
		NextSteps: []string{"Pass a succeeded backup's id as backupId to `volume_backup.browse_files` to see its files before `volume_backup.restore`."},
	},
	ActionDelete: {
		Usage:          "Permanently deletes one volume backup (backupId from volume_backup.list): its local snapshot or archive, its S3 copy if it has one, and the record. Needs volumes:backup, fails with 404 for an unknown backupId and with " + busyVolumeNote + " (it does not wait) while a backup, restore, S3 upload or delete of the same volume is running. If the S3 copy cannot be removed the record stays with only that copy.",
		Aliases:        []string{"remove volume backup"},
		RelatedActions: []string{ActionList, ActionDownload},
		Params: map[string]toolutil.ParamNote{
			"backupId": {Description: "ID of the backup to delete, from `volume_backup.list`.", Example: exampleBackupID},
		},
		Example:     map[string]any{"backupId": exampleBackupID},
		NoNextSteps: "The answer is only a confirmation message with an activity ID: the backup is gone and nothing carries over.",
	},
	ActionRestore: {
		Usage:          "Restores a volume backup into its volume (volumeName must be the backup's volume, backupId from volume_backup.list), as action says, and runs to completion before answering. Either way Arcane stops the running containers using the volume, takes a safety backup, restores and starts them again, and if writing fails it puts the safety backup back. " + arcaneWriterNote + " A backup still running is refused with 409, and a container still writing to the volume after the stop also gives 409." + noSnapshotNote + " restore overwrites the whole volume (files not in the backup are removed), creating a missing volume first (no safety backup then). restorefiles puts back only paths (from volume_backup.browse_files or volume_backup.files), a directory path restored as a whole: selectAll with search restores every path containing the search text, selectAll alone everything, and paths cannot be combined with selectAll. Other files stay as they are. Needs volumes:backup.",
		Aliases:        []string{"restore volume files", "restore volume backup"},
		RelatedActions: []string{ActionList, ActionBrowseFiles, ActionFiles, ActionHasPath, "volume.workspace_get"},
		ConfirmNote: &toolutil.ConfirmNote{
			Text:   "The running containers using the volume are stopped while it is written and started again afterwards. action restore replaces the whole volume and removes the files the backup lacks, restorefiles replaces the chosen paths (a folder whole). A safety backup is taken first unless the volume has to be created.",
			Values: []string{"selectAll"},
		},
		Params: map[string]toolutil.ParamNote{
			"volumeName": {Description: restoreVolumeNote + " With action restore the volume is created first when it no longer exists.", Example: exampleVolumeName},
			"backupId":   {Description: "ID of the backup to restore, from `volume_backup.list`: a succeeded one, or a failed one that still has a snapshot.", Example: exampleBackupID},
			"action":     {Description: "restore overwrites the whole volume, restorefiles only the paths or selection given. Both need confirm=true.", Example: "restorefiles"},
			"paths":      {Description: "With action restorefiles, paths to restore, relative to the volume root, as `volume_backup.browse_files` or `volume_backup.files` return them. Each must exist in the backup, a trailing / requires a folder, and a folder is restored whole (files in it that the backup lacks are removed). Not allowed together with selectAll.", Example: []any{exampleFilePath, "uploads/"}},
			"selectAll":  {Description: "With action restorefiles, restore by selection instead of a list: alone it restores the whole backup, with search only the paths containing that text. Not allowed together with paths. restorefiles with neither paths nor selectAll is refused with 400."},
			"search":     {Description: "With action restorefiles and selectAll, restores only the files and folders whose full path contains this text, case-insensitively. Ignored without selectAll.", Example: "config"},
		},
		Example:   map[string]any{"volumeName": exampleVolumeName, "backupId": exampleBackupID, "action": "restorefiles", "paths": []any{exampleFilePath}},
		NextSteps: []string{safetyBackupStep + " With action restore no safety backup is taken when the volume had to be created."},
	},
	ActionFiles: {
		Usage:          "Flat list of every file path in the backup (backupId from volume_backup.list), relative to the volume root, read from its local snapshot, else its S3 copy." + noSnapshotNote + " For one directory level at a time with paging and search use volume_backup.browse_files.",
		RelatedActions: []string{ActionList, ActionBrowseFiles, ActionRestore},
		Params: map[string]toolutil.ParamNote{
			"backupId": {Description: "ID of the backup whose file paths to list, from `volume_backup.list`.", Example: exampleBackupID},
		},
		Example:   map[string]any{"backupId": exampleBackupID},
		NextSteps: []string{"To put back some of these paths, pass them as paths to `volume_backup.restore` with action restorefiles."},
	},
	ActionBrowseFiles: {
		Usage:          "One directory level of the backup (backupId from volume_backup.list, path relative to the root, default the root) as entries with path, name and isDirectory, paged with start and limit (default 20). search matches full paths case-insensitively across the whole backup, ignoring path." + noSnapshotNote + " The paths returned are what volume_backup.restore with action restorefiles takes.",
		RelatedActions: []string{ActionList, ActionFiles, ActionRestore},
		Params: map[string]toolutil.ParamNote{
			"backupId": {Description: "ID of the backup to browse, from `volume_backup.list`.", Example: exampleBackupID},
			"path":     {Description: "Folder to list, relative to the backup root (config or config/nginx). Empty lists the root. A path with .. or a negative start is refused with 400, and path is ignored when search is set.", Example: "config"},
			"search":   {Description: "Text matched case-insensitively against full paths anywhere in the backup, not only under path. Matching folders and files both come back."},
			"limit":    {Description: "Page size, default 20. 0 or -1 returns every entry."},
		},
		Example:   map[string]any{"backupId": exampleBackupID, "path": "config"},
		NextSteps: []string{"Open a folder entry by calling `volume_backup.browse_files` again with its path, and pass the paths to restore to `volume_backup.restore` with action restorefiles."},
	},
	ActionHasPath: {
		Usage:          "Answers exists true or false for one relative file path (e.g. sub/b.txt) in the backup, e.g. before volume_backup.restore with action restorefiles, with backupId from volume_backup.list." + noSnapshotNote,
		RelatedActions: []string{ActionFiles, ActionRestore},
		Params: map[string]toolutil.ParamNote{
			"backupId": {Description: "ID of the backup to look in, from `volume_backup.list`.", Example: exampleBackupID},
			"path":     {Description: "Path to look for, relative to the volume root as `volume_backup.files` lists it (a leading / is dropped). Required although the schema does not say so: an empty path answers 400 path is required.", Example: exampleFilePath},
		},
		Example:     map[string]any{"backupId": exampleBackupID, "path": exampleFilePath},
		NoNextSteps: "The answer is only exists true or false, a check the caller makes before a restore it has already planned.",
	},
	ActionDownload: {
		Usage:          "Returns the backup (backupId from volume_backup.list) as a .tar.gz archive blob, packed from its local snapshot. Only backups with a local copy can be downloaded: an S3-only backup and a failed one (no snapshot) are refused with 400 only local volume backups can be downloaded. An archive larger than ARCANE_MCP_MAX_DOWNLOAD_BYTES (default 4 MiB) is not returned at all: the result only holds truncated true and a note.",
		RelatedActions: []string{ActionList, ActionFiles, ActionUpload},
		Params: map[string]toolutil.ParamNote{
			"backupId": {Description: "ID of the backup to download, from `volume_backup.list`. It needs a local copy (destination local or local_s3): an S3-only backup is refused.", Example: exampleBackupID},
		},
		Example:     map[string]any{"backupId": exampleBackupID},
		NoNextSteps: "The answer is the archive itself, or a note that it is too large to return: nothing in it calls for another action.",
	},
	ActionUpload: {
		Usage:          "Replaces the contents of a volume with a .tar.gz archive uploaded first with upload.session_create (kind volume-backup, target this volume) and upload.chunk_put. Pass its uploadId. Running containers using the volume are stopped first and restarted afterwards, and a safety backup is taken before the contents are replaced. " + arcaneWriterNote + " A session made for another target volume is refused with 403, and an incomplete one is refused. An upload that is not a .tar.gz archive is refused with 400 invalid archive before any container is stopped (500 on Arcane older than v3.5.0), and uses the session up: upload the file again in a new one. composeVolume {project, key, driver, labels, external} creates the volume first instead (no stop and no safety backup then, and the new volume is removed again if the restore fails), labeled as that Compose project's volume key, which needs volumes:create and fails with 409 if the volume exists. Needs volumes:upload.",
		Aliases:        []string{"import volume archive"},
		RelatedActions: []string{"upload.session_create", "upload.chunk_put", ActionDownload, ActionRestore},
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "Every file of the volume is replaced by the archive's (files not in it are removed), and the running containers using it are stopped and started again, after a safety backup. With composeVolume a new volume is created instead.",
		},
		Params: map[string]toolutil.ParamNote{
			"volumeName":             {Description: "Name of the volume whose contents the uploaded archive replaces, from `volume.list`, or of the volume composeVolume creates.", Example: exampleVolumeName},
			"composeVolume":          {Description: "Creates the volume before the restore, as Compose would for the project's volume key: project (Compose project name) and key (the key in the compose file's volumes section) are required, driver defaults to local, labels as in the compose file. Needs volumes:create, and fails with 409 when the volume already exists. Left out, the volume must exist."},
			"composeVolume.external": {Description: "true creates the volume with only the given driver and labels, without Compose's project labels, as Compose expects of a volume declared external."},
			"uploadId":               {Description: "ID of a complete upload session of kind volume-backup: the id `upload.session_create` returns, after every chunk was sent with `upload.chunk_put`. This call uses the session up.", Example: exampleUploadID},
		},
		Example:   map[string]any{"volumeName": exampleVolumeName, "uploadId": exampleUploadID},
		NextSteps: []string{safetyBackupStep + " A volume created with composeVolume has no safety backup."},
	},
	ActionUploadToS3: {
		Usage:          "Copies an existing succeeded local backup (backupId from volume_backup.list) to an S3 destination (s3DestinationId from s3_destination.list). The returned backup has destination local_s3 and a remoteSnapshotId. A failed or S3-only backup is refused with 400 only successful local volume backups can be uploaded, a backup already on S3 with 409, and a busy volume with " + busyVolumeNote + ". To back up straight to S3 use volume_backup.create with destination s3.",
		RelatedActions: []string{ActionList, actionS3DestinationList, ActionCreate},
		Params: map[string]toolutil.ParamNote{
			"backupId":        {Description: "ID of the backup to copy, from `volume_backup.list`: a succeeded backup with a local copy and no S3 copy yet.", Example: exampleBackupID},
			"s3DestinationId": {Description: "ID of the S3 destination to copy the backup to, from `s3_destination.list`. Empty is refused with 400.", Example: exampleS3DestinationID},
		},
		Example:     map[string]any{"backupId": exampleBackupID, "s3DestinationId": exampleS3DestinationID},
		NoNextSteps: "The answer is the updated backup, which already shows destination local_s3 and its remoteSnapshotId.",
	},
	ActionDiscover: {
		Usage:          "Imports volume backups that have no record yet so volume_backup.list shows them and volume_backup.restore can use them. destination s3 (the default, with s3DestinationId from s3_destination.list) reads the volume backup repository of every Arcane instance on that destination with the recovery key set by backup.recovery_key_set, refused with 400 when no key is set, and records them as destination s3. destination local (since Arcane v3.2.0) reads this environment's local repository, needs no key, and records them with trigger discovered. Returns count of new records and, for s3, per-instance errors. Arcane system backups and project backups are skipped: use backup.discover and backup.project_discover for those.",
		RelatedActions: []string{actionS3DestinationList, "backup.recovery_key_set", ActionList, ActionRestore, "backup.discover", "backup.project_discover"},
		Params: map[string]toolutil.ParamNote{
			"destination":     {Description: "Repository to scan: s3 (the default) or local, this environment's own backup storage.", Example: "s3"},
			"s3DestinationId": {Description: "ID of the S3 destination to scan, from `s3_destination.list`. Required with destination s3 (400 without it), unused with local. The volume backup repository of every Arcane instance on it is read with the recovery key set by `backup.recovery_key_set`.", Example: exampleS3DestinationID},
		},
		Example: map[string]any{"s3DestinationId": exampleS3DestinationID},
		NextSteps: []string{
			"The imported backups appear in `volume_backup.list` under the volume they were taken of, ready for `volume_backup.restore`.",
			"An instance named in errors could not be read, for example because its backups were made with another recovery key than the one set with `backup.recovery_key_set`.",
		},
	},
	ActionPolicyGet: {
		Usage:          "Scheduled backup policies of one volume (volumeName from volume.list), each with id, enabled, schedule, retentionCount, stopContainers, targets, S3 destination and its last run, plus s3Available (whether any S3 destination exists). The ids are what volume_backup.policy_update keeps and volume_backup.create takes as policyId. On a remote environment the policies are the agent's own. Centralized policies covering many volumes are in backup.volume_config_get.",
		RelatedActions: []string{ActionPolicyUpdate, ActionCreate, "backup.volume_config_get"},
		Params: map[string]toolutil.ParamNote{
			"volumeName": {Description: "Name of the volume whose backup policies to read, from `volume.list`.", Example: exampleVolumeName},
		},
		Example:   map[string]any{"volumeName": exampleVolumeName},
		NextSteps: []string{"To change them, call `volume_backup.policy_update` with every policy to keep, each with its id, since the list it takes replaces the stored one."},
	},
	ActionPolicyUpdate: {
		Usage:          "Replaces the volume's whole list of policies: entries with an id from volume_backup.policy_get update that policy, entries without one are created, and omitted policies are deleted with their schedules ([] removes all). Their backups stay: a deleted policy's scheduled backups are removed later, unmanagedBackupRetentionDays days on (a setting, 0 keeps them). Each needs enabled, schedule (five-field cron, e.g. 0 3 * * *), retentionCount, localEnabled and s3Enabled (with s3DestinationId). stopContainers is optional. An id that is no policy of this volume, or the same id twice, is refused with 400. On a remote environment Arcane first copies its S3 destinations to the agent (502 when that fails and a policy uses S3). An enabled per-volume policy makes the centralized backup.volume_* backups skip this volume.",
		RelatedActions: []string{ActionPolicyGet, actionS3DestinationList, "backup.volume_config_update"},
		Params: map[string]toolutil.ParamNote{
			"volumeName":                 {Description: "Name of the volume whose backup policies to replace, from `volume.list`.", Example: exampleVolumeName},
			"policies":                   {Description: "The volume's complete list of policies, replacing the stored one: an entry with id updates that policy, one without id creates a policy, and stored policies left out are deleted (their backups are kept). An empty list deletes them all."},
			"policies[].id":              {Description: "ID of the policy to update, from `volume_backup.policy_get`. Leave it out to create a new policy. An ID of no policy of this volume, or the same ID twice, is refused.", Example: examplePolicyID},
			"policies[].enabled":         {Description: "Whether the schedule runs. A disabled policy is kept and `volume_backup.create` can still use it as policyId. An enabled one makes the centralized volume backups skip this volume."},
			"policies[].schedule":        {Description: "A standard cron expression of exactly five fields, minute first (0 3 * * * runs at 03:00 every day), or a descriptor such as @daily. Six-field expressions with seconds are refused.", Example: exampleSchedule},
			"policies[].retentionCount":  {Description: "How many backups of this policy to keep, 0 to 3650. After each successful backup made with the policy, succeeded and failed backups beyond the newest retentionCount of each are deleted, but never one of the newest retentionCount that have an S3 copy. 0 keeps them all.", Example: 7},
			"policies[].stopContainers":  {Description: "Stop the running containers that use the volume during the backup and start them again afterwards. Default false. Containers Arcane itself runs are never stopped."},
			"policies[].localEnabled":    {Description: "Keep the backup in the environment's local repository. At least one of localEnabled and s3Enabled must be true."},
			"policies[].s3Enabled":       {Description: "Store the backup on the S3 destination given by s3DestinationId. With localEnabled too, the S3 copy is replicated from the local snapshot."},
			"policies[].s3DestinationId": {Description: "ID of the S3 destination, from `s3_destination.list`. Required when s3Enabled is true (an unknown one is refused) and dropped when it is false.", Example: exampleS3DestinationID},
		},
		Example: map[string]any{"volumeName": exampleVolumeName, "policies": []any{map[string]any{
			"enabled": true, "schedule": exampleSchedule, "retentionCount": 7, "localEnabled": true, "s3Enabled": false,
		}}},
		NoNextSteps: "The answer is the volume's saved policy list, which already shows the change, and the call itself registers or removes the schedules.",
	},
}

// Specs returns the volume_backup domain's catalog actions.
func Specs() []toolutil.ActionSpec {
	return overlay.MustApply(generatedSpecs())
}
