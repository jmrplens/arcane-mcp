// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package config

import (
	"errors"
	"flag"
	"fmt"
	"math"
	"slices"
	"strconv"
)

// Defaults and bounds of the server card settings (gitlab-mcp-server's
// discovery rate limit: the same defaults and maxima).
const (
	// DefaultHTTPDiscoveryRateLimitRPS is
	// ARCANE_MCP_HTTP_DISCOVERY_RATE_LIMIT_RPS: requests a second one client
	// address may make for the server card.
	DefaultHTTPDiscoveryRateLimitRPS = 20
	// DefaultHTTPDiscoveryRateLimitBurst is
	// ARCANE_MCP_HTTP_DISCOVERY_RATE_LIMIT_BURST: that bucket's size.
	DefaultHTTPDiscoveryRateLimitBurst = 200
	// MaxHTTPDiscoveryRateLimitRPS and MaxHTTPDiscoveryRateLimitBurst are
	// the highest values accepted.
	MaxHTTPDiscoveryRateLimitRPS   = 1000
	MaxHTTPDiscoveryRateLimitBurst = 10000
)

// DiscoveryConfig is the part of Config about the SEP-2127 server card
// served over HTTP (/server-card and /mcp/server-card).
type DiscoveryConfig struct {
	// DisableServerCard does not serve the card (ARCANE_MCP_HTTP_SERVER_CARD
	// =off): both paths answer 404.
	DisableServerCard bool
	// HTTPDiscoveryRateLimitRPS and HTTPDiscoveryRateLimitBurst are the
	// token bucket of each client address on the card's paths; either 0
	// turns the limit off.
	HTTPDiscoveryRateLimitRPS   float64
	HTTPDiscoveryRateLimitBurst int
}

// defaultDiscovery is DiscoveryConfig with nothing set.
func defaultDiscovery() DiscoveryConfig {
	return DiscoveryConfig{
		HTTPDiscoveryRateLimitRPS:   DefaultHTTPDiscoveryRateLimitRPS,
		HTTPDiscoveryRateLimitBurst: DefaultHTTPDiscoveryRateLimitBurst,
	}
}

// discoveryVariables document DiscoveryConfig; --help lists them after the
// HTTP authentication settings, before the listener's.
var discoveryVariables = []Variable{
	{"ARCANE_MCP_HTTP_SERVER_CARD", "true", "serve the SEP-2127 server card (identity and how to connect, nothing about Arcane) at /server-card and /mcp/server-card (on/off)"},
	{"ARCANE_MCP_HTTP_DISCOVERY_RATE_LIMIT_RPS", strconv.Itoa(DefaultHTTPDiscoveryRateLimitRPS), "requests a second one client address may make for the server card; refused with 429 (0: no limit)"},
	{"ARCANE_MCP_HTTP_DISCOVERY_RATE_LIMIT_BURST", strconv.Itoa(DefaultHTTPDiscoveryRateLimitBurst), "server card requests one client address may make at once (0: no limit)"},
}

func init() {
	at := len(Variables)
	for i, v := range Variables {
		if v.Name == "ARCANE_MCP_HTTP_TLS_CERT" {
			at = i
			break
		}
	}
	Variables = slices.Insert(Variables, at, discoveryVariables...)
}

// discoveryFromEnvironment reads DiscoveryConfig; a value that cannot be
// read is an error.
func discoveryFromEnvironment() (DiscoveryConfig, error) {
	c := defaultDiscovery()
	on, err := envSwitch("ARCANE_MCP_HTTP_SERVER_CARD", true)
	errs := []error{err}
	c.DisableServerCard = !on
	c.HTTPDiscoveryRateLimitRPS, err = envFloat("ARCANE_MCP_HTTP_DISCOVERY_RATE_LIMIT_RPS", DefaultHTTPDiscoveryRateLimitRPS)
	errs = append(errs, err)
	n, err := envInt("ARCANE_MCP_HTTP_DISCOVERY_RATE_LIMIT_BURST", DefaultHTTPDiscoveryRateLimitBurst)
	c.HTTPDiscoveryRateLimitBurst = int(n)
	errs = append(errs, err)
	return c, errors.Join(errs...)
}

// bindDiscoveryFlags adds the flags of the rate limit to fs;
// ARCANE_MCP_HTTP_SERVER_CARD has none, like ARCANE_MCP_ICONS.
func bindDiscoveryFlags(fs *flag.FlagSet, c *DiscoveryConfig) {
	fs.Float64Var(&c.HTTPDiscoveryRateLimitRPS, "http-discovery-rate-limit-rps", c.HTTPDiscoveryRateLimitRPS, "requests a second one client address may make for the server card, 0 for no limit (ARCANE_MCP_HTTP_DISCOVERY_RATE_LIMIT_RPS)")
	fs.IntVar(&c.HTTPDiscoveryRateLimitBurst, "http-discovery-rate-limit-burst", c.HTTPDiscoveryRateLimitBurst, "server card requests one client address may make at once, 0 for no limit (ARCANE_MCP_HTTP_DISCOVERY_RATE_LIMIT_BURST)")
}

// validateDiscovery checks the rate limit's numbers: zero is off, a negative
// value or one past the maximum is refused.
func (c *Config) validateDiscovery() []error {
	var errs []error
	rps := c.HTTPDiscoveryRateLimitRPS
	if rps < 0 || rps > MaxHTTPDiscoveryRateLimitRPS || math.IsNaN(rps) || math.IsInf(rps, 0) {
		errs = append(errs, fmt.Errorf("ARCANE_MCP_HTTP_DISCOVERY_RATE_LIMIT_RPS must be a number from 0 (no limit) to %d", MaxHTTPDiscoveryRateLimitRPS))
	}
	if b := c.HTTPDiscoveryRateLimitBurst; b < 0 || b > MaxHTTPDiscoveryRateLimitBurst {
		errs = append(errs, fmt.Errorf("ARCANE_MCP_HTTP_DISCOVERY_RATE_LIMIT_BURST must be from 0 (no limit) to %d", MaxHTTPDiscoveryRateLimitBurst))
	}
	return errs
}

// DiscoveryRateLimited reports whether the server card's rate limit is on.
func (c *Config) DiscoveryRateLimited() bool {
	return !c.DisableServerCard && c.HTTPDiscoveryRateLimitRPS > 0 && c.HTTPDiscoveryRateLimitBurst > 0
}
