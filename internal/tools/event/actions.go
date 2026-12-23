// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package event

import (
	"strings"

	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// Example values the examples share, shaped as Arcane v3.2.1 makes them and
// none of a real instance: event IDs are random version 4 UUIDs
// (database.BaseModel.BeforeCreate, backend/internal/database/model.go:29,
// Go's uuid.New), and so are remote environment IDs
// (EnvironmentService.CreateEnvironment, environment/service.go:428), the
// local one being "0".
const (
	exampleEventID       = "3f6c2b9e-8d41-4a7f-b2e5-91c0d7a4e6f8"
	exampleEnvironmentID = "b7e1d4a2-5c39-4f86-9a0b-2d6e8c1f4a73"
)

// Notes the two list actions share: both run the same filters, sorting and
// paging (paginateEvents in backend/internal/event/service.go:476-524,
// PaginateAndSortDB in backend/pkg/pagination/reflect.go:15-62, the
// sortable tags of event/model.go:13-29 and database/model.go:15).
const (
	severityNote = "Severity to keep: info, success, warning or error, matched exactly in lower case. Several separated by commas match any of them. Any other value matches no event, it is not refused."
	typeNote     = "Event type to keep. A value with a dot (container.start, git.sync.error) matches that exact type, one without (container, image, project, git, user, environment) every type that starts with it and a dot. Several separated by commas match any of them. A partial path with a dot such as volume.backup is taken as an exact type and matches nothing."
	searchNote   = "Text matched as a substring of each event's title, description, resourceName or username (not resourceId), without regard to letter case on Arcane's default SQLite database. Container events carry the container's name as resourceName, so a container name finds them."
	sortNote     = "Event field to sort by: timestamp, createdAt, type, severity, title, resourceType, resourceId, resourceName, userId or username. Left out or any other value (id, environmentId and description included), events come in event id order, which is random, and ties on the sort field are broken the same way."
	orderNote    = "Sort direction for sort, lower case: asc (the default) or desc. Any other value, DESC included, is taken as asc."
	limitNote    = "Events per page: 20 when left out, 0 or below -1, values over 100 are cut to 100, and -1 returns every matching event (start is then ignored)."
	totalNote    = "true counts the matching events: pagination.totalItems and totalPages are then exact. Left out or false they are -1, and pagination.hasNextPage says whether another page follows. With limit -1 the counts are always exact."
)

// environmentFilterNote describes the environmentId query Arcane v3.3.0
// (#5313) added to event.list, event.stats and event.delete_all. Arcane
// reads it with pagination.ApplyFilter (pkg/pagination/db_utils.go at
// v3.3.1): one ID matches environment_id exactly, and a comma makes it a
// list. Every call of this server names one environment, so the comma is
// refused before the call (EnvironmentIDError, D59) and
// the document's "(comma-separated)" is not repeated. Events tied to no
// environment (environment_id NULL, a user login) match no filter, "0"
// included. An Arcane older than v3.3.0 ignores the query.
const environmentFilterNote = "Only the events of this one environment, from `environment.list`: 0 for the Docker host Arcane itself runs on, a UUID for each remote one. A list is refused before the call: call once per environment. Events tied to no environment, such as user logins, match no filter, 0 included. Arcane v3.3.0 and later: an older Arcane ignores it and covers every event."

// listNextStep follows an event to the object it reports on.
const listNextStep = "To look into the object an event reports on, while it still exists, pass the event's environmentId with its resourceId as containerId to `container.get` (resourceType container, or `container.logs` after a die or oom event) or as projectId to `project.get` (resourceType project)."

// listParams are the parameter notes event.list and
// event.list_by_environment share.
func listParams() map[string]toolutil.ParamNote {
	return map[string]toolutil.ParamNote{
		"severity":     {Description: severityNote, Example: "error,warning"},
		"type":         {Description: typeNote, Example: "container"},
		"search":       {Description: searchNote, Example: "nginx"},
		"sort":         {Description: sortNote, Example: "timestamp"},
		"order":        {Description: orderNote, Example: "desc"},
		"limit":        {Description: limitNote, Example: 50},
		"includeTotal": {Description: totalNote, Example: true},
	}
}

// overlay refines the generated declarations of the event domain: discovery
// hints, narrative, and handlers for actions with behavior of their own.
var overlay = toolutil.Overlay{
	ActionList: {
		Usage:          "Arcane's event log across all environments. It holds what Arcane did (container started, image pulled, project deployed, user logged in, webhook triggered, agent connected...) and what each Docker daemon reported by itself (titles such as Docker container die: <name>, metadata.source docker, including container die, oom, kill and unhealthy), with a remote environment's own events forwarded by its agent. Each event has id, type, severity (info, success, warning, error), title, description, resourceType, resourceId, resourceName, userId, username, environmentId, metadata and timestamp. The event-cleanup job (every 6 hours unless the eventCleanupInterval setting says otherwise) deletes events older than 36 hours, so this is recent history only. Filter with severity and type (each comma-separated for several), with search (one text matched as a substring) and, since Arcane v3.3.0, with environmentId (one environment). Pass sort=timestamp with order=desc for newest first, since without a valid sort field the order is by random event ID. Paginate with start and limit (20 by default, at most 100, -1 for all). pagination.totalItems is -1 unless includeTotal is true. event.list_by_environment reads one environment on any Arcane v3 release, and activity.list one environment's background tasks and their progress.",
		Aliases:        []string{"audit log", "event history", "docker events"},
		RelatedActions: []string{ActionListByEnvironment, ActionListRecent, ActionStats, ActionDelete, ActionDeleteAll, "activity.list"},
		Params: func() map[string]toolutil.ParamNote {
			p := listParams()
			p["environmentId"] = toolutil.ParamNote{Description: environmentFilterNote, Example: exampleEnvironmentID}
			return p
		}(),
		Example:   map[string]any{"severity": "error,warning", "sort": "timestamp", "order": "desc", "limit": 50},
		NextSteps: []string{listNextStep},
	},
	ActionListRecent: {
		Usage:          "The most recent events of one environment (environmentId defaults to the configured environment), from the event log of the Arcane this server talks to, also for a remote environment. Without type it returns the latest limit events, newest first. With type it runs one query per filter, in the order given, and returns up to limit events of each, newest first within each filter, one filter after another: the answer is not sorted as a whole, and an event two filters match comes twice. There is no paging, sorting or search (use event.list_by_environment for those). Events tied to no environment, such as user logins, never appear, and an unknown environmentId answers an empty list.",
		Aliases:        []string{"recent events", "latest events of environment"},
		RelatedActions: []string{ActionListByEnvironment, ActionList, ActionWaitChanges, "activity.list"},
		Params: map[string]toolutil.ParamNote{
			"type":  {Description: "Type filters, one query each: an exact type with a dot (container.start), a category without one (container, image, project), or several of either separated by commas inside one filter, which then match any of them. Each filter brings its own latest limit events.", Example: []any{"container", "image.pull,image.delete"}},
			"limit": {Description: "How many events to return per type filter (or in all, without type): 20 when left out, 0 or below -1, at most 100, and -1 returns every matching event.", Example: 10},
		},
		Example:   map[string]any{"type": []any{"container"}, "limit": 10},
		NextSteps: []string{"For paging, sorting or a search over the same events use `event.list_by_environment`."},
		// The generic executor sends each type filter as its own type query
		// value: Arcane reads the parameter exploded
		// (ListRecentEnvironmentEventsInput, event/handler.go:52, query
		// "type,explode"), one query per value (service.go:441-455), and
		// the document says explode true.
	},
	ActionListByEnvironment: {
		Usage:          "Same filters, sorting, pagination and result as event.list, but only events whose environmentId matches: on a remote environment, those its agent forwarded (its daemon's events and what Arcane did there) and the manager's own events about it (agent connected, disconnected or with its readiness unresponsive, environment updated). environmentId (from environment.list) is required and has no default. Events not tied to an environment, such as user logins, never appear here, so use event.list for those.",
		RelatedActions: []string{"environment.list", ActionList, ActionListRecent, ActionDelete},
		Params: func() map[string]toolutil.ParamNote {
			p := listParams()
			p["environmentId"] = toolutil.ParamNote{Description: "ID of the environment whose events to list, from `environment.list`: 0 for the Docker host Arcane itself runs on, a UUID for each remote one. An ID that matches no environment returns an empty page, not an error.", Example: exampleEnvironmentID}
			return p
		}(),
		Example:   map[string]any{"environmentId": exampleEnvironmentID, "type": "container", "sort": "timestamp", "order": "desc"},
		NextSteps: []string{listNextStep},
	},
	ActionWaitChanges: {
		Usage:          "Long-polls the change revisions of one environment (environmentId defaults to the configured one). The answer is environmentId, epoch and kinds, a map from each resource kind that changed since Arcane started (container, image, network, volume, project, swarm, gitops, activity, image_update, user, environment, event...) to its latest revision. A recorded event raises the kind its type starts with (a container start raises container, a git sync raises gitops), and event itself rises only when events are deleted. Revisions are counters of the Arcane process, kept in memory, so they start again with a new epoch when it restarts. It answers at once when epoch is left out or differs from Arcane's, or when a kind's revision is above since. Otherwise it waits until a kind changes (and 250 ms more, to fold changes made together) or wait seconds pass, then answers with the current map, unchanged after a timeout. For a remote environment the agent answers from its own counters, with its own epoch and with environmentId 0. An unknown environmentId fails with 404 Environment not found, and an agent that is not connected with 503. Call it first without epoch to read the epoch and revisions, then pass them back to wait for the next change, and read what changed with that kind's list action.",
		Aliases:        []string{"wait for changes", "long poll environment"},
		RelatedActions: []string{ActionListRecent, ActionListByEnvironment, "stream.snapshot"},
		Params: map[string]toolutil.ParamNote{
			"since": {Description: "Highest revision already seen, the largest value in kinds of the previous answer. A kind above it answers at once. 0 or left out answers at once whenever the environment has any revision.", Example: 42},
			"wait":  {Description: "Most seconds to wait for a newer revision. Arcane caps it at 55 seconds, and 0 or left out waits that long. One Arcane request of this server is bounded by ARCANE_MCP_TIMEOUT (60 seconds by default), so keep wait below it.", Example: 25},
			"epoch": {Description: "Epoch from the previous answer, which identifies the running Arcane process (the agent's, for a remote environment). Left out or different, the call answers at once without waiting.", Example: "9ad94f6c-6e44-4aed-b463-b09105e6cf01"},
		},
		Example:   map[string]any{"environmentId": exampleEnvironmentID, "epoch": "9ad94f6c-6e44-4aed-b463-b09105e6cf01", "since": 42, "wait": 25},
		NextSteps: []string{"Pass the answer's epoch and its highest revision as since to wait again, and read what changed with the list action of a kind whose revision rose, such as `container.list` or `event.list_recent`."},
	},
	ActionStats: {
		Usage:          "Returns counts of the events stored now (the event-cleanup job removes those older than 36 hours), as total, info, success, warning and error: over every environment and those tied to none, or since Arcane v3.3.0 over one environment's alone with environmentId. An event of any other severity counts as info. Use it for a quick check whether errors are piling up, and event.list with severity set to see the events behind a count.",
		RelatedActions: []string{ActionList, ActionListByEnvironment},
		Params: map[string]toolutil.ParamNote{
			"environmentId": {Description: environmentFilterNote, Example: exampleEnvironmentID},
		},
		Example:   map[string]any{"environmentId": exampleEnvironmentID},
		NextSteps: []string{"When error or warning is above zero, read those events newest first with `event.list` (severity error,warning with sort timestamp and order desc, and the same environmentId)."},
	},
	ActionDelete: {
		Usage:          "Permanently removes one entry from the event log, for every user. eventId is the id of an item from event.list, event.list_by_environment or event.list_recent. Needs the events:delete permission, and an unknown ID fails with 404 Failed to delete event: event not found. Arcane records no event of the deletion. The event-cleanup job already removes events older than 36 hours, so this is only for removing a specific entry.",
		ConfirmNote:    &toolutil.ConfirmNote{Text: "The entry leaves the event log for every user, and Arcane records no event of its deletion."},
		RelatedActions: []string{ActionList, ActionListByEnvironment},
		Params: map[string]toolutil.ParamNote{
			"eventId": {Description: "ID of the event to delete, the id of an item from `event.list` or `event.list_by_environment`. An ID that matches no event fails with 404.", Example: exampleEventID},
		},
		Example:     map[string]any{"eventId": exampleEventID},
		NoNextSteps: "The answer is only a confirmation message: the event is gone and nothing carries over.",
	},
	// DeleteEvents (event/service.go at v3.3.1, #5313) deletes in one
	// transaction every event whose environment_id the filter matches, and
	// with no filter (an empty value too) every event, those with no
	// environment included. It records no event of its own.
	ActionDeleteAll: {
		Title:       "Delete every event",
		Description: "Delete every event of the event log, or only those of one environment",
		Usage: "Arcane v3.3.0: permanently clears the event log of the Arcane this server talks to, for every user. Without environmentId it deletes every event of every environment, those tied to no environment (user logins) included. With environmentId (one environment, from environment.list) it deletes only that environment's events, and events tied to none stay. " +
			"Arcane records no event of the deletion and answers only Events deleted successfully, without a count: read event.stats before and after to see how many went. The event-cleanup job already removes events older than 36 hours, so this is for starting from a clean log.",
		Aliases:        []string{"clear events", "clear event log"},
		RelatedActions: []string{ActionStats, ActionList, ActionDelete, "environment.list"},
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "Without environmentId every event of every environment, and those tied to no environment, leaves the event log for every user, and Arcane records no event of the deletion.",
			When: []toolutil.DestructiveCondition{{Param: "environmentId", Holds: blankString, Says: "is empty"}},
		},
		Params: map[string]toolutil.ParamNote{
			"environmentId": {Description: "Delete only the events of this one environment, from `environment.list`: 0 for the Docker host Arcane itself runs on, a UUID for each remote one. Left out or empty, every event goes. A list is refused before the call: call once per environment.", Example: exampleEnvironmentID},
		},
		Example:     map[string]any{"environmentId": exampleEnvironmentID},
		NoNextSteps: "The answer is only a confirmation message without a count: the events are gone and nothing carries over. event.stats shows what is left.",
	},
}

// blankString reports an environmentId DeleteEvents reads as no filter: an
// absent or empty string. Arcane compares the value as sent, so one of
// spaces only filters by that ID and matches nothing, but it counts here,
// erring towards showing the note. A value that is not a string cannot be
// read and counts too.
func blankString(v any) bool {
	s, ok := v.(string)
	return !ok || strings.TrimSpace(s) == ""
}

// Specs returns the event domain's catalog actions.
func Specs() []toolutil.ActionSpec {
	return overlay.MustApply(generatedSpecs())
}
