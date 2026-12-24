// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package release

import (
	"archive/zip"
	"encoding/binary"
	"encoding/json"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// nugetRIDs are the six runtime identifiers, in push order.
var nugetRIDs = []string{"linux-x64", "linux-arm64", "osx-x64", "osx-arm64", "win-x64", "win-arm64"}

// nugetID is the pointer package's id, owner-prefixed like the PyPI
// distribution (the unprefixed ids were unclaimed, so anyone could register
// them first); the runtime packages are nugetID.<rid>, the command arcane-mcp.
const nugetID = "jmrplens-arcane-mcp"

// checkNuGetIDs holds the built packages to the owner-prefixed ids: each
// file name, its nuspec's id, the pointer's runtime map and the tool's
// command, which keeps the name arcane-mcp.
func checkNuGetIDs(t *testing.T, dir, version string) {
	t.Helper()
	pointer := filepath.Join(dir, nugetID+"."+version+".nupkg")
	nuspecID := regexp.MustCompile(`<id>([^<]+)</id>`)
	if m := nuspecID.FindSubmatch(readZipEntry(t, pointer, nugetID+".nuspec")); len(m) < 2 || string(m[1]) != nugetID {
		t.Errorf("the pointer's nuspec names the id %q, want %s", m, nugetID)
	}
	settings := string(readZipEntry(t, pointer, "tools/net10.0/any/DotnetToolSettings.xml"))
	if !strings.Contains(settings, `<Command Name="arcane-mcp" />`) {
		t.Errorf("the pointer's tool settings do not name the command arcane-mcp:\n%s", settings)
	}
	for _, rid := range nugetRIDs {
		id := nugetID + "." + rid
		if !strings.Contains(settings, `RuntimeIdentifier="`+rid+`" Id="`+id+`"`) {
			t.Errorf("the pointer does not map %s to %s:\n%s", rid, id, settings)
		}
		pkg := filepath.Join(dir, id+"."+version+".nupkg")
		if m := nuspecID.FindSubmatch(readZipEntry(t, pkg, id+".nuspec")); len(m) < 2 || string(m[1]) != id {
			t.Errorf("%s: the nuspec names the id %q", filepath.Base(pkg), m)
		}
		readme := string(readZipEntry(t, pkg, "README.md"))
		if !strings.Contains(readme, "dnx "+nugetID+"\n") || strings.Contains(readme, "dnx arcane-mcp") {
			t.Errorf("%s: the README does not send readers to %s:\n%s", filepath.Base(pkg), nugetID, readme)
		}
	}
}

// nugetPlatforms reads build_nuget.py's PLATFORMS: (release asset, runtime identifier).
func nugetPlatforms(t *testing.T) [][2]string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, "scripts", "build_nuget.py"))
	if err != nil {
		t.Fatal(err)
	}
	var out [][2]string
	for _, m := range regexp.MustCompile(`\("(arcane-mcp-[a-z0-9.-]+)", "([a-z0-9-]+)"\)`).FindAllStringSubmatch(string(b), -1) {
		out = append(out, [2]string{m[1], m[2]})
	}
	return out
}

func TestNuGetReadme_Text_CarriesTheMCPNameLine(t *testing.T) {
	b, err := os.ReadFile(filepath.Join(root, "nuget", "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	// The registry fetches this version's README from nuget.org and looks for
	// the line, followed by a boundary.
	if !regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(mcpNameLine) + `$`).Match(b) {
		t.Errorf("nuget/README.md lacks the line %q", mcpNameLine)
	}
	// The ids carry the owner prefix, as the PyPI distribution does; the
	// command keeps the unprefixed name.
	for _, want := range []string{"dnx jmrplens-arcane-mcp", "dotnet tool install -g jmrplens-arcane-mcp"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("nuget/README.md does not show `%s` (server.json's runtimeHint runs the first)", want)
		}
	}
}

func TestNuGetPlatforms_Targets_SameAsNPMWithTheirRIDs(t *testing.T) {
	var assets, rids []string
	for _, p := range nugetPlatforms(t) {
		assets = append(assets, p[0])
		rids = append(rids, p[1])
		goos := map[string]string{"linux": "linux", "osx": "darwin", "win": "windows"}[strings.Split(p[1], "-")[0]]
		goarch := map[string]string{"x64": "amd64", "arm64": "arm64"}[strings.Split(p[1], "-")[1]]
		want := "arcane-mcp-" + goos + "-" + goarch
		if goos == "windows" {
			want += ".exe"
		}
		if p[0] != want {
			t.Errorf("%s carries %s, want %s", p[1], p[0], want)
		}
	}
	var pypiAssets []string
	for _, p := range pypiPlatforms(t) {
		pypiAssets = append(pypiAssets, p[0])
	}
	if !slices.Equal(rids, nugetRIDs) || !slices.Equal(assets, pypiAssets) {
		t.Errorf("build_nuget.py builds %v for %v; want %v, the npm and PyPI targets", rids, assets, nugetRIDs)
	}
}

// TestNuGetScripts_StandInBinaries_BuildValidateAndRefuse runs build_nuget.py
// and validate_nuget.py (without --smoke, which needs the .NET SDK and real
// binaries) on stand-in assets: every check, including a second
// byte-identical build, must pass, the pointer's .mcp/server.json must
// validate against the registry schema, and each kind of wrong input must be
// refused.
func TestNuGetScripts_StandInBinaries_BuildValidateAndRefuse(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is not on PATH")
	}
	version := versionFile(t)
	run := func(args ...string) (string, error) {
		cmd := exec.CommandContext(t.Context(), python, args...)
		cmd.Env = append(os.Environ(), "PYTHONDONTWRITEBYTECODE=1")
		b, runErr := cmd.CombinedOutput()
		return string(b), runErr
	}
	commit := strings.Repeat("0123456789", 4)
	buildAt := func(sha, assets, out string) (string, error) {
		return run(filepath.Join(root, "scripts", "build_nuget.py"), "--binaries", assets, "--version", version, "--commit", sha, "--out", out)
	}
	build := func(assets, out string) (string, error) { return buildAt(commit, assets, out) }
	validate := func(assets, out string) (string, error) {
		return run(filepath.Join(root, "scripts", "validate_nuget.py"), out, "--version", version, "--binaries", assets)
	}

	good := standIns(t)
	assets, out := writeAssets(t, good), t.TempDir()
	if report, buildErr := build(assets, out); buildErr != nil {
		t.Fatalf("build_nuget: %v\n%s", buildErr, report)
	}
	report, validateErr := validate(assets, out)
	if validateErr != nil {
		t.Fatalf("validate_nuget: %v\n%s", validateErr, report)
	}
	if !strings.Contains(report, "byte-identical") {
		t.Errorf("validate_nuget did not compare a second build:\n%s", report)
	}
	pointer := filepath.Join(out, "packages", nugetID+"."+version+".nupkg")
	checkNuGetIDs(t, filepath.Join(out, "packages"), version)
	for _, want := range []string{
		`<repository type="git" url="https://github.com/jmrplens/arcane-mcp" commit="` + commit + `" />`,
		"<releaseNotes>https://github.com/jmrplens/arcane-mcp/releases/tag/v" + version + "</releaseNotes>",
		"<copyright>Copyright (c) 2026 José M. Requena Plens</copyright>",
	} {
		if nuspec := string(readZipEntry(t, pointer, nugetID+".nuspec")); !strings.Contains(nuspec, want) {
			t.Errorf("the pointer's nuspec lacks %s:\n%s", want, nuspec)
		}
	}
	if b, buildErr := buildAt("main", assets, t.TempDir()); buildErr == nil || !strings.Contains(b, "full commit SHA") {
		t.Errorf("build_nuget accepted a commit that is not a SHA: %v\n%s", buildErr, b)
	}
	t.Run("another commit", func(t *testing.T) { checkOtherCommitRefused(t, assets, build, validate) })
	var doc any
	if decodeErr := json.Unmarshal(readZipEntry(t, pointer, ".mcp/server.json"), &doc); decodeErr != nil {
		t.Fatal(decodeErr)
	}
	if schemaErr := validateAgainst(t, serverSchemaFile, doc); schemaErr != nil {
		t.Errorf("the pointer's .mcp/server.json does not validate against %s: %v", serverSchemaURL, schemaErr)
	}

	swapped := writeAssets(t, good)
	if writeErr := os.WriteFile(filepath.Join(swapped, "arcane-mcp-darwin-arm64"), []byte("swapped"), 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	if b, buildErr := build(swapped, t.TempDir()); buildErr == nil || !strings.Contains(b, "checksums.txt says") {
		t.Errorf("build_nuget accepted a binary checksums.txt does not list: %v\n%s", buildErr, b)
	}

	t.Run("dynamic Linux binary", func(t *testing.T) {
		bins := maps.Clone(good)
		bins["arcane-mcp-linux-arm64"] = fakeELF(0xb7, true)
		dir, dst := writeAssets(t, bins), t.TempDir()
		if b, buildErr := build(dir, dst); buildErr != nil {
			t.Fatalf("build_nuget: %v\n%s", buildErr, b)
		}
		if b, checkErr := validate(dir, dst); checkErr == nil || !strings.Contains(b, "dynamically linked") {
			t.Errorf("validate_nuget accepted a dynamic Linux binary: %v\n%s", checkErr, b)
		}
	})
	t.Run("archive comment", func(t *testing.T) { checkArchiveCommentRefused(t, assets, version, build, validate) })

	if writeErr := os.WriteFile(filepath.Join(out, "packages", "stray.nupkg"), nil, 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	if b, checkErr := validate(assets, out); checkErr == nil || !strings.Contains(b, "expected exactly") {
		t.Errorf("validate_nuget accepted a stray file in packages/: %v\n%s", checkErr, b)
	}
}

// checkOtherCommitRefused builds the packages, changes the commit the
// manifest records and wants validate_nuget.py to refuse the nuspecs.
func checkOtherCommitRefused(t *testing.T, assets string, build, validate func(string, string) (string, error)) {
	t.Helper()
	dst := t.TempDir()
	if b, buildErr := build(assets, dst); buildErr != nil {
		t.Fatalf("build_nuget: %v\n%s", buildErr, b)
	}
	path := filepath.Join(dst, "manifest.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	other := strings.Replace(string(data), `"commit": "0123`, `"commit": "ffff`, 1)
	if writeErr := os.WriteFile(path, []byte(other), 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	if b, checkErr := validate(assets, dst); checkErr == nil || !strings.Contains(b, "repository commit is") {
		t.Errorf("validate_nuget accepted nuspecs naming another commit: %v\n%s", checkErr, b)
	}
}

// checkArchiveCommentRefused builds the packages, appends a comment to one
// of them and wants validate_nuget.py to refuse it: nuget.org signs a
// package by appending to it, a comment would sit in the way, and a
// verifier could not recover the attested bytes.
func checkArchiveCommentRefused(t *testing.T, assets, version string, build, validate func(string, string) (string, error)) {
	t.Helper()
	dst := t.TempDir()
	if b, buildErr := build(assets, dst); buildErr != nil {
		t.Fatalf("build_nuget: %v\n%s", buildErr, b)
	}
	path := filepath.Join(dst, "packages", nugetID+".win-x64."+version+".nupkg")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	binary.LittleEndian.PutUint16(data[len(data)-2:], 3)
	if writeErr := os.WriteFile(path, append(data, "abc"...), 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	if b, checkErr := validate(assets, dst); checkErr == nil || !strings.Contains(b, "archive comment") {
		t.Errorf("validate_nuget accepted an archive comment: %v\n%s", checkErr, b)
	}
}

func readZipEntry(t *testing.T, path, name string) []byte {
	t.Helper()
	zr, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = zr.Close() }()
	f, err := zr.Open(name)
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(f)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestPublishNuGet_Workflow_BuildsValidatesAndNeverPushes(t *testing.T) {
	var call callable
	load(t, ".github/workflows/publish-nuget.yml", &call)
	if len(call.On.WorkflowCall.Inputs) != len(channelInputs) || len(call.On.WorkflowCall.Secrets) != 0 {
		t.Errorf("inputs %v secrets %v: the contract inputs and no secret", call.On.WorkflowCall.Inputs, call.On.WorkflowCall.Secrets)
	}
	for name, typ := range channelInputs {
		if in := call.On.WorkflowCall.Inputs[name]; in.Type != typ {
			t.Errorf("input %s type %q, want %s", name, in.Type, typ)
		}
	}
	var wf workflow
	load(t, ".github/workflows/publish-nuget.yml", &wf)
	if len(wf.Jobs) != 1 {
		t.Fatalf("jobs %v, want the one build job", wf.Jobs)
	}
	job := wf.Jobs["nuget"]
	if len(job.Permissions) != 1 || job.Permissions["contents"] != "read" {
		t.Errorf("permissions %v, want contents: read only (the push is release.yml's)", job.Permissions)
	}
	found := map[string]bool{}
	for _, s := range job.Steps {
		checkNuGetBuildStep(t, s, found)
	}
	for _, want := range []string{"verified", "sdk", "minimum sdk", "built", "validated", "validated with the minimum sdk", "digests", "handed on"} {
		if !found[want] {
			t.Errorf("publish-nuget: step %q missing or wrong (signature checked outside a rehearsal, both SDKs held to their SHA-512s, built into dist/nuget at the checked-out commit, validated with --smoke against the assets with each SDK, the validated packages' digests recorded as an output, handed on as nuget-packages)", want)
		}
	}
	var outputs struct {
		On struct {
			WorkflowCall struct {
				Outputs map[string]struct {
					Value string `yaml:"value"`
				} `yaml:"outputs"`
			} `yaml:"workflow_call"`
		} `yaml:"on"`
		Jobs map[string]struct {
			Outputs map[string]string `yaml:"outputs"`
		} `yaml:"jobs"`
	}
	load(t, ".github/workflows/publish-nuget.yml", &outputs)
	if outputs.On.WorkflowCall.Outputs["packages_sha256"].Value != "${{ jobs.nuget.outputs.packages_sha256 }}" ||
		outputs.Jobs["nuget"].Outputs["packages_sha256"] != "${{ steps.digests.outputs.sha256 }}" {
		t.Errorf("publish-nuget.yml must output packages_sha256 from the digests step: %+v", outputs)
	}
	var release workflow
	load(t, ".github/workflows/release.yml", &release)
	if wf.Env["COSIGN_VERSION"] != release.Env["COSIGN_VERSION"] {
		t.Errorf("COSIGN_VERSION %q, release.yml %q", wf.Env["COSIGN_VERSION"], release.Env["COSIGN_VERSION"])
	}
	// One SDK everywhere: the validation, the push and `make nuget`.
	up := release.Jobs["upload-nuget"].Env
	mk, err := os.ReadFile(filepath.Join(root, "mk", "release.mk"))
	if err != nil {
		t.Fatal(err)
	}
	checkNuGetSDK(t, wf.Env["DOTNET_SDK_VERSION"], wf.Env["DOTNET_SDK_SHA512"], wf.Env["DOTNET_MIN_SDK_VERSION"], wf.Env["DOTNET_MIN_SDK_SHA512"])
	if up["DOTNET_SDK_VERSION"] != wf.Env["DOTNET_SDK_VERSION"] || up["DOTNET_SDK_SHA512"] != wf.Env["DOTNET_SDK_SHA512"] ||
		!regexp.MustCompile(`(?m)^DOTNET_SDK_VERSION\s*:=\s*`+regexp.QuoteMeta(wf.Env["DOTNET_SDK_VERSION"])+`$`).Match(mk) {
		t.Errorf("the .NET SDK differs between publish-nuget.yml (%s), release.yml's upload-nuget (%s) and mk/release.mk", wf.Env["DOTNET_SDK_VERSION"], up["DOTNET_SDK_VERSION"])
	}
}

// nugetToolFramework reads build_nuget.py's TOOL_FRAMEWORK, net<N>.0, as N.
func nugetToolFramework(t *testing.T) int {
	t.Helper()
	py, err := os.ReadFile(filepath.Join(root, "scripts", "build_nuget.py"))
	if err != nil {
		t.Fatal(err)
	}
	tfm := regexp.MustCompile(`(?m)^TOOL_FRAMEWORK = "net(\d+)\.0"$`).FindSubmatch(py)
	if tfm == nil {
		t.Fatal(`build_nuget.py: no TOOL_FRAMEWORK = "net<N>.0"`)
	}
	f, err := strconv.Atoi(string(tfm[1]))
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// checkNuGetSDK checks that publish-nuget pins two exact .NET SDKs with
// their SHA-512s: the newest, which must install the tool's framework
// (build_nuget.py's TOOL_FRAMEWORK; an SDK installs tools of its own .NET
// version and older), and the minimum, of exactly that .NET version, so
// that the smoke test proves the oldest SDK the install pages promise
// (TestNuGetDocs_MinimumSDK_IsTheToolFramework) and a framework bump fails
// it rather than dropping those users.
func checkNuGetSDK(t *testing.T, version, sha512, minVersion, minSHA512 string) {
	t.Helper()
	f := nugetToolFramework(t)
	major := func(name, v, sum string) int {
		sdk := regexp.MustCompile(`^(\d+)\.0\.\d+$`).FindStringSubmatch(v)
		if sdk == nil || !regexp.MustCompile(`^[0-9a-f]{128}$`).MatchString(sum) {
			t.Errorf("%s %q, SHA-512 %q: an exact .NET SDK and its SHA-512", name, v, sum)
			return -1
		}
		n, _ := strconv.Atoi(sdk[1]) // digits, by the pattern
		return n
	}
	if s := major("DOTNET_SDK_VERSION", version, sha512); s >= 0 && s < f {
		t.Errorf("DOTNET_SDK_VERSION %q cannot install a net%d.0 tool", version, f)
	}
	if m := major("DOTNET_MIN_SDK_VERSION", minVersion, minSHA512); m >= 0 && m != f {
		t.Errorf("DOTNET_MIN_SDK_VERSION %q: the minimum SDK must be of the tool's .NET version, %d", minVersion, f)
	}
}

// TestNuGetDocs_MinimumSDK_IsTheToolFramework holds every page that tells a
// user which .NET SDK the tool needs to build_nuget.py's TOOL_FRAMEWORK: an
// SDK older than the framework cannot install the tool, and a newer minimum
// would be a promise publish-nuget's minimum-SDK smoke test does not check.
func TestNuGetDocs_MinimumSDK_IsTheToolFramework(t *testing.T) {
	f := nugetToolFramework(t)
	promise := regexp.MustCompile(`\.NET (\d+)\+ SDK|\.NET (\d+) SDK or later|SDK de \.NET (\d+) o posterior`)
	for _, name := range []string{
		"README.md", "nuget/README.md", "llms.txt", "llms-install.md", "scripts/validate_nuget.py",
		"site/src/content/docs/install/nuget.md", "site/src/content/docs/install/overview.md",
		"site/src/content/docs/development/release.md",
		"site/src/content/docs/es/install/nuget.md", "site/src/content/docs/es/install/overview.md",
		"site/src/content/docs/es/development/release.md",
	} {
		b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(name)))
		if err != nil {
			t.Fatal(err)
		}
		found := promise.FindAllSubmatch(b, -1)
		if len(found) == 0 {
			t.Errorf("%s names no minimum .NET SDK (\".NET N+ SDK\", \".NET N SDK or later\", \"SDK de .NET N o posterior\")", name)
		}
		for _, m := range found {
			n := string(m[1]) + string(m[2]) + string(m[3]) // one group matched
			if n != strconv.Itoa(f) {
				t.Errorf("%s: %q, but the tool targets net%d.0", name, m[0], f)
			}
		}
	}
}

// checkNuGetBuildStep checks one step of publish-nuget's job and records in
// found which of the expected steps it is.
func checkNuGetBuildStep(t *testing.T, s step, found map[string]bool) {
	t.Helper()
	checkNuGetSDKStep(s, found)
	switch {
	case strings.Contains(s.Run, "cosign verify-blob"):
		found["verified"] = s.If == "${{ !inputs.rehearsal }}" && strings.Contains(s.Run, "release.yml@refs/tags/${RELEASE_TAG}")
	case strings.Contains(s.Run, "scripts/build_nuget.py"):
		found["built"] = strings.Contains(s.Run, "--out dist/nuget") && strings.Contains(s.Run, `--commit "$(git rev-parse HEAD)"`)
	case strings.Contains(s.Run, "sha256sum -- *.nupkg"):
		found["digests"] = s.ID == "digests" && s.WorkingDirectory == "dist/nuget/packages" && strings.Contains(s.Run, `"$GITHUB_OUTPUT"`) &&
			found["validated"] && found["validated with the minimum sdk"]
	case strings.HasPrefix(s.Uses, "actions/upload-artifact@"):
		found["handed on"] = s.With["name"] == "nuget-packages" && s.With["path"] == "dist/nuget/packages/"
	}
	if strings.HasPrefix(s.Uses, "NuGet/login@") || strings.Contains(s.Run, "--api-key") {
		t.Errorf("step %q logs in or pushes; only release.yml's upload-nuget may", s.Name)
	}
}

// checkNuGetSDKStep records in found the steps that install each of
// publish-nuget's two SDKs, held to its SHA-512 and exported as its root,
// and the steps that validate the built packages with --smoke through it.
func checkNuGetSDKStep(s step, found map[string]bool) {
	for _, sdk := range []struct{ installed, validated, env, archive, root string }{
		{"sdk", "validated", "DOTNET_SDK", "dotnet-sdk.tar.gz", "DOTNET_ROOT=$RUNNER_TEMP/dotnet"},
		{"minimum sdk", "validated with the minimum sdk", "DOTNET_MIN_SDK", "dotnet-min-sdk.tar.gz", "DOTNET_MIN_ROOT=$RUNNER_TEMP/dotnet-min"},
	} {
		root, _, _ := strings.Cut(sdk.root, "=")
		switch {
		case strings.Contains(s.Run, "dotnet-sdk-${"+sdk.env+"_VERSION}-linux-x64.tar.gz"):
			found[sdk.installed] = strings.Contains(s.Run, `echo "${`+sdk.env+`_SHA512}  `+sdk.archive+`" | sha512sum -c -`) &&
				strings.Contains(s.Run, `echo "`+sdk.root+`" >> "$GITHUB_ENV"`)
		case strings.Contains(s.Run, "scripts/validate_nuget.py") && strings.Contains(s.Run, `--dotnet "$`+root+`/dotnet"`):
			found[sdk.validated] = strings.Contains(s.Run, "--smoke") && strings.Contains(s.Run, "--binaries dist/assets") && found["built"]
		}
	}
}

func TestReleaseWorkflow_NuGet_AfterPublishAndBeforeTheRegistry(t *testing.T) {
	checkBuildAndUploadHooks(t, "nuget")
}

// checkBuildAndUploadHooks checks the two release.yml jobs of a channel
// whose upload has to be top-level (PyPI, NuGet): the build hook calls
// publish-<channel>.yml after publish with the contract inputs and read
// access only, and the registry waits for both, accepting a skipped upload
// in a rehearsal only.
func checkBuildAndUploadHooks(t *testing.T, channel string) {
	t.Helper()
	var release workflow
	load(t, ".github/workflows/release.yml", &release)
	build, upload := "publish-"+channel, "upload-"+channel
	hook := release.Jobs[build]
	if hook.Uses != "./.github/workflows/"+build+".yml" || !slices.Contains(hook.Needs, "publish") || !strings.Contains(hook.If, `"skipped"`) {
		t.Errorf("release.yml %s: uses %q needs %v if %q", build, hook.Uses, hook.Needs, hook.If)
	}
	if len(hook.Permissions) != 1 || hook.Permissions["contents"] != "read" {
		t.Errorf("%s permissions %v, want contents: read only", build, hook.Permissions)
	}
	for name := range channelInputs {
		if hook.With[name] == "" {
			t.Errorf("%s is not given %s", build, name)
		}
	}
	registry := release.Jobs["publish-registry"]
	for _, need := range []string{build, upload} {
		if !slices.Contains(registry.Needs, need) || !strings.Contains(registry.If, "needs."+need+".result == 'success'") {
			t.Errorf("the registry fetches the %s version: publish-registry must wait for %s", channel, need)
		}
	}
	if !strings.Contains(registry.If, "(needs."+upload+".result == 'success' || (github.event_name == 'workflow_dispatch' && needs."+upload+".result == 'skipped'))") {
		t.Errorf("publish-registry must accept a skipped %s in a rehearsal, and only there", upload)
	}
}

// The push: on a tag push only, in the environment the trusted publishing
// policy names, with the OIDC identity and the attestation store, running
// only pinned actions and the pinned SDK on the validated packages, runtime
// packages before the pointer.
func TestReleaseWorkflow_UploadNuGet_TrustedPublishingOnly(t *testing.T) {
	var release workflow
	load(t, ".github/workflows/release.yml", &release)
	up := release.Jobs["upload-nuget"]
	if !slices.Contains(up.Needs, "publish-nuget") || up.If != "${{ github.event_name == 'push' && needs.publish-nuget.result == 'success' }}" {
		t.Errorf("upload-nuget needs %v if %q: after publish-nuget, never in a rehearsal", up.Needs, up.If)
	}
	if up.Environment != "release" || len(up.Permissions) != 2 || up.Permissions["id-token"] != "write" || up.Permissions["attestations"] != "write" {
		t.Errorf("upload-nuget environment %q permissions %v: release; id-token and attestations write only", up.Environment, up.Permissions)
	}
	// The push order is build_nuget.py's: its six runtime packages, then the
	// pointer that names them.
	var order []string
	for _, p := range nugetPlatforms(t) {
		order = append(order, nugetID+"."+p[1])
	}
	order = append(order, nugetID)
	found := checkUploadNuGetSteps(t, up.Steps, order)
	for _, want := range []string{"downloaded", "checked", "attested", "logged in", "pushed"} {
		if !found[want] {
			t.Errorf("upload-nuget: %q missing or wrong (download nuget-packages, hold them to publish-nuget's digests, attest, NuGet/login as jmrplens, push in build_nuget.py's order with --skip-duplicate and the key from the environment, in that order)", want)
		}
	}
}

// The wait for nuget.org's listing is verify-published's (scripts/
// verify_published.py: a 40-minute deadline), which holds no identity and has
// the time it needs; the registry waits for it.
func TestReleaseWorkflow_VerifyPublished_WaitsForNuGetWithoutIdentity(t *testing.T) {
	var release workflow
	load(t, ".github/workflows/release.yml", &release)
	if _, ok := release.Jobs["verify-nuget-listed"]; ok {
		t.Error("verify-nuget-listed is back; verify-published waits for nuget.org's listing")
	}
	v := release.Jobs["verify-published"]
	if !slices.Contains(v.Needs, "upload-nuget") || len(v.Permissions) != 1 || v.Permissions["contents"] != "read" || v.Timeout < 45 {
		t.Errorf("verify-published: needs %v permissions %v timeout %d; after upload-nuget, contents: read only, time for the NuGet deadline", v.Needs, v.Permissions, v.Timeout)
	}
	var deadline bool
	for _, s := range v.Steps {
		deadline = deadline || (strings.Contains(s.Run, "scripts/verify_published.py") && strings.Contains(s.Run, "--nuget-deadline 2400"))
	}
	if !deadline {
		t.Error("verify-published must give NuGet its 40-minute deadline")
	}
}

// checkUploadNuGetSteps walks upload-nuget's steps in order and records
// which expected step each is, each counting only after the ones before it;
// any other action is an error.
func checkUploadNuGetSteps(t *testing.T, steps []step, order []string) map[string]bool {
	t.Helper()
	found := map[string]bool{}
	for _, s := range steps {
		switch {
		case strings.HasPrefix(s.Uses, "actions/download-artifact@"):
			found["downloaded"] = s.With["name"] == "nuget-packages" && s.With["path"] == "dist/nuget"
		case strings.Contains(s.Run, "sha256sum --strict -c -"):
			found["checked"] = found["downloaded"] && s.WorkingDirectory == "dist/nuget" &&
				s.Env["PACKAGES_SHA256"] == "${{ needs.publish-nuget.outputs.packages_sha256 }}" &&
				strings.Contains(s.Run, `printf '%s\n' "$PACKAGES_SHA256" | sha256sum --strict -c -`) &&
				strings.Contains(s.Run, `test "$(find . -type f | wc -l)" -eq 7`)
		case strings.HasPrefix(s.Uses, "actions/attest-build-provenance@"):
			found["attested"] = found["checked"] && s.With["subject-path"] == "dist/nuget/*.nupkg"
		case strings.HasPrefix(s.Uses, "NuGet/login@"):
			found["logged in"] = found["attested"] && s.With["user"] == "jmrplens"
		case strings.Contains(s.Run, "nuget push"):
			// dotnet nuget push reads NUGET_API_KEY, so the key stays off the
			// command line.
			found["pushed"] = found["logged in"] && strings.Contains(s.Run, "--skip-duplicate") && !strings.Contains(s.Run, "--api-key") &&
				s.Env["NUGET_API_KEY"] == "${{ steps.login.outputs.NUGET_API_KEY }}" &&
				strings.Contains(s.Run, "for id in "+strings.Join(order, " ")+"; do")
		case strings.Contains(s.Run, "v3-flatcontainer"):
			t.Error("upload-nuget waits for the listing while holding the identity; verify-published does that")
		case s.Uses != "":
			t.Errorf("upload-nuget runs %s; it holds the publishing identity", s.Uses)
		}
	}
	return found
}
