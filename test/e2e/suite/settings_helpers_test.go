// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

// SettingsItems is the list of a settings answer: Arcane v3 answers every
// settings read (settings.get, settings.environment_get, settings.public)
// as {settings: [...], runtime, readOnly}, not as {items: [...]}.
func SettingsItems(data map[string]any) []map[string]any {
	return Items(map[string]any{"items": data["settings"]})
}

// settingScope is one of the lists Arcane v3 keeps settings in, with the
// action that reads it and the one that changes it.
type settingScope struct{ get, update string }

// settingScopes are the default environment's settings
// (/api/agents/{id}/settings: autoUpdateExcludedContainers, buildsDirectory,
// enableGravatar...), the manager's (/api/settings: apnsEnabled,
// avatarMaxUploadSizeMb...) and the authentication ones
// (/api/settings/authentication: authLocalEnabled, oidc*, ldap*, global
// admin only), in the order a key is looked for. Each update refuses a key
// of another scope.
var settingScopes = []settingScope{
	{get: "settings.environment_get", update: "settings.environment_update"},
	{get: "settings.get", update: "settings.update"},
	{get: "settings.authentication_get", update: "settings.authentication_update"},
}

// findSetting is the current value of a setting and the scope that keeps
// it.
func findSetting(t *T, key string) (string, settingScope, bool) {
	t.Helper()
	for _, sc := range settingScopes {
		if it := FindItem(SettingsItems(t.Must(sc.get, nil)), "key", key); it != nil {
			return Str(it, "value"), sc, true
		}
	}
	return "", settingScope{}, false
}

// settingUpdate is the arguments of a scope's update that set key to value:
// {body: {key: value}} since Arcane v3, every value a string.
func settingUpdate(key, value string) map[string]any {
	return map[string]any{"body": map[string]any{key: value}}
}

// settingNeedsConfirm reports whether an update with params asks for
// confirmation (DestructiveWhen: a secret of its scope, or settings.update
// turning mobile push off), for a helper that sets or restores a key and is
// not the scenario that checks the refusal.
func settingNeedsConfirm(id string, params map[string]any) bool {
	spec, ok := catalog.Lookup(id)
	return ok && spec.DestructiveFor(params)
}
