// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package modeleval

import (
	"hash/fnv"
	"math/rand/v2"
	"slices"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/test/modeleval/provider"
)

// DefaultSlice is the individual surface's tool budget: OpenAI's documented
// per-request cap of 128 tools, the tightest of the adapters here. The whole
// individual list is 472 tools, far over that and over a sensible share of
// any context window.
const DefaultSlice = 128

// toolSlice is what one attempt was shown on the individual surface.
//
// A model is shown every tool of the domains the case is about
// (modelcorpus.Stimulus.Domains), plus distractors from other domains up to
// the budget, in an order seeded by the case ID so position says nothing
// about the right tool. This measures choice within a slice, a different
// question from choice across the whole catalog, so an individual row
// carries its budget and is a comparison class of its own. The slice
// bounds what the model is shown, never what it may call: the session
// serves the whole catalog.
//
// On dynamic (two tools) and meta (one per domain) nothing is cut.
type toolSlice struct {
	Tools []provider.Tool
	// Named is how many shown tools belong to the case's domains, and
	// Overflowed whether those alone exceed the budget (they are all kept:
	// dropping a tool the case needs would make an attempt that could not
	// succeed).
	Named      int
	Overflowed bool
}

// sliceTools picks the tools one attempt is shown. A budget of 0, or one at
// least the size of the list, shows the whole list in server order.
func sliceTools(cat *actioncatalog.Catalog, tools []provider.Tool, budget int, caseID string, domains []string) toolSlice {
	if budget <= 0 || len(tools) <= budget {
		return toolSlice{Tools: tools, Named: len(tools)}
	}
	var named, others []provider.Tool
	for _, t := range tools {
		if s, ok := cat.Lookup(t.Name); ok && slices.Contains(domains, s.Domain) {
			named = append(named, t)
		} else {
			others = append(others, t)
		}
	}
	h := fnv.New64a()
	_, _ = h.Write([]byte(caseID))
	seed := h.Sum64()
	rng := rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15)) //nolint:gosec // G404: a deterministic shuffle, not a secret
	rng.Shuffle(len(others), func(i, j int) { others[i], others[j] = others[j], others[i] })
	out := toolSlice{Named: len(named), Overflowed: len(named) > budget}
	shown := slices.Clone(named)
	if room := budget - len(named); room > 0 {
		shown = append(shown, others[:min(room, len(others))]...)
	}
	rng.Shuffle(len(shown), func(i, j int) { shown[i], shown[j] = shown[j], shown[i] })
	out.Tools = shown
	return out
}
