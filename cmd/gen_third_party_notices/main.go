// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Command gen_third_party_notices writes THIRD_PARTY_NOTICES: the license
// of the Arcane OpenAPI document the release binaries of arcane-mcp embed, and
// the license, notice and patent texts of the Go standard library and of every
// module they link.
//
// arcane-mcp is MIT and its LICENSE travels with every release artifact. The
// binaries also carry the Go standard library and a dozen modules under
// BSD-3-Clause, Apache-2.0 and MIT, whose terms ask for their texts to go
// with a binary redistribution; the SPDX SBOMs of a release name each license
// but carry none of the texts. This file is those texts.
//
// The binaries embed api/arcane.openapi.json too, and text and data generated
// from it and from Arcane's source. Those are Arcane's, under BSD-3-Clause, and
// no build graph names them, so their license is read from a file kept beside
// the document: api/LICENSE.arcane, a copy of Arcane's LICENSE.
//
// What is linked is read from the build graph, not from go.mod: for each
// release target (GOOS/GOARCH, CGO_ENABLED=0) the command runs
//
//	go list -deps -json=ImportPath,Dir,Standard,Module ./cmd/arcane-mcp
//
// and keeps every module that provides a linked package, so modules that only
// tests or tools import (go.yaml.in/yaml/v3 today) stay out and a module that
// only one platform links (golang.org/x/sys/windows) is marked as such. For
// each module the texts are read from its directory in the module cache: the
// files at the module root named LICENSE (either spelling), COPYING,
// COPYRIGHT, NOTICE or PATENTS, alone or with a prefix or suffix, and the
// same names in the directory of every linked package below the root and in
// each directory between them (code copied into a module from another project
// keeps that project's license where it was put). The standard library's
// texts are GOROOT's LICENSE and PATENTS.
//
// It refuses, rather than write a file short of something: a failing
// `go list`, a module that is not in the module cache or is replaced by a
// local directory, a module or GOROOT with no license file at all, and an
// Arcane license file that is missing or empty.
//
// The output names no Go version and no date, so it changes only when the
// linked modules or Arcane's license change: `-check` compares it with the
// committed file and is part of `make check` (it needs the module cache
// `go build` fills and no network). GoReleaser runs the check before a
// release and ships the file as a release asset listed in the signed
// checksums.txt.
//
//	go run ./cmd/gen_third_party_notices          # write THIRD_PARTY_NOTICES
//	go run ./cmd/gen_third_party_notices -check   # exit 1 when it is stale
//
// Exit codes: 0 done, 1 stale or not generated, 2 bad arguments.
package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
)

// toolName is how the command names itself in its messages.
const toolName = "gen_third_party_notices"

// defaultTargets are the release targets of .goreleaser.yml.
const defaultTargets = "darwin/amd64,darwin/arm64,linux/amd64,linux/arm64,windows/amd64,windows/arm64"

func main() {
	os.Exit(realMain(os.Args[1:], os.Stdout, os.Stderr, newGoTool()))
}

// realMain is main without the process: it parses args, generates the
// notices with the toolchain tc and writes or checks them, returning the
// exit code.
func realMain(args []string, stdout, stderr io.Writer, tc toolchain) int {
	fs := flag.NewFlagSet(toolName, flag.ContinueOnError)
	fs.SetOutput(stderr)
	out := fs.String("o", "THIRD_PARTY_NOTICES", "file to write or check")
	check := fs.Bool("check", false, "compare with the file instead of writing it; exit 1 when it differs")
	targets := fs.String("targets", defaultTargets, "comma-separated GOOS/GOARCH release targets")
	mainPkg := fs.String("main", "./cmd/arcane-mcp", "main package of the release binaries")
	arcaneLicense := fs.String("arcane-license", "api/LICENSE.arcane", "license file of the Arcane OpenAPI document the binaries embed")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() != 0 {
		_, _ = fmt.Fprintf(stderr, "%s: unexpected arguments %q\n", toolName, fs.Args())
		return 2
	}
	list, err := parseTargets(*targets)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "%s: %v\n", toolName, err)
		return 2
	}
	doc, n, err := generate(tc, *mainPkg, *arcaneLicense, list)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "%s: %v\n", toolName, err)
		return 1
	}
	if *check {
		current, readErr := os.ReadFile(*out)
		if readErr != nil || !bytes.Equal(current, doc) {
			_, _ = fmt.Fprintf(stderr, "%s: %s is stale or missing; run make gen-third-party-notices\n", toolName, *out)
			return 1
		}
		_, _ = fmt.Fprintf(stdout, "%s: %s is current (%d modules)\n", toolName, *out, n)
		return 0
	}
	if writeErr := os.WriteFile(*out, doc, 0o644); writeErr != nil { //nolint:gosec // a public, committed text file
		_, _ = fmt.Fprintf(stderr, "%s: %v\n", toolName, writeErr)
		return 1
	}
	_, _ = fmt.Fprintf(stdout, "%s: wrote %s (Arcane, the Go standard library and %d modules, %d targets)\n", toolName, *out, n, len(list))
	return 0
}

// target is one GOOS/GOARCH pair.
type target struct{ goos, goarch string }

func (t target) String() string { return t.goos + "/" + t.goarch }

// parseTargets reads a comma-separated GOOS/GOARCH list.
func parseTargets(s string) ([]target, error) {
	var out []target
	for item := range strings.SplitSeq(s, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		goos, goarch, ok := strings.Cut(item, "/")
		if !ok || goos == "" || goarch == "" || strings.Contains(goarch, "/") {
			return nil, fmt.Errorf("target %q is not GOOS/GOARCH", item)
		}
		out = append(out, target{goos, goarch})
	}
	if len(out) == 0 {
		return nil, errors.New("no targets")
	}
	return out, nil
}
