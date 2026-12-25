// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/inventory"
)

// namedTable renders a table with two uploads by kind, a lifecycle by
// action, and three notes, two of them the same.
func namedTable(t *testing.T, change func(*inventory.Permissions, *inventory.PermissionNotes)) (string, error) {
	t.Helper()
	byKind := func(values map[string][]string) inventory.ActionAccess {
		return inventory.ActionAccess{Access: inventory.AccessPermission, Argument: "kind", Values: values}
	}
	p := &inventory.Permissions{
		Arcane: "v3.5.0",
		Vocabulary: map[string]inventory.PermissionInfo{
			"build-workspaces:create": {Scope: inventory.ScopeEnvironment},
			"images:upload":           {Scope: inventory.ScopeEnvironment},
		},
		Actions: map[string]inventory.ActionAccess{
			"upload.chunk": byKind(map[string][]string{"build-workspace": {"build-workspaces:create"}, "image": {"images:upload"}}),
			"upload.start": byKind(map[string][]string{"build-workspace": {"build-workspaces:create"}, "tar-gz": {"images:upload"}}),
			"upload.stop": {
				Access: inventory.AccessPermission, Argument: "mode", Global: []string{"images:upload"},
				Values: map[string][]string{"build-workspace": {"images:upload"}},
			},
		},
	}
	notes := &inventory.PermissionNotes{Notes: []inventory.PermissionNote{
		{Action: "upload.stop", Note: "Checked twice."},
		{Action: "upload.start", Note: "Checked in the handler."},
		{Action: "upload.chunk-put", Note: "Checked twice."},
	}}
	if change != nil {
		change(p, notes)
	}
	src, err := renderTable(p, notes)
	return string(src), err
}

// What several entries say is written once, as a constant: every
// permission, and the argument values and the notes that more than one
// action has. A value is one only with its argument, and what one action
// alone says stays in its entry.
func TestRenderTable_NamesWhatEntriesShare(t *testing.T) {
	table, err := namedTable(t, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"\tpermBuildWorkspacesCreate = \"build-workspaces:create\"\n",
		"\tpermImagesUpload          = \"images:upload\"\n",
		"\targKindBuildWorkspace = \"build-workspace\"\n",
		"\tnoteUploadChunkPut = \"Checked twice.\"\n",
		`{Value: argKindBuildWorkspace, Permissions: []string{permBuildWorkspacesCreate}}, {Value: "image", Permissions: []string{permImagesUpload}}`,
		`{Value: argKindBuildWorkspace, Permissions: []string{permBuildWorkspacesCreate}}, {Value: "tar-gz",`,
		`Argument: "mode", Values: []accessValue{{Value: "build-workspace", Permissions: []string{permImagesUpload}}}, Global: []string{permImagesUpload}}`,
		`{Action: "upload.chunk-put", Note: noteUploadChunkPut}`,
		`{Action: "upload.start", Note: "Checked in the handler."}`,
		`{Action: "upload.stop", Note: noteUploadChunkPut}`,
	} {
		if !strings.Contains(table, want) {
			t.Errorf("no %s in\n%s", want, table)
		}
	}
	if n := strings.Count(table, "const ("); n != 3 {
		t.Errorf("%d const blocks, want 3 (permissions, values, notes)", n)
	}
}

// A block without constants is not written.
func TestRenderTable_NothingShared_NoConstBlock(t *testing.T) {
	src, err := renderTable(&inventory.Permissions{}, &inventory.PermissionNotes{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(src), "const (") {
		t.Errorf("a const block of nothing:\n%s", src)
	}
}

// Two texts that would get one name are refused, whatever they are: the
// table would not compile, or would say one for the other.
func TestRenderTable_OneNameForTwoTexts_Refused(t *testing.T) {
	cases := map[string]struct {
		change func(*inventory.Permissions, *inventory.PermissionNotes)
		want   string
	}{
		"permissions": {
			func(p *inventory.Permissions, _ *inventory.PermissionNotes) {
				p.Vocabulary["images-upload"] = inventory.PermissionInfo{}
			},
			`"images-upload" and "images:upload" would both be the constant permImagesUpload`,
		},
		"argument values": {
			func(p *inventory.Permissions, _ *inventory.PermissionNotes) {
				for _, id := range []string{"upload.chunk", "upload.start"} {
					p.Actions[id].Values["build_workspace"] = []string{"images:upload"}
				}
			},
			`"build-workspace" and "build_workspace" would both be the constant argKindBuildWorkspace`,
		},
		"notes": {
			func(_ *inventory.Permissions, n *inventory.PermissionNotes) {
				n.Notes = append(n.Notes,
					inventory.PermissionNote{Action: "upload.chunk.put", Note: "Another."},
					inventory.PermissionNote{Action: "upload.zip", Note: "Another."})
			},
			`"Checked twice." and "Another." would both be the constant noteUploadChunkPut`,
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if table, err := namedTable(t, c.change); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("err = %v\nwant %q\n%s", err, c.want, table)
			}
		})
	}
}

func TestCamel(t *testing.T) {
	for in, want := range map[string]string{
		"":                             "",
		"swarm:join":                   "SwarmJoin",
		"system-backups:recovery-key":  "SystemBackupsRecoveryKey",
		"azAZ09_a/Z.9{x`y@w[v:u;t|s~r": "AzAZ09AZ9XYWVUTSR",
	} {
		if got := camel(in); got != want {
			t.Errorf("camel(%q) = %q, want %q", in, got, want)
		}
	}
}
