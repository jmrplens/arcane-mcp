// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"context"
	"fmt"
	"math/rand/v2"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/internal/surfacecall"
)

// Pulls from registries outside the estate (ghcr.io, Docker Hub,
// mirror.gcr.io) share the runner's address with every other job on it:
// CI's stdio and http legs run at the same time and pull the same images
// anonymously. ghcr.io then answers "toomanyrequests: retry-after: 837µs,
// allowed: 44000/minute", and a registry connection now and then ends in
// EOF (seen in CI). Those failures clear by themselves, so the
// helpers below retry exactly them, a bounded number of times, and note
// each retry (pullNoteRetry); any other failure is returned at once.

// pullTransient matches the image.pull failures that come from the
// daemon's way to a registry and clear by themselves: a registry's rate
// limit, a gateway's 502, 503 or 504, and, after the daemon's "Error
// response from daemon:", a connection the registry or the network dropped
// or timed out or a name lookup that failed for now. The network classes
// need the daemon's prefix: the same words on arcane-mcp's way to Arcane
// (a Post that ends in EOF) or in its reading of Arcane's pull stream
// ("stream interrupted: unexpected EOF") are failures of the system under
// test, and a retry would hide them. An unknown image or tag, a refused
// login, a bad reference or an error of Arcane's own does not match.
var pullTransient = regexp.MustCompile(`(?i)(toomanyrequests|too many requests|502 Bad Gateway|503 Service Unavailable|504 Gateway Time-?out|` +
	`Error response from daemon:.*(\bEOF\b|connection reset by peer|i/o timeout|TLS handshake timeout|Client\.Timeout exceeded|` +
	`server misbehaving|temporary failure in name resolution))`)

// pullQuota matches Docker Hub's anonymous pull quota ("toomanyrequests:
// You have reached your unauthenticated pull rate limit"), counted over
// hours: a retry within the scenario cannot succeed, so it is not retried.
var pullQuota = regexp.MustCompile(`(?i)pull rate limit`)

// pullRetryAfter finds a registry's retry-after in an error text and the
// value after it, up to a space, comma, semicolon or quote.
var pullRetryAfter = regexp.MustCompile(`(?i)retry-after:\s*([^\s,;"\\]+)`)

// pullSeconds is a retry-after that counts seconds ("90", "1.5").
var pullSeconds = regexp.MustCompile(`^\d+(?:\.\d+)?$`)

// pullBackoff is the wait before each retry, before jitter: three retries,
// about one and a half minutes of waiting at most.
var pullBackoff = []time.Duration{5 * time.Second, 20 * time.Second, 60 * time.Second}

// pullMaxRetryAfter is the longest retry-after a pull waits for. A
// registry that asks for more (Docker Hub's hourly limit) will not be back
// within the scenario, so the pull fails at once.
const pullMaxRetryAfter = 3 * time.Minute

// pullRetryAfterOf is the retry-after text names. found is false when it
// names none. ok is false when it names one a pull does not wait for: one
// past pullMaxRetryAfter, or one this cannot read (an HTTP date, a value
// out of time.Duration's range, a negative one). A number alone counts
// seconds, anything else is a Go duration ("837.743µs", "1m30s").
func pullRetryAfterOf(text string) (d time.Duration, found, ok bool) {
	m := pullRetryAfter.FindStringSubmatch(text)
	if m == nil {
		return 0, false, false
	}
	v := strings.TrimRight(m[1], ".")
	if pullSeconds.MatchString(v) {
		secs, err := strconv.ParseFloat(v, 64)
		if err != nil || secs > pullMaxRetryAfter.Seconds() {
			return 0, true, false
		}
		return time.Duration(secs * float64(time.Second)), true, true
	}
	d, err := time.ParseDuration(v)
	if err != nil || d < 0 || d > pullMaxRetryAfter {
		return 0, true, false
	}
	return d, true, true
}

// pullWaitFunc is how long to wait before retry n (from 0) of a pull that
// failed with text, and false when it is not retried.
type pullWaitFunc func(text string, n int) (time.Duration, bool)

// pullWait is pullWaitOn with pullBackoff.
func pullWait(text string, n int) (time.Duration, bool) {
	return pullWaitOn(pullBackoff, text, n)
}

// pullWaitOn is how long to wait before retry n (from 0) of a pull that
// failed with text, and false when it is not retried: a failure that is
// not transient, Docker Hub's quota, the retries in backoff spent, or a
// retry-after pullRetryAfterOf refuses. The wait is the backoff plus up to
// half of it again, so the two CI legs do not retry in step, and at least
// the retry-after.
func pullWaitOn(backoff []time.Duration, text string, n int) (time.Duration, bool) {
	if n >= len(backoff) || !pullTransient.MatchString(text) || pullQuota.MatchString(text) {
		return 0, false
	}
	wait := backoff[n]
	if half := backoff[n] / 2; half > 0 {
		wait += rand.N(half)
	}
	if after, found, ok := pullRetryAfterOf(text); found {
		if !ok {
			return 0, false
		}
		wait = max(wait, after)
	}
	return wait, true
}

// pullLoop runs pull until it completes or wait does not retry its
// failure, and returns the last result and the number of tries. Before
// each wait it calls retried with the try that failed (from 1), the wait
// and the failure. A ctx that ends during a wait returns that failure.
func pullLoop(ctx context.Context, wait pullWaitFunc, pull func() *surfacecall.Result,
	retried func(try int, d time.Duration, text string),
) (last *surfacecall.Result, tries int) {
	for n := 0; ; n++ {
		res := pull()
		if !res.IsError && Str(res.Data, "status") == "completed" {
			return res, n + 1
		}
		d, ok := wait(res.Text, n)
		if !ok {
			return res, n + 1
		}
		retried(n+1, d, res.Text)
		timer := time.NewTimer(d)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return res, n + 1
		}
	}
}

// pullRetries serializes the appends to E2E_PULL_RETRIES.
var pullRetries sync.Mutex

// pullNoteRetry writes line on stderr and, when E2E_PULL_RETRIES names a
// file, appends it there. go test discards the whole output of a package
// that passes unless -v is given, so on a green run stderr alone shows no
// retry: CI sets E2E_PULL_RETRIES and lists the file after the suite. An
// estate image pulled from its registry (estateHas) is noted the same way.
func pullNoteRetry(line string) {
	line = strings.Join(strings.Fields(line), " ")
	fmt.Fprintln(os.Stderr, line)
	path := os.Getenv("E2E_PULL_RETRIES")
	if path == "" {
		return
	}
	pullRetries.Lock()
	defer pullRetries.Unlock()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		fmt.Fprintln(os.Stderr, "e2e: pull retries:", err)
		return
	}
	_, err = fmt.Fprintln(f, line)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "e2e: pull retries:", err)
	}
}

// The estate's own images are never pulled from their registry. Every
// image the estate itself runs (Arcane's manager and agent at the estate's
// version, and docker:28-dind, its daemons' image) is already on the host,
// and scripts/up.sh loads it from there into both estate daemons (docker
// and docker-swarm), where the scenarios start their own agents, managers
// and daemons. ghcr.io refused every try to pull such an image again on
// CI, where the runner shares its address with every other job
// ("toomanyrequests: retry-after: 800µs, allowed: 44000/minute", in
// two CI runs in a row), and a pull of an image the daemon
// holds still asks the registry for its manifest: so pv3Pull and the
// fixtures below use the image the daemon holds and call no image.pull.
// image.pull itself stays covered by the pulls of images the estate does
// not hold (busybox, alpine, the in-estate registries).

// estateDind is the image of the estate's daemons (docker-compose.yml).
const estateDind = "docker:28-dind"

// estateImage reports whether up.sh loads repo:tag into the estate's
// daemons.
func estateImage(repo, tag string) bool {
	switch repo {
	case "ghcr.io/getarcaneapp/manager", "ghcr.io/getarcaneapp/agent":
		return tag == estate.ArcaneVersion
	case "docker", "docker.io/library/docker":
		return "docker:"+tag == estateDind
	}
	return false
}

// estateHas reports whether repo:tag is an estate image (estateImage) that
// h's daemon (envID's, when not empty) holds, so that the caller uses it
// and pulls nothing. An estate image the daemon lacks (on an estate brought
// up before up.sh loaded them, or after a scenario deleted it) is noted
// (pullNoteRetry), and the caller pulls it as it would any image.
func estateHas(h *T, envID, repo, tag string) bool {
	h.Helper()
	if !estateImage(repo, tag) {
		return false
	}
	if pv3ImageID(h, envID, repo, tag) != "" {
		return true
	}
	estateNoteMissing(h, repo, tag)
	return false
}

// estateNoteMissing notes (pullNoteRetry) that h pulls repo:tag, an estate
// image, from its registry because the daemon does not hold it.
func estateNoteMissing(h *T, repo, tag string) {
	pullNoteRetry(fmt.Sprintf("e2e: %s: %s:%s is an estate image the daemon does not hold (scripts/up.sh loads it): pulling it from its registry",
		h.T.Name(), repo, tag))
}

// scenarioDind is the image of a Docker daemon a scenario runs on h's
// daemon: estateDind, which up.sh loads into both estate daemons, or on a
// daemon without it mirror.gcr.io's copy (Docker's official images without
// Docker Hub's limit), pulled when missing. ok is false when that pull was
// excused (pv3Pull).
func scenarioDind(t *testing.T, h *T) (image string, ok bool) {
	t.Helper()
	repo, tag, _ := strings.Cut(estateDind, ":")
	if estateHas(h, "", repo, tag) {
		return estateDind, true
	}
	mirror := "mirror.gcr.io/library/" + repo
	if pv3ImageID(h, "", mirror, tag) == "" && !pv3Pull(t, h, "", mirror, tag, true) {
		return "", false
	}
	return mirror + ":" + tag, true
}

// pullRetrying runs pull, one image.pull of ref, until it completes or
// fails in a way wait does not retry, and returns the last result for the
// caller to judge. Each retry is noted (pullNoteRetry).
func pullRetrying(t *T, ref string, wait pullWaitFunc, pull func() *surfacecall.Result) *surfacecall.Result {
	t.Helper()
	res, _ := pullLoop(t.ctx, wait, pull, func(try int, d time.Duration, text string) {
		pullNoteRetry(fmt.Sprintf("e2e: %s: image.pull %s failed in a way that clears by itself (try %d), retrying in %s: %s",
			t.T.Name(), ref, try, d.Round(time.Second), text))
	})
	return res
}

// pullRef is the reference an image.pull's params name, for messages.
func pullRef(params map[string]any) string {
	ref := fmt.Sprint(params["imageName"])
	if tag, ok := params["tag"].(string); ok && tag != "" {
		ref += ":" + tag
	}
	return ref
}

// pullImage is image.pull of params on t's surface, retried as pullWait
// says. Each try is an Attempt: a success is credited as asserted, and the
// caller judges the last result.
func pullImage(t *T, params map[string]any) *surfacecall.Result {
	t.Helper()
	return pullRetrying(t, pullRef(params), pullWait, func() *surfacecall.Result {
		return t.Attempt("image.pull", params, false)
	})
}

// mustPull is pullImage that fails t unless the pull completed, and
// returns the pull's data.
func mustPull(t *T, params map[string]any) map[string]any {
	t.Helper()
	res := pullImage(t, params)
	if res.IsError || Str(res.Data, "status") != "completed" {
		t.Fatalf("image.pull(%v) failed: %s", params, res.Text)
	}
	return res.Data
}

// TestPull_RetryClasses checks which pull failures pullWait retries, on
// the texts CI saw, and that it waits for a registry's retry-after. It
// calls no action.
func TestPull_RetryClasses(t *testing.T) {
	const (
		rateLimit = `image.pull failed: operation failed: {"errors":["failed to pull image ghcr.io/getarcaneapp/manager:v3.2.1: ` +
			`failed to initiate image pull for ghcr.io/getarcaneapp/manager:v3.2.1: Error response from daemon: ` +
			`toomanyrequests: retry-after: 837.743µs, allowed: 44000/minute"],"events":2,"status":"failed"}`
		eof = `image.pull failed: operation failed: {"errors":["failed to pull image ghcr.io/getarcaneapp/agent:v3.2.1: ` +
			`failed to initiate image pull for ghcr.io/getarcaneapp/agent:v3.2.1: Error response from daemon: ` +
			`Get \"https://ghcr.io/v2/getarcaneapp/agent/manifests/sha256:87473da8b4b89fc01fde0fae2148faf8a667b3ccd651438c04802e1703bd3309\": EOF"],"events":2,"status":"failed"}`
		streamCut = `image.pull failed: operation failed: {"errors":["stream interrupted: unexpected EOF"],"events":1,"status":"failed"}`
	)
	for _, tc := range []struct {
		text  string
		retry bool
	}{
		{rateLimit, true},
		{eof, true},
		{"Error response from daemon: Get \"https://registry-1.docker.io/v2/\": net/http: TLS handshake timeout", true},
		{"Error response from daemon: received unexpected HTTP status: 503 Service Unavailable", true},
		{"Error response from daemon: Get \"https://ghcr.io/v2/\": dial tcp: lookup ghcr.io on 127.0.0.11:53: server misbehaving", true},
		{"Error response from daemon: Get \"https://ghcr.io/v2/\": read tcp 172.17.0.2:41234->140.82.112.33:443: read: connection reset by peer", true},
		// The system under test: arcane-mcp to Arcane, its reading of Arcane's pull stream.
		{`image.pull failed: Post "http://arcane:3552/api/environments/x/images/pull": EOF`, false},
		{"stream interrupted: unexpected EOF", false},
		{streamCut, false},
		{`image.pull failed: Post "http://arcane:3552/api/environments/2/images/pull": dial tcp 10.0.0.2:3552: i/o timeout`, false},
		{`image.pull failed: Post "http://arcane:3552/api/environments/2/images/pull": context deadline exceeded (Client.Timeout exceeded while awaiting headers)`, false},
		// Failures that do not clear by themselves.
		{"Error response from daemon: manifest for ghcr.io/getarcaneapp/agent:v0.0.0 not found: manifest unknown", false},
		{"Error response from daemon: pull access denied for nosuch/image, repository does not exist or may require 'docker login'", false},
		{"Error response from daemon: Head \"https://127.0.0.1:5000/v2/x/manifests/v1\": unauthorized: authentication required", false},
		{`image.pull failed: status 500: {"error":"invalid reference format"}`, false},
		{"toomanyrequests: You have reached your unauthenticated pull rate limit. https://www.docker.com/increase-rate-limit", false},
		{"toomanyrequests: too many requests, retry-after: 3600", false},
	} {
		wait, ok := pullWait(tc.text, 0)
		if ok != tc.retry {
			t.Errorf("pullWait(%q) retries = %v, want %v", tc.text, ok, tc.retry)
		}
		if ok && (wait < pullBackoff[0] || wait >= pullBackoff[0]*3/2) {
			t.Errorf("pullWait(%q) = %s, want the first backoff with jitter", tc.text, wait)
		}
	}
	for _, tc := range []struct {
		after string
		want  time.Duration // 0: not retried, -1: the first backoff with jitter
	}{
		{"90", 90 * time.Second},
		{"1m30s", 90 * time.Second},
		{"90s.", 90 * time.Second},
		{"837.743μs", -1}, // Greek mu, as well as the micro sign
		{"180", 3 * time.Minute},
		{"181", 0},
		{"1h", 0},
		{"100000000h", 0},                    // out of time.Duration's range
		{"99999999999999999999", 0},          // seconds past time.Duration's range
		{"-5s", 0},                           // negative
		{"Wed, 21 Oct 2026 07:28:00 GMT", 0}, // an HTTP date
	} {
		text := "Error response from daemon: toomanyrequests: retry-after: " + tc.after
		wait, ok := pullWait(text, 0)
		switch {
		case tc.want == 0 && ok:
			t.Errorf("pullWait with retry-after %q = %s, want no retry", tc.after, wait)
		case tc.want == 0:
		case !ok:
			t.Errorf("pullWait with retry-after %q does not retry", tc.after)
		case tc.want < 0 && (wait < pullBackoff[0] || wait >= pullBackoff[0]*3/2):
			t.Errorf("pullWait with retry-after %q = %s, want the first backoff with jitter", tc.after, wait)
		case tc.want > 0 && wait != tc.want:
			t.Errorf("pullWait with retry-after %q = %s, want %s", tc.after, wait, tc.want)
		}
	}
	if _, ok := pullWait(eof, len(pullBackoff)); ok {
		t.Errorf("pullWait retries past its last backoff")
	}
	// swarmPull alone also retries a cut stream, twice.
	for n, want := range []bool{true, true, false} {
		if _, ok := swarmPullWait(streamCut, n); ok != want {
			t.Errorf("swarmPullWait(cut stream, %d) retries = %v, want %v", n, ok, want)
		}
	}
	if _, ok := swarmPullWait(rateLimit, 0); !ok {
		t.Errorf("swarmPullWait does not retry a rate limit")
	}
}

// TestPull_EstateImages checks which images estateImage takes for the ones
// up.sh loads into the estate's daemons. It calls no action.
func TestPull_EstateImages(t *testing.T) {
	v := estate.ArcaneVersion
	if v == "" {
		t.Fatal("the estate file names no Arcane version")
	}
	for _, tc := range []struct {
		repo, tag string
		want      bool
	}{
		{"ghcr.io/getarcaneapp/manager", v, true},
		{"ghcr.io/getarcaneapp/agent", v, true},
		{"docker", "28-dind", true},
		{"docker.io/library/docker", "28-dind", true},
		{"ghcr.io/getarcaneapp/manager", "v3.1.1", false}, // platformLegacyArcaneVersion
		{"ghcr.io/getarcaneapp/agent", "latest", false},
		{"ghcr.io/getarcaneapp/tools", v, false},
		{"docker", "29.10-dind", false}, // pv3JobsDaemon
		{"mirror.gcr.io/library/docker", "28-dind", false},
		{"busybox", "1.37", false},
	} {
		if got := estateImage(tc.repo, tc.tag); got != tc.want {
			t.Errorf("estateImage(%q, %q) = %v, want %v", tc.repo, tc.tag, got, tc.want)
		}
	}
}

// TestPull_RetryLoop checks pullLoop with pullWaitOn's classes on a
// backoff of milliseconds and a fake pull: how many tries it makes, that
// it returns the last result, and that a cancelled ctx ends a wait. It
// calls no action.
func TestPull_RetryLoop(t *testing.T) {
	const transient = "Error response from daemon: Get \"https://ghcr.io/v2/\": EOF"
	fast := []time.Duration{time.Millisecond, time.Millisecond, time.Millisecond}
	wait := func(text string, n int) (time.Duration, bool) { return pullWaitOn(fast, text, n) }
	done := &surfacecall.Result{Data: map[string]any{"status": "completed"}}
	// script is a pull that fails with texts[i] on try i+1 and then
	// completes, and the count of its calls.
	script := func(texts ...string) (func() *surfacecall.Result, *int) {
		calls := 0
		return func() *surfacecall.Result {
			calls++
			if calls <= len(texts) {
				return &surfacecall.Result{IsError: true, Text: fmt.Sprintf("%s (try %d)", texts[calls-1], calls)}
			}
			return done
		}, &calls
	}
	for _, tc := range []struct {
		name     string
		texts    []string
		tries    int
		complete bool
	}{
		{"transient twice, then ok", []string{transient, transient}, 3, true},
		{"always transient", []string{transient, transient, transient, transient, transient}, len(fast) + 1, false},
		{"not transient", []string{"Error response from daemon: manifest unknown", transient}, 1, false},
	} {
		pull, calls := script(tc.texts...)
		retries := 0
		res, tries := pullLoop(context.Background(), wait, pull, func(try int, _ time.Duration, text string) {
			retries++
			if try != retries || !strings.HasSuffix(text, fmt.Sprintf("(try %d)", try)) {
				t.Errorf("%s: retried(%d, %q) after %d retries", tc.name, try, text, retries-1)
			}
		})
		if tries != tc.tries || *calls != tc.tries || retries != tc.tries-1 {
			t.Errorf("%s: %d tries, %d calls, %d retries, want %d tries", tc.name, tries, *calls, retries, tc.tries)
		}
		if complete := Str(res.Data, "status") == "completed"; complete != tc.complete {
			t.Errorf("%s: completed = %v, want %v", tc.name, complete, tc.complete)
		}
		if !tc.complete && !strings.HasSuffix(res.Text, fmt.Sprintf("(try %d)", tc.tries)) {
			t.Errorf("%s: returned %q, want the last try's failure", tc.name, res.Text)
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	pull, calls := script(transient, transient)
	start := time.Now()
	res, tries := pullLoop(ctx, func(string, int) (time.Duration, bool) { return time.Hour, true }, pull, func(int, time.Duration, string) {})
	if took := time.Since(start); tries != 1 || *calls != 1 || !res.IsError || took > 10*time.Second {
		t.Errorf("cancelled ctx: %d tries, %d calls, error %v after %s, want 1 failed try at once", tries, *calls, res.IsError, took)
	}
}
