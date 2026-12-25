// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"fmt"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"go.yaml.in/yaml/v3"
)

const (
	// pullRequestTarget runs a workflow from the base branch with a token
	// that can write and with the repository's secrets, for a pull request
	// from a fork as much as for one from a branch here.
	pullRequestTarget = "pull_request_target"
	// workflowCall makes a workflow reusable. A called workflow's github
	// context is its caller's, so github.event_name is the caller's event and
	// never "workflow_call".
	workflowCall = "workflow_call"
	// localWorkflows is how a job names a reusable workflow of this
	// repository.
	localWorkflows = "./.github/workflows/"
)

var (
	// eventNameTest matches github.event_name compared with a quoted event
	// name, the context on the left: group 1 the operator, 2 or 3 the name.
	eventNameTest = regexp.MustCompile(`(?i:github\.event_name)\s*(==|!=)\s*(?:'([^']*)'|"([^"]*)")`)
	// eventNameTestReversed matches the same comparison with the context on
	// the right: group 1 or 2 the name, 3 the operator.
	eventNameTestReversed = regexp.MustCompile(`(?:'([^']*)'|"([^"]*)")\s*(==|!=)\s*(?i:github\.event_name)`)
)

// eventTest is one comparison of github.event_name with an event name.
type eventTest struct {
	op      string // "==" or "!="
	event   string // lowercased: GitHub compares strings ignoring case
	written string // the name as the condition writes it
}

// eventTests returns the comparisons of github.event_name a condition makes,
// in either operand order.
func eventTests(cond string) []eventTest {
	var out []eventTest
	for _, m := range eventNameTest.FindAllStringSubmatch(cond, -1) {
		out = append(out, eventTest{op: m[1], event: strings.ToLower(m[2] + m[3]), written: m[2] + m[3]})
	}
	for _, m := range eventNameTestReversed.FindAllStringSubmatch(cond, -1) {
		out = append(out, eventTest{op: m[3], event: strings.ToLower(m[1] + m[2]), written: m[1] + m[2]})
	}
	return out
}

// onEvents returns the events an on: key names, in any of the three
// spellings GitHub accepts: one event, a list of them, or a mapping keyed by
// them. Names are lowercased.
func onEvents(on *yaml.Node) []string {
	var names []string
	switch {
	case on == nil:
	case on.Kind == yaml.ScalarNode:
		names = append(names, on.Value)
	case on.Kind == yaml.SequenceNode:
		for _, n := range on.Content {
			names = append(names, scalarValue(n))
		}
	case on.Kind == yaml.MappingNode:
		for i := 0; i+1 < len(on.Content); i += 2 {
			names = append(names, on.Content[i].Value)
		}
	}
	for i, n := range names {
		names[i] = strings.ToLower(n)
	}
	return names
}

// localCallee returns the base name of the workflow of this repository a
// job's uses: calls, and whether it calls one.
func localCallee(uses string) (string, bool) {
	rest, ok := strings.CutPrefix(uses, localWorkflows)
	if !ok {
		return "", false
	}
	return path.Base(rest), true
}

// workflowEvents returns, for each workflow (by base name), the events
// github.event_name can name while it runs: the ones its on: key names
// but workflow_call, and when it names workflow_call, those of every
// workflow of the directory that calls it, through any chain of calls.
func workflowEvents(wfs []*workflowFile) map[string]map[string]bool {
	calls := callsOf(wfs)
	out := map[string]map[string]bool{}
	for name := range calls.own {
		into := map[string]bool{}
		calls.collect(name, into, map[string]bool{})
		out[name] = into
	}
	return out
}

// workflowCalls is how the workflows of the directory start, by base name.
type workflowCalls struct {
	own      map[string]map[string]bool // the events each one's on: names, but workflow_call
	reusable map[string]bool            // the ones whose on: names workflow_call
	callers  map[string][]string        // the workflows with a job that calls each one
}

// callsOf reads how each of wfs starts.
func callsOf(wfs []*workflowFile) workflowCalls {
	c := workflowCalls{own: map[string]map[string]bool{}, reusable: map[string]bool{}, callers: map[string][]string{}}
	for _, wf := range wfs {
		name := filepath.Base(wf.path)
		c.own[name] = map[string]bool{}
		for _, event := range onEvents(wf.on) {
			if event == workflowCall {
				c.reusable[name] = true
				continue
			}
			c.own[name][event] = true
		}
		for _, j := range wf.jobs {
			if callee, ok := localCallee(j.uses); ok {
				c.callers[callee] = append(c.callers[callee], name)
			}
		}
	}
	return c
}

// collect adds to into the events of the workflow name and of those that
// call it, through any chain of calls. seen holds the ones already visited,
// so a cycle ends.
func (c workflowCalls) collect(name string, into, seen map[string]bool) {
	if seen[name] {
		return
	}
	seen[name] = true
	for event := range c.own[name] {
		into[event] = true
	}
	if c.reusable[name] {
		for _, caller := range c.callers[name] {
			c.collect(caller, into, seen)
		}
	}
}

// idleTests reports the comparisons of one condition that name an event the
// workflow does not run on, so they always come out the same.
func idleTests(file, where string, line int, tests []eventTest, events map[string]bool) []finding {
	runsOn := "none"
	if len(events) > 0 {
		runsOn = strings.Join(sortedKeys(events), ", ")
	}
	var findings []finding
	for _, t := range tests {
		if events[t.event] {
			continue
		}
		outcome := "never holds: what it guards is skipped and the run still succeeds"
		if t.op == "!=" {
			outcome = "always holds and excludes nothing"
		}
		findings = append(findings, finding{file: file, line: line, rule: ruleTrigger, msg: fmt.Sprintf(
			"%s: if: compares github.event_name %s '%s', an event this workflow does not run on (it runs on: %s), so the comparison %s",
			where, t.op, t.written, runsOn, outcome,
		)})
	}
	return findings
}

// auditTriggers holds a workflow's conditions to the events it runs on and
// keeps a workflow that runs on pull_request_target from checking anything
// out (the trigger rule). events are what github.event_name can be in it
// (workflowEvents). It returns the findings and the number of comparisons
// read.
func auditTriggers(wf *workflowFile, events map[string]bool) (findings []finding, count int) {
	check := func(where string, cond scalar) {
		tests := eventTests(cond.value)
		count += len(tests)
		findings = append(findings, idleTests(wf.path, where, cond.line, tests, events)...)
	}
	for _, j := range wf.jobs {
		check("job "+j.id, j.cond)
		for i, s := range j.steps {
			check(fmt.Sprintf("job %s step %d", j.id, i+1), s.cond)
			if events[pullRequestTarget] && strings.EqualFold(s.action(), "actions/checkout") {
				findings = append(findings, finding{file: wf.path, line: s.line, rule: ruleTrigger, msg: fmt.Sprintf(
					"job %s: actions/checkout in a workflow that runs on %s, with a write token and the repository's secrets on a fork's pull request: such a workflow reads only the event payload and runs no actions/checkout step",
					j.id, pullRequestTarget,
				)})
			}
		}
	}
	return findings, count
}
