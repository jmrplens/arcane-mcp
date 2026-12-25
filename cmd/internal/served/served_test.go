// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package served

import (
	"context"
	"encoding/json"
	"math"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/prompts"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/wiring"
)

// The listing of each surface is the whole server's: the surface's own tools
// and, on all three, the same resources, templates and prompts.
func TestList_EverySurface(t *testing.T) {
	cat, err := wiring.BuildCatalog(wiring.Options{})
	if err != nil {
		t.Fatal(err)
	}
	for surface, tools := range map[string]int{
		"dynamic": 2, "meta": len(cat.Domains()), "individual": cat.Len(),
	} {
		l, listErr := List(context.Background(), cat, surface)
		if listErr != nil {
			t.Fatal(listErr)
		}
		if len(l.Tools) != tools {
			t.Errorf("%s: %d tools, want %d", surface, len(l.Tools), tools)
		}
		if len(l.Prompts) != len(prompts.Served(cat)) {
			t.Errorf("%s: %d prompts, want %d", surface, len(l.Prompts), len(prompts.Served(cat)))
		}
		uris := map[string]bool{}
		for _, r := range l.Resources {
			uris[r.URI] = true
		}
		for _, r := range l.Templates {
			uris[r.URITemplate] = true
		}
		for _, want := range []string{"arcane://environments", "arcane://tools", "arcane://tools/{id}", "arcane://environment/{environmentId}/containers"} {
			if !uris[want] {
				t.Errorf("%s: %s is not listed", surface, want)
			}
		}
	}
}

func TestList_Failures_NameTheSurface(t *testing.T) {
	cat, err := actioncatalog.Build(nil, actioncatalog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = List(context.Background(), cat, "carrier-pigeon"); err == nil || !strings.HasPrefix(err.Error(), "carrier-pigeon: server: ") {
		t.Errorf("unknown surface: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err = List(ctx, cat, "meta"); err == nil || !strings.HasPrefix(err.Error(), "meta: client: ") {
		t.Errorf("cancelled context: %v", err)
	}
}

// The definitions carry the four fields a model reads, the output schema
// only when there is one, and none of the display data.
func TestModelDefinitions_Fields(t *testing.T) {
	data, err := ModelDefinitions([]*mcp.Tool{
		{Name: "a", Title: "display only", Description: "does a", InputSchema: map[string]any{"type": "object"}, OutputSchema: map[string]any{"type": "object"}},
		{Name: "b", Description: "does b", InputSchema: map[string]any{"type": "object"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	var got []map[string]any
	if err = json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || len(got[0]) != 4 || len(got[1]) != 3 || got[0]["output_schema"] == nil || got[1]["name"] != "b" {
		t.Errorf("definitions: %s", data)
	}
	if _, err = ModelDefinitions([]*mcp.Tool{{Name: "c", InputSchema: func() {}}}); err == nil || !strings.Contains(err.Error(), "encode the tool definitions") {
		t.Errorf("a schema that does not encode: %v", err)
	}
}

// TestEstimateTokens_Calibration holds the estimator to tiktoken's counts on
// three samples (cl100k_base and o200k_base gave the same or nearly: 45, 24
// and 17 tokens), and to the scale of the whole payloads it was calibrated
// on.
func TestEstimateTokens_Calibration(t *testing.T) {
	for _, tc := range []struct {
		text  string
		count int
	}{
		{`{"name":"arcane_container_list","description":"List containers in an environment.","input_schema":{"type":"object","properties":{"environmentId":{"type":"string","description":"Environment ID."},"limit":{"type":"integer"}}}}`, 45},
		{"Restarts the container. Use container.get first to check its state; the restart keeps its configuration, volumes and networks.", 24},
		{"Reinicia el contenedor. Usa container.get antes para comprobar su estado.", 17},
	} {
		got := EstimateTokens(tc.text)
		if math.Abs(float64(got-tc.count))/float64(tc.count) > 0.25 {
			t.Errorf("EstimateTokens(%.30q...) = %d, tiktoken %d", tc.text, got, tc.count)
		}
	}
	if EstimateTokens("") != 0 || EstimateTokens("a") != 1 || EstimateTokens("   ") != 1 {
		t.Errorf("edge cases: %d %d %d", EstimateTokens(""), EstimateTokens("a"), EstimateTokens("   "))
	}
}

// Each kind of piece is priced by its own rule: a whitespace run is one
// token however long, letters cost one per 8, digits (from 0 to 9) one per
// 3, other characters one per 4, all scaled by tokenScale.
func TestEstimateTokens_PieceRules(t *testing.T) {
	for text, want := range map[string]int{
		"        ":         1, // 1 whitespace run
		"abcdefghijklmnop": 2, // 16 letters: 2
		"000000000000":     4, // 12 digits: 4, as letters or symbols it would be 2 or 3
		"999999999999":     4,
		"555555555555":     4,
		"!!!!!!!!!!!!":     3, // 12 symbols: 3
	} {
		if got := EstimateTokens(text); got != want {
			t.Errorf("EstimateTokens(%q) = %d, want %d", text, got, want)
		}
	}
}

// isLetter takes the ASCII letters and nothing next to them.
func TestIsLetter(t *testing.T) {
	for _, b := range []byte("azAZmM") {
		if !isLetter(b) {
			t.Errorf("%q is not a letter", b)
		}
	}
	for _, b := range []byte("`{@[09 _") {
		if isLetter(b) {
			t.Errorf("%q is a letter", b)
		}
	}
}
