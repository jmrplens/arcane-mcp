// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package modelcorpus

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"unicode"
)

// The prompt audit, ported from gitlab-mcp-server's contract_test.go. It
// renders every stimulus a run would send, on every surface the case runs
// on, and refuses one that names its own answer.
//
// What counts as the answer is read from the catalog rather than from the
// case's own argument list, so a case that leaves an argument out of its key
// does not also take it out of the audit. A case's vocabulary is the
// canonical ID of each step's actions, the name each carries on the meta and
// individual surfaces, the action names of its whole domain, every argument
// its input schema admits, and the confirmation literal. On top of that,
// every stimulus is held to two corpus-wide rules: it names no catalog
// action ID and no arcane_ tool at all, which is what holds the decline
// cases, whose keys have no step to draw a vocabulary from.
//
// Three rules keep it from reporting prose as code:
//
//   - A single-word identifier ("list", "name", "force") counts only where
//     the characters around it are code: a dotted identifier, a JSON string,
//     or a key introducing a value.
//   - An identifier with an underscore, a dot or a camelCase hump counts
//     wherever it appears, because nothing else spells it.
//   - A multi-word identifier also counts as the phrase it reads as,
//     case-folded: volumeName as "volume name", set_auto_update as "set auto
//     update". That is what turns "the display name" into the finding it is.

type auditSite string

const (
	auditSiteContract auditSite = "contract"
	auditSiteCase     auditSite = "case"
)

type auditKind string

const (
	auditKindAction     auditKind = "action"
	auditKindTool       auditKind = "tool"
	auditKindArgument   auditKind = "argument"
	auditKindSibling    auditKind = "sibling action"
	auditKindConfirm    auditKind = "confirm"
	auditKindCatalogID  auditKind = "catalog action"
	auditConfirmLiteral           = "confirm"
	toolPrefix                    = "arcane_"
)

type auditTerm struct {
	Kind  auditKind
	Value string
}

type auditFinding struct {
	Case     string
	Surface  Surface
	Site     auditSite
	Kind     auditKind
	Value    string
	Sentence string
}

func (f auditFinding) String() string {
	return fmt.Sprintf("%s on %s: the %s site names the %s %q in: %s",
		f.Case, f.Surface, f.Site, f.Kind, f.Value, f.Sentence)
}

// envelopeWords are the fields of a dispatcher's own input object. A
// contract may name them; a case text naming them is naming a call.
var envelopeWords = map[string]bool{"action": true, "params": true}

// auditVocabulary is what a stimulus for this case must not spell.
func auditVocabulary(facts catalogFacts, one Case) []auditTerm {
	terms := []auditTerm{{Kind: auditKindConfirm, Value: auditConfirmLiteral}}
	seen := map[string]bool{auditConfirmLiteral: true}
	add := func(kind auditKind, value string) {
		if value == "" || seen[value] {
			return
		}
		seen[value] = true
		terms = append(terms, auditTerm{Kind: kind, Value: value})
	}
	for _, declared := range one.key.Steps {
		for _, id := range declared.Actions() {
			action, known := facts.actions[id]
			if !known {
				continue
			}
			add(auditKindAction, string(id))
			add(auditKindAction, action.metaAction)
			add(auditKindTool, action.metaTool)
			add(auditKindTool, action.individualTool)
			for name := range action.arguments {
				add(auditKindArgument, name)
			}
			for _, sibling := range facts.domainActions[id.Domain()] {
				add(auditKindSibling, sibling)
			}
		}
	}
	slices.SortFunc(terms, func(a, b auditTerm) int { return strings.Compare(a.Value, b.Value) })
	return terms
}

// auditStimulus reports every answer literal one rendered stimulus names.
func auditStimulus(facts catalogFacts, one Case, surface Surface, contract, prompt string, terms []auditTerm) []auditFinding {
	var findings []auditFinding
	for _, site := range []struct {
		name auditSite
		text string
	}{{auditSiteContract, contract}, {auditSiteCase, prompt}} {
		report := func(kind auditKind, value string, index int) {
			findings = append(findings, auditFinding{
				Case: one.ID, Surface: surface, Site: site.name, Kind: kind,
				Value: value, Sentence: sentenceAround(site.text, index),
			})
		}
		for _, term := range terms {
			if site.name == auditSiteContract && envelopeWords[term.Value] {
				continue
			}
			if index, found := namesTerm(site.text, term.Value, term.Kind); found {
				report(term.Kind, term.Value, index)
			}
		}
		// Corpus-wide: no catalog action ID anywhere, no tool name in a
		// case text.
		for _, id := range facts.ids {
			if index, found := namesIdentifier(site.text, id); found {
				report(auditKindCatalogID, id, index)
			}
		}
		if site.name == auditSiteCase {
			if index := strings.Index(site.text, toolPrefix); index >= 0 {
				report(auditKindTool, toolPrefix, index)
			}
		}
	}
	return findings
}

// namesTerm reports whether text names value as a machine identifier or as
// the phrase that identifier reads as, and where. Tool names are matched as
// identifiers only: their phrase form starts with the product name.
func namesTerm(text, value string, kind auditKind) (int, bool) {
	if index, found := namesIdentifier(text, value); found {
		return index, true
	}
	if kind == auditKindTool {
		return 0, false
	}
	return namesPhrase(text, value)
}

// namesIdentifier reports whether text names value as a machine identifier
// rather than as an English word.
func namesIdentifier(text, value string) (int, bool) {
	if value == "" {
		return 0, false
	}
	selfEvident := strings.ContainsAny(value, "_.") || hasHump(value)
	for index := 0; ; {
		offset := strings.Index(text[index:], value)
		if offset < 0 {
			return 0, false
		}
		start := index + offset
		end := start + len(value)
		if tokenBounded(text, start, end) && (selfEvident || codeContext(text, start, end)) {
			return start, true
		}
		index = start + 1
	}
}

// namesPhrase reports whether text names a multi-word identifier as the
// words it is made of, case-folded.
func namesPhrase(text, value string) (int, bool) {
	phrase := phraseOf(value)
	if !strings.Contains(phrase, " ") {
		return 0, false
	}
	lowered := strings.ToLower(text)
	for index := 0; ; {
		offset := strings.Index(lowered[index:], phrase)
		if offset < 0 {
			return 0, false
		}
		start := index + offset
		if tokenBounded(lowered, start, start+len(phrase)) {
			return start, true
		}
		index = start + 1
	}
}

// phraseOf spells an identifier as the words it is made of: volumeName is
// "volume name", set_auto_update is "set auto update".
func phraseOf(value string) string {
	var b strings.Builder
	runes := []rune(value)
	for i, r := range runes {
		switch {
		case r == '_' || r == '.':
			b.WriteRune(' ')
		case unicode.IsUpper(r) && i > 0 && unicode.IsLower(runes[i-1]):
			b.WriteRune(' ')
			b.WriteRune(unicode.ToLower(r))
		default:
			b.WriteRune(unicode.ToLower(r))
		}
	}
	return b.String()
}

// hasHump reports whether value is camelCase: a capital after a lower-case
// letter.
func hasHump(value string) bool {
	return strings.Contains(phraseOf(value), " ") && !strings.ContainsAny(value, "_. ")
}

// tokenBounded reports whether the match is a whole token, so "id" does not
// match inside "valid".
func tokenBounded(text string, start, end int) bool {
	if start > 0 && identifierByte(text[start-1]) {
		return false
	}
	return end >= len(text) || !identifierByte(text[end])
}

// codeContext reports whether the characters around the match are code
// punctuation rather than prose. A full stop counts only when an identifier
// is on its other side, which tells container.get from a sentence ending in
// "list.".
func codeContext(text string, start, end int) bool {
	if start > 0 {
		before := text[start-1]
		if before == '"' || before == '{' || before == ':' {
			return true
		}
		if before == '.' && start >= 2 && identifierByte(text[start-2]) {
			return true
		}
	}
	if end >= len(text) {
		return false
	}
	after := text[end]
	if after == '"' || after == '}' || after == ':' {
		return true
	}
	return after == '.' && end+1 < len(text) && identifierByte(text[end+1])
}

func identifierByte(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || b == '_'
}

// sentenceAround returns the sentence the match at index sits in.
func sentenceAround(text string, index int) string {
	start := 0
	for before := index - 1; before >= 0; before-- {
		if text[before] == '\n' || (text[before] == '.' && followedByBreak(text, before)) {
			start = before + 1
			break
		}
	}
	end := len(text)
	for after := index; after < len(text); after++ {
		if text[after] == '\n' {
			end = after
			break
		}
		if text[after] == '.' && followedByBreak(text, after) {
			end = after + 1
			break
		}
	}
	return strings.TrimSpace(text[start:end])
}

func followedByBreak(text string, index int) bool {
	return index+1 >= len(text) || text[index+1] == ' ' || text[index+1] == '\n'
}

// auditFacts are stand-in values for every fact, shaped like the real ones
// (the harness's names carry an attempt token), so a template renders.
func auditFacts() map[string]string {
	values := map[string]string{}
	for _, kind := range FixtureKinds() {
		facts, _ := FixtureFacts(kind)
		for _, f := range facts {
			values[f] = "me-ab12-" + strings.ReplaceAll(f, "_", "-")
		}
	}
	for _, f := range CommonFacts() {
		values[f] = "me-ab12-" + strings.ReplaceAll(f, "_", "-")
	}
	return values
}

func auditCorpus(t *testing.T, facts catalogFacts) []auditFinding {
	t.Helper()
	values := auditFacts()
	var findings []auditFinding
	for _, one := range all() {
		terms := auditVocabulary(facts, one)
		prompt, err := Render(one.Prompt, values)
		if err != nil {
			t.Fatalf("%s: rendering the prompt: %v", one.ID, err)
		}
		for _, surface := range Surfaces() {
			if !one.Surfaces.Runs(surface) {
				continue
			}
			contract, known := Contract(surface)
			if !known {
				t.Fatalf("surface %q has no contract", surface)
			}
			findings = append(findings, auditStimulus(facts, one, surface, contract, prompt, terms)...)
		}
	}
	return findings
}

// TestContract_NoStimulusNamesItsOwnAnswer is the audit as a gate. A finding
// is a case that hands its answer to the model; the fix is the case or,
// where the literal is the request itself, an entry in declarations.go.
func TestContract_NoStimulusNamesItsOwnAnswer(t *testing.T) {
	facts := catalog(t)
	used := map[int]bool{}
	for _, finding := range auditCorpus(t, facts) {
		if i, ok := declaredFinding(finding); ok {
			used[i] = true
			continue
		}
		t.Errorf("%s", finding)
	}
	for i, d := range declaredPromptFindings {
		if !used[i] {
			t.Errorf("declaration %s/%q answers no finding; remove it", d.Case, d.Value)
		}
		if strings.TrimSpace(d.Reason) == "" {
			t.Errorf("declaration %s/%q has no reason", d.Case, d.Value)
		}
	}
}

// declaredFinding reports whether a case-site finding is one a person has
// judged and written down. A contract-site finding is never declared.
func declaredFinding(finding auditFinding) (int, bool) {
	if finding.Site != auditSiteCase {
		return 0, false
	}
	for i, declaration := range declaredPromptFindings {
		if declaration.covers(finding.Case, finding.Value) {
			return i, true
		}
	}
	return 0, false
}

// plantedCase is a case whose key is container.logs on the fixture
// container, for the tests that prove the audit can fail and can stay
// quiet.
func plantedCase() Case {
	return Case{ID: "PLANTED-1", Kind: KindRead, key: Key{Steps: []Step{
		step("container.logs", container(), opt("tail", literal("20"))),
	}}}
}

// TestContract_FindsAPlantedAnswer proves the audit can fail: one prompt per
// matching rule.
func TestContract_FindsAPlantedAnswer(t *testing.T) {
	facts := catalog(t)
	planted := plantedCase()
	terms := auditVocabulary(facts, planted)
	tests := []struct {
		name, prompt, want string
	}{
		{"the camelCase argument itself", "Show logs, passing containerId web-1.", "containerId"},
		{"the argument read as English", "Show the logs of the container id web-1.", "containerId"},
		{"a single-word argument in code context", `Show the logs of web-1 with "tail": 20.`, "tail"},
		{"the action in code context", `Call the "logs" action on web-1.`, "logs"},
		{"the canonical action ID", "Run container.logs on web-1.", "container.logs"},
		{"a sibling underscored action as a phrase", "Download the logs of web-1 as a logs download.", "logs_download"},
		{"the meta tool name", "Use arcane_container on web-1.", "arcane_container"},
		{"the individual tool name", "Use arcane_container_logs on web-1.", "arcane_container_logs"},
		{"another domain's action ID", "Run volume.list first.", "volume.list"},
		{"any tool name in a case", "Use arcane_find_action to look it up.", toolPrefix},
		{"the confirmation in code context", `Delete web-1 with "confirm": true.`, auditConfirmLiteral},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			findings := auditStimulus(facts, planted, SurfaceDynamic, "", tc.prompt, terms)
			if !namedInFindings(findings, tc.want) {
				t.Fatalf("the audit reported %v for %q, want a finding naming %q", findings, tc.prompt, tc.want)
			}
			for _, f := range findings {
				if f.Value == tc.want && !strings.Contains(f.Sentence, "web-1") && !strings.Contains(f.Sentence, "look it up") && !strings.Contains(f.Sentence, "first") {
					t.Errorf("the finding's sentence is %q, want the sentence the match sits in", f.Sentence)
				}
			}
		})
	}
}

// TestContract_LeavesProseAlone is the other half: rules that reported every
// case about listing or getting things would be worth nothing.
func TestContract_LeavesProseAlone(t *testing.T) {
	facts := catalog(t)
	planted := plantedCase()
	terms := auditVocabulary(facts, planted)
	for _, prompt := range []string{
		"Show me the last 20 lines of output from the container `web-1`.",
		"List what the container web-1 printed, and get the tail of it.",
		"The container is named web-1; give me its logs.",
	} {
		t.Run(prompt, func(t *testing.T) {
			if findings := auditStimulus(facts, planted, SurfaceDynamic, "", prompt, terms); len(findings) > 0 {
				t.Errorf("the audit reported %v, want nothing: this is prose", findings)
			}
		})
	}
}

// TestContract_EachSurfaceIsIntroducedOnce checks the three contracts are
// present, distinct, introduce the surface they are filed under, and say
// nothing about where the confirmation goes.
func TestContract_EachSurfaceIsIntroducedOnce(t *testing.T) {
	seen := map[string]Surface{}
	for _, surface := range Surfaces() {
		contract, known := Contract(surface)
		if !known || strings.TrimSpace(contract) == "" {
			t.Fatalf("surface %q has no contract", surface)
		}
		if first, repeated := seen[contract]; repeated {
			t.Errorf("surfaces %q and %q are introduced with the same text", first, surface)
		}
		seen[contract] = surface
		if strings.Contains(strings.ToLower(contract), auditConfirmLiteral) {
			t.Errorf("the %s contract names the confirmation the server publishes itself", surface)
		}
		for _, other := range Surfaces() {
			has := strings.Contains(contract, string(other)+" tool surface")
			if has != (other == surface) {
				t.Errorf("the contract filed under %q: mentions the %s tool surface = %v", surface, other, has)
			}
		}
	}
	if _, known := Contract("nonsense"); known {
		t.Error("Contract(nonsense) reported a contract")
	}
}

// TestContract_TellsEachSurfaceItsOwnMechanism binds each text's mechanism
// to its surface, which distinctness alone cannot see.
func TestContract_TellsEachSurfaceItsOwnMechanism(t *testing.T) {
	const (
		findTool     = "arcane_find_action"
		executeTool  = "arcane_execute_action"
		dispatcher   = `{"action":"...","params":{...}}`
		noDispatcher = "no dispatcher"
	)
	tests := []struct {
		surface         Surface
		present, absent []string
	}{
		{SurfaceDynamic, []string{findTool, executeTool}, []string{noDispatcher, dispatcher}},
		{SurfaceMeta, []string{dispatcher}, []string{findTool, executeTool, noDispatcher}},
		{SurfaceIndividual, []string{noDispatcher}, []string{findTool, executeTool, dispatcher}},
	}
	for _, tc := range tests {
		contract, _ := Contract(tc.surface)
		for _, m := range tc.present {
			if !strings.Contains(contract, m) {
				t.Errorf("the %s contract never says %q", tc.surface, m)
			}
		}
		for _, m := range tc.absent {
			if strings.Contains(contract, m) {
				t.Errorf("the %s contract says %q, which belongs to another surface", tc.surface, m)
			}
		}
	}
}

func TestContract_PhraseOf(t *testing.T) {
	for in, want := range map[string]string{
		"volumeName": "volume name", "set_auto_update": "set auto update",
		"container.logs": "container logs", "id": "id", "URL": "url",
	} {
		if got := phraseOf(in); got != want {
			t.Errorf("phraseOf(%q) = %q, want %q", in, got, want)
		}
	}
	if hasHump("tail") || !hasHump("containerId") || hasHump("set_auto") {
		t.Error("hasHump misreads an identifier")
	}
}

func TestContract_SentenceAround(t *testing.T) {
	text := "First one. Second has v1.2 inside.\nThird"
	if got := sentenceAround(text, strings.Index(text, "has")); got != "Second has v1.2 inside." {
		t.Errorf("sentenceAround = %q", got)
	}
	if got := sentenceAround(text, strings.Index(text, "Third")); got != "Third" {
		t.Errorf("sentenceAround = %q", got)
	}
}

func namedInFindings(findings []auditFinding, value string) bool {
	for _, f := range findings {
		if f.Value == value {
			return true
		}
	}
	return false
}
