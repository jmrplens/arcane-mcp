// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package wiring

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/version"
)

// The server card is the SEP-2127 document ("MCP Server Cards"; extension
// io.modelcontextprotocol/server-card, schema.ts in
// modelcontextprotocol/ext-server-card): identity and how to
// connect, read by a client or registry before it connects. It carries no
// tools, resources, prompts or capabilities (the extension leaves those to
// the live listing), nothing about the Arcane behind the server (no URL, no
// instance name, no version: D42), and no credential, only which headers a
// connection needs. It is served at <streamable-http-url>/server-card, the
// location the extension reserves (/mcp/server-card here), and at
// /server-card.
const (
	// ServerCardPath and MCPServerCardPath are where the card is served.
	ServerCardPath    = "/server-card"
	MCPServerCardPath = "/mcp/server-card"
	// ServerCardMediaType is the card's media type (docs/discovery.md).
	ServerCardMediaType = "application/mcp-server-card+json"

	// serverCardSchema is the only $schema the card's schema allows.
	serverCardSchema = "https://static.modelcontextprotocol.io/schemas/v1/server-card.schema.json"
	// The identity below is server.json's (the MCP Registry's entry), kept
	// equal by TestServerCard_AgreesWithServerJSON. The name is the
	// registry's reverse-DNS one, not the handshake's "arcane-mcp", which
	// the card's pattern refuses.
	serverCardName        = "io.github.jmrplens/arcane-mcp"
	serverCardTitle       = "Arcane MCP Server"
	serverCardDescription = "Every Arcane (Docker management) capability as MCP tools: containers, Compose, images, Swarm."
	serverCardRepository  = "https://github.com/jmrplens/arcane-mcp"
	serverCardRepoID      = "1509367657"
	serverCardIconSVG     = "https://docs.jmrp.io/arcane-mcp/favicon.svg"
	serverCardIconPNG     = "https://docs.jmrp.io/arcane-mcp/logo-512.png"

	// serverCardMaxAge is the Cache-Control max-age the extension suggests.
	serverCardMaxAge = 3600
)

// ServerCardOptions describe what the card says about connecting, and the
// per-address rate limit of its routes.
type ServerCardOptions struct {
	// Stateless is ARCANE_MCP_HTTP_STATELESS: it decides the protocol
	// revisions the endpoint serves.
	Stateless bool
	// APIKeyAuth is ARCANE_MCP_HTTP_AUTH=apikey: the Bearer is the
	// caller's Arcane API key.
	APIKeyAuth bool
	// TokenRequired is token mode with ARCANE_MCP_HTTP_TOKEN set.
	TokenRequired bool
	// ClientKeyRequired is token mode where no instance has a key or login
	// of its own, so every caller sends X-Arcane-API-Key. The card says so
	// only without a token: /mcp then answers anyone, who would learn it
	// from the first call anyway. With a token, an unauthenticated reader
	// learns nothing about the server's own Arcane credential.
	ClientKeyRequired bool
	// Endpoint is HTTP endpoint mode (no ARCANE_URL, D56): every request
	// names its own Arcane in X-Arcane-URL and brings its key, so both are
	// required.
	Endpoint bool
	// SeveralInstances: every request names its instance in X-Arcane-URL.
	// Behind a token the card lists the header as optional whatever the
	// count, since /mcp asks for the token before the instance.
	SeveralInstances bool

	// RateLimitRPS and RateLimitBurst are each client address's bucket
	// (ARCANE_MCP_HTTP_DISCOVERY_RATE_LIMIT_RPS and _BURST); either 0
	// turns the limit off.
	RateLimitRPS   float64
	RateLimitBurst int
	// TrustedProxies and TrustedProxyHeader decide the client address, as
	// for the auth-failure budget.
	TrustedProxies     []string
	TrustedProxyHeader string
}

// serverCard answers the card's routes.
type serverCard struct {
	body  []byte
	etag  string
	rates *keyRates
	addr  clientAddr
}

// NewServerCardHandler returns the handler of the card's routes: the card,
// built once, with an ETag a revalidation is answered 304 against, open to
// any origin (it is public by design), behind a token bucket per client
// address.
func NewServerCardHandler(opts ServerCardOptions) (http.Handler, error) {
	addr, err := newClientAddr(opts.TrustedProxies, opts.TrustedProxyHeader)
	if err != nil {
		return nil, err
	}
	body, err := json.MarshalIndent(buildServerCard(opts), "", "  ")
	if err != nil {
		return nil, fmt.Errorf("server card: %w", err)
	}
	body = append(body, '\n')
	c := &serverCard{body: body, etag: entityTag(body), addr: addr}
	if opts.RateLimitRPS > 0 && opts.RateLimitBurst > 0 {
		c.rates = newKeyRates(opts.RateLimitRPS, opts.RateLimitBurst)
	}
	return c, nil
}

// entityTag is a strong tag derived from the bytes alone, so replicas that
// serve the same card agree on it.
func entityTag(body []byte) string {
	sum := sha256.Sum256(body)
	return `"` + hex.EncodeToString(sum[:16]) + `"`
}

// ServeHTTP charges every request to its address's bucket (a 304 and a
// preflight too: what is bounded is the request), then answers GET and
// HEAD with the card, OPTIONS with the CORS preflight, and anything else
// with 405.
func (c *serverCard) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Access-Control-Allow-Origin", "*")
	if c.rates != nil {
		if wait, ok := c.rates.reserve(c.addr.of(r), 1); !ok {
			retry := max(1, int(math.Ceil(wait.Seconds())))
			h.Set("Retry-After", strconv.Itoa(retry))
			h.Set("Access-Control-Expose-Headers", "Retry-After")
			slog.Warn("HTTP request refused: too many server card requests from one address (ARCANE_MCP_HTTP_DISCOVERY_RATE_LIMIT_RPS)")
			Refuse(w, r, http.StatusTooManyRequests, "Too many requests for the server card from this address (ARCANE_MCP_HTTP_DISCOVERY_RATE_LIMIT_RPS). Retry later.")
			return
		}
	}
	switch r.Method {
	case http.MethodGet, http.MethodHead:
	case http.MethodOptions:
		h.Set("Access-Control-Allow-Methods", "GET")
		h.Set("Access-Control-Allow-Headers", "Content-Type, If-None-Match")
		h.Set("Access-Control-Max-Age", "86400")
		w.WriteHeader(http.StatusNoContent)
		return
	default:
		h.Set("Allow", "GET, HEAD, OPTIONS")
		Refuse(w, r, http.StatusMethodNotAllowed, "Method Not Allowed: the server card answers GET")
		return
	}
	h.Set("Content-Type", ServerCardMediaType)
	h.Set("Cache-Control", "public, max-age="+strconv.Itoa(serverCardMaxAge))
	h.Set("Access-Control-Expose-Headers", "ETag")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("ETag", c.etag)
	// ServeContent answers If-None-Match (a list, "*", weak comparison)
	// with 304, and HEAD and Range, as RFC 9110 says. The zero time sends no
	// Last-Modified: the card has no modification time.
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(c.body))
}

// buildServerCard is the card for opts.
func buildServerCard(opts ServerCardOptions) map[string]any {
	return map[string]any{
		"$schema":     serverCardSchema,
		"name":        serverCardName,
		"version":     version.Version,
		"title":       serverCardTitle,
		"description": serverCardDescription,
		"websiteUrl":  WebsiteURL,
		"repository":  map[string]any{"url": serverCardRepository, "source": "github", "id": serverCardRepoID},
		"icons": []any{
			map[string]any{"src": serverCardIconSVG, "mimeType": "image/svg+xml", "sizes": []any{"any"}},
			map[string]any{"src": serverCardIconPNG, "mimeType": "image/png", "sizes": []any{"512x512"}},
		},
		"remotes": []any{serverCardRemote(opts)},
	}
}

// serverCardRemote is the Streamable HTTP endpoint. The server does not know
// the address clients reach it at (a listener behind a proxy, a port
// forward, a unix socket), so the URL is a template whose base the client
// fills in, rather than a guess from the listener or the Host header.
func serverCardRemote(opts ServerCardOptions) map[string]any {
	remote := map[string]any{
		"type": "streamable-http",
		"url":  "{baseUrl}/mcp",
		"variables": map[string]any{
			"baseUrl": map[string]any{
				"description": "Scheme, host and port this server is reached at, without a trailing slash: the URL this card was fetched from, without /mcp/server-card or /server-card.",
				"isRequired":  true,
				"format":      "string",
				"placeholder": "https://mcp.example.com",
			},
		},
		"supportedProtocolVersions": servedProtocolVersions(opts.Stateless),
	}
	if headers := serverCardHeaders(opts); len(headers) > 0 {
		remote["headers"] = headers
	}
	return remote
}

// servedProtocolVersions are the revisions the endpoint serves, newest
// first, as the SDK's own transport judges them: 2026-07-28 only when
// stateless.
func servedProtocolVersions(stateless bool) []any {
	t := &mcp.StreamableServerTransport{Stateless: stateless}
	var out []any
	for _, v := range mcp.SupportedProtocolVersions() {
		if t.SupportsProtocolVersion(v) {
			out = append(out, v)
		}
	}
	return out
}

// serverCardHeaders are the headers a connection needs or may send, by
// authentication mode, never with a value.
func serverCardHeaders(opts ServerCardOptions) []any {
	if opts.Endpoint {
		return endpointCardHeaders()
	}
	var headers []any
	switch {
	case opts.APIKeyAuth:
		headers = append(headers, map[string]any{
			"name":        "Authorization",
			"description": "Bearer followed by your own Arcane API key. Every call runs as that key's user.",
			"isRequired":  true,
			"isSecret":    true,
			"placeholder": "Bearer <Arcane API key>",
		})
	default:
		if opts.TokenRequired {
			headers = append(headers, map[string]any{
				"name":        "Authorization",
				"description": "Bearer followed by the token the operator of this server gives you.",
				"isRequired":  true,
				"isSecret":    true,
				"placeholder": "Bearer <token>",
			})
		}
		desc := "Your own Arcane API key: calls run as its user. Without it, the server's own Arcane credential is used."
		required := opts.ClientKeyRequired && !opts.TokenRequired
		switch {
		case opts.TokenRequired:
			desc = "Your own Arcane API key: calls run as its user. Needed unless the operator of this server gave it an Arcane credential of its own."
		case required:
			desc = "Your own Arcane API key: calls run as its user. This server has no Arcane credential of its own, so it is required."
		}
		headers = append(headers, map[string]any{
			"name":        "X-Arcane-API-Key",
			"description": desc,
			"isRequired":  required,
			"isSecret":    true,
		})
	}
	switch {
	case opts.TokenRequired:
		// Behind a token, /mcp asks for the token before the instance, so
		// the card does not tell how many instances there are either.
		headers = append(headers, map[string]any{
			"name":        "X-Arcane-URL",
			"description": "The Arcane instance this connection uses, needed when the operator of this server lists several: one of the names or URLs it gives you.",
			"isRequired":  false,
		})
	case opts.SeveralInstances:
		headers = append(headers, map[string]any{
			"name":        "X-Arcane-URL",
			"description": "The Arcane instance this connection uses: one of the names or URLs the operator of this server lists.",
			"isRequired":  true,
		})
	}
	return headers
}

// endpointCardHeaders are the headers of endpoint mode: the caller's own
// Arcane and key, the key also accepted as the Bearer.
func endpointCardHeaders() []any {
	return []any{
		map[string]any{
			"name":        "X-Arcane-URL",
			"description": "The base URL of your own Arcane, such as https://arcane.example.com. This server connects to it for you.",
			"isRequired":  true,
			"placeholder": "https://arcane.example.com",
		},
		map[string]any{
			"name":        "X-Arcane-API-Key",
			"description": "Your own Arcane API key, checked against your Arcane before anything runs. Every call runs as that key's user. It may be sent as the Authorization Bearer instead.",
			"isRequired":  true,
			"isSecret":    true,
		},
		map[string]any{
			"name":        "Authorization",
			"description": "Bearer followed by your own Arcane API key, in place of X-Arcane-API-Key (the same key if both are sent).",
			"isRequired":  false,
			"isSecret":    true,
			"placeholder": "Bearer <Arcane API key>",
		},
	}
}
