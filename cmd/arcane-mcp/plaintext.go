// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"fmt"
	"log/slog"
	"net"
	"net/netip"

	"github.com/jmrplens/arcane-mcp/v3/internal/config"
)

// The two lines checkPlaintextListener writes, each one literal so a log
// pipeline can match it whole.
const (
	// plaintextListenerWarning is written at WARN when a TCP listener other
	// machines can reach serves plain HTTP and the operator said nothing.
	plaintextListenerWarning = "the HTTP listener serves plain HTTP on an address other machines can reach, so every credential a client sends (the bearer token, an Arcane API key) and every answer cross the network in the clear. Serve TLS with ARCANE_MCP_HTTP_TLS_CERT and ARCANE_MCP_HTTP_TLS_KEY, bind a loopback address or a unix socket for a proxy on this machine, or, where something in front of the listener already encrypts the hop, say so with ARCANE_MCP_HTTP_ALLOW_PLAINTEXT=true. ARCANE_MCP_HTTP_ALLOW_PLAINTEXT=false is the hardened mode, which refuses to start such a listener"
	// plaintextListenerAllowed is written at INFO in its place when the
	// operator declared the hop encrypted, so the log still says what the
	// listener serves.
	plaintextListenerAllowed = "the HTTP listener serves plain HTTP on an address other machines can reach, as ARCANE_MCP_HTTP_ALLOW_PLAINTEXT=true declares: whatever is in front of it is trusted to encrypt the hop"
)

// checkPlaintextListener decides, before the bind, what becomes of an HTTP
// listener that serves plain HTTP to the network (D52, as gitlab-mcp-server's
// checkPlaintextListener).
//
// It says nothing about the listeners that carry nothing across a network in
// the clear: TLS on the listener, and a loopback address or a unix socket
// (listenerIsHostLocal). Everything else is reachable from another machine:
// a wildcard bind (":8080", "0.0.0.0:8080", as the container examples in the
// docs set it), a
// routable address, a name that resolves to anything but loopback. The
// authentication mode does not matter: with a token or in apikey mode a
// credential crosses on every request, without one an X-Arcane-API-Key may,
// and in every mode Arcane's answers do.
//
// Unset, such a listener is served with a warning: most deployments of this
// shape are sound (a proxy terminates TLS and reaches the listener over a
// private network or a container bridge, which the process cannot tell from
// the open network). true is the operator's statement that the hop is
// encrypted, logged at INFO. false is the hardened mode: an error naming the
// address and the ways to serve it.
func checkPlaintextListener(cfg *config.Config) error {
	if cfg.HTTPTLSCert != "" || listenerIsHostLocal(cfg.HTTPAddr) {
		return nil
	}
	switch cfg.HTTPAllowPlaintext {
	case config.PlaintextRefused:
		if lerr := unresolvedName(cfg.HTTPAddr); lerr != nil {
			// The plain-HTTP rule is not the real problem here: the bind
			// would fail on the name all the same.
			return fmt.Errorf("serve HTTP: ARCANE_MCP_HTTP_ADDR %q: %w, so it cannot be judged a loopback "+
				"address, and ARCANE_MCP_HTTP_ALLOW_PLAINTEXT=false refuses a listener that might serve plain HTTP to other machines. "+
				"Use a name that resolves, an IP address, a unix socket, or TLS with ARCANE_MCP_HTTP_TLS_CERT and ARCANE_MCP_HTTP_TLS_KEY",
				cfg.HTTPAddr, lerr)
		}
		return fmt.Errorf("serve HTTP: ARCANE_MCP_HTTP_ALLOW_PLAINTEXT=false (--http-allow-plaintext=false) refuses a listener that serves plain HTTP "+
			"on an address other machines can reach, and ARCANE_MCP_HTTP_ADDR %q is one: every credential and every answer would cross "+
			"the network in the clear. Serve TLS on it with ARCANE_MCP_HTTP_TLS_CERT and ARCANE_MCP_HTTP_TLS_KEY, or bind a loopback "+
			"address or a unix socket for a proxy on this machine. Where something in front of the listener encrypts the hop, "+
			"set ARCANE_MCP_HTTP_ALLOW_PLAINTEXT=true instead", cfg.HTTPAddr)
	case config.PlaintextAllowed:
		slog.Info(plaintextListenerAllowed, "addr", cfg.HTTPAddr)
	default:
		slog.Warn(plaintextListenerWarning, "addr", cfg.HTTPAddr)
	}
	return nil
}

// listenerIsHostLocal reports whether addr, an HTTP address, is reachable
// from this machine only: a unix socket, a loopback address, or a name that
// resolves to loopback addresses only. A wildcard bind (no host) and a name
// that does not resolve are not.
func listenerIsHostLocal(addr string) bool {
	if _, unix := config.IsUnixSocket(addr); unix {
		return true
	}
	host, _, err := net.SplitHostPort(addr)
	if err != nil || host == "" {
		return false
	}
	if ip, parseErr := netip.ParseAddr(host); parseErr == nil {
		return ip.IsLoopback()
	}
	resolved, err := lookupHost(host)
	if err != nil || len(resolved) == 0 {
		return false
	}
	for _, ip := range resolved {
		if !ip.IsLoopback() {
			return false
		}
	}
	return true
}

// unresolvedName returns an error naming the host of addr when it is a name
// (not an IP address, not a wildcard) that does not resolve to any address,
// and nil otherwise.
func unresolvedName(addr string) error {
	host, _, _ := net.SplitHostPort(addr) // "" on an error, as for a wildcard
	if host == "" {
		return nil
	}
	if _, parseErr := netip.ParseAddr(host); parseErr == nil {
		return nil
	}
	resolved, err := lookupHost(host)
	switch {
	case err != nil:
		return fmt.Errorf("the name %q did not resolve (%w)", host, err)
	case len(resolved) == 0:
		return fmt.Errorf("the name %q did not resolve (no addresses)", host)
	}
	return nil
}

// lookupHost resolves a listener's host name; a variable so a test can
// answer for a name without the machine's resolver.
var lookupHost = net.LookupIP
