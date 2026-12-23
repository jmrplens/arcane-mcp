// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package ledger

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// ExitTimeout is the exit code a checkpoint records: go test's status after
// its -timeout panic.
const ExitTimeout = 2

// TimeoutReason is the reason a checkpoint gives the tests it finds unfinished.
const TimeoutReason = "cut by go test -timeout"

// ErrUndo is a Final that could not undo the checkpoint, and so saved
// nothing: the file keeps the checkpoint, and saving again would count it twice.
var ErrUndo = errors.New("the checkpoint could not be undone")

// Saver writes one run's ledger into the file at Path, merged into what the
// file already holds, in effect once. A long run whose go test -timeout
// panic would end it before its own save takes a Checkpoint shortly before
// the timeout: what the run has recorded so far, as a run that timed out.
// If the run finishes after all, Final puts the file back as it was before
// the checkpoint and saves the whole run, so nothing is counted twice.
// The methods are safe to call from different goroutines (the checkpoint
// from a timer, Final from TestMain).
type Saver struct {
	Path string

	mu    sync.Mutex
	done  bool   // Final ran: no checkpoint after it
	saved bool   // a checkpoint wrote the file
	prior []byte // the file before the checkpoint, nil when there was none
}

// Checkpoint saves a copy of l with run, which it marks as ended by go
// test's -timeout at now: exit code ExitTimeout, TimedOut, and every test
// that made calls but has no final status (the ones still running) failed
// with TimeoutReason. l itself is not
// changed and goes on recording. It reports whether it wrote the file:
// not after Final, nor after an earlier checkpoint.
func (s *Saver) Checkpoint(l *Ledger, run Run, now time.Time) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.done || s.saved {
		return false, nil
	}
	prior, err := os.ReadFile(filepath.Clean(s.Path))
	switch {
	case err == nil:
	case errors.Is(err, os.ErrNotExist):
		prior = nil
	default:
		return false, fmt.Errorf("checkpoint: read the ledger: %w", err)
	}
	snap := l.snapshot()
	snap.failUnfinished()
	run.Finished, run.ExitCode, run.TimedOut = now.UTC().Format(time.RFC3339), ExitTimeout, true
	snap.AddRun(run)
	if err = snap.SaveMerged(s.Path); err != nil {
		return false, fmt.Errorf("checkpoint: %w", err)
	}
	s.saved, s.prior = true, prior
	return true, nil
}

// snapshot is a deep copy of l, taken under l's lock while the run goes on
// recording calls.
func (l *Ledger) snapshot() *Ledger {
	l.mu.Lock()
	defer l.mu.Unlock()
	s := New()
	s.Merge(l)
	return s
}

// failUnfinished fails every test that made calls but has no final status.
// The suite records the status of every test that makes calls when it ends,
// so those are the ones still running. A parent that made no calls of its
// own gets no status in any run, and is left alone, as are the calls of no
// test (Unattributed). l is a snapshot (Checkpoint): no entry of it is nil.
func (l *Ledger) failUnfinished() {
	for _, bySurface := range l.Actions {
		for _, e := range bySurface {
			for test := range e.Tests {
				if test != Unattributed && l.Tests[test] == nil {
					l.TestDone(test, StatusFail, TimeoutReason)
				}
			}
		}
	}
}

// Final saves l with run, the finished run, first undoing the checkpoint if
// there was one. When the undo fails it saves nothing and returns an error
// wrapping ErrUndo: the file then keeps the checkpoint. No checkpoint is
// taken after Final.
func (s *Saver) Final(l *Ledger, run Run) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.done = true
	if s.saved {
		if err := s.undo(); err != nil {
			return fmt.Errorf("%w: %w", ErrUndo, err)
		}
		s.saved, s.prior = false, nil
	}
	l.AddRun(run)
	return l.SaveMerged(s.Path)
}

// undo puts the file back as it was before the checkpoint: the earlier
// bytes, or no file. A file already gone is no file.
func (s *Saver) undo() error {
	if s.prior != nil {
		if err := os.WriteFile(s.Path, s.prior, 0o644); err != nil { //nolint:gosec // the ledger holds no secrets
			return fmt.Errorf("write back the earlier ledger: %w", err)
		}
		return nil
	}
	if err := os.Remove(s.Path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove the checkpoint: %w", err)
	}
	return nil
}
