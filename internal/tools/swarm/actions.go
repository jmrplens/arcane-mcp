// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package swarm

import "github.com/jmrplens/arcane-mcp/v3/internal/toolutil"

// Actions of other domains that say which engines there are to join and which
// have joined. A domain package imports no other one, so their IDs are
// written here.
const (
	actionEnvironmentList = "environment.list"
	actionSwarmNodeList   = "swarm_node.list"
)

// Example values the examples share, none of a real cluster. Environment IDs
// are random version 4 UUIDs (Arcane makes them with uuid.New). The join
// token and the unlock key keep only Docker's prefixes, SWMTKN-1 and
// SWMKEY-1: a value with the full shape of a real one is refused by GitHub's
// push protection, for this repository and for anyone who copies it.
// Addresses are in the documentation ranges (RFC 5737): the nodes' in
// 192.0.2.0/24, and the address pools in the other two, since the overlay
// networks carved from them must not overlap the nodes' network. There are
// two pools because one /24 has room for the ingress network alone at the
// default subnetSize. The listen address is the default, every interface on
// Docker's swarm port.
//
//nolint:gosec // G101: example values, not credentials
const (
	exampleListenAddr           = "0.0.0.0:2377"
	exampleAddrPool             = "198.51.100.0/24"
	exampleSecondAddrPool       = "203.0.113.0/24"
	exampleWorkerEnvironmentID  = "cffc0374-aff5-4c25-b9bf-3272a380d284"
	exampleManagerEnvironmentID = "659512cf-4af1-4077-b064-1e8eb7923369"
	exampleJoinToken            = "SWMTKN-1-example-worker-token"
	exampleUnlockKey            = "SWMKEY-1-example-unlock-key"
	exampleManagerAddr          = "192.0.2.10:2377"
	exampleAdvertiseAddr        = "192.0.2.21"
)

// Notes shared by swarm.init, swarm.join and the targets of
// swarm.join_environments, which all end in Docker's swarm init or join
// (backend/internal/swarm/service.go, moby api v1.56 SwarmInitRequest and
// SwarmJoinRequest).
const (
	listenAddrNote    = "Address the engine listens on for swarm management traffic, IP or interface with an optional port (eth0:2377). Left out or blank, Arcane sends 0.0.0.0:2377, and a value without a port uses 2377."
	advertiseAddrNote = "Address other nodes reach this node at, IP or interface with an optional port (192.0.2.21 or eth0:2377). Left out, Docker uses listenAddr's IP when that is a specific address, or else detects it, which fails on a host with several addresses."
	// joinAdvertiseAddrNote: Docker's Join resolves advertiseAddr only when
	// set; the manager learns it from the joining connection otherwise.
	joinAdvertiseAddrNote = "Address other nodes reach this node at, IP or interface with an optional port (192.0.2.21 or eth0:2377). Left out, the manager takes it from the address this engine connects from."
	dataPathAddrNote      = "IP or interface that overlay data traffic between containers uses, to keep it apart from management traffic. Left out, the advertise address is used."
	availabilityNote      = "Availability the node starts with: active takes tasks, pause keeps its running tasks but gets no new ones, drain moves its tasks elsewhere (a manager that runs no workloads). Left out, Docker makes the node active."
)

// specNote describes the swarm spec swarm.init and swarm.spec_update take:
// Docker's SwarmSpec, decoded by Arcane with durations as integer
// nanoseconds (decodeSwarmSpec, swarm/service.go:591-608 at v3.4.1). Docker
// refuses a Name other than default in both init and update
// (daemon/cluster/swarm.go validateAndSanitizeInitRequest and Update,
// errdefs.InvalidParameter, which Arcane answers 400).
const specNote = "Docker's swarm spec, fields as swarm.info returns them: Name, Labels, Orchestration, Raft, Dispatcher, CAConfig, EncryptionConfig, TaskDefaults. Durations are integer nanoseconds. Name may be left out or default, Docker refuses any other with 400. null fails with 400."

// timeoutNote: since v3.2.1 every Docker call of the swarm service runs
// under DockerClientService.Call(ctx, TimeoutSwarm, ...), bounded by the
// swarmOperationTimeout setting (docker/service.go:384-416,
// settings/model.go:250, default 30 seconds, #5161).
const timeoutNote = "Each Docker call it makes gives up after the environment's swarmOperationTimeout setting (30 seconds by default)."

// managerOnlyNote: ensureSwarmManager (swarm/service.go:610-641) maps an
// engine whose node state is not active (a locked one included) to
// ErrSwarmNotEnabled and one without ControlAvailable to
// ErrSwarmManagerRequired, which mapSwarmServiceError
// (swarm/handler.go:265-304) answers 409 and 403.
const managerOnlyNote = "Swarm manager only: 409 Swarm mode is not enabled outside a swarm (a locked manager included), 403 Swarm manager access required on a worker."

// remoteReasonNote: since v3.4.0 (#5358) the manager runs init, join and
// leave of a remote environment itself (nodes.RemoteAction) to record the
// node's role. Since v3.4.2 (#5576) mapSwarmServiceError
// (swarm/handler.go:266-307) keeps the status code of the agent's refusal
// and its detail, with the operation's own text (Failed to initialize
// swarm, Failed to leave swarm) only when the agent sent none, and answers
// an agent that is not connected or an unavailable engine with 503 and the
// reason.
const remoteReasonNote = "On a remote environment (any but \"0\") a refusal keeps the agent's status code and, since Arcane v3.4.2, its reason, and an agent that is not connected answers 503"

// exampleSpec is the spec a fresh swarm reports in swarm.info (Docker's
// defaults: 5 tasks of history, Raft snapshots every 10000 entries, a 5 s
// dispatcher heartbeat, 90-day node certificates), with autolock turned on.
var exampleSpec = map[string]any{
	"Name":          "default",
	"Labels":        map[string]any{},
	"Orchestration": map[string]any{"TaskHistoryRetentionLimit": 5},
	"Raft": map[string]any{
		"SnapshotInterval": 10000, "KeepOldSnapshots": 0, "LogEntriesForSlowFollowers": 500,
		"ElectionTick": 10, "HeartbeatTick": 1,
	},
	"Dispatcher":       map[string]any{"HeartbeatPeriod": 5000000000},
	"CAConfig":         map[string]any{"NodeCertExpiry": 7776000000000000},
	"TaskDefaults":     map[string]any{},
	"EncryptionConfig": map[string]any{"AutoLockManagers": true},
}

// overlay refines the generated declarations of the swarm domain: discovery
// hints, narrative, and handlers for actions with behavior of their own.
// Every claim is read from Arcane v3.4.1: backend/internal/swarm/handler.go,
// module.go and service.go, children/nodes/handler.go and service.go, and
// for Docker's own answers moby's daemon/cluster/swarm.go.
var overlay = toolutil.Overlay{
	// GetSwarmStatus (handler.go:93-113) answers SwarmRuntimeStatus from
	// GetStatus (service.go:266-281): docker info, so enabled is the node
	// state active with a node ID, the cluster ID comes only from a manager
	// and managerNodeId only with ControlAvailable (#5372, #5358). The KV
	// flag answers alone when docker info fails. The route is also an
	// environment aggregate (AggregateStatus at service.go:283-291), which
	// this server does not offer: it refuses a comma in environmentId
	// (toolutil.EnvironmentIDError).
	ActionStatus: {
		Usage: "Cheap check whether an environment's engine is in swarm mode, since Arcane v3.4.0 read from the engine on every call, so it also sees a swarm joined or left with the docker CLI. " +
			"Returns enabled, true for workers as well as managers, and on a manager clusterId, the swarm's ID (the id of swarm.info), and managerNodeId (since Arcane v3.4.0), this engine's own node ID (the nodeId of swarm_node.get). A worker has neither. " +
			"enabled is false outside a swarm, and also while the engine is still joining or is a manager locked after a restart. " +
			"When Arcane cannot read the engine, it answers the last state it stored, with enabled alone. " +
			"swarm.info and the other cluster reads additionally need a manager.",
		Aliases:        []string{"is swarm mode enabled", "is this a swarm manager"},
		RelatedActions: []string{ActionInfo, ActionInit, ActionJoin, ActionUnlock, "swarm_node.get", actionEnvironmentList},
		Example:        map[string]any{"environmentId": exampleManagerEnvironmentID},
		NextSteps: []string{
			"When enabled is false, start a swarm here with `swarm.init` or join an existing one with `swarm.join_environments` called on the manager's environment. If `swarm.init` then answers 409, the engine is still joining or locked, and a locked manager needs `swarm.unlock`.",
			"When managerNodeId is set this engine is a manager: `swarm.info` shows the cluster and its spec, and `swarm_node.get` with managerNodeId as nodeId shows the node.",
			"When enabled is true without clusterId this engine is a worker: read the cluster on the environment of one of its managers.",
		},
	},
	// GetSwarmInfo (handler.go:115-122, service.go:301-314) returns
	// types.NewSwarmInfo: no Version and no JoinTokens.
	ActionInfo: {
		Usage: managerOnlyNote + " " +
			"Returns id (the clusterId of swarm.status), createdAt, updatedAt, rootRotationInProgress and spec (Name, Labels, Orchestration, Raft, Dispatcher, CAConfig, EncryptionConfig.AutoLockManagers, TaskDefaults), the starting point for swarm.spec_update. " +
			"Join tokens are not included (swarm.join_tokens), nor is the version index.",
		RelatedActions: []string{ActionStatus, ActionSpecUpdate, ActionJoinTokens, actionSwarmNodeList},
		Example:        map[string]any{"environmentId": exampleManagerEnvironmentID},
		NextSteps:      []string{"To change the cluster settings, send the returned spec back with only your changes to `swarm.spec_update`: it replaces the whole spec."},
	},
	// InitSwarm (service.go:316-370): on a remote environment the manager
	// has the agent run it and records the node's manager role, else
	// ensureSwarmInactive unless forceNewCluster, then decodeSwarmSpec, CIDR
	// parsing and SwarmInit. forceNewCluster rebuilds the cluster from this
	// engine's Raft state with itself as the only manager, so it replaces
	// state.
	ActionInit: {
		Usage: "Makes this environment's engine the first manager of a new swarm, and fails with 409 when it is already in one (active, pending or locked) unless forceNewCluster is true. Needs the swarm:init permission. " +
			"spec is required: pass {} for Docker's defaults. Duration fields (Dispatcher.HeartbeatPeriod, CAConfig.NodeCertExpiry, ...) are integer nanoseconds, as swarm.info returns them. " +
			"listenAddr defaults to 0.0.0.0:2377. Set advertiseAddr (IP or interface such as eth0) on hosts with several addresses. autoLockManagers, defaultAddrPool (CIDRs), subnetSize and forceNewCluster are optional. " +
			"forceNewCluster (the recovery of a swarm that lost its manager quorum) needs confirmation. " + timeoutNote + " " +
			remoteReasonNote + ". 409 is an engine already in a swarm (this node is already part of a swarm), 400 a spec, pool or address that Arcane or Docker refuses, with the reason (swarm spec is required for a null spec). " +
			"Returns nodeId. Add nodes next with swarm.join_environments or swarm.join_tokens + swarm.join.",
		Aliases:         []string{"docker swarm init", "create a swarm cluster"},
		RelatedActions:  []string{ActionStatus, ActionInfo, ActionJoinTokens, ActionJoinEnvironments, ActionLeave},
		Destructive:     new(true),
		DestructiveWhen: []toolutil.DestructiveCondition{{Param: "forceNewCluster", Values: []any{true}, Default: false}},
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "forceNewCluster rebuilds the swarm from this engine's state with this engine as its only manager: every other manager is dropped from the cluster and has to join again, while services, secrets and configs are kept.",
		},
		Params: map[string]toolutil.ParamNote{
			"spec":             {Description: specNote + " Pass {} for Docker's defaults."},
			"listenAddr":       {Description: listenAddrNote, Example: exampleListenAddr},
			"advertiseAddr":    {Description: advertiseAddrNote, Example: exampleAdvertiseAddr},
			"dataPathAddr":     {Description: dataPathAddrNote, Example: "eth1"},
			"dataPathPort":     {Description: "UDP port of the overlay (VXLAN) data traffic of every node of the new swarm, 1024 to 49151, fixed at init. Left out or 0, Docker uses 4789.", Example: 7789},
			"defaultAddrPool":  {Description: "CIDR pools that overlay networks without a subnet of their own get one from. Arcane clears host bits and fails the call on a value that is not a CIDR. Each of those networks, the ingress network included, takes one subnet of subnetSize, so a single /24 pool at the default of 24 has room for one network. Left out, Docker uses 10.0.0.0/8.", Example: []any{exampleAddrPool, exampleSecondAddrPool}},
			"subnetSize":       {Description: "Prefix length of each overlay subnet carved from the default address pools, 24 for /24 networks. With defaultAddrPool set, Docker uses 24 when it is left out or 0, and refuses a value above 29 or below a pool's own prefix length.", Example: 26},
			"forceNewCluster":  {Description: "Rebuild a single-manager swarm from this engine's existing swarm state, the recovery for a swarm that lost its manager quorum: the other managers are dropped and must join again. It also skips Arcane's 409 check that the engine is not in a swarm yet. true needs confirmation."},
			"autoLockManagers": {Description: "Turn on autolock: a restarted manager stays locked until `swarm.unlock` gets the key that `swarm.unlock_key` returns."},
			"availability":     {Description: availabilityNote, Example: "drain"},
		},
		Example: map[string]any{"environmentId": exampleManagerEnvironmentID, "advertiseAddr": exampleAdvertiseAddr, "spec": map[string]any{}},
		NextSteps: []string{
			"Check with `swarm.status` that enabled is true and managerNodeId is the returned nodeId.",
			"Add nodes with `swarm.join_candidates` and `swarm.join_environments` on this environment, or hand the tokens of `swarm.join_tokens` to `swarm.join` on each new node's environment.",
			"With autoLockManagers set, read the unlock key with `swarm.unlock_key` now and store it: a restarted manager needs it.",
		},
	},
	// JoinSwarm (handler.go:135-149, service.go:372-400): ensureSwarmInactive
	// (409), SwarmJoin, and the token redacted from every error detail
	// (nodes.RedactSwarmJoinToken). On a remote environment the agent joins
	// and the manager then waits for the node's role (nodes.VerifyJoin, six
	// looks a second apart, each bounded at 5 seconds by
	// fetchSwarmNodeIdentityViaAgent), whose failure is a 500 over a join
	// that went through.
	ActionJoin: {
		Usage: "Joins this environment's engine (environmentId from environment.list) to an existing swarm with a token: joinToken is the worker or manager token from swarm.join_tokens on the manager's environment, " +
			"remoteAddrs the manager address(es) host:2377 (managerAddress in swarm_node.list). listenAddr defaults to 0.0.0.0:2377. advertiseAddr, dataPathAddr and availability are optional. Needs swarm:join, and fails with 409 when the engine is already in a swarm (swarm.leave first). " +
			timeoutNote + " " +
			"On a remote environment (any but \"0\") Arcane then asks the engine for its role up to six times, a second apart, each waiting up to 5 seconds for a slow agent. If the engine does not report it, the call fails with 'joined swarm but could not verify the node role' although the engine joined, so check swarm.status before trying again (a second join answers 409). " +
			"Returns only a message, and the node shows up in swarm_node.list once ready. swarm.join_environments does the same without handling tokens and also binds the node to its environment.",
		Aliases:        []string{"docker swarm join", "add node to swarm"},
		RelatedActions: []string{ActionJoinTokens, actionSwarmNodeList, ActionJoinEnvironments, ActionStatus, actionEnvironmentList},
		Params: map[string]toolutil.ParamNote{
			"joinToken":     {Description: "Join token from `swarm.join_tokens` on a manager's environment: the worker token joins this engine as a worker, the manager token as a manager. Arcane removes it from error messages.", Example: exampleJoinToken},
			"remoteAddrs":   {Description: "Addresses of one or more managers of the swarm, host:port on the swarm port (2377 unless changed), as managerAddress in `swarm_node.list` of the manager's environment shows them. They must be reachable from this engine.", Example: []any{exampleManagerAddr}},
			"listenAddr":    {Description: listenAddrNote, Example: exampleListenAddr},
			"advertiseAddr": {Description: joinAdvertiseAddrNote, Example: exampleAdvertiseAddr},
			"dataPathAddr":  {Description: dataPathAddrNote, Example: "eth1"},
			"availability":  {Description: availabilityNote, Example: "active"},
		},
		Example: map[string]any{"environmentId": exampleWorkerEnvironmentID, "joinToken": exampleJoinToken, "remoteAddrs": []any{exampleManagerAddr}},
		NextSteps: []string{
			"The answer is only a message: the node shows up in `swarm_node.list` of the manager's environment, with status ready once Docker has added it.",
			"After a failure, read `swarm.status` of this environment: enabled true means the engine did join.",
			"Link the new node to this environment with `swarm_node.agent_binding_set` on the manager's environment, which `swarm.join_environments` would have done.",
		},
	},
	// GetJoinCandidates (nodes/service.go:830-879)
	// runs on the manager (middleware/environment.go:392): the identity of
	// the manager's engine, its node bindings, and
	// ListSwarmNodeCandidateEnvironments (environment/service.go:1438:
	// visible, enabled, not 0), each typed "agent".
	ActionJoinCandidates: {
		Usage: "Call on the manager's environment to list the Arcane environments swarm.join_environments can add: enabled, visible, not the local environment 0, not the manager itself and not already bound to a node of this swarm. " +
			"Each item has environmentId, environmentName, environmentType (always agent: every remote environment of Arcane v3 is an agent) and status (online, offline, ...). Empty when the environment is not an active swarm manager, and the call fails when Arcane cannot inspect the manager's engine. " +
			"Needs swarm:join on the manager (403 otherwise), and only environments where the caller also has swarm:join are listed. A candidate that is already in another swarm is listed but fails to join.",
		RelatedActions: []string{ActionJoinEnvironments, ActionStatus, actionEnvironmentList, actionSwarmNodeList},
		Example:        map[string]any{"environmentId": exampleManagerEnvironmentID},
		NextSteps:      []string{"Pass the chosen environmentId values, each with a role, as targets to `swarm.join_environments` on this same environment."},
	},
	// GetJoinTokens (service.go:376-392) needs a manager; the route checks
	// swarm:unlock (module.go:205).
	ActionJoinTokens: {
		Usage: "Returns the worker and manager join tokens (SWMTKN-...) of the swarm this environment manages, for swarm.join (with managerAddress from swarm_node.list). Treat them as secrets. " +
			managerOnlyNote + " Arcane checks the swarm:unlock permission for this read. Replace leaked tokens with swarm.join_tokens_rotate.",
		Aliases:        []string{"docker swarm join-token"},
		RelatedActions: []string{ActionJoin, ActionJoinTokensRotate, actionSwarmNodeList},
		Example:        map[string]any{"environmentId": exampleManagerEnvironmentID},
		NextSteps:      []string{"Pass the worker or manager token as joinToken to `swarm.join` on the environment of the engine to add, with the managers' addresses (managerAddress in `swarm_node.list`) as remoteAddrs."},
	},
	// LeaveSwarm (handler.go:151-159, service.go:402-423): ensureSwarmActive
	// (409 for anything not active, locked included) and SwarmLeave, run by
	// the agent on a remote environment, whose recorded manager role the
	// manager then clears. Docker refuses an active manager without force
	// with a notAvailableError, which since v3.4.2 (#5576)
	// mapSwarmServiceError answers 503 with Docker's text (before, 500
	// Failed to leave swarm), and removes the node's task containers
	// (daemon/cluster/swarm.go Leave).
	ActionLeave: {
		Usage: "Takes this environment's engine out of its swarm (docker swarm leave). Docker force-removes the containers of the swarm tasks that ran on it. It answers 409 Swarm mode is not enabled when it is not in a swarm, a locked node included (swarm.unlock first). Needs swarm:leave. " +
			remoteReasonNote + ". " +
			"Docker refuses any manager without force (demote it first with swarm_node.role_change (action demote)), which Arcane answers since Arcane v3.4.2 with 503 and Docker's reason (it names --force), and forcing the last manager out discards the swarm's state. " +
			timeoutNote + " " +
			"The departed node stays in swarm_node.list as down on the remaining managers until swarm_node.delete removes it.",
		Aliases:        []string{"docker swarm leave"},
		RelatedActions: []string{"swarm_node.role_change", "swarm_node.delete", actionSwarmNodeList, ActionStatus},
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "Docker force-removes the containers of this node's swarm tasks and forgets the swarm on this engine. Forcing out the last manager loses the whole swarm: its services, secrets and configs.",
		},
		Params: map[string]toolutil.ParamNote{
			"force": {Description: "Leave even when this engine is a manager, which Docker refuses without force whatever the quorum (demote it first with `swarm_node.role_change` with action demote to leave safely). Forcing the last manager out discards the swarm's state. A locked node (swarm.unlock first) gets Arcane's 409 whatever force says. Default false."},
		},
		Example: map[string]any{"environmentId": exampleWorkerEnvironmentID},
		NextSteps: []string{
			"Check with `swarm.status` on this environment that enabled is false.",
			"On a manager's environment, remove the departed node (now down) with `swarm_node.delete`.",
		},
	},
	// GetNodeIdentity (nodes/handler.go:269-281, nodes/service.go:331-353):
	// docker info of the answering Arcane's own engine, 500 on any error.
	ActionNodeIdentity: {
		Usage: "Not environment-scoped: describes the Docker engine of the Arcane manager answering the request (its local daemon), not a remote environment's. " +
			"Returns swarmNodeId, hostname, role (manager or worker, empty outside a swarm), engineVersion and swarmActive. For a given environment use swarm.status or swarm.info.",
		RelatedActions: []string{ActionStatus, ActionInfo, "swarm_node.get"},
		NextSteps:      []string{"When role is manager, swarmNodeId is the node's ID for `swarm_node.get` on the local environment 0."},
	},
	// GetSwarmUnlockKey (service.go:361-374); Docker answers an empty key
	// when autolock is off.
	ActionUnlockKey: {
		Usage: "Returns unlockKey (SWMKEY-...) of the swarm this environment manages. It is empty when autolock is off (turn it on with EncryptionConfig.AutoLockManagers through swarm.spec_update, or autoLockManagers at swarm.init). " +
			managerOnlyNote + " Needs swarm:unlock. Store it safely: a restarted autolocked manager stays locked until swarm.unlock (or `docker swarm unlock` on the host) is given this key.",
		Aliases:        []string{"docker swarm unlock-key"},
		RelatedActions: []string{ActionUnlock, ActionSpecUpdate, ActionInfo},
		Example:        map[string]any{"environmentId": exampleManagerEnvironmentID},
		NextSteps:      []string{"Store a non-empty unlockKey outside the swarm: after a restart, an autolocked manager stays locked until `swarm.unlock` gets it."},
	},
	// RotateSwarmJoinTokens (service.go:394-425): a manager, the current spec
	// and version sent back with the rotation flags, both when neither is
	// set. The route's action=rotate checks swarm:unlock (module.go:208-225).
	ActionJoinTokensRotate: {
		Usage: "Replaces the swarm's worker join token, manager join token or both: with neither rotateWorkerToken nor rotateManagerToken set, both are rotated. The swarm spec is sent back unchanged. " +
			managerOnlyNote + " Needs swarm:unlock, like swarm.join_tokens. Returns only a message. Nodes already in the swarm are not affected.",
		RelatedActions: []string{ActionJoinTokens},
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "The replaced join tokens stop admitting nodes at once, so a join still holding them fails. Nodes already in the swarm are not affected.",
		},
		Params: map[string]toolutil.ParamNote{
			"rotateWorkerToken":  {Description: "Replace the worker join token. Left false together with rotateManagerToken, Arcane rotates both tokens."},
			"rotateManagerToken": {Description: "Replace the manager join token. Left false together with rotateWorkerToken, Arcane rotates both tokens."},
		},
		Example:   map[string]any{"environmentId": exampleManagerEnvironmentID, "rotateManagerToken": true},
		NextSteps: []string{"The replaced tokens no longer admit new nodes: read the new ones with `swarm.join_tokens` before the next `swarm.join`."},
	},
	// UpdateSwarmSpec (service.go:427-461): a manager, the version index read
	// when 0, then SwarmUpdate. Docker converts the spec into an empty
	// ClusterSpec (daemon/cluster/convert/swarm.go SwarmSpecToGRPC), so what
	// is left out is reset, and AutoLockManagers is always copied.
	ActionSpecUpdate: {
		Usage: "Replaces the whole swarm spec: start from swarm.info's spec, since omitted fields are reset (a left-out duration such as Dispatcher.HeartbeatPeriod becomes 0, left-out Labels are emptied, and autolock turns off when EncryptionConfig.AutoLockManagers is left out). " +
			"Durations are integer nanoseconds, exactly as swarm.info returns them, so its spec can be sent back with only your changes. " +
			managerOnlyNote + " Needs swarm:update. Returns only a message.",
		RelatedActions: []string{ActionInfo, ActionUnlockKey},
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "The whole swarm spec is replaced by the one sent: a field left out is reset (Labels emptied, durations zeroed), and autolock is turned off unless EncryptionConfig.AutoLockManagers is true. A rotate flag also replaces that join token or the unlock key.",
		},
		Params: map[string]toolutil.ParamNote{
			"spec":                   {Description: specNote + " The whole spec is replaced, so start from the spec of `swarm.info`."},
			"version":                {Description: "Version index of the swarm object the change is based on, which Docker uses to refuse a write made over a newer one. Left out or 0, Arcane reads the current index first, the usual choice since `swarm.info` does not return it."},
			"rotateWorkerToken":      {Description: "Also replace the worker join token in this update. Default false."},
			"rotateManagerToken":     {Description: "Also replace the manager join token in this update. Default false."},
			"rotateManagerUnlockKey": {Description: "Also replace the managers' unlock key, used when autolock is on. Default false."},
		},
		Example: map[string]any{"environmentId": exampleManagerEnvironmentID, "spec": exampleSpec},
		NextSteps: []string{
			"After turning EncryptionConfig.AutoLockManagers on or rotating the unlock key, read the key with `swarm.unlock_key` and store it.",
			"After rotating a join token, read the new ones with `swarm.join_tokens`.",
		},
	},
	// UnlockSwarm (service.go:342-359): Arcane passes a locked or active
	// node to Docker, which answers an active manager with notLockedError
	// (Conflict, 409), an active worker with errNoManager (Unavailable,
	// which since v3.4.2 (#5576) mapSwarmServiceError answers 503 with
	// Docker's text, before 500 Failed to unlock swarm) and a wrong key with
	// invalidUnlockKey, whose text holds "invalid" (400 by
	// mapSwarmServiceError's text rule).
	ActionUnlock: {
		Usage: "Unlocks a manager that restarted with autolock on (its swarm state is locked) using key, the SWMKEY-... from swarm.unlock_key read before the restart. environmentId is the locked node's environment. " +
			"A wrong key fails with 400 (swarm could not be unlocked: invalid key provided), an unlocked manager answers 409 'swarm is not locked' (a worker, which is never locked, 503 'This node is not a swarm manager' since Arcane v3.4.2), and a node outside any swarm 409 'Swarm mode is not enabled'. Needs swarm:unlock.",
		RelatedActions: []string{ActionUnlockKey},
		// Docker's UnlockSwarm (moby v28 daemon/cluster/swarm.go:307-357)
		// stops the locked node runner and starts a new one with the key:
		// a wrong key leaves it locked (invalidUnlockKey), the right one
		// decrypts the raft state and the manager rejoins until its next
		// restart. Nothing is deleted.
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "With the right key the manager decrypts its swarm state, the cluster's secrets included, and rejoins the swarm as a manager, so the protection autolock gave it is gone until its next restart. If it restores the managers' quorum, orchestration resumes and Docker may start, stop or move tasks to bring services back to their desired state. Nothing is deleted, and a wrong key leaves the node locked.",
		},
		Params: map[string]toolutil.ParamNote{
			"key": {Description: "Unlock key SWMKEY-1-... of the swarm, from `swarm.unlock_key` read while the manager was still unlocked.", Example: exampleUnlockKey},
		},
		Example:     map[string]any{"environmentId": exampleManagerEnvironmentID, "key": exampleUnlockKey},
		NoNextSteps: "The answer is only a confirmation message: the manager is active again and nothing carries over.",
	},
	// JoinEnvironments (nodes/service.go:512-697)
	// runs on the manager (middleware/environment.go:392): 403/400 checks on
	// every target first, then managers one by one and workers in parallel,
	// each joined through its agent and bound with
	// BindSwarmNodeEnvironment(rebind=true), which moves the target's own
	// binding to another node (environment/children/swarm/service.go:50-53)
	// and clears the binding of another visible environment of this manager
	// to the same node (environment/service.go:1484-1489). That is the
	// move swarm_node.agent_binding_set confirms, so every call asks: no
	// DestructiveWhen can tell a target already in the swarm.
	ActionJoinEnvironments: {
		Usage: "Easy Join: joins Arcane environments (see swarm.join_candidates) to this environment's swarm without exposing join tokens, and binds each to its new node. Leave remoteAddrs empty to use the managers' advertised addresses. " +
			"Needs swarm:join on this manager and on every target (403 otherwise). The manager itself as a target or a role other than worker or manager fails the whole call with 400 before anything joins. " +
			"Managers join first, one at a time, then workers in parallel, and the answer has one result per target: a failure of one does not stop the others. A target already in this swarm is bound to its node (taking that binding from another visible environment of this manager) and reported already_member. " +
			"Arcane remembers each target's swarm state for up to 30 seconds unless it changed it itself, so wait that long after a target left a swarm with the docker CLI. " +
			"Every call needs confirm=true, since a binding can move from another environment.",
		RelatedActions: []string{ActionJoinCandidates, ActionJoin, "swarm_node.agent_binding_set"},
		Destructive:    new(true),
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "Each target is bound to its node with rebind: a target bound to another node is moved, and another visible environment of this manager bound to the same node (such as a second environment on the same engine) loses its binding.",
		},
		Params: map[string]toolutil.ParamNote{
			"remoteAddrs":             {Description: "Manager addresses host:port the targets dial to join, reachable from the target hosts. An empty list makes Arcane use the managerAddress of this swarm's managers (`swarm_node.list`), and fails with 400 when none is known.", Example: []any{exampleManagerAddr}},
			"targets":                 {Description: "Environments to join, one entry each. Managers are joined first, one at a time, then workers in parallel. An empty list joins nothing. The caller needs swarm:join on every target, and the manager's own environment is refused with 400."},
			"targets[].environmentId": {Description: "Environment whose engine joins the swarm, from `swarm.join_candidates` on this manager. A hidden or disabled environment, or one active in another swarm, gets a failed result, and one already in this swarm is bound and reported already_member.", Example: exampleWorkerEnvironmentID},
			"targets[].role":          {Description: "Join as worker or manager: it picks the join token Arcane sends. Any other value fails the whole call with 400.", Example: "worker"},
			"targets[].availability":  {Description: availabilityNote, Example: "active"},
			"targets[].listenAddr":    {Description: listenAddrNote + " Applied on the target's engine.", Example: exampleListenAddr},
			"targets[].advertiseAddr": {Description: "Address other nodes reach the target node at, IP or interface with an optional port (192.0.2.21 or eth0). Left out, the manager takes it from the address the target connects from.", Example: exampleAdvertiseAddr},
			"targets[].dataPathAddr":  {Description: "IP or interface the target uses for overlay data traffic between containers, apart from management traffic. Left out, its advertise address is used.", Example: "eth1"},
		},
		Example: map[string]any{
			"environmentId": exampleManagerEnvironmentID,
			"remoteAddrs":   []any{},
			"targets":       []any{map[string]any{"environmentId": exampleWorkerEnvironmentID, "role": "worker"}},
		},
		NextSteps: []string{
			"Each result has a state: joined and already_member carry the nodeId for `swarm_node.get`, failed carries the error, and joined_unverified means the join went through but Arcane did not see the node in six checks a second apart, so look for it in `swarm_node.list` and, once it is listed, link it to its environment with `swarm_node.agent_binding_set`.",
		},
	},
}

// Specs returns the swarm domain's catalog actions.
func Specs() []toolutil.ActionSpec {
	return overlay.MustApply(generatedSpecs())
}
