// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Command audit_e2e_gaps reports which catalog actions the live e2e suite
// has exercised, from the ledger the suite writes (test/e2e/.ledger.json).
// An action counts as covered on a surface when at least one call through
// that surface succeeded. Actions that cannot run in the disposable estate
// are listed with a reason in test/e2e/untested.yaml. The ledger format
// (either version) is read through cmd/audit_e2e_coverage/ledger; the
// committed, per-test coverage record is cmd/audit_e2e_coverage's job.
//
//	go run ./cmd/audit_e2e_gaps              # summary + gaps, exit 1 on gaps
//	go run ./cmd/audit_e2e_gaps -list        # every action with its status
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/jmrplens/arcane-mcp/v3/cmd/audit_e2e_coverage/ledger"
	"github.com/jmrplens/arcane-mcp/v3/internal/surfacecall"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
)

func main() {
	os.Exit(realMain(os.Args[1:], os.Stdout, os.Stderr))
}

// realMain is main without the process, returning the exit code.
func realMain(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("audit_e2e_gaps", flag.ContinueOnError)
	fs.SetOutput(stderr)
	ledgerPath := fs.String("ledger", "test/e2e/.ledger.json", "ledger written by the e2e suite")
	untestedPath := fs.String("untested", "test/e2e/untested.yaml", "actions that cannot run in the estate, with reasons")
	list := fs.Bool("list", false, "print every action's status")
	allow := fs.String("allow", "", "comma-separated actions this environment cannot reach (an external host it cannot connect to), accepted like untested ones")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if err := run(stdout, *ledgerPath, *untestedPath, *list, splitIDs(*allow)); err != nil {
		_, _ = fmt.Fprintln(stderr, "audit_e2e_gaps:", err)
		return 1
	}
	return 0
}

func splitIDs(s string) []string {
	var out []string
	for p := range strings.SplitSeq(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func run(w io.Writer, ledgerPath, untestedPath string, list bool, allow []string) error {
	cat, err := tools.BuildCatalog(actioncatalog.Options{})
	if err != nil {
		return err
	}
	if _, err = os.Stat(ledgerPath); err != nil {
		return fmt.Errorf("read ledger (run make test-e2e first): %w", err)
	}
	led, err := ledger.Load(ledgerPath)
	if err != nil {
		return err
	}
	reasons, err := loadReasons(cat, untestedPath, allow)
	if err != nil {
		return err
	}

	var g gaps
	for _, s := range cat.Actions() {
		status := g.classify(w, s.ID, led, reasons)
		if list {
			_, _ = fmt.Fprintf(w, "%-48s %s\n", s.ID, status)
		}
	}
	sort.Strings(g.missing)
	_, _ = fmt.Fprintf(w, "e2e coverage: %d/%d actions on all three surfaces, %d partial, %d untestable (listed), %d not exercised\n",
		len(g.full), cat.Len(), len(g.partial), len(g.excused), len(g.missing))
	if len(g.partial)+len(g.missing) == 0 {
		return nil
	}
	if !list {
		for _, id := range g.partial {
			_, _ = fmt.Fprintln(w, "  partial:", id)
		}
		for _, id := range g.missing {
			_, _ = fmt.Fprintln(w, "  missing:", id)
		}
	}
	return fmt.Errorf("%d actions lack live coverage on every surface", len(g.partial)+len(g.missing))
}

// loadReasons reads the untested actions and their reasons from
// untestedPath (a missing file lists none) and adds the -allow ones, all of
// which must be catalog actions.
func loadReasons(cat *actioncatalog.Catalog, untestedPath string, allow []string) (map[string]string, error) {
	var untested struct {
		Untested []struct {
			ID     string `yaml:"id"`
			Reason string `yaml:"reason"`
		} `yaml:"untested"`
	}
	if raw, err := os.ReadFile(filepath.Clean(untestedPath)); err == nil {
		if err = yaml.Unmarshal(raw, &untested); err != nil {
			return nil, fmt.Errorf("decode %s: %w", untestedPath, err)
		}
	}
	reasons := map[string]string{}
	for _, u := range untested.Untested {
		if _, ok := cat.Lookup(u.ID); !ok {
			return nil, fmt.Errorf("%s names %q, which is not a catalog action", untestedPath, u.ID)
		}
		if strings.TrimSpace(u.Reason) == "" {
			return nil, fmt.Errorf("%s: %q has no reason", untestedPath, u.ID)
		}
		reasons[u.ID] = u.Reason
	}
	for _, id := range allow {
		if _, ok := cat.Lookup(id); !ok {
			return nil, fmt.Errorf("-allow names %q, which is not a catalog action", id)
		}
		if reasons[id] == "" {
			reasons[id] = "not reachable from this environment (-allow)"
		}
	}
	return reasons, nil
}

// gaps sorts the catalog's actions by how much of the ledger covers them.
type gaps struct {
	full, partial, missing, excused []string
}

// classify files one action and returns its status line. An action that is
// covered but still listed as untested gets a note on w.
func (g *gaps) classify(w io.Writer, id string, led *ledger.Ledger, reasons map[string]string) string {
	var ok []string
	for _, surface := range surfacecall.Surfaces {
		if led.Successes(id, surface) > 0 {
			ok = append(ok, surface)
		}
	}
	switch {
	case len(ok) == len(surfacecall.Surfaces):
		g.full = append(g.full, id)
		if _, also := reasons[id]; also {
			_, _ = fmt.Fprintf(w, "note: %s is covered but still listed as untested\n", id)
		}
		return "covered"
	case reasons[id] != "":
		g.excused = append(g.excused, id)
		return "untested: " + reasons[id]
	case len(ok) > 0:
		g.partial = append(g.partial, id)
		return "only on " + strings.Join(ok, ", ")
	default:
		g.missing = append(g.missing, id)
		return "not exercised"
	}
}
