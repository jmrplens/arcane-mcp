// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Command reproduce_release rebuilds a release's binaries from a clean
// checkout of its commit and holds each to the release's checksums.txt
// (D29): the six per-platform binaries with the build recipe
// .goreleaser.yml declares, and the universal macOS binary assembled from
// the two darwin ones the way GoReleaser assembles it.
//
//	go run ./cmd/reproduce_release -published DIR -tag vX.Y.Z [-src .] [-out DIR]
//
// -src is a git checkout of the release's commit (release.yml's reproduce
// job checks the tag out afresh, fetch-depth 0, as the build job did): Go
// stamps the commit and its time into each binary (vcs.revision, vcs.time,
// vcs.modified), so a tree that differs from the commit, or a source tree
// without .git, cannot give the release's bytes. -published holds the
// release's checksums.txt and its universal binary, whose header gives the
// order of the two slices.
//
// The recipe is read from the build of .goreleaser.yml: main, flags, env,
// goos and goarch, and the ldflags, whose templates may name only
// {{ .Version }} (the tag without v), {{ .ShortCommit }} (HEAD abbreviated
// as the release abbreviated it: git's %h grows with the object count, so
// the length is found by rebuilding the first target with 7 to 16
// characters, see abbreviate) and {{ .CommitDate }} (the commit's date,
// UTC, RFC 3339). GoReleaser also passes GOAMD64=v1 and
// GOARM64=v8.0, the toolchain's defaults, which this does too. The
// toolchain is the one go.mod selects; the published binaries' recorded Go
// version must be the same, or the run stops and says so.
//
// Exit codes: 0 every binary reproduced, 1 a binary differs or a step
// failed, 2 bad arguments.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"debug/buildinfo"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const toolName = "reproduce_release"

func main() {
	os.Exit(realMain(context.Background(), os.Args[1:], os.Stdout, os.Stderr))
}

// options are the command's arguments.
type options struct {
	src, published, tag, out string
}

// realMain is main without the process, returning the exit code.
func realMain(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet(toolName, flag.ContinueOnError)
	fs.SetOutput(stderr)
	var o options
	fs.StringVar(&o.src, "src", ".", "a git checkout of the release's commit")
	fs.StringVar(&o.published, "published", "", "the release's checksums.txt and universal binary")
	fs.StringVar(&o.tag, "tag", "", "the release tag (vX.Y.Z)")
	fs.StringVar(&o.out, "out", "", "where the rebuilt binaries go (default: a temporary directory, removed)")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() != 0 || o.published == "" || !regexp.MustCompile(`^v\d+\.\d+\.\d+$`).MatchString(o.tag) {
		_, _ = fmt.Fprintf(stderr, "%s: -published DIR and -tag vX.Y.Z are required, and nothing else\n", toolName)
		return 2
	}
	rep, err := reproduce(ctx, o)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "%s: %v\n", toolName, err)
		return 1
	}
	_, _ = io.WriteString(stdout, rep.String())
	if !rep.ok() {
		return 1
	}
	return 0
}

// outcome is one binary's comparison.
type outcome struct {
	asset, want, got string
}

// report is every binary's outcome.
type report struct {
	header   string
	outcomes []outcome
}

func (r report) ok() bool {
	for _, o := range r.outcomes {
		if o.want != o.got {
			return false
		}
	}
	return len(r.outcomes) > 0
}

func (r report) String() string {
	var b strings.Builder
	b.WriteString(r.header + "\n")
	for _, o := range r.outcomes {
		if o.want == o.got {
			fmt.Fprintf(&b, "  ok    %s %s\n", o.asset, o.got)
		} else {
			fmt.Fprintf(&b, "  DIFF  %s: rebuilt %s, checksums.txt says %s\n", o.asset, o.got, o.want)
		}
	}
	if r.ok() {
		fmt.Fprintf(&b, "%s: all %d binaries reproduced byte for byte\n", toolName, len(r.outcomes))
	} else {
		fmt.Fprintf(&b, "%s: a binary differs from the release (or none was compared)\n", toolName)
	}
	return b.String()
}

// stamp is what GoReleaser's templates render for a commit.
type stamp struct {
	Version, ShortCommit, CommitDate string
}

// commitStamp reads what the stamp needs of src's HEAD: the full commit,
// whose abbreviation the release carries (abbreviate), and the commit date
// as GoReleaser renders {{ .CommitDate }} (UTC, RFC 3339).
func commitStamp(ctx context.Context, src, tag string) (full string, st stamp, err error) {
	full, err = gitOutput(ctx, src, "rev-parse", "HEAD")
	if err != nil {
		return "", stamp{}, err
	}
	when, err := gitOutput(ctx, src, "show", "--format=%cI", "--quiet", "HEAD")
	if err != nil {
		return "", stamp{}, err
	}
	t, err := time.Parse(time.RFC3339, when)
	if err != nil {
		return "", stamp{}, fmt.Errorf("commit date %q: %w", when, err)
	}
	return full, stamp{Version: strings.TrimPrefix(tag, "v"), CommitDate: t.UTC().Format(time.RFC3339)}, nil
}

// The abbreviations of the commit tried: git's %h (GoReleaser's
// {{ .ShortCommit }}) is 7 hex digits below 2^14 objects in the repository
// and one more at every quadrupling, so the clone that built a release and a
// later clone can abbreviate the same commit differently. The length is
// therefore found from the release: the first target is rebuilt with each
// abbreviation from minShort to maxShort until one reproduces it. (The
// release binaries do not record their -ldflags: Go leaves them out of the
// build information under -trimpath.)
const (
	minShort = 7
	maxShort = 16
)

// gitOutput runs git in dir and returns its trimmed output.
func gitOutput(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...) //nolint:gosec // git with this command's own arguments
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSpace(string(out)), nil
}

// reproduce rebuilds every binary and compares it with checksums.txt.
func reproduce(ctx context.Context, o options) (report, error) {
	// The question Go asks to stamp vcs.modified: any change, an untracked
	// file included (ignored files are not), makes every binary differ.
	if status, err := gitOutput(ctx, o.src, "status", "--porcelain"); err != nil {
		return report{}, err
	} else if status != "" {
		return report{}, fmt.Errorf("%s has changes or untracked files against its commit, which Go stamps as vcs.modified=true, so its binaries cannot be the release's:\n%s", o.src, status)
	}
	rc, err := readRecipe(filepath.Join(o.src, ".goreleaser.yml"))
	if err != nil {
		return report{}, err
	}
	sums, err := readChecksums(filepath.Join(o.published, "checksums.txt"))
	if err != nil {
		return report{}, err
	}
	targets := rc.targets()
	full, st, err := commitStamp(ctx, o.src, o.tag)
	if err != nil {
		return report{}, err
	}
	out := o.out
	if out == "" {
		tmp, tmpErr := os.MkdirTemp("", toolName+"-")
		if tmpErr != nil {
			return report{}, fmt.Errorf("a directory for the rebuilt binaries: %w", tmpErr)
		}
		defer func() { _ = os.RemoveAll(tmp) }()
		out = tmp
	}
	first, note, err := rc.abbreviate(ctx, o.src, out, targets[0], full, &st, sums)
	if err != nil {
		return report{}, err
	}
	ldflags, err := rc.renderLdflags(st)
	if err != nil {
		return report{}, err
	}
	rep := report{header: fmt.Sprintf("rebuilt %s (%s, %s) and compared it with %s%s",
		o.tag, st.ShortCommit, st.CommitDate, filepath.Join(o.published, "checksums.txt"), note)}
	darwin := map[string][]byte{}
	for i, target := range targets {
		data := first
		if i > 0 {
			var buildErr error
			if data, buildErr = rc.build(ctx, o.src, out, target, ldflags); buildErr != nil {
				return report{}, buildErr
			}
		}
		if goErr := sameToolchain(data, filepath.Join(o.published, target.asset(rc.Binary)), target.asset(rc.Binary)); goErr != nil {
			return report{}, goErr
		}
		rep.outcomes = append(rep.outcomes, compare(sums, target.asset(rc.Binary), data))
		if target.goos == "darwin" {
			darwin[target.goarch] = data
		}
	}
	universal := rc.Binary + "-darwin-universal"
	ref, err := os.ReadFile(filepath.Join(o.published, universal)) //nolint:gosec // the published release directory
	if err != nil {
		return report{}, fmt.Errorf("the published universal binary: %w", err)
	}
	order, err := fatOrder(ref)
	if err != nil {
		return report{}, fmt.Errorf("the published %s: %w", universal, err)
	}
	fat, err := assembleFat(order, darwin)
	if err != nil {
		return report{}, err
	}
	rep.outcomes = append(rep.outcomes, compare(sums, universal, fat))
	return rep, nil
}

// sameToolchain refuses to compare when the published binary was built by
// another Go release than the one rebuilding: the difference would be the
// toolchain's, not the build's. A published file that is missing is left
// to the comparison (checksums.txt is the reference).
func sameToolchain(rebuilt []byte, publishedPath, asset string) error {
	published, err := os.ReadFile(publishedPath) //nolint:gosec // the published release directory
	if err != nil {
		return nil //nolint:nilerr // the comparison with checksums.txt reports it
	}
	pub, pubErr := buildinfo.Read(bytes.NewReader(published))
	reb, rebErr := buildinfo.Read(bytes.NewReader(rebuilt))
	if pubErr != nil || rebErr != nil {
		return nil //nolint:nilerr // not a Go binary: the digests will differ and say so
	}
	if pub.GoVersion != reb.GoVersion {
		return fmt.Errorf("the published %s was built with %s and this rebuild uses %s: run with the toolchain go.mod selects at the tag", asset, pub.GoVersion, reb.GoVersion)
	}
	return nil
}

// compare is one binary's outcome against checksums.txt.
func compare(sums map[string]string, asset string, data []byte) outcome {
	sum := sha256.Sum256(data)
	want := sums[asset]
	if want == "" {
		want = "(not in checksums.txt)"
	}
	return outcome{asset: asset, want: want, got: hex.EncodeToString(sum[:])}
}

// readChecksums reads sha256sum's format as name -> digest.
func readChecksums(path string) (map[string]string, error) {
	data, err := os.ReadFile(path) //nolint:gosec // the published release directory
	if err != nil {
		return nil, fmt.Errorf("the published checksums: %w", err)
	}
	sums := map[string]string{}
	line := regexp.MustCompile(`^([0-9a-f]{64}) {2}([A-Za-z0-9._+-]+)$`)
	for n, l := range strings.Split(strings.TrimRight(string(data), "\n"), "\n") {
		m := line.FindStringSubmatch(l)
		if m == nil {
			return nil, fmt.Errorf("%s:%d: not '<sha256>  <asset name>': %q", path, n+1, l)
		}
		sums[m[2]] = m[1]
	}
	return sums, nil
}

// abbreviate finds the abbreviation of full the release stamped: it rebuilds
// t with each length from minShort to maxShort and keeps the first whose
// binary checksums.txt names, setting st.ShortCommit and returning that
// binary. When none does, the build is not the release's whatever the
// abbreviation, so the run goes on with git's shortest (minShort) and the
// note says so (every comparison then reports what differs). An
// abbreviation is always a prefix of HEAD, so another commit's binaries are
// never matched.
func (rc recipe) abbreviate(ctx context.Context, src, out string, t target, full string, st *stamp, sums map[string]string) (data []byte, note string, err error) {
	if !fullCommit.MatchString(full) {
		return nil, "", fmt.Errorf("HEAD is %q, not a commit id", full)
	}
	want := sums[t.asset(rc.Binary)]
	for n := minShort; n <= maxShort; n++ {
		st.ShortCommit = full[:n]
		ldflags, renderErr := rc.renderLdflags(*st)
		if renderErr != nil {
			return nil, "", renderErr
		}
		data, err = rc.build(ctx, src, out, t, ldflags)
		if err != nil {
			return nil, "", err
		}
		sum := sha256.Sum256(data)
		if hex.EncodeToString(sum[:]) == want {
			return data, "", nil
		}
		if !strings.Contains(strings.Join(rc.Ldflags, " "), ".ShortCommit") {
			break // the abbreviation is not stamped: another length cannot help
		}
	}
	st.ShortCommit = full[:minShort]
	ldflags, err := rc.renderLdflags(*st)
	if err != nil {
		return nil, "", err
	}
	data, err = rc.build(ctx, src, out, t, ldflags)
	if err != nil {
		return nil, "", err
	}
	return data, fmt.Sprintf(" (no abbreviation of %s from %d to %d characters reproduces %s)", full, minShort, maxShort, t.asset(rc.Binary)), nil
}

// fullCommit is a full commit id.
var fullCommit = regexp.MustCompile(`^[0-9a-f]{40}$`)
