// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package release

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/actioncatalog"
)

// The directory manifests (site: development/directories): Agent Plugins'
// plugin.json and mcp.json, the legacy Open Plugins .plugin/plugin.json,
// Claude Code's .claude-plugin/ (its plugin and the marketplace that offers
// it, which `claude plugin validate .` also checks), glama.json and LobeHub's lhm.plugin.json (whose capability arrays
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

// Claude Code's plugin is plugin.json under Claude Code's own layout: the
// same identity, mcp.json's docker arguments, and the two required settings
// asked for when the plugin is enabled, the key as a secret.
func TestClaudePlugin_Manifests_AreThePluginAndItsPrompts(t *testing.T) {
	var agent, claude map[string]any
	readJSON(t, "plugin.json", &agent)
	readJSON(t, ".claude-plugin/plugin.json", &claude)
	for _, field := range []string{"name", "version", "description", "author", "homepage", "repository", "license", "keywords"} {
		if agent[field] == nil || !reflect.DeepEqual(claude[field], agent[field]) {
			t.Errorf(".claude-plugin/plugin.json's %s is %v, plugin.json's %v", field, claude[field], agent[field])
		}
	}

	type server struct {
		Type    string            `json:"type"`
		Command string            `json:"command"`
		Args    []string          `json:"args"`
		Env     map[string]string `json:"env"`
	}
	var plugin, hosts struct {
		UserConfig map[string]struct {
			Type        string `json:"type"`
			Title       string `json:"title"`
			Description string `json:"description"`
			Required    bool   `json:"required"`
			Sensitive   bool   `json:"sensitive"`
		} `json:"userConfig"`
		MCPServers map[string]server `json:"mcpServers"`
	}
	readJSON(t, ".claude-plugin/plugin.json", &plugin)
	readJSON(t, "mcp.json", &hosts)
	got, want := plugin.MCPServers["arcane"], hosts.MCPServers["arcane"]
	if len(plugin.MCPServers) != 1 || got.Type != "stdio" || got.Command != "docker" || !slices.Equal(got.Args, want.Args) {
		t.Errorf(".claude-plugin/plugin.json runs %+v, want mcp.json's one server %+v", plugin.MCPServers, want)
	}
	prompted := map[string]string{"ARCANE_URL": "${user_config.arcane_url}", "ARCANE_API_KEY": "${user_config.arcane_api_key}"}
	if !reflect.DeepEqual(got.Env, prompted) {
		t.Errorf("the plugin's env is %v, want %v", got.Env, prompted)
	}
	if len(plugin.UserConfig) != len(prompted) {
		t.Errorf("the plugin asks for %d settings, want the %d its env uses", len(plugin.UserConfig), len(prompted))
	}
	for _, key := range []string{"arcane_url", "arcane_api_key"} {
		c := plugin.UserConfig[key]
		if c.Type != "string" || c.Title == "" || c.Description == "" || !c.Required || c.Sensitive != (key == "arcane_api_key") {
			t.Errorf("userConfig.%s is %+v: want a titled, described, required string, sensitive only for the key", key, c)
		}
	}
}

// The marketplace offers that one plugin from the repository's root.
func TestClaudeMarketplace_Plugins_IsThisRepositorysOne(t *testing.T) {
	var market struct {
		Name  string `json:"name"`
		Owner struct {
			Name string `json:"name"`
		} `json:"owner"`
		Plugins []struct {
			Name    string `json:"name"`
			Source  string `json:"source"`
			Version string `json:"version"`
		} `json:"plugins"`
	}
	readJSON(t, ".claude-plugin/marketplace.json", &market)
	// The version lives in plugin.json alone.
	if market.Name != "jmrplens-arcane-mcp" || market.Owner.Name == "" || len(market.Plugins) != 1 ||
		market.Plugins[0].Name != "arcane-mcp" || market.Plugins[0].Source != "./" || market.Plugins[0].Version != "" {
		t.Errorf(".claude-plugin/marketplace.json %+v", market)
	}
}

// LobeHub's artifacts and deployment options name the packages server.json
// declares, and each option starts one of them asking for the two required
// settings.
func TestLobeHubManifest_Deployments_NameThePublishedPackages(t *testing.T) {
	var sj serverJSON
	readJSON(t, "server.json", &sj)
	published := map[string]string{}
	for _, p := range sj.Packages {
		id, _, _ := strings.Cut(p.Identifier, "@sha256:")
		if p.RegistryType == "oci" {
			id, _, _ = strings.Cut(id, ":")
			if !strings.HasPrefix(id, "ghcr.io/") {
				continue
			}
		}
		published[p.RegistryType] = id
	}
	var lhm struct {
		Category  string                       `json:"category"`
		Artifacts map[string]map[string]string `json:"artifacts"`
		Options   []struct {
			Method     string            `json:"installationMethod"`
			Details    map[string]string `json:"installationDetails"`
			Connection struct {
				Type    string   `json:"type"`
				Command string   `json:"command"`
				Args    []string `json:"args"`
				Schema  struct {
					Properties map[string]any `json:"properties"`
					Required   []string       `json:"required"`
				} `json:"configSchema"`
			} `json:"connection"`
		} `json:"deploymentOptions"`
	}
	readJSON(t, "lhm.plugin.json", &lhm)
	image, npm, pypi := published["oci"], published["npm"], published["pypi"]
	artifacts := map[string]map[string]string{"docker": {"imageName": image}, "npm": {"packageName": npm}, "pypi": {"packageName": pypi}}
	if lhm.Category != "developer" || !reflect.DeepEqual(lhm.Artifacts, artifacts) {
		t.Errorf("category %q artifacts %v, want developer and %v", lhm.Category, lhm.Artifacts, artifacts)
	}
	type option struct {
		artifact, command string
		args              []string
	}
	want := map[string]option{
		"docker": {"docker", "docker", []string{"run", "-i", "--rm", "-e", "ARCANE_URL", "-e", "ARCANE_API_KEY", image + ":latest"}},
		"npm":    {"npm", "npx", []string{"-y", npm}},
		"python": {"pypi", "uvx", []string{pypi}},
	}
	if len(lhm.Options) != len(want) {
		t.Errorf("%d deployment options, want %d", len(lhm.Options), len(want))
	}
	needed := []string{"ARCANE_URL", "ARCANE_API_KEY"}
	for _, o := range lhm.Options {
		w, c := want[o.Method], o.Connection
		if c.Type != "stdio" || c.Command != w.command || !slices.Equal(c.Args, w.args) || !reflect.DeepEqual(o.Details, artifacts[w.artifact]) {
			t.Errorf("deployment option %q: %+v, want %+v", o.Method, o, w)
		}
		if !slices.Equal(c.Schema.Required, needed) || c.Schema.Properties[needed[0]] == nil || c.Schema.Properties[needed[1]] == nil {
			t.Errorf("deployment option %q must ask for %v: %+v", o.Method, needed, c.Schema)
		}
	}
}

// The package pages (npm, PyPI, NuGet, Docker Hub) are frozen with the
// version they ship in, so none may still say it is unpublished: the tag's
// gate runs this test before anything is built.
func TestPackageReadmes_Text_DoesNotSayUnpublished(t *testing.T) {
	for _, file := range []string{"npm/arcane-mcp/README.md", "pypi/README.md", "nuget/README.md", "docker/README.md"} {
		b, err := os.ReadFile(filepath.Join(root, file))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(strings.ToLower(string(b)), "not published yet") {
			t.Errorf("%s still says \"Not published yet\", and that page cannot be changed once its version is out", file)
		}
	}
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
