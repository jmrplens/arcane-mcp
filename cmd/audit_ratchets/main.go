// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
)

// toolName is how every message this command prints names its source.
const toolName = "audit_ratchets"

// osExit is a seam over os.Exit, so a test can observe the exit code main
// passes on without ending the test process.
var osExit = os.Exit

func main() {
	osExit(runMain(context.Background(), os.Args[1:], os.Stdout, os.Stderr))
}

// runMain parses the command line, reads both trees from git and judges
// every ratchet. It returns 2 for a usage error, 1 when a ratchet is
// loosened or could not be read, and 0 otherwise.
func runMain(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet(toolName, flag.ContinueOnError)
	flags.SetOutput(stderr)
	base := flags.String("base", "origin/main", "the branch's base; the trees compared are the merge base of -base and -head, and -head")
	head := flags.String("head", "HEAD", "the commit at the tip of the branch")
	dir := flags.String("dir", ".", "the repository to read")
	annotate := flags.Bool("annotate", false, "print a GitHub Actions error command for every loosened ratchet")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if flags.NArg() > 0 {
		_, _ = fmt.Fprintf(stderr, "%s: takes no arguments, and was given %q; name the commits with -base and -head\n", toolName, flags.Args())
		return 2
	}
	revisions := []struct{ flag, rev string }{{"base", *base}, {"head", *head}}
	hashes := make([]string, 0, len(revisions))
	for _, each := range revisions {
		if each.rev == "" || strings.HasPrefix(each.rev, "-") {
			_, _ = fmt.Fprintf(stderr, "%s: -%s %q is not a revision; name a commit, a branch or a tag\n", toolName, each.flag, each.rev)
			return 2
		}
		hash, err := resolveCommit(ctx, *dir, each.rev)
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "%s: -%s %s names no commit in %s (%v); a shallow clone may lack it, so fetch it or check out with fetch-depth: 0\n", toolName, each.flag, each.rev, *dir, err)
			return 1
		}
		hashes = append(hashes, hash)
	}
	fork, err := mergeBase(ctx, *dir, hashes[0], hashes[1])
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "%s: no merge base of %s and %s: %v\n", toolName, *base, *head, err)
		return 1
	}
	_, _ = fmt.Fprintf(stdout, "%s: %s against the merge base %s of %s\n", toolName, short(hashes[1]), short(fork), *base)
	if judge(ctx, tree{*dir, fork}, tree{*dir, hashes[1]}, *annotate, stdout) {
		return 1
	}
	return 0
}

// judge prints every ratchet's verdict and reports whether one failed.
func judge(ctx context.Context, base, head reader, annotate bool, stdout io.Writer) bool {
	failed := false
	for _, r := range []result{checkFloor(ctx, base, head), checkOverviews(ctx, base, head)} {
		verdict := "ok"
		if r.failed {
			verdict, failed = "FAIL", true
			if annotate {
				_, _ = fmt.Fprintf(stdout, "::error title=%s::%s\n", r.name, r.line)
			}
		}
		_, _ = fmt.Fprintf(stdout, "%s %s: %s\n", verdict, r.name, r.line)
	}
	return failed
}

// short is a commit hash's first 12 digits.
func short(hash string) string {
	return hash[:min(len(hash), 12)]
}
