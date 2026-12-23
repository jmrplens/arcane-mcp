// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package system_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/system"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

func upgradeJobSpec(t *testing.T) *toolutil.ActionSpec {
	t.Helper()
	for _, s := range system.Specs() {
		if s.ID == system.ActionUpgradeJobStart {
			return &s
		}
	}
	t.Fatal("system.upgrade_job_start missing")
	return nil
}

// TestUpgradeJobStart_ListInThePath: since Arcane v3.2.0 the environments
// of an upgrade job are the path's {id}, comma-separated, and the body
// repeats the list for Arcane v3.0.x and v3.1.x.
func TestUpgradeJobStart_ListInThePath(t *testing.T) {
	tests := []struct {
		name     string
		ids      []any
		wantRaw  string
		wantBody string
	}{
		{"one", []any{"0"}, "/api/agents/0/system/upgrade/jobs", `{"environmentIds":["0"]}`},
		{"several", []any{"259558cc", "0"}, "/api/agents/259558cc%2C0/system/upgrade/jobs", `{"environmentIds":["259558cc","0"]}`},
		{"escaped", []any{"a b"}, "/api/agents/a%20b/system/upgrade/jobs", `{"environmentIds":["a b"]}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				if r.Method != http.MethodPost || r.URL.EscapedPath() != tt.wantRaw || string(body) != tt.wantBody || r.Header.Get("Content-Type") != "application/json" {
					t.Errorf("request = %s %s %q", r.Method, r.URL.EscapedPath(), body)
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"success":true,"data":{"id":"j1","status":"running"}}`)
			}))
			defer srv.Close()
			c, _ := arcane.New(arcane.Options{BaseURL: srv.URL, APIKey: "k"})
			if _, err := upgradeJobSpec(t).Run(context.Background(), &toolutil.Deps{Client: c}, map[string]any{"environmentIds": tt.ids}); err != nil {
				t.Fatalf("Run: %v", err)
			}
		})
	}
}

// fleetFake is a manager that answers an upgrade job with the environments
// it would upgrade, read as one Arcane release reads them: bodyRead is
// v3.0.x and v3.1.x (the body's environmentIds, and a missing or empty list
// is every enabled environment, upgrade/helpers.go:212-215 at v3.1.1), else
// v3.2.0 (the path's {id}, comma-separated, the body ignored).
func fleetFake(t *testing.T, bodyRead bool, fleet []string, got *[]string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if bodyRead {
			var in struct {
				EnvironmentIDs []string `json:"environmentIds"`
			}
			_ = json.NewDecoder(r.Body).Decode(&in)
			*got = in.EnvironmentIDs
			if len(in.EnvironmentIDs) == 0 {
				*got = fleet
			}
		} else {
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/agents/"), "/system/upgrade/jobs")
			*got = strings.Split(id, ",")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"success":true,"data":{"id":"j1","status":"running"}}`)
	}))
}

// TestUpgradeJobStart_BoundedOnEveryRelease: a job started for the manager
// alone upgrades the manager alone, on a manager shaped like v3.1.1 (which
// upgrades the whole fleet when the body has no list) as on one shaped like
// v3.2.0.
func TestUpgradeJobStart_BoundedOnEveryRelease(t *testing.T) {
	fleet := []string{"0", "remote-a", "remote-b"}
	for _, tt := range []struct {
		release  string
		bodyRead bool
	}{{"v3.1.1", true}, {"v3.2.0", false}} {
		t.Run(tt.release, func(t *testing.T) {
			var upgraded []string
			srv := fleetFake(t, tt.bodyRead, fleet, &upgraded)
			defer srv.Close()
			c, _ := arcane.New(arcane.Options{BaseURL: srv.URL, APIKey: "k"})
			if _, err := upgradeJobSpec(t).Run(context.Background(), &toolutil.Deps{Client: c}, map[string]any{"environmentIds": []any{"0"}}); err != nil {
				t.Fatalf("Run: %v", err)
			}
			if len(upgraded) != 1 || upgraded[0] != "0" {
				t.Fatalf("upgraded %v, want only the manager", upgraded)
			}
		})
	}
}

// TestUpgradeJobStart_Refusals: no list, an empty ID, an ID that is
// itself a list and a dot segment never reach Arcane.
func TestUpgradeJobStart_Refusals(t *testing.T) {
	tests := []struct {
		name string
		args map[string]any
		want string
	}{
		{"no list", map[string]any{}, "at least one environment ID"},
		{"empty list", map[string]any{"environmentIds": []any{}}, "at least one environment ID"},
		{"empty ID", map[string]any{"environmentIds": []any{" "}}, "holds an empty ID"},
		{"a list in one ID", map[string]any{"environmentIds": []any{"0,2"}}, "lists several environments"},
		{"dot segment", map[string]any{"environmentIds": []any{".."}}, "segment"},
		{"bad type", map[string]any{"environmentIds": "0"}, "decode params"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := upgradeJobSpec(t).Run(context.Background(), &toolutil.Deps{}, tt.args)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want %q", err, tt.want)
			}
			if tt.name == "dot segment" && !errors.Is(err, arcane.ErrDotSegment) {
				t.Errorf("not ErrDotSegment: %v", err)
			}
		})
	}
	s := upgradeJobSpec(t)
	if err := s.ValidateArgs(map[string]any{"environmentIds": []any{"0"}, "environmentId": "0"}); err == nil {
		t.Error("an environmentId beside environmentIds was accepted")
	}
	if !s.Destructive || s.ConfirmNote == nil || !strings.Contains(s.ConfirmNote.Text, "environmentIds") {
		t.Errorf("destructive with a note naming the list: %+v", s.ConfirmNote)
	}
}

// TestUpgradeJobStart_ConfirmationNamesTheEnvironments: the refusal of a
// call without confirm (and the question, which shows the same note) names
// every environment the job would upgrade, not "[2 items]".
func TestUpgradeJobStart_ConfirmationNamesTheEnvironments(t *testing.T) {
	s := upgradeJobSpec(t)
	args := map[string]any{"environmentIds": []any{"259558cc", "0"}}
	if got := s.ConfirmNoteFor(args); !strings.Contains(got, `environmentIds: "259558cc", "0".`) {
		t.Fatalf("ConfirmNoteFor = %q", got)
	}
	res := toolutil.Dispatch(context.Background(), &toolutil.Deps{}, toolutil.Policy{}, toolutil.Call{Spec: s, Args: args})
	text := resultText(res)
	if !res.IsError || !strings.Contains(text, `"259558cc", "0"`) {
		t.Fatalf("refusal = %q", text)
	}
}

// TestUpgradeJobStart_CommaRefusedBeforeConfirmation: an ID that is itself
// a list is a schema refusal, so the user is never asked to approve it.
func TestUpgradeJobStart_CommaRefusedBeforeConfirmation(t *testing.T) {
	s := upgradeJobSpec(t)
	for _, id := range []string{"0,2", ",", "0 , 2"} {
		args := map[string]any{"environmentIds": []any{"1", id}}
		if err := s.ValidateArgs(args); err == nil {
			t.Errorf("%q passed the schema", id)
		}
		res := toolutil.Dispatch(context.Background(), &toolutil.Deps{}, toolutil.Policy{}, toolutil.Call{Spec: s, Args: args})
		text := resultText(res)
		if !res.IsError || strings.Contains(text, "confirm: true") {
			t.Errorf("%q: not refused before the confirmation: %q", id, text)
		}
	}
	if err := s.ValidateArgs(map[string]any{"environmentIds": []any{"0", "259558cc-cab6"}}); err != nil {
		t.Errorf("plain IDs refused: %v", err)
	}
}

// resultText is the text of a result's text contents, joined.
func resultText(res *mcp.CallToolResult) string {
	var parts []string
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			parts = append(parts, tc.Text)
		}
	}
	return strings.Join(parts, "")
}
