// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"fmt"
	"net/url"
	"slices"
	"strconv"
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
	// Lists names the list parameters whose every value the note names after
	// Text, in this order ("environmentIds: \"a\", \"0\"."), so the user
	// approves the values themselves and not "[2 items]"
	// (system.upgrade_job_start, plugin.install). A list the call leaves out
	// is not named, and one it sends empty is named as empty: the two can
	// differ (an empty backgroundPermissions still turns a plugin's hooks
	// on).
	Lists []string
	// Values names the scalar parameters the note repeats after Text and
	// before Lists, in this order (`registryUrl: "https://...".`), each when
	// the call gives it. The question names at most maxTargetParams
	// arguments and cuts each to maxTargetValue characters, so a parameter
	// that decides what is approved (where plugin.install takes the code
	// from) could stay out of it or lose its end. Not for a credential, file
	// contents or a webhook's URL, whose value is never shown.
	Values []string
}

// maxNamedValue bounds a value of ConfirmNote.Values and each entry of
// ConfirmNote.Lists. A valid host name (at
// most 253 characters) with its scheme and port, and a SHA-256, are always
// shown whole.
const maxNamedValue = 300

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

// withValues is Text followed by each parameter of Values the call gives
// and then, for each parameter of Lists the call gives a list, by every value
// of that list. Each is shown by namedValue, an entry of a list as a string.
func (n *ConfirmNote) withValues(args map[string]any) string {
	parts := []string{n.Text}
	for _, name := range n.Values {
		if v := args[name]; v != nil {
			parts = append(parts, name+": "+namedValue(v)+".")
		}
	}
	for _, name := range n.Lists {
		list, ok := args[name].([]any)
		if !ok {
			continue
		}
		values := "(empty list)"
		if len(list) > 0 {
			shown := make([]string, 0, len(list))
			for _, v := range list {
				shown = append(shown, namedValue(scalarString(v)))
			}
			values = strings.Join(shown, ", ")
		}
		parts = append(parts, name+": "+values+".")
	}
	return strings.Join(parts, " ")
}

// namedValue shows a value of ConfirmNote.Values or Lists so that it reads as what
// Arcane gets: quoted in ASCII, which shows a look-alike letter of another
// alphabet as its code point, and cut only after maxNamedValue characters. It
// says when characters were left out, at the end or because they are control,
// bidirectional or invisible ones. A URL loses its login, never its host.
func namedValue(v any) string {
	s, ok := v.(string)
	if !ok {
		return describeValue("", v)
	}
	var notes []string
	shown := NormalizeText(s)
	if shown != s {
		notes = append(notes, "without its control or invisible characters")
	}
	shown = hideLoginKeepHost(shown)
	if r := []rune(shown); len(r) > maxNamedValue {
		shown = string(r[:maxNamedValue])
		notes = append(notes, fmt.Sprintf("the first %d of %d characters", maxNamedValue, len(r)))
	}
	quoted := strconv.QuoteToASCII(shown)
	if len(notes) > 0 {
		quoted += " (" + strings.Join(notes, ", ") + ")"
	}
	return quoted
}

// hideLoginKeepHost is hideInText, but a URL whose last "@" stands after its
// host (doubtfulLogin) keeps the scheme and host a connection to it uses:
// https://evil.example:443/x@good.example reads https://evil.example:443/(hidden).
// Without a login it keeps the path too, up to the segment with the "@", since
// on a shared host the path says whose address it is. With one, the path can
// be the rest of a password, and nothing of it is shown. A URL that does not
// parse, which nothing can connect to, stays hidden.
func hideLoginKeepHost(s string) string {
	u, err := url.Parse(s)
	if err != nil || u.Scheme == "" || u.Host == "" || !doubtfulLogin.MatchString(s) {
		return hideInText(s)
	}
	path := "/"
	if u.User == nil {
		path = u.EscapedPath()
		if before, _, found := strings.Cut(path, "@"); found {
			path = before[:strings.LastIndex(before, "/")+1]
		} else if u.RawQuery != "" {
			path += "?"
		} else {
			path += "#"
		}
	}
	return u.Scheme + "://" + u.Host + path + hiddenValue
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
	if p := s.namedParamsProblem(n); p != "" {
		return p
	}
	for _, c := range n.When {
		if p := s.noteConditionProblem(c); p != "" {
			return p
		}
	}
	return ""
}

// noteConditionProblem checks one condition of ConfirmNote.When against the
// input schema, as conditionProblem does one of DestructiveWhen.
func (s *ActionSpec) noteConditionProblem(c DestructiveCondition) string {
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
		return ""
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
	return ""
}

// namedParamsProblem checks the parameters n repeats: Values names scalars
// whose value may be shown, Lists names lists.
func (s *ActionSpec) namedParamsProblem(n *ConfirmNote) string {
	for _, name := range n.Values {
		prop, ok := propertyOf(s.InputSchema, name)
		propMap, _ := prop.(map[string]any)
		if !ok || !declaresScalar(propMap["type"]) {
			return fmt.Sprintf("ConfirmNote Values %q, which is not a scalar parameter", name)
		}
		if secretName(name) || contentName(name) || webhookURLName(name) {
			return fmt.Sprintf("ConfirmNote Values %q, whose value is never shown", name)
		}
	}
	for _, name := range n.Lists {
		prop, ok := propertyOf(s.InputSchema, name)
		propMap, _ := prop.(map[string]any)
		if !ok || !declaresArray(propMap["type"]) {
			return fmt.Sprintf("ConfirmNote Lists %q, which is not a list parameter", name)
		}
	}
	return ""
}

// declaresArray reports whether a schema's type (a name or a list of names)
// admits an array.
func declaresArray(declared any) bool {
	return declaresType(declared, "array")
}

// declaresScalar reports whether a schema's type (a name or a list of names)
// admits a string, a number or a boolean and neither an array nor an object.
func declaresScalar(declared any) bool {
	return !declaresType(declared, "array") && !declaresType(declared, "object") &&
		slices.ContainsFunc([]string{"string", "integer", "number", "boolean"}, func(name string) bool {
			return declaresType(declared, name)
		})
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
