// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package tools assembles every domain package's action declarations into
// the canonical catalog. It is the only place that knows the full list of
// domains (zz_generated_domains.go); the surfaces receive a built catalog.
package tools

import (
	"errors"
	"fmt"
	"maps"
	"sort"

	"github.com/jmrplens/arcane-mcp/v3/api"
	"github.com/jmrplens/arcane-mcp/v3/internal/openapi"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// sinceForTests gives actions a first release other than the generated
// one, by action ID (SetSinceForTests).
var sinceForTests map[string]string

// SetSinceForTests makes every catalog built afterwards give the named
// actions the release as their first one (ActionSpec.Since), as a later
// sync's api/since.yaml would. It exists for the tests of the call-time
// version check (D49): since the history was reset for Arcane v3 every route
// sits at the history's floor, so no generated action is ever refused. Call
// it from TestMain, before anything builds a catalog: it is not safe to call
// while one is built.
func SetSinceForTests(releases map[string]string) {
	sinceForTests = maps.Clone(releases)
}

// AllSpecs returns every declared action with its OpenAPI operation and
// input schema attached, in ID order.
func AllSpecs() ([]toolutil.ActionSpec, error) {
	spec, err := openapi.Default(api.OpenAPI)
	if err != nil {
		return nil, err
	}
	var out []toolutil.ActionSpec
	var errs []error
	for domain, specs := range domainSpecs() {
		for _, s := range specs {
			if s.Domain != domain {
				errs = append(errs, fmt.Errorf("%s declared in package of domain %s", s.ID, domain))
			}
			attachOperation(&s, spec)
			if release, ok := sinceForTests[s.ID]; ok {
				s.Since = release
			}
			out = append(out, s)
		}
	}
	errs = append(errs, applyParamHelp(out, toolutil.CommonParamDescriptions))
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	errs = append(errs, toolutil.ValidateRendering(out), attachAccess(out, &generatedAccess), attachOutputSchemas(out, builtOutputs, operationAdds))
	return out, errors.Join(errs...)
}

// attachOperation gives s its operation of Arcane's document, when it has
// one, and that operation's input schema unless s brings its own.
func attachOperation(s *toolutil.ActionSpec, spec *openapi.Spec) {
	op, ok := spec.Operation(s.OperationID)
	if !ok {
		return
	}
	s.Operation = op
	if s.InputSchema == nil {
		s.InputSchema = op.InputSchema()
	}
}

// applyParamHelp writes every action's parameter notes, and the common
// defaults, into its input schema, and holds the hand-written help to its
// rules, action references included (D59).
func applyParamHelp(specs []toolutil.ActionSpec, defaults map[string]string) error {
	ids := make(map[string]bool, len(specs))
	domains := map[string]bool{}
	for i := range specs {
		ids[specs[i].ID] = true
		domains[specs[i].Domain] = true
	}
	known := toolutil.HelpCatalog{Action: func(id string) bool { return ids[id] }, Domain: func(d string) bool { return domains[d] }}
	errs := []error{toolutil.ValidateCommonParamDescriptions(defaults, known)}
	for i := range specs {
		errs = append(errs, specs[i].ApplyParamHelp(defaults, known))
	}
	return errors.Join(errs...)
}

// BuildCatalog builds the filtered catalog a server serves.
func BuildCatalog(opts actioncatalog.Options) (*actioncatalog.Catalog, error) {
	specs, err := AllSpecs()
	if err != nil {
		return nil, err
	}
	return actioncatalog.Build(specs, opts)
}
