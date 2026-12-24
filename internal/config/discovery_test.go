// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package config_test

import (
	"maps"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/config"
)

func init() {
	configKeys = append(configKeys,
		"ARCANE_MCP_HTTP_SERVER_CARD", "ARCANE_MCP_HTTP_DISCOVERY_RATE_LIMIT_RPS", "ARCANE_MCP_HTTP_DISCOVERY_RATE_LIMIT_BURST")
}

// defaultDiscovery is the server card configuration with nothing set.
func defaultDiscovery() config.DiscoveryConfig {
	return config.DiscoveryConfig{
		HTTPDiscoveryRateLimitRPS:   config.DefaultHTTPDiscoveryRateLimitRPS,
		HTTPDiscoveryRateLimitBurst: config.DefaultHTTPDiscoveryRateLimitBurst,
	}
}

func TestLoad_ServerCardSettings(t *testing.T) {
	base := map[string]string{"ARCANE_URL": "http://a", "ARCANE_MCP_HTTP_ADDR": ":8080"}
	tests := []struct {
		name    string
		env     map[string]string
		args    []string
		want    config.DiscoveryConfig
		limited bool
		wantErr string
	}{
		{"defaults", nil, nil, defaultDiscovery(), true, ""},
		{
			"card off",
			map[string]string{"ARCANE_MCP_HTTP_SERVER_CARD": "off"},
			nil,
			config.DiscoveryConfig{DisableServerCard: true, HTTPDiscoveryRateLimitRPS: 20, HTTPDiscoveryRateLimitBurst: 200},
			false, "",
		},
		{
			"rate off",
			map[string]string{"ARCANE_MCP_HTTP_DISCOVERY_RATE_LIMIT_RPS": "0"},
			nil,
			config.DiscoveryConfig{HTTPDiscoveryRateLimitBurst: 200},
			false, "",
		},
		{
			"burst off",
			map[string]string{"ARCANE_MCP_HTTP_DISCOVERY_RATE_LIMIT_BURST": "0"},
			nil,
			config.DiscoveryConfig{HTTPDiscoveryRateLimitRPS: 20},
			false, "",
		},
		{
			"flags win",
			map[string]string{"ARCANE_MCP_HTTP_DISCOVERY_RATE_LIMIT_RPS": "5"},
			[]string{"--http-discovery-rate-limit-rps", "2.5", "--http-discovery-rate-limit-burst", "7"},
			config.DiscoveryConfig{HTTPDiscoveryRateLimitRPS: 2.5, HTTPDiscoveryRateLimitBurst: 7},
			true, "",
		},
		{
			"the maximum itself",
			map[string]string{"ARCANE_MCP_HTTP_DISCOVERY_RATE_LIMIT_RPS": "1000", "ARCANE_MCP_HTTP_DISCOVERY_RATE_LIMIT_BURST": "10000"},
			nil,
			config.DiscoveryConfig{HTTPDiscoveryRateLimitRPS: 1000, HTTPDiscoveryRateLimitBurst: 10000},
			true, "",
		},
		{"unreadable switch", map[string]string{"ARCANE_MCP_HTTP_SERVER_CARD": "maybe"}, nil, config.DiscoveryConfig{}, false, "ARCANE_MCP_HTTP_SERVER_CARD"},
		{"unreadable rate", map[string]string{"ARCANE_MCP_HTTP_DISCOVERY_RATE_LIMIT_RPS": "fast"}, nil, config.DiscoveryConfig{}, false, "ARCANE_MCP_HTTP_DISCOVERY_RATE_LIMIT_RPS"},
		{"unreadable burst", map[string]string{"ARCANE_MCP_HTTP_DISCOVERY_RATE_LIMIT_BURST": "lots"}, nil, config.DiscoveryConfig{}, false, "ARCANE_MCP_HTTP_DISCOVERY_RATE_LIMIT_BURST"},
		{"negative rate", map[string]string{"ARCANE_MCP_HTTP_DISCOVERY_RATE_LIMIT_RPS": "-1"}, nil, config.DiscoveryConfig{}, false, "from 0 (no limit) to 1000"},
		{"rate past the maximum", map[string]string{"ARCANE_MCP_HTTP_DISCOVERY_RATE_LIMIT_RPS": "1001"}, nil, config.DiscoveryConfig{}, false, "from 0 (no limit) to 1000"},
		{"negative burst", map[string]string{"ARCANE_MCP_HTTP_DISCOVERY_RATE_LIMIT_BURST": "-1"}, nil, config.DiscoveryConfig{}, false, "from 0 (no limit) to 10000"},
		{"burst past the maximum", map[string]string{"ARCANE_MCP_HTTP_DISCOVERY_RATE_LIMIT_BURST": "10001"}, nil, config.DiscoveryConfig{}, false, "from 0 (no limit) to 10000"},
		{
			"trusted proxies serve the card's limit",
			map[string]string{"ARCANE_MCP_HTTP_AUTH_MAX_FAILURES": "0", "ARCANE_MCP_HTTP_TRUSTED_PROXIES": "10.0.0.1", "ARCANE_MCP_HTTP_TRUSTED_PROXY_HEADER": "X-Real-IP"},
			nil,
			defaultDiscovery(), true, "",
		},
		{
			"trusted proxies with the card off and no budget",
			map[string]string{"ARCANE_MCP_HTTP_AUTH_MAX_FAILURES": "0", "ARCANE_MCP_HTTP_SERVER_CARD": "off", "ARCANE_MCP_HTTP_TRUSTED_PROXIES": "10.0.0.1", "ARCANE_MCP_HTTP_TRUSTED_PROXY_HEADER": "X-Real-IP"},
			nil,
			config.DiscoveryConfig{},
			false, "ARCANE_MCP_HTTP_SERVER_CARD=off the second",
		},
		{
			"the card off and no budget, without trusted proxies",
			map[string]string{"ARCANE_MCP_HTTP_AUTH_MAX_FAILURES": "0", "ARCANE_MCP_HTTP_SERVER_CARD": "off"},
			nil,
			config.DiscoveryConfig{DisableServerCard: true, HTTPDiscoveryRateLimitRPS: 20, HTTPDiscoveryRateLimitBurst: 200},
			false, "",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := maps.Clone(base)
			maps.Copy(env, tt.env)
			isolate(t, env, "")
			c, err := config.Load(tt.args)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("Load = %v, want an error naming %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if c.DiscoveryConfig != tt.want || c.DiscoveryRateLimited() != tt.limited {
				t.Fatalf("DiscoveryConfig = %+v (limited %v), want %+v (limited %v)", c.DiscoveryConfig, c.DiscoveryRateLimited(), tt.want, tt.limited)
			}
		})
	}
}
