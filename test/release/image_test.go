// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package release

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// channelInputs is D29's contract: the inputs release.yml passes to every
// publish-<channel>.yml, with their types.
var channelInputs = map[string]string{
	"release_tag": "string",
	"version":     "string",
	"newest":      "boolean",
	"rehearsal":   "boolean",
	"artifact":    "string",
}

type callable struct {
	On struct {
		WorkflowCall struct {
			Inputs map[string]struct {
				Type     string `yaml:"type"`
				Required bool   `yaml:"required"`
			} `yaml:"inputs"`
			Secrets map[string]struct {
				Required bool `yaml:"required"`
			} `yaml:"secrets"`
		} `yaml:"workflow_call"`
	} `yaml:"on"`
}

func TestPublishImage_Inputs_FollowTheChannelContract(t *testing.T) {
	var wf callable
	load(t, ".github/workflows/publish-image.yml", &wf)
	call := wf.On.WorkflowCall
	if len(call.Inputs) != len(channelInputs) {
		t.Errorf("inputs = %v, want exactly %v", call.Inputs, channelInputs)
	}
	for name, typ := range channelInputs {
		if in, ok := call.Inputs[name]; !ok || in.Type != typ {
			t.Errorf("input %s: %+v, want type %s", name, in, typ)
		}
	}
	for _, name := range []string{"DOCKERHUB_USERNAME", "DOCKERHUB_TOKEN"} {
		if s, ok := call.Secrets[name]; !ok || s.Required {
			t.Errorf("secret %s must be declared and optional (Docker Hub is skipped without it)", name)
		}
	}
}

func TestReleaseWorkflow_PublishImage_CalledAfterPublishWithTheContract(t *testing.T) {
	var wf workflow
	load(t, ".github/workflows/release.yml", &wf)
	job, ok := wf.Jobs["publish-image"]
	if !ok || job.Uses != "./.github/workflows/publish-image.yml" {
		t.Fatal("release.yml does not call publish-image.yml as job publish-image")
	}
	for _, need := range []string{"preflight", "build", "publish"} {
		if !slices.Contains(job.Needs, need) {
			t.Errorf("publish-image does not need %s", need)
		}
	}
	// In a rehearsal publish is skipped, and publish-image must still run.
	if !strings.Contains(job.If, "needs.build.result == 'success'") || !strings.Contains(job.If, `"skipped"`) {
		t.Errorf("publish-image if = %q: it must run after a skipped publish (rehearsal) and a successful build", job.If)
	}
	if len(job.With) != len(channelInputs) {
		t.Errorf("with = %v, want the %d contract inputs", job.With, len(channelInputs))
	}
	for name := range channelInputs {
		if job.With[name] == "" {
			t.Errorf("publish-image is not given %s", name)
		}
	}
	if job.With["rehearsal"] != "${{ github.event_name == 'workflow_dispatch' }}" {
		t.Errorf("rehearsal = %q", job.With["rehearsal"])
	}
	if job.With["newest"] != "${{ needs.preflight.outputs.newest == 'true' }}" {
		t.Errorf("newest = %q", job.With["newest"])
	}
	secrets, ok := job.Secrets.(map[string]any)
	if !ok || len(secrets) != 2 {
		t.Errorf("secrets = %v: pass DOCKERHUB_USERNAME and DOCKERHUB_TOKEN by name, not inherit", job.Secrets)
	}
}

func TestPublishImage_Rehearsal_PushesAndSignsNothing(t *testing.T) {
	var wf workflow
	load(t, ".github/workflows/publish-image.yml", &wf)
	build := wf.Jobs["build"]
	checkImageBuildSteps(t, wf)
	sign := wf.Jobs["sign-attest"]
	if sign.If != "${{ !inputs.rehearsal }}" || !slices.Contains(sign.Needs, "build") {
		t.Error("sign-attest must follow build and never run in a rehearsal")
	}
	if build.Permissions["id-token"] != "" {
		t.Error("the job that runs the build tooling must not hold the signing identity")
	}
}

// checkImageBuildSteps holds publish-image's build job to its promises:
// no login, push or description update in a rehearsal, :latest only for the
// newest release, both platforms smoke-tested.
func checkImageBuildSteps(t *testing.T, wf workflow) {
	t.Helper()
	var push, smoke bool
	for _, s := range wf.Jobs["build"].Steps {
		p, sm := checkImageStep(t, s)
		push, smoke = push || p, smoke || sm
	}
	if !push || !smoke {
		t.Error("publish-image must smoke-test both platforms and build the multi-arch index")
	}
}

// latestOnlyIfNewest is the Tags step's guard.
var latestOnlyIfNewest = regexp.MustCompile(`if \[ "\$NEWEST" = "true" \]; then\s+echo "\$\{repo\}:\$\{VERSION%\.\*\}"\s+echo "\$\{repo\}:latest"`)

// checkImageStep checks one build step and says whether it is the
// multi-arch push and whether it smoke-tests both platforms.
func checkImageStep(t *testing.T, s step) (push, smoke bool) {
	t.Helper()
	switch {
	case strings.HasPrefix(s.Uses, "docker/login-action@"):
		if !strings.Contains(s.If, "!inputs.rehearsal") {
			t.Errorf("login %q happens in a rehearsal", s.Name)
		}
	case strings.HasPrefix(s.Uses, "docker/build-push-action@") && s.With["platforms"] == "linux/amd64,linux/arm64":
		push = true
		if s.With["push"] != "${{ !inputs.rehearsal }}" {
			t.Errorf("the multi-arch build pushes when %q", s.With["push"])
		}
		if s.With["provenance"] == "" || s.With["sbom"] != "true" {
			t.Error("the index lacks BuildKit's provenance and SBOM attestations")
		}
		if !strings.Contains(s.With["annotations"], "index:io.modelcontextprotocol.server.name=io.github.jmrplens/arcane-mcp") {
			t.Error("the index lacks the MCP server name annotation")
		}
	case strings.HasPrefix(s.Uses, "peter-evans/dockerhub-description@"):
		if !strings.Contains(s.If, "!inputs.rehearsal") || !strings.Contains(s.If, "inputs.newest") {
			t.Error("the Docker Hub description moves in a rehearsal or on a backport")
		}
	case s.Name == "Tags":
		if !latestOnlyIfNewest.MatchString(s.Run) {
			t.Error("latest and <major>.<minor> must be tagged only for the newest release")
		}
	}
	smoke = strings.Contains(s.Run, "scripts/smoke-test-image.sh") && strings.Contains(s.Run, "linux/arm64")
	return push, smoke
}

func TestDockerfile_Image_StaticNonRootLabelledAndStamped(t *testing.T) {
	b, err := os.ReadFile(filepath.Join(root, "Dockerfile"))
	if err != nil {
		t.Fatal(err)
	}
	df := string(b)
	for _, want := range []string{
		"FROM gcr.io/distroless/static-debian13:nonroot@sha256:",
		"USER 65532:65532",
		"CGO_ENABLED=0",
		"internal/version.Version=${VERSION}",
		"internal/version.Commit=${COMMIT}",
		"internal/version.Date=${BUILD_DATE}",
		`io.modelcontextprotocol.server.name="io.github.jmrplens/arcane-mcp"`,
		`org.opencontainers.image.version="${VERSION}"`,
		"COPY LICENSE THIRD_PARTY_NOTICES /usr/share/licenses/arcane-mcp/",
	} {
		if !strings.Contains(df, want) {
			t.Errorf("Dockerfile lacks %q", want)
		}
	}
	for line := range strings.SplitSeq(df, "\n") {
		if strings.HasPrefix(line, "FROM ") && !strings.Contains(line, "@sha256:") {
			t.Errorf("base image not pinned by digest: %s", line)
		}
		// The build information must keep -ldflags (see the Dockerfile).
		if !strings.HasPrefix(strings.TrimSpace(line), "#") && strings.Contains(line, "-trimpath") {
			t.Error("the image build uses -trimpath, which drops the version from the build information")
		}
	}
}

func TestDockerCI_Jobs_LintAndSmokeTest(t *testing.T) {
	var wf workflow
	load(t, ".github/workflows/docker-ci.yml", &wf)
	var hadolint, smoke bool
	for _, job := range wf.Jobs {
		for _, s := range job.Steps {
			hadolint = hadolint || strings.HasPrefix(s.Uses, "hadolint/hadolint-action@")
			smoke = smoke || strings.Contains(s.Run, "scripts/smoke-test-image.sh")
		}
	}
	if !hadolint || !smoke {
		t.Error("docker-ci.yml must run hadolint and the smoke test")
	}
	var raw struct {
		On map[string]struct {
			Paths []string `yaml:"paths"`
		} `yaml:"on"`
	}
	data, err := os.ReadFile(filepath.Join(root, ".github", "workflows", "docker-ci.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if parseErr := yaml.Unmarshal(data, &raw); parseErr != nil {
		t.Fatal(parseErr)
	}
	if !slices.Contains(raw.On["pull_request"].Paths, "Dockerfile") {
		t.Error("docker-ci.yml does not run on pull requests that touch the Dockerfile")
	}
}

func TestDockerHubDescription_Size_FitsTheLimit(t *testing.T) {
	b, err := os.ReadFile(filepath.Join(root, "docker", "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	// Docker Hub refuses a full description over 25,000 characters.
	if n := len([]rune(string(b))); n == 0 || n > 25000 {
		t.Errorf("docker/README.md has %d characters", n)
	}
}
