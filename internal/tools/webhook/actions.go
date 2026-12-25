// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package webhook

import (
	"net/http"
	"net/url"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// Sources cited are Arcane v3.2.1's backend/internal/webhook (module.go,
// handler.go, service.go, model.go), types/webhook.go,
// backend/internal/bootstrap/manager_bootstrap.go:205-209 (the trigger's
// rate limit), backend/internal/middleware/ratelimit.go:158-201,
// backend/internal/middleware/environment.go:359-364 (webhook routes are
// served by the manager for every environment, never proxied to an
// agent), backend/pkg/handlerutil/handlerutil.go:77-91 and
// backend/pkg/pagination (list paging, search and sort),
// backend/internal/updater/service.go:265 and :738-800 (the image updates
// a webhook runs) and backend/internal/project/children/transfer/
// service.go:378-383 and :1019-1040 (a moved project takes its webhooks).
// The list route is also an environment aggregate (module.go:104,
// handler.go:90-96), which this server does not offer: it refuses a comma
// in environmentId (toolutil.EnvironmentIDError).

// TriggerInput is the input of webhook.trigger.
type TriggerInput struct {
	Token string `json:"token" jsonschema:"The webhook's secret token, shown once when the webhook is created (webhook.create)."`
}

// Example values the examples share, with the shapes Arcane v3.2.1 issues
// (backend/internal/webhook): webhook and project IDs are random version 4
// UUIDs (database.BaseModel, uuid.New), environment "0" is the local
// manager, and a token is arc_wh_ followed by the hex of an AES-GCM
// ciphertext of 32 random bytes in hex, 184 hexadecimal characters
// (generateWebhookToken and webhookTokenHexLen, service.go:100-106 and
// :300-319). The token was made at random for this example and was never
// stored anywhere.
//
//nolint:gosec // G101: example values, not credentials
const (
	exampleEnvironmentID = "0"
	exampleWebhookID     = "236857fa-16a0-4689-9580-cab7cef2364d"
	exampleProjectID     = "27957a06-a9bd-4176-a442-ab139cfd06e7"
	exampleRepositoryID  = "b1f64c0e-83d5-4b7a-9e26-5c0a7d41f3e8"
	exampleWebhookName   = "Redeploy acme-web on push"
	exampleToken         = "arc_wh_5ae4e68b6deee707535ec236db062ffbeedf45e47f692a4eff5d2f30b08df98040060c46edb1fce86123c1da759180f3579f877a2500d7ff774a0665dc88225ab22a1785c91d48035ca37c5c6e0eba407c5ab9a074fdc0cca9293e56"
)

// webhookIDNote describes the webhookId of webhook.update and webhook.delete:
// both look the webhook up by ID and environment together
// (service.go:665-677 GetWebhookByID and :750-759 in UpdateWebhook), so
// another environment's webhook is a 404.
const webhookIDNote = "ID of the webhook, the id of an item of `webhook.list` called with the same environmentId. Arcane looks it up within that environment only, so an unknown ID or another environment's webhook answers 404 webhook not found."

// actionPermissionsNote is the permission each action needs on top of the
// route's own (webhookActionPermissions, service.go:209-233 at v3.4.1,
// checked by authorizeWebhookAction at :371-386 and authorizeTargets,
// targets.go:109-182, with authz.GitOpsSyncModeConditions).
const actionPermissionsNote = "image-updates:apply for a container update or an updater run, image-updates:check and image-updates:apply for a project update, containers:start, containers:stop, containers:restart or containers:redeploy, projects:deploy for a project up or redeploy, projects:down, projects:restart, gitops:sync, variables:providers:refresh globally for a provider refresh, and for a GitOps sync in backup or bidirectional mode also gitops:backup or gitops:bidirectional"

// ignoredOnUpdate opens the notes on the fields webhook.update offers but
// Arcane ignores: UpdateWebhook writes enabled and the targets only
// (service.go:655-724 at v3.4.1).
const ignoredOnUpdate = "Ignored on update: the webhook keeps the "

// Notes on the target fields of Arcane v3.4.0 (#5389), which webhook.create
// and webhook.update share: normalizeTargets and listTargets, webhook/
// targets.go:24-96 and :184-216, and runTarget, workflow.go:101-155, at
// v3.4.1.
const (
	targetModeNote   = "Which projects or GitOps syncs the webhook acts on, for targetType project or gitops only: selected (the ones targetId or resourceIds name), all (every one the environment has when it fires, later ones included) or repository (targetType gitops only, every sync of the Git repository in repositoryId). all and repository take no targetId or resourceIds, and need confirm=true. Since Arcane v3.4.0."
	resourceIDsNote  = "With targetMode selected, the IDs of several targets, from `project.list` or `gitops.list` of the same environment. For one target, targetId is enough (both together only when they name the same one). Project IDs are not checked, so an unknown one fails at each trigger, while an unknown GitOps sync is refused. Since Arcane v3.4.0."
	gitOpsOnlyNote   = " Only for targetType gitops (400 for another type). Since Arcane v3.4.0."
	repositoryNote   = "ID of a Git repository, from `git_repository.list`: required with targetMode repository and refused with any other. An unknown one fails with 404 git repository not found."
	branchNote       = "Run only the syncs that follow this branch, matched exactly, the others end as skipped."
	skipDisabledNote = "true skips the syncs whose automatic sync (autoSync) or whose Git repository is off."
	changedFilesNote = "true skips a sync when the new commits changed none of the files it manages, so a push to one stack does not redeploy the others."
	targetScopeError = "400 invalid webhook target mode, resource IDs or GitOps filters"
)

// manyTargets is the condition webhook.create and webhook.update ask under:
// a webhook that reaches every project or sync of an environment or a
// repository (D10). Left out, create uses selected
// and update keeps the stored mode.
var manyTargets = toolutil.DestructiveCondition{
	Param: "targetMode", Values: []any{"all", "repository"}, Default: "selected",
}

// otherRepository is webhook.update's second condition: without targetMode,
// repositoryId fits only a webhook stored in repository mode
// (normalizeTargets) and points its token at every sync of another
// repository, which nobody confirmed. Dropping a filter (branch empty,
// skipDisabled or changedFilesOnly false) does not ask: it stays within the
// syncs the mode's own confirmation named.
var otherRepository = toolutil.DestructiveCondition{Param: "repositoryId", Present: true}

// manyTargetsNote is what those calls are asked to confirm.
const manyTargetsNote = "Every POST of the token then runs the action on all the projects or GitOps syncs of the environment, or all the syncs of the repository, ones added later included: a project down removes the containers of every project, a redeploy recreates them, and a sync can redeploy the project of each. Whoever holds the token needs no other credential."

// overlay refines the generated declarations of the webhook domain.
var overlay = toolutil.Overlay{
	ActionCreate: {
		// handler.go CreateWebhook and service.go:388-481 at v3.4.1. The
		// checks run in this order: name, target and action types
		// (resolveWebhookActionType, :344-369), the targets
		// (normalizeTargets), their permissions and existence
		// (authorizeTargets, targets.go:109-160: 404 for an unknown
		// repository or sync), a provider (:421-428), a local container
		// (:432-437). The webhook is always created enabled.
		Description: "Create an inbound webhook that runs one configured action when its token is posted: update, start, stop, restart or redeploy a container, update, bring up, bring down, restart or redeploy projects, run the environment's updater, run GitOps syncs, or refresh a variable provider. The token is only returned once.",
		Usage: "name and targetType are needed (a missing name fails with 400, a blank one with 422, no targetType with 400 invalid target type), and actionType must be one targetType takes: container (update, start, stop, restart, redeploy, targetId a container name or ID from container.list, which on the local environment must exist now, else 400 target container not found), project (update, up, down, restart, redeploy, targetId a project id from project.list), gitops (sync, targetId a sync id from gitops.list, an unknown one fails), updater (run, the whole environment, no targetId) and provider (refresh, targetId a provider id from variable.provider_list, local environment only). Left out, actionType is update for a container or project, run for the updater, sync for GitOps and refresh for a provider. Any other pair fails with 400 invalid action type for target type, and a webhook without its target with 400. " +
			"Since Arcane v3.4.0 a project or gitops webhook can have many targets: resourceIds names several, and targetMode all or repository takes every one there is when it fires, which needs confirm=true. branch, skipDisabled and changedFilesOnly narrow a gitops webhook. A combination that does not fit fails with " + targetScopeError + ". targetMode all includes the archived projects: up, down, restart and redeploy fail for them, while update runs on the containers an archived project still has and fails when it has none. Name the projects in resourceIds to leave them out. " +
			// TriggerByToken and authorizeExecution (service.go:789-792 and
			// targets.go:155-188) and RoleService.ResolveExecutionPermissions
			// (role/service.go:757), at v3.5.0.
			"A webhook belongs to the user or API key that creates it and runs with its current permissions, so it stops working when that API key is deleted or expires, when that user is deleted or disabled, or when the owner loses the permission of the action, although webhook.trigger still answers accepted: create a long-lived one with a key that lasts. " +
			"Besides webhooks:create, the caller needs for every target the permission of the action itself: " + actionPermissionsNote + ", else 403 you do not have permission to run this webhook action. " +
			"The webhook is created enabled, whatever enabled says, and Arcane records a webhook.create event. The result holds id and the full token (arc_wh_...), returned only this once: store it for webhook.trigger, since webhook.list shows just tokenPrefix. Webhooks of every environment, remote ones included, are stored on the manager and fired through it, and a remote environment's action is forwarded to its agent when the webhook fires.",
		Aliases:         []string{"deploy hook", "create CI webhook", "redeploy on push"},
		RelatedActions:  []string{ActionTrigger, ActionList, "container.list", "project.list", "gitops.list", "variable.provider_list"},
		Destructive:     new(true),
		DestructiveWhen: []toolutil.DestructiveCondition{manyTargets},
		ConfirmNote:     &toolutil.ConfirmNote{Text: manyTargetsNote},
		Params: map[string]toolutil.ParamNote{
			"name": {Description: "Label of the webhook, 1 to 255 characters, shown in `webhook.list` and in the titles of the events it records (Webhook triggered: followed by the name). Needed: left out, Arcane answers 400, and only spaces 422 body.name: expected length >= 1. Arcane trims surrounding spaces, and names need not be unique.", Example: exampleWebhookName},
			"targetType": {
				Description: "What the webhook acts on: container, project, gitops (GitOps syncs), updater (the whole environment's pending image updates) or provider (a variable provider, since Arcane v3.4.0). Needed: left out, it answers 400 invalid target type.",
				Example:     "project",
			},
			"actionType": {Description: "What a trigger runs, valid only with its targetType. container takes update (pulls the container's image and recreates it when the image changed, as `updater.container_update` does, even when it is kept out of automatic updates), start, stop, restart or redeploy. project takes update (since Arcane v3.2.0 it checks the project's images first and updates only the services that have a newer one, opt-outs ignored), up, down, restart or redeploy. updater takes run (applies the environment's pending image updates found by earlier checks, honoring the auto-update opt-outs, as `updater.run` with automatic=true does), gitops takes sync (as `gitops.sync`) and provider takes refresh (as `variable.provider_refresh`). Left out, update for a container or project, run for the updater, sync for GitOps and refresh for a provider. Any other pair fails with 400 invalid action type for target type. The caller must also hold the permission the action itself needs (" + actionPermissionsNote + "), else 403."},
			"targetId": {
				Description: "What the webhook acts on, as targetType says. For container, a container name or ID from `container.list`: on the local environment it must exist now (else 400 target container not found), its name is stored and tried first at every trigger, so the webhook keeps working after the container is recreated under the same name, and each trigger stores the container's current full ID here. On a remote environment it is stored as given and looked up only when triggered, so pass the name there. For project, the id of a project from `project.list` of the same environment, which Arcane does not check at creation, so a wrong one shows up only as a failed trigger. A webhook of this one project follows it when `project.transfer` moves it to another environment, one with several resourceIds does not. For gitops, the id of a GitOps sync from `gitops.list` of the same environment. For provider, the id of a provider from `variable.provider_list`, with environmentId 0. For updater the value is ignored and stored empty, so leave it out, as with targetMode all or repository.",
				Example:     exampleProjectID,
			},
			"enabled":          {Description: "Ignored on create: a new webhook is always enabled. Use `webhook.update` with enabled false to pause it after creating it."},
			"targetMode":       {Description: targetModeNote + " Defaults to selected.", Example: "selected"},
			"resourceIds":      {Description: resourceIDsNote, Example: []any{exampleProjectID}},
			"repositoryId":     {Description: repositoryNote + gitOpsOnlyNote, Example: exampleRepositoryID},
			"branch":           {Description: branchNote + gitOpsOnlyNote, Example: "main"},
			"skipDisabled":     {Description: skipDisabledNote + gitOpsOnlyNote},
			"changedFilesOnly": {Description: changedFilesNote + gitOpsOnlyNote},
		},
		Example:   map[string]any{"name": exampleWebhookName, "targetType": "project", "actionType": "redeploy", "targetId": exampleProjectID},
		Rendering: toolutil.RenderHint{KeyFields: []string{"id", "token", "name", "targetType", "actionType", "targetId"}},
		NextSteps: []string{"Store the token field now, it is never shown again: an external system (a CI job, a Git host's push hook) fires the webhook with an HTTP POST to /api/webhooks/trigger/ followed by the token, with no other credential, and `webhook.trigger` does the same from here. If it is lost, delete the webhook with `webhook.delete` and create a new one."},
	},
	ActionList: {
		// handler.go:87-110, service.go:565-663 and the pagination
		// config at :108-180: search matches id, name, targetName,
		// targetType, actionType and tokenPrefix, case-insensitive
		// (pagination/search.go:16-27), an unknown sort falls back to
		// createdAt (pagination/sort.go:26-45), limit 0 or -1 lists all
		// (handlerutil.go:77-81, pagination.go:24-27).
		Usage:          "Source of every webhookId: returns a page of the environment's webhooks (newest first, 20 per page since Arcane v3.2.0) with id, name, targetType, actionType, targetId, targetName (the name of the container, project, sync or provider, or Environment updater), the targetMode, resourceIds, repositoryId and filters of a project or gitops webhook, environmentId, enabled, createdAt, lastTriggeredAt and tokenPrefix, plus pagination. The full token is never listed: tokenPrefix is arc_wh_ and its next 8 characters, enough to tell which webhook a token belongs to. A webhook of several targets, or of all of them, has no targetId or targetName: read its targetMode and resourceIds. If a token was lost, delete the webhook and create a new one. Webhooks are kept per environment, so list each environmentId apart.",
		Aliases:        []string{"list deploy hooks"},
		RelatedActions: []string{ActionCreate, ActionUpdate, ActionDelete, "activity.list", "event.list"},
		Params: map[string]toolutil.ParamNote{
			"search": {Description: "Text matched, case-insensitive, as a substring of the id, name, targetName, targetType, actionType or tokenPrefix of each webhook. Empty lists every webhook.", Example: "acme-web"},
			"sort":   {Description: "Field to sort by: createdAt (the default), name, enabled, tokenPrefix, targetType, actionType, targetName or lastTriggeredAt. Any other value sorts by createdAt.", Example: "lastTriggeredAt"},
			"order":  {Description: "Sort direction: desc (the default) or asc. Any value other than desc sorts ascending.", Example: "asc"},
			"limit":  {Description: "Webhooks per page, 20 when left out. 0 or -1 returns every webhook on one page.", Example: 50},
		},
		Example:   map[string]any{"environmentId": exampleEnvironmentID},
		Rendering: toolutil.RenderHint{Columns: []string{"id", "name", "targetType", "actionType", "targetName", "enabled", "lastTriggeredAt", "tokenPrefix"}, Empty: "No webhooks match. If search was set, drop it to widen the list. Webhooks are kept per environment, so one made for another environmentId is listed only there."},
		NextSteps: []string{
			"Pass an item's id as webhookId to `webhook.update` to enable or disable it, or to `webhook.delete` to remove it.",
			"lastTriggeredAt is set when a trigger is accepted, before its action runs, so it does not mean the action succeeded: the outcome of a project or gitops webhook is its newest job_run activity in `activity.list`, and that of any other a webhook.trigger event in `event.list`.",
		},
	},
	ActionUpdate: {
		// handler.go UpdateWebhook and service.go:655-724 at v3.4.1:
		// enabled and the target fields keep their value when they are not
		// sent, a new targetMode starts the IDs and the repository over, a
		// change of target makes the caller the owner whose rights a
		// trigger runs with (:693-695), and a webhook.update event is
		// recorded whatever changed.
		Description: "Enable or disable a webhook, or change which projects or GitOps syncs it acts on. Its name, target type and action stay as created.",
		Usage: "Turns a webhook (webhookId from webhook.list) on or off with enabled and, since Arcane v3.4.0, changes the targets of a project or gitops webhook: targetId or resourceIds, targetMode, repositoryId, branch, skipDisabled and changedFilesOnly. Fields left out keep their value, but a new targetMode starts targetId, resourceIds and repositoryId over, so send the ones it needs in the same call. On a webhook of another type any target field fails with " + targetScopeError + ". name, targetType and actionType are accepted but ignored, so delete the webhook and create a new one to change them. targetMode all or repository, or any repositoryId, needs confirm=true, because the token then reaches every project or sync of the environment or of that repository: a webhook already in repository mode takes a new repositoryId without targetMode. " +
			"Whoever changes the targets becomes the webhook's owner: its triggers then run with that user's, or that API key's, permissions, and fail once that key is deleted or expires. Sending the targets a webhook already has takes it over too, which repairs one whose owner is gone, while enabled alone changes no owner. A container, updater or provider webhook, which runs with its creator's permissions too, takes no targets here, so one whose creator's key or user is gone has to be deleted and created again. Enabling a webhook checks its targets again, so one whose GitOps sync was deleted fails with 404, or with 500 load remote sync when it names that single sync of a remote environment, and disabling it does not. A disabled webhook keeps its token, and webhook.trigger answers 403 webhook is disabled until it is enabled again. Besides webhooks:update, the caller needs the permission of the webhook's own action on its targets, as for webhook.create, else 403. Arcane records a webhook.update event and answers only success, with no data.",
		Aliases:         []string{"disable webhook", "enable webhook", "pause webhook", "retarget webhook"},
		RelatedActions:  []string{ActionList, ActionTrigger, ActionDelete, "project.list", "gitops.list"},
		Destructive:     new(true),
		DestructiveWhen: []toolutil.DestructiveCondition{manyTargets, otherRepository},
		ConfirmNote:     &toolutil.ConfirmNote{Text: manyTargetsNote},
		Params: map[string]toolutil.ParamNote{
			"webhookId":        {Description: webhookIDNote, Example: exampleWebhookID},
			"enabled":          {Description: "true lets the token fire again, false makes every trigger answer 403 webhook is disabled while the token and settings are kept. Left out, the state does not change.", Example: false},
			"name":             {Description: ignoredOnUpdate + "name it was created with in `webhook.create`."},
			"targetType":       {Description: ignoredOnUpdate + "targetType it was created with in `webhook.create`."},
			"actionType":       {Description: ignoredOnUpdate + "actionType it was created with in `webhook.create`."},
			"targetId":         {Description: "New single target of a project or gitops webhook, as in `webhook.create`, replacing the current ones. Send targetMode selected with it when the webhook's mode is all or repository. Refused with 400 for a webhook of another type.", Example: exampleProjectID},
			"targetMode":       {Description: targetModeNote + " Left out, the mode stays.", Example: "selected"},
			"resourceIds":      {Description: resourceIDsNote + " Replaces the current targets.", Example: []any{exampleProjectID}},
			"repositoryId":     {Description: repositoryNote + " On a webhook already in repository mode it is enough alone, and moves the token to every sync of the new repository. Needs confirm=true." + gitOpsOnlyNote, Example: exampleRepositoryID},
			"branch":           {Description: branchNote + " An empty string drops the filter." + gitOpsOnlyNote, Example: "main"},
			"skipDisabled":     {Description: skipDisabledNote + gitOpsOnlyNote},
			"changedFilesOnly": {Description: changedFilesNote + gitOpsOnlyNote},
		},
		Example:   map[string]any{"webhookId": exampleWebhookID, "enabled": false},
		NextSteps: []string{"The answer is only success, with no data: after a change of targets, check the webhook's targetMode, resourceIds and repositoryId with `webhook.list`."},
	},
	ActionDelete: {
		// handler.go:168-181 and service.go:704-740: the token hash is
		// dropped from the trigger's known set at once (:722-724) and a
		// webhook.delete event is recorded (:726-737). A trigger already
		// accepted runs on in its own goroutine (:828-847).
		Usage:          "webhookId from webhook.list. Removes the webhook permanently: its token stops working at once (webhook.trigger then answers 404) and Arcane records a webhook.delete event. A trigger already accepted still runs its action. Use webhook.update with enabled=false to pause it instead. An unknown ID or another environment's webhook answers 404.",
		Aliases:        []string{"remove webhook", "revoke webhook token"},
		RelatedActions: []string{ActionList, ActionUpdate},
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "The token stops working at once: every CI job or Git hook that still posts it gets 404, and a new webhook comes with a new token that each caller has to be given.",
		},
		Params: map[string]toolutil.ParamNote{
			"webhookId": {Description: webhookIDNote, Example: exampleWebhookID},
		},
		Example:     map[string]any{"webhookId": exampleWebhookID},
		NoNextSteps: "The answer is only a confirmation: the webhook and its token are gone and nothing carries over.",
	},
	ActionTrigger: {
		// handler.go:61-85 and service.go:790-850: 202 accepted with the
		// action run in the background (:828-847), 404 for a malformed
		// (:321-328) or unknown token (:812-814), 403 when disabled
		// (:815-817). The action itself: executeWebhookAction at :858-877,
		// forwarded to a remote environment's agent at :879-966,
		// activities at :218-283 and :988-1034 (since v3.2.1, #5049),
		// failed checks and blocked items at :1235-1255, events at
		// :1226-1233 and :1257-1280 (lines at v3.2.1). At v3.4.1 a project
		// or gitops webhook runs as a workflow instead (workflow.go: the
		// owner's permissions at :123-134, the skips at :135-137, no retry
		// of the action on a remote environment at :141-143, the outcome at
		// :147-200), whose failed steps are retried only when transient
		// (scheduler/flow), and projectWebhookActivities is gone: a project
		// action has an activity of its own only on a remote environment,
		// from the agent's handler (project/handler.go:349-385, :951-990).
		// Since v3.4.2 a remote project up or redeploy reads the agent's
		// NDJSON deploy stream (webhook/service.go:884, :935-938, :953-963,
		// pkg/activity/handler.go:167-186), where v3.4.1 decoded it as one
		// document and failed with failed to decode response body.
		// Destructive on every call: the stored
		// action (a project down, a redeploy, an image update, an updater
		// run, a GitOps sync) is not in the arguments, so no condition can
		// tell a harmless restart from a down.
		Title:       "Trigger a webhook",
		Description: "Fire a webhook by its token, running the action it is configured for (redeploy a project, update a container, run a GitOps sync...). This is the public endpoint external systems call, and it needs no credential besides the token",
		Usage: "token is the full arc_wh_... value returned once by webhook.create (webhook.list only shows tokenPrefix), sent without this server's API key. Returns status accepted at once and runs the action in the background, so a failure of the action never shows in this answer. A disabled webhook fails with 403 webhook is disabled, an unknown, deleted or malformed token with 404. " +
			"Since Arcane v3.4.0 a project or gitops webhook, with one target or many, runs as a job_run activity of the webhook (activity.list, resourceName the webhook's name). Its latestMessage counts the targets (2 succeeded, 1 failed, 0 skipped) and its messages give each target's id with succeeded, skipped or failed and the reason, the refused ones included. Its status is failed when any target failed, though the others ran, and success when all were skipped. Targets run 4 at a time and the whole run ends after an hour. A target that failed because something was unavailable or timed out is tried again, up to 3 attempts in all. Any other failure is final, and so is a failure of the action itself on a remote environment. " +
			"The targets run with the permissions of the user or API key that created the webhook or last changed its targets: once that API key is deleted or expires, that user is deleted or disabled, or the owner loses the permission of the action, the targets fail, until someone sets them again with webhook.update. " +
			"A container, updater or provider webhook runs with its creator's permissions too. When they no longer allow it, for the same reasons, the action does not run, and that shows only as a webhook.trigger event with severity error in event.list: webhook.update cannot repair such a webhook, so delete it and create it again with a key that lasts. " +
			"Each attempt of the action on a target records an event (event.list, type webhook.trigger): Webhook triggered: and the name on success, Webhook trigger failed: and the name with the error in its description otherwise, an image update also counting as failed when an image check failed or an update failed or was blocked. A target of a project or gitops webhook that was skipped (branch, skipDisabled, changedFilesOnly), was refused for its owner's permissions or is a GitOps sync that no longer exists records no event. " +
			"On the local environment a container start, stop, restart or redeploy run by a webhook is also recorded as an activity of its own started by System (since Arcane v3.2.1), while a project up, down, restart or redeploy leaves only the job_run. A remote environment's action is forwarded to its agent, which records any of these, project ones included, as an activity of that environment started by agent (container_restart, project_deploy for an up, project_redeploy and so on). An image update is an auto_update activity on both, as any update is. Since Arcane v3.4.2 a project up or redeploy of a remote environment reads the agent's deploy stream: the target succeeds when the agent's deploy did and fails with the agent's own error, such as project up failed: project is archived (before v3.4.2 it is reported as failed with failed to decode response body even when it worked, and only that project_deploy or project_redeploy activity of the agent tells). Needs confirm=true, because the action stored with the webhook may remove or recreate containers.",
		Aliases:        []string{"fire webhook", "call deploy hook"},
		RelatedActions: []string{ActionCreate, ActionList, "event.list", "activity.list", "activity.get", "project.runtime"},
		Destructive:    new(true),
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "The webhook runs the action it was created with, which this call does not show: a project down removes its containers, a redeploy or image update recreates containers, an updater run applies every pending image update of the environment and a GitOps sync can redeploy its project. It can act on every project or sync of the environment at once. webhook.list shows the actionType, targetType, targetMode and targetName of each webhook, and its tokenPrefix (arc_wh_ and the next 8 characters) tells which one this token fires.",
		},
		Params: map[string]toolutil.ParamNote{
			"token": {
				Description: "The full token, arc_wh_ followed by 184 hexadecimal characters, from the token field of the answer of `webhook.create`, the only place it is shown (`webhook.list` gives just tokenPrefix, its first 8 characters after arc_wh_). It must match exactly: letter case and surrounding spaces count, and a malformed or unknown token answers 404. A known token may fire 60 times a minute in bursts of up to 10, and unknown tokens from one address share the same limit, beyond which Arcane answers 429.",
				Example:     exampleToken,
			},
		},
		Example: map[string]any{"token": exampleToken},
		NextSteps: []string{
			"The answer only says the trigger was accepted: the action runs in the background and can take minutes. For a project or gitops webhook (since Arcane v3.4.0), find its newest job_run activity with `activity.list` (type job_run, search set to the webhook's name, the environmentId the webhook belongs to) and, once its status is success or failed, read it with `activity.get`: its messages hold the final status of each target, where a webhook.trigger event can be a failure that a later attempt fixed.",
			"For a container, updater or provider webhook, or any on an older Arcane, read the webhook.trigger event, written when the action ends, with `event.list` (type webhook.trigger, search set to the webhook's name, sort timestamp, order desc) and trust only an event newer than this call: a failed run has severity error and the reason in its description.",
		},
		Mutating:    new(true),
		InputSchema: toolutil.SchemaFor[TriggerInput](),
		Handler: toolutil.RequestHandler(func(_ *toolutil.Deps, args map[string]any) (arcane.Request, error) {
			in, err := toolutil.DecodeArgs[TriggerInput](args)
			if err != nil {
				return arcane.Request{}, err
			}
			return arcane.Request{Method: http.MethodPost, Path: "/webhooks/trigger/" + url.PathEscape(in.Token), Anonymous: true}, nil
		}),
	},
}

// Specs returns the webhook domain's catalog actions.
func Specs() []toolutil.ActionSpec {
	return overlay.MustApply(generatedSpecs())
}
