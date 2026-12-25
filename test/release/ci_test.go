// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package release

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// pullRequestOnly is the condition of the jobs of ci.yml that judge what a
// pull request brings; every other run skips them.
const pullRequestOnly = "github.event_name == 'pull_request'"

// ciJob is what these tests read of a workflow's job.
type ciJob struct {
	If              string            `yaml:"if"`
	Permissions     any               `yaml:"permissions"`
	Environment     any               `yaml:"environment"`
	ContinueOnError any               `yaml:"continue-on-error"`
	Env             map[string]string `yaml:"env"`
	Steps           []ciStep          `yaml:"steps"`
}

type ciStep struct {
	If              string            `yaml:"if"`
	Uses            string            `yaml:"uses"`
	Run             string            `yaml:"run"`
	ContinueOnError any               `yaml:"continue-on-error"`
	Env             map[string]string `yaml:"env"`
}

type ciWorkflow struct {
	On          map[string]any   `yaml:"on"`
	Permissions any              `yaml:"permissions"`
	Jobs        map[string]ciJob `yaml:"jobs"`
}

// TestCIVerdict_NeedsEveryJob holds the check a ruleset requires to every
// other job of ci.yml: one it does not need, or one that hides its failure,
// could be red under a green verdict.
func TestCIVerdict_NeedsEveryJob(t *testing.T) {
	var needed struct {
		Jobs struct {
			Verdict struct {
				Needs []string `yaml:"needs"`
			} `yaml:"verdict"`
		} `yaml:"jobs"`
	}
	load(t, ".github/workflows/ci.yml", &needed)
	var wf ciWorkflow
	load(t, ".github/workflows/ci.yml", &wf)
	verdict, ok := wf.Jobs["verdict"]
	if !ok {
		t.Fatal("ci.yml has no verdict job")
	}
	if verdict.If != "always()" {
		t.Errorf("verdict if = %q, want always(): a skipped verdict counts as passed", verdict.If)
	}
	for name, job := range wf.Jobs {
		if job.ContinueOnError != nil || slices.ContainsFunc(job.Steps, func(s ciStep) bool { return s.ContinueOnError != nil }) {
			t.Errorf("job %s has continue-on-error, so its result hides a failure", name)
		}
	}
	delete(wf.Jobs, "verdict")
	others := slices.Sorted(maps.Keys(wf.Jobs))
	needs := slices.Sorted(slices.Values(needed.Jobs.Verdict.Needs))
	if !slices.Equal(needs, others) {
		t.Errorf("verdict needs %q, want every other job %q", needs, others)
	}
}

// verdictJobs returns the verdict's step and the other jobs of ci.yml: those
// that always run and those that run on pull requests alone. It skips the test
// where the step's script cannot run.
func verdictJobs(t *testing.T) (step ciStep, always, onPullRequests []string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the job runs on Linux")
	}
	for _, tool := range []string{"bash", "jq"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " is not on PATH")
		}
	}
	var wf ciWorkflow
	load(t, ".github/workflows/ci.yml", &wf)
	verdict := wf.Jobs["verdict"]
	if len(verdict.Steps) != 1 {
		t.Fatalf("the verdict job has %d steps, want one", len(verdict.Steps))
	}
	delete(wf.Jobs, "verdict")
	for _, name := range slices.Sorted(maps.Keys(wf.Jobs)) {
		switch wf.Jobs[name].If {
		case "":
			always = append(always, name)
		case pullRequestOnly:
			onPullRequests = append(onPullRequests, name)
		default:
			t.Errorf("job %s runs on a condition the verdict does not know: %q", name, wf.Jobs[name].If)
		}
	}
	if len(always) == 0 || len(onPullRequests) == 0 {
		t.Fatalf("jobs %q and %q: nothing to try", always, onPullRequests)
	}
	return verdict.Steps[0], always, onPullRequests
}

// runVerdict runs the verdict's script on a needs context.
func runVerdict(t *testing.T, script, event, needs string) (output string, passed bool) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "bash", "-e", "-c", script)
	cmd.Env = append(os.Environ(), "RESULTS="+needs, "EVENT="+event)
	out, err := cmd.CombinedOutput()
	return string(out), err == nil
}

// needsContext is what toJSON(needs) gives when every job ended in success
// but those in others.
func needsContext(t *testing.T, jobs []string, others map[string]string) string {
	t.Helper()
	needs := map[string]map[string]any{}
	for _, name := range jobs {
		needs[name] = map[string]any{"result": "success", "outputs": map[string]any{}}
	}
	for name, result := range others {
		needs[name]["result"] = result
	}
	b, err := json.Marshal(needs)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// verdictCase is a run whose jobs all succeeded but others.
type verdictCase struct {
	others map[string]string
	passes bool
}

// verdictCases tries each job skipped, the ones for pull requests also
// together, and one of each kind with every other result. maySkip says
// whether the event is one that skips the jobs for pull requests.
func verdictCases(always, onPullRequests []string, maySkip bool) []verdictCase {
	together := map[string]string{}
	cases := []verdictCase{{nil, true}, {together, maySkip}}
	for _, name := range always {
		cases = append(cases, verdictCase{map[string]string{name: "skipped"}, false})
	}
	for _, name := range onPullRequests {
		together[name] = "skipped"
		cases = append(cases, verdictCase{map[string]string{name: "skipped"}, maySkip})
	}
	for _, result := range []string{"failure", "cancelled", ""} {
		cases = append(cases, verdictCase{map[string]string{always[0]: result}, false},
			verdictCase{map[string]string{onPullRequests[0]: result}, false})
	}
	return cases
}

// TestCIVerdict_Script_DecidesByResultAndEvent runs the job's script on what
// GitHub puts in the needs context. A release gate's event is the caller's:
// the tag push or, in a rehearsal, the dispatch.
func TestCIVerdict_Script_DecidesByResultAndEvent(t *testing.T) {
	step, always, onPullRequests := verdictJobs(t)
	if step.Env["RESULTS"] != "${{ toJSON(needs) }}" || step.Env["EVENT"] != "${{ github.event_name }}" {
		t.Errorf("the verdict step's env is %q", step.Env)
	}
	for _, event := range []string{"pull_request", "push", "workflow_dispatch"} {
		for _, c := range verdictCases(always, onPullRequests, event != "pull_request") {
			t.Run(fmt.Sprintf("%s %v", event, c.others), func(t *testing.T) {
				needs := needsContext(t, slices.Concat(always, onPullRequests), c.others)
				out, passed := runVerdict(t, step.Run, event, needs)
				if passed != c.passes || strings.Contains(out, "::error::") == c.passes {
					t.Errorf("passed %v, want %v:\n%s", passed, c.passes, out)
				}
				for name, result := range c.others {
					if !strings.Contains(out, name+": "+result+"\n") {
						t.Errorf("the output does not say %s: %s:\n%s", name, result, out)
					}
				}
			})
		}
	}
}

// TestCIVerdict_NoResults_Fails: a needs context that names no job is no
// proof that any passed.
func TestCIVerdict_NoResults_Fails(t *testing.T) {
	step, _, _ := verdictJobs(t)
	for _, needs := range []string{"", "{}", "null"} {
		t.Run("needs "+needs, func(t *testing.T) {
			if out, passed := runVerdict(t, step.Run, "push", needs); passed {
				t.Errorf("passed with no result:\n%s", out)
			}
		})
	}
}

var (
	secretRef   = regexp.MustCompile(`secrets\.(\w+)`)
	variableSet = regexp.MustCompile(`^vars\.[A-Z_]+ == 'true'$`)
	// The repository and only conjunctions after it: an "||" outside
	// parentheses could make the condition true in a copy.
	onlyHere = regexp.MustCompile(`^github\.repository == 'jmrplens/arcane-mcp'(?: && (?:[^()|]+|\([^()]*\)))*$`)
)

// onlyIdentity reports whether id-token is the only write a permissions block
// grants: it changes nothing in the repository, and lets the job prove which
// repository it runs in to a service that already knows this one.
func onlyIdentity(permissions any) bool {
	p, ok := permissions.(map[string]any)
	if !ok || p["id-token"] != "write" {
		return false
	}
	rest := maps.Clone(p)
	delete(rest, "id-token")
	return !writes(rest)
}

// writes reports whether a permissions block grants any write.
func writes(permissions any) bool {
	switch p := permissions.(type) {
	case string:
		return p != "read-all"
	case map[string]any:
		for _, access := range p {
			if access == "write" {
				return true
			}
		}
	}
	return false
}

// pushesToMain returns the workflows a push starts, by file name, release.yml
// left out: it must run on tags alone and every other one on main alone, never
// on a branch that also has a pull request, which would run it twice.
func pushesToMain(t *testing.T) map[string]ciWorkflow {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(root, ".github", "workflows", "*.y*ml"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no workflows (%v)", err)
	}
	found := map[string]ciWorkflow{}
	for _, file := range files {
		name := filepath.Base(file)
		var wf ciWorkflow
		load(t, ".github/workflows/"+name, &wf)
		push, runs := wf.On["push"]
		if !runs {
			continue
		}
		var got map[string]any
		if filters, ok := push.(map[string]any); ok {
			got = maps.Clone(filters)
			delete(got, "paths")
		}
		want := "map[branches:[main]]"
		if name == "release.yml" {
			want = "map[tags:[v*]]"
		} else {
			found[name] = wf
		}
		if fmt.Sprint(got) != want {
			t.Errorf("%s runs on pushes to %v, want %s", name, got, want)
		}
	}
	return found
}

// environmentNames returns the environments a job may name: a name, the name
// of a mapping, or each value an expression can give (`x && 'a' || 'b'`).
func environmentNames(environment any) []string {
	if m, ok := environment.(map[string]any); ok {
		environment = m["name"]
	}
	text, _ := environment.(string)
	if !strings.Contains(text, "${{") {
		return []string{text}
	}
	var names []string
	for _, m := range environmentValue.FindAllStringSubmatch(text, -1) {
		names = append(names, m[1])
	}
	return names
}

var environmentValue = regexp.MustCompile(`(?:&&|\|\|) '([^']+)'`)

func TestEnvironmentNames(t *testing.T) {
	for _, tt := range []struct {
		environment any
		want        []string
	}{
		{"release", []string{"release"}},
		{map[string]any{"name": "github-pages", "url": "x"}, []string{"github-pages"}},
		{"${{ github.event_name == 'push' && 'release' || 'rehearsal' }}", []string{"release", "rehearsal"}},
		{"${{ inputs.name }}", nil},
	} {
		if got := environmentNames(tt.environment); !slices.Equal(got, tt.want) {
			t.Errorf("environmentNames(%v) = %q, want %q", tt.environment, got, tt.want)
		}
	}
}

// TestWorkflows_Environments_InRepositorySettings: GitHub creates an
// environment that a job names and nobody set up, with no protection, so each
// one has to be in the list the maintainer sets up, and nothing else.
func TestWorkflows_Environments_InRepositorySettings(t *testing.T) {
	page, err := os.ReadFile(filepath.Join(root, "docs", "repository-settings.md"))
	if err != nil {
		t.Fatal(err)
	}
	_, table, _ := strings.Cut(strings.ReplaceAll(string(page), "\r\n", "\n"), "\n| Environment |")
	table, _, _ = strings.Cut(table, "\n\n")
	var listed []string
	for _, m := range regexp.MustCompile("(?m)^\\| `([^`]+)` \\|").FindAllStringSubmatch(table, -1) {
		listed = append(listed, m[1])
	}
	files, err := filepath.Glob(filepath.Join(root, ".github", "workflows", "*.y*ml"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no workflows (%v)", err)
	}
	var named []string
	for _, file := range files {
		var wf ciWorkflow
		load(t, ".github/workflows/"+filepath.Base(file), &wf)
		for id, job := range wf.Jobs {
			if job.Environment == nil {
				continue
			}
			names := environmentNames(job.Environment)
			if len(names) == 0 {
				t.Errorf("%s: job %s names an environment this test cannot read: %v", filepath.Base(file), id, job.Environment)
			}
			named = append(named, names...)
		}
	}
	slices.Sort(named)
	slices.Sort(listed)
	if named = slices.Compact(named); !slices.Equal(named, listed) {
		t.Errorf("the workflows name the environments %q and docs/repository-settings.md lists %q", named, listed)
	}
}

// guardProblem says what is wrong with when a job runs, or nothing: one that
// writes to the repository or enters an environment waits for a repository
// variable, and one that only proves its identity to a service waits for one
// too or runs in this repository alone.
func guardProblem(job ciJob) string {
	switch {
	case variableSet.MatchString(job.If):
		return ""
	case onlyIdentity(job.Permissions) && job.Environment == nil:
		if onlyHere.MatchString(job.If) {
			return ""
		}
		return fmt.Sprintf("it proves its identity to a service in any repository (if: %q)", job.If)
	case writes(job.Permissions) || job.Environment != nil:
		return fmt.Sprintf("it writes or enters an environment without waiting for a repository variable (if: %q)", job.If)
	}
	return ""
}

// setupProblems says what a job needs that a new repository does not have: it
// has to be guarded (guardProblem), and a step beside a secret waits for the
// secret, which only the job's env can hand to its condition.
func setupProblems(job ciJob) []string {
	var problems []string
	if problem := guardProblem(job); problem != "" {
		problems = append(problems, problem)
	}
	for name, value := range job.Env {
		if !secretRef.MatchString(value) {
			continue
		}
		if value != "${{ secrets."+name+" }}" {
			problems = append(problems, "it reads a secret under another name: "+value)
		}
		for i, s := range job.Steps {
			if s.If != "env."+name+" != ''" && !strings.HasPrefix(s.Uses, "actions/checkout@") {
				problems = append(problems, fmt.Sprintf("step %d runs without the secret %s", i, name))
			}
		}
	}
	for i, s := range job.Steps {
		for _, value := range s.Env {
			if secretRef.MatchString(value) && value != "${{ secrets.GITHUB_TOKEN }}" {
				problems = append(problems, fmt.Sprintf("step %d reads %s itself, which no condition can test", i, value))
			}
		}
	}
	return problems
}

// TestWorkflows_PushToMain_NeedsNoSetup is the first push to a repository
// with no secret, no variable and no Pages site: what it starts publishes
// nothing, and skips what it cannot do instead of failing.
func TestWorkflows_PushToMain_NeedsNoSetup(t *testing.T) {
	found := pushesToMain(t)
	for _, name := range []string{"ci.yml", "docs-ci.yml", "fuzz.yml", "pages.yml"} {
		if _, ok := found[name]; !ok {
			t.Errorf("%s does not run on a push to main", name)
		}
	}
	var waiting []string
	for name, wf := range found {
		if writes(wf.Permissions) || wf.Permissions == nil {
			t.Errorf("%s does not hold its jobs to a read token by default", name)
		}
		for id, job := range wf.Jobs {
			for _, problem := range setupProblems(job) {
				t.Errorf("%s: job %s: %s", name, id, problem)
			}
			if variableSet.MatchString(job.If) {
				waiting = append(waiting, name+" "+id)
			}
		}
	}
	slices.Sort(waiting)
	want := []string{"codeql.yml analyze", "pages.yml deploy", "scorecard.yml analysis", "scorecard.yml code-scanning"}
	if !slices.Equal(waiting, want) {
		t.Errorf("jobs waiting for a repository variable: %q, want %q", waiting, want)
	}
}

// TestPages_IndexNow_ListsBeforeTheDeployAndSendsAfter: every break here is
// silent. A list made after the upload leaves its manifest out of the site,
// one sent before the deploy names pages that are not live, and a value that
// is not handed on is an empty list.
func TestPages_IndexNow_ListsBeforeTheDeployAndSendsAfter(t *testing.T) {
	type job struct {
		Needs   any               `yaml:"needs"`
		Outputs map[string]string `yaml:"outputs"`
		Steps   []struct {
			ID     string `yaml:"id"`
			ciStep `yaml:",inline"`
		} `yaml:"steps"`
	}
	var wf struct {
		Jobs struct {
			Build    job `yaml:"build"`
			IndexNow job `yaml:"indexnow"`
		} `yaml:"jobs"`
	}
	load(t, ".github/workflows/pages.yml", &wf)
	list, upload := -1, -1
	for i, s := range wf.Jobs.Build.Steps {
		if s.ID == "indexnow" {
			list = i
			if s.Env["INDEXNOW_ALL"] != "${{ inputs.indexnow_all }}" {
				t.Errorf("the list does not read the dispatch input: %q", s.Env)
			}
		}
		if strings.HasPrefix(s.Uses, "actions/upload-pages-artifact@") {
			upload = i
		}
	}
	if list < 0 || upload < list {
		t.Errorf("the list is step %d and the upload step %d, want the list first", list, upload)
	}
	if got := wf.Jobs.Build.Outputs["indexnow_urls"]; got != "${{ steps.indexnow.outputs.urls }}" {
		t.Errorf("build gives indexnow_urls = %q", got)
	}
	if got := fmt.Sprint(wf.Jobs.IndexNow.Needs); got != "[build deploy]" {
		t.Errorf("indexnow needs %s, want [build deploy]", got)
	}
	steps := wf.Jobs.IndexNow.Steps
	if got := steps[len(steps)-1].Env["URLS"]; got != "${{ needs.build.outputs.indexnow_urls }}" {
		t.Errorf("indexnow sends %q", got)
	}
}

// TestSetupProblems_UnguardedJobs_Named tries the rule on jobs no workflow
// here has.
func TestSetupProblems_UnguardedJobs_Named(t *testing.T) {
	const token = "${{ secrets.TOKEN }}"
	for _, tt := range []struct {
		name, want string
		job        ciJob
	}{
		{"a write", "without waiting for a repository variable", ciJob{Permissions: map[string]any{"pages": "write"}}},
		{"write-all", "without waiting for a repository variable", ciJob{Permissions: "write-all"}},
		{"an environment", "without waiting for a repository variable", ciJob{Environment: "release", If: "github.ref == 'refs/heads/main'"}},
		{"an identity in any repository", "in any repository", ciJob{Permissions: map[string]any{"id-token": "write"}, If: "github.event_name == 'push'"}},
		{"an identity with a way round the repository", "in any repository", ciJob{Permissions: map[string]any{"id-token": "write"}, If: "github.repository == 'jmrplens/arcane-mcp' && github.event_name == 'push' || github.event_name == 'pull_request'"}},
		{"an identity with a way round after a group", "in any repository", ciJob{Permissions: map[string]any{"id-token": "write"}, If: "github.repository == 'jmrplens/arcane-mcp' && (github.event_name == 'push') || github.event_name == 'pull_request'"}},
		{"an identity beside a write", "without waiting for a repository variable", ciJob{Permissions: map[string]any{"id-token": "write", "pages": "write"}, If: "github.repository == 'jmrplens/arcane-mcp'"}},
		{"an identity in an environment", "without waiting for a repository variable", ciJob{Permissions: map[string]any{"id-token": "write"}, Environment: "release", If: "github.repository == 'jmrplens/arcane-mcp'"}},
		{"another name", "under another name", ciJob{Env: map[string]string{"T": token}}},
		{"a step without the condition", "step 0 runs without the secret TOKEN", ciJob{Env: map[string]string{"TOKEN": token}, Steps: []ciStep{{Run: "true"}}}},
		{"a secret in a step", "which no condition can test", ciJob{Steps: []ciStep{{Env: map[string]string{"TOKEN": token}}}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := setupProblems(tt.job); !strings.Contains(strings.Join(got, "\n"), tt.want) {
				t.Errorf("problems %q, want one saying %q", got, tt.want)
			}
		})
	}
	for _, job := range []ciJob{
		{
			If: "vars.TOKEN_ENABLED == 'true'", Permissions: map[string]any{"pages": "write"}, Environment: "site",
			Env:   map[string]string{"TOKEN": token},
			Steps: []ciStep{{Uses: "actions/checkout@x"}, {If: "env.TOKEN != ''", Env: map[string]string{"G": "${{ secrets.GITHUB_TOKEN }}"}}},
		},
		{If: "vars.CODEQL_ENABLED == 'true'", Permissions: map[string]any{"id-token": "write"}},
		{If: "github.repository == 'jmrplens/arcane-mcp' && (github.event_name == 'push' || github.ref == 'x')", Permissions: map[string]any{"id-token": "write"}},
	} {
		if got := setupProblems(job); len(got) != 0 {
			t.Errorf("a job guarded by %q has problems: %q", job.If, got)
		}
	}
}
