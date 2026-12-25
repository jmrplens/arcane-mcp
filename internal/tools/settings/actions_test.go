// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package settings_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/settings"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// snapshot is a settings answer of Arcane v3.2.1 (types.SettingsSnapshot).
const snapshot = `{"settings":[{"key":"avatarMaxUploadSizeMb","value":"5","type":"integer","default":"2","source":"db","scope":"manager","envName":"ARCANE_AVATAR_MAX_UPLOAD_SIZE_MB","locked":false,"sensitive":false}],"runtime":{"frontendTracingEnabled":false,"frontendMetricsEnabled":false,"frontendLogsEnabled":false},"readOnly":false}`

// buildCatalog builds the catalog once for every test of the package.
var buildCatalog = sync.OnceValues(func() (*actioncatalog.Catalog, error) {
	return tools.BuildCatalog(actioncatalog.Options{})
})

func lookup(t *testing.T, id string) *toolutil.ActionSpec {
	t.Helper()
	cat, err := buildCatalog()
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
func arcaneAt(t *testing.T, method, path string, body map[string]any) *arcane.Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != method || r.URL.Path != path {
			t.Errorf("request = %s %s, want %s %s", r.Method, r.URL.Path, method, path)
		}
		raw, _ := io.ReadAll(r.Body)
		if body != nil {
			if err := json.Unmarshal(raw, &body); err != nil {
				t.Errorf("body %q: %v", raw, err)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, snapshot)
	}))
	t.Cleanup(srv.Close)
	c, err := arcane.New(arcane.Options{BaseURL: srv.URL, APIKey: "k"})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// TestDestructiveClassification: an update changes only the keys it sends,
// as a PATCH, and Arcane refuses the one change that would leave no way to
// sign in (local login, OIDC and LDAP all off, settings/service.go:525-530),
// so a settings update asks for confirmation only when its body carries a
// secret of its scope, which it replaces or clears (D10, as registry.update
// asks for its token), or, for settings.update, turns mobile push off. The
// three updates write, the rest only read (search included, a POST that
// changes nothing).
func TestDestructiveClassification(t *testing.T) {
	body := map[string]any{"body": map[string]any{"authLocalEnabled": "false"}}
	for _, c := range []struct {
		id          string
		mutating    bool
		destructive bool
	}{
		{settings.ActionGet, false, false},
		{settings.ActionUpdate, true, true},
		{settings.ActionEnvironmentGet, false, false},
		{settings.ActionEnvironmentUpdate, true, true},
		{settings.ActionAuthenticationGet, false, false},
		{settings.ActionAuthenticationUpdate, true, true},
		{settings.ActionPublic, false, false},
		{settings.ActionSearch, false, false},
		{settings.ActionCategories, false, false},
	} {
		spec := lookup(t, c.id)
		if spec.Destructive != c.destructive || spec.DestructiveFor(body) || spec.ConfirmNoteFor(body) != "" {
			t.Errorf("%s Destructive=%v, want %v, and no confirmation for a body without a secret", c.id, spec.Destructive, c.destructive)
		}
		if spec.Mutating != c.mutating {
			t.Errorf("%s mutating = %v, want %v", c.id, spec.Mutating, c.mutating)
		}
	}
}

// Each update that takes a secret asks for confirmation when its body
// carries one of its scope, with a value, empty (which clears or is
// skipped) or the mask, and its note says what happens. A secret of
// another scope does not ask: Arcane refuses it with 400 before anything
// changes (ValidateScope, service.go:376-387), and settings.update, whose
// manager scope holds no secret, never asks for one.
func TestDestructiveClassification_Secrets(t *testing.T) {
	const (
		envNote  = "A value for githubToken, depotToken or trivyServerToken replaces the stored secret, which no action can read back, and an empty githubToken or trivyServerToken clears it (an empty depotToken keeps the stored one). The masked value of ten X a read answers is ignored, so sending it back keeps the stored secret."
		authNote = "A value for oidcClientSecret or ldapBindPassword replaces the stored secret, which no action can read back, and an empty one clears it (Arcane refuses that while the secret's provider, oidcEnabled or ldapEnabled, stays on). The masked value of ten X a read answers is ignored, so sending it back keeps the stored secret."
	)
	scopes := map[string][]string{
		settings.ActionEnvironmentUpdate:    {"githubToken", "depotToken", "trivyServerToken"},
		settings.ActionAuthenticationUpdate: {"oidcClientSecret", "ldapBindPassword"},
		settings.ActionUpdate:               nil,
	}
	notes := map[string]string{settings.ActionEnvironmentUpdate: envNote, settings.ActionAuthenticationUpdate: authNote}
	all := []string{"githubToken", "depotToken", "trivyServerToken", "oidcClientSecret", "ldapBindPassword"}
	for id, own := range scopes {
		spec := lookup(t, id)
		for _, key := range all {
			for _, value := range []string{"new-secret", "", "XXXXXXXXXX"} {
				args := map[string]any{"environmentId": "0", "body": map[string]any{"autoUpdate": "true", key: value}}
				want := slices.Contains(own, key)
				if got := spec.DestructiveFor(args); got != want {
					t.Errorf("%s DestructiveFor(%s=%q) = %v, want %v", id, key, value, got, want)
				}
				wantNote := ""
				if want {
					wantNote = notes[id]
				}
				if got := spec.ConfirmNoteFor(args); got != wantNote {
					t.Errorf("%s ConfirmNoteFor(%s=%q) = %q, want %q", id, key, value, got, wantNote)
				}
			}
		}
	}
	for id, want := range map[string]string{
		settings.ActionEnvironmentUpdate:    "body.githubToken is passed or body.depotToken is passed or body.trivyServerToken is passed",
		settings.ActionAuthenticationUpdate: "body.oidcClientSecret is passed or body.ldapBindPassword is passed",
		settings.ActionUpdate:               "body.apnsEnabled is false",
	} {
		if got := lookup(t, id).DestructiveWhenText(); got != want {
			t.Errorf("%s DestructiveWhenText = %q, want %q", id, got, want)
		}
	}
}

// TestDestructiveClassification_PushOff: settings.update asks for
// confirmation when its body sets apnsEnabled to "false", which turns mobile
// push off, and Arcane v3.4.1 then revokes the relay channel and deletes
// every user's devices and the push outbox (ApnsService.ApplyEnabledUpdates
// and RevokeChannel, apns/service.go:238-290). Turning it on, leaving it out
// and every other manager key run without confirmation. The other scopes
// refuse the key with 400 before anything changes, so they do not ask.
func TestDestructiveClassification_PushOff(t *testing.T) {
	const note = "apnsEnabled set to false turns mobile push off. When push was on, Arcane then revokes its channel at the push relay in the background and deletes every registered device of every user, the push signing key and the queued pushes (the outbox), so each phone must be paired and registered again once push is back on. If the relay refuses the revocation nothing is deleted, and false sent while push is already off changes nothing."
	spec := lookup(t, settings.ActionUpdate)
	for _, c := range []struct {
		body map[string]any
		want bool
	}{
		{map[string]any{"apnsEnabled": "false"}, true},
		// Values compare folded: Arcane refuses these with 400, so asking
		// costs a refusal, never a deletion without a question.
		{map[string]any{"apnsEnabled": "FALSE"}, true},
		{map[string]any{"apnsEnabled": " false "}, true},
		{map[string]any{"avatarMaxUploadSizeMb": "5", "apnsEnabled": "false"}, true},
		{map[string]any{"apnsEnabled": "true"}, false},
		{map[string]any{"avatarMaxUploadSizeMb": "5"}, false},
		{map[string]any{"analyticsEnabled": "false"}, false},
		{map[string]any{}, false},
	} {
		args := map[string]any{"body": c.body}
		if got := spec.DestructiveFor(args); got != c.want {
			t.Errorf("DestructiveFor(%v) = %v, want %v", c.body, got, c.want)
		}
		wantNote := ""
		if c.want {
			wantNote = note
		}
		if got := spec.ConfirmNoteFor(args); got != wantNote {
			t.Errorf("ConfirmNoteFor(%v) = %q, want %q", c.body, got, wantNote)
		}
	}
	// A body left out cannot turn push off.
	if spec.DestructiveFor(map[string]any{}) {
		t.Error("DestructiveFor without a body = true")
	}
	off := map[string]any{"environmentId": "0", "body": map[string]any{"apnsEnabled": "false"}}
	for _, id := range []string{settings.ActionEnvironmentUpdate, settings.ActionAuthenticationUpdate} {
		if s := lookup(t, id); s.DestructiveFor(off) {
			t.Errorf("%s asks for apnsEnabled, a manager key it refuses", id)
		}
	}
	if !strings.Contains(spec.Usage, "A body that sets apnsEnabled to \"false\" needs confirm=true: turning mobile push off deletes every user's registered devices and the queued pushes") {
		t.Errorf("settings.update usage does not say what turning push off does:\n%s", spec.Usage)
	}
	if !slices.Contains(spec.RelatedActions, "mobile_push.status") {
		t.Errorf("settings.update related actions = %v, want mobile_push.status", spec.RelatedActions)
	}
}

// TestUsage_V321Facts pins the sentences the v3.2.1 code supports
// (settings/service.go, settings/handler.go, search/service.go,
// auth/handler.go, pkg/authz/access_policy.go).
func TestUsage_V321Facts(t *testing.T) {
	updates := []string{settings.ActionUpdate, settings.ActionEnvironmentUpdate, settings.ActionAuthenticationUpdate}
	gets := []string{settings.ActionGet, settings.ActionEnvironmentGet, settings.ActionAuthenticationGet}
	cases := []struct {
		ids  []string
		want string
	}{
		// UpdateSettings drops the mask of a sensitive key (service.go:406).
		{updates, "The masked value a sensitive key reads back as is ignored, so sending it back keeps the stored secret."},
		// Unknown and internal keys (:404-405), other scope (:376-387).
		{updates, "A key of another scope, an unknown key and an internal one are refused with 400"},
		// Validation before one transaction (:562-572, :645-672).
		{updates, "all or nothing: one refused key changes none"},
		// Unchanged values skipped before the lock check (:617-633).
		{updates, "a locked key sent with its current value passes"},
		{updates, "a new value for a locked key is refused with 400 naming the environment variable that sets it"},
		// cmp.Or(value, default) (:616), validateValue refuses "" for the rest
		// (model.go:377-416), projectsDirectories needs a JSON array
		// (helpers.go:135-138), number keys parse as floats.
		{updates, "An empty value resets a text or textarea key to its default"},
		// The one cron key of each other scope (model.go:235-236), which
		// validateValue takes empty.
		{[]string{settings.ActionUpdate}, "providerRefreshInterval takes a cron expression, or an empty value for its default."},
		{[]string{settings.ActionAuthenticationUpdate}, "ldapSyncInterval takes a cron expression, or an empty value for its default."},
		{updates, "booleans, numbers, selects and the JSON key projectsDirectories refuse it"},
		{updates, "numbers as decimal strings such as \"2\" or \"1.5\""},
		// Every update answers with its scope read back (handler.go:159-167).
		{updates, "The answer is the scope's settings read back after the change."},
		{gets, "read back as a fixed mask of ten X when set and empty when not"},
		{gets, "readOnly when the instance runs with ARCANE_UI_CONFIGURATION_DISABLED"},
		// The branding hashes: internal, public, manager (model.go).
		{[]string{settings.ActionGet}, "plus the read-only hashes of the custom logo"},
		{[]string{settings.ActionUpdate}, "The branding hashes are refused here: app_image sets them."},
		{[]string{settings.ActionUpdate}, "Environment keys (enableGravatar, projectsDirectory"},
		{[]string{settings.ActionEnvironmentGet}, "a remote environment answers with its agent's"},
		{[]string{settings.ActionEnvironmentUpdate}, "answered with the agent's status and reason"},
		{[]string{settings.ActionAuthenticationGet, settings.ActionAuthenticationUpdate}, "scimEnabled"},
		// Keys v3.4.0 does not have (model.go of both tags).
		{[]string{settings.ActionGet}, "since Arcane v3.4.1, providerRefreshEnabled"},
		{[]string{settings.ActionEnvironmentGet}, "and v3.4.1 toolsImageVersion and toolsImageAlwaysPull"},
		{[]string{settings.ActionEnvironmentUpdate}, "An empty depotToken keeps the stored one, while since Arcane v3.4.0 an empty trivyServerToken clears it."},
		// model.go:424 (volumes.IsToolsVersion), service.go:628-632.
		{[]string{settings.ActionEnvironmentUpdate}, "toolsImageVersion takes latest or a release version that registry.tools_versions lists"},
		// getEffectiveSyncLimits, gitops/service.go:418-423.
		{[]string{settings.ActionEnvironmentUpdate}, "Once saved, even at their default value, the Git sync limits"},
		{[]string{settings.ActionEnvironmentUpdate}, "instead of its own limits (since Arcane v3.4.0), except that gitSyncMaxBinarySizeMb never applies to a bidirectional sync"},
		{[]string{settings.ActionEnvironmentUpdate}, "buildsDirectory absolute and outside Arcane's data directory"},
		{[]string{settings.ActionEnvironmentUpdate}, "changing trivyServerUrl while a token is stored needs trivyServerToken in the same call"},
		{[]string{settings.ActionEnvironmentUpdate}, "dockerApiTimeout bounds only shared list and system calls"},
		{[]string{settings.ActionEnvironmentUpdate}, "the agent applies the change to its own settings and refuses what it locks"},
		{[]string{settings.ActionAuthenticationUpdate}, "a change that leaves local login, OIDC and LDAP all off"},
		{[]string{settings.ActionAuthenticationUpdate}, "while a secret is stored unless the call sends that secret again"},
		{[]string{settings.ActionAuthenticationUpdate}, "turning local login off with a broken OIDC or LDAP setup locks every user out"},
		// Public routes read only a bearer token (auth/handler.go:740-750).
		{[]string{settings.ActionPublic}, "signed with an API key, which Arcane does not read on this route"},
		{[]string{settings.ActionPublic}, "A remote environmentId needs a credential (401 without one)"},
		{[]string{settings.ActionSearch}, "query (trimmed and lower-cased)"},
		{[]string{settings.ActionSearch}, "by relevanceScore, highest first"},
		{[]string{settings.ActionCategories}, "every permission for authentication"},
		{[]string{settings.ActionCategories}, "A caller without any of them gets an empty list."},
	}
	for _, c := range cases {
		for _, id := range c.ids {
			if got := lookup(t, id).Usage; !strings.Contains(got, c.want) {
				t.Errorf("%s usage lacks %q:\n%s", id, c.want, got)
			}
		}
	}
	// The v3.0 note said the mask would be stored.
	for _, id := range updates {
		if got := lookup(t, id).Usage; strings.Contains(got, "it would be stored") {
			t.Errorf("%s usage still says the mask would be stored", id)
		}
	}
	if got := paramNote(t, settings.ActionSearch, "query"); !strings.Contains(got, "A blank query is refused with 400.") {
		t.Errorf("settings.search query note = %q", got)
	}
}

// TestExamples_UseKeysOfTheirScope: enableGravatar is an environment key,
// which settings.update refuses, so its example uses a manager key.
func TestExamples_UseKeysOfTheirScope(t *testing.T) {
	for id, key := range map[string]string{
		settings.ActionUpdate:               "avatarMaxUploadSizeMb",
		settings.ActionEnvironmentUpdate:    "containerOperationTimeout",
		settings.ActionAuthenticationUpdate: "oidcScopes",
	} {
		body, _ := lookup(t, id).Example["body"].(map[string]any)
		if _, ok := body[key]; !ok {
			t.Errorf("%s example body = %v, want key %s", id, body, key)
		}
	}
}

// jobSchedules are the environment keys no settings update takes
// (settings/service.go jobScheduleKeys at Arcane v3.5.0).
var jobSchedules = []string{
	"environmentHealthInterval", "eventCleanupInterval", "expiredSessionsCleanupInterval", "autoUpdateInterval",
	"dockerClientRefreshInterval", "pollingInterval", "scheduledPruneInterval", "vulnerabilityScanInterval",
	"imageAutoPatchInterval", "autoHealInterval",
}

// TestJobSchedules_SentToTheirAction: settings.environment_update names
// every job interval as refused and the action that changes them, that
// action takes each as a parameter, and no example of the domain sends one.
func TestJobSchedules_SentToTheirAction(t *testing.T) {
	spec := lookup(t, settings.ActionEnvironmentUpdate)
	schedules := lookup(t, "job.schedules_update")
	params, _ := schedules.InputSchema["properties"].(map[string]any)
	_, refused, ok := strings.Cut(spec.Usage, "The job intervals ")
	if !ok || !strings.Contains(refused, "are refused with 400 even with their current value or an empty one: job.schedules_update changes them") {
		t.Fatalf("usage does not send the job intervals to job.schedules_update: %s", spec.Usage)
	}
	for _, key := range jobSchedules {
		if !strings.Contains(refused, key) {
			t.Errorf("usage does not name %s as refused", key)
		}
		if _, taken := params[key]; !taken {
			t.Errorf("job.schedules_update takes no %s", key)
		}
	}
	for _, s := range settings.Specs() {
		examples := []any{s.Example["body"], s.ParamNotes["body"].Example}
		for _, e := range examples {
			body, _ := e.(map[string]any)
			for _, key := range jobSchedules {
				if _, sent := body[key]; sent {
					t.Errorf("%s has an example that sends %s, which Arcane refuses", s.ID, key)
				}
			}
		}
	}
	for _, id := range []string{settings.ActionEnvironmentGet, settings.ActionEnvironmentUpdate} {
		if steps := strings.Join(lookup(t, id).NextSteps, " "); !strings.Contains(steps, "`job.schedules_update`") {
			t.Errorf("%s next steps = %q, want job.schedules_update", id, steps)
		}
	}
}

// TestUpdates_AnswerWithTheScope: the updates answer with their scope read
// back, and the manager's leaves nothing to do next.
func TestUpdates_AnswerWithTheScope(t *testing.T) {
	if spec := lookup(t, settings.ActionUpdate); len(spec.NextSteps) != 0 || !strings.Contains(spec.NoNextSteps, "read back after the change") {
		t.Errorf("settings.update next steps = %v, reason %q", spec.NextSteps, spec.NoNextSteps)
	}
	if steps := strings.Join(lookup(t, settings.ActionEnvironmentUpdate).NextSteps, " "); !strings.Contains(steps, "read back after the change") {
		t.Errorf("settings.environment_update next steps = %q", steps)
	}
	if steps := strings.Join(lookup(t, settings.ActionAuthenticationUpdate).NextSteps, " "); !strings.Contains(steps, "`user.ldap_sync`") {
		t.Errorf("settings.authentication_update next steps = %q", steps)
	}
}

// TestRun_SendsTheBodyAsGiven: the three updates PATCH their scope's route
// with the body as the caller wrote it, environment_update on the given
// environment, and public reads the environment's public route.
func TestRun_SendsTheBodyAsGiven(t *testing.T) {
	want := map[string]any{"autoUpdate": "true", "imagePatchSuffix": ""}
	for _, c := range []struct {
		id, path string
		args     map[string]any
	}{
		{settings.ActionUpdate, "/api/settings", map[string]any{}},
		{settings.ActionAuthenticationUpdate, "/api/settings/authentication", map[string]any{}},
		{settings.ActionEnvironmentUpdate, "/api/agents/e1/settings", map[string]any{"environmentId": "e1"}},
	} {
		got := map[string]any{}
		client := arcaneAt(t, http.MethodPatch, c.path, got)
		c.args["body"] = want
		if _, err := lookup(t, c.id).Run(context.Background(), &toolutil.Deps{Client: client, EnvironmentID: "0"}, c.args); err != nil {
			t.Fatalf("%s: %v", c.id, err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s body = %v, want %v", c.id, got, want)
		}
	}
	client := arcaneAt(t, http.MethodGet, "/api/agents/0/settings/public", nil)
	if _, err := lookup(t, settings.ActionPublic).Run(context.Background(), &toolutil.Deps{Client: client, EnvironmentID: "0"}, map[string]any{}); err != nil {
		t.Fatalf("public: %v", err)
	}
}

// paramNote returns the description the schema gives a top-level parameter.
func paramNote(t *testing.T, id, name string) string {
	t.Helper()
	prop, _ := toolutil.SchemaProperties(lookup(t, id).InputSchema)[name].(map[string]any)
	desc, _ := prop["description"].(string)
	return desc
}
