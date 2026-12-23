// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package ledger

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUnit_Call_CountsByKindAndTest(t *testing.T) {
	tests := []struct {
		name string
		kind Kind
		ok   bool
		want Counts
	}{
		{"must success", KindMust, true, Counts{Calls: 1, Successes: 1, MustSuccesses: 1}},
		{"call success", KindCall, true, Counts{Calls: 1, Successes: 1}},
		{"call failure", KindCall, false, Counts{Calls: 1}},
		{"must fail as expected", KindMustFail, false, Counts{Calls: 1, ExpectedFailures: 1}},
		{"must fail that succeeded", KindMustFail, true, Counts{Calls: 1, Successes: 1}},
		{"cleanup", KindCleanup, true, Counts{Calls: 1, Successes: 1, Cleanups: 1}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l := New()
			l.Call("TestX/dynamic", "a.b", "dynamic", tt.kind, tt.ok, "boom")
			e := l.Actions["a.b"]["dynamic"]
			if e.Counts != tt.want || *e.Tests["TestX/dynamic"] != tt.want {
				t.Fatalf("counts = %+v / %+v, want %+v", e.Counts, *e.Tests["TestX/dynamic"], tt.want)
			}
			if wantErr := !tt.ok; (e.LastError == "boom") != wantErr {
				t.Fatalf("lastError = %q", e.LastError)
			}
		})
	}
}

func TestUnit_Call_UnattributedAndTruncated(t *testing.T) {
	l := New()
	long := strings.Repeat("é", maxErrorText)
	l.Call("", "a.b", "meta", KindCall, false, long)
	e := l.Actions["a.b"]["meta"]
	if e.Tests[Unattributed] == nil {
		t.Fatalf("no unattributed test: %v", e.Tests)
	}
	if !strings.HasSuffix(e.LastError, "…") || len(e.LastError) > maxErrorText+len("…") {
		t.Fatalf("not truncated on a rune boundary: %d bytes", len(e.LastError))
	}
	if strings.ContainsRune(strings.TrimSuffix(e.LastError, "…"), '\uFFFD') {
		t.Fatal("truncation split a rune")
	}
}

func TestUnit_TestDone_KeepsSkipReason(t *testing.T) {
	l := New()
	l.SkipReason("TestX/meta", "no network")
	l.TestDone("TestX/meta", StatusSkip, "")
	l.TestDone("TestY/meta", StatusPass, "")
	if got := l.Tests["TestX/meta"]; got.Status != StatusSkip || got.Reason != "no network" {
		t.Fatalf("TestX = %+v", got)
	}
	if got := l.Tests["TestY/meta"]; got.Status != StatusPass || got.Reason != "" {
		t.Fatalf("TestY = %+v", got)
	}
}

func TestUnit_SaveMerged_AddsUpRuns(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ledger.json")
	for i, test := range []string{"TestA/dynamic", "TestB/dynamic"} {
		l := New()
		l.Call(test, "a.b", "dynamic", KindMust, true, "")
		l.Call(test, "a.c", "dynamic", KindCall, false, "err"+test)
		l.TestDone(test, StatusPass, "")
		l.TestDone("TestA/dynamic", []string{StatusPass, StatusFail}[i], "")
		l.AddRun(Run{ID: test})
		if err := l.SaveMerged(path); err != nil {
			t.Fatal(err)
		}
	}
	got, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Runs) != 2 || got.Successes("a.b", "dynamic") != 2 || got.Successes("a.b", "meta") != 0 {
		t.Fatalf("merged = %+v", got)
	}
	if e := got.Actions["a.c"]["dynamic"]; e.LastError != "errTestB/dynamic" || len(e.SortedTests()) != 2 {
		t.Fatalf("a.c = %+v", e)
	}
	if got.Tests["TestA/dynamic"].Status != StatusFail {
		t.Fatalf("later status did not win: %+v", got.Tests["TestA/dynamic"])
	}
}

// Only a version 3 ledger carries what the server's audit log said; 2 and 1
// still decode, confirming nothing.
func TestUnit_Decode_Confirming(t *testing.T) {
	for raw, want := range map[string]bool{`{"version":3}`: true, `{"version":2}`: false, `{"a.b":{}}`: false} {
		l, err := Decode([]byte(raw))
		if err != nil || l.Confirming() != want {
			t.Errorf("%s: confirming %v, %v; want %v", raw, l != nil && l.Confirming(), err, want)
		}
		if raw == `{"a.b":{}}` && (l == nil || l.Version != 1) {
			t.Errorf("an unversioned ledger reads as version %v", l)
		}
	}
}

func TestUnit_Decode_Versions(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		wantErr string
		check   func(*testing.T, *Ledger)
	}{
		{"version 1", `{"a.b":{"dynamic":{"calls":2,"successes":1}}}`, "", func(t *testing.T, l *Ledger) {
			t.Helper()
			if l.Successes("a.b", "dynamic") != 1 || len(l.Runs) != 0 {
				t.Fatalf("v1 = %+v", l)
			}
		}},
		{"version 2 empty", `{"version":2}`, "", func(t *testing.T, l *Ledger) {
			t.Helper()
			if l.Actions == nil || l.Tests == nil {
				t.Fatal("maps not initialized")
			}
		}},
		{"version 2 with a nil entry", `{"version":2,"actions":{"a.b":{"dynamic":null}}}`, "", func(t *testing.T, l *Ledger) {
			t.Helper()
			if l.Successes("a.b", "dynamic") != 0 {
				t.Fatal("nil entry counted")
			}
			other := New()
			other.Merge(l)
		}},
		{"unknown version", `{"version":4}`, "version 4", nil},
		{"bad version", `{"version":"x"}`, "version", nil},
		{"bad v2 body", `{"version":2,"runs":{}}`, "decode ledger", nil},
		{"bad v1 body", `{"a.b":{"dynamic":3}}`, "version 1", nil},
		{"not json", `[`, "decode ledger", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l, err := Decode([]byte(tt.raw))
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			tt.check(t, l)
		})
	}
}

func TestUnit_LoadAndSave_Errors(t *testing.T) {
	dir := t.TempDir()
	if _, err := Load(filepath.Join(dir, "none.json")); err == nil {
		t.Fatal("missing file loaded")
	}
	bad := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(bad, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := New().SaveMerged(bad); err == nil {
		t.Fatal("merged into a corrupt ledger")
	}
	if err := New().SaveMerged(filepath.Join(dir, "no", "such", "dir.json")); err == nil {
		t.Fatal("wrote into a missing directory")
	}
	blocked := filepath.Join(dir, "file")
	if err := os.WriteFile(blocked, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := New().SaveMerged(filepath.Join(blocked, "x.json")); err == nil {
		t.Fatal("stat through a file succeeded")
	}
}

func TestUnit_TopLevel_StripsSubtests(t *testing.T) {
	for in, want := range map[string]string{"TestA/dynamic/x": "TestA", "TestB": "TestB"} {
		if got := TopLevel(in); got != want {
			t.Errorf("TopLevel(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestUnit_Truncate_Boundaries: a text of exactly the limit is kept, one
// byte more is cut at the limit, a cut inside a rune steps back to its
// start, and bytes that start no rune at all are cut to nothing.
func TestUnit_Truncate_Boundaries(t *testing.T) {
	exact := strings.Repeat("a", maxErrorText)
	odd := "a" + strings.Repeat("é", maxErrorText)
	cases := []struct{ name, in, want string }{
		{"at the limit", exact, exact},
		{"one byte over", exact + "b", exact + "…"},
		{"inside a rune", odd, odd[:maxErrorText-1] + "…"},
		{"no rune start", strings.Repeat("\x80", maxErrorText+1), "…"},
	}
	for _, c := range cases {
		if got := truncate(c.in); got != c.want {
			t.Errorf("%s: truncate = %d bytes %q, want %d bytes", c.name, len(got), got[max(0, len(got)-8):], len(c.want))
		}
	}
}

func TestUnit_KernelSeries(t *testing.T) {
	for in, want := range map[string]string{
		"6.18.44-fc-v242":  "6.18",
		"6.8.0-1017-azure": "6.8",
		"5.15":             "5.15",
		"10.0.26100":       "10.0",
		"6":                "",
		"linuxkit-6.6":     "",
		"":                 "",
	} {
		if got := KernelSeries(in); got != want {
			t.Errorf("KernelSeries(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestUnit_CIFromEnv(t *testing.T) {
	env := map[string]string{
		"GITHUB_ACTIONS": "true", "GITHUB_REPOSITORY": "o/r", "GITHUB_RUN_ID": "7", "GITHUB_RUN_ATTEMPT": "2",
		"GITHUB_WORKFLOW_REF": "o/r/.github/workflows/e2e.yml@refs/heads/main",
	}
	ci := CIFromEnv(func(k string) string { return env[k] })
	if ci == nil || *ci != (CIRun{Repository: "o/r", RunID: "7", RunAttempt: "2", Workflow: "o/r/.github/workflows/e2e.yml@refs/heads/main"}) {
		t.Fatalf("CIFromEnv = %+v", ci)
	}
	env["GITHUB_RUN_ID"] = ""
	if ci = CIFromEnv(func(k string) string { return env[k] }); ci != nil {
		t.Errorf("no run id: %+v", ci)
	}
	env["GITHUB_RUN_ID"], env["GITHUB_ACTIONS"] = "7", ""
	if ci = CIFromEnv(func(k string) string { return env[k] }); ci != nil {
		t.Errorf("outside GitHub Actions: %+v", ci)
	}
}

// Dispatched counts what the audit record said: an ok outcome confirms the
// call (and asserts a Must), a preview counts as one, a cleanup and any
// other outcome add nothing; merging keeps the older version.
func TestUnit_Dispatched(t *testing.T) {
	l := New()
	for _, c := range []struct {
		kind    Kind
		outcome string
	}{
		{KindMust, OutcomeOK},
		{KindCall, OutcomeOK},
		{KindMust, OutcomePreviewed},
		{KindCleanup, OutcomeOK},
		{KindMust, "error"},
	} {
		l.Dispatched("TestX/dynamic", "a.b", "dynamic", c.kind, c.outcome, true)
	}
	l.Dispatched("", "a.c", "meta", KindMust, OutcomeOK, true)
	e := l.Actions["a.b"]["dynamic"]
	if e.Asserted != 1 || e.Confirmed != 2 || e.Previews != 1 || e.Calls != 0 {
		t.Fatalf("entry %+v", e.Counts)
	}
	if got := *e.Tests["TestX/dynamic"]; got != e.Counts {
		t.Fatalf("test counts %+v, want %+v", got, e.Counts)
	}
	if l.Actions["a.c"]["meta"].Tests[Unattributed].Asserted != 1 {
		t.Fatal("an unattributed record was not filed as such")
	}
	// An outcome that is neither ok nor previewed records nothing at all.
	other := New()
	for _, outcome := range []string{"error", "refused", "declined"} {
		other.Dispatched("TestX/dynamic", "a.b", "dynamic", KindMust, outcome, true)
	}
	// An ok record matched to a call whose own result failed confirms
	// nothing of it.
	other.Dispatched("TestX/dynamic", "a.b", "dynamic", KindMust, OutcomeOK, false)
	if len(other.Actions) != 0 {
		t.Fatalf("failed outcomes recorded: %+v", other.Actions)
	}
	old := New()
	old.Version = 2
	l.Merge(old)
	if l.Version != 2 || l.Confirming() {
		t.Fatalf("merged version %d", l.Version)
	}
	merged := New()
	merged.Merge(New())
	if merged.Version != Version {
		t.Fatalf("version %d after merging two current ledgers", merged.Version)
	}
}
