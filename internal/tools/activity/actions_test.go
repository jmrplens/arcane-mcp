// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package activity_test

import (
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools/activity"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

func spec(t *testing.T, id string) *toolutil.ActionSpec {
	t.Helper()
	for _, s := range activity.Specs() {
		if s.ID == id {
			return &s
		}
	}
	t.Fatalf("%s not declared", id)
	return nil
}

// Only clear_history needs confirmation, on every call, with a note saying
// it deletes the whole environment's finished history and not only this
// conversation's. cancel interrupts work but deletes nothing, so it runs
// without one.
func TestDestructive_Classification(t *testing.T) {
	args := map[string]any{"activityId": "0ebb0471-65a3-4e5f-8940-c4bf524e25f0", "environmentId": "0"}
	for _, s := range activity.Specs() {
		isDestructive := s.ID == activity.ActionClearHistory
		if got := s.DestructiveFor(args); got != isDestructive {
			t.Errorf("%s DestructiveFor = %v, want %v", s.ID, got, isDestructive)
		}
		note := s.ConfirmNoteFor(args)
		if isDestructive && !strings.Contains(note, "of every user") {
			t.Errorf("%s ConfirmNoteFor = %q, want the every-user sentence", s.ID, note)
		}
		if !isDestructive && note != "" {
			t.Errorf("%s has a confirm note but needs no confirmation: %q", s.ID, note)
		}
	}
	if !spec(t, activity.ActionCancel).Mutating {
		t.Error("activity.cancel must stay a write")
	}
}

// TestUsage_V321Notes: the texts follow what Arcane v3.2.1 does. The list
// counts totals only with includeTotal, merges a remote environment's agent
// rows with what the manager records for that environment itself (job
// runs, syncs: not copies of the agent's), queues on
// maxConcurrentActivities, is pruned by the event cleanup, records
// webhook-run actions and the project_job_run type, cancel names the
// per-type cancelled texts, and cancel and clear_history say what they do
// on a remote environment.
func TestUsage_V321Notes(t *testing.T) {
	for id, wants := range map[string][]string{
		activity.ActionList:         {"includeTotal", "the manager records for that environment itself", "maxConcurrentActivities", "0 for no limit", "activityHistoryRetentionDays", "the container ones a webhook triggers, while a project or GitOps webhook is a job_run", "only on a remote environment does its project up, down, restart or redeploy also have an activity of its own, recorded by the agent", "startedBy", "since Arcane v3.4.0, the manager user whose request the agent runs", "'agent' is left for what the manager forwards without a user"},
		activity.ActionGet:          {"asks the agent", "no record of it", "error field of activity"},
		activity.ActionCancel:       {"409", "Cancelled by user", "System prune cancelled", "Cancellation requested by", "on a remote environment's agent too since Arcane v3.4.2", "manager's own record"},
		activity.ActionClearHistory: {"every user", "manager's own records", "returns the sum", "already gone"},
	} {
		u := spec(t, id).Usage
		for _, want := range wants {
			if !strings.Contains(u, want) {
				t.Errorf("%s usage lacks %q: %s", id, want, u)
			}
		}
	}
	if steps := strings.Join(spec(t, activity.ActionList).NextSteps, " "); !strings.Contains(steps, "metadata.domainActivityId") {
		t.Errorf("activity.list next steps lack the job run's domainActivityId: %s", steps)
	}
	notes := spec(t, activity.ActionList).ParamNotes
	for param, want := range map[string]string{
		"type":         "project_job_run",
		"resourceType": "network",
		"includeTotal": "-1",
		"start":        "Ignored when limit is -1",
		"limit":        "-1 returns every",
		"sort":         "id ascending",
	} {
		if !strings.Contains(notes[param].Description, want) {
			t.Errorf("activity.list %s note lacks %q: %s", param, want, notes[param].Description)
		}
	}
}

// No text keeps Arcane's multi-environment wording, which this server never
// sends (an environmentId names one environment), the v2 version tag, or
// "copies" for the manager's own activities of a remote environment (job
// runs and syncs it records itself, activity/handler.go:507).
func TestTexts_NoStaleClaims(t *testing.T) {
	stale := []string{"multi-environment", "v2.17", "copies", "copy"}
	for _, s := range activity.Specs() {
		for _, text := range texts(s) {
			for _, old := range stale {
				if strings.Contains(text, old) {
					t.Errorf("%s keeps %q: %s", s.ID, old, text)
				}
			}
		}
	}
}

// Served text (D47): printable ASCII and no semicolon in every text the
// overlay writes.
func TestTexts_D47(t *testing.T) {
	for _, s := range activity.Specs() {
		for _, text := range texts(s) {
			for _, r := range text {
				if r < 0x20 || r > 0x7e || r == ';' {
					t.Errorf("%s has %q outside D47 text: %s", s.ID, r, text)
					break
				}
			}
		}
	}
}

func texts(s toolutil.ActionSpec) []string {
	out := append([]string{s.Usage, s.NoNextSteps, s.Rendering.Empty}, s.NextSteps...)
	if s.ConfirmNote != nil {
		out = append(out, s.ConfirmNote.Text)
	}
	for _, p := range s.ParamNotes {
		out = append(out, p.Description)
	}
	return out
}
