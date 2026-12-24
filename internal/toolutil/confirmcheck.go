// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
)

// confirmCheckTimeout bounds the reads of one ConfirmCheck together, so a
// slow Arcane delays the question by no more than this.
const confirmCheckTimeout = 15 * time.Second

// ConfirmCheck decides by reading Arcane whether a call that its arguments
// leave harmless is destructive all the same (ActionSpec.ConfirmCheck): what
// a container.lifecycle stop does depends on the unit that runs the
// container, which its ID does not say. It only ever adds a confirmation.
// Dispatch reads once per call and only when the answer can change what
// happens (see judge); what it found goes to the question, the refusal and
// the safe-mode preview.
type ConfirmCheck struct {
	// When names the calls worth the read, judged as DestructiveWhen's
	// conditions are.
	When []DestructiveCondition
	// Says is the fact Read looks for, in the texts that list destructive
	// calls, after When's own text: printable ASCII without ';' (D47). It
	// must cover the calls Read could not tell about too.
	Says string
	// Note is what such a call does, shown after the finding: it must also
	// read well after one that is Unsure. Printable ASCII without ';' (D47).
	Note string
	// Read looks the call up in Arcane, with requests that change nothing
	// and the deadline ctx carries. err is the failed read the Finding could
	// not get past, if any: when it shows that the action itself cannot run
	// now (readStopsCall), dispatch refuses the call with it, as a failed run
	// is described, and asks nothing. Otherwise the Finding decides.
	Read func(ctx context.Context, deps *Deps, spec *ActionSpec, args map[string]any) (f Finding, err error)
}

// Finding is what a ConfirmCheck read about one call. Its zero value is an
// ordinary call, which runs without a question.
type Finding struct {
	// Text says what was found, or, when Unsure, what could not be read
	// (see ReadFailure): one or more sentences. A name taken from Arcane goes
	// through QuoteValue.
	Text string
	// Unsure marks a call the check could not tell about: it asks too, and
	// the texts say "may be destructive".
	Unsure bool
}

// asks reports a finding that makes the call need confirmation.
func (f Finding) asks() bool { return f.Unsure || f.Text != "" }

// ReadFailure is why a read of a ConfirmCheck failed, for Finding.Text: a
// fixed cause, never Arcane's own words, which could otherwise rewrite the
// question the user answers.
func ReadFailure(err error) string {
	if ae, ok := errors.AsType[*arcane.APIError](err); ok {
		return fmt.Sprintf("Arcane answered %d", ae.Status)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "Arcane did not answer in time"
	}
	return "the request failed"
}

// checks reports whether the action has a ConfirmCheck and args are of a
// call worth its read.
func (s *ActionSpec) checks(args map[string]any) bool {
	return s.ConfirmCheck != nil && slices.ContainsFunc(s.ConfirmCheck.When, func(c DestructiveCondition) bool {
		return c.matchesArg(args, s.InputSchema)
	})
}

// check runs the action's ConfirmCheck within confirmCheckTimeout. err is
// the check's failed read only when it stops the call (readStopsCall).
func (s *ActionSpec) check(ctx context.Context, deps *Deps, args map[string]any) (Finding, error) {
	ctx, cancel := context.WithTimeout(ctx, confirmCheckTimeout)
	defer cancel()
	f, err := s.ConfirmCheck.Read(ctx, deps, s, args)
	if err != nil && readStopsCall(err) {
		return Finding{}, err
	}
	return f, nil
}

// environmentDisabled is the environment proxy's 400 on every route of an
// environment that is disabled (Arcane v3.4.2 middleware/environment.go:152).
var environmentDisabled = []string{"environment is disabled"}

// readStopsCall reports a failed read of a ConfirmCheck that the action
// would meet as well, so that asking the user about the call would only
// precede that failure, and lose its hint: no answer from Arcane at all (the
// connection, the name, TLS, or the destination guard of HTTP endpoint mode),
// a credential Arcane refuses (401), and answers about the whole environment:
// one that does not exist (404, environmentMissing), is disabled (400), or
// whose agent or Docker daemon Arcane cannot reach (unreachableOf). A 403 is
// not one: the credential may hold the action's permission without the
// read's. Nor is a read that ran out of time, since Arcane may only be slow
// and the action's deadline is longer, or an answer about the resource
// itself, or one this server could not parse.
func readStopsCall(err error) bool {
	ae, answered := errors.AsType[*arcane.APIError](err)
	if !answered {
		_, sent := errors.AsType[*url.Error](err)
		return sent && !errors.Is(err, context.DeadlineExceeded)
	}
	switch ae.Status {
	case http.StatusUnauthorized:
		return true
	case http.StatusNotFound:
		if environmentMissing(ae) {
			return true
		}
	case http.StatusBadRequest:
		return saysWhole(ae, environmentDisabled)
	}
	return unreachableOf(ae) != reached
}

// judgement is what dispatch decided about one call. It is computed once
// and passed down: a second look at the same facts could disagree with the
// first and let a call run that was asked about.
type judgement struct {
	// destructive is whether the call needs confirmation.
	destructive bool
	// finding is what the action's ConfirmCheck read, when that is why.
	finding Finding
	// err is the failed read of the ConfirmCheck that stops the call
	// (readStopsCall): dispatch refuses the call with it.
	err error
}

// judge decides whether a call is destructive, by its arguments and, for
// one its action's ConfirmCheck covers, by what that check reads. judged is
// false for a covered call that comes with confirm: true: whatever the read
// found, the call would run, so nothing is read. Safe mode reads all the
// same, because its preview says whether the call is destructive. A call that
// brings the user's answer to this server's own question about it was judged
// when the question was asked, and goes to confirm without a second read.
// A read whose failure the action would meet too sets j.err, and the call
// fails with it, in safe mode as well, before any question.
func judge(ctx context.Context, deps *Deps, policy Policy, call Call, args map[string]any) (j judgement, judged bool) {
	spec := call.Spec
	j.destructive = spec.DestructiveFor(args)
	switch {
	case j.destructive || !spec.checks(args):
		return j, true
	case call.Confirm && !policy.SafeMode:
		return j, false
	case answersQuestion(deps, policy, call, args):
		j.destructive = true
		return j, true
	}
	j.finding, j.err = spec.check(ctx, deps, args)
	j.destructive = j.finding.asks()
	return j, true
}

// readFirst wraps the failed read of a ConfirmCheck that stops the call, so
// its description says that the action itself was not sent.
const readFirst = "the action was not sent, because reading Arcane to decide whether it needs confirmation failed: %w"

// confirmNote is what the user reads with the confirmation: the finding and
// the check's note when the check asks, the action's ConfirmNote otherwise.
func (j judgement) confirmNote(spec *ActionSpec, args map[string]any) string {
	if !j.finding.asks() {
		return spec.ConfirmNoteFor(args)
	}
	return strings.TrimSpace(j.finding.Text + " " + spec.ConfirmCheck.Note)
}

// text describes the calls a check covers, in the words of
// DestructiveWhenText.
func (c *ConfirmCheck) text(schema map[string]any) string {
	return conditionsText(c.When, schema) + " and " + c.Says
}

// confirmCheckProblem checks ConfirmCheck against the declaration: it needs
// an action whose arguments already decide (with no DestructiveWhen every
// call asks and nothing is left to check), conditions that hold as
// DestructiveWhen's do, a Read, and texts that can be served.
func (s *ActionSpec) confirmCheckProblem() string {
	c := s.ConfirmCheck
	switch {
	case c == nil:
		return ""
	case !s.ConditionallyDestructive():
		return "ConfirmCheck needs Destructive and DestructiveWhen (without them every call, or none, needs confirmation)"
	case len(c.When) == 0:
		return "ConfirmCheck needs When (the calls worth the read)"
	case c.Read == nil:
		return "ConfirmCheck needs Read"
	}
	for _, cond := range c.When {
		if p := s.conditionProblem(cond); p != "" {
			return "ConfirmCheck: " + p
		}
	}
	if p := servedTextProblem(c.Says); p != "" {
		return "ConfirmCheck Says " + p
	}
	if p := servedTextProblem(c.Note); p != "" {
		return "ConfirmCheck Note " + p
	}
	return ""
}
