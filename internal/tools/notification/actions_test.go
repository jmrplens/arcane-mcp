// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package notification_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/notification"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// catalog builds the catalog once for every test of the package.
var catalog = sync.OnceValues(func() (*actioncatalog.Catalog, error) {
	return tools.BuildCatalog(actioncatalog.Options{})
})

func lookup(t *testing.T, id string) *toolutil.ActionSpec {
	t.Helper()
	cat, err := catalog()
	if err != nil {
		t.Fatal(err)
	}
	spec, ok := cat.Lookup(id)
	if !ok {
		t.Fatalf("%s missing", id)
	}
	return spec
}

// request is what the fake Arcane saw of one call.
type request struct {
	method, path string
	query        url.Values
	header       http.Header
	body         map[string]any
}

// arcaneAt answers every request with answer and records it in got.
func arcaneAt(t *testing.T, answer string, got *request) *arcane.Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got.method, got.path, got.query, got.header = r.Method, r.URL.Path, r.URL.Query(), r.Header.Clone()
		raw, _ := io.ReadAll(r.Body)
		if len(raw) > 0 {
			if err := json.Unmarshal(raw, &got.body); err != nil {
				t.Errorf("body %q: %v", raw, err)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, answer)
	}))
	t.Cleanup(srv.Close)
	c, err := arcane.New(arcane.Options{BaseURL: srv.URL, APIKey: "user-key"})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func run(t *testing.T, id, answer string, args map[string]any) request {
	t.Helper()
	var got request
	c := arcaneAt(t, answer, &got)
	if _, err := lookup(t, id).Run(context.Background(), &toolutil.Deps{Client: c, EnvironmentID: "0"}, args); err != nil {
		t.Fatalf("%s Run: %v", id, err)
	}
	return got
}

func d47(s string) rune {
	for _, r := range s {
		if r < 0x20 || r > 0x7e || r == ';' {
			return r
		}
	}
	return -1
}

// servedTexts returns every text the server writes for an action.
func servedTexts(s *toolutil.ActionSpec) []string {
	texts := append([]string{s.Title, s.Description, s.Usage, s.NoNextSteps, s.Rendering.Empty}, s.Aliases...)
	texts = append(texts, s.NextSteps...)
	if s.ConfirmNote != nil {
		texts = append(texts, s.ConfirmNote.Text)
	}
	for _, n := range s.ParamNotes {
		texts = append(texts, n.Description, n.ExternalID)
	}
	return texts
}

// TestDestructiveClassification: settings_delete removes a provider and its
// credentials, and settings_upsert replaces a saved provider's config and
// credentials (Arcane v3.2.1 service.go:335-391 and :410-483), with
// nothing in the arguments telling a first save from a replacement, so
// both ask on every call. dispatch and test only send.
func TestDestructiveClassification(t *testing.T) {
	specs := notification.Specs()
	if len(specs) != 8 {
		t.Fatalf("notification has %d actions, want 8", len(specs))
	}
	// The email template reads of Arcane v3.4.0, a render included.
	reads := []string{
		notification.ActionSettingsList, notification.ActionSettingsGet,
		notification.ActionEmailTemplateDefault, notification.ActionEmailTemplatePreview,
	}
	destructive := []string{notification.ActionSettingsDelete, notification.ActionSettingsUpsert}
	for _, s := range specs {
		want := slices.Contains(destructive, s.ID)
		if s.Destructive != want {
			t.Errorf("%s destructive = %v, want %v", s.ID, s.Destructive, want)
		}
		if len(s.DestructiveWhen) > 0 {
			t.Errorf("%s has DestructiveWhen %v, want none", s.ID, s.DestructiveWhen)
		}
		if want != (s.ConfirmNote != nil && s.ConfirmNote.Text != "") {
			t.Errorf("%s destructive = %v with ConfirmNote %v", s.ID, want, s.ConfirmNote)
		}
		mutating := !slices.Contains(reads, s.ID)
		if s.Mutating != mutating {
			t.Errorf("%s mutating = %v, want %v", s.ID, s.Mutating, mutating)
		}
	}
	first := map[string]any{"provider": "generic", "enabled": true, "config": map[string]any{"webhookUrl": "https://hooks.example.com/a"}}
	for _, c := range []struct {
		id   string
		args map[string]any
		want []string
	}{
		{notification.ActionSettingsUpsert, first, []string{"config keys left out are dropped", "a non-empty credential replaces the stored one, which no action can read back", "A provider never saved is created."}},
		{notification.ActionSettingsDelete, map[string]any{"provider": "generic"}, []string{"stored credentials are deleted", "Saving it with enabled false pauses it instead."}},
	} {
		s := lookup(t, c.id)
		if !s.DestructiveFor(c.args) {
			t.Errorf("%s is not destructive for %v", c.id, c.args)
		}
		note := s.ConfirmNoteFor(c.args)
		for _, w := range c.want {
			if !strings.Contains(note, w) {
				t.Errorf("%s ConfirmNote = %q, want %q", c.id, note, w)
			}
		}
	}
	for _, id := range []string{notification.ActionDispatch, notification.ActionTest} {
		if lookup(t, id).DestructiveFor(map[string]any{"provider": "generic", "kind": "auto_heal"}) {
			t.Errorf("%s asks for confirmation", id)
		}
	}
}

// TestUsage_V321Facts pins sentences checked against Arcane v3.2.1's
// internal/notification, each a fact the v2 notes got wrong or left out.
func TestUsage_V321Facts(t *testing.T) {
	for _, c := range []struct {
		id, want string
	}{
		// Access tokens come from enrollment (environment/service.go
		// EnrollAgentEnvironment), environment.create takes no useApiKey.
		{notification.ActionDispatch, "the token field of the answer of environment.enroll"},
		{notification.ActionDispatch, "a missing or unknown one fails with 401"},
		// notifyEnabledProviders logs one event per attempt (service.go:586-619).
		{notification.ActionDispatch, "records each attempt in the event log (an event titled Notification sent via or Notification failed via the provider"},
		{notification.ActionDispatch, "queues a mobile push when push is on and a device is subscribed"},
		{notification.ActionDispatch, "fails with 500 dispatch failed"},
		{notification.ActionDispatch, "reports delivered 0"},
		// The settings routes take no environment (module.go:46-73).
		{notification.ActionSettingsList, "Settings are manager-wide, not per environment"},
		{notification.ActionSettingsList, "the whole webhookUrl of googlechat"},
		{notification.ActionSettingsList, "a credential stored empty is left out"},
		{notification.ActionSettingsGet, "or a name that is no provider, fails with 404"},
		// CreateOrUpdateSettings checks (service.go:336-361, :432-461).
		{notification.ActionSettingsUpsert, "a credential field and the host (smtpHost for email), blank or left out, and a left-out events map keep the stored values"},
		{notification.ActionSettingsUpsert, "To clear another stored credential, delete the provider and save it again"},
		{notification.ActionSettingsUpsert, "and each toAddresses entry must be a valid address"},
		{notification.ActionSettingsUpsert, "an enabled telegram chat ID written chat:topic needs a positive topic number"},
		{notification.ActionSettingsUpsert, "a field of the wrong type is refused for generic"},
		{notification.ActionSettingsUpsert, "so every call asks for confirmation"},
		{notification.ActionSettingsDelete, "Reports success even when the provider was never saved"},
		// TestNotification uses environment "0" and send, not notifyEnabledProviders.
		{notification.ActionTest, "each for the local environment \"0\""},
		{notification.ActionTest, "it writes nothing to the event log and sends no mobile push"},
		{notification.ActionTest, "fails with 500 Failed to send test notification"},
	} {
		if got := lookup(t, c.id).Usage; !strings.Contains(got, c.want) {
			t.Errorf("%s usage lacks %q:\n%s", c.id, c.want, got)
		}
	}
}

// TestParamNotes_V321Facts pins parameter notes, nested ones included.
func TestParamNotes_V321Facts(t *testing.T) {
	for _, c := range []struct {
		id, path, want string
	}{
		{notification.ActionDispatch, "apiKey", "the token field of the answer of `environment.enroll`"},
		// UpdateVersions (pkg/notifications/messages.go:398-407) serves every format.
		{notification.ActionDispatch, "batchImageUpdate.updates{}.currentVersion", "in place of the digests when updateType is tag"},
		{notification.ActionDispatch, "batchImageUpdate.updates{}.currentDigest", "shortened to its first 6 hex digits"},
		{notification.ActionDispatch, "batchImageUpdate.updates{}.releaseUrl", "notificationsIncludeReleaseLinks"},
		{notification.ActionDispatch, "batchImageUpdate.updates{}.blocked", "Not used in the notification."},
		{notification.ActionDispatch, "batchImageUpdate.updates{}.currentCreated", "Not used in the notification."},
		{notification.ActionDispatch, "vulnerabilityFound.cveId", "as the email's intro and subject"},
		{notification.ActionDispatch, "autoHeal.containerId", "a mobile push opens that container"},
		{notification.ActionSettingsUpsert, "config", "authMode none drops a stored smtpPassword"},
		{notification.ActionSettingsUpsert, "config", "sending a token drops a stored password"},
		{notification.ActionSettingsUpsert, "config", "successBodyContains (a response whose first 64 KiB lack it counts as a failure)"},
		{notification.ActionSettingsUpsert, "enabled", "skips the email address and telegram checks on save (the email templates are checked either way)"},
		{notification.ActionTest, "type", "batch-image-update (three images)"},
	} {
		got := lookup(t, c.id).ParamNotes[c.path].Description
		if !strings.Contains(got, c.want) {
			t.Errorf("%s %s note = %q, want %q", c.id, c.path, got, c.want)
		}
	}
}

// TestV341Facts pins what Arcane v3.4.0 and v3.4.1 changed: the eleven
// events and their defaults (pkg/notifications/config.go EnabledByDefault),
// the new test samples (service.go notificationTestEventTypes) and the
// email templates (children/templates/helpers.go).
func TestV341Facts(t *testing.T) {
	events := []string{
		"image_update", "container_update", "vulnerability_found", "prune_report", "auto_heal", "metrics_alert",
		"container_oom", "container_died", "container_unhealthy", "deployment_successful", "deployment_failed",
	}
	const (
		defaults = "an event left out counts as subscribed, except deployment_successful and deployment_failed, which are off until set to true"
		dated    = "auto_heal and, since Arcane v3.4.0, metrics_alert"
	)
	for _, c := range []struct {
		name, text string
		want       []string
	}{
		// Deployments.Publish has two callers: RedeployProject and a GitOps
		// sync, whose stack deployments set sync.Deployment too.
		{"settings_list usage", lookup(t, notification.ActionSettingsList).Usage, append([]string{
			defaults, dated, "metricsAlertsEnabled", "a webhook or a GitOps sync redeploys a project, and when a GitOps sync deploys a swarm stack",
			"project.deploy with action up and swarm_stack.deploy raise none", "at most one per container and event every 5 minutes",
		}, events...)},
		{"settings_get usage", lookup(t, notification.ActionSettingsGet).Usage, []string{defaults, "subjectTemplate and bodyTemplate (since Arcane v3.4.0)"}},
		{"settings_upsert usage", lookup(t, notification.ActionSettingsUpsert).Usage, append([]string{defaults, dated, "To change how emails look (since Arcane v3.4.0)", "enabled or not (the answer says why one does not)", "refused for generic, for email, and for an enabled telegram"}, events...)},
		{"settings_upsert config", lookup(t, notification.ActionSettingsUpsert).ParamNotes["config"].Description, append([]string{defaults, dated, "since Arcane v3.4.0 subjectTemplate and bodyTemplate", "leaving them out of a save drops the stored ones"}, events...)},
		{"dispatch usage", lookup(t, notification.ActionDispatch).Usage, []string{"a deployment reaches only providers that set deployment_successful or deployment_failed to true"}},
		{"dispatch kind", lookup(t, notification.ActionDispatch).ParamNotes["kind"].Description, []string{"deployment_successful or deployment_failed set to true (both are off by default)"}},
		{"test usage", lookup(t, notification.ActionTest).Usage, []string{"metrics-alert, container-event, deployment-successful or deployment-failed", "The deployment samples warn unless"}},
		{"test type", lookup(t, notification.ActionTest).ParamNotes["type"].Description, []string{"container-event checks container_died", "project test-project"}},
		{"preview type", lookup(t, notification.ActionEmailTemplatePreview).ParamNotes["type"].Description, []string{"metrics-alert, container-event, deployment-successful or deployment-failed"}},
		{"preview usage", lookup(t, notification.ActionEmailTemplatePreview).Usage, []string{"renders empty for the sample", "1 KiB for the subject, 64 KiB for the body, 1 MiB once rendered"}},
		{"default usage", lookup(t, notification.ActionEmailTemplateDefault).Usage, []string{"Subject", "Title", "Intro", "Environment", "Event", "AppURL", "Rows", "Label and Value"}},
	} {
		for _, w := range c.want {
			if !strings.Contains(c.text, w) {
				t.Errorf("%s lacks %q:\n%s", c.name, w, c.text)
			}
		}
	}
	for _, s := range notification.Specs() {
		for _, text := range servedTexts(lookup(t, s.ID)) {
			for _, stale := range []string{"a missing event counts as subscribed", "missing from the map counts as subscribed", "invalid notification test type"} {
				if strings.Contains(text, stale) {
					t.Errorf("%s serves %q in %q", s.ID, stale, text)
				}
			}
		}
	}
}

// TestV350Facts pins what notification.settings_upsert says of Arcane
// v3.5.0: ntfy's password null and blank host
// (encryptNotificationConfigCredentials, service.go:452-536), the refusal of
// a wrong type that names the field, and the new config keys.
func TestV350Facts(t *testing.T) {
	s := lookup(t, notification.ActionSettingsUpsert)
	if s.ConfirmNote == nil {
		t.Fatal("notification.settings_upsert asks for no confirmation")
	}
	for _, c := range []struct {
		name, text string
		want       []string
	}{
		{"usage", s.Usage, []string{
			"password null clears the stored password (blank still keeps it)", "a blank host becomes ntfy.sh, the default, while one left out is kept",
			"the answer names the field, where Arcane older than v3.5.0 fails with 500 and no reason",
		}},
		{"config", s.ParamNotes["config"].Description, []string{
			"ntfy host (blank becomes ntfy.sh since Arcane v3.5.0)", "password (null clears the stored one since Arcane v3.5.0)",
			"pushover token, user, devices, priority, autoPriority", "gotify host, port, token, path, priority, autoPriority",
			"autoPriority true (since Arcane v3.5.0) ignores priority", "insecureSkipVerify (HTTPS without checking the certificate",
			"(since Arcane v3.5.0 password null of ntfy clears it)",
		}},
		{"confirmation", s.ConfirmNote.Text, []string{"Since Arcane v3.5.0 a blank ntfy host becomes ntfy.sh instead, and a null ntfy password clears the stored one"}},
	} {
		for _, w := range c.want {
			if !strings.Contains(c.text, w) {
				t.Errorf("%s lacks %q:\n%s", c.name, w, c.text)
			}
		}
	}
}

// TestNoV2Leftovers: v2 behavior the earlier notes carried (per-environment
// settings, environment.create with useApiKey, notifications:manage,
// versions shown only on ntfy, an environmentId on the test).
func TestNoV2Leftovers(t *testing.T) {
	for _, s := range notification.Specs() {
		for _, text := range servedTexts(lookup(t, s.ID)) {
			for _, stale := range []string{"environmentId is passed", "useApiKey", "environment.create", "notifications:manage", "Shown only in ntfy", "regenerateApiKey"} {
				if strings.Contains(text, stale) {
					t.Errorf("%s serves %q in %q", s.ID, stale, text)
				}
			}
		}
	}
}

// TestRoutesAreGlobal: notification settings belong to the manager
// (Arcane v3.2.1 module.go), so no action takes environmentId.
func TestRoutesAreGlobal(t *testing.T) {
	for _, s := range notification.Specs() {
		full := lookup(t, s.ID)
		if _, takes := toolutil.SchemaProperties(full.InputSchema)["environmentId"]; takes {
			t.Errorf("%s takes environmentId: the route is global", s.ID)
		}
		if !strings.HasPrefix(full.Path, "/notifications/") {
			t.Errorf("%s path = %q", s.ID, full.Path)
		}
	}
}

// TestTest_SendsTheTestAction: POST /notifications/settings/{provider}
// needs the constant query action=test, and type goes as a query too.
func TestTest_SendsTheTestAction(t *testing.T) {
	if _, takes := toolutil.SchemaProperties(lookup(t, notification.ActionTest).InputSchema)["action"]; takes {
		t.Fatal("notification.test exposes the constant action parameter")
	}
	got := run(t, notification.ActionTest, `{"success":true,"data":{"message":"Test notification sent successfully"}}`, map[string]any{"provider": "generic", "type": "auto-heal"})
	if got.method != http.MethodPost || got.path != "/api/notifications/settings/generic" {
		t.Fatalf("request = %s %s", got.method, got.path)
	}
	if got.query.Get("action") != "test" || got.query.Get("type") != "auto-heal" {
		t.Fatalf("query = %v, want action=test and type=auto-heal", got.query)
	}
}

// TestDispatch_SendsTheAgentToken: the dispatch route authenticates with
// the environment's agent token in X-API-Key, never this server's key.
func TestDispatch_SendsTheAgentToken(t *testing.T) {
	const token = "arc_0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	args := map[string]any{"apiKey": token, "kind": "auto_heal", "autoHeal": map[string]any{"containerName": "web", "containerId": "c1"}}
	got := run(t, notification.ActionDispatch, `{"success":true,"data":{"message":"Notification dispatched successfully","delivered":1}}`, args)
	if got.method != http.MethodPost || got.path != "/api/notifications/dispatch" {
		t.Fatalf("request = %s %s", got.method, got.path)
	}
	if h := got.header.Get("X-API-Key"); h != token {
		t.Fatalf("X-API-Key = %q, want the agent token", h)
	}
	want := map[string]any{"kind": "auto_heal", "autoHeal": map[string]any{"containerName": "web", "containerId": "c1"}}
	if !reflect.DeepEqual(got.body, want) {
		t.Fatalf("body = %#v, want %#v", got.body, want)
	}
}

// TestUpsert_SchemaLeavesOutReadOnlyID: the body is Arcane's
// NotificationSettings, whose id is read-only.
func TestUpsert_SchemaLeavesOutReadOnlyID(t *testing.T) {
	s := lookup(t, notification.ActionSettingsUpsert)
	props := toolutil.SchemaProperties(s.InputSchema)
	for _, name := range []string{"id", "$schema"} {
		if _, ok := props[name]; ok {
			t.Errorf("notification.settings_upsert takes %s", name)
		}
	}
	required, _ := s.InputSchema["required"].([]any)
	got := make([]string, 0, len(required))
	for _, r := range required {
		name, _ := r.(string)
		got = append(got, name)
	}
	slices.Sort(got)
	if !reflect.DeepEqual(got, []string{"config", "enabled", "provider"}) {
		t.Errorf("required = %v, want config, enabled, provider", got)
	}
}

// TestServedText_D47: everything the overlay serves is printable ASCII
// without a semicolon.
func TestServedText_D47(t *testing.T) {
	for _, s := range notification.Specs() {
		for _, text := range servedTexts(lookup(t, s.ID)) {
			if r := d47(text); r != -1 {
				t.Errorf("%s serves %q outside D47 in %q", s.ID, r, text)
			}
		}
	}
}
