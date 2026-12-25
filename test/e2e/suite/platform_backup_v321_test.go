// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"encoding/base64"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/test/e2e/harness"
)

// TestPlatform_SystemBackupEnvironments covers what Arcane v3.2.1 added to
// system backups: backup.options lists the environments a system backup can
// cover (manager a: this manager and its four agents, manager b: only
// itself), a policy's selectionMode and environmentIds round-trip through
// backup.policies_update and backup.policies_get, an ID a policy lists that
// matches no environment shows in backup.options as unavailable, and a
// backup.create whose selection leaves out environment 0 (and selects no
// agent) is accepted, runs as an activity and is never listed in
// backup.list. Nothing here starts a backup on an agent: every Arcane process
// of the estate keeps its repositories on one shared volume (see
// TestPlatform_Backups).
func TestPlatform_SystemBackupEnvironments(t *testing.T) {
	a, err := estate.Manager(harness.ManagerA)
	if err != nil {
		t.Fatal(err)
	}
	var remotes []string
	for _, role := range []string{harness.RoleAgent, harness.RoleEdge, harness.RoleSwarm, harness.RolePodman} {
		id, idErr := a.EnvironmentID(role)
		if idErr != nil {
			t.Fatal(idErr)
		}
		remotes = append(remotes, id)
	}
	// Manager a: this manager first, then every agent, all available.
	EachSurface(t, func(t *T) { v321OptionsWithAgents(t, remotes) })
	EachSurfaceWith(t, Options{Env: BLocal}, func(t *T) {
		// Manager b has no agent: only itself.
		if opts := Items(t.Must("backup.options", nil)); len(opts) != 1 || Str(opts[0], "id") != "0" {
			t.Fatalf("backup.options on manager b = %v, want environment 0 alone", opts)
		}
		gone := t.Name("gone-env")
		v321PolicySelection(t, gone)
		v321RemoteOnlyBackup(t, gone)
	})
}

// v321OptionsWithAgents checks backup.options on manager a.
func v321OptionsWithAgents(t *T, remotes []string) {
	t.Helper()
	opts := Items(t.Must("backup.options", nil))
	if len(opts) == 0 || Str(opts[0], "id") != "0" {
		t.Fatalf("backup.options on manager a = %v, want environment 0 first", opts)
	}
	for _, id := range remotes {
		row := FindItem(opts, "id", id)
		if row == nil || row["available"] != true || Str(row, "name") == "" {
			t.Fatalf("backup.options on manager a: environment %s = %v (all: %v)", id, row, opts)
		}
	}
}

// v321PolicySelection sets a disabled policy (no recovery key needed, no
// job scheduled) with an environment selection and reads it back: an ID it
// lists that names no environment shows in backup.options as unavailable.
// It also checks the schedule and selectionMode refusals.
func v321PolicySelection(t *T, gone string) {
	t.Helper()
	if orig := platformList(t.Must("backup.policies_get", nil), "policies"); len(orig) != 0 {
		t.Fatalf("manager b already has system backup policies (%v); refusing to replace them", orig)
	}
	platformCleanup(t, "backup.policies_update", map[string]any{"policies": []any{}})
	set := t.Must("backup.policies_update", map[string]any{"policies": []any{map[string]any{
		"enabled": false, "schedule": "0 3 1 1 *", "retentionCount": 1, "localEnabled": true, "s3Enabled": false,
		"selectionMode": "allowlist", "environmentIds": []any{gone, "0", gone},
	}}})
	pols := platformList(set, "policies")
	if len(pols) != 1 || Str(pols[0], "selectionMode") != "allowlist" || Str(pols[0], "schedule") != "0 3 1 1 *" {
		t.Fatalf("backup.policies_update = %v", set)
	}
	if ids, _ := pols[0]["environmentIds"].([]any); !slices.Equal(ids, []any{"0", gone}) {
		t.Fatalf("policy environmentIds = %v, want 0 and %s, sorted and without the repeat", ids, gone)
	}
	if got := platformList(t.Must("backup.policies_get", nil), "policies"); len(got) != 1 || Str(got[0], "selectionMode") != "allowlist" {
		t.Fatalf("backup.policies_get = %v", got)
	}
	if row := FindItem(Items(t.Must("backup.options", nil)), "id", gone); row == nil || row["available"] != false {
		t.Fatalf("backup.options: the policy's unknown environment = %v, want available false", row)
	}
	// A six-field schedule (seconds first) is refused since Arcane v3.
	if msg := t.MustFail("backup.policies_update", map[string]any{"policies": []any{map[string]any{
		"enabled": false, "schedule": "0 0 3 * * *", "retentionCount": 1, "localEnabled": true, "s3Enabled": false,
	}}}, false); !strings.Contains(msg, "five fields") {
		t.Fatalf("six-field schedule: %q, want a five-field refusal", msg)
	}
	// An unknown selectionMode is refused.
	if msg := t.MustFail("backup.policies_update", map[string]any{"policies": []any{map[string]any{
		"enabled": false, "schedule": "0 3 * * *", "retentionCount": 1, "localEnabled": true, "s3Enabled": false,
		"selectionMode": "some",
	}}}, false); !strings.Contains(msg, "selectionMode") {
		t.Fatalf("unknown selectionMode: %q", msg)
	}
	t.Must("backup.policies_update", map[string]any{"policies": []any{}})
}

// v321RemoteOnlyBackup starts a backup that leaves out environment 0 and
// selects no agent: it runs only as an activity, which ends with success and
// says that nothing matched (Arcane v3.5.0, remoteBackupSummary.outcome in
// backend/internal/system/children/backup/service.go), and no run is stored
// on the manager.
func v321RemoteOnlyBackup(t *T, gone string) {
	t.Helper()
	started := t.Must("backup.create", map[string]any{
		"destination": "local", "recoveryKey": platformRecoveryKey,
		"selectionMode": "allowlist", "environmentIds": []any{gone},
	})
	backupID, actID := Str(started, "id"), Str(started, "activityId")
	if !strings.HasPrefix(backupID, "system-") || actID == "" || Str(started, "status") != "running" {
		t.Fatalf("backup.create (remote only) = %v", started)
	}
	var ended map[string]any
	t.Eventually(60*time.Second, "the remote-only backup activity to finish", func() bool {
		ended = t.Must("activity.get", map[string]any{"activityId": actID})
		st := Str(ended, "activity.status")
		return st != "running" && st != "queued" && st != ""
	})
	if Str(ended, "activity.status") != "success" || Str(ended, "activity.latestMessage") != "No environment matched the backup selection" {
		t.Fatalf("the activity of a backup that selects no environment = %v, want success saying that none matched", ended["activity"])
	}
	if FindItem(Items(t.Must("backup.list", map[string]any{"limit": 100})), "id", backupID) != nil {
		t.Fatalf("remote-only system backup %s is listed in backup.list", backupID)
	}
}

// TestPlatform_V321Refusals covers what Arcane v3.2.1 changed in actions
// outside the backup domain whose usage notes say so: an enrollment token
// carries the manager's ARCANE_APP_URL (#5131), a git repository URL with a
// password in it is refused (#5090), and user.update refuses a password for
// the caller's own user (#5083; the password sent is the estate's current
// one, so nothing would change were it accepted).
func TestPlatform_V321Refusals(t *testing.T) {
	a, err := estate.Manager(harness.ManagerA)
	if err != nil {
		t.Fatal(err)
	}
	base, err := url.Parse(a.BaseURL)
	if err != nil {
		t.Fatal(err)
	}
	// compose sets ARCANE_APP_URL to http://localhost:<published port>.
	appURL := "http://localhost:" + base.Port()
	EachSurface(t, func(t *T) {
		created := t.Must("environment.enrollment_token_create", map[string]any{"name": t.Name("etkn"), "maxUses": 1})
		platformCleanup(t, "environment.enrollment_token_delete", map[string]any{"id": Str(created, "id")})
		token := Str(created, "token")
		// arc_etkn_ + base64url(ARCANE_APP_URL) + "." + secret.
		encoded, _, carries := strings.Cut(strings.TrimPrefix(token, "arc_etkn_"), ".")
		got, decodeErr := base64.RawURLEncoding.DecodeString(encoded)
		if !strings.HasPrefix(token, "arc_etkn_") || !carries || decodeErr != nil || string(got) != appURL {
			t.Fatalf("enrollment token %q does not carry the manager URL %s", token, appURL)
		}

		msg := t.MustFail("git_repository.create", map[string]any{
			"name": t.Name("pwrepo"), "url": "https://mcpe2e:not-a-secret@git.example.invalid/acme/stacks.git", "authType": "none",
		}, false)
		if !strings.Contains(msg, "must not contain a password") {
			t.Fatalf("git_repository.create with a password in the URL: %q", msg)
		}

		me := t.Must("auth.me", nil)
		// confirm=true: a password makes user.update destructive, and Arcane
		// refuses it for your own user before changing anything.
		msg = t.MustFail("user.update", map[string]any{"userId": Str(me, "id"), "password": "Arcane-e2e-admin1"}, true)
		if !strings.Contains(msg, "auth/password") {
			t.Fatalf("user.update of your own password: %q", msg)
		}
	})
}
