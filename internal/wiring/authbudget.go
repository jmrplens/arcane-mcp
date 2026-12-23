// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package wiring

import (
	"log/slog"
	"math"
	"net/netip"
	"sync"
	"time"
)

// maxTrackedAuthSources bounds the addresses the budget remembers: a few
// hundred kilobytes at most. At the cap (after a sweep of the lapsed ones)
// no existing record is dropped, since the records there carry the
// evidence and evicting one for an address a caller has just made up would
// lift a block on demand; instead the failures of every address the table
// cannot hold are charged to one shared overflow record, and once that is
// spent every untracked address is refused too. Otherwise failing from
// more than the cap's worth of addresses (about 4096 IPv4 addresses or IPv6
// /64s) would switch the budget off. In apikey mode the keys Arcane
// already accepted still pass, so that costs the clients already served
// nothing. IPv6 /64s cannot fill the table from one /48: the /48 aggregate
// (see authBudget.factor) blocks the /48 first, unless it is turned off. The /48 table has the same
// cap; a /48 it cannot hold is not aggregated (its /64s still have their own
// budgets), since a shared record there would block every IPv6 client.
const maxTrackedAuthSources = 4096

// The IPv6 /48 aggregate (ARCANE_MCP_HTTP_AUTH_NETWORK_FACTOR, authBudget's
// factor, 10 by default): a /48 may have factor times
// ARCANE_MCP_HTTP_AUTH_MAX_FAILURES credentials
// refused within the failure window, across all of its /64s, before the
// whole /48 is blocked for the rest of that window. Each /64 is a budget of
// its own (see clientAddr.of), and whoever holds a /48 holds 65,536 of them:
// without the aggregate it could rotate past every per-address budget, and
// fill the address table until the shared overflow record refused every new
// client. With it, one /48 gets at most factor budgets' worth of guesses per
// window, wherever they come from, and never comes near the table's cap. A
// factor of 0 turns the aggregate off (each /64 keeps its own budget), for
// an operator whose clients share a /48 and who accepts the rotation.
//
// gitlab-mcp-server (05cdb35, AUB-006) blocks a /48 once ten of its /64s had
// one credential refused. That is reached by ten unrelated clients of a
// carrier that hands out one /64 per device inside a shared /48, each with
// one stale credential, and by anyone in the /48 who wants to deny it to
// the others with ten requests. Counting failures instead keeps the
// rotation bound and makes the block as costly to reach as factor exhausted
// address budgets. A /48 can still be denied on purpose by whoever spends
// that many guesses in it; the block then lasts what is left of the window.

// authBudget counts failed authentications per client address
// (ARCANE_MCP_HTTP_AUTH_MAX_FAILURES per ARCANE_MCP_HTTP_AUTH_FAILURE_WINDOW).
// An address that reaches the limit is blocked until the window that began
// with its first failure ends. A success does not reset the count: otherwise
// whoever holds one valid credential could interleave it with guesses.
type authBudget struct {
	max    int
	window time.Duration
	now    func() time.Time
	// factor sizes the /48 aggregate (see networkMax); 0 turns it off.
	factor int

	mu        sync.Mutex
	failures  map[string]*failureRecord
	overflow  failureRecord
	lastSweep time.Time
	warnedCap bool

	// networks is the /48 aggregate: the credentials refused from each
	// /48's /64s in the window.
	networks         map[string]*networkRecord
	lastNetworkSweep time.Time
	warnedNetworkCap bool
}

// networkRecord is the refused credentials of one /48 within the window
// that began with the first of them.
type networkRecord struct {
	count   int
	firstAt time.Time
}

type failureRecord struct {
	count   int
	firstAt time.Time
}

// newAuthBudget returns a budget of max failures per window, with a /48
// aggregate of networkFactor budgets (0: none), or nil (no budget) when max
// is 0.
func newAuthBudget(maxFailures int, window time.Duration, networkFactor int) *authBudget {
	if maxFailures <= 0 || window <= 0 {
		return nil
	}
	return &authBudget{
		max: maxFailures, window: window, now: time.Now, factor: max(networkFactor, 0),
		failures: map[string]*failureRecord{}, networks: map[string]*networkRecord{},
	}
}

// networkOf is the IPv6 /48 of a budget key that is an IPv6 /64, or "" for
// any other key (an IPv4 address, "unix"), which is not aggregated.
func networkOf(key string) string {
	p, err := netip.ParsePrefix(key)
	if err != nil || !p.Addr().Is6() || p.Bits() != 64 {
		return ""
	}
	return netip.PrefixFrom(p.Addr(), 48).Masked().String()
}

// blocked reports whether addr has spent its budget, and for how much longer
// it is blocked.
func (b *authBudget) blocked(addr string) (bool, time.Duration) {
	if b == nil {
		return false, 0
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.now()
	netBlocked, netLeft := b.networkBlockedLocked(networkOf(addr), now)
	addrBlocked, addrLeft := b.addressBlockedLocked(addr, now)
	return netBlocked || addrBlocked, max(netLeft, addrLeft)
}

// addressBlockedLocked is blocked for addr's own record (or the overflow
// one when the table does not hold addr).
func (b *authBudget) addressBlockedLocked(addr string, now time.Time) (bool, time.Duration) {
	rec, ok := b.failures[addr]
	if !ok {
		rec = &b.overflow
	}
	elapsed := now.Sub(rec.firstAt)
	if elapsed >= b.window {
		if ok {
			delete(b.failures, addr)
		}
		return false, 0
	}
	if rec.count < b.max {
		return false, 0
	}
	return true, b.window - elapsed
}

// networkBlockedLocked is blocked for the /48 aggregate of network ("" for
// none).
func (b *authBudget) networkBlockedLocked(network string, now time.Time) (bool, time.Duration) {
	rec, ok := b.networks[network]
	if !ok {
		return false, 0
	}
	elapsed := now.Sub(rec.firstAt)
	if elapsed >= b.window {
		delete(b.networks, network)
		return false, 0
	}
	if rec.count < b.networkMax() {
		return false, 0
	}
	return true, b.window - elapsed
}

// failNetwork charges a refused credential from addr, an IPv6 /64, to its
// /48 and reports whether that blocked the /48. Other keys are not
// aggregated, and nothing is with a factor of 0.
func (b *authBudget) failNetwork(addr string) bool {
	network := networkOf(addr)
	if b == nil || network == "" || b.factor == 0 {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.now()
	rec, ok := b.networks[network]
	switch {
	case ok && now.Sub(rec.firstAt) < b.window:
	case !ok && !b.networkRoomLocked(now):
		return false
	default:
		rec = &networkRecord{firstAt: now}
		b.networks[network] = rec
	}
	if rec.count >= b.networkMax() {
		return false
	}
	rec.count++
	return rec.count == b.networkMax()
}

// networkMax is the refused credentials a /48 may have in one window:
// factor times max, saturated rather than overflowed.
func (b *authBudget) networkMax() int {
	if b.factor > math.MaxInt/b.max {
		return math.MaxInt
	}
	return b.factor * b.max
}

// networkRoomLocked is roomLocked for the /48 table: a /48 it cannot hold
// is not aggregated rather than charged to a shared record.
func (b *authBudget) networkRoomLocked(now time.Time) bool {
	if len(b.networks) < maxTrackedAuthSources {
		return true
	}
	if now.Sub(b.lastNetworkSweep) >= b.window/8 {
		b.lastNetworkSweep = now
		for network, rec := range b.networks {
			if now.Sub(rec.firstAt) >= b.window {
				delete(b.networks, network)
			}
		}
	}
	if len(b.networks) < maxTrackedAuthSources {
		b.warnedNetworkCap = false
		return true
	}
	if !b.warnedNetworkCap {
		b.warnedNetworkCap = true
		slog.Warn("HTTP: the /48 auth-failure table is full, so failures from new IPv6 /48s are not aggregated until records lapse", "tracked", len(b.networks), "window", b.window)
	}
	return false
}

// fail records a failed authentication from addr and reports whether it
// spent the last of the budget.
func (b *authBudget) fail(addr string) bool {
	if b == nil {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.now()
	rec, ok := b.failures[addr]
	if ok && now.Sub(rec.firstAt) < b.window {
		rec.count++
		return rec.count == b.max
	}
	if !ok && !b.roomLocked(now) {
		return b.chargeLocked(&b.overflow, now)
	}
	b.failures[addr] = &failureRecord{count: 1, firstAt: now}
	return b.max == 1
}

// chargeLocked counts a failure on rec, starting its window anew when the
// last one has lapsed, and reports whether it spent the last of the budget.
func (b *authBudget) chargeLocked(rec *failureRecord, now time.Time) bool {
	if rec.count == 0 || now.Sub(rec.firstAt) >= b.window {
		*rec = failureRecord{count: 1, firstAt: now}
		return b.max == 1
	}
	rec.count++
	return rec.count == b.max
}

// roomLocked reports whether a new address may be tracked, sweeping lapsed
// records first; the sweep runs at most a few times per window, so a flood
// of new addresses at the cap does not make every request a full pass.
func (b *authBudget) roomLocked(now time.Time) bool {
	if len(b.failures) < maxTrackedAuthSources {
		return true
	}
	if now.Sub(b.lastSweep) >= b.window/8 {
		b.lastSweep = now
		for addr, rec := range b.failures {
			if now.Sub(rec.firstAt) >= b.window {
				delete(b.failures, addr)
			}
		}
	}
	if len(b.failures) < maxTrackedAuthSources {
		b.warnedCap = false
		return true
	}
	if !b.warnedCap {
		b.warnedCap = true
		slog.Warn("HTTP: the auth-failure table is full, so failures from new addresses are charged to one shared budget until records lapse", "tracked", len(b.failures), "window", b.window)
	}
	return false
}

// networkCount is the number of /48s tracked.
func (b *authBudget) networkCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.networks)
}

// size is the number of addresses tracked.
func (b *authBudget) size() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.failures)
}
