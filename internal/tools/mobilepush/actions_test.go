// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package mobilepush_test

import (
	"context"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/mobilepush"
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

// arcaneAt serves one route, copies the JSON body it got into body and the
// raw query into query.
func arcaneAt(t *testing.T, method, path, answer string, body map[string]any, query *string) *arcane.Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != method || r.URL.Path != path {
			t.Errorf("request = %s %s, want %s %s", r.Method, r.URL.Path, method, path)
		}
		if query != nil {
			*query = r.URL.RawQuery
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

// TestDestructiveClassification: only device_delete deletes state (Arcane
// v3.2.1's DeleteDevice removes the row). A re-registration and an update
// replace a device's own delivery choices, which mobile_push.status shows
// and one update restores, so neither asks for confirmation.
func TestDestructiveClassification(t *testing.T) {
	specs := mobilepush.Specs()
	if len(specs) != 6 {
		t.Fatalf("mobile_push has %d actions, want 6", len(specs))
	}
	for _, spec := range specs {
		want := spec.ID == mobilepush.ActionDeviceDelete
		if spec.Destructive != want {
			t.Errorf("%s destructive = %v, want %v", spec.ID, spec.Destructive, want)
		}
		if len(spec.DestructiveWhen) > 0 {
			t.Errorf("%s has DestructiveWhen %v, want none", spec.ID, spec.DestructiveWhen)
		}
		if spec.Destructive != (spec.ConfirmNote != nil && spec.ConfirmNote.Text != "") {
			t.Errorf("%s destructive = %v with ConfirmNote %v", spec.ID, spec.Destructive, spec.ConfirmNote)
		}
		if mutating := spec.ID != mobilepush.ActionStatus; spec.Mutating != mutating {
			t.Errorf("%s mutating = %v, want %v", spec.ID, spec.Mutating, mutating)
		}
	}
	del := lookup(t, mobilepush.ActionDeviceDelete)
	if !del.DestructiveFor(map[string]any{"id": "d1"}) {
		t.Error("mobile_push.device_delete is not destructive for a call")
	}
	note := del.ConfirmNoteFor(map[string]any{"id": "d1"})
	for _, w := range []string{"Only Arcane's record of the device goes", "until the mobile app registers it again"} {
		if !strings.Contains(note, w) {
			t.Errorf("device_delete ConfirmNote = %q, want %q", note, w)
		}
	}
	for _, id := range []string{mobilepush.ActionDeviceRegister, mobilepush.ActionDeviceUpdate, mobilepush.ActionDeviceTest} {
		if lookup(t, id).DestructiveFor(map[string]any{"id": "d1", "recipientId": "r", "label": "l", "events": nil}) {
			t.Errorf("%s asks for confirmation", id)
		}
	}
}

// usageOf returns an action's usage note.
func usageOf(t *testing.T, id string) string {
	t.Helper()
	return lookup(t, id).Usage
}

// paramNote returns the description the schema gives a top-level parameter.
func paramNote(t *testing.T, id, name string) string {
	t.Helper()
	prop, _ := toolutil.SchemaProperties(lookup(t, id).InputSchema)[name].(map[string]any)
	desc, _ := prop["description"].(string)
	return desc
}

// TestUsage_V321Facts pins the sentences checked against Arcane v3.2.1's
// internal/apns, each a fact the earlier notes got wrong or left out.
func TestUsage_V321Facts(t *testing.T) {
	for _, c := range []struct {
		id, want string
	}{
		// deviceDTO has no recipientId, Status orders by created_at ASC.
		{mobilepush.ActionStatus, "The recipientId is not shown, so keep the id mobile_push.device_register returns."},
		{mobilepush.ActionStatus, "only the calling user's own devices, oldest first"},
		{mobilepush.ActionStatus, "lastSeenAt (the time of its last register or update, not of the phone's activity)"},
		// sendOutboxEntry prunes unknownRecipientIds and every device on 410.
		{mobilepush.ActionStatus, "drops it when the relay reports its recipientId unknown"},
		{mobilepush.ActionStatus, "Works while push is off."},
		{mobilepush.ActionPairingTokenCreate, "Arcane keeps no record of it, so there is nothing to revoke"},
		{mobilepush.ActionPairingTokenCreate, "expiresAt (5 minutes after issue)"},
		{mobilepush.ActionPairingTokenCreate, "failing with 502 if the relay is unreachable or refuses"},
		// IssuePairingToken and TestDevice call EnsureChannel, which refuses
		// a channel of the legacy ed25519 key (v3.4.0).
		{mobilepush.ActionStatus, "repairRequired true (since Arcane v3.4.0) means the channel still uses the signing key of an earlier Arcane release"},
		{mobilepush.ActionPairingTokenCreate, "Fails with 409 while repairRequired is true in mobile_push.status"},
		{mobilepush.ActionDeviceTest, "Fails with 409 while repairRequired is true in mobile_push.status"},
		// RevokeChannel deletes every device row.
		{mobilepush.ActionPairingTokenCreate, "with settings.update, which deletes every device of every user, then pair the phones anew"},
		{mobilepush.ActionDeviceTest, "with settings.update, which deletes every device of every user, then pair the phones anew"},
		{mobilepush.ActionDeviceRegister, "auto_heal and, since Arcane v3.4.0, metrics_alert"},
		// RegisterDevice: nil events (omitted) gives each type its
		// EnabledByDefault. events is a plain object in the schema, so null
		// never reaches Arcane.
		{mobilepush.ActionDeviceRegister, "metrics_alert, container_oom, container_died, container_unhealthy, deployment_successful and deployment_failed) to true or false (null is refused)"},
		{mobilepush.ActionDeviceRegister, "Left out, it turns every type on except deployment_successful and deployment_failed, while a type missing from a map you send is off"},
		{mobilepush.ActionDeviceRegister, "keeps its id but replaces its label, events and environmentIds with this call's values"},
		{mobilepush.ActionDeviceRegister, "an omitted events goes back to those defaults"},
		{mobilepush.ActionDeviceRegister, "or projects:list for the deployment events"},
		{mobilepush.ActionDeviceRegister, "A recipientId registered by another user fails with 409"},
		{mobilepush.ActionDeviceRegister, "without the recipientId"},
		{mobilepush.ActionDeviceRegister, "containers:list permission"},
		// UpdateDevice: Ternary on the submitted keys, an empty map stops
		// pushes, a null environment list becomes [] (all).
		{mobilepush.ActionDeviceUpdate, "an empty map stops every notification (null is refused)"},
		{mobilepush.ActionDeviceUpdate, "empty or null means all environments"},
		{mobilepush.ActionDeviceUpdate, "it does not check apnsEnabled"},
		// TestDevice looks the device up before EnsureChannel.
		{mobilepush.ActionDeviceTest, "gives 404 even while push is off, and then apnsEnabled off gives 403"},
		{mobilepush.ActionDeviceTest, "one that answers other than 200 or 202, fails with 502"},
		{mobilepush.ActionDeviceDelete, "the relay is not contacted, and it also works while push is off"},
		// prepareUpdateValues skips an unchanged value, RevokeChannel
		// deletes only after a successful revocation.
		{mobilepush.ActionDeviceDelete, "turns apnsEnabled from true to false with settings.update"},
		{mobilepush.ActionDeviceDelete, "if the relay refuses the revocation, nothing is deleted"},
	} {
		if got := usageOf(t, c.id); !strings.Contains(got, c.want) {
			t.Errorf("%s usage lacks %q:\n%s", c.id, c.want, got)
		}
	}
	// The MCP server talks to a manager, where agent mode never applies.
	if got := usageOf(t, mobilepush.ActionStatus); strings.Contains(got, "agent mode") {
		t.Errorf("mobile_push.status usage still mentions agent mode: %s", got)
	}
	// RegisterDevice never calls EnsureChannel, so it has no repair refusal.
	if got := usageOf(t, mobilepush.ActionDeviceRegister); strings.Contains(got, "repairRequired") {
		t.Errorf("mobile_push.device_register usage claims the repair refusal: %s", got)
	}
	for _, c := range []struct {
		id, name, want string
	}{
		{mobilepush.ActionDeviceRegister, "recipientId", "never shows it back"},
		{mobilepush.ActionDeviceRegister, "recipientId", "as another user fails with 409"},
		{mobilepush.ActionDeviceRegister, "events", "Left out, every type on except deployment_successful and deployment_failed (null is refused)."},
		{mobilepush.ActionDeviceRegister, "environmentIds", "(projects:list for a deployment event, and since Arcane v3.4.2 activities:list for a Live Activity)"},
		{mobilepush.ActionDeviceRegister, "events", "auto_heal and, since Arcane v3.4.0, metrics_alert"},
		{mobilepush.ActionDeviceUpdate, "events", "auto_heal and, since Arcane v3.4.0, metrics_alert"},
		{mobilepush.ActionDeviceUpdate, "events", "container_unhealthy, deployment_successful and deployment_failed, each true or false"},
		{mobilepush.ActionDeviceRegister, "label", "An empty label is accepted."},
		{mobilepush.ActionDeviceRegister, "environmentIds", "An empty list or null means every environment."},
		{mobilepush.ActionDeviceRegister, "environmentIds", "also on a re-registration"},
		{mobilepush.ActionDeviceUpdate, "events", "an empty map stops every notification but not the Live Activities of Arcane v3.4.2, which the map does not gate (null is refused)"},
		{mobilepush.ActionDeviceUpdate, "environmentIds", "Replaces the whole stored list."},
		{mobilepush.ActionDeviceTest, "id", "Another user's device, or an unknown id, gives 404."},
	} {
		if got := paramNote(t, c.id, c.name); !strings.Contains(got, c.want) {
			t.Errorf("%s %s note = %q, want %q", c.id, c.name, got, c.want)
		}
	}
}

// TestUsage_V342LiveActivities pins the Live Activity facts of Arcane
// v3.4.2 (#5542, backend/internal/apns/live.go and service.go): the
// manager follows activities while push is on, out of repair and with a
// device paired (live.go:85-124), starts one only for an activity a user
// started that still runs after 5 s (:73, :310-314, :357), sends its
// title, phase, progress and environment name (:406-571), to devices whose
// user holds activities:list there, whatever their events map
// (service.go:613, :632, :636), and leaves out disabled users (:606). An
// empty events map therefore no longer pushes nothing.
func TestUsage_V342LiveActivities(t *testing.T) {
	live := []string{
		"Since Arcane v3.4.2, while push is on, its channel needs no repair and at least one device is paired",
		"Live Activity events through the relay for every activity a user starts, in any environment, that runs longer than 5 seconds",
		"each carries the activity's title, phase and progress and the environment's name",
		"goes to every device whose user holds activities:list in that environment and whose environmentIds include it or are empty, whatever its events map",
		"Devices of disabled users get no push of any kind.",
	}
	for _, id := range []string{mobilepush.ActionStatus, mobilepush.ActionDeviceRegister} {
		got := usageOf(t, id)
		for _, want := range live {
			if !strings.Contains(got, want) {
				t.Errorf("%s usage lacks %q:\n%s", id, want, got)
			}
		}
	}
	for _, c := range []struct {
		id, name, want string
	}{
		{mobilepush.ActionDeviceRegister, "", "so an empty map pushes no notification (the Live Activities below ignore the map)"},
		{mobilepush.ActionDeviceUpdate, "", "though not the Live Activities Arcane v3.4.2 sends whatever the map"},
		{mobilepush.ActionDeviceRegister, "events", "so an empty map pushes no notification, though since Arcane v3.4.2 Live Activities reach the device whatever the map"},
		{mobilepush.ActionDeviceRegister, "environmentIds", "only if its user is not disabled (since Arcane v3.4.2) and has the containers:list permission there"},
		{mobilepush.ActionDeviceUpdate, "environmentIds", "activities:list for a Live Activity"},
	} {
		got := usageOf(t, c.id)
		if c.name != "" {
			got = paramNote(t, c.id, c.name)
		}
		if !strings.Contains(got, c.want) {
			t.Errorf("%s %s = %q, want %q", c.id, c.name, got, c.want)
		}
	}
	// The v3.4.1 claims that an empty map silences a device are gone.
	for _, id := range []string{mobilepush.ActionDeviceRegister, mobilepush.ActionDeviceUpdate} {
		texts := []string{usageOf(t, id), paramNote(t, id, "events")}
		for _, text := range texts {
			for _, stale := range []string{"an empty map pushes nothing", "an empty map stops every push"} {
				if strings.Contains(text, stale) {
					t.Errorf("%s still says %q: %s", id, stale, text)
				}
			}
		}
	}
}

// TestRoutesAreGlobal: the push routes belong to the manager and take no
// environmentId.
func TestRoutesAreGlobal(t *testing.T) {
	for _, spec := range mobilepush.Specs() {
		full := lookup(t, spec.ID)
		if _, takes := toolutil.SchemaProperties(full.InputSchema)["environmentId"]; takes {
			t.Errorf("%s takes environmentId: the route is global", spec.ID)
		}
		if strings.Contains(full.Path, "{environmentId}") || !strings.HasPrefix(full.Path, "/apns/") {
			t.Errorf("%s path = %q", spec.ID, full.Path)
		}
	}
}

// TestDeviceTest_SendsTheTestAction: Arcane v3.2.1 requires the query
// action=test on POST /apns/devices/{id}, a constant the caller never
// passes.
func TestDeviceTest_SendsTheTestAction(t *testing.T) {
	spec := lookup(t, mobilepush.ActionDeviceTest)
	if _, takes := toolutil.SchemaProperties(spec.InputSchema)["action"]; takes {
		t.Fatal("mobile_push.device_test exposes the constant action parameter")
	}
	var query string
	c := arcaneAt(t, http.MethodPost, "/api/apns/devices/d1", `{"success":true,"data":{"message":"Test notification queued"}}`, nil, &query)
	if _, err := spec.Run(context.Background(), &toolutil.Deps{Client: c, EnvironmentID: "0"}, map[string]any{"id": "d1"}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if query != "action=test" {
		t.Fatalf("query = %q, want action=test", query)
	}
}

// TestDeviceUpdate_SendsOnlyTheSubmittedFields: Arcane v3.2.1's
// UpdateDevice tells a field left out from a submitted one by the raw
// body's keys (an empty events map stops every push, null environmentIds
// means all), so the call sends exactly the arguments given, null as null.
func TestDeviceUpdate_SendsOnlyTheSubmittedFields(t *testing.T) {
	spec := lookup(t, mobilepush.ActionDeviceUpdate)
	for _, args := range []map[string]any{
		{"label": "Ops iPhone"},
		{"events": map[string]any{}},
		{"environmentIds": nil},
		{"events": map[string]any{"auto_heal": true}, "environmentIds": []any{"0"}},
	} {
		body := map[string]any{}
		c := arcaneAt(t, http.MethodPatch, "/api/apns/devices/d1", `{"success":true,"data":{"id":"d1","label":"Ops iPhone","events":{},"environmentIds":[],"createdAt":"2026-12-06T10:00:00Z"}}`, body, nil)
		call := map[string]any{"id": "d1"}
		maps.Copy(call, args)
		if _, err := spec.Run(context.Background(), &toolutil.Deps{Client: c, EnvironmentID: "0"}, call); err != nil {
			t.Fatalf("Run %v: %v", args, err)
		}
		if !reflect.DeepEqual(body, args) {
			t.Errorf("body = %#v, want %#v", body, args)
		}
	}
}

// TestEventsNullIsRefused: events is a plain object in Arcane v3.2.1's
// schema (no null), and a nil map would be written as SQL NULL into the
// NOT NULL events column, so the call is refused before it is sent, while
// a null environmentIds (array or null) passes.
func TestEventsNullIsRefused(t *testing.T) {
	for _, c := range []struct {
		id   string
		args map[string]any
	}{
		{mobilepush.ActionDeviceUpdate, map[string]any{"id": "d1"}},
		{mobilepush.ActionDeviceRegister, map[string]any{"recipientId": "r1", "label": "Ops iPhone"}},
	} {
		spec := lookup(t, c.id)
		withNull := maps.Clone(c.args)
		withNull["events"] = nil
		if err := spec.ValidateArgs(withNull); err == nil {
			t.Errorf("%s accepts events null", c.id)
		}
		withNull = maps.Clone(c.args)
		withNull["environmentIds"] = nil
		if err := spec.ValidateArgs(withNull); err != nil {
			t.Errorf("%s refuses environmentIds null: %v", c.id, err)
		}
	}
}

// TestDeviceUpdate_SchemaLeavesOutReadOnlyFields: the PATCH body is
// Arcane's ApnsDevice, whose id, createdAt and lastSeenAt are read-only and
// must not be asked of the caller.
func TestDeviceUpdate_SchemaLeavesOutReadOnlyFields(t *testing.T) {
	spec := lookup(t, mobilepush.ActionDeviceUpdate)
	props := toolutil.SchemaProperties(spec.InputSchema)
	for _, name := range []string{"createdAt", "lastSeenAt", "$schema"} {
		if _, ok := props[name]; ok {
			t.Errorf("mobile_push.device_update takes %s", name)
		}
	}
	if !reflect.DeepEqual(spec.InputSchema["required"], []any{"id"}) {
		t.Errorf("required = %#v, want [id]", spec.InputSchema["required"])
	}
}
