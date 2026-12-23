# Writing an action's help: parameters, examples, next steps

The help a model reads about an action is written by hand, action by action
(D59 in [decisions.md](decisions.md)). Nothing generates "Returns:" prose.
This page is the procedure for whoever writes it, usually for one domain at a
time. `passkey` is the worked example: `internal/tools/passkey/actions.go` has
every kind of entry this page describes.

## What a help change touches

A change that only writes the help of one domain touches these files:

- the domain's overlay, `internal/tools/<package>/actions.go`, and only the
  help data in it (`Params`, `Example`, `NextSteps`, `NoNextSteps`);
- its baseline file, `docs/discovery-baseline/<domain>.json`, which may
  only lose lines;
- its two regenerated reference pages,
  `site/src/content/docs/{,es/}reference/tools/<domain>.md`;
- the token figures the documentation quotes (README.md, `tool-surfaces`,
  `faq`, `install/clients`, EN and ES), if `make audit-tokens` says they no
  longer hold.

Two things reach further than one domain, so say so in the pull request, or
propose them in an issue first:

- a new common default in `toolutil.CommonParamDescriptions`: it closes items
  in other domains' baselines, so the pull request also shrinks those files
  (`make discovery-baseline`). Give the name, the text and every action that
  takes the name.
- a description that belongs in Arcane itself (a `doc:` tag on a request
  type): name the request type, the field and the text you would propose, so
  that it can be offered to getarcaneapp/arcane.

## What is missing, domain by domain

```bash
make discovery                  # totals and open items per domain
make discovery DOMAIN=backup    # one domain's open items, action by action
```

An action's open items are:

- `param:<path>`: a parameter with no description: Arcane gives none, the
  overlay writes none, and no common default applies. The path names
  top-level and nested parameters alike (see below).
- `param-filler:<path>`: a parameter whose description this server did not
  write (Arcane's, or a hand-written schema's `jsonschema` tag) and that the
  rules of a hand-written description judge filler: under 20 characters
  ("Image tags"), the name restated ("Container ID" for `containerId`),
  or an ID that does not name, in backticks, an action that produces it
  (`toolutil.FillerProblem`). A note on the path closes it, held to every
  rule below. Not judged: the server's own `environmentId` text (no note
  may replace it) and a common default (a common default already replaced
  Arcane's filler on `search`, `sort`, `order`, `start` and `limit`).
  Arcane's filler is replaced by hand like a missing description.
- `example`: no example call, for an action that takes parameters.
- `next-steps`: the action has decided nothing about next steps: it declares
  neither `NextSteps` nor `NoNextSteps`.

`docs/discovery-baseline/<domain>.json` lists the open items of one
domain, one file per domain. `make check` runs `make check-discovery`,
which fails on an item a file does not list (a new action without help, or
help removed), on a listed item that is done, on a missing domain file, on a
file for no domain and on an action listed in another domain's file. After
closing items, shrink your domain's file and commit it with the help:

```bash
make discovery-baseline DOMAIN=backup   # rewrites docs/discovery-baseline/backup.json only
```

(`make discovery-baseline` without `DOMAIN` rewrites every file; keep that
for changes that are not one domain's.) A help change never grows its
file: if `make discovery-baseline DOMAIN=<domain>` adds a line, a change
removed help or broke a rule's assumption, so fix that instead.

## Where to write it

In the domain's overlay, next to the action's `Usage`:

```go
ActionRename: {
    Usage: "...",
    RelatedActions: []string{ActionList, ActionStepUpPassword},
    Params: map[string]toolutil.ParamNote{
        "id":   {Description: "ID of the passkey to rename, from `passkey.list`.", Example: examplePasskeyID},
        "name": {Description: "New display name of the passkey, 1 to 128 characters.", Example: examplePasskeyName},
    },
    Example:     map[string]any{"id": examplePasskeyID, "name": examplePasskeyName, "stepUpToken": exampleStepUpToken},
    NoNextSteps: "The answer is the renamed passkey's summary, which already shows the new name.",
},
```

- `Params` describes parameters one by one, keyed by path, without
  replacing the schema: the type, enum, format, bounds and required list
  stay Arcane's. A note replaces Arcane's description when there is one, so
  write it only where Arcane's is missing, wrong or useless to a model
  (`"Search query"` on a parameter that searches full paths is worth
  replacing).
- `Example` is one call's `params` object, as a model passes it.
- `NextSteps` are sentences shown after a successful call, before the related
  actions. `NoNextSteps` is the reason an action has none. Declare exactly
  one of the two.

Hand-written actions (a `Handler` and an `InputSchema` of their own) take
their descriptions from the `jsonschema:"..."` tags of their input struct;
`Params` works for them too.

## Parameter paths: nested fields

A key of `Params`, and the `<path>` of a `param:` item, names a property at
any depth:

| Path | Names |
| --- | --- |
| `name` | a top-level parameter |
| `hostConfig.restartPolicy` | the property `restartPolicy` of the object `hostConfig` |
| `mounts[].type` | the property `type` of each item of the array `mounts` |
| `labels{}.value` | the property `value` of each value of the map `labels` (an object whose `additionalProperties` is a schema) |

These combine (`hostConfig.portBindings{}[].hostPort` in `container.create`:
the host port of each binding listed under each container port). A step
through a `$ref` does not show in the path: the path is the shape of the
arguments a caller writes. No property name of the catalog holds `.`, `[`,
`]`, `{` or `}` (`TestCatalog_PropertyNamesFitPaths` holds that), so a path
reads one way only. A note on a path the action does not have fails the
catalog build and lists the parameters next to it.

`$defs`: many bodies reuse a schema under `$defs` (`#/$defs/Mount`) in
several places. The rules:

- Notes apply to the action's own copy of its schema, so a note never
  reaches another action, even one that shares the same schema or `$defs`.
- A note on a property inside a `$defs` schema describes that property
  everywhere the action's schema uses it (`mounts[].type` and
  `hostConfig.mounts[].type` are the same field when both refer to
  `Mount`). So write one note for it: two notes that reach the same
  property fail the build. `make discovery` lists such a property once,
  under its first path in name order (depth first), and a note on any of its paths closes
  it.
- A note on the referring property itself (`hostConfig.restartPolicy`, which
  holds `{"$ref": ...}`) sits beside the reference and describes that use
  only; the `$defs` schema keeps its own description.

Common defaults (`toolutil.CommonParamDescriptions`: `search`, `sort`,
`order`, `start`, `limit`, `jobId`, `runId`, `userId`, `timeFormat`,
`locale`) fill top-level parameters only
(a nested `limit` or `order` inside a body seldom means "page size" or
"sort direction"), where Arcane gives no description or one the rules judge
filler ("Search query", "Column to sort by", "Limit"). They never replace a
good description of Arcane's, and a note replaces them. So the list
parameters need no note unless your action's says more than the default
(which fields `sort` takes, what `search` matches): then write one. Where
Arcane's own text is good but the common one says more (`user.create`'s
`timeFormat`, "Preferred time display format"), the note quotes the
default, `Description: toolutil.CommonParamDescriptions["timeFormat"]`,
adding what is particular to the action, so the text lives in one place.

`environmentId` takes no note where the server writes its description
itself: on every `/agents/{id}/...` sub-resource and on a
hand-written action's optional `environmentId` (which environment a call
lands on when it is left out: `ARCANE_ENVIRONMENT_ID`, or the action's own
default). The build refuses one there. Where `environmentId` is Arcane's
own required parameter (`environment.get`, `update`, `delete`, an event or
credential scope) it is an ordinary parameter: its `param-filler` item is
open and a note closes it.

## The rules the build enforces

`ApplyParamHelp` (run when the catalog is built, so by every test and by
`make check`) refuses help that a model would gain nothing from. The rules
apply to what this server writes (`ParamNote`, `NoNextSteps`, `Example`,
`CommonParamDescriptions`), never to Arcane's own descriptions.

- **Served text** (D47): printable ASCII, no `;`, in descriptions, reasons
  and the JSON of every example. Backticks in a description or reason are
  for action IDs only: any `` `a.b` `` in lower case is read as an action and
  must exist, so write a field path such as status.state without them. An
  example value holds no backtick.
- **At least 20 characters** for a description or a `NoNextSteps` reason.
  Twenty characters is three or four words: enough for "ID of the job, from
  `job.list`." or "Sort direction: asc or desc.", too few for anything but a
  name or a type restated ("Container ID.", "Search query").
- **Not the name restated.** A description whose words are all words of the
  parameter's name (split at case changes, `Id`, `ID` and `IDs` alike), apart
  from padding such as "the", "of", "value", "parameter", is refused: "The
  container ID." for `containerId` says nothing the name does not.
- **An ID names the action that produces it.** The description of a
  parameter named `id`, `ids` or ending in `Id`, `ID`, `Ids` or `IDs` holds
  an action in backticks (`` `container.list` ``), and every action named in
  backticks in any description or reason must exist. An ID that no action
  produces (an AWS access key ID, a CVE ID, an OIDC client ID) is marked
  `ExternalID: "<where it comes from>"` (for example "issued by the S3
  provider with the bucket's credentials"), held to the text rules, and its
  description says where it comes from instead. `ExternalID` fails on a name
  that is not an ID, on `id` and `ids` (the domain's own objects), and on an
  ID named after a catalog domain (`containerId`, `imageId`,
  `s3DestinationId`: an action of that domain produces it). `make discovery
  DOMAIN=<domain>` lists every external ID with its source, and every
  `EmptyInExample` with its reason, for review.
- **Examples are checked against the schema**, each `ParamNote.Example`
  against its property's own schema (bounds, formats, enums, nested shapes,
  `$ref` resolved) and the whole `Example` against the action's input
  schema, with the validator the dispatcher uses on a real call
  (`jsonschema-go`).
- **No placeholder text** in a description or reason: `TODO`, `FIXME`,
  `TBD` (any case, as a word of its own: `todo-list-app` is a name),
  `changeme`, `lorem ipsum`, `xxx`, `your_...`, `n/a`
  (`textPlaceholderPatterns`). Prose may quote real template syntax
  (`${KEY}` in Compose, `{{.Name}}` in a Docker format); a whole example
  value that is a template slot is still refused.
- **No placeholders.** An example value (at any depth) is refused when it is
  one of the words in `placeholderValues` (`internal/toolutil/helptext.go`:
  `string`, `example`, `foo`, `bar`, `test`, `value`, `TODO`, `changeme`,
  `xxx`, `id`, `name`, an empty string ...), matches a pattern of
  `placeholderPatterns` (`<...>`, `{{...}}`, `${...}`, `your_...`, three x in
  a row, `TODO`, `FIXME`, `lorem ipsum`, the nil UUID), or is 0 or less (or a
  string starting with `-`) for an ID. A value
  of the property's enum is never a placeholder (`test` is fine where the
  enum offers it). The list and the reason for each entry live in that one
  file.
- **An empty string only where it is declared.** A required string that
  refuses null and that Arcane ignores in the call an example shows (the
  `aws*` fields of `registry.create` for a generic registry) can only
  honestly be `""` there. Its note declares it, with the reason, one path
  at a time: `ParamNote.EmptyInExample: "<why Arcane ignores it>"` (held to
  the text rules, not served). It allows `""` at that path of the action's
  `Example` and nowhere else (not in the note's own `Example`, not at
  another path with the same name). It fails on a property that is not
  required or not a plain string (leave it out or show null instead), and
  when the `Example` holds no `""` at the path, so a declaration nothing
  uses does not stay. Verify in Arcane's source that the field is ignored
  before you declare it.
- **One next-steps decision**: `NextSteps` and `NoNextSteps` together fail.

The rules catch help written in a hurry; they do not make help good. A
description that adds one word to a restated name ("The search query
string to use.") passes them and is still useless: the rules are the
floor, the review is what judges the help.

## Parameter descriptions

- Say what the value is and where it comes from: the action that returns it,
  in backticks (``ID of the volume backup, from `volume_backup.list`.``),
  the field of another action's result (``mfa.transactionId in the answer
  of `auth.login` ``), or the format the caller builds (`cron expression,
  five fields`).
- Add what the schema cannot say: units (seconds, bytes), the default Arcane
  applies when it is left out, what an empty value means, a limit Arcane
  enforces in code but not in the schema.
- Do not restate the type or the enum values, and never contradict them: an
  example the schema refuses fails the catalog build.
- As long as the facts need and no longer, ending with a period: short for
  clarity, a model reads a clear sentence better than a padded one. Token
  cost is not a reason to leave a fact out: the size of the individual
  surface drives no decision.
- No bare local URL (`http://localhost...`, `http://127.0.0.1...`): the reference page renders it as a link and the site's link validator refuses it; write "plain HTTP on localhost".
- No dashes for punctuation. Action IDs go in backticks with their canonical
  ID (`domain.action`); they are served as written on every surface.
- Read Arcane's source at the vendored tag (`api/ARCANE_VERSION`) before you
  write what a parameter does. A description is a claim the server makes.
- Upstream first where it fits (D59): when the description would help any
  client of Arcane's API and Arcane's request type lacks a `doc:` tag, name
  it in the pull request as a candidate for Arcane. Write the overlay note
  anyway: the vendored
  release does not carry the tag yet, and some text is specific to this
  server (an action ID to call first, a default this server fills).
- A top-level parameter name that means the same on every action that
  takes it is a candidate for `toolutil.CommonParamDescriptions`: check
  every action that takes the name (`search` is a free-text filter
  everywhere, `id` is not) before you propose it
  ([What a help change touches](#what-a-help-change-touches)).

## Examples

- Satisfy the schema: required parameters present, no unknown ones, the
  right types and bounds.
- Show the common call, not every parameter: the required ones plus the one
  or two a caller usually sets.
- Where each goes: a `ParamNote.Example` is the property's `examples` in
  the input schema, so it is served wherever the schema is (the individual
  surface's tool list, the top `arcane_find_action` matches,
  `arcane://tools/{id}`); give one where the value's shape is not obvious
  (a cron expression, an image reference, a credential's fields). The
  whole-call `Example` is served in the top `arcane_find_action` matches,
  `arcane://tools/{id}` and the reference.
- Use values with the real shape, read from Arcane's source: a version 4
  UUID where Arcane makes `uuid.New()` IDs, a token of the length and
  alphabet Arcane issues, a full image reference, a cron expression, a
  WebAuthn credential as a browser serializes it. Make them plainly not
  real: hosts under `example.com`, no real token, key or password. Share
  repeated values through package constants, and say in a comment where
  their shape comes from, as passkey does.
- `confirm` is never part of an example: it is outside `params`.

## Next steps, or why none

- Write `NextSteps` when the result hands the caller something to follow:
  an `activityId` to watch with `activity.get`, an ID to use, something
  shown only once to store, a count that calls for an action when it runs
  low.
- One to three sentences, each naming the next action in backticks
  (`` `activity.get` ``): the backticks let the server spell it for the
  calling surface and drop the sentence when that action is not served. The
  catalog build fails on a name that is not an action.
- Do not repeat the related actions list, and do not ask to re-read what the
  answer already shows ("check the new name with `passkey.list`" after a
  rename that returns the renamed passkey). A next step says when and why.
- Otherwise write `NoNextSteps: "<reason>"`: what the answer is and why
  nothing follows from it ("The answer is only a confirmation message: the
  passkey is gone and nothing carries over."). The reason is not served; it
  records the decision for the reviewer and closes the `next-steps` item.

## Checking your domain

```bash
make discovery DOMAIN=<domain>          # no open items left (or only those you leave on purpose)
go test ./internal/tools/... ./internal/toolutil/...
make gen-tool-reference                 # the reference shows parameters, example and next steps
make discovery-baseline DOMAIN=<domain> # shrink your domain's baseline file
make check                              # every gate, the catalog's build rules included
make lint lint-md check-dco
```

A help change edits only data in the overlay, so D48 (condition
coverage and mutation testing) does not apply to it: a domain package such
as `internal/tools/passkey` has no tests of its own, and its help is held by
the build's rules and `internal/tools`' tests, which `make check` runs. Run
the gates above instead. A change to code (a handler, a schema of its own) is
not a help change and follows D48 as usual.

The help is served on every surface: descriptions in every input schema,
nested ones included (the individual surface's tool list,
`arcane_find_action` matches, `arcane://tools/{id}`), the example in find
matches, `arcane://tools/{id}` and the reference, and the next steps after
a successful call, in `arcane://tools/{id}` and in the reference. The
reference lists every top-level parameter and each nested one that has a
description.
