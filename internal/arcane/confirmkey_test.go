// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package arcane_test

import (
	"encoding/hex"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
)

// TestClient_ConfirmKey: the key is PBKDF2 of an API key Arcane generated and
// the server's URL, however the URL is spelled, and of nothing of the login,
// whose password a client that knows the API key could otherwise guess. The
// value was computed with Python's hashlib, so it also holds the iterations
// and what every replica has to agree on. One client only: under -race a
// derivation takes seconds.
func TestClient_ConfirmKey(t *testing.T) {
	c := mustClient(t, arcane.Options{
		BaseURL: "http://arcane.example.com/api/", APIKey: "arc_" + strings.Repeat("0123456789abcdef", 4), Username: "u", Password: "p",
	})
	const want = "3cb9af3814cc42e9e08c44d5cb5ee06f77673cc68bf2da864f26f50018507335"
	for range 2 {
		if got := hex.EncodeToString(c.ConfirmKey()); got != want {
			t.Fatalf("ConfirmKey = %s, want %s", got, want)
		}
	}
}

// TestClient_ConfirmKey_NotFromAWeakCredential: no key is derived from what a
// person may have chosen, a login or a static API key.
func TestClient_ConfirmKey_NotFromAWeakCredential(t *testing.T) {
	digits := strings.Repeat("0123456789abcdef", 4)
	for name, opts := range map[string]arcane.Options{
		"login":                {Username: "u", Password: "p"},
		"static key":           {APIKey: "arc_static"},
		"static key and login": {APIKey: "arc_static", Username: "u", Password: "p"},
		"not hexadecimal":      {APIKey: "arc_" + strings.Repeat("z", 64)},
		"too short":            {APIKey: "arc_" + digits[2:]},
		"too long":             {APIKey: "arc_" + digits + "00"},
		"no prefix":            {APIKey: digits},
	} {
		opts.BaseURL = "http://arcane.example.com"
		if key := mustClient(t, opts).ConfirmKey(); key != nil {
			t.Errorf("%s: ConfirmKey = %x, want none", name, key)
		}
	}
}
