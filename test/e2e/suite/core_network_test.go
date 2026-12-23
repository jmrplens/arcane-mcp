// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"strings"
	"testing"
	"time"
)

// TestCore_NetworkLifecycle creates a network, connects a container to it
// (with an alias), checks inspect, list, counts and topology, disconnects it
// and deletes the network.
func TestCore_NetworkLifecycle(t *testing.T) {
	EachSurface(t, func(t *T) {
		netTestImage(t)
		netName := t.Name("net")
		created := t.Must("network.create", map[string]any{
			"name": netName,
			"options": map[string]any{
				"driver": "bridge", "attachable": true,
				"labels": map[string]any{"arcane-mcp-e2e": runID},
			},
		})
		netID := Str(created, "id")
		if netID == "" {
			t.Fatalf("network.create returned no id: %v", created)
		}
		t.Cleanup("network.delete", map[string]any{"networkId": netID})

		ctrID, ctrName := coreHelper(t, "netctr", nil)
		t.Must("container.lifecycle", map[string]any{"action": "start", "containerId": ctrID})

		t.Must("network.container_attachment", map[string]any{
			"action": "connect", "networkId": netID, "containerId": ctrName, "aliases": []any{"core-alias"},
		})
		got := t.Must("network.get", map[string]any{"networkId": netID})
		if Str(got, "name") != netName && !strings.Contains(coreRaw(got), netName) {
			t.Fatalf("network.get name mismatch: %s", coreJSON(got))
		}
		if !strings.Contains(coreRaw(got), ctrID) && !strings.Contains(coreRaw(got), ctrName) {
			t.Fatalf("network.get does not show the connected container %s: %s", ctrName, coreJSON(got))
		}
		inspect := t.Must("container.get", map[string]any{"containerId": ctrID})
		if !strings.Contains(coreRaw(inspect), "core-alias") {
			t.Fatalf("container %s has no alias core-alias on %s: %s", ctrName, netName, coreJSON(inspect))
		}

		list := t.Must("network.list", map[string]any{"search": netName, "limit": 50})
		item := FindItem(Items(list), "name", netName)
		if item == nil {
			t.Fatalf("network.list does not show %s: %s", netName, coreJSON(list))
		}
		counts := t.Must("network.counts", nil)
		if coreNum(counts, "total") < 4 || coreNum(counts, "inuse") < 1 {
			t.Fatalf("network.counts = %v", counts)
		}
		topo := t.Must("network.topology", nil)
		if !strings.Contains(coreRaw(topo["nodes"]), netID) || !strings.Contains(coreRaw(topo["edges"]), netID) {
			t.Fatalf("network.topology lacks %s or its edge: %s", netName, coreJSON(topo))
		}

		t.MustConfirm("network.container_attachment", map[string]any{"action": "disconnect", "networkId": netID, "containerId": ctrName})
		t.Eventually(15*time.Second, "the container to leave "+netName, func() bool {
			return !strings.Contains(coreRaw(t.Must("container.get", map[string]any{"containerId": ctrID})), "core-alias")
		})

		t.MustConfirm("network.delete", map[string]any{"networkId": netID})
		t.MustFail("network.get", map[string]any{"networkId": netID}, false)
	})
}
