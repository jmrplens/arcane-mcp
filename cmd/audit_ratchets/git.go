// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

// errNoPath is a path the tree does not hold.
var errNoPath = errors.New("not in the tree")

// runGit runs git in dir and returns what it printed on stdout. A failure
// carries what git said on stderr. The program is resolved to an absolute
// path first, as audit_dco does.
func runGit(ctx context.Context, dir string, args ...string) (string, error) {
	bin, err := exec.LookPath("git")
	if err != nil {
		return "", fmt.Errorf("find git: %w", err)
	}
	// #nosec G204 G702 -- the program is the absolute path just resolved, with arguments built from resolved commit hashes and fixed paths
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return string(out), nil
}

// tree reads the files of one commit.
type tree struct {
	dir  string
	hash string
}

// resolveCommit returns the full hash of the commit rev names in dir.
func resolveCommit(ctx context.Context, dir, rev string) (string, error) {
	out, err := runGit(ctx, dir, "rev-parse", "--verify", "--end-of-options", rev+"^{commit}")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

// mergeBase returns the best common ancestor of two commits.
func mergeBase(ctx context.Context, dir, a, b string) (string, error) {
	out, err := runGit(ctx, dir, "merge-base", a, b)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

// file returns the content of path in the tree, or errNoPath.
func (t tree) file(ctx context.Context, path string) ([]byte, error) {
	names, err := runGit(ctx, t.dir, "ls-tree", "--name-only", t.hash, "--", path)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(names) != path {
		return nil, fmt.Errorf("%s: %w", path, errNoPath)
	}
	out, err := runGit(ctx, t.dir, "cat-file", "blob", t.hash+":"+path)
	if err != nil {
		return nil, err
	}
	return []byte(out), nil
}

// list returns the names of the files directly in dir in the tree, or
// errNoPath when the tree has no such directory.
func (t tree) list(ctx context.Context, dir string) ([]string, error) {
	out, err := runGit(ctx, t.dir, "ls-tree", "--name-only", t.hash, "--", dir+"/")
	if err != nil {
		return nil, err
	}
	var names []string
	for line := range strings.Lines(out) {
		names = append(names, strings.TrimSuffix(line, "\n"))
	}
	if len(names) == 0 {
		return nil, fmt.Errorf("%s: %w", dir, errNoPath)
	}
	return names, nil
}
