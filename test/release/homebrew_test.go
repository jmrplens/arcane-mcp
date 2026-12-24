// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package release

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/gitfixture"
)

// developerGitConfig is a developer's global configuration that would show on
// the tap commit: an identity under every key git reads, and signing with a
// program that always fails.
const developerGitConfig = `[user]
	name = Developer
	email = developer@example.com
[author]
	name = Developer
	email = developer@example.com
[committer]
	name = Developer
	email = developer@example.com
[commit]
	gpgsign = true
[gpg]
	program = false
`

// homebrewScript runs scripts/update-homebrew-tap.sh under a developer's
// global configuration and identity variables, none of which may reach the
// tap commit: the script sets its identity and does not sign.
func homebrewScript(t *testing.T, args ...string) (string, error) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("Homebrew has no Windows; the script runs on Linux in the release")
	}
	for _, tool := range []string{"bash", "git", "ruby", "sha256sum"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is not on PATH", tool)
		}
	}
	cmd := exec.CommandContext(t.Context(), "bash", append([]string{filepath.Join(root, "scripts", "update-homebrew-tap.sh")}, args...)...)
	config := filepath.Join(t.TempDir(), "gitconfig")
	if err := os.WriteFile(config, []byte(developerGitConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+config, "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=Developer", "GIT_AUTHOR_EMAIL=developer@example.com",
		"GIT_COMMITTER_NAME=Developer", "GIT_COMMITTER_EMAIL=developer@example.com")
	b, err := cmd.CombinedOutput()
	return string(b), err
}

// TestHomebrewFormula_Rendered_PinsEveryBinaryAndTheLicenceTexts renders the
// formula from stand-in checksums: each OS and CPU gets its own raw release
// binary and SHA-256, LICENSE comes from the tag's tree pinned to this
// repository's file, THIRD_PARTY_NOTICES from the release pinned to its
// checksum, and the test block runs --version.
func TestHomebrewFormula_Rendered_PinsEveryBinaryAndTheLicenceTexts(t *testing.T) {
	checksums, sums := standInChecksums(t)
	formula := filepath.Join(t.TempDir(), "arcane-mcp.rb")
	if out, err := homebrewScript(t, checksums, "1.2.3", "--render", formula); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	b, err := os.ReadFile(formula)
	if err != nil {
		t.Fatal(err)
	}
	text := string(b)
	// The formula opens with the header the script itself opens with below
	// its shebang (make check-file-headers holds the script to it), then a
	// blank line and the magic comments Ruby still reads there.
	if header := scriptHeader(t, "update-homebrew-tap.sh"); !strings.HasPrefix(text, header+"# typed: false\n# frozen_string_literal: true\n") {
		t.Errorf("the formula does not open with the file header and then its magic comments:\n%s", text[:min(len(text), 300)])
	}
	// Ruby still reads the magic comment below the header: the lines above
	// the class, run with a probe, freeze its string literal.
	leading, _, _ := strings.Cut(text, "class ArcaneMcp < Formula\n")
	probe := filepath.Join(t.TempDir(), "probe.rb")
	if writeErr := os.WriteFile(probe, []byte(leading+"print \"\".frozen?\n"), 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	if out, rubyErr := exec.CommandContext(t.Context(), "ruby", probe).CombinedOutput(); rubyErr != nil || string(out) != "true" {
		t.Errorf("ruby on the formula's leading comments: %v, %q; want the literal frozen", rubyErr, out)
	}
	base := "https://github.com/jmrplens/arcane-mcp/releases/download/v1.2.3/"
	for _, block := range []struct{ os, cpu, asset string }{
		{"macos", "arm", "arcane-mcp-darwin-arm64"},
		{"macos", "intel", "arcane-mcp-darwin-amd64"},
		{"linux", "arm", "arcane-mcp-linux-arm64"},
		{"linux", "intel", "arcane-mcp-linux-amd64"},
	} {
		re := regexp.MustCompile(`(?s)on_` + block.os + ` do.*?on_` + block.cpu + ` do\s*url "` + regexp.QuoteMeta(base+block.asset) + `"\s*sha256 "` + sums[block.asset] + `"`)
		if !re.MatchString(text) {
			t.Errorf("on_%s/on_%s does not install %s with its checksum", block.os, block.cpu, block.asset)
		}
	}
	license, err := os.ReadFile(filepath.Join(root, "LICENSE"))
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(license)
	for _, want := range []string{
		`class ArcaneMcp < Formula`, `license "MIT"`, `strategy :github_latest`,
		`url "https://raw.githubusercontent.com/jmrplens/arcane-mcp/v1.2.3/LICENSE"` + "\n    sha256 \"" + hex.EncodeToString(digest[:]) + `"`,
		`url "` + base + `THIRD_PARTY_NOTICES"` + "\n    sha256 \"" + sums["THIRD_PARTY_NOTICES"] + `"`,
		`bin.install Dir["arcane-mcp-*"].first => "arcane-mcp"`,
		"\n  on_macos do\n    depends_on macos: :" + macOSName(t) + "\n",
		`assert_match "arcane-mcp #{version} (", shell_output("#{bin}/arcane-mcp --version")`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the formula lacks %q", want)
		}
	}
	if strings.Contains(text, "windows") {
		t.Error("the formula names a Windows binary")
	}

	// A checksums.txt without one of the binaries renders nothing.
	partial := filepath.Join(t.TempDir(), "checksums.txt")
	if writeErr := os.WriteFile(partial, []byte(sums["arcane-mcp-linux-amd64"]+"  arcane-mcp-linux-amd64\n"), 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	if out, renderErr := homebrewScript(t, partial, "1.2.3", "--render", filepath.Join(t.TempDir(), "f.rb")); renderErr == nil || !strings.Contains(out, "no SHA-256 for arcane-mcp-darwin-arm64") {
		t.Errorf("rendered without every checksum: %v\n%s", renderErr, out)
	}
}

// TestHomebrewFormula_Rendered_HoldsWhatHomebrewRefuses holds the formula to
// two rules of Homebrew that only `make homebrew` would otherwise show. At
// the top level the macOS minimum reads as macOS only, and Linux refuses the
// install. And brew audit --strict rejects a version line that repeats the
// tag in the release URLs; the file:// URLs of the local install test carry
// no tag, so only that formula names its version.
func TestHomebrewFormula_Rendered_HoldsWhatHomebrewRefuses(t *testing.T) {
	checksums, _ := standInChecksums(t)
	render := func() string {
		t.Helper()
		formula := filepath.Join(t.TempDir(), "arcane-mcp.rb")
		if out, err := homebrewScript(t, checksums, "1.2.3", "--render", formula); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		b, err := os.ReadFile(formula)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	published := render()
	if strings.Contains(published, "\n  depends_on macos:") {
		t.Error("the macOS minimum is outside on_macos, which keeps Linux from installing the formula")
	}
	if strings.Contains(published, "\n  version ") {
		t.Error("the formula repeats the version its release URLs carry")
	}
	t.Setenv("RELEASE_BASE_URL", "file:///assets")
	if local := render(); !strings.Contains(local, "\n  version \"1.2.3\"\n  license \"MIT\"\n") {
		t.Errorf("the formula with file:// URLs does not name its version:\n%s", local)
	}
}

// macOSName is Homebrew's name for the minimum macOS the darwin binaries
// declare, read from the PyPI tag build_pypi.py gives them (which
// validate_pypi.py holds to the binaries' LC_BUILD_VERSION).
func macOSName(t *testing.T) string {
	t.Helper()
	names := map[string]string{"11": "big_sur", "12": "monterey", "13": "ventura", "14": "sonoma", "15": "sequoia", "26": "tahoe"}
	for _, p := range pypiPlatforms(t) {
		if strings.HasPrefix(p[1], "macosx_") {
			major := strings.Split(p[1], "_")[1]
			if name, ok := names[major]; ok {
				return name
			}
			t.Fatalf("no Homebrew name for macOS %s", major)
		}
	}
	t.Fatal("build_pypi.py has no macOS tag")
	return ""
}

// TestHomebrewTap_DryRun_CommitsLocallyAndNeverMovesBack runs the script as
// the rehearsal does, against a local stand-in for the tap clone: the formula
// is committed and shown, nothing is pushed (the stand-in has no remote), and
// a tap holding a newer version is refused.
func TestHomebrewTap_DryRun_CommitsLocallyAndNeverMovesBack(t *testing.T) {
	gitfixture.OwnRepository(t)
	checksums, _ := standInChecksums(t)
	tap := filepath.Join(t.TempDir(), "tap")
	git := func(args ...string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", append([]string{"-C", tap}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1",
			"GIT_AUTHOR_NAME=fixture", "GIT_AUTHOR_EMAIL=fixture@example.com", "GIT_COMMITTER_NAME=fixture", "GIT_COMMITTER_EMAIL=fixture@example.com")
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, b)
		}
	}
	if err := os.MkdirAll(tap, 0o750); err != nil {
		t.Fatal(err)
	}
	git("init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(tap, "README.md"), []byte("tap\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	git("add", "README.md")
	git("commit", "-q", "-m", "seed")

	out, err := homebrewScript(t, checksums, "1.2.3", tap, "--dry-run")
	if err != nil || !strings.Contains(out, "nothing was pushed") || !strings.Contains(out, "arcane-mcp 1.2.3") {
		t.Fatalf("dry run: %v\n%s", err, out)
	}
	if _, statErr := os.Stat(filepath.Join(tap, "Formula", "arcane-mcp.rb")); statErr != nil {
		t.Fatal(statErr)
	}
	if out, err = homebrewScript(t, checksums, "1.2.3", tap, "--dry-run"); err != nil || !strings.Contains(out, "already arcane-mcp 1.2.3") {
		t.Errorf("a re-run of the same version: %v\n%s", err, out)
	}
	// An old release re-run after a newer one shipped: a notice, status 0,
	// and the newer formula left as it is.
	if out, err = homebrewScript(t, checksums, "1.2.0", tap, "--dry-run"); err != nil || !strings.Contains(out, "::notice::") || !strings.Contains(out, "never moves back") {
		t.Errorf("an older version over a newer one: %v\n%s", err, out)
	}
	formula := filepath.Join(tap, "Formula", "arcane-mcp.rb")
	if b, readErr := os.ReadFile(formula); readErr != nil || !strings.Contains(string(b), "/releases/download/v1.2.3/") || strings.Contains(string(b), "/v1.2.0/") {
		t.Errorf("the formula moved back: %v\n%s", readErr, b)
	}
	// A formula whose version cannot be read is not overwritten.
	if writeErr := os.WriteFile(formula, []byte("class ArcaneMcp < Formula\nend\n"), 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	if out, err = homebrewScript(t, checksums, "1.2.4", tap, "--dry-run"); err == nil || !strings.Contains(out, "no release URL in the tap's formula") {
		t.Errorf("a formula without a readable version: %v\n%s", err, out)
	}
}

// gitIn runs git in dir with a fixed identity and no global configuration.
func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=fixture", "GIT_AUTHOR_EMAIL=fixture@example.com", "GIT_COMMITTER_NAME=fixture", "GIT_COMMITTER_EMAIL=fixture@example.com")
	b, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, b)
	}
	return string(b)
}

// TestHomebrewTap_Push_RebasesOnceWhenTheTapMoved pushes to a local bare
// repository standing in for the tap, after another project's release has
// pushed to it since the clone: the refused push is rebased once and goes
// through, keeping both commits.
func TestHomebrewTap_Push_RebasesOnceWhenTheTapMoved(t *testing.T) {
	gitfixture.OwnRepository(t)
	checksums, _ := standInChecksums(t)
	work := t.TempDir()
	origin, seed, tap, other := filepath.Join(work, "origin.git"), filepath.Join(work, "seed"), filepath.Join(work, "tap"), filepath.Join(work, "other")
	gitIn(t, work, "init", "-q", "--bare", "-b", "main", origin)
	gitIn(t, work, "clone", "-q", origin, seed)
	if err := os.WriteFile(filepath.Join(seed, "README.md"), []byte("tap\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gitIn(t, seed, "add", "README.md")
	gitIn(t, seed, "commit", "-q", "-m", "seed")
	gitIn(t, seed, "push", "-q", "origin", "HEAD:main")
	gitIn(t, work, "clone", "-q", origin, tap)
	// Another project's formula lands after this clone.
	gitIn(t, work, "clone", "-q", origin, other)
	if err := os.MkdirAll(filepath.Join(other, "Formula"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(other, "Formula", "gitlab-mcp-server.rb"), []byte("# other\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gitIn(t, other, "add", "Formula")
	gitIn(t, other, "commit", "-q", "-m", "gitlab-mcp-server 9.9.9")
	gitIn(t, other, "push", "-q", "origin", "HEAD:main")

	out, err := homebrewScript(t, checksums, "1.2.3", tap)
	if err != nil || !strings.Contains(out, "rebasing once") || !strings.Contains(out, "now arcane-mcp 1.2.3") {
		t.Fatalf("push after the tap moved: %v\n%s", err, out)
	}
	// The release's commit is the Actions bot's, and stays so through the
	// rebase: no person's name on a commit a workflow makes and cannot sign.
	const bot = "github-actions[bot] <41898282+github-actions[bot]@users.noreply.github.com>"
	if got := strings.TrimSpace(gitIn(t, origin, "log", "-1", "--format=%an <%ae>|%cn <%ce>|%G?", "main")); got != bot+"|"+bot+"|N" {
		t.Errorf("the tap commit's author, committer and signature are %q, want the Actions bot, unsigned", got)
	}
	log := gitIn(t, origin, "log", "--format=%s", "main")
	if !strings.Contains(log, "arcane-mcp 1.2.3") || !strings.Contains(log, "gitlab-mcp-server 9.9.9") {
		t.Errorf("the tap's main is\n%s\nwant both releases", log)
	}
}

func TestPublishHomebrew_Workflow_NewestOnlyKeyOnlyWhenReal(t *testing.T) {
	var call callable
	load(t, ".github/workflows/publish-homebrew.yml", &call)
	if len(call.On.WorkflowCall.Inputs) != len(channelInputs) {
		t.Errorf("inputs %v: the contract inputs", call.On.WorkflowCall.Inputs)
	}
	for name, typ := range channelInputs {
		if in := call.On.WorkflowCall.Inputs[name]; in.Type != typ {
			t.Errorf("input %s type %q, want %s", name, in.Type, typ)
		}
	}
	if s, ok := call.On.WorkflowCall.Secrets["TAP_DEPLOY_KEY_B64"]; !ok || s.Required || len(call.On.WorkflowCall.Secrets) != 1 {
		t.Errorf("secrets %v: TAP_DEPLOY_KEY_B64 alone, optional (the job warns without it)", call.On.WorkflowCall.Secrets)
	}
	var wf workflow
	load(t, ".github/workflows/publish-homebrew.yml", &wf)
	job := wf.Jobs["homebrew"]
	if job.If != "${{ inputs.newest }}" || len(job.Permissions) != 1 || job.Permissions["contents"] != "read" {
		t.Errorf("homebrew job if %q permissions %v: newest only, contents: read", job.If, job.Permissions)
	}
	// GitHub's published Ed25519 host key, not a keyscan at run time.
	if wf.Env["GITHUB_HOST_KEY"] != "github.com ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl" {
		t.Errorf("GITHUB_HOST_KEY %q", wf.Env["GITHUB_HOST_KEY"])
	}
	verified, updated := checkHomebrewSteps(t, job.Steps)
	if !verified || !updated {
		t.Errorf("checksums verified against the signature and the release %v; the tap updated with the key outside a rehearsal only, dry in one, warning without a key %v", verified, updated)
	}
}

// checkHomebrewSteps reports whether the job verifies checksums.txt against
// its signature and the release outside a rehearsal, and updates the tap
// with the key outside a rehearsal only, dry in one, with a warning when the
// key is absent.
func checkHomebrewSteps(t *testing.T, steps []step) (verified, updated bool) {
	t.Helper()
	for _, s := range steps {
		if strings.Contains(s.Run, "cosign verify-blob") {
			verified = s.If == "${{ !inputs.rehearsal }}" && strings.Contains(s.Run, "gh release download") && strings.Contains(s.Run, "cmp ")
		}
		if strings.Contains(s.Run, "scripts/update-homebrew-tap.sh") {
			updated = s.Env["TAP_DEPLOY_KEY_B64"] == "${{ !inputs.rehearsal && secrets.TAP_DEPLOY_KEY_B64 || '' }}" &&
				strings.Contains(s.Run, `trap 'rm -f "$RUNNER_TEMP/tap_deploy_key"' EXIT`) &&
				strings.Contains(s.Run, "--dry-run") && strings.Contains(s.Run, "StrictHostKeyChecking=yes") && strings.Contains(s.Run, "::warning::")
		}
		if strings.Contains(s.Run, "ssh-keyscan") {
			t.Error("the host key is pinned, never scanned")
		}
	}
	return verified, updated
}

// Homebrew and winget announce a version to other repositories: after the
// release is published and verify-published found it faithful, with the contract inputs and their own secret.
func TestReleaseWorkflow_HomebrewAndWinget_AfterPublish(t *testing.T) {
	var release workflow
	load(t, ".github/workflows/release.yml", &release)
	for channel, secret := range map[string]string{"homebrew": "TAP_DEPLOY_KEY_B64", "winget": "WINGET_TOKEN"} {
		hook := release.Jobs["publish-"+channel]
		if hook.Uses != "./.github/workflows/publish-"+channel+".yml" || !slices.Equal(hook.Needs, []string{"preflight", "build", "publish", "verify-published"}) ||
			!strings.Contains(hook.If, `"skipped"`) || !strings.Contains(hook.If, "needs.verify-published.result == 'success'") || len(hook.Permissions) != 1 || hook.Permissions["contents"] != "read" {
			t.Errorf("publish-%s: uses %q needs %v if %q permissions %v", channel, hook.Uses, hook.Needs, hook.If, hook.Permissions)
		}
		for name := range channelInputs {
			if hook.With[name] == "" {
				t.Errorf("publish-%s is not given %s", channel, name)
			}
		}
		secrets, _ := hook.Secrets.(map[string]any)
		if len(secrets) != 1 || secrets[secret] != "${{ secrets."+secret+" }}" {
			t.Errorf("publish-%s secrets %v, want %s alone", channel, hook.Secrets, secret)
		}
	}
}

// scriptHeader returns the copyright and license header a script of scripts/
// opens with below its shebang, its two lines and the blank line after them,
// which make check-file-headers holds to cmd/internal/fileheader.
func scriptHeader(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, "scripts", name))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.SplitAfter(string(b), "\n")
	if len(lines) < 4 || !strings.HasPrefix(lines[1], "# Copyright (c) ") || !strings.HasPrefix(lines[2], "# SPDX-License-Identifier: ") || lines[3] != "\n" {
		t.Fatalf("scripts/%s does not open with the file header below its shebang", name)
	}
	return lines[1] + lines[2] + lines[3]
}
