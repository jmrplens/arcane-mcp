// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Command gen_model_corpus publishes the model evaluation corpus
// (internal/testutil/modelcorpus) as a ledger: test/modeleval/corpus.md,
// case by case, and a summary block in the model evaluation page of the
// site, in English and Spanish. It also checks every action the corpus
// names against the catalog this tree builds.
//
// Read the ledger as breadth, never as coverage: it says which actions a
// model is asked to reach, and nothing about how well any model reaches
// them. That is cmd/gen_model_results.
//
//	go run ./cmd/gen_model_corpus          # write
//	go run ./cmd/gen_model_corpus -check   # exit 1 when anything is stale
//
// It is one of the sanctioned readers of the corpus key: what it publishes
// is about the key, and it produces no stimulus.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
)

// Where the ledger and the pages are, relative to the repository root.
const (
	ledgerPath = "test/modeleval/corpus.md"
	pageEN     = "site/src/content/docs/testing/model-evaluation.md"
	pageES     = "site/src/content/docs/es/testing/model-evaluation.md"
	blockBegin = "<!-- gen_model_corpus:begin -->"
	blockEnd   = "<!-- gen_model_corpus:end -->"
	ledgerURL  = "https://github.com/jmrplens/arcane-mcp/blob/main/test/modeleval/corpus.md"
	regenerate = "make gen-model-corpus"
)

var exit = os.Exit

func main() {
	check := flag.Bool("check", false, "report a stale ledger or page block instead of writing")
	root := flag.String("root", ".", "repository root")
	flag.Parse()
	if err := run(*root, *check, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "gen_model_corpus:", err)
		exit(1)
	}
}

// errStale is returned by a check that found a difference.
var errStale = errors.New("stale")

// run builds the catalog, checks the corpus against it, and writes or
// checks the ledger and the two page blocks.
func run(root string, check bool, out io.Writer) error {
	cat, err := tools.BuildCatalog(actioncatalog.Options{})
	if err != nil {
		return err
	}
	b, err := newBreadth(cat)
	if err != nil {
		return err
	}
	files := map[string]func(string) (string, error){
		ledgerPath: func(string) (string, error) { return b.ledger(), nil },
		pageEN: func(old string) (string, error) {
			return replaceBlock(old, b.summary(english))
		},
		pageES: func(old string) (string, error) {
			return replaceBlock(old, b.summary(spanish))
		},
	}
	var stale []string
	for _, rel := range []string{ledgerPath, pageEN, pageES} {
		changed, syncErr := syncFile(root, rel, files[rel], check, out)
		if syncErr != nil {
			return syncErr
		}
		if changed && check {
			stale = append(stale, rel)
		}
	}
	if len(stale) > 0 {
		return fmt.Errorf("%w: %s; run %s", errStale, strings.Join(stale, ", "), regenerate)
	}
	_, _ = fmt.Fprintf(out, "gen_model_corpus: %d cases, %d steps, %d of %d actions, %d of %d domains\n",
		b.cases, b.steps, len(b.actions), b.catalogActions, len(b.domains), b.catalogDomains)
	return nil
}

// syncFile renders the file at rel (under root) from its current content
// and, unless check is set, writes it when it changed. It reports whether
// it changed. Only the ledger may be missing.
func syncFile(root, rel string, render func(string) (string, error), check bool, out io.Writer) (bool, error) {
	path := filepath.Join(root, rel)
	old, err := os.ReadFile(path) //nolint:gosec // G304: one of this command's own paths under the root
	if err != nil && (rel != ledgerPath || !errors.Is(err, os.ErrNotExist)) {
		return false, fmt.Errorf("read %s: %w", rel, err)
	}
	updated, err := render(string(old))
	if err != nil {
		return false, fmt.Errorf("%s: %w", rel, err)
	}
	if updated == string(old) {
		return false, nil
	}
	if check {
		return true, nil
	}
	if err = os.WriteFile(path, []byte(updated), 0o644); err != nil { //nolint:gosec // G306: a committed documentation file
		return false, fmt.Errorf("write %s: %w", rel, err)
	}
	_, _ = fmt.Fprintf(out, "gen_model_corpus: wrote %s\n", rel)
	return true, nil
}

// replaceBlock replaces what lies between two markers.
func replaceBlock(text, body string) (string, error) {
	i := strings.Index(text, blockBegin)
	j := strings.Index(text, blockEnd)
	if i < 0 || j < 0 || j < i {
		return "", fmt.Errorf("the markers %s and %s are missing or out of order", blockBegin, blockEnd)
	}
	return text[:i+len(blockBegin)] + "\n" + strings.TrimRight(body, "\n") + "\n" + text[j:], nil
}
