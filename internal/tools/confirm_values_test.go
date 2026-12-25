// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package tools

import (
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// A confirmation question names at most six arguments, ends the rest in
// "+N more" and cuts a value to 80 characters. These arguments decide what the
// user approves and can be left out or cut, so the confirmation note repeats
// them.
func TestConfirmNotes_RepeatDecisiveArguments(t *testing.T) {
	sum := strings.Repeat("0123456789abcdef", 4)
	// The longest names Arcane takes: 64 characters for a plugin's ID and 128
	// for a command's.
	pluginID := strings.Repeat("a", 64)
	method := "status" + strings.Repeat("-", 107) + "wipe-everything"
	pluginJob := "plugin-" + pluginID + ".wipe-all-volumes"
	route := "/" + strings.Repeat("a", 90) + "/"
	tests := []struct {
		id   string
		args map[string]any
		want string
	}{
		{"plugin.install", map[string]any{"registryUrl": "https://r.example/index.json", "sha256": sum}, `registryUrl: "https://r.example/index.json". sha256: "` + sum + `".`},
		{"plugin.install", map[string]any{"publicRoutes": []any{route}}, `publicRoutes: "` + route + `".`},
		{"plugin.call", map[string]any{"body": map[string]any{}, "method": method, "pluginId": pluginID}, `pluginId: "` + pluginID + `". method: "` + method + `".`},
		{"job.run", map[string]any{"jobId": pluginJob}, `jobId: "` + pluginJob + `".`},
		{"job.run_lifecycle", map[string]any{"jobId": pluginJob, "action": "retry"}, `jobId: "` + pluginJob + `".`},
		{"container.edit", map[string]any{"image": "nginx:1.27"}, `image: "nginx:1.27".`},
		{"git_repository.update", map[string]any{"token": "t", "url": "https://git.example/a.git"}, `url: "https://git.example/a.git".`},
		{"gitops.create", map[string]any{"projectId": "p", "mode": "deploy", "repositoryId": "r", "branch": "main"}, `mode: "deploy". repositoryId: "r". branch: "main".`},
		{"registry.update", map[string]any{"token": "t", "url": "registry.example"}, `url: "registry.example".`},
		{"swarm_stack.deploy", map[string]any{"prune": true}, "prune: true."},
		{"project.update", map[string]any{"removeOverride": true}, "removeOverride: true."},
		{"backup.restore", map[string]any{"selectAll": true}, "selectAll: true."},
		{"volume_backup.restore", map[string]any{"selectAll": true}, "selectAll: true."},
		{
			"variable.provider_update",
			map[string]any{"id": "v", "enabled": false, "allEnvironments": false, "injectIntoContainers": false, "environmentIds": []any{"0"}},
			`id: "v". enabled: false. allEnvironments: false. injectIntoContainers: false. environmentIds: "0".`,
		},
	}
	specs, err := AllSpecs()
	if err != nil {
		t.Fatal(err)
	}
	byID := make(map[string]*toolutil.ActionSpec, len(specs))
	for i := range specs {
		byID[specs[i].ID] = &specs[i]
	}
	for _, tt := range tests {
		t.Run(tt.id, func(t *testing.T) {
			s := byID[tt.id]
			if s == nil {
				t.Fatal("not in the catalog")
			}
			if note := s.ConfirmNoteFor(tt.args); !strings.HasSuffix(note, " "+tt.want) {
				t.Errorf("note %q does not end in %q", note, tt.want)
			}
		})
	}
}
