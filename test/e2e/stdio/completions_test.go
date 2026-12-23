// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build stdioe2e

package stdioe2e

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/surfacecall"
	"github.com/jmrplens/arcane-mcp/v3/test/e2e/harness"
)

// containerListCalls counts the container.list requests among reqs.
func containerListCalls(reqs []harness.FakeRequest) int {
	n := 0
	for _, r := range reqs {
		if r.Method == http.MethodGet && strings.HasSuffix(r.Path, "/containers") {
			n++
		}
	}
	return n
}

func completeOver(t *testing.T, cs *mcp.ClientSession, ref *mcp.CompleteReference, arg, value string, given map[string]string) (*mcp.CompleteResult, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	p := &mcp.CompleteParams{Ref: ref, Argument: mcp.CompleteParamsArgument{Name: arg, Value: value}}
	if given != nil {
		p.Context = &mcp.CompleteContext{Arguments: given}
	}
	return cs.Complete(ctx, p)
}

// checkContainerCompletions completes containerId as a prompt argument and
// as a template variable: values from container.list with the operator's
// key, one Arcane call serving both (the cache).
func checkContainerCompletions(t *testing.T, f *harness.FakeArcane, cs *mcp.ClientSession) {
	t.Helper()
	prompt := &mcp.CompleteReference{Type: "ref/prompt", Name: "diagnose_container"}
	template := &mcp.CompleteReference{Type: "ref/resource", URI: "arcane://environment/{environmentId}/container/{containerId}"}
	before := len(f.Requests())
	res, err := completeOver(t, cs, prompt, "containerId", "W", nil)
	if err != nil || !slices.Equal(res.Completion.Values, []string{"web"}) || res.Completion.Total != 1 {
		t.Errorf("prompt containerId = %+v, %v", res, err)
	}
	res, err = completeOver(t, cs, template, "containerId", "", map[string]string{"environmentId": "0"})
	if err != nil || !slices.Equal(res.Completion.Values, []string{"web", "db"}) {
		t.Errorf("template containerId = %+v, %v", res, err)
	}
	after := f.Requests()[before:]
	if n := containerListCalls(after); n != 1 {
		t.Errorf("container.list calls = %d, want 1 (cached): %+v", n, after)
	}
	for _, r := range after {
		if r.APIKey != testKey {
			t.Errorf("request %s %s carried key %q", r.Method, r.Path, r.APIKey)
		}
	}
}

// checkOtherCompletions checks severities (no Arcane call), a failing Arcane
// (an empty list) and an unknown prompt (-32602).
func checkOtherCompletions(t *testing.T, f *harness.FakeArcane, cs *mcp.ClientSession) {
	t.Helper()
	n := len(f.Requests())
	sev := &mcp.CompleteReference{Type: "ref/prompt", Name: "security_report"}
	res, err := completeOver(t, cs, sev, "severity", "critical,h", nil)
	if err != nil || !slices.Equal(res.Completion.Values, []string{"CRITICAL,HIGH"}) {
		t.Errorf("severity = %+v, %v", res, err)
	}
	if len(f.Requests()) != n {
		t.Error("severity reached Arcane")
	}
	// The fake has no environment list: Arcane's 404 is an empty list, not
	// an error that would break the client's form.
	prompt := &mcp.CompleteReference{Type: "ref/prompt", Name: "diagnose_container"}
	res, err = completeOver(t, cs, prompt, "environmentId", "", nil)
	if err != nil || res.Completion.Values == nil || len(res.Completion.Values) != 0 {
		t.Errorf("environmentId on a failing Arcane = %+v, %v", res, err)
	}
	_, err = completeOver(t, cs, &mcp.CompleteReference{Type: "ref/prompt", Name: "no_such_prompt"}, "x", "", nil)
	if werr, ok := errors.AsType[*jsonrpc.Error](err); !ok || werr.Code != jsonrpc.CodeInvalidParams {
		t.Errorf("unknown prompt: err = %v, want -32602", err)
	}
}

// TestCompletions_PromptsAndTemplates checks completion/complete over stdio
// on every surface: the capability is advertised; a prompt argument and a
// resource-template variable complete from container.list with the
// operator's key, one Arcane call serving both (the cache); severities
// complete without Arcane; an Arcane failure is an empty list; an unknown
// prompt is -32602; and each fetch leaves an audit record on stderr.
func TestCompletions_PromptsAndTemplates(t *testing.T) {
	f := fake(t)
	for _, surface := range surfacecall.Surfaces {
		t.Run(surface, func(t *testing.T) {
			cfg := config(f)
			cfg.Surface = surface
			rc := connect(t, cfg)
			if rc.Session.InitializeResult().Capabilities.Completions == nil {
				t.Fatal("completions capability not advertised")
			}
			checkContainerCompletions(t, f, rc.Session)
			checkOtherCompletions(t, f, rc.Session)
			logs := waitForStderr(t, rc.Stderr, "action=environment.list outcome=error", 5*time.Second)
			if w := "msg=completion surface=completion tool=completion/complete action=container.list outcome=ok"; !strings.Contains(logs, w) {
				t.Errorf("stderr lacks %q:\n%s", w, logs)
			}
		})
	}
}

// TestCompletions_NotAdvertisedWithoutTargets checks that a server whose
// exclusions leave nothing to complete does not advertise completions.
func TestCompletions_NotAdvertisedWithoutTargets(t *testing.T) {
	f := fake(t)
	cfg := config(f)
	cfg.Exclude = []string{
		"environment.list", "container.list", "project.list", "image.list", "volume.list",
		"swarm_service.list", "project.runtime", "vulnerability.summary",
	}
	s := startRaw(t, t.TempDir(), cfg)
	resp := s.initialize(t, "2025-11-25")
	result, _ := resp["result"].(map[string]any)
	caps, _ := result["capabilities"].(map[string]any)
	if caps == nil {
		t.Fatalf("initialize = %v", resp)
	}
	if _, ok := caps["completions"]; ok {
		t.Errorf("completions advertised with nothing to complete: %v", caps)
	}
	got := s.call(t, 2, "completion/complete", `{"ref":{"type":"ref/prompt","name":"cleanup_disk"},"argument":{"name":"environmentId","value":""}}`)
	rpcErr, _ := got["error"].(map[string]any)
	if rpcErr == nil || rpcErr["code"] != float64(jsonrpc.CodeMethodNotFound) {
		t.Errorf("completion/complete = %v, want method not found", got)
	}
}
