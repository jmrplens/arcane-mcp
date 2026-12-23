// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"fmt"
	"path/filepath"
)

// MCP icon. MCP clients show an icon next to the server and next to each
// tool, prompt and resource, mostly at 16 to 24 px, so the icon is the mark
// on its plate (readable on light and dark clients alike, so no theme
// variants are needed) in the 16 px geometry (smallMark, as the favicon).
// internal/brand embeds it and builds the mcp.Icon list the server sends.
//
// It is a PNG only: the MCP specification requires a client that shows
// icons to read PNG and JPEG (SVG is a SHOULD), and VS Code, the client
// that shows tool icons, accepts PNG, JPEG, GIF and WebP but not SVG.

// iconDir is where internal/brand embeds the icon from.
var iconDir = filepath.Join("internal", "brand", "icons")

// iconSize is the side of the PNG, in pixels. VS Code asks for 22 px and
// takes the smallest icon at least that large; 32 px also covers a 16 px
// slot on a double-density screen. There is one icon only: it goes with
// every listed tool, and under protocol 2026-07-28 the SDK repeats the
// server's Implementation, icons included, in the _meta of every result.
const iconSize = 32

// iconAssets are the files internal/brand embeds.
func iconAssets() []asset {
	img := renderPlate(smallMark, darkColors, iconSize)
	return []asset{
		{path: filepath.Join(iconDir, fmt.Sprintf("icon-%d.png", iconSize)), content: string(encodePNG(img)), pixels: img},
	}
}
