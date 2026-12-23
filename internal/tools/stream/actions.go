// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package stream

import (
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/livestream"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// Example values for stream.snapshot. Channel names are Arcane v3.2.1's
// (types/stream.go:25-29: environments, activities, events, version,
// arcane-upgrade), and the numbers sit inside the bounds the handler
// applies (seconds capped at 120 by toolutil.StreamWindow, an activities
// snapshot capped at 100 by backend/internal/activity/handler.go:250).
const (
	exampleChannels  = "activities,events"
	exampleSeconds   = 15
	exampleMaxEvents = 50
	exampleLimit     = 20
)

// snapshotUsage is what Arcane v3.2.1's GET /stream sends, channel by
// channel (backend/api/handlers/stream.go:135-266):
//   - envelopes are types.StreamEvent (types/stream.go:9-21): a top-level
//     type only on the heartbeat (stream.go:256, every 15 s, :60), the
//     payload's own type otherwise. huma's sse writes no event: line for
//     the default message type, so events carry data only.
//   - channel names are lowercased and trimmed, unknown ones never match
//     (stream.go:143-148). The route has no required permission: the
//     conditions are only exported (pkg/authz/export.go:207), each producer
//     checks its own (stream.go:164-189, 220-222).
//   - environments: environment/handler.go:196-275, a snapshot of the
//     caller's accessible environments with runtime state, replayed on
//     connect by the shared hub (kit docker/streams/agg/hub.go), published
//     every 5 s (handler.go:148) and re-sent unchanged after 30 s (:151).
//   - activities: activity/handler.go:247-307 for environment 0 (snapshot,
//     then the pub/sub activity and message events of
//     activity/children/pubsub/service.go:193-214, a new snapshot after
//     missed events, checked every 15 s), :310-420 for each active remote
//     environment with activities:list (a snapshot when its list changes,
//     type error when the list fails).
//   - events: event/service.go:783-843, one eventLog envelope of type
//     changed on connect and then at most once a second (:111), with the
//     manager's per-environment revisions (:699-724). changeKinds is never
//     pruned, so environments deleted since Arcane started stay listed.
//   - version: version/service.go:543-595, the GetAppVersionInfo of
//     server.app_version on connect, again only when it changes (polled
//     every 5 minutes, :87, and after an image update check).
//   - arcane-upgrade: system/children/upgrade/service.go:1375-1400, the
//     latest upgrade job (FindUpgradeJob, :1526) when one exists, then each
//     change, results filtered by system:read (stream.go:226-228).
const snapshotUsage = "Use to watch live state for a short window (seconds, default 5, max 120). It stops early after maxEvents (default 100, heartbeats included) or when the events' data reaches the download cap, and stopped says why it ended. " +
	"Each event's data is an envelope with timestamp, channel and one payload named after its channel: environment, activity, eventLog, version or upgrade, each with its own type except upgrade (an upgrade job with no type, read its status). Only heartbeats carry a top-level type ('heartbeat'), with no channel, every 15 seconds. " +
	"environments sends a snapshot of every environment the caller can see, with its live status, on connect, again when one changes (checked every 5 seconds), and unchanged once 30 seconds have passed since the last one. " +
	"activities sends a snapshot per environment on connect (the local one 0 and each connected remote one), then live activity and message updates for 0, a new snapshot of a remote environment when its list changes, and type error when a list fails. " +
	"events (payload eventLog, type changed) sends no event entries but the change revisions of each environment (environmentId, epoch and kinds, a map from resource kind such as container, image or activity to its latest revision), once on connect and at most once a second after that. They are the manager's counters for every environment the caller can see, remote ones included, and environments deleted since Arcane started stay listed. " +
	"version sends the server.app_version info on connect, then only when it changes. arcane-upgrade sends the latest upgrade job, as system.upgrade_job_get shows it, on connect when one exists and on each change. " +
	"Channel names are case-insensitive and unknown ones are dropped without an error. The activities channel needs activities:list and arcane-upgrade system:read, each checked on its own, so a caller without them gets the other channels or only heartbeats. " +
	"Narrow channels (e.g. 'environments,version') to cut noise, since one environments snapshot can take several KB. For history use event.list or activity.list, and for one environment's next change event.wait_changes."

// overlay refines the generated declarations of the stream domain.
var overlay = toolutil.Overlay{
	ActionSnapshot: {
		Title:       "Listen to Arcane's live feed",
		Description: "Listen to Arcane's multiplexed live feed (environments, activities, events, version, arcane-upgrade) for a few seconds and return the events received",
		Usage:       snapshotUsage,
		Aliases:     []string{"live updates", "watch arcane events", "subscribe to events", "server-sent events"},
		Mutating:    new(false), Idempotent: new(true),
		RelatedActions: []string{
			"event.wait_changes", "event.list", "activity.list", "environment.list", "server.app_version", "system.upgrade_job_get",
		},
		Params: map[string]toolutil.ParamNote{
			"channels":  {Description: "Comma-separated channel names out of environments, activities, events, version and arcane-upgrade, in any case. Left out or blank, all five are requested. Arcane drops an unknown name, and a channel the credential may not read, without an error.", Example: exampleChannels},
			"limit":     {Description: "Activities in each activities-channel snapshot, per environment: queued and running ones first, then the most recently ended. Left out, 0 or negative, Arcane uses 50, and it caps the value at 100. Only the activities channel reads it.", Example: exampleLimit},
			"seconds":   {Description: "How long to listen, in seconds. Left out, 0 or negative, 5 is used, and a value over 120 is cut to 120. The opening snapshots arrive at once, and Arcane sends a heartbeat every 15 seconds.", Example: exampleSeconds},
			"maxEvents": {Description: "Stop once this many events have arrived, heartbeats included. Left out, 0 or negative, 100 is used. Collection also stops when the events' data reaches the server's download cap (ARCANE_MCP_MAX_DOWNLOAD_BYTES, 4 MiB by default).", Example: exampleMaxEvents},
		},
		Example: map[string]any{"channels": exampleChannels, "seconds": exampleSeconds, "maxEvents": exampleMaxEvents},
		NextSteps: []string{
			"An events envelope names no event entries: compare an environment's kinds with an earlier envelope's and read a kind whose revision rose with its list action, such as `container.list`, or the log itself with `event.list`. A new epoch means Arcane restarted and every revision started again.",
			"An activities envelope names activities by ID (activities[].id in a snapshot, activityId in the activity and message updates of the local environment 0) in the environment its environmentId gives: follow one with `activity.get` until its status is success, failed or cancelled.",
			"When stopped is message limit reached, the window was cut short: call `stream.snapshot` again with a larger maxEvents or fewer channels. When it is byte limit reached, maxEvents does not help: narrow channels or lower limit instead.",
		},
		InputSchema: toolutil.SchemaFor[livestream.SSEInput](),
		Handler:     livestream.SSEHandler("/stream"),
	},
}

// Specs returns the stream domain's catalog actions.
func Specs() []toolutil.ActionSpec {
	return overlay.MustApply(generatedSpecs())
}
