// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Renders the PNG derivatives of the brand SVGs that cmd/gen_brand writes.
//
// Run from the repository root after `go run ./cmd/gen_brand` (or through
// `make gen-brand`). It needs the documentation site's dependencies
// installed (`cd site && pnpm install`) and no other program.
//
// The SVG is rendered by librsvg through sharp, the image library the site
// already depends on, which renders text with the system's fontconfig
// (DejaVu). sharp also writes the PNG, at zlib level 9, with no timestamp and
// no metadata but the density it rendered at (the pHYs chunk), so a re-run on
// the same inputs produces the same bytes.
import { statSync } from "node:fs";
import { createRequire } from "node:module";
import { resolve } from "node:path";

const root = process.cwd();
const require = createRequire(resolve(root, "site/package.json"));
let sharp;
try {
	sharp = require("sharp");
} catch {
	console.error(
		"rasterize: sharp not found; run `pnpm install` in site/ first",
	);
	process.exit(1);
}

// [source SVG, output PNG, width, height]
const rasters = [
	[".github/brand/social.svg", ".github/brand/social.png", 1280, 640],
	["site/public/og.svg", "site/public/og-image.png", 1200, 630],
	["site/public/favicon.svg", "site/public/favicon.png", 180, 180],
	[".github/brand/logo.svg", "site/public/logo-512.png", 512, 512],
];

// GitHub and the Open Graph consumers accept far larger files; 300 KB keeps
// the repository and the first page load light.
const maxBytes = 300 * 1024;

for (const [src, out, width, height] of rasters) {
	// Render at the target size directly: the density makes librsvg lay
	// the vector out at that size rather than scaling a bitmap.
	const meta = await sharp(resolve(root, src)).metadata();
	const density = Math.round((72 * width) / meta.width);
	await sharp(resolve(root, src), { density })
		.resize(width, height)
		.png({ compressionLevel: 9 })
		.toFile(resolve(root, out));
	const size = statSync(resolve(root, out)).size;
	if (size > maxBytes) {
		throw new Error(`${out} is ${size} bytes, over ${maxBytes}`);
	}
	console.log(`rasterize: wrote ${out} (${width}×${height}, ${size} bytes)`);
}
