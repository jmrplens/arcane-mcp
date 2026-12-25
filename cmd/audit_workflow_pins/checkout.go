// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"fmt"
	"strings"
)

// allowForkCheckout is the input without which actions/checkout refuses a
// fork's commit where the token or the secrets are this repository's
// (pull_request_target and workflow_run).
const allowForkCheckout = "allow-unsafe-pr-checkout"

// auditCheckouts requires persist-credentials: false on every actions/checkout
// step, except in the jobs pol.checkoutCredentials names, and holds the jobs
// that check out a fork's tree to auditForkCheckout. used collects the
// exceptions that excused a step, so stale ones can be reported.
func auditCheckouts(wf *workflowFile, pol policy, used map[string]bool) (findings []finding, count int) {
	for _, j := range wf.jobs {
		key := exceptionKey(wf.path, j.id)
		fork := false
		for _, s := range j.steps {
			if !strings.EqualFold(s.action(), "actions/checkout") {
				continue
			}
			count++
			if allowsFork(s) {
				fork = true
				findings = append(findings, auditForkCheckout(wf.path, j, s, pol)...)
			}
			findings = append(findings, auditCredentials(wf.path, j, s, pol, used)...)
		}
		if _, ok := pol.forkCheckouts[key]; ok && fork {
			used[forkKey(key)] = true
		}
	}
	return findings, count
}

// auditCredentials requires a checkout step not to leave the job's token
// behind, unless pol.checkoutCredentials names its job.
func auditCredentials(path string, j *job, checkout *step, pol policy, used map[string]bool) []finding {
	if v, ok := checkout.with["persist-credentials"]; ok && v.value == "false" {
		return nil
	}
	key := exceptionKey(path, j.id)
	if _, ok := pol.checkoutCredentials[key]; ok {
		used[key] = true
		return nil
	}
	return []finding{{file: path, line: checkout.line, rule: ruleCheckout, msg: fmt.Sprintf(
		"job %s: actions/checkout must set persist-credentials: false, or the job's token stays in .git/config for every later step (a job that pushes with it is declared in policy.go with its reason)", j.id,
	)}}
}

// forkKey is where used records that a job needs its forkCheckouts entry,
// apart from its checkoutCredentials one.
func forkKey(key string) string {
	return "fork " + key
}

// allowsFork reports whether a checkout step may take a fork's commit in a
// privileged run: anything but a plain false counts, an expression included,
// and the runner reads an input's name in any case.
func allowsFork(s *step) bool {
	for name, v := range s.with {
		if strings.EqualFold(name, allowForkCheckout) && !strings.EqualFold(v.value, "false") {
			return true
		}
	}
	return false
}

// auditForkCheckout requires the job of a step that takes a fork's tree to be
// declared in pol.forkCheckouts, and to run nothing that could come from that
// tree: no local action, no container, and no command once the tree is there.
func auditForkCheckout(path string, j *job, checkout *step, pol policy) []finding {
	if _, ok := pol.forkCheckouts[exceptionKey(path, j.id)]; !ok {
		return []finding{{file: path, line: checkout.line, rule: ruleCheckout, msg: fmt.Sprintf(
			"job %s: %s takes a fork's code into a run with this repository's token or secrets: only a job that treats it as data may, declared in policy.go with its reason", j.id, allowForkCheckout,
		)}}
	}
	var findings []finding
	there := false
	for i, s := range j.steps {
		there = there || s == checkout
		if s.action() == "" && (there || s.uses != "") {
			findings = append(findings, finding{file: path, line: s.line, rule: ruleCheckout, msg: fmt.Sprintf(
				"job %s step %d: a job that checks out a fork's tree runs published actions only, no local action or container, and no run: after the checkout: it could run what the fork wrote", j.id, i+1,
			)})
		}
	}
	return findings
}
