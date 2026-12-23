// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package wiring

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
)

// clientAddr decides which address a request's failed authentications are
// charged to (see authBudget).
//
// It is the connection's peer, unless the peer is one of the trusted proxies
// (ARCANE_MCP_HTTP_TRUSTED_PROXIES) and the trusted header
// (ARCANE_MCP_HTTP_TRUSTED_PROXY_HEADER) names the client. A header is only
// believed from a listed proxy: from anyone else it is text the caller
// chose, and a caller who chooses the address its failures are charged to
// can pick a fresh one per request or charge a neighbor.
type clientAddr struct {
	proxies []netip.Prefix
	// unix trusts the connections of a unix socket listener (the trusted
	// proxy entry "unix": a reverse proxy on the same host).
	unix   bool
	header string
}

// unixPeer is the budget key of a connection with no IP address (a unix
// socket listener): every such caller shares it, unless a trusted proxy
// header names the client.
const unixPeer = "unix"

// newClientAddr parses the trusted proxies: addresses or CIDR ranges.
// internal/config refuses a malformed entry at startup with the same rules.
func newClientAddr(proxies []string, header string) (clientAddr, error) {
	c := clientAddr{header: strings.TrimSpace(header)}
	for _, p := range proxies {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if p == unixPeer {
			c.unix = true
			continue
		}
		if prefix, err := netip.ParsePrefix(p); err == nil {
			if prefix, err = unmapPrefix(prefix); err != nil {
				return clientAddr{}, err
			}
			c.proxies = append(c.proxies, prefix.Masked())
			continue
		}
		addr, err := netip.ParseAddr(p)
		if err != nil {
			return clientAddr{}, fmt.Errorf("trusted proxy %q is neither an IP address nor a CIDR range", p)
		}
		addr = addr.Unmap()
		c.proxies = append(c.proxies, netip.PrefixFrom(addr, addr.BitLen()))
	}
	if (len(c.proxies) == 0 && !c.unix) != (c.header == "") {
		return clientAddr{}, errors.New("the trusted proxies and their header must be set together")
	}
	return c, nil
}

// unmapPrefix turns an IPv4-mapped IPv6 range (::ffff:10.0.0.0/104) into
// the IPv4 range it means: peers are compared unmapped, so the mapped form
// would never match. A mapped range wider than the mapped space (shorter
// than /96) is refused.
func unmapPrefix(p netip.Prefix) (netip.Prefix, error) {
	if !p.Addr().Is4In6() {
		return p, nil
	}
	if p.Bits() < 96 {
		return netip.Prefix{}, fmt.Errorf("trusted proxy range %q covers more than the IPv4-mapped addresses", p)
	}
	return netip.PrefixFrom(p.Addr().Unmap(), p.Bits()-96), nil
}

// trusted reports whether addr is a trusted proxy. An IPv4 address mapped
// into IPv6 (a dual-stack listener) is compared as IPv4.
func (c clientAddr) trusted(addr netip.Addr) bool {
	addr = addr.Unmap()
	for _, p := range c.proxies {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}

// of returns the budget key of r: the client's IPv4 address, or the /64 of
// its IPv6 address (one host or one home network usually holds a whole /64,
// so charging single addresses would let it rotate through 2^64 budgets).
//
// From a trusted proxy the header is read from the right, as each proxy
// appends the peer it heard from: the first hop that is not itself a trusted
// proxy is the client (every hop trusted: the leftmost). Repeated header
// lines are one list (RFC 9110 section 5.3). A hop that is not an address
// means the proxy sends something else than promised, and the request is
// charged to the proxy rather than to unvouched text.
func (c clientAddr) of(r *http.Request) string {
	peer, ok := peerAddr(r)
	fallback := budgetKey(peer)
	switch {
	case !ok && (!c.unix || c.header == ""):
		// A unix socket has no peer address: every caller shares one
		// budget, unless "unix" is a trusted proxy and its header names the
		// client.
		return unixPeer
	case !ok:
		fallback = unixPeer
	case c.header == "" || !c.trusted(peer):
		return fallback
	}
	value := strings.Join(r.Header.Values(c.header), ",")
	var client netip.Addr
	found := false
	for _, part := range slices.Backward(strings.Split(value, ",")) {
		hop := strings.TrimSpace(part)
		if hop == "" {
			continue
		}
		addr, parsed := parseHop(hop)
		if !parsed {
			return fallback
		}
		client, found = addr, true
		if !c.trusted(addr) {
			break
		}
	}
	if !found {
		return fallback
	}
	return budgetKey(client)
}

// peerAddr is the address of the connection's peer.
func peerAddr(r *http.Request) (netip.Addr, bool) {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}, false
	}
	return addr.Unmap(), true
}

// parseHop reads one entry of a forwarded-address header: an address, or an
// address and port, IPv6 bracketed either way.
func parseHop(hop string) (netip.Addr, bool) {
	if addr, err := netip.ParseAddr(strings.Trim(hop, "[]")); err == nil {
		return addr.Unmap(), true
	}
	if ap, err := netip.ParseAddrPort(hop); err == nil {
		return ap.Addr().Unmap(), true
	}
	return netip.Addr{}, false
}

// budgetKey is addr for IPv4, its /64 for IPv6.
func budgetKey(addr netip.Addr) string {
	addr = addr.Unmap()
	if addr.Is4() {
		return addr.String()
	}
	p, err := addr.WithZone("").Prefix(64)
	if err != nil {
		return addr.String()
	}
	return p.String()
}
