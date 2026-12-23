// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"debug/buildinfo"
	"debug/macho"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/gitfixture"
)

const fixtureGoreleaser = `version: 2
project_name: fix
builds:
  - id: fix
    main: .
    binary: fix
    env: [CGO_ENABLED=0]
    flags: [-trimpath]
    ldflags:
      - -s -w
      - -X main.version={{ .Version }}
      - -X main.commit={{ .ShortCommit }}
      - -X main.date={{ .CommitDate }}
    mod_timestamp: "{{ .CommitTimestamp }}"
    goos: [linux, darwin, windows]
    goarch: [amd64, arm64]
`

const fixtureMain = `package main

import "fmt"

var version, commit, date = "dev", "none", "unknown"

func main() { fmt.Println(version, commit, date) }
`

// fixtureTree is a git repository holding a tiny Go program and a
// .goreleaser.yml shaped like the release's, committed at a fixed date.
func fixtureTree(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not on PATH")
	}
	gitfixture.OwnRepository(t)
	dir := t.TempDir()
	files := map[string]string{
		"go.mod":          "module example.com/fix\n\ngo 1.24\n",
		"main.go":         fixtureMain,
		".goreleaser.yml": fixtureGoreleaser,
		".gitignore":      "dist/\n",
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	env := append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t",
		"GIT_COMMITTER_EMAIL=t@example.com", "GIT_AUTHOR_DATE=2026-10-01T10:00:00+02:00", "GIT_COMMITTER_DATE=2026-10-01T10:00:00+02:00")
	for _, args := range [][]string{{"init", "-q"}, {"add", "-A"}, {"commit", "-q", "-m", "fixture"}} {
		cmd := exec.CommandContext(t.Context(), "git", append([]string{"-C", dir}, args...)...)
		cmd.Env = env
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	return dir
}

// publishFixture builds the fixture as a release would, with plain go build
// lines written out here (independently of the command's recipe reading),
// assembles the universal binary with its slices in the order given, and
// writes checksums.txt.
func publishFixture(t *testing.T, src string, order []string) string {
	t.Helper()
	short, err := gitOutput(t.Context(), src, "show", "--format=%h", "--quiet", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	return publishFixtureAs(t, src, order, short)
}

// publishFixtureAs is publishFixture with the abbreviated commit the
// release stamps given.
func publishFixtureAs(t *testing.T, src string, order []string, short string) string {
	t.Helper()
	ldflags := "-s -w -X main.version=1.2.3 -X main.commit=" + short + " -X main.date=2026-10-01T08:00:00Z"
	pub := t.TempDir()
	darwin := map[string][]byte{}
	var sums bytes.Buffer
	for _, goos := range []string{"linux", "darwin", "windows"} {
		for _, goarch := range []string{"amd64", "arm64"} {
			name := "fix-" + goos + "-" + goarch
			if goos == "windows" {
				name += ".exe"
			}
			cmd := exec.CommandContext(t.Context(), "go", "build", "-trimpath", "-ldflags="+ldflags, "-o", filepath.Join(pub, name), ".")
			cmd.Dir = src
			level := map[string]string{"amd64": "GOAMD64=v1", "arm64": "GOARM64=v8.0"}[goarch]
			cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS="+goos, "GOARCH="+goarch, level, "GOFLAGS=")
			if out, buildErr := cmd.CombinedOutput(); buildErr != nil {
				t.Fatalf("go build %s: %v\n%s", name, buildErr, out)
			}
			data, readErr := os.ReadFile(filepath.Join(pub, name))
			if readErr != nil {
				t.Fatal(readErr)
			}
			if goos == "darwin" {
				darwin[goarch] = data
			}
			sum := sha256.Sum256(data)
			fmt.Fprintf(&sums, "%s  %s\n", hex.EncodeToString(sum[:]), name)
		}
	}
	fat, err := assembleFat(order, darwin)
	if err != nil {
		t.Fatal(err)
	}
	if writeErr := os.WriteFile(filepath.Join(pub, "fix-darwin-universal"), fat, 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	sum := sha256.Sum256(fat)
	fmt.Fprintf(&sums, "%s  fix-darwin-universal\n", hex.EncodeToString(sum[:]))
	if writeErr := os.WriteFile(filepath.Join(pub, "checksums.txt"), sums.Bytes(), 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	return pub
}

func run(t *testing.T, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	var out, errOut bytes.Buffer
	code = realMain(context.Background(), args, &out, &errOut)
	return out.String(), errOut.String(), code
}

// TestReproduce_FixtureTree rebuilds a fixture release and finds every
// binary, the universal one assembled in the published slice order; then a
// checksum that differs, an untracked file and a tag of another version are
// each reported.
func TestReproduce_FixtureTree(t *testing.T) {
	if testing.Short() {
		t.Skip("cross-compiles a fixture for six targets")
	}
	src := fixtureTree(t)
	pub := publishFixture(t, src, []string{"arm64", "amd64"})

	out, errOut, code := run(t, "-src", src, "-published", pub, "-tag", "v1.2.3")
	if code != 0 || !strings.Contains(out, "all 7 binaries reproduced byte for byte") || strings.Count(out, "  ok    ") != 7 {
		t.Fatalf("exit %d\n%s%s", code, out, errOut)
	}
	// -out keeps the rebuilt binaries.
	kept := t.TempDir()
	if _, e, c := run(t, "-src", src, "-published", pub, "-tag", "v1.2.3", "-out", kept); c != 0 {
		t.Fatalf("with -out: exit %d\n%s", c, e)
	}
	if entries, readErr := os.ReadDir(kept); readErr != nil || len(entries) != 6 {
		t.Errorf("-out holds %d files (%v), want the six rebuilt binaries", len(entries), readErr)
	}

	if o, _, c := run(t, "-src", src, "-published", pub, "-tag", "v1.2.4"); c != 1 || strings.Count(o, "DIFF") != 7 {
		t.Errorf("another version: exit %d\n%s", c, o)
	}

	checkTamperedChecksum(t, src, pub)

	if writeErr := os.WriteFile(filepath.Join(src, "notes.txt"), []byte("x"), 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	if _, e, c := run(t, "-src", src, "-published", pub, "-tag", "v1.2.3"); c != 1 || !strings.Contains(e, "vcs.modified=true") {
		t.Errorf("an untracked file: exit %d\n%s", c, e)
	}
}

func TestRealMain_Arguments(t *testing.T) {
	gitfixture.OwnRepository(t)
	for _, args := range [][]string{nil, {"-published", "x"}, {"-published", "x", "-tag", "1.2.3"}, {"-tag", "v1.2.3"}, {"-published", "x", "-tag", "v1.2.3", "extra"}, {"-nope"}} {
		if _, _, code := run(t, args...); code != 2 {
			t.Errorf("%q: exit %d, want 2", args, code)
		}
	}
	if _, _, code := run(t, "-h"); code != 0 {
		t.Errorf("-h: exit %d", code)
	}
	if _, errOut, code := run(t, "-src", t.TempDir(), "-published", t.TempDir(), "-tag", "v1.2.3"); code != 1 || !strings.Contains(errOut, "git status") {
		t.Errorf("a source that is not a git checkout: exit %d\n%s", code, errOut)
	}
}

func TestReadRecipe_RefusesWhatItCannotReproduce(t *testing.T) {
	for _, c := range []struct {
		name, config, want string
	}{
		{"two builds", "builds:\n  - id: a\n  - id: b\n", "declares 2 builds"},
		{"hooks", "builds:\n  - id: a\n    main: .\n    binary: a\n    goos: [linux]\n    goarch: [amd64]\n    hooks: {pre: x}\n", `sets "hooks"`},
		{"overrides", "builds:\n  - id: a\n    main: .\n    binary: a\n    goos: [linux]\n    goarch: [amd64]\n    goamd64: [v3]\n", `sets "goamd64"`},
		{"no targets", "builds:\n  - id: a\n    main: .\n    binary: a\n", "needs main, binary, goos and goarch"},
		{"not YAML", "builds: [", "yaml"},
	} {
		path := filepath.Join(t.TempDir(), ".goreleaser.yml")
		if err := os.WriteFile(path, []byte(c.config), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, readErr := readRecipe(path); readErr == nil || !strings.Contains(readErr.Error(), c.want) {
			t.Errorf("%s: %v, want %q", c.name, readErr, c.want)
		}
	}
	if _, err := readRecipe(filepath.Join(t.TempDir(), "missing.yml")); err == nil {
		t.Error("a missing configuration was read")
	}
}

func TestRenderLdflags_OnlyTheStampFields(t *testing.T) {
	rc := recipe{Ldflags: []string{"-s -w", "-X a.V={{ .Version }}", "-X a.C={{.ShortCommit}}", "-X a.D={{ .CommitDate }}"}}
	got, err := rc.renderLdflags(stamp{"1.2.3", "abc1234", "2026-10-01T08:00:00Z"})
	if err != nil || got != "-s -w -X a.V=1.2.3 -X a.C=abc1234 -X a.D=2026-10-01T08:00:00Z" {
		t.Errorf("rendered %q, %v", got, err)
	}
	rc.Ldflags = append(rc.Ldflags, "-X a.T={{ .Date }}")
	if _, renderErr := rc.renderLdflags(stamp{}); renderErr == nil || !strings.Contains(renderErr.Error(), ".Date") {
		t.Errorf("an unknown field: %v", renderErr)
	}
}

// The release's own configuration is one this command reproduces, with the
// asset names the binaries archive's name_template writes.
func TestReleaseConfiguration_IsReproducible(t *testing.T) {
	rc, err := readRecipe(filepath.Join("..", "..", ".goreleaser.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if _, renderErr := rc.renderLdflags(stamp{"0.1.0", "abc1234", "2026-11-01T00:00:00Z"}); renderErr != nil {
		t.Fatal(renderErr)
	}
	var names []string
	for _, tg := range rc.targets() {
		names = append(names, tg.asset(rc.Binary))
	}
	want := "arcane-mcp-linux-amd64 arcane-mcp-linux-arm64 arcane-mcp-darwin-amd64 arcane-mcp-darwin-arm64 arcane-mcp-windows-amd64.exe arcane-mcp-windows-arm64.exe"
	if strings.Join(names, " ") != want {
		t.Errorf("asset names %v", names)
	}
	cfg, err := os.ReadFile(filepath.Join("..", "..", ".goreleaser.yml"))
	if err != nil {
		t.Fatal(err)
	}
	// asset() follows this template; a change to it must change asset() too.
	if !strings.Contains(string(cfg), `{{ .Binary }}-{{ .Os }}-{{ if eq .Arch "all" }}universal{{ else }}{{ .Arch }}{{ end }}`) {
		t.Error("the binaries archive's name_template changed: update target.asset and the universal name")
	}
}

func TestFat_OrderAndRefusals(t *testing.T) {
	header := func(words ...uint32) []byte {
		var b []byte
		for _, w := range words {
			b = binary.BigEndian.AppendUint32(b, w)
		}
		return b
	}
	for _, c := range []struct {
		name string
		data []byte
	}{
		{"no slice", header(macho.MagicFat, 0)},
		{"five slices", header(macho.MagicFat, 5)},
		{"truncated", header(macho.MagicFat, 2, uint32(macho.CpuAmd64))},
		{"another cpu", header(macho.MagicFat, 1, uint32(macho.Cpu386), 0, 0, 0, 0)},
	} {
		if _, err := fatOrder(c.data); err == nil {
			t.Errorf("%s: read", c.name)
		}
	}
	if order, err := fatOrder(header(macho.MagicFat, 2, uint32(macho.CpuArm64), 0, 0, 0, 0, uint32(macho.CpuAmd64), 0, 0, 0, 0)); err != nil || strings.Join(order, ",") != "arm64,amd64" {
		t.Errorf("order %v, %v", order, err)
	}
	if _, err := fatOrder([]byte("not a fat binary")); err == nil {
		t.Error("read a fat header from text")
	}
	if _, err := assembleFat([]string{"amd64"}, map[string][]byte{}); err == nil || !strings.Contains(err.Error(), "darwin/amd64") {
		t.Errorf("a missing slice: %v", err)
	}
	if _, err := assembleFat([]string{"amd64"}, map[string][]byte{"amd64": []byte("not mach-o")}); err == nil {
		t.Error("assembled a non-Mach-O slice")
	}
}

// commitAll commits every change of dir, so the tree is clean again.
func commitAll(t *testing.T, dir string) {
	t.Helper()
	env := append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
	for _, args := range [][]string{{"add", "-A"}, {"commit", "-q", "-m", "change"}} {
		cmd := exec.CommandContext(t.Context(), "git", append([]string{"-C", dir}, args...)...)
		cmd.Env = env
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
}

// TestReproduce_FailuresAreReported: each step that cannot go on stops the
// run with a message, not a comparison.
func TestReproduce_FailuresAreReported(t *testing.T) {
	if testing.Short() {
		t.Skip("cross-compiles a fixture")
	}
	src := fixtureTree(t)
	pub := publishFixture(t, src, []string{"amd64", "arm64"})
	edit := func(t *testing.T, name, body string) string {
		t.Helper()
		dir := fixtureTree(t)
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		commitAll(t, dir)
		return dir
	}
	emptyPub := t.TempDir()
	notFat := t.TempDir()
	sumsData, err := os.ReadFile(filepath.Join(pub, "checksums.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if writeErr := os.WriteFile(filepath.Join(notFat, "checksums.txt"), sumsData, 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	if writeErr := os.WriteFile(filepath.Join(notFat, "fix-darwin-universal"), []byte("thin"), 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	badSums := t.TempDir()
	if writeErr := os.WriteFile(filepath.Join(badSums, "checksums.txt"), []byte("not a line\n"), 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	noUniversal := t.TempDir()
	if writeErr := os.WriteFile(filepath.Join(noUniversal, "checksums.txt"), sumsData, 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	for _, c := range []struct {
		name, src, pub, want string
	}{
		{"no configuration", edit(t, ".goreleaser.yml", ""), pub, "declares 0 builds"},
		{"unknown template", edit(t, ".goreleaser.yml", strings.Replace(fixtureGoreleaser, "{{ .Version }}", "{{ .Tag }}", 1)), pub, ".Tag"},
		{"a build that fails", edit(t, "main.go", "package main\n\nfunc main() { undefined() }\n"), pub, "go build for linux/amd64"},
		{"no checksums", src, emptyPub, "the published checksums"},
		{"malformed checksums", src, badSums, "not '<sha256>  <asset name>'"},
		{"no universal binary", src, noUniversal, "the published universal binary"},
		{"universal not fat", src, notFat, "not a universal Mach-O binary"},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, errOut, code := run(t, "-src", c.src, "-published", c.pub, "-tag", "v1.2.3", "-out", t.TempDir())
			if code != 1 || !strings.Contains(errOut, c.want) {
				t.Errorf("exit %d, want 1 and %q:\n%s", code, c.want, errOut)
			}
		})
	}
}

func TestSameToolchain(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a fixture")
	}
	src := fixtureTree(t)
	out := filepath.Join(t.TempDir(), "fix")
	cmd := exec.CommandContext(t.Context(), "go", "build", "-o", out, ".")
	cmd.Dir = src
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, b)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	info, err := buildinfo.Read(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	// The same binary with another Go version recorded, the same length.
	other := []byte(info.GoVersion)
	other[len(other)-1] ^= 1
	patched := bytes.ReplaceAll(data, []byte(info.GoVersion), other)
	dir := t.TempDir()
	write := func(name string, b []byte) string {
		p := filepath.Join(dir, name)
		if writeErr := os.WriteFile(p, b, 0o600); writeErr != nil {
			t.Fatal(writeErr)
		}
		return p
	}
	if e := sameToolchain(data, write("same", data), "same"); e != nil {
		t.Errorf("the same toolchain: %v", e)
	}
	if e := sameToolchain(data, write("other", patched), "other"); e == nil || !strings.Contains(e.Error(), "was built with "+string(other)) {
		t.Errorf("another toolchain: %v", e)
	}
	if e := sameToolchain(data, filepath.Join(dir, "missing"), "missing"); e != nil {
		t.Errorf("a missing published file is left to the comparison: %v", e)
	}
	if e := sameToolchain([]byte("text"), write("text", []byte("text")), "text"); e != nil {
		t.Errorf("a file that is not a Go binary is left to the comparison: %v", e)
	}
}

func TestReport_AndCompare(t *testing.T) {
	if (report{}).ok() {
		t.Error("a report with no outcome passed")
	}
	o := compare(map[string]string{}, "x", []byte("x"))
	if o.want != "(not in checksums.txt)" {
		t.Errorf("an asset checksums.txt does not name: %+v", o)
	}
	r := report{header: "h", outcomes: []outcome{o}}
	if r.ok() || !strings.Contains(r.String(), "DIFF  x: rebuilt") {
		t.Errorf("report %q", r.String())
	}
}

func TestReadRecipe_MissingFields(t *testing.T) {
	for _, body := range []string{
		"builds:\n  - id: a\n    binary: a\n    goos: [linux]\n    goarch: [amd64]\n",
		"builds:\n  - id: a\n    main: .\n    goos: [linux]\n    goarch: [amd64]\n",
		"builds:\n  - id: a\n    main: .\n    binary: a\n    goarch: [amd64]\n",
		"builds:\n  - id: a\n    main: .\n    binary: a\n    goos: [linux]\n",
		"builds:\n  - id: a\n    main: [not, a, string]\n    binary: a\n    goos: [linux]\n    goarch: [amd64]\n",
	} {
		path := filepath.Join(t.TempDir(), ".goreleaser.yml")
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := readRecipe(path); err == nil {
			t.Errorf("%q was read", body)
		}
	}
	if (recipe{}).goEnv(target{"linux", "riscv64"}) == nil {
		t.Error("no environment for a target without a level")
	}
}

// TestAssembleFat_Layout holds the universal binary to the layout GoReleaser
// writes, independently of assembleFat: the header words, each slice at the
// next multiple of 2^14 (a slice whose end falls exactly on one included),
// zeros between. The slices are the fixture's darwin builds, the first padded
// with zeros (still a valid Mach-O header) to end on a 2^14 boundary.
func TestAssembleFat_Layout(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a fixture")
	}
	src := fixtureTree(t)
	slices := map[string][]byte{}
	for _, arch := range []string{"amd64", "arm64"} {
		out := filepath.Join(t.TempDir(), "fix")
		cmd := exec.CommandContext(t.Context(), "go", "build", "-o", out, ".")
		cmd.Dir = src
		cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=darwin", "GOARCH="+arch, "GOFLAGS=")
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, b)
		}
		data, err := os.ReadFile(out)
		if err != nil {
			t.Fatal(err)
		}
		slices[arch] = data
	}
	// 2^14 + len(arm64) a multiple of 2^14: the next slice starts right there.
	arm := slices["arm64"]
	slices["arm64"] = append(arm, make([]byte, (fatAlignment-len(arm)%fatAlignment)%fatAlignment)...)
	fat, err := assembleFat([]string{"arm64", "amd64"}, slices)
	if err != nil {
		t.Fatal(err)
	}
	word := func(i int) uint32 { return binary.BigEndian.Uint32(fat[4*i:]) }
	first, second := 1<<14, 1<<14+len(slices["arm64"])
	want := []uint32{
		macho.MagicFat, 2,
		uint32(macho.CpuArm64), 0, uint32(first), uint32(len(slices["arm64"])), 14,
		uint32(macho.CpuAmd64), 3, uint32(second), uint32(len(slices["amd64"])), 14,
	}
	for i, w := range want {
		if i == 3 || i == 8 {
			continue // subtypes: whatever the toolchain writes, checked below
		}
		if word(i) != w {
			t.Errorf("header word %d = %d, want %d", i, word(i), w)
		}
	}
	for i, arch := range []string{"arm64", "amd64"} {
		f, parseErr := macho.NewFile(bytes.NewReader(slices[arch]))
		if parseErr != nil {
			t.Fatal(parseErr)
		}
		if word(3+5*i) != f.SubCpu {
			t.Errorf("slice %d subtype %d, the binary says %d", i, word(3+5*i), f.SubCpu)
		}
	}
	if !bytes.Equal(fat[first:first+len(slices["arm64"])], slices["arm64"]) || !bytes.Equal(fat[second:], slices["amd64"]) {
		t.Error("a slice is not where the header says")
	}
	if !bytes.Equal(fat[48:first], make([]byte, first-48)) {
		t.Error("the gap after the header is not zeros")
	}
}

func TestFatOrder_Bounds(t *testing.T) {
	header := func(n uint32, cpus ...macho.Cpu) []byte {
		b := binary.BigEndian.AppendUint32(nil, macho.MagicFat)
		b = binary.BigEndian.AppendUint32(b, n)
		for _, c := range cpus {
			for _, w := range []uint32{uint32(c), 0, 0, 0, 0} {
				b = binary.BigEndian.AppendUint32(b, w)
			}
		}
		return b
	}
	if order, err := fatOrder(header(1, macho.CpuAmd64)); err != nil || len(order) != 1 {
		t.Errorf("one slice, exactly as long as its header: %v %v", order, err)
	}
	if order, err := fatOrder(header(4, macho.CpuAmd64, macho.CpuArm64, macho.CpuAmd64, macho.CpuArm64)); err != nil || len(order) != 4 {
		t.Errorf("four slices: %v %v", order, err)
	}
	// Two slices announced, one and a word written: 32 bytes, short of 48.
	partial := append(header(2, macho.CpuAmd64), binary.BigEndian.AppendUint32(nil, uint32(macho.CpuArm64))...)
	if _, err := fatOrder(partial); err == nil || !strings.Contains(err.Error(), "a universal header of 2 slices") {
		t.Errorf("a header shorter than its slices: %v", err)
	}
	if _, err := fatOrder(header(0)); err == nil || !strings.Contains(err.Error(), "a universal header of 0 slices") {
		t.Errorf("no slice: %v", err)
	}
	for _, short := range [][]byte{nil, {0xca, 0xfe, 0xba}, {0xca, 0xfe, 0xba, 0xbe}} {
		if _, err := fatOrder(short); err == nil || !strings.Contains(err.Error(), "not a universal Mach-O binary") {
			t.Errorf("%x: %v", short, err)
		}
	}
	if err := sameToolchain([]byte("text"), os.Args[0], "the test binary"); err != nil {
		t.Errorf("a rebuilt file that is not a Go binary is left to the comparison: %v", err)
	}
	if _, err := readChecksums(writeTemp(t, strings.Repeat("a", 64)+"  ok\nbad\n")); err == nil || !strings.Contains(err.Error(), "checksums.txt:2:") {
		t.Errorf("the line of a malformed entry: %v", err)
	}
}

func writeTemp(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "checksums.txt")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// checkTamperedChecksum names another digest for one binary: that one, and
// only that one, differs.
func checkTamperedChecksum(t *testing.T, src, pub string) {
	t.Helper()
	sums := filepath.Join(pub, "checksums.txt")
	original, err := os.ReadFile(sums)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(original), "\n")
	for i, l := range lines {
		if strings.HasSuffix(l, "  fix-linux-arm64") {
			lines[i] = strings.Repeat("0", 64) + "  fix-linux-arm64"
		}
	}
	if writeErr := os.WriteFile(sums, []byte(strings.Join(lines, "\n")), 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	if o, _, c := run(t, "-src", src, "-published", pub, "-tag", "v1.2.3"); c != 1 || !strings.Contains(o, "DIFF  fix-linux-arm64") || strings.Count(o, "DIFF") != 1 {
		t.Errorf("a checksum that differs: exit %d\n%s", c, o)
	}
	if writeErr := os.WriteFile(sums, original, 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
}

// TestReproduce_AbbreviationFromTheRelease: the clone that built a release
// may have abbreviated the commit to more characters than this clone's %h
// (git adds one at every quadrupling of the object count); the length is
// found from the release. A stamp shorter than git ever writes, or of
// another commit, reproduces nothing.
func TestReproduce_AbbreviationFromTheRelease(t *testing.T) {
	if testing.Short() {
		t.Skip("cross-compiles a fixture for six targets")
	}
	src := fixtureTree(t)
	full, err := gitOutput(t.Context(), src, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []int{9, maxShort} {
		pub := publishFixtureAs(t, src, []string{"amd64", "arm64"}, full[:n])
		out, errOut, code := run(t, "-src", src, "-published", pub, "-tag", "v1.2.3")
		if code != 0 || !strings.Contains(out, "rebuilt v1.2.3 ("+full[:n]+",") || !strings.Contains(out, "all 7 binaries reproduced") {
			t.Errorf("a %d-character stamp: exit %d\n%s%s", n, code, out, errOut)
		}
	}
	for name, stamped := range map[string]string{"six characters": full[:6], "another commit": "deadbeef0"} {
		pub := publishFixtureAs(t, src, []string{"amd64", "arm64"}, stamped)
		out, _, code := run(t, "-src", src, "-published", pub, "-tag", "v1.2.3")
		if code != 1 || !strings.Contains(out, "no abbreviation of "+full+" from 7 to 16 characters reproduces fix-linux-amd64") || strings.Count(out, "DIFF") != 7 {
			t.Errorf("%s: exit %d\n%s", name, code, out)
		}
	}
	if _, _, abbrErr := (recipe{}).abbreviate(t.Context(), src, t.TempDir(), target{"linux", "amd64"}, "not-a-commit", &stamp{}, nil); abbrErr == nil {
		t.Error("abbreviated something that is not a commit id")
	}
}

// A configuration that stamps no abbreviated commit is tried once: another
// length cannot change its bytes.
func TestReproduce_NoCommitStamp_TriedOnce(t *testing.T) {
	if testing.Short() {
		t.Skip("cross-compiles a fixture for six targets")
	}
	src := fixtureTree(t)
	pub := publishFixture(t, src, []string{"amd64", "arm64"})
	if err := os.WriteFile(filepath.Join(src, ".goreleaser.yml"), []byte(strings.Replace(fixtureGoreleaser, "      - -X main.commit={{ .ShortCommit }}\n", "", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	commitAll(t, src)
	out := t.TempDir()
	stdout, errOut, code := run(t, "-src", src, "-published", pub, "-tag", "v1.2.3", "-out", out)
	if code != 1 || !strings.Contains(stdout, "no abbreviation of") {
		t.Errorf("exit %d\n%s%s", code, stdout, errOut)
	}
}

// A source directory git does not know has no commit to stamp.
func TestCommitStamp_NotARepository(t *testing.T) {
	_, _, err := commitStamp(t.Context(), t.TempDir(), "v1.2.3")
	if err == nil || !strings.Contains(err.Error(), "git rev-parse HEAD") {
		t.Fatalf("commitStamp outside a repository = %v", err)
	}
}
