// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package ledger is the record the live e2e suite writes while it runs
// (test/e2e/.ledger.json) and the e2e coverage commands read afterwards.
//
// The suite (test/e2e/suite) owns the writing: every action call a scenario
// makes is counted per action, surface and test, with what the scenario
// expected of it (success, failure, nothing, a cleanup); every scenario
// subtest leaves its final status; every run leaves its provenance. Two
// commands read it: cmd/audit_e2e_gaps (the quick verdict after a run) and
// cmd/audit_e2e_coverage (the committed coverage record).
//
// Version 3 is the document below: version 2 plus what the server's own
// audit log (D22) said of each call through the binary (Dispatched), which
// the coverage record's asserted credit rests on. A version 2 ledger reads
// as one whose calls no audit record confirmed. A version 1 ledger, the
// bare action -> surface -> {calls, successes} map earlier suites wrote, is
// still read, as actions without tests, runs or statuses.
package ledger

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
)

// Version is the document version this package writes.
const Version = 3

// versionUnconfirmed is the last version without audit confirmations.
const versionUnconfirmed = 2

// Kind is what the scenario expected of a call.
type Kind string

// The call kinds.
const (
	// KindCall is a call whose result the scenario inspects itself (T.Call).
	KindCall Kind = "call"
	// KindMust is a call that must succeed (T.Must, T.MustConfirm and
	// helpers that fail the scenario on an error).
	KindMust Kind = "must"
	// KindMustFail is a call that must fail (T.MustFail).
	KindMustFail Kind = "must_fail"
	// KindCleanup is a best-effort call at the end of a scenario; only
	// successful ones are recorded.
	KindCleanup Kind = "cleanup"
)

// Test statuses.
const (
	StatusPass = "pass"
	StatusFail = "fail"
	StatusSkip = "skip"
)

// Unattributed is the test name of calls recorded without one (a cleanup
// closure that only knows its surface).
const Unattributed = "(unattributed)"

// maxErrorText bounds the error text kept per cell. Long enough for the
// part of an error a declaration reads after a long prefix and URL (a
// template download's HTTP status follows some 400 bytes of context).
const maxErrorText = 800

// Counts are the calls of one action on one surface, in total or by one test.
type Counts struct {
	// Calls is every recorded call; Successes those that did not return an
	// error, cleanups included (what cmd/audit_e2e_gaps counts).
	Calls     int `json:"calls"`
	Successes int `json:"successes"`
	// Cleanups is the successful cleanup calls among Successes.
	Cleanups int `json:"cleanups,omitempty"`
	// ExpectedFailures is the MustFail calls that failed as expected.
	ExpectedFailures int `json:"expectedFailures,omitempty"`
	// MustSuccesses is the successful calls that had to succeed (KindMust).
	MustSuccesses int `json:"mustSuccesses,omitempty"`
	// Asserted is the calls that had to succeed (KindMust) whose success
	// the server's audit record confirmed: a "tool call" record on the
	// call's surface, naming its action, with outcome ok (Dispatched).
	Asserted int `json:"asserted,omitempty"`
	// Confirmed is every call outside a cleanup the audit record confirmed
	// as ok, Asserted included.
	Confirmed int `json:"confirmed,omitempty"`
	// Previews is the calls the audit record says safe mode previewed.
	Previews int `json:"previews,omitempty"`
}

func (c *Counts) add(o Counts) {
	c.Calls += o.Calls
	c.Successes += o.Successes
	c.Cleanups += o.Cleanups
	c.ExpectedFailures += o.ExpectedFailures
	c.MustSuccesses += o.MustSuccesses
	c.Asserted += o.Asserted
	c.Confirmed += o.Confirmed
	c.Previews += o.Previews
}

// Entry is one action on one surface.
type Entry struct {
	Counts
	// LastError is the start of the last error text a call returned.
	LastError string `json:"lastError,omitempty"`
	// Tests splits the counts by test (the full name of the subtest that
	// made the calls, such as TestCore_Containers/dynamic).
	Tests map[string]*Counts `json:"tests,omitempty"`
}

// TestResult is the final status of one scenario subtest.
type TestResult struct {
	Status string `json:"status"`
	// Reason is what a skipped test gave as its reason.
	Reason string `json:"reason,omitempty"`
}

// Run is the provenance of one go test invocation that wrote to the ledger.
type Run struct {
	ID            string `json:"id"`
	Started       string `json:"started"`
	Finished      string `json:"finished"`
	Commit        string `json:"commit,omitempty"`
	Dirty         bool   `json:"dirty,omitempty"`
	ArcaneVersion string `json:"arcaneVersion,omitempty"`
	GoVersion     string `json:"goVersion,omitempty"`
	// Filter and SkipFilter are go test's -run and -skip, when given: a
	// filtered run is not a claim about the tests it left out.
	Filter     string `json:"filter,omitempty"`
	SkipFilter string `json:"skipFilter,omitempty"`
	// ExitCode is what m.Run returned, or ExitTimeout for a checkpoint.
	ExitCode int `json:"exitCode"`
	// TimedOut says the run is a checkpoint (Saver): saved shortly before
	// go test's -timeout ended the process, with what it had recorded.
	TimedOut bool `json:"timedOut,omitempty"`
	// Transport is how the scenarios reached arcane-mcp: stdio or http
	// through the real binary, inproc for a server built in the test
	// process; empty in ledgers written before it was recorded.
	Transport string `json:"transport,omitempty"`
	// Host is the machine whose Docker ran the estate, as its daemon
	// describes it; nil when no daemon answered.
	Host *Host `json:"host,omitempty"`
	// CI is the GitHub Actions run that ran the suite; nil outside one.
	CI *CIRun `json:"ci,omitempty"`
}

// CIRun names a GitHub Actions run: what makes a record canonical (D59),
// together with a cgroup v2 host and the stdio transport.
type CIRun struct {
	// Repository is owner/name (GITHUB_REPOSITORY).
	Repository string `json:"repository"`
	// RunID and RunAttempt are GITHUB_RUN_ID and GITHUB_RUN_ATTEMPT.
	RunID      string `json:"runId"`
	RunAttempt string `json:"runAttempt,omitempty"`
	// Workflow is the workflow that ran it: GITHUB_WORKFLOW_REF in the
	// suite (the caller's, when e2e.yml is called from release.yml), the
	// run's workflow path when a record is adopted.
	Workflow string `json:"workflow,omitempty"`
	// Public says that anyone can open the run's page. Only adoption sets
	// it, from what GitHub says of the run's repository; the coverage page
	// links the run only then.
	Public bool `json:"public,omitempty"`
}

// CIFromEnv reads the GitHub Actions run from the environment getenv gives,
// or returns nil outside GitHub Actions.
func CIFromEnv(getenv func(string) string) *CIRun {
	if getenv("GITHUB_ACTIONS") != "true" || getenv("GITHUB_RUN_ID") == "" {
		return nil
	}
	return &CIRun{
		Repository: getenv("GITHUB_REPOSITORY"), RunID: getenv("GITHUB_RUN_ID"),
		RunAttempt: getenv("GITHUB_RUN_ATTEMPT"), Workflow: getenv("GITHUB_WORKFLOW_REF"),
	}
}

// Host describes the machine whose Docker daemon ran the estate: what a
// host-dependent outcome depends on (Arcane's backup.restore needs cgroup v2
// in nested Docker). It names no machine: Docker's host name and IDs are left
// out.
type Host struct {
	// OS is the daemon's operating system ("Ubuntu 24.04.5 LTS").
	OS string `json:"os,omitempty"`
	// Kernel is the kernel's major and minor version ("6.8"), which
	// KernelSeries cuts it to: the rest of a release string can name a
	// vendor build or a machine.
	Kernel string `json:"kernel,omitempty"`
	// Arch is the daemon's architecture ("x86_64").
	Arch string `json:"arch,omitempty"`
	// Docker is the daemon's version.
	Docker string `json:"docker,omitempty"`
	// CgroupVersion is "1" or "2", as the daemon reports it.
	CgroupVersion string `json:"cgroupVersion,omitempty"`
}

// Ledger is the whole document. The zero value is not ready; use New.
type Ledger struct {
	Version int                          `json:"version"`
	Runs    []Run                        `json:"runs"`
	Actions map[string]map[string]*Entry `json:"actions"`
	Tests   map[string]*TestResult       `json:"tests"`

	mu sync.Mutex
}

// New returns an empty ledger.
func New() *Ledger {
	return &Ledger{Version: Version, Actions: map[string]map[string]*Entry{}, Tests: map[string]*TestResult{}}
}

// Call records one action call.
func (l *Ledger) Call(test, id, surface string, kind Kind, ok bool, errText string) {
	if test == "" {
		test = Unattributed
	}
	var c Counts
	c.Calls = 1
	switch {
	case ok:
		c.Successes = 1
		switch kind {
		case KindCleanup:
			c.Cleanups = 1
		case KindMust:
			c.MustSuccesses = 1
		case KindCall, KindMustFail:
		}
	case kind == KindMustFail:
		c.ExpectedFailures = 1
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	e := l.entry(id, surface)
	e.add(c)
	if !ok && errText != "" {
		e.LastError = truncate(errText)
	}
	if e.Tests[test] == nil {
		e.Tests[test] = &Counts{}
	}
	e.Tests[test].add(c)
}

// Dispatched records what the server's audit record said of one call the
// suite also recorded with Call (same test, action, surface and kind):
// outcome is the record's outcome (toolutil's OutcomeOK, OutcomePreviewed,
// ...). Only a record that names the call's action on its surface may be
// passed, so an ok outcome confirms the call ran the action it asked for.
// succeeded is whether the call's own result succeeded: an ok record counts
// only for a call that succeeded, since a record matched to a failed call
// (a lagging record of an earlier call of the same action) confirms nothing
// of it. A cleanup's record adds nothing.
func (l *Ledger) Dispatched(test, id, surface string, kind Kind, outcome string, succeeded bool) {
	if test == "" {
		test = Unattributed
	}
	var c Counts
	switch {
	case kind == KindCleanup:
		return
	case outcome == OutcomeOK && succeeded:
		c.Confirmed = 1
		if kind == KindMust {
			c.Asserted = 1
		}
	case outcome == OutcomePreviewed:
		c.Previews = 1
	default:
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	e := l.entry(id, surface)
	e.add(c)
	if e.Tests[test] == nil {
		e.Tests[test] = &Counts{}
	}
	e.Tests[test].add(c)
}

// The audit outcomes Dispatched counts (toolutil's OutcomeOK and
// OutcomePreviewed; toolutil is not imported here).
const (
	OutcomeOK        = "ok"
	OutcomePreviewed = "previewed"
)

// TestDone records the final status of a test.
func (l *Ledger) TestDone(test, status, reason string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	prev := l.Tests[test]
	if reason == "" && prev != nil {
		reason = prev.Reason
	}
	l.Tests[test] = &TestResult{Status: status, Reason: truncate(reason)}
}

// SkipReason remembers why a test is skipping, before its status is known.
func (l *Ledger) SkipReason(test, reason string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.Tests[test] == nil {
		l.Tests[test] = &TestResult{Status: StatusSkip}
	}
	l.Tests[test].Reason = truncate(reason)
}

// AddRun appends a run's provenance.
func (l *Ledger) AddRun(r Run) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.Runs = append(l.Runs, r)
}

func (l *Ledger) entry(id, surface string) *Entry {
	if l.Actions[id] == nil {
		l.Actions[id] = map[string]*Entry{}
	}
	e := l.Actions[id][surface]
	if e == nil {
		e = &Entry{Tests: map[string]*Counts{}}
		l.Actions[id][surface] = e
	}
	if e.Tests == nil {
		e.Tests = map[string]*Counts{}
	}
	return e
}

// Merge adds other into l: counts add up, runs append, a test's later status
// replaces an earlier one, and the version is the older of the two (a
// ledger part of which no audit confirmed is not a confirmed one). Partial
// runs (-run) written to one file add up.
func (l *Ledger) Merge(other *Ledger) {
	l.mu.Lock()
	defer l.mu.Unlock()
	// A ledger is as confirmed as its least confirmed part.
	l.Version = min(l.Version, other.Version)
	l.Runs = append(l.Runs, other.Runs...)
	for id, bySurface := range other.Actions {
		for surface, oe := range bySurface {
			if oe != nil {
				l.entry(id, surface).merge(oe)
			}
		}
	}
	for test, r := range other.Tests {
		cp := *r
		l.Tests[test] = &cp
	}
}

// merge adds the calls of other, in all and per test, to e, which entry
// made; the error of other, where it has one, is the later.
func (e *Entry) merge(other *Entry) {
	e.add(other.Counts)
	if other.LastError != "" {
		e.LastError = other.LastError
	}
	for test, c := range other.Tests {
		if e.Tests[test] == nil {
			e.Tests[test] = &Counts{}
		}
		e.Tests[test].add(*c)
	}
}

// Confirming reports whether the ledger's calls carry what the server's audit
// log said of them (version 3 and later): an older ledger confirms nothing.
func (l *Ledger) Confirming() bool { return l.Version >= Version }

// Successes reports the successful calls of an action on a surface.
func (l *Ledger) Successes(id, surface string) int {
	if e := l.Actions[id][surface]; e != nil {
		return e.Successes
	}
	return 0
}

// Decode reads a ledger of either version.
func Decode(raw []byte) (*Ledger, error) {
	var probe map[string]json.RawMessage
	if err := json.Unmarshal(raw, &probe); err != nil {
		return nil, fmt.Errorf("decode ledger: %w", err)
	}
	l := New()
	if v, ok := probe["version"]; ok {
		var version int
		if err := json.Unmarshal(v, &version); err != nil || (version != Version && version != versionUnconfirmed) {
			return nil, fmt.Errorf("decode ledger: version %s, this build reads %d and %d (or the unversioned version 1)", v, versionUnconfirmed, Version)
		}
		if err := json.Unmarshal(raw, l); err != nil {
			return nil, fmt.Errorf("decode ledger: %w", err)
		}
		if l.Actions == nil {
			l.Actions = map[string]map[string]*Entry{}
		}
		if l.Tests == nil {
			l.Tests = map[string]*TestResult{}
		}
		return l, nil
	}
	var legacy map[string]map[string]Counts
	if err := json.Unmarshal(raw, &legacy); err != nil {
		return nil, fmt.Errorf("decode ledger (version 1): %w", err)
	}
	l.Version = 1
	for id, bySurface := range legacy {
		for surface, c := range bySurface {
			e := l.entry(id, surface)
			e.Calls, e.Successes = c.Calls, c.Successes
		}
	}
	return l, nil
}

// Load reads a ledger file.
func Load(path string) (*Ledger, error) {
	raw, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		return nil, fmt.Errorf("read ledger: %w", err)
	}
	return Decode(raw)
}

// Encode renders the ledger as indented JSON with sorted keys.
func (l *Ledger) Encode() ([]byte, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetIndent("", "  ")
	if err := enc.Encode(l); err != nil {
		return nil, fmt.Errorf("encode ledger: %w", err)
	}
	return buf.Bytes(), nil
}

// SaveMerged merges l into the ledger already at path (if any) and writes
// the result back, so partial runs add up.
func (l *Ledger) SaveMerged(path string) error {
	merged, err := loadIfPresent(path)
	if err != nil {
		return err
	}
	merged.Merge(l)
	data, err := merged.Encode()
	if err != nil {
		return err
	}
	if err = os.WriteFile(path, data, 0o644); err != nil { //nolint:gosec // the ledger holds no secrets
		return fmt.Errorf("write ledger: %w", err)
	}
	return nil
}

// loadIfPresent loads the ledger at path, or returns an empty one when there
// is no file there.
func loadIfPresent(path string) (*Ledger, error) {
	_, err := os.Stat(path)
	switch {
	case err == nil:
		return Load(path)
	case errors.Is(err, os.ErrNotExist):
		return New(), nil
	default:
		return nil, fmt.Errorf("stat ledger: %w", err)
	}
}

// kernelSeries is the major.minor head of a kernel release.
var kernelSeries = regexp.MustCompile(`^\d+\.\d+`)

// KernelSeries cuts a kernel release ("6.18.44-fc-v242") to its major and
// minor version ("6.18"), or to nothing when it does not start with them.
func KernelSeries(release string) string {
	return kernelSeries.FindString(release)
}

// TopLevel returns the top-level test of a full test name.
func TopLevel(test string) string {
	if before, _, ok := strings.Cut(test, "/"); ok {
		return before
	}
	return test
}

// SortedTests returns the test names of an entry, sorted.
func (e *Entry) SortedTests() []string {
	out := make([]string, 0, len(e.Tests))
	for t := range e.Tests {
		out = append(out, t)
	}
	sort.Strings(out)
	return out
}

func truncate(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) <= maxErrorText {
		return s
	}
	cut := maxErrorText
	for cut > 0 && !utf8Start(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}

// utf8Start reports whether b starts a UTF-8 sequence.
func utf8Start(b byte) bool { return b&0xC0 != 0x80 }
