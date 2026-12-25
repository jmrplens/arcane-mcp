// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package environment

import "github.com/jmrplens/arcane-mcp/v3/internal/toolutil"

// Example values the examples share, each with the shape Arcane v3.2.1
// issues or accepts and none of a real instance: an environment ID is a
// version 4 UUID (uuid.New in internal/environment/service.go
// CreateEnvironment), an environment's agent token is arc_ and 32 random
// bytes in hex (internal/apikey/service.go generateApiKey, issued by
// RotateApiKey on enrollment), an enrollment token is arc_etkn_ followed,
// when the manager sets ARCANE_APP_URL, by that URL in unpadded base64url
// and a dot, then 32 random bytes in hex (types/enrollment.go
// NewEnrollmentToken and children/enrollment/service.go secretLength, #5131),
// and an environment created or enrolled since migration 00099 gets an
// agent:// URL built from its name (service.go CreateEnvironment). The two
// tokens repeat deadbeef and the enrollment token's ID one digit, so that
// they read as examples.
//
//nolint:gosec // G101: example values, not credentials
const (
	exampleEnvironmentID   = "259558cc-cab6-4c04-9844-cec1354aa172"
	exampleAPIKey          = "arc_deadbeefdeadbeefdeadbeefdeadbeefdeadbeefdeadbeefdeadbeefdeadbeef"
	exampleEnrollmentToken = "arc_etkn_aHR0cHM6Ly9hcmNhbmUuZXhhbXBsZS5jb20.deadbeefdeadbeefdeadbeefdeadbeefdeadbeefdeadbeefdeadbeefdeadbeef"
	exampleTokenID         = "33333333-3333-4333-8333-333333333333"
	exampleRequestID       = "f3886a99-53fd-4919-9736-1f34fe69c0fa"
	exampleAgentName       = "Build server"
	exampleHostname        = "docker1.example.com"
)

// mtlsGenerated says when Arcane generates agent mTLS certificates
// (pkg/agent/tls.go UsesGeneratedCA, config.go AgentMTLSMode).
const mtlsGenerated = "Arcane generates agent mTLS certificates only when ARCANE_AGENT_MTLS_MODE is optional or required (the default is disabled) and no CA file of the operator's own is set in ARCANE_AGENT_MTLS_CA_FILE."

// overlay refines the generated declarations of the environment domain: discovery
// hints, narrative, and handlers for actions with behavior of their own.
var overlay = toolutil.Overlay{
	ActionList: {
		Rendering:      toolutil.RenderHint{Columns: []string{"id", "name", "status", "enabled", "connected", "apiUrl", "lastSeen"}, Empty: "No environments match. If search or type was set, drop it to widen the list. Otherwise the credential holds no permission on any environment, since Arcane returns only those."},
		Usage:          "Lists the Docker hosts (environments) Arcane manages: the local host \"0\" and the agents that dial in through a tunnel (Arcane v3 has no direct agents), each with id, name, apiUrl (agent:// and a slug of the name for an agent, the manager's own URL for \"0\"), status, enabled, connected and the agent's live tunnel fields. status is online while the agent's tunnel is connected (error when it is connected but its readiness check fails), pending until a new environment's agent first connects, and offline otherwise. The id is the environmentId every other action takes. Any logged-in caller may list, but only the environments they hold a permission on are returned, and the hidden environments of Swarm node agents are never listed. Filter with search (part of the name or apiUrl) and type, sort by name, apiUrl, status or enabled, and paginate with start and limit (default 20, at most 100).",
		Aliases:        []string{"list hosts", "list agents", "docker hosts", "list docker endpoints"},
		RelatedActions: []string{ActionGet, ActionTest, ActionCreate, ActionEnrollmentTokenList},
		Params: map[string]toolutil.ParamNote{
			"type": {Description: "Keeps agents by tunnel transport, comma-separated alternatives: websocket or grpc match the transport an agent uses now (or last used), agent matches agents with no transport on record (those that never connected). Any type leaves out the local environment 0, and http matches nothing in Arcane v3.", Example: "grpc"},
			"sort": {Description: "Field to sort by: name, apiUrl, status (the live status) or enabled. Left out, by id."},
		},
		Example:   map[string]any{"search": "build", "type": "grpc"},
		NextSteps: []string{"Pass an environment's id as environmentId to the actions that work on it, and run `environment.test` first on one whose status is offline or error."},
	},
	ActionGet: {
		Rendering:      toolutil.RenderHint{KeyFields: []string{"id", "name", "status", "enabled", "connected", "apiUrl", "lastSeen"}},
		Usage:          "Full record of one environment by environmentId (from environment.list, required here, no default): status, enabled, apiUrl, connected, lastSeen and, for an agent, its tunnel transport and session, agentHost (hostname, OS, Docker and agent version), agentTunnelStats (round trips, bytes, sessions, and lastDisconnectAt with lastDisconnectReason, which since Arcane v3.2.1 keeps the first reason given, such as restarted by user) and, when Arcane issued the agent an mTLS client certificate, its expiry in agentMTLSCertificate. For an agent, status and connected reflect the live tunnel: online while connected, pending until a new environment's agent first connects, offline otherwise. An unknown ID gives 404.",
		RelatedActions: []string{ActionList, ActionTest, ActionVersion, ActionUpdate},
		Params: map[string]toolutil.ParamNote{
			"environmentId": {Description: "ID of the environment to read, from `environment.list`. 0 is Arcane's local Docker host.", Example: exampleEnvironmentID},
		},
		Example:   map[string]any{"environmentId": exampleEnvironmentID},
		NextSteps: []string{"For an environment whose status is offline or error, run `environment.test` to probe it now, or `environment.tunnel_restart` to make a connected agent reconnect."},
	},
	ActionCreate: {
		Usage:          "Registers a new environment for an agent that will enroll into it: only name and enabled (default true) are taken, the environment starts pending, and its apiUrl is agent:// with a slug of the name (the ID instead when the name is empty, and the ID appended when another environment already has that URL). In Arcane v3 every remote environment is an agent that dials in through a tunnel (direct agents were removed). Next, environment.deployment_snippets mints a single-use enrollment token bound to this environment and returns the docker run and compose commands that start the agent with it. An agent can also enroll on its own with a reusable token (environment.enrollment_token_create), which creates its environment itself.",
		Aliases:        []string{"add host", "add agent", "register docker host"},
		RelatedActions: []string{ActionDeploymentSnippets, ActionEnrollmentTokenCreate, ActionTest, ActionUpdate},
		Params: map[string]toolutil.ParamNote{
			"name":    {Description: "Display name of the environment, trimmed of surrounding spaces. It also names the apiUrl (agent:// and the name in lower case, other characters as dashes).", Example: exampleAgentName},
			"enabled": {Description: "Whether Arcane runs scheduled health checks on the environment and accepts its agent's tunnel. Defaults to true. Can be changed later with `environment.update`."},
		},
		Example:   map[string]any{"name": exampleAgentName},
		NextSteps: []string{"Get the commands that start and enroll the agent from `environment.deployment_snippets` with the returned id, then check the connection with `environment.test` once the agent runs."},
	},
	ActionUpdate: {
		Usage:          "Changes an environment by environmentId (from environment.list, required): only name and enabled are writable in Arcane v3, and only the fields sent change. enabled is ignored for the local environment \"0\". enabled=false stops the health checks and also closes the agent's tunnel and refuses its agent token until the environment is enabled again, so every call through that environment fails meanwhile. An enabled environment is re-tested in the background after any update. Returns the updated record.",
		Aliases:        []string{"rename environment", "disable environment"},
		RelatedActions: []string{ActionGet, ActionTest, ActionSync},
		Params: map[string]toolutil.ParamNote{
			"environmentId": {Description: "ID of the environment to change, from `environment.list`. On the local environment 0 only name applies.", Example: exampleEnvironmentID},
			"name":          {Description: "New display name, trimmed of surrounding spaces. Also applies to the local environment 0. The apiUrl keeps the name it was made from.", Example: exampleAgentName},
			"enabled":       {Description: "false stops the scheduled health checks and disconnects the agent, refusing its token until true schedules them again and lets it reconnect. Ignored for the local environment 0."},
		},
		Example:     map[string]any{"environmentId": exampleEnvironmentID, "name": exampleAgentName},
		NoNextSteps: "The answer is the updated environment record, and the background re-test only refreshes its status.",
	},
	ActionDelete: {
		Usage:          "Removes an environment from Arcane by environmentId (from environment.list, required, needs environments:delete). With it go the GitOps syncs targeting it (their projects stay but are no longer GitOps-managed), its federated credentials and the service users they log in as, the global variables and (since Arcane v3.5.0) variable providers scoped to it alone, its bound enrollment token, and the role assignments, API key permissions and OIDC role mappings scoped to it. Its agent's tunnel is closed and the agent token stops working, but the remote host, the agent container and its containers are not touched. The local environment \"0\" cannot be deleted (400), and an unknown ID gives 404.",
		Aliases:        []string{"remove host", "unregister agent"},
		RelatedActions: []string{ActionList, ActionUpdate, "gitops.list"},
		Params: map[string]toolutil.ParamNote{
			"environmentId": {Description: "ID of the environment to remove, from `environment.list`. The local environment 0 cannot be removed.", Example: exampleEnvironmentID},
		},
		ConfirmNote: &toolutil.ConfirmNote{Text: "Also deletes the GitOps syncs targeting the environment, its federated credentials with their service users, the global variables and (since Arcane v3.5.0) variable providers scoped to it alone, its enrollment token and the role assignments scoped to it, and disconnects its agent for good (re-adding the host needs a new environment and enrollment)."},
		Example:     map[string]any{"environmentId": exampleEnvironmentID},
		NoNextSteps: "The answer is only a confirmation message: the record is gone, and the remote host and its agent are left as they were, outside Arcane's reach.",
	},
	ActionTest: {
		Usage:          "Probes the environment now (environmentId defaults to the configured environment): a Docker ping for the local environment \"0\", otherwise a health check of the agent through its tunnel. It returns status online when the probe succeeds and records it. Otherwise, since Arcane v3.4.2, it answers with the probe's reason as the error's detail: 503 for docker ping failed (local), agent is not connected, health check failed (no answer through the tunnel) and agent reported that its Docker daemon is not responsive, 500 for the environment rejected the access token or an unexpected status code from the agent (older releases answer 500 unexpected error occurred with that reason in errors). It records status offline or error, except on a pending environment, which stays pending until its agent first connects. An unknown ID gives 404. Arcane v3 takes no URL to try: an agent always dials in.",
		Aliases:        []string{"ping environment", "check agent connection"},
		RelatedActions: []string{ActionGet, ActionTunnelRestart, ActionVersion},
		Example:        map[string]any{"environmentId": exampleEnvironmentID},
		NextSteps:      []string{"When the agent is not connected, check that its container runs or redeploy it with the commands from `environment.deployment_snippets`. When it is connected but unhealthy, `environment.tunnel_restart` makes it reconnect."},
	},
	ActionVersion: {
		Usage:          "Version of the Arcane build running in an environment (environmentId defaults to the configured environment): currentVersion, revision, goVersion, enabledFeatures, and update fields such as updateAvailable and newestVersion. For a remote environment it asks the agent through its tunnel, gives 502 when the agent is not connected, and a reply counts as a heartbeat that marks the environment online (a pending one stays pending). An unknown ID gives 404. For the manager itself server.app_version is equivalent.",
		Aliases:        []string{"agent version"},
		RelatedActions: []string{ActionTest, ActionGet, "server.app_version"},
		Example:        map[string]any{"environmentId": exampleEnvironmentID},
		NoNextSteps:    "The answer is the version record itself, read for information: nothing in it is an input another action needs.",
	},
	ActionDeploymentSnippets: {
		Usage:          "Mints a single-use enrollment token bound to an agent's environment (environmentId defaults to the configured environment, the local environment \"0\" is refused with 400, an unknown ID gives 404) and returns ready-to-run dockerRun and dockerCompose snippets that start the agent image ghcr.io/getarcaneapp/agent:latest with it (ARCANE_AGENT=true, ARCANE_AGENT_TRANSPORT=auto and the token in ARCANE_AGENT_TOKEN), plus the token itself in enrollmentToken (named after the environment in environment.enrollment_token_list). Since Arcane v3.2.1 a manager with ARCANE_APP_URL set embeds that URL in the token, and the agent dials it without ARCANE_MANAGER_API_URL (still honored as an override). Without ARCANE_APP_URL the token carries no URL and the snippets add ARCANE_MANAGER_API_URL. Every call mints a new token, so treat the answer as secret, and replaces the environment's previous enrollment token: one still unused stops working (an environment holds one bound token at a time), while agents that already enrolled keep their own agent tokens. On first start the agent enrolls into this environment and gets its own agent token, and enrolling with a new token later replaces that agent token. When Arcane generates agent mTLS certificates, mtls adds snippets in which the agent creates its own key and enrolls for a client certificate at start (ARCANE_AGENT_MTLS_MODE=required), and lists the PEM files with their content and downloadUrl: ca.crt, and agent.crt once issued. No private key ever leaves the agent.",
		Aliases:        []string{"agent install command", "docker run agent"},
		RelatedActions: []string{ActionCreate, ActionMtlsBundleDownload, ActionMtlsFileDownload, ActionTest},
		Example:        map[string]any{"environmentId": exampleEnvironmentID},
		NextSteps:      []string{"Run dockerRun or dockerCompose on the agent's host, then check the connection with `environment.test` once the agent runs."},
	},
	ActionMtlsBundleDownload: {
		Usage:          "Downloads the Arcane-generated mTLS files of an agent's environment as one zip, returned as a binary attachment (environmentId defaults to the configured environment): the CA certificate ca.crt and, once the agent enrolled for one, its client certificate as <name>-<id>.pem. The agent's private key is not in it: the agent generates it and sends only a signing request. The local environment \"0\" is refused with 400, an unknown ID gives 404, and the call answers 404 \"not available\" when Arcane does not generate agent mTLS certificates. " + mtlsGenerated + " Each download is recorded as an audit event.",
		RelatedActions: []string{ActionDeploymentSnippets, ActionMtlsFileDownload, ActionMtlsCaDownload},
		Example:        map[string]any{"environmentId": exampleEnvironmentID},
		NoNextSteps:    "The answer is the zip of certificates itself, which goes onto the agent's host or a TLS terminator, outside Arcane.",
	},
	ActionMtlsFileDownload: {
		Usage:          "Downloads one Arcane-generated mTLS certificate of an agent's environment as PEM text in content. fileName is a name from environment.deployment_snippets mtls.files: ca.crt (the CA) or agent.crt (the agent's client certificate, present once the agent enrolled for one). There is no private key to download: the agent keeps its own. Any other name answers 404, and so does a manager that does not generate agent mTLS certificates (\"not available\"). " + mtlsGenerated + " Same refusals for the local environment and unknown IDs as environment.mtls_bundle_download, and each download is audited.",
		RelatedActions: []string{ActionDeploymentSnippets, ActionMtlsBundleDownload},
		Params: map[string]toolutil.ParamNote{
			"fileName": {Description: "Name of one generated file, as listed in mtls.files of `environment.deployment_snippets`: ca.crt, or agent.crt once the agent enrolled for its client certificate. Any other name answers 404.", Example: "agent.crt"},
		},
		Example:     map[string]any{"environmentId": exampleEnvironmentID, "fileName": "agent.crt"},
		NoNextSteps: "The answer is the PEM file itself, which goes onto the agent's host or a TLS terminator, outside Arcane.",
	},
	ActionMtlsCaDownload: {
		Usage:          "Downloads the manager-wide CA certificate that agents' mTLS client certificates are verified against, as PEM text in content (Arcane v3's /agent/mtls/ca, the v2 edge CA under its new name): the CA Arcane generated, or the operator's own file from ARCANE_AGENT_MTLS_CA_FILE when one is set. It takes no environment, and answers 404 \"not available\" when ARCANE_AGENT_MTLS_MODE is disabled (the default) or the CA file does not exist. Use it where the tunnel's client certificates must be verified, such as a TLS terminator in front of Arcane. Per-environment certificates come from environment.mtls_bundle_download. Each download is audited.",
		Aliases:        []string{"edge mtls ca", "agent mtls ca"},
		RelatedActions: []string{ActionMtlsBundleDownload, ActionMtlsFileDownload},
		NoNextSteps:    "The answer is the CA certificate itself, which goes into the TLS configuration of a component outside Arcane.",
	},
	ActionPair: {
		Usage:          "Completes pairing the way an older agent does, so it is normally not needed: apiKey is an environment's agent token (arc_..., the token environment.enroll returns) and is the only credential sent. The environment it belongs to must still be pending, that is enrolled (or re-enrolled) and not connected since (otherwise 400 \"not in pending status\"), and pairing records it as online, which shows as offline until its agent's tunnel connects, and pushes to it in the background the manager's registries, S3 destinations, git repositories and, since Arcane v3.5.0, the plugins the manager distributes to its agents. No apiKey gives 400, an unknown or expired key 401, and a valid key that belongs to no environment (a user's API key) 400 \"not linked to an environment\". Arcane v3 agents enroll with an enrollment token and connect without this step.",
		RelatedActions: []string{ActionCreate, ActionGet, ActionEnroll},
		Params: map[string]toolutil.ParamNote{
			"apiKey": {Description: "The environment's agent token, sent in the X-API-Key header instead of this server's own key: the token field of the answer of `environment.enroll`.", Example: exampleAPIKey},
		},
		Example:     map[string]any{"apiKey": exampleAPIKey},
		NoNextSteps: "The answer is only a confirmation message, and Arcane itself starts the push of registries, S3 destinations, git repositories and distributed plugins (since Arcane v3.5.0) to the paired agent.",
	},
	ActionEnroll: {
		Usage:          "Enrolls an agent the way the agent binary does on first start, so it is normally not needed: arcaneEnrollmentToken (arc_etkn_..., from environment.enrollment_token_create or environment.deployment_snippets, sent as the X-Arcane-Enrollment-Token header) and, when an agent re-enrolls, arcaneAgentToken (its current agent token, sent as X-Arcane-Agent-Token) are the only credentials sent, never ARCANE_API_KEY. hostname is required. A token bound to an environment enrolls into it and issues that environment a new agent token: the old one stops working, the agent using it is disconnected, and the environment goes back to pending until an agent connects with the new token, so every call needs confirm=true. An unbound token creates a new pending environment named after hostname (Agent when it is empty), or, with swarmNodeId and swarmClusterId of a cluster an environment of Arcane manages, the hidden environment of that Swarm node's agent. Each enrollment spends one use of the token: a used-up, revoked or unknown token gives 401 \"invalid enrollment token\". Nothing is spent, and the existing environment and agent token come back, when arcaneAgentToken belongs to an enabled environment the token may enroll into (the one it is bound to, or any for an unbound token), or when requestId repeats an earlier enrollment. Returns environmentId and the agent token, a secret.",
		Aliases:        []string{"enroll agent", "register agent with token"},
		RelatedActions: []string{ActionEnrollmentTokenCreate, ActionDeploymentSnippets, ActionGet},
		Params: map[string]toolutil.ParamNote{
			"arcaneEnrollmentToken": {Description: "The enrollment token, sent in the X-Arcane-Enrollment-Token header, from `environment.enrollment_token_create` or `environment.deployment_snippets`. Optional in the schema but needed: without it Arcane answers 401.", Example: exampleEnrollmentToken},
			"arcaneAgentToken":      {Description: "The agent's current token, sent in the X-Arcane-Agent-Token header, when it re-enrolls: when it belongs to an enabled environment the enrollment token may enroll into (the bound one, or any for an unbound token), that environment and its existing token come back and no use of the token is spent."},
			"hostname":              {Description: "Hostname of the enrolling agent, up to 253 characters, the name a new environment gets (Agent when empty). Not used with a bound token, whose environment keeps its name.", Example: exampleHostname},
			"requestId": {
				Description: "Random string of up to 128 characters the agent reuses on every retry of one enrollment: a repeat with the same requestId gets the first answer's environment and agent token back without spending another use of the token.",
				Example:     exampleRequestID,
				ExternalID:  "generated by the enrolling agent itself, once per enrollment",
			},
			"swarmNodeId":    {Description: "Docker Swarm node ID of the agent's host, as `swarm_node.list` or `swarm.node_identity` give it. With swarmClusterId and an unbound token, when an environment of Arcane manages that cluster, the agent enrolls as that node's agent instead of as a new environment: 400 for a malformed or partial node ID, 409 when the node already has an agent or an environment."},
			"swarmClusterId": {Description: "Docker Swarm cluster ID of the agent's host, the clusterId of `swarm.status` on a manager of that cluster. Used with swarmNodeId, ignored alone and with a bound token."},
			// enrollment/service.go:147-160 at Arcane v3.4.1 (#5358).
			"swarmManagerIds": {Description: "For an agent on a Swarm worker, which cannot see the cluster ID: the node IDs of the cluster's managers, as `swarm_node.list` gives them, at most 64. Used with swarmNodeId to find the environment that manages the cluster, as swarmClusterId is. Since Arcane v3.4.0.", Example: []any{"k2v0yq8m3tqf1x7bn5z4u9wdc"}},
		},
		ConfirmNote: &toolutil.ConfirmNote{Text: "With a token bound to an environment this issues that environment a new agent token: an agent still using the old one is disconnected until it re-enrolls, and the environment is pending again. With an unbound token it creates an environment."},
		Example:     map[string]any{"arcaneEnrollmentToken": exampleEnrollmentToken, "hostname": exampleHostname, "requestId": exampleRequestID},
		NextSteps:   []string{"An agent started with the returned token connects through its tunnel: check it with `environment.test` on the returned environmentId."},
	},
	ActionEnrollmentTokenList: {
		Usage:          "Lists every enrollment token agents enroll with, oldest first: id, name, useCount, maxUses (absent means unlimited), createdAt, lastUsedAt and, for a token bound to one environment (minted by environment.deployment_snippets, single-use, and kept after its use), environmentId and environmentName. The secrets are not listed: environment.enrollment_token_secret_get reveals one. Needs environments:create.",
		Aliases:        []string{"enrollment tokens", "agent join tokens"},
		RelatedActions: []string{ActionEnrollmentTokenCreate, ActionEnrollmentTokenSecretGet, ActionEnrollmentTokenDelete},
		NextSteps:      []string{"Pass a token's id to `environment.enrollment_token_secret_get` to reveal it, or to `environment.enrollment_token_delete` to revoke it."},
	},
	ActionEnrollmentTokenCreate: {
		Usage:          "Creates an enrollment token bound to no environment (name required, 1 to 100 characters, surrounding spaces trimmed, maxUses from 1 to 10000, absent for unlimited) that agents present to enroll themselves, each creating its own environment. The answer holds the secret token (arc_etkn_...) with id, name, maxUses and createdAt. Since Arcane v3.2.1 the token embeds the manager's ARCANE_APP_URL when that is set, so an agent started with it needs no ARCANE_MANAGER_API_URL. For an agent bound to an environment created beforehand, environment.deployment_snippets mints a single-use token instead.",
		Aliases:        []string{"new enrollment token"},
		RelatedActions: []string{ActionEnrollmentTokenList, ActionDeploymentSnippets, ActionEnroll},
		Params: map[string]toolutil.ParamNote{
			"name":    {Description: "Name of the token, 1 to 100 characters, trimmed of surrounding spaces, shown in `environment.enrollment_token_list`.", Example: "build farm"},
			"maxUses": {Description: "How many enrollments the token allows, 1 to 10000. Left out, unlimited.", Example: 5},
		},
		Example:   map[string]any{"name": "build farm", "maxUses": 5},
		NextSteps: []string{"Start each agent with ARCANE_AGENT=true and this token in ARCANE_AGENT_TOKEN (plus ARCANE_MANAGER_API_URL when the manager has no ARCANE_APP_URL, so the token carries no URL), and it enrolls on first start. `environment.enrollment_token_secret_get` reveals the token again later."},
	},
	ActionEnrollmentTokenSecretGet: {
		Usage:          "Reveals the secret of one enrollment token (id from environment.enrollment_token_list), arc_etkn_... in token. A token bound to an environment is revealed only to a caller that also holds environments:pair in that environment (403 otherwise), and an unknown ID gives 404. Each reveal is recorded as an event. Treat the answer as a secret: anyone holding the token can enroll an agent until it is revoked or used up.",
		RelatedActions: []string{ActionEnrollmentTokenList, ActionEnrollmentTokenDelete},
		Params: map[string]toolutil.ParamNote{
			"id": {Description: "ID of the enrollment token, from `environment.enrollment_token_list`.", Example: exampleTokenID},
		},
		Example:     map[string]any{"id": exampleTokenID},
		NoNextSteps: "The answer is the token itself, which goes into an agent's configuration outside Arcane.",
	},
	ActionEnrollmentTokenDelete: {
		Usage:          "Revokes an enrollment token (id from environment.enrollment_token_list), so no further agent can enroll with it: an agent started with it that has not enrolled yet fails with 401. Agents already enrolled keep their own agent tokens and stay connected. An unknown ID gives 404.",
		Aliases:        []string{"revoke enrollment token"},
		RelatedActions: []string{ActionEnrollmentTokenList, ActionEnrollmentTokenCreate},
		Params: map[string]toolutil.ParamNote{
			"id": {Description: "ID of the enrollment token to revoke, from `environment.enrollment_token_list`.", Example: exampleTokenID},
		},
		ConfirmNote: &toolutil.ConfirmNote{Text: "Agents that have not enrolled with the token yet can no longer enroll. Those already enrolled keep their agent tokens."},
		Example:     map[string]any{"id": exampleTokenID},
		NoNextSteps: "The answer is only a confirmation message: the token is revoked and nothing carries over.",
	},
	ActionTunnelRestart: {
		Usage:          "Closes the active tunnel of an agent's environment (environmentId defaults to the configured environment) with the reason restarted by user and waits up to 30 seconds for the agent to reconnect: reconnected says whether it did, sessionId names the new session. Streams and calls running through the tunnel are cut, and the restart is recorded as an event. The local environment \"0\" is refused with 400, an agent that is not connected with 409, and an unknown ID with 404. Needs environments:restart. Use it when an agent looks stuck.",
		Aliases:        []string{"reconnect agent", "restart tunnel"},
		RelatedActions: []string{ActionTest, ActionGet},
		Example:        map[string]any{"environmentId": exampleEnvironmentID},
		NoNextSteps:    "The answer says whether the agent reconnected, which is all the call is for.",
	},
	ActionSync: {
		Usage:          "Pushes the manager's container registries, S3 destinations, git repositories and, since Arcane v3.5.0, the plugins it distributes to its agents (installing or removing them there where the agent differs) to a remote environment now (environmentId defaults to the configured environment), the same push Arcane starts in the background after pairing and in each health check. Runs to completion as an activity and returns the finished activity's activityId (its record stays in activity.get). Every call pushes the registries, destinations and repositories again, even when nothing changed. If any group fails the call errors naming the groups that failed, though the other groups may have synced: with 503 and the reason, such as agent is not connected, when the agent could not be reached (Arcane older than v3.5.0 answers 500 without the reason), and with 500 for any other failure and for the local environment \"0\", which has nothing to push to. An unknown ID gives 404.",
		RelatedActions: []string{"activity.get", "registry.list", "s3_destination.list", "git_repository.list", "plugin.list"},
		Example:        map[string]any{"environmentId": exampleEnvironmentID},
		NoNextSteps:    "The push is complete when the call returns: the answer confirms it with the finished activity's ID, and a failure is the call's error naming the groups that failed.",
	},
}

// Specs returns the environment domain's catalog actions.
func Specs() []toolutil.ActionSpec {
	return overlay.MustApply(generatedSpecs())
}
