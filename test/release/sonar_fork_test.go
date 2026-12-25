// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package release

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// forkWorkflow, forkJob and forkStep are every key sonar-fork.yml may have:
// decoding refuses any other (container, defaults, env of a job, shell,
// continue-on-error...), so a new one has to be judged here first.
type forkWorkflow struct {
	Name        string                 `yaml:"name"`
	On          map[string]forkTrigger `yaml:"on"`
	Concurrency map[string]string      `yaml:"concurrency"`
	Permissions map[string]string      `yaml:"permissions"`
	Jobs        map[string]forkJob     `yaml:"jobs"`
}

type forkTrigger struct {
	Workflows []string `yaml:"workflows"`
	Types     []string `yaml:"types"`
}

type forkJob struct {
	Name        string            `yaml:"name"`
	Needs       []string          `yaml:"needs"`
	If          string            `yaml:"if"`
	RunsOn      string            `yaml:"runs-on"`
	Timeout     int               `yaml:"timeout-minutes"`
	Environment string            `yaml:"environment"`
	Permissions map[string]string `yaml:"permissions"`
	Outputs     map[string]string `yaml:"outputs"`
	Steps       []forkStep        `yaml:"steps"`
}

type forkStep struct {
	ID   string            `yaml:"id"`
	Name string            `yaml:"name"`
	If   string            `yaml:"if"`
	Uses string            `yaml:"uses"`
	Run  string            `yaml:"run"`
	With map[string]string `yaml:"with"`
	Env  map[string]string `yaml:"env"`
}

var (
	pinnedAction = regexp.MustCompile(`^([^@]+)@[0-9a-f]{40}$`)
	expression   = regexp.MustCompile(`\$\{\{\s*(.*?)\s*\}\}`)
)

// forkGroup is the group of runs of which only the newest stays: a new push to
// a branch of a fork cancels the run that waits for the approval of the last.
// The whole run is in it, not the job behind the approval: a push whose tests
// fail never gets to that job, and the older commit would still wait.
const forkGroup = "sonar-fork-${{ github.event.workflow_run.head_repository.id }}-${{ github.event.workflow_run.head_branch }}"

// forkExpressions are the expressions sonar-fork.yml may hold outside
// forkGroup: values of GitHub's and the two outputs scripts/sonar-fork.sh
// checked. Nothing of the event is among them, because the fork writes its
// branch name and its run.
var forkExpressions = []string{
	"github.sha", "github.token", "github.workspace", "runner.temp",
	"steps.check.outputs.number", "steps.check.outputs.sha",
	"needs.prepare.outputs.number", "needs.prepare.outputs.sha",
	"steps.auth.outputs.sonar-token",
}

// forkJobs is what the two jobs must be, pins giving each action as sonar.yml
// uses it.
func forkJobs(pins map[string]string) map[string]forkJob {
	return map[string]forkJob{
		// Handles what the fork wrote, with a token that only reads.
		"prepare": {
			Name: "Check the fork's pull request",
			If: "github.repository == 'jmrplens/arcane-mcp' && github.event.workflow_run.event == 'pull_request' && " +
				"github.event.workflow_run.conclusion == 'success' && github.event.workflow_run.head_repository.full_name != github.repository",
			RunsOn:      "ubuntu-latest",
			Timeout:     10,
			Permissions: map[string]string{"actions": "read", "contents": "read", "pull-requests": "read"},
			Outputs:     map[string]string{"number": "${{ steps.check.outputs.number }}", "sha": "${{ steps.check.outputs.sha }}"},
			Steps: []forkStep{
				{Uses: pins["actions/checkout"], With: map[string]string{
					"ref": "${{ github.sha }}", "persist-credentials": "false",
					"sparse-checkout": "scripts/sonar-fork.sh", "sparse-checkout-cone-mode": "false",
				}},
				{
					ID: "check", Name: "Check the pull request, its tree and its coverage",
					Run: `scripts/sonar-fork.sh check "$RUNNER_TEMP/checked/coverage.out"`,
					Env: map[string]string{"GH_TOKEN": "${{ github.token }}"},
				},
				{Uses: pins["actions/upload-artifact"], If: "steps.check.outputs.number != ''", With: map[string]string{
					"name": "sonar-fork-coverage", "path": "${{ runner.temp }}/checked/coverage.out",
					// GitHub lets a job wait 30 days for an approval.
					"if-no-files-found": "error", "retention-days": "31",
				}},
			},
		},
		// Can ask for the OIDC token, so it waits for the owner's approval.
		// Its one command is main's and runs before the fork's tree is there;
		// from then on, published actions, settings from main, and the tree in
		// a directory of its own.
		"sonarcloud": {
			Name:        "SonarCloud (fork)",
			Needs:       []string{"prepare"},
			If:          "github.repository == 'jmrplens/arcane-mcp' && needs.prepare.outputs.number != ''",
			RunsOn:      "ubuntu-latest",
			Timeout:     20,
			Environment: "sonar-forks",
			Permissions: map[string]string{"contents": "read", "id-token": "write", "pull-requests": "read"},
			Steps: []forkStep{
				{Uses: pins["actions/checkout"], With: map[string]string{
					"ref": "${{ github.sha }}", "persist-credentials": "false",
					"sparse-checkout": "scripts/sonar-fork.sh\nsonar-project.properties\n", "sparse-checkout-cone-mode": "false",
				}},
				{
					Name: "Refuse an approval that came too late",
					Run:  `scripts/sonar-fork.sh confirm "$NUMBER"`,
					Env:  map[string]string{"GH_TOKEN": "${{ github.token }}", "NUMBER": "${{ needs.prepare.outputs.number }}"},
				},
				// No lfs and no submodules: the action's defaults fetch neither.
				{Uses: pins["actions/checkout"], With: map[string]string{
					"ref": "${{ needs.prepare.outputs.sha }}", "path": "fork", "fetch-depth": "0",
					"persist-credentials": "false", "allow-unsafe-pr-checkout": "true",
				}},
				{Uses: pins["actions/download-artifact"], With: map[string]string{
					"name": "sonar-fork-coverage", "path": "${{ runner.temp }}/sonar-coverage",
				}},
				{
					ID: "auth", Name: "SonarCloud token",
					Uses: pins["SonarSource/sonarqube-auth-action"], With: map[string]string{"export-env": "false"},
				},
				{
					Name: "SonarCloud scan", Uses: pins["SonarSource/sonarqube-scan-action"],
					With: map[string]string{
						"projectBaseDir": "${{ github.workspace }}/fork",
						"args": strings.Join([]string{
							// Without this one the scanner reads the fork's file.
							"-Dproject.settings=${{ github.workspace }}/sonar-project.properties",
							"-Dsonar.go.coverage.reportPaths=${{ runner.temp }}/sonar-coverage/coverage.out",
							// Without these the scan could count as main's.
							"-Dsonar.pullrequest.key=${{ needs.prepare.outputs.number }}",
							"-Dsonar.pullrequest.branch=pr-${{ needs.prepare.outputs.number }}",
							"-Dsonar.pullrequest.base=main",
							"-Dsonar.scm.revision=${{ needs.prepare.outputs.sha }}",
							// It would run build tools it finds in the tree.
							"-Dsonar.sca.enabled=false",
							// Without this one a .gitignore of the fork's hides files.
							"-Dsonar.scm.exclusions.disabled=true",
						}, " "),
					},
					Env: map[string]string{
						"SONAR_HOST_URL": "https://sonarcloud.io", "SONAR_TOKEN": "${{ steps.auth.outputs.sonar-token }}",
						"GIT_CONFIG_COUNT": "1", "GIT_CONFIG_KEY_0": "safe.bareRepository", "GIT_CONFIG_VALUE_0": "explicit",
					},
				},
			},
		},
	}
}

// sonarForkProblems says where a sonar-fork.yml is not the one that keeps a
// fork's code away from the token. sonar is sonar.yml, whose name starts it
// and whose pins it shares.
func sonarForkProblems(text, sonar string) []string {
	var wf forkWorkflow
	dec := yaml.NewDecoder(strings.NewReader(text))
	dec.KnownFields(true)
	if err := dec.Decode(&wf); err != nil {
		return []string{err.Error()}
	}
	var upstream workflow
	var named struct {
		Name string `yaml:"name"`
	}
	if err := errors.Join(yaml.Unmarshal([]byte(sonar), &upstream), yaml.Unmarshal([]byte(sonar), &named)); err != nil {
		return []string{err.Error()}
	}

	var problems []string
	same := func(what string, got, want any) {
		if !reflect.DeepEqual(got, want) {
			problems = append(problems, fmt.Sprintf("%s: %q, want %q", what, fmt.Sprint(got), fmt.Sprint(want)))
		}
	}
	pins := map[string]string{}
	for _, job := range upstream.Jobs {
		for _, s := range job.Steps {
			m := pinnedAction.FindStringSubmatch(s.Uses)
			if m == nil {
				continue
			}
			if pins[m[1]] != "" {
				same("sonar.yml's pins of "+m[1], s.Uses, pins[m[1]])
			}
			pins[m[1]] = s.Uses
		}
	}

	for _, m := range expression.FindAllStringSubmatch(strings.Replace(text, "\n  group: "+forkGroup+"\n", "\n", 1), -1) {
		if !slices.Contains(forkExpressions, m[1]) {
			problems = append(problems, fmt.Sprintf("it holds the expression %q", m[1]))
		}
	}
	same("triggers", wf.On, map[string]forkTrigger{"workflow_run": {Workflows: []string{named.Name}, Types: []string{"completed"}}})
	same("concurrency", wf.Concurrency, map[string]string{"group": forkGroup, "cancel-in-progress": "true"})
	same("default permissions", wf.Permissions, map[string]string{})
	want := forkJobs(pins)
	same("jobs", slices.Sorted(maps.Keys(wf.Jobs)), slices.Sorted(maps.Keys(want)))
	for id, w := range want {
		got := wf.Jobs[id]
		same(id+" needs", got.Needs, w.Needs)
		same(id+" condition", got.If, w.If)
		same(id+" permissions", got.Permissions, w.Permissions)
		same(id+" outputs", got.Outputs, w.Outputs)
		same(id+" environment", got.Environment, w.Environment)
		same(id+" runner", got.RunsOn, w.RunsOn)
		same(id+" name and timeout", fmt.Sprint(got.Name, got.Timeout), fmt.Sprint(w.Name, w.Timeout))
		same(id+" number of steps", len(got.Steps), len(w.Steps))
		for i := range min(len(got.Steps), len(w.Steps)) {
			same(fmt.Sprintf("%s step %d", id, i+1), got.Steps[i], w.Steps[i])
		}
	}
	return problems
}

// sonarForkWorkflow returns the text of sonar-fork.yml.
func sonarForkWorkflow(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, ".github", "workflows", "sonar-fork.yml"))
	if err != nil {
		t.Fatal(err)
	}
	return strings.ReplaceAll(string(b), "\r\n", "\n")
}

func TestSonarForkWorkflow_TokenJob_TreatsTheForkAsData(t *testing.T) {
	for _, problem := range sonarForkProblems(sonarForkWorkflow(t), sonarWorkflow(t)) {
		t.Errorf("sonar-fork.yml: %s", problem)
	}
}

// pinOf returns the first use of an action in a workflow, "name@commit", so
// that a bump of the pin needs no edit here.
func pinOf(t *testing.T, workflow, action string) string {
	t.Helper()
	pin := regexp.MustCompile(regexp.QuoteMeta(action) + `@[0-9a-f]{40}`).FindString(workflow)
	if pin == "" {
		t.Fatalf("no pinned use of %s", action)
	}
	return pin
}

// TestSonarForkProblems_EachRuleBroken_Named breaks sonar-fork.yml one rule
// at a time.
func TestSonarForkProblems_EachRuleBroken_Named(t *testing.T) {
	text, sonar := sonarForkWorkflow(t), sonarWorkflow(t)
	other := "@" + strings.Repeat("0", 40)
	const (
		checkout = "actions/checkout"
		scanner  = "SonarSource/sonarqube-scan-action"
		exchange = "SonarSource/sonarqube-auth-action"
		identity = "      id-token: write # the OIDC token SonarCloud exchanges for its own\n"
		auth     = "      - name: SonarCloud token\n"
		scanEnv  = "          SONAR_HOST_URL: https://sonarcloud.io\n"
		settings = "            -Dproject.settings=${{ github.workspace }}/sonar-project.properties\n"
		forkRef  = "          ref: ${{ needs.prepare.outputs.sha }}\n"
		gate     = "    environment: sonar-forks # waits for the owner's approval\n"
		confirm  = "      - name: Refuse an approval that came too late\n        env:\n          GH_TOKEN: ${{ github.token }}\n" +
			"          NUMBER: ${{ needs.prepare.outputs.number }}\n        run: scripts/sonar-fork.sh confirm \"$NUMBER\"\n"
	)
	for _, tt := range []struct{ name, old, new, want string }{
		{"a trigger of the pull request's", "  workflow_run:\n    workflows: [SonarCloud]\n    types: [completed]\n", "  pull_request_target: {}\n", "triggers"},
		{"a second trigger", "  workflow_run:\n", "  issue_comment: {}\n  workflow_run:\n", "triggers"},
		{"another workflow's end", "[SonarCloud]", "[CI]", "triggers"},
		{"a wider default", "permissions: {}\n", "permissions:\n  id-token: write\n", "default permissions"},
		{"no default", "permissions: {}\n", "", "default permissions"},
		{"a third job", "jobs:\n", "jobs:\n  other: {}\n", "jobs"},
		{"any repository", "    if: github.repository == 'jmrplens/arcane-mcp' && github.event.workflow_run", "    if: github.event.workflow_run", "prepare condition"},
		{"a push", " && github.event.workflow_run.event == 'pull_request'", "", "prepare condition"},
		{"a failed run", " && github.event.workflow_run.conclusion == 'success'", "", "prepare condition"},
		{"this repository's branches", " && github.event.workflow_run.head_repository.full_name != github.repository", "", "prepare condition"},
		{"the token beside the fork's artifact", "      pull-requests: read\n", "      pull-requests: read\n      id-token: write\n", "prepare permissions"},
		{"a write beside the fork's artifact", "      pull-requests: read\n", "      pull-requests: write\n", "prepare permissions"},
		{"the fork's script", "          ref: ${{ github.sha }}\n          sparse-checkout: scripts/sonar-fork.sh\n", "          ref: ${{ needs.prepare.outputs.sha }}\n          sparse-checkout: scripts/sonar-fork.sh\n", "prepare step 1"},
		{"a branch name in the shell", `"$RUNNER_TEMP/checked/coverage.out"`, `"${{ github.event.workflow_run.head_branch }}"`, `it holds the expression "github.event.workflow_run.head_branch"`},
		{"an unchecked number", "      number: ${{ steps.check.outputs.number }}\n", "      number: ${{ github.event.workflow_run.pull_requests[0].number }}\n", "prepare outputs"},
		{"an upload of the raw artifact", "/checked/coverage.out\n          if-no-files-found", "\n          if-no-files-found", "prepare step 3"},
		{"a scan that does not wait", "    needs: [prepare]\n", "", "sonarcloud needs"},
		{"a scan without a pull request", " && needs.prepare.outputs.number != ''", "", "sonarcloud condition"},
		{"no approval", gate, "", "sonarcloud environment"},
		{"an environment that waits for nobody", gate, "    environment: release-rehearsal\n", "sonarcloud environment"},
		{"an artifact gone before the approval", "retention-days: 31", "retention-days: 1", "prepare step 3"},
		{"a late approval", confirm, "", "sonarcloud number of steps"},
		{"a late approval that is only noted", confirm, confirm + "        continue-on-error: true\n", "field continue-on-error not found"},
		{"a wider token job", identity, identity + "      actions: write\n", "sonarcloud permissions"},
		{"no OIDC token", identity, "", "sonarcloud permissions"},
		{"another runner", "    runs-on: ubuntu-latest\n    timeout-minutes: 20\n", "    runs-on: self-hosted\n    timeout-minutes: 20\n", "sonarcloud runner"},
		{"no time limit", "    timeout-minutes: 10\n", "", "prepare name and timeout"},
		{"a container", "    timeout-minutes: 20\n", "    timeout-minutes: 20\n    container: alpine\n", "field container not found"},
		{"a job environment", "    timeout-minutes: 20\n", "    timeout-minutes: 20\n    env: {NODE_OPTIONS: --require=./fork/x.js}\n", "field env not found"},
		{"a group two forks share", "sonar-fork-${{ github.event.workflow_run.head_repository.id }}-", "sonar-fork-", "concurrency"},
		{"an older commit that still waits", "  cancel-in-progress: true\n", "", "concurrency"},
		{"a branch name outside the group", "name: SonarCloud (forks)\n", "name: SonarCloud ${{ github.event.workflow_run.head_branch }}\n", `it holds the expression "github.event.workflow_run.head_branch"`},
		{"the fork's settings", "          ref: ${{ github.sha }}\n          sparse-checkout: |\n", forkRef + "          sparse-checkout: |\n", "sonarcloud step 1"},
		{"the fork over the settings", "          path: fork\n", "          path: .\n", "sonarcloud step 3"},
		{"the fork's submodules", "          path: fork\n", "          path: fork\n          submodules: true\n", "sonarcloud step 3"},
		{"the fork's LFS files", "          path: fork\n", "          path: fork\n          lfs: true\n", "sonarcloud step 3"},
		{"a moving head", forkRef + "          path: fork\n", "          ref: refs/pull/${{ needs.prepare.outputs.number }}/head\n          path: fork\n", "sonarcloud step 3"},
		{"the unchecked artifact", "          name: sonar-fork-coverage\n          path: ${{ runner.temp }}/sonar-coverage\n", "          name: sonar-coverage\n          path: ${{ runner.temp }}/sonar-coverage\n", "sonarcloud step 4"},
		{"a command beside the token", auth, "      - run: make -C fork\n" + auth, "sonarcloud number of steps"},
		{"an action of the fork's", auth, "      - uses: ./fork/action\n" + auth, "sonarcloud number of steps"},
		{"an exported token", "export-env: false", "export-env: true", "sonarcloud step 5"},
		{"the fork's own settings file", settings, "", "sonarcloud step 6"},
		{"a scan that counts as main's", "            -Dsonar.pullrequest.key=${{ needs.prepare.outputs.number }}\n", "", "sonarcloud step 6"},
		{"a check on another commit", "            -Dsonar.scm.revision=${{ needs.prepare.outputs.sha }}\n", "", "sonarcloud step 6"},
		{"a branch name in the arguments", "branch=pr-${{ needs.prepare.outputs.number }}", "branch=${{ github.event.workflow_run.head_branch }}", `it holds the expression "github.event.workflow_run.head_branch"`},
		{"build tools of the tree", "            -Dsonar.sca.enabled=false\n", "", "sonarcloud step 6"},
		{"the fork's ignore rules", "            -Dsonar.scm.exclusions.disabled=true\n", "", "sonarcloud step 6"},
		{"a stored secret", "${{ steps.auth.outputs.sonar-token }}", "${{ secrets.SONAR_TOKEN }}", `it holds the expression "secrets.SONAR_TOKEN"`},
		{"another server", scanEnv, "          SONAR_HOST_URL: https://example.org\n", "sonarcloud step 6"},
		{"repositories inside the tree", "GIT_CONFIG_VALUE_0: explicit", "GIT_CONFIG_VALUE_0: all", "sonarcloud step 6"},
		{"another version of the scanner", pinOf(t, text, scanner), scanner + other, "sonarcloud step 6"},
		{"a tag", pinOf(t, text, exchange), exchange + "@v1", "sonarcloud step 5"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if n := strings.Count(text, tt.old); n != 1 {
				t.Fatalf("sonar-fork.yml has %q %d times, want once", tt.old, n)
			}
			got := sonarForkProblems(strings.Replace(text, tt.old, tt.new, 1), sonar)
			if !strings.Contains(strings.Join(got, "\n"), tt.want) {
				t.Errorf("problems %q, want one saying %q", got, tt.want)
			}
		})
	}
	for _, tt := range []struct{ name, old, new, want string }{
		{"a renamed sonar.yml", "\nname: SonarCloud\n", "\nname: Sonar\n", "triggers"},
		{"two pins in sonar.yml", pinOf(t, sonar, checkout), checkout + other, "sonar.yml's pins of actions/checkout"},
		{"a scanner sonar.yml bumped alone", pinOf(t, sonar, scanner), scanner + other, "sonarcloud step 6"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := sonarForkProblems(text, strings.Replace(sonar, tt.old, tt.new, 1))
			if !strings.Contains(strings.Join(got, "\n"), tt.want) {
				t.Errorf("problems %q, want one saying %q", got, tt.want)
			}
		})
	}
}

// stubGH answers scripts/sonar-fork.sh from the files of $STUB_DIR, and fails
// as gh does when there is none. It knows only the exact calls the script
// needs. A line of pulls.json is a page, and only --paginate gets more than
// the first. Without recursive=1 GitHub lists the top of a tree alone and
// still says that nothing is missing: the stub refuses that call.
const stubGH = `#!/usr/bin/env bash
echo "$*" >> "$STUB_DIR/calls"
repo=repos/jmrplens/arcane-mcp
case "$*" in
  "api --paginate $repo/pulls?state=open&per_page=100") cat "$STUB_DIR/pulls.json" ;;
  "api $repo/pulls?state=open&per_page=100") head -n 1 "$STUB_DIR/pulls.json" ;;
  "api $repo/git/trees/` + forkSHA + `?recursive=1") cat "$STUB_DIR/tree.json" ;;
  "api $repo/actions/runs/99/artifacts?name=sonar-coverage&per_page=100") cat "$STUB_DIR/artifacts.json" ;;
  "api $repo/actions/artifacts/"[0-9]*"/zip") cat "$STUB_DIR/coverage.zip" ;;
  "api $repo/environments/sonar-forks") cat "$STUB_DIR/environment.json" ;;
  "api $repo/environments/sonar-forks/deployment-branch-policies") cat "$STUB_DIR/branches.json" ;;
  *) exit 1 ;;
esac
`

// askedPulls is the call that lists every open pull request, whatever its base.
const askedPulls = "api --paginate repos/jmrplens/arcane-mcp/pulls?state=open&per_page=100\n"

const (
	forkSHA   = "0123456789abcdef0123456789abcdef01234567"
	forkPull  = `{"number": 7, "base": {"ref": "main", "repo": {"id": 1}}, "head": {"sha": "` + forkSHA + `", "ref": "fix", "repo": {"id": 42}}}`
	ownPull   = `{"number": 12, "base": {"ref": "main", "repo": {"id": 1}}, "head": {"sha": "` + forkSHA + `", "ref": "feat/x", "repo": {"id": 1}}}`
	forkEvent = `{"workflow_run": {"id": 99, "head_sha": "` + forkSHA + `", "head_branch": "fix", "head_repository": {"id": 42}}}`
	// What GitHub answers once docs/repository-settings.md's commands ran.
	forkGate = `{"name": "sonar-forks", "protection_rules": [{"type": "required_reviewers", "prevent_self_review": false, ` +
		`"reviewers": [{"type": "User", "reviewer": {"login": "jmrplens", "id": 28966312}}]}, {"type": "branch_policy"}], ` +
		`"deployment_branch_policy": {"protected_branches": false, "custom_branch_policies": true}}`
	forkSummary = "### SonarCloud waits for an approval: pull request #7\n\n" +
		"- Pull request: [#7](https://github.com/jmrplens/arcane-mcp/pull/7)\n" +
		"- Head commit: [`" + forkSHA + "`](https://github.com/jmrplens/arcane-mcp/pull/7/commits/" + forkSHA + ")\n" +
		"- Everything it changes, at that commit: [main...0123456789ab](https://github.com/jmrplens/arcane-mcp/compare/main..." + forkSHA + ")"
	forkBranches = `{"total_count": 1, "branch_policies": [{"id": 1, "name": "main", "type": "branch"}]}`
	forkTree     = `{"truncated": false, "tree": [{"path": "go.mod", "mode": "100644"}, {"path": "cmd", "mode": "040000"}]}`
	forkProfile  = "mode: set\ngithub.com/jmrplens/arcane-mcp/v3/cmd/arcane-mcp/main.go:10.13,12.2 1 0\ngithub.com/jmrplens/arcane-mcp/v3/internal/x/y_z.go:1.1,2.3 14 1\n"
)

// zipMember is a file of an archive, in its order.
type zipMember struct{ name, body string }

// zipOf returns an archive of the members, their names as given.
func zipOf(t *testing.T, members ...zipMember) string {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for _, m := range members {
		w, err := z.Create(m.name)
		if err == nil {
			_, err = w.Write([]byte(m.body))
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// forkRun is what one run of scripts/sonar-fork.sh did.
type forkRun struct {
	output, outputs, calls string   // what it printed, GITHUB_OUTPUT, its calls of gh
	summary                string   // GITHUB_STEP_SUMMARY
	profile                string   // the coverage file, "" when it wrote none
	left                   []string // every other file it left, by path
	passed                 bool
}

// sonarForkScript returns the script with its two limits lowered to 1 MiB and
// 4 MiB, and skips the test where it cannot run.
func sonarForkScript(t *testing.T) string {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("the job runs on Linux")
	}
	for _, tool := range []string{"bash", "jq", "unzip"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " is not on PATH")
		}
	}
	script, err := os.ReadFile(filepath.Join(root, "scripts", "sonar-fork.sh"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(script)
	for limit, lowered := range map[string]string{"max_archive=67108864": "max_archive=1048576", "max_profile=536870912": "max_profile=4194304"} {
		if strings.Count(text, "\n"+limit+"\n") != 1 {
			t.Fatalf("scripts/sonar-fork.sh does not set %s", limit)
		}
		text = strings.Replace(text, limit, lowered, 1)
	}
	return text
}

// writeExecutables writes files, by their path under dir.
func writeExecutables(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o700); err != nil {
			t.Fatal(err)
		}
	}
}

// contents returns what dir holds, by path under it.
func contents(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		b, err := os.ReadFile(path)
		files[rel] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// checkFork runs the script's check on the answers of a good run with others
// in their place ("" removes one).
func checkFork(t *testing.T, others map[string]string) forkRun {
	t.Helper()
	return runSonarFork(t, others, "check", "out/coverage.out")
}

// runSonarFork is checkFork with the script's arguments given.
func runSonarFork(t *testing.T, others map[string]string, args ...string) forkRun {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		"bin/gh": stubGH, "sonar-fork.sh": sonarForkScript(t), "tmp/keep": "x",
		"event.json": forkEvent, "pulls.json": "[" + forkPull + "]", "tree.json": forkTree,
		"artifacts.json": `{"artifacts": [{"id": 5, "name": "sonar-coverage", "expired": false}]}`,
		"coverage.zip":   zipOf(t, zipMember{"coverage.out", forkProfile}), "environment.json": forkGate, "branches.json": forkBranches,
	}
	maps.Copy(files, others)
	maps.DeleteFunc(files, func(_, body string) bool { return body == "" })
	writeExecutables(t, dir, files)
	cmd := exec.CommandContext(t.Context(), "bash", append([]string{filepath.Join(dir, "sonar-fork.sh")}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "PATH="+filepath.Join(dir, "bin")+string(os.PathListSeparator)+os.Getenv("PATH"),
		"STUB_DIR="+dir, "TMPDIR="+filepath.Join(dir, "tmp"), "GITHUB_REPOSITORY=jmrplens/arcane-mcp",
		"GITHUB_EVENT_PATH="+filepath.Join(dir, "event.json"), "GITHUB_OUTPUT="+filepath.Join(dir, "outputs"),
		"GITHUB_STEP_SUMMARY="+filepath.Join(dir, "summary"))
	out, runErr := cmd.CombinedOutput()
	if _, exited := errors.AsType[*exec.ExitError](runErr); runErr != nil && !exited {
		t.Fatal(runErr)
	}
	after := contents(t, dir)
	got := forkRun{output: string(out), outputs: after["outputs"], calls: after["calls"], summary: after["summary"], profile: after["out/coverage.out"], passed: runErr == nil}
	for name := range files {
		delete(after, name)
	}
	delete(after, "outputs")
	delete(after, "calls")
	delete(after, "summary")
	got.left = slices.Sorted(maps.Keys(after))
	return got
}

// TestSonarForkScript_GoodRun_Resolved: the number, the commit and the
// coverage reach the token's job, whatever else the fork put beside them.
func TestSonarForkScript_GoodRun_Resolved(t *testing.T) {
	const hostile = `x'-Dsonar.projectBaseDir=/ $(touch pwned) \"; ::error::y`
	for _, tt := range []struct {
		name   string
		others map[string]string
	}{
		{"as the workflow leaves it", nil},
		{"a hostile branch name", map[string]string{
			"event.json": strings.Replace(forkEvent, `"fix"`, `"`+hostile+`"`, 1),
			"pulls.json": "[" + strings.Replace(strings.Replace(forkPull, `"fix"`, `"`+hostile+`"`, 1), "7", `7, "title": "`+hostile+`"`, 1) + "]",
		}},
		{"other pull requests", map[string]string{"pulls.json": "[" +
			strings.Replace(strings.Replace(forkPull, `"id": 42`, `"id": 43`, 1), "7", "8", 1) + "," + // another fork's
			strings.Replace(strings.Replace(forkPull, `"fix"`, `"main"`, 1), "7", "9", 1) + "," + // another branch
			strings.Replace(strings.Replace(forkPull, `"main"`, `"release"`, 1), "7", "11", 1) + "," + // the same head into another branch
			strings.Replace(ownPull, forkSHA, strings.Repeat("f", 40), 1) + "," + // this repository's, at another commit
			strings.Replace(strings.Replace(forkPull, `{"id": 42}`, "null", 1), "7", "10", 1) + "]\n" + // a deleted fork's
			"[" + forkPull + "]"}}, // the next page
		{"a forged number and paths out of the archive", map[string]string{"coverage.zip": zipOf(
			t, zipMember{"../escaped", "x"}, zipMember{"number", "1"}, zipMember{"/tmp/x/coverage.out", "x"}, zipMember{"coverage.out", forkProfile},
		)}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := checkFork(t, tt.others)
			if !got.passed || got.outputs != "number=7\nsha="+forkSHA+"\n" || got.profile != forkProfile {
				t.Errorf("passed %v, outputs %q, coverage %q:\n%s", got.passed, got.outputs, got.profile, got.output)
			}
			// What the owner approves: the pull request, the exact commit and
			// its diff at that commit, and not a word of the fork's.
			facts, advice, _ := strings.Cut(got.summary, "\n\nApproving ")
			if facts != forkSummary || strings.Contains(advice, "pwned") {
				t.Errorf("the summary is\n%s\nwant it to start with\n%s", got.summary, forkSummary)
			}
			if !slices.Equal(got.left, []string{"out/coverage.out"}) {
				t.Errorf("it left %q", got.left)
			}
			if strings.Contains(got.output, "::") {
				t.Errorf("it printed a workflow command:\n%s", got.output)
			}
		})
	}
}

// TestSonarForkScript_StartedAgain_NewestArtifact: each attempt of a run
// leaves an artifact, and an expired one or one of another name is not it.
func TestSonarForkScript_StartedAgain_NewestArtifact(t *testing.T) {
	got := checkFork(t, map[string]string{"artifacts.json": `{"artifacts": [
		{"id": 5, "name": "sonar-coverage", "expired": false}, {"id": 8, "name": "sonar-coverage", "expired": false},
		{"id": 9, "name": "sonar-coverage", "expired": true}, {"id": 10, "name": "other", "expired": false}]}`})
	if !got.passed || !strings.Contains(got.calls, "/actions/artifacts/8/zip\n") {
		t.Errorf("passed %v, asked for\n%s%s", got.passed, got.calls, got.output)
	}
}

// noPull are lists of open pull requests without the event's: closed (none is
// left), moved on to a newer commit, or not the same one.
var noPull = map[string]string{
	"none":           "[]",
	"a newer commit": "[" + strings.Replace(forkPull, forkSHA, strings.Repeat("f", 40), 1) + "]",
	"another branch": "[" + strings.Replace(forkPull, `"fix"`, `"fix2"`, 1) + "]",
	"another's fork": "[" + strings.Replace(forkPull, `"id": 42`, `"id": 43`, 1) + "]",
	"a deleted fork": "[" + strings.Replace(forkPull, `{"id": 42}`, "null", 1) + "]",
	"an id as text":  "[" + strings.Replace(forkPull, `"id": 42`, `"id": "42"`, 1) + "]",
	"another base":   "[" + strings.Replace(forkPull, `"main"`, `"release"`, 1) + "]",
}

// TestSonarForkScript_NoOpenPullRequest_NothingToDo: a head that is no longer
// one ends the run in success, before anything of the fork's is read.
func TestSonarForkScript_NoOpenPullRequest_NothingToDo(t *testing.T) {
	for name, pulls := range noPull {
		t.Run(name, func(t *testing.T) {
			got := checkFork(t, map[string]string{"pulls.json": pulls})
			if !got.passed || got.outputs+got.summary != "" || len(got.left) != 0 || !strings.Contains(got.output, "::notice::No open pull request") {
				t.Errorf("passed %v, outputs %q, left %q:\n%s", got.passed, got.outputs, got.left, got.output)
			}
			if got.calls != askedPulls {
				t.Errorf("it asked for\n%s", got.calls)
			}
		})
	}
}

// ownPullToo are lists where the event's pull request shares its commit with
// one from this repository.
var ownPullToo = map[string]string{
	"before the fork's":   "[" + ownPull + "," + forkPull + "]",
	"on the next page":    "[" + forkPull + "]\n[" + ownPull + "]",
	"into another branch": "[" + forkPull + "," + strings.Replace(ownPull, `"main"`, `"release"`, 1) + "]",
	"of the same name":    "[" + forkPull + "," + strings.Replace(ownPull, "feat/x", "fix", 1) + "]",
	"more than one":       "[" + forkPull + "," + ownPull + "," + strings.Replace(ownPull, "12", "13", 1) + "]",
}

// TestSonarForkScript_CommitOfThisRepository_NotAnalysedAgain: SonarCloud's
// check belongs to the commit, so a fork that pushes the head of a pull
// request from this repository would replace the result sonar.yml gave it.
func TestSonarForkScript_CommitOfThisRepository_NotAnalysedAgain(t *testing.T) {
	for name, pulls := range ownPullToo {
		t.Run(name, func(t *testing.T) {
			got := checkFork(t, map[string]string{"pulls.json": pulls})
			if !got.passed || got.outputs+got.summary != "" || len(got.left) != 0 || !strings.Contains(got.output, "::notice::A pull request from this repository has this commit too") {
				t.Errorf("passed %v, outputs %q, left %q:\n%s", got.passed, got.outputs, got.left, got.output)
			}
			if got.calls != askedPulls {
				t.Errorf("it asked for\n%s", got.calls)
			}
		})
	}
}

// TestSonarForkScript_UnprotectedEnvironment_Refused: GitHub creates an
// environment that a job names and nobody set up, without protection, and the
// job behind it would then start by itself. So the job before it fails, with
// nothing of the fork's read, unless the owner alone approves and only main
// can enter.
func TestSonarForkScript_UnprotectedEnvironment_Refused(t *testing.T) {
	gate := func(old, changed string) map[string]string {
		if strings.Count(forkGate, old) != 1 {
			t.Fatalf("the environment has %q %d times, want once", old, strings.Count(forkGate, old))
		}
		return map[string]string{"environment.json": strings.Replace(forkGate, old, changed, 1)}
	}
	const owner = `{"type": "User", "reviewer": {"login": "jmrplens", "id": 28966312}}`
	for name, others := range map[string]map[string]string{
		"none":                      {"environment.json": ""},
		"as GitHub creates it":      {"environment.json": `{"name": "sonar-forks", "protection_rules": [], "deployment_branch_policy": null}`, "branches.json": ""},
		"a wait and no reviewer":    gate(`"required_reviewers"`, `"wait_timer"`),
		"no reviewer":               gate(owner, ""),
		"another reviewer":          gate(`"jmrplens"`, `"someone"`),
		"a second reviewer":         gate(owner, owner+", "+strings.Replace(owner, "jmrplens", "someone", 1)),
		"a team":                    gate(owner, `{"type": "Team", "reviewer": {"slug": "jmrplens", "id": 1}}`),
		"any branch":                gate(`"custom_branch_policies": true`, `"custom_branch_policies": false`),
		"no list of branches":       {"branches.json": ""},
		"no branch":                 {"branches.json": `{"branch_policies": []}`},
		"another branch":            {"branches.json": strings.Replace(forkBranches, `"main"`, `"*"`, 1)},
		"a second branch":           {"branches.json": strings.Replace(forkBranches, "}]", `}, {"name": "x", "type": "branch"}]`, 1)},
		"a tag named as the branch": {"branches.json": strings.Replace(forkBranches, `"branch"}`, `"tag"}`, 1)},
	} {
		t.Run(name, func(t *testing.T) {
			got := checkFork(t, others)
			if got.passed || got.outputs+got.summary != "" || len(got.left) != 0 || !strings.Contains(got.output, "::error::the environment sonar-forks does not wait for the owner's approval") {
				t.Errorf("passed %v, outputs %q, left %q:\n%s", got.passed, got.outputs, got.left, got.output)
			}
			if strings.Contains(got.calls, "/git/trees/") || strings.Contains(got.calls, "/artifacts") {
				t.Errorf("it asked for\n%s", got.calls)
			}
		})
	}
}

// TestSonarForkScript_Confirm_OnlyTheApprovedCommit: an approval can come days
// after the check, so the job behind it asks again and fails unless the pull
// request is still open at the approved commit.
func TestSonarForkScript_Confirm_OnlyTheApprovedCommit(t *testing.T) {
	for name, pulls := range map[string]string{"alone": "[" + forkPull + "]", "on the next page": "[]\n[" + forkPull + "]"} {
		t.Run(name, func(t *testing.T) {
			got := runSonarFork(t, map[string]string{"pulls.json": pulls}, "confirm", "7")
			if !got.passed || got.outputs+got.summary != "" || len(got.left) != 0 || got.calls != askedPulls {
				t.Errorf("passed %v, outputs %q, left %q, asked for %q:\n%s", got.passed, got.outputs, got.left, got.calls, got.output)
			}
		})
	}
	refused := func(name, pulls, number, want string) {
		t.Run(name, func(t *testing.T) {
			got := runSonarFork(t, map[string]string{"pulls.json": pulls}, "confirm", number)
			if got.passed || got.outputs+got.summary != "" || len(got.left) != 0 || !strings.Contains(got.output, want) {
				t.Errorf("passed %v, outputs %q, left %q, want %q in\n%s", got.passed, got.outputs, got.left, want, got.output)
			}
		})
	}
	for name, pulls := range noPull {
		refused(name, pulls, "7", "::error::No open pull request into main has this head")
	}
	for name, pulls := range ownPullToo {
		refused("one from this repository "+name, pulls, "7", "::error::A pull request from this repository has this commit too")
	}
	refused("another number", "["+forkPull+"]", "8", "::error::the approval was for another pull request")
	refused("no list of pull requests", "", "7", "")
}

// TestSonarForkScript_OtherArguments_Refused: a call that says neither what to
// do nor on what does nothing.
func TestSonarForkScript_OtherArguments_Refused(t *testing.T) {
	for _, args := range [][]string{nil, {"check"}, {"confirm", ""}, {"out/coverage.out"}, {"checks", "out/coverage.out"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			got := runSonarFork(t, nil, args...)
			if got.passed || got.outputs+got.summary+got.calls != "" || len(got.left) != 0 || !strings.Contains(got.output, "::error::usage: sonar-fork.sh") {
				t.Errorf("passed %v, outputs %q, asked for %q, left %q:\n%s", got.passed, got.outputs, got.calls, got.left, got.output)
			}
		})
	}
}

// TestSonarForkScript_Refusals: anything unexpected fails, and leaves the
// token's job nothing to start from.
func TestSonarForkScript_Refusals(t *testing.T) {
	coverage := func(body string) map[string]string {
		return map[string]string{"coverage.zip": zipOf(t, zipMember{"coverage.out", body})}
	}
	line := strings.SplitAfter(forkProfile, "\n")[1]
	const (
		notCoverage = "lines that are not coverage of this module"
		notProfile  = "not a Go coverage profile"
		badEvent    = "names no workflow run of a fork's commit"
		links       = "symbolic links or submodules in the tree"
	)
	for _, tt := range []struct {
		name   string
		others map[string]string
		want   string // "" where a tool of the script's fails first
	}{
		{"a commit that is not one", map[string]string{"event.json": strings.Replace(forkEvent, forkSHA, "main?x=", 1)}, badEvent},
		{"a commit cut short", map[string]string{"event.json": strings.Replace(forkEvent, forkSHA, forkSHA[:7], 1)}, badEvent},
		{"a commit with a second line", map[string]string{"event.json": strings.Replace(forkEvent, forkSHA, forkSHA+`\nnumber=1`, 1)}, badEvent},
		{"a deleted fork", map[string]string{"event.json": strings.Replace(forkEvent, `{"id": 42}`, "null", 1)}, badEvent},
		{"two pull requests", map[string]string{"pulls.json": "[" + forkPull + "," + strings.Replace(forkPull, "7", "8", 1) + "]"}, "more than one pull request"},
		{"no list of pull requests", map[string]string{"pulls.json": ""}, ""},
		{"a symbolic link", map[string]string{"tree.json": strings.Replace(forkTree, "100644", "120000", 1)}, links + " (1)"},
		{"a symbolic link in a directory", map[string]string{"tree.json": strings.Replace(forkTree, "}]", `}, {"path": "cmd/x/link", "mode": "120000"}]`, 1)}, links + " (1)"},
		{"a submodule", map[string]string{"tree.json": strings.Replace(forkTree, "040000", "160000", 1)}, links + " (1)"},
		{"a submodule in a directory", map[string]string{"tree.json": strings.Replace(forkTree, "}]", `}, {"path": "cmd/x/module", "mode": "160000"}]`, 1)}, links + " (1)"},
		{"a tree too large to list", map[string]string{"tree.json": strings.Replace(forkTree, "false", "true", 1)}, links + " (unknown)"},
		{"a tree with no answer", map[string]string{"tree.json": ""}, ""},
		{"a tree that is not one", map[string]string{"tree.json": `{"truncated": false}`}, ""},
		{"no artifact", map[string]string{"artifacts.json": `{"artifacts": []}`}, "no sonar-coverage artifact"},
		{"an expired artifact", map[string]string{"artifacts.json": `{"artifacts": [{"id": 5, "name": "sonar-coverage", "expired": true}]}`}, "no sonar-coverage artifact"},
		{"an artifact that is not served", map[string]string{"coverage.zip": ""}, "the artifact cannot be read"},
		{"a large artifact", map[string]string{"coverage.zip": strings.Repeat("x", 2<<20)}, "the artifact is larger than 1048576 bytes"},
		{"an artifact that is no archive", map[string]string{"coverage.zip": "x"}, "the coverage in the artifact cannot be read"},
		{"an archive without the coverage", map[string]string{"coverage.zip": zipOf(t, zipMember{"x/coverage.out", forkProfile})}, "the coverage in the artifact cannot be read"},
		{"a bomb", coverage(strings.Repeat("\x00", 16<<20)), "the coverage in the artifact is larger than 4194304 bytes"},
		{"nothing", coverage(""), notProfile},
		{"no mode", coverage(line), notProfile},
		{"a mode with a tail", coverage("mode: set x\n" + line), notProfile},
		{"a mode with a zero byte", coverage("mode: set\x00\n" + line), notProfile},
		{"a second mode", coverage(forkProfile + "mode: set\n"), notCoverage},
		{"a workflow command", coverage(forkProfile + "::warning::injected\n"), notCoverage},
		{"a line after a valid one's end", coverage(strings.TrimSuffix(forkProfile, "\n") + " x\n"), notCoverage},
		{"a zero byte", coverage(forkProfile + "\x00\n"), notCoverage},
		{"another module", coverage(forkProfile + strings.Replace(line, "jmrplens", "evil", 1)), notCoverage},
		{"a path out of the module", coverage(forkProfile + strings.Replace(line, "arcane-mcp/main", "../../../main", 1)), notCoverage},
		{"a number no parser holds", coverage(forkProfile + strings.Replace(line, "10.13", "99999999999.13", 1)), notCoverage},
		// grep -q would stop at the first line and the pipe would then fail,
		// which reads as "no such line".
		{"a first line of many", coverage("mode: set\n::warning::injected\n" + strings.Repeat(line, 40000)), notCoverage},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := checkFork(t, tt.others)
			if got.passed || got.outputs+got.summary != "" || len(got.left) != 0 {
				t.Errorf("passed %v, outputs %q, left %q:\n%s", got.passed, got.outputs, got.left, got.output)
			}
			if tt.want != "" && !strings.Contains(got.output, "::error::") || !strings.Contains(got.output, tt.want) {
				t.Errorf("want %q in\n%s", tt.want, got.output)
			}
			if strings.Contains(got.output, "injected") {
				t.Errorf("it printed what the fork wrote:\n%s", got.output)
			}
		})
	}
}
