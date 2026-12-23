// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package brand carries the icon the server sends to MCP clients: the
// "crate" mark of docs/brand.md on its dark plate, as an embedded data: URI.
//
// The file under icons/ is written by cmd/gen_brand (`make gen-brand`) and
// checked by `make check-brand`; do not edit it by hand.
//
// A data URI rather than a link, because a stdio server has no origin a
// client could fetch from, and clients may refuse icons from any other
// origin (the MCP specification allows it; VS Code does it). A PNG, the
// format every client that shows icons must read; VS Code skips SVG icons.
package brand

import (
	"embed"
	"encoding/base64"
	"slices"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

//go:embed icons/icon-32.png
var files embed.FS

// icons is decoded once; Icons hands out copies of the slice, which share
// the string, so 463 tools cost one data URI in memory however many times
// it goes on the wire.
var icons = []mcp.Icon{dataIcon("icons/icon-32.png", "image/png", "32x32")}

// Icons is the icon list of the server and of every tool, prompt and
// resource: one 32 px PNG. VS Code, which shows tool icons, asks for 22 px
// and takes the smallest icon at least that large. One entry keeps the
// bytes small: it is repeated with every tool (463 on the individual
// surface), and protocol 2026-07-28 repeats the server's Implementation in
// the _meta of every result.
func Icons() []mcp.Icon { return slices.Clone(icons) }

// dataIcon is the embedded file name as a base64 data: URI. A missing file
// is a build mistake, so it panics at startup (and in every test).
func dataIcon(name, mimeType, size string) mcp.Icon {
	data, err := files.ReadFile(name)
	if err != nil {
		panic("brand: " + err.Error())
	}
	return mcp.Icon{
		Source:   "data:" + mimeType + ";base64," + base64.StdEncoding.EncodeToString(data),
		MIMEType: mimeType,
		Sizes:    []string{size},
	}
}
