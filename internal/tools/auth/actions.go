// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package auth

import (
	"context"

	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// Example values the examples share, none of them from a real instance.
// exampleRefreshToken has the shape of the browser_refresh token Arcane
// v3.2.1 signs with HS512 (backend/internal/auth/service.go buildTokenPair
// and signSessionJWT): a compact JWT whose claims are jti, sid and user_id
// (version 4 UUIDs, uuid.New), sub, iat, exp (iat plus the default
// ARCANE_JWT_REFRESH_EXPIRY of 168h) and app_version. Its signature is 64
// zero bytes, the run of A at its end, so anybody sees that no key signed
// it. Arcane accepts that kind in refreshToken as well
// (parseAnyRefreshToken). The refreshToken that auth.login returns is the
// same claims signed with ML-DSA-87, about 6,500 characters (a 4,627-byte
// signature), too long to serve in an example, so the refreshToken notes say
// the shorter kind is accepted too.
// examplePNG is a 2x2 PNG with partly transparent pixels, which Arcane
// stores as PNG (normalizeAvatarImage re-encodes only opaque ones, and the
// backdrop is stored as sent). examplePassword is the account's current
// password, the one the examples of the user and passkey domains use too.
//
//nolint:gosec // G101: example values, not credentials
const (
	exampleRefreshToken = "eyJhbGciOiJIUzUxMiIsInR5cCI6IkpXVCJ9.eyJhcHBfdmVyc2lvbiI6IjMuMi4xIiwiZXhwIjoxNzk3MTYzMjAwLCJpYXQiOjE3OTY1NTg0MDAsImp0aSI6IjVkMmI4ZjYxLTBjNGUtNGE5My1iN2Q4LTYxZjJlOWEwNGMzNyIsInNpZCI6ImE5ZTNjNWQyLTdiMTYtNGYwOC05YzRhLTNlODFkMGI2ZjI1NyIsInN1YiI6ImJyb3dzZXJfcmVmcmVzaCIsInVzZXJfaWQiOiJlNDdjMWI5MC0yZDVhLTRjNjMtOGYxZS05YTBiN2QzYzVlMjgifQ.AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	examplePNG          = "iVBORw0KGgoAAAANSUhEUgAAAAIAAAACCAYAAABytg0kAAAAH0lEQVR4nAASAO3/BE9G5f8AAACBAgAAAIEAAAB/AwAtdgQBSXX+lAAAAABJRU5ErkJggg=="
	exampleUsername     = "jdoe"
	examplePassword     = "Example-Password-42!"
	exampleNewPassword  = "Example-Password-43!"
)

// Notes the refresh and logout actions share: the refresh token and the two
// cookies a browser sends it in. Arcane takes the first non-empty of
// refreshToken, __Secure-refresh and refresh (cmp.Or in handler.go).
const (
	refreshCookieNote       = "The refresh cookie Arcane sets on a browser served over plain HTTP, a shorter HS512 token of the same session that Arcane also accepts. Used only when refreshToken and secureRefresh are empty: pass refreshToken instead."
	secureRefreshCookieNote = "The __Secure-refresh cookie Arcane sets on a browser served over HTTPS, a shorter HS512 token of the same session that Arcane also accepts. Used only when refreshToken is empty: pass refreshToken instead."
)

// passwordChangeGate is what Arcane v3.2.1 does to an account flagged
// requiresPasswordChange (auth/service.go RequirePasswordChanged and
// passwordChangeAllowedOperations, applied in handleBearerAuth): a session
// gets 403 on every route but these, while API keys are not checked.
const passwordChangeGate = "Arcane refuses a signed-in session of such an account every call but `auth.me`, `auth.bootstrap`, `role.permissions`, `auth.change_password` and `auth.logout`, with 403 password change required (API keys are not held back)."

// Custom theme palettes (types.ThemePalette, validated by
// user/helpers.go validateCustomThemes against types.SafeThemeColor): every
// token is required and must be a hex color or one of six CSS color
// functions, named colors included in no form.
const themeColorRule = "each required: a hex color (#rgb to #rrggbbaa) or rgb(), rgba(), hsl(), hsla(), oklch() or oklab() with up to 64 digits, letters, spaces or % . , / - characters inside the parentheses. A named color or any other form fails the whole call with 400."

// themeTokens describes each token of a custom theme's palette. The palette
// is one schema under $defs, so each note serves the light and the dark
// palette alike (docs/help-metadata.md).
var themeTokens = map[string]string{
	"background":                 "Color of the page background.",
	"foreground":                 "Default text color on the page background.",
	"card":                       "Background color of cards and panels.",
	"card-foreground":            "Text color on cards and panels.",
	"popover":                    "Background color of menus, popovers and tooltips.",
	"popover-foreground":         "Text color in menus, popovers and tooltips.",
	"primary":                    "Color of primary buttons and the main highlights.",
	"primary-foreground":         "Text color on primary buttons and highlights.",
	"secondary":                  "Background color of secondary buttons and badges.",
	"secondary-foreground":       "Text color on secondary buttons and badges.",
	"muted":                      "Background color of subdued areas and placeholders.",
	"muted-foreground":           "Color of secondary and hint text.",
	"accent":                     "Background color of hovered and selected items.",
	"accent-foreground":          "Text color on hovered and selected items.",
	"border":                     "Color of borders and dividers.",
	"input":                      "Border color of form fields.",
	"ring":                       "Color of the focus ring around the focused control.",
	"sidebar":                    "Background color of the navigation sidebar.",
	"sidebar-foreground":         "Text color in the navigation sidebar.",
	"sidebar-primary":            "Color of the active item in the navigation sidebar.",
	"sidebar-primary-foreground": "Text color on the active item of the sidebar.",
	"sidebar-accent":             "Background color of hovered items in the sidebar.",
	"sidebar-accent-foreground":  "Text color on hovered items in the sidebar.",
	"sidebar-border":             "Color of the borders and dividers inside the sidebar.",
	"sidebar-ring":               "Color of the focus ring inside the sidebar.",
	"surface":                    "Base color of the glass panels the web UI layers over the background.",
	"glass-shadow-color":         "Color of the soft shadows under glass panels, usually translucent, such as oklch(0 0 0 / 0.12).",
	"syntax-comment":             "Color of comments in code editors and highlighted code.",
	"syntax-keyword":             "Color of keywords in code editors and highlighted code.",
	"syntax-property":            "Color of property names and keys in highlighted code.",
	"syntax-string":              "Color of string literals in highlighted code.",
	"syntax-number":              "Color of numbers in highlighted code.",
	"syntax-operator":            "Color of operators and punctuation in highlighted code.",
}

// profileParams are the notes of auth.profile_update. Arcane v3.2.1 reads
// the body as types.Update[types.User] (auth/handler.go UpdateMyProfile):
// username and password pass the schema's checks but are never read.
func profileParams() map[string]toolutil.ParamNote {
	notes := map[string]toolutil.ParamNote{
		"displayName": {Description: "Name the web UI shows for the account instead of the username, at most 255 characters. Arcane trims it and normalizes it to Unicode NFC, and an empty string saves it empty. An OIDC account gets 403 for sending it, an account synced from LDAP for changing it while LDAP is on.", Example: "Jane Doe"},
		"email":       {Description: "Contact address, which `auth.login` also accepts in place of the username. Arcane trims it and refuses a malformed one with 400, and an empty string removes it. 409 when another account uses it (compared case-insensitively). 403 for an OIDC account, for an account synced from LDAP while LDAP is on, and for any change while the oidcMergeAccounts setting is on.", Example: "jdoe@example.com"},
		"locale":      {Description: toolutil.CommonParamDescriptions["locale"], Example: "de"},
		"timeFormat":  {Description: toolutil.CommonParamDescriptions["timeFormat"]},
		"fontSize":    {Description: "Root font size of the web UI for this account, in CSS pixels. The web UI uses 14 while it was never set, and once set it can be changed but not cleared.", Example: 16},
		"username":    {Description: "Ignored here: Arcane keeps the account's username whatever is sent, though it still refuses an empty value, one with @ or one over 255 characters. An administrator renames an account with `user.update`."},
		"password":    {Description: "Ignored here: the password does not change, though a value under 8 characters still fails validation. Change your own password with `auth.change_password`."},
		"preferences": {Description: "Web UI preferences of this account, merged into the stored ones: each field sent replaces its stored value and fields left out keep theirs, so a field once set never returns to unset (send the wanted value instead). Fields never set use the web UI's defaults. The map and list fields (environmentColors, terminalShells, terminalUsers, dashboardLayout, sidebarLayout, customThemes) are each replaced whole."},
		"preferences.accentColor": {
			Description: "Accent color of the web UI: default or an empty string for the theme's own, else a CSS color as hex, a named color, or rgb(), rgba(), hsl(), hsla(), oklch() or oklab() with up to 64 characters inside the parentheses. Anything else fails with 400.",
			Example:     "#4f46e5",
		},
		"preferences.applicationTheme": {
			Description: "Color theme of the web UI: default, a built-in theme (abyss, amber, carbon, everforest, github, graphite, mono, neon, nord, ocean, rosepine or twilight) or the id of one of customThemes. The web UI shows default for a value it does not know.",
			Example:     "nord",
		},
		"preferences.backdrop": {
			Description: "Background image behind the web UI: a built-in one (ribbon, dusk or ember), custom for the image uploaded with `auth.backdrop_upload`, or none, the default. backdropDim and backdropBlur tune it. custom shows nothing while no image is uploaded.",
			Example:     "dusk",
		},
		"preferences.environmentColors": {
			Description: "Label color per environment, keyed by environment ID (from `environment.list`, the local one is 0), each value a CSS color in the forms accentColor takes (default is not one of them). Sending it replaces the whole stored map, so an empty object clears every color. More than 1000 entries, an empty key or one over 64 characters fails with 400.",
			Example:     map[string]any{"0": "#22c55e"},
		},
		"preferences.defaultLandingPage": {
			Description: "Page the web UI opens after sign-in, a path such as /dashboard (the default), /containers or /projects. It must start with a single slash, else 400. The web UI opens /dashboard instead of a path that is not one of its top-level pages.",
			Example:     "/containers",
		},
		"preferences.terminalShells": {
			Description: "Shell the web UI last opened in each container terminal, which it offers again. Sending it replaces the whole stored map. More than 1000 entries, an empty key or value, a key over 512 characters or a value over 255 fails with 400.",
		},
		"preferences.terminalUsers": {
			Description: "User the web UI last ran each container terminal as, which it offers again. Sending it replaces the whole stored map. More than 1000 entries, an empty key or value, a key over 512 characters or a value over 255 fails with 400.",
		},
		"preferences.customThemes": {
			Description: "Imported color themes of this account, at most 20. Sending it replaces the whole stored list, so a theme left out is deleted and an empty list removes them all. Each needs an id, a name of 1 to 48 characters and full light and dark palettes, else the call fails with 400.",
		},
		"preferences.customThemes[].id": {
			Description: "ID the caller gives the theme: custom- followed by lowercase letters, digits or hyphens, 48 characters at most and unique in the list. Set preferences.applicationTheme to it to use the theme. The saved themes are preferences.customThemes in the answer of `auth.me`.",
			Example:     "custom-solarized",
		},
		"preferences.customThemes[].light": {Description: "The 33 color tokens of the theme in light mode, " + themeColorRule},
		"preferences.customThemes[].dark":  {Description: "The 33 color tokens of the theme in dark mode, " + themeColorRule},
		"preferences.dashboardLayout": {
			Description: "Widgets of the web UI's dashboard, replaced as a whole list when sent. Arcane keeps the first 50 it knows and silently drops unknown types and repeated ids. The built-in widgets (healthy, attentionCount, updates, risk, reclaimableTotal, environments, attention, activity, jobs, reclaimable, memory, network) appear once each, resourceQuery, resource, containerStats, containerLogs and environment may repeat with different ids and a config, and plugin takes one widget per plugin. Positions and sizes are clamped to the 12-column grid.",
		},
		"preferences.dashboardLayout[].id": {
			Description: "ID of the widget: its type for a built-in widget (healthy, updates, jobs and the like), any ID unique in the list for a repeatable one (resourceQuery, resource, containerStats, containerLogs, environment), which Arcane fills with a new UUID when it is empty. For a plugin widget send plugin:<plugin id>, with the id from `plugin.list`: Arcane stores any other ID, or a UUID for an empty one, but the web UI does not show that widget. The saved layout is preferences.dashboardLayout in the answer of `auth.me`.",
			Example:     "healthy",
		},
		// Arcane stores the sidebar layout as sent (user/helpers.go:201).
		// What the web UI makes of it is sidebar-layout.ts
		// (getSidebarSections), which maps every section's items: null there
		// fails, null for sections or hidden does not.
		"preferences.sidebarLayout": {
			Description: "Order and visibility of the web UI's navigation sidebar, replaced as a whole when sent, so send sections and hidden together. Arcane checks only the lengths and stores it as sent. Empty lists for both bring the default sidebar back.",
		},
		"preferences.sidebarLayout.sections": {
			Description: "The sidebar's sections in display order, at most 20. A section left out is not hidden: the web UI adds it after the listed ones, in its default order.",
		},
		"preferences.sidebarLayout.sections[].id": {
			Description: "Section of the web UI's sidebar: overview, deploy, resources, swarm, podman, plugins or administration, at most 64 characters. The web UI ignores any other. The saved layout is preferences.sidebarLayout in the answer of `auth.me`.",
			Example:     "resources",
		},
		"preferences.sidebarLayout.sections[].items": {
			Description: "Web UI routes of the section in display order, such as /containers or /images, at most 100. A route listed under another section moves there, and the section's routes left out follow the listed ones. Send an empty list, not null, to keep the default order: the web UI cannot read null here.",
			Example:     []any{"/containers", "/images"},
		},
		"preferences.sidebarLayout.hidden": {
			Description: "Web UI routes left out of the sidebar, such as /events, at most 100. It hides only the link: the page still opens and no permission changes.",
			Example:     []any{"/events"},
		},
		"preferences.dashboardLayout[].config.environmentIds": {
			Description: "IDs of the environments the widget reads, from `environment.list` (the local one is 0). Empty reads every environment the account may reach, and a resource, containerStats or containerLogs widget uses only the first. Arcane drops blank and repeated IDs and keeps 50.",
			Example:     []any{"0"},
		},
		"preferences.dashboardLayout[].config.resourceId": {
			Description: "The one resource a resource, containerStats or containerLogs widget shows, in the first of environmentIds: a container ID from `container.list`, or a project ID from `project.list` when resourceKind is projects. Arcane trims it and cuts it at 256 characters.",
		},
		// The table entries are Arcane v3.3.0's (#5255, user/helpers.go
		// validateTablePreferences): keyed by the web UI's table ID.
		"preferences.tablePreferences{}.hiddenColumns": {
			Description: "Column IDs the web UI hides in this table. Arcane stores them as sent, and an ID the table does not have is ignored by the web UI.",
			Example:     []any{"created"},
		},
		"preferences.tablePreferences{}.search": {
			Description: "Search text the web UI puts back in this table's search box. Arcane stores it as sent.",
		},
		"preferences.tablePreferences{}.viewMode": {
			Description: "How the web UI shows this table: list or grid. Any other non-empty value fails with 400, and an empty one keeps the web UI's default.",
			Example:     "grid",
		},
		"preferences.tablePreferences{}.sort": {
			Description: "Column sort the web UI applies to this table. When sent, column must not be empty and direction must be asc or desc, else 400.",
		},
		"preferences.tablePreferences{}.sort.column": {
			Description: "ID of the column the table sorts by, not empty.",
			Example:     "created",
		},
		"preferences.tablePreferences{}.sort.direction": {
			Description: "Sort order of the column: asc or desc.",
			Example:     "asc",
		},
	}
	for token, what := range themeTokens {
		notes["preferences.customThemes[].dark."+token] = toolutil.ParamNote{Description: what}
	}
	return notes
}

// logout ends this server's own session. Arcane's logout route is public and
// only learns the caller from a bearer token (it ignores X-API-Key there), so
// the session is sent when one is configured and nothing otherwise: the
// operator's API key never travels to a public route that cannot use it.
func logout(ctx context.Context, deps *toolutil.Deps, spec *toolutil.ActionSpec, args map[string]any) (*toolutil.Result, error) {
	req, err := toolutil.BuildRequest(deps, spec, args)
	if err != nil {
		return nil, err
	}
	hasSession := deps.Client.HasSession()
	req.Session, req.Anonymous = hasSession, !hasSession
	resp, err := deps.Client.Do(ctx, req)
	if err != nil {
		return nil, err
	}
	return toolutil.ReadResponse(ctx, deps, resp)
}

// overlay refines the generated declarations of the auth domain: discovery
// hints, narrative, and handlers for actions with behavior of their own.
var overlay = toolutil.Overlay{
	ActionMe: {
		Usage:          "The user behind this server's credential (for a personal API key, the key's owner): id, username, displayName, email, roleAssignments, groups, permissionsByEnv ('global' covers every environment), resourcePermissionsByEnv, isGlobalAdmin, requiresPasswordChange, preferences, avatarUrl and backdropUrl. Needs no permission. Use it to learn your own userId or check what you may do. To read another user use user.get.",
		Aliases:        []string{"whoami", "who am i", "my account", "current user", "my permissions"},
		RelatedActions: []string{ActionProfileUpdate, ActionChangePassword, ActionBootstrap, "user.get", "api_key.my_list"},
		NextSteps:      []string{"When requiresPasswordChange is true (Arcane's default admin starts that way when the manager generated its password, without ARCANE_DEFAULT_ADMIN_PASSWORD), tell the user: the new password is theirs to choose with `auth.change_password`, and when it is this server's account ARCANE_PASSWORD must change with it. " + passwordChangeGate},
	},
	ActionLogin: {
		Usage:          "Checks a username (or account email) and password, against the local password or, for an account synced from LDAP while LDAP is on, against the directory. Returns status authenticated with token, refreshToken, expiresAt (authSessionTimeout minutes ahead, 1440 by default) and user, or status mfa_required with mfa.transactionId: pass it to passkey.mfa_begin then passkey.mfa_finish, or to passkey.recovery_code_use. An authenticated login opens a new session but only returns its tokens (with the web UI's cookies under cookies). This server keeps using its own configured credentials. A wrong password or unknown account fails with 401, a disabled account with 403, and 400 means local and LDAP sign-in are both off. Rate limited to 5 calls per minute per client IP, a budget this server's own session logins also use.",
		Aliases:        []string{"sign in", "verify password"},
		RelatedActions: []string{ActionRefresh, "passkey.mfa_begin", "passkey.recovery_code_use", "passkey.login_begin"},
		Params: map[string]toolutil.ParamNote{
			"username": {Description: "Username of the account, or its email address (looked up as an email when the value holds @), 1 to 255 characters. A value that is one account's username and another account's email, or an email several accounts share, is refused like a wrong password.", Example: exampleUsername},
			"password": {Description: "The account's local password, or its directory password for an account synced from LDAP while LDAP is on. A wrong password and an unknown username both fail with 401 Invalid username or password."},
		},
		Example: map[string]any{"username": exampleUsername, "password": examplePassword},
		NextSteps: []string{
			"When status is mfa_required, finish the login before mfa.expiresAt: pass mfa.transactionId to `passkey.mfa_begin` and then `passkey.mfa_finish`, or to `passkey.recovery_code_use`.",
			"When status is authenticated, keep refreshToken: `auth.refresh` exchanges it for a new token once expiresAt nears, and `auth.logout` with it ends the new session. Otherwise the session stays open until ARCANE_JWT_REFRESH_EXPIRY (7 days by default) after the login.",
		},
	},
	ActionRefresh: {
		Usage:          "Exchanges a refreshToken from auth.login (or an earlier auth.refresh) for a new token and refreshToken. The refresh token rotates, so the one passed in stops working, and it fails with 401 once its session was revoked (auth.logout, auth.logout_other_sessions, auth.change_password, or an administrator), once the account is disabled, or when no refreshToken is given. The refresh and __Secure-refresh cookie parameters are how browsers send the same token, so pass refreshToken instead. Rate limited to 30 calls per minute per client IP.",
		RelatedActions: []string{ActionLogin},
		Params: map[string]toolutil.ParamNote{
			"refreshToken":  {Description: "refreshToken from the answer of `auth.login`, `passkey.mfa_finish`, `passkey.recovery_code_use`, `passkey.login_finish`, `passkey.mobile_login_exchange` or the last `auth.refresh`, a JWT of about 6,500 characters passed whole (the shorter HS512 refresh token the web UI keeps in a cookie, as in the example, is accepted too). Each works once (it rotates) and only until its session ends, ARCANE_JWT_REFRESH_EXPIRY after the login (168h by default), which refreshing does not extend."},
			"refresh":       {Description: refreshCookieNote},
			"secureRefresh": {Description: secureRefreshCookieNote},
		},
		Example:   map[string]any{"refreshToken": exampleRefreshToken},
		NextSteps: []string{"Keep the refreshToken of this answer, since the one passed in no longer works: the next `auth.refresh` needs it, and so does `auth.logout` to end the session."},
	},
	ActionLogout: {
		Usage:          "Ends the session this server opened with ARCANE_USERNAME and ARCANE_PASSWORD (also when an API key is configured as well). The next call that needs a session logs in again. With only an API key there is no session: the call succeeds but ends nothing. A refreshToken (from auth.login or auth.refresh) revokes that token's session as well, whichever account it belongs to (the refresh and __Secure-refresh cookie parameters are the browser's way to send it). Returns a message. To revoke the account's other sessions use auth.logout_other_sessions.",
		Aliases:        []string{"sign out"},
		RelatedActions: []string{ActionLogoutOtherSessions, ActionLogin},
		Destructive:    new(true),
		// A token from any login revokes that session, with no check of whose
		// it is (auth/service.go RevokeSessionByRefreshToken). Without one the
		// call ends only this server's session, which it opens again.
		DestructiveWhen: []toolutil.DestructiveCondition{
			{Param: "refreshToken", Present: true},
			{Param: "refresh", Present: true},
			{Param: "secureRefresh", Present: true},
		},
		ConfirmNote: &toolutil.ConfirmNote{Text: "Revokes the session the refresh token belongs to, whichever account holds it: whoever uses that session is signed out and its tokens stop working."},
		Params: map[string]toolutil.ParamNote{
			"refreshToken":  {Description: "refreshToken from the answer of `auth.login`, `passkey.mfa_finish`, `passkey.recovery_code_use`, `passkey.login_finish`, `passkey.mobile_login_exchange` or the last `auth.refresh` (about 6,500 characters, or the shorter HS512 one of the web UI's cookie, as in the example), whose session is revoked even when its access token has expired. A token that does not verify is ignored and the call still succeeds."},
			"refresh":       {Description: refreshCookieNote},
			"secureRefresh": {Description: secureRefreshCookieNote},
		},
		Example:     map[string]any{"refreshToken": exampleRefreshToken},
		NoNextSteps: "The answer is only the message Logged out successfully, and this server logs in again by itself on its next call that needs a session.",
		Handler:     logout,
	},
	ActionLogoutOtherSessions: {
		Usage:          "Signs the caller's account out everywhere else: every other session is revoked, its refresh token stops working and its open WebSocket streams close. Called with an API key there is no current session, so every session of the key's owner is revoked. API keys themselves keep working (revoke those with api_key.my_delete).",
		Aliases:        []string{"sign out everywhere", "revoke my sessions"},
		RelatedActions: []string{ActionLogout, ActionChangePassword, "api_key.my_list"},
		ConfirmNote:    &toolutil.ConfirmNote{Text: "Every other browser and client signed in to the account is signed out. Called with an API key, every session of the key's owner ends."},
		NoNextSteps:    "The answer is only a confirmation message. The one follow-up, revoking API keys (which keep working), is already in the Usage and the related actions.",
	},
	ActionChangePassword: {
		Usage:          "Changes the caller's own password: currentPassword is required in practice, newPassword must meet the password policy settings (authPasswordMinLength, authPasswordRequireUppercase, authPasswordRequireLowercase, authPasswordRequireNumber, authPasswordRequireSymbol), which settings.public shows any signed-in user. A wrong currentPassword fails with 401. Clears requiresPasswordChange and revokes every other session of the account (with an API key, all of them). Rate limited to 5 calls per minute per client IP. If this is the account in ARCANE_PASSWORD, update that setting or this server can no longer log in. To set another user's password use user.update.",
		RelatedActions: []string{"user.update", "settings.public", ActionLogoutOtherSessions},
		ConfirmNote:    &toolutil.ConfirmNote{Text: "Every other session of the account is signed out, every session of it when the call comes with an API key. If the account is this server's own, ARCANE_PASSWORD must be updated too or the server can no longer log in."},
		// ChangePassword (auth/handler.go:316-347) answers ErrInvalidCredentials
		// with 401 "Current password is incorrect" after the auth middleware
		// accepted the request, so that 401 is about currentPassword, not
		// about this server's credentials (a refused key answers another
		// detail and keeps the credential hint).
		ArgumentRefusals: []toolutil.ArgumentRefusal{{
			Detail: "Current password is incorrect",
			Hint:   "Arcane accepted the credentials this call was sent with and refused the currentPassword passed: it is not the present password of the account the call acts as, so those credentials are not at fault. Ask the user for the account's present password and repeat the call (Arcane allows 5 calls per minute per client IP, and this server sends such a refused call once, without renewing its session).",
		}},
		Params: map[string]toolutil.ParamNote{
			"currentPassword": {Description: "The account's present password. Despite the schema's wording Arcane refuses an empty one with 400 for every account. A wrong one fails with 401. An OIDC account without a local password gets 403 whatever is sent, and so does an account synced from LDAP while LDAP is on (its password lives in the directory)."},
			"newPassword":     {Description: "The new password, checked against the password policy settings (read them with `settings.public`): at least authPasswordMinLength characters (12 by default, never fewer than 8) and, unless the matching authPasswordRequire setting is false, an uppercase letter, a lowercase letter, a digit and a symbol (punctuation, a symbol or a space). A breach fails with 400 naming the rules.", Example: exampleNewPassword},
		},
		Example:     map[string]any{"currentPassword": examplePassword, "newPassword": exampleNewPassword},
		NoNextSteps: "The answer is only a confirmation message. The follow-up that matters, updating ARCANE_PASSWORD when it is this server's account, happens outside the catalog and the Usage says so.",
	},
	ActionProfileUpdate: {
		Usage:          "Edits the caller's own profile. Only the fields sent change: displayName, email, locale, timeFormat (auto, 12h, 24h), fontSize (12-20) and preferences (merged field by field, e.g. themeMode, applicationTheme, accentColor, backdrop, defaultLandingPage, while each map or list field such as environmentColors, customThemes, dashboardLayout or sidebarLayout replaces its whole stored value, but tablePreferences and splitPaneSizes merge key by key). Since Arcane v3.3.0 the web UI keeps its other settings there too (tablePreferences, logPreferences, deployOptions, sidebarPinned, splitPaneSizes and more), so they follow the account to every browser: at most 200 tablePreferences entries with keys of 1 to 128 characters and 256 KiB of preferences in all, beyond which the update is refused with 400. username and password are accepted but ignored. OIDC accounts get 403 for displayName or email, and accounts synced from LDAP for changing them while LDAP is on. Returns the updated user. To edit another user (or a username) use user.update.",
		Aliases:        []string{"edit my profile", "change my display name", "change my email"},
		RelatedActions: []string{ActionMe, "user.update", ActionBackdropUpload},
		Params:         profileParams(),
		Example:        map[string]any{"displayName": "Jane Doe", "timeFormat": "24h", "preferences": map[string]any{"themeMode": "dark"}},
		NoNextSteps:    "The answer is the updated user, which already shows every field the call changed.",
	},
	ActionBootstrap: {
		Usage:          "Everything the web UI loads after sign-in, in one answer: user (as auth.me returns it), version (Arcane's version as server.app_version gives it, the update fields only when update checks are on, the lookup cut off after 2 seconds) and environments (every environment the caller may reach, unpaged, with its connection status). Needs no permission. environments is empty while the account must change its password. Despite the route's description it holds no permission manifest: that is role.permissions. Use auth.me for the user alone, environment.list for the environments with filters and paging.",
		Aliases:        []string{"session info", "who am i and what can i reach"},
		RelatedActions: []string{ActionMe, "environment.list", "server.app_version", "role.permissions"},
		NoNextSteps:    "The answer describes the session itself, read for its own sake: the environments in it are listed with their ids for the other actions.",
	},
	ActionBackdropGet: {
		Usage:          "Downloads the caller's own uploaded background image, the picture the web UI shows behind the app when preferences.backdrop is custom: contentType and bytes, with the image as sent attached as an embedded resource up to this server's ARCANE_MCP_MAX_DOWNLOAD_BYTES (4 MiB by default): a larger image (uploads go up to 10 MB) comes back without it, with truncated true, until that limit is raised above its size. Answers 404 no background image uploaded when there is none (backdropUrl is then missing from auth.me). Each user has their own: auth.backdrop_upload sets it, auth.backdrop_delete removes it.",
		RelatedActions: []string{ActionBackdropUpload, ActionBackdropDelete, ActionMe},
		NoNextSteps:    "The answer is the image itself, and nothing in it is input to another action.",
	},
	ActionBackdropUpload: {
		Usage:          "Uploads the caller's own background image for the web UI, replacing any earlier one: file is a file object (filename, contentBase64) holding a PNG, JPEG or WebP of at most 10 MB, stored as sent. Other users keep their own. Returns the updated user, whose backdropUrl changes with every different image. The upload alone shows nothing: the web UI uses it once preferences.backdrop is custom.",
		Aliases:        []string{"set background image"},
		RelatedActions: []string{ActionBackdropGet, ActionBackdropDelete, ActionProfileUpdate, ActionAvatarUpload},
		Params: map[string]toolutil.ParamNote{
			"file": {Description: "The image: filename (optional, Arcane does not read it) and the bytes in contentBase64. Arcane detects the format from the bytes: PNG, JPEG or WebP, else 400. An image over 10 MB fails with 400, or with 413 request body is too large once the upload passes about 11 MB, and leaving file out with 400 too."},
		},
		Example:   map[string]any{"file": map[string]any{"filename": "backdrop.png", "contentBase64": examplePNG}},
		NextSteps: []string{"To show the image behind the web UI, send preferences.backdrop custom to `auth.profile_update` (backdropDim and backdropBlur tune it)."},
	},
	ActionBackdropDelete: {
		Usage:          "Removes the caller's own uploaded background image, so the web UI shows none where preferences.backdrop is custom. Other users keep their own, and without an upload nothing changes. Returns the updated user without backdropUrl.",
		RelatedActions: []string{ActionBackdropUpload, ActionBackdropGet},
		NoNextSteps:    "The answer is the updated user without backdropUrl, and nothing carries over.",
	},
	ActionAvatarUpload: {
		Usage:          "Sets the caller's profile picture, replacing any existing one. file is a file object (filename, contentBase64) holding a PNG, JPEG or WebP no larger than the avatarMaxUploadSizeMb setting (default 2 MB). An opaque PNG may be stored re-encoded as JPEG. Returns the updated user. Read the image back with user.avatar using the id from auth.me.",
		RelatedActions: []string{ActionAvatarDelete, "user.avatar", ActionMe},
		Params: map[string]toolutil.ParamNote{
			"file": {Description: "The image: filename (optional, Arcane does not read it) and the bytes in contentBase64, since an image does not fit content. Arcane detects the format from the bytes: PNG, JPEG or WebP, else 400. An image larger than the avatarMaxUploadSizeMb setting (2 MB when unset or not positive) fails with 413. Leaving file out fails with 400."},
		},
		Example:     map[string]any{"file": map[string]any{"filename": "avatar.png", "contentBase64": examplePNG}},
		NoNextSteps: "The answer is the updated user, whose avatarUrl already points at the new picture.",
	},
	ActionAvatarDelete: {
		Usage:          "Removes the caller's custom profile picture so the default avatar is shown, and succeeds even when none was set. Returns the updated user without avatarUrl. To replace the picture use auth.avatar_upload directly.",
		RelatedActions: []string{ActionAvatarUpload, "user.avatar"},
		NoNextSteps:    "The answer is the updated user without avatarUrl, and nothing is left to clean up.",
	},
}

// Specs returns the auth domain's catalog actions.
func Specs() []toolutil.ActionSpec {
	return overlay.MustApply(generatedSpecs())
}
