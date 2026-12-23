// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// TestRun_WriteThenCheck_ReportsStaleAndMissingFiles writes every asset
// into a temporary root, then checks that -check passes on the fresh tree
// and fails, naming the file, once one asset is edited and another deleted.
func TestRun_WriteThenCheck_ReportsStaleAndMissingFiles(t *testing.T) {
	root := t.TempDir()
	var out bytes.Buffer
	if err := run(root, false, &out); err != nil {
		t.Fatalf("write: %v", err)
	}
	if got := strings.Count(out.String(), "wrote "); got != len(assets()) {
		t.Fatalf("wrote %d files, want %d:\n%s", got, len(assets()), out.String())
	}
	if err := run(root, true, io.Discard); err != nil {
		t.Fatalf("check on a fresh tree: %v", err)
	}

	edited := filepath.Join(root, ".github", "brand", "banner.svg")
	if err := os.WriteFile(edited, []byte("<svg/>"), 0o644); err != nil {
		t.Fatal(err)
	}
	deleted := filepath.Join(root, "site", "public", "favicon.svg")
	if err := os.Remove(deleted); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	err := run(root, true, &out)
	if err == nil {
		t.Fatal("check passed on an edited and a deleted asset")
	}
	for _, want := range []string{"banner.svg is stale", "favicon.svg is stale"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("check output lacks %q:\n%s", want, out.String())
		}
	}
	if strings.Contains(out.String(), "logo.svg is stale") {
		t.Errorf("check reported an untouched file:\n%s", out.String())
	}
}

// TestRun_UnwritableRoot_ReturnsTheError covers both write failures: a root
// that is a file (the directory cannot be created) and an asset path that
// is already a directory (the file cannot be written).
func TestRun_UnwritableRoot_ReturnsTheError(t *testing.T) {
	t.Run("root is a file", func(t *testing.T) {
		root := filepath.Join(t.TempDir(), "file")
		if err := os.WriteFile(root, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := run(root, false, io.Discard); err == nil || !strings.Contains(err.Error(), "create") {
			t.Fatalf("got %v, want a create error", err)
		}
	})
	t.Run("asset path is a directory", func(t *testing.T) {
		root := t.TempDir()
		if err := os.MkdirAll(filepath.Join(root, ".github", "brand", "logo.svg"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := run(root, false, io.Discard); err == nil || !strings.Contains(err.Error(), "write") {
			t.Fatalf("got %v, want a write error", err)
		}
	})
}

// TestCLI_ExitCodes drives the command's flag handling end to end.
func TestCLI_ExitCodes(t *testing.T) {
	root := t.TempDir()
	var stdout, stderr bytes.Buffer
	if code := cli([]string{"-check", "-root", root}, &stdout, &stderr); code != 1 {
		t.Fatalf("-check on an empty root: exit %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "is stale") || !strings.Contains(stderr.String(), "make gen-brand") {
		t.Errorf("-check stderr does not explain itself:\n%s", stderr.String())
	}
	if code := cli([]string{"-root", root}, &stdout, &stderr); code != 0 {
		t.Fatalf("write: exit %d, want 0; stderr:\n%s", code, stderr.String())
	}
	if code := cli([]string{"-check", "-root", root}, io.Discard, io.Discard); code != 0 {
		t.Fatalf("-check after write: exit %d, want 0", code)
	}
	if code := cli([]string{"-h"}, io.Discard, io.Discard); code != 0 {
		t.Fatalf("-h: exit %d, want 0", code)
	}
	if code := cli([]string{"-no-such-flag"}, io.Discard, io.Discard); code != 2 {
		t.Fatalf("unknown flag: exit %d, want 2", code)
	}
}

// TestMain_PassesTheExitCode reaches main through the exit seam.
func TestMain_PassesTheExitCode(t *testing.T) {
	oldArgs, oldExit := os.Args, exit
	t.Cleanup(func() { os.Args, exit = oldArgs, oldExit })
	got := -1
	exit = func(code int) { got = code }
	os.Args = []string{"gen_brand", "-check", "-root", t.TempDir()}
	main()
	if got != 1 {
		t.Fatalf("main exit code %d, want 1", got)
	}
}

// TestCommittedAssets_AreCurrent is the same gate CI runs: the files in the
// repository are what the generator writes now.
func TestCommittedAssets_AreCurrent(t *testing.T) {
	var out bytes.Buffer
	if err := run(filepath.Join("..", ".."), true, &out); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
}

// TestAssets_AreWellFormedSVG parses every asset as XML and checks that it
// is an accessible SVG with a viewBox.
func TestAssets_AreWellFormedSVG(t *testing.T) {
	for _, a := range assets() {
		if a.pixels != nil {
			continue // a PNG; raster_test.go covers it
		}
		t.Run(a.path, func(t *testing.T) {
			root := svgRoot(t, a.content)
			if root == nil || root.Name.Local != "svg" {
				t.Fatal("root element is not <svg>")
			}
			attrs := map[string]string{}
			for _, at := range root.Attr {
				attrs[at.Name.Local] = at.Value
			}
			for _, k := range []string{"viewBox", "role", "aria-label"} {
				if attrs[k] == "" {
					t.Errorf("<svg> lacks %s", k)
				}
			}
			if !strings.HasSuffix(a.content, "</svg>\n") {
				t.Error("file does not end with </svg> and a newline")
			}
		})
	}
}

// svgRoot parses content as XML, failing t when it is not well-formed, and
// returns its root element (nil when there is none).
func svgRoot(t *testing.T, content string) *xml.StartElement {
	t.Helper()
	dec := xml.NewDecoder(strings.NewReader(content))
	var root *xml.StartElement
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			return root
		}
		if err != nil {
			t.Fatalf("not well-formed: %v", err)
		}
		if se, ok := tok.(xml.StartElement); ok && root == nil {
			cp := se.Copy()
			root = &cp
		}
	}
}

// TestMonoMark_UsesOnlyCurrentColor keeps the single-color variant free of
// literal colors and of a ground.
func TestMonoMark_UsesOnlyCurrentColor(t *testing.T) {
	m := monoSVG()
	if regexp.MustCompile(`#[0-9a-fA-F]{3,6}`).MatchString(m) {
		t.Errorf("mono mark carries a literal color:\n%s", m)
	}
	if strings.Contains(m, "<rect") {
		t.Error("mono mark carries a ground")
	}
}

func dist(a, b point) float64 { return math.Hypot(a.X-b.X, a.Y-b.Y) }

// lineDistance is the distance from p to the line through a and b.
func lineDistance(p, a, b point) float64 {
	return math.Abs((b.X-a.X)*(a.Y-p.Y)-(a.X-p.X)*(b.Y-a.Y)) / dist(a, b)
}

// TestGeometry_GapsAreEqualAndTheNodeIsClear holds the construction the
// brand document describes: the three gaps between faces are exactly Gap
// wide, every cut point lies on the clear circle, and the mark fits the
// canvas with its rounding stroke.
func TestGeometry_GapsAreEqualAndTheNodeIsClear(t *testing.T) {
	for name, g := range map[string]geometry{"mark": mark, "small": smallMark} {
		t.Run(name, func(t *testing.T) {
			f := g.faces()
			top, left, right := f[0], f[1], f[2]
			// Each pair shares one edge of the unexploded cube.
			gaps := map[string]float64{
				"top|left":   lineDistance(left.P3, top.Q1, top.P1),
				"top|right":  lineDistance(right.P1, top.Q3, top.P3),
				"left|right": lineDistance(right.P3, left.Q1, left.P1),
			}
			for pair, d := range gaps {
				if math.Abs(d-g.Gap) > 1e-9 {
					t.Errorf("%s gap is %.6f, want %.6f", pair, d, g.Gap)
				}
			}
			for i, fc := range f {
				checkFace(t, g, i, fc)
			}
			if g.Gap <= g.Round {
				t.Errorf("visible gap %.2f is not positive", g.Gap-g.Round)
			}
		})
	}
}

// checkFace checks that face i's cut points lie on the clear circle and
// that its corners, with the rounding stroke, stay on the canvas.
func checkFace(t *testing.T, g geometry, i int, fc face) {
	t.Helper()
	c := point{g.CX, g.CY}
	for _, q := range []point{fc.Q1, fc.Q3} {
		if math.Abs(dist(q, c)-g.cutRadius()) > 1e-9 {
			t.Errorf("face %d cut point %v is %.4f from the center, want %.4f", i, q, dist(q, c), g.cutRadius())
		}
	}
	m := g.Round / 2
	for _, p := range []point{fc.P1, fc.P2, fc.P3} {
		if p.X-m < 0 || p.Y-m < 0 || p.X+m > canvas || p.Y+m > canvas {
			t.Errorf("face %d corner %v leaves the canvas", i, p)
		}
	}
}

func luminance(hex string) float64 {
	v, err := strconv.ParseUint(strings.TrimPrefix(hex, "#"), 16, 32)
	if err != nil {
		panic(err)
	}
	ch := func(shift uint) float64 {
		c := float64((v>>shift)&0xff) / 255
		if c <= 0.04045 {
			return c / 12.92
		}
		return math.Pow((c+0.055)/1.055, 2.4)
	}
	return 0.2126*ch(16) + 0.7152*ch(8) + 0.0722*ch(0)
}

func contrast(a, b string) float64 {
	la, lb := luminance(a), luminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

// TestPalette_Contrast enforces WCAG AA (4.5:1) for every color the cards
// set text in, and the 3:1 of WCAG 1.4.11 for the parts of the mark that
// carry its shape. The light variant's top face is exempt: on white its
// edge is drawn by the two darker faces beside it.
func TestPalette_Contrast(t *testing.T) {
	cases := []struct {
		name, fg, bg string
		min          float64
	}{
		{"title on ground", textPrimary, ground, 4.5},
		{"tagline on ground", textMuted, ground, 4.5},
		{"accent line on ground", teal, ground, 4.5},
		{"top face on ground", tealLight, ground, 3},
		{"left face on ground", teal, ground, 3},
		{"right face on ground", tealDeep, ground, 3},
		{"node on ground", amber, ground, 3},
		{"right face on the dark header", tealDeep, surface, 3},
		{"light left face on white", lightLeft, "#ffffff", 3},
		{"light right face on white", lightRight, "#ffffff", 3},
		{"light node on white", lightNode, "#ffffff", 3},
		{"light node on the light header", lightNode, "#f6f8fa", 3},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := contrast(c.fg, c.bg); got < c.min {
				t.Errorf("%s on %s is %.2f:1, want at least %.1f:1", c.fg, c.bg, got, c.min)
			}
		})
	}
	for _, line := range append(bannerCard().Text, centredCard(1200, 630, 1).Text...) {
		if got := contrast(line.Fill, ground); got < 4.5 {
			t.Errorf("card text %q in %s is %.2f:1 on the ground", line.Text, line.Fill, got)
		}
	}
}

// TestRNG_IsFixed pins the generator: the backgrounds must not change unless
// the generator itself does.
func TestRNG_IsFixed(t *testing.T) {
	r := &rng{s: 1}
	if got, want := r.next(), uint64(0x910a2dec89025cc1); got != want {
		t.Fatalf("first value %#x, want %#x", got, want)
	}
	for range 1000 {
		if v := r.intn(7); v < 0 || v >= 7 {
			t.Fatalf("intn(7) = %d", v)
		}
		if f := r.float(); f < 0 || f >= 1 {
			t.Fatalf("float() = %v", f)
		}
	}
}

func TestNum_FormatsCompactly(t *testing.T) {
	cases := map[float64]string{0: "0", -0.001: "0", 1.5: "1.5", 2.25: "2.25", 3.456: "3.46", 10: "10", -4.1: "-4.1"}
	for in, want := range cases {
		if got := num(in); got != want {
			t.Errorf("num(%v) = %q, want %q", in, got, want)
		}
	}
}

var coordPair = regexp.MustCompile(`(-?[0-9.]+) (-?[0-9.]+)`)

// slotCorner matches a slot's top-left corner.
var slotCorner = regexp.MustCompile(`x="([0-9.]+)" y="([0-9.]+)"`)

// backgroundPoints lists every trace point and both corners of every slot.
func backgroundPoints(traces, slots string) []point {
	var pts []point
	for _, m := range coordPair.FindAllStringSubmatch(traces, -1) {
		x, _ := strconv.ParseFloat(m[1], 64)
		y, _ := strconv.ParseFloat(m[2], 64)
		pts = append(pts, point{x, y})
	}
	for _, m := range slotCorner.FindAllStringSubmatch(slots, -1) {
		x, _ := strconv.ParseFloat(m[1], 64)
		y, _ := strconv.ParseFloat(m[2], 64)
		pts = append(pts, point{x, y}, point{x + 12, y + 12})
	}
	return pts
}

// TestCards_BackgroundStaysOutOfKeepAreas parses every trace and slot on
// every card and checks that none enters the mark's or the text's area,
// and that each card has a background at all.
func TestCards_BackgroundStaysOutOfKeepAreas(t *testing.T) {
	cards := map[string]card{
		"banner": bannerCard(),
		"social": centredCard(1280, 640, 0xA2CA9E02),
		"og":     centredCard(1200, 630, 0xA2CA9E03),
	}
	for name, c := range cards {
		t.Run(name, func(t *testing.T) {
			r := &rng{s: c.Seed}
			traces := c.traces(r)
			slots := c.slots(r)
			if strings.Count(traces, "<path") < 5 {
				t.Errorf("only %d traces", strings.Count(traces, "<path"))
			}
			for _, p := range backgroundPoints(traces, slots) {
				if p.X < 0 || p.X > c.W || p.Y < 0 || p.Y > c.H {
					t.Errorf("point %v leaves the card", p)
				}
				for _, k := range c.Keep {
					if k.contains(p) {
						t.Errorf("point %v enters keep area %+v", p, k)
					}
				}
			}
		})
	}
}
