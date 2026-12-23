// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/gitfixture"
)

func TestRun_Repository_Clean(t *testing.T) {
	root := filepath.Join("..", "..")
	if _, err := os.Lstat(filepath.Join(root, ".git")); err != nil {
		// The tree make coverage-mutants measures has none.
		t.Skip("not a git checkout:", err)
	}
	gitfixture.OwnRepository(t)
	var out, errOut bytes.Buffer
	if code := run(t.Context(), root, false, &out, &errOut); code != 0 {
		t.Fatalf("exit %d\n%s", code, errOut.String())
	}
	if !strings.Contains(out.String(), "every one published by this project") {
		t.Errorf("output %q", out.String())
	}
}

const goodServerJSON = `{"packages": [
  {"registryType": "oci", "identifier": "ghcr.io/jmrplens/arcane-mcp:1.2.3"},
  {"registryType": "oci", "identifier": "docker.io/jmrplens/arcane-mcp:1.2.3"},
  {"registryType": "npm", "identifier": "@jmrp.io/arcane-mcp"},
  {"registryType": "pypi", "identifier": "jmrplens-arcane-mcp"},
  {"registryType": "nuget", "identifier": "jmrplens-arcane-mcp"}
]}`

// goodPage names each channel once, the way the docs do, so a tree built
// from it passes; the tests add one line to it.
const goodPage = "uvx --from jmrplens-arcane-mcp arcane-mcp\n" +
	"dnx jmrplens-arcane-mcp\n" +
	"npx -y @jmrp.io/arcane-mcp\n"

// gitIn runs git in dir.
func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
}

// tree makes a git repository with server.json and the files given, none of
// them added to the index.
func tree(t *testing.T, serverJSON string, files map[string]string) string {
	t.Helper()
	gitfixture.Isolate(t)
	root := t.TempDir()
	gitIn(t, root, "init", "--quiet")
	write := func(rel, body string) {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("server.json", serverJSON)
	for rel, body := range files {
		write(rel, body)
	}
	return root
}

func runTree(t *testing.T, root string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code = run(t.Context(), root, false, &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestReadOption(t *testing.T) {
	for _, tc := range []struct {
		ch, word string
		rest     []string
		want     option
	}{
		{npm, "--no-install", []string{"x"}, option{local: true}},
		{pypi, "--no-install", []string{"x"}, option{unknown: true}},
		{pypi, "--no-install=x", []string{"x"}, option{}},
		{pypi, "--from", []string{"a`", "b"}, option{values: []string{"a"}, pkg: true, skip: 1, last: true}},
		{pypi, "--from", nil, option{values: []string{""}, pkg: true}},
		{pypi, "--from=a", []string{"b"}, option{values: []string{"a"}, pkg: true}},
		{pypi, "--with", []string{"a,b", "c"}, option{values: []string{"a", "b"}, skip: 1}},
		{pypi, "--with=a", []string{"c"}, option{values: []string{"a"}}},
		{pypi, "--python", []string{"3.12"}, option{skip: 1}},
		{pypi, "--python=3.12", []string{"a"}, option{}},
		{pypi, "-q", []string{"a"}, option{}},
		{winget, "--id", []string{"a"}, option{values: []string{"a"}, pkg: true, skip: 1}},
	} {
		if got := readOption(tc.ch, tc.word, tc.rest); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("readOption(%s, %q, %q) = %+v, want %+v", tc.ch, tc.word, tc.rest, got, tc.want)
		}
	}
}

func TestRun_GoodTree(t *testing.T) {
	root := tree(t, goodServerJSON, map[string]string{"README.md": goodPage})
	code, out, errOut := runTree(t, root)
	// Three in README.md, and server.json's two images.
	if code != 0 || out != "audit_package_names: 5 package names, every one published by this project\n" {
		t.Fatalf("exit %d\nout %q\nerr %q", code, out, errOut)
	}
}

func TestRun_Verbose_ListsEveryName(t *testing.T) {
	root := tree(t, goodServerJSON, map[string]string{"README.md": goodPage})
	var out, errOut bytes.Buffer
	if code := run(t.Context(), root, true, &out, &errOut); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	want := "README.md:1: PyPI jmrplens-arcane-mcp\nREADME.md:2: NuGet jmrplens-arcane-mcp\nREADME.md:3: npm @jmrp.io/arcane-mcp\n"
	if !strings.HasPrefix(out.String(), want) {
		t.Errorf("output %q, want it to start with %q", out.String(), want)
	}
}

// TestRun_Attack_TheEarlierTree is the attack: the tree this audit was
// written for declared the PyPI and NuGet name arcane-mcp in server.json and
// told readers to run `uvx arcane-mcp` and `dnx arcane-mcp`. Every page
// agreed with server.json, so only the namespace rule catches server.json,
// and the pages are refused once it names the prefixed packages.
func TestRun_Attack_TheEarlierTree(t *testing.T) {
	old := strings.NewReplacer(`"pypi", "identifier": "jmrplens-arcane-mcp"`, `"pypi", "identifier": "arcane-mcp"`,
		`"nuget", "identifier": "jmrplens-arcane-mcp"`, `"nuget", "identifier": "arcane-mcp"`).Replace(goodServerJSON)
	oldPage := "uvx arcane-mcp\ndnx arcane-mcp\nnpx -y @jmrp.io/arcane-mcp\n"
	code, _, errOut := runTree(t, tree(t, old, map[string]string{"site/src/content/docs/install/pypi.md": oldPage}))
	if code != 1 {
		t.Fatalf("exit %d, want 1\n%s", code, errOut)
	}
	for _, want := range []string{
		`server.json: the pypi package "arcane-mcp" is outside the owner's namespace: its name must start with "jmrplens-"`,
		`server.json: the nuget package "arcane-mcp" is outside the owner's namespace: its name must start with "jmrplens-"`,
		"audit_package_names: 2 problem(s)",
	} {
		if !strings.Contains(errOut, want) {
			t.Errorf("stderr lacks %q:\n%s", want, errOut)
		}
	}
	code, _, errOut = runTree(t, tree(t, goodServerJSON, map[string]string{"site/src/content/docs/install/pypi.md": oldPage}))
	if code != 1 {
		t.Fatalf("exit %d, want 1\n%s", code, errOut)
	}
	for _, want := range []string{
		`site/src/content/docs/install/pypi.md:1: PyPI name "arcane-mcp" is not one this project publishes (jmrplens-arcane-mcp)`,
		`site/src/content/docs/install/pypi.md:2: NuGet name "arcane-mcp" is not one this project publishes (jmrplens-arcane-mcp, jmrplens-arcane-mcp.linux-arm64,`,
		"audit_package_names: 2 problem(s)",
	} {
		if !strings.Contains(errOut, want) {
			t.Errorf("stderr lacks %q:\n%s", want, errOut)
		}
	}
}

func TestRun_ServerJSONNamespaces(t *testing.T) {
	for _, tc := range []struct{ name, from, to, want string }{
		{"npm unscoped", `"@jmrp.io/arcane-mcp"`, `"arcane-mcp"`, `the npm package "arcane-mcp" is outside the owner's namespace: its name must start with "@jmrp.io/"`},
		{"npm other scope", `"@jmrp.io/arcane-mcp"`, `"@other/arcane-mcp"`, `the npm package "@other/arcane-mcp" is outside`},
		{"image elsewhere", `"docker.io/jmrplens/arcane-mcp:1.2.3"`, `"docker.io/other/arcane-mcp:1.2.3"`, `the image "docker.io/other/arcane-mcp:1.2.3" is outside the owner's namespace jmrplens`},
		{"nuget case", `"nuget", "identifier": "jmrplens-arcane-mcp"`, `"nuget", "identifier": "JMRPLENS-arcane-mcp"`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sj := strings.Replace(goodServerJSON, tc.from, tc.to, 1)
			page := goodPage
			if tc.want == "" {
				page = strings.Replace(page, "dnx jmrplens-arcane-mcp", "dnx JMRPLENS-arcane-mcp", 1)
			}
			code, _, errOut := runTree(t, tree(t, sj, map[string]string{"README.md": page + "docker pull " + strings.Trim(strings.Split(tc.to, ":")[0], `"`) + "\n"}))
			if tc.want == "" {
				if code != 0 {
					t.Fatalf("exit %d\n%s", code, errOut)
				}
				return
			}
			if code != 1 || !strings.Contains(errOut, "server.json: "+tc.want) {
				t.Fatalf("exit %d, stderr lacks %q:\n%s", code, tc.want, errOut)
			}
		})
	}
}

func TestRun_Errors(t *testing.T) {
	for _, tc := range []struct{ name, serverJSON, page, want string }{
		{"no server.json", "", goodPage, "server.json: open"},
		{"bad json", "{", goodPage, "server.json: unexpected end of JSON input"},
		{"no pypi", strings.Replace(goodServerJSON, `"pypi"`, `"mcpb"`, 1), goodPage, "server.json declares no PyPI package"},
		{"no nuget", strings.Replace(goodServerJSON, `"nuget"`, `"mcpb"`, 1), goodPage, "server.json declares no NuGet package"},
		{"no npm", strings.Replace(goodServerJSON, `"npm"`, `"mcpb"`, 1), goodPage, "server.json declares no npm package"},
		{"no oci", strings.ReplaceAll(goodServerJSON, `"oci"`, `"mcpb"`), goodPage, "server.json declares no OCI package"},
		{"no pypi name found", goodServerJSON, "dnx jmrplens-arcane-mcp\nnpx @jmrp.io/arcane-mcp\n", "no PyPI package name found; the audit is looking in the wrong place"},
		{"no nuget name found", goodServerJSON, "uvx jmrplens-arcane-mcp\nnpx @jmrp.io/arcane-mcp\n", "no NuGet package name found"},
		{"no npm name found", goodServerJSON, "uvx jmrplens-arcane-mcp\ndnx jmrplens-arcane-mcp\n", "no npm package name found"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := tree(t, tc.serverJSON, map[string]string{"README.md": tc.page})
			if tc.serverJSON == "" {
				if err := os.Remove(filepath.Join(root, "server.json")); err != nil {
					t.Fatal(err)
				}
			}
			code, out, errOut := runTree(t, root)
			if code != 1 || !strings.Contains(errOut, "audit_package_names: "+tc.want) || out != "" {
				t.Fatalf("exit %d\nout %q\nerr %q\nwant %q", code, out, errOut, tc.want)
			}
		})
	}
}

func TestRun_UnreadableFile(t *testing.T) {
	t.Cleanup(func() { readFile = os.ReadFile })
	readFile = func(p string) ([]byte, error) {
		if filepath.Base(p) == "b.md" {
			return nil, errors.New("denied")
		}
		return os.ReadFile(p)
	}
	root := tree(t, goodServerJSON, map[string]string{"README.md": goodPage, "a/b.md": "x"})
	code, _, errOut := runTree(t, root)
	if code != 1 || errOut != "audit_package_names: read a/b.md: denied\n" {
		t.Fatalf("exit %d\n%s", code, errOut)
	}
}

// TestTree_OtherRepositoryInTheEnvironment: with git's variables naming
// another repository, as in a git hook, the fixtures are still their own and
// the other repository's index is left alone.
func TestTree_OtherRepositoryInTheEnvironment(t *testing.T) {
	other := tree(t, goodServerJSON, nil)
	index := filepath.Join(other, ".git", "index")
	t.Setenv("GIT_DIR", filepath.Join(other, ".git"))
	t.Setenv("GIT_WORK_TREE", other)
	t.Setenv("GIT_INDEX_FILE", index)
	root := tree(t, goodServerJSON, map[string]string{"README.md": goodPage})
	gitIn(t, root, "add", "README.md")
	if _, err := os.Stat(index); err == nil {
		t.Error("the fixture's file went to the other repository's index")
	}
	if code, _, errOut := runTree(t, root); code != 0 {
		t.Errorf("exit %d\n%s", code, errOut)
	}
}

// TestRun_SkippedPlaces: what git ignores, the excluded places and binary
// files are not read, whatever they say.
func TestRun_SkippedPlaces(t *testing.T) {
	bad := "uvx arcane-mcp\n"
	files := map[string]string{
		"README.md": goodPage, ".gitignore": "node_modules/\n/site/public/llms.txt\n", "a/b.bin": "\x00\n" + bad, "a/c.bin": bad + "\x00",
	}
	for _, rel := range []string{
		"plan/notes.md", "x/testdata/a.md", "testdata/a.md", "site/node_modules/a/README.md", "site/public/llms.txt",
		".git/a.md", "cmd/audit_package_names/doc.md", "a/b_test.go",
	} {
		files[rel] = bad
	}
	if code, _, errOut := runTree(t, tree(t, goodServerJSON, files)); code != 0 {
		t.Fatalf("exit %d\n%s", code, errOut)
	}
}

// TestRun_EveryTextFile: a file git tracks or would add is read whatever its
// extension, or without one, and named by its slash-separated path. A path
// whose file is gone, and a symbolic link, are passed over.
func TestRun_EveryTextFile(t *testing.T) {
	read := []string{"Dockerfile", "a/Makefile.am", "docs/a.MD", "docs/plain", "docs/plan/a.md", "docs/testdata.md", "x.properties"}
	files := map[string]string{"README.md": goodPage, "gone.md": "uvx arcane-mcp\n"}
	for _, rel := range read {
		files[rel] = "RUN uvx arcane-mcp\n"
	}
	root := tree(t, goodServerJSON, files)
	gitIn(t, root, "add", "Dockerfile", "gone.md", "docs")
	if err := os.Remove(filepath.Join(root, "gone.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("missing", filepath.Join(root, "dangling.md")); err != nil {
		t.Log("no symbolic links here:", err)
	}
	code, _, errOut := runTree(t, root)
	if code != 1 || !strings.HasSuffix(errOut, fmt.Sprintf("audit_package_names: %d problem(s)\n", len(read))) {
		t.Fatalf("exit %d\n%s", code, errOut)
	}
	rest := errOut
	for _, rel := range read {
		_, after, ok := strings.Cut(rest, rel+`:1: PyPI name "arcane-mcp"`)
		if !ok {
			t.Fatalf("no problem in %s, or out of order:\n%s", rel, errOut)
		}
		rest = after
	}
}

// scanned runs scanFile on text and returns "channel name" per finding.
func scanned(t *testing.T, text string) []string {
	t.Helper()
	var out []string
	for _, f := range scanFile("f.md", text) {
		out = append(out, f.ch+" "+f.name)
	}
	return out
}

func TestScanFile_Commands(t *testing.T) {
	for _, tc := range []struct {
		line string
		want []string
	}{
		{"uvx arcane-mcp", []string{"PyPI arcane-mcp"}},
		{"`uvx arcane-mcp`", []string{"PyPI arcane-mcp"}},
		{"run `uvx arcane-mcp`, then", []string{"PyPI arcane-mcp"}},
		{"uvx arcane-mcp==1.2.3 --version", []string{"PyPI arcane-mcp"}},
		{"uvx arcane-mcp@latest", []string{"PyPI arcane-mcp"}},
		{"uvx 'arcane-mcp[cli]>=1'", []string{"PyPI arcane-mcp"}},
		{"uvx --from arcane-mcp arcane-mcp", []string{"PyPI arcane-mcp"}},
		{"uvx --from=arcane-mcp arcane-mcp", []string{"PyPI arcane-mcp"}},
		{"uvx --from jmrplens-arcane-mcp arcane-mcp", []string{"PyPI jmrplens-arcane-mcp"}},
		{"uvx --python 3.12 arcane-mcp", []string{"PyPI arcane-mcp"}},
		{"uvx --with arcane-mcp twine", []string{"PyPI arcane-mcp"}},
		{"uvx --offline --from dist/x.whl arcane-mcp", nil},
		{"uvx twine check arcane-mcp.whl", nil},
		{"uv tool install arcane-mcp", []string{"PyPI arcane-mcp"}},
		{"uv  tool   run arcane-mcp", []string{"PyPI arcane-mcp"}},
		{"uv tool upgrade arcane-mcp", []string{"PyPI arcane-mcp"}},
		{"uv pip install foo arcane-mcp", []string{"PyPI arcane-mcp"}},
		{"pipx install arcane-mcp", []string{"PyPI arcane-mcp"}},
		{"pipx run arcane-mcp", []string{"PyPI arcane-mcp"}},
		{"pipx run --spec arcane-mcp arcane-mcp", []string{"PyPI arcane-mcp"}},
		{"pipx run --spec jmrplens-arcane-mcp arcane-mcp", []string{"PyPI jmrplens-arcane-mcp"}},
		{"pip install -U arcane-mcp", []string{"PyPI arcane-mcp"}},
		{"pip3 install -r req.txt arcane-mcp", []string{"PyPI arcane-mcp"}},
		{"python -m pip install arcane_mcp", []string{"PyPI arcane_mcp"}},
		{"dnx arcane-mcp", []string{"NuGet arcane-mcp"}},
		{"dnx arcane-mcp@1.2.3 --yes", []string{"NuGet arcane-mcp"}},
		{"dnx --version 1.2.3 arcane-mcp", []string{"NuGet arcane-mcp"}},
		{"dotnet tool install -g arcane-mcp", []string{"NuGet arcane-mcp"}},
		{"dotnet tool install --global arcane-mcp --version 1.2.3", []string{"NuGet arcane-mcp"}},
		{"dotnet tool update -g jmrplens-arcane-mcp", []string{"NuGet jmrplens-arcane-mcp"}},
		{"npx arcane-mcp", []string{"npm arcane-mcp"}},
		{"npx -y arcane-mcp@1.2.3", []string{"npm arcane-mcp"}},
		{"npx -y @jmrp.io/arcane-mcp@1.2.3", []string{"npm @jmrp.io/arcane-mcp"}},
		{"npx -p arcane-mcp arcane-mcp", []string{"npm arcane-mcp"}},
		{"npx --package=@jmrp.io/arcane-mcp arcane-mcp", []string{"npm @jmrp.io/arcane-mcp"}},
		{"npx --offline --no-install arcane-mcp --version", nil},
		{"npx --no arcane-mcp", nil},
		{"npm exec --no arcane-a arcane-b", nil},
		{"npx -p arcane-a --no-install arcane-a", nil},
		{"npm install arcane-a \\\n  --no-install arcane-b", []string{"npm arcane-a", "npm arcane-b"}},
		{"bunx arcane-mcp", []string{"npm arcane-mcp"}},
		{"npm install -g arcane-mcp", []string{"npm arcane-mcp"}},
		{"npm i -g @jmrp.io/arcane-mcp @jmrp.io/arcane-mcp-linux-x64", []string{"npm @jmrp.io/arcane-mcp", "npm @jmrp.io/arcane-mcp-linux-x64"}},
		{"pnpm dlx arcane-mcp", []string{"npm arcane-mcp"}},
		{"yarn add arcane-mcp", []string{"npm arcane-mcp"}},
		{"brew install arcane-mcp", []string{"Homebrew arcane-mcp"}},
		{"brew install --formula jmrplens/local/arcane-mcp", []string{"Homebrew jmrplens/local/arcane-mcp"}},
		{"brew upgrade arcane-mcp", nil},
		{"winget install arcane-mcp", []string{"winget arcane-mcp"}},
		{"winget install --id jmrplens.arcane-mcp --exact", []string{"winget jmrplens.arcane-mcp"}},
		{"winget install -e --source winget --id jmrplens.arcane-mcp", []string{"winget jmrplens.arcane-mcp"}},
		{"uvx arcane-mcp | jq", []string{"PyPI arcane-mcp"}},
		{"uvx -- arcane-mcp", nil},
		{"uvx # arcane-mcp", nil},
		{"uvx ${PKG} arcane-mcp", nil},
		{"uvx <package>", nil},
		{"uvx {name}", nil},
		{"uvx twine", nil},
		{"uvx", nil},
		{"uvx --from", nil},
		{"use `uvx` with `arcane-mcp`", nil},
		{`"dnx jmrplens-arcane-mcp\n"`, []string{"NuGet jmrplens-arcane-mcp"}},
		{"(`brew install jmrplens/tap/arcane-mcp`)", []string{"Homebrew jmrplens/tap/arcane-mcp"}},
		{"winget install jmrplens.arcane-mcp.", []string{"winget jmrplens.arcane-mcp"}},
		{"uvxarcane arcane-mcp", nil},
		// The lines below name arcane so the line filter lets them through.
		{"arcane docs: uvx --from", nil},
		{"arcane docs: uvx --from=", nil},
		{"uvx --python=3.12 arcane-mcp", []string{"PyPI arcane-mcp"}},
		{"uvx --python=3.12 --from=arcane-mcp arcane-mcp", []string{"PyPI arcane-mcp"}},
		{"npm exec -p @jmrp.io/arcane-mcp arcane-mcp", []string{"npm @jmrp.io/arcane-mcp"}},
		{"npm exec --package=arcane-mcp -- arcane-mcp", []string{"npm arcane-mcp"}},
		{"pip install `arcane-mcp` jmrplens-arcane-mcp", []string{"PyPI arcane-mcp"}},
		{"Arcane: npx ARCANE-mcp", []string{"npm ARCANE-mcp"}},
		{"UVX arcane-mcp", nil},
		{"`uvx --from jmrplens-arcane-mcp` --with arcane-x", []string{"PyPI jmrplens-arcane-mcp"}},
		{"`uvx --python 3` --with arcane-x", []string{"PyPI arcane-x"}},
		// An option in no list: its value and the package are both read.
		{"uvx --color never arcane-mcp", []string{"PyPI arcane-mcp"}},
		{"uvx --color never arcane-a arcane-b", []string{"PyPI arcane-a"}},
		{"uvx --color=never arcane-a arcane-b", []string{"PyPI arcane-a"}},
		{"uvx --no-progress arcane-a --color never arcane-b", []string{"PyPI arcane-a", "PyPI arcane-b"}},
		{"uvx --isolated twine arcane-mcp", nil},
		{"uvx --no-progress -q arcane-a arcane-b", []string{"PyPI arcane-a"}},
		{"uvx --no-progress arcane-a arcane-b arcane-c", []string{"PyPI arcane-a", "PyPI arcane-b"}},
		{"uvx --color 'never' \"arcane-mcp\"", []string{"PyPI arcane-mcp"}},
		{"npx --cache /tmp/c -y arcane-mcp", []string{"npm arcane-mcp"}},
		{"npx --cache /tmp/c -p arcane-a arcane-b", []string{"npm arcane-a"}},
		{"dnx --verbosity quiet arcane-mcp", []string{"NuGet arcane-mcp"}},
		{"winget show --locale en-US arcane-mcp", []string{"winget arcane-mcp"}},
		// A package added beside the one to run.
		{"uvx --with twine arcane-mcp", []string{"PyPI arcane-mcp"}},
		{"uvx --with twine,arcane-a --from arcane-b arcane-c", []string{"PyPI arcane-a", "PyPI arcane-b"}},
		{"uvx --with 'x>=1,<2' arcane-mcp", []string{"PyPI arcane-mcp"}},
		{"uv run --with arcane-mcp server.py", []string{"PyPI arcane-mcp"}},
		{"uv run --with=arcane-mcp==1.2.3 -- arcane-mcp", []string{"PyPI arcane-mcp"}},
		{"uv run --python 3.12 --with twine --with arcane-a arcane-b --with arcane-c", []string{"PyPI arcane-a"}},
		{"uv run arcane-mcp", nil},
		// A semicolon ends a command, and so does an open quotation's end.
		{"pip install twine; echo arcane-mcp", nil},
		{"sh -c 'pip install twine' arcane-mcp", nil},
		{`sh -c "pip install twine" arcane-mcp`, nil},
		{`pip install "twine" "arcane-mcp"`, []string{"PyPI arcane-mcp"}},
		// A backslash carries the command to the next line.
		{"uvx \\\n  arcane-mcp", []string{"PyPI arcane-mcp"}},
		{"// uvx --from \\\n//   arcane-a \\\n//   arcane-b", []string{"PyPI arcane-a"}},
		{"uvx\n  arcane-mcp", nil},
	} {
		if got := scanned(t, tc.line); !slices.Equal(got, tc.want) {
			t.Errorf("%q: got %q, want %q", tc.line, got, tc.want)
		}
	}
}

func TestScanFile_URLs(t *testing.T) {
	for _, tc := range []struct {
		line string
		want []string
	}{
		{"https://pypi.org/project/arcane-mcp/", []string{"PyPI arcane-mcp"}},
		{"https://pypi.org/pypi/jmrplens-arcane-mcp/json", []string{"PyPI jmrplens-arcane-mcp"}},
		{"https://pypi.org/simple/arcane-mcp/", []string{"PyPI arcane-mcp"}},
		{"https://img.shields.io/pypi/v/arcane-mcp", []string{"PyPI arcane-mcp"}},
		{"https://www.nuget.org/packages/arcane-mcp.", []string{"NuGet arcane-mcp"}},
		{"https://api.nuget.org/v3-flatcontainer/jmrplens-arcane-mcp.linux-x64/index.json", []string{"NuGet jmrplens-arcane-mcp.linux-x64"}},
		{"https://img.shields.io/nuget/v/arcane-mcp", []string{"NuGet arcane-mcp"}},
		{"~/.nuget/packages/arcane-mcp.linux-x64/", []string{"NuGet arcane-mcp.linux-x64"}},
		{"https://www.npmjs.com/package/arcane-mcp", []string{"npm arcane-mcp"}},
		{"https://www.npmjs.com/package/@jmrp.io/arcane-mcp", []string{"npm @jmrp.io/arcane-mcp"}},
		{"https://registry.npmjs.org/@jmrp.io%2Farcane-mcp", []string{"npm @jmrp.io/arcane-mcp"}},
		{"https://registry.npmjs.org/arcane-mcp/latest", []string{"npm arcane-mcp"}},
		{"https://img.shields.io/npm/v/@jmrp.io/arcane-mcp", []string{"npm @jmrp.io/arcane-mcp"}},
		{"docker run ghcr.io/jmrplens/arcane-mcp:1.2.3", []string{"OCI ghcr.io/jmrplens/arcane-mcp"}},
		{"https://pypi.org/project/x/ uvx arcane-mcp https://pypi.org/project/arcane-mcp/", []string{"PyPI arcane-mcp"}},
		{"docker pull docker.io/someone/arcane-mcp", []string{"OCI docker.io/someone/arcane-mcp"}},
		{"ghcr.io/getarcaneapp/arcane:latest", nil},
		{"ghcr.io/jmrplens/arcane-mcp-tests/x", nil},
		{"https://pypi.org/project/twine/", nil},
		{"https://pypi.org/project/${NAME}/", nil},
	} {
		if got := scanned(t, tc.line); !slices.Equal(got, tc.want) {
			t.Errorf("%q: got %q, want %q", tc.line, got, tc.want)
		}
	}
}

func TestScanFile_ClientEntries(t *testing.T) {
	for _, tc := range []struct {
		text string
		want []string
	}{
		{`{"command": "uvx", "args": ["arcane-mcp"]}`, []string{"PyPI arcane-mcp"}},
		{"{\n  \"command\": \"uvx\",\n  \"args\": [\n    \"--from\",\n    \"jmrplens-arcane-mcp==1.2.3\",\n    \"arcane-mcp\"\n  ]\n}", []string{"PyPI jmrplens-arcane-mcp"}},
		{`{"command": "dnx", "args": ["arcane-mcp@1.2.3", "--yes"]}`, []string{"NuGet arcane-mcp"}},
		{`{"command": "npx", "args": ["-y", "@jmrp.io/arcane-mcp"]}`, []string{"npm @jmrp.io/arcane-mcp"}},
		{`{"command": "pipx", "args": ["run", "arcane-mcp"]}`, []string{"PyPI arcane-mcp"}},
		{"command = \"uvx\"\nargs = [\"arcane-mcp\"]", []string{"PyPI arcane-mcp"}},
		{`{"command": "docker", "args": ["run", "ghcr.io/jmrplens/arcane-mcp"]}`, []string{"OCI ghcr.io/jmrplens/arcane-mcp"}},
		{`{"command": "uvx", "args": ["twine"]}`, nil},
		{"command = 'uvx'\nargs = ['--from', 'arcane-a', 'arcane-b']", []string{"PyPI arcane-a"}},
		// YAML, one item a line or a list in brackets.
		{"command: uvx\nargs:\n  - arcane-mcp\n", []string{"PyPI arcane-mcp"}},
		{"  - command: \"npx\"  # runs it\n    args:  # the package\n    - -y\n    - 'arcane-a@1.2.3'  # pinned\n    - arcane-b\n", []string{"npm arcane-a"}},
		{"command: uvx\r\nargs:\r\n  - --from\r\n  - arcane-a\r\n  - arcane-b\r\n", []string{"PyPI arcane-a"}},
		{"command: dnx\nargs: [jmrplens-arcane-mcp, --yes]\n", []string{"NuGet jmrplens-arcane-mcp"}},
		{"command: uvx\nargs: [\n  --with, twine,\n  arcane-mcp,\n]\n", []string{"PyPI arcane-mcp"}},
		{"command: pipx\nargs:\n  - run\n  - arcane-mcp\nenv:\n  - arcane-x\n", []string{"PyPI arcane-mcp"}},
		{"command: uvx\nargs:\n  - \"arcane-a>=1, <2\"\n  - arcane-b\n", []string{"PyPI arcane-a"}},
		// A quoted argument is one, whatever it holds.
		{`{"command": "uvx", "args": ["--from", "mcp-proxy", "--with", "httpx,arcane-mcp", "mcp-proxy"]}`, []string{"PyPI arcane-mcp"}},
		{`{"command": "uvx", "args": ["--from=mcp-proxy", "--with=httpx,arcane-mcp", "mcp-proxy"]}`, []string{"PyPI arcane-mcp"}},
		{`{"command": "uvx", "args": ["--python", ">=3.11,<3.14", "arcane-mcp"]}`, []string{"PyPI arcane-mcp"}},
		{`{"command": "uvx", "args": ["--with", "httpx,rich", "arcane-mcp"]}`, []string{"PyPI arcane-mcp"}},
		{"command = 'uvx'\nargs = ['--python', '>=3.11, <3.14', 'arcane-mcp']", []string{"PyPI arcane-mcp"}},
		{"command = 'uvx'\nargs = [\"--python\", \">=3.11, <3.14\", \"arcane-mcp\"]", []string{"PyPI arcane-mcp"}},
		{"command: uvx\nargs: [--with, 'httpx,rich', arcane-mcp]\n", []string{"PyPI arcane-mcp"}},
		{"command: uvx\nargs: ['--from', 'proxy[a]', '--with', 'arcane-a', proxy]\n", []string{"PyPI arcane-a"}},
		{"command: uvx\nargs: [\"--from\", \"proxy[a]\", \"--with\", \"arcane-a\", proxy]\n", []string{"PyPI arcane-a"}},
		{"command: uvx\nargs:\n  - --with\n  - httpx,arcane-a\n  - --python\n  - '>=3.11, <3.14'\n  - arcane-b\n", []string{"PyPI arcane-a", "PyPI arcane-b"}},
		{"command: uvx\nargs:\n  - --python\n  - >=3.11, <3.14  # not 3.14\n  - arcane-b#x\n", []string{"PyPI arcane-b#x"}},
		// A comment in the list is no argument, nor is its apostrophe a quote.
		{"command = \"uvx\"\nargs = [\n  \"--from\", # don't drop it\n  \"arcane-a\",\n  \"arcane-b\"\n]", []string{"PyPI arcane-a"}},
		{"\"command\": \"uvx\",\n\"args\": [\n  \"--from\", // it's ours\n  \"arcane-a\",\n  \"arcane-b\"\n]", []string{"PyPI arcane-a"}},
		{"command = \"pipx\"\nargs = [\"install\", # 6\" wide\n  \"arcane-a\"]\nother = [\"arcane-b\"]", []string{"PyPI arcane-a"}},
		{"command = 'pipx'\nargs = ['install', # don't\n  'arcane-a']\nother = ['arcane-b']", []string{"PyPI arcane-a"}},
		{`{"command": "uvx",` + "\n" + `"args": ["--python", "x\",y", "arcane-a"]}`, []string{"PyPI arcane-a"}},
		{"command: uvx\nargs:\n  - --with\n  - httpx, arcane-a # ours\n  - twine\n", []string{"PyPI arcane-a"}},
		{"command: uvx\nargs:\n  - twine\nother:\n  - arcane-mcp\n", nil},
		{"command: uvxy\nargs:\n  - arcane-mcp\n", nil},
		{"command: docker\nargs:\n  - arcane-mcp\n", nil},
	} {
		got := scanned(t, tc.text)
		// A one-line entry is also read as a command line; keep one of each.
		got = slices.Compact(got)
		if !slices.Equal(got, tc.want) {
			t.Errorf("%q: got %q, want %q", tc.text, got, tc.want)
		}
	}
}

// TestScanFile_EveryMatch holds each search to every match on a line or in a
// file, not the first.
func TestScanFile_EveryMatch(t *testing.T) {
	for _, tc := range []struct {
		text string
		want []string
	}{
		{"uvx arcane-a; uvx arcane-b", []string{"PyPI arcane-a", "PyPI arcane-b"}},
		{"pypi.org/project/arcane-a/ and pypi.org/project/arcane-b/", []string{"PyPI arcane-a", "PyPI arcane-b"}},
		{"{\"command\": \"uvx\",\n\"args\": [\"arcane-a\"]}\n{\"command\": \"dnx\",\n\"args\": [\"arcane-b\"]}", []string{"PyPI arcane-a", "NuGet arcane-b"}},
	} {
		if got := scanned(t, tc.text); !slices.Equal(got, tc.want) {
			t.Errorf("%q: got %q, want %q", tc.text, got, tc.want)
		}
	}
}

func TestJudged(t *testing.T) {
	for _, tc := range []struct {
		ch, name string
		want     bool
	}{
		{oci, "arcane-mcp", true},
		{oci, "ghcr.io/x/arcane-mcp", true},
		{oci, "ghcr.io/arcane-mcp/x", false},
		{oci, "ghcr.io/x/arcane", false},
		{pypi, "ARCANE", true},
		{pypi, "arcan", false},
		{pypi, "", false},
		{pypi, "arcane-${X}", false},
		{pypi, "<arcane>", false},
		{pypi, "{arcane}", false},
	} {
		if got := judged(tc.ch, tc.name); got != tc.want {
			t.Errorf("judged(%s, %q) = %v, want %v", tc.ch, tc.name, got, tc.want)
		}
	}
}

func TestScanFile_LineNumbers(t *testing.T) {
	got := scanFile("a/b.md", "x\n\n{\"command\": \"uvx\",\n\"args\": [\"arcane-mcp\"]}\nuvx arcane-mcp\n")
	var where []string
	for _, f := range got {
		where = append(where, f.where)
	}
	if want := []string{"a/b.md:5", "a/b.md:3"}; !slices.Equal(where, want) {
		t.Errorf("got %q, want %q", where, want)
	}
}

func TestPublishes(t *testing.T) {
	own, problems, err := readOwned(tree(t, goodServerJSON, nil))
	if err != nil || len(problems) != 0 {
		t.Fatal(err, problems)
	}
	for _, tc := range []struct {
		ch, name string
		want     bool
	}{
		{pypi, "jmrplens-arcane-mcp", true},
		{pypi, "jmrplens_arcane_mcp", true},
		{pypi, "JMRPLENS.Arcane__MCP", true},
		{pypi, "arcane-mcp", false},
		{pypi, "jmrplens-arcane-mcp-extra", false},
		{nuget, "jmrplens-arcane-mcp", true},
		{nuget, "Jmrplens-Arcane-Mcp.Win-Arm64", true},
		{nuget, "jmrplens-arcane-mcp.linux-musl-x64", false},
		{nuget, "jmrplens_arcane_mcp", false},
		{nuget, "jmrplens.arcane-mcp", false},
		{npm, "@jmrp.io/arcane-mcp", true},
		{npm, "@jmrp.io/arcane-mcp-win32-arm64", true},
		{npm, "@jmrp.io/arcane-mcp-win-arm64", false},
		{npm, "@JMRP.IO/arcane-mcp", false},
		{npm, "arcane-mcp", false},
		{brew, "jmrplens/tap/arcane-mcp", true},
		{brew, "JMRPLENS/TAP/arcane-mcp", true},
		{brew, "jmrplens/local/arcane-mcp", true},
		{brew, "arcane-mcp", false},
		{brew, "someone/tap/arcane-mcp", false},
		{brew, "jmrplens/tap/arcane-mcp-x", false},
		{brew, "xjmrplens/tap/arcane-mcp", false},
		{winget, "jmrplens.arcane-mcp", true},
		{winget, "JMRPLENS.Arcane-MCP", true},
		{winget, "arcane-mcp", false},
		{oci, "ghcr.io/jmrplens/arcane-mcp", true},
		{oci, "ghcr.io/jmrplens/arcane-mcp:1.2.3", true},
		{oci, "ghcr.io/jmrplens/arcane-mcp@sha256:abc", true},
		{oci, "ghcr.io/jmrplens/arcane-mcp:1.2.3@sha256:abc", true},
		{oci, "index.docker.io/jmrplens/arcane-mcp", true},
		{oci, "docker.io/someone/arcane-mcp", false},
		{oci, "quay.io/jmrplens/arcane-mcp", false},
		{"other", "jmrplens-arcane-mcp", false},
	} {
		if got := own.publishes(tc.ch, tc.name); got != tc.want {
			t.Errorf("publishes(%s, %q) = %v, want %v", tc.ch, tc.name, got, tc.want)
		}
	}
}

func TestImageRepo(t *testing.T) {
	for in, want := range map[string]string{
		"ghcr.io/jmrplens/arcane-mcp":                   "ghcr.io/jmrplens/arcane-mcp",
		"ghcr.io/jmrplens/arcane-mcp:1":                 "ghcr.io/jmrplens/arcane-mcp",
		"localhost:5000/jmrplens/arcane-mcp":            "localhost:5000/jmrplens/arcane-mcp",
		"localhost:5000/jmrplens/arcane-mcp:1@sha256:a": "localhost:5000/jmrplens/arcane-mcp",
		"index.docker.io/jmrplens/arcane-mcp:1":         "docker.io/jmrplens/arcane-mcp",
		"arcane-mcp":                                    "arcane-mcp",
	} {
		if got := imageRepo(in); got != want {
			t.Errorf("imageRepo(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestStripVersion(t *testing.T) {
	for _, tc := range []struct{ ch, in, want string }{
		{pypi, "a==1", "a"},
		{pypi, "a[x]", "a"},
		{pypi, "a@1", "a"},
		{pypi, "a~=1", "a"},
		{pypi, "a!=1", "a"},
		{pypi, "a<2", "a"},
		{pypi, "a>1", "a"},
		{pypi, "a;python_version>'3'", "a"},
		{pypi, "=a", "=a"},
		{nuget, "a@1.2.3", "a"},
		{nuget, "@a", "@a"},
		{npm, "@s/a@1", "@s/a"},
		{npm, "@s/a", "@s/a"},
		{npm, "a@1", "a"},
		{brew, "a@1", "a@1"},
	} {
		if got := stripVersion(tc.ch, tc.in); got != tc.want {
			t.Errorf("stripVersion(%s, %q) = %q, want %q", tc.ch, tc.in, got, tc.want)
		}
	}
}

func TestNormalize(t *testing.T) {
	for _, tc := range []struct{ ch, in, want string }{
		{pypi, "A._-B", "a-b"},
		{nuget, "A.B", "a.b"},
		{winget, "A.B", "a.b"},
		{oci, "x/y:1", "x/y"},
		{npm, "@A/B", "@A/B"},
		{brew, "A/B", "A/B"},
	} {
		if got := normalize(tc.ch, tc.in); got != tc.want {
			t.Errorf("normalize(%s, %q) = %q, want %q", tc.ch, tc.in, got, tc.want)
		}
	}
}

func TestCollect_NoFileList(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing")
	found, err := collect(t.Context(), missing)
	if err == nil || !strings.HasPrefix(err.Error(), "git ls-files: exit status 128: fatal: ") || found != nil {
		t.Errorf("collect of a missing root = %v, %v", found, err)
	}
	t.Setenv("PATH", t.TempDir())
	if found, err = collect(t.Context(), "."); err == nil || !strings.HasPrefix(err.Error(), "find git: ") || found != nil {
		t.Errorf("collect without git = %v, %v", found, err)
	}
}

func TestCommandLines(t *testing.T) {
	type line struct {
		number int
		text   string
	}
	for _, tc := range []struct {
		text string
		want []line
	}{
		{"a\nb\n", []line{{1, "a"}, {2, "b"}, {3, ""}}},
		{"a \\\n  b\nc", []line{{1, "a    b"}, {3, "c"}}},
		{"a\\\r\nb\\\r\nc\r\nd", []line{{1, "a b c"}, {4, "d"}}},
		{"// a \\\n//   b\n// c", []line{{1, "// a     b"}, {3, "// c"}}},
		{"  # a \\\n  #   b", []line{{1, "  # a     b"}}},
		{"a\\", []line{{1, "a "}}},
		{"x\na\\", []line{{1, "x"}, {2, "a "}}},
	} {
		var got []line
		for number, text := range commandLines(tc.text) {
			got = append(got, line{number, text})
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%q: got %+v, want %+v", tc.text, got, tc.want)
		}
	}
	for number := range commandLines("a\nb") {
		if number != 1 {
			t.Fatal("the lines go on after the reader stopped")
		}
		break
	}
}
