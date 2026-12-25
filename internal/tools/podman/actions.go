// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package podman

import "github.com/jmrplens/arcane-mcp/v3/internal/toolutil"

// actionPodmanPodList lists the pods that a manifest played here makes. A
// domain package imports no other one, so the ID is written here.
const actionPodmanPodList = "podman_pod.list"

// Example values the examples share. A Podman host is usually a remote
// environment, whose ID Arcane v3.2.1 makes with uuid.New
// (backend/internal/environment/service.go:428), so the environment ID is a
// random version 4 UUID. The manifest is a minimal Kubernetes Pod as podman
// kube play reads it, with a fully qualified image (the host's
// registries.conf may not resolve short names). Names follow Podman's naming
// rule and the filter is a Podman container filter, key to values, as the
// libpod autoupdate endpoint decodes it.
const (
	exampleEnvironmentID = "a253cf58-e01e-4edf-a71e-ecf9a39e0301"
	exampleKubeYAML      = "apiVersion: v1\nkind: Pod\nmetadata:\n  name: web\nspec:\n  containers:\n    - name: nginx\n      image: docker.io/library/nginx:1.27-alpine\n      ports:\n        - containerPort: 80\n          hostPort: 8080\n"
	examplePodName       = "web"
	exampleVolumeName    = "web-data"
	exampleNetwork       = "frontend-net"
)

// exampleFilters selects the containers labeled app=web, the shape of
// PodmanAutoUpdateOptions.Filters (types/podman.go).
var exampleFilters = map[string]any{"label": []any{"app=web"}}

// kubeYAMLNote describes the manifest podman.kube_play and podman.kube_down
// send to Podman as the request body, unchanged.
const kubeYAMLNote = "Text of the Kubernetes manifest, sent to Podman unchanged: one or more YAML documents separated by ---, of kinds such as Pod, Deployment, PersistentVolumeClaim and ConfigMap."

// overlay refines the generated declarations of the podman domain: discovery
// hints, narrative, and handlers for actions with behavior of their own.
var overlay = toolutil.Overlay{
	ActionStatus: {
		Usage:          "Whether the environment's engine is Podman, and what Arcane can do with it: detected, version, apiVersion, rootless, podCount, quadletsSupported (Podman 5.8+), quadletAppsSupported (6.1+), autoUpdateMode (rest on Podman 6.2+, else systemd when Arcane reaches the host's systemd bus, else unavailable) and systemdAvailable with systemdScope (system, or user for rootless Podman) and systemdReason (why the bus is out of reach, such as a Podman engine that is not on a local socket). Answers 200 on any reachable environment: on a Docker engine detected is false, autoUpdateMode unavailable and podCount 0, and every other podman, podman_pod, podman_quadlet and podman_secret action fails with 400 'Podman was not detected on this environment'. When the engine is Podman but its libpod API cannot be reached, detected is false too and reason says why (those actions then fail with 503). Arcane keeps a detection for 30 seconds. Check it first. Needs podman:read.",
		Aliases:        []string{"is this podman", "podman version"},
		RelatedActions: []string{ActionInfo, actionPodmanPodList, "podman_quadlet.list", ActionAutoUpdateRun},
		Example:        map[string]any{"environmentId": exampleEnvironmentID},
		NextSteps: []string{
			"When detected is false and reason is empty, the engine is not Podman and the podman actions fail with 400: list its containers with `container.list` instead. When reason is set, the engine is Podman but Arcane cannot reach its libpod API, and the podman actions answer 503 until it can: call `podman.status` again later.",
			"When autoUpdateMode is rest, preview an update with `podman.auto_update_run` and dryRun true. When it is systemd, that action only starts the host's podman-auto-update.service, with no options and no dry run.",
		},
	},
	ActionInfo: {
		Usage:          "Podman's own podman info for the environment, as Arcane reads it from the libpod API and keeps it: host (arch, os, distribution, kernel, cpus, memory and swap, cgroup manager and version, OCI runtime, conmon, network backend, remoteSocket, uptime, security such as rootless, SELinux, AppArmor and seccomp), store (graph driver and root, volume path, container counts by state, image count), registries.search, plugins and version. 400 'Podman was not detected on this environment' on a Docker engine (see podman.status), 503 when Podman's libpod API cannot be reached. Needs podman:read.",
		Aliases:        []string{"podman info"},
		RelatedActions: []string{ActionStatus, "system.docker_info"},
		Example:        map[string]any{"environmentId": exampleEnvironmentID},
		NoNextSteps:    "The answer is a read-only description of the Podman host and its storage: it holds no ID or state that another action takes.",
	},
	ActionAutoUpdateRun: {
		Usage: "Runs podman auto-update on the environment's host: each container with the label io.containers.autoupdate that runs in a systemd unit is restarted on a newer image (policy registry: a newer image in its registry, pulled first, policy local: a newer image already in local storage). How depends on autoUpdateMode in podman.status. " +
			"rest (Podman 6.2+): Arcane calls Podman's autoupdate endpoint and returns mode rest with errors and one report per container (containerId, containerName, imageName, policy, systemdUnit, and updated: true, false, pending, failed or rolled back). dryRun only reports, rollback, tlsVerify and filters are passed on, authfile is sent too but Podman's endpoint ignores it, and Arcane sends its container update notification for the containers updated. " +
			"systemd (older Podman, with the host's systemd bus reachable): Arcane starts podman-auto-update.service and waits for it to finish, then returns mode systemd, no reports, the unit's final state in unit, and in errors 'podman-auto-update.service failed: ' and the unit's subState when the run failed. That unit takes no options, so dryRun and every other option is refused with 400. The stock unit then runs podman image prune -f, which removes every dangling image of the host, and no notification is sent. " +
			"unavailable: 409. Arcane records the run in its event log. Needs confirm=true unless dryRun=true (a dry run only reports). Needs podman:autoupdate.",
		DestructiveWhen: []toolutil.DestructiveCondition{{Param: "dryRun", Values: []any{false}, Default: false}},
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "Every container of the host with an auto-update label is considered, not only those this conversation created (filters narrows that on Podman 6.2 or later), and each one with a newer image is restarted on it. Through the systemd unit (Podman before 6.2) the stock unit also prunes every dangling image of the host.",
		},
		Aliases:        []string{"podman auto-update"},
		RelatedActions: []string{ActionStatus, "podman_quadlet.list", "updater.run"},
		Params: map[string]toolutil.ParamNote{
			"dryRun":    {Description: "Only check for newer images: nothing is pulled or restarted, no notification is sent, and each container with a newer image is reported with updated pending. Defaults to false. Podman 6.2 or later only: before it, Arcane refuses it with 400.", Example: true},
			"rollback":  {Description: "When restarting a container's systemd unit with the new image fails, restart it once more with the previous image (reported as rolled back). Left out, Podman rolls back. Podman 6.2 or later only: before it, Arcane refuses any value with 400."},
			"tlsVerify": {Description: "Require HTTPS and verify certificates when contacting registries. Left out, each registry's setting in the host's registries.conf applies (verified unless marked insecure). Podman 6.2 or later only: before it, Arcane refuses any value with 400."},
			"authfile":  {Description: "Path of a registry auth file. Has no effect on Podman 6.2 or later: Arcane passes it as a query parameter that Podman's autoupdate endpoint does not read, so Podman uses its own auth file on the host or a container's io.containers.autoupdate.authfile label. Before Podman 6.2, Arcane refuses it with 400."},
			"filters":   {Description: "Podman container filters, each key (label, name, id, ancestor, pod, network, status and the others of a container list) to its values: only matching containers with an auto-update policy are considered. Values of one key match any, except label, where all must match. Left out, every container with a policy. Podman 6.2 or later only: before it, Arcane refuses it with 400.", Example: exampleFilters},
		},
		Example: map[string]any{"environmentId": exampleEnvironmentID, "dryRun": true, "filters": exampleFilters},
		NextSteps: []string{
			"After a dry run, the reports with updated pending are what a real run would update: call `podman.auto_update_run` again without dryRun (with confirm) to pull and restart them.",
			"For a report with updated failed, the cause is in errors. rolled back means the unit did not start with the new image and runs the previous one again, and errors has no entry for that. In both cases restarting the unit may replace the container, so the report's containerId can be gone: find the container now running under its containerName with `container.list`, then read its output with `container.logs`.",
		},
	},
	ActionKubePlay: {
		Usage: "Creates pods (and their containers, volumes and config maps) from Kubernetes YAML, as podman kube play: yaml is the manifest text, start (default true) starts them, networks attaches them, and replace=true first force-removes the pods and containers that already hold the manifest's names, running or not (without replace, a pod or container name already in use fails instead of being replaced). " +
			"A document of kind Secret (also an item of a List) becomes a Podman secret named after its metadata.name, and Podman first deletes the secret already found under that name (or whose ID starts with it), with or without replace (an immutable one is kept and the call fails). Every call needs confirm=true, whatever its arguments: this server does not inspect the manifest, so it cannot tell whether it declares a Secret. " +
			"Podman first decodes every document in full and reads its kind, so YAML that does not parse, or a kind it cannot read, fails the call before anything is played. It then plays the documents one by one, Secrets, PersistentVolumeClaims and the other kinds before Pods, Deployments, DaemonSets and Jobs, decoding each into its kind's fields as it plays it, and does not undo what it played when a later document fails: a call that fails may already have replaced secrets, created volumes, and removed or created pods. " +
			"A Pod keeps its metadata.name, a Deployment, DaemonSet or Job makes one pod named after it with -pod appended (a Deployment gets one replica whatever it asks), and each container is named after its pod and its own name joined by a dash. Returns pods (id, containers, initContainers, logs, containerErrors), volumes and serviceContainerId. Images are pulled when missing, so give fully qualified names (docker.io/library/...) unless the host's registries.conf resolves short ones. Arcane records a podman.kube.play event. Needs podman-kube:create.",
		// Always destructive, with no DestructiveWhen (D10): a Secret
		// document replaces a same-named Podman secret whatever replace says
		// (Podman v5.8.0 abi/play.go playKubeSecret, :1840-1890), and
		// replace=true force-removes pods and containers (:906-910,
		// :1024-1028). Before anything is played Podman decodes every
		// document in full with yaml.v3 and reads its kind, a List's items
		// too (splitMultiDocYAML, :1546-1597), and sorts the kinds
		// (sortKubeKinds, :1612-1630): an error there plays nothing. Then it
		// decodes each document into its kind's struct and plays it in turn
		// (:323-482), and the libpod endpoint Arcane calls undoes nothing on
		// an error (pkg/api/handlers/libpod/kube.go:213-217).
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "This server does not inspect the manifest, so every podman.kube_play asks. A Podman secret named like a Secret the manifest declares, or whose ID starts with that name, is deleted and replaced by the manifest's, with or without replace and whoever created it (an immutable one is kept and the call fails). With replace=true every pod and container that already holds a name of the manifest is force-removed first, running or not and whoever created it. Podman plays Secrets and volumes before the pods and keeps what it played when a later document fails, so a call that fails may still have replaced secrets and pods.",
		},
		Aliases:        []string{"podman kube play", "deploy kubernetes yaml"},
		RelatedActions: []string{ActionKubeDown, ActionKubeGenerate, actionPodmanPodList, "podman_pod.get"},
		Params: map[string]toolutil.ParamNote{
			"yaml":     {Description: kubeYAMLNote + " A document of kind Secret (also as an item of a List) replaces the Podman secret of the same name, with or without replace. Keep it: `podman.kube_down` takes the same text to stop and remove its pods and Secrets (with force, its volumes too).", Example: exampleKubeYAML},
			"start":    {Description: "Start the pods once they are created. Left out, Podman starts them. With false they stay created, to start later with `podman_pod.lifecycle`."},
			"replace":  {Description: "Force-remove the pods and containers that already hold the manifest's names, running or not, before creating them. Without it, a pod or container name already in use makes the call fail. Every call needs confirm, whatever replace is."},
			"networks": {Description: "Networks to attach every pod to, by name or ID from `network.list`. Left out, Podman puts every pod that does not use hostNetwork on its podman-default-kube-network, creating that network (with DNS) when it is missing.", Example: []any{exampleNetwork}},
		},
		Example: map[string]any{"environmentId": exampleEnvironmentID, "yaml": exampleKubeYAML},
		NextSteps: []string{
			"A non-empty containerErrors on a pod means a container did not start: inspect the pod with `podman_pod.get` (pods[].id) and read the container's output with `container.logs`.",
			"Keep the yaml: `podman.kube_down` with the same text stops and removes its pods and Secrets (with force, its volumes too).",
		},
	},
	ActionKubeDown: {
		Usage: "Stops and removes the pods a Kubernetes YAML names, with their containers, as podman kube down: pass the same yaml as podman.kube_play. Podman finds the pods by name (a Pod by its metadata.name, a Deployment, DaemonSet or Job by its name with -pod appended), whoever created them, and skips a name that matches nothing. It also removes the Podman secrets named like the documents of kind Secret the YAML declares, or whose ID starts with such a name, with or without force, and force=true also removes the volumes named like its PersistentVolumeClaims and like the claims, ConfigMaps and Secrets its Pod documents mount (Podman does not read the volumes of a Deployment, DaemonSet or Job template), or the single volume whose name starts with such a name when no volume has that name. Returns stopReport and rmReport with the pod IDs. Irreversible. Arcane records a podman.kube.down event. Needs podman-kube:delete.",
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "Every pod the manifest names is force-removed with its containers, whoever created it, and every Podman secret named like a Secret the manifest declares, or whose ID starts with such a name, is removed even without force.",
		},
		Aliases:        []string{"podman kube down"},
		RelatedActions: []string{ActionKubePlay, actionPodmanPodList, "podman_pod.delete"},
		Params: map[string]toolutil.ParamNote{
			"yaml":  {Description: kubeYAMLNote + " Pass the text given to `podman.kube_play`: Podman stops and removes the pods it names (a Pod by its metadata.name, a Deployment, DaemonSet or Job by its name with -pod appended) with their containers, and removes the Secrets it declares. A name that matches nothing is skipped without an error.", Example: exampleKubeYAML},
			"force": {Description: "Also remove the volumes the manifest names: its PersistentVolumeClaims and the persistentVolumeClaim, configMap and secret volumes of its Pods, each found by its exact name or, when no volume has it, as the single volume whose name starts with it. Defaults to false, which keeps them and their data."},
		},
		Example:   map[string]any{"environmentId": exampleEnvironmentID, "yaml": exampleKubeYAML},
		NextSteps: []string{"Without force the manifest's volumes remain: find them with `volume.list` and remove one with `volume.delete` once its data is no longer needed."},
	},
	ActionKubeGenerate: {
		Usage:          "Writes Kubernetes YAML for existing pods, containers or volumes (names: names or IDs of pods from podman_pod.list, containers outside any pod from container.list, or volumes from volume.list, a container that belongs to a pod being refused), as podman kube generate. type picks the kind (pod by default, or deployment, daemonset, job) and service=true adds a Service. Returns yaml. Nothing is changed, so it is safe to call to back up a pod or move it with podman.kube_play elsewhere. Needs podman-kube:read.",
		Aliases:        []string{"podman kube generate", "export pod yaml"},
		RelatedActions: []string{ActionKubePlay, actionPodmanPodList},
		Params: map[string]toolutil.ParamNote{
			"names":   {Description: "Names or IDs of pods (from `podman_pod.list`), containers outside any pod (from `container.list`) and volumes (from `volume.list`), mixed freely. A container that belongs to a pod is refused: name the pod instead. A volume becomes a PersistentVolumeClaim.", Example: []any{examplePodName, exampleVolumeName}},
			"type":    {Description: "Kind to write for each named pod, and for the one Pod that all named containers are merged into. Left out, the host's containers.conf kube_generate_type, which is pod unless changed. There is no service kind: Arcane dropped it in v3.4.0, and Podman refused it for a pod or a container before. Set service true to get a Service as well."},
			"service": {Description: "Also write a Kubernetes Service of type NodePort, from published ports: one for each named pod, and one for the Pod that all named containers are merged into. Defaults to false."},
		},
		Example:   map[string]any{"environmentId": exampleEnvironmentID, "names": []any{examplePodName, exampleVolumeName}},
		NextSteps: []string{"To recreate the workload on another Podman environment, pass the returned yaml to `podman.kube_play` with that environment's environmentId."},
	},
}

// Specs returns the podman domain's catalog actions.
func Specs() []toolutil.ActionSpec {
	return overlay.MustApply(generatedSpecs())
}
