// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import "fmt"

// auditCheckouts requires persist-credentials: false on every actions/checkout
// step, except in the jobs pol.checkoutCredentials names. used collects the
// exceptions that excused a step, so stale ones can be reported.
func auditCheckouts(wf *workflowFile, pol policy, used map[string]bool) (findings []finding, count int) {
	for _, j := range wf.jobs {
		for _, s := range j.steps {
			if s.action() != "actions/checkout" {
				continue
			}
			count++
			if v, ok := s.with["persist-credentials"]; ok && v.value == "false" {
				continue
			}
			key := exceptionKey(wf.path, j.id)
			if _, ok := pol.checkoutCredentials[key]; ok {
				used[key] = true
				continue
			}
			findings = append(findings, finding{file: wf.path, line: s.line, rule: ruleCheckout, msg: fmt.Sprintf(
				"job %s: actions/checkout must set persist-credentials: false, or the job's token stays in .git/config for every later step (a job that pushes with it is declared in policy.go with its reason)", j.id,
			)})
		}
	}
	return findings, count
}
