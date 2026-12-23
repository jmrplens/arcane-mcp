// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package harness

import (
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestServerConfig_Environ_EachField: the server's environment passes on
// the variables of the host the test names, leaves out those the host does
// not set, and writes a bound or a timeout only when one is given.
func TestServerConfig_Environ_EachField(t *testing.T) {
	t.Setenv("NO_PROXY", "np")
	t.Setenv("SSL_CERT_DIR", "")
	if err := os.Unsetenv("SSL_CERT_DIR"); err != nil { // t.Setenv restores it
		t.Fatal(err)
	}
	full := ServerConfig{
		ArcaneURL: "http://a", APIKey: "k", Surface: "meta", ReadOnly: true, SafeMode: true,
		Exclude: []string{"x", "y"}, MaxDownloadBytes: 1, Timeout: 1500 * time.Millisecond, LogLevel: "debug",
	}.Environ()
	for _, w := range []string{
		"NO_PROXY=np", "ARCANE_URL=http://a", "ARCANE_API_KEY=k", "ARCANE_MCP_TOOL_SURFACE=meta",
		"ARCANE_MCP_READ_ONLY=true", "ARCANE_MCP_SAFE_MODE=true", "ARCANE_MCP_EXCLUDE_TOOLS=x,y",
		"ARCANE_MCP_MAX_DOWNLOAD_BYTES=1", "ARCANE_MCP_TIMEOUT=1.5s", "ARCANE_MCP_LOG_LEVEL=debug",
	} {
		if !slices.Contains(full, w) {
			t.Errorf("%s missing from %v", w, full)
		}
	}
	empty := ServerConfig{}.Environ()
	for _, kv := range append(slices.Clone(full), empty...) {
		if strings.HasPrefix(strings.ToUpper(kv), "SSL_CERT_DIR=") {
			t.Errorf("a variable the host does not set was passed on: %s", kv)
		}
	}
	for _, kv := range empty {
		if strings.HasPrefix(kv, "ARCANE_") {
			t.Errorf("an empty configuration wrote %s", kv)
		}
	}
}

// TestServerConfig_Environ_HomeAlsoNamesUSERPROFILE: a test's HOME is the
// server's home directory on Windows too, where os.UserHomeDir reads
// USERPROFILE; an explicit USERPROFILE is kept.
func TestServerConfig_Environ_HomeAlsoNamesUSERPROFILE(t *testing.T) {
	cases := []struct {
		name  string
		extra map[string]string
		want  []string
		not   []string
	}{
		{"HOME alone", map[string]string{"HOME": "/h"}, []string{"HOME=/h", "USERPROFILE=/h"}, nil},
		{"both given", map[string]string{"HOME": "/h", "USERPROFILE": "/u"}, []string{"HOME=/h", "USERPROFILE=/u"}, []string{"USERPROFILE=/h"}},
		{"neither", nil, nil, []string{"HOME=/h", "USERPROFILE=/h"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("USERPROFILE", "")
			env := ServerConfig{Extra: c.extra}.Environ()
			for _, w := range c.want {
				if !slices.Contains(env, w) {
					t.Errorf("%s missing from %v", w, env)
				}
			}
			for _, n := range c.not {
				if slices.Contains(env, n) {
					t.Errorf("%s in %v", n, env)
				}
			}
		})
	}
}
