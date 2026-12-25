// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package system

import (
	"net/url"
	"strconv"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools/livestream"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

var stats = livestream.SamplesSpec{
	PathTemplate: "/agents/{env}/ws/system/stats",
	// An agent sees one caller, its manager (auth/handler.go setAgentUser,
	// Arcane v3.4.1), so its five streams are everyone's together.
	Refusal: livestream.AgentRefused + ", as it does while five stats streams of any users are open on it",
	Extra: map[string]any{
		"intervalSeconds": map[string]any{"type": "integer", "minimum": 1, "description": "Seconds between samples when collecting more than one. Defaults to Arcane's own interval."},
	},
	Query: func(args map[string]any) url.Values {
		q := url.Values{}
		if v, ok := args["intervalSeconds"].(float64); ok && v > 0 {
			q.Set("interval", strconv.Itoa(int(v)))
		}
		return q
	},
}

// actionServerAppVersion reads which version the manager runs and which is
// the newest, what an upgrade starts from. A domain package imports no other
// one, so the ID is written here.
const actionServerAppVersion = "server.app_version"

// Example values the examples share. Arcane v3.2.1 gives the manager's
// own environment the ID "0" (backend/internal/environment,
// LocalEnvironmentID) and every other environment a random version 4 UUID,
// so exampleEnvironmentID is one drawn for these examples. The docker run
// command is the one the e2e suite converts
// (test/e2e/suite/core_image_test.go), and the target version a semver
// release tag, the form Arcane resolves it to
// (upgrade/service.go resolveSelfUpgradeTargetImage).
const (
	exampleEnvironmentID = "b7c2210a-6cb6-4363-b778-dcd880100185"
	exampleManagerEnvID  = "0"
	exampleDockerRun     = "docker run -d --name web -p 8080:80 -e GREETING=hi -v data:/data nginx:1.27"
	exampleTargetVersion = "v3.3.1"
)

// untilNote describes the until of every prune option that takes one: a
// manual prune passes it to Docker as its until filter
// (system/children/prune/service.go pruneContainers, pruneNetworks,
// pruneBuildCache, and image/service.go PruneImages, at v3.5.0).
const untilNote = "Cutoff for mode olderThan, passed to Docker as its until filter: a Go duration relative to the daemon's clock such as 24h, a Unix timestamp or an RFC 3339 date. Required with olderThan (refused before Arcane is called without it) and ignored by every other mode."

// imagesUntilNote adds what the cutoff is compared with for images, which
// depends on Docker's image store and API version (see image.prune).
const imagesUntilNote = untilNote + " Docker's classic image store compares the date the image was built, so an old image pulled a moment ago goes too, and its containerd store when each tag was stored on the host. With a Docker API older than 1.44, Arcane v3.5.0 or later compares the build date itself and reads a date without a time zone in its own."

// overlay refines the generated declarations of the system domain:
// discovery hints, narrative, and handlers for actions with behavior of
// their own. Sources cited are Arcane v3.2.1's backend/internal/system:
// handler.go and service.go (health, docker info, bulk container
// actions, convert), children/prune (prune and disk usage) and
// children/upgrade (self-upgrade, upgrade jobs, progress), plus
// api/ws/system_stats.go for the stats stream.
var overlay = toolutil.Overlay{
	ActionPruneAll: {
		// Arcane's summary offers a comma-separated environment list, which
		// this server refuses (one environment per call).
		Description: "Remove unused Docker resources (containers, images, volumes, networks, build cache)",
		Usage: "Prunes several resource types of one environment in one call. Each is an object {mode, until}: containers none|stopped|olderThan, images none|dangling|all|olderThan, " +
			"volumes none|anonymous|all (all also removes unused named volumes), networks none|unused|olderThan, buildCache none|unused|all|olderThan. " +
			"Modes are spelled exactly: since Arcane v3.3.0 an unknown one is refused with 422, an older Arcane does not refuse it (a volumes mode other than anonymous prunes named volumes too), so this server refuses it before calling. " +
			"until is required with olderThan (a duration such as 24h or a timestamp). Omitted resources are left alone. Containers go first, then the other types together. " +
			"Runs in the background and returns only an activityId (an already running prune of the environment returns its activityId instead). Follow its status, messages and errors with activity.get. Needs system:prune.",
		Aliases:        []string{"docker system prune", "clean up docker", "free disk space"},
		RelatedActions: []string{ActionDiskUsage, "activity.get", "image.prune", "volume.prune", "network.prune", "container.list"},
		ConfirmNote:    &toolutil.ConfirmNote{Text: "Everything the options select goes on the whole environment, not only what this conversation created, and pruned volumes lose their data."},
		Params: map[string]toolutil.ParamNote{
			"containers":       {Description: "How to prune stopped containers. Left out (or mode none), containers are kept. Containers go first, before the other resource types, so what they used can go too."},
			"containers.mode":  {Description: "none keeps containers, stopped removes every stopped container (Docker's container prune), olderThan only the stopped ones created before until. Since Arcane v3.5.0 a stopped container that a Podman quadlet manages is kept.", Example: "stopped"},
			"containers.until": {Description: untilNote, Example: "24h"},
			"images":           {Description: "How to prune images. Left out (or mode none), images are kept. An image that a container left on the host uses, a stopped one included, is kept. Arcane's volume tools image is never pruned, and since Arcane v3.5.0 neither is its backup image. Since then the images go one by one, and a failure stops the rest and shows in the activity although the ones before it are gone. On Docker's classic image store the base of an image that stays is not removed, but with two or more tags it loses them all."},
			"images.mode":      {Description: "none keeps images, dangling removes untagged images no container uses, all every image no container uses, olderThan the unused images older than until.", Example: "dangling"},
			"images.until":     {Description: imagesUntilNote, Example: "168h"},
			"volumes":          {Description: "How to prune volumes, with all their data. Left out (or mode none), volumes are kept. Arcane first removes its idle volume browser helpers. Volumes a remaining container references, Arcane's internal volumes and its backup volume are never pruned."},
			"volumes.mode":     {Description: "none keeps volumes, anonymous removes unused anonymous volumes only, all also removes unused named volumes.", Example: "anonymous"},
			"networks":         {Description: "How to prune networks. Left out (or mode none), networks are kept."},
			"networks.mode":    {Description: "none keeps networks, unused removes every network without a running container (Docker's network prune, so also networks only stopped containers use, which then fail to start), olderThan only the unused ones created before until.", Example: "unused"},
			"networks.until":   {Description: untilNote, Example: "24h"},
			"buildCache":       {Description: "How to prune the build cache. Left out (or mode none), the build cache is kept."},
			"buildCache.mode":  {Description: "none keeps the cache, unused runs Docker's build cache prune (dangling records), all removes every unused cache record (like docker builder prune --all), olderThan removes the records unused would remove that were last used before until.", Example: "unused"},
			"buildCache.until": {Description: untilNote, Example: "72h"},
		},
		Example: map[string]any{
			"environmentId": exampleEnvironmentID,
			"containers":    map[string]any{"mode": "stopped"},
			"images":        map[string]any{"mode": "dangling"},
			"networks":      map[string]any{"mode": "unused"},
			"buildCache":    map[string]any{"mode": "olderThan", "until": "72h"},
		},
		NextSteps: []string{"The prune runs in the background: follow the returned activityId with `activity.get` until its status is final. A failed resource type shows there with its error, the counts of what was removed do not, and `system.disk_usage` shows what is left."},
		Handler:   pruneAll,
	},
	ActionContainersLifecycle: {
		Usage: "Starts or stops the containers of the whole environment, as action says, up to five at a time. startall starts every container in state exited or created, except Arcane's internal helper containers (paused, restarting or dead ones are left alone). startstopped starts only exited ones. " +
			"stopall sends a stop to every container except Arcane's own (manager, agents, upgraders) and its internal helpers, already stopped ones included, interrupting all workloads, and needs confirm=true. On a Podman host it stops each running container whose PODMAN_SYSTEMD_UNIT label names a loaded systemd unit that owns it through that unit, a quadlet's or not, as container.lifecycle stop does: the unit of a .container quadlet removes its container and that container's anonymous volumes (named volumes stay), and the unit of a .kube quadlet or of Podman's podman-kube@ template stops at the first of its containers stopped and runs podman kube down, which removes every pod of the manifest and deletes the Podman secrets named like its Secrets, or whose ID starts with such a name. Use container.lifecycle for one container or project.lifecycle for a stack. " +
			"Needs containers:start (startall, startstopped) or containers:stop (stopall). The result lists the started or stopped and the failed container IDs with errors, success is false if any failed, and activityId names the activity Arcane records for the run. Arcane answers 500 when it cannot list the containers.",
		Aliases:         []string{"stop everything", "start all containers", "start stopped containers", "stop all containers"},
		RelatedActions:  []string{"container.list", "container.lifecycle", "project.lifecycle", "activity.get"},
		DestructiveWhen: []toolutil.DestructiveCondition{{Param: "action", Values: []any{"stopall"}}},
		ConfirmNote:     &toolutil.ConfirmNote{Text: "Every container of the environment stops, those of other projects and users too, except Arcane's own and its internal helpers. On a Podman host the units of .container quadlets stop and remove their containers with those containers' anonymous volumes (named volumes stay), and the units of .kube quadlets (and podman-kube@ units) stop too and run podman kube down: their pods are removed and the Podman secrets named like their manifests' Secrets, or whose ID starts with such a name, are deleted (for a .kube quadlet with KubeDownForce=true in [Kube], also the volumes named like its PersistentVolumeClaims and like the claims, ConfigMaps and Secrets its Pod documents mount, or the single volume whose name starts with such a name when no volume has that name)."},
		Params: map[string]toolutil.ParamNote{
			"action": {Description: "startall starts exited and created containers, startstopped only exited ones, stopall stops every container but Arcane's own and its helpers (needs confirm=true).", Example: "startstopped"},
		},
		Example:   map[string]any{"environmentId": exampleEnvironmentID, "action": "startstopped"},
		NextSteps: []string{"For each ID in failed, errors holds Docker's reason, and `container.logs` shows why that container stops or will not start."},
	},
	ActionConvertDockerRun: {
		Usage: "Pass dockerRunCommand, a full 'docker run ...' command line. Nothing is created or run. Returns dockerCompose (YAML), envVars (env-file text) and serviceName. " +
			"A command line Arcane cannot parse answers 400 Failed to parse docker run command, and one it parses but cannot convert 500. Feed the result to project.create to deploy it as a Compose project. Needs containers:create.",
		Aliases:        []string{"docker run to compose", "composerize"},
		RelatedActions: []string{"project.create", "container.create", "container.generate_compose"},
		Params: map[string]toolutil.ParamNote{
			"dockerRunCommand": {Description: "A full docker run command line as typed in a shell, starting with docker run. Arcane only parses it: nothing is created or run.", Example: exampleDockerRun},
		},
		Example:   map[string]any{"environmentId": exampleEnvironmentID, "dockerRunCommand": exampleDockerRun},
		NextSteps: []string{"To deploy it, pass dockerCompose as the compose content and envVars as the env content of `project.create`, then start the project with `project.deploy` with action up."},
	},
	ActionDockerInfo: {
		Usage: "Returns the daemon's docker info (ServerVersion, NCPU, MemTotal, container and image counts, storage Driver, Swarm state, Warnings) plus apiVersion, os, arch, gitCommit, goVersion and buildTime from its version. " +
			"When Arcane runs outside a container (an LXC guest, say), NCPU and MemTotal are capped at its cgroup limits. A daemon that does not answer fails the call with 500. " +
			"Use system.stats for live CPU/memory usage and server.app_version for Arcane's own version. Needs system:read.",
		Aliases:        []string{"docker info", "docker version", "daemon info"},
		RelatedActions: []string{ActionStats, ActionDiskUsage, actionServerAppVersion, "swarm.info"},
		Example:        map[string]any{"environmentId": exampleEnvironmentID},
		NoNextSteps:    "The answer is a read-only report of the daemon and its host, and nothing in it hands an ID or a task on.",
	},
	ActionDiskUsage: {
		Usage: "Bytes a prune could reclaim on the environment's Docker host, from Docker's disk usage: unusedImagesBytes (the unique size of images no container uses, Arcane's helper images left out), " +
			"buildCacheBytes (build cache records not in use), unusedVolumesBytes (volumes no container references, Arcane's internal and backup volumes left out) and stoppedContainersBytes (writable layers of containers not running, paused or restarting). " +
			"These are what system.prune_all would select with images all, volumes all, containers stopped and buildCache unused. Networks hold no space and are not counted. It removes nothing. A Docker that cannot report its disk usage fails the call with 500. Needs system:read.",
		Aliases:        []string{"docker system df", "disk usage", "reclaimable space"},
		RelatedActions: []string{ActionPruneAll, ActionDockerInfo, ActionStats},
		Example:        map[string]any{"environmentId": exampleEnvironmentID},
		NextSteps:      []string{"To reclaim the space, `system.prune_all` removes what its options select."},
	},
	ActionHealth: {
		Usage: "Pings the Docker daemon of environmentId (HEAD request, no response body): returns status ok with httpStatus 200 when the daemon answers. " +
			"When Docker does not answer, Arcane returns 503 and the call fails with that status. The cheapest liveness check of one environment's Docker: " +
			"system.docker_info returns the daemon's details instead (a heavier call that also fails when Docker is down), server.health checks the Arcane manager itself, not Docker, " +
			"and environment.test probes and records the manager's connection to an environment. Needs system:read.",
		Aliases:        []string{"docker ping", "is docker up", "is docker responding"},
		RelatedActions: []string{ActionDockerInfo, "server.health", "environment.test", ActionStats},
		Example:        map[string]any{"environmentId": exampleEnvironmentID},
		NoNextSteps:    "The answer is only status ok, and a Docker daemon that does not answer fails the call instead.",
	},
	ActionUpgradeCheck: {
		Usage: "Only checks whether the Arcane instance serving environmentId can upgrade itself: canUpgrade true means it found its own container on the Docker it manages, not that a newer version exists. " +
			"Use server.app_version (updateAvailable, newestVersion) for that, or environment.version for an agent. A failed check comes back as canUpgrade false with error true and the reason in message, not as an HTTP error: " +
			"Arcane not running in a container on that Docker (arcane is not running in a Docker container), local Docker disabled, Arcane run from a Podman Quadlet unit (update it with podman auto-update instead), or, since Arcane v3.5.0, Arcane run as a Docker Swarm service (redeploy its stack or update the service's image instead). An older Arcane or agent run as a Swarm service answers canUpgrade true: do not call system.upgrade there. Needs system:read.",
		RelatedActions: []string{actionServerAppVersion, "environment.version", ActionUpgrade},
		Example:        map[string]any{"environmentId": exampleEnvironmentID},
		NextSteps:      []string{"When canUpgrade is true and a newer release exists (updateAvailable of `server.app_version`, or of `environment.version` for an agent), `system.upgrade` performs the upgrade."},
	},
	ActionUpgrade: {
		Usage: "Self-upgrades the Arcane instance serving environmentId (the manager for environment 0, that agent through its tunnel for a remote one) and answers at once: in the background it pulls the target image with the registry credentials Arcane holds for it, " +
			"then starts an upgrader container from that image, which recreates Arcane's container, so the API drops briefly. " +
			"When Arcane reaches Docker over TCP (a socket proxy), the upgrader joins a network that reaches it, and since Arcane v3.2.1 a user-defined one gives it the alias arcane-upgrader. Since v3.2.1 too, on an SELinux host the upgrader runs with label=disable unless Arcane is privileged or sets a label option. " +
			"The target is the newest version of the version check, or targetVersion. When Arcane's container belongs to a Compose project Arcane manages, that project's compose image is set to the target after the pull, before the upgrader starts. " +
			"upToDate true means the instance's own version check finds it on the newest image (targetVersion does not change it): the image is pulled again and the container stays. One upgrade at a time: another call answers 409 while an upgrade or an upgrader container runs, " +
			"and so does an Arcane run from a Podman Quadlet unit or, since Arcane v3.5.0, as a Docker Swarm service. An older Arcane or agent does not refuse as a Swarm service and would replace the container of its task, so do not call it there: redeploy the stack instead. Arcane not running in a container answers 500 (system.upgrade_check tells beforehand). Needs system:upgrade.",
		Aliases:        []string{"update arcane", "self update"},
		RelatedActions: []string{ActionUpgradeCheck, actionServerAppVersion, ActionUpgradeProgress, ActionUpgradeJobStart},
		ConfirmNote:    &toolutil.ConfirmNote{Text: "Arcane's container on that environment is replaced by one from the target image, so the instance and every call through it drop until the new one is up."},
		Params: map[string]toolutil.ParamNote{
			"targetVersion": {
				Description: "Release to upgrade to, a semver version with or without the v prefix, used instead of the newest version of the version check. It applies when Arcane runs from an exact release tag (such as v3.2.0), and an older release than the running one is refused. A channel tag such as latest is pulled again as it is, and a digest-pinned image moves to the newest digest.",
				Example:     exampleTargetVersion,
			},
		},
		Example:   map[string]any{"environmentId": exampleManagerEnvID, "targetVersion": exampleTargetVersion},
		NextSteps: []string{"Unless upToDate is true, the upgraded instance drops while Arcane recreates its container. `system.upgrade_progress` follows the pull and the upgrader until then. For the manager, wait until `server.health` answers again and read currentVersion from `server.app_version`, for an agent read it from `environment.version`. On the manager, a failure after the call is recorded as an event of type system.upgrade, listed by `event.list`."},
	},
	ActionUpgradeJobStart: {
		Description: "Upgrade Arcane on the environments named, the manager last",
		Usage: "Starts an upgrade job on the manager for exactly the environments environmentIds lists (0 is the manager, which restarts last). The job always runs on the manager, whatever environment the server is configured with. " +
			"Remote environments go first, up to 16 at a time, each sent the manager's newest version, and an agent that cannot be reached is marked skipped_offline. Since Arcane v3.3.0 an environment, the manager included, that already runs the newest version is marked up_to_date and left alone. " +
			"Since Arcane v3.2.0 the list travels in the request path and there is no upgrade-everything call: list every environment to upgrade, from environment.list. The list is sent in the body too, which Arcane v3.0.x and v3.1.x read (they would upgrade every enabled environment without it) and v3.2.0 and later ignore. On those older releases only a list of one environment works, as their path names one environment. " +
			"An unknown or disabled environment answers 400 naming it, and a job already running 409. The manager is left out of the job when its local Docker is disabled (ARCANE_LOCAL_DOCKER_ENABLED=false), and a list of only the manager then fails with no environments to upgrade. " +
			"Needs system:upgrade in every listed environment, checked again when the job runs. Every call needs confirm=true. Returns the job with its id, status and per-environment results. " +
			"Follow it with system.upgrade_job_get, or watch the manager's own progress with system.upgrade_progress.",
		Aliases:        []string{"upgrade all environments", "update fleet", "update all"},
		RelatedActions: []string{ActionUpgradeJobGet, ActionUpgradeProgress, ActionUpgrade, "environment.list"},
		ConfirmNote:    &toolutil.ConfirmNote{Text: "This upgrades Arcane on every environment environmentIds lists, and when it lists 0 the manager itself last, which restarts.", Lists: []string{"environmentIds"}},
		Params: map[string]toolutil.ParamNote{
			"environmentIds": {Description: "IDs of the environments to upgrade, from `environment.list`, at least one: 0 is the manager. Each must be an ID of its own (no comma), and a repeated one counts once.", Example: []any{"259558cc-cab6-4c04-9844-cec1354aa172", "0"}},
		},
		Example:     map[string]any{"environmentIds": []any{"259558cc-cab6-4c04-9844-cec1354aa172", exampleManagerEnvID}},
		NextSteps:   []string{"Poll `system.upgrade_job_get` until status is final: each environment's entry in results shows its stage and error. When the manager is in the job it restarts last, so the API drops briefly near the end."},
		InputSchema: upgradeJobStartSchema(),
		Handler:     upgradeJobStart,
	},
	ActionUpgradeJobGet: {
		Usage: "Returns the manager's latest upgrade job, whatever environment environmentId names (the route stays on the manager, so an agent's ID gives the same job): " +
			"status (running, pending_restart while the manager restarts, completed or failed), username, managerVersionAtStart, managerDigestAtStart, managerTargetVersion, error, completedAt and results, " +
			"one per environment with environmentId, environmentName, status (pending, updating, updated, triggered, up_to_date, skipped_offline or failed), stage, percent, fromVersion, toVersion, logs and error, " +
			"only for the environments where the caller holds system:read. Answers 404 no upgrade job found until system.upgrade_job_start has run once on this manager. Needs system:read.",
		RelatedActions: []string{ActionUpgradeJobStart, ActionUpgradeProgress, "environment.version"},
		Example:        map[string]any{"environmentId": exampleManagerEnvID},
		NextSteps: []string{
			"Read it again while the job runs. For an environment whose result failed, read its version with `environment.version` before retrying it alone with `system.upgrade` on that environmentId.",
		},
	},
	ActionUpgradeProgress: {
		Title:       "Watch upgrade progress",
		Description: "Listen for a window to an instance's self-upgrade progress events",
		Usage: "Listens for a window (seconds, default 5, at most 120, or until maxEvents) to the self-upgrade progress of the Arcane instance serving environmentId (an agent's through its tunnel), as server-sent events: " +
			"type stage, progress, log or done, with percent, message, fromVersion, toVersion and replay. While an upgrade runs it replays the events so far (replay true) and then follows new ones until done. " +
			"After an upgrade that ended without restarting the instance (it failed, or the image was already the newest), it replays that upgrade's events, the last one done, and ends. " +
			"On an instance that has run no upgrade since it started, the stream ends at once: the lines of an upgrade log written in the last 15 minutes, if any, as replayed log events, then one done event with percent 100 and toVersion the running version. " +
			"Returns the events received with why collection stopped. Use system.upgrade_job_get for a job's overall state. Needs system:read.",
		Aliases:        []string{"upgrade log", "watch upgrade"},
		RelatedActions: []string{ActionUpgradeJobGet, ActionUpgrade, ActionUpgradeJobStart},
		Mutating:       new(false), Idempotent: new(true),
		InputSchema: toolutil.SchemaFor[livestream.EnvironmentSSEInput](),
		Handler:     livestream.EnvironmentSSEHandler("/agents/{env}/system/upgrade/progress"),
		Example:     map[string]any{"environmentId": exampleManagerEnvID, "seconds": 30},
		NoNextSteps: "The answer is the progress events of the window, read for their own sake: another call listens again.",
	},
	ActionMetrics: {
		Description:    "Get the recorded CPU, memory, disk and load average history of the environment's host, and that of its Arcane instance's own network traffic",
		Usage:          "The recorded history of the host's CPU, memory, disk, load average and, where sensors exist, temperatures, and of Arcane's own network traffic, as averages per bucket of bucketSeconds over range (1h by default, 6h, 24h or 7d, about 300 points at most), where system.stats samples them live. Each point has cpuPercent, memoryPercent and diskPercent beside the bytes behind them, and its disk figures are sums over every disk Arcane can see, as in system.stats. disks lists those disks one by one, as the latest sample found them. networkRxBytesPerSecond and networkTxBytesPerSecond are the traffic of Arcane's own container, not the host's, unless it uses host networking or HOST_PROC points at the host's mounted /proc. The environment samples every sampleIntervalSeconds (the metricsSampleInterval setting, 30 unless set), so one just started has few points or none. enabled false means it has stopped recording (the metricsEnabled setting), so the points only show the past. A gap wider than bucketSeconds between points means no samples, and a network rate is null where no sample had one. For one workload use container.metrics or project.metrics. Needs Arcane v3.4.0 or later.",
		Aliases:        []string{"host cpu history", "host resource history"},
		RelatedActions: []string{ActionStats, ActionTemperatures, "container.metrics", "project.metrics"},
		Params: map[string]toolutil.ParamNote{
			"range": {Description: "How far back the history goes: 1h (the default), 6h, 24h or 7d. Arcane keeps samples for metricsRetentionDays, 7 days unless set.", Example: "24h"},
		},
		Example:     map[string]any{"environmentId": exampleEnvironmentID, "range": "24h"},
		NoNextSteps: "The answer is the recorded history itself, a read with nothing to carry over.",
	},
	ActionTemperatures: {
		Usage:          "Reads the host's temperature sensors now, in degrees Celsius: cpuTemperature, memoryTemperature and diskTemperature are averages of the sensors Arcane recognizes for each, and sensors lists every reading as key (the sensor's name) and temperature. Readings of 0 or less and above 150 are dropped as false. Every field is left out on a host without readable sensors, which is usual on a virtual machine, so an empty answer is not a failure. For the past values use system.metrics, for the load system.stats. Needs Arcane v3.4.0 or later.",
		Aliases:        []string{"cpu temperature", "host sensors"},
		RelatedActions: []string{ActionMetrics, ActionStats},
		Example:        map[string]any{"environmentId": exampleEnvironmentID},
		NoNextSteps:    "The answer is the sensor readings themselves, a read-only snapshot of the host that hands nothing on.",
	},
	ActionStats: {
		Title:       "Get host resource usage",
		Description: "Sample the Docker host's live CPU, memory, disk and GPU usage, load average and temperatures, and its Arcane instance's own network traffic",
		// internal/system/children/host: Collect, readNetworkCounters (the
		// interfaces of /proc/1/net/dev, which are Arcane's container's
		// unless HOST_PROC says otherwise) and listDiskPartitions, and
		// api/ws/system_stats.go SystemStats (Arcane v3.4.1).
		Usage: "Each sample has cpuUsage (percent), memoryUsage/memoryTotal and diskUsage/diskTotal in bytes, cpuCount, loadAverage1, loadAverage5 and loadAverage15, architecture, platform, hostname and per-GPU stats, measured by the Arcane instance serving environmentId (the manager or that agent) on its host. " +
			"diskUsage and diskTotal are sums over every entry of disks, not the figures of one filesystem: disks lists first the filesystem holding the diskUsagePath setting (default /app/data/projects, else /), then every other disk-backed one mounted where Arcane can see it, each counted once, boot partitions and read-only images left out, with its mountpoint, device, fstype, usedBytes and totalBytes. To tell whether one disk is full read its own entry, because the sum can hide it. A disk that is not mounted into Arcane's container is not there. " +
			"networkRxBytes and networkTxBytes are running totals of the network namespace Arcane runs in: the traffic of Arcane's own container, not the host's, unless it uses host networking or HOST_PROC points at the host's mounted /proc. Subtract two samples for a rate. cpuTemperature, memoryTemperature and diskTemperature are there only on a host with readable sensors. An agent older than Arcane v3.4.0 sends none of disks, load, network and temperatures, and its disk figures are those of the one filesystem. " +
			"Pass samples (up to 60) with intervalSeconds (Arcane default 2, at most 60) to watch a trend, and seconds bounds the wait. Arcane allows five stats streams per user at a time and refuses more with 429. On an agent those five are shared by every user, and the refusal comes without its reason. For the past use system.metrics, for per-container usage container.stats_all.",
		Aliases:        []string{"host stats", "server load", "system resources", "load average", "disk space left"},
		RelatedActions: []string{ActionMetrics, ActionTemperatures, ActionDockerInfo, "container.stats_all", ActionDiskUsage},
		Mutating:       new(false), Idempotent: new(true),
		InputSchema: stats.Schema(),
		Handler:     stats.Handler(),
		Params: map[string]toolutil.ParamNote{
			"intervalSeconds": {Description: "Seconds between the samples Arcane sends. Arcane defaults to 2 and caps it at 60.", Example: 2},
		},
		Example:     map[string]any{"environmentId": exampleEnvironmentID, "samples": 5, "intervalSeconds": 2, "seconds": 20},
		NoNextSteps: "The answer is the samples themselves, a read-only snapshot of the host that hands nothing on.",
	},
}

// Specs returns the system domain's catalog actions.
func Specs() []toolutil.ActionSpec {
	return overlay.MustApply(generatedSpecs())
}
