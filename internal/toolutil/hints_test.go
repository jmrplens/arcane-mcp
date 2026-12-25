// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil_test

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// Arcane's answers when it cannot reach an environment's Docker daemon (as
// v2.16.1 words them, unchanged in v3) or agent (v3.1.1), in the shapes it
// sends them.
const (
	// A huma error whose detail carries the cause (GetContainer answers 404
	// for any error, internal/container/handler.go).
	daemonDown404 = `{"title":"Not Found","status":404,"detail":"Failed to retrieve container: failed to connect to Docker: failed to create Docker client: failed to negotiate Docker API version: Cannot connect to the Docker daemon at unix:///var/run/docker.sock. Is the docker daemon running?"}`
	// A plain error returned by a handler: huma's 500 with the cause in
	// errors (environment.test on the local environment).
	pingFailed500 = `{"title":"Internal Server Error","status":500,"detail":"unexpected error occurred","errors":[{"message":"docker ping failed: Cannot connect to the Docker daemon at unix:///var/run/docker.sock. Is the docker daemon running?"}]}`
	// The environment proxy's {success:false} envelope.
	agentDown503 = `{"success":false,"data":{"error":"Agent is not connected"}}`
	proxyDown502 = `{"success":false,"data":{"error":"Proxy request failed: tunnel session closed"}}`
)

func TestDescribeError_Unreachable_HintInsteadOfNotFound(t *testing.T) {
	daemon := "Arcane could not reach the Docker daemon of this environment"
	agent := "Arcane could not reach this environment's agent"
	tests := []struct {
		name string
		ae   *arcane.APIError
		want string
	}{
		{"404 detail: negotiation", &arcane.APIError{Status: 404, Title: "Not Found", Detail: "Image not found: failed to connect to Docker: failed to create Docker client: failed to negotiate Docker API version: x"}, daemon},
		{"404 detail: cached client", &arcane.APIError{Status: 404, Detail: "Volume not found: Cannot connect to the Docker daemon at unix:///var/run/docker.sock. Is the docker daemon running?"}, daemon},
		{"500 detail: docker API path", &arcane.APIError{Status: 500, Detail: "Failed to list: failed to connect to the docker API at unix:///run/docker.sock; check if the path is correct and if the daemon is running: dial unix: no such file"}, daemon},
		{"500 detail: socket permission", &arcane.APIError{Status: 500, Detail: "Failed to list: permission denied while trying to connect to the docker API at unix:///var/run/docker.sock"}, daemon},
		{"503 system handler", &arcane.APIError{Status: 503, Detail: "Failed to connect to Docker: failed to create Docker client: x"}, daemon},
		{"500 errors: ping", &arcane.APIError{Status: 500, Detail: "unexpected error occurred", Errors: []arcane.ProblemDetail{{Message: "docker ping failed: EOF"}}}, daemon},
		{"503 envelope: no tunnel", &arcane.APIError{Status: 503, Message: "Agent is not connected"}, agent},
		{"503 envelope: agent not responding", &arcane.APIError{Status: 503, Message: "Agent is not responding"}, agent},
		{"503 envelope: readiness check not responding (v3.2.1)", &arcane.APIError{Status: 503, Message: "Agent is connected, but its readiness check is not responding (its Docker daemon may be down or slow)"}, agent},
		{"502 envelope: tunnel request failed", &arcane.APIError{Status: 502, Message: "Proxy request failed: tunnel session closed"}, agent},
		{"504 envelope: tunnel request timed out", &arcane.APIError{Status: 504, Message: "Proxy request failed: context deadline exceeded"}, agent},
		{"409 tunnel restart without a tunnel", &arcane.APIError{Status: 409, Title: "Conflict", Detail: "Failed to restart agent tunnel: agent tunnel is not connected"}, agent},
		{"500 errors: agent gone mid-call", &arcane.APIError{Status: 500, Errors: []arcane.ProblemDetail{{Message: "agent is not connected"}}}, agent},
		{"500 errors: remote probe timed out", &arcane.APIError{Status: 500, Detail: "unexpected error occurred", Errors: []arcane.ProblemDetail{{Message: "health check failed: tunnel request failed: context deadline exceeded"}}}, agent},
		// environment.test since v3.4.2 (#5555): 503 with the probe's reason in detail.
		{"503 detail: ping (v3.4.2)", &arcane.APIError{Status: 503, Title: "Service Unavailable", Detail: "docker ping failed: Cannot connect to the Docker daemon at tcp://docker:2375. Is the docker daemon running?"}, daemon},
		{"503 detail: agent's Docker down (v3.4.2)", &arcane.APIError{Status: 503, Title: "Service Unavailable", Detail: "agent reported that its Docker daemon is not responsive"}, daemon},
		{"503 detail: no tunnel (v3.4.2)", &arcane.APIError{Status: 503, Title: "Service Unavailable", Detail: "agent is not connected"}, agent},
		{"503 detail: remote probe timed out (v3.4.2)", &arcane.APIError{Status: 503, Title: "Service Unavailable", Detail: "health check failed: tunnel request failed: context deadline exceeded"}, agent},
		{"raw body", &arcane.APIError{Status: 503, Body: "AGENT IS NOT CONNECTED"}, agent},
	}
	spec := &toolutil.ActionSpec{ID: "container.get", Domain: "container"}
	listFor := func(string) string { return "container.list" }
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := toolutil.DescribeError(spec, tt.ae, listFor)
			if !strings.Contains(got, tt.want) {
				t.Fatalf("DescribeError = %q, want %q", got, tt.want)
			}
			for _, bad := range []string{"does not exist", "container.list"} {
				if strings.Contains(got, bad) {
					t.Errorf("DescribeError = %q, must not say %q", got, bad)
				}
			}
			if strings.Count(got, "Hint:") != 1 {
				t.Errorf("DescribeError = %q, want exactly one hint", got)
			}
		})
	}
}

// A 404 whose whole answer says the environment does not exist (Arcane
// v3.2.1's proxy envelope, the environment handlers' huma 404, a wrapped
// ErrEnvironmentNotFound) sends the caller to environment.list, whatever
// the action's domain; a 404 that only mentions those words, inside a value
// Arcane echoes or a longer sentence, keeps the domain's own list.
func TestDescribeError_UnknownEnvironment_PointsAtEnvironmentList(t *testing.T) {
	listFor := func(d string) string { return d + ".list" }
	envHint := "\nHint: the environment does not exist. Use environment.list to find valid environment IDs."
	tests := []struct {
		name string
		spec string
		ae   *arcane.APIError
		list func(string) string
		want string
	}{
		{"proxy envelope (v3.2.1 middleware)", "event.wait_changes", &arcane.APIError{Status: 404, Message: "Environment not found"}, listFor, envHint},
		{"huma 404 of the environment handlers", "event.wait_changes", &arcane.APIError{Status: 404, Title: "Not Found", Detail: "Environment not found"}, listFor, envHint},
		{"wrapped proxy lookup in errors", "container.list", &arcane.APIError{Status: 404, Title: "Not Found", Detail: "unexpected error occurred", Errors: []arcane.ProblemDetail{{Message: "failed to get environment: environment not found"}}}, listFor, envHint},
		{"case and spaces folded", "image.get", &arcane.APIError{Status: 404, Message: "  ENVIRONMENT NOT FOUND "}, listFor, envHint},
		{"an environment action", "environment.get", &arcane.APIError{Status: 404, Title: "Not Found", Detail: "Environment not found"}, listFor, envHint},
		{"the list action itself", "environment.list", &arcane.APIError{Status: 404, Message: "Environment not found"}, listFor, "\nHint: the environment does not exist."},
		{"no list finder", "event.wait_changes", &arcane.APIError{Status: 404, Message: "Environment not found"}, nil, "\nHint: the environment does not exist."},
		{"no environment list served", "event.wait_changes", &arcane.APIError{Status: 404, Message: "Environment not found"}, func(d string) string {
			if d == "environment" {
				return ""
			}
			return d + ".list"
		}, "\nHint: the environment does not exist."},
		{"echoed in a container name", "container.get", &arcane.APIError{Status: 404, Title: "Not Found", Detail: "Failed to retrieve container: No such container: environment not found"}, listFor, "\nHint: the referenced resource does not exist. Use container.list to find valid IDs."},
		{"a longer sentence", "event.wait_changes", &arcane.APIError{Status: 404, Message: "environment not found in sync"}, listFor, "\nHint: the referenced resource does not exist. Use event.list to find valid IDs."},
		// The answer of a remote environment's own Arcane, which the manager
		// passes on with its detail as it is (Arcane v3.5.0) or, for an answer
		// that is no problem document, nested in a sentence of its own.
		{"an agent's own detail", "volume.get", &arcane.APIError{Status: 404, Title: "Not Found", Detail: "Environment not found"}, listFor, envHint},
		{"an agent's detail about its resource", "volume.get", &arcane.APIError{Status: 404, Title: "Not Found", Detail: "Volume not found"}, listFor, "\nHint: the referenced resource does not exist. Use volume.list to find valid IDs."},
		{"an agent's answer nested", "volume.get", &arcane.APIError{Status: 404, Title: "Not Found", Detail: `environment returned error: {"error":"Environment not found"}`}, listFor, "\nHint: the referenced resource does not exist. Use volume.list to find valid IDs."},
		{"another resource", "project.get", &arcane.APIError{Status: 404, Title: "Not Found", Detail: "Project not found"}, listFor, "\nHint: the referenced resource does not exist. Use project.list to find valid IDs."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			domain, _, _ := strings.Cut(tt.spec, ".")
			spec := &toolutil.ActionSpec{ID: tt.spec, Domain: domain}
			got := toolutil.DescribeError(spec, tt.ae, tt.list)
			if !strings.HasSuffix(got, tt.want) {
				t.Fatalf("DescribeError = %q, want it to end with %q", got, tt.want)
			}
			if strings.Count(got, "Hint:") != 1 {
				t.Errorf("DescribeError = %q, want exactly one hint", got)
			}
		})
	}
}

// A 403 that relays the Docker daemon's own refusal, or that of a proxy in
// front of its socket, says so and leaves the credential out of it, even
// when Docker's reason speaks of permissions. The words alone, without the
// Docker client's opening, or under another status, are not enough.
func TestDescribeError_DockerRefused(t *testing.T) {
	const docker = "\nHint: Docker refused this, not Arcane: "
	forbidden := func(detail string) *arcane.APIError {
		return &arcane.APIError{Status: 403, Title: "Forbidden", Detail: detail}
	}
	tests := []struct {
		name string
		ae   *arcane.APIError
		want bool
	}{
		{"network in use", forbidden(`Failed to remove network: failed to remove network: Error response from daemon: error while removing network: network web has active endpoints (name:"a" id:"b")`), true},
		{"reason about permissions", forbidden("Failed to create container: Error response from daemon: permission denied: you do not have permission"), true},
		{"in errors", &arcane.APIError{Status: 403, Title: "Forbidden", Errors: []arcane.ProblemDetail{{Message: "Error response from daemon: <h1>403 Forbidden</h1>"}}}, true},
		{"envelope", &arcane.APIError{Status: 403, Message: "ERROR RESPONSE FROM DAEMON: no"}, true},
		{"raw body", &arcane.APIError{Status: 403, Body: "Error response from daemon: no"}, true},
		{"raw body beside parsed words", &arcane.APIError{Status: 403, Detail: "static API keys cannot be updated", Body: "Error response from daemon: no"}, false},
		{"access refusal", forbidden("permission denied: networks:delete"), false},
		{"another reason", forbidden("path escapes the workspace"), false},
		{"another status", &arcane.APIError{Status: 409, Title: "Conflict", Detail: "Error response from daemon: name in use"}, false},
	}
	spec := &toolutil.ActionSpec{ID: "network.delete", Domain: "network"}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := toolutil.DescribeError(spec, tt.ae, nil)
			if strings.Contains(got, docker) != tt.want {
				t.Fatalf("DescribeError = %q, want the Docker hint: %v", got, tt.want)
			}
			if tt.want && (strings.Count(got, "Hint:") != 1 || strings.Contains(got, "role assignments") || !strings.HasSuffix(got, "before repeating the call.")) {
				t.Errorf("DescribeError = %q, want the Docker hint alone", got)
			}
		})
	}
}

// A 403 whose reason the Docker client did not pass on (an empty body or one
// over its limit) carries the client's guess about the API version instead
// of its usual opening. It is Docker's too, and its hint sends nobody after
// a reason the text does not have, nor after Arcane roles.
func TestDescribeError_DockerRefusedWithoutReason(t *testing.T) {
	const (
		silent = "\nHint: Docker refused this, not Arcane, and the text above gives no reason: "
		empty  = "request returned 403 Forbidden for API route and version http://%2Fvar%2Frun%2Fdocker.sock/v1.52/networks/web, check if the server supports the requested API version"
		large  = "request returned 403 Forbidden with a message (> 1048576 bytes); check if the server supports the requested API version"
	)
	tests := []struct {
		name string
		ae   *arcane.APIError
		want bool
	}{
		{"empty body", &arcane.APIError{Status: 403, Title: "Forbidden", Detail: "Failed to remove network: " + empty}, true},
		{"body over the limit", &arcane.APIError{Status: 403, Title: "Forbidden", Detail: large}, true},
		{"envelope", &arcane.APIError{Status: 403, Message: empty}, true},
		{"with a reason too", &arcane.APIError{Status: 403, Detail: "Error response from daemon: " + empty}, false},
		{"another status", &arcane.APIError{Status: 500, Detail: strings.Replace(empty, "403 Forbidden", "500 Internal Server Error", 1)}, false},
		{"another reason", &arcane.APIError{Status: 403, Detail: "the server does not support this API version"}, false},
	}
	spec := &toolutil.ActionSpec{ID: "network.delete", Domain: "network"}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := toolutil.DescribeError(spec, tt.ae, nil)
			if strings.Contains(got, silent) != tt.want {
				t.Fatalf("DescribeError = %q, want the hint without a reason: %v", got, tt.want)
			}
			if tt.want && (strings.Count(got, "Hint:") != 1 || strings.Contains(got, "role assignments")) {
				t.Errorf("DescribeError = %q, want that hint alone", got)
			}
		})
	}
}

// A 503 whose whole detail says an installed plugin's check of the call did
// not work names the plugin and says nothing ran; the same words elsewhere,
// under another status or around no plugin ID do not count. A plugin's
// refusal (403, "<plugin>: <reason>") has no fixed form and keeps the
// general 403 hint.
func TestDescribeErrorWith_PluginCheckFailed(t *testing.T) {
	const opening = "\nHint: the Arcane plugin "
	list := "(`plugin.list` shows it)"
	longest := strings.Repeat("a", 64)
	tests := []struct {
		name   string
		ae     *arcane.APIError
		render toolutil.RenderOptions
		want   []string
	}{
		{"check failed", &arcane.APIError{Status: 503, Title: "Service Unavailable", Detail: "plugin check failed: image-gate"}, toolutil.RenderOptions{}, []string{opening + "image-gate checks this action before it runs", "Arcane ran nothing", list}},
		{"invalid body", &arcane.APIError{Status: 503, Detail: " plugin returned an invalid body: a_1 "}, toolutil.RenderOptions{}, []string{opening + "a_1 checks this action", list}},
		{"longest ID", &arcane.APIError{Status: 503, Detail: "plugin check failed: " + longest}, toolutil.RenderOptions{}, []string{opening + longest + " checks"}},
		{"list not served", &arcane.APIError{Status: 503, Detail: "plugin check failed: x"}, toolutil.RenderOptions{Lookup: func(string) (*toolutil.ActionSpec, bool) { return nil, false }}, []string{"has to look at the plugin."}},
		{"another status", &arcane.APIError{Status: 500, Detail: "plugin check failed: image-gate"}, toolutil.RenderOptions{}, nil},
		{"no plugin ID", &arcane.APIError{Status: 503, Detail: "plugin check failed: Not an ID"}, toolutil.RenderOptions{}, nil},
		{"ID too long", &arcane.APIError{Status: 503, Detail: "plugin check failed: " + longest + "a"}, toolutil.RenderOptions{}, nil},
		{"inside a sentence", &arcane.APIError{Status: 503, Detail: "Failed to pull: plugin check failed: image-gate"}, toolutil.RenderOptions{}, nil},
		{"more after it", &arcane.APIError{Status: 503, Detail: "plugin check failed: image-gate again"}, toolutil.RenderOptions{}, nil},
		{"another 503", &arcane.APIError{Status: 503, Detail: "service is starting"}, toolutil.RenderOptions{}, nil},
	}
	spec := &toolutil.ActionSpec{ID: "container.create", Domain: "container"}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := toolutil.DescribeErrorWith(spec, tt.ae, toolutil.ErrorHints{Render: tt.render})
			if len(tt.want) == 0 && strings.Contains(got, "Hint:") {
				t.Fatalf("DescribeErrorWith = %q, want no hint", got)
			}
			for _, w := range tt.want {
				if !strings.Contains(got, w) {
					t.Errorf("DescribeErrorWith = %q, want %q", got, w)
				}
			}
			if len(tt.want) > 0 && strings.Count(got, "Hint:") != 1 {
				t.Errorf("DescribeErrorWith = %q, want exactly one hint", got)
			}
		})
	}
	refused := toolutil.DescribeError(spec, &arcane.APIError{Status: 403, Title: "Forbidden", Detail: "image-gate: no latest tags"}, nil)
	if !strings.Contains(refused, "Arcane gives its reason above") || strings.Contains(refused, opening) {
		t.Errorf("a plugin's refusal = %q, want the general 403 hint", refused)
	}
}

func TestDescribeError_Unreachable_OnlyOnArcanesWords(t *testing.T) {
	spec := &toolutil.ActionSpec{ID: "container.get", Domain: "container"}
	for _, ae := range []*arcane.APIError{
		{Status: 404, Detail: "Failed to retrieve container: No such container: abc"},
		{Status: 502, Message: "Remote environment rejected the manager's credentials"},
		{Status: 404, Message: "Environment not found"},
		// Arcane's words echoed back from the caller's own values, under a
		// status that is about the request.
		{Status: 422, Body: `{"name":"proxy request failed"} is invalid`},
		{Status: 409, Title: "Conflict", Detail: `container name "/docker ping failed" is already in use`},
		// A 409 counts only as environment.tunnel_restart's whole detail.
		{Status: 409, Title: "Conflict", Detail: `container name "/agent is not connected" is already in use`},
		{Status: 409, Title: "Conflict", Detail: `volume "Failed to restart agent tunnel: agent tunnel is not connected" already exists`},
		{Status: 409, Title: "Conflict", Message: "Failed to restart agent tunnel: agent tunnel is not connected"},
		// The raw body counts only when nothing else parsed.
		{Status: 404, Detail: "Failed to retrieve container: No such container: x", Body: "agent is not connected"},
		{Status: 400, Detail: "agent is not connected"},
		// The remote probe's prefix has a colon: the CLI's own wording is not it.
		{Status: 500, Detail: "health check failed with status 503"},
	} {
		got := toolutil.DescribeError(spec, ae, nil)
		if strings.Contains(got, "could not reach") {
			t.Errorf("DescribeError(%+v) = %q, want no unreachable hint", ae, got)
		}
	}
}

func TestDescribeErrorWith_Unreachable_SuggestsServedChecksForTheSurface(t *testing.T) {
	ae := &arcane.APIError{Status: 503, Message: "Agent is not connected"}
	serves := func(ids ...string) func(string) (*toolutil.ActionSpec, bool) {
		return func(id string) (*toolutil.ActionSpec, bool) {
			if slices.Contains(ids, id) {
				return &toolutil.ActionSpec{ID: id}, true
			}
			return nil, false
		}
	}
	meta := func(d string) string { return "arcane_" + d }
	individual := func(id string) string { return "arcane_" + strings.ReplaceAll(id, ".", "_") }
	tests := []struct {
		name    string
		spec    string
		render  toolutil.RenderOptions
		want    string
		notWant string
	}{
		{
			"canonical", "container.get",
			toolutil.RenderOptions{},
			"Check the environment with `environment.test` (it probes the connection) and `environment.get` (its status), and retry once it is reachable.", "",
		},
		{
			"read-only withholds the probe", "container.get",
			toolutil.RenderOptions{Lookup: serves("environment.get")},
			"Check the environment's status with `environment.get`, and retry", "environment.test",
		},
		{
			"only the probe served", "container.get",
			toolutil.RenderOptions{Lookup: serves("environment.test")},
			"Check the environment with `environment.test` (it probes the connection), and retry", "environment.get",
		},
		{
			"neither served", "container.get",
			toolutil.RenderOptions{Lookup: serves()},
			"so this error says nothing about the resource itself. Retry once the environment is reachable.", "environment.",
		},
		{
			"the probe itself failed", "environment.test",
			toolutil.RenderOptions{},
			"Check the environment's status with `environment.get`", "`environment.test`",
		},
		{
			"meta spelling", "container.get",
			toolutil.RenderOptions{Surface: toolutil.SurfaceMeta, MetaToolName: meta, IndividualToolName: individual},
			"`arcane_environment` (action `test`)", "`environment.test`",
		},
		{
			"individual spelling", "container.get",
			toolutil.RenderOptions{Surface: toolutil.SurfaceIndividual, MetaToolName: meta, IndividualToolName: individual},
			"`arcane_environment_test` (it probes the connection) and `arcane_environment_get`", "`environment.get`",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			domain, _, _ := strings.Cut(tt.spec, ".")
			got := toolutil.DescribeErrorWith(&toolutil.ActionSpec{ID: tt.spec, Domain: domain}, ae, toolutil.ErrorHints{Render: tt.render})
			if !strings.Contains(got, tt.want) {
				t.Fatalf("DescribeErrorWith = %q, want %q", got, tt.want)
			}
			if tt.notWant != "" && strings.Contains(got, tt.notWant) {
				t.Errorf("DescribeErrorWith = %q, must not contain %q", got, tt.notWant)
			}
		})
	}
}

// An agent that stopped responding gets environment.tunnel_restart besides
// the checks, unless that action is the one that failed or is not served
// (read-only mode withholds it).
func TestDescribeErrorWith_AgentNotResponding_SuggestsTheRestartWhereServed(t *testing.T) {
	for _, message := range []string{"Agent is not responding", "Agent is connected, but its readiness check is not responding (its Docker daemon may be down or slow)"} {
		t.Run(message, func(t *testing.T) { agentNotRespondingRestart(t, message) })
	}
}

func agentNotRespondingRestart(t *testing.T, message string) {
	t.Helper()
	ae := &arcane.APIError{Status: 503, Message: message}
	const restart = "`environment.tunnel_restart` closes the stuck tunnel so that the agent dials a new one."
	withoutRestart := func(id string) (*toolutil.ActionSpec, bool) {
		if id == "environment.tunnel_restart" {
			return nil, false
		}
		return &toolutil.ActionSpec{ID: id}, true
	}
	tests := []struct {
		name, spec  string
		render      toolutil.RenderOptions
		wantRestart bool
	}{
		{"served", "container.get", toolutil.RenderOptions{}, true},
		{"the restart itself failed", "environment.tunnel_restart", toolutil.RenderOptions{}, false},
		{"not served", "container.get", toolutil.RenderOptions{Lookup: withoutRestart}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			domain, _, _ := strings.Cut(tt.spec, ".")
			got := toolutil.DescribeErrorWith(&toolutil.ActionSpec{ID: tt.spec, Domain: domain}, ae, toolutil.ErrorHints{Render: tt.render})
			if !strings.Contains(got, "Hint: Arcane could not reach this environment's agent: its tunnel is up but the agent stopped answering its readiness check (its Docker daemon may be down or slow), so this error says nothing about the resource itself.") {
				t.Fatalf("DescribeErrorWith = %q", got)
			}
			if strings.Contains(got, restart) != tt.wantRestart || strings.Contains(got, "closes the stuck tunnel") != tt.wantRestart {
				t.Errorf("restart reference present = %v, want %v: %q", !tt.wantRestart, tt.wantRestart, got)
			}
		})
	}
}

func TestDescribeErrorWith_Unauthorized_NamesTheCredentialSource(t *testing.T) {
	tests := []struct {
		name    string
		op      string
		source  toolutil.CredentialSource
		want    string
		notWant string
	}{
		{"operator", "list-containers", toolutil.CredentialOperator, "Check ARCANE_API_KEY (or ARCANE_USERNAME/ARCANE_PASSWORD)", "X-Arcane-API-Key"},
		{"client header", "list-containers", toolutil.CredentialClientHeader, "the API key this client sent in its X-Arcane-API-Key header", "Check ARCANE_API_KEY"},
		{"client bearer", "list-containers", toolutil.CredentialClientBearer, "the API key this client sent as its Authorization Bearer token", "Check ARCANE_API_KEY"},
		{"client of endpoint mode", "list-containers", toolutil.CredentialClientEndpoint, "the API key this client sent with its Arcane URL", "Check ARCANE_API_KEY"},
		// Routes that do not send the server's credential keep their own
		// hint whatever the source.
		{"parameter credential, header", "pairEnvironment", toolutil.CredentialClientHeader, "refused the apiKey parameter", "X-Arcane-API-Key"},
		{"public route, bearer", "login", toolutil.CredentialClientBearer, "does not send the server's credentials", "Bearer"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := toolutil.DescribeErrorWith(opSpec(t, tt.op), &arcane.APIError{Status: http.StatusUnauthorized}, toolutil.ErrorHints{Credential: tt.source})
			if !strings.Contains(got, tt.want) || strings.Contains(got, tt.notWant) {
				t.Fatalf("DescribeErrorWith = %q, want %q and not %q", got, tt.want, tt.notWant)
			}
		})
	}
}

// Through Dispatch, against Arcane's real answers: the hint follows the
// deps' credential source and the call's surface.
func TestDispatch_ArcaneAnswers_HintsFollowDepsAndSurface(t *testing.T) {
	problem := func(status int, body string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
		}
	}
	individual := toolutil.RenderOptions{
		Surface:            toolutil.SurfaceIndividual,
		IndividualToolName: func(id string) string { return "arcane_" + strings.ReplaceAll(id, ".", "_") },
	}
	tests := []struct {
		name    string
		h       http.HandlerFunc
		source  toolutil.CredentialSource
		render  toolutil.RenderOptions
		want    []string
		notWant string
	}{
		{
			"daemon down 404", problem(404, daemonDown404), "",
			toolutil.RenderOptions{},
			[]string{": 404 Not Found: Failed to retrieve container: failed to connect to Docker", "could not reach the Docker daemon", "`environment.test`"},
			"does not exist",
		},
		{
			"ping failed 500", problem(500, pingFailed500), "", individual,
			[]string{"docker ping failed", "could not reach the Docker daemon", "`arcane_environment_test`"},
			"does not exist",
		},
		{
			"agent 503", jsonHandler(503, agentDown503), "",
			toolutil.RenderOptions{},
			[]string{"503 Agent is not connected", "could not reach this environment's agent"},
			"does not exist",
		},
		{
			"tunnel request 502", jsonHandler(502, proxyDown502), "",
			toolutil.RenderOptions{},
			[]string{"Proxy request failed", "could not reach this environment's agent"},
			"does not exist",
		},
		{
			"real 404", problem(404, `{"title":"Not Found","status":404,"detail":"Failed to retrieve container: No such container: x"}`), "",
			toolutil.RenderOptions{},
			[]string{"does not exist. Use test.list"},
			"could not reach",
		},
		{
			"401 operator", problem(401, `{"title":"Unauthorized","status":401}`), toolutil.CredentialOperator,
			toolutil.RenderOptions{},
			[]string{"Check ARCANE_API_KEY"},
			"X-Arcane-API-Key",
		},
		{
			"401 header", problem(401, `{"title":"Unauthorized","status":401}`), toolutil.CredentialClientHeader,
			toolutil.RenderOptions{},
			[]string{"X-Arcane-API-Key header"},
			"Check ARCANE_API_KEY",
		},
		{
			"401 bearer", problem(401, `{"title":"Unauthorized","status":401}`), toolutil.CredentialClientBearer,
			toolutil.RenderOptions{},
			[]string{"Authorization Bearer token"},
			"Check ARCANE_API_KEY",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, deps := newArcaneServer(t, tt.h)
			deps.Credential = tt.source
			res := toolutil.Dispatch(context.Background(), deps, toolutil.Policy{}, toolutil.Call{
				Spec: opSpec(t, "get-container"), Args: map[string]any{"containerId": "x"},
				ListActionFor: func(d string) string { return d + ".list" }, Render: tt.render,
			})
			text := resultText(t, res)
			if !res.IsError {
				t.Fatalf("not an error: %q", text)
			}
			for _, w := range tt.want {
				if !strings.Contains(text, w) {
					t.Errorf("text %q missing %q", text, w)
				}
			}
			if strings.Contains(text, tt.notWant) {
				t.Errorf("text %q contains %q", text, tt.notWant)
			}
		})
	}
}

func TestDispatch_NilDeps_OperatorCredential(t *testing.T) {
	spec := &toolutil.ActionSpec{
		ID: "a.b", Domain: "a", Action: "b", InputSchema: map[string]any{"type": "object"},
		Handler: func(context.Context, *toolutil.Deps, *toolutil.ActionSpec, map[string]any) (*toolutil.Result, error) {
			return nil, &arcane.APIError{Status: http.StatusUnauthorized}
		},
	}
	res := toolutil.Dispatch(context.Background(), nil, toolutil.Policy{}, toolutil.Call{Spec: spec})
	if text := resultText(t, res); !strings.Contains(text, "Check ARCANE_API_KEY") {
		t.Fatalf("text = %q, want the operator hint", text)
	}
}
