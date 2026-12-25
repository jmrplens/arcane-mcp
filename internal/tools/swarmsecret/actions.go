// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package swarmsecret

import (
	"encoding/base64"

	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// actionSwarmServiceUpdate points a service at another secret, the way a
// secret's value is rotated. A domain package imports no other one, so the ID
// is written here.
const actionSwarmServiceUpdate = "swarm_service.update"

// Example values the examples share, with the shapes Arcane v3.2.1 passes
// through from Docker (backend/internal/swarm/children/secrets, types/swarm.go
// SwarmSecret): a swarm object ID is 25 lowercase base-36 characters, here
// ones that say what they are, and a version is the store's version.Index
// counter. None is a real secret.
const (
	exampleSecretID      = "examplesecretid0123456789"
	exampleSecretName    = "web_db_password"
	exampleSecretValue   = "example-db-password-7Rq"
	exampleSecretVersion = 2157
	exampleLabelKey      = "com.example.app"
	exampleLabelValue    = "web"
)

// exampleSecretData is spec.Data of the example secret: its value in standard
// base64 with padding, the only form encoding/json/v2 decodes into Docker's
// []byte.
var exampleSecretData = base64.StdEncoding.EncodeToString([]byte(exampleSecretValue))

const (
	// secretIDNote describes the secret every get, update and delete
	// takes. Docker's SecretInspect and SecretRemove resolve a full ID,
	// the exact name or a unique ID prefix, never a name prefix (seen
	// live on Arcane v3.2.1), and UpdateSecret resolves through GetSecret.
	secretIDNote = "ID of the secret, from `swarm_secret.list` (the id of an item) or the id `swarm_secret.create` returns. Docker also takes a unique prefix of the ID or the exact name, but not part of a name."

	// managerNote: ensureSwarmManager (internal/swarm/service.go:527-558)
	// through mapSwarmServiceError (internal/swarm/handler.go:264-294).
	managerNote = " The environment must be a Swarm manager: Arcane answers 409 Swarm mode is not enabled elsewhere, and 403 Swarm manager access required on a worker."

	// notFoundNote: the handlers map errdefs.IsNotFound to this 404
	// (children/secrets/handler.go:86, :109, :122).
	notFoundNote = " An unknown secret gives 404 Swarm secret not found."

	// contentNote: Docker never returns spec.Data (swarmkit controlapi
	// secret.go clears it in GetSecret, ListSecrets, CreateSecret and
	// UpdateSecret), and types.NewSwarmSecret copies the rest of the spec.
	contentNote = "id, version.Index, createdAt, updatedAt and spec (Name, Labels, and Driver or Templating when the secret has one)"
)

// overlay refines the generated declarations of the swarm_secret domain: discovery
// hints, narrative, and handlers for actions with behavior of their own.
// Sources cited are Arcane v3.2.1's backend/internal/swarm/children/secrets
// (handler.go, module.go and service.go), internal/swarm/handler.go
// (mapSwarmServiceError) and service.go (ensureSwarmManager), types/swarm.go
// (SwarmSecret, SwarmSecretUpdateRequest), pkg/pagination, and for Docker's
// own answers swarmkit's manager/controlapi/secret.go and common.go.
// The list route is also an environment aggregate (module.go:25,
// handler.go:62-68), which this server does not offer: it refuses a comma
// in environmentId (toolutil.EnvironmentIDError).
var overlay = toolutil.Overlay{
	ActionList: {
		// service.go:141-159: SecretList with no filter, then
		// secretPagination (service.go:115-135) over the name and ID.
		Usage: "Returns a page of the environment's Swarm secrets, each with " + contentNote + ". The value is never included: Docker does not return it." + managerNote + " " +
			"search matches the name or ID, sort takes name, createdAt or updatedAt. Paginated with start and limit (20 by default). pagination.totalItems counts the secrets search matched, grandTotalItems every secret. " +
			"Secrets a swarm stack created carry the label com.docker.stack.namespace (the stack name) and are named after the stack and the compose key, followed by 12 hex digits of their content hash. Needs swarm-secrets:list.",
		Aliases:        []string{"docker secret ls"},
		RelatedActions: []string{ActionGet, ActionCreate, ActionDelete, ActionUpdate, "swarm.status"},
		Params: map[string]toolutil.ParamNote{
			// pkg/pagination/search.go: lower-cased substring of each accessor.
			"search": {Description: "Case-insensitive text matched within each secret's name or ID before paging. Surrounding spaces are ignored, and empty lists them all.", Example: "db_password"},
			// pkg/pagination/sort.go: exact key match, the first binding
			// (name) is the fallback and the tie-break, kept ascending.
			"sort":  {Description: "Field to sort by, spelled exactly: name (also used when sort is left out or unknown), createdAt or updatedAt. Ties are broken by name, ascending whatever the order.", Example: "createdAt"},
			"order": {Description: "Sort direction, asc when left out. Only desc, in lower case, sorts descending: any other value, DESC included, sorts ascending.", Example: "desc"},
			// pkg/pagination/pagination.go paginateItemsFunction.
			"start": {Description: "Index of the first secret of the page, counted from 0 after search and sort. A negative value counts as 0, a value at or past the number of matching secrets gives an empty page, and it is ignored when limit is 0 or -1.", Example: 20},
			// pkg/handlerutil PaginationParams.
			"limit": {Description: "Secrets per page, 20 when left out. 0 or -1 returns every secret, and a value below -1 falls back to 20.", Example: 100},
		},
		Example: map[string]any{"search": "db_", "sort": "createdAt", "order": "desc"},
		NextSteps: []string{
			"To change an item's labels, pass its id and version.Index to `swarm_secret.update`.",
			"To give a service the secret, add an entry to its spec.TaskTemplate.ContainerSpec.Secrets through `swarm_service.update`: SecretID the id, SecretName the spec.Name, and File with Name (the file under /run/secrets), UID, GID and Mode (0, 0 and 292, which is 0444, as docker service create sets them).",
		},
	},
	ActionUpdate: {
		// service.go:195-218: GetSecret (so a name or prefix resolves),
		// then SecretUpdate with the current Name, Driver and Templating,
		// req.Labels, and cmp.Or(req.Version, current.Version.Index).
		// Swarmkit allows only a label change. A stale or future index
		// fails with Docker's update out of sequence, which
		// mapSwarmServiceError turns into the fallback 500 (seen live).
		// Not destructive (D10): the labels stay readable from
		// swarm_secret.get, as for swarm_config.update and swarm_node.update.
		Usage: "Replaces the whole label set of a secret with labels: a label left out of it is removed, and {} removes them all. Name, value, Driver and Templating stay as they are, since Docker allows no other change: to rotate a value, create a new secret and point the services at it (swarm_service.update). " +
			"version is required: the secret's version.Index from swarm_secret.get or swarm_secret.list, or 0 to let Arcane read the current one just before the update. Any other index that is not the current one fails with only 500 Failed to update swarm secret. " +
			"Returns the updated secret with its new version.Index, without the value." + notFoundNote + managerNote + " Needs swarm-secrets:update.",
		Aliases:        []string{"docker secret labels", "swarm secret labels"},
		RelatedActions: []string{ActionGet, ActionList, ActionCreate, actionSwarmServiceUpdate},
		Params: map[string]toolutil.ParamNote{
			"secretId": {Description: secretIDNote, Example: exampleSecretID},
			// pkg/swarm/resources.go:316-319 and cleanup.go:85-92: a
			// stack finds its stale secrets by these labels.
			"labels":  {Description: "The complete new label set, label name to string value: it replaces every existing label, so pass the current ones from spec.Labels of `swarm_secret.get` with your changes. {} removes them all, and null is refused. A secret a swarm stack created carries com.docker.stack.namespace and app.getarcane.swarm.resource labels: keep them, or the stack no longer finds the secret to remove it.", Example: map[string]any{exampleLabelKey: exampleLabelValue}},
			"version": {Description: "The secret's current version.Index, from `swarm_secret.get` or `swarm_secret.list`. 0 makes Arcane read the current index just before the update. Any other index that is not the current one fails with 500 Failed to update swarm secret.", Example: exampleSecretVersion},
		},
		Example:     map[string]any{"secretId": exampleSecretID, "labels": map[string]any{exampleLabelKey: exampleLabelValue, "com.example.tier": "db"}, "version": exampleSecretVersion},
		NoNextSteps: "The answer is the updated secret with its new labels and version.Index, and nothing else follows from a label change.",
	},
	ActionCreate: {
		// service.go:176-193: the empty-name check (400 through the
		// "required" branch of mapSwarmServiceError), SecretCreate, and
		// GetSecret on the new ID. Swarmkit validateSecretSpec and
		// validateConfigOrSecretAnnotations give the name and size rules,
		// AlreadyExists the 409. Seen live: bad base64 is Huma's 422, an
		// unknown Driver plugin a 500 after about 17 s. An unknown key
		// such as name is refused by this server's input schema first
		// (SecretSpec in $defs keeps additionalProperties false). Labels is
		// optional since v3.5.0 (backend/api/schemas.go:31-34); an older
		// Arcane answers Huma's 422 without it.
		Usage: "Creates a Swarm secret from spec, Docker's SecretSpec with its capitalized field names: Name, Data (the value in standard base64 with padding) and optionally Labels (an Arcane older than v3.5.0 requires it, {} for none). " +
			"Returns the created secret, " + contentNote + ", without the value, which can never be read back. A name already in use gives 409. " +
			"A secret is immutable apart from its labels: to rotate a value, create a secret under a new name, point the services at it (swarm_service.update) and delete the old one." + managerNote + " Needs swarm-secrets:create. Use swarm_config.create for data that is not sensitive.",
		Aliases:        []string{"docker secret create"},
		RelatedActions: []string{ActionList, "swarm_service.create", actionSwarmServiceUpdate, "swarm_config.create"},
		Params: map[string]toolutil.ParamNote{
			"spec":        {Description: "Docker's SecretSpec. Field names are case-sensitive and only Name, Data, Labels, Driver and Templating are accepted: the input schema refuses any other key, a lowercase name included. Without a Name Arcane answers 400 secret spec name is required.", Example: map[string]any{"Name": exampleSecretName, "Data": exampleSecretData, "Labels": map[string]any{exampleLabelKey: exampleLabelValue}}},
			"spec.Name":   {Description: "Name of the secret, unique in the swarm and fixed for good: up to 64 letters, digits, hyphens, underscores or dots, starting and ending with a letter or digit. Docker answers 400 for another name and 409 for one already in use.", Example: exampleSecretName},
			"spec.Data":   {Description: "The secret value in standard base64 with padding, from 1 to 511999 bytes once decoded (Docker answers 400 outside that range). Required unless Driver is set. Arcane answers 422 for anything that is not padded base64. It is never returned.", Example: exampleSecretData},
			"spec.Labels": {Description: "User labels of the secret, label name to string value. Leave it out for none, or pass {} to an Arcane older than v3.5.0, which refuses a spec without it (422). They are the only part of a secret `swarm_secret.update` can change later.", Example: map[string]any{exampleLabelKey: exampleLabelValue}},
			"spec.Driver": {Description: "An external secret store plugin that supplies the value instead of Data. The plugin must be installed on the manager: when Docker cannot find it Arcane answers 500 Failed to create swarm secret, after Docker's plugin lookup gives up. Left out, Docker stores Data itself."},
			// DockerSwarmDriver is shared by Driver and Templating ($defs),
			// so this note on Driver.Name also describes Templating.Name.
			// Swarmkit validateSecretSpec refuses an empty driver name, and
			// template/expand.go ExpandSecretSpec knows golang only (an
			// unknown template driver is accepted at create, seen live).
			"spec.Driver.Name":    {Description: "Name of the driver. For Driver, the secret store plugin's name, which Docker requires. For Templating, golang, Docker's only template driver: another name is accepted here but makes every task that uses the secret fail.", Example: "golang"},
			"spec.Driver.Options": {Description: "Options passed to the secret store plugin, string to string, as the plugin defines them. Docker's golang template driver takes none."},
			"spec.Templating":     {Description: "Makes the value a Go template that Docker expands for each task that uses the secret, with fields such as {{.Service.Name}}, {{.Node.Hostname}} and {{.Task.Name}}. Pass {\"Name\": \"golang\"}. Left out, the value is used as it is.", Example: map[string]any{"Name": "golang"}},
		},
		Example:   map[string]any{"spec": map[string]any{"Name": exampleSecretName, "Data": exampleSecretData, "Labels": map[string]any{exampleLabelKey: exampleLabelValue}}},
		NextSteps: []string{"To give a service the secret, add the returned id as SecretID and spec.Name as SecretName, with a File target, to its spec.TaskTemplate.ContainerSpec.Secrets through `swarm_service.update`, or `swarm_service.create` for a new service."},
	},
	ActionGet: {
		// handler.go:83-93, service.go:161-174.
		Usage:          "Reads one secret's metadata: " + contentNote + ". Docker never returns the value (spec.Data). version.Index is what swarm_secret.update takes as version." + notFoundNote + managerNote + " Needs swarm-secrets:read.",
		Aliases:        []string{"docker secret inspect"},
		RelatedActions: []string{ActionList, ActionUpdate, ActionDelete, "swarm_service.list"},
		Params: map[string]toolutil.ParamNote{
			"secretId": {Description: secretIDNote, Example: exampleSecretID},
		},
		Example:   map[string]any{"secretId": exampleSecretID},
		NextSteps: []string{"To change the labels, pass version.Index as version to `swarm_secret.update` (it replaces the whole label set, so start from spec.Labels)."},
	},
	ActionDelete: {
		// handler.go:120-131, service.go:220-232. Swarmkit RemoveSecret
		// checks the services that reference the secret (not their
		// tasks) and refuses with InvalidArgument, a 400 through
		// mapSwarmServiceError. Seen live: the delete succeeds right
		// after the last such service is deleted.
		Usage:          "Removes a secret for good. Docker refuses with 400 while any service references it, naming the services (secret ... is in use by the following service: ...): remove the reference with swarm_service.update or delete the service first, and the secret can be deleted right after." + notFoundNote + managerNote + " Needs swarm-secrets:delete.",
		Aliases:        []string{"docker secret rm"},
		RelatedActions: []string{ActionList, "swarm_service.list", actionSwarmServiceUpdate, "swarm_service.delete"},
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "The secret is deleted for good, and Docker never returns its value, so it can only be created again from a copy kept elsewhere.",
		},
		Params: map[string]toolutil.ParamNote{
			"secretId": {Description: secretIDNote, Example: exampleSecretID},
		},
		Example:     map[string]any{"secretId": exampleSecretID},
		NoNextSteps: "The answer is only a confirmation message: the secret is gone and nothing carries over.",
	},
}

// Specs returns the swarm_secret domain's catalog actions.
func Specs() []toolutil.ActionSpec {
	return overlay.MustApply(generatedSpecs())
}
