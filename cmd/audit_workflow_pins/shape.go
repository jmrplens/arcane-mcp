// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"fmt"

	"go.yaml.in/yaml/v3"
)

// maxAliasDepth bounds alias resolution: an alias inside the node it names
// would otherwise expand without end.
const maxAliasDepth = 32

// resolveAliases replaces every YAML alias under doc with a copy of the
// node it names, so the rules read an aliased value (permissions: *p,
// env: *e) as GitHub Actions does. A finding inherits the line of the
// anchored node. It returns the shape findings of what it cannot resolve: a
// merge key (<<), which the rules would read as a key of its own, and an
// alias nested in itself deeper than maxAliasDepth.
func resolveAliases(file string, doc *yaml.Node) []finding {
	var findings []finding
	var resolve func(n *yaml.Node, depth int) *yaml.Node
	resolve = func(n *yaml.Node, depth int) *yaml.Node {
		if n.Kind == yaml.AliasNode {
			if depth >= maxAliasDepth {
				findings = append(findings, finding{file: file, line: n.Line, rule: ruleShape, msg: fmt.Sprintf(
					"the YAML alias *%s is nested in itself more than %d times, so what it stands for is not judged", n.Value, maxAliasDepth,
				)})
				return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!null", Line: n.Line}
			}
			return resolve(n.Alias, depth+1)
		}
		c := *n
		c.Anchor = ""
		c.Content = make([]*yaml.Node, len(n.Content))
		for i, child := range n.Content {
			if n.Kind == yaml.MappingNode && i%2 == 0 && child.Tag == "!!merge" {
				findings = append(findings, finding{file: file, line: child.Line, rule: ruleShape, msg: "a YAML merge key (<<) is not read by this audit, so the keys it brings are not judged: write them out"})
			}
			c.Content[i] = resolve(child, depth)
		}
		return &c
	}
	*doc = *resolve(doc, 0)
	return findings
}

// auditPermissionShapes requires every permissions block to be a mapping
// (scope: level) or a scalar (read-all, write-all, {}); anything else is
// judged as able to write (writePermission) and reported here.
func auditPermissionShapes(wf *workflowFile) []finding {
	var findings []finding
	check := func(where string, n *yaml.Node) {
		if n == nil || n.Kind == yaml.MappingNode || n.Kind == yaml.ScalarNode {
			return
		}
		findings = append(findings, finding{file: wf.path, line: n.Line, rule: ruleShape, msg: where +
			": permissions must be a mapping (scope: level) or read-all/write-all; this one is judged as able to write"})
	}
	check("workflow", wf.permissions)
	for _, j := range wf.jobs {
		check("job "+j.id, j.permissions)
	}
	return findings
}
