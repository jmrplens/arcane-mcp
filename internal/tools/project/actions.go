// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package project

import (
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/livestream"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// Example values the examples share, in the shapes Arcane v3.2.1 issues
// or accepts: a project ID is a random version 4 UUID (uuid.New in
// backend/internal/database/model.go), an upload session ID 16 hex
// characters (backend/internal/upload), tag names lower case
// (NormalizeProjectTag). None belongs to a real instance.
const (
	exampleProjectID    = "5b3e8f2a-7c41-4d9e-b6a0-2f8c1d7e9a43"
	exampleProjectName  = "media-stack"
	exampleService      = "web"
	exampleTag          = "media"
	exampleRelativePath = "config/settings.yaml"
	exampleJobName      = "db-backup"
	exampleTargetEnvID  = "e3b91c04-6a2f-4d8e-9c57-1f0a8b2d6e93"
	exampleArchiveID    = "6c1e9a4f0b7d2e58"
	exampleRevisionID   = "b47d0c62-1e95-4f3a-8a7b-c5d2e06f9138"
	// exampleComposeHash has the shape of composeHash, the hex SHA-256 of
	// the compose and override files (project/history.go composeHash).
	exampleComposeHash = "9f2c4b7e1d8a3605c94e7b21f0d6a8534c1e9b7f2a60d3858e47c1b09fa2d63e"
	exampleCompose     = "services:\n  web:\n    image: nginx:1.27-alpine\n    ports:\n      - \"8080:80\"\n"
	// exampleProjectJSON and the manifests are the JSON strings the
	// multipart parts project and manifest carry.
	exampleProjectJSON    = `{"name":"media-stack","composeContent":"services:\n  web:\n    image: nginx:1.27-alpine\n","envContent":"TZ=Europe/Madrid\n","tags":["media"]}`
	exampleCreateManifest = `{"fileChanges":[{"operation":"create_file","relativePath":"config/settings.yaml","uploadIndex":0}]}`
	exampleUpdateManifest = `{"fileChanges":[{"operation":"update_file","relativePath":"config/settings.yaml","uploadIndex":0}]}`
	exampleSettingsFile   = "log_level: info\n"
)

// Notes more than one action shares.
const (
	targetEnvironmentNote = "ID of the environment that receives the project, from `environment.list`. It may be the same environment under another name."
	transferNameNote      = "Name of the project on the target environment. A project or Compose stack of that name already there blocks the transfer (a preflight check of severity error)."
	projectIDNote         = "ID of the project, the id field of `project.list` or `project.references`, or of the answer of `project.create`."
	relativePathNote      = "Path of the file inside the project directory, as files[].relativePath in the answer of `project.workspace_get` (with path set to its folder for a file below the top level). Directories and the compose, override and .env files are refused."
	pullPolicyNote        = "Image pull policy for this deploy: missing, always or never (if_not_present means missing). It applies to services whose compose entry sets no pull_policy of its own. Left out or any other value, the defaultDeployPullPolicy setting decides (default missing)."
	forceRecreateNote     = "true recreates every container even when its image and configuration are unchanged, like docker compose up --force-recreate. Default false."
	removeOrphansNote     = "true removes containers of services no longer in the compose file. Default false, but a GitOps-managed project removes them on every deploy."
	recreateVolumesNote   = "true lets compose recreate volumes whose configuration no longer matches the compose file, losing their data. Default false."
	buildNote             = "true rebuilds the image of every service with a build section before deploying. Default false: such a service is then built only when its pull_policy is build, when it names no image and none was built yet, or when a pull it needs fails."
	// image/service.go PullImage and registry/service.go RateLimitBackOff,
	// RateLimitRetryError (Arcane v3.4.1).
	pullRetryNote = "a pull that a registry rate limits is tried up to 5 times when the registry asks to retry after at most 10 seconds (a longer wait, or none given, fails it at once)"
	// image/service.go PruneAfterUpdate and RemoveImage (:396-470), called by
	// deployProject and UpdateProjectServices (project/service.go:1443,
	// :1609, Arcane v3.4.1), the same as the container and updater
	// pruneNote: Docker removes an image by ID without force only when it
	// has at most one tag, and RemoveImage keeps an image with a rollback
	// or rebuild-hold tag. Arcane v3.3.1 has no pruneAfterUpdating.
	pruneAfterUpdateNote = " With the pruneAfterUpdating setting on (off by default, since Arcane v3.4.0), the image each recreated container ran before is removed once its replacement runs on another one, its only tag included, unless another container uses it, it has several tags or a rollback or rebuild-hold tag Arcane set, or the caller lacks images:delete. A removal that fails is only logged."
	uploadFilesNote      = " Each part's filename is ignored, relativePath in the manifest names the file. Every file must be used, and each is at most 10 MiB unless the projectWorkspaceMaxFileSizeMb setting sets another limit."
)

// overlay refines the generated declarations of the project domain:
// discovery hints, narrative, and handlers for actions with behavior of
// their own.
var overlay = toolutil.Overlay{
	ActionLogs: {
		Title:          "Get project logs",
		Description:    "Return the recent log lines of every service of a Docker Compose project, each tagged with its service, optionally listening for new lines for a few seconds",
		Usage:          "Interleaved logs of all the project's containers (projectId from project.list), each line tagged with its service. It needs the projects:logs permission. tail (default 100, or all) and since bound the history, and follow=true keeps listening for seconds (default 5, max 120). For one container's logs or a full log file use container.logs or container.logs_download.",
		Aliases:        []string{"docker compose logs", "stack logs"},
		RelatedActions: []string{ActionRuntime, "container.logs", ActionLifecycle},
		Mutating:       new(false), Idempotent: new(true),
		InputSchema: livestream.LogsSchema("projectId", "Project ID (from project.list)."),
		Handler:     livestream.LogsHandler("projectId", "/agents/{env}/ws/projects/{res}/logs"),
		Params: map[string]toolutil.ParamNote{
			"projectId": {Description: projectIDNote, Example: exampleProjectID},
		},
		Example:     map[string]any{"projectId": exampleProjectID, "tail": "200", "since": "15m"},
		NoNextSteps: "The answer is the log lines themselves, and nothing in them is input to another action.",
	},
	ActionList: {
		Rendering:      toolutil.RenderHint{Columns: []string{"id", "name", "status", "runningCount", "serviceCount", "updatedAt"}, Empty: "No projects match. If search, status, updates, tags, label or name was set, drop it to widen the list. Archived projects appear only with archived=true or archived=all. Otherwise this environment has no projects, and `project.create` makes one."},
		Usage:          "Paginated projects (stacks) with id, status, serviceCount and runningCount. The id is the projectId every other project action needs. search matches name, path, status, directory and tag names. Filter with status (running,stopped,partially running), updates (has_update, up_to_date, error, unknown), tags (comma-separated, any match, names from project.tags), label, or name (exact project names, comma-separated, to resolve a known name to its projectId). Archived projects are hidden unless archived=true (only archived) or archived=all.",
		Aliases:        []string{"docker compose ls", "list stacks"},
		RelatedActions: []string{ActionGet, ActionReferences, ActionCounts, ActionTags},
		Example:        map[string]any{"search": "media", "status": "running"},
		NextSteps:      []string{"Pass an item's id as projectId to the other project actions, such as `project.get`, `project.runtime` or `project.deploy` with action up."},
	},
	ActionGet: {
		Rendering:      toolutil.RenderHint{KeyFields: []string{"id", "name", "status", "statusReason", "runningCount", "serviceCount", "path"}},
		Usage:          "Summary of one project (projectId from project.list): status, live serviceCount/runningCount, tags, path, isArchived, hasBuildDirective, urls (the links of x-arcane.urls, each a url with an optional label since Arcane v3.2.0), GitOps origin and configurationError. It does not include the compose content or per-service state: use project.compose for the files, the parsed service configs and the Compose jobs, project.runtime for each service's container.",
		RelatedActions: []string{ActionList, ActionCompose, ActionRuntime, ActionUpdates},
		Params: map[string]toolutil.ParamNote{
			"projectId": {Description: projectIDNote, Example: exampleProjectID},
		},
		Example:   map[string]any{"projectId": exampleProjectID},
		NextSteps: []string{"A configurationError means Arcane (running as the uid and gid it shows) cannot read the project's .env file at its path: fix that file's ownership or permissions on the host, since `project.update` and `project.workspace_update` refuse the project until then."},
	},
	ActionCreate: {
		Usage:          `Creates a project directory and record in status stopped without deploying it. Deploy with project.deploy (action up) using the returned id. project is a JSON string {"name","composeContent","envContent"?,"directory"?,"tags"?,"tagColors"?} (directory picks one of the enabled projects directories of project.directories by its containerPath, the primary one when left out) (a top-level name: in the compose content overrides name, compose content can come from template.content). manifest is a JSON string {"fileChanges":[{"operation":"create_file"|"create_folder","relativePath":"data/x.txt","uploadIndex":0}]}, with uploadIndex pointing into files, or {"fileChanges":[]} when there are no extra files.`,
		Aliases:        []string{"new stack", "new compose project"},
		RelatedActions: []string{ActionDeploy, ActionGet, "template.content", "gitops.create"},
		Params: map[string]toolutil.ParamNote{
			"project":  {Description: "The project as a JSON string: name (required, unique in the environment, the directory is named after it), composeContent (required: a file Compose cannot parse or resolve is refused, but since Arcane v3.2.0 a compose-spec schema violation is not, and such a project fails to deploy or destroy until `project.update` fixes it), and optional envContent, directory (the containerPath of an enabled entry of `project.directories`, the primary one when left out), tags (up to 50, stored lower case, at most 64 characters each, no commas) and tagColors (tag name to gray, purple, blue, green, yellow, orange, red or pink).", Example: exampleProjectJSON},
			"manifest": {Description: "Extra files of the new project directory as a JSON string: fileChanges, up to 500 changes applied in order, each an operation (create_file or create_folder), a relativePath inside the directory and, for create_file, the uploadIndex of its content in files. Pass {\"fileChanges\":[]} for none.", Example: exampleCreateManifest},
			"files":    {Description: "Contents of the create_file changes of manifest, in the order uploadIndex counts them (the first is 0)." + uploadFilesNote},
		},
		Example:   map[string]any{"project": exampleProjectJSON, "manifest": exampleCreateManifest, "files": []any{map[string]any{"filename": "settings.yaml", "content": exampleSettingsFile}}},
		NextSteps: []string{"The project is stopped: deploy it with `project.deploy` with action up, passing the id of the answer as projectId."},
	},
	ActionWorkspaceUpdate: {
		Usage:          `Applies up to 500 file changes to the project directory atomically (all are rolled back if one fails) and answers a message with the activityId of the change. manifest is a JSON string {"fileChanges":[{"operation":"create_file"|"update_file"|"create_folder"|"rename"|"move"|"delete","relativePath":...,"uploadIndex":0}]}: uploadIndex points into files, rename takes newName, move takes newParentPath, delete of a non-empty folder needs recursive=true, and an update_file with baselineIndex (the content it was drafted against) fails instead of overwriting a concurrent edit. Arcane v3 has no file tree revision: without baselineIndex an update_file overwrites whatever the file holds, but since Arcane v3.5.0 it refuses a file whose current content is over the projectWorkspaceMaxFileSizeMb setting (default 10 MiB). The compose, override and .env files cannot be changed here (use project.update), GitOps-synced files are read-only, archived projects are rejected, as is a project whose directory is itself a projects directory, and since Arcane v3.2.1 so is a project whose directory lies outside every configured projects directory (400, earlier releases moved it). A failed change is rolled back even when the call is cut off. Bind-mounted files change in running containers at once, but build contexts and anything read only at start-up need project.build, project.deploy (action up) or project.deploy (action redeploy).`,
		RelatedActions: []string{ActionWorkspaceGet, ActionWorkspaceFileGet, ActionUpdate, ActionDeploy},
		Params: map[string]toolutil.ParamNote{
			"projectId": {Description: projectIDNote, Example: exampleProjectID},
			"manifest":  {Description: "The changes as a JSON string: fileChanges, 1 to 500 changes applied in order. Each has an operation, a relativePath (as `project.workspace_get` lists it), uploadIndex for create_file and update_file, newName for rename, newParentPath for move and recursive=true to delete a non-empty folder. An update_file may add baselineIndex, the upload of the content it was drafted against, to fail with a conflict instead of overwriting a concurrent edit.", Example: exampleUpdateManifest},
			"files":     {Description: "Contents the manifest refers to by uploadIndex and baselineIndex, in that order of counting (the first is 0)." + uploadFilesNote},
		},
		Example:   map[string]any{"projectId": exampleProjectID, "manifest": exampleUpdateManifest, "files": []any{map[string]any{"filename": "settings.yaml", "content": exampleSettingsFile}}},
		NextSteps: []string{"A change to a build context or to a file read only at start-up takes effect after `project.build`, `project.deploy` with action up or `project.deploy` with action redeploy.", "`activity.get` with the returned activityId has the record of the change."},
	},
	ActionDeploy: {
		Usage: "Deploys the project as action says and waits until Arcane reports completion: the result has status, activityId and the tail of the compose output. up brings it up (docker compose up). redeploy first pulls the images of the services and jobs without a build section whose pull policy resolves to missing (their own pull_policy, else pullPolicy, else the defaultDeployPullPolicy setting, missing when unset): every such image when neither the service nor the call sets a policy, otherwise since Arcane v3.3.0 only those tagged latest or untagged (an older Arcane pulls none of them then). A failed pull is only logged and the deploy goes on with local images. A service whose policy resolves to always is pulled by the deploy itself, and one whose policy is never is not pulled. It then brings it up again, recreating containers whose image or configuration changed, without compose down first. Arcane refuses to redeploy the project that runs Arcane itself, and since Arcane v3.5.0 up refuses it too (arcane cannot redeploy itself): update it with system.upgrade. pull only pulls every pullable image: running containers keep their current images until an up or redeploy recreates them. With up and redeploy, pullPolicy (missing, always, never) overrides the defaultDeployPullPolicy setting for services without a pull_policy of their own, forceRecreate recreates unchanged containers, removeOrphans removes containers of services no longer in the compose file, recreateVolumes recreates volumes whose configuration changed, losing their data, and build=true rebuilds the image of every service with a build section first. redeploy, and up with forceRecreate, removeOrphans or recreateVolumes, need confirm=true. A GitOps-managed project removes orphans on every deploy whatever removeOrphans says. Since Arcane v3.4.0 " + pullRetryNote + "." + pruneAfterUpdateNote + " Fails on an archived project (project.lifecycle unarchive first).",
		DestructiveWhen: []toolutil.DestructiveCondition{
			{Param: "action", Values: []any{"redeploy"}},
			{Param: "recreateVolumes", Values: []any{true}, Default: false},
			{Param: "forceRecreate", Values: []any{true}, Default: false},
			{Param: "removeOrphans", Values: []any{true}, Default: false},
		},
		Aliases:        []string{"docker compose up", "start project", "update stack", "docker compose pull", "project up", "project redeploy", "project pull"},
		RelatedActions: []string{ActionRuntime, ActionLogs, ActionUpdates, ActionLifecycle},
		Params: map[string]toolutil.ParamNote{
			"projectId":       {Description: projectIDNote, Example: exampleProjectID},
			"action":          {Description: "up brings the project up, redeploy pulls its images (see pullPolicy) and brings it up again (needs confirm=true), pull only pulls its images.", Example: "up"},
			"pullPolicy":      {Description: pullPolicyNote + " With redeploy, passing it also skips the pre-deploy pull (since Arcane v3.2.1).", Example: "always"},
			"forceRecreate":   {Description: forceRecreateNote},
			"removeOrphans":   {Description: removeOrphansNote},
			"recreateVolumes": {Description: recreateVolumesNote},
			"build":           {Description: buildNote},
		},
		Example:   map[string]any{"projectId": exampleProjectID, "action": "up", "pullPolicy": "always"},
		NextSteps: []string{"Check each service's container and health with `project.runtime`, and read `project.logs` for a service that did not come up.", "The answer keeps the last 20 output lines: `activity.get` with its activityId returns the recorded output (its newest 500 messages)."},
	},
	ActionLifecycle: {
		Description:     "Bring down, restart, archive, unarchive or update the services of a Docker Compose project",
		Usage:           "Runs one project action, as action says. down stops and removes the project's containers and networks (docker compose down), keeping volumes, files and the record (project.deploy starts it again), and needs confirm=true. restart restarts the existing containers without recreating them (docker compose restart), so compose or env changes are not applied, services limiting it to the named services. archive marks a stopped project as archived: hidden from project.list unless archived=true or all, every deploy, edit and workspace change refused until unarchive, and refused while any service runs (down first). unarchive clears the flag without starting the project. updateservices updates the services listed in services (empty means all) in place: when a service's update-policy labels select a newer image tag, that tag is first written into the project .env when the image's tag comes from a variable (every other service using that variable follows it), otherwise into the compose file, then the images are pulled and the services recreated, together with the services that share their network, ipc or pid namespace, mount their volumes or depend on them with restart true (a stopped one is recreated without being started), and it needs confirm=true. An image that cannot be pulled fails updateservices before any container is touched, one that exists only locally included: project.deploy with action redeploy goes on with the local image unless the service's pull policy resolves to always, and since Arcane v3.4.0 container.redeploy of a service's container goes on with it too. Since Arcane v3.5.0 updateservices leaves a service whose pull_policy is never on its local image, neither pulling it nor choosing a newer tag for it (but an image Arcane built from a Git ref that has moved on since is rebuilt first), recreates it all the same, and refuses a tag change through a variable such a service shares. Also since Arcane v3.5.0 updateservices refuses to recreate Arcane's own service (arcane cannot redeploy itself): update it with system.upgrade. restart and updateservices fail with 404 for an unknown project and 409 for one another operation holds (400 for both on an Arcane older than v3.5.0), and with 400 otherwise. Since Arcane v3.4.0 " + pullRetryNote + "." + pruneAfterUpdateNote + " A GitOps-managed project or one with several compose files refuses a tag change, except since Arcane v3.3.0 a project of a bidirectional GitOps sync, whose files take the new tag like any saved edit (with backupOnSave on, the sync then pushes them to the repository). Every action but unarchive fails on an archived project. Use project.destroy to delete the project.",
		DestructiveWhen: []toolutil.DestructiveCondition{{Param: "action", Values: []any{"down", "updateservices"}}},
		Aliases:         []string{"docker compose down", "compose down", "stop stack", "stop project", "docker compose restart", "archive project", "unarchive project", "restore archived project", "update service images"},
		RelatedActions:  []string{ActionDeploy, ActionRuntime, ActionDestroy, ActionList},
		Params: map[string]toolutil.ParamNote{
			"projectId": {Description: projectIDNote, Example: exampleProjectID},
			"action":    {Description: "down (needs confirm=true), restart, archive, unarchive or updateservices (needs confirm=true).", Example: "restart"},
			"services":  {Description: "With restart and updateservices, the services to act on, names from `project.runtime`. Empty acts on all of them, and the other actions ignore it.", Example: []any{exampleService}},
		},
		Example:   map[string]any{"projectId": exampleProjectID, "action": "restart", "services": []any{exampleService}},
		NextSteps: []string{"After restart or updateservices, check that the services run and are healthy with `project.runtime`. After unarchive, deploy the project with `project.deploy` when it should run."},
	},
	ActionDestroy: {
		Description:    "Bring a Docker Compose project down and delete it. removeFiles defaults to true (deletes the project directory) and removeVolumes also deletes its volumes",
		Usage:          "Brings the project down and deletes it from Arcane. removeFiles defaults to true when omitted and deletes the project directory. Since Arcane v3.2.1 removeFiles refuses (400, nothing torn down) a project whose directory is a projects directory or holds another project, since those files are shared. removeFiles=false keeps the files and, for a project inside a projects directory, renames its directory to a hidden .arcane-trash-* folder so it is not re-imported. So since Arcane v3.5.0 it is refused in the same way when that directory holds another project: destroy the projects inside it first. For a project whose directory is a projects directory or lies outside all of them, removeFiles=false renames nothing and destroys the project alone. removeVolumes=true also deletes the project's volumes and their data (external volumes are kept). Before Arcane v3.4.0 a volume that one of Arcane's volume helper containers still mounted, as right after project.import of a bundle, was kept although the call succeeded, and volume.delete removes it: later releases stop the helper first. The project's compose revisions go with its record, its backups stay (project_backup.list). Irreversible, use project.lifecycle (action down) to only stop it.",
		Aliases:        []string{"delete project", "remove stack"},
		RelatedActions: []string{ActionList, ActionLifecycle},
		Params: map[string]toolutil.ParamNote{
			"projectId":     {Description: projectIDNote, Example: exampleProjectID},
			"removeFiles":   {Description: "Default true: deletes the project directory, and is refused (400, nothing removed) for a project whose directory is a projects directory or holds another project. false keeps the files, and a directory inside a projects directory is renamed to a hidden .arcane-trash- folder named after it and the time, so it is not imported again. Since Arcane v3.5.0 false is refused too (400, nothing removed) when the directory to rename holds another project."},
			"removeVolumes": {Description: "true also removes the project's volumes and their data, as docker compose down -v does, external volumes excepted. Before Arcane v3.4.0 a volume that an idle Arcane volume helper still mounted (for example right after `project.import` restored it) was kept: `volume.delete` removes that one. Default false."},
		},
		Example:     map[string]any{"projectId": exampleProjectID, "removeFiles": true, "removeVolumes": false},
		NoNextSteps: "The answer is only a confirmation message: the project record is gone and no ID carries over.",
	},
	// export with stopProject needs no confirm, unlike transfer with
	// includeVolumes: its stop lasts only while this environment reads the
	// volumes and the project is started again before the call answers,
	// while a transfer keeps its source down for a copy to another
	// environment in a background activity.
	ActionExport: {
		Usage:          "Packs the project's directory (compose file, .env, override, includes and other files) as a tar.gz into a complete upload session of kind project-archive on this environment and returns that session: its id is the uploadId that project.import takes, here or after the chunks are copied with upload.chunk_get and upload.chunk_put to another environment, and upload.session_download streams the file. volumes (compose keys of volumes that exist and keep their data in Docker, from project.export_options) makes it a project bundle with those volumes' data (needs volumes:backup), never that of a host directory bind mounted from outside the project folder (project_backup.create keeps one since Arcane v3.4.0), and stopProject stops a running project while they are read and starts it again (needs projects:down and projects:deploy, and is refused for the project that runs Arcane itself). Otherwise the project is not stopped or changed. Arcane refuses the export (507) when staging the archive would leave less free space on the disk of its temporary directory (where uploads are staged) than its reserve, 5% of that disk and at least 1 GiB. The session is deleted after 24 idle hours. Needs projects:export since Arcane v3.2.0 (projects:read before).",
		Aliases:        []string{"export project", "project archive", "backup compose project"},
		RelatedActions: []string{ActionImport, ActionExportOptions, "upload.session_download", "upload.chunk_get", ActionTransfer},
		Params: map[string]toolutil.ParamNote{
			"projectId": {Description: projectIDNote, Example: exampleProjectID},
			"attached":  {Description: "Leave it unset: true stops the export when the request ends, and this server gives one Arcane request ARCANE_MCP_TIMEOUT (60 seconds by default), so a large project would be cut. Unset, the export runs in the background and the session is complete when the call answers."},
		},
		Example:   map[string]any{"projectId": exampleProjectID},
		NextSteps: []string{"Create a project from the archive with `project.import` (uploadId is the returned id), on this environment or, after copying its chunks with `upload.chunk_get` and `upload.chunk_put`, on another one."},
	},
	ActionImport: {
		Usage:          "Creates a project from a complete upload session of kind project-archive (a .tar.gz or a project bundle from project.export, or one sent with upload.session_create and upload.chunk_put): name is the new project's name, used exactly. A bundle's volumes are restored too (needs volumes:create and volumes:upload), into volumes named after the new project, and a volume of that name already present is refused with a conflict. start deploys the project after the import (left out, it stays stopped, needs projects:deploy). projectId, a UUID chosen by the caller, lets it recognize the project after an interrupted import. A project directory of that name already present, or for a bundle or start=true a Compose stack of that name with any container, running or stopped, is refused with a conflict, so nothing is replaced. The session is consumed. Unpacking keeps 5% of the disk (at least 1 GiB) free, so a nearly full disk refuses the import. Needs projects:create.",
		Aliases:        []string{"import project", "restore project archive"},
		RelatedActions: []string{ActionExport, "upload.session_create", ActionDeploy, ActionGet},
		Params: map[string]toolutil.ParamNote{
			"uploadId":  {Description: "ID of a complete upload session of kind project-archive: the id that `project.export` or `upload.session_create` returned. The session is consumed.", Example: exampleArchiveID},
			"name":      {Description: "Name of the project to create, used exactly. A project directory of that name already present is refused with a conflict.", Example: exampleProjectName},
			"projectId": {Description: "A new UUID for the new project, chosen by the caller (not the id of a project `project.list` shows) so that it can find the project again after an interrupted import. Left out, Arcane picks one.", Example: exampleProjectID},
			"tags":      {Description: "Tags for the new project, as in `project.tags_update`.", Example: []any{exampleTag}},
			"attached":  {Description: "Leave it unset: true stops and rolls back the import when the request ends, and this server gives one Arcane request ARCANE_MCP_TIMEOUT (60 seconds by default), so a large bundle would be rolled back. Unset, the import runs in the background of Arcane's activity."},
		},
		Example:   map[string]any{"uploadId": exampleArchiveID, "name": exampleProjectName},
		NextSteps: []string{"Unless start was true, start it with `project.deploy` with action up and the returned id."},
	},
	ActionExportOptions: {
		Usage:          "The project's volumes, each with its compose key, Docker name, kind (named, external or driverOpts), included (whether its data can be exported: named and local external volumes that exist), missing (not created yet) and inUse (mounted by a running container, so its data may change during the export), and running, whether the project has running or restarting containers (then stopProject matters). Host directories the project bind mounts are not listed, since an export never holds them: project_backup.options lists those a backup can keep. Needs projects:export.",
		RelatedActions: []string{ActionExport, "project_backup.options"},
		Params:         map[string]toolutil.ParamNote{"projectId": {Description: projectIDNote, Example: exampleProjectID}},
		Example:        map[string]any{"projectId": exampleProjectID},
		NextSteps:      []string{"Pass the compose keys to include as volumes to `project.export`."},
	},
	ActionJobRun: {
		Usage:          "Runs one Compose job of the project once (docker compose run <job>): a container of the job's service runs its command with the project's volumes, networks and environment, so it can change whatever that command changes. It waits for the job, streaming its progress like a deploy: the result has status, activityId and the tail of the output. jobName names a job of the project's compose file (the jobs listed by project.compose, with manualAllowed true). It needs a Docker engine with API 1.57 or later started with the jobs extension enabled (--extension-enable org.mobyproject.jobs.v0), otherwise a validation error saying jobs are not supported, a non-zero exit fails the call, and the jobRunTimeout setting bounds the run. Needs projects:jobs:run.",
		Aliases:        []string{"run compose job", "docker compose run"},
		RelatedActions: []string{ActionCompose, ActionLogs, "activity.get"},
		Params: map[string]toolutil.ParamNote{
			"projectId": {Description: projectIDNote, Example: exampleProjectID},
			"jobName":   {Description: "Name of the job, a key of the compose file's top-level jobs, as the jobs field of `project.compose` lists them. A job sharing its name with a service, or declared with triggers.manual false, is refused.", Example: exampleJobName},
		},
		Example:   map[string]any{"projectId": exampleProjectID, "jobName": exampleJobName},
		NextSteps: []string{"`activity.get` with the returned activityId has the recorded output of the run."},
	},
	ActionTransferPreflight: {
		Usage:          "Reports what copying or moving the project to another environment (project.transfer) would do, without changing either environment: checks with severity error (they block the transfer, such as a project of the same name on the target or a GitOps-managed project to move) or warning, the named volumes whose data includeVolumes would copy, whether the source runs, and allowed. Takes the same arguments as project.transfer. A missing external volume or network on the target is a check that project.transfer_resource_create can fix.",
		Aliases:        []string{"check project transfer", "can I move this project"},
		RelatedActions: []string{ActionTransfer, ActionTransferResourceCreate, "environment.list"},
		Params: map[string]toolutil.ParamNote{
			"projectId":           {Description: projectIDNote, Example: exampleProjectID},
			"targetEnvironmentId": {Description: targetEnvironmentNote, Example: exampleTargetEnvID},
			"name":                {Description: transferNameNote, Example: exampleProjectName},
			"mode":                {Description: "copy keeps the source as it was, move takes it down once the target succeeds (its files and volumes stay).", Example: "copy"},
			"includeVolumes":      {Description: "true also copies the data of the project's named volumes, which stops the source while they are copied."},
			"start":               {Description: "true deploys the project on the target after the copy."},
		},
		Example:   map[string]any{"projectId": exampleProjectID, "targetEnvironmentId": exampleTargetEnvID, "name": exampleProjectName, "mode": "copy"},
		NextSteps: []string{"When allowed is true, run `project.transfer` with the same arguments. For a missing external volume or network, `project.transfer_resource_create` creates it on the target first."},
	},
	ActionTransfer: {
		Usage:           "Copies or moves the project to another environment (or under another name) in the background and returns the activityId that reports its progress. It re-runs the preflight checks (project.transfer_preflight) and refuses when one has severity error. The project files are packed, relayed and imported on the target as a new project. includeVolumes=true also copies the data of its named volumes and takes the source down while they are copied (copy restarts it afterwards). mode move takes the source project down once the target succeeds (its files and volumes are kept) and points the webhooks that act on it alone at the target project (one with several resourceIds keeps naming the source: retarget it with webhook.update). start=true deploys the target. The activity fails, with nothing created on the target, when either side cannot stage the archive while keeping 5% of its disk, and at least 1 GiB, free. Taking the source down (mode move or includeVolumes) needs confirm=true and projects:down besides the target's permissions.",
		DestructiveWhen: []toolutil.DestructiveCondition{{Param: "mode", Values: []any{"move"}}, {Param: "includeVolumes", Values: []any{true}, Default: false}},
		Aliases:         []string{"move project", "copy project to another environment", "migrate stack"},
		RelatedActions:  []string{ActionTransferPreflight, ActionTransferResourceCreate, "activity.get", ActionList},
		Params: map[string]toolutil.ParamNote{
			"projectId":           {Description: projectIDNote, Example: exampleProjectID},
			"targetEnvironmentId": {Description: targetEnvironmentNote, Example: exampleTargetEnvID},
			"name":                {Description: transferNameNote, Example: exampleProjectName},
			"mode":                {Description: "copy keeps the source running as before. move takes the source down (compose down, files and volumes kept) after the target succeeds, and needs confirm=true.", Example: "copy"},
			"includeVolumes":      {Description: "true copies the data of the project's named volumes too: the source is taken down while they are copied (with mode copy it is started again afterwards). Needs confirm=true."},
			"start":               {Description: "true deploys the project on the target after the copy."},
		},
		Example:   map[string]any{"projectId": exampleProjectID, "targetEnvironmentId": exampleTargetEnvID, "name": exampleProjectName, "mode": "copy"},
		NextSteps: []string{"Follow the transfer with `activity.get` and the returned activityId (on the source environment), then find the new project with `project.list` on the target environment."},
	},
	ActionTransferResourceCreate: {
		Usage:          "Creates one external volume or network of the project on the target environment of a transfer, with the driver, options and labels it has on the source, so that a preflight check about a missing external resource passes. kind is volume or network, name its name in the compose file. A volume that already exists on the target is refused with a conflict, so nothing is replaced. A network keeps the subnets of its IPAM configuration, so a target daemon with a network on an overlapping subnet refuses it (the error says the pool overlaps).",
		Aliases:        []string{"create missing transfer volume", "create missing transfer network"},
		RelatedActions: []string{ActionTransferPreflight, ActionTransfer},
		Params: map[string]toolutil.ParamNote{
			"projectId":           {Description: projectIDNote, Example: exampleProjectID},
			"targetEnvironmentId": {Description: "ID of the environment to create the resource on, from `environment.list`: the transfer's target.", Example: exampleTargetEnvID},
			"kind":                {Description: "volume or network, as the preflight check names it.", Example: "network"},
			"name":                {Description: "Name of the project's external volume or network, as the preflight check's resource field gives it.", Example: "proxy"},
		},
		Example:   map[string]any{"projectId": exampleProjectID, "targetEnvironmentId": exampleTargetEnvID, "kind": "network", "name": "proxy"},
		NextSteps: []string{"Run `project.transfer_preflight` again: the check about the resource is gone."},
	},
	ActionBuild: {
		Usage:          "Builds the images of services with a build directive (project.get reports hasBuildDirective) from the project workspace with BuildKit, waiting for completion. services limits it to named services. load=true loads the result into the local Docker image store, push=true pushes it, provider overrides the build provider. It does not start containers: follow with project.deploy (action up).",
		Aliases:        []string{"docker compose build"},
		RelatedActions: []string{ActionGet, ActionWorkspaceUpdate, ActionDeploy, "image.list"},
		Params: map[string]toolutil.ParamNote{
			"projectId": {Description: projectIDNote, Example: exampleProjectID},
			"services":  {Description: "Names of the services to build, among those with a build section in `project.compose`. Empty builds every one of them, and a list that matches none fails.", Example: []any{exampleService}},
			"provider":  {Description: "Build provider for this build: local or depot. Left out, the buildProvider setting decides (default local).", Example: "local"},
			"push":      {Description: "true pushes each built image to its registry, so every built service needs an image name in the compose file. Left out, the local provider does not push and the depot provider pushes unless load=true, which depot then refuses."},
			"load":      {Description: "true loads the built images into the environment's Docker image store. Left out, the local provider loads them unless push=true, and the depot provider does not."},
		},
		Example:   map[string]any{"projectId": exampleProjectID, "services": []any{exampleService}},
		NextSteps: []string{"Start containers from the new images with `project.deploy` with action up. The answer keeps the last 20 output lines: `activity.get` with its activityId returns the recorded build output (its newest 500 messages)."},
	},
	ActionUpdates: {
		Usage:          "Image update summary of the project from Arcane's stored image-update records: updateInfo has hasUpdate, imagesWithUpdates, serviceUpdates and lastCheckedAt, next to the parsed service configs. It does not contact registries. Run updater.project_check for a fresh check, then project.lifecycle (action updateservices) or project.deploy (action redeploy) to apply.",
		Aliases:        []string{"outdated images", "stack updates"},
		RelatedActions: []string{"updater.project_check", ActionLifecycle, ActionDeploy},
		Params: map[string]toolutil.ParamNote{
			"projectId": {Description: projectIDNote, Example: exampleProjectID},
		},
		Example:   map[string]any{"projectId": exampleProjectID},
		NextSteps: []string{"With no updateInfo.lastCheckedAt, or an old one, run `updater.project_check` first. Apply an update with `project.lifecycle` with action updateservices for the services listed or `project.deploy` with action redeploy for the whole project."},
	},
	ActionCompose: {
		Usage:          "Returns composeContent, envContent, overrideContent with overrideFileName, the selected composeFiles, include files, the parsed service configs and the Compose jobs (for project.job_run), and since Arcane v3.4.0 composeHash, a hash of the compose and override files as they are now. Read it before project.update, which replaces those contents: its expectedComposeHash takes the composeHash, which project.get does not return. Earlier contents are in project.revision_list.",
		Aliases:        []string{"docker-compose.yml", "compose file", "docker compose config"},
		RelatedActions: []string{ActionUpdate, ActionRevisionList, ActionGet, ActionWorkspaceGet},
		Params: map[string]toolutil.ParamNote{
			"projectId": {Description: projectIDNote, Example: exampleProjectID},
		},
		Example:   map[string]any{"projectId": exampleProjectID},
		NextSteps: []string{"To change a file, send its full new text to `project.update` (composeContent, envContent or overrideContent), starting from the text returned here, with expectedComposeHash set to composeHash so that an edit made meanwhile is not overwritten."},
	},
	ActionUpdate: {
		Usage:          "Replaces the compose file (composeContent), .env (envContent) or override file (overrideContent, where an empty string deletes it) with the full new text. Omitted fields are kept. name renames the project, which must be stopped, and also renames its directory and migrates its named volumes (a top-level name: in the compose content wins). Since Arcane v3.5.0 a rename that would move a directory that is a projects directory or holds another project is refused. Running containers are not changed: apply with project.deploy (action up) or project.deploy (action redeploy). Returns the full project details, with the new composeHash. Since Arcane v3.4.0 the compose and override files as they were are saved as a revision (project.revision_list) when one of them changes, unless the composeHistoryLimit setting is 0: to go back to one, send its contents here as project.revision_get says. The .env file is not saved, so keep its old text before replacing it. expectedComposeHash refuses the call when the compose files changed since they were read. Since Arcane v3.2.1 a project whose directory lies outside every configured projects directory (project.directories) is refused with 400 'project is outside the configured projects directories', where earlier releases moved it into the first one.",
		Aliases:        []string{"edit compose", "edit env file", "rename project", "restore compose revision"},
		RelatedActions: []string{ActionCompose, ActionRevisionList, ActionRevisionGet, ActionDeploy},
		ConfirmNote: &toolutil.ConfirmNote{
			Text:   "Each file sent replaces the project's stored one whole, and removeOverride true deletes the compose override file. No revision keeps the old .env file.",
			Values: []string{"removeOverride"},
		},
		Params: map[string]toolutil.ParamNote{
			"projectId":       {Description: projectIDNote, Example: exampleProjectID},
			"composeContent":  {Description: "Full new text of the compose file, loaded with the project's env and override before anything is written: a file Compose cannot parse or resolve is refused, but since Arcane v3.2.0 a compose-spec schema violation is not (deploy and destroy then fail until it is fixed). Left out, the file is kept. A top-level name: in it renames the project.", Example: exampleCompose},
			"envContent":      {Description: "Full new text of the project's .env file, as envContent in the answer of `project.compose`. Left out, the file is kept. On a project of a GitOps sync, since Arcane v3.5.0 leaving out a variable that the sync wrote also removes it from the envContent of the sync (`gitops.get`).", Example: "TZ=Europe/Madrid\nPUID=1000\n"},
			"overrideContent": {Description: "Full new text of the compose override file (overrideFileName in `project.compose`), merged over the compose file at deploy. A blank string deletes the file, and left out it is kept."},
			"name":            {Description: "New project name. The project must be stopped, its directory is renamed after the sanitized name and its named volumes are migrated. Since Arcane v3.5.0 the rename is refused when that directory is a projects directory or holds another project. A top-level name: in the compose file, sent or on disk, wins over it.", Example: exampleProjectName},
			// history.go currentSnapshot, checkComposeEdit (Arcane v3.4.1).
			// Only the reads with the compose content fill composeHash
			// (service.go GetProjectDetails): project.get answers none.
			"expectedComposeHash": {Description: "The composeHash of `project.compose` read before editing, or of the answer of the last `project.update` (`project.get` returns none). When the compose or override file changed since, nothing is written and the call fails with 409 the Compose files changed since the editor was opened: read `project.compose` again. Left out, the files are replaced whatever they hold now. Since Arcane v3.4.0.", Example: exampleComposeHash},
			"removeOverride":      {Description: "true deletes the compose override file, as a blank overrideContent does, and wins over overrideContent. Without an override file it does nothing. Since Arcane v3.4.0."},
			"restoreRevisionId":   {Description: "ID of the revision whose contents this call sends back, from `project.revision_list`. It restores nothing by itself: composeContent and overrideContent (or removeOverride) must carry the contents `project.revision_get` returned. It only checks that the revision still fits the project, and the revision saved of the replaced files gets source restore. Needs expectedComposeHash and a revision with restoreSupported true (409 without). Since Arcane v3.4.0.", Example: exampleRevisionID},
		},
		Example:   map[string]any{"projectId": exampleProjectID, "composeContent": exampleCompose},
		NextSteps: []string{"Running containers still use the old files: apply them with `project.deploy` with action up, or `project.deploy` with action redeploy to pull images too."},
	},
	ActionDirectories: {
		Usage:          "The projects directories configured for the environment (Arcane v3 supports several): each with path (as configured), containerPath (where Arcane reads it), primary (where new projects go), enabled, exists (Arcane can list it), error when it cannot be used and, since Arcane v3.2.1, notMounted=true when Arcane runs in a container and the directory lies on none of its mounts, so its files are lost when that container is recreated (left out otherwise). view is required but only picks the permission checked: projects needs projects:list, settings needs environment-settings:read, and the answer is the same. Projects live under these directories.",
		Aliases:        []string{"projects directories", "where are projects stored"},
		RelatedActions: []string{ActionList, ActionCreate, "settings.environment_get"},
		Params: map[string]toolutil.ParamNote{
			"view": {Description: "projects (checks projects:list) or settings (checks environment-settings:read). The list is the same either way.", Example: "projects"},
		},
		Example:     map[string]any{"view": "projects"},
		NoNextSteps: "The answer lists directories, read to know where projects live: nothing in it is an ID another action takes.",
	},
	ActionCounts: {
		Usage:          "Numbers of running, stopped, archived and total projects in the environment. Use project.list with a status filter to get the projects themselves.",
		RelatedActions: []string{ActionList},
		Example:        map[string]any{},
		NoNextSteps:    "The answer is four numbers, and nothing in it is input to another action.",
	},
	ActionReferences: {
		Usage:          "Lightweight id and name of every project, archived ones included, sorted by name and without status. Use it to resolve a project name to its projectId. Use project.list for status, filters and pagination.",
		RelatedActions: []string{ActionList, ActionGet},
		Example:        map[string]any{},
		NextSteps:      []string{"Pass the id next to the wanted name as projectId to the other project actions, such as `project.get`."},
	},
	ActionTags: {
		Usage:          "Catalog of tag names and colors used by the environment's projects (Arcane-managed and Compose-defined). Use the names for the tags filter of project.list or with project.tags_update.",
		RelatedActions: []string{ActionList, ActionTagsUpdate},
		Example:        map[string]any{},
		NextSteps:      []string{"Pass tag names to the tags filter of `project.list`, or attach one to a project with `project.tags_update`."},
	},
	ActionTagsUpdate: {
		Usage:          "Attaches (attached=true) or detaches (attached=false) one Arcane-managed tag on a project and returns the project's tags. color (gray, purple, blue, green, yellow, orange, red, pink) only applies to a tag name not used yet, and existing names keep their color. Tags defined in the compose file (x-arcane metadata) cannot be changed here and return a conflict.",
		Aliases:        []string{"tag project", "untag project"},
		RelatedActions: []string{ActionTags, ActionGet, ActionList},
		Params: map[string]toolutil.ParamNote{
			"projectId": {Description: projectIDNote, Example: exampleProjectID},
			"name":      {Description: "Tag name, stored trimmed and lower case: at most 64 characters, no commas. Names in use come from `project.tags`.", Example: exampleTag},
			"attached":  {Description: "true attaches the tag (a project holds at most 50 Arcane-managed tags, and attaching one it has does nothing), false detaches it."},
			"color":     {Description: "Color of a tag name not stored yet: gray, purple, blue, green, yellow, orange, red or pink (default gray). A stored name keeps its color, and a detach ignores it.", Example: "blue"},
		},
		Example:     map[string]any{"projectId": exampleProjectID, "name": exampleTag, "attached": true, "color": "blue"},
		NoNextSteps: "The answer is the project's tags after the change, which already shows its result.",
	},
	ActionRuntime: {
		Usage:          "Live state of each service: runtimeServices lists name, image, status, health, ports, containerId and containerName, plus the project's status and runningCount. Use the containerId with container.* actions and the service names with project.lifecycle (action restart) or project.lifecycle (action updateservices).",
		Aliases:        []string{"docker compose ps", "stack services"},
		RelatedActions: []string{"container.get", ActionLogs, ActionLifecycle, ActionGet},
		Params: map[string]toolutil.ParamNote{
			"projectId": {Description: projectIDNote, Example: exampleProjectID},
		},
		Example:   map[string]any{"projectId": exampleProjectID},
		NextSteps: []string{"For a service that is not running or not healthy, read its lines with `project.logs`, then restart it with `project.lifecycle` with action restart or fix the compose file with `project.update`."},
	},
	ActionWorkspaceGet: {
		Usage:          "Lists one folder of the project directory, not the whole tree: the top level, or the folder named by path (a relativePath of a directory entry). Each entry has name, relativePath, isDirectory, size, editable and readOnlyReason. The compose, override and .env files are not part of the workspace: read them with project.compose. A project whose directory lies outside every configured projects directory is refused (400) since Arcane v3.2.1. fileTreeTruncated=true means the folder has more entries than the projectWorkspaceMaxEntries setting (default 2000) lets it list. fileTreeRevision is always empty since Arcane v3: project.workspace_update takes none.",
		Aliases:        []string{"project files"},
		RelatedActions: []string{ActionWorkspaceFileGet, ActionWorkspaceFileDownload, ActionWorkspaceUpdate, ActionCompose},
		Params: map[string]toolutil.ParamNote{
			"projectId": {Description: projectIDNote, Example: exampleProjectID},
			"path":      {Description: "Folder to list, relative to the project directory: the relativePath of a directory entry of an earlier answer. Left out or empty, the top level is listed. A file, a symlink or the compose files are refused.", Example: "config"},
		},
		Example:   map[string]any{"projectId": exampleProjectID, "path": "config"},
		NextSteps: []string{"List a directory entry's contents by calling `project.workspace_get` again with its relativePath as path, and read a file with `project.workspace_file_get`."},
	},
	ActionWorkspaceFileGet: {
		Usage:          "Text content of one workspace file (relativePath from project.workspace_get), with editable and readOnlyReason. Binary, too_large, symlink and special files come back without content, so use project.workspace_file_download for those. Directories and the compose/.env files are rejected.",
		Aliases:        []string{"cat project file"},
		RelatedActions: []string{ActionWorkspaceGet, ActionWorkspaceFileDownload, ActionWorkspaceUpdate},
		Params: map[string]toolutil.ParamNote{
			"projectId":    {Description: projectIDNote, Example: exampleProjectID},
			"relativePath": {Description: relativePathNote, Example: exampleRelativePath},
		},
		Example:   map[string]any{"projectId": exampleProjectID, "relativePath": exampleRelativePath},
		NextSteps: []string{"To change an editable file, send its new content as an update_file change to `project.workspace_update`, with the content returned here as its baseline so that a concurrent edit is not overwritten."},
	},
	ActionMetrics: {
		// metrics/service.go Sample, sampleContainers and ProjectHistory,
		// metrics/helpers.go newHistoryWindow (Arcane v3.4.1), and
		// cpuPercent from kit docker/streams/stats BuildSample: the
		// container's CPU time over the host's, not times its cores.
		Usage:          "The recorded history of a project's CPU, memory, network and block I/O, summed over its running containers, as averages per bucket of bucketSeconds over range (1h by default, 6h, 24h or 7d, about 300 points at most), oldest first. Each point has timestamp, cpuPercent (the share of all the host's CPU time, 100 is every core busy), memoryUsedBytes, memoryLimitBytes (the containers' limits added up, a container without one counting the host's whole memory), the network and block rates in bytes per second, and containers, the most of them sampled at once in the bucket, so a drop can be a container that stopped. A rate is null where no sample had one, as in a container's first sample. Arcane samples every sampleIntervalSeconds (the metricsSampleInterval setting, 30 by default), so points is empty for a project that has not run in the range or was only just deployed, and a gap between points means nothing ran or was recorded. enabled false means the environment has stopped recording (the metricsEnabled setting). It keeps its history across redeploys, unlike container.metrics. An unknown project gives 404. For the state right now use project.runtime, and container.stats for a container's live figures. Needs Arcane v3.4.0 or later.",
		Aliases:        []string{"project cpu history", "stack resource history"},
		RelatedActions: []string{"container.metrics", "system.metrics", ActionRuntime, ActionGet},
		Params: map[string]toolutil.ParamNote{
			"projectId": {Description: projectIDNote, Example: exampleProjectID},
			"range":     {Description: "How far back the history goes: 1h (the default), 6h, 24h or 7d. Arcane keeps samples for metricsRetentionDays, 7 days unless set.", Example: "24h"},
		},
		Example:   map[string]any{"projectId": exampleProjectID, "range": "24h"},
		NextSteps: []string{"The figures are the whole project's: to find the container behind a rise, take each service's containerId from `project.runtime` and read `container.metrics`."},
	},
	ActionRevisionList: {
		// project/revisions.go:20-40 and history.go captureRevision
		// (Arcane v3.4.1): saved before a change of the compose or override
		// file, at most composeHistoryLimit per project.
		Usage:          "Lists the saved revisions of a project's compose file and override, newest first, 20 per page (start, limit, and limit -1 for all). A revision holds the files as they were just before a change, so the files in use now are not in the list (read them with project.compose), and a project that was never changed has none. Arcane saves one when project.update changes the compose or override file (source manual, or restore when the call sent restoreRevisionId) and when an image update writes a new tag into the compose file (source image_update). Nothing is saved for a change of the .env file, which no revision holds, for a GitOps sync, for project_backup.restore or for a file edited outside Arcane. The composeHistoryLimit setting bounds them per project (default 10, at most 100): the oldest go at the next save, and 0 saves none and leaves the saved ones. Each has id, createdAt, createdBy (a username, agent for a call made on a remote environment, System for an automatic image update) and source, without the file contents, which project.revision_get returns. Needs Arcane v3.4.0 or later.",
		Aliases:        []string{"compose history", "project versions", "undo compose change"},
		RelatedActions: []string{ActionRevisionGet, ActionUpdate, ActionCompose, "project_backup.list"},
		Params: map[string]toolutil.ParamNote{
			"projectId": {Description: projectIDNote, Example: exampleProjectID},
		},
		Example:   map[string]any{"projectId": exampleProjectID},
		NextSteps: []string{"Read the files of a revision with `project.revision_get`, passing its id as revisionId. To undo the last change, take the first one: it is the files as they were before it."},
	},
	ActionRevisionGet: {
		// project/revisions.go:53-100, history.go checkComposeEdit (Arcane
		// v3.4.1): restoreRevisionId only checks and labels an edit, the
		// caller sends the contents.
		Usage:          "Returns one saved revision of a project (revisionId from project.revision_list): the full composeContent and overrideContent as they were (overrideContent and overrideFileName null when there was no override file), with their file names, multiFile and restoreSupported. The contents can hold secrets written into the compose file, so show only what is asked for. There is no restore call: to go back, send the contents with project.update, whose restoreRevisionId restores nothing by itself. The .env file is not part of a revision, so a restored compose file reads the variables of the current one. restoreSupported is false for an archived project (project.lifecycle unarchive first), one whose files a one-way GitOps sync owns, a project of several compose files, or when another compose file is selected now: the contents can still be read. A revision of another project, or an unknown one, gives 404. Needs Arcane v3.4.0 or later.",
		Aliases:        []string{"get compose revision", "restore compose file"},
		RelatedActions: []string{ActionRevisionList, ActionCompose, ActionUpdate, ActionDeploy},
		Params: map[string]toolutil.ParamNote{
			"projectId":  {Description: projectIDNote, Example: exampleProjectID},
			"revisionId": {Description: "ID of the revision, from `project.revision_list`.", Example: exampleRevisionID},
		},
		Example: map[string]any{"projectId": exampleProjectID, "revisionId": exampleRevisionID},
		NextSteps: []string{
			"To restore it while restoreSupported is true, call `project.update` with composeContent and overrideContent taken from this answer (removeOverride true when overrideContent is null), restoreRevisionId set to this revision's id and expectedComposeHash set to the composeHash `project.compose` shows now. It saves the replaced files as a new revision, so a restore can be undone the same way.",
			"The running containers change only with the next deploy: run `project.deploy` with action up once the files are restored.",
		},
	},
	ActionWorkspaceFileDownload: {
		Usage:          "Downloads one workspace file (relativePath from project.workspace_get) as an attachment with its filename, without the size limit of project.workspace_file_get. Use it for binary or large files. Directories and the compose/.env files are rejected.",
		RelatedActions: []string{ActionWorkspaceGet, ActionWorkspaceFileGet},
		Params: map[string]toolutil.ParamNote{
			"projectId":    {Description: projectIDNote, Example: exampleProjectID},
			"relativePath": {Description: relativePathNote, Example: exampleRelativePath},
		},
		Example:     map[string]any{"projectId": exampleProjectID, "relativePath": exampleRelativePath},
		NoNextSteps: "The answer is the file itself as an attachment, and nothing in it is input to another action.",
	},
}

// Specs returns the project domain's catalog actions.
func Specs() []toolutil.ActionSpec {
	return overlay.MustApply(generatedSpecs())
}
