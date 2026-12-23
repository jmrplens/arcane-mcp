// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package project_test

import (
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools/project"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// spec returns the project action id from the domain's own declarations.
func spec(t *testing.T, id string) toolutil.ActionSpec {
	t.Helper()
	for _, s := range project.Specs() {
		if s.ID == id {
			return s
		}
	}
	t.Fatalf("%s missing", id)
	return toolutil.ActionSpec{}
}

// TestUsage_ArcaneV321 holds the help to what Arcane v3.2.1 changed for
// projects (its release notes): the outside-root refusal (#5135), the
// shared-directory refusal of destroy (#5133), notMounted (#5173), the
// redeploy pull policy (#5116) and namespace dependents of updateservices.
func TestUsage_ArcaneV321(t *testing.T) {
	cases := []struct {
		id   string
		want []string
		not  []string
	}{
		{project.ActionUpdate, []string{"outside every configured projects directory", "400"}, nil},
		{project.ActionWorkspaceGet, []string{"outside every configured projects directory"}, nil},
		{project.ActionWorkspaceUpdate, []string{"outside every configured projects directory", "rolled back even when the call is cut off"}, nil},
		{project.ActionDestroy, []string{"is a projects directory or holds another project", "removeFiles=false", "volume.delete removes it", "later releases stop the helper first"}, []string{"0 keeps it until removed"}},
		{project.ActionDirectories, []string{"notMounted", "exists", "environment-settings:read", "the answer is the same"}, []string{"as the settings page shows them"}},
		{project.ActionDeploy, []string{"since Arcane v3.3.0 only those tagged latest or untagged", "an older Arcane pulls none of them then", "is pulled by the deploy itself"}, []string{"whatever this says", "unless pullPolicy is passed"}},
		{project.ActionLifecycle, []string{"network, ipc or pid namespace", "restart true"}, nil},
		{project.ActionExport, []string{"at least 1 GiB", "disk of its temporary directory (where uploads are staged)"}, []string{"data disk"}},
		{project.ActionImport, []string{"at least 1 GiB", "with any container, running or stopped"}, []string{"a running Compose stack"}},
		{project.ActionTransfer, []string{"5% of its disk, and at least 1 GiB, free", "the webhooks that act on it alone", "one with several resourceIds keeps naming the source"}, []string{"points its webhooks"}},
	}
	for _, c := range cases {
		s := spec(t, c.id)
		for _, w := range c.want {
			if !strings.Contains(s.Usage, w) {
				t.Errorf("%s usage lacks %q: %s", c.id, w, s.Usage)
			}
		}
		for _, n := range c.not {
			if strings.Contains(s.Usage, n) {
				t.Errorf("%s usage still says %q", c.id, n)
			}
		}
	}
}

// TestParamNotes_ArcaneV321 holds the parameter notes that v3.2.1 changed.
func TestParamNotes_ArcaneV321(t *testing.T) {
	cases := []struct{ id, param, want string }{
		{project.ActionDestroy, "removeFiles", "holds another project"},
		{project.ActionDestroy, "removeVolumes", "Before Arcane v3.4.0 a volume that an idle Arcane volume helper still mounted"},
		{project.ActionDirectories, "view", "The list is the same either way"},
		{project.ActionDeploy, "pullPolicy", "skips the pre-deploy pull"},
	}
	for _, c := range cases {
		note := spec(t, c.id).ParamNotes[c.param].Description
		if !strings.Contains(note, c.want) {
			t.Errorf("%s %s note lacks %q: %s", c.id, c.param, c.want, note)
		}
	}
}

// TestUsage_ArcaneV341 holds the help to what Arcane v3.4.0 and v3.4.1
// added to projects: compose revisions (#5382), metrics (#5254),
// pruneAfterUpdating, the rate-limit retries, bind mounts in project
// backups only (#5385).
func TestUsage_ArcaneV341(t *testing.T) {
	cases := []struct {
		id   string
		want []string
		not  []string
	}{
		{project.ActionCompose, []string{"composeHash", "project.get"}, nil},
		{project.ActionUpdate, []string{"saved as a revision (project.revision_list)", "composeHistoryLimit setting is 0", "The .env file is not saved"}, nil},
		{project.ActionRevisionList, []string{"the files in use now are not in the list", "the oldest go at the next save, and 0 saves none and leaves the saved ones", "agent for a call made on a remote environment", "System for an automatic image update", "for project_backup.restore"}, []string{"Arcane for an automatic image update"}},
		{project.ActionRevisionGet, []string{"restoreRevisionId restores nothing by itself", "one-way GitOps sync", "gives 404"}, []string{"archived or Git-managed"}},
		{project.ActionMetrics, []string{"100 is every core busy", "metricsSampleInterval setting, 30 by default", "An unknown project gives 404"}, nil},
		{project.ActionDeploy, []string{"tried up to 5 times", "at most 10 seconds", "fails it at once). With the pruneAfterUpdating setting on (off by default, since Arcane v3.4.0)", "its only tag included, unless another container uses it, it has several tags or a rollback or rebuild-hold tag Arcane set, or the caller lacks images:delete. A removal that fails is only logged."}, []string{"when no container uses it any more"}},
		{project.ActionLifecycle, []string{"fails updateservices before any container is touched", "goes on with the local image unless the service's pull policy resolves to always", "tried up to 5 times", "With the pruneAfterUpdating setting on (off by default, since Arcane v3.4.0)", "it has several tags or a rollback or rebuild-hold tag Arcane set"}, []string{"when no container uses it any more"}},
		{project.ActionExport, []string{"never that of a host directory bind mounted from outside the project folder"}, nil},
		{project.ActionExportOptions, []string{"are not listed, since an export never holds them"}, nil},
	}
	for _, c := range cases {
		s := spec(t, c.id)
		for _, w := range c.want {
			if !strings.Contains(s.Usage, w) {
				t.Errorf("%s usage lacks %q: %s", c.id, w, s.Usage)
			}
		}
		for _, n := range c.not {
			if strings.Contains(s.Usage, n) {
				t.Errorf("%s usage still says %q", c.id, n)
			}
		}
	}
}

// Only project.compose and the answer of project.update carry composeHash
// (Arcane v3.4.1 project/service.go GetProjectDetails), so the restore names
// project.compose as its source, never project.get.
func TestComposeHash_ComesFromProjectCompose(t *testing.T) {
	note := spec(t, project.ActionUpdate).ParamNotes["expectedComposeHash"].Description
	if !strings.Contains(note, "The composeHash of `project.compose`") || !strings.Contains(note, "`project.get` returns none") {
		t.Errorf("expectedComposeHash note %q does not name project.compose as the source", note)
	}
	steps := strings.Join(spec(t, project.ActionRevisionGet).NextSteps, " ")
	if !strings.Contains(steps, "the composeHash `project.compose` shows now") || strings.Contains(steps, "project.get") {
		t.Errorf("revision_get next steps %q do not take the hash from project.compose", steps)
	}
}

// TestDestructive_ProjectActions: what deletes or replaces state asks for
// confirm, and only those calls of the mixed routes.
func TestDestructive_ProjectActions(t *testing.T) {
	cases := []struct {
		id   string
		args map[string]any
		want bool
	}{
		{project.ActionDestroy, map[string]any{"projectId": "p"}, true},
		{project.ActionDeploy, map[string]any{"projectId": "p", "action": "up"}, false},
		{project.ActionDeploy, map[string]any{"projectId": "p", "action": "redeploy"}, true},
		{project.ActionDeploy, map[string]any{"projectId": "p", "action": "up", "removeOrphans": true}, true},
		{project.ActionLifecycle, map[string]any{"projectId": "p", "action": "restart"}, false},
		{project.ActionLifecycle, map[string]any{"projectId": "p", "action": "down"}, true},
		{project.ActionLifecycle, map[string]any{"projectId": "p", "action": "updateservices"}, true},
		{project.ActionTransfer, map[string]any{"projectId": "p", "mode": "copy"}, false},
		{project.ActionTransfer, map[string]any{"projectId": "p", "mode": "move"}, true},
		{project.ActionTransfer, map[string]any{"projectId": "p", "mode": "copy", "includeVolumes": true}, true},
	}
	for _, c := range cases {
		s := spec(t, c.id)
		if got := s.Destructive && s.DestructiveFor(c.args); got != c.want {
			t.Errorf("%s %v destructive = %v, want %v", c.id, c.args, got, c.want)
		}
	}
}
