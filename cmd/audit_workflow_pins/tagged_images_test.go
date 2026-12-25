// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"strings"
	"testing"
)

// scorecardStep is a step on line 1 of the text it opens.
const scorecardStep = "      - uses: ossf/scorecard-action@" + sha + " # v2.6.0\n"

// TestTaggedImages_DeclaredJob_HeldToItsLimits: a declared container action
// passes only in a job that writes nothing but its OIDC identity, has no
// cache and reads no secret.
func TestTaggedImages_DeclaredJob_HeldToItsLimits(t *testing.T) {
	pol := policy{
		readOnlySecrets: map[string]string{"GITHUB_TOKEN": "judged by permissions"},
		taggedImages:    map[string]string{"w.yml/scan ossf/scorecard-action": "publishes"},
	}
	const (
		identity = "    permissions:\n      contents: read\n      id-token: write\n"
		noCache  = "    cache-mode: none\n"
		steps    = "    steps:\n" + scorecardStep
		top      = "permissions: {}\n"
	)
	for _, c := range []struct {
		name, workflow string
		want           []string
	}{
		{"the job closes the cache", top + "jobs:\n  scan:\n" + identity + noCache + steps, nil},
		{"the workflow closes the cache", top + "cache-mode: none\njobs:\n  scan:\n" + identity + steps, nil},
		{"the workflow grants the identity", "permissions:\n  id-token: write\ncache-mode: none\njobs:\n  scan:\n" + steps, nil},
		{"no cache-mode", top + "jobs:\n  scan:\n" + identity + steps, []string{"does not set cache-mode: none"}},
		{"another cache-mode", top + "cache-mode: read\njobs:\n  scan:\n" + identity + steps, []string{"does not set cache-mode: none"}},
		{"the job opens the cache again", top + "cache-mode: none\njobs:\n  scan:\n" + identity + "    cache-mode: write\n" + steps, []string{"does not set cache-mode: none"}},
		{"another write first", top + "jobs:\n  scan:\n    permissions:\n      contents: write\n      id-token: write\n" + noCache + steps, []string{"can write more than id-token"}},
		{"another write last", top + "jobs:\n  scan:\n    permissions:\n      id-token: write\n      security-events: write\n" + noCache + steps, []string{"can write more than id-token"}},
		{"write-all", top + "jobs:\n  scan:\n    permissions: write-all\n" + noCache + steps, []string{"can write more than id-token"}},
		{"no permissions", "jobs:\n  scan:\n" + noCache + steps, []string{"can write more than id-token"}},
		{"a secret", top + "jobs:\n  scan:\n" + identity + noCache + steps + "        with:\n          repo_token: ${{ secrets.SCORECARD_TOKEN }}\n", []string{"reads a secret"}},
		{"a read-only secret", top + "jobs:\n  scan:\n" + identity + noCache + steps + "        with:\n          repo_token: ${{ secrets.GITHUB_TOKEN }}\n", []string{"reads a secret"}},
		{"a secret of the workflow's env", top + "env:\n  A: b\n  T: ${{ secrets.GITHUB_TOKEN }}\njobs:\n  scan:\n" + identity + noCache + steps, []string{"reads a secret"}},
		{"everything", "env:\n  T: ${{ secrets.TOKEN }}\njobs:\n  scan:\n" + steps, []string{"can write more than id-token", "does not set cache-mode: none", "reads a secret"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			rep := audit(t, c.workflow, nil, pol)
			if len(rep.findings) != len(c.want) {
				t.Fatalf("findings %v, want %q", rep.findings, c.want)
			}
			before, _, _ := strings.Cut(c.workflow, scorecardStep)
			line := strings.Count(before, "\n") + 1
			for i, f := range rep.findings {
				if f.rule != ruleImage || f.line != line || !strings.HasSuffix(f.msg, "and this one "+c.want[i]) {
					t.Errorf("finding %v, want line %d and %q", f, line, c.want[i])
				}
			}
		})
	}
}

// TestTaggedImages_OtherJobs_Refused: the declaration is of one action in one
// job, and one that excuses nothing is reported.
func TestTaggedImages_OtherJobs_Refused(t *testing.T) {
	const wf = `cache-mode: none
jobs:
  scan:
    permissions:
      id-token: write
    steps:
      - uses: ossf/scorecard-action@` + sha + ` # v2.6.0
  read-only:
    permissions:
      contents: read
    steps:
      - uses: ossf/scorecard-action@` + sha + ` # v2.6.0
`
	for _, c := range []struct {
		name, declared string
		want           []string
	}{
		{"none declared", "", []string{"w.yml:7: [image] job scan holds id-token: write (job permissions): ossf/scorecard-action: its action.yaml runs"}},
		{"another action", "w.yml/scan pypa/gh-action-pypi-publish", []string{
			"policy.go: [image] taggedImages declares w.yml/scan pypa/gh-action-pypi-publish, which no credentialed job runs",
			"w.yml:7: [image]",
		}},
		{"a job without credentials", "w.yml/read-only ossf/scorecard-action", []string{
			"policy.go: [image] taggedImages declares w.yml/read-only ossf/scorecard-action, which no credentialed job runs",
			"w.yml:7: [image]",
		}},
		{"the job", "w.yml/scan ossf/scorecard-action", nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			pol := policy{taggedImages: map[string]string{}}
			if c.declared != "" {
				pol.taggedImages[c.declared] = "a reason"
			}
			rep := audit(t, wf, nil, pol)
			if len(rep.findings) != len(c.want) {
				t.Fatalf("findings %v, want %q", rep.findings, c.want)
			}
			var text strings.Builder
			for _, f := range rep.findings {
				text.WriteString(f.String() + "\n")
			}
			for _, want := range c.want {
				if !strings.Contains(text.String(), want) {
					t.Errorf("findings\n%s\nlack %q", text.String(), want)
				}
			}
		})
	}
}
