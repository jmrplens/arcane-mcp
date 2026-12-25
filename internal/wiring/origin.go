// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package wiring

import (
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strings"
)

// The CORS answer given to a trusted origin.
const (
	corsAllowMethods  = "GET, POST, DELETE"
	corsAllowHeaders  = "Accept, Authorization, Content-Type, Last-Event-ID, Mcp-Protocol-Version, Mcp-Session-Id, X-Arcane-API-Key, X-Arcane-URL"
	corsExposeHeaders = "Mcp-Session-Id, Mcp-Protocol-Version"
	corsMaxAge        = "86400"
)

// ProtectOrigin protects the MCP endpoint against requests a browser sends on
// behalf of another site, and makes the trusted origins usable from one.
//
// The check is net/http's CrossOriginProtection: a request is cross-origin
// when the browser says so in Sec-Fetch-Site, or, without that header, when
// its Origin names another host than the one it was sent to. A request with
// neither header (every non-browser MCP client) is not affected. Unlike the
// standard handler, every method is checked, not only the unsafe ones: a
// cross-site GET would otherwise open a session's event stream.
//
// trusted lists origins allowed to make cross-origin requests; "*" accepts
// every origin, which turns the protection off. A trusted origin gets the
// CORS headers a browser needs, and its preflight (OPTIONS) is answered here,
// before the bearer token is asked for, since a browser never sends one on a
// preflight.
func ProtectOrigin(trusted []string, next http.Handler) http.Handler {
	trustAll := slices.Contains(trusted, "*")
	protection := http.NewCrossOriginProtection()
	for _, origin := range trusted {
		if origin != "*" {
			// internal/config refuses a malformed origin at start-up with this
			// same call.
			_ = protection.AddTrustedOrigin(origin)
		}
	}
	if trustAll {
		slog.Warn("HTTP cross-origin protection disabled: ARCANE_MCP_HTTP_TRUSTED_ORIGINS contains '*'")
	}
	return &originGuard{trusted: trusted, trustAll: trustAll, protection: protection, next: next}
}

// originGuard is the handler ProtectOrigin returns.
type originGuard struct {
	trusted    []string
	trustAll   bool
	protection *http.CrossOriginProtection
	next       http.Handler
}

// ServeHTTP implements http.Handler (see ProtectOrigin).
func (g *originGuard) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	origin := r.Header.Get("Origin")
	preflight := r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != ""
	if origin != "" {
		// The answer depends on Origin; a cache must know.
		w.Header().Add("Vary", "Origin")
	}
	if g.trusts(origin) {
		allowOrigin(w, origin)
		if preflight {
			answerPreflight(w)
			return
		}
	}
	// An untrusted preflight passes on without CORS headers: the token
	// check answers it 401 when a token is set, the SDK 405 otherwise, and a
	// browser reads either as a refusal; a 403 here would tell it no more.
	if !g.trustAll && !preflight {
		if err := g.protection.Check(unsafeMethod(r)); err != nil {
			slog.Warn("HTTP request refused: cross-origin", "method", r.Method, "origin", truncate(origin, 128))
			Refuse(w, r, http.StatusForbidden,
				"cross-origin request refused: the Origin is not trusted by this server (see ARCANE_MCP_HTTP_TRUSTED_ORIGINS)")
			return
		}
	}
	g.next.ServeHTTP(w, r)
}

// trusts reports whether origin is one the operator trusts; "", a request
// without the header, is not.
func (g *originGuard) trusts(origin string) bool {
	return origin != "" && (g.trustAll || slices.Contains(g.trusted, origin))
}

// allowOrigin gives a trusted origin's answer the CORS headers its page
// needs to read it. The origin is echoed rather than "*": these requests may
// carry credentials.
func allowOrigin(w http.ResponseWriter, origin string) {
	w.Header().Set("Access-Control-Allow-Origin", origin)
	w.Header().Set("Access-Control-Expose-Headers", corsExposeHeaders)
}

// answerPreflight answers a trusted origin's preflight with what it may send.
func answerPreflight(w http.ResponseWriter) {
	w.Header().Set("Access-Control-Allow-Methods", corsAllowMethods)
	w.Header().Set("Access-Control-Allow-Headers", corsAllowHeaders)
	w.Header().Set("Access-Control-Max-Age", corsMaxAge)
	w.WriteHeader(http.StatusNoContent)
}

// unsafeMethod returns r as a POST for the cross-origin check, which exempts
// GET, HEAD and OPTIONS.
func unsafeMethod(r *http.Request) *http.Request {
	if r.Method == http.MethodPost {
		return r
	}
	c := *r
	c.Method = http.MethodPost
	return &c
}

// truncate bounds a client-supplied value on its way to the log.
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "") + "…"
}

// ProtectHost refuses, with a JSON-RPC 403 and without reading the body, a
// request whose Host is not one of allowed: a host name ("mcp.example.com",
// any port) or a host and port ("mcp.example.com:8080"), compared without
// regard to case or a trailing dot. With no allowed hosts every Host passes.
//
// It is the guard against DNS rebinding where the SDK's own does not apply:
// the SDK refuses a non-loopback Host only on a loopback listener, and a
// rebound browser request is same-origin to the cross-origin check (its
// Origin names the Host it was sent to).
func ProtectHost(allowed []string, next http.Handler) http.Handler {
	if len(allowed) == 0 {
		return next
	}
	hosts := make(map[string]bool, len(allowed))
	for _, h := range allowed {
		hosts[normalizeHost(h)] = true
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := normalizeHost(r.Host)
		name := host
		if h, _, err := net.SplitHostPort(host); err == nil {
			name = strings.Trim(h, "[]")
		}
		if !hosts[host] && !hosts[name] {
			slog.Warn("HTTP request refused: Host not allowed", "method", r.Method, "host", truncate(r.Host, 128))
			Refuse(w, r, http.StatusForbidden,
				"request refused: the Host is not allowed by this server (see ARCANE_MCP_HTTP_ALLOWED_HOSTS)")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// normalizeHost lowercases h and drops a trailing dot of its name and the
// brackets of an IPv6 address given without a port.
func normalizeHost(h string) string {
	h = strings.ToLower(strings.TrimSpace(h))
	if name, port, err := net.SplitHostPort(h); err == nil {
		return net.JoinHostPort(strings.TrimSuffix(name, "."), port)
	}
	return strings.Trim(strings.TrimSuffix(h, "."), "[]")
}
