// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"strings"
	"testing"
	"time"
)

// TestPlatform_Webhooks creates a webhook that restarts a container, fires
// it by token (no credentials), disables it, and deletes it; the audit
// event the trigger leaves behind is then deleted with event.delete.
func TestPlatform_Webhooks(t *testing.T) {
	EachSurface(t, func(t *T) {
		platformPull(t, "busybox", "1.37")
		ctrName := t.Name("wh-target")
		ctrID := platformContainer(t, map[string]any{
			"name": ctrName, "image": platformBusybox,
			"cmd": []any{"sh", "-c", "trap 'exit 0' TERM; while true; do sleep 1; done"},
		})
		before := Str(t.Must("container.get", map[string]any{"containerId": ctrID}), "state.startedAt")

		whName := t.Name("wh")
		platformWebhookMissingTarget(t, whName)
		created := t.Must("webhook.create", map[string]any{
			"name": whName, "targetType": "container", "targetId": ctrID, "actionType": "restart",
		})
		whID, token := Str(created, "id"), Str(created, "token")
		if whID == "" || !strings.HasPrefix(token, "arc_wh_") {
			t.Fatalf("webhook.create = %v", created)
		}
		platformCleanup(t, "webhook.delete", map[string]any{"webhookId": whID})

		listed := FindItem(Items(t.Must("webhook.list", nil)), "id", whID)
		if listed == nil || Str(listed, "name") != whName || Str(listed, "enabled") != "true" ||
			!strings.HasPrefix(token, Str(listed, "tokenPrefix")) || Str(listed, "token") != "" {
			t.Fatalf("webhook.list entry = %v (the full token must not be listed)", listed)
		}

		// Destructive on every call: the action it runs is not in the arguments.
		fired := t.MustConfirm("webhook.trigger", map[string]any{"token": token})
		if Str(fired, "status") != "accepted" {
			t.Fatalf("webhook.trigger = %v", fired)
		}
		t.Eventually(60*time.Second, "the webhook's restart of "+ctrName, func() bool {
			got := t.Must("container.get", map[string]any{"containerId": ctrID})
			s := Str(got, "state.startedAt")
			return s != "" && s != before && Str(got, "state.running") == "true"
		})

		t.Must("webhook.update", map[string]any{"webhookId": whID, "enabled": false})
		if it := FindItem(Items(t.Must("webhook.list", nil)), "id", whID); Str(it, "enabled") != "false" {
			t.Fatalf("webhook.update enabled=false did not stick: %v", it)
		}
		if msg := t.MustFail("webhook.trigger", map[string]any{"token": token}, true); !strings.Contains(msg, "disabled") {
			t.Fatalf("triggering a disabled webhook = %q", msg)
		}
		if msg := t.MustFail("webhook.trigger", map[string]any{"token": "arc_wh_not-a-token"}, true); !strings.Contains(msg, "40") {
			t.Fatalf("triggering an unknown token = %q", msg)
		}

		// The trigger is audited; delete that event.
		var ev map[string]any
		t.Eventually(30*time.Second, "the webhook.trigger event", func() bool {
			ev = FindItem(Items(t.Must("event.list", map[string]any{"search": whName, "type": "webhook.trigger", "limit": 10})), "type", "webhook.trigger")
			return ev != nil
		})
		evID := Str(ev, "id")
		if !strings.Contains(Str(ev, "title"), whName) {
			t.Fatalf("webhook.trigger event = %v", ev)
		}
		t.MustConfirm("event.delete", map[string]any{"eventId": evID})
		if FindItem(Items(t.Must("event.list", map[string]any{"search": whName, "limit": 50})), "id", evID) != nil {
			t.Fatalf("event %s still listed after event.delete", evID)
		}
		mustFailWithStatus(t, "event.delete", map[string]any{"eventId": evID}, true, 404) // 500 before v2.17.2 (#4596)

		t.MustConfirm("webhook.delete", map[string]any{"webhookId": whID})
		if FindItem(Items(t.Must("webhook.list", nil)), "id", whID) != nil {
			t.Fatalf("webhook %s still listed after webhook.delete", whID)
		}
		if msg := t.MustFail("webhook.trigger", map[string]any{"token": token}, true); !strings.Contains(msg, "404") {
			t.Fatalf("triggering a deleted webhook = %q, want 404", msg)
		}
	})
}

// platformWebhookMissingTarget pins that a container webhook on a local
// container that does not exist is 400 since Arcane v2.17.2 (500 before,
// #4598).
func platformWebhookMissingTarget(t *T, whName string) {
	if t.EnvID() != "0" {
		return
	}
	mustFailWithStatus(t, "webhook.create", map[string]any{
		"name": whName, "targetType": "container", "targetId": whName + "-missing", "actionType": "restart",
	}, false, 400)
}
