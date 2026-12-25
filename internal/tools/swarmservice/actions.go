// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package swarmservice

import (
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/livestream"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// Example values the examples share. Service, config and secret IDs have
// the shape swarmkit issues (identity.NewID: 25 lower-case base 36
// characters, those of the secret saying what they are), the version a
// Docker object version index (swarm.Version.Index), the image a public
// image reference, and the service name the stack_service form Docker gives
// a stack's services.
const (
	exampleServiceID   = "k9p34y6n3wd25rq4f5zr37e3p"
	exampleConfigID    = "3e2z8iq9y7jzb6cn6z43dvyrk"
	exampleSecretID    = "examplesecretid0123456789"
	exampleServiceName = "shop_web"
	exampleImage       = "nginx:1.27-alpine"
	exampleVersion     = 1187
)

// exampleSpec is a small ServiceSpec in Docker's field names, as
// swarm_service.create takes it and swarm_service.update sends it back:
// two replicas of one image with one environment variable.
var exampleSpec = map[string]any{
	"Name":   exampleServiceName,
	"Labels": map[string]any{"com.docker.stack.namespace": "shop"},
	"TaskTemplate": map[string]any{
		"ContainerSpec": map[string]any{"Image": exampleImage, "Env": []any{"LOG_LEVEL=info"}},
		"ForceUpdate":   0,
	},
	"Mode": map[string]any{"Replicated": map[string]any{"Replicas": 2}},
}

// Notes shared by the parameters that name the service, by the registry
// options of create and update, and by the duration fields of a spec.
const (
	serviceIDNote     = "ID or name of the service, from `swarm_service.list` (its id or name field)."
	registryAuthNote  = "Credentials to pull a private image, in Docker's X-Registry-Auth format: a JSON object with username, password and serveraddress, encoded in base64url. Arcane passes only what is given here and does not add the credentials of its saved registries."
	queryRegistryNote = "Whether Arcane asks the Docker daemon to look the image up in its registry, pin it to its digest and fill TaskTemplate.Placement.Platforms from its manifest. Defaults to false: every node resolves the tag on its own. A registry that cannot be reached adds a warning to the answer instead of failing the call."
	inNanoseconds     = " in nanoseconds (1000000000 is one second)."
	// zeroInherits ends the note of a health check duration, which 0 leaves
	// to the image's own HEALTHCHECK.
	zeroInherits = " 0 inherits."
)

// Sentences several usage notes share. Every Docker call of Arcane's swarm
// service runs under docker.TimeoutSwarm, which reads the
// swarmOperationTimeout setting (Arcane v3.2.1:
// internal/docker/service.go:411, settings/model.go:250). Every route first
// checks that the environment is an active Swarm manager
// (swarm/service.go:527-558), answered by mapSwarmServiceError
// (swarm/handler.go:264-273) with 409 or 403.
const (
	timeoutNote = " Each Docker call is bounded by the swarmOperationTimeout setting (seconds, default 30, see `settings.environment_update`)."
	managerNote = " The environment must be a Swarm manager: Arcane answers 409 Swarm mode is not enabled elsewhere, and 403 Swarm manager access required on a worker."
	// tasksGoNote: a task Docker removes takes its container and that
	// container's anonymous volumes with it (checked live on Arcane
	// v3.2.1: scaling 2 to 1 removed slot 2's container and its volume).
	tasksGoNote = "the containers of the tasks Docker removes are deleted with their anonymous volumes"
	// replacedNote: a task Docker replaces (an update, a rollback, a
	// force-update) is shut down, not removed: its stopped container and
	// anonymous volumes stay as the slot's task history until more tasks
	// than the swarm's TaskHistoryRetentionLimit (5 by default) follow it
	// (checked live on Arcane v3.3.1: five force-updates of a busybox
	// service left five exited containers in slot 1).
	replacedNote = "the containers of the tasks Docker replaces stop and stay, with their anonymous volumes, as task history: only the containers past the swarm's TaskHistoryRetentionLimit (5 a slot by default, see swarm.spec_update) are deleted with their anonymous volumes"
)

// Path prefixes of the ServiceSpec fields swarm_service.update takes.
const (
	tt    = "spec.TaskTemplate."
	cs    = tt + "ContainerSpec."
	mnt   = cs + "Mounts[]."
	priv  = cs + "Privileges."
	hc    = cs + "Healthcheck."
	res   = tt + "Resources."
	gres  = res + "Reservations.GenericResources[]."
	place = tt + "Placement."
	ucfg  = "spec.UpdateConfig."
)

// updateParams describe swarm_service.update's body: the version, the
// options Arcane passes to Docker's ServiceUpdate, and every field of the
// Docker ServiceSpec (moby api v1.57.0, the version Arcane v3.2.1
// vendors: types/swarm, types/mount and the field docs of its
// swagger.yaml). UpdateConfig and RollbackConfig share one $defs schema,
// so the notes on its fields (under spec.UpdateConfig) describe both.
// Since Arcane v3.3.0 (#5228) the body's spec is a raw JSON value that
// decodeServiceSpec (swarm/children/services/service.go at v3.3.1) decodes
// into swarm.ServiceSpec with jsonx.DurationNano, reading a time.Duration
// as integer nanoseconds, and answers 400 failed to parse service spec to
// anything else. Its document therefore declares spec untyped; the input
// schema keeps the ServiceSpec component (internal/openapi/input_overrides.go),
// so a string such as 10s fails the input schema and this server refuses it
// before the call (invalid params, want integer). version became optional
// (omitempty) in the same change.
var updateParams = map[string]toolutil.ParamNote{
	"serviceId": {Description: serviceIDNote, Example: exampleServiceID},
	"version": {
		Description: "version.Index from `swarm_service.get`: the version the spec was read at. Send it: Docker then refuses the update when the service changed since then (an update, a scale or a redeploy), and Arcane answers 500 with update out of sequence. Left out or 0, Arcane reads the current version first, which skips that check.",
		Example:     exampleVersion,
	},
	"options":                     {Description: "Registry and rollback options Arcane passes on to Docker's service update. Leave it out for a plain spec change."},
	"options.encodedRegistryAuth": {Description: registryAuthNote},
	"options.queryRegistry":       {Description: queryRegistryNote},
	"options.registryAuthFrom":    {Description: "Where Docker looks for pull credentials when encodedRegistryAuth is empty: spec (Docker's default) or previous-spec.", Example: "previous-spec"},
	"options.rollback":            {Description: "previous makes Docker roll back to the previous spec and ignore the spec sent. Empty or none is a normal update. `swarm_service.redeploy` with action rollback does the same without a spec to send."},

	"spec":        {Description: "The whole Docker ServiceSpec that replaces the current one, in Docker's field names: start from spec in the answer of `swarm_service.get` and change only what you need. A field left out is dropped from the service, not kept. Durations are integer nanoseconds, as `swarm_service.get` returns them, and a duration written as a string such as 10s is refused."},
	"spec.Name":   {Description: "Name of the service, as spec.Name in `swarm_service.get`. Keep it: Docker cannot rename a service and Arcane answers 400 with renaming services is not supported (500 before Arcane v3.5.0). A stack's services are named stack_service.", Example: exampleServiceName},
	"spec.Labels": {Description: "Labels of the service itself (its containers' labels are TaskTemplate.ContainerSpec.Labels). The schema requires it: send {} for none. Arcane reads a service's stack from com.docker.stack.namespace here.", Example: map[string]any{"com.docker.stack.namespace": "shop"}},

	"spec.Mode":                                {Description: "Scheduling mode: set one of Replicated, Global, ReplicatedJob or GlobalJob. Keep the one `swarm_service.get` shows: Docker cannot change the mode of a service and Arcane answers 400 with service mode change is not allowed (500 before Arcane v3.5.0). The counts inside it can change."},
	"spec.Mode.Global":                         {Description: "Set to {} to run one task on every node that matches the placement constraints."},
	"spec.Mode.GlobalJob":                      {Description: "Set to {} for a job that runs one task to completion on every node that matches the placement constraints."},
	"spec.Mode.Replicated":                     {Description: "Holds Replicas, for a service that keeps a fixed number of tasks running. `swarm_service.scale` changes the count without sending the spec."},
	"spec.Mode.Replicated.Replicas":            {Description: "Number of tasks to keep running. 0 removes every task but keeps the service.", Example: 2},
	"spec.Mode.ReplicatedJob":                  {Description: "A job that runs tasks to completion: TotalCompletions in all, at most MaxConcurrent at a time."},
	"spec.Mode.ReplicatedJob.MaxConcurrent":    {Description: "Most tasks of the job running at the same time. Docker uses 1 when it is left out."},
	"spec.Mode.ReplicatedJob.TotalCompletions": {Description: "Number of tasks that must complete for the job to finish. Docker uses MaxConcurrent when it is left out. `swarm_service.scale` sets it."},

	"spec.UpdateConfig":   {Description: "How Docker rolls a change out to the tasks: batch size, delay, order and what to do when new tasks fail. When sent, Parallelism, MaxFailureRatio and Order are required."},
	"spec.RollbackConfig": {Description: "How Docker rolls the tasks back, after `swarm_service.redeploy` with action rollback or a failed update whose FailureAction is rollback. Same fields as UpdateConfig, and Parallelism, MaxFailureRatio and Order are required when it is sent."},
	ucfg + "Parallelism":  {Description: "How many tasks Docker updates (or rolls back) at once. 0 means all at once.", Example: 1},
	ucfg + "Delay":        {Description: "Wait between one batch of tasks and the next" + inNanoseconds, Example: 10000000000},
	ucfg + "FailureAction": {
		Description: "What Docker does when an updated task fails: pause, continue or rollback. RollbackConfig takes only pause or continue.",
		Example:     "rollback",
	},
	ucfg + "MaxFailureRatio": {Description: "Fraction of the tasks, 0 to 1, that may fail before FailureAction applies. 0 means the first failure triggers it."},
	ucfg + "Monitor":         {Description: "How long Docker watches each new task for failure after it starts, a failure within it counting toward MaxFailureRatio. 0 uses Docker's default. In nanoseconds."},
	ucfg + "Order":           {Description: "stop-first (stop the old task, then start the new one) or start-first (start the new task before the old one stops).", Example: "start-first"},

	"spec.EndpointSpec":                       {Description: "How the service is reached: its resolution mode and published ports. endpoint.Ports in `swarm_service.get` shows the ports in effect."},
	"spec.EndpointSpec.Mode":                  {Description: "Load balancing between the tasks: vip (Docker's default, one virtual IP) or dnsrr (DNS round robin, which accepts published ports only with PublishMode host)."},
	"spec.EndpointSpec.Ports":                 {Description: "Ports published outside the swarm. With Mode dnsrr, only ports whose PublishMode is host are accepted.", Example: []any{map[string]any{"Protocol": "tcp", "TargetPort": 80, "PublishedPort": 8080}}},
	"spec.EndpointSpec.Ports[].Name":          {Description: "Optional label for this port mapping."},
	"spec.EndpointSpec.Ports[].Protocol":      {Description: "Protocol of the port: tcp, udp or sctp.", Example: "tcp"},
	"spec.EndpointSpec.Ports[].TargetPort":    {Description: "Port the container listens on.", Example: 80},
	"spec.EndpointSpec.Ports[].PublishedPort": {Description: "Port opened on the swarm nodes, forwarded to TargetPort.", Example: 8080},
	"spec.EndpointSpec.Ports[].PublishMode":   {Description: "ingress (Docker's default: the port answers on every node through the routing mesh) or host (only on the nodes running a task, without the mesh)."},

	"spec.TaskTemplate":   {Description: "What each task runs: ContainerSpec (or PluginSpec or NetworkAttachmentSpec, only one of the three), resources, restart policy, placement, networks and log driver. ForceUpdate is required when it is sent."},
	tt + "ForceUpdate":    {Description: "Counter that makes Docker replace every task even when nothing else changed: send the current value plus 1 to restart the tasks on the same spec.", Example: 1},
	tt + "Runtime":        {Description: "Task runtime: container (also when empty), plugin (with PluginSpec) or attachment. Docker's client refuses a ContainerSpec with another runtime and a PluginSpec without plugin."},
	tt + "LogDriver":      {Description: "Log driver of the tasks. Left out, the swarm's default applies, then the engine's."},
	tt + "LogDriver.Name": {Description: "Name of the logging driver, such as json-file, local or syslog.", Example: "json-file"},
	tt + "LogDriver.Options": {
		Description: "Options of the log driver as strings, such as max-size and max-file for json-file.",
		Example:     map[string]any{"max-size": "10m", "max-file": "3"},
	},
	tt + "NetworkAttachmentSpec":             {Description: "Spec of the tasks Docker makes for non-swarm containers attached to swarm overlay networks (Runtime attachment). Read-only in Docker's API: a service spec leaves it out."},
	tt + "NetworkAttachmentSpec.ContainerID": {Description: "ID of the container the attachment task stands for, from `container.list`. Docker sets it itself."},
	tt + "Networks":                          {Description: "Networks the tasks join, one entry per network.", Example: []any{map[string]any{"Target": "shop_backend", "Aliases": []any{"web"}}}},
	tt + "Networks[].Target":                 {Description: "Name or ID of the network, from `network.list`. The answer of `swarm_service.get` describes each one under networkDetails."},
	tt + "Networks[].Aliases":                {Description: "Extra DNS names the service answers to on this network."},
	tt + "Networks[].DriverOpts":             {Description: "Options for the network driver on this attachment, as strings."},

	tt + "Placement":                                {Description: "Where tasks may run: node constraints, spread preferences, a per-node limit and platforms."},
	place + "Constraints":                           {Description: "Node filters that must all hold, each attribute==value or attribute!=value, on node.id, node.hostname, node.role, node.platform.os, node.platform.arch, node.labels.KEY or engine.labels.KEY.", Example: []any{"node.role==worker", "node.labels.zone==eu-1"}},
	place + "MaxReplicas":                           {Description: "Most tasks of this service on one node. 0 means no limit."},
	place + "Platforms":                             {Description: "Platforms the image runs on, which filter the nodes. Empty turns that filter off. options.queryRegistry fills it from the image manifest."},
	place + "Platforms[].Architecture":              {Description: "CPU architecture as nodes report it, such as x86_64 or aarch64.", Example: "x86_64"},
	place + "Platforms[].OS":                        {Description: "Operating system, such as linux or windows.", Example: "linux"},
	place + "Preferences":                           {Description: "Spread preferences, highest precedence first.", Example: []any{map[string]any{"Spread": map[string]any{"SpreadDescriptor": "node.labels.datacenter"}}}},
	place + "Preferences[].Spread":                  {Description: "Spreads the tasks evenly over the values of one node label."},
	place + "Preferences[].Spread.SpreadDescriptor": {Description: "Label to spread over, such as node.labels.datacenter or engine.labels.az.", Example: "node.labels.datacenter"},

	tt + "PluginSpec":                          {Description: "Plugin to install as the task, with Runtime plugin, instead of a ContainerSpec. Docker's API marks it experimental. Its fields are in lower case."},
	tt + "PluginSpec.name":                     {Description: "Name or alias the plugin is installed under."},
	tt + "PluginSpec.remote":                   {Description: "Image reference of the plugin to install."},
	tt + "PluginSpec.disabled":                 {Description: "Leave the plugin disabled once it is installed."},
	tt + "PluginSpec.env":                      {Description: "Environment of the plugin, each entry KEY=value."},
	tt + "PluginSpec.privileges":               {Description: "Permissions the plugin asks for, which the service grants."},
	tt + "PluginSpec.privileges[].name":        {Description: "Name of the permission, such as network.", Example: "network"},
	tt + "PluginSpec.privileges[].description": {Description: "Human-readable description of the permission."},
	tt + "PluginSpec.privileges[].value":       {Description: "Values granted for the permission, such as host for network.", Example: []any{"host"}},

	tt + "Resources":                      {Description: "CPU, memory and PID limits and reservations of each task's container."},
	res + "Limits":                        {Description: "Hard limits on each task's container."},
	res + "Limits.MemoryBytes":            {Description: "Memory limit of the container in bytes.", Example: 536870912},
	res + "Limits.NanoCPUs":               {Description: "CPU limit in billionths of a CPU: 1000000000 is one CPU, 500000000 half of one.", Example: 500000000},
	res + "Limits.Pids":                   {Description: "Most processes the container may run. 0 means no limit."},
	res + "MemorySwappiness":              {Description: "Memory swappiness, 0 to 100. Left out, the OS default applies (usually 60). -1 unsets a value set before."},
	res + "SwapBytes":                     {Description: "Swap in bytes, only together with a memory limit. Left out, Docker grants twice the memory limit. -1 allows unlimited swap."},
	res + "Reservations":                  {Description: "Resources the scheduler sets aside for each task: only a node with them free gets the task."},
	res + "Reservations.MemoryBytes":      {Description: "Memory reserved for each task, in bytes.", Example: 268435456},
	res + "Reservations.NanoCPUs":         {Description: "CPU reserved for each task in billionths of a CPU: 1000000000 is one CPU.", Example: 250000000},
	res + "Reservations.GenericResources": {Description: "User-defined node resources each task needs: counted (DiscreteResourceSpec) or named (NamedResourceSpec)."},
	gres + "DiscreteResourceSpec":         {Description: "A counted resource: its Kind and how many units the task needs."},
	gres + "DiscreteResourceSpec.Kind":    {Description: "Kind of the resource as the nodes advertise it, such as SSD.", Example: "SSD"},
	gres + "DiscreteResourceSpec.Value":   {Description: "Number of units of the resource the task needs.", Example: 1},
	gres + "NamedResourceSpec":            {Description: "A named resource: its Kind and the identifier of one unit."},
	gres + "NamedResourceSpec.Kind":       {Description: "Kind of the resource as the nodes advertise it, such as GPU.", Example: "GPU"},
	gres + "NamedResourceSpec.Value":      {Description: "Identifier of the unit of the resource, such as a GPU UUID."},

	tt + "RestartPolicy":             {Description: "When Docker restarts a task whose container exits."},
	tt + "RestartPolicy.Condition":   {Description: "none, on-failure or any (restart whatever the exit code).", Example: "on-failure"},
	tt + "RestartPolicy.Delay":       {Description: "Wait between restart attempts" + inNanoseconds, Example: 5000000000},
	tt + "RestartPolicy.MaxAttempts": {Description: "Most restart attempts before Docker gives up. 0 means no limit.", Example: 3},
	tt + "RestartPolicy.Window":      {Description: "Time window over which restart attempts are counted. 0 means unbounded. In nanoseconds."},

	tt + "ContainerSpec":         {Description: "The container each task runs: image, command, environment, mounts, secrets, configs and security options. Only one of ContainerSpec, PluginSpec and NetworkAttachmentSpec."},
	cs + "Image":                 {Description: "Image reference the tasks run. Docker's client adds :latest when there is no tag, and options.queryRegistry pins it to a digest.", Example: exampleImage},
	cs + "Labels":                {Description: "Labels set on each task's container (the service's own labels are spec.Labels)."},
	cs + "Command":               {Description: "Replaces the image's ENTRYPOINT, one array item per word. Args follow it.", Example: []any{"sh", "-c"}},
	cs + "Args":                  {Description: "Arguments that replace the image's CMD, passed after Command or the image's ENTRYPOINT.", Example: []any{"--port", "8080"}},
	cs + "Hostname":              {Description: "Hostname of the containers, a valid RFC 1123 hostname."},
	cs + "Env":                   {Description: "Environment variables, each entry KEY=value.", Example: []any{"LOG_LEVEL=info"}},
	cs + "Dir":                   {Description: "Working directory of the command inside the container."},
	cs + "User":                  {Description: "User the command runs as: a name or UID, optionally with :group."},
	cs + "Groups":                {Description: "Extra groups the container process runs with."},
	cs + "Init":                  {Description: "Run an init process that forwards signals and reaps processes. Left out, the daemon's setting applies."},
	cs + "StopSignal":            {Description: "Signal that stops the container, such as SIGTERM or SIGQUIT.", Example: "SIGQUIT"},
	cs + "StopGracePeriod":       {Description: "Time Docker waits after the stop signal before it kills the container" + inNanoseconds, Example: 10000000000},
	cs + "TTY":                   {Description: "Allocate a pseudo-TTY for the container."},
	cs + "OpenStdin":             {Description: "Keep the container's standard input open."},
	cs + "ReadOnly":              {Description: "Mount the container's root filesystem read-only."},
	cs + "Hosts":                 {Description: "Extra lines for /etc/hosts, each an IP address, a host name and aliases, separated by spaces.", Example: []any{"192.0.2.5 db.example.com db"}},
	cs + "Isolation":             {Description: "Windows only: default, process or hyperv."},
	cs + "Sysctls":               {Description: "Namespaced kernel parameters to set in the container.", Example: map[string]any{"net.core.somaxconn": "1024"}},
	cs + "CapabilityAdd":         {Description: "Kernel capabilities to add to the default set, such as CAP_NET_ADMIN."},
	cs + "CapabilityDrop":        {Description: "Kernel capabilities to drop from the default set, such as CAP_NET_RAW."},
	cs + "OomScoreAdj":           {Description: "OOM killer score adjustment of the container: the higher, the sooner it is killed when memory runs out."},
	cs + "Ulimits":               {Description: "Resource limits (ulimits) of the container.", Example: []any{map[string]any{"Name": "nofile", "Soft": 1024, "Hard": 2048}}},
	cs + "Ulimits[].Name":        {Description: "Name of the limit without the RLIMIT_ prefix, such as nofile or nproc.", Example: "nofile"},
	cs + "Ulimits[].Soft":        {Description: "Soft limit, which the process may raise up to Hard."},
	cs + "Ulimits[].Hard":        {Description: "Hard limit, the ceiling of the soft limit."},
	cs + "DNSConfig":             {Description: "Entries of the containers' resolv.conf."},
	cs + "DNSConfig.Nameservers": {Description: "IP addresses of the DNS servers.", Example: []any{"192.0.2.53"}},
	cs + "DNSConfig.Options":     {Description: "Resolver options, such as ndots:3 or debug."},
	cs + "DNSConfig.Search":      {Description: "Search domains for short host names.", Example: []any{"svc.example.com"}},

	cs + "Healthcheck":   {Description: "Health check of the containers. Each duration is 0 (inherit from the image) or at least 1000000 (1 ms), in nanoseconds."},
	hc + "Test":          {Description: "Check to run: [] inherits the image's, [NONE] disables it, [CMD, arg...] runs a program and [CMD-SHELL, command] a shell command. Exit code 0 is healthy.", Example: []any{"CMD-SHELL", "wget -q --spider http://localhost/ || exit 1"}},
	hc + "Interval":      {Description: "Wait between checks" + inNanoseconds + zeroInherits, Example: 30000000000},
	hc + "Timeout":       {Description: "Time after which a check counts as hung and failed" + inNanoseconds + zeroInherits, Example: 5000000000},
	hc + "Retries":       {Description: "Consecutive failures that make the container unhealthy. 0 inherits.", Example: 3},
	hc + "StartPeriod":   {Description: "Time the container gets to start before failures count" + inNanoseconds + zeroInherits},
	hc + "StartInterval": {Description: "Wait between checks during StartPeriod" + inNanoseconds + zeroInherits},

	cs + "Mounts":                              {Description: "Mounts of each task's container.", Example: []any{map[string]any{"Type": "volume", "Source": "shop_data", "Target": "/var/lib/shop"}}},
	mnt + "Type":                               {Description: "bind (a host path), volume (a Docker volume), tmpfs, image (another image's files), npipe (a Windows named pipe) or cluster (a Swarm cluster volume).", Example: "volume"},
	mnt + "Source":                             {Description: "Volume name for volume, host path for bind (it must exist on the node unless BindOptions.CreateMountpoint is set), image reference for image. Empty for tmpfs.", Example: "shop_data"},
	mnt + "Target":                             {Description: "Path inside the container where the mount appears.", Example: "/var/lib/shop"},
	mnt + "ReadOnly":                           {Description: "Mount it read-only inside the container."},
	mnt + "Consistency":                        {Description: "Consistency requirement: default, consistent, cached or delegated."},
	mnt + "BindOptions":                        {Description: "Options of a bind mount (Type bind)."},
	mnt + "BindOptions.Propagation":            {Description: "Mount propagation: private, rprivate, shared, rshared, slave or rslave."},
	mnt + "BindOptions.NonRecursive":           {Description: "Do not bind the mounts below Source along with it."},
	mnt + "BindOptions.CreateMountpoint":       {Description: "Create Source on the host when it is missing instead of failing."},
	mnt + "BindOptions.ReadOnlyNonRecursive":   {Description: "With ReadOnly, make only the top mount read-only and leave submounts writable."},
	mnt + "BindOptions.ReadOnlyForceRecursive": {Description: "With ReadOnly, fail when the mount cannot be made read-only recursively."},
	mnt + "ClusterOptions":                     {Description: "Options of a cluster volume mount. Docker defines none: send {} or leave it out."},
	mnt + "ImageOptions":                       {Description: "Options of an image mount (Type image)."},
	mnt + "ImageOptions.Subpath":               {Description: "Path inside the image to mount instead of its root, relative and without .. segments."},
	mnt + "TmpfsOptions":                       {Description: "Options of a tmpfs mount (Type tmpfs)."},
	mnt + "TmpfsOptions.Mode":                  {Description: "Permission bits of the tmpfs as a decimal integer: 493 for 0755, 448 for 0700.", Example: 493},
	mnt + "TmpfsOptions.Options":               {Description: "Mount options, each an array: one item for a flag, two for a key and its value.", Example: []any{[]any{"noexec"}}},
	mnt + "TmpfsOptions.SizeBytes":             {Description: "Size of the tmpfs in bytes.", Example: 67108864},
	mnt + "VolumeOptions":                      {Description: "Options of a volume mount (Type volume), applied when Docker creates the volume on a node."},
	mnt + "VolumeOptions.NoCopy":               {Description: "Do not copy the image's files at Target into a new, empty volume."},
	mnt + "VolumeOptions.Labels":               {Description: "Labels set on the volume when Docker creates it."},
	mnt + "VolumeOptions.Subpath":              {Description: "Path inside the volume to mount instead of its root, relative and without .. segments."},
	mnt + "VolumeOptions.DriverConfig":         {Description: "Volume driver and its options, for a volume Docker creates on the node."},
	mnt + "VolumeOptions.DriverConfig.Name":    {Description: "Name of the volume driver, such as local.", Example: "local"},
	mnt + "VolumeOptions.DriverConfig.Options": {Description: "Options of the volume driver as strings, such as type, device and o for local."},

	cs + "Secrets":              {Description: "Swarm secrets exposed to the container as files. Arcane turns an empty File.UID or File.GID into 0.", Example: []any{map[string]any{"SecretID": exampleSecretID, "SecretName": "shop_db_password", "File": map[string]any{"Name": "db_password", "UID": "0", "GID": "0", "Mode": 256}}}},
	cs + "Secrets[].SecretID":   {Description: "ID of the secret, from `swarm_secret.list`. Docker finds the secret by this ID.", Example: exampleSecretID},
	cs + "Secrets[].SecretName": {Description: "Name of the secret, from `swarm_secret.list`, for display: Docker finds the secret by SecretID."},
	cs + "Secrets[].File":       {Description: "The file the secret appears as in the container. Required for each secret."},
	cs + "Secrets[].File.Name":  {Description: "File name of the secret in the container: a plain name such as db_password is read at /run/secrets/db_password.", Example: "db_password"},
	cs + "Secrets[].File.UID":   {Description: "Numeric user ID that owns the file in the container, as a string. Arcane turns an empty value into 0 (root).", Example: "101", ExternalID: "a numeric user ID of the container image, chosen by the caller"},
	cs + "Secrets[].File.GID":   {Description: "Numeric group ID that owns the file in the container, as a string. Arcane turns an empty value into 0 (root).", Example: "101", ExternalID: "a numeric group ID of the container image, chosen by the caller"},
	cs + "Secrets[].File.Mode":  {Description: "Permission bits of the file as a decimal integer: 256 for 0400, 292 for 0444.", Example: 256},
	cs + "Configs":              {Description: "Swarm configs exposed to the container. Arcane turns an empty File.UID or File.GID into 0.", Example: []any{map[string]any{"ConfigID": exampleConfigID, "ConfigName": "shop_nginx_conf", "File": map[string]any{"Name": "/etc/nginx/conf.d/default.conf", "UID": "0", "GID": "0", "Mode": 292}}}},
	cs + "Configs[].ConfigID":   {Description: "ID of the config, from `swarm_config.list`. Docker finds the config by this ID.", Example: exampleConfigID},
	cs + "Configs[].ConfigName": {Description: "Name of the config, from `swarm_config.list`, for display: Docker finds the config by ConfigID."},
	cs + "Configs[].File":       {Description: "Mount the config as a file in the container. Only one of File and Runtime."},
	cs + "Configs[].File.Name":  {Description: "Path of the file in the container.", Example: "/etc/nginx/conf.d/default.conf"},
	cs + "Configs[].File.UID":   {Description: "Numeric user ID that owns the file in the container, as a string. Arcane turns an empty value into 0 (root).", Example: "101", ExternalID: "a numeric user ID of the container image, chosen by the caller"},
	cs + "Configs[].File.GID":   {Description: "Numeric group ID that owns the file in the container, as a string. Arcane turns an empty value into 0 (root).", Example: "101", ExternalID: "a numeric group ID of the container image, chosen by the caller"},
	cs + "Configs[].File.Mode":  {Description: "Permission bits of the file as a decimal integer: 292 for 0444, 256 for 0400.", Example: 292},
	cs + "Configs[].Runtime":    {Description: "Set to {} for a config the task uses without a file, such as the credential spec that Privileges.CredentialSpec.Config names. Only one of File and Runtime."},

	cs + "Privileges":                {Description: "Security options of the container. When it is sent the schema requires CredentialSpec, SELinuxContext and NoNewPrivileges, and refuses null for the first two."},
	priv + "NoNewPrivileges":         {Description: "Set the no_new_privs bit, so processes cannot gain privileges (through setuid binaries, for example)."},
	priv + "AppArmor":                {Description: "AppArmor options of the container."},
	priv + "AppArmor.Mode":           {Description: "default (the daemon's profile) or disabled."},
	priv + "Seccomp":                 {Description: "Seccomp options of the container."},
	priv + "Seccomp.Mode":            {Description: "default (Docker's profile), unconfined (no filtering) or custom (the Profile given)."},
	priv + "Seccomp.Profile":         {Description: "A custom seccomp profile, its JSON encoded in base64, with Mode custom."},
	priv + "CredentialSpec":          {Description: "Windows only: credential spec of a group managed service account. Set one of Config, File or Registry and leave the others empty."},
	priv + "CredentialSpec.Config":   {Description: "ID of a swarm config holding the credential spec, from `swarm_config.list`. The config must also be in ContainerSpec.Configs with Runtime set."},
	priv + "CredentialSpec.File":     {Description: "File name under CredentialSpecs in Docker's data directory on Windows, such as spec.json."},
	priv + "CredentialSpec.Registry": {Description: "Name of a value under HKLM\\SOFTWARE\\Microsoft\\Windows NT\\CurrentVersion\\Virtualization\\Containers\\CredentialSpecs in the Windows registry."},
	priv + "SELinuxContext":          {Description: "SELinux labels of the container. Send all five fields."},
	priv + "SELinuxContext.Disable":  {Description: "Turn SELinux labeling off for the container."},
	priv + "SELinuxContext.User":     {Description: "SELinux user label, such as system_u."},
	priv + "SELinuxContext.Role":     {Description: "SELinux role label, such as system_r."},
	priv + "SELinuxContext.Type":     {Description: "SELinux type label, such as container_t."},
	priv + "SELinuxContext.Level":    {Description: "SELinux level label, such as s0:c100,c200."},
}

// overlay refines the generated declarations of the swarm_service domain:
// discovery hints, narrative, and handlers for actions with behavior of
// their own.
var overlay = toolutil.Overlay{
	ActionCreate: {
		Usage: "Creates a Swarm service, as docker service create. spec is a Docker ServiceSpec with Docker's field names, decoded case-sensitively, so a field spelled otherwise is ignored (a lower-case image leaves no image and Docker answers 400 image reference must be provided). " +
			"Duration fields (StopGracePeriod, healthcheck intervals, RestartPolicy and UpdateConfig delays) are integer nanoseconds: a string such as 10s fails with 400 failed to parse service spec (500 before Arcane v3.3.0). " +
			"A name already taken gives 409. The tasks start in the background, Docker pulling the image on each node that needs it. Returns the new service's id and Docker's warnings, if any. Needs swarm-services:create." + managerNote + timeoutNote,
		Aliases:        []string{"docker service create"},
		RelatedActions: []string{ActionUpdate, ActionTasks, ActionList, "swarm_stack.deploy"},
		Params: map[string]toolutil.ParamNote{
			"spec": {
				Description: "The Docker ServiceSpec as a JSON object, in Docker's field names, which Arcane decodes case-sensitively: a field spelled otherwise is ignored. Durations are integer nanoseconds. Arcane turns an empty UID or GID of a secret or config file into 0. Left out, Labels comes back as {} and Mode as one replica.",
				Example:     exampleSpec,
			},
			"options.encodedRegistryAuth": {Description: registryAuthNote},
			"options.queryRegistry":       {Description: queryRegistryNote},
		},
		Example:   map[string]any{"spec": exampleSpec},
		NextSteps: []string{"The answer's id is the new service's serviceId: follow its tasks starting with `swarm_service.tasks`, and read the output of a task that fails with `swarm_service.logs`."},
	},
	ActionUpdate: {
		Usage: "Replaces the whole spec of a service, as docker service update does on the spec it read: pass spec from swarm_service.get with your changes and its version.Index as version (left out or 0, Arcane reads the current version and skips Docker's check). " +
			"A field left out of spec is dropped, not kept. Durations are integer nanoseconds as swarm_service.get returns them (every duration field round-trips, and a string such as 10s is refused as invalid params before the call, the input schema wanting an integer). " +
			"A stale version fails with 500 update out of sequence, a changed spec.Name with 400 renaming services is not supported and another kind of spec.Mode with 400 service mode change is not allowed (both 500 before Arcane v3.5.0). The replaced spec becomes the one swarm_service.redeploy with action rollback returns to. " +
			"When the task template changes Docker replaces the tasks in the background, following UpdateConfig, and " + replacedNote + ". options.rollback previous rolls back instead and ignores spec. Returns only Docker's warnings. Needs swarm-services:update." + managerNote + timeoutNote,
		Aliases:        []string{"docker service update"},
		RelatedActions: []string{ActionGet, ActionRedeploy, ActionScale, ActionTasks},
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "The whole spec is replaced: whatever spec leaves out is dropped from the service, when the task template changes Docker replaces every task (the old containers stop and stay as task history, those past the swarm's TaskHistoryRetentionLimit deleted with their anonymous volumes), and a lower replica count removes the surplus tasks, deleting their containers with their anonymous volumes.",
		},
		Params:  updateParams,
		Example: map[string]any{"serviceId": exampleServiceID, "version": exampleVersion, "spec": exampleSpec},
		NextSteps: []string{
			"The new spec rolls out in the background: poll `swarm_service.get` until updateStatus.State is completed, paused (a new task failed and FailureAction is pause) or rollback_completed (a failure made Docker roll back). A change to the service's own fields only, such as spec.Labels, replaces no task and leaves no updateStatus.",
			"If the new tasks misbehave, `swarm_service.redeploy` with action rollback returns the service to the spec it had before this update.",
		},
	},
	// Arcane v3.3.0 (#5314) turned the rollback-only route into
	// ?action=rollback|force-update (ServiceAction,
	// swarm/children/services/handler.go at v3.3.1): RollbackService sends
	// the current spec with Rollback previous, ForceUpdateService bumps
	// TaskTemplate.ForceUpdate, strips the digest from a tagged image
	// (tagOnlyImage) and updates with QueryRegistry and the credentials of
	// Arcane's saved registries (RegistryService.GetRegistryAuthForImage).
	// Both replace tasks, so the action is destructive for either value.
	ActionRedeploy: {
		Title:       "Roll back or force update a Swarm service",
		Description: "Roll back a Swarm service to its previous spec, or force Docker to replace every task on the newest image of its tag",
		Usage: "Redeploys a service (serviceId, ID or name, from swarm_service.list) one of two ways, chosen by action. " +
			"rollback reverts it to its previous spec (Docker's PreviousSpec), as docker service rollback: the spec before the latest change, and swarm_service.scale and a force-update count as changes, so a rollback right after a scale undoes the scale. Docker swaps the two specs, so a second rollback returns to the spec the first one left. A service never changed since its creation has no previous spec: Arcane answers 400 does not have a previous spec. " +
			"force-update (Arcane v3.3.0) replaces every task even when nothing changed, as docker service update --force, and first drops the pinned digest of a tagged image so Docker resolves the tag again, with the credentials of Arcane's saved registries: the tasks come back on the newest image of the tag (an image given by digest only stays pinned). " +
			"Both run in the background following UpdateConfig (or RollbackConfig), and " + replacedNote + ": poll swarm_service.get until updateStatus.State is completed (rollback_completed for a rollback), or paused (rollback_paused) when a new task failed. " +
			"Returns only Docker's warnings. An Arcane older than v3.3.0 takes only rollback and answers 422 to force-update. Needs swarm-services:update." + managerNote + timeoutNote,
		Aliases:        []string{"docker service rollback", "docker service update --force"},
		RelatedActions: []string{ActionGet, ActionUpdate, ActionTasks, "swarm_stack.force_update"},
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "Docker replaces the tasks: rollback puts back the spec before the last update, scale or force-update (a lower replica count removes the surplus tasks, deleting their containers with their anonymous volumes), and force-update replaces every task on the newest image its tag resolves to now. The old containers stop and stay as task history, those past the swarm's TaskHistoryRetentionLimit deleted with their anonymous volumes.",
		},
		Params: map[string]toolutil.ParamNote{
			"serviceId": {Description: serviceIDNote, Example: exampleServiceID},
			"action": {
				Description: "rollback returns the service to its previous spec. force-update replaces every task on the newest digest of its image's tag (Arcane v3.3.0 and later).",
				Example:     "force-update",
			},
		},
		Example: map[string]any{"serviceId": exampleServiceID, "action": "rollback"},
		NextSteps: []string{
			"The tasks are replaced in the background: poll `swarm_service.get` until updateStatus.State is completed or rollback_completed, or paused or rollback_paused when a new task failed.",
			"To see where the new tasks run and why one fails, list them with `swarm_service.tasks`.",
		},
	},
	ActionList: {
		Usage: "The starting point for every serviceId: returns a page of service summaries (id, name, image, mode, replicas, runningReplicas, ports, stackName, nodes, networks, mounts, labels, createdAt, updatedAt). " +
			"mode is replicated, global, replicated-job or global-job. replicas is the desired count (for a global service the tasks Docker wants, for a replicated job its TotalCompletions), nodes the hostnames of the nodes running one of its tasks now, and stackName (absent outside a stack) comes from the com.docker.stack.namespace label. " +
			"search matches name, image, ID, stack name, mode, network names or node hostnames. Sort by name, image, mode, replicas, created, updated or (since Arcane v3.5.0) stackName. Paginate with start and limit (default 20). " +
			"Needs swarm-services:list." + managerNote + " Use swarm_stack.services for one stack's services." + timeoutNote,
		Aliases:        []string{"docker service ls"},
		RelatedActions: []string{ActionGet, ActionTasks, ActionCreate, "swarm_stack.services", "swarm.status"},
		Params: map[string]toolutil.ParamNote{
			"search": {Description: "Case-insensitive text matched within each service's name, image, ID, stack name, mode, network names or node hostnames.", Example: "shop_"},
			"sort":   {Description: "Field to sort by: name, image, mode, replicas, created, updated or, since Arcane v3.5.0, stackName (services outside a stack first). Any other value sorts by name.", Example: "replicas"},
			"limit":  {Description: "Services per page, 20 when left out. 0 or -1 returns every service.", Example: 50},
		},
		Example:   map[string]any{"search": "shop_", "limit": 50},
		NextSteps: []string{"Pass an item's id as serviceId to `swarm_service.get` for its full spec and version, or to `swarm_service.tasks` to see where its replicas run and why they fail."},
	},
	ActionGet: {
		Usage: "serviceId (ID or name) from swarm_service.list. Returns the full Docker spec and version.Index (both needed by swarm_service.update), endpoint (published ports and virtual IPs), " +
			"updateStatus (state of the last update or rollback, absent if none, and absent again after a change that replaced no task), nodes, the hostnames of nodes running its tasks (filled only when serviceId is the ID, left out when called by name), and networkDetails and mounts enriched with network and volume details. " +
			"An unknown service gives 404. Needs swarm-services:read." + managerNote + timeoutNote,
		Aliases:        []string{"docker service inspect"},
		RelatedActions: []string{ActionList, ActionUpdate, ActionTasks, ActionLogs},
		Params: map[string]toolutil.ParamNote{
			"serviceId": {Description: "ID or name of the service, from `swarm_service.list`. With a name, nodes is left out: pass the id to list the nodes running its tasks.", Example: exampleServiceID},
		},
		Example:   map[string]any{"serviceId": exampleServiceID},
		NextSteps: []string{"To change the service, edit spec and send it with version.Index to `swarm_service.update`."},
	},
	ActionTasks: {
		Usage: "serviceId (ID or name) from swarm_service.list. Returns a page of the service's tasks, including shut down and failed ones from the task history: id, name, slot, nodeId/nodeName, desiredState, currentState, error, image, containerId, serviceId, serviceName, createdAt and updatedAt. " +
			"Since Arcane v3.4.2 error holds only Docker's error, empty for a task that has not failed, and name is <service>.<slot> (or <service>.<nodeId> for a global service), shared by the past tasks of that slot. " +
			"Use it to see where replicas run and why they fail. search matches task name, service name, node hostname, ID or current state. Sort by service, node, state, created or updated, and since Arcane v3.5.0 by name or desiredState. limit defaults to 20. An unknown service gives 404. Needs swarm-services:read." + managerNote + timeoutNote,
		Aliases:        []string{"docker service ps"},
		RelatedActions: []string{ActionList, ActionLogs, "swarm_node.get", "swarm_task.list", "swarm_node.tasks"},
		Params: map[string]toolutil.ParamNote{
			"serviceId": {Description: serviceIDNote, Example: exampleServiceID},
			"search":    {Description: "Case-insensitive text matched within each task's name, service name, node hostname, ID or current state.", Example: "failed"},
			"sort":      {Description: "Field to sort by: service, node, state (the current state), created or updated. Since Arcane v3.5.0 also name, desiredState, and nodeName and currentState, which sort as node and state do. Any other value sorts by service name.", Example: "state"},
			"limit":     {Description: "Tasks per page, 20 when left out. 0 or -1 returns every task.", Example: 100},
		},
		Example:   map[string]any{"serviceId": exampleServiceID, "limit": 100},
		NextSteps: []string{"For a task that failed, read the service's output, all of its tasks together, with `swarm_service.logs`, or check its node (nodeId) with `swarm_node.get`."},
	},
	ActionScale: {
		Usage: "serviceId (ID or name) from swarm_service.list. replicas is the new desired count (0 removes every task but keeps the service). Only replicated services (and replicated jobs, where it sets TotalCompletions) can be scaled: a global service is refused with 400. " +
			"Arcane writes the current spec back with the new count, even an unchanged one, so the spec before the scale becomes the one swarm_service.redeploy with action rollback returns to. " +
			"When the count goes down Docker removes the surplus tasks and " + tasksGoNote + ". The arguments cannot tell a scale down from a scale up, so every call needs confirm=true: read the current count (replicas in swarm_service.list) and make sure the user wants it lowered before you confirm a lower one. " +
			"Tasks start or stop in the background: check runningReplicas in swarm_service.list or swarm_service.tasks. Returns only Docker's warnings. Needs swarm-services:update." + managerNote + timeoutNote,
		Aliases:        []string{"docker service scale"},
		RelatedActions: []string{ActionList, ActionTasks, ActionGet, ActionRedeploy},
		// Arcane v3.2.1 services/service.go:411-444 rewrites the spec with
		// the new count. Checked live: scaling 2 to 1 removed slot 2's task,
		// its container and the container's anonymous volume. Destructive
		// (api/actions.yaml) on every call: whether a count is lower than
		// the current one is known only by reading the service, which the
		// confirmation check does not do.
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "A count below the current one makes Docker remove the surplus tasks and delete their containers with their anonymous volumes (0 removes every task, the service stays). Raising the count, or keeping it, removes nothing.",
		},
		Params: map[string]toolutil.ParamNote{
			"serviceId": {Description: serviceIDNote, Example: exampleServiceID},
			"replicas":  {Description: "New desired number of tasks of a replicated service, or TotalCompletions of a replicated job. 0 removes every task, with its container and anonymous volumes, but keeps the service.", Example: 3},
		},
		Example:   map[string]any{"serviceId": exampleServiceID, "replicas": 3},
		NextSteps: []string{"Tasks start or stop in the background: watch runningReplicas in `swarm_service.list` or the task states in `swarm_service.tasks`."},
	},
	ActionDelete: {
		Usage: "serviceId (ID or name) from swarm_service.list. Removes the service: Docker stops all its tasks and " + tasksGoNote + ". Named volumes, networks, configs and secrets stay. This cannot be undone. An unknown service gives 404. " +
			"Docker refuses to delete configs and secrets while a service references them, so delete the service first. To remove a whole stack use swarm_stack.delete instead. Needs swarm-services:delete." + managerNote + timeoutNote,
		Aliases:        []string{"docker service rm"},
		RelatedActions: []string{ActionList, "swarm_stack.delete", "swarm_config.delete", "swarm_secret.delete"},
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "The service is removed with every task: Docker deletes their containers with their anonymous volumes. Named volumes, networks, configs and secrets stay.",
		},
		Params: map[string]toolutil.ParamNote{
			"serviceId": {Description: serviceIDNote, Example: exampleServiceID},
		},
		Example:     map[string]any{"serviceId": exampleServiceID},
		NoNextSteps: "The answer is only a confirmation message: the service and its tasks are gone and nothing carries over.",
	},
	ActionLogs: {
		Title:       "Get Swarm service logs",
		Description: "Return the recent log lines of a Swarm service across its tasks, optionally listening for new lines for a few seconds",
		Usage: "serviceId is the service ID or name from swarm_service.list (a stack's services are named <stack>_<service>, see swarm_stack.services). " +
			"Merges the output of all the service's tasks: returns the last tail lines (default 100, or 'all') in lines. Narrow with since, add timestamps, or set follow to keep listening for up to seconds. " +
			"Use swarm_service.tasks to see which task or node failed when the logs are empty. Needs swarm-services:logs, on an environment that is a Swarm manager.",
		Aliases:        []string{"docker service logs"},
		RelatedActions: []string{ActionList, ActionTasks, ActionGet, "swarm_stack.services"},
		Mutating:       new(false), Idempotent: new(true),
		Params: map[string]toolutil.ParamNote{
			"serviceId": {Description: "ID or name of the service, from `swarm_service.list`. A stack's services are named stack_service, as `swarm_stack.services` lists them.", Example: exampleServiceName},
		},
		Example:     map[string]any{"serviceId": exampleServiceName, "tail": "50", "since": "10m"},
		NoNextSteps: "The answer is the log text itself: reading it ends the call, and it holds no ID or state to follow up on.",
		InputSchema: livestream.LogsSchema("serviceId", "Swarm service ID or name."),
		Handler:     livestream.LogsHandler("serviceId", "/agents/{env}/ws/swarm/services/{res}/logs"),
	},
}

// Specs returns the swarm_service domain's catalog actions.
func Specs() []toolutil.ActionSpec {
	return overlay.MustApply(generatedSpecs())
}
