// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package config

// endpoint.go is HTTP endpoint mode (D56): an HTTP server started without
// ARCANE_URL serves whoever reaches it, each client naming its own Arcane in
// X-Arcane-URL and bringing its own key, checked against that Arcane before
// anything is built for it. What reaches a client-named Arcane is bounded by
// ARCANE_MCP_HTTP_ARCANE_NETWORKS (arcane.DestinationPolicy).

import (
	"errors"
	"flag"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
)

// DefaultHTTPArcaneNetworks is ARCANE_MCP_HTTP_ARCANE_NETWORKS unset: a
// client-named Arcane must be on a public address.
const DefaultHTTPArcaneNetworks = arcane.NetworksPublic

// DefaultHTTPMaxAPIKeysPerClient is ARCANE_MCP_HTTP_MAX_API_KEYS_PER_CLIENT:
// the servers one client address may hold at once in endpoint mode, where a
// client's own fake Arcane accepts any key it invents.
const DefaultHTTPMaxAPIKeysPerClient = 10

// MinHTTPTokenBytes is the length below which ARCANE_MCP_HTTP_TOKEN is
// warned about at startup (never refused).
const MinHTTPTokenBytes = 32

// EndpointConfig is the part of Config about endpoint mode.
type EndpointConfig struct {
	// HTTPEndpoint is set by Load for an HTTP server started without
	// ARCANE_URL: each request names its Arcane (X-Arcane-URL) and brings
	// its key, checked against that Arcane as in apikey mode.
	HTTPEndpoint bool
	// HTTPArcaneNetworks (ARCANE_MCP_HTTP_ARCANE_NETWORKS) are the networks
	// a client-named Arcane may be on: public, private, loopback or CIDR
	// ranges; empty for the default (public). Endpoint mode only.
	HTTPArcaneNetworks []string
	// HTTPMaxAPIKeysPerClient (ARCANE_MCP_HTTP_MAX_API_KEYS_PER_CLIENT)
	// bounds the servers one client address (an IPv6 /64, behind the
	// trusted proxies) holds at once in endpoint mode; 0 for no bound.
	HTTPMaxAPIKeysPerClient int

	// httpAuthExplicit records that ARCANE_MCP_HTTP_AUTH or --http-auth was
	// given, as opposed to the default.
	httpAuthExplicit bool
}

func init() {
	at := len(Variables)
	for i, v := range Variables {
		if v.Name == "ARCANE_MCP_HTTP_SERVER_CARD" {
			at = i
			break
		}
	}
	Variables = slices.Insert(Variables, at, Variable{
		"ARCANE_MCP_HTTP_ARCANE_NETWORKS", DefaultHTTPArcaneNetworks,
		"endpoint mode (HTTP without ARCANE_URL): the networks a client-named Arcane may be on, comma-separated public, private, loopback or CIDR ranges (metadata and link-local addresses never)",
	}, Variable{
		"ARCANE_MCP_HTTP_MAX_API_KEYS_PER_CLIENT", strconv.Itoa(DefaultHTTPMaxAPIKeysPerClient),
		"endpoint mode: Arcane keys (servers) one client address may hold at once (0: no bound)",
	})
}

// endpointFromEnvironment reads EndpointConfig's variables.
func endpointFromEnvironment() (EndpointConfig, error) {
	perClient, err := envCount("ARCANE_MCP_HTTP_MAX_API_KEYS_PER_CLIENT", DefaultHTTPMaxAPIKeysPerClient)
	return EndpointConfig{
		HTTPArcaneNetworks:      splitList(env("ARCANE_MCP_HTTP_ARCANE_NETWORKS", "")),
		HTTPMaxAPIKeysPerClient: perClient,
	}, err
}

// listValue is a comma-separated flag written into a list.
type listValue struct{ list *[]string }

// String implements flag.Value.
func (v listValue) String() string {
	if v.list == nil {
		return ""
	}
	return strings.Join(*v.list, ",")
}

// Set implements flag.Value.
func (v listValue) Set(s string) error {
	*v.list = splitList(s)
	return nil
}

// bindEndpointFlags adds the flags of EndpointConfig to fs.
func bindEndpointFlags(fs *flag.FlagSet, c *EndpointConfig) {
	fs.Var(listValue{&c.HTTPArcaneNetworks}, "http-arcane-networks",
		"endpoint mode: networks a client-named Arcane may be on, public, private, loopback or CIDR ranges (default public) (ARCANE_MCP_HTTP_ARCANE_NETWORKS)")
	fs.IntVar(&c.HTTPMaxAPIKeysPerClient, "http-max-api-keys-per-client", c.HTTPMaxAPIKeysPerClient,
		"endpoint mode: Arcane keys (servers) one client address may hold at once, 0 for no bound (ARCANE_MCP_HTTP_MAX_API_KEYS_PER_CLIENT)")
}

// resolveEndpoint settles endpoint mode once the flags are read: an HTTP
// server without ARCANE_URL is in it, and runs as apikey mode (its gate
// checks every key against the client's Arcane) unless the operator chose a
// mode, which validateEndpoint then judges.
func (c *Config) resolveEndpoint(fs *flag.FlagSet) {
	c.httpAuthExplicit = env("ARCANE_MCP_HTTP_AUTH", "") != ""
	fs.Visit(func(f *flag.Flag) { c.httpAuthExplicit = c.httpAuthExplicit || f.Name == "http-auth" })
	c.HTTPEndpoint = c.HTTPAddr != "" && c.ArcaneURL == ""
	if c.HTTPEndpoint && !c.httpAuthExplicit {
		c.HTTPAuth = HTTPAuthAPIKey
	}
}

// validateEndpoint checks what endpoint mode refuses: anything that would
// let a client-chosen Arcane receive something of the operator's (a key, a
// login, a shared token whose holders would all reach any Arcane), turn off
// certificate checks for every client's host, or that names configured
// instances. Outside endpoint mode it is validateNoEndpoint.
func (c *Config) validateEndpoint() []error {
	if c.HTTPMaxAPIKeysPerClient < 0 {
		return []error{errors.New("ARCANE_MCP_HTTP_MAX_API_KEYS_PER_CLIENT must not be negative (0: no bound)")}
	}
	if !c.HTTPEndpoint {
		return c.validateNoEndpoint()
	}
	const why = " without ARCANE_URL (endpoint mode: each client names its own Arcane in X-Arcane-URL and brings its own key)"
	var errs []error
	if c.httpAuthExplicit && c.HTTPAuth == HTTPAuthToken {
		errs = append(errs, errors.New("ARCANE_MCP_HTTP_AUTH=token cannot be used"+why+": the client's key is checked against its Arcane, as in apikey mode. Unset ARCANE_MCP_HTTP_AUTH, or set ARCANE_URL"))
	}
	if c.HTTPToken != "" {
		errs = append(errs, errors.New("ARCANE_MCP_HTTP_TOKEN cannot be used"+why+": unset it, or set ARCANE_URL"))
	}
	if c.APIKey != "" || c.Username != "" || c.Password != "" {
		errs = append(errs, errors.New("ARCANE_API_KEY, ARCANE_USERNAME and ARCANE_PASSWORD cannot be used"+why+": an operator credential must never reach an Arcane a client chose. Unset them, or set ARCANE_URL"))
	}
	if c.SkipTLSVerify {
		errs = append(errs, errors.New("ARCANE_SKIP_TLS_VERIFY cannot be used"+why+": it would turn certificate checks off for every client's Arcane"))
	}
	if c.InstanceChoice != "" {
		errs = append(errs, errors.New("ARCANE_MCP_INSTANCE cannot be used"+why+": there are no configured instances to pick"))
	}
	if strings.Contains(c.EnvironmentID, "=") {
		errs = append(errs, errors.New("ARCANE_ENVIRONMENT_ID cannot be a name=id list"+why+": give one environment ID for every client, or none for 0"))
	} else if seg, dot := arcane.HasDotSegment(c.EnvironmentID); dot {
		errs = append(errs, fmt.Errorf(`ARCANE_ENVIRONMENT_ID has the segment %s: an environment ID names one environment, so no part of it between "/" or "\" may be "." or ".."`, seg))
	} else if strings.Contains(c.EnvironmentID, ",") {
		errs = append(errs, errors.New("ARCANE_ENVIRONMENT_ID "+envCommaReason))
	}
	if _, err := c.NetworkPolicy(); err != nil {
		errs = append(errs, fmt.Errorf("ARCANE_MCP_HTTP_ARCANE_NETWORKS: %w", err))
	}
	return errs
}

// validateNoEndpoint refuses, on an HTTP server with configured instances,
// the endpoint mode settings it would ignore.
func (c *Config) validateNoEndpoint() []error {
	var errs []error
	if len(c.HTTPArcaneNetworks) > 0 {
		errs = append(errs, errors.New("ARCANE_MCP_HTTP_ARCANE_NETWORKS applies only to endpoint mode (HTTP without ARCANE_URL), where each client names its Arcane: unset it, or unset ARCANE_URL"))
	}
	if c.HTTPMaxAPIKeysPerClient != DefaultHTTPMaxAPIKeysPerClient {
		errs = append(errs, errors.New("ARCANE_MCP_HTTP_MAX_API_KEYS_PER_CLIENT applies only to endpoint mode (HTTP without ARCANE_URL): unset it, or unset ARCANE_URL"))
	}
	return errs
}

// NetworkPolicy is the destination policy of client-named Arcane instances:
// ARCANE_MCP_HTTP_ARCANE_NETWORKS, or public when unset.
func (c *Config) NetworkPolicy() (*arcane.DestinationPolicy, error) {
	networks := c.HTTPArcaneNetworks
	if len(networks) == 0 {
		networks = []string{DefaultHTTPArcaneNetworks}
	}
	p, err := arcane.ParseNetworks(networks)
	if err != nil {
		return nil, fmt.Errorf("%w", err)
	}
	return p, nil
}

// credentialWarnings are the startup warnings about credentials that are
// never refusals: an Arcane key that does not look like one (stdio, where
// the key is the operator's: Arcane decides, the line only saves a search
// when every call answers 401) and a short shared token (HTTP).
func (c *Config) credentialWarnings() []string {
	var out []string
	if c.HTTPAddr == "" && c.APIKey != "" && (!strings.HasPrefix(c.APIKey, "arc_") || len(c.APIKey) < 12) {
		out = append(out, "ARCANE_API_KEY does not look like an Arcane API key: Arcane keys start with arc_ and have at least 12 characters (the ones Arcane generates are arc_ and 64 hex digits). The server starts anyway and Arcane decides. If every call answers 401, check the key.")
	}
	if c.HTTPAddr != "" && c.HTTPToken != "" && len(c.HTTPToken) < MinHTTPTokenBytes {
		out = append(out, fmt.Sprintf("ARCANE_MCP_HTTP_TOKEN has %d characters: a shared token shorter than %d is easier to guess. Generate one with openssl rand -hex 32", len(c.HTTPToken), MinHTTPTokenBytes))
	}
	return out
}
