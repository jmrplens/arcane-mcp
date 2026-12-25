// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package toolutil holds what every tool surface shares: the ActionSpec model
// each catalog action is declared with, the executor that turns validated
// arguments into an Arcane request, result shaping, and the safety rules
// (confirmation, read-only, safe mode).
package toolutil

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/openapi"
)

// Deps is what a handler needs at call time.
type Deps struct {
	Client *arcane.Client
	// EnvironmentID fills environmentId when the caller omits it.
	EnvironmentID string
	// MaxDownloadBytes caps downloads and collected stream output.
	MaxDownloadBytes int64
	// Credential says where Client's Arcane credential comes from: the
	// operator's (default), or an HTTP client's own key; error hints name
	// it.
	Credential CredentialSource
	// Version reports the instance's Arcane version, for actions newer
	// than the oldest release the catalog's history covers (D49); nil
	// means unknown, which never refuses a call.
	Version InstanceVersion
	// Instance is the instance's name in ARCANE_URL, "" for an unnamed
	// one; messages about its version name it.
	Instance string
}

// Handler executes one action with arguments already validated against the
// action's input schema.
type Handler func(ctx context.Context, deps *Deps, spec *ActionSpec, args map[string]any) (*Result, error)

// Result is what an action returns, independent of the surface.
type Result struct {
	// Data is the structured value: an object, published as
	// structuredContent and rendered as text.
	Data map[string]any
	// Text replaces the default rendering of Data, when set.
	Text string
	// Extra holds additional content blocks (downloaded files).
	Extra []mcp.Content
}

// ActionSpec is the canonical declaration of one catalog action. Every
// surface is a projection of these declarations, never a parallel
// registration.
type ActionSpec struct {
	// ID is the canonical "domain.action" identifier.
	ID     string
	Domain string
	Action string
	// OperationID is the Arcane OpenAPI operationId, or the id of the route
	// in api/extra-routes.yaml for routes outside the OpenAPI document.
	OperationID string
	// Method and Path describe the Arcane route, for previews and docs.
	Method string
	Path   string
	// Since is the first Arcane release that serves the action's route
	// ("v2.17.0"), or "" when it is at or before the oldest release the
	// history covers (api/since.yaml, D49). A call to an instance known to
	// run an older release is refused before Arcane is called (see
	// SinceRefusal).
	Since string
	// Access is what Arcane requires of the caller's credential for the
	// action (D59), set by the catalog from api/permissions.yaml and
	// api/permission-notes.yaml, never by an overlay.
	Access Access

	Title       string
	Description string
	// Usage is short guidance on when to use this action rather than a
	// neighbor.
	Usage          string
	Aliases        []string
	Tags           []string
	RelatedActions []string

	// Mutating marks an action that changes state; read-only mode removes
	// it and safe mode previews it.
	Mutating bool
	// Destructive marks an action that deletes or irreversibly changes
	// state; it requires explicit confirmation. Implies Mutating. With
	// DestructiveWhen it means "can be destructive": the tool keeps its
	// destructiveHint and confirm parameter, and each call is judged by
	// DestructiveFor.
	Destructive bool
	// DestructiveWhen narrows Destructive to the calls whose arguments
	// match one of its conditions, for one route that mixes destructive
	// and harmless calls (podman_pod.lifecycle: kill destroys, start does
	// not). Empty means every call is destructive. See DestructiveFor.
	DestructiveWhen []DestructiveCondition
	// ConfirmCheck, when set, reads Arcane to judge the calls whose
	// arguments cannot say whether they destroy, before they run without a
	// confirmation (see ConfirmCheck). DestructiveFor does not know it: it
	// judges the arguments alone.
	ConfirmCheck *ConfirmCheck
	// ConfirmNote, when set, is shown to the user with the confirmation of
	// a destructive call (see ConfirmNote).
	ConfirmNote *ConfirmNote
	Idempotent  bool
	// ArgsCheck, when set, refuses arguments the input schema accepts and
	// this server must not send, with a reason that ends without a period
	// (plugin.call's method $api). Dispatch runs it with the argument
	// validation, so such a call is refused before a confirmation question
	// or a safe-mode preview.
	ArgsCheck func(args map[string]any) error
	// ArgumentRefusals are the 401 answers Arcane gives this route for an
	// argument the caller passed rather than for the request's credentials,
	// told apart by Arcane's own wording (auth.change_password's "Current
	// password is incorrect"). Such an answer gets the refusal's hint in
	// place of the one that names the server's credentials. See
	// ArgumentRefusal.
	ArgumentRefusals []ArgumentRefusal

	// Rendering tunes the Markdown text of the action's results (the columns
	// of a list, the key fields of an object); empty means the heuristics.
	Rendering RenderHint
	// NextSteps are known follow-ups of a successful call, one short
	// sentence each, written first in the result text's "Next steps"
	// section, before the related actions; an action named in backticks
	// (`project.redeploy`) is spelled for the calling surface and the
	// sentence is dropped when that action is not served. Never part of the
	// structured content.
	NextSteps []string
	// NoNextSteps is why the action has no NextSteps: its result hands the
	// caller nothing to follow (D59). An action declares one or the other,
	// never both. Not served.
	NoNextSteps string

	// ParamNotes are the hand-written descriptions (and examples) of the
	// action's parameters, keyed by parameter path (SchemaParams), written
	// into InputSchema when the catalog is built (ApplyParamHelp, D59).
	ParamNotes map[string]ParamNote
	// Example is one call's arguments, as a model would pass them: it must
	// satisfy InputSchema (a test holds every one to it) and is served with
	// the action in find results, arcane://tools/{id} and the reference.
	// Nil for none.
	Example map[string]any

	// OutputSchema is the relaxed JSON Schema of the action's
	// structuredContent (output.go): the operation's for the generic
	// executor's JSON answers, otherwise the shape arcane-mcp builds. Set by
	// the catalog (internal/tools), never by an overlay; every catalog
	// action has one (D59).
	OutputSchema map[string]any

	// ResourceLink, when set, is the data resource that serves the same
	// object: a successful call ends with a resource_link to it (see
	// ResourceLinkTemplate). Set by the catalog from internal/resources,
	// never by an overlay.
	ResourceLink *ResourceLinkTemplate

	// Operation is the OpenAPI operation the generic executor uses. Nil for
	// actions with a hand-written Handler and InputSchema.
	Operation *openapi.Operation
	// InputSchema is the JSON Schema of the action's arguments.
	InputSchema map[string]any
	// Handler runs the action. Nil means the generic REST executor.
	Handler Handler
}

// Validate reports whether the declaration is coherent.
func (s *ActionSpec) Validate() error {
	problem := s.idProblem()
	if problem == "" {
		problem = s.declarationProblem()
	}
	if problem == "" {
		return nil
	}
	id := s.ID
	if id == "" {
		id = "(unnamed)"
	}
	return fmt.Errorf("%s: %s", id, problem)
}

// idProblem describes what is wrong with the ID, domain and action, or
// returns "".
func (s *ActionSpec) idProblem() string {
	if s.Domain == "" || s.Action == "" {
		return "domain and action are required"
	}
	if s.ID != s.Domain+"."+s.Action {
		return fmt.Sprintf("ID must be %q", s.Domain+"."+s.Action)
	}
	for _, r := range s.ID {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '_' && r != '.' {
			return "ID may contain only lowercase letters, digits, underscore and one dot"
		}
	}
	if strings.Count(s.ID, ".") != 1 {
		return "ID must contain exactly one dot"
	}
	return ""
}

// declarationProblem describes what is wrong with the rest of the
// declaration, or returns "".
func (s *ActionSpec) declarationProblem() string {
	switch {
	case s.OperationID == "":
		return "OperationID is required: it links the action to the Arcane route it covers"
	case s.Title == "" || s.Description == "":
		return "Title and Description are required"
	case s.Destructive && !s.Mutating:
		return "Destructive implies Mutating"
	case s.Handler == nil && s.Operation == nil:
		return "either Operation (generic executor) or Handler is required"
	case s.InputSchema == nil:
		return "InputSchema is required"
	}
	if t, _ := s.InputSchema["type"].(string); t != "object" {
		return "InputSchema must be an object schema"
	}
	if p := s.destructiveWhenProblem(); p != "" {
		return p
	}
	if p := s.confirmCheckProblem(); p != "" {
		return p
	}
	if p := s.argumentRefusalsProblem(); p != "" {
		return p
	}
	return s.confirmNoteProblem()
}

// Run executes the action.
func (s *ActionSpec) Run(ctx context.Context, deps *Deps, args map[string]any) (*Result, error) {
	if s.Handler != nil {
		return s.Handler(ctx, deps, s, args)
	}
	return ExecuteREST(ctx, deps, s, args)
}

// ArgumentRefusal is one 401 a route answers for what the caller passed
// (ActionSpec.ArgumentRefusals). The request's credentials were accepted
// before Arcane judged the argument, so the usual hint, which blames them,
// would send the user to the wrong place.
type ArgumentRefusal struct {
	// Detail is Arcane's wording of the refusal, compared exactly (after
	// trimming spaces) with the answer's problem detail or envelope
	// message, so another 401 of the route, such as an expired key, keeps
	// the credential hint.
	Detail string
	// Hint is the next step shown after "Hint: ", printable ASCII without
	// ';' (D47).
	Hint string
}

// argumentRefusalHint returns the hint of the refusal whose Detail an
// Arcane 401 carries, or "".
func (s *ActionSpec) argumentRefusalHint(ae *arcane.APIError) string {
	for _, r := range s.ArgumentRefusals {
		if ae.Says(r.Detail) {
			return "\nHint: " + r.Hint
		}
	}
	return ""
}

// finalUnauthorized is the wording of the action's argument refusals,
// which the client answers without renewing a session and replaying.
func (s *ActionSpec) finalUnauthorized() []string {
	if len(s.ArgumentRefusals) == 0 {
		return nil
	}
	out := make([]string, 0, len(s.ArgumentRefusals))
	for _, r := range s.ArgumentRefusals {
		out = append(out, r.Detail)
	}
	return out
}

// argumentRefusalsProblem checks each refusal: a Detail to match and a
// Hint that can be served.
func (s *ActionSpec) argumentRefusalsProblem() string {
	for _, r := range s.ArgumentRefusals {
		if strings.TrimSpace(r.Detail) != r.Detail || r.Detail == "" {
			return fmt.Sprintf("ArgumentRefusals Detail %q must be Arcane's wording, not empty and without spaces around it", r.Detail)
		}
		if p := servedTextProblem(r.Hint); p != "" {
			return fmt.Sprintf("ArgumentRefusals Hint for %q %s", r.Detail, p)
		}
	}
	return ""
}

// ErrConfirmationRequired is returned when a destructive action is called
// without confirm=true.
var ErrConfirmationRequired = errors.New("confirmation required")

// DestructiveCondition is one argument value that makes a call of a
// conditionally destructive action destructive (ActionSpec.DestructiveWhen).
type DestructiveCondition struct {
	// Param is the argument, a top-level property of the input schema.
	Param string
	// Values are the argument values that destroy. Strings compare after
	// trimming and case-folding (Arcane's enums are lower case, a model may
	// send "Kill"); booleans and numbers compare as JSON values.
	Values []any
	// Default is the value Arcane uses when the argument is absent (Podman's
	// replace=false, dryRun=false), so an absent argument is judged as that
	// value. Nil means the schema's own default, if any; with neither, an
	// absent argument matches nothing.
	Default any
	// Present makes the condition met by passing the argument at all,
	// whatever its value, null included: for a list that replaces state
	// whenever it is sent (group.update's memberUserIds, Arcane v3.2.0),
	// where no value can be compared. It takes no Values, Prefix or Default.
	Present bool
	// Prefix makes the condition met by a string argument that starts with
	// it, after trimming and without regard to letter case (as Values
	// compare): for a family of IDs one value cannot name, such as the
	// gitops-sync:<syncId> children of job.run (Arcane v3.2.1 tells them
	// apart with a case-sensitive strings.HasPrefix, so folding only asks
	// more often, never less). It takes no Values; Default, when given, is
	// judged by the prefix too. An argument that is not a string cannot be
	// compared and counts as destructive.
	Prefix string
	// Key, when set, names a property of the object argument Param, such
	// as a setting key in the body of settings.environment_update (a map of
	// key to value): the condition judges that property as it judges a
	// top-level argument, with the same Values, Default, Present and
	// Prefix, against the property's own schema (Param's properties[Key],
	// else its additionalProperties schema). Param left out or null leaves
	// the property absent. A Param of another type cannot be looked into
	// and counts as destructive. Keys compare exactly, as Arcane reads a
	// JSON object. Key holds letters, digits, '_' and '-' only, so the texts
	// that name it (Param.Key) stay printable ASCII without ';' (D47).
	Key string
	// Holds, when set, decides the condition by code from the argument's
	// value (nil when it is absent), for a fact about the value that no
	// list of values can state: a podman_quadlet name ending in .kube. A
	// value it cannot read must still count as destructive (fail safe), and
	// Says must stay true of it. When Holds(nil) is true the texts add "or
	// is absent". It takes no Values, Default, Present, Prefix or Key, and
	// needs Says.
	Holds func(v any) bool
	// Says describes what Holds tests, in the texts that list destructive
	// calls, after the argument's name ("name ends in .kube"): printable
	// ASCII without ';' (D47).
	Says string
}

// DestructiveFor reports whether a call with args is destructive: never for
// an action that is not Destructive, always for one without
// DestructiveWhen, and otherwise when any condition matches. It fails
// safe: an argument of a type a condition cannot compare (an object, a
// list) or, for a parameter with an enum, a value outside that enum counts
// as destructive. args are the validated arguments (without confirm).
func (s *ActionSpec) DestructiveFor(args map[string]any) bool {
	if !s.Destructive {
		return false
	}
	if len(s.DestructiveWhen) == 0 {
		return true
	}
	for _, c := range s.DestructiveWhen {
		if c.matchesArg(args, s.InputSchema) {
			return true
		}
	}
	return false
}

// ConditionallyDestructive reports an action whose calls are destructive
// only for some arguments (DestructiveWhen).
func (s *ActionSpec) ConditionallyDestructive() bool {
	return s.Destructive && len(s.DestructiveWhen) > 0
}

// DestructiveWhenText describes the destructive calls in words, for usage
// text and error messages ("action is kill or replace is true"), the ones a
// ConfirmCheck finds included, or "" for an action whose calls are all
// destructive (or none).
func (s *ActionSpec) DestructiveWhenText() string {
	if !s.ConditionallyDestructive() {
		return ""
	}
	text := conditionsText(s.DestructiveWhen, s.InputSchema)
	if s.ConfirmCheck != nil {
		text += ", or " + s.ConfirmCheck.text(s.InputSchema)
	}
	return text
}

// conditionsText describes conditions of which one is enough.
func conditionsText(conditions []DestructiveCondition, schema map[string]any) string {
	parts := make([]string, 0, len(conditions))
	for _, c := range conditions {
		parts = append(parts, c.text(schema))
	}
	return strings.Join(parts, " or ")
}

// metDestructiveWhenText is DestructiveWhenText limited to the conditions
// a call with args meets, for the refusal of that call, so it names the
// reason the call asks and not another one ("" when none is met). A
// condition met only because the value cannot be compared (it fails safe)
// says so, rather than claim a value the call does not have.
func (s *ActionSpec) metDestructiveWhenText(args map[string]any) string {
	if !s.ConditionallyDestructive() {
		return ""
	}
	var parts []string
	for _, c := range s.DestructiveWhen {
		if !c.matchesArg(args, s.InputSchema) {
			continue
		}
		// Key conditions on one argument that is not an object say the
		// same: once is enough.
		if text := c.metText(args, s.InputSchema); !slices.Contains(parts, text) {
			parts = append(parts, text)
		}
	}
	return strings.Join(parts, " or ")
}

// metText describes a condition a call with args meets: as text does, or,
// when the call meets it only by failing safe, what the check could not
// read.
func (c DestructiveCondition) metText(args, schema map[string]any) string {
	v, _, opaque := c.value(args)
	switch {
	case opaque:
		return c.Param + " is not an object this check can look into"
	case c.Holds != nil || c.Present || v == nil:
		return c.text(schema)
	}
	if propMap, _ := c.schemaOf(schema); c.uncomparable(v, propMap) {
		return c.name() + " holds a value this check cannot compare"
	}
	return c.text(schema)
}

// metArguments names the arguments the DestructiveWhen conditions a call
// with args meets judge, and for an object argument the keys they judge,
// for the confirmation question to show them first.
func (s *ActionSpec) metArguments(args map[string]any) (params []string, keys map[string][]string) {
	if !s.ConditionallyDestructive() {
		return nil, nil
	}
	keys = map[string][]string{}
	for _, c := range s.DestructiveWhen {
		if !c.matchesArg(args, s.InputSchema) {
			continue
		}
		if !slices.Contains(params, c.Param) {
			params = append(params, c.Param)
		}
		if c.Key != "" {
			// Two met conditions on one key list it twice, which the
			// question's slices.Contains reads the same.
			keys[c.Param] = append(keys[c.Param], c.Key)
		}
	}
	return params, keys
}

// text describes one condition in words (see DestructiveWhenText).
func (c DestructiveCondition) text(schema map[string]any) string {
	name := c.name()
	if c.Holds != nil {
		part := name + " " + c.Says
		if c.Holds(nil) {
			part += " or is absent"
		}
		return part
	}
	if c.Present {
		return name + " is passed"
	}
	if c.Prefix != "" {
		// Quoted: a prefix ending in ':' would otherwise run into the
		// colon the description puts after this text.
		part := name + ` starts with "` + c.Prefix + `"`
		if c.absentMatches(schema) {
			part += " or is absent"
		}
		return part
	}
	vals := make([]string, 0, len(c.Values)+1)
	for _, v := range c.Values {
		vals = append(vals, scalarString(v))
	}
	if c.absentMatches(schema) {
		vals = append(vals, "absent")
	}
	return name + " is " + strings.Join(vals, " or ")
}

// name is how the texts name the argument a condition judges: Param, or
// Param.Key for a property of an object argument.
func (c DestructiveCondition) name() string {
	if c.Key == "" {
		return c.Param
	}
	return c.Param + "." + c.Key
}

// value returns the argument a condition judges and whether the call
// passed it. opaque reports a Param that is not an object, which a Key
// cannot look into.
func (c DestructiveCondition) value(args map[string]any) (v any, present, opaque bool) {
	v, present = args[c.Param]
	if c.Key == "" {
		return v, present, false
	}
	if v == nil {
		return nil, false, false
	}
	obj, ok := v.(map[string]any)
	if !ok {
		return nil, false, true
	}
	v, present = obj[c.Key]
	return v, present, false
}

// schemaOf returns the schema of the argument a condition judges (Param's
// property, or with Key the schema that property gives the key) and
// whether the declaration has one.
func (c DestructiveCondition) schemaOf(schema map[string]any) (map[string]any, bool) {
	prop, ok := propertyOf(schema, c.Param)
	propMap, _ := prop.(map[string]any)
	if !ok || c.Key == "" {
		return propMap, ok
	}
	return keySchema(propMap, c.Key)
}

// keySchema is the schema an object schema gives one of its keys: the
// declared property, else additionalProperties when it is a schema. An
// object that declares neither takes any key (an empty schema). One that
// declares properties but not that key, without an additionalProperties
// schema, has none: a misspelled key would otherwise never match.
func keySchema(obj map[string]any, key string) (map[string]any, bool) {
	if prop, ok := propertyOf(obj, key); ok {
		propMap, _ := prop.(map[string]any)
		return propMap, true
	}
	if extra, ok := obj["additionalProperties"].(map[string]any); ok {
		return extra, true
	}
	if _, declared := obj["properties"]; declared || obj["additionalProperties"] == false {
		return nil, false
	}
	return map[string]any{}, true
}

// alwaysPassed reports an argument the schema requires: Param required
// and, with Key, the key required by Param's own schema too.
func (c DestructiveCondition) alwaysPassed(schema map[string]any) bool {
	if !slices.Contains(RequiredParams(schema), c.Param) {
		return false
	}
	if c.Key == "" {
		return true
	}
	prop, _ := propertyOf(schema, c.Param)
	propMap, _ := prop.(map[string]any)
	return slices.Contains(RequiredParams(propMap), c.Key)
}

// effectiveDefault is the value an absent argument is judged as: Default,
// else the schema's default, else nil (an absent argument matches nothing).
func (c DestructiveCondition) effectiveDefault(schema map[string]any) any {
	if c.Default != nil {
		return c.Default
	}
	propMap, _ := c.schemaOf(schema)
	return propMap["default"]
}

// absentMatches reports a condition that leaving the argument out meets
// (dryRun false by default): the texts then say "or absent". It is the
// judgement DestructiveFor makes of an absent argument, fail-safe cases
// included, so the text never says less than the check does.
func (c DestructiveCondition) absentMatches(schema map[string]any) bool {
	return c.matches(nil, schema)
}

// hasPrefix reports whether s, trimmed, starts with Prefix without regard
// to letter case.
func (c DestructiveCondition) hasPrefix(s string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(s)), strings.ToLower(c.Prefix))
}

// matchesArg is matches for the call's arguments: a Present condition is
// met by the argument being passed at all, null included, and a Key
// condition whose Param is not an object fails safe.
func (c DestructiveCondition) matchesArg(args, schema map[string]any) bool {
	v, present, opaque := c.value(args)
	switch {
	case opaque:
		return true // cannot look into it: fail safe
	case c.Present:
		return present
	}
	return c.matches(v, schema)
}

func (c DestructiveCondition) matches(v any, schema map[string]any) bool {
	if c.Holds != nil {
		return c.Holds(v)
	}
	propMap, _ := c.schemaOf(schema)
	if v == nil {
		v = c.effectiveDefault(schema)
		if v == nil {
			return false
		}
	}
	if c.uncomparable(v, propMap) {
		return true // fail safe
	}
	if c.Prefix != "" {
		s, _ := v.(string) // uncomparable refused any other value
		return c.hasPrefix(s)
	}
	return slices.ContainsFunc(c.Values, func(d any) bool { return sameValue(d, v) })
}

// uncomparable reports a value a condition cannot compare, which counts as
// destructive: one that is not a scalar, not of the declared type, outside
// the declared enum, or not a string for a Prefix condition.
func (c DestructiveCondition) uncomparable(v any, propMap map[string]any) bool {
	switch v.(type) {
	case string, bool, float64, int, int64:
	default:
		return true
	}
	if !fitsType(v, propMap["type"]) {
		return true
	}
	if enum, ok := propMap["enum"].([]any); ok && !slices.ContainsFunc(enum, func(e any) bool { return sameValue(e, v) }) {
		return true
	}
	_, isString := v.(string)
	return c.Prefix != "" && !isString
}

// sameValue compares two scalar argument values: strings trimmed and
// case-folded, numbers numerically, booleans exactly.
func sameValue(a, b any) bool {
	as, aIsString := a.(string)
	bs, bIsString := b.(string)
	if aIsString || bIsString {
		return aIsString && bIsString && strings.EqualFold(strings.TrimSpace(as), strings.TrimSpace(bs))
	}
	af, aNum := number(a)
	bf, bNum := number(b)
	if aNum || bNum {
		return aNum && bNum && af == bf
	}
	return a == b
}

func number(v any) (float64, bool) {
	switch t := v.(type) {
	case float64:
		return t, true
	case int:
		return float64(t), true
	case int64:
		return float64(t), true
	}
	return 0, false
}

// destructiveWhenProblem checks DestructiveWhen against the declaration:
// it needs Destructive, and each condition a schema property, values, and
// values the property's enum allows (so a typo cannot silently disable
// confirmation).
func (s *ActionSpec) destructiveWhenProblem() string {
	if len(s.DestructiveWhen) == 0 {
		return ""
	}
	if !s.Destructive {
		return "DestructiveWhen needs Destructive (it narrows which calls are destructive)"
	}
	for _, c := range s.DestructiveWhen {
		if p := s.conditionProblem(c); p != "" {
			return p
		}
	}
	return ""
}

// destructiveWhenPrefix opens the problem of a condition that conditionProblem
// checks: the declaration's field, before what is wrong with it.
const destructiveWhenPrefix = "DestructiveWhen "

// conditionProblem checks one condition of DestructiveWhen, or of a
// ConfirmCheck's When, against the input schema.
func (s *ActionSpec) conditionProblem(c DestructiveCondition) string {
	if _, ok := propertyOf(s.InputSchema, c.Param); !ok {
		return fmt.Sprintf("DestructiveWhen names %q, which is not a parameter", c.Param)
	}
	if p := c.shapeProblem(); p != "" {
		return destructiveWhenPrefix + p
	}
	propMap, kp := c.keyProblem(s.InputSchema)
	if kp != "" {
		return destructiveWhenPrefix + kp
	}
	if c.Present || c.Holds != nil {
		return ""
	}
	if p := c.valueProblem(propMap); p != "" {
		return p
	}
	if p := c.prefixProblem(propMap); p != "" {
		return destructiveWhenPrefix + p
	}
	// An optional argument Arcane gives a value when it is absent must
	// say which (Default, or the schema's default), so absence is judged
	// as Arcane treats it rather than as "matches nothing".
	if !c.alwaysPassed(s.InputSchema) && c.effectiveDefault(s.InputSchema) == nil {
		return fmt.Sprintf("DestructiveWhen on optional %q needs a Default (the value Arcane uses when it is absent)", c.name())
	}
	return ""
}

// shapeProblem checks which fields a condition sets, the same for
// DestructiveWhen and ConfirmNote.When: Holds takes Says and nothing else,
// Present takes no Values, Prefix or Default, Prefix takes no Values, any
// other condition lists Values, and a Key keeps to the characters the texts
// can serve.
func (c DestructiveCondition) shapeProblem() string {
	if c.Holds != nil || c.Says != "" {
		return c.holdsProblem()
	}
	if strings.TrimLeft(c.Key, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-") != "" {
		return fmt.Sprintf("on %q has Key %q, which may hold only letters, digits, '_' and '-' (D47)", c.Param, c.Key)
	}
	switch {
	case c.Present && (len(c.Values) > 0 || c.Default != nil || c.Prefix != ""):
		return fmt.Sprintf("on %q is Present, which takes no Values, Prefix or Default", c.name())
	case c.Prefix != "" && len(c.Values) > 0:
		return fmt.Sprintf("on %q has a Prefix, which takes no Values", c.name())
	case !c.Present && c.Prefix == "" && len(c.Values) == 0:
		return fmt.Sprintf("on %q lists no values", c.name())
	}
	return ""
}

// holdsProblem checks a condition decided by Holds: Says, servable, and
// no field Holds would ignore.
func (c DestructiveCondition) holdsProblem() string {
	switch {
	case c.Holds == nil:
		return fmt.Sprintf("on %q has Says without Holds", c.Param)
	case len(c.Values) > 0 || c.Default != nil || c.Present || c.Prefix != "" || c.Key != "":
		return fmt.Sprintf("on %q is decided by Holds, which takes no Values, Default, Present, Prefix or Key", c.Param)
	case c.Says == "":
		return fmt.Sprintf("on %q has Holds without Says (the words the texts use for it)", c.Param)
	}
	if p := servedTextProblem(c.Says); p != "" {
		return fmt.Sprintf("on %q has a Says that %s", c.Param, p)
	}
	return ""
}

// keyProblem checks Key against the declaration (Param takes an object
// whose schema gives the key one) and returns the schema of the argument
// the condition judges.
func (c DestructiveCondition) keyProblem(schema map[string]any) (judgedSchema map[string]any, problem string) {
	judged, ok := c.schemaOf(schema)
	if c.Key == "" {
		return judged, ""
	}
	prop, _ := propertyOf(schema, c.Param)
	propMap, _ := prop.(map[string]any)
	if !declaresType(propMap["type"], "object") {
		return nil, fmt.Sprintf("Key %q needs %q to be an object parameter, which its type %v is not", c.Key, c.Param, propMap["type"])
	}
	if !ok {
		return nil, fmt.Sprintf("Key %q is not a property of %q", c.Key, c.Param)
	}
	return judged, ""
}

// prefixProblem checks Prefix against the property: no spaces around it
// (the argument is trimmed before it is compared), a property that takes
// strings, and, when the property has an enum, a value of it that starts
// with the prefix (so a typo cannot silently disable confirmation).
func (c DestructiveCondition) prefixProblem(prop map[string]any) string {
	if c.Prefix == "" {
		return ""
	}
	if strings.TrimSpace(c.Prefix) != c.Prefix {
		return fmt.Sprintf("Prefix %q of %q has spaces around it, which the trimmed argument never starts with", c.Prefix, c.name())
	}
	if !fitsType(c.Prefix, prop["type"]) {
		return fmt.Sprintf("Prefix %q of %q compares strings, which its type %v does not take", c.Prefix, c.name(), prop["type"])
	}
	if enum, ok := prop["enum"].([]any); ok && !slices.ContainsFunc(enum, func(e any) bool {
		s, isString := e.(string)
		return isString && c.hasPrefix(s)
	}) {
		return fmt.Sprintf("Prefix %q of %q starts none of its enum %v", c.Prefix, c.name(), enum)
	}
	return ""
}

// valueProblem checks Values and Default against the property: the
// declared JSON type and, when it has one, the enum.
func (c DestructiveCondition) valueProblem(prop map[string]any) string {
	enum, isEnum := prop["enum"].([]any)
	check := func(what string, v any) string {
		switch v.(type) {
		case string, bool, float64, int, int64:
		default:
			return fmt.Sprintf("DestructiveWhen %s %v of %q is not a scalar", what, v, c.name())
		}
		if !fitsType(v, prop["type"]) {
			return fmt.Sprintf("DestructiveWhen %s %#v of %q is not of its type %v", what, v, c.name(), prop["type"])
		}
		if isEnum && !slices.ContainsFunc(enum, func(e any) bool { return sameValue(e, v) }) {
			return fmt.Sprintf("DestructiveWhen %s %v of %q is not in its enum %v", what, v, c.name(), enum)
		}
		return ""
	}
	for _, v := range c.Values {
		if p := check("value", v); p != "" {
			return p
		}
	}
	if c.Default != nil {
		return check("Default", c.Default)
	}
	return ""
}

// fitsType reports whether a scalar v is of the JSON type a schema declares
// (a name or a list of names); no declaration fits anything.
func fitsType(v, declared any) bool {
	var names []string
	switch t := declared.(type) {
	case string:
		names = []string{t}
	case []any:
		for _, n := range t {
			if s, ok := n.(string); ok {
				names = append(names, s)
			}
		}
	default:
		return true
	}
	var have string
	switch v.(type) {
	case string:
		have = "string"
	case bool:
		have = "boolean"
	default:
		have = "number"
	}
	return slices.ContainsFunc(names, func(n string) bool {
		return n == have || (n == "integer" && have == "number")
	})
}
