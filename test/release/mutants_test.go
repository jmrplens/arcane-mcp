// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package release

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/gitfixture"
)

// gibibyte in kibibytes, the unit of ulimit -v.
const gibibyte = 1 << 20

// The stand-ins for go and gremlins answer what the two scripts ask of them
// and log the address space each call may use.
const (
	stubGo = `#!/usr/bin/env bash
printf 'go %s\t%s\n' "$1" "$(ulimit -Sv)" >>"$STUB_LOG"
case "$1 $2" in
"env GOROOT") echo /nowhere ;;
"list -m") echo "$STUB_MODULE" ;;
"list -e") printf 'pkg\n%s/pkg\n1 0\na.go\n\n' "$STUB_MODULE" ;;
"build -o") printf '#!/bin/sh\nexit 0\n' >"$3" && chmod +x "$3" ;;
"test "*) sleep 0.05 ;;
esac
`
	stubGremlins = `#!/usr/bin/env bash
printf 'gremlins\t%s\n' "$(ulimit -Sv)" >>"$STUB_LOG"
echo "      KILLED CONDITIONALS_NEGATION at a.go:3:1"
`
)

// mutantRun is one run of a mutation script against the stand-ins.
type mutantRun struct {
	output string
	ok     bool
	calls  map[string][]string // the limits each command ran under, in order
	n      int
}

// runMutants runs a mutation script in a small module, by command, with env
// added and under the soft address-space limit inherited (in KiB, or
// "unlimited"). kernel, if not empty, is what uname answers.
func runMutants(t *testing.T, inherited, kernel string, env []string, command ...string) mutantRun {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("the scripts set the ceiling on Linux alone")
	}
	for _, tool := range []string{"bash", "python3", "git", "tar"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " is not on PATH")
		}
	}
	gitfixture.Isolate(t)
	bin, module := t.TempDir(), t.TempDir()
	log := filepath.Join(bin, "calls.log")
	files := map[string]string{
		filepath.Join(bin, "go"):               stubGo,
		filepath.Join(bin, "gremlins"):         stubGremlins,
		filepath.Join(module, "go.mod"):        "module example.org/m\n",
		filepath.Join(module, "pkg", "a.go"):   "package pkg\n",
		filepath.Join(module, "survivors.txt"): "LIVED CONDITIONALS_NEGATION at a.go:1:1\n",
	}
	if kernel != "" {
		files[filepath.Join(bin, "uname")] = "#!/bin/sh\necho " + kernel + "\n"
	}
	if err := os.Mkdir(filepath.Join(module, "pkg"), 0o750); err != nil {
		t.Fatal(err)
	}
	for name, content := range files {
		if err := os.WriteFile(name, []byte(content), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	gitIn(t, module, "init", "-q")
	args := append([]string{"-c", `ulimit -Sv "$1" && shift && exec "$@"`, "limited", inherited}, command...)
	cmd := exec.CommandContext(t.Context(), "bash", args...)
	cmd.Dir = module
	cmd.Env = slices.DeleteFunc(os.Environ(), func(v string) bool {
		name, _, _ := strings.Cut(v, "=")
		return strings.HasPrefix(name, "MUTANT_") || slices.Contains([]string{"GREMLINS_FLAGS", "TAGS", "FILES", "CHANGED"}, name)
	})
	cmd.Env = append(cmd.Env, "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"STUB_LOG="+log, "STUB_MODULE="+module, "MUTANT_MIN_FREE_GB=0")
	cmd.Env = append(cmd.Env, env...)
	out, err := cmd.CombinedOutput()
	run := mutantRun{output: string(out), ok: err == nil, calls: map[string][]string{}}
	b, err := os.ReadFile(log)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	for line := range strings.Lines(string(b)) {
		name, limit, _ := strings.Cut(strings.TrimSpace(line), "\t")
		run.calls[name] = append(run.calls[name], limit)
		run.n++
	}
	return run
}

// mutationScripts are the commands that run mutants, and the stand-in that
// runs one under each.
func mutationScripts(t *testing.T) map[string]struct {
	command []string
	mutant  string
} {
	t.Helper()
	scripts, err := filepath.Abs(filepath.Join(root, "scripts"))
	if err != nil {
		t.Fatal(err)
	}
	type script = struct {
		command []string
		mutant  string
	}
	return map[string]script{
		"whole package": {[]string{"bash", filepath.Join(scripts, "coverage-mutants.sh"), "./pkg"}, "gremlins"},
		"block mode":    {[]string{"env", "FILES=a.go", "bash", filepath.Join(scripts, "coverage-mutants.sh"), "./pkg"}, "gremlins"},
		"by hand":       {[]string{"python3", filepath.Join(scripts, "coverage-mutants-hand.py"), "--pkg", "./pkg", "--report", "survivors.txt"}, "go test"},
	}
}

// TestCoverageMutants_Memory_HeldToTheCeiling runs each way of running
// mutants: one that allocates without end must fail its test before it takes
// the memory of the machine, which its deadline does not prevent. A tighter
// limit the run inherited is never raised.
func TestCoverageMutants_Memory_HeldToTheCeiling(t *testing.T) {
	for name, script := range mutationScripts(t) {
		for _, tt := range []struct {
			name, inherited string
			env             []string
			want            string
		}{
			{name: "default", inherited: "unlimited", want: strconv.Itoa(8 * gibibyte)},
			{name: "set", inherited: "unlimited", env: []string{"MUTANT_MEMORY_MAX=5"}, want: strconv.Itoa(5 * gibibyte)},
			{name: "none", inherited: "unlimited", env: []string{"MUTANT_MEMORY_MAX=0"}, want: "unlimited"},
			{name: "looser inherited", inherited: strconv.Itoa(16 * gibibyte), want: strconv.Itoa(8 * gibibyte)},
			{name: "tighter inherited", inherited: strconv.Itoa(6 * gibibyte), want: strconv.Itoa(6 * gibibyte)},
		} {
			t.Run(name+"/"+tt.name, func(t *testing.T) {
				run := runMutants(t, tt.inherited, "", tt.env, script.command...)
				if !run.ok {
					t.Fatalf("the run failed:\n%s", run.output)
				}
				if got := run.calls[script.mutant]; len(got) != 1 || got[0] != tt.want {
					t.Errorf("mutants ran under %q, want one run under %q\n%s", got, tt.want, run.output)
				}
				// gremlins' baseline runs no mutant and keeps the caller's limit.
				capped := func(limit string) bool { return limit != tt.inherited }
				if script.mutant == "gremlins" && slices.ContainsFunc(run.calls["go test"], capped) {
					t.Errorf("the baseline ran under %q, want %q", run.calls["go test"], tt.inherited)
				}
			})
		}
	}
}

// TestCoverageMutants_MemoryValue_Refused: a value the shell would read as
// another number, or not at all, stops the run before any go command.
func TestCoverageMutants_MemoryValue_Refused(t *testing.T) {
	scripts := mutationScripts(t)
	for _, name := range []string{"whole package", "by hand"} {
		for _, value := range []string{"8G", "1.5", "-1", "08", "00", "1048577", "99999999999999999999"} {
			t.Run(name+"/"+value, func(t *testing.T) {
				run := runMutants(t, "unlimited", "", []string{"MUTANT_MEMORY_MAX=" + value}, scripts[name].command...)
				if run.ok || run.n != 0 || !strings.Contains(run.output, "MUTANT_MEMORY_MAX="+value+" is not") {
					t.Errorf("passed %v after %d calls:\n%s", run.ok, run.n, run.output)
				}
			})
		}
	}
}

// TestCoverageMutants_AnotherKernel_SaysThereIsNoCeiling: elsewhere the limit
// may be accepted and never enforced, so the run does not claim one.
func TestCoverageMutants_AnotherKernel_SaysThereIsNoCeiling(t *testing.T) {
	run := runMutants(t, "unlimited", "Darwin", nil, mutationScripts(t)["whole package"].command...)
	if got := run.calls["gremlins"]; !run.ok || len(got) != 1 || got[0] != "unlimited" || !strings.Contains(run.output, "no memory ceiling on Darwin") {
		t.Errorf("passed %v, limits %q:\n%s", run.ok, got, run.output)
	}
}
