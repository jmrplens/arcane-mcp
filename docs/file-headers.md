# Copyright and license headers

Every source file of this repository opens with two lines naming its copyright
holder and its license, and `make check-file-headers` fails a file that does
not. This page says what the lines are, which files carry them and where, how
a generated file gets them, and what to do with a file this repository did not
write. It follows gitlab-mcp-server's `docs/development/file-headers.md`
(D58).

## The two lines

```go
// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT
```

The first is the copyright statement, naming the holder [LICENSE](../LICENSE)
names; the second names the license LICENSE grants in the form
[SPDX](https://spdx.dev/learn/handling-license-info/) defines for a comment
near the top of a file. They answer the OpenSSF Best Practices criteria
`copyright_per_file` and `license_per_file`, so that a file copied out of the
repository still says whose it is and under what terms.

The year is the one LICENSE carries and it is the same in every file: the
lines are a notice for the project, not a record of when each file was
written. Both are constants in `cmd/internal/fileheader`,
`CopyrightStatement` and `LicenseStatement`, beside `Go`, the form a Go file
opens with.

They are comments and nothing else: no tool, prompt, resource or result the
server serves carries them (D47).

## Which files

The files git holds in its index and the untracked ones it would add, so what
`.gitignore` keeps out (`dist/`, `site/node_modules`) is never judged. That
includes `plan/`, a local working area that is git-ignored and never
published (`make check-plan-untracked` fails if one of its files is tracked);
the gate skips it by name too, so a checkout whose `.gitignore` does not list
it yet is safe from the fix mode. Of the rest, the source files:

| Kind | Files | Comment | Kept above the header |
| --- | --- | --- | --- |
| Go | `*.go`, `testdata` included | `//` | nothing: the header comes before any build constraint |
| Shell, PowerShell, jq, Make | `*.sh`, `*.bash`, `*.ps1`, `*.psm1`, `*.jq`, `*.mk`, `Makefile` | `#` | a shebang |
| Python, Ruby | `*.py`, `*.rb` | `#` | a shebang, and an encoding declaration on line 1 or 2 |
| Dockerfile | `Dockerfile` | `#` | the parser directives (`syntax`, `escape`, `check`) |
| JavaScript, TypeScript | `*.js`, `*.mjs`, `*.cjs`, `*.jsx`, `*.ts`, `*.mts`, `*.cts`, `*.tsx` | `//` | a shebang |
| CSS | `*.css` | `/* ... */` | a `@charset` rule |
| Astro | `*.astro` | `//` | the `---` fence that opens the frontmatter |

What stays above the header is what stops working anywhere else: the kernel
reads a shebang only as a file's first line, Python and Ruby read an encoding
declaration only on the first two, BuildKit stops reading parser directives at
the first comment, a browser honours `@charset` only as a stylesheet's first
bytes, and a comment in an Astro component's template would be rendered into
the page.

Documentation, data and configuration are not source and carry no header:
Markdown and MDX, JSON, YAML (the workflows included), TOML, plain text, SVG
and the images.

A Go file keeps a blank line between the header and what follows, so the
header is neither read as the package's doc comment nor joined to a
`// Code generated ... DO NOT EDIT.` line:

```go
// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// Package harness is the one route from a test to a server.
package harness
```

## The gate and the fix

`make check-file-headers` (`cmd/audit_file_headers`) fails on a source file
that does not open with the two lines where its kind puts them, and at every
comment line carrying another copyright or license notice: a comment whose
text opens with the word `Copyright` or with an SPDX tag. The word has to end
there, so a doc comment opening with an identifier such as
`CopyrightStatement` is not a notice. Each line is read alone, so a line of a
multi-line string or a heredoc that opens with a comment marker is read as a
comment too. It is part of `make check` and a step of the `generated` job of
`ci.yml`. It reads git's file list, so it runs in a checkout.

`make fix-file-headers` writes the header into every file that does not open
with it and carries no other notice, after what its kind keeps above it and
followed by a blank line, keeping every other byte and the file's mode. That
is how a new file gets it, though writing the two lines by hand is as good.

## Generated files

A generated file carries the header because its generator writes it, never by
an edit of the output: `cmd/gen_actions` opens every Go file it writes
(`zz_generated_actions.go`, `zz_generated_domains.go`, and the `actions.go`
and `doc.go` it scaffolds for a new domain) with `fileheader.Go`, before the
`// Code generated` line, and `TestRun_EveryWrittenFile_OpensWithTheFileHeader`
holds it there. A new generator that writes source does the same; the gate
fails its output otherwise. The other generators write documentation and data
(the tool reference, `llms.txt`, JSON and YAML records, SVG and PNG assets),
which carry no header.

Two release scripts write source the gate never reads, since it exists only in
what they publish. `scripts/build_pypi.py` writes the two modules of the wheel's Python
package, `__init__.py` and `__main__.py`, into every wheel, and `scripts/update-homebrew-tap.sh`
writes the formula it commits to the Homebrew tap. Each opens what it writes
with the header and a blank line, from a `FILE_HEADER` of its own spelled on
one line (the gate reads each line of the script alone and would take a line
of a multi-line string opening with the notice for a second copy of the
script's own header). Tests in `test/release` hold each to the header the
script itself opens with: `TestPyPIScripts_StandInBinaries_BuildValidateAndRefuse`
reads both modules of the six wheels, and
`TestHomebrewFormula_Rendered_PinsEveryBinaryAndTheLicenceTexts` reads the
formula and runs its leading comments under Ruby, which shows the
`frozen_string_literal` magic comment still read below the header.

## A file this repository did not write

No source file of the kinds in the table above comes from another project
today. One that did would keep the notice it came with, so the gate never
stamps this project's header on it: its own notice fails the gate at its line,
and the fix mode leaves it alone. Bringing one in is therefore a change to the
gate as well, declaring that file with the reason it is kept as it came, in the
change that adds it.

Some data files do come from other projects. The gate does not read data, so
these need no change to it. Each is kept as its project publishes it, apart
from what the table says, with its licence text beside it:

| Files | From | Licence text |
| --- | --- | --- |
| `api/arcane.openapi.json`, normalised by `make update-spec` | Arcane, BSD-3-Clause | `api/LICENSE.arcane` |
| The three schemas in `test/release/testdata/winget/` | winget-cli, MIT | `test/release/testdata/LICENSE.winget-cli` |
| `mcpb-manifest-v0.3.schema.json` and `server.schema.2025-12-11.json` in `test/release/testdata/` | The MCP projects, moving from MIT to Apache-2.0 | `test/release/testdata/LICENSE.mcp` |
| The two schemas in `test/release/testdata/agent-plugins/` | agent-plugins-spec, Apache-2.0 | `test/release/testdata/LICENSE.agent-plugins` |
| The attestation bundle and the wheel in `test/release/testdata/provenance/` | GitHub CLI, MIT | `test/release/testdata/provenance/LICENSE.cli` |

`test/release/testdata/README.md` and `test/release/testdata/provenance/README.md`
give the exact origin of the test data. A new data file from another project
comes with its licence text and a line in this table. If a release binary
embeds it, `cmd/gen_third_party_notices` must also write that licence into
`THIRD_PARTY_NOTICES`, as it does for Arcane's document.

## Changing the holder or the year

The header is the two constants of `cmd/internal/fileheader`, LICENSE, and the
two lines in every file. A change to the constants makes every existing header
a notice other than the new one, which the fix mode does not rewrite, so the
change is a bulk rewrite of those two lines across the tree, verified with
`make check-file-headers` and the build, in the same change as the constants
and LICENSE. The `FILE_HEADER` of `scripts/build_pypi.py` and of
`scripts/update-homebrew-tap.sh` are copies the gate does not read, and their
tests fail until each follows its script's own header; the Markdown that shows
the header (this page, `AGENTS.md`, `CONTRIBUTING.md`) is checked by nothing.
`git grep` for the copyright statement finds every copy.
