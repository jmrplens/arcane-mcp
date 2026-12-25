// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeTool serves go list streams per target and a GOROOT from fixtures.
type fakeTool struct {
	streams map[string][]listedPackage
	goroot  string
	listErr error
	rootErr error
	arcane  string // the Arcane license file handed to the generator
}

func (f fakeTool) ListDeps(_ string, t target) ([]byte, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	for _, p := range f.streams[t.String()] {
		if err := enc.Encode(p); err != nil {
			return nil, err
		}
	}
	return b.Bytes(), nil
}

func (f fakeTool) GOROOT() (string, error) { return f.goroot, f.rootErr }

// writeFiles creates files (path relative to root → content).
func writeFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// fixture is a GOROOT and a module cache with two modules: a, linked on both
// targets with a vendored license below its root, and b, linked only on
// windows and replaced by a published fork.
func fixture(t *testing.T) fakeTool {
	t.Helper()
	dir := t.TempDir()
	goroot := filepath.Join(dir, "goroot")
	modA := filepath.Join(dir, "mod", "example.com", "a@v1.0.0")
	modB := filepath.Join(dir, "mod", "example.com", "fork@v2.0.0")
	writeFiles(t, goroot, map[string]string{"LICENSE": "Go license\r\n", "PATENTS": "Go patents\n", "README.md": "no"})
	writeFiles(t, dir, map[string]string{"api/LICENSE.arcane": "Arcane license\r\n\r\n"})
	writeFiles(t, modA, map[string]string{
		"LICENSE":                   "A license\n\n",
		"NOTICE.txt":                "A notice",
		"license.go":                "package a",
		"inner/deep/vendor/COPYING": "vendored license",
		"inner/x.go":                "package inner",
	})
	writeFiles(t, modB, map[string]string{"LICENSE-APACHE": "B license"})
	a := &listedModule{Path: "example.com/a", Version: "v1.0.0", Dir: modA}
	b := &listedModule{Path: "example.com/b", Version: "v1.0.0", Replace: &listedModule{Path: "example.com/fork", Version: "v2.0.0", Dir: modB}}
	main := &listedModule{Path: "example.com/main", Main: true}
	common := []listedPackage{
		{ImportPath: "fmt", Standard: true},
		{ImportPath: "example.com/main/cmd", Module: main},
		{ImportPath: "example.com/a", Dir: modA, Module: a},
		{ImportPath: "example.com/a/inner/deep/vendor", Dir: filepath.Join(modA, "inner", "deep", "vendor"), Module: a},
		{ImportPath: "example.com/nomodule"},
	}
	return fakeTool{
		goroot: goroot,
		arcane: filepath.Join(dir, "api", "LICENSE.arcane"),
		streams: map[string][]listedPackage{
			"linux/amd64":   common,
			"windows/amd64": append(append([]listedPackage{}, common...), listedPackage{ImportPath: "example.com/b", Dir: modB, Module: b}),
		},
	}
}

var twoTargets = []target{{"linux", "amd64"}, {"windows", "amd64"}}

// generateFixture runs generate over f and its Arcane license file.
func generateFixture(f fakeTool) (doc []byte, count int, err error) {
	return generate(f, "./cmd", f.arcane, twoTargets)
}

func TestGenerate_Fixture_ListsModulesAndTexts(t *testing.T) {
	doc, n, err := generateFixture(fixture(t))
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Fatalf("modules = %d, want 2", n)
	}
	s := string(doc)
	for _, want := range []string{
		"  linux/amd64 windows/amd64\n",
		rule + "\n" + arcaneTitle + "\n" + rule + "\n\n--- LICENSE.arcane ---\n\nArcane license\n\n" + rule,
		"the Arcane OpenAPI document",
		"  example.com/a v1.0.0\n",
		"  example.com/fork v2.0.0 (only windows/amd64)\n",
		"--- LICENSE ---\n\nGo license\n",
		"--- PATENTS ---\n\nGo patents\n",
		"example.com/a v1.0.0\n" + rule,
		"--- LICENSE ---\n\nA license\n",
		"--- NOTICE.txt ---\n\nA notice\n",
		"--- COPYING in example.com/a/inner/deep/vendor ---\n\nvendored license\n",
		"--- LICENSE-APACHE ---\n\nB license\n",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("document lacks %q:\n%s", want, s)
		}
	}
	for _, unwanted := range []string{"license.go", "README", "example.com/main", "\r", "x.go"} {
		if strings.Contains(s, unwanted) {
			t.Errorf("document contains %q", unwanted)
		}
	}
	if strings.Index(s, "example.com/a v1.0.0\n"+rule) > strings.Index(s, "example.com/fork v2.0.0\n"+rule) {
		t.Error("modules are not sorted")
	}
	again, _, err := generateFixture(fixture(t))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(again), rule) != strings.Count(s, rule) {
		t.Error("output is not stable")
	}
}

func TestGenerate_Refusals_Error(t *testing.T) {
	cases := map[string]func(f *fakeTool){
		"list fails":   func(f *fakeTool) { f.listErr = errors.New("boom") },
		"goroot fails": func(f *fakeTool) { f.rootErr = errors.New("boom") },
		"goroot without license": func(f *fakeTool) {
			f.goroot = t.TempDir()
		},
		"goroot missing": func(f *fakeTool) { f.goroot = filepath.Join(t.TempDir(), "none") },
		"module not in cache": func(f *fakeTool) {
			f.streams["linux/amd64"] = []listedPackage{{ImportPath: "x.org/m", Module: &listedModule{Path: "x.org/m", Version: "v1.0.0"}}}
		},
		"local replacement": func(f *fakeTool) {
			f.streams["linux/amd64"] = []listedPackage{{ImportPath: "x.org/m", Module: &listedModule{Path: "x.org/m", Version: "v1.0.0", Replace: &listedModule{Path: "../m", Dir: "/m"}}}}
		},
		"two versions": func(f *fakeTool) {
			m := f.streams["windows/amd64"]
			f.streams["windows/amd64"] = append(m[:2:2], listedPackage{ImportPath: "example.com/a", Dir: "/x", Module: &listedModule{Path: "example.com/a", Version: "v9.0.0", Dir: "/x"}})
		},
		"arcane license missing": func(f *fakeTool) { f.arcane = filepath.Join(t.TempDir(), "LICENSE.arcane") },
		"arcane license empty": func(f *fakeTool) {
			f.arcane = filepath.Join(t.TempDir(), "LICENSE.arcane")
			writeFiles(t, filepath.Dir(f.arcane), map[string]string{"LICENSE.arcane": " \r\n\n"})
		},
		"module without license": func(f *fakeTool) {
			dir := t.TempDir()
			f.streams["linux/amd64"] = []listedPackage{{ImportPath: "x.org/m", Dir: dir, Module: &listedModule{Path: "x.org/m", Version: "v1.0.0", Dir: dir}}}
		},
		"module dir unreadable": func(f *fakeTool) {
			dir := filepath.Join(t.TempDir(), "gone")
			f.streams["linux/amd64"] = []listedPackage{{ImportPath: "x.org/m", Dir: dir, Module: &listedModule{Path: "x.org/m", Version: "v1.0.0", Dir: dir}}}
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			f := fixture(t)
			mutate(&f)
			if _, _, err := generateFixture(f); err == nil {
				t.Fatal("generate succeeded")
			}
		})
	}
}

// badStream is a toolchain whose go list output is not JSON.
type badStream struct{ fakeTool }

func (badStream) ListDeps(string, target) ([]byte, error) { return []byte("{not json"), nil }

func TestGenerate_BadStream_Error(t *testing.T) {
	f := fixture(t)
	if _, _, err := generate(badStream{f}, "./cmd", f.arcane, twoTargets); err == nil {
		t.Fatal("generate succeeded on a malformed stream")
	}
}

// A module keeps the directories of its linked packages, but for its own
// and for a package go list gives none.
func TestAddPackage_KeepsPackageDirsBelowTheModule(t *testing.T) {
	mod := &listedModule{Path: "x.org/m", Version: "v1.0.0", Dir: "/m"}
	modules := map[string]*module{}
	for importPath, dir := range map[string]string{"x.org/m": "/m", "x.org/m/sub": "/m/sub", "x.org/m/none": ""} {
		if err := addPackage(modules, listedPackage{ImportPath: importPath, Dir: dir, Module: mod}, twoTargets[0]); err != nil {
			t.Fatal(err)
		}
	}
	if got := modules["x.org/m"].pkgDirs; len(got) != 1 || got["x.org/m/sub"] != "/m/sub" {
		t.Errorf("package directories %v, want only the one of x.org/m/sub", got)
	}
}

func TestSubdirTexts_UnreadableDir_Error(t *testing.T) {
	root := t.TempDir()
	m := &module{path: "x.org/m", dir: root, pkgDirs: map[string]string{
		"x.org/m/gone":    filepath.Join(root, "gone"),
		"outside":         filepath.Join(filepath.Dir(root), "elsewhere"),
		"x.org/m/rootdup": root,
	}}
	if _, err := subdirTexts(m); err == nil {
		t.Fatal("subdirTexts read a missing directory")
	}
}

// TestSubdirTexts_OnlyBelowTheRoot: a linked package directory outside the
// module, or the module root itself, adds no text, and one below the root
// adds its own under its import path.
func TestSubdirTexts_OnlyBelowTheRoot(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "m")
	for dir, body := range map[string]string{
		filepath.Join(parent, "elsewhere"): "OUTSIDE",
		parent:                             "PARENT",
		root:                               "ROOT",
		filepath.Join(root, "sub"):         "SUB",
	} {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "LICENSE"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	m := &module{path: "x.org/m", dir: root, pkgDirs: map[string]string{
		"outside":     filepath.Join(parent, "elsewhere"),
		"x.org/m":     root,
		"x.org/m/sub": filepath.Join(root, "sub"),
	}}
	texts, err := subdirTexts(m)
	if err != nil {
		t.Fatal(err)
	}
	if len(texts) != 1 || !strings.Contains(texts[0].body, "SUB") || !strings.Contains(texts[0].heading, "x.org/m/sub") {
		t.Errorf("subdirTexts = %+v, want only sub's LICENSE", texts)
	}
}

func TestParseTargets_Inputs_AcceptsPairsOnly(t *testing.T) {
	got, err := parseTargets(" linux/amd64, ,darwin/arm64")
	if err != nil || len(got) != 2 || got[1].String() != "darwin/arm64" {
		t.Fatalf("parseTargets = %v, %v", got, err)
	}
	for _, bad := range []string{"", ",", "linux", "/amd64", "linux/", "linux/amd64/v2"} {
		if _, badErr := parseTargets(bad); badErr == nil {
			t.Errorf("parseTargets(%q) succeeded", bad)
		}
	}
}

func TestRealMain_WriteThenCheck_DetectsStale(t *testing.T) {
	f := fixture(t)
	out := filepath.Join(t.TempDir(), "NOTICES")
	var stdout, stderr bytes.Buffer
	args := []string{"-o", out, "-targets", "linux/amd64,windows/amd64", "-arcane-license", f.arcane}
	if code := realMain(args, &stdout, &stderr, f); code != 0 {
		t.Fatalf("write: exit %d: %s", code, stderr.String())
	}
	if code := realMain(append(args, "-check"), &stdout, &stderr, f); code != 0 {
		t.Fatalf("check: exit %d: %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "is current (2 modules)") {
		t.Errorf("stdout = %q", stdout.String())
	}
	if err := os.WriteFile(out, []byte("stale"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code := realMain(append(args, "-check"), &stdout, &stderr, f); code != 1 {
		t.Fatalf("stale check: exit %d", code)
	}
	if code := realMain([]string{"-o", filepath.Join(out, "missing", "x"), "-targets", "linux/amd64", "-arcane-license", f.arcane}, &stdout, &stderr, f); code != 1 {
		t.Fatalf("unwritable output: exit %d", code)
	}
}

func TestRealMain_BadInput_ExitCodes(t *testing.T) {
	f := fixture(t)
	for _, c := range []struct {
		args []string
		code int
	}{
		{[]string{"-h"}, 0},
		{[]string{"-nope"}, 2},
		{[]string{"extra"}, 2},
		{[]string{"-targets", "bad"}, 2},
	} {
		var stdout, stderr bytes.Buffer
		if code := realMain(c.args, &stdout, &stderr, f); code != c.code {
			t.Errorf("realMain(%q) = %d, want %d", c.args, code, c.code)
		}
	}
	f.listErr = errors.New("boom")
	var stdout, stderr bytes.Buffer
	if code := realMain([]string{"-check"}, &stdout, &stderr, f); code != 1 {
		t.Errorf("failing toolchain: exit %d", code)
	}
}

// TestCommittedNotices_AreCurrent runs the real go command over the real
// module: the committed THIRD_PARTY_NOTICES must be what the generator
// writes (make check runs the same comparison).
func TestCommittedNotices_RealModule_AreCurrent(t *testing.T) {
	if testing.Short() {
		t.Skip("runs go list six times")
	}
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(root)
	var stdout, stderr bytes.Buffer
	if code := realMain([]string{"-check"}, &stdout, &stderr, newGoTool()); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
}

func TestGoTool_OutsideModule_ListDepsErrors(t *testing.T) {
	t.Chdir(t.TempDir())
	_, err := newGoTool().ListDeps("./nothing", target{"linux", "amd64"})
	if err == nil || !strings.Contains(err.Error(), "go list -deps ./nothing for linux/amd64") {
		t.Fatalf("go list outside a module: %v", err)
	}
}

// TestGoTool_PathWithoutGo_RunsTheToolchainsGo: the go command is run by its
// path below the toolchain's root, so what PATH holds does not matter.
func TestGoTool_PathWithoutGo_RunsTheToolchainsGo(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	root, err := newGoTool().GOROOT()
	if err != nil {
		t.Fatal(err)
	}
	if !filepath.IsAbs(root) {
		t.Errorf("GOROOT = %q, want an absolute path", root)
	}
}

// TestGoTool_UnusableRoot_Errors: without a root nothing is run (a relative
// bin/go would be looked for in the working directory), and a root without
// a go command is reported by the call that needed it.
func TestGoTool_UnusableRoot_Errors(t *testing.T) {
	for _, c := range []struct{ root, list, goroot string }{
		{root: "", list: "root of the Go toolchain is unknown", goroot: "root of the Go toolchain is unknown"},
		{root: t.TempDir(), list: "go list -deps ./x for linux/amd64", goroot: "go env GOROOT"},
	} {
		tool := goTool{root: c.root}
		if _, err := tool.ListDeps("./x", target{"linux", "amd64"}); err == nil || !strings.Contains(err.Error(), c.list) {
			t.Errorf("ListDeps with root %q: %v, want %q", c.root, err, c.list)
		}
		if _, err := tool.GOROOT(); err == nil || !strings.Contains(err.Error(), c.goroot) {
			t.Errorf("GOROOT with root %q: %v, want %q", c.root, err, c.goroot)
		}
	}
}
