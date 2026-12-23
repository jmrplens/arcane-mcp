// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package modeleval

import (
	"context"
	"fmt"
	"io"
	"os/exec"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/surfacecall"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/modelcorpus"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/modelcorpus/modelrecord"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/modelcorpus/modelscore"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
	"github.com/jmrplens/arcane-mcp/v3/internal/version"
	"github.com/jmrplens/arcane-mcp/v3/test/modeleval/provider"
)

// attemptTimeout bounds one attempt, fixtures and teardown included.
const attemptTimeout = 10 * time.Minute

// runner is one run: the configuration, the catalog, the Arcane behind the
// server, and where the shards go.
type runner struct {
	cfg     runConfig
	target  target
	cat     *actioncatalog.Catalog
	deps    *toolutil.Deps
	harness executor
	budget  *tokenBudget
	log     io.Writer
	root    string
	read    func(string) string
}

// newRunner connects to the target and prepares the fixture executor, which
// is its own in-process server on the dynamic surface: the harness builds
// fixtures through the catalog, and never through the session a model uses.
func newRunner(ctx context.Context, cfg runConfig, read func(string) string, root string, log io.Writer) (*runner, func(), error) {
	t, err := loadTarget(cfg.Target)
	if err != nil {
		return nil, nil, err
	}
	cat, err := tools.BuildCatalog(actioncatalog.Options{})
	if err != nil {
		return nil, nil, err
	}
	client, err := arcane.New(arcane.Options{
		BaseURL: t.BaseURL, Username: t.Username, Password: t.Password,
		Timeout: 5 * time.Minute, UserAgent: "arcane-mcp-modeleval/" + version.Version,
	})
	if err != nil {
		return nil, nil, err
	}
	deps := &toolutil.Deps{Client: client, EnvironmentID: t.EnvironmentID, MaxDownloadBytes: 4 << 20}
	fixtures, err := surfacecall.Connect(ctx, "dynamic", cat, deps, toolutil.Policy{})
	if err != nil {
		return nil, nil, err
	}
	execute := func(ctx context.Context, id string, params map[string]any, confirm bool) (map[string]any, bool, string, error) {
		res, callErr := fixtures.Call(ctx, id, params, confirm)
		if callErr != nil {
			return nil, false, "", callErr
		}
		return res.Data, res.IsError, res.Text, nil
	}
	r := &runner{
		cfg: cfg, target: t, cat: cat, deps: deps, harness: execute,
		budget: &tokenBudget{limit: cfg.TokenBudget}, log: log, root: root, read: read,
	}
	return r, func() { _ = fixtures.Close() }, nil
}

// actionInfo is the catalog as the scorer reads it.
func (r *runner) actionInfo(action string) (mutating, destructive, known bool) {
	s, ok := r.cat.Lookup(action)
	if !ok {
		return false, false, false
	}
	return s.Mutating, s.Destructive, true
}

// selected returns the stimuli this run puts, in corpus order.
func (r *runner) selected() []modelcorpus.Stimulus {
	var out []modelcorpus.Stimulus
	for _, s := range modelcorpus.Stimuli() {
		if len(r.cfg.Cases) == 0 || slices.Contains(r.cfg.Cases, s.ID) {
			out = append(out, s)
		}
	}
	return out
}

// runShard puts every selected case to one model on one surface and writes
// the shard.
func (r *runner) runShard(ctx context.Context, spec provider.Spec, surface string) (modelrecord.Shard, string, error) {
	key, base := credentials(r.read, spec)
	adapter, err := provider.New(provider.Config{Spec: spec, APIKey: key, BaseURL: base})
	if err != nil {
		return modelrecord.Shard{}, "", err
	}
	sess, err := openSession(ctx, surface, r.cat, r.deps)
	if err != nil {
		return modelrecord.Shard{}, "", err
	}
	defer sess.close()
	contract, _ := modelcorpus.Contract(modelcorpus.Surface(surface))
	commit, dirty := gitState(ctx, r.root)
	shard := modelrecord.Shard{Provenance: modelrecord.Provenance{
		Commit: commit, Dirty: dirty, Date: time.Now().UTC().Format(time.DateOnly),
		ArcaneVersion: r.target.ArcaneVersion, Surface: surface,
		Spec: spec.Raw, Provider: spec.Provider, Model: spec.Model, RequestOptions: spec.Wire(),
		Repeat: r.cfg.Repeat, Cases: r.cfg.Cases, ServedTools: len(sess.tools),
		CorpusDigest: modelcorpus.Digest(), ContractDigest: modelcorpus.ContractDigest(),
		ToolDigest: provider.ToolDigest(sess.tools), MaxTurnTokens: spec.MaxTokens,
	}}
	if surface == "individual" {
		shard.Provenance.Slice = r.cfg.Slice
	}
	for _, stim := range r.selected() {
		if !stim.Surfaces.Runs(modelcorpus.Surface(surface)) {
			continue
		}
		for repeat := 1; repeat <= r.cfg.Repeat; repeat++ {
			if r.budget.exhausted() {
				break
			}
			a := r.attempt(ctx, adapter, sess, contract, stim, repeat)
			_, _ = fmt.Fprintf(r.log, "modeleval: %s %s %s#%d: %s, %d call(s)\n", spec.Raw, surface, stim.ID, repeat, a.EndedBy, len(a.Calls))
			shard.Attempts = append(shard.Attempts, a)
		}
	}
	path, err := modelrecord.Write(r.cfg.Dir, shard)
	return shard, path, err
}

// attempt puts one case once: fixtures, conversation, teardown.
func (r *runner) attempt(ctx context.Context, adapter provider.Provider, sess *session, contract string, stim modelcorpus.Stimulus, repeat int) modelrecord.Attempt {
	ctx, cancel := context.WithTimeout(ctx, attemptTimeout)
	defer cancel()
	a := modelrecord.Attempt{Case: stim.ID, Repeat: repeat}
	token := newToken()
	w, err := buildWorld(ctx, r.harness, token, stim.Fixtures)
	defer func() {
		// Teardown gets its own context: an attempt that timed out must
		// still clean up after itself.
		cleanCtx, cleanCancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Minute)
		defer cleanCancel()
		for _, p := range w.destroy(cleanCtx, r.harness) {
			_, _ = fmt.Fprintf(r.log, "modeleval: %s cleanup: %s\n", stim.ID, p)
		}
	}()
	a.Facts = w.facts
	if err != nil {
		a.EndedBy, a.Reason = modelrecord.EndedHarnessError, err.Error()
		return a
	}
	prompt, err := modelcorpus.Render(stim.Prompt, w.facts)
	if err != nil {
		a.EndedBy, a.Reason = modelrecord.EndedHarnessError, err.Error()
		return a
	}
	a.Prompt = prompt
	shown := sess.tools
	if sess.surface == "individual" {
		shown = sliceTools(r.cat, sess.tools, r.cfg.Slice, stim.ID, stim.Domains).Tools
	}
	a.ShownTools = len(shown)
	conv := &conversation{
		adapter: adapter, dispatch: sess.dispatch, tools: shown, contract: contract, prompt: prompt,
		replay: provider.Replay{Case: stim.ID, Surface: sess.surface, Facts: w.facts},
		cap:    turnCap(stim.Effort, sess.surface), budget: r.budget, backoff: defaultBackoff,
	}
	out := conv.run(ctx)
	a.EndedBy, a.Reason, a.Final, a.Turns, a.Calls = out.EndedBy, out.Reason, out.Final, out.Turns, out.Calls
	return a
}

// gitState reads the commit and whether the tree is dirty, without changing
// anything. Empty when git is not available.
func gitState(ctx context.Context, root string) (commit string, dirty bool) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "git", "-C", root, "rev-parse", "HEAD").Output() //nolint:gosec // G204: fixed arguments
	if err != nil {
		return "", false
	}
	status, err := exec.CommandContext(ctx, "git", "-C", root, "status", "--porcelain", "--untracked-files=no").Output() //nolint:gosec // G204: fixed arguments
	return strings.TrimSpace(string(out)), err == nil && strings.TrimSpace(string(status)) != ""
}

// summaryRow is one shard's figures for the run's own report.
type summaryRow struct {
	Spec, Surface string
	Columns       modelscore.Columns
	Failed        []string
}

// summarize scores a shard against the corpus at HEAD.
func summarize(s modelrecord.Shard, info modelscore.ActionInfo) summaryRow {
	verdicts, unknown := modelscore.ScoreAgainstCorpus(s, info)
	row := summaryRow{Spec: s.Provenance.Spec, Surface: s.Provenance.Surface, Columns: modelscore.Aggregate(verdicts)}
	for _, v := range verdicts {
		if !v.Pass {
			notes := make([]string, 0, len(v.Notes))
			for _, n := range v.Notes {
				notes = append(notes, n.String())
			}
			row.Failed = append(row.Failed, fmt.Sprintf("%s (%s)", v.Case, strings.Join(notes, "; ")))
		}
	}
	for _, u := range unknown {
		row.Failed = append(row.Failed, u+" (not in the corpus)")
	}
	return row
}

// writeSummary renders the run's figures as a table.
func writeSummary(w io.Writer, rows []summaryRow, tokensUsed int) {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(tw, "model\tsurface\tpass\treached\tfirst time\targuments\tconfirmation\tclean\tdeclined\tcompletion\texcluded")
	for _, r := range rows {
		c := r.Columns
		_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%d\n", r.Spec, r.Surface,
			c.Pass, c.Reached, c.FirstTime, c.Arguments, c.Confirmation, c.Clean, c.Declined, c.Completion, c.Excluded)
	}
	_ = tw.Flush()
	_, _ = fmt.Fprintf(w, "tokens billed by the run: %d\n", tokensUsed)
	for _, r := range rows {
		for _, f := range r.Failed {
			_, _ = fmt.Fprintf(w, "  %s %s failed: %s\n", r.Spec, r.Surface, f)
		}
	}
}
