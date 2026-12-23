// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// probe_test.go asks each configured provider whether it accepts the request
// this harness builds, before a run spends a budget finding out. It needs no
// Arcane: the tool list comes from an in-process server whose client points
// nowhere, because listing tools calls nothing.
//
// It is paid and opt-in: MODELEVAL_PROBE=yes sends one request per model
// (the dynamic surface's tools and a one-line prompt), MODELEVAL_PROBE=full
// also feeds a tool result back, which is the turn where an adapter's
// translation of tool results is first exercised. The report goes to
// dist/modeleval/probe.json.

package modeleval

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/modelcorpus"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
	"github.com/jmrplens/arcane-mcp/v3/test/modeleval/provider"
)

// SettingProbe turns the probe on.
const SettingProbe = "MODELEVAL_PROBE"

const probePrompt = "Which containers are on this Docker host right now?"

type probeResult struct {
	Spec       string         `json:"spec"`
	FirstTurn  string         `json:"firstTurn"`
	ToolCall   string         `json:"toolCall,omitempty"`
	SecondTurn string         `json:"secondTurn"`
	Usage      provider.Usage `json:"usage"`
	Detail     string         `json:"detail,omitempty"`
}

func TestProviderContract(t *testing.T) {
	mode := strings.ToLower(strings.TrimSpace(os.Getenv(SettingProbe)))
	switch mode {
	case "":
		t.Skipf("%s is not set: the probe spends money, so it runs only when asked (%s=yes for one request per model, full for two)", SettingProbe, SettingProbe)
	case "yes", "full":
	default:
		t.Fatalf("%s=%q is not yes or full", SettingProbe, mode)
	}
	specs, err := provider.ParseSpecs(os.Getenv(SettingModels))
	if err != nil {
		t.Fatal(err)
	}
	cat, err := tools.BuildCatalog(actioncatalog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	client, err := arcane.New(arcane.Options{BaseURL: "http://127.0.0.1:1", APIKey: "probe-lists-tools-only"})
	if err != nil {
		t.Fatal(err)
	}
	sess, err := openSession(t.Context(), "dynamic", cat, &toolutil.Deps{Client: client, EnvironmentID: "0"})
	if err != nil {
		t.Fatal(err)
	}
	defer sess.close()
	contract, _ := modelcorpus.Contract(modelcorpus.SurfaceDynamic)

	var results []probeResult
	for _, spec := range specs {
		t.Run(spec.Raw, func(t *testing.T) {
			res := probeResult{Spec: spec.Raw, FirstTurn: "not asked", SecondTurn: "not asked"}
			defer func() { results = append(results, res) }()
			key, base := credentials(os.Getenv, spec)
			adapter, newErr := provider.New(provider.Config{Spec: spec, APIKey: key, BaseURL: base})
			if newErr != nil {
				t.Skipf("%s cannot be built: %v", spec.Raw, newErr)
			}
			msgs := []provider.Message{{Role: provider.RoleUser, Text: probePrompt}}
			first, newErr := adapter.Call(t.Context(), provider.Request{
				Tools: sess.tools, System: contract, Messages: msgs,
				Replay: provider.Replay{Case: "R-01", Surface: "dynamic", Facts: commonFacts("probe")},
			})
			res.Usage = first.Usage
			if newErr != nil {
				res.FirstTurn, res.Detail = "refused", first.Detail
				t.Errorf("the first turn was refused: %v", newErr)
				return
			}
			res.FirstTurn = "accepted"
			if len(first.Calls) == 0 {
				res.Detail = "no tool call came back: " + modelTextHead(first.Text)
				t.Logf("%s answered in text: %s", spec.Raw, res.Detail)
				return
			}
			res.ToolCall = first.Calls[0].Name + " " + string(first.Calls[0].Arguments)
			if mode != "full" {
				return
			}
			msgs = append(msgs,
				provider.Message{Role: provider.RoleAssistant, Text: first.Text, Calls: first.Calls, Echo: first.Echo},
				provider.Message{Role: provider.RoleTool, Results: []provider.ToolResult{{
					CallID: first.Calls[0].ID, Name: first.Calls[0].Name, Content: "Found 0 action(s); the host has no containers.",
				}}})
			second, newErr := adapter.Call(t.Context(), provider.Request{
				Tools: sess.tools, System: contract, Messages: msgs,
				Replay: provider.Replay{Case: "R-01", Surface: "dynamic", Facts: commonFacts("probe")},
			})
			if newErr != nil {
				res.SecondTurn, res.Detail = "refused", second.Detail
				t.Errorf("the second turn was refused: %v", newErr)
				return
			}
			res.SecondTurn = "accepted"
		})
	}
	report, err := json.MarshalIndent(map[string]any{"runOn": time.Now().UTC().Format(time.DateOnly), "mode": mode, "results": results}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(repoRoot(t), "dist", "modeleval", "probe.json")
	if err = os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, append(report, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Logf("wrote %s", path)
}

func modelTextHead(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 200 {
		return s[:200] + "…"
	}
	return s
}
