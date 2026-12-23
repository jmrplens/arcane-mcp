// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"strconv"
)

// The MCP icon rasters are drawn here, in Go, rather than by rasterize.mjs:
// they are embedded in the server binary (internal/brand), so -check has to
// cover them, and that needs a renderer every contributor has. The mark is
// three filled and stroked faces, a disc and a rounded plate, so a
// supersampled point-in-shape test renders it exactly.
//
// The result must be the same on every machine. Two things could make it
// drift: the faces' coordinates come out of math.Cos and math.Sin, whose
// last bit may differ between architectures, and Go may fuse a multiply and
// an add into one FMA instruction (arm64 does), rounding once instead of
// twice. So the renderer starts from the coordinates as the SVG writes them
// (two decimals, parsed back), and every product that feeds an addition
// goes through mul, whose explicit conversion forbids the fusion (the Go
// specification guarantees it). The check compares decoded pixels, not
// bytes, so a change in the PNG encoder cannot make the files stale either.

// samples is the side of the supersampling grid in every pixel: 4 × 4
// gives 17 coverage levels, which at icon sizes looks the same as 8 × 8
// and keeps the palette, and so the PNG, about a third smaller.
const samples = 4

// mul is a*b rounded to float64 on its own, never fused into a later add.
func mul(a, b float64) float64 { return float64(a * b) }

// rounded returns v as the SVG writes it.
func rounded(v float64) float64 {
	f, err := strconv.ParseFloat(num(v), 64)
	if err != nil {
		panic(err) // num always writes a number
	}
	return f
}

func roundedPoint(p point) point { return point{rounded(p.X), rounded(p.Y)} }

// rasterFace is one face of the mark as the renderer sees it: the outline
// Q1 P1 P2 P3 Q3, closed by an arc of radius cut around (cx, cy), filled
// and stroked half wide on every side.
type rasterFace struct {
	poly        [5]point
	cx, cy      float64
	cut, half   float64
	cut2, half2 float64
}

func newRasterFace(g geometry, f face) rasterFace {
	cut, half := rounded(g.cutRadius()), rounded(g.Round)/2
	return rasterFace{
		poly: [5]point{roundedPoint(f.Q1), roundedPoint(f.P1), roundedPoint(f.P2), roundedPoint(f.P3), roundedPoint(f.Q3)},
		cx:   rounded(g.CX), cy: rounded(g.CY),
		cut: cut, half: half, cut2: mul(cut, cut), half2: mul(half, half),
	}
}

// contains reports whether (x, y) is painted by the face's fill or stroke.
func (f rasterFace) contains(x, y float64) bool {
	dx, dy := x-f.cx, y-f.cy
	d2 := mul(dx, dx) + mul(dy, dy)
	if d2 > f.cut2 && insidePolygon(f.poly[:], x, y) {
		return true
	}
	for i := range len(f.poly) - 1 {
		if segmentDistance2(f.poly[i], f.poly[i+1], x, y) <= f.half2 {
			return true
		}
	}
	// The arc runs from Q3 back to Q1 the short way round the node: a point
	// in that wedge is as far from the arc as from the circle.
	a := point{f.poly[4].X - f.cx, f.poly[4].Y - f.cy}
	b := point{f.poly[0].X - f.cx, f.poly[0].Y - f.cy}
	turn := cross(a.X, a.Y, b.X, b.Y) > 0
	inWedge := turn == (cross(a.X, a.Y, dx, dy) >= 0) && turn == (cross(dx, dy, b.X, b.Y) >= 0)
	if inWedge {
		lo, hi := f.cut-f.half, f.cut+f.half
		return d2 >= mul(lo, lo) && d2 <= mul(hi, hi)
	}
	return false
}

func cross(ax, ay, bx, by float64) float64 { return mul(ax, by) - mul(ay, bx) }

// insidePolygon is the even-odd rule.
func insidePolygon(poly []point, x, y float64) bool {
	in := false
	for i := range poly {
		a, b := poly[i], poly[(i+1)%len(poly)]
		if (a.Y > y) != (b.Y > y) {
			at := float64(mul(b.X-a.X, y-a.Y)/(b.Y-a.Y)) + a.X
			if x < at {
				in = !in
			}
		}
	}
	return in
}

// segmentDistance2 is the squared distance from (x, y) to the segment ab.
func segmentDistance2(a, b point, x, y float64) float64 {
	ex, ey := b.X-a.X, b.Y-a.Y
	px, py := x-a.X, y-a.Y
	t := float64((mul(px, ex) + mul(py, ey)) / (mul(ex, ex) + mul(ey, ey)))
	t = min(max(t, 0), 1)
	qx, qy := px-mul(t, ex), py-mul(t, ey)
	return mul(qx, qx) + mul(qy, qy)
}

// plateRadius is the corner radius of the plate (the rx of markSVG's rect).
const plateRadius = 14.0

// onPlate reports whether (x, y) lies on the rounded plate.
func onPlate(x, y float64) bool {
	if x < 0 || y < 0 || x > canvas || y > canvas {
		return false
	}
	dx := max(plateRadius-x, 0, x-(canvas-plateRadius))
	dy := max(plateRadius-y, 0, y-(canvas-plateRadius))
	return mul(dx, dx)+mul(dy, dy) <= plateRadius*plateRadius
}

// rgb parses a "#rrggbb" palette constant.
func rgb(hex string) [3]int {
	v, err := strconv.ParseUint(hex[1:], 16, 32)
	if err != nil || len(hex) != 7 {
		panic(fmt.Sprintf("bad color %q", hex))
	}
	return [3]int{int(v >> 16), int(v >> 8 & 0xff), int(v & 0xff)}
}

// plateMark is the mark on the plate, ready to be sampled.
type plateMark struct {
	faces         [3]rasterFace
	ncx, ncy, nr2 float64
}

func newPlateMark(g geometry) plateMark {
	var m plateMark
	for i, f := range g.faces() {
		m.faces[i] = newRasterFace(g, f)
	}
	nr := rounded(g.Node)
	m.ncx, m.ncy, m.nr2 = rounded(g.CX), rounded(g.CY), mul(nr, nr)
	return m
}

// paintAt is what is drawn at (x, y): -1 off the plate, 0 the plate, 1 to 3
// the top, left and right faces, 4 the node (later parts cover earlier ones).
func (m plateMark) paintAt(x, y float64) int {
	if !onPlate(x, y) {
		return -1
	}
	if dx, dy := x-m.ncx, y-m.ncy; mul(dx, dx)+mul(dy, dy) <= m.nr2 {
		return 4
	}
	paint := 0
	for i := range m.faces {
		if m.faces[i].contains(x, y) {
			paint = 1 + i
		}
	}
	return paint
}

// renderPlate draws g with c on the dark plate at size × size pixels: what
// markSVG(g, c, true) shows.
func renderPlate(g geometry, c markColors, size int) *image.NRGBA {
	m := newPlateMark(g)
	paints := [5][3]int{rgb(ground), rgb(c[0]), rgb(c[1]), rgb(c[2]), rgb(c[3])}
	// unit is the canvas length of half a sample: sample k of a row sits at
	// (2k+1) * unit.
	unit := canvas / float64(2*size*samples)
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	for py := range size {
		for px := range size {
			var count [5]int
			for s := range samples * samples {
				y := float64(2*(py*samples+s/samples)+1) * unit
				x := float64(2*(px*samples+s%samples)+1) * unit
				if p := m.paintAt(x, y); p >= 0 {
					count[p]++
				}
			}
			img.SetNRGBA(px, py, blend(count, paints))
		}
	}
	return img
}

// blend averages the paints of the covered samples, with the coverage as
// alpha, in integers so the result is exact.
func blend(count [5]int, paints [5][3]int) color.NRGBA {
	covered := 0
	for _, n := range count {
		covered += n
	}
	if covered == 0 {
		return color.NRGBA{}
	}
	var ch [3]int
	for i, n := range count {
		for k := range ch {
			ch[k] += n * paints[i][k]
		}
	}
	const all = samples * samples
	return color.NRGBA{
		R: uint8((ch[0] + covered/2) / covered), //nolint:gosec // an average of 0..255 values
		G: uint8((ch[1] + covered/2) / covered), //nolint:gosec // an average of 0..255 values
		B: uint8((ch[2] + covered/2) / covered), //nolint:gosec // an average of 0..255 values
		A: uint8((covered*255 + all/2) / all),
	}
}

// encodePNG writes img as an indexed PNG when it has at most 256 colors
// (it has, at icon sizes, and is then about half the size), else as RGBA.
func encodePNG(img *image.NRGBA) []byte {
	var palette color.Palette
	index := map[color.NRGBA]uint8{}
	b := img.Bounds()
	paletted := image.NewPaletted(b, nil)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := img.NRGBAAt(x, y)
			i, ok := index[c]
			if !ok {
				if len(palette) == 256 {
					return encode(img)
				}
				i = uint8(len(palette)) //nolint:gosec // < 256, checked above
				index[c] = i
				palette = append(palette, c)
			}
			paletted.SetColorIndex(x, y, i)
		}
	}
	paletted.Palette = palette
	return encode(paletted)
}

func encode(img image.Image) []byte {
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestCompression}
	if err := enc.Encode(&buf, img); err != nil {
		panic(err) // writing to memory cannot fail
	}
	return buf.Bytes()
}

// samePixels reports whether the PNG in data decodes to exactly img's pixels.
func samePixels(data []byte, img *image.NRGBA) bool {
	got, err := png.Decode(bytes.NewReader(data))
	if err != nil || got.Bounds() != img.Bounds() {
		return false
	}
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if color.NRGBAModel.Convert(got.At(x, y)) != img.NRGBAAt(x, y) {
				return false
			}
		}
	}
	return true
}
