// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

// allowlist holds names written on purpose that are not catalog names, with
// the reason. A key is the name; "*" in sources allows it everywhere,
// otherwise only in the listed sources (file paths or served-text labels).
var allowlist = map[string]struct {
	reason  string
	sources []string
}{
	"arcane_mcp": {
		reason: "the Python module of the PyPI wheel (python -m arcane_mcp), not a tool",
		sources: []string{
			"site/src/content/docs/development/release.md",
			"site/src/content/docs/es/development/release.md",
			"site/src/content/docs/install/pypi.md",
			"site/src/content/docs/es/install/pypi.md",
		},
	},
	"container.start": {
		reason: "an event type of Arcane's event log (event.EventTypeContainerStart), the example of an exact type filter in the event actions, not an action (container.lifecycle starts a container)",
		sources: []string{
			"usage event.list",
			"site/src/content/docs/reference/tools/event.md",
			"site/src/content/docs/es/reference/tools/event.md",
		},
	},
	"auth.sign": {
		reason: "the start of auth.signIn, the hook of an Arcane plugin that signs in visitors, not an action",
		sources: []string{
			"usage plugin.install",
			"usage plugin.list",
			"usage plugin.sign_in_provider_set",
			"site/src/content/docs/reference/tools/plugin.md",
			"site/src/content/docs/es/reference/tools/plugin.md",
		},
	},
	"activity.status": {
		reason: "the status field of the activity activity.get returns, not an action",
		sources: []string{
			"usage activity.get",
			"site/src/content/docs/reference/tools/activity.md",
			"site/src/content/docs/es/reference/tools/activity.md",
		},
	},
}

// allowed reports whether name may appear in source.
func allowed(source, name string) bool {
	e, ok := allowlist[name]
	if !ok {
		return false
	}
	for _, s := range e.sources {
		if s == "*" || s == source {
			return true
		}
	}
	return false
}
