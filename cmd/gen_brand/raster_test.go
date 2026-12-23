// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

// TestRenderPlate_MatchesLibrsvg renders the favicon geometry at 180 px and
// compares it with site/public/favicon.png, which rasterize.mjs renders from
// favicon.svg with librsvg: the two renderers must agree, so the icon PNGs
// are the same mark as the SVGs. Edges may differ by antialiasing only.
func TestRenderPlate_MatchesLibrsvg(t *testing.T) {
	f, err := os.Open(filepath.Join("..", "..", "site", "public", "favicon.png"))
	if err != nil {
		t.Fatal(err)
	}
	ref, err := png.Decode(f)
	_ = f.Close()
	if err != nil {
		t.Fatal(err)
	}
	size := ref.Bounds().Dx()
	mine := renderPlate(smallMark, darkColors, size)
	var far, total int
	for y := range size {
		for x := range size {
			want, ok := color.NRGBAModel.Convert(ref.At(x, y)).(color.NRGBA)
			if !ok {
				t.Fatal("NRGBAModel returned another type")
			}
			d := channelDistance(want, mine.NRGBAAt(x, y))
			total += d
			if d > 64 {
				far++
			}
		}
	}
	mean := float64(total) / float64(size*size)
	if far > 0 || mean > 1 {
		t.Fatalf("%d pixels differ by more than 64, mean difference %.2f (want 0 and at most 1)", far, mean)
	}
}

// channelDistance is the largest difference between two colors' channels.
func channelDistance(a, b color.NRGBA) int {
	d := 0
	for _, p := range [][2]uint8{{a.R, b.R}, {a.G, b.G}, {a.B, b.B}, {a.A, b.A}} {
		d = max(d, abs(int(p[0])-int(p[1])))
	}
	return d
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// TestIconPNG_CheckComparesPixels: -check accepts the committed PNG encoded
// differently (here, as RGBA instead of indexed) and refuses one pixel off,
// a different size or bytes that are not a PNG.
func TestIconPNG_CheckComparesPixels(t *testing.T) {
	var a asset
	for _, x := range assets() {
		if x.pixels != nil {
			a = x
		}
	}
	if a.pixels == nil {
		t.Fatal("no PNG asset")
	}
	if !a.current([]byte(a.content)) {
		t.Fatal("the asset does not match its own encoding")
	}
	if !a.current(encode(a.pixels)) {
		t.Error("the same pixels encoded as RGBA are reported stale")
	}
	off := image.NewNRGBA(a.pixels.Bounds())
	copy(off.Pix, a.pixels.Pix)
	off.Pix[len(off.Pix)/2]++
	if a.current(encode(off)) {
		t.Error("a changed pixel is not reported")
	}
	if a.current(encode(image.NewNRGBA(image.Rect(0, 0, 2, 2)))) {
		t.Error("a different size is not reported")
	}
	if a.current([]byte("not a png")) {
		t.Error("garbage is not reported")
	}
}

// TestEncodePNG_IndexedWhenItFits: icon-sized images are written indexed
// (smaller); an image with more than 256 colors falls back to RGBA, and
// both decode to the pixels given.
func TestEncodePNG_IndexedWhenItFits(t *testing.T) {
	icon := renderPlate(smallMark, darkColors, iconSize)
	if m := decodeModel(t, encodePNG(icon)); m != "paletted" {
		t.Errorf("icon encoded as %s, want paletted", m)
	}
	many := image.NewNRGBA(image.Rect(0, 0, 20, 20))
	for i := range 400 {
		many.SetNRGBA(i%20, i/20, color.NRGBA{R: uint8(i), G: uint8(i >> 8), B: 7, A: 255})
	}
	data := encodePNG(many)
	if m := decodeModel(t, data); m != "rgba" {
		t.Errorf("400 colors encoded as %s, want rgba", m)
	}
	for _, img := range []*image.NRGBA{icon, many} {
		if !samePixels(encodePNG(img), img) {
			t.Error("encodePNG lost pixels")
		}
	}
}

func decodeModel(t *testing.T, data []byte) string {
	t.Helper()
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := img.(*image.Paletted); ok {
		return "paletted"
	}
	return "rgba"
}

// TestIconPNG_Shape spot-checks the 32 px icon: transparent outside the
// plate's rounded corner, ground on the plate's edge, the node's amber at
// the center and a face's teal inside each face.
func TestIconPNG_Shape(t *testing.T) {
	img := renderPlate(smallMark, darkColors, iconSize)
	at := func(x, y int) color.NRGBA { return img.NRGBAAt(x, y) }
	if c := at(0, 0); c.A != 0 {
		t.Errorf("corner pixel %v, want transparent", c)
	}
	opaque := func(hex string) color.NRGBA {
		c := rgb(hex)
		return color.NRGBA{R: uint8(c[0]), G: uint8(c[1]), B: uint8(c[2]), A: 255}
	}
	for _, tc := range []struct {
		name string
		x, y int
		want string
	}{
		{"plate edge", 16, 0, ground},
		{"node", 16, 16, amber},
		{"top face", 16, 5, tealLight},
		{"left face", 6, 16, teal},
		{"right face", 25, 16, tealDeep},
	} {
		if got := at(tc.x, tc.y); got != opaque(tc.want) {
			t.Errorf("%s (%d,%d) = %v, want %s", tc.name, tc.x, tc.y, got, tc.want)
		}
	}
}

// TestBlend_NothingCoveredIsTransparent and the other small helpers.
func TestBlend_NothingCoveredIsTransparent(t *testing.T) {
	if c := blend([5]int{}, [5][3]int{}); c != (color.NRGBA{}) {
		t.Errorf("blend of no samples = %v", c)
	}
	if onPlate(-1, 10) || onPlate(10, canvas+1) || onPlate(0.5, 0.5) || !onPlate(32, 32) {
		t.Error("onPlate misses the plate's bounds or its rounded corner")
	}
	defer func() {
		if recover() == nil {
			t.Error("rgb accepted a bad color")
		}
	}()
	rgb("#12345")
}
