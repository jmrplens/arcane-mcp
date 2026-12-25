// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package release

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// trivyPolicy is what decides a Trivy scan's verdict: the flags, wherever
// they are on the command line.
func trivyPolicy(t *testing.T, where, text string) []string {
	t.Helper()
	policy := regexp.MustCompile(`--(?:ignore-unfixed|scanners \S+|severity \S+|vuln-type \S+|pkg-types \S+|ignorefile \S+|ignore-status \S+|vex \S+)`).FindAllString(text, -1)
	slices.Sort(policy)
	if len(policy) == 0 {
		t.Fatalf("%s gives Trivy no policy", where)
	}
	return policy
}

// TestVulnsWorkflow_Images_SamePolicy holds vulns.yml's two scans to one
// policy, and to both being run whatever the other one gave.
func TestVulnsWorkflow_Images_SamePolicy(t *testing.T) {
	var wf workflow
	load(t, ".github/workflows/vulns.yml", &wf)
	script, err := os.ReadFile(filepath.Join(root, "scripts", "scan-published-image.sh"))
	if err != nil {
		t.Fatal(err)
	}
	var published, built bool
	for _, s := range wf.Jobs["image"].Steps {
		switch {
		case strings.Contains(s.Run, "scan-published-image.sh"):
			published = s.If == "" && !built &&
				s.Run == `TRIVY_BIN="$RUNNER_TEMP/trivy" bash scripts/scan-published-image.sh ghcr.io/jmrplens/arcane-mcp:latest`
		case strings.Contains(s.Run, "arcane-mcp:scan") && strings.Contains(s.Run, "/trivy\" image"):
			built = strings.HasPrefix(s.If, "${{ !cancelled() && ") && strings.Contains(s.Run, "--exit-code 1")
			// The comments of the script name no flag of the policy.
			if got, want := trivyPolicy(t, "the script", string(script)), trivyPolicy(t, "vulns.yml", s.Run); !slices.Equal(got, want) {
				t.Errorf("the published image is judged by %q, the built one by %q", got, want)
			}
		}
	}
	if !published || !built {
		t.Errorf("vulns.yml scans the published image: %v, and then the built one even if that failed: %v", published, built)
	}
}

// The stand-ins of the published-image script: docker answers with an index of
// two platforms, and trivy writes a report about the image it is given.
const (
	stubDocker = `#!/usr/bin/env bash
[ "$*" = "buildx imagetools inspect example.test/x:latest --format {{json .Manifest}}" ] || { echo "docker $*" >&2; exit 9; }
case "$STUB_MODE" in
  down) echo "no route to the registry" >&2; exit 1 ;;
  nothing) exit 0 ;;
esac
hex() { printf "%064d" "$1"; }
arm=linux
if [ "$STUB_MODE" = one-platform ]; then arm=other; fi
echo "{\"digest\":\"sha256:$(hex 1)\",\"manifests\":[
  {\"digest\":\"sha256:$(hex 2)\",\"platform\":{\"os\":\"linux\",\"architecture\":\"amd64\"}},
  {\"digest\":\"sha256:$(hex 3)\",\"platform\":{\"os\":\"$arm\",\"architecture\":\"arm64\"}},
  {\"digest\":\"sha256:$(hex 4)\",\"platform\":{\"os\":\"unknown\",\"architecture\":\"unknown\"}}]}"
`
	stubTrivy = `#!/usr/bin/env bash
echo "$*" >> "$STUB_LOG"
if [ "$1" = convert ]; then echo "the table of findings"; exit 0; fi
args=("$@")
ref="${!#}" # not args[-1]: the bash of macOS is 3.2
for ((i = 0; i < ${#args[@]}; i++)); do
  if [ "${args[i]}" = --output ]; then out="${args[i+1]}"; fi
done
arch=amd64 found= modules='[{"Name":"stdlib"}]' named="$ref"
case "$ref" in *3) arch=arm64 ;; esac
case "$STUB_MODE:$arch" in
  scan-fails:arm64) echo "cannot pull" >&2; exit 1 ;;
  finding:amd64) found='{"VulnerabilityID":"CVE-1"}' ;;
  no-modules:arm64) modules='[]' ;;
  another-image:arm64) named=example.test/x@sha256:0 ;;
  another-platform:arm64) arch=amd64 ;;
  no-report:arm64) exit 0 ;;
esac
echo "{\"ArtifactName\":\"$named\",\"Metadata\":{\"ImageConfig\":{\"architecture\":\"$arch\"}},\"Results\":[
  {\"Class\":\"os-pkgs\",\"Packages\":[{\"Name\":\"base-files\"}]},
  {\"Class\":\"lang-pkgs\",\"Packages\":$modules,\"Vulnerabilities\":[$found]}]}" > "$out"
`
)

// scanPublished runs scripts/scan-published-image.sh with the stand-ins and
// returns its output, the summary it wrote, Trivy's calls and whether it
// passed.
func scanPublished(t *testing.T, mode string) (output, summary, calls string, passed bool) {
	t.Helper()
	dir := t.TempDir()
	for name, text := range map[string]string{"docker": stubDocker, "trivy": stubTrivy} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.CommandContext(t.Context(), "bash", filepath.Join(root, "scripts", "scan-published-image.sh"), "example.test/x:latest")
	cmd.Env = append(os.Environ(), "PATH="+dir+string(os.PathListSeparator)+os.Getenv("PATH"), "TRIVY_BIN=",
		"STUB_MODE="+mode, "STUB_LOG="+filepath.Join(dir, "log"), "GITHUB_STEP_SUMMARY="+filepath.Join(dir, "summary"))
	out, err := cmd.CombinedOutput()
	read := func(name string) string {
		b, readErr := os.ReadFile(filepath.Join(dir, name))
		if readErr != nil && !os.IsNotExist(readErr) {
			t.Fatal(readErr)
		}
		return string(b)
	}
	return string(out), read("summary"), read("log"), err == nil
}

// TestScanPublishedImage_Verdicts: both platforms are scanned by digest and
// named in the summary, and nothing but a report about each of them that lists
// its packages and no vulnerability passes.
func TestScanPublishedImage_Verdicts(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the job runs on Linux")
	}
	for _, tool := range []string{"bash", "jq"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " is not on PATH")
		}
	}
	digest := func(last string) string { return "sha256:" + strings.Repeat("0", 63) + last }
	index, amd64, arm64 := "Digest: `"+digest("1")+"`", "| linux/amd64 | `"+digest("2")+"` | ", "| linux/arm64 | `"+digest("3")+"` | "
	const clean = "Clean: 2 packages"
	for _, c := range []struct {
		mode    string
		passes  bool
		scans   int
		summary []string
	}{
		{"clean", true, 2, []string{index, amd64 + clean, arm64 + clean}},
		{"down", false, 0, []string{"Not judged: the registry gave no manifest"}},
		{"nothing", false, 0, []string{"Not judged: the registry gave no digest"}},
		{"one-platform", false, 1, []string{index, amd64 + clean, "| linux/arm64 | none | Not judged"}},
		{"scan-fails", false, 2, []string{index, amd64 + clean, arm64 + "Not judged: Trivy failed"}},
		// The other platform is still scanned after a finding.
		{"finding", false, 2, []string{index, amd64 + "**Vulnerabilities with a fix: 1**", arm64 + clean}},
		{"no-modules", false, 2, []string{amd64 + clean, arm64 + "Not judged: the report"}},
		{"another-image", false, 2, []string{amd64 + clean, arm64 + "Not judged: the report"}},
		{"another-platform", false, 2, []string{amd64 + clean, arm64 + "Not judged: the report"}},
		{"no-report", false, 2, []string{amd64 + clean, arm64 + "Not judged: the report"}},
	} {
		t.Run(c.mode, func(t *testing.T) {
			out, summary, calls, passed := scanPublished(t, c.mode)
			if passed != c.passes {
				t.Errorf("passed %v, want %v:\n%s", passed, c.passes, out)
			}
			for _, want := range append(c.summary, "### Published image: example.test/x:latest") {
				if !strings.Contains(summary, want) || !strings.Contains(out, want) {
					t.Errorf("the summary or the log does not say %q:\n%s\n%s", want, summary, out)
				}
			}
			if got := strings.Count(calls, "image --image-src remote "); got != c.scans {
				t.Errorf("%d scans of the registry's image, want %d:\n%s", got, c.scans, calls)
			}
			if table := strings.Contains(out, "the table of findings"); table != (c.mode == "finding") {
				t.Errorf("the findings are listed: %v\n%s", table, out)
			}
		})
	}
}
