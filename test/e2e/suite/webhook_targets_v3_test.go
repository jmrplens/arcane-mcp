// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
)

// Scenarios of the webhook targets Arcane v3.4.0 added (#5389,
// webhook/targets.go and workflow.go at v3.4.1): several projects or GitOps
// syncs in one webhook, every one of them, the filters of a GitOps webhook,
// the rights a trigger runs with, and the variable provider target. A
// project or gitops webhook reports a run in a job_run activity of its own.
//
// A webhook with targetMode all acts on every project of its environment,
// so it is created and fired only on an agent of this test's own (upAgent),
// whose projects directory is a tmpfs: never on an environment of the
// estate. targetMode repository stays within the scenario's own repository.

// whUnknownID is a well-formed ID that no resource has.
const whUnknownID = "8d6b1f0e-5a3c-4f1e-9a57-3b7c2d1e0f42"

// TestWebhookV3_Targets covers webhooks with several projects or all of
// them, the owner whose rights a trigger uses and the provider target.
func TestWebhookV3_Targets(t *testing.T) {
	t.Run("selected", func(t *testing.T) { EachSurface(t, whSelected) })
	t.Run("owner", func(t *testing.T) { EachSurface(t, whOwner) })
	envID := upAgent(t, "wh")
	if envID == "" {
		return
	}
	t.Run("all", func(t *testing.T) { EachSurface(t, func(t *T) { whAll(t, envID) }) })
	t.Run("provider", func(t *testing.T) { EachSurface(t, func(t *T) { whProvider(t, envID) }) })
}

// whCompose is a one-service project that runs until it is stopped.
func whCompose() string {
	return "services:\n  app:\n    image: " + whImage + "\n    command: [\"sh\", \"-c\", \"" + whTrap + "\"]\n    labels:\n      " +
		platformLabel + ": \"" + runID + "\"\n"
}

// whCreateMany is whCreate for a webhook that reaches every project or
// sync: the plain call is refused with the note, the confirmed one creates
// it.
func whCreateMany(t *T, params map[string]any) (id, token string) {
	t.Helper()
	whNeedsConfirm(t, "webhook.create", params, "is destructive when targetMode is")
	created := t.MustConfirm("webhook.create", params)
	id, token = Str(created, "id"), Str(created, "token")
	if len(id) != 36 || len(token) != whTokenLen || Str(created, "targetMode") != params["targetMode"] || Str(created, "targetId") != "" {
		t.Fatalf("webhook.create(%v) = %v", params, created)
	}
	del := map[string]any{"webhookId": id}
	if env, ok := params["environmentId"]; ok {
		del["environmentId"] = env
	}
	platformCleanup(t, "webhook.delete", del)
	return id, token
}

// whNeedsConfirm checks that a call is refused without confirm, with the
// condition and the note about the many targets.
func whNeedsConfirm(t *T, id string, params map[string]any, condition string) {
	t.Helper()
	msg := t.MustFail(id, params, false)
	for _, want := range []string{condition, "ones added later included", "needs no other credential"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("%s(%v) without confirm = %s, want %q", id, params, msg, want)
		}
	}
}

// whRuns lists the job_run activities of the webhook name on envID.
func whRuns(t *T, envID, name string) []map[string]any {
	t.Helper()
	rows, _ := actList(t, envID, name, map[string]any{"type": "job_run"})
	return slices.DeleteFunc(rows, func(r map[string]any) bool { return Str(r, "resourceName") != name })
}

// whRun fires token and waits for the job_run activity of that run on envID
// to end with the status and the count of targets wanted ("1 succeeded, 0
// failed, 1 skipped"). It returns the activity's log, one text with a line
// per message.
func whRun(t *T, envID, id, name, token, status, outcome string) string {
	t.Helper()
	seen := map[string]bool{}
	for _, r := range whRuns(t, envID, name) {
		seen[Str(r, "id")] = true
	}
	whFire(t, token)
	var run map[string]any
	t.Eventually(180*time.Second, "the job_run activity of "+name, func() bool {
		for _, r := range whRuns(t, envID, name) {
			if st := Str(r, "status"); !seen[Str(r, "id")] && st != "queued" && st != "running" {
				run = r
				return true
			}
		}
		return false
	})
	got := t.Must("activity.get", map[string]any{"environmentId": envID, "activityId": Str(run, "id")})
	var log strings.Builder
	for _, m := range actMessages(got) {
		fmt.Fprintln(&log, Str(m, "message"))
	}
	if Str(run, "status") != status || Str(run, "latestMessage") != outcome || Str(run, "resourceType") != "webhook" ||
		Str(run, "resourceId") != id {
		t.Fatalf("job_run activity of %s = %s, want %s %q, its log:\n%s", name, coreJSON(run), status, outcome, log.String())
	}
	if status == "failed" && Str(run, "error") != outcome {
		t.Fatalf("failed job_run activity of %s has error %q, want %q", name, Str(run, "error"), outcome)
	}
	return log.String()
}

// whWantLog checks the lines of a run's log.
func whWantLog(t *T, log string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(log, w) {
			t.Fatalf("the run's log lacks %q:\n%s", w, log)
		}
	}
}

// whWantTargets checks the target fields of a webhook as listed.
func whWantTargets(t *T, envID, id string, want map[string]string) {
	t.Helper()
	l := whListed(t, envID, id)
	for field, v := range want {
		if got := Str(l, field); got != v {
			t.Fatalf("webhook.list %s = %q, want %q: %s", field, got, v, coreJSON(l))
		}
	}
}

// whIDs is a resourceIds list as Str renders it: Arcane sorts the IDs.
func whIDs(ids ...string) string {
	slices.Sort(ids)
	return `["` + strings.Join(ids, `","`) + `"]`
}

// whSelected: one webhook for several projects, the refusals of targets
// that do not fit, a run with a failed target, and the targets changed by
// webhook.update.
func whSelected(t *T) {
	platformPull(t, whImageName, whImageTag)
	n1, n2 := t.Name("ts-a"), t.Name("ts-b")
	p1 := Str(projCreate(t, n1, whCompose(), "", nil, nil), "id")
	p2 := Str(projCreate(t, n2, whCompose(), "", nil, nil), "id")
	whTargetRefusals(t, p1)

	name := t.Name("ts")
	id, tok := whCreate(t, map[string]any{"name": name, "targetType": "project", "actionType": "up", "targetMode": "selected", "resourceIds": []any{p2, p1}})
	whWantTargets(t, "", id, map[string]string{"targetMode": "selected", "resourceIds": whIDs(p1, p2), "targetId": "", "targetName": ""})
	whWantLog(t, whRun(t, "0", id, name, tok, "success", "2 succeeded, 0 failed, 0 skipped"), p1+": succeeded", p2+": succeeded")
	for _, p := range []string{p1, p2} {
		if rt := t.Must("project.runtime", map[string]any{"projectId": p}); Str(rt, "status") != "running" {
			t.Fatalf("project %s after the webhook of both = %v", p, rt)
		}
	}
	// One event per target, and no activity for the projects' own actions.
	evs := whEvents(t, "webhook.trigger", name)
	of := func(p string) bool {
		return slices.ContainsFunc(evs, func(e map[string]any) bool { return Str(e, "metadata.targetId") == p })
	}
	if len(evs) != 2 || !of(p1) || !of(p2) {
		t.Fatalf("webhook.trigger events of a run on two projects = %s", coreJSON(map[string]any{"items": evs}))
	}
	for _, n := range []string{n1, n2} {
		if rows, _ := actList(t, "0", n, map[string]any{"type": "project_deploy"}); len(rows) != 0 {
			t.Fatalf("the webhook's deploy of %s left an activity of its own: %v", n, rows)
		}
	}

	// A project ID is not checked when it is set: the run fails for it, and
	// still acts on the other.
	t.Must("webhook.update", map[string]any{"webhookId": id, "resourceIds": []any{p1, whUnknownID}})
	whWantTargets(t, "", id, map[string]string{"targetMode": "selected", "resourceIds": whIDs(p1, whUnknownID), "targetId": ""})
	whWantLog(t, whRun(t, "0", id, name, tok, "failed", "1 succeeded, 1 failed, 0 skipped"), p1+": succeeded", whUnknownID+": failed: project up failed:")

	// One target again: it is listed with its name.
	t.Must("webhook.update", map[string]any{"webhookId": id, "targetId": p2})
	whWantTargets(t, "", id, map[string]string{"targetMode": "selected", "resourceIds": whIDs(p2), "targetId": p2, "targetName": n2})
	log := whRun(t, "0", id, name, tok, "success", "1 succeeded, 0 failed, 0 skipped")
	whWantLog(t, log, p2+": succeeded")
	if strings.Contains(log, p1) {
		t.Fatalf("the run of one project names the other:\n%s", log)
	}
	// A filter of GitOps webhooks changes nothing on a project one.
	if msg := t.MustFail("webhook.update", map[string]any{"webhookId": id, "branch": "main"}, false); statusOf(msg) != 400 ||
		!strings.Contains(msg, "invalid webhook target mode, resource IDs or GitOps filters") {
		t.Fatalf("webhook.update with a branch on a project webhook = %s", msg)
	}
	whWantTargets(t, "", id, map[string]string{"targetId": p2, "branch": ""})
}

// whTargetRefusals: the combinations of targets webhook.create refuses.
func whTargetRefusals(t *T, projectID string) {
	t.Helper()
	const scope = "invalid webhook target mode, resource IDs or GitOps filters"
	refused := []struct {
		params  map[string]any
		confirm bool
		status  int
		want    string
	}{
		{map[string]any{"targetType": "updater", "resourceIds": []any{projectID}}, false, 400, scope},
		{map[string]any{"targetType": "project", "targetId": projectID, "branch": "main"}, false, 400, scope},
		{map[string]any{"targetType": "project", "targetId": projectID, "resourceIds": []any{whUnknownID}}, false, 400, scope},
		{map[string]any{"targetType": "project", "targetMode": "selected"}, false, 400, "target ID is required"},
		{map[string]any{"targetType": "project", "targetMode": "all", "targetId": projectID}, true, 400, scope},
		{map[string]any{"targetType": "gitops", "targetMode": "repository"}, true, 400, scope},
		{map[string]any{"targetType": "gitops", "targetMode": "repository", "repositoryId": whUnknownID}, true, 404, "git repository not found"},
		{map[string]any{"targetType": "gitops", "resourceIds": []any{whUnknownID, projectID}}, false, 404, "webhook target not found in this environment"},
		{map[string]any{"targetType": "provider", "targetId": whUnknownID}, false, 404, "provider not found"},
	}
	for _, r := range refused {
		r.params["name"] = t.Name("ts-x")
		msg := t.MustFail("webhook.create", r.params, r.confirm)
		if statusOf(msg) != r.status || !strings.Contains(msg, r.want) {
			t.Fatalf("webhook.create(%v) = %s, want %d %q", r.params, msg, r.status, r.want)
		}
	}
}

// whOwner: a project webhook runs with the rights of the API key that
// created it, so it fails once the key is gone, and whoever changes its
// targets takes it over. The webhook of a container fails too, and as it has
// no targets to change it must be created again.
func whOwner(t *T) {
	platformPull(t, whImageName, whImageTag)
	pname := t.Name("ow")
	pid := Str(projCreate(t, pname, whCompose(), "", nil, nil), "id")
	ctr := t.Name("ow-ctr")
	whContainer(t, ctr)
	key := akCreate(t, map[string]any{"name": t.Name("ow-key"), "permissions": []any{
		akGrant("webhooks:create", "0"), akGrant("webhooks:list", "0"), akGrant("projects:deploy", "0"), akGrant("containers:restart", "0"),
	}})
	as := identityAs(t, arcane.Options{APIKey: Str(key, "key")})

	// The key lacks the permission of the action.
	if msg := as.MustFail("webhook.create", map[string]any{"name": t.Name("ow-x"), "targetType": "project", "targetId": pid, "actionType": "down"}, false); statusOf(msg) != 403 ||
		!strings.Contains(msg, "you do not have permission to run this webhook action") {
		t.Fatalf("webhook.create of an action the key may not run = %s", msg)
	}
	name, cname := t.Name("ow-wh"), t.Name("ow-cwh")
	created := as.Must("webhook.create", map[string]any{"name": name, "targetType": "project", "targetId": pid, "actionType": "up"})
	id, tok := Str(created, "id"), Str(created, "token")
	platformCleanup(t, "webhook.delete", map[string]any{"webhookId": id})
	ctrHook := as.Must("webhook.create", map[string]any{"name": cname, "targetType": "container", "targetId": ctr, "actionType": "restart"})
	platformCleanup(t, "webhook.delete", map[string]any{"webhookId": Str(ctrHook, "id")})
	whRun(t, "0", id, name, tok, "success", "1 succeeded, 0 failed, 0 skipped")

	t.MustConfirm("api_key.delete", map[string]any{"id": Str(key, "id")})
	events := len(whEvents(t, "webhook.trigger", name))
	whWantLog(t, whRun(t, "0", id, name, tok, "failed", "0 succeeded, 1 failed, 0 skipped"), pid+": failed: failed to load requesting API key")
	if n := len(whEvents(t, "webhook.trigger", name)); n != events {
		t.Fatalf("a target refused before its action ran recorded %d event(s), want none", n-events)
	}
	started := Str(whStarted(t, ctr), "state.startedAt")
	if ev := whFireAndWait(t, cname, Str(ctrHook, "token"), "error"); !strings.Contains(Str(ev, "description"), "failed to load requesting API key") {
		t.Fatalf("webhook.trigger event of a container webhook whose key is gone = %s", coreJSON(ev))
	}
	if now := Str(whStarted(t, ctr), "state.startedAt"); started == "" || now != started {
		t.Fatalf("the refused container webhook restarted %s: started at %q, now %q", ctr, started, now)
	}
	if msg := t.MustFail("webhook.update", map[string]any{"webhookId": Str(ctrHook, "id"), "targetId": ctr}, false); statusOf(msg) != 400 ||
		!strings.Contains(msg, "invalid webhook target mode, resource IDs or GitOps filters") {
		t.Fatalf("webhook.update of a container webhook's target = %s, want 400", msg)
	}
	t.MustConfirm("webhook.delete", map[string]any{"webhookId": Str(ctrHook, "id")})
	again := t.Must("webhook.create", map[string]any{"name": cname, "targetType": "container", "targetId": ctr, "actionType": "restart"})
	platformCleanup(t, "webhook.delete", map[string]any{"webhookId": Str(again, "id")})
	whFireAndWait(t, cname, Str(again, "token"), "success")

	// Enabling it does not change the owner, setting its targets does.
	t.Must("webhook.update", map[string]any{"webhookId": id, "enabled": true})
	whRun(t, "0", id, name, tok, "failed", "0 succeeded, 1 failed, 0 skipped")
	t.Must("webhook.update", map[string]any{"webhookId": id, "targetId": pid})
	whRun(t, "0", id, name, tok, "success", "1 succeeded, 0 failed, 0 skipped")
}

// whAll: webhooks of every project of envID, an agent of this test's own:
// the confirmation, a project created after the webhook included, an
// archived one that fails, the activities the agent records for the actions
// forwarded to it, and the mode set by webhook.update.
//
// On a remote environment the manager reads the agent's deploy stream, one
// JSON document per line, so a project up succeeds when the agent's deploy
// did and fails with the agent's own error (webhook/service.go:884,
// :935-938, :953-963, pkg/activity/handler.go:167-186 at v3.4.2). v3.4.1
// decoded the stream as one document and reported every up as failed with
// failed to decode response body.
func whAll(t *T, envID string) {
	platformPull(t, whImageName, whImageTag)
	// Nothing but the scenario's projects may be there: the webhooks act on
	// all of them.
	refs := func() []map[string]any {
		return Items(t.Must("project.references", map[string]any{"environmentId": envID}))
	}
	if l := refs(); len(l) != 0 {
		t.Fatalf("the test's own agent already has projects: %v", l)
	}
	n1, n2 := t.Name("al-a"), t.Name("al-b")
	p1 := pv3Create(t, envID, n1, whCompose(), "")
	upName, name := t.Name("al-up"), t.Name("al-re")
	upID, upTok := whCreateMany(t, whOn(envID, map[string]any{"name": upName, "targetType": "project", "actionType": "up", "targetMode": "all"}))
	id, tok := whCreateMany(t, whOn(envID, map[string]any{"name": name, "targetType": "project", "actionType": "restart", "targetMode": "all"}))
	whWantTargets(t, envID, id, map[string]string{"targetMode": "all", "resourceIds": "[]", "targetId": "", "targetName": ""})
	p2 := pv3Create(t, envID, n2, whCompose(), "")
	if l := refs(); len(l) != 2 || FindItem(l, "id", p1) == nil || FindItem(l, "id", p2) == nil {
		t.Fatalf("project.references of the test's own agent = %v", l)
	}

	// v3.4.1 answered 0 succeeded, 2 failed with failed to decode response body.
	whWantLog(t, whRun(t, envID, upID, upName, upTok, "success", "2 succeeded, 0 failed, 0 skipped"), p1+": succeeded", p2+": succeeded")
	for p, n := range map[string]string{p1: n1, p2: n2} {
		if rt := t.Must("project.runtime", whOn(envID, map[string]any{"projectId": p})); Str(rt, "status") != "running" {
			t.Fatalf("project %s after the webhook of all = %v", p, rt)
		}
		whByAgent(t, envID, n, "project_deploy", "success")
	}
	whWantLog(t, whRun(t, envID, id, name, tok, "success", "2 succeeded, 0 failed, 0 skipped"), p1+": succeeded", p2+": succeeded")
	whByAgent(t, envID, n1, "project_restart", "success")
	// An archived project is one of them, and fails.
	t.MustConfirm("project.lifecycle", whOn(envID, map[string]any{"projectId": p2, "action": "down"}))
	t.Must("project.lifecycle", whOn(envID, map[string]any{"projectId": p2, "action": "archive"}))
	whWantLog(t, whRun(t, envID, id, name, tok, "failed", "1 succeeded, 1 failed, 0 skipped"), p1+": succeeded", p2+": failed: project restart failed:")
	// An up the agent refuses fails with the agent's reason, the other one
	// succeeds. v3.4.1 answered 0 succeeded, 2 failed with failed to decode
	// response body for both.
	whWantLog(t, whRun(t, envID, upID, upName, upTok, "failed", "1 succeeded, 1 failed, 0 skipped"),
		p1+": succeeded", p2+": failed: project up failed: project is archived")
	if a := whByAgent(t, envID, n2, "project_deploy", "failed"); !strings.Contains(Str(a, "error"), "project is archived") {
		t.Fatalf("project_deploy activity of the archived project = %s", coreJSON(a))
	}
	whArchivedUpdate(t, envID, p2, n2)

	// Back to one project: the target comes in the same call, or 400.
	if msg := t.MustFail("webhook.update", whOn(envID, map[string]any{"webhookId": id, "targetMode": "selected"}), false); statusOf(msg) != 400 ||
		!strings.Contains(msg, "target ID is required") {
		t.Fatalf("webhook.update targetMode selected without a target = %s", msg)
	}
	t.Must("webhook.update", whOn(envID, map[string]any{"webhookId": id, "targetMode": "selected", "targetId": p1}))
	whWantTargets(t, envID, id, map[string]string{"targetMode": "selected", "targetId": p1, "targetName": n1})
	whNeedsConfirm(t, "webhook.update", whOn(envID, map[string]any{"webhookId": id, "targetMode": "all"}), "is destructive when targetMode is")
	whWantTargets(t, envID, id, map[string]string{"targetMode": "selected", "targetId": p1})
	t.MustConfirm("webhook.update", whOn(envID, map[string]any{"webhookId": id, "targetMode": "all"}))
	whWantTargets(t, envID, id, map[string]string{"targetMode": "all", "targetId": "", "resourceIds": "[]"})
	t.MustConfirm("webhook.delete", whOn(envID, map[string]any{"webhookId": id}))

	// A single GitOps sync is looked up on the agent: its 404 comes back
	// inside a 500, on update as on create (whAgent).
	syncs, _ := whCreateMany(t, whOn(envID, map[string]any{"name": t.Name("al-sync"), "targetType": "gitops", "targetMode": "all"}))
	if msg := t.MustFail("webhook.update", whOn(envID, map[string]any{"webhookId": syncs, "targetMode": "selected", "targetId": whUnknownID}), false); statusOf(msg) != 500 ||
		!strings.Contains(msg, "load remote sync: unexpected status code 404") {
		t.Fatalf("webhook.update to an unknown remote sync = %s, want 500 load remote sync", msg)
	}
}

// whArchivedUpdate: an update webhook does not refuse an archived project
// as the other actions do. It fails while the project has no containers,
// and runs on the ones it has, stopped or not. The project comes archived
// and without containers, and is left archived.
func whArchivedUpdate(t *T, envID, projectID, projectName string) {
	t.Helper()
	name := t.Name("al-img")
	id, tok := whCreate(t, whOn(envID, map[string]any{"name": name, "targetType": "project", "targetId": projectID}))
	whWantLog(t, whRun(t, envID, id, name, tok, "failed", "0 succeeded, 1 failed, 0 skipped"),
		projectID+": failed: project update failed:", "no compose-managed containers matched the requested resources")

	lifecycle := func(action string) {
		t.Helper()
		t.Must("project.lifecycle", whOn(envID, map[string]any{"projectId": projectID, "action": action}))
	}
	lifecycle("unarchive")
	t.Must("project.deploy", whOn(envID, map[string]any{"action": "up", "projectId": projectID}))
	t.Must("container.lifecycle", whOn(envID, map[string]any{"action": "stop", "containerId": projectName + "-app-1"}))
	lifecycle("archive")
	whWantLog(t, whRun(t, envID, id, name, tok, "success", "1 succeeded, 0 failed, 0 skipped"), projectID+": succeeded")
}

// whByAgent waits for an activity of type typ and that status on envID, a
// remote environment, for the resource named name, recorded by its agent for
// an action a webhook forwarded to it, and returns it.
func whByAgent(t *T, envID, name, typ, status string) map[string]any {
	t.Helper()
	var got map[string]any
	t.Eventually(60*time.Second, "a "+status+" "+typ+" activity of "+name, func() bool {
		rows, _ := actList(t, envID, name, map[string]any{"type": typ, "status": status})
		i := slices.IndexFunc(rows, func(r map[string]any) bool { return Str(r, "resourceName") == name })
		if i < 0 {
			return false
		}
		got = rows[i]
		return true
	})
	if Str(got, "startedBy.username") != "agent" {
		t.Fatalf("%s activity of the webhook = %s, want it started by agent", typ, coreJSON(got))
	}
	return got
}

// whProvider: a webhook that refreshes a variable provider, whose scope is
// envID, an agent of this test's own, since a provider that cannot be read
// may stop deploys there.
func whProvider(t *T, envID string) {
	web := identityStartWeb(t, "wh-src", "")
	web.Put("secrets.json", []byte(`{"WH_ONE":"1"}`), false)
	created := t.Must("variable.provider_create", map[string]any{
		"name": t.Name("wh-prov"), "presetId": "generic-http-json", "keyPrefix": "U2_", "environmentIds": []any{envID},
		"inputs": map[string]any{"baseUrl": web.Base, "endpoint": "/secrets.json"},
	})
	provID := Str(created, "provider.id")
	if provID == "" || Str(created, "provider.lastKeys") != `["U2_WH_ONE"]` {
		t.Fatalf("variable.provider_create = %v", created)
	}
	t.Cleanup("variable.provider_delete", map[string]any{"id": provID})

	// Only on the local environment.
	if msg := t.MustFail("webhook.create", map[string]any{"environmentId": envID, "name": t.Name("pr-x"), "targetType": "provider", "targetId": provID}, false); statusOf(msg) != 400 ||
		!strings.Contains(msg, "create them on the local environment") {
		t.Fatalf("webhook.create of a provider on a remote environment = %s", msg)
	}
	name := t.Name("pr")
	id, tok := whCreate(t, map[string]any{"name": name, "targetType": "provider", "targetId": provID})
	whWantTargets(t, "", id, map[string]string{"actionType": "refresh", "targetId": provID, "targetName": t.Name("wh-prov"), "targetMode": ""})

	web.Put("secrets.json", []byte(`{"WH_ONE":"1","WH_TWO":"2"}`), false)
	if ev := whFireAndWait(t, name, tok, "success"); Str(ev, "description") != "Target type: provider, action: refresh" {
		t.Fatalf("provider webhook.trigger event = %s", coreJSON(ev))
	}
	if p := t.Must("variable.provider_get", map[string]any{"id": provID}); Str(p, "lastKeys") != `["U2_WH_ONE","U2_WH_TWO"]` {
		t.Fatalf("the provider after its webhook = %v", p)
	}
	web.Exec("rm /www/secrets.json")
	if ev := whFireAndWait(t, name, tok, "error"); !strings.HasPrefix(Str(ev, "description"), "provider refresh failed: failed to refresh provider") {
		t.Fatalf("failed provider webhook.trigger event = %s", coreJSON(ev))
	}
	// A provider webhook leaves no job_run activity.
	if runs := whRuns(t, "0", name); len(runs) != 0 {
		t.Fatalf("a provider webhook left a job_run activity: %v", runs)
	}
}

// whGitOpsTargets: a webhook of every sync of the scenario's own
// repository, with its branch, changed files and disabled filters, moved to
// another repository with a confirmation, and one whose sync is gone.
func whGitOpsTargets(t *T, g *projGit) {
	b1, b2 := "wh-one-"+t.Surface, "wh-two-"+t.Surface
	gitopsBranch(t, g, b1)
	gitopsBranch(t, g, b2)
	repoID := Str(projRepoCreate(t, g, "wt-repo"), "id")
	s1, s2 := whSync(t, repoID, "wt-one", b1), whSync(t, repoID, "wt-two", b2)

	name := t.Name("wt")
	id, tok := whCreateMany(t, map[string]any{"name": name, "targetType": "gitops", "targetMode": "repository", "repositoryId": repoID})
	whWantTargets(t, "", id, map[string]string{
		"targetMode": "repository", "repositoryId": repoID, "actionType": "sync", "branch": "", "skipDisabled": "false", "changedFilesOnly": "false",
	})
	whWantLog(t, whRun(t, "0", id, name, tok, "success", "2 succeeded, 0 failed, 0 skipped"), s1+": succeeded", s2+": succeeded")

	// The filters narrow the webhook, so they need no confirmation.
	update := func(fields map[string]any) {
		t.Helper()
		fields["webhookId"] = id
		t.Must("webhook.update", fields)
	}
	update(map[string]any{"branch": b2})
	whWantLog(t, whRun(t, "0", id, name, tok, "success", "1 succeeded, 0 failed, 1 skipped"), s1+": skipped", s2+": succeeded")
	update(map[string]any{"branch": "", "changedFilesOnly": true})
	whWantTargets(t, "", id, map[string]string{"branch": "", "changedFilesOnly": "true", "repositoryId": repoID})
	events := len(whEvents(t, "webhook.trigger", name))
	whRun(t, "0", id, name, tok, "success", "0 succeeded, 0 failed, 2 skipped")
	if n := len(whEvents(t, "webhook.trigger", name)); n != events {
		t.Fatalf("skipped syncs recorded %d event(s), want none", n-events)
	}
	gitopsCommitCompose(t, g, b1, gitopsCompose("wh-changed"))
	whWantLog(t, whRun(t, "0", id, name, tok, "success", "1 succeeded, 0 failed, 1 skipped"), s1+": succeeded", s2+": skipped")
	// The syncs run only when asked: skipDisabled leaves both out.
	update(map[string]any{"skipDisabled": true, "changedFilesOnly": false})
	whRun(t, "0", id, name, tok, "success", "0 succeeded, 0 failed, 2 skipped")

	// Another repository: confirmed, though the mode stays.
	other := Str(projRepoCreate(t, g, "wt-other"), "id")
	move := map[string]any{"webhookId": id, "repositoryId": other}
	whNeedsConfirm(t, "webhook.update", move, "is destructive when repositoryId is passed")
	whWantTargets(t, "", id, map[string]string{"repositoryId": repoID})
	t.MustConfirm("webhook.update", move)
	whWantTargets(t, "", id, map[string]string{"targetMode": "repository", "repositoryId": other, "skipDisabled": "true"})

	// A webhook whose sync is gone can be disabled, not enabled.
	gone, _ := whCreate(t, map[string]any{"name": t.Name("wt-gone"), "targetType": "gitops", "targetId": s2})
	t.MustConfirm("gitops.delete", map[string]any{"syncId": s2})
	t.Must("webhook.update", map[string]any{"webhookId": gone, "enabled": false})
	if msg := t.MustFail("webhook.update", map[string]any{"webhookId": gone, "enabled": true}, false); statusOf(msg) != 404 ||
		!strings.Contains(msg, "webhook target not found in this environment") {
		t.Fatalf("webhook.update enabling a webhook whose sync is gone = %s", msg)
	}
	whWantTargets(t, "", gone, map[string]string{"enabled": "false", "targetId": s2, "targetName": ""})
}

// whSync creates a compose sync of branch that runs only when asked, and
// removes it and its project when the scenario ends.
func whSync(t *T, repoID, label, branch string) string {
	t.Helper()
	name := t.Name(label)
	gitopsDestroyProject(t, name+"-p")
	created := t.Must("gitops.create", map[string]any{
		"name": name, "repositoryId": repoID, "branch": branch, "composePath": "stack/compose.yaml",
		"projectName": name + "-p", "autoSync": false,
	})
	id := Str(created, "id")
	if id == "" || Str(created, "lastSyncStatus") != "success" {
		t.Fatalf("gitops.create = %v", created)
	}
	platformCleanup(t, "gitops.delete", map[string]any{"syncId": id})
	return id
}
