// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

const sha = "3d3c42e5aac5ba805825da76410c181273ba90b1"

// goodDependabot is a dependabot.yml every rule accepts.
const goodDependabot = `version: 2
updates:
  - package-ecosystem: gomod
    directory: /
    cooldown:
      default-days: 7
      semver-major-days: 30
`

// writeFile writes body to root/rel, creating its directories.
func writeFile(t *testing.T, root, rel, body string) {
	t.Helper()
	path := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// repo lays out a repository with one workflow, a dependabot.yml and the
// given scripts, and returns its workflows directory.
func repo(t *testing.T, workflow, dependabot string, scripts map[string]string) string {
	t.Helper()
	root := t.TempDir()
	writeFile(t, root, ".github/workflows/w.yml", workflow)
	if dependabot != "" {
		writeFile(t, root, ".github/dependabot.yml", dependabot)
	}
	for name, body := range scripts {
		writeFile(t, root, name, body)
	}
	return filepath.Join(root, ".github", "workflows")
}

// audit runs every rule over one workflow under pol.
func audit(t *testing.T, workflow string, scripts map[string]string, pol policy) report {
	t.Helper()
	rep, err := auditRepo(repo(t, workflow, goodDependabot, scripts), pol)
	if err != nil {
		t.Fatal(err)
	}
	return rep
}

// rules returns "rule@line" for every finding.
func rules(fs []finding) []string {
	var out []string
	for _, f := range fs {
		out = append(out, fmt.Sprintf("%s@%03d", f.rule, f.line))
	}
	return out
}

func sameList(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestAuditPins_References_FlagsMovableOnes(t *testing.T) {
	doc := `name: x
on: push
jobs:
  call:
    uses: ./.github/workflows/ci.yml
  remote-call:
    uses: octo/repo/.github/workflows/w.yml@main
  steps:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@` + sha + ` # v7.0.1
      - uses: actions/checkout@` + sha + ` # v7
      - uses: github/codeql-action/init@` + sha + ` # v4.38.2
      - uses: actions/checkout@` + sha + `
      - uses: actions/checkout@` + sha + ` # latest
      - uses: actions/checkout@v5
      - uses: actions/checkout@` + sha[:7] + ` # v5
      - uses: ./local-action
      - uses: docker://alpine:3
      - uses: docker://alpine@sha256:` + strings.Repeat("a", 64) + `
      - uses: ${{ matrix.action }}
      - uses: [a]
      - uses: ""
      - name: a step that names uses in its text
        run: 'echo "uses: actions/checkout@v1"'
`
	var node yaml.Node
	if err := yaml.Unmarshal([]byte(doc), &node); err != nil {
		t.Fatal(err)
	}
	findings, n := auditPins("w.yml", &node)
	if n != 15 {
		t.Errorf("references = %d, want 15", n)
	}
	var lines []int
	for _, f := range findings {
		lines = append(lines, f.line)
		if f.rule != rulePin || !strings.HasPrefix(f.String(), "w.yml:") {
			t.Errorf("finding %v", f)
		}
		// A list and an empty text name no action, so there is no version
		// to ask for.
		if noRef := strings.HasSuffix(f.msg, ": not a plain reference"); noRef != (f.line >= 22) {
			t.Errorf("reason of line %d: %s", f.line, f.msg)
		}
	}
	want := []int{7, 14, 15, 16, 17, 19, 21, 22, 23}
	if len(lines) != len(want) {
		t.Fatalf("finding lines = %v, want %v", lines, want)
	}
	for i := range want {
		if lines[i] != want[i] {
			t.Fatalf("finding lines = %v, want %v", lines, want)
		}
	}
}

func TestAuditCheckouts_PersistCredentials(t *testing.T) {
	wf := `permissions: {}
jobs:
  safe:
    steps:
      - uses: actions/checkout@` + sha + ` # v7
        with:
          persist-credentials: false
  keeps:
    steps:
      - uses: actions/checkout@` + sha + ` # v7
      - uses: actions/checkout@` + sha + ` # v7
        with:
          persist-credentials: true
  pusher:
    steps:
      - uses: actions/checkout@` + sha + ` # v7
  other:
    steps:
      - uses: actions/setup-go@` + sha + ` # v7
        with:
          go-version-file: go.mod
`
	pol := policy{checkoutCredentials: map[string]string{"w.yml/pusher": "pushes tags"}}
	rep := audit(t, wf, nil, pol)
	if got, want := rules(rep.findings), []string{"checkout@010", "checkout@011"}; !sameList(got, want) {
		t.Errorf("findings %v, want %v\n%v", got, want, rep.findings)
	}
	if rep.checkouts != 4 {
		t.Errorf("checkouts = %d, want 4", rep.checkouts)
	}

	stale := policy{checkoutCredentials: map[string]string{"w.yml/pusher": "pushes tags", "w.yml/gone": "left over"}}
	rep = audit(t, wf, nil, stale)
	last := rep.findings[len(rep.findings)-1]
	if last.file != "policy.go" || !strings.Contains(last.msg, "w.yml/gone") || strings.Contains(last.String(), ":0:") {
		t.Errorf("stale exception not reported: %v", rep.findings)
	}
}

func TestAuditDependabot_Cooldowns(t *testing.T) {
	for _, c := range []struct {
		name, body string
		want       []string
	}{
		{"good", goodDependabot, nil},
		{"no updates", "version: 2\n", []string{"cooldown@001"}},
		{"empty", "", []string{"cooldown@001"}},
		{"updates not a list", "updates: npm\n", []string{"cooldown@001"}},
		{"an empty list of updates", "updates: []\n", []string{"cooldown@001"}},
		{"no cooldown", "updates:\n  - package-ecosystem: npm\n    directory: /site\n", []string{"cooldown@002"}},
		{"short", "updates:\n  - package-ecosystem: npm\n    cooldown:\n      default-days: 3\n", []string{"cooldown@004"}},
		{"not a number", "updates:\n  - package-ecosystem: npm\n    cooldown:\n      default-days: soon\n", []string{"cooldown@004"}},
		{"short semver key", "updates:\n  - package-ecosystem: npm\n    cooldown:\n      default-days: 7\n      semver-patch-days: 1\n      include:\n        - \"*\"\n", []string{"cooldown@005"}},
		{"keys that set no semver days", "updates:\n  - package-ecosystem: npm\n    cooldown:\n      default-days: 7\n      semver-major: 1\n      grace-days: 1\n", nil},
		{"semver only", "updates:\n  - package-ecosystem: npm\n    cooldown:\n      semver-major-days: 30\n", []string{"cooldown@004"}},
		{"cooldown not a mapping", "updates:\n  - package-ecosystem: npm\n    cooldown: 7\n", []string{"cooldown@002"}},
		{"directories", "updates:\n  - package-ecosystem: docker\n    directories:\n      - /\n      - /test\n", []string{"cooldown@002"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "dependabot.yml")
			writeFile(t, filepath.Dir(path), "dependabot.yml", c.body)
			findings, _, err := auditDependabot(path)
			if err != nil {
				t.Fatal(err)
			}
			if got := rules(findings); !sameList(got, c.want) {
				t.Errorf("findings %v, want %v\n%v", got, c.want, findings)
			}
			if c.name == "directories" && !strings.Contains(findings[0].msg, "docker in /, /test") {
				t.Errorf("label: %s", findings[0].msg)
			}
		})
	}

	findings, n, err := auditDependabot(filepath.Join(t.TempDir(), "dependabot.yml"))
	if err != nil || n != 0 || len(findings) != 1 || !strings.Contains(findings[0].msg, "no dependabot.yml") {
		t.Errorf("missing file: %v %d %v", findings, n, err)
	}
	broken := filepath.Join(t.TempDir(), "dependabot.yml")
	writeFile(t, filepath.Dir(broken), "dependabot.yml", "a: [")
	if _, _, err = auditDependabot(broken); err == nil {
		t.Error("parsed a broken dependabot.yml")
	}
	if _, _, err = auditDependabot(t.TempDir()); err == nil {
		t.Error("read a directory as dependabot.yml")
	}
}

func TestCredential_PermissionsAndSecrets(t *testing.T) {
	pol := policy{readOnlySecrets: map[string]string{"GITHUB_TOKEN": "permissions", "USER": "a name"}}
	for _, c := range []struct {
		name, wf, want string
	}{
		{"job write", "permissions: {}\njobs:\n  j:\n    permissions:\n      contents: write\n", "contents: write (job"},
		{"job id-token", "permissions: {}\njobs:\n  j:\n    permissions:\n      id-token: write\n      contents: read\n", "id-token: write"},
		{"workflow write", "permissions:\n  packages: write\njobs:\n  j:\n    steps: []\n", "packages: write (workflow"},
		{"job read overrides", "permissions:\n  packages: write\njobs:\n  j:\n    permissions:\n      contents: read\n", ""},
		{"attestations", "jobs:\n  j:\n    permissions:\n      attestations: write\n", "attestations: write"},
		{"write-all", "permissions: write-all\njobs:\n  j:\n    steps: []\n", "write-all"},
		{"read-all", "permissions: read-all\njobs:\n  j:\n    steps: []\n", ""},
		{"none set", "jobs:\n  j:\n    steps: []\n", "sets no permissions"},
		{"security-events write", "permissions: {}\njobs:\n  j:\n    permissions:\n      security-events: write\n", "security-events: write"},
		{"pull-requests write", "permissions: {}\njobs:\n  j:\n    permissions:\n      contents: read\n      pull-requests: write\n", "pull-requests: write"},
		{"only reads", "permissions: {}\njobs:\n  j:\n    permissions:\n      contents: read\n      pull-requests: read\n", ""},
		{"workflow env secret", "permissions:\n  contents: read\nenv:\n  NPM_TOKEN: ${{ secrets.NPM_TOKEN }}\njobs:\n  j:\n    steps: []\n", "secrets.NPM_TOKEN (workflow env"},
		{"workflow env read-only secret", "permissions:\n  contents: read\nenv:\n  T: ${{ secrets.GITHUB_TOKEN }}\njobs:\n  j:\n    steps: []\n", ""},
		{"read-only secrets", "permissions: {}\njobs:\n  j:\n    env:\n      T: ${{ secrets.GITHUB_TOKEN }}\n      U: ${{ secrets.USER }}\n", ""},
		{"write secret", "permissions: {}\njobs:\n  j:\n    steps:\n      - run: x\n        env:\n          T: ${{ secrets.DEPLOY_KEY }}\n", "secrets.DEPLOY_KEY"},
		{"every secret", "permissions: {}\njobs:\n  j:\n    env:\n      ALL: ${{ toJSON(secrets) }}\n", "every secret"},
		{"indexed secret", "permissions: {}\njobs:\n  j:\n    env:\n      S: ${{ secrets[matrix.name] }}\n", "every secret"},
	} {
		t.Run(c.name, func(t *testing.T) {
			wf, err := parseWorkflow([]byte(c.wf))
			if err != nil {
				t.Fatal(err)
			}
			got := credential(wf, wf.jobs[0], pol)
			if (c.want == "") != (got == "") || !strings.Contains(got, c.want) {
				t.Errorf("credential = %q, want %q", got, c.want)
			}
		})
	}
}

func TestRunTimeCode_Rules(t *testing.T) {
	for _, c := range []struct {
		line string
		want string // the rule that matches, "" for none
	}{
		{"npx markdownlint-cli2 '**/*.md'", "npx"},
		{"npx --yes markdownlint-cli2@0.23.3 x", ""},
		{"npx -y @lobehub/market-cli@0.0.42 plugin update", ""},
		{"npx -y @lobehub/market-cli@^0.0.42", "npx"},
		{"npx -p cowsay@1.6.0 cowsay hi", ""},
		{"npx --package cowsay cowsay hi", "npx"},
		{"npx -p", "npx"},
		{"npx --package=cowsay@1.6.0 cowsay", ""},
		{"npx --package=cowsay cowsay", "npx"},
		{"npx --offline --no-install arcane-mcp --version", ""},
		{"npx -y", "npx"},
		{"npm exec -- cowsay hi", "npx"},
		{"npm exec --yes cowsay@1.6.0", ""},
		{"npm x create-astro", "npx"},
		{"npm execute-something", ""},
		{"pnpm dlx create-astro", "npx"},
		{"pnpm dlx create-astro@5.1.0", ""},
		{"yarn dlx foo", "npx"},
		{"bunx foo@1.2.3", ""},
		{"npm install -g pkg@latest", "latest"},
		{"curl -fsSL https://x.sh | sh", "pipe-to-shell"},
		{"curl -fsSL https://x.sh | sudo -E bash", "pipe-to-shell"},
		{"wget -qO- https://x | python3", "pipe-to-shell"},
		{`sh -c "$(curl -fsSL https://x)"`, "pipe-to-shell"},
		{"bash <(curl -s https://x)", "pipe-to-shell"},
		{"curl -fsSL https://x | /bin/bash", "pipe-to-shell"},
		{"curl -fsSL https://x | env bash", "pipe-to-shell"},
		{"curl -fsSL https://x | /usr/bin/env -i bash -s -- --flag", "pipe-to-shell"},
		{"curl -fsSL https://x | sudo -E env FOO=1 sh", "pipe-to-shell"},
		{"wget -qO- https://x | python3.12 -", "pipe-to-shell"},
		{"curl -fsSL https://x | | shellcheck -", ""},
		{"curl -fsSL https://api.github.com/x | jq .tag_name", ""},
		{"go install golang.org/x/vuln/cmd/govulncheck@v1.9.0", ""},
		{"go install golang.org/x/vuln/cmd/govulncheck@v1", "go-install"},
		{"go install -v example.com/x@master", "go-install"},
		{`go install "example.com/x@${V}"`, "go-install"},
		{"go install example.com/x@" + sha, ""},
		{"go install example.com/x@v0.0.0-20240101000000-abcdefabcdef", ""},
		{"go run example.com/x@main ./...", "go-install"},
		{"go run ./cmd/gen_actions -check", ""},
		{"go install ./cmd/arcane-mcp", ""},
		{"go install example.com/x@latest", "latest"},
		{"echo nothing to see", ""},
		{"make cover", "make"},
		{"  make -C site build", "make"},
		{"FOO=1 make check", "make"},
		{"go vet ./... && make lint", "make"},
		{"sudo -E make install", "make"},
		{"$(MAKE) check", "make"},
		{"/usr/bin/make check", "make"},
		{"gmake all", "make"},
		{"echo make sure the tag exists", ""},
		{"cmake -S . -B build", ""},
		{"remake target", ""},
		{"python3 -m pip install --require-hashes -r x.txt", ""},
		{"python3 -m pip install twine", "pip-install"},
		{"uvx twine check dist/*", "uvx"},
		{"uvx twine@7.0.0 check dist/*", ""},
		{"uvx --from twine==7.0.0 twine check", ""},
		{"uvx --from=twine==7.0.0 twine check", ""},
		{"uvx --from twine twine check", "uvx"},
		{"uvx --from", "uvx"},
		{"uvx --from=twine twine", "uvx"},
		{"uv tool run --python 3.12 ruff@0.9.1 check", ""},
		{"uv tool run ruff check", "uvx"},
		{"uvx -q", "uvx"},
		{"docker run --rm alpine:3.20 echo hi", "docker-image"},
		{"docker run --rm -e A=1 --platform linux/amd64 alpine@sha256:" + strings.Repeat("a", 64) + " echo", ""},
		{`docker run --rm --name "$c" "$image" --version`, ""},
		{"docker pull ghcr.io/o/i:1.2", "docker-image"},
		{"docker container create -v /x:/y busybox", "docker-image"},
		{"docker image pull busybox@sha256:" + strings.Repeat("b", 64), ""},
		{"docker run --rm", ""},
		{"docker buildx imagetools inspect x:1", ""},
		{`sh -c "make release"`, "make"},
		{"bash -c 'make -C site build'", "make"},
		{"echo a b | xargs make", "make"},
		{"timeout 300 make check", "make"},
		{"timeout -k 5 300 make check", "make"},
		{"pip3 install -r requirements.txt", "pip-install"},
	} {
		var got []string
		for _, r := range runTimeCode {
			if r.match(c.line) {
				got = append(got, r.name)
			}
		}
		if (c.want == "" && len(got) > 0) || (c.want != "" && (len(got) != 1 || got[0] != c.want)) {
			t.Errorf("%q matched %v, want %q", c.line, got, c.want)
		}
	}
}

// imageRules returns "rule@line" for the image and cache findings of rep.
func imageRules(rep report) []string {
	var out []string
	for _, f := range rep.findings {
		if f.rule == ruleImage || f.rule == ruleCache {
			out = append(out, fmt.Sprintf("%s@%03d", f.rule, f.line))
		}
	}
	return out
}

func TestImagesAndCaches_CredentialedJobs(t *testing.T) {
	const digest = "@sha256:400a4873b838d1b89194d982c45e5fb3cda4593fbfd7e08a02e76b03b21166f0"
	wf := `permissions: {}
jobs:
  publish:
    permissions:
      packages: write
    container: node:24
    services:
      db:
        image: postgres:17` + digest + `
      cache: redis:8
    steps:
      - uses: docker/setup-qemu-action@` + sha + ` # v4
      - uses: docker/setup-qemu-action@` + sha + ` # v4
        with:
          image: tonistiigi/binfmt:qemu-v10.2.3
          cache-image: true
      - uses: docker/setup-qemu-action@` + sha + ` # v4
        with:
          image: docker.io/tonistiigi/binfmt:qemu-v10.2.3` + digest + `
          cache-image: false
      - uses: docker/setup-buildx-action@` + sha + ` # v4
      - uses: docker/setup-buildx-action@` + sha + ` # v4
        with:
          driver-opts: network=host
          cache-binary: false
      - uses: docker/setup-buildx-action@` + sha + ` # v4
        with:
          driver-opts: |
            network=host
            image=moby/buildkit:v0.34.1` + digest + `
          cache-binary: false
      - uses: docker/setup-buildx-action@` + sha + ` # v4
        with:
          driver: docker
          cache-binary: false
      - uses: pypa/gh-action-pypi-publish@` + sha + ` # v1
      - uses: actions/setup-go@` + sha + ` # v7
        with:
          go-version-file: go.mod
      - uses: actions/setup-go@` + sha + ` # v7
        with:
          go-version-file: go.mod
          cache: false
      - uses: actions/setup-node@` + sha + ` # v7
        with:
          node-version: 24.22.1
          cache: npm
          package-manager-cache: false
      - uses: actions/setup-node@` + sha + ` # v7
        with:
          node-version: 24.22.1
  read-only:
    permissions:
      contents: read
    container: node:24
    steps:
      - uses: docker/setup-qemu-action@` + sha + ` # v4
      - uses: pypa/gh-action-pypi-publish@` + sha + ` # v1
      - uses: actions/setup-go@` + sha + ` # v7
        with:
          go-version-file: go.mod
`
	rep := audit(t, wf, nil, policy{})
	want := []string{
		"image@006", // container: node:24
		"image@010", // service cache: redis:8 (db is pinned)
		"image@012", // qemu without image
		"cache@012", // ... and without cache-image: false
		"cache@013", // qemu with cache-image: true
		"image@015", // ... and its image by tag
		"image@021", // buildx without driver-opts
		"cache@021", // ... and without cache-binary: false
		"image@024", // driver-opts without image=
		"image@036", // pypa
		"cache@037", // setup-go without cache: false
		"cache@047", // setup-node cache: npm
		"cache@049", // setup-node without package-manager-cache: false
	}
	got := imageRules(rep)
	slices.Sort(got)
	slices.Sort(want)
	if !sameList(got, want) {
		t.Errorf("findings\n%q\nwant\n%q\n%v", got, want, rep.findings)
	}
}

func TestStepImage_Forms(t *testing.T) {
	for _, c := range []struct {
		image string
		ok    bool
	}{
		{"tonistiigi/binfmt@sha256:" + strings.Repeat("a", 64), true},
		{"docker.io/tonistiigi/binfmt:qemu-v10@sha256:" + strings.Repeat("0", 64), true},
		{"docker://ghcr.io/x/y@sha256:" + strings.Repeat("f", 64), true},
		{"tonistiigi/binfmt:latest", false},
		{"tonistiigi/binfmt@sha256:abc", false},
		{"tonistiigi/binfmt@sha256:" + strings.Repeat("A", 64), false},
		{"${{ env.IMAGE }}", false},
	} {
		if got := imageDigest.MatchString(c.image); got != c.ok {
			t.Errorf("imageDigest(%q) = %v, want %v", c.image, got, c.ok)
		}
	}
}

func TestGoReleaser_CommandsOfACredentialedStep(t *testing.T) {
	step := func(with string) string {
		return `permissions: {}
jobs:
  build:
    permissions:
      contents: write
    steps:
      - uses: goreleaser/goreleaser-action@` + sha + ` # v7
        with:
          version: 2.15.0
` + with
	}
	config := `before:
  hooks:
    - go mod download
    - curl -fsSL https://x | sh
    - cmd: go install example.com/x@main
builds:
  - hooks:
      pre: bash scripts/pre.sh
      post:
        - cmd: npx some-cli
signs:
  - cmd: cosign
    args: [sign-blob, --yes, "${artifact}"]
  - cmd: make
    args: [sign]
sboms:
  - cmd: syft
    args: [scan, "${artifact}"]
after:
  hooks: echo done
`
	scripts := map[string]string{
		".goreleaser.yml":      config,
		"scripts/pre.sh":       "go run example.com/tool@latest\n",
		"rel/custom.yml":       "before:\n  hooks:\n    - pip install twine\n",
		"bad/.goreleaser.yaml": "a: [",
	}
	for _, c := range []struct {
		name, with string
		want       []string
	}{
		{"default config", "", []string{
			".goreleaser.yml:4 pipe-to-shell", ".goreleaser.yml:5 go-install",
			".goreleaser.yml:10 npx", ".goreleaser.yml:14 make", "scripts/pre.sh:1 latest",
		}},
		{"--config", "          args: release --clean --config rel/custom.yml\n", []string{"rel/custom.yml:3 pip-install"}},
		{"-f=", "          args: release -f=rel/custom.yml\n", []string{"rel/custom.yml:3 pip-install"}},
		{"workdir", "          workdir: rel\n          args: release --config=custom.yml\n", []string{"rel/custom.yml:3 pip-install"}},
		{"missing", "          args: release --config nope.yml\n", []string{"w.yml:7 cannot be judged"}},
		{"no config at all", "          workdir: empty\n", []string{"w.yml:7 cannot be judged"}},
		{"unparsable", "          workdir: bad\n", []string{"w.yml:7 cannot be judged"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			rep := audit(t, step(c.with), scripts, policy{})
			var got []string
			for _, f := range rep.findings {
				if f.rule != ruleRunTimeCode {
					continue
				}
				tail := f.msg[strings.LastIndex(f.msg, "(")+1 : len(f.msg)-1]
				if strings.Contains(f.msg, "runs GoReleaser") {
					tail = "cannot be judged"
				}
				got = append(got, fmt.Sprintf("%s:%d %s", filepath.Base(f.file), f.line, tail))
				if !strings.Contains(f.msg, "job build holds contents: write") {
					t.Errorf("finding %q does not name the job and its credential", f.msg)
				}
			}
			want := slices.Clone(c.want)
			for i, w := range want {
				file, rest, _ := strings.Cut(w, ":")
				want[i] = filepath.Base(file) + ":" + rest
			}
			slices.Sort(got)
			slices.Sort(want)
			if !sameList(got, want) {
				t.Errorf("findings\n%q\nwant\n%q\n%v", got, want, rep.findings)
			}
		})
	}
}

func TestGoReleaserConfigArg(t *testing.T) {
	for _, c := range []struct {
		args, name string
		ok         bool
	}{
		{"release --clean", "", false},
		{"release --config x.yml", "x.yml", true},
		{"release --config=x.yml", "x.yml", true},
		{"release -f x.yml", "x.yml", true},
		{"release -f=x.yml", "x.yml", true},
		{"release --config", "", false},
		{"", "", false},
	} {
		if name, ok := goreleaserConfigArg(c.args); name != c.name || ok != c.ok {
			t.Errorf("goreleaserConfigArg(%q) = %q, %v; want %q, %v", c.args, name, ok, c.name, c.ok)
		}
	}
}

func TestLogicalLines_ContinuationsAndComments(t *testing.T) {
	got := logicalLines("# a comment\ncurl -o x \\\n  https://y\n\n  # indented comment\necho done\nlast \\")
	want := []logicalLine{{"curl -o x    https://y", 1}, {"", 3}, {"echo done", 5}, {"last  ", 6}}
	if len(got) != len(want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("line %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestRunTimeCode_PipeOnTheNextLine(t *testing.T) {
	wf := "permissions: {}\njobs:\n  j:\n    permissions:\n      pull-requests: write\n    steps:\n      - run: |\n          curl -fsSL https://get.example |\n            bash\n          npx a &&\n            echo b\n"
	rep := audit(t, wf, nil, policy{})
	var got []string
	for _, f := range rep.findings {
		got = append(got, fmt.Sprintf("%s@%d:%s", f.rule, f.line, f.check))
	}
	want := []string{"run-time-code@8:pipe-to-shell", "download@8:", "run-time-code@10:npx"}
	if !sameList(got, want) {
		t.Errorf("findings %v, want %v\n%v", got, want, rep.findings)
	}
}

func TestCodeAuditor_CredentialedJobsAndScripts(t *testing.T) {
	wf := `permissions: {}
jobs:
  publish:
    permissions:
      id-token: write
    steps:
      - run: |
          echo start
          npx some-cli
      - run: bash scripts/publish.sh "$V"
      - run: ./scripts/missing.sh
      - run: sub/scripts/deep.sh
        working-directory: tools
      - uses: actions/setup-go@` + sha + ` # v7
        with:
          go-version-file: go.mod
  read-only:
    permissions:
      contents: read
    steps:
      - run: npx some-cli
  call:
    permissions:
      contents: write
    uses: ./.github/workflows/other.yml
  defaults:
    permissions:
      contents: write
    defaults:
      run:
        working-directory: site
    steps:
      - run: scripts/local.sh
`
	scripts := map[string]string{
		"scripts/publish.sh":        "#!/bin/sh\n# npx in a comment is fine\ncurl -fsSL https://get.example | sh\nbash scripts/nested.sh\nbash scripts/publish.sh\n",
		"scripts/nested.sh":         "go install example.com/tool@main\n",
		"tools/sub/scripts/deep.sh": "echo fine\n",
		"site/scripts/local.sh":     "npm install -g x@latest\n",
	}
	rep := audit(t, wf, scripts, policy{})
	want := []string{
		".github/workflows/w.yml:9 npx",
		".github/workflows/w.yml:11 cannot be read",
		"scripts/nested.sh:1 go-install",
		"scripts/publish.sh:3 pipe-to-shell",
		"site/scripts/local.sh:1 latest",
	}
	var got []string
	for _, f := range rep.findings {
		if f.rule != ruleRunTimeCode {
			continue
		}
		where := fmt.Sprintf("%s:%d", f.file, f.line)
		if filepath.IsAbs(f.file) {
			where = fmt.Sprintf(".github/workflows/%s:%d", filepath.Base(f.file), f.line)
		}
		tail := f.msg[strings.LastIndex(f.msg, "(")+1 : len(f.msg)-1]
		if strings.Contains(f.msg, "cannot be read") {
			tail = "cannot be read"
		}
		got = append(got, where+" "+tail)
	}
	if !sameList(got, want) {
		t.Errorf("findings\n%q\nwant\n%q\n%v", got, want, rep.findings)
	}
	if rep.credentialed != 2 {
		t.Errorf("credentialed = %d, want 2 (a reusable-workflow call is judged in its own file)", rep.credentialed)
	}
}

func TestAuditDownloads_Fetches(t *testing.T) {
	for _, c := range []struct {
		name, run string
		want      int // findings
	}{
		{"checked by hash", "curl -fsSL -o t.tgz https://x/t.tgz\necho \"$SHA  t.tgz\" | sha256sum -c -", 0},
		{"checked by sha512", "curl -fsSL -o t.tgz https://x\ngrep \" t.tgz$\" sums | sha512sum --check -", 0},
		{"check names another file", "curl -fsSL -o t.tgz https://x\nsha512sum --check sums", 1},
		{"second file unchecked", "curl -fsSL -o a.tgz https://x/a.tgz\ncurl -fsSL -o b.tgz https://x/b.tgz\necho \"$S  a.tgz\" | sha256sum -c -", 1},
		{"variable file checked", "curl -fsSL -o \"$T\" \"$B/$T\"\necho \"${SHA}  ${T}\" | sha256sum -c -", 0},
		{"bundle named by its check", "curl -fsSL -o \"$T\" \"$U\"\ncurl -fsSL -o \"$T.sigstore.json\" \"$U.sigstore.json\"\necho \"$S  $T\" | sha256sum -c -\ncosign verify-blob --bundle \"$T.sigstore.json\" \"$T\"", 0},
		{"bundle unchecked", "curl -fsSL -o \"$T\" \"$U\"\ncurl -fsSL -o \"$T.sigstore.json\" \"$U.sigstore.json\"\necho \"$S  $T\" | sha256sum -c -", 1},
		{"remote name", "curl -fsSLO https://x/dl/t.tgz\necho \"$S  t.tgz\" | sha256sum -c -", 0},
		{"remote name unchecked", "curl -fsSL -O https://x/dl/t.tgz?raw=1\necho \"$S  u.tgz\" | sha256sum -c -", 1},
		{"attached output", "curl -fsSL -ot.tgz https://x\necho \"$S  t.tgz\" | sha256sum -c -", 0},
		{"output=", "curl --output=t.tgz https://x\necho \"$S  t.tgz\" | sha256sum -c -", 0},
		{"wget output", "wget --output-document=t.tgz https://x\nwget -O u.tgz https://x\necho \"$S  t.tgz\" | sha256sum -c -\necho \"$S  u.tgz\" | sha256sum -c -", 0},
		{"curl into tar", "curl -fsSL https://x/tool.tar.gz | tar xz -C /usr/local/bin", 1},
		{"curl stdout into tar", "curl -fsSL -o - https://x/tool.tar.gz | tar xz", 1},
		{"wget into tar", "wget -qO- https://x/tool.tgz | tar xz", 1},
		{"wget into tar, split", "wget -q --output-document=- https://x/tool.tgz |\n  tar xz", 1},
		{"into sudo tee", "curl -fsSL https://x/tool | sudo tee /usr/local/bin/tool > /dev/null", 1},
		{"into a shell by path", "curl -fsSL https://x | /bin/bash", 1},
		{"read by grep", "wget -O - https://x/page | grep -o v1", 0},
		{"captured", "tag=\"$(curl -fsSL https://api.github.com/x)\"", 0},
		{"sudo curl to file", "sudo curl -fsSLo /usr/local/bin/t https://x/t", 1},
		{"checked by signature", "curl -fsSLo t https://x\ncosign verify-blob --bundle b t", 0},
		{"checked by attestation", "wget https://x/t\ngh attestation verify t --repo o/r", 0},
		{"unchecked curl", "curl -fsSL -o t.tgz https://x/t.tgz\ntar xzf t.tgz", 1},
		{"unchecked continuation", "curl -fsSL \\\n  --output t.tgz https://x\ntar xzf t.tgz", 1},
		{"unchecked redirect", "curl -fsSL https://x/t > t", 1},
		{"unchecked wget", "wget https://x/t", 1},
		{"unchecked and chained", "curl -fsSL -o t https://x && tar xf t; echo done", 1},
		{"newest release", "curl -fsSLO https://github.com/o/r/releases/latest/download/t\necho \"$S  t\" | sha256sum -c -", 1},
		{"api call", "curl -fsSL https://api.github.com/x | jq -r .tag_name > tag", 0},
		{"stdout wget piped to a reader", "wget -qO- https://x | jq -r .tag", 0},
		{"stderr redirect", "curl -fsS https://x 2>/dev/null", 0},
		{"own service", "curl -fsS -o out http://127.0.0.1:8080/healthz", 0},
		{"registry npm", "npm install -g npm@11.21.1", 1},
		{"local npm checked", "curl -fsSL -o n.tgz https://r/n.tgz\necho \"$S  n.tgz\" | sha512sum -c -\nnpm install -g --ignore-scripts \"$RUNNER_TEMP/n.tgz\"", 0},
		{"local npm unchecked", "npm i --global ./n.tgz", 1},
		{"npm from a variable", "curl -fsSL -o n.tgz https://r/n.tgz\necho \"$S  n.tgz\" | sha512sum -c -\nnpm i -g $PKG", 1},
		{"npm local file not the checked one", "curl -fsSL -o n.tgz https://r/n.tgz\necho \"$S  n.tgz\" | sha512sum -c -\nnpm i -g ./other.tgz", 1},
		{"local npm install", "npm install ./pkg", 0},
		{"pnpm global", "pnpm add -g pnpm@12.4.2", 1},
		{"pip", "pip install twine==6.0.0", 1},
		{"pip hashed", "pip install --require-hashes -r req.txt", 0},
		{"cargo", "cargo install komac --locked", 1},
		{"go unpinned", "go install example.com/x@v1", 1},
		{"go pinned", "go install example.com/x@v1.2.3", 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := &step{run: c.run, runLine: 10}
			got := auditFetches("w.yml", "j", s)
			if len(got) != c.want {
				t.Errorf("findings %v, want %d", got, c.want)
			}
		})
	}
}

func TestAuditDownloads_VersionsAndInstallers(t *testing.T) {
	wf := `permissions: {}
env:
  TOOL_VERSION: "v1.2.3"
  RANGE_VERSION: "~> v2"
  FROM_INPUT_VERSION: ${{ inputs.v }}
  VERSION: "anything"
  GORELEASER: "v2.19.0"
jobs:
  j:
    env:
      JOB_VERSION: "2"
    steps:
      - uses: sigstore/cosign-installer@` + sha + ` # v4
        with:
          cosign-release: ${{ env.COSIGN_VERSION }}
        env:
          COSIGN_VERSION: v3.1.4
      - uses: goreleaser/goreleaser-action@` + sha + ` # v7
        with:
          version: ${{ env.GORELEASER }}
      - uses: goreleaser/goreleaser-action@` + sha + ` # v7
        with:
          version: "~> v2"
      - uses: goreleaser/goreleaser-action@` + sha + ` # v7
        with:
          version: ${{ env.UNSET }}
      - uses: actions/setup-node@` + sha + ` # v7
        with:
          node-version: 22
      - uses: actions/setup-node@` + sha + ` # v7
        with:
          node-version-file: .node-version
      - uses: actions/setup-go@` + sha + ` # v7
      - uses: golangci/golangci-lint-action@` + sha + ` # v9
        with:
          version: v2.15.0
      - uses: golangci/golangci-lint-action@` + sha + ` # v9
        with:
          version: v2.15.0
          install-mode: goinstall
      - uses: pnpm/action-setup@` + sha + ` # v6
        with:
          package_json_file: site/package.json
      - uses: actions/cache@` + sha + ` # v4
        with:
          version: whatever
`
	parsed, err := parseWorkflow([]byte(wf))
	if err != nil {
		t.Fatal(err)
	}
	got := rules(auditDownloads(parsed))
	// RANGE_VERSION, JOB_VERSION, "~> v2", the unset env, node 22, setup-go
	// without a version, golangci-lint's binary mode.
	want := []string{"download@004", "download@011", "download@023", "download@026", "download@029", "download@033", "download@034"}
	if !sameList(got, want) {
		t.Errorf("findings %v, want %v", got, want)
	}
}

func TestAudit_OneInstallOneFinding(t *testing.T) {
	wf := "permissions: {}\njobs:\n  j:\n    permissions:\n      contents: write\n    steps:\n      - run: go install example.com/x@v1 && (go run example.com/y@v2.0.0)\n"
	rep := audit(t, wf, nil, policy{})
	if len(rep.findings) != 1 || rep.findings[0].check != "go-install" {
		t.Errorf("findings %v, want one go-install", rep.findings)
	}
	if scalars(nil) != nil {
		t.Error("scalars(nil)")
	}
}

func TestStepAction_Forms(t *testing.T) {
	for uses, want := range map[string]string{
		"actions/checkout@" + sha:          "actions/checkout",
		"github/codeql-action/init@" + sha: "github/codeql-action",
		"./local":                          "",
		"docker://alpine@sha256:" + sha:    "",
		"weird":                            "weird",
	} {
		if got := (&step{uses: uses}).action(); got != want {
			t.Errorf("action(%q) = %q, want %q", uses, got, want)
		}
	}
}

func TestParseWorkflow_OddShapes(t *testing.T) {
	for _, doc := range []string{"", "- a list", "on: push\n", "jobs: 3", "jobs:\n  j: 3", "jobs:\n  j:\n    steps:\n      - just a string\n"} {
		wf, err := parseWorkflow([]byte(doc))
		if err != nil {
			t.Fatalf("%q: %v", doc, err)
		}
		_ = auditDownloads(wf)
		if _, n := (codeAuditor{pol: policy{}}).audit(wf); n > 1 {
			t.Errorf("%q: %d credentialed jobs", doc, n)
		}
	}
	if _, err := parseWorkflow([]byte("a: [")); err == nil {
		t.Error("parsed a broken document")
	}
}

// TestRun_Directory_ExitCodes runs under an empty policy, because the
// repository's own declares jobs these workflows do not have.
func TestRun_Directory_ExitCodes(t *testing.T) {
	clean := "permissions: {}\njobs:\n  j:\n    steps:\n      - uses: actions/checkout@" + sha + " # v7\n        with:\n          persist-credentials: false\n"
	good := repo(t, clean, goodDependabot, nil)
	writeFile(t, filepath.Dir(good), "workflows/b.yaml", "jobs:\n  j:\n    permissions: {}\n    uses: ./.github/workflows/a.yml\n")
	bad := repo(t, "permissions: {}\njobs:\n  j:\n    steps:\n      - uses: actions/checkout@v7\n", goodDependabot, nil)
	noDependabot := repo(t, clean, "", nil)
	brokenDependabot := repo(t, clean, "a: [", nil)
	broken := repo(t, "a: [", goodDependabot, nil)
	unreadable := repo(t, clean, goodDependabot, nil)
	if err := os.Mkdir(filepath.Join(unreadable, "dir.yml"), 0o755); err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct {
		args []string
		code int
		out  string
	}{
		{[]string{"-dir", good}, 0, "2 uses: references pinned, 1 checkouts without credentials, 0 credentialed jobs clean, 0 github.event_name tests on events their workflow runs on, 1 Dependabot entries"},
		{[]string{"-dir", bad}, 1, "2 findings"},
		{[]string{"-dir", noDependabot}, 1, "no dependabot.yml"},
		{[]string{"-dir", brokenDependabot}, 1, "parse"},
		{[]string{"-dir", broken}, 1, "parse"},
		{[]string{"-dir", unreadable}, 1, "read"},
		{[]string{"-dir", t.TempDir()}, 1, "no workflow files"},
		{[]string{"-dir", "["}, 1, "glob"},
		{[]string{"-h"}, 0, ""},
		{[]string{"-nope"}, 2, ""},
		{[]string{"extra"}, 2, "unexpected"},
	} {
		var stdout, stderr bytes.Buffer
		code := run(c.args, &stdout, &stderr, policy{})
		if code != c.code || !strings.Contains(stdout.String()+stderr.String(), c.out) {
			t.Errorf("run(%q) = %d, %q%q; want %d and %q", c.args, code, stdout.String(), stderr.String(), c.code, c.out)
		}
	}
}

// TestAuditCheckouts_ForkTree_DeclaredJobRunningNothing: a fork's commit
// enters a privileged run only in a job policy.go declares, and that job runs
// nothing the fork could have written.
func TestAuditCheckouts_ForkTree_DeclaredJobRunningNothing(t *testing.T) {
	const pin = "@" + sha + " # v7\n"
	checkout := func(action, flag string) string {
		return "      - uses: " + action + pin + "        with:\n          persist-credentials: false\n          " + flag + "\n"
	}
	workflow := func(steps ...string) string {
		return "permissions: {}\njobs:\n  scan:\n    steps:\n" + strings.Join(steps, "")
	}
	fork := checkout("actions/checkout", "allow-unsafe-pr-checkout: true")
	declared := policy{forkCheckouts: map[string]string{"w.yml/scan": "read as data"}}
	const (
		undeclared = "takes a fork's code into a run"
		runs       = "a job that checks out a fork's tree runs published actions only"
		unneeded   = "forkCheckouts declares w.yml/scan, which checks out no fork's tree"
	)
	for _, tt := range []struct {
		name, workflow string
		pol            policy
		want           []string // "line message", in order
	}{
		{"declared", workflow(fork), declared, nil},
		{"declared, with published actions", workflow("      - uses: a/b"+pin, fork), declared, nil},
		{"undeclared", workflow(fork), policy{}, []string{"5 " + undeclared}},
		{"undeclared, by an expression", workflow(checkout("actions/checkout", "allow-unsafe-pr-checkout: ${{ inputs.fork }}")), policy{}, []string{"5 " + undeclared}},
		{"undeclared, in another case", workflow(checkout("Actions/Checkout", "Allow-Unsafe-PR-Checkout: TRUE")), policy{}, []string{"5 " + undeclared}},
		{"undeclared, declared only for credentials", workflow(fork), policy{checkoutCredentials: map[string]string{"w.yml/scan": "pushes"}}, []string{"5 " + undeclared, "0 checkoutCredentials declares w.yml/scan"}},
		{"refused by the action", workflow(checkout("actions/checkout", "allow-unsafe-pr-checkout: False")), policy{}, nil},
		{"a command after it", workflow(fork, "      - run: true\n"), declared, []string{"9 job scan step 2: " + runs}},
		{"a command before it", workflow("      - run: true\n", fork), declared, nil},
		{"a command between two", workflow(fork, "      - run: true\n", fork), declared, []string{"9 job scan step 2: " + runs}},
		{"a local action", workflow(fork, "      - uses: ./fork/action\n"), declared, []string{"9 " + runs}},
		{"a local action before it", workflow("      - uses: ./action\n", fork), declared, []string{"5 job scan step 1: " + runs}},
		{"a container", workflow(fork, "      - uses: docker://alpine@sha256:"+strings.Repeat("a", 64)+"\n"), declared, []string{"9 " + runs}},
		{"declared for nothing", workflow("      - uses: actions/checkout" + pin + "        with:\n          persist-credentials: false\n"), declared, []string{"0 " + unneeded}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rep := audit(t, tt.workflow, nil, tt.pol)
			var got []string
			for _, f := range rep.findings {
				got = append(got, fmt.Sprintf("%d %s", f.line, f.msg))
			}
			ok := len(got) == len(tt.want)
			for i := range min(len(got), len(tt.want)) {
				line, msg, _ := strings.Cut(tt.want[i], " ")
				ok = ok && strings.HasPrefix(got[i], line+" ") && strings.Contains(got[i], msg)
			}
			if !ok {
				t.Errorf("findings %q, want %q", got, tt.want)
			}
		})
	}
}

// TestRepositoryWorkflows_Clean is the gate itself: this repository's
// workflows and dependabot.yml break no rule.
func TestRepositoryWorkflows_Clean(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := realMain([]string{"-dir", "../../.github/workflows"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d:\n%s", code, stderr.String())
	}
}

// TestRepoPolicy_Reasons holds every declared exception to a reason.
func TestRepoPolicy_Reasons(t *testing.T) {
	for _, m := range []map[string]string{repoPolicy.checkoutCredentials, repoPolicy.forkCheckouts, repoPolicy.readOnlySecrets, repoPolicy.taggedImages} {
		for k, why := range m {
			if strings.TrimSpace(why) == "" {
				t.Errorf("%s has no reason", k)
			}
		}
	}
	for name, why := range containerActions {
		if strings.TrimSpace(why) == "" {
			t.Errorf("container action %s has no reason", name)
		}
	}
	for name, inst := range installers {
		if inst.versionInput == "" || inst.verifies == "" {
			t.Errorf("installer %s: version input %q, verifies %q", name, inst.versionInput, inst.verifies)
		}
	}
}

func TestGoReleaserCommandLines_OddShapes(t *testing.T) {
	for _, c := range []struct {
		name, config string
		want         []string
	}{
		{"empty document", "", nil},
		{"builds not a list", "builds: {hooks: {pre: x}}\n", nil},
		{"a sign without cmd (GoReleaser's default)", "signs:\n  - args: [a]\n", nil},
		{"hook entries of every shape", "before:\n  hooks:\n    - one\n    - cmd: two\n    - dir: x\n    - [three]\n", []string{"one", "two"}},
		{"a single hook", "after:\n  hooks: four\n", []string{"four"}},
		{"publisher cmd and args", "publishers:\n  - cmd: up\n    args: [a, b]\n", []string{"up a b"}},
	} {
		var doc yaml.Node
		if err := yaml.Unmarshal([]byte(c.config), &doc); err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, l := range goreleaserCommandLines(&doc) {
			got = append(got, l.text)
		}
		if !sameList(got, c.want) {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestJobImages_Shapes(t *testing.T) {
	const pinned = "x@sha256:0000000000000000000000000000000000000000000000000000000000000000"
	wf := `permissions: {}
jobs:
  a:
    permissions:
      contents: write
    container:
      image: node:24
    services: [not, a, mapping]
  b:
    permissions:
      contents: write
    container:
      options: --cpus 1
    services:
      db:
        image: [not, a, scalar]
      ok: ` + pinned + `
  c:
    permissions:
      contents: write
    steps:
      - uses: docker/setup-buildx-action@` + sha + ` # v4
        with:
          driver: remote
          cache-binary: false
      - uses: docker/setup-buildx-action@` + sha + ` # v4
        with:
          driver: kubernetes
          cache-binary: false
      - uses: docker/setup-buildx-action@` + sha + ` # v4
        with:
          driver-opts: image=moby/buildkit:v0.34.1
          cache-binary: false
`
	got := imageRules(audit(t, wf, nil, policy{}))
	if want := []string{"image@007", "image@032"}; !sameList(got, want) {
		t.Errorf("findings %q, want %q", got, want)
	}
}

// TestRuleEdges_LinesAndMatches pins details a mutation run (D48) found
// unpinned: where a finding points, every match on a line, and the
// edges of the line splitter.
func TestRuleEdges_LinesAndMatches(t *testing.T) {
	pol := policy{readOnlySecrets: map[string]string{"GITHUB_TOKEN": "permissions"}}
	wf, err := parseWorkflow([]byte("permissions: {}\njobs:\n  j:\n    permissions: {}\n    env:\n      T: ${{ secrets.GITHUB_TOKEN }} ${{ secrets.NPM }}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if got := credential(wf, wf.jobs[0], pol); !strings.Contains(got, "secrets.NPM") {
		t.Errorf("the second secret of a value: credential = %q", got)
	}
	if goUnpinned("go install ; echo x@main") {
		t.Error("goUnpinned read past a command separator at the start of the arguments")
	}
	for _, c := range []struct {
		script string
		want   []logicalLine
	}{
		{"echo a \\\n# c\nb", []logicalLine{{"echo a  # c", 0}, {"b", 2}}},
		{"a \\", []logicalLine{{"a  ", 0}}},
	} {
		got := logicalLines(c.script)
		if len(got) != len(c.want) || (len(got) > 0 && !slices.Equal(got, c.want)) {
			t.Errorf("logicalLines(%q) = %+v, want %+v", c.script, got, c.want)
		}
	}
	if got := auditFetches("w.yml", "j", &step{run: "echo hi\ncurl -o t https://x/t", runLine: 10}); len(got) != 1 || got[0].line != 11 {
		t.Errorf("a download on the run block's second line: %+v, want one finding on line 11", got)
	}
	checked := "curl -fsSL -o n.tgz https://r/n.tgz\necho \"$S  n.tgz\" | sha512sum -c -\n"
	for _, c := range []struct {
		run  string
		want int
	}{
		{checked + "npm i -g ./n.tgz", 0},
		{checked + "npm i -g /tmp/n.tgz", 0},
		{"echo \"$S  $PKG\" | sha512sum -c -\nnpm i -g $PKG", 1},
	} {
		if got := auditFetches("w.yml", "j", &step{run: c.run, runLine: 1}); len(got) != c.want {
			t.Errorf("%q: findings %v, want %d", c.run, got, c.want)
		}
	}

	// Scripts that cannot be read: each is reported on the line that names
	// it, two on one line both, in a run block and in a script.
	work := `permissions: {}
jobs:
  j:
    permissions:
      contents: write
    steps:
      - run: |
          echo a
          bash scripts/gone.sh && bash scripts/lost.sh
          bash scripts/here.sh
`
	rep := audit(t, work, map[string]string{"scripts/here.sh": "echo b\nbash scripts/away.sh\n"}, policy{})
	var got []string
	for _, f := range rep.findings {
		if strings.Contains(f.msg, "cannot be read") {
			got = append(got, fmt.Sprintf("%s:%d", filepath.Base(f.file), f.line))
		}
	}
	slices.Sort(got)
	if want := []string{"here.sh:2", "w.yml:9", "w.yml:9"}; !slices.Equal(got, want) {
		t.Errorf("unreadable scripts at %q, want %q\n%v", got, want, rep.findings)
	}
}

func TestAliases_ResolvedOrReported(t *testing.T) {
	wf := `permissions: {}
on:
  push:
    paths: &p [a, b]
  pull_request:
    paths: *p
jobs:
  a:
    permissions: &w
      id-token: write
    steps: []
  b:
    permissions: *w
    env: &e
      T: x
    steps:
      - uses: actions/setup-go@` + sha + ` # v7
        with:
          go-version-file: go.mod
      - run: make release
  c:
    permissions:
      contents: read
    env:
      <<: *e
    steps: []
  d:
    permissions: [contents]
    steps: []
  e:
    permissions:
      contents: read
    loop: &l [*l]
  f:
    permissions: read-all
    steps: []
`
	rep := audit(t, wf, nil, policy{})
	var got []string
	for _, f := range rep.findings {
		got = append(got, fmt.Sprintf("%s@%03d", f.rule, f.line))
	}
	slices.Sort(got)
	// b's aliased permissions make it credentialed (cache and make
	// findings); the merge key, the sequence permissions and the alias
	// nested in itself are shape findings.
	want := []string{"cache@017", "run-time-code@020", "shape@025", "shape@028", "shape@033"}
	if !slices.Equal(got, want) {
		t.Errorf("findings %q, want %q\n%v", got, want, rep.findings)
	}
	if rep.credentialed != 3 {
		t.Errorf("credentialed = %d, want 3 (a, b through its alias, d judged as able to write)", rep.credentialed)
	}
	parsed, err := parseWorkflow([]byte(wf))
	if err != nil {
		t.Fatal(err)
	}
	if got := writePermission(parsed.jobs[1].permissions, "job"); !strings.Contains(got, "id-token: write") {
		t.Errorf("parseWorkflow left the alias unresolved: %q", got)
	}
	if got := writePermission(parsed.jobs[3].permissions, "job"); !strings.Contains(got, "not a mapping") {
		t.Errorf("sequence permissions: %q", got)
	}
}

func TestCaches_ActionsAndBuildKit(t *testing.T) {
	wf := `permissions: {}
jobs:
  j:
    permissions:
      packages: write
    steps:
      - uses: actions/cache@` + sha + ` # v4
      - uses: actions/cache/restore@` + sha + ` # v4
      - uses: actions/setup-python@` + sha + ` # v6
        with:
          python-version: 3.12.3
          cache: pip
      - uses: actions/setup-python@` + sha + ` # v6
        with:
          python-version: 3.12.3
      - uses: docker/build-push-action@` + sha + ` # v7
        with:
          cache-from: type=gha
          cache-to: type=gha,mode=max
      - uses: docker/build-push-action@` + sha + ` # v7
        with:
          cache-from: type=registry,ref=x
  r:
    permissions:
      contents: read
    steps:
      - uses: actions/cache@` + sha + ` # v4
`
	got := imageRules(audit(t, wf, nil, policy{}))
	want := []string{"cache@007", "cache@008", "cache@012", "cache@018", "cache@019"}
	if !slices.Equal(got, want) {
		t.Errorf("findings %q, want %q", got, want)
	}
}

// parseWorkflow reads the job structure of a workflow document, its
// aliases resolved, as auditWorkflow does.
func parseWorkflow(data []byte) (*workflowFile, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("parse w.yml: %w", err)
	}
	resolveAliases("w.yml", &doc)
	return workflowFromNode("w.yml", &doc), nil
}

func TestResolveAliases_DepthAndMergeKeys(t *testing.T) {
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte("a: &l [*l]\n"), &doc); err != nil {
		t.Fatal(err)
	}
	findings := resolveAliases("w.yml", &doc)
	if len(findings) != 1 || findings[0].rule != ruleShape {
		t.Fatalf("findings %v, want one shape finding", findings)
	}
	// The alias is expanded maxAliasDepth times, then replaced by null.
	depth := 0
	for n := doc.Content[0].Content[1]; n.Kind == yaml.SequenceNode; n = n.Content[0] {
		depth++
	}
	if depth != maxAliasDepth+1 {
		t.Errorf("expanded %d levels, want %d", depth, maxAliasDepth+1)
	}

	for _, c := range []struct {
		doc  string
		want int
	}{
		{"x: &x {a: 1}\ny:\n  b: 2\n  <<: *x\n", 1},
		{"x: &x {a: 1}\ny:\n  <<: *x\n", 1},
		{"y: [<<, a]\n", 0},
		{"y: {a: <<}\n", 0},
	} {
		var d yaml.Node
		if err := yaml.Unmarshal([]byte(c.doc), &d); err != nil {
			t.Fatal(err)
		}
		if got := resolveAliases("w.yml", &d); len(got) != c.want {
			t.Errorf("%q: findings %v, want %d", c.doc, got, c.want)
		}
	}
}
