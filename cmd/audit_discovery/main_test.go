// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/openapi"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

func schema(props map[string]any) map[string]any {
	return map[string]any{"type": "object", "properties": props}
}

func TestOpenItems_Kinds(t *testing.T) {
	nested := schema(map[string]any{
		"cfg":  map[string]any{"description": "A description long enough to pass.", "type": "object", "properties": map[string]any{"a": map[string]any{"type": "string"}}},
		"list": map[string]any{"description": "A description long enough to pass.", "type": "array", "items": map[string]any{"$ref": "#/$defs/I"}},
		"more": map[string]any{"description": "A description long enough to pass.", "type": "array", "items": map[string]any{"$ref": "#/$defs/I"}},
	})
	nested["$defs"] = map[string]any{"I": map[string]any{"type": "object", "properties": map[string]any{"n": map[string]any{"type": "string"}}}}
	filler := schema(map[string]any{
		"short":         map[string]any{"description": "Search query"},
		"containerId":   map[string]any{"description": "The container ID to act upon."},
		"jobId":         map[string]any{"description": "ID of the job, from `x.read`, or `x.gone`."},
		"orphanId":      map[string]any{"description": "ID of the orphan, from `x.gone`."},
		"fine":          map[string]any{"description": "A description long enough to pass."},
		"noted":         map[string]any{"description": "Short"},
		"environmentId": map[string]any{"description": "Environment ID"},
		"search":        map[string]any{"description": toolutil.CommonParamDescriptions["search"]},
		"limit":         map[string]any{"description": "Limit"},
		"cfg":           map[string]any{"description": "A configuration object of the action.", "properties": map[string]any{"environmentId": map[string]any{"description": "Env"}}},
		"ref":           map[string]any{"$ref": "#/$defs/R"},
		"shared":        map[string]any{"description": "Items shared with the defs.", "type": "array", "items": map[string]any{"$ref": "#/$defs/S"}},
		"other":         map[string]any{"description": "Other items of the shared defs.", "type": "array", "items": map[string]any{"$ref": "#/$defs/S"}},
	})
	filler["$defs"] = map[string]any{
		"R": map[string]any{"description": "Ref"},
		"S": map[string]any{"type": "object", "properties": map[string]any{"nodeId": map[string]any{"description": "Node ID"}, "tag": map[string]any{"description": "Tag"}}},
	}
	specs := []toolutil.ActionSpec{
		{ID: "x.read", InputSchema: schema(map[string]any{"a": map[string]any{"type": "string"}, "b": map[string]any{"description": "A description long enough to pass."}})},
		{ID: "x.write", Mutating: true, InputSchema: schema(map[string]any{"a": map[string]any{"description": " "}})},
		{ID: "x.done", Mutating: true, NextSteps: []string{"n"}, Example: map[string]any{}, InputSchema: schema(map[string]any{"a": map[string]any{"description": "A description long enough to pass."}})},
		{ID: "x.reasoned", NoNextSteps: "nothing to follow", InputSchema: schema(map[string]any{})},
		{ID: "x.bare", InputSchema: schema(map[string]any{})},
		{ID: "x.noschema", NoNextSteps: "nothing to follow"},
		{ID: "x.nested", NoNextSteps: "nothing to follow", Example: map[string]any{}, InputSchema: nested},
		{
			ID: "x.filler", NoNextSteps: "nothing to follow", Example: map[string]any{}, InputSchema: filler,
			ParamNotes: map[string]toolutil.ParamNote{"noted": {Description: "x"}, "shared[].nodeId": {Description: "y"}},
		},
		{
			ID: "x.env", NoNextSteps: "nothing to follow", Example: map[string]any{}, InputSchema: schema(map[string]any{"environmentId": map[string]any{"description": "Env"}}),
			Operation: &openapi.Operation{Bindings: []openapi.Binding{{Property: "environmentId", EnvironmentDefault: true}}},
		},
	}
	got := openItems(specs)
	want := map[string][]string{
		"x.read":   {"example", "next-steps", "param:a"},
		"x.write":  {"example", "next-steps", "param:a"},
		"x.bare":   {"next-steps"},
		"x.nested": {"param:cfg.a", "param:list[].n"},
		// x.filler's environmentId is Arcane's (no defaulting binding), x.env's
		// the server's; containerId restates its name, limit is short, orphanId names no
		// action that exists, cfg.environmentId is nested so judged, ref's
		// $defs text is short, other[].tag is the shared tag's first path; the
		// shared nodeId is noted on shared[].nodeId.
		"x.filler": {"param-filler:cfg.environmentId", "param-filler:containerId", "param-filler:environmentId", "param-filler:limit", "param-filler:orphanId", "param-filler:other[].tag", "param-filler:ref", "param-filler:short"},
	}
	if len(got) != len(want) {
		t.Fatalf("items = %v, want %v", got, want)
	}
	for id, w := range want {
		if !slices.Equal(got[id], w) {
			t.Errorf("%s = %v, want %v", id, got[id], w)
		}
	}
	c := counts(got)
	if c["actions"] != 5 || c["params"] != 2 || c["nested"] != 2 || c["filler"] != 8 || c["examples"] != 2 || c["nextSteps"] != 3 {
		t.Errorf("counts = %v", c)
	}
}

func TestCompare_Ratchet(t *testing.T) {
	baseline := map[string][]string{"x.a": {"example", "param:p"}, "x.gone": {"example"}}
	items := map[string][]string{"x.a": {"example", "next-steps"}, "x.new": {"param:q"}}
	got := compare(items, baseline)
	for _, want := range []string{
		"x.a: new gap next-steps: write it",
		"x.new: new gap param:q",
		"x.a: param:p is done or gone: run make discovery-baseline DOMAIN=x",
		"x.gone: example is done or gone",
	} {
		if !slices.ContainsFunc(got, func(p string) bool { return strings.Contains(p, want) }) {
			t.Errorf("no problem mentions %q: %q", want, got)
		}
	}
	if len(got) != 4 {
		t.Errorf("problems = %q", got)
	}
	if p := compare(baseline, baseline); len(p) != 0 {
		t.Errorf("the same items: %q", p)
	}
}

func TestBaseline_RoundTripAndRefusals(t *testing.T) {
	items := map[string][]string{"x.a": {"example"}}
	back, err := decodeBaseline(encodeBaseline(items))
	if err != nil || !slices.Equal(back["x.a"], items["x.a"]) {
		t.Fatalf("round trip = %v, %v", back, err)
	}
	if back, err = decodeBaseline(encodeBaseline(nil)); err != nil || len(back) != 0 {
		t.Fatalf("a domain without items = %v, %v", back, err)
	}
	if !bytes.Contains(encodeBaseline(nil), []byte(`"actions": {}`)) {
		t.Errorf("a domain without items: %s", encodeBaseline(nil))
	}
	for in, want := range map[string]string{
		`{"note":"n"}`:                        "no actions object",
		`{"note":"n","actions":{},"extra":1}`: "unknown field",
		`not json`:                            "invalid character",
		`{"note":"n","actions":{}} {}`:        "data after the baseline object",
		`{"note":"n","actions":{"x.a":["example","next-steps","example"]}}`: "x.a lists an item twice",
	} {
		if _, decErr := decodeBaseline([]byte(in)); decErr == nil || !strings.Contains(decErr.Error(), want) {
			t.Errorf("decodeBaseline(%s) = %v, want %q", in, decErr, want)
		}
	}
}

func TestWriteSummaryAndDomain(t *testing.T) {
	items := map[string][]string{"x.a": {"example", "param:p", "param:p.q", "param-filler:r.s"}, "y.b": {"next-steps"}}
	var b bytes.Buffer
	writeSummary(&b, items)
	if !strings.Contains(b.String(), "2 actions with open items: 2 undescribed parameters (1 top-level, 1 nested), 1 filler descriptions, 1 missing examples, 1 missing next-steps decisions") ||
		!strings.Contains(b.String(), "  x: 1, 2 (1, 1), 1, 1, 0\n  y: 1, 0 (0, 0), 0, 0, 1\n") {
		t.Errorf("summary:\n%s", b.String())
	}
	b.Reset()
	writeDomain(&b, items, "x")
	if b.String() != "x.a: example, param:p, param:p.q, param-filler:r.s\n" {
		t.Errorf("domain x:\n%s", b.String())
	}
	b.Reset()
	writeDomain(&b, items, "z")
	if b.String() != "z: no open items\n" {
		t.Errorf("domain z:\n%s", b.String())
	}
}

// repoCopy lays out a root holding a copy of the repository's baseline
// directory and returns it, the directory and a runner of the command on
// it.
func repoCopy(t *testing.T) (root, dir string, run func(args ...string) (int, string)) {
	t.Helper()
	root = t.TempDir()
	dir = filepath.Join(root, baselineDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join("..", "..", baselineDir)
	entries, err := os.ReadDir(src)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		data, readErr := os.ReadFile(filepath.Join(src, e.Name()))
		if readErr != nil {
			t.Fatal(readErr)
		}
		if err = os.WriteFile(filepath.Join(dir, e.Name()), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root, dir, func(args ...string) (int, string) {
		var out, errb bytes.Buffer
		code := realMain(append(args, "-root", root), &out, &errb)
		return code, out.String() + errb.String()
	}
}

func write(t *testing.T, path, data string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestRealMain_Modes runs the command on a copy of the repository's
// baseline: check passes, a stale file fails, update rewrites it.
func TestRealMain_Modes(t *testing.T) {
	_, dir, run := repoCopy(t)
	if code, out := run("-check"); code != 0 || !strings.Contains(out, "no new gaps") {
		t.Fatalf("check of the repository's baseline: %d %s", code, out)
	}
	if code, out := run(); code != 0 || !strings.Contains(out, "domain: actions") {
		t.Fatalf("summary: %d %s", code, out)
	}
	if code, out := run("-domain", "passkey"); code != 0 || out != "passkey: no open items\n" {
		t.Fatalf("passkey: %d %q", code, out)
	}
	passkey := filepath.Join(dir, "passkey.json")
	write(t, passkey, `{"note":"n","actions":{"passkey.rename":["example"]}}`)
	if code, out := run("-check"); code != 1 || !strings.Contains(out, "passkey.rename: example is done or gone: run make discovery-baseline DOMAIN=passkey") {
		t.Fatalf("check of a stale baseline: %d %s", code, out)
	}
	// Updating one domain rewrites its file only: port's stale entry (its
	// one action has its example) stays and fails.
	port := filepath.Join(dir, "port.json")
	write(t, port, `{"note":"n","actions":{"port.list":["example"]}}`)
	if code, out := run("-update", "-domain", "passkey"); code != 0 || !strings.Contains(out, "wrote 1 file(s) in docs/discovery-baseline") {
		t.Fatalf("update passkey: %d %s", code, out)
	}
	if code, out := run("-check"); code != 1 || strings.Contains(out, "passkey") || !strings.Contains(out, "port.list: example is done or gone") {
		t.Fatalf("check after updating passkey alone: %d %s", code, out)
	}
	// Updating every domain also removes a file of no domain.
	write(t, filepath.Join(dir, "nodomain.json"), `{"note":"n","actions":{}}`)
	if code, out := run("-update"); code != 0 || !strings.Contains(out, "wrote 53 file(s)") {
		t.Fatalf("update: %d %s", code, out)
	}
	if _, err := os.Stat(filepath.Join(dir, "nodomain.json")); !os.IsNotExist(err) {
		t.Errorf("the file of no domain is still there: %v", err)
	}
	if code, out := run("-check"); code != 0 {
		t.Fatalf("check after update failed: %s", out)
	}
}

// TestRealMain_CheckFiles: a missing domain file, a file of no domain, a
// stray entry and an action filed under another domain each fail the
// check.
func TestRealMain_CheckFiles(t *testing.T) {
	_, dir, run := repoCopy(t)
	if err := os.Remove(filepath.Join(dir, "port.json")); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "nodomain.json"), `{"note":"n","actions":{}}`)
	write(t, filepath.Join(dir, "README"), "x")
	write(t, filepath.Join(dir, "passkey"), "a domain's name without .json")
	if err := os.Mkdir(filepath.Join(dir, "sub.json"), 0o755); err != nil {
		t.Fatal(err)
	}

	write(t, filepath.Join(dir, "passkey.json"), `{"note":"n","actions":{"port.list":["example","next-steps"]}}`)
	code, out := run("-check")
	for _, want := range []string{
		"docs/discovery-baseline/port.json: missing: write it with go run ./cmd/audit_discovery -update -domain port",
		"docs/discovery-baseline/nodomain.json: not the baseline of a catalog domain",
		"docs/discovery-baseline/README: not the baseline of a catalog domain",
		"docs/discovery-baseline/passkey: not the baseline of a catalog domain",
		"docs/discovery-baseline/sub.json: not the baseline of a catalog domain",
		"docs/discovery-baseline/passkey.json: lists port.list, an action of another domain",
		"audit_discovery: 6 problem(s) against docs/discovery-baseline",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("check output lacks %q:\n%s", want, out)
		}
	}
	if code != 1 {
		t.Errorf("exit %d", code)
	}
}

// TestRealMain_Failures: a broken file, a missing directory, a directory
// update cannot write to, an unknown domain and a bad flag.
func TestRealMain_Failures(t *testing.T) {
	root, dir, run := repoCopy(t)
	write(t, filepath.Join(dir, "passkey.json"), "{")
	if code, out := run("-check"); code != 1 || !strings.Contains(out, "docs/discovery-baseline/passkey.json: decode") {
		t.Fatalf("broken baseline: %d %s", code, out)
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if code, out := run("-check"); code != 1 || !strings.Contains(out, "port.json: missing") {
		t.Fatalf("missing directory: %d %s", code, out)
	}
	if code, out := run("-update", "-domain", "nope"); code != 2 || !strings.Contains(out, `"nope" is not a domain of the catalog`) {
		t.Fatalf("unknown domain: %d %s", code, out)
	}
	if code, out := run("-domain", "nope"); code != 2 || !strings.Contains(out, `"nope" is not a domain of the catalog`) {
		t.Fatalf("report of an unknown domain: %d %s", code, out)
	}
	if code, out := run("-update", "-domain", "passkey"); code != 1 || !strings.Contains(out, "passkey.json") { // the OS words the error
		t.Fatalf("update into a missing directory: %d %s", code, out)
	}
	write(t, filepath.Join(root, "docs", "discovery-baseline"), "a file where the directory goes")
	// Windows answers a directory read of a file with "path not found", read
	// as a missing directory, so the failure comes from the first write
	// instead: both name the baseline path and exit 1.
	if code, out := run("-update"); code != 1 || !strings.Contains(out, "discovery-baseline") {
		t.Fatalf("update into a file: %d %s", code, out)
	}
	if code, out := run("-check"); code != 1 || !strings.Contains(out, "discovery-baseline") {
		t.Fatalf("check of a file: %d %s", code, out)
	}
	if code, _ := run("-nope"); code != 2 {
		t.Fatal("bad flag")
	}
}

// TestRealMain_UnwritableEntries: a domain file that is a directory cannot
// be read by the check nor written by the update, and an entry of no
// domain that is a non-empty directory cannot be removed.
func TestRealMain_UnwritableEntries(t *testing.T) {
	_, dir, run := repoCopy(t)
	passkey := filepath.Join(dir, "passkey.json")
	if err := os.Remove(passkey); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(passkey, 0o755); err != nil {
		t.Fatal(err)
	}
	if code, out := run("-check"); code != 1 || !strings.Contains(out, "read baseline") {
		t.Fatalf("check of a directory: %d %s", code, out)
	}
	if code, out := run("-update", "-domain", "passkey"); code != 1 || !strings.Contains(out, "passkey.json") {
		t.Fatalf("update of a directory: %d %s", code, out)
	}
	if err := os.Remove(passkey); err != nil {
		t.Fatal(err)
	}
	stray := filepath.Join(dir, "stray")
	if err := os.MkdirAll(filepath.Join(stray, "inside"), 0o755); err != nil {
		t.Fatal(err)
	}
	if code, out := run("-update"); code != 1 || !strings.Contains(out, "stray") {
		t.Fatalf("update with a stray directory: %d %s", code, out)
	}
}

// TestUnknownFiles_DirectoryNamedLikeADomain: a directory is never a
// domain's baseline file, even under a domain's name.
func TestUnknownFiles_DirectoryNamedLikeADomain(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "role.json"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "port.json"), "{}")
	got, err := unknownFiles(dir, []string{"port", "role"})
	if err != nil || !slices.Equal(got, []string{"role.json"}) {
		t.Errorf("unknownFiles = %v, %v", got, err)
	}
}

// TestWriteDeclared: the domain report lists the IDs a note marks
// external, with their source, and the paths whose example may hold "",
// with the reason, for the domain asked only.
func TestWriteDeclared(t *testing.T) {
	specs := []toolutil.ActionSpec{
		{ID: "s3_destination.create", Domain: "s3_destination", ParamNotes: map[string]toolutil.ParamNote{
			"accessKeyId": {Description: "d", ExternalID: "issued by the S3 provider", EmptyInExample: "ignored for a local bucket"},
			"bucket":      {Description: "d"},
			"region":      {Description: "d", EmptyInExample: "ignored by MinIO"},
		}},
		{ID: "x.y", Domain: "x", ParamNotes: map[string]toolutil.ParamNote{"cveId": {ExternalID: "the CVE list"}, "z": {EmptyInExample: "never"}}},
	}
	var b bytes.Buffer
	writeDeclared(&b, specs, "s3_destination")
	want := "s3_destination.create: external ID accessKeyId: issued by the S3 provider\n" +
		"s3_destination.create: empty in example accessKeyId: ignored for a local bucket\n" +
		"s3_destination.create: empty in example region: ignored by MinIO\n"
	if b.String() != want {
		t.Errorf("declared:\n%s", b.String())
	}
}
