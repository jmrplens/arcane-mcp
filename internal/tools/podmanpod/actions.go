// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package podmanpod

import "github.com/jmrplens/arcane-mcp/v3/internal/toolutil"

// podIDNote describes the podId every action on one pod takes: Arcane passes
// it to Podman's libpod API as a name or an ID, path-escaped
// (backend/pkg/podman/pods.go at v3.2.1), and Podman's 404 comes back as
// a 404 (pkg/podman/client.go do).
const podIDNote = "Name or ID of the pod, from `podman_pod.list` (or the id `podman_pod.create` returns). A pod that does not exist answers 404."

// podmanOnlyNote closes every Usage: the routes answer only on an
// environment whose engine is Podman (internal/podman/service.go detect,
// common.ErrPodmanNotDetected, a 400). podman.status itself answers 200 on
// every environment, with detected false on a Docker one
// (internal/podman/service.go Status, handler.go).
const podmanOnlyNote = " Only on a Podman environment (where podman.status reports detected true), elsewhere 400 Podman was not detected on this environment."

// kubeServiceNote is what stopping or removing a pod a .kube quadlet runs
// does besides. Its unit plays the manifest with a service container
// (Podman v5.8.0 pkg/systemd/quadlet/quadlet.go:1258-1266), whose conmon is
// the unit's main process (pkg/domain/infra/abi/play.go:495-520). Once no
// pod of the manifest runs, Podman stops the service container (libpod
// pod_api.go stop and kill, service.go maybeStopServiceContainer), and
// removing the last pod removes it (runtime_pod_common.go:284,
// maybeRemoveServiceContainer): either way the unit ends, and its
// ExecStopPost runs podman kube down (quadlet.go:1313-1325), which deletes
// the secrets of the manifest's Secrets (play.go:1813) and, with
// KubeDownForce, its volumes (:1819). Podman's own podman-kube@.service
// template (contrib/systemd/system/podman-kube@.service.in) plays with
// --service-container=true too and runs podman kube down, without --force,
// as its ExecStop, which systemd runs also when the main process ended on
// its own. Arcane sends the pod actions to Podman directly
// (backend/pkg/podman/pods.go PodAction, PodRemove), with no quadlet guard.
const kubeServiceNote = "A pod a .kube quadlet runs is different, and so is one a podman-kube@ unit runs: once a stop or kill leaves none of the manifest's pods running, or a delete removes the last of them, Podman ends the unit's service container, the unit stops, and its stop runs podman kube down, which removes the manifest's pods and deletes the Podman secrets named like the Secrets it declares, or whose ID starts with such a name, whoever created them, and for a .kube quadlet with KubeDownForce=true in [Kube] also the volumes named like its PersistentVolumeClaims and like the claims, ConfigMaps and Secrets its Pod documents mount, or the single volume whose name starts with such a name when no volume has that name, data included (see podman_quadlet.lifecycle)."

// namespaceNote is the shape Arcane parses for the ipc, pid, uts and userns
// namespaces (helpers.go namespace: MODE[:VALUE], ns:PATH becomes Podman's
// path mode, empty leaves Podman's default).
const namespaceNote = " Arcane splits the value at the first colon into a mode and its value, ns:PATH joins the namespace at that path, and left out keeps Podman's default."

// sizeNote is what Arcane accepts for a byte size (helpers.go byteSize).
const sizeNote = " A number with an optional unit b, k, m or g (512m, 2g), else 400 invalid size."

// Example values the examples share. Podman pod IDs are 64 lower-case hex
// characters, Arcane environment IDs version 4 UUIDs (uuid.New in
// backend/internal/environment/service.go). Both are made up.
const (
	examplePodID         = "76f1d87c79fe6924027ff2de3c94683c88c0dda1343b900b6f2aa5f6da3e626d"
	examplePodName       = "web-pod"
	exampleEnvironmentID = "d9b93d3a-751a-43de-8492-e07945d50078"
)

// createParams are the notes of podman_pod.create's body
// (types.PodCreateRequest, read by internal/podman/children/pods/service.go
// Create and helpers.go at v3.2.1).
var createParams = map[string]toolutil.ParamNote{
	"name":                         {Description: "Name of the new pod, usable as podId afterwards: a letter or digit, then letters, digits, underscores, periods or hyphens (Arcane checks it after trimming surrounding spaces, else 400). A name another pod already has answers 409.", Example: examplePodName},
	"hostname":                     {Description: "Hostname inside the pod, seen by the containers that share its UTS namespace. Surrounding spaces are trimmed.", Example: "web"},
	"labels":                       {Description: "Key-value labels set on the pod, shown in labels by `podman_pod.list` and `podman_pod.get`.", Example: map[string]any{"app": "web"}},
	"exitPolicy":                   {Description: "What Podman does when the last container other than the infra container exits: continue keeps the pod and its infra container running, stop stops the pod. Left out, continue.", Example: "stop"},
	"cpus":                         {Description: "CPU limit of the pod as a number of CPUs, fractions allowed (1.5). Arcane sets a CFS quota of cpus times 100000 microseconds per 100000 microsecond period. 0 or left out sets no limit.", Example: 1.5},
	"cpuShares":                    {Description: "Relative CPU weight of the pod against other cgroups when the CPUs are busy. 0 or left out sets none.", Example: 512},
	"cpusetCpus":                   {Description: "CPUs the pod may run on, comma-separated numbers or ranges such as 0-3,5. Arcane refuses another shape with 400 invalid cpuset.", Example: "0-1"},
	"cpusetMems":                   {Description: "NUMA memory nodes the pod may use, comma-separated numbers or ranges such as 0,1. Arcane refuses another shape with 400 invalid cpuset.", Example: "0"},
	"memory":                       {Description: "Memory limit of the pod." + sizeNote, Example: "512m"},
	"memorySwap":                   {Description: "Memory plus swap limit of the pod, or -1 for unlimited swap." + sizeNote, Example: "1g"},
	"shmSize":                      {Description: "Size of the pod's /dev/shm." + sizeNote, Example: "64m"},
	"shmSizeSystemd":               {Description: "Size of the tmpfs mounts Podman sets up for systemd in the pod's containers." + sizeNote, Example: "64m"},
	"blkioWeight":                  {Description: "Relative block I/O weight of the pod against other cgroups, 10 to 1000. Left out sets none.", Example: 500},
	"blkioWeightDevices[].device":  {Description: "Block device the limit applies to, as MAJOR:MINOR device numbers (8:0 for the first SCSI disk), else 400.", Example: "8:0"},
	"blkioWeightDevices[].value":   {Description: "In blkioWeightDevices, the weight on that device, 10 to 1000. In deviceReadBps and deviceWriteBps, the rate in bytes per second with an optional unit (1mb). Arcane refuses a weight that is not a whole number from 0 to 65535, or a rate that is not a size, with 400, and leaves the 10 to 1000 range to Podman.", Example: "500"},
	"uidMap":                       {Description: "User ID mappings of the pod's user namespace, each CONTAINER:HOST:SIZE (0:100000:65536), else 400. When gidMap is left out, Arcane uses these for the groups too.", Example: []any{"0:100000:65536"}},
	"gidMap":                       {Description: "Group ID mappings of the pod's user namespace, each CONTAINER:HOST:SIZE, else 400. When uidMap is left out, Arcane uses these for the users too.", Example: []any{"0:100000:65536"}},
	"gpus":                         {Description: "NVIDIA GPUs to pass to the pod through CDI, each an index or all: Arcane adds the device nvidia.com/gpu=ITEM for each. Needs the NVIDIA CDI specification on the Podman host.", Example: []any{"all"}},
	"ipc":                          {Description: "IPC namespace of the pod: host, private, shareable, none, ns:PATH or container:ID." + namespaceNote, Example: "private"},
	"pid":                          {Description: "PID namespace of the pod: host, private, ns:PATH or container:ID." + namespaceNote, Example: "private"},
	"uts":                          {Description: "UTS namespace of the pod: host, private, ns:PATH or container:ID." + namespaceNote, Example: "private"},
	"userns":                       {Description: "User namespace of the pod, such as auto, keep-id, keep-id:uid=1000, host or ns:PATH." + namespaceNote, Example: "auto"},
	"sharedNamespaces":             {Description: "Namespaces the pod's containers share with the infra container, such as cgroup, ipc, net, pid, uts and user. Left out, Podman shares ipc, net and uts.", Example: []any{"ipc", "net", "uts"}},
	"networkMode":                  {Description: "Network mode of the pod: bridge, host, none, private, slirp4netns, pasta or ns:PATH (the namespace at that path). Left out, bridge when networks is set, else Podman's default network.", Example: "bridge"},
	"networkOptions":               {Description: "Options of the network mode, such as allow_host_loopback=true for slirp4netns. Arcane drops them when neither networkMode nor networks is set.", Example: []any{"allow_host_loopback=true"}},
	"dnsServers":                   {Description: "IP addresses of the nameservers written to the pod's /etc/resolv.conf in place of the defaults.", Example: []any{"192.0.2.53"}},
	"dnsSearch":                    {Description: "Search domains written to the pod's /etc/resolv.conf, tried in order for short host names.", Example: []any{"internal.example.com"}},
	"addHosts":                     {Description: "Extra lines for the pod's /etc/hosts, each HOST:IP.", Example: []any{"db.internal.example.com:192.0.2.10"}},
	"networks":                     {Description: "Networks the pod joins, one entry per network with its options. When set and networkMode is left out, Arcane uses networkMode bridge. Two entries with the same name keep the last one."},
	"networks[].name":              {Description: "Name of the network to join, as `network.list` shows it for this environment. Surrounding spaces are trimmed.", Example: "web-net"},
	"networks[].staticMac":         {Description: "MAC address of the pod's interface on this network, six colon-separated hex pairs. Left out, Podman generates one.", Example: "92:d0:c6:0a:29:33"},
	"portMappings":                 {Description: "Ports the pod publishes on the host, one entry per port or run of ports. Containers added to the pod later share them through the pod's network namespace."},
	"portMappings[].containerPort": {Description: "Port inside the pod that the traffic goes to, 1 to 65535.", Example: 80},
	"portMappings[].hostPort":      {Description: "Port on the host that forwards to containerPort. Left out or 0, Podman picks a random free port above 1024.", Example: 8080},
	"portMappings[].hostIp":        {Description: "Host address the port binds to. Left out, Podman binds every interface (0.0.0.0).", Example: "127.0.0.1"},
	"portMappings[].protocol":      {Description: "Protocol forwarded: tcp, udp or sctp, or several joined by commas (tcp,udp). Left out, Podman uses tcp.", Example: "tcp"},
	"restartPolicy":                {Description: "Restart policy of the pod's containers. Left out, Podman restarts none.", Example: "unless-stopped"},
	"volumes":                      {Description: "Mounts of the pod, given to its infra container. Podman creates a named volume that does not exist yet, and `podman_pod.delete` leaves named volumes and host paths in place."},
	"volumes[].source":             {Description: "Where the mount comes from. A path starting with / is bind-mounted from the host, a name with no slash or backslash is a named volume, and anything else (a relative path) is refused with a 400.", Example: "/srv/web/data"},
	"volumes[].destination":        {Description: "Path inside the pod's containers where source is mounted, such as /data.", Example: "/data"},
	"infraImage":                   {Description: "Image the infra container runs. Left out, Podman's default infra, which on Podman 5 runs its catatonit pause process with no image to pull.", Example: "registry.example.com/library/pause:3.10"},
}

// overlay refines the generated declarations of the podman_pod domain: discovery
// hints, narrative, and handlers for actions with behavior of their own.
var overlay = toolutil.Overlay{
	ActionList: {
		Rendering: toolutil.RenderHint{Columns: []string{"id", "name", "status", "created"}},
		Usage: "The starting point for every podId: a page of the environment's Podman pods (id, name, status, created, infraId, cgroup, labels, networks and containers, each with id, names, status and restartCount). " +
			"status is Podman's pod state: Created (never started), Running, Degraded (only some containers running), Paused, Exited (every container exited), Stopped (some exited, none running) or Error (a container in an unknown state). " +
			"search matches name, ID, status or a network name. sort by name, status or created with order asc or desc. start and limit (default 20) page. Needs podman-pods:list." + podmanOnlyNote,
		Aliases:        []string{"podman pod ps", "podman pods"},
		RelatedActions: []string{ActionGet, ActionCreate, ActionStats, "podman.kube_play"},
		Example:        map[string]any{"search": "web", "sort": "created", "order": "desc"},
		NextSteps:      []string{"Pass a pod's id or name as podId to `podman_pod.get` for its configuration and member containers, or to `podman_pod.lifecycle` to start or stop it."},
	},
	ActionGet: {
		Usage: "Inspects one pod: state, exitPolicy, restartPolicy, hostname, labels, sharedNamespaces, cgroup, the infra container's id and config (port bindings, networks, DNS, namespaces), resource limits, mounts, devices and the member containers (id, name, state, exitCode, isInfra, created, and image and ports where Podman's container list gives them). " +
			"An unknown pod answers 404. Needs podman-pods:read." + podmanOnlyNote,
		Aliases:        []string{"podman pod inspect"},
		RelatedActions: []string{ActionList, ActionTop, ActionStats, ActionLifecycle},
		Params: map[string]toolutil.ParamNote{
			"podId": {Description: podIDNote, Example: examplePodName},
		},
		Example:     map[string]any{"podId": examplePodName},
		NoNextSteps: "The answer is the pod's full inspection, read for its own sake: what follows depends on what the caller looks for, and the related actions cover it.",
	},
	ActionCreate: {
		Usage: "Creates a pod, as podman pod create, with no container but its infra container (none with noInfra=true): name (a letter or digit, then letters, digits, _ . or -, else 400) and optional hostname, labels, portMappings, networks or networkMode, DNS and hosts settings, namespaces, restartPolicy, exitPolicy, resource limits, volumes and the infra container's image and command. " +
			"A name already taken answers 409. Nothing runs until podman_pod.lifecycle start. Returns the new id. For a pod with its containers in one step use podman.kube_play. Needs podman-pods:create." + podmanOnlyNote,
		Aliases:        []string{"podman pod create"},
		RelatedActions: []string{ActionLifecycle, ActionGet, "podman.kube_play"},
		Params:         createParams,
		Example: map[string]any{
			"name": examplePodName, "hostname": "web",
			"portMappings": []any{map[string]any{"containerPort": 80, "hostPort": 8080}},
			"labels":       map[string]any{"app": "web"},
		},
		NextSteps: []string{"Nothing runs yet: start the pod with `podman_pod.lifecycle` and action start, passing the returned id (or the name) as podId."},
	},
	ActionLifecycle: {
		Usage: "Runs one lifecycle action on every container of a pod, the infra container included, as podman pod start, stop, restart, pause, unpause or kill. Returns only a message (Pod ACTION completed). " +
			"start starts a Created or Exited pod (a Running one stays as it is), restart stops and starts every container and also starts a pod that is not running. " +
			"stop sends each container its stop signal and kills it after timeout seconds, but Podman stops only a pod whose state is Running: on a Degraded or Paused pod stop changes nothing and still reports completed (use kill or restart, or unpause first). " +
			"pause freezes the running containers and unpause resumes them, and both report completed even with nothing to pause or resume. " +
			"kill sends signal (default SIGKILL) to every running container and is the only action that needs confirm=true. A pod with no running container (a Paused one included) answers 409. A signal a process ignores leaves it running, while the infra container exits on SIGTERM, so the pod turns Degraded. " +
			"The pod and its containers stay (podman_pod.delete removes them), except that Podman removes a member created with --rm (autoRemove) once it stops. " + kubeServiceNote + " A stop does not ask for confirmation even then: the arguments do not say which quadlet runs the pod. Needs podman-pods:start, stop, restart, pause (for pause and unpause) or kill, by action." + podmanOnlyNote,
		DestructiveWhen: []toolutil.DestructiveCondition{{Param: "action", Values: []any{"kill"}}},
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "kill signals every running container of the pod, the infra container included, with SIGKILL unless signal names another: the processes end at once with no graceful shutdown, and Podman removes any member created with --rm. " + kubeServiceNote,
		},
		Aliases:        []string{"podman pod start", "podman pod stop", "podman pod restart", "podman pod kill", "podman pod pause", "podman pod unpause"},
		RelatedActions: []string{ActionGet, ActionDelete, ActionTop},
		Params: map[string]toolutil.ParamNote{
			"podId":   {Description: podIDNote, Example: examplePodName},
			"action":  {Description: "What to do to every container of the pod. kill needs confirm=true, the others run without it. stop changes nothing unless the pod is Running, and kill answers 409 unless a container runs.", Example: "stop"},
			"timeout": {Description: "Seconds each container gets to exit after its stop signal before Podman kills it, for action stop only (Arcane drops it for the others). Left out, each container's own stop timeout (10 seconds unless set when it was created).", Example: 30},
			"signal":  {Description: "Signal that action kill sends, by name (SIGTERM, TERM) or number. Arcane drops it for every other action. Left out, Podman sends SIGKILL. An unknown name answers 500 invalid signal.", Example: "SIGTERM"},
		},
		Example:   map[string]any{"podId": examplePodName, "action": "stop", "timeout": 30},
		NextSteps: []string{"The message says only that Podman accepted the action: read the pod's state and each container's state and exitCode with `podman_pod.get`, since a stop on a pod that was not Running changes nothing."},
	},
	ActionDelete: {
		Usage: "Removes a pod and every container in it, as podman pod rm. Without force, a pod whose only running container is the infra container is removed, while one with another running or paused container fails with 500 and nothing is removed. force=true stops the running and paused containers first. " +
			"The anonymous volumes of its containers go with them (the emptyDir volumes of a podman.kube_play pod included), named volumes stay (except those a .kube quadlet's stop removes, below), and so do bind-mounted host paths. " + kubeServiceNote + " A second call answers 404. Needs podman-pods:delete." + podmanOnlyNote,
		Aliases:        []string{"podman pod rm"},
		RelatedActions: []string{ActionList, ActionPrune, "podman.kube_down", "volume.list"},
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "The pod and every container in it are removed with the anonymous volumes those containers mount (emptyDir volumes of a kube play pod included). Named volumes stay (except those a .kube quadlet's stop removes, below), and so do host paths. With force=true running containers are stopped first. " + kubeServiceNote,
		},
		Params: map[string]toolutil.ParamNote{
			"podId": {Description: podIDNote, Example: examplePodID},
			"force": {Description: "Stop the pod's running and paused containers first, then remove them. Without it (default false) the call fails with 500 when a container other than the infra container runs or is paused.", Example: true},
		},
		Example:     map[string]any{"podId": examplePodID, "force": true},
		NoNextSteps: "The answer is only a confirmation message: the pod, its containers and their anonymous volumes are gone, named volumes stay (but for a .kube quadlet's, see the Usage) and nothing carries over.",
	},
	ActionPrune: {
		// Arcane's summary offers a comma-separated environment list, which
		// this server refuses (one environment per call).
		Description: "Remove every stopped pod",
		Usage: "Removes every stopped pod of the environment with its containers, as podman pod prune --force: Arcane sends Podman no filter, so it cannot be limited to some pods and it removes stopped pods whoever created them. " +
			"Stopped means state Exited (every container exited, killed ones included) or Stopped (some containers exited and none running, the others never started or paused). Running, Degraded and Paused pods stay, as do pods never started (Created). " +
			"Returns the pods Podman tried to remove, each with its id (Arcane drops Podman's per-pod error, so check with podman_pod.list). Needs podman-pods:prune." + podmanOnlyNote,
		Aliases:        []string{"podman pod prune"},
		RelatedActions: []string{ActionList, ActionDelete},
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "Every stopped pod of the environment is removed with its containers and their anonymous volumes, not only the pods this conversation created: Arcane cannot filter the prune. List the pods in state Exited or Stopped first.",
		},
		Example:     map[string]any{"environmentId": exampleEnvironmentID},
		NoNextSteps: "The answer lists the IDs of the pods Podman tried to remove, which are gone unless a removal failed, so nothing follows from them.",
	},
	ActionStats: {
		Usage: "One snapshot of resource usage per container of the pods named in names (names or IDs, sent comma-joined, empty means every pod), as podman pod stats --no-stream: pod and cid (12-character short IDs), name, cpu and mem (percentages), memUsage (SI units), memUsageBytes (binary units), netIo, blockIo and pids, all Podman's formatted strings. " +
			"A container that is not running shows -- in memUsage, memUsageBytes, netIo, blockIo and pids and 0.00% in cpu and mem, and a pod with no container gives no row. An unknown name answers 404. Needs podman-pods:read." + podmanOnlyNote,
		Aliases:        []string{"podman pod stats"},
		RelatedActions: []string{ActionTop, ActionList},
		Params: map[string]toolutil.ParamNote{
			"names": {Description: "Names or IDs of the pods to report, from `podman_pod.list`. Left out or empty reports every pod. One unknown name fails the whole call with 404.", Example: []any{examplePodName}},
		},
		Example:     map[string]any{"names": []any{examplePodName}},
		NoNextSteps: "The answer is a one-time snapshot of usage per container, read for its own sake. A later call takes a new one.",
	},
	ActionTop: {
		Usage: "The processes running in a pod's containers as titles and processes rows, like podman pod top, the infra container's pause process included. A pod with nothing running answers empty titles and processes. " +
			"psArgs takes ps format descriptors joined by commas (pid,user,args): ps options such as -ef or an unknown descriptor answer 500 unknown descriptor. Needs podman-pods:read." + podmanOnlyNote,
		Aliases:        []string{"podman pod top"},
		RelatedActions: []string{ActionStats, ActionGet},
		Params: map[string]toolutil.ParamNote{
			"podId":  {Description: podIDNote, Example: examplePodName},
			"psArgs": {Description: "Columns to show, as ps format descriptors joined by commas: pid, ppid, user, group, args, comm, pcpu, etime, time, tty, nice and others Podman knows. Left out, USER, PID, PPID, %CPU, ELAPSED, TTY, TIME and COMMAND.", Example: "pid,user,args"},
		},
		Example:     map[string]any{"podId": examplePodName, "psArgs": "pid,user,args"},
		NoNextSteps: "The answer is a process table read once, for its own sake. Nothing in it is an input of another action.",
	},
}

// Specs returns the podman_pod domain's catalog actions.
func Specs() []toolutil.ActionSpec {
	return overlay.MustApply(generatedSpecs())
}
