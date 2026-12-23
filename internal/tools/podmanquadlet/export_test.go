// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package podmanquadlet

// IsKubeQuadlet exposes isKubeQuadlet to the external tests.
var IsKubeQuadlet = isKubeQuadlet

// PadContent exposes padContent, whose promise to return args itself (no
// copy) when content is already long enough no caller of update can see.
var PadContent = padContent
