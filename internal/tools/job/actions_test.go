// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package job_test

import (
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools/job"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

func spec(t *testing.T, id string) *toolutil.ActionSpec {
	t.Helper()
	for _, s := range job.Specs() {
		if s.ID == id {
			return &s
		}
	}
	t.Fatalf("%s not declared", id)
	return nil
}

// The reads and the schedule update never need confirmation.
func TestReadsAndSchedules_NeverDestructive(t *testing.T) {
	for _, id := range []string{job.ActionList, job.ActionGetRun, job.ActionListRuns, job.ActionSchedulesGet, job.ActionSchedulesUpdate} {
		s := spec(t, id)
		if s.Destructive {
			t.Errorf("%s Destructive = true, want false", id)
		}
		args := map[string]any{"jobId": "scheduled-prune", "runId": "5b3e9c7a-2f14-4d8b-a6e1-90c4f7d2b358", "pollingInterval": "0 * * * *"}
		if s.DestructiveFor(args) {
			t.Errorf("%s DestructiveFor(%v) = true, want false", id, args)
		}
	}
	for _, id := range []string{job.ActionList, job.ActionGetRun, job.ActionListRuns, job.ActionSchedulesGet} {
		if spec(t, id).Mutating {
			t.Errorf("%s Mutating = true, want false", id)
		}
	}
}

// job.run and job.run_lifecycle ask for confirmation only for the jobs whose
// run prunes (scheduled-prune), recreates containers (auto-update, and
// auto-patch when the imageAutoPatchDeploy setting is on), runs a
// GitOps sync (any gitops-sync:<syncId> child) or runs a plugin's command
// (any plugin-<pluginId>.<command> job), in any spelling a model may
// send, and show the note naming what they do.
func TestRunAndLifecycle_DestructiveOnlyForPruneAutoUpdateGitOpsSyncAndPlugins(t *testing.T) {
	for _, id := range []string{job.ActionRun, job.ActionRunLifecycle} {
		s := spec(t, id)
		if !s.Destructive || !s.Mutating {
			t.Fatalf("%s Destructive=%v Mutating=%v, want both true", id, s.Destructive, s.Mutating)
		}
		for _, tc := range []struct {
			args map[string]any
			want bool
		}{
			{map[string]any{"jobId": "scheduled-prune", "action": "run"}, true},
			{map[string]any{"jobId": "auto-update", "action": "retry"}, true},
			{map[string]any{"jobId": " Auto-Update ", "action": "cancel"}, true},
			{map[string]any{"jobId": "docker-client-refresh", "action": "run"}, false},
			{map[string]any{"jobId": "event-cleanup", "action": "retry"}, false},
			{map[string]any{"jobId": "auto-heal", "action": "run"}, false},
			{map[string]any{"jobId": "auto-patch", "action": "run"}, true},
			{map[string]any{"jobId": "provider-refresh", "action": "run"}, false},
			{map[string]any{"jobId": "metrics-sampler", "action": "restart"}, false},
			{map[string]any{"jobId": "image-polling", "action": "restart"}, false},
			{map[string]any{"jobId": "volume-backup:5b3e9c7a-2f14-4d8b-a6e1-90c4f7d2b358", "action": "run"}, false},
			{map[string]any{"jobId": "system-backup:5b3e9c7a-2f14-4d8b-a6e1-90c4f7d2b358", "action": "run"}, false},
			{map[string]any{"jobId": "gitops-sync:5b3e9c7a-2f14-4d8b-a6e1-90c4f7d2b358", "action": "run"}, true},
			{map[string]any{"jobId": " GitOps-Sync:abc", "action": "retry"}, true},
			{map[string]any{"jobId": "gitops-sync", "action": "run"}, false},
			{map[string]any{"jobId": "plugin-dns-sync.refresh", "action": "run"}, true},
			{map[string]any{"jobId": " Plugin-dns-sync.refresh", "action": "retry"}, true},
			{map[string]any{"jobId": "plugin", "action": "run"}, false},
			{map[string]any{"jobId": "my-plugin-job", "action": "run"}, false},
			{map[string]any{"action": "run"}, false},
		} {
			if got := s.DestructiveFor(tc.args); got != tc.want {
				t.Errorf("%s DestructiveFor(%v) = %v, want %v", id, tc.args, got, tc.want)
			}
			note := s.ConfirmNoteFor(tc.args)
			if containsAll(note, "scheduled-prune removes from the whole environment what the prune settings select",
				"auto-update pulls newer images and recreates every container",
				"auto-patch builds patched images and, when the imageAutoPatchDeploy setting is on, recreates the containers",
				"A gitops-sync:<syncId> child runs that GitOps sync unless it is skipped",
				"redeploys it when it is running or redeployAfterSync is on",
				"A plugin-<pluginId>.<command> job runs a scheduled command of an installed plugin") != tc.want {
				t.Errorf("%s ConfirmNoteFor(%v) = %q, want the note: %v", id, tc.args, note, tc.want)
			}
		}
		if got := s.DestructiveWhenText(); got != `jobId is scheduled-prune or auto-update or auto-patch or jobId starts with "gitops-sync:" or jobId starts with "plugin-"` {
			t.Errorf("%s DestructiveWhenText = %q", id, got)
		}
	}
	note := spec(t, job.ActionRunLifecycle).ConfirmNoteFor(map[string]any{"jobId": "scheduled-prune", "action": "ack"})
	for _, want := range []string{"A retry runs the job again.", "A cancel or an ack only changes the run record."} {
		if !strings.Contains(note, want) {
			t.Errorf("job.run_lifecycle note %q lacks %q", note, want)
		}
	}
}

// containsAll reports whether text holds every one of the sentences.
func containsAll(text string, sentences ...string) bool {
	for _, s := range sentences {
		if !strings.Contains(text, s) {
			return false
		}
	}
	return true
}

// The sentences that hold what Arcane v3.2.1 does (internal/job, the run
// coordinator in internal/scheduler/runs and schedule.Normalize), and none of
// the v2 claims they replaced.
func TestUsage_V321Notes(t *testing.T) {
	for id, wants := range map[string][]string{
		job.ActionList: {
			// ListJobs sorts by id (service.go:364).
			"sorted by id",
			// appendDynamicJobStatuses (runtime/service.go:246-313).
			"gitops-sync:<syncId> for a GitOps sync with auto sync, volume-backup:<policyId> and system-backup:<policyId>",
			"environment-health is listed as environment-health:0",
			// remote.Catalog falls back to the stored catalog (remote/service.go:280-338).
			"the last catalog seen comes back with offline true",
			"status needs_attention for a job whose schedule is not installed",
			// startHooks registers them outside the catalog ListJobs reads
			// (plugin/hooks.go:352-370 at v3.5.0).
			"plugin-<pluginId>.<command>, and are not listed here: plugin.list names them",
			// ListJobs on an agent filters nothing (job/service.go:312-375 at v3.4.1).
			"It lists the managerOnly jobs too, which only the manager runs (provider-refresh, since Arcane v3.4.1, is one",
		},
		job.ActionRun: {
			"answers 202 with runId and status (queued for a new run)",
			"which must agree",
			"A manual run never joins another queued run of the job",
			"job is not registered for an unknown id",
			// startHooks (plugin/hooks.go:343-370), and the remote branch of
			// Submit (job/service.go:485-487), both at v3.5.0.
			"it exists only while the plugin has background access, it can be started only on environment 0 (job is not remotely runnable elsewhere), and its runs need confirm=true",
			"only jobs that are not managerOnly and can run manually (and gitops-sync or volume-backup children) are accepted",
			"ends canceled",
			"it fails when its requester no longer holds jobs:run",
			"so those runs need confirm=true",
			// bootstrap/jobs_bootstrap.go:162-165 (Arcane v3.4.1).
			"since Arcane v3.4.0 metrics-sampler, which records the metrics history, is not in job.list and cannot be run",
			"Any other jobId fails with watcher not found",
			// flow.Job.Run applies SkipRunFn to manual runs too (scheduler/flow/job.go:35-43,
			// gitops/service.go:344-373), unlike gitops.sync, which calls PerformSync directly.
			"A gitops-sync child runs that sync the way its schedule does: it ends skipped",
			// Unchanged returns false for a manual run of an always sync
			// (gitops/children/sync/service.go:124-127 at v3.4.1); a run
			// delivered to an agent has the remote trigger.
			"since Arcane v3.4.0 a sync on the local environment whose redeployPolicy is always is not skipped for that, and redeploys its project",
			"auto-patch needs the imageAutoPatchEnabled setting on",
			"what it proposes for approval is in updater.patch_list",
			"provider-refresh runs on the manager only",
			// RegisterWorkflows, step finalize (variable/service.go:389-425 at v3.4.1).
			"One provider that cannot be read makes the run end failed, with that provider's error in outcome.message, although it keeps its last values",
			"partial means every provider was read but some environments did not get the values",
		},
		job.ActionGetRun: {
			"trigger (manual, scheduled, startup, watcher, remote, internal or save)",
			"A manual or remote run that retention dropped from job.list_runs can still be read here",
		},
		job.ActionListRuns: {
			"Arcane keeps the 50 newest finished runs of a job for at most 7 days",
			"past the 10 newest a succeeded, skipped or canceled run loses its attempts and targets",
		},
		job.ActionRunLifecycle: {
			"only failed or partial runs are eligible (run is not eligible for retry)",
			"a run that retention already dropped from job.list_runs cannot be restarted",
			"(only unstarted pending runs can be canceled): it cannot stop a running job",
			"refused with run is not terminal before it ends",
			"ack needs the manager's record (404 otherwise)",
		},
		job.ActionSchedulesGet: {
			"ten configurable job intervals",
			"For a remote environment they are the agent's own",
			"such as provider-refresh (providerRefreshInterval, hourly by default",
		},
		job.ActionSchedulesUpdate: {
			"so six fields are refused with expected five fields",
			"rejects the whole request with 400 before anything is saved",
			"when the interval is set by an environment variable",
		},
	} {
		usage := spec(t, id).Usage
		for _, want := range wants {
			if !strings.Contains(usage, want) {
				t.Errorf("%s usage lacks %q", id, want)
			}
		}
		// v2 carried a six-field cron with seconds and a resolve route.
		for _, stale := range []string{"six-field cron", "seconds field first", "resolve_run", "needs_attention runs can be resolved"} {
			if strings.Contains(usage, stale) {
				t.Errorf("%s usage still says %q", id, stale)
			}
		}
	}
}

// Every interval of job.schedules_update is described with its default and
// the five-field rule, and its example is a value schedule.Normalize takes:
// five fields, or a descriptor.
func TestSchedulesUpdate_IntervalNotes(t *testing.T) {
	s := spec(t, job.ActionSchedulesUpdate)
	defaults := map[string]string{
		"autoHealInterval":               "default */5 * * * *",
		"autoUpdateInterval":             "default 0 0 * * *",
		"dockerClientRefreshInterval":    "default */5 * * * *",
		"environmentHealthInterval":      "default */2 * * * *",
		"eventCleanupInterval":           "default 0 */6 * * *",
		"expiredSessionsCleanupInterval": "default 0 0 * * *",
		"imageAutoPatchInterval":         "default 0 3 * * *",
		"pollingInterval":                "default 0 * * * *",
		"scheduledPruneInterval":         "default 0 0 * * *",
		"vulnerabilityScanInterval":      "default 0 0 * * *",
	}
	for param, want := range defaults {
		note, ok := s.ParamNotes[param]
		if !ok {
			t.Errorf("%s has no note", param)
			continue
		}
		for _, w := range []string{want, "A standard five-field cron expression", "six fields included, fails the whole request", "an empty string restores the default"} {
			if !strings.Contains(note.Description, w) {
				t.Errorf("%s description lacks %q", param, w)
			}
		}
		example, _ := note.Example.(string)
		if fields := strings.Fields(example); len(fields) != 5 && !strings.HasPrefix(example, "@") {
			t.Errorf("%s example %q is neither five fields nor a descriptor", param, example)
		}
	}
	// The settings these jobs depend on belong to an environment
	// (settings/model.go), so settings.update refuses them.
	for param, setting := range map[string]string{
		"autoHealInterval": "autoHealEnabled", "autoUpdateInterval": "autoUpdate", "imageAutoPatchInterval": "imageAutoPatchEnabled",
		"pollingInterval": "pollingEnabled", "scheduledPruneInterval": "scheduledPruneEnabled", "vulnerabilityScanInterval": "vulnerabilityScanEnabled",
	} {
		if d := s.ParamNotes[param].Description; !strings.Contains(d, setting) || !strings.Contains(d, "`settings.environment_update`") || strings.Contains(d, "`settings.update`") {
			t.Errorf("%s description %q does not send %s to settings.environment_update", param, d, setting)
		}
	}
	for param, value := range s.Example {
		if param == "environmentId" {
			continue
		}
		v, _ := value.(string)
		if fields := strings.Fields(v); len(fields) != 5 && !strings.HasPrefix(v, "@") {
			t.Errorf("example %s = %q is neither five fields nor a descriptor", param, v)
		}
	}
}

// Served text (D47): printable ASCII without a semicolon.
func TestServedText_PrintableASCII(t *testing.T) {
	for _, s := range job.Specs() {
		texts := append([]string{s.Usage, s.Description, s.NoNextSteps}, s.NextSteps...)
		texts = append(texts, s.Aliases...)
		if s.ConfirmNote != nil {
			texts = append(texts, s.ConfirmNote.Text)
		}
		for _, p := range s.ParamNotes {
			texts = append(texts, p.Description)
		}
		for _, text := range texts {
			for _, r := range text {
				if r < 0x20 || r > 0x7e || r == ';' {
					t.Errorf("%s served text has %q: %q", s.ID, r, text)
					break
				}
			}
		}
	}
}
