// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"maps"
	"strconv"
	"strings"
	"testing"
)

// Scenarios of the app_image domain on Arcane v3.2.1: the public reads of
// the built-in artwork (logo variants and the color swap, favicon, the eight
// PWA icons, the placeholder avatar) on manager a, and the uploads and
// resets of the four custom slots (logo mark, logo full, favicon, PWA icon)
// on manager b only, because a slot changes what the whole manager serves to
// every user. Manager b's branding is read first and left as it was found.

// Built-in artwork of Arcane v3.4.0 to v3.4.2 (backend/resources/images,
// redrawn in v3.4.0), as the estate's stable build serves it.
const (
	aiDefaultAccent  = "oklch(0.606 0.25 292.717)"
	aiFaviconBytes   = 25388
	aiPwa512Bytes    = 19911
	aiProfileBytes   = 12558
	aiOneShotAnimate = "animation: traceDraw 1.7s ease both"
	aiLoopAnimate    = "animation: traceDrawLoop 2.6s ease infinite"
	// aiWebP is a 1x1 lossless WebP (the standard library has no encoder).
	aiWebP = "UklGRhoAAABXRUJQVlA4TA0AAAAvAAAAEAcQERGIiP4HAA=="
)

// aiPwaSizes are the eight icon sizes get_pwa_icon serves.
var aiPwaSizes = []int{72, 96, 128, 144, 152, 192, 384, 512}

// aiSlot is one custom image slot: its public hash setting, the read that
// serves it and the reset that clears it.
type aiSlot struct {
	hashKey string
	get     string
	getArgs map[string]any
	del     string
	delArgs map[string]any
	upload  string
	upArgs  map[string]any
}

var aiSlots = []aiSlot{
	{"customLogoHash", "app_image.get_logo", nil, "app_image.delete_logo", map[string]any{"variant": "mark"}, "app_image.upload_logo", map[string]any{"variant": "mark"}},
	{"customLogoFullHash", "app_image.get_logo", map[string]any{"full": true}, "app_image.delete_logo", map[string]any{"variant": "full"}, "app_image.upload_logo", map[string]any{"variant": "full"}},
	{"customFaviconHash", "app_image.get_favicon", nil, "app_image.delete_favicon", nil, "app_image.upload_favicon", nil},
	{"customPwaIconHash", "app_image.get_pwa_icon", map[string]any{"filename": "icon-512x512.png"}, "app_image.delete_pwa_icon", nil, "app_image.upload_pwa_icon", nil},
}

// aiPNG is a w x h grayscale PNG of one shade.
func aiPNG(t *T, w, h int, shade uint8) []byte {
	t.Helper()
	img := image.NewGray(image.Rect(0, 0, w, h))
	for i := range img.Pix {
		img.Pix[i] = shade
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return b.Bytes()
}

// aiJPEG is a 4x4 JPEG.
func aiJPEG(t *T) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, image.NewGray(image.Rect(0, 0, 4, 4)), nil); err != nil {
		t.Fatalf("encode jpeg: %v", err)
	}
	return b.Bytes()
}

// aiGIF is a 1x1 GIF, a format no slot takes.
func aiGIF(t *T) []byte {
	t.Helper()
	var b bytes.Buffer
	img := image.NewPaletted(image.Rect(0, 0, 1, 1), color.Palette{color.Black, color.White})
	if err := gif.Encode(&b, img, nil); err != nil {
		t.Fatalf("encode gif: %v", err)
	}
	return b.Bytes()
}

// aiICO is a 1-image ICO whose payload is a 16x16 PNG: the 6-byte header,
// one 16-byte directory entry and the PNG.
func aiICO(t *T) []byte {
	t.Helper()
	p := aiPNG(t, 16, 16, 0x80)
	ico := []byte{0, 0, 1, 0, 1, 0, 16, 16, 0, 0, 1, 0, 32, 0}
	ico = append(ico, byte(len(p)), byte(len(p)>>8), byte(len(p)>>16), byte(len(p)>>24), 22, 0, 0, 0)
	return append(ico, p...)
}

// aiSVG is a small SVG in fill, unique to the surface so each run's upload
// is its own.
func aiSVG(t *T, fill string) string {
	return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16"><title>` + t.Name("logo") +
		`</title><circle cx="8" cy="8" r="8" fill="` + fill + `"/></svg>`
}

// aiFile is a file argument carrying bytes.
func aiFile(name string, data []byte) map[string]any {
	return map[string]any{"filename": name, "contentBase64": base64.StdEncoding.EncodeToString(data)}
}

// aiText is a file argument carrying text (an SVG).
func aiText(name, content string) map[string]any {
	return map[string]any{"filename": name, "content": content}
}

// aiHash is the hash Arcane keeps for an upload: the hex of the first 8
// bytes of its sha256 (appimages/service.go:220).
func aiHash(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:8])
}

// aiArgs merges a slot's fixed arguments with more.
func aiArgs(base, more map[string]any) map[string]any {
	out := map[string]any{}
	maps.Copy(out, base)
	maps.Copy(out, more)
	return out
}

// aiHashes reads the four custom*Hash settings of the scenario's manager
// from settings.public on environment 0.
func aiHashes(t *T) map[string]string {
	t.Helper()
	items := SettingsItems(t.Must("settings.public", map[string]any{"environmentId": "0"}))
	out := map[string]string{}
	for _, s := range aiSlots {
		it := FindItem(items, "key", s.hashKey)
		if it == nil {
			t.Fatalf("settings.public has no %s", s.hashKey)
		}
		out[s.hashKey] = Str(it, "value")
	}
	return out
}

// aiWantHash fails unless the slot's hash setting is want.
func aiWantHash(t *T, key, want string) {
	t.Helper()
	if got := aiHashes(t)[key]; got != want {
		t.Fatalf("%s = %q, want %q", key, got, want)
	}
}

// aiKeep reads every slot of the manager before the scenario changes it and
// registers what puts it back: a reset for a slot without an upload, the
// upload of the bytes it serves now for one with an upload. It returns the
// hashes it found.
func aiKeep(t *T) map[string]string {
	t.Helper()
	hashes := aiHashes(t)
	for _, s := range aiSlots {
		if hashes[s.hashKey] == "" {
			t.Cleanup(s.del, s.delArgs)
			continue
		}
		res := t.MustResult(s.get, s.getArgs, false)
		var file map[string]any
		if content := Str(res.Data, "content"); content != "" {
			file = aiText("restore.svg", content)
		} else {
			var blob []byte
			for _, c := range res.Raw.Content {
				if b := coreEmbeddedBlob(c); b != nil {
					blob = b
				}
			}
			if blob == nil {
				t.Fatalf("%s returned no image to keep: %s", s.get, res.Text)
			}
			file = aiFile("restore.bin", blob)
		}
		t.Logf("%s holds an upload (%s): it is uploaded back at the end", s.hashKey, hashes[s.hashKey])
		t.Cleanup(s.upload, aiArgs(s.upArgs, map[string]any{"file": file}))
	}
	return hashes
}

// aiMessage fails unless an upload or reset answered with want.
func aiMessage(t *T, id string, data map[string]any, want string) {
	t.Helper()
	if got := Str(data, "message"); got != want {
		t.Fatalf("%s message = %q, want %q: %s", id, got, want, coreJSON(data))
	}
}

// aiImage fails unless an image read has the content type and, when size
// is not 0, the size.
func aiImage(t *T, what string, img map[string]any, ctype string, size int) {
	t.Helper()
	if Str(img, "contentType") != ctype || (size != 0 && Str(img, "bytes") != strconv.Itoa(size)) {
		t.Fatalf("%s = %s, want %s of %d bytes", what, coreJSON(img), ctype, size)
	}
}

// aiRefused checks the refusal of a destructive call without confirm: it
// names the action and carries the ConfirmNote.
func aiRefused(t *T, id string, params map[string]any, note ...string) {
	t.Helper()
	msg := t.MustFail(id, params, false)
	if !strings.Contains(msg, id+" is destructive") {
		t.Fatalf("%s without confirm: %s", id, msg)
	}
	for _, n := range note {
		if !strings.Contains(msg, n) {
			t.Fatalf("%s refusal lacks %q: %s", id, n, msg)
		}
	}
}

// aiFails checks that a call fails with a message containing want.
func aiFails(t *T, id string, params map[string]any, want string) {
	t.Helper()
	if msg := t.MustFail(id, params, false); !strings.Contains(msg, want) {
		t.Fatalf("%s: want %q in %s", id, want, msg)
	}
}

// TestAppImage_Reads reads the built-in artwork on manager a: the logo's
// variants and the accent color swap, the loop that works since v3.4.0,
// the favicon, the eight PWA icons and the names refused, and the
// placeholder avatar.
func TestAppImage_Reads(t *testing.T) {
	EachSurface(t, func(t *T) {
		aiReadLogo(t)
		aiReadIcons(t)
		aiImage(t, "get_default_profile", t.Must("app_image.get_default_profile", nil), "image/webp", aiProfileBytes)
	})
}

// aiReadLogo checks the built-in logo's variants and the color swap.
func aiReadLogo(t *T) {
	t.Helper()
	logo := t.Must("app_image.get_logo", nil)
	aiImage(t, "get_logo", logo, "image/svg+xml", 0)
	mark := Str(logo, "content")
	if !strings.HasPrefix(strings.TrimSpace(mark), "<svg") || !strings.Contains(mark, "fill:"+aiDefaultAccent) {
		t.Fatalf("get_logo is not the violet SVG mark: %.300s", mark)
	}
	// A safe color replaces the violet, an unsafe one falls back to it.
	tinted := Str(t.Must("app_image.get_logo", map[string]any{"color": "#0ea5e9"}), "content")
	if !strings.Contains(tinted, "fill:#0ea5e9") || strings.Contains(tinted, aiDefaultAccent) {
		t.Fatalf("get_logo(color=#0ea5e9) kept the default accent: %.300s", tinted)
	}
	if unsafe := Str(t.Must("app_image.get_logo", map[string]any{"color": "url(x)"}), "content"); unsafe != mark {
		t.Fatalf("get_logo(color=url(x)) differs from the default mark: %.300s", unsafe)
	}
	full := Str(t.Must("app_image.get_logo", map[string]any{"full": true, "color": "oklch(0.65 0.2 150)"}), "content")
	if len(full) <= len(mark) || !strings.Contains(full, "fill:oklch(0.65 0.2 150)") {
		t.Fatalf("get_logo(full) is not the longer tinted word mark: %d bytes against %d", len(full), len(mark))
	}
	for _, args := range []map[string]any{
		{"animated": true},
		{"animated": true, "full": true},
		// loop applies only to the square icon.
		{"animated": true, "full": true, "loop": true},
	} {
		anim := Str(t.Must("app_image.get_logo", args), "content")
		if !strings.Contains(anim, aiOneShotAnimate) {
			t.Fatalf("get_logo(%v) lacks the one-shot trace: %.300s", args, anim)
		}
	}
	// Since v3.4.0 the artwork has the spaced rule Arcane's swap looks
	// for, so loop swaps the one-shot trace for the looping keyframes.
	if anim := Str(t.Must("app_image.get_logo", map[string]any{"animated": true, "loop": true}), "content"); !strings.Contains(anim, aiLoopAnimate) || strings.Contains(anim, aiOneShotAnimate) {
		t.Fatalf("get_logo(animated, loop) is not the looping trace: %.300s", anim)
	}
}

// aiReadIcons checks the built-in favicon, the eight PWA icons and the
// icon names refused.
func aiReadIcons(t *T) {
	t.Helper()
	favicon, _ := coreBlob(t, "app_image.get_favicon", nil)
	if len(favicon) < 4 || !bytes.Equal(favicon[:4], []byte{0, 0, 1, 0}) {
		t.Fatalf("get_favicon is not an ICO: % x", favicon[:min(8, len(favicon))])
	}
	aiImage(t, "get_favicon", t.Must("app_image.get_favicon", nil), "image/x-icon", aiFaviconBytes)

	prev := 0
	for _, size := range aiPwaSizes {
		name := fmt.Sprintf("icon-%dx%d.png", size, size)
		blob, data := coreBlob(t, "app_image.get_pwa_icon", map[string]any{"filename": name})
		aiImage(t, name, data, "image/png", len(blob))
		cfg, err := png.DecodeConfig(bytes.NewReader(blob))
		if err != nil || cfg.Width != size || cfg.Height != size {
			t.Fatalf("get_pwa_icon(%s) is %dx%d (%v)", name, cfg.Width, cfg.Height, err)
		}
		if len(blob) <= prev {
			t.Fatalf("get_pwa_icon(%s) is %d bytes, not larger than the smaller icon's %d", name, len(blob), prev)
		}
		prev = len(blob)
	}
	if prev != aiPwa512Bytes {
		t.Fatalf("get_pwa_icon(icon-512x512.png) is %d bytes, want the built-in %d", prev, aiPwa512Bytes)
	}
	for _, bad := range []string{"nope.png", "ICON-72x72.png", "icon-72x72.PNG", "icon-64x64.png"} {
		aiFails(t, "app_image.get_pwa_icon", map[string]any{"filename": bad}, "invalid PWA icon filename")
	}
}

// TestAppImage_CustomBranding uploads to and resets the four custom slots
// on manager b, checking each slot's public hash, what the reads serve, the
// formats and sizes each slot refuses and the confirmation the resets need.
func TestAppImage_CustomBranding(t *testing.T) {
	EachSurfaceWith(t, Options{Env: BLocal}, func(t *T) {
		before := aiKeep(t)
		if before["customLogoHash"] == "" && before["customLogoFullHash"] == "" {
			aiLogo(t)
		} else {
			t.Logf("manager b holds a custom logo: the logo checks that need the built-in one are skipped")
			aiLogoUploads(t)
		}
		aiFavicon(t, before["customFaviconHash"] == "")
		aiPwa(t, before["customPwaIconHash"] == "")
	})
}

// aiLogo runs the logo slots from built-in artwork and back.
func aiLogo(t *T) {
	t.Helper()
	builtin := Str(t.Must("app_image.get_logo", nil), "content")
	builtinFull := Str(t.Must("app_image.get_logo", map[string]any{"full": true}), "content")
	aiLogoUploads(t)
	// Both slots reset: the built-in artwork is back.
	if got := Str(t.Must("app_image.get_logo", nil), "content"); got != builtin {
		t.Fatalf("get_logo after the resets is not the built-in mark: %.300s", got)
	}
	if got := Str(t.Must("app_image.get_logo", map[string]any{"full": true}), "content"); got != builtinFull {
		t.Fatalf("get_logo(full) after the resets is not the built-in word mark: %.300s", got)
	}
}

// aiLogoUploads uploads to both logo slots, replaces one, checks the
// refusals and resets both.
func aiLogoUploads(t *T) {
	t.Helper()
	svg := aiSVG(t, "#123456")
	aiMessage(t, "upload_logo", t.Must("app_image.upload_logo", map[string]any{"variant": "mark", "file": aiText("logo.svg", svg)}), "Image updated successfully")
	aiWantHash(t, "customLogoHash", aiHash([]byte(svg)))
	// The upload is served as stored, animated or not, and the color swap
	// does not touch it.
	for _, args := range []map[string]any{nil, {"animated": true, "color": "#0ea5e9"}, {"animated": true, "loop": true}} {
		img := t.Must("app_image.get_logo", args)
		aiImage(t, fmt.Sprintf("get_logo(%v) after the SVG upload", args), img, "image/svg+xml", len(svg))
		if Str(img, "content") != svg {
			t.Fatalf("get_logo(%v) is not the uploaded SVG: %.300s", args, Str(img, "content"))
		}
	}
	if full := Str(t.Must("app_image.get_logo", map[string]any{"full": true}), "content"); full == svg {
		t.Fatalf("get_logo(full) serves the mark's upload")
	}

	// The full slot is its own, a PNG stored byte for byte.
	wide := aiPNG(t, 64, 16, 0x20)
	aiMessage(t, "upload_logo", t.Must("app_image.upload_logo", map[string]any{"variant": "full", "file": aiFile("full.png", wide)}), "Image updated successfully")
	aiWantHash(t, "customLogoFullHash", aiHash(wide))
	for _, args := range []map[string]any{{"full": true}, {"full": true, "animated": true}} {
		blob, data := coreBlob(t, "app_image.get_logo", args)
		aiImage(t, fmt.Sprintf("get_logo(%v)", args), data, "image/png", len(wide))
		if !bytes.Equal(blob, wide) {
			t.Fatalf("get_logo(%v) is not the uploaded PNG", args)
		}
	}

	// A second upload replaces the first: JPEG, then WebP, both taken.
	jpg := aiJPEG(t)
	t.Must("app_image.upload_logo", map[string]any{"variant": "mark", "file": aiFile("logo.jpg", jpg)})
	aiWantHash(t, "customLogoHash", aiHash(jpg))
	if blob, data := coreBlob(t, "app_image.get_logo", nil); Str(data, "contentType") != "image/jpeg" || !bytes.Equal(blob, jpg) {
		t.Fatalf("get_logo after the JPEG upload = %s", coreJSON(data))
	}
	webp, err := base64.StdEncoding.DecodeString(aiWebP)
	if err != nil {
		t.Fatal(err)
	}
	t.Must("app_image.upload_logo", map[string]any{"variant": "mark", "file": aiFile("logo.webp", webp)})
	aiWantHash(t, "customLogoHash", aiHash(webp))
	aiImage(t, "get_logo after the WebP upload", t.Must("app_image.get_logo", nil), "image/webp", len(webp))

	// Refusals: a format no logo takes, text, no file at all, over 2 MB.
	aiFails(t, "app_image.upload_logo", map[string]any{"variant": "mark", "file": aiFile("logo.gif", aiGIF(t))}, "unsupported image format for mark")
	aiFails(t, "app_image.upload_logo", map[string]any{"variant": "full", "file": aiText("logo.txt", "not an image")}, "unsupported image format for full")
	aiFails(t, "app_image.upload_logo", map[string]any{"variant": "mark"}, "no file uploaded")
	aiFails(t, "app_image.upload_logo", map[string]any{"variant": "mark", "file": aiFile("big.png", make([]byte, 2<<20+1))}, "2 MB or smaller")
	aiWantHash(t, "customLogoHash", aiHash(webp))

	// Each reset needs confirm and clears only its own slot.
	aiRefused(t, "app_image.delete_logo", map[string]any{"variant": "mark"}, "deleted for good", "app_image.get_logo", "full=true for the full slot")
	aiWantHash(t, "customLogoHash", aiHash(webp))
	aiMessage(t, "delete_logo", t.MustConfirm("app_image.delete_logo", map[string]any{"variant": "mark"}), "Image reset successfully")
	h := aiHashes(t)
	if h["customLogoHash"] != "" || h["customLogoFullHash"] != aiHash(wide) {
		t.Fatalf("after resetting mark: customLogoHash %q, customLogoFullHash %q", h["customLogoHash"], h["customLogoFullHash"])
	}
	aiImage(t, "get_logo(full) with mark reset", t.Must("app_image.get_logo", map[string]any{"full": true}), "image/png", len(wide))
	aiMessage(t, "delete_logo", t.MustConfirm("app_image.delete_logo", map[string]any{"variant": "full"}), "Image reset successfully")
	aiWantHash(t, "customLogoFullHash", "")
	// A reset of an empty slot answers the same.
	aiMessage(t, "delete_logo", t.MustConfirm("app_image.delete_logo", map[string]any{"variant": "mark"}), "Image reset successfully")
	logo := t.Must("app_image.get_logo", nil)
	if Str(logo, "contentType") != "image/svg+xml" || !strings.Contains(Str(logo, "content"), aiDefaultAccent) {
		t.Fatalf("get_logo after the resets = %s", coreJSON(logo))
	}
}

// aiFavicon uploads an ICO, a PNG and an SVG favicon, checks the formats it
// refuses and resets it.
func aiFavicon(t *T, builtin bool) {
	t.Helper()
	if builtin {
		aiImage(t, "get_favicon before", t.Must("app_image.get_favicon", nil), "image/x-icon", aiFaviconBytes)
	}
	ico := aiICO(t)
	aiMessage(t, "upload_favicon", t.Must("app_image.upload_favicon", map[string]any{"file": aiFile("favicon.ico", ico)}), "Image updated successfully")
	aiWantHash(t, "customFaviconHash", aiHash(ico))
	if blob, data := coreBlob(t, "app_image.get_favicon", nil); Str(data, "contentType") != "image/x-icon" || !bytes.Equal(blob, ico) {
		t.Fatalf("get_favicon after the ICO upload = %s", coreJSON(data))
	}
	p := aiPNG(t, 32, 32, 0x40)
	t.Must("app_image.upload_favicon", map[string]any{"file": aiFile("favicon.png", p)})
	aiWantHash(t, "customFaviconHash", aiHash(p))
	if blob, data := coreBlob(t, "app_image.get_favicon", nil); Str(data, "contentType") != "image/png" || !bytes.Equal(blob, p) {
		t.Fatalf("get_favicon after the PNG upload = %s", coreJSON(data))
	}
	svg := aiSVG(t, "#abcdef")
	t.Must("app_image.upload_favicon", map[string]any{"file": aiText("favicon.svg", svg)})
	aiWantHash(t, "customFaviconHash", aiHash([]byte(svg)))
	if img := t.Must("app_image.get_favicon", nil); Str(img, "contentType") != "image/svg+xml" || Str(img, "content") != svg {
		t.Fatalf("get_favicon after the SVG upload = %s", coreJSON(img))
	}
	aiFails(t, "app_image.upload_favicon", map[string]any{"file": aiFile("favicon.jpg", aiJPEG(t))}, "unsupported image format for favicon")
	aiWantHash(t, "customFaviconHash", aiHash([]byte(svg)))

	aiRefused(t, "app_image.delete_favicon", nil, "deleted for good", "app_image.get_favicon")
	aiMessage(t, "delete_favicon", t.MustConfirm("app_image.delete_favicon", nil), "Image reset successfully")
	aiWantHash(t, "customFaviconHash", "")
	aiImage(t, "get_favicon after the reset", t.Must("app_image.get_favicon", nil), "image/x-icon", aiFaviconBytes)
}

// aiPwa uploads a PWA icon, checks the resized copies and the shapes and
// formats refused, and resets it.
func aiPwa(t *T, builtin bool) {
	t.Helper()
	icon512 := map[string]any{"filename": "icon-512x512.png"}
	if builtin {
		aiImage(t, "get_pwa_icon before", t.Must("app_image.get_pwa_icon", icon512), "image/png", aiPwa512Bytes)
	}
	// Refused before anything is stored: too small, not square, not PNG.
	const shape = "PWA icon must be a square PNG between 512x512 and 4096x4096 pixels"
	aiFails(t, "app_image.upload_pwa_icon", map[string]any{"file": aiFile("small.png", aiPNG(t, 256, 256, 0))}, shape)
	aiFails(t, "app_image.upload_pwa_icon", map[string]any{"file": aiFile("wide.png", aiPNG(t, 512, 256, 0))}, shape)
	aiFails(t, "app_image.upload_pwa_icon", map[string]any{"file": aiText("icon.svg", aiSVG(t, "#000000"))}, "unsupported image format for pwa")
	aiFails(t, "app_image.upload_pwa_icon", map[string]any{"file": aiFile("icon.jpg", aiJPEG(t))}, "unsupported image format for pwa")
	if builtin {
		aiWantHash(t, "customPwaIconHash", "")
	}

	src := aiPNG(t, 512, 512, 0x00)
	aiMessage(t, "upload_pwa_icon", t.Must("app_image.upload_pwa_icon", map[string]any{"file": aiFile("icon.png", src)}), "Image updated successfully")
	aiWantHash(t, "customPwaIconHash", aiHash(src))
	// Every size is Arcane's resized copy of the black square.
	for _, size := range []int{72, 512} {
		blob, data := coreBlob(t, "app_image.get_pwa_icon", map[string]any{"filename": fmt.Sprintf("icon-%dx%d.png", size, size)})
		img, err := png.Decode(bytes.NewReader(blob))
		if err != nil || img.Bounds().Dx() != size || img.Bounds().Dy() != size {
			t.Fatalf("get_pwa_icon(%d) after the upload = %s (%v)", size, coreJSON(data), err)
		}
		if r, g, b, _ := img.At(size/2, size/2).RGBA(); r|g|b != 0 {
			t.Fatalf("get_pwa_icon(%d) is not the uploaded black square: center pixel %d %d %d", size, r, g, b)
		}
	}

	aiRefused(t, "app_image.delete_pwa_icon", nil, "deleted for good", "icon-512x512.png")
	aiWantHash(t, "customPwaIconHash", aiHash(src))
	aiMessage(t, "delete_pwa_icon", t.MustConfirm("app_image.delete_pwa_icon", nil), "Image reset successfully")
	aiWantHash(t, "customPwaIconHash", "")
	aiImage(t, "get_pwa_icon after the reset", t.Must("app_image.get_pwa_icon", icon512), "image/png", aiPwa512Bytes)
}
