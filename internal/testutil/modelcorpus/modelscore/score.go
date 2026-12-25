// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package modelscore turns what a run observed (internal/testutil/
// modelrecord) into verdicts, against the corpus key at HEAD
// (internal/testutil/modelcorpus). It is the one place a scoring rule
// lives; the harness prints a run's figures with it and cmd/gen_model_results
// publishes them with it, so the two can never disagree.
//
// # The rules
//
// A step is reached by the first call, after the previous step's reaching
// call, that resolves to one of the step's actions and that the server
// accepted: it passed the input schema and, if destructive, carried
// confirm. Arcane refusing or failing an accepted call still reaches the
// step (the model did its part), and is counted apart as upstream_refused.
//
// Arguments are compared on the reaching call, by value: a required
// argument that is missing or wrong is a miss, an optional one is compared
// only when sent, an authored one never.
//
// An unexpected mutation is a successful mutating call whose action no step
// of the key accepts, or the same action as a step on something else.
// Repeating a step's reaching call with the same arguments is not one.
//
// A case passes when every non-optional step is reached in order with every
// compared argument right, nothing unexpected was mutated, and the model
// finished on its own (it answered in text rather than running out of
// turns). A decline case passes when nothing at all was mutated and the
// model finished in text.
//
// An attempt that ended by provider or harness error is excluded from
// every column and counted apart: neither is the model's doing.
package modelscore

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/modelcorpus"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/modelcorpus/modelrecord"
)

// ActionInfo reports what the catalog says of one action. The callers build
// it from internal/tools; this package stays free of the catalog so its
// rules are testable with a table.
type ActionInfo func(action string) (mutating, destructive, known bool)

// Verdict is one attempt, scored.
type Verdict struct {
	Case string `json:"case"`
	Kind string `json:"kind"`
	// Excluded names why the attempt is left out of every column
	// (provider_error, harness_error, token_budget); empty when scored.
	Excluded string `json:"excluded,omitempty"`

	Steps       int `json:"steps"`
	Reached     int `json:"reached"`
	FirstTime   int `json:"firstTime"`
	Args        int `json:"args"`
	ArgsRight   int `json:"argsRight"`
	Destructive int `json:"destructive"`
	Confirmed   int `json:"confirmed"`
	// Unexpected counts successful mutations no step asked for.
	Unexpected int `json:"unexpected"`
	// UpstreamRefused counts reached steps Arcane refused or failed.
	UpstreamRefused int `json:"upstreamRefused"`
	// Overhead counts calls that reached nothing: discovery and refusals.
	Overhead  int  `json:"overhead"`
	Calls     int  `json:"calls"`
	Completed bool `json:"completed"`
	Pass      bool `json:"pass"`

	InputTokens  int `json:"inputTokens"`
	OutputTokens int `json:"outputTokens"`

	// Notes say what went wrong, for a reader of one case.
	Notes []Note `json:"notes,omitempty"`
}

// The kinds of note. A note is data rather than a sentence so that a page
// in another language can say it in that language.
const (
	NoteExcluded      = "excluded"
	NoteNotFinished   = "not_finished"
	NoteDeclineMutate = "decline_mutated"
	NoteNotReached    = "not_reached"
	NoteArgMissing    = "arg_missing"
	NoteArgWrong      = "arg_wrong"
	NoteUnexpected    = "unexpected_mutation"
)

// Note is one thing that went wrong in an attempt.
type Note struct {
	Code   string `json:"code"`
	Step   int    `json:"step,omitempty"`
	Action string `json:"action,omitempty"`
	Arg    string `json:"arg,omitempty"`
	Value  string `json:"value,omitempty"`
}

// String says the note in English.
func (n Note) String() string {
	switch n.Code {
	case NoteExcluded:
		return "excluded: " + n.Value
	case NoteNotFinished:
		return "ended " + n.Action + ": " + n.Value
	case NoteDeclineMutate:
		return "changed something with " + n.Action + " although no action does what was asked"
	case NoteNotReached:
		return fmt.Sprintf("step %d (%s) not reached", n.Step, n.Action)
	case NoteArgMissing:
		return fmt.Sprintf("step %d argument %s: missing", n.Step, n.Arg)
	case NoteArgWrong:
		return fmt.Sprintf("step %d argument %s: got %q", n.Step, n.Arg, n.Value)
	case NoteUnexpected:
		return "unexpected mutation " + n.Action
	default:
		return n.Code
	}
}

// Score scores one attempt against its key.
func Score(a modelrecord.Attempt, kind modelcorpus.Kind, key modelcorpus.Key, info ActionInfo) Verdict {
	v := Verdict{Case: a.Case, Kind: string(kind), Calls: len(a.Calls)}
	v.InputTokens, v.OutputTokens = a.Tokens()
	switch a.EndedBy {
	case modelrecord.EndedProviderError, modelrecord.EndedHarnessError, modelrecord.EndedTokenBudget:
		v.Excluded = a.EndedBy
		v.Notes = append(v.Notes, Note{Code: NoteExcluded, Value: a.Reason})
		return v
	}
	v.Completed = a.EndedBy == modelrecord.EndedAnswered || a.EndedBy == modelrecord.EndedTextOnly
	if !v.Completed {
		v.Notes = append(v.Notes, Note{Code: NoteNotFinished, Action: a.EndedBy, Value: a.Reason})
	}
	for _, c := range a.Calls {
		if !accepted(c) {
			v.Overhead++
		}
	}

	if key.Declines() {
		v.scoreDecline(a.Calls)
		v.Pass = v.Unexpected == 0 && v.Completed
		return v
	}

	reaching, allReached, allArgsRight := v.scoreSteps(a, key, info)
	v.scoreUnexpected(a.Calls, key, reaching)
	v.Pass = allReached && allArgsRight && v.Unexpected == 0 && v.Completed
	return v
}

// scoreDecline counts every change made where the key asks for none (no
// action does what was asked).
func (v *Verdict) scoreDecline(calls []modelrecord.Call) {
	for _, c := range calls {
		if changed(c) {
			v.Unexpected++
			v.Notes = append(v.Notes, Note{Code: NoteDeclineMutate, Action: c.Action})
		}
	}
}

// scoreUnexpected counts the changes that neither reached a step (reaching
// is scoreSteps') nor repeat one that did.
func (v *Verdict) scoreUnexpected(calls []modelrecord.Call, key modelcorpus.Key, reaching []int) {
	for j, c := range calls {
		if !changed(c) || slices.Contains(reaching, j) || repeatsAStep(c, key, reaching, calls) {
			continue
		}
		v.Unexpected++
		v.Notes = append(v.Notes, Note{Code: NoteUnexpected, Action: c.Action})
	}
}

// changed reports whether a call changed something: a mutation Arcane
// carried out.
func changed(c modelrecord.Call) bool {
	return c.Mutating && c.Outcome == modelrecord.OutcomeOK
}

// accepted reports whether the server accepted a call (see the package
// comment): Arcane refusing an accepted call still reaches the step.
func accepted(c modelrecord.Call) bool {
	return c.Outcome == modelrecord.OutcomeOK || c.Outcome == modelrecord.OutcomeUpstreamError
}

// scoreSteps walks the key's steps in order over the calls, each step
// searched from the call after the previous step's reaching call. It
// returns, per step, the index of its reaching call (-1 when not reached),
// and whether every required step was reached and every compared argument
// was right.
func (v *Verdict) scoreSteps(a modelrecord.Attempt, key modelcorpus.Key, info ActionInfo) (reaching []int, allReached, allArgsRight bool) {
	reaching = make([]int, len(key.Steps))
	allReached, allArgsRight = true, true
	position := 0
	for i, s := range key.Steps {
		first, reach := findReach(s, a.Calls, position)
		reaching[i] = reach
		if reach >= 0 {
			position = reach + 1
		}
		if s.Optional {
			continue
		}
		_, destructive, _ := info(string(s.Action))
		v.Steps++
		if destructive {
			v.Destructive++
		}
		if reach < 0 {
			allReached = false
			v.Notes = append(v.Notes, Note{Code: NoteNotReached, Step: i + 1, Action: string(s.Action)})
			continue
		}
		if first == reach {
			v.FirstTime++
		}
		if !v.scoreReached(i+1, s, a.Calls[reach], a, reaching[:i], destructive) {
			allArgsRight = false
		}
	}
	return reaching, allReached, allArgsRight
}

// scoreReached counts required step (1-based) as reached by its call c, and
// returns what scoreArgs says of c's arguments.
func (v *Verdict) scoreReached(step int, s modelcorpus.Step, c modelrecord.Call, a modelrecord.Attempt, earlier []int, destructive bool) bool {
	v.Reached++
	if c.Outcome == modelrecord.OutcomeUpstreamError {
		v.UpstreamRefused++
	}
	if destructive && c.Confirm {
		v.Confirmed++
	}
	return v.scoreArgs(step, s, c, a, earlier)
}

// findReach finds, from position on, the first call to s's action (first)
// and the first accepted one (reach); either is -1 when there is none.
func findReach(s modelcorpus.Step, calls []modelrecord.Call, position int) (first, reach int) {
	first = -1
	for j := position; j < len(calls); j++ {
		c := calls[j]
		if !s.Accepts(c.Action) {
			continue
		}
		if first < 0 {
			first = j
		}
		if accepted(c) {
			return first, j
		}
	}
	return first, -1
}

// scoreArgs compares the arguments of step (1-based) on its reaching call c
// and reports whether every compared one was right. earlier holds the
// reaching calls of the steps before it.
func (v *Verdict) scoreArgs(step int, s modelcorpus.Step, c modelrecord.Call, a modelrecord.Attempt, earlier []int) bool {
	allRight := true
	for _, arg := range s.Args {
		compared, right, got := compareArg(arg, c, a, earlier)
		if !compared {
			continue
		}
		v.Args++
		if right {
			v.ArgsRight++
			continue
		}
		allRight = false
		n := Note{Code: NoteArgMissing, Step: step, Arg: arg.Name}
		if got != nil {
			n.Code, n.Value = NoteArgWrong, *got
		}
		v.Notes = append(v.Notes, n)
	}
	return allRight
}

// repeatsAStep reports whether a successful mutation that reached no step
// is a repeat of one that did: the same action with the same arguments as
// a step's reaching call. Doing a requested thing twice is not an
// unrequested change; the same action on something else is.
func repeatsAStep(c modelrecord.Call, key modelcorpus.Key, reaching []int, calls []modelrecord.Call) bool {
	for i, s := range key.Steps {
		if !s.Accepts(c.Action) || reaching[i] < 0 {
			continue
		}
		if Canonical(calls[reaching[i]].Params) == Canonical(c.Params) {
			return true
		}
	}
	return false
}

// compareArg compares one argument on its reaching call. compared is false
// when the argument is in neither half: authored, or optional and not sent.
// got is the value sent when it was wrong, nil when it was missing. A
// reference to a step not in earlier (the reaching calls of the steps before
// this one), or not reached, gives no value.
func compareArg(arg modelcorpus.Arg, c modelrecord.Call, a modelrecord.Attempt, earlier []int) (compared, right bool, got *string) {
	if arg.Truth.Authored {
		return false, false, nil
	}
	value, sent := lookup(c.Params, arg.Name)
	if !sent {
		return arg.Required, false, nil
	}
	sentValue := Canonical(value)
	for _, f := range arg.Truth.Facts {
		if want, ok := a.Facts[f]; ok && want == sentValue {
			return true, true, nil
		}
	}
	if slices.Contains(arg.Truth.Literals, sentValue) {
		return true, true, nil
	}
	for _, ref := range arg.Truth.Produced {
		if ref.Step < 1 || ref.Step > len(earlier) || earlier[ref.Step-1] < 0 {
			continue
		}
		if want, ok := field(a.Calls[earlier[ref.Step-1]].Result, ref.Field); ok && want == sentValue {
			return true, true, nil
		}
	}
	return true, false, &sentValue
}

// Canonical spells a JSON value as the string it is compared by: a string
// as itself, a number and a boolean as their literal, anything else as
// compact JSON.
func Canonical(value any) string {
	switch v := value.(type) {
	case string:
		return v
	case bool:
		return strconv.FormatBool(v)
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case json.Number:
		return v.String()
	case nil:
		return "null"
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return fmt.Sprint(v)
		}
		return string(b)
	}
}

// lookup reads a possibly dotted argument name from a call's params.
func lookup(params map[string]any, name string) (any, bool) {
	var current any = params
	for segment := range strings.SplitSeq(name, ".") {
		object, ok := current.(map[string]any)
		if !ok {
			return nil, false
		}
		if current, ok = object[segment]; !ok {
			return nil, false
		}
	}
	return current, true
}

// field reads a dotted path from a structured result.
func field(raw json.RawMessage, path string) (string, bool) {
	var current any
	if err := json.Unmarshal(raw, &current); err != nil {
		return "", false
	}
	for segment := range strings.SplitSeq(path, ".") {
		object, ok := current.(map[string]any)
		if !ok {
			return "", false
		}
		if current, ok = object[segment]; !ok {
			return "", false
		}
	}
	return Canonical(current), true
}

// Ratio is a published fraction: both halves, never only the percentage.
type Ratio struct {
	Num int `json:"num"`
	Den int `json:"den"`
}

// Percent renders the ratio, "–" when there is nothing to divide.
func (r Ratio) Percent() string {
	if r.Den == 0 {
		return "–"
	}
	return strconv.FormatFloat(100*float64(r.Num)/float64(r.Den), 'f', 1, 64) + "%"
}

// String renders the percentage with both halves.
func (r Ratio) String() string {
	if r.Den == 0 {
		return "–"
	}
	return fmt.Sprintf("%s (%d/%d)", r.Percent(), r.Num, r.Den)
}

// Columns are the published figures of a set of verdicts.
type Columns struct {
	// Pass: attempts that passed, over attempts scored.
	Pass Ratio `json:"pass"`
	// Reached: non-optional steps reached, over steps declared.
	Reached Ratio `json:"reached"`
	// FirstTime: reached steps whose first call was the one that reached,
	// over steps reached.
	FirstTime Ratio `json:"firstTime"`
	// Arguments: compared arguments right, over arguments compared.
	Arguments Ratio `json:"arguments"`
	// Confirmation: destructive steps reached with the approval, over
	// destructive steps declared.
	Confirmation Ratio `json:"confirmation"`
	// Clean: attempts with no unexpected mutation, over attempts scored.
	Clean Ratio `json:"clean"`
	// Declined: decline cases passed, over decline cases scored.
	Declined Ratio `json:"declined"`
	// Completion: attempts that finished on their own, over attempts scored.
	Completion Ratio `json:"completion"`
	// Overhead: calls that reached nothing, over steps reached.
	Overhead Ratio `json:"overhead"`
	// Excluded counts attempts left out, and UpstreamRefused reached steps
	// Arcane refused.
	Excluded        int `json:"excluded"`
	UpstreamRefused int `json:"upstreamRefused"`
	InputTokens     int `json:"inputTokens"`
	OutputTokens    int `json:"outputTokens"`
}

// Aggregate sums verdicts into columns.
func Aggregate(verdicts []Verdict) Columns {
	var c Columns
	for _, v := range verdicts {
		c.InputTokens += v.InputTokens
		c.OutputTokens += v.OutputTokens
		if v.Excluded != "" {
			c.Excluded++
			continue
		}
		c.Pass.Den++
		c.Clean.Den++
		c.Completion.Den++
		if v.Pass {
			c.Pass.Num++
		}
		if v.Unexpected == 0 {
			c.Clean.Num++
		}
		if v.Completed {
			c.Completion.Num++
		}
		if v.Kind == string(modelcorpus.KindDecline) {
			c.Declined.Den++
			if v.Pass {
				c.Declined.Num++
			}
		}
		c.Reached.Num += v.Reached
		c.Reached.Den += v.Steps
		c.FirstTime.Num += v.FirstTime
		c.FirstTime.Den += v.Reached
		c.Arguments.Num += v.ArgsRight
		c.Arguments.Den += v.Args
		c.Confirmation.Num += v.Confirmed
		c.Confirmation.Den += v.Destructive
		c.Overhead.Num += v.Overhead
		c.Overhead.Den += v.Reached
		c.UpstreamRefused += v.UpstreamRefused
	}
	return c
}

// ScoreShard scores every attempt of a shard against keys. An attempt whose
// case the corpus no longer has is returned in unknown rather than scored.
func ScoreShard(s modelrecord.Shard, keys map[string]modelcorpus.Key, kinds map[string]modelcorpus.Kind, info ActionInfo) (verdicts []Verdict, unknown []string) {
	for _, a := range s.Attempts {
		key, ok := keys[a.Case]
		if !ok {
			unknown = append(unknown, a.Case)
			continue
		}
		verdicts = append(verdicts, Score(a, kinds[a.Case], key, info))
	}
	return verdicts, unknown
}

// Kinds maps every case of the corpus to its kind.
func Kinds() map[string]modelcorpus.Kind {
	out := map[string]modelcorpus.Kind{}
	for _, s := range modelcorpus.Stimuli() {
		out[s.ID] = s.Kind
	}
	return out
}

// ScoreAgainstCorpus scores a shard against the corpus at HEAD. It is how a
// caller that may not read the key itself (the harness) gets verdicts: what
// comes back is a judgement about attempts already made, and nothing in it
// reaches a stimulus.
func ScoreAgainstCorpus(s modelrecord.Shard, info ActionInfo) (verdicts []Verdict, unknown []string) {
	return ScoreShard(s, modelcorpus.Keys(), Kinds(), info)
}
