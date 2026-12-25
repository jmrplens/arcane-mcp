// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package release

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// makeRecipe returns the commands of a Makefile target's recipe, without the
// leading tab or the @ that silences make's echo.
func makeRecipe(t *testing.T, target string) []string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, "Makefile"))
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	in := false
	for line := range strings.SplitSeq(string(b), "\n") {
		switch {
		case strings.HasPrefix(line, target+":"):
			in = true
		case in && strings.HasPrefix(line, "\t"):
			out = append(out, strings.TrimPrefix(strings.TrimPrefix(line, "\t"), "@"))
		case in:
			return out
		}
	}
	return out
}

// sonarScanCondition is when the job that can ask for an OIDC token runs:
// only in this repository, and not on a pull request from a fork, which GitHub
// gives no such token.
const sonarScanCondition = "github.repository == 'jmrplens/arcane-mcp' && " +
	"(github.event_name != 'pull_request' || github.event.pull_request.head.repo.full_name == github.repository)"

// secretExpression matches an expression that reads the secrets context.
var secretExpression = regexp.MustCompile(`\$\{\{[^}]*\bsecrets\b`)

// sonarProblems says where a sonar.yml breaks its split: one job runs the
// repository's code with a read token alone, and the other, which exchanges
// the OIDC token for SonarCloud's, runs no code of the repository.
func sonarProblems(text string) []string {
	var wf workflow
	if err := yaml.Unmarshal([]byte(text), &wf); err != nil {
		return []string{err.Error()}
	}
	var problems []string
	hold := func(ok bool, format string, args ...any) {
		if !ok {
			problems = append(problems, fmt.Sprintf(format, args...))
		}
	}

	on := slices.Sorted(maps.Keys(wf.On))
	hold(slices.Equal(on, []string{"pull_request", "push"}), "it runs on %q", on)
	hold(fmt.Sprint(wf.Permissions) == "map[contents:read]", "its default permissions are %v", wf.Permissions)
	hold(!secretExpression.MatchString(text), "it reads a stored secret")
	ids := slices.Sorted(maps.Keys(wf.Jobs))
	hold(slices.Equal(ids, []string{"coverage", "sonarcloud"}), "its jobs are %q", ids)

	coverage, scan := wf.Jobs["coverage"], wf.Jobs["sonarcloud"]
	hold(maps.Equal(coverage.Permissions, map[string]string{"contents": "read"}),
		"the job that runs the tests has permissions %v", coverage.Permissions)
	hold(maps.Equal(scan.Permissions, map[string]string{"contents": "read", "id-token": "write"}),
		"the scan job has permissions %v", scan.Permissions)
	hold(slices.Equal(scan.Needs, []string{"coverage"}), "the scan job needs %q", scan.Needs)
	hold(scan.If == sonarScanCondition, "the scan job runs if %q", scan.If)

	// The scan job's steps, whole and in order: whatever is not on this list
	// (a local action, setup-node, a run block) could run repository code.
	var actions []string
	for i, s := range scan.Steps {
		hold(s.Run == "", "step %d of the scan job runs commands", i)
		name, _, _ := strings.Cut(s.Uses, "@")
		actions = append(actions, name)
	}
	if !slices.Equal(actions, []string{
		"actions/checkout", "actions/download-artifact",
		"SonarSource/sonarqube-auth-action", "SonarSource/sonarqube-scan-action",
	}) || len(coverage.Steps) == 0 {
		return append(problems, fmt.Sprintf("the scan job uses %q", actions))
	}

	// Both read the pull request's head commit, not its merge with main: a
	// fork's is scanned at it, and the coverage has to count the same lines.
	for id, checkout := range map[string]step{"coverage": coverage.Steps[0], "scan": scan.Steps[0]} {
		hold(checkout.With["ref"] == "${{ github.event.pull_request.head.sha || github.sha }}",
			"the %s job checks out %q", id, checkout.With["ref"])
	}

	auth, scanner := scan.Steps[2], scan.Steps[3]
	hold(auth.With["export-env"] == "false", "the token is exported to every later step")
	hold(auth.ID == "auth" && scanner.Env["SONAR_TOKEN"] == "${{ steps.auth.outputs.sonar-token }}",
		"the scan's token is %q, not the exchanged one", scanner.Env["SONAR_TOKEN"])

	upload, download := coverage.Steps[len(coverage.Steps)-1], scan.Steps[1]
	hold(strings.HasPrefix(upload.Uses, "actions/upload-artifact@") && upload.With["path"] == "coverage.out" &&
		upload.With["if-no-files-found"] == "error", "the coverage job does not end by uploading coverage.out")
	hold(upload.With["name"] == download.With["name"], "it uploads %q and downloads %q", upload.With["name"], download.With["name"])
	dir := download.With["path"]
	hold(strings.HasPrefix(dir, "${{ runner.temp }}/"), "the artifact is unpacked in the checkout (%q)", dir)
	hold(scanner.With["args"] == "-Dsonar.go.coverage.reportPaths="+dir+"/coverage.out",
		"the scan does not read the downloaded coverage: %q", scanner.With["args"])
	return problems
}

// sonarWorkflow returns the text of sonar.yml.
func sonarWorkflow(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, ".github", "workflows", "sonar.yml"))
	if err != nil {
		t.Fatal(err)
	}
	return strings.ReplaceAll(string(b), "\r\n", "\n")
}

func TestSonarWorkflow_TokenJob_RunsNoRepositoryCode(t *testing.T) {
	for _, problem := range sonarProblems(sonarWorkflow(t)) {
		t.Errorf("sonar.yml: %s", problem)
	}
}

// TestSonarProblems_EachRuleBroken_Named breaks sonar.yml one rule at a time.
func TestSonarProblems_EachRuleBroken_Named(t *testing.T) {
	text := sonarWorkflow(t)
	const (
		identity = "      id-token: write # the OIDC token SonarCloud exchanges for its own\n"
		auth     = "      - name: SonarCloud token\n"
		headRef  = "          ref: ${{ github.event.pull_request.head.sha || github.sha }}\n"
	)
	for _, tt := range []struct{ name, old, new, want string }{
		{"a trigger that gives forks a token", "  pull_request:\n", "  pull_request_target:\n", "it runs on"},
		{"a wider default", "permissions:\n  contents: read\n\njobs:", "permissions:\n  contents: read\n  id-token: write\n\njobs:", "its default permissions"},
		{"a stored secret", "${{ steps.auth.outputs.sonar-token }}", "${{ secrets.TOKEN }}", "reads a stored secret"},
		{"a third job", "jobs:\n", "jobs:\n  other:\n    permissions: {id-token: write}\n", "its jobs are"},
		{"the token beside the tests", "      contents: read\n    steps:", "      contents: read\n      id-token: write\n    steps:", "the job that runs the tests has permissions"},
		{"a wider scan job", identity, identity + "      pull-requests: write\n", "the scan job has permissions"},
		{"no OIDC token", identity, "", "the scan job has permissions"},
		{"a scan that does not wait", "    needs: [coverage]\n", "", "the scan job needs"},
		{"a scan of a fork", " && (github.event_name != 'pull_request' || github.event.pull_request.head.repo.full_name == github.repository)", "", "the scan job runs if"},
		{"a command beside the token", auth, "      - run: go run ./cmd/audit_dco\n" + auth, "step 2 of the scan job runs commands"},
		{"a local action beside the token", auth, "      - uses: ./.github/actions/x\n" + auth, "the scan job uses"},
		{"coverage of the merge", headRef + "          fetch-depth: 0\n", "          fetch-depth: 0\n", "the coverage job checks out"},
		{"a scan of the merge", headRef + "          # Full", "          # Full", "the scan job checks out"},
		{"an exported token", "export-env: false", "export-env: true", "exported to every later step"},
		{"a renamed exchange", "        id: auth\n", "        id: login\n", "not the exchanged one"},
		{"no coverage file", "if-no-files-found: error", "if-no-files-found: warn", "does not end by uploading"},
		{"another artifact", "          name: sonar-coverage\n          path: coverage.out", "          name: other\n          path: coverage.out", `it uploads "other"`},
		{"an artifact over the checkout", "          path: ${{ runner.temp }}/sonar-coverage\n", "          path: .\n", "unpacked in the checkout"},
		{"a scan without the coverage", "/sonar-coverage/coverage.out", "/coverage.out", "does not read the downloaded coverage"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if n := strings.Count(text, tt.old); n != 1 {
				t.Fatalf("sonar.yml has %q %d times, want once", tt.old, n)
			}
			got := sonarProblems(strings.Replace(text, tt.old, tt.new, 1))
			if !strings.Contains(strings.Join(got, "\n"), tt.want) {
				t.Errorf("problems %q, want one saying %q", got, tt.want)
			}
		})
	}
}

// TestSonarWorkflow_CoverageIsMakeCover holds sonar.yml's written-out
// coverage step to the Makefile's cover recipe: a copy nothing checked would
// let Sonar measure something make cover no longer does.
func TestSonarWorkflow_CoverageIsMakeCover(t *testing.T) {
	recipe := makeRecipe(t, "cover")
	if len(recipe) == 0 {
		t.Fatal("the Makefile has no cover recipe")
	}
	var wf workflow
	load(t, ".github/workflows/sonar.yml", &wf)
	var found bool
	for _, job := range wf.Jobs {
		for _, s := range job.Steps {
			if s.Name != "Coverage (as make cover)" {
				continue
			}
			found = true
			got := strings.Split(strings.TrimRight(s.Run, "\n"), "\n")
			if !slices.Equal(got, recipe) {
				t.Errorf("sonar.yml's coverage step runs\n%q\nbut make cover runs\n%q", got, recipe)
			}
		}
	}
	if !found {
		t.Error(`sonar.yml has no "Coverage (as make cover)" step`)
	}
}

func TestMakeRecipe_StopsAtTheNextTarget(t *testing.T) {
	if got := makeRecipe(t, "cover"); len(got) != 2 || !strings.HasPrefix(got[0], "go test ./...") {
		t.Errorf("cover recipe %q", got)
	}
	if got := makeRecipe(t, "no-such-target"); got != nil {
		t.Errorf("a missing target gave %q", got)
	}
}
