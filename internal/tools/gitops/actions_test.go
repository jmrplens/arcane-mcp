// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package gitops_test

import (
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools/gitops"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

func spec(t *testing.T, id string) *toolutil.ActionSpec {
	t.Helper()
	for _, s := range gitops.Specs() {
		if s.ID == id {
			return &s
		}
	}
	t.Fatalf("%s not declared", id)
	return nil
}

// gitops.create adopts and rewrites an existing project only when projectId
// is sent (Arcane v3.2.0 insertSyncRecord and the first run), so only then
// does a call need confirmation, with the note naming what it rewrites.
func TestCreate_DestructiveOnlyWithProjectID(t *testing.T) {
	s := spec(t, gitops.ActionCreate)
	for _, tc := range []struct {
		args map[string]any
		want bool
	}{
		{map[string]any{"name": "web", "repositoryId": "r", "branch": "main", "composePath": "compose.yaml"}, false},
		{map[string]any{"name": "web", "repositoryId": "r", "branch": "main", "projectId": "p"}, true},
		{map[string]any{"name": "web", "repositoryId": "r", "branch": "main", "projectId": nil}, true},
	} {
		if got := s.DestructiveFor(tc.args); got != tc.want {
			t.Errorf("DestructiveFor(%v) = %v, want %v", tc.args, got, tc.want)
		}
		note := s.ConfirmNoteFor(tc.args)
		if got := strings.Contains(note, "writes the repository's files over that project's"); got != tc.want {
			t.Errorf("ConfirmNoteFor(%v) = %q, want the note: %v", tc.args, note, tc.want)
		}
	}
}

// gitops.delete is always destructive, and names the Swarm stack it removes
// only when removeStack is true.
func TestDelete_ConfirmNote_OnlyWithRemoveStack(t *testing.T) {
	s := spec(t, gitops.ActionDelete)
	for _, tc := range []struct {
		args map[string]any
		want bool
	}{
		{map[string]any{"syncId": "s", "removeStack": true}, true},
		{map[string]any{"syncId": "s", "removeStack": false}, false},
		{map[string]any{"syncId": "s"}, false},
	} {
		if !s.DestructiveFor(tc.args) {
			t.Errorf("DestructiveFor(%v) = false, want true", tc.args)
		}
		note := s.ConfirmNoteFor(tc.args)
		if got := strings.Contains(note, "removes the Swarm stack"); got != tc.want {
			t.Errorf("ConfirmNoteFor(%v) = %q, want the note: %v", tc.args, note, tc.want)
		}
	}
}

// gitops.sync and gitops.backup_resolve_conflict say what they overwrite on
// every call.
func TestSyncAndResolve_ConfirmNotes(t *testing.T) {
	for id, want := range map[string]string{
		gitops.ActionSync:                  "a backup run pushes a commit",
		gitops.ActionBackupResolveConflict: "use_repository writes the repository's files over the project's",
	} {
		if note := spec(t, id).ConfirmNoteFor(map[string]any{"syncId": "s", "strategy": "use_arcane"}); !strings.Contains(note, want) {
			t.Errorf("%s ConfirmNoteFor = %q, want %q", id, note, want)
		}
	}
}

// Arcane v3.2.1 refuses a disabled repository on create, sync and resolve
// (#5172) and stores explicit zero limits and backupOnSave false on create
// (#5168): the texts say so and no longer describe the v3.2.0 behavior.
func TestTexts_V321(t *testing.T) {
	for id, want := range map[string]string{
		gitops.ActionCreate:                "refused with 400 repository is disabled",
		gitops.ActionSync:                  "refused with 400 repository is disabled",
		gitops.ActionBackupResolveConflict: "A disabled repository is refused with 400",
	} {
		if u := spec(t, id).Usage; !strings.Contains(u, want) {
			t.Errorf("%s usage misses %q: %s", id, want, u)
		}
	}
	// Only a deploy sync whose last run succeeded skips an unchanged branch
	// (sync.Unchanged), and resolve needs gitops:read plus the mode's
	// permissions (authz.GitOpsBackupResolveConditions).
	for id, want := range map[string]string{
		gitops.ActionSync:                  "A scheduled run of a deploy sync is skipped",
		gitops.ActionBackupResolveConflict: "Needs gitops:read, plus gitops:backup on a backup sync, or gitops:bidirectional and gitops:sync on a bidirectional one.",
	} {
		if u := spec(t, id).Usage; !strings.Contains(u, want) {
			t.Errorf("%s usage misses %q: %s", id, want, u)
		}
	}
	if u := spec(t, gitops.ActionSync).Usage; !strings.Contains(u, "gitSyncTimeout") || strings.Contains(u, "5 minutes") {
		t.Errorf("gitops.sync usage does not name gitSyncTimeout: %s", u)
	}
	for _, s := range gitops.Specs() {
		texts := []string{s.Usage}
		for _, p := range s.ParamNotes {
			texts = append(texts, p.Description)
		}
		for _, text := range texts {
			for _, stale := range []string{"still used", "column default", "v3.2.0 stores"} {
				if strings.Contains(text, stale) {
					t.Errorf("%s keeps the v3.2.0 text %q: %s", s.ID, stale, text)
				}
			}
		}
	}
}

// TestTexts_RedeployPolicy: Arcane v3.3.0 resolveRedeployPolicy (#5202)
// offers the policy on create, import and update, and the run's
// confirmation says what each value does.
func TestTexts_RedeployPolicy(t *testing.T) {
	for _, c := range []struct{ id, param string }{
		{gitops.ActionCreate, "redeployPolicy"},
		{gitops.ActionImport, "body[].redeployPolicy"},
		{gitops.ActionUpdate, "redeployPolicy"},
	} {
		n := spec(t, c.id).ParamNotes[c.param].Description
		for _, want := range []string{"Since Arcane v3.3.0", "running (the default)", "always redeploys it even when stopped"} {
			if !strings.Contains(n, want) {
				t.Errorf("%s %s note lacks %q: %s", c.id, c.param, want, n)
			}
		}
	}
	if n := spec(t, gitops.ActionUpdate).ParamNotes["redeployPolicy"].Description; !strings.Contains(n, "Left out it keeps its value") {
		t.Errorf("gitops.update redeployPolicy note does not say it is kept: %s", n)
	}
	if note := spec(t, gitops.ActionSync).ConfirmNoteFor(map[string]any{"syncId": "s"}); !strings.Contains(note, "with never not at all") {
		t.Errorf("gitops.sync note does not say never skips the redeploy: %s", note)
	}
}

// TestTexts_V341 holds the texts to Arcane v3.4.1: an always policy redeploys
// an unchanged sync, changedFilesOnly skips one, and drift is recorded
// (#5389), a chosen override goes with syncDirectory (#5350), a commit
// message (#5444), and a saved gitSyncMax setting overrides every sync's own
// limit (#5458).
func TestTexts_V341(t *testing.T) {
	for _, c := range []struct {
		id, param string // param "" is the usage
		want      []string
	}{
		{gitops.ActionSync, "", []string{"always also redeploys when nothing changed on a run by this action or a webhook (by job.run only on the local environment)", "this call skips only with changedFilesOnly", "answers skipped true"}},
		{gitops.ActionSync, "changedFilesOnly", []string{"No managed files changed", "whatever redeployPolicy says", "newest 32", "Ignored by backup and bidirectional syncs"}},
		{gitops.ActionStatus, "", []string{"in_sync, configuration, runtime, both, or unknown", "checkDrift=true checks it now", "nothing is corrected by itself", "With redeployPolicy never only the files are compared", "the .env at the project's root left out"}},
		{gitops.ActionStatus, "checkDrift", []string{"now", "what the last check found", "Ignored on a backup sync"}},
		{gitops.ActionGet, "", []string{"the sync limits in force", "commitMessage", "drift"}},
		{gitops.ActionList, "", []string{"carries drift"}},
		{gitops.ActionCreate, "commitMessage", []string{"at most 200 characters", "{project} and {user}", "On a remote environment that user is always agent", "A deploy sync refuses a value with 400"}},
		{gitops.ActionUpdate, "commitMessage", []string{"An empty string goes back to that default"}},
	} {
		s := spec(t, c.id)
		text := s.Usage
		if c.param != "" {
			text = s.ParamNotes[c.param].Description
		}
		for _, w := range c.want {
			if !strings.Contains(text, w) {
				t.Errorf("%s %s lacks %q: %s", c.id, c.param, w, text)
			}
		}
	}
	for _, c := range []struct{ id, prefix string }{{gitops.ActionCreate, ""}, {gitops.ActionUpdate, ""}, {gitops.ActionImport, "body[]."}} {
		notes := spec(t, c.id).ParamNotes
		for _, p := range []string{"maxSyncFiles", "maxSyncTotalSize", "maxSyncBinarySize"} {
			if n := notes[c.prefix+p].Description; !strings.Contains(n, "since Arcane v3.4.0 a saved setting, even one at its default, applies to every") {
				t.Errorf("%s %s note does not say a saved setting wins: %s", c.id, p, n)
			}
		}
	}
	for _, id := range []string{gitops.ActionCreate, gitops.ActionUpdate} {
		if n := spec(t, id).ParamNotes["composeOverridePath"].Description; !strings.Contains(n, "takes the place of the standard override files") || strings.Contains(n, "Refused with syncDirectory") {
			t.Errorf("%s composeOverridePath note is not v3.4.1's: %s", id, n)
		}
	}
}

// TestTexts_V350 holds the texts to Arcane v3.5.0: a variable deleted from
// the project's .env leaves the sync too (#5837), with a 409 when the
// variables change during the run, and a directory sync refuses an archived
// project as the others do (#5643).
func TestTexts_V350(t *testing.T) {
	for _, c := range []struct {
		id, param string // param "" is the usage
		want      []string
	}{
		{gitops.ActionCreate, "envContent", []string{"Since Arcane v3.5.0", "deleted from the project's .env stays deleted", "where an older Arcane writes it back", "`project.update` takes it out of the sync at once, and after an edit of the file outside Arcane the next run does"}},
		{gitops.ActionUpdate, "envContent", []string{"deleted from the project's .env stays deleted"}},
		{gitops.ActionSync, "", []string{"archived project fails (project.lifecycle unarchive first)", "an Arcane older than v3.5.0 still writes one whose sync has syncDirectory", "when the sync's envContent changed during the run"}},
	} {
		s := spec(t, c.id)
		text := s.Usage
		if c.param != "" {
			text = s.ParamNotes[c.param].Description
		}
		for _, w := range c.want {
			if !strings.Contains(text, w) {
				t.Errorf("%s %s lacks %q: %s", c.id, c.param, w, text)
			}
		}
	}
}

// TestTexts_AlwaysUnchanged: which runs redeploy an unchanged always sync
// (Arcane v3.4.1, gitops/children/sync/service.go). An agent records job.run
// as a remote run, which redeploys nothing unchanged: only the local
// environment's job.run does.
func TestTexts_AlwaysUnchanged(t *testing.T) {
	for _, c := range []struct{ id, param string }{
		{gitops.ActionCreate, "redeployPolicy"},
		{gitops.ActionImport, "body[].redeployPolicy"},
		{gitops.ActionUpdate, "redeployPolicy"},
	} {
		n := spec(t, c.id).ParamNotes[c.param].Description
		for _, want := range []string{
			"also redeploys a deploy sync when the files did not change, on every run by `gitops.sync` or a webhook, and by `job.run` on the local environment only",
			"nor does `job.run` on a remote environment: both are skipped while the branch has not moved",
		} {
			if !strings.Contains(n, want) {
				t.Errorf("%s %s note lacks %q: %s", c.id, c.param, want, n)
			}
		}
	}
}

// TestStatus_NextSteps_RuntimeDrift: a drifted project is deployed, a
// drifted stack, which has no project to deploy, is synced again.
func TestStatus_NextSteps_RuntimeDrift(t *testing.T) {
	var project, stack bool
	for _, step := range spec(t, gitops.ActionStatus).NextSteps {
		project = project || strings.Contains(step, "runtime on a project, `project.deploy`")
		stack = stack || strings.Contains(step, "runtime on a swarm_stack sync, `gitops.sync`") && !strings.Contains(step, "project.deploy")
	}
	if !project || !stack {
		t.Errorf("gitops.status next steps name the repair of a project: %v, of a stack: %v", project, stack)
	}
}

// TestServedText_D47: every text the overlay writes is printable ASCII
// without a semicolon.
func TestServedText_D47(t *testing.T) {
	for _, s := range gitops.Specs() {
		texts := append([]string{s.Usage, s.NoNextSteps}, s.NextSteps...)
		for _, n := range s.ParamNotes {
			texts = append(texts, n.Description)
		}
		if s.ConfirmNote != nil {
			texts = append(texts, s.ConfirmNote.Text)
		}
		for _, text := range texts {
			if i := strings.IndexFunc(text, func(r rune) bool { return r < 0x20 || r > 0x7e || r == ';' }); i >= 0 {
				t.Errorf("%s has %q outside D47 text in %q", s.ID, text[i:i+1], text)
			}
		}
	}
}
