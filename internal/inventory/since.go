// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package inventory

import (
	"bytes"
	"errors"
	"fmt"
	"sort"

	"go.yaml.in/yaml/v3"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/openapi"
)

// Since is api/since.yaml: the first Arcane release each catalog route
// appeared in (D49). Floor is the oldest release the history covers; a
// route recorded at the floor was there in it and maybe earlier, so it is
// never checked. Routes holds one entry per OpenAPI operation (by
// operationId) and per implemented extra route (by its id).
type Since struct {
	Floor  string            `yaml:"floor"`
	Routes map[string]string `yaml:"routes"`
}

// ParseSince reads api/since.yaml.
func ParseSince(data []byte) (*Since, error) {
	s := &Since{}
	if err := yaml.Unmarshal(data, s); err != nil {
		return nil, fmt.Errorf("since.yaml: %w", err)
	}
	if s.Routes == nil {
		s.Routes = map[string]string{}
	}
	return s, nil
}

// SinceRoutes is the set of route IDs since.yaml must cover: every
// operation of spec and every extra route that an action implements.
// Allowlisted operations and routes are no action, so they have no entry;
// allow holds the ids of coverage-allowlist.yaml.
func SinceRoutes(spec *openapi.Spec, extra []ExtraRoute, allow map[string]Allowed) map[string]bool {
	want := map[string]bool{}
	for _, op := range spec.Operations() {
		if _, allowed := allow[op.ID]; !allowed {
			want[op.ID] = true
		}
	}
	for _, r := range extra {
		if r.ActionID() != "" {
			want[r.ID] = true
		}
	}
	return want
}

// Sync returns s with an entry for every route in want: existing values
// are kept, a missing route gets version (the release being vendored,
// which is the first one this catalog saw it in), and entries for routes
// that left are dropped. added and removed name the changes, sorted.
func (s *Since) Sync(want map[string]bool, version string) (added, removed []string) {
	for id := range want {
		if _, ok := s.Routes[id]; !ok {
			s.Routes[id] = version
			added = append(added, id)
		}
	}
	for id := range s.Routes {
		if !want[id] {
			delete(s.Routes, id)
			removed = append(removed, id)
		}
	}
	sort.Strings(added)
	sort.Strings(removed)
	return added, removed
}

// Check reports what is wrong with s against want and the vendored
// release: a route without an entry, an entry for no route, a value that
// is not a release, older than the floor or newer than the release.
func (s *Since) Check(want map[string]bool, vendored string) error {
	var errs []error
	floor := arcane.ParseVersion(s.Floor)
	top := arcane.ParseVersion(vendored)
	if !floor.Known() || floor.Pre != "" {
		errs = append(errs, fmt.Errorf("since.yaml: floor %q is not a release", s.Floor))
	}
	ids := make([]string, 0, len(want))
	for id := range want {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		if _, ok := s.Routes[id]; !ok {
			errs = append(errs, fmt.Errorf("since.yaml has no entry for %q (run go run ./cmd/gen_since)", id))
		}
	}
	keys := make([]string, 0, len(s.Routes))
	for id := range s.Routes {
		keys = append(keys, id)
	}
	sort.Strings(keys)
	for _, id := range keys {
		v := arcane.ParseVersion(s.Routes[id])
		switch {
		case !want[id]:
			errs = append(errs, fmt.Errorf("since.yaml names %q, which is no operation or implemented extra route, or is allowlisted, so it has no entry (run go run ./cmd/gen_since)", id))
		case !v.Known() || v.Pre != "":
			errs = append(errs, fmt.Errorf("since.yaml: %q = %q is not a release", id, s.Routes[id]))
		case floor.Known() && !v.AtLeast(floor.Major, floor.Minor, floor.Patch):
			errs = append(errs, fmt.Errorf("since.yaml: %q = %s is older than the floor %s", id, v, floor))
		case top.Known() && !top.AtLeast(v.Major, v.Minor, v.Patch):
			errs = append(errs, fmt.Errorf("since.yaml: %q = %s is newer than the vendored release %s", id, v, top))
		}
	}
	return errors.Join(errs...)
}

// Of returns the release a route first appeared in, or "" when it is at
// the floor (or has no entry): no check is possible below the history.
func (s *Since) Of(id string) string {
	v, ok := s.Routes[id]
	if !ok || v == s.Floor {
		return ""
	}
	return v
}

// Marshal writes since.yaml: a header, the floor, then the routes sorted,
// those newer than the floor grouped at the end by release.
func (s *Since) Marshal() []byte {
	var b bytes.Buffer
	b.WriteString(sinceHeader)
	fmt.Fprintf(&b, "floor: %s\nroutes:\n", s.Floor)
	type entry struct{ id, v string }
	var floor, later []entry
	for id, v := range s.Routes {
		if v == s.Floor {
			floor = append(floor, entry{id, v})
		} else {
			later = append(later, entry{id, v})
		}
	}
	sort.Slice(floor, func(i, j int) bool { return floor[i].id < floor[j].id })
	sort.Slice(later, func(i, j int) bool {
		vi, vj := arcane.ParseVersion(later[i].v), arcane.ParseVersion(later[j].v)
		if later[i].v != later[j].v {
			return !vi.AtLeast(vj.Major, vj.Minor, vj.Patch)
		}
		return later[i].id < later[j].id
	})
	fmt.Fprintf(&b, "  # --- at or before the floor (%d) ---\n", len(floor))
	for _, e := range floor {
		fmt.Fprintf(&b, "  %s: %s\n", e.id, e.v)
	}
	last := ""
	for _, e := range later {
		if e.v != last {
			fmt.Fprintf(&b, "  # --- %s ---\n", e.v)
			last = e.v
		}
		fmt.Fprintf(&b, "  %s: %s\n", e.id, e.v)
	}
	return b.Bytes()
}

const sinceHeader = `# The first Arcane release each catalog route appeared in (D49). An action
# whose route is newer than an instance's version is refused before Arcane
# is called; a route at the floor (the oldest release the history covers) is
# never checked. Keys are OpenAPI operationIds (but the allowlisted ones)
# and the ids of implemented routes in extra-routes.yaml.
#
# Maintained by cmd/gen_since (run by make update-spec): a new route gets the
# release being vendored, a route that left is dropped, every other value is
# kept, so a value corrected by hand (from Arcane's source or an older spec)
# survives. Comments do not: the file is rewritten whole, and -check compares
# bytes. The history starts over at Arcane v3.0.0 (go run ./cmd/gen_since
# -reset v3.0.0), because every v2 route moved.
`
