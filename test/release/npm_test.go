// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package release

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
)

const launcherName = "@jmrp.io/arcane-mcp"

// npmKeys are the six platform suffixes, in publish order.
var npmKeys = []string{"linux-x64", "linux-arm64", "darwin-x64", "darwin-arm64", "win32-x64", "win32-arm64"}

type launcherJSON struct {
	Name       string            `json:"name"`
	Version    string            `json:"version"`
	MCPName    string            `json:"mcpName"`
	License    string            `json:"license"`
	Bin        map[string]string `json:"bin"`
	Files      []string          `json:"files"`
	Optional   map[string]string `json:"optionalDependencies"`
	Deps       map[string]string `json:"dependencies"`
	Scripts    map[string]string `json:"scripts"`
	Repository struct {
		URL       string `json:"url"`
		Directory string `json:"directory"`
	} `json:"repository"`
}

func TestNPMLauncher_PackageJSON_PublishableAsCommitted(t *testing.T) {
	var pkg launcherJSON
	readJSON(t, "npm/arcane-mcp/package.json", &pkg)
	version := versionFile(t)
	if pkg.Name != launcherName || pkg.Version != version {
		t.Errorf("name %q version %q, want %s at %s (VERSION)", pkg.Name, pkg.Version, launcherName, version)
	}
	if pkg.MCPName != "io.github.jmrplens/arcane-mcp" {
		t.Errorf("mcpName %q: the MCP Registry checks it against server.json's name", pkg.MCPName)
	}
	if pkg.License != "MIT" || pkg.Bin["arcane-mcp"] != "cli.js" || len(pkg.Bin) != 1 {
		t.Errorf("license %q bin %v", pkg.License, pkg.Bin)
	}
	// npm's trusted publishing requires repository.url to name this repository exactly.
	if pkg.Repository.URL != "git+https://github.com/jmrplens/arcane-mcp.git" || pkg.Repository.Directory != "npm/arcane-mcp" {
		t.Errorf("repository %+v", pkg.Repository)
	}
	if !same(pkg.Files, []string{"cli.js", "README.md", "LICENSE", "THIRD_PARTY_NOTICES"}) {
		t.Errorf("files %v", pkg.Files)
	}
	if len(pkg.Deps) != 0 || len(pkg.Scripts) != 0 {
		t.Error("the launcher has no dependencies and no scripts: nothing runs at install time")
	}
	want := map[string]string{}
	for _, k := range npmKeys {
		want[launcherName+"-"+k] = version
	}
	if fmt.Sprint(pkg.Optional) != fmt.Sprint(want) {
		t.Errorf("optionalDependencies %v, want the six platform packages at %s", pkg.Optional, version)
	}
	readme, err := os.ReadFile(filepath.Join(root, "npm", "arcane-mcp", "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(readme), "mcp-name: io.github.jmrplens/arcane-mcp") {
		t.Error("the README lacks the mcp-name line")
	}
}

func same(a, b []string) bool {
	x, y := slices.Clone(a), slices.Clone(b)
	slices.Sort(x)
	slices.Sort(y)
	return slices.Equal(x, y)
}

// The platform list lives in three places that must agree: build-npm.mjs's
// PLATFORMS, cli.js's SUPPORTED and the launcher's optionalDependencies.
func TestNPMPlatforms_ThreeLists_Agree(t *testing.T) {
	build, err := os.ReadFile(filepath.Join(root, "scripts", "build-npm.mjs"))
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, m := range regexp.MustCompile(`\{ key: "([a-z0-9-]+)", os: "([a-z0-9]+)", cpu: "([a-z0-9]+)", asset: "arcane-mcp-([a-z]+)-([a-z0-9]+)(\.exe)?"`).FindAllStringSubmatch(string(build), -1) {
		keys = append(keys, m[1])
		goos := map[string]string{"linux": "linux", "darwin": "darwin", "win32": "windows"}[m[2]]
		goarch := map[string]string{"x64": "amd64", "arm64": "arm64"}[m[3]]
		if m[1] != m[2]+"-"+m[3] || m[4] != goos || m[5] != goarch || (m[6] != "") != (goos == "windows") {
			t.Errorf("build-npm.mjs maps %s (%s/%s) to the asset arcane-mcp-%s-%s%s", m[1], m[2], m[3], m[4], m[5], m[6])
		}
	}
	if !slices.Equal(keys, npmKeys) {
		t.Errorf("build-npm.mjs PLATFORMS %v, want %v", keys, npmKeys)
	}
	cli, err := os.ReadFile(filepath.Join(root, "npm", "arcane-mcp", "cli.js"))
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`const SUPPORTED = \[([^\]]*)\]`).FindSubmatch(cli)
	if m == nil {
		t.Fatal("cli.js has no SUPPORTED list")
	}
	var supported []string
	for _, q := range regexp.MustCompile(`"([a-z0-9-]+)"`).FindAllSubmatch(m[1], -1) {
		supported = append(supported, string(q[1]))
	}
	if !slices.Equal(supported, npmKeys) {
		t.Errorf("cli.js SUPPORTED %v, want %v", supported, npmKeys)
	}
}

// TestNPMScripts_StandInBinaries_BuildAndValidate runs build-npm.mjs and
// validate-npm.mjs (without --smoke, which needs real binaries) on stand-in
// assets: every field check and two packs per package must pass, and a
// binary that is not the one checksums.txt lists must be refused.
func TestNPMScripts_StandInBinaries_BuildAndValidate(t *testing.T) {
	if runtime.GOOS == "windows" {
		// build-npm.mjs gives the binaries and cli.js mode 0755, which npm
		// keeps in the tarball. Windows has no execute bits: Node reports
		// none for the staged files, so validate-npm.mjs refuses every
		// package there, as it should. The release packs on Linux.
		t.Skip("npm packages need POSIX execute bits; Windows has none to set or check")
	}
	for _, tool := range []string{"node", "npm"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is not on PATH", tool)
		}
	}
	for _, f := range []string{"npm/arcane-mcp/cli.js", "scripts/build-npm.mjs", "scripts/validate-npm.mjs"} {
		if out, err := exec.CommandContext(t.Context(), "node", "--check", filepath.Join(root, f)).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v\n%s", f, err, out)
		}
	}
	assets := t.TempDir()
	var sums strings.Builder
	write := func(name, content string) {
		if err := os.WriteFile(filepath.Join(assets, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		digest := sha256.Sum256([]byte(content))
		fmt.Fprintf(&sums, "%s  %s\n", hex.EncodeToString(digest[:]), name)
	}
	write("THIRD_PARTY_NOTICES", "notices")
	for _, a := range []string{"linux-amd64", "linux-arm64", "darwin-amd64", "darwin-arm64", "windows-amd64.exe", "windows-arm64.exe"} {
		write("arcane-mcp-"+a, "stand-in "+a)
	}
	if err := os.WriteFile(filepath.Join(assets, "checksums.txt"), []byte(sums.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	version := versionFile(t)
	out := t.TempDir()
	node := func(args ...string) ([]byte, error) {
		cmd := exec.CommandContext(t.Context(), "node", args...)
		cmd.Env = append(os.Environ(), "npm_config_cache="+t.TempDir(), "npm_config_update_notifier=false")
		return cmd.CombinedOutput()
	}
	if b, err := node(filepath.Join(root, "scripts", "build-npm.mjs"), "--binaries", assets, "--version", version, "--out", out); err != nil {
		t.Fatalf("build-npm: %v\n%s", err, b)
	}
	if b, err := node(filepath.Join(root, "scripts", "validate-npm.mjs"), out, "--version", version, "--binaries", assets); err != nil {
		t.Fatalf("validate-npm: %v\n%s", err, b)
	}
	var manifest struct {
		Packages []struct{ Name string } `json:"packages"`
	}
	raw, err := os.ReadFile(filepath.Join(out, "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	if decodeErr := json.Unmarshal(raw, &manifest); decodeErr != nil {
		t.Fatal(decodeErr)
	}
	if len(manifest.Packages) != 7 || manifest.Packages[6].Name != launcherName {
		t.Errorf("publish order %+v: the launcher must come last", manifest.Packages)
	}
	if writeErr := os.WriteFile(filepath.Join(assets, "arcane-mcp-linux-arm64"), []byte("swapped"), 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	if b, buildErr := node(filepath.Join(root, "scripts", "build-npm.mjs"), "--binaries", assets, "--version", version, "--out", t.TempDir()); buildErr == nil || !strings.Contains(string(b), "checksums.txt says") {
		t.Errorf("build-npm accepted a binary checksums.txt does not list: %v\n%s", buildErr, b)
	}
}

func TestPublishNPM_Workflow_ContractTrustedPublishingAndRehearsal(t *testing.T) {
	var call callable
	load(t, ".github/workflows/publish-npm.yml", &call)
	if len(call.On.WorkflowCall.Inputs) != len(channelInputs) || len(call.On.WorkflowCall.Secrets) != 0 {
		t.Errorf("inputs %v secrets %v: the contract inputs and no secret (OIDC)", call.On.WorkflowCall.Inputs, call.On.WorkflowCall.Secrets)
	}
	for name, typ := range channelInputs {
		if in := call.On.WorkflowCall.Inputs[name]; in.Type != typ {
			t.Errorf("input %s type %q, want %s", name, in.Type, typ)
		}
	}
	var wf workflow
	load(t, ".github/workflows/publish-npm.yml", &wf)
	job := wf.Jobs["npm"]
	if job.Permissions["id-token"] != "write" || !strings.Contains(job.Environment, "'release'") {
		t.Errorf("permissions %v environment %q: trusted publishing needs id-token and the release environment", job.Permissions, job.Environment)
	}
	var validated, published, packed bool
	for _, s := range job.Steps {
		switch {
		case strings.Contains(s.Run, "validate-npm.mjs") && strings.Contains(s.Run, "--smoke"):
			validated = true
		case strings.Contains(s.Run, "publish-npm.sh") && strings.Contains(s.Run, "--dry-run"):
			packed = s.If == "${{ inputs.rehearsal }}"
		case strings.Contains(s.Run, "publish-npm.sh"):
			published = s.If == "${{ !inputs.rehearsal }}" && strings.Contains(s.Run, "--provenance") && strings.Contains(s.Run, "release-${VERSION%.*}")
		}
	}
	if !validated || !published || !packed {
		t.Errorf("validated %v, published (outside a rehearsal, with provenance and a backport dist-tag) %v, packed in a rehearsal %v", validated, published, packed)
	}
	checkNPMPin(t, wf.Env)
	var release workflow
	load(t, ".github/workflows/release.yml", &release)
	if wf.Env["COSIGN_VERSION"] != release.Env["COSIGN_VERSION"] {
		t.Errorf("COSIGN_VERSION %q, release.yml %q", wf.Env["COSIGN_VERSION"], release.Env["COSIGN_VERSION"])
	}
}

// checkNPMPin holds publish-npm's npm to an exact version that does trusted
// publishing (>= 11.5.1) and to the SHA-512 its tarball is checked against.
func checkNPMPin(t *testing.T, env map[string]string) {
	t.Helper()
	if !regexp.MustCompile(`^(11\.(5\.[1-9]|[6-9]\.\d+|[1-9]\d\.\d+)|1[2-9]\.\d+\.\d+)$`).MatchString(env["NPM_VERSION"]) ||
		!regexp.MustCompile(`^[0-9a-f]{128}$`).MatchString(env["NPM_SHA512"]) {
		t.Errorf("NPM_VERSION %q / NPM_SHA512 %q: an exact npm >= 11.5.1 (trusted publishing) and its SHA-512", env["NPM_VERSION"], env["NPM_SHA512"])
	}
}

func TestReleaseWorkflow_NPM_AfterPublishAndBeforeTheRegistry(t *testing.T) {
	var release workflow
	load(t, ".github/workflows/release.yml", &release)
	hook := release.Jobs["publish-npm"]
	if hook.Uses != "./.github/workflows/publish-npm.yml" || !slices.Contains(hook.Needs, "publish") || !strings.Contains(hook.If, `"skipped"`) {
		t.Errorf("release.yml publish-npm: uses %q needs %v if %q", hook.Uses, hook.Needs, hook.If)
	}
	for name := range channelInputs {
		if hook.With[name] == "" {
			t.Errorf("publish-npm is not given %s", name)
		}
	}
	registry := release.Jobs["publish-registry"]
	if !slices.Contains(registry.Needs, "publish-npm") || !strings.Contains(registry.If, "needs.publish-npm.result == 'success'") {
		t.Error("the registry fetches the npm launcher: publish-registry must wait for publish-npm")
	}
}
