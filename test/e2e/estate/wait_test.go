// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package estate

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestBackoffNext(t *testing.T) {
	b := Backoff{Initial: 100 * time.Millisecond, Max: time.Second, Factor: 2}
	ms := time.Millisecond
	want := []time.Duration{100 * ms, 200 * ms, 400 * ms, 800 * ms, 1000 * ms, 1000 * ms}
	var cur time.Duration
	for i, w := range want {
		cur = b.Next(cur)
		if cur != w {
			t.Fatalf("step %d: Next = %v, want %v", i, cur, w)
		}
	}
}

func TestBackoffNextDegenerateFactor(t *testing.T) {
	b := Backoff{Initial: 50 * time.Millisecond, Max: time.Second, Factor: 0.5}
	if got := b.Next(50 * time.Millisecond); got != 50*time.Millisecond {
		t.Errorf("Next with factor < 1 = %v, want it held at Initial", got)
	}
	unbounded := Backoff{Initial: time.Millisecond, Factor: 10}
	if got := unbounded.Next(time.Second); got != 10*time.Second {
		t.Errorf("Next without Max = %v, want 10s", got)
	}
}

var fast = Backoff{Initial: time.Millisecond, Max: 2 * time.Millisecond, Factor: 2}

func TestUntilRetriesUntilDone(t *testing.T) {
	calls := 0
	err := Until(context.Background(), fast, "thing", func(context.Context) (bool, error) {
		calls++
		switch calls {
		case 1:
			return false, errors.New("connection refused")
		case 2:
			return false, nil
		default:
			return true, nil
		}
	})
	if err != nil || calls != 3 {
		t.Fatalf("Until = %v after %d calls, want nil after 3", err, calls)
	}
}

func TestUntilStopsOnPermanent(t *testing.T) {
	calls := 0
	sentinel := errors.New("401 unauthorized")
	err := Until(context.Background(), fast, "thing", func(context.Context) (bool, error) {
		calls++
		return false, Permanent(sentinel)
	})
	if !errors.Is(err, sentinel) || calls != 1 {
		t.Fatalf("Until = %v after %d calls, want the permanent error after 1", err, calls)
	}
	if Permanent(nil) != nil {
		t.Error("Permanent(nil) should be nil")
	}
}

func TestUntilReportsLastErrorOnDeadline(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	err := Until(ctx, fast, "edge online", func(context.Context) (bool, error) {
		return false, errors.New("status pending")
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Until error = %v, want it to wrap DeadlineExceeded", err)
	}
	if !strings.Contains(err.Error(), "edge online") || !strings.Contains(err.Error(), "status pending") {
		t.Errorf("Until error = %q, want what was awaited and the last probe error", err)
	}
}

func TestUntilDeadlineWithoutProbeError(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := Until(ctx, fast, "x", func(context.Context) (bool, error) { return false, nil })
	if !errors.Is(err, context.Canceled) || strings.Contains(err.Error(), "last error") {
		t.Fatalf("Until error = %v", err)
	}
}
