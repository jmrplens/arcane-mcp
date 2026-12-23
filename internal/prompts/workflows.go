// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package prompts

// Argument names shared by several prompts. They are the parameter names of
// the actions they feed, so the model passes them through unchanged, and they
// are stable: completions key on them.
const (
	ArgEnvironmentID = "environmentId"
	ArgContainerID   = "containerId"
	ArgProjectID     = "projectId"
	ArgVolumeName    = "volumeName"
	ArgServiceID     = "serviceId"
	ArgImageID       = "imageId"
	ArgServices      = "services"
	ArgSeverity      = "severity"
	ArgSymptom       = "symptom"
)

// environmentArg is the optional environment every prompt takes.
var environmentArg = Arg{
	Name: ArgEnvironmentID, Title: "Environment",
	Description: "Environment ID from environment.list (\"0\" is Arcane's local host). Optional: defaults to the configured environment.",
	Kind:        KindID,
}

// All lists every prompt, in the order prompts/list returns them.
var All = []Prompt{
	diagnoseContainer,
	updateProjectImages,
	securityReport,
	cleanupDisk,
	environmentOverview,
	rollbackService,
	backupVolume,
}

var diagnoseContainer = Prompt{
	Name: "diagnose_container", Title: "Diagnose a container",
	Description: "Find out why a container is unhealthy, restarting or stopped: read its state, health-check log, logs and processes, then propose a fix and apply it only with the user's approval.",
	Args: []Arg{
		{Name: ArgContainerID, Title: "Container", Description: "Container ID or name, from container.list.", Required: true, Kind: KindID},
		environmentArg,
		{Name: ArgSymptom, Title: "Symptom", Description: "Optional: what the user saw (\"restarts every minute\", \"502 from the proxy\"), as free text.", Kind: KindText},
	},
	Goal:     "Find out why the container given as `containerId` is unhealthy, restarting or stopped, reading everything before changing anything, and explain the cause with the evidence. When `symptom` is given, it describes what the user saw: check it against what you read.",
	Requires: []string{"container.get"},
	Guide:    "diagnose-an-unhealthy-container",
	Steps: []Step{
		{Text: "`container.get` with containerId: whether it runs (state status, exit code, started and finished times, OOM kill), its health (status, failing streak and the output of the recent health-check runs, usually the answer), the health-check command, environment, mounts and networks, and the Compose project it belongs to. A hidden value in config.env is a secret's: the variable's name is usually enough."},
		{Text: "`container.logs` with containerId and tail 200: the errors around the last exit or failed probe. Add since to look at an earlier window."},
		{Text: "`container.processes` with containerId when it is running: whether the main process and its workers are there."},
		{Text: "`container.stats` with containerId when it runs but misbehaves or was OOM-killed: CPU and memory against its limits."},
		{Text: "When it belongs to a Compose project: `project.runtime` for the status and health of the sibling services it depends on, and `project.logs` for their errors."},
		{Text: "Present the cause, the evidence and the fix you propose, and wait for the user's decision before changing anything.", Changes: true},
		{Text: "Fixes, only once the user agrees: `container.lifecycle` with action restart for a transient failure. `container.redeploy` to recreate it from its image. For a Compose service, `project.deploy` with action redeploy or a compose change with `project.update` followed by `project.deploy` with action up. Afterwards, `container.get` again to check the health."},
	},
	Report: "The container's state and health, the cause you found with the log lines or probe output that show it, and the fix (applied, or recommended and awaiting approval).",
}

var updateProjectImages = Prompt{
	Name: "update_project_images", Title: "Update a Compose project's images",
	Description: "Check a Compose project for newer images, show what would change, back up its data if needed, and update its services with the user's approval, then verify.",
	Args: []Arg{
		{Name: ArgProjectID, Title: "Project", Description: "Compose project ID (id from project.list: Arcane finds a project by its ID, not its name).", Required: true, Kind: KindID},
		environmentArg,
		{Name: ArgServices, Title: "Services", Description: "Optional: comma-separated service names to update (from project.runtime). All services when left out.", Kind: KindIDList},
	},
	Goal:     "Bring the images of the Compose project given as `projectId` up to date (only the services in `services` when it is given), checking before and after, smallest change first.",
	Requires: []string{"project.get", "project.updates"},
	Guide:    "update-images-safely",
	Steps: []Step{
		{Text: "`project.get` with projectId: the project exists, its status and service counts, and no configuration error."},
		{Text: "`updater.project_check` with projectId: asks the registries about each service image and stores the result. Nothing is pulled or recreated."},
		{Text: "`project.updates` with projectId: hasUpdate, the images and services with updates and lastCheckedAt. When nothing has an update, stop and say so."},
		{Text: "`project.runtime` with projectId: the services, images and containers running now, to compare after the update."},
		{Text: "`project.compose` with projectId: the volumes the services keep data in. For each one, offer a backup with `volume_backup.create` before updating.", Changes: true},
		{Text: "`updater.status`: no update must be in progress, since another one holds the updater."},
		{Text: "Present the plan (services, current and new images, backups) and wait for the user's approval.", Changes: true},
		{Text: "`project.lifecycle` with action updateservices, projectId and the services (all when the list is empty): writes a newer tag when an update-policy label selects one, pulls and recreates them.", If: ArgServices},
		{Text: "`project.lifecycle` with action updateservices, projectId and an empty services list updates every service. `project.deploy` with action redeploy instead pulls every image of the project and brings it up again.", Unless: ArgServices},
		{Text: "`project.runtime` and `project.logs` with projectId: every service runs and is healthy on its new image, without start-up errors."},
		{Text: "`image.counts`: how much space the replaced images take. Offer `image.prune` with dangling=true to remove the untagged ones. Without dangling it removes every unused image, tagged ones included.", Changes: true},
	},
	Report: "Which services had updates (old and new image), what was backed up, what was updated, and the state of every service afterwards. Or, when nothing was changed, the pending updates you found.",
}

var securityReport = Prompt{
	Name: "security_report", Title: "Vulnerability report",
	Description: "Summarize the vulnerabilities of an environment's images (or of one image): risk score, riskiest images and findings, what is fixable and which running containers are exposed.",
	Args: []Arg{
		environmentArg,
		{Name: ArgImageID, Title: "Image", Description: "Optional: one image's sha256 ID (id from image.list) to report on instead of the whole environment.", Kind: KindID},
		{Name: ArgSeverity, Title: "Severity", Description: "Optional: comma-separated severities to list (CRITICAL, HIGH, MEDIUM, LOW, UNKNOWN). CRITICAL,HIGH when left out.", Kind: KindSeverity},
	},
	Goal:     "Report on the known vulnerabilities of the environment's images, or of the one image given as `imageId`, listing findings of the severities in `severity` (CRITICAL and HIGH when it is not given), and say what to fix first.",
	Requires: []string{"vulnerability.summary"},
	Steps: []Step{
		{Text: "`vulnerability.scanner_status`: when the scanner is not available, say so and report only stored results."},
		{Text: "`vulnerability.summary`: totals per severity, and how many images are scanned out of the total.", Unless: ArgImageID},
		{Text: "`vulnerability.overview`: risk score and trend, its drivers, exposure (findings in images used by running containers), the riskiest images and findings.", Unless: ArgImageID},
		{Text: "`vulnerability.list` with severity and fixAvailable=true: the actionable findings, each with its image. Page with start and limit.", Unless: ArgImageID},
		{Text: "`vulnerability.image_summary` with imageId: whether the image was scanned and its counts per severity (404: never scanned).", If: ArgImageID},
		{Text: "When the image was never scanned or the scan is old: `vulnerability.image_scan` with imageId starts a scan. Poll `vulnerability.image_scan_result` until its status is completed or failed.", If: ArgImageID},
		{Text: "`vulnerability.image_list` with imageId and severity: that image's findings, with installed and fixed versions.", If: ArgImageID},
		{Text: "`image.list`: which containers use the affected images (usedBy), so running exposure comes first."},
		{Text: "`image_update.summary`: whether newer images are available, often the fix."},
		{Text: "`vulnerability.ignored`: the findings hidden from these views, so the report says what it leaves out."},
		{Text: "Leave findings as they are: hide one with `vulnerability.ignore` only when the user asks for it."},
	},
	Report: "A short summary (risk score or counts per severity, scan coverage), a table of the most important findings (CVE, severity, image, package, installed and fixed version, whether a running container uses it), and the recommended fixes in order.",
}

var cleanupDisk = Prompt{
	Name: "cleanup_disk", Title: "Free disk space",
	Description: "Measure what unused images, stopped containers, volumes and networks take on an environment, show what each prune would remove, and prune only what the user approves.",
	Args:        []Arg{environmentArg},
	Goal:        "Find out what takes disk space on the environment and free it safely: measure first, show what each prune would remove, and remove only what the user approves. Data in volumes cannot be recovered once deleted.",
	Requires:    []string{"image.counts"},
	Steps: []Step{
		{Text: "`system.stats`: the host's disk usage and total, summed over the filesystems that disks lists one by one. Look there for the full one."},
		{Text: "`image.counts` and `image.list` with inUse \"false\": unused images and their sizes."},
		{Text: "`container.counts` and `container.list`: stopped containers, which keep their images and anonymous volumes in use."},
		{Text: "`volume.sizes`: size and reference count of every volume. A volume with no references holds data nobody mounts now, which is not the same as data nobody needs."},
		{Text: "`network.counts`: unused networks (no disk, but clutter)."},
		{Text: "Present a table: what each prune would remove and roughly how much it frees. Wait for the user to choose. When they want to see exactly what a prune would send first, safe mode (ARCANE_MCP_SAFE_MODE or --safe-mode, set by the operator) answers every prune with a preview of its request instead of running it.", Changes: true},
		{Text: "`image.prune` with dangling=true removes untagged images only. Without dangling it removes every unused image, tagged ones included."},
		{Text: "`network.prune` removes every network no container uses."},
		{Text: "`volume.prune` deletes unused anonymous volumes with their data. Offer `volume_backup.create` first for any volume whose data may matter."},
		{Text: "`system.prune_all` prunes several kinds at once with an explicit mode for each (containers, images, volumes, networks, build cache). It runs in the background, so follow it with `activity.get`."},
		{Text: "`system.stats` and `image.counts` again: how much was freed."},
	},
	Report: "Disk usage before (and after, when something was pruned), what each kind of resource takes, what was removed and what was kept on purpose.",
}

var environmentOverview = Prompt{
	Name: "environment_overview", Title: "Environment overview",
	Description: "A read-only health check of one environment: status, Docker host, containers and projects, pending updates, vulnerabilities and recent errors.",
	Args:        []Arg{environmentArg},
	Goal:        "Give a concise health overview of the environment without changing anything: what runs, what is wrong, and what needs attention first.",
	Requires:    []string{"container.counts"},
	Steps: []Step{
		{Text: "`environment.get` for the given environment (or `environment.list` to find the default one): status, enabled, connection."},
		{Text: "`container.counts`, `image.counts` and `system.disk_usage`: how many containers run or are stopped, how many images there are, and the disk space a prune could reclaim."},
		{Text: "`system.docker_info` and `system.stats`: Docker version, CPU, memory and disk usage, daemon warnings."},
		{Text: "`project.list`: each Compose project's status and running against total services."},
		{Text: "`container.list`: the stopped, restarting or unhealthy containers (search narrows by state)."},
		{Text: "`image_update.summary`: stored image update results (as fresh as the last check)."},
		{Text: "`vulnerability.summary`: findings per severity and scan coverage."},
		{Text: "`event.list` with severity error: recent errors, keeping those of this environment (the event log covers every environment and keeps 36 hours)."},
	},
	Report: "A short status line, then sections for host resources, workloads (projects and containers, problems first), updates, vulnerabilities and recent errors, and a list of the three most important things to look at. Change nothing. Suggest the follow-up prompts or actions instead.",
}

var rollbackService = Prompt{
	Name: "rollback_service", Title: "Roll back a Swarm service",
	Description: "Inspect a Swarm service's failing update, show what a rollback to its previous spec would change, and roll it back with the user's approval, then verify.",
	Args: []Arg{
		{Name: ArgServiceID, Title: "Service", Description: "Swarm service ID or name, from swarm_service.list (a stack's services are named <stack>_<service>).", Required: true, Kind: KindID},
		environmentArg,
	},
	Goal:     "Roll the Swarm service given as `serviceId` back to its previous spec when its latest change broke it: confirm the problem, show what the rollback changes, roll back only with the user's approval, and verify.",
	Requires: []string{"swarm_service.get", "swarm_service.redeploy"},
	Steps: []Step{
		{Text: "`swarm_service.get` with serviceId: the current spec, the previous spec and the update status. Without a previous spec there is nothing to roll back to: stop and say so."},
		{Text: "`swarm_service.tasks` with serviceId: failed or rejected tasks and their errors since the change."},
		{Text: "`swarm_service.logs` with serviceId: the errors of the new tasks."},
		{Text: "Compare the current and previous spec (image, replicas, environment, ports, resources) and show the user what the rollback would change. A scale is a change too: a rollback right after a scale undoes the scale.", Changes: true},
		{Text: "`swarm_service.redeploy` with serviceId and action rollback, once the user approves. It runs in the background."},
		{Text: "Poll `swarm_service.get` until the update status reads rollback_completed (or paused), then `swarm_service.tasks` to check that the running tasks use the previous spec."},
	},
	Report: "What broke after the change (with the task errors or log lines), what the rollback changed, and the service's state afterwards.",
}

var backupVolume = Prompt{
	Name: "backup_volume", Title: "Back up a volume",
	Description: "Back up one Docker volume with Arcane, wait for the backup to finish, check what it holds, and suggest a schedule.",
	Args: []Arg{
		{Name: ArgVolumeName, Title: "Volume", Description: "Volume name, from volume.list.", Required: true, Kind: KindID},
		environmentArg,
	},
	Goal:     "Take a backup of the volume given as `volumeName`, check that it succeeded and holds the expected files, and suggest scheduled backups. This workflow never restores anything.",
	Requires: []string{"volume.get", "volume_backup.create"},
	Guide:    "back-up-and-restore-a-volume",
	Steps: []Step{
		{Text: "`volume.get` with volumeName: the volume exists, its driver and size."},
		{Text: "`volume.usage` with volumeName: the containers that mount it. A database written during the backup can be inconsistent: tell the user and let them decide whether to stop it first."},
		{Text: "`volume_backup.list` with volumeName: earlier backups, and whether one is running now (a second one fails with 409)."},
		{Text: "`volume_backup.create` with volumeName: starts the backup (local by default, or for S3, a destination from `s3_destination.list`)."},
		{Text: "Poll `volume_backup.list` with volumeName until the new backup's status is succeeded or failed. Its id is the backupId."},
		{Text: "`volume_backup.files` with the backupId: the files it holds, to check against what the user expects."},
		{Text: "`volume_backup.policy_get` with volumeName: the current schedules. When there is none, suggest one. `volume_backup.policy_update` replaces the whole list, so only call it when the user asks."},
	},
	Report: "The backup's id, status, size and destination, a sample of the files it holds, and the backup schedule (existing or suggested).",
}
