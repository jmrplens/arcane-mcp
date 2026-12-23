// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package port

import "github.com/jmrplens/arcane-mcp/v3/internal/toolutil"

// examplePortSearch is a host port number as Arcane's search matches it:
// the decimal text of hostPort or containerPort (strconv.Itoa in
// backend/internal/port/service.go:143-144 of Arcane v3.2.1).
const examplePortSearch = "8443"

// Notes shared by the usage and the parameters. Behavior cited from
// Arcane v3.2.1: port/handler.go:30-57 (ListPorts), port/service.go:110-225
// (rows, search and sort bindings), pkg/handlerutil/handlerutil.go:77-91
// (PaginationParams), pkg/pagination/sort.go:61-87 (the first binding,
// hostPort, is the default and the tie-break of the others) and
// pkg/pagination/params.go:24-36 (paging).
const (
	// usageList is port.list's usage note.
	usageList = "One row per port of every running container in the environment: id (containerId:hostIp:hostPort:containerPort:protocol), containerId, containerName, hostIp, hostPort, containerPort, protocol and isPublished. " +
		"Stopped containers report no ports, so they have no rows, and container.get reports none for them either: use container.edit_config for a stopped container's configured bindings (hostConfig.portBindings). " +
		"Exposed-only ports have isPublished false, hostPort 0 and no hostIp, and a published port appears once per host IP it is bound to (e.g. 0.0.0.0 and :: when the daemon binds IPv6 too). " +
		"In a Swarm environment only the containers of the node Arcane talks to are listed, and a service port published in ingress mode (the default) has no row: only host-mode published ports and exposed ports appear, so read a service's ports with swarm_service.get. " +
		"Use it to find which host ports are taken or which container publishes a port. " +
		"search matches container name, host IP, host or container port number and protocol. Paginated with start and limit (limit defaults to 20), and pagination.totalItems counts the rows that match search while grandTotalItems counts every row. " +
		"Sort by hostPort (the default), containerPort, protocol, containerName, hostIp or isPublished (sorting by hostPort or hostIp puts unpublished rows last in either order), and pass containerId to container.get for the full config of one container."

	// searchNote describes search.
	searchNote = "Text matched, case-insensitively and trimmed, as a substring of each row's containerName, hostIp, hostPort, containerPort or protocol (not containerId). Port numbers match as text, so 80 also matches 8080 and 3080, and 0 matches every unpublished row (its hostPort counts as 0)."

	// sortNote describes sort.
	sortNote = "Field to sort by: hostPort (also used when left out or unknown), containerPort, protocol, containerName, hostIp or isPublished (published rows first in ascending order). " +
		"Sorting by hostPort or hostIp puts unpublished rows last in either order. Ties on hostPort are broken by containerName, then by row id. The other fields break ties by containerName (reversed with desc, except for hostIp) and then by hostPort ascending with unpublished rows last."

	// startNote describes start.
	startNote = "Index of the first row of the page, counted after search and sort, 0 when left out. A negative value counts as 0, and one at or past the last row returns an empty page. Ignored when limit is 0 or -1."
)

// overlay refines the generated declarations of the port domain: discovery
// hints, narrative, and handlers for actions with behavior of their own.
var overlay = toolutil.Overlay{
	ActionList: {
		Usage:          usageList,
		Aliases:        []string{"docker port", "open ports", "exposed ports", "published ports", "port in use", "port conflict"},
		RelatedActions: []string{"container.get", "container.edit_config", "container.list", "container.create", "swarm_service.get"},
		Params: map[string]toolutil.ParamNote{
			"search": {Description: searchNote, Example: examplePortSearch},
			"sort":   {Description: sortNote, Example: "containerName"},
			"order":  {Description: "Sort direction, ascending when left out. Only desc in lower case sorts descending: any other value, DESC included, sorts ascending."},
			"start":  {Description: startNote, Example: 20},
			"limit": {
				Description: "Rows per page, 20 when left out. 0 or -1 returns every row in one page, the way to see every taken host port at once. A value below -1 counts as 20.",
				Example:     -1,
			},
		},
		Example: map[string]any{"search": examplePortSearch, "sort": "hostPort", "limit": 50},
		NextSteps: []string{
			"Pass a row's containerId to `container.get` for that running container's ports and network settings, or to `container.lifecycle` with action stop to release the host ports it publishes.",
			"When pagination.hasNextPage is true, call again with start raised by limit, or with limit -1 for every row at once.",
		},
	},
}

// Specs returns the port domain's catalog actions.
func Specs() []toolutil.ActionSpec {
	return overlay.MustApply(generatedSpecs())
}
