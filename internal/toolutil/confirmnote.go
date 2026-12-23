// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"fmt"
	"slices"
	"strings"
)

// ConfirmNote is a sentence the user should read before approving a
// destructive call, because the call does more than its arguments show
// (updater.run updates containers that opted out of updates unless
// automatic=true). It is shown, identically on every surface, in the
// elicitation question, in the refusal of a call without confirm and in the
// safe-mode preview, and only for calls DestructiveFor judges destructive.
type ConfirmNote struct {
	// Text is the sentence, ending with a period.
	Text string
	// When narrows the note to the calls whose arguments match one of these
	// conditions, judged as DestructiveWhen's are (an absent argument is its
	// Default; a value that cannot be compared matches, so the note errs
	// towards being shown). Empty means every destructive call.
	When []DestructiveCondition
	// Lists names a list parameter whose every value the note names after
	// Text ("environmentIds: \"a\", \"0\"."), so the user approves the
	// values themselves and not "[2 items]" (system.upgrade_job_start).
	Lists string
}

// ConfirmNoteFor returns the confirmation note for a call with args, or ""
// when the action has none, the call is not destructive or no When
// condition matches.
func (s *ActionSpec) ConfirmNoteFor(args map[string]any) string {
	n := s.ConfirmNote
	if n == nil || n.Text == "" || !s.DestructiveFor(args) {
		return ""
	}
	if len(n.When) == 0 {
		return n.withValues(args)
	}
	for _, c := range n.When {
		if c.matchesArg(args, s.InputSchema) {
			return n.withValues(args)
		}
	}
	return ""
}

// withValues is Text followed, when Lists names a list the call gives, by
// every value of that list, each shown as a confirmation question shows a
// string (folded, cut and quoted).
func (n *ConfirmNote) withValues(args map[string]any) string {
	if n.Lists == "" {
		return n.Text
	}
	list, ok := args[n.Lists].([]any)
	if !ok || len(list) == 0 {
		return n.Text
	}
	shown := make([]string, 0, len(list))
	for _, v := range list {
		shown = append(shown, QuoteValue(scalarString(v)))
	}
	return n.Text + " " + n.Lists + ": " + strings.Join(shown, ", ") + "."
}

// confirmNoteProblem checks ConfirmNote against the declaration: it needs
// text and a destructive action, and each When condition a parameter, values
// of its type and a Default when the parameter is optional (as
// DestructiveWhen's conditions do).
func (s *ActionSpec) confirmNoteProblem() string {
	n := s.ConfirmNote
	if n == nil {
		return ""
	}
	if n.Text == "" {
		return "ConfirmNote needs Text"
	}
	if !s.Destructive {
		return "ConfirmNote needs Destructive (it is shown only when a call needs confirmation)"
	}
	if n.Lists != "" {
		prop, ok := propertyOf(s.InputSchema, n.Lists)
		propMap, _ := prop.(map[string]any)
		if !ok || !declaresArray(propMap["type"]) {
			return fmt.Sprintf("ConfirmNote Lists %q, which is not a list parameter", n.Lists)
		}
	}
	for _, c := range n.When {
		if _, ok := propertyOf(s.InputSchema, c.Param); !ok {
			return fmt.Sprintf("ConfirmNote names %q, which is not a parameter", c.Param)
		}
		if p := c.shapeProblem(); p != "" {
			return "ConfirmNote condition " + p
		}
		propMap, kp := c.keyProblem(s.InputSchema)
		if kp != "" {
			return "ConfirmNote condition " + kp
		}
		if c.Present || c.Holds != nil {
			continue
		}
		if p := c.valueProblem(propMap); p != "" {
			return "ConfirmNote: " + p
		}
		if p := c.prefixProblem(propMap); p != "" {
			return "ConfirmNote: " + p
		}
		if c.effectiveDefault(s.InputSchema) == nil && !c.alwaysPassed(s.InputSchema) {
			return fmt.Sprintf("ConfirmNote condition on optional %q needs a Default (the value Arcane uses when it is absent)", c.name())
		}
	}
	return ""
}

// declaresArray reports whether a schema's type (a name or a list of names)
// admits an array.
func declaresArray(declared any) bool {
	return declaresType(declared, "array")
}

// declaresType reports whether a schema's type (a name or a list of names)
// admits the JSON type name.
func declaresType(declared any, name string) bool {
	switch t := declared.(type) {
	case string:
		return t == name
	case []string:
		return slices.Contains(t, name)
	case []any:
		return slices.Contains(t, any(name))
	}
	return false
}
