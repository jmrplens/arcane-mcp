// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package inventory loads the three hand-maintained inventory files under
// api/ — the operation → action mapping, the non-OpenAPI routes and the
// coverage allowlist — and checks them against the vendored spec. The
// generator and the 1:1 audit both read Arcane's surface through it.
package inventory

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/jmrplens/arcane-mcp/v3/api"
	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/openapi"
)

// Mapping is one entry of api/actions.yaml.
type Mapping struct {
	Domain      string `yaml:"domain"`
	Action      string `yaml:"action"`
	Destructive *bool  `yaml:"destructive"`
	Mutating    *bool  `yaml:"mutating"`
	Title       string `yaml:"title"`
	Description string `yaml:"description"`
}

// ID is the canonical action ID.
func (m Mapping) ID() string { return m.Domain + "." + m.Action }

// ExtraRoute is one entry of api/extra-routes.yaml.
type ExtraRoute struct {
	ID     string `yaml:"id"`
	Method string `yaml:"method"`
	Path   string `yaml:"path"`
	Kind   string `yaml:"kind"`
	Domain string `yaml:"domain"`
	Action string `yaml:"action"`
	// Permission is what Arcane requires at the route (implemented routes):
	// one of its permissions, admin, authenticated or public (ExtraAccess).
	Permission string `yaml:"permission"`
	Source     string `yaml:"source"`
	// ServedBy is "huma" for a route Huma serves by itself (its OpenAPI
	// document and schemas), which no registration in Arcane's source
	// names; "" otherwise.
	ServedBy string `yaml:"served_by"`
	// Params is every value Arcane reads on the route (params.go); nil
	// when the file declares none.
	Params *[]RouteParam `yaml:"params"`
}

// ServedByHuma is the served_by of a route Huma serves by itself.
const ServedByHuma = "huma"

// ActionID is the canonical ID of the action covering the route, or "" when
// the route is not exposed.
func (r ExtraRoute) ActionID() string {
	if r.Domain == "" || r.Action == "" {
		return ""
	}
	return r.Domain + "." + r.Action
}

// Allowed is one entry of api/coverage-allowlist.yaml.
type Allowed struct {
	ID     string `yaml:"id"`
	Reason string `yaml:"reason"`
}

// Inventory is the loaded, cross-checked set.
type Inventory struct {
	Spec     *openapi.Spec
	Mappings map[string]Mapping // by operationId
	Extra    []ExtraRoute
	Allow    map[string]Allowed // by route id or operationId
	// Since is api/since.yaml (D49); nil for an inventory built by
	// LoadFrom without AttachSince.
	Since *Since
}

// Load parses the embedded files and checks them against each other.
func Load() (*Inventory, error) {
	spec, err := openapi.Default(api.OpenAPI)
	if err != nil {
		return nil, err
	}
	inv, err := LoadFrom(spec, api.Actions, api.ExtraRoutes, api.CoverageAllowlist)
	if err != nil {
		return nil, err
	}
	if attachErr := inv.AttachSince(api.Since, strings.TrimSpace(api.ArcaneVersion)); attachErr != nil {
		return nil, attachErr
	}
	return inv, nil
}

// AttachSince parses since.yaml and checks that it covers exactly the
// inventory's operations and implemented extra routes, with releases
// between its floor and vendored (the release of the vendored spec).
func (inv *Inventory) AttachSince(data []byte, vendored string) error {
	s, err := ParseSince(data)
	if err != nil {
		return fmt.Errorf("inventory: %w", err)
	}
	if err = s.Check(SinceRoutes(inv.Spec, inv.Extra, inv.Allow), vendored); err != nil {
		return fmt.Errorf("inventory: %w", err)
	}
	inv.Since = s
	return nil
}

// SinceOf is the release an action first appeared in, from its routes'
// since.yaml entries (the latest of them, for an action several routes
// share), or "" when every route is at the floor or no since.yaml is
// attached. routeIDs are the operationId or the extra routes' ids.
func (inv *Inventory) SinceOf(routeIDs ...string) string {
	if inv.Since == nil {
		return ""
	}
	best, bestV := "", arcane.Version{}
	for _, id := range routeIDs {
		v := inv.Since.Of(id)
		if v == "" {
			continue
		}
		pv := arcane.ParseVersion(v)
		if best == "" || !bestV.AtLeast(pv.Major, pv.Minor, pv.Patch) {
			best, bestV = v, pv
		}
	}
	return best
}

// LoadFrom is Load with explicit inputs.
func LoadFrom(spec *openapi.Spec, actions, extra, allow []byte) (*Inventory, error) {
	inv := &Inventory{Spec: spec, Mappings: map[string]Mapping{}, Allow: map[string]Allowed{}}
	if err := yaml.Unmarshal(actions, &inv.Mappings); err != nil {
		return nil, fmt.Errorf("inventory: actions.yaml: %w", err)
	}
	var er struct {
		Routes []ExtraRoute `yaml:"routes"`
	}
	if err := yaml.Unmarshal(extra, &er); err != nil {
		return nil, fmt.Errorf("inventory: extra-routes.yaml: %w", err)
	}
	inv.Extra = er.Routes
	var al struct {
		Allow []Allowed `yaml:"allow"`
	}
	if err := yaml.Unmarshal(allow, &al); err != nil {
		return nil, fmt.Errorf("inventory: coverage-allowlist.yaml: %w", err)
	}
	for _, a := range al.Allow {
		inv.Allow[a.ID] = a
	}
	if err := inv.check(); err != nil {
		return nil, err
	}
	return inv, nil
}

func (inv *Inventory) check() error {
	errs, ids := inv.checkMappings()
	extraErrs, routeIDs := inv.checkExtra(ids)
	errs = append(errs, extraErrs...)
	errs = append(errs, inv.checkAllow(routeIDs)...)
	return errors.Join(errs...)
}

// checkMappings checks that every operation maps to one action ID, or is
// allowlisted and maps to none, and every mapping to an operation; it
// returns the action IDs it saw, with their operation IDs.
func (inv *Inventory) checkMappings() (errs []error, ids map[string]string) {
	ids = map[string]string{}
	for _, op := range inv.Spec.Operations() {
		if err := inv.checkMapping(op, ids); err != nil {
			errs = append(errs, err)
		}
	}
	for opID := range inv.Mappings {
		if _, ok := inv.Spec.Operation(opID); !ok {
			errs = append(errs, fmt.Errorf("actions.yaml maps %q, which the vendored spec does not declare", opID))
		}
	}
	return errs, ids
}

// checkMapping checks the mapping of one operation and notes its action ID
// in ids, which holds the ones seen before, with their operation IDs.
func (inv *Inventory) checkMapping(op *openapi.Operation, ids map[string]string) error {
	m, mapped := inv.Mappings[op.ID]
	if _, allowed := inv.Allow[op.ID]; allowed {
		if mapped {
			return fmt.Errorf("operation %q (%s %s) is both mapped in api/actions.yaml and allowlisted", op.ID, op.Method, op.Path)
		}
		return nil
	}
	if !mapped {
		return fmt.Errorf("operation %q (%s %s) has no entry in api/actions.yaml", op.ID, op.Method, op.Path)
	}
	if m.Domain == "" || m.Action == "" {
		return fmt.Errorf("actions.yaml: %q needs domain and action", op.ID)
	}
	other, dup := ids[m.ID()]
	ids[m.ID()] = op.ID
	if dup {
		return fmt.Errorf("actions.yaml: %q and %q both map to %s", other, op.ID, m.ID())
	}
	return nil
}

// checkExtra checks that every extra route is either implemented, with an
// action ID no operation uses and its parameters declared, or allowlisted;
// it returns the route IDs.
func (inv *Inventory) checkExtra(ids map[string]string) (errs []error, routeIDs map[string]bool) {
	routeIDs = map[string]bool{}
	for _, r := range inv.Extra {
		if routeIDs[r.ID] {
			errs = append(errs, fmt.Errorf("extra-routes.yaml: duplicate id %q", r.ID))
		}
		routeIDs[r.ID] = true
		_, allowed := inv.Allow[r.ID]
		id := r.ActionID()
		switch {
		case id == "" && !allowed:
			errs = append(errs, fmt.Errorf("extra route %q is neither implemented (domain/action) nor allowlisted", r.ID))
		case id != "" && allowed:
			errs = append(errs, fmt.Errorf("extra route %q is both implemented and allowlisted", r.ID))
		}
		if r.ServedBy != "" && r.ServedBy != ServedByHuma {
			errs = append(errs, fmt.Errorf("extra route %q: served_by is %q, the only value is %q", r.ID, r.ServedBy, ServedByHuma))
		}
		if opID, clash := ids[id]; id != "" && clash {
			errs = append(errs, fmt.Errorf("extra route %q maps to %s, already used by operation %q", r.ID, id, opID))
		}
		errs = append(errs, checkParams(r, id != "")...)
	}
	return errs, routeIDs
}

// checkAllow checks that every allowlisted entry names an extra route or an
// operation of the vendored spec, and has a reason: an entry whose route or
// operation is gone is stale and refused.
func (inv *Inventory) checkAllow(routeIDs map[string]bool) []error {
	var errs []error
	for id, a := range inv.Allow {
		if _, isOp := inv.Spec.Operation(id); !routeIDs[id] && !isOp {
			errs = append(errs, fmt.Errorf("coverage-allowlist.yaml names %q, which is neither an extra route nor an operation of the vendored spec: a stale entry, remove it", id))
		}
		if strings.TrimSpace(a.Reason) == "" {
			errs = append(errs, fmt.Errorf("coverage-allowlist.yaml: %q has no reason", id))
		}
	}
	return errs
}

// Operations returns the operations of the spec that map to an action, in
// the spec's order: every operation but the allowlisted ones.
func (inv *Inventory) Operations() []*openapi.Operation {
	var out []*openapi.Operation
	for _, op := range inv.Spec.Operations() {
		if _, allowed := inv.Allow[op.ID]; !allowed {
			out = append(out, op)
		}
	}
	return out
}

// ExtraActions returns the implemented extra routes grouped by action ID,
// in ID order. Several routes may share one action (pprof symbol GET/POST).
func (inv *Inventory) ExtraActions() map[string][]ExtraRoute {
	out := map[string][]ExtraRoute{}
	for _, r := range inv.Extra {
		if id := r.ActionID(); id != "" {
			out[id] = append(out[id], r)
		}
	}
	return out
}

// Domains returns every domain named by a mapping or extra route.
func (inv *Inventory) Domains() []string {
	set := map[string]bool{}
	for _, m := range inv.Mappings {
		set[m.Domain] = true
	}
	for _, r := range inv.Extra {
		if r.Domain != "" {
			set[r.Domain] = true
		}
	}
	out := make([]string, 0, len(set))
	for d := range set {
		out = append(out, d)
	}
	sort.Strings(out)
	return out
}

// PackageName is the Go package (and directory under internal/tools) that
// owns a domain: the domain without underscores.
func PackageName(domain string) string {
	return strings.ReplaceAll(domain, "_", "")
}
