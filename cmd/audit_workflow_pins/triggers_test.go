// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// triggerWant is one finding of the trigger rule: the workflow file, the
// line, and a fragment its message carries.
type triggerWant struct {
	file string
	line int
	frag string
}

// triggerFindings runs the audit over a repository holding the given
// workflows and returns the trigger rule's findings.
func triggerFindings(t *testing.T, workflows map[string]string) []finding {
	t.Helper()
	root := t.TempDir()
	for name, body := range workflows {
		writeFile(t, root, ".github/workflows/"+name, body)
	}
	writeFile(t, root, ".github/dependabot.yml", goodDependabot)
	rep, err := auditRepo(filepath.Join(root, ".github", "workflows"), policy{})
	if err != nil {
		t.Fatal(err)
	}
	var out []finding
	for _, f := range rep.findings {
		if f.rule == ruleTrigger {
			out = append(out, f)
		}
	}
	return out
}

// TestAuditTriggers_Workflows_ReportsWhatTheRuleRefuses runs the trigger
// rule over small repositories, one per case. The first case is the
// regression gitlab-mcp-server's rule 9 exists for: a workflow moved to
// pull_request_target while its condition still names pull_request, which
// skips the job on every pull request and reports success. Each case lists
// the findings it must produce, in order; an empty list means it passes.
func TestAuditTriggers_Workflows_ReportsWhatTheRuleRefuses(t *testing.T) {
	cases := []struct {
		name      string
		workflows map[string]string
		want      []triggerWant
	}{
		{
			name: "job condition naming an event the workflow is not triggered by",
			workflows: map[string]string{"w.yml": `on:
  pull_request_target:
    types: [opened]
jobs:
  assign:
    if: github.event_name == 'pull_request'
    steps:
      - run: gh api --method POST /repos/o/r/issues/1/assignees
`},
			want: []triggerWant{{"w.yml", 6, "job assign: if: compares github.event_name == 'pull_request', an event this workflow does not run on (it runs on: pull_request_target), so the comparison never holds: what it guards is skipped and the run still succeeds"}},
		},
		{
			name: "conditions naming the triggers, in either quote",
			workflows: map[string]string{"w.yml": `on:
  issues:
    types: [opened]
  pull_request_target:
    types: [opened]
jobs:
  assign:
    if: >-
      (github.event_name == 'issues' && github.event.issue.user.login != 'x') ||
      (github.event_name == "pull_request_target" && github.event.pull_request.user.login != 'x')
    steps:
      - run: gh api --method POST /repos/o/r/issues/1/assignees
`},
		},
		{
			name: "step condition naming an event the list form leaves out",
			workflows: map[string]string{"w.yml": `on: [push, pull_request]
jobs:
  build:
    steps:
      - run: make all
      - if: github.event_name == 'schedule'
        run: make all
`},
			want: []triggerWant{{"w.yml", 6, "job build step 2: if: compares github.event_name == 'schedule'"}},
		},
		{
			name: "single event spelled as a string",
			workflows: map[string]string{"w.yml": `on: push
jobs:
  build:
    if: github.event_name == 'push'
    steps:
      - run: make all
`},
		},
		{
			name: "a not-equal test of an event the workflow does not run on always holds",
			workflows: map[string]string{"w.yml": `on: pull_request_target
jobs:
  build:
    steps:
      - if: github.event_name != 'pull_request'
        run: echo "${{ secrets.TOKEN }}"
      - if: github.event_name != 'pull_request_target'
        run: echo skipped here
`},
			want: []triggerWant{{"w.yml", 5, "!= 'pull_request', an event this workflow does not run on (it runs on: pull_request_target), so the comparison always holds and excludes nothing"}},
		},
		{
			name: "the event on the left, and every comparison of one condition",
			workflows: map[string]string{"w.yml": `on: push
jobs:
  build:
    if: ${{ 'schedule' == github.event_name || github.event_name == 'push' || "release" != github.event_name }}
    steps:
      - run: make all
`},
			want: []triggerWant{
				{"w.yml", 4, "== 'schedule'"},
				{"w.yml", 4, "!= 'release'"},
			},
		},
		{
			name: "names compared ignoring case, as GitHub compares strings",
			workflows: map[string]string{"w.yml": `on:
  Workflow_Dispatch:
jobs:
  build:
    if: GitHub.Event_Name == 'workflow_dispatch' || github.event_name == 'PUSH'
    steps:
      - run: make all
`},
			want: []triggerWant{{"w.yml", 5, "== 'PUSH', an event this workflow does not run on (it runs on: workflow_dispatch)"}},
		},
		{
			name: "comparisons outside a job's or a step's if: are not read",
			workflows: map[string]string{"w.yml": `on: push
env:
  REHEARSAL: ${{ github.event_name == 'workflow_dispatch' }}
jobs:
  build:
    timeout-minutes: ${{ github.event_name == 'schedule' && 360 || 15 }}
    environment: ${{ github.event_name == 'workflow_dispatch' && 'rehearsal' || 'release' }}
    steps:
      - env:
          FUZZTIME: ${{ github.event_name == 'schedule' && '20m' || '30s' }}
        run: make all
  call:
    uses: ./.github/workflows/other.yml
    with:
      rehearsal: ${{ github.event_name == 'workflow_dispatch' }}
`},
		},
		{
			name: "an if: that is not a scalar holds no comparison",
			workflows: map[string]string{"w.yml": `on: push
jobs:
  build:
    if: [github.event_name == 'schedule']
    steps:
      - if: {github.event_name == 'schedule': x}
        run: make all
`},
		},
		{
			name: "a workflow with no on: runs on nothing",
			workflows: map[string]string{"w.yml": `jobs:
  build:
    if: github.event_name == 'push'
    steps:
      - run: make all
`},
			want: []triggerWant{{"w.yml", 3, "(it runs on: none)"}},
		},
		{
			name: "checkout under pull_request_target, at any reference and in any case",
			workflows: map[string]string{"w.yml": `on:
  pull_request_target:
jobs:
  label:
    steps:
      - uses: actions/checkout@` + sha + ` # v7
        with:
          persist-credentials: false
      - uses: actions/labeler@` + sha + ` # v7
      - uses: Actions/Checkout@v7
`},
			want: []triggerWant{
				{"w.yml", 6, "job label: actions/checkout in a workflow that runs on pull_request_target"},
				{"w.yml", 10, "job label: actions/checkout"},
			},
		},
		{
			name: "checkout under pull_request",
			workflows: map[string]string{"w.yml": `on:
  pull_request:
jobs:
  build:
    steps:
      - uses: actions/checkout@` + sha + ` # v7
`},
		},
		{
			name: "a reusable workflow inherits its caller's events",
			workflows: map[string]string{
				"release.yml": `on:
  push:
    tags: ["v*"]
  workflow_dispatch:
jobs:
  gate:
    uses: ./.github/workflows/ci.yml
  publish:
    if: github.event_name == 'push'
    uses: ./.github/workflows/publish.yml
`,
				"ci.yml": `on:
  pull_request:
  workflow_call:
jobs:
  build:
    if: github.event_name == 'pull_request' || github.event_name == 'workflow_dispatch'
    steps:
      - if: github.event_name == 'push'
        run: make all
      - if: github.event_name == 'schedule'
        run: make all
`,
				"publish.yml": `on:
  workflow_call:
    inputs:
      tag:
        type: string
jobs:
  upload:
    if: github.event_name == 'push'
    steps:
      - if: github.event_name == 'workflow_call'
        run: make all
`,
			},
			want: []triggerWant{
				{"ci.yml", 10, "job build step 2: if: compares github.event_name == 'schedule', an event this workflow does not run on (it runs on: pull_request, push, workflow_dispatch)"},
				{"publish.yml", 10, "job upload step 1: if: compares github.event_name == 'workflow_call', an event this workflow does not run on (it runs on: push, workflow_dispatch)"},
			},
		},
		{
			name: "through a chain of calls, and a cycle ends",
			workflows: map[string]string{
				"a.yml": `on: schedule
jobs:
  call:
    uses: ./.github/workflows/b.yml
`,
				"b.yml": `on: workflow_call
jobs:
  call:
    uses: ./.github/workflows/c.yml
`,
				"c.yml": `on: [workflow_call]
jobs:
  back:
    uses: ./.github/workflows/b.yml
  build:
    if: github.event_name == 'schedule' || github.event_name == 'push'
    steps:
      - run: make all
`,
			},
			want: []triggerWant{{"c.yml", 6, "== 'push', an event this workflow does not run on (it runs on: schedule)"}},
		},
		{
			name: "a reusable workflow nothing here calls runs on its own events only",
			workflows: map[string]string{"w.yml": `on:
  workflow_call:
jobs:
  build:
    if: github.event_name == 'push'
    steps:
      - run: make all
`},
			want: []triggerWant{{"w.yml", 5, "(it runs on: none)"}},
		},
		{
			name: "a workflow without workflow_call inherits nothing from a job that calls it",
			workflows: map[string]string{
				"caller.yml": `on: push
jobs:
  call:
    uses: ./.github/workflows/w.yml
  remote:
    uses: o/r/.github/workflows/w.yml@` + sha + ` # v1
`,
				"w.yml": `on: schedule
jobs:
  build:
    if: github.event_name == 'push'
    steps:
      - run: make all
`,
			},
			want: []triggerWant{{"w.yml", 4, "(it runs on: schedule)"}},
		},
		{
			name: "a reusable workflow called from pull_request_target runs no actions/checkout",
			workflows: map[string]string{
				"caller.yml": `on: [pull_request_target]
jobs:
  call:
    uses: ./.github/workflows/w.yml
`,
				"w.yml": `on: workflow_call
jobs:
  build:
    if: github.event_name == 'pull_request_target'
    steps:
      - uses: actions/checkout@` + sha + ` # v7
`,
			},
			want: []triggerWant{{"w.yml", 6, "actions/checkout in a workflow that runs on pull_request_target"}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := triggerFindings(t, tc.workflows)
			if len(got) != len(tc.want) {
				t.Fatalf("trigger findings = %v, want %d: %v", got, len(tc.want), tc.want)
			}
			for i, w := range tc.want {
				f := got[i]
				if filepath.Base(f.file) != w.file || f.line != w.line || !strings.Contains(f.msg, w.frag) {
					t.Errorf("finding %d = %s, want %s:%d carrying %q", i, f, w.file, w.line, w.frag)
				}
			}
		})
	}
}

// TestOnEvents_Spellings reads the three spellings of on: and the shapes no
// workflow should have.
func TestOnEvents_Spellings(t *testing.T) {
	for _, c := range []struct {
		doc  string
		want []string
	}{
		{"on: Push\n", []string{"push"}},
		{"on: [push, {pull_request: {}}, Schedule]\n", []string{"push", "", "schedule"}},
		{"on:\n  push:\n  workflow_call:\n", []string{"push", "workflow_call"}},
		{"name: x\n", nil},
	} {
		var doc yaml.Node
		if err := yaml.Unmarshal([]byte(c.doc), &doc); err != nil {
			t.Fatal(err)
		}
		if got := onEvents(mapGet(doc.Content[0], "on")); !slices.Equal(got, c.want) {
			t.Errorf("onEvents(%q) = %q, want %q", c.doc, got, c.want)
		}
	}
	var alias yaml.Node
	if err := yaml.Unmarshal([]byte("x: &a [push]\non: *a\n"), &alias); err != nil {
		t.Fatal(err)
	}
	if got := onEvents(mapGet(alias.Content[0], "on")); got != nil {
		t.Errorf("onEvents(unresolved alias) = %q, want none", got)
	}
}

// TestWorkflowEvents_Sets checks the event sets themselves, the one thing the
// findings show only through their messages.
func TestWorkflowEvents_Sets(t *testing.T) {
	wf := func(name, doc string) *workflowFile {
		w, err := parseWorkflow([]byte(doc))
		if err != nil {
			t.Fatal(err)
		}
		w.path = filepath.Join("dir", name)
		return w
	}
	got := workflowEvents([]*workflowFile{
		wf("release.yml", "on: [push, workflow_dispatch]\njobs:\n  a:\n    uses: ./.github/workflows/ci.yml\n  b:\n    uses: ./.github/workflows/publish.yml\n"),
		wf("ci.yml", "on: [pull_request, workflow_call]\n"),
		wf("publish.yml", "on: workflow_call\n"),
		wf("lone.yml", "on: workflow_call\n"),
	})
	want := map[string][]string{
		"release.yml": {"push", "workflow_dispatch"},
		"ci.yml":      {"pull_request", "push", "workflow_dispatch"},
		"publish.yml": {"push", "workflow_dispatch"},
		"lone.yml":    {},
	}
	if !slices.Equal(sortedKeys(got), sortedKeys(want)) {
		t.Fatalf("workflows %q, want %q", sortedKeys(got), sortedKeys(want))
	}
	for name, events := range want {
		if keys := sortedKeys(got[name]); !slices.Equal(keys, events) {
			t.Errorf("%s runs on %q, want %q", name, keys, events)
		}
	}
}

// TestLocalCallee_Forms names the calls that reach a workflow of this
// repository.
func TestLocalCallee_Forms(t *testing.T) {
	for uses, want := range map[string]string{
		"./.github/workflows/ci.yml":             "ci.yml",
		"./.github/workflows/sub/../publish.yml": "publish.yml",
		"o/r/.github/workflows/ci.yml@" + sha:    "",
		".github/workflows/ci.yml":               "",
		"":                                       "",
	} {
		got, ok := localCallee(uses)
		if got != want || ok != (want != "") {
			t.Errorf("localCallee(%q) = %q, %v; want %q", uses, got, ok, want)
		}
	}
}

// TestEventTests_Forms reads the comparisons out of condition text.
func TestEventTests_Forms(t *testing.T) {
	for cond, want := range map[string]string{
		"github.event_name == 'push'":                          "[{== push push}]",
		"github.event_name!='Push'":                            "[{!= push Push}]",
		`"Push" == github.event_name`:                          "[{== push Push}]",
		"github.event_name == 'a' && 'b' != github.event_name": "[{== a a} {!= b b}]",
		"github.event_name == inputs.event":                    "[]",
		"contains(fromJSON('[\"push\"]'), github.event_name)":  "[]",
		"github.event.action == 'opened'":                      "[]",
		"":                                                     "[]",
	} {
		if got := fmt.Sprint(eventTestsOrEmpty(cond)); got != want {
			t.Errorf("eventTests(%q) = %s, want %s", cond, got, want)
		}
	}
}

// eventTestsOrEmpty is eventTests with nil printed as an empty list.
func eventTestsOrEmpty(cond string) []eventTest {
	if out := eventTests(cond); out != nil {
		return out
	}
	return []eventTest{}
}

// TestAuditTriggers_CountsComparisons counts every comparison read, passing
// or not, which the success line reports.
func TestAuditTriggers_CountsComparisons(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, ".github/workflows/w.yml", `on: push
jobs:
  build:
    if: github.event_name == 'push' || 'schedule' != github.event_name
    steps:
      - if: github.event_name == 'release'
        run: make all
`)
	writeFile(t, root, ".github/dependabot.yml", goodDependabot)
	rep, err := auditRepo(filepath.Join(root, ".github", "workflows"), policy{})
	if err != nil {
		t.Fatal(err)
	}
	if rep.eventTests != 3 {
		t.Errorf("eventTests = %d, want 3", rep.eventTests)
	}
}
