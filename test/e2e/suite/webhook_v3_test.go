// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"slices"
	"strings"
	"testing"
	"time"
)

// whImage is the image of every container a webhook scenario acts on.
// Docker's official busybox from mirror.gcr.io: a container update or a
// redeploy pulls the container's image again, and Docker Hub's anonymous
// limit (toomanyrequests) hits the shared estate often.
const (
	whImageName = "mirror.gcr.io/library/busybox"
	whImageTag  = "1.37"
	whImage     = whImageName + ":" + whImageTag
	// whTokenLen is arc_wh_ and 184 hexadecimal characters
	// (generateWebhookToken, webhook/service.go:300-319).
	whTokenLen = len("arc_wh_") + 184
	// whTrap makes a restart quick: busybox sh as PID 1 ignores SIGTERM.
	whTrap = "trap 'exit 0' TERM; while true; do sleep 1; done"
)

// TestWebhookV3 covers the webhook domain on Arcane v3.4.1: create with its
// refusals and defaults, list (fields, search, sort, paging, rendering),
// update (name and action are fixed), delete, and trigger, destructive on
// every call, with the effect of each container and project action and what
// each run records. A GitOps sync webhook is in TestWebhookV3_GitOps (its
// own git server), the remote environment in the agent subtest, and several
// targets in one webhook in TestWebhookV3_Targets. No updater
// webhook is ever triggered: it applies every pending image update of the
// estate's shared daemon.
func TestWebhookV3(t *testing.T) {
	t.Run("lifecycle", func(t *testing.T) { EachSurface(t, whLifecycle) })
	t.Run("container_actions", func(t *testing.T) { EachSurface(t, whContainerActions) })
	t.Run("project", func(t *testing.T) { EachSurface(t, whProject) })
	t.Run("agent", func(t *testing.T) { EachSurfaceWith(t, Options{Env: Agent}, whAgent) })
}

// TestWebhookV3_GitOps fires a GitOps sync webhook on a compose sync of the
// test's own git server, and one of every sync of a repository
// (whGitOpsTargets).
func TestWebhookV3_GitOps(t *testing.T) {
	g := projGitServer(t)
	t.Run("sync", func(t *testing.T) { EachSurface(t, func(t *T) { whGitOps(t, g) }) })
	t.Run("targets", func(t *testing.T) { EachSurface(t, func(t *T) { whGitOpsTargets(t, g) }) })
}

// whOn adds environmentId to args when envID is set.
func whOn(envID string, args map[string]any) map[string]any {
	if envID != "" {
		args["environmentId"] = envID
	}
	return args
}

// whCreate creates a webhook, checks the answer and registers its
// deletion, returning its id and token.
func whCreate(t *T, params map[string]any) (id, token string) {
	t.Helper()
	created := t.Must("webhook.create", params)
	id, token = Str(created, "id"), Str(created, "token")
	name, _ := params["name"].(string)
	if len(id) != 36 || len(token) != whTokenLen || !strings.HasPrefix(token, "arc_wh_") ||
		Str(created, "name") != strings.TrimSpace(name) || Str(created, "targetType") != params["targetType"] ||
		Str(created, "createdAt") == "" {
		t.Fatalf("webhook.create(%v) = %v", params, created)
	}
	if at, ok := params["actionType"].(string); ok && Str(created, "actionType") != at {
		t.Fatalf("webhook.create actionType = %q, want %q", Str(created, "actionType"), at)
	}
	del := map[string]any{"webhookId": id}
	if env, ok := params["environmentId"]; ok {
		del["environmentId"] = env
	}
	platformCleanup(t, "webhook.delete", del)
	return id, token
}

// whListed returns the webhook id as webhook.list on envID shows it, nil
// when it is not listed.
func whListed(t *T, envID, id string) map[string]any {
	t.Helper()
	return FindItem(Items(t.Must("webhook.list", whOn(envID, map[string]any{"limit": -1}))), "id", id)
}

// whFire triggers a webhook, which must be accepted.
func whFire(t *T, token string) {
	t.Helper()
	if fired := t.MustConfirm("webhook.trigger", map[string]any{"token": token}); Str(fired, "status") != "accepted" {
		t.Fatalf("webhook.trigger = %v", fired)
	}
}

// whRefused triggers token with confirm=true, which Arcane must refuse
// with want in its answer. Unknown tokens from one address share a bucket
// of 10 (60 a minute) with every other caller on the machine, so a 429 is
// waited out.
func whRefused(t *T, token, want string) {
	t.Helper()
	for range 8 {
		msg := t.MustFail("webhook.trigger", map[string]any{"token": token}, true)
		// By status, not by text: a token's hex can hold "429".
		if statusOf(msg) == 429 {
			time.Sleep(8 * time.Second)
			continue
		}
		if !strings.Contains(msg, want) {
			t.Fatalf("webhook.trigger(%q) = %s, want %q", token, msg, want)
		}
		return
	}
	t.Fatalf("webhook.trigger(%q) kept answering 429", token)
}

// whEventIDs is the set of the ids of the events of type typ whose text
// matches name.
func whEventIDs(t *T, typ, name string) map[string]bool {
	t.Helper()
	seen := map[string]bool{}
	for _, e := range whEvents(t, typ, name) {
		seen[Str(e, "id")] = true
	}
	return seen
}

// whEvents lists the newest events of type typ matching name.
func whEvents(t *T, typ, name string) []map[string]any {
	t.Helper()
	return Items(t.Must("event.list", map[string]any{"type": typ, "search": name, "sort": "timestamp", "order": "desc", "limit": 50}))
}

// whNewEvent waits for an event of type typ for the webhook name that is
// not in seen, and returns it.
func whNewEvent(t *T, typ, name string, seen map[string]bool) map[string]any {
	t.Helper()
	var ev map[string]any
	t.Eventually(180*time.Second, "a new "+typ+" event of "+name, func() bool {
		for _, e := range whEvents(t, typ, name) {
			if !seen[Str(e, "id")] && Str(e, "resourceName") == name {
				ev = e
				return true
			}
		}
		return false
	})
	return ev
}

// whFireAndWait triggers token and waits for the webhook.trigger event of
// that run, which must have the severity want.
func whFireAndWait(t *T, name, token, want string) map[string]any {
	t.Helper()
	seen := whEventIDs(t, "webhook.trigger", name)
	whFire(t, token)
	ev := whNewEvent(t, "webhook.trigger", name, seen)
	if Str(ev, "severity") != want {
		t.Fatalf("webhook.trigger event of %s = %s, want severity %s", name, coreJSON(ev), want)
	}
	return ev
}

// whContainer creates a running container of the scenario's own on its
// environment from whImage and registers its removal by name, so it goes
// even after a redeploy gave it a new ID.
func whContainer(t *T, name string) string {
	t.Helper()
	created := t.Must("container.create", map[string]any{
		"name": name, "image": whImage, "cmd": []any{"sh", "-c", whTrap},
		"labels": map[string]any{platformLabel: runID},
	})
	id := Str(created, "id")
	if id == "" {
		t.Fatalf("container.create = %v", created)
	}
	platformCleanup(t, "container.delete", map[string]any{"containerId": name, "force": true})
	return id
}

// whStarted reads a container on the scenario's environment (its state
// and id).
func whStarted(t *T, ref string) map[string]any {
	t.Helper()
	return t.Must("container.get", map[string]any{"containerId": ref})
}

// whLifecycle: create's refusals and defaults, list, update, trigger and
// delete on a restart webhook of a local container, with the events each
// leaves.
func whLifecycle(t *T) {
	platformPull(t, whImageName, whImageTag)
	ctrName := t.Name("lc-target")
	ctrID := whContainer(t, ctrName)
	whCreateRefusals(t, ctrName)
	whLifecycleRest(t, ctrName, ctrID)
}

// whCreateRefusals: create's refusals (not destructive, the plain call).
func whCreateRefusals(t *T, ctrName string) {
	t.Helper()
	refused := []struct {
		params map[string]any
		status int
		want   string
	}{
		// A missing name fails the normalization of the name (minLength 1),
		// 400 since Arcane v3.4.0 (#5374, 500 before). A blank one is
		// trimmed and refused by the request validation.
		{map[string]any{"targetType": "container", "targetId": ctrName, "actionType": "restart"}, 400, "name: must contain at least 1 characters after normalization"},
		{map[string]any{"name": "   ", "targetType": "container", "targetId": ctrName, "actionType": "restart"}, 422, "body.name: expected length >= 1"},
		{map[string]any{"name": t.Name("lc-x")}, 400, "invalid target type"},
		{map[string]any{"name": t.Name("lc-x"), "targetType": "container", "targetId": ctrName, "actionType": "sync"}, 400, "invalid action type for target type"},
		{map[string]any{"name": t.Name("lc-x"), "targetType": "project", "actionType": "up"}, 400, "target ID is required"},
		{map[string]any{"name": t.Name("lc-x"), "targetType": "container", "targetId": ctrName + "-missing", "actionType": "restart"}, 400, "target container not found"},
		{map[string]any{"name": t.Name("lc-x"), "targetType": "gitops", "targetId": whUnknownID}, 404, "webhook target not found in this environment"},
	}
	for _, r := range refused {
		msg := t.MustFail("webhook.create", r.params, false)
		if statusOf(msg) != r.status || !strings.Contains(msg, r.want) {
			t.Fatalf("webhook.create(%v) = %s, want %d %q", r.params, msg, r.status, r.want)
		}
	}
}

// whLifecycleRest: create's defaults, list, trigger, update and delete.
func whLifecycleRest(t *T, ctrName, ctrID string) {
	// Created by the container's name and with enabled false: the webhook
	// is enabled all the same (service.go:525).
	// lc-q is a search prefix only these two names carry.
	nameA, nameB := t.Name("lc-qa"), t.Name("lc-qb")
	seenCreate := whEventIDs(t, "webhook.create", nameA)
	idA, tokA := whCreate(t, map[string]any{
		"name": "  " + nameA + " ", "targetType": "container", "targetId": ctrName, "actionType": "restart", "enabled": false,
	})
	// No actionType: a container webhook updates its image.
	idB, _ := whCreate(t, map[string]any{"name": nameB, "targetType": "container", "targetId": ctrID})
	// An updater webhook takes no target: it is stored empty. Never
	// triggered here (it would update every container of the shared daemon).
	nameU := t.Name("lc-upd")
	idU, _ := whCreate(t, map[string]any{"name": nameU, "targetType": "updater", "actionType": "run", "targetId": "ignored"})
	// A project webhook's target is not checked at creation.
	nameP := t.Name("lc-proj")
	idP, _ := whCreate(t, map[string]any{"name": nameP, "targetType": "project", "actionType": "down", "targetId": "c7e7a2b0-2f43-4a54-a1a4-3c0e7b3f9d11"})

	if ev := whNewEvent(t, "webhook.create", nameA, seenCreate); Str(ev, "title") != "Webhook created: "+nameA ||
		Str(ev, "description") != "Created webhook '"+nameA+"' targeting container (restart)" || Str(ev, "resourceId") != idA {
		t.Fatalf("webhook.create event = %s", coreJSON(ev))
	}

	whListEntries(t, whLifecycleHooks{
		ctrName: ctrName, ctrID: ctrID, idA: idA, nameA: nameA, tokA: tokA, idB: idB, nameB: nameB, idU: idU, idP: idP,
	})
	whListQueries(t, t.Name("lc-q"), idA, idB, nameA, nameB, tokA)
	whTriggerChecks(t, ctrName, ctrID, idA, nameA, tokA)
	whUpdateChecks(t, idA, nameA, tokA)
	whDeleteChecks(t, idA, nameA, tokA)
}

// whLifecycleHooks are the four webhooks of the lifecycle and the container
// a and b target: a (restart, created disabled by name), b (no actionType),
// u (updater) and p (project on an unknown id).
type whLifecycleHooks struct {
	ctrName, ctrID   string
	idA, nameA, tokA string
	idB, nameB       string
	idU, idP         string
}

// whListEntries checks the list entries of the four webhooks of the
// lifecycle.
func whListEntries(t *T, h whLifecycleHooks) {
	t.Helper()
	a := whListed(t, "", h.idA)
	if a == nil || Str(a, "name") != h.nameA || Str(a, "enabled") != "true" || Str(a, "actionType") != "restart" ||
		Str(a, "targetType") != "container" || Str(a, "targetName") != h.ctrName || Str(a, "environmentId") != "0" ||
		Str(a, "tokenPrefix") != h.tokA[:15] || Str(a, "token") != "" || Str(a, "lastTriggeredAt") != "" || Str(a, "createdAt") == "" {
		t.Fatalf("webhook.list entry of %s = %s", h.nameA, coreJSON(a))
	}
	if b := whListed(t, "", h.idB); Str(b, "actionType") != "update" || Str(b, "targetId") != h.ctrID {
		t.Fatalf("webhook.list entry of %s (no actionType) = %s", h.nameB, coreJSON(b))
	}
	if u := whListed(t, "", h.idU); Str(u, "targetId") != "" || Str(u, "targetName") != "Environment updater" || Str(u, "actionType") != "run" {
		t.Fatalf("webhook.list entry of the updater webhook = %s", coreJSON(u))
	}
	if p := whListed(t, "", h.idP); Str(p, "targetName") != "" || Str(p, "actionType") != "down" {
		t.Fatalf("webhook.list entry of the project webhook on an unknown project = %s", coreJSON(p))
	}
}

// whTriggerChecks: the trigger's confirmation refusal, then a confirmed
// restart, its event, and the webhook re-pointed to the container's ID.
func whTriggerChecks(t *T, ctrName, ctrID, idA, nameA, tokA string) {
	t.Helper()
	msg := t.MustFail("webhook.trigger", map[string]any{"token": tokA}, false)
	if !strings.Contains(msg, "webhook.trigger is destructive") || !strings.Contains(msg, "confirm") ||
		!strings.Contains(msg, "which this call does not show") {
		t.Fatalf("webhook.trigger without confirm = %s", msg)
	}
	before := Str(whStarted(t, ctrID), "state.startedAt")
	ev := whFireAndWait(t, nameA, tokA, "success")
	if Str(ev, "title") != "Webhook triggered: "+nameA || Str(ev, "description") != "Target type: container, action: restart" ||
		Str(ev, "metadata.targetType") != "container" || Str(ev, "metadata.actionType") != "restart" ||
		Str(ev, "metadata.tokenPrefix") != tokA[:15] || Str(ev, "resourceId") != idA {
		t.Fatalf("webhook.trigger event = %s", coreJSON(ev))
	}
	if got := whStarted(t, ctrID); Str(got, "state.startedAt") == before || Str(got, "state.running") != "true" {
		t.Fatalf("the webhook's restart left %s with startedAt %s (was %s)", ctrName, Str(got, "state.startedAt"), before)
	}
	// The trigger stored the container's full ID in place of its name.
	if a := whListed(t, "", idA); Str(a, "targetId") != ctrID || Str(a, "lastTriggeredAt") == "" {
		t.Fatalf("webhook.list entry of %s after the trigger = %s", nameA, coreJSON(a))
	}
}

// whUpdateChecks: update toggles enabled and ignores a name or an action,
// records an event per call, and a disabled webhook refuses its token.
func whUpdateChecks(t *T, idA, nameA, tokA string) {
	t.Helper()
	seenUpd := whEventIDs(t, "webhook.update", nameA)
	t.Must("webhook.update", map[string]any{"webhookId": idA, "enabled": false})
	if a := whListed(t, "", idA); Str(a, "enabled") != "false" || Str(a, "tokenPrefix") != tokA[:15] {
		t.Fatalf("webhook.update enabled=false: %s", coreJSON(a))
	}
	if ev := whNewEvent(t, "webhook.update", nameA, seenUpd); !strings.Contains(Str(ev, "description"), "enabled=false") {
		t.Fatalf("webhook.update event = %s", coreJSON(ev))
	}
	whRefused(t, tokA, "webhook is disabled")
	t.Must("webhook.update", map[string]any{"webhookId": idA})
	if Str(whListed(t, "", idA), "enabled") != "false" {
		t.Fatalf("webhook.update without enabled changed it")
	}
	t.Must("webhook.update", map[string]any{"webhookId": idA, "enabled": true, "name": nameA + "-renamed", "actionType": "stop"})
	if a := whListed(t, "", idA); Str(a, "enabled") != "true" || Str(a, "name") != nameA || Str(a, "actionType") != "restart" {
		t.Fatalf("webhook.update enabled=true with ignored fields: %s", coreJSON(a))
	}
	mustFailWithStatus(t, "webhook.update", map[string]any{"webhookId": "5b0c3f2e-0d6a-4f7b-8c1e-2a9d4e6f8b10", "enabled": true}, false, 404)
}

// whDeleteChecks: refused tokens, then delete with its confirmation note,
// its event, and the token gone.
func whDeleteChecks(t *T, idA, nameA, tokA string) {
	t.Helper()
	// Refused tokens: malformed, well formed but unknown, and the real one
	// with a trailing space.
	whRefused(t, "arc_wh_short", "invalid webhook token")
	whRefused(t, "arc_wh_"+strings.Repeat("0", 184), "webhook not found")
	whRefused(t, tokA+" ", "webhook not found")

	// Delete: destructive, with its note; then gone.
	msg := t.MustFail("webhook.delete", map[string]any{"webhookId": idA}, false)
	if !strings.Contains(msg, "webhook.delete is destructive") || !strings.Contains(msg, "The token stops working at once") {
		t.Fatalf("webhook.delete without confirm = %s", msg)
	}
	seenDel := whEventIDs(t, "webhook.delete", nameA)
	t.MustConfirm("webhook.delete", map[string]any{"webhookId": idA})
	if whListed(t, "", idA) != nil {
		t.Fatalf("webhook %s still listed after webhook.delete", idA)
	}
	if ev := whNewEvent(t, "webhook.delete", nameA, seenDel); Str(ev, "title") != "Webhook deleted: "+nameA {
		t.Fatalf("webhook.delete event = %s", coreJSON(ev))
	}
	whRefused(t, tokA, "webhook not found")
	mustFailWithStatus(t, "webhook.delete", map[string]any{"webhookId": idA}, true, 404)
}

// whListQueries checks list's search, sort, paging and rendering on the
// two container webhooks a and b of the scenario, the only ones whose
// names start with prefix.
func whListQueries(t *T, prefix, idA, idB, nameA, nameB, tokA string) {
	t.Helper()
	// Search is a case-insensitive substring of name, tokenPrefix and more.
	if l := t.Must("webhook.list", map[string]any{"search": strings.ToUpper(nameA)}); len(Items(l)) != 1 || FindItem(Items(l), "id", idA) == nil {
		t.Fatalf("webhook.list search %s = %v", strings.ToUpper(nameA), l)
	}
	if l := t.Must("webhook.list", map[string]any{"search": tokA[:15]}); FindItem(Items(l), "id", idA) == nil {
		t.Fatalf("webhook.list search by tokenPrefix misses %s: %v", idA, l)
	}
	for order, first := range map[string]string{"asc": idA, "desc": idB} {
		l := Items(t.Must("webhook.list", map[string]any{"search": prefix, "sort": "name", "order": order}))
		if len(l) != 2 || Str(l[0], "id") != first {
			t.Fatalf("webhook.list search %s sort name %s = %v", prefix, order, l)
		}
	}
	// An unknown sort falls back to createdAt (newest first): b after a.
	if l := Items(t.Must("webhook.list", map[string]any{"search": prefix, "sort": "nosuchfield"})); len(l) != 2 || Str(l[0], "id") != idB {
		t.Fatalf("webhook.list sort nosuchfield = %v", l)
	}
	page := t.Must("webhook.list", map[string]any{"search": prefix, "limit": 1})
	if len(Items(page)) != 1 || Str(page, "pagination.totalItems") != "2" {
		t.Fatalf("webhook.list limit 1 = %v", page)
	}
	if l := t.Must("webhook.list", map[string]any{"search": prefix, "limit": 0}); len(Items(l)) != 2 {
		t.Fatalf("webhook.list limit 0 = %v", l)
	}
	res := t.MustResult("webhook.list", map[string]any{"search": prefix}, false)
	for _, col := range []string{nameA, nameB, "targetName", "tokenPrefix", "lastTriggeredAt"} {
		if !strings.Contains(res.Text, col) {
			t.Fatalf("webhook.list text misses %q: %s", col, res.Text)
		}
	}
	if res = t.MustResult("webhook.list", map[string]any{"search": prefix + "-nothing"}, false); len(Items(res.Data)) != 0 ||
		!strings.Contains(res.Text, "No webhooks match") {
		t.Fatalf("webhook.list with no match: %s", res.Text)
	}
}

// whContainerActions: stop, start, redeploy and update webhooks on a
// container of the scenario's own, and a failed run once the container is
// gone.
func whContainerActions(t *T) {
	platformPull(t, whImageName, whImageTag)
	ctrName := t.Name("ca-target")
	ctrID := whContainer(t, ctrName)

	stopName, startName, redeployName, updateName := t.Name("ca-stop"), t.Name("ca-start"), t.Name("ca-redeploy"), t.Name("ca-update")
	_, stopTok := whCreate(t, map[string]any{"name": stopName, "targetType": "container", "targetId": ctrID, "actionType": "stop"})
	_, startTok := whCreate(t, map[string]any{"name": startName, "targetType": "container", "targetId": ctrID, "actionType": "start"})
	redeployID, redeployTok := whCreate(t, map[string]any{"name": redeployName, "targetType": "container", "targetId": ctrName, "actionType": "redeploy"})
	_, updateTok := whCreate(t, map[string]any{"name": updateName, "targetType": "container", "targetId": ctrName, "actionType": "update"})

	whFireAndWait(t, stopName, stopTok, "success")
	if got := whStarted(t, ctrID); Str(got, "state.running") != "false" {
		t.Fatalf("after the stop webhook %s is %s", ctrName, Str(got, "state.status"))
	}
	whFireAndWait(t, startName, startTok, "success")
	if got := whStarted(t, ctrID); Str(got, "state.running") != "true" {
		t.Fatalf("after the start webhook %s is %s", ctrName, Str(got, "state.status"))
	}

	// The image is current: the update succeeds without recreating it.
	whFireAndWait(t, updateName, updateTok, "success")
	if got := whStarted(t, ctrName); Str(got, "id") != ctrID {
		t.Fatalf("the update webhook recreated %s on a current image: id %s, was %s", ctrName, Str(got, "id"), ctrID)
	}

	// Redeploy recreates the container under the same name; the webhook
	// finds it again by name and fires a second time.
	whFireAndWait(t, redeployName, redeployTok, "success")
	id2 := Str(whStarted(t, ctrName), "id")
	if id2 == "" || id2 == ctrID {
		t.Fatalf("the redeploy webhook left %s with id %s (was %s)", ctrName, id2, ctrID)
	}
	whFireAndWait(t, redeployName, redeployTok, "success")
	id3 := Str(whStarted(t, ctrName), "id")
	if id3 == "" || id3 == id2 {
		t.Fatalf("the second redeploy left %s with id %s (was %s)", ctrName, id3, id2)
	}
	if r := whListed(t, "", redeployID); Str(r, "targetId") != id3 && Str(r, "targetId") != id2 {
		t.Fatalf("redeploy webhook targetId = %s, want a full ID of %s", Str(r, "targetId"), ctrName)
	}
	whBySystem(t, ctrName, "container_stop", "container_start", "container_redeploy")

	// A container removed after the webhook was made: the run fails and
	// says why, though the trigger itself was accepted.
	goneName := t.Name("ca-gone")
	goneCtr := t.Name("ca-gone-target")
	whContainer(t, goneCtr)
	goneID, goneTok := whCreate(t, map[string]any{"name": goneName, "targetType": "container", "targetId": goneCtr, "actionType": "restart"})
	t.MustConfirm("container.delete", map[string]any{"containerId": goneCtr, "force": true})
	ev := whFireAndWait(t, goneName, goneTok, "error")
	if Str(ev, "title") != "Webhook trigger failed: "+goneName || !strings.HasPrefix(Str(ev, "description"), "container restart failed:") {
		t.Fatalf("failed webhook.trigger event = %s", coreJSON(ev))
	}
	if Str(whListed(t, "", goneID), "lastTriggeredAt") == "" {
		t.Fatalf("lastTriggeredAt not set on a failed run")
	}
}

// whProject: up, restart, redeploy and down webhooks on a compose project
// of the scenario's own, each run waited for by its job_run activity, the
// only one it leaves: the project's own action gets none (Arcane v3.2.1 to
// v3.3.1 recorded one).
func whProject(t *T) {
	platformPull(t, whImageName, whImageTag)
	pname := t.Name("pj")
	proj := projCreate(t, pname, "services:\n  app:\n    image: "+whImage+"\n    command: [\"sh\", \"-c\", \""+whTrap+"\"]\n", "", nil, nil)
	pid := Str(proj, "id")
	runtime := func() map[string]any {
		return t.Must("project.runtime", map[string]any{"projectId": pid})
	}

	hooks := map[string][3]string{}
	for _, action := range []string{"up", "restart", "redeploy", "down"} {
		name := t.Name("pj-" + action)
		id, tok := whCreate(t, map[string]any{"name": name, "targetType": "project", "targetId": pid, "actionType": action})
		hooks[action] = [3]string{id, name, tok}
		if l := whListed(t, "", id); Str(l, "targetName") != pname {
			t.Fatalf("project webhook targetName = %q, want %s", Str(l, "targetName"), pname)
		}
	}

	run := func(action string) {
		t.Helper()
		h := hooks[action]
		whWantLog(t, whRun(t, "0", h[0], h[1], h[2], "success", "1 succeeded, 0 failed, 0 skipped"), pid+": succeeded")
		if evs := whEvents(t, "webhook.trigger", h[1]); len(evs) != 1 || Str(evs[0], "severity") != "success" ||
			Str(evs[0], "description") != "Target type: project, action: "+action {
			t.Fatalf("webhook.trigger events of the %s webhook = %s", action, coreJSON(map[string]any{"items": evs}))
		}
	}
	run("up")
	if rt := runtime(); Str(rt, "status") != "running" || Str(rt, "runningCount") != "1" {
		t.Fatalf("project runtime after the up webhook = %v", rt)
	}
	run("restart")
	run("redeploy")
	if rt := runtime(); Str(rt, "status") != "running" {
		t.Fatalf("project runtime after the redeploy webhook = %v", rt)
	}
	run("down")
	if rt := runtime(); Str(rt, "runningCount") != "0" {
		t.Fatalf("project runtime after the down webhook = %v", rt)
	}
	if rows, _ := actList(t, "0", pname, nil); slices.ContainsFunc(rows, func(r map[string]any) bool {
		return Str(r, "resourceName") == pname && strings.HasPrefix(Str(r, "type"), "project_")
	}) {
		t.Fatalf("the webhooks of %s left activities of the project's own: %v", pname, rows)
	}
}

// whBySystem waits for a finished activity of each type in want on the
// local environment for the resource named name, each a success started by
// System, as the container actions of a webhook are (since Arcane v3.2.1,
// #5049).
func whBySystem(t *T, name string, want ...string) {
	t.Helper()
	acts := actFinished(t, "0", name, want...)
	for _, typ := range want {
		if a := acts[typ]; Str(a, "startedBy.username") != "System" || Str(a, "status") != "success" {
			t.Fatalf("%s activity of the webhook = %s", typ, coreJSON(a))
		}
	}
}

// whAgent: a webhook of the Agent environment is stored on the manager,
// listed only under that environment, and its restart is forwarded to the
// agent. Another environment's id does not reach it.
func whAgent(t *T) {
	envID := t.EnvID()
	platformPull(t, whImageName, whImageTag)
	ctrName := t.Name("ag-target")
	ctrID := whContainer(t, ctrName)
	name := t.Name("ag")
	id, tok := whCreate(t, map[string]any{"name": name, "targetType": "container", "targetId": ctrName, "actionType": "restart"})

	if l := whListed(t, envID, id); Str(l, "environmentId") != envID || Str(l, "targetName") != ctrName || Str(l, "targetId") != ctrName {
		t.Fatalf("webhook.list on the agent environment = %s", coreJSON(l))
	}
	if whListed(t, "0", id) != nil {
		t.Fatalf("webhook %s of environment %s listed under environment 0", id, envID)
	}
	mustFailWithStatus(t, "webhook.update", map[string]any{"environmentId": "0", "webhookId": id, "enabled": false}, false, 404)
	mustFailWithStatus(t, "webhook.delete", map[string]any{"environmentId": "0", "webhookId": id}, true, 404)

	before := Str(whStarted(t, ctrID), "state.startedAt")
	whFireAndWait(t, name, tok, "success")
	if got := whStarted(t, ctrID); Str(got, "state.startedAt") == before || Str(got, "state.running") != "true" {
		t.Fatalf("the agent webhook's restart left %s with startedAt %s (was %s)", ctrName, Str(got, "state.startedAt"), before)
	}
	whByAgent(t, envID, ctrName, "container_restart", "success")

	t.Must("webhook.update", map[string]any{"webhookId": id, "enabled": false})
	if Str(whListed(t, envID, id), "enabled") != "false" {
		t.Fatalf("webhook.update on the agent environment did not stick")
	}
	whRefused(t, tok, "webhook is disabled")
	t.MustConfirm("webhook.delete", map[string]any{"webhookId": id})
	if whListed(t, envID, id) != nil {
		t.Fatalf("webhook %s still listed after webhook.delete", id)
	}

	// An unknown GitOps sync on a remote environment: the agent's 404 comes
	// back inside a 500 (the local environment answers 404).
	msg := t.MustFail("webhook.create", map[string]any{
		"name": t.Name("ag-gitops"), "targetType": "gitops", "targetId": whUnknownID,
	}, false)
	if !strings.Contains(msg, "load remote sync: unexpected status code 404") || statusOf(msg) != 500 {
		t.Fatalf("webhook.create gitops on an unknown remote sync = %s, want 500 load remote sync", msg)
	}
}

// whGitOps: a GitOps sync webhook runs the sync, which records a new
// lastSyncAt.
func whGitOps(t *T, g *projGit) {
	platformPull(t, "busybox", "1.37")
	repo := projRepoCreate(t, g, "wh-repo")
	sname := t.Name("wh-sync")
	pname := sname + "-p"
	gitopsDestroyProject(t, pname)
	created := t.Must("gitops.create", map[string]any{
		"name": sname, "repositoryId": Str(repo, "id"), "branch": "main", "composePath": "stack/compose.yaml",
		"projectName": pname, "autoSync": false,
	})
	syncID := Str(created, "id")
	if syncID == "" || Str(created, "lastSyncStatus") != "success" {
		t.Fatalf("gitops.create = %v", created)
	}
	t.Cleanup("gitops.delete", map[string]any{"syncId": syncID})
	before := Str(t.Must("gitops.status", map[string]any{"syncId": syncID}), "lastSyncAt")

	name := t.Name("wh-gitops")
	id, tok := whCreate(t, map[string]any{"name": name, "targetType": "gitops", "targetId": syncID})
	if l := whListed(t, "", id); Str(l, "actionType") != "sync" || Str(l, "targetName") != sname {
		t.Fatalf("webhook.list entry of the GitOps webhook = %s", coreJSON(l))
	}
	ev := whFireAndWait(t, name, tok, "success")
	if Str(ev, "description") != "Target type: gitops, action: sync" {
		t.Fatalf("GitOps webhook.trigger event = %s", coreJSON(ev))
	}
	st := t.Must("gitops.status", map[string]any{"syncId": syncID})
	if after := Str(st, "lastSyncAt"); after == "" || after == before || Str(st, "lastSyncStatus") != "success" {
		t.Fatalf("gitops.status after the webhook = %v (lastSyncAt was %s)", st, before)
	}
}
