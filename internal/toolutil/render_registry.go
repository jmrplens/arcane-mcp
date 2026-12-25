// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"errors"
	"fmt"
	"sync"
)

// RendererFunc writes the text of one action's successful results, in place
// of the generic rendering. It returns "" to leave a result it does not
// handle to the generic rendering. Values from Arcane must go through the
// escapers (EscapeInline, EscapeCell, EscapeHeading, Fenced); the text is
// normalized afterwards whatever the function writes, and next steps are
// added after it as for any other action.
type RendererFunc func(spec *ActionSpec, res *Result) string

// renderers holds the bespoke renderers by action ID.
var renderers = struct {
	sync.RWMutex
	byID map[string]RendererFunc
}{byID: map[string]RendererFunc{}}

// RegisterRenderer installs a bespoke renderer for one action, by canonical
// ID, from a domain package's init (its markdown.go). The generic renderer
// stays the default for every other action. Registering twice for one ID, an
// empty ID or a nil function panics; a registration for an ID the catalog
// does not declare is caught by ValidateRendering where the catalog is built.
func RegisterRenderer(actionID string, fn RendererFunc) {
	if actionID == "" || fn == nil {
		panic("toolutil: RegisterRenderer needs an action ID and a function")
	}
	renderers.Lock()
	defer renderers.Unlock()
	if _, dup := renderers.byID[actionID]; dup {
		panic(fmt.Sprintf("toolutil: a renderer for %q is already registered", actionID))
	}
	renderers.byID[actionID] = fn
}

// RegisteredRenderers returns the IDs with a bespoke renderer, sorted.
func RegisteredRenderers() []string {
	renderers.RLock()
	defer renderers.RUnlock()
	return SortedKeys(renderers.byID)
}

// registeredRenderer returns the renderer for id, or nil.
func registeredRenderer(id string) RendererFunc {
	renderers.RLock()
	defer renderers.RUnlock()
	return renderers.byID[id]
}

// unregisterRenderer removes a registration (tests only).
func unregisterRenderer(id string) {
	renderers.Lock()
	defer renderers.Unlock()
	delete(renderers.byID, id)
}

// ValidateRendering checks the rendering declarations against every declared
// action (all of them, before read-only mode or exclusions filter the
// catalog): a renderer registered for an ID that is not declared, and an
// action named in backticks in a NextSteps sentence or an empty-list text
// (RenderHint.Empty) that is not declared, are errors, as Overlay.Apply's
// refinement of an unknown ID is, so an upstream rename cannot leave them
// behind silently.
func ValidateRendering(specs []ActionSpec) error {
	declared := make(map[string]bool, len(specs))
	for i := range specs {
		declared[specs[i].ID] = true
	}
	var errs []error
	for _, id := range RegisteredRenderers() {
		if !declared[id] {
			errs = append(errs, fmt.Errorf("a renderer is registered for %q, which is not a declared action", id))
		}
	}
	for i := range specs {
		for _, id := range undeclaredRefs(specs[i].Rendering.Empty, declared) {
			errs = append(errs, fmt.Errorf("%s: empty-list text names %q, which is not a declared action", specs[i].ID, id))
		}
		for _, sentence := range specs[i].NextSteps {
			for _, id := range undeclaredRefs(sentence, declared) {
				errs = append(errs, fmt.Errorf("%s: next step names %q, which is not a declared action", specs[i].ID, id))
			}
		}
	}
	return errors.Join(errs...)
}

// undeclaredRefs are the actions text names in backticks that declared does
// not have, in the order it names them.
func undeclaredRefs(text string, declared map[string]bool) []string {
	var ids []string
	for _, m := range actionRef.FindAllStringSubmatch(text, -1) {
		if !declared[m[1]] {
			ids = append(ids, m[1])
		}
	}
	return ids
}
