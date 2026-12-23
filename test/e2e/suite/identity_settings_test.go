// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"strings"
	"testing"
)

// The server reads are in server_v3_test.go (TestServerV3_*), the app_image
// reads in app_image_v3_test.go (TestAppImage_Reads).

// identitySetting reads one setting, of the default environment or of the
// manager (findSetting).
func identitySetting(t *T, key string) (string, bool) {
	t.Helper()
	v, _, ok := findSetting(t, key)
	return v, ok
}

// identitySetSetting changes one setting where it is kept and restores it
// at the end, confirming the change and the restore when they ask for it
// (apnsEnabled set to false, a secret).
func identitySetSetting(t *T, key, value string) {
	t.Helper()
	old, sc, ok := findSetting(t, key)
	if !ok {
		t.Fatalf("setting %s not found", key)
	}
	if restore := settingUpdate(key, old); settingNeedsConfirm(sc.update, restore) {
		coreCleanup(t, sc.update, restore)
	} else {
		identityCleanup(t, sc.update, restore)
	}
	if params := settingUpdate(key, value); settingNeedsConfirm(sc.update, params) {
		t.MustConfirm(sc.update, params)
	} else {
		t.Must(sc.update, params)
	}
}

// TestIdentity_Settings reads and searches the settings of manager a. The
// updates, which change what other scenarios read, run on manager b in
// settings_v3_test.go.
func TestIdentity_Settings(t *testing.T) {
	EachSurface(t, func(t *T) {
		cats := t.Must("settings.categories", nil)
		if FindItem(Items(cats), "id", "users") == nil {
			t.Fatalf("settings.categories has no users category: %v", cats)
		}
		found := t.Must("settings.search", map[string]any{"query": "gravatar"})
		if !strings.Contains(Str(found, "results"), "enableGravatar") {
			t.Fatalf("settings.search(gravatar) = %v", found)
		}
		pub := t.Must("settings.public", nil)
		if FindItem(SettingsItems(pub), "key", "authLocalEnabled") == nil {
			t.Fatalf("settings.public = %v", pub)
		}
		if FindItem(SettingsItems(pub), "key", "oidcClientSecret") != nil {
			t.Fatal("settings.public exposes oidcClientSecret")
		}
		if v, ok := identitySetting(t, "avatarMaxUploadSizeMb"); !ok || v == "" {
			t.Fatal("findSetting finds no avatarMaxUploadSizeMb")
		}
		// An authentication key: findSetting reads that scope last.
		if v, ok := identitySetting(t, "authLocalEnabled"); !ok || v != "true" {
			t.Fatalf("findSetting(authLocalEnabled) = %q (found %v), want true", v, ok)
		}
	})
}

// The notification scenarios are in notification_v3_test.go (TestNotificationV3).

// identityRelayPort is where arcane-a's APNS_RELAY_URL points
// (http://docker:18990, set in test/e2e/docker-compose.yml).
const identityRelayPort = "18990"

// The push-device scenarios are in mobile_push_v3_test.go (TestMobilePushV3).
