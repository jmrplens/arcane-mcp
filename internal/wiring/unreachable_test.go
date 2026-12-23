// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package wiring_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/config"
	"github.com/jmrplens/arcane-mcp/v3/internal/surfacecall"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// agentDownArcane answers every request as Arcane v3.1.1's environment
// proxy does when it cannot reach an environment's agent
// (internal/middleware/environment.go): 503 and the {success:false}
// envelope with message.
func agentDownArcane(t *testing.T, message string) *httptest.Server {
	t.Helper()
	return answeringArcane(t, http.StatusServiceUnavailable, "application/json", `{"success":false,"data":{"error":"`+message+`"}}`)
}

// answeringArcane answers every request with status and body.
func answeringArcane(t *testing.T, status int, contentType, body string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", contentType)
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv
}

// An unreachable agent is answered, on every surface, with Arcane's own
// words and a hint that the resource is not at fault; an agent that stopped
// responding also gets environment.tunnel_restart, spelled for the surface,
// except on environment.tunnel_restart itself.
func TestNewServer_AgentUnreachable_HintOnEverySurface(t *testing.T) {
	cat := catalog(t)
	restart := map[string]string{
		config.SurfaceDynamic:    "`environment.tunnel_restart`",
		config.SurfaceMeta:       "`arcane_environment` (action `tunnel_restart`)",
		config.SurfaceIndividual: "`arcane_environment_tunnel_restart`",
	}
	test := map[string]string{
		config.SurfaceDynamic:    "`environment.test`",
		config.SurfaceMeta:       "`arcane_environment` (action `test`)",
		config.SurfaceIndividual: "`arcane_environment_test`",
	}
	tests := []struct {
		name, message, action string
		args                  map[string]any
		restart               bool
	}{
		{"not responding", "Agent is not responding", "container.get", map[string]any{"containerId": "c1"}, true},
		{"not responding, on the restart itself", "Agent is not responding", "environment.tunnel_restart", map[string]any{"environmentId": "2"}, false},
		{"readiness check not responding (v3.2.1)", "Agent is connected, but its readiness check is not responding (its Docker daemon may be down or slow)", "container.get", map[string]any{"containerId": "c1"}, true},
		{"not connected", "Agent is not connected", "container.get", map[string]any{"containerId": "c1"}, false},
	}
	for _, tt := range tests {
		srv := agentDownArcane(t, tt.message)
		for _, surface := range surfacecall.Surfaces {
			t.Run(tt.name+"/"+surface, func(t *testing.T) {
				c, err := surfacecall.Connect(context.Background(), surface, cat, deps(t, srv.URL), toolutil.Policy{})
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = c.Close() }()
				res, err := c.Call(context.Background(), tt.action, tt.args, false)
				if err != nil {
					t.Fatal(err)
				}
				checkAgentHint(t, res, tt.message, test[surface], restart[surface], tt.restart)
			})
		}
	}
}

// checkAgentHint checks an answer to an unreachable agent: Arcane's words,
// the hint spelled with test (environment.test on the surface), and the
// restart reference (environment.tunnel_restart) only when wantRestart.
func checkAgentHint(t *testing.T, res *surfacecall.Result, message, test, restart string, wantRestart bool) {
	t.Helper()
	for _, want := range []string{
		"503 " + message,
		"Hint: Arcane could not reach this environment's agent",
		"so this error says nothing about the resource itself.",
		"Check the environment with " + test + " (it probes the connection)",
	} {
		if !res.IsError || !strings.Contains(res.Text, want) {
			t.Errorf("answer lacks %q:\n%s", want, res.Text)
		}
	}
	ref := restart + " closes the stuck tunnel so that the agent dials a new one."
	if got := strings.Contains(res.Text, ref); got != wantRestart {
		t.Errorf("tunnel_restart reference present = %v, want %v:\n%s", got, wantRestart, res.Text)
	}
	if strings.Contains(res.Text, "does not exist") {
		t.Errorf("an unreachable agent reads as a missing resource:\n%s", res.Text)
	}
}

// environment.tunnel_restart on an environment without a tunnel answers 409
// (Arcane v3.1.1 internal/environment/handler.go RestartTunnel): on every
// surface that is the agent hint, while another 409 that merely echoes the
// same words is a conflict about the request and gets no such hint.
func TestNewServer_TunnelRestartConflict_OnEverySurface(t *testing.T) {
	cat := catalog(t)
	tests := []struct {
		name, detail string
		hint         bool
	}{
		{"no tunnel", "Failed to restart agent tunnel: agent tunnel is not connected", true},
		{"echo", "volume \"agent tunnel is not connected\" already exists", false},
	}
	for _, tt := range tests {
		srv := answeringArcane(t, http.StatusConflict, "application/problem+json",
			`{"title":"Conflict","status":409,"detail":"`+strings.ReplaceAll(tt.detail, `"`, `\"`)+`"}`)
		for _, surface := range surfacecall.Surfaces {
			t.Run(tt.name+"/"+surface, func(t *testing.T) {
				c, err := surfacecall.Connect(context.Background(), surface, cat, deps(t, srv.URL), toolutil.Policy{})
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = c.Close() }()
				res, err := c.Call(context.Background(), "environment.tunnel_restart", map[string]any{"environmentId": "2"}, false)
				if err != nil {
					t.Fatal(err)
				}
				if !res.IsError || !strings.Contains(res.Text, tt.detail) {
					t.Fatalf("answer lacks Arcane's detail:\n%s", res.Text)
				}
				if got := strings.Contains(res.Text, "Hint: Arcane could not reach this environment's agent"); got != tt.hint {
					t.Errorf("agent hint present = %v, want %v:\n%s", got, tt.hint, res.Text)
				}
			})
		}
	}
}
