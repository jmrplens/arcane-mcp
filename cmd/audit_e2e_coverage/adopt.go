// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"archive/zip"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/cmd/audit_e2e_coverage/ledger"
)

// Adoption takes the canonical record (D59) from a GitHub Actions run: the
// coverage record the stdio leg of e2e.yml folded and uploaded, found by
// commit (the newest completed e2e.yml run of it that has the artifact) or
// named by run (any workflow, such as a release run whose E2E gate called
// e2e.yml). The record is held to the run (same commit, a run of this
// repository), given the run as its CI provenance, reclassified under the
// current declarations and judged as the committed record would be; only a
// record without findings is written, with both pages.

// Defaults of the adoption flags.
const (
	defaultAPI      = "https://api.github.com"
	defaultRepo     = "jmrplens/arcane-mcp"
	defaultArtifact = "e2e-coverage-stdio"
	// adoptWorkflow is the workflow searched by commit.
	adoptWorkflow = "e2e.yml"
	// maxArtifactBytes bounds the artifact archive read into memory; the
	// record and the two pages are well under 1 MiB.
	maxArtifactBytes = 32 << 20
	// maxAPIBytes bounds one API answer.
	maxAPIBytes = 8 << 20
)

// adoptOptions name the run to adopt from.
type adoptOptions struct {
	api, repo, artifact, commit, token string
	runID                              int64
	client                             *http.Client
	// dir is the local repository an abbreviated commit is looked up in.
	dir string
	// localCommits lists the commits of dir whose SHA starts with a prefix
	// (gitCommitsWithPrefix; a seam for tests).
	localCommits func(dir, prefix string) ([]string, error)
}

// ghRun is the part of a workflow run adoption reads.
type ghRun struct {
	ID         int64  `json:"id"`
	HeadSHA    string `json:"head_sha"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
	RunAttempt int    `json:"run_attempt"`
	Path       string `json:"path"`
	HTMLURL    string `json:"html_url"`
	Repository struct {
		FullName string `json:"full_name"`
		// Private is nil when the answer does not say.
		Private *bool `json:"private"`
	} `json:"repository"`
	// HeadRepository is where the run's commit and workflow came from: a
	// pull request from a fork runs in this repository with the fork's
	// workflow file, which could upload any record for a commit it shares.
	HeadRepository struct {
		FullName string `json:"full_name"`
	} `json:"head_repository"`
}

// ghArtifact is the part of an artifact adoption reads.
type ghArtifact struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Expired     bool   `json:"expired"`
	DownloadURL string `json:"archive_download_url"`
}

// errNoToken is adoption without a token: GitHub serves artifacts only to an
// authenticated caller, public repositories included.
var errNoToken = errors.New("adoption needs GITHUB_TOKEN (GitHub serves artifacts only to an authenticated caller; a token with actions:read is enough)")

// fetchCIRecord finds the run, downloads its record and holds it to the run.
func fetchCIRecord(a adoptOptions) (*record, *ghRun, error) {
	if a.token == "" {
		return nil, nil, errNoToken
	}
	if a.client == nil {
		a.client = &http.Client{Timeout: 2 * time.Minute}
	}
	if a.runID == 0 && a.commit != "" && !isFullSHA(a.commit) {
		return nil, nil, fmt.Errorf("-adopt-commit %s is not a full SHA: resolve it first (resolveCommit)", a.commit)
	}
	run, art, err := a.findRun()
	if err != nil {
		return nil, nil, err
	}
	if hostErr := a.sameHost(art.DownloadURL); hostErr != nil {
		return nil, nil, hostErr
	}
	raw, err := a.download(art.DownloadURL)
	if err != nil {
		return nil, nil, err
	}
	data, err := recordFromZip(raw)
	if err != nil {
		return nil, nil, fmt.Errorf("artifact %s of run %d: %w", art.Name, run.ID, err)
	}
	rec, err := decodeRecord(data)
	if err != nil {
		return nil, nil, fmt.Errorf("artifact %s of run %d: %w", art.Name, run.ID, err)
	}
	if holdErr := holdToRun(rec, run, a.repo); holdErr != nil {
		return nil, nil, holdErr
	}
	return rec, run, nil
}

// holdToRun checks the record against the run it was downloaded from and
// records that run as its CI provenance.
func holdToRun(rec *record, run *ghRun, repo string) error {
	if !strings.EqualFold(run.Repository.FullName, repo) {
		return fmt.Errorf("run %d belongs to %s, not %s", run.ID, run.Repository.FullName, repo)
	}
	if !strings.EqualFold(run.HeadRepository.FullName, repo) {
		return fmt.Errorf("run %d ran code from %s, not %s: only this repository's own runs are adopted", run.ID, run.HeadRepository.FullName, repo)
	}
	if rec.Run.Commit != run.HeadSHA {
		return fmt.Errorf("run %d ran commit %s, but its record names %s", run.ID, run.HeadSHA, rec.Run.Commit)
	}
	id := strconv.FormatInt(run.ID, 10)
	if ci := rec.Run.CI; ci != nil && (ci.RunID != id || !strings.EqualFold(ci.Repository, repo)) {
		return fmt.Errorf("the record of run %d says it comes from run %s of %s", run.ID, ci.RunID, ci.Repository)
	}
	private := run.Repository.Private
	rec.Run.CI = &ledger.CIRun{
		Repository: run.Repository.FullName, RunID: id, RunAttempt: strconv.Itoa(run.RunAttempt), Workflow: run.Path,
		Public: private != nil && !*private,
	}
	return nil
}

// findRun resolves the run and its artifact: the named run, or the newest
// completed e2e.yml run of the commit that still has the artifact.
func (a adoptOptions) findRun() (*ghRun, *ghArtifact, error) {
	if a.runID != 0 {
		return a.namedRun()
	}
	if a.commit == "" {
		return nil, nil, errors.New("name the run to adopt: a commit (-adopt-commit) or a run (-adopt-run)")
	}
	var page struct {
		Runs []ghRun `json:"workflow_runs"`
	}
	q := url.Values{"head_sha": {a.commit}, "status": {"completed"}, "per_page": {"20"}}
	if err := a.getJSON(fmt.Sprintf("/repos/%s/actions/workflows/%s/runs?%s", a.repo, adoptWorkflow, q.Encode()), &page); err != nil {
		return nil, nil, err
	}
	// The newest run decides: a commit whose last completed run is not
	// green is not adopted from an older green one. Run IDs only grow, so
	// the highest is the newest (a re-run keeps its ID and reports its
	// last attempt's conclusion).
	slices.SortStableFunc(page.Runs, func(x, y ghRun) int { return cmp.Compare(y.ID, x.ID) })
	if len(page.Runs) > 0 && page.Runs[0].Conclusion != conclusionSuccess {
		return nil, nil, notGreen(&page.Runs[0])
	}
	for i := range page.Runs {
		if page.Runs[i].Conclusion != conclusionSuccess {
			continue
		}
		art, err := a.artifactOf(page.Runs[i].ID)
		if errors.Is(err, errNoArtifact) {
			continue
		}
		if err != nil {
			return nil, nil, err
		}
		return &page.Runs[i], art, nil
	}
	return nil, nil, fmt.Errorf("no completed %s run of commit %s that succeeded has an unexpired artifact %s: dispatch e2e.yml on it and wait", adoptWorkflow, a.commit, a.artifact)
}

// conclusionSuccess is the conclusion of a fully green run, the only kind
// adopted.
const conclusionSuccess = "success"

// notGreen refuses a run that did not succeed: the canonical record comes
// only from a fully green run.
func notGreen(run *ghRun) error {
	conclusion := run.Conclusion
	if conclusion == "" {
		conclusion = "no conclusion"
	}
	return fmt.Errorf("run %d (%s) of commit %s ended %s, not success: only a fully green run is adopted; fix the cause and dispatch e2e.yml again", run.ID, run.HTMLURL, shortCommit(run.HeadSHA), conclusion)
}

// namedRun resolves the run -adopt-run names and its artifact: it must have
// completed and succeeded.
func (a adoptOptions) namedRun() (*ghRun, *ghArtifact, error) {
	var run ghRun
	if err := a.getJSON(fmt.Sprintf("/repos/%s/actions/runs/%d", a.repo, a.runID), &run); err != nil {
		return nil, nil, err
	}
	if run.Status != "completed" {
		return nil, nil, fmt.Errorf("run %d is %s: wait for it to complete", run.ID, run.Status)
	}
	if run.Conclusion != conclusionSuccess {
		return nil, nil, notGreen(&run)
	}
	art, err := a.artifactOf(run.ID)
	if errors.Is(err, errNoArtifact) {
		return nil, nil, fmt.Errorf("run %d has no unexpired artifact %s", run.ID, a.artifact)
	}
	if err != nil {
		return nil, nil, err
	}
	return &run, art, nil
}

// hexSHA is a commit SHA written in lower-case hex, full or abbreviated.
var hexSHA = regexp.MustCompile(`^[0-9a-f]+$`)

// Lengths of a commit SHA: the shortest abbreviation taken (git's default
// abbreviation, which is what git log --oneline and GitHub show), and a full
// SHA-1 or SHA-256 name.
const (
	minAbbrev  = 7
	sha1Len    = 40
	sha256Len  = 64
	maxListed  = 5
	commitsAPI = "/repos/%s/commits/%s"
	// gitTimeout bounds the local lookup (git answers at once).
	gitTimeout = 30 * time.Second
)

// isFullSHA reports a full commit name: 40 (SHA-1) or 64 (SHA-256) hex
// digits in lower case.
func isFullSHA(c string) bool {
	return (len(c) == sha1Len || len(c) == sha256Len) && hexSHA.MatchString(c)
}

// resolveCommit turns the commit to adopt into its full SHA, which the
// workflow-runs search matches exactly (GitHub's head_sha filter takes no
// abbreviation). A full SHA is taken as it is. An abbreviated one, at least
// seven hex digits, must name exactly one commit: of the local repository
// (a.dir), or, when the local repository has none, of the repository on
// GitHub (its commits API, which resolves an unambiguous prefix and refuses
// an ambiguous one). A prefix that names several local commits, or no
// commit anywhere, is refused. It returns the full SHA and where it was
// found ("" for a full SHA). Whatever it returns, the run is then found and
// held to that full SHA exactly as for a full SHA given.
func (a adoptOptions) resolveCommit() (full, where string, err error) {
	c := strings.ToLower(strings.TrimSpace(a.commit))
	if isFullSHA(c) {
		return c, "", nil
	}
	if len(c) < minAbbrev || len(c) > sha256Len || !hexSHA.MatchString(c) {
		return "", "", fmt.Errorf("-adopt-commit %q is not a commit SHA: give its hex SHA, full or abbreviated to at least %d digits", a.commit, minAbbrev)
	}
	list := a.localCommits
	if list == nil {
		list = gitCommitsWithPrefix
	}
	local, localErr := list(a.dir, c)
	if len(local) > 1 {
		shown := local[:min(len(local), maxListed)]
		return "", "", fmt.Errorf("-adopt-commit %s is ambiguous: %d commits of the local repository start with it (%s): give more digits or the full SHA", c, len(local), strings.Join(shown, ", "))
	}
	if len(local) == 1 {
		return local[0], "the local repository", nil
	}
	var answer struct {
		SHA string `json:"sha"`
	}
	apiErr := a.getJSON(fmt.Sprintf(commitsAPI, a.repo, c), &answer)
	if apiErr == nil {
		if isFullSHA(answer.SHA) && strings.HasPrefix(answer.SHA, c) {
			return answer.SHA, a.repo + " on GitHub", nil
		}
		apiErr = fmt.Errorf("it answered %q, which is not a commit starting with %s", answer.SHA, c)
	}
	why := "no commit of the local repository starts with it"
	if localErr != nil {
		why = "the local repository could not be read (" + localErr.Error() + ")"
	}
	return "", "", fmt.Errorf("-adopt-commit %s names no single commit: %s, and %s did not resolve it (%w): give the full SHA", c, why, a.repo, apiErr)
}

// gitCommitsWithPrefix lists the commits of the repository at dir whose SHA
// starts with prefix (objects of other kinds that share it are left out),
// sorted.
func gitCommitsWithPrefix(dir, prefix string) ([]string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), gitTimeout)
	defer cancel()
	// dir is the -root flag and prefix hex digits resolveCommit checked.
	out, err := exec.CommandContext(ctx, "git", "-C", dir, "rev-parse", "--disambiguate="+prefix).Output() //nolint:gosec // see above
	if err != nil {
		return nil, fmt.Errorf("git rev-parse --disambiguate: %w", err)
	}
	if strings.TrimSpace(string(out)) == "" {
		return nil, nil
	}
	cmd := exec.CommandContext(ctx, "git", "-C", dir, "cat-file", "--batch-check=%(objecttype) %(objectname)") //nolint:gosec // dir as above
	cmd.Stdin = bytes.NewReader(out)
	typed, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git cat-file: %w", err)
	}
	var commits []string
	for line := range strings.Lines(string(typed)) {
		if name, ok := strings.CutPrefix(strings.TrimSpace(line), "commit "); ok {
			commits = append(commits, name)
		}
	}
	slices.Sort(commits)
	return commits, nil
}

// sameHost refuses an artifact URL that is not on the API's host: the token
// goes with that first request.
func (a adoptOptions) sameHost(raw string) error {
	api, err := url.Parse(a.api)
	if err != nil {
		return fmt.Errorf("the API address %q: %w", a.api, err)
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != api.Scheme || !strings.EqualFold(u.Host, api.Host) {
		return fmt.Errorf("the artifact URL %s is not on %s: the token is sent only there", redact(raw), api.Host)
	}
	return nil
}

// errNoArtifact is a run without an unexpired artifact of the adopted name.
var errNoArtifact = errors.New("no such artifact")

// artifactOf returns the run's unexpired artifact of the adopted name, or
// errNoArtifact.
func (a adoptOptions) artifactOf(runID int64) (*ghArtifact, error) {
	var page struct {
		Artifacts []ghArtifact `json:"artifacts"`
	}
	q := url.Values{"name": {a.artifact}, "per_page": {"100"}}
	if err := a.getJSON(fmt.Sprintf("/repos/%s/actions/runs/%d/artifacts?%s", a.repo, runID, q.Encode()), &page); err != nil {
		return nil, err
	}
	for i := range page.Artifacts {
		if page.Artifacts[i].Name == a.artifact && !page.Artifacts[i].Expired {
			return &page.Artifacts[i], nil
		}
	}
	return nil, errNoArtifact
}

// getJSON reads one API answer.
func (a adoptOptions) getJSON(path string, v any) error {
	body, err := a.get(strings.TrimSuffix(a.api, "/")+path, "application/vnd.github+json", maxAPIBytes)
	if err != nil {
		return err
	}
	if err = json.Unmarshal(body, v); err != nil {
		return fmt.Errorf("GET %s: decode: %w", path, err)
	}
	return nil
}

// download reads an artifact archive. GitHub answers with a redirect to a
// signed storage URL; that second request carries no token, whatever host
// it names (the signature in the URL is the credential).
func (a adoptOptions) download(u string) ([]byte, error) {
	resp, err := a.do(u, "", true)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode/100 == 3 {
		loc, locErr := resp.Location()
		_ = resp.Body.Close()
		if locErr != nil {
			return nil, fmt.Errorf("GET %s: %s without a usable Location: %w", redact(u), resp.Status, locErr)
		}
		if resp, err = a.do(loc.String(), "", false); err != nil { //nolint:bodyclose // readBody closes it
			return nil, err
		}
		u = loc.String()
	}
	return readBody(resp, u, maxArtifactBytes)
}

// get performs an authenticated GET and returns at most limit bytes; a
// longer body is an error. The token is never part of an error.
func (a adoptOptions) get(u, accept string, limit int64) ([]byte, error) {
	resp, err := a.do(u, accept, true) //nolint:bodyclose // readBody closes it
	if err != nil {
		return nil, err
	}
	return readBody(resp, u, limit)
}

// do sends one GET, with the token when authenticated, and never follows a
// redirect itself.
func (a adoptOptions) do(u, accept string, authenticated bool) (*http.Response, error) {
	req, err := http.NewRequest(http.MethodGet, u, http.NoBody) //nolint:noctx // bounded by the client's timeout
	if err != nil {
		return nil, fmt.Errorf("GET %s: %w", redact(u), err)
	}
	if authenticated {
		req.Header.Set("Authorization", "Bearer "+a.token)
		req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	client := *a.client
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("GET %s: %w", redact(u), err)
	}
	return resp, nil
}

// readBody reads and closes an answer: at most limit bytes of a 200.
func readBody(resp *http.Response, u string, limit int64) ([]byte, error) {
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, fmt.Errorf("GET %s: %w", redact(u), err)
	}
	switch {
	case resp.StatusCode/100 == 3:
		// The body of a redirect repeats its signed Location: not shown.
		return nil, fmt.Errorf("GET %s: %s", redact(u), resp.Status)
	case resp.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("GET %s: %s: %s", redact(u), resp.Status, firstLine(body))
	}
	if int64(len(body)) > limit {
		return nil, fmt.Errorf("GET %s: more than %d bytes", redact(u), limit)
	}
	return body, nil
}

// redact drops a URL's query, where storage redirects carry signatures.
func redact(u string) string {
	if before, _, ok := strings.Cut(u, "?"); ok {
		return before + "?…"
	}
	return u
}

// firstLine is the start of an error body for a message.
func firstLine(b []byte) string {
	s, _, _ := strings.Cut(strings.TrimSpace(string(b)), "\n")
	if len(s) > 200 {
		s = s[:200] + "…"
	}
	return s
}

// recordFromZip finds the coverage record in an artifact archive. The
// workflow uploads it beside the two pages, so it is the one entry named
// test/e2e/coverage-record.json (or coverage-record.json, should the
// archive keep no directories).
func recordFromZip(raw []byte) ([]byte, error) {
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return nil, fmt.Errorf("read the archive: %w", err)
	}
	for _, f := range zr.File {
		if f.Name != recordRelPath && f.Name != "coverage-record.json" {
			continue
		}
		rc, openErr := f.Open()
		if openErr != nil {
			return nil, fmt.Errorf("open %s: %w", f.Name, openErr)
		}
		data, readErr := io.ReadAll(io.LimitReader(rc, maxArtifactBytes+1))
		_ = rc.Close()
		if readErr != nil {
			return nil, fmt.Errorf("read %s: %w", f.Name, readErr)
		}
		if len(data) > maxArtifactBytes {
			return nil, fmt.Errorf("%s is larger than %d bytes", f.Name, maxArtifactBytes)
		}
		return data, nil
	}
	return nil, fmt.Errorf("no %s in the archive", recordRelPath)
}
