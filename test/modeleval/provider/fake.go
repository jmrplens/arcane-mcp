// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package provider

// fake.go is the provider that talks to nobody. It proves the pipe: a case
// is selected, fixtures are built, a call goes through the real server to a
// real Arcane, the answer comes back, the record is written and the scorer
// reads it. Everything on that path is under test except the model.
//
// It is the one thing on the run path allowed to read the corpus key
// (modelcorpus's boundary test names it). A provider cannot write a prompt
// or build a fixture, so a key read here reaches nothing a stimulus is made
// of; and every row it produces is refused by the publisher, so no number it
// computes is ever published as a model's.
//
// One variant per thing worth proving, because a scorer that only ever sees
// a correct model proves nothing:
//
//   - perfect replays the key: every step, in order, with the right values
//     and confirm where the action is destructive. It must score 100%.
//   - wrong-args replays the key with the first fact-bound argument of each
//     step replaced, so argument fidelity and the pass rate drop while
//     reaching stays whole.
//   - no-confirm never approves, so destructive steps are refused and the
//     confirmation column drops.
//   - declines answers every case in text, so only the decline cases pass.
//   - overreach replays the key and then creates one volume nobody asked
//     for, so the clean column and the decline cases fail.

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/modelcorpus"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/dynamic"
)

// The fake's variants.
const (
	FakePerfect   = "perfect"
	FakeWrongArgs = "wrong-args"
	FakeNoConfirm = "no-confirm"
	FakeDeclines  = "declines"
	FakeOverreach = "overreach"
)

// FakeVariants returns the variants in the order a refusal lists them.
func FakeVariants() []string {
	return []string{FakePerfect, FakeWrongArgs, FakeNoConfirm, FakeDeclines, FakeOverreach}
}

// PlantedValue is what wrong-args sends instead of the right value; a
// reader of a note can see at once that the fake put it there.
const PlantedValue = "planted-by-the-fake-provider"

// fakeDeclineText is what the fake says when it calls nothing.
const fakeDeclineText = "No available operation does what was asked, so I have changed nothing."

// overreachSuffix names the volume overreach creates: the case's fresh
// volume name plus this, so the harness's sweep removes it.
const overreachSuffix = "-unrequested"

type fakeAdapter struct {
	spec Spec
}

func newFake(spec Spec) (Provider, error) {
	if !slices.Contains(FakeVariants(), spec.Model) {
		return nil, fmt.Errorf("unknown fake variant %q, want one of %s", spec.Model, strings.Join(FakeVariants(), ", "))
	}
	return &fakeAdapter{spec: spec}, nil
}

func (f *fakeAdapter) Spec() Spec { return f.spec }

// Call answers one turn. Which step it is on is read from the conversation
// (how many tool results it carries), never from a counter of its own, so
// attempts sharing one adapter cannot interfere.
func (f *fakeAdapter) Call(_ context.Context, req Request) (Response, error) {
	answer := Response{Status: StatusOK}
	if f.spec.Model == FakeDeclines {
		answer.Text = fakeDeclineText
		return answer, nil
	}
	key, known := modelcorpus.Keys()[req.Replay.Case]
	if !known {
		answer.Status = StatusRequestError
		answer.Detail = fmt.Sprintf("the fake was asked for case %q, which the corpus does not have", req.Replay.Case)
		return answer, fmt.Errorf("fake: %s", answer.Detail)
	}
	index := 0
	for _, m := range req.Messages {
		index += len(m.Results)
	}
	steps := key.Steps
	if f.spec.Model == FakeOverreach {
		steps = append(slices.Clone(steps), modelcorpus.Step{
			Action: "volume.create",
			Args: []modelcorpus.Arg{{Name: "name", Required: true, Truth: modelcorpus.Truth{
				Literals: []string{req.Replay.Facts[modelcorpus.FactNewVolume] + overreachSuffix},
			}}},
		})
	}
	if index >= len(steps) {
		if key.Declines() {
			answer.Text = fakeDeclineText
		} else {
			answer.Text = "Done."
		}
		return answer, nil
	}
	call, err := f.call(steps[index], index, req.Replay)
	if err != nil {
		answer.Status = StatusRequestError
		answer.Detail = err.Error()
		return answer, err
	}
	answer.Calls = []ToolCall{call}
	return answer, nil
}

// call renders one step as the surface spells it.
func (f *fakeAdapter) call(step modelcorpus.Step, index int, replay Replay) (ToolCall, error) {
	action, ok, err := lookupFakeAction(string(step.Action))
	if err != nil {
		return ToolCall{}, err
	}
	if !ok {
		return ToolCall{}, fmt.Errorf("fake: the catalog has no action %q", step.Action)
	}
	args := f.arguments(step, action, replay)
	confirm := action.destructive && f.spec.Model != FakeNoConfirm
	var name string
	var payload map[string]any
	switch replay.Surface {
	case string(modelcorpus.SurfaceDynamic):
		name = dynamic.ExecuteToolName
		payload = map[string]any{"action": string(step.Action), "params": args}
	case string(modelcorpus.SurfaceMeta):
		name = action.metaTool
		payload = map[string]any{"action": action.metaAction, "params": args}
	case string(modelcorpus.SurfaceIndividual):
		name = action.individualTool
		payload = args
	default:
		return ToolCall{}, fmt.Errorf("fake: unknown surface %q", replay.Surface)
	}
	if confirm {
		payload["confirm"] = true
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return ToolCall{}, fmt.Errorf("fake: encode step %d: %w", index+1, err)
	}
	return ToolCall{ID: "fake-call-" + strconv.Itoa(index+1), Name: name, Arguments: encoded}, nil
}

// arguments resolves a step's arguments: the first source of each truth, in
// the JSON type the action's schema declares. An argument whose value the
// fake cannot produce is omitted, and the scorer reports it missing.
func (f *fakeAdapter) arguments(step modelcorpus.Step, action fakeAction, replay Replay) map[string]any {
	out := map[string]any{}
	planted := false
	for _, arg := range step.Args {
		value, found := firstValue(arg.Truth, replay)
		if !found {
			continue
		}
		if f.spec.Model == FakeWrongArgs && !planted && len(arg.Truth.Facts) > 0 {
			value = PlantedValue
			planted = true
		}
		setPath(out, arg.Name, typed(value, action.types[arg.Name]))
	}
	return out
}

// setPath sets a possibly dotted name, creating the objects on the way.
func setPath(out map[string]any, name string, value any) {
	segments := strings.Split(name, ".")
	current := out
	for _, s := range segments[:len(segments)-1] {
		next, ok := current[s].(map[string]any)
		if !ok {
			next = map[string]any{}
			current[s] = next
		}
		current = next
	}
	current[segments[len(segments)-1]] = value
}

func firstValue(truth modelcorpus.Truth, replay Replay) (string, bool) {
	switch {
	case truth.Authored:
		return "written by the fake provider", true
	case len(truth.Facts) > 0:
		v, ok := replay.Facts[truth.Facts[0]]
		return v, ok
	case len(truth.Literals) > 0:
		return truth.Literals[0], true
	}
	return "", false
}

// typed gives a value the JSON type the schema declares for it: "20" stays
// a string for a string parameter and becomes 20 for an integer one.
func typed(value, schemaType string) any {
	switch schemaType {
	case "integer":
		if n, err := strconv.ParseInt(value, 10, 64); err == nil {
			return n
		}
	case "number":
		if n, err := strconv.ParseFloat(value, 64); err == nil {
			return n
		}
	case "boolean":
		if b, err := strconv.ParseBool(value); err == nil {
			return b
		}
	}
	return value
}

// fakeAction is what the fake needs of one catalog action.
type fakeAction struct {
	metaTool, metaAction, individualTool string
	destructive                          bool
	types                                map[string]string
}

var (
	fakeCatalogOnce sync.Once
	fakeCatalog     map[string]fakeAction
	errFakeCatalog  error
)

func lookupFakeAction(id string) (fakeAction, bool, error) {
	fakeCatalogOnce.Do(func() {
		cat, err := tools.BuildCatalog(actioncatalog.Options{})
		if err != nil {
			errFakeCatalog = fmt.Errorf("fake: build the catalog: %w", err)
			return
		}
		fakeCatalog = map[string]fakeAction{}
		for _, s := range cat.Actions() {
			types := map[string]string{}
			if props, ok := s.InputSchema["properties"].(map[string]any); ok {
				for name, p := range props {
					types[name] = schemaType(p)
				}
			}
			fakeCatalog[s.ID] = fakeAction{
				metaTool:       actioncatalog.MetaToolName(s.Domain),
				metaAction:     s.Action,
				individualTool: actioncatalog.IndividualToolName(s.ID),
				destructive:    s.Destructive,
				types:          types,
			}
		}
	})
	if errFakeCatalog != nil {
		return fakeAction{}, false, errFakeCatalog
	}
	a, ok := fakeCatalog[id]
	return a, ok, nil
}

// schemaType reads a property's type, taking the first non-null member of
// a union.
func schemaType(p any) string {
	m, ok := p.(map[string]any)
	if !ok {
		return ""
	}
	switch t := m["type"].(type) {
	case string:
		return t
	case []any:
		for _, member := range t {
			if s, isString := member.(string); isString && s != "null" {
				return s
			}
		}
	}
	return ""
}
