// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package dynamic

import (
	"maps"
	"slices"
	"sort"
	"strings"
	"unicode"

	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// synonyms maps words a model is likely to use onto the vocabulary of
// Arcane's action IDs. Kept small and specific: a broad synonym list makes
// every query match everything.
var synonyms = map[string][]string{
	"rm":         {"delete", "remove"},
	"del":        {"delete", "remove"},
	"erase":      {"delete", "remove"},
	"whoami":     {"me"},
	"who":        {"me"},
	"ls":         {"list"},
	"show":       {"get", "list"},
	"describe":   {"get"},
	"inspect":    {"get"},
	"details":    {"get"},
	"info":       {"get", "info"},
	"view":       {"get"},
	"find":       {"list", "search"},
	"all":        {"list"},
	"new":        {"create"},
	"add":        {"create"},
	"make":       {"create"},
	"edit":       {"update", "edit"},
	"modify":     {"update"},
	"change":     {"update"},
	"set":        {"update", "set"},
	"run":        {"start", "run", "up"},
	"launch":     {"start", "up"},
	"deploy":     {"deploy", "up"},
	"halt":       {"stop"},
	"shutdown":   {"stop", "down"},
	"reboot":     {"restart"},
	"compose":    {"project", "compose"},
	"stack":      {"project", "stack"},
	"stacks":     {"project", "stack"},
	"log":        {"logs"},
	"metrics":    {"stats"},
	"usage":      {"stats", "usage"},
	"cpu":        {"stats"},
	"memory":     {"stats"},
	"shell":      {"exec"},
	"terminal":   {"exec"},
	"command":    {"exec"},
	"cleanup":    {"prune"},
	"clean":      {"prune"},
	"vuln":       {"vulnerability"},
	"vulns":      {"vulnerability"},
	"cve":        {"vulnerability"},
	"cves":       {"vulnerability"},
	"scan":       {"scan", "vulnerability"},
	"key":        {"key", "api_key"},
	"token":      {"token", "api_key"},
	"registry":   {"registry"},
	"registries": {"registry"},
	"env":        {"environment"},
	"envs":       {"environment"},
	"agent":      {"environment", "agent"},
	"host":       {"environment"},
	"node":       {"node", "swarm_node"},
	"service":    {"service", "swarm_service"},
	"secret":     {"secret", "swarm_secret"},
	"secrets":    {"secret", "swarm_secret"},
	"upgrade":    {"upgrade", "update"},
	"outdated":   {"image_update", "updates"},
	"repo":       {"repository", "git_repository"},
	"git":        {"git_repository", "gitops"},
	"cron":       {"job", "schedules"},
	"schedule":   {"job", "schedules"},
	"backups":    {"backup"},
	"restore":    {"restore"},
	"bucket":     {"s3_destination"},
	"s3":         {"s3_destination"},
	"user":       {"user"},
	"me":         {"me", "auth"},
	"password":   {"password", "auth"},
	"health":     {"health", "server"},
	"version":    {"version"},
}

// equivalents are words Arcane itself uses interchangeably across domains
// and models use interchangeably in requests; they count as the query's own
// word.
var equivalents = map[string][]string{
	"delete":  {"remove", "destroy"},
	"remove":  {"delete", "destroy"},
	"destroy": {"delete", "remove"},
	"start":   {"up"},
	"up":      {"start"},
	"stop":    {"down"},
	"down":    {"stop"},
}

// stopwords carry no signal in a catalog query.
var stopwords = map[string]bool{
	"a": true, "an": true, "the": true, "of": true, "for": true, "to": true, "in": true,
	"on": true, "and": true, "or": true, "with": true, "from": true, "by": true,
	"i": true, "want": true, "please": true, "how": true, "do": true, "can": true, "this": true,
	"that": true, "it": true, "is": true, "are": true, "be": true, "into": true, "using": true,
}

func tokenize(s string) []string {
	s = strings.ToLower(s)
	fields := strings.FieldsFunc(s, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	out := fields[:0]
	for _, f := range fields {
		if !stopwords[f] {
			out = append(out, f)
		}
	}
	return out
}

// stem folds plural and common suffixes so "containers" matches "container".
func stem(w string) string {
	switch {
	case len(w) > 4 && strings.HasSuffix(w, "ies"):
		return w[:len(w)-3] + "y"
	case len(w) > 4 && strings.HasSuffix(w, "sses"):
		return w[:len(w)-2]
	case len(w) > 3 && strings.HasSuffix(w, "es") && (strings.HasSuffix(w, "xes") || strings.HasSuffix(w, "ches") || strings.HasSuffix(w, "shes")):
		return w[:len(w)-2]
	case len(w) > 3 && strings.HasSuffix(w, "s") && !strings.HasSuffix(w, "ss") && !strings.HasSuffix(w, "us"):
		return w[:len(w)-1]
	}
	return w
}

type docIndex struct {
	spec *toolutil.ActionSpec
	// weighted term sets
	id, action, domain, title, extra, params map[string]bool
	// aliases are the word sets of the action's aliases, each whole.
	aliases []map[string]bool
}

func newDocIndex(spec *toolutil.ActionSpec) *docIndex {
	set := func(texts ...string) map[string]bool {
		m := map[string]bool{}
		for _, t := range texts {
			for _, w := range tokenize(strings.NewReplacer("_", " ", ".", " ").Replace(t)) {
				m[stem(w)] = true
			}
		}
		return m
	}
	props, _ := spec.InputSchema["properties"].(map[string]any)
	params := make([]string, 0, len(props))
	for k := range props {
		params = append(params, splitCamel(k))
	}
	extra := append(append(append([]string{spec.Description, spec.Usage}, spec.Aliases...), spec.Tags...), spec.OperationID)
	aliases := make([]map[string]bool, 0, len(spec.Aliases))
	for _, a := range spec.Aliases {
		aliases = append(aliases, set(a))
	}
	return &docIndex{
		spec:    spec,
		aliases: aliases,
		id:      set(spec.ID),
		action:  set(spec.Action),
		domain:  set(spec.Domain),
		title:   set(spec.Title),
		extra:   set(extra...),
		params:  set(params...),
	}
}

func splitCamel(s string) string {
	var b strings.Builder
	for i, r := range s {
		if i > 0 && unicode.IsUpper(r) {
			b.WriteRune(' ')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// queryTerm is one word searched for: a query word's stem, an equivalent
// of it, or (at half weight) a word of one of its synonyms.
type queryTerm struct {
	word    string
	synonym bool
	// origin is the query word this term stands for.
	origin string
}

// expandQuery turns the query's words into the terms searched for, each
// once, in query order.
func expandQuery(terms []string) []queryTerm {
	var expanded []queryTerm
	seen := map[string]bool{}
	add := func(t queryTerm) {
		if !seen[t.word] {
			expanded = append(expanded, t)
			seen[t.word] = true
		}
	}
	for _, t := range terms {
		w := stem(t)
		add(queryTerm{w, false, w})
		for _, eq := range equivalents[w] {
			add(queryTerm{eq, false, w})
		}
		for _, syn := range synonyms[t] {
			for _, sw := range tokenize(strings.ReplaceAll(syn, "_", " ")) {
				add(queryTerm{stem(sw), true, w})
			}
		}
	}
	return expanded
}

// score scores one action against the query (q, its words and their
// expansion); hit is false when neither its ID nor any term matched.
func (d *docIndex) score(q string, terms []string, expanded []queryTerm) (score int, hit bool) {
	if q == d.spec.ID || strings.EqualFold(q, d.spec.OperationID) {
		score += 1000
	}
	matched := map[string]bool{}
	domainHit, actionHit := map[string]bool{}, map[string]bool{}
	for _, t := range expanded {
		s := d.termWeight(t.word, domainHit, actionHit)
		if s > 0 && !t.synonym {
			matched[t.origin] = true
		}
		if t.synonym {
			s /= 2
		}
		score += s
	}
	if score == 0 {
		return 0, false
	}
	// Reward covering more of the query's own words.
	score += len(matched) * len(matched) * 4
	// The query is exactly one of the action's aliases: as good as its own
	// name. A merged action (container.lifecycle) keeps the old verbs
	// ("stop container") this way.
	if d.aliasIs(terms) {
		score += 20
	}
	return score + d.shapeBonus(terms, domainHit, actionHit), true
}

// termWeight is what a word weighs in the action: in its action words 12,
// its domain words 10, its title 6, its other text 3, its parameters 1. It
// records the action and domain words hit.
func (d *docIndex) termWeight(w string, domainHit, actionHit map[string]bool) int {
	switch {
	case d.action[w]:
		actionHit[w] = true
		return 12
	case d.domain[w]:
		domainHit[w] = true
		return 10
	case d.title[w]:
		return 6
	case d.extra[w]:
		return 3
	case d.params[w]:
		return 1
	}
	return 0
}

// shapeBonus scores how well the action's domain and action words match
// the query as a whole.
func (d *docIndex) shapeBonus(terms []string, domainHit, actionHit map[string]bool) int {
	score := 0
	var rest []string // query words that did not name the domain
	for _, t := range terms {
		if !domainHit[stem(t)] {
			rest = append(rest, stem(t))
		}
	}
	switch {
	case len(domainHit) > 0 && len(actionHit) > 0:
		// The query names both the resource and the verb.
		score += 15
	case len(domainHit) > 0 && len(rest) == 0 && d.readsPlainly():
		// A bare resource name ("settings") means its list or get.
		score += 20
	}
	// The words left after the resource are exactly this action.
	if len(rest) > 0 && (strings.Join(rest, "_") == d.spec.Action || equivalentAction(rest, d.spec.Action)) {
		score += 20
	}
	// Prefer domains and actions without words the query did not ask for.
	score -= 5*unasked(d.domain, domainHit) + 2*unasked(d.action, actionHit)
	// Prefer the plain verb of a domain (list/get) on ties.
	if d.readsPlainly() {
		score++
	}
	return score
}

// readsPlainly reports whether the action is its domain's plain verb, list
// or get.
func (d *docIndex) readsPlainly() bool {
	return d.spec.Action == "list" || d.spec.Action == "get"
}

// unasked is how many of words the query did not hit, or 0 when it hit
// none: then the words say nothing about how well they match.
func unasked(words, hit map[string]bool) int {
	if len(hit) == 0 {
		return 0
	}
	n := 0
	for w := range words {
		if !hit[w] {
			n++
		}
	}
	return n
}

// aliasIs reports whether the query's words, stemmed, are exactly the
// words of one of the action's aliases. terms is empty only when an exact
// ID or operation ID matched a query of stopwords alone, and then only an
// alias made of stopwords alone matches.
func (d *docIndex) aliasIs(terms []string) bool {
	words := map[string]bool{}
	for _, t := range terms {
		words[stem(t)] = true
	}
	for _, a := range d.aliases {
		if len(a) == len(words) && maps.Equal(a, words) {
			return true
		}
	}
	return false
}

// equivalentAction reports whether a one-word remainder is an equivalent of
// a one-word action (delete for remove).
func equivalentAction(rest []string, action string) bool {
	if len(rest) != 1 {
		return false
	}
	return slices.Contains(equivalents[rest[0]], action)
}

type scored struct {
	spec  *toolutil.ActionSpec
	score int
}

// search ranks actions against a free-text query.
func search(docs []*docIndex, query string) []scored {
	q := strings.TrimSpace(strings.ToLower(query))
	terms := tokenize(q)
	expanded := expandQuery(terms)
	var out []scored
	for _, d := range docs {
		if score, hit := d.score(q, terms, expanded); hit {
			out = append(out, scored{d.spec, score})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].score != out[j].score {
			return out[i].score > out[j].score
		}
		return out[i].spec.ID < out[j].spec.ID
	})
	return out
}
