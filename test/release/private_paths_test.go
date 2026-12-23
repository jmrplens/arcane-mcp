// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package release

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/gitfixture"
)

// checkPlanUntracked runs make check-plan-untracked in dir and returns its
// output and whether it passed.
func checkPlanUntracked(t *testing.T, dir string) (string, bool) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("make and a POSIX shell are not part of a Windows checkout")
	}
	if _, err := exec.LookPath("make"); err != nil {
		t.Skip("make is not installed")
	}
	makefile, err := filepath.Abs(filepath.Join(root, "mk", "plan.mk"))
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), "make", "--no-print-directory", "-f", makefile, "check-plan-untracked")
	cmd.Dir = dir
	// A make that runs this test hands its own flags on (make -n would run nothing).
	cmd.Env = append(os.Environ(), "MAKEFLAGS=", "MFLAGS=", "MAKELEVEL=")
	out, err := cmd.CombinedOutput()
	return string(out), err == nil
}

// TestCheckPlanUntracked_TrackedPrivatePath_Fails adds one file to a
// repository, by force as `git add -f` does past .gitignore, and runs the gate.
func TestCheckPlanUntracked_TrackedPrivatePath_Fails(t *testing.T) {
	for _, tt := range []struct {
		path    string
		private bool
	}{
		{path: "plan/README.md", private: true},
		{path: "plan/a/ñ.md", private: true},
		{path: "Plan/README.md", private: true},
		{path: "plan", private: true}, // a link to the folder of another checkout
		{path: "agents/reviewer.md", private: true},
		{path: ".claude/agents/reviewer.md", private: true},
		{path: ".claude/settings.json", private: true},
		{path: "CLAUDE.local.md", private: true},
		{path: "NOTES-x.md", private: true},
		{path: "docs/notes-x.md", private: true},
		{path: "docs/NOTES-x/a.md", private: true},
		{path: "docs/plan/a.md"},
		{path: "planner/a.go"},
		{path: "internal/agents/a.go"},
		{path: "agents.md"},
		{path: "CLAUDE.md"},
		{path: "docs/release-notes-x.md"},
	} {
		t.Run(tt.path, func(t *testing.T) {
			gitfixture.OwnRepository(t)
			dir := t.TempDir()
			gitIn(t, dir, "init", "-q")
			for _, name := range []string{"README.md", tt.path} {
				file := filepath.Join(dir, filepath.FromSlash(name))
				if err := os.MkdirAll(filepath.Dir(file), 0o750); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(file, []byte("x\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			gitIn(t, dir, "add", "README.md")
			if out, ok := checkPlanUntracked(t, dir); !ok {
				t.Fatalf("the gate judged an untracked file:\n%s", out)
			}
			gitIn(t, dir, "add", "-f", tt.path)
			out, ok := checkPlanUntracked(t, dir)
			if ok == tt.private {
				t.Fatalf("tracked %s: passed %v, want %v\n%s", tt.path, ok, !tt.private, out)
			}
			if named := slices.Contains(strings.Split(out, "\n"), "  "+tt.path); named != tt.private {
				t.Errorf("tracked %s: named %v, want %v\n%s", tt.path, named, tt.private, out)
			}
		})
	}
}

// TestCheckPlanUntracked_NoRepository_Fails: a git that cannot answer is a
// failure, not an empty list.
func TestCheckPlanUntracked_NoRepository_Fails(t *testing.T) {
	gitfixture.OwnRepository(t)
	dir := t.TempDir()
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(dir))
	if out, ok := checkPlanUntracked(t, dir); ok {
		t.Errorf("the gate passed outside a repository:\n%s", out)
	}
}

// TestCheckPlanUntracked_Wired holds the gate to make check and to a step of
// ci.yml's generated job that no condition can skip.
func TestCheckPlanUntracked_Wired(t *testing.T) {
	mk, err := os.ReadFile(filepath.Join(root, "mk", "plan.mk"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(mk), "\ncheck: check-plan-untracked\n") {
		t.Error("make check does not run check-plan-untracked")
	}
	var wf struct {
		Jobs map[string]struct {
			If    string `yaml:"if"`
			Steps []struct {
				If  string `yaml:"if"`
				Run string `yaml:"run"`
			} `yaml:"steps"`
		} `yaml:"jobs"`
	}
	load(t, ".github/workflows/ci.yml", &wf)
	job, ran := wf.Jobs["generated"], false
	for _, step := range job.Steps {
		ran = ran || (step.Run == "make check-plan-untracked" && step.If == "")
	}
	if job.If != "" || !ran {
		t.Errorf("ci.yml's generated job (if %q) does not run make check-plan-untracked unconditionally", job.If)
	}
}
