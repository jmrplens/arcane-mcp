// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

// minCooldownDays is the shortest window Dependabot must wait after a
// release before proposing it: time for a compromised release to be found
// and yanked.
const minCooldownDays = 7

// auditDependabot requires every update entry of a dependabot.yml to state a
// cooldown of at least minCooldownDays, in default-days and in any
// semver-*-days key it sets. A missing file is a finding: without it there
// is no cooldown at all. It returns the findings and the entries read.
func auditDependabot(path string) ([]finding, int, error) {
	data, err := os.ReadFile(path) //nolint:gosec // the repository's dependabot.yml
	if os.IsNotExist(err) {
		return []finding{{file: path, rule: ruleCooldown, msg: "no dependabot.yml: nothing proposes updates, and nothing waits before proposing them"}}, 0, nil
	}
	if err != nil {
		return nil, 0, fmt.Errorf("read %s: %w", path, err)
	}
	var doc yaml.Node
	if err = yaml.Unmarshal(data, &doc); err != nil {
		return nil, 0, fmt.Errorf("parse %s: %w", path, err)
	}
	var root *yaml.Node
	if len(doc.Content) > 0 {
		root = doc.Content[0]
	}
	updates := mapGet(root, "updates")
	if updates == nil || updates.Kind != yaml.SequenceNode || len(updates.Content) == 0 {
		return []finding{{file: path, line: 1, rule: ruleCooldown, msg: "no updates entries"}}, 0, nil
	}
	var findings []finding
	for _, entry := range updates.Content {
		findings = append(findings, checkCooldown(path, entry)...)
	}
	return findings, len(updates.Content), nil
}

// checkCooldown applies the cooldown rule to one updates entry.
func checkCooldown(path string, entry *yaml.Node) []finding {
	dirs := scalarValue(mapGet(entry, "directory"))
	if list := mapGet(entry, "directories"); list != nil && list.Kind == yaml.SequenceNode {
		var names []string
		for _, d := range list.Content {
			names = append(names, d.Value)
		}
		dirs = strings.Join(names, ", ")
	}
	label := fmt.Sprintf("%s in %s", scalarValue(mapGet(entry, "package-ecosystem")), dirs)
	cooldown := mapGet(entry, "cooldown")
	if cooldown == nil || cooldown.Kind != yaml.MappingNode {
		return []finding{{
			file: path, line: entry.Line, rule: ruleCooldown,
			msg: fmt.Sprintf("%s: no cooldown (want cooldown.default-days >= %d)", label, minCooldownDays),
		}}
	}
	var findings []finding
	if mapGet(cooldown, "default-days") == nil {
		findings = append(findings, finding{
			file: path, line: cooldown.Line, rule: ruleCooldown,
			msg: fmt.Sprintf("%s: cooldown has no default-days (want >= %d)", label, minCooldownDays),
		})
	}
	for i := 0; i+1 < len(cooldown.Content); i += 2 {
		key, value := cooldown.Content[i], cooldown.Content[i+1]
		semver := strings.HasPrefix(key.Value, "semver-") && strings.HasSuffix(key.Value, "-days")
		if key.Value != "default-days" && !semver {
			continue
		}
		if days, err := strconv.Atoi(value.Value); err != nil || days < minCooldownDays {
			findings = append(findings, finding{
				file: path, line: key.Line, rule: ruleCooldown,
				msg: fmt.Sprintf("%s: cooldown.%s is %q, want an integer >= %d", label, key.Value, value.Value, minCooldownDays),
			})
		}
	}
	return findings
}
