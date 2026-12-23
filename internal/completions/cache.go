// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package completions

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/internal/prompts"
)

// maxEntries caps the lists a cache keeps; expired ones go first, then the
// oldest.
const maxEntries = 128

// validValue reports whether a value can be suggested: one prompts/get
// accepts as an identifier (and a whole path segment of a resource URI).
func validValue(v string) bool { return prompts.ValidIdentifier(v) }

// sortStrings sorts s in place.
func sortStrings(s []string) { slices.Sort(s) }

// cache keeps the lists fetched from Arcane for a short time, so a user
// typing a value does not send one request per keystroke, and lets
// concurrent requests for the same list share one fetch. Failures are kept
// too, for the same time, so a failing Arcane is not asked again on every
// keystroke either. A cache belongs to one server, so in HTTP mode to one
// Arcane key.
type cache struct {
	ttl time.Duration
	now func() time.Time

	mu      sync.Mutex
	entries map[string]*entry
}

// entry is one list, being fetched while done is open.
type entry struct {
	done    chan struct{}
	items   []item
	err     error
	added   time.Time
	expires time.Time
	// fetched is set (under the cache's lock) once done is closed.
	fetched bool
}

func newCache(ttl time.Duration) *cache {
	if ttl <= 0 {
		ttl = DefaultTTL
	}
	return &cache{ttl: ttl, now: time.Now, entries: map[string]*entry{}}
}

// get returns the list under key: a fresh cached one, the one being fetched,
// or a new fetch. The fetch runs detached from ctx (bounded by timeout), so a
// client that closes its suggestion box does not fail the requests sharing
// it; get itself returns when ctx ends.
func (c *cache) get(ctx context.Context, key string, fetch func(context.Context) ([]item, error), timeout time.Duration) ([]item, error) {
	c.mu.Lock()
	e, ok := c.entries[key]
	if !ok || (e.fetched && !c.now().Before(e.expires)) {
		e = &entry{done: make(chan struct{}), added: c.now()}
		c.makeRoom()
		c.entries[key] = e
		fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
		go func() {
			defer cancel()
			items, err := fetch(fctx)
			c.mu.Lock()
			e.items, e.err, e.fetched, e.expires = items, err, true, c.now().Add(c.ttl)
			c.mu.Unlock()
			close(e.done)
		}()
	}
	c.mu.Unlock()
	select {
	case <-e.done:
		return e.items, e.err
	case <-ctx.Done():
		return nil, fmt.Errorf("completion lookup: %w", context.Cause(ctx))
	}
}

// makeRoom drops expired lists and, when the cache is still full, the oldest
// fetched one. Called with the lock held.
func (c *cache) makeRoom() {
	now := c.now()
	for k, e := range c.entries {
		if e.fetched && !now.Before(e.expires) {
			delete(c.entries, k)
		}
	}
	for len(c.entries) >= maxEntries {
		oldest := ""
		for k, e := range c.entries {
			if e.fetched && (oldest == "" || e.added.Before(c.entries[oldest].added)) {
				oldest = k
			}
		}
		if oldest == "" {
			return // every entry is being fetched; they are bounded by their timeout
		}
		delete(c.entries, oldest)
	}
}
