# arcane-mcp documentation site

The bilingual (English and Spanish) documentation published at
<https://docs.jmrp.io/arcane-mcp/>, built with
[Astro Starlight](https://starlight.astro.build/) and deployed to GitHub Pages
by `.github/workflows/pages.yml`.

```bash
cd site
pnpm install
pnpm run dev      # http://localhost:4321/arcane-mcp/
pnpm run build    # i18n parity check, then the static site in dist/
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
| `scripts/check-i18n-parity.mjs` | Fails the build when a page lacks its twin |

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
| `public/logo-512.png` | The mark at 512 px, for listings and directories | — |
| `src/styles/brand.css` | Accent and neutral palette for both themes | `astro.config.mjs` → `starlight.customCss` |

```bash
make gen-brand     # write the SVGs, then render the PNGs (needs pnpm install here and ImageMagick)
make check-brand   # exit 1 when an SVG is stale (CI runs this)
```

`brand.css` is hand-written; keep its accent values in step with the palette
constants in `cmd/gen_brand/main.go`.
