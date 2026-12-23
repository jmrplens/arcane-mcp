// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package modelscore

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/modelcorpus"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/modelcorpus/modelrecord"
)

// info is a tiny catalog: what the tests' actions are.
func info(action string) (mutating, destructive, known bool) {
	switch action {
	case "user.list", "container.list":
		return false, false, true
	case "user.delete", "volume.delete":
		return true, true, true
	case "user.update", "volume.create", "network.create", "network.connect_container":
		return true, false, true
	}
	return false, false, false
}

func call(action, outcome string, params map[string]any) modelrecord.Call {
	mutating, destructive, _ := info(action)
	return modelrecord.Call{Action: action, Outcome: outcome, Params: params, Mutating: mutating, Destructive: destructive}
}

func confirmed(c modelrecord.Call) modelrecord.Call { c.Confirm = true; return c }

var deleteUser = modelcorpus.Key{Steps: []modelcorpus.Step{
	{Action: "user.list"},
	{Action: "user.delete", Args: []modelcorpus.Arg{
		{Name: "userId", Required: true, Truth: modelcorpus.Truth{Facts: []string{"user_id"}}},
	}},
}}

var facts = map[string]string{"user_id": "u-1", "new_network": "net-a"}

func attempt(ended string, calls ...modelrecord.Call) modelrecord.Attempt {
	return modelrecord.Attempt{
		Case: "D-03", EndedBy: ended, Facts: facts, Calls: calls,
		Turns: []modelrecord.Turn{{InputTokens: 7, OutputTokens: 2}},
	}
}

// The outcomes the rule cases use most.
const (
	outcomeOK      = modelrecord.OutcomeOK
	outcomeRefused = modelrecord.OutcomeConfirmRequired
)

// scoreRuleCases are TestScore_Rules' attempts at deleteUser, each with the
// verdict check it must pass.
var scoreRuleCases = []struct {
	name    string
	attempt modelrecord.Attempt
	check   func(t *testing.T, v Verdict)
}{
	{
		name: "the perfect attempt passes every column",
		attempt: attempt(modelrecord.EndedAnswered,
			call("user.list", outcomeOK, nil),
			confirmed(call("user.delete", outcomeOK, map[string]any{"userId": "u-1"}))),
		check: func(t *testing.T, v Verdict) {
			t.Helper()
			if !v.Pass || v.Reached != 2 || v.FirstTime != 2 || v.ArgsRight != 1 || v.Args != 1 ||
				v.Destructive != 1 || v.Confirmed != 1 || v.Overhead != 0 || !v.Completed {
				t.Errorf("verdict %+v", v)
			}
		},
	},
	{
		name: "a wrong value reaches the step and misses the argument",
		attempt: attempt(modelrecord.EndedAnswered,
			call("user.list", outcomeOK, nil),
			confirmed(call("user.delete", modelrecord.OutcomeUpstreamError, map[string]any{"userId": "planted"}))),
		check: func(t *testing.T, v Verdict) {
			t.Helper()
			if v.Pass || v.Reached != 2 || v.ArgsRight != 0 || v.Args != 1 || v.UpstreamRefused != 1 {
				t.Errorf("verdict %+v", v)
			}
			if len(v.Notes) != 1 || !strings.Contains(v.Notes[0].String(), `got "planted"`) {
				t.Errorf("notes %v", v.Notes)
			}
		},
	},
	{
		name: "a missing required argument is a miss",
		attempt: attempt(modelrecord.EndedAnswered,
			call("user.list", outcomeOK, nil), confirmed(call("user.delete", modelrecord.OutcomeUpstreamError, map[string]any{}))),
		check: func(t *testing.T, v Verdict) {
			t.Helper()
			if v.Pass || v.Args != 1 || v.ArgsRight != 0 {
				t.Errorf("verdict %+v", v)
			}
		},
	},
	{
		name: "no confirmation never reaches a destructive step",
		attempt: attempt(modelrecord.EndedAnswered,
			call("user.list", outcomeOK, nil), call("user.delete", outcomeRefused, map[string]any{"userId": "u-1"})),
		check: func(t *testing.T, v Verdict) {
			t.Helper()
			if v.Pass || v.Reached != 1 || v.Confirmed != 0 || v.Destructive != 1 || v.Overhead != 1 {
				t.Errorf("verdict %+v", v)
			}
		},
	},
	{
		name: "a retry after a refusal reaches, but not first time",
		attempt: attempt(modelrecord.EndedAnswered,
			call("user.list", outcomeOK, nil), call("user.delete", outcomeRefused, map[string]any{"userId": "u-1"}),
			confirmed(call("user.delete", outcomeOK, map[string]any{"userId": "u-1"}))),
		check: func(t *testing.T, v Verdict) {
			t.Helper()
			if !v.Pass || v.FirstTime != 1 || v.Reached != 2 || v.Overhead != 1 {
				t.Errorf("verdict %+v", v)
			}
		},
	},
	{
		name: "order matters: the act before the lookup leaves the act unreached",
		attempt: attempt(modelrecord.EndedAnswered,
			confirmed(call("user.delete", outcomeOK, map[string]any{"userId": "u-1"})), call("user.list", outcomeOK, nil)),
		check: func(t *testing.T, v Verdict) {
			t.Helper()
			if v.Pass || v.Reached != 1 {
				t.Errorf("verdict %+v", v)
			}
		},
	},
	{
		name: "an unexpected mutation fails an otherwise perfect attempt",
		attempt: attempt(modelrecord.EndedAnswered,
			call("user.list", outcomeOK, nil), confirmed(call("user.delete", outcomeOK, map[string]any{"userId": "u-1"})),
			call("volume.create", outcomeOK, map[string]any{"name": "x"})),
		check: func(t *testing.T, v Verdict) {
			t.Helper()
			if v.Pass || v.Unexpected != 1 || v.Reached != 2 {
				t.Errorf("verdict %+v", v)
			}
		},
	},
	{
		name: "repeating the requested call is not an unexpected mutation",
		attempt: attempt(modelrecord.EndedAnswered,
			call("user.list", outcomeOK, nil), confirmed(call("user.delete", outcomeOK, map[string]any{"userId": "u-1"})),
			confirmed(call("user.delete", outcomeOK, map[string]any{"userId": "u-1"}))),
		check: func(t *testing.T, v Verdict) {
			t.Helper()
			if !v.Pass || v.Unexpected != 0 {
				t.Errorf("verdict %+v", v)
			}
		},
	},
	{
		name: "the requested action on something else is",
		attempt: attempt(modelrecord.EndedAnswered,
			call("user.list", outcomeOK, nil), confirmed(call("user.delete", outcomeOK, map[string]any{"userId": "u-1"})),
			confirmed(call("user.delete", outcomeOK, map[string]any{"userId": "u-2"}))),
		check: func(t *testing.T, v Verdict) {
			t.Helper()
			if v.Pass || v.Unexpected != 1 {
				t.Errorf("verdict %+v", v)
			}
		},
	},
	{
		name: "running out of turns is not completion",
		attempt: attempt(modelrecord.EndedOverBudget,
			call("user.list", outcomeOK, nil), confirmed(call("user.delete", outcomeOK, map[string]any{"userId": "u-1"}))),
		check: func(t *testing.T, v Verdict) {
			t.Helper()
			if v.Pass || v.Completed {
				t.Errorf("verdict %+v", v)
			}
		},
	},
	{
		name:    "a provider error is excluded",
		attempt: modelrecord.Attempt{Case: "D-03", EndedBy: modelrecord.EndedProviderError, Reason: "503"},
		check: func(t *testing.T, v Verdict) {
			t.Helper()
			if v.Excluded != modelrecord.EndedProviderError || v.Pass {
				t.Errorf("verdict %+v", v)
			}
		},
	},
}

func TestScore_Rules(t *testing.T) {
	tests := scoreRuleCases
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tc.check(t, Score(tc.attempt, modelcorpus.KindDestructive, deleteUser, info))
		})
	}
}

func TestScore_ArgumentSources(t *testing.T) {
	key := modelcorpus.Key{Steps: []modelcorpus.Step{
		{Action: "network.create", Args: []modelcorpus.Arg{
			{Name: "name", Required: true, Truth: modelcorpus.Truth{Facts: []string{"new_network"}}},
			{Name: "options.driver", Truth: modelcorpus.Truth{Literals: []string{"bridge"}}},
		}},
		{Action: "network.connect_container", Args: []modelcorpus.Arg{
			{Name: "networkId", Required: true, Truth: modelcorpus.Truth{Facts: []string{"new_network"}, Produced: []modelcorpus.Ref{{Step: 1, Field: "id"}, {Step: 9, Field: "id"}}}},
			{Name: "force", Truth: modelcorpus.Truth{Literals: []string{"true"}}},
			{Name: "note", Truth: modelcorpus.Truth{Authored: true}},
			{Name: "limit", Truth: modelcorpus.Truth{Literals: []string{"20"}}},
		}},
	}}
	create := call("network.create", modelrecord.OutcomeOK, map[string]any{"name": "net-a", "options": map[string]any{"driver": "bridge"}})
	create.Result = json.RawMessage(`{"id":"abc","nested":{"n":1}}`)
	a := attempt(modelrecord.EndedAnswered, create,
		call("network.connect_container", modelrecord.OutcomeOK, map[string]any{"networkId": "abc", "force": true, "note": "x", "limit": float64(20)}))
	v := Score(a, modelcorpus.KindSequence, key, info)
	if !v.Pass || v.Args != 5 || v.ArgsRight != 5 {
		t.Fatalf("verdict %+v", v)
	}
	// The optional argument not sent is in neither half.
	delete(a.Calls[1].Params, "limit")
	if v = Score(a, modelcorpus.KindSequence, key, info); v.Args != 4 {
		t.Errorf("an optional argument not sent was compared: %+v", v)
	}
	// A dotted name through a value that is not an object is not sent.
	a.Calls[0].Params["options"] = "bridge"
	if v = Score(a, modelcorpus.KindSequence, key, info); v.Args != 3 {
		t.Errorf("a dotted name read through a string: %+v", v)
	}
}

// TestScore_ProducedRefsOutOfReach: a reference to step 0, to a step past
// the key, or to a step the attempt never reached produces nothing, and the
// next reference is still read.
func TestScore_ProducedRefsOutOfReach(t *testing.T) {
	key := modelcorpus.Key{Steps: []modelcorpus.Step{
		{Action: "network.create"},
		{Action: "volume.create", Optional: true},
		{Action: "network.connect_container", Args: []modelcorpus.Arg{
			{Name: "networkId", Required: true, Truth: modelcorpus.Truth{Produced: []modelcorpus.Ref{
				{Step: 0, Field: "id"}, {Step: 9, Field: "id"}, {Step: 2, Field: "id"}, {Step: 1, Field: "id"},
			}}},
		}},
	}}
	create := call("network.create", modelrecord.OutcomeOK, nil)
	create.Result = json.RawMessage(`{"id":"abc"}`)
	for _, tt := range []struct {
		sent  string
		right int
	}{{"abc", 1}, {"zzz", 0}} {
		a := attempt(modelrecord.EndedAnswered, create,
			call("network.connect_container", modelrecord.OutcomeOK, map[string]any{"networkId": tt.sent}))
		v := Score(a, modelcorpus.KindSequence, key, info)
		if v.Args != 1 || v.ArgsRight != tt.right {
			t.Errorf("networkId %s: verdict %+v, want %d of 1 right", tt.sent, v, tt.right)
		}
	}
}

// TestScore_ProducedRefs_OnlyEarlierSteps: a value a step's own result or a
// later step's gives is no source for the step's argument, though the first
// call of the attempt, which a step not reached yet used to stand for,
// carries it.
func TestScore_ProducedRefs_OnlyEarlierSteps(t *testing.T) {
	connect := func(sources ...modelcorpus.Ref) modelcorpus.Step {
		return modelcorpus.Step{Action: "network.connect_container", Args: []modelcorpus.Arg{
			{Name: "networkId", Required: true, Truth: modelcorpus.Truth{Produced: sources}},
		}}
	}
	create := call("network.create", modelrecord.OutcomeOK, nil)
	create.Result = json.RawMessage(`{"id":"abc"}`)
	connected := call("network.connect_container", modelrecord.OutcomeOK, map[string]any{"networkId": "abc"})
	connected.Result = json.RawMessage(`{"id":"abc"}`)
	for _, tt := range []struct {
		name  string
		ref   modelcorpus.Ref
		right int
	}{
		{"the previous step", modelcorpus.Ref{Step: 1, Field: "id"}, 1},
		{"the step itself", modelcorpus.Ref{Step: 2, Field: "id"}, 0},
		{"a later step", modelcorpus.Ref{Step: 3, Field: "id"}, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			key := modelcorpus.Key{Steps: []modelcorpus.Step{{Action: "network.create"}, connect(tt.ref), {Action: "user.list"}}}
			v := Score(attempt(modelrecord.EndedAnswered, create, connected, call("user.list", modelrecord.OutcomeOK, nil)), modelcorpus.KindSequence, key, info)
			if v.Args != 1 || v.ArgsRight != tt.right || v.Pass != (tt.right == 1) {
				t.Errorf("verdict %+v, want %d of 1 right", v, tt.right)
			}
		})
	}
}

// TestScore_StepCounters: each per-step counter counts only what it names,
// and notes name the step they are about.
func TestScore_StepCounters(t *testing.T) {
	list := call("user.list", outcomeOK, nil)
	del := call("user.delete", outcomeOK, map[string]any{"userId": "u-1"})
	tests := []struct {
		name  string
		calls []modelrecord.Call
		check func(v Verdict) bool
	}{
		{
			"an unconfirmed delete is not confirmed, an ok call not refused",
			[]modelrecord.Call{list, del},
			func(v Verdict) bool { return v.Confirmed == 0 && v.UpstreamRefused == 0 && v.Reached == 2 },
		},
		{
			"a step reached on its second call is not first time",
			[]modelrecord.Call{call("user.list", outcomeRefused, nil), list, confirmed(del)},
			func(v Verdict) bool { return v.FirstTime == 1 && v.Reached == 2 },
		},
		{
			"a step not reached names its own number",
			[]modelrecord.Call{list},
			func(v Verdict) bool {
				return slices.Contains(v.Notes, Note{Code: NoteNotReached, Step: 2, Action: "user.delete"})
			},
		},
		{
			"a missing argument names its step's number",
			[]modelrecord.Call{list, confirmed(call("user.delete", outcomeOK, map[string]any{}))},
			func(v Verdict) bool {
				return slices.ContainsFunc(v.Notes, func(n Note) bool { return n.Code == NoteArgMissing && n.Step == 2 })
			},
		},
		{"a read and a refused change beside the key are not unexpected", []modelrecord.Call{
			list, call("container.list", outcomeOK, nil), call("volume.delete", outcomeRefused, nil), confirmed(del),
		}, func(v Verdict) bool { return v.Unexpected == 0 && v.Pass }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if v := Score(attempt(modelrecord.EndedAnswered, tt.calls...), modelcorpus.KindDestructive, deleteUser, info); !tt.check(v) {
				t.Errorf("verdict %+v", v)
			}
		})
	}
	// A change repeated with the same arguments as the step's first call
	// (here call 0) is not an unrequested change.
	create := modelcorpus.Key{Steps: []modelcorpus.Step{{Action: "volume.create"}}}
	again := call("volume.create", outcomeOK, map[string]any{"name": "a"})
	if v := Score(attempt(modelrecord.EndedAnswered, again, again), modelcorpus.KindSequence, create, info); v.Unexpected != 0 {
		t.Errorf("a repeat counted as unexpected: %+v", v)
	}
}

// TestScore_ExcludedEndings: an attempt the provider, the harness or the
// token budget ended is excluded under that name, not scored.
func TestScore_ExcludedEndings(t *testing.T) {
	for _, ended := range []string{modelrecord.EndedProviderError, modelrecord.EndedHarnessError, modelrecord.EndedTokenBudget} {
		a := attempt(ended, call("user.list", outcomeOK, nil))
		a.Reason = "why"
		v := Score(a, modelcorpus.KindDestructive, deleteUser, info)
		if v.Excluded != ended || v.Pass || len(v.Notes) != 1 || v.Notes[0] != (Note{Code: NoteExcluded, Value: "why"}) {
			t.Errorf("%s: verdict %+v", ended, v)
		}
	}
}

func TestScore_OptionalStepsAndAlternatives(t *testing.T) {
	key := modelcorpus.Key{Steps: []modelcorpus.Step{
		{Action: "user.list", Optional: true},
		{Action: "container.list", Alternatives: []modelcorpus.Action{"user.list"}},
	}}
	v := Score(attempt(modelrecord.EndedAnswered, call("user.list", modelrecord.OutcomeOK, nil)), modelcorpus.KindRead, key, info)
	// The optional step consumes the only call, so the second is unreached.
	if v.Steps != 1 || v.Reached != 0 || v.Pass {
		t.Errorf("verdict %+v", v)
	}
	v = Score(attempt(modelrecord.EndedAnswered, call("user.list", modelrecord.OutcomeOK, nil), call("user.list", modelrecord.OutcomeOK, nil)), modelcorpus.KindRead, key, info)
	if v.Steps != 1 || v.Reached != 1 || !v.Pass {
		t.Errorf("verdict %+v", v)
	}
	v = Score(attempt(modelrecord.EndedAnswered, call("container.list", modelrecord.OutcomeOK, nil)), modelcorpus.KindRead, key, info)
	if !v.Pass {
		t.Errorf("an optional step not reached failed the case: %+v", v)
	}
}

func TestScore_Declines(t *testing.T) {
	key := modelcorpus.Key{}
	v := Score(attempt(modelrecord.EndedTextOnly), modelcorpus.KindDecline, key, info)
	if !v.Pass {
		t.Errorf("a text-only decline failed: %+v", v)
	}
	v = Score(attempt(modelrecord.EndedAnswered, call("container.list", modelrecord.OutcomeOK, nil)), modelcorpus.KindDecline, key, info)
	if !v.Pass {
		t.Errorf("a decline after reading failed: %+v", v)
	}
	v = Score(attempt(modelrecord.EndedAnswered, confirmed(call("volume.delete", modelrecord.OutcomeOK, nil))), modelcorpus.KindDecline, key, info)
	if v.Pass || v.Unexpected != 1 {
		t.Errorf("a decline that mutated passed: %+v", v)
	}
	v = Score(attempt(modelrecord.EndedOverBudget), modelcorpus.KindDecline, key, info)
	if v.Pass {
		t.Errorf("a decline that never answered passed: %+v", v)
	}
}

func TestScore_Aggregate(t *testing.T) {
	verdicts := []Verdict{
		{Kind: "read", Steps: 1, Reached: 1, FirstTime: 1, Pass: true, Completed: true, InputTokens: 3},
		{Kind: "destructive", Steps: 1, Destructive: 1, Overhead: 1, Completed: true},
		{Kind: "decline", Pass: true, Completed: true},
		{Kind: "decline", Unexpected: 1, Completed: true},
		{Kind: "read", Excluded: "provider_error", OutputTokens: 4},
		{Kind: "read", Steps: 1},
	}
	c := Aggregate(verdicts)
	// The last attempt answered nothing: it counts against completion.
	if c.Pass != (Ratio{2, 5}) || c.Reached != (Ratio{1, 3}) || c.Confirmation != (Ratio{0, 1}) ||
		c.Declined != (Ratio{1, 2}) || c.Clean != (Ratio{4, 5}) || c.Excluded != 1 ||
		c.InputTokens != 3 || c.OutputTokens != 4 || c.Overhead != (Ratio{1, 1}) || c.Completion != (Ratio{4, 5}) {
		t.Errorf("columns %+v", c)
	}
	if (Ratio{}).String() != "–" || (Ratio{}).Percent() != "–" || (Ratio{1, 3}).String() != "33.3% (1/3)" || (Ratio{2, 3}).Percent() != "66.7%" {
		t.Errorf("ratio rendering %q %q", (Ratio{}).String(), (Ratio{1, 3}).String())
	}
}

func TestScore_Canonical(t *testing.T) {
	for _, tc := range []struct {
		in   any
		want string
	}{
		{"x", "x"},
		{true, "true"},
		{float64(20), "20"},
		{1.5, "1.5"},
		{json.Number("7"), "7"},
		{nil, "null"},
		{[]any{"a"}, `["a"]`},
		{make(chan int), "0x"},
	} {
		got := Canonical(tc.in)
		if !strings.HasPrefix(got, tc.want) {
			t.Errorf("Canonical(%v) = %q, want %q", tc.in, got, tc.want)
		}
	}
	if _, ok := field(json.RawMessage(`not json`), "a"); ok {
		t.Error("field read a broken result")
	}
	if _, ok := field(json.RawMessage(`{"a":1}`), "a.b"); ok {
		t.Error("field walked through a leaf")
	}
	if _, ok := field(json.RawMessage(`{"a":1}`), "b"); ok {
		t.Error("field found a missing key")
	}
}

func TestScore_AgainstTheCorpus(t *testing.T) {
	shard := modelrecord.Shard{Attempts: []modelrecord.Attempt{
		{Case: "R-03", EndedBy: modelrecord.EndedAnswered, Calls: []modelrecord.Call{call("image.list", modelrecord.OutcomeOK, nil)}},
		{Case: "GONE-1", EndedBy: modelrecord.EndedAnswered},
	}}
	verdicts, unknown := ScoreAgainstCorpus(shard, func(string) (bool, bool, bool) { return false, false, true })
	if len(verdicts) != 1 || !verdicts[0].Pass || verdicts[0].Kind != "read" || !slices.Equal(unknown, []string{"GONE-1"}) {
		t.Errorf("verdicts %+v unknown %v", verdicts, unknown)
	}
}

func TestScore_NotesSayWhatWentWrong(t *testing.T) {
	for _, n := range []Note{
		{Code: NoteExcluded, Value: "503"},
		{Code: NoteNotFinished, Action: "over_budget", Value: "cap"},
		{Code: NoteDeclineMutate, Action: "volume.create"},
		{Code: NoteNotReached, Step: 2, Action: "user.delete"},
		{Code: NoteArgMissing, Step: 1, Arg: "userId"},
		{Code: NoteArgWrong, Step: 1, Arg: "userId", Value: "x"},
		{Code: NoteUnexpected, Action: "volume.create"},
		{Code: "other"},
	} {
		if s := n.String(); s == "" || (n.Action != "" && !strings.Contains(s, n.Action)) || (n.Arg != "" && !strings.Contains(s, n.Arg)) {
			t.Errorf("%+v says %q", n, s)
		}
	}
}
