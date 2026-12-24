// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package harness

import (
	"math/rand/v2"
	"sync"
)

// The range HostPorts hands out, [hostPortMin, hostPortMax). Nothing in an
// estate daemon's network namespace takes a port there on its own:
//   - 32768-60999 is Linux's ephemeral range (a new network namespace starts
//     with it, whatever the host's sysctl says): any outgoing connection may
//     hold a port of it, and Docker picks from it the host ports a container
//     leaves empty;
//   - 30000-32767 is where a Swarm manager picks the published ports a
//     service leaves empty;
//   - the ports below 20000 include the estate's fixed ones (2375, 2377,
//     3551, 3552, 7946, 18990).
const (
	hostPortMin = 20000
	hostPortMax = 30000
)

// HostPorts hands out the host ports that scenarios must name themselves on
// the estate's Docker daemons, because the port has to be known before the
// container exists or has to outlive a restart of it. The test process
// cannot probe them: the daemons run in network namespaces of their own.
// So every port comes from a range nothing else uses, and one process never
// gets the same port twice (until it has taken the whole range). The start
// is random, which keeps runs that share an estate apart.
type HostPorts struct {
	mu   sync.Mutex
	next int
}

// NewHostPorts returns a HostPorts that starts at a random port.
func NewHostPorts() *HostPorts {
	return &HostPorts{next: hostPortMin + rand.IntN(hostPortMax-hostPortMin)} //nolint:gosec // G404: a port number, not a secret
}

// Take reserves n consecutive ports and returns the first.
func (p *HostPorts) Take(n int) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.next+n > hostPortMax {
		p.next = hostPortMin
	}
	first := p.next
	p.next += n
	return first
}
