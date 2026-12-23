// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package volume

import "github.com/jmrplens/arcane-mcp/v3/internal/toolutil"

// Example values the examples share. Volume names are Docker volume names
// as volume.list returns them, and a relative path is a slash-separated path
// inside the volume as volume.workspace_get lists it (kit.NormalizeRelativePath
// refuses an empty or absolute path and ..).
const (
	exampleVolumeName    = "app-data"
	exampleNewVolumeName = "app-data-v2"
	exampleRelativePath  = "conf/app.ini"
	exampleFolderPath    = "conf"
)

// exampleManifest is a workspace manifest as volume.workspace_update takes
// it on Arcane v3.2.1, a JSON string with fileChanges only (the
// VolumeWorkspaceUpdateManifest type has no fileTreeRevision): it creates the
// folder conf and writes the first file part to conf/app.ini.
const exampleManifest = `{"fileChanges":[{"operation":"create_folder","relativePath":"conf"},{"operation":"create_file","relativePath":"conf/app.ini","uploadIndex":0}]}`

// Texts several actions share.
const (
	// relativePathNote describes the path the two file reads take.
	relativePathNote = "Path of the file inside the volume, relative to its root, as relativePath in the answer of `volume.workspace_get` (for example conf/app.ini). Required in practice: an empty, absolute or .. path is refused with 403, a missing file fails with 404."
	// includeInternalNote describes the flag that adds Arcane's own volumes.
	includeInternalNote = "Also count Arcane's own volumes: its backup volume and every volume labeled com.getarcaneapp.internal.resource=true. Default false."
	// helperNote says when a volume read through the workspace can show up as
	// in use: since v3.4.2 withoutIdleHelpers (volume/helpers.go:308-322)
	// drops this Arcane's idle helpers from the containers that get, usage,
	// list and counts read (volume/service.go:441, :714, :972).
	helperNote = "Browsing or editing files through `volume.workspace_get`, `volume.workspace_file_get`, `volume.workspace_file_download` or `volume.workspace_update` starts a helper container of Arcane that mounts the volume and stays until it has been idle for volumeHelperIdleTimeout minutes (setting, default 10, and 0 keeps it until `volume.delete`, `volume.rename` or `volume.prune` removes it). Since Arcane v3.4.2 an idle helper does not count as a container that uses the volume, but one serving a request does, and so does one started by another Arcane on the same Docker daemon, such as another environment of that host (before v3.4.2 every helper counts until it is removed)."
	// maxFileSizeNote names the setting that bounds a workspace file.
	maxFileSizeNote = "the volumeWorkspaceMaxFileSizeMb setting (default 10 MiB)"
)

// overlay refines the generated declarations of the volume domain: discovery
// hints, narrative, and handlers for actions with behavior of their own.
var overlay = toolutil.Overlay{
	ActionList: {
		Rendering:      toolutil.RenderHint{Columns: []string{"name", "driver", "scope", "inUse", "size", "createdAt"}, Empty: "No volumes match. If search, inUse or label was set, drop it to widen the list. Arcane's own volumes appear only with includeInternal. Otherwise this environment has no volumes, and `volume.create` makes one."},
		Usage:          "Lists Docker volumes with driver, mountpoint, options, labels, inUse and the IDs of the containers that mount them (running or stopped), plus inuse/unused/total counts of every volume the caller may see (Arcane's own only with includeInternal), not narrowed by search, inUse or label. The name of each item is the volumeName other volume actions take. search matches name, driver, mountpoint and scope. inUse=\"true\"/\"false\" and label filter. sort accepts name, driver, mountpoint, scope, created, inUse or size. includeInternal adds Arcane's own volumes (such as its backup volume). Paginated with start and limit (default 20). A role that grants volumes:list only on some volumes or projects lists only those. " + helperNote,
		Aliases:        []string{"docker volume ls", "show volumes"},
		RelatedActions: []string{ActionGet, ActionCounts, ActionSizes, ActionUsage},
		Params: map[string]toolutil.ParamNote{
			"search":          {Description: "Case-insensitive text matched as a substring against each volume's name, driver, mountpoint and scope."},
			"sort":            {Description: "Field to sort by: name (the default, also used for an empty or unknown value), driver, mountpoint, scope, created (or createdAt), inUse (in-use volumes first in asc order) or size. size sorts by Docker's cached disk usage and falls back to name ascending while no cache exists yet.", Example: "size"},
			"inUse":           {Description: "true keeps only volumes some container (running or stopped) mounts, false only unused ones. Any other value, or leaving it out, keeps both.", Example: "false"},
			"label":           {Description: "Keeps only volumes carrying this label: a key alone matches any value, key=value matches that value exactly (for example com.docker.compose.project=shop).", Example: "com.docker.compose.project=shop"},
			"includeInternal": {Description: "Also list Arcane's own volumes: its backup volume and every volume labeled com.getarcaneapp.internal.resource=true. Default false."},
		},
		Example:   map[string]any{"search": "app", "inUse": "false", "sort": "size", "order": "desc"},
		NextSteps: []string{"Pass an item's name as volumeName to `volume.get`, `volume.usage` or `volume.workspace_get`."},
	},
	ActionGet: {
		Rendering:      toolutil.RenderHint{KeyFields: []string{"name", "driver", "mountpoint", "scope", "inUse", "createdAt"}},
		Usage:          "Inspect data of one volume by volumeName (from volume.list): driver, options, labels, mountpoint (the device path for a bind volume with type none), scope, createdAt, inUse and the containers, running or stopped, that mount it: containers has their IDs and, since Arcane v3.4.1, containerNames the names of those the caller may read. size and usageData (size, refCount) are filled only when Docker's disk-usage data is cached. Fails with 404 when the volume does not exist. " + helperNote,
		Aliases:        []string{"docker volume inspect"},
		RelatedActions: []string{ActionList, ActionUsage, ActionWorkspaceGet, "volume_backup.list"},
		Params: map[string]toolutil.ParamNote{
			"volumeName": {Description: "Name of the volume, the name field of an item of `volume.list`. An unknown name fails with 404.", Example: exampleVolumeName},
		},
		Example:   map[string]any{"volumeName": exampleVolumeName},
		NextSteps: []string{"To see the files inside the volume, call `volume.workspace_get` with the same volumeName, and `volume_backup.list` for its backups."},
	},
	ActionCreate: {
		Usage:          "Creates a named Docker volume. name is required although the schema marks it optional: Arcane refuses a blank name with 400. driver defaults to Docker's local driver, options are passed to the driver (e.g. NFS options, the driverOpts of Docker's API) and labels are attached. Returns the created volume with the activityId of the operation. Mount it with container.create or a Compose project, or fill it with volume.workspace_update.",
		Aliases:        []string{"docker volume create", "new volume"},
		RelatedActions: []string{ActionGet, ActionWorkspaceUpdate, "container.create"},
		Params: map[string]toolutil.ParamNote{
			"name":    {Description: "Name of the new volume, the volumeName every other volume action takes.", Example: exampleVolumeName},
			"driver":  {Description: "Volume driver name. Left out or empty, Docker uses its default local driver. Any other driver must be a volume plugin installed on the Docker host (NFS and CIFS mounts use the local driver with options).", Example: "local"},
			"options": {Description: "Options passed to the driver (Docker's driverOpts), option name to value. For the local driver, type, o and device mount a filesystem (type nfs, o addr=..., device :/export). A volume with type none or an o option holding bind cannot be browsed or edited with `volume.workspace_get` and `volume.workspace_update`.", Example: map[string]any{"type": "nfs", "o": "addr=nfs.example.com,rw,nfsvers=4", "device": ":/exports/app-data"}},
			"labels":  {Description: "Labels to attach to the volume, label key to value. A volume labeled com.getarcaneapp.internal.resource=true counts as Arcane's own: it is hidden from `volume.list` unless includeInternal is set, and cannot be deleted or renamed.", Example: map[string]any{"com.example.team": "web"}},
		},
		Example:   map[string]any{"name": exampleVolumeName, "labels": map[string]any{"com.example.team": "web"}},
		NextSteps: []string{"Mount the volume by its name in `container.create` or a Compose project, or put files in it with `volume.workspace_update`."},
	},
	ActionDelete: {
		Usage:          "Deletes one volume by volumeName (from volume.list) with all its data, and removes its backup policies (its existing backups are kept). Irreversible, so consider volume_backup.create first. Arcane first stops its own browse helper for the volume, but Docker refuses while any other container, even a stopped one, still uses it: check volume.usage and remove those containers first. force is passed to Docker's volume remove (like docker volume rm -f). Arcane's own volumes, its backup volume and every volume labeled com.getarcaneapp.internal.resource=true, are refused with 400.",
		Aliases:        []string{"docker volume rm", "remove volume"},
		RelatedActions: []string{ActionUsage, "volume_backup.create", "container.delete", ActionPrune},
		ConfirmNote:    &toolutil.ConfirmNote{Text: "The volume and every file in it are removed for good, and so are its backup policies."},
		Params: map[string]toolutil.ParamNote{
			"volumeName": {Description: "Name of the volume to delete, the name field of an item of `volume.list`. Arcane's own volumes are refused with 400.", Example: exampleVolumeName},
			"force":      {Description: "Sent to Docker's volume remove as its force flag, like docker volume rm -f. Default false."},
		},
		Example:     map[string]any{"volumeName": exampleVolumeName},
		NoNextSteps: "The answer is only a confirmation message: the volume and its backup policies are gone and nothing carries over.",
	},
	ActionPrune: {
		Usage:          "Deletes the unused anonymous volumes of the environment with all their data. Named volumes and volumes labeled com.getarcaneapp.internal.resource=true are kept, and any volume a container (running or stopped) references counts as used. Arcane first removes its idle browse helpers, so a volume only they mount is pruned too. The result lists volumesDeleted, spaceReclaimed in bytes and the activityId. Backup policies of the deleted volumes are removed too. To also remove unused named volumes use system.prune_all with volumes mode \"all\", or volume.delete one by one.",
		Aliases:        []string{"docker volume prune", "clean up volumes"},
		RelatedActions: []string{ActionCounts, ActionDelete, "system.prune_all"},
		ConfirmNote:    &toolutil.ConfirmNote{Text: "Every unused anonymous volume of the environment is removed with its data, not only the ones this conversation created."},
		Example:        map[string]any{},
		NoNextSteps:    "The answer lists the deleted volumes and the bytes reclaimed. Those volumes are gone and nothing in the answer feeds another call.",
	},
	ActionRename: {
		Usage:          "Renames volumeName (from volume.list) to name: Arcane creates a new volume with the same driver, options and labels, copies the data with a helper container and then removes the source, moving its backup history and policies to the new name. The source volume is removed only after the copy succeeded, and a failed copy is rolled back. The volume must be unused (volume.usage lists no containers other than Arcane's browse helper, which is stopped first: remove the others with container.delete) and name must not exist yet: either fails with 409. It also fails with 507 when the disk lacks space for the copy, with 404 for an unknown volume, and with 400 for an empty or unchanged name and for Arcane's own volumes. Compose files and containers that reference the old name are not updated.",
		Aliases:        []string{"change volume name"},
		RelatedActions: []string{ActionUsage, "container.delete", ActionGet},
		Params: map[string]toolutil.ParamNote{
			"volumeName": {Description: "Name of the volume to rename, the name field of an item of `volume.list`. It must be unused and not one of Arcane's own volumes.", Example: exampleVolumeName},
			"name":       {Description: "New name of the volume, trimmed of spaces. It must differ from volumeName (400), must not exist yet (409) and must not be Arcane's backup volume name (400).", Example: exampleNewVolumeName},
		},
		Example:   map[string]any{"volumeName": exampleVolumeName, "name": exampleNewVolumeName},
		NextSteps: []string{"Containers that mounted the old name must be recreated with the new one, for example with `container.create`: nothing that referenced the old name is updated."},
	},
	ActionSizes: {
		Usage:          "Returns name, size in bytes and refCount from Docker's disk-usage API, for every volume Docker reports usage data for. It is slow on hosts with many or large volumes, so prefer volume.get for one volume. Arcane caches the answer for a short time and drops the cache when it creates, deletes, renames or prunes a volume, so a file written since may not be counted yet.",
		Aliases:        []string{"docker system df -v", "volume disk usage"},
		RelatedActions: []string{ActionList, ActionPrune},
		Example:        map[string]any{},
		NoNextSteps:    "The answer is a size report for every volume, nothing in it is an input another call needs.",
	},
	ActionUsage: {
		Usage:          "Tells whether volumeName (from volume.list) is in use and returns the IDs of the containers, running or stopped, that mount it. Pass them to container.get. Check it before volume.delete or volume.rename, which need the volume unused. An unknown name fails. " + helperNote,
		Aliases:        []string{"which containers use volume"},
		RelatedActions: []string{"container.get", ActionDelete, ActionRename},
		Params: map[string]toolutil.ParamNote{
			"volumeName": {Description: "Name of the volume, the name field of an item of `volume.list`. An unknown name fails.", Example: exampleVolumeName},
		},
		Example:   map[string]any{"volumeName": exampleVolumeName},
		NextSteps: []string{"Before `volume.delete` or `volume.rename`, remove each listed container with `container.delete`, after checking it with `container.get`."},
	},
	ActionExport: {
		Usage:          "Packs the volume's contents as a tar.gz named <volumeName>.tar.gz (read through a temporary read-only helper container, so the volume and its containers are not stopped) into a complete upload session of kind volume-backup on this environment and returns that session: its id is the uploadId that volume_backup.upload takes on this environment, which can restore it into any volume here. The archive cannot leave the environment this way: since Arcane v3.4.0 the file of a volume-backup session cannot be read back (upload.chunk_get answers 403). To take a volume to another environment, make a backup with volume_backup.create, read its .tar.gz with volume_backup.download (within ARCANE_MCP_MAX_DOWNLOAD_BYTES), send it there with upload.session_create (kind volume-backup) and upload.chunk_put, and restore it with volume_backup.upload, or use project.transfer or project.export with volumes for a project's own volumes. No backup record is made by this export. An unknown volume fails with 404, and an archive larger than the free space Arcane keeps for uploads is refused. Needs volumes:backup.",
		Aliases:        []string{"export volume", "volume archive", "tar volume"},
		RelatedActions: []string{"volume_backup.upload", "upload.session_delete", "volume_backup.create", "volume_backup.download", "project.export", ActionGet},
		Params: map[string]toolutil.ParamNote{
			"volumeName": {Description: "Name of the volume to pack, from `volume.list`.", Example: exampleVolumeName},
		},
		Example:   map[string]any{"volumeName": exampleVolumeName},
		NextSteps: []string{"Restore the archive into a volume with `volume_backup.upload` and the returned id as uploadId on this environment, or drop it with `upload.session_delete`."},
	},
	ActionCounts: {
		Usage:          "Returns only the inuse, unused and total volume counts (Arcane's own volumes excluded unless includeInternal is true). A volume counts as in use while any container, running or stopped, mounts it. volume.list returns the same counts with the items.",
		RelatedActions: []string{ActionList, ActionPrune},
		Params: map[string]toolutil.ParamNote{
			"includeInternal": {Description: includeInternalNote},
		},
		Example:     map[string]any{"includeInternal": true},
		NoNextSteps: "The answer is three counts and nothing more, none of them is an input for another call.",
	},
	ActionWorkspaceGet: {
		Usage:          "Lists one folder of volumeName (from volume.list), not the whole tree: the root, or the folder named by path. Each entry has name, relativePath, isDirectory, isSymlink, linkTarget, mode, size (0 for a folder), modTime, editable and readOnlyReason (too_large, symlink or special. Binary files show up as editable here and are only detected by volume.workspace_file_get). fileTreeTruncated=true means the folder has more entries than the volumeWorkspaceMaxEntries setting (default 10000) lets it list. fileTreeRevision is always empty on Arcane v3.3.1: volume.workspace_update takes none. Fails with 404 for an unknown volume and with 400 for a volume backed by a bind mount (type none or an o option holding bind). " + helperNote,
		Aliases:        []string{"volume files", "browse volume", "ls volume"},
		RelatedActions: []string{ActionWorkspaceFileGet, ActionWorkspaceFileDownload, ActionWorkspaceUpdate},
		Params: map[string]toolutil.ParamNote{
			"volumeName": {Description: "Name of the volume to browse, the name field of an item of `volume.list`.", Example: exampleVolumeName},
			"path":       {Description: "Folder to list, relative to the volume root: the relativePath of a directory entry of an earlier answer. Left out or empty, the root is listed. An absolute or .. path is refused with 403 and a missing folder fails with 404.", Example: exampleFolderPath},
		},
		Example:   map[string]any{"volumeName": exampleVolumeName, "path": exampleFolderPath},
		NextSteps: []string{"List a directory entry's contents by calling `volume.workspace_get` again with its relativePath as path, and read a file with `volume.workspace_file_get`.", "To change files, send the changes to `volume.workspace_update`."},
	},
	ActionWorkspaceFileGet: {
		Usage:          "Reads one file of a volume. relativePath comes from volume.workspace_get (e.g. \"conf/app.ini\"). The answer has name, relativePath, size, mimeType, editable and readOnlyReason, and content only for an editable text file. For a binary file, a file larger than " + maxFileSizeNote + ", a symlink or a special file content is empty and readOnlyReason says why. Fetch binary or too large files with volume.workspace_file_download. A directory path fails with 400.",
		Aliases:        []string{"cat volume file", "read file in volume"},
		RelatedActions: []string{ActionWorkspaceGet, ActionWorkspaceFileDownload, ActionWorkspaceUpdate},
		Params: map[string]toolutil.ParamNote{
			"volumeName":   {Description: "Name of the volume holding the file, the name field of an item of `volume.list`.", Example: exampleVolumeName},
			"relativePath": {Description: relativePathNote, Example: exampleRelativePath},
		},
		Example:   map[string]any{"volumeName": exampleVolumeName, "relativePath": exampleRelativePath},
		NextSteps: []string{"When content is empty because readOnlyReason is binary or too_large, fetch the bytes with `volume.workspace_file_download`.", "To change an editable file, send its new content as an update_file change to `volume.workspace_update`, with the content returned here as its baseline so that a concurrent edit is not overwritten."},
	},
	ActionWorkspaceFileDownload: {
		Usage:          "Downloads the raw bytes of one file of a volume, including binary files and files too large for volume.workspace_file_get. relativePath comes from volume.workspace_get. Text arrives in content, binary data as an embedded base64 resource. The result is capped at ARCANE_MCP_MAX_DOWNLOAD_BYTES, 4 MiB by default (truncated is true for text over it, and a larger binary file is not returned). Prefer volume.workspace_file_get to read a small text file.",
		Aliases:        []string{"download file from volume", "copy file out of volume"},
		RelatedActions: []string{ActionWorkspaceGet, ActionWorkspaceFileGet},
		Params: map[string]toolutil.ParamNote{
			"volumeName":   {Description: "Name of the volume holding the file, the name field of an item of `volume.list`.", Example: exampleVolumeName},
			"relativePath": {Description: relativePathNote, Example: exampleRelativePath},
		},
		Example:     map[string]any{"volumeName": exampleVolumeName, "relativePath": exampleRelativePath},
		NoNextSteps: "The answer is the file's content itself, nothing in it calls for another action.",
	},
	ActionWorkspaceUpdate: {
		Usage:          `Applies up to 500 file changes inside a volume, in order, and answers a message with the activityId of the change. manifest is a JSON string {"fileChanges": [{"operation": "create_file"|"update_file", "relativePath": "dir/a.txt", "uploadIndex": 0, "baselineIndex"?: 1} | {"operation": "create_folder"|"delete", "relativePath", "recursive"?} | {"operation": "rename", "relativePath", "newName"} | {"operation": "move", "relativePath", "newParentPath"} | {"operation": "restore_file", "relativePath", "backupId": <from volume_backup.list>}]}. uploadIndex points into files, delete of a non-empty folder needs recursive true, and an update_file with baselineIndex (the content it was drafted against) fails with 409 instead of overwriting a concurrent edit. Arcane v3.3.1 has no file tree revision: without baselineIndex an update_file overwrites whatever the file holds. Arcane saves every path a change touches first and puts them back when a change fails, so the batch applies whole or not at all. Files are written as the user the containers mounting the volume run as (a numeric user), else as the owner of the volume root. A volume backed by a bind mount (type none or an o option holding bind) is refused with 400.`,
		Aliases:        []string{"upload file to volume", "edit volume files", "copy file into volume"},
		RelatedActions: []string{ActionWorkspaceGet, ActionWorkspaceFileGet, "volume_backup.list", "volume_backup.restore"},
		ConfirmNote:    &toolutil.ConfirmNote{Text: "update_file, delete and restore_file overwrite or remove files of the volume, which containers mounting it see at once."},
		Params: map[string]toolutil.ParamNote{
			"volumeName":       {Description: "Name of the volume to change, the name field of an item of `volume.list`.", Example: exampleVolumeName},
			"manifest":         {Description: "The changes as one JSON string, not an object: fileChanges, 1 to 500 changes applied in order, each with operation and relativePath (shapes in Usage). Paths are relative to the volume root, an absolute or .. path is refused. create_file and update_file need uploadIndex, rename needs newName (a plain file name), move takes newParentPath (empty moves to the root), restore_file needs backupId of a backup of this same volume (403 otherwise). An update_file may add baselineIndex, the file part holding the content it was drafted against.", Example: exampleManifest},
			"files":            {Description: "File parts the manifest refers to by uploadIndex and baselineIndex, counted from 0 in the order given. Every part must be used exactly once, else 400, and each may hold at most " + maxFileSizeNote + ", else 413. Leave it out when no change writes content."},
			"files[].filename": {Description: "Name sent with the part, not used by Arcane, which matches parts to changes by position only. Defaults to files."},
		},
		Example:   map[string]any{"volumeName": exampleVolumeName, "manifest": exampleManifest, "files": []any{map[string]any{"filename": "app.ini", "content": "[server]\nhttp_port = 3000\n"}}},
		NextSteps: []string{"Check the result with `volume.workspace_get` or `volume.workspace_file_get`: the answer is only a message.", "`activity.get` with the returned activityId has the record of the change."},
	},
}

// Specs returns the volume domain's catalog actions.
func Specs() []toolutil.ActionSpec {
	return overlay.MustApply(generatedSpecs())
}
