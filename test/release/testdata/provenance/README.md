# A real attestation bundle

`github_provenance_demo-0.0.12-py3-none-any-bundle.jsonl` is a Sigstore bundle
made by GitHub's `actions/attest-build-provenance` for
`github_provenance_demo-0.0.12-py3-none-any.whl`, the file beside it (SHA-256
`ae57936def59bc4c75edd3a837d89bcefc6d3a5e31d55a6fa7a71624f92c3c3b`). Both are
copied unchanged from the GitHub CLI's test data, `pkg/cmd/attestation/test/data/`
of [cli/cli](https://github.com/cli/cli) at commit
`9490d204a2ba95434153dedce99898ce9f281426`, under the MIT License, whose text is
`LICENSE.cli` here.

`test/release/provenance_test.go` holds `scripts/release_provenance.py` to them,
so a change in the shape real bundles have (field names, payload encoding)
fails a test rather than a release.
