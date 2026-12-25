// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package release

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const mcpNameLine = "mcp-name: io.github.jmrplens/arcane-mcp"

// pypiPlatforms reads build_pypi.py's PLATFORMS: (release asset, wheel tag).
func pypiPlatforms(t *testing.T) [][2]string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, "scripts", "build_pypi.py"))
	if err != nil {
		t.Fatal(err)
	}
	var out [][2]string
	for _, m := range regexp.MustCompile(`\("(arcane-mcp-[a-z0-9.-]+)", "([a-z0-9_.]+)"\)`).FindAllStringSubmatch(string(b), -1) {
		out = append(out, [2]string{m[1], m[2]})
	}
	return out
}

func TestPyPIReadme_Text_CarriesTheMCPNameLine(t *testing.T) {
	b, err := os.ReadFile(filepath.Join(root, "pypi", "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	// The registry looks for the line in the version's description on PyPI,
	// which is this file.
	if !regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(mcpNameLine) + `$`).Match(b) {
		t.Errorf("pypi/README.md lacks the line %q", mcpNameLine)
	}
	// The distribution carries the owner prefix (arcane-mcp on PyPI is
	// another project); the command keeps the unprefixed name.
	for _, want := range []string{"uvx jmrplens-arcane-mcp", "uvx --from jmrplens-arcane-mcp arcane-mcp"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("pypi/README.md does not show `%s` (server.json's runtimeHint runs the first)", want)
		}
	}
}

// The wheels cover the npm channel's six targets, each with the tag its
// binary allows: Linux for glibc and musl (static), macOS from the minimum
// Go declares, Windows by CPU.
func TestPyPIPlatforms_Targets_SameAsNPMWithMatchingTags(t *testing.T) {
	platforms := pypiPlatforms(t)
	build, err := os.ReadFile(filepath.Join(root, "scripts", "build-npm.mjs"))
	if err != nil {
		t.Fatal(err)
	}
	var npmAssets, assets []string
	for _, m := range regexp.MustCompile(`asset: "(arcane-mcp-[a-z0-9.-]+)"`).FindAllStringSubmatch(string(build), -1) {
		npmAssets = append(npmAssets, m[1])
	}
	for _, p := range platforms {
		assets = append(assets, p[0])
	}
	if len(assets) != 6 || !slices.Equal(assets, npmAssets) {
		t.Errorf("build_pypi.py builds %v, build-npm.mjs %v: the same six targets", assets, npmAssets)
	}
	linux := regexp.MustCompile(`^manylinux_2_17_(x86_64|aarch64)\.manylinux2014_(x86_64|aarch64)\.musllinux_1_1_(x86_64|aarch64)$`)
	for _, p := range platforms {
		asset, tag := p[0], p[1]
		arch := map[bool]string{true: "arm64", false: "amd64"}[strings.Contains(tag, "arm64") || strings.Contains(tag, "aarch64")]
		var ok bool
		switch {
		case strings.HasPrefix(asset, "arcane-mcp-linux-"):
			m := linux.FindStringSubmatch(tag)
			ok = len(m) == 4 && m[1] == m[2] && m[2] == m[3]
		case strings.HasPrefix(asset, "arcane-mcp-darwin-"):
			ok = regexp.MustCompile(`^macosx_\d+_0_(x86_64|arm64)$`).MatchString(tag)
		case strings.HasPrefix(asset, "arcane-mcp-windows-"):
			ok = tag == "win_"+arch
		}
		if !ok || !strings.Contains(asset, arch) {
			t.Errorf("%s gets the tag %q", asset, tag)
		}
	}
}

// Stand-in binaries with just enough structure for validate_pypi.py's
// format checks: an ELF header and program header table, a Mach-O header
// with LC_BUILD_VERSION, a PE header.

func fakeELF(machine uint16, dynamic bool) []byte {
	b := make([]byte, 64+2*56+64)
	copy(b, "\x7fELF\x02\x01\x01")
	le := binary.LittleEndian
	le.PutUint16(b[16:], 2) // ET_EXEC
	le.PutUint16(b[18:], machine)
	le.PutUint64(b[32:], 64) // e_phoff
	le.PutUint16(b[54:], 56) // e_phentsize
	le.PutUint16(b[56:], 2)  // e_phnum
	le.PutUint32(b[64:], 1)  // PT_LOAD
	le.PutUint32(b[64+56:], 4)
	if dynamic {
		le.PutUint32(b[64+56:], 3) // PT_INTERP
	}
	return b
}

func fakeMachO(cpu, major uint32) []byte {
	b := make([]byte, 32+24+64)
	le := binary.LittleEndian
	le.PutUint32(b[0:], 0xfeedfacf)
	le.PutUint32(b[4:], cpu)
	le.PutUint32(b[12:], 2)  // MH_EXECUTE
	le.PutUint32(b[16:], 1)  // ncmds
	le.PutUint32(b[20:], 24) // sizeofcmds
	le.PutUint32(b[32:], 0x32)
	le.PutUint32(b[36:], 24)
	le.PutUint32(b[40:], 1) // PLATFORM_MACOS
	le.PutUint32(b[44:], major<<16)
	return b
}

func fakePE(machine uint16) []byte {
	b := make([]byte, 0x40+24+64)
	copy(b, "MZ")
	binary.LittleEndian.PutUint32(b[0x3c:], 0x40)
	copy(b[0x40:], "PE\x00\x00")
	binary.LittleEndian.PutUint16(b[0x44:], machine)
	return b
}

// standIns returns stand-in binaries for every release asset, each of the
// format, CPU and (macOS) minimum system its wheel tag names.
func standIns(t *testing.T) map[string][]byte {
	t.Helper()
	out := map[string][]byte{}
	for _, p := range pypiPlatforms(t) {
		asset, tag := p[0], p[1]
		arm := strings.Contains(asset, "arm64")
		switch {
		case strings.Contains(asset, "-linux-"):
			out[asset] = fakeELF(map[bool]uint16{false: 0x3e, true: 0xb7}[arm], false)
		case strings.Contains(asset, "-darwin-"):
			major, err := strconv.Atoi(strings.Split(tag, "_")[1])
			if err != nil {
				t.Fatal(err)
			}
			out[asset] = fakeMachO(map[bool]uint32{false: 0x01000007, true: 0x0100000c}[arm], uint32(major))
		default:
			out[asset] = fakePE(map[bool]uint16{false: 0x8664, true: 0xaa64}[arm])
		}
	}
	return out
}

// writeAssets writes a release-assets directory (binaries, notices and the
// checksums.txt that lists them) with the given binaries.
func writeAssets(t *testing.T, binaries map[string][]byte) string {
	t.Helper()
	dir := t.TempDir()
	files := map[string][]byte{"THIRD_PARTY_NOTICES": []byte("Third-party notices (stand-in)\n")}
	maps.Copy(files, binaries)
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	slices.Sort(names)
	var sums strings.Builder
	for _, name := range names {
		if err := os.WriteFile(filepath.Join(dir, name), files[name], 0o600); err != nil {
			t.Fatal(err)
		}
		digest := sha256.Sum256(files[name])
		fmt.Fprintf(&sums, "%s  %s\n", hex.EncodeToString(digest[:]), name)
	}
	if err := os.WriteFile(filepath.Join(dir, "checksums.txt"), []byte(sums.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

// TestPyPIScripts_StandInBinaries_BuildValidateAndRefuse runs build_pypi.py
// and validate_pypi.py (without --smoke, which needs real binaries) on
// stand-in assets: every check, including a second byte-identical build,
// must pass; then each kind of wrong input must be refused.
func TestPyPIScripts_StandInBinaries_BuildValidateAndRefuse(t *testing.T) {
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
	build := func(assets, out string) (string, error) {
		return run(filepath.Join(root, "scripts", "build_pypi.py"), "--binaries", assets, "--version", version, "--out", out)
	}
	validate := func(assets, out string) (string, error) {
		return run(filepath.Join(root, "scripts", "validate_pypi.py"), out, "--version", version, "--binaries", assets)
	}

	good := standIns(t)
	assets, out := writeAssets(t, good), t.TempDir()
	if b, buildErr := build(assets, out); buildErr != nil {
		t.Fatalf("build_pypi: %v\n%s", buildErr, b)
	}
	report, validateErr := validate(assets, out)
	if validateErr != nil {
		t.Fatalf("validate_pypi: %v\n%s", validateErr, report)
	}
	if !strings.Contains(report, "byte-identical") {
		t.Errorf("validate_pypi did not compare a second build:\n%s", report)
	}
	wheels, err := os.ReadDir(filepath.Join(out, "wheels"))
	if err != nil || len(wheels) != 6 {
		t.Fatalf("wheels/ holds %v (%v), want six wheels", wheels, err)
	}
	// Each module the wheels carry opens with the header the script itself
	// opens with below its shebang: no gate reads a wheel.
	header := scriptHeader(t, "build_pypi.py")
	for _, w := range wheels {
		checkWheelModulesOpenWith(t, filepath.Join(out, "wheels", w.Name()), header)
		checkWheelNames(t, filepath.Join(out, "wheels", w.Name()), version)
	}

	// A binary that is not the one checksums.txt lists is never packed.
	swapped := writeAssets(t, good)
	if writeErr := os.WriteFile(filepath.Join(swapped, "arcane-mcp-linux-arm64"), []byte("swapped"), 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	if b, buildErr := build(swapped, t.TempDir()); buildErr == nil || !strings.Contains(b, "checksums.txt says") {
		t.Errorf("build_pypi accepted a binary checksums.txt does not list: %v\n%s", buildErr, b)
	}
	if b, buildErr := run(filepath.Join(root, "scripts", "build_pypi.py"), "--binaries", assets, "--version", "0.1.0-rc.1", "--out", t.TempDir()); buildErr == nil || !strings.Contains(b, "X.Y.Z") {
		t.Errorf("build_pypi accepted a prerelease version: %v\n%s", buildErr, b)
	}

	// Binaries listed in checksums.txt, but wrong for their tag.
	refusals := []struct{ name, asset, want string }{
		{"dynamic Linux binary", "arcane-mcp-linux-amd64", "dynamically linked"},
		{"wrong CPU", "arcane-mcp-linux-arm64", "ELF machine"},
		{"wrong macOS minimum", "arcane-mcp-darwin-arm64", "minimum"},
		{"wrong Windows CPU", "arcane-mcp-windows-arm64.exe", "PE machine"},
		{"not a binary", "arcane-mcp-darwin-amd64", "not a 64-bit Mach-O"},
	}
	replacements := map[string][]byte{
		"dynamic Linux binary": fakeELF(0x3e, true),
		"wrong CPU":            fakeELF(0x3e, false),
		"wrong macOS minimum":  fakeMachO(0x0100000c, 99),
		"wrong Windows CPU":    fakePE(0x8664),
		"not a binary":         []byte("#!/bin/sh\n"),
	}
	for _, c := range refusals {
		t.Run(c.name, func(t *testing.T) {
			bins := maps.Clone(good)
			bins[c.asset] = replacements[c.name]
			dir, dst := writeAssets(t, bins), t.TempDir()
			if b, buildErr := build(dir, dst); buildErr != nil {
				t.Fatalf("build_pypi: %v\n%s", buildErr, b)
			}
			if b, checkErr := validate(dir, dst); checkErr == nil || !strings.Contains(b, c.want) {
				t.Errorf("validate_pypi did not refuse it with %q: %v\n%s", c.want, checkErr, b)
			}
		})
	}

	// Anything but the six wheels in wheels/ would be uploaded too.
	if writeErr := os.WriteFile(filepath.Join(out, "wheels", "stray.txt"), nil, 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	if b, checkErr := validate(assets, out); checkErr == nil || !strings.Contains(b, "expected exactly") {
		t.Errorf("validate_pypi accepted a stray file in wheels/: %v\n%s", checkErr, b)
	}
}

func TestPublishPyPI_Workflow_BuildsValidatesAndNeverUploads(t *testing.T) {
	var call callable
	load(t, ".github/workflows/publish-pypi.yml", &call)
	if len(call.On.WorkflowCall.Inputs) != len(channelInputs) || len(call.On.WorkflowCall.Secrets) != 0 {
		t.Errorf("inputs %v secrets %v: the contract inputs and no secret", call.On.WorkflowCall.Inputs, call.On.WorkflowCall.Secrets)
	}
	for name, typ := range channelInputs {
		if in := call.On.WorkflowCall.Inputs[name]; in.Type != typ {
			t.Errorf("input %s type %q, want %s", name, in.Type, typ)
		}
	}
	var wf workflow
	load(t, ".github/workflows/publish-pypi.yml", &wf)
	if len(wf.Jobs) != 1 {
		t.Fatalf("jobs %v, want the one build job", wf.Jobs)
	}
	job := wf.Jobs["pypi"]
	// No OIDC identity here: the upload is release.yml's (PyPI refuses a
	// reusable workflow's token).
	if len(job.Permissions) != 1 || job.Permissions["contents"] != "read" {
		t.Errorf("permissions %v, want contents: read only", job.Permissions)
	}
	found := map[string]bool{}
	for _, s := range job.Steps {
		checkPyPIBuildStep(t, s, found)
	}
	for _, want := range []string{"verified", "built", "validated", "digests", "dry run", "handed on"} {
		if !found[want] {
			t.Errorf("publish-pypi: step %q missing or wrong (signature checked outside a rehearsal, built into dist/pypi, validated with --smoke against the assets, the validated wheels' digests recorded as an output, the upload script's dry run on every run, handed on as pypi-wheels)", want)
		}
	}
	// The digests leave the reusable workflow as an output, which no other
	// job of the run can rewrite (an artifact it can).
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
	load(t, ".github/workflows/publish-pypi.yml", &outputs)
	if outputs.On.WorkflowCall.Outputs["wheels_sha256"].Value != "${{ jobs.pypi.outputs.wheels_sha256 }}" ||
		outputs.Jobs["pypi"].Outputs["wheels_sha256"] != "${{ steps.digests.outputs.sha256 }}" {
		t.Errorf("publish-pypi.yml must output wheels_sha256 from the digests step: %+v", outputs)
	}
	var release workflow
	load(t, ".github/workflows/release.yml", &release)
	if wf.Env["COSIGN_VERSION"] != release.Env["COSIGN_VERSION"] {
		t.Errorf("COSIGN_VERSION %q, release.yml %q", wf.Env["COSIGN_VERSION"], release.Env["COSIGN_VERSION"])
	}
}

// checkPyPIBuildStep checks one step of publish-pypi's job and records in
// found which of the expected steps it is.
func checkPyPIBuildStep(t *testing.T, s step, found map[string]bool) {
	t.Helper()
	switch {
	case strings.Contains(s.Run, "cosign verify-blob"):
		found["verified"] = s.If == "${{ !inputs.rehearsal }}" && strings.Contains(s.Run, "release.yml@refs/tags/${RELEASE_TAG}")
	case strings.Contains(s.Run, "scripts/build_pypi.py"):
		found["built"] = strings.Contains(s.Run, "--out dist/pypi")
	case strings.Contains(s.Run, "scripts/validate_pypi.py"):
		found["validated"] = strings.Contains(s.Run, "--smoke") && strings.Contains(s.Run, "--binaries dist/assets")
	case strings.Contains(s.Run, "sha256sum -- *.whl"):
		found["digests"] = s.ID == "digests" && s.WorkingDirectory == "dist/pypi/wheels" && strings.Contains(s.Run, `"$GITHUB_OUTPUT"`) && found["validated"]
	case strings.Contains(s.Run, "scripts/upload-pypi.sh"):
		// Rehearsals included (no if:), and never without --dry-run: this
		// job has no identity to upload with.
		found["dry run"] = s.If == "" && found["digests"] &&
			s.Run == `bash scripts/upload-pypi.sh dist/pypi/wheels "$VERSION" --dry-run`
	case strings.HasPrefix(s.Uses, "actions/upload-artifact@"):
		found["handed on"] = s.With["name"] == "pypi-wheels" && s.With["path"] == "dist/pypi/wheels/"
	}
	if strings.Contains(s.Uses, "pypi-publish") || strings.Contains(s.Run, "twine upload") {
		t.Errorf("step %q uploads; only release.yml's upload-pypi may", s.Name)
	}
}

func TestReleaseWorkflow_PyPI_UploadAfterPublishAndBeforeTheRegistry(t *testing.T) {
	checkBuildAndUploadHooks(t, "pypi")
}

// The upload: on a tag push only, in the environment the pending publisher
// names, with the OIDC identity and a read-only token, running our own
// script (no publish action, whose container image is a registry tag) on the
// validated wheels.
func TestReleaseWorkflow_UploadPyPI_TrustedPublishingOnly(t *testing.T) {
	var release workflow
	load(t, ".github/workflows/release.yml", &release)
	up := release.Jobs["upload-pypi"]
	if !slices.Contains(up.Needs, "publish-pypi") || up.If != "${{ github.event_name == 'push' && needs.publish-pypi.result == 'success' }}" {
		t.Errorf("upload-pypi needs %v if %q: after publish-pypi, never in a rehearsal", up.Needs, up.If)
	}
	if up.Environment != "release" || len(up.Permissions) != 2 || up.Permissions["id-token"] != "write" || up.Permissions["contents"] != "read" {
		t.Errorf("upload-pypi environment %q permissions %v: release, id-token: write and contents: read only", up.Environment, up.Permissions)
	}
	checkedOut, downloaded, checked, published := checkUploadPyPISteps(t, up.Steps)
	if !checkedOut || !downloaded || !checked || !published {
		t.Errorf("upload-pypi: checks out without credentials %v, downloads pypi-wheels %v, checks them against publish-pypi's digests %v, then uploads them with scripts/upload-pypi.sh and no token %v", checkedOut, downloaded, checked, published)
	}
}

// checkUploadPyPISteps walks upload-pypi's steps in order and reports
// whether it checks out the repository without credentials, downloads the
// wheels, holds them to publish-pypi's digests, and only then uploads them
// with the script; any other action is an error.
func checkUploadPyPISteps(t *testing.T, steps []step) (checkedOut, downloaded, checked, published bool) {
	t.Helper()
	for _, s := range steps {
		switch {
		case strings.HasPrefix(s.Uses, "actions/checkout@"):
			checkedOut = s.With["persist-credentials"] == "false"
		case strings.HasPrefix(s.Uses, "actions/download-artifact@"):
			downloaded = checkedOut && s.With["name"] == "pypi-wheels" && s.With["path"] == "dist/pypi"
		case strings.Contains(s.Run, "sha256sum --strict -c -"):
			// The artifact is held to the digests publish-pypi recorded right
			// after validating the wheels, before anything is uploaded.
			checked = downloaded && s.WorkingDirectory == "dist/pypi" &&
				s.Env["WHEELS_SHA256"] == "${{ needs.publish-pypi.outputs.wheels_sha256 }}" &&
				strings.Contains(s.Run, `printf '%s\n' "$WHEELS_SHA256" | sha256sum --strict -c -`) &&
				strings.Contains(s.Run, `test "$(find . -type f | wc -l)" -eq 6`)
		case strings.Contains(s.Run, "scripts/upload-pypi.sh"):
			published = checked && s.Run == `bash scripts/upload-pypi.sh dist/pypi "$VERSION"` &&
				s.Env["VERSION"] == "${{ needs.preflight.outputs.version }}" && len(s.Env) == 1
		case s.Uses != "":
			t.Errorf("upload-pypi runs %s; it holds the publishing identity, so no action beyond checkout and download", s.Uses)
		case s.Run != "":
			t.Errorf("upload-pypi runs %q; only the digest check and the upload script may run there", s.Name)
		}
	}
	return checkedOut, downloaded, checked, published
}

// TestCI_PyPIUploadTools_InstalledOnEveryRun: ci.yml installs the upload's
// lock with the script that uploads, on every run (the release gate included),
// with a read token and no secret. TestCIVerdict_NeedsEveryJob makes the
// verdict wait for it.
func TestCI_PyPIUploadTools_InstalledOnEveryRun(t *testing.T) {
	var wf ciWorkflow
	load(t, ".github/workflows/ci.yml", &wf)
	job := wf.Jobs["pypi-upload-tools"]
	if job.If != "" || job.Permissions != nil || writes(wf.Permissions) || job.Environment != nil || len(job.Env) != 0 {
		t.Errorf("pypi-upload-tools: if %q, permissions %v, environment %v, env %v: it runs always and holds nothing", job.If, job.Permissions, job.Environment, job.Env)
	}
	if len(job.Steps) != 2 || !strings.HasPrefix(job.Steps[0].Uses, "actions/checkout@") ||
		job.Steps[1].Run != "bash scripts/upload-pypi.sh --install-only" || job.Steps[1].If != "" || len(job.Steps[1].Env) != 0 {
		t.Errorf("pypi-upload-tools runs %+v, want a checkout and the upload script's install", job.Steps)
	}
}

// TestUploadPyPI_Script_RefusesBeforeAnyTool holds scripts/upload-pypi.sh's
// checks that run before it installs anything: the wheel directory must hold
// exactly the six wheels of the version, and an upload needs the job's OIDC
// identity. None of these cases reaches the network.
func TestUploadPyPI_Script_RefusesBeforeAnyTool(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash is not on PATH")
	}
	script := filepath.Join(root, "scripts", "upload-pypi.sh")
	const version = "1.2.3"
	tags := []string{"a", "b", "c", "d", "e", "f"}
	wheels := func(t *testing.T, names ...string) string {
		t.Helper()
		dir := t.TempDir()
		for _, n := range names {
			if writeErr := os.WriteFile(filepath.Join(dir, n), []byte("wheel"), 0o600); writeErr != nil {
				t.Fatal(writeErr)
			}
		}
		return dir
	}
	six := make([]string, 0, len(tags))
	for _, tag := range tags {
		six = append(six, "jmrplens_arcane_mcp-"+version+"-py3-none-"+tag+".whl")
	}
	run := func(env []string, args ...string) (string, int) {
		cmd := exec.CommandContext(t.Context(), bash, append([]string{script}, args...)...)
		// No identity unless a case gives one, and no requirements file, so a
		// case that got past the checks would fail at the install, not upload.
		cmd.Env = append([]string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir(), "UPLOAD_PYPI_REQUIREMENTS=/nonexistent"}, env...)
		b, runErr := cmd.CombinedOutput()
		code := 0
		if exit, ok := errors.AsType[*exec.ExitError](runErr); ok {
			code = exit.ExitCode()
		} else if runErr != nil {
			t.Fatal(runErr)
		}
		return string(b), code
	}
	identity := []string{"ACTIONS_ID_TOKEN_REQUEST_URL=https://example.invalid/token", "ACTIONS_ID_TOKEN_REQUEST_TOKEN=request-credential-h6"}
	for _, c := range []struct {
		name string
		env  []string
		args []string
		code int
		out  string
	}{
		{"no arguments", nil, nil, 1, "Usage"},
		{"unknown option", nil, []string{wheels(t, six...), version, "--force"}, 2, "unknown option"},
		{"not a version", nil, []string{wheels(t, six...), "1.2.3-rc1", "--dry-run"}, 2, "not X.Y.Z"},
		{"no identity", nil, []string{wheels(t, six...), version}, 1, "id-token: write"},
		{"half an identity", identity[:1], []string{wheels(t, six...), version}, 1, "id-token: write"},
		{"no directory", nil, []string{filepath.Join(t.TempDir(), "none"), version, "--dry-run"}, 1, "not a directory"},
		{"five wheels", nil, []string{wheels(t, six[:5]...), version, "--dry-run"}, 1, "holds 5 wheels"},
		{"another version", nil, []string{wheels(t, append(six[:5:5], "jmrplens_arcane_mcp-1.2.4-py3-none-f.whl")...), version, "--dry-run"}, 1, "not a wheel of 1.2.3"},
		// arcane-mcp on PyPI is an unrelated project: a wheel of that name
		// would upload into it, or fail there, never into ours.
		{"the unprefixed name", nil, []string{wheels(t, append(six[:5:5], "arcane_mcp-1.2.3-py3-none-f.whl")...), version, "--dry-run"}, 1, "arcane_mcp-1.2.3-py3-none-f.whl, which is not a wheel of 1.2.3"},
		{"a stray file", nil, []string{wheels(t, append(slices.Clone(six), "notes.txt")...), version, "--dry-run"}, 1, "notes.txt"},
		{"a hidden file", nil, []string{wheels(t, append(slices.Clone(six), ".attestation")...), version, "--dry-run"}, 1, ".attestation"},
		{"six wheels reach the install", identity, []string{wheels(t, six...), version}, 1, "/nonexistent"},
		{"the tools alone fail with their lock", nil, []string{"--install-only"}, 1, "/nonexistent"},
		{"the tools alone take nothing else", identity, []string{"--install-only", wheels(t, six...), version}, 2, "Usage"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if c.out == "/nonexistent" && runtime.GOOS == "windows" {
				// The venv the script makes keeps its python in Scripts\ there;
				// the upload runs on the Linux runner only.
				t.Skip("the release uploads to PyPI from Linux only")
			}
			out, code := run(c.env, c.args...)
			if code != c.code || !strings.Contains(out, c.out) {
				t.Errorf("exit %d, output %q; want %d and %q", code, out, c.code, c.out)
			}
			if strings.Contains(out, "request-credential-h6") {
				t.Errorf("the request credential reached the output: %q", out)
			}
		})
	}
	// A symlink is not a regular file.
	dir := wheels(t, six[:5]...)
	if linkErr := os.Symlink(filepath.Join(dir, six[0]), filepath.Join(dir, six[5])); linkErr != nil {
		t.Skip("no symlinks here:", linkErr)
	}
	if out, code := run(nil, dir, version, "--dry-run"); code != 1 || !strings.Contains(out, "not a regular file") {
		t.Errorf("a symlinked wheel: exit %d, output %q", code, out)
	}
}

// checkWheelNames holds a wheel to the owner-prefixed distribution name
// (arcane-mcp on PyPI belongs to an unrelated project) while the command,
// the binary in .data/scripts, keeps the name arcane-mcp, and the one
// console script is named after the distribution, for `uvx
// jmrplens-arcane-mcp` and server.json's runtimeHint.
func checkWheelNames(t *testing.T, path, version string) {
	t.Helper()
	name := filepath.Base(path)
	if !strings.HasPrefix(name, "jmrplens_arcane_mcp-"+version+"-py3-none-") {
		t.Errorf("%s: not a wheel of jmrplens-arcane-mcp %s", name, version)
	}
	zr, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = zr.Close() }()
	read := func(entry string) string {
		f, openErr := zr.Open(entry)
		if openErr != nil {
			t.Errorf("%s: %v", name, openErr)
			return ""
		}
		defer func() { _ = f.Close() }()
		b, readErr := io.ReadAll(f)
		if readErr != nil {
			t.Fatal(readErr)
		}
		return string(b)
	}
	distInfo := "jmrplens_arcane_mcp-" + version + ".dist-info/"
	if !strings.Contains(read(distInfo+"METADATA"), "\nName: jmrplens-arcane-mcp\n") {
		t.Errorf("%s: METADATA does not name the distribution jmrplens-arcane-mcp", name)
	}
	if got := read(distInfo + "entry_points.txt"); got != "[console_scripts]\njmrplens-arcane-mcp = arcane_mcp:main\n" {
		t.Errorf("%s: entry_points.txt is %q", name, got)
	}
	exe := "jmrplens_arcane_mcp-" + version + ".data/scripts/arcane-mcp"
	if strings.Contains(name, "-win_") {
		exe += ".exe"
	}
	if _, statErr := fs.Stat(zr, exe); statErr != nil {
		t.Errorf("%s: no binary %s: %v", name, exe, statErr)
	}
}

// checkWheelModulesOpenWith reports each Python module of the wheel at path
// that does not open with header.
func checkWheelModulesOpenWith(t *testing.T, path, header string) {
	t.Helper()
	zr, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = zr.Close() }()
	for _, module := range []string{"arcane_mcp/__init__.py", "arcane_mcp/__main__.py"} {
		f, openErr := zr.Open(module)
		if openErr != nil {
			t.Fatalf("%s: %v", filepath.Base(path), openErr)
		}
		source, readErr := io.ReadAll(f)
		_ = f.Close()
		if readErr != nil {
			t.Fatal(readErr)
		}
		if !strings.HasPrefix(string(source), header) {
			t.Errorf("%s: %s does not open with the file header:\n%s", filepath.Base(path), module, source[:min(len(source), 200)])
		}
	}
}
