// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/build"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// toolchain is what generate asks the go command. goTool runs the real one;
// the tests hand in fixtures.
type toolchain interface {
	// ListDeps returns the `go list -deps -json` stream of mainPkg built for t.
	ListDeps(mainPkg string, t target) ([]byte, error)
	// GOROOT returns the root of the toolchain that builds the release.
	GOROOT() (string, error)
}

// goTool is the go command of the toolchain at root, run by its path and not
// searched for on PATH.
type goTool struct{ root string }

// newGoTool is the go command of the toolchain that runs this generator:
// GOROOT, or the root the go command built it from, which go.mod's toolchain
// line resolved to the release's Go.
func newGoTool() goTool { return goTool{root: build.Default.GOROOT} }

// command is the toolchain's go command with args.
func (g goTool) command(args ...string) (*exec.Cmd, error) {
	if g.root == "" {
		return nil, errors.New("the root of the Go toolchain is unknown: run the generator with go run and without -trimpath, or set GOROOT")
	}
	return exec.CommandContext(context.Background(), filepath.Join(g.root, "bin", "go"), args...), nil //nolint:gosec // G204: the toolchain's own go command
}

func (g goTool) ListDeps(mainPkg string, t target) ([]byte, error) {
	cmd, err := g.command("list", "-deps", "-json=ImportPath,Dir,Standard,Module", mainPkg)
	if err != nil {
		return nil, err
	}
	cmd.Env = append(os.Environ(), "GOOS="+t.goos, "GOARCH="+t.goarch, "CGO_ENABLED=0", "GOFLAGS=-mod=readonly")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go list -deps %s for %s: %w: %s", mainPkg, t, err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

func (g goTool) GOROOT() (string, error) {
	cmd, err := g.command("env", "GOROOT")
	if err != nil {
		return "", err
	}
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("go env GOROOT: %w", err)
	}
	return strings.TrimSpace(string(out)), nil
}

// listedModule is the module part of a `go list -json` package.
type listedModule struct {
	Path    string
	Version string
	Dir     string
	Main    bool
	Replace *listedModule
}

// listedPackage is one package of a `go list -deps -json` stream.
type listedPackage struct {
	ImportPath string
	Dir        string
	Standard   bool
	Module     *listedModule
}

// module is one linked module: the version and directory its code comes
// from, the targets that link it and the linked package directories (import
// path → directory) below its root.
type module struct {
	path, version, dir string
	targets            map[string]bool
	pkgDirs            map[string]string
}

// licenseName matches license, notice and patent files: LICENSE in either
// spelling, UNLICENSE, COPYING, COPYRIGHT, NOTICE and PATENTS, in any case,
// alone, with a suffix (LICENSE.txt, LICENSE-APACHE) or a prefix
// (MIT-LICENSE). Go source files never match.
var licenseName = regexp.MustCompile(`(?i)^(?:[a-z0-9]+[-_])*(?:un)?(?:licen[cs]e|copying|copyright|notices?|patents)(?:[-._][a-z0-9._-]*)?$`)

// generate lists the packages mainPkg links on every target and renders the
// notices, returning the document and the number of modules it covers.
func generate(tc toolchain, mainPkg, arcaneLicense string, targets []target) (doc []byte, count int, err error) {
	modules := map[string]*module{}
	for _, t := range targets {
		raw, listErr := tc.ListDeps(mainPkg, t)
		if listErr != nil {
			return nil, 0, listErr
		}
		if collectErr := collect(modules, raw, t); collectErr != nil {
			return nil, 0, collectErr
		}
	}
	goroot, err := tc.GOROOT()
	if err != nil {
		return nil, 0, err
	}
	doc, err = render(modules, goroot, arcaneLicense, targets)
	if err != nil {
		return nil, 0, err
	}
	return doc, len(modules), nil
}

// collect folds one target's package stream into modules.
func collect(modules map[string]*module, raw []byte, t target) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	for {
		var p listedPackage
		err := dec.Decode(&p)
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read go list output for %s: %w", t, err)
		}
		if p.Standard || p.Module == nil || p.Module.Main {
			continue
		}
		err = addPackage(modules, p, t)
		if err != nil {
			return err
		}
	}
}

// addPackage folds one package of a published module that target t links
// into modules. A module linked at two versions is refused.
func addPackage(modules map[string]*module, p listedPackage, t target) error {
	src, err := p.Module.published()
	if err != nil {
		return err
	}
	m := modules[src.Path]
	if m == nil {
		m = &module{path: src.Path, version: src.Version, dir: src.Dir, targets: map[string]bool{}, pkgDirs: map[string]string{}}
		modules[src.Path] = m
	}
	if m.version != src.Version {
		return fmt.Errorf("module %s is linked at %s and %s", src.Path, m.version, src.Version)
	}
	m.targets[t.String()] = true
	if p.Dir != "" && p.Dir != m.dir {
		m.pkgDirs[p.ImportPath] = p.Dir
	}
	return nil
}

// published is the module the code of m comes from: m itself, or the module
// that replaces it. A replacement by a local directory is refused, and so is
// a module whose directory the go command does not know.
func (m *listedModule) published() (*listedModule, error) {
	src := m
	if r := m.Replace; r != nil {
		if r.Version == "" {
			return nil, fmt.Errorf("module %s is replaced by the local directory %s; a release links only published modules", m.Path, r.Path)
		}
		src = r
	}
	if src.Dir == "" {
		return nil, fmt.Errorf("module %s %s is not in the module cache (run go mod download)", src.Path, src.Version)
	}
	return src, nil
}

// licenseFiles returns the license-like regular files directly in dir,
// sorted by name.
func licenseFiles(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", dir, err)
	}
	var names []string
	for _, e := range entries {
		if e.Type().IsRegular() && licenseName.MatchString(e.Name()) && !strings.HasSuffix(e.Name(), ".go") {
			names = append(names, e.Name())
		}
	}
	return names, nil
}

// text is one license file: its heading and its normalised content.
type text struct{ heading, body string }

// readTexts reads the license files of dir, each headed by label + name.
func readTexts(dir, label string) ([]text, error) {
	names, err := licenseFiles(dir)
	if err != nil {
		return nil, err
	}
	out := make([]text, 0, len(names))
	for _, name := range names {
		body, readErr := readBody(filepath.Join(dir, name))
		if readErr != nil {
			return nil, readErr
		}
		out = append(out, text{heading: name + label, body: body})
	}
	return out, nil
}

// readBody reads one license file with LF line ends and no trailing blanks.
func readBody(path string) (string, error) {
	b, err := os.ReadFile(path) //nolint:gosec // a file of the module cache, GOROOT or this repository
	if err != nil {
		return "", fmt.Errorf("read a license file: %w", err)
	}
	return strings.TrimRight(strings.ReplaceAll(string(b), "\r\n", "\n"), " \t\n"), nil
}

// subdirTexts reads the license files of the linked package directories of m
// below its root and of every directory between them and the root, each
// named with the import path of its directory.
func subdirTexts(m *module) ([]text, error) {
	seen := map[string]string{} // directory → import path
	for importPath, dir := range m.pkgDirs {
		rel, err := filepath.Rel(m.dir, dir)
		if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
			continue
		}
		for rel != "." {
			seen[filepath.Join(m.dir, rel)] = importPath
			rel = filepath.Dir(rel)
			importPath = m.path + "/" + filepath.ToSlash(rel)
		}
	}
	dirs := make([]string, 0, len(seen))
	for dir := range seen {
		dirs = append(dirs, dir)
	}
	slices.Sort(dirs)
	var out []text
	for _, dir := range dirs {
		texts, err := readTexts(dir, " in "+seen[dir])
		if err != nil {
			return nil, err
		}
		out = append(out, texts...)
	}
	return out, nil
}

// arcaneTitle heads the section of what the binaries embed from Arcane.
const arcaneTitle = "Arcane OpenAPI document (https://github.com/getarcaneapp/arcane),\napi/arcane.openapi.json and what is generated from it"

// rule separates the sections of the document.
var rule = strings.Repeat("=", 80)

// render writes the document: a header, the module list, the license of what
// comes from Arcane, the standard library's texts, then each module's.
func render(modules map[string]*module, goroot, arcaneLicense string, targets []target) ([]byte, error) {
	names := make([]string, 0, len(modules))
	for path := range modules {
		names = append(names, path)
	}
	slices.Sort(names)
	all := make([]string, 0, len(targets))
	for _, t := range targets {
		all = append(all, t.String())
	}

	var b strings.Builder
	b.WriteString("THIRD-PARTY NOTICES\n\n")
	b.WriteString("arcane-mcp is licensed under the MIT License (LICENSE). Its release binaries\n")
	b.WriteString("also contain the Arcane OpenAPI document (api/arcane.openapi.json), text and\n")
	b.WriteString("data generated from it and from Arcane's source, the Go standard library and\n")
	b.WriteString("the modules listed below. The license, notice and patent texts of all of them\n")
	b.WriteString("follow; the MIT License of arcane-mcp does not cover them.\n\n")
	fmt.Fprintf(&b, "Generated by `make gen-third-party-notices` from the packages\n./cmd/arcane-mcp links on these targets (CGO_ENABLED=0):\n\n  %s\n\nDo not edit by hand.\n\n", strings.Join(all, " "))
	b.WriteString("Modules:\n\n")
	for _, path := range names {
		m := modules[path]
		fmt.Fprintf(&b, "  %s %s%s\n", m.path, m.version, onlyOn(m.targets, all))
	}

	arcaneText, err := readBody(arcaneLicense)
	if err != nil {
		return nil, err
	}
	if arcaneText == "" {
		return nil, fmt.Errorf("the Arcane license file %s is empty", arcaneLicense)
	}
	section(&b, arcaneTitle, []text{{heading: filepath.Base(arcaneLicense), body: arcaneText}})

	stdTexts, err := readTexts(goroot, "")
	if err != nil {
		return nil, err
	}
	if len(stdTexts) == 0 {
		return nil, fmt.Errorf("GOROOT %s has no license file", goroot)
	}
	section(&b, "The Go standard library and runtime (https://go.dev/)", stdTexts)

	for _, path := range names {
		m := modules[path]
		texts, readErr := readTexts(m.dir, "")
		if readErr != nil {
			return nil, readErr
		}
		if len(texts) == 0 {
			return nil, fmt.Errorf("module %s %s has no license file at its root (%s)", m.path, m.version, m.dir)
		}
		sub, subErr := subdirTexts(m)
		if subErr != nil {
			return nil, subErr
		}
		section(&b, m.path+" "+m.version, append(texts, sub...))
	}
	return []byte(b.String()), nil
}

// onlyOn says which targets link a module that not every target links.
func onlyOn(linked map[string]bool, all []string) string {
	var some []string
	for _, t := range all {
		if linked[t] {
			some = append(some, t)
		}
	}
	if len(some) == len(all) {
		return ""
	}
	return " (only " + strings.Join(some, ", ") + ")"
}

// section writes one titled block of texts.
func section(b *strings.Builder, title string, texts []text) {
	fmt.Fprintf(b, "\n%s\n%s\n%s\n", rule, title, rule)
	for _, t := range texts {
		fmt.Fprintf(b, "\n--- %s ---\n\n%s\n", t.heading, t.body)
	}
}
