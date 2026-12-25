// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package projectbackup_test

import (
	"os"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools/projectbackup"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

func spec(t *testing.T, id string) *toolutil.ActionSpec {
	t.Helper()
	for _, s := range projectbackup.Specs() {
		if s.ID == id {
			return &s
		}
	}
	t.Fatalf("%s not declared", id)
	return nil
}

// restore and delete ask for confirmation whatever the arguments: restore
// is exact (files and data the backup does not hold are deleted) and a call
// that selects nothing is refused, delete forgets the snapshots.
// restore_as_new does not: it creates a project and volumes and refuses
// every existing one (Arcane v3.2.1 bundle/service.go RestoreAsNew), so the
// generator's destructive guess for the word restore is overridden.
// policies_update replaces configuration only, as volume_backup.policy_update
// does: no backup is deleted by the call.
func TestDestructive_ProjectBackupActions(t *testing.T) {
	cases := []struct {
		id                    string
		mutating, destructive bool
		args                  map[string]any
	}{
		{projectbackup.ActionList, false, false, map[string]any{"projectId": "p"}},
		{projectbackup.ActionGet, false, false, map[string]any{"projectId": "p", "backupId": "b"}},
		{projectbackup.ActionOptions, false, false, map[string]any{"projectId": "p"}},
		{projectbackup.ActionPoliciesGet, false, false, map[string]any{"projectId": "p"}},
		{projectbackup.ActionCreate, true, false, map[string]any{"projectId": "p", "volumes": []any{}, "stopContainers": true}},
		{projectbackup.ActionPoliciesUpdate, true, false, map[string]any{"projectId": "p", "policies": []any{}}},
		{projectbackup.ActionRestoreAsNew, true, false, map[string]any{"projectId": "p", "backupId": "b", "name": "n", "shareExternalVolumes": true, "start": true}},
		{projectbackup.ActionRestore, true, true, map[string]any{"projectId": "p", "backupId": "b", "files": false, "volumes": []any{"db"}, "redeploy": false}},
		{projectbackup.ActionDelete, true, true, map[string]any{"projectId": "p", "backupId": "b"}},
	}
	for _, c := range cases {
		s := spec(t, c.id)
		if s.Mutating != c.mutating || s.Destructive != c.destructive {
			t.Errorf("%s Mutating=%v Destructive=%v, want %v %v", c.id, s.Mutating, s.Destructive, c.mutating, c.destructive)
		}
		if s.DestructiveWhen != nil {
			t.Errorf("%s DestructiveWhen = %v, want none", c.id, s.DestructiveWhen)
		}
		for _, args := range []map[string]any{{}, c.args} {
			if got := s.DestructiveFor(args); got != c.destructive {
				t.Errorf("%s DestructiveFor(%v) = %v, want %v", c.id, args, got, c.destructive)
			}
		}
	}
	if spec(t, projectbackup.ActionRestoreAsNew).Idempotent {
		t.Errorf("restore_as_new is idempotent, want not: a second call refuses the existing name")
	}
}

// The refusals without confirm carry their notes, and the other actions
// have none.
func TestConfirmNotes(t *testing.T) {
	want := map[string][]string{
		projectbackup.ActionDelete: {
			"forgotten locally and on S3",
			"can no longer be restored to this point in time",
		},
		projectbackup.ActionRestore: {
			"replaced by the backup's",
			"files and data the backup does not hold are deleted",
			"A running project is stopped for the restore",
			"A local safety backup is taken first and a failed restore rolls back to it",
			"A host path in volumes is a bind mount: that directory of the host is overwritten in place",
		},
	}
	for id, sentences := range want {
		note := spec(t, id).ConfirmNoteFor(map[string]any{"projectId": "p", "backupId": "b"})
		for _, w := range sentences {
			if !strings.Contains(note, w) {
				t.Errorf("%s confirm note %q lacks %q", id, note, w)
			}
		}
	}
	for _, id := range []string{
		projectbackup.ActionList, projectbackup.ActionGet, projectbackup.ActionCreate, projectbackup.ActionOptions,
		projectbackup.ActionPoliciesGet, projectbackup.ActionPoliciesUpdate, projectbackup.ActionRestoreAsNew,
	} {
		if n := spec(t, id).ConfirmNote; n != nil {
			t.Errorf("%s has a confirm note %q", id, n.Text)
		}
	}
}

// The sentences that hold what Arcane v3.2.1 does (project/children/backup
// handler.go, service.go and children/policies/service.go,
// project/children/bundle/service.go RestoreAsNew and Options,
// backup/restore.go and backup/service.go), and none of the claims they
// replaced.
func TestUsage_ArcaneV321(t *testing.T) {
	notFound := "A backup of another project, or an unknown one, gives 404 project backup not found."
	busy := "409 a backup or restore of this project is already running"
	remote := "On a remote environment the call runs on that environment's agent, which keeps its own backups."
	succeeded := "Only a backup whose status is succeeded can be restored"
	want := map[string][]string{
		projectbackup.ActionList: {
			"trigger (manual, scheduled, safety for the backup a restore takes first, or discovered for one `backup.project_discover` recorded)",
			"global-project:<policy>:<project> for a global one",
			"s3DestinationName and remoteAvailable",
			"an unknown projectId gives an empty list, and the backups of a destroyed project stay listed under its old ID",
			remote, "Needs projects:read.",
		},
		projectbackup.ActionGet: {
			"it leaves out s3DestinationName and remoteAvailable, and unlike `project_backup.create` the activityId",
			notFound, remote, "Needs projects:read.",
		},
		projectbackup.ActionCreate: {
			"answers 202 at once with the new backup: id, status running and the activityId of its run",
			"left out, every volume that exists and keeps its data in Docker",
			"[] none, so only the files",
			"the volume holding Arcane's backups are refused with 400",
			"stopContainers defaults to true",
			"since Arcane v3.5.0, the Docker socket proxy Arcane connects through when the project holds it",
			"also needs projects:down and projects:deploy while they run, 403 otherwise",
			"an Arcane that runs in a container the Docker daemon it manages does not hold (DOCKER_HOST pointing at another daemon) finds no container of its own, and every backup it starts ends failed with failed to inspect Arcane container mounts",
			"A local_s3 backup whose S3 copy fails still ends succeeded, with destination local and the error kept",
			"Project and volume backups share the environment's backup repository",
			busy, remote, "Needs projects:backup.",
		},
		projectbackup.ActionDelete: {
			"forgets its snapshots in the local repository and on S3",
			"The S3 copy of a backup another Arcane instance wrote (recorded by `backup.project_discover`) is left on S3",
			"the call fails and the backup stays, with destination narrowed to the copy that is left",
			notFound, busy, remote, "Needs projects:backup.",
		},
		projectbackup.ActionRestore: {
			"answers 202 at once with an activity",
			"a call that selects neither is refused with 400",
			"The restore is exact: files and volume data the backup does not hold are deleted.",
			"trigger safety in `project_backup.list`, kept until deleted",
			"redeploy defaults to whether the project was running: false leaves a running project stopped, true also deploys a stopped one",
			"with 409 for an archived project, and with " + busy,
			"The call still answers 202 when a GitOps sync manages the files, the project runs Arcane itself, its folder holds other mounts, a container of it is paused",
			"a path that overlaps a selected bind mount, as Arcane's own container does for one inside its projects directory",
			"the restore's activity then fails before anything is changed",
			succeeded, notFound, busy, remote, "Needs projects:restore.",
			"Restoring the files also needs projects:update, and creating a missing volume needs volumes:create (403 otherwise)",
		},
		projectbackup.ActionRestoreAsNew: {
			"It runs to the end before answering and returns the new project",
			"every volume whose data the backup holds except external ones",
			"restoring any volume needs volumes:create (403 otherwise)",
			"refused with 400 unless shareExternalVolumes is true",
			"Nothing existing is replaced: a name whose Compose project already has containers (running or not), an existing project folder and volumes that already exist are refused with 409",
			"a failure after the project was created removes the new project and its volumes",
			"a failed deploy answers with an error but leaves the restored project in place",
			succeeded, notFound, busy, remote, "Needs projects:create, and projects:read on the backed up project.",
		},
		projectbackup.ActionPoliciesGet: {
			"s3Available says whether any S3 destination exists",
			"an unknown projectId gives an empty list",
			remote, "Needs projects:read.",
		},
		projectbackup.ActionPoliciesUpdate: {
			"one without id creates a policy, and policies left out are deleted with their schedules ([] removes all)",
			"Their backups are not deleted by this call",
			"keeps its newest retentionCount succeeded and newest retentionCount failed backups",
			"unmanagedBackupRetentionDays days later (a setting, 0 keeps them)",
			"a retentionCount outside 0 to 3650",
			"An id that is no policy of this project, or the same id twice, is refused with 400 (500 on Arcane older than v3.5.0).",
			"An unknown project gives 404.",
			"An enabled project policy makes the global project policies skip this project.",
			remote, "Needs projects:backup.",
		},
		projectbackup.ActionOptions: {
			"kind (named, external or driverOpts)",
			"inUse (a running container outside the project mounts it)",
			"backupStore (the volume holding Arcane's backups, never backed up)",
			"kind bind, key and name the absolute host path, included false since only naming the path backs one up",
			"a container of the project mounts, running or stopped, so none before the first deploy",
			"Their inUse is never true, so it does not show that a container outside the project uses the directory, which makes a restore of it fail.",
			"a directory inside the projects directory it mounts is backed up but cannot be restored in place",
			"together with any directory inside them or holding them, are the project folder (backed up with the files), the host directory of Arcane's own backups and system paths",
			"a directory inside another listed one (backed up with it)",
			"Naming one of these in volumes is refused with 400.",
			"`project.export_options` is the same answer without the bind mounts.",
			remote, "Needs projects:backup.",
		},
	}
	// v3.2.0 phrasings the code does not support: get reporting the
	// activityId and where the snapshots are, create returning only an
	// activity, a restore that always starts the project again, and six-field
	// cron.
	gone := []string{
		"and the activityId of its run. Needs",
		"returns an activity at once (202)",
		"A running project is stopped and started again",
		"0 0 3 * * *",
		"Arcane v3.2.0",
	}
	for id, sentences := range want {
		s := spec(t, id)
		for _, w := range sentences {
			if !strings.Contains(s.Usage, w) {
				t.Errorf("%s usage lacks %q", id, w)
			}
		}
		for _, g := range gone {
			if strings.Contains(s.Usage, g) {
				t.Errorf("%s usage still says %q", id, g)
			}
		}
	}
}

// What Arcane v3.5.0 answers to a wrong policy id (backup/service.go
// Reconcile) and does with S3 copies of a policy whose S3 is off.
func TestParamNotes_PoliciesUpdateV350(t *testing.T) {
	notes := spec(t, projectbackup.ActionPoliciesUpdate).ParamNotes
	for param, want := range map[string]string{
		"policies[].id":             "is refused with 400 (500 on Arcane older than v3.5.0) and changes nothing",
		"policies[].retentionCount": "While s3Enabled is false, the S3 copies stay",
	} {
		if got := notes[param].Description; !strings.Contains(got, want) {
			t.Errorf("%s note %q lacks %q", param, got, want)
		}
	}
}

// Bind mounts (Arcane v3.4.0, #5385) are backed up and restored only by
// name, since a restore overwrites a directory of the host: every action
// that takes volumes says so in its usage or its volumes note.
func TestBindMounts_OnlyByName(t *testing.T) {
	usage := map[string]string{
		projectbackup.ActionCreate:         "never backed up unless volumes names its absolute path",
		projectbackup.ActionRestore:        "restored only when volumes names its host path, and that directory of the host is then overwritten in place",
		projectbackup.ActionRestoreAsNew:   "its data is never restored here",
		projectbackup.ActionPoliciesUpdate: "backed up only when volumes names its host path",
	}
	for id, w := range usage {
		if got := spec(t, id).Usage; !strings.Contains(got, w) {
			t.Errorf("%s usage lacks %q: %s", id, w, got)
		}
	}
	notes := map[string][2]string{
		projectbackup.ActionCreate:         {"volumes", "and no bind mount"},
		projectbackup.ActionRestore:        {"volumes", "and no bind mount"},
		projectbackup.ActionRestoreAsNew:   {"volumes", "A bind mount cannot be named"},
		projectbackup.ActionPoliciesUpdate: {"policies[].volumes", "and no bind mount"},
	}
	for id, w := range notes {
		if got := spec(t, id).ParamNotes[w[0]].Description; !strings.Contains(got, w[1]) {
			t.Errorf("%s %s note %q lacks %q", id, w[0], got, w[1])
		}
	}
}

// Arcane v3.2.1 registers restore-as-new with projects:create
// (backend/internal/project/module.go:417) and checks projects:read on the
// backed up project in the handler (handler.go:609), while its description
// says "Requires projects:read": the overlay serves a description that
// names the route's permission first, and the rest of Arcane's text.
func TestDescription_RestoreAsNewNamesTheRoutePermission(t *testing.T) {
	d := spec(t, projectbackup.ActionRestoreAsNew).Description
	want := "Create a project from the backup's files and the data of the selected volumes, restored into new volumes. The backed up project is left as it is. " +
		"Requires projects:create, and projects:read on the backed up project, and volumes:create when volumes are restored. Start deploys the project and requires projects:deploy."
	if d != want {
		t.Errorf("description =\n%q\nwant\n%q", d, want)
	}
	// The override is needed only while Arcane's own text, which the
	// generator copies from the vendored spec, still says it: a release
	// that corrects or rewrites it fails here, so the sync re-reads it.
	generated, err := os.ReadFile("zz_generated_actions.go")
	if err != nil {
		t.Fatalf("read the generated actions: %v", err)
	}
	if !strings.Contains(string(generated), "Requires projects:read, and volumes:create when volumes are restored.") {
		t.Error("Arcane changed its restore_as_new description: re-check the overlay's Description against it, or drop the override")
	}
}

// The parameter notes the discovery baseline needed, and the claims they
// hold.
func TestParamNotes(t *testing.T) {
	want := map[string]map[string]string{
		projectbackup.ActionCreate: {
			"s3DestinationId": "Required for destination s3 or local_s3 (400 without it)",
			"volumes":         "An empty list backs up only the project files.",
		},
		projectbackup.ActionList: {
			"projectId": "An unknown ID gives an empty list, not 404.",
		},
		projectbackup.ActionRestore: {
			"volumes":  "An empty list restores only the files.",
			"backupId": "Its status must be succeeded.",
		},
		projectbackup.ActionRestoreAsNew: {
			"name":    "neither may exist yet (409)",
			"volumes": "Left out, every such volume except external ones.",
		},
		projectbackup.ActionPoliciesUpdate: {
			"policies":                   "stored policies left out are deleted (their backups stay)",
			"policies[].id":              "Leave it out to create a new policy.",
			"policies[].enabled":         "An enabled one makes the global project backup policies skip this project.",
			"policies[].schedule":        "Six-field expressions with seconds are refused.",
			"policies[].retentionCount":  "0 to 3650",
			"policies[].localEnabled":    "At least one of localEnabled and s3Enabled must be true.",
			"policies[].s3Enabled":       "At least one of localEnabled and s3Enabled must be true.",
			"policies[].s3DestinationId": "dropped when s3Enabled is false",
			"policies[].volumes":         "so volumes added later are included",
		},
	}
	for id, notes := range want {
		s := spec(t, id)
		for path, w := range notes {
			if got := s.ParamNotes[path].Description; !strings.Contains(got, w) {
				t.Errorf("%s %s note %q lacks %q", id, path, got, w)
			}
		}
	}
}
