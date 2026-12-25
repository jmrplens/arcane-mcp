// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Command gen_site_stats writes site/src/data/stats.json, the figures the
// documentation site's landing pages show, so that nobody types them.
//
// Each figure has one source, read here:
//
//   - arcane: the vendored Arcane release (api/ARCANE_VERSION);
//   - actions, domains and kinds: the compiled-in catalog;
//   - tools, prompts and resources: a server on each surface, listed in
//     memory as a client lists it (cmd/internal/served);
//   - tokens: the estimate cmd/audit_tokens makes of each surface's tool
//     definitions, rounded (roundTokens) so that editing a usage note does
//     not make the file stale;
//   - routes: the Arcane operations and extra routes that map to an action,
//     the allowlisted ones left out (internal/inventory);
//   - e2e: the last recorded run of the live suite
//     (test/e2e/coverage-record.json), with the Arcane release it ran on,
//     which lags the catalog's while a release sync is under way.
//
// Usage:
//
//	go run ./cmd/gen_site_stats          # write the file (make gen-site-stats)
//	go run ./cmd/gen_site_stats -check   # fail when it is stale (make check)
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/jmrplens/arcane-mcp/v3/api"
	"github.com/jmrplens/arcane-mcp/v3/cmd/internal/served"
	"github.com/jmrplens/arcane-mcp/v3/internal/config"
	"github.com/jmrplens/arcane-mcp/v3/internal/inventory"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
)

const (
	outFile    = "site/src/data/stats.json"
	recordFile = "test/e2e/coverage-record.json"
)

// perSurface is one figure per tool surface.
type perSurface struct {
	Dynamic    int `json:"dynamic"`
	Meta       int `json:"meta"`
	Individual int `json:"individual"`
}

// kinds counts the actions by what a call does; the three add up to the
// catalog.
type kinds struct {
	Read        int `json:"read"`
	Write       int `json:"write"`
	Destructive int `json:"destructive"`
}

// routes counts the Arcane routes an action covers: operations of its
// OpenAPI document and routes it serves outside it.
type routes struct {
	Operations int `json:"operations"`
	Extra      int `json:"extra"`
}

// e2e is the last recorded run of the live suite.
type e2e struct {
	Arcane  string `json:"arcane"`
	Date    string `json:"date"`
	Actions int    `json:"actions"`
	// Covered counts the actions asserted on all three surfaces.
	Covered int `json:"covered"`
}

// stats is the file.
type stats struct {
	Arcane    string     `json:"arcane"`
	Actions   int        `json:"actions"`
	Domains   int        `json:"domains"`
	Kinds     kinds      `json:"kinds"`
	Tools     perSurface `json:"tools"`
	Tokens    perSurface `json:"tokens"`
	Routes    routes     `json:"routes"`
	Prompts   int        `json:"prompts"`
	Resources int        `json:"resources"` // templates included
	E2E       e2e        `json:"e2e"`
}

// collect reads every figure but the live suite's, from the code.
func collect(ctx context.Context, cat *actioncatalog.Catalog, inv *inventory.Inventory) (stats, error) {
	s := stats{
		Arcane:  strings.TrimSpace(api.ArcaneVersion),
		Actions: cat.Len(),
		Domains: len(cat.Domains()),
		Routes:  routes{Operations: len(inv.Operations())},
	}
	for _, covered := range inv.ExtraActions() {
		s.Routes.Extra += len(covered)
	}
	for _, a := range cat.Actions() {
		switch {
		case a.Destructive:
			s.Kinds.Destructive++
		case a.Mutating:
			s.Kinds.Write++
		default:
			s.Kinds.Read++
		}
	}
	for _, surface := range []struct {
		name          string
		tools, tokens *int
	}{
		{config.SurfaceDynamic, &s.Tools.Dynamic, &s.Tokens.Dynamic},
		{config.SurfaceMeta, &s.Tools.Meta, &s.Tokens.Meta},
		{config.SurfaceIndividual, &s.Tools.Individual, &s.Tokens.Individual},
	} {
		l, err := served.List(ctx, cat, surface.name)
		if err != nil {
			return stats{}, err
		}
		definitions, err := served.ModelDefinitions(l.Tools)
		if err != nil {
			return stats{}, fmt.Errorf("%s: %w", surface.name, err)
		}
		*surface.tools, *surface.tokens = len(l.Tools), roundTokens(served.EstimateTokens(string(definitions)))
		// The same on every surface.
		s.Prompts, s.Resources = len(l.Prompts), len(l.Resources)+len(l.Templates)
	}
	return s, nil
}

// roundTokens rounds an estimate to what it can claim: the nearest 50 below
// a thousand, as the pages write it, and two significant digits from there.
func roundTokens(n int) int {
	step := 50
	if n >= 1000 {
		step = 100
		for n/step >= 100 {
			step *= 10
		}
	}
	return (n + step/2) / step * step
}

// readRecord reads the live suite's figures from its committed record.
func readRecord(root string) (e2e, error) {
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(recordFile))) //nolint:gosec // a repository file
	if err != nil {
		return e2e{}, fmt.Errorf("read the e2e record: %w", err)
	}
	var record struct {
		Run struct {
			Date          string `json:"date"`
			ArcaneVersion string `json:"arcaneVersion"`
		} `json:"run"`
		Summary struct {
			Actions  int            `json:"actions"`
			Statuses map[string]int `json:"statuses"`
		} `json:"summary"`
	}
	if err = json.Unmarshal(data, &record); err != nil {
		return e2e{}, fmt.Errorf("%s: %w", recordFile, err)
	}
	r := e2e{
		Arcane: record.Run.ArcaneVersion, Date: record.Run.Date,
		Actions: record.Summary.Actions, Covered: record.Summary.Statuses["covered"],
	}
	// A record whose format moved would otherwise publish zeros.
	if r.Arcane == "" || r.Date == "" || r.Actions == 0 || r.Covered == 0 {
		return e2e{}, fmt.Errorf("%s: no run date, Arcane release or covered actions (%+v)", recordFile, r)
	}
	return r, nil
}

func run(ctx context.Context, root string, check bool, stdout io.Writer) error {
	record, err := readRecord(root)
	if err != nil {
		return err
	}
	inv, err := inventory.Load()
	if err != nil {
		return err
	}
	cat, err := tools.BuildCatalog(actioncatalog.Options{})
	if err != nil {
		return err
	}
	s, err := collect(ctx, cat, inv)
	if err != nil {
		return err
	}
	s.E2E = record
	content, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return fmt.Errorf("encode %s: %w", outFile, err)
	}
	content = append(content, '\n')
	path := filepath.Join(root, filepath.FromSlash(outFile))
	if check {
		current, readErr := os.ReadFile(path) //nolint:gosec // a repository file
		if readErr != nil || !bytes.Equal(current, content) {
			return fmt.Errorf("%s is stale (run make gen-site-stats)", outFile)
		}
		_, _ = fmt.Fprintf(stdout, "%s is current\n", outFile)
		return nil
	}
	if err = os.WriteFile(path, content, 0o644); err != nil { //nolint:gosec // a committed, world-readable file
		return fmt.Errorf("write %s: %w", outFile, err)
	}
	_, _ = fmt.Fprintf(stdout, "wrote %s\n", outFile)
	return nil
}

func cli(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("gen_site_stats", flag.ContinueOnError)
	flags.SetOutput(stderr)
	check := flags.Bool("check", false, "fail when "+outFile+" is stale instead of writing it")
	root := flags.String("root", ".", "repository root")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if err := run(context.Background(), *root, *check, stdout); err != nil {
		_, _ = fmt.Fprintln(stderr, "gen_site_stats:", err)
		return 1
	}
	return 0
}

func main() { os.Exit(cli(os.Args[1:], os.Stdout, os.Stderr)) }
