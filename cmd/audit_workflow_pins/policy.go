// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

// policy holds the declared exceptions and tables the rules read. The
// repository's own policy is [repoPolicy]; tests build their own.
type policy struct {
	// checkoutCredentials names the jobs ("<workflow file>/<job id>") whose
	// actions/checkout may keep the token in .git/config, each with the
	// reason the job needs it (it pushes with it). An entry no job uses is a
	// finding, so the list cannot outlive its reason.
	checkoutCredentials map[string]string
	// forkCheckouts names the jobs whose actions/checkout may take a fork's
	// commit into a run with this repository's token (allowForkCheckout), each
	// with the reason. An entry no job uses is a finding.
	forkCheckouts map[string]string
	// readOnlySecrets names the secrets that cannot write anything, each
	// with the reason. Any other secret a job reads makes it credentialed.
	readOnlySecrets map[string]string
	// taggedImages names the jobs that may run an action of
	// containerActions while they hold a credential
	// ("<workflow file>/<job id> <owner>/<repo>"), each with the reason its
	// image is not named by digest and who accepts the identity the job can
	// mint. The audit holds such a job to a token that writes nothing but
	// id-token, to cache-mode: none and to no secret. An entry no job uses
	// is a finding.
	taggedImages map[string]string
}

// repoPolicy is this repository's policy.
var repoPolicy = policy{
	// No job pushes with the checkout's token: the Homebrew tap is pushed
	// with a deploy key of its own, winget through komac and WINGET_TOKEN,
	// and releases through gh/GoReleaser with GITHUB_TOKEN passed in env.
	checkoutCredentials: map[string]string{},
	forkCheckouts: map[string]string{
		"sonar-fork.yml/sonarcloud": "SonarCloud reads the tree of a fork's pull request as data, once the owner has approved its commit; test/release/sonar_fork_test.go holds the job step by step (D44)",
	},
	readOnlySecrets: map[string]string{
		"GITHUB_TOKEN":       "what it may do is the job's permissions block, which the write-permission half of the rule judges",
		"DOCKERHUB_USERNAME": "an account name, not a credential",
	},
	taggedImages: map[string]string{
		"scorecard.yml/analysis ossf/scorecard-action": "the OpenSSF results API takes a run's results only from a job whose every step uses an action it approves, and a step that names the image by digest is not one, so the action pinned by its commit is the form that publishes. The identity the job can mint names scorecard.yml: npm, PyPI and nuget.org refuse it, because their trusted publishers name release.yml and the release environment, and so does every cosign and gh attestation command this repository runs or documents, because each names release.yml or publish-image.yml as the signer (test/release holds the documented ones to that). The job has no attestations: write either, so it cannot add an attestation to the repository. The MCP Registry accepts it, since its GitHub login gives io.github.jmrplens/* to any workflow of the owner's repositories, and nothing here can narrow that",
	},
}

// installer is an action that downloads a tool: the input naming its
// version, an input naming a file that pins it instead, and any further
// condition its inputs must meet for the download to be verified.
type installer struct {
	versionInput string
	fileInput    string
	extra        func(with map[string]scalar) string
	// verifies says how the action checks what it downloads (doc only).
	verifies string
}

// installers are the tool-installing actions the workflows use. A step that
// names one must pin the version exactly (or through the file input).
var installers = map[string]installer{
	"sigstore/cosign-installer": {
		versionInput: "cosign-release",
		verifies:     "a bootstrap cosign held to SHA-256s in action.yml, which verifies the requested release's signature",
	},
	"goreleaser/goreleaser-action": {
		versionInput: "version",
		verifies:     "checksums.txt, and its cosign signature when cosign is on PATH",
	},
	"golangci/golangci-lint-action": {
		versionInput: "version",
		extra:        golangciInstallMode,
		verifies:     "install-mode goinstall: go install, held to the Go checksum database (binary mode checks nothing)",
	},
	"actions/setup-go": {
		versionInput: "go-version",
		fileInput:    "go-version-file",
		verifies:     "nothing: a runtime toolchain from GitHub's manifest; the version is pinned, the bytes are trusted to GitHub",
	},
	"actions/setup-node": {
		versionInput: "node-version",
		fileInput:    "node-version-file",
		verifies:     "nothing: a runtime toolchain from GitHub's manifest; the version is pinned, the bytes are trusted to GitHub",
	},
	"pnpm/action-setup": {
		versionInput: "version",
		fileInput:    "package_json_file",
		verifies:     "a bootstrap pnpm installed with npm ci from the action's committed lockfile (integrity hashes)",
	},
}

// golangciInstallMode refuses golangci-lint-action's default binary mode,
// which downloads a release archive and checks nothing about it.
func golangciInstallMode(with map[string]scalar) string {
	switch with["install-mode"].value {
	case "goinstall", "none":
		return ""
	}
	return "golangci-lint-action's binary install mode checks no checksum: set install-mode: goinstall (go install, held to the Go checksum database)"
}
