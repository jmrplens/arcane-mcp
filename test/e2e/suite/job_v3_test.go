// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"regexp"
	"strings"
	"testing"
	"time"
)

// jobSafe is the job the scenarios run: a manual run of it changes nothing
// but a cached Docker API version.
const jobSafe = "docker-client-refresh"

// jobSlow is the job a second run is queued behind and cancelled: a run of
// it takes about 0.3 s and reads only the local database.
const jobSlow = "vulnerability-risk"

// jobProviders reads the variable providers again (Arcane v3.4.1). A run
// changes no stored value: it fetches what each provider serves now, as the
// hourly one does.
const jobProviders = "provider-refresh"

// jobSampler is the worker that records the metrics history (Arcane
// v3.4.0), which can only be restarted.
const jobSampler = "metrics-sampler"

// jobIntervals are the ten fields of job.schedules_get on Arcane v3.2.1
// (job/service.go:117-130).
var jobIntervals = []string{
	"environmentHealthInterval", "eventCleanupInterval", "expiredSessionsCleanupInterval",
	"autoUpdateInterval", "dockerClientRefreshInterval", "pollingInterval",
	"scheduledPruneInterval", "vulnerabilityScanInterval", "imageAutoPatchInterval", "autoHealInterval",
}

var jobUUID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// TestJob_V3 covers the job domain on Arcane v3.2.1 on every surface: the
// catalog of the manager and of a direct agent, the schedules (five-field
// cron and descriptors accepted, six fields refused before anything is
// saved, every change restored), manual runs with their idempotency and
// refusals, the confirmation that runs of scheduled-prune, auto-update and
// a gitops-sync child ask for (never sent: those jobs act on the daemon
// every leg shares), run
// inspection and history, ack, cancel of a queued run, the retry refusal,
// a worker restart, and the same through the agent.
func TestJob_V3(t *testing.T) {
	EachSurface(t, func(t *T) {
		jobCatalog(t)
		jobSchedules(t, "0")
		jobRunRefusals(t)
		jobManualRun(t)
		jobProviderRefresh(t)
		jobIdempotency(t)
		jobCancel(t)
		jobWorkerRestart(t, "0")
		jobAgent(t)
	})
}

// jobCatalog reads the manager's job catalog: sorted by id, the safe job
// runnable, the watchers not, environment-health listed per environment.
func jobCatalog(t *T) {
	t.Helper()
	res := t.Must("job.list", nil)
	if res["isAgent"] != false || res["durableRuns"] != true || Str(res, "timezone") == "" {
		t.Fatalf("job.list on the manager = %.600v", res)
	}
	jobs := platformList(res, "jobs")
	for i := 1; i < len(jobs); i++ {
		if Str(jobs[i-1], "id") > Str(jobs[i], "id") {
			t.Fatalf("job.list is not sorted by id: %q before %q", Str(jobs[i-1], "id"), Str(jobs[i], "id"))
		}
	}
	safe := FindItem(jobs, "id", jobSafe)
	if safe == nil || safe["canRunManually"] != true || safe["enabled"] != true || Str(safe, "schedule") == "" {
		t.Fatalf("job.list %s = %v", jobSafe, safe)
	}
	for _, id := range []string{"filesystem-watcher", "ldap-sync"} {
		if j := FindItem(jobs, "id", id); j == nil || j["canRunManually"] != false {
			t.Fatalf("job.list %s = %v, want canRunManually false", id, j)
		}
	}
	jobCatalogV34(t, jobs)
	poll := FindItem(jobs, "id", "image-polling")
	if poll == nil || poll["isContinuous"] != true || Str(poll, "workerHealth.status") == "" {
		t.Fatalf("job.list image-polling = %v, want a continuous job with workerHealth", poll)
	}
	if FindItem(jobs, "id", "environment-health:0") == nil || FindItem(jobs, "id", "environment-health") != nil {
		t.Fatalf("job.list on the manager should list environment-health as environment-health:0")
	}
}

// jobCatalogV34 checks what Arcane v3.4.0 and v3.4.1 changed in the
// manager's jobs (types/meta.go): the hourly provider refresh, which only
// the manager runs, the setting auto-patch needs, and that the metrics
// sampler, a worker, is not listed.
func jobCatalogV34(t *T, jobs []map[string]any) {
	t.Helper()
	if j := FindItem(jobs, "id", jobProviders); j == nil || j["canRunManually"] != true || j["managerOnly"] != true || Str(j, "schedule") == "" {
		t.Fatalf("job.list %s = %v, want a manager-only job that can run", jobProviders, j)
	}
	if j := FindItem(jobs, "id", "auto-patch"); j == nil || j["canRunManually"] != true ||
		FindItem(platformList(j, "prerequisites"), "settingKey", "imageAutoPatchEnabled") == nil {
		t.Fatalf("job.list auto-patch = %v, want the prerequisite imageAutoPatchEnabled", j)
	}
	if j := FindItem(jobs, "id", jobSampler); j != nil {
		t.Fatalf("job.list lists the worker %s: %v", jobSampler, j)
	}
}

// jobSchedules changes an interval of envID to a five-field expression and
// to a descriptor, checks both are read back, and checks that six fields
// are refused with nothing saved. The original is restored by a cleanup
// registered before the first change, and explicitly at the end.
func jobSchedules(t *T, envID string) {
	t.Helper()
	env := map[string]any{"environmentId": envID}
	sched := t.Must("job.schedules_get", env)
	for _, f := range jobIntervals {
		if Str(sched, f) == "" {
			t.Fatalf("job.schedules_get on %s has no %s: %v", envID, f, sched)
		}
	}
	const field = "eventCleanupInterval"
	orig := Str(sched, field)
	want := "30 */6 * * *"
	if orig == want {
		want = "15 */6 * * *"
	}
	t.Cleanup("job.schedules_update", map[string]any{"environmentId": envID, field: orig})
	set := func(v string) {
		t.Helper()
		upd := t.Must("job.schedules_update", map[string]any{"environmentId": envID, field: v})
		if Str(upd, field) != v {
			t.Fatalf("job.schedules_update %s=%q on %s returned %v", field, v, envID, upd)
		}
		if got := Str(t.Must("job.schedules_get", env), field); got != v {
			t.Fatalf("%s on %s = %q after the update, want %q", field, envID, got, v)
		}
	}
	set(want)
	if ev := FindItem(platformList(t.Must("job.list", env), "jobs"), "id", "event-cleanup"); Str(ev, "schedule") != want {
		t.Fatalf("job.list on %s shows event-cleanup schedule %q, want %q", envID, Str(ev, "schedule"), want)
	}
	set("@every 7h")

	msg := t.MustFail("job.schedules_update", map[string]any{"environmentId": envID, field: "0 30 */6 * * *"}, false)
	if !strings.Contains(msg, "expected five fields") {
		t.Fatalf("six-field schedule on %s: %q, want expected five fields", envID, msg)
	}
	if got := Str(t.Must("job.schedules_get", env), field); got != "@every 7h" {
		t.Fatalf("%s on %s = %q after a refused update, want it unchanged", field, envID, got)
	}
	set(orig)
}

// jobRunRefusals checks what job.run refuses before queuing anything: the
// unconfirmed runs of the destructive jobs, of a gitops-sync child and of a
// plugin's job (no confirm is sent for the first two, and the sync ID and
// the plugin are made up, so nothing would run even with one), jobs that cannot run manually, an
// unknown job, a run ID that is not a UUID and conflicting run IDs, and a
// worker restart of a job that has no worker. It also checks the
// lifecycle's confirmation and an unknown run.
func jobRunRefusals(t *T) {
	t.Helper()
	for job, note := range map[string]string{
		"scheduled-prune": "scheduled-prune removes from the whole environment what the prune settings select",
		"auto-update":     "auto-update pulls newer images",
		"auto-patch":      "auto-patch builds patched images",
		"gitops-sync:" + platformUUID(t.Name("sync")): "A gitops-sync:<syncId> child runs that GitOps sync unless it is skipped",
		"plugin-" + t.Name("absent") + ".tick":        "A plugin-<pluginId>.<command> job runs a scheduled command of an installed plugin",
	} {
		msg := t.MustFail("job.run", map[string]any{"jobId": job, "action": "run"}, false)
		if !strings.Contains(msg, "destructive when") || !strings.Contains(msg, note) {
			t.Fatalf("job.run %s without confirm: %q, want the destructive-when refusal with its note", job, msg)
		}
	}
	ack := t.MustFail("job.run_lifecycle", map[string]any{"jobId": "scheduled-prune", "action": "ack", "runId": platformUUID(t.Name("prune-ack"))}, false)
	if !strings.Contains(ack, "destructive when") || !strings.Contains(ack, "A cancel or an ack only changes the run record.") {
		t.Fatalf("job.run_lifecycle on a scheduled-prune run without confirm: %q", ack)
	}

	for _, c := range []struct {
		params map[string]any
		want   string
	}{
		{map[string]any{"jobId": "filesystem-watcher", "action": "run"}, "job cannot be run manually"},
		{map[string]any{"jobId": "ldap-sync", "action": "run"}, "job cannot be run manually"},
		{map[string]any{"jobId": t.Name("nope"), "action": "run"}, "job is not registered"},
		{map[string]any{"jobId": jobSampler, "action": "run"}, "job is not registered"},
		{map[string]any{"jobId": jobSafe, "action": "run", "runId": t.Name("not-a-uuid")}, "invalid run ID"},
		{map[string]any{"jobId": jobSafe, "action": "run", "runId": platformUUID(t.Name("conflict-a")), "idempotencyKey": platformUUID(t.Name("conflict-b"))}, "Conflicting run IDs"},
		{map[string]any{"jobId": jobSafe, "action": "restart"}, "watcher not found"},
	} {
		if msg := t.MustFail("job.run", c.params, false); !strings.Contains(msg, c.want) {
			t.Fatalf("job.run %v: %q, want %q", c.params, msg, c.want)
		}
	}
	// The job of a plugin nobody installed: confirmed, Arcane does not know it
	// (TestPluginV350_Lifecycle runs a real one).
	if msg := t.MustFail("job.run", map[string]any{"jobId": "plugin-" + t.Name("absent") + ".tick", "action": "run"}, true); !strings.Contains(msg, "job is not registered") {
		t.Fatalf("job.run of an absent plugin's job: %q", msg)
	}
	if msg := t.MustFail("job.get_run", map[string]any{"jobId": jobSafe, "runId": platformUUID(t.Name("missing"))}, false); !strings.Contains(msg, "Job run not found") {
		t.Fatalf("job.get_run of an unknown run: %q", msg)
	}
}

// jobManualRun runs the safe job without a runId, follows it to its end,
// finds it first in the history, acknowledges it, and checks that a retry
// and a cancel of a finished run are refused.
func jobManualRun(t *T) {
	t.Helper()
	acc := t.Must("job.run", map[string]any{"action": "run", "jobId": jobSafe})
	id := Str(acc, "runId")
	if Str(acc, "message") != "Job accepted" || !jobUUID.MatchString(id) || Str(acc, "status") == "" {
		t.Fatalf("job.run = %v", acc)
	}
	run := platformRunTerminal(t, "0", jobSafe, id)
	if Str(run, "status") != "succeeded" || Str(run, "trigger") != "manual" || Str(run, "jobId") != jobSafe ||
		Str(run, "environmentId") != "0" || Str(run, "activityId") == "" || Str(run, "createdAt") == "" {
		t.Fatalf("manual run of %s = %v", jobSafe, run)
	}
	if n, _ := run["attemptCount"].(float64); n < 1 {
		t.Fatalf("manual run of %s has attemptCount %v", jobSafe, run["attemptCount"])
	}
	jobHistory(t, id)

	acked := t.Must("job.run_lifecycle", map[string]any{"action": "ack", "jobId": jobSafe, "runId": id})
	if acked["remoteSettled"] != true || Str(acked, "status") != "succeeded" {
		t.Fatalf("job.run_lifecycle ack = %v", acked)
	}
	if msg := t.MustFail("job.run_lifecycle", map[string]any{"action": "retry", "jobId": jobSafe, "runId": id}, false); !strings.Contains(msg, "not eligible for retry") {
		t.Fatalf("retry of a succeeded run: %q", msg)
	}
	if msg := t.MustFail("job.run_lifecycle", map[string]any{"action": "cancel", "jobId": jobSafe, "runId": id}, false); !strings.Contains(msg, "only unstarted pending runs") {
		t.Fatalf("cancel of a finished run: %q", msg)
	}
}

// jobProviderError starts the message of a provider-refresh run that could
// not read a provider (refetch in variable/children/provider/service.go).
const jobProviderError = `failed to refresh provider "`

// jobProviderRefresh runs the provider refresh on the manager. Its outcome
// counts the environments that got the values. The run reads every provider
// of the manager, so it is partial when an environment is out of reach at
// that moment, and failed, with the provider's error, when an enabled
// provider of another scenario is.
func jobProviderRefresh(t *T) {
	t.Helper()
	acc := t.Must("job.run", map[string]any{"action": "run", "jobId": jobProviders})
	run := platformRunTerminal(t, "0", jobProviders, Str(acc, "runId"))
	t.Logf("%s run = %s", jobProviders, coreJSON(run))
	msg := Str(run, "outcome.message")
	switch Str(run, "status") {
	case "succeeded", "partial":
		if !strings.Contains(msg, "environments synced") {
			t.Fatalf("manual run of %s does not count its environments: %s", jobProviders, coreJSON(run))
		}
	case "failed":
		if !strings.HasPrefix(msg, jobProviderError) {
			t.Fatalf("manual run of %s failed for another reason than a provider: %s", jobProviders, coreJSON(run))
		}
	default:
		t.Fatalf("manual run of %s = %s", jobProviders, coreJSON(run))
	}
}

// jobHistory finds run id in the safe job's history, checks the order and
// the paging echo, and reads a page past the end.
func jobHistory(t *T, id string) {
	t.Helper()
	runs := t.Must("job.list_runs", map[string]any{"jobId": jobSafe, "limit": 100})
	list := platformList(runs, "runs")
	total, _ := runs["total"].(float64)
	if FindItem(list, "id", id) == nil || total < 1 || runs["limit"] != float64(100) || runs["page"] != float64(1) {
		t.Fatalf("job.list_runs does not list run %s: %.600v", id, runs)
	}
	jobNewestFirst(t, list)
	far := t.Must("job.list_runs", map[string]any{"jobId": jobSafe, "limit": 100, "page": 1000})
	if len(platformList(far, "runs")) != 0 || far["total"] == nil || far["page"] != float64(1000) {
		t.Fatalf("job.list_runs past the last page = %.400v", far)
	}
}

// jobNewestFirst checks a run history is ordered newest first.
func jobNewestFirst(t *T, runs []map[string]any) {
	t.Helper()
	var prev time.Time
	for i, r := range runs {
		at, err := time.Parse(time.RFC3339Nano, Str(r, "createdAt"))
		if err != nil {
			t.Fatalf("run %s createdAt %q: %v", Str(r, "id"), Str(r, "createdAt"), err)
		}
		if i > 0 && at.After(prev) {
			t.Fatalf("job.list_runs is not newest first: %s after %s", at, prev)
		}
		prev = at
	}
}

// jobIdempotency submits a caller-chosen runId twice (one run), and an
// idempotencyKey alone, which becomes the run's ID.
func jobIdempotency(t *T) {
	t.Helper()
	fixed := platformUUID(t.Name("fixed-run"))
	a := t.Must("job.run", map[string]any{"action": "run", "jobId": jobSafe, "runId": fixed})
	b := t.Must("job.run", map[string]any{"action": "run", "jobId": jobSafe, "runId": fixed})
	if Str(a, "runId") != fixed || Str(b, "runId") != fixed {
		t.Fatalf("job.run with runId %s returned %v then %v", fixed, a, b)
	}
	platformRunTerminal(t, "0", jobSafe, fixed)
	n := 0
	for _, r := range platformList(t.Must("job.list_runs", map[string]any{"jobId": jobSafe, "limit": 100}), "runs") {
		if Str(r, "id") == fixed {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("run %s is listed %d times, want once", fixed, n)
	}

	key := platformUUID(t.Name("idem-key"))
	k := t.Must("job.run", map[string]any{"action": "run", "jobId": jobSafe, "idempotencyKey": key})
	if Str(k, "runId") != key {
		t.Fatalf("job.run with idempotencyKey %s returned %v", key, k)
	}
	platformRunTerminal(t, "0", jobSafe, key)
}

// jobCancel cancels a run queued behind a running one of the same job: it
// is unstarted and cancellable. The race is retried a few times.
func jobCancel(t *T) {
	t.Helper()
	for attempt := range 5 {
		first := Str(t.Must("job.run", map[string]any{"action": "run", "jobId": jobSlow}), "runId")
		second := platformUUID(t.Name("cancel-" + string(rune('a'+attempt))))
		t.Must("job.run", map[string]any{"action": "run", "jobId": jobSlow, "runId": second})
		res := t.Attempt("job.run_lifecycle", map[string]any{"action": "cancel", "jobId": jobSlow, "runId": second}, false)
		platformRunTerminal(t, "0", jobSlow, first)
		if res.IsError {
			if !strings.Contains(res.Text, "only unstarted pending runs") {
				t.Fatalf("job.run_lifecycle cancel failed unexpectedly: %s", res.Text)
			}
			platformRunTerminal(t, "0", jobSlow, second)
			continue
		}
		if Str(res.Data, "status") != "canceled" {
			t.Fatalf("job.run_lifecycle cancel = %v", res.Data)
		}
		got := t.Must("job.get_run", map[string]any{"jobId": jobSlow, "runId": second})
		if Str(got, "status") != "canceled" {
			t.Fatalf("cancelled run reads %v", got)
		}
		return
	}
	t.Fatalf("job.run_lifecycle cancel never caught a queued run in 5 attempts")
}

// jobWorkerRestart restarts the two workers of envID, the metrics sampler
// (Arcane v3.4.0) and image-polling: no run is queued, and image-polling,
// the one job.list shows, reports its health again.
func jobWorkerRestart(t *T, envID string) {
	t.Helper()
	for _, id := range []string{jobSampler, "image-polling"} {
		w := t.Must("job.run", map[string]any{"environmentId": envID, "action": "restart", "jobId": id})
		if Str(w, "message") != "Worker restart requested" || Str(w, "runId") != "" {
			t.Fatalf("restart of %s on %s = %v", id, envID, w)
		}
	}
	t.Eventually(30*time.Second, "image-polling to report its health on "+envID, func() bool {
		poll := FindItem(platformList(t.Must("job.list", map[string]any{"environmentId": envID}), "jobs"), "id", "image-polling")
		return Str(poll, "workerHealth.status") != ""
	})
}

// jobAgent runs the domain through the direct agent: its own catalog and
// schedules (changed and restored), a run the manager delivers and settles,
// a scheduled run only the agent knows, a manager-only job refused, and a
// worker restart proxied to the agent.
func jobAgent(t *T) {
	t.Helper()
	agentID := estate.Managers["a"].Environments["agent"]
	ajobs := t.Must("job.list", map[string]any{"environmentId": agentID})
	if ajobs["isAgent"] != true || ajobs["offline"] == true || FindItem(platformList(ajobs, "jobs"), "id", jobSafe) == nil {
		t.Fatalf("job.list on the agent = %.600v", ajobs)
	}
	jobSchedules(t, agentID)

	arun := Str(t.Must("job.run", map[string]any{"action": "run", "environmentId": agentID, "jobId": jobSafe}), "runId")
	got := platformRunTerminal(t, agentID, jobSafe, arun)
	if Str(got, "status") != "succeeded" || Str(got, "environmentId") != agentID {
		t.Fatalf("agent run = %v", got)
	}
	runs := platformList(t.Must("job.list_runs", map[string]any{"environmentId": agentID, "jobId": jobSafe, "limit": 100}), "runs")
	if FindItem(runs, "id", arun) == nil {
		t.Fatalf("job.list_runs on the agent does not list run %s", arun)
	}
	acked := t.Must("job.run_lifecycle", map[string]any{"action": "ack", "environmentId": agentID, "jobId": jobSafe, "runId": arun})
	if acked["remoteSettled"] != true {
		t.Fatalf("ack of the agent run = %v", acked)
	}

	// A plugin's job starts on environment 0 only.
	if msg := t.MustFail("job.run", map[string]any{"action": "run", "environmentId": agentID, "jobId": "plugin-" + t.Name("absent") + ".tick"}, true); !strings.Contains(msg, "job is not remotely runnable") {
		t.Fatalf("job.run of a plugin's job on the agent: %q", msg)
	}

	// A run the agent's own scheduler started (every 5 minutes): the
	// manager reads it from the agent, but ack needs the manager's delivery
	// record and answers 404 (job/handler.go:212-253, seen on v3.2.1).
	for _, r := range runs {
		if Str(r, "trigger") != "scheduled" {
			continue
		}
		sched := t.Must("job.get_run", map[string]any{"environmentId": agentID, "jobId": jobSafe, "runId": Str(r, "id")})
		if Str(sched, "id") != Str(r, "id") || Str(sched, "trigger") != "scheduled" {
			t.Fatalf("job.get_run of the agent's scheduled run = %v", sched)
		}
		msg := t.MustFail("job.run_lifecycle", map[string]any{"action": "ack", "environmentId": agentID, "jobId": jobSafe, "runId": Str(r, "id")}, false)
		if !strings.Contains(msg, "Job run not found") {
			t.Fatalf("ack of an agent-only scheduled run: %q, want Job run not found", msg)
		}
		break
	}

	// An agent lists every job, the manager-only ones included, and only
	// managerOnly says which of them it does not run.
	for _, id := range []string{"expired-sessions-cleanup", jobProviders} {
		if j := FindItem(platformList(ajobs, "jobs"), "id", id); j == nil || j["managerOnly"] != true {
			t.Fatalf("job.list on the agent, %s = %v, want managerOnly true", id, j)
		}
		if msg := t.MustFail("job.run", map[string]any{"action": "run", "environmentId": agentID, "jobId": id}, false); !strings.Contains(msg, "not remotely runnable") {
			t.Fatalf("manager-only %s on the agent: %q", id, msg)
		}
	}
	jobWorkerRestart(t, agentID)
}
