// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package swarmconfig

import "github.com/jmrplens/arcane-mcp/v3/internal/toolutil"

// actionSwarmServiceUpdate points a service at another config, the way a
// config's content changes. A domain package imports no other one, so the ID
// is written here.
const actionSwarmServiceUpdate = "swarm_service.update"

// Example values the examples share, with the shapes Docker and Arcane
// v3.2.1 use (backend/internal/swarm/children/configs, types/swarm.go):
// a config ID is a swarmkit object ID, 25 lowercase base36 characters
// (identity.NewID), version.Index a raft index, and spec.Data the
// content in standard padded base64, the only form encoding/json/v2
// decodes into the []byte of moby's swarm.ConfigSpec. The content is a
// small YAML file that names a host under example.com. None is a real
// object.
const (
	exampleConfigID      = "x8d9ls5tcyzxhkgphyx3fg3x4"
	exampleConfigName    = "web-app-config-v2"
	exampleConfigData    = "bG9nX2xldmVsOiBpbmZvCnVwc3RyZWFtOiBodHRwczovL2FwaS5leGFtcGxlLmNvbQo=" // log_level: info, upstream: https://api.example.com
	exampleConfigVersion = 1042
)

// exampleLabels is a config's label map as Docker stores it (spec.Labels).
var exampleLabels = map[string]any{"com.example.team": "web", "com.example.env": "production"}

// Notes several actions share.
const (
	// managerNote: every route reaches ensureSwarmManager
	// (internal/swarm/service.go:528-536, :549-557) through the configs
	// service, and mapSwarmServiceError (internal/swarm/handler.go:264-273)
	// turns its two errors into 409 and 403.
	managerNote = " The environment must be a Swarm manager: Arcane answers 409 Swarm mode is not enabled elsewhere, and 403 Swarm manager access required on a worker."
	// timeoutNote: each Docker call runs under dockerInternal.TimeoutSwarm
	// (configs/service.go:56, :76, :95, :111, :135), the
	// swarmOperationTimeout setting of v3.2.1.
	timeoutNote = " Each Docker call is bounded by the swarmOperationTimeout setting (seconds, default 30, see `settings.environment_update`)."
)

// configIDNote describes the configId path parameter of get, update and
// delete. Docker's daemon (daemon/cluster/helpers.go getConfig) tries the
// full ID, then the exact name, then a unique ID prefix, and answers an
// ambiguous prefix with InvalidParameter, which Arcane maps to a 400.
const configIDNote = "ID of the swarm config, from `swarm_config.list` (the id of an item) or the id `swarm_config.create` returns. Docker also takes the exact name (spec.Name) or a unique prefix of the ID. Unknown answers 404 Swarm config not found."

// specNote describes the body of swarm_config.create. Arcane binds the body
// as types.Create[types.SwarmConfig] (configs/handler.go:35-38): huma
// validates it against ConfigSpec, which refuses unknown keys and whose
// Labels is optional since v3.5.0 (backend/api/schemas.go:26-29, required
// before), then encoding/json/v2 decodes it case-sensitively
// (pkg/jsonx/jsonx.go:31), so Data must be padded standard base64.
// CreateConfig (configs/service.go:91) refuses an empty Name before Docker
// sees the spec. This server checks the call against the same schema first
// (toolutil.ValidateArgs, case-sensitive), so an unknown key never reaches
// Arcane.
const specNote = "Docker's ConfigSpec as a JSON object, its keys spelled as written: Name and Data are needed, Labels and Templating are optional. Any other key, name in lower case included, is refused before the call is sent. A missing or blank Name answers 400 config spec name is required, and Data that is not padded standard base64 answers 422."

// overlay refines the generated declarations of the swarm_config domain: discovery
// hints, narrative, and handlers for actions with behavior of their own.
var overlay = toolutil.Overlay{
	ActionList: {
		Usage:          "Returns a page of the environment's swarm configs (start, limit default 20), each with id, version.Index, createdAt, updatedAt and spec (Name, Labels, Data as base64 and Templating when set), so the content is readable here. search matches the name or ID, sort by name, createdAt or updatedAt with order asc or desc, and pagination.grandTotalItems counts every config before search. Configs a stack deploy made are listed too, named <stack>_<key> plus a hash unless the stack file names them, and labeled com.docker.stack.namespace=<stack>." + managerNote + timeoutNote,
		Aliases:        []string{"docker config ls"},
		RelatedActions: []string{ActionGet, ActionCreate, ActionUpdate, ActionDelete, "swarm.status"},
		Params: map[string]toolutil.ParamNote{
			"search": {Description: "Case-insensitive substring matched against each config's spec.Name and id before paging, surrounding spaces trimmed. Empty lists them all."},
			"sort":   {Description: "Field to sort by: name, createdAt or updatedAt, spelled exactly so. Empty or any other value sorts by name. Ties fall back to name ascending.", Example: "createdAt"},
			"order":  {Description: "Sort direction: desc, or asc (the default, also used for any value other than desc)."},
			"limit":  {Description: "Page size, default 20. 0 or -1 returns every config on one page, a value below -1 gives 20."},
		},
		Example:   map[string]any{"search": "web-app", "sort": "createdAt", "order": "desc"},
		NextSteps: []string{"Pass an item's id as configId, with its version.Index as version, to `swarm_config.update` to replace its labels, or to `swarm_config.delete` once no service references it."},
	},
	ActionUpdate: {
		Usage:          "Replaces the labels of a config with labels ({} clears them, and the field is required). Name, data and templating stay as they are, because Docker allows only label changes: to change the content create a new config and point the services at it with swarm_service.update. version is the config's current version.Index, 0 uses the one Arcane reads just before the update. Any other version, stale or ahead, is refused by Docker and Arcane answers only 500 Failed to update swarm config. Returns the updated config with its new version.Index." + managerNote + timeoutNote,
		Aliases:        []string{"swarm config labels"},
		RelatedActions: []string{ActionGet, ActionList, ActionCreate, actionSwarmServiceUpdate},
		Params: map[string]toolutil.ParamNote{
			"configId": {Description: configIDNote, Example: exampleConfigID},
			"labels":   {Description: "The complete new label map, string to string, which replaces spec.Labels as a whole: copy the labels to keep from `swarm_config.get`. {} removes every label, and null is refused.", Example: exampleLabels},
			"version":  {Description: "The config's current version.Index, from `swarm_config.get` or `swarm_config.list`. Docker refuses any other index (Arcane then answers a bare 500). 0 makes Arcane use the index it reads just before the update, which skips that check.", Example: exampleConfigVersion},
		},
		Example:     map[string]any{"configId": exampleConfigID, "labels": exampleLabels, "version": exampleConfigVersion},
		NoNextSteps: "The answer is the updated config with its new labels and version.Index, and the services that use it need no change.",
	},
	ActionGet: {
		Usage:          "Reads one config: id, version.Index, createdAt, updatedAt and spec (Name, Labels, Data with the content in base64, Templating when set). configId takes the ID, the exact name or a unique ID prefix, unknown answers 404 and an ambiguous prefix 400." + managerNote + timeoutNote,
		Aliases:        []string{"docker config inspect"},
		RelatedActions: []string{ActionList, ActionUpdate, ActionDelete},
		Params: map[string]toolutil.ParamNote{
			"configId": {Description: configIDNote, Example: exampleConfigID},
		},
		Example:   map[string]any{"configId": exampleConfigID},
		NextSteps: []string{"To change only the labels, pass version.Index from this answer to `swarm_config.update`, starting from spec.Labels. To change the content, which is immutable, create a new config with `swarm_config.create` and switch the services to it."},
	},
	ActionCreate: {
		Usage:          "spec uses Docker's field names: {Name, Data (the content in standard padded base64), Labels, Templating}, the last two optional (an Arcane older than v3.5.0 requires Labels, {} for none). Docker refuses a name it already has (409), a name outside 64 characters of [a-zA-Z0-9-_.] that starts and ends with a letter or digit (400), and empty data or data of 1024000 bytes or more once decoded (400). Returns the created config with its id. Configs are immutable apart from their labels: to change the content, create a new config and reference it in the service's spec.TaskTemplate.ContainerSpec.Configs with swarm_service.create or swarm_service.update. For sensitive data use swarm_secret.create." + managerNote + timeoutNote,
		Aliases:        []string{"docker config create"},
		RelatedActions: []string{ActionList, "swarm_service.create", actionSwarmServiceUpdate, "swarm_secret.create"},
		Params: map[string]toolutil.ParamNote{
			"spec":                    {Description: specNote, Example: map[string]any{"Name": exampleConfigName, "Data": exampleConfigData, "Labels": exampleLabels}},
			"spec.Name":               {Description: "Name of the config, unique in the swarm: up to 64 characters of [a-zA-Z0-9-_.], starting and ending with a letter or digit. A service refers to it as ConfigName.", Example: exampleConfigName},
			"spec.Data":               {Description: "The content in standard base64 with padding and no line breaks (unpadded or URL-safe base64 is refused with 422). Docker refuses it empty or 1024000 bytes or larger once decoded.", Example: exampleConfigData},
			"spec.Labels":             {Description: "Labels of the config, string to string. Leave it out for none, or send {} to an Arcane older than v3.5.0, which refuses a spec without it (422). `swarm_config.update` can replace them later.", Example: exampleLabels},
			"spec.Templating":         {Description: "Set {Name: golang} to have Docker render the content as a Go template each time a task mounting it starts (placeholders such as {{.Service.Name}} or {{env \"VAR\"}}). Leave it out for plain content."},
			"spec.Templating.Name":    {Description: "Templating driver: golang is the only one Docker renders. Docker accepts any other name at create, but a task that mounts such a config fails with unrecognized template type.", Example: "golang"},
			"spec.Templating.Options": {Description: "Options of the templating driver, string to string. The golang driver reads none, so leave it out."},
		},
		Example:   map[string]any{"spec": map[string]any{"Name": exampleConfigName, "Data": exampleConfigData, "Labels": exampleLabels}},
		NextSteps: []string{"To mount the config in containers, add an entry with ConfigID (the returned id), ConfigName (spec.Name) and File {Name (the path in the container), UID, GID, Mode (a decimal number, 292 for octal 0444)} to spec.TaskTemplate.ContainerSpec.Configs with `swarm_service.update` or `swarm_service.create`."},
	},
	ActionDelete: {
		Usage:          "Removes a config from the swarm (configId: ID, exact name or unique ID prefix). Docker refuses with 400 config is in use by the following service while any service's spec references it, whatever its replica count: update that service without the config or delete it first. Configs a stack deploy made are removed with the stack by swarm_stack.down or swarm_stack.delete." + managerNote + timeoutNote,
		Aliases:        []string{"docker config rm"},
		RelatedActions: []string{ActionList, "swarm_service.list", actionSwarmServiceUpdate, "swarm_service.delete"},
		ConfirmNote:    &toolutil.ConfirmNote{Text: "The config and its content leave the swarm for good: Docker keeps no copy, so read spec.Data with swarm_config.get first if it may be needed again."},
		Params: map[string]toolutil.ParamNote{
			"configId": {Description: configIDNote, Example: exampleConfigID},
		},
		Example:     map[string]any{"configId": exampleConfigID},
		NoNextSteps: "The answer is only a confirmation message: the config is gone from the swarm and nothing carries over.",
	},
}

// Specs returns the swarm_config domain's catalog actions.
func Specs() []toolutil.ActionSpec {
	return overlay.MustApply(generatedSpecs())
}
