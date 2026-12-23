// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The static scan refuses a skip through a *testing.T anywhere but T's own
// Skip and Skipf (and a declared exception): a top-level Test's, a nested
// t.Run's, SkipNow, and t.T.Skip; a closure's t *T hides an outer
// t *testing.T.
func TestUnit_ScanSuite_RawSkips(t *testing.T) {
	dir := t.TempDir()
	files, err := filepath.Glob("testdata/suite/*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("testdata: %v %v", files, err)
	}
	for _, f := range files {
		raw, readErr := os.ReadFile(f)
		if readErr != nil {
			t.Fatal(readErr)
		}
		writeTestFile(t, filepath.Join(dir, filepath.Base(f)), string(raw))
	}
	writeTestFile(t, filepath.Join(dir, "zz_skips_test.go"), `package suite

import "testing"

type T struct{ *testing.T }

func (t *T) Skip(args ...any) { t.T.Skip(args...) }

func (t *T) Skipf(format string, args ...any) { t.T.Skipf(format, args...) }

func TestTop(t *testing.T) {
	t.Skip("top")
}

func TestNested(t *testing.T) {
	t.Run("x", func(tt *testing.T) {
		tt.SkipNow()
	})
	EachSurface(t, func(t *T) {
		t.Skipf("declared through T")
		t.T.Skip("through the embedded testing.T")
	})
}

func helperAllowed(tb *testing.T) { tb.Skip("allowed") }

func notATest(t *T, s *testing.B) { t.Skip("T's own"); s.Skip("a B") }

func notTestingT(o *other.T, x *T) { o.Skip("another package's T"); x.helper.Skip("a field that is not T") }

func receivers(t *testing.T, p *(testing.T)) { t.Cleanup(nil); helper().Skip("a call's result"); a.b.T.Skip("a deeper T") }

func noBody(t *testing.T)
`)
	rawSkipAllowed["helperAllowed"] = "a test of the exception"
	defer delete(rawSkipAllowed, "helperAllowed")
	res, err := scanSuite(dir, *testdataCatalog("alpha.nope"), []untestedEntry{{ID: "delta.never", Reason: "r"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range res.Findings {
		if strings.Contains(f, "skip-raw") {
			got = append(got, f)
		}
	}
	want := []string{
		"zz_skips_test.go:12: skip-raw: t.Skip in TestTop skips through testing.T",
		"zz_skips_test.go:17: skip-raw: tt.SkipNow in TestNested",
		"zz_skips_test.go:21: skip-raw: t.T.Skip in TestNested",
	}
	if len(got) != len(want) {
		t.Fatalf("skip findings = %d, want %d:\n%s", len(got), len(want), strings.Join(got, "\n"))
	}
	for i, w := range want {
		if !strings.HasPrefix(got[i], w) {
			t.Errorf("finding %d = %q, want %q", i, got[i], w)
		}
	}
}
