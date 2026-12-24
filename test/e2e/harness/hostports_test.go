// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package harness

import (
	"sync"
	"testing"
)

func TestNewHostPorts_StartsInRange(t *testing.T) {
	for range 1000 {
		if p := NewHostPorts().Take(1); p < hostPortMin || p >= hostPortMax {
			t.Fatalf("first port %d is outside [%d, %d)", p, hostPortMin, hostPortMax)
		}
	}
}

func TestHostPorts_Take(t *testing.T) {
	tests := []struct {
		name  string
		next  int
		takes []int
		want  []int
	}{
		{"blocks follow each other", 25000, []int{1, 2, 4, 1}, []int{25000, 25001, 25003, 25007}},
		{"a block may end on the last port", hostPortMax - 2, []int{2, 1}, []int{hostPortMax - 2, hostPortMin}},
		{"a block that does not fit starts over", hostPortMax - 1, []int{2, 1}, []int{hostPortMin, hostPortMin + 2}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := &HostPorts{next: tt.next}
			for i, n := range tt.takes {
				if got := p.Take(n); got != tt.want[i] {
					t.Fatalf("take %d: Take(%d) = %d, want %d", i, n, got, tt.want[i])
				}
			}
		})
	}
}

// TestHostPorts_Concurrent: parallel scenarios never share a port, over
// three quarters of the range and across its end.
func TestHostPorts_Concurrent(t *testing.T) {
	const workers, takes, size = 10, 250, 3
	p := &HostPorts{next: hostPortMax - 100}
	got := make(chan int, workers*takes)
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for range takes {
				got <- p.Take(size)
			}
		})
	}
	wg.Wait()
	close(got)
	seen := map[int]bool{}
	for first := range got {
		for port := first; port < first+size; port++ {
			if port < hostPortMin || port >= hostPortMax || seen[port] {
				t.Fatalf("port %d was handed out twice or is out of range", port)
			}
			seen[port] = true
		}
	}
}
