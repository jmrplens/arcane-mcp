// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package container

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"

	"github.com/coder/websocket"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/livestream"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

var statsOne = livestream.SamplesSpec{
	PathTemplate:  "/agents/{env}/ws/containers/{res}/stats",
	IDProperty:    "containerId",
	IDDescription: "Container ID or name.",
}

// Example values the examples share. Container IDs are 64 lower-case hex
// characters, the full ID Docker assigns and container.list returns (these
// two are random). Names follow Docker's naming rule, images are full
// references, and hosts sit under example.com. exampleHostIP publishes a
// port on the host alone, and the addresses on a network come from the
// documentation ranges (RFC 5737 and RFC 3849).
const (
	exampleContainerID   = "40fde72c4c784f767cc78d0c0a9f2f019d922bb81b1f526ce15d0e5c054bcee3"
	exampleContainerID2  = "6f2f27804d20f32acbcf399da7ecbdecb2ee0493616ba95fc69a9848a416af27"
	exampleName          = "web-frontend"
	exampleImage         = "nginx:1.27-alpine"
	exampleNetwork       = "frontend-net"
	exampleTimeZone      = "TZ=Europe/Madrid"
	exampleBind          = "/srv/web/html:/usr/share/nginx/html:ro"
	exampleRestartPolicy = "unless-stopped"
	exampleHostIP        = "127.0.0.1"
	exampleIPv4          = "192.0.2.10"
	exampleIPv6          = "2001:db8:20::10"
)

// Lists and maps that the examples of container.create and container.edit
// share.
var (
	exampleCommand     = []any{"python", "app.py", "--port", "8000"}
	exampleEnvironment = []any{exampleTimeZone, "NGINX_PORT=80"}
	exampleLabels      = map[string]any{"com.example.team": "web"}
)

// containerIDNote describes the containerId of every action whose Arcane
// route passes it to the Docker API, which takes a full ID, a unique ID
// prefix or a name. runningContainerIDNote is that of the actions Docker
// refuses on a stopped container.
const (
	containerIDNote        = "ID or name of the container, from `container.list` (its id or one of its names)."
	runningContainerIDNote = containerIDNote + " The container must be running."
)

// pruneNote is what the pruneAfterUpdating setting adds to a redeploy and an
// edit (container/service.go:1200 and PruneAfterUpdate and RemoveImage in
// image/service.go:396-470, Arcane v3.4.1). Docker removes an image by ID
// without force only when it has at most one tag.
const pruneNote = " With the pruneAfterUpdating setting on (off by default, since Arcane v3.4.0), the image a running container used before is removed once its replacement runs on another one, its only tag included, unless another container uses it, it has several tags or a rollback or rebuild-hold tag Arcane set, or the caller lacks images:delete."

// Notes shared by container.create and container.edit, which read the same
// request types (types/container/container.go in Arcane v2.17.3).
//
//nolint:gosec // G101: descriptions of credential fields, not credentials
const (
	credentialsNote = "Registry logins used to pull the image when it is not present locally, for this call only. The first enabled entry whose url matches the image's registry and has a username and token is used, otherwise the registries saved with `registry.create`."
	credURLNote     = "Registry the login is for, such as registry.example.com or https://registry.example.com. Docker Hub images (a reference without a registry host) match docker.io."
	credUserNote    = "User name to log in to the registry with. An entry with an empty username is skipped."
	credTokenNote   = "Password or access token of the registry user. An entry with an empty token is skipped."
	credEnabledNote = "Whether the entry may be used. An entry with enabled false is skipped."

	hcIntervalNote      = "Seconds between two probes. 0 or left out takes the image's value, or Docker's default of 30."
	hcTimeoutNote       = "Seconds one probe may run before it counts as failed. 0 or left out takes the image's value, or Docker's default of 30."
	hcRetriesNote       = "Consecutive failed probes after which the container is unhealthy. 0 or left out takes the image's value, or Docker's default of 3."
	hcStartPeriodNote   = "Seconds after the start during which failed probes do not count against retries. 0 or left out takes the image's value, or none."
	hcStartIntervalNote = "Seconds between probes during the start period. 0 or left out takes the image's value, or Docker's default of 5. Needs Docker Engine API 1.44 or later."
	hcTestNote          = "Probe command: CMD followed by the program and its arguments runs it directly, CMD-SHELL followed by one command line runs it through the shell, and NONE alone disables the image's healthcheck. Left out, the image's probe is kept."

	mountTypeNote     = "Kind of mount: bind (source is a path on the host) or volume (source is a volume name, from `volume.list`)."
	mountSourceNote   = "Path on the host for a bind mount, or the volume name for a volume mount."
	mountTargetNote   = "Absolute path inside the container where the mount appears."
	mountReadOnlyNote = "Mount it read-only inside the container. Defaults to false."

	portBindingHostIPNote   = "Host IP address to publish on, such as 127.0.0.1. Empty publishes on every interface of the host. An address that does not parse is refused."
	portBindingHostPortNote = "Host port to publish on, as a string, such as 8080. Empty lets Docker pick a free port."

	restartNameNote  = "Restart policy: no, always, unless-stopped or on-failure."
	restartCountNote = "Restarts to attempt before giving up, used only with on-failure. 0 means no limit."

	endpointIPv4Note = "Static IPv4 address on this network, such as " + exampleIPv4 + ". Docker accepts one only on a user-defined network with a subnet. An address that does not parse is refused."
	endpointIPv6Note = "Static IPv6 address on this network, such as " + exampleIPv6 + ". Docker accepts one only on a user-defined network with an IPv6 subnet. An address that does not parse is refused."
)

// overlay refines the generated declarations of the container domain:
// discovery hints, narrative, and handlers for actions with behavior of
// their own.
var overlay = toolutil.Overlay{
	ActionLogs: {
		Title:          "Get container logs",
		Description:    "Return a container's recent log lines (stdout and stderr), optionally listening for new lines for a few seconds",
		Usage:          "containerId (ID or name) from container.list. Returns the last tail lines (default 100, or 'all') in lines. Narrow with since, add timestamps, or set follow to keep listening for up to seconds. Needs the containers:logs permission. Use container.logs_download for the complete timestamped log in one piece. With a session login (ARCANE_USERNAME and ARCANE_PASSWORD) Arcane v3.2.1 closes the stream when the session ends or is revoked, which can cut a follow short.",
		Aliases:        []string{"docker logs", "container output"},
		RelatedActions: []string{ActionList, ActionLogsDownload, ActionGet, ActionExec},
		Params: map[string]toolutil.ParamNote{
			"containerId": {Description: containerIDNote, Example: exampleName},
		},
		Example:     map[string]any{"containerId": exampleName, "tail": "200", "since": "10m", "timestamps": true},
		NoNextSteps: "The answer is the log lines themselves, which is what the caller asked for.",
		Mutating:    new(false), Idempotent: new(true),
		InputSchema: livestream.LogsSchema("containerId", "Container ID or name."),
		Handler:     livestream.LogsHandler("containerId", "/agents/{env}/ws/containers/{res}/logs"),
	},
	ActionStats: {
		Title:          "Get container resource usage",
		Description:    "Sample a container's live CPU, memory, network and block I/O statistics",
		Usage:          "containerId (ID or name) from container.list, meant for a running container. Each sample is Docker's full stats payload (cpu_stats, memory_stats, networks, blkio_stats) plus Arcane's computed history sample. Raise samples (and seconds) for a trend, or use container.metrics for the recorded past. An unknown container is an error. Use container.stats_all for CPU and memory of many containers at once.",
		Aliases:        []string{"docker stats", "container cpu memory"},
		RelatedActions: []string{ActionList, ActionStatsAll, ActionMetrics, ActionProcesses},
		Params: map[string]toolutil.ParamNote{
			"containerId": {Description: containerIDNote + " The container should be running.", Example: exampleName},
		},
		Example:     map[string]any{"containerId": exampleName, "samples": 3, "seconds": 15},
		NoNextSteps: "The answer is the sampled statistics themselves, a read with nothing to carry over.",
		Mutating:    new(false), Idempotent: new(true),
		InputSchema: statsOne.Schema(),
		Handler:     statsOne.Handler(),
	},
	ActionStatsAll: {
		Title:          "Get resource usage of all containers",
		Description:    "Sample live CPU and memory statistics of up to 500 running containers in the environment, or of the containers named in containerIds",
		Usage:          "Each batch's samples object maps a running container's full ID (as in container.list) to cpuPercent (the share of all the host's CPU time, 100 is every core busy, not Docker CLI's 100 per core), memoryUsageBytes, memoryLimitBytes, pids, the network and block I/O totals since it started and, since Arcane v3.4.0 and from its second sample on, networkRxBytesPerSecond and networkTxBytesPerSecond. Since Arcane v3.3.1 cpuPercent is left out until two samples of the container exist to measure between, so its first sample often has none (before, it read 0 there). Stopped or unknown containers are omitted, and containerIds must be full IDs, not names. Batches arrive about two seconds apart. Use container.stats for the full Docker stats of one container.",
		Aliases:        []string{"docker stats all"},
		RelatedActions: []string{ActionList, ActionStats, ActionCounts},
		Params: map[string]toolutil.ParamNote{
			"containerIds": {Description: "Full IDs of the running containers to sample, the id field of `container.list` (names and short IDs match nothing). Arcane samples the first 500. Left out, the running containers among the first 500 that `container.list` returns with internal ones included (hidden ones are left out)."},
		},
		Example:     map[string]any{"containerIds": []any{exampleContainerID, exampleContainerID2}, "samples": 2},
		NoNextSteps: "The answer is the sampled CPU and memory figures themselves, a read with nothing to carry over.",
		Mutating:    new(false), Idempotent: new(true),
		InputSchema: statsAllSchema(),
		Handler:     statsAllHandler,
	},
	ActionExec: {
		Title:          "Run a command in a container",
		Description:    "Run one shell command inside a running container through Arcane's container terminal and return its output and exit code",
		Usage:          "containerId (ID or name) from container.list. The container must be running and contain the shell (default /bin/sh, change with shell, or auto to use bash when the container has it and sh otherwise), so distroless images fail. Non-interactive: returns output, exitCode and completed. At the timeout (seconds, default 30, max 120) the output may be partial and exitCode missing. cols and rows set the terminal size for commands that lay out to it. user runs the command as another user of the container (as docker exec --user). Requires the containers:exec permission, in the environment or on this container or its project. With a session login (ARCANE_USERNAME and ARCANE_PASSWORD) Arcane v3.2.1 closes the terminal when the session ends or is revoked, which ends a long command early.",
		Aliases:        []string{"docker exec", "container shell", "terminal"},
		RelatedActions: []string{ActionList, ActionProcesses, ActionLogs, ActionAttach},
		Params: map[string]toolutil.ParamNote{
			"containerId": {Description: runningContainerIDNote, Example: exampleName},
		},
		Example:     map[string]any{"containerId": exampleName, "command": "cat /etc/os-release"},
		NoNextSteps: "The answer is the command's output and exit code, which is the whole result of the run.",
		Mutating:    new(true), Destructive: new(false), Idempotent: new(false),
		InputSchema: livestream.ExecSchema(),
		Handler:     livestream.ExecHandler("/agents/{env}/ws/containers/{res}/terminal"),
	},
	ActionAttach: {
		// container/service.go:2731-2760 AttachContainer (Arcane v3.4.1):
		// running and neither paused nor restarting, stdin attached only
		// with OpenStdin and discarded otherwise. api/ws/exec.go:35-87
		// opens it, and TerminalSession.Close drops the connection without
		// writing to the process. Docker closes the stdin of a StdinOnce
		// container when the attached client leaves.
		Title:          "Attach to a container's main process",
		Description:    "Join the main process of a running container for a bounded window, optionally send it input once, and return what it prints meanwhile",
		Usage:          "Attaches to the process the container was started with (docker attach), where container.exec starts a new shell beside it: for a console such as a game server's or a REPL's. containerId (ID or name) from container.list, which must be running and neither paused nor restarting. input is sent once, exactly as given: end it with a newline for a process that reads lines, and note that a control character acts on the main process, so Ctrl-C (U+0003) on a container with a TTY can stop the container. input is refused before anything is sent when the container was created without openStdin, which this server reads first (that read needs containers:read). inputSent says it was sent, not what the process did with it: read output or container.logs. Then it watches for seconds (default 10, max 120) and detaches, leaving the process running. output holds only what was printed during the call: no earlier output (read container.logs for that) and no exit code. A container created with stdinOnce has its stdin closed when the session ends, even one that sent nothing, and a process that ends on end of input then stops: check stdinOnce with container.get first. Needs Arcane v3.4.0 or later.",
		Aliases:        []string{"docker attach", "container console", "send input to container"},
		RelatedActions: []string{ActionExec, ActionLogs, ActionGet, ActionList},
		Params: map[string]toolutil.ParamNote{
			"containerId": {Description: runningContainerIDNote, Example: exampleName},
		},
		Example:     map[string]any{"containerId": exampleName, "input": "list\n", "seconds": 5},
		NoNextSteps: "The answer is what the main process printed in the window, which is the whole result of the call.",
		Mutating:    new(true), Destructive: new(false), Idempotent: new(false),
		InputSchema: livestream.AttachSchema(),
		Handler:     livestream.AttachHandler("/agents/{env}/ws/containers/{res}/attach", "/agents/{env}/containers/{res}"),
	},
	ActionMetrics: {
		// metrics/service.go:336-358 (Arcane v3.4.1): rows match
		// container_id exactly, bucketed to about 300 points a window.
		// cpuPercent, here and in container.stats_all, is BuildSample's
		// cpuDelta/systemDelta*100 clamped to 0-100 (kit.getarcane.app/docker
		// v0.4.1 streams/stats/history.go:90-109, without Docker CLI's
		// OnlineCPUs multiplier), read through stats.Service.Collect
		// (container/children/stats/service.go:202-209) and stored by
		// metrics/service.go:284.
		Usage:          "The recorded history of one container's CPU, memory, network and block I/O, as averages per bucket of bucketSeconds over range (1h by default, 6h, 24h or 7d, about 300 points at most), where container.stats samples it live. containerId must be the full ID from container.list: a name, a short ID or an unknown one answers no points, not an error. Each point has cpuPercent (the share of all the host's CPU time, 100 is every core busy, not Docker CLI's 100 per core), memoryUsedBytes, memoryLimitBytes and the network and block I/O rates in bytes per second. Points are left out where nothing was sampled, as while the container was stopped, and a rate is null where no sample had one, as in the first sample. enabled false means the environment has stopped recording (the metricsEnabled setting), and sampleIntervalSeconds is how often it samples (metricsSampleInterval, 30 unless set), so a container just started has no points yet. An environment whose container statistics are switched off (the containerStatsEnabled setting, or ARCANE_CONTAINER_STATS_ENABLED) records no containers. A recreated container (container.edit, container.redeploy, an update) starts a new history under its new ID, so follow a compose service with project.metrics. Needs Arcane v3.4.0 or later.",
		Aliases:        []string{"container cpu history", "container resource history"},
		RelatedActions: []string{ActionStats, "project.metrics", "system.metrics", ActionList},
		Params: map[string]toolutil.ParamNote{
			"containerId": {Description: "Full 64-character ID of the container, the id field of `container.list`. A name or a short ID matches no recorded sample.", Example: exampleContainerID},
			"range":       {Description: "How far back the history goes: 1h (the default), 6h, 24h or 7d. Arcane keeps samples for metricsRetentionDays, 7 days unless set.", Example: "24h"},
		},
		Example:     map[string]any{"containerId": exampleContainerID, "range": "24h"},
		NoNextSteps: "The answer is the recorded history itself, a read with nothing to carry over.",
	},
	ActionSwarmTaskHostnames: {
		Title:          "Get Swarm task hostnames of containers",
		Description:    "Map containers that run Swarm tasks to the hostname their service gives them",
		Usage:          "Maps each of up to 100 container IDs (containerIds, from container.list) to the hostname its Swarm service set for the task (ContainerSpec.Hostname, templates resolved by Docker). The value is empty for a container that runs no Swarm task or whose task kept Docker's default hostname (the start of the container ID), and an ID that matches no container is left out of the answer. Duplicates count once. A container outside the caller's grant answers 403 for the whole call. Needs containers:read. Meant for the Swarm environment, where Swarm services run their containers.",
		RelatedActions: []string{ActionList, "swarm_task.list", "swarm_service.get"},
		Params: map[string]toolutil.ParamNote{
			"containerIds": {Description: "IDs or names of 1 to 100 containers, from `container.list`. Each is a key of the answer as given here.", Example: []any{"4f2a9c1e7b3d"}},
		},
		Example:     map[string]any{"containerIds": []any{"4f2a9c1e7b3d"}},
		NoNextSteps: "The answer is the hostname map itself, read for its own sake.",
	},
	ActionList: {
		Rendering:      toolutil.RenderHint{Columns: []string{"id", "names", "image", "state", "status", "created"}, Empty: "No containers match. If search, status, label, standalone or updates was set, drop it to widen the list. Arcane's internal and hidden containers appear only with includeInternal or includeHidden. On another Docker host, check environmentId (from `environment.list`)."},
		Usage:          "The starting point for every containerId: returns a page of containers (id, names, image, state, status, ports, labels, updateInfo, autoUpdateEnabled, autoUpdateInclude), stopped ones included, plus running/stopped/total counts. search matches name, image, state or status. Filter with status (running, exited, paused, restarting, created, dead, stopped for every state but running, unhealthy), label (key or key=value), standalone=true (not Compose or Swarm), updates (has_update, up_to_date, error, unknown). Sort by name (case-insensitive since Arcane v2.17.3), image, state, status, ports, created, cpuUsage or memoryUsage. groupBy=project groups by Compose project. Arcane's internal and hidden containers are left out unless includeInternal/includeHidden. Paginate with start and limit (default 20). A caller whose grant covers only some containers or Compose projects sees only those, in the rows and the counts.",
		Aliases:        []string{"docker ps", "running containers", "docker container ls"},
		RelatedActions: []string{ActionGet, ActionCounts, ActionStatsAll, "port.list"},
		Params: map[string]toolutil.ParamNote{
			"search": {Description: "Text matched, case-insensitively, as a substring of each container's first name, image, state or status.", Example: "nginx"},
			"sort":   {Description: "Field to sort by: name, image, state, status, ports (lowest published port, else lowest container port, containers without ports last), created, cpuUsage or memoryUsage (from a live resource sample).", Example: "memoryUsage"},
		},
		Example:   map[string]any{"search": "nginx", "limit": 50},
		NextSteps: []string{"Pass a container's id (or name) as containerId to `container.get` for its details, or to `container.lifecycle` to start or stop it."},
	},
	ActionGet: {
		Rendering:      toolutil.RenderHint{KeyFields: []string{"id", "name", "image", "state.status", "state.health.status", "created"}},
		Usage:          "containerId (ID or name) from container.list. Returns inspect details: state (status, running, startedAt, health), config (cmd, env, healthcheck), hostConfig, mounts, networkSettings, ports, labels, composeInfo (projectName, serviceName) for Compose containers, updateInfo, autoUpdateEnabled and redeployDisabled (true for Arcane's own container), and secretEnvKeys, the keys in config.env whose value is or holds one Arcane keeps in memory only: a secret provider's (marked since Arcane v3.4.1) or a secret global variable's (since v3.4.2), recently replaced ones included. Their values are hidden in config.env, and secretEnvNote says how many: includeSecretValues=true returns them. Only what Arcane marks is hidden. An older Arcane or agent marks less or nothing, a current one marks nothing after it restarts until its variables are synced and while a secret provider is unreachable (then nothing is hidden or said), and a command, healthcheck or label that repeats a value shows it. Use it to verify the result of start, stop, edit or redeploy.",
		Aliases:        []string{"docker inspect"},
		RelatedActions: []string{ActionList, ActionLogs, ActionStats, ActionProcesses, ActionEditConfig},
		Params: map[string]toolutil.ParamNote{
			"containerId":         {Description: containerIDNote, Example: exampleContainerID},
			"includeSecretValues": {Description: "true returns the values that config.env otherwise hides, those of the variables secretEnvKeys names. Ask for them only when the task needs the values themselves. An argument of this server, not sent to Arcane."},
		},
		Example:     map[string]any{"containerId": exampleContainerID},
		NoNextSteps: "The answer is the container's inspect details, a read whose fields already answer what it was called for.",
		InputSchema: getSchema(),
		Handler:     withoutSecretEnv,
	},
	ActionLifecycle: {
		Usage:           "Runs one lifecycle action on a container (containerId, ID or name, from container.list), as Arcane v3's single container action route does. start starts a created or exited container (a paused one needs unpause). stop is graceful: the container's stop signal (SIGTERM unless the image or container sets another), then SIGKILL after its stop timeout (Docker's default 10 seconds unless set when it was created). Every action is tracked as an activity whose activityId is in the answer, and activity.cancel can abort one still running. restart stops and starts it in place (same ID and configuration) and also starts a stopped one. start, kill, pause and unpause give up after the containerOperationTimeout setting (Arcane v3.2.1, default 30 seconds). kill sends signal (default SIGKILL, or SIGTERM or SIGHUP to make a process reload) and always needs confirm=true: with SIGKILL the process ends at once without a graceful shutdown. pause freezes every process (memory and endpoints kept), unpause resumes them. Docker never removes the container for these actions (container.delete does that). On a Podman host, stop and restart of a running container whose PODMAN_SYSTEMD_UNIT label names a loaded systemd unit that owns its conmon process go through that unit, a quadlet's or not, which for a .container quadlet removes the container and its anonymous volumes (named volumes stay). For a container of a .kube quadlet, or of a unit of Podman's podman-kube@ template (which labels every container it plays the same way), that unit is the whole manifest's, and both need confirm=true: stop runs podman kube down, which removes every pod of the manifest and deletes the Podman secrets named like the Secrets it declares, or whose ID starts with such a name (and for a .kube quadlet with KubeDownForce=true in [Kube] the volumes named like its PersistentVolumeClaims and like the claims, ConfigMaps and Secrets its Pod documents mount, or the single volume whose name starts with such a name when no volume has that name), and restart then plays the manifest again (see podman_quadlet.lifecycle). To know it, this server reads the container before a stop or restart without confirm (containers:read) and, only when it has that label, the quadlet list (podman-quadlets:list), or the pod list (podman-pods:list) where that one does not tell, as before Podman 5.8. It asks too when it cannot tell: when the container cannot be read, or the quadlet list does not tell and the container is in a pod or the pod list cannot be read. Other containers do not ask, not even one of a systemd unit outside the quadlet list that plays a manifest. kill goes to Podman, not to the unit, but the unit of a .kube quadlet (or a podman-kube@ unit) waits on the manifest's service container (named by a 12-character hash and -service, listed like any container), and Podman stops a pod it played from a manifest once the last of its containers other than the infra one exits, and stops that service container once none of its pods runs: killing the service container, or that last container in the last running pod, ends the unit the same way, which runs podman kube down (a podman-kube@ unit whose service container was killed runs it only if systemd counts the exit as clean). Configuration or image changes need container.edit or container.redeploy.",
		Aliases:         []string{"start container", "stop container", "restart container", "kill container", "pause container", "unpause container", "docker start", "docker stop", "docker restart", "docker kill", "docker pause", "docker unpause", "force stop", "reboot container", "freeze container", "resume container"},
		RelatedActions:  []string{ActionList, ActionGet, ActionLogs, ActionRedeploy, "activity.cancel"},
		DestructiveWhen: []toolutil.DestructiveCondition{{Param: "action", Values: []any{"kill"}}},
		// Podman v5.8.0: kube play sets the pod exit policy stop
		// (abi/play.go:652-656), a container's exit stops a pod where only
		// the infra container is left (container_internal.go:2275-2310,
		// pod_api.go:221), and the pod's stop stops the service container
		// once no pod it serves runs (pod_api.go:206, service.go:145),
		// which the .kube unit waits on. The service container itself
		// (play.go:329-336, named <hash>-service at :225-230) is in the
		// compat list and takes a kill, and the unit waits on it (its
		// conmon is the main PID, or Podman waits for it, :497-528), so
		// killing it ends the unit at once. A .kube quadlet runs kube down
		// as ExecStopPost (quadlet.go:1313-1325), which systemd runs
		// however the unit ended. The podman-kube@ template runs it as
		// ExecStop, which systemd skips when the main process failed
		// (quadlet.go:641-642 says so), as a SIGKILL may make it: the pod
		// path ends the service container cleanly with SIGINT
		// (service.go:145-208), the kill of the service container may not.
		// stop and restart go to the unit itself: Arcane v3.2.1
		// container/service.go:531-555 calls ContainerUnitAction
		// (podman/service.go:158-205), which takes the unit from the
		// PODMAN_SYSTEMD_UNIT label (types/podman.go QuadletUnit leaves out
		// only podman-compose@), asks that it be loaded and own the
		// container's conmon, and never checks for a quadlet. The
		// podman-kube@ template sets that variable (Environment=, read
		// into the label by pkg/specgen/generate/kube/kube.go:664-665).
		ConfirmCheck: &toolutil.ConfirmCheck{
			When: []toolutil.DestructiveCondition{{Param: "action", Values: []any{"stop", "restart"}}},
			Says: kubeUnitSays,
			Note: kubeUnitNote,
			Read: kubeUnit,
		},
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "On a Podman host, killing the service container of a .kube quadlet (named by a 12-character hash and -service), or the last container (other than the infra one) of the last running pod a .kube quadlet or a podman-kube@ unit played, ends the unit, which runs podman kube down: every pod of the manifest is removed and the Podman secrets named like its Secrets, or whose ID starts with such a name, are deleted (for a .kube quadlet with KubeDownForce=true in [Kube], also the volumes named like its PersistentVolumeClaims and like the claims, ConfigMaps and Secrets its Pod documents mount, or the single volume whose name starts with such a name when no volume has that name). Killing the service container of a podman-kube@ unit ends that unit too, and systemd runs its podman kube down only if it counts the exit as clean.",
			When: []toolutil.DestructiveCondition{{Param: "action", Values: []any{"kill"}}},
		},
		Params: map[string]toolutil.ParamNote{
			"containerId": {Description: containerIDNote, Example: exampleName},
			"action":      {Description: "What to do: start, stop, restart, kill, pause or unpause. kill needs confirm=true, and so do stop and restart of a container of a .kube quadlet or a podman-kube@ unit, or of one this server cannot tell about. The others run without it. A paused container needs unpause, not start.", Example: "restart"},
			"signal":      {Description: "Signal that action kill sends, by name, such as SIGTERM or SIGHUP. Ignored by every other action. Left out, Docker sends SIGKILL.", Example: "SIGHUP"},
		},
		Example:   map[string]any{"containerId": exampleName, "action": "restart"},
		NextSteps: []string{"The answer only confirms the action: if the container exits again soon after a start or restart, read why with `container.logs`. After a kill it stays in place, stopped: start it again with this action or remove it with `container.delete`."},
	},
	ActionDelete: {
		Usage:          "Removes the container and its writable layer, irreversibly. containerId (ID or name) from container.list. A running container fails unless force=true. volumes=true also removes its anonymous volumes and tries to remove the named volumes it mounts (a volume still used elsewhere is kept, and since Arcane v3.3.0 so are Arcane's own volumes: the volume backup storage and any labeled com.getarcaneapp.internal.resource=true), and bind-mounted host paths are never touched. Since Arcane v3.5.0 the backup policies of the named volumes removed go too, while those of the anonymous ones and every existing backup stay. A container a Podman quadlet manages is refused (manage it through its unit, see podman_quadlet.list). For containers of a Compose project prefer project.lifecycle with action down.",
		Aliases:        []string{"docker rm", "remove container"},
		RelatedActions: []string{ActionList, ActionLifecycle, ActionCommit, "volume.list", "project.lifecycle"},
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "volumes=true also removes the named volumes the container mounts, with their data, unless another container still uses them or, since Arcane v3.3.0, Arcane marks them as its own (docker rm -v keeps named volumes). Since Arcane v3.5.0 the backup policies of the named volumes removed go too.",
			When: []toolutil.DestructiveCondition{{Param: "volumes", Values: []any{true}, Default: false}},
		},
		Params: map[string]toolutil.ParamNote{
			"containerId": {Description: containerIDNote, Example: exampleName},
		},
		Example:     map[string]any{"containerId": exampleName, "force": true},
		NoNextSteps: "The answer is only a confirmation message: the container is gone and nothing carries over.",
	},
	ActionCreate: {
		Usage:          "Creates a standalone container from image (pulled first if missing locally, with credentials for a private registry) and starts it right away. name and image are required. Common inputs: cmd, env, labels, hostname, ports (container port to host port, TCP only: {\"80\": \"8080\"} publishes container port 80 on host port 8080), volumes (\"src:/dst\" binds), networks (names from network.list), restartPolicy, memory, cpus, or the Docker-style hostConfig and networkingConfig. If the start fails the new container is removed again. Returns id, name, image and status. For multi-container apps prefer a Compose project (project.create).",
		Aliases:        []string{"docker run", "new container", "docker create"},
		RelatedActions: []string{ActionGet, ActionLogs, "image.pull", "network.list", "project.create"},
		Params: map[string]toolutil.ParamNote{
			"name":  {Description: "Name of the new container, unique on the host: letters, digits and _ . - after a leading letter or digit, as Docker requires.", Example: exampleName},
			"image": {Description: "Image reference to run, such as nginx:1.27-alpine or registry.example.com/acme/app:1.4.2. Pulled first when it is not present locally, with credentials or the registries saved in Arcane.", Example: exampleImage},

			"cmd":         {Description: "Command and arguments to run, one per item, replacing the image's CMD. Alias of command, which wins when it is not empty.", Example: exampleCommand},
			"command":     {Description: "Command and arguments to run, one per item, replacing the image's CMD. Same as cmd, and wins over it when not empty.", Example: exampleCommand},
			"entrypoint":  {Description: "Entrypoint, one item per argument, replacing the image's ENTRYPOINT.", Example: []any{"/docker-entrypoint.sh"}},
			"env":         {Description: "Environment variables as KEY=value items, added to the image's. Alias of environment, which wins when it is not empty.", Example: []any{exampleTimeZone}},
			"environment": {Description: "Environment variables as KEY=value items, added to the image's. Same as env, and wins over it when not empty.", Example: exampleEnvironment},
			"workingDir":  {Description: "Working directory of the command inside the container. Left out, the image's WORKDIR.", Example: "/usr/share/nginx/html"},
			"user":        {Description: "User the process runs as: a name or UID, optionally followed by :group or :GID. Left out, the image's user.", Example: "1000:1000"},
			"labels":      {Description: "Labels to set on the container, a map of key to value. Arcane also sets com.arcane.created=true.", Example: exampleLabels},
			"hostname":    {Description: "Hostname inside the container, a valid RFC 1123 hostname (letters, digits and hyphens in dot-separated labels, not an IPv4 address), otherwise refused. Left out, Docker uses the first 12 characters of the container ID.", Example: "web01"},
			"domainname":  {Description: "Domain name inside the container, which with hostname forms its fully qualified name.", Example: "example.com"},

			"ports":         {Description: "Shortcut to publish TCP ports: a map from container port to host port, such as 80 to 8080. Keys are bare port numbers (no protocol). Use hostConfig.portBindings for UDP or a host IP.", Example: map[string]any{"80": "8080"}},
			"exposedPorts":  {Description: "Ports to expose without publishing them, a map from port (8080, or 8080/udp, TCP when no protocol is given) to an empty object. Ports from ports and hostConfig.portBindings are exposed already.", Example: map[string]any{"9000/tcp": map[string]any{}}},
			"volumes":       {Description: "Shortcut for bind mounts in Docker's -v syntax, source:target with optional :ro, where source is a host path or a volume name. Ignored when hostConfig.binds is set.", Example: []any{exampleBind}},
			"networks":      {Description: "Names of networks to connect the container to, from `network.list`, with default settings. Ignored when networkingConfig.endpointsConfig lists any network.", Example: []any{exampleNetwork}},
			"restartPolicy": {Description: "Shortcut for the restart policy: no, always, unless-stopped or on-failure (with no retry limit). Ignored when hostConfig.restartPolicy is set. Left out, Docker's default no.", Example: exampleRestartPolicy},
			"privileged":    {Description: "Run the container privileged, with every capability and access to the host's devices. hostConfig.privileged wins when it is set."},
			"autoRemove":    {Description: "Remove the container as soon as it exits. hostConfig.autoRemove wins when it is set."},
			"memory":        {Description: "Memory limit in bytes, such as 536870912 for 512 MiB. Wins over hostConfig.memory when above 0.", Example: 536870912},
			"cpus":          {Description: "Number of CPUs the container may use, fractions allowed, such as 1.5. Wins over hostConfig.nanoCpus when above 0.", Example: 1.5},

			"attachStdin":     {Description: "Sets Docker's AttachStdin flag in the container config. It matters only to a client that attaches to the container, which no action of this server does."},
			"attachStdout":    {Description: "Sets Docker's AttachStdout flag in the container config. It matters only to a client that attaches to the container, which no action of this server does."},
			"attachStderr":    {Description: "Sets Docker's AttachStderr flag in the container config. It matters only to a client that attaches to the container, which no action of this server does."},
			"tty":             {Description: "Give the main process a pseudo-terminal. Programs may change their output under a terminal, and stdout and stderr then reach the logs as one stream."},
			"openStdin":       {Description: "Keep the main process's stdin open with nothing attached. With tty, it keeps an image whose command is a shell, such as alpine, running instead of exiting at once."},
			"stdinOnce":       {Description: "Close stdin when the first client that attached to it detaches."},
			"networkDisabled": {Description: "Create the container without networking: it gets only a loopback interface."},

			"credentials":            {Description: credentialsNote},
			"credentials[].url":      {Description: credURLNote, Example: "registry.example.com"},
			"credentials[].username": {Description: credUserNote, Example: "deploy-bot"},
			"credentials[].token":    {Description: credTokenNote},
			"credentials[].enabled":  {Description: credEnabledNote},

			"healthcheck":               {Description: "Healthcheck that overrides the image's, field by field: a field left out or 0 keeps the image's value. Times are whole seconds. test NONE disables the image's healthcheck."},
			"healthcheck.test":          {Description: hcTestNote, Example: []any{"CMD-SHELL", "wget -q -O /dev/null http://localhost/ || exit 1"}},
			"healthcheck.interval":      {Description: hcIntervalNote, Example: 30},
			"healthcheck.timeout":       {Description: hcTimeoutNote, Example: 5},
			"healthcheck.retries":       {Description: hcRetriesNote, Example: 3},
			"healthcheck.startPeriod":   {Description: hcStartPeriodNote, Example: 20},
			"healthcheck.startInterval": {Description: hcStartIntervalNote, Example: 2},

			"hostConfig":                                 {Description: "Docker-style host settings. Its fields win over the top-level shortcuts (binds over volumes, restartPolicy over the restartPolicy string, privileged and autoRemove when set), except memory and nanoCpus, where a top-level memory or cpus above 0 wins."},
			"hostConfig.binds":                           {Description: "Bind mounts in Docker's -v syntax, source:target with optional :ro, where source is a host path or a volume name. When not empty, the top-level volumes is ignored.", Example: []any{exampleBind, "web-cache:/var/cache/nginx"}},
			"hostConfig.mounts":                          {Description: "Typed mounts (bind or volume), added to the binds."},
			"hostConfig.mounts[].type":                   {Description: mountTypeNote, Example: "volume"},
			"hostConfig.mounts[].source":                 {Description: mountSourceNote, Example: "web-cache"},
			"hostConfig.mounts[].target":                 {Description: mountTargetNote, Example: "/var/cache/nginx"},
			"hostConfig.mounts[].readOnly":               {Description: mountReadOnlyNote},
			"hostConfig.portBindings":                    {Description: "Published ports: a map from container port (8080, or 8080/udp, TCP when no protocol is given) to the list of host bindings. Added to the ports shortcut.", Example: map[string]any{"443/tcp": []any{map[string]any{"hostIp": exampleHostIP, "hostPort": "8443"}}}},
			"hostConfig.portBindings{}[].hostIp":         {Description: portBindingHostIPNote, Example: exampleHostIP},
			"hostConfig.portBindings{}[].hostPort":       {Description: portBindingHostPortNote, Example: "8443"},
			"hostConfig.publishAllPorts":                 {Description: "Publish every exposed port, the image's included, on a random free host port."},
			"hostConfig.networkMode":                     {Description: "Docker network mode: bridge, host, none, container: followed by another container's name or ID, or the name of a network from `network.list`.", Example: "host"},
			"hostConfig.restartPolicy":                   {Description: "Restart policy, which wins over the top-level restartPolicy string."},
			"hostConfig.restartPolicy.name":              {Description: restartNameNote, Example: "on-failure"},
			"hostConfig.restartPolicy.maximumRetryCount": {Description: restartCountNote, Example: 5},
			"hostConfig.privileged":                      {Description: "Run the container privileged, with every capability and access to the host's devices. Wins over the top-level privileged."},
			"hostConfig.autoRemove":                      {Description: "Remove the container as soon as it exits. Wins over the top-level autoRemove."},
			"hostConfig.readonlyRootfs":                  {Description: "Mount the container's root filesystem read-only, so only mounts and volumes are writable."},
			"hostConfig.capAdd":                          {Description: "Linux kernel capabilities to add to the default set, such as NET_ADMIN.", Example: []any{"NET_ADMIN"}},
			"hostConfig.capDrop":                         {Description: "Linux kernel capabilities to drop from the default set, such as NET_RAW, or ALL.", Example: []any{"NET_RAW"}},
			"hostConfig.memory":                          {Description: "Memory limit in bytes. Used only when the top-level memory is 0 or left out. Negative values are sent as 0, no limit.", Example: 536870912},
			"hostConfig.memorySwap":                      {Description: "Limit of memory plus swap in bytes. Negative values are sent as 0, so unlimited swap (-1) cannot be set here.", Example: 1073741824},
			"hostConfig.nanoCpus":                        {Description: "CPU limit in billionths of a CPU, such as 1500000000 for 1.5 CPUs. Used only when the top-level cpus is 0 or left out.", Example: 1500000000},
			"hostConfig.cpuShares":                       {Description: "Relative CPU weight against other containers when the CPU is contended. Docker's default is 1024.", Example: 512},

			"networkingConfig":                               {Description: "Docker-style network attachments with per-network aliases and static addresses. When it lists any network, the top-level networks is ignored."},
			"networkingConfig.endpointsConfig":               {Description: "Map from the name of a network, from `network.list`, to the container's settings on that network.", Example: map[string]any{exampleNetwork: map[string]any{"aliases": []any{"web"}}}},
			"networkingConfig.endpointsConfig{}.aliases":     {Description: "DNS names other containers on this network can reach the container by.", Example: []any{"web"}},
			"networkingConfig.endpointsConfig{}.ipv4Address": {Description: endpointIPv4Note, Example: exampleIPv4},
			"networkingConfig.endpointsConfig{}.ipv6Address": {Description: endpointIPv6Note, Example: exampleIPv6},
		},
		Example: map[string]any{
			"name": exampleName, "image": exampleImage,
			"ports": map[string]any{"80": "8080"}, "env": []any{exampleTimeZone},
			"restartPolicy": exampleRestartPolicy, "labels": exampleLabels,
		},
		NextSteps: []string{"The container is already started: pass the returned id to `container.logs` to see it come up, or to `container.get` for its state."},
	},
	ActionRedeploy: {
		Usage:          "Pulls the container's image tag again and recreates the container under the same name with its current configuration (new ID, writable layer lost). A container of a Compose project registered in Arcane is redeployed through that project's service instead. containerId from container.list. Refused for Arcane's own container (redeployDisabled in container.get), for a container a Podman quadlet manages, and for Compose hook runners and job runs (redeploy their project instead)." + pruneNote + " Returns the new container's details, including its id and activityId, with the values of the variables secretEnvKeys names hidden, as in container.get.",
		Aliases:        []string{"recreate container", "pull and recreate"},
		RelatedActions: []string{ActionGet, ActionEdit, "updater.container_update", "project.deploy"},
		Params: map[string]toolutil.ParamNote{
			"containerId": {Description: containerIDNote, Example: exampleName},
		},
		Example:   map[string]any{"containerId": exampleName},
		NextSteps: []string{"The container is recreated, normally under a new id: use the returned id (or the unchanged name) in later calls, and read its startup with `container.logs`."},
		Handler:   withoutSecretEnv,
	},
	ActionEditConfig: {
		Usage:          "Read before container.edit: returns the editable settings (name, image, command, entrypoint, environment, labels, user, workingDir, healthcheck, hostConfig, networks) in the shape container.edit accepts, except that networks goes back as networkingConfig.endpointsConfig. environment holds every value in the clear, those container.get hides included, because container.edit replaces the list whole: read it to edit, not to look at a container. isCompose or editDisabled true means container.edit will refuse this container. containerId from container.list.",
		RelatedActions: []string{ActionEdit, ActionGet},
		Params: map[string]toolutil.ParamNote{
			"containerId": {Description: containerIDNote, Example: exampleName},
		},
		Example:   map[string]any{"containerId": exampleName},
		NextSteps: []string{"Send only the fields to change to `container.edit`, each as the full new value (the whole environment list, the whole label map), unless isCompose or editDisabled is true."},
	},
	ActionEdit: {
		Usage:          "Recreates the container (new ID, writable layer lost) with changed settings. containerId from container.list, current values from container.edit_config. Every field sent replaces the old value whole (labels is the full map, environment the full list, hostConfig.binds the full list, networkingConfig.endpointsConfig the full set of networks, and clearHealthcheck=true drops the container's own healthcheck so the image's applies again) and omitted fields are kept. A new image is pulled only if missing locally. Refused for Compose-managed containers (edit the project instead), for containers a Podman quadlet manages and for Arcane's own container." + pruneNote + " Returns the new container's details with its id, and with the values of the variables secretEnvKeys names hidden, as in container.get.",
		Aliases:        []string{"change container config", "update container settings"},
		RelatedActions: []string{ActionEditConfig, ActionGet, ActionRedeploy, "project.update"},
		ConfirmNote: &toolutil.ConfirmNote{
			Text:   "The container is replaced by a new one with the changed settings, which runs the image named here when the call names one. What it wrote outside its volumes is lost.",
			Values: []string{"image"},
		},
		Params: map[string]toolutil.ParamNote{
			"containerId": {Description: containerIDNote + " A Compose-managed container is refused.", Example: exampleName},
			"name":        {Description: "New name of the container. Empty or left out keeps the current name, and a name another container holds is refused.", Example: "web-frontend-v2"},
			"image":       {Description: "Image reference to run instead of the current one, such as nginx:1.27-alpine. Pulled only when not present locally, so a newer build of the same tag needs `container.redeploy`. Empty or left out keeps the current image.", Example: exampleImage},
			"command":     {Description: "The full command and arguments, one per item, replacing the current command. Left out, the current command is kept.", Example: exampleCommand},
			"entrypoint":  {Description: "The full entrypoint, one item per argument, replacing the current one. Left out, the current entrypoint is kept.", Example: []any{"/docker-entrypoint.sh"}},
			"environment": {Description: "The full list of KEY=value variables, replacing the current list: start from the environment that `container.edit_config` returns. A value that `container.get` hides must be sent as it really is: a copied marker is refused. Left out, the current variables are kept.", Example: exampleEnvironment},
			"labels":      {Description: "The full label map, replacing the current labels: start from the labels that `container.edit_config` returns. Left out, the current labels are kept.", Example: exampleLabels},
			"user":        {Description: "User the process runs as, a name or UID optionally followed by :group or :GID, replacing the current one. Left out, kept.", Example: "1000:1000"},
			"workingDir":  {Description: "Working directory of the command inside the container, replacing the current one. Left out, kept.", Example: "/usr/share/nginx/html"},
			"hostname":    {Description: "Hostname inside the container. A new value must be a valid RFC 1123 hostname (letters, digits and hyphens in dot-separated labels, not an IPv4 address), otherwise refused. An empty string clears it, and Docker then uses the start of the new container ID. Left out, a hostname set explicitly is kept, and one Docker assigned (the start of the old ID) becomes the start of the new ID.", Example: "web01"},

			"clearHealthcheck": {Description: "true drops the container's own healthcheck so the image's healthcheck (if any) applies again. Wins over healthcheck."},

			"credentials":            {Description: credentialsNote},
			"credentials[].url":      {Description: credURLNote, Example: "registry.example.com"},
			"credentials[].username": {Description: credUserNote, Example: "deploy-bot"},
			"credentials[].token":    {Description: credTokenNote},
			"credentials[].enabled":  {Description: credEnabledNote},

			"healthcheck":               {Description: "Healthcheck replacing the current one whole. Times are whole seconds, and a field left out or 0 takes the image's value. Ignored when clearHealthcheck is true."},
			"healthcheck.test":          {Description: hcTestNote, Example: []any{"CMD-SHELL", "wget -q -O /dev/null http://localhost/ || exit 1"}},
			"healthcheck.interval":      {Description: hcIntervalNote, Example: 30},
			"healthcheck.timeout":       {Description: hcTimeoutNote, Example: 5},
			"healthcheck.retries":       {Description: hcRetriesNote, Example: 3},
			"healthcheck.startPeriod":   {Description: hcStartPeriodNote, Example: 20},
			"healthcheck.startInterval": {Description: hcStartIntervalNote, Example: 2},

			"hostConfig":                                 {Description: "Host settings to change. Each field sent replaces the current value whole and each field left out is kept. Settings not listed here (DNS, devices, log driver, ulimits, network mode) always carry over."},
			"hostConfig.binds":                           {Description: "The full list of bind mounts in Docker's -v syntax, source:target with optional :ro, replacing the current list. An empty list removes them all.", Example: []any{exampleBind}},
			"hostConfig.mounts":                          {Description: "The full list of typed mounts, replacing the current list. An entry with the type and target of a current mount keeps that mount's other options."},
			"hostConfig.mounts[].type":                   {Description: mountTypeNote, Example: "volume"},
			"hostConfig.mounts[].source":                 {Description: mountSourceNote, Example: "web-cache"},
			"hostConfig.mounts[].target":                 {Description: mountTargetNote, Example: "/var/cache/nginx"},
			"hostConfig.mounts[].readOnly":               {Description: mountReadOnlyNote},
			"hostConfig.portBindings":                    {Description: "The full map of published ports, replacing the current one: container port (8080, or 8080/udp, TCP when no protocol is given) to its host bindings. Exposed ports become these keys plus the ports the container exposed without publishing them.", Example: map[string]any{"80/tcp": []any{map[string]any{"hostPort": "8080"}}}},
			"hostConfig.portBindings{}[].hostIp":         {Description: portBindingHostIPNote, Example: exampleHostIP},
			"hostConfig.portBindings{}[].hostPort":       {Description: portBindingHostPortNote, Example: "8080"},
			"hostConfig.restartPolicy":                   {Description: "Restart policy replacing the current one, name and retry count together (a count left out becomes 0)."},
			"hostConfig.restartPolicy.name":              {Description: restartNameNote, Example: exampleRestartPolicy},
			"hostConfig.restartPolicy.maximumRetryCount": {Description: restartCountNote, Example: 5},
			"hostConfig.privileged":                      {Description: "Run the container privileged, with every capability and access to the host's devices. Left out, the current setting is kept."},
			"hostConfig.autoRemove":                      {Description: "Remove the container as soon as it exits. Left out, the current setting is kept."},
			"hostConfig.readonlyRootfs":                  {Description: "Mount the root filesystem read-only, so only mounts and volumes are writable. Left out, the current setting is kept."},
			"hostConfig.capAdd":                          {Description: "The full list of Linux kernel capabilities to add, such as NET_ADMIN, replacing the current list.", Example: []any{"NET_ADMIN"}},
			"hostConfig.capDrop":                         {Description: "The full list of Linux kernel capabilities to drop, such as NET_RAW or ALL, replacing the current list.", Example: []any{"NET_RAW"}},
			"hostConfig.memory":                          {Description: "Memory limit in bytes, such as 536870912 for 512 MiB, 0 for no limit. Left out, the current limit is kept.", Example: 536870912},
			"hostConfig.memorySwap":                      {Description: "Limit of memory plus swap in bytes, -1 for unlimited swap. Left out, the current limit is kept.", Example: 1073741824},
			"hostConfig.nanoCpus":                        {Description: "CPU limit in billionths of a CPU, such as 1500000000 for 1.5 CPUs, 0 for no limit. Left out, the current limit is kept.", Example: 1500000000},
			"hostConfig.cpuShares":                       {Description: "Relative CPU weight against other containers when the CPU is contended (Docker's default is 1024). Left out, kept.", Example: 512},

			"networkingConfig":                               {Description: "The full set of networks the recreated container joins: a current network left out is not joined again, and a network that stays keeps its other settings. Left out, the current networks are kept. Ignored for a container in host, none or container: network mode."},
			"networkingConfig.endpointsConfig":               {Description: "Map from the name of a network, from `network.list`, to the container's settings on it. Start from the networks that `container.edit_config` returns.", Example: map[string]any{exampleNetwork: map[string]any{"aliases": []any{"web"}}}},
			"networkingConfig.endpointsConfig{}.aliases":     {Description: "The full list of DNS names other containers on this network reach the container by: an alias left out is dropped.", Example: []any{"web"}},
			"networkingConfig.endpointsConfig{}.ipv4Address": {Description: endpointIPv4Note, Example: exampleIPv4},
			"networkingConfig.endpointsConfig{}.ipv6Address": {Description: endpointIPv6Note, Example: exampleIPv6},
		},
		Example:   map[string]any{"containerId": exampleName, "environment": exampleEnvironment, "hostConfig": map[string]any{"restartPolicy": map[string]any{"name": exampleRestartPolicy}}},
		NextSteps: []string{"The container is recreated under a new id: use the returned id (or the name) in later calls, and read its startup with `container.logs`."},
		Handler:   withoutSecretEnv,
	},
	ActionProcesses: {
		Usage:          "Docker top of a running container (a stopped one fails): titles names the columns (typically PID, USER, %CPU, %MEM, ELAPSED, CMD) and processes holds one row per process. containerId from container.list.",
		Aliases:        []string{"docker top"},
		RelatedActions: []string{ActionStats, ActionExec, ActionGet},
		Params: map[string]toolutil.ParamNote{
			"containerId": {Description: runningContainerIDNote, Example: exampleName},
		},
		Example:     map[string]any{"containerId": exampleName},
		NoNextSteps: "The answer is the process table itself, a read with nothing to carry over.",
	},
	ActionCommit: {
		Usage:          "Saves the container's current filesystem as a new image. repository and tag name it (without repository the image is untagged, and a repository:tag that exists already moves to the new image, leaving the old one untagged if nothing else names it), changes applies Dockerfile instructions such as \"ENV KEY=value\", comment and author are metadata. The container is paused during the commit unless noPause=true. Needs the images:commit permission. Returns the new image id for image.get.",
		Aliases:        []string{"docker commit", "snapshot container to image"},
		RelatedActions: []string{ActionList, "image.get", "image.tag", "image.list"},
		Params: map[string]toolutil.ParamNote{
			"containerId": {Description: containerIDNote, Example: exampleName},
			"repository":  {Description: "Repository of the new image, such as registry.example.com/team/web-snapshot. Left out, the image is untagged and only its id identifies it.", Example: "registry.example.com/team/web-snapshot"},
			"tag":         {Description: "Tag of the new image, such as v2. Used only together with repository, and Docker tags it latest when repository is set and tag is left out.", Example: "v2"},
			"comment":     {Description: "Message stored with the new image, as docker commit -m records it. Surrounding spaces are trimmed.", Example: "Snapshot before upgrading nginx"},
			"author":      {Description: "Author stored in the new image's metadata, such as a name and email address. Surrounding spaces are trimmed.", Example: "Ops Team <ops@example.com>"},
			"changes":     {Description: "Dockerfile instructions applied to the new image's configuration, one per item, such as ENV KEY=value, CMD, EXPOSE, LABEL, USER or WORKDIR.", Example: []any{"ENV APP_MODE=snapshot"}},
		},
		Example:   map[string]any{"containerId": exampleName, "repository": "registry.example.com/team/web-snapshot", "tag": "v2", "comment": "Snapshot before upgrading nginx"},
		NextSteps: []string{"The returned id is the new image: inspect it with `image.get`, or give an untagged one a name with `image.tag`."},
	},
	ActionGenerateCompose: {
		Usage:          "Writes a docker-compose.yml describing existing containers. containerIds (at least one, from container.list) is required, and since Arcane v3.5.0 takes names and short IDs too and answers 404 for one that matches no container. Returns the YAML in composeContent, with the environment of each container in the clear, and changes nothing: pass it to project.create to manage those services as a Compose project.",
		Aliases:        []string{"containers to compose", "docker-compose from container"},
		RelatedActions: []string{ActionList, "project.create"},
		Params: map[string]toolutil.ParamNote{
			"containerIds": {Description: "IDs of the containers to describe, at least one, the id field of `container.list`. Since Arcane v3.5.0 a name or a short ID works too, so pass the id to an older one.", Example: []any{exampleContainerID}},
		},
		Example:   map[string]any{"containerIds": []any{exampleContainerID, exampleContainerID2}},
		NextSteps: []string{"To manage these services as a Compose project, pass composeContent as the compose content of `project.create` (the containers themselves are not changed)."},
	},
	ActionCounts: {
		Usage:          "Just the counts, without listing: runningContainers, stoppedContainers (every non-running state, paused and created included), totalContainers, unhealthyContainers (status reports unhealthy) and updatesAvailable (standalone containers, not Compose ones, whose image has an update). Arcane's internal and hidden containers count only with includeInternal/includeHidden. container.list returns the same counts except updatesAvailable alongside the rows.",
		Aliases:        []string{"how many containers"},
		RelatedActions: []string{ActionList, ActionStatsAll},
		Example:        map[string]any{"includeInternal": true},
		NoNextSteps:    "The answer is five counts, a summary with no object to act on.",
	},
	ActionSetAutoUpdate: {
		Usage:          "enabled=false adds the container's name to the autoUpdateExcludedContainers setting so the scheduled auto-update (and updater.run with automatic=true) skips it, and enabled=true removes it. With the autoUpdateMode setting include (Arcane v3.2.0, exclude by default) the same list is the include list instead: enabled=true adds the name, enabled=false removes it, and only listed containers (or those with the label com.getarcaneapp.arcane.updater=true) are updated automatically. Manual updater.run calls (since Arcane v2.17.1) and updater.container_update update it anyway. Keyed by name, so it survives recreation under the same name. Refused (409) for a container whose com.getarcaneapp.arcane.updater label decides: false in either mode, or true in include mode (change the label instead). containerId from container.list. Verify with autoUpdateEnabled (and autoUpdateInclude for the mode) in container.get.",
		Aliases:        []string{"exclude from auto-update", "disable auto update"},
		RelatedActions: []string{ActionGet, "settings.get", "updater.run", "updater.container_update"},
		Params: map[string]toolutil.ParamNote{
			"containerId": {Description: containerIDNote + " The exclusion is stored under the container's name.", Example: exampleName},
		},
		Example:     map[string]any{"containerId": exampleName, "enabled": false},
		NoNextSteps: "The answer is only a confirmation message, and the setting applies by itself at the next scheduled auto-update.",
	},
	ActionLogsDownload: {
		Usage:          "Returns the container's complete log (every retained line, stdout and stderr, timestamped) as text in content. Output beyond ARCANE_MCP_MAX_DOWNLOAD_BYTES (default 4 MiB) is cut off with truncated=true, and an empty log returns no content. containerId from container.list, needs containers:logs. For the recent tail or to follow new lines use container.logs.",
		Aliases:        []string{"export logs", "save logs"},
		RelatedActions: []string{ActionLogs, ActionList},
		Params: map[string]toolutil.ParamNote{
			"containerId": {Description: containerIDNote, Example: exampleName},
		},
		Example:   map[string]any{"containerId": exampleName},
		NextSteps: []string{"When truncated is true the newest lines are missing: read them with `container.logs` and a tail or since."},
	},
}

// statsAllInput is the input of container.stats_all.
type statsAllInput struct {
	EnvironmentID string   `json:"environmentId,omitempty" jsonschema:"Environment ID. Optional: defaults to the configured environment."`
	ContainerIDs  []string `json:"containerIds,omitempty" jsonschema:"Full IDs of the containers to sample (Arcane samples the first 500). Optional: defaults to the running containers among the first 500."`
	Samples       int      `json:"samples,omitempty" jsonschema:"Number of batches to collect, about two seconds apart. Defaults to 1, capped at 60."`
	Seconds       int      `json:"seconds,omitempty" jsonschema:"Longest time to wait for the batches, in seconds. Defaults to 10, capped at 120."`
}

func statsAllSchema() map[string]any {
	sch := toolutil.SchemaFor[statsAllInput]()
	sch["additionalProperties"] = false
	return sch
}

// statsAllHandler samples the batched container stats stream. Arcane's
// /ws/containers/stats sends nothing until the client subscribes with
// {"containerIds": [...]}, so the handler resolves the running containers
// (unless given) and sends that subscription before collecting.
func statsAllHandler(ctx context.Context, deps *toolutil.Deps, _ *toolutil.ActionSpec, args map[string]any) (*toolutil.Result, error) {
	in, err := toolutil.DecodeArgs[statsAllInput](args)
	if err != nil {
		return nil, err
	}
	env, err := deps.Environment(in.EnvironmentID)
	if err != nil {
		return nil, err
	}
	ids := in.ContainerIDs
	if len(ids) == 0 {
		if ids, err = runningContainerIDs(ctx, deps, env); err != nil {
			return nil, err
		}
		if len(ids) == 0 {
			return &toolutil.Result{Data: map[string]any{"count": 0, "containers": 0, "note": "No container is running in this environment."}}, nil
		}
	}
	n := min(max(in.Samples, 1), 60)
	seconds := in.Seconds
	if seconds <= 0 {
		seconds = 10
	}
	sub, err := json.Marshal(map[string][]string{"containerIds": ids})
	if err != nil {
		return nil, fmt.Errorf("encode the container stats subscription: %w", err)
	}
	conn, err := deps.Client.DialWebSocket(ctx, "/agents/"+url.PathEscape(env)+"/ws/containers/stats", nil, false)
	if err != nil {
		return nil, err
	}
	if err = conn.Write(ctx, websocket.MessageText, sub); err != nil {
		_ = conn.CloseNow()
		return nil, fmt.Errorf("subscribe to container stats: %w", err)
	}
	limit := deps.MaxDownloadBytes
	if limit <= 0 {
		limit = toolutil.DefaultMaxDownloadBytes
	}
	msgs, reason, err := toolutil.CollectWS(ctx, conn, toolutil.CollectOptions{
		Window: toolutil.StreamWindow(seconds), MaxMessages: n, MaxBytes: limit, EOFEndsStream: true,
	})
	if err != nil {
		return nil, livestream.StreamFailure(err, livestream.AgentRefused, "")
	}
	res, err := livestream.SamplesResult(msgs, seconds, reason)
	if err != nil {
		return nil, err
	}
	res.Data["containers"] = len(ids)
	return res, nil
}

// runningContainerIDs lists the IDs of the environment's running containers.
func runningContainerIDs(ctx context.Context, deps *toolutil.Deps, env string) ([]string, error) {
	var page struct {
		Data []struct {
			ID    string `json:"id"`
			State string `json:"state"`
		} `json:"data"`
	}
	q := url.Values{"limit": {"500"}, "includeInternal": {"true"}}
	if err := deps.Client.JSON(ctx, arcane.Request{Path: "/agents/" + url.PathEscape(env) + "/containers", Query: q}, &page); err != nil {
		return nil, fmt.Errorf("list running containers: %w", err)
	}
	ids := make([]string, 0, len(page.Data))
	for _, c := range page.Data {
		if c.State == "running" {
			ids = append(ids, c.ID)
		}
	}
	return ids, nil
}

// Specs returns the container domain's catalog actions.
func Specs() []toolutil.ActionSpec {
	return overlay.MustApply(generatedSpecs())
}
