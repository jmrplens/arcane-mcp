# arcane-mcp documentation site

The bilingual (English and Spanish) documentation published at
<https://docs.jmrp.io/arcane-mcp/>, built with
[Astro Starlight](https://starlight.astro.build/) and deployed to GitHub Pages
by `.github/workflows/pages.yml`.

```bash
cd site
pnpm install
pnpm run dev      # http://localhost:4321/arcane-mcp/
pnpm test         # the tests of src/lib and of scripts/indexnow.mjs
pnpm run build    # parity checks, then the static site in dist/ (needs the network, see "Structured data")
pnpm run check    # after a build: the built pages (see "Checks")
```

Node 26 (see `.node-version`) and pnpm (the version in `package.json`'s
`packageManager`).

## Layout

| Path | What it is |
| --- | --- |
| `src/content/docs/*.md(x)` | English pages (the root locale) |
| `src/content/docs/es/` | Spanish twin of every English page, same path and slug |
| `src/content/docs/reference/tools/` | Tool reference, **generated** (see below) |
| `src/content/docs/es/reference/tools/` | Its Spanish twin, **generated** |
| `astro.config.mjs` | Site, locales, sidebar and the `remarkLocaleLinks` plugin |
| `src/data/home/en.ts`, `es.ts` | The text of the two landing pages (see below) |
| `src/data/stats.json` | The figures the site shows, **generated** (see below) |
| `src/components/home/` | The landing page's structure |
| `src/components/Head.astro` | What the site adds to each page's `<head>`: X/Twitter title, links to the page's Markdown twin and to `llms.txt`, schema.org data |
| `src/components/Header.astro`, `ThemeToggle.astro`, `Footer.astro` | What the site changes in Starlight's own header and footer |
| `src/routeData.ts` | Gives the landing pages and the 404 the navigation menu, and descriptions their figures |
| `src/lib/` | The site's own build code, with its tests beside it: `figures.mjs`, `typed-figures.mjs`, `markdown.mjs` (what is code in a page's source, by remark), `wide-tables.mjs`, `twin.mjs`, `canonical-person.mjs`, `structured-data.mjs`, `after-build.mjs` |
| `src/pages/[...path].md.ts` | The Markdown twin of every page |
| `src/styles/` | `brand.css` (palette and tokens), `typography.css`, `tables.css`, `sidebar.css`, `splash-menu.css`, `home.css` |
| `scripts/check-i18n-parity.mjs` | Fails the build when a page lacks its twin |
| `scripts/check-home.mjs` | Fails the build when the two landing pages are not twins, or have a number typed by hand |
| `scripts/check-dist.mjs` | Checks the built pages |
| `scripts/indexnow.mjs` | Tells search engines which pages a deploy changed (see "IndexNow") |

## Rules for pages

- **Every page has a twin.** Add `foo.md` and `es/foo.md` together; `pnpm run
  build` refuses to run otherwise.
- **Spanish pages link to Spanish pages explicitly**: write
  `[Seguridad](/arcane-mcp/es/safety/)` under `es/` and `/arcane-mcp/safety/`
  in English pages. `test/sitelinks` (part of `make check`) fails on a Spanish
  page linking to a non-`/es/` page or an English page linking into `/es/`;
  the generators write locale-correct links too. The `remarkLocaleLinks`
  plugin stays as a safety net. A Spanish page linking to a heading uses the
  Spanish heading's anchor (`/arcane-mcp/es/safety/#exclusiones`).
- `starlight-links-validator` checks every internal link and anchor during the
  build, and fails on links that would land on a fallback (untranslated) page.
- **Code is the same in both languages.** Comments, the words inside a
  `<placeholder>` and the paths `/ruta/a/` and `/home/tu-usuario/` may be
  translated; anything else that differs between a page's code blocks and its
  twin's fails `test/sitelinks`. A `text` block, a diagram or a prompt, is
  only held to its number of lines.
- **Do not type a figure the site counts**: write `%%actions%%` (see
  [Figures](#figures)).
- A `<word>` outside code is read as HTML and disappears from the page: write
  it as `` `<word>` ``.

## The generated tool reference

`cmd/gen_tool_reference` builds the real catalog and writes one page per
domain, plus an index, in both locales. Do not edit those pages by hand:

```bash
make gen-tool-reference     # or: go run ./cmd/gen_tool_reference
make check-tool-reference   # exit 1 when the pages are stale (CI runs this)
```

Run it after `make generate` or any change to an action's overlay. Arcane's
titles and descriptions stay in English on the Spanish pages; everything the
generator writes itself is localised.

## Figures

How many actions, domains, tools or tokens there are is counted, not typed.
`cmd/gen_site_stats` writes `src/data/stats.json` from the catalog, a server
listed on each surface, Arcane's inventory and the e2e coverage record:

```bash
make gen-site-stats     # after make generate, a new Arcane release or a new coverage record
make check-site-stats   # exit 1 when the file is stale (make check and CI run this)
```

A page names the figure it needs by its path in that file, and the build
writes it as the page's language does (40,000 in English, 40.000 in Spanish):

- in a Markdown page, in its text or its `description`, between `%%` signs:
  `%%actions%% actions in %%domains%% domains`, `~%%tokens.meta%% tokens`.
  Inside code it is left as written;
- in the landing pages' text (`src/data/home`), between braces: `{actions}`.

A path the file does not have fails the build. The token figures are rounded
in the file, so an edit to a usage note rarely changes it.

Some figures stay typed on purpose, and `make audit-doc-names` and `make
audit-tokens` hold them to the catalog: those of the changelog, which say what
a release had; those that are part of a count made by hand ("507 of the 549
actions", "the other 42"), where a changed total must send somebody back to
the parts; and those inside code.

## The landing pages

`index.mdx` and `es/index.mdx` hold the hero. What is below it is
`src/data/home/en.ts` and `es.ts`, two objects of the one type in
`content.ts`, laid out by `src/components/home/Home.astro`.
No number is typed in them: `scripts/check-home.mjs` fails on a digit outside
a `{path}` (code samples and links apart), and on a figure field without one.
A number that counts nothing the site counts goes in the short list of
`src/lib/typed-figures.mjs`. `make audit-doc-names` reads the two files for
action IDs, and `test/sitelinks` checks their links: the site's own link
checker reads only the Markdown pages.

## Wide tables

A table of records (a variable or a parameter per row) whose text does not fit
a phone stacks there: each row becomes a block of labels and values. One that
does not fit the full column stacks at every width. `src/lib/wide-tables.mjs`
decides by the length of the cells and `src/styles/tables.css` draws it; a page
needs nothing. A table of short cells keeps its columns.

## What is written beside each page

- **Its Markdown twin**, at the page's path with `index.md` at the end
  (`/arcane-mcp/faq/index.md`), for a reader that wants the text without the
  navigation. The page's `<head>` links it. In an `.mdx` page each component
  becomes the Markdown nearest to it, and one `src/lib/twin.mjs` does not know
  fails the build: teach it there.
- **Its date** in the sitemap (`<lastmod>`) and in its twin: the "Last updated"
  of its footer, which comes from git. The landing pages show none.
- **A policy for its scripts.** The site's response header has to allow every
  inline script, because Starlight writes some; `src/lib/after-build.mjs` adds
  a `<meta>` policy to each built page that allows only the ones it was built
  with, by hash. A blocked script fails in the browser's console and nowhere
  else, so after a Starlight upgrade or a new inline script, try the search,
  the theme, the language list, the tabs, a copy button and the menu on the
  built site (`pnpm run preview`; `pnpm run dev` has no policy). An inline
  `onclick="..."` never runs: use a `<script>`.

## Structured data

Each page's `<head>` describes it in schema.org terms (JSON-LD), one graph per
page, written by `src/lib/structured-data.mjs`:

| Page | Its graph |
| --- | --- |
| The two landing pages | `WebPage`, and the whole nodes of the site, the software, its source code and the maintainer |
| Any other | `TechArticle` (`APIReference` under `reference/tools/`), `BreadcrumbList`, and short nodes of the site, the software and the maintainer: type, name and address |
| The FAQ | Also a `FAQPage` with the page's own questions and answers |
| The 404 page | None |

What another place already says is read there:

- **The maintainer** is the document
  [`person.jsonld`](https://github.com/jmrplens/jmrp.io/blob/main/public/identity/person.jsonld)
  of his own site, which `src/lib/canonical-person.mjs` reads from GitHub as
  the build (or `pnpm run dev`) starts, once, and to which it adds this
  project's topics. There is no copy here. After four attempts without an
  answer, or with one that is not the `Person` `https://jmrp.io/#person`, the
  build stops and says so: **it needs the network**. The footer takes the
  addresses of his profiles from the same document. A change there reaches this
  site with its next build.
- **The version and its dates** are the newest release's heading on the
  changelog page. The commit that is tagged has it, so between that commit and
  the end of the release workflow the site is ahead of the downloads.
  `VERSION` and `server.json` are not used: they can name a release that is
  still being prepared.
- **The features, and the descriptions of the site and of each page,** are the
  pages' text, with its figures.

The site, the software, its source code and the maintainer are each one thing
with one `@id`, so **the two landing pages write each of those nodes the same,
to the byte**, and the short nodes of the other pages repeat part of it. What
that means for a value that has a language:

| Value | In the shared node | Why |
| --- | --- | --- |
| The descriptions of the software and of the site, its requirements, its features | Both languages, each text tagged (`@value`, `@language`) | They are sentences: neither language stands for the other |
| The category, the keywords | English | One is a term that other sites compare as it is written, the other one string joined by commas |
| `installUrl`, `releaseNotes` | The English page | One address is enough: that page links its Spanish twin |
| A page's title, description, language, address and Markdown twin | Not there: in the page's own `WebPage` | They are the page's, not the software's |

The software's description is also **the text in the maintainer's
[list of projects](https://jmrp.io/projects/)**, character for character. That
list describes this node too, and its repository has a script that compares
the two (`check-software-drift.mjs`): change it in both places or in neither.
For that reason it says "more than 500" and not the exact figure, and
`pnpm test` fails if that stops being true. The script compares the name, the
categories, the operating systems, the language, the licence and the
repository as well, and takes a `publisher` for a contradiction, because that
list gives none.

The rest is typed and kept by hand, above all:

| Where | What | Change it when |
| --- | --- | --- |
| `PAGES` in `structured-data.mjs` | The project's page on each registry and directory | One appears or goes |
| `TEXT`, in both languages | The software's description and its requirements (the Arcane version in them is a figure) | What the server needs or covers changes |
| `KEYWORDS`, `SYSTEMS`, `LANGUAGE`, `LICENSE`, `NAME`, `REGISTRY_NAME`, `IMAGE` | The keywords, the operating systems, the programming language, the licence's address, the name, the name in the MCP Registry, the social image and its size | Any of them changes |
| `SPEAKABLE` | The parts of a landing page a voice assistant may read aloud, as CSS selectors | The landing page's structure changes |
| `structuredData()` | The category, the price (free) and the addresses made from the repository's or the site's | Any of them changes |
| `SUBJECTS` and `TOPICS` in `canonical-person.mjs` | What the software is about and the maintainer's topics, with their Wikidata identifiers | The project covers something new |
| `Footer.astro` | The maintainer's name, which profiles to show and the address of his list of projects | Any of them changes |

There is no rating: nobody has given one. The landing pages have no `FAQPage`,
because they show no questions with their answers. Their `datePublished` is the
first release's date, as the software's is.

`pnpm run check` fails on a page whose graph does not parse, refers to a node
it does not have, describes another page or language, has a maintainer other
than `https://jmrp.io/#person`, an empty value or a figure's name, on a FAQ
with a question more or less than its page, and on a `SPEAKABLE` selector that
finds no text. It also fails when the two landing pages differ in a node they
share, when another page says something else of one, and on a page that has the
software's former identifier, `https://docs.jmrp.io/arcane-mcp/#software`: it is
`https://github.com/jmrplens/arcane-mcp#software`. It does not judge what a search
engine makes of it: for that, paste a page in
[validator.schema.org](https://validator.schema.org/).

## Checks

| Command | Holds |
| --- | --- |
| `pnpm test` | The code in `src/lib`, and `scripts/indexnow.mjs` |
| `pnpm run build` | Page parity, twin landing pages with no typed number, links and anchors, figures that exist |
| `pnpm run check` | On `dist/`: headings, names of links and buttons, a twin per page, script policies, structured data (`scripts/check-dist.mjs`), and valid HTML whose ARIA references, `for` and `list` name ids that exist (`html-validate`) |
| `make check` | Figures, tool reference, action IDs, code blocks and links between languages, contrast |

CI's `site` job runs the first three on every pull request. `pages.yml` runs
`pnpm run check` again before it publishes, because the maintainer's document
may have changed since. The rules that
`.htmlvalidate.json` turns off are about markup that Starlight writes, except
`no-redundant-role`: a stacked table restates its roles because `display:
block` takes them away. It turns on `no-missing-references`, which the
recommended set leaves out.

## IndexNow

After a deploy, `pages.yml` tells [IndexNow](https://www.indexnow.org/) (Bing,
Yandex and others) which pages are new, changed or gone.
`scripts/indexnow.mjs` compares the build with the site live before the deploy,
through `indexnow.json`, a file each deploy publishes with a digest of every
page in the sitemap. The digest is of the page's Markdown twin without its
date, so a new asset or a change in the maintainer's document sends nothing.
With no live file to compare with, every page is sent.

A refusal is a warning on the run and never fails the deploy. The next run does
not send that list again, nor the one of a run cancelled after its deploy; to
send every page:

```bash
gh workflow run pages.yml -f indexnow_all=true
```

## Header and menu

`Header.astro` keeps Starlight's header and adds the theme button and the
language list, which Starlight shows only from 50rem up. Starlight gives a
page of the `splash` template no menu; `src/routeData.ts` turns it on, and on
those pages the button stays at every width and opens the navigation as a
drawer (`splash-menu.css`). After a Starlight upgrade, look at the landing
page and at an inner page at 375, 768 and 1440 px: these three files rely on
its markup (`.page > .header`, `.sl-menu-button`, `.sidebar-pane`,
`sl-sidebar-pane`).

## Branding

The logo, favicon and social image are generated, not drawn: `cmd/gen_brand`
writes every SVG from one parametric geometry, and `make gen-brand` renders
the PNGs from them. Do not edit these files by hand; change the generator and
rerun it. [`docs/brand.md`](../docs/brand.md) has the palette, the mark's
construction and the full asset list.

| File | Used as | Referenced from |
| --- | --- | --- |
| `src/assets/logo.svg` | Header logo, dark theme | `astro.config.mjs` → `starlight.logo.dark` |
| `src/assets/logo-light.svg` | Header logo, light theme | `astro.config.mjs` → `starlight.logo.light` |
| `public/favicon.svg` | Favicon | `astro.config.mjs` → `starlight.favicon` |
| `public/favicon.png` | Apple touch icon (180×180) | `astro.config.mjs` → `head` |
| `public/og-image.png` | Open Graph / Twitter card (1200×630) | `astro.config.mjs` → `head` (`og:image`, `twitter:image`) |
| `public/og.svg` | Source of `og-image.png` | `make gen-brand` |
| `public/logo-512.png` | The mark at 512 px, for listings and directories | `public/manifest.json` |
| `src/styles/brand.css` | Accent and neutral palette for both themes | `astro.config.mjs` → `starlight.customCss` |

```bash
make gen-brand     # write the SVGs, then render the PNGs (needs pnpm install here and ImageMagick)
make check-brand   # exit 1 when an SVG is stale (CI runs this)
```

`brand.css` is hand-written. Tests in `cmd/gen_brand` hold its accents to the
palette constants in `cmd/gen_brand/main.go` and every text color to a 4.5:1
contrast in both themes.
