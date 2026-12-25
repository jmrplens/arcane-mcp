// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package scim_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/resources"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/scim"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// allSpecs is the catalog's actions, built once for the package's tests.
var allSpecs = sync.OnceValues(tools.AllSpecs)

// spec returns the scim action id as the catalog builds it, with its
// OpenAPI operation.
func spec(t *testing.T, id string) *toolutil.ActionSpec {
	t.Helper()
	all, err := allSpecs()
	if err != nil {
		t.Fatal(err)
	}
	for i := range all {
		if all[i].ID == id {
			return &all[i]
		}
	}
	t.Fatalf("%s not found", id)
	return nil
}

// TestDestructive_ScimActions: rotating and revoking end a credential
// nothing restores, so both ask on every call and say what stops. The read
// does not.
func TestDestructive_ScimActions(t *testing.T) {
	for id, want := range map[string][]string{
		scim.ActionTokenRotate: {"current SCIM token", "stops working at once", "nothing brings it back"},
		scim.ActionTokenRevoke: {"stops working at once", "nothing brings it back", "until scim.token_rotate makes a new token", "provisioned stays"},
	} {
		s := spec(t, id)
		if !s.DestructiveFor(map[string]any{}) || s.ConditionallyDestructive() {
			t.Errorf("%s should be destructive on every call", id)
		}
		note := s.ConfirmNoteFor(map[string]any{})
		for _, w := range want {
			if !strings.Contains(note, w) {
				t.Errorf("%s note lacks %q: %q", id, w, note)
			}
		}
	}
	if s := spec(t, scim.ActionConfig); s.Mutating || s.DestructiveFor(map[string]any{}) || s.ConfirmNote != nil {
		t.Errorf("%s should be a plain read", scim.ActionConfig)
	}
}

// TestHelp_ArcaneV350 holds the texts to what Arcane v3.5.0 does
// (backend/internal/scim/module.go, handler.go and service.go).
func TestHelp_ArcaneV350(t *testing.T) {
	for id, want := range map[string][]string{
		scim.ActionConfig:      {"baseUrl", "ARCANE_APP_URL", "missing while there is none", "never in this answer", "scimEnabled", "off by default"},
		scim.ActionTokenRotate: {"only in this answer", "no expiry", "ARCANE_USERNAME and ARCANE_PASSWORD", "revokes the current one in the same step", "refused as an Arcane API key"},
		scim.ActionTokenRevoke: {"401", "still succeeds", "scim.token_rotate"},
	} {
		s := spec(t, id)
		for _, w := range want {
			if !strings.Contains(s.Usage, w) {
				t.Errorf("%s usage lacks %q: %s", id, w, s.Usage)
			}
		}
	}
	steps := strings.Join(spec(t, scim.ActionTokenRotate).NextSteps, "\n")
	for _, w := range []string{"no action shows it again", "`settings.authentication_update`", "403"} {
		if !strings.Contains(steps, w) {
			t.Errorf("rotate's next steps lack %q: %s", w, steps)
		}
	}
}

// testKey stands for the SCIM token: Arcane's shape (arc_ and 64 hex
// digits), so a leak check on it is a leak check on the real one.
var testKey = "arc_" + strings.Repeat("0123456789abcdef", 4)

// manager answers like Arcane's login and SCIM token routes, and counts
// the requests to the token's.
type manager struct {
	*httptest.Server
	tokenCalls int
	// fail makes the token route answer 500 with the key in the detail,
	// which Arcane does not do: the worst answer a log could copy.
	fail bool
}

func newManager(t *testing.T) *manager {
	t.Helper()
	m := &manager{}
	m.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/auth/login":
			_, _ = io.WriteString(w, `{"success":true,"data":{"status":"authenticated","token":"tok","refreshToken":"ref"}}`)
		case "/api/scim/token":
			m.tokenCalls++
			if m.fail {
				w.Header().Set("Content-Type", "application/problem+json")
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = io.WriteString(w, `{"title":"Internal Server Error","status":500,"detail":"`+testKey+`"}`)
				return
			}
			_, _ = io.WriteString(w, `{"success":true,"data":{"id":"k1","name":"SCIM Provisioning Token","keyPrefix":"arc_0123","kind":"scoped",`+
				`"isStatic":false,"isBootstrap":false,"createdAt":"2026-01-01T00:00:00Z","permissions":[{"permission":"users:list"}],"key":"`+testKey+`"}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(m.Close)
	return m
}

// client connects to m with the credentials given, everything it logs
// going to the default logger (see capture).
func (m *manager) client(t *testing.T, opts arcane.Options) *toolutil.Deps {
	t.Helper()
	opts.BaseURL = m.URL
	c, err := arcane.New(opts)
	if err != nil {
		t.Fatal(err)
	}
	return &toolutil.Deps{Client: c}
}

// capture sends the default logger and the audit log to one buffer, at
// debug level, for the length of the test.
func capture(t *testing.T) (*bytes.Buffer, toolutil.AuditOptions) {
	t.Helper()
	var buf bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	prev := slog.Default()
	slog.SetDefault(log)
	t.Cleanup(func() { slog.SetDefault(prev) })
	return &buf, toolutil.AuditOptions{ArgNames: true, Logger: log}
}

func text(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestTokenRotate_KeyInAnswerOnly: the new token is in the answer, the one
// place it is ever shown, and in no log record, the audit log's with
// argument names included, whether the call succeeds or fails.
func TestTokenRotate_KeyInAnswerOnly(t *testing.T) {
	for _, fail := range []bool{false, true} {
		m := newManager(t)
		m.fail = fail
		logs, audit := capture(t)
		res := toolutil.Dispatch(context.Background(), m.client(t, arcane.Options{Username: "u", Password: "p"}),
			toolutil.Policy{Audit: audit}, toolutil.Call{Spec: spec(t, scim.ActionTokenRotate), Args: map[string]any{}, Confirm: true})
		if res.IsError != fail || m.tokenCalls == 0 {
			t.Fatalf("fail %v: IsError = %v after %d token requests: %s", fail, res.IsError, m.tokenCalls, text(t, res))
		}
		if !fail && !strings.Contains(text(t, res.StructuredContent), testKey) {
			t.Fatal("the answer lacks the new token")
		}
		if !strings.Contains(logs.String(), scim.ActionTokenRotate) {
			t.Fatalf("fail %v: no audit record of the call", fail)
		}
		if strings.Contains(logs.String(), testKey) {
			t.Fatalf("fail %v: the token reached the log", fail)
		}
	}
}

// TestToken_NotRequested: a call without confirmation and a safe mode
// preview never reach Arcane, so no token is made (or lost) for them, and
// there is none to show. A client with only an API key is refused here for
// the rotation, which Arcane takes from a session alone.
func TestToken_NotRequested(t *testing.T) {
	login := arcane.Options{Username: "u", Password: "p"}
	for _, tc := range []struct {
		name    string
		id      string
		opts    arcane.Options
		safe    bool
		confirm bool
		want    string
	}{
		{"rotate unconfirmed", scim.ActionTokenRotate, login, false, false, "nothing brings it back"},
		{"revoke unconfirmed", scim.ActionTokenRevoke, login, false, false, "nothing brings it back"},
		{"rotate in safe mode", scim.ActionTokenRotate, login, true, true, "POST /api/scim/token"},
		{"revoke in safe mode", scim.ActionTokenRevoke, login, true, true, "DELETE /api/scim/token"},
		{"rotate with an API key", scim.ActionTokenRotate, arcane.Options{APIKey: "arc_key"}, false, true, "ARCANE_USERNAME"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newManager(t)
			logs, audit := capture(t)
			res := toolutil.Dispatch(context.Background(), m.client(t, tc.opts),
				toolutil.Policy{SafeMode: tc.safe, Audit: audit}, toolutil.Call{Spec: spec(t, tc.id), Args: map[string]any{}, Confirm: tc.confirm})
			got := text(t, res)
			if !res.IsError || !strings.Contains(got, tc.want) {
				t.Fatalf("IsError = %v, want an error with %q: %s", res.IsError, tc.want, got)
			}
			if m.tokenCalls != 0 {
				t.Fatalf("the token route got %d requests", m.tokenCalls)
			}
			if strings.Contains(got+logs.String(), testKey) {
				t.Fatal("a token appeared from nowhere")
			}
		})
	}
}

// TestNoResource: no resource reads a scim action, so the token cannot be
// served, cached or subscribed to through one.
func TestNoResource(t *testing.T) {
	if len(resources.Data) == 0 {
		t.Fatal("no data resources to check")
	}
	for _, r := range resources.Data {
		if strings.HasPrefix(r.Action, "scim.") {
			t.Errorf("%s reads %s", r.URI, r.Action)
		}
	}
}
