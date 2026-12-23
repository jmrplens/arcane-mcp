// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package config_test

import (
	"maps"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/config"
)

// keyShapeWarning is the stdio line about an ARCANE_API_KEY that does not
// look like an Arcane key.
const keyShapeWarning = "ARCANE_API_KEY does not look like an Arcane API key: Arcane keys start with arc_ and have at least 12 characters (the ones Arcane generates are arc_ and 64 hex digits). The server starts anyway and Arcane decides. If every call answers 401, check the key."

func init() {
	configKeys = append(configKeys, "ARCANE_MCP_HTTP_ARCANE_NETWORKS", "ARCANE_MCP_HTTP_MAX_API_KEYS_PER_CLIENT")
}

// TestLoad_EndpointMode_StartsWithNothingButAnAddress: HTTP without
// ARCANE_URL, a credential or a token starts, as endpoint mode, checking
// keys as apikey mode does, with the default network list and the one
// default environment.
func TestLoad_EndpointMode_StartsWithNothingButAnAddress(t *testing.T) {
	for _, tc := range []struct {
		name string
		env  map[string]string
		args []string
	}{
		{name: "flag", args: []string{"--http", "127.0.0.1:0"}},
		{name: "variable", env: map[string]string{"ARCANE_MCP_HTTP_ADDR": ":8080"}},
		{name: "apikey named", env: map[string]string{"ARCANE_MCP_HTTP_ADDR": ":8080", "ARCANE_MCP_HTTP_AUTH": "apikey"}},
		{name: "apikey flag", args: []string{"--http", ":8080", "--http-auth", "apikey"}},
		{name: "one environment and networks", env: map[string]string{"ARCANE_MCP_HTTP_ADDR": ":8080", "ARCANE_ENVIRONMENT_ID": "3", "ARCANE_MCP_HTTP_ARCANE_NETWORKS": "private, 203.0.113.0/24"}},
		{name: "networks flag", args: []string{"--http", ":8080", "--http-arcane-networks", "loopback"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			isolate(t, tc.env, "")
			c, err := config.Load(tc.args)
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if !c.HTTPEndpoint || c.HTTPAuth != config.HTTPAuthAPIKey || c.ArcaneURL != "" || len(c.Instances) != 0 || len(c.Warnings) != 0 {
				t.Fatalf("config = %+v", c)
			}
			wantEnv := "0"
			if tc.env["ARCANE_ENVIRONMENT_ID"] != "" {
				wantEnv = tc.env["ARCANE_ENVIRONMENT_ID"]
			}
			if c.EnvironmentID != wantEnv {
				t.Errorf("EnvironmentID = %q, want %q", c.EnvironmentID, wantEnv)
			}
			p, err := c.NetworkPolicy()
			if err != nil {
				t.Fatal(err)
			}
			want := map[string]string{"flag": "public", "variable": "public", "apikey named": "public", "apikey flag": "public", "one environment and networks": "private,203.0.113.0/24", "networks flag": "loopback"}[tc.name]
			if p.String() != want {
				t.Errorf("networks = %q, want %q", p.String(), want)
			}
		})
	}
}

// TestLoad_EndpointMode_Refusals: what endpoint mode cannot run with, each
// refused with the setting named, all at once.
func TestLoad_EndpointMode_Refusals(t *testing.T) {
	for _, tc := range []struct {
		name string
		env  map[string]string
		args []string
		want string
	}{
		{"token mode named", map[string]string{"ARCANE_MCP_HTTP_AUTH": "token"}, nil, "ARCANE_MCP_HTTP_AUTH=token cannot be used without ARCANE_URL"},
		{"token mode flag", nil, []string{"--http-auth", "token"}, "ARCANE_MCP_HTTP_AUTH=token cannot be used without ARCANE_URL"},
		{"a shared token", map[string]string{"ARCANE_MCP_HTTP_TOKEN": strings.Repeat("t", 40)}, nil, "ARCANE_MCP_HTTP_TOKEN cannot be used without ARCANE_URL"},
		{"an operator key", map[string]string{"ARCANE_API_KEY": "arc_0123456789abcdef"}, nil, "ARCANE_API_KEY, ARCANE_USERNAME and ARCANE_PASSWORD cannot be used"},
		{"a login", map[string]string{"ARCANE_USERNAME": "u", "ARCANE_PASSWORD": "p"}, nil, "ARCANE_API_KEY, ARCANE_USERNAME and ARCANE_PASSWORD cannot be used"},
		{"half a login", map[string]string{"ARCANE_PASSWORD": "p"}, nil, "ARCANE_API_KEY, ARCANE_USERNAME and ARCANE_PASSWORD cannot be used"},
		{"skip TLS verify", map[string]string{"ARCANE_SKIP_TLS_VERIFY": "true"}, nil, "ARCANE_SKIP_TLS_VERIFY cannot be used"},
		{"skip TLS verify flag", nil, []string{"--skip-tls-verify"}, "ARCANE_SKIP_TLS_VERIFY cannot be used"},
		{"an instance choice", map[string]string{"ARCANE_MCP_INSTANCE": "home"}, nil, "ARCANE_MCP_INSTANCE cannot be used"},
		{"an environment list", map[string]string{"ARCANE_ENVIRONMENT_ID": "home=1"}, nil, "ARCANE_ENVIRONMENT_ID cannot be a name=id list"},
		{"an environment with a dot segment", map[string]string{"ARCANE_ENVIRONMENT_ID": ".."}, nil, `ARCANE_ENVIRONMENT_ID has the segment ".."`},
		{"an environment with a comma", map[string]string{"ARCANE_ENVIRONMENT_ID": "0,2"}, nil, "ARCANE_ENVIRONMENT_ID has a comma"},
		{"bad networks", map[string]string{"ARCANE_MCP_HTTP_ARCANE_NETWORKS": "intranet"}, nil, "ARCANE_MCP_HTTP_ARCANE_NETWORKS: "},
		{"bad networks flag", nil, []string{"--http-arcane-networks", "10.0.0.0/40"}, "ARCANE_MCP_HTTP_ARCANE_NETWORKS: "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := map[string]string{"ARCANE_MCP_HTTP_ADDR": ":8080"}
			maps.Copy(env, tc.env)
			isolate(t, env, "")
			_, err := config.Load(tc.args)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Load = %v, want %q", err, tc.want)
			}
			if strings.Contains(err.Error(), "ARCANE_URL is required") || strings.Contains(err.Error(), "=apikey") {
				t.Errorf("the refusal also says %v", err)
			}
		})
	}
	isolate(t, map[string]string{"ARCANE_MCP_HTTP_ADDR": ":8080", "ARCANE_MCP_HTTP_AUTH": "token", "ARCANE_API_KEY": "k", "ARCANE_SKIP_TLS_VERIFY": "on"}, "")
	if _, err := config.Load(nil); err == nil || strings.Count(err.Error(), "cannot be used") != 3 {
		t.Errorf("Load = %v, want the three refusals at once", err)
	}
}

// TestLoad_ArcaneNetworks_OnlyInEndpointMode: an HTTP server with ARCANE_URL
// refuses the list it would ignore; stdio names it in the HTTP-only warning.
func TestLoad_ArcaneNetworks_OnlyInEndpointMode(t *testing.T) {
	isolate(t, map[string]string{"ARCANE_URL": "http://a", "ARCANE_MCP_HTTP_ARCANE_NETWORKS": "private"}, "")
	if _, err := config.Load([]string{"--http", ":8080"}); err == nil || !strings.Contains(err.Error(), "applies only to endpoint mode") {
		t.Errorf("Load over HTTP with ARCANE_URL = %v", err)
	}
	isolate(t, map[string]string{"ARCANE_URL": "http://a", "ARCANE_API_KEY": "arc_0123456789abcdef", "ARCANE_MCP_HTTP_ARCANE_NETWORKS": "nonsense"}, "")
	c, err := config.Load(nil)
	if err != nil || c.HTTPEndpoint || len(c.Warnings) != 1 || !strings.Contains(c.Warnings[0], "ARCANE_MCP_HTTP_ARCANE_NETWORKS") {
		t.Errorf("stdio: %+v, %v", c, err)
	}
}

// TestLoad_EndpointMode_NotWithAURL: ARCANE_URL keeps the configured modes.
func TestLoad_EndpointMode_NotWithAURL(t *testing.T) {
	isolate(t, map[string]string{"ARCANE_URL": "http://a"}, "")
	c, err := config.Load([]string{"--http", ":8080"})
	if err != nil || c.HTTPEndpoint || c.HTTPAuth != config.HTTPAuthToken {
		t.Fatalf("%+v %v", c, err)
	}
	isolate(t, nil, "")
	if _, err = config.Load(nil); err == nil || !strings.Contains(err.Error(), "ARCANE_URL is required") {
		t.Errorf("stdio without ARCANE_URL = %v", err)
	}
}

// TestLoad_CredentialWarnings: the stdio key-shape line and the short-token
// line, never refusals; a key Arcane would accept, generated or static, and
// a long token say nothing.
func TestLoad_CredentialWarnings(t *testing.T) {
	for _, tc := range []struct {
		name string
		env  map[string]string
		args []string
		want string
	}{
		{"generated key", map[string]string{"ARCANE_API_KEY": "arc_" + strings.Repeat("a1", 32)}, nil, ""},
		{"short static key", map[string]string{"ARCANE_API_KEY": "arc_short-x!"}, nil, ""},
		{"no prefix", map[string]string{"ARCANE_API_KEY": "0123456789abcdef"}, nil, keyShapeWarning},
		{"eleven characters", map[string]string{"ARCANE_API_KEY": "arc_1234567"}, nil, keyShapeWarning},
		{"login only", map[string]string{"ARCANE_USERNAME": "u", "ARCANE_PASSWORD": "p"}, nil, ""},
		{"short token", map[string]string{"ARCANE_MCP_HTTP_TOKEN": strings.Repeat("t", 31)}, []string{"--http", ":8080"}, "ARCANE_MCP_HTTP_TOKEN has 31 characters: a shared token shorter than 32 is easier to guess. Generate one with openssl rand -hex 32"},
		{"token of 32", map[string]string{"ARCANE_MCP_HTTP_TOKEN": strings.Repeat("t", 32)}, []string{"--http", ":8080"}, ""},
		{"short key over HTTP", map[string]string{"ARCANE_API_KEY": "k"}, []string{"--http", ":8080"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := map[string]string{"ARCANE_URL": "http://a"}
			maps.Copy(env, tc.env)
			isolate(t, env, "")
			c, err := config.Load(tc.args)
			if err != nil {
				t.Fatal(err)
			}
			switch {
			case tc.want == "" && len(c.Warnings) != 0:
				t.Errorf("warnings %q, want none", c.Warnings)
			case tc.want != "" && (len(c.Warnings) != 1 || c.Warnings[0] != tc.want):
				t.Errorf("warnings %q, want %q", c.Warnings, tc.want)
			}
			for _, w := range c.Warnings {
				if key := tc.env["ARCANE_API_KEY"]; strings.Contains(w, ";") || (key != "" && strings.Contains(w, key)) {
					t.Errorf("warning %q has a semicolon or the key", w)
				}
			}
		})
	}
}

// TestVariables_ArcaneNetworksBeforeTheServerCard: --help lists the network
// list with the other endpoint and HTTP settings, right before the server
// card's.
func TestVariables_ArcaneNetworksBeforeTheServerCard(t *testing.T) {
	index := map[string]int{}
	for i, v := range config.Variables {
		index[v.Name] = i
	}
	if index["ARCANE_MCP_HTTP_ARCANE_NETWORKS"] != index["ARCANE_MCP_HTTP_SERVER_CARD"]-2 || index["ARCANE_MCP_HTTP_MAX_API_KEYS_PER_CLIENT"] != index["ARCANE_MCP_HTTP_SERVER_CARD"]-1 || index["ARCANE_MCP_HTTP_ARCANE_NETWORKS"] == 0 {
		t.Errorf("ARCANE_MCP_HTTP_ARCANE_NETWORKS at %d, ARCANE_MCP_HTTP_SERVER_CARD at %d", index["ARCANE_MCP_HTTP_ARCANE_NETWORKS"], index["ARCANE_MCP_HTTP_SERVER_CARD"])
	}
}

// TestLoad_MaxAPIKeysPerClient: endpoint mode reads it (default 10, 0 for
// no bound), an HTTP server with ARCANE_URL refuses a value other than the
// default, a negative value and an unreadable one are refused.
func TestLoad_MaxAPIKeysPerClient(t *testing.T) {
	for _, tc := range []struct {
		name string
		env  map[string]string
		args []string
		want int
		err  string
	}{
		{name: "default", env: map[string]string{"ARCANE_MCP_HTTP_ADDR": ":8080"}, want: 10},
		{name: "off", env: map[string]string{"ARCANE_MCP_HTTP_ADDR": ":8080", "ARCANE_MCP_HTTP_MAX_API_KEYS_PER_CLIENT": "0"}, want: 0},
		{name: "flag", env: map[string]string{"ARCANE_MCP_HTTP_ADDR": ":8080"}, args: []string{"--http-max-api-keys-per-client", "3"}, want: 3},
		{name: "negative", env: map[string]string{"ARCANE_MCP_HTTP_ADDR": ":8080", "ARCANE_MCP_HTTP_MAX_API_KEYS_PER_CLIENT": "-1"}, err: "must not be negative"},
		{name: "unreadable", env: map[string]string{"ARCANE_MCP_HTTP_ADDR": ":8080", "ARCANE_MCP_HTTP_MAX_API_KEYS_PER_CLIENT": "ten"}, err: "is not a whole number"},
		{name: "outside endpoint mode", env: map[string]string{"ARCANE_URL": "http://a", "ARCANE_MCP_HTTP_ADDR": ":8080", "ARCANE_MCP_HTTP_MAX_API_KEYS_PER_CLIENT": "3"}, err: "applies only to endpoint mode"},
		{name: "default outside endpoint mode", env: map[string]string{"ARCANE_URL": "http://a", "ARCANE_MCP_HTTP_ADDR": ":8080", "ARCANE_MCP_HTTP_MAX_API_KEYS_PER_CLIENT": "10"}, want: 10},
	} {
		t.Run(tc.name, func(t *testing.T) {
			isolate(t, tc.env, "")
			c, err := config.Load(tc.args)
			if tc.err != "" {
				if err == nil || !strings.Contains(err.Error(), tc.err) {
					t.Fatalf("Load = %v, want %q", err, tc.err)
				}
				return
			}
			if err != nil || c.HTTPMaxAPIKeysPerClient != tc.want {
				t.Fatalf("Load = %v, per client %d, want %d", err, c.HTTPMaxAPIKeysPerClient, tc.want)
			}
		})
	}
}
