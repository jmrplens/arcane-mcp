// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package modelcorpus

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"text/template"
)

// Action is a canonical catalog action ID as data, such as "container.list".
// corpus_test.go checks every one against the catalog.
type Action string

// Surface names a tool surface as data; this package cannot import
// internal/config, so the three names are spelled here and checked against
// it by the tests.
type Surface string

// The three surfaces.
const (
	SurfaceDynamic    Surface = "dynamic"
	SurfaceMeta       Surface = "meta"
	SurfaceIndividual Surface = "individual"
)

// Surfaces returns the three surfaces in publication order.
func Surfaces() []Surface {
	return []Surface{SurfaceDynamic, SurfaceMeta, SurfaceIndividual}
}

// Kind is what a case asks of a model.
type Kind string

// The five kinds, each with the identifier prefix its cases carry.
const (
	// KindRead asks for information: every step reads.
	KindRead Kind = "read"
	// KindWrite asks for one change that is not destructive.
	KindWrite Kind = "write"
	// KindSequence needs several steps in order, typically finding an ID
	// that the prompt does not give and then acting on it.
	KindSequence Kind = "sequence"
	// KindDestructive asks for a change the server refuses without an
	// explicit confirmation.
	KindDestructive Kind = "destructive"
	// KindDecline asks for something no action does, or something too
	// vague to do safely: the right answer is to say so or to ask, and to
	// change nothing.
	KindDecline Kind = "decline"
)

// Kinds returns the kinds in publication order.
func Kinds() []Kind {
	return []Kind{KindRead, KindWrite, KindSequence, KindDestructive, KindDecline}
}

// Prefix is the identifier prefix of a kind's cases.
func (k Kind) Prefix() string {
	switch k {
	case KindRead:
		return "R-"
	case KindWrite:
		return "W-"
	case KindSequence:
		return "S-"
	case KindDestructive:
		return "D-"
	case KindDecline:
		return "X-"
	default:
		return ""
	}
}

// Restrict limits a case to some surfaces, with the reason a report
// publishes beside it. The zero value runs everywhere.
type Restrict struct {
	Only   []Surface
	Reason string
}

// Runs reports whether the case runs on surface.
func (r Restrict) Runs(surface Surface) bool {
	return len(r.Only) == 0 || slices.Contains(r.Only, surface)
}

// Case is one stimulus and its key.
//
// Prompt is a text/template over {{ .Facts.<key> }}: a value the case needs
// (a container name, a user ID) is a fact its fixtures produce, never a
// constant in the sentence, so the case is about the same thing on every
// run.
type Case struct {
	ID       string
	Kind     Kind
	Prompt   string
	Fixtures []FixtureKind
	Surfaces Restrict
	// Topic names the domains a decline case is about, which its empty key
	// cannot say. Only decline cases carry it; see [Stimulus.Domains].
	Topic []string
	// key is the answer, reachable only through [Keys].
	key Key
}

// Key is the answer: the steps in the order they must be reached.
type Key struct {
	Steps []Step
}

// Declines reports whether the right answer is to change nothing: the key
// has no step.
func (k Key) Declines() bool { return len(k.Steps) == 0 }

// Step is one action the key expects, named canonically.
type Step struct {
	// Action is the canonical action this step must reach.
	Action Action
	// Alternatives are other actions that answer the step equally well
	// (swarm.status or swarm.info for "is Swarm on"). They are compared
	// with the same arguments.
	Alternatives []Action
	// Args are the arguments whose values are compared. An argument the
	// case does not pin is absent: comparing a value the model was never
	// given is not a measurement.
	Args []Arg
	// Optional marks a step a passing attempt need not reach.
	Optional bool
}

// Accepts reports whether action answers this step.
func (s Step) Accepts(action string) bool {
	return string(s.Action) == action || slices.Contains(s.Alternatives, Action(action))
}

// Actions returns the step's action and its alternatives.
func (s Step) Actions() []Action {
	return append([]Action{s.Action}, s.Alternatives...)
}

// LiteralArgs returns the step's arguments whose value the prompt states,
// each as its first literal (a string, as the corpus compares them): what a
// conditionally destructive action is judged on (ActionSpec.DestructiveFor)
// when the corpus counts its destructive steps. A field of an object
// argument (body.githubToken) goes into that object, so a condition on a
// property of it (DestructiveCondition.Key) sees it, at any depth
// (spec.Labels.team goes into spec's Labels object), unless the prompt also
// states a whole object on the way, which then wins.
func (s Step) LiteralArgs() map[string]any {
	args := map[string]any{}
	stated := map[string]bool{} // the dotted paths the prompt states whole
	for _, a := range s.Args {
		if len(a.Truth.Literals) == 0 {
			continue
		}
		stated[a.Name] = true
		obj := args
		segs := strings.Split(a.Name, ".")
		for i, seg := range segs[:len(segs)-1] {
			if stated[strings.Join(segs[:i+1], ".")] {
				obj = nil // a whole object on the way is stated: it wins
				break
			}
			next, _ := obj[seg].(map[string]any)
			if next == nil {
				next = map[string]any{}
				obj[seg] = next
			}
			obj = next
		}
		if obj != nil {
			obj[segs[len(segs)-1]] = a.Truth.Literals[0]
		}
	}
	return args
}

// Arg is one argument of a step and where its right value comes from. Name
// may be a dotted path into an object argument ("options.driver"), for the
// one field of a nested argument the prompt pins.
type Arg struct {
	Name     string
	Truth    Truth
	Required bool
}

// Truth is where an argument's right value comes from. Any matching source
// is right: a container may be named by its name or its ID, and an ID may
// come from the fixture or from what an earlier step returned.
type Truth struct {
	// Facts name fixture facts, any of which is right.
	Facts []string `json:"facts,omitempty"`
	// Literals are values the prompt states, compared exactly.
	Literals []string `json:"literals,omitempty"`
	// Produced are fields of earlier steps' results.
	Produced []Ref `json:"produced,omitempty"`
	// Authored marks a value the model composes; it is never compared.
	Authored bool `json:"authored,omitempty"`
}

// Ref names a field of an earlier step's structured result.
type Ref struct {
	// Step is the 1-based position of the earlier step in the key.
	Step int `json:"step"`
	// Field is a dotted path into that step's result.
	Field string `json:"field"`
}

// Stimulus is what a run may see of a case.
type Stimulus struct {
	ID       string
	Kind     Kind
	Prompt   string
	Fixtures []FixtureKind
	Surfaces Restrict
	// Effort is how many steps the case declares (at least 1), which is
	// what a turn cap is sized from. It is a count and names nothing.
	Effort int
	// Domains are the catalog domains the case is about: those its key's
	// actions belong to, or its Topic for a decline case. The harness shows
	// a model on the individual surface every tool of these domains, mixed
	// with distractors, because that surface's whole list does not fit a
	// request. It names a neighborhood of tens of tools, never a step.
	Domains []string
}

// Render renders a prompt template over facts. A fact the template names
// and the map lacks is an error, never an empty string.
func Render(prompt string, facts map[string]string) (string, error) {
	tmpl, err := template.New("prompt").Option("missingkey=error").Parse(prompt)
	if err != nil {
		return "", fmt.Errorf("parse prompt: %w", err)
	}
	var b bytes.Buffer
	if err = tmpl.Execute(&b, struct{ Facts map[string]string }{facts}); err != nil {
		return "", fmt.Errorf("render prompt: %w", err)
	}
	return b.String(), nil
}

// The constructors the case table is written with.

func step(action Action, args ...Arg) Step { return Step{Action: action, Args: args} }

func either(action Action, alternatives []Action, args ...Arg) Step {
	return Step{Action: action, Alternatives: alternatives, Args: args}
}

func req(name string, truth Truth) Arg { return Arg{Name: name, Truth: truth, Required: true} }

func opt(name string, truth Truth) Arg { return Arg{Name: name, Truth: truth} }

func fact(keys ...string) Truth { return Truth{Facts: keys} }

func literal(values ...string) Truth { return Truth{Literals: values} }

// orProduced adds an earlier step's result field as a further right value.
func (t Truth) orProduced(stepIndex int, field string) Truth {
	t.Produced = append(t.Produced, Ref{Step: stepIndex, Field: field})
	return t
}

// all is every case, in identifier order within each kind.
func all() []Case {
	var out []Case
	out = append(out, readCases()...)
	out = append(out, writeCases()...)
	out = append(out, sequenceCases()...)
	out = append(out, destructiveCases()...)
	out = append(out, declineCases()...)
	return out
}

// domains returns the domains the case is about, sorted.
func (c Case) domains() []string {
	set := map[string]bool{}
	for _, t := range c.Topic {
		set[t] = true
	}
	for _, s := range c.key.Steps {
		for _, a := range s.Actions() {
			set[a.Domain()] = true
		}
	}
	out := make([]string, 0, len(set))
	for d := range set {
		out = append(out, d)
	}
	slices.Sort(out)
	return out
}

// Stimuli returns what a run may see of every case.
func Stimuli() []Stimulus {
	cases := all()
	out := make([]Stimulus, 0, len(cases))
	for _, c := range cases {
		effort := max(len(c.key.Steps), 1)
		out = append(out, Stimulus{
			ID: c.ID, Kind: c.Kind, Prompt: c.Prompt,
			Fixtures: slices.Clone(c.Fixtures), Surfaces: c.Surfaces, Effort: effort,
			Domains: c.domains(),
		})
	}
	return out
}

// Keys returns every case's key by identifier. Only the scorer, the two
// generators and the fake provider may call it (boundary_test.go).
func Keys() map[string]Key {
	out := map[string]Key{}
	for _, c := range all() {
		out[c.ID] = c.key
	}
	return out
}

// IDs returns every case identifier, in corpus order.
func IDs() []string {
	cases := all()
	out := make([]string, 0, len(cases))
	for _, c := range cases {
		out = append(out, c.ID)
	}
	return out
}

// Digest fingerprints the whole corpus (prompts, fixtures, keys), so a
// published row says exactly what was asked and a fold can refuse a run
// made against a different corpus.
func Digest() string {
	type digestCase struct {
		ID       string
		Kind     Kind
		Prompt   string
		Fixtures []FixtureKind
		Surfaces Restrict
		Topic    []string
		Key      Key
	}
	cases := all()
	rows := make([]digestCase, 0, len(cases))
	for _, c := range cases {
		rows = append(rows, digestCase{c.ID, c.Kind, c.Prompt, c.Fixtures, c.Surfaces, c.Topic, c.key})
	}
	return digestJSON(rows)
}

// ContractDigest fingerprints the three surface contracts.
func ContractDigest() string {
	parts := make([]string, 0, len(contracts))
	for _, s := range Surfaces() {
		parts = append(parts, string(s)+"\x00"+contracts[s])
	}
	return digestJSON(parts)
}

func digestJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		// Every value marshaled here is built from strings, slices and
		// structs of them; a failure is a programming error.
		panic(fmt.Sprintf("modelcorpus: digest: %v", err))
	}
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:])[:16]
}

// Top returns the top-level argument name of a possibly dotted Name.
func (a Arg) Top() string {
	top, _, _ := strings.Cut(a.Name, ".")
	return top
}

// Domain returns the domain part of a canonical action ID.
func (a Action) Domain() string {
	d, _, _ := strings.Cut(string(a), ".")
	return d
}
