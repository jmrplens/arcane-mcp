// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

// PreviewData lets the external tests read what a safe-mode preview says,
// which its text renders (a preview carries no structured content), of a
// call judged by its arguments alone.
func PreviewData(deps *Deps, spec *ActionSpec, args map[string]any) map[string]any {
	preview, _ := previewData(deps, spec, args, judgement{destructive: spec.DestructiveFor(args)})
	return preview
}
