// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"fmt"
	"maps"
	"sort"
)

// Overlay holds hand-written refinements of generated declarations, keyed by
// canonical action ID. A domain package's overlay survives regeneration of
// its zz_generated_actions.go.
type Overlay map[string]Refinement

// Refinement changes selected fields of one ActionSpec. Zero values leave the
// generated value in place; the pointer fields allow an explicit false.
type Refinement struct {
	Title          string
	Description    string
	Usage          string
	Aliases        []string
	Tags           []string
	RelatedActions []string
	Mutating       *bool
	Destructive    *bool
	// DestructiveWhen makes a Destructive action's confirmation depend on
	// its arguments (see ActionSpec.DestructiveWhen).
	DestructiveWhen []DestructiveCondition
	// ConfirmCheck reads Arcane before a call its arguments cannot judge
	// runs unconfirmed (see ActionSpec.ConfirmCheck).
	ConfirmCheck *ConfirmCheck
	// ConfirmNote is shown with the confirmation of a destructive call
	// (see ActionSpec.ConfirmNote).
	ConfirmNote *ConfirmNote
	Idempotent  *bool
	// ArgsCheck refuses arguments the input schema accepts (see
	// ActionSpec.ArgsCheck).
	ArgsCheck func(args map[string]any) error
	// ArgumentRefusals are appended to the action's (see
	// ActionSpec.ArgumentRefusals).
	ArgumentRefusals []ArgumentRefusal
	// Rendering sets the columns of a list, the key fields of an object and
	// the line of an empty list in the text of the action's results; each
	// non-empty field replaces
	// the generated (empty) one.
	Rendering RenderHint
	// NextSteps are appended to the action's known follow-ups (see
	// ActionSpec.NextSteps).
	NextSteps []string
	// NoNextSteps is why the action has no next steps (see
	// ActionSpec.NoNextSteps).
	NoNextSteps string
	// Params describes parameters one by one, keyed by parameter path,
	// without replacing the schema (see ActionSpec.ParamNotes); a note for
	// the same path replaces the generated one.
	Params map[string]ParamNote
	// Example is one call's arguments (see ActionSpec.Example).
	Example map[string]any
	// InputSchema and Handler replace the generic REST execution, for
	// routes outside the OpenAPI document or with behavior of their own.
	InputSchema map[string]any
	Handler     Handler
}

// Apply returns specs with overlay applied. A refinement for an ID that is
// not among specs is an error: it would otherwise rot silently after an
// upstream rename.
func (o Overlay) Apply(specs []ActionSpec) ([]ActionSpec, error) {
	byID := make(map[string]int, len(specs))
	for i := range specs {
		byID[specs[i].ID] = i
	}
	ids := make([]string, 0, len(o))
	for id := range o {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := append([]ActionSpec(nil), specs...)
	for _, id := range ids {
		i, ok := byID[id]
		if !ok {
			return nil, fmt.Errorf("overlay refines %q, which is not a declared action", id)
		}
		o[id].applyTo(&out[i])
	}
	return out, nil
}

// applyTo writes the refinement's non-empty fields over s: strings, flags
// and the rendering hint replace, lists are appended to.
func (r Refinement) applyTo(s *ActionSpec) {
	if r.Title != "" {
		s.Title = r.Title
	}
	if r.Description != "" {
		s.Description = r.Description
	}
	if r.Usage != "" {
		s.Usage = r.Usage
	}
	s.Aliases = append(s.Aliases, r.Aliases...)
	s.Tags = append(s.Tags, r.Tags...)
	s.RelatedActions = append(s.RelatedActions, r.RelatedActions...)
	s.NextSteps = append(s.NextSteps, r.NextSteps...)
	if len(r.Params) > 0 && s.ParamNotes == nil {
		s.ParamNotes = make(map[string]ParamNote, len(r.Params))
	}
	maps.Copy(s.ParamNotes, r.Params)
	if r.Example != nil {
		s.Example = r.Example
	}
	if r.NoNextSteps != "" {
		s.NoNextSteps = r.NoNextSteps
	}
	if r.Mutating != nil {
		s.Mutating = *r.Mutating
	}
	if r.Destructive != nil {
		s.Destructive = *r.Destructive
	}
	if len(r.DestructiveWhen) > 0 {
		s.DestructiveWhen = r.DestructiveWhen
	}
	if r.ConfirmCheck != nil {
		s.ConfirmCheck = r.ConfirmCheck
	}
	if r.ConfirmNote != nil {
		s.ConfirmNote = r.ConfirmNote
	}
	if r.Idempotent != nil {
		s.Idempotent = *r.Idempotent
	}
	if r.ArgsCheck != nil {
		s.ArgsCheck = r.ArgsCheck
	}
	s.ArgumentRefusals = append(s.ArgumentRefusals, r.ArgumentRefusals...)
	if len(r.Rendering.Columns) > 0 {
		s.Rendering.Columns = r.Rendering.Columns
	}
	if len(r.Rendering.KeyFields) > 0 {
		s.Rendering.KeyFields = r.Rendering.KeyFields
	}
	if r.Rendering.Empty != "" {
		s.Rendering.Empty = r.Rendering.Empty
	}
	if r.InputSchema != nil {
		s.InputSchema = r.InputSchema
	}
	if r.Handler != nil {
		s.Handler = r.Handler
	}
}

// MustApply is Apply for package-level overlays, whose errors are programming
// errors caught by the first test run.
func (o Overlay) MustApply(specs []ActionSpec) []ActionSpec {
	out, err := o.Apply(specs)
	if err != nil {
		panic(err)
	}
	return out
}
