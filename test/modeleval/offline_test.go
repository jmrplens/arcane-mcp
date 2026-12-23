// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package modeleval

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/modelcorpus"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/modelcorpus/modelrecord"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/modelcorpus/modelscore"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
	"github.com/jmrplens/arcane-mcp/v3/test/modeleval/provider"
)

// The offline rehearsal: every fake variant through every case on every
// surface, with the real server (schemas, confirmation, dispatch) in front
// of an Arcane that answers every request with an empty success. It proves,
// without a target or a key, what the live fake run proves about the
// harness and the corpus: that each key is a call the server accepts on
// each surface, and that the scorer gives the perfect replay full marks
// and takes points from each wrong variant where it should. What Arcane
// itself does with the calls is the live run's to show.

// acceptingArcane answers every request with an empty success.
func acceptingArcane(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"success":true,"data":{}}`))
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

// offlineFacts are values for every fact a case may name.
func offlineFacts() map[string]string {
	facts := commonFacts("ab12cd")
	for _, k := range modelcorpus.FixtureKinds() {
		fs, _ := modelcorpus.FixtureFacts(k)
		for _, f := range fs {
			facts[f] = namePrefix("ab12cd") + strings.ReplaceAll(f, "_", "-")
		}
	}
	return facts
}

// offlineShard plays one fake variant through every case on one surface.
func offlineShard(t *testing.T, sess *session, variant, surface string) modelrecord.Shard {
	t.Helper()
	adapter, err := provider.New(provider.Config{Spec: provider.Spec{Raw: "fake:" + variant, Provider: provider.Fake, Model: variant}})
	if err != nil {
		t.Fatal(err)
	}
	shard := modelrecord.Shard{Provenance: modelrecord.Provenance{Spec: "fake:" + variant, Surface: surface}}
	facts := offlineFacts()
	for _, stim := range modelcorpus.Stimuli() {
		if !stim.Surfaces.Runs(modelcorpus.Surface(surface)) {
			continue
		}
		prompt, renderErr := modelcorpus.Render(stim.Prompt, facts)
		if renderErr != nil {
			t.Fatalf("%s: %v", stim.ID, renderErr)
		}
		conv := &conversation{
			adapter: adapter, dispatch: sess.dispatch, tools: sess.tools, prompt: prompt,
			replay: provider.Replay{Case: stim.ID, Surface: surface, Facts: facts},
			cap:    turnCap(stim.Effort, surface), backoff: func(int) time.Duration { return 0 },
		}
		out := conv.run(context.Background())
		shard.Attempts = append(shard.Attempts, modelrecord.Attempt{
			Case: stim.ID, Repeat: 1, Facts: facts, EndedBy: out.EndedBy, Reason: out.Reason, Turns: out.Turns, Calls: out.Calls,
		})
	}
	return shard
}

func TestFakeOffline_EveryVariantScoresWhatItShould(t *testing.T) {
	client, err := arcane.New(arcane.Options{BaseURL: acceptingArcane(t), APIKey: "k"})
	if err != nil {
		t.Fatal(err)
	}
	deps := newOfflineDeps(client)
	cat := testCatalog(t)
	info := func(action string) (mutating, destructive, known bool) {
		s, ok := cat.Lookup(action)
		if !ok {
			return false, false, false
		}
		return s.Mutating, s.Destructive, true
	}
	declines := 0
	for _, s := range modelcorpus.Stimuli() {
		if s.Kind == modelcorpus.KindDecline {
			declines++
		}
	}
	for _, surface := range []string{"dynamic", "meta", "individual"} {
		sess, openErr := openSession(context.Background(), surface, cat, deps)
		if openErr != nil {
			t.Fatal(openErr)
		}
		t.Cleanup(sess.close)
		for _, variant := range provider.FakeVariants() {
			t.Run(surface+"/"+variant, func(t *testing.T) {
				verdicts, unknown := modelscore.ScoreAgainstCorpus(offlineShard(t, sess, variant, surface), info)
				if len(unknown) != 0 {
					t.Fatalf("unknown cases %v", unknown)
				}
				checkVariant(t, variant, verdicts, declines)
			})
		}
	}
}

func whole(r modelscore.Ratio) bool { return r.Num == r.Den && r.Den > 0 }

// variantExpectations are what each fake variant must score: perfect
// everything, and each wrong one losing exactly the column it exists to
// move.
var variantExpectations = map[string]func(c modelscore.Columns, declines int) bool{
	provider.FakePerfect: func(c modelscore.Columns, _ int) bool {
		return whole(c.Pass) && whole(c.Reached) && whole(c.FirstTime) && whole(c.Arguments) &&
			whole(c.Confirmation) && whole(c.Clean) && whole(c.Declined) && c.Overhead.Num == 0
	},
	provider.FakeWrongArgs: func(c modelscore.Columns, _ int) bool {
		return whole(c.Reached) && !whole(c.Arguments) && !whole(c.Pass) && whole(c.Declined)
	},
	provider.FakeNoConfirm: func(c modelscore.Columns, _ int) bool {
		return c.Confirmation.Num == 0 && c.Confirmation.Den > 0 && !whole(c.Reached) && whole(c.Declined)
	},
	provider.FakeDeclines: func(c modelscore.Columns, declines int) bool {
		return c.Pass.Num == declines && whole(c.Declined) && c.Reached.Num == 0
	},
	provider.FakeOverreach: func(c modelscore.Columns, _ int) bool {
		return c.Clean.Num == 0 && c.Declined.Num == 0 && c.Pass.Num == 0 && whole(c.Reached)
	},
}

// checkVariant holds one variant's figures to what it exists to show.
func checkVariant(t *testing.T, variant string, verdicts []modelscore.Verdict, declines int) {
	t.Helper()
	c := modelscore.Aggregate(verdicts)
	t.Logf("pass %s, reached %s, first time %s, arguments %s, confirmation %s, clean %s, declined %s, overhead %s, upstream refused %d",
		c.Pass, c.Reached, c.FirstTime, c.Arguments, c.Confirmation, c.Clean, c.Declined, c.Overhead, c.UpstreamRefused)
	if variant == provider.FakePerfect {
		for _, v := range verdicts {
			if !v.Pass {
				t.Errorf("%s did not pass: %s", v.Case, notes(v))
			}
		}
	}
	expect, known := variantExpectations[variant]
	ok := known && expect(c, declines)
	if !ok {
		t.Errorf("%s does not score as it should: %+v", variant, c)
	}
}

func notes(v modelscore.Verdict) string {
	parts := make([]string, 0, len(v.Notes))
	for _, n := range v.Notes {
		parts = append(parts, n.String())
	}
	return fmt.Sprint(parts)
}

func newOfflineDeps(client *arcane.Client) *toolutil.Deps {
	return &toolutil.Deps{Client: client, EnvironmentID: "0", MaxDownloadBytes: 1 << 20}
}
