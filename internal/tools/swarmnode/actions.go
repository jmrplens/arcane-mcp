// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package swarmnode

import "github.com/jmrplens/arcane-mcp/v3/internal/toolutil"

// Example values the examples share. A swarm node ID is what Docker
// (swarmkit) issues: 25 lowercase base-36 characters. An environment ID is a
// version 4 UUID (uuid.New in Arcane v3.2.1
// backend/internal/environment/service.go:428, CreateEnvironment). Neither
// belongs to a real cluster.
const (
	exampleNodeID        = "6m1ufl2p9q0vtn8e4wcxk3ajd"
	exampleEnvironmentID = "3f2b8c1e-7d4a-4e9b-a6c5-2d8f1b0e9a47"
)

// nodeIDNote describes nodeId on the actions that pass it to Docker, which
// looks the node up itself.
const nodeIDNote = "ID of the swarm node, the id field of `swarm_node.list` on the manager's environment."

// nodeIDBindingNote describes nodeId on agent_binding_set, which compares it
// with the node ID the agent reports, and on agent_deployment_delete, which
// looks it up in Arcane's own records: neither asks Docker, so it must be
// the full ID.
const nodeIDBindingNote = "Full ID of the swarm node, the id field of `swarm_node.list` on the manager's environment. Arcane matches it as given, so a prefix or a hostname does not work here."

// nodeIDResolvedNote describes nodeId on agent_deployment_create, which
// works on the node Docker answers with, whatever names it.
const nodeIDResolvedNote = "ID of the swarm node, the id field of `swarm_node.list` on the manager's environment. Since Arcane v3.5.0 its hostname or a unique prefix of its ID works too: Arcane asks Docker for the node and uses its full ID."

// nodeIDDetachNote describes nodeId on agent_binding_delete, which asks
// Docker only for a nodeId that no visible environment is bound to.
const nodeIDDetachNote = "ID of the swarm node, the id field of `swarm_node.list` on the manager's environment. Since Arcane v3.5.0 its hostname or a unique prefix of its ID works too while the node is in the swarm. For a node removed from the swarm pass the full ID."

// environmentCascade is what Arcane v3.5.0 deletes with an environment
// (backend/internal/environment/service.go:556, DeleteEnvironment), which
// agent_deployment_delete and agent_binding_set's replaceDeployment reach.
const environmentCascade = "its GitOps syncs, federated credentials with their service users, the global variables and (since Arcane v3.5.0) variable providers scoped to it alone, its enrollment token and its role assignments"

// overlay refines the generated declarations of the swarm_node domain: discovery
// hints, narrative, and handlers for actions with behavior of their own.
//
// Arcane v3.2.1 sources: backend/internal/swarm/children/nodes/handler.go
// and service.go (the routes), backend/internal/environment/service.go:1427-1742
// (bindings, the node's agent environment, the enrollment token) and
// backend/internal/middleware/environment.go:355-392 (list, get, the bindings,
// the deployment and reconcile run on the manager even for an agent's
// environment; update, delete, role_change and tasks go to that agent).
var overlay = toolutil.Overlay{
	ActionList: {
		Usage: "The starting point for every nodeId: call it on the environment of a swarm manager. Outside a swarm Arcane answers 409 Swarm mode is not enabled, on a worker 403 Swarm manager access required. " +
			"Each node has id, hostname, name (the node spec's name, when one is set), role, availability, status (ready or down), address, managerStatus (leader or manager), managerAddress, reachability, labels, engineVersion, platform, version and agent: which Arcane environment covers the node, with state (none, pending, offline, connected, mismatched or ambiguous), bindingKind (local, environment or dedicated), environmentId and, while no environment is bound to the node, candidates (enabled agent environments whose agent reports this node). " +
			"While no environment is bound to it, the node the named environment runs on shows bindingKind local with that environment's own ID in environmentId. Once one is bound, as swarm_node.agent_deployment_create does, it shows that one instead, except on the manager's local environment (0), whose own node always shows local and 0. The named environment is never listed as a candidate." +
			"search matches hostname, id, role, status or availability. Sort by hostname, role, status, availability, created or updated, and since Arcane v3.5.0 by engineVersion. Paginate with start and limit (default 20).",
		Aliases:        []string{"docker node ls", "cluster nodes"},
		RelatedActions: []string{ActionGet, ActionTasks, ActionUpdate, "swarm.join_tokens"},
		Example:        map[string]any{"search": "worker", "sort": "hostname", "order": "asc"},
		NextSteps:      []string{"A node whose agent lists exactly one candidate can be bound to that environment with `swarm_node.agent_binding_set`, or every such node at once with `swarm_node.agents_reconcile`."},
	},
	ActionGet: {
		Usage: "nodeId from swarm_node.list, on the manager's environment. An unknown node answers 404. Returns the same fields as the list, the agent binding included. " +
			"Use it to confirm update, promote and demote: role, availability, labels, name and version show the node spec and change at once, while managerStatus and reachability follow when Docker has finished the role change.",
		Aliases:        []string{"docker node inspect"},
		RelatedActions: []string{ActionList, ActionTasks, ActionUpdate},
		Params: map[string]toolutil.ParamNote{
			"nodeId": {Description: nodeIDNote, Example: exampleNodeID},
		},
		Example:   map[string]any{"nodeId": exampleNodeID},
		NextSteps: []string{"Once a worker that left with `swarm.leave` shows status down, remove it from the swarm with `swarm_node.delete`. A manager must first be demoted with `swarm_node.role_change` with action demote: Docker refuses to remove a manager, even with force."},
	},
	ActionTasks: {
		Usage: "nodeId from swarm_node.list, on a manager's environment. Lists the tasks Docker has scheduled on that node, including finished and shut-down ones still in task history (compare desiredState and currentState): id, name, serviceId, serviceName, nodeName, slot, desiredState, currentState, error, containerId and image. " +
			"search matches the task name, service name, node hostname, id or currentState. Sort by service, node, state, created or updated, and since Arcane v3.5.0 by name or desiredState. Use swarm_service.tasks for one service across nodes.",
		Aliases:        []string{"docker node ps"},
		RelatedActions: []string{ActionList, "swarm_task.list", "swarm_service.tasks"},
		Params: map[string]toolutil.ParamNote{
			"nodeId": {Description: "ID of the swarm node whose tasks to list, the id field of `swarm_node.list`.", Example: exampleNodeID},
		},
		Example:   map[string]any{"nodeId": exampleNodeID, "sort": "service"},
		NextSteps: []string{"For a task with an error or a failed currentState, read its service's output with `swarm_service.logs`, using the task's serviceId."},
	},
	ActionUpdate: {
		Usage: "nodeId from swarm_node.list, on a manager's environment. Changes only the fields the call sends: availability (active, pause or drain), role (manager or worker), name and labels, and version defaults to the node's current one. " +
			"Two changes need confirm=true: availability drain shuts down every task on the node (replicated services start replacements on other nodes, global services lose theirs), and role worker demotes a manager as swarm_node.role_change does. " +
			"labels replace the node's whole label set: pass the current ones from swarm_node.get with yours, {} clears them. Returns only a message: check with swarm_node.get.",
		Aliases:        []string{"docker node update", "drain node"},
		RelatedActions: []string{ActionGet, ActionList, ActionRoleChange},
		// Absent, availability and role keep the node's current value, which
		// changes nothing: the empty Default matches no destructive value.
		// labels replace the set but stay readable from swarm_node.get, so
		// they confirm no more than swarm_config.update's and
		// swarm_secret.update's labels do.
		DestructiveWhen: []toolutil.DestructiveCondition{
			{Param: "availability", Values: []any{"drain"}, Default: ""},
			{Param: "role", Values: []any{"worker"}, Default: ""},
		},
		ConfirmNote: &toolutil.ConfirmNote{Text: "Depending on what the call sends: availability drain shuts down every task on the node (global services lose theirs, replicated ones restart elsewhere), and role worker demotes a manager, so the swarm tolerates fewer manager failures."},
		Params: map[string]toolutil.ParamNote{
			"nodeId":       {Description: nodeIDNote, Example: exampleNodeID},
			"availability": {Description: "Scheduling availability: active, pause (no new tasks on the node) or drain (no new tasks, and its running tasks shut down: a replicated service starts replacements on other nodes, a global service runs one task fewer). drain needs confirm=true. Left out keeps the current one.", Example: "drain"},
			"role":         {Description: "Swarm role, manager or worker, as `swarm_node.role_change` sets it. worker on a manager demotes it and needs confirm=true. Left out keeps the current role.", Example: "worker"},
			"name":         {Description: "Name of the node spec, shown as name by `swarm_node.get`. It is not the hostname, which the node's daemon reports. Left out keeps the current one, an empty string clears it.", Example: "edge-worker-1"},
			"labels":       {Description: "User labels of the node, label name to string value, as placement constraints such as node.labels.zone==eu read them. Replaces the whole set: pass the current labels from `swarm_node.get` with your changes. An empty object removes them all, left out keeps them.", Example: map[string]any{"zone": "eu-west", "disk": "ssd"}},
			"version":      {Description: "Version index of the Docker node object, for optimistic concurrency: the version field of `swarm_node.get`. Docker refuses an update whose index is no longer the node's current one. Left out or 0 uses the current version, read just before the update."},
		},
		Example:   map[string]any{"nodeId": exampleNodeID, "availability": "pause"},
		NextSteps: []string{"The answer is only a message: read the node back with `swarm_node.get`. After a drain, `swarm_node.tasks` shows its tasks shutting down, and `swarm_service.tasks` the replacements of replicated services on other nodes."},
	},
	ActionRoleChange: {
		Usage:           "Changes a node's swarm role, as action says: promote makes a worker a manager, demote turns a manager back into a worker (and needs confirm=true). nodeId from swarm_node.list, on a manager's environment. role shows the new value at once (it is the node spec): after a promote poll swarm_node.get until reachability is reachable, after a demote managerStatus empties once Docker has finished. Docker refuses to demote the last manager. Keep an odd number of managers, since quorum needs a majority of them.",
		Aliases:         []string{"docker node promote", "docker node demote"},
		RelatedActions:  []string{ActionList, ActionGet, ActionUpdate},
		DestructiveWhen: []toolutil.DestructiveCondition{{Param: "action", Values: []any{"demote"}}},
		ConfirmNote:     &toolutil.ConfirmNote{Text: "Demoting takes the manager out of the swarm's Raft quorum: with fewer managers the swarm tolerates fewer failures, and a swarm whose managers lose their majority can no longer be changed."},
		Params: map[string]toolutil.ParamNote{
			"nodeId": {Description: "ID of the node, the id field of `swarm_node.list`: a worker to promote or a manager to demote.", Example: exampleNodeID},
			"action": {Description: "promote makes the worker a manager, demote makes the manager a worker (needs confirm=true).", Example: "promote"},
		},
		Example:   map[string]any{"nodeId": exampleNodeID, "action": "promote"},
		NextSteps: []string{"Poll `swarm_node.get` until reachability is reachable before counting a promoted manager toward quorum, or until managerStatus is empty after a demote."},
	},
	ActionDelete: {
		Usage: "A node that is not down is refused unless force is true, and the removed node's daemon still believes it is in the swarm until it leaves. A manager is refused even with force: demote it first with swarm_node.role_change. " +
			"nodeId from swarm_node.list, on a manager's environment. The clean order is swarm.leave on the node's own environment, wait for status down in swarm_node.get, then delete. An environment bound to the node stays bound (detach it with swarm_node.agent_binding_delete).",
		Aliases:        []string{"docker node rm"},
		RelatedActions: []string{ActionList, ActionGet, ActionRoleChange, "swarm.leave", ActionAgentBindingDelete},
		ConfirmNote:    &toolutil.ConfirmNote{Text: "The node leaves the swarm for good: replicated services move its tasks to other nodes, and it comes back only by joining again with a join token. A node removed with force while still up believes it is in the swarm until it leaves."},
		Params: map[string]toolutil.ParamNote{
			"nodeId": {Description: nodeIDNote, Example: exampleNodeID},
			"force":  {Description: "Remove the node even when it is not down. Without it (default false) Docker refuses to remove a node that is still up. It does not remove a manager: demote it with `swarm_node.role_change` first. The removed node's daemon keeps believing it is in the swarm until it leaves.", Example: true},
		},
		Example:   map[string]any{"nodeId": exampleNodeID},
		NextSteps: []string{"An environment bound to the removed node stays bound: detach it with `swarm_node.agent_binding_delete`. After a forced removal, run `swarm.leave` on the node's own environment so its daemon leaves too."},
	},
	ActionAgentBindingSet: {
		Usage: "Records that an existing agent environment is the Arcane agent of this node. nodeId from swarm_node.list, environmentId is the manager's environment, and the environment to attach goes in body.environmentId (from environment.list or the node's agent.candidates). " +
			"Arcane first asks that environment's agent for its swarm identity (cached for 30 seconds), so it must be visible, enabled, connected and report exactly this node ID. Otherwise, or when the binding is refused, Arcane answers 400 with its reason. The local environment cannot be bound: it covers the manager's own node by itself. " +
			"body.rebind moves a binding (the environment is bound to another node, or the node already has another visible environment), body.replaceDeployment also deletes a legacy hidden agent environment of the node. Every call needs confirm=true, since those two change other environments. Returns the node with its updated agent.",
		RelatedActions: []string{ActionList, "environment.list", ActionAgentBindingDelete, ActionAgentsReconcile, ActionGet, "swarm.join_environments"},
		ConfirmNote:    &toolutil.ConfirmNote{Text: "With rebind the environment leaves the node it was bound to and the node's other visible environment is unbound. With replaceDeployment the node's legacy hidden agent environment, if any, is deleted with " + environmentCascade + ". A call with neither only adds the binding."},
		Params: map[string]toolutil.ParamNote{
			"nodeId":                 {Description: nodeIDBindingNote, Example: exampleNodeID},
			"body":                   {Description: "The environment to bind to the node: environmentId, and the flags rebind and replaceDeployment."},
			"body.environmentId":     {Description: "ID of the visible, enabled agent environment to bind, from `environment.list` or agent.candidates of the node in `swarm_node.get`. Arcane asks its agent for its swarm identity first: it must answer and report an active swarm with exactly this nodeId, else 400.", Example: exampleEnvironmentID},
			"body.rebind":            {Description: "Allow moving a binding. Without it Arcane refuses with 400 when this environment is bound to another node or the node already has another visible environment. With it, the environment leaves its other node and the node's other visible binding is cleared. Default false.", Example: true},
			"body.replaceDeployment": {Description: "Also delete the node's legacy hidden (dedicated) agent environment after binding, as `swarm_node.agent_deployment_delete` does. Nothing happens when the node has none. Default false.", Example: true},
		},
		Example:     map[string]any{"nodeId": exampleNodeID, "body": map[string]any{"environmentId": exampleEnvironmentID}},
		NoNextSteps: "The answer is the node with its updated agent binding, which already shows the result.",
	},
	ActionAgentBindingDelete: {
		Usage: "Clears every visible environment bound to the node under this manager environment (nodeId from swarm_node.list, environmentId is the manager's environment). The environments themselves, their agents and tokens are kept, and a legacy hidden registration is not touched (use swarm_node.agent_deployment_delete). " +
			"A nodeId that no visible environment is bound to is looked up in the swarm first, so a hostname or an ID prefix finds its node. Success does not prove there was a binding: a node with none and a node the swarm does not know answer it too. When the environment cannot look the node up, the call fails with its reason (409 outside a swarm, 403 on a worker, 503 for an agent that is not connected).",
		RelatedActions: []string{ActionGet, ActionAgentBindingSet, ActionAgentDeploymentDelete},
		Params: map[string]toolutil.ParamNote{
			"nodeId": {Description: nodeIDDetachNote, Example: exampleNodeID},
		},
		Example:     map[string]any{"nodeId": exampleNodeID},
		NoNextSteps: "The answer is only a confirmation message: the binding is cleared and the environment itself is kept as it was.",
	},
	ActionAgentDeploymentCreate: {
		Usage: "Registers an agent environment for the node, or reuses the one already bound to it under this manager environment (a visible one before a legacy hidden one), and returns docker run and compose snippets that start its agent. nodeId from swarm_node.list: Docker must know the node, else 404. " +
			"A new environment is a normal visible one, pending until its agent enrolls, named after the node's hostname, with apiUrl agent://swarm-node- and the first 12 characters of the node ID: remove it with environment.delete. Arcane creates it even for a node another environment already covers (the manager's own node, or an agent listed in agent.candidates). " +
			"Every call mints a new single-use enrollment token bound to the environment (named after it in environment.enrollment_token_list), replacing the environment's previous enrollment token: one still unused stops working, while an agent that already enrolled keeps its own agent token. The result holds dockerRun, dockerCompose, enrollmentToken, environmentId and the node's agent status.",
		RelatedActions: []string{ActionList, ActionAgentBindingDelete, "environment.delete", "environment.enrollment_token_list", ActionGet},
		Params: map[string]toolutil.ParamNote{
			"nodeId": {Description: nodeIDResolvedNote, Example: exampleNodeID},
		},
		Example:   map[string]any{"nodeId": exampleNodeID},
		NextSteps: []string{"Run the returned dockerRun or dockerCompose on the node's host. They hold a single-use enrollment token, so keep them private. Once the agent connects, agent.state turns connected in `swarm_node.get`."},
	},
	ActionAgentDeploymentDelete: {
		Usage: "Deletes the node's legacy hidden (dedicated) agent environment under this manager environment, with everything an environment deletion takes. Arcane creates no hidden environments itself: agent_deployment_create makes a visible one, which this leaves (undo it with environment.delete and its environmentId). " +
			"nodeId from swarm_node.list. Arcane does not ask Docker, so it answers success for any nodeId, and when the node has no hidden registration.",
		RelatedActions: []string{"environment.delete", ActionAgentBindingDelete, ActionGet},
		ConfirmNote:    &toolutil.ConfirmNote{Text: "Deletes the node's hidden agent environment, if any, with " + environmentCascade + ", and disconnects its agent for good."},
		Params: map[string]toolutil.ParamNote{
			"nodeId": {Description: nodeIDBindingNote, Example: exampleNodeID},
		},
		Example:     map[string]any{"nodeId": exampleNodeID},
		NoNextSteps: "The answer is only a confirmation message: the hidden registration, if any, is gone and nothing carries over.",
	},
	ActionAgentsReconcile: {
		Usage: "Binds every node of the swarm that exactly one visible, enabled agent environment reports as its own (agent.candidates with one entry) to that environment, without rebinding: a node already bound, an ambiguous node (several candidates), a mismatched one and a candidate already bound to another node are left as they are. " +
			"Call on the manager's environment, which is never a candidate itself: this call does not bind the node it runs on, whose result names that environment (bindingKind local in swarm_node.get) unless another one is already bound to the node. " +
			"results lists every node with nodeId, state and environmentId (state connected for a node it just bound) and, for one still unbound, candidates to resolve with swarm_node.agent_binding_set.",
		RelatedActions: []string{ActionList, ActionAgentBindingSet, ActionGet},
		Example:        map[string]any{},
		NextSteps:      []string{"A node left with several candidates (state ambiguous) needs a choice: bind one of them with `swarm_node.agent_binding_set`."},
	},
}

// Specs returns the swarm_node domain's catalog actions.
func Specs() []toolutil.ActionSpec {
	return overlay.MustApply(generatedSpecs())
}
