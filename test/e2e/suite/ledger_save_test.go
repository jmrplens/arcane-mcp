// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"

	e2eledger "github.com/jmrplens/arcane-mcp/v3/cmd/audit_e2e_coverage/ledger"
)

// ledgerWatchMargin is how long before go test's -timeout the watchdog
// saves the ledger. Encoding and writing it takes well under a second; the
// calls of the last margin are what a timed-out run loses.
const ledgerWatchMargin = time.Minute

// ledgerPath is where the run's ledger goes: ARCANE_E2E_LEDGER, else
// test/e2e/.ledger.json.
func ledgerPath() string {
	if p := os.Getenv("ARCANE_E2E_LEDGER"); p != "" {
		return p
	}
	return filepath.Join("..", ".ledger.json")
}

// ledgerSaver writes the run's ledger at the end of TestMain, or a little
// before go test's -timeout. The timeout's panic ends the process from the
// testing package's alarm goroutine, so TestMain's tail never runs and a
// long run would lose its whole ledger. The file logic (the checkpoint, its
// undo when the run finishes after all) is e2eledger.Saver's, unit-tested
// there; this is the timer and the flag it is set from.
type ledgerSaver struct {
	s e2eledger.Saver
}

// watch arms the watchdog from -timeout (nothing when there is none, or
// it leaves no room for the margin) and returns the function that disarms
// it. Armed before m.Run, whose alarm starts later, it fires at least the
// margin before the timeout.
func (s *ledgerSaver) watch(prov e2eledger.Run) (stop func()) {
	f := flag.Lookup("test.timeout")
	if f == nil {
		return func() {}
	}
	getter, isGetter := f.Value.(flag.Getter)
	if !isGetter {
		return func() {}
	}
	timeout, _ := getter.Get().(time.Duration)
	if timeout <= 2*ledgerWatchMargin {
		return func() {}
	}
	timer := time.AfterFunc(timeout-ledgerWatchMargin, func() {
		wrote, err := s.s.Checkpoint(ledger.l, prov, time.Now())
		switch {
		case err != nil:
			fmt.Fprintln(os.Stderr, "e2e: ledger watchdog:", err)
		case wrote:
			fmt.Fprintf(os.Stderr, "e2e: the run is %s from go test's -timeout (%s): the ledger so far is saved to %s as a run that timed out\n",
				ledgerWatchMargin, timeout, s.s.Path)
		}
	})
	return func() { timer.Stop() }
}

// final saves the finished run's ledger, first undoing the watchdog's
// checkpoint, if it took one.
func (s *ledgerSaver) final(prov e2eledger.Run) {
	if err := s.s.Final(ledger.l, prov); err != nil {
		if errors.Is(err, e2eledger.ErrUndo) {
			// Saving again would count the checkpoint twice: keep it.
			fmt.Fprintln(os.Stderr, "e2e: the ledger keeps the watchdog's partial save:", err)
			return
		}
		fmt.Fprintln(os.Stderr, "e2e: save ledger:", err)
	}
}
