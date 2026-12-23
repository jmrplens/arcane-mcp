// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package dynamic_test

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/dynamic"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// schemaOfSize is an output schema whose compact JSON is n bytes.
func schemaOfSize(t *testing.T, n int) map[string]any {
	t.Helper()
	pad := n - len(`{"description":""}`)
	s := map[string]any{"description": strings.Repeat("d", pad)}
	if got := len(toJSON(t, s)); got != n {
		t.Fatalf("schemaOfSize(%d) is %d bytes", n, got)
	}
	return s
}

// A match that carries its input schema carries its output schema inline
// when it is at most MaxInlineOutputSchema bytes of compact JSON, else
// outputSchemaUri and a note saying why. An action without an output
// schema carries neither, nor does a match beyond the top five.
func TestFind_OutputSchemaInlineOnlyUpToBound(t *testing.T) {
	limit := dynamic.MaxInlineOutputSchema
	specs := []struct {
		id   string
		size int // 0: no output schema
	}{
		{"a.frob", limit},
		{"b.frob", limit + 1},
		{"c.frob", 0},
		{"d.frob", 40},
		{"e.frob", 3 * limit},
		{"f.frob", 40},
	}
	all := make([]toolutil.ActionSpec, 0, len(specs))
	for _, s := range specs {
		a := act(s.id, "frob", nil)
		if s.size > 0 {
			a.OutputSchema = schemaOfSize(t, s.size)
		}
		all = append(all, a)
	}
	out, err := registryOf(t, all...).Find(dynamic.FindInput{Query: "frob"})
	if err != nil {
		t.Fatalf("Find: %v", err)
	}
	if len(out.Results) != len(specs) {
		t.Fatalf("results = %d", len(out.Results))
	}
	for i, m := range out.Results {
		s := specs[i]
		if m.ID != s.id {
			t.Fatalf("result %d is %s, want %s", i, m.ID, s.id)
		}
		inline := i < 5 && s.size > 0 && s.size <= limit
		pointer := i < 5 && s.size > limit
		if (m.OutputSchema != nil) != inline {
			t.Errorf("%s (%d bytes): outputSchema inline %v, want %v", m.ID, s.size, m.OutputSchema != nil, inline)
		}
		if inline && toJSON(t, m.OutputSchema) != toJSON(t, schemaOfSize(t, s.size)) {
			t.Errorf("%s: outputSchema is not the action's", m.ID)
		}
		wantURI, wantNote := "", ""
		if pointer {
			wantURI = "arcane://tools/" + s.id
			wantNote = fmt.Sprintf("The output schema is %d bytes, more than the %d a match carries inline: read outputSchemaUri for the shape of the result, which the call returns either way.", s.size, limit)
		}
		if m.OutputSchemaURI != wantURI || m.OutputSchemaNote != wantNote {
			t.Errorf("%s (%d bytes): outputSchemaUri %q note %q, want %q %q", m.ID, s.size, m.OutputSchemaURI, m.OutputSchemaNote, wantURI, wantNote)
		}
	}
}

// findSizeQueries is the query set the inline bound was chosen on: realistic
// requests over every large area of the catalog.
var findSizeQueries = []string{
	"list containers", "restart container", "container logs", "container stats", "create container",
	"exec command in container", "pull image", "list images", "image vulnerability scan", "image updates outdated",
	"project compose", "deploy compose project", "project logs", "create volume", "volume backup",
	"list networks", "create network", "gitops sync", "git repository", "swarm service scale",
	"swarm stack deploy", "swarm node", "backup restore", "create user", "assign role to user",
	"update settings", "registry credentials", "template", "podman pod", "environment list",
}

// The output schemas a find result carries cost a bounded share of it:
// over the query set, the largest result with them is at most 20% larger
// than the largest without them (68,230 against 61,748 bytes when the
// bound was chosen: all inline, it was 113,117), and no result gains more
// than five inline schemas at the bound plus their pointers' notes.
func TestFind_OutputSchemasBoundTheWorstCase(t *testing.T) {
	r := registry(t)
	maxWith, maxWithout := 0, 0
	for _, q := range findSizeQueries {
		out, err := r.Find(dynamic.FindInput{Query: q})
		if err != nil {
			t.Fatalf("Find(%q): %v", q, err)
		}
		with := len(toJSON(t, out))
		for i := range out.Results {
			out.Results[i].OutputSchema, out.Results[i].OutputSchemaURI, out.Results[i].OutputSchemaNote = nil, "", ""
		}
		without := len(toJSON(t, out))
		if gain := with - without; gain > 5*(dynamic.MaxInlineOutputSchema+300) {
			t.Errorf("%q: output schemas add %d bytes to %d", q, gain, without)
		}
		maxWith, maxWithout = max(maxWith, with), max(maxWithout, without)
	}
	if maxWith*10 > maxWithout*12 {
		t.Fatalf("the largest find result is %d bytes with output schemas, %d without: more than 20%% larger", maxWith, maxWithout)
	}
	t.Logf("largest find result: %d bytes with output schemas, %d without", maxWith, maxWithout)
}

// find's text block carries the results as the serialized JSON of its
// structuredContent (as MCP asks), compact: one line, the same value, so
// the text is no larger than the structured result plus its sentence.
func TestFindTool_TextIsCompactResultsJSON(t *testing.T) {
	cat, err := tools.BuildCatalog(actioncatalog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	cs := connect(t, cat, &toolutil.Deps{}, toolutil.Policy{})
	for _, q := range []string{"project compose", "list containers"} {
		res, callErr := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: dynamic.FindToolName, Arguments: map[string]any{"query": q}})
		if callErr != nil || res.IsError {
			t.Fatalf("find %q: %v %v", q, callErr, res)
		}
		txt := text(t, res)
		_, rest, ok := strings.Cut(txt, "\n\n```json\n")
		block, tail, ok2 := strings.Cut(rest, "\n```\n")
		if !ok || !ok2 || tail != "" || strings.Contains(block, "\n") {
			t.Fatalf("%q: the text is not a sentence and one line of JSON: %.300q", q, txt)
		}
		var fromText, fromStructured any
		if err = json.Unmarshal([]byte(block), &fromText); err != nil {
			t.Fatal(err)
		}
		structured, _ := res.StructuredContent.(map[string]any)
		if err = json.Unmarshal([]byte(toJSON(t, structured["results"])), &fromStructured); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(fromText, fromStructured) {
			t.Fatalf("%q: the text's JSON is not structuredContent's results", q)
		}
		if size := len(toJSON(t, structured)); len(txt) > size+200 {
			t.Fatalf("%q: text %d bytes, structuredContent %d", q, len(txt), size)
		}
	}
}
