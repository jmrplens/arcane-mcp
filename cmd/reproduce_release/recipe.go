// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"context"
	"debug/macho"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// recipe is the build of .goreleaser.yml the release binaries come from.
type recipe struct {
	ID      string   `yaml:"id"`
	Main    string   `yaml:"main"`
	Binary  string   `yaml:"binary"`
	Env     []string `yaml:"env"`
	Flags   []string `yaml:"flags"`
	Ldflags []string `yaml:"ldflags"`
	Goos    []string `yaml:"goos"`
	Goarch  []string `yaml:"goarch"`
}

// readRecipe reads the one build of a GoReleaser configuration. Keys this
// command does not reproduce (hooks, overrides, other goamd64/goarm64
// levels, a builder other than go) are refused, so a change to the release
// build cannot pass unnoticed.
func readRecipe(path string) (recipe, error) {
	data, err := os.ReadFile(path) //nolint:gosec // the checkout's own configuration
	if err != nil {
		return recipe{}, fmt.Errorf("the GoReleaser configuration: %w", err)
	}
	var cfg struct {
		Builds []map[string]any `yaml:"builds"`
	}
	if parseErr := yaml.Unmarshal(data, &cfg); parseErr != nil {
		return recipe{}, fmt.Errorf("%s: %w", path, parseErr)
	}
	if len(cfg.Builds) != 1 {
		return recipe{}, fmt.Errorf("%s declares %d builds; this command reproduces exactly one", path, len(cfg.Builds))
	}
	known := []string{"id", "main", "binary", "env", "flags", "ldflags", "goos", "goarch", "mod_timestamp"}
	for key := range cfg.Builds[0] {
		if !slices.Contains(known, key) {
			return recipe{}, fmt.Errorf("%s: the build sets %q, which this command does not reproduce: teach cmd/reproduce_release first", path, key)
		}
	}
	raw, err := yaml.Marshal(cfg.Builds[0])
	if err != nil {
		return recipe{}, fmt.Errorf("%s: %w", path, err)
	}
	var rc recipe
	if decodeErr := yaml.Unmarshal(raw, &rc); decodeErr != nil {
		return recipe{}, fmt.Errorf("%s: the build: %w", path, decodeErr)
	}
	if rc.Main == "" || rc.Binary == "" || len(rc.Goos) == 0 || len(rc.Goarch) == 0 {
		return recipe{}, fmt.Errorf("%s: the build needs main, binary, goos and goarch", path)
	}
	return rc, nil
}

// templateField is one GoReleaser template.
var templateField = regexp.MustCompile(`\{\{-?\s*([^}]*?)\s*-?\}\}`)

// renderLdflags renders the ldflags with st; a template other than the
// three fields of stamp is refused.
func (rc recipe) renderLdflags(st stamp) (string, error) {
	values := map[string]string{".Version": st.Version, ".ShortCommit": st.ShortCommit, ".CommitDate": st.CommitDate}
	var bad []string
	rendered := templateField.ReplaceAllStringFunc(strings.Join(rc.Ldflags, " "), func(m string) string {
		field := templateField.FindStringSubmatch(m)[1]
		if v, ok := values[field]; ok {
			return v
		}
		bad = append(bad, m)
		return m
	})
	if len(bad) > 0 {
		return "", fmt.Errorf("the ldflags use %v; this command renders only {{ .Version }}, {{ .ShortCommit }} and {{ .CommitDate }}", bad)
	}
	return rendered, nil
}

// target is one GOOS/GOARCH pair.
type target struct{ goos, goarch string }

// asset is the release asset name of a target's binary, as the binaries
// archive's name_template writes it: <binary>-<os>-<arch>, .exe on Windows.
func (t target) asset(binaryName string) string {
	name := binaryName + "-" + t.goos + "-" + t.goarch
	if t.goos == "windows" {
		name += ".exe"
	}
	return name
}

// targets lists every goos x goarch pair, in the configuration's order.
func (rc recipe) targets() []target {
	var out []target
	for _, goos := range rc.Goos {
		for _, goarch := range rc.Goarch {
			out = append(out, target{goos, goarch})
		}
	}
	return out
}

// goEnv is the environment of one build: the configuration's env, the
// target, and the microarchitecture levels GoReleaser passes (the
// toolchain's defaults).
func (rc recipe) goEnv(t target) []string {
	env := append(os.Environ(), rc.Env...)
	env = append(env, "GOOS="+t.goos, "GOARCH="+t.goarch, "GOFLAGS=")
	switch t.goarch {
	case "amd64":
		env = append(env, "GOAMD64=v1")
	case "arm64":
		env = append(env, "GOARM64=v8.0")
	}
	return env
}

// build compiles one target in src and returns the binary.
func (rc recipe) build(ctx context.Context, src, out string, t target, ldflags string) ([]byte, error) {
	dest, err := filepath.Abs(filepath.Join(out, t.asset(rc.Binary)))
	if err != nil {
		return nil, fmt.Errorf("the output path: %w", err)
	}
	args := append([]string{"build"}, rc.Flags...)
	args = append(args, "-ldflags="+ldflags, "-o", dest, rc.Main)
	cmd := exec.CommandContext(ctx, "go", args...) //nolint:gosec // go build with the recipe of the checkout's own .goreleaser.yml
	cmd.Dir = src
	cmd.Env = rc.goEnv(t)
	if b, buildErr := cmd.CombinedOutput(); buildErr != nil {
		return nil, fmt.Errorf("go build for %s/%s: %w\n%s", t.goos, t.goarch, buildErr, b)
	}
	data, err := os.ReadFile(dest) //nolint:gosec // the binary just built
	if err != nil {
		return nil, fmt.Errorf("the rebuilt %s: %w", t.asset(rc.Binary), err)
	}
	return data, nil
}

// The universal (fat) Mach-O layout GoReleaser writes
// (internal/pipe/universalbinary, after github.com/randall77/makefat): a
// big-endian header of the magic number and the slice count, five 32-bit
// words per slice (cpu type, cpu subtype, offset, size, alignment as a
// power of two), then each slice at the next multiple of 2^14, zeros
// between.
const (
	fatAlignBits = 14
	fatAlignment = 1 << fatAlignBits
)

// fatOrder reads the GOARCH of each slice of a universal binary, in order.
func fatOrder(data []byte) ([]string, error) {
	if len(data) < 8 || binary.BigEndian.Uint32(data) != macho.MagicFat {
		return nil, errors.New("not a universal Mach-O binary")
	}
	n := int(binary.BigEndian.Uint32(data[4:]))
	if n < 1 || n > 4 || len(data) < 8+20*n {
		return nil, fmt.Errorf("a universal header of %d slices", n)
	}
	order := make([]string, 0, n)
	for i := range n {
		cpu := macho.Cpu(binary.BigEndian.Uint32(data[8+20*i:]))
		switch cpu {
		case macho.CpuAmd64:
			order = append(order, "amd64")
		case macho.CpuArm64:
			order = append(order, "arm64")
		default:
			return nil, fmt.Errorf("slice %d is for cpu %v, which no darwin build makes", i, cpu)
		}
	}
	return order, nil
}

// assembleFat joins the darwin binaries into a universal binary with its
// slices in order, as GoReleaser lays it out.
func assembleFat(order []string, thins map[string][]byte) ([]byte, error) {
	out := binary.BigEndian.AppendUint32(nil, macho.MagicFat)
	out = binary.BigEndian.AppendUint32(out, uint32(len(order))) //nolint:gosec // at most four slices (fatOrder)
	offsets := make([]int, len(order))
	offset := fatAlignment
	for i, arch := range order {
		data, ok := thins[arch]
		if !ok {
			return nil, fmt.Errorf("the universal binary holds a darwin/%s slice, which was not rebuilt", arch)
		}
		f, err := macho.NewFile(bytes.NewReader(data))
		if err != nil {
			return nil, fmt.Errorf("the rebuilt darwin/%s binary: %w", arch, err)
		}
		offsets[i] = offset
		for _, word := range []uint32{uint32(f.Cpu), f.SubCpu, uint32(offset), uint32(len(data)), fatAlignBits} { //nolint:gosec // 32-bit words of the format, as GoReleaser writes them
			out = binary.BigEndian.AppendUint32(out, word)
		}
		offset = (offset + len(data) + fatAlignment - 1) / fatAlignment * fatAlignment
	}
	for i, arch := range order {
		out = append(out, make([]byte, offsets[i]-len(out))...)
		out = append(out, thins[arch]...)
	}
	return out, nil
}
