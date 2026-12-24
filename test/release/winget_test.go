// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package release

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

const wingetID = "jmrplens.arcane-mcp"

// wingetSchemas are the vendored winget manifest schemas, by manifest file
// suffix: microsoft/winget-cli schemas/JSON/manifests/v1.28.0, the version
// komac 2.17.2 writes. Bump them with SCHEMA in scripts/build_winget.py.
var wingetSchemas = map[string]string{
	wingetID + ".yaml":              "testdata/winget/manifest.version.1.28.0.json",
	wingetID + ".installer.yaml":    "testdata/winget/manifest.installer.1.28.0.json",
	wingetID + ".locale.en-US.yaml": "testdata/winget/manifest.defaultLocale.1.28.0.json",
}

// standInChecksums writes a checksums.txt for stand-in release assets and
// returns its path and the digests by name.
func standInChecksums(t *testing.T) (path string, sums map[string]string) {
	t.Helper()
	sums = map[string]string{}
	var b strings.Builder
	for _, name := range []string{
		"arcane-mcp-darwin-amd64", "arcane-mcp-darwin-arm64", "arcane-mcp-linux-amd64", "arcane-mcp-linux-arm64",
		"arcane-mcp-windows-amd64.exe", "arcane-mcp-windows-arm64.exe", "THIRD_PARTY_NOTICES",
	} {
		d := sha256.Sum256([]byte("stand-in " + name))
		sums[name] = hex.EncodeToString(d[:])
		b.WriteString(sums[name] + "  " + name + "\n")
	}
	path = filepath.Join(t.TempDir(), "checksums.txt")
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	return path, sums
}

// TestWingetManifests_Rendered_ValidateAgainstTheSchemas renders the
// manifests from stand-in checksums (or, with WINGET_MANIFESTS and
// WINGET_CHECKSUMS, checks a rendered tree: publish-winget.yml and `make
// winget` do) and validates each against its vendored winget schema, then
// holds them to the release: one identifier and version, the two Windows
// binaries by release URL and their checksums.txt SHA-256, the command.
func TestWingetManifests_Rendered_ValidateAgainstTheSchemas(t *testing.T) {
	out, checksums := os.Getenv("WINGET_MANIFESTS"), os.Getenv("WINGET_CHECKSUMS")
	var version string
	var sums map[string]string
	if out == "" {
		out, version, sums = renderWingetFromStandIns(t)
	} else {
		sums = readChecksums(t, checksums)
		dirs, err := filepath.Glob(filepath.Join(out, "manifests", "j", "jmrplens", "arcane-mcp", "*"))
		if err != nil || len(dirs) != 1 {
			t.Fatalf("%s holds %v, want one version", out, dirs)
		}
		version = filepath.Base(dirs[0])
	}
	dir := filepath.Join(out, "manifests", "j", "jmrplens", "arcane-mcp", version)
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != len(wingetSchemas) {
		t.Errorf("%s holds %d files, want the %d manifests", dir, len(entries), len(wingetSchemas))
	}
	docs := map[string]map[string]any{}
	for name, schema := range wingetSchemas {
		doc := readYAMLAsJSON(t, filepath.Join(dir, name))
		if schemaErr := validateAgainst(t, schema, doc); schemaErr != nil {
			t.Errorf("%s does not validate against %s: %v", name, schema, schemaErr)
		}
		if doc["PackageIdentifier"] != wingetID || doc["PackageVersion"] != version || doc["ManifestVersion"] != "1.28.0" {
			t.Errorf("%s: identifier %v version %v manifest %v", name, doc["PackageIdentifier"], doc["PackageVersion"], doc["ManifestVersion"])
		}
		docs[name] = doc
	}
	checkWingetInstallers(t, docs[wingetID+".installer.yaml"], version, sums)
	locale := docs[wingetID+".locale.en-US.yaml"]
	if locale["License"] != "MIT" || locale["PackageName"] != "arcane-mcp" || locale["Moniker"] != "arcane-mcp" {
		t.Errorf("locale: license %v name %v moniker %v", locale["License"], locale["PackageName"], locale["Moniker"])
	}
	links, _ := locale["Documentations"].([]any)
	if locale["PrivacyUrl"] != "https://docs.jmrp.io/arcane-mcp/privacy/" || len(links) != 1 {
		t.Errorf("locale: privacy %v documentation %v, want the privacy page and one documentation link", locale["PrivacyUrl"], locale["Documentations"])
	}
}

// renderWingetFromStandIns renders the manifests twice from stand-in
// checksums, wants the two renderings byte-identical, and returns the first
// tree, its version and the stand-in digests.
func renderWingetFromStandIns(t *testing.T) (out, version string, sums map[string]string) {
	t.Helper()
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is not on PATH")
	}
	version = versionFile(t)
	checksums, sums := standInChecksums(t)
	render := func(dst string) {
		cmd := exec.CommandContext(t.Context(), python, filepath.Join(root, "scripts", "build_winget.py"), "--checksums", checksums, "--version", version, "--out", dst)
		if b, runErr := cmd.CombinedOutput(); runErr != nil {
			t.Fatalf("build_winget: %v\n%s", runErr, b)
		}
	}
	out, second := t.TempDir(), t.TempDir()
	render(out)
	render(second)
	for name := range wingetSchemas {
		rel := filepath.Join("manifests", "j", "jmrplens", "arcane-mcp", version, name)
		a, errA := os.ReadFile(filepath.Join(out, rel))
		b, errB := os.ReadFile(filepath.Join(second, rel))
		if errA != nil || errB != nil || !bytes.Equal(a, b) {
			t.Errorf("%s differs between two renderings", name)
		}
	}
	return out, version, sums
}

// checkWingetInstallers holds the installer manifest to the release: two
// portable installers, the raw Windows binaries, by release URL and their
// SHA-256 in checksums.txt, run as arcane-mcp.
func checkWingetInstallers(t *testing.T, doc map[string]any, version string, sums map[string]string) {
	t.Helper()
	if doc["InstallerType"] != "portable" || !slices.Equal(toStrings(doc["Commands"]), []string{"arcane-mcp"}) {
		t.Errorf("installer type %v commands %v, want portable arcane-mcp", doc["InstallerType"], doc["Commands"])
	}
	installers, _ := doc["Installers"].([]any)
	want := map[string]string{"x64": "arcane-mcp-windows-amd64.exe", "arm64": "arcane-mcp-windows-arm64.exe"}
	if len(installers) != len(want) {
		t.Fatalf("%d installers, want %d", len(installers), len(want))
	}
	for _, raw := range installers {
		in, _ := raw.(map[string]any)
		arch, _ := in["Architecture"].(string)
		sha, _ := in["InstallerSha256"].(string)
		asset, ok := want[arch]
		url := "https://github.com/jmrplens/arcane-mcp/releases/download/v" + version + "/" + asset
		// winget-pkgs writes the digest in upper case.
		if !ok || in["InstallerUrl"] != url || !regexp.MustCompile(`^[0-9A-F]{64}$`).MatchString(sha) || !strings.EqualFold(sha, sums[asset]) {
			t.Errorf("installer %v: want %s with the SHA-256 checksums.txt lists", in, url)
		}
	}
}

func toStrings(v any) []string {
	items, _ := v.([]any)
	out := make([]string, 0, len(items))
	for _, item := range items {
		s, _ := item.(string)
		out = append(out, s)
	}
	return out
}

// readYAMLAsJSON reads a YAML file into the JSON value it denotes (what the
// schemas describe).
func readYAMLAsJSON(t *testing.T, path string) map[string]any {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var v any
	if decodeErr := yaml.Unmarshal(b, &v); decodeErr != nil {
		t.Fatalf("%s: %v", path, decodeErr)
	}
	j, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	var doc map[string]any
	if decodeErr := json.Unmarshal(j, &doc); decodeErr != nil {
		t.Fatal(decodeErr)
	}
	return doc
}

// readChecksums maps each name in a checksums.txt to its SHA-256.
func readChecksums(t *testing.T, path string) map[string]string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	sums := map[string]string{}
	for _, m := range regexp.MustCompile(`(?m)^([0-9a-f]{64})\s+\*?(\S+)$`).FindAllStringSubmatch(string(b), -1) {
		sums[m[2]] = m[1]
	}
	return sums
}

func TestWingetManifests_MissingInstaller_Refused(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is not on PATH")
	}
	path := filepath.Join(t.TempDir(), "checksums.txt")
	if writeErr := os.WriteFile(path, []byte(strings.Repeat("ab", 32)+"  arcane-mcp-windows-amd64.exe\n"), 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	cmd := exec.CommandContext(t.Context(), python, filepath.Join(root, "scripts", "build_winget.py"), "--checksums", path, "--version", "1.2.3", "--out", t.TempDir())
	if b, runErr := cmd.CombinedOutput(); runErr == nil || !strings.Contains(string(b), "arcane-mcp-windows-arm64.exe is not listed") {
		t.Errorf("build_winget rendered without the arm64 installer: %v\n%s", runErr, b)
	}
}

func TestPublishWinget_Workflow_ValidatesThenSubmitsWithKomac(t *testing.T) {
	var call callable
	load(t, ".github/workflows/publish-winget.yml", &call)
	if len(call.On.WorkflowCall.Inputs) != len(channelInputs) {
		t.Errorf("inputs %v: the contract inputs", call.On.WorkflowCall.Inputs)
	}
	for name, typ := range channelInputs {
		if in := call.On.WorkflowCall.Inputs[name]; in.Type != typ {
			t.Errorf("input %s type %q, want %s", name, in.Type, typ)
		}
	}
	if s, ok := call.On.WorkflowCall.Secrets["WINGET_TOKEN"]; !ok || s.Required || len(call.On.WorkflowCall.Secrets) != 1 {
		t.Errorf("secrets %v: WINGET_TOKEN alone, optional (the job warns without it)", call.On.WorkflowCall.Secrets)
	}
	var wf workflow
	load(t, ".github/workflows/publish-winget.yml", &wf)
	if wf.Env["KOMAC_VERSION"] != "2.17.2" || !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(wf.Env["KOMAC_SHA256"]) {
		t.Errorf("komac %q %q: an exact version and its SHA-256", wf.Env["KOMAC_VERSION"], wf.Env["KOMAC_SHA256"])
	}
	var release workflow
	load(t, ".github/workflows/release.yml", &release)
	if wf.Env["COSIGN_VERSION"] != release.Env["COSIGN_VERSION"] {
		t.Errorf("COSIGN_VERSION %q, release.yml %q", wf.Env["COSIGN_VERSION"], release.Env["COSIGN_VERSION"])
	}
	found := map[string]bool{}
	for _, s := range wf.Jobs["manifests"].Steps {
		checkWingetManifestsStep(s, found)
	}
	submit := wf.Jobs["submit"]
	if submit.Env["KOMAC_CREATED_WITH"] != "arcane-mcp release workflow" ||
		submit.Env["KOMAC_CREATED_WITH_URL"] != "https://github.com/jmrplens/arcane-mcp/blob/main/.github/workflows/release.yml" {
		t.Errorf("submit env %v: the pull requests must name arcane-mcp's release workflow", submit.Env)
	}
	if len(submit.Permissions) != 0 || !slices.Contains(submit.Needs, "manifests") {
		t.Errorf("submit: permissions %v needs %v; it reads public data only and follows the validation", submit.Permissions, submit.Needs)
	}
	for _, s := range submit.Steps {
		checkWingetSubmitStep(t, s, found)
	}
	for _, want := range []string{"verified", "rendered", "validated", "komac pinned", "first version", "synced", "submitted", "dry run"} {
		if !found[want] {
			t.Errorf("publish-winget: %q missing or wrong", want)
		}
	}
}

// checkWingetManifestsStep records which expected step of the manifests job
// s is: the signature check outside a rehearsal, the rendering, then the
// schema validation of the rendered tree.
func checkWingetManifestsStep(s step, found map[string]bool) {
	switch {
	case strings.Contains(s.Run, "cosign verify-blob"):
		found["verified"] = s.If == "${{ !inputs.rehearsal }}"
	case strings.Contains(s.Run, "scripts/build_winget.py"):
		found["rendered"] = true
	case strings.Contains(s.Run, "-run 'TestWingetManifests'"):
		found["validated"] = found["rendered"] && strings.Contains(s.Run, "WINGET_MANIFESTS=")
	}
}

// checkWingetSubmitStep checks one step of the submit job and records which
// expected step it is. WINGET_TOKEN reaches the writing steps only, and
// never a rehearsal.
func checkWingetSubmitStep(t *testing.T, s step, found map[string]bool) {
	t.Helper()
	token := strings.Contains(s.Env["GH_TOKEN"]+s.Env["GITHUB_TOKEN"], "secrets.WINGET_TOKEN")
	realRelease := strings.Contains(s.If, "!inputs.rehearsal")
	switch {
	case strings.Contains(s.Run, `echo "${KOMAC_SHA256}  ${TARBALL}" | sha256sum -c -`):
		found["komac pinned"] = true
	case strings.Contains(s.Run, "repos/microsoft/winget-pkgs/contents/manifests/j/jmrplens/arcane-mcp"):
		found["first version"] = s.ID == "package"
	case strings.Contains(s.Run, "merge-upstream"):
		found["synced"] = realRelease && token
	case strings.Contains(s.Run, `"$KOMAC" update`) && strings.Contains(s.Run, "--submit"):
		found["submitted"] = realRelease && token && strings.Contains(s.If, "steps.package.outputs.exists == 'true'")
	case strings.Contains(s.Run, `"$KOMAC" update`) && strings.Contains(s.Run, "--dry-run"):
		found["dry run"] = strings.Contains(s.If, "inputs.rehearsal") && !realRelease && !token
	}
	if token && !realRelease {
		t.Errorf("step %q holds WINGET_TOKEN outside the realRelease release", s.Name)
	}
}
