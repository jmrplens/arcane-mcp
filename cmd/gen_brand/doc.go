// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Command gen_brand writes every vector brand asset of arcane-mcp from one
// parametric geometry, so the mark cannot drift between its surfaces.
//
// The mark is "the crate": an isometric container cube split into three
// faces around a single node. The node is the one action catalog; the three
// faces are the three tool surfaces projected from it (dynamic find/execute,
// one meta tool per domain, one individual tool per action); the cube is the
// container a Docker host runs. The gaps between the faces form a Y that
// leaves the node in three directions, the "fan-out" of the sibling
// gitlab-mcp-server mark said in container geometry. The geometry lives
// here as constants; every emitter renders the same faces at its own scale
// and in its own colors.
//
// The card backgrounds are procedural: circuit traces walked on a grid by a
// fixed-seed generator and a field of container slots, so every asset stays
// reproducible text and -check stays a byte comparison.
//
// Outputs (relative to the repository root):
//
//	.github/brand/logo.svg          the mark on its dark plate
//	.github/brand/logo-mono.svg     single-color currentColor mark, no ground
//	.github/brand/banner.svg        1280×400 README banner
//	.github/brand/social.svg        1280×640 GitHub social preview
//	site/public/og.svg              1200×630 Open Graph card
//	site/public/favicon.svg         the mark tuned for 16 px, on its plate
//	site/src/assets/logo.svg        Starlight header mark, dark theme
//	site/src/assets/logo-light.svg  Starlight header mark, light theme
//	internal/brand/icons/icon-32.png
//	                                MCP icon of the server, tools, prompts
//	                                and resources, drawn by raster.go
//
// Usage:
//
//	go run ./cmd/gen_brand            # write every asset
//	go run ./cmd/gen_brand -check     # exit 1 when any asset is stale
//
// The MCP icon PNG is drawn here (raster.go) and -check compares its
// decoded pixels. The other PNG derivatives are rendered from the SVGs by
// `make gen-brand` (cmd/gen_brand/rasterize.mjs); they are not part of
// -check.
package main
