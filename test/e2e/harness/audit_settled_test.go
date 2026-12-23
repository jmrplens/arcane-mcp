// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package harness

import (
	"context"
	"testing"
	"time"
)

// TestAwaitSettled: Await returns a call's first record, the pending one
// of a question sent in its result; AwaitSettled passes over it for the
// record of the retried call, and finds nothing while only the pending one
// is there.
func TestAwaitSettled(t *testing.T) {
	buf := &SyncBuffer{}
	a := NewAuditLog(buf)
	mark := a.Mark()
	_, _ = buf.Write([]byte(`time=t level=INFO msg="tool call" surface=dynamic tool=arcane_execute_action action=volume.delete outcome=pending duration=1ms` + "\n"))
	ctx := context.Background()
	if r, ok := a.Await(ctx, mark, "dynamic", "arcane_execute_action", "volume.delete", time.Second); !ok || r.Outcome != OutcomePending {
		t.Fatalf("Await = %+v, %v", r, ok)
	}
	if r, ok := a.AwaitSettled(ctx, mark, "dynamic", "arcane_execute_action", "volume.delete", 50*time.Millisecond); ok {
		t.Fatalf("AwaitSettled with only a pending record = %+v", r)
	}
	go func() {
		time.Sleep(20 * time.Millisecond)
		_, _ = buf.Write([]byte(`time=t level=INFO msg="tool call" surface=dynamic tool=arcane_execute_action action=volume.delete outcome=declined reason=decline duration=1ms` + "\n"))
	}()
	if r, ok := a.AwaitSettled(ctx, mark, "dynamic", "arcane_execute_action", "volume.delete", 5*time.Second); !ok || r.Outcome != "declined" || r.Reason != "decline" {
		t.Fatalf("AwaitSettled = %+v, %v", r, ok)
	}
}
