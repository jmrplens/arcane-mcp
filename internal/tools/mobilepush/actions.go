// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package mobilepush

import "github.com/jmrplens/arcane-mcp/v3/internal/toolutil"

// Example values the examples share. Device and environment IDs are
// random version 4 UUIDs, as Arcane v3.4.1 makes them (uuid.New in
// BaseModel.BeforeCreate, backend/internal/database/model.go). The
// recipient ID only has to be 1 to 128 characters (types/apns.go
// ApnsRegisterDeviceRequest): Arcane stores it and sends it to the relay
// unchanged.
const (
	exampleDeviceID      = "3f6d2a9e-8b41-4c7d-9e15-6a2b8c0d4f71"
	exampleEnvironmentID = "b7e4c1d2-5a3f-4e8b-9c60-1d2e3f4a5b6c"
	exampleRecipientID   = "rcp-7Qm2Vx9LkT4nB8sW"
	exampleDeviceLabel   = "Ops iPhone"
)

// actionSettingsUpdate turns push on and off (apnsEnabled).
const actionSettingsUpdate = "settings.update"

// Notes shared by several actions, each true for Arcane v3.4.2
// (backend/internal/apns/service.go, live.go, types/apns.go).
const (
	// eventNames lists the event types a device subscribes to
	// (backend/pkg/notifications/config.go AllNotificationEventTypes). v3.3.1
	// had the first five and stored any other key without using it.
	eventNames = "image_update, container_update, vulnerability_found, prune_report, auto_heal and, since Arcane v3.4.0, metrics_alert, container_oom, container_died, container_unhealthy, deployment_successful and deployment_failed"
	// defaultEvents: RegisterDevice stores every type with its
	// EnabledByDefault when the request has no events.
	defaultEvents = "every type on except deployment_successful and deployment_failed"
	// repairNote: EnsureChannel refuses a channel signed with the ed25519
	// key of an earlier release (ErrApnsRepairRequired, 409), and only
	// RevokeChannel, run when apnsEnabled goes off, drops that key, and with
	// it every device and the queued pushes.
	repairNote = "Fails with 409 while repairRequired is true in mobile_push.status: turn apnsEnabled off (confirm=true) and on again with settings.update, which deletes every device of every user, then pair the phones anew."
	// deviceIDNote: ApnsService.device looks a device up by id and the
	// caller's user ID together and answers ErrApnsDeviceNotFound (404)
	// otherwise.
	deviceIDNote = "ID of one of the caller's own devices, devices[].id in the answer of `mobile_push.status` (or id in the answer of `mobile_push.device_register`). Another user's device, or an unknown id, gives 404."
	// labelNote: maxLength 100, trim and unorm:nfc tags, no minLength.
	labelNote = "Display name of the device, shown in devices[].label of `mobile_push.status`. Arcane trims surrounding whitespace and applies Unicode NFC normalization, at most 100 characters. An empty label is accepted."
	// environmentNote: recipients() (v3.4.2 apns/service.go:604-640) loads
	// only the devices of users who are not disabled (:606), skips a device
	// whose non-empty list lacks the event's environment (:616), then
	// checks containers:list, projects:list for the two deployment events,
	// or activities:list for a Live Activity (:629-636).
	environmentNote = "IDs of the environments whose events are pushed to this device, from `environment.list`. An empty list or null means every environment. Arcane does not check that the IDs exist, and a push for an environment reaches the device only if its user is not disabled (since Arcane v3.4.2) and has the containers:list permission there (projects:list for a deployment event, and since Arcane v3.4.2 activities:list for a Live Activity)."
	// liveActivityNote: new in Arcane v3.4.2 (#5542). RunLiveActivities
	// follows the activities of every environment while push is enabled,
	// not in repair and at least one device is paired (apns/live.go:85-124,
	// remote ones through watchRemote, :140-157). Only an activity a user
	// started gets a session (sessionFor, :310-314: none for the agent or
	// a scheduled job run), and watch waits liveStartDelay (5 s, :73, :357)
	// and delivers only if the activity still runs. deliver and sendLive
	// (:406-571) post live_activity envelopes with the title, phase,
	// progress and environment name to the relay's /v1/events
	// (service.go:696). recipients() skips the events map for
	// liveActivityType (service.go:613) and requires activities:list
	// (:632, :636), and leaves out the devices of disabled users (:606).
	liveActivityNote = "Since Arcane v3.4.2, while push is on, its channel needs no repair and at least one device is paired, Arcane also sends Live Activity events through the relay for every activity a user starts, in any environment, that runs longer than 5 seconds: each carries the activity's title, phase and progress and the environment's name, and goes to every device whose user holds activities:list in that environment and whose environmentIds include it or are empty, whatever its events map. Devices of disabled users get no push of any kind."
	// deleteConfirmNote: DeleteDevice removes the row only, the relay keeps
	// no device list Arcane would update.
	deleteConfirmNote = "Only Arcane's record of the device goes, with its event and environment choices: the phone receives no more pushes from this instance until the mobile app registers it again."
)

// overlay refines the generated declarations of the mobile_push domain: discovery
// hints, narrative, and handlers for actions with behavior of their own.
var overlay = toolutil.Overlay{
	ActionStatus: {
		Usage: "Start here for mobile push. Returns enabled (the apnsEnabled setting), relayUrl (the push relay Arcane talks to, set by ARCANE_APNS_RELAY_URL), channelId (Arcane's channel at that relay, only while enabled and once registered), repairRequired and devices: only the calling user's own devices, oldest first, each with id, label, events, environmentIds, createdAt and lastSeenAt (the time of its last register or update, not of the phone's activity). " +
			"repairRequired true (since Arcane v3.4.0) means the channel still uses the signing key of an earlier Arcane release: no push is delivered to any phone, and mobile_push.pairing_token_create and device_test fail with 409, until push is turned off and on and every phone is paired again. The recipientId is not shown, so keep the id mobile_push.device_register returns. devices[].id is the id for mobile_push.device_update, device_test and device_delete. Works while push is off. A device can go without a delete: Arcane drops it when the relay reports its recipientId unknown while delivering a push, and drops every device when the relay reports the channel revoked or when apnsEnabled is turned off. " + liveActivityNote,
		Aliases:        []string{"list my phones", "push notification devices"},
		RelatedActions: []string{ActionPairingTokenCreate, ActionDeviceRegister, ActionDeviceUpdate, actionSettingsUpdate},
		NextSteps: []string{
			"Pass a device's id (devices[].id) to `mobile_push.device_update`, `mobile_push.device_test` or `mobile_push.device_delete`.",
			"When enabled is false, an administrator turns push on with `settings.update` (apnsEnabled set to \"true\") before `mobile_push.pairing_token_create` or `mobile_push.device_register`, which fail with 403 while it is off.",
			"When repairRequired is true, an administrator sets apnsEnabled to \"false\" (with confirm=true) and then to \"true\" with `settings.update`, which revokes the old channel and deletes every device of every user. Then each phone is paired again with `mobile_push.pairing_token_create` and `mobile_push.device_register`.",
		},
	},
	ActionPairingTokenCreate: {
		Usage:          "Issues a signed pairing token for the Arcane mobile app to present to the push relay. Returns token (three dot-separated parts starting with arcane-pair-v1, signed with the instance's push key), channelId and expiresAt (5 minutes after issue). Each call issues a new token and Arcane keeps no record of it, so there is nothing to revoke. Fails with 403 unless apnsEnabled is true (settings.update). When no relay channel exists yet it first registers one at the relay (creating the push signing key on first use), failing with 502 if the relay is unreachable or refuses. " + repairNote,
		Aliases:        []string{"pair phone", "pair mobile app"},
		RelatedActions: []string{ActionStatus, ActionDeviceRegister, actionSettingsUpdate},
		NextSteps: []string{
			"Give the token to the Arcane mobile app before expiresAt, 5 minutes after issue, or issue a new one with `mobile_push.pairing_token_create`. The phone then receives pushes once it is registered with `mobile_push.device_register` under its recipientId.",
		},
	},
	ActionDeviceRegister: {
		Usage: "Registers a device for the calling user: recipientId (1-128 chars, the phone's identifier at the push relay) and label (at most 100, may be empty) are required. " +
			"events maps event types (" + eventNames + ") to true or false (null is refused). Left out, it turns " + defaultEvents + ", while a type missing from a map you send is off, so an empty map pushes no notification (the Live Activities below ignore the map). " +
			"environmentIds limits pushes to those environments (omitted, null or empty means all). " +
			"Upserts by recipientId: registering one of your own devices again keeps its id but replaces its label, events and environmentIds with this call's values (an omitted events goes back to those defaults, an omitted environmentIds means all environments again). " +
			"A recipientId registered by another user fails with 409, and every call fails with 403 while apnsEnabled is off. Returns the device with its id, without the recipientId. " +
			"Pushes for an environment reach the device only if its user has the containers:list permission there, or projects:list for the deployment events. " + liveActivityNote,
		Aliases:        []string{"register phone for push"},
		RelatedActions: []string{ActionPairingTokenCreate, ActionStatus, ActionDeviceTest, ActionDeviceUpdate, "environment.list"},
		Params: map[string]toolutil.ParamNote{
			"recipientId": {
				Description: "The phone's recipient identifier at the push relay, as the Arcane mobile app reports it. Arcane stores it unchanged and sends it to the relay as the push target, but never shows it back. Unique across all users: registering it again as its owner updates that device, as another user fails with 409.",
				ExternalID:  "reported by the Arcane mobile app, the phone's identifier at the push relay",
				Example:     exampleRecipientID,
			},
			"label":          {Description: labelNote, Example: exampleDeviceLabel},
			"events":         {Description: "Which event types are pushed to this device: keys " + eventNames + ", each true or false. A type missing from the map or set to false is not pushed, so an empty map pushes no notification, though since Arcane v3.4.2 Live Activities reach the device whatever the map. Left out, " + defaultEvents + " (null is refused). Arcane does not check the keys. On a re-registration the map replaces the stored one.", Example: map[string]any{"image_update": true, "vulnerability_found": true, "auto_heal": false}},
			"environmentIds": {Description: environmentNote + " Left out, every environment, also on a re-registration.", Example: []any{exampleEnvironmentID}},
		},
		Example: map[string]any{"recipientId": exampleRecipientID, "label": exampleDeviceLabel, "events": map[string]any{"image_update": true, "vulnerability_found": true}},
		NextSteps: []string{
			"Keep the returned id, since `mobile_push.status` lists the device without its recipientId, and send a test push to it with `mobile_push.device_test`.",
		},
	},
	ActionDeviceUpdate: {
		Usage:          "Changes one of the caller's own devices (id from mobile_push.status devices[].id, another user's or an unknown id gives 404). Only the fields sent change. events replaces the whole event map: unlisted event types stop being pushed, and an empty map stops every notification (null is refused), though not the Live Activities Arcane v3.4.2 sends whatever the map. environmentIds replaces the whole list: empty or null means all environments. Unlike device_register it does not check apnsEnabled, so it also works while push is off. Returns the updated device, its lastSeenAt set to now. A device registered before Arcane v3.4.0 gets the event types added since (metrics_alert, the container_* and deployment_* ones) only once an update turns them on.",
		Aliases:        []string{"change push events"},
		RelatedActions: []string{ActionStatus, ActionDeviceTest, "environment.list"},
		Params: map[string]toolutil.ParamNote{
			"id":             {Description: deviceIDNote, Example: exampleDeviceID},
			"label":          {Description: labelNote + " Left out, the label is kept.", Example: exampleDeviceLabel},
			"events":         {Description: "Event types pushed to this device, keys " + eventNames + ", each true or false. Replaces the whole stored map: a type missing from it or set to false is no longer pushed, and an empty map stops every notification but not the Live Activities of Arcane v3.4.2, which the map does not gate (null is refused). Left out, the map is kept. Arcane does not check the keys.", Example: map[string]any{"image_update": true, "container_update": true, "prune_report": false}},
			"environmentIds": {Description: environmentNote + " Replaces the whole stored list. Left out, the list is kept.", Example: []any{exampleEnvironmentID}},
		},
		Example:     map[string]any{"id": exampleDeviceID, "label": exampleDeviceLabel, "environmentIds": []any{exampleEnvironmentID}},
		NoNextSteps: "The answer is the updated device, which already shows its label, events and environmentIds.",
	},
	ActionDeviceTest: {
		Usage:          "Sends a test push to one of the caller's own devices through the relay (id from mobile_push.status devices[].id). The device is looked up first, so another user's or an unknown id gives 404 even while push is off, and then apnsEnabled off gives 403. The relay call is synchronous despite the \"Test notification queued\" reply, so an unreachable relay, or one that answers other than 200 or 202, fails with 502. When no relay channel exists yet it registers one first. " + repairNote + " Success only means the relay accepted it, not that the phone showed it.",
		Aliases:        []string{"test push notification"},
		RelatedActions: []string{ActionStatus, ActionDeviceRegister, "notification.test"},
		Params: map[string]toolutil.ParamNote{
			"id": {Description: deviceIDNote, Example: exampleDeviceID},
		},
		Example:     map[string]any{"id": exampleDeviceID},
		NoNextSteps: "The answer is only a confirmation message: the relay accepted the test push, and whether the phone showed it is not reported.",
	},
	ActionDeviceDelete: {
		Usage:          "Unregisters one of the caller's own devices (id from mobile_push.status devices[].id, another user's or an unknown id gives 404) so it receives no more pushes. Arcane only deletes its record, the relay is not contacted, and it also works while push is off. The phone gets pushes again only once it is registered anew with mobile_push.device_register. To drop every device of every user, an administrator turns apnsEnabled from true to false with settings.update, which asks for confirm=true: after that call answers, Arcane revokes the relay channel in the background and then deletes every device (if the relay refuses the revocation, nothing is deleted).",
		Aliases:        []string{"unpair phone"},
		RelatedActions: []string{ActionStatus, ActionDeviceRegister, actionSettingsUpdate},
		ConfirmNote:    &toolutil.ConfirmNote{Text: deleteConfirmNote},
		Params: map[string]toolutil.ParamNote{
			"id": {Description: deviceIDNote, Example: exampleDeviceID},
		},
		Example:     map[string]any{"id": exampleDeviceID},
		NoNextSteps: "The answer is only a confirmation message: the device is gone from Arcane and nothing carries over.",
	},
}

// Specs returns the mobile_push domain's catalog actions.
func Specs() []toolutil.ActionSpec {
	return overlay.MustApply(generatedSpecs())
}
