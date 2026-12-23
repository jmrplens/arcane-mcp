// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Command gen_since maintains api/since.yaml, the first Arcane release of
// every catalog route (D49): a route of the vendored spec or an implemented
// extra route without an entry gets api/ARCANE_VERSION (the release being
// vendored), an entry for a route that left is dropped, and every other
// value is kept. make update-spec runs it after fetching a spec, so a
// release sync needs no manual step.
//
// -reset starts the history over at a release (the sync to a new major,
// D49): the floor becomes that release and every route is recorded at
// it, so no route is checked at call time until a later release adds one.
//
//	go run ./cmd/gen_since                 # write
//	go run ./cmd/gen_since -check          # fail if since.yaml would change
//	go run ./cmd/gen_since -reset v3.0.0   # new floor, every route at it
package main

import (
	"bytes"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/jmrplens/arcane-mcp/v3/internal/inventory"
	"github.com/jmrplens/arcane-mcp/v3/internal/openapi"
)

func main() {
	os.Exit(realMain(os.Args[1:], os.Stdout, os.Stderr))
}

// realMain is main without the process, returning the exit code.
func realMain(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("gen_since", flag.ContinueOnError)
	fs.SetOutput(stderr)
	check := fs.Bool("check", false, "report a stale since.yaml instead of writing it")
	root := fs.String("root", ".", "repository root")
	reset := fs.String("reset", "", "start the history over: this release becomes the floor and every route is recorded at it")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *check && *reset != "" {
		_, _ = fmt.Fprintln(stderr, "gen_since: -check and -reset exclude each other")
		return 2
	}
	if err := run(*root, *check, *reset, stdout); err != nil {
		_, _ = fmt.Fprintln(stderr, "gen_since:", err)
		return 1
	}
	return 0
}

// resetSince starts the history over (-reset): a floor of reset, every
// route at it, written to dir/since.yaml.
func resetSince(dir string, want map[string]bool, reset, version string, stdout io.Writer) error {
	s := &inventory.Since{Floor: reset, Routes: map[string]string{}}
	s.Sync(want, reset)
	if err := s.Check(want, version); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "since.yaml"), s.Marshal(), 0o644); err != nil { //nolint:gosec // vendored source file, world-readable like the rest of the tree
		return fmt.Errorf("write since.yaml: %w", err)
	}
	_, _ = fmt.Fprintf(stdout, "since.yaml: history reset, floor %s, %d routes at it\n", reset, len(want))
	return nil
}

// run reads the files under root/api, syncs since.yaml and writes it (or,
// with check, fails when it would change). It reads the files from disk,
// not the embedded copies, because it runs right after fetch_spec rewrote
// them, and it does not load the whole inventory, which refuses a spec
// whose new operations have no since.yaml entry yet.
func run(root string, check bool, reset string, stdout io.Writer) error {
	dir := filepath.Join(root, "api")
	read := func(name string) ([]byte, error) {
		b, err := os.ReadFile(filepath.Clean(filepath.Join(dir, name)))
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", name, err)
		}
		return b, nil
	}
	specData, err := read("arcane.openapi.json")
	if err != nil {
		return err
	}
	spec, err := openapi.Parse(specData)
	if err != nil {
		return err
	}
	extraData, err := read("extra-routes.yaml")
	if err != nil {
		return err
	}
	var er struct {
		Routes []inventory.ExtraRoute `yaml:"routes"`
	}
	if err = yaml.Unmarshal(extraData, &er); err != nil {
		return fmt.Errorf("extra-routes.yaml: %w", err)
	}
	allowData, err := read("coverage-allowlist.yaml")
	if err != nil {
		return err
	}
	var al struct {
		Allow []inventory.Allowed `yaml:"allow"`
	}
	if err = yaml.Unmarshal(allowData, &al); err != nil {
		return fmt.Errorf("coverage-allowlist.yaml: %w", err)
	}
	allow := make(map[string]inventory.Allowed, len(al.Allow))
	for _, a := range al.Allow {
		allow[a.ID] = a
	}
	versionData, err := read("ARCANE_VERSION")
	if err != nil {
		return err
	}
	version := strings.TrimSpace(string(versionData))
	old, err := read("since.yaml")
	if err != nil {
		return err
	}
	s, err := inventory.ParseSince(old)
	if err != nil {
		return err
	}
	want := inventory.SinceRoutes(spec, er.Routes, allow)
	if reset != "" {
		return resetSince(dir, want, reset, version, stdout)
	}
	added, removed := s.Sync(want, version)
	if checkErr := s.Check(want, version); checkErr != nil {
		return checkErr
	}
	out := s.Marshal()
	if check {
		if !bytes.Equal(old, out) {
			return fmt.Errorf("api/since.yaml is stale (run go run ./cmd/gen_since): %d to add, %d to drop", len(added), len(removed))
		}
		return nil
	}
	for _, id := range added {
		_, _ = fmt.Fprintf(stdout, "since.yaml: %s = %s (new)\n", id, version)
	}
	for _, id := range removed {
		_, _ = fmt.Fprintf(stdout, "since.yaml: %s dropped (no longer a route)\n", id)
	}
	if bytes.Equal(old, out) {
		return nil
	}
	if err = os.WriteFile(filepath.Join(dir, "since.yaml"), out, 0o644); err != nil { //nolint:gosec // vendored source file, world-readable like the rest of the tree
		return fmt.Errorf("write since.yaml: %w", err)
	}
	return nil
}
