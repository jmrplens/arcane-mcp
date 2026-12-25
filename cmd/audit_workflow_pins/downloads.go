// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"fmt"
	"regexp"
	"strings"
)

var (
	// localURL is a request to the job's own services, not a download.
	localURL = regexp.MustCompile(`https?://(?:127\.0\.0\.1|localhost|\[::1\])[:/]`)
	// unpinnedURL names whatever release is newest.
	unpinnedURL = regexp.MustCompile(`releases/latest\b|/latest/download\b`)
	// verification is a check of downloaded bytes against a hash or a
	// signature.
	verification = regexp.MustCompile(`\bsha(?:256|512)sum\b[^\n]*(?:\s-c\b|--check)|\bshasum\b[^\n]*\s-c\b|\bcosign\s+verify-blob\b|\bgh\s+attestation\s+verify\b|\bminisign\b[^\n]*\s-V\b|\bgpg\b[^\n]*--verify`)
	// globalInstall is a package manager installing a tool from a registry.
	npmInstall  = regexp.MustCompile(`\b(?:npm\s+(?:install|i|add)|pnpm\s+(?:add|install|i))\s+(.*)$`)
	pipInstall  = regexp.MustCompile(`\bpip3?\s+install\b`)
	otherSource = regexp.MustCompile(`\b(?:gem\s+install|cargo\s+(?:install|binstall)|pipx\s+install|uv\s+tool\s+install)\b`)
	// versionVar is an env variable that names a tool's version.
	versionVar = regexp.MustCompile(`_VERSION$`)
	// exactVersion is one release: MAJOR.MINOR.PATCH, an optional v and an
	// optional pre-release or build suffix.
	exactVersion = regexp.MustCompile(`^v?\d+\.\d+\.\d+(?:[-+][0-9A-Za-z.+-]+)?$`)
	// envExpr is the one indirection a version may take: ${{ env.NAME }}.
	envExpr = regexp.MustCompile(`^\$\{\{\s*env\.([A-Za-z_][A-Za-z0-9_]*)\s*\}\}$`)
)

// auditDownloads applies the download rule to every job of wf: a tool a
// run: block fetches is pinned and checked against a hash or a signature,
// versions named in env are exact, and installer actions are given an exact
// version (and an install mode that verifies, where that is a choice).
func auditDownloads(wf *workflowFile) []finding {
	findings := envVersions(wf.path, wf.env, "workflow")
	for _, j := range wf.jobs {
		findings = append(findings, envVersions(wf.path, j.env, "job "+j.id)...)
		for _, s := range j.steps {
			findings = append(findings, envVersions(wf.path, s.env, "job "+j.id)...)
			findings = append(findings, auditInstaller(wf, j, s)...)
			if s.run != "" {
				findings = append(findings, auditFetches(wf.path, j.id, s)...)
			}
		}
	}
	return findings
}

// envVersions requires every *_VERSION variable that holds a literal to name
// one exact release.
func envVersions(file string, env map[string]scalar, where string) []finding {
	var findings []finding
	for _, name := range sortedKeys(env) {
		v := env[name]
		if !versionVar.MatchString(name) || strings.Contains(v.value, "${{") || exactVersion.MatchString(v.value) {
			continue
		}
		findings = append(findings, finding{
			file: file, line: v.line, rule: ruleDownload,
			msg: fmt.Sprintf("%s: %s is %q, not one exact version (X.Y.Z)", where, name, v.value),
		})
	}
	return findings
}

// auditInstaller holds a tool-installing action to an exact version.
func auditInstaller(wf *workflowFile, j *job, s *step) []finding {
	inst, ok := installers[s.action()]
	if !ok {
		return nil
	}
	where := fmt.Sprintf("job %s: %s", j.id, s.action())
	var findings []finding
	if extra := inst.extra; extra != nil {
		if why := extra(s.with); why != "" {
			findings = append(findings, finding{file: wf.path, line: s.line, rule: ruleDownload, msg: where + ": " + why})
		}
	}
	if _, pinned := s.with[inst.fileInput]; pinned && inst.fileInput != "" {
		return findings
	}
	v, ok := s.with[inst.versionInput]
	if !ok {
		findings = append(findings, finding{
			file: wf.path, line: s.line, rule: ruleDownload,
			msg: fmt.Sprintf("%s: name the tool's exact version in %s (the default is whatever the action picks)", where, inst.versionInput),
		})
		return findings
	}
	value := resolveEnv(v.value, wf, j, s)
	if !exactVersion.MatchString(value) {
		findings = append(findings, finding{
			file: wf.path, line: v.line, rule: ruleDownload,
			msg: fmt.Sprintf("%s: %s is %q, not one exact version (X.Y.Z)", where, inst.versionInput, value),
		})
	}
	return findings
}

// resolveEnv follows a ${{ env.NAME }} value to the step's, job's or
// workflow's env, nearest first. Any other expression is returned as is.
func resolveEnv(value string, wf *workflowFile, j *job, s *step) string {
	m := envExpr.FindStringSubmatch(value)
	if m == nil {
		return value
	}
	for _, env := range []map[string]scalar{s.env, j.env, wf.env} {
		if v, ok := env[m[1]]; ok {
			return v.value
		}
	}
	return value
}

// auditFetches checks what one run: block downloads. A file must be named
// by a check in the same step (a sha256sum -c, a cosign verify-blob, ...);
// bytes piped into a command that uses them cannot be checked at all.
func auditFetches(file, jobID string, s *step) []finding {
	lines := logicalLines(s.run)
	var checks []string
	for _, l := range lines {
		if verification.MatchString(l.text) {
			checks = append(checks, l.text)
		}
	}
	var findings []finding
	for _, l := range lines {
		for _, p := range append(downloadProblems(l.text, checks), installProblems(l.text, checks)...) {
			findings = append(findings, finding{file: file, line: s.runLine + l.offset, rule: ruleDownload, msg: "job " + jobID + ": " + p.msg, check: p.check})
		}
	}
	return findings
}

// lineProblem is what is wrong with one line of a run: block; check is the
// name an exemption of it goes by, where it has one.
type lineProblem struct{ msg, check string }

// downloadProblems is what is wrong with the files a line downloads; checks
// are the lines of its step that verify something.
func downloadProblems(line string, checks []string) []lineProblem {
	var problems []lineProblem
	for _, f := range fetches(line) {
		if unpinnedURL.MatchString(line) {
			problems = append(problems, lineProblem{msg: "the download names the newest release, not a version"})
		}
		switch {
		case f.kind == fetchPipe:
			problems = append(problems, lineProblem{msg: "a download piped into " + f.into + " is used before anything can check it: save it, check it against a pinned SHA-256/SHA-512 or a signature, then use it"})
		case f.file == "" || !names(checks, f.file):
			problems = append(problems, lineProblem{msg: "the downloaded file " + f.file + " must be named by a check in the same step against a pinned SHA-256/SHA-512 (sha256sum -c) or a signature (cosign verify-blob)"})
		}
	}
	return problems
}

// installProblems is what is wrong with the package managers a line runs;
// checks are the lines of its step that verify something.
func installProblems(line string, checks []string) []lineProblem {
	var problems []lineProblem
	if npmGlobalUnverified(line, checks) {
		problems = append(problems, lineProblem{msg: "a global npm/pnpm install resolves from the registry at run time: download the tarball, check its pinned SHA-256, install the file"})
	}
	if pipUnhashed(line) {
		problems = append(problems, lineProblem{msg: "pip install without --require-hashes resolves at run time (pip-install)", check: "pip-install"})
	}
	if otherSource.MatchString(line) {
		problems = append(problems, lineProblem{msg: "this installer fetches a tool no pinned hash covers: download a release asset and check its SHA-256"})
	}
	if goUnpinned(line) {
		problems = append(problems, lineProblem{msg: "go install or go run at anything but an exact version (or a full commit) resolves at run time (go-install)", check: "go-install"})
	}
	return problems
}

// npmGlobalUnverified reports a global npm/pnpm install of anything but a
// local file (./x, /x or $DIR/x) that a check of the step names.
func npmGlobalUnverified(line string, checks []string) bool {
	m := npmInstall.FindStringSubmatch(line)
	if m == nil {
		return false
	}
	ws := words(m[1])
	global := false
	var pkgs []string
	for _, w := range ws {
		switch {
		case w == "-g" || w == "--global" || w == "--location=global":
			global = true
		case strings.HasPrefix(w, "-"):
		default:
			pkgs = append(pkgs, w)
		}
	}
	if !global {
		return false
	}
	for _, p := range pkgs {
		local := strings.HasPrefix(p, "./") || strings.HasPrefix(p, "/") || (strings.HasPrefix(p, "$") && strings.Contains(p, "/"))
		if !local || !names(checks, p) {
			return true
		}
	}
	return false
}
