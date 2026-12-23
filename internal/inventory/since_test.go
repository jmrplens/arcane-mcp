// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package inventory_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/api"
	"github.com/jmrplens/arcane-mcp/v3/internal/inventory"
)

const okSince = `
floor: v2.10.0
routes:
  list-containers: v2.10.0
  delete-container: v2.12.0
  list-images: v2.10.0
  ws-logs: v2.10.0
  ws-logs-post: v2.15.1
  swarm-ws: v2.16.1
`

func miniInventory(t *testing.T) *inventory.Inventory {
	t.Helper()
	inv, err := inventory.LoadFrom(miniSpecParsed(t), []byte(okActions), []byte(okExtra), []byte(okAllow))
	if err != nil {
		t.Fatalf("LoadFrom: %v", err)
	}
	return inv
}

func TestAttachSince_SinceOf(t *testing.T) {
	inv := miniInventory(t)
	if got := inv.SinceOf("delete-container"); got != "" {
		t.Fatalf("SinceOf without since.yaml = %q", got)
	}
	if err := inv.AttachSince([]byte(okSince), "v2.17.1"); err != nil {
		t.Fatalf("AttachSince: %v", err)
	}
	tests := []struct {
		ids  []string
		want string
	}{
		{[]string{"list-containers"}, ""},
		{[]string{"delete-container"}, "v2.12.0"},
		{[]string{"ws-logs", "ws-logs-post"}, "v2.15.1"},
		{[]string{"ws-logs-post", "swarm-ws"}, "v2.16.1"},
		{[]string{"swarm-ws", "ws-logs-post"}, "v2.16.1"},
		{[]string{"no-such-route"}, ""},
	}
	for _, tt := range tests {
		if got := inv.SinceOf(tt.ids...); got != tt.want {
			t.Errorf("SinceOf(%v) = %q, want %q", tt.ids, got, tt.want)
		}
	}
}

func TestAttachSince_Refusals(t *testing.T) {
	tests := []struct {
		name, data, vendored, want string
	}{
		{"missing entry", strings.Replace(okSince, "  list-images: v2.10.0\n", "", 1), "v2.17.1", `no entry for "list-images"`},
		{"entry for an allowlisted route", okSince + "  tunnel: v2.10.0\n", "v2.17.1", `names "tunnel", which is no operation or implemented extra route`},
		{"not a release", strings.Replace(okSince, "v2.12.0", "next", 1), "v2.17.1", `"delete-container" = "next" is not a release`},
		{"a prerelease", strings.Replace(okSince, "v2.12.0", "v2.12.0-rc.1", 1), "v2.17.1", "is not a release"},
		{"older than the floor", strings.Replace(okSince, "v2.12.0", "v2.9.0", 1), "v2.17.1", "older than the floor v2.10.0"},
		{"newer than the vendored release", okSince, "v2.16.0", `"swarm-ws" = v2.16.1 is newer than the vendored release v2.16.0`},
		{"bad floor", strings.Replace(okSince, "floor: v2.10.0", "floor: someday", 1), "v2.17.1", `floor "someday" is not a release`},
		{"not YAML", "routes: [", "v2.17.1", "since.yaml"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := miniInventory(t).AttachSince([]byte(tt.data), tt.vendored)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("AttachSince = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestSince_SyncKeepsAddsAndDrops(t *testing.T) {
	inv := miniInventory(t)
	s, err := inventory.ParseSince([]byte("floor: v2.10.0\nroutes:\n  list-containers: v2.11.0\n  gone-op: v2.12.0\n"))
	if err != nil {
		t.Fatal(err)
	}
	added, removed := s.Sync(inventory.SinceRoutes(inv.Spec, inv.Extra, inv.Allow), "v2.17.1")
	wantAdded := []string{"delete-container", "list-images", "swarm-ws", "ws-logs", "ws-logs-post"}
	if !reflect.DeepEqual(added, wantAdded) || !reflect.DeepEqual(removed, []string{"gone-op"}) {
		t.Fatalf("added=%v removed=%v", added, removed)
	}
	if s.Routes["list-containers"] != "v2.11.0" || s.Routes["ws-logs"] != "v2.17.1" {
		t.Fatalf("routes = %v", s.Routes)
	}
	// What Marshal writes reads back the same, and a second sync changes
	// nothing.
	again, err := inventory.ParseSince(s.Marshal())
	if err != nil || !reflect.DeepEqual(again.Routes, s.Routes) || again.Floor != "v2.10.0" {
		t.Fatalf("round trip: %v %+v", err, again)
	}
	if a, r := again.Sync(inventory.SinceRoutes(inv.Spec, inv.Extra, inv.Allow), "v2.18.0"); len(a)+len(r) != 0 {
		t.Fatalf("second sync: %v %v", a, r)
	}
	out := string(s.Marshal())
	floorAt, laterAt := strings.Index(out, "# --- at or before the floor (0) ---"), strings.Index(out, "# --- v2.11.0 ---")
	if floorAt < 0 || laterAt < floorAt || strings.Index(out, "# --- v2.17.1 ---") < laterAt {
		t.Fatalf("Marshal layout:\n%s", out)
	}
}

// api/since.yaml covers the vendored catalog exactly: Load checks it, and
// every operation and implemented extra route has an entry, nothing else.
func TestEmbeddedSince_CoversTheCatalog(t *testing.T) {
	inv, err := inventory.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	want := inventory.SinceRoutes(inv.Spec, inv.Extra, inv.Allow)
	if len(inv.Since.Routes) != len(want) {
		t.Fatalf("since.yaml has %d entries for %d routes", len(inv.Since.Routes), len(want))
	}
	for id := range want {
		if _, ok := inv.Since.Routes[id]; !ok {
			t.Errorf("no entry for %s", id)
		}
	}
	// The history starts over at v3.0.0 (D49): every route is at the floor.
	if inv.Since.Floor != "v3.0.0" || inv.SinceOf("get-podman-status") != "" || inv.SinceOf("list-containers") != "" {
		t.Fatalf("floor %s, podman status %q", inv.Since.Floor, inv.SinceOf("get-podman-status"))
	}
	if strings.TrimSpace(api.ArcaneVersion) == "" {
		t.Fatal("no ARCANE_VERSION")
	}
}

// TestSince_Marshal_IDOrder writes the entries of one release by ID, at the
// floor and after it, so a rewrite of since.yaml is stable byte for byte.
func TestSince_Marshal_IDOrder(t *testing.T) {
	s, err := inventory.ParseSince([]byte("floor: v2.10.0\nroutes:\n  b-op: v2.10.0\n  a-op: v2.10.0\n  d-op: v2.17.0\n  c-op: v2.17.0\n"))
	if err != nil {
		t.Fatal(err)
	}
	out := string(s.Marshal())
	a, b, c, d := strings.Index(out, "  a-op:"), strings.Index(out, "  b-op:"), strings.Index(out, "  c-op:"), strings.Index(out, "  d-op:")
	if a < 0 || a > b || b > c || c > d {
		t.Fatalf("Marshal order:\n%s", out)
	}
}
