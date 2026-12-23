// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package ledger

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// saverRun is a ledger midway through a run: TestA/dynamic finished, TestB's
// dynamic subtest is still running (calls, no status), and an unattributed
// call.
func saverRun() *Ledger {
	l := New()
	l.Call("TestA/dynamic", "a.b", "dynamic", KindMust, true, "")
	l.TestDone("TestA/dynamic", StatusPass, "")
	l.TestDone("TestA", StatusPass, "")
	l.Call("TestB/dynamic", "a.c", "dynamic", KindMust, true, "")
	l.Call("", "a.c", "dynamic", KindCall, true, "")
	return l
}

var saverNow = time.Date(2026, 12, 9, 3, 4, 5, 0, time.FixedZone("x", 3600))

func TestUnit_Saver_CheckpointWithoutPrior(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ledger.json")
	l := saverRun()
	s := &Saver{Path: path}
	wrote, err := s.Checkpoint(l, Run{ID: "r1", Started: "2026-12-09T00:00:00Z"}, saverNow)
	if err != nil || !wrote {
		t.Fatalf("Checkpoint = %v, %v", wrote, err)
	}
	checkCheckpoint(t, path)
	// The run's own ledger is left alone and goes on recording.
	if len(l.Runs) != 0 || l.Tests["TestB/dynamic"] != nil {
		t.Fatalf("Checkpoint changed the run's ledger: %+v %+v", l.Runs, l.Tests)
	}
	if wrote, err = s.Checkpoint(l, Run{ID: "r1"}, saverNow); wrote || err != nil {
		t.Fatalf("a second checkpoint = %v, %v", wrote, err)
	}

	// The run finishes: the file is as if the checkpoint never happened.
	l.TestDone("TestB/dynamic", StatusPass, "")
	if err = s.Final(l, Run{ID: "r1", ExitCode: 0}); err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(t.TempDir(), "ledger.json")
	alone := saverRun()
	alone.TestDone("TestB/dynamic", StatusPass, "")
	alone.AddRun(Run{ID: "r1"})
	if err = alone.SaveMerged(want); err != nil {
		t.Fatal(err)
	}
	sameFile(t, path, want)
	if wrote, err = s.Checkpoint(l, Run{ID: "r1"}, saverNow); wrote || err != nil {
		t.Fatalf("a checkpoint after Final = %v, %v", wrote, err)
	}
}

// checkCheckpoint checks the file a checkpoint of saverRun wrote, alone, as
// run r1: the run timed out, the unfinished subtest failed, nothing else
// changed.
func checkCheckpoint(t *testing.T, path string) {
	t.Helper()
	got, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Runs) != 1 {
		t.Fatalf("runs = %+v", got.Runs)
	}
	if r := got.Runs[0]; r.ID != "r1" || r.ExitCode != ExitTimeout || !r.TimedOut || r.Finished != "2026-12-09T02:04:05Z" {
		t.Fatalf("run = %+v", r)
	}
	if r := got.Tests["TestB/dynamic"]; r == nil || r.Status != StatusFail || r.Reason != TimeoutReason {
		t.Fatalf("TestB/dynamic = %+v, want failed with %q", r, TimeoutReason)
	}
	if r := got.Tests["TestA/dynamic"]; r.Status != StatusPass {
		t.Fatalf("a finished test changed: %+v", r)
	}
	// A parent without calls of its own has no status in any run.
	if r := got.Tests["TestB"]; r != nil {
		t.Fatalf("TestB = %+v, want no status", r)
	}
	if r := got.Tests[Unattributed]; r != nil {
		t.Fatalf("the unattributed call made a test: %+v", r)
	}
}

func TestUnit_Saver_CheckpointThenFinalWithPrior(t *testing.T) {
	dir := t.TempDir()
	path, want := filepath.Join(dir, "ledger.json"), filepath.Join(dir, "want.json")
	for _, p := range []string{path, want} {
		prior := New()
		prior.Call("TestZ/meta", "z.z", "meta", KindMust, true, "")
		prior.AddRun(Run{ID: "r0"})
		if err := prior.SaveMerged(p); err != nil {
			t.Fatal(err)
		}
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	l := saverRun()
	s := &Saver{Path: path}
	wrote, err := s.Checkpoint(l, Run{ID: "r1"}, saverNow)
	if err != nil || !wrote {
		t.Fatalf("Checkpoint = %v, %v", wrote, err)
	}
	mid, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(mid.Runs) != 2 || mid.Successes("z.z", "meta") != 1 || mid.Successes("a.c", "dynamic") != 2 {
		t.Fatalf("checkpoint merged = %+v", mid)
	}
	if err = s.Final(l, Run{ID: "r1"}); err != nil {
		t.Fatal(err)
	}
	alone := saverRun()
	alone.AddRun(Run{ID: "r1"})
	if err = alone.SaveMerged(want); err != nil {
		t.Fatal(err)
	}
	sameFile(t, path, want)

	// Without a checkpoint, Final is a plain merge.
	if err = os.WriteFile(path, before, 0o600); err != nil {
		t.Fatal(err)
	}
	plain := saverRun()
	if err = (&Saver{Path: path}).Final(plain, Run{ID: "r1"}); err != nil {
		t.Fatal(err)
	}
	sameFile(t, path, want)
}

func TestUnit_Saver_UndoFails(t *testing.T) {
	for _, withPrior := range []bool{false, true} {
		path := filepath.Join(t.TempDir(), "ledger.json")
		if withPrior {
			if err := New().SaveMerged(path); err != nil {
				t.Fatal(err)
			}
		}
		s := &Saver{Path: path}
		if _, err := s.Checkpoint(saverRun(), Run{ID: "r1"}, saverNow); err != nil {
			t.Fatal(err)
		}
		// A non-empty directory where the file was: neither removed nor
		// written over.
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(path, "x"), 0o750); err != nil {
			t.Fatal(err)
		}
		l := saverRun()
		if err := s.Final(l, Run{ID: "r1"}); !errors.Is(err, ErrUndo) {
			t.Fatalf("Final with prior %v = %v, want ErrUndo", withPrior, err)
		}
		if len(l.Runs) != 0 {
			t.Fatalf("Final added the run though it saved nothing: %+v", l.Runs)
		}
	}
}

func TestUnit_Saver_UndoFindsNoFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ledger.json")
	s := &Saver{Path: path}
	if _, err := s.Checkpoint(saverRun(), Run{ID: "r1"}, saverNow); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := s.Final(saverRun(), Run{ID: "r1"}); err != nil {
		t.Fatalf("Final after the checkpoint's file went = %v", err)
	}
	got, err := Load(path)
	if err != nil || len(got.Runs) != 1 || got.Runs[0].TimedOut {
		t.Fatalf("Final saved %+v, %v", got, err)
	}
}

func TestUnit_Saver_CheckpointErrors(t *testing.T) {
	dir := t.TempDir()
	// The path is a directory: it cannot be read.
	if wrote, err := (&Saver{Path: dir}).Checkpoint(saverRun(), Run{}, saverNow); wrote || err == nil {
		t.Fatalf("Checkpoint of a directory = %v, %v", wrote, err)
	}
	// A corrupt ledger: read, but not merged into.
	bad := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(bad, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := &Saver{Path: bad}
	if wrote, err := s.Checkpoint(saverRun(), Run{}, saverNow); wrote || err == nil {
		t.Fatalf("Checkpoint into a corrupt ledger = %v, %v", wrote, err)
	}
	// A failed checkpoint leaves nothing to undo: Final reports the corrupt
	// file as SaveMerged does, not ErrUndo.
	if err := s.Final(saverRun(), Run{}); err == nil || errors.Is(err, ErrUndo) {
		t.Fatalf("Final after a failed checkpoint = %v", err)
	}
}

// sameFile fails unless the files at got and want hold the same bytes.
func sameFile(t *testing.T, got, want string) {
	t.Helper()
	g, err := os.ReadFile(got)
	if err != nil {
		t.Fatal(err)
	}
	w, err := os.ReadFile(want)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(g, w) {
		t.Fatalf("%s differs from %s:\n%s\nwant:\n%s", got, want, g, w)
	}
}
