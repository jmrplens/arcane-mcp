// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package swarmstack

import "github.com/jmrplens/arcane-mcp/v3/internal/toolutil"

// Example values the examples share, in the shapes Arcane v3.2.1 accepts
// (types/swarm.go SwarmStackDeployRequest, SwarmSyncFile): a stack name
// matching ^[a-z0-9][a-z0-9_-]*$ (backend/pkg/swarm/namespace.go
// ValidateStackName), Compose YAML with a ${VAR} the .env content fills, and
// an extra file whose content is standard base64 (a Go []byte in JSON), here
// "greeting=hello" and a newline.
const (
	exampleStackName       = "shop"
	exampleComposeContent  = "services:\n  web:\n    image: nginx:${NGINX_TAG}\n    ports:\n      - \"8080:80\"\n    deploy:\n      replicas: 2\n    configs:\n      - source: appconf\n        target: /etc/app.conf\nconfigs:\n  appconf:\n    file: ./app.conf\n"
	exampleRenderContent   = "services:\n  web:\n    image: nginx:${NGINX_TAG}\n    ports:\n      - \"8080:80\"\n    deploy:\n      replicas: 2\n"
	exampleOverrideContent = "services:\n  web:\n    deploy:\n      replicas: 3\n"
	exampleEnvContent      = "NGINX_TAG=1.27-alpine\n"
	exampleFilePath        = "app.conf"
	exampleFileContent     = "Z3JlZXRpbmc9aGVsbG8K"
)

// Notes shared by several actions. Each claim is read from Arcane v3.2.1:
// backend/internal/swarm/children/stacks/service.go (the stack service),
// backend/pkg/swarm (deploy, render, cleanup, namespace) and
// backend/internal/swarm/service.go (the task and service pagination).
const (
	searchStacksNote   = "Case-insensitive substring matched against the stack name and namespace (the same value)."
	sortStacksNote     = "Field to sort by: name (the default, also used for an unknown key), services, created or updated (Arcane v3.5.0 also takes createdAt and updatedAt for the last two)."
	searchServicesNote = "Case-insensitive substring matched against each service's name, image, id, stackName, mode, networks and nodes."
	sortServicesNote   = "Field to sort by: name (the default, also used for an unknown key), image, mode, replicas, created, updated or, since Arcane v3.5.0, stackName."
	searchTasksNote    = "Case-insensitive substring matched against each task's name, serviceName, nodeName, id and currentState."
	sortTasksNote      = "Field to sort by: service (the default, also used for an unknown key), node, state (currentState), created or updated. Since Arcane v3.5.0 also name, desiredState, and nodeName and currentState, which sort as node and state do."

	nameRulesNote = "Lowercase letters, digits, hyphens and underscores, starting with a letter or digit."

	composeNote  = "Docker Compose YAML of the stack, required and not blank. ${VAR} references are interpolated from envContent (and since Arcane v3.3.0 the global variables). Relative paths (a config or secret file: ./app.conf) resolve against the stack's saved source directory."
	overrideNote = "Optional Compose YAML merged on top of composeContent, like a compose.override.yaml file. Saved as the stack's compose.override.yaml: left empty, a previously saved override is deleted."
	envNote      = "Optional .env content (KEY=value lines) used to interpolate ${VAR} in composeContent and overrideContent. Saved as the stack's .env: left empty, a previously saved .env is deleted. Since Arcane v3.3.0 the global variables (`variable.list`) are read first, as for a project, and the injected ones also reach every service's environment, and a COMPOSE_FILE line here selects the compose files among the stack's files as it does for a project."
	filesNote    = "Extra files the compose refers to (config or secret files, env_file), written into the stack's saved source directory, which they replace: an extra file saved before and missing here is deleted. A file at compose.yaml is ignored. A file at .env or compose.override.yaml is not saved as an extra file, but its content is used as envContent or overrideContent when that one is empty."
	filePathNote = "Path of the file relative to the stack's source directory, as the compose refers to it (./app.conf is app.conf). Subdirectories are created."
	fileBodyNote = "Content of the file, standard base64 encoded."

	sourceComposeNote  = "Docker Compose YAML to save as the stack's compose.yaml. Left out, the saved one is kept. It must not end up blank: a stack with no saved source needs it (400 without it)."
	sourceOverrideNote = "Compose YAML to save as the stack's compose.override.yaml, merged on top of composeContent. Left out, the saved one is kept. An empty string deletes it."
	sourceEnvNote      = "Content to save as the stack's .env (KEY=value lines), used to interpolate ${VAR} in composeContent and overrideContent. Left out, the saved one is kept. An empty string deletes it."
	sourceFilesNote    = "Extra files of the stack (config or secret files, env_file). Left out, the saved ones are kept. Passed, they replace the saved extra files: a file saved before and missing here is deleted, and an empty list (or null) deletes them all. Start from the files of `swarm_stack.source_get`. A file at compose.yaml is ignored, and one at .env or compose.override.yaml fills envContent or overrideContent when that one ends up empty."

	renderComposeNote  = "Docker Compose YAML to validate and render, required and not blank. ${VAR} references are interpolated from envContent (and since Arcane v3.3.0 the global variables). Relative paths resolve against the stack's saved source directory, so file-based configs and secrets render only once the stack has been deployed with its files."
	renderOverrideNote = "Optional Compose YAML merged on top of composeContent, like a compose.override.yaml file. Nothing is saved."
	renderEnvNote      = "Optional .env content (KEY=value lines) used to interpolate ${VAR} in composeContent and overrideContent. Nothing is saved."

	// platformsNote is the behavior Arcane v3.3.0 fixed (getarcaneapp/arcane
	// #5214, backend/pkg/swarm/deploy.go preserveExistingResolvedImage:288
	// at v3.3.1 keeps the existing Placement.Platforms with the digest):
	// before it, an update that keeps a service's pinned digest without
	// asking the registry built the spec without the platforms Docker set
	// when it resolved the image (v3.2.0 and v3.2.1 read the same).
	platformsNote = "Since Arcane v3.3.0 an update that keeps a service's pinned digest also keeps the platform constraints Docker set when it resolved the image (spec.TaskTemplate.Placement.Platforms in `swarm_service.get`). An older Arcane drops them, so on a cluster of mixed architectures a task may be placed on a node that cannot run the image. " + placementCrashNote

	// placementCrashNote is what that drop does to a service whose compose
	// sets no placement: the update carries no Placement at all, and when
	// that is the service's only change from its running task, the Swarm
	// manager's dockerd panics (swarmkit manager/orchestrator/task.go
	// nodeMatches dereferences the nil Placement, in v2.0.0 and in the
	// docker:28-dind of the e2e estate, whose Swarm daemon it crashed).
	placementCrashNote = "Worse, on such an Arcane, for a service whose compose sets no deploy.placement and that is otherwise unchanged, the update crashes the Swarm manager's Docker daemon (seen with Docker 28: dockerd panics in swarmkit's nodeMatches and exits): there, give every service a placement constraint, or redeploy with resolveImage always."
)

// overlay refines the generated declarations of the swarm_stack domain: discovery
// hints, narrative, and handlers for actions with behavior of their own.
var overlay = toolutil.Overlay{
	ActionList: {
		Usage: "The starting point for every stack name: returns a page of stacks (id and name, namespace, services count, hasSource, clusterId, createdAt, updatedAt) built from the com.docker.stack.namespace label of the Swarm services, plus stacks Arcane only has a saved source for (services 0, for example after swarm_stack.down). hasSource is true when Arcane keeps the stack's source, which swarm_stack.source_get, swarm_stack.up and swarm_stack.down need. " +
			"search matches the name. Sort by name, services, created or updated. Paginate with start and limit (default 20). Swarm manager only: 409 outside a swarm, 403 on a worker.",
		Aliases:        []string{"docker stack ls"},
		RelatedActions: []string{ActionGet, ActionServices, ActionDeploy, "swarm_service.list"},
		Params: map[string]toolutil.ParamNote{
			"search": {Description: searchStacksNote},
			"sort":   {Description: sortStacksNote},
		},
		Example:   map[string]any{"search": exampleStackName},
		NextSteps: []string{"A stack listed with services 0 exists only as a saved source (brought down, or on an Arcane older than v3.5.0 a deploy that failed): read it with `swarm_stack.source_get`, start it again with `swarm_stack.up`, or fix and redeploy it with `swarm_stack.source_update`."},
	},
	ActionGet: {
		Usage: "name from swarm_stack.list. Returns only name, namespace, services count, createdAt and updatedAt (404 if the stack has neither services nor a saved source, services 0 when only the source is left). " +
			"Use swarm_stack.services, swarm_stack.tasks and swarm_stack.source_get for the details. Swarm manager only.",
		RelatedActions: []string{ActionList, ActionServices, ActionTasks, ActionSourceGet},
		Params: map[string]toolutil.ParamNote{
			"name": {Description: "Name of the stack (its com.docker.stack.namespace label), from `swarm_stack.list`. Matched exactly.", Example: exampleStackName},
		},
		Example:   map[string]any{"name": exampleStackName},
		NextSteps: []string{"When services is 0 the stack exists only as a saved source: read it with `swarm_stack.source_get`, or start it again with `swarm_stack.up`."},
	},
	ActionDeploy: {
		Usage: "Creates a stack, or updates it when name already exists, from composeContent (optional envContent, overrideContent). Like docker stack deploy, services start in the background, so check swarm_stack.services or swarm_stack.tasks afterwards. " +
			"Files referenced by the compose (configs or secrets read from a file such as ./app.conf, env_file) go in files as {relativePath, base64 content}. The saved source is replaced, so omitted extra files are deleted. Configs and secrets are created as <stack>_<key>_<hash> and replaced when their content changes. " +
			"prune (default false) removes services no longer in the file. resolveImage is always (default), changed or never. withRegistryAuth sends the credentials of the matching registry from registry.list. Networks and volumes are created with the stack label. " +
			"An invalid name or resolveImage is refused with 400 before anything is saved (since Arcane v3.4.2). After that a deploy that fails, for an invalid compose (400) too, leaves the saved source as it was before the call: an existing stack keeps its previous one and a new stack has none. What Docker had already created or updated stays. An Arcane older than v3.5.0 keeps the source of the failed deploy instead: swarm_stack.list then shows a new stack with services 0 and swarm_stack.delete removes it. Swarm manager only.",
		Aliases:        []string{"docker stack deploy", "docker stack up"},
		RelatedActions: []string{ActionRenderConfig, ActionServices, ActionTasks, ActionSourceUpdate, "registry.list"},
		ConfirmNote: &toolutil.ConfirmNote{
			Text:   "An existing stack of this name is updated in place: services change to the new compose, configs and secrets the compose no longer uses are removed, with prune=true services no longer in the compose are removed, and the saved source with its extra files is replaced.",
			Values: []string{"prune"},
		},
		Params: map[string]toolutil.ParamNote{
			"name":                 {Description: "Stack name, set as the com.docker.stack.namespace label and used as the prefix of its service names (<name>_<service>) and of its networks and volumes that set no name of their own. " + nameRulesNote + " An existing name updates that stack.", Example: exampleStackName},
			"composeContent":       {Description: composeNote, Example: exampleComposeContent},
			"overrideContent":      {Description: overrideNote, Example: exampleOverrideContent},
			"envContent":           {Description: envNote, Example: exampleEnvContent},
			"files":                {Description: filesNote},
			"files[].relativePath": {Description: filePathNote, Example: exampleFilePath},
			"files[].content":      {Description: fileBodyNote, Example: exampleFileContent},
			"prune":                {Description: "When true, removes the stack's services that are no longer in the compose. Default false: they keep running."},
			"resolveImage":         {Description: "When to pin image digests from the registry: always (the default when empty, on every create and update), changed (on create, and on update only when the image reference changed) or never (keeps the digest a service already runs). Case-insensitive, any other value is a 400 error. When withRegistryAuth finds credentials for an image, the registry is queried whatever this says. " + platformsNote, Example: "changed"},
			"withRegistryAuth":     {Description: "When true, sends to the Swarm agents the credentials of the first enabled container registry from `registry.list` that matches each image, so private images pull. Default false. An image with no matching registry gets no credentials."},
		},
		Example:   map[string]any{"name": exampleStackName, "composeContent": exampleComposeContent, "envContent": exampleEnvContent, "files": []any{map[string]any{"relativePath": exampleFilePath, "content": exampleFileContent}}},
		NextSteps: []string{"Services start in the background: follow them with `swarm_stack.tasks` until currentState is running, and for a failed task read its error there and its service's output with `swarm_service.logs`."},
	},
	ActionRenderConfig: {
		Usage: "Validates and interpolates a stack without deploying it. It takes no files: configs or secrets read from files resolve against the stack's saved source, so they render only once the stack has been deployed. " +
			"name and composeContent are required (envContent and overrideContent optional). Returns renderedCompose and the names the deploy would use: services (<stack>_<service>), networks, volumes, configs and secrets (<stack>_<key>_<hash>). An invalid name or compose is a 400 error. Swarm manager only.",
		Aliases:        []string{"docker stack config"},
		RelatedActions: []string{ActionDeploy, ActionSourceGet},
		Params: map[string]toolutil.ParamNote{
			"name":            {Description: "Stack name that prefixes the rendered service names (<name>_<service>) and the networks and volumes that set no name of their own, and whose saved source directory relative paths resolve against. " + nameRulesNote, Example: exampleStackName},
			"composeContent":  {Description: renderComposeNote, Example: exampleRenderContent},
			"overrideContent": {Description: renderOverrideNote, Example: exampleOverrideContent},
			"envContent":      {Description: renderEnvNote, Example: exampleEnvContent},
		},
		Example:   map[string]any{"name": exampleStackName, "composeContent": exampleRenderContent, "envContent": exampleEnvContent},
		NextSteps: []string{"When the rendered result is what you meant, deploy the same name and contents with `swarm_stack.deploy`, adding in files every config or secret file the compose reads."},
	},
	ActionServices: {
		Usage: "name from swarm_stack.list. Returns a page of the stack's services (id, name as <stack>_<service>, image, mode, replicas, runningReplicas, ports, networks, nodes, mounts, labels, stackName). An empty page when only a saved source is left (after swarm_stack.down), 404 when the stack has neither services nor a saved source. " +
			"search matches name, image, id, stackName, mode, networks or nodes. Sort by name, image, mode, replicas, created, updated or (since Arcane v3.5.0) stackName. The id feeds swarm_service.get, swarm_service.logs and swarm_service.scale. Swarm manager only.",
		Aliases:        []string{"docker stack services"},
		RelatedActions: []string{ActionList, ActionTasks, "swarm_service.get", "swarm_service.logs", "swarm_service.scale"},
		Params: map[string]toolutil.ParamNote{
			"name":   {Description: "Name of the stack whose services to list, from `swarm_stack.list`. Matched exactly against the com.docker.stack.namespace label.", Example: exampleStackName},
			"search": {Description: searchServicesNote},
			"sort":   {Description: sortServicesNote},
		},
		Example:   map[string]any{"name": exampleStackName},
		NextSteps: []string{"When runningReplicas is below replicas, find why with `swarm_stack.tasks` (the error of the failed tasks) or with `swarm_service.logs` and the service's id."},
	},
	ActionTasks: {
		Usage: "name from swarm_stack.list. Returns a page of tasks of all the stack's services, past ones included (id, name, serviceId, serviceName, nodeId, nodeName, desiredState, currentState, error, containerId, image, slot). An empty page when only a saved source is left, 404 when the stack has neither services nor a saved source. " +
			"search matches name, serviceName, nodeName, id or currentState. Sort by service, node, state, created or updated, and since Arcane v3.5.0 by name or desiredState. Use it to see where replicas run and why one fails. Swarm manager only.",
		Aliases:        []string{"docker stack ps"},
		RelatedActions: []string{ActionServices, "swarm_service.logs", "swarm_node.get", "swarm_task.list"},
		Params: map[string]toolutil.ParamNote{
			"name":   {Description: "Name of the stack whose tasks to list, from `swarm_stack.list`. Matched exactly against the com.docker.stack.namespace label.", Example: exampleStackName},
			"search": {Description: searchTasksNote},
			"sort":   {Description: sortTasksNote},
		},
		Example:   map[string]any{"name": exampleStackName, "search": "failed"},
		NextSteps: []string{"For a task whose currentState is failed or rejected, read its error field, then its service's output with `swarm_service.logs`, passing the task's serviceId."},
	},
	ActionSourceGet: {
		Usage: "name from swarm_stack.list. Returns the source Arcane saved for the stack: composeContent, envContent, overrideContent and files (the extra files with base64 content). 404 for stacks deployed outside Arcane or already deleted. " +
			"Change it with swarm_stack.source_update, sending only the fields to change.",
		RelatedActions: []string{ActionSourceUpdate, ActionList, ActionRenderConfig},
		Params: map[string]toolutil.ParamNote{
			"name": {Description: "Name of the stack whose saved source to read, from `swarm_stack.list` (hasSource true). Only stacks deployed through Arcane have one.", Example: exampleStackName},
		},
		Example:     map[string]any{"name": exampleStackName},
		NoNextSteps: "The answer is the saved source itself, and Usage already says to change it with `swarm_stack.source_update`.",
	},
	ActionSourceUpdate: {
		Usage: "Changes the stack's saved source and redeploys it at once. Only the fields passed change: a field left out keeps its saved value, an empty envContent or overrideContent deletes that file, and files, when passed, replace every saved extra file. " +
			"The redeploy removes services no longer in the compose (prune), queries the registry only for images whose reference changed (resolveImage changed) and sends the matching registry credentials. A failed redeploy restores the previous source (or removes the new one) and is an error. " +
			"A name with no saved source is deployed as a new stack, which needs composeContent. Answers the source as saved. " +
			"Before Arcane v3.3.0 the redeploy drops the platform constraints of every service whose image reference did not change and that matches no credentialed registry of registry.list, and such a service with no deploy.placement in its compose and no other change crashes the Swarm manager's Docker daemon (seen with Docker 28): on such an Arcane, give every service a placement constraint first. Arcane v3.3.0 keeps the platforms.",
		RelatedActions: []string{ActionSourceGet, ActionDeploy, ActionServices},
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "The stack is redeployed from the changed source at once: services no longer in the compose are removed, configs and secrets it no longer uses are removed, and passed files replace every saved extra file.",
		},
		Params: map[string]toolutil.ParamNote{
			"name":                 {Description: "Name of the stack to change and redeploy, from `swarm_stack.list`. A name with no saved source yet is deployed from this source as a new stack. " + nameRulesNote, Example: exampleStackName},
			"composeContent":       {Description: sourceComposeNote, Example: exampleComposeContent},
			"overrideContent":      {Description: sourceOverrideNote, Example: exampleOverrideContent},
			"envContent":           {Description: sourceEnvNote, Example: exampleEnvContent},
			"files":                {Description: sourceFilesNote},
			"files[].relativePath": {Description: filePathNote, Example: exampleFilePath},
			"files[].content":      {Description: fileBodyNote, Example: exampleFileContent},
		},
		Example:   map[string]any{"name": exampleStackName, "envContent": exampleEnvContent},
		NextSteps: []string{"The redeploy rolls out in the background: follow it with `swarm_stack.tasks` until the new tasks are running.", "On a cluster of mixed architectures, check with `swarm_service.get` that each service whose image did not change and matches no credentialed registry of `registry.list` still has spec.TaskTemplate.Placement.Platforms: an Arcane older than v3.3.0 drops them when it keeps the pinned digest without querying the registry."},
	},
	ActionUp: {
		Usage: "Deploys a stack again from the source Arcane saved for it (swarm_stack.source_get), for example after swarm_stack.down. name from swarm_stack.list (hasSource true), 404 when no source is saved. " +
			"The deploy removes running services of the stack that are not in the saved source (prune), pins every image digest from the registry again (resolveImage always, so a tag that moved rolls out its new image) and sends the matching registry credentials. " +
			"It changes no source: edit one with swarm_stack.source_update, or deploy new content with swarm_stack.deploy. Swarm manager only.",
		Aliases:        []string{"redeploy stack from saved source", "start stack"},
		RelatedActions: []string{ActionDown, ActionSourceGet, ActionServices, ActionDeploy},
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "On a running stack, services not in the saved source are removed and every service whose tag now points to a newer image is updated to it.",
		},
		Params: map[string]toolutil.ParamNote{
			"name": {Description: "Name of the stack whose saved source to deploy, from `swarm_stack.list` (hasSource true).", Example: exampleStackName},
		},
		Example:   map[string]any{"name": exampleStackName},
		NextSteps: []string{"Services start in the background: follow them with `swarm_stack.tasks` until currentState is running."},
	},
	// ForceUpdateStack (swarm/children/stacks/service.go at v3.3.1, #5314)
	// force-updates each service of the stack in turn with the services
	// route's ForceUpdateService and stops at the first failure.
	ActionForceUpdate: {
		Title:       "Force update a Swarm stack's services",
		Description: "Replace every task of every service of a running Swarm stack on the newest image of its tag",
		Usage: "Arcane v3.3.0: force-updates each service of a running stack in turn, as `swarm_service.redeploy` with action force-update does for one service: Docker replaces every task even when nothing changed, after Arcane drops the pinned digest of each tagged image so the tag is resolved again, with the credentials of Arcane's saved registries, and the tasks come back on the newest image of their tag (an image given by digest only stays pinned). " +
			"The containers of the replaced tasks stop and stay, with their anonymous volumes, as task history: only those past the swarm's TaskHistoryRetentionLimit (5 a slot by default) are deleted with their anonymous volumes. The saved source and the services' specs stay as they are, unlike swarm_stack.up, which redeploys the saved source. It stops at the first service Docker refuses, the services before it already updated, and a stack with no running service (one brought down with swarm_stack.down included) fails with 400 is not running (an Arcane older than v3.5.0 answers 500 Failed to force update swarm stack). " +
			"Answers once every update is accepted, the tasks rolling out in the background following each service's UpdateConfig. name from swarm_stack.list. Swarm manager only: 409 outside a swarm, 403 on a worker.",
		Aliases:        []string{"pull latest images for swarm stack", "force update stack"},
		RelatedActions: []string{ActionServices, ActionTasks, ActionUp, "swarm_service.redeploy"},
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "Every task of every service of the stack is replaced on the newest image its tag resolves to now. The old containers stop and stay as task history, those past the swarm's TaskHistoryRetentionLimit deleted with their anonymous volumes.",
		},
		Params: map[string]toolutil.ParamNote{
			"name": {Description: "Name of the running stack whose services to force-update, from `swarm_stack.list`.", Example: exampleStackName},
		},
		Example:   map[string]any{"name": exampleStackName},
		NextSteps: []string{"The new tasks roll out in the background: follow them with `swarm_stack.tasks` until currentState is running, and check each service's updateStatus with `swarm_service.get`."},
	},
	ActionDown: {
		Usage: "Removes a stack's services (waiting for their tasks to stop), then every config, secret and network carrying its label, but keeps the source Arcane saved for it, so swarm_stack.up brings it back. Volumes are kept. " +
			"Refused with 400 and the reason when the stack has no saved source, when that source no longer renders or when no service of the stack is running (an Arcane older than v3.5.0 answers the first and the last with a bare 500). " +
			"The wait for the tasks lasts at most the swarmOperationTimeout setting (default 30 seconds) plus, since Arcane v3.5.0, the longest stop_grace_period of the stack's services (10 seconds for one that sets none). Swarm manager only.",
		Aliases:        []string{"bring down swarm stack", "docker stack rm keep source"},
		RelatedActions: []string{ActionUp, ActionDelete, ActionList},
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "Every service of the stack stops and is removed with its configs, secrets and networks, until the stack is brought up again from its saved source.",
		},
		Params: map[string]toolutil.ParamNote{
			"name": {Description: "Name of the stack to bring down, from `swarm_stack.list`. It needs running services and a saved source (hasSource true).", Example: exampleStackName},
		},
		Example:     map[string]any{"name": exampleStackName},
		NoNextSteps: "The answer only confirms the removal: the stack's source stays saved for `swarm_stack.up`, and nothing else carries over.",
	},
	ActionDelete: {
		Usage: "Removes the stack's services, waits for their tasks to stop, then removes every config, secret and network carrying its label and its saved source, in one call. Volumes are kept. " +
			"Also removes a stack that only has a saved source, 404 when it has neither. When the tasks do not stop within the swarmOperationTimeout setting (default 30 seconds) plus, since Arcane v3.5.0, the longest stop_grace_period of the stack's services (10 seconds for one that sets none), the call fails with the services already gone: call it again to remove the rest of a stack Arcane keeps a source for. For a stack deployed outside Arcane the second call is a 404, so remove its configs, secrets and networks with swarm_config.delete, swarm_secret.delete and network.delete. name from swarm_stack.list. Swarm manager only.",
		Aliases:        []string{"docker stack rm"},
		RelatedActions: []string{ActionList, ActionServices, "volume.list"},
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "The stack's services, configs, secrets and networks are removed, and its saved source too, so it cannot be brought up again. Volumes stay.",
		},
		Params: map[string]toolutil.ParamNote{
			"name": {Description: "Name of the stack to remove, from `swarm_stack.list`. A stack listed with services 0 (only a saved source) is removed too.", Example: exampleStackName},
		},
		Example:     map[string]any{"name": exampleStackName},
		NoNextSteps: "The answer is only a confirmation message: the services, networks, configs, secrets and saved source are gone and nothing carries over. Volumes stay, as Usage says.",
	},
}

// Specs returns the swarm_stack domain's catalog actions.
func Specs() []toolutil.ActionSpec {
	return overlay.MustApply(generatedSpecs())
}
