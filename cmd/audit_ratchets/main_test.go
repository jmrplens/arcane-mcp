// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/gitfixture"
)

// gitRepo is a scratch repository the tests commit trees to.
type gitRepo struct {
	t   *testing.T
	dir string
}

func newRepo(t *testing.T) gitRepo {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	gitfixture.Isolate(t)
	r := gitRepo{t, t.TempDir()}
	r.git("init", "-q", "-b", "main")
	return r
}

func (r gitRepo) git(args ...string) string {
	r.t.Helper()
	cmd := exec.CommandContext(r.t.Context(), "git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Dir = r.dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// commit writes files (an empty content removes the file) and commits.
func (r gitRepo) commit(msg string, files map[string]string) string {
	r.t.Helper()
	for p, content := range files {
		full := filepath.Join(r.dir, filepath.FromSlash(p))
		if content == "" {
			if err := os.Remove(full); err != nil {
				r.t.Fatal(err)
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
			r.t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
			r.t.Fatal(err)
		}
	}
	r.git("add", "-A")
	r.git("commit", "-q", "--allow-empty", "-m", msg)
	return r.git("rev-parse", "HEAD")
}

func (r gitRepo) run(args ...string) (code int, stdout, stderr string) {
	r.t.Helper()
	var out, errOut bytes.Buffer
	code = runMain(context.Background(), append([]string{"-dir", r.dir}, args...), &out, &errOut)
	return code, out.String(), errOut.String()
}

const (
	open    = `{"open": true}`
	written = `{"overview": {"en": ["x"], "es": ["x"]}}`
)

// baseTree is main's tree in these tests: floor 462/5, one of two
// overviews open.
func baseTree() map[string]string {
	return map[string]string{
		floorPath:                 `{"covered": 462, "modes": 5}`,
		overviewsPath + "/a.json": open,
		overviewsPath + "/b.json": written,
		"README.md":               "x",
	}
}

func TestRunMain_LoweringAndGrowthFail_OtherChangesPass(t *testing.T) {
	r := newRepo(t)
	r.commit("base", baseTree())
	tests := []struct {
		name  string
		files map[string]string
		code  int
		want  []string
	}{
		{"untouched", map[string]string{"README.md": "y"}, 0, []string{"ok e2e floor: covered 462 -> 462, modes 5 -> 5", "ok open domain overviews: 1 -> 1 open"}},
		{"raised and written", map[string]string{floorPath: `{"covered": 463, "modes": 5}`, overviewsPath + "/a.json": written}, 0, []string{"covered 462 -> 463", "1 -> 0 open"}},
		{"covered lowered", map[string]string{floorPath: `{"covered": 461, "modes": 5}`}, 1, []string{"FAIL e2e floor: test/e2e/coverage-floor.json lowered (covered 462 -> 461)", "ok open domain overviews"}},
		{"modes lowered", map[string]string{floorPath: `{"covered": 462, "modes": 4}`}, 1, []string{"FAIL e2e floor: test/e2e/coverage-floor.json lowered (modes 5 -> 4)"}},
		{"floor removed", map[string]string{floorPath: ""}, 1, []string{"FAIL e2e floor: test/e2e/coverage-floor.json is gone"}},
		{"overview reopened", map[string]string{overviewsPath + "/b.json": open}, 1, []string{"ok e2e floor", "FAIL open domain overviews: 1 -> 2 open (newly open: b)"}},
		{"new open domain", map[string]string{overviewsPath + "/c.json": open}, 1, []string{"FAIL open domain overviews: 1 -> 2 open (newly open: c (a new domain))"}},
		{"overviews deleted", map[string]string{overviewsPath + "/a.json": "", overviewsPath + "/b.json": ""}, 1, []string{"ok e2e floor", "FAIL open domain overviews: internal/domaindocs/domains is gone (the base has 1 of 2 domains open)"}},
		{"overviews moved", map[string]string{overviewsPath + "/a.json": "", overviewsPath + "/b.json": "", "internal/domaindocs/elsewhere/a.json": open, "internal/domaindocs/elsewhere/b.json": written}, 1, []string{"FAIL open domain overviews: internal/domaindocs/domains is gone"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r.git("checkout", "-q", "-B", "branch", "main")
			head := r.commit(tt.name, tt.files)
			code, out, errOut := r.run("-base", "main", "-head", "branch")
			if code != tt.code {
				t.Fatalf("code %d, want %d\n%s%s", code, tt.code, out, errOut)
			}
			if !strings.HasPrefix(out, "audit_ratchets: "+head[:12]+" against the merge base ") {
				t.Errorf("first line:\n%s", out)
			}
			for _, w := range tt.want {
				if !strings.Contains(out, w) {
					t.Errorf("missing %q in\n%s", w, out)
				}
			}
		})
	}
}

// TestRunMain_JudgesAgainstTheMergeBase: main raising the floor after the
// branch was cut does not fail a branch that left it alone, and a branch
// lowering the floor it grew from fails however main moved.
func TestRunMain_JudgesAgainstTheMergeBase(t *testing.T) {
	r := newRepo(t)
	r.commit("base", baseTree())
	r.git("checkout", "-q", "-b", "branch")
	r.commit("branch work", map[string]string{"README.md": "branch"})
	r.git("checkout", "-q", "main")
	r.commit("adoption on main", map[string]string{floorPath: `{"covered": 463, "modes": 5}`})
	if code, out, errOut := r.run("-base", "main", "-head", "branch"); code != 0 || !strings.Contains(out, "covered 462 -> 462") {
		t.Fatalf("code %d\n%s%s", code, out, errOut)
	}
	r.git("checkout", "-q", "branch")
	r.commit("lowering", map[string]string{floorPath: `{"covered": 400, "modes": 5}`})
	if code, out, errOut := r.run("-base", "main", "-head", "branch", "-annotate"); code != 1 || !strings.Contains(out, "::error title=e2e floor::") {
		t.Fatalf("code %d\n%s%s", code, out, errOut)
	}
}

// TestRunMain_BeforeTheRatchets: a base older than both files has nothing
// to compare.
func TestRunMain_BeforeTheRatchets(t *testing.T) {
	r := newRepo(t)
	r.commit("old", map[string]string{"README.md": "x"})
	r.git("checkout", "-q", "-b", "branch")
	r.commit("adds them", baseTree())
	code, out, errOut := r.run("-base", "main", "-head", "branch")
	if code != 0 || strings.Count(out, "nothing to compare") != 2 {
		t.Fatalf("code %d\n%s%s", code, out, errOut)
	}
}

func TestRunMain_Refusals(t *testing.T) {
	r := newRepo(t)
	r.commit("base", baseTree())
	other := newRepo(t)
	other.commit("unrelated", map[string]string{"x": "y"})
	r.git("fetch", "-q", other.dir, "main:unrelated")
	tests := []struct {
		name string
		args []string
		code int
		want string
	}{
		{"an argument", []string{"main"}, 2, `takes no arguments, and was given ["main"]`},
		{"an unknown flag", []string{"-nope"}, 2, "flag provided but not defined"},
		{"an empty base", []string{"-base", ""}, 2, `-base "" is not a revision`},
		{"an option as head", []string{"-base", "main", "-head", "--all"}, 2, `-head "--all" is not a revision`},
		{"an unknown base", []string{"-base", "nope"}, 1, "-base nope names no commit in"},
		{"no merge base", []string{"-base", "main", "-head", "unrelated"}, 1, "no merge base of main and unrelated"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, out, errOut := r.run(tt.args...)
			if code != tt.code || !strings.Contains(errOut, tt.want) {
				t.Fatalf("code %d, want %d %q\n%s%s", code, tt.code, tt.want, out, errOut)
			}
		})
	}
	if code, _, errOut := (gitRepo{t, t.TempDir()}).run("-base", "HEAD"); code != 1 || !strings.Contains(errOut, "names no commit") {
		t.Fatalf("outside a repository: code %d\n%s", code, errOut)
	}
}

func TestRunGit_NoGit(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	if _, err := runGit(context.Background(), ".", "version"); err == nil || !strings.Contains(err.Error(), "find git") {
		t.Fatalf("err = %v", err)
	}
}

func TestTree_ReadErrors(t *testing.T) {
	r := newRepo(t)
	head := r.commit("base", baseTree())
	ctx, tr := context.Background(), tree{r.dir, head}
	if raw, err := tr.file(ctx, floorPath); err != nil || !strings.Contains(string(raw), "462") {
		t.Fatalf("file: %q, %v", raw, err)
	}
	if _, err := tr.file(ctx, "nope.json"); err == nil || !strings.Contains(err.Error(), "not in the tree") {
		t.Fatalf("missing file: %v", err)
	}
	if _, err := tr.file(ctx, "internal"); err == nil {
		t.Fatal("a directory read as a file")
	}
	if names, err := tr.list(ctx, overviewsPath); err != nil || len(names) != 2 {
		t.Fatalf("list: %v, %v", names, err)
	}
	if _, err := tr.list(ctx, "nope"); err == nil || !strings.Contains(err.Error(), "not in the tree") {
		t.Fatalf("missing directory: %v", err)
	}
	bad := tree{r.dir, strings.Repeat("0", 40)}
	if _, err := bad.file(ctx, floorPath); err == nil || strings.Contains(err.Error(), "not in the tree") {
		t.Fatalf("unknown commit, file: %v", err)
	}
	if _, err := bad.list(ctx, overviewsPath); err == nil || strings.Contains(err.Error(), "not in the tree") {
		t.Fatalf("unknown commit, list: %v", err)
	}
}

func TestMain_ExitCode(t *testing.T) {
	var got int
	osExit = func(code int) { got = code }
	t.Cleanup(func() { osExit = os.Exit })
	args := os.Args
	os.Args = []string{"audit_ratchets", "extra"}
	t.Cleanup(func() { os.Args = args })
	main()
	if got != 2 {
		t.Fatalf("exit %d, want 2", got)
	}
}
