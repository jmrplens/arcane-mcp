// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package release

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// goModVersion is the go directive of go.mod, the one Go version of the
// repository.
func goModVersion(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^go (\d+\.\d+\.\d+)\s*$`).FindSubmatch(b)
	if m == nil {
		t.Fatal("go.mod has no go directive with a full version (go 1.N.P)")
	}
	return string(m[1])
}

var (
	// goLiteral is a Go version written as a toolchain name (go1.27.3).
	goLiteral = regexp.MustCompile(`\bgo(1\.\d+\.\d+)\b`)
	// golangImage is the version tag of a golang base image.
	golangImage = regexp.MustCompile(`\bgolang:(1\.\d+(?:\.\d+)?)`)
)

// workflowGoFindings returns why a workflow pins Go elsewhere than go.mod
// (want): every actions/setup-go step must read go-version-file: go.mod,
// no step may set go-version, and a toolchain name written in the file
// must be want.
func workflowGoFindings(name string, data []byte, want string) ([]string, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("parse %s: %w", name, err)
	}
	var findings []string
	var visit func(n *yaml.Node)
	visit = func(n *yaml.Node) {
		if n.Kind == yaml.MappingNode {
			var uses string
			var with *yaml.Node
			for i := 0; i+1 < len(n.Content); i += 2 {
				switch n.Content[i].Value {
				case "uses":
					uses = n.Content[i+1].Value
				case "with":
					with = n.Content[i+1]
				}
			}
			if strings.HasPrefix(uses, "actions/setup-go@") {
				findings = append(findings, setupGoFindings(name, n.Line, with)...)
			}
		}
		for _, c := range n.Content {
			visit(c)
		}
	}
	visit(&doc)
	for _, m := range goLiteral.FindAllSubmatch(data, -1) {
		if string(m[1]) != want {
			findings = append(findings, fmt.Sprintf("%s: names go%s, but go.mod says %s", name, m[1], want))
		}
	}
	return findings, nil
}

// setupGoFindings checks the with: of one actions/setup-go step.
func setupGoFindings(name string, line int, with *yaml.Node) []string {
	inputs := map[string]string{}
	if with != nil && with.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(with.Content); i += 2 {
			inputs[with.Content[i].Value] = with.Content[i+1].Value
		}
	}
	var findings []string
	if v, ok := inputs["go-version"]; ok {
		findings = append(findings, fmt.Sprintf("%s:%d: setup-go sets go-version %q; read go-version-file: go.mod instead", name, line, v))
	}
	if inputs["go-version-file"] != "go.mod" {
		findings = append(findings, fmt.Sprintf("%s:%d: setup-go must read go-version-file: go.mod", name, line))
	}
	return findings
}

func TestWorkflowGoFindings_Cases(t *testing.T) {
	const want = "1.27.3"
	step := func(with string) string {
		return "jobs:\n  a:\n    steps:\n      - uses: actions/setup-go@b7ad1dad31e06c5925ef5d2fc7ad053ef454303e # v7\n" + with
	}
	cases := []struct {
		name, workflow string
		want           []string // substrings, one per finding
	}{
		{"go.mod", step("        with:\n          go-version-file: go.mod\n"), nil},
		{"a literal version", step("        with:\n          go-version: \"1.27.2\"\n"), []string{`sets go-version "1.27.2"`, "must read go-version-file"}},
		{"an env version", "env:\n  GO_VERSION: \"1.27.3\"\n" + step("        with:\n          go-version: ${{ env.GO_VERSION }}\n"), []string{"sets go-version", "must read go-version-file"}},
		{"another file", step("        with:\n          go-version-file: tools/go.mod\n"), []string{"must read go-version-file"}},
		{"no with", step(""), []string{"must read go-version-file"}},
		{"a stale toolchain name", step("        with:\n          go-version-file: go.mod\n      - run: GOTOOLCHAIN=go1.27.2 make\n"), []string{"names go1.27.2"}},
		{"the right toolchain name", step("        with:\n          go-version-file: go.mod\n      - run: GOTOOLCHAIN=go1.27.3 make\n"), nil},
		{"other actions", "jobs:\n  a:\n    steps:\n      - uses: actions/setup-node@0123 # v4\n        with:\n          node-version: 22\n", nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := workflowGoFindings("w.yml", []byte(c.workflow), want)
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != len(c.want) {
				t.Fatalf("findings %q, want %d", got, len(c.want))
			}
			for i, w := range c.want {
				if !strings.Contains(got[i], w) {
					t.Errorf("finding %q lacks %q", got[i], w)
				}
			}
		})
	}
	if _, err := workflowGoFindings("w.yml", []byte("a: [b"), want); err == nil {
		t.Error("a workflow that is not YAML was accepted")
	}
}

// TestGoVersion_WorkflowsAndImageFollowGoMod: go.mod is the one place the Go
// version is set. Every workflow reads it (actions/setup-go with
// go-version-file: go.mod), and the Dockerfile's golang builder is the same
// version, so a Go security release is one line in go.mod plus the image
// digest.
func TestGoVersion_WorkflowsAndImageFollowGoMod(t *testing.T) {
	want := goModVersion(t)
	files, err := filepath.Glob(filepath.Join(root, ".github", "workflows", "*.y*ml"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no workflows (%v)", err)
	}
	slices.Sort(files)
	for _, f := range files {
		b, readErr := os.ReadFile(f)
		if readErr != nil {
			t.Fatal(readErr)
		}
		findings, parseErr := workflowGoFindings(filepath.Base(f), b, want)
		if parseErr != nil {
			t.Fatal(parseErr)
		}
		for _, finding := range findings {
			t.Error(finding)
		}
	}
	df, err := os.ReadFile(filepath.Join(root, "Dockerfile"))
	if err != nil {
		t.Fatal(err)
	}
	images := golangImage.FindAllSubmatch(df, -1)
	if len(images) == 0 {
		t.Fatal("the Dockerfile has no golang builder image")
	}
	for _, m := range images {
		if string(m[1]) != want {
			t.Errorf("the Dockerfile builds with golang:%s, but go.mod says %s", m[1], want)
		}
	}
}
