// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package system

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// pruneModes are the modes Arcane knows for each resource type of a system
// prune (types/system.go PruneContainerMode and its siblings, the same in
// v3.2.1 and v3.3.1), in the order the usage names them.
var pruneModes = map[string][]string{
	"containers": {"none", "stopped", "olderThan"},
	"images":     {"none", "dangling", "all", "olderThan"},
	"volumes":    {"none", "anonymous", "all"},
	"networks":   {"none", "unused", "olderThan"},
	"buildCache": {"none", "unused", "all", "olderThan"},
}

// pruneOrder is the order the options are checked in, so a call with
// several faults always names the same one.
var pruneOrder = []string{"containers", "images", "volumes", "networks", "buildCache"}

// pruneAll is system.prune_all: the generic executor, after a check of
// every mode. Arcane v3.2.1 takes each mode as free text and refuses only
// an unknown image mode: an unknown volumes mode prunes as all (named
// volumes with their data, prune/service.go volumePrunable), and an
// unknown containers, networks or buildCache mode, olderthan in the wrong
// case included, prunes as the default mode without any cutoff
// (pruneContainers, pruneNetworks, pruneBuildCache). olderThan without
// until fails that resource type in the activity only, after the others
// ran, so it is refused here before anything is pruned. Arcane v3.3.0
// declares the modes as enums and refuses an unknown one itself (#5261):
// the vendored document's enums now make the input schema refuse an
// unknown mode before this runs, for every release the since floor admits
// (v3.0 to v3.2 would read one as the default mode). The mode check stays
// as the guard for a document without those enums.
func pruneAll(ctx context.Context, deps *toolutil.Deps, spec *toolutil.ActionSpec, args map[string]any) (*toolutil.Result, error) {
	if err := pruneOptionsError(args); err != nil {
		return nil, err
	}
	return toolutil.ExecuteREST(ctx, deps, spec, args)
}

// pruneOptionsError reports the first prune option whose mode Arcane would
// not read as written, or nil.
func pruneOptionsError(args map[string]any) error {
	for _, key := range pruneOrder {
		raw, present := args[key]
		if !present || raw == nil {
			continue
		}
		opt, ok := raw.(map[string]any)
		if !ok {
			return fmt.Errorf("%s must be an object with mode", key)
		}
		mode, _ := opt["mode"].(string)
		modes := pruneModes[key]
		if !slices.Contains(modes, mode) {
			return fmt.Errorf("%s.mode %q is not a mode Arcane knows: use one of %s, spelled exactly", key, mode, strings.Join(modes, ", "))
		}
		if until, _ := opt["until"].(string); mode == "olderThan" && strings.TrimSpace(until) == "" {
			return fmt.Errorf("%s.mode olderThan needs until, a duration such as 24h, a Unix timestamp or an RFC 3339 date", key)
		}
	}
	return nil
}
