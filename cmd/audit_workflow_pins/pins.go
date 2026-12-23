// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"regexp"
	"strings"

	"go.yaml.in/yaml/v3"
)

var (
	// shaRef is owner/repo[/path]@<40 hex>.
	shaRef = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+(/[^@\s]+)?@[0-9a-f]{40}$`)
	// digestRef is docker://image@sha256:<64 hex>.
	digestRef = regexp.MustCompile(`^docker://[^@\s]+@sha256:[0-9a-f]{64}$`)
	// versionComment names a version: v1, v1.2, v1.2.3 (with an optional
	// suffix), at the start of the comment.
	versionComment = regexp.MustCompile(`^#\s*v\d+(\.\d+){0,2}\S*(\s|$)`)
)

// auditPins applies the pin rule to every `uses` key of a workflow document,
// at any depth, returning the findings and the number of references read.
func auditPins(name string, doc *yaml.Node) (findings []finding, count int) {
	walkUses(doc, func(key, value *yaml.Node) {
		count++
		if reason := checkPin(value); reason != "" {
			findings = append(findings, finding{file: name, line: key.Line, rule: rulePin, msg: "uses: " + value.Value + ": " + reason})
		}
	})
	return findings, count
}

// walkUses calls fn for every `uses` key of a mapping, at any depth.
func walkUses(n *yaml.Node, fn func(key, value *yaml.Node)) {
	if n.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(n.Content); i += 2 {
			if k := n.Content[i]; k.Value == "uses" && k.Kind == yaml.ScalarNode {
				fn(k, n.Content[i+1])
			}
		}
	}
	for _, c := range n.Content {
		walkUses(c, fn)
	}
}

// checkPin returns why a `uses:` value is not pinned, or "" when it is.
func checkPin(value *yaml.Node) string {
	ref := value.Value
	switch {
	case value.Kind != yaml.ScalarNode || ref == "":
		return "not a plain reference"
	case strings.HasPrefix(ref, "./"):
		return ""
	case strings.HasPrefix(ref, "docker://"):
		if digestRef.MatchString(ref) {
			return ""
		}
		return "a container action must be pinned by digest (docker://image@sha256:…)"
	case strings.Contains(ref, "${{"):
		return "an expression cannot be pinned"
	case !shaRef.MatchString(ref):
		return "pin it to a full 40-character commit SHA, with the version in a comment (owner/repo@<sha> # vX.Y.Z)"
	case !versionComment.MatchString(strings.TrimSpace(value.LineComment)):
		return "the SHA needs a version comment on the same line (# vX.Y.Z)"
	}
	return ""
}
