// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package appimage

import "github.com/jmrplens/arcane-mcp/v3/internal/toolutil"

// Example values the examples share. exampleAccentColor is a six-digit hex
// color, one of the forms types.SafeAccentColor accepts (types/settings.go
// in Arcane v3.2.1). examplePwaIconFilename is one of the eight names in
// allowedPWAIconFilenames (backend/internal/appimages/handler.go:58-67),
// the one Arcane's own spec shows. examplePNG is a 512x512 white PNG of 197
// bytes (1-bit grayscale), the smallest size upload_pwa_icon takes
// (appimages/service.go:61, helpers.go:49-51), so the one image serves the
// three upload examples (an SVG in content would read as a template slot to
// the example rules, which refuse a whole value in angle brackets).
//
//nolint:gosec // G101: an icon file name and an example image, not credentials
const (
	exampleAccentColor     = "#0ea5e9"
	examplePwaIconFilename = "icon-192x192.png"
	examplePNG             = "iVBORw0KGgoAAAANSUhEUgAAAgAAAAIAAQAAAADcA+lXAAAAjElEQVR42u3MMQ0AAAwDoPo33YrYtQQEkB5FIBAIBAKBQCAQCAQCgUAgEAgEAoFAIBAIBAKBQCAQCAQCgUAgEAgEAoFAIBAIBAKBQCAQCAQCgUAgEAgEAoFAIBAIBAKBQCAQCAQCgUAgEAgEAoFAIBAIBAKBQCAQCAQCgUAgEAgEAoFAIBAIBAKB4HcwNvqHcg2WKzYAAAAASUVORK5CYII="
)

// actionSettingsPublic shows the hash of each upload (hashNote), so every
// action of the domain relates to it.
const actionSettingsPublic = "settings.public"

// Notes several actions share.
const (
	// managerWideNote: the routes are registered on the manager alone
	// (backend/api/manager.go:86), outside /environments, and the images
	// live in the manager's custom_images table (appimages/model.go), so
	// one upload or reset changes what every user of that manager sees.
	// RegisterWithPermission(..., authz.PermSettingsUpdate, ...)
	// (appimages/module.go:42-136) asks for settings:update, an
	// organization-level permission (pkg/authz/permissions.go:34), and
	// UpdateSettingWithChanges refuses every change while
	// ARCANE_UI_CONFIGURATION_DISABLED is set
	// (internal/settings/service.go:330-333).
	managerWideNote = " It changes the branding of the whole manager this server talks to, for every user and every environment. Needs the settings:update permission granted globally (the built-in admin role), and Arcane refuses it with 400 when ARCANE_UI_CONFIGURATION_DISABLED is set."
	// uploadReplaceNote: UploadImage deletes the slot's rows and writes the
	// new ones in one transaction (appimages/service.go:220-229), and
	// uploadImage answers with MessageOutput (handler.go:136).
	uploadReplaceNote = " It replaces any earlier upload of the slot (read that one first with the matching get action to keep it), and the answer is the message Image updated successfully."
	// deleteNote: DeleteImage removes the slot's rows and clears its hash
	// setting whether or not an upload existed
	// (appimages/service.go:232-243), and deleteImage answers with
	// MessageOutput (handler.go:147).
	deleteNote = " Without an upload nothing changes and the answer is the same message Image reset successfully."
)

// hashNote names the public manager setting where a slot keeps a short
// sha256 of its upload, empty when there is none
// (appimages/service.go:76-93, :220-221, :237,
// internal/settings/model.go:219-222). GetPublicSettings serves the
// manager's own snapshot for environment 0 (internal/settings/handler.go:83-94),
// checked live on both managers.
func hashNote(keys string) string {
	return " settings.public on environment 0 (the manager itself) shows " + keys + ", empty while nothing is uploaded."
}

// fileNote describes the file part of upload_logo and upload_favicon.
// Arcane reads only the first part named file and ignores its name
// (handler.go:118-127), detects the type from the bytes
// (helpers.go:22-37: http.DetectContentType, else an XML document whose
// first element is svg), refuses a type the slot does not take and
// anything over ImageMaxBytes, 2 MiB (service.go:60, :204-214), and the
// whole body over MaxBodyBytes, 3 MiB (module.go:50).
func fileNote(formats string) string {
	return "The image as a file object: the bytes in contentBase64, or an SVG as text in content. filename is optional and Arcane does not read it. Arcane detects the format from the bytes: " + formats + " (an SVG is an XML document whose root element is svg), at most 2 MB. Another format fails with 400 unsupported image format, a larger file with 400 image must be 2 MB or smaller (413 past 3 MB), and leaving file out with 400 no file uploaded."
}

// overlay refines the generated declarations of the app_image domain: discovery
// hints, narrative, and handlers for actions with behavior of their own.
var overlay = toolutil.Overlay{
	ActionUploadLogo: {
		// handler.go:78-80 and service.go:76-84 (the two logo slots and
		// their formats), :97-101 and :158-167 (mark serves get_logo
		// plain and animated, full serves full=true plain and animated,
		// as stored, before the built-in or development artwork and
		// without the color swap).
		Usage:          "Uploads a custom logo for one slot: variant mark (the square icon) or full (the logo with its word mark), a PNG, JPEG, WebP or SVG of at most 2 MB, stored as sent. app_image.get_logo then serves it instead of Arcane's artwork: the mark upload for full=false and the full upload for full=true, animated or not, and the color and loop parameters no longer apply to it." + uploadReplaceNote + managerWideNote + hashNote("the slot's hash as customLogoHash (mark) or customLogoFullHash (full)") + " app_image.delete_logo goes back to the built-in logo.",
		Aliases:        []string{"custom logo", "branding logo", "replace logo"},
		RelatedActions: []string{ActionGetLogo, ActionDeleteLogo, ActionUploadFavicon, ActionUploadPwaIcon, actionSettingsPublic},
		Params: map[string]toolutil.ParamNote{
			"variant": {Description: "Logo slot: mark (the square icon, served by `app_image.get_logo` with full=false) or full (the logo with its word mark, served with full=true).", Example: "mark"},
			"file":    {Description: fileNote("PNG, JPEG, WebP or SVG")},
		},
		Example:     map[string]any{"variant": "mark", "file": map[string]any{"filename": "logo.png", "contentBase64": examplePNG}},
		NoNextSteps: "The answer is only the message Image updated successfully: the usage already says `app_image.get_logo` serves the upload, and nothing else carries over.",
	},
	ActionDeleteLogo: {
		Usage:          "Deletes the custom logo of one slot (variant mark or full), so app_image.get_logo serves Arcane's built-in logo for that slot again. Arcane keeps no copy of the upload." + deleteNote + managerWideNote + hashNote("customLogoHash (mark) or customLogoFullHash (full)"),
		Aliases:        []string{"reset logo", "default logo"},
		RelatedActions: []string{ActionUploadLogo, ActionGetLogo, actionSettingsPublic},
		ConfirmNote:    &toolutil.ConfirmNote{Text: "The uploaded logo of the slot is deleted for good and every user of the manager sees the built-in one again: read it with app_image.get_logo first (full=true for the full slot) to keep a copy."},
		Params: map[string]toolutil.ParamNote{
			"variant": {Description: "Logo slot to reset: mark (the square icon) or full (the logo with its word mark). The other slot keeps its upload.", Example: "full"},
		},
		Example:     map[string]any{"variant": "full"},
		NoNextSteps: "The answer is only the message Image reset successfully: the built-in logo is back and nothing carries over.",
	},
	ActionUploadFavicon: {
		// service.go:85-88 (PNG, SVG or ICO only) and handler.go:102,
		// service.go:158-167 (get_favicon serves the upload as stored).
		Usage:          "Uploads a custom browser favicon, a PNG, SVG or ICO of at most 2 MB (JPEG and WebP are refused), stored as sent. app_image.get_favicon then serves it with its own content type instead of Arcane's .ico." + uploadReplaceNote + managerWideNote + hashNote("customFaviconHash") + " app_image.delete_favicon goes back to the built-in favicon.",
		Aliases:        []string{"custom favicon", "replace favicon"},
		RelatedActions: []string{ActionGetFavicon, ActionDeleteFavicon, ActionUploadLogo, ActionUploadPwaIcon, actionSettingsPublic},
		Params: map[string]toolutil.ParamNote{
			"file": {Description: fileNote("PNG, SVG or ICO")},
		},
		Example:     map[string]any{"file": map[string]any{"filename": "favicon.png", "contentBase64": examplePNG}},
		NoNextSteps: "The answer is only the message Image updated successfully: the usage already says `app_image.get_favicon` serves the upload, and nothing else carries over.",
	},
	ActionDeleteFavicon: {
		Usage:          "Deletes the custom favicon, so app_image.get_favicon serves Arcane's built-in one again. Arcane keeps no copy of the upload." + deleteNote + managerWideNote + hashNote("customFaviconHash"),
		Aliases:        []string{"reset favicon", "default favicon"},
		RelatedActions: []string{ActionUploadFavicon, ActionGetFavicon, actionSettingsPublic},
		ConfirmNote:    &toolutil.ConfirmNote{Text: "The uploaded favicon is deleted for good and every user of the manager sees the built-in one again: read it with app_image.get_favicon first to keep a copy."},
		NoNextSteps:    "The answer is only the message Image reset successfully: the built-in favicon is back and nothing carries over.",
	},
	ActionUploadPwaIcon: {
		// service.go:61-62, :74, :89-95 and helpers.go:39-104 (a square
		// PNG from 512 to 4096 pixels, box-resized to the eight sizes,
		// the original not kept), :103-110 and :158-167 (get_pwa_icon
		// serves the resized copies).
		Usage:          "Uploads a custom icon for the installed web app (PWA): a square PNG from 512x512 to 4096x4096 pixels and at most 2 MB, which Arcane resizes to the eight PWA sizes (72 to 512 pixels) and keeps only as those copies. app_image.get_pwa_icon then serves them instead of Arcane's icons. Another size or shape fails with 400 PWA icon must be a square PNG between 512x512 and 4096x4096 pixels, and another format with 400 unsupported image format." + uploadReplaceNote + managerWideNote + hashNote("customPwaIconHash") + " app_image.delete_pwa_icon goes back to the built-in icons.",
		Aliases:        []string{"custom app icon", "custom pwa icon", "replace app icon"},
		RelatedActions: []string{ActionGetPwaIcon, ActionDeletePwaIcon, ActionUploadFavicon, ActionUploadLogo, actionSettingsPublic},
		Params: map[string]toolutil.ParamNote{
			"file": {Description: "The icon as a file object, the bytes in contentBase64 (filename is optional and Arcane does not read it): a square PNG from 512x512 to 4096x4096 pixels, at most 2 MB. Leaving file out fails with 400 no file uploaded."},
		},
		Example:     map[string]any{"file": map[string]any{"filename": "icon.png", "contentBase64": examplePNG}},
		NoNextSteps: "The answer is only the message Image updated successfully: the usage already says `app_image.get_pwa_icon` serves the resized icons, and nothing else carries over.",
	},
	ActionDeletePwaIcon: {
		Usage:          "Deletes the custom web app (PWA) icon and its resized copies, so app_image.get_pwa_icon serves Arcane's built-in icons again. Arcane keeps no copy of the upload." + deleteNote + managerWideNote + hashNote("customPwaIconHash"),
		Aliases:        []string{"reset app icon", "default app icon"},
		RelatedActions: []string{ActionUploadPwaIcon, ActionGetPwaIcon, actionSettingsPublic},
		ConfirmNote:    &toolutil.ConfirmNote{Text: "The uploaded web app icon is deleted for good with its resized copies, and every user of the manager sees the built-in icons again: read icon-512x512.png with app_image.get_pwa_icon first to keep a copy."},
		NoNextSteps:    "The answer is only the message Image reset successfully: the built-in icons are back and nothing carries over.",
	},
	ActionGetLogo: {
		// handler.go:69-76 (the four names), service.go:158-197 (custom
		// upload first, development artwork on non-stable builds,
		// SafeAccentColor else DefaultAccentColor, the loop swap that
		// looks for "animation: traceDraw 1.7s ease both;", which the
		// embedded SVG has since v3.4.0, resources/images).
		Usage:          "The logo of the Arcane web UI (public, no login needed): the square icon by default, full=true for the logo with its word mark, animated=true for the trace-and-fill variant. Arcane's own logo comes as SVG markup, returned as text in content with contentType image/svg+xml. color (hex, a CSS color name, rgb()/hsl()/oklch()/oklab()) previews an accent color, and a missing or unsafe value falls back to Arcane's default violet, never to the saved accent color. loop=true makes the animated square icon loop as a loader (only with animated=true and full=false), since Arcane v3.4.0: on older releases it has no effect and the animation plays once. A custom logo uploaded with app_image.upload_logo is served instead, as stored (PNG, JPEG or WebP as a base64 embedded resource, SVG as text), animated or not, and color and loop do not apply to it. On preview (non-stable) builds with the public developmentBrandingEnabled setting on (its default) and no upload, the square icon, plain or animated, is the development PNG, but full=true still returns SVG.",
		Aliases:        []string{"arcane branding", "arcane icon"},
		RelatedActions: []string{ActionUploadLogo, ActionGetFavicon, ActionGetPwaIcon, actionSettingsPublic},
		Params: map[string]toolutil.ParamNote{
			"full":     {Description: "true for the logo with the Arcane word mark beside the icon, false (Arcane's default) for the square icon alone. Each has its own upload slot (full and mark in `app_image.upload_logo`)."},
			"animated": {Description: "true for the variant whose outline traces and then fills in, played once, false (Arcane's default) for the static logo. Combines with full. An uploaded logo is served as it is for both values."},
			"color":    {Description: "Accent color painted over the logo's violet, for previewing a theme: # with 3 to 8 hex digits, a CSS color name or transparent, or rgb(), rgba(), hsl(), hsla(), oklch() or oklab() with up to 64 characters inside the parentheses. Empty or any other value gives Arcane's default oklch(0.606 0.25 292.717), never the saved accent color. Ignored for an uploaded logo and for the development PNG.", Example: exampleAccentColor},
			"loop":     {Description: "true makes the animated square icon loop as a loader (its trace and fill repeat without end), false (Arcane's default) plays the animation once. Arcane applies it only with animated=true and full=false. It works since Arcane v3.4.0, whose artwork has the spaced animation rule Arcane's swap looks for: on older releases the minified SVG lacks it and the animation still plays once."},
		},
		Example:     map[string]any{"full": true, "color": exampleAccentColor},
		NoNextSteps: "The answer is the logo itself (SVG markup in content, or an image as an embedded resource), which is all the call was for.",
	},
	ActionGetFavicon: {
		// handler.go:102-104 and service.go:158-176.
		Usage:          "The browser favicon of the Arcane web UI (public, no login needed): Arcane's own .ico (contentType image/x-icon), returned as a base64 embedded resource with contentType and bytes. A favicon uploaded with app_image.upload_favicon is served instead with its own type (PNG, ICO, or SVG returned as text in content). Preview (non-stable) builds with developmentBrandingEnabled on and no upload return the development favicon. Use app_image.get_pwa_icon for sized PNG app icons and app_image.get_logo for the logo.",
		RelatedActions: []string{ActionUploadFavicon, ActionGetPwaIcon, ActionGetLogo},
		NoNextSteps:    "The answer is the favicon image itself, a public read with no ID or state to carry over.",
	},
	ActionGetPwaIcon: {
		// handler.go:58-67, :110-116 and service.go:103-110, :158-176.
		Usage:          "A sized PNG icon of the installable web app (public, no login needed), returned as a base64 embedded resource. filename is required and must be exactly one of icon-72x72.png, icon-96x96.png, icon-128x128.png, icon-144x144.png, icon-152x152.png, icon-192x192.png, icon-384x384.png or icon-512x512.png, and any other name fails with 400 invalid PWA icon filename. An icon uploaded with app_image.upload_pwa_icon is served instead, resized to that size. Preview (non-stable) builds with developmentBrandingEnabled on and no upload serve the development icons.",
		RelatedActions: []string{ActionUploadPwaIcon, ActionGetFavicon, ActionGetLogo},
		Params: map[string]toolutil.ParamNote{
			"filename": {Description: "Icon file name, icon-SIZExSIZE.png where SIZE is the width and height in pixels: 72, 96, 128, 144, 152, 192, 384 or 512. Arcane checks the exact name against that list (case sensitive) and answers any other with 400 invalid PWA icon filename.", Example: examplePwaIconFilename},
		},
		Example:     map[string]any{"filename": examplePwaIconFilename},
		NoNextSteps: "The answer is the PNG icon itself, a public read with no ID or state to carry over.",
	},
	ActionGetDefaultProfile: {
		// handler.go:106-108: "profile" is not in customImageTargets
		// (service.go:97-111), so no upload replaces it.
		Usage:          "The generic placeholder avatar (WebP, public, no login needed) shown for users without a picture of their own, returned as a base64 embedded resource with contentType and bytes. No upload action replaces it. A specific user's own picture comes from user.avatar, with userId from user.list.",
		Aliases:        []string{"default avatar", "placeholder avatar"},
		RelatedActions: []string{"user.avatar", "user.list"},
		NoNextSteps:    "The answer is the placeholder image itself, the same for every user, with nothing to carry over. The usage already points to `user.avatar` for a real user's picture.",
	},
}

// Specs returns the app_image domain's catalog actions.
func Specs() []toolutil.ActionSpec {
	return overlay.MustApply(generatedSpecs())
}
