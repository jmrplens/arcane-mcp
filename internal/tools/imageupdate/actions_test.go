// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package imageupdate_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools/imageupdate"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

func spec(t *testing.T, id string) *toolutil.ActionSpec {
	t.Helper()
	for _, s := range imageupdate.Specs() {
		if s.ID == id {
			return &s
		}
	}
	t.Fatalf("%s not declared", id)
	return nil
}

// Arcane v3 merged image_update.check_batch and image_update.check_all into
// image_update.check_images, whose action (batch or all) selects the old
// behavior. The actions that pointed at the v2 pair now point at the merged
// one and say which action to pass, and no text or related action of the
// domain still names a v2 action, which would send the model to an action
// that is no longer in the catalog.
func TestTexts_V3ActionNames(t *testing.T) {
	tests := []struct {
		id      string
		related []string
		texts   []string
	}{
		{imageupdate.ActionCheckRef, []string{imageupdate.ActionCheckImages}, []string{"image_update.check_images does", "per-call logins image_update.check_images"}},
		{imageupdate.ActionInfoByRefs, []string{imageupdate.ActionCheckImages}, []string{"`image_update.check_images` with action batch"}},
		{imageupdate.ActionSummary, []string{imageupdate.ActionCheckImages}, []string{"image_update.check_images with action all"}},
		{imageupdate.ActionCheckImages, []string{imageupdate.ActionCheckRef, imageupdate.ActionSummary, "updater.run"}, []string{"action all checks every tagged local image", "action batch checks only imageRefs"}},
		{imageupdate.ActionReleaseNotes, []string{imageupdate.ActionCheckRef, "updater.container_update"}, []string{"status says what came back", "refused with 400"}},
	}
	for _, tt := range tests {
		t.Run(tt.id, func(t *testing.T) {
			s := spec(t, tt.id)
			for _, want := range tt.related {
				if !slices.Contains(s.RelatedActions, want) {
					t.Errorf("related actions %v lack %s", s.RelatedActions, want)
				}
			}
			all := strings.Join(texts(*s), " ")
			for _, want := range tt.texts {
				if !strings.Contains(all, want) {
					t.Errorf("texts lack %q: %s", want, all)
				}
			}
		})
	}
	for _, s := range imageupdate.Specs() {
		for _, text := range append(texts(s), s.RelatedActions...) {
			for _, stale := range []string{"image_update.check_batch", "image_update.check_all"} {
				if strings.Contains(text, stale) {
					t.Errorf("%s names the v2 action %s: %s", s.ID, stale, text)
				}
			}
		}
	}
}

// A check by image ID asks for every local tag since Arcane v3.4.1
// (getImageRefsByID, #5473), not for the first one: the usage and the imageId
// help of both twins say so, and check_by_id tells which of the results comes
// back, where the others are and that a failure is an error field when there
// are several.
func TestCheckById_EveryTag(t *testing.T) {
	s := spec(t, imageupdate.ActionCheckById)
	for _, want := range []string{
		"Since Arcane v3.4.1 it checks every local tag of the image, not only the first", "does not name its tag",
		"image_update.info_by_refs with the image's repoTags says which", "With one reference the call fails", "With several the call succeeds, and the message is in error",
	} {
		if !strings.Contains(s.Usage, want) {
			t.Errorf("usage lacks %q: %s", want, s.Usage)
		}
	}
	if steps := strings.Join(s.NextSteps, " "); !strings.Contains(steps, "`image_update.info_by_refs`") {
		t.Errorf("next steps: %s", steps)
	}
	for _, id := range []string{imageupdate.ActionCheckById, imageupdate.ActionCheckByIdRefresh} {
		s = spec(t, id)
		if n := s.ParamNotes["imageId"].Description; !strings.Contains(n, "checks every local tag of the image (only the first one before v3.4.1)") {
			t.Errorf("%s imageId note: %q", id, n)
		}
		if !strings.Contains(s.Usage, "every local tag") {
			t.Errorf("%s usage: %s", id, s.Usage)
		}
		for _, text := range texts(*s) {
			if strings.Contains(text, "first repo tag") || strings.Contains(text, "checks the image's first tag") {
				t.Errorf("%s still says only the first tag is checked: %s", id, text)
			}
		}
	}
}

// image_update.check_images documents its action selector, and its example
// selects batch with the imageRefs batch needs, while the per-call
// credentials carry the four fields Arcane's credential takes.
func TestCheckImages_ActionParamAndExample(t *testing.T) {
	s := spec(t, imageupdate.ActionCheckImages)
	action, ok := s.ParamNotes["action"]
	if !ok {
		t.Fatalf("no note for the action parameter: %v", s.ParamNotes)
	}
	for _, want := range []string{"all checks every image", "batch only the references in imageRefs"} {
		if !strings.Contains(action.Description, want) {
			t.Errorf("action note %q lacks %q", action.Description, want)
		}
	}
	if action.Example != "batch" {
		t.Errorf("action example = %v, want batch", action.Example)
	}
	if got := s.Example["action"]; got != "batch" {
		t.Errorf("example action = %v, want batch", got)
	}
	refs, ok := s.Example["imageRefs"].([]any)
	if !ok || len(refs) == 0 {
		t.Errorf("example imageRefs = %v, want at least one reference", s.Example["imageRefs"])
	}
	creds, ok := s.Example["credentials"].([]any)
	if !ok || len(creds) != 1 {
		t.Fatalf("example credentials = %v, want one entry", s.Example["credentials"])
	}
	cred, ok := creds[0].(map[string]any)
	if !ok {
		t.Fatalf("credential = %T, want an object", creds[0])
	}
	for _, field := range []string{"url", "username", "token", "enabled"} {
		if _, has := cred[field]; !has {
			t.Errorf("example credential lacks %s: %v", field, cred)
		}
	}
	if cred["enabled"] != true {
		t.Errorf("example credential enabled = %v, want true (Arcane ignores a disabled entry)", cred["enabled"])
	}
}

// Every image_update action only reads or stores check results, so none
// asks for confirmation.
func TestDestructive_NoneAsks(t *testing.T) {
	for _, s := range imageupdate.Specs() {
		t.Run(s.ID, func(t *testing.T) {
			if s.DestructiveFor(map[string]any{}) {
				t.Errorf("%s asks for confirmation", s.ID)
			}
			if note := s.ConfirmNoteFor(map[string]any{}); note != "" {
				t.Errorf("%s has a confirmation note %q", s.ID, note)
			}
		})
	}
}

// Served text (D47): printable ASCII and no semicolon in every text the
// overlay writes.
func TestTexts_D47(t *testing.T) {
	for _, s := range imageupdate.Specs() {
		for _, text := range texts(s) {
			for _, r := range text {
				if r < 0x20 || r > 0x7e || r == ';' {
					t.Errorf("%s has %q outside D47 text: %s", s.ID, r, text)
					break
				}
			}
		}
	}
}

func texts(s toolutil.ActionSpec) []string {
	out := append([]string{s.Description, s.Usage, s.NoNextSteps, s.Rendering.Empty}, s.NextSteps...)
	if s.ConfirmNote != nil {
		out = append(out, s.ConfirmNote.Text)
	}
	for _, p := range s.ParamNotes {
		out = append(out, p.Description)
	}
	return out
}
