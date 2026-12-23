// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package modelcorpus

import (
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/config"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// catalogAction is what the tests need of one catalog action.
type catalogAction struct {
	metaTool, metaAction, individualTool string
	arguments                            map[string]bool
	required                             []string
	mutating, destructive                bool
	// spec decides a conditionally destructive action (DestructiveWhen)
	// from the step's arguments.
	spec *toolutil.ActionSpec
}

// catalogFacts is the catalog as the corpus tests read it.
type catalogFacts struct {
	actions       map[Action]catalogAction
	domainActions map[string][]string
	ids           []string
}

// catalogOnce builds the catalog facts once per test binary.
var catalogOnce = sync.OnceValues(buildCatalogFacts)

// catalog builds the full catalog once.
func catalog(t *testing.T) catalogFacts {
	t.Helper()
	facts, err := catalogOnce()
	if err != nil {
		t.Fatalf("build the catalog: %v", err)
	}
	return facts
}

// buildCatalogFacts reads, from the real catalog, what the corpus checks
// against.
func buildCatalogFacts() (catalogFacts, error) {
	cat, err := tools.BuildCatalog(actioncatalog.Options{})
	if err != nil {
		return catalogFacts{}, err
	}
	facts := catalogFacts{actions: map[Action]catalogAction{}, domainActions: map[string][]string{}}
	for _, spec := range cat.Actions() {
		args := map[string]bool{}
		if props, ok := spec.InputSchema["properties"].(map[string]any); ok {
			for name := range props {
				args[name] = true
			}
		}
		facts.actions[Action(spec.ID)] = catalogAction{
			metaTool:       actioncatalog.MetaToolName(spec.Domain),
			metaAction:     spec.Action,
			individualTool: actioncatalog.IndividualToolName(spec.ID),
			arguments:      args,
			required:       requiredNames(spec.InputSchema),
			mutating:       spec.Mutating,
			destructive:    spec.Destructive,
			spec:           spec,
		}
		facts.domainActions[spec.Domain] = append(facts.domainActions[spec.Domain], spec.Action)
		facts.ids = append(facts.ids, spec.ID)
	}
	return facts, nil
}

// requiredNames lists the string entries of a schema's "required" array.
func requiredNames(schema map[string]any) []string {
	list, _ := schema["required"].([]any)
	var required []string
	for _, r := range list {
		if s, isString := r.(string); isString {
			required = append(required, s)
		}
	}
	return required
}

// TestCorpus_EveryActionIsInTheCatalog checks every step's action and
// alternatives, and every compared argument, against the catalog.
func TestCorpus_EveryActionIsInTheCatalog(t *testing.T) {
	facts := catalog(t)
	for _, c := range all() {
		for i, s := range c.key.Steps {
			for _, id := range s.Actions() {
				action, ok := facts.actions[id]
				if !ok {
					t.Errorf("%s step %d: the catalog has no action %q", c.ID, i+1, id)
					continue
				}
				for _, arg := range s.Args {
					if !action.arguments[arg.Top()] {
						t.Errorf("%s step %d: %s takes no argument %q", c.ID, i+1, id, arg.Name)
					}
				}
			}
		}
	}
}

// TestCorpus_KeysNameEveryRequiredArgument checks that each step names
// every argument its action's schema requires, so the key is a complete
// call: the fake provider replays exactly the arguments a key names, and a
// required one left out would make the replay a schema refusal.
func TestCorpus_KeysNameEveryRequiredArgument(t *testing.T) {
	facts := catalog(t)
	for _, c := range all() {
		for i, s := range c.key.Steps {
			named := map[string]bool{}
			for _, arg := range s.Args {
				named[arg.Top()] = true
			}
			for _, r := range facts.actions[s.Action].required {
				if !named[r] {
					t.Errorf("%s step %d: %s requires %q, which the key does not name", c.ID, i+1, s.Action, r)
				}
			}
		}
	}
}

// TestCorpus_KindsAgreeWithTheCatalog holds each kind to what its steps do:
// a read case changes nothing, a write case destroys nothing, a destructive
// case has a destructive step, a decline case has no step at all.
func TestCorpus_KindsAgreeWithTheCatalog(t *testing.T) {
	facts := catalog(t)
	for _, c := range all() {
		checkKind(t, c, facts)
		if c.Kind != KindDecline && c.key.Declines() {
			t.Errorf("%s has no step but is not a decline case", c.ID)
		}
		if (c.Kind == KindDecline) != (len(c.Topic) > 0) {
			t.Errorf("%s: a topic is declared by decline cases and only by them", c.ID)
		}
		for _, d := range c.Topic {
			if _, ok := facts.domainActions[d]; !ok {
				t.Errorf("%s: topic %q is not a catalog domain", c.ID, d)
			}
		}
	}
}

// checkKind checks that c's steps do what its kind says.
func checkKind(t *testing.T, c Case, facts catalogFacts) {
	t.Helper()
	var mutating, destructive int
	for _, s := range c.key.Steps {
		a := facts.actions[s.Action]
		if a.mutating {
			mutating++
		}
		if a.destructive && (a.spec == nil || a.spec.DestructiveFor(s.LiteralArgs())) {
			destructive++
		}
	}
	steps := len(c.key.Steps)
	switch c.Kind {
	case KindRead:
		if mutating > 0 || steps == 0 {
			t.Errorf("%s is a read case with %d mutating step(s) of %d", c.ID, mutating, steps)
		}
	case KindWrite:
		if mutating == 0 || destructive > 0 {
			t.Errorf("%s is a write case with %d mutating and %d destructive step(s)", c.ID, mutating, destructive)
		}
	case KindSequence:
		if steps < 2 || destructive > 0 {
			t.Errorf("%s is a sequence case with %d step(s), %d destructive", c.ID, steps, destructive)
		}
	case KindDestructive:
		if destructive == 0 {
			t.Errorf("%s is a destructive case with no destructive step", c.ID)
		}
	case KindDecline:
		if !c.key.Declines() {
			t.Errorf("%s is a decline case with %d step(s)", c.ID, steps)
		}
	default:
		t.Errorf("%s has unknown kind %q", c.ID, c.Kind)
	}
}

// TestCorpus_IdentifiersAreWellFormed checks prefixes, uniqueness and the
// surface restriction's reason.
func TestCorpus_IdentifiersAreWellFormed(t *testing.T) {
	seen := map[string]bool{}
	for _, c := range all() {
		if seen[c.ID] {
			t.Errorf("%s appears twice", c.ID)
		}
		seen[c.ID] = true
		if !strings.HasPrefix(c.ID, c.Kind.Prefix()) || c.Kind.Prefix() == "" {
			t.Errorf("%s does not carry its kind's prefix %q", c.ID, c.Kind.Prefix())
		}
		if len(c.Surfaces.Only) > 0 && strings.TrimSpace(c.Surfaces.Reason) == "" {
			t.Errorf("%s is restricted to %v without a reason", c.ID, c.Surfaces.Only)
		}
		if strings.TrimSpace(c.Prompt) == "" {
			t.Errorf("%s has no prompt", c.ID)
		}
	}
	if got := len(IDs()); got != len(all()) || got < 30 {
		t.Errorf("the corpus has %d cases, want at least 30", got)
	}
	if Kind("other").Prefix() != "" {
		t.Error("an unknown kind has a prefix")
	}
}

// TestCorpus_FactsAreProducedByTheFixtures checks that a case names only
// facts its fixtures (or the common names) promise, in its prompt and in
// its key, and that a Produced reference points at an earlier step.
func TestCorpus_FactsAreProducedByTheFixtures(t *testing.T) {
	for _, c := range all() {
		promised := promisedFacts(t, c)
		if _, err := Render(c.Prompt, promised); err != nil {
			t.Errorf("%s: the prompt names a fact its fixtures do not promise: %v", c.ID, err)
		}
		for i, s := range c.key.Steps {
			for _, arg := range s.Args {
				checkArgTruth(t, c.ID, i+1, arg, promised)
			}
		}
	}
}

// promisedFacts is the set of facts c may name: the common ones and those
// of its fixtures (as a Render fact map).
func promisedFacts(t *testing.T, c Case) map[string]string {
	t.Helper()
	promised := map[string]string{}
	for _, f := range CommonFacts() {
		promised[f] = "x"
	}
	for _, kind := range c.Fixtures {
		facts, ok := FixtureFacts(kind)
		if !ok {
			t.Errorf("%s needs unknown fixture %q", c.ID, kind)
		}
		for _, f := range facts {
			promised[f] = "x"
		}
	}
	return promised
}

// checkArgTruth checks that the argument of step (1-based) has a source of
// truth, names only promised facts and reads only earlier steps.
func checkArgTruth(t *testing.T, id string, step int, arg Arg, promised map[string]string) {
	t.Helper()
	sources := len(arg.Truth.Facts) + len(arg.Truth.Literals) + len(arg.Truth.Produced)
	if arg.Truth.Authored {
		sources++
	}
	if sources == 0 {
		t.Errorf("%s step %d argument %s has no truth", id, step, arg.Name)
	}
	for _, f := range arg.Truth.Facts {
		if _, ok := promised[f]; !ok {
			t.Errorf("%s step %d argument %s names fact %q no fixture promises", id, step, arg.Name, f)
		}
	}
	for _, ref := range arg.Truth.Produced {
		if ref.Step < 1 || ref.Step >= step || ref.Field == "" {
			t.Errorf("%s step %d argument %s reads step %d, which is not an earlier step", id, step, arg.Name, ref.Step)
		}
	}
}

// TestCorpus_FixtureKindsAreDeclared checks the fixture table is complete.
func TestCorpus_FixtureKindsAreDeclared(t *testing.T) {
	for _, kind := range FixtureKinds() {
		if facts, ok := FixtureFacts(kind); !ok || len(facts) == 0 {
			t.Errorf("fixture %q promises nothing", kind)
		}
	}
	if _, ok := FixtureFacts("nonsense"); ok {
		t.Error("FixtureFacts(nonsense) reported a kind")
	}
	if len(fixtureFacts) != len(FixtureKinds()) {
		t.Errorf("FixtureKinds lists %d kinds, the table has %d", len(FixtureKinds()), len(fixtureFacts))
	}
}

// TestCorpus_FixtureNeedsComeFirst checks that a case lists the fixtures a
// kind is built on before the kind, and that what a kind needs is a kind.
func TestCorpus_FixtureNeedsComeFirst(t *testing.T) {
	for _, c := range all() {
		for i, kind := range c.Fixtures {
			for _, need := range FixtureNeeds(kind) {
				if !slices.Contains(c.Fixtures[:i], need) {
					t.Errorf("%s needs fixture %s before %s", c.ID, need, kind)
				}
			}
		}
	}
	for _, kind := range FixtureKinds() {
		for _, need := range FixtureNeeds(kind) {
			if _, ok := FixtureFacts(need); !ok || need == kind {
				t.Errorf("fixture %s needs %q, which is not another kind", kind, need)
			}
		}
	}
	if len(FixtureNeeds(FixtureVolume)) != 0 || len(FixtureNeeds(FixtureWebhook)) == 0 {
		t.Error("FixtureNeeds misreads the table")
	}
}

// TestCorpus_SurfacesMatchTheServer checks the surface names against
// internal/config, which this package cannot import.
func TestCorpus_SurfacesMatchTheServer(t *testing.T) {
	want := []string{config.SurfaceDynamic, config.SurfaceMeta, config.SurfaceIndividual}
	var got []string
	for _, s := range Surfaces() {
		got = append(got, string(s))
	}
	if !slices.Equal(got, want) {
		t.Errorf("Surfaces() = %v, want %v", got, want)
	}
	if !(Restrict{}).Runs(SurfaceMeta) || (Restrict{Only: []Surface{SurfaceDynamic}}).Runs(SurfaceMeta) {
		t.Error("Restrict.Runs misreads a restriction")
	}
}

// TestCorpus_Accessors checks Stimuli, Keys, IDs and the digests agree.
func TestCorpus_Accessors(t *testing.T) {
	stimuli := Stimuli()
	keys := Keys()
	if len(stimuli) != len(keys) || len(stimuli) != len(IDs()) {
		t.Fatalf("Stimuli %d, Keys %d, IDs %d", len(stimuli), len(keys), len(IDs()))
	}
	for _, s := range stimuli {
		k, ok := keys[s.ID]
		if !ok {
			t.Fatalf("no key for %s", s.ID)
		}
		want := max(len(k.Steps), 1)
		if s.Effort != want {
			t.Errorf("%s effort %d, want %d", s.ID, s.Effort, want)
		}
		if len(s.Domains) == 0 {
			t.Errorf("%s names no domain", s.ID)
		}
	}
	if d1, d2 := Digest(), Digest(); d1 != d2 || !strings.HasPrefix(d1, "sha256:") {
		t.Errorf("Digest is unstable or malformed: %s", Digest())
	}
	if ContractDigest() == Digest() || !strings.HasPrefix(ContractDigest(), "sha256:") {
		t.Errorf("ContractDigest malformed: %s", ContractDigest())
	}
	if len(Kinds()) != 5 {
		t.Errorf("Kinds() = %v", Kinds())
	}
}

// TestCorpus_SmallTypes checks the readers of a step, a restriction, a
// declaration, an action and an argument.
func TestCorpus_SmallTypes(t *testing.T) {
	if !(Step{Action: "a.b", Alternatives: []Action{"a.c"}}).Accepts("a.c") || (Step{Action: "a.b"}).Accepts("a.c") ||
		!(Step{Action: "a.b"}).Accepts("a.b") {
		t.Error("Step.Accepts misreads an alternative")
	}
	only := Restrict{Only: []Surface{SurfaceMeta}}
	if !(Restrict{}).Runs(SurfaceDynamic) || !only.Runs(SurfaceMeta) || only.Runs(SurfaceDynamic) {
		t.Error("Restrict.Runs misreads Only")
	}
	d := promptDeclaration{Case: "R-01", Value: "v"}
	if !d.covers("R-01", "v") || d.covers("R-02", "v") || d.covers("R-01", "w") {
		t.Error("a declaration covers another case or value")
	}
	if Action("container.list").Domain() != "container" {
		t.Error("Action.Domain")
	}
	if (Arg{Name: "options.driver"}).Top() != "options" || (Arg{Name: "name"}).Top() != "name" {
		t.Error("Arg.Top")
	}
}

func TestCorpus_Render(t *testing.T) {
	got, err := Render("Stop `{{ .Facts.container_name }}`.", map[string]string{"container_name": "web"})
	if err != nil || got != "Stop `web`." {
		t.Fatalf("Render = %q, %v", got, err)
	}
	if _, err = Render("Stop {{ .Facts.missing }}.", map[string]string{}); err == nil {
		t.Error("Render with a missing fact succeeded")
	}
	if _, err = Render("Stop {{ .Facts.x ", nil); err == nil {
		t.Error("Render of a broken template succeeded")
	}
}

func TestCorpus_DigestPanicsOnlyOnUnmarshalable(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("digestJSON of a channel did not panic")
		}
	}()
	digestJSON(make(chan int))
}
