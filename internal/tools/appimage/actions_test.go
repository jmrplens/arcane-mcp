// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package appimage_test

import (
	"bytes"
	"encoding/base64"
	"image/png"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools/appimage"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// spec returns the app_image action id from the domain's own declarations.
func spec(t *testing.T, id string) *toolutil.ActionSpec {
	t.Helper()
	for _, s := range appimage.Specs() {
		if s.ID == id {
			return &s
		}
	}
	t.Fatalf("%s not declared", id)
	return nil
}

// d47 reports the first rune of s outside D47 text (printable ASCII, no
// semicolon), or -1.
func d47(s string) rune {
	for _, r := range s {
		if r < 0x20 || r > 0x7e || r == ';' {
			return r
		}
	}
	return -1
}

var (
	uploads = []string{appimage.ActionUploadLogo, appimage.ActionUploadFavicon, appimage.ActionUploadPwaIcon}
	deletes = []string{appimage.ActionDeleteLogo, appimage.ActionDeleteFavicon, appimage.ActionDeletePwaIcon}
	reads   = []string{appimage.ActionGetLogo, appimage.ActionGetFavicon, appimage.ActionGetPwaIcon, appimage.ActionGetDefaultProfile}
)

// TestDestructive_AppImageActions: the three deletes need confirmation on
// every call, because Arcane keeps no copy of the upload they remove
// (appimages/service.go:232-243). The uploads replace an earlier upload,
// which the matching get action reads back before the call (as the
// avatar upload of auth replaces the user's picture), and the reads are
// public reads.
func TestDestructive_AppImageActions(t *testing.T) {
	logo := map[string]any{"variant": "mark"}
	for _, id := range deletes {
		s := spec(t, id)
		if !s.DestructiveFor(logo) || !s.DestructiveFor(map[string]any{}) {
			t.Errorf("%s should be destructive", id)
		}
		if s.ConditionallyDestructive() {
			t.Errorf("%s should be destructive on every call", id)
		}
	}
	for _, id := range append(append([]string{}, uploads...), reads...) {
		if spec(t, id).DestructiveFor(logo) {
			t.Errorf("%s should not be destructive", id)
		}
	}
}

// TestConfirmNotes: each delete says the upload goes for good for every
// user and names the read that keeps a copy, and no other action carries
// a note.
func TestConfirmNotes(t *testing.T) {
	cases := map[string]string{
		appimage.ActionDeleteLogo:    "app_image.get_logo",
		appimage.ActionDeleteFavicon: "app_image.get_favicon",
		appimage.ActionDeletePwaIcon: "app_image.get_pwa_icon",
	}
	for id, read := range cases {
		note := spec(t, id).ConfirmNoteFor(map[string]any{"variant": "full"})
		for _, w := range []string{"deleted for good", "every user of the manager", read, "to keep a copy"} {
			if !strings.Contains(note, w) {
				t.Errorf("%s note lacks %q: %q", id, w, note)
			}
		}
	}
	// The full slot's copy comes only from get_logo with full=true.
	if note := spec(t, appimage.ActionDeleteLogo).ConfirmNoteFor(map[string]any{"variant": "full"}); !strings.Contains(note, "full=true for the full slot") {
		t.Errorf("%s note does not say how to read the full slot: %q", appimage.ActionDeleteLogo, note)
	}
	for _, id := range append(append([]string{}, uploads...), reads...) {
		if s := spec(t, id); s.ConfirmNote != nil {
			t.Errorf("%s has a confirm note: %q", id, s.ConfirmNote.Text)
		}
	}
}

// TestUsage_ArcaneV321 holds the usage notes to what Arcane v3.2.1 does
// (backend/internal/appimages handler.go, service.go, helpers.go and
// module.go, internal/settings/service.go:330-333), away from what the v2
// notes said: global administrators only, a PWA icon without an upper
// size, reads that never serve an upload, and loop described for v2.17.3.
func TestUsage_ArcaneV321(t *testing.T) {
	manager := []string{"whole manager this server talks to", "settings:update permission granted globally", "ARCANE_UI_CONFIGURATION_DISABLED"}
	cases := []struct {
		id   string
		want []string
	}{
		{appimage.ActionUploadLogo, append([]string{"PNG, JPEG, WebP or SVG of at most 2 MB", "the mark upload for full=false and the full upload for full=true, animated or not", "color and loop parameters no longer apply", "replaces any earlier upload", "Image updated successfully", "customLogoHash (mark) or customLogoFullHash (full)"}, manager...)},
		{appimage.ActionDeleteLogo, append([]string{"Arcane keeps no copy", "Image reset successfully", "customLogoHash (mark) or customLogoFullHash (full)"}, manager...)},
		{appimage.ActionUploadFavicon, append([]string{"PNG, SVG or ICO of at most 2 MB (JPEG and WebP are refused)", "with its own content type", "customFaviconHash"}, manager...)},
		{appimage.ActionDeleteFavicon, append([]string{"Arcane keeps no copy", "customFaviconHash"}, manager...)},
		{appimage.ActionUploadPwaIcon, append([]string{"from 512x512 to 4096x4096 pixels", "keeps only as those copies", "400 PWA icon must be a square PNG between 512x512 and 4096x4096 pixels", "400 unsupported image format", "customPwaIconHash"}, manager...)},
		{appimage.ActionDeletePwaIcon, append([]string{"and its resized copies", "Arcane keeps no copy", "customPwaIconHash"}, manager...)},
		{appimage.ActionGetLogo, []string{"makes the animated square icon loop as a loader (only with animated=true and full=false), since Arcane v3.4.0", "uploaded with app_image.upload_logo is served instead, as stored", "color and loop do not apply to it", "and no upload, the square icon"}},
		{appimage.ActionGetFavicon, []string{"contentType image/x-icon", "uploaded with app_image.upload_favicon is served instead with its own type", "and no upload return the development favicon"}},
		{appimage.ActionGetPwaIcon, []string{"400 invalid PWA icon filename", "uploaded with app_image.upload_pwa_icon is served instead, resized to that size"}},
		{appimage.ActionGetDefaultProfile, []string{"No upload action replaces it", "user.avatar"}},
	}
	for _, c := range cases {
		s := spec(t, c.id)
		for _, w := range c.want {
			if !strings.Contains(s.Usage, w) {
				t.Errorf("%s usage lacks %q: %s", c.id, w, s.Usage)
			}
		}
		for _, n := range []string{"global administrators only", "v2.17", "at least 512x512 pixels and at most 2 MB,"} {
			if strings.Contains(s.Usage, n) {
				t.Errorf("%s usage still says %q", c.id, n)
			}
		}
	}
}

// TestParamNotes_ArcaneV321: the file notes say how Arcane detects the
// format and what each refusal reads, and the get_logo notes say an
// upload is served as it is.
func TestParamNotes_ArcaneV321(t *testing.T) {
	cases := []struct {
		id, param string
		want      []string
	}{
		{appimage.ActionUploadLogo, "file", []string{"or an SVG as text in content", "Arcane does not read it", "PNG, JPEG, WebP or SVG (an SVG is an XML document whose root element is svg)", "400 unsupported image format", "400 image must be 2 MB or smaller (413 past 3 MB)", "400 no file uploaded"}},
		{appimage.ActionUploadFavicon, "file", []string{"PNG, SVG or ICO (an SVG", "400 image must be 2 MB or smaller"}},
		{appimage.ActionUploadPwaIcon, "file", []string{"from 512x512 to 4096x4096 pixels", "400 no file uploaded"}},
		{appimage.ActionUploadLogo, "variant", []string{"full=false", "full=true"}},
		{appimage.ActionDeleteLogo, "variant", []string{"The other slot keeps its upload"}},
		{appimage.ActionGetLogo, "loop", []string{"repeat without end", "It works since Arcane v3.4.0", "on older releases"}},
		{appimage.ActionGetLogo, "color", []string{"Ignored for an uploaded logo"}},
		{appimage.ActionGetLogo, "animated", []string{"An uploaded logo is served as it is"}},
		{appimage.ActionGetLogo, "full", []string{"its own upload slot"}},
	}
	for _, c := range cases {
		note := spec(t, c.id).ParamNotes[c.param].Description
		for _, w := range c.want {
			if !strings.Contains(note, w) {
				t.Errorf("%s %s note lacks %q: %s", c.id, c.param, w, note)
			}
		}
	}
}

// TestUploadExamples_RealImage: every upload example sends a PNG Arcane
// takes for its slot, the PWA icon's square of 512 to 4096 pixels
// included (appimages/helpers.go:49-51), not the bare PNG signature.
func TestUploadExamples_RealImage(t *testing.T) {
	for _, id := range uploads {
		file, _ := spec(t, id).Example["file"].(map[string]any)
		b64, _ := file["contentBase64"].(string)
		data, err := base64.StdEncoding.DecodeString(b64)
		if err != nil {
			t.Fatalf("%s example: %v", id, err)
		}
		cfg, err := png.DecodeConfig(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("%s example is not a PNG: %v", id, err)
		}
		if cfg.Width != cfg.Height || cfg.Width < 512 || cfg.Width > 4096 {
			t.Errorf("%s example is %dx%d", id, cfg.Width, cfg.Height)
		}
		if _, err = png.Decode(bytes.NewReader(data)); err != nil {
			t.Errorf("%s example does not decode: %v", id, err)
		}
	}
}

// TestServedText_D47: every text this overlay serves is printable ASCII
// without a semicolon.
func TestServedText_D47(t *testing.T) {
	for _, s := range appimage.Specs() {
		texts := []string{s.Usage}
		if s.ConfirmNote != nil {
			texts = append(texts, s.ConfirmNote.Text)
		}
		for _, n := range s.ParamNotes {
			texts = append(texts, n.Description)
		}
		texts = append(texts, s.NextSteps...)
		for _, txt := range texts {
			if r := d47(txt); r != -1 {
				t.Errorf("%s serves %q in %q", s.ID, r, txt)
			}
		}
	}
}
