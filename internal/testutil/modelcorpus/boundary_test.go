// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package modelcorpus

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// keyReaders are the only directories whose Go files may name Keys: the
// scorer, the two generators that publish about the key, and the fake
// provider, which replays it. Each produces no stimulus, which is what
// makes reading the answer safe there.
var keyReaders = []string{
	"internal/testutil/modelcorpus",
	"internal/testutil/modelcorpus/modelscore",
	"cmd/gen_model_corpus",
	"cmd/gen_model_results",
	"test/modeleval/provider",
}

// TestBoundary_OnlyTheScorerReadsTheKey walks the module and fails when a
// file outside keyReaders calls modelcorpus.Keys.
func TestBoundary_OnlyTheScorerReadsTheKey(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatalf("module root not found at %s: %v", root, err)
	}
	var offenders []string
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "node_modules", "dist", "site":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		dir := filepath.ToSlash(filepath.Dir(rel))
		if slices.Contains(keyReaders, dir) {
			return nil
		}
		body, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if strings.Contains(string(body), "modelcorpus.Keys(") {
			offenders = append(offenders, rel)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range offenders {
		t.Errorf("%s reads the corpus key; only %v may", o, keyReaders)
	}
}
