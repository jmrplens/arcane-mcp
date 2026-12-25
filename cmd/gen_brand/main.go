// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"image"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Palette. The neutral ramp is GitHub's dark one, shared with the sibling
// gitlab-mcp-server identity so the family reads as one; the accent is a
// teal family of this project's own (Arcane's own UI is purple, and the
// sibling's accent is violet), with an amber counterpoint reserved for the
// node at the center of the mark. docs/brand.md lists the measured
// contrast of every text color; main_test.go enforces it.
const (
	ground      = "#0d1117" // page and card ground (GitHub dark)
	surface     = "#161b22" // raised panels: the container slots
	hairline    = "#21262d" // card frame, slot outline
	trace       = "#30363d" // neutral circuit traces
	textPrimary = "#e6edf3" // titles
	textMuted   = "#8b949e" // taglines
	tealLight   = "#99f6e4" // top face; accent-high on the site
	teal        = "#2dd4bf" // left face; the accent; mono lines on cards
	tealDeep    = "#0d9488" // right face
	amber       = "#fbbf24" // the catalog node

	// Light-theme variant of the mark (Starlight light header), deepened so
	// every face clears 3:1 against white except the top face, whose edge
	// the two darker faces define.
	lightTop   = "#2dd4bf"
	lightLeft  = "#0d9488"
	lightRight = "#115e59"
	lightNode  = "#b45309"
)

// Fonts. DejaVu ships with most Linux systems and is what the rasteriser
// finds; viewers without it fall back to their sans-serif and monospace.
const (
	fontSans = "DejaVu Sans, Verdana, sans-serif"
	fontMono = "DejaVu Sans Mono, Menlo, Consolas, monospace"
)

// canvas is the side of the mark's canonical viewBox.
const canvas = 64.0

type point struct{ X, Y float64 }

// geometry is the whole mark: a hexagon (the cube seen corner-on) of
// circumradius R around (CX, CY), cut into three rhombic faces whose
// separating gaps are Gap wide, with a node of radius Node at the center and
// Ring of clear space between the node and the faces. Round softens the
// outer corners: each face is also stroked in its own color at this width,
// which grows it by Round/2 on every side, so the visible gap is Gap-Round.
type geometry struct {
	CX, CY, R float64
	Gap       float64
	Node      float64
	Ring      float64
	Round     float64
}

// mark is the canonical geometry, used by every surface 32 px and up.
var mark = geometry{CX: 32, CY: 32, R: 24, Gap: 4.4, Node: 5.2, Ring: 3.2, Round: 1.6}

// smallMark is the same construction tuned for 16 px: wider gaps, a larger
// node and a larger hexagon on the plate, so the three faces and the node
// survive at one pixel per four units.
var smallMark = geometry{CX: 32, CY: 32, R: 24.5, Gap: 6.2, Node: 6.4, Ring: 4, Round: 1.6}

// face is one rhombus with its inner corner replaced by an arc around the
// node: Q1 and Q3 lie on that arc, P1..P3 are the outer corners.
type face struct {
	Q1, P1, P2, P3, Q3 point
}

func polar(deg float64) point {
	r := deg * math.Pi / 180
	return point{math.Cos(r), math.Sin(r)}
}

// faces returns the top, left and right faces. Each face is the rhombus
// spanned by the center and three consecutive hexagon corners, pushed
// outward along its bisector by Gap/√3: pushing all three faces by the same
// distance opens three gaps of exactly Gap between their shared edges.
func (g geometry) faces() [3]face {
	d := g.Gap / math.Sqrt(3)
	cut := g.cutRadius()
	specs := [3]struct {
		out        float64
		a1, a2, a3 float64
	}{
		{-90, -150, -90, -30}, // top
		{150, 90, 150, 210},   // left
		{30, -30, 30, 90},     // right
	}
	var out [3]face
	for i, s := range specs {
		u := polar(s.out)
		o := point{g.CX + u.X*d, g.CY + u.Y*d}
		corner := func(a float64) point {
			v := polar(a)
			return point{o.X + g.R*v.X, o.Y + g.R*v.Y}
		}
		p1, p2, p3 := corner(s.a1), corner(s.a2), corner(s.a3)
		out[i] = face{
			Q1: g.onCut(o, p1, cut),
			P1: p1, P2: p2, P3: p3,
			Q3: g.onCut(o, p3, cut),
		}
	}
	return out
}

// cutRadius is the radius of the clear circle around the node: the node
// plus its ring plus half the stroke that rounds the faces.
func (g geometry) cutRadius() float64 { return g.Node + g.Ring + g.Round/2 }

// onCut returns the point on the edge from o towards p that lies at
// distance r from the center.
func (g geometry) onCut(o, p point, r float64) point {
	ex, ey := p.X-o.X, p.Y-o.Y
	n := math.Hypot(ex, ey)
	ex, ey = ex/n, ey/n
	fx, fy := o.X-g.CX, o.Y-g.CY
	b := fx*ex + fy*ey
	c := fx*fx + fy*fy - r*r
	t := -b + math.Sqrt(b*b-c)
	return point{o.X + ex*t, o.Y + ey*t}
}

// num formats a coordinate with at most two decimals and no trailing zeros.
func num(v float64) string {
	s := strconv.FormatFloat(v, 'f', 2, 64)
	s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	if s == "-0" {
		return "0"
	}
	return s
}

func pt(p point) string { return num(p.X) + " " + num(p.Y) }

// markColors holds the paint of the four parts: top, left and right face,
// then the node. Each entry is a color or "currentColor".
type markColors [4]string

var (
	darkColors  = markColors{tealLight, teal, tealDeep, amber}
	lightColors = markColors{lightTop, lightLeft, lightRight, lightNode}
	monoColors  = markColors{"currentColor", "currentColor", "currentColor", "currentColor"}
)

// body renders the geometry's paths and node with the given paint, one
// element per line, indented by indent.
func (g geometry) body(c markColors, indent string) string {
	var b strings.Builder
	r := num(g.cutRadius())
	for i, f := range g.faces() {
		fmt.Fprintf(&b, "%s<path d=\"M %s L %s L %s L %s L %s A %s %s 0 0 0 %s Z\" fill=\"%s\" stroke=\"%s\" stroke-width=\"%s\" stroke-linejoin=\"round\"/>\n",
			indent, pt(f.Q1), pt(f.P1), pt(f.P2), pt(f.P3), pt(f.Q3), r, r, pt(f.Q1), c[i], c[i], num(g.Round))
	}
	fmt.Fprintf(&b, "%s<circle cx=\"%s\" cy=\"%s\" r=\"%s\" fill=\"%s\"/>\n", indent, num(g.CX), num(g.CY), num(g.Node), c[3])
	return b.String()
}

const label = "arcane-mcp"

func markSVG(g geometry, c markColors, plate bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "<svg xmlns=\"http://www.w3.org/2000/svg\" viewBox=\"0 0 %s %s\" width=\"%s\" height=\"%s\" role=\"img\" aria-label=\"%s\">\n",
		num(canvas), num(canvas), num(canvas), num(canvas), label)
	if plate {
		fmt.Fprintf(&b, "  <rect width=\"%s\" height=\"%s\" rx=\"14\" fill=\"%s\"/>\n", num(canvas), num(canvas), ground)
	}
	b.WriteString(g.body(c, "  "))
	b.WriteString("</svg>\n")
	return b.String()
}

// logoSVG is the mark on its own dark plate: self-grounding, identical under
// any theme. The 512 px raster is rendered from it.
func logoSVG() string { return markSVG(mark, darkColors, true) }

// faviconSVG is the plate with the 16 px geometry.
func faviconSVG() string { return markSVG(smallMark, darkColors, true) }

// monoSVG is the single-color mark for contexts that bring their own
// color (inline SVG, embeds, print).
func monoSVG() string { return markSVG(mark, monoColors, false) }

// siteLogoSVG is the Starlight header mark for the dark theme: no plate,
// because the header is already dark.
func siteLogoSVG() string { return markSVG(mark, darkColors, false) }

// siteLogoLightSVG is the header mark for the light theme.
func siteLogoLightSVG() string { return markSVG(mark, lightColors, false) }

// ---------------------------------------------------------------------------
// Procedural background.

// rng is splitmix64: tiny, fast, and fixed forever, so the background does
// not change when the standard library's generators do.
type rng struct{ s uint64 }

func (r *rng) next() uint64 {
	r.s += 0x9e3779b97f4a7c15
	z := r.s
	z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
	z = (z ^ (z >> 27)) * 0x94d049bb133111eb
	return z ^ (z >> 31)
}

// float returns a value in [0, 1).
func (r *rng) float() float64 { return float64(r.next()>>11) / (1 << 53) }

// intn returns a value in [0, n); n must be positive.
func (r *rng) intn(n int) int { return int(r.next() % uint64(n)) } //nolint:gosec // n is a small positive count, the result is < n

type rect struct{ X, Y, W, H float64 }

func (r rect) contains(p point) bool {
	return p.X >= r.X && p.X <= r.X+r.W && p.Y >= r.Y && p.Y <= r.Y+r.H
}

// card describes one composition: canvas, mark placement, the areas the
// background must keep clear, where traces start and where container slots
// sit, and the text lines.
type card struct {
	W, H       float64
	Aria       string
	MarkX      float64
	MarkY      float64
	MarkScale  float64
	Keep       []rect // the background stays out of these
	TraceLeft  bool
	TraceRight bool
	Slots      *rect // container-slot field, if any
	Seed       uint64
	Text       []textLine
}

type textLine struct {
	X, Y   float64
	Anchor string // "", "middle"
	Family string
	Size   float64
	Bold   bool
	Fill   string
	Text   string
}

// gridStep is the pitch of the trace grid, in card pixels.
const gridStep = 24.0

// traces walks circuit traces in from the card's edges along a grid: runs
// of horizontal steps with an occasional 45° jog to the next lane, stopping
// at a random length, at another trace, or at a keep-out area, and ending in
// a via. Starting at the edge means every trace runs off the card, as a
// circuit does past a board's crop.
func (c card) traces(r *rng) string {
	g := &traceGrid{cols: int(c.W / gridStep), rows: int(c.H / gridStep), keep: c.Keep, used: map[gridNode]bool{}}
	var b, vias strings.Builder
	type side struct {
		on    bool
		start int
		dir   int
	}
	for _, s := range []side{{c.TraceLeft, 0, 1}, {c.TraceRight, g.cols, -1}} {
		if !s.on {
			continue
		}
		for row := range g.rows {
			if r.float() > 0.8 {
				continue
			}
			start := gridNode{s.start, row}
			if g.blocked(start) {
				continue
			}
			if pts := g.walk(r, start, s.dir); len(pts) >= 5 {
				writeTrace(&b, &vias, r, pts)
			}
		}
	}
	return b.String() + vias.String()
}

// gridNode is a node of the trace grid: column and row.
type gridNode struct{ c, r int }

// traceGrid is the lattice the traces walk on, with the nodes they took.
type traceGrid struct {
	cols, rows int
	keep       []rect
	used       map[gridNode]bool
}

// pos is a node's position on the card.
func (g *traceGrid) pos(n gridNode) point {
	return point{float64(n.c) * gridStep, float64(n.r)*gridStep + gridStep/2}
}

// blocked reports whether a trace may not enter n: off the grid, taken, or
// within a grid step of a keep-out area.
func (g *traceGrid) blocked(n gridNode) bool {
	if n.c < 0 || n.c > g.cols || n.r < 0 || n.r >= g.rows || g.used[n] {
		return true
	}
	p := g.pos(n)
	for _, k := range g.keep {
		grown := rect{k.X - gridStep, k.Y - gridStep/2, k.W + 2*gridStep, k.H + gridStep}
		if grown.contains(p) {
			return true
		}
	}
	return false
}

// walk runs one trace from start, a column step dir (1 or -1) at a time,
// for a random length or until it is blocked, and returns its points.
func (g *traceGrid) walk(r *rng, start gridNode, dir int) []point {
	cur := start
	g.used[cur] = true
	pts := []point{g.pos(cur)}
	length := 3 + r.intn(g.cols*2/5)
	straight := 0
	for range length {
		nxt := g.next(r, cur, dir, straight)
		if g.blocked(nxt) {
			break
		}
		if nxt.r == cur.r {
			straight++
		} else {
			straight = 0
		}
		g.used[nxt] = true
		cur = nxt
		pts = append(pts, g.pos(cur))
	}
	return pts
}

// next picks the node after cur: straight on or, after two straight steps,
// now and then a 45° jog to the next lane. A jog that would cross another
// trace's jog is refused.
func (g *traceGrid) next(r *rng, cur gridNode, dir, straight int) gridNode {
	ahead := gridNode{cur.c + dir, cur.r}
	if straight < 2 || r.float() >= 0.25 {
		return ahead
	}
	dr := 1
	if r.intn(2) == 0 {
		dr = -1
	}
	diag := gridNode{cur.c + dir, cur.r + dr}
	if !g.blocked(diag) && (!g.used[gridNode{cur.c, cur.r + dr}] || !g.used[gridNode{cur.c + dir, cur.r}]) {
		return diag
	}
	return ahead
}

// writeTrace draws one trace into b and its end via into vias, in a color
// picked at random: mostly the trace color, sometimes teal or amber.
func writeTrace(b, vias *strings.Builder, r *rng, pts []point) {
	color, opacity := trace, "1"
	switch v := r.float(); {
	case v < 0.18:
		color, opacity = teal, "0.32"
	case v < 0.26:
		color, opacity = amber, "0.26"
	}
	b.WriteString("    <path d=\"M " + pt(pts[0]))
	for _, p := range pts[1:] {
		b.WriteString(" L " + pt(p))
	}
	fmt.Fprintf(b, "\" stroke=\"%s\" stroke-opacity=\"%s\"/>\n", color, opacity)
	end := pts[len(pts)-1]
	fmt.Fprintf(vias, "    <circle cx=\"%s\" cy=\"%s\" r=\"3.5\" stroke=\"%s\" stroke-opacity=\"%s\"/>\n", num(end.X), num(end.Y), color, opacity)
}

// slots fills the slot field with small rounded squares, the neutral nod to
// containers on a host: most are empty, a few are lit teal and fewer amber.
func (c card) slots(r *rng) string {
	if c.Slots == nil {
		return ""
	}
	const pitch, size = 22.0, 12.0
	var b strings.Builder
	f := *c.Slots
	for y := f.Y; y+size <= f.Y+f.H; y += pitch {
		for x := f.X; x+size <= f.X+f.W; x += pitch {
			fill, stroke := surface, hairline
			switch v := r.float(); {
			case v < 0.07:
				fill, stroke = tealDeep, teal
			case v < 0.10:
				fill, stroke = "#3d2e0a", amber
			}
			fmt.Fprintf(&b, "    <rect x=\"%s\" y=\"%s\" width=\"%s\" height=\"%s\" rx=\"2.5\" fill=\"%s\" stroke=\"%s\"/>\n",
				num(x), num(y), num(size), num(size), fill, stroke)
		}
	}
	return b.String()
}

func (t textLine) svg() string {
	var attrs strings.Builder
	fmt.Fprintf(&attrs, "x=\"%s\" y=\"%s\"", num(t.X), num(t.Y))
	if t.Anchor != "" {
		fmt.Fprintf(&attrs, " text-anchor=\"%s\"", t.Anchor)
	}
	fmt.Fprintf(&attrs, " font-family=\"%s\"", t.Family)
	if t.Bold {
		attrs.WriteString(" font-weight=\"bold\"")
	}
	fmt.Fprintf(&attrs, " font-size=\"%s\" fill=\"%s\"", num(t.Size), t.Fill)
	return fmt.Sprintf("  <text %s>%s</text>\n", attrs.String(), t.Text)
}

func (c card) svg() string {
	const closeGroup = "  </g>\n"
	r := &rng{s: c.Seed}
	var b strings.Builder
	fmt.Fprintf(&b, "<svg xmlns=\"http://www.w3.org/2000/svg\" viewBox=\"0 0 %s %s\" width=\"%s\" height=\"%s\" role=\"img\" aria-label=\"%s\">\n",
		num(c.W), num(c.H), num(c.W), num(c.H), c.Aria)
	fmt.Fprintf(&b, "  <rect width=\"%s\" height=\"%s\" fill=\"%s\"/>\n", num(c.W), num(c.H), ground)
	fmt.Fprintf(&b, "  <g fill=\"%s\" stroke-width=\"1.5\" stroke-linejoin=\"round\" stroke-linecap=\"round\">\n", ground)
	b.WriteString(c.traces(r))
	b.WriteString(closeGroup)
	if s := c.slots(r); s != "" {
		b.WriteString("  <g stroke-width=\"1\">\n")
		b.WriteString(s)
		b.WriteString(closeGroup)
	}
	fmt.Fprintf(&b, "  <rect x=\"0.5\" y=\"0.5\" width=\"%s\" height=\"%s\" fill=\"none\" stroke=\"%s\"/>\n", num(c.W-1), num(c.H-1), hairline)
	fmt.Fprintf(&b, "  <g transform=\"translate(%s %s) scale(%s)\">\n", num(c.MarkX), num(c.MarkY), num(c.MarkScale))
	b.WriteString(mark.body(darkColors, "    "))
	b.WriteString(closeGroup)
	for _, t := range c.Text {
		b.WriteString(t.svg())
	}
	b.WriteString("</svg>\n")
	return b.String()
}

// Card copy. No counts appear on purpose: a figure would go stale between
// releases, and these files are uploaded by hand.
const (
	title       = "Arcane MCP Server"
	cardTagline = "Arcane for your AI assistant — one catalog, three MCP surfaces"
	surfaces    = "dynamic · meta · individual"
	docsURL     = "docs.jmrp.io/arcane-mcp"
	ariaCard    = "Arcane MCP Server — Arcane for your AI assistant: one action catalog, three MCP tool surfaces"
)

// markScale is the scale of the 64-unit mark on the cards (288 px).
const markScale = 4.5

func bannerCard() card {
	const markX, markY, textX = 84.0, 56.0, 440.0
	side := canvas * markScale
	return card{
		W: 1280, H: 400, Aria: ariaCard,
		MarkX: markX, MarkY: markY, MarkScale: markScale,
		Keep: []rect{
			{markX, markY, side, side},
			{textX - 16, 128, 1100 - textX, 216},
		},
		TraceLeft: true, TraceRight: true,
		Seed: 0xA2CA9E01,
		Text: []textLine{
			{X: textX, Y: 186, Family: fontSans, Size: 58, Bold: true, Fill: textPrimary, Text: title},
			{X: textX + 2, Y: 238, Family: fontSans, Size: 25, Fill: textMuted, Text: "Every Arcane capability for your AI assistant —"},
			{X: textX + 2, Y: 274, Family: fontSans, Size: 25, Fill: textMuted, Text: "one action catalog, three MCP tool surfaces."},
			{X: textX + 2, Y: 326, Family: fontMono, Size: 20, Fill: teal, Text: surfaces},
		},
	}
}

// centredCard is the social preview and Open Graph composition: the mark
// above a centered title block, traces from the left, container slots on the
// right.
func centredCard(w, h float64, seed uint64) card {
	side := canvas * markScale
	markX := (w - side) / 2
	const markY = 64.0
	textTop := markY + side + 18
	return card{
		W: w, H: h, Aria: ariaCard,
		MarkX: markX, MarkY: markY, MarkScale: markScale,
		Keep: []rect{
			{markX - 24, markY - 16, side + 48, side + 24},
			{w/2 - 450, textTop, 900, h - textTop - 40},
		},
		TraceLeft: true,
		Slots:     &rect{w - 148, 36, 120, h - 72},
		Seed:      seed,
		Text: []textLine{
			{X: w / 2, Y: textTop + 82, Anchor: "middle", Family: fontSans, Size: 64, Bold: true, Fill: textPrimary, Text: title},
			{X: w / 2, Y: textTop + 134, Anchor: "middle", Family: fontSans, Size: 26, Fill: textMuted, Text: cardTagline},
			{X: w / 2, Y: textTop + 184, Anchor: "middle", Family: fontMono, Size: 21, Fill: teal, Text: docsURL},
		},
	}
}

func bannerSVG() string { return bannerCard().svg() }
func socialSVG() string { return centredCard(1280, 640, 0xA2CA9E02).svg() }
func ogSVG() string     { return centredCard(1200, 630, 0xA2CA9E03).svg() }

// ---------------------------------------------------------------------------
// Writing and checking.

// asset is one generated file. pixels, set for a PNG, is the image it
// must decode to: -check compares those rather than the bytes, so a change
// in Go's PNG encoder does not make a committed raster stale.
type asset struct {
	path    string
	content string
	pixels  *image.NRGBA
}

// current reports whether existing is what the generator writes now.
func (a asset) current(existing []byte) bool {
	if a.pixels != nil {
		return samePixels(existing, a.pixels)
	}
	return bytes.Equal(existing, []byte(a.content))
}

func assets() []asset {
	brand := filepath.Join(".github", "brand")
	return append([]asset{
		{path: filepath.Join(brand, "logo.svg"), content: logoSVG()},
		{path: filepath.Join(brand, "logo-mono.svg"), content: monoSVG()},
		{path: filepath.Join(brand, "banner.svg"), content: bannerSVG()},
		{path: filepath.Join(brand, "social.svg"), content: socialSVG()},
		{path: filepath.Join("site", "public", "og.svg"), content: ogSVG()},
		{path: filepath.Join("site", "public", "favicon.svg"), content: faviconSVG()},
		{path: filepath.Join("site", "src", "assets", "logo.svg"), content: siteLogoSVG()},
		{path: filepath.Join("site", "src", "assets", "logo-light.svg"), content: siteLogoLightSVG()},
	}, iconAssets()...)
}

// run writes (or, with check, verifies) every asset under root, reporting
// each written or stale path to out.
func run(root string, check bool, out io.Writer) error {
	var stale []string
	for _, a := range assets() {
		path := filepath.Join(root, a.path)
		if check {
			existing, err := os.ReadFile(filepath.Clean(path))
			if err != nil || !a.current(existing) {
				stale = append(stale, a.path)
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil { //nolint:gosec // repository directories are world-readable
			return fmt.Errorf("create %s: %w", filepath.Dir(a.path), err)
		}
		if err := os.WriteFile(path, []byte(a.content), 0o644); err != nil { //nolint:gosec // committed assets are world-readable
			return fmt.Errorf("write %s: %w", a.path, err)
		}
		_, _ = fmt.Fprintf(out, "gen_brand: wrote %s\n", a.path)
	}
	if len(stale) > 0 {
		for _, p := range stale {
			_, _ = fmt.Fprintf(out, "gen_brand: %s is stale\n", p)
		}
		return errors.New("brand assets are stale; run `make gen-brand`")
	}
	return nil
}

// cli is one invocation: it parses args, runs, and returns the exit code.
func cli(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("gen_brand", flag.ContinueOnError)
	fs.SetOutput(stderr)
	check := fs.Bool("check", false, "report stale brand assets instead of writing them")
	root := fs.String("root", ".", "repository root")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	out := stdout
	if *check {
		out = stderr
	}
	if err := run(*root, *check, out); err != nil {
		_, _ = fmt.Fprintln(stderr, "gen_brand:", err)
		return 1
	}
	return 0
}

// exit is os.Exit behind a variable so a test can reach main.
var exit = os.Exit

func main() { exit(cli(os.Args[1:], os.Stdout, os.Stderr)) }
