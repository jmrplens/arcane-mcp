// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package config

import (
	"flag"
	"strings"
	"testing"
)

// TestFlags_NameTheirVariable: every flag's usage ends with the variable it
// stands for, so a flag can be told HTTP-only by its variable, and an
// "http-" flag is HTTP-only exactly when its variable is (--http itself is
// ARCANE_MCP_HTTP_ADDR, the switch, not an HTTP-only setting).
func TestFlags_NameTheirVariable(t *testing.T) {
	fs, _ := flagSet(&Config{})
	known := map[string]bool{}
	for _, v := range Variables {
		known[v.Name] = true
	}
	fs.VisitAll(func(f *flag.Flag) {
		name := flagVariable(f)
		if !known[name] {
			t.Errorf("flag --%s names %q, which is not one of Variables", f.Name, name)
			return
		}
		if strings.HasPrefix(f.Name, "http-") != IsHTTPOnly(name) {
			t.Errorf("flag --%s (%s): http- prefix and HTTP-only variable disagree", f.Name, name)
		}
	})
	if got := flagVariable(&flag.Flag{Usage: "no variable"}); got != "" {
		t.Errorf("flagVariable without one = %q", got)
	}
}

// The flag shows the setting as a boolean: false only in the hardened mode,
// true for the zero flag the flag package builds to find the default.
func TestPlaintextFlag_String(t *testing.T) {
	for _, tc := range []struct {
		p    *PlaintextHTTP
		want string
	}{
		{nil, "true"},
		{new(PlaintextUnset), "true"},
		{new(PlaintextAllowed), "true"},
		{new(PlaintextRefused), "false"},
	} {
		if got := (plaintextFlag{tc.p}).String(); got != tc.want {
			t.Errorf("String() = %q, want %q", got, tc.want)
		}
	}
}
