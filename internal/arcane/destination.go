// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package arcane

// destination.go is the outbound destination guard of HTTP endpoint mode
// (D56), where each client names its own Arcane in X-Arcane-URL and this
// server connects to it. It ports gitlab-mcp-server's ADR-0022 guard
// (internal/gitlab/destination.go there): the cloud metadata addresses are
// refused on every dial whatever the configuration says (its tier A), and
// the other classes are judged against what the operator lists in
// ARCANE_MCP_HTTP_ARCANE_NETWORKS (its tier B, with the list in place of
// its single --allow-private-instances switch). The check runs in
// net.Dialer.ControlContext, after resolution and once per address, so a
// name that resolves somewhere else than it claims (DNS rebinding) is
// judged by where it resolved, and every redirect hop is dialed through the
// same hook. A guarded transport uses no proxy, so the dialer always sees
// the destination itself.

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// ErrDestinationRefused reports that this server declined to connect to an
// address a client chose, before any packet was sent to it.
var ErrDestinationRefused = errors.New("outbound destination refused")

// Network keywords of ARCANE_MCP_HTTP_ARCANE_NETWORKS.
const (
	// NetworksPublic permits addresses in no special-purpose range.
	NetworksPublic = "public"
	// NetworksPrivate permits RFC 1918, CGNAT (RFC 6598) and unique-local
	// (RFC 4193) addresses, and the IPv6 forms that carry one.
	NetworksPrivate = "private"
	// NetworksLoopback permits 127.0.0.0/8 and ::1.
	NetworksLoopback = "loopback"
)

// metadataAddresses are the addresses cloud providers answer instance
// credentials on, named one by one as ADR-0022's tier A names them: no
// setting permits them.
var metadataAddresses = map[netip.Addr]string{
	netip.MustParseAddr("169.254.169.254"): "the cloud instance metadata address",
	netip.MustParseAddr("169.254.170.2"):   "the AWS container credentials address",
	netip.MustParseAddr("fd00:ec2::254"):   "the AWS instance metadata address over IPv6",
	netip.MustParseAddr("100.100.100.200"): "the Alibaba Cloud instance metadata address",
	// Not in gitlab-mcp-server's list: Azure's WireServer, which answers
	// only from inside Azure and serves VM agent and extension data.
	netip.MustParseAddr("168.63.129.16"): "the Azure WireServer address",
}

// Special-purpose ranges the classification reads.
var (
	cgnatPrefix          = netip.MustParsePrefix("100.64.0.0/10")
	thisNetworkPrefix    = netip.MustParsePrefix("0.0.0.0/8")
	nat64WellKnownPrefix = netip.MustParsePrefix("64:ff9b::/96")
	nat64LocalUsePrefix  = netip.MustParsePrefix("64:ff9b:1::/48")
	sixToFourPrefix      = netip.MustParsePrefix("2002::/16")
	ipv4CompatiblePrefix = netip.MustParsePrefix("::/96")
	// reservedPrefix is 240.0.0.0/4 (RFC 1112), never a destination.
	reservedPrefix = netip.MustParsePrefix("240.0.0.0/4")
	// Private for this guard though not RFC 1918 or 4193: the benchmarking
	// range (RFC 2544, often a lab network), IPv6 site-local (deprecated by
	// RFC 3879, still routed inside some sites) and Teredo, a tunnel that
	// embeds an IPv4 address (RFC 4380), judged like 6to4.
	benchmarkPrefix = netip.MustParsePrefix("198.18.0.0/15")
	siteLocalPrefix = netip.MustParsePrefix("fec0::/10")
	teredoPrefix    = netip.MustParsePrefix("2001::/32")
)

// nat64Layout is where RFC 6052 section 2.2 puts the four IPv4 bytes for one
// prefix length, and the byte the all-zero suffix after them starts at.
type nat64Layout struct {
	octets     [4]int
	suffixFrom int
}

// nat64Layouts are the RFC 6052 layouts whose prefix fits inside the
// local-use prefix: /48, /56, /64 and /96.
var nat64Layouts = []nat64Layout{
	{octets: [4]int{6, 7, 9, 10}, suffixFrom: 11},
	{octets: [4]int{7, 9, 10, 11}, suffixFrom: 12},
	{octets: [4]int{9, 10, 11, 12}, suffixFrom: 13},
	{octets: [4]int{12, 13, 14, 15}, suffixFrom: 16},
}

// nat64Embedded returns the IPv4 addresses addr can stand for behind a NAT64
// translator (gitlab-mcp-server's function of the same name): the last 32
// bits under the well-known prefix, and under the local-use prefix the
// address of each layout addr is a well-formed instance of. A local-use
// reading of 0.0.0.0 is the zero suffix of a longer layout, not an address.
func nat64Embedded(addr netip.Addr) []netip.Addr {
	b := addr.As16()
	if nat64WellKnownPrefix.Contains(addr) {
		return []netip.Addr{netip.AddrFrom4([4]byte(b[12:16]))}
	}
	if !nat64LocalUsePrefix.Contains(addr) || b[8] != 0 {
		return nil
	}
	var embedded []netip.Addr
	for _, layout := range nat64Layouts {
		o := layout.octets
		v4 := [4]byte{b[o[0]], b[o[1]], b[o[2]], b[o[3]]}
		if !allZero(b[layout.suffixFrom:]) || v4 == [4]byte{} {
			continue
		}
		embedded = append(embedded, netip.AddrFrom4(v4))
	}
	return embedded
}

// allZero reports whether every byte of b is zero.
func allZero(b []byte) bool {
	for _, c := range b {
		if c != 0 {
			return false
		}
	}
	return true
}

// addressClass is what an address is to the policy.
type addressClass int

const (
	// classRefused: never permitted (metadata, link-local, unspecified,
	// multicast, broadcast, "this network").
	classRefused addressClass = iota
	classLoopback
	classPrivate
	classPublic
)

// classify returns addr's class, with the reason of a classRefused. addr is
// read without its IPv6 zone and its IPv4 mapping: ::ffff:10.0.0.1 is
// 10.0.0.1, and an operating system ignores the zone of a destination that
// is not link-local, so either spelling would otherwise pass for another
// address.
func classify(addr netip.Addr) (class addressClass, why string) {
	addr = addr.WithZone("").Unmap()
	if !addr.IsValid() {
		return classRefused, "an address that cannot be classified"
	}
	if name, ok := metadataAddresses[addr]; ok {
		return classRefused, name
	}
	embedded := nat64Embedded(addr)
	for _, e := range embedded {
		if name, ok := metadataAddresses[e]; ok {
			return classRefused, name + " behind a NAT64 prefix"
		}
	}
	switch {
	case addr.IsLinkLocalUnicast(), addr.IsLinkLocalMulticast():
		return classRefused, "a link-local address"
	case addr.IsUnspecified(), thisNetworkPrefix.Contains(addr):
		return classRefused, "an unspecified address"
	case reservedPrefix.Contains(addr) && addr != netip.AddrFrom4([4]byte{255, 255, 255, 255}):
		return classRefused, "a reserved address (240.0.0.0/4)"
	case addr.IsMulticast(), addr == netip.AddrFrom4([4]byte{255, 255, 255, 255}):
		return classRefused, "a multicast or broadcast address"
	case addr.IsLoopback():
		return classLoopback, ""
	}
	if inPrivate(addr) || slices.ContainsFunc(privateTunnelsAndRanges, func(n netip.Prefix) bool { return n.Contains(addr) }) {
		return classPrivate, ""
	}
	// An address behind a NAT64 prefix reaches the IPv4 address it embeds:
	// it is as private, or as refused, as the strictest reading of it.
	worst := classPublic
	for _, e := range embedded {
		eclass, ewhy := classify(e)
		if eclass == classRefused {
			return classRefused, ewhy + " behind a NAT64 prefix"
		}
		worst = min(worst, eclass)
	}
	return worst, ""
}

// privateTunnelsAndRanges are private to this guard besides RFC 1918,
// unique-local and CGNAT: the tunnel prefixes that carry an IPv4 address
// (6to4, IPv4-compatible, Teredo) and the ranges above.
var privateTunnelsAndRanges = []netip.Prefix{sixToFourPrefix, ipv4CompatiblePrefix, teredoPrefix, benchmarkPrefix, siteLocalPrefix}

// inPrivate reports whether addr (unmapped, without a zone) is RFC 1918,
// unique-local or CGNAT.
func inPrivate(addr netip.Addr) bool {
	return addr.IsPrivate() || cgnatPrefix.Contains(addr)
}

// DestinationPolicy is what a client-named Arcane may resolve to: the
// classes and ranges ARCANE_MCP_HTTP_ARCANE_NETWORKS lists. The metadata
// addresses and the link-local, unspecified, multicast and broadcast
// addresses are refused whatever it lists, a listed range included.
type DestinationPolicy struct {
	public, private, loopback bool
	prefixes                  []netip.Prefix
	entries                   []string
	// lookup resolves a name; nil is the system resolver. A test sets it
	// (WithLookup) to rebind a name at will.
	lookup func(ctx context.Context, host string) ([]netip.Addr, error)
}

// WithLookup returns a copy of p that resolves names with lookup instead of
// the system resolver: a test's way to make a name answer differently from
// one dial to the next (DNS rebinding).
func (p *DestinationPolicy) WithLookup(lookup func(ctx context.Context, host string) ([]netip.Addr, error)) *DestinationPolicy {
	c := *p
	c.lookup = lookup
	return &c
}

// resolve returns the addresses of host: itself when it is an address.
func (p *DestinationPolicy) resolve(ctx context.Context, host string) ([]netip.Addr, error) {
	if addr, literal := addressLiteral(host); literal {
		return []netip.Addr{addr}, nil
	}
	if p.lookup != nil {
		return p.lookup(ctx, host)
	}
	addrs, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, fmt.Errorf("resolve %s: %w", host, err)
	}
	return addrs, nil
}

// ParseNetworks reads ARCANE_MCP_HTTP_ARCANE_NETWORKS: "public", "private",
// "loopback" or a CIDR range, each at most once in effect. An IPv4-mapped
// IPv6 range wider than /96 is refused (it would stand for more than the
// IPv4 space), as are an empty list and an unknown word.
func ParseNetworks(entries []string) (*DestinationPolicy, error) {
	p := &DestinationPolicy{}
	var errs []error
	for _, raw := range entries {
		e := strings.ToLower(strings.TrimSpace(raw))
		switch e {
		case "":
			continue
		case NetworksPublic:
			p.public = true
		case NetworksPrivate:
			p.private = true
		case NetworksLoopback:
			p.loopback = true
		default:
			prefix, err := netip.ParsePrefix(e)
			if err != nil {
				errs = append(errs, fmt.Errorf("%q is not public, private, loopback or a CIDR range such as 192.168.1.0/24", raw))
				continue
			}
			if prefix.Addr().Is4In6() && prefix.Bits() < 96 {
				errs = append(errs, fmt.Errorf("%q is an IPv4-mapped range wider than /96", raw))
				continue
			}
			p.prefixes = append(p.prefixes, prefix.Masked())
		}
		p.entries = append(p.entries, e)
	}
	if len(p.entries) == 0 && errs == nil {
		errs = append(errs, errors.New("the list is empty: give public, private, loopback or CIDR ranges"))
	}
	if errs != nil {
		return nil, errors.Join(errs...)
	}
	return p, nil
}

// String is the list as the policy read it, for the startup line.
func (p *DestinationPolicy) String() string { return strings.Join(p.entries, ",") }

// Permits returns nil when addr may be dialed, else an error wrapping
// ErrDestinationRefused that names the class (never the policy's list).
func (p *DestinationPolicy) Permits(addr netip.Addr) error {
	class, why := classify(addr)
	if class == classRefused {
		return fmt.Errorf("%w: %s is %s, which no setting permits", ErrDestinationRefused, addr.WithZone(""), why)
	}
	bare := addr.WithZone("").Unmap()
	if slices.ContainsFunc(p.prefixes, func(n netip.Prefix) bool { return n.Contains(bare) }) {
		return nil
	}
	switch {
	case class == classLoopback && p.loopback, class == classPrivate && p.private, class == classPublic && p.public:
		return nil
	}
	names := map[addressClass]string{classLoopback: "a loopback address", classPrivate: "a private address", classPublic: "a public address"}
	return fmt.Errorf("%w: %s is %s, which ARCANE_MCP_HTTP_ARCANE_NETWORKS does not list", ErrDestinationRefused, bare, names[class])
}

// CheckHost judges a URL host that is spelled as an address, before
// anything is dialed: the gate's early refusal (gitlab-mcp-server's
// CheckCallerNamedInstance). A name is left to the dialer, the only check
// that sees what it resolves to.
func (p *DestinationPolicy) CheckHost(host string) error {
	if addr, literal := addressLiteral(host); literal {
		return p.Permits(addr)
	}
	return nil
}

// addressLiteral reports whether a URL host is spelled as an address, and
// which.
func addressLiteral(host string) (netip.Addr, bool) {
	addr, err := netip.ParseAddr(strings.Trim(host, "[]"))
	return addr, err == nil
}

// control is the dialer's ControlContext: it judges the address about to be
// connected to, after resolution.
func (p *DestinationPolicy) control(_ context.Context, _, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrDestinationRefused, err)
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return fmt.Errorf("%w: %q is not an address", ErrDestinationRefused, host)
	}
	return p.Permits(addr)
}

// Transport returns a transport whose every connection is judged by p, and
// which uses no proxy: behind a proxy the dialer would see only the proxy,
// and a client-named destination could not be judged. A name is resolved
// for every new connection and each address it gives is judged in turn
// (the dialer's ControlContext, after resolution). The settings are
// net/http's defaults otherwise. It is the transport of the key check: what
// it connected to is read with ConnectedAddr, and every later request of a
// checked client goes through PinnedTransport.
func (p *DestinationPolicy) Transport() *http.Transport {
	return p.transport(nil)
}

// PinnedTransport is Transport for a client whose key check reached pinned:
// it never resolves the URL's name again, and connects to those addresses
// alone (still judged by p), with the URL's host kept for the Host header
// and for TLS (SNI and certificate verification by name). A name that
// rebinds after the check therefore cannot move the client's requests to
// another host: they fail until a new check pins the new address (D56).
func (p *DestinationPolicy) PinnedTransport(pinned []netip.Addr) *http.Transport {
	return p.transport(slices.Clone(pinned))
}

// transport is Transport, or PinnedTransport when pinned is not nil.
func (p *DestinationPolicy) transport(pinned []netip.Addr) *http.Transport {
	tr := defaultTransport()
	tr.Proxy = nil
	// Every caller bounds a dial with its own deadline (the key check's,
	// the request timeout, the action deadline); these are net/http's
	// defaults for a dial nothing else bounds.
	dialer := &net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second, ControlContext: p.control}
	tr.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrDestinationRefused, err)
		}
		addrs := pinned
		if addrs == nil {
			if addrs, err = p.resolve(ctx, host); err != nil {
				return nil, err
			}
		}
		last := fmt.Errorf("%w: %s resolves to no address", ErrDestinationRefused, host)
		for _, a := range addrs {
			conn, derr := dialer.DialContext(ctx, network, net.JoinHostPort(a.WithZone("").String(), port))
			if derr == nil {
				return conn, nil
			}
			last = derr
		}
		return nil, last
	}
	return tr
}

// ConnectedAddr is the address conn is connected to, for pinning a checked
// client (PinnedTransport); false for a connection that is not TCP.
func ConnectedAddr(conn net.Conn) (netip.Addr, bool) {
	tcp, ok := conn.RemoteAddr().(*net.TCPAddr)
	if !ok {
		return netip.Addr{}, false
	}
	addr, ok := netip.AddrFromSlice(tcp.IP)
	return addr.Unmap(), ok
}

// maxClientURLBytes bounds the X-Arcane-URL of endpoint mode.
const maxClientURLBytes = 2048

// CanonicalURL is the identity of a client-named Arcane: an http or https
// URL with a host, without userinfo, query or fragment, at most 2048 bytes,
// its scheme and host lowercased (ASCII only: a host outside ASCII is
// refused, the client sends its punycode form), its default port dropped,
// and its path without trailing slashes and without a final /api (as New
// reads a base URL). A path with a dot segment is refused (D51). Spellings
// of one Arcane therefore share one identity. The error never quotes the
// value.
func CanonicalURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if len(raw) > maxClientURLBytes {
		return "", fmt.Errorf("the URL is longer than %d bytes", maxClientURLBytes)
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", errors.New("the URL does not parse")
	}
	scheme := strings.ToLower(u.Scheme)
	switch {
	case scheme != "http" && scheme != "https":
		return "", errors.New("the URL must be http or https")
	case u.Opaque != "" || u.Host == "":
		return "", errors.New("the URL has no host")
	case u.User != nil:
		return "", errors.New("the URL must not carry credentials (user:password@)")
	case u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.Contains(raw, "#"):
		return "", errors.New("the URL must not have a query or a fragment")
	}
	host, err := canonicalHost(u, scheme)
	if err != nil {
		return "", err
	}
	if seg, dot := HasDotSegment(u.EscapedPath()); dot {
		return "", fmt.Errorf("the path has the segment %s", seg)
	}
	path := strings.TrimRight(u.EscapedPath(), "/")
	path = strings.TrimRight(strings.TrimSuffix(path, APIPrefix), "/")
	return scheme + "://" + host + path, nil
}

// canonicalHost is u's host, lowercased, bracketed when it is an IPv6
// address, with its port unless it is scheme's default.
func canonicalHost(u *url.URL, scheme string) (string, error) {
	host := u.Hostname()
	if strings.Contains(host, "%") {
		return "", errors.New("the host must not carry an IPv6 zone")
	}
	for i := range len(host) {
		if host[i] >= 0x80 {
			return "", errors.New("the host must be ASCII (send an internationalized name in its xn-- form)")
		}
	}
	host = strings.ToLower(host)
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	port := u.Port()
	if port == "" {
		return host, nil
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return "", errors.New("the port must be a number from 1 to 65535")
	}
	if (scheme == "http" && n != 80) || (scheme == "https" && n != 443) {
		host += ":" + strconv.Itoa(n)
	}
	return host, nil
}

// URLOrigin is a canonical URL's scheme and host (with a port other than
// the default), without its path: what logs say of a client-named Arcane.
func URLOrigin(canonical string) string {
	scheme, rest, ok := strings.Cut(canonical, "://")
	if !ok {
		return ""
	}
	host, _, _ := strings.Cut(rest, "/")
	return scheme + "://" + host
}
