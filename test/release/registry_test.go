// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package release

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"

	"github.com/jmrplens/arcane-mcp/v3/internal/config"
)

// The schemas server.json and the .mcpb manifests are validated against,
// vendored so the check runs offline: the MCP Registry's 2025-12-11
// server.schema.json (the version the registry currently requires) and the
// MCPB manifest schema v0.3 (modelcontextprotocol/mcpb). Bump them with the
// $schema URLs in server.json and mcpb/manifest.json.
const (
	serverSchemaFile = "testdata/server.schema.2025-12-11.json"
	serverSchemaURL  = "https://static.modelcontextprotocol.io/schemas/2025-12-11/server.schema.json"
	mcpbSchemaFile   = "testdata/mcpb-manifest-v0.3.schema.json"
	mcpbSchemaURL    = "https://raw.githubusercontent.com/modelcontextprotocol/mcpb/main/schemas/mcpb-manifest-v0.3.schema.json"
)

// zeroSHA is the placeholder the committed server.json carries until
// scripts/update-server-json-sha.sh stamps a release.
var zeroSHA = strings.Repeat("0", 64)

// readJSON decodes a JSON file of the repository (or an absolute path).
func readJSON(t *testing.T, path string, v any) {
	t.Helper()
	if !filepath.IsAbs(path) {
		path = filepath.Join(root, path)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if decodeErr := json.Unmarshal(b, v); decodeErr != nil {
		t.Fatalf("%s: %v", path, decodeErr)
	}
}

// validateAgainst validates instance against the vendored schema file.
func validateAgainst(t *testing.T, schemaFile string, instance any) error {
	t.Helper()
	b, err := os.ReadFile(schemaFile)
	if err != nil {
		t.Fatal(err)
	}
	var s jsonschema.Schema
	if decodeErr := json.Unmarshal(b, &s); decodeErr != nil {
		t.Fatal(decodeErr)
	}
	rs, err := s.Resolve(nil)
	if err != nil {
		t.Fatalf("resolve %s: %v", schemaFile, err)
	}
	return rs.Validate(instance)
}

type envVar struct {
	Name       string   `json:"name"`
	IsRequired bool     `json:"isRequired"`
	IsSecret   bool     `json:"isSecret"`
	Default    *string  `json:"default"`
	Format     string   `json:"format"`
	Choices    []string `json:"choices"`
}

type serverJSON struct {
	Schema   string `json:"$schema"`
	Name     string `json:"name"`
	Version  string `json:"version"`
	Remotes  []any  `json:"remotes"`
	Packages []struct {
		RegistryType string            `json:"registryType"`
		RegistryBase string            `json:"registryBaseUrl"`
		Identifier   string            `json:"identifier"`
		Version      string            `json:"version"`
		FileSHA256   string            `json:"fileSha256"`
		RuntimeHint  string            `json:"runtimeHint"`
		Transport    map[string]string `json:"transport"`
		Env          []envVar          `json:"environmentVariables"`
	} `json:"packages"`
}

// serverJSONPath is the file under test: SERVER_JSON names a stamped copy
// (the registry workflow checks its stamp this way), else the committed one.
func serverJSONPath() (path string, stamped bool) {
	if p := os.Getenv("SERVER_JSON"); p != "" {
		return p, true
	}
	return "server.json", false
}

func TestServerJSON_Schema_Validates(t *testing.T) {
	path, _ := serverJSONPath()
	var doc any
	readJSON(t, path, &doc)
	if err := validateAgainst(t, serverSchemaFile, doc); err != nil {
		t.Fatalf("server.json does not validate against %s: %v", serverSchemaURL, err)
	}
	var sj serverJSON
	readJSON(t, path, &sj)
	if sj.Schema != serverSchemaURL {
		t.Errorf("$schema = %q, want %q (the vendored schema)", sj.Schema, serverSchemaURL)
	}
}

var (
	mcpbURL = regexp.MustCompile(`^https://github\.com/jmrplens/arcane-mcp/releases/download/v(\d+\.\d+\.\d+)/arcane-mcp-(darwin|windows|linux)\.mcpb$`)
	ociRef  = regexp.MustCompile(`^(ghcr\.io|docker\.io)/jmrplens/arcane-mcp:(\d+\.\d+\.\d+)@sha256:([0-9a-f]{64})$`)
)

// The rules the official registry applies on top of the schema, as far as
// they can be checked offline (docs/reference/server-json/
// official-registry-requirements.md and internal/validators in
// modelcontextprotocol/registry), plus this project's own.
func TestServerJSON_Packages_FollowTheRegistryRules(t *testing.T) {
	path, stamped := serverJSONPath()
	var sj serverJSON
	readJSON(t, path, &sj)
	if sj.Name != "io.github.jmrplens/arcane-mcp" {
		t.Errorf("name = %q", sj.Name)
	}
	if want := versionFile(t); sj.Version != want && !stamped {
		t.Errorf("version = %q, VERSION says %q", sj.Version, want)
	}
	if len(sj.Remotes) != 0 {
		t.Error("server.json declares remotes; Arcane instances are private, there is no hosted server")
	}
	oses := map[string]int{}
	registries := map[string]int{}
	counts := map[string]int{}
	for i, p := range sj.Packages {
		if p.Transport["type"] != "stdio" {
			t.Errorf("package %d: transport %v, want stdio", i, p.Transport)
		}
		kind, where := checkPackage(t, sj.Version, p.RegistryType, p.Identifier, p.Version, p.FileSHA256, stamped)
		switch kind {
		case "mcpb":
			oses[where]++
		case "oci":
			registries[where]++
		case "npm", "pypi", "nuget":
			counts[kind]++
			want := registryPackages[kind]
			if p.RuntimeHint != want.hint || p.RegistryBase != want.base {
				t.Errorf("%s package runtimeHint %q registryBaseUrl %q, want %q and %q", kind, p.RuntimeHint, p.RegistryBase, want.hint, want.base)
			}
		}
	}
	for kind := range registryPackages {
		if counts[kind] != 1 {
			t.Errorf("the %s package is declared %d times, want once", kind, counts[kind])
		}
	}
	for _, os := range []string{"darwin", "windows", "linux"} {
		if oses[os] != 1 {
			t.Errorf("the %s bundle is declared %d times, want once", os, oses[os])
		}
	}
	if registries["ghcr.io"] != 1 || (!stamped && registries["docker.io"] != 1) {
		t.Errorf("image entries %v: ghcr.io always, docker.io in the template", registries)
	}
}

// registryPackages are the package-manager entries of server.json: the
// identifier, the runtime hint and the registryBaseUrl (only NuGet's is
// written: the registry accepts nuget.org only and fills it in when absent).
var registryPackages = map[string]struct{ id, hint, base string }{
	"npm":   {"@jmrp.io/arcane-mcp", "npx", ""},
	"pypi":  {"jmrplens-arcane-mcp", "uvx", ""},
	"nuget": {"jmrplens-arcane-mcp", "dnx", "https://api.nuget.org/v3/index.json"},
}

// checkPackage checks one package entry and returns its kind and what it
// serves: the system of an mcpb bundle, the registry of an image.
func checkPackage(t *testing.T, version, kind, id, pkgVersion, sha string, stamped bool) (gotKind, serves string) {
	t.Helper()
	switch kind {
	case "mcpb":
		m := mcpbURL.FindStringSubmatch(id)
		if len(m) < 3 || m[1] != version || pkgVersion != version {
			t.Errorf("mcpb package %q (version %q) is not a v%s release asset of this repository", id, pkgVersion, version)
			return "", ""
		}
		checkSHA(t, id, sha, stamped)
		return kind, m[2]
	case "oci":
		m := ociRef.FindStringSubmatch(id)
		if len(m) < 4 || m[2] != version || pkgVersion != "" || sha != "" {
			t.Errorf("oci package %q must be <registry>/jmrplens/arcane-mcp:%s@sha256:<digest> with no version or fileSha256", id, version)
			return "", ""
		}
		checkSHA(t, id, m[3], stamped)
		return kind, m[1]
	case "npm", "pypi", "nuget":
		// The registry fetches this version and checks it names the server:
		// npm's mcpName (npm/arcane-mcp/package.json), the mcp-name line of
		// the PyPI description (pypi/README.md) and of the NuGet README
		// (nuget/README.md).
		want := registryPackages[kind].id
		if id != want || pkgVersion != version || sha != "" {
			t.Errorf("%s package %q (version %q) must be %s at %s with no fileSha256", kind, id, pkgVersion, want, version)
			return "", ""
		}
		return kind, id
	}
	t.Errorf("package %q: registryType %q is not published yet", id, kind)
	return "", ""
}

// checkSHA wants a real hash in a stamped file and the placeholder in the
// committed one (which no release has stamped).
func checkSHA(t *testing.T, id, sha string, stamped bool) {
	t.Helper()
	if !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(sha) {
		t.Errorf("%s: %q is not a SHA-256", id, sha)
	}
	if stamped && sha == zeroSHA {
		t.Errorf("%s: still the placeholder after stamping", id)
	}
	if !stamped && sha != zeroSHA {
		t.Errorf("%s: the committed server.json carries a release hash; keep the placeholder (the release stamps a copy)", id)
	}
}

func versionFile(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, "VERSION"))
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(b))
}

// Two lists: the .mcpb bundles declare the settings their extension form has
// (mcpb/manifest.json, checked beside it), every other package those same
// entries and then the settings the form leaves out.
func TestServerJSON_Env_SamePerKindAndKnownToTheServer(t *testing.T) {
	path, _ := serverJSONPath()
	var doc struct {
		Packages []struct {
			RegistryType string            `json:"registryType"`
			Identifier   string            `json:"identifier"`
			Env          []json.RawMessage `json:"environmentVariables"`
		} `json:"packages"`
	}
	readJSON(t, path, &doc)
	lists := map[bool][]string{} // by "is a bundle"
	for _, p := range doc.Packages {
		var env []string
		for _, raw := range p.Env {
			var b bytes.Buffer
			if err := json.Compact(&b, raw); err != nil {
				t.Fatal(err)
			}
			env = append(env, b.String())
		}
		bundle := p.RegistryType == "mcpb"
		if lists[bundle] == nil {
			lists[bundle] = env
		} else if !slices.Equal(env, lists[bundle]) {
			t.Errorf("%s declares other environment variables than the packages of its kind", p.Identifier)
		}
	}
	bundles, rest := lists[true], lists[false]
	if len(bundles) == 0 || len(rest) <= len(bundles) || !slices.Equal(rest[:len(bundles)], bundles) {
		t.Fatalf("the bundles declare %d variables, the other packages %d: want the bundles' entries first, unchanged, then more", len(bundles), len(rest))
	}
	seen := map[string]envVar{}
	for _, raw := range rest {
		var v envVar
		if err := json.Unmarshal([]byte(raw), &v); err != nil {
			t.Fatal(err)
		}
		if _, dup := seen[v.Name]; dup {
			t.Errorf("%s is declared twice", v.Name)
		}
		seen[v.Name] = v
		checkDeclaredVariable(t, v)
	}
	if !seen["ARCANE_URL"].IsRequired || !seen["ARCANE_API_KEY"].IsRequired || !seen["ARCANE_API_KEY"].IsSecret {
		t.Error("ARCANE_URL and ARCANE_API_KEY must be required (stdio refuses to start without them), the key secret")
	}
}

// checkDeclaredVariable holds one server.json variable to the table --help
// prints: the server reads it, and the default a client offers is the
// server's own. A variable without a default says none: ARCANE_MCP_ACTION_TIMEOUT
// has none because the server's 30m yields to a longer ARCANE_MCP_TIMEOUT, and
// a client that filled 30m in would stop the server instead.
func checkDeclaredVariable(t *testing.T, v envVar) {
	t.Helper()
	i := slices.IndexFunc(config.Variables, func(known config.Variable) bool { return known.Name == v.Name })
	if i < 0 {
		t.Errorf("%s is not a variable internal/config reads", v.Name)
		return
	}
	want := config.Variables[i].Default
	if v.Name == "ARCANE_MCP_ACTION_TIMEOUT" {
		want = ""
	}
	got := ""
	if v.Default != nil {
		got = *v.Default
	}
	if got != want {
		t.Errorf("%s: server.json's default is %q, the server's %q", v.Name, got, want)
	}
}

// manifest is the part of an .mcpb manifest the checks read.
type manifest struct {
	Name     string          `json:"name"`
	Version  string          `json:"version"`
	Icon     string          `json:"icon"`
	Server   json.RawMessage `json:"server"`
	UserConf map[string]struct {
		Type      string `json:"type"`
		Default   any    `json:"default"`
		Required  bool   `json:"required"`
		Sensitive bool   `json:"sensitive"`
	} `json:"user_config"`
	Compat struct {
		Platforms []string `json:"platforms"`
	} `json:"compatibility"`
}

type mcpConfig struct {
	EntryPoint string `json:"entry_point"`
	MCPConfig  struct {
		Command   string                     `json:"command"`
		Args      []string                   `json:"args"`
		Env       map[string]string          `json:"env"`
		Overrides map[string]json.RawMessage `json:"platform_overrides"`
	} `json:"mcp_config"`
}

// manifests returns the universal manifest and the three per-OS ones
// mcpb/platform.jq derives, as JSON documents keyed by platform ("" is the
// universal one).
func manifests(t *testing.T) map[string][]byte {
	t.Helper()
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq is not on PATH (needed to derive the per-OS manifests)")
	}
	universal, err := os.ReadFile(filepath.Join(root, "mcpb", "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][]byte{"": universal}
	for _, p := range []string{"darwin", "win32", "linux"} {
		cmd := exec.CommandContext(t.Context(), "jq", "--arg", "platform", p, "-f", filepath.Join(root, "mcpb", "platform.jq"), filepath.Join(root, "mcpb", "manifest.json"))
		b, jqErr := cmd.Output()
		if jqErr != nil {
			t.Fatalf("platform.jq for %s: %v", p, jqErr)
		}
		out[p] = b
	}
	return out
}

func TestMCPBManifest_EveryPlatform_ValidatesAndStartsAShippedFile(t *testing.T) {
	shipped := []string{"server/arcane-mcp", "server/arcane-mcp.exe", "server/linux/launch.sh"}
	for platform, doc := range manifests(t) {
		t.Run("platform="+platform, func(t *testing.T) {
			var instance any
			if err := json.Unmarshal(doc, &instance); err != nil {
				t.Fatal(err)
			}
			if err := validateAgainst(t, mcpbSchemaFile, instance); err != nil {
				t.Fatalf("does not validate against %s: %v", mcpbSchemaURL, err)
			}
			var m manifest
			var srv mcpConfig
			if err := json.Unmarshal(doc, &m); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(m.Server, &srv); err != nil {
				t.Fatal(err)
			}
			if !slices.Contains(shipped, srv.EntryPoint) {
				t.Errorf("entry_point %q is not a file the bundle ships", srv.EntryPoint)
			}
			if platform != "" && (len(m.Compat.Platforms) != 1 || m.Compat.Platforms[0] != platform || len(srv.MCPConfig.Overrides) != 0) {
				t.Errorf("per-OS manifest lists %v with overrides %v", m.Compat.Platforms, srv.MCPConfig.Overrides)
			}
		})
	}
}

func TestMCPBManifest_UserConfig_MatchesServerJSON(t *testing.T) {
	var m manifest
	var srv mcpConfig
	readJSON(t, "mcpb/manifest.json", &m)
	if err := json.Unmarshal(m.Server, &srv); err != nil {
		t.Fatal(err)
	}
	if m.Name != "arcane-mcp" || m.Version != versionFile(t) {
		t.Errorf("name %q version %q (VERSION %q)", m.Name, m.Version, versionFile(t))
	}
	var sj serverJSON
	readJSON(t, "server.json", &sj)
	declared := map[string]envVar{}
	for _, v := range sj.Packages[0].Env {
		declared[v.Name] = v
	}
	if len(srv.MCPConfig.Env) != len(declared) {
		t.Errorf("the extension sets %d variables, server.json declares %d", len(srv.MCPConfig.Env), len(declared))
	}
	used := map[string]bool{}
	ref := regexp.MustCompile(`^\$\{user_config\.([a-z_]+)\}$`)
	for name, value := range srv.MCPConfig.Env {
		v, ok := declared[name]
		if !ok {
			t.Errorf("the extension sets %s, which server.json does not declare", name)
			continue
		}
		mm := ref.FindStringSubmatch(value)
		if mm == nil {
			t.Errorf("%s = %q is not a user_config reference", name, value)
			continue
		}
		used[mm[1]] = true
		uc, ok := m.UserConf[mm[1]]
		if !ok {
			t.Errorf("%s refers to user_config.%s, which does not exist", name, mm[1])
			continue
		}
		checkUserConfig(t, name, v, uc.Type, uc.Default, uc.Required, uc.Sensitive)
	}
	for key := range m.UserConf {
		if !used[key] {
			t.Errorf("user_config.%s is set by nothing", key)
		}
	}
}

// The extension lists its tools before it runs (Claude Desktop shows them at
// install). They are the default surface's: lhm.plugin.json carries that
// surface's real tools/list, which make check regenerates and compares.
// tools_generated stays, because the surface setting changes the list.
func TestMCPBManifest_Tools_AreTheDefaultSurface(t *testing.T) {
	type tool struct {
		Name        string `json:"name"`
		Description string `json:"description"`
	}
	var ext struct {
		Tools            []tool `json:"tools"`
		ToolsGenerated   bool   `json:"tools_generated"`
		PromptsGenerated bool   `json:"prompts_generated"`
	}
	readJSON(t, "mcpb/manifest.json", &ext)
	var listed struct {
		Tools []tool `json:"tools"`
	}
	readJSON(t, "lhm.plugin.json", &listed)
	names := func(tools []tool) []string {
		var out []string
		for _, x := range tools {
			if x.Description == "" {
				t.Errorf("%s has no description", x.Name)
			}
			out = append(out, x.Name)
		}
		slices.Sort(out)
		return out
	}
	if got, want := names(ext.Tools), names(listed.Tools); len(want) == 0 || !slices.Equal(got, want) {
		t.Errorf("mcpb/manifest.json lists the tools %v, the default surface serves %v", got, want)
	}
	if !ext.ToolsGenerated || !ext.PromptsGenerated {
		t.Error("tools_generated and prompts_generated must stay true: the surface setting changes the tools, and the prompts are not listed")
	}
}

// checkUserConfig holds one extension setting to its server.json variable:
// the same requirement, secrecy and default (an empty value would reach the
// server, which reads an empty surface or environment as wrong, so every
// optional setting has one).
func checkUserConfig(t *testing.T, name string, v envVar, typ string, def any, required, sensitive bool) {
	t.Helper()
	if required != v.IsRequired || sensitive != v.IsSecret {
		t.Errorf("%s: required/sensitive %v/%v in the extension, %v/%v in server.json", name, required, sensitive, v.IsRequired, v.IsSecret)
	}
	if (typ == "boolean") != (v.Format == "boolean") {
		t.Errorf("%s: extension type %s, server.json format %q", name, typ, v.Format)
	}
	if v.Default == nil {
		if def != nil {
			t.Errorf("%s: the extension has a default, server.json none", name)
		}
		return
	}
	if fmt.Sprint(def) != *v.Default {
		t.Errorf("%s: default %v in the extension, %q in server.json", name, def, *v.Default)
	}
}

func TestMCPBIcon_Source_IsA512PNG(t *testing.T) {
	f, err := os.Open(filepath.Join(root, "site", "public", "logo-512.png"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	cfg, err := png.DecodeConfig(f)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Width != 512 || cfg.Height != 512 {
		t.Errorf("icon is %dx%d, want 512x512", cfg.Width, cfg.Height)
	}
}

// TestBuildAndStamp_FakeAssets_ReproducibleAndValid runs the two scripts the
// release runs, on stand-in binaries: build-mcpb.sh twice (the bundles must
// be byte-identical), then update-server-json-sha.sh, whose output must
// validate and carry no placeholder.
func TestBuildAndStamp_FakeAssets_ReproducibleAndValid(t *testing.T) {
	for _, tool := range []string{"bash", "jq", "zip", "unzip", "sha256sum"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is not on PATH", tool)
		}
	}
	assets := t.TempDir()
	for _, name := range []string{"arcane-mcp-darwin-universal", "arcane-mcp-windows-amd64.exe", "arcane-mcp-linux-amd64", "arcane-mcp-linux-arm64"} {
		if err := os.WriteFile(filepath.Join(assets, name), []byte("stand-in "+name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	version := versionFile(t)
	run := func(env []string, args ...string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "bash", args...)
		cmd.Env = append(os.Environ(), env...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	first, second := t.TempDir(), t.TempDir()
	run(nil, filepath.Join(root, "scripts", "build-mcpb.sh"), version, assets, first)
	run(nil, filepath.Join(root, "scripts", "build-mcpb.sh"), version, assets, second)
	for _, name := range []string{"arcane-mcp-darwin.mcpb", "arcane-mcp-windows.mcpb", "arcane-mcp-linux.mcpb", "arcane-mcp.mcpb"} {
		a, errA := os.ReadFile(filepath.Join(first, name))
		b, errB := os.ReadFile(filepath.Join(second, name))
		if errA != nil || errB != nil || !bytes.Equal(a, b) {
			t.Errorf("%s is missing or differs between two builds", name)
		}
	}
	stamped := filepath.Join(t.TempDir(), "server.json")
	committed, err := os.ReadFile(filepath.Join(root, "server.json"))
	if err != nil {
		t.Fatal(err)
	}
	if writeErr := os.WriteFile(stamped, committed, 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	digest := "sha256:" + strings.Repeat("ab", 32)
	run([]string{"SERVER_JSON=" + stamped}, filepath.Join(root, "scripts", "update-server-json-sha.sh"), version, first, digest, "ghcr.io")
	t.Setenv("SERVER_JSON", stamped)
	t.Run("schema", TestServerJSON_Schema_Validates)
	t.Run("rules", TestServerJSON_Packages_FollowTheRegistryRules)
}

func TestLaunchScript_Syntax_Parses(t *testing.T) {
	if out, err := exec.CommandContext(t.Context(), "sh", "-n", filepath.Join(root, "mcpb", "linux", "launch.sh")).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}

func TestPublishRegistry_Inputs_FollowTheChannelContract(t *testing.T) {
	var wf callable
	load(t, ".github/workflows/publish-registry.yml", &wf)
	call := wf.On.WorkflowCall
	if len(call.Inputs) != len(channelInputs) || len(call.Secrets) != 0 {
		t.Errorf("inputs %v, secrets %v: want exactly the contract inputs and no secret (OIDC)", call.Inputs, call.Secrets)
	}
	for name, typ := range channelInputs {
		if in, ok := call.Inputs[name]; !ok || in.Type != typ {
			t.Errorf("input %s: %+v, want type %s", name, in, typ)
		}
	}
}

func TestPublishRegistry_Job_NewestOnlyAndNothingPublishedInARehearsal(t *testing.T) {
	var wf workflow
	load(t, ".github/workflows/publish-registry.yml", &wf)
	job := wf.Jobs["registry"]
	if job.If != "${{ inputs.newest }}" {
		t.Errorf("registry job if = %q: only the newest release is published", job.If)
	}
	if job.Permissions["id-token"] != "write" || job.Permissions["contents"] != "read" {
		t.Errorf("permissions %v", job.Permissions)
	}
	found := map[string]bool{}
	for _, s := range job.Steps {
		checkRegistryStep(t, s, found)
	}
	stamp, check, publish, validate := found["stamp"], found["check"], found["publish"], found["validate"]
	if !stamp || !check || !publish || !validate {
		t.Errorf("stamp %v, check %v, publish %v, validate %v: all four are needed", stamp, check, publish, validate)
	}
	var release workflow
	load(t, ".github/workflows/release.yml", &release)
	for _, name := range []string{"COSIGN_VERSION"} {
		if wf.Env[name] != release.Env[name] {
			t.Errorf("%s: publish-registry.yml %q, release.yml %q", name, wf.Env[name], release.Env[name])
		}
	}
	if !regexp.MustCompile(`^v\d+\.\d+\.\d+$`).MatchString(wf.Env["MCP_PUBLISHER_VERSION"]) || !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(wf.Env["MCP_PUBLISHER_SHA256"]) {
		t.Error("mcp-publisher must be pinned to an exact version and SHA-256")
	}
}

// checkRegistryStep checks one step of the registry job and records in found
// which of the four expected steps it is.
func checkRegistryStep(t *testing.T, s step, found map[string]bool) {
	t.Helper()
	switch {
	case strings.Contains(s.Run, "scripts/update-server-json-sha.sh"):
		found["stamp"] = true
	case strings.Contains(s.Run, "-run TestServerJSON"):
		found["check"] = true
	case strings.Contains(s.Run, `"$MCP_PUBLISHER" publish`):
		found["publish"] = true
		if s.If != "${{ !inputs.rehearsal }}" || !strings.Contains(s.Run, "login github-oidc") {
			t.Error("publish must log in with GitHub OIDC and never run in a rehearsal")
		}
		checkRegistryRetries(t, s.Run)
	case strings.Contains(s.Run, `"$MCP_PUBLISHER" validate`):
		found["validate"] = true
		if s.If != "${{ inputs.rehearsal }}" {
			t.Error("the registry validation is the rehearsal's step")
		}
	case strings.HasPrefix(s.Uses, "docker/login-action@"):
		if s.If != "${{ !inputs.rehearsal }}" {
			t.Error("no registry login in a rehearsal")
		}
	}
}

// checkRegistryRetries holds the publish step's retry pattern to the
// registry's own wording: a package its index has not listed yet is retried,
// a refusal that waiting cannot change is not.
func checkRegistryRetries(t *testing.T, run string) {
	t.Helper()
	m := regexp.MustCompile(`grep -qE "([^"]+)" publish\.log \|\| break`).FindStringSubmatch(run)
	if m == nil {
		t.Error("the publish step has no retry pattern")
		return
	}
	retry := regexp.MustCompile(m[1])
	for message, want := range map[string]bool{
		"PyPI package 'jmrplens-arcane-mcp' not found (status: 404)": true,
		"please retry later":                                                    true,
		"NuGet: wait for validation to complete":                                true,
		"PyPI package 'jmrplens-arcane-mcp' ownership validation failed":        false,
		"You do not have permission to publish this server":                     false,
		"NPM package '@jmrp.io/arcane-mcp' is missing required 'mcpName' field": false,
	} {
		if retry.MatchString(message) != want {
			t.Errorf("the publish step retries %q: %v, want %v", message, !want, want)
		}
	}
}

func TestReleaseWorkflow_Registry_BundlesAttachedBeforePublishAndRegistryAfterTheImage(t *testing.T) {
	var wf workflow
	load(t, ".github/workflows/release.yml", &wf)
	job, ok := wf.Jobs["publish-registry"]
	if !ok || job.Uses != "./.github/workflows/publish-registry.yml" {
		t.Fatal("release.yml does not call publish-registry.yml")
	}
	for _, need := range []string{"preflight", "build", "publish", "publish-image"} {
		if !slices.Contains(job.Needs, need) {
			t.Errorf("publish-registry does not need %s", need)
		}
	}
	if !strings.Contains(job.If, `"skipped"`) || !strings.Contains(job.If, "needs.publish-image.result == 'success'") {
		t.Errorf("publish-registry if = %q: run after a skipped publish (rehearsal) and a successful image", job.If)
	}
	for name := range channelInputs {
		if job.With[name] == "" {
			t.Errorf("publish-registry is not given %s", name)
		}
	}
	var built, attached, attested bool
	for _, s := range wf.Jobs["build"].Steps {
		built = built || strings.Contains(s.Run, "scripts/build-mcpb.sh")
		if strings.Contains(s.Run, "gh release upload") && strings.Contains(s.Run, "dist/assets/*.mcpb") {
			attached = s.If == "env.REHEARSAL != 'true'"
		}
		if s.With["subject-path"] == "dist/assets/*.mcpb" {
			attested = s.If == "env.REHEARSAL != 'true'"
		}
	}
	if !built || !attached || !attested {
		t.Errorf("build job: bundles built %v, attached to the draft outside a rehearsal %v, attested %v", built, attached, attested)
	}
}

// TestPrivacyPage_Text_IsPRIVACYmd keeps the site's English privacy page the
// same text as PRIVACY.md (the Claude Desktop extension links the file).
func TestPrivacyPage_Text_IsPRIVACYmd(t *testing.T) {
	policy, err := os.ReadFile(filepath.Join(root, "PRIVACY.md"))
	if err != nil {
		t.Fatal(err)
	}
	page, err := os.ReadFile(filepath.Join(root, "site", "src", "content", "docs", "privacy.md"))
	if err != nil {
		t.Fatal(err)
	}
	_, body, ok := strings.Cut(string(policy), "\n\n")
	if !ok || !strings.HasSuffix(string(page), body) {
		t.Error("site/src/content/docs/privacy.md does not end with PRIVACY.md's text (after its title)")
	}
	var m struct {
		Privacy []string `json:"privacy_policies"`
	}
	readJSON(t, "mcpb/manifest.json", &m)
	if !slices.Contains(m.Privacy, "https://github.com/jmrplens/arcane-mcp/blob/main/PRIVACY.md") {
		t.Error("the extension manifest does not link PRIVACY.md")
	}
}
