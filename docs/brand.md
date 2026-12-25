# Brand

arcane-mcp's visual identity: the "crate" mark, a teal palette on the GitHub
dark ground, and cards built from the same parts as its sibling
[gitlab-mcp-server](https://github.com/jmrplens/gitlab-mcp-server), so the
two read as one family while each keeps its own mark and accent.

Every asset is generated. `cmd/gen_brand` writes all the SVGs from one
parametric geometry, and `make gen-brand` renders the PNGs from those SVGs. Do
not edit an asset by hand: change the generator and rerun it. CI runs
`go run ./cmd/gen_brand -check`, which fails when a committed SVG is not what
the generator writes.

arcane-mcp is not an Arcane product. The identity does not use Arcane's
logo, its purple, or Docker's whale; it names Arcane only to say what the
server connects to.

## The mark

![The crate mark](../.github/brand/logo.svg)

An isometric cube, the container a Docker host runs, seen corner-on and split
into three faces around one node:

- **The node** (amber) is the one action catalog.
- **The three faces** (teal, three shades) are the three tool surfaces
  projected from it: dynamic find/execute, one meta tool per domain, one
  individual tool per action.
- **The gaps** between the faces form a Y that leaves the node in three
  directions. That is the sibling's "fan-out" (one source node branching into
  three) said in container geometry.

### Construction

The geometry lives in `cmd/gen_brand/main.go` (`geometry`, `mark`,
`smallMark`) on a 64 × 64 canvas:

1. A regular hexagon of circumradius `R` around the centre, with corners
   pointing up and down: the cube's outline.
2. Three rhombi, each spanned by the centre and three consecutive hexagon
   corners: the top, left and right faces.
3. Each face is pushed outward along its own bisector by `Gap / √3`. Pushing
   all three by the same distance opens three gaps of exactly `Gap` between
   their shared edges (the unit test checks this to 1e-9).
4. A clear circle of radius `Node + Ring + Round/2` around the centre is cut
   out of every face's inner corner, and a node of radius `Node` sits in it.
5. Each face is also stroked in its own colour at `Round` with round joins,
   which softens its corners and leaves a visible gap of `Gap − Round`.

| Parameter | `mark` (32 px and up) | `smallMark` (favicon) |
| --- | --- | --- |
| `R` (hexagon circumradius) | 24 | 24.5 |
| `Gap` | 4.4 | 6.2 |
| `Node` (node radius) | 5.2 | 6.4 |
| `Ring` (clear space around the node) | 3.2 | 4 |
| `Round` (corner softening stroke) | 1.6 | 1.6 |

`smallMark` exists because at 16 px one pixel is four canvas units: its wider
gaps and larger node keep the three faces and the node distinct there.

### Clear space and minimum size

- **Clear space:** keep at least a quarter of the mark's width (16 units of
  the 64-unit canvas) free of other content on every side. The plate of
  `logo.svg` and `favicon.svg` already includes it.
- **Minimum size:** the canonical mark down to 24 px; below that, use
  `site/public/favicon.svg`, which is tuned for 16 px. Do not use the mark
  smaller than 16 px.
- **Grounds:** on dark grounds use the dark colours (`logo.svg`,
  `site/src/assets/logo.svg`); on light grounds use
  `site/src/assets/logo-light.svg`; where neither fits, use the plate
  (`logo.svg`) or the single-colour `logo-mono.svg`.
- Do not recolour single faces, rotate the cube, close the gaps or remove the
  node: those are what carry the meaning.

## Palette

Neutral colours are GitHub's dark ramp, shared with the sibling. The accent is
a teal family; amber is reserved for the node.

| Colour | Hex | Use | Contrast on `#0d1117` |
| --- | --- | --- | --- |
| Ground | `#0d1117` | Card and plate ground, dark site ground | — |
| Surface | `#161b22` | Container slots, dark site header and sidebar | — |
| Hairline | `#21262d` | Card frame, slot outline | — |
| Trace | `#30363d` | Neutral circuit traces | — |
| Text | `#e6edf3` | Titles | 16.02:1 |
| Muted text | `#8b949e` | Taglines | 6.15:1 |
| Teal (accent) | `#2dd4bf` | Left face; monospaced lines on cards; dark site accent | 10.17:1 |
| Light teal | `#99f6e4` | Top face; dark site links and primary button | 15.01:1 |
| Deep teal | `#0d9488` | Right face (graphic only, not text) | 5.05:1 |
| Amber | `#fbbf24` | The node | 11.34:1 |

Every text colour on the cards clears WCAG AA (4.5:1) on the ground, and every
face and the node clear the 3:1 that WCAG 1.4.11 asks of a meaningful graphic.
`TestPalette_Contrast` in `cmd/gen_brand/main_test.go` enforces both.

### Light variant of the mark

Used only by the Starlight header in the light theme
(`site/src/assets/logo-light.svg`).

| Part | Hex | Contrast on `#ffffff` |
| --- | --- | --- |
| Top face | `#2dd4bf` | 1.86:1 (its edge is drawn by the two darker faces) |
| Left face | `#0d9488` | 3.74:1 |
| Right face | `#115e59` | 7.58:1 |
| Node | `#b45309` | 5.02:1 (4.72:1 on the `#f6f8fa` header) |

### Site accents

`site/src/styles/brand.css` gives Starlight the palette in both themes.

| Theme | Token | Hex | Measured |
| --- | --- | --- | --- |
| Dark | `--sl-color-accent-high` (links, primary button) | `#99f6e4` | 15.01:1 on `#0d1117`; the button label `#0d1117` on it is the same |
| Dark | `--sl-color-accent` | `#2dd4bf` | 10.17:1 on `#0d1117` |
| Dark | `--sl-color-accent-low` | `#0b2f2c` | accent-high on it 11.43:1 |
| Light | `--sl-color-accent` (links, primary button) | `#0f766e` | 5.47:1 on `#ffffff`, 5.14:1 on `#f6f8fa`; white on it 5.47:1 |
| Light | `--sl-color-accent-high` | `#134e4a` | 8.41:1 on accent-low |
| Light | `--sl-color-accent-low` | `#ccfbf1` | — |

The landing page and the site's own components are built from a few more
tokens in the same file: `--am-surface` and `--am-border` (panels and their
rules), `--am-border-strong`, `--am-accent-ink` (figures) and `--am-mark`
(section numbers and list marks). They add no color to the accents: ink is
the high step of each theme and the mark its accent. Corners are 4 px
(`--am-radius`). `TestSiteStyles_Contrast` in `cmd/gen_brand` measures every
text color on every ground it is used on, in both themes, and fails when the
light theme forgets a token.

## Typography

DejaVu Sans (bold for titles) and DejaVu Sans Mono for identifiers, URLs and
the surface names, as in the sibling. The SVGs name a fallback chain
(Verdana / Menlo, Consolas, then the generic families) for viewers without
DejaVu; the PNGs are rendered with DejaVu.

## Cards and background

The banner, the social preview and the Open Graph card share one layout
family: the mark, the title "Arcane MCP Server", a tagline and a monospaced
line, on the dark ground with a hairline frame. The background is procedural:
circuit traces walked on a 24 px grid from the card's edges by a fixed-seed
generator (splitmix64), each ending in a via, plus, on the centred cards, a
column of container slots with a few lit teal or amber. The generator keeps
the background out of the mark's and the text's areas (a unit test checks
every point). No counts appear on the cards, so they never go stale.

## Assets

| File | What it is | Written by |
| --- | --- | --- |
| `.github/brand/logo.svg` | The mark on its dark plate | `go run ./cmd/gen_brand` |
| `.github/brand/logo-mono.svg` | Single-colour mark (`currentColor`), no ground | `go run ./cmd/gen_brand` |
| `.github/brand/banner.svg` | 1280 × 400 banner at the top of `README.md` | `go run ./cmd/gen_brand` |
| `.github/brand/social.svg` | 1280 × 640 GitHub social preview | `go run ./cmd/gen_brand` |
| `.github/brand/social.png` | Its raster, the file uploaded to GitHub | `make gen-brand` (`cmd/gen_brand/rasterize.mjs`) |
| `site/public/og.svg` | 1200 × 630 Open Graph / Twitter card | `go run ./cmd/gen_brand` |
| `site/public/og-image.png` | Its raster (`og:image`, `twitter:image`) | `make gen-brand` |
| `site/public/favicon.svg` | Favicon, the 16 px geometry on the plate | `go run ./cmd/gen_brand` |
| `site/public/favicon.png` | 180 × 180 Apple touch icon | `make gen-brand` |
| `site/public/logo-512.png` | The mark at 512 px, for listings and directories | `make gen-brand` |
| `site/src/assets/logo.svg` | Starlight header mark, dark theme | `go run ./cmd/gen_brand` |
| `site/src/assets/logo-light.svg` | Starlight header mark, light theme | `go run ./cmd/gen_brand` |
| `site/src/styles/brand.css` | Starlight palette for both themes | Hand-written; keep in step with the generator's constants |
| `internal/brand/icons/icon-32.png` | The MCP icon: the 16 px geometry on the plate at 32 × 32, embedded in the binary and sent with the server, every tool, prompt and resource | `go run ./cmd/gen_brand` (`cmd/gen_brand/raster.go`) |

```bash
make gen-brand     # SVGs, then PNGs: needs `pnpm install` in site/ and ImageMagick's convert
make check-brand   # exit 1 when a committed SVG or the MCP icon is stale (the CI step)
```

The rasteriser renders each SVG with librsvg through
[sharp](https://sharp.pixelplumbing.com/), which the site already depends on,
and writes the final PNG with ImageMagick's `convert` (metadata and ancillary
chunks stripped, so the same input gives the same bytes). ImageMagick alone
cannot do it here: its SVG coder delegates to `rsvg-convert`, which is not
installed. `-check` covers the SVGs and the MCP icon, not these PNGs; after
changing the geometry or the cards, run `make gen-brand` and commit the PNGs
with the SVGs. Each PNG must stay under 300 KB (the rasteriser refuses a
larger one).

### The MCP icon

`internal/brand/icons/icon-32.png` is not rendered by the rasteriser:
`cmd/gen_brand` draws it itself (`raster.go`, 4 × 4 supersampling of the
same faces, node and plate), so `-check` can verify it without Node. The
check compares decoded pixels rather than bytes, so a change in Go's PNG
encoder does not make the file stale, and the renderer starts from the
coordinates the SVGs write and keeps every product out of fused
multiply-adds, so the pixels are the same on every architecture. A test
compares the renderer with librsvg's `favicon.png`.

It is one 32 px PNG on the plate, with no theme variants: the plate reads on
light and dark clients, PNG is the one format every MCP client that shows
icons must read (VS Code skips SVG icons), and VS Code asks for 22 px. What
it costs on the wire, and `ARCANE_MCP_ICONS=off`, are on the documentation
site's [icons page](https://docs.jmrp.io/arcane-mcp/reference/icons/).

## GitHub social preview

GitHub does not read the social preview from the repository; it has to be
uploaded by hand, by someone with admin rights, whenever `social.png` changes:

1. Open the repository on GitHub and go to **Settings → General**.
2. In the **Social preview** section, choose **Edit → Upload an image…**.
3. Upload `.github/brand/social.png` (1280 × 640).

The documentation site needs no such step: its `og:image` and `twitter:image`
point at `site/public/og-image.png`, which deploys with the site.
