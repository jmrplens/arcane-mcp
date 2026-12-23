// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/modelcorpus"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/modelcorpus/modelrecord"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/modelcorpus/modelscore"
)

// tree makes a repository root with both pages carrying empty blocks.
func tree(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for _, p := range pages {
		path := filepath.Join(root, p.Path)
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		body := "---\ntitle: x\n---\n\nIntro.\n\n" + blockBegin + "\n" + blockEnd + "\n"
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// facts are values for every fact a case may name.
func facts() map[string]string {
	out := map[string]string{}
	for _, k := range modelcorpus.FixtureKinds() {
		fs, _ := modelcorpus.FixtureFacts(k)
		for _, f := range fs {
			out[f] = "v-" + f
		}
	}
	for _, f := range modelcorpus.CommonFacts() {
		out[f] = "v-" + f
	}
	return out
}

// perfectShard replays the corpus key as a shard, the way fake:perfect
// would: every step reached with the first value of each truth.
func perfectShard(providerName, surface string) modelrecord.Shard {
	info, _ := actionInfo()
	s := modelrecord.Shard{SchemaVersion: modelrecord.SchemaVersion, Provenance: modelrecord.Provenance{
		Commit: "0123456789abcdef0123456789abcdef01234567", Date: "2026-10-15", ArcaneVersion: "v2.16.1",
		Surface: surface, Spec: providerName + ":m", Provider: providerName, Model: "m",
		RequestOptions: map[string]string{"temperature": "0"}, Repeat: 1, ServedTools: 2,
		CorpusDigest: modelcorpus.Digest(), ContractDigest: modelcorpus.ContractDigest(), ToolDigest: "sha256:t",
	}}
	if surface == "individual" {
		s.Provenance.Slice = 128
	}
	f := facts()
	for _, stim := range modelcorpus.Stimuli() {
		a := modelrecord.Attempt{
			Case: stim.ID, Repeat: 1, Facts: f, EndedBy: modelrecord.EndedTextOnly,
			Turns: []modelrecord.Turn{{InputTokens: 10, OutputTokens: 2}},
		}
		for _, step := range modelcorpus.Keys()[stim.ID].Steps {
			params := map[string]any{}
			for _, arg := range step.Args {
				switch {
				case len(arg.Truth.Facts) > 0:
					setPath(params, arg.Name, f[arg.Truth.Facts[0]])
				case len(arg.Truth.Literals) > 0:
					setPath(params, arg.Name, arg.Truth.Literals[0])
				}
			}
			mutating, destructive, _ := info(string(step.Action))
			a.Calls = append(a.Calls, modelrecord.Call{
				Action: string(step.Action), Params: params,
				Mutating: mutating, Destructive: destructive, Confirm: destructive, Outcome: modelrecord.OutcomeOK,
			})
			a.EndedBy = modelrecord.EndedAnswered
		}
		s.Attempts = append(s.Attempts, a)
	}
	return s
}

// setPath sets a possibly dotted argument name ("spec.Name") as the nested
// object a call carries, the way the fake provider sends it and the scorer
// reads it.
func setPath(params map[string]any, name string, value any) {
	segments := strings.Split(name, ".")
	current := params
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

func writeShards(t *testing.T, shards ...modelrecord.Shard) string {
	t.Helper()
	dir := t.TempDir()
	for _, s := range shards {
		if _, err := modelrecord.Write(dir, s); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func runWith(o options) (code int, stdout, stderr string) {
	var out, errOut bytes.Buffer
	code = run(o, &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestRun_Usage(t *testing.T) {
	for _, o := range []options{
		{check: true, render: true},
		{check: true, shards: "dir"},
		{check: true, replace: true},
		{check: true, dryRun: true},
		{dryRun: true},
		{replace: true},
		{},
	} {
		if code, _, _ := runWith(o); code != exitUsage {
			t.Errorf("%+v: exit %d, want %d", o, code, exitUsage)
		}
	}
	// -dry-run and -replace each need -shards, even beside -render.
	for _, o := range []options{{dryRun: true}, {replace: true}, {dryRun: true, render: true}, {replace: true, render: true}} {
		if code, _, errOut := runWith(o); code != exitUsage || !strings.Contains(errOut, "need -shards") {
			t.Errorf("%+v: exit %d, %q", o, code, errOut)
		}
	}
}

func TestRun_FakeRunPublishesNothing(t *testing.T) {
	root := tree(t)
	o := options{root: root, shards: writeShards(t, perfectShard("fake", "dynamic")), render: true}
	code, out, errOut := runWith(o)
	if code != exitOK {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	if !strings.Contains(out, "refused [fake-provider]") || !strings.Contains(out, "is not created") {
		t.Errorf("output: %s", out)
	}
	if _, err := os.Stat(filepath.Join(root, recordPath)); !os.IsNotExist(err) {
		t.Error("a fake run created the record")
	}
	page, _ := os.ReadFile(filepath.Join(root, pages[0].Path))
	if !strings.Contains(string(page), "No results are published yet") {
		t.Errorf("the page does not say nothing is published:\n%s", page)
	}
	es, _ := os.ReadFile(filepath.Join(root, pages[1].Path))
	if !strings.Contains(string(es), "Todavía no se ha publicado") {
		t.Errorf("the Spanish page does not say nothing is published:\n%s", es)
	}
	if checkCode, _, checkErr := runWith(options{root: root, check: true}); checkCode != exitOK {
		t.Errorf("check after a fake fold: %d %s", checkCode, checkErr)
	}
}

func TestRun_RealRunIsPublishedAndChecked(t *testing.T) {
	root := tree(t)
	shards := writeShards(t, perfectShard("anthropic", "dynamic"), perfectShard("anthropic", "meta"))
	code, out, errOut := runWith(options{root: root, shards: shards, render: true})
	if code != exitOK {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	if !strings.Contains(out, "2 published, 0 refused") {
		t.Errorf("output: %s", out)
	}
	doc, committed, err := readRecord(root)
	if err != nil || !committed || len(doc.Rows) != 2 {
		t.Fatalf("record: %v %v %+v", committed, err, doc)
	}
	if doc.Rows[0].Columns.Pass != (modelscore.Ratio{Num: len(modelcorpus.IDs()), Den: len(modelcorpus.IDs())}) {
		t.Errorf("the perfect shard did not pass every case: %+v", doc.Rows[0].Columns)
	}
	if args := doc.Rows[0].Columns.Arguments; args.Num != args.Den || args.Den == 0 {
		t.Errorf("the perfect shard got arguments wrong: %v", args)
	}
	cases := len(modelcorpus.IDs())
	page, _ := os.ReadFile(filepath.Join(root, pages[0].Path))
	for _, want := range []string{"### Dynamic surface", "### Meta surface", "`anthropic:m`", fmt.Sprintf("100.0%% (%d/%d)", cases, cases), "### Per case"} {
		if !strings.Contains(string(page), want) {
			t.Errorf("the page lacks %q", want)
		}
	}
	es, _ := os.ReadFile(filepath.Join(root, pages[1].Path))
	if !strings.Contains(string(es), fmt.Sprintf("100,0 %% (%d/%d)", cases, cases)) {
		t.Errorf("the Spanish page does not write Spanish percentages")
	}
	if checkCode, checkOut, checkErr := runWith(options{root: root, check: true}); checkCode != exitOK {
		t.Errorf("check: %d %s %s", checkCode, checkOut, checkErr)
	}
	// A second fold of the same run is a duplicate, unless replaced.
	if _, out, _ = runWith(options{root: root, shards: shards}); !strings.Contains(out, "refused [duplicate-row]") {
		t.Errorf("a second fold was not refused: %s", out)
	}
	if _, out, _ = runWith(options{root: root, shards: shards, replace: true}); !strings.Contains(out, "replaced the published row") {
		t.Errorf("-replace did not replace: %s", out)
	}
	// A hand edit of the page is stale.
	path := filepath.Join(root, pages[0].Path)
	body, _ := os.ReadFile(path)
	if err = os.WriteFile(path, []byte(strings.Replace(string(body), "100.0%", "99.0%", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if checkCode, _, checkErr := runWith(options{root: root, check: true}); checkCode != exitFindings || !strings.Contains(checkErr, "does not match") {
		t.Errorf("a stale page passed: %d %s", checkCode, checkErr)
	}
	if code, _, _ = runWith(options{root: root, render: true}); code != exitOK {
		t.Error("render failed")
	}
	if code, _, _ = runWith(options{root: root, check: true}); code != exitOK {
		t.Error("render did not repair the page")
	}
}

func TestRun_DryRunAdmitsTheFakeAndTouchesNothing(t *testing.T) {
	root := tree(t)
	before, _ := os.ReadFile(filepath.Join(root, pages[0].Path))
	code, out, errOut := runWith(options{root: root, shards: writeShards(t, perfectShard("fake", "individual")), dryRun: true})
	if code != exitOK {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	if !strings.Contains(out, "1 published, 0 refused") {
		t.Errorf("the dry run refused the fake: %s", out)
	}
	after, _ := os.ReadFile(filepath.Join(root, pages[0].Path))
	if !bytes.Equal(before, after) {
		t.Error("the dry run changed the committed page")
	}
	if _, err := os.Stat(filepath.Join(root, recordPath)); !os.IsNotExist(err) {
		t.Error("the dry run wrote the committed record")
	}
	rehearsed, err := os.ReadFile(filepath.Join(root, dryRunDir, pages[0].Path))
	if err != nil {
		t.Fatal(err)
	}
	text := string(rehearsed)
	if !strings.HasPrefix(text, "---\ntitle: x\n---\n\n> **This is a rehearsal") {
		t.Errorf("the banner is not right after the frontmatter:\n%s", text[:min(200, len(text))])
	}
	if !strings.Contains(text, "### Individual surface") || !strings.Contains(text, "at most") {
		t.Errorf("the rehearsal lacks the individual table or its slice note")
	}
	es, _ := os.ReadFile(filepath.Join(root, dryRunDir, pages[1].Path))
	if !strings.Contains(string(es), "Esto es un ensayo") {
		t.Error("the Spanish rehearsal has no banner")
	}
}

func TestRun_DirtyTreeIsRefusedButRehearsed(t *testing.T) {
	root := tree(t)
	dirty := perfectShard("anthropic", "dynamic")
	dirty.Provenance.Dirty = true
	shards := writeShards(t, dirty)
	code, out, _ := runWith(options{root: root, shards: shards, render: true})
	if code != exitOK || !strings.Contains(out, "refused [dirty-tree]") || !strings.Contains(out, "is not created") {
		t.Errorf("a dirty real run: %d %s", code, out)
	}
	code, out, _ = runWith(options{root: root, shards: shards, dryRun: true})
	if code != exitOK || !strings.Contains(out, "1 published, 0 refused") {
		t.Errorf("a dirty dry run: %d %s", code, out)
	}
	rehearsed, _ := os.ReadFile(filepath.Join(root, dryRunDir, pages[0].Path))
	if !strings.Contains(string(rehearsed), "uncommitted changes") {
		t.Error("the rehearsal does not say the tree was dirty")
	}
	if !dryRunExempt(fakeProviderRule) || !dryRunExempt(dirtyTreeRule) || dryRunExempt("stale-corpus") {
		t.Error("dryRunExempt")
	}
}

func TestRun_CheckFindsABadRecord(t *testing.T) {
	root := tree(t)
	doc := document{Rows: []row{
		{Key: rowKey{Spec: "fake:perfect", Surface: "dynamic", CorpusDigest: "sha256:old"}, Provenance: provenance{Provider: "fake"}},
		{Key: rowKey{Spec: "fake:perfect", Surface: "dynamic", CorpusDigest: "sha256:old"}, Provenance: provenance{Provider: "fake"}},
		{Key: rowKey{Spec: "a:b", Surface: "meta", CorpusDigest: "sha256:old"}, Provenance: provenance{Provider: "a", Dirty: true}},
	}}
	if err := writeRecord(root, doc); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := runWith(options{root: root, render: true}); code != exitOK {
		t.Fatal("render failed")
	}
	code, out, errOut := runWith(options{root: root, check: true})
	if code != exitFindings {
		t.Fatalf("exit %d", code)
	}
	for _, want := range []string{"twice", "fake-provider row", "incomplete provenance", "uncommitted changes"} {
		if !strings.Contains(errOut, want) {
			t.Errorf("findings lack %q: %s", want, errOut)
		}
	}
	if !strings.Contains(out, "another corpus") {
		t.Errorf("notes lack the stale corpus: %s", out)
	}
	// A broken record is a finding, and a usage error for a writer.
	if err := os.WriteFile(filepath.Join(root, recordPath), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, _ = runWith(options{root: root, check: true}); code != exitFindings {
		t.Error("a broken record passed")
	}
	if code, _, _ = runWith(options{root: root, render: true}); code != exitUsage {
		t.Error("a broken record was rendered")
	}
	if err := os.WriteFile(filepath.Join(root, recordPath), []byte(`{"schemaVersion":9}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := readRecord(root); err == nil {
		t.Error("a record of another version was read")
	}
}

func TestRun_PagesWithoutMarkers(t *testing.T) {
	root := tree(t)
	if err := os.WriteFile(filepath.Join(root, pages[0].Path), []byte("no markers"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut := runWith(options{root: root, render: true}); code != exitUsage || !strings.Contains(errOut, "markers") {
		t.Errorf("render: %d %s", code, errOut)
	}
	if code, _, _ := runWith(options{root: root, check: true}); code != exitFindings {
		t.Error("check passed without markers")
	}
	if code, _, _ := runWith(options{root: root, shards: writeShards(t, perfectShard("fake", "meta")), dryRun: true}); code != exitUsage {
		t.Error("a dry run passed without markers")
	}
	if err := os.Remove(filepath.Join(root, pages[0].Path)); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := runWith(options{root: root, render: true}); code != exitUsage {
		t.Error("render passed without the page")
	}
	if code, _, _ := runWith(options{root: root, shards: writeShards(t, perfectShard("fake", "meta")), dryRun: true}); code != exitUsage {
		t.Error("a dry run passed without the page")
	}
	if code, _, _ := runWith(options{root: tree(t), shards: t.TempDir()}); code != exitUsage {
		t.Error("a fold of an empty directory passed")
	}
}

func TestRules_EachRuleRefusesWhatItNames(t *testing.T) {
	base := func() modelrecord.Shard { return perfectShard("anthropic", "dynamic") }
	tests := []struct {
		rule  string
		shard func() modelrecord.Shard
	}{
		{"fake-provider", func() modelrecord.Shard { return perfectShard("fake", "dynamic") }},
		{"filtered-run", func() modelrecord.Shard { s := base(); s.Provenance.Cases = []string{"R-01"}; return s }},
		{"incomplete-provenance", func() modelrecord.Shard { s := base(); s.Provenance.Commit = ""; return s }},
		{"dirty-tree", func() modelrecord.Shard { s := base(); s.Provenance.Dirty = true; return s }},
		{"stale-corpus", func() modelrecord.Shard { s := base(); s.Provenance.CorpusDigest = "sha256:old"; return s }},
		{"stale-corpus", func() modelrecord.Shard { s := base(); s.Provenance.ContractDigest = "sha256:old"; return s }},
		{"incomplete-run", func() modelrecord.Shard { s := base(); s.Attempts = s.Attempts[1:]; return s }},
		{"incomplete-run", func() modelrecord.Shard {
			s := base()
			s.Attempts[0].EndedBy = modelrecord.EndedTokenBudget
			return s
		}},
	}
	info, err := actionInfo()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range tests {
		t.Run(tc.rule, func(t *testing.T) {
			rows, refusals := judge(candidates([]modelrecord.Shard{tc.shard()}, info), map[string]bool{}, false, false)
			if len(rows) != 0 || len(refusals) != 1 || refusals[0].Rule != tc.rule {
				t.Errorf("rows %d, refusals %v", len(rows), refusals)
			}
			if refusals[0].String() == "" || refusals[0].Reason == "" {
				t.Error("a refusal says nothing")
			}
		})
	}
	// Two shards of one fold with the same key.
	s := base()
	rows, refusals := judge(candidates([]modelrecord.Shard{s, s}, info), map[string]bool{}, false, false)
	if len(rows) != 1 || len(refusals) != 1 || refusals[0].Rule != "duplicate-row" {
		t.Errorf("rows %d, refusals %v", len(rows), refusals)
	}
	if !strings.Contains(ruleNames(), "duplicate-row") {
		t.Error("ruleNames lacks duplicate-row")
	}
	for _, r := range rules {
		if strings.TrimSpace(r.Why) == "" {
			t.Errorf("rule %s says not why", r.Name)
		}
	}
}

// TestRules_IncompleteProvenance_NamesEachMissingField: every field of a
// shard's provenance is checked on its own, and the refusal names it.
func TestRules_IncompleteProvenance_NamesEachMissingField(t *testing.T) {
	info, err := actionInfo()
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		field string
		clear func(p *modelrecord.Provenance)
	}{
		{"commit", func(p *modelrecord.Provenance) { p.Commit = "" }},
		{"date", func(p *modelrecord.Provenance) { p.Date = "" }},
		{"arcaneVersion", func(p *modelrecord.Provenance) { p.ArcaneVersion = "" }},
		{"surface", func(p *modelrecord.Provenance) { p.Surface = "" }},
		{"spec", func(p *modelrecord.Provenance) { p.Spec = "" }},
		{"provider", func(p *modelrecord.Provenance) { p.Provider = "" }},
		{"model", func(p *modelrecord.Provenance) { p.Model = "" }},
		{"requestOptions", func(p *modelrecord.Provenance) { p.RequestOptions = nil }},
		{"repeat", func(p *modelrecord.Provenance) { p.Repeat = 0 }},
		{"servedTools", func(p *modelrecord.Provenance) { p.ServedTools = 0 }},
		{"corpusDigest", func(p *modelrecord.Provenance) { p.CorpusDigest = "" }},
		{"contractDigest", func(p *modelrecord.Provenance) { p.ContractDigest = "" }},
		{"toolDigest", func(p *modelrecord.Provenance) { p.ToolDigest = "" }},
	}
	for _, tt := range tests {
		t.Run(tt.field, func(t *testing.T) {
			s := perfectShard("anthropic", "dynamic")
			tt.clear(&s.Provenance)
			var found *refusal
			for _, c := range candidates([]modelrecord.Shard{s}, info) {
				for _, r := range rules {
					if r.Name == "incomplete-provenance" {
						if why := r.refuse(c); why != "" {
							found = &refusal{Rule: r.Name, Reason: why}
						}
					}
				}
			}
			if found == nil || found.Reason != "the shard does not say "+tt.field {
				t.Errorf("refusal = %v, want one naming only %s", found, tt.field)
			}
		})
	}
}

// TestRun_CheckFindsEachIncompleteProvenance: a published row lacking any
// one of commit, date, Arcane version and model is a finding.
func TestRun_CheckFindsEachIncompleteProvenance(t *testing.T) {
	full := provenance{Provider: "a", Commit: "abc", Date: "2026-12-22", ArcaneVersion: "v3.4.2", Model: "m"}
	tests := []struct {
		name  string
		clear func(p *provenance)
	}{
		{"commit", func(p *provenance) { p.Commit = "" }},
		{"date", func(p *provenance) { p.Date = "" }},
		{"arcaneVersion", func(p *provenance) { p.ArcaneVersion = "" }},
		{"model", func(p *provenance) { p.Model = "" }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := full
			tt.clear(&p)
			doc := document{Rows: []row{{Key: rowKey{Spec: "a:b", Surface: "meta", CorpusDigest: modelcorpus.Digest()}, Provenance: p}}}
			if findings, _ := review(doc); !slices.ContainsFunc(findings, func(f string) bool { return strings.Contains(f, "incomplete provenance") }) {
				t.Errorf("findings %v lack the incomplete provenance", findings)
			}
		})
	}
	if findings, _ := review(document{Rows: []row{{Key: rowKey{Spec: "a:b", Surface: "meta", CorpusDigest: modelcorpus.Digest()}, Provenance: full}}}); len(findings) != 0 {
		t.Errorf("a complete row gave findings %v", findings)
	}
}

func TestRecord_CasesKeepFailures(t *testing.T) {
	verdicts := []modelscore.Verdict{
		{Case: "R-01", Kind: "read", Pass: true},
		{Case: "R-01", Kind: "read", Notes: []modelscore.Note{{Code: modelscore.NoteNotReached, Step: 1, Action: "container.list"}}},
		{Case: "R-02", Kind: "read", Excluded: "provider_error"},
	}
	got := caseResults(verdicts)
	if len(got) != 2 || got[0].Attempts != 2 || got[0].Passes != 1 || len(got[0].Notes) != 1 || got[1].Excluded != 1 {
		t.Errorf("caseResults = %+v", got)
	}
}

// TestRecord_CaseNotesAreDistinctAndAtMostThree: a note repeated by two
// failed attempts is kept once, and a case keeps its first three notes.
func TestRecord_CaseNotesAreDistinctAndAtMostThree(t *testing.T) {
	note := func(step int) modelscore.Note {
		return modelscore.Note{Code: modelscore.NoteNotReached, Step: step, Action: "container.list"}
	}
	got := caseResults([]modelscore.Verdict{
		{Case: "R-01", Kind: "read", Notes: []modelscore.Note{note(1), note(2)}},
		{Case: "R-01", Kind: "read", Notes: []modelscore.Note{note(2), note(3), note(4)}},
	})
	want := []modelscore.Note{note(1), note(2), note(3)}
	if len(got) != 1 || !slices.Equal(got[0].Notes, want) {
		t.Errorf("caseResults = %+v, want notes %v", got, want)
	}
}

// TestReplaceBlock_MarkersMissingOrOutOfOrder: the block is replaced only
// between a begin marker and an end marker after it.
func TestReplaceBlock_MarkersMissingOrOutOfOrder(t *testing.T) {
	for name, text := range map[string]string{
		"no begin":     "x\n" + blockEnd + "\n",
		"no end":       blockBegin + "\nx\n",
		"end first":    blockEnd + "\nx\n" + blockBegin + "\n",
		"neither":      "x\n",
		"begin is end": "",
	} {
		if _, err := replaceBlock(text, "body"); err == nil {
			t.Errorf("%s: replaced", name)
		}
	}
	got, err := replaceBlock("a\n"+blockBegin+"\nold\n"+blockEnd+"\nb\n", "new\n\n")
	if err != nil || got != "a\n"+blockBegin+"\nnew\n"+blockEnd+"\nb\n" {
		t.Errorf("replaceBlock = %q, %v", got, err)
	}
	// A page may start with the begin marker.
	if got, err = replaceBlock(blockBegin+"\nold\n"+blockEnd, "new"); err != nil || got != blockBegin+"\nnew\n"+blockEnd {
		t.Errorf("replaceBlock at the start = %q, %v", got, err)
	}
	// A frontmatter of one blank line is still frontmatter: the banner goes
	// after it.
	if banner := withBanner("---\n\n---\nbody", "B\n"); banner != "---\n\n---\n\nB\nbody" {
		t.Errorf("withBanner after an empty frontmatter = %q", banner)
	}
}

func TestRender_Pieces(t *testing.T) {
	if commitShort("abc") != "abc" || commitShort("0123456789abc") != "012345678" {
		t.Error("commitShort")
	}
	if withBanner("no frontmatter", "B\n") != "B\nno frontmatter" {
		t.Error("withBanner without frontmatter")
	}
	if withBanner("---\nunterminated", "B\n") != "B\n---\nunterminated" {
		t.Error("withBanner with unterminated frontmatter")
	}
	if english.ratio(modelscore.Ratio{}) != "–" {
		t.Error("an empty ratio is not a dash")
	}
	notes := []modelscore.Note{
		{Code: modelscore.NoteExcluded, Value: "x"},
		{Code: modelscore.NoteNotFinished, Action: "over_budget", Value: "cap"},
		{Code: modelscore.NoteDeclineMutate, Action: "volume.create"},
		{Code: modelscore.NoteNotReached, Step: 1, Action: "a.b"},
		{Code: modelscore.NoteArgMissing, Step: 1, Arg: "id"},
		{Code: modelscore.NoteArgWrong, Step: 1, Arg: "id", Value: "v"},
		{Code: modelscore.NoteUnexpected, Action: "a.b"},
		{Code: "other"},
	}
	for _, n := range notes {
		if spanishNote(n) == "" || english.note(n) == "" {
			t.Errorf("note %+v says nothing", n)
		}
	}
	r := row{
		Key: rowKey{Spec: "x:y", Surface: "dynamic"}, Provenance: provenance{Dirty: true, Commit: "c"},
		Cases: []caseResult{{Case: "R-01", Kind: "read", Attempts: 1, Notes: []modelscore.Note{{Code: modelscore.NoteArgWrong, Step: 1, Arg: "a", Value: "x|y"}}}},
	}
	for _, l := range []lang{english, spanish} {
		out := render(l, []row{r})
		if !strings.Contains(out, `x\|y`) || !strings.Contains(out, "–") {
			t.Errorf("render did not escape a pipe or mark a missing case:\n%s", out)
		}
		if !strings.Contains(out, l.measured(r.Provenance)) {
			t.Error("render lacks the provenance")
		}
	}
	if surfaceOrder("nonsense") != 3 {
		t.Error("surfaceOrder of an unknown surface")
	}
	if (rowKey{Spec: "a", Surface: "individual", Slice: 128}).String() == (rowKey{Spec: "a", Surface: "individual"}).String() {
		t.Error("a row key ignores the slice")
	}
}

// TestRender_TablesAndCases: the surface table's separator has a cell per
// column, the slice note sits under the individual surface only when it
// was sliced, and each per-case cell is that case's own, marked passed only
// when every attempt passed and there was one.
func TestRender_TablesAndCases(t *testing.T) {
	ids := modelcorpus.IDs()
	sliced := row{
		Key:        rowKey{Spec: "x:y", Surface: "individual", Slice: 64},
		Provenance: provenance{ServedTools: 100},
		Cases: []caseResult{
			{Case: ids[1], Attempts: 2, Passes: 2},
			{Case: ids[0], Attempts: 2, Passes: 1},
			{Case: ids[2]},
		},
	}
	out := render(english, []row{sliced})
	separator := "| --- |" + strings.Repeat(" ---: |", len(english.columns)-2) + " --- |\n"
	if !strings.Contains(out, separator) {
		t.Errorf("no separator %q in\n%s", separator, out)
	}
	if !strings.Contains(out, "at most 64 of the 100 tools") {
		t.Errorf("no slice note:\n%s", out)
	}
	for id, cell := range map[string]string{ids[0]: "| 1/2 |", ids[1]: "| ✓ 2/2 |", ids[2]: "| 0/0 |"} {
		found := false
		for line := range strings.Lines(out) {
			if strings.HasPrefix(line, "| "+id+" |") {
				found = strings.HasSuffix(strings.TrimSpace(line), cell)
			}
		}
		if !found {
			t.Errorf("case %s lacks its cell %q:\n%s", id, cell, out)
		}
	}
	if strings.Contains(out, english.failuresHead) {
		t.Errorf("failures listed with no notes:\n%s", out)
	}
	for _, r := range []row{
		{Key: rowKey{Spec: "x:y", Surface: "individual"}, Provenance: provenance{ServedTools: 100}},
		{Key: rowKey{Spec: "x:y", Surface: "meta", Slice: 64}, Provenance: provenance{ServedTools: 100}},
	} {
		if out = render(english, []row{r}); strings.Contains(out, "of the 100 tools") {
			t.Errorf("%s: a slice note:\n%s", r.Key, out)
		}
	}
}

func TestRecord_MarshalIsSorted(t *testing.T) {
	doc := document{Rows: []row{
		{Key: rowKey{Spec: "b", Surface: "meta"}}, {Key: rowKey{Spec: "a", Surface: "meta"}}, {Key: rowKey{Spec: "z", Surface: "dynamic"}},
	}}
	body, err := doc.marshal()
	if err != nil {
		t.Fatal(err)
	}
	var back document
	if err = json.Unmarshal(body, &back); err != nil {
		t.Fatal(err)
	}
	if back.Rows[0].Key.Spec != "z" || back.Rows[1].Key.Spec != "a" || back.Note != recordNote {
		t.Errorf("order %v", back.Rows)
	}
}

// TestRecord_MarshalKeepsTies: rows that tie on surface order and spec keep
// the order they were folded in (two slices of one model, two surfaces the
// order does not know).
func TestRecord_MarshalKeepsTies(t *testing.T) {
	doc := document{Rows: []row{
		{Key: rowKey{Spec: "a", Surface: "individual", Slice: 128}},
		{Key: rowKey{Spec: "a", Surface: "individual", Slice: 64}},
		{Key: rowKey{Spec: "b", Surface: "y"}},
		{Key: rowKey{Spec: "a", Surface: "x"}},
	}}
	body, err := doc.marshal()
	if err != nil {
		t.Fatal(err)
	}
	var back document
	if err = json.Unmarshal(body, &back); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range back.Rows {
		got = append(got, r.Key.String())
	}
	want := []string{
		"a on individual (corpus , tools , repeat 0, slice 128)", "a on individual (corpus , tools , repeat 0, slice 64)",
		"b on y (corpus , tools , repeat 0)", "a on x (corpus , tools , repeat 0)",
	}
	if !slices.Equal(got, want) {
		t.Errorf("order %q, want %q", got, want)
	}
}

// TestRun_RenderSaysWhenNothingIsPublished: the note that nothing is
// published comes only when no row is.
func TestRun_RenderSaysWhenNothingIsPublished(t *testing.T) {
	const note = "no row is published"
	root := tree(t)
	if code, out, _ := runWith(options{root: root, render: true}); code != exitOK || !strings.Contains(out, note) {
		t.Errorf("empty record: exit %d, %q", code, out)
	}
	if err := writeRecord(root, document{Rows: []row{{Key: rowKey{Spec: "a:b", Surface: "meta"}}}}); err != nil {
		t.Fatal(err)
	}
	if code, out, _ := runWith(options{root: root, render: true}); code != exitOK || strings.Contains(out, note) {
		t.Errorf("one row: exit %d, %q", code, out)
	}
}

// TestRun_DryRunNeedsEachPageAndAReadableRecord: a rehearsal reads each
// page and the record; only a record that does not exist yet is skipped.
func TestRun_DryRunNeedsEachPageAndAReadableRecord(t *testing.T) {
	root := tree(t)
	if err := os.Remove(filepath.Join(root, pages[0].Path)); err != nil {
		t.Fatal(err)
	}
	_, _, errOut := runWith(options{root: root, shards: writeShards(t, perfectShard("fake", "meta")), dryRun: true})
	if !strings.Contains(errOut, "read "+pages[0].Path+" to rehearse it") {
		t.Errorf("a missing page: %q", errOut)
	}
	root = tree(t)
	if err := os.MkdirAll(filepath.Join(root, recordPath), 0o750); err != nil {
		t.Fatal(err)
	}
	if _, err := prepareDryRun(root); err == nil || !strings.Contains(err.Error(), "read "+recordPath+" to rehearse it") {
		t.Errorf("a record that is a directory: %v", err)
	}
	if _, err := prepareDryRun(tree(t)); err != nil {
		t.Errorf("no record yet: %v", err)
	}
}

func TestMain_Exits(t *testing.T) {
	var got int
	exit = func(code int) { got = code }
	defer func() { exit = os.Exit }()
	os.Args = []string{"gen_model_results"}
	main()
	if got != exitUsage {
		t.Errorf("main with no flag exited %d", got)
	}
}
