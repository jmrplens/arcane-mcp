// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestRun_Repository_Clean(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := run(filepath.Join("..", ".."), true, &out, &errOut); code != 0 {
		t.Fatalf("exit %d\n%s", code, errOut.String())
	}
	if !strings.Contains(out.String(), "buttons and mcp.json agree") {
		t.Errorf("output %q", out.String())
	}
}

var goodArgs = []string{"run", "-i", "--rm", "-e", "ARCANE_URL", "-e", "ARCANE_API_KEY", image}

func vscodeConfig() map[string]any {
	return map[string]any{
		"command": "docker", "args": goodArgs,
		"env": map[string]string{"ARCANE_URL": "${input:url}", "ARCANE_API_KEY": "${input:key}"},
	}
}

func vscodeInputs() []map[string]any {
	return []map[string]any{
		{"id": "url", "type": "promptString"},
		{"id": "key", "type": "promptString", "password": true},
	}
}

func plainConfig() map[string]any {
	return map[string]any{
		"command": "docker", "args": goodArgs,
		"env": map[string]string{"ARCANE_URL": "https://arcane.example.com", "ARCANE_API_KEY": "YOUR_ARCANE_API_KEY"},
	}
}

func vscodeButton(t *testing.T, cfg map[string]any) string {
	t.Helper()
	return vscodeButtonWith(t, cfg, vscodeInputs())
}

// vscodeButtonWith writes the VS Code form: the server entry in config, the
// prompts in a top-level inputs parameter (nil: none).
func vscodeButtonWith(t *testing.T, cfg map[string]any, inputs []map[string]any) string {
	t.Helper()
	b, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	link := "https://insiders.vscode.dev/redirect/mcp/install?name=arcane"
	if inputs != nil {
		in, marshalErr := json.Marshal(inputs)
		if marshalErr != nil {
			t.Fatal(marshalErr)
		}
		link += "&amp;inputs=" + url.QueryEscape(string(in))
	}
	return `<a href="` + link + `&amp;config=` + url.QueryEscape(string(b)) + `">x</a>`
}

// rawButton writes an install URL with the payload as given.
func rawButton(endpoint, name, payload string) string {
	return `<a href="https://` + endpoint + `?name=` + name + `&amp;config=` + url.QueryEscape(payload) + `">x</a>`
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func cursorButton(t *testing.T, cfg map[string]any) string {
	t.Helper()
	b, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return `<a href="https://cursor.com/install-mcp?name=arcane&amp;config=` + url.QueryEscape(base64.StdEncoding.EncodeToString(b)) + `">x</a>`
}

// repo writes a minimal repository: server.json, a config source that reads
// the variables, mcp.json and a README with the given body.
func repo(t *testing.T, readme string, mcpArgs []string) string {
	t.Helper()
	dir := t.TempDir()
	write := func(rel, content string) {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, rel)), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, rel), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("server.json", `{"packages":[
		{"registryType":"oci","identifier":"ghcr.io/jmrplens/arcane-mcp:0.1.0@sha256:00","environmentVariables":[{"name":"ARCANE_URL"},{"name":"ARCANE_API_KEY"},{"name":"ARCANE_MCP_READ_ONLY"}]},
		{"registryType":"mcpb","identifier":"https://github.com/jmrplens/arcane-mcp/releases/download/v0.1.0/arcane-mcp-linux.mcpb"}]}`)
	write("internal/config/config.go", `package config
var names = []string{"ARCANE_URL", "ARCANE_API_KEY", "ARCANE_MCP_READ_ONLY"}`)
	write("internal/config/config_test.go", `package config // "ARCANE_TEST_ONLY"`)
	m, err := json.Marshal(map[string]any{"mcpServers": map[string]any{"arcane": map[string]any{"type": "stdio", "command": "docker", "args": mcpArgs}}})
	if err != nil {
		t.Fatal(err)
	}
	write("mcp.json", string(m))
	write("README.md", readme)
	return dir
}

var goodMCPArgs = []string{"run", "-i", "--rm", "-e", "ARCANE_URL", "-e", "ARCANE_API_KEY", "-e", "ARCANE_MCP_READ_ONLY", image}

func TestAudit_Cases(t *testing.T) {
	with := func(mutate func(map[string]any)) map[string]any {
		c := plainConfig()
		mutate(c)
		return c
	}
	vs := func(mutate func(map[string]any)) map[string]any {
		c := vscodeConfig()
		mutate(c)
		return c
	}
	cases := []struct {
		name, readme string
		mcp          []string
		want         string
	}{
		{"clean", vscodeButton(t, vscodeConfig()) + "\n" + cursorButton(t, plainConfig()) + "\n[d](https://github.com/jmrplens/arcane-mcp/releases/latest/download/arcane-mcp-linux.mcpb)", goodMCPArgs, ""},
		{"wrong image", cursorButton(t, with(func(c map[string]any) {
			c["args"] = []string{"run", "-i", "--rm", "-e", "ARCANE_URL", "-e", "ARCANE_API_KEY", "ghcr.io/other/arcane-mcp:latest"}
		})), goodMCPArgs, "runs the image"},
		{"undeclared variable", cursorButton(t, with(func(c map[string]any) {
			c["args"] = []string{"run", "-i", "--rm", "-e", "ARCANE_URL", "-e", "ARCANE_API_KEY", "-e", "ARCANE_TEST_ONLY", image}
			c["env"] = map[string]string{"ARCANE_URL": "https://arcane.example.com", "ARCANE_API_KEY": "YOUR_ARCANE_API_KEY", "ARCANE_TEST_ONLY": "x"}
		})), goodMCPArgs, "does not read"},
		{"missing required", cursorButton(t, with(func(c map[string]any) {
			c["args"] = []string{"run", "-i", "--rm", "-e", "ARCANE_URL", image}
			c["env"] = map[string]string{"ARCANE_URL": "https://arcane.example.com"}
		})), goodMCPArgs, "does not forward ARCANE_API_KEY"},
		{"env mismatch", cursorButton(t, with(func(c map[string]any) { c["env"] = map[string]string{"ARCANE_URL": "https://arcane.example.com"} })), goodMCPArgs, "env sets"},
		{"real key", cursorButton(t, with(func(c map[string]any) {
			c["env"] = map[string]string{"ARCANE_URL": "https://arcane.example.com", "ARCANE_API_KEY": "arc_live"}
		})), goodMCPArgs, "placeholder"},
		{"unmasked key", vscodeButtonWith(t, vscodeConfig(), []map[string]any{{"id": "url", "type": "promptString"}, {"id": "key", "type": "promptString"}}), goodMCPArgs, "not masked"},
		{"masked url", vscodeButtonWith(t, vscodeConfig(), []map[string]any{{"id": "url", "type": "promptString", "password": true}, {"id": "key", "type": "promptString", "password": true}}), goodMCPArgs, "only the key is secret"},
		{"inputs nested in config", vscodeButtonWith(t, vs(func(c map[string]any) { c["inputs"] = vscodeInputs() }), nil), goodMCPArgs, "nests inputs in config"},
		{"no inputs at all", vscodeButtonWith(t, vscodeConfig(), nil), goodMCPArgs, "no promptString input"},
		{"wrong name", rawButton("cursor.com/install-mcp", "gitlab", base64.StdEncoding.EncodeToString([]byte(mustJSON(t, plainConfig())))), goodMCPArgs, `named "gitlab"`},
		{"unknown endpoint", rawButton("cursor.com/other-path", "arcane", mustJSON(t, plainConfig())), goodMCPArgs, "not an install endpoint"},
		{"inputs on cursor", strings.Replace(cursorButton(t, plainConfig()), "name=arcane", "name=arcane&amp;inputs=%5B%5D", 1), goodMCPArgs, "only VS Code reads"},
		{"mcpb from another repository", cursorButton(t, plainConfig()) + "\n[d](https://github.com/someone/arcane-mcp/releases/latest/download/arcane-mcp-linux.mcpb)", goodMCPArgs, "is not a download from"},
		{"value instead of prompt", vscodeButton(t, vs(func(c map[string]any) {
			c["env"] = map[string]string{"ARCANE_URL": "https://x", "ARCANE_API_KEY": "${input:key}"}
		})), goodMCPArgs, "not a prompt"},
		{"unknown input", vscodeButton(t, vs(func(c map[string]any) {
			c["env"] = map[string]string{"ARCANE_URL": "${input:nope}", "ARCANE_API_KEY": "${input:key}"}
		})), goodMCPArgs, "no promptString input"},
		{"inputs nested outside VS Code", cursorButton(t, with(func(c map[string]any) { c["inputs"] = []map[string]any{{"id": "a"}} })), goodMCPArgs, "nests inputs in config"},
		{"other command", cursorButton(t, with(func(c map[string]any) { c["command"] = "npx" })), goodMCPArgs, "want docker"},
		{"bad prefix", cursorButton(t, with(func(c map[string]any) { c["args"] = []string{"run", image} })), goodMCPArgs, "must start with run -i --rm"},
		{"dangling -e", cursorButton(t, with(func(c map[string]any) {
			c["args"] = []string{"run", "-i", "--rm", "-e", "ARCANE_URL", "-e", "ARCANE_API_KEY", "-x", image}
		})), goodMCPArgs, "not an -e NAME pair"},
		{"arguments differ", cursorButton(t, plainConfig()) + "\n" + cursorButton(t, with(func(c map[string]any) {
			c["args"] = []string{"run", "-i", "--rm", "-e", "ARCANE_API_KEY", "-e", "ARCANE_URL", image}
		})), goodMCPArgs, "runs"},
		{"unknown bundle", cursorButton(t, plainConfig()) + "\n[d](https://github.com/jmrplens/arcane-mcp/releases/latest/download/arcane-mcp-plan9.mcpb)", goodMCPArgs, "does not declare as a bundle"},
		{"mcp.json short", cursorButton(t, plainConfig()), goodArgs, "mcp.json: forwards"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			problems, _, err := audit(repo(t, c.readme, c.mcp))
			if err != nil {
				t.Fatal(err)
			}
			got := strings.Join(problems, "\n")
			if c.want == "" && got != "" || c.want != "" && !strings.Contains(got, c.want) {
				t.Errorf("problems:\n%s\nwant %q", got, c.want)
			}
		})
	}
}

func TestAudit_Errors(t *testing.T) {
	if _, _, err := audit(repo(t, "no buttons here", goodMCPArgs)); err == nil || !strings.Contains(err.Error(), "no install buttons") {
		t.Errorf("no buttons: %v", err)
	}
	if _, _, err := audit(repo(t, rawButton("cursor.com/install-mcp", "arcane", mustJSON(t, plainConfig())), goodMCPArgs)); err == nil || !strings.Contains(err.Error(), "not base64 JSON") {
		t.Errorf("plain JSON to Cursor: %v", err)
	}
	if _, _, err := audit(repo(t, rawButton("lmstudio.ai/install-mcp", "arcane", "%zz"+strings.Repeat("x", 40)), goodMCPArgs)); err == nil || !strings.Contains(err.Error(), "not base64 JSON") {
		t.Errorf("garbage to LM Studio: %v", err)
	}
	if _, _, err := audit(repo(t, rawButton("kiro.dev/launch/mcp/add", "arcane", base64.StdEncoding.EncodeToString([]byte(mustJSON(t, plainConfig())))), goodMCPArgs)); err == nil || !strings.Contains(err.Error(), "not percent-encoded JSON") {
		t.Errorf("base64 to Kiro: %v", err)
	}
	notEntry := base64.StdEncoding.EncodeToString([]byte(`{"args": "not a list", "padding": "xxxxxxxxxxxxxxxx"}`))
	if _, _, err := audit(repo(t, rawButton("cursor.com/install-mcp", "arcane", notEntry), goodMCPArgs)); err == nil || !strings.Contains(err.Error(), "not a client entry") {
		t.Errorf("not a client entry: %v", err)
	}
	if _, _, err := audit(t.TempDir()); err == nil {
		t.Error("a root without server.json passed")
	}
	dir := repo(t, cursorButton(t, plainConfig()), goodMCPArgs)
	if err := os.WriteFile(filepath.Join(dir, "mcp.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	problems, _, err := audit(dir)
	if err != nil || len(problems) == 0 || !strings.Contains(problems[0], "mcp.json") {
		t.Errorf("a broken mcp.json: %v %v", err, problems)
	}
}

// The repository files the audit reads, each broken in turn: an error for
// what stops it, a problem for what it can still judge.
func TestAudit_RepositoryShapes(t *testing.T) {
	good := cursorButton(t, plainConfig())
	tests := []struct {
		name    string
		mutate  func(t *testing.T, dir string)
		wantErr string
		want    string
	}{
		{name: "server.json not JSON", mutate: func(t *testing.T, dir string) {
			t.Helper()
			writeFile(t, dir, "server.json", "{")
		}, wantErr: "server.json: unexpected end"},
		{name: "no internal/config", mutate: func(t *testing.T, dir string) {
			t.Helper()
			if err := os.RemoveAll(filepath.Join(dir, "internal")); err != nil {
				t.Fatal(err)
			}
		}, wantErr: "internal/config: "},
		{name: "no mcp.json", mutate: func(t *testing.T, dir string) {
			t.Helper()
			if err := os.Remove(filepath.Join(dir, "mcp.json")); err != nil {
				t.Fatal(err)
			}
		}, want: "mcp.json: open "},
		{name: "mcp.json with a second server", mutate: func(t *testing.T, dir string) {
			t.Helper()
			writeFile(t, dir, "mcp.json", mustJSON(t, map[string]any{"mcpServers": map[string]any{
				"arcane": map[string]any{"type": "stdio", "command": "docker", "args": goodMCPArgs},
				"other":  map[string]any{"type": "stdio", "command": "docker", "args": goodMCPArgs},
			}}))
		}, want: "mcp.json: want one stdio server, arcane, running docker"},
		{name: "mcp.json running another command", mutate: func(t *testing.T, dir string) {
			t.Helper()
			writeFile(t, dir, "mcp.json", mustJSON(t, map[string]any{"mcpServers": map[string]any{
				"arcane": map[string]any{"type": "stdio", "command": "npx", "args": goodMCPArgs},
			}}))
		}, want: "mcp.json: want one stdio server, arcane, running docker"},
		{name: "mcp.json with an http server", mutate: func(t *testing.T, dir string) {
			t.Helper()
			writeFile(t, dir, "mcp.json", mustJSON(t, map[string]any{"mcpServers": map[string]any{
				"arcane": map[string]any{"type": "http", "command": "docker", "args": goodMCPArgs},
			}}))
		}, want: "mcp.json: want one stdio server, arcane, running docker"},
		{name: "a bad button under node_modules is not read", mutate: func(t *testing.T, dir string) {
			t.Helper()
			writeFile(t, dir, "docs/node_modules/pkg/README.md", cursorButton(t, map[string]any{"command": "npx", "args": goodArgs}))
		}},
		{name: "a bad button under dist is not read", mutate: func(t *testing.T, dir string) {
			t.Helper()
			writeFile(t, dir, "site/src/dist/index.md", cursorButton(t, map[string]any{"command": "npx", "args": goodArgs}))
		}},
		{name: "a bad button under .astro is not read", mutate: func(t *testing.T, dir string) {
			t.Helper()
			writeFile(t, dir, "site/src/.astro/page.md", cursorButton(t, map[string]any{"command": "npx", "args": goodArgs}))
		}},
		{name: "an .mcpb outside a release is not a bundle link", mutate: func(t *testing.T, dir string) {
			t.Helper()
			writeFile(t, dir, "docs/bundle.md", "https://example.com/files/other.mcpb")
		}},
		{name: "a VS Code prompt that is no promptString", mutate: func(t *testing.T, dir string) {
			t.Helper()
			inputs := vscodeInputs()
			inputs[0]["type"] = "pickString"
			writeFile(t, dir, "docs/vscode.md", vscodeButtonWith(t, vscodeConfig(), inputs))
		}, want: `ARCANE_URL refers to "url", which is no promptString input`},
		{name: "a bad button in docs is read", mutate: func(t *testing.T, dir string) {
			t.Helper()
			writeFile(t, dir, "docs/install.md", cursorButton(t, map[string]any{"command": "npx", "args": goodArgs}))
		}, want: "want docker"},
		{name: "a bad button beside a file named dist is read", mutate: func(t *testing.T, dir string) {
			t.Helper()
			writeFile(t, dir, "docs/dist", "a file, not the build output")
			writeFile(t, dir, "docs/install.md", cursorButton(t, map[string]any{"command": "npx", "args": goodArgs}))
		}, want: "want docker"},
		{name: "VS Code inputs that are not JSON", mutate: func(t *testing.T, dir string) {
			t.Helper()
			b := strings.Replace(vscodeButton(t, vscodeConfig()), "&amp;inputs=", "&amp;inputs=%5Bnot-json", 1)
			writeFile(t, dir, "README.md", good+"\n"+b)
		}, want: "the inputs parameter is not a JSON array of inputs"},
		{name: "a percent-encoded payload cut short", mutate: func(t *testing.T, dir string) {
			t.Helper()
			writeFile(t, dir, "README.md", rawButton("kiro.dev/launch/mcp/add", "arcane", `{"command": "docker", "args": ["run", "-i"`))
		}, wantErr: "decodes to something that is not a client entry"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := repo(t, good, goodMCPArgs)
			tt.mutate(t, dir)
			problems, _, err := audit(dir)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			got := strings.Join(problems, "\n")
			if tt.want == "" && got != "" || tt.want != "" && !strings.Contains(got, tt.want) {
				t.Errorf("problems:\n%s\nwant %q", got, tt.want)
			}
		})
	}
}

// TestReadConfigSource_OnlyGoSources: the variables internal/config reads
// come from its Go sources, not its tests or other files.
func TestReadConfigSource_OnlyGoSources(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "config.go", "GO")
	writeFile(t, dir, "config_test.go", "TEST")
	writeFile(t, dir, "notes.txt", "TEXT")
	if got, err := readConfigSource(dir); err != nil || got != "GO" {
		t.Errorf("readConfigSource = %q, %v, want GO", got, err)
	}
}

// TestForwarded_Arguments: the docker arguments a button runs, judged
// against what server.json and internal/config declare.
func TestForwarded_Arguments(t *testing.T) {
	f := facts{
		declared: map[string]bool{"ARCANE_URL": true, "ARCANE_API_KEY": true, "EXTRA": true},
		read:     `"ARCANE_URL" "ARCANE_API_KEY"`,
		images:   map[string]bool{"ghcr.io/jmrplens/arcane-mcp": true},
	}
	pairs := []string{"-e", "ARCANE_URL", "-e", "ARCANE_API_KEY"}
	args := func(lead, middle []string, last string) []string {
		return append(append(append([]string{}, lead...), middle...), last)
	}
	run := []string{"run", "-i", "--rm"}
	tests := []struct {
		name string
		args []string
		want string // "" when the arguments are right
	}{
		{"right", args(run, pairs, image), ""},
		{"too few", []string{"run", "-i", image}, "must start with run -i --rm"},
		{"only the image", []string{"run", "-i", "--rm", image}, "does not forward ARCANE_URL"},
		{"another start", args([]string{"run", "--rm", "-i"}, pairs, image), "must start with run -i --rm"},
		{"another tag", args(run, pairs, "ghcr.io/jmrplens/arcane-mcp:v1"), `runs the image "ghcr.io/jmrplens/arcane-mcp:v1"`},
		{"an undeclared repository", args(run, pairs, "example.com/x"), `runs the image "example.com/x"`},
		{"-e without a name", args(run, append(slices.Clone(pairs), "-e"), image), `["-e"] is not an -e NAME pair`},
		{"not -e", args(run, append(slices.Clone(pairs), "-v", "x"), image), `["-v" "x"] is not an -e NAME pair`},
		{"undeclared", args(run, append(slices.Clone(pairs), "-e", "OTHER"), image), "forwards OTHER, which server.json does not declare"},
		{"not read", args(run, append(slices.Clone(pairs), "-e", "EXTRA"), image), "forwards EXTRA, which internal/config does not read"},
		{"a needed one missing", args(run, pairs[:2], image), "does not forward ARCANE_API_KEY"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, problems := forwarded(f, "x.md:1", tt.args)
			got := strings.Join(problems, "\n")
			if tt.want == "" && got != "" || tt.want != "" && !strings.Contains(got, tt.want) {
				t.Errorf("problems:\n%s\nwant %q", got, tt.want)
			}
		})
	}
}

func writeFile(t *testing.T, dir, rel, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, rel)), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, rel), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestRun_Verbose_ListsButtonsByFileThenLine: -v lists every button, those
// in folders below a scan root included, by file and then by line, whatever
// order the roots are walked in.
func TestRun_Verbose_ListsButtonsByFileThenLine(t *testing.T) {
	good := cursorButton(t, plainConfig())
	dir := repo(t, good, goodMCPArgs)
	writeFile(t, dir, "llms-install.md", good)
	// Two buttons on one line keep the order they are written in.
	writeFile(t, dir, "docs/guide/a.md", good+"\n\n"+vscodeButton(t, vscodeConfig())+" "+good)
	var out, errOut bytes.Buffer
	if code := run(dir, true, &out, &errOut); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	var where []string
	for line := range strings.Lines(out.String()) {
		if w, _, ok := strings.Cut(line, ") "); ok {
			where = append(where, w+")")
		}
	}
	want := []string{
		"README.md:1 (cursor.com)", "docs/guide/a.md:1 (cursor.com)", "docs/guide/a.md:3 (insiders.vscode.dev)",
		"docs/guide/a.md:3 (cursor.com)", "llms-install.md:1 (cursor.com)",
	}
	if !slices.Equal(where, want) {
		t.Errorf("buttons listed at %v, want %v", where, want)
	}
	if !strings.Contains(out.String(), ": 5 buttons") {
		t.Errorf("summary %q", out.String())
	}
}

// TestDecodeBase64_EachAlphabet: a payload in any of the four base64
// alphabets decodes to its JSON object, and one that decodes to something
// else in every alphabet is refused.
func TestDecodeBase64_EachAlphabet(t *testing.T) {
	const payload = `{"env": {"X": "~~~?>"}}` // encodes with + and / in the standard alphabets
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if got, err := decodeBase64(enc.EncodeToString([]byte(payload))); err != nil || got != payload {
			t.Errorf("decodeBase64 = %q, %v", got, err)
		}
	}
	if got, err := decodeBase64(base64.StdEncoding.EncodeToString([]byte("not an object"))); err == nil {
		t.Errorf("decodeBase64 of a non-object = %q", got)
	}
}

func TestRun_ExitCodes(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := run(t.TempDir(), false, &out, &errOut); code != 1 {
		t.Errorf("an empty root exited %d", code)
	}
	bad := repo(t, cursorButton(t, map[string]any{"command": "npx", "args": goodArgs}), goodMCPArgs)
	if code := run(bad, false, &out, &errOut); code != 1 || !strings.Contains(errOut.String(), "problem(s)") {
		t.Errorf("a bad button exited %d: %s", code, errOut.String())
	}
}
