// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Command audit_workflow_pins fails when the GitHub Actions workflows or the
// Dependabot configuration break the repository's supply-chain rules.
//
// Every workflow is read with its YAML aliases resolved (an aliased
// permissions or env block counts as written out; a finding inside one
// points at the anchored node). Nine rules, each a finding per line that
// breaks it:
//
//   - pin: every `uses:` in .github/workflows/*.yml (job-level reusable
//     workflows and steps alike) is a remote action or reusable workflow
//     pinned to a full 40-hex commit SHA with the version in a comment on the
//     same line (`uses: actions/checkout@3d3c…90b1 # v7.0.1`, what Dependabot
//     reads and updates), a local action or workflow (`./…`), or a container
//     action pinned by digest (`docker://image@sha256:…`). A tag or a branch
//     can be moved by whoever controls the action's repository.
//   - checkout: every actions/checkout step sets `persist-credentials:
//     false`, so the job's token is not left in .git/config for every later
//     step (and every action it runs) to read. A job that really pushes with
//     that token is declared in policy.go with its reason; a declaration no
//     job uses is itself a finding. So is `allow-unsafe-pr-checkout`, which
//     takes a fork's commit into a run with this repository's token or
//     secrets, anywhere but in a job policy.go declares with its reason; that
//     job runs published actions only, no local or container action, and no
//     run: from the checkout on. What a published action does with the tree
//     is not judged, nor is a run: that fetches a fork's code itself.
//   - cooldown: every update entry of .github/dependabot.yml states a
//     cooldown of at least 7 days (default-days, and any semver-*-days it
//     sets), so a compromised release has time to be yanked before it is
//     proposed.
//   - run-time-code: a credentialed job runs no code resolved when it runs:
//     no npx, npm exec/x, pnpm dlx, yarn dlx or bunx without an exact
//     version, no @latest, no download piped into a shell or an interpreter
//     (by name or path, behind sudo or env, or from $(…) or <(…)), no go
//     install or go run at anything but an exact version. A job is
//     credentialed when its permissions (or, without its own, the
//     workflow's) grant any scope at write, or write-all, or set none, or
//     when the job or the workflow-level env reads a secret policy.go does
//     not declare read-only. Its run: blocks are read, and so are the
//     repository scripts (scripts/*.sh) they name, and the scripts those
//     name; a named script that cannot be read is a finding. Also refused
//     there: pip install without --require-hashes; uvx or uv tool run
//     without an exact version; docker run, pull or create of an image
//     written out without a digest (a $variable is not judged); and make in
//     command position, directly or behind sh -c, bash -c, xargs, timeout
//     and the usual wrappers, whose recipes are not followed (run the
//     commands in the step). A goreleaser/goreleaser-action step has its configuration read
//     (--config/-f in args, or GoReleaser's own file names in workdir):
//     before/after hooks, build hooks and the cmd and args of every sign,
//     sbom and publisher are judged as commands, and the scripts they name
//     followed; a configuration that cannot be found or parsed is a finding.
//     Not read there: universal_binaries and archives hooks, dockers/kos
//     (their base images) and includes (GoReleaser Pro, which can fetch
//     configuration from a URL); .goreleaser.yml uses none of them.
//   - image: a credentialed job starts no container image named by a tag.
//     Its container: and services: images name a digest
//     (name:tag@sha256:…); the actions of imageInputs (setup-qemu-action's
//     image, setup-buildx-action's driver-opts image=, unless the driver
//     starts no builder) are given one, since their defaults are tags; and
//     the actions of containerActions, which run an image their SHA pin does
//     not fix (pypa/gh-action-pypi-publish), are refused there, unless
//     policy.go declares one for that job with its reason
//     (ossf/scorecard-action in scorecard.yml). The job is then held to a
//     token that writes nothing but id-token, to cache-mode: none and to no
//     secret, and a declaration no job uses is itself a finding.
//   - cache: a credentialed job uses no Actions cache, which any run of the
//     repository can write, through what this audit knows: actions/cache
//     (and its restore and save) is refused; setup-go sets cache: false,
//     setup-node package-manager-cache: false and no cache:, setup-python
//     no cache:, setup-qemu-action cache-image: false and
//     setup-buildx-action cache-binary: false (cacheInputs); and no input
//     of any step names a type=gha BuildKit cache (build-push-action's
//     cache-from and cache-to). A cache another action opens on its own is
//     not seen.
//   - shape: what the other rules would misread is reported: a permissions
//     block that is neither a mapping nor a scalar (judged as able to
//     write), a YAML merge key (<<), and an alias nested in itself.
//   - download: in every job, a file a run: block fetches with curl or wget
//     (to a file by -o/-O/--output/--output-document/>, or wget's default)
//     is named by a check in the same step, a sha256sum/sha512sum/shasum -c
//     or cosign verify-blob, gh attestation verify, minisign -V or gpg
//     --verify line that mentions that file (or its last path element) as a
//     word, and does not name the newest release; a download piped into
//     anything but a text reader (jq, grep, head, sed, awk, …) is a finding
//     whatever follows, since nothing can check it before it is used; a
//     global npm/pnpm install is of a local file (./x, /x, $DIR/x) a check
//     names; pip installs use --require-hashes; gem, cargo, pipx and uv tool
//     installs are refused; go install names an exact version (the Go
//     checksum database then fixes the bytes); every env value whose name
//     ends in _VERSION is one exact version; and every tool-installing
//     action (policy.go's installers table) is given an exact version, or
//     the file input that pins it, and an install mode that verifies.
//   - trigger (ported from gitlab-mcp-server's audit_supply_chain rule 9,
//     triggers.go): a job's or a step's if: that compares github.event_name
//     with an event the workflow does not run on is a finding, since with ==
//     it never holds (what it guards is skipped and the run still reports
//     success) and with != it always holds (it excludes nothing; a step kept
//     off pull_request that way runs on pull_request_target with the
//     secrets). The comparison is read with the context on either side,
//     either quote, and names compared ignoring case, as GitHub compares
//     strings. The events a workflow runs on are those its on: key names
//     (one event, a list or a mapping), workflow_call aside: a called
//     workflow's github context is its caller's, so github.event_name there
//     is the caller's event and never workflow_call. A workflow that names
//     workflow_call also runs on the events of every workflow of the
//     directory that calls it (uses: ./.github/workflows/<file>), through any
//     chain of calls; a caller in another repository is not seen, so a
//     reusable workflow nothing here calls runs on its own events only. And
//     a workflow that runs on pull_request_target, directly or through a
//     caller, has no actions/checkout step: it holds a write token and the
//     repository's secrets on a fork's pull request, so actions/checkout at
//     any reference, the base branch's included, is a finding there (no
//     workflow here needs one, and the rule reads no ref). Only the if: of
//     jobs and steps is read, as gitlab-mcp-server reads it: a comparison in
//     another key (timeout-minutes, env, environment, a with: input) picks a
//     value rather than whether anything runs, and is not judged; nor is a
//     comparison written another way (contains(…, github.event_name),
//     github['event_name'], an input or a variable). Also not seen: a
//     reusable workflow called by its full reference
//     (owner/repo/.github/workflows/r.yml@sha, this repository's own
//     included) is not followed, so a checkout in it under a
//     pull_request_target caller goes unreported; the events a reusable
//     workflow inherits are the union of all its callers' events, whatever
//     the calling job's own if: says (a caller job under
//     if: github.event_name == 'push' does not narrow them); and the
//     pull_request_target half reads actions/checkout steps only, not a
//     run: block that fetches the pull request's code (git clone, git
//     fetch, gh pr checkout) nor a local composite action that does.
//
// What it does not read. Offline: it parses YAML and shell text and nothing
// else, so it cannot tell whether a SHA is the commit its comment names
// (Dependabot keeps the two together), nor whether a checksum it is shown is
// the right one or comes from the same server as the file. Of a Go command
// a credentialed job runs it checks the version, not what the packages
// import (gitlab-mcp-server's stricter "this module, importing std and this
// module only" is not adopted). It reads a
// command only where it is written as one: make targets (refused, not
// followed, in a credentialed job; make reached any other way, such as a
// variable holding its name, is not seen), the Node and
// Python scripts of scripts/, a script reached through "$(dirname "$0")",
// a download kept in a variable or a function and run on a later line, and
// the code of actions, local composite actions (uses: ./…) included, are
// not followed. A check counts when it names the file; whether it covers
// it exactly (a grep of a checksums file, say) is not judged. Version pins
// are recognized only in env names ending in _VERSION (KOMAC_VER or NODE_V
// would escape), and in the installer actions' inputs. `make check` and CI
// run it.
//
//	go run ./cmd/audit_workflow_pins                       # .github/workflows
//	go run ./cmd/audit_workflow_pins -dir path/to/.github/workflows
//
// The Dependabot file and the scripts are found from -dir: its parent's
// dependabot.yml, and the repository two levels up.
//
// Exit codes: 0 no finding, 1 a finding or an unreadable file, 2 bad
// arguments.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

const toolName = "audit_workflow_pins"

// policyFile is what a finding about a declared exception names: the file of
// this package that declares it.
const policyFile = "policy.go"

// The rules, as findings name them.
const (
	rulePin         = "pin"
	ruleCheckout    = "checkout"
	ruleCooldown    = "cooldown"
	ruleRunTimeCode = "run-time-code"
	ruleDownload    = "download"
	ruleImage       = "image"
	ruleCache       = "cache"
	ruleShape       = "shape"
	ruleTrigger     = "trigger"
)

func main() {
	os.Exit(realMain(os.Args[1:], os.Stdout, os.Stderr))
}

// realMain is main without the process, returning the exit code.
func realMain(args []string, stdout, stderr io.Writer) int {
	return run(args, stdout, stderr, repoPolicy)
}

// run parses the arguments and audits under pol.
func run(args []string, stdout, stderr io.Writer, pol policy) int {
	fs := flag.NewFlagSet(toolName, flag.ContinueOnError)
	fs.SetOutput(stderr)
	dir := fs.String("dir", ".github/workflows", "directory of workflow files (*.yml, *.yaml)")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() != 0 {
		_, _ = fmt.Fprintf(stderr, "%s: unexpected arguments %q\n", toolName, fs.Args())
		return 2
	}
	rep, err := auditRepo(*dir, pol)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "%s: %v\n", toolName, err)
		return 1
	}
	for _, f := range rep.findings {
		_, _ = fmt.Fprintln(stderr, f)
	}
	if len(rep.findings) > 0 {
		_, _ = fmt.Fprintf(stderr, "%s: %d findings (see the command's doc comment)\n", toolName, len(rep.findings))
		return 1
	}
	_, _ = fmt.Fprintf(stdout, "%s: %d uses: references pinned, %d checkouts without credentials, %d credentialed jobs clean, %d github.event_name tests on events their workflow runs on, %d Dependabot entries with a cooldown\n",
		toolName, rep.uses, rep.checkouts, rep.credentialed, rep.eventTests, rep.updates)
	return 0
}

// finding is one place that breaks a rule.
type finding struct {
	file string
	line int
	rule string
	msg  string
	// check names the pattern that matched, when two rules share one
	// (go-install), so the same words are reported once.
	check string
}

func (f finding) String() string {
	if f.line == 0 {
		return fmt.Sprintf("%s: [%s] %s", f.file, f.rule, f.msg)
	}
	return fmt.Sprintf("%s:%d: [%s] %s", f.file, f.line, f.rule, f.msg)
}

// report is the outcome of an audit.
type report struct {
	findings                                           []finding
	uses, checkouts, credentialed, updates, eventTests int
}

// auditRepo audits every workflow of dir, the dependabot.yml beside it and
// the scripts of the repository above it, returning the findings in file
// and line order.
func auditRepo(dir string, pol policy) (report, error) {
	var rep report
	files, err := workflowFiles(dir)
	if err != nil {
		return rep, err
	}
	used := map[string]bool{}
	code := codeAuditor{root: filepath.Dir(filepath.Dir(dir)), pol: pol, used: used}
	// Every workflow is parsed before any is judged: the trigger rule reads
	// a reusable workflow's events off the workflows that call it.
	docs := make([]*yaml.Node, len(files))
	wfs := make([]*workflowFile, len(files))
	shapes := make([][]finding, len(files))
	for i, file := range files {
		data, readErr := os.ReadFile(file) //nolint:gosec // a workflow file of this repository
		if readErr != nil {
			return rep, fmt.Errorf("read %s: %w", file, readErr)
		}
		docs[i] = &yaml.Node{}
		if parseErr := yaml.Unmarshal(data, docs[i]); parseErr != nil {
			return rep, fmt.Errorf("parse %s: %w", file, parseErr)
		}
		shapes[i] = resolveAliases(file, docs[i])
		wfs[i] = workflowFromNode(file, docs[i])
	}
	events := workflowEvents(wfs)
	for i, wf := range wfs {
		// Each file's alias findings come first, then its rules', as when
		// every file was parsed and judged in one pass.
		rep.findings = append(rep.findings, shapes[i]...)
		rep.auditWorkflow(docs[i], wf, events[filepath.Base(wf.path)], code, used)
	}
	for _, key := range sortedKeys(pol.checkoutCredentials) {
		if !used[key] {
			rep.findings = append(rep.findings, finding{
				file: policyFile, rule: ruleCheckout,
				msg: fmt.Sprintf("checkoutCredentials declares %s, which no checkout needs: remove it", key),
			})
		}
	}
	for _, key := range sortedKeys(pol.forkCheckouts) {
		if !used[forkKey(key)] {
			rep.findings = append(rep.findings, finding{
				file: policyFile, rule: ruleCheckout,
				msg: fmt.Sprintf("forkCheckouts declares %s, which checks out no fork's tree: remove it", key),
			})
		}
	}
	for _, key := range sortedKeys(pol.taggedImages) {
		if !used[key] {
			rep.findings = append(rep.findings, finding{
				file: policyFile, rule: ruleImage,
				msg: fmt.Sprintf("taggedImages declares %s, which no credentialed job runs: remove it", key),
			})
		}
	}
	dependabot, n, err := auditDependabot(filepath.Join(filepath.Dir(dir), "dependabot.yml"))
	if err != nil {
		return rep, err
	}
	rep.updates = n
	rep.findings = append(rep.findings, dependabot...)
	rep.findings = dedupe(rep.findings)
	return rep, nil
}

// auditWorkflow applies every workflow rule to one parsed file, its aliases
// resolved; events are what github.event_name can be in it.
func (rep *report) auditWorkflow(doc *yaml.Node, wf *workflowFile, events map[string]bool, code codeAuditor, used map[string]bool) {
	pins, n := auditPins(wf.path, doc)
	rep.uses += n
	checkouts, n := auditCheckouts(wf, code.pol, used)
	rep.checkouts += n
	runTime, n := code.audit(wf)
	rep.credentialed += n
	triggers, n := auditTriggers(wf, events)
	rep.eventTests += n
	rep.findings = append(rep.findings, pins...)
	rep.findings = append(rep.findings, checkouts...)
	rep.findings = append(rep.findings, runTime...)
	rep.findings = append(rep.findings, auditDownloads(wf)...)
	rep.findings = append(rep.findings, auditPermissionShapes(wf)...)
	rep.findings = append(rep.findings, triggers...)
}

// workflowFiles lists the workflow files of dir, sorted.
func workflowFiles(dir string) ([]string, error) {
	var files []string
	for _, pattern := range []string{"*.yml", "*.yaml"} {
		matches, err := filepath.Glob(filepath.Join(dir, pattern))
		if err != nil {
			return nil, fmt.Errorf("glob %s: %w", dir, err)
		}
		files = append(files, matches...)
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("no workflow files in %s", dir)
	}
	slices.Sort(files)
	return files, nil
}

// exceptionKey names a job in policy tables: "<workflow file>/<job id>".
func exceptionKey(path, jobID string) string {
	return filepath.Base(path) + "/" + jobID
}

// dedupe drops repeated findings (one install can break the run-time and the
// download rule with the same words) and sorts them by file and line.
func dedupe(in []finding) []finding {
	seen := map[string]bool{}
	var out []finding
	for _, f := range in {
		key := fmt.Sprintf("%s\x00%d\x00%s\x00%s", f.file, f.line, f.check, f.msg)
		if f.check != "" {
			key = fmt.Sprintf("%s\x00%d\x00%s", f.file, f.line, f.check)
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, f)
	}
	slices.SortStableFunc(out, func(a, b finding) int {
		if c := strings.Compare(a.file, b.file); c != 0 {
			return c
		}
		return a.line - b.line
	})
	return out
}
