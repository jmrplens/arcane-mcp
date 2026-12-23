// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package harness

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/surfacecall"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

func recorder(t *testing.T) *OutputRecorder {
	t.Helper()
	cat, err := tools.BuildCatalog(actioncatalog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	return NewOutputRecorder(cat, filepath.Join(t.TempDir(), "report.json"), true)
}

// TestOutputRecorder_RecordsViolationsNotFailures checks a result that does
// not fit (counted once per call, merged by pointer across surfaces, with a
// sample), one that fits, and the results it must leave alone: errors
// (safe-mode previews among them), declined confirmations and unknown
// actions. A handler action is checked against the schema arcane-mcp writes
// for it, and on the meta and dynamic surfaces against the dispatch schema
// too, without counting a pointer twice.
func TestOutputRecorder_RecordsViolationsNotFailures(t *testing.T) {
	r := recorder(t)
	bad := map[string]any{"items": []any{map[string]any{"id": 5, "names": "web"}}}
	r.Check("container.list", "dynamic", false, bad, "")
	r.Check("container.list", "meta", false, bad, "")
	r.Check("container.list", "meta", false, map[string]any{"items": []any{map[string]any{"id": "c1"}}}, "")
	r.Check("container.list", "individual", true, bad, "")
	r.Check("container.delete", "individual", false, map[string]any{"action": "container.delete", "executed": false, "confirmation": "decline"}, "")
	r.Check("no.such_action", "individual", false, bad, "")
	r.Check("container.exec", "individual", false, map[string]any{"output": "ok", "exitCode": "zero"}, "")
	r.Check("container.exec", "meta", false, map[string]any{"output": 1, "status": 3}, "")
	r.Check("container.exec", "individual", false, map[string]any{"output": "ok", "status": 3}, "")
	r.Check("image.pull", "dynamic", false, map[string]any{"status": 3}, "")

	checkReport(t, r.Report())
	checkSaved(t, r)
}

// checkReport checks the report TestOutputRecorder_RecordsViolationsNotFailures builds.
func checkReport(t *testing.T, rep OutputReport) {
	t.Helper()
	if rep.Checked != 7 || rep.Violating != 5 {
		t.Fatalf("checked %d, violating %d; want 7 and 5", rep.Checked, rep.Violating)
	}
	if pull := rep.Actions["image.pull"]; pull == nil || len(pull.Violations) != 1 || pull.Violations[0].Count != 1 {
		t.Fatalf("a pointer both schemas refuse counted twice: %+v", pull)
	}
	list := rep.Actions["container.list"]
	if list == nil || !list.Schema || list.OperationID != "list-containers" || list.Checked != 3 || list.Violating != 2 {
		t.Fatalf("container.list entry: %+v", list)
	}
	if len(list.Violations) != 2 {
		t.Fatalf("violations %+v, want /items/0/id and /items/0/names", list.Violations)
	}
	v := list.Violations[0]
	if v.Pointer != "/items/0/id" || v.Got != "integer" || v.Count != 2 || v.Sample != "5" || len(v.Surfaces) != 2 {
		t.Fatalf("first violation %+v", v)
	}
	checkExec(t, rep.Actions["container.exec"])
	if _, ok := rep.Actions["container.delete"]; ok {
		t.Fatal("a declined confirmation was recorded")
	}
}

// checkExec checks the handler action's entry: its own schema's misfit on
// every surface, the dispatch schema's on meta only.
func checkExec(t *testing.T, exec *OutputAction) {
	t.Helper()
	if exec == nil || !exec.Schema || exec.Checked != 3 || exec.Violating != 2 || len(exec.Violations) != 3 {
		t.Fatalf("the handler action's check: %+v", exec)
	}
	for i, want := range []string{"/exitCode", "/output", "/status"} {
		if got := exec.Violations[i]; got.Pointer != want || got.Count != 1 {
			t.Errorf("violation %d: %+v, want %s once", i, got, want)
		}
	}
}

// checkSaved saves r's report and reads it back.
func checkSaved(t *testing.T, r *OutputRecorder) {
	t.Helper()
	if err := r.Save(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(r.Path())
	if err != nil {
		t.Fatal(err)
	}
	var saved OutputReport
	if err = json.Unmarshal(data, &saved); err != nil || saved.Checked != 7 || saved.Generated == "" {
		t.Fatalf("saved report %s: %v", data, err)
	}
}

func TestOutputRecorder_FromEnv(t *testing.T) {
	t.Setenv(ValidateOutputEnv, "")
	if r, err := OutputRecorderFromEnv(); r == nil || err != nil || r.Validating() || r.Report().Mode != OutputModeWatch {
		t.Fatalf("off: %v %v", r, err)
	}
	t.Setenv(ValidateOutputEnv, "maybe")
	if _, err := OutputRecorderFromEnv(); err == nil {
		t.Fatal("an unreadable value was accepted")
	}
	t.Setenv(ValidateOutputEnv, "1")
	t.Setenv(OutputReportEnv, "")
	r, err := OutputRecorderFromEnv()
	if err != nil || r == nil || r.Path() != DefaultOutputReport() || !r.Validating() || r.Report().Mode != OutputModeValidate {
		t.Fatalf("on: %v %v", r, err)
	}
	custom := filepath.Join(t.TempDir(), "r.json")
	t.Setenv(OutputReportEnv, custom)
	if r, err = OutputRecorderFromEnv(); err != nil || r.Path() != custom {
		t.Fatalf("custom path: %v %v", r, err)
	}
	var none *OutputRecorder
	none.Check("container.list", "meta", false, map[string]any{}, "")
	if none.Path() != "" || none.Save() != nil || none.Validating() || none.Failed() {
		t.Fatal("a nil recorder is not inert")
	}
}

func TestOutputRecorder_SaveFails(t *testing.T) {
	r := recorder(t)
	r.path = t.TempDir() // a directory
	if err := r.Save(); err == nil {
		t.Fatal("writing over a directory succeeded")
	}
}

func TestSampleAt(t *testing.T) {
	data := map[string]any{"a/b": []any{"x", map[string]any{"k": "long"}}}
	for ptr, want := range map[string]string{
		"":            `{"a/b":["x",{"k":"long"}]}`,
		"/a~1b/1/k":   `"long"`,
		"/a~1b/9":     "",
		"/a~1b/0/k":   "",
		"/a~1b/x":     "",
		"/missing/xs": "",
		"/missing":    "",
	} {
		if got := sampleAt(data, ptr); got != want {
			t.Errorf("sampleAt(%q) = %q, want %q", ptr, got, want)
		}
	}
	long := map[string]any{"s": string(make([]byte, 400))}
	if got := sampleAt(long, "/s"); len(got) > maxSample+len("…") {
		t.Errorf("sample not cut: %d bytes", len(got))
	}
}

// A value with executed false but no confirmation is an action's own (only
// a declined confirmation carries both), and a sample of exactly maxSample
// bytes is kept whole.
func TestOutputRecorder_ExecutedFalseAndSampleBound(t *testing.T) {
	r := recorder(t)
	r.Check("image.pull", "individual", false, map[string]any{"status": "completed", "executed": false}, "")
	whole := strings.Repeat("n", maxSample-2) // and its two quotes
	r.Check("container.list", "individual", false, map[string]any{"items": []any{map[string]any{"names": whole}}}, "")
	rep := r.Report()
	if pull := rep.Actions["image.pull"]; pull == nil || pull.Checked != 1 {
		t.Fatalf("a value with executed false was skipped: %+v", pull)
	}
	list := rep.Actions["container.list"]
	if list == nil || len(list.Violations) != 1 || list.Violations[0].Sample != `"`+whole+`"` {
		t.Fatalf("sample of exactly %d bytes: %+v", maxSample, list)
	}
}

// handNote is the note the server adds to a result it conformed, written
// by hand (TestOutputRecorder_ServerNotes reads the server's own).
func handNote(values string) string {
	return "## List\n\n" + toolutil.ConformNoteHeading + " 2 part(s) of Arcane's answer do not match this tool's output schema, so structuredContent carries null there. Arcane's original values, by JSON Pointer:\n\n```json\n" + values + "\n```\n"
}

// TestConformed_ReadsTheLastNote: the server appends its note after the
// result's text, so a note-shaped passage earlier on (Arcane's own data
// quoting one) is not the one read.
func TestConformed_ReadsTheLastNote(t *testing.T) {
	violations, values := conformed(handNote(`{"/quoted": 1}`) + handNote(`{"/real": "x"}`))
	if len(violations) != 1 || violations[0].Pointer != "/real" || violations[0].Got != "string" || values["/real"] != "x" {
		t.Fatalf("conformed = %+v, %v", violations, values)
	}
}

// In the watch mode a result counts as checked whatever its content, and
// as a misfit when its text carries the server's conform note: one
// violation per pointer, with Arcane's value as the sample; a note whose
// values were cut is one violation at the root.
func TestOutputRecorder_Watch(t *testing.T) {
	cat, err := tools.BuildCatalog(actioncatalog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	r := NewOutputRecorder(cat, filepath.Join(t.TempDir(), "report.json"), false)
	odd := map[string]any{"items": []any{map[string]any{"id": 5}}} // not judged in this mode
	r.Check("container.list", "dynamic", false, odd, "## List\n\n1 item(s)")
	if r.Failed() {
		t.Fatalf("a result without a note failed: %+v", r.Report())
	}
	r.Check("container.list", "meta", false, map[string]any{}, handNote(`{"/items/0/id": 5, "/items/0/names": "web"}`))
	r.Check("container.list", "individual", true, map[string]any{}, handNote(`{"/x": 1}`))
	r.Check("image.pull", "dynamic", false, map[string]any{}, handNote("{\"/status\": \"cut"))
	// A note that lists nothing still says the server conformed the result.
	r.Check("image.build", "dynamic", false, map[string]any{}, handNote("{}"))
	rep := r.Report()
	if !r.Failed() || rep.Mode != OutputModeWatch || rep.Checked != 4 || rep.Violating != 3 || rep.Actions["image.build"].Violating != 1 {
		t.Fatalf("report %+v", rep)
	}
	list := rep.Actions["container.list"]
	if len(list.Violations) != 2 || list.Violations[0].Pointer != "/items/0/id" || list.Violations[0].Got != "integer" ||
		list.Violations[0].Sample != "5" || list.Violations[1].Got != "string" || list.Violations[1].Sample != `"web"` ||
		list.Violations[0].Expected != conformedExpected {
		t.Fatalf("container.list %+v", list.Violations)
	}
	pull := rep.Actions["image.pull"]
	if len(pull.Violations) != 1 || pull.Violations[0].Pointer != "" || pull.Violations[0].Got != "a note that does not list its values" {
		t.Fatalf("image.pull %+v", pull.Violations)
	}
	var out bytes.Buffer
	r.Summary(&out)
	for _, want := range []string{
		"e2e: output schema misfits (watch mode): 3 of 4 successful result(s) checked\n",
		"  container.list /items/0/id: expected the declared output schema (the server sent null), got integer (1 call(s), meta; sample 5)\n",
		"  image.pull /: expected",
		"e2e: output schema report: " + r.Path(),
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("summary lacks %q:\n%s", want, out.String())
		}
	}
}

// jsonKind names the JSON type of every decoded value.
func TestJSONKind(t *testing.T) {
	for v, want := range map[any]string{nil: "null", true: "boolean", 2.0: "integer", 2.5: "number", "s": "string"} {
		if got := jsonKind(v); got != want {
			t.Errorf("jsonKind(%v) = %s, want %s", v, got, want)
		}
	}
	if jsonKind([]any{}) != "array" || jsonKind(map[string]any{}) != "object" {
		t.Error("array or object misnamed")
	}
}

// Summary prints at most maxSummaryLines misfits, then points at the report.
func TestOutputRecorder_SummaryBound(t *testing.T) {
	r := recorder(t)
	items := make([]any, maxSummaryLines+5)
	for i := range items {
		items[i] = map[string]any{"names": i}
	}
	r.Check("container.list", "dynamic", false, map[string]any{"items": items}, "")
	r.Check("image.pull", "dynamic", false, map[string]any{"status": 1}, "")
	var out bytes.Buffer
	r.Summary(&out)
	if got := strings.Count(out.String(), "\n  container.list ") + strings.Count(out.String(), "\n  image.pull "); got != maxSummaryLines {
		t.Errorf("%d misfit lines, want %d:\n%s", got, maxSummaryLines, out.String())
	}
	if strings.Count(out.String(), "... more in the report") != 1 {
		t.Errorf("the overflow line is not printed once:\n%s", out.String())
	}
}

// Arcane's own text may hold the heading (a downloaded log is raw,
// unescaped text): only the note in the form the server writes counts, and
// only its last occurrence, so a log line is no misfit and a real note
// after one is read for its own values.
func TestOutputRecorder_WatchIgnoresTheHeadingInArcanesText(t *testing.T) {
	cat, err := tools.BuildCatalog(actioncatalog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	r := NewOutputRecorder(cat, filepath.Join(t.TempDir(), "report.json"), false)
	logText := "## Download\n\n```text\n**Output schema:** from a container log\n**Output schema:** 3 parts in a line that does not end the text\n```\n"
	r.Check("container.logs_download", "dynamic", false, map[string]any{"content": "x"}, logText)
	if r.Failed() {
		t.Fatalf("a log line read as the server's note: %+v", r.Report())
	}
	r.Check("container.logs_download", "meta", false, map[string]any{"content": "x"}, logText+"\n"+handNote(`{"/bytes": "seven"}`))
	v := r.Report().Actions["container.logs_download"].Violations
	if len(v) != 1 || v[0].Pointer != "/bytes" || v[0].Sample != `"seven"` {
		t.Fatalf("violations %+v, want the real note's /bytes", v)
	}
}

// The server's own note, end to end without an estate: a fake Arcane
// answers container.list with three fields of the wrong type, the real
// server runs in process on each surface, and both modes find the same
// three pointers: validate on Arcane's values (output schemas off), watch
// in the note the server wrote (output schemas on). This is what ties the
// watch mode to the note toolutil writes, and what makes a misfit fail the
// live run.
func TestOutputRecorder_ServerNotes(t *testing.T) {
	arcaneSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != "/api/agents/0/containers" {
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"success":false,"error":"not found"}`)
			return
		}
		_, _ = io.WriteString(w, `{"success":true,"data":[{"id":5,"names":"web","created":"x"}]}`)
	}))
	t.Cleanup(arcaneSrv.Close)
	client, err := arcane.New(arcane.Options{BaseURL: arcaneSrv.URL, APIKey: "k"})
	if err != nil {
		t.Fatal(err)
	}
	cat, err := tools.BuildCatalog(actioncatalog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"/items/0/created", "/items/0/id", "/items/0/names"}
	for _, validate := range []bool{true, false} {
		r := NewOutputRecorder(cat, filepath.Join(t.TempDir(), "report.json"), validate)
		for _, surface := range surfacecall.Surfaces {
			c, connectErr := surfacecall.Connect(t.Context(), surface, cat, &toolutil.Deps{Client: client, EnvironmentID: "0"}, toolutil.Policy{NoOutputSchemas: validate})
			if connectErr != nil {
				t.Fatal(connectErr)
			}
			res, callErr := c.Call(t.Context(), "container.list", nil, false)
			_ = c.Close()
			if callErr != nil || res.IsError {
				t.Fatalf("%s: %v %+v", surface, callErr, res)
			}
			r.Check("container.list", surface, res.IsError, res.Data, res.Text)
		}
		rep := r.Report()
		list := rep.Actions["container.list"]
		if !r.Failed() || list == nil || list.Checked != 3 || list.Violating != 3 {
			t.Fatalf("validate=%v: report %+v", validate, rep)
		}
		var got []string
		for _, v := range list.Violations {
			got = append(got, v.Pointer)
			if len(v.Surfaces) != 3 || v.Sample == "" {
				t.Errorf("validate=%v: %+v, want all three surfaces and a sample", validate, v)
			}
		}
		if strings.Join(got, " ") != strings.Join(want, " ") {
			t.Errorf("validate=%v: pointers %v, want %v", validate, got, want)
		}
	}
}

// The floor: an action the run saw succeed must have had a result held to
// its schema; a nil recorder checked nothing.
func TestOutputRecorder_Unchecked(t *testing.T) {
	r := recorder(t)
	r.Check("container.list", "dynamic", false, map[string]any{"items": []any{}}, "")
	r.Check("container.get", "dynamic", false, nil, "") // no content: not checked
	if got := r.Unchecked([]string{"image.list", "container.list", "container.get"}); strings.Join(got, " ") != "container.get image.list" {
		t.Fatalf("Unchecked = %v", got)
	}
	var none *OutputRecorder
	if got := none.Unchecked([]string{"container.list"}); len(got) != 1 {
		t.Fatalf("nil recorder: %v", got)
	}
}
