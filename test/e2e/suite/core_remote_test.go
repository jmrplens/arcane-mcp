// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"strings"
	"testing"
	"time"
)

// TestCore_RemoteEnvironments runs a cross-section of the core actions
// through the direct agent, the edge tunnel and the Swarm agent, where
// Arcane proxies REST, downloads, multipart uploads and WebSockets.
func TestCore_RemoteEnvironments(t *testing.T) {
	for _, env := range []Env{Agent, Edge, Swarm} {
		t.Run(env.Role, func(t *testing.T) {
			EachSurfaceWith(t, Options{Env: env}, func(t *T) {
				pullTestImage(t)
				id, name := coreHelper(t, "remote-"+env.Role, nil)
				t.Must("container.lifecycle", map[string]any{"action": "start", "containerId": id})
				coreWaitState(t, id, "running")

				if c := t.Must("container.counts", nil); coreNum(c, "runningContainers") < 1 {
					t.Fatalf("container.counts = %v", c)
				}
				all := t.Must("container.stats_all", map[string]any{"seconds": 20})
				samples, _ := all["sample"].(map[string]any)["samples"].(map[string]any)
				if _, ok := samples[id]; !ok {
					t.Fatalf("container.stats_all has no sample for %s: %s", name, coreJSON(all))
				}
				// A container that has printed nothing yet downloads an empty
				// log, which has no content at all.
				t.Eventually(30*time.Second, "logs_download to contain the first line", func() bool {
					dl := t.Must("container.logs_download", map[string]any{"containerId": id})
					return strings.Contains(Str(dl, "content"), "ready-"+name)
				})
				if ic := t.Must("image.counts", nil); coreNum(ic, "totalImages") < 1 {
					t.Fatalf("image.counts = %v", ic)
				}
				t.Must("network.counts", nil)
				// The Docker ping (a HEAD) through the environment proxy.
				if h := t.Must("system.health", nil); Str(h, "status") != "ok" {
					t.Fatalf("system.health = %v", h)
				}
				t.Must("port.list", nil)

				// Volume workspace through the proxy (multipart PUT).
				vol := t.Name("rvol-" + env.Role)
				t.Must("volume.create", map[string]any{"name": vol, "labels": map[string]any{"arcane-mcp-e2e": runID}})
				t.Cleanup("volume.delete", map[string]any{"volumeName": vol, "force": true})
				// Arcane v3.2.1 takes no file tree revision: fileChanges only.
				manifest := coreEncode(t, map[string]any{
					"fileChanges": []any{map[string]any{"operation": "create_file", "relativePath": "r.txt", "uploadIndex": 0}},
				})
				t.MustConfirm("volume.workspace_update", map[string]any{
					"volumeName": vol, "manifest": string(manifest),
					"files": []any{map[string]any{"filename": "r.txt", "content": env.Role}},
				})
				if got := Str(t.Must("volume.workspace_file_get", map[string]any{"volumeName": vol, "relativePath": "r.txt"}), "content"); got != env.Role {
					t.Fatalf("volume.workspace_file_get through %s = %q", env.Role, got)
				}
				if ws := volEntries(t, t.Must("volume.workspace_get", map[string]any{"volumeName": vol})); ws["r.txt"] == nil {
					t.Fatalf("volume.workspace_get through %s does not list r.txt: %v", env.Role, ws)
				}
			})
		})
	}
}
