// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/google/jsonschema-go/jsonschema"

	"github.com/jmrplens/arcane-mcp/v3/internal/openapi"
)

// ParamNote is the hand-written help of one input property of an action
// (D59), top-level or nested (keyed by its path, see SchemaParams): a
// description that replaces Arcane's, or fills its absence, and an
// optional example value. It changes nothing but the property's
// description and examples, so the type, enum, format and bounds stay
// Arcane's.
type ParamNote struct {
	// Description is what the parameter means to a caller: what it holds,
	// where its value comes from (the action that lists it, in backticks),
	// its default and units. Held to the help-text rules (helpTextProblem,
	// descriptionProblem): printable ASCII without ';' (D47), at least
	// minHelpText characters, not the parameter's name restated, and for an
	// ID the action that produces it.
	Description string
	// Example is one value the parameter accepts, served as the property's
	// JSON Schema "examples". It must satisfy the property's own schema and
	// not be a placeholder (placeholderProblem). Nil for none.
	Example any
	// ExternalID is, for an ID that no action of the catalog produces (an
	// AWS access key ID, a CVE ID, an OIDC client ID), where it comes from
	// ("issued by the S3 provider with the bucket's credentials"): the
	// description then need not name an action. Held to the help-text
	// rules. Refused on a name that is not an ID, on id and ids (the
	// domain's own objects), and on an ID named after a catalog domain
	// (containerId: container.list produces it). make discovery lists every
	// one.
	ExternalID string
	// EmptyInExample is, for a required string that refuses null and that
	// Arcane ignores in the call the action's Example shows (registry.create's
	// aws* fields for a generic registry), why "" is its honest value there:
	// the one place the example rule accepts an empty string
	// (D59). Held to the help-text rules. Refused on a
	// property that is not required or not a plain string (null or leaving
	// it out is the honest value then), and when the Example does not hold
	// "" at the path, so a declaration nothing uses fails. Not served.
	EmptyInExample string
}

// HelpCatalog is what the help rules check names against: whether an
// action ID exists (an action named in backticks must) and whether a name
// is a catalog domain (an ID named after one is produced by an action of
// it, never external). A nil function skips its check.
type HelpCatalog struct {
	Action func(id string) bool
	Domain func(name string) bool
}

// CommonParamDescriptions describe top-level parameters that mean the same
// thing on every action that takes them. An action's top-level property
// without a description gets the one here, unless its overlay writes its
// own (ParamNote); a description Arcane gives is never replaced by these.
// They are held to the same rules as a ParamNote's description
// (ValidateCommonParamDescriptions).
var CommonParamDescriptions = map[string]string{
	"search": "Text to filter the results by.",
	"sort":   "Field to sort the results by.",
	"order":  "Sort direction: asc or desc.",
	"start":  "Index of the first item to return, for paging (0 is the first).",
	"limit":  "Largest number of items to return in one page.",
	"jobId":  "ID of the job, from `job.list`.",
	"runId":  "ID of one run of the job, from `job.list_runs`.",
	// The user routes /users/{userId}/... (Arcane's text: "User ID"). IDs
	// are uuid.New() (database.BaseModel, the OIDC sign-up) in v2.17.3.
	"userId": "ID of the user account (a UUID), the id of an item of `user.list` or of the answer of `user.create`.",
	// A user's display preferences, the same field on auth.profile_update,
	// user.create and user.update (Arcane v2.17.3 types/user/user.go
	// TimeFormat, applied by the web UI in formatting.ts: hour12 forced for
	// 12h and 24h, the locale's default for auto, user.create's default).
	"timeFormat": "How the web UI shows clock times for the account: 12h or 24h forces that clock, auto (what new accounts start with) follows the locale's convention.",
	// The web UI's language (user-store.svelte.ts setLocale), one of the
	// codes of frontend/project.inlang/settings.json. No handler checks it.
	"locale": "Language of the web UI for the account, one of its translation codes such as en, de, es, fr, pt-BR or zh-CN. Arcane stores the string without checking it.",
}

// ApplyParamHelp writes the action's ParamNotes into a copy of its input
// schema, then fills the top-level properties that still have no
// description from defaults, and checks the action's example call and its
// next-steps decision. known is what names in the help are checked
// against (HelpCatalog). It fails
// for a note on a parameter the action does not take, help text that
// breaks the rules, an example its schema refuses or that is a
// placeholder, and an action that declares both NextSteps and NoNextSteps.
func (s *ActionSpec) ApplyParamHelp(defaults map[string]string, known HelpCatalog) error {
	errs := s.nextStepsDecisionProblems(known)
	if s.InputSchema == nil {
		if s.Example != nil {
			errs = append(errs, fmt.Errorf("%s: Example is set, but the action takes no parameters", s.ID))
		}
		return errors.Join(errs...)
	}
	s.InputSchema = copyJSON(s.InputSchema)
	params := SchemaParams(s.InputSchema)
	noted := map[string]string{} // path of the note that wrote each node, by node
	empty := &emptyStrings{allowed: map[string]bool{}, seen: map[string]bool{}}
	for _, path := range SortedKeys(s.ParamNotes) {
		if err := s.applyNote(path, params, noted, known); err != nil {
			errs = append(errs, err)
			continue
		}
		if s.ParamNotes[path].EmptyInExample != "" {
			empty.allowed[path] = true
		}
	}
	s.applyDefaultDescriptions(params, defaults, known)
	if s.Example != nil {
		errs = append(errs, s.exampleProblems(empty)...)
	}
	for _, path := range SortedKeys(empty.allowed) {
		if !empty.seen[path] {
			errs = append(errs, fmt.Errorf(`%s: ParamNotes[%s].EmptyInExample is set, but the Example holds no "" there: remove it`, s.ID, path))
		}
	}
	return errors.Join(errs...)
}

// applyDefaultDescriptions gives each top-level parameter without a note its
// description of defaults, when it has one there and Arcane gives none or
// one that is filler.
func (s *ActionSpec) applyDefaultDescriptions(params []SchemaParam, defaults map[string]string, known HelpCatalog) {
	for _, p := range params {
		if _, noted := s.ParamNotes[p.Path]; noted || p.Nested() || defaults[p.Name] == "" {
			continue
		}
		if d := p.Description(); d == "" || FillerProblem(p.Name, d, known) != "" {
			p.Prop["description"] = defaults[p.Name]
		}
	}
}

// ServerDescribesEnvironment reports whether the server writes the
// action's environmentId description itself: the parameter is the
// environment of an /agents/{id}/... sub-resource, which defaults to
// the configured environment, or the
// optional environmentId of a hand-written action. The
// environment's own routes (environment.get, update, delete) require the
// ID and keep Arcane's text.
func (s *ActionSpec) ServerDescribesEnvironment() bool {
	if s.Operation == nil {
		// A hand-written action's optional environmentId defaults to the
		// configured environment, and its schema tag says so.
		props, _ := s.InputSchema["properties"].(map[string]any)
		_, has := props[openapi.EnvironmentProperty]
		return has && s.Handler != nil && !slices.Contains(RequiredParams(s.InputSchema), openapi.EnvironmentProperty)
	}
	for _, b := range s.Operation.Bindings {
		if b.Property == openapi.EnvironmentProperty && b.EnvironmentDefault {
			return true
		}
	}
	return false
}

// applyNote writes one note into the parameter at path.
func (s *ActionSpec) applyNote(path string, params []SchemaParam, noted map[string]string, known HelpCatalog) error {
	note := s.ParamNotes[path]
	p, ok := paramAt(params, path)
	if !ok {
		return fmt.Errorf("%s: ParamNotes describes %q, which is not a parameter of the action (%s)", s.ID, path, siblings(params, path))
	}
	key := fmt.Sprintf("%p", p.Prop)
	if other, dup := noted[key]; dup {
		return fmt.Errorf("%s: ParamNotes[%s] describes the same property as ParamNotes[%s] (a shared $defs schema): write one note", s.ID, path, other)
	}
	noted[key] = path
	if path == openapi.EnvironmentProperty && s.ServerDescribesEnvironment() {
		return fmt.Errorf("%s: ParamNotes describes environmentId, whose description the server writes (the environment a call lands on when it is left out): leave it out", s.ID)
	}
	if problem := externalIDProblem(p.Name, note.ExternalID, known); problem != "" {
		return fmt.Errorf("%s: ParamNotes[%s].ExternalID %s", s.ID, path, problem)
	}
	if problem := descriptionProblem(p.Name, note, known); problem != "" {
		return fmt.Errorf("%s: ParamNotes[%s].Description %s", s.ID, path, problem)
	}
	if problem := emptyInExampleProblem(p, note.EmptyInExample, known); problem != "" {
		return fmt.Errorf("%s: ParamNotes[%s].EmptyInExample %s", s.ID, path, problem)
	}
	p.Prop["description"] = note.Description
	if note.Example == nil {
		return nil
	}
	example, err := normalizedValue(note.Example)
	if err != nil {
		return fmt.Errorf("%s: ParamNotes[%s].Example does not encode as JSON: %w", s.ID, path, err)
	}
	if problem := servedValueProblem(example); problem != "" {
		return fmt.Errorf("%s: ParamNotes[%s].Example %s", s.ID, path, problem)
	}
	if problem := placeholderIn(s.InputSchema, p.Target, p.Name, p.Path, example, nil); problem != "" {
		return fmt.Errorf("%s: ParamNotes[%s].Example %s", s.ID, path, problem)
	}
	if err = validateAgainst(s.InputSchema, p.Prop, example); err != nil {
		return fmt.Errorf("%s: ParamNotes[%s].Example %s does not satisfy the parameter's schema: %w", s.ID, path, JSONText(example, ""), err)
	}
	p.Prop["examples"] = []any{example}
	return nil
}

// exampleProblems checks the action's example call against its schema,
// D47 and the placeholder rules, "" allowed (and recorded) where empty
// allows it.
func (s *ActionSpec) exampleProblems(empty *emptyStrings) []error {
	example, err := normalizedValue(s.Example)
	if err != nil {
		return []error{fmt.Errorf("%s: Example does not encode as JSON: %w", s.ID, err)}
	}
	var errs []error
	if problem := servedValueProblem(example); problem != "" {
		errs = append(errs, fmt.Errorf("%s: Example %s", s.ID, problem))
	}
	if problem := placeholderIn(s.InputSchema, s.InputSchema, "", "", example, empty); problem != "" {
		errs = append(errs, fmt.Errorf("%s: Example %s", s.ID, problem))
	}
	if err = validateAgainst(s.InputSchema, s.InputSchema, example); err != nil {
		errs = append(errs, fmt.Errorf("%s: Example does not satisfy the input schema: %w", s.ID, err))
	}
	return errs
}

// emptyInExampleProblem says why a note may not allow "" in the action's
// example at parameter p, or "": the reason breaks the help-text rules,
// or p is not a required string that refuses null.
func emptyInExampleProblem(p SchemaParam, reason string, known HelpCatalog) string {
	switch {
	case reason == "":
		return ""
	case !p.Required:
		return fmt.Sprintf("is set, but %s is not required: leave it out of the Example instead", p.Path)
	case p.Target["type"] != "string":
		return fmt.Sprintf("is set, but %s is not a string that refuses null (type %v): show null or a value instead", p.Path, p.Target["type"])
	}
	return helpTextProblem(reason, known)
}

// nextStepsDecisionProblems holds the action to one next-steps decision:
// NextSteps, or a NoNextSteps reason, never both, and the reason to the
// help-text rules.
func (s *ActionSpec) nextStepsDecisionProblems(known HelpCatalog) []error {
	if s.NoNextSteps == "" {
		return nil
	}
	if len(s.NextSteps) > 0 {
		return []error{fmt.Errorf("%s: declares both NextSteps and NoNextSteps: keep one", s.ID)}
	}
	if problem := helpTextProblem(s.NoNextSteps, known); problem != "" {
		return []error{fmt.Errorf("%s: NoNextSteps %s", s.ID, problem)}
	}
	return nil
}

// ValidateCommonParamDescriptions holds the common defaults to the rules
// of a hand-written description.
func ValidateCommonParamDescriptions(defaults map[string]string, known HelpCatalog) error {
	var errs []error
	for _, name := range SortedKeys(defaults) {
		if problem := descriptionProblem(name, ParamNote{Description: defaults[name]}, known); problem != "" {
			errs = append(errs, fmt.Errorf("CommonParamDescriptions[%s] %s", name, problem))
		}
	}
	return errors.Join(errs...)
}

// paramAt returns the parameter at path.
func paramAt(params []SchemaParam, path string) (SchemaParam, bool) {
	for _, p := range params {
		if p.Path == path {
			return p, true
		}
	}
	return SchemaParam{}, false
}

// siblings names the parameters next to path, for an error about a path
// the action does not have: those under the same parent when the parent
// exists, else the top-level ones.
func siblings(params []SchemaParam, path string) string {
	parent := path[:strings.LastIndex(path, ".")+1]
	var names []string
	for _, p := range params {
		rest, ok := strings.CutPrefix(p.Path, parent)
		if ok && !strings.ContainsAny(rest, ".[{") {
			names = append(names, p.Path)
		}
	}
	if len(names) == 0 && parent != "" {
		return siblings(params, "")
	}
	if len(names) == 0 {
		return "it takes none"
	}
	return "it takes " + strings.Join(names, ", ")
}

// validateAgainst validates v against node, a schema inside root (so a
// "$ref" to root's "$defs" resolves), with the validator the dispatcher
// uses for a call's arguments. Only the "$defs" node reaches are attached:
// decoding and resolving every definition of a large action for each of
// its notes made building the catalog grow with notes times definitions
// (seconds under -race once a few domains had their help).
//
// The outcome is a function of the schema and the value alone (both
// callers pass the value as normalizedValue decodes it), so it is
// kept per process by their encoding: every catalog build after the first
// (each test that starts a server builds one) skips the decoding and
// resolving.
func validateAgainst(root, node map[string]any, v any) error {
	sub := copyJSON(node)
	if defs := reachableDefs(root, node); len(defs) > 0 {
		sub["$defs"] = defs
	}
	key, keyErr := validationKey(sub, v)
	if keyErr == nil {
		if cached, ok := validationCache.Load(key); ok {
			outcome, _ := cached.(validationOutcome)
			return outcome.err
		}
	}
	err := validateFresh(sub, v)
	if keyErr == nil {
		validationCache.Store(key, validationOutcome{err: err})
	}
	return err
}

// validationCache holds validateAgainst's outcomes by validationKey.
var validationCache sync.Map // [sha256.Size]byte -> validationOutcome

// validationOutcome is one cached result of validateAgainst (nil err: valid).
type validationOutcome struct{ err error }

// validationKey identifies a schema and a value by the SHA-256 of their
// JSON encoding (map keys sorted by encoding/json, so equal content gives
// equal keys).
func validationKey(schema map[string]any, v any) ([sha256.Size]byte, error) {
	raw, err := json.Marshal([]any{schema, v})
	if err != nil {
		return [sha256.Size]byte{}, fmt.Errorf("encode: %w", err)
	}
	return sha256.Sum256(raw), nil
}

// validateFresh decodes, resolves and applies schema to v.
func validateFresh(schema map[string]any, v any) error {
	sch, err := SchemaFromMap(schema)
	if err != nil {
		return err
	}
	resolved, err := sch.Resolve(&jsonschema.ResolveOptions{ValidateDefaults: false})
	if err != nil {
		return fmt.Errorf("resolve: %w", err)
	}
	return resolved.Validate(v) //nolint:wrapcheck // the caller says what was validated
}

// reachableDefs returns the definitions of root's "$defs" that node refers
// to, directly or through other definitions ("#/$defs/<name>" references).
// A reference to a definition root does not have is left for the resolver
// to refuse.
func reachableDefs(root, node map[string]any) map[string]any {
	defs, _ := root["$defs"].(map[string]any)
	r := defsReached{defs: defs, reached: map[string]any{}}
	r.walk(node)
	return r.reached
}

// defsReached is a walk of a schema that collects the definitions it
// refers to: those the document has, and those reached so far.
type defsReached struct {
	defs, reached map[string]any
}

// walk follows the references in v, a schema or a part of one.
func (r defsReached) walk(v any) {
	switch t := v.(type) {
	case map[string]any:
		for k, x := range t {
			if k == "$defs" {
				continue // reached through references only
			}
			if name, isRef := definitionRef(k, x); isRef {
				r.reach(name)
			} else {
				r.walk(x)
			}
		}
	case []any:
		for _, x := range t {
			r.walk(x)
		}
	}
}

// reach takes in the definition name and those it refers to, once.
func (r defsReached) reach(name string) {
	def, defined := r.defs[name]
	if _, seen := r.reached[name]; seen || !defined {
		return
	}
	r.reached[name] = def
	r.walk(def)
}

// definitionRef is the name of the definition that a schema's member k with
// the value v refers to ("$ref": "#/$defs/<name>"), when it refers to one.
func definitionRef(k string, v any) (name string, ok bool) {
	ref, isString := v.(string)
	if k != "$ref" || !isString {
		return "", false
	}
	return strings.CutPrefix(ref, "#/$defs/")
}

// servedValueProblem says why a value, encoded as JSON, cannot be served
// (D47), or "".
func servedValueProblem(v any) string {
	raw, _ := json.Marshal(v) //nolint:errchkjson // a value normalizedValue decoded encodes again
	if p := servedTextProblem(string(raw)); p != "" {
		return "encoded as " + string(raw) + " " + p
	}
	return ""
}

// normalizedValue is v as JSON decodes it (numbers as float64, slices as
// []any), so a Go literal in an overlay compares as a call's argument does.
func normalizedValue(v any) (any, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("encode: %w", err)
	}
	var out any
	_ = json.Unmarshal(raw, &out) // what Marshal wrote decodes
	return out, nil
}

// copyJSON copies a decoded JSON object, so a schema shared between
// actions is not changed for all of them.
func copyJSON(m map[string]any) map[string]any {
	out, _ := copyAny(m).(map[string]any)
	return out
}

func copyAny(v any) any {
	switch t := v.(type) {
	case map[string]any:
		if t == nil {
			return v // keep a nil object nil (it encodes as null)
		}
		out := make(map[string]any, len(t))
		for k, x := range t {
			out[k] = copyAny(x)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, x := range t {
			out[i] = copyAny(x)
		}
		return out
	default:
		return v
	}
}
