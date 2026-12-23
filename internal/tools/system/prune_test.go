// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package system_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/system"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// catalogSpec returns id as the catalog builds it, with its operation, so
// the generic executor behind a handler can run.
func catalogSpec(t *testing.T, id string) *toolutil.ActionSpec {
	t.Helper()
	cat, err := tools.BuildCatalog(actioncatalog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	spec, ok := cat.Lookup(id)
	if !ok {
		t.Fatalf("%s missing", id)
	}
	return spec
}

// TestPruneAll_RefusesModesArcaneMisreads: Arcane v3.2.1 takes each prune
// mode as free text (types/system.go PruneContainerMode and its siblings
// have no enum), prunes named volumes for any volumes mode but anonymous
// (prune/service.go volumePrunable), runs the default prune for an unknown
// containers, networks or buildCache mode, and fails olderThan without
// until only in the activity. Each such call is refused before Arcane is
// called, naming the first faulty option in a fixed order.
func TestPruneAll_RefusesModesArcaneMisreads(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		t.Errorf("Arcane was called: %s %s", r.Method, r.URL)
	}))
	defer srv.Close()
	c, _ := arcane.New(arcane.Options{BaseURL: srv.URL, APIKey: "k"})
	spec := catalogSpec(t, system.ActionPruneAll)
	tests := []struct {
		name string
		args map[string]any
		want string
	}{
		{"unknown volumes mode", map[string]any{"volumes": map[string]any{"mode": "named"}}, `volumes.mode "named" is not a mode Arcane knows: use one of none, anonymous, all, spelled exactly`},
		{"case of olderThan", map[string]any{"containers": map[string]any{"mode": "olderthan", "until": "24h"}}, `containers.mode "olderthan"`},
		{"no mode", map[string]any{"networks": map[string]any{}}, `networks.mode ""`},
		{"unknown buildCache mode", map[string]any{"buildCache": map[string]any{"mode": "dangling"}}, "use one of none, unused, all, olderThan"},
		{"olderThan without until", map[string]any{"images": map[string]any{"mode": "olderThan"}}, "images.mode olderThan needs until"},
		{"olderThan with a blank until", map[string]any{"networks": map[string]any{"mode": "olderThan", "until": "  "}}, "networks.mode olderThan needs until"},
		{"not an object", map[string]any{"buildCache": "unused"}, "buildCache must be an object with mode"},
		{"first fault in order", map[string]any{"buildCache": map[string]any{"mode": "x"}, "images": map[string]any{"mode": "y"}, "containers": map[string]any{"mode": "stopped"}}, `images.mode "y"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := spec.Run(context.Background(), &toolutil.Deps{Client: c, EnvironmentID: "0"}, tt.args)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want %q", err, tt.want)
			}
		})
	}
}

// TestPruneAll_SendsKnownModes: every mode Arcane knows reaches it as
// written, an option left null is skipped by the check, and the result is
// Arcane's answer with the prune's activityId.
func TestPruneAll_SendsKnownModes(t *testing.T) {
	tests := []struct {
		name string
		args map[string]any
		want map[string]any
	}{
		{
			"every type",
			map[string]any{
				"containers": map[string]any{"mode": "olderThan", "until": "24h"},
				"images":     map[string]any{"mode": "all"},
				"volumes":    map[string]any{"mode": "anonymous"},
				"networks":   map[string]any{"mode": "unused"},
				"buildCache": map[string]any{"mode": "olderThan", "until": "72h"},
			},
			map[string]any{
				"containers": map[string]any{"mode": "olderThan", "until": "24h"},
				"images":     map[string]any{"mode": "all"},
				"volumes":    map[string]any{"mode": "anonymous"},
				"networks":   map[string]any{"mode": "unused"},
				"buildCache": map[string]any{"mode": "olderThan", "until": "72h"},
			},
		},
		{
			"none and a stopped mode without until",
			map[string]any{"containers": map[string]any{"mode": "stopped"}, "volumes": map[string]any{"mode": "none"}, "images": map[string]any{"mode": "dangling", "until": "1h"}},
			map[string]any{"containers": map[string]any{"mode": "stopped"}, "volumes": map[string]any{"mode": "none"}, "images": map[string]any{"mode": "dangling", "until": "1h"}},
		},
		// Arcane reads a null option as left out (types/system.go decodePrune*Options).
		{"null option", map[string]any{"networks": nil, "buildCache": map[string]any{"mode": "all"}}, map[string]any{"networks": nil, "buildCache": map[string]any{"mode": "all"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				raw, _ := io.ReadAll(r.Body)
				var body map[string]any
				_ = json.Unmarshal(raw, &body)
				if r.Method != http.MethodPost || r.URL.Path != "/api/agents/0/system/prune" || !reflect.DeepEqual(body, tt.want) {
					t.Errorf("request = %s %s %s", r.Method, r.URL.Path, raw)
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"success":true,"data":{"activityId":"a1","success":true,"spaceReclaimed":0}}`)
			}))
			defer srv.Close()
			c, _ := arcane.New(arcane.Options{BaseURL: srv.URL, APIKey: "k"})
			res, err := catalogSpec(t, system.ActionPruneAll).Run(context.Background(), &toolutil.Deps{Client: c, EnvironmentID: "0"}, tt.args)
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
			got, err := json.Marshal(res.Data)
			if err != nil || !strings.Contains(string(got), `"activityId":"a1"`) {
				t.Fatalf("data = %s (%v)", got, err)
			}
		})
	}
}
