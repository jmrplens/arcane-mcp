// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package release checks the release configuration as a whole: the
// preflight script's decisions, and the invariants that tie .goreleaser.yml,
// .github/workflows/release.yml, mk/release.mk and
// cmd/gen_third_party_notices together. Offline; part of `go test ./...`.
package release

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

const root = "../.."

// runOrder runs scripts/release-order.sh for tag with version in a VERSION
// file, changelog pages that hold a section for tag, and tags on stdin,
// returning stdout, stderr and whether it succeeded.
func runOrder(t *testing.T, tag, version, tags string) (stdout, stderr string, ok bool) {
	t.Helper()
	page := "# Changelog\n\n## Unreleased\n\n## " + tag + " (2026-11-20)\n\nText.\n"
	return runOrderWith(t, tag, version, tags, page, page, "")
}

// runOrderWith is runOrder with the English and Spanish changelog pages
// given ("" leaves that page missing) and REHEARSAL set to rehearsal.
func runOrderWith(t *testing.T, tag, version, tags, changelogEN, changelogES, rehearsal string) (stdout, stderr string, ok bool) {
	t.Helper()
	dir := t.TempDir()
	versionFile := filepath.Join(dir, "VERSION")
	if err := os.WriteFile(versionFile, []byte(version), 0o600); err != nil {
		t.Fatal(err)
	}
	env := []string{"VERSION_FILE=" + versionFile, "REHEARSAL=" + rehearsal}
	for name, page := range map[string]string{"CHANGELOG_EN": changelogEN, "CHANGELOG_ES": changelogES} {
		path := filepath.Join(dir, name+".md")
		if page != "" {
			if err := os.WriteFile(path, []byte(page), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		env = append(env, name+"="+path)
	}
	cmd := exec.CommandContext(t.Context(), "bash", filepath.Join(root, "scripts", "release-order.sh"), tag)
	cmd.Env = append(os.Environ(), env...)
	cmd.Stdin = strings.NewReader(tags)
	var out, errOut strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err := cmd.Run()
	return out.String(), errOut.String(), err == nil
}

func TestReleaseOrder_Cases_DecideStableAndNewest(t *testing.T) {
	ls := "abc\trefs/tags/v0.9.0\nabd\trefs/tags/v0.10.0-rc.1\n"
	cases := []struct {
		name, tag, version, tags string
		ok                       bool
		newest                   string
		stderr                   string
	}{
		{"first release", "v0.1.0", "0.1.0\n", "", true, "true", ""},
		{"tag already in the list", "v0.1.0", "0.1.0", "v0.1.0\n", true, "true", ""},
		{"newer than every stable tag", "v0.10.0", "0.10.0", ls + "v0.2.0\n", true, "true", ""},
		{"ls-remote lines and a prerelease ignored", "v0.9.1", "0.9.1", ls, true, "true", ""},
		{"backport", "v0.9.1", "0.9.1", "v0.10.0\n\n", true, "false", "is a backport"},
		{"sort -V, not lexical", "v0.9.0", "0.9.0", "v0.10.0", true, "false", "is a backport"},
		{"prerelease refused", "v0.1.0-rc.1", "0.1.0-rc.1", "", false, "", "not a release version"},
		{"leading zero refused", "v0.01.0", "0.01.0", "", false, "", "not a release version"},
		{"no v refused", "0.1.0", "0.1.0", "", false, "", "not a release version"},
		{"VERSION disagrees", "v0.2.0", "0.1.0", "", false, "", "VERSION"},
		{"VERSION empty", "v0.2.0", "", "", false, "", "says nothing"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out, errOut, ok := runOrder(t, c.tag, c.version, c.tags)
			if ok != c.ok {
				t.Fatalf("ok = %v, want %v; stdout %q stderr %q", ok, c.ok, out, errOut)
			}
			if !strings.Contains(errOut, c.stderr) {
				t.Errorf("stderr %q lacks %q", errOut, c.stderr)
			}
			if !c.ok {
				if out != "" {
					t.Errorf("a refusal printed outputs: %q", out)
				}
				return
			}
			want := "release_tag=" + c.tag + "\nversion=" + strings.TrimPrefix(c.tag, "v") + "\nnewest=" + c.newest + "\n"
			if out != want {
				t.Errorf("stdout = %q, want %q", out, want)
			}
		})
	}
}

func TestReleaseOrder_ChangelogSection_RequiredInEnglishAndSpanish(t *testing.T) {
	with := "# Changelog\n\n## Unreleased\n\n## v0.2.0 (2026-11-20)\n\nText.\n"
	cases := []struct {
		name, en, es string
		ok           bool
		stderr       string
	}{
		{"both pages have the section", with, with, true, ""},
		{"a bare heading and CRLF", "## v0.2.0\r\n", "intro\r\n## v0.2.0 (2026-11-20)\r\n", true, ""},
		{"English page lacks it", "## Unreleased\n", with, false, `CHANGELOG_EN.md has no "## v0.2.0" section`},
		{"Spanish page lacks it", with, "## Sin publicar\n", false, `CHANGELOG_ES.md has no "## v0.2.0" section`},
		{"English page missing", "", with, false, "CHANGELOG_EN.md is missing"},
		{"Spanish page missing", with, "", false, "CHANGELOG_ES.md is missing"},
		{"another version only", "## v0.1.0\n## v0.2.01\n", with, false, "has no"},
		{"dots are literal", "## v0x2x0\n", with, false, "has no"},
		{"a longer version is not it", "## v0.2.0.1\n## v0.2.0-rc.1\n", with, false, "has no"},
		{"not a level-two heading", "### v0.2.0\n v0.2.0\n", with, false, "has no"},
	}
	want := "release_tag=v0.2.0\nversion=0.2.0\nnewest=true\n"
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out, errOut, ok := runOrderWith(t, "v0.2.0", "0.2.0", "", c.en, c.es, "false")
			if ok != c.ok {
				t.Fatalf("ok = %v, want %v; stdout %q stderr %q", ok, c.ok, out, errOut)
			}
			if !strings.Contains(errOut, c.stderr) {
				t.Errorf("stderr %q lacks %q", errOut, c.stderr)
			}
			if !c.ok && (out != "" || !strings.Contains(errOut, "::error::")) {
				t.Errorf("a refusal printed outputs %q or no ::error:: in %q", out, errOut)
			}
		})
		// A rehearsal meets the same problem as a warning and goes on.
		t.Run(c.name+" rehearsed", func(t *testing.T) {
			out, errOut, ok := runOrderWith(t, "v0.2.0", "0.2.0", "", c.en, c.es, "true")
			if !ok || out != want || !strings.Contains(errOut, c.stderr) {
				t.Fatalf("ok %v, stdout %q, stderr %q (want %q in it)", ok, out, errOut, c.stderr)
			}
			if gotWarning := strings.Contains(errOut, "::warning::"); gotWarning == c.ok || strings.Contains(errOut, "::error::") {
				t.Errorf("stderr %q: a warning exactly when a tag would be refused, never an error", errOut)
			}
		})
	}
}

func TestReleaseOrder_MissingVersionFile_Refused(t *testing.T) {
	cmd := exec.CommandContext(t.Context(), "bash", filepath.Join(root, "scripts", "release-order.sh"), "v0.1.0")
	cmd.Env = append(os.Environ(), "VERSION_FILE="+filepath.Join(t.TempDir(), "none"))
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "is missing") {
		t.Fatalf("err %v, output %q", err, out)
	}
}

func TestVersionFile_Content_IsAPlainSemver(t *testing.T) {
	b, err := os.ReadFile(filepath.Join(root, "VERSION"))
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)\n$`).Match(b) {
		t.Fatalf("VERSION = %q, want X.Y.Z and a newline", b)
	}
}

// load parses a YAML file of the repository into v.
func load(t *testing.T, rel string, v any) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, rel))
	if err != nil {
		t.Fatal(err)
	}
	if parseErr := yaml.Unmarshal(b, v); parseErr != nil {
		t.Fatalf("%s: %v", rel, parseErr)
	}
}

type goreleaserConfig struct {
	Builds []struct {
		ID      string   `yaml:"id"`
		Goos    []string `yaml:"goos"`
		Goarch  []string `yaml:"goarch"`
		Env     []string `yaml:"env"`
		Ldflags []string `yaml:"ldflags"`
		ModTime string   `yaml:"mod_timestamp"`
	} `yaml:"builds"`
	Universal []struct {
		IDs     []string `yaml:"ids"`
		Replace bool     `yaml:"replace"`
	} `yaml:"universal_binaries"`
	Archives []struct {
		ID           string   `yaml:"id"`
		Formats      []string `yaml:"formats"`
		NameTemplate string   `yaml:"name_template"`
	} `yaml:"archives"`
	Signs []struct {
		Artifacts string   `yaml:"artifacts"`
		Args      []string `yaml:"args"`
	} `yaml:"signs"`
	Sboms []struct {
		Artifacts string `yaml:"artifacts"`
	} `yaml:"sboms"`
	Snapshot struct {
		VersionTemplate string `yaml:"version_template"`
	} `yaml:"snapshot"`
	Before struct {
		Hooks []string `yaml:"hooks"`
	} `yaml:"before"`
	Release struct {
		Draft      bool `yaml:"draft"`
		MakeLatest bool `yaml:"make_latest"`
	} `yaml:"release"`
}

func TestGoreleaser_Builds_StaticReproducibleAndCovered(t *testing.T) {
	var cfg goreleaserConfig
	load(t, ".goreleaser.yml", &cfg)
	if len(cfg.Builds) != 1 {
		t.Fatalf("builds = %d, want 1", len(cfg.Builds))
	}
	b := cfg.Builds[0]
	var targets []string
	for _, goos := range b.Goos {
		for _, goarch := range b.Goarch {
			targets = append(targets, goos+"/"+goarch)
		}
	}
	slices.Sort(targets)
	// cmd/gen_third_party_notices lists the packages of these targets.
	notices, err := os.ReadFile(filepath.Join(root, "THIRD_PARTY_NOTICES"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(notices), "\n  "+strings.Join(targets, " ")+"\n") {
		t.Errorf("THIRD_PARTY_NOTICES does not cover exactly the release targets %v", targets)
	}
	if !slices.Contains(b.Env, "CGO_ENABLED=0") {
		t.Error("builds are not static (CGO_ENABLED=0)")
	}
	ldflags := strings.Join(b.Ldflags, " ")
	for _, want := range []string{"internal/version.Version={{ .Version }}", "internal/version.Commit=", "internal/version.Date={{ .CommitDate }}"} {
		if !strings.Contains(ldflags, want) {
			t.Errorf("ldflags lack %q (reproducible stamping)", want)
		}
	}
	if b.ModTime != "{{ .CommitTimestamp }}" {
		t.Errorf("mod_timestamp = %q", b.ModTime)
	}
}

func TestGoreleaser_Assets_RawUniversalSignedDraft(t *testing.T) {
	var cfg goreleaserConfig
	load(t, ".goreleaser.yml", &cfg)
	if len(cfg.Universal) != 1 || cfg.Universal[0].Replace {
		t.Error("want one universal darwin binary that keeps the per-arch ones")
	}
	var raw bool
	for _, a := range cfg.Archives {
		if slices.Contains(a.Formats, "binary") && strings.Contains(a.NameTemplate, "{{ .Binary }}-{{ .Os }}-") {
			raw = true
		}
	}
	if !raw {
		t.Error("no raw-binary archive named <binary>-<os>-<arch>")
	}
	if len(cfg.Signs) != 1 || cfg.Signs[0].Artifacts != "checksum" || !slices.Contains(cfg.Signs[0].Args, "--bundle=${signature}") {
		t.Error("checksums.txt is not signed into a cosign bundle")
	}
	if len(cfg.Sboms) == 0 || cfg.Sboms[0].Artifacts != "binary" {
		t.Error("no SBOM per binary")
	}
	if !strings.Contains(cfg.Snapshot.VersionTemplate, ".Env.RELEASE_TAG") {
		t.Error("a rehearsal snapshot does not take RELEASE_TAG's version")
	}
	if !slices.Contains(cfg.Before.Hooks, "go run ./cmd/gen_third_party_notices -check") {
		t.Error("the release does not check THIRD_PARTY_NOTICES")
	}
	if !cfg.Release.Draft || cfg.Release.MakeLatest {
		t.Error("the release must be a draft that the workflow publishes and marks Latest")
	}
}

type workflow struct {
	On          map[string]any `yaml:"on"`
	Permissions map[string]any `yaml:"permissions"`
	Env         map[string]string
	Jobs        map[string]struct {
		Needs       []string          `yaml:"needs"`
		If          string            `yaml:"if"`
		Uses        string            `yaml:"uses"`
		Environment string            `yaml:"environment"`
		Timeout     int               `yaml:"timeout-minutes"`
		Permissions map[string]string `yaml:"permissions"`
		With        map[string]string `yaml:"with"`
		Secrets     any               `yaml:"secrets"`
		Env         map[string]string `yaml:"env"`
		Steps       []step            `yaml:"steps"`
	} `yaml:"jobs"`
}

type step struct {
	ID               string            `yaml:"id"`
	Name             string            `yaml:"name"`
	Uses             string            `yaml:"uses"`
	If               string            `yaml:"if"`
	Run              string            `yaml:"run"`
	WorkingDirectory string            `yaml:"working-directory"`
	With             map[string]string `yaml:"with"`
	Env              map[string]string `yaml:"env"`
}

func TestReleaseWorkflow_Build_GatedAndRehearsable(t *testing.T) {
	var wf workflow
	load(t, ".github/workflows/release.yml", &wf)
	if _, ok := wf.On["workflow_dispatch"]; !ok {
		t.Error("no rehearsal (workflow_dispatch)")
	}
	if len(wf.On) != 2 {
		t.Errorf("triggers = %v, want push (v* tags) and workflow_dispatch only", wf.On)
	}
	if len(wf.Permissions) != 0 {
		t.Error("top-level permissions must be empty")
	}
	if wf.Jobs["gate"].Uses != "./.github/workflows/ci.yml" {
		t.Error("the gate does not call ci.yml")
	}
	if e2e := wf.Jobs["e2e"]; e2e.Uses != "./.github/workflows/e2e.yml" || !slices.Equal(e2e.Needs, []string{"preflight"}) || e2e.If != "" {
		t.Error("the live suite (e2e.yml) must be called beside the gate, after preflight, in rehearsals too (D59)")
	}
	build := wf.Jobs["build"]
	if !slices.Contains(build.Needs, "gate") || !slices.Contains(build.Needs, "e2e") || !strings.Contains(build.Environment, "'release-rehearsal'") {
		t.Error("build must follow the gate and the live suite and run a rehearsal in release-rehearsal")
	}
	var goreleaser, attest bool
	for _, s := range build.Steps {
		if strings.HasPrefix(s.Uses, "goreleaser/goreleaser-action@") {
			goreleaser = true
			if !strings.Contains(s.With["args"], "--snapshot --skip=publish,sign") {
				t.Error("a rehearsal must be a snapshot that skips publish and sign")
			}
			if strings.Count(s.With["args"], "--parallelism=1") != 2 {
				t.Error("both modes must build one target at a time (reproducible universal binary)")
			}
		}
		if strings.HasPrefix(s.Uses, "actions/attest-build-provenance@") {
			attest = true
			if s.If != "env.REHEARSAL != 'true'" {
				t.Error("attestations must not run in a rehearsal")
			}
		}
	}
	if !goreleaser || !attest {
		t.Error("build lacks GoReleaser or the provenance attestation")
	}
}

func TestReleaseWorkflow_Jobs_PublishLastAndNeverInRehearsal(t *testing.T) {
	var wf workflow
	load(t, ".github/workflows/release.yml", &wf)
	// Publishing is skipped on a dispatch.
	if wf.Jobs["publish"].If != "github.event_name == 'push'" {
		t.Error("publish runs in a rehearsal")
	}
	if _, ok := wf.Jobs["image"]; ok {
		t.Error("the pre-R2 image job is back; images are publish-image.yml's")
	}
	publish := wf.Jobs["publish"]
	for _, need := range []string{"preflight", "build"} {
		if !slices.Contains(publish.Needs, need) {
			t.Errorf("publish does not wait for %s", need)
		}
	}
	if publish.Environment != "release" {
		t.Error("publish must run in the release environment")
	}
}

func TestReleaseWorkflow_ToolVersions_MatchTheMakefile(t *testing.T) {
	var wf workflow
	load(t, ".github/workflows/release.yml", &wf)
	// The tool versions the workflow pins are the ones mk/release.mk names.
	mk, err := os.ReadFile(filepath.Join(root, "mk", "release.mk"))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"GORELEASER_VERSION", "COSIGN_VERSION", "SYFT_VERSION"} {
		v := wf.Env[name]
		if v == "" || !regexp.MustCompile(`(?m)^`+name+`\s*:=\s*`+regexp.QuoteMeta(v)+`$`).Match(mk) {
			t.Errorf("%s: release.yml says %q, mk/release.mk disagrees", name, v)
		}
	}
	// publish-image.yml downloads the same cosign and syft.
	var image workflow
	load(t, ".github/workflows/publish-image.yml", &image)
	for _, name := range []string{"COSIGN_VERSION", "SYFT_VERSION", "SYFT_SHA256"} {
		if image.Env[name] == "" || image.Env[name] != wf.Env[name] {
			t.Errorf("%s: publish-image.yml says %q, release.yml %q", name, image.Env[name], wf.Env[name])
		}
	}
}

func TestE2EWorkflow_On_IsCallable(t *testing.T) {
	var wf workflow
	load(t, ".github/workflows/e2e.yml", &wf)
	for _, on := range []string{"workflow_call", "workflow_dispatch", "schedule"} {
		if _, ok := wf.On[on]; !ok {
			t.Errorf("e2e.yml lacks on.%s: it is the release's live gate, a manual run and the weekly run", on)
		}
	}
}

func TestCIWorkflow_On_IsCallable(t *testing.T) {
	var wf workflow
	load(t, ".github/workflows/ci.yml", &wf)
	if _, ok := wf.On["workflow_call"]; !ok {
		t.Error("ci.yml cannot be the release gate without on.workflow_call")
	}
}
