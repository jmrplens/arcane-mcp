// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// run_test.go is the live run: every configured model, on every configured
// surface, against the evaluation's own Arcane (scripts/target.sh). It skips
// when MODELEVAL_MODELS is unset, so `go test -tags e2e ./...` never starts
// one by accident, and a real provider additionally needs MODELEVAL_SPEND=yes.
//
//	MODELEVAL_MODELS=fake:perfect make modeleval
//	MODELEVAL_MODELS=anthropic:<model> MODELEVAL_SPEND=yes make modeleval

package modeleval

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// repoRoot is the repository root, two levels above this package.
func repoRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func TestModelEval(t *testing.T) {
	if os.Getenv(SettingModels) == "" {
		t.Skipf("%s is not set; e.g. %s=fake:perfect (free) or anthropic:<model> with %s=yes (paid)", SettingModels, SettingModels, SettingSpend)
	}
	root := repoRoot(t)
	cfg, err := parseRunConfig(os.Getenv, root)
	if err != nil {
		t.Fatal(err)
	}
	var log bytes.Buffer
	r, closeRunner, err := newRunner(t.Context(), cfg, os.Getenv, root, testWriter{t})
	if err != nil {
		t.Fatal(err)
	}
	defer closeRunner()
	if err = ensureFixtureImage(t.Context(), r.harness); err != nil {
		t.Fatalf("pull the fixture image: %v", err)
	}
	if err = os.RemoveAll(cfg.Dir); err != nil {
		t.Fatal(err)
	}
	var rows []summaryRow
	for _, spec := range cfg.Models {
		for _, surface := range cfg.Surfaces {
			shard, path, runErr := r.runShard(t.Context(), spec, surface)
			if runErr != nil {
				t.Fatalf("%s on %s: %v", spec.Raw, surface, runErr)
			}
			t.Logf("wrote %s", path)
			rows = append(rows, summarize(shard, r.actionInfo))
		}
	}
	writeSummary(&log, rows, r.budget.used())
	if err = os.WriteFile(filepath.Join(cfg.Dir, "summary.txt"), log.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Log("\n" + log.String())
}

// testWriter sends the runner's progress lines to the test log.
type testWriter struct{ t *testing.T }

func (w testWriter) Write(p []byte) (int, error) {
	w.t.Log(string(bytes.TrimRight(p, "\n")))
	return len(p), nil
}
