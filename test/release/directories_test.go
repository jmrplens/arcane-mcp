// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package release

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
)

// The directory manifests (site: development/directories): Agent Plugins'
// plugin.json and mcp.json, the legacy Open Plugins .plugin/plugin.json,
// glama.json and LobeHub's lhm.plugin.json (whose capability arrays
// cmd/gen_lhm_manifest keeps current; mcp.json's docker entry is
// cmd/audit_install_buttons').
const (
	agentPluginSchema = "testdata/agent-plugins/plugin.schema.json"
	agentMCPSchema    = "testdata/agent-plugins/mcp.schema.json"
)

// agentPluginName is the name pattern of the Agent Plugins schema, which uses
// a lookahead Go's regexp cannot compile: lower-case letters, digits, dots
// and hyphens, starting and ending with a letter or digit, no "--" or "..".
var agentPluginName = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9.-]*[a-z0-9])?$`)

// schemaWithoutPatterns reads a vendored schema and drops every "pattern"
// keyword (RE2 has no lookaround); each pattern that matters is checked by
// hand beside it.
func schemaWithoutPatterns(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc any
	if decodeErr := json.Unmarshal(b, &doc); decodeErr != nil {
		t.Fatal(decodeErr)
	}
	var strip func(any)
	strip = func(v any) {
		switch x := v.(type) {
		case map[string]any:
			delete(x, "pattern")
			for _, child := range x {
				strip(child)
			}
		case []any:
			for _, child := range x {
				strip(child)
			}
		}
	}
	strip(doc)
	out, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(t.TempDir(), filepath.Base(path))
	if writeErr := os.WriteFile(dst, out, 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	return dst
}

func TestDirectoryManifests_Schemas_Validate(t *testing.T) {
	for file, schema := range map[string]string{
		"plugin.json":         schemaWithoutPatterns(t, agentPluginSchema),
		"mcp.json":            schemaWithoutPatterns(t, agentMCPSchema),
		".plugin/plugin.json": filepath.Join(root, ".plugin", "plugin.schema.json"),
	} {
		var doc any
		readJSON(t, file, &doc)
		if err := validateAgainst(t, schema, doc); err != nil {
			t.Errorf("%s does not validate against %s: %v", file, schema, err)
		}
	}
	var p struct {
		Schema string `json:"$schema"`
		Name   string `json:"name"`
	}
	readJSON(t, "plugin.json", &p)
	if p.Schema != "https://agent-plugins.org/schemas/1.0.0/plugin.schema.json" || !validPluginName(p.Name) {
		t.Errorf("plugin.json $schema %q name %q", p.Schema, p.Name)
	}
	for _, bad := range []string{"arcane--mcp", "arcane..mcp", "-arcane", "Arcane", "arcane-"} {
		if validPluginName(bad) {
			t.Errorf("the name check accepts %q", bad)
		}
	}
}

// validPluginName is the schema's name pattern without its lookahead: the
// RE2 part, then no "--" and no "..".
func validPluginName(name string) bool {
	return agentPluginName.MatchString(name) && !strings.Contains(name, "--") && !strings.Contains(name, "..")
}

// Every icon and logo the manifests name is a file of the site, served from
// the docs site: it serves SVG as image/svg+xml (raw.githubusercontent.com
// serves it as text/plain) and does not depend on the repository's
// visibility.
func TestDirectoryManifests_Icons_ServedFromTheDocsSite(t *testing.T) {
	var sj struct {
		Icons []struct {
			Src string `json:"src"`
		} `json:"icons"`
	}
	readJSON(t, "server.json", &sj)
	var legacy struct {
		Logo string `json:"logo"`
	}
	readJSON(t, ".plugin/plugin.json", &legacy)
	var lhm struct {
		Icon string `json:"icon"`
	}
	readJSON(t, "lhm.plugin.json", &lhm)
	urls := []string{legacy.Logo, lhm.Icon}
	for _, i := range sj.Icons {
		urls = append(urls, i.Src)
	}
	const site = "https://docs.jmrp.io/arcane-mcp/"
	for _, u := range urls {
		file, ok := strings.CutPrefix(u, site)
		if _, err := os.Stat(filepath.Join(root, "site", "public", file)); !ok || err != nil {
			t.Errorf("%q is not a file of site/public served from %s", u, site)
		}
	}
}

// One identity everywhere: name, version (VERSION), description, author,
// links and license agree across the manifests, and every description that
// quotes the catalog's size quotes it as it is.
func TestDirectoryManifests_Fields_AgreeWithVersionAndCatalog(t *testing.T) {
	version := versionFile(t)
	cat, err := tools.BuildCatalog(actioncatalog.Options{})
	if err != nil {
		t.Fatal(err)
	}
	type plugin struct {
		Name        string `json:"name"`
		Version     string `json:"version"`
		Description string `json:"description"`
		Homepage    string `json:"homepage"`
		Repository  string `json:"repository"`
		License     string `json:"license"`
		Author      struct {
			Name string `json:"name"`
		} `json:"author"`
		MCPServers string `json:"mcpServers"`
	}
	var agent, legacy plugin
	readJSON(t, "plugin.json", &agent)
	readJSON(t, ".plugin/plugin.json", &legacy)
	var lhm struct {
		Identifier  string `json:"identifier"`
		Version     string `json:"version"`
		Description string `json:"description"`
		Author      string `json:"author"`
		Homepage    string `json:"homepage"`
	}
	readJSON(t, "lhm.plugin.json", &lhm)
	if agent.Name != "arcane-mcp" || agent.Version != version || agent.License != "MIT" ||
		agent.Homepage != "https://docs.jmrp.io/arcane-mcp/" || agent.Repository != "https://github.com/jmrplens/arcane-mcp" {
		t.Errorf("plugin.json %+v (VERSION %s)", agent, version)
	}
	if legacy.Name != agent.Name || legacy.Version != agent.Version || legacy.Description != agent.Description ||
		legacy.Homepage != agent.Homepage || legacy.Repository != agent.Repository || legacy.License != agent.License ||
		legacy.Author != agent.Author || legacy.MCPServers != "./mcp.json" {
		t.Errorf(".plugin/plugin.json differs from plugin.json: %+v", legacy)
	}
	if lhm.Identifier != "jmrplens-arcane-mcp" || lhm.Version != version || lhm.Author != agent.Author.Name || lhm.Homepage != agent.Homepage {
		t.Errorf("lhm.plugin.json %+v", lhm)
	}
	checkCatalogSize(t, cat, agent.Description, lhm.Description)
}

// checkCatalogSize wants every description that quotes the catalog's size to
// quote it as it is, and glama.json to name the maintainer.
func checkCatalogSize(t *testing.T, cat *actioncatalog.Catalog, agent, lhm string) {
	t.Helper()
	size := fmt.Sprintf("%d actions in %d domains", cat.Len(), len(cat.Domains()))
	for file, desc := range map[string]string{"plugin.json": agent, "lhm.plugin.json": lhm} {
		if !strings.Contains(desc, size) {
			t.Errorf("%s does not say %q", file, size)
		}
	}
	if want := fmt.Sprintf("%d meta-tools or %d individual tools", len(cat.Domains()), cat.Len()); !strings.Contains(agent, want) {
		t.Errorf("plugin.json does not say %q", want)
	}
	var glama struct {
		Schema      string   `json:"$schema"`
		Maintainers []string `json:"maintainers"`
	}
	readJSON(t, "glama.json", &glama)
	if glama.Schema != "https://glama.ai/mcp/schemas/server.json" || len(glama.Maintainers) != 1 || glama.Maintainers[0] != "jmrplens" {
		t.Errorf("glama.json %+v", glama)
	}
}
