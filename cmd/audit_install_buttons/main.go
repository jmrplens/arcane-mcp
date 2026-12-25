// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Command audit_install_buttons decodes every one-click install button and
// checks it against what the server really reads.
//
// A button's configuration travels inside its URL, so no text search finds a
// wrong variable or image in it. This audit parses every URL in README.md,
// docs/, llms-install.md and the site's sources, and reads each install
// button by the rules of its endpoint: VS Code's redirect
// (insiders.vscode.dev/redirect/mcp/install) and Kiro (kiro.dev/launch/mcp/add)
// take percent-encoded JSON, Cursor (cursor.com/install-mcp) and LM Studio
// (lmstudio.ai/install-mcp) base64; VS Code alone takes prompt definitions,
// from a top-level inputs parameter (the redirect forwards only name, config's
// fields and that parameter: inputs nested in config are dropped). It holds
// every button, and the Agent Plugins entry in mcp.json, to:
//
//   - a known endpoint, the name arcane, and the payload encoding that
//     endpoint reads;
//
//   - the command docker with `run -i --rm`, one `-e NAME` per forwarded
//     variable, and the image server.json declares (ghcr.io/jmrplens/arcane-mcp)
//     at :latest, last;
//
//   - variables that server.json declares and internal/config reads, the
//     required ones (ARCANE_URL, ARCANE_API_KEY) always among them, and an
//     env block that sets exactly the forwarded ones;
//
//   - in VS Code buttons, a top-level input for each variable,
//     ARCANE_API_KEY's masked (password: true) and ARCANE_URL's not; no inputs
//     nested in config anywhere, and none outside VS Code, where placeholders
//     stand in (YOUR_ARCANE_API_KEY);
//
//   - the same arguments in every button;
//
//   - .mcpb links that download from https://github.com/jmrplens/arcane-mcp/releases/
//     a bundle server.json declares.
//
//     go run ./cmd/audit_install_buttons        # make check
//     go run ./cmd/audit_install_buttons -v     # also list every button
package main

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
)

const image = "ghcr.io/jmrplens/arcane-mcp:latest"

// required are the variables a stdio server cannot start without.
var required = []string{"ARCANE_URL", "ARCANE_API_KEY"}

// placeholder is what a button without prompts writes for each variable.
var placeholder = map[string]string{"ARCANE_URL": "https://arcane.example.com", "ARCANE_API_KEY": "YOUR_ARCANE_API_KEY"}

type input struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Password bool   `json:"password"`
}

type config struct {
	Type    string            `json:"type"`
	Command string            `json:"command"`
	Args    []string          `json:"args"`
	Env     map[string]string `json:"env"`
	Inputs  []input           `json:"inputs"`
}

type button struct {
	file   string
	line   int
	where  string // file:line
	host   string
	cfg    config
	raw    string
	vscode bool
	issues []string
}

// anyURL finds URLs in Markdown, MDX, HTML and JSON; "&amp;" is unescaped
// before a URL is parsed, because the buttons sit in HTML inside Markdown.
var anyURL = regexp.MustCompile(`https://[^\s"'<>()\[\]{}]+`)

// clients maps each install endpoint (host and path) to how it takes the
// server entry: VS Code's redirect and Kiro read percent-encoded JSON, Cursor
// and LM Studio base64; VS Code alone reads prompt definitions, from a
// top-level inputs parameter (vscode.dev forwards nothing else: inputs nested
// in config are dropped on the redirect).
var clients = map[string]struct {
	base64, vscode bool
}{
	"insiders.vscode.dev/redirect/mcp/install": {vscode: true},
	"vscode.dev/redirect/mcp/install":          {vscode: true},
	"cursor.com/install-mcp":                   {base64: true},
	"lmstudio.ai/install-mcp":                  {base64: true},
	"kiro.dev/launch/mcp/add":                  {},
}

// releasePrefix is where every .mcpb download must point.
var releasePrefix = regexp.MustCompile(`^https://github\.com/jmrplens/arcane-mcp/releases/(?:latest/download|download/v\d+\.\d+\.\d+)/([A-Za-z0-9._-]+\.mcpb)$`)

var scanRoots = []string{"README.md", "llms-install.md", "docs", "site/src"}

var scanExt = map[string]bool{".md": true, ".mdx": true, ".astro": true, ".html": true, ".json": true}

// scanSkip are the directories of the site's packages and build output.
var scanSkip = map[string]bool{"node_modules": true, "dist": true, ".astro": true}

func main() {
	root := flag.String("root", ".", "repository root")
	verbose := flag.Bool("v", false, "list every button")
	flag.Parse()
	os.Exit(run(*root, *verbose, os.Stdout, os.Stderr))
}

func run(root string, verbose bool, out, errOut io.Writer) int {
	problems, buttons, err := audit(root)
	if err != nil {
		_, _ = fmt.Fprintln(errOut, "audit_install_buttons:", err)
		return 1
	}
	if verbose {
		for _, b := range buttons {
			_, _ = fmt.Fprintf(out, "%s (%s) %s\n", b.where, b.host, b.raw)
		}
	}
	if len(problems) > 0 {
		for _, p := range problems {
			_, _ = fmt.Fprintln(errOut, p)
		}
		_, _ = fmt.Fprintf(errOut, "audit_install_buttons: %d problem(s)\n", len(problems))
		return 1
	}
	_, _ = fmt.Fprintf(out, "audit_install_buttons: %d buttons and mcp.json agree with server.json and internal/config\n", len(buttons))
	return 0
}

// facts are what the buttons are held to, read from the repository.
type facts struct {
	declared map[string]bool // server.json's environment variables
	read     string          // internal/config's source
	images   map[string]bool // server.json's OCI repositories (no tag or digest)
	bundles  map[string]bool // server.json's .mcpb file names
}

func audit(root string) (problems []string, buttons []button, err error) {
	f, err := readFacts(root)
	if err != nil {
		return nil, nil, err
	}
	buttons, links, err := collect(root)
	if err != nil {
		return nil, nil, err
	}
	if len(buttons) == 0 {
		return nil, nil, errors.New("no install buttons found; the audit is looking in the wrong place")
	}
	var reference *button
	for i := range buttons {
		b := &buttons[i]
		problems = append(problems, checkButton(f, b)...)
		if reference == nil {
			reference = b
		} else if !slices.Equal(b.cfg.Args, reference.cfg.Args) {
			problems = append(problems, fmt.Sprintf("%s: the %s button runs %q, %s runs %q", b.where, b.host, b.cfg.Args, reference.where, reference.cfg.Args))
		}
	}
	for _, l := range links {
		m := releasePrefix.FindStringSubmatch(l.url)
		switch {
		case m == nil:
			problems = append(problems, fmt.Sprintf("%s: %s is not a download from https://github.com/jmrplens/arcane-mcp/releases/", l.where, l.url))
		case !f.bundles[m[1]]:
			problems = append(problems, fmt.Sprintf("%s: links %s, which server.json does not declare as a bundle", l.where, m[1]))
		}
	}
	problems = append(problems, checkMCPJSON(root, f)...)
	return problems, buttons, nil
}

func readFacts(root string) (facts, error) {
	var sj struct {
		Packages []struct {
			RegistryType string `json:"registryType"`
			Identifier   string `json:"identifier"`
			Env          []struct {
				Name string `json:"name"`
			} `json:"environmentVariables"`
		} `json:"packages"`
	}
	b, err := os.ReadFile(filepath.Join(root, "server.json")) //nolint:gosec // repository files
	if err != nil {
		return facts{}, fmt.Errorf("server.json: %w", err)
	}
	if jsonErr := json.Unmarshal(b, &sj); jsonErr != nil {
		return facts{}, fmt.Errorf("server.json: %w", jsonErr)
	}
	f := facts{declared: map[string]bool{}, images: map[string]bool{}, bundles: map[string]bool{}}
	for _, p := range sj.Packages {
		for _, e := range p.Env {
			f.declared[e.Name] = true
		}
		switch p.RegistryType {
		case "oci":
			f.images[strings.SplitN(strings.SplitN(p.Identifier, "@", 2)[0], ":", 2)[0]] = true
		case "mcpb":
			f.bundles[path.Base(p.Identifier)] = true
		}
	}
	src, err := readConfigSource(filepath.Join(root, "internal", "config"))
	if err != nil {
		return facts{}, err
	}
	f.read = src
	return f, nil
}

// readConfigSource concatenates internal/config's non-test Go files.
func readConfigSource(dir string) (string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", fmt.Errorf("internal/config: %w", err)
	}
	var b strings.Builder
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		data, readErr := os.ReadFile(filepath.Join(dir, e.Name())) //nolint:gosec // repository files
		if readErr != nil {
			return "", fmt.Errorf("internal/config: %w", readErr)
		}
		b.Write(data)
	}
	return b.String(), nil
}

// forwarded checks the docker arguments and returns the forwarded variables.
func forwarded(f facts, where string, args []string) (vars, problems []string) {
	if len(args) < 4 || !slices.Equal(args[:3], []string{"run", "-i", "--rm"}) {
		return nil, []string{fmt.Sprintf("%s: arguments %q must start with run -i --rm", where, args)}
	}
	last := args[len(args)-1]
	repo, _, _ := strings.Cut(last, ":")
	if last != image || !f.images[repo] {
		problems = append(problems, fmt.Sprintf("%s: runs the image %q, want %s (server.json declares %v)", where, last, image, keys(f.images)))
	}
	middle := args[3 : len(args)-1]
	for i := 0; i < len(middle); i += 2 {
		if middle[i] != "-e" || i+1 >= len(middle) {
			problems = append(problems, fmt.Sprintf("%s: %q is not an -e NAME pair", where, middle[i:]))
			break
		}
		name := middle[i+1]
		vars = append(vars, name)
		if !f.declared[name] {
			problems = append(problems, fmt.Sprintf("%s: forwards %s, which server.json does not declare", where, name))
		}
		if !strings.Contains(f.read, `"`+name+`"`) {
			problems = append(problems, fmt.Sprintf("%s: forwards %s, which internal/config does not read", where, name))
		}
	}
	for _, name := range required {
		if !slices.Contains(vars, name) {
			problems = append(problems, fmt.Sprintf("%s: does not forward %s, which the server needs", where, name))
		}
	}
	return vars, problems
}

func checkButton(f facts, b *button) []string {
	if b.cfg.Command != "docker" {
		return append(b.issues, fmt.Sprintf("%s: the %s button runs %q, want docker", b.where, b.host, b.cfg.Command))
	}
	vars, problems := forwarded(f, b.where, b.cfg.Args)
	problems = append(b.issues, problems...)
	if !sameSet(vars, keys(b.cfg.Env)) {
		problems = append(problems, fmt.Sprintf("%s: env sets %v but the arguments forward %v", b.where, keys(b.cfg.Env), vars))
	}
	if b.vscode {
		return append(problems, checkInputs(b)...)
	}
	for name, value := range b.cfg.Env {
		if want, ok := placeholder[name]; ok && value != want {
			problems = append(problems, fmt.Sprintf("%s: %s is %q, want the placeholder %q", b.where, name, value, want))
		}
	}
	return problems
}

// checkInputs holds a VS Code button's env to its inputs: every value is
// ${input:<id>} of a promptString input, the API key's masked and the URL's
// not.
func checkInputs(b *button) []string {
	var problems []string
	byID := map[string]input{}
	for _, in := range b.cfg.Inputs {
		byID[in.ID] = in
	}
	ref := regexp.MustCompile(`^\$\{input:([A-Za-z0-9_]+)\}$`)
	for name, value := range b.cfg.Env {
		m := ref.FindStringSubmatch(value)
		if m == nil {
			problems = append(problems, fmt.Sprintf("%s: %s is %q, not a prompt (${input:...})", b.where, name, value))
			continue
		}
		in, ok := byID[m[1]]
		switch {
		case !ok || in.Type != "promptString":
			problems = append(problems, fmt.Sprintf("%s: %s refers to %q, which is no promptString input", b.where, name, m[1]))
		case name == "ARCANE_API_KEY" && !in.Password:
			problems = append(problems, b.where+": the ARCANE_API_KEY prompt is not masked (password: true)")
		case name != "ARCANE_API_KEY" && in.Password:
			problems = append(problems, fmt.Sprintf("%s: the %s prompt is masked; only the key is secret", b.where, name))
		}
	}
	return problems
}

// checkMCPJSON holds the Agent Plugins entry to the same rules (it forwards
// every variable server.json declares, not only the required ones).
func checkMCPJSON(root string, f facts) []string {
	var doc struct {
		MCPServers map[string]config `json:"mcpServers"`
	}
	b, err := os.ReadFile(filepath.Join(root, "mcp.json")) //nolint:gosec // repository files
	if err != nil {
		return []string{fmt.Sprintf("mcp.json: %v", err)}
	}
	if jsonErr := json.Unmarshal(b, &doc); jsonErr != nil {
		return []string{fmt.Sprintf("mcp.json: %v", jsonErr)}
	}
	server, ok := doc.MCPServers["arcane"]
	if !ok || len(doc.MCPServers) != 1 || server.Type != "stdio" || server.Command != "docker" {
		return []string{"mcp.json: want one stdio server, arcane, running docker"}
	}
	vars, problems := forwarded(f, "mcp.json", server.Args)
	if !sameSet(vars, keys(f.declared)) {
		problems = append(problems, fmt.Sprintf("mcp.json: forwards %v, server.json declares %v", vars, keys(f.declared)))
	}
	return problems
}

type link struct{ where, url string }

func collect(root string) ([]button, []link, error) {
	var buttons []button
	var links []link
	for _, r := range scanRoots {
		b, l, err := collectUnder(root, r)
		if err != nil {
			return nil, nil, err
		}
		buttons, links = append(buttons, b...), append(links, l...)
	}
	sort.SliceStable(buttons, func(i, j int) bool {
		if buttons[i].file != buttons[j].file {
			return buttons[i].file < buttons[j].file
		}
		return buttons[i].line < buttons[j].line
	})
	return buttons, links, nil
}

// collectUnder reads one of scanRoots, where the repository has it: the file
// itself, whatever its extension, or every file under the directory that has
// one of scanExt's and is not in one of scanSkip's.
func collectUnder(root, r string) (buttons []button, links []link, err error) {
	start := filepath.Join(root, r)
	info, err := os.Stat(start)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, fmt.Errorf("scan %s: %w", r, err)
	}
	err = filepath.WalkDir(start, func(p string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case d.IsDir() && p != start && scanSkip[d.Name()]:
			return fs.SkipDir
		case d.IsDir(), info.IsDir() && !scanExt[strings.ToLower(filepath.Ext(p))]:
			return nil
		}
		b, l, scanErr := scan(root, p)
		buttons, links = append(buttons, b...), append(links, l...)
		return scanErr
	})
	if err != nil {
		return nil, nil, fmt.Errorf("scan %s: %w", r, err)
	}
	return buttons, links, nil
}

func scan(root, p string) ([]button, []link, error) {
	data, err := os.ReadFile(p) //nolint:gosec // repository files
	if err != nil {
		return nil, nil, fmt.Errorf("read %s: %w", p, err)
	}
	text := string(data)
	rel, _ := filepath.Rel(root, p)
	rel = filepath.ToSlash(rel)
	var buttons []button
	var links []link
	for _, m := range anyURL.FindAllStringIndex(text, -1) {
		line := strings.Count(text[:m[0]], "\n") + 1
		where := fmt.Sprintf("%s:%d", rel, line)
		raw := strings.ReplaceAll(text[m[0]:m[1]], "&amp;", "&")
		u, parseErr := url.Parse(raw)
		if parseErr != nil {
			continue
		}
		if strings.HasSuffix(u.Path, ".mcpb") && strings.Contains(u.Path, "/releases/") {
			links = append(links, link{where: where, url: raw})
			continue
		}
		if !u.Query().Has("config") {
			continue
		}
		b, buttonErr := parseButton(where, u)
		if buttonErr != nil {
			return nil, nil, buttonErr
		}
		b.file, b.line = rel, line
		buttons = append(buttons, b)
	}
	return buttons, links, nil
}

// parseButton decodes one install URL by its endpoint's rules. A URL whose
// payload cannot be read at all is an error; one that breaks a rule of its
// endpoint is a button carrying problems, reported with the others.
func parseButton(where string, u *url.URL) (button, error) {
	q := u.Query()
	endpoint := u.Host + u.Path
	b := button{where: where, host: u.Host}
	client, known := clients[endpoint]
	if !known {
		b.issues = append(b.issues, fmt.Sprintf("%s: %s is not an install endpoint this audit knows (VS Code, Cursor, LM Studio, Kiro)", where, endpoint))
	}
	if q.Get("name") != "arcane" {
		b.issues = append(b.issues, fmt.Sprintf("%s: the %s button is named %q, want arcane", where, u.Host, q.Get("name")))
	}
	payload := q.Get("config")
	if client.base64 {
		decoded, err := decodeBase64(payload)
		if err != nil {
			return b, fmt.Errorf("%s: the %s button's config is not base64 JSON, which %s reads: %w", where, u.Host, endpoint, err)
		}
		payload = decoded
	} else if !strings.HasPrefix(strings.TrimSpace(payload), "{") {
		return b, fmt.Errorf("%s: the %s button's config is not percent-encoded JSON, which %s reads", where, u.Host, endpoint)
	}
	b.raw = payload
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(payload), &fields); err != nil {
		return b, fmt.Errorf("%s: the %s button decodes to something that is not a client entry: %w", where, u.Host, err)
	}
	if err := json.Unmarshal([]byte(payload), &b.cfg); err != nil {
		return b, fmt.Errorf("%s: the %s button decodes to something that is not a client entry: %w", where, u.Host, err)
	}
	if _, nested := fields["inputs"]; nested {
		b.issues = append(b.issues, fmt.Sprintf("%s: the %s button nests inputs in config, where no client reads them (VS Code takes a top-level inputs parameter)", where, u.Host))
		b.cfg.Inputs = nil
	}
	b.vscode = client.vscode
	if q.Has("inputs") {
		if !client.vscode {
			b.issues = append(b.issues, fmt.Sprintf("%s: the %s button declares inputs, which only VS Code reads", where, u.Host))
		} else if err := json.Unmarshal([]byte(q.Get("inputs")), &b.cfg.Inputs); err != nil {
			b.issues = append(b.issues, fmt.Sprintf("%s: the inputs parameter is not a JSON array of inputs: %v", where, err))
		}
	}
	return b, nil
}

func decodeBase64(s string) (string, error) {
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if d, err := enc.DecodeString(s); err == nil && strings.HasPrefix(strings.TrimSpace(string(d)), "{") {
			return string(d), nil
		}
	}
	return "", errors.New("no base64 alphabet gives a JSON object")
}

func keys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func sameSet(a, b []string) bool {
	x, y := slices.Clone(a), slices.Clone(b)
	sort.Strings(x)
	sort.Strings(y)
	return slices.Equal(x, y)
}
