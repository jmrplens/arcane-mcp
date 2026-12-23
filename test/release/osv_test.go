// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package release

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/gitfixture"
)

// TestOSVScanner_PinsAgree holds the OSV-Scanner version and SHA-256 that mk/vulns.mk,
// ci.yml's dependency-vulns job and vulns.yml's dependencies job pin.
func TestOSVScanner_PinsAgree(t *testing.T) {
	mk, err := os.ReadFile(filepath.Join(root, "mk", "vulns.mk"))
	if err != nil {
		t.Fatal(err)
	}
	mkPin := func(name string) string {
		m := regexp.MustCompile(`(?m)^` + name + ` \?= (\S+)$`).FindSubmatch(mk)
		if m == nil {
			t.Fatalf("mk/vulns.mk sets no %s", name)
		}
		return string(m[1])
	}
	version, digest := mkPin("OSV_SCANNER_VERSION"), mkPin("OSV_SCANNER_SHA256")
	if !regexp.MustCompile(`^\d+\.\d+\.\d+$`).MatchString(version) || !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(digest) {
		t.Fatalf("mk/vulns.mk pins %q / %q, want X.Y.Z and a SHA-256", version, digest)
	}
	for _, c := range []struct{ file, job string }{
		{".github/workflows/ci.yml", "dependency-vulns"},
		{".github/workflows/vulns.yml", "dependencies"},
	} {
		var wf struct {
			Jobs map[string]struct {
				Env map[string]string `yaml:"env"`
			} `yaml:"jobs"`
		}
		load(t, c.file, &wf)
		env := wf.Jobs[c.job].Env
		if env["OSV_SCANNER_VERSION"] != version || env["OSV_SCANNER_SHA256"] != digest {
			t.Errorf("%s job %s pins %q / %q, mk/vulns.mk %q / %q", c.file, c.job, env["OSV_SCANNER_VERSION"], env["OSV_SCANNER_SHA256"], version, digest)
		}
	}
}

// ignoredVuln is one [[IgnoredVulns]] table of osv-scanner.toml.
type ignoredVuln struct {
	line int
	keys map[string]string
}

// readAllowList reads the [[IgnoredVulns]] tables of an osv-scanner.toml,
// key = value lines only, and fails on any other table or line.
func readAllowList(t *testing.T, text string) []ignoredVuln {
	t.Helper()
	var out []ignoredVuln
	kv := regexp.MustCompile(`^([A-Za-z]+)\s*=\s*(.+)$`)
	for i, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		switch {
		case line == "" || strings.HasPrefix(line, "#"):
		case line == "[[IgnoredVulns]]":
			out = append(out, ignoredVuln{line: i + 1, keys: map[string]string{}})
		case kv.MatchString(line) && len(out) > 0:
			m := kv.FindStringSubmatch(line)
			if _, dup := out[len(out)-1].keys[m[1]]; dup {
				t.Errorf("line %d: %s set twice", i+1, m[1])
			}
			out[len(out)-1].keys[m[1]] = strings.Trim(m[2], `"`)
		default:
			t.Errorf("line %d: %q is not part of an [[IgnoredVulns]] entry (the allow list holds nothing else)", i+1, line)
		}
	}
	return out
}

// allowListProblems says what is wrong with one entry, given today.
func allowListProblems(e ignoredVuln, today time.Time) []string {
	var problems []string
	if len(e.keys) != 3 {
		problems = append(problems, "an entry has exactly id, ignoreUntil and reason")
	}
	if id := e.keys["id"]; id == "" || strings.HasPrefix(id, "MAL-") {
		problems = append(problems, "id "+id+" is missing or a malicious-package advisory, which is never set aside")
	}
	if strings.TrimSpace(e.keys["reason"]) == "" {
		problems = append(problems, "no reason")
	}
	until, err := time.Parse(time.DateOnly, e.keys["ignoreUntil"])
	switch {
	case err != nil:
		problems = append(problems, "ignoreUntil is not a date (YYYY-MM-DD)")
	case until.After(today.AddDate(0, 6, 0)):
		problems = append(problems, "ignoreUntil is more than six months ahead")
	}
	return problems
}

// TestOSVAllowList_EntriesHaveAReasonAndAReviewDate holds osv-scanner.toml
// to its policy: every entry an id that is not MAL-, a reason, and a review
// date at most six months ahead (a date already past is OSV-Scanner's own
// failure: it stops honoring the entry).
func TestOSVAllowList_EntriesHaveAReasonAndAReviewDate(t *testing.T) {
	b, err := os.ReadFile(filepath.Join(root, "osv-scanner.toml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range readAllowList(t, string(b)) {
		for _, p := range allowListProblems(e, time.Now()) {
			t.Errorf("osv-scanner.toml:%d: %s", e.line, p)
		}
	}
}

func TestOSVAllowList_Problems(t *testing.T) {
	today := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	entries := readAllowList(t, `# comment
[[IgnoredVulns]]
id = "GHSA-aaaa-bbbb-cccc"
ignoreUntil = 2027-04-30
reason = "vulnerable_code_not_present: not imported"

[[IgnoredVulns]]
id = "MAL-2025-1"
ignoreUntil = 2027-06-01
reason = " "

[[IgnoredVulns]]
id = "GO-2026-1"
ignoreUntil = soon
`)
	want := [][]string{
		nil,
		{"id MAL-2025-1 is missing or a malicious-package advisory, which is never set aside", "no reason", "ignoreUntil is more than six months ahead"},
		{"an entry has exactly id, ignoreUntil and reason", "no reason", "ignoreUntil is not a date (YYYY-MM-DD)"},
	}
	if len(entries) != len(want) {
		t.Fatalf("%d entries, want %d", len(entries), len(want))
	}
	for i, e := range entries {
		if got := allowListProblems(e, today); strings.Join(got, "|") != strings.Join(want[i], "|") {
			t.Errorf("entry %d: %q, want %q", i, got, want[i])
		}
	}
}

// stubScanner is an osv-scanner stand-in: it reports reading every -L
// lockfile (except one named in STUB_SKIP, and as holding no package one
// named in STUB_EMPTY), records its arguments, and
// answers as STUB_MODE says.
const stubScanner = `#!/usr/bin/env bash
set -u
format=table config=
args=("$@")
for ((i = 0; i < ${#args[@]}; i++)); do
  case "${args[i]}" in
    --format) format="${args[i+1]}" ;;
    --config) config="${args[i+1]}" ;;
  esac
done
echo "$*" >> "$STUB_LOG"
say() { if [ "$format" = json ]; then echo "$1" >&2; else echo "$1"; fi; }
for ((i = 0; i < ${#args[@]}; i++)); do
  if [ "${args[i]}" = -L ]; then
    f="${args[i+1]#requirements.txt:}"
    if [ "$f" = "${STUB_EMPTY:-}" ]; then say "Scanned $PWD/$f file and found 0 packages"
    elif [ "$f" != "${STUB_SKIP:-}" ]; then say "Scanned $PWD/$f file and found 1 packages"; fi
  fi
done
case "$STUB_MODE:$format" in
  clean:json) echo '{"results":[]}' ;;
  clean:*) echo "No issues found" ;;
  advisory:json) echo '{"results":[{"packages":[{"package":{"name":"x","version":"1","ecosystem":"Go"},"vulnerabilities":[{"id":"GO-2026-1"}]}]}]}'; exit 1 ;;
  advisory:*) echo "| GO-2026-1 |"; exit 1 ;;
  malicious:json) echo '{"results":[{"packages":[{"package":{"name":"evil","version":"0.1.1","ecosystem":"npm"},"vulnerabilities":[{"id":"GHSA-x","aliases":["MAL-2025-20690"]}]}]}]}'; exit 1 ;;
  malicious:*) [ "$config" = /dev/null ] && exit 1; echo "No issues found" ;;
  broken:*) echo "cannot reach OSV.dev" >&2; exit 127 ;;
esac
`

// TestOSVScanScript_LockfilesPassesAndVerdicts runs scripts/osv-scan.sh
// against the stub in a scratch repository: which tracked files it scans and
// how, and every way the scan fails. The real scanner's runs are recorded in
// D53 (a seeded vulnerable module and a malicious npm package both fail).
func TestOSVScanScript_LockfilesPassesAndVerdicts(t *testing.T) {
	for _, tool := range []string{"bash", "git", "jq"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " is not on PATH")
		}
	}
	script, err := filepath.Abs(filepath.Join(root, "scripts", "osv-scan.sh"))
	if err != nil {
		t.Fatal(err)
	}
	stub := filepath.Join(t.TempDir(), "osv-scanner")
	if writeErr := os.WriteFile(stub, []byte(stubScanner), 0o700); writeErr != nil {
		t.Fatal(writeErr)
	}
	all := []string{"go.mod", "site/pnpm-lock.yaml", ".github/requirements/pypi-upload.txt", "requirements-dev.txt", "notes.txt", "docs/requirements.md", "osv-scanner.toml"}
	run := func(t *testing.T, dir string, env ...string) (output string, code int) {
		t.Helper()
		return runOSVScan(t, script, stub, dir, env...)
	}
	scratch := osvScratch

	t.Run("clean", func(t *testing.T) {
		dir := scratch(t, all...)
		out, code := run(t, dir, "STUB_MODE=clean")
		if code != 0 || !strings.Contains(out, "osv-scan: 4 lockfiles: .github/requirements/pypi-upload.txt go.mod requirements-dev.txt site/pnpm-lock.yaml") {
			t.Fatalf("exit %d:\n%s", code, out)
		}
		log, readErr := os.ReadFile(filepath.Join(dir, ".stub.log"))
		if readErr != nil {
			t.Fatal(readErr)
		}
		calls := strings.Split(strings.TrimSpace(string(log)), "\n")
		wantArgs := "-L requirements.txt:.github/requirements/pypi-upload.txt -L go.mod -L requirements.txt:requirements-dev.txt -L site/pnpm-lock.yaml"
		if len(calls) != 2 ||
			!strings.Contains(calls[0], "scan source --no-call-analysis=go --config osv-scanner.toml --format table "+wantArgs) ||
			!strings.Contains(calls[1], "scan source --no-call-analysis=go --config /dev/null --format json "+wantArgs) {
			t.Errorf("osv-scanner calls:\n%s", log)
		}
	})
	for _, c := range []struct {
		name  string
		files []string
		env   []string
		want  string
	}{
		{"an advisory", all, []string{"STUB_MODE=advisory"}, "advisories found"},
		{"a malicious package the allow list hides", all, []string{"STUB_MODE=malicious"}, "npm evil 0.1.1: MAL-2025-20690"},
		{"no verdict", all, []string{"STUB_MODE=broken"}, "reached no verdict (osv-scanner exit 127)"},
		{"a lockfile not read", all, []string{"STUB_MODE=clean", "STUB_SKIP=site/pnpm-lock.yaml"}, "did not report reading site/pnpm-lock.yaml"},
		{"a lockfile read as no package", all, []string{"STUB_MODE=clean", "STUB_EMPTY=.github/requirements/pypi-upload.txt"}, "did not report reading .github/requirements/pypi-upload.txt"},
		{"no allow list", []string{"go.mod"}, []string{"STUB_MODE=clean"}, "osv-scanner.toml is missing"},
		{"no lockfile", []string{"osv-scanner.toml", "notes.txt"}, []string{"STUB_MODE=clean"}, "git tracks no lockfile"},
	} {
		t.Run(c.name, func(t *testing.T) {
			out, code := run(t, scratch(t, c.files...), c.env...)
			if code != 1 || !strings.Contains(out, c.want) {
				t.Errorf("exit %d, want 1 and %q:\n%s", code, c.want, out)
			}
		})
	}
}

// osvScratch is a git repository tracking the given files.
func osvScratch(t *testing.T, files ...string) string {
	t.Helper()
	gitfixture.OwnRepository(t)
	dir := t.TempDir()
	for _, f := range files {
		p := filepath.Join(dir, f)
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"init", "-q"}, {"add", "-A"}} {
		if out, err := exec.CommandContext(t.Context(), "git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	return dir
}

// runOSVScan runs scripts/osv-scan.sh on dir with the stub scanner, and
// returns its output and exit code.
func runOSVScan(t *testing.T, script, stub, dir string, env ...string) (output string, code int) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "bash", script, dir)
	cmd.Env = append(os.Environ(), append([]string{"OSV_SCANNER=" + stub, "STUB_LOG=" + filepath.Join(dir, ".stub.log")}, env...)...)
	out, err := cmd.CombinedOutput()
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		return string(out), exit.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	return string(out), 0
}
