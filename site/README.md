# arcane-mcp documentation site

The bilingual (English and Spanish) documentation published at
<https://docs.jmrp.io/arcane-mcp/>, built with
[Astro Starlight](https://starlight.astro.build/) and deployed to GitHub Pages
by `.github/workflows/pages.yml`.

```bash
cd site
pnpm install
pnpm run dev      # http://localhost:4321/arcane-mcp/
pnpm test         # the tests of src/lib
pnpm run build    # parity checks, then the static site in dist/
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
| `src/lib/` | The site's own build code, with its tests beside it: `figures.mjs`, `typed-figures.mjs`, `markdown.mjs` (what is code in a page's source, by remark), `wide-tables.mjs`, `twin.mjs`, `structured-data.mjs`, `after-build.mjs` |
| `src/pages/[...path].md.ts` | The Markdown twin of every page |
| `src/styles/` | `brand.css` (palette and tokens), `typography.css`, `tables.css`, `sidebar.css`, `splash-menu.css`, `home.css` |
| `scripts/check-i18n-parity.mjs` | Fails the build when a page lacks its twin |
| `scripts/check-home.mjs` | Fails the build when the two landing pages are not twins, or have a number typed by hand |
| `scripts/check-dist.mjs` | Checks the built pages |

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
a release had; those that are part of a count made by hand ("496 of the 536
actions", "the other 40"), where a changed total must send somebody back to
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

## Checks

| Command | Holds |
| --- | --- |
| `pnpm test` | The code in `src/lib` |
| `pnpm run build` | Page parity, twin landing pages with no typed number, links and anchors, figures that exist |
| `pnpm run check` | On `dist/`: headings, names of links and buttons, a twin per page, script policies (`scripts/check-dist.mjs`), and valid HTML (`html-validate`) |
| `make check` | Figures, tool reference, action IDs, code blocks and links between languages, contrast |

CI's `site` job runs the first three on every pull request. The rules that
`.htmlvalidate.json` turns off are about markup that Starlight writes, except
`no-redundant-role`: a stacked table restates its roles because `display:
block` takes them away.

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
