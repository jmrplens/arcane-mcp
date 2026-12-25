// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// workflowFile is one parsed workflow: what the job rules read, with the
// line of everything a finding points at.
type workflowFile struct {
	path        string
	permissions *yaml.Node // nil when the workflow sets none
	cacheMode   *yaml.Node // cache-mode:, nil when the workflow sets none
	on          *yaml.Node // the triggers; nil when the workflow sets none
	env         map[string]scalar
	jobs        []*job
}

// job is one entry of a workflow's jobs mapping.
type job struct {
	id          string
	line        int
	node        *yaml.Node
	permissions *yaml.Node // nil when the job sets none
	env         map[string]scalar
	uses        string // a reusable workflow call, which has no steps
	cond        scalar // if:, "" when the job sets none
	workdir     string // defaults.run.working-directory
	steps       []*step
}

// step is one entry of a job's steps.
type step struct {
	line    int
	uses    string
	with    map[string]scalar
	run     string
	runLine int    // the line of the script's first line
	cond    scalar // if:, "" when the step sets none
	env     map[string]scalar
	workdir string
}

// scalar is a mapping value and the line it sits on.
type scalar struct {
	value string
	line  int
}

// workflowFromNode reads the job structure of a parsed workflow document
// whose aliases are resolved.
func workflowFromNode(path string, doc *yaml.Node) *workflowFile {
	wf := &workflowFile{path: path}
	if len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return wf
	}
	root := doc.Content[0]
	wf.permissions = mapGet(root, "permissions")
	wf.cacheMode = mapGet(root, "cache-mode")
	wf.on = mapGet(root, "on")
	wf.env = scalarMap(mapGet(root, "env"))
	jobs := mapGet(root, "jobs")
	if jobs == nil || jobs.Kind != yaml.MappingNode {
		return wf
	}
	for i := 0; i+1 < len(jobs.Content); i += 2 {
		wf.jobs = append(wf.jobs, parseJob(jobs.Content[i], jobs.Content[i+1]))
	}
	return wf
}

// parseJob reads one job.
func parseJob(key, n *yaml.Node) *job {
	j := &job{id: key.Value, line: key.Line, node: n}
	if n.Kind != yaml.MappingNode {
		return j
	}
	j.permissions = mapGet(n, "permissions")
	j.env = scalarMap(mapGet(n, "env"))
	if u := mapGet(n, "uses"); u != nil {
		j.uses = u.Value
	}
	j.cond = scalarAt(mapGet(n, "if"))
	j.workdir = scalarValue(mapGet(mapGet(mapGet(n, "defaults"), "run"), "working-directory"))
	if steps := mapGet(n, "steps"); steps != nil && steps.Kind == yaml.SequenceNode {
		for _, s := range steps.Content {
			j.steps = append(j.steps, parseStep(s))
		}
	}
	return j
}

// parseStep reads one step.
func parseStep(n *yaml.Node) *step {
	s := &step{line: n.Line}
	if n.Kind != yaml.MappingNode {
		return s
	}
	s.uses = scalarValue(mapGet(n, "uses"))
	s.cond = scalarAt(mapGet(n, "if"))
	if r := mapGet(n, "run"); r != nil {
		s.run, s.runLine = r.Value, r.Line
		if r.Style&(yaml.LiteralStyle|yaml.FoldedStyle) != 0 {
			s.runLine++ // a block scalar starts on the line after its indicator
		}
	}
	s.env = scalarMap(mapGet(n, "env"))
	s.workdir = scalarValue(mapGet(n, "working-directory"))
	s.with = scalarMap(mapGet(n, "with"))
	return s
}

// action is the owner/repo a step's uses: names, without its subpath and
// ref ("" for a local or container action).
func (s *step) action() string {
	ref, _, _ := strings.Cut(s.uses, "@")
	if strings.HasPrefix(ref, "./") || strings.HasPrefix(ref, "docker://") {
		return ""
	}
	parts := strings.SplitN(ref, "/", 3)
	if len(parts) < 2 {
		return ref
	}
	return parts[0] + "/" + parts[1]
}

// mapGet returns the value of key in mapping n, or nil.
func mapGet(n *yaml.Node, key string) *yaml.Node {
	if n == nil || n.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return n.Content[i+1]
		}
	}
	return nil
}

// scalarValue is the text of a scalar node, or "".
func scalarValue(n *yaml.Node) string {
	if n == nil || n.Kind != yaml.ScalarNode {
		return ""
	}
	return n.Value
}

// scalarAt is the text of a scalar node and its line, or the zero scalar.
func scalarAt(n *yaml.Node) scalar {
	if n == nil || n.Kind != yaml.ScalarNode {
		return scalar{}
	}
	return scalar{value: n.Value, line: n.Line}
}

// scalarMap reads a mapping of scalars (an env block).
func scalarMap(n *yaml.Node) map[string]scalar {
	m := map[string]scalar{}
	if n == nil || n.Kind != yaml.MappingNode {
		return m
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		m[n.Content[i].Value] = scalar{value: n.Content[i+1].Value, line: n.Content[i].Line}
	}
	return m
}

// scalars returns every scalar under n, at any depth.
func scalars(n *yaml.Node) []*yaml.Node {
	if n == nil {
		return nil
	}
	if n.Kind == yaml.ScalarNode {
		return []*yaml.Node{n}
	}
	var out []*yaml.Node
	for _, c := range n.Content {
		out = append(out, scalars(c)...)
	}
	return out
}

// sortedKeys returns the keys of m in order.
func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
