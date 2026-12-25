// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package notification

import "github.com/jmrplens/arcane-mcp/v3/internal/toolutil"

// Example values the examples share, in the shapes Arcane v3.2.1 issues:
// an environment's agent token, the access token notification.dispatch
// takes, is "arc_" and 32 random bytes in hex (internal/apikey/service.go
// generateApiKey, issued by RotateApiKey when an agent enrolls,
// internal/environment/service.go EnrollAgentEnvironment and
// RegenerateEnvironmentApiKey), a Docker container ID and an image digest
// are 64 hex digits. None is from a real instance, and the token repeats
// deadbeef so that it reads as an example.
const (
	exampleAccessToken   = "arc_deadbeefdeadbeefdeadbeefdeadbeefdeadbeefdeadbeefdeadbeefdeadbeef"
	exampleContainerID   = "d269a95ea9b7080ade38d16cba0608a80c8ede609be40ed41b8988f1108aa75d"
	exampleContainerName = "web"
	exampleImageRef      = "nginx:1.27"
	exampleOldDigest     = "sha256:9726b35dc793268066926a3453c08f078638757e21ec949e50981f9eb3eb1446"
	exampleNewDigest     = "sha256:6cb49dbfb4d3d40659b1f17066eccd964415d34f3a9793c843284a9a6de534e3"
	exampleProvider      = "generic"
	exampleWebhookURL    = "https://hooks.example.com/arcane"
)

// providerNames lists the providers Arcane v3.4.1 accepts
// (backend/pkg/notifications/config.go validNotificationProviders).
const providerNames = "discord, email, telegram, signal, slack, ntfy, pushover, gotify, matrix, googlechat or generic"

// eventNames lists the keys of a provider's events map
// (backend/pkg/notifications/config.go AllNotificationEventTypes). v3.3.1
// had the first five and stored any other key without using it.
const eventNames = "image_update, container_update, vulnerability_found, prune_report, auto_heal and, since Arcane v3.4.0, metrics_alert, container_oom, container_died, container_unhealthy, deployment_successful and deployment_failed"

// eventDefaults says what an event the map leaves out counts as
// (EnabledByDefault in config.go, isEventEnabled in
// backend/internal/notification/service.go).
const eventDefaults = "an event left out counts as subscribed, except deployment_successful and deployment_failed, which are off until set to true"

// sampleTypes lists the samples notification.test and
// notification.email_template_preview take
// (notificationTestEventTypes in service.go).
const sampleTypes = "simple (the default), image-update, batch-image-update, vulnerability-found, prune-report, auto-heal, metrics-alert, container-event, deployment-successful or deployment-failed"

// exampleSampleType is the one of sampleTypes the examples ask for.
const exampleSampleType = "image-update"

// credentialFields names the config fields Arcane stores encrypted and
// answers blanked (backend/internal/notification/service.go
// notificationCredentialFieldsByProvider and
// RedactNotificationConfigCredentials).
const credentialFields = "token (discord, slack, pushover, gotify, signal), smtpPassword (email), botToken (telegram), password (signal, ntfy, matrix) and the whole webhookUrl of googlechat"

// shortDigest says how the text messages print a digest
// (backend/pkg/notifications/messages.go shortenNotificationDigest).
const shortDigest = " A full sha256, sha384 or sha512 digest is shortened to its first 6 hex digits."

// versionsRule is when the messages show versions in place of digests
// (backend/pkg/notifications/messages.go UpdateVersions).
const versionsRule = "The message shows currentVersion and latestVersion in place of the digests when updateType is tag and a version is set, when latestVersion is set and differs from currentVersion, or when neither digest is set."

// exampleUpdateInfo is an image update check result as image_update.check_ref
// returns it (types/imageupdate.go ImageUpdateResponse): a digest update found.
var exampleUpdateInfo = map[string]any{
	"checkTime": "2026-11-09T06:00:00Z", "updateType": "digest", "currentVersion": "1.27",
	"currentDigest": exampleOldDigest, "latestDigest": exampleNewDigest,
	"responseTimeMs": 412, "hasUpdate": true,
}

// exampleEvents mutes the vulnerability summary and the prune report and
// turns on failed deployments, which are off by default. Every other event
// keeps its default, on.
var exampleEvents = map[string]any{"vulnerability_found": false, "prune_report": false, "deployment_failed": true}

// overlay refines the generated declarations of the notification domain: discovery
// hints, narrative, and handlers for actions with behavior of their own.
//
// Behavior cited from Arcane v3.4.1 (backend/internal/notification):
// module.go registers the routes (dispatch has no RBAC, only the
// environment token), service.go:370-433 CreateOrUpdateSettings saves,
// service.go:221-352 dispatches, service.go:583-699 notifyEnabledProviders
// sends to the providers, logs one notification.send event per attempt and
// queues the mobile push, service.go:1104-1145 runs the test without event
// log or push, and container_events.go picks the container events out of
// the Docker event stream.
var overlay = toolutil.Overlay{
	ActionDispatch: {
		Usage: "Agent-to-manager route, normally called by an agent itself: apiKey is an environment's agent token (arc_..., the token field of the answer of environment.enroll), not a user API key, and a missing or unknown one fails with 401. " +
			"kind is one of image_update, batch_image_update, container_update, batch_container_update, vulnerability_found, prune_report, auto_heal and, since Arcane v3.4.0, metrics_alert, container_event and deployment, and the matching payload object (imageUpdate, batchImageUpdate, containerUpdate, batchContainerUpdate, vulnerabilityFound, pruneReport, autoHeal, metricsAlert, containerEvent, deployment) must be set, or it fails with 400 naming it. " +
			"The payload only fills the message and is hardly checked beyond the schema. " +
			"Sends a real notification now, attributed to the token's environment, through every enabled provider subscribed to the event (the batch kinds count as image_update and container_update, " +
			"and a deployment reaches only providers that set deployment_successful or deployment_failed to true, since both are off by default), " +
			"records each attempt in the event log (an event titled Notification sent via or Notification failed via the provider, see event.list), " +
			"and queues a mobile push when push is on and a device is subscribed to the event and the environment. " +
			"Returns delivered, the providers that succeeded plus 1 for a queued push. When some sends fail but one delivered, the call still succeeds with a message starting Notification dispatched with errors, " +
			"and when sends failed and nothing was delivered it fails with 500 dispatch failed. A batchImageUpdate with no entry whose hasUpdate is true sends nothing and reports delivered 0. " +
			"Use notification.test to check one provider instead.",
		RelatedActions: []string{ActionTest, ActionSettingsList, "environment.enroll", "event.list"},
		Params: map[string]toolutil.ParamNote{
			"apiKey": {
				Description: "Agent token of the environment the notification is sent for, sent as the X-API-Key header instead of this server's own key: the token field of the answer of `environment.enroll`, the same token the environment's agent holds. Not a user API key. Missing or unknown fails with 401.",
				Example:     exampleAccessToken,
			},
			"kind": {
				Description: "Event to notify. image_update needs imageUpdate, batch_image_update batchImageUpdate, container_update containerUpdate, batch_container_update batchContainerUpdate, vulnerability_found vulnerabilityFound, prune_report pruneReport, auto_heal autoHeal and, since Arcane v3.4.0, metrics_alert metricsAlert, container_event containerEvent and deployment deployment (a missing payload fails with 400). The batch kinds reach providers subscribed to image_update and container_update, container_event those subscribed to its eventType, and deployment those with deployment_successful or deployment_failed set to true (both are off by default). Another value fails with 400 unsupported dispatch kind.",
				Example:     "auto_heal",
			},
			"autoHeal":               {Description: "Payload for kind auto_heal: the container that auto-heal restarted because it was unhealthy."},
			"autoHeal.containerName": {Description: "Name of the restarted container, shown in the message, the email subject, the event log entry and the mobile push.", Example: exampleContainerName},
			"autoHeal.containerId":   {Description: "ID of the restarted container on that environment, from `container.list`. Not shown in the message: it is kept in the event log metadata, and a mobile push opens that container.", Example: exampleContainerID},
			// The payloads of Arcane v3.4.0: types/notification.go:78-110,
			// notification/service.go:328-349 and :1029-1050, and
			// children/templates/service.go:295-420 at v3.4.1.
			"metricsAlert":                       {Description: "Payload for kind metrics_alert: a host metric that crossed its threshold or came back below it."},
			"metricsAlert.metric":                {Description: "Metric the alert is about: cpu, memory, disk or cpu_temperature.", Example: "disk"},
			"metricsAlert.target":                {Description: "Mountpoint of the disk, for metric disk, shown after the metric's name.", Example: "/var/lib/docker"},
			"metricsAlert.value":                 {Description: "Measured value, in percent, or in degrees Celsius for cpu_temperature.", Example: 93.4},
			"metricsAlert.threshold":             {Description: "Threshold of the metric, in the unit of value.", Example: 90},
			"metricsAlert.durationMinutes":       {Description: "Minutes the value stayed above the threshold, shown unless resolved is true.", Example: 5},
			"metricsAlert.resolved":              {Description: "true sends the recovery message instead of the alert."},
			"containerEvent":                     {Description: "Payload for kind container_event: a container that crashed, ran out of memory or became unhealthy."},
			"containerEvent.eventType":           {Description: "What happened, and the event providers subscribe to: container_oom, container_died or container_unhealthy. Another value fails with 400.", Example: "container_died"},
			"containerEvent.containerName":       {Description: "Name of the container, shown in the message.", Example: exampleContainerName},
			"containerEvent.containerId":         {Description: "ID of the container on that environment, from `container.list`. Kept in the event log metadata, not shown.", Example: exampleContainerID},
			"containerEvent.exitCode":            {Description: "Exit code as text, shown for container_died.", Example: "137"},
			"deployment":                         {Description: "Payload for kind deployment: a project deployed, or one whose deployment failed when failure is set."},
			"deployment.project":                 {Description: "Name of the project. Required (400 when blank).", Example: "acme-web"},
			"deployment.source":                  {Description: "What started the deployment, as shown in the message (Arcane sends Git Sync, Webhook or Manual). Required (400 when blank).", Example: "Git Sync"},
			"deployment.elapsed":                 {Description: "How long it took, as text.", Example: "12s"},
			"deployment.failure":                 {Description: "Why it failed. Set, the notification is a deployment_failed one, else a deployment_successful one.", Example: "web failed its health check"},
			"deployment.changedServices":         {Description: "Services the deployment changed, each shown on a line of its own.", Example: []any{"web"}},
			"deployment.revision":                {Description: "Git revision a GitOps sync deployed. Left out, the message has no Git lines."},
			"deployment.revision.repository":     {Description: "Name of the Git repository.", Example: "acme/web"},
			"deployment.revision.branch":         {Description: "Branch the sync follows.", Example: "main"},
			"deployment.revision.commit":         {Description: "Commit that was deployed, as the message should show it.", Example: "d4e5f6a"},
			"deployment.revision.previousCommit": {Description: "Commit deployed before, shown with commit as a transition when it differs.", Example: "a1b2c3d"},
			"deployment.revision.message":        {Description: "Message of the deployed commit.", Example: "Update web service"},
			"deployment.revision.link":           {Description: "Link to the commit on the Git host.", Example: "https://git.example.com/acme/web/commit/d4e5f6a"},
			"containerUpdate":                    {Description: "Payload for kind container_update: one container updated to a newer image."},
			"batchContainerUpdate":               {Description: "Payload for kind batch_container_update: the containers one update run changed, sent as a single notification."},
			"batchContainerUpdate.updates": {
				Description: "The updated containers, one entry each, listed in the message in containerName order.",
				Example:     []any{map[string]any{"containerName": exampleContainerName, "imageRef": exampleImageRef, "oldDigest": exampleOldDigest, "newDigest": exampleNewDigest}},
			},
			"batchContainerUpdate.updates[].containerName": {Description: "Name of the updated container, shown in the message (and in the email subject of a container_update).", Example: exampleContainerName},
			"batchContainerUpdate.updates[].imageRef":      {Description: "Image reference of the updated container, shown as its Image line. For a container_update it is also the text of the event log entry and the mobile push.", Example: exampleImageRef},
			"batchContainerUpdate.updates[].oldDigest":     {Description: "Image digest the container ran before the update, shown as Previous Version. Left out, the text message omits the line." + shortDigest, Example: exampleOldDigest},
			"batchContainerUpdate.updates[].newDigest":     {Description: "Image digest the container runs after the update, shown as Current Version. Left out, the text message omits the line." + shortDigest, Example: exampleNewDigest},
			"imageUpdate": {
				Description: "Payload for kind image_update: one image and the result of its update check.",
				Example:     map[string]any{"imageRef": exampleImageRef, "updateInfo": exampleUpdateInfo},
			},
			"imageUpdate.imageRef":   {Description: "Image reference the update is for, shown as the Image line, in the email subject, the event log entry and the mobile push.", Example: exampleImageRef},
			"imageUpdate.updateInfo": {Description: "Update check result for imageRef, in the shape `image_update.check_ref` returns. Sent even when hasUpdate is false, with the status No Update (Already up to date on ntfy)."},
			"batchImageUpdate":       {Description: "Payload for kind batch_image_update: several image update results sent as a single notification."},
			"batchImageUpdate.updates": {
				Description: "Map of image reference (such as nginx:1.27) to its update check result, the shape `image_update.check_images` with action batch returns. Entries without hasUpdate true are dropped, so a map with none sends nothing and reports delivered 0.",
				Example:     map[string]any{exampleImageRef: exampleUpdateInfo},
			},
			"batchImageUpdate.updates{}.hasUpdate":        {Description: "Whether a newer image is available. In batchImageUpdate an entry without true is dropped. In imageUpdate.updateInfo false still sends, with the status No Update."},
			"batchImageUpdate.updates{}.updateType":       {Description: "Kind of update the check found (digest, tag, local, not_pulled, or since Arcane v3.3.0 source for an image Arcane built from a Git repository whose ref moved on), shown as the update type.", Example: "digest"},
			"batchImageUpdate.updates{}.currentDigest":    {Description: "Digest of the local image, shown as the current version unless the versions are shown instead (see currentVersion). An image_update email always lists it as Current Digest." + shortDigest, Example: exampleOldDigest},
			"batchImageUpdate.updates{}.latestDigest":     {Description: "Digest of the newest image in the registry, shown as the latest version unless the versions are shown instead (see currentVersion). An image_update email always lists it as Latest Digest." + shortDigest, Example: exampleNewDigest},
			"batchImageUpdate.updates{}.currentVersion":   {Description: "Version (tag) of the local image. " + versionsRule + " An image_update email also lists it as Current Version when set.", Example: "1.27"},
			"batchImageUpdate.updates{}.latestVersion":    {Description: "Newest version (tag) available, shown as currentVersion says, and as Latest Version in an image_update email when set.", Example: "1.28"},
			"batchImageUpdate.updates{}.checkTime":        {Description: "When the check ran, as an RFC 3339 time. Shown only as the Checked row of an image_update email.", Example: "2026-11-09T06:00:00Z"},
			"batchImageUpdate.updates{}.releaseUrl":       {Description: "Link to the image's release notes, listed in a batch_image_update message while the notificationsIncludeReleaseLinks setting of `settings.update` is on (the default). Not used by kind image_update.", Example: "https://github.com/nginx/nginx/releases"},
			"batchImageUpdate.updates{}.blocked":          {Description: "Whether an update policy holds the available update back, with the reason in blockedReason. Not used in the notification."},
			"batchImageUpdate.updates{}.blockedReason":    {Description: "Why an update policy holds the update back, set when blocked is true. Not used in the notification."},
			"batchImageUpdate.updates{}.currentCreated":   {Description: "Creation time of the local image, as an RFC 3339 time. Not used in the notification."},
			"batchImageUpdate.updates{}.latestCreated":    {Description: "Creation time of the newest image in the registry, as an RFC 3339 time. Not used in the notification."},
			"batchImageUpdate.updates{}.responseTimeMs":   {Description: "Duration of the registry check in milliseconds. Not used in the notification.", Example: 412},
			"batchImageUpdate.updates{}.activityId":       {Description: "ID of the background activity that ran the check, from the result of `image_update.check_ref` or `image_update.check_images` with action batch. Not used in the notification."},
			"batchImageUpdate.updates{}.error":            {Description: "Error message of the check, if it failed. Not used in the notification."},
			"batchImageUpdate.updates{}.authMethod":       {Description: "How the registry check authenticated, such as anonymous or credential. Not used in the notification."},
			"batchImageUpdate.updates{}.authUsername":     {Description: "Registry username of a credential check. Not used in the notification."},
			"batchImageUpdate.updates{}.authRegistry":     {Description: "Registry host the check authenticated against. Not used in the notification."},
			"batchImageUpdate.updates{}.usedCredential":   {Description: "Whether the check used registry credentials. Not used in the notification."},
			"batchImageUpdate.updates{}.imageRef":         {Description: "Configured image reference of a container-specific check. Not used in the notification, where the map key or imageUpdate.imageRef names the image."},
			"batchImageUpdate.updates{}.imageUpdate":      {Description: "Image-scoped result before the container policy was applied, as `image_update.check_ref` returns it. Not used in the notification."},
			"batchImageUpdate.updates{}.containerUpdates": {Description: "Results of containers with their own tag policy, keyed by container ID, as `image_update.check_ref` returns them. Not used in the notification."},
			"vulnerabilityFound": {
				Description: "Payload for kind vulnerability_found. Its fields fill the lines of the daily vulnerability summary that Arcane's scheduled scan sends, and are not checked.",
				Example: map[string]any{
					"cveId": "Daily Summary - 2026-11-09", "cveLink": "https://vuln.example.com/CVE-2025-1234", "severity": "Critical:1 High:3 Medium:2 Low:1 Unknown:0",
					"imageName": "5 image(s) scanned, 2 with fixable vulnerabilities", "fixedVersion": "7 fixable vulnerability record(s)",
					"pkgName": "CVE-2025-1234, CVE-2025-5678",
				},
			},
			"vulnerabilityFound.cveId": {
				Description: "Headline of the summary, shown as its Summary line, as the email's intro and subject, and in the mobile push. Arcane's scan sends Daily Summary - followed by the UTC date, not a single CVE ID.",
				ExternalID:  "written by the sending agent's vulnerability scan, not by an action",
				Example:     "Daily Summary - 2026-11-09",
			},
			"vulnerabilityFound.cveLink":                  {Description: "Link to the vulnerability's details. Required but not shown in the notification, and Arcane's own scan leaves it empty."},
			"vulnerabilityFound.severity":                 {Description: "Severity breakdown, shown as Severity Breakdown. Arcane's scan sends counts such as Critical:1 High:3 Medium:2 Low:1 Unknown:0.", Example: "Critical:1 High:3 Medium:2 Low:1 Unknown:0"},
			"vulnerabilityFound.imageName":                {Description: "Overview line, shown as Overview and also used in the event log entry and the mobile push.", Example: "5 image(s) scanned, 2 with fixable vulnerabilities"},
			"vulnerabilityFound.fixedVersion":             {Description: "Fixable count line, shown as Fixable Vulnerabilities when set.", Example: "7 fixable vulnerability record(s)"},
			"vulnerabilityFound.pkgName":                  {Description: "Sample CVE IDs, comma separated (Arcane's scan sends up to five), shown as Sample CVEs when set.", Example: "CVE-2025-1234, CVE-2025-5678"},
			"vulnerabilityFound.installedVersion":         {Description: "Installed package version. Not used in the notification."},
			"pruneReport":                                 {Description: "Payload for kind prune_report: the result of a system prune. Sent as given, even when nothing was pruned."},
			"pruneReport.result":                          {Description: "The prune's result, with the fields of a system prune result. Sizes are bytes, shown in binary units such as 3.6 GiB."},
			"pruneReport.result.spaceReclaimed":           {Description: "Total bytes reclaimed, shown as the total and in the email subject.", Example: 3825205248},
			"pruneReport.result.containerSpaceReclaimed":  {Description: "Bytes reclaimed from containers, shown in the breakdown.", Example: 503316480},
			"pruneReport.result.imageSpaceReclaimed":      {Description: "Bytes reclaimed from images, shown in the breakdown.", Example: 2449473536},
			"pruneReport.result.volumeSpaceReclaimed":     {Description: "Bytes reclaimed from volumes, shown in the breakdown.", Example: 641728512},
			"pruneReport.result.buildCacheSpaceReclaimed": {Description: "Bytes reclaimed from the build cache, shown in the breakdown.", Example: 230162432},
			"pruneReport.result.errors":                   {Description: "Error messages of the prune, each listed under Errors in the message. Any error also makes the ntfy title and the email status read finished with errors, and adds the error count to the email subject."},
			"pruneReport.result.success":                  {Description: "Whether the prune succeeded. Not shown in the notification."},
			"pruneReport.result.containersPruned":         {Description: "IDs of the removed containers. Not listed in the notification."},
			"pruneReport.result.imagesDeleted":            {Description: "IDs of the deleted images. Not listed in the notification."},
			"pruneReport.result.volumesDeleted":           {Description: "Names of the deleted volumes. Not listed in the notification."},
			"pruneReport.result.networksDeleted":          {Description: "IDs of the deleted networks. Not listed in the notification."},
			"pruneReport.result.activityId":               {Description: "ID of the prune's background activity, the activityId that `system.prune_all` returns. Not used in the notification."},
		},
		Example: map[string]any{
			"apiKey": exampleAccessToken, "kind": "auto_heal",
			"autoHeal": map[string]any{"containerName": exampleContainerName, "containerId": exampleContainerID},
		},
		NextSteps: []string{
			"A delivered count of 0 means no enabled provider is subscribed to the event and no mobile push was queued (or a batchImageUpdate had no entry with hasUpdate true): check enabled and config.events with `notification.settings_list`, and for a deployment set deployment_successful or deployment_failed to true with `notification.settings_upsert`.",
			"A message that reads dispatched with errors names the providers that failed while others delivered: send a sample through one with `notification.test` to see its error, or read the Notification failed via entries with `event.list`.",
		},
	},
	ActionSettingsList: {
		Usage: "Lists every saved provider with its id, provider name, enabled flag and config. config.events maps " + eventNames + " to true or false: " + eventDefaults + ". " +
			"The container events come from the Docker events of each environment (a container killed for memory, one that exits with an error on its own, one whose health check starts failing), at most one per container and event every 5 minutes. " +
			"Arcane raises the deployment events when project.deploy with action redeploy, a webhook or a GitOps sync redeploys a project, and when a GitOps sync deploys a swarm stack (the event's project is then the stack's name), the first deployment included. project.deploy with action up and swarm_stack.deploy raise none. metrics_alert also needs the metricsAlertsEnabled setting. " +
			"Settings are manager-wide, not per environment, and only providers saved with notification.settings_upsert are listed. " +
			"Credential fields come back as empty strings: " + credentialFields + ", and a credential stored empty is left out.",
		Aliases:        []string{"notification channels", "alert providers"},
		RelatedActions: []string{ActionSettingsGet, ActionSettingsUpsert, ActionTest, "settings.update", "mobile_push.status"},
		Rendering:      toolutil.RenderHint{Empty: "No notification provider is saved, so Arcane sends notifications only as mobile push, if push is on. Add a provider with `notification.settings_upsert`."},
		Example:        map[string]any{},
		NextSteps: []string{
			"A provider with enabled false, or whose config.events maps an event to false, sends nothing for it, and deployment_successful and deployment_failed send nothing until the map sets them to true: change that with `notification.settings_upsert`, then try it with `notification.test`.",
			"If a subscribed event never arrives, look for its Notification sent via or Notification failed via entry with `event.list`.",
		},
	},
	ActionSettingsGet: {
		Usage:          "Reads one saved provider's settings: id, provider, enabled and config with its events map (" + eventDefaults + "), credential fields blanked as in notification.settings_list. For email, config also holds subjectTemplate and bodyTemplate (since Arcane v3.4.0) when the emails use templates of their own. A provider never saved, or a name that is no provider, fails with 404.",
		RelatedActions: []string{ActionSettingsList, ActionSettingsUpsert, ActionEmailTemplateDefault},
		Params: map[string]toolutil.ParamNote{
			"provider": {Description: "Provider to read: " + providerNames + ", as listed by `notification.settings_list`. A provider never saved fails with 404.", Example: exampleProvider},
		},
		Example:   map[string]any{"provider": exampleProvider},
		NextSteps: []string{"To change it, send the whole config back with `notification.settings_upsert`, the email templates included: the blanked credential fields can stay blank and keep their stored values, unless the host changes."},
	},
	ActionSettingsUpsert: {
		Usage: "Saves one provider's settings, manager-wide: the first save creates them, a later one replaces the stored enabled flag and config. " +
			"config replaces the stored config as a whole, except that a credential field and the host (smtpHost for email), blank or left out, and a left-out events map keep the stored values, " +
			"so read notification.settings_get first and send the full config back. ntfy differs since Arcane v3.5.0: password null clears the stored password (blank still keeps it), and a blank host becomes ntfy.sh, the default, while one left out is kept. " +
			"To clear another stored credential, delete the provider and save it again (email authMode none and the signal auth switch drop theirs). A non-empty credential replaces the stored one, which no action reads back, so every call asks for confirmation. " +
			"For a plain webhook use provider generic with config.webhookUrl (plus method, contentType, titleKey, messageKey, payloadTemplate) and config.events, " +
			"a map of " + eventNames + " to true or false (" + eventDefaults + "). " +
			"To change how emails look (since Arcane v3.4.0), set config.subjectTemplate and config.bodyTemplate of provider email, after trying them with notification.email_template_preview. " +
			"Checked on save, each failing with 400: a generic payloadTemplate must render (to valid JSON for a JSON content type), the email templates must render with sample data, enabled or not (the answer says why one does not), an enabled email needs a valid fromAddress, and each toAddresses entry must be a valid address, " +
			"an enabled telegram chat ID written chat:topic needs a positive topic number, changing the host of email, signal, ntfy, gotify or matrix needs its stored credentials sent again, " +
			"and a field of the wrong type is refused for generic, for email, and for an enabled telegram (the answer names the field, where Arcane older than v3.5.0 fails with 500 and no reason). Everything else (an empty webhookUrl, a wrong token) shows only when a notification is sent, so try it with notification.test. " +
			"Returns the saved settings, credentials blanked.",
		Aliases:        []string{"configure notifications", "add webhook notification"},
		RelatedActions: []string{ActionSettingsGet, ActionTest, ActionSettingsList, ActionSettingsDelete, ActionEmailTemplatePreview, ActionEmailTemplateDefault},
		// Saving over a provider already saved replaces its config, and a
		// credential in it replaces one that every read answers blanked
		// (service.go:452-536 encryptNotificationConfigCredentials at v3.5.0,
		// handler.go:84), as registry.update's token and podman_secret.update's
		// value do (D10). The credentials sit inside config, where no
		// DestructiveWhen condition reaches, and a first save looks the same
		// as a replacement, so every call asks.
		Destructive: new(true),
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "Saving over a provider replaces its stored settings: other config keys left out are dropped (credentials and the host, blank or left out, and a left-out events map keep the stored ones), and a non-empty credential replaces the stored one, which no action can read back. Since Arcane v3.5.0 a blank ntfy host becomes ntfy.sh instead, and a null ntfy password clears the stored one. A provider never saved is created.",
		},
		Params: map[string]toolutil.ParamNote{
			"provider": {Description: "Provider to configure: " + providerNames + ". Another value fails with 400 invalid provider. Each provider has one settings record, so saving a provider again replaces it.", Example: exampleProvider},
			"enabled":  {Description: "Whether the provider sends real notifications. False keeps the settings but sends no real notification, from Arcane's own checks or from `notification.dispatch` (`notification.test` still sends), and skips the email address and telegram checks on save (the email templates are checked either way)."},
			"config": {
				Description: "Provider settings. Keys by provider: discord webhookId, token, username, avatarUrl. " +
					"email smtpHost, smtpPort, smtpUsername, smtpPassword, fromAddress, toAddresses, tlsMode (none, starttls, ssl), authMode (none, auto, plain, login, crammd5), where authMode none drops a stored smtpPassword, and since Arcane v3.4.0 subjectTemplate and bodyTemplate, Go templates of the emails (see `notification.email_template_default`): left out or empty, Arcane's own layout, and leaving them out of a save drops the stored ones. " +
					"telegram botToken, chatIds (a chat ID, or chat:topic with a positive topic number), preview, notification, parseMode, title. " +
					"signal host, port, source, recipients, disableTls, notifySelf, user and password or token (sending a token drops a stored password, a user or password drops a stored token). " +
					"slack token, botName, icon, color, title, channel, threadTs. ntfy host (blank becomes ntfy.sh since Arcane v3.5.0), port, topic, username, password (null clears the stored one since Arcane v3.5.0), title, priority, autoPriority, tags, icon, cache, firebase, disableTls, disableTlsVerification. " +
					"pushover token, user, devices, priority, autoPriority, title. gotify host, port, token, path, priority, autoPriority, title, disableTls, insecureSkipVerify, useHeader. " +
					"In these three autoPriority true (since Arcane v3.5.0) ignores priority and takes it from how serious the event is: information, a warning or an error. " +
					"matrix host, port, rooms, username, password, disableTlsVerification (connects over plain HTTP) and, since Arcane v3.5.0, insecureSkipVerify (HTTPS without checking the certificate, for a self-signed homeserver). googlechat webhookUrl (the full incoming webhook URL, stored as a credential). " +
					"generic webhookUrl (https unless disableTls when it has no scheme), method (default POST), contentType (default application/json), titleKey (default title), messageKey (default message), customHeaders, disableTls, " +
					"successBodyContains (a response whose first 64 KiB lack it counts as a failure), payloadTemplate (a Go template that builds the body from fields such as title, message, environment, environmentId, event and timestamp, refused with 400 when it does not render). " +
					"Every provider also takes events, a map of " + eventNames + " to true or false, where " + eventDefaults + ". " +
					"Credential fields (" + credentialFields + ") are stored encrypted, and sent blank or left out they keep the stored value (since Arcane v3.5.0 password null of ntfy clears it).",
				Example: map[string]any{
					"webhookUrl": exampleWebhookURL, "method": "POST", "contentType": "application/json",
					"titleKey": "title", "messageKey": "message", "events": exampleEvents,
				},
			},
		},
		Example: map[string]any{
			"provider": exampleProvider, "enabled": true,
			"config": map[string]any{
				"webhookUrl": exampleWebhookURL, "method": "POST", "contentType": "application/json",
				"events": exampleEvents,
			},
		},
		NextSteps: []string{"Send a sample through the provider with `notification.test` to check the config before relying on it: its type picks the kind of event, and a warning in the answer says when that event would not send."},
	},
	ActionSettingsDelete: {
		Usage: "Removes one provider's saved settings and its stored credentials, manager-wide, so it sends nothing more and notification.test fails with 400 until it is saved again. " +
			"To pause it without losing the configuration, save it with enabled false through notification.settings_upsert instead. Reports success even when the provider was never saved or the name is no provider.",
		RelatedActions: []string{ActionSettingsList, ActionSettingsUpsert},
		ConfirmNote:    &toolutil.ConfirmNote{Text: "The provider's settings and its stored credentials are deleted, and no action can read the credentials back. Saving it with enabled false pauses it instead."},
		Params: map[string]toolutil.ParamNote{
			"provider": {Description: "Provider whose settings to remove: " + providerNames + ", as listed by `notification.settings_list`. A provider never saved still reports success.", Example: exampleProvider},
		},
		Example:     map[string]any{"provider": exampleProvider},
		NoNextSteps: "The answer is only a confirmation message: the provider's settings and credentials are gone and nothing carries over.",
	},
	// The email templates of Arcane v3.4.0: notification/handler.go:172-189,
	// service.go:1146-1165 and children/templates/helpers.go at v3.4.1
	// (limits, strict rendering, the emailData fields).
	ActionEmailTemplateDefault: {
		Usage: "Returns the subjectTemplate and bodyTemplate Arcane uses for its notification emails when the email provider has none of its own, as a starting point for a custom one. The subject is a Go text/template and the body a Go html/template. Both can use these fields: Subject (Arcane's own subject for the event), Title, Intro (one sentence, empty for some events), Environment (the environment's name), Event (the event's key as in config.events, such as image_update, or test for the simple sample), AppURL (the manager's address) and Rows, the details of the event, each with Label and Value. " +
			"One template serves every event: test Event to treat them differently, and where a template renders empty Arcane's own is used for that part. " +
			"It is the built-in default, not the template in use, which notification.settings_get shows in the email provider's config. On an agent it fails with 400. Needs Arcane v3.4.0 or later.",
		Aliases:        []string{"default notification email"},
		RelatedActions: []string{ActionEmailTemplatePreview, ActionSettingsGet, ActionSettingsUpsert},
		Example:        map[string]any{},
		NextSteps:      []string{"Edit the templates and see the result with `notification.email_template_preview` before saving them."},
	},
	ActionEmailTemplatePreview: {
		Usage: "Renders a custom notification email with sample data and returns its subject and html. It sends and saves nothing, and needs no saved email provider. type picks the sample, as in notification.test, and another value fails with 400. " +
			"A template left out or empty, or one that renders empty for the sample, shows Arcane's default for that part. " +
			"A template that does not parse, uses an unknown field, or is too long (1 KiB for the subject, 64 KiB for the body, 1 MiB once rendered) fails with 400 and the reason, where a real notification would fall back to the default. " +
			"Both are Go templates with the fields notification.email_template_default describes. A save checks them with a metrics alert only, so preview the types that a template treats differently. On an agent it fails with 400. Needs Arcane v3.4.0 or later.",
		Aliases:        []string{"preview notification email"},
		RelatedActions: []string{ActionEmailTemplateDefault, ActionSettingsUpsert, ActionSettingsGet, ActionTest},
		Params: map[string]toolutil.ParamNote{
			"subjectTemplate": {Description: "Go text/template of the subject, at most 1 KiB, rendered on one line. Left out or empty, Arcane's own subject.", Example: "[{{.Environment}}] {{.Title}}"},
			"bodyTemplate":    {Description: "Go html/template of the HTML body, at most 64 KiB, its values escaped. Left out or empty, Arcane's own layout.", Example: "Arcane on {{.Environment}}: <b>{{.Title}}</b><br>{{.Intro}}"},
			"type":            {Description: "Sample whose data fills the templates: " + sampleTypes + ". simple is a short test email whose Event is test.", Example: exampleSampleType},
		},
		Example:   map[string]any{"type": exampleSampleType, "subjectTemplate": "[{{.Environment}}] {{.Title}}"},
		NextSteps: []string{"Save the templates as subjectTemplate and bodyTemplate in the email provider's config with `notification.settings_upsert`, sending the rest of its config too, then try them with `notification.test`."},
	},
	ActionTest: {
		Usage: "Sends a sample notification now through one saved provider (a provider never saved fails with 400, save it with notification.settings_upsert first), " +
			"even when the provider is disabled or not subscribed to the sample's event, and then answers with a warning that real notifications would not send. " +
			"type picks the sample: " + sampleTypes + ", each for the local environment \"0\" with made-up images, containers and projects. " +
			"The deployment samples warn unless config.events sets deployment_successful or deployment_failed to true, since both are off by default. " +
			"For email the sample uses the saved subjectTemplate and bodyTemplate. " +
			"A delivery failure fails with 500 Failed to send test notification and the provider's error (webhook URLs cut to their host). " +
			"Unlike notification.dispatch it writes nothing to the event log and sends no mobile push.",
		Aliases:        []string{"send test notification"},
		RelatedActions: []string{ActionSettingsUpsert, ActionSettingsGet, ActionEmailTemplatePreview, ActionDispatch},
		Params: map[string]toolutil.ParamNote{
			"provider": {Description: "Provider to send the sample through: " + providerNames + ", saved first with `notification.settings_upsert` (a provider never saved fails with 400).", Example: exampleProvider},
			"type": {
				Description: "Sample to send: simple (the default, also for an empty value: an image update of test/image:latest, or a test email for email), image-update, batch-image-update (three images), vulnerability-found, prune-report, auto-heal (container test-container) and, since Arcane v3.4.0, metrics-alert (CPU at 94.2%), container-event (test-container exited with code 1), deployment-successful or deployment-failed (project test-project). Another value fails with 400. " +
					"The warning checks the event the sample stands for (both image samples check image_update, container-event checks container_died, simple checks that any event is subscribed).",
				Example: "vulnerability-found",
			},
		},
		Example:   map[string]any{"provider": exampleProvider, "type": exampleSampleType},
		NextSteps: []string{"A warning in the answer means real notifications of that kind will not send: enable the provider, or the event in config.events, with `notification.settings_upsert`."},
	},
}

// Specs returns the notification domain's catalog actions.
func Specs() []toolutil.ActionSpec {
	return overlay.MustApply(generatedSpecs())
}
