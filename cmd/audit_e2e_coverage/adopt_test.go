// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/cmd/audit_e2e_coverage/ledger"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/gitfixture"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/netfixture"
)

// shaABC is the full SHA of the commit most adoption tests adopt.
const shaABC = "abc0000000000000000000000000000000000001"

// fakeGitHub serves the API calls adoption makes: runs by commit, a run, its
// artifacts, and the artifact's download through a redirect to another host
// (which must not see the token).
type fakeGitHub struct {
	api, storage *netfixture.Server
	runs         []ghRun
	artifacts    map[int64][]ghArtifact
	archives     map[int64][]byte
	leaked       bool
	requests     []string
	// fail makes an endpoint answer 500: "runs", "artifacts" or "run".
	fail map[string]bool
	// allNames lists every artifact whatever name is asked for.
	allNames bool
	// direct serves downloads without a redirect; noLocation redirects
	// without a Location.
	direct, noLocation bool
	// commits answers GET /repos/{repo}/commits/{ref}: the SHA a ref
	// resolves to (any other ref is GitHub's 422).
	commits map[string]string
}

func newFakeGitHub(t *testing.T) *fakeGitHub {
	t.Helper()
	f := &fakeGitHub{artifacts: map[int64][]ghArtifact{}, archives: map[int64][]byte{}, fail: map[string]bool{}}
	f.storage = netfixture.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			f.leaked = true
		}
		var id int64
		if _, err := fmt.Sscanf(r.URL.Path, "/blob/%d", &id); err != nil || f.archives[id] == nil {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(f.archives[id])
	}))
	f.api = netfixture.NewServer(t, http.HandlerFunc(f.serveAPI))
	return f
}

// serveAPI answers the API requests adoption makes.
func (f *fakeGitHub) serveAPI(w http.ResponseWriter, r *http.Request) {
	f.requests = append(f.requests, r.URL.RequestURI())
	if r.Header.Get("Authorization") != "Bearer tok-SECRET-1" {
		http.Error(w, `{"message":"Requires authentication"}`, http.StatusUnauthorized)
		return
	}
	if accept := r.Header.Get("Accept"); strings.HasPrefix(r.URL.Path, "/repos/") && accept != "application/vnd.github+json" {
		http.Error(w, `{"message":"unexpected Accept `+accept+`"}`, http.StatusNotAcceptable)
		return
	}
	var id int64
	switch {
	case strings.HasSuffix(r.URL.Path, "/actions/workflows/e2e.yml/runs") && f.fail["runs"],
		strings.HasSuffix(r.URL.Path, "/artifacts") && f.fail["artifacts"]:
		http.Error(w, `{"message":"Server Error"}`, http.StatusInternalServerError)
	case strings.HasSuffix(r.URL.Path, "/actions/workflows/e2e.yml/runs"):
		var out []ghRun
		for _, run := range f.runs {
			if run.HeadSHA == r.URL.Query().Get("head_sha") && run.Status == r.URL.Query().Get("status") {
				out = append(out, run)
			}
		}
		writeJSON(w, map[string]any{"workflow_runs": out})
	case strings.HasSuffix(r.URL.Path, "/artifacts"):
		_, _ = fmt.Sscanf(r.URL.Path, "/repos/jmrplens/arcane-mcp/actions/runs/%d/artifacts", &id)
		var out []ghArtifact
		for _, a := range f.artifacts[id] {
			if f.allNames || a.Name == r.URL.Query().Get("name") {
				out = append(out, a)
			}
		}
		writeJSON(w, map[string]any{"artifacts": out})
	case r.URL.Path == "/short":
		w.Header().Set("Content-Length", "100")
		_, _ = w.Write([]byte("short"))
	case r.URL.Path == "/notjson":
		_, _ = w.Write([]byte("hello"))
	case strings.HasPrefix(r.URL.Path, "/download/"):
		_, _ = fmt.Sscanf(r.URL.Path, "/download/%d", &id)
		switch {
		case f.direct:
			_, _ = w.Write(f.archives[id])
		case f.noLocation:
			w.WriteHeader(http.StatusFound)
		default:
			http.Redirect(w, r, f.storage.URL+fmt.Sprintf("/blob/%d?sig=secret", id), http.StatusFound)
		}
	default:
		f.serveRun(w, r)
	}
}

// serveRun answers GET /repos/{repo}/actions/runs/{id}.
// It answers GET /repos/{repo}/commits/{ref} too.
func (f *fakeGitHub) serveRun(w http.ResponseWriter, r *http.Request) {
	if ref, ok := strings.CutPrefix(r.URL.Path, "/repos/jmrplens/arcane-mcp/commits/"); ok {
		sha, known := f.commits[ref]
		if !known {
			http.Error(w, `{"message":"No commit found for SHA"}`, http.StatusUnprocessableEntity)
			return
		}
		writeJSON(w, map[string]any{"sha": sha})
		return
	}
	if f.fail["run"] {
		http.Error(w, `{"message":"Server Error"}`, http.StatusInternalServerError)
		return
	}
	var id int64
	if _, err := fmt.Sscanf(r.URL.Path, "/repos/jmrplens/arcane-mcp/actions/runs/%d", &id); err == nil {
		for _, run := range f.runs {
			if run.ID == id {
				writeJSON(w, run)
				return
			}
		}
	}
	http.Error(w, `{"message":"Not Found"}`, http.StatusNotFound)
}

func writeJSON(w http.ResponseWriter, v any) {
	raw, err := json.Marshal(v)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(raw)
}

// addRun registers a completed run of commit with an artifact holding rec
// (nil: an archive without the record).
func (f *fakeGitHub) addRun(t *testing.T, id int64, commit string, rec *record, artifact string) {
	t.Helper()
	run := ghRun{ID: id, HeadSHA: commit, Status: "completed", Conclusion: "success", RunAttempt: 1, Path: ".github/workflows/e2e.yml", HTMLURL: fmt.Sprintf("https://github.com/jmrplens/arcane-mcp/actions/runs/%d", id)}
	run.Repository.FullName = "jmrplens/arcane-mcp"
	run.Repository.Private = new(false)
	run.HeadRepository.FullName = "jmrplens/arcane-mcp"
	f.runs = append(f.runs, run)
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	if rec != nil {
		raw, err := encodeRecord(rec)
		if err != nil {
			t.Fatal(err)
		}
		w, err := zw.Create(recordRelPath)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write(raw)
	}
	w, err := zw.Create("site/src/content/docs/testing/e2e-coverage.md")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write([]byte("page"))
	if err = zw.Close(); err != nil {
		t.Fatal(err)
	}
	f.archives[id] = buf.Bytes()
	f.artifacts[id] = append(f.artifacts[id], ghArtifact{ID: id, Name: artifact, DownloadURL: f.api.URL + fmt.Sprintf("/download/%d", id)})
}

// ciRecord is a canonical record of the testdata catalog for commit, as the
// stdio leg on a GitHub runner folds it.
func ciRecord(t *testing.T, commit string) *record {
	t.Helper()
	l := mostlyCoveredLedger()
	l.Runs[0].Commit = commit
	rec, _, err := fold(l, *testdataCatalog("alpha.nope"), foldOptions{})
	if err != nil {
		t.Fatal(err)
	}
	rec.Run.CI = nil // set by the run it is adopted from
	return rec
}

func adoptFixture(t *testing.T, f *fakeGitHub, mutate func(*options)) (code int, out, errOut string, fx *fixture) {
	t.Helper()
	fx = newFixture(t, nil)
	writeTestFile(t, filepath.Join(fx.root, "test", "e2e", "untested.yaml"), "untested:\n  - {id: delta.never, reason: never}\n")
	code, out, errOut = fx.run(t, func(o *options) {
		o.adopt = true
		o.adoptOpts = adoptOptions{api: f.api.URL, repo: defaultRepo, artifact: defaultArtifact, token: "tok-SECRET-1"}
		mutate(o)
	})
	return code, out, errOut, fx
}

func TestUnit_Adopt_ByCommitWritesRecordAndPages(t *testing.T) {
	f := newFakeGitHub(t)
	f.addRun(t, 11, shaABC, ciRecord(t, shaABC), "e2e-coverage-http")
	f.addRun(t, 12, shaABC, ciRecord(t, shaABC), defaultArtifact)
	code, out, errOut, fx := adoptFixture(t, f, func(o *options) { o.adoptOpts.commit = shaABC })
	if code != exitOK || !strings.Contains(out, "e2e adopt: run 11") && !strings.Contains(out, "e2e adopt: run 12 (.github/workflows/e2e.yml, attempt 1) of commit abc000000000, artifact e2e-coverage-stdio") {
		t.Fatalf("code %d\n%s%s", code, out, errOut)
	}
	if f.leaked {
		t.Fatal("the token reached the storage host")
	}
	rec, err := loadRecord(filepath.Join(fx.root, recordRelPath))
	if err != nil {
		t.Fatal(err)
	}
	if rec.Run.CI == nil || *rec.Run.CI != (ledger.CIRun{Repository: "jmrplens/arcane-mcp", RunID: "12", RunAttempt: "1", Workflow: ".github/workflows/e2e.yml", Public: true}) {
		t.Fatalf("CI = %+v", rec.Run.CI)
	}
	for _, loc := range pageLocales {
		if _, err = os.Stat(filepath.Join(fx.root, loc.path)); err != nil {
			t.Errorf("page not written: %v", err)
		}
	}
	// The adopted record passes the committed record's check.
	if code, out, _ = fx.run(t, func(o *options) { o.checkRecord, o.checkPage = true, true }); code != exitOK {
		t.Fatalf("check after adoption: %d\n%s", code, out)
	}
}

func TestUnit_Adopt_ByRun(t *testing.T) {
	f := newFakeGitHub(t)
	f.addRun(t, 21, "def", ciRecord(t, "def"), defaultArtifact)
	if code, out, errOut, _ := adoptFixture(t, f, func(o *options) { o.adoptOpts.runID = 21 }); code != exitOK || !strings.Contains(out, "run 21") {
		t.Fatalf("code %d\n%s%s", code, out, errOut)
	}
}

func TestUnit_Adopt_Refusals(t *testing.T) {
	v1 := func(t *testing.T, c string) *record {
		t.Helper()
		r := ciRecord(t, c)
		r.Run.Host = testHost("1")
		return r
	}
	ciElsewhere := func(t *testing.T, c string) *record {
		t.Helper()
		r := ciRecord(t, c)
		r.Run.CI = &ledger.CIRun{Repository: "jmrplens/arcane-mcp", RunID: "999"}
		return r
	}
	tests := []struct {
		name     string
		setup    func(*testing.T, *fakeGitHub)
		mutate   func(*options)
		wantCode int
		want     string
	}{
		{"no token", nil, func(o *options) { o.adoptOpts.token = ""; o.adoptOpts.commit = shaABC }, exitUsage, "needs GITHUB_TOKEN"},
		{"nothing named", nil, func(*options) {}, exitUsage, "name the run to adopt"},
		{"no run of the commit", nil, func(o *options) { o.adoptOpts.commit = shaABC }, exitUsage, "no completed e2e.yml run of commit abc"},
		{"unknown run", nil, func(o *options) { o.adoptOpts.runID = 5 }, exitUsage, "404 Not Found"},
		{"run in progress", func(t *testing.T, f *fakeGitHub) {
			t.Helper()
			f.addRun(t, 31, shaABC, ciRecord(t, shaABC), defaultArtifact)
			f.runs[0].Status = "in_progress"
		}, func(o *options) { o.adoptOpts.runID = 31 }, exitUsage, "run 31 is in_progress"},
		{"a failed run", func(t *testing.T, f *fakeGitHub) {
			t.Helper()
			f.addRun(t, 43, shaABC, ciRecord(t, shaABC), defaultArtifact)
			f.runs[0].Conclusion = "failure"
		}, func(o *options) { o.adoptOpts.runID = 43 }, exitUsage, "run 43 (https://github.com/jmrplens/arcane-mcp/actions/runs/43) of commit abc000000000 ended failure, not success: only a fully green run is adopted"},
		{"a run without a conclusion", func(t *testing.T, f *fakeGitHub) {
			t.Helper()
			f.addRun(t, 44, shaABC, ciRecord(t, shaABC), defaultArtifact)
			f.runs[0].Conclusion = ""
		}, func(o *options) { o.adoptOpts.runID = 44 }, exitUsage, "ended no conclusion, not success"},
		{"the newest run of the commit failed", func(t *testing.T, f *fakeGitHub) {
			t.Helper()
			// Listed first but older: the newest is the higher ID.
			f.addRun(t, 45, shaABC, ciRecord(t, shaABC), defaultArtifact)
			f.addRun(t, 46, shaABC, ciRecord(t, shaABC), defaultArtifact)
			f.runs[1].Conclusion = "cancelled"
		}, func(o *options) { o.adoptOpts.commit = shaABC }, exitUsage, "run 46 (https://github.com/jmrplens/arcane-mcp/actions/runs/46) of commit abc000000000 ended cancelled, not success"},
		{"no green run of the commit has the artifact", func(t *testing.T, f *fakeGitHub) {
			t.Helper()
			f.addRun(t, 47, shaABC, ciRecord(t, shaABC), defaultArtifact)
			f.addRun(t, 48, shaABC, ciRecord(t, shaABC), "e2e-coverage-http")
			f.runs[0].Conclusion = "failure"
		}, func(o *options) { o.adoptOpts.commit = shaABC }, exitUsage, "no completed e2e.yml run of commit " + shaABC + " that succeeded has an unexpired artifact"},
		{"run without the artifact", func(t *testing.T, f *fakeGitHub) {
			t.Helper()
			f.addRun(t, 32, shaABC, ciRecord(t, shaABC), "e2e-coverage-http")
		}, func(o *options) { o.adoptOpts.runID = 32 }, exitUsage, "no unexpired artifact e2e-coverage-stdio"},
		{"archive without the record", func(t *testing.T, f *fakeGitHub) {
			t.Helper()
			f.addRun(t, 33, shaABC, nil, defaultArtifact)
		}, func(o *options) { o.adoptOpts.runID = 33 }, exitUsage, "no test/e2e/coverage-record.json in the archive"},
		{"another commit's record", func(t *testing.T, f *fakeGitHub) {
			t.Helper()
			f.addRun(t, 34, shaABC, ciRecord(t, "zzz"), defaultArtifact)
		}, func(o *options) { o.adoptOpts.runID = 34 }, exitUsage, "run 34 ran commit " + shaABC + ", but its record names zzz"},
		{"another run's record", func(t *testing.T, f *fakeGitHub) {
			t.Helper()
			f.addRun(t, 35, shaABC, ciElsewhere(t, shaABC), defaultArtifact)
		}, func(o *options) { o.adoptOpts.runID = 35 }, exitUsage, "says it comes from run 999"},
		{"another repository's run", func(t *testing.T, f *fakeGitHub) {
			t.Helper()
			f.addRun(t, 36, shaABC, ciRecord(t, shaABC), defaultArtifact)
			f.runs[0].Repository.FullName = "someone/else"
		}, func(o *options) { o.adoptOpts.runID = 36 }, exitUsage, "belongs to someone/else"},
		{"a fork's pull request run", func(t *testing.T, f *fakeGitHub) {
			t.Helper()
			f.addRun(t, 38, shaABC, ciRecord(t, shaABC), defaultArtifact)
			f.runs[0].HeadRepository.FullName = "forker/arcane-mcp"
		}, func(o *options) { o.adoptOpts.runID = 38 }, exitUsage, "ran code from forker/arcane-mcp"},
		{"an artifact URL on another host", func(t *testing.T, f *fakeGitHub) {
			t.Helper()
			f.addRun(t, 39, shaABC, ciRecord(t, shaABC), defaultArtifact)
			f.artifacts[39][0].DownloadURL = "https://elsewhere.invalid/download/39?sig=secret"
		}, func(o *options) { o.adoptOpts.runID = 39 }, exitUsage, "is not on 127.0.0.1"},
		{"an artifact URL on another host of the same scheme", func(t *testing.T, f *fakeGitHub) {
			t.Helper()
			f.addRun(t, 40, shaABC, ciRecord(t, shaABC), defaultArtifact)
			f.artifacts[40][0].DownloadURL = "http://elsewhere.invalid/download/40"
		}, func(o *options) { o.adoptOpts.runID = 40 }, exitUsage, "the artifact URL http://elsewhere.invalid/download/40 is not on 127.0.0.1"},
		{"an artifact URL on the same host with another scheme", func(t *testing.T, f *fakeGitHub) {
			t.Helper()
			f.addRun(t, 41, shaABC, ciRecord(t, shaABC), defaultArtifact)
			f.artifacts[41][0].DownloadURL = strings.Replace(f.artifacts[41][0].DownloadURL, "http://", "https://", 1)
		}, func(o *options) { o.adoptOpts.runID = 41 }, exitUsage, "is not on 127.0.0.1"},
		{"an artifact URL that does not parse", func(t *testing.T, f *fakeGitHub) {
			t.Helper()
			f.addRun(t, 42, shaABC, ciRecord(t, shaABC), defaultArtifact)
			f.artifacts[42][0].DownloadURL = "http://bad\x7f/download/42"
		}, func(o *options) { o.adoptOpts.runID = 42 }, exitUsage, "is not on 127.0.0.1"},
		{"a cgroup v1 record", func(t *testing.T, f *fakeGitHub) {
			t.Helper()
			f.addRun(t, 37, shaABC, v1(t, shaABC), defaultArtifact)
		}, func(o *options) { o.adoptOpts.runID = 37 }, exitFindings, "record-canonical: the committed record was measured on a cgroup v1 host"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("GITHUB_TOKEN", "")
			f := newFakeGitHub(t)
			if tt.setup != nil {
				tt.setup(t, f)
			}
			code, out, errOut, fx := adoptFixture(t, f, tt.mutate)
			if code != tt.wantCode || !strings.Contains(out+errOut, tt.want) {
				t.Fatalf("code %d, want %d %q\n%s%s", code, tt.wantCode, tt.want, out, errOut)
			}
			if strings.Contains(out+errOut, "tok-SECRET-1") || strings.Contains(out+errOut, "sig=secret") {
				t.Fatalf("a secret in the output:\n%s%s", out, errOut)
			}
			if _, err := os.Stat(filepath.Join(fx.root, recordRelPath)); err == nil {
				t.Fatal("a refused adoption wrote the record")
			}
		})
	}
}

func TestUnit_Adopt_Helpers(t *testing.T) {
	if redact("https://x/y?sig=1") != "https://x/y?…" || redact("https://x/y") != "https://x/y" {
		t.Error("redact")
	}
	if got := firstLine([]byte("  one\ntwo")); got != "one" {
		t.Errorf("firstLine = %q", got)
	}
	if got := firstLine([]byte(strings.Repeat("a", 300))); len(got) != 200+len("…") {
		t.Errorf("long firstLine = %d bytes", len(got))
	}
	if _, err := recordFromZip([]byte("not a zip")); err == nil || !strings.Contains(err.Error(), "read the archive") {
		t.Errorf("recordFromZip(junk) = %v", err)
	}
	f := newFakeGitHub(t)
	a := adoptOptions{api: f.api.URL, token: "tok-SECRET-1", client: http.DefaultClient}
	if _, err := a.get(f.api.URL+"/repos/jmrplens/arcane-mcp/actions/runs/1", "application/vnd.github+json", 4); err == nil || !strings.Contains(err.Error(), "404") {
		t.Errorf("a 404: %v", err)
	}
	f.addRun(t, 1, shaABC, ciRecord(t, shaABC), defaultArtifact)
	if _, err := a.get(f.api.URL+"/repos/jmrplens/arcane-mcp/actions/runs/1", "application/vnd.github+json", 4); err == nil || !strings.Contains(err.Error(), "more than 4 bytes") {
		t.Errorf("an oversized answer: %v", err)
	}
	var v struct{}
	if err := a.getJSON("/notjson", &v); err == nil || !strings.Contains(err.Error(), "decode") {
		t.Errorf("a non-JSON answer: %v", err)
	}
	if err := a.getJSON("/download/1", &v); err == nil || !strings.HasSuffix(err.Error(), "302 Found") || strings.Contains(err.Error(), "sig=") {
		t.Errorf("a redirect where an answer was due: %v", err)
	}
}

func TestUnit_CheckCanonical(t *testing.T) {
	canonical := func(t *testing.T) *record {
		t.Helper()
		rec, _, err := fold(mostlyCoveredLedger(), *testdataCatalog("alpha.nope"), foldOptions{})
		if err != nil {
			t.Fatal(err)
		}
		return rec
	}
	clean := &verdict{}
	checkCanonical(clean, canonical(t))
	if len(clean.Findings) != 0 {
		t.Fatalf("a canonical record: %v", clean.Findings)
	}
	for name, c := range map[string]struct {
		mutate func(*record)
		want   string
	}{
		"local":          {func(r *record) { r.Run.CI = nil }, "names no GitHub Actions run"},
		"no run id":      {func(r *record) { r.Run.CI.RunID = "" }, "names no GitHub Actions run"},
		"no repository":  {func(r *record) { r.Run.CI.Repository = "" }, "names no GitHub Actions run"},
		"http leg":       {func(r *record) { r.Run.Transport = "http" }, "comes from a run over http, and the canonical record is the stdio leg's"},
		"no transport":   {func(r *record) { r.Run.Transport = "" }, "over an unrecorded transport"},
		"cgroup v1":      {func(r *record) { r.Run.Host = testHost("1") }, "measured on a cgroup v1 host"},
		"no host":        {func(r *record) { r.Run.Host = nil }, "measured on an undescribed host"},
		"no cgroup info": {func(r *record) { r.Run.Host = testHost("") }, "measured on an undescribed host"},
	} {
		rec := canonical(t)
		c.mutate(rec)
		v := &verdict{}
		checkCanonical(v, rec)
		if len(v.Findings) != 1 || !strings.Contains(v.Findings[0], c.want) || !strings.Contains(v.Findings[0], "make e2e-coverage-adopt") {
			t.Errorf("%s: findings = %v", name, v.Findings)
		}
	}
}

func TestUnit_Fold_MixedCIRuns(t *testing.T) {
	l := mostlyCoveredLedger()
	second := l.Runs[0]
	second.ID, second.CI = "r2", &ledger.CIRun{Repository: "jmrplens/arcane-mcp", RunID: "43"}
	l.AddRun(second)
	if _, _, err := fold(l, *testdataCatalog("alpha.nope"), foldOptions{}); err == nil || !strings.Contains(err.Error(), "mixes runs of different CI runs") {
		t.Fatalf("err = %v", err)
	}
	for _, c := range []struct {
		a, b *ledger.CIRun
		want bool
	}{
		{nil, nil, true},
		{nil, &ledger.CIRun{RunID: "1"}, false},
		{&ledger.CIRun{RunID: "1"}, nil, false},
		{&ledger.CIRun{Repository: "r", RunID: "1", RunAttempt: "1"}, &ledger.CIRun{Repository: "r", RunID: "1", RunAttempt: "2"}, false},
		{&ledger.CIRun{Repository: "r", RunID: "1", Workflow: "a"}, &ledger.CIRun{Repository: "r", RunID: "1", Workflow: "b"}, true},
	} {
		if got := sameCI(c.a, c.b); got != c.want {
			t.Errorf("sameCI(%+v, %+v) = %v", c.a, c.b, got)
		}
	}
}

// TestUnit_Local: a development run folds beside the committed record,
// without pages, and is judged without the canonical rules; the committed
// record is judged with them.
func TestUnit_Local(t *testing.T) {
	l := mostlyCoveredLedger()
	l.Runs[0].CI, l.Runs[0].Host = nil, testHost("1")
	f := newFixture(t, l)
	writeTestFile(t, filepath.Join(f.root, "test", "e2e", "untested.yaml"), "untested:\n  - {id: delta.never, reason: never}\n")
	o, code := parseFlags([]string{"-record", "-local"}, &bytes.Buffer{})
	if code != exitOK || o.recordPath != localRecordRelPath {
		t.Fatalf("-record -local = %+v, %d", o, code)
	}
	code, out, errOut := f.run(t, func(o *options) { o.record, o.local, o.recordPath = true, true, localRecordRelPath })
	if code != exitOK || !strings.Contains(out, "wrote "+localRecordRelPath+" and no pages") {
		t.Fatalf("local record: %d\n%s%s", code, out, errOut)
	}
	for _, loc := range pageLocales {
		if _, err := os.Stat(filepath.Join(f.root, loc.path)); err == nil {
			t.Fatalf("a local record wrote %s", loc.path)
		}
	}
	if code, out, _ = f.run(t, func(o *options) { o.checkRecord, o.local, o.recordPath = true, true, localRecordRelPath }); code != exitOK {
		t.Fatalf("local check: %d\n%s", code, out)
	}
	if code, out, _ = f.run(t, func(o *options) { o.checkRecord, o.recordPath = true, localRecordRelPath }); code != exitFindings || !strings.Contains(out, "record-canonical") {
		t.Fatalf("canonical check of a local record: %d\n%s", code, out)
	}
	for _, args := range [][]string{{"-local", "-render"}, {"-local", "-check"}, {"-local", "-adopt"}, {"-adopt", "-record"}, {"-adopt", "-render"}} {
		if _, refused := parseFlags(args, &bytes.Buffer{}); refused != exitUsage {
			t.Errorf("%v accepted", args)
		}
	}
	if adopt, adoptCode := parseFlags([]string{"-adopt"}, &bytes.Buffer{}); adoptCode != exitOK || adopt.adoptOpts.artifact != defaultArtifact ||
		adopt.adoptOpts.repo != defaultRepo || adopt.adoptOpts.api != defaultAPI {
		t.Errorf("-adopt alone = %+v, %d", adopt.adoptOpts, adoptCode)
	}
	if explicit, _ := parseFlags([]string{"-record", "-local", "-record-path", "x.json"}, &bytes.Buffer{}); explicit.recordPath != "x.json" {
		t.Errorf("an explicit path was replaced: %s", explicit.recordPath)
	}
}

func TestUnit_RenderPage_CIRun(t *testing.T) {
	rec, _, err := fold(mostlyCoveredLedger(), *testdataCatalog("alpha.nope"), foldOptions{})
	if err != nil {
		t.Fatal(err)
	}
	rec.Run.CI.Public = true
	if page := string(renderPage(pageLocales[0], rec, *testdataCatalog())); !strings.Contains(page, "| CI run | [42](https://github.com/jmrplens/arcane-mcp/actions/runs/42), attempt 1 |") {
		t.Errorf("EN page:\n%s", page)
	}
	rec.Run.CI.RunAttempt = "3"
	if page := string(renderPage(pageLocales[1], rec, *testdataCatalog())); !strings.Contains(page, "| Ejecución de CI | [42](https://github.com/jmrplens/arcane-mcp/actions/runs/42), intento 3 |") {
		t.Errorf("ES page:\n%s", page)
	}
	rec.Run.CI = nil
	if page := string(renderPage(pageLocales[0], rec, *testdataCatalog())); !strings.Contains(page, "| CI run | none: a local run |") {
		t.Errorf("local page:\n%s", page)
	}
	if got := pageLocales[1].ci(&ledger.CIRun{RunID: "1"}); got != "ninguna: una ejecución local" {
		t.Errorf("no repository: %q", got)
	}
}

// TestUnit_RenderPage_CIRunNotPublic: a run nobody outside can open is
// named without a link, the commit too, and the page says why.
func TestUnit_RenderPage_CIRunNotPublic(t *testing.T) {
	rec, _, err := fold(mostlyCoveredLedger(), *testdataCatalog("alpha.nope"), foldOptions{})
	if err != nil {
		t.Fatal(err)
	}
	rec.Run.Commit = shaABC
	for i, want := range [][]string{
		{"| Commit | `abc000000000` (not public) |", "| CI run | 42, attempt 1 (not public) |", "neither can be opened"},
		{"| Commit | `abc000000000` (no público) |", "| Ejecución de CI | 42, intento 1 (no pública) |", "no se pueden abrir"},
	} {
		rec.Run.CI.Public = false
		page := string(renderPage(pageLocales[i], rec, *testdataCatalog()))
		for _, w := range want {
			if !strings.Contains(page, w) {
				t.Errorf("%s: no %q:\n%s", pageLocales[i].path, w, page)
			}
		}
		if strings.Contains(page, "/actions/runs/") {
			t.Errorf("%s links a run that is not public", pageLocales[i].path)
		}
		// A public run, and a local one, get neither the marks nor the note.
		rec.Run.CI.Public = true
		public := string(renderPage(pageLocales[i], rec, *testdataCatalog()))
		ci := rec.Run.CI
		rec.Run.CI = nil
		local := string(renderPage(pageLocales[i], rec, *testdataCatalog()))
		rec.Run.CI = ci
		for _, w := range want {
			if strings.Contains(public, w) || strings.Contains(local, w) {
				t.Errorf("%s: %q on a public or a local run's page", pageLocales[i].path, w)
			}
		}
	}
}

// TestUnit_Adopt_RunVisibility: only a run whose repository GitHub says is
// not private is recorded as public.
func TestUnit_Adopt_RunVisibility(t *testing.T) {
	for name, c := range map[string]struct {
		private *bool
		want    bool
	}{
		"public":   {new(false), true},
		"private":  {new(true), false},
		"not said": {nil, false},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFakeGitHub(t)
			f.addRun(t, 5, shaABC, ciRecord(t, shaABC), defaultArtifact)
			f.runs[0].Repository.Private = c.private
			a := adoptOptions{api: f.api.URL, repo: defaultRepo, artifact: defaultArtifact, token: "tok-SECRET-1", runID: 5}
			rec, _, err := fetchCIRecord(a)
			if err != nil {
				t.Fatal(err)
			}
			if rec.Run.CI.Public != c.want {
				t.Errorf("Public = %v, want %v", rec.Run.CI.Public, c.want)
			}
		})
	}
}

// zipWith is an archive holding name with content.
func zipWith(t *testing.T, name, content string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write([]byte(content))
	if err = zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// TestUnit_Adopt_FailuresOnTheWay: every failure of the API, the download
// and the archive is an error naming what failed, and nothing is adopted.
func TestUnit_Adopt_FailuresOnTheWay(t *testing.T) {
	tests := []struct {
		name  string
		setup func(*testing.T, *fakeGitHub)
		opts  func(*adoptOptions)
		want  string
	}{
		{"run lookup fails", func(t *testing.T, f *fakeGitHub) { t.Helper(); f.fail["run"] = true }, func(a *adoptOptions) { a.runID = 1 }, "500"},
		{"runs search fails", func(t *testing.T, f *fakeGitHub) { t.Helper(); f.fail["runs"] = true }, func(a *adoptOptions) { a.commit = shaABC }, "500"},
		{"artifacts of a named run fail", func(t *testing.T, f *fakeGitHub) {
			t.Helper()
			f.addRun(t, 1, shaABC, ciRecord(t, shaABC), defaultArtifact)
			f.fail["artifacts"] = true
		}, func(a *adoptOptions) { a.runID = 1 }, "500"},
		{"artifacts of a found run fail", func(t *testing.T, f *fakeGitHub) {
			t.Helper()
			f.addRun(t, 1, shaABC, ciRecord(t, shaABC), defaultArtifact)
			f.fail["artifacts"] = true
		}, func(a *adoptOptions) { a.commit = shaABC }, "500"},
		{"only other and expired artifacts", func(t *testing.T, f *fakeGitHub) {
			t.Helper()
			f.addRun(t, 1, shaABC, ciRecord(t, shaABC), "e2e-coverage-http")
			f.artifacts[1] = append(f.artifacts[1], ghArtifact{ID: 9, Name: defaultArtifact, Expired: true})
			f.allNames = true
		}, func(a *adoptOptions) { a.runID = 1 }, "no unexpired artifact"},
		{"archive gone from storage", func(t *testing.T, f *fakeGitHub) {
			t.Helper()
			f.addRun(t, 1, shaABC, ciRecord(t, shaABC), defaultArtifact)
			delete(f.archives, 1)
		}, func(a *adoptOptions) { a.runID = 1 }, "404"},
		{"redirect without a Location", func(t *testing.T, f *fakeGitHub) {
			t.Helper()
			f.addRun(t, 1, shaABC, ciRecord(t, shaABC), defaultArtifact)
			f.noLocation = true
		}, func(a *adoptOptions) { a.runID = 1 }, "without a usable Location"},
		{"storage unreachable", func(t *testing.T, f *fakeGitHub) {
			t.Helper()
			f.addRun(t, 1, shaABC, ciRecord(t, shaABC), defaultArtifact)
			f.storage.Stop()
		}, func(a *adoptOptions) { a.runID = 1 }, "GET http://"},
		{"record unreadable", func(t *testing.T, f *fakeGitHub) {
			t.Helper()
			f.addRun(t, 1, shaABC, nil, defaultArtifact)
			f.archives[1] = zipWith(t, recordRelPath, "{")
		}, func(a *adoptOptions) { a.runID = 1 }, "decode record"},
		{"API unreachable", func(t *testing.T, f *fakeGitHub) { t.Helper(); f.api.Stop() }, func(a *adoptOptions) { a.runID = 1 }, "GET http://"},
		{"bad API URL", nil, func(a *adoptOptions) { a.api = "http://bad\x7f"; a.runID = 1 }, "invalid control character"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeGitHub(t)
			if tt.setup != nil {
				tt.setup(t, f)
			}
			a := adoptOptions{api: f.api.URL, repo: defaultRepo, artifact: defaultArtifact, token: "tok-SECRET-1", client: &http.Client{}}
			tt.opts(&a)
			if _, _, err := fetchCIRecord(a); err == nil || !strings.Contains(err.Error(), tt.want) || strings.Contains(err.Error(), "tok-SECRET-1") {
				t.Fatalf("err = %v, want %q", err, tt.want)
			}
		})
	}
}

// TestUnit_Adopt_Variants: a download served without a redirect, a record
// at the archive's root, a record from the same run of another
// repository, and the adoption's own failures after the download.
func TestUnit_Adopt_Variants(t *testing.T) {
	f := newFakeGitHub(t)
	f.addRun(t, 1, shaABC, nil, defaultArtifact)
	raw, err := encodeRecord(ciRecord(t, shaABC))
	if err != nil {
		t.Fatal(err)
	}
	f.archives[1] = zipWith(t, "coverage-record.json", string(raw))
	f.direct = true
	a := adoptOptions{api: f.api.URL, repo: defaultRepo, artifact: defaultArtifact, token: "tok-SECRET-1", runID: 1}
	if rec, run, fetchErr := fetchCIRecord(a); fetchErr != nil || run.ID != 1 || rec.Run.CI.RunID != "1" {
		t.Fatalf("direct download at the root: %v", fetchErr)
	}

	other := ciRecord(t, shaABC)
	other.Run.CI = &ledger.CIRun{Repository: "someone/else", RunID: "2"}
	f.addRun(t, 2, shaABC, other, defaultArtifact)
	f.direct = false
	a.runID = 2
	if _, _, fetchErr := fetchCIRecord(a); fetchErr == nil || !strings.Contains(fetchErr.Error(), "comes from run 2 of someone/else") {
		t.Fatalf("same run id, other repository: %v", fetchErr)
	}

	f.addRun(t, 3, shaABC, ciRecord(t, shaABC), defaultArtifact)
	code, out, errOut, _ := adoptFixture(t, f, func(o *options) { o.adoptOpts.runID = 3; o.suite = "/nonexistent" })
	if code != exitUsage || !strings.Contains(errOut, "read suite") {
		t.Fatalf("bad suite: %d\n%s%s", code, out, errOut)
	}
	code, out, errOut, _ = adoptFixture(t, f, func(o *options) {
		o.adoptOpts.runID, o.now, o.recordPath = 3, nil, "test/e2e/untested.yaml/x.json"
	})
	if code != exitUsage || !strings.Contains(errOut, "create") {
		t.Fatalf("unwritable record: %d\n%s%s", code, out, errOut)
	}
	if got := pageLocales[0].ci(&ledger.CIRun{Repository: "o/r"}); got != "none: a local run" {
		t.Errorf("no run id: %q", got)
	}
	if sameCI(&ledger.CIRun{Repository: "a", RunID: "1"}, &ledger.CIRun{Repository: "b", RunID: "1"}) {
		t.Error("runs of two repositories are one")
	}
}

// TestUnit_Adopt_Edges: a record that names its own run is adopted; a
// download whose first request fails, an answer cut short, and archives
// whose record cannot be opened, fails its checksum or is too large are
// errors.
func TestUnit_Adopt_Edges(t *testing.T) {
	f := newFakeGitHub(t)
	own := ciRecord(t, shaABC)
	own.Run.CI = &ledger.CIRun{Repository: "jmrplens/arcane-mcp", RunID: "1"}
	f.addRun(t, 1, shaABC, own, defaultArtifact)
	a := adoptOptions{api: f.api.URL, repo: defaultRepo, artifact: defaultArtifact, token: "tok-SECRET-1", runID: 1}
	if _, _, err := fetchCIRecord(a); err != nil {
		t.Fatalf("a record naming its own run: %v", err)
	}

	dead := netfixture.DeadEndpoint(t)
	a.client = &http.Client{}
	if _, err := a.download(dead + "/download/1"); err == nil || !strings.Contains(err.Error(), "GET "+dead) {
		t.Fatalf("download unreachable: %v", err)
	}

	if _, err := a.get(f.api.URL+"/short", "", 1000); err == nil || !strings.Contains(err.Error(), "unexpected EOF") {
		t.Fatalf("an answer cut short: %v", err)
	}
	if body, exactErr := a.get(f.api.URL+"/notjson", "application/vnd.github+json", 5); exactErr != nil || string(body) != "hello" {
		t.Errorf("an answer of exactly the limit: %q %v", body, exactErr)
	}
	if got := firstLine([]byte(strings.Repeat("b", 200))); got != strings.Repeat("b", 200) {
		t.Errorf("200 bytes cut: %q", got)
	}
}

// TestUnit_RecordFromZip_Edges: archives whose record cannot be opened,
// fails its checksum, is exactly at or past the size limit.
func TestUnit_RecordFromZip_Edges(t *testing.T) {
	var unsupported bytes.Buffer
	zw := zip.NewWriter(&unsupported)
	zw.RegisterCompressor(99, func(w io.Writer) (io.WriteCloser, error) { return nopCloser{w}, nil })
	w, err := zw.CreateHeader(&zip.FileHeader{Name: recordRelPath, Method: 99})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write([]byte("{}"))
	if err = zw.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err = recordFromZip(unsupported.Bytes()); err == nil || !strings.Contains(err.Error(), "open "+recordRelPath) {
		t.Errorf("unsupported compression: %v", err)
	}

	var stored bytes.Buffer
	zw = zip.NewWriter(&stored)
	if w, err = zw.CreateHeader(&zip.FileHeader{Name: recordRelPath, Method: zip.Store}); err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write([]byte("RECORDDATA"))
	if err = zw.Close(); err != nil {
		t.Fatal(err)
	}
	corrupt := bytes.Replace(stored.Bytes(), []byte("RECORDDATA"), []byte("RECORDDATB"), 1)
	if _, err = recordFromZip(corrupt); err == nil || !strings.Contains(err.Error(), "read "+recordRelPath) {
		t.Errorf("checksum error: %v", err)
	}

	if data, exactErr := recordFromZip(zipWith(t, recordRelPath, strings.Repeat(" ", maxArtifactBytes))); exactErr != nil || len(data) != maxArtifactBytes {
		t.Errorf("a record of exactly the limit: %v", exactErr)
	}
	big := zipWith(t, recordRelPath, strings.Repeat(" ", maxArtifactBytes+1))
	if _, err = recordFromZip(big); err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Errorf("an oversized record: %v", err)
	}
}

// nopCloser makes a writer a WriteCloser.
type nopCloser struct{ io.Writer }

func (nopCloser) Close() error { return nil }

// TestUnit_Adopt_AbbreviatedCommit: an abbreviated commit is resolved to the
// one full SHA it names, locally or on GitHub, and the run is then searched
// and held with that full SHA; an ambiguous, unknown or malformed one is
// refused before any run is searched.
func TestUnit_Adopt_AbbreviatedCommit(t *testing.T) {
	other := "abc0000000000000000000000000000000000002"
	tests := []struct {
		name     string
		commit   string
		local    []string
		localErr error
		commits  map[string]string
		wantCode int
		want     []string
	}{
		{"local, unique", "abc0000", []string{shaABC}, nil, nil, exitOK, []string{"e2e adopt: commit abc0000 is " + shaABC + " (the local repository)", "e2e adopt: run 12"}},
		{"local, upper case", "ABC0000", []string{shaABC}, nil, nil, exitOK, []string{"is " + shaABC + " (the local repository)"}},
		{"full SHA, upper case", strings.ToUpper(shaABC), nil, nil, nil, exitOK, []string{"e2e adopt: run 12"}},
		{"on GitHub", "abc0000", nil, nil, map[string]string{"abc0000": shaABC}, exitOK, []string{"e2e adopt: commit abc0000 is " + shaABC + " (jmrplens/arcane-mcp on GitHub)"}},
		{"on GitHub, local repository unreadable", "abc0000", nil, errors.New("not a git repository"), map[string]string{"abc0000": shaABC}, exitOK, []string{"(jmrplens/arcane-mcp on GitHub)"}},
		{"ambiguous locally", "abc0000", []string{shaABC, other}, nil, map[string]string{"abc0000": shaABC}, exitUsage, []string{"-adopt-commit abc0000 is ambiguous: 2 commits of the local repository start with it (" + shaABC + ", " + other + ")"}},
		{"unknown", "abcdef0", nil, nil, nil, exitUsage, []string{"-adopt-commit abcdef0 names no single commit: no commit of the local repository starts with it, and jmrplens/arcane-mcp did not resolve it", "422", "give the full SHA"}},
		{"unknown, local repository unreadable", "abcdef0", nil, errors.New("not a git repository"), nil, exitUsage, []string{"the local repository could not be read (not a git repository)"}},
		{"GitHub resolves to another commit", "abc0000", nil, nil, map[string]string{"abc0000": "def0000000000000000000000000000000000003"}, exitUsage, []string{"which is not a commit starting with abc0000"}},
		{"GitHub answers no SHA", "abc0000", nil, nil, map[string]string{"abc0000": "cafe"}, exitUsage, []string{`answered "cafe"`}},
		{"too short", "abc000", nil, nil, nil, exitUsage, []string{`-adopt-commit "abc000" is not a commit SHA: give its hex SHA, full or abbreviated to at least 7 digits`}},
		{"git's shortest abbreviation is not enough", "abc0", nil, nil, nil, exitUsage, []string{`-adopt-commit "abc0" is not a commit SHA`}},
		{"a ref name", "HEAD", nil, nil, nil, exitUsage, []string{`-adopt-commit "HEAD" is not a commit SHA`}},
		{"a branch name", "release-2", nil, nil, nil, exitUsage, []string{`-adopt-commit "release-2" is not a commit SHA`}},
		{"too long", strings.Repeat("a", 65), nil, nil, nil, exitUsage, []string{"is not a commit SHA"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeGitHub(t)
			f.commits = tt.commits
			f.addRun(t, 12, shaABC, ciRecord(t, shaABC), defaultArtifact)
			f.addRun(t, 13, other, ciRecord(t, other), defaultArtifact)
			var asked []string
			code, out, errOut, fx := adoptFixture(t, f, func(o *options) {
				o.adoptOpts.commit = tt.commit
				o.adoptOpts.localCommits = func(dir, prefix string) ([]string, error) {
					asked = append(asked, dir+" "+prefix)
					return tt.local, tt.localErr
				}
			})
			for _, w := range tt.want {
				if code != tt.wantCode || !strings.Contains(out+errOut, w) {
					t.Fatalf("code %d, want %d %q\n%s%s", code, tt.wantCode, w, out, errOut)
				}
			}
			checkResolution(t, f, tt.commit, code, fx.root, asked)
		})
	}
}

// checkResolution checks what an adoption of commit asked: the runs are
// searched only by an adoption that succeeds, and only with the full SHA,
// and the local repository (the root) is asked only for a well-formed
// abbreviation.
func checkResolution(t *testing.T, f *fakeGitHub, commit string, code int, root string, asked []string) {
	t.Helper()
	searched := false
	for _, r := range f.requests {
		if strings.Contains(r, "/actions/workflows/") {
			searched = true
			if !strings.Contains(r, "head_sha="+shaABC) {
				t.Errorf("runs searched with %s, want the full SHA", r)
			}
		}
	}
	if searched != (code == exitOK) {
		t.Errorf("runs searched: %v, adoption code %d", searched, code)
	}
	lower := strings.ToLower(commit)
	wantAsked := !isFullSHA(lower) && hexSHA.MatchString(lower) && len(lower) >= minAbbrev && len(lower) <= sha256Len
	if (len(asked) > 0) != wantAsked {
		t.Errorf("local repository asked %v for %q", asked, commit)
	}
	for _, a := range asked {
		if !strings.HasPrefix(a, root+" ") {
			t.Errorf("local lookup in %q, want the root %s", a, root)
		}
	}
}

// TestUnit_FetchCIRecord_RefusesAnAbbreviatedCommit: the run search is never
// made with anything but a full SHA.
func TestUnit_FetchCIRecord_RefusesAnAbbreviatedCommit(t *testing.T) {
	f := newFakeGitHub(t)
	a := adoptOptions{api: f.api.URL, repo: defaultRepo, artifact: defaultArtifact, token: "tok-SECRET-1", commit: "abc0"}
	if _, _, err := fetchCIRecord(a); err == nil || !strings.Contains(err.Error(), "-adopt-commit abc0 is not a full SHA") {
		t.Fatalf("err = %v", err)
	}
	if len(f.requests) != 0 {
		t.Fatalf("requests made: %v", f.requests)
	}
}

// TestUnit_GitCommitsWithPrefix reads a real repository: a commit's prefix
// names it, a blob's prefix names no commit, an unknown prefix nothing, and
// a directory outside any repository is an error.
func TestUnit_GitCommitsWithPrefix(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	gitfixture.Isolate(t)
	dir := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false"}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q")
	writeTestFile(t, filepath.Join(dir, "a.txt"), "a\n")
	git("add", "a.txt")
	git("commit", "-q", "-m", "one")
	head := git("rev-parse", "HEAD")
	blob := git("rev-parse", "HEAD:a.txt")
	got, err := gitCommitsWithPrefix(dir, head[:7])
	if err != nil || len(got) != 1 || got[0] != head {
		t.Fatalf("commit prefix: %v, %v; want [%s]", got, err, head)
	}
	if got, err = gitCommitsWithPrefix(dir, blob[:10]); err != nil || len(got) != 0 {
		t.Fatalf("blob prefix: %v, %v; want none", got, err)
	}
	unknown := "0000"
	if strings.HasPrefix(head, unknown) || strings.HasPrefix(blob, unknown) {
		unknown = "ffff"
	}
	if got, err = gitCommitsWithPrefix(dir, unknown); err != nil || len(got) != 0 {
		t.Fatalf("unknown prefix: %v, %v; want none", got, err)
	}
	if _, err = gitCommitsWithPrefix(t.TempDir(), "abcd"); err == nil {
		t.Fatal("outside a repository: no error")
	}
}

// TestUnit_Adopt_AbbreviatedCommit_DefaultLookup: without a seam the local
// lookup is git's, in the root, which here is no repository, so GitHub
// resolves the prefix.
func TestUnit_Adopt_AbbreviatedCommit_DefaultLookup(t *testing.T) {
	f := newFakeGitHub(t)
	f.commits = map[string]string{"abc0000": shaABC}
	f.addRun(t, 12, shaABC, ciRecord(t, shaABC), defaultArtifact)
	code, out, errOut, _ := adoptFixture(t, f, func(o *options) { o.adoptOpts.commit = "abc0000" })
	if code != exitOK || !strings.Contains(out, "e2e adopt: commit abc0000 is "+shaABC+" (jmrplens/arcane-mcp on GitHub)") {
		t.Fatalf("code %d\n%s%s", code, out, errOut)
	}
}

// TestUnit_IsFullSHA: 40 or 64 lower-case hex digits, nothing else.
func TestUnit_IsFullSHA(t *testing.T) {
	for c, want := range map[string]bool{
		shaABC:                  true,
		strings.Repeat("e", 64): true,
		strings.Repeat("g", 40): false,
		strings.Repeat("g", 64): false,
		strings.ToUpper(shaABC): false,
		shaABC[:39]:             false,
		strings.Repeat("a", 41): false,
		"":                      false,
	} {
		if got := isFullSHA(c); got != want {
			t.Errorf("isFullSHA(%q) = %v, want %v", c, got, want)
		}
	}
}

// TestUnit_FetchCIRecord_NeedsAToken: fetchCIRecord refuses to run without
// a token whoever calls it.
func TestUnit_FetchCIRecord_NeedsAToken(t *testing.T) {
	if _, _, err := fetchCIRecord(adoptOptions{commit: shaABC}); !errors.Is(err, errNoToken) {
		t.Fatalf("err = %v, want errNoToken", err)
	}
}

// TestUnit_Adopt_GivenClientAndDir: a client and a lookup directory given
// to the adoption are the ones it uses.
func TestUnit_Adopt_GivenClientAndDir(t *testing.T) {
	f := newFakeGitHub(t)
	f.addRun(t, 12, shaABC, ciRecord(t, shaABC), defaultArtifact)
	used := false
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		used = true
		return http.DefaultTransport.RoundTrip(r)
	})}
	var dirs []string
	code, out, errOut, _ := adoptFixture(t, f, func(o *options) {
		o.adoptOpts.commit = "abc0000"
		o.adoptOpts.client = client
		o.adoptOpts.dir = "/elsewhere"
		o.adoptOpts.localCommits = func(dir, _ string) ([]string, error) {
			dirs = append(dirs, dir)
			return []string{shaABC}, nil
		}
	})
	if code != exitOK || !used || len(dirs) != 1 || dirs[0] != "/elsewhere" {
		t.Fatalf("code %d, client used %v, lookups in %v\n%s%s", code, used, dirs, out, errOut)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// TestUnit_GitCommitsWithPrefix_CatFileFails: a git whose cat-file fails
// (a stand-in on PATH) is an error, not an empty list.
func TestUnit_GitCommitsWithPrefix_CatFileFails(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in git is a shell script")
	}
	bin := t.TempDir()
	writeTestFile(t, filepath.Join(bin, "git"), "#!/bin/sh\ncase \"$3\" in rev-parse) echo "+shaABC+";; *) exit 7;; esac\n")
	if err := os.Chmod(filepath.Join(bin, "git"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	if got, err := gitCommitsWithPrefix(t.TempDir(), "abc0"); err == nil || !strings.Contains(err.Error(), "git cat-file") {
		t.Fatalf("got %v, %v; want the cat-file error", got, err)
	}
}

// TestUnit_Adopt_ByCommit_SkipsAnOlderFailedRun: when the newest run is
// green but lacks the artifact, an older green run that has it is taken,
// and a failed run between them is passed over, whatever order the API
// lists them in.
func TestUnit_Adopt_ByCommit_SkipsAnOlderFailedRun(t *testing.T) {
	f := newFakeGitHub(t)
	f.addRun(t, 51, shaABC, ciRecord(t, shaABC), defaultArtifact)
	f.addRun(t, 53, shaABC, ciRecord(t, shaABC), "e2e-coverage-http")
	f.addRun(t, 52, shaABC, ciRecord(t, shaABC), defaultArtifact)
	f.runs[2].Conclusion = "failure"
	code, out, errOut, _ := adoptFixture(t, f, func(o *options) { o.adoptOpts.commit = shaABC })
	if code != exitOK || !strings.Contains(out, "e2e adopt: run 51 ") {
		t.Fatalf("code %d\n%s%s", code, out, errOut)
	}
	for _, r := range f.requests {
		if strings.Contains(r, "/runs/52/artifacts") {
			t.Errorf("the failed run's artifacts were asked for: %s", r)
		}
	}
}
