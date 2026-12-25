// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package gitops

import "github.com/jmrplens/arcane-mcp/v3/internal/toolutil"

// Example values the examples share. Arcane v3.2.1 gives syncs,
// repositories and projects random version 4 UUIDs (database.BaseModel,
// uuid.New), and commit hashes are 40 hexadecimal characters (SHA-1, as
// gitops.backup_history lists them). None is a real instance's.
// exampleSyncName is also the example of projectName, which defaults to the
// sync's name.
const (
	exampleSyncName     = "web-stack"
	exampleSyncID       = "3f8e2a71-5c4b-4d9e-a2f6-8b1c7d0e9a54"
	exampleRepositoryID = "b7c2d9e4-1a6f-4e3b-9c85-2f0a7d6e1b39"
	exampleProjectID    = "6d1e4b8a-93c7-4f2e-b5a0-c8e7f3d29164"
	exampleCommit       = "9fceb02d0ae598e95dc970b74767f19372d61af8"
	exampleBranch       = "main"
	exampleComposePath  = "stack/compose.yaml"
	exampleOverridePath = "stack/compose.prod.yaml"
	exampleEnvContent   = "IMAGE_TAG=1.4.2"
	exampleRepoName     = "infra-stacks"
	exampleBackupDir    = "backups/web"
	exampleRunnerImage  = "docker.io/library/alpine:3.20"
	exampleScriptPath   = "scripts/pre-deploy.sh"
	exampleExtraMount   = "/srv/secrets:/secrets:ro"

	examplePreDeployEnv  = "MIGRATE=true"
	exampleCommitMessage = "Back up {project} ({user})"
)

// actionGitRepositoryList lists the repositories a sync reads from.
const actionGitRepositoryList = "git_repository.list"

// Notes shared by several actions. syncIDNote and backupSyncIDNote describe
// the path parameter, the others the fields create, update and import share
// (types: GitOpsSync, ImportGitOpsSyncRequest and
// GitOpsPreDeployConfigRequest, read with backend/internal/gitops/service.go,
// helpers.go and its children sync and backup at v3.2.1).
const (
	syncIDNote       = "ID of the GitOps sync, from `gitops.list` (the id of each item) or the answer of `gitops.create`."
	backupSyncIDNote = "ID of a backup or bidirectional sync, from `gitops.list` with mode backup or bidirectional. A deploy sync is refused with 400."

	// Endings of the notes of syncDirectory, pullImageAfterSync and
	// redeployAfterSync.
	defaultFalseNote      = " Default false."
	backupRefusesTrueNote = " A backup sync refuses true."

	lifecycleGateImport = " Every pre-deploy field needs the gitops:lifecycle permission and the lifecycleEnabled setting on."
	lifecycleGate       = " Every pre-deploy field needs the gitops:lifecycle permission and the lifecycleEnabled setting on, and a backup sync refuses them."

	syncDirectoryNote = "Copy every file of the compose file's directory and its subdirectories (not .git or symbolic links), within the maxSync limits, instead of only the compose file with the .env and a compose override file beside it. Needed for a pre-deploy script and when the .env sets COMPOSE_FILE or COMPOSE_ENV_FILES. On a bidirectional sync it also brings every file of backupDirectory into scope, not only backupPaths and the compose files."
	pullImageNote     = "After a run that changed the synced files, pull every service's image even when the project is stopped. A running project is redeployed anyway, unless redeployPolicy is never."
	redeployNote      = "After a run that changed the synced files, redeploy the project (pull and recreate) even when it is stopped, which starts it. A running project is redeployed anyway. Since Arcane v3.3.0 true is a shorthand for redeployPolicy always, with all that always does, and sent with redeployPolicy the two must agree (400 otherwise)."
	// redeployPolicyNote: resolveRedeployPolicy and
	// validateRedeployPolicyForTarget (backend/internal/gitops/helpers.go at
	// Arcane v3.3.1, #5202), and Unchanged and deliver's explicitDeploy
	// (gitops/children/sync/service.go at v3.4.1, #5389), which take only a
	// manual job run: an agent records the manager's as remote (runJob,
	// job/handler.go).
	redeployPolicyNote = "Since Arcane v3.3.0, what follows a run that changed the synced files: running (the default) redeploys the project only while it is running, always redeploys it even when stopped (which starts it, as redeployAfterSync true does) and never only writes the files, dropping any pending redeploy (pullImageAfterSync still pulls). Since Arcane v3.4.0 always also redeploys a deploy sync when the files did not change, on every run by `gitops.sync` or a webhook, and by `job.run` on the local environment only. A scheduled run does not, nor does `job.run` on a remote environment: both are skipped while the branch has not moved since the last successful run. never is refused for a swarm_stack target, a backup sync refuses anything but running, and another value is refused with 400. An Arcane older than v3.3.0 ignores it."

	// The three limit notes: getEffectiveSyncLimits (gitops/service.go) and
	// SettingsService.IsConfigured (settings/service.go) at Arcane v3.4.1
	// (#5458). limitShown is what mapSync answers in their place.
	limitShown        = ", and reading the sync shows the setting's value."
	maxFilesNote      = "Most files a run copies when syncDirectory is true, and most files a backup commits or a bidirectional run reads from the repository. A run over it fails. 0 means no limit. It counts only while the gitSyncMaxFiles setting of the environment was never saved: since Arcane v3.4.0 a saved setting, even one at its default, applies to every sync instead, as one pinned by an environment variable always did" + limitShown
	maxTotalSizeNote  = "Most bytes in total a run copies when syncDirectory is true, and a backup commits or a bidirectional run reads from the repository. A run over it fails. 0 means no limit. It counts only while the gitSyncMaxTotalSizeMb setting of the environment was never saved: since Arcane v3.4.0 a saved setting, even one at its default, applies to every sync instead, as one pinned by an environment variable always did" + limitShown
	maxBinarySizeNote = "Size in bytes above which a binary file is skipped, not copied, when syncDirectory is true. Backups do not use it, and a bidirectional sync accepts only 0. 0 means no limit. On a deploy sync it counts only while the gitSyncMaxBinarySizeMb setting of the environment was never saved: since Arcane v3.4.0 a saved setting, even one at its default, applies to every deploy sync instead, as one pinned by an environment variable always did" + limitShown

	// envContentNote: DropRemovedSyncEnv (project/service.go and
	// pkg/projects/env.go at Arcane v3.5.0, #5837) takes the key out of the
	// stored env_content when the last run wrote it with this value and the
	// project's .env no longer has it. applyProjectUpdate does the same in
	// the save of the .env itself.
	envContentNote = "Variables of the sync, KEY=VALUE lines as in a .env file, merged over the repository's .env beside the compose file on every deploy or bidirectional run (a key here wins). Since Arcane v3.5.0 a variable that a run wrote and somebody then deleted from the project's .env stays deleted, where an older Arcane writes it back: `project.update` takes it out of the sync at once, and after an edit of the file outside Arcane the next run does. A backup sync refuses it."
	// overrideNoteBase: validateComposeOverridePath and
	// walkAndParseSyncDirectory, projects.SelectSyncOverride at Arcane
	// v3.4.1 (#5350).
	overrideNoteBase = "Path of a compose override file from the repository root, .yml or .yaml, at most 512 characters, other than composePath, copied into the project and merged with the compose file. Empty detects compose.override.yaml (or .yml, or docker-compose.override.yml or .yaml) beside the compose file. With syncDirectory true on a project target it needs Arcane v3.4.0 or later (an older one refuses the pair with 400): the file chosen, which may be outside the compose file's directory, then takes the place of the standard override files there and counts against the maxSync limits. Refused by backup and bidirectional syncs."

	// commitMessageNote: the message Perform builds
	// (gitops/children/backup/service.go at Arcane v3.4.1, #5444). An agent
	// takes every request of its manager as its own user agent
	// (createAgentSudoUser, auth/handler.go).
	commitMessageNote = "Subject line of the commits Arcane pushes for a backup or bidirectional sync (Arcane v3.4.0 or later), at most 200 characters. {project} and {user} are replaced by the project's name and by who started the run, System for a scheduled one or one after a save. Empty uses Back up <project> from Arcane, with the user in parentheses when a user started the run. On a remote environment that user is always agent, the agent's own, not the person who started the run. The list of changed files follows in the body either way. A deploy sync refuses a value with 400."

	// driftNote describes GitOpsDrift: gitops/drift.go and project/drift.go
	// at Arcane v3.4.1 (#5389).
	driftNote = "drift (Arcane v3.4.0 or later, deploy and bidirectional syncs) compares the project or stack with what the last successful run delivered: checkedAt, status (in_sync, configuration, runtime, both, or unknown when there is no such run to compare with or the containers cannot be read), configuration (synced files missing, modified or unexpected, the .env at the project's root left out) and runtime (services with another image, missing, unexpected, not running or with another number of replicas)"

	scriptPathNote  = "Script run in a throwaway container before every deploy of the project, as a path relative to the project directory (the synced compose directory), at most 256 characters, not absolute and not escaping it. It is the container's command, so its shebang line picks the interpreter. Needs syncDirectory true, targetType project and a runner image. A failing script aborts the deploy."
	runnerImageNote = "Image of the container that runs the pre-deploy script. Default: the lifecycleDefaultRunnerImage setting (alpine:latest unless changed). Pulled when missing."
	envNote         = "Environment of the pre-deploy script, one KEY=VALUE per line as in a .env file. Blank lines and lines starting with # are ignored, and keys are letters, digits and underscores, not starting with a digit."
	extraMountsNote = "Host bind mounts added to the pre-deploy container, one per line as source:target or source:target:ro (rw is the default), both absolute paths. Blank lines and lines starting with # are ignored. The project directory is always mounted read-write at /workspace, the working directory."
	timeoutNote     = "Seconds the pre-deploy script may run before it is stopped and the deploy fails: at least 1 and at most the lifecycleMaxTimeoutSec setting (300 unless changed)."
	networkModeNote = "Docker network mode of the pre-deploy container: none (the default, no network), bridge, host or the name of a network."

	disabledRepoNote   = " A repository disabled with `git_repository.update` (enabled false) is refused with 400 repository is disabled."
	gitSyncTimeoutNote = "the gitSyncTimeout setting (300 seconds unless changed)"

	backupPathsRules = " Inside a listed directory .env files are skipped, so name an env file to back it up (.env.git and .env.global are refused). A bidirectional sync also refuses the Arcane-managed env files at the project root (.env, project.env) and paths the project does not have."
)

// overlay refines the generated declarations of the gitops domain: discovery
// hints, narrative, and handlers for actions with behavior of their own.
var overlay = toolutil.Overlay{
	ActionList: {
		Usage:          "The starting point for every syncId: returns a page of the environment's syncs (id, name, mode deploy, backup or bidirectional, repositoryId, branch, composePath, projectId, autoSync, syncInterval in minutes, lastSyncStatus) plus counts (totalSyncs, activeSyncs = autoSync on, successfulSyncs, deploySyncs, backupSyncs, bidirectionalSyncs). Since Arcane v3.4.0 each deploy or bidirectional item that has run carries drift, what its last drift check found (gitops.status with checkDrift=true checks again). search matches name, branch, composePath or backupDirectory. Filter with mode, projectId, repositoryId (from git_repository.list) or autoSync=true/false, and paginate with start and limit (default 20).",
		RelatedActions: []string{ActionGet, ActionStatus, ActionCreate, actionGitRepositoryList},
		Params: map[string]toolutil.ParamNote{
			"mode":         {Description: "Only syncs of this mode: deploy, backup or bidirectional. Several modes separated by commas match any of them.", Example: "backup"},
			"projectId":    {Description: "Only syncs linked to this project, ID from `project.list`. Several IDs separated by commas match any of them.", Example: exampleProjectID},
			"repositoryId": {Description: "Only syncs of this Git repository, ID from `git_repository.list`. Several IDs separated by commas match any of them.", Example: exampleRepositoryID},
		},
		Example:   map[string]any{"mode": "deploy", "repositoryId": exampleRepositoryID},
		NextSteps: []string{"Pass an item's id as syncId to `gitops.status` for its last run and a fresh drift check, or to `gitops.sync` to run it now."},
	},
	ActionGet: {
		Usage:          "syncId from gitops.list. Returns the full configuration: repository (with repositoryId), branch, composePath, composeOverridePath, envContent, targetType, projectId/projectName, mode, autoSync and syncInterval (minutes), syncDirectory, pullImageAfterSync, redeployAfterSync, redeployPolicy, the sync limits in force (the environment's gitSyncMax settings once saved, else the sync's own), pre-deploy hook fields and its last run (preDeployLastRunStatus, preDeployLastRunOutput), backup fields (backupDirectory, backupPaths, backupOnSave, commitMessage, backupState, lastBackupAt), the last run (lastSyncAt, lastSyncStatus, lastSyncError, lastSyncCommit, syncedFiles) and drift, what the last drift check found (Arcane v3.4.0 or later, see gitops.status). Use it to verify gitops.update.",
		RelatedActions: []string{ActionList, ActionStatus, ActionUpdate, "project.get"},
		Params: map[string]toolutil.ParamNote{
			"syncId": {Description: syncIDNote, Example: exampleSyncID},
		},
		Example:     map[string]any{"syncId": exampleSyncID},
		NoNextSteps: "The answer is the sync's whole configuration and last run, which is what the call asks for.",
	},
	ActionStatus: {
		Usage:          "syncId from gitops.list. A light check after gitops.sync or gitops.create: mode, autoSync, lastSyncStatus (success, failed, pending after a gitops.update of a deploy sync that has not run since, running while a backup runs, conflict when a backup or bidirectional run needs a resolution), lastSyncError, lastSyncCommit, lastSyncAt and nextSyncAt (only when autoSync is on and the sync has run). Backup and bidirectional syncs add backupState (never, pending, backing_up, backed_up, paused, failed, needs_attention), backupPending, backupFailureReason and lastBackupAt. " + driftNote + ". Arcane checks it after every run and before a scheduled run it skips, checkDrift=true checks it now, and nothing is corrected by itself. Deploying the project (project.deploy) or taking it down (project.lifecycle with action down) empties it until the next check. With redeployPolicy never only the files are compared.",
		RelatedActions: []string{ActionSync, ActionGet, ActionBackupPreview, "project.deploy"},
		Params: map[string]toolutil.ParamNote{
			"syncId":     {Description: syncIDNote, Example: exampleSyncID},
			"checkDrift": {Description: "Compare the project's files and containers (or the stack's services) with the last successful run now, store the result and return it in drift. Default false: drift is what the last check found. Ignored on a backup sync, which has none. Needs Arcane v3.4.0 or later.", Example: true},
		},
		Example: map[string]any{"syncId": exampleSyncID, "checkDrift": true},
		NextSteps: []string{
			"When drift.status is configuration or both, `gitops.sync` writes the repository's files back (a bidirectional sync commits the project's edits instead).",
			"When drift.status is runtime on a project, `project.deploy` with action up brings the containers back to the synced files, and so does `gitops.sync` when redeployPolicy is always.",
			"When drift.status is runtime on a swarm_stack sync, `gitops.sync` deploys its stack again, whatever its redeployPolicy.",
			"When lastSyncStatus is failed, fix the cause in lastSyncError (a wrong branch or composePath with `gitops.update`) and run `gitops.sync` again.",
			"When backupState is needs_attention, `gitops.backup_preview` lists the conflicting files and `gitops.backup_resolve_conflict` settles them.",
		},
	},
	ActionCreate: {
		Usage:           "repositoryId from git_repository.list, branch from git_repository.branches. The sync is created and its first run happens at once. The answer is the sync after that run, which may have failed (see lastSyncStatus and lastSyncError). mode deploy (the default) needs composePath and creates the project (projectName, default the sync name), started only when redeployAfterSync is true or redeployPolicy is always. With projectId a deploy sync adopts that existing project instead: its first run writes the repository's files over the project's and redeploys it if it is running, so a call with projectId needs confirmation. mode backup (gitops:backup) commits an existing project's files (projectId, backupDirectory, optional backupPaths) to the repository. mode bidirectional (gitops:bidirectional) does both on every run, with backupDirectory as the project's folder in the repository: it pulls the repository's changes into the project, then commits the project's. Without projectId its first run creates the project from backupDirectory but records no baseline, so run gitops.sync once more before editing either side or the first edit reads as a conflict. With projectId (any mode) a project outside every configured projects directory is refused with 400. Backup and bidirectional syncs default autoSync to true and syncInterval to 5. A repository disabled with git_repository.update (enabled false) is refused with 400 repository is disabled, and scheduled runs of its syncs are skipped. Explicit 0 limits and backupOnSave false are stored as sent, but a saved gitSyncMax setting of the environment overrides the limits. A remote environment needs the repository first: the manager pushes it there when it is saved, and environment.sync pushes it again.",
		RelatedActions:  []string{actionGitRepositoryList, "git_repository.branches", ActionSync, ActionStatus, "environment.sync"},
		Destructive:     new(true),
		DestructiveWhen: []toolutil.DestructiveCondition{{Param: "projectId", Present: true}},
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "A deploy sync adopting projectId writes the repository's files over that project's at once and redeploys it when it is running. A backup sync of it only commits its files to the repository, and a bidirectional one also pulls the repository files the project lacks.",
			// Which files are written over the project's, and which way.
			Values: []string{"mode", "repositoryId", "branch"},
		},
		Params: map[string]toolutil.ParamNote{
			"name":                 {Description: "Display name of the sync, also the default projectName of a deploy sync. A swarm_stack target needs a name Swarm accepts as a stack name.", Example: exampleSyncName},
			"repositoryId":         {Description: "ID of the Git repository to deploy from or back up to, from `git_repository.list` or `git_repository.create`. An unknown ID fails the call." + disabledRepoNote, Example: exampleRepositoryID},
			"branch":               {Description: "Branch to deploy from or back up to, from `git_repository.branches`.", Example: exampleBranch},
			"composePath":          {Description: "Path of the compose file from the repository root, such as stack/compose.yaml (`git_repository.browse_files` lists the tree), not escaping the repository. Required in deploy mode. Backup and bidirectional syncs set it themselves to backupDirectory joined with the compose file's name: the project's, or for a bidirectional sync without projectId the file name of the value sent (default compose.yaml).", Example: exampleComposePath},
			"composeOverridePath":  {Description: overrideNoteBase, Example: exampleOverridePath},
			"envContent":           {Description: envContentNote, Example: exampleEnvContent},
			"mode":                 {Description: "deploy (the default) pulls the repository into a project. backup commits an existing project's files to the repository and needs gitops:backup, projectId and backupDirectory. bidirectional does both on every run and needs gitops:bidirectional and backupDirectory. No other value is accepted.", Example: "deploy"},
			"projectId":            {Description: "ID of an existing project, from `project.list`. Required in backup mode: the project to back up, which must not be deployed from Git or backed up already. Optional in deploy and bidirectional mode, where the sync adopts that project (and its name) instead of creating one, not with targetType swarm_stack. A project outside every configured projects directory is refused with 400. Sending it makes the call need confirmation.", Example: exampleProjectID},
			"backupDirectory":      {Description: "Directory of the repository that holds the project's files, relative to its root, such as backups/web. Required in backup and bidirectional mode, refused in deploy mode. Not the root, not absolute, no .. or .git segment, and not overlapping another backup's directory on the same repository and branch. It cannot be changed later.", Example: exampleBackupDir},
			"backupPaths":          {Description: "Files and directories of the project to back up, relative to the project directory. The compose file and its overrides are always included." + backupPathsRules + " Backup and bidirectional mode only, and a bidirectional sync without projectId refuses it."},
			"backupOnSave":         {Description: "Run the sync about 10 seconds after the project's files are saved in Arcane. Default true. Backup and bidirectional mode only, a deploy sync refuses it."},
			"commitMessage":        {Description: commitMessageNote, Example: exampleCommitMessage},
			"targetType":           {Description: "What a deploy sync deploys: swarm_stack deploys the compose file as a Swarm stack named projectName (no pre-deploy script, no projectId), project or none a project. Backup and bidirectional syncs take only project.", Example: "project"},
			"projectName":          {Description: "Name of the project, or Swarm stack, the first run creates. Defaults to the sync name. In backup mode, and when projectId adopts a project, that project's name is used instead.", Example: exampleSyncName},
			"autoSync":             {Description: "Run the sync on a schedule every syncInterval minutes. A scheduled run of a deploy sync whose last run succeeded is skipped while the branch head is still that run's commit (backup and bidirectional syncs run every time). Default false for a deploy sync, true for a backup or bidirectional sync. The first run happens at creation either way."},
			"syncInterval":         {Description: "Minutes between scheduled runs while autoSync is on. Default 60 for a deploy sync, 5 for a backup or bidirectional sync. Values under 1 run every minute.", Example: 60},
			"syncDirectory":        {Description: syncDirectoryNote + defaultFalseNote + backupRefusesTrueNote},
			"pullImageAfterSync":   {Description: pullImageNote + defaultFalseNote + backupRefusesTrueNote},
			"redeployAfterSync":    {Description: redeployNote + defaultFalseNote + backupRefusesTrueNote},
			"redeployPolicy":       {Description: redeployPolicyNote, Example: "never"},
			"maxSyncFiles":         {Description: maxFilesNote + " Default: the gitSyncMaxFiles setting (500 unless changed)."},
			"maxSyncTotalSize":     {Description: maxTotalSizeNote + " Default: the gitSyncMaxTotalSizeMb setting in bytes (50 MiB unless changed)."},
			"maxSyncBinarySize":    {Description: maxBinarySizeNote + " Default: the gitSyncMaxBinarySizeMb setting in bytes (10 MiB unless changed)." + " A bidirectional sync takes 0 even when the field is left out."},
			"preDeployScriptPath":  {Description: scriptPathNote + lifecycleGate, Example: exampleScriptPath},
			"preDeployRunnerImage": {Description: runnerImageNote + lifecycleGate, Example: exampleRunnerImage},
			"preDeployEnv":         {Description: envNote + lifecycleGate, Example: examplePreDeployEnv},
			"preDeployExtraMounts": {Description: extraMountsNote + lifecycleGate, Example: exampleExtraMount},
			"preDeployTimeoutSec":  {Description: timeoutNote + " Default 60." + lifecycleGate, Example: 120},
			"preDeployNetworkMode": {Description: networkModeNote + lifecycleGate, Example: "bridge"},
		},
		Example: map[string]any{
			"name": exampleSyncName, "repositoryId": exampleRepositoryID, "branch": exampleBranch,
			"composePath": exampleComposePath, "syncDirectory": true, "autoSync": true, "syncInterval": 15,
		},
		NextSteps: []string{
			"The answer's id is the syncId of the other gitops actions. The first run already happened: `gitops.status` shows whether it succeeded and why not.",
			"A new deploy project is not started unless redeployAfterSync was true or redeployPolicy always: start it with `project.deploy` with action up (projectId in the answer).",
		},
	},
	ActionImport: {
		Usage:          "Creates syncs in bulk. Each item names its repository by git_repository name (gitRepo), not by URL or ID. Returns successCount, failedCount and errors (one message per failed item). The body is the array of items (syncName, gitRepo, branch, dockerComposePath, autoSync, syncInterval required). Every item becomes a deploy-mode project sync and runs its first sync at once, like gitops.create without projectId. An item counts as a success even when that first sync fails, so check lastSyncStatus with gitops.list or gitops.status. Items cannot set envContent, composeOverridePath or targetType: change those with gitops.update.",
		RelatedActions: []string{actionGitRepositoryList, ActionList, ActionCreate, ActionStatus},
		Params: map[string]toolutil.ParamNote{
			"body":                        {Description: "The syncs to create, one object per sync. Each becomes a deploy-mode project sync made as `gitops.create` would, with its first run at once. An item that fails is reported in errors without stopping the others, but a pre-deploy field without the gitops:lifecycle permission refuses the whole import."},
			"body[].syncName":             {Description: "Display name of the new sync, also the default projectName.", Example: exampleSyncName},
			"body[].gitRepo":              {Description: "Exact name of a Git repository already in Arcane (the name field of `git_repository.list`), not its URL or ID. An unknown name, or a disabled repository, fails that item only.", Example: exampleRepoName},
			"body[].branch":               {Description: "Branch to deploy from, from `git_repository.branches`.", Example: exampleBranch},
			"body[].dockerComposePath":    {Description: "Path of the compose file from the repository root, such as stack/compose.yaml.", Example: exampleComposePath},
			"body[].projectName":          {Description: "Name of the project the first run creates. Defaults to syncName.", Example: exampleSyncName},
			"body[].autoSync":             {Description: "Run the sync on a schedule every syncInterval minutes. The first run happens at import either way."},
			"body[].syncInterval":         {Description: "Minutes between scheduled runs while autoSync is on. Values under 1 run every minute.", Example: 60},
			"body[].syncDirectory":        {Description: syncDirectoryNote + defaultFalseNote},
			"body[].pullImageAfterSync":   {Description: pullImageNote + defaultFalseNote},
			"body[].redeployAfterSync":    {Description: redeployNote + defaultFalseNote},
			"body[].redeployPolicy":       {Description: redeployPolicyNote, Example: "always"},
			"body[].maxSyncFiles":         {Description: maxFilesNote + " Default: the gitSyncMaxFiles setting (500 unless changed)."},
			"body[].maxSyncTotalSize":     {Description: maxTotalSizeNote + " Default: the gitSyncMaxTotalSizeMb setting in bytes (50 MiB unless changed)."},
			"body[].maxSyncBinarySize":    {Description: maxBinarySizeNote + " Default: the gitSyncMaxBinarySizeMb setting in bytes (10 MiB unless changed)."},
			"body[].preDeployScriptPath":  {Description: scriptPathNote + lifecycleGateImport, Example: exampleScriptPath},
			"body[].preDeployRunnerImage": {Description: runnerImageNote + lifecycleGateImport, Example: exampleRunnerImage},
			"body[].preDeployEnv":         {Description: envNote + lifecycleGateImport, Example: examplePreDeployEnv},
			"body[].preDeployExtraMounts": {Description: extraMountsNote + lifecycleGateImport, Example: exampleExtraMount},
			"body[].preDeployTimeoutSec":  {Description: timeoutNote + " Default 60." + lifecycleGateImport, Example: 120},
			"body[].preDeployNetworkMode": {Description: networkModeNote + lifecycleGateImport, Example: "bridge"},
		},
		Example: map[string]any{"body": []any{map[string]any{
			"syncName": exampleSyncName, "gitRepo": exampleRepoName, "branch": exampleBranch,
			"dockerComposePath": exampleComposePath, "autoSync": true, "syncInterval": 60,
		}}},
		NextSteps: []string{"Every imported sync already ran once, and a failed first run still counts as a success: find the new syncs with `gitops.list` and check each lastSyncStatus with `gitops.status`."},
	},
	ActionUpdate: {
		Usage:          "syncId from gitops.list. Only the fields sent change (the rest keep their value). mode, backupDirectory and projectId are ignored. Deploy syncs reject backupPaths, backupOnSave and a commitMessage. Backup syncs reject composePath, composeOverridePath, envContent, projectName, a targetType other than project and deploy options such as syncDirectory=true or redeployAfterSync=true. Bidirectional syncs reject a different composePath or projectName, a targetType other than project, a composeOverridePath and a maxSyncBinarySize other than 0. A change to a deploy sync waits for a running run to end and sets lastSyncStatus to pending. Changing branch, composePath or envContent does not sync by itself (run gitops.sync), but turning autoSync on runs one at once. Pre-deploy hook fields need gitops:lifecycle and the lifecycleEnabled setting, editing a backup sync needs gitops:backup and a bidirectional one gitops:bidirectional.",
		RelatedActions: []string{ActionGet, ActionSync, ActionList},
		Params: map[string]toolutil.ParamNote{
			"syncId":               {Description: syncIDNote, Example: exampleSyncID},
			"name":                 {Description: "New display name of the sync. The project keeps its own name.", Example: exampleSyncName},
			"repositoryId":         {Description: "ID of another Git repository, from `git_repository.list`. On a backup or bidirectional sync its backupDirectory must not overlap another backup on that repository and branch, and the last-backup baseline is reset.", Example: exampleRepositoryID},
			"branch":               {Description: "New branch, from `git_repository.branches`. It takes effect at the next run (`gitops.sync` runs one now). On a backup or bidirectional sync the same overlap check and baseline reset as for repositoryId apply.", Example: exampleBranch},
			"composePath":          {Description: "New path of the compose file from the repository root, such as stack/compose.yaml. It takes effect at the next run. A backup sync refuses it, and a bidirectional one any value other than its own.", Example: exampleComposePath},
			"composeOverridePath":  {Description: overrideNoteBase + " Empty goes back to detecting it.", Example: exampleOverridePath},
			"envContent":           {Description: envContentNote + " Empty clears them, and the next run removes them from the project.", Example: exampleEnvContent},
			"targetType":           {Description: "What the sync deploys: swarm_stack deploys the compose file as a Swarm stack named projectName (no pre-deploy script), project a project. Backup and bidirectional syncs take only project.", Example: "project"},
			"projectName":          {Description: "Name used when the sync creates its project, and the stack name of a swarm_stack sync. A backup sync refuses it, and a bidirectional one any value other than its own.", Example: exampleSyncName},
			"projectId":            {Description: "Ignored on update: a sync stays linked to its project (from `project.list`). To link another project, delete the sync and create a new one."},
			"mode":                 {Description: "Ignored on update: a sync keeps the mode it was created with. To change it, delete the sync and create a new one."},
			"backupDirectory":      {Description: "Ignored on update: a backup or bidirectional sync keeps the directory it was created with."},
			"backupPaths":          {Description: "Replaces the project files and directories to back up, relative to the project directory. An empty list keeps only the compose files, which are always included." + backupPathsRules + " A deploy sync refuses it."},
			"backupOnSave":         {Description: "Run the sync about 10 seconds after the project's files are saved in Arcane. A deploy sync refuses it."},
			"commitMessage":        {Description: commitMessageNote + " An empty string goes back to that default, leaving it out keeps the stored one.", Example: exampleCommitMessage},
			"autoSync":             {Description: "Turn scheduled runs every syncInterval minutes on or off. Turning it on from off queues a run at once."},
			"syncInterval":         {Description: "Minutes between scheduled runs while autoSync is on. Values under 1 run every minute.", Example: 30},
			"syncDirectory":        {Description: syncDirectoryNote + backupRefusesTrueNote},
			"pullImageAfterSync":   {Description: pullImageNote + backupRefusesTrueNote},
			"redeployAfterSync":    {Description: redeployNote + backupRefusesTrueNote},
			"redeployPolicy":       {Description: redeployPolicyNote + " Left out it keeps its value, and redeployAfterSync false sent alone sets running (never stays never).", Example: "running"},
			"maxSyncFiles":         {Description: maxFilesNote},
			"maxSyncTotalSize":     {Description: maxTotalSizeNote},
			"maxSyncBinarySize":    {Description: maxBinarySizeNote},
			"preDeployScriptPath":  {Description: scriptPathNote + " Empty removes the hook." + lifecycleGate, Example: exampleScriptPath},
			"preDeployRunnerImage": {Description: runnerImageNote + " Empty falls back to that setting." + lifecycleGate, Example: exampleRunnerImage},
			"preDeployEnv":         {Description: envNote + " Empty clears it." + lifecycleGate, Example: examplePreDeployEnv},
			"preDeployExtraMounts": {Description: extraMountsNote + " Empty clears them." + lifecycleGate, Example: exampleExtraMount},
			"preDeployTimeoutSec":  {Description: timeoutNote + lifecycleGate, Example: 120},
			"preDeployNetworkMode": {Description: networkModeNote + " Empty resets it to none." + lifecycleGate, Example: "bridge"},
		},
		Example:   map[string]any{"syncId": exampleSyncID, "branch": "release", "syncInterval": 30},
		NextSteps: []string{"A new branch, composePath, envContent or repository takes effect at the next run: `gitops.sync` applies it now."},
	},
	ActionDelete: {
		Usage:          "syncId from gitops.list. Stops the scheduled sync and any pending backup and unlinks the project, which stays in place with its containers and files (and becomes editable again). Nothing is removed from the repository. A swarm_stack sync's stack keeps running unless removeStack is true. Remove a project with project.destroy if it is no longer wanted. A backup sync needs gitops:backup, a bidirectional one gitops:bidirectional.",
		RelatedActions: []string{ActionList, "project.destroy", "swarm_stack.delete"},
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "removeStack also removes the Swarm stack the sync deployed, with its services.",
			When: []toolutil.DestructiveCondition{{Param: "removeStack", Values: []any{true}, Default: false}},
		},
		Params: map[string]toolutil.ParamNote{
			"syncId":      {Description: syncIDNote, Example: exampleSyncID},
			"removeStack": {Description: "Also remove the Swarm stack (named projectName) that a swarm_stack sync deployed, which needs the swarm-stacks:delete permission. A stack already gone is ignored, and so is the flag on a project sync. Default false: the stack keeps running."},
		},
		Example:     map[string]any{"syncId": exampleSyncID},
		NoNextSteps: "The answer is only a confirmation message. The project stays as it was, and removing it is a separate decision the usage already names.",
	},
	ActionSync: {
		Usage:          "Runs a sync now, whatever autoSync says. syncId from gitops.list. A deploy sync clones the branch and writes its compose file (with the .env, override and envContent, or with syncDirectory the whole directory) into the project. When the files changed it redeploys the project (rebuilding the images of services with a build section first, like project.deploy (action redeploy) with build=true) as the sync's redeployPolicy says: running (the default) while it is running, always also when stopped (as redeployAfterSync, the only switch before Arcane v3.3.0), never not at all. Otherwise it only pulls images when pullImageAfterSync is set, so a stopped project needs project.deploy (action up). Since Arcane v3.4.0 always also redeploys when nothing changed on a run by this action or a webhook (by job.run only on the local environment), so this call on such a sync deploys the project every time, which starts a stopped one. A swarm_stack target redeploys its stack on every run. With changedFilesOnly=true (Arcane v3.4.0 or later) a deploy sync whose files did not change in the new commits answers skipped true and touches nothing. A backup sync commits the project's changed files to backupDirectory. A bidirectional sync pulls the repository's changes into the project, then commits the project's. When a bidirectional run with a baseline pushes project edits, it also redeploys the project as its redeployPolicy says (message Sync completed but redeploy failed when that fails). It waits up to " + gitSyncTimeoutNote + " for another run of the same sync to end. The clone and the file sync have that time too, and a project's redeploy after them has no limit of its own. A scheduled run of a deploy sync is skipped while the branch head is still the commit of its last successful run and no redeploy is pending, while this call skips only with changedFilesOnly. Every run but a backup ends with a drift check that gitops.status shows. A sync whose repository was disabled with git_repository.update (enabled false) is refused with 400 repository is disabled, and its scheduled runs are skipped. A run that would write to an archived project fails (project.lifecycle unarchive first), but an Arcane older than v3.5.0 still writes one whose sync has syncDirectory. Returns success, message and, for a skipped run, skipped. A failed run returns an error naming the cause (409 when a backup or bidirectional run meets a conflict, and since Arcane v3.5.0 when the sync's envContent changed during the run, which calling again settles), also kept in gitops.status lastSyncError.",
		RelatedActions: []string{ActionList, ActionStatus, ActionBackupPreview, "project.deploy"},
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "A deploy run writes the branch's files over the project's and redeploys it as its redeployPolicy says (by default when the files changed and it is running, with always even when stopped and, since Arcane v3.4.0, even when nothing changed, with never not at all), a backup run pushes a commit to the repository, and a bidirectional run does both.",
		},
		Params: map[string]toolutil.ParamNote{
			"syncId": {Description: syncIDNote, Example: exampleSyncID},
			// changedFilesOnly: unaffected (gitops/children/sync/revision.go)
			// at Arcane v3.4.1 (#5389).
			"changedFilesOnly": {Description: "Skip the run of a deploy sync when the commits since its last successful run touch none of its files: the compose file, its override and .env, or anything in the compose file's directory when syncDirectory is on. The answer then has skipped true and message No managed files changed, and neither the project nor lastSyncCommit changes, whatever redeployPolicy says. The run goes ahead when the last one failed, a redeploy or a `gitops.update` is pending, or the last synced commit is not among the branch's newest 32. Default false. Ignored by backup and bidirectional syncs and by an Arcane older than v3.4.0.", Example: true},
		},
		Example: map[string]any{"syncId": exampleSyncID},
		NextSteps: []string{
			"To see whether the project now matches the repository, read drift in `gitops.status`.",
			"When the call fails, `gitops.status` keeps the cause in lastSyncError, and a conflict of a backup or bidirectional sync is settled with `gitops.backup_resolve_conflict`.",
			"A stopped deploy project stays stopped unless redeployPolicy is always (or redeployAfterSync is set): start it with `project.deploy` with action up.",
		},
	},
	ActionBrowseFiles: {
		Usage:          "syncId from gitops.list. Clones the sync's branch head and lists one directory level (name, path, type file or directory, size). path is relative to the repository root, not to composePath, and defaults to the root. Use it to find the composePath for gitops.update. git_repository.browse_files does the same for any branch before a sync exists.",
		RelatedActions: []string{ActionList, ActionUpdate, "git_repository.browse_files"},
		Params: map[string]toolutil.ParamNote{
			"syncId": {Description: syncIDNote, Example: exampleSyncID},
			"path":   {Description: "Directory to list, relative to the repository root (not to composePath), such as stack. Empty lists the root, and a file's path fails.", Example: "stack"},
		},
		Example:   map[string]any{"syncId": exampleSyncID, "path": "stack"},
		NextSteps: []string{"Pass a directory's path back as path to go one level down, or a compose file's path as composePath to `gitops.update`."},
	},
	ActionBackupPreview: {
		Usage:          "Backup and bidirectional syncs only (a deploy sync gives 400). syncId from gitops.list. Needs gitops:backup or gitops:bidirectional by mode. Compares the project's files with the branch without changing anything. A backup sync answers state clean, changes, conflict (files edited in the repository since the last backup, listed in conflicts) or destination_occupied (backupDirectory already holds files Arcane did not write). A bidirectional sync answers clean, changes (on either side) or conflict (a file changed on both sides since the last run, or a repository file whose path a project file blocks). changes lists each differing path with added, modified or removed, files the project files in scope (.env files found inside a selected directory are skipped, but one listed by name in backupPaths is included), remoteCommit the branch head. A bidirectional sync created without projectId answers 404 until its first run has created the project.",
		RelatedActions: []string{ActionSync, ActionBackupResolveConflict, ActionBackupHistory},
		Params: map[string]toolutil.ParamNote{
			"syncId": {Description: backupSyncIDNote, Example: exampleSyncID},
		},
		Example: map[string]any{"syncId": exampleSyncID},
		NextSteps: []string{
			"With state changes, `gitops.sync` applies them.",
			"With state conflict or destination_occupied, `gitops.backup_resolve_conflict` settles it: strategy use_arcane keeps Arcane's files, use_repository (bidirectional only) the repository's.",
		},
	},
	ActionBackupHistory: {
		Usage:          "Backup and bidirectional syncs only. syncId from gitops.list with mode backup or bidirectional. Needs gitops:backup or gitops:bidirectional by mode. Returns entries, newest first, of the commits on the branch that touched backupDirectory, by Arcane or anyone else (commit, author, message, date, files relative to backupDirectory). limit defaults to 20, max 200. A branch that does not exist yet gives no entries. Pass an entry's commit to gitops.backup_revision for its diffs.",
		RelatedActions: []string{ActionBackupRevision, ActionBackupPreview, ActionList},
		Params: map[string]toolutil.ParamNote{
			"syncId": {Description: backupSyncIDNote, Example: exampleSyncID},
			"limit":  {Description: "Most revisions to return, newest first. Default 20, values over 200 are cut to 200, and 0 or less means 20.", Example: 20},
		},
		Example:   map[string]any{"syncId": exampleSyncID, "limit": 10},
		NextSteps: []string{"Pass an entry's commit to `gitops.backup_revision` for its per-file diffs."},
	},
	ActionBackupRevision: {
		Usage:          "Backup and bidirectional syncs only. syncId from gitops.list with mode backup or bidirectional, commit (hex hash) from gitops.backup_history. Needs gitops:backup or gitops:bidirectional by mode. Returns entry (commit, author, message, date, files) and diffs with one unified patch per file inside backupDirectory, paths relative to it. An unknown commit gives 404.",
		RelatedActions: []string{ActionBackupHistory},
		Params: map[string]toolutil.ParamNote{
			"syncId": {Description: backupSyncIDNote, Example: exampleSyncID},
			"commit": {Description: "Hash of a revision, the commit field of an entry of `gitops.backup_history`: 7 to 64 hexadecimal characters, else 400.", Example: exampleCommit},
		},
		Example:     map[string]any{"syncId": exampleSyncID, "commit": exampleCommit},
		NoNextSteps: "The answer is the revision with its per-file diffs, the end of a history lookup.",
	},
	ActionBackupResolveConflict: {
		Usage:          "Backup and bidirectional syncs only (a deploy sync gives 400). Runs the sync now with one side winning every conflicting file. strategy use_arcane commits Arcane's files over the repository's copies in backupDirectory (a backup sync also removes files of earlier backups Arcane no longer has, and files Arcane never backed up stay). strategy use_repository, bidirectional syncs only, writes the repository's versions over the project's files and then commits the rest. Check gitops.backup_preview (state conflict or destination_occupied) first. Needs gitops:read, plus gitops:backup on a backup sync, or gitops:bidirectional and gitops:sync on a bidirectional one. A disabled repository is refused with 400 as for gitops.sync. Returns success and message like gitops.sync.",
		RelatedActions: []string{ActionBackupPreview, ActionStatus, ActionBackupHistory},
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "use_arcane commits Arcane's files over the repository's copies, and use_repository writes the repository's files over the project's in Arcane.",
		},
		Params: map[string]toolutil.ParamNote{
			"syncId":   {Description: backupSyncIDNote, Example: exampleSyncID},
			"strategy": {Description: "Which side wins each conflicting file. use_arcane writes Arcane's files over the repository's copies in backupDirectory, for a preview state of conflict or destination_occupied alike. use_repository writes the repository's versions over the project's files and needs a bidirectional sync (a backup sync refuses it with 400).", Example: "use_arcane"},
		},
		Example:   map[string]any{"syncId": exampleSyncID, "strategy": "use_arcane"},
		NextSteps: []string{"When success is false or the call fails, `gitops.status` shows the cause in lastSyncError and backupFailureReason."},
	},
}

// Specs returns the gitops domain's catalog actions.
func Specs() []toolutil.ActionSpec {
	return overlay.MustApply(generatedSpecs())
}
