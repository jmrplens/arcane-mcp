// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package scripts tests up.sh without Docker: the real script runs on a copy
// of its directory with a fake docker, go and sleep first in PATH.
package scripts

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const (
	dind    = "docker:28-dind"
	manager = "ghcr.io/getarcaneapp/manager:v0"
	agent   = "ghcr.io/getarcaneapp/agent:v0"
	fedora  = "fedora:0"

	// rateLimit is what docker compose printed in CI when ghcr.io refused.
	rateLimit = "error from registry: retry-after: 992.417µs, allowed: 44000/minute"
)

// fakeDocker logs its arguments to $FAKE/log. A pull of an image fails with
// $FAKE/fail/<image, / as _> while that file has lines, one per try; an
// image is on the host when $FAKE/held names it.
const fakeDocker = `#!/bin/sh
echo "docker $*" >>"$FAKE/log"
case "$*" in
"info "*) echo 2 ;;
"image inspect "*) grep -qxF "$3" "$FAKE/held" ;;
"pull "*)
	f="$FAKE/fail/$(echo "$3" | tr / _)"
	if [ -s "$f" ]; then
		head -n 1 "$f" >&2
		sed -i 1d "$f"
		exit 1
	fi
	echo "$3" >>"$FAKE/held" ;;
*" config --images docker arcane-a arcane-agent") printf '%s\n' ` + dind + ` ` + manager + ` ` + agent + ` ;;
*" config --images") printf '%s\n' ` + agent + ` ` + dind + ` arcane-mcp-e2e-podman:v0 ` + manager + ` ` + dind + ` ;;
*" docker info "*) echo active ;;
*" docker load "*) cat >/dev/null ;;
esac
`

// fakeGo writes a provisioner that does nothing where up.sh builds it.
const fakeGo = `#!/bin/sh
printf '#!/bin/sh\n' >"$3"
chmod +x "$3"
`

const fakeSleep = `#!/bin/sh
echo "sleep $*" >>"$FAKE/log"
`

// upRun is what one run of up.sh did.
type upRun struct {
	err     error
	output  string
	log     []string // the fake commands' calls, in order
	retries string   // the E2E_PULL_RETRIES file
}

// calls are the logged calls that start with prefix, without it.
func (r upRun) calls(prefix string) (out []string) {
	for _, l := range r.log {
		if rest, ok := strings.CutPrefix(l, prefix); ok {
			out = append(out, rest)
		}
	}
	return out
}

// runUp runs up.sh on a host that holds the images held, where the pulls of
// an image fail with failures[image], one text a try.
func runUp(t *testing.T, held []string, failures map[string][]string) upRun {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("up.sh needs GNU tools and bash 4")
	}
	dir := t.TempDir()
	fake, e2e := filepath.Join(dir, "fake"), filepath.Join(dir, "repo", "test", "e2e")
	script, err := os.ReadFile("up.sh")
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		filepath.Join(fake, "bin", "docker"):         fakeDocker,
		filepath.Join(fake, "bin", "go"):             fakeGo,
		filepath.Join(fake, "bin", "sleep"):          fakeSleep,
		filepath.Join(fake, "held"):                  strings.Join(held, "\n") + "\n",
		filepath.Join(fake, "fail", "none"):          "",
		filepath.Join(e2e, "scripts", "up.sh"):       string(script),
		filepath.Join(e2e, "podman", "Dockerfile"):   "FROM " + fedora + "\nCOPY a b\nCOPY --from=" + agent + " /a /b\n",
		filepath.Join(e2e, "docker-compose.yml"):     "",
		filepath.Join(dir, "tmp", "keep"):            "",
		filepath.Join(dir, "repo", "retries", "txt"): "",
	}
	for image, texts := range failures {
		files[filepath.Join(fake, "fail", strings.ReplaceAll(image, "/", "_"))] = strings.Join(texts, "\n") + "\n"
	}
	for path, text := range files {
		if err = os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(path, []byte(text), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	retries := filepath.Join(dir, "repo", "retries", "txt")
	cmd := exec.CommandContext(t.Context(), "bash", filepath.Join(e2e, "scripts", "up.sh"))
	cmd.Env = []string{
		"PATH=" + filepath.Join(fake, "bin") + ":" + os.Getenv("PATH"), "HOME=" + dir, "TMPDIR=" + filepath.Join(dir, "tmp"),
		"FAKE=" + fake, "E2E_PULL_RETRIES=" + retries,
	}
	out, err := cmd.CombinedOutput()
	r := upRun{err: err, output: string(out)}
	log, readErr := os.ReadFile(filepath.Join(fake, "log"))
	if readErr != nil {
		t.Fatalf("up.sh called nothing: %v\n%s", readErr, out)
	}
	r.log = strings.Split(strings.TrimSpace(string(log)), "\n")
	noted, readErr := os.ReadFile(retries)
	if readErr != nil {
		t.Fatal(readErr)
	}
	r.retries = string(noted)
	return r
}

// firstUp is the index of the first compose up in the log, or -1.
func (r upRun) firstUp() int {
	return slices.IndexFunc(r.log, func(l string) bool { return strings.Contains(l, " up -d ") })
}

func TestUp_PullsWhatTheHostLacksFirst(t *testing.T) {
	r := runUp(t, []string{dind}, nil)
	if r.err != nil {
		t.Fatalf("up.sh: %v\n%s", r.err, r.output)
	}
	if got, want := r.calls("docker pull -q "), []string{fedora, agent, manager}; !slices.Equal(got, want) {
		t.Errorf("pulled %q, want %q", got, want)
	}
	up := r.firstUp()
	for i, l := range r.log {
		if strings.HasPrefix(l, "docker pull ") && i > up {
			t.Errorf("%q came after the first compose up", l)
		}
	}
	if len(r.calls("sleep ")) != 0 || r.retries != "" {
		t.Errorf("nothing failed, but it waited or noted a retry: %q %q", r.calls("sleep "), r.retries)
	}
}

func TestUp_RetriesTransientPulls(t *testing.T) {
	for _, tc := range []struct {
		name, text string
		min, max   int // the wait before the first retry, in seconds
	}{
		{"rate limit", rateLimit, 5, 7},
		{"429", "unexpected status from HEAD request to https://ghcr.io/v2/x: 429 Too Many Requests", 5, 7},
		{"5xx", "received unexpected HTTP status: 503 Service Unavailable", 5, 7},
		{"timeout", `Get "https://ghcr.io/v2/": net/http: TLS handshake timeout`, 5, 7},
		{"retry-after in seconds", "toomanyrequests: retry-after: 90", 91, 91},
		{"retry-after as a duration", "toomanyrequests: retry-after: 1m30s, allowed: 1/minute", 91, 91},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := runUp(t, nil, map[string][]string{agent: {tc.text}})
			if r.err != nil {
				t.Fatalf("up.sh: %v\n%s", r.err, r.output)
			}
			waits := r.calls("sleep ")
			if len(waits) != 1 {
				t.Fatalf("waited %q, want once", waits)
			}
			if s, err := strconv.Atoi(waits[0]); err != nil || s < tc.min || s > tc.max {
				t.Errorf("waited %q, want %d to %d seconds", waits[0], tc.min, tc.max)
			}
			if strings.Count(r.retries, "\n") != 1 || !strings.Contains(r.retries, agent) || !strings.Contains(r.retries, tc.text) {
				t.Errorf("E2E_PULL_RETRIES holds %q, want one line with the image and the failure", r.retries)
			}
		})
	}
}

func TestUp_StopsAtAPullThatKeepsFailing(t *testing.T) {
	for _, tc := range []struct {
		name  string
		texts []string
		tries int
	}{
		{"rate limited every time", []string{rateLimit, rateLimit, rateLimit, rateLimit, rateLimit}, 4},
		{"refused for good after a retry", []string{rateLimit, "error from registry: denied"}, 2},
		{"unknown tag", []string{"Error response from daemon: manifest for x not found: manifest unknown"}, 1},
		{"denied", []string{"Error response from daemon: pull access denied for x, repository does not exist"}, 1},
		{"hourly quota", []string{"toomanyrequests: You have reached your unauthenticated pull rate limit."}, 1},
		{"retry-after too long", []string{"toomanyrequests: retry-after: 181"}, 1},
		{"retry-after unreadable", []string{"toomanyrequests: retry-after: 1h"}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := runUp(t, nil, map[string][]string{agent: tc.texts})
			if r.err == nil {
				t.Fatalf("up.sh succeeded\n%s", r.output)
			}
			tries := 0
			for _, image := range r.calls("docker pull -q ") {
				if image == agent {
					tries++
				}
			}
			if tries != tc.tries || len(r.calls("sleep ")) != tc.tries-1 {
				t.Errorf("%d tries and waits %q, want %d tries", tries, r.calls("sleep "), tc.tries)
			}
			if last := tc.texts[tc.tries-1]; !strings.HasSuffix(strings.TrimSpace(r.output), last) {
				t.Errorf("the output does not end with Docker's message %q:\n%s", last, r.output)
			}
			if r.firstUp() >= 0 {
				t.Error("compose up ran after a failed pull")
			}
		})
	}
}
