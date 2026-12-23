// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package gitfixture_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/gitfixture"
)

// TestIsolate_UsesTheDirectorysRepository: with the variables of a git hook
// naming another repository and its index, and a global configuration that
// ignores every file, the fixture's own repository gets the file and the
// other one nothing.
func TestIsolate_UsesTheDirectorysRepository(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	git := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	other, own, home := t.TempDir(), t.TempDir(), t.TempDir()
	gitfixture.Isolate(t)
	git(other, "init", "-q")

	t.Setenv("GIT_DIR", filepath.Join(other, ".git"))
	t.Setenv("GIT_WORK_TREE", own)
	t.Setenv("GIT_INDEX_FILE", filepath.Join(other, ".git", "index"))
	ignore := filepath.Join(home, "ignore")
	global := filepath.Join(home, "gitconfig")
	for path, content := range map[string]string{
		ignore:                         "*\n",
		global:                         "[core]\n\texcludesFile = " + filepath.ToSlash(ignore) + "\n",
		filepath.Join(own, "file.txt"): "x\n",
	} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("GIT_CONFIG_GLOBAL", global)

	t.Run("fixture", func(t *testing.T) {
		gitfixture.Isolate(t)
		git(own, "init", "-q")
		git(own, "add", "file.txt")
		if got := git(own, "ls-files"); got != "file.txt" {
			t.Errorf("the fixture's index holds %q", got)
		}
		if got := git(other, "ls-files"); got != "" {
			t.Errorf("the other repository's index holds %q", got)
		}
	})
	if got := os.Getenv("GIT_DIR"); got != filepath.Join(other, ".git") {
		t.Errorf("GIT_DIR is %q after the test, want it restored", got)
	}
}
