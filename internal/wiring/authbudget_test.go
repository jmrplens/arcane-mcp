// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package wiring

import (
	"fmt"
	"testing"
	"time"
)

func newTestBudget(t *testing.T, maxFailures int) (*authBudget, *fakeClock) {
	t.Helper()
	clock := &fakeClock{t: time.Unix(1_700_000_000, 0)}
	b := newAuthBudget(maxFailures, time.Minute, networkBudgetFactor)
	b.now = clock.now
	return b, clock
}

func TestAuthBudget_BlocksForTheRestOfTheWindow(t *testing.T) {
	b, clock := newTestBudget(t, 3)
	for i := 1; i <= 3; i++ {
		if blocked, _ := b.blocked("a"); blocked {
			t.Fatalf("blocked after %d failures", i-1)
		}
		if spent := b.fail("a"); spent != (i == 3) {
			t.Fatalf("failure %d: spent = %v", i, spent)
		}
		clock.advance(10 * time.Second)
	}
	blocked, left := b.blocked("a")
	if !blocked || left != 30*time.Second {
		t.Fatalf("blocked = %v for %v, want 30s (the window runs from the first failure)", blocked, left)
	}
	if blocked, _ = b.blocked("b"); blocked {
		t.Fatal("another address is blocked")
	}
	clock.advance(30 * time.Second)
	if blocked, _ = b.blocked("a"); blocked {
		t.Fatal("still blocked after the window")
	}
	if b.size() != 0 {
		t.Fatalf("a lapsed record is kept (%d)", b.size())
	}
	// A new window starts with the next failure.
	if b.fail("a") {
		t.Fatal("one failure spent a new window")
	}
}

func TestAuthBudget_LapsedRecordRestarts(t *testing.T) {
	b, clock := newTestBudget(t, 2)
	b.fail("a")
	clock.advance(time.Minute)
	if b.fail("a") {
		t.Fatal("a failure from a lapsed window counted")
	}
	if blocked, _ := b.blocked("a"); blocked {
		t.Fatal("blocked")
	}
}

func TestAuthBudget_OneFailureBudget(t *testing.T) {
	b, _ := newTestBudget(t, 1)
	if !b.fail("a") {
		t.Fatal("the only failure did not spend the budget")
	}
	if blocked, _ := b.blocked("a"); !blocked {
		t.Fatal("not blocked")
	}
}

func TestAuthBudget_Off(t *testing.T) {
	for _, b := range []*authBudget{newAuthBudget(0, time.Minute, networkBudgetFactor), newAuthBudget(5, 0, networkBudgetFactor)} {
		if b != nil {
			t.Fatal("a budget without a limit")
		}
		if b.fail("a") {
			t.Fatal("spent")
		}
		if blocked, _ := b.blocked("a"); blocked {
			t.Fatal("blocked")
		}
	}
}

// TestAuthBudget_BoundedMemory: at the cap no record is dropped; the
// failures of addresses the table cannot hold go to one shared record, and
// once that is spent every untracked address is blocked; lapsed records make
// room again.
func TestAuthBudget_BoundedMemory(t *testing.T) {
	b, clock := newTestBudget(t, 2)
	for i := range maxTrackedAuthSources {
		b.fail(fmt.Sprintf("10.0.%d.%d", i/256, i%256))
		b.fail(fmt.Sprintf("10.0.%d.%d", i/256, i%256))
	}
	if blocked, _ := b.blocked("new1"); blocked {
		t.Fatal("an untracked address is blocked before the overflow is spent")
	}
	if b.fail("new1") {
		t.Fatal("one overflow failure spent a budget of two")
	}
	if !b.fail("new2") {
		t.Fatal("the overflow failures of two addresses did not add up")
	}
	if blocked, _ := b.blocked("new3"); !blocked {
		t.Fatal("an untracked address passes once the overflow is spent")
	}
	if b.size() != maxTrackedAuthSources {
		t.Fatalf("size = %d", b.size())
	}
	if blocked, _ := b.blocked("10.0.0.0"); !blocked {
		t.Fatal("an existing record was dropped")
	}
	clock.advance(time.Minute)
	if blocked, _ := b.blocked("new3"); blocked {
		t.Fatal("the overflow block outlived its window")
	}
	b.fail("new4")
	if b.size() != 1 {
		t.Fatalf("size = %d, want the lapsed records swept and new4 tracked", b.size())
	}
}

// TestAuthBudget_ChargeRestartsALapsedWindow: a record whose window has
// lapsed (the shared overflow one is never swept) starts a new window with
// its next failure instead of counting on.
func TestAuthBudget_ChargeRestartsALapsedWindow(t *testing.T) {
	b, clock := newTestBudget(t, 1)
	rec := &failureRecord{}
	if !b.chargeLocked(rec, clock.now()) {
		t.Fatal("the first failure did not spend a budget of one")
	}
	clock.advance(time.Minute)
	if !b.chargeLocked(rec, clock.now()) || rec.count != 1 || !rec.firstAt.Equal(clock.now()) {
		t.Fatalf("after the window: %+v", rec)
	}
}
