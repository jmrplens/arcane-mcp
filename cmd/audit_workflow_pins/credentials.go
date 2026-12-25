// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// credential says why a job is worth attacking, or "" when it is not: a
// write permission of its token, or a secret that can write.
func credential(wf *workflowFile, j *job, pol policy) string {
	perms, where := j.permissions, "job"
	if perms == nil {
		perms, where = wf.permissions, "workflow"
	}
	if reason := writePermission(perms, where); reason != "" {
		return reason
	}
	for _, name := range sortedKeys(wf.env) {
		if why := secretRead(wf.env[name].value, pol); why != "" {
			return why + " (workflow env, which every job inherits)"
		}
	}
	for _, n := range scalars(j.node) {
		if why := secretRead(n.Value, pol); why != "" {
			return why
		}
	}
	return ""
}

// secretRead says which secret that can write value reads, or "".
func secretRead(value string, pol policy) string {
	if secretIndex.MatchString(value) {
		return "reads secrets[…], every secret at once"
	}
	for _, m := range secretRef.FindAllStringSubmatch(value, -1) {
		if _, ok := pol.readOnlySecrets[m[1]]; !ok {
			return "reads secrets." + m[1]
		}
	}
	return ""
}

var (
	// secretRef is a secrets.NAME expression.
	secretRef = regexp.MustCompile(`\bsecrets\.([A-Za-z_][A-Za-z0-9_-]*)`)
	// secretIndex is secrets[...] or toJSON(secrets), which reach every
	// secret.
	secretIndex = regexp.MustCompile(`\bsecrets\s*\[|\(\s*secrets\s*\)`)
)

// writePermission says which write scope perms grants, or "": any scope at
// write (contents, packages, id-token and attestations, but also
// pull-requests, issues, actions, pages, security-events, ...) lets code in
// the job change something on GitHub. No block at all leaves the token at
// the repository's default, which may write.
func writePermission(perms *yaml.Node, where string) string {
	switch {
	case perms == nil:
		return "sets no permissions, so its token has the repository's default, which may write"
	case perms.Kind == yaml.ScalarNode:
		if perms.Value == "write-all" {
			return "holds write-all (" + where + " permissions)"
		}
		return ""
	case perms.Kind != yaml.MappingNode:
		// A sequence or an alias: GitHub refuses the first and the audit
		// does not resolve the second (the shape rule reports both), so
		// the job is judged as one that can write.
		return "has a permissions block that is not a mapping (" + where + " permissions), judged as able to write"
	}
	for i := 0; i+1 < len(perms.Content); i += 2 {
		if perms.Content[i+1].Value == "write" {
			return "holds " + perms.Content[i].Value + ": write (" + where + " permissions)"
		}
	}
	return ""
}

// codeRule is one shape of code resolved when the job runs: bytes nothing
// committed in this repository fixes.
type codeRule struct {
	name  string
	why   string
	match func(line string) bool
}

// runTimeCode is the rule set of a credentialed job's run: blocks and of the
// scripts they name.
var runTimeCode = []codeRule{
	{"npx", "npx, npm exec, pnpm dlx, yarn dlx and bunx fetch a package at run time: name an exact version (pkg@1.2.3)", npxUnpinned},
	{"latest", "@latest is whatever the registry serves at that moment", latestTag.MatchString},
	{"pipe-to-shell", "a download handed straight to an interpreter runs code nobody reviewed", pipeToShell.MatchString},
	{"go-install", "go install or go run at anything but an exact version (or a full commit) resolves at run time", goUnpinned},
	{"pip-install", "pip install without --require-hashes resolves at run time", pipUnhashed},
	{"uvx", "uvx and uv tool run fetch a package at run time: name an exact version (pkg@1.2.3, or --from pkg==1.2.3)", uvxUnpinned},
	{"docker-image", "docker run, pull or create of an image named by a tag runs whatever the registry serves: name it by digest (image:tag@sha256:...)", dockerTagImage},
	{"make", "make runs recipes this audit does not follow, so they cannot be judged: run the commands in the step itself", makeCommand.MatchString},
}

var (
	latestTag = regexp.MustCompile(`@latest\b`)
	// makeCommand is make (or $(MAKE)) in command position: at the start
	// of a command line or after a separator, behind variable assignments
	// and the usual wrappers.
	makeCommand = regexp.MustCompile(`(?:^\s*|[;&|(]\s*|\$\(\s*|\b(?:ba|da|z)?sh\s+-c\s+["']?)(?:[A-Za-z_][A-Za-z0-9_]*=\S*\s+)*` +
		`(?:(?:sudo|env|exec|command|nohup|time|nice|xargs|timeout(?:\s+-\S+(?:\s+\d\S*)?)*\s+\d\S*)\s+(?:-\S+\s+|[A-Za-z_][A-Za-z0-9_]*=\S*\s+)*)*` +
		`(?:\S*/)?(?:g?make|\$\(MAKE\)|\$\{MAKE\})(?:\s|$|;|["'])`)
	// pipeToShell is a download handed to an interpreter: piped into it
	// (behind sudo, env and their options, by name or by path), or run
	// from a command or process substitution.
	pipeToShell = regexp.MustCompile(`\b(?:curl|wget)\b[^|\n]*\|\s*` +
		`(?:(?:sudo|env|\S*/env|command|exec)\s+(?:-\S+\s+|[A-Za-z_][A-Za-z0-9_]*=\S*\s+)*)*` +
		`(?:\S*/)?(?:(?:ba|z|da|k|fi)?sh|python[0-9.]*|node|perl|ruby|pwsh|php)\b` +
		`|\b(?:\S*/)?(?:ba|z|da)?sh\s+(?:-c\s+)?["']?(?:\$\(|<\(|` + "`" + `)\s*(?:curl|wget)\b`)
	npxCommand = regexp.MustCompile(`(?:^|[\s;&|(])(?:npx|bunx|pnpx|pnpm\s+dlx|yarn\s+dlx|npm\s+(?:exec|x))\s+(.*)$`)
	goCommand  = regexp.MustCompile(`\bgo\s+(?:install|run)\s+(.*)$`)
	// exactPackage is a registry package at one exact version.
	exactPackage = regexp.MustCompile(`^(?:@[A-Za-z0-9._~-]+/)?[A-Za-z0-9._~-]+@v?\d+\.\d+\.\d+(?:[-+][0-9A-Za-z.+-]+)?$`)
	// exactModule is a module version the checksum database fixes: a
	// semantic version (pseudo-versions included) or a full commit.
	exactModule = regexp.MustCompile(`^(?:v\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?|[0-9a-f]{40})$`)
)

// words splits the rest of a command line into its words, cut at the first
// shell separator and stripped of quotes.
func words(rest string) []string {
	if end := strings.IndexAny(rest, ";&|)"); end >= 0 {
		rest = rest[:end]
	}
	var out []string
	for f := range strings.FieldsSeq(rest) {
		out = append(out, strings.Trim(f, `"'`))
	}
	return out
}

// npxUnpinned reports an npx-style run of a package without an exact
// version. --no-install runs only what is already installed.
func npxUnpinned(line string) bool {
	m := npxCommand.FindStringSubmatch(line)
	if m == nil {
		return false
	}
	ws := words(m[1])
	if slices.Contains(ws, "--no-install") {
		return false
	}
	for i, w := range ws {
		switch {
		case w == "-p" || w == "--package":
			if i+1 >= len(ws) || !exactPackage.MatchString(ws[i+1]) {
				return true
			}
			return false
		case strings.HasPrefix(w, "--package="):
			return !exactPackage.MatchString(strings.TrimPrefix(w, "--package="))
		case strings.HasPrefix(w, "-"):
			continue
		default:
			return !exactPackage.MatchString(w)
		}
	}
	return true
}

// uvxCommand is uvx or uv tool run (uv's npx).
var uvxCommand = regexp.MustCompile(`(?:^|[\s;&|(])(?:uvx|uv\s+tool\s+run)\s+(.*)$`)

// exactPython is a requirement at one exact version: name==X.Y.Z or
// name@X.Y.Z.
var exactPython = regexp.MustCompile(`^[A-Za-z0-9._-]+(?:\[[^\]]*\])?(?:==|@)v?\d+\.\d+(?:\.\d+)*(?:[-+.]?[0-9A-Za-z.+-]+)?$`)

// uvxValueOptions are the uvx options that take a value as the next word.
var uvxValueOptions = map[string]bool{
	"--python": true, "-p": true, "--with": true, "--with-requirements": true, "--with-editable": true,
	"--index": true, "--index-url": true, "--extra-index-url": true, "--constraints": true, "-c": true,
	"--overrides": true, "--env-file": true,
}

// uvxUnpinned reports a uvx (or uv tool run) of a package without an exact
// version: the tool's own name with @X.Y.Z, or --from with ==X.Y.Z.
func uvxUnpinned(line string) bool {
	m := uvxCommand.FindStringSubmatch(line)
	if m == nil {
		return false
	}
	ws := words(m[1])
	for i := 0; i < len(ws); i++ {
		w := ws[i]
		switch {
		case uvxValueOptions[w]:
			i++
		case w == "--from":
			return i+1 >= len(ws) || !exactPython.MatchString(ws[i+1])
		case strings.HasPrefix(w, "--from="):
			return !exactPython.MatchString(strings.TrimPrefix(w, "--from="))
		case strings.HasPrefix(w, "-"):
			continue
		default:
			return !exactPython.MatchString(w)
		}
	}
	return true
}

// dockerCommand is docker run, pull or create, and the rest of the line.
var dockerCommand = regexp.MustCompile(`(?:^|[\s;&|(])(?:\S*/)?docker\s+(?:container\s+|image\s+)?(run|pull|create)\s+(.*)$`)

// dockerValueOptions are the docker run/create/pull options that take a
// value as the next word.
var dockerValueOptions = map[string]bool{
	"-e": true, "--env": true, "--env-file": true, "-v": true, "--volume": true, "-w": true, "--workdir": true,
	"-p": true, "--publish": true, "-u": true, "--user": true, "--name": true, "--entrypoint": true,
	"--network": true, "--net": true, "--platform": true, "--mount": true, "-l": true, "--label": true,
	"--cpus": true, "-m": true, "--memory": true, "--tmpfs": true, "--add-host": true, "--cap-add": true,
	"--cap-drop": true, "--device": true, "--security-opt": true, "--ulimit": true, "--pull": true,
	"--restart": true, "-h": true, "--hostname": true, "--log-driver": true, "--log-opt": true,
	"--stop-signal": true, "--health-cmd": true, "--shm-size": true, "--ipc": true, "--pid": true,
	"--cidfile": true, "-a": true, "--attach": true, "--gpus": true, "--runtime": true,
}

// dockerTagImage reports a docker run, pull or create whose image is written
// out (no $variable, which only the run knows) and names no digest.
func dockerTagImage(line string) bool {
	m := dockerCommand.FindStringSubmatch(line)
	if m == nil {
		return false
	}
	ws := words(m[2])
	for i := 0; i < len(ws); i++ {
		w := ws[i]
		switch {
		case dockerValueOptions[w]:
			i++
		case strings.HasPrefix(w, "-"):
		default:
			return !strings.Contains(w, "$") && !strings.Contains(w, "@sha256:")
		}
	}
	return false
}

// pipUnhashed reports a pip install that does not run in hash-checking
// mode.
func pipUnhashed(line string) bool {
	return pipInstall.MatchString(line) && !strings.Contains(line, "--require-hashes")
}

// goUnpinned reports a go install or go run of module@version where the
// version is not exact. A package named without a version builds at what
// go.mod requires; @latest is the latest rule's.
func goUnpinned(line string) bool {
	m := goCommand.FindStringSubmatch(line)
	if m == nil {
		return false
	}
	for _, w := range words(m[1]) {
		if strings.HasPrefix(w, "-") {
			continue
		}
		if _, version, ok := strings.Cut(w, "@"); ok && version != "latest" && !exactModule.MatchString(version) {
			return true
		}
	}
	return false
}

// logicalLine is a command line of a script: continuation lines joined, and
// the line (counted from 0) it starts on.
type logicalLine struct {
	text   string
	offset int
}

// logicalLines splits a shell script into its command lines, skipping
// comment lines and joining backslash continuations.
func logicalLines(script string) []logicalLine {
	var out []logicalLine
	var cur strings.Builder
	start := -1
	for i, raw := range strings.Split(script, "\n") {
		if start < 0 && strings.HasPrefix(strings.TrimSpace(raw), "#") {
			continue
		}
		if start < 0 {
			start = i
		}
		trimmed := strings.TrimRight(raw, " \t\r")
		if body, ok := strings.CutSuffix(trimmed, `\`); ok {
			cur.WriteString(body + " ")
			continue
		}
		if strings.HasSuffix(trimmed, "|") || strings.HasSuffix(trimmed, "&&") {
			cur.WriteString(trimmed + " ") // the command goes on on the next line
			continue
		}
		cur.WriteString(raw)
		out = append(out, logicalLine{text: cur.String(), offset: start})
		cur.Reset()
		start = -1
	}
	if start >= 0 {
		out = append(out, logicalLine{text: cur.String(), offset: start})
	}
	return out
}

// scriptRef is a repository script a run block names.
var scriptRef = regexp.MustCompile(`(?:^|[\s"'=(])(?:\./)?((?:[A-Za-z0-9_.-]+/)*scripts/[A-Za-z0-9_.-]+\.sh)\b`)

// codeAuditor applies runTimeCode to the credentialed jobs of one workflow
// and to the scripts they name, read from root.
type codeAuditor struct {
	root string
	pol  policy
	// used collects the pol.taggedImages entries that excused a step, so
	// stale ones can be reported.
	used map[string]bool
}

// audit returns the run-time-code findings of wf.
func (a codeAuditor) audit(wf *workflowFile) (findings []finding, credentialed int) {
	for _, j := range wf.jobs {
		why := credential(wf, j, a.pol)
		if why == "" || j.uses != "" {
			continue
		}
		credentialed++
		findings = append(findings, a.auditCredentialedSteps(wf, j, fmt.Sprintf("job %s %s", j.id, why))...)
		for _, s := range j.steps {
			if s.run == "" {
				continue
			}
			ctx := fmt.Sprintf("job %s %s", j.id, why)
			findings = append(findings, matchCode(wf.path, s.runLine, s.run, ctx)...)
			workdir := s.workdir
			if workdir == "" {
				workdir = j.workdir
			}
			seen := map[string]bool{}
			for _, l := range logicalLines(s.run) {
				findings = append(findings, a.followScripts(l.text, workdir, wf.path, s.runLine+l.offset, ctx, seen)...)
			}
		}
	}
	return findings, credentialed
}

// followScripts audits every repository script text names, and the scripts
// those name, as code of the job that runs them. A script that cannot be
// read is a finding: what the job runs must be judged.
func (a codeAuditor) followScripts(text, workdir, file string, line int, ctx string, seen map[string]bool) []finding {
	var findings []finding
	for _, m := range scriptRef.FindAllStringSubmatch(text, -1) {
		// Repository paths as the workflow writes them (slash-separated on
		// every OS), so a finding names the same file everywhere.
		rel := path.Join(workdir, m[1])
		if seen[rel] {
			continue
		}
		seen[rel] = true
		data, err := os.ReadFile(filepath.Join(a.root, filepath.FromSlash(rel)))
		if err != nil {
			findings = append(findings, finding{
				file: file, line: line, rule: ruleRunTimeCode,
				msg: fmt.Sprintf("%s: runs %s, which cannot be read, so cannot be judged: %v", ctx, rel, err),
			})
			continue
		}
		reached := fmt.Sprintf("%s (reached from %s:%d)", ctx, file, line)
		findings = append(findings, matchCode(rel, 1, string(data), reached)...)
		for _, l := range logicalLines(string(data)) {
			findings = append(findings, a.followScripts(l.text, workdir, rel, 1+l.offset, ctx, seen)...)
		}
	}
	return findings
}

// read returns the repository file rel (slash-separated, from root).
func (a codeAuditor) read(rel string) ([]byte, error) {
	data, err := os.ReadFile(filepath.Join(a.root, filepath.FromSlash(rel)))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", rel, err)
	}
	return data, nil
}

// joinRel joins repository paths as the workflow writes them.
func joinRel(dir, name string) string {
	return path.Join(dir, name)
}

// matchCode applies runTimeCode to every command line of script, which
// starts on line first of file.
func matchCode(file string, first int, script, ctx string) []finding {
	var findings []finding
	for _, l := range logicalLines(script) {
		for _, r := range runTimeCode {
			if r.match(l.text) {
				findings = append(findings, finding{
					file: file, line: first + l.offset, rule: ruleRunTimeCode,
					msg: fmt.Sprintf("%s: %s (%s)", ctx, r.why, r.name), check: r.name,
				})
			}
		}
	}
	return findings
}
