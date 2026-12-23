// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package modeleval

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/jmrplens/arcane-mcp/v3/internal/config"
	"github.com/jmrplens/arcane-mcp/v3/internal/testutil/modelcorpus"
	"github.com/jmrplens/arcane-mcp/v3/test/modeleval/provider"
)

// The settings a run reads from the environment.
const (
	// SettingModels is the comma-separated list of provider:model;key=value
	// specs to ask. Empty means the live test skips.
	SettingModels = "MODELEVAL_MODELS"
	// SettingSurfaces is the comma-separated surfaces to run.
	SettingSurfaces = "MODELEVAL_SURFACES"
	// SettingCases selects case identifiers; empty asks the whole corpus.
	// A filtered run's shards are refused by the publisher.
	SettingCases = "MODELEVAL_CASES"
	// SettingRepeat is how many times each case is put.
	SettingRepeat = "MODELEVAL_REPEAT"
	// SettingSpend is the consent a run asking any real provider needs.
	SettingSpend = "MODELEVAL_SPEND"
	// SettingTokenBudget is the run-wide ceiling on billed tokens.
	SettingTokenBudget = "MODELEVAL_TOKEN_BUDGET" //nolint:gosec // G101: a setting's name, not a credential
	// SettingSlice is the individual surface's tool budget (0 = all).
	SettingSlice = "MODELEVAL_SLICE"
	// SettingDir is where shards are written.
	SettingDir = "MODELEVAL_DIR"
	// SettingTarget is the target file scripts/target.sh writes.
	SettingTarget = "MODELEVAL_TARGET"
)

// Bounds that turn a typo into a refusal rather than a bill.
const (
	maxRepeat          = 20
	DefaultTokenBudget = 2_000_000
	maxTokenBudget     = 100_000_000
	maxSlice           = 1024
)

// Defaults for the paths, relative to the repository root.
const (
	DefaultDir    = "dist/modeleval/run"
	DefaultTarget = "dist/modeleval/target.json"
)

// runConfig is what one run was asked to measure.
type runConfig struct {
	Models      []provider.Spec
	Surfaces    []string
	Cases       []string
	Repeat      int
	Spend       bool
	TokenBudget int
	Slice       int
	Dir         string
	Target      string
}

// parseRunConfig reads the settings through read (os.Getenv in a run, a
// table in a test). root anchors the default paths.
func parseRunConfig(read func(string) string, root string) (runConfig, error) {
	var cfg runConfig
	var err error
	if cfg.Models, err = provider.ParseSpecs(read(SettingModels)); err != nil {
		return cfg, err
	}
	if cfg.Surfaces, err = parseSurfaces(read(SettingSurfaces)); err != nil {
		return cfg, err
	}
	if cfg.Cases, err = parseCases(read(SettingCases)); err != nil {
		return cfg, err
	}
	if cfg.Repeat, err = parseCount(SettingRepeat, read(SettingRepeat), 1, 1, maxRepeat); err != nil {
		return cfg, err
	}
	if cfg.TokenBudget, err = parseCount(SettingTokenBudget, read(SettingTokenBudget), DefaultTokenBudget, 1, maxTokenBudget); err != nil {
		return cfg, err
	}
	if cfg.Slice, err = parseCount(SettingSlice, read(SettingSlice), DefaultSlice, 0, maxSlice); err != nil {
		return cfg, err
	}
	if cfg.Spend, err = parseConsent(SettingSpend, read(SettingSpend)); err != nil {
		return cfg, err
	}
	for _, m := range cfg.Models {
		if m.Provider != provider.Fake && !cfg.Spend {
			return cfg, fmt.Errorf("%s names %s, a real provider: set %s=yes to consent to sending requests (and paying for them); "+
				"%s=%d caps the tokens a run may bill", SettingModels, m.Raw, SettingSpend, SettingTokenBudget, cfg.TokenBudget)
		}
	}
	cfg.Dir = pathSetting(read(SettingDir), root, DefaultDir)
	cfg.Target = pathSetting(read(SettingTarget), root, DefaultTarget)
	return cfg, nil
}

func pathSetting(value, root, fallback string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		value = fallback
	}
	if filepath.IsAbs(value) {
		return value
	}
	return filepath.Join(root, value)
}

// defaultSurfaces are what a run measures when not told otherwise: dynamic
// and meta, as gitlab-mcp-server does. The individual surface is available
// on request (MODELEVAL_SURFACES=individual), but its whole list does not
// fit a request, so it is measured on a slice, which answers a different
// question (choice within a filtered list) at a third more cost per run.
var defaultSurfaces = []string{config.SurfaceDynamic, config.SurfaceMeta}

// parseSurfaces reads the surface list; empty is the default surfaces. A
// surface named twice is kept once.
func parseSurfaces(value string) ([]string, error) {
	all := []string{config.SurfaceDynamic, config.SurfaceMeta, config.SurfaceIndividual}
	words := splitList(value)
	if len(words) == 0 {
		return append([]string(nil), defaultSurfaces...), nil
	}
	var out []string
	for _, w := range words {
		if !slices.Contains(all, w) {
			return nil, fmt.Errorf("%s=%q is not one of %s", SettingSurfaces, w, strings.Join(all, ", "))
		}
		if !slices.Contains(out, w) {
			out = append(out, w)
		}
	}
	return out, nil
}

// parseCases reads the case selection and refuses an identifier the corpus
// does not have: silently dropping a mistyped one would report on the cases
// that happened to be spelled right.
func parseCases(value string) ([]string, error) {
	known := modelcorpus.IDs()
	var out []string
	for _, w := range splitList(value) {
		id := strings.ToUpper(w)
		if !slices.Contains(known, id) {
			return nil, fmt.Errorf("%s names %q, which the corpus has no case for", SettingCases, w)
		}
		if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out, nil
}

// parseCount reads a whole number held to lo..hi.
func parseCount(setting, value string, fallback, lo, hi int) (int, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return fallback, nil
	}
	n, err := strconv.Atoi(strings.ReplaceAll(value, "_", ""))
	if err != nil {
		return 0, fmt.Errorf("%s=%q is not a whole number", setting, value)
	}
	if n < lo || n > hi {
		return 0, fmt.Errorf("%s=%d is outside %d..%d", setting, n, lo, hi)
	}
	return n, nil
}

// parseConsent reads a yes/no setting and refuses anything else: a
// misspelled consent must not silently read as either.
func parseConsent(setting, value string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "":
		return false, nil
	case "yes", "true", "1":
		return true, nil
	case "no", "false", "0":
		return false, nil
	default:
		return false, fmt.Errorf("%s=%q is not one of yes, true, 1, no, false, 0", setting, value)
	}
}

func splitList(value string) []string {
	var out []string
	for w := range strings.SplitSeq(value, ",") {
		if w = strings.TrimSpace(w); w != "" {
			out = append(out, w)
		}
	}
	return out
}

// target is the file scripts/target.sh writes.
type target struct {
	Version       int    `json:"version"`
	BaseURL       string `json:"baseUrl"`
	Username      string `json:"username"`
	Password      string `json:"password"`
	EnvironmentID string `json:"environmentId"`
	ArcaneVersion string `json:"arcaneVersion"`
}

// loadTarget reads the target file.
func loadTarget(path string) (target, error) {
	body, err := os.ReadFile(path) //nolint:gosec // G304: the operator's own target file
	if err != nil {
		return target{}, fmt.Errorf("modeleval: no target at %s (%w); run test/modeleval/scripts/target.sh up, or make modeleval-up", path, err)
	}
	var t target
	if err = json.Unmarshal(body, &t); err != nil {
		return target{}, fmt.Errorf("modeleval: %s: %w", path, err)
	}
	if t.Version != 1 || t.BaseURL == "" || t.Username == "" || t.Password == "" {
		return target{}, fmt.Errorf("modeleval: %s is not a version 1 target with a base URL and credentials", path)
	}
	if t.EnvironmentID == "" {
		t.EnvironmentID = "0"
	}
	return t, nil
}

// credentials reads one provider's key and base URL from the environment.
func credentials(read func(string) string, spec provider.Spec) (key, base string) {
	if name, needed := provider.KeyName(spec.Provider); needed {
		key = strings.TrimSpace(read(name))
	}
	if name := provider.BaseURLName(spec.Provider); name != "" {
		base = strings.TrimSpace(read(name))
	}
	return key, base
}
