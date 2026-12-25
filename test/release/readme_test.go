// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package release

import (
	"regexp"
	"slices"
	"strings"
	"testing"
)

// attestationCommand is one `gh attestation verify` command in prose: from
// its name to the end of the line, over the lines a backslash continues, or
// to the backquote that closes a span of code.
var attestationCommand = regexp.MustCompile("gh attestation verify(?:\\\\\n|[^\n`])*")

// unsignedAttestations are the commands of text that verify an attestation of
// this repository without naming the workflow that signed it. Such a command
// accepts what any workflow of the repository attests.
func unsignedAttestations(text string) []string {
	var out []string
	for _, command := range attestationCommand.FindAllString(text, -1) {
		if !strings.Contains(command, "jmrplens/arcane-mcp") {
			continue
		}
		named := slices.ContainsFunc([]string{"release.yml", "publish-image.yml"}, func(workflow string) bool {
			path := "jmrplens/arcane-mcp/.github/workflows/" + workflow
			return strings.Contains(command, "--signer-workflow "+path) ||
				strings.Contains(command, `--cert-identity "https://github.com/`+path+"@refs/tags/")
		})
		if !named {
			out = append(out, command)
		}
	}
	return out
}

func TestUnsignedAttestations(t *testing.T) {
	const (
		signer   = "--signer-workflow jmrplens/arcane-mcp/.github/workflows/"
		identity = `--cert-identity "https://github.com/jmrplens/arcane-mcp/.github/workflows/`
	)
	for _, tt := range []struct {
		name, text string
		want       int
	}{
		{"only the repository", "gh attestation verify f --repo jmrplens/arcane-mcp\n", 1},
		{"only the image", "gh attestation verify oci://ghcr.io/jmrplens/arcane-mcp:1 --owner jmrplens\n", 1},
		{"signer on the next line", "gh attestation verify f -R jmrplens/arcane-mcp \\\n  " + signer + "release.yml\n", 0},
		{"identity at the tag", "gh attestation verify f -R jmrplens/arcane-mcp " + identity + "publish-image.yml@refs/tags/v1\"\n", 0},
		{"a workflow that signs no release", "gh attestation verify f -R jmrplens/arcane-mcp " + signer + "scorecard.yml\n", 1},
		{"signer of the command below", "gh attestation verify f -R jmrplens/arcane-mcp\ncosign x " + signer + "release.yml\n", 1},
		{"signer outside the code span", "`gh attestation verify f -R jmrplens/arcane-mcp`, or " + signer + "release.yml", 1},
		{"the command's name alone", "(`gh attestation verify` on that path) jmrplens/arcane-mcp", 0},
	} {
		if got := unsignedAttestations(tt.text); len(got) != tt.want {
			t.Errorf("%s: unsignedAttestations = %q, want %d", tt.name, got, tt.want)
		}
	}
}

// TestDocs_AttestationCommands_NameTheSigner reads every Markdown page git
// tracks and the release notes' footer. scorecard.yml runs an image that only
// a tag names in a job with an OIDC identity of this repository, and
// cmd/audit_workflow_pins/policy.go accepts it because the documented commands
// refuse that identity.
func TestDocs_AttestationCommands_NameTheSigner(t *testing.T) {
	commands := 0
	for _, path := range trackedFiles(t) {
		if path != ".goreleaser.yml" && !strings.HasSuffix(path, ".md") && !strings.HasSuffix(path, ".mdx") {
			continue
		}
		text := strings.ReplaceAll(string(trackedText(t, path)), "\r\n", "\n")
		commands += strings.Count(text, "gh attestation verify")
		for _, command := range unsignedAttestations(text) {
			t.Errorf("%s: %q does not name the workflow that signs: add --signer-workflow", path, command)
		}
	}
	if commands < 10 {
		t.Fatalf("only %d commands were read: the list of tracked files is not the repository's", commands)
	}
}

// TestReadme_ArcaneVersions holds the two Arcane versions the README names to
// the ones the site shows, which make check-site-stats counts: the release
// the catalog is built from and the one of the last recorded e2e run. The
// counts beside them are cmd/audit_doc_names'.
func TestReadme_ArcaneVersions(t *testing.T) {
	var stats struct {
		Arcane string `json:"arcane"`
		E2E    struct {
			Arcane string `json:"arcane"`
		} `json:"e2e"`
	}
	readJSON(t, "site/src/data/stats.json", &stats)
	named := regexp.MustCompile(`\b(in|against) Arcane (v\d+\.\d+\.\d+)`).FindAllStringSubmatch(string(trackedText(t, "README.md")), -1)
	got := make([]string, len(named))
	for i, m := range named {
		got[i] = m[1] + " " + m[2]
	}
	if want := []string{"in " + stats.Arcane, "against " + stats.E2E.Arcane}; !slices.Equal(got, want) {
		t.Errorf("README.md names Arcane %q, want %q", got, want)
	}
}
