// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package release

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// decisionsPage is where the decisions cited as D<number> are explained.
const decisionsPage = "docs/decisions.md"

var (
	// No \b here: with one the search cannot skip to the next D, and the
	// whole tree takes ten times as long. citedDecisions looks at both ends.
	decisionCitation = regexp.MustCompile(`D([1-9]\d?)(?:-D([1-9]\d?))?`)
	decisionHeading  = regexp.MustCompile(`(?m)^## D([1-9]\d?): \S`)
)

// citedDecisions are the numbers text cites, sorted, a range (D36-D38) with
// every number in it.
func citedDecisions(text []byte) []int {
	inWord := func(i int) bool {
		if i < 0 || i >= len(text) {
			return false
		}
		c := text[i]
		return c == '_' || '0' <= c && c <= '9' || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z'
	}
	var out []int
	for _, m := range decisionCitation.FindAllSubmatchIndex(text, -1) {
		if inWord(m[0]-1) || inWord(m[1]) {
			continue
		}
		first, _ := strconv.Atoi(string(text[m[2]:m[3]]))
		last := first
		if m[4] >= 0 {
			last, _ = strconv.Atoi(string(text[m[4]:m[5]]))
		}
		for n := min(first, last); n <= max(first, last); n++ {
			out = append(out, n)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// explainedDecisions are the numbers that have a heading in page.
func explainedDecisions(page []byte) []int {
	var out []int
	for _, m := range decisionHeading.FindAllSubmatch(page, -1) {
		n, _ := strconv.Atoi(string(m[1]))
		out = append(out, n)
	}
	return out
}

// readsDecisions reports whether a tracked file is prose or code of this
// project: not a lockfile or Arcane's vendored document, whose hashes and
// names can look like a number, nor this test, whose cases are made up, nor
// a private folder of one checkout (make check-plan-untracked keeps those
// out of the published tree).
func readsDecisions(path string) bool {
	switch path {
	case "site/pnpm-lock.yaml", "api/arcane.openapi.json", decisionsPage, "test/release/decisions_test.go":
		return false
	}
	for _, private := range []string{"plan/", "agents/", ".claude/", "NOTES-"} {
		if strings.HasPrefix(path, private) {
			return false
		}
	}
	return true
}

func TestCitedDecisions(t *testing.T) {
	for _, tt := range []struct {
		text string
		want []int
	}{
		{"held to ASCII (D47).", []int{47}},
		{"D44's rule, D7 and D44 again", []int{7, 44}},
		{"(D29, D36-D38, D41)", []int{29, 36, 37, 38, 41}},
		{"model D-23, 0xD5F, ID47, D470, D4_, D0, d47", nil},
	} {
		if got := citedDecisions([]byte(tt.text)); !slices.Equal(got, tt.want) {
			t.Errorf("citedDecisions(%q) = %v, want %v", tt.text, got, tt.want)
		}
	}
	page := "# Design decisions\n\n## D5: Schemas\n\nD6 is not a heading.\n\n### D7: too deep\n\n## D8:\n\n## D59: Help\n"
	if got := explainedDecisions([]byte(page)); !slices.Equal(got, []int{5, 59}) {
		t.Errorf("explainedDecisions = %v, want [5 59]", got)
	}
}

// trackedText returns the content of a tracked file, or nil for one that is
// no text to read: deleted and not committed yet, a link, or binary.
func trackedText(t *testing.T, path string) []byte {
	t.Helper()
	file := filepath.Join(root, filepath.FromSlash(path))
	info, err := os.Lstat(file)
	if errors.Is(err, fs.ErrNotExist) || err == nil && !info.Mode().IsRegular() {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	text, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.IndexByte(text, 0) >= 0 {
		return nil
	}
	return text
}

// trackedFiles lists the files git tracks, and skips the test where there is
// no list.
func trackedFiles(t *testing.T) []string {
	t.Helper()
	if _, err := os.Stat(filepath.Join(root, ".git")); errors.Is(err, fs.ErrNotExist) {
		t.Skip("not a git checkout: there is no list of tracked files")
	}
	cmd := exec.CommandContext(t.Context(), "git", "ls-files", "-z")
	cmd.Dir = root
	list, err := cmd.Output()
	if err != nil {
		t.Fatalf("git ls-files: %v", err)
	}
	return strings.Split(strings.TrimRight(string(list), "\x00"), "\x00")
}

// TestDecisions_EveryCitedNumber_HasAHeading reads every text file git
// tracks: a reader who meets D47 in a comment finds it in docs/decisions.md.
func TestDecisions_EveryCitedNumber_HasAHeading(t *testing.T) {
	files := trackedFiles(t)
	explained := explainedDecisions(trackedText(t, decisionsPage))
	if !slices.IsSorted(explained) || len(slices.Compact(slices.Clone(explained))) != len(explained) {
		t.Errorf("%s: the headings are D%v, want one per decision, in order", decisionsPage, explained)
	}
	read := 0
	for _, path := range files {
		if !readsDecisions(path) {
			continue
		}
		text := trackedText(t, path)
		if text != nil {
			read++
		}
		for _, n := range citedDecisions(text) {
			if !slices.Contains(explained, n) {
				t.Errorf("%s cites D%d, which has no heading in %s: explain it there or name the rule itself", path, n, decisionsPage)
			}
		}
	}
	if read < 500 {
		t.Fatalf("only %d files were read: the list of tracked files is not the repository's", read)
	}
}
