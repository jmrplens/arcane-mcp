// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Command audit_package_names checks that no file tells a reader to install a
// package name this project does not publish.
//
// A registry hands a name to whoever claims it first, and the PyPI project
// arcane-mcp belongs to an unrelated project: a page that says `uvx
// arcane-mcp` runs someone else's code with the reader's Arcane API key in
// its environment. This audit reads the repository's text files, whatever
// their extension: those git tracks, and the new ones it would add
// (git ls-files), without the ones it ignores. It leaves out plan/ (a local,
// git-ignored working area), testdata directories, _test.go files, this
// command's own directory and files with a NUL byte. In them it finds the
// package names given to an installer or runner, by its command line or in a
// client entry, and the package names in registry URLs and badges:
//
//   - PyPI: uvx, uv tool run|install|upgrade, uv run's --with, uv pip
//     install, pipx run|install|upgrade|uninstall|reinstall, pip install,
//     the values of --from, --with and --spec, pypi.org and its shields.io
//     badge;
//   - NuGet: dnx, dotnet tool install|update|uninstall|exec, nuget.org, the
//     flat container, its badge and ~/.nuget/packages;
//   - npm: npx, npm install|i|add|exec|x, pnpm dlx|add, yarn dlx|add, bunx,
//     the values of -p and --package, npmjs.com, the registry and its badge;
//   - Homebrew (brew install) and winget (winget install|upgrade|show, and
//     the value of --id);
//   - container images on ghcr.io, docker.io, index.docker.io and quay.io.
//
// A command line ends with its line, or goes on where the line ends with a
// backslash (the // or # that opens a comment's next line is dropped). After
// an option this audit does not know, the next word may be the option's
// value or the package, so both it and the one after it are read as the
// package. A client entry is a "command" that is uvx, dnx, npx, bunx or
// pipx, with "args" the key right after it: JSON, TOML, or YAML with the
// list in brackets or one item a line. A quoted argument is one, with the
// commas and brackets in it.
//
// Not read: a command line split in any other way (PowerShell's backtick, a
// command and its arguments in one array), an entry whose args come before
// its command or after another key, what follows a bare --, and a name built
// from a variable.
//
// Every such name that contains "arcane" (an image: "arcane-mcp") must be one
// server.json declares: the PyPI distribution (compared the way PyPI
// normalises names), the NuGet tool and its runtime packages
// (<id>.<rid>), the npm launcher and its platform packages (<id>-<platform>),
// and the images; or the Homebrew tap formula and winget identifier, which
// server.json cannot carry. Names of other projects (twine, the MCP
// inspector, Arcane's own image) are not judged.
//
// server.json's own names must sit in a namespace the owner holds: npm's
// scope @jmrp.io/, the jmrplens namespace of the image registries, and, on
// PyPI and NuGet, which have none, the prefix jmrplens-.
//
//	go run ./cmd/audit_package_names        # make check
//	go run ./cmd/audit_package_names -v     # also list every name judged
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"iter"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
)

// The channels a name can belong to.
const (
	pypi   = "PyPI"
	nuget  = "NuGet"
	npm    = "npm"
	brew   = "Homebrew"
	winget = "winget"
	oci    = "OCI"
)

// The Homebrew formula and the winget identifier, which server.json has no
// entry for (scripts/update-homebrew-tap.sh and scripts/winget-manifests.sh
// write them).
const (
	tapFormula = "jmrplens/tap/arcane-mcp"
	wingetID   = "jmrplens.arcane-mcp"
)

// nugetRIDs and npmPlatforms are the six targets' suffixes of the runtime
// packages (scripts/build_nuget.py, scripts/build-npm.mjs).
var (
	nugetRIDs    = []string{"linux-x64", "linux-arm64", "osx-x64", "osx-arm64", "win-x64", "win-arm64"}
	npmPlatforms = []string{"linux-x64", "linux-arm64", "darwin-x64", "darwin-arm64", "win32-x64", "win32-arm64"}
)

// command is an installer or runner whose arguments name packages of ch.
type command struct {
	ch  string
	key string // a literal every match contains, tested before re
	re  *regexp.Regexp
	pos positionals
}

// positionals says which of a command's positional arguments are packages.
type positionals int

const (
	onlyFirst positionals = iota // uvx a: the rest is a's own
	every                        // pip install a b
	none                         // uv run a: a is a script or command
)

var commands = []command{
	{pypi, "uvx", regexp.MustCompile(`\buvx\b`), onlyFirst},
	{pypi, "uv", regexp.MustCompile(`\buv\s+tool\s+(?:run|install|upgrade)\b`), onlyFirst},
	{pypi, "uv", regexp.MustCompile(`\buv\s+run\b`), none},
	{pypi, "uv", regexp.MustCompile(`\buv\s+pip\s+install\b`), every},
	{pypi, "pipx", regexp.MustCompile(`\bpipx\s+run\b`), onlyFirst},
	{pypi, "pipx", regexp.MustCompile(`\bpipx\s+(?:install|upgrade|uninstall|reinstall)\b`), every},
	{pypi, "pip", regexp.MustCompile(`\bpip3?\s+install\b`), every},
	{nuget, "dnx", regexp.MustCompile(`\bdnx\b`), onlyFirst},
	{nuget, "dotnet", regexp.MustCompile(`\bdotnet\s+tool\s+(?:install|update|uninstall|exec)\b`), onlyFirst},
	{npm, "npx", regexp.MustCompile(`\bnpx\b`), onlyFirst},
	{npm, "bunx", regexp.MustCompile(`\bbunx\b`), onlyFirst},
	{npm, "npm", regexp.MustCompile(`\bnpm\s+(?:install|i|add|exec|x)\b`), every},
	{npm, "pnpm", regexp.MustCompile(`\bpnpm\s+(?:dlx|add)\b`), every},
	{npm, "yarn", regexp.MustCompile(`\byarn\s+(?:dlx|add)\b`), every},
	{brew, "brew", regexp.MustCompile(`\bbrew\s+install\b`), every},
	{winget, "winget", regexp.MustCompile(`\bwinget\s+(?:install|upgrade|show)\b`), onlyFirst},
}

// packageOptions take a package as their value and make the positional
// argument the command to run; addedOptions take packages (several with
// commas between them) installed beside the positional one; valueOptions
// take some other value, which is skipped; flagOptions take none. After an
// option in no list, the next word may be its value or the package.
var (
	packageOptions = map[string][]string{
		pypi:   {"--from", "--spec"},
		npm:    {"--package", "-p"},
		winget: {"--id"},
	}
	addedOptions = map[string][]string{
		pypi: {"--with"},
	}
	// localOptions make the runner use what is installed and never fetch:
	// `npx --no-install arcane-mcp` runs a launcher installed beside it.
	localOptions = map[string][]string{
		npm: {"--no-install", "--no"},
	}
	valueOptions = map[string][]string{
		pypi:   {"--python", "-p", "--index", "--index-url", "-i", "--extra-index-url", "--find-links", "-f", "-r", "--requirement", "-c", "--constraint", "--pip-args"},
		nuget:  {"--version", "--tool-path", "--source", "--add-source", "--configfile", "--framework", "-a", "--arch"},
		npm:    {"--registry"},
		winget: {"--source", "-s", "--version", "-v"},
	}
	flagOptions = map[string][]string{
		pypi:   {"--offline", "--isolated", "--upgrade", "-U", "--quiet", "-q", "--force", "--user", "--no-index", "--no-deps"},
		nuget:  {"--global", "-g", "--local", "--yes", "-y", "--prerelease"},
		npm:    {"--yes", "-y", "--global", "-g", "--offline", "--save-dev", "-D"},
		brew:   {"--formula"},
		winget: {"--exact", "-e", "--silent", "-h"},
	}
)

// urls find a package name in a registry address or badge.
var urls = []struct {
	ch  string
	key string
	re  *regexp.Regexp
}{
	{pypi, "pypi.org/", regexp.MustCompile(`pypi\.org/(?:project|pypi|simple)/([A-Za-z0-9._-]+)`)},
	{pypi, "shields.io/pypi/", regexp.MustCompile(`shields\.io/pypi/[a-z]+/([A-Za-z0-9._-]+)`)},
	{nuget, "nuget.org/packages/", regexp.MustCompile(`nuget\.org/packages/([A-Za-z0-9._-]+)`)},
	{nuget, "v3-flatcontainer/", regexp.MustCompile(`v3-flatcontainer/([A-Za-z0-9._-]+)`)},
	{nuget, "shields.io/nuget/", regexp.MustCompile(`shields\.io/nuget/[a-z]+/([A-Za-z0-9._-]+)`)},
	{nuget, ".nuget/packages/", regexp.MustCompile(`\.nuget/packages/([A-Za-z0-9._-]+)`)},
	{npm, "npmjs.com/package/", regexp.MustCompile(`npmjs\.com/package/(@[A-Za-z0-9._-]+/[A-Za-z0-9._-]+|[A-Za-z0-9._-]+)`)},
	{npm, "registry.npmjs.org/", regexp.MustCompile(`registry\.npmjs\.org/(@[A-Za-z0-9._-]+(?:/|%2[fF])[A-Za-z0-9._-]+|[A-Za-z0-9._-]+)`)},
	{npm, "shields.io/npm/", regexp.MustCompile(`shields\.io/npm/[a-z]+/(@[A-Za-z0-9._-]+/[A-Za-z0-9._-]+|[A-Za-z0-9._-]+)`)},
	{oci, ".io/", regexp.MustCompile(`\b((?:ghcr\.io|docker\.io|index\.docker\.io|quay\.io)/[a-z0-9._-]+(?:/[a-z0-9._-]+)+)`)},
}

// clientEntry is an MCP client entry that starts a runner: its arguments are
// read like the runner's command line. The first group is the runner, the
// second a list in brackets (JSON, TOML, YAML), the third YAML's list of one
// item a line. A quoted item is one argument whatever it holds: a comma or a
// bracket in it ends neither the item nor the list. listItem also matches a
// comment, and an item of itemLine ends at one.
var (
	clientEntry = regexp.MustCompile(`command["']?\s*[:=]\s*["']?(uvx|dnx|npx|bunx|pipx)\b["']?(?:[ \t]+#.*)?\s*,?\s*["']?args["']?\s*[:=]\s*(?:\[((?:` + quotedItem + `|[^\]])*)\]|(?:#.*)?((?:\n[ \t]*-[ \t]+.*)+))`)
	listItem    = regexp.MustCompile(quotedItem + `|(?:#|//).*|[^\s,"']+`)
	itemLine    = regexp.MustCompile(`\n[ \t]*-[ \t]+((?:[^\s#]|[ \t]+[^\s#]|#)*)`)
)

// quotedItem is a quoted string on one line.
const quotedItem = `"(?:[^"\\\n]|\\.)*"|'[^'\n]*'`

// excluded reports whether the file at the slash-separated path is one the
// audit does not judge: the local, git-ignored working area (whose notes quote
// old names on purpose), test data and tests, and this audit, whose tests spell
// refused names.
func excluded(rel string) bool {
	return strings.HasPrefix(rel, "plan/") || strings.HasPrefix(rel, "cmd/audit_package_names/") ||
		strings.Contains("/"+rel, "/testdata/") || strings.HasSuffix(rel, "_test.go")
}

func main() {
	root := flag.String("root", ".", "repository root, a git checkout")
	verbose := flag.Bool("v", false, "list every name judged")
	flag.Parse()
	os.Exit(run(context.Background(), *root, *verbose, os.Stdout, os.Stderr))
}

func run(ctx context.Context, root string, verbose bool, out, errOut io.Writer) int {
	problems, found, err := audit(ctx, root)
	if err != nil {
		_, _ = fmt.Fprintln(errOut, "audit_package_names:", err)
		return 1
	}
	if verbose {
		for _, f := range found {
			_, _ = fmt.Fprintf(out, "%s: %s %s\n", f.where, f.ch, f.name)
		}
	}
	if len(problems) > 0 {
		for _, p := range problems {
			_, _ = fmt.Fprintln(errOut, p)
		}
		_, _ = fmt.Fprintf(errOut, "audit_package_names: %d problem(s)\n", len(problems))
		return 1
	}
	_, _ = fmt.Fprintf(out, "audit_package_names: %d package names, every one published by this project\n", len(found))
	return 0
}

// ref is one package name found in a file.
type ref struct{ where, ch, name string }

// owned holds, per channel, the normalised names this project publishes.
type owned map[string]map[string]bool

func audit(ctx context.Context, root string) (problems []string, found []ref, err error) {
	own, problems, err := readOwned(root)
	if err != nil {
		return nil, nil, err
	}
	found, err = collect(ctx, root)
	if err != nil {
		return nil, nil, err
	}
	seen := map[string]bool{}
	for _, f := range found {
		seen[f.ch] = true
		if !own.publishes(f.ch, f.name) {
			problems = append(problems, fmt.Sprintf("%s: %s name %q is not one this project publishes (%s)", f.where, f.ch, f.name, strings.Join(names(own[f.ch]), ", ")))
		}
	}
	for _, ch := range []string{pypi, nuget, npm} {
		if !seen[ch] {
			return nil, nil, fmt.Errorf("no %s package name found; the audit is looking in the wrong place", ch)
		}
	}
	return problems, found, nil
}

// readOwned reads the published names from server.json.
func readOwned(root string) (owned, []string, error) {
	var sj struct {
		Packages []struct {
			RegistryType string `json:"registryType"`
			Identifier   string `json:"identifier"`
		} `json:"packages"`
	}
	b, err := os.ReadFile(filepath.Join(root, "server.json")) //nolint:gosec // repository file
	if err != nil {
		return nil, nil, fmt.Errorf("server.json: %w", err)
	}
	if jsonErr := json.Unmarshal(b, &sj); jsonErr != nil {
		return nil, nil, fmt.Errorf("server.json: %w", jsonErr)
	}
	var problems []string
	own := owned{pypi: {}, nuget: {}, npm: {}, oci: {}, brew: {tapFormula: true}, winget: {wingetID: true}}
	for _, p := range sj.Packages {
		if problem := namespaceProblem(p.RegistryType, p.Identifier); problem != "" {
			problems = append(problems, problem)
		}
		own.add(p.RegistryType, p.Identifier)
	}
	for _, ch := range []string{pypi, nuget, npm, oci} {
		if len(own[ch]) == 0 {
			return nil, nil, fmt.Errorf("server.json declares no %s package", ch)
		}
	}
	return own, problems, nil
}

// namespaceProblem says how a package of server.json is outside the owner's
// namespace in its registry, or "" when it is inside.
func namespaceProblem(registryType, identifier string) string {
	if want, ok := ownerPrefix[registryType]; ok && !strings.HasPrefix(strings.ToLower(identifier), want) {
		return fmt.Sprintf("server.json: the %s package %q is outside the owner's namespace: its name must start with %q", registryType, identifier, want)
	}
	if registryType == "oci" && !strings.Contains(identifier, "/jmrplens/") {
		return fmt.Sprintf("server.json: the image %q is outside the owner's namespace jmrplens", identifier)
	}
	return ""
}

// add records the names a package of server.json is published under: its
// own, and on NuGet and npm those of its runtime packages.
func (own owned) add(registryType, identifier string) {
	switch registryType {
	case "pypi":
		own[pypi][normalize(pypi, identifier)] = true
	case "nuget":
		own[nuget][normalize(nuget, identifier)] = true
		for _, rid := range nugetRIDs {
			own[nuget][normalize(nuget, identifier+"."+rid)] = true
		}
	case "npm":
		own[npm][identifier] = true
		for _, platform := range npmPlatforms {
			own[npm][identifier+"-"+platform] = true
		}
	case "oci":
		own[oci][imageRepo(identifier)] = true
	}
}

// ownerPrefix is the start every package name of server.json's registries
// must have. npm's scope and the images' namespace are the owner's; PyPI
// and NuGet have no namespaces, so the name carries the owner's prefix: the
// unprefixed arcane-mcp on PyPI belongs to an unrelated project, and on
// NuGet it was free for anyone to claim before the first push.
var ownerPrefix = map[string]string{
	"pypi":  "jmrplens-",
	"nuget": "jmrplens-",
	"npm":   "@jmrp.io/",
}

// ownTap is any tap of the owner's GitHub account: brew fetches
// jmrplens/<tap> from github.com/jmrplens/homebrew-<tap>, which nobody else
// can create (scripts/check-homebrew-formula.sh installs from a local
// jmrplens/local tap).
var ownTap = regexp.MustCompile(`^jmrplens/[a-z0-9-]+/arcane-mcp$`)

// publishes reports whether this project publishes the name on ch.
func (own owned) publishes(ch, name string) bool {
	if ch == brew {
		return ownTap.MatchString(strings.ToLower(name))
	}
	return own[ch][normalize(ch, name)]
}

// imageRepo is an image reference without its tag or digest.
func imageRepo(ref string) string {
	ref, _, _ = strings.Cut(ref, "@")
	if i := strings.LastIndex(ref, ":"); i > strings.LastIndex(ref, "/") {
		ref = ref[:i]
	}
	return strings.Replace(ref, "index.docker.io/", "docker.io/", 1)
}

// normalize is the form a registry compares names in: PyPI folds case and
// every run of -, _ and . into one -; NuGet and winget fold case.
func normalize(ch, name string) string {
	switch ch {
	case pypi:
		return pypiRun.ReplaceAllString(strings.ToLower(name), "-")
	case nuget, winget:
		return strings.ToLower(name)
	case oci:
		return imageRepo(name)
	}
	return name
}

var pypiRun = regexp.MustCompile(`[-_.]+`)

func names(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for n := range set {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// readFile is os.ReadFile; a test puts one that fails in its place (root
// reads a file whatever its mode).
var readFile = os.ReadFile

// collect returns the judged names of every file the audit reads. A path
// that is no regular file in the working tree (deleted and not committed
// yet, a symbolic link, a nested checkout) is skipped.
func collect(ctx context.Context, root string) ([]ref, error) {
	files, err := listFiles(ctx, root)
	if err != nil {
		return nil, err
	}
	var found []ref
	for _, rel := range files {
		if excluded(rel) {
			continue
		}
		p := filepath.Join(root, filepath.FromSlash(rel))
		if info, statErr := os.Lstat(p); statErr != nil || !info.Mode().IsRegular() {
			continue
		}
		data, readErr := readFile(p)
		if readErr != nil {
			return nil, fmt.Errorf("read %s: %w", rel, readErr)
		}
		if bytes.IndexByte(data, 0) >= 0 {
			continue
		}
		found = append(found, scanFile(rel, string(data))...)
	}
	return found, nil
}

// listFiles returns the files git tracks under root and the untracked ones
// it does not ignore, sorted, as slash-separated paths relative to root (the
// way every message names a file). A walk of the tree would also read
// ignored build output, such as the copies of llms.txt the site build makes.
func listFiles(ctx context.Context, root string) ([]string, error) {
	git, err := exec.LookPath("git")
	if err != nil {
		return nil, fmt.Errorf("find git: %w", err)
	}
	// #nosec G204 G702 -- the program is the absolute path just resolved, with fixed arguments and the directory this command was given
	cmd := exec.CommandContext(ctx, git, "-C", root, "ls-files", "-z", "--cached", "--others", "--exclude-standard", "--deduplicate")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git ls-files: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	files := strings.FieldsFunc(string(out), func(r rune) bool { return r == 0 })
	slices.Sort(files)
	return files, nil
}

// scanFile returns the judged names of one file: each line's commands and
// URLs, then each client entry's arguments.
func scanFile(rel, text string) []ref {
	var found []ref
	for number, line := range commandLines(text) {
		for _, f := range scanLine(line) {
			found = append(found, ref{fmt.Sprintf("%s:%d", rel, number), f.ch, f.name})
		}
	}
	for _, m := range clientEntry.FindAllStringSubmatchIndex(text, -1) {
		line := strings.Count(text[:m[0]], "\n") + 1
		for _, f := range scanCommands(entryCommand(text, m)) {
			found = append(found, ref{fmt.Sprintf("%s:%d", rel, line), f.ch, f.name})
		}
	}
	return found
}

// commandLines yields the lines of text, each with the number of its first
// line: one that ends with a backslash goes on in the next, whose comment
// marker is dropped.
func commandLines(text string) iter.Seq2[int, string] {
	return func(yield func(int, string) bool) {
		line, first, number := "", 1, 0
		for part := range strings.SplitSeq(text, "\n") {
			number++
			if number > first {
				part = commentMarker.ReplaceAllString(part, "")
			}
			before, goesOn := strings.CutSuffix(strings.TrimRight(part, "\r"), `\`)
			line += before
			if goesOn {
				line += " "
				continue
			}
			if !yield(first, line) {
				return
			}
			line, first = "", number+1
		}
		if line != "" {
			yield(first, line)
		}
	}
}

// commentMarker opens a comment's line in Go and JavaScript, or in shell,
// YAML and make.
var commentMarker = regexp.MustCompile(`^\s*(?://|#)`)

// entryCommand spells a client entry (a match of clientEntry in text) as
// the command line it runs, one word an argument: an argument with spaces
// (">=3.11, <3.14") loses them, so that it stays one.
func entryCommand(text string, m []int) string {
	words := []string{text[m[2]:m[3]]}
	add := func(item string) {
		words = append(words, strings.Join(strings.Fields(strings.Trim(item, `"'`)), ""))
	}
	if m[4] >= 0 {
		for _, item := range listItem.FindAllString(text[m[4]:m[5]], -1) {
			if !strings.HasPrefix(item, "#") && !strings.HasPrefix(item, "//") {
				add(item)
			}
		}
	} else {
		for _, item := range itemLine.FindAllStringSubmatch(text[m[6]:m[7]], -1) {
			add(item[1])
		}
	}
	return strings.Join(words, " ")
}

// scopeSlash decodes the slash of a scoped npm name in a registry URL.
var scopeSlash = strings.NewReplacer("%2F", "/", "%2f", "/")

// scanLine returns the judged names on one line.
// Every judged name contains "arcane", so a line without it has none, and
// the regular expressions are spared most of the repository. A name found
// twice on a line (pip install inside uv pip install) is reported once.
func scanLine(line string) []ref {
	if !strings.Contains(strings.ToLower(line), "arcane") {
		return nil
	}
	found := scanCommands(line)
	for _, u := range urls {
		if !strings.Contains(line, u.key) {
			continue
		}
		for _, m := range u.re.FindAllStringSubmatch(line, -1) {
			if name := scopeSlash.Replace(strings.TrimRight(m[1], ".")); judged(u.ch, name) {
				found = append(found, ref{ch: u.ch, name: name})
			}
		}
	}
	var once []ref
	for _, f := range found {
		if !slices.Contains(once, f) {
			once = append(once, f)
		}
	}
	return once
}

// scanCommands returns the judged package names of every command on a line.
func scanCommands(line string) []ref {
	var found []ref
	for _, c := range commands {
		if !strings.Contains(line, c.key) {
			continue
		}
		for _, loc := range c.re.FindAllStringIndex(line, -1) {
			for _, name := range packages(c, strings.Fields(line[loc[1]:])) {
				if name = stripVersion(c.ch, name); judged(c.ch, name) {
					found = append(found, ref{ch: c.ch, name: name})
				}
			}
		}
	}
	return found
}

// packages reads a command's arguments and returns the package names they
// give: the values of packageOptions and addedOptions, and the positional
// arguments c.pos counts, unless a package option made the positional
// argument the command to run. The word after an unknown option may be its
// value, so it does not stand for the first positional argument. A local
// option takes no name back that came before it.
func packages(c command, args []string) []string {
	r := argReader{pos: c.pos, byOption: c.pos == none}
	for i := 0; i < len(args); i++ {
		word, last := clean(args[i])
		if stopWords[word] {
			break
		}
		done := false
		switch {
		case word == "":
		case strings.HasPrefix(word, "-"):
			o := readOption(c.ch, word, args[i+1:])
			i += o.skip
			done = r.option(o)
		default:
			done = r.positional(word)
		}
		if last || done {
			break
		}
	}
	return r.names
}

// argReader is what packages has read of a command's arguments so far.
type argReader struct {
	pos        positionals
	names      []string // the packages named
	byOption   bool     // the positional argument is no package
	named      bool     // a positional argument was one
	maybeValue bool     // the next word may be the value of an unknown option
}

// option reads one option; done reports that no package can follow it.
func (r *argReader) option(o option) (done bool) {
	if o.local && !r.named {
		r.names = nil
		return true
	}
	r.byOption = r.byOption || o.pkg
	r.names = append(r.names, o.values...)
	r.maybeValue = o.unknown
	return o.last
}

// positional reads one positional argument; done reports that no package can
// follow it.
func (r *argReader) positional(word string) (done bool) {
	if !r.byOption {
		r.names, r.named = append(r.names, word), true
	}
	done = r.pos != every && !r.maybeValue
	r.maybeValue = false
	return done
}

// option is what an option of a command line gives.
type option struct {
	values  []string // the packages it names
	pkg     bool     // a package option (--from): the positional argument is no package
	local   bool     // the runner fetches nothing (npx --no-install)
	unknown bool     // in no list and without "=": the next word may be its value
	skip    int      // the arguments after it that are its value
	last    bool     // its value closed the command
}

// readOption reads the option word of a ch command; rest is what follows it.
func readOption(ch, word string, rest []string) option {
	flagName, value, hasValue := strings.Cut(word, "=")
	switch {
	case slices.Contains(localOptions[ch], flagName):
		return option{local: true}
	case slices.Contains(packageOptions[ch], flagName), slices.Contains(addedOptions[ch], flagName):
		o := option{pkg: slices.Contains(packageOptions[ch], flagName)}
		if !hasValue && len(rest) > 0 {
			value, o.last = clean(rest[0])
			o.skip = 1
		}
		o.values = strings.Split(value, ",")
		return o
	case !hasValue && slices.Contains(valueOptions[ch], flagName):
		return option{skip: 1}
	}
	return option{unknown: !hasValue && !slices.Contains(flagOptions[ch], flagName)}
}

// stopWords end a command's arguments.
var stopWords = map[string]bool{"|": true, "||": true, "&&": true, ";": true, "#": true, "--": true, ">": true, "<": true}

// clean strips the quoting and punctuation around a word; last reports that
// the word ends the command: it closed an inline code span or a quotation
// opened before it (a word quoted whole did not), or a semicolon follows it.
func clean(word string) (string, bool) {
	last := strings.Contains(word, "`") || strings.HasSuffix(word, ";") ||
		strings.Count(word, `"`)%2 == 1 || strings.Count(word, "'")%2 == 1
	// A Go or JSON string's escape (\n) ends the word: no name has a
	// backslash.
	word, _, _ = strings.Cut(word, `\`)
	word = strings.TrimLeft(word, "`\"'([{")
	return strings.TrimRight(word, "`\"'(),;:[]{}."), last
}

// judged reports whether a name is one this audit holds to the published
// set, after cutting a version off it: a name that looks like this project's.
func judged(ch, name string) bool {
	if name == "" || strings.ContainsAny(name, "$<{") {
		return false
	}
	switch ch {
	case oci:
		return strings.Contains(name[strings.LastIndex(name, "/")+1:], "arcane-mcp")
	default:
		return strings.Contains(strings.ToLower(name), "arcane")
	}
}

// stripVersion cuts a version or extras off a package name as each channel
// writes it: name==1.2.3, name[extra], name@1.2.3, @scope/name@1.2.3.
func stripVersion(ch, name string) string {
	switch ch {
	case pypi:
		if i := strings.IndexAny(name, "=<>!~[@;"); i > 0 {
			return name[:i]
		}
	case nuget, npm:
		if i := strings.LastIndex(name, "@"); i > 0 {
			return name[:i]
		}
	}
	return name
}
