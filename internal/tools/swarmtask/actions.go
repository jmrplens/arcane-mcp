// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package swarmtask

import "github.com/jmrplens/arcane-mcp/v3/internal/toolutil"

// exampleServiceName is a service of a stack named shop: Docker names a
// stack's services stack_service, and this is the serviceName field Arcane
// reports on each task (types/swarm.go NewSwarmTaskSummary in Arcane v3.2.1).
const exampleServiceName = "shop_web"

// overlay refines the generated declarations of the swarm_task domain: discovery
// hints, narrative, and handlers for actions with behavior of their own.
// Sources cited are Arcane v3.2.1's backend/internal/swarm: handler.go
// (ListTasks and mapSwarmServiceError), module.go (the route, swarm:read)
// and service.go (ensureSwarmManager, listTasksPaginatedWithFilters and
// taskPagination), plus types/swarm.go (SwarmTaskSummary) and
// backend/pkg/pagination (search, sort and pages).
var overlay = toolutil.Overlay{
	ActionList: {
		// service.go listTasksPaginatedWithFilters: TaskList with no filter,
		// names from ServiceList and NodeList. Arcane v3.4.2 types/swarm.go
		// NewSwarmTaskSummary (:639-671, #5549): name is task.Name, which
		// Docker leaves empty, else <service>.<slot>, else <service>.<nodeId>
		// for a global task, and error is Status.Err alone (v3.4.1 fell back
		// to Status.Message, such as started). ensureSwarmManager and
		// mapSwarmServiceError give the 409 and the 403.
		Usage: "Every task the swarm keeps, of every service on every node, including tasks that have stopped, failed, been rejected or been shut down (Docker keeps a few past tasks per replica slot, the swarm's Orchestration.TaskHistoryRetentionLimit, 5 by default). A task is one replica of a service scheduled on a node. " +
			"Each item has id, name, serviceId, serviceName, nodeId, nodeName (empty while the task waits for a node), slot (left out for a global service), desiredState, currentState, error, containerId (left out until the task has a container), image, createdAt and updatedAt. " +
			"Since Arcane v3.4.2 name is <service>.<slot> as docker service ps shows it (such as shop_web.1), or <service>.<nodeId> for a global service, and error holds only Docker's error, empty for a task that has not failed (such as a running one). The past tasks of one slot share its name, so tell them apart by id. " +
			"The environment must be a Swarm manager: an engine outside a swarm fails with 409 Swarm mode is not enabled, and a worker node with 403 Swarm manager access required. On a remote environment its agent answers from its own engine. " +
			"search matches task name, service name, node hostname, task ID or current state. sort accepts service, node, state, created or updated, and since Arcane v3.5.0 name, nodeName, currentState and desiredState. Paginated with start and limit (20 by default). pagination.totalItems counts the tasks search matched, grandTotalItems every task. " +
			"To list the tasks of one known service, node or stack, use swarm_service.tasks, swarm_node.tasks or swarm_stack.tasks instead.",
		Aliases:        []string{"swarm replicas", "swarm task status", "failed swarm tasks"},
		RelatedActions: []string{"swarm_service.tasks", "swarm_node.tasks", "swarm_stack.tasks", "swarm_service.logs", "swarm.status"},
		Params: map[string]toolutil.ParamNote{
			// pkg/pagination/search.go: lower-cased substring of each accessor.
			"search": {Description: "Case-insensitive text matched within each task's name (such as shop_web.1, since Arcane v3.4.2), service name, node hostname, task ID or current state (a Docker task state such as running, failed, rejected or shutdown). Surrounding spaces are ignored.", Example: exampleServiceName},
			// pkg/pagination/sort.go: the first binding (service) is the
			// fallback and the tie-break, kept ascending.
			"sort":  {Description: "Field to sort by, spelled exactly: service (service name, also used when sort is left out or unknown), node (node hostname), state (the current state), created or updated. Since Arcane v3.5.0 also name, desiredState, and nodeName and currentState, which sort as node and state do. Ties are broken by service name, ascending whatever the order.", Example: "updated"},
			"order": {Description: "Sort direction, asc when left out. Only desc, in lower case, sorts descending: any other value, DESC included, sorts ascending.", Example: "desc"},
			// pkg/pagination/pagination.go paginateItemsFunction.
			"start": {Description: "Index of the first task of the page, counted from 0 after search and sort. A negative value counts as 0, a value at or past the number of matching tasks gives an empty page, and it is ignored when limit is 0 or -1.", Example: 20},
			// pkg/handlerutil PaginationParams.
			"limit": {Description: "Tasks per page, 20 when left out. 0 or -1 returns every task, and a value below -1 falls back to 20.", Example: 100},
		},
		Example: map[string]any{"search": "failed", "sort": "updated", "order": "desc"},
		NextSteps: []string{
			"For a task whose currentState is failed or rejected (Docker's reason is in error), read its service's output with `swarm_service.logs`, passing the task's serviceId, or check the node it was scheduled on (nodeId) with `swarm_node.get`.",
		},
	},
}

// Specs returns the swarm_task domain's catalog actions.
func Specs() []toolutil.ActionSpec {
	return overlay.MustApply(generatedSpecs())
}
