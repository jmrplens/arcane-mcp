// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package release

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// provenanceAssets is a release-assets directory of stand-ins: binaries,
// notices and checksums.txt (writeAssets), plus two .mcpb extensions.
func provenanceAssets(t *testing.T) string {
	t.Helper()
	dir := writeAssets(t, standIns(t))
	for _, name := range []string{"arcane-mcp.mcpb", "arcane-mcp-linux.mcpb"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("bundle "+name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// runProvenance runs scripts/release_provenance.py with args.
func runProvenance(t *testing.T, python string, args ...string) (string, error) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), python, append([]string{filepath.Join(root, "scripts", "release_provenance.py")}, args...)...)
	cmd.Env = append(os.Environ(), "PYTHONDONTWRITEBYTECODE=1")
	b, err := cmd.CombinedOutput()
	return string(b), err
}

// bundleLine is a Sigstore bundle as actions/attest writes one, reduced to
// what release_provenance.py reads: the DSSE envelope's base64 payload.
func bundleLine(t *testing.T, statement map[string]any) string {
	t.Helper()
	payload, err := json.Marshal(statement)
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(map[string]any{
		"mediaType":    "application/vnd.dev.sigstore.bundle.v0.3+json",
		"dsseEnvelope": map[string]any{"payloadType": "application/vnd.in-toto+json", "payload": base64.StdEncoding.EncodeToString(payload), "signatures": []any{}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestReleaseProvenance_RehearsalFormAndTampering writes the unsigned form a
// rehearsal writes and checks it, then each way the check must fail: a line
// added to checksums.txt, a file that differs from its digest, an extension
// added after the file was written, and a line that is not SLSA provenance.
func TestReleaseProvenance_RehearsalFormAndTampering(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is not on PATH")
	}
	dir := provenanceAssets(t)
	if out, writeErr := runProvenance(t, python, "write", dir); writeErr != nil || !strings.Contains(out, "2 unsigned statements") {
		t.Fatalf("write: %v\n%s", writeErr, out)
	}
	out, err := runProvenance(t, python, "check", dir)
	if err != nil || !strings.Contains(out, "name the 9 files the release ships") {
		t.Fatalf("check of a faithful rehearsal: %v\n%s", err, out)
	}

	tamper := []struct {
		name string
		edit func(t *testing.T, dir string)
		want string
	}{
		{"checksums.txt gains a line", func(t *testing.T, dir string) {
			t.Helper()
			appendFile(t, filepath.Join(dir, "checksums.txt"), strings.Repeat("a", 64)+"  arcane-mcp-plan9-amd64\n")
		}, "arcane-mcp-plan9-amd64 (" + strings.Repeat("a", 64) + ") ships but no statement names it"},
		{"a binary differs", func(t *testing.T, dir string) {
			t.Helper()
			appendFile(t, filepath.Join(dir, "arcane-mcp-linux-arm64"), "x")
		}, "arcane-mcp-linux-arm64 in "},
		{"an extension appears", func(t *testing.T, dir string) {
			t.Helper()
			appendFile(t, filepath.Join(dir, "arcane-mcp-windows.mcpb"), "late")
		}, "arcane-mcp-windows.mcpb ("},
		{"a line is not provenance", func(t *testing.T, dir string) {
			t.Helper()
			appendFile(t, filepath.Join(dir, "arcane-mcp.intoto.jsonl"), `{"_type":"https://in-toto.io/Statement/v1","predicateType":"https://example.com/other","subject":[]}`+"\n")
		}, "not an in-toto v1 statement of SLSA provenance v1"},
	}
	for _, c := range tamper {
		t.Run(c.name, func(t *testing.T) {
			d := provenanceAssets(t)
			if o, writeErr := runProvenance(t, python, "write", d); writeErr != nil {
				t.Fatalf("write: %v\n%s", writeErr, o)
			}
			c.edit(t, d)
			o, checkErr := runProvenance(t, python, "check", d)
			if checkErr == nil || !strings.Contains(o, c.want) {
				t.Errorf("check passed or said something else (want %q): %v\n%s", c.want, checkErr, o)
			}
		})
	}
}

// TestReleaseProvenance_SignedForm writes the file from two attestation
// bundles, as the tag does, and checks their DSSE payloads; a bundle of more
// than one line, or one whose subjects miss a file, is refused.
func TestReleaseProvenance_SignedForm(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is not on PATH")
	}
	dir := provenanceAssets(t)
	// The rehearsal form gives the statements the attestations sign.
	if out, writeErr := runProvenance(t, python, "write", dir); writeErr != nil {
		t.Fatalf("write: %v\n%s", writeErr, out)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "arcane-mcp.intoto.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != 2 {
		t.Fatalf("%d statements, want 2", len(lines))
	}
	bundles := signedBundles(t, lines)
	if out, writeErr := runProvenance(t, python, "write", dir, "--bundle", bundles[0], "--bundle", bundles[1]); writeErr != nil || !strings.Contains(out, "2 signed bundles") {
		t.Fatalf("write --bundle: %v\n%s", writeErr, out)
	}
	if out, checkErr := runProvenance(t, python, "check", dir); checkErr != nil {
		t.Fatalf("check of the signed form: %v\n%s", checkErr, out)
	}

	// Only the binaries' attestation: the extensions are not named.
	if out, writeErr := runProvenance(t, python, "write", dir, "--bundle", bundles[0]); writeErr != nil {
		t.Fatalf("write: %v\n%s", writeErr, out)
	}
	if out, checkErr := runProvenance(t, python, "check", dir); checkErr == nil || !strings.Contains(out, "arcane-mcp.mcpb (") {
		t.Errorf("a provenance without the extensions passed: %v\n%s", checkErr, out)
	}
	two := filepath.Join(t.TempDir(), "two.jsonl")
	if writeErr := os.WriteFile(two, raw, 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	if out, writeErr := runProvenance(t, python, "write", dir, "--bundle", two); writeErr == nil || !strings.Contains(out, "one line of JSON") {
		t.Errorf("a two-line bundle was written: %v\n%s", writeErr, out)
	}
}

func appendFile(t *testing.T, path, text string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, writeErr := f.WriteString(text); writeErr != nil {
		t.Fatal(writeErr)
	}
	if closeErr := f.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
}

// signedBundles wraps each unsigned statement line in a bundle file as an
// attest step writes one, and checks that the second statement names the
// two extensions.
func signedBundles(t *testing.T, lines []string) []string {
	t.Helper()
	bundles := make([]string, 0, len(lines))
	for i, line := range lines {
		var st map[string]any
		if err := json.Unmarshal([]byte(line), &st); err != nil {
			t.Fatal(err)
		}
		if i == 1 {
			var names []string
			subjects, _ := st["subject"].([]any)
			for _, s := range subjects {
				if m, ok := s.(map[string]any); ok {
					name, _ := m["name"].(string)
					names = append(names, name)
				}
			}
			if !slices.Equal(names, []string{"arcane-mcp-linux.mcpb", "arcane-mcp.mcpb"}) {
				t.Errorf("the extensions' statement names %v", names)
			}
		}
		path := filepath.Join(t.TempDir(), "bundle.jsonl")
		if err := os.WriteFile(path, []byte(bundleLine(t, st)+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		bundles = append(bundles, path)
	}
	return bundles
}

// TestReleaseWorkflow_Build_ProvenanceAsset holds the build job to the
// order the asset needs: both attest steps keep their bundle (ids the
// provenance step reads), the provenance step comes after them and before
// the release-dist upload, writes the unsigned form in a rehearsal and the
// bundles at the tag, checks before it verifies, verifies every file before
// it uploads, and uploads to the draft.
func TestReleaseWorkflow_Build_ProvenanceAsset(t *testing.T) {
	var wf workflow
	load(t, ".github/workflows/release.yml", &wf)
	steps := wf.Jobs["build"].Steps
	index := func(match func(step) bool) int {
		return slices.IndexFunc(steps, match)
	}
	assets := index(func(s step) bool { return s.ID == "attest-assets" })
	extensions := index(func(s step) bool { return s.ID == "attest-extensions" })
	prov := index(func(s step) bool { return strings.Contains(s.Run, "scripts/release_provenance.py") })
	upload := index(func(s step) bool { return strings.HasPrefix(s.Uses, "actions/upload-artifact@") })
	if assets < 0 || extensions < 0 || prov < 0 || upload < 0 || assets >= prov || extensions >= prov || prov >= upload {
		t.Fatalf("step order: attest %d, attest extensions %d, provenance %d, release-dist upload %d", assets, extensions, prov, upload)
	}
	if steps[assets].With["subject-checksums"] != "dist/assets/checksums.txt" || steps[extensions].With["subject-path"] != "dist/assets/*.mcpb" {
		t.Errorf("attest subjects: %v / %v", steps[assets].With, steps[extensions].With)
	}
	s := steps[prov]
	if s.If != "" || s.Env["ASSETS_BUNDLE"] != "${{ steps.attest-assets.outputs.bundle-path }}" || s.Env["EXTENSIONS_BUNDLE"] != "${{ steps.attest-extensions.outputs.bundle-path }}" {
		t.Errorf("provenance step if %q env %v: it runs in a rehearsal too and reads both bundles", s.If, s.Env)
	}
	run := s.Run
	order := []string{
		"python3 scripts/release_provenance.py write dist/assets\n",
		`python3 scripts/release_provenance.py write dist/assets --bundle "$ASSETS_BUNDLE" --bundle "$EXTENSIONS_BUNDLE"`,
		"python3 scripts/release_provenance.py check dist/assets",
		`gh attestation verify "$file" --bundle arcane-mcp.intoto.jsonl`,
		`gh release upload "$RELEASE_TAG" arcane-mcp.intoto.jsonl --repo "$GITHUB_REPOSITORY" --clobber`,
	}
	last := -1
	for _, want := range order {
		i := strings.Index(run, want)
		if i < 0 || i < last {
			t.Errorf("provenance step: %q missing or out of order", want)
		}
		last = max(last, i)
	}
	if !strings.Contains(run, `/.github/workflows/release.yml@refs/tags/${RELEASE_TAG}`) || !strings.Contains(run, "$(awk '{print $2}' checksums.txt) *.mcpb") {
		t.Error("the tag verifies every file of checksums.txt and every .mcpb under this workflow's identity at the tag")
	}
}

// TestReleaseProvenance_RealBundle holds the script to a bundle GitHub's
// attest-build-provenance really made (the GitHub CLI's test data, see
// testdata/provenance/README.md): written as a release's provenance with the
// file it attests and a checksums.txt naming it, the check reads the file's
// real digest out of the bundle's DSSE payload.
func TestReleaseProvenance_RealBundle(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is not on PATH")
	}
	const (
		wheel  = "github_provenance_demo-0.0.12-py3-none-any.whl"
		digest = "ae57936def59bc4c75edd3a837d89bcefc6d3a5e31d55a6fa7a71624f92c3c3b"
	)
	fixtures := filepath.Join("testdata", "provenance")
	dir := t.TempDir()
	data, err := os.ReadFile(filepath.Join(fixtures, wheel))
	if err != nil {
		t.Fatal(err)
	}
	if writeErr := os.WriteFile(filepath.Join(dir, wheel), data, 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	if writeErr := os.WriteFile(filepath.Join(dir, "checksums.txt"), []byte(digest+"  "+wheel+"\n"), 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	bundle := filepath.Join(fixtures, "github_provenance_demo-0.0.12-py3-none-any-bundle.jsonl")
	if out, writeErr := runProvenance(t, python, "write", dir, "--bundle", bundle); writeErr != nil || !strings.Contains(out, "1 signed bundles") {
		t.Fatalf("write --bundle with a real bundle: %v\n%s", writeErr, out)
	}
	out, err := runProvenance(t, python, "check", dir)
	if err != nil || !strings.Contains(out, "name the 1 files the release ships") {
		t.Fatalf("check of a real bundle: %v\n%s", err, out)
	}
	// The digest really comes out of the payload: name another and it fails.
	other := strings.Repeat("0", 64)
	if writeErr := os.WriteFile(filepath.Join(dir, "checksums.txt"), []byte(other+"  "+wheel+"\n"), 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	if o, checkErr := runProvenance(t, python, "check", dir); checkErr == nil || !strings.Contains(o, "a statement names "+wheel+" ("+digest+")") {
		t.Errorf("a real bundle checked against another digest: %v\n%s", checkErr, o)
	}
}

// TestReleaseProvenance_Refusals: names in checksums.txt that are not one
// release asset name (a path out of the directory, a separator), and lines
// whose shape is wrong, are each reported without a traceback.
func TestReleaseProvenance_Refusals(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is not on PATH")
	}
	sum := strings.Repeat("a", 64) + "  "
	for _, c := range []struct {
		name, checksums, provenance, want string
	}{
		{"parent directory", sum + "../secret\n", "", "'../secret' is not a release asset name"},
		{"absolute path", sum + "/etc/passwd\n", "", "'/etc/passwd' is not a release asset name"},
		{"separator", sum + "dir/file\n", "", "'dir/file' is not a release asset name"},
		{"dot dot", sum + "..\n", "", "'..' is not a release asset name"},
		{"backslash", sum + `a\b` + "\n", "", "is not a release asset name"},
		{"not a sum line", "nonsense\n", "", "checksums.txt:1: not '<sha256>  <name>'"},
		{"subject not an object", sum + "x\n", `{"_type":"https://in-toto.io/Statement/v1","predicateType":"https://slsa.dev/provenance/v1","subject":["x"]}`, "a subject is not {name, digest: {sha256}}"},
		{"subject not a list", sum + "x\n", `{"_type":"https://in-toto.io/Statement/v1","predicateType":"https://slsa.dev/provenance/v1","subject":{"name":"x"}}`, "the statement's subject is not a list"},
		{"payload not base64", sum + "x\n", `{"dsseEnvelope":{"payload":"%%%"}}`, "not JSON, or a bundle whose DSSE payload is not base64 JSON"},
		{"payload not a string", sum + "x\n", `{"dsseEnvelope":{"payload":7}}`, "not JSON, or a bundle whose DSSE payload is not base64 JSON"},
		{"not JSON", sum + "x\n", `{`, "not JSON"},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			if writeErr := os.WriteFile(filepath.Join(dir, "checksums.txt"), []byte(c.checksums), 0o600); writeErr != nil {
				t.Fatal(writeErr)
			}
			if writeErr := os.WriteFile(filepath.Join(dir, "arcane-mcp.intoto.jsonl"), []byte(c.provenance+"\n"), 0o600); writeErr != nil {
				t.Fatal(writeErr)
			}
			out, checkErr := runProvenance(t, python, "check", dir)
			if checkErr == nil || !strings.Contains(out, c.want) || strings.Contains(out, "Traceback") {
				t.Errorf("want a reported %q: %v\n%s", c.want, checkErr, out)
			}
		})
	}
}
