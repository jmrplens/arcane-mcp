// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
)

// The settings domain on Arcane v3.2.1. Settings are kept per scope: the
// manager's (settings.get, settings.update), the authentication ones
// (settings.authentication_*) and each environment's
// (settings.environment_*, a remote one read from its agent). Other
// scenarios depend on many of them, so every change here is made on manager
// b (or on the estate agent's own copy, for the remote path), to keys
// nobody else reads, and restored: the value read first goes back, which
// leaves the key's source db where it was default (a stored row with the
// default value). Refusals are Arcane's validation (400, nothing stored),
// which runs before anything is written: a call with one bad key changes
// none.

// setName names a resource of the settings scenarios with the domain's
// prefix, unique to this run and surface.
func setName(t *T, label string) string {
	return fmt.Sprintf("mcpe2e-settings-%s-%s-%s", runID, t.Surface[:3], label)
}

// setWant fails t unless msg holds every one of want (case ignored).
func setWant(t *T, what, msg string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(strings.ToLower(msg), strings.ToLower(w)) {
			t.Fatalf("%s lacks %q: %s", what, w, msg)
		}
	}
}

// setRefuse runs a call that must fail and checks its error names every
// one of want.
func setRefuse(t *T, id string, params map[string]any, want ...string) {
	t.Helper()
	setWant(t, fmt.Sprintf("%s(%v)", id, params), t.MustFail(id, params, false), want...)
}

// setItem is the item of key in a settings answer; it fails t when the
// answer has none.
func setItem(t *T, data map[string]any, key string) map[string]any {
	t.Helper()
	it := FindItem(SettingsItems(data), "key", key)
	if it == nil {
		t.Fatalf("settings answer has no %s", key)
	}
	return it
}

// setValue is the value of key in a settings answer.
func setValue(t *T, data map[string]any, key string) string {
	t.Helper()
	return Str(setItem(t, data, key), "value")
}

// setOther is a value of an integer setting different from old.
func setOther(old string, a, b int) string {
	if old == strconv.Itoa(a) {
		return strconv.Itoa(b)
	}
	return strconv.Itoa(a)
}

// setScope checks that every item of a settings answer is of scope and
// that none of the keys of absent is listed.
func setScope(t *T, what string, data map[string]any, scope string, absent ...string) {
	t.Helper()
	items := SettingsItems(data)
	if len(items) == 0 {
		t.Fatalf("%s lists no setting: %v", what, data)
	}
	for _, it := range items {
		if Str(it, "scope") != scope {
			t.Fatalf("%s: %s has scope %q, want %s", what, Str(it, "key"), Str(it, "scope"), scope)
		}
	}
	for _, k := range absent {
		if FindItem(items, "key", k) != nil {
			t.Fatalf("%s lists %s, a key of another scope", what, k)
		}
	}
}

// setNoSecret checks that no item of a settings answer is sensitive and
// that none carries a secret key.
func setNoSecret(t *T, what string, data map[string]any) {
	t.Helper()
	for _, it := range SettingsItems(data) {
		if Str(it, "sensitive") == "true" {
			t.Fatalf("%s exposes the sensitive setting %s", what, Str(it, "key"))
		}
	}
	for _, k := range []string{"oidcClientSecret", "ldapBindPassword", "githubToken", "depotToken", "trivyServerToken"} {
		if FindItem(SettingsItems(data), "key", k) != nil {
			t.Fatalf("%s lists %s", what, k)
		}
	}
}

// setFields are the fields every item of a settings snapshot has.
var setFields = []string{"key", "value", "type", "default", "source", "scope", "envName", "locked", "sensitive"}

// setManagerRead reads the manager scope and checks its shape: every item
// with every field and of scope manager, no key of another scope, the
// estate's locked analyticsEnabled, the internal branding hash listed and
// the runtime.
func setManagerRead(t *T) map[string]any {
	t.Helper()
	got := t.Must("settings.get", nil)
	setScope(t, "settings.get", got, "manager", "authLocalEnabled", "oidcScopes", "enableGravatar", "buildsDirectory")
	for _, it := range SettingsItems(got) {
		for _, f := range setFields {
			if _, ok := it[f]; !ok {
				t.Fatalf("settings.get: %s has no %s: %v", Str(it, "key"), f, it)
			}
		}
	}
	avatar := setItem(t, got, "avatarMaxUploadSizeMb")
	if Str(avatar, "envName") != "ARCANE_AVATAR_MAX_UPLOAD_SIZE_MB" || Str(avatar, "type") != "integer" || Str(avatar, "locked") != "false" {
		t.Fatalf("settings.get avatarMaxUploadSizeMb = %v", avatar)
	}
	analytics := setItem(t, got, "analyticsEnabled")
	if Str(analytics, "locked") != "true" || Str(analytics, "lockReason") != "env" || Str(analytics, "source") != "env" {
		t.Fatalf("settings.get analyticsEnabled (set by the estate's environment) = %v", analytics)
	}
	// The branding hashes are listed but internal: no update takes them.
	setItem(t, got, "customLogoHash")
	if Str(got, "runtime.backupVolumeName") == "" || Str(got, "readOnly") != "false" {
		t.Fatalf("settings.get runtime %v, readOnly %v", got["runtime"], got["readOnly"])
	}
	return got
}

// TestSettingsV3_Manager reads and changes the manager scope on manager b:
// the answer of an update is the scope read back, a call is all or
// nothing, keys of other scopes, unknown and internal keys, malformed
// values and a new value on a locked key are refused.
func TestSettingsV3_Manager(t *testing.T) {
	EachSurfaceWith(t, Options{Env: BLocal}, func(t *T) {
		got := setManagerRead(t)
		avatar, analytics := setItem(t, got, "avatarMaxUploadSizeMb"), setItem(t, got, "analyticsEnabled")
		oldAvatar, oldCache := Str(avatar, "value"), setValue(t, got, "frontendCacheMinutes")
		want := setOther(oldAvatar, 7, 6)
		identityCleanup(t, "settings.update", settingUpdate("avatarMaxUploadSizeMb", oldAvatar))
		up := t.Must("settings.update", settingUpdate("avatarMaxUploadSizeMb", want))
		setScope(t, "settings.update", up, "manager", "enableGravatar")
		if it := setItem(t, up, "avatarMaxUploadSizeMb"); Str(it, "value") != want || Str(it, "source") != "db" {
			t.Fatalf("settings.update answers avatarMaxUploadSizeMb = %v, want %s from db", it, want)
		}
		if v := setValue(t, t.Must("settings.get", nil), "avatarMaxUploadSizeMb"); v != want {
			t.Fatalf("settings.get avatarMaxUploadSizeMb = %q after the update to %q", v, want)
		}

		// One bad key refuses the whole call.
		setRefuse(t, "settings.update", map[string]any{"body": map[string]any{
			"avatarMaxUploadSizeMb": setOther(want, 9, 8), "frontendCacheMinutes": "0",
		}}, "frontendCacheMinutes must be at least 1")
		after := t.Must("settings.get", nil)
		if setValue(t, after, "avatarMaxUploadSizeMb") != want || setValue(t, after, "frontendCacheMinutes") != oldCache {
			t.Fatalf("a refused update changed the settings: avatarMaxUploadSizeMb %q (want %q), frontendCacheMinutes %q (want %q)",
				setValue(t, after, "avatarMaxUploadSizeMb"), want, setValue(t, after, "frontendCacheMinutes"), oldCache)
		}

		setRefuse(t, "settings.update", settingUpdate("enableGravatar", "true"),
			"enableGravatar is a environment setting and cannot be updated through manager settings")
		setRefuse(t, "settings.update", settingUpdate("oidcScopes", "openid"),
			"oidcScopes is a authentication setting and cannot be updated through manager settings")
		setRefuse(t, "settings.update", settingUpdate("mcpe2eNoSuchKey", "x"), "unknown setting mcpe2eNoSuchKey")
		setRefuse(t, "settings.update", settingUpdate("customLogoHash", "x"), "unknown setting customLogoHash")
		setRefuse(t, "settings.update", settingUpdate("avatarMaxUploadSizeMb", "abc"), "avatarMaxUploadSizeMb must be a whole number")
		setRefuse(t, "settings.update", settingUpdate("avatarMaxUploadSizeMb", "99"), "avatarMaxUploadSizeMb must be at most 50")
		setRefuse(t, "settings.update", settingUpdate("avatarMaxUploadSizeMb", ""), "avatarMaxUploadSizeMb must be a whole number")
		setRefuse(t, "settings.update", settingUpdate("experimentalFeaturesEnabled", "yes"), "experimentalFeaturesEnabled must be true or false")
		// Every value is a string: a JSON number never reaches Arcane.
		setRefuse(t, "settings.update", map[string]any{"body": map[string]any{"avatarMaxUploadSizeMb": 5}}, "invalid params", "string")

		setCronReset(t, "settings.update", "providerRefreshInterval", got)

		// A locked key: its current value is skipped, a new one refused.
		cur := Str(analytics, "value")
		t.Must("settings.update", settingUpdate("analyticsEnabled", cur))
		other := "true"
		if cur == "true" {
			other = "false"
		}
		setRefuse(t, "settings.update", settingUpdate("analyticsEnabled", other),
			"analyticsEnabled is set by environment variable ARCANE_ANALYTICS_ENABLED and cannot be changed")

		back := t.Must("settings.update", settingUpdate("avatarMaxUploadSizeMb", oldAvatar))
		if v := setValue(t, back, "avatarMaxUploadSizeMb"); v != oldAvatar {
			t.Fatalf("avatarMaxUploadSizeMb = %q after restoring %q", v, oldAvatar)
		}
	})
}

// TestSettingsV3_Authentication reads and changes the authentication scope
// on manager b, where OIDC and LDAP are off. The LDAP case is
// TestUserV3_LdapSync's (user_v3_test.go). The refusals that guard login
// carry every toggle they depend on in the same call, so they are refused
// whatever is stored: no call here can switch local login off.
func TestSettingsV3_Authentication(t *testing.T) {
	EachSurfaceWith(t, Options{Env: BLocal}, func(t *T) {
		got := t.Must("settings.authentication_get", nil)
		setScope(t, "settings.authentication_get", got, "authentication", "avatarMaxUploadSizeMb", "enableGravatar")
		if v := setValue(t, got, "authLocalEnabled"); v != "true" {
			t.Fatalf("authLocalEnabled = %q on manager b", v)
		}
		for _, k := range []string{"oidcClientSecret", "ldapBindPassword"} {
			it := setItem(t, got, k)
			if Str(it, "sensitive") != "true" || (Str(it, "value") != "" && Str(it, "value") != "XXXXXXXXXX") {
				t.Fatalf("settings.authentication_get %s is not masked: %v", k, it)
			}
		}
		oidcOn, ldapOn := setValue(t, got, "oidcEnabled"), setValue(t, got, "ldapEnabled")

		scopes := setItem(t, got, "oidcScopes")
		old, def := Str(scopes, "value"), Str(scopes, "default")
		want := "openid email profile groups"
		if old == want {
			want = "openid email"
		}
		identityCleanup(t, "settings.authentication_update", settingUpdate("oidcScopes", old))
		up := t.Must("settings.authentication_update", settingUpdate("oidcScopes", want))
		setScope(t, "settings.authentication_update", up, "authentication", "avatarMaxUploadSizeMb")
		if v := setValue(t, up, "oidcScopes"); v != want {
			t.Fatalf("settings.authentication_update answers oidcScopes = %q, want %q", v, want)
		}
		// An empty text value resets the key to its default.
		if v := setValue(t, t.Must("settings.authentication_update", settingUpdate("oidcScopes", "")), "oidcScopes"); v != def {
			t.Fatalf("oidcScopes = %q after an empty value, want the default %q", v, def)
		}

		setCronReset(t, "settings.authentication_update", "ldapSyncInterval", got)

		setRefuse(t, "settings.authentication_update", settingUpdate("avatarMaxUploadSizeMb", "5"),
			"avatarMaxUploadSizeMb is a manager setting and cannot be updated through authentication settings")
		setRefuse(t, "settings.authentication_update", map[string]any{"body": map[string]any{"oidcEnabled": "true", "oidcClientId": ""}},
			"oidcClientId is required when oidcEnabled is on")
		// An empty secret clears it only while its provider is off: with
		// OIDC on, Arcane refuses it like a missing one (the note says so).
		// The body carries the secret, so the call is confirmed.
		setWant(t, "an empty oidcClientSecret with OIDC on", t.MustFail("settings.authentication_update", map[string]any{"body": map[string]any{
			"oidcEnabled": "true", "oidcClientId": "mcpe2e-client", "oidcClientSecret": "",
		}}, true), "oidcClientSecret is required when oidcEnabled is on")
		setRefuse(t, "settings.authentication_update", map[string]any{"body": map[string]any{
			"authLocalEnabled": "false", "oidcEnabled": "false", "ldapEnabled": "false",
		}}, "local authentication, OIDC, and LDAP cannot all be disabled")
		after := t.Must("settings.authentication_get", nil)
		if setValue(t, after, "authLocalEnabled") != "true" || setValue(t, after, "oidcEnabled") != oidcOn || setValue(t, after, "ldapEnabled") != ldapOn {
			t.Fatalf("a refused authentication update changed the toggles: %v %v %v",
				setItem(t, after, "authLocalEnabled"), setItem(t, after, "oidcEnabled"), setItem(t, after, "ldapEnabled"))
		}

		back := t.Must("settings.authentication_update", settingUpdate("oidcScopes", old))
		if v := setValue(t, back, "oidcScopes"); v != old {
			t.Fatalf("oidcScopes = %q after restoring %q", v, old)
		}
	})
}

// setEnvRead reads the default environment's settings and checks their
// shape: scope environment, the same list by explicit ID 0, the locked
// projectsDirectory and dockerHost with their variables, the estate's
// trivyNetwork and the sensitive githubToken.
func setEnvRead(t *T) map[string]any {
	t.Helper()
	got := t.Must("settings.environment_get", nil)
	setScope(t, "settings.environment_get", got, "environment", "avatarMaxUploadSizeMb", "authLocalEnabled", "oidcScopes")
	if n := len(SettingsItems(t.Must("settings.environment_get", map[string]any{"environmentId": "0"}))); n != len(SettingsItems(got)) {
		t.Fatalf("settings.environment_get(0) lists %d settings, the default environment %d", n, len(SettingsItems(got)))
	}
	pd := setItem(t, got, "projectsDirectory")
	if Str(pd, "locked") != "true" || Str(pd, "lockReason") != "env" || Str(pd, "envName") != "ARCANE_PROJECTS_DIRECTORY" {
		t.Fatalf("settings.environment_get projectsDirectory = %v", pd)
	}
	if dh := setItem(t, got, "dockerHost"); Str(dh, "envName") != "DOCKER_HOST" || Str(dh, "locked") != "true" {
		t.Fatalf("settings.environment_get dockerHost = %v", dh)
	}
	if v := setValue(t, got, "trivyNetwork"); v != "host" {
		t.Fatalf("trivyNetwork = %q, the estate sets host", v)
	}
	if gh := setItem(t, got, "githubToken"); Str(gh, "sensitive") != "true" {
		t.Fatalf("githubToken is not sensitive: %v", gh)
	}
	return got
}

// TestSettingsV3_Environment reads and changes the settings of manager b's
// own environment (0): the answer of an update is the scope read back, an
// empty text value resets to the default, the masked value of a secret is
// ignored, the job schedules change only through job.schedules_update, and
// the type, path, YAML, scope and lock checks refuse.
func TestSettingsV3_Environment(t *testing.T) {
	EachSurfaceWith(t, Options{Env: BLocal}, func(t *T) {
		got := setEnvRead(t)
		pd, gh := setItem(t, got, "projectsDirectory"), setItem(t, got, "githubToken")

		// An integer key nobody reads but a cleanup job.
		oldDays := setValue(t, got, "upgradeLogRetentionDays")
		days := setOther(oldDays, 5, 4)
		identityCleanup(t, "settings.environment_update", settingUpdate("upgradeLogRetentionDays", oldDays))
		up := t.Must("settings.environment_update", settingUpdate("upgradeLogRetentionDays", days))
		setScope(t, "settings.environment_update", up, "environment", "avatarMaxUploadSizeMb")
		if it := setItem(t, up, "upgradeLogRetentionDays"); Str(it, "value") != days || Str(it, "source") != "db" {
			t.Fatalf("settings.environment_update answers upgradeLogRetentionDays = %v, want %s from db", it, days)
		}

		// An empty text value resets the key to its default.
		suffix := setItem(t, got, "imagePatchSuffix")
		identityCleanup(t, "settings.environment_update", settingUpdate("imagePatchSuffix", Str(suffix, "value")))
		if v := setValue(t, t.Must("settings.environment_update", settingUpdate("imagePatchSuffix", "mcpe2e-settings")), "imagePatchSuffix"); v != "mcpe2e-settings" {
			t.Fatalf("imagePatchSuffix = %q after the update", v)
		}
		if v := setValue(t, t.Must("settings.environment_update", settingUpdate("imagePatchSuffix", "")), "imagePatchSuffix"); v != Str(suffix, "default") {
			t.Fatalf("imagePatchSuffix = %q after an empty value, want the default %q", v, Str(suffix, "default"))
		}

		setEnvSecret(t, "githubToken", Str(gh, "value"), nil)
		setEnvSecret(t, "trivyServerToken", setValue(t, got, "trivyServerToken"), func() { setTrivyURL(t, setValue(t, got, "trivyServerUrl")) })
		setEnvCron(t, got)

		setRefuse(t, "settings.environment_update", settingUpdate("avatarMaxUploadSizeMb", "5"),
			"avatarMaxUploadSizeMb is a manager setting and cannot be updated through environment settings")
		setRefuse(t, "settings.environment_update", settingUpdate("oidcScopes", "openid"),
			"oidcScopes is a authentication setting and cannot be updated through environment settings")
		setRefuse(t, "settings.environment_update", settingUpdate("upgradeLogRetentionDays", "-1"), "upgradeLogRetentionDays must be at least 0")
		setRefuse(t, "settings.environment_update", settingUpdate("metricsSampleInterval", "5"), "metricsSampleInterval must be at least 10")
		setRefuse(t, "settings.environment_update", settingUpdate("toolsImageVersion", "v2"), "toolsImageVersion must be latest or a release version")
		setRefuse(t, "settings.environment_update", settingUpdate("trivyConfig", "not: [yaml"), "trivyConfig must be a YAML mapping")
		setRefuse(t, "settings.environment_update", settingUpdate("trivyConfig", "- a"), "trivyConfig must be a YAML mapping")
		setRefuse(t, "settings.environment_update", settingUpdate("buildsDirectory", "relative/dir"), "builds directory must be an absolute path")
		setRefuse(t, "settings.environment_update", settingUpdate("projectsDirectory", "relative/dir"),
			"projectsDirectory must be an absolute path starting with '/'")
		// The locked projects directory: the current value passes, another
		// one is refused. /tmp exists, so Arcane's readability check (which
		// creates a missing directory) leaves nothing behind.
		t.Must("settings.environment_update", settingUpdate("projectsDirectory", Str(pd, "value")))
		setRefuse(t, "settings.environment_update", settingUpdate("projectsDirectory", "/tmp"),
			"projectsDirectory is set by environment variable ARCANE_PROJECTS_DIRECTORY and cannot be changed")

		after := t.Must("settings.environment_get", nil)
		for key, want := range map[string]string{
			"upgradeLogRetentionDays": days, "trivyConfig": setValue(t, got, "trivyConfig"),
			"buildsDirectory": setValue(t, got, "buildsDirectory"), "projectsDirectory": Str(pd, "value"),
		} {
			if v := setValue(t, after, key); v != want {
				t.Fatalf("%s = %q after the refusals, want %q", key, v, want)
			}
		}
		back := t.Must("settings.environment_update", settingUpdate("upgradeLogRetentionDays", oldDays))
		if v := setValue(t, back, "upgradeLogRetentionDays"); v != oldDays {
			t.Fatalf("upgradeLogRetentionDays = %q after restoring %q", v, oldDays)
		}
	})
}

// setEnvSecret checks a masked secret on the default environment, key
// (empty on the estate): set, read back masked, the mask sent back keeps
// it, while runs with the secret stored, and an empty value clears it. Not
// depotToken, which an empty value keeps. Every call that carries the key
// asks for confirmation (a value replaces a secret no action reads back, an
// empty one clears it): without confirm it is refused and nothing changes.
func setEnvSecret(t *T, key, old string, stored func()) {
	t.Helper()
	if old != "" {
		t.Fatalf("%s of manager b is set (%q): the scenario would lose it", key, old)
	}
	t.Cleanup("settings.environment_update", settingUpdate(key, ""))
	setWant(t, key+" without confirm", t.MustFail("settings.environment_update", settingUpdate(key, "mcpe2e-not-a-token"), false),
		"is destructive when body."+key+" is passed", "replaces the stored secret")
	if v := setValue(t, t.Must("settings.environment_get", nil), key); v != "" {
		t.Fatalf("%s = %q after an unconfirmed update, want it untouched", key, v)
	}
	set := t.MustConfirm("settings.environment_update", settingUpdate(key, "mcpe2e-not-a-token"))
	if it := setItem(t, set, key); Str(it, "value") != "XXXXXXXXXX" || Str(it, "sensitive") != "true" {
		t.Fatalf("%s after the update = %v, want the mask", key, it)
	}
	if v := setValue(t, t.MustConfirm("settings.environment_update", settingUpdate(key, "XXXXXXXXXX")), key); v != "XXXXXXXXXX" {
		t.Fatalf("%s = %q after sending the mask back, want it kept (masked)", key, v)
	}
	if stored != nil {
		stored()
	}
	if v := setValue(t, t.MustConfirm("settings.environment_update", settingUpdate(key, "")), key); v != "" {
		t.Fatalf("%s = %q after an empty value, want it cleared", key, v)
	}
}

// setTrivyURL changes trivyServerUrl while a trivyServerToken is stored:
// refused alone and accepted with the token in the same call, as the text
// of settings.environment_update says. An empty value clears the URL.
func setTrivyURL(t *T, old string) {
	t.Helper()
	if old != "" {
		t.Fatalf("trivyServerUrl of manager b is set (%q), want it empty", old)
	}
	const url = "http://trivy.mcpe2e.invalid:4954"
	identityCleanup(t, "settings.environment_update", settingUpdate("trivyServerUrl", ""))
	setRefuse(t, "settings.environment_update", settingUpdate("trivyServerUrl", url),
		"Changing Trivy server URL requires re-entering the trivyServerToken")
	set := t.MustConfirm("settings.environment_update", map[string]any{"body": map[string]any{
		"trivyServerUrl": url, "trivyServerToken": "mcpe2e-other-token",
	}})
	if setValue(t, set, "trivyServerUrl") != url || setValue(t, set, "trivyServerToken") != "XXXXXXXXXX" {
		t.Fatalf("trivyServerUrl with its token = %v, %v", setItem(t, set, "trivyServerUrl"), setItem(t, set, "trivyServerToken"))
	}
	if v := setValue(t, t.Must("settings.environment_update", settingUpdate("trivyServerUrl", "")), "trivyServerUrl"); v != "" {
		t.Fatalf("trivyServerUrl = %q after an empty value, want it cleared", v)
	}
}

// setJobSchedules are the environment keys only job.schedules_update
// changes (Arcane v3.5.0, settings/service.go jobScheduleKeys).
var setJobSchedules = []string{
	"environmentHealthInterval", "eventCleanupInterval", "expiredSessionsCleanupInterval", "autoUpdateInterval",
	"dockerClientRefreshInterval", "pollingInterval", "scheduledPruneInterval", "vulnerabilityScanInterval",
	"imageAutoPatchInterval", "autoHealInterval",
}

// setJobSchedule is Arcane's refusal of a job's interval in a settings
// update.
func setJobSchedule(key string) string {
	return key + " is a job schedule and must be updated through job schedules"
}

// setCronReset checks a cron key a settings update does take (unlike the
// environment's job intervals, setEnvCron): another hourly expression is
// stored, a malformed one refused, and an empty value goes back to the
// default. got is the scope as it was read, whose value comes back at the end.
func setCronReset(t *T, id, key string, got map[string]any) {
	t.Helper()
	it := setItem(t, got, key)
	old, def := Str(it, "value"), Str(it, "default")
	want := "58 * * * *"
	if old == want {
		want = "57 * * * *"
	}
	identityCleanup(t, id, settingUpdate(key, old))
	if v := setValue(t, t.Must(id, settingUpdate(key, want)), key); v != want {
		t.Fatalf("%s answers %s = %q, want %q", id, key, v, want)
	}
	setRefuse(t, id, settingUpdate(key, "* * * *"), "400", key+" must be a valid cron expression")
	if v := setValue(t, t.Must(id, settingUpdate(key, "")), key); v != def || v == want {
		t.Fatalf("%s = %q after an empty value, want the default %q", key, v, def)
	}
	if v := setValue(t, t.Must(id, settingUpdate(key, old)), key); v != old {
		t.Fatalf("%s = %q after restoring %q", key, v, old)
	}
}

// setEnvCron checks the job intervals settings.environment_get lists:
// settings.environment_update refuses each, even with its current value, a
// valid one or an empty one, and saves nothing else of the body, while
// job.schedules_update changes the one whose job is off on the estate
// (scheduledPruneInterval, scheduledPruneEnabled false), which
// settings.environment_get then reads, and refuses a malformed expression.
func setEnvCron(t *T, got map[string]any) {
	t.Helper()
	if v := setValue(t, got, "scheduledPruneEnabled"); v != "false" {
		t.Fatalf("scheduledPruneEnabled = %q on manager b: changing its interval would schedule a prune", v)
	}
	for _, key := range setJobSchedules {
		setRefuse(t, "settings.environment_update", settingUpdate(key, setValue(t, got, key)), "400", setJobSchedule(key))
	}
	const key = "scheduledPruneInterval"
	old := setValue(t, got, key)
	want := "@daily"
	if old == want {
		want = "@weekly"
	}
	setRefuse(t, "settings.environment_update", settingUpdate(key, ""), "400", setJobSchedule(key))
	read := func() map[string]any { return t.Must("settings.environment_get", nil) }
	days := setValue(t, read(), "upgradeLogRetentionDays")
	setRefuse(t, "settings.environment_update", map[string]any{"body": map[string]any{
		key: want, "upgradeLogRetentionDays": setOther(days, 9, 8),
	}}, "400", setJobSchedule(key))
	if after := read(); setValue(t, after, key) != old || setValue(t, after, "upgradeLogRetentionDays") != days {
		t.Fatalf("a refused job schedule changed the settings: %v, %v", setItem(t, after, key), setItem(t, after, "upgradeLogRetentionDays"))
	}

	identityCleanup(t, "job.schedules_update", map[string]any{key: old})
	if v := Str(t.Must("job.schedules_update", map[string]any{key: want}), key); v != want {
		t.Fatalf("job.schedules_update answers %s = %q, want %q", key, v, want)
	}
	if v := setValue(t, read(), key); v != want {
		t.Fatalf("settings.environment_get %s = %q after job.schedules_update to %q", key, v, want)
	}
	setRefuse(t, "job.schedules_update", map[string]any{key: "* * * *"}, "400", "invalid cron expression for "+key)
	if v := Str(t.Must("job.schedules_update", map[string]any{key: old}), key); v != old {
		t.Fatalf("job.schedules_update answers %s = %q after restoring %q", key, v, old)
	}
}

// TestSettingsV3_Remote reads the settings of manager a's remote
// environments, which the manager proxies to each agent, changes one key of
// the estate agent's own copy and restores it, and reads the public
// settings of the manager and of the agent.
func TestSettingsV3_Remote(t *testing.T) {
	EachSurface(t, func(t *T) {
		agent := sysEnvID(t, Agent)
		for _, e := range []Env{Agent, Edge, Swarm, Podman} {
			id := sysEnvID(t, e)
			got := t.Must("settings.environment_get", map[string]any{"environmentId": id})
			setScope(t, "settings.environment_get("+e.Role+")", got, "environment", "avatarMaxUploadSizeMb", "authLocalEnabled")
			if pd := setItem(t, got, "projectsDirectory"); Str(pd, "envName") != "ARCANE_PROJECTS_DIRECTORY" {
				t.Fatalf("settings.environment_get(%s) projectsDirectory = %v", e.Role, pd)
			}
		}
		setRefuse(t, "settings.environment_get", map[string]any{"environmentId": "00000000-0000-4000-8000-00000005e771"}, "404", "environment not found")
		setRefuse(t, "settings.environment_get", map[string]any{"environmentId": "0," + agent},
			"environmentId names one environment, and a comma lists several")

		got := t.Must("settings.environment_get", map[string]any{"environmentId": agent})
		oldDays := setValue(t, got, "upgradeLogRetentionDays")
		days := setOther(oldDays, 6, 5)
		identityCleanup(t, "settings.environment_update", map[string]any{"environmentId": agent, "body": map[string]any{"upgradeLogRetentionDays": oldDays}})
		up := t.Must("settings.environment_update", map[string]any{"environmentId": agent, "body": map[string]any{"upgradeLogRetentionDays": days}})
		setScope(t, "settings.environment_update(agent)", up, "environment", "avatarMaxUploadSizeMb")
		if v := setValue(t, up, "upgradeLogRetentionDays"); v != days {
			t.Fatalf("settings.environment_update(agent) answers upgradeLogRetentionDays = %q, want %q", v, days)
		}
		// The manager refuses another scope before the proxy; the agent
		// refuses its locked key and its job schedules, and the manager
		// answers with the agent's status and detail as they are.
		setRefuse(t, "settings.environment_update", map[string]any{"environmentId": agent, "body": map[string]any{"avatarMaxUploadSizeMb": "5"}},
			"avatarMaxUploadSizeMb is a manager setting and cannot be updated through environment settings")
		locked := t.MustFail("settings.environment_update", map[string]any{"environmentId": agent, "body": map[string]any{"projectsDirectory": "/tmp"}}, false)
		setWant(t, "the agent's refusal of its locked key", locked, "400 Bad Request: ", "ARCANE_PROJECTS_DIRECTORY")
		if strings.Contains(locked, "environment returned error") {
			t.Fatalf("the agent's refusal arrives nested in the manager's: %s", locked)
		}
		setRefuse(t, "settings.environment_update", map[string]any{"environmentId": agent, "body": map[string]any{"autoUpdateInterval": "0 4 * * *"}},
			"400 Bad Request: "+setJobSchedule("autoUpdateInterval"))
		if v := setValue(t, t.Must("settings.environment_get", map[string]any{"environmentId": agent}), "projectsDirectory"); v != setValue(t, got, "projectsDirectory") {
			t.Fatalf("the agent's projectsDirectory = %q after the refusal", v)
		}
		back := t.Must("settings.environment_update", map[string]any{"environmentId": agent, "body": map[string]any{"upgradeLogRetentionDays": oldDays}})
		if v := setValue(t, back, "upgradeLogRetentionDays"); v != oldDays {
			t.Fatalf("the agent's upgradeLogRetentionDays = %q after restoring %q", v, oldDays)
		}

		// Public settings: an API key is not a session there, so manager a
		// answers the public keys only; the agent answers its sudo user's
		// (non-admin) ones. No secret either way.
		pub := t.Must("settings.public", map[string]any{"environmentId": "0"})
		if FindItem(SettingsItems(pub), "key", "authLocalEnabled") == nil || FindItem(SettingsItems(pub), "key", "enableGravatar") != nil {
			t.Fatalf("settings.public(0) is not the public set: %v", pub)
		}
		if rt, _ := pub["runtime"].(map[string]any); rt["backupVolumeName"] != nil {
			t.Fatalf("settings.public runtime exposes backupVolumeName: %v", pub["runtime"])
		}
		setNoSecret(t, "settings.public(0)", pub)
		remote := t.Must("settings.public", map[string]any{"environmentId": agent})
		if FindItem(SettingsItems(remote), "key", "enableGravatar") == nil {
			t.Fatalf("settings.public(agent) has no enableGravatar: %v", remote)
		}
		setNoSecret(t, "settings.public(agent)", remote)
	})
}

// setCategoryIDs are the categories an administrator sees, in Arcane's
// order (v3.4.1, settings search service; metrics since v3.4.0).
var setCategoryIDs = []string{
	"storage", "docker", "users", "jobschedule", "activity", "metrics", "build", "authentication", "security",
	"notifications", "apikeys", "s3destinations", "systembackups", "webhooks", "timeouts", "tunnel",
}

// setIDs are the id fields of items.
func setIDs(items []map[string]any) []string {
	out := make([]string, 0, len(items))
	for _, it := range items {
		out = append(out, Str(it, "id"))
	}
	return out
}

// setResults are the results of a settings.search answer.
func setResults(data map[string]any) []map[string]any {
	return Items(map[string]any{"items": data["results"]})
}

// setDiscoveryAdmin lists the categories and searches them as the
// administrator: every category in Arcane's order, the query trimmed and
// lower-cased, results by relevance, internal keys never found, a blank
// query refused by Arcane and a missing one by this server.
func setDiscoveryAdmin(t *T) {
	t.Helper()
	cats := Items(t.Must("settings.categories", nil))
	if got := setIDs(cats); !slices.Equal(got, setCategoryIDs) {
		t.Fatalf("settings.categories as admin = %v, want %v", got, setCategoryIDs)
	}
	for _, c := range cats {
		if Str(c, "title") == "" || Str(c, "url") == "" {
			t.Fatalf("settings.categories item without title or url: %v", c)
		}
	}
	if users := FindItem(cats, "id", "users"); FindItem(Items(map[string]any{"items": users["settings"]}), "key", "enableGravatar") == nil {
		t.Fatalf("category users has no enableGravatar: %v", users)
	}

	found := t.Must("settings.search", map[string]any{"query": "  GraVatar "})
	res := setResults(found)
	if Str(found, "query") != "gravatar" || Str(found, "count") != "1" || len(res) != 1 || Str(res[0], "id") != "users" {
		t.Fatalf("settings.search(gravatar) = %v", found)
	}
	if FindItem(Items(map[string]any{"items": res[0]["matchingSettings"]}), "key", "enableGravatar") == nil {
		t.Fatalf("settings.search(gravatar) matches no enableGravatar: %v", res[0])
	}
	timeout := setResults(t.Must("settings.search", map[string]any{"query": "timeout"}))
	if len(timeout) < 3 || Str(timeout[0], "id") != "timeouts" {
		t.Fatalf("settings.search(timeout) = %v", setIDs(timeout))
	}
	for i := 1; i < len(timeout); i++ {
		prev, _ := strconv.ParseFloat(Str(timeout[i-1], "relevanceScore"), 64)
		cur, _ := strconv.ParseFloat(Str(timeout[i], "relevanceScore"), 64)
		if cur > prev {
			t.Fatalf("settings.search(timeout) is not sorted by relevance: %v", timeout)
		}
	}
	// pollingInterval is internal: never found.
	if s := t.Must("settings.search", map[string]any{"query": "polling"}); Str(s, "count") != "0" {
		t.Fatalf("settings.search(polling) = %v", s)
	}
	if s := t.Must("settings.search", map[string]any{"query": "zzzqqq"}); Str(s, "count") != "0" || len(setResults(s)) != 0 {
		t.Fatalf("settings.search(zzzqqq) = %v", s)
	}
	setRefuse(t, "settings.search", map[string]any{"query": "   "}, "Query parameter is required")
	setRefuse(t, "settings.search", map[string]any{}, "invalid params", "query")
}

// TestSettingsV3_Discovery searches the settings and lists their categories
// on manager b, as the administrator and through scoped API keys of the
// scenario's own: categories (and so search results) follow the caller's
// permissions.
func TestSettingsV3_Discovery(t *testing.T) {
	EachSurfaceWith(t, Options{Env: BLocal}, func(t *T) {
		setDiscoveryAdmin(t)

		// A key with only environment-settings:read on environment 0 sees
		// the environment categories (not jobschedule, which also needs
		// jobs:list); a key with an unrelated permission sees none.
		envKey := akCreate(t, map[string]any{"name": setName(t, "envread"), "permissions": []any{akGrant("environment-settings:read", "0")}})
		as := identityAs(t, arcane.Options{APIKey: Str(envKey, "key")})
		want := []string{"storage", "docker", "activity", "metrics", "build", "security", "timeouts", "tunnel"}
		if got := setIDs(Items(as.Must("settings.categories", nil))); !slices.Equal(got, want) {
			t.Fatalf("settings.categories with environment-settings:read = %v, want %v", got, want)
		}
		if s := as.Must("settings.search", map[string]any{"query": "gravatar"}); Str(s, "count") != "0" {
			t.Fatalf("settings.search(gravatar) with environment-settings:read = %v", s)
		}
		if got := setIDs(setResults(as.Must("settings.search", map[string]any{"query": "timeout"}))); slices.Contains(got, "authentication") || !slices.Contains(got, "timeouts") {
			t.Fatalf("settings.search(timeout) with environment-settings:read = %v", got)
		}
		noKey := akCreate(t, map[string]any{"name": setName(t, "events"), "permissions": []any{akGrant("events:list")}})
		none := identityAs(t, arcane.Options{APIKey: Str(noKey, "key")})
		if got := Items(none.Must("settings.categories", nil)); len(got) != 0 {
			t.Fatalf("settings.categories with events:list = %v, want none", setIDs(got))
		}
		if s := none.Must("settings.search", map[string]any{"query": "timeout"}); Str(s, "count") != "0" {
			t.Fatalf("settings.search(timeout) with events:list = %v", s)
		}
	})
}
