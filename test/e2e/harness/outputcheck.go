// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package harness

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/internal/config"
	"github.com/jmrplens/arcane-mcp/v3/internal/openapi"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// Output schemas in the live suite (D33): every run holds the results of
// successful calls to the output schema their action declares, in one of
// two modes, and a misfit fails the run (TestMain prints it; the report
// keeps every detail).
//
//   - Validate (E2E_VALIDATE_OUTPUT=1): the suite turns output schemas off
//     in the server it drives (ARCANE_MCP_OUTPUT_SCHEMAS=off,
//     Policy.NoOutputSchemas) and checks Arcane's values as they came
//     against toolutil.ActionSpec.OutputSchema (the operation's relaxed
//     schema, or the shape arcane-mcp builds for a handler, a download or a
//     stream) and, on meta and dynamic, the dispatch schema too. With
//     schemas on, the server would already have replaced the misfit parts
//     with null, and there would be nothing left to see.
//   - Watch (the default): the server runs as users run it, schemas on, and
//     conforms every result itself; a result it had to conform carries the
//     note toolutil.ConformNoteHeading opens, with each JSON Pointer and
//     Arcane's value there, and that is the misfit.
//
// The report is the live record behind the overrides that widen a type
// where Arcane diverges (internal/openapi output_overrides.go) and behind
// the hand-written schemas (internal/tools output_schemas.go).
const (
	// ValidateOutputEnv chooses the validate mode ("1", "true", "on");
	// unset or off, the suite watches for conform notes.
	ValidateOutputEnv = "E2E_VALIDATE_OUTPUT"
	// OutputReportEnv is the report's path; unset, the report goes to
	// DefaultOutputReport.
	OutputReportEnv = "E2E_OUTPUT_REPORT"
)

// maxSample bounds the JSON of the misfit value kept as a sample.
const maxSample = 160

// DefaultOutputReport is where the report goes when OutputReportEnv is
// unset: the system's temporary directory, so a run leaves nothing in the
// work tree.
func DefaultOutputReport() string {
	return filepath.Join(os.TempDir(), "arcane-mcp-e2e-output-report.json")
}

// The two modes, as the report names them.
const (
	OutputModeValidate = "validate"
	OutputModeWatch    = "watch"
)

// OutputReport is the report document.
type OutputReport struct {
	Generated string `json:"generated"`
	// Mode is OutputModeValidate or OutputModeWatch.
	Mode string `json:"mode"`
	// Checked counts the successful calls validated; Violating those with
	// at least one violation.
	Checked   int `json:"checked"`
	Violating int `json:"violating"`
	// Actions has one entry per action called successfully, by action ID.
	Actions map[string]*OutputAction `json:"actions"`
}

// OutputAction is what one action's results showed.
type OutputAction struct {
	OperationID string `json:"operationId,omitempty"`
	// Schema is false when the action declares no output schema, which no
	// catalog action does since every one declares one (D59); such calls
	// are not checked.
	Schema  bool `json:"schema"`
	Checked int  `json:"checked"`
	// Violating counts the calls with at least one violation.
	Violating  int                `json:"violating"`
	Violations []*OutputViolation `json:"violations,omitempty"`
}

// OutputViolation is one distinct misfit (pointer, expected, got) of an
// action, with how often it was seen, on which surfaces, and a sample of
// the value.
type OutputViolation struct {
	openapi.Violation
	Count    int      `json:"count"`
	Surfaces []string `json:"surfaces"`
	Sample   string   `json:"sample,omitempty"`
}

// OutputRecorder checks results and keeps the report. A nil recorder does
// nothing.
type OutputRecorder struct {
	path     string
	validate bool
	mu       sync.Mutex
	report   OutputReport
	schemas  map[string]*toolutil.ActionSpec
}

// OutputRecorderFromEnv returns the recorder of the mode ValidateOutputEnv
// chooses: validate when on, watch when unset or off.
func OutputRecorderFromEnv() (*OutputRecorder, error) {
	validate, err := validateFromEnv()
	if err != nil {
		return nil, err
	}
	path := os.Getenv(OutputReportEnv)
	if path == "" {
		path = DefaultOutputReport()
	}
	cat, err := tools.BuildCatalog(actioncatalog.Options{})
	if err != nil {
		return nil, fmt.Errorf("output validation: %w", err)
	}
	return NewOutputRecorder(cat, path, validate), nil
}

// validateFromEnv reads ValidateOutputEnv: on or off (off when unset), in any
// case and with spaces around it.
func validateFromEnv() (bool, error) {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(ValidateOutputEnv))) {
	case "", "0", "false", "off", "no":
		return false, nil
	case "1", "true", "on", "yes":
		return true, nil
	default:
		return false, fmt.Errorf("%s=%q is not on or off", ValidateOutputEnv, os.Getenv(ValidateOutputEnv))
	}
}

// NewOutputRecorder checks results of cat's actions, validating them when
// validate is set and watching for conform notes otherwise, and saves the
// report to path.
func NewOutputRecorder(cat *actioncatalog.Catalog, path string, validate bool) *OutputRecorder {
	r := &OutputRecorder{path: path, validate: validate, schemas: map[string]*toolutil.ActionSpec{}}
	r.report.Actions = map[string]*OutputAction{}
	r.report.Mode = OutputModeWatch
	if validate {
		r.report.Mode = OutputModeValidate
	}
	for _, s := range cat.Actions() {
		r.schemas[s.ID] = s
	}
	return r
}

// Validating reports the validate mode, in which the server must run with
// output schemas off.
func (r *OutputRecorder) Validating() bool {
	return r != nil && r.validate
}

// Path is where Save writes the report.
func (r *OutputRecorder) Path() string {
	if r == nil {
		return ""
	}
	return r.path
}

// Check holds one call's result (action id, called on surface; its
// structured content and its text) to the action's output schema: in the
// validate mode, the content against the action's schema and, on the meta
// and dynamic surfaces, the dispatch schema too; in the watch mode, the
// text for the server's conform note. Errors (safe-mode previews among
// them) and declined confirmations are not the action's output and are
// skipped.
func (r *OutputRecorder) Check(id, surface string, isError bool, data map[string]any, text string) {
	if r == nil || isError || data == nil || notOutput(data) {
		return
	}
	spec, ok := r.schemas[id]
	if !ok {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	a := r.action(spec)
	if !a.Schema {
		return
	}
	var violations []openapi.Violation
	if r.validate {
		violations = openapi.Check(spec.OutputSchema, data)
		if surface != config.SurfaceIndividual {
			violations = withDispatch(violations, data)
		}
	} else {
		var original map[string]any
		violations, original = conformed(text)
		data = original
	}
	sample := func(ptr string) string { return sampleAt(data, ptr) }
	if !r.validate {
		sample = func(ptr string) string { return sampleOf(data[ptr]) }
	}
	a.Checked++
	r.report.Checked++
	if len(violations) == 0 {
		return
	}
	a.Violating++
	r.report.Violating++
	for _, v := range violations {
		a.add(v, surface, sample(v.Pointer))
	}
}

// conformedExpected is what a watch-mode violation says was expected: the
// server, not the suite, judged the value.
const conformedExpected = "the declared output schema (the server sent null)"

// conformNote finds the server's conform note as conformResult writes it:
// at the start of a line, the heading, the count of parts and the sentence
// that follows. Arcane's own text in a result (a downloaded log, raw and
// unescaped) may hold the heading too, so only this form counts, and only
// its last occurrence: the server appends the note after everything else.
var conformNote = regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(toolutil.ConformNoteHeading) + ` [0-9]+ part\(s\) of Arcane's answer do not match this tool's output schema`)

// conformed reads the server's conform note in a result's text: one
// violation per JSON Pointer it lists, with Arcane's original values by
// pointer (for the samples). A note whose values block does not decode
// (cut at its size limit) is one violation at the root. No note, none.
func conformed(text string) (violations []openapi.Violation, original map[string]any) {
	found := conformNote.FindAllStringIndex(text, -1)
	if len(found) == 0 {
		return nil, nil
	}
	note := text[found[len(found)-1][0]:]
	values := map[string]any{}
	_, block, _ := strings.Cut(note, "```json\n")
	block, _, _ = strings.Cut(block, "\n```")
	if err := json.Unmarshal([]byte(block), &values); err != nil || len(values) == 0 {
		return []openapi.Violation{{Pointer: "", Expected: conformedExpected, Got: "a note that does not list its values"}}, nil
	}
	violations = make([]openapi.Violation, 0, len(values))
	for _, ptr := range slices.Sorted(maps.Keys(values)) {
		violations = append(violations, openapi.Violation{Pointer: ptr, Expected: conformedExpected, Got: jsonKind(values[ptr])})
	}
	return violations, values // the values are keyed by the pointer itself
}

// jsonKind is the JSON type of a decoded value.
func jsonKind(v any) string {
	switch t := v.(type) {
	case nil:
		return "null"
	case bool:
		return "boolean"
	case float64:
		if t == float64(int64(t)) {
			return "integer"
		}
		return "number"
	case string:
		return "string"
	case []any:
		return "array"
	default:
		return "object"
	}
}

// withDispatch adds to violations, the action's own, those of the
// dispatch schema a meta tool and arcane_execute_action declare
// (toolutil.DispatchOutputSchema) at a pointer the action's schema found
// none at: the server holds results on those surfaces to both.
func withDispatch(violations []openapi.Violation, data map[string]any) []openapi.Violation {
	seen := make(map[string]bool, len(violations))
	for _, v := range violations {
		seen[v.Pointer] = true
	}
	for _, v := range openapi.Check(dispatchSchema, data) {
		if !seen[v.Pointer] {
			violations = append(violations, v)
		}
	}
	return violations
}

// dispatchSchema is the meta and execute tools' output schema.
var dispatchSchema = toolutil.DispatchOutputSchema()

// notOutput reports a result that is not the action's own value: a
// destructive call the user declined. A safe-mode preview is an error
// result (D59), skipped as every error is.
func notOutput(data map[string]any) bool {
	_, confirmation := data["confirmation"]
	executed, hasExecuted := data["executed"].(bool)
	return confirmation && hasExecuted && !executed
}

func (r *OutputRecorder) action(spec *toolutil.ActionSpec) *OutputAction {
	a, ok := r.report.Actions[spec.ID]
	if ok {
		return a
	}
	a = &OutputAction{Schema: spec.OutputSchema != nil}
	if spec.Operation != nil {
		a.OperationID = spec.Operation.ID
	}
	r.report.Actions[spec.ID] = a
	return a
}

func (a *OutputAction) add(v openapi.Violation, surface, sample string) {
	for _, seen := range a.Violations {
		if seen.Violation == v {
			seen.Count++
			if !slices.Contains(seen.Surfaces, surface) {
				seen.Surfaces = append(seen.Surfaces, surface)
				sort.Strings(seen.Surfaces)
			}
			return
		}
	}
	a.Violations = append(a.Violations, &OutputViolation{
		Violation: v, Count: 1, Surfaces: []string{surface}, Sample: sample,
	})
}

// sampleAt is the JSON of the value at a JSON Pointer in data, cut to
// maxSample bytes; "" when there is none.
func sampleAt(data map[string]any, pointer string) string {
	cur, ok := openapi.ValueAt(data, pointer)
	if !ok {
		return ""
	}
	return sampleOf(cur)
}

// sampleOf is the JSON of v cut to maxSample bytes; "" when it does not
// encode.
func sampleOf(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	if len(b) > maxSample {
		return string(b[:maxSample]) + "…"
	}
	return string(b)
}

// Unchecked returns, sorted, the actions of succeeded (those the run saw
// succeed outside a cleanup, from its ledger) whose results were never
// held to their output schema: the floor of the check. Every
// successful call goes through Check, so an action missing here means a
// result Check passed over (no structured content, say), and the check
// would be weaker than the run claims.
func (r *OutputRecorder) Unchecked(succeeded []string) []string {
	rep := r.Report()
	var out []string
	for _, id := range succeeded {
		if a := rep.Actions[id]; a == nil || a.Checked == 0 {
			out = append(out, id)
		}
	}
	slices.Sort(out)
	return out
}

// maxSummaryLines bounds the misfits Summary prints; the report has all.
const maxSummaryLines = 40

// Failed reports a misfit: a run with one fails.
func (r *OutputRecorder) Failed() bool {
	if r == nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.report.Violating > 0
}

// Summary writes what failed the run to w: the count, then one line per
// distinct misfit (action, pointer, expected, got, how many calls, on which
// surfaces, a sample), at most maxSummaryLines, then where the report is.
func (r *OutputRecorder) Summary(w io.Writer) {
	rep := r.Report()
	_, _ = fmt.Fprintf(w, "e2e: output schema misfits (%s mode): %d of %d successful result(s) checked\n", rep.Mode, rep.Violating, rep.Checked)
	lines := 0
actions:
	for _, id := range slices.Sorted(maps.Keys(rep.Actions)) {
		for _, v := range rep.Actions[id].Violations {
			if lines == maxSummaryLines {
				_, _ = fmt.Fprintf(w, "  ... more in the report\n")
				break actions
			}
			lines++
			ptr := v.Pointer
			if ptr == "" {
				ptr = "/"
			}
			_, _ = fmt.Fprintf(w, "  %s %s: expected %s, got %s (%d call(s), %s; sample %s)\n",
				id, ptr, v.Expected, v.Got, v.Count, strings.Join(v.Surfaces, "+"), v.Sample)
		}
	}
	_, _ = fmt.Fprintf(w, "e2e: output schema report: %s\n", r.Path())
}

// Report returns a copy of the report so far (an empty one for a nil
// recorder).
func (r *OutputRecorder) Report() OutputReport {
	if r == nil {
		return OutputReport{}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	data, err := json.Marshal(r.report)
	var out OutputReport
	if err == nil {
		_ = json.Unmarshal(data, &out)
	}
	return out
}

// Save writes the report (indented JSON) to the recorder's path.
func (r *OutputRecorder) Save() error {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	r.report.Generated = time.Now().UTC().Format(time.RFC3339)
	data, err := json.MarshalIndent(r.report, "", "  ")
	r.mu.Unlock()
	if err != nil {
		return fmt.Errorf("encode output report: %w", err)
	}
	if err = os.WriteFile(r.path, append(data, '\n'), 0o600); err != nil {
		return fmt.Errorf("write output report: %w", err)
	}
	return nil
}
