# Design decisions

Comments, tests and documentation of this repository cite a design decision
by its number (`D47`). Each entry here says what the rule is today and why. A
number that is missing belongs to a decision that nothing in the repository
cites. When a rule changes, its entry is rewritten in the same change as the
code, so this page describes the present and not the history.
`TestDecisions_EveryCitedNumber_HasAHeading` in `test/release` fails when a
number is cited and has no entry.

## D5: Input schemas come from Arcane's OpenAPI document

The input schema of every action is built from the operation in Arcane's own
document, not from Go structs: the path parameters, the query parameters and
the properties of the JSON body become one object. The body stays whole under
`body` only when it is not an object or when one of its names is taken. The
model sees what Arcane validates against, and a wrong argument is refused
before a request is sent.

## D7: The environment has a default

The `{id}` of `/environments/{id}/...` is served as the optional argument
`environmentId`, and its default is `ARCANE_ENVIRONMENT_ID` (`0`, the local
environment, when unset). Most routes have this parameter, so asking for it on
every call would only add work and mistakes.

## D10: Safety: what changes state and what asks first

An action whose method is not GET or HEAD changes state, unless
`api/actions.yaml` says otherwise, and one that removes state or replaces it
for good is destructive and needs `confirm: true`. Read-only mode takes every
state-changing action out of the catalog, and safe mode answers with a preview
of the request. Previews and questions hide credentials, the values of
environment variables, build arguments and request headers, the Dockerfile
instructions of a commit, all of a webhook's URL but its host and the login of
any other URL, and show contents as their size, because the text goes to a
client and often to its logs. They judge by the argument's name, so a secret
inside other text (a command, a label, a driver's option, a build's cache
option) is shown. The request state that binds an answer to its question is an
HMAC of the whole call, not a plain digest that would let a reader of the result
test guesses of a hidden value. Its key comes from the Arcane API key and URL,
because over stateless HTTP another replica may get the answer, but only when
Arcane generated that key. A client could test guesses of a login's password or
of a static API key against a state made from it, outside Arcane and unseen, so
with those the key is made from the credential, the URL and a random key drawn
per process: another replica, or the server after a restart, refuses the answer
and runs nothing, and so does the same process for another credential or
instance.

When only some calls of an action destroy something, a condition on the
arguments (`DestructiveWhen`) decides, or a read of Arcane (`ConfirmCheck`)
when the arguments cannot tell. Both ask when in doubt: a value or an answer
that cannot be judged counts as destructive. `podman.kube_play` always asks,
because a Secret in its manifest replaces the Podman secret of that name and
this server does not read the manifest.

Installing or calling code of a third party always asks. `plugin.install` runs
a plugin's native code on the manager and on every enabled agent, so a first
install asks too, although it deletes nothing. `plugin.call` asks every time,
because Arcane says nothing about what a plugin's command does, and `job.run`
asks for a plugin's schedule too, so that a plugin's command always asks,
whichever action starts it. `environment.sync` does not ask: it gives an agent
the plugins whose install was already approved on the manager. The method `$api`
of `plugin.call` runs any Arcane operation, so it is refused before anything is
asked: the operation has its own action, with its own confirmation and
exclusions.

The question names at most six arguments and cuts long values, so an action
whose approval depends on one argument repeats it in its note
(`ConfirmNote.Values` for one value, `ConfirmNote.Lists` for a list), for
example the registry and the SHA-256 of a plugin. Such a value, or each entry
of such a list, is shown up to 300 characters, without a login, and the host of
its URL is always complete.

## D16: Tests

Unit tests run against `httptest` fakes, and every action has to be reachable
on the three tool surfaces. The live suite in `test/e2e` starts real Arcane
managers and agents in Docker and drives the built binary, because a fake only
repeats what we believe about Arcane. Coverage of the unit tests may not fall
under 90%.

## D19: A public route gets no credential

The operator's credential is sent only to the routes that need it. A public
route (login, version, health and similar) gets none, except where Arcane's
environment proxy asks for one, and a route with a key parameter of its own
gets that key alone. When Arcane answers 401, the hint names the credential
that was really sent, so nobody is told to check the wrong key.

## D20: Text for the model, the whole value beside it

The text of a result is Markdown sized for a model, and `structuredContent`
holds the complete value. The text says what it leaves out, instead of
repeating the JSON, which would send everything twice. The exception is
`container.get` (and the actions that return the same object): it hides the
environment values that Arcane marks as secret unless the call asks for them.

## D21: Limits of the HTTP transport

Keys, sessions, concurrent requests, body size, JSON depth and idle time all
have a bound, and a full server refuses the new client instead of dropping one
that is working. A session belongs to the key that opened it. A refusal before
authentication never reads the body, and every refusal is a JSON-RPC error
whose code is the HTTP status × -100, so a client can tell them apart.

## D22: One dispatch path: confirmation, audit record, deadline

Every surface runs an action through `toolutil.Dispatch`. A destructive call
without `confirm: true` asks the user through MCP elicitation when the client
supports it, and is refused otherwise. Every call leaves one audit record with
its outcome and never the values of its arguments, and every action runs under
`ARCANE_MCP_ACTION_TIMEOUT`. The live suite reads the audit records to
confirm its calls, so their format is held by tests on both sides.

## D23: Stateless HTTP is an option

`ARCANE_MCP_HTTP_STATELESS` serves Streamable HTTP without sessions, and it is
off by default. Many clients still speak a protocol revision that needs a
session for the server to ask the user a question, and those would lose the
confirmation of D22.

## D24: Who may use the HTTP listener

`ARCANE_MCP_HTTP_AUTH` picks between a shared token and the caller's own
Arcane API key, which is checked with `GET /api/auth/me` before anything is
built for it. Failed attempts have a budget per client address, and each key
can have a rate limit. The operator's login is never lent to a client's key,
and a setting that the chosen mode would ignore stops the server, because an
ignored safety setting looks like a working one.

## D25: Data resources are views of catalog actions

A resource such as `arcane://environments` names one read action and runs it,
with the same credential and the same exclusions as the tool. A client may load
resources without anyone asking, so they are redacted: the positions that can
hold a secret are listed one by one, because a filter on key names both misses
secrets and hides harmless values.

## D26: Prompts are workflows over the catalog

A prompt describes a task as a list of actions, and leaves out those the
server does not offer. Its arguments are quoted data: the text tells the model
that they are not instructions.

## D27: Completions come from the catalog's list actions

Argument completion for prompts and resource templates runs the matching list
action with the caller's credential. An action that is excluded completes
nothing, and a failure gives an empty list, because a missing suggestion must
not break the client.

## D28: Several Arcane instances

`ARCANE_URL` holds one URL or a list of `name=url`. Over HTTP a client picks an
instance with `X-Arcane-URL`, and only a listed one is accepted, so a request
cannot send the server to another address. Over stdio the operator picks it
with `ARCANE_MCP_INSTANCE`. A redirect to another origin is never followed,
since the credential would go with it. A refused URL that may hold a password
is not quoted in the error.

## D29: How a release is built

A release is a tag on `main` equal to `VERSION`. The workflow runs the same
gates as a pull request, builds a draft, signs the checksums, adds the build
provenance, builds every binary again from a clean checkout to prove that it
comes out byte for byte the same, and only then publishes. Each channel (npm,
PyPI, the image and the rest) is a reusable workflow with the same inputs, so
a rehearsal runs the whole chain without publishing. v3.0.0 was the first tag
to go through it.

## D31: Container image

One image for amd64 and arm64 is published under one digest, signed, with its
provenance and SBOM. It holds the static binary on a distroless base pinned by
digest and runs as a user other than root, without a shell. `X.Y` and `latest`
move only for the newest release.

## D32: TLS, unix socket and probes of the listener

The listener can serve TLS (1.2 or newer) and reads a renewed certificate
without a restart, or listen on a unix socket that is never open wider than
its configured mode. `--probe` checks a running server from the inside, since
the image has no shell. A stop can be delayed after `/readyz` turns
unready, so that a load balancer stops sending traffic first.

## D33: Output schemas are relaxed

An output schema states the types that Arcane documents, but requires no field,
allows null and extra fields, and has no limits on values. Arcane sometimes
answers with something its document does not describe, and a strict client would
turn that successful call into an error. A result that still does not fit is
adapted to the schema, with a note.

## D35: Documentation gates and three platforms

`make audit-doc-names` fails on an action or tool named in the documentation
that does not exist, and `make audit-tokens` on a token figure that is no
longer true. `cross-platform.yml` runs the tests on Linux, macOS and Windows,
because the binaries ship for all three. A test may not recover from a real
memory fault (a nil dereference): on Windows a Go bug (golang/go#81238) can
then corrupt memory and fail another test.

## D36: npm

`@jmrp.io/arcane-mcp` is a small launcher over one package per platform, each
with a release binary held to the signed checksums. It has no install script
and downloads nothing at run time. Publishing uses npm's trusted publishing, so
no token is stored.

## D37: PyPI

`jmrplens-arcane-mcp` is one wheel per platform whose command is the release
binary itself. The name has a prefix because `arcane-mcp` on PyPI is somebody
else's project. The wheels are built and checked in one job and uploaded by
another, which receives their SHA-256: only the job that builds nothing holds
the publishing identity. Only trusted publishing is used.

## D38: NuGet

`jmrplens-arcane-mcp` is a .NET tool that points to one package per platform,
each with a release binary. The package names have the same prefix as on PyPI,
and building is separated from publishing in the same way.

## D41: A release is read back after it is published

A job that can only read downloads what every channel serves and compares it
with the signed checksums. A failure in one channel, or a file changed on the
way, is then found by the project and not by a user.

## D42: Which Arcane release an instance runs

The server reads the version of each instance in the background and logs a
warning when its major or minor differs from the catalog's. It refuses nothing
for that alone, because most routes stay the same between minor releases.
`/readyz` needs no credential, so it says only whether the version matches, not
which one it is.

## D43: One supported Arcane release

The catalog follows one Arcane release, the one in `api/ARCANE_VERSION`, and
the live suite runs against that one. Other releases of the same major may work
but are not tested: Arcane changes quickly, and one release tested well is
worth more than several tested in part.

## D44: Rules for the workflows

`cmd/audit_workflow_pins` holds every workflow to the same rules: actions
pinned by commit, no credential left behind by a checkout, every download
checked against a digest before use, and no unpinned code or shared cache in a
job that can write or publish. A workflow is the shortest way into a release,
so these rules are a gate and not a convention. An exception is declared in
`policy.go` with its reason. There are two: the OpenSSF Scorecard action, whose
image only a tag names, in a job that can write nothing but its own OIDC
identity, and the job below that checks out a fork's code.

A fork's code runs only where GitHub gives a fork's pull request a token that
reads and nothing more. One workflow with this repository's identity takes such
code, as data: `sonar-fork.yml` analyses a fork's pull request with SonarCloud
once its tests have run and the owner has approved its commit. A first job,
whose token only reads, takes the pull request from GitHub's API, leaves a
commit alone that an open pull request from this repository also has, because
SonarCloud's check belongs to the commit, refuses a tree with symbolic links or
submodules, and checks the coverage line by line. The job with the OIDC
identity reads the scanner's settings from `main`, and has the scanner ignore
the `.gitignore` files of the tree, which would otherwise hide code from it.
Once the tree is there it runs published actions and no command. The audit
refuses such a checkout in any other job.

Every such analysis waits for the owner, because the job reads a stranger's
files beside this repository's identity. The job is behind the environment
`sonar-forks`, which holds no secret: GitHub starts it, and lets it ask for an
OIDC token, only after the approval. The first job's summary shows what is
approved: the pull request, its exact head commit and the changes up to it. The
approval is for that commit: the approved job first asks GitHub again, and fails
if the pull request is closed or has moved on. A newer push normally cancels the
run that waits as well, once its own SonarCloud run ends, but nothing depends on
that: a pull request with a merge conflict gets no such run. GitHub creates a
missing environment with no protection, so the first job also fails unless the
owner is the environment's only reviewer and `main` its only branch. The
approval guards this job and no other: SonarCloud gives its token to any job of
this repository that can ask for the OIDC one, so who may write to the
repository is still what protects the project there.

GitHub shows these runs on the commit of `main` they started from, not on the
pull request. One that failed or waits there says nothing about `main`, and a
fork can cause it. No gate reads them.

Two things are left. The result is advice: the fork's own run reported the
coverage, and a mark in the code such as `//NOSONAR` still silences a finding.
And SonarCloud's analysers are trusted: a flaw in one of them could let a fork's
file run code beside that identity. It reads no stored secret and cannot write
to the repository, but a service that trusts every workflow of this repository
would accept it.

## D45: Updates wait seven days

Dependabot and manual updates take a version only when it is at least seven
days old, which gives time for a broken or malicious release to be found. An
exception needs a stated reason, such as a security fix. For container images
Dependabot proposes only new digests of the same tag, and it never touches
Arcane's own images, which move with the release sync.

## D47: Served text is printable ASCII without semicolons

Every name, description, guide and message this server writes for a client uses
printable ASCII and no `;`. Some MCP gateways have refused servers whose
descriptions had other characters. Arcane's own descriptions are adapted when
its document is read. Values are never changed, and neither is the data that
Arcane returns.

## D48: A change keeps its tests as strong as they were

A change to a package keeps the share of its conditions that tests evaluate
both ways, and runs mutation testing on the files it touched. Every mutant that
survives gets a new test, or is recorded as equivalent with its reason in the
pull request, and in the testing page's list of what is left when its kind is
new there. Line coverage alone does not show whether a test would notice a
mistake.

## D49: The first Arcane release of each action

`api/since.yaml` records the first Arcane release that served each route,
starting at v3.0.0. A call to an action newer than the instance is refused with
the release it needs, instead of the 404 Arcane would give. The refusal
comes only after a fresh read of the version, and an unknown version
passes.

## D50: Server card

In HTTP mode the server describes itself at `/mcp/server-card` and
`/server-card` (SEP-2127): its identity, its version and the headers a
connection needs. The card says nothing about the Arcane behind it, and never
gives a value for a header. It is served without a credential, because clients
read it before they have one, and has a rate limit of its own.

## D51: No dot segment in a request path

An argument with a `.` or `..` segment is refused before anything is sent. A
proxy in front of Arcane may resolve such a path, and `DELETE` on
`.../volumes/..` would then name the environment itself. The path is refused
and not rewritten, because a rewritten path is not the request that was asked
for.

## D52: Plain HTTP on the network is announced

A listener without TLS that other machines can reach starts with a warning.
`ARCANE_MCP_HTTP_ALLOW_PLAINTEXT=true` states that something in front encrypts
the traffic, and `false` refuses to start. The default is to serve, because in
most container setups a proxy ends TLS and the process cannot see it.

## D53: Dependencies are scanned for known vulnerabilities

Every pull request and every push to `main` checks each lockfile that git
tracks against OSV.dev, and a weekly run does it again for the source, the
binaries and two images, the published one and the one `main` would build,
since an advisory can appear in a week without changes and a fix on `main`
does not reach an image already published. An advisory can be set aside only
with a reason and a date at most six months ahead, and one for a malicious
package never can.

## D54: The major version follows Arcane's

arcane-mcp 3.x is for Arcane 3.x, so the version alone says which Arcane it
needs. `container.exec` runs without asking for confirmation: the command is
what the caller asked for, and asking twice would add nothing. Read-only and
safe mode still hold it back.

## D55: No `.env` from the working directory

Settings are read from the flags, the environment, the file named by
`ARCANE_MCP_ENV_FILE` or `--env-file`, and `~/.arcane-mcp.env`, in that order.
A `.env` in the working directory is ignored with a warning: a client starts
the server inside the project it has open, so a file in somebody else's
repository could otherwise configure it.

## D56: Endpoint mode

An HTTP server started without `ARCANE_URL` serves clients that each name their
own Arcane in `X-Arcane-URL` and bring their own key. It refuses to start with
any credential of the operator's, connects only to the networks in
`ARCANE_MCP_HTTP_ARCANE_NETWORKS` (public ones by default) and never to cloud
metadata addresses. The server built for a key connects only to the
address that answered the key check, so a name that changes its address leads
nowhere new.
Audit records identify a key by a fingerprint that is only valid in one
process.

## D58: Sign-off and file headers

Every commit carries a `Signed-off-by` line of its author (the Developer
Certificate of Origin), checked by `make check-dco`. Every source file opens
with its copyright line and an SPDX licence identifier, checked by `make
check-file-headers`, so a file copied out of the repository still says whose it
is and under which terms.

## D59: What the catalog promises about each action

Several rules about the catalog share this number.

### Hand-written help

Parameter notes, example calls and next steps are written by hand, action by
action, and a description of Arcane's that says nothing counts as missing. The
length of the text is not a reason to leave a fact out. A description that
would help any client of Arcane is also proposed to Arcane. The procedure is in
[help-metadata.md](help-metadata.md).

### Access of each action

Every action states the permission it needs in Arcane, the credentials that
Arcane accepts for it and what its handler checks beyond that. The data is
generated from Arcane's source (`cmd/gen_permissions`), and a weekly workflow
compares it with that source again. A permission that depends on an argument has
one entry for each value.

### Extra routes

The routes that Arcane serves outside its OpenAPI document are declared in
`api/extra-routes.yaml` with every parameter Arcane reads on them. Without
that record, a parameter that Arcane adds or drops would pass unnoticed.

### Output schemas on every tool

Every tool declares an output schema by default, relaxed as D33 says, and
`ARCANE_MCP_OUTPUT_SCHEMAS=off` removes them for a client that handles them
badly. A safe-mode preview is an error result without structured content,
because the action did not run and has no answer to give.

### One environment per call

An environment ID with a comma is refused. Arcane reads it as a list, and one
confirmation would then act on several environments.

### The live record

The committed record of the live suite is taken from a run of the workflow in
CI, never from a local run, so anybody can compare it with the run it names.
The first record comes from the private repository, so its run cannot be
opened; the next adopted record will name a public run. A release waits for
the live suite over stdio and over HTTP.
