// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"
)

// Scenarios of the activity domain on Arcane v3.2.1: the activities a
// container's lifecycle actions record (also those a webhook triggers, since
// v3.2.1), list's filters, order and paging, a failed activity's error, the
// message log and its limit, the cancellation of a running stop, the records
// of a remote environment kept by its agent, and clear_history on an agent
// of the scenario's own (never on the estate's environments: other scenarios
// poll their finished activities there). Every list is filtered by the name
// of a container of the scenario, since other runs share the environments.

// actName is a resource name of this domain's v3 scenarios, unique to the
// run and surface: mcpe2e-activity-<run>-<surface>-<label>.
func actName(t *T, label string) string {
	return fmt.Sprintf("mcpe2e-activity-%s-%s-%s", runID, t.Surface[:3], label)
}

// actTermMark is the line actStubbornCmd logs when it receives SIGTERM.
const actTermMark = "mcpe2e-got-sigterm"

// actStubbornCmd is a PID 1 that ignores SIGTERM but logs actTermMark when
// it arrives (within a second, after the running sleep), so a stop waits for
// Docker's timeout (10 s, container.create cannot set another) and the
// scenario can see that Docker's stop is under way.
var actStubbornCmd = []any{"sh", "-c", "trap 'echo " + actTermMark + "' TERM; while true; do sleep 1; done"}

// actQuickCmd is a PID 1 that exits at once on SIGTERM.
var actQuickCmd = []any{"sh", "-c", "trap 'exit 0' TERM; while true; do sleep 1; done"}

// actContainer creates (and so starts) a labeled busybox container on envID
// (the scenario's default environment when empty) and deletes it at the end.
func actContainer(t *T, envID, name string, cmd []any) string {
	t.Helper()
	params := map[string]any{
		"name": name, "image": testImage, "cmd": cmd,
		"labels": map[string]any{"arcane-mcp-e2e": runID},
	}
	if envID != "" {
		params["environmentId"] = envID
	}
	id := Str(t.Must("container.create", params), "id")
	if id == "" {
		t.Fatalf("container.create %s returned no id", name)
	}
	del := map[string]any{"containerId": id, "force": true}
	if envID != "" {
		del["environmentId"] = envID
	}
	t.Cleanup("container.delete", del)
	return id
}

// actOn adds environmentId to args when envID is set.
func actOn(envID string, args map[string]any) map[string]any {
	if envID != "" {
		args["environmentId"] = envID
	}
	return args
}

// actLifecycle runs a container lifecycle action that must succeed.
func actLifecycle(t *T, envID, id, action string) {
	t.Helper()
	t.Must("container.lifecycle", actOn(envID, map[string]any{"action": action, "containerId": id}))
}

// actList is activity.list on envID filtered by search (a resource name of
// the scenario) plus extra filters.
func actList(t *T, envID, search string, extra map[string]any) (rows []map[string]any, data map[string]any) {
	t.Helper()
	p := actOn(envID, map[string]any{"search": search, "limit": 50})
	maps.Copy(p, extra)
	data = t.Must("activity.list", p)
	return Items(data), data
}

// actFinished waits until activity.list on envID shows, for the resource
// named search, one finished activity of each type in want, and returns
// them by type.
func actFinished(t *T, envID, search string, want ...string) map[string]map[string]any {
	t.Helper()
	got := map[string]map[string]any{}
	t.Eventually(60*time.Second, "finished activities "+strings.Join(want, ", ")+" of "+search, func() bool {
		rows, _ := actList(t, envID, search, nil)
		clear(got)
		for _, r := range rows {
			if st := Str(r, "status"); st != "queued" && st != "running" {
				got[Str(r, "type")] = r
			}
		}
		for _, w := range want {
			if got[w] == nil {
				return false
			}
		}
		return true
	})
	return got
}

// actTypes is the type of each row, in order.
func actTypes(rows []map[string]any) []string {
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, Str(r, "type"))
	}
	return out
}

// actMessages returns the messages of an activity.get answer.
func actMessages(got map[string]any) []map[string]any {
	return platformList(got, "messages")
}

// actCheckLog checks that the messages of activity actID are its own, have
// a known level and come oldest first.
func actCheckLog(t *T, actID string, msgs []map[string]any) {
	t.Helper()
	var prev time.Time
	for _, m := range msgs {
		at, err := time.Parse(time.RFC3339Nano, Str(m, "createdAt"))
		if err != nil || at.Before(prev) || Str(m, "activityId") != actID ||
			!slices.Contains([]string{"info", "success", "warning", "error"}, Str(m, "level")) {
			t.Fatalf("messages of %s out of order or malformed: %s", actID, coreJSON(msgs))
		}
		prev = at
	}
}

// actTermBudget bounds the wait for actTermMark: Docker kills the stubborn
// container 10 s after SIGTERM, and the cancel must land before that.
const actTermBudget = 8 * time.Second

// actRunning starts a stop of the stubborn container id (actStubbornCmd) on
// envID (actStartStop), waits for the container to log SIGTERM
// (actAwaitTerm), and returns the running container_stop activity with the
// channel the stop's outcome arrives on. A scenario that checks the running
// activity calls the two halves itself, with its checks in between, so that
// the cancel follows the mark at once.
func actRunning(t *T, envID, id, name string) (act map[string]any, done chan string) {
	t.Helper()
	act, done = actStartStop(t, envID, id, name)
	actAwaitTerm(t, envID, id, name, done)
	return act, done
}

// actStartStop starts a stop of the stubborn container id on envID in the
// background and waits for its running container_stop activity. Never
// cancel it before actAwaitTerm returns.
func actStartStop(t *T, envID, id, name string) (act map[string]any, done chan string) {
	t.Helper()
	done = make(chan string, 1)
	go func() {
		res, err := t.caller.Call(t.Ctx(), "container.lifecycle", actOn(envID, map[string]any{"action": "stop", "containerId": id}), false)
		switch {
		case err != nil:
			done <- err.Error()
		case res.IsError:
			done <- res.Text
		default:
			done <- "stopped"
		}
	}()
	t.Eventually(30*time.Second, "the running container_stop activity of "+name, func() bool {
		rows, _ := actList(t, envID, name, map[string]any{"status": "running", "type": "container_stop"})
		if len(rows) == 1 {
			act = rows[0]
		}
		return act != nil
	})
	return act, done
}

// actAwaitTerm waits, within actTermBudget, for the stubborn container id to
// log SIGTERM, which makes the cancel that follows deterministic.
//
// Arcane v3.2.1's handler stores the running row (StartActivity) before it
// registers the activity's cancel function (Track, pkg/activity/handler.go
// StartHandlerActivity), and activity.cancel of a row not registered yet
// takes the untracked path (activity/service.go CancelActivity): it marks the
// row cancelled and answers that snapshot, but the stop goes on, succeeds at
// Docker's timeout and CompleteActivity overwrites the status with success.
// A weekly run (http, individual) cancelled 7 ms
// after the stop began and hit that window. Docker sends SIGTERM only once
// ContainerStop runs, which the same goroutine reaches after Track, so a
// cancel sent after the mark reaches tracked work, several seconds before
// Docker kills the container: the trap logs within a second, each
// container.logs call takes about 2 s (Arcane's log stream drains before it
// closes) and Eventually waits a second between calls.
func actAwaitTerm(t *T, envID, id, name string, done chan string) {
	t.Helper()
	t.Eventually(actTermBudget, "SIGTERM in the log of "+name+" (Docker kills it 10 s after SIGTERM and the cancel must land first)", func() bool {
		actStopPending(t, done)
		logs := t.Must("container.logs", actOn(envID, map[string]any{"containerId": id, "tail": "5"}))
		return strings.Contains(Str(logs, "lines"), actTermMark)
	})
}

// actStopPending fails the scenario if the background stop has already
// returned: a cancel now would be late, whatever Arcane answered.
func actStopPending(t *T, done chan string) {
	t.Helper()
	select {
	case msg := <-done:
		t.Fatalf("the stop ended before the cancel (%q): Docker's 10 s stop timeout passed, the host is too slow", msg)
	default:
	}
}

// actCancel cancels the running stop act on envID (with a requestedBy that
// Arcane must ignore), checks the snapshot it answers, the stop's failure,
// the final status and the warning naming the canceller, and returns that
// name.
func actCancel(t *T, envID string, act map[string]any, done chan string) string {
	t.Helper()
	actID := Str(act, "id")
	actStopPending(t, done)
	snap := t.Must("activity.cancel", actOn(envID, map[string]any{"activityId": actID, "requestedBy": "mcp e2e"}))
	// The snapshot from before the cancellation: still running. A cancelled
	// snapshot means Arcane found no cancel function for the activity and
	// only marked the row (see actAwaitTerm), so the stop goes on.
	if Str(snap, "id") != actID || Str(snap, "type") != "container_stop" || Str(snap, "status") != "running" {
		t.Fatalf("activity.cancel answered %s, want the running snapshot of %s (a cancelled one means Arcane had no cancel "+
			"function for it: the cancel came before Track, or the stop ended just before the cancel)", coreJSON(snap), actID)
	}
	select {
	case msg := <-done:
		if !strings.Contains(strings.ToLower(msg), "cancel") {
			t.Fatalf("container.lifecycle stop after activity.cancel = %q, want a cancellation", msg)
		}
	case <-time.After(60 * time.Second):
		t.Fatalf("container.lifecycle stop did not return after activity.cancel")
	}
	var got map[string]any
	t.Eventually(30*time.Second, "the cancelled activity "+actID, func() bool {
		got = t.Must("activity.get", actOn(envID, map[string]any{"activityId": actID}))
		return Str(got, "activity.status") == "cancelled"
	})
	if Str(got, "activity.latestMessage") != "Cancelled by user" || Str(got, "activity.error") != "" {
		t.Fatalf("cancelled activity = %s, want latestMessage 'Cancelled by user' and no error", coreJSON(got["activity"]))
	}
	msgs := actMessages(got)
	actCheckLog(t, actID, msgs)
	var by string
	for i, m := range msgs {
		if s, ok := strings.CutPrefix(Str(m, "message"), "Cancellation requested by "); ok {
			// A warning, logged before the final message.
			if Str(m, "level") != "warning" || i == len(msgs)-1 {
				t.Fatalf("cancellation message %s is not a warning before the end: %s", coreJSON(m), coreJSON(msgs))
			}
			by = s
		}
	}
	if by == "" || strings.Contains(by, "mcp e2e") {
		t.Fatalf("cancellation warning names %q, want the caller (requestedBy is ignored): %s", by, coreJSON(got["messages"]))
	}
	// A finished activity cannot be cancelled again.
	if msg := t.MustFail("activity.cancel", actOn(envID, map[string]any{"activityId": actID}), false); !strings.Contains(msg, "not running") {
		t.Fatalf("second activity.cancel = %q, want 409 activity is not running", msg)
	}
	return by
}

// TestActivityV3_ListGet records a stop, a start and (through a webhook) a
// restart of a container of its own, and checks how activity.list lists,
// filters, orders and pages them, a failed stop's error, and activity.get's
// message log.
func TestActivityV3_ListGet(t *testing.T) {
	EachSurface(t, func(t *T) {
		if !volImage(t) {
			return
		}
		name := actName(t, "ls")
		id := actContainer(t, "", name, actQuickCmd)
		actLifecycle(t, "", id, "stop")
		actLifecycle(t, "", id, "start")

		// A webhook-triggered restart is an activity since v3.2.1 (#5049),
		// started by System.
		created := t.Must("webhook.create", map[string]any{
			"name": actName(t, "wh"), "targetType": "container", "targetId": id, "actionType": "restart",
		})
		whID, token := Str(created, "id"), Str(created, "token")
		if whID == "" || token == "" {
			t.Fatalf("webhook.create = %v", created)
		}
		t.Cleanup("webhook.delete", map[string]any{"webhookId": whID})
		// webhook.trigger confirms on every call: the action
		// stored with the webhook is not in its arguments.
		if fired := t.MustConfirm("webhook.trigger", map[string]any{"token": token}); Str(fired, "status") != "accepted" {
			t.Fatalf("webhook.trigger = %v", fired)
		}

		acts := actFinished(t, "", name, "container_stop", "container_start", "container_restart")
		actCheckFields(t, acts, id, name)
		actCheckQueries(t, name)
		actCheckStopLog(t, Str(acts["container_stop"], "id"))
		actCheckFailed(t)
	})
}

// actCheckFields checks the finished activities of the container id named
// name: the resource, the environment, the timing, and who started them
// (the API key's owner, System for the webhook's restart).
func actCheckFields(t *T, acts map[string]map[string]any, id, name string) {
	t.Helper()
	for typ, a := range acts {
		if Str(a, "status") != "success" || Str(a, "resourceType") != "container" || Str(a, "resourceId") != id ||
			Str(a, "resourceName") != name || Str(a, "durationMs") == "" || Str(a, "endedAt") == "" ||
			Str(a, "environmentId") != t.EnvID() || Str(a, "sourceEnvironmentId") != t.EnvID() || Str(a, "error") != "" {
			t.Fatalf("%s activity = %s", typ, coreJSON(a))
		}
		by := Str(a, "startedBy.username")
		switch {
		case typ == "container_restart" && by != "System":
			t.Fatalf("the webhook's restart was started by %q, want System: %s", by, coreJSON(a))
		case typ != "container_restart" && (by == "" || by == "System"):
			t.Fatalf("%s activity started by %q, want the API key's owner: %s", typ, by, coreJSON(a))
		}
	}
}

// actCheckQueries checks list's filters, order and paging on the stop,
// start and restart of the container named name.
func actCheckQueries(t *T, name string) {
	t.Helper()
	// Filters match exactly, a comma list is an IN: the types listed, in
	// the default order (finished ones newest first), or in the order sort
	// asks for.
	for _, c := range []struct {
		params map[string]any
		want   string
	}{
		{nil, "container_restart container_start container_stop"},
		{map[string]any{"type": "container_start,container_stop"}, "container_start container_stop"},
		{map[string]any{"type": "image_pull"}, ""},
		{map[string]any{"type": "container"}, ""},
		{map[string]any{"status": "success", "resourceType": "container"}, "container_restart container_start container_stop"},
		{map[string]any{"status": "failed,cancelled"}, ""},
		{map[string]any{"resourceType": "image"}, ""},
		{map[string]any{"sort": "startedAt", "order": "asc"}, "container_stop container_start container_restart"},
	} {
		if rows, _ := actList(t, "", name, c.params); strings.Join(actTypes(rows), " ") != c.want {
			t.Fatalf("activity.list %v lists %v, want [%s]", c.params, actTypes(rows), c.want)
		}
	}

	// Paging: no count without includeTotal, hasNextPage instead.
	one, first := actList(t, "", name, map[string]any{"limit": 1})
	if len(one) != 1 || coreNum(first, "pagination.totalItems") != -1 || Str(first, "pagination.hasNextPage") != "true" {
		t.Fatalf("limit 1 = %v, pagination %s", actTypes(one), coreJSON(first["pagination"]))
	}
	last, third := actList(t, "", name, map[string]any{"limit": 1, "start": 2})
	if len(last) != 1 || Str(last[0], "type") != "container_stop" || Str(third, "pagination.hasNextPage") != "false" {
		t.Fatalf("start 2 limit 1 = %v, pagination %s", actTypes(last), coreJSON(third["pagination"]))
	}
	if _, counted := actList(t, "", name, map[string]any{"limit": 2, "includeTotal": true}); coreNum(counted, "pagination.totalItems") != 3 ||
		coreNum(counted, "pagination.totalPages") != 2 {
		t.Fatalf("includeTotal pagination = %s, want 3 items in 2 pages", coreJSON(counted["pagination"]))
	}
}

// actCheckStopLog checks activity.get on the successful stop stopID: its
// message log oldest first, limit keeping the newest, and an unknown id.
func actCheckStopLog(t *T, stopID string) {
	t.Helper()
	got := t.Must("activity.get", map[string]any{"activityId": stopID})
	msgs := actMessages(got)
	// The start message is only the first latestMessage: a plain stop
	// logs its completion alone.
	if Str(got, "activity.id") != stopID || Str(got, "activity.type") != "container_stop" || Str(got, "activity.status") != "success" ||
		len(msgs) == 0 || Str(msgs[len(msgs)-1], "message") != "Container stopped" || Str(msgs[len(msgs)-1], "level") != "success" {
		t.Fatalf("activity.get %s = %s", stopID, coreJSON(got))
	}
	actCheckLog(t, stopID, msgs)
	newest := actMessages(t.Must("activity.get", map[string]any{"activityId": stopID, "limit": 1}))
	if len(newest) != 1 || Str(newest[0], "id") != Str(msgs[len(msgs)-1], "id") {
		t.Fatalf("activity.get limit 1 = %s, want the newest of %s", coreJSON(newest), coreJSON(msgs))
	}
	if msg := t.MustFail("activity.get", map[string]any{"activityId": "00000000-0000-4000-8000-000000000000"}, false); !strings.Contains(msg, "not found") {
		t.Fatalf("activity.get of an unknown id = %q", msg)
	}
}

// actCheckFailed checks a failed stop (no such container): the activity
// carries the error, and its latest message is the same text.
func actCheckFailed(t *T) {
	t.Helper()
	gone := actName(t, "gone")
	t.MustFail("container.lifecycle", map[string]any{"action": "stop", "containerId": gone}, false)
	failed := actFinished(t, "", gone, "container_stop")["container_stop"]
	if Str(failed, "status") != "failed" || Str(failed, "error") == "" || Str(failed, "latestMessage") != Str(failed, "error") ||
		Str(failed, "resourceId") != gone {
		t.Fatalf("failed activity = %s", coreJSON(failed))
	}
	if rows, _ := actList(t, "", gone, map[string]any{"status": "failed"}); len(rows) != 1 || Str(rows[0], "id") != Str(failed, "id") {
		t.Fatalf("status failed lists %v", rows)
	}
	if g := t.Must("activity.get", map[string]any{"activityId": Str(failed, "id")}); Str(g, "activity.error") != Str(failed, "error") {
		t.Fatalf("activity.get of the failed activity = %s", coreJSON(g))
	}
}

// TestActivityV3_Cancel cancels a running container stop on manager a's
// local environment: the answer is the running snapshot, the stop fails
// with a cancellation, the activity ends cancelled and its warning names
// the API key's owner, not requestedBy. Unknown and finished activities
// are refused.
func TestActivityV3_Cancel(t *testing.T) {
	EachSurface(t, func(t *T) {
		if !volImage(t) {
			return
		}
		name := actName(t, "stubborn")
		id := actContainer(t, "", name, actStubbornCmd)
		act, done := actRunning(t, "", id, name)
		owner := Str(act, "startedBy.displayName")
		if owner == "" {
			owner = Str(act, "startedBy.username")
		}
		if by := actCancel(t, "", act, done); by != owner {
			t.Fatalf("cancellation requested by %q, want the caller %q", by, owner)
		}
		if msg := t.MustFail("activity.cancel", map[string]any{"activityId": "00000000-0000-4000-8000-000000000000"}, false); !strings.Contains(msg, "not found") {
			t.Fatalf("activity.cancel of an unknown id = %q", msg)
		}
	})
}

// TestActivityV3_Remote runs a container's stop and start through the
// estate's agent environment: the agent records them, so they are listed
// and read with that environment's id and are absent from the manager's own
// local environment, though both manage the same daemon.
func TestActivityV3_Remote(t *testing.T) {
	EachSurfaceWith(t, Options{Env: Agent}, func(t *T) {
		if !volImage(t) {
			return
		}
		name := actName(t, "remote")
		id := actContainer(t, "", name, actQuickCmd)
		actLifecycle(t, "", id, "stop")
		actLifecycle(t, "", id, "start")
		acts := actFinished(t, "", name, "container_stop", "container_start")
		for typ, a := range acts {
			if Str(a, "status") != "success" || Str(a, "environmentId") != t.EnvID() || Str(a, "sourceEnvironmentId") != t.EnvID() ||
				Str(a, "resourceId") != id {
				t.Fatalf("remote %s activity = %s", typ, coreJSON(a))
			}
		}
		stopID := Str(acts["container_stop"], "id")
		got := t.Must("activity.get", map[string]any{"activityId": stopID})
		if Str(got, "activity.id") != stopID || Str(got, "activity.environmentId") != t.EnvID() || len(actMessages(got)) == 0 {
			t.Fatalf("remote activity.get = %s", coreJSON(got))
		}
		// Since Arcane v3.4.0 (#5408) the agent records the manager user
		// behind the forwarded request, the API key's owner here, not its
		// synthetic user agent.
		if me := Str(t.Must("auth.me", nil), "username"); me == "" || Str(got, "activity.startedBy.username") != me {
			t.Fatalf("remote activity started by %q, want the caller %q: %s", Str(got, "activity.startedBy.username"), me, coreJSON(got["activity"]))
		}
		// The manager keeps no copy: its local environment neither lists nor finds it.
		if rows, _ := actList(t, "0", name, nil); len(rows) != 0 {
			t.Fatalf("environment 0 lists the agent's activities: %v", actTypes(rows))
		}
		if msg := t.MustFail("activity.get", map[string]any{"activityId": stopID, "environmentId": "0"}, false); !strings.Contains(msg, "not found") {
			t.Fatalf("activity.get of the agent's activity on environment 0 = %q", msg)
		}
	})
}

// actAgent enrolls an Arcane agent of the test's own on the estate's daemon
// and returns its environment ID, or "" when the agent image cannot be
// pulled (excused as pv3Pull does). clear_history runs only there. The
// agent gets the precautions of the README's image and network notes: ports
// of its own on the host network, tmpfs for its data and staging, and a backup
// volume of its own.
func actAgent(t *testing.T) string {
	t.Helper()
	h := newT(t, "dynamic", Options{Env: Local})
	const repo = "ghcr.io/getarcaneapp/agent"
	if !pv3Pull(t, h, "", repo, estate.ArcaneVersion, true) {
		return ""
	}
	name := fmt.Sprintf("mcpe2e-activity-%s-agent", runID)
	envID := Str(h.Must("environment.create", map[string]any{"name": name}), "id")
	if envID == "" {
		t.Fatalf("environment.create %s returned no id", name)
	}
	h.Cleanup("environment.delete", map[string]any{"environmentId": envID})
	token := Str(h.Must("environment.deployment_snippets", map[string]any{"environmentId": envID}), "enrollmentToken")
	if token == "" {
		t.Fatalf("environment.deployment_snippets of %s returned no enrollmentToken", envID)
	}
	ctrID := Str(h.Must("container.create", actAgentContainer(name, repo+":"+estate.ArcaneVersion, token)), "id")
	if ctrID == "" {
		t.Fatalf("container.create %s returned no id", name)
	}
	// volumes=true removes the backup volume with the container.
	h.Cleanup("container.delete", map[string]any{"containerId": ctrID, "force": true, "volumes": true})
	online := func() bool {
		got := h.Call("environment.get", map[string]any{"environmentId": envID}, false)
		return !got.IsError && Str(got.Data, "status") == "online" && Str(got.Data, "connected") == "true"
	}
	for start := time.Now(); !online(); time.Sleep(time.Second) {
		if time.Since(start) > 90*time.Second {
			logs := h.Call("container.logs", map[string]any{"containerId": ctrID, "tail": "30"}, false)
			t.Fatalf("the activity agent %s did not come online, its logs: %s", envID, logs.Text)
		}
	}
	return envID
}

// actAgentContainer is the container.create request of actAgent's agent.
func actAgentContainer(name, image, token string) map[string]any {
	port := 45000 + 2*rand.IntN(4000)
	env := []any{
		"ARCANE_AGENT=true", "ARCANE_AGENT_TOKEN=" + token, "ARCANE_MANAGER_API_URL=http://arcane-a:3552",
		"ARCANE_ANALYTICS_ENABLED=false", "ARCANE_UPDATE_CHECK_ENABLED=false",
		"ARCANE_BACKUP_VOLUME_NAME=" + name + "-backups",
		fmt.Sprintf("ARCANE_PORT=%d", port), fmt.Sprintf("ARCANE_ACTOR_PORT=%d", port+1),
	}
	tmpfs := func(target string) map[string]any {
		return map[string]any{"type": "tmpfs", "source": "", "target": target}
	}
	return map[string]any{
		"name": name, "image": image, "env": env,
		"labels": map[string]any{"arcane-mcp-e2e": runID},
		"hostConfig": map[string]any{
			"networkMode": "host",
			"binds":       []any{"/var/run/docker.sock:/var/run/docker.sock"},
			"mounts": []any{
				tmpfs("/app/data"), tmpfs("/tmp"),
				map[string]any{"type": "volume", "source": name + "-backups", "target": "/backups"},
			},
		},
	}
}

// TestActivityV3_ClearHistory records finished activities on an agent of
// its own (a stop, a start and a cancelled stop, whose cancel the manager
// forwards to the agent), then clears that environment's history: refused
// without confirm with its ConfirmNote, the deleted count covers them, they
// are gone while an activity of the scenario on manager a's local
// environment stays, and a second clear deletes nothing.
func TestActivityV3_ClearHistory(t *testing.T) {
	own := actAgent(t)
	if own == "" {
		return
	}
	EachSurface(t, func(t *T) {
		if !volImage(t) {
			return
		}
		refusal := t.MustFail("activity.clear_history", map[string]any{"environmentId": own}, false)
		if !strings.Contains(refusal, "is destructive") || !strings.Contains(refusal, "not only the ones this conversation started") {
			t.Fatalf("activity.clear_history without confirm = %q, want the refusal with its ConfirmNote", refusal)
		}

		name := actName(t, "hist")
		id := actContainer(t, own, name, actQuickCmd)
		actLifecycle(t, own, id, "stop")
		actLifecycle(t, own, id, "start")
		// The same container through manager a's local environment: that
		// record must survive the clear of the agent's environment.
		actLifecycle(t, "0", id, "restart")

		stubborn := actName(t, "hist-stubborn")
		sid := actContainer(t, own, stubborn, actStubbornCmd)
		act, done := actRunning(t, own, sid, stubborn)
		// Since Arcane v3.4.2 (#5553) the agent names the manager user
		// behind the forwarded cancel, as the local environment names the
		// caller, where v3.4.1 named its synthetic user agent.
		owner := Str(act, "startedBy.displayName")
		if owner == "" {
			owner = Str(act, "startedBy.username")
		}
		if by := actCancel(t, own, act, done); owner == "" || owner == "agent" || by != owner {
			t.Fatalf("remote cancellation requested by %q, want the caller %q (the manager's forwarded request)", by, owner)
		}

		actFinished(t, own, name, "container_stop", "container_start")
		actFinished(t, "0", name, "container_restart")
		cleared := t.MustConfirm("activity.clear_history", map[string]any{"environmentId": own})
		if n := coreNum(cleared, "deleted"); n < 3 {
			t.Fatalf("activity.clear_history deleted %v, want at least the 3 finished activities: %s", n, coreJSON(cleared))
		}
		for _, s := range []string{name, stubborn} {
			if rows, _ := actList(t, own, s, nil); len(rows) != 0 {
				t.Fatalf("after clear_history the agent still lists %s: %s", s, coreJSON(rows))
			}
		}
		if rows, _ := actList(t, "0", name, nil); len(rows) != 1 || Str(rows[0], "type") != "container_restart" {
			t.Fatalf("clear_history of the agent's environment touched environment 0: %v", actTypes(rows))
		}
		if again := t.MustConfirm("activity.clear_history", map[string]any{"environmentId": own}); coreNum(again, "deleted") != 0 {
			t.Fatalf("second activity.clear_history = %s, want deleted 0", coreJSON(again))
		}
	})
}
