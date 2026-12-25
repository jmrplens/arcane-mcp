// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"fmt"
	"regexp"
	"strings"

	"go.yaml.in/yaml/v3"
)

// ghaCache is a BuildKit cache backed by the Actions cache, in a
// cache-from or cache-to value (type=gha).
var ghaCache = regexp.MustCompile(`\btype=gha\b`)

// imageDigest is an image reference pinned by the sha256 digest of its
// manifest (name[:tag]@sha256:<64 hex>), with an optional docker:// scheme.
var imageDigest = regexp.MustCompile(`^(?:docker://)?[^@\s]+@sha256:[0-9a-f]{64}$`)

// containerActions are actions that run a container image the SHA pin of
// the action does not fix, so a credentialed job may not use them, except
// where policy.taggedImages declares one (tagged_images.go).
var containerActions = map[string]string{
	"ossf/scorecard-action":       "its action.yaml runs docker://ghcr.io/ossf/scorecard-action at its release tag, a registry tag ossf can move",
	"pypa/gh-action-pypi-publish": "its composite step writes a container action whose image is docker://ghcr.io/pypa/gh-action-pypi-publish:<ref>, a registry tag pypa can move: upload with steps of our own (scripts/upload-pypi.sh)",
	"hadolint/hadolint-action":    "a Docker action built from its Dockerfile, whose base image is a tag",
}

// imageInput is an action input that names a container image the action
// starts, with what an unset input means.
type imageInput struct {
	input string
	// unset says what the action runs when the input is not given, or ""
	// when nothing then runs (the input is optional).
	unset string
	// skip reports whether the step runs no image through this input.
	skip func(with map[string]scalar) bool
}

// imageInputs are the actions this repository uses that start an image.
var imageInputs = map[string]imageInput{
	"docker/setup-qemu-action": {
		input: "image",
		unset: "docker.io/tonistiigi/binfmt:latest, run --privileged",
	},
	"docker/setup-buildx-action": {
		input: "driver-opts",
		unset: "moby/buildkit:buildx-stable-1 as the docker-container builder",
		skip: func(with map[string]scalar) bool {
			d := with["driver"].value
			return d == "docker" || d == "remote" || d == "kubernetes"
		},
	},
}

// cacheInputs are inputs that restore what an earlier run saved into the
// job (an Actions cache any workflow run of the repository can write), with
// the value that turns it off. absent lists inputs that turn a cache on
// whatever their value.
var cacheInputs = map[string]struct {
	off    map[string]string
	absent []string
}{
	"actions/setup-go":           {off: map[string]string{"cache": "false"}},
	"actions/setup-node":         {off: map[string]string{"package-manager-cache": "false"}, absent: []string{"cache"}},
	"actions/setup-python":       {absent: []string{"cache"}},
	"docker/setup-qemu-action":   {off: map[string]string{"cache-image": "false"}},
	"docker/setup-buildx-action": {off: map[string]string{"cache-binary": "false"}},
}

// auditCredentialedSteps applies the image and cache rules, and reads the
// GoReleaser configuration, of one credentialed job.
func (a codeAuditor) auditCredentialedSteps(wf *workflowFile, j *job, ctx string) []finding {
	findings := jobImages(wf, j, ctx)
	for _, s := range j.steps {
		act := s.action()
		where := fmt.Sprintf("%s: %s", ctx, act)
		if why, ok := containerActions[act]; ok {
			findings = append(findings, a.containerAction(wf, j, s, where, why)...)
		}
		if in, ok := imageInputs[act]; ok && (in.skip == nil || !in.skip(s.with)) {
			findings = append(findings, stepImage(wf.path, s, in, where)...)
		}
		findings = append(findings, stepCaches(wf.path, s, act, where)...)
		findings = append(findings, namedCaches(wf.path, s, act, where)...)
		if act == "goreleaser/goreleaser-action" {
			findings = append(findings, a.goreleaserCommands(wf.path, s, ctx)...)
		}
	}
	return findings
}

// namedCaches applies the cache rule to a step of a credentialed job that
// asks for the Actions cache by name: actions/cache itself, or any action
// given an input of type=gha.
func namedCaches(file string, s *step, act, where string) []finding {
	var findings []finding
	if act == "actions/cache" {
		findings = append(findings, finding{file: file, line: s.line, rule: ruleCache, msg: where +
			": the Actions cache can be written by any run of the repository, so a job that holds a credential restores and saves nothing there"})
	}
	for _, input := range sortedKeys(s.with) {
		if v := s.with[input]; ghaCache.MatchString(v.value) {
			findings = append(findings, finding{file: file, line: v.line, rule: ruleCache, msg: fmt.Sprintf(
				"%s: %s uses the Actions cache (type=gha), which any run of the repository can write: remove it", where, input,
			)})
		}
	}
	return findings
}

// stepCaches applies the cache rule to one step of a credentialed job whose
// action uses the cache unless, or when, an input says so (cacheInputs).
func stepCaches(file string, s *step, act, where string) []finding {
	c, ok := cacheInputs[act]
	if !ok {
		return nil
	}
	var findings []finding
	for _, input := range sortedKeys(c.off) {
		if v, set := s.with[input]; !set || v.value != c.off[input] {
			findings = append(findings, finding{file: file, line: s.line, rule: ruleCache, msg: fmt.Sprintf(
				"%s: set %s: %s, or the job restores what another run saved into the Actions cache", where, input, c.off[input],
			)})
		}
	}
	for _, input := range c.absent {
		if v, set := s.with[input]; set {
			findings = append(findings, finding{file: file, line: v.line, rule: ruleCache, msg: fmt.Sprintf(
				"%s: %s turns on the Actions cache, which another run can write: remove it", where, input,
			)})
		}
	}
	return findings
}

// stepImage requires the image input of an image-starting action to name a
// digest.
func stepImage(file string, s *step, in imageInput, where string) []finding {
	v, set := s.with[in.input]
	if !set {
		return []finding{{file: file, line: s.line, rule: ruleImage, msg: fmt.Sprintf(
			"%s: without %s it runs %s, a tag: name the image by digest", where, in.input, in.unset,
		)}}
	}
	image := v.value
	if in.input == "driver-opts" {
		image = ""
		for line := range strings.SplitSeq(v.value, "\n") {
			if rest, ok := strings.CutPrefix(strings.TrimSpace(line), "image="); ok {
				image = rest
			}
		}
		if image == "" {
			return []finding{{file: file, line: v.line, rule: ruleImage, msg: fmt.Sprintf(
				"%s: driver-opts names no image=, so it runs %s, a tag: add image=<name>@sha256:<digest>", where, in.unset,
			)}}
		}
	}
	if !imageDigest.MatchString(image) {
		return []finding{{file: file, line: v.line, rule: ruleImage, msg: fmt.Sprintf(
			"%s: %s %q is not pinned by digest (name:tag@sha256:<digest>)", where, in.input, image,
		)}}
	}
	return nil
}

// jobImages requires the job's container and service images to name a
// digest: the runner pulls them before any step.
func jobImages(wf *workflowFile, j *job, ctx string) []finding {
	var findings []finding
	check := func(what string, n *yaml.Node) {
		if n == nil {
			return
		}
		if n.Kind == yaml.MappingNode {
			n = mapGet(n, "image")
		}
		if n == nil || n.Kind != yaml.ScalarNode || imageDigest.MatchString(n.Value) {
			return
		}
		findings = append(findings, finding{file: wf.path, line: n.Line, rule: ruleImage, msg: fmt.Sprintf(
			"%s: %s image %q is not pinned by digest (name:tag@sha256:<digest>)", ctx, what, n.Value,
		)})
	}
	check("container", mapGet(j.node, "container"))
	if services := mapGet(j.node, "services"); services != nil && services.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(services.Content); i += 2 {
			check("service "+services.Content[i].Value, services.Content[i+1])
		}
	}
	return findings
}

// goreleaserConfigs are the file names GoReleaser looks for, in its order.
var goreleaserConfigs = []string{".goreleaser.yml", ".goreleaser.yaml", "goreleaser.yml", "goreleaser.yaml"}

// goreleaserCommands reads the GoReleaser configuration a credentialed step
// runs and applies runTimeCode (and the script and make rules) to every
// command it starts: hooks, signs, sboms and publishers.
func (a codeAuditor) goreleaserCommands(file string, s *step, ctx string) []finding {
	dir := s.with["workdir"].value
	if dir == "" {
		dir = "."
	}
	name, explicit := goreleaserConfigArg(s.with["args"].value)
	var data []byte
	var rel string
	var err error
	if explicit {
		rel = joinRel(dir, name)
		data, err = a.read(rel)
	} else {
		for _, n := range goreleaserConfigs {
			rel = joinRel(dir, n)
			if data, err = a.read(rel); err == nil {
				break
			}
		}
	}
	fail := func(why string) []finding {
		return []finding{{file: file, line: s.line, rule: ruleRunTimeCode, msg: fmt.Sprintf(
			"%s: runs GoReleaser, whose configuration %s, so its hooks cannot be judged", ctx, why,
		)}}
	}
	if err != nil {
		return fail(fmt.Sprintf("cannot be read (%v)", err))
	}
	var cfg yaml.Node
	if parseErr := yaml.Unmarshal(data, &cfg); parseErr != nil {
		return fail(fmt.Sprintf("%s cannot be parsed (%v)", rel, parseErr))
	}
	reached := fmt.Sprintf("%s (GoReleaser, reached from %s:%d)", ctx, file, s.line)
	var findings []finding
	seen := map[string]bool{}
	for _, c := range goreleaserCommandLines(&cfg) {
		findings = append(findings, matchCode(rel, c.line, c.text, reached)...)
		findings = append(findings, a.followScripts(c.text, dir, rel, c.line, ctx, seen)...)
	}
	return findings
}

// goreleaserConfigArg reads --config/-f from GoReleaser's args.
func goreleaserConfigArg(args string) (string, bool) {
	ws := strings.Fields(args)
	for i, w := range ws {
		switch {
		case (w == "--config" || w == "-f") && i+1 < len(ws):
			return ws[i+1], true
		case strings.HasPrefix(w, "--config="):
			return strings.TrimPrefix(w, "--config="), true
		case strings.HasPrefix(w, "-f="):
			return strings.TrimPrefix(w, "-f="), true
		}
	}
	return "", false
}

// commandLine is one command a GoReleaser configuration runs.
type commandLine struct {
	text string
	line int
}

// goreleaserCommandLines lists the commands of a GoReleaser configuration:
// before/after hooks, build hooks, every sign, sbom and publisher (cmd and
// args joined).
func goreleaserCommandLines(doc *yaml.Node) []commandLine {
	if len(doc.Content) == 0 {
		return nil
	}
	root := doc.Content[0]
	var out []commandLine
	hooks := func(n *yaml.Node) { out = append(out, hookLines(n)...) }
	for _, phase := range []string{"before", "after"} {
		hooks(mapGet(mapGet(root, phase), "hooks"))
	}
	each := func(key string, fn func(*yaml.Node)) {
		if n := mapGet(root, key); n != nil && n.Kind == yaml.SequenceNode {
			for _, item := range n.Content {
				fn(item)
			}
		}
	}
	each("builds", func(b *yaml.Node) {
		h := mapGet(b, "hooks")
		hooks(mapGet(h, "pre"))
		hooks(mapGet(h, "post"))
	})
	command := func(n *yaml.Node) {
		c := mapGet(n, "cmd")
		if c == nil {
			return
		}
		var text strings.Builder
		text.WriteString(c.Value)
		for _, arg := range scalars(mapGet(n, "args")) {
			text.WriteString(" " + arg.Value)
		}
		out = append(out, commandLine{text.String(), c.Line})
	}
	for _, key := range []string{"signs", "binary_signs", "docker_signs", "sboms", "publishers"} {
		each(key, command)
	}
	return out
}

// hookLines reads a GoReleaser hooks value: one command, a list of
// commands, or a list of {cmd: ...} entries.
func hookLines(n *yaml.Node) []commandLine {
	if n == nil {
		return nil
	}
	items := []*yaml.Node{n}
	if n.Kind == yaml.SequenceNode {
		items = n.Content
	}
	var out []commandLine
	for _, h := range items {
		switch h.Kind {
		case yaml.ScalarNode:
			out = append(out, commandLine{h.Value, h.Line})
		case yaml.MappingNode:
			if c := mapGet(h, "cmd"); c != nil {
				out = append(out, commandLine{c.Value, c.Line})
			}
		}
	}
	return out
}
