// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package network

import "github.com/jmrplens/arcane-mcp/v3/internal/toolutil"

// Example values the examples share. A network ID is the 64 lower-case hex
// characters Docker assigns and network.list returns (this one is random),
// container IDs have the same shape, names follow Docker's naming rule, and
// addresses come from the documentation ranges 192.0.2.0/24 (RFC 5737) and
// 2001:db8::/32 (RFC 3849). The gateway, the reserved and the static address
// lie in the subnet and outside the range Docker assigns from. Subnets and
// ranges are CIDR prefixes and gateways and static addresses plain
// addresses, the forms Arcane v3.2.1 parses with
// netip.ParsePrefix and netip.ParseAddr (kit.getarcane.app v0.8.0
// mapping/mapping.go for the create options, backend/internal/network/
// service.go:227-234 for a connect). Environment "0" is Arcane's local Docker
// environment. A label filter names a key Compose sets on its networks.
const (
	exampleNetworkID     = "eb7443ba2f06818a8b378d1ba2e1052865d82e94cbf43ed65b71f2b13a3ff01f"
	exampleNetworkName   = "frontend-net"
	exampleContainerName = "web-frontend"
	exampleSubnet        = "192.0.2.0/24"
	exampleGateway       = "192.0.2.1"
	exampleIPRange       = "192.0.2.128/25"
	exampleReservedIPv4  = "192.0.2.5"
	exampleStaticIPv4    = "192.0.2.10"
	exampleStaticIPv6    = "2001:db8:28::10"
	exampleEnvironmentID = "0"
	exampleLabelFilter   = "com.docker.compose.project=web"
)

// Notes the network actions share. networkId goes to the Docker API
// (NetworkInspect, NetworkRemove, NetworkConnect, NetworkDisconnect), which
// takes a full ID, a unique ID prefix or a name. containerId likewise.
const (
	networkIDNote   = "ID or name of the network, from `network.list` (its id or name)."
	containerIDNote = "ID or name of the container, from `container.list` (its id or one of its names)."
	// timeoutNote: every Docker call of the network service runs under
	// dockerInternal.TimeoutNetwork, the networkOperationTimeout setting
	// (Arcane v3.2.1 #5161, backend/internal/docker/service.go:397-415,
	// settings/model.go:247).
	timeoutNote = " Each Docker call is bounded by the networkOperationTimeout setting (seconds, default 30, see `settings.environment_update`)."
	// docker403Note: a refusal of Docker's own, which Arcane answers with
	// Docker's status and message (common.ClassifyDockerError,
	// common/errors.go:172). The answer is that of the environment's agent.
	docker403Note = "Arcane answers 403 with Docker's message, which is not about this credential's permissions"
)

// overlay refines the generated declarations of the network domain: discovery
// hints, narrative, and handlers for actions with behavior of their own.
var overlay = toolutil.Overlay{
	ActionList: {
		Rendering:      toolutil.RenderHint{Columns: []string{"id", "name", "driver", "scope", "inUse", "isDefault"}, Empty: "No networks match. If search or inUse was set, drop it to widen the list. Docker's default networks always exist, so an empty list without filters means the environmentId is not the host you meant (see `environment.list`)."},
		Usage:          "Pages through the environment's Docker networks (start, limit, default 20). search matches name, driver, scope, ID, subnet and gateway, sort takes name, driver, scope, created, inUse, subnet or gateway. inUse=true keeps networks a container (running or stopped) uses plus Docker's default networks, inUse=false the unused non-default ones. label keeps networks carrying a label key, or key=value. Each item gives id, name, driver, scope, created, options, ipam, labels, inUse and isDefault. The response counts always cover every network the caller may list, ignoring search, inUse and label, and treat default networks as in use. A caller whose grant covers only some networks or projects sees only those networks.",
		Aliases:        []string{"docker network ls"},
		RelatedActions: []string{ActionGet, ActionCounts, ActionTopology, ActionCreate},
		Params: map[string]toolutil.ParamNote{
			"search": {Description: "Text matched, case-insensitively, as a substring of each network's name, driver, scope, id, subnets and gateways.", Example: "bridge"},
			"sort":   {Description: "Field to sort by: name, driver, scope, created, inUse (networks in use or default first), subnet or gateway. Left out or unknown, the list is sorted by name.", Example: "created"},
			"inUse":  {Description: "true keeps networks a container (running or stopped) references plus Docker's default networks bridge, host, none and ingress. false keeps the other networks. Any other value, or none, filters nothing.", Example: "false"},
			"label":  {Description: "Label filter: a key alone keeps the networks that carry that label with any value, key=value only those whose value is exactly that (the whole text after the first = is the value, commas included). Empty filters nothing.", Example: exampleLabelFilter},
		},
		Example:   map[string]any{"inUse": "false", "sort": "created", "order": "desc"},
		NextSteps: []string{"Pass a network's id to `network.get` for its connected containers and addresses, which this list does not show. Rows with inUse and isDefault both false are networks no container references. `network.prune` removes those but also every network only stopped containers use (shown here as inUse true), so when stopped containers matter remove the unused rows one by one with `network.delete`."},
	},
	ActionCounts: {
		Usage:          "Returns inuse, unused and total for the environment's networks, a cheap overview before network.prune. unused counts the non-default networks no container (running or stopped) references, inuse is total minus unused (so the default networks bridge, host, none and ingress count as in use), and inuse plus unused equals total. Use network.list for the networks themselves.",
		RelatedActions: []string{ActionList, ActionPrune},
		Example:        map[string]any{"environmentId": exampleEnvironmentID},
		NextSteps:      []string{"When unused is above 0, list those networks with `network.list` and inUse false, then remove them one by one with `network.delete`. `network.prune` removes them all at once but also removes networks only stopped containers use, which count as inuse here, so use it only when no stopped container needs its networks."},
	},
	ActionCreate: {
		Usage:          "Creates a network. name is needed in practice: left out or blank, Arcane answers 400 network name is required. options is optional: driver (Docker uses bridge when empty, and overlay needs a Swarm manager), labels, internal (no outside access), attachable, ingress, enableIPv4, enableIPv6, options (driver options) and ipam {driver, options, config: [{subnet, gateway, ipRange, auxAddress}]} for fixed subnets. A subnet, range or address that does not parse gives 400 before Docker is called, a name already taken 409. For the name of a network Docker makes itself, such as none, " + docker403Note + ". Returns the new network id, Docker's warning if any, and the activityId of the finished create, for network.container_attachment (action connect) or network.get." + timeoutNote,
		Aliases:        []string{"docker network create"},
		RelatedActions: []string{ActionList, ActionContainerAttachment, ActionGet},
		Params: map[string]toolutil.ParamNote{
			"name":                             {Description: "Name of the new network. Optional in the schema, but Arcane refuses a missing or blank one with 400 network name is required. Docker Engine 25 (API 1.44) and later refuse a name another network already has, which Arcane returns as 409. Older engines create a second network with the same name.", Example: exampleNetworkName},
			"options":                          {Description: "Create options of the network. Left out or {}, Docker creates a bridge network with a subnet from the daemon's default address pools."},
			"options.driver":                   {Description: "Network driver, such as bridge, overlay (needs the Docker host to be a Swarm manager), macvlan or ipvlan. Left out or empty, Docker uses bridge.", Example: "bridge"},
			"options.checkDuplicate":           {Description: "Has no effect: Docker's client create options in Arcane v3.2.1 have no such field, so it is dropped when they are built, and Docker Engine API 1.44 and later always refuse a duplicate name."},
			"options.enableIPv4":               {Description: "false creates a network without IPv4 (Docker Engine 28 and later), which needs enableIPv6 true: with both off Docker refuses it with 400 IPv4 or IPv6 must be enabled. Left out, IPv4 is on."},
			"options.ingress":                  {Description: "true creates the Swarm routing-mesh network: it needs driver overlay on a Swarm manager, and Docker keeps only one ingress network, so the existing one must be removed first. Not for ordinary networks."},
			"options.internal":                 {Description: "true makes the network internal: containers on it reach each other but have no route to outside networks. Left out or false, the network is not internal."},
			"options.options":                  {Description: "Driver options as key to string value, such as com.docker.network.bridge.name for bridge or parent for macvlan and ipvlan. Left out, the driver's defaults apply.", Example: map[string]any{"com.docker.network.bridge.name": "br-frontend"}},
			"options.ipam":                     {Description: "Address management of the network: the IPAM driver, its options and the address pools. Left out, Docker's built-in IPAM driver picks a free subnet."},
			"options.enableIPv6":               {Description: "true enables IPv6 on the network (give an IPv6 subnet in ipam.config, or the daemon's default pools apply). false or left out sends nothing, so the daemon's default applies."},
			"options.attachable":               {Description: "For an overlay network: true lets standalone containers (not only Swarm services) be attached, for example with `network.container_attachment` with action connect."},
			"options.labels":                   {Description: "Labels to set on the network, as key to string value, shown in labels by `network.list` and `network.get`.", Example: map[string]any{"com.example.team": "web"}},
			"options.ipam.driver":              {Description: "IPAM driver that hands out the network's subnets and addresses. Left out or empty, Docker uses its built-in driver named default."},
			"options.ipam.options":             {Description: "Options passed to the IPAM driver, as key to string value. Left out, none are passed."},
			"options.ipam.config":              {Description: "Address pools of the network, usually one IPv4 entry plus one IPv6 entry when enableIPv6 is true. Left out, Docker picks a free subnet from the daemon's default address pools."},
			"options.ipam.config[].subnet":     {Description: "Subnet of the pool in CIDR notation. Docker refuses a subnet that overlaps one another network already uses. Empty lets Docker pick one. A value that does not parse as a CIDR prefix gives 400 before Docker is called.", Example: exampleSubnet},
			"options.ipam.config[].gateway":    {Description: "Gateway address inside the subnet, a plain address without prefix length. Empty lets Docker pick one (the bridge driver takes the subnet's first address). A value that does not parse as an address gives 400 before Docker is called.", Example: exampleGateway},
			"options.ipam.config[].ipRange":    {Description: "Part of the subnet, in CIDR notation, from which Docker assigns container addresses automatically. Empty uses the whole subnet. A value that does not parse as a CIDR prefix gives 400.", Example: exampleIPRange},
			"options.ipam.config[].auxAddress": {Description: "Addresses inside the subnet that Docker must not assign to containers, as host name to plain address. A value that does not parse as an address gives 400.", Example: map[string]any{"router": exampleReservedIPv4}},
		},
		Example: map[string]any{
			"name": exampleNetworkName,
			"options": map[string]any{
				"driver": "bridge",
				"labels": map[string]any{"com.example.team": "web"},
				"ipam":   map[string]any{"config": []any{map[string]any{"subnet": exampleSubnet, "gateway": exampleGateway, "ipRange": exampleIPRange}}},
			},
		},
		NextSteps: []string{"Attach containers with `network.container_attachment` with action connect, passing the returned id as networkId. A non-empty warning means Docker created the network but flagged something about the options."},
	},
	ActionDelete: {
		Usage:          "Removes one network. networkId takes the ID, a unique ID prefix or the name from network.list, and an unknown one gives 404. Docker refuses while running or paused containers are connected (disconnect them with network.container_attachment (action disconnect) first), but a network only stopped containers reference is removed and those containers then fail to start, so check inUse in network.list first. Docker never removes the default bridge, host or none networks. For both refusals " + docker403Note + ". Use network.prune to remove every unused network at once." + timeoutNote,
		Aliases:        []string{"docker network rm"},
		RelatedActions: []string{ActionList, ActionContainerAttachment, ActionPrune},
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "A network that only stopped containers reference is removed too, and those containers then fail to start until they are attached to another network.",
		},
		Params: map[string]toolutil.ParamNote{
			"networkId": {Description: networkIDNote, Example: exampleNetworkID},
		},
		Example:     map[string]any{"networkId": exampleNetworkID},
		NoNextSteps: "The answer is a confirmation message and the ID of an activity that has already finished: the network is gone and nothing carries over.",
	},
	ActionGet: {
		Rendering:      toolutil.RenderHint{KeyFields: []string{"id", "name", "driver", "scope", "internal", "attachable"}},
		Usage:          "Inspects one network. networkId takes the ID, a unique ID prefix or the name from network.list, and an unknown network gives 404. Returns driver, scope, created, ipam (subnets, gateways), options, labels, internal, attachable, ingress, enableIPv4, enableIPv6, Docker's raw containers map and containersList, one entry per running or paused connected container (Docker lists no stopped ones) with id, name, endpointId, ipv4Address and ipv6Address (each with its prefix length, as 172.19.0.2/16) and macAddress, sorted by name or with sort=ip by address (order asc or desc).",
		Aliases:        []string{"docker network inspect"},
		RelatedActions: []string{ActionList, ActionTopology, ActionContainerAttachment},
		Params: map[string]toolutil.ParamNote{
			"networkId": {Description: networkIDNote, Example: exampleNetworkID},
			"sort":      {Description: "Order of containersList: ip sorts by IPv4 address (IPv6 when a container has none), any other value or none by container name, case-insensitively.", Example: "ip"},
			"order":     {Description: "Direction of the containersList sort: desc for descending, any other value or none for ascending.", Example: "desc"},
		},
		Example:   map[string]any{"networkId": exampleNetworkID, "sort": "ip"},
		NextSteps: []string{"To detach a container listed in containersList (running containers only), pass its id or name to `network.container_attachment` with action disconnect. To attach another one, use action connect with this networkId."},
	},
	ActionPrune: {
		Usage:          "Deletes every non-default network without a running or paused container (Docker keeps its default bridge, host and none networks), including networks only stopped containers use, which network.list shows as inUse, and returns networksDeleted (names) and the activityId of the finished prune. network.counts and network.list inUse=false therefore show only part of what goes. It takes no filter: every such network of the environment goes. Use network.delete for a single network or system.prune_all to prune containers, images and volumes too." + timeoutNote,
		Aliases:        []string{"docker network prune"},
		RelatedActions: []string{ActionCounts, ActionList, ActionDelete, "system.prune_all"},
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "Every user-defined network of the environment without a running or paused container goes, also those only stopped containers use (shown as in use by the list and the counts), and those containers then fail to start.",
		},
		Example:     map[string]any{"environmentId": exampleEnvironmentID},
		NoNextSteps: "The answer lists the removed networks in networksDeleted with the ID of an activity that has already finished: the networks are gone and nothing carries over.",
	},
	ActionContainerAttachment: {
		Usage:           "Attaches a container to a network or detaches it, without recreating it, as action says. networkId from network.list or network.create, containerId (ID or name) from container.list. connect attaches an existing container, running or stopped: aliases adds network-scoped DNS names, ipv4Address/ipv6Address request a static address, which Docker allows only on a network with a configured subnet (400 otherwise, and a malformed address gives 400 before Docker is called). disconnect detaches it, running or stopped, and needs confirm=true: the endpoint goes with its static address and aliases. force=true lets Docker remove a stale endpoint of a container that no longer exists. For a container already connected " + docker403Note + ", and for one not connected on disconnect it answers 500 with Docker's message. Verify with network.get containersList or container.get." + timeoutNote,
		Aliases:         []string{"docker network connect", "docker network disconnect"},
		RelatedActions:  []string{"container.list", ActionGet, ActionDelete},
		Destructive:     new(true),
		DestructiveWhen: []toolutil.DestructiveCondition{{Param: "action", Values: []any{"disconnect"}}},
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "Detaching drops the container's endpoint on this network with its address and aliases: a running container loses that network at once, a stopped one no longer joins it when started, and a later connect restores aliases or a static address only when they are passed again.",
		},
		Params: map[string]toolutil.ParamNote{
			"networkId":   {Description: "ID or name of the network, from `network.list` or the id returned by `network.create`.", Example: exampleNetworkID},
			"action":      {Description: "connect attaches the container, disconnect detaches it and needs confirm=true.", Example: "connect"},
			"containerId": {Description: containerIDNote + " With action disconnect and force true it may also name a container that no longer exists, whose leftover endpoint is then removed (404 when there is none).", Example: exampleContainerName},
			"ipv4Address": {Description: "With action connect, a static IPv4 address for the container on this network, a plain address without prefix length inside one of the network's subnets (ipam.config in `network.get`). Empty lets Docker assign one. A value that does not parse as an address gives 400 before Docker is called.", Example: exampleStaticIPv4},
			"ipv6Address": {Description: "With action connect, a static IPv6 address for the container on this network, a plain address without prefix length inside one of the network's IPv6 subnets (ipam.config in `network.get`). Empty lets Docker assign one if the network has IPv6. A value that does not parse as an address gives 400 before Docker is called.", Example: exampleStaticIPv6},
			"aliases":     {Description: "With action connect, extra DNS names under which other containers on this network reach the container, valid on this network only.", Example: []any{"web", "frontend"}},
			"force":       {Description: "With action disconnect, true lets Docker remove the endpoint even when the container no longer exists (a stale endpoint). Not needed for a running or stopped container, which disconnects without it. Ignored by connect."},
		},
		Example:   map[string]any{"networkId": exampleNetworkID, "action": "connect", "containerId": exampleContainerName, "aliases": []any{"web"}, "ipv4Address": exampleStaticIPv4},
		NextSteps: []string{"After a connect the answer does not show the address the container got: for a running container, read its entry in containersList of `network.get`. After a disconnect, if the network itself should go, remove it with `network.delete` once no other container references it."},
	},
	ActionTopology: {
		Usage:          "Takes no parameters and returns the environment's network graph, built from Docker on every call: nodes of type network (metadata driver, scope, isDefault) and container (metadata status, image), and edges from a network id (source) to a connected container id (target) with that container's ipv4Address/ipv6Address, each with its prefix length (172.19.0.2/16). Only running or paused containers attached to some network appear (stopped ones have no live endpoints). Nodes are sorted by type then name. Use network.get for one network in detail.",
		Aliases:        []string{"network map"},
		RelatedActions: []string{ActionList, ActionGet, "container.get"},
		Example:        map[string]any{"environmentId": exampleEnvironmentID},
		NextSteps:      []string{"Pass a network node's id to `network.get` for its subnets and options, or a container node's id to `container.get` for that container's details."},
	},
}

// Specs returns the network domain's catalog actions.
func Specs() []toolutil.ActionSpec {
	return overlay.MustApply(generatedSpecs())
}
