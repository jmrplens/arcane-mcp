// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/modelcorpus"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/modelcorpus/modelrecord"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/modelcorpus/modelscore"
)

// recordSchemaVersion is the committed record's format version.
const recordSchemaVersion = 1

// recordNote is written into the record so a reader of the file knows what
// it is and how it is changed.
const recordNote = "Written by cmd/gen_model_results from model evaluation shards (make model-results-record). Do not edit by hand: every figure is scored from shards by internal/testutil/modelcorpus/modelscore."

// document is the committed record.
type document struct {
	SchemaVersion int    `json:"schemaVersion"`
	Note          string `json:"note"`
	Rows          []row  `json:"rows"`
}

// rowKey is a row's identity: everything that changes what was measured
// rather than how well it went. Two rows differing anywhere here are two
// measurements, never two readings of one.
type rowKey struct {
	Spec           string `json:"spec"`
	Surface        string `json:"surface"`
	CorpusDigest   string `json:"corpusDigest"`
	ContractDigest string `json:"contractDigest"`
	ToolDigest     string `json:"toolDigest"`
	Repeat         int    `json:"repeat"`
	Slice          int    `json:"slice,omitempty"`
}

func (k rowKey) String() string {
	s := fmt.Sprintf("%s on %s (corpus %s, tools %s, repeat %d", k.Spec, k.Surface, k.CorpusDigest, k.ToolDigest, k.Repeat)
	if k.Slice > 0 {
		s += fmt.Sprintf(", slice %d", k.Slice)
	}
	return s + ")"
}

// provenance is what a row says about how it was produced.
type provenance struct {
	Commit         string            `json:"commit"`
	Dirty          bool              `json:"dirty,omitempty"`
	Date           string            `json:"date"`
	ArcaneVersion  string            `json:"arcaneVersion"`
	Provider       string            `json:"provider"`
	Model          string            `json:"model"`
	RequestOptions map[string]string `json:"requestOptions"`
	ServedTools    int               `json:"servedTools"`
	MaxTurnTokens  int               `json:"maxTurnTokens"`
}

// caseResult is one case of a row.
type caseResult struct {
	Case     string            `json:"case"`
	Kind     string            `json:"kind"`
	Attempts int               `json:"attempts"`
	Passes   int               `json:"passes"`
	Excluded int               `json:"excluded,omitempty"`
	Notes    []modelscore.Note `json:"notes,omitempty"`
}

// row is one model on one surface, scored.
type row struct {
	Key        rowKey             `json:"key"`
	Provenance provenance         `json:"provenance"`
	Columns    modelscore.Columns `json:"columns"`
	Cases      []caseResult       `json:"cases"`
}

func (d document) marshal() ([]byte, error) {
	d.SchemaVersion, d.Note = recordSchemaVersion, recordNote
	sort.SliceStable(d.Rows, func(i, j int) bool {
		a, b := d.Rows[i].Key, d.Rows[j].Key
		if a.Surface != b.Surface {
			return surfaceOrder(a.Surface) < surfaceOrder(b.Surface)
		}
		return a.Spec < b.Spec
	})
	body, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encode the record: %w", err)
	}
	return append(body, '\n'), nil
}

func unmarshalDocument(data []byte) (document, error) {
	var d document
	if err := json.Unmarshal(data, &d); err != nil {
		return document{}, fmt.Errorf("read %s: %w", recordPath, err)
	}
	if d.SchemaVersion != recordSchemaVersion {
		return document{}, fmt.Errorf("%s has schema version %d, want %d", recordPath, d.SchemaVersion, recordSchemaVersion)
	}
	return d, nil
}

func surfaceOrder(s string) int {
	for i, x := range modelcorpus.Surfaces() {
		if string(x) == s {
			return i
		}
	}
	return len(modelcorpus.Surfaces())
}

// candidate is one shard read as the row it would publish.
type candidate struct {
	shard modelrecord.Shard
	row   row
}

// refusal is one row that will not be published, and why.
type refusal struct {
	Key, Rule, Reason string
}

func (r refusal) String() string { return fmt.Sprintf("refused [%s] %s: %s", r.Rule, r.Key, r.Reason) }

// rule is one reason a row may not be published. None is about how well
// the model did: a model that did badly is a row, and refusing it would
// publish only the runs that flattered us.
type rule struct {
	Name   string
	Why    string
	refuse func(c candidate) string
}

// fakeProvider is the provider name the evaluation's fake runs under
// (test/modeleval/provider.Fake).
const fakeProvider = "fake"

// fakeProviderRule and dirtyTreeRule name the two rules a dry run sets
// aside, so renaming one cannot silently let a fake or an unreproducible
// row into the committed record.
const (
	fakeProviderRule = "fake-provider"
	dirtyTreeRule    = "dirty-tree"
)

// dryRunExempt reports whether a dry run sets a rule aside: the rehearsal
// exists to be read before anything is committed or paid for.
func dryRunExempt(name string) bool { return name == fakeProviderRule || name == dirtyTreeRule }

// duplicateRowRule names the refusal judge makes itself, after the rules: a
// row this fold or the record already publishes.
const duplicateRowRule = "duplicate-row"

var rules = []rule{
	{
		Name: fakeProviderRule,
		Why:  "the fake answers from the corpus's own key, so its figures are a reading of the key and not of a model",
		refuse: func(c candidate) string {
			if c.shard.Provenance.Provider != fakeProvider {
				return ""
			}
			return "the fake provider answered from the corpus key; a dry run (-dry-run) shows how this row would be published without publishing it"
		},
	},
	{
		Name: "filtered-run",
		Why:  "a run over part of the corpus would read as a run over all of it",
		refuse: func(c candidate) string {
			if len(c.shard.Provenance.Cases) == 0 {
				return ""
			}
			return fmt.Sprintf("the run put only %s (MODELEVAL_CASES)", strings.Join(c.shard.Provenance.Cases, ", "))
		},
	},
	{
		Name: "incomplete-provenance",
		Why:  "a reader comparing rows needs to know what each one measured",
		refuse: func(c candidate) string {
			p := c.shard.Provenance
			var missing []string
			for name, empty := range map[string]bool{
				"commit": p.Commit == "", "date": p.Date == "", "arcaneVersion": p.ArcaneVersion == "",
				"surface": p.Surface == "", "spec": p.Spec == "", "provider": p.Provider == "", "model": p.Model == "",
				"requestOptions": len(p.RequestOptions) == 0, "repeat": p.Repeat <= 0, "servedTools": p.ServedTools <= 0,
				"corpusDigest": p.CorpusDigest == "", "contractDigest": p.ContractDigest == "", "toolDigest": p.ToolDigest == "",
			} {
				if empty {
					missing = append(missing, name)
				}
			}
			if len(missing) == 0 {
				return ""
			}
			slices.Sort(missing)
			return "the shard does not say " + strings.Join(missing, ", ")
		},
	},
	{
		Name: dirtyTreeRule,
		Why:  "a published figure must point at a commit that exists, and a tree with uncommitted changes is not one",
		refuse: func(c candidate) string {
			if !c.shard.Provenance.Dirty {
				return ""
			}
			return fmt.Sprintf("the run was made on %s with uncommitted changes to tracked files; commit and run again", c.shard.Provenance.Commit)
		},
	},
	{
		Name: "stale-corpus",
		Why:  "a run against another corpus or other contracts is scored against a key it was not asked",
		refuse: func(c candidate) string {
			p := c.shard.Provenance
			switch {
			case p.CorpusDigest != modelcorpus.Digest():
				return fmt.Sprintf("the run's corpus digest %s is not HEAD's %s", p.CorpusDigest, modelcorpus.Digest())
			case p.ContractDigest != modelcorpus.ContractDigest():
				return fmt.Sprintf("the run's contract digest %s is not HEAD's %s", p.ContractDigest, modelcorpus.ContractDigest())
			}
			return ""
		},
	},
	{
		Name: "incomplete-run",
		Why:  "a run that stopped early (token budget, interruption) would publish the cases it happened to reach",
		refuse: func(c candidate) string {
			p := c.shard.Provenance
			if len(p.Cases) > 0 {
				return "" // filtered-run already speaks for it
			}
			counts := map[string]int{}
			for _, a := range c.shard.Attempts {
				counts[a.Case]++
			}
			var short []string
			for _, s := range modelcorpus.Stimuli() {
				if s.Surfaces.Runs(modelcorpus.Surface(p.Surface)) && counts[s.ID] < p.Repeat {
					short = append(short, s.ID)
				}
			}
			for _, a := range c.shard.Attempts {
				if a.EndedBy == modelrecord.EndedTokenBudget && !slices.Contains(short, a.Case) {
					short = append(short, a.Case)
				}
			}
			if len(short) == 0 {
				return ""
			}
			return "no complete attempt for " + strings.Join(short, ", ")
		},
	},
}

// ruleNames lists the rules for a fold's summary line.
func ruleNames() string {
	names := make([]string, 0, len(rules)+1)
	for _, r := range rules {
		names = append(names, r.Name)
	}
	return strings.Join(append(names, duplicateRowRule), ", ")
}

// candidates scores every shard into the row it would publish.
func candidates(shards []modelrecord.Shard, info modelscore.ActionInfo) []candidate {
	keys := modelcorpus.Keys()
	kinds := modelscore.Kinds()
	out := make([]candidate, 0, len(shards))
	for _, s := range shards {
		p := s.Provenance
		verdicts, _ := modelscore.ScoreShard(s, keys, kinds, info)
		r := row{
			Key: rowKey{
				Spec: p.Spec, Surface: p.Surface, CorpusDigest: p.CorpusDigest, ContractDigest: p.ContractDigest,
				ToolDigest: p.ToolDigest, Repeat: p.Repeat, Slice: p.Slice,
			},
			Provenance: provenance{
				Commit: p.Commit, Dirty: p.Dirty, Date: p.Date, ArcaneVersion: p.ArcaneVersion, Provider: p.Provider,
				Model: p.Model, RequestOptions: p.RequestOptions, ServedTools: p.ServedTools, MaxTurnTokens: p.MaxTurnTokens,
			},
			Columns: modelscore.Aggregate(verdicts),
			Cases:   caseResults(verdicts),
		}
		out = append(out, candidate{shard: s, row: r})
	}
	return out
}

// caseResults folds verdicts into per-case counts, in corpus order.
func caseResults(verdicts []modelscore.Verdict) []caseResult {
	byCase := map[string]*caseResult{}
	for _, v := range verdicts {
		c, ok := byCase[v.Case]
		if !ok {
			c = &caseResult{Case: v.Case, Kind: v.Kind}
			byCase[v.Case] = c
		}
		c.count(v)
	}
	var out []caseResult
	for _, id := range modelcorpus.IDs() {
		if c, ok := byCase[id]; ok {
			out = append(out, *c)
		}
	}
	return out
}

// count adds one verdict: an excluded attempt apart, any other as an
// attempt, passed or failed, with up to three distinct notes on how it
// failed.
func (c *caseResult) count(v modelscore.Verdict) {
	if v.Excluded != "" {
		c.Excluded++
		return
	}
	c.Attempts++
	if v.Pass {
		c.Passes++
		return
	}
	for _, n := range v.Notes {
		if !slices.Contains(c.Notes, n) && len(c.Notes) < 3 {
			c.Notes = append(c.Notes, n)
		}
	}
}

// judge applies the rules to the candidates. claimed holds the keys the
// record already publishes; replace lets a candidate take one over.
func judge(cands []candidate, claimed map[string]bool, replace, dryRun bool) (rows []row, refusals []refusal) {
	seen := map[string]bool{}
	for _, c := range cands {
		name := c.row.Key.String()
		refused := false
		for _, r := range rules {
			if dryRun && dryRunExempt(r.Name) {
				continue
			}
			if reason := r.refuse(c); reason != "" {
				refusals = append(refusals, refusal{Key: name, Rule: r.Name, Reason: reason})
				refused = true
				break
			}
		}
		if refused {
			continue
		}
		switch {
		case seen[name]:
			refusals = append(refusals, refusal{Key: name, Rule: duplicateRowRule, Reason: "two shards of this fold publish the same row"})
			continue
		case claimed[name] && !replace:
			refusals = append(refusals, refusal{Key: name, Rule: duplicateRowRule, Reason: "the record already publishes this row; pass -replace to replace it with this run"})
			continue
		}
		seen[name] = true
		rows = append(rows, c.row)
	}
	return rows, refusals
}

// merge adds rows to the document, replacing a row of the same key.
func merge(d *document, rows []row) (replaced []string) {
	for _, r := range rows {
		i := slices.IndexFunc(d.Rows, func(x row) bool { return x.Key.String() == r.Key.String() })
		if i >= 0 {
			d.Rows[i] = r
			replaced = append(replaced, r.Key.String())
			continue
		}
		d.Rows = append(d.Rows, r)
	}
	return replaced
}

// review is what -check finds wrong with a committed record: a row a fold
// would have refused for what it is, or a row published twice. A corpus
// that moved on since a row was measured is a note, not a finding: the row
// still says truthfully what it measured, against the digest it names.
func review(d document) (findings, notes []string) {
	seen := map[string]bool{}
	for _, r := range d.Rows {
		name := r.Key.String()
		if seen[name] {
			findings = append(findings, "the record publishes "+name+" twice")
		}
		seen[name] = true
		if r.Provenance.Provider == fakeProvider {
			findings = append(findings, "the record publishes a fake-provider row: "+name)
		}
		if r.Provenance.Dirty {
			findings = append(findings, "the record publishes a row measured on a tree with uncommitted changes: "+name)
		}
		if r.Provenance.Commit == "" || r.Provenance.Date == "" || r.Provenance.ArcaneVersion == "" || r.Provenance.Model == "" {
			findings = append(findings, "the record publishes a row with incomplete provenance: "+name)
		}
		if r.Key.CorpusDigest != modelcorpus.Digest() {
			notes = append(notes, name+" was measured against another corpus; re-run it to measure the corpus at HEAD")
		}
	}
	return findings, notes
}
