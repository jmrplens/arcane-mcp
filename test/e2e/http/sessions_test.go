// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build httpe2e

package httpe2e

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/test/e2e/harness"
)

// TestSessions_ConcurrentAndIsolated runs many SDK client sessions at once
// on one server, half with each per-client key, each calling with its own
// environment: every answer belongs to its caller, every Arcane request
// carries its caller's key, and closing one session leaves the others
// working.
func TestSessions_ConcurrentAndIsolated(t *testing.T) {
	const sessions = 12
	f := fake(t)
	p := start(t, config(f))
	keys := []string{clientKeyA, clientKeyB}
	callers := make([]*harness.RemoteCaller, sessions)
	for i := range sessions {
		callers[i] = connect(t, p, "dynamic", http.Header{"X-Arcane-API-Key": {keys[i%2]}})
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	errs := make(chan error, sessions)
	for i, rc := range callers {
		wg.Go(func() {
			if err := listOwnEnvironment(ctx, rc, i); err != nil {
				errs <- err
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	// Each client key was checked once with /api/auth/me before its first
	// server was built (D56): only the calls are counted.
	for _, r := range containerCalls(f) {
		var i int
		if _, err := fmt.Sscanf(r.Path, "/api/agents/env-%02d/containers", &i); err != nil {
			t.Errorf("unexpected Arcane request %+v", r)
			continue
		}
		if r.APIKey != keys[i%2] {
			t.Errorf("session %d's request carried key %q, want %q", i, r.APIKey, keys[i%2])
		}
	}
	if n := len(containerCalls(f)); n != sessions*3 {
		t.Errorf("Arcane saw %d requests, want %d", n, sessions*3)
	}

	// Ending one session does not touch another.
	if closeErr := callers[0].Close(); closeErr != nil {
		t.Errorf("close session 0: %v", closeErr)
	}
	if res, err := callers[1].Call(ctx, "container.list", nil, false); err != nil || res.IsError {
		t.Errorf("session 1 after session 0 closed: %v %+v", err, res)
	}
	other := connect(t, p, "dynamic", nil)
	if res, err := other.Call(ctx, "container.list", nil, false); err != nil || res.IsError {
		t.Errorf("a new session after another closed: %v %+v", err, res)
	}
}

// listOwnEnvironment calls container.list three times for session i's own
// environment and checks every answer belongs to it.
func listOwnEnvironment(ctx context.Context, rc *harness.RemoteCaller, i int) error {
	env := fmt.Sprintf("env-%02d", i)
	for range 3 {
		res, err := rc.Call(ctx, "container.list", map[string]any{"environmentId": env}, false)
		if err != nil {
			return fmt.Errorf("session %d: %w", i, err)
		}
		if res.IsError {
			return fmt.Errorf("session %d: %s", i, res.Text)
		}
		items, _ := res.Data["items"].([]any)
		for _, it := range items {
			if m, _ := it.(map[string]any); m["environmentId"] != env {
				return fmt.Errorf("session %d got an answer for %v", i, m["environmentId"])
			}
		}
	}
	return nil
}
