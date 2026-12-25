// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package image_test

import (
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools/image"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// spec returns the image action id from the domain's own declarations.
func spec(t *testing.T, id string) toolutil.ActionSpec {
	t.Helper()
	for _, s := range image.Specs() {
		if s.ID == id {
			return s
		}
	}
	t.Fatalf("%s missing", id)
	return toolutil.ActionSpec{}
}

// d47 reports the first rune of s outside served text (printable ASCII, no
// semicolon), or "" when there is none.
func d47(s string) string {
	for _, r := range s {
		if r < 0x20 || r > 0x7e || r == ';' {
			return string(r)
		}
	}
	return ""
}

// TestUsage_V321Notes holds the usage notes to what Arcane v3.2.1 does for
// images: the login order of pulls (#5080), the config fields image.get
// returns, the list filters, the attestation sources, the oldest-first
// default of image.patches and the permission of image.patch_targets.
func TestUsage_V321Notes(t *testing.T) {
	cases := []struct{ id, want string }{
		{image.ActionPull, "then anonymous"},
		{image.ActionPull, "the first rejection is reported"},
		{image.ActionPull, "dockerImagePullTimeout"},
		{image.ActionGet, "no entrypoint or labels"},
		{image.ActionGet, "work through agent and edge environments"},
		{image.ActionList, "hardened keeps Docker Hardened Images"},
		{image.ActionList, "label keeps images"},
		{image.ActionCounts, "hardenedEndOfLife"},
		{image.ActionAttestations, "source daemon"},
		{image.ActionAttestations, "without a repo digest (built or loaded, never pushed) yields an empty list"},
		{image.ActionPatches, "oldest first unless order=desc"},
		{image.ActionPatches, "activityHistoryRetentionDays"},
		{image.ActionPatchTargets, "vulnerabilities:list"},
		{image.ActionPatch, "imagePatchAllPlatforms"},
		{image.ActionBuildList, "buildHistoryRetentionDays"},
		{image.ActionDelete, "imageOperationTimeout"},
		{image.ActionAttestations, "a full image ID (sha256:... or 64 hex digits) that is not local gives 404"},
		{image.ActionSearch, "automated is always false"},
		{image.ActionPrune, "no container uses, not even a stopped one"},
		{image.ActionPrune, "Since Arcane v3.5.0 the images go one by one: Arcane's own helper images (volume tools, backups) are kept"},
		{image.ActionPrune, "ends the call with an error although the images before it are gone"},
		{image.ActionPrune, "classic image store the base of an image that stays is not removed either, but with two or more tags it loses them all and is left untagged"},
	}
	for _, c := range cases {
		u := spec(t, c.id).Usage
		if !strings.Contains(u, c.want) {
			t.Errorf("%s usage lacks %q: %s", c.id, c.want, u)
		}
		if bad := d47(u); bad != "" {
			t.Errorf("%s usage has %q, outside D47 text", c.id, bad)
		}
	}
}

// TestUsage_NoRemoteSlash403: since Arcane v3 (#4807) a reference with a
// slash reaches an agent or edge environment, so no usage keeps the old
// advice to pass an image ID there.
func TestUsage_NoRemoteSlash403(t *testing.T) {
	for _, s := range image.Specs() {
		if strings.Contains(s.Usage, "answers 403 to a reference") {
			t.Errorf("%s still says Arcane answers 403 to a reference with a slash", s.ID)
		}
	}
}

// TestParamNotes_V321 holds the parameter notes v3.2.1 changed or added.
func TestParamNotes_V321(t *testing.T) {
	cases := []struct{ id, param, want string }{
		{image.ActionPull, "credentials", "Every enabled entry"},
		{image.ActionPull, "auth.url", "only orders the matching entries"},
		{image.ActionList, "updates", "never checked included"},
		{image.ActionList, "hardened", "ending_soon"},
		{image.ActionList, "label", "key=value"},
		{image.ActionPatches, "order", "oldest run first"},
		{image.ActionPatches, "status", "patching, completed or failed"},
		// What until compares depends on Docker's image store and API
		// version (image/service.go PruneImages at Arcane v3.5.0).
		{image.ActionPrune, "body.until", "classic image store compares the date the image was built, so an old image pulled a moment ago goes too"},
		{image.ActionPrune, "body.until", "containerd store compares when each tag was stored on the host"},
		{image.ActionPrune, "body.until", "API older than 1.44"},
	}
	for _, c := range cases {
		note := spec(t, c.id).ParamNotes[c.param].Description
		if !strings.Contains(note, c.want) {
			t.Errorf("%s %s note lacks %q: %s", c.id, c.param, c.want, note)
		}
		if bad := d47(note); bad != "" {
			t.Errorf("%s %s note has %q, outside D47 text", c.id, c.param, bad)
		}
	}
}

// TestDestructive_ImageActions: removing images asks for confirm, nothing
// else of the domain does.
func TestDestructive_ImageActions(t *testing.T) {
	destructive := map[string]bool{image.ActionDelete: true, image.ActionPrune: true}
	for _, s := range image.Specs() {
		if got := s.Destructive && s.DestructiveFor(map[string]any{}); got != destructive[s.ID] {
			t.Errorf("%s destructive = %v, want %v", s.ID, got, destructive[s.ID])
		}
	}
}

// TestConfirmNotes: image.delete names what force adds only when force is
// set, image.prune always says that tagged images go too.
func TestConfirmNotes(t *testing.T) {
	del := spec(t, image.ActionDelete)
	for _, c := range []struct {
		args map[string]any
		want bool
	}{
		{map[string]any{"imageId": "nginx:1", "force": true}, true},
		{map[string]any{"imageId": "nginx:1", "force": false}, false},
		{map[string]any{"imageId": "nginx:1"}, false},
	} {
		note := del.ConfirmNoteFor(c.args)
		if got := strings.Contains(note, "every tag"); got != c.want {
			t.Errorf("image.delete ConfirmNoteFor(%v) = %q, want the note: %v", c.args, note, c.want)
		}
		if bad := d47(note); bad != "" {
			t.Errorf("image.delete note has %q, outside D47 text", bad)
		}
	}
	prune := spec(t, image.ActionPrune)
	for _, args := range []map[string]any{{}, {"dangling": true}} {
		note := prune.ConfirmNoteFor(args)
		if !strings.Contains(note, "tagged ones included") || !strings.Contains(note, "body.filters.dangling=true") ||
			!strings.Contains(note, "olderThan, only those older than body.until, and one pulled a moment ago can count as old") || d47(note) != "" {
			t.Errorf("image.prune ConfirmNoteFor(%v) = %q", args, note)
		}
	}
}
