// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package search

import "github.com/jmrplens/arcane-mcp/v3/internal/toolutil"

// Example values: environment "0" is the local manager, the query a
// resource name a small instance plausibly holds.
const (
	exampleQuery = "postgres"
	exampleLimit = 5
)

// typesNote lists the resource types Arcane v3.3.1 searches (kinds in
// backend/internal/search/children/resources/service.go:80-287): the
// environment types first, then the manager-wide ones. An unknown name
// matches no kind and is ignored (Search, service.go:373-376).
const typesNote = "Resource types to search, all of them when left out or empty. In an environment: container, project, image, image-build, volume, network, backup (volume and project backups), gitops-sync, webhook, swarm-service, swarm-stack, swarm-node, swarm-config, swarm-secret, podman-pod, podman-quadlet and podman-secret. Manager-wide: template, registry, git-repository, variable, agent (an environment), s3-destination, user, group, role and api-key. An unknown name finds nothing and is not an error."

// overlay refines the generated declarations of the search domain: discovery
// hints, narrative, and handlers for actions with behavior of their own.
var overlay = toolutil.Overlay{
	ActionResources: {
		// SearchInput and searchResources (backend/internal/search/handler.go
		// at Arcane v3.3.1), Search and searchKind (children/resources/
		// service.go:366-445): each kind replays its own list route as the
		// caller with search, start 0 and limit (variables unfiltered, matched
		// by name here), a kind skipped where its list permission is missing,
		// environments capped at the allEnvironmentsLimit setting, 20 s for the
		// whole search. Manager only (api/manager.go:94), rate limited per IP
		// to 60 a minute with a burst of 15 (manager_bootstrap.go:205-207).
		Usage:          "Since Arcane v3.3.0, one search over every resource type, the way Arcane's search box does it: each type is looked up with its own list route's search (a variable by its name only), as the caller, so a type the caller may not list is left out without an error. Environment types are searched only in the environments given in environments (at most the allEnvironmentsLimit setting, 64 by default, the rest dropped), manager-wide types always. Each row has type, id, name and environmentId (empty for a manager-wide one), detail (a state, status, driver or role) and for a backup targetType, targetId and createdAt. An environment that did not answer is in failedEnvironments, and a type an environment does not run (Swarm, Podman) is skipped there. limit caps the rows of each type, and the whole search stops after 20 seconds. Use the domain's own list action instead to read every match or to filter by more than text. Arcane limits it to 60 calls a minute per client address (429 beyond).",
		Aliases:        []string{"global search", "find resource by name", "search everything"},
		RelatedActions: []string{"environment.list", "container.list", "project.list", "settings.search"},
		Params: map[string]toolutil.ParamNote{
			"query":        {Description: "Text to look for, 1 to 200 characters, trimmed. Each type's list route matches it its own way, usually as a case-insensitive part of the name (a container's name or ID, an image's repository and tag).", Example: exampleQuery},
			"environments": {Description: "IDs of the environments whose resources to search, from `environment.list` (0 is this manager). Left out or empty, only the manager-wide types are searched. Repeated and blank IDs are dropped.", Example: []any{"0"}},
			"types":        {Description: typesNote, Example: []any{"container", "volume"}},
			"limit":        {Description: "Most rows returned for each type, 1 to 50, 8 when left out. The answer can hold up to that many rows of every type searched.", Example: exampleLimit},
		},
		Example: map[string]any{"query": exampleQuery, "environments": []any{"0"}, "limit": exampleLimit},
		NextSteps: []string{
			"Open a row with the get action of its type, its id as that action's ID and its environmentId as environmentId: `container.get` for a container, `project.get` for a project, `image.get` for an image, `volume.get` for a volume (the id is its name), `network.get` for a network, and the matching action of the other domains.",
			"For a backup row, targetType and targetId name the volume or project it belongs to (empty when that no longer exists): list its backups with `volume_backup.list` or `project_backup.list`.",
		},
	},
}

// Specs returns the search domain's catalog actions.
func Specs() []toolutil.ActionSpec {
	return overlay.MustApply(generatedSpecs())
}
