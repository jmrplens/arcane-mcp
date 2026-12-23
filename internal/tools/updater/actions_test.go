// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package updater_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools/updater"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

func spec(t *testing.T, id string) *toolutil.ActionSpec {
	t.Helper()
	for _, s := range updater.Specs() {
		if s.ID == id {
			return &s
		}
	}
	t.Fatalf("%s not declared", id)
	return nil
}

// updater.container_update asks on every call, with the note that it
// ignores the auto-update opt-outs. updater.run asks unless dryRun is true,
// and its note on the opted-out containers is shown unless automatic is
// true (which honors the opt-outs). project_check writes only Arcane's
// stored check results and history and status only read, so none asks.
func TestDestructive_Classification(t *testing.T) {
	tests := []struct {
		name            string
		id              string
		args            map[string]any
		wantDestructive bool
		wantNote        string
	}{
		{"container update always asks", updater.ActionContainerUpdate, map[string]any{"containerId": "d1d1"}, true, "kept out of automatic updates"},
		{"container update async asks too", updater.ActionContainerUpdate, map[string]any{"containerId": "d1d1", "async": true}, true, "autoUpdateExcludedContainers"},
		{"run without arguments asks with the opt-out note", updater.ActionRun, map[string]any{}, true, "Pass automatic=true to leave them alone"},
		{"run with dryRun false asks", updater.ActionRun, map[string]any{"dryRun": false}, true, "com.getarcaneapp.arcane.updater=false"},
		{"run automatic asks without the opt-out note", updater.ActionRun, map[string]any{"automatic": true}, true, ""},
		{"dry run does not ask", updater.ActionRun, map[string]any{"dryRun": true}, false, ""},
		{"dry run with automatic false does not ask", updater.ActionRun, map[string]any{"dryRun": true, "automatic": false}, false, ""},
		{"project check does not ask", updater.ActionProjectCheck, map[string]any{"projectId": "7c99"}, false, ""},
		{"history does not ask", updater.ActionHistory, map[string]any{}, false, ""},
		{"status does not ask", updater.ActionStatus, map[string]any{}, false, ""},
		// Patched images (Arcane v3.4.0): approve and rollback recreate
		// the workload, reject only marks the row.
		{"patch approve asks", updater.ActionPatchDecide, map[string]any{"deploymentId": "d", "action": "approve"}, true, "every replica of a compose service included, are recreated"},
		{"patch rollback asks", updater.ActionPatchDecide, map[string]any{"deploymentId": "d", "action": "Rollback"}, true, "down meanwhile"},
		{"patch reject does not ask", updater.ActionPatchDecide, map[string]any{"deploymentId": "d", "action": "reject"}, false, ""},
		{"patch list does not ask", updater.ActionPatchList, map[string]any{}, false, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := spec(t, tt.id)
			if got := s.DestructiveFor(tt.args); got != tt.wantDestructive {
				t.Errorf("DestructiveFor(%v) = %v, want %v", tt.args, got, tt.wantDestructive)
			}
			note := s.ConfirmNoteFor(tt.args)
			if tt.wantNote == "" && note != "" {
				t.Errorf("ConfirmNoteFor(%v) = %q, want none", tt.args, note)
			}
			if tt.wantNote != "" && !strings.Contains(note, tt.wantNote) {
				t.Errorf("ConfirmNoteFor(%v) = %q, want it to hold %q", tt.args, note, tt.wantNote)
			}
		})
	}
}

// TestHistory_Records: since Arcane v3.3.0 the update engine records every
// result, container updates and container-scoped runs included, so no text
// sends the model to activity.list for them, and the help names the statuses
// and how long a record is kept.
func TestHistory_Records(t *testing.T) {
	s := spec(t, updater.ActionHistory)
	for _, want := range []string{"since Arcane v3.3.0, by updater.container_update and the runs limited to containers", "blocked (the vulnerability gate refused the new image", "Deployments and rollbacks of patched images leave no record either (see updater.patch_list)", "activityHistoryRetentionDays"} {
		if !strings.Contains(s.Usage, want) {
			t.Errorf("usage lacks %q: %s", want, s.Usage)
		}
	}
	if strings.Contains(s.Usage, "are not recorded") {
		t.Errorf("usage still says container updates are not recorded: %s", s.Usage)
	}
	if !slices.Contains(s.RelatedActions, updater.ActionOverview) {
		t.Errorf("related actions %v lack %s", s.RelatedActions, updater.ActionOverview)
	}
}

// TestPruneAfterUpdating_Help: both actions that recreate a container on a
// new image say that the pruneAfterUpdating setting removes the old one, and
// what keeps it.
func TestPruneAfterUpdating_Help(t *testing.T) {
	for _, id := range []string{updater.ActionContainerUpdate, updater.ActionRun} {
		u := spec(t, id).Usage
		for _, want := range []string{"pruneAfterUpdating setting on (off by default, since Arcane v3.4.0)", "unless another container uses it", "lacks images:delete"} {
			if !strings.Contains(u, want) {
				t.Errorf("%s usage lacks %q: %s", id, want, u)
			}
		}
	}
}

// TestBlockedCount_Help: an update the vulnerability gate blocked is in the
// failed count of the two actions that apply updates, but not in that of
// updater.overview, and both say so.
func TestBlockedCount_Help(t *testing.T) {
	const want = "A blocked item also counts in failed, while updater.overview counts it in blocked alone."
	for _, id := range []string{updater.ActionContainerUpdate, updater.ActionRun} {
		if u := spec(t, id).Usage; !strings.Contains(u, want) {
			t.Errorf("%s usage lacks %q: %s", id, want, u)
		}
	}
}

// TestOverview_ReadAndHelp: updater.overview (Arcane v3.3.0 GetOverview,
// updater/service.go:916-1017 at v3.4.1) only reads the stored records, and
// its help states the window, the trend's days with records only, the
// 10-entry lists, the failures and blocked counts of v3.4.0 and where a
// project comes from. Its next steps act on a failure and on a blocked
// update.
func TestOverview_ReadAndHelp(t *testing.T) {
	s := spec(t, updater.ActionOverview)
	if s.Mutating || s.Destructive || s.DestructiveFor(map[string]any{"days": 365}) {
		t.Fatalf("updater.overview Mutating=%v Destructive=%v, want a read", s.Mutating, s.Destructive)
	}
	if s.Since != "v3.3.0" {
		t.Errorf("updater.overview since %q, want v3.3.0", s.Since)
	}
	for _, want := range []string{"Since Arcane v3.3.0", "default 30, 1 to 365", "one point per UTC day with an update, a failure or a blocked update", "since Arcane v3.4.0, blocked", "the 10 most updated", "the 10 newest applied updates", "since Arcane v3.4.0, failures (the 10 newest failed updates with name, error and failedAt, null when there is none)", "Deployments of patched images are not counted", "projectsUnavailable true"} {
		if !strings.Contains(s.Usage, want) {
			t.Errorf("usage lacks %q", want)
		}
	}
	if n := s.ParamNotes["days"].Description; !strings.Contains(n, "1 is today only") || !strings.Contains(n, "30 when left out") {
		t.Errorf("days note: %q", n)
	}
	steps := strings.Join(s.NextSteps, " ")
	for _, want := range []string{"For a container in failures", "`updater.container_update`", "When blocked is above 0, `updater.history`"} {
		if !strings.Contains(steps, want) {
			t.Errorf("next steps lack %q: %s", want, steps)
		}
	}
}

// TestPatchDecide_Help: the help tells a 409 before the attempt from one
// after it (checkDeployment in updater/children/patch/deployment.go at
// v3.4.1 runs once the containers were restarted), names the rollback tag
// as Arcane builds it and says a rejected patch stays rejected (schedule
// skips it). The statuses are tied to the action that leads to them: apply
// saves how an approve ended, decide saves a rollback only when it worked,
// so after a failed one the row says nothing of it and the caller looks at
// the answer and the containers.
func TestPatchDecide_Help(t *testing.T) {
	s := spec(t, updater.ActionPatchDecide)
	for _, want := range []string{
		"409 before anything ran", "comes after the attempt", "After an approve, updater.patch_list then says how it ended", "After a rollback it does not: Arcane changes the row only when the rollback worked", "the ID of that previous image, shown as rollbackRef", "it is final for that patch", "until a newer patch",
		// CheckPatchDeployment scans again behind the gate, a rollback
		// leaves the containers on a local tag, and neither prunes.
		"with the vulnerabilityUpdateGateEnabled setting on it scans the patched image again and fails with 403", "run the rollbackRef tag, which exists only on this host", "whatever pruneAfterUpdating says", "points at another image now",
	} {
		if !strings.Contains(s.Usage, want) {
			t.Errorf("usage lacks %q: %s", want, s.Usage)
		}
	}
	if n := s.ParamNotes["action"].Description; !strings.Contains(n, "that patch is not proposed again") {
		t.Errorf("action note: %q", n)
	}
	steps := strings.Join(s.NextSteps, " ")
	for _, want := range []string{
		"After approve, read the row with `updater.patch_list`, also when the call failed",
		"After rollback, only rolled_back in `updater.patch_list` is done",
		"A row still deployed or failed was not rolled back, and it keeps no error of the attempt",
		"with `container.list` before trying again",
	} {
		if !strings.Contains(steps, want) {
			t.Errorf("next steps lack %q: %s", want, steps)
		}
	}
	// A failed row left on the patched image is rolled back, not approved
	// again, and only a pending one can be rejected (decide).
	list := spec(t, updater.ActionPatchList)
	if steps = strings.Join(list.NextSteps, " "); !strings.Contains(steps, "reject for a pending one, rollback for a deployed one or a failed one with rollbackRef") || !strings.Contains(steps, "`job.run` with jobId auto-patch") {
		t.Errorf("patch_list's next steps: %s", steps)
	}
	// Only the job proposes (schedule), so an empty list needs a reason.
	for _, want := range []string{"Only the auto-patch job adds rows", "a patch made by hand with image.patch is not offered here", "imageAutoPatchProjects sets the project to approval", "An empty list means the job proposed nothing yet"} {
		if !strings.Contains(list.Usage, want) {
			t.Errorf("patch_list usage lacks %q: %s", want, list.Usage)
		}
	}
}

// The help names Arcane v3's merged actions with the action that selects
// the old behavior: project.lifecycle with updateservices, project.deploy
// with redeploy, image_update.check_images with all. The v2 names
// (project.update_services, project.redeploy, image_update.check_all) are
// gone from the catalog, so a text still naming one would send the model
// to an action that does not exist.
func TestTexts_V3ActionNames(t *testing.T) {
	tests := []struct {
		id      string
		related []string
		steps   []string
	}{
		{updater.ActionProjectCheck, []string{"project.lifecycle", "project.deploy"}, []string{"`project.lifecycle` with action updateservices", "`project.deploy` with action redeploy"}},
		{updater.ActionRun, []string{"image_update.check_images"}, []string{"`image_update.check_images` with action all", "`project.lifecycle` with action updateservices"}},
	}
	for _, tt := range tests {
		t.Run(tt.id, func(t *testing.T) {
			s := spec(t, tt.id)
			for _, want := range tt.related {
				if !slices.Contains(s.RelatedActions, want) {
					t.Errorf("related actions %v lack %s", s.RelatedActions, want)
				}
			}
			steps := strings.Join(s.NextSteps, " ")
			for _, want := range tt.steps {
				if !strings.Contains(steps, want) {
					t.Errorf("next steps lack %q: %s", want, steps)
				}
			}
		})
	}
	for _, s := range updater.Specs() {
		for _, text := range append(texts(s), s.RelatedActions...) {
			for _, stale := range []string{"project.update_services", "project.redeploy", "image_update.check_all"} {
				if strings.Contains(text, stale) {
					t.Errorf("%s names the v2 action %s: %s", s.ID, stale, text)
				}
			}
		}
	}
}

// Served text (D47): printable ASCII and no semicolon in every text the
// overlay writes.
func TestTexts_D47(t *testing.T) {
	for _, s := range updater.Specs() {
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
	out := append([]string{s.Description, s.Usage, s.NoNextSteps, s.Rendering.Empty}, s.NextSteps...)
	if s.ConfirmNote != nil {
		out = append(out, s.ConfirmNote.Text)
	}
	for _, p := range s.ParamNotes {
		out = append(out, p.Description)
	}
	return out
}
