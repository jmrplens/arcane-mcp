// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"net/http"

	"github.com/jmrplens/arcane-mcp/v3/internal/config"
	"github.com/jmrplens/arcane-mcp/v3/internal/wiring"
)

// serverCardHandler is the SEP-2127 server card of this deployment, at
// /server-card and /mcp/server-card (ARCANE_MCP_HTTP_SERVER_CARD), behind the
// Host list like /mcp. It says how to connect (the headers the
// authentication mode needs, the protocol revisions the transport serves)
// and nothing about the Arcane instances behind it. Each client address has
// its own bucket (ARCANE_MCP_HTTP_DISCOVERY_RATE_LIMIT_RPS and _BURST),
// decided by the trusted proxies as for the auth-failure budget.
func serverCardHandler(cfg *config.Config, served []wiring.HTTPInstance) (http.Handler, error) {
	apikey := authMode(cfg) == config.HTTPAuthAPIKey
	anyCredential := false
	for _, in := range served {
		anyCredential = anyCredential || in.DefaultKey != "" || in.HasLogin
	}
	card, err := wiring.NewServerCardHandler(wiring.ServerCardOptions{
		Stateless:          cfg.HTTPStateless,
		APIKeyAuth:         apikey,
		Endpoint:           cfg.HTTPEndpoint,
		TokenRequired:      !apikey && cfg.HTTPToken != "",
		ClientKeyRequired:  !apikey && !anyCredential,
		SeveralInstances:   len(served) > 1,
		RateLimitRPS:       cfg.HTTPDiscoveryRateLimitRPS,
		RateLimitBurst:     cfg.HTTPDiscoveryRateLimitBurst,
		TrustedProxies:     cfg.HTTPTrustedProxies,
		TrustedProxyHeader: cfg.HTTPTrustedProxyHeader,
	})
	if err != nil {
		return nil, err
	}
	return wiring.ProtectHost(cfg.HTTPAllowedHosts, card), nil
}
