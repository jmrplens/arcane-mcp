# Writing a domain's overview and sample questions

Each page of the tool reference
(`site/src/content/docs/{,es/}reference/tools/<domain>.md`) opens with what
the domain is for and a few questions a user would ask of it. The catalog
cannot say either, so they are written by hand, in English and Spanish, one
file per domain: `internal/domaindocs/domains/<domain>.json`.
`cmd/gen_tool_reference` renders them, and `cmd/gen_llms` quotes the English
overview in `llms-medium.txt` and `llms-full.txt`. container, image, project
and gitops are the worked examples.

```json
{
	"overview": {
		"en": ["What the domain covers and the actions to start from.", "What is destructive, and which other domain handles what this one does not."],
		"es": ["Lo que cubre el dominio y las acciones por las que empezar.", "Lo que es destructivo, y qué otro dominio se ocupa de lo que este no."]
	},
	"questions": {
		"en": ["Which containers are stopped on the local environment?", "..."],
		"es": ["¿Qué contenedores están parados en el entorno local?", "..."]
	}
}
```

A domain without an overview yet has `{"open": true}`: an open item. The
open items are the baseline of what is left, kept in the domain's own file
rather than in a list (as `docs/discovery-baseline/` keeps one file per
domain) so that branches writing different domains never touch the same
file. It only shrinks in practice: a file is either open or written, an
open item cannot hold text, and turning a written overview back into an
open item deletes its text, which a review sees. A domain new to the
catalog needs its file (open or written) before the build passes. CI's
`Ratchets` job fails a pull request whose open items outnumber those of its
merge base with the base branch, naming the domains newly open (a new
domain's open file counts too: write its overview in the same pull
request); `make check-ratchets` runs the same comparison locally.

```bash
go run ./cmd/gen_tool_reference -open   # the open domains, and how many are written
```

## The rules the build enforces

`internal/domaindocs.Load` runs in `make gen-tool-reference`, `make
check-llms` and `make check`, and fails on:

- a catalog domain without a file, or a file named after no domain;
- a field other than `open`, `overview` and `questions`, or a language
  other than `en` and `es`;
- an open item that holds text;
- a written one with no paragraph, or fewer than 3 or more than 6 questions,
  in either language, or a different number of paragraphs or questions in
  the two;
- English text that is not printable ASCII (the llms files quote it, and
  models fetch them), or a semicolon in either language (D47: so the
  English overview can be served by the server as it is; the Spanish one
  is only on the site, and kept to the same punctuation);
- an action named in backticks that does not exist, or English and Spanish
  texts that name different actions;
- a link into the site in the other language's pages (a Spanish text links
  `/arcane-mcp/es/...`), or to the reference page of no domain.

## How to write one

- Read the domain's reference page and the overlay's usage notes first:
  the overview claims nothing the actions do not do. Name the action a
  reader starts from (the one that lists the IDs every other action takes)
  in backticks, and say which actions are destructive and why.
- Two short paragraphs are usually enough: what the domain covers, then
  what is destructive and which other domain handles the neighbouring
  task, linked (`[Projects](/arcane-mcp/reference/tools/project/)`).
- Questions are what a user types, not action names: "Which containers are
  stopped?", "Redeploy the monitoring stack with the latest images". Three to
  six, covering reading and changing.
- The Spanish text is a translation of the English one, sentence by
  sentence, with the same actions and the same links in the `/es/` pages.

## What a change to one overview touches

A branch that writes one domain's overview changes its file and the
regenerated pages (`make gen-tool-reference`: the domain's two reference
pages; `make gen-llms`: `llms-medium.txt` and `llms-full.txt`). The llms
files are shared by every domain, so two branches conflict there: resolve
by regenerating them on the merged tree (`make gen-llms`), never by hand.
Run `make gen-llms` after every merge of such a branch, even a clean one,
and commit the three files: `llms.txt` quotes the rounded sizes of the
other two, which two clean merges together can move past a rounding step
(`make check` then fails on the stale file).
