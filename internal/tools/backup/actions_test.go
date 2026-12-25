// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package backup_test

import (
	"context"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/backup"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

func lookup(t *testing.T, id string) *toolutil.ActionSpec {
	t.Helper()
	cat, err := tools.BuildCatalog(actioncatalog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	spec, ok := cat.Lookup(id)
	if !ok {
		t.Fatalf("%s missing", id)
	}
	return spec
}

// arcaneAt serves one route and copies the JSON body it got into body.
func arcaneAt(t *testing.T, method, path, answer string, body map[string]any) *arcane.Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != method || r.URL.Path != path {
			t.Errorf("request = %s %s, want %s %s", r.Method, r.URL.Path, method, path)
		}
		raw, _ := io.ReadAll(r.Body)
		if body != nil && len(raw) > 0 {
			var got map[string]any
			if err := json.Unmarshal(raw, &got); err != nil {
				t.Errorf("body %q: %v", raw, err)
			}
			maps.Copy(body, got)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, answer)
	}))
	t.Cleanup(srv.Close)
	c, err := arcane.New(arcane.Options{BaseURL: srv.URL, APIKey: "k"})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// TestOptions_ListsTheEnvironments: backup.options (Arcane v3.2.1) is a
// global read of GET /backups/options, answered as the list of environments
// a system backup can cover.
func TestOptions_ListsTheEnvironments(t *testing.T) {
	spec := lookup(t, backup.ActionOptions)
	if spec.Mutating || spec.Destructive || !spec.Idempotent || spec.Since != "v3.2.1" {
		t.Fatalf("backup.options: mutating=%v destructive=%v idempotent=%v since=%q", spec.Mutating, spec.Destructive, spec.Idempotent, spec.Since)
	}
	if _, takes := toolutil.SchemaProperties(spec.InputSchema)["environmentId"]; takes {
		t.Fatal("backup.options takes environmentId: the route is global")
	}
	c := arcaneAt(t, http.MethodGet, "/api/backups/options",
		`{"success":true,"data":[{"id":"0","name":"Local Docker","available":false},{"id":"e1","name":"edge","available":true}]}`, nil)
	res, err := spec.Run(context.Background(), &toolutil.Deps{Client: c, EnvironmentID: "0"}, map[string]any{})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	raw, err := json.Marshal(res.Data)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"id":"0"`, `"available":false`, `"name":"edge"`} {
		if !strings.Contains(string(raw), want) {
			t.Fatalf("data = %s, want %s", raw, want)
		}
	}
}

// TestCreate_SendsTheEnvironmentSelection: backup.create passes v3.2.1's
// selectionMode and environmentIds in the body as given.
func TestCreate_SendsTheEnvironmentSelection(t *testing.T) {
	spec := lookup(t, backup.ActionCreate)
	props := toolutil.SchemaProperties(spec.InputSchema)
	for _, name := range []string{"selectionMode", "environmentIds"} {
		if _, ok := props[name]; !ok {
			t.Fatalf("backup.create lacks %s", name)
		}
	}
	body := map[string]any{}
	c := arcaneAt(t, http.MethodPost, "/api/backups", `{"success":true,"data":{"id":"system-1","status":"running","activityId":"a1"}}`, body)
	args := map[string]any{"selectionMode": "allowlist", "environmentIds": []any{"e1"}, "destination": "local"}
	if _, err := spec.Run(context.Background(), &toolutil.Deps{Client: c, EnvironmentID: "0"}, args); err != nil {
		t.Fatalf("Run: %v", err)
	}
	want := map[string]any{"selectionMode": "allowlist", "environmentIds": []any{"e1"}, "destination": "local"}
	if !reflect.DeepEqual(body, want) {
		t.Fatalf("body = %v, want %v", body, want)
	}
}

// TestProjectRun_OffersAndSendsOnlyThePolicyID: the policy snapshot only an
// agent reads is no input, the schema is closed, and the call sends policyId.
func TestProjectRun_OffersAndSendsOnlyThePolicyID(t *testing.T) {
	spec := lookup(t, backup.ActionProjectRun)
	props := toolutil.SchemaProperties(spec.InputSchema)
	if _, ok := props["policy"]; ok || len(props) != 1 {
		t.Fatalf("backup.project_run inputs = %v, want policyId only", props)
	}
	if spec.InputSchema["additionalProperties"] != false {
		t.Fatalf("backup.project_run schema is open: %v", spec.InputSchema)
	}
	if req, _ := spec.InputSchema["required"].([]any); len(req) != 1 || req[0] != "policyId" {
		t.Fatalf("required = %v, want policyId", spec.InputSchema["required"])
	}
	body := map[string]any{}
	c := arcaneAt(t, http.MethodPost, "/api/backups/projects/run", `{"success":true,"data":{"activityId":"a1","status":"running"}}`, body)
	if _, err := spec.Run(context.Background(), &toolutil.Deps{Client: c, EnvironmentID: "0"}, map[string]any{"policyId": "p1"}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !reflect.DeepEqual(body, map[string]any{"policyId": "p1"}) {
		t.Fatalf("body = %v, want policyId only", body)
	}
}

// TestDestructiveClassification: only the actions that delete or replace
// state ask for confirmation (restore, delete, recovery_key_set), and none
// of them depends on its arguments.
func TestDestructiveClassification(t *testing.T) {
	destructive := map[string]bool{backup.ActionRestore: true, backup.ActionDelete: true, backup.ActionRecoveryKeySet: true}
	for _, spec := range backup.Specs() {
		if spec.Destructive != destructive[spec.ID] {
			t.Errorf("%s destructive = %v, want %v", spec.ID, spec.Destructive, destructive[spec.ID])
		}
		if len(spec.DestructiveWhen) > 0 {
			t.Errorf("%s has DestructiveWhen %v, want none", spec.ID, spec.DestructiveWhen)
		}
		if spec.Destructive && (spec.ConfirmNote == nil || spec.ConfirmNote.Text == "") {
			t.Errorf("%s is destructive without a ConfirmNote", spec.ID)
		}
	}
}

// TestV330Actions_Classes: Arcane v3.3.0's recovery key check is a POST
// that stores nothing (VerifyRecoveryKey opens each repository read-only),
// so it is no write and a read-only server keeps it. The storage figures
// are a read, and their refresh saves new figures and deletes nothing, so
// it writes without asking.
func TestV330Actions_Classes(t *testing.T) {
	for _, c := range []struct {
		id       string
		mutating bool
		method   string
	}{
		{backup.ActionRecoveryKeyVerify, false, "POST"},
		{backup.ActionStorageStats, false, "GET"},
		{backup.ActionStorageStatsRefresh, true, "POST"},
	} {
		s := lookup(t, c.id)
		if s.Mutating != c.mutating || s.Destructive || s.Method != c.method || s.Since != "v3.3.0" {
			t.Errorf("%s mutating=%v destructive=%v method=%s since=%s, want mutating=%v, not destructive, %s, v3.3.0", c.id, s.Mutating, s.Destructive, s.Method, s.Since, c.mutating, c.method)
		}
	}
	for _, c := range []struct{ id, want string }{
		{backup.ActionRecoveryKeyVerify, "read-only and storing nothing"},
		{backup.ActionRecoveryKeyVerify, "valid, invalid for a key that does not open it, missing for one that does not exist yet, error"},
		{backup.ActionRecoveryKeyVerify, "refused with 409 while another system backup operation"},
		{backup.ActionRecoveryKeyVerify, "Global admin only."},
		{backup.ActionStorageStats, "The figures are those of the last refresh"},
		{backup.ActionStorageStats, "Repositories of a deleted S3 destination or of another Arcane instance are left out."},
		{backup.ActionStorageStatsRefresh, "Nothing is deleted."},
		{backup.ActionStorageStatsRefresh, "within 30 seconds of the last refresh"},
		{backup.ActionStorageStatsRefresh, "A repository a running backup holds is skipped"},
	} {
		if !strings.Contains(usageOf(t, c.id), c.want) {
			t.Errorf("%s usage lacks %q", c.id, c.want)
		}
	}
	if got := paramNote(t, backup.ActionRecoveryKeyVerify, "recoveryKey"); !strings.Contains(got, "8 groups of 6 characters") || !strings.Contains(got, "an empty string checks the key stored") {
		t.Errorf("recoveryKey note: %s", got)
	}
}

// TestConfirmNotes: each destructive action's refusal names what is lost.
func TestConfirmNotes(t *testing.T) {
	for _, c := range []struct {
		id   string
		args map[string]any
		want []string
	}{
		{backup.ActionRestore, map[string]any{"backupId": "system-1", "action": "restore"}, []string{"replaces its data directory with the backup's", "only for a backup taken before Arcane v3.2.0", "restorefiles overwrites", "safety backup is taken first"}},
		{backup.ActionDelete, map[string]any{"backupId": "system-1"}, []string{"local and S3 snapshots", "no longer be restored"}},
		{backup.ActionRecoveryKeySet, map[string]any{"recoveryKey": "k"}, []string{"re-keyed to this key", "open only with it"}},
	} {
		note := lookup(t, c.id).ConfirmNoteFor(c.args)
		for _, w := range c.want {
			if !strings.Contains(note, w) {
				t.Errorf("%s ConfirmNote = %q, want %q", c.id, note, w)
			}
		}
	}
}

// usageOf returns an action's usage note.
func usageOf(t *testing.T, id string) string {
	t.Helper()
	return lookup(t, id).Usage
}

// paramNote returns the description the schema gives a top-level parameter.
func paramNote(t *testing.T, id, param string) string {
	t.Helper()
	prop, _ := toolutil.SchemaProperties(lookup(t, id).InputSchema)[param].(map[string]any)
	desc, _ := prop["description"].(string)
	return desc
}

// TestUsage_V321Facts pins the sentences checked against Arcane v3.2.1's
// source, each a fact a v2 or v3.0 note got wrong.
func TestUsage_V321Facts(t *testing.T) {
	for _, c := range []struct {
		id, want string
	}{
		// create needs system-backups:create (module.go:134), not an admin.
		{backup.ActionCreate, "Needs system-backups:create."},
		{backup.ActionCreate, "only once this manager's own backup succeeded"},
		{backup.ActionCreate, "local Docker is disabled"},
		// discover scans local storage or S3 (handler.go:250).
		{backup.ActionDiscover, "destination local scans this manager's local backup storage"},
		{backup.ActionDiscover, "remote-<s3DestinationId>-<snapshot>"},
		// a backup without project files cannot be browsed (errArcaneOnlyBackup).
		{backup.ActionBrowseFiles, "covers Arcane only"},
		{backup.ActionRestore, "replaces its data directory"},
		// a v3.2.x backup's staged swap preserves the project roots
		// (stagedRestoreStages, children/snapshots/service.go:1204-1250).
		{backup.ActionRestore, "keeping the project folders inside it unless the backup was taken before Arcane v3.2.0"},
		{backup.ActionRestore, "or an earlier restorefiles' safety backup"},
		// history reads this manager's tables, a remote one is the agent's.
		{backup.ActionHistory, "every backup record this manager holds"},
		{backup.ActionHistory, "global-project:<policyId>:<projectId>"},
		{backup.ActionEnvironmentHistory, "trigger manager"},
		{backup.ActionEnvironmentHistory, "resourceType is forced to volume"},
		{backup.ActionList, "local-<snapshot>"},
		{backup.ActionPoliciesGet, "localDockerEnabled"},
		{backup.ActionRecoveryKeySet, "while a volume or project backup is running (wait for the running volume backups to finish)"},
		{backup.ActionProjectDiscover, "errors (the sources it could not read)"},
		{backup.ActionProjectConfigUpdate, "project-backup:global-project:<policyId>"},
		{backup.ActionProjectOptions, "while its local Docker is enabled"},
	} {
		if got := usageOf(t, c.id); !strings.Contains(got, c.want) {
			t.Errorf("%s usage lacks %q:\n%s", c.id, c.want, got)
		}
	}
	if got := usageOf(t, backup.ActionCreate); strings.Contains(got, "Global admin only") {
		t.Errorf("backup.create usage still says global admin only: %s", got)
	}
	if got := usageOf(t, backup.ActionHistory); strings.Contains(got, "across every environment") {
		t.Errorf("backup.history usage claims every environment: %s", got)
	}
	// The per-backup actions name the environment that holds the backup and
	// the agent's own key for a remote one.
	for _, id := range []string{backup.ActionBrowseFiles, backup.ActionRestore, backup.ActionUploadToS3, backup.ActionDelete} {
		if got := usageOf(t, id); !strings.Contains(got, "environmentId names the environment that holds the backup") {
			t.Errorf("%s usage lacks the environment note: %s", id, got)
		}
	}
	for _, id := range []string{backup.ActionBrowseFiles, backup.ActionRestore, backup.ActionUploadToS3} {
		if got := paramNote(t, id, "recoveryKey"); !strings.Contains(got, "For a backup of a remote environment send an empty string") {
			t.Errorf("%s recoveryKey note lacks the remote key: %s", id, got)
		}
	}
	if got := paramNote(t, backup.ActionDelete, "recoveryKey"); !strings.Contains(got, "whose agent keeps its own key") {
		t.Errorf("backup.delete recoveryKey note lacks the remote key: %s", got)
	}
	if got := paramNote(t, backup.ActionDiscover, "destination"); !strings.Contains(got, "s3 (the default when empty)") {
		t.Errorf("backup.discover destination note = %q", got)
	}
}

// TestV350Facts pins how the activity of a system backup ends
// (remoteBackupSummary.outcome, system/children/backup/service.go:709-734 at
// v3.5.0), that only a run of environment 0 is polled in backup.list, and
// that the retention of a global project policy leaves the S3 copies while
// s3Enabled is false.
func TestV350Facts(t *testing.T) {
	create := lookup(t, backup.ActionCreate)
	for _, want := range []string{
		"when the selection includes environment 0, poll backup.list",
		"That activity ends failed when an agent could not be asked (since Arcane v3.5.0 also when the selection includes environment 0 and this manager's own run in backup.list is succeeded)",
		"ends success (since Arcane v3.5.0 with the message No environment matched the backup selection)",
	} {
		if !strings.Contains(create.Usage, want) {
			t.Errorf("backup.create usage lacks %q:\n%s", want, create.Usage)
		}
	}
	if len(create.NextSteps) == 0 || !strings.HasPrefix(create.NextSteps[0], "When the selection includes environment 0, poll `backup.list`") {
		t.Errorf("backup.create next steps = %q", create.NextSteps)
	}
	const retention = "While s3Enabled is false, the S3 copies stay"
	if got := lookup(t, backup.ActionProjectConfigUpdate).ParamNotes["policies[].retentionCount"].Description; !strings.Contains(got, retention) {
		t.Errorf("backup.project_config_update policies[].retentionCount note lacks %q: %s", retention, got)
	}
}

// TestDiscover_SendsTheLocalDestination: a local discovery reaches Arcane
// with destination local and the required, empty s3DestinationId.
func TestDiscover_SendsTheLocalDestination(t *testing.T) {
	spec := lookup(t, backup.ActionDiscover)
	body := map[string]any{}
	c := arcaneAt(t, http.MethodPost, "/api/backups/discover", `{"success":true,"data":2}`, body)
	args := map[string]any{"destination": "local", "s3DestinationId": "", "recoveryKey": ""}
	if _, err := spec.Run(context.Background(), &toolutil.Deps{Client: c, EnvironmentID: "0"}, args); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !reflect.DeepEqual(body, args) {
		t.Fatalf("body = %v, want %v", body, args)
	}
}
