// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var (
	cssComment = regexp.MustCompile(`(?s)/\*.*?\*/`)
	cssRule    = regexp.MustCompile(`([^{}]+)\{([^{}]*)\}`)
	cssColor   = regexp.MustCompile(`(--[\w-]+):\s*(#[0-9a-fA-F]{6}|var\((--[\w-]+)\))\s*;`)
)

// siteThemes reads the color tokens of site/src/styles/brand.css, one map
// per theme: the light one is the dark one with its own values on top, as
// the cascade has it, and own holds only those.
func siteThemes(t *testing.T) (dark, light, own map[string]string) {
	t.Helper()
	css, err := os.ReadFile(filepath.Join("..", "..", "site", "src", "styles", "brand.css"))
	if err != nil {
		t.Fatal(err)
	}
	dark, own = map[string]string{}, map[string]string{}
	for _, rule := range cssRule.FindAllStringSubmatch(cssComment.ReplaceAllString(string(css), ""), -1) {
		theme := dark
		if strings.Contains(rule[1], `data-theme="light"`) {
			theme = own
		}
		for _, m := range cssColor.FindAllStringSubmatch(rule[2], -1) {
			theme[m[1]] = m[2]
		}
	}
	light = maps.Clone(dark)
	maps.Copy(light, own)
	for _, theme := range []map[string]string{dark, light} {
		for name, value := range theme {
			for strings.HasPrefix(value, "var(") {
				value = theme[strings.TrimSuffix(strings.TrimPrefix(value, "var("), ")")]
			}
			if value == "" { // not a color of this sheet: a font, a radius
				delete(theme, name)
				continue
			}
			theme[name] = value
		}
	}
	return dark, light, own
}

// TestSiteStyles_Contrast holds the documentation site's palette to WCAG AA:
// 4.5:1 for every color text is set in, on each ground it is set on, and 3:1
// for the marks that carry meaning, in both themes.
func TestSiteStyles_Contrast(t *testing.T) {
	const page, panel, nav, code = "--sl-color-black", "--am-surface", "--sl-color-bg-nav", "--sl-color-bg-inline-code"
	dark, light, own := siteThemes(t)
	for name, theme := range map[string]map[string]string{"dark": dark, "light": light} {
		// Starlight's links and primary button: the high step in the dark
		// theme, the accent itself in the light one.
		link, buttonLabel := "--sl-color-accent-high", "--sl-color-accent-low"
		if name == "light" {
			link, buttonLabel = "--sl-color-accent", "--sl-color-black"
		}
		for _, c := range []struct {
			fg  string
			on  []string
			min float64
		}{
			{"--sl-color-white", []string{page, panel, nav, code}, 4.5},  // headings, strong text
			{"--sl-color-gray-2", []string{page, panel, nav, code}, 4.5}, // body text, header buttons, group labels
			{"--sl-color-gray-3", []string{page, panel}, 4.5},            // leads, notes, labels, the footer
			{"--am-accent-ink", []string{page, panel}, 4.5},              // figures
			{link, []string{page, panel, nav, code}, 4.5},
			{buttonLabel, []string{link}, 4.5},
			{"--am-mark", []string{page, panel}, 4.5},     // section numbers, list marks
			{"--sl-color-accent", []string{page, nav}, 3}, // focus rings
		} {
			for _, bg := range c.on {
				if theme[c.fg] == "" || theme[bg] == "" {
					t.Fatalf("%s: brand.css sets no %s or no %s", name, c.fg, bg)
				}
				if got := contrast(theme[c.fg], theme[bg]); got < c.min {
					t.Errorf("%s: %s on %s is %.2f:1, want at least %.1f:1", name, c.fg, bg, got, c.min)
				}
			}
		}
	}
	// The sheet is unlayered, so a token the light theme does not set keeps
	// its dark value there, over Starlight's own light one.
	for name := range dark {
		if own[name] == "" {
			t.Errorf("%s has no value of its own in the light theme", name)
		}
	}
}

// Muted text (gray-3) does not reach 4.5:1 on the ground of inline code in
// the dark theme, so the landing page's inline code sets a color of its own
// and does not take that of the note it is in.
func TestSiteStyles_LandingInlineCodeSetsItsColor(t *testing.T) {
	css, err := os.ReadFile(filepath.Join("..", "..", "site", "src", "styles", "home.css"))
	if err != nil {
		t.Fatal(err)
	}
	for _, rule := range cssRule.FindAllStringSubmatch(cssComment.ReplaceAllString(string(css), ""), -1) {
		if strings.TrimSpace(rule[1]) != ".home :not(pre) > code" {
			continue
		}
		if !regexp.MustCompile(`(?m)^\s*color: var\(--sl-color-gray-2\);`).MatchString(rule[2]) {
			t.Errorf("inline code does not set --sl-color-gray-2, the color measured on its ground:%s", rule[2])
		}
		return
	}
	t.Error("home.css has no rule for inline code")
}

// The site's dark accents are the brand's.
func TestSiteStyles_AccentsAreThePalette(t *testing.T) {
	dark, _, _ := siteThemes(t)
	for token, want := range map[string]string{
		"--sl-color-black": ground, "--sl-color-gray-1": textPrimary, "--sl-color-gray-3": textMuted,
		"--sl-color-hairline": hairline, "--sl-color-accent": teal, "--sl-color-accent-high": tealLight,
		"--am-surface": surface, "--am-border": trace, "--am-mark": teal, "--am-accent-ink": tealLight,
	} {
		if dark[token] != want {
			t.Errorf("%s is %s, the palette's is %s", token, dark[token], want)
		}
	}
}
