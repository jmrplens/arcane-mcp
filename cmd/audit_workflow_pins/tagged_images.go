// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import "go.yaml.in/yaml/v3"

// containerAction judges a step whose action runs an image its SHA pin does
// not fix. A credentialed job may not have one, unless pol.taggedImages
// declares it for this job, which is then held to what makes that image
// harmless there (see limits).
func (a codeAuditor) containerAction(wf *workflowFile, j *job, s *step, where, why string) []finding {
	key := taggedImageKey(wf.path, j.id, s.action())
	if _, declared := a.pol.taggedImages[key]; !declared {
		return []finding{{file: wf.path, line: s.line, rule: ruleImage, msg: where + ": " + why}}
	}
	a.used[key] = true
	var findings []finding
	for _, broken := range limits(wf, j) {
		findings = append(findings, finding{file: wf.path, line: s.line, rule: ruleImage, msg: where +
			": policy.go accepts this action's image only in a job that writes nothing but its OIDC identity, uses no cache and reads no secret, and this one " + broken})
	}
	return findings
}

// taggedImageKey names an action in a job, as policy.taggedImages does:
// "<workflow file>/<job id> <owner>/<repo>".
func taggedImageKey(path, jobID, action string) string {
	return exceptionKey(path, jobID) + " " + action
}

// limits says what a job that runs a declared image has and may not: a write
// permission other than id-token, the Actions cache (which permissions: does
// not reach, so only cache-mode: none closes it) or a secret.
func limits(wf *workflowFile, j *job) []string {
	var broken []string
	perms := j.permissions
	if perms == nil {
		perms = wf.permissions
	}
	if writesBeyondIdentity(perms) {
		broken = append(broken, "can write more than id-token")
	}
	cacheMode := mapGet(j.node, "cache-mode")
	if cacheMode == nil {
		cacheMode = wf.cacheMode
	}
	if scalarValue(cacheMode) != "none" {
		broken = append(broken, "does not set cache-mode: none")
	}
	if readsSecret(wf, j) {
		broken = append(broken, "reads a secret")
	}
	return broken
}

// writesBeyondIdentity reports whether a permissions block grants a write
// other than id-token. One that is not a mapping is judged as able to:
// absent, it leaves the repository's default.
func writesBeyondIdentity(perms *yaml.Node) bool {
	if perms == nil || perms.Kind != yaml.MappingNode {
		return true
	}
	for i := 0; i+1 < len(perms.Content); i += 2 {
		if perms.Content[i+1].Value == "write" && perms.Content[i].Value != "id-token" {
			return true
		}
	}
	return false
}

// readsSecret reports whether the job, or the workflow's env that it
// inherits, reads any secret, those the policy declares read-only included.
func readsSecret(wf *workflowFile, j *job) bool {
	for _, v := range wf.env {
		if secretRead(v.value, policy{}) != "" {
			return true
		}
	}
	for _, n := range scalars(j.node) {
		if secretRead(n.Value, policy{}) != "" {
			return true
		}
	}
	return false
}
