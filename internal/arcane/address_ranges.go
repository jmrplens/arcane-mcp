// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package arcane

// address_ranges.go is the table of the destination guard (destination.go):
// the addresses and special-purpose ranges its classification reads, each as
// its RFC or its provider writes it. These values are the policy itself, not
// the address of anything this server connects to. A class net/netip has a
// predicate for (RFC 1918 and unique-local, loopback, link-local, multicast)
// is asked of netip.Addr in classify and is not listed here; the two
// metadata addresses inside 169.254.0.0/16 are, for the reason their refusal
// gives. Keep other code out of this file: sonar-project.properties turns
// the rule about fixed addresses (go:S1313) off for it alone.

import "net/netip"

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

// privateTunnelsAndRanges are private to this guard besides RFC 1918,
// unique-local and CGNAT: the tunnel prefixes that carry an IPv4 address
// (6to4, IPv4-compatible, Teredo) and the ranges above.
var privateTunnelsAndRanges = []netip.Prefix{sixToFourPrefix, ipv4CompatiblePrefix, teredoPrefix, benchmarkPrefix, siteLocalPrefix}
