// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package provider

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// The option keys a spec may carry, allow-listed per provider. An unknown
// key is refused rather than ignored: a row that says temperature=0.7 must
// come from a request that carried it.
const (
	OptionTemperature     = "temperature"
	OptionMaxTokens       = "max_tokens"
	OptionMaxTokensField  = "max_tokens_field"
	OptionReasoningEffort = "reasoning_effort"
)

// DefaultMaxTokens bounds one answer when a spec names no ceiling. Output is
// billed as used, so the headroom costs nothing when not taken, and a
// ceiling too low would cut tool calls off and make a model look worse than
// it is.
const DefaultMaxTokens = 4096

// maxMaxTokens refuses a typo that would be a bill.
const maxMaxTokens = 65536

var allowedOptions = map[string][]string{
	Anthropic: {OptionTemperature, OptionMaxTokens},
	OpenAI:    {OptionTemperature, OptionMaxTokens, OptionMaxTokensField, OptionReasoningEffort},
	Fake:      {},
}

// Spec is one configured model.
type Spec struct {
	// Raw is the string it was parsed from, which a row names the model by.
	Raw      string
	Provider string
	// Model is the model identifier, or the fake's variant.
	Model string
	// Temperature is nil to omit the field (the provider's default), which
	// a spec asks for with temperature=default. Unset, it is 0.
	Temperature *float64
	MaxTokens   int
	// MaxTokensField is the name OpenAI-compatible servers take the ceiling
	// under: max_tokens (most local servers) or max_completion_tokens
	// (OpenAI's newer models, which refuse the other).
	MaxTokensField  string
	ReasoningEffort string
}

// String returns the spec as configured.
func (s Spec) String() string { return s.Raw }

// Wire renders the request options the way a published row spells them.
func (s Spec) Wire() map[string]string {
	out := map[string]string{OptionMaxTokens: strconv.Itoa(s.MaxTokens)}
	if s.Temperature == nil {
		out[OptionTemperature] = "provider default"
	} else {
		out[OptionTemperature] = strconv.FormatFloat(*s.Temperature, 'g', -1, 64)
	}
	if s.MaxTokensField != "" {
		out[OptionMaxTokensField] = s.MaxTokensField
	}
	if s.ReasoningEffort != "" {
		out[OptionReasoningEffort] = s.ReasoningEffort
	}
	return out
}

// ParseSpecs reads a comma-separated list of provider:model;key=value specs.
// An empty list is an error: a run must say whom it asks.
func ParseSpecs(list string) ([]Spec, error) {
	var specs []Spec
	seen := map[string]bool{}
	for raw := range strings.SplitSeq(list, ",") {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		spec, err := ParseSpec(raw)
		if err != nil {
			return nil, err
		}
		if !seen[spec.Raw] {
			seen[spec.Raw] = true
			specs = append(specs, spec)
		}
	}
	if len(specs) == 0 {
		return nil, errors.New("no model named: set MODELEVAL_MODELS, e.g. fake:perfect or anthropic:<model>")
	}
	return specs, nil
}

// ParseSpec reads one provider:model;key=value spec.
func ParseSpec(raw string) (Spec, error) {
	head, rest, _ := strings.Cut(raw, ";")
	provider, model, ok := strings.Cut(head, ":")
	provider, model = strings.TrimSpace(provider), strings.TrimSpace(model)
	if !ok || provider == "" || model == "" {
		return Spec{}, fmt.Errorf("model %q is not provider:model", raw)
	}
	allowed, known := allowedOptions[provider]
	if !known {
		return Spec{}, fmt.Errorf("model %q: unsupported provider %q, want one of %s", raw, provider, strings.Join(Names(), ", "))
	}
	zero := 0.0
	spec := Spec{Raw: strings.TrimSpace(raw), Provider: provider, Model: model, Temperature: &zero, MaxTokens: DefaultMaxTokens}
	options := map[string]string{}
	for pair := range strings.SplitSeq(rest, ";") {
		pair = strings.TrimSpace(pair)
		if pair == "" {
			continue
		}
		key, value, isPair := strings.Cut(pair, "=")
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		if !isPair || key == "" || value == "" {
			return Spec{}, fmt.Errorf("model %q: option %q is not key=value", raw, pair)
		}
		if !slices.Contains(allowed, key) {
			return Spec{}, fmt.Errorf("model %q: provider %s takes no option %q (it takes: %s)", raw, provider, key, strings.Join(orNone(allowed), ", "))
		}
		if _, dup := options[key]; dup {
			return Spec{}, fmt.Errorf("model %q: option %q given twice", raw, key)
		}
		options[key] = value
	}
	for _, key := range slices.Sorted(maps.Keys(options)) {
		if err := applyOption(&spec, key, options[key]); err != nil {
			return Spec{}, fmt.Errorf("model %q: %w", raw, err)
		}
	}
	return spec, nil
}

// applyOption sets one validated option on a spec.
func applyOption(s *Spec, key, value string) error {
	switch key {
	case OptionTemperature:
		if value == "default" {
			s.Temperature = nil
			return nil
		}
		t, err := strconv.ParseFloat(value, 64)
		if err != nil || t < 0 || t > 2 {
			return fmt.Errorf("temperature=%q is not a number in 0..2 or \"default\"", value)
		}
		s.Temperature = &t
	case OptionMaxTokens:
		n, err := strconv.Atoi(value)
		if err != nil || n < 1 || n > maxMaxTokens {
			return fmt.Errorf("max_tokens=%q is not a whole number in 1..%d", value, maxMaxTokens)
		}
		s.MaxTokens = n
	case OptionMaxTokensField:
		if value != "max_tokens" && value != "max_completion_tokens" {
			return fmt.Errorf("max_tokens_field=%q is not max_tokens or max_completion_tokens", value)
		}
		s.MaxTokensField = value
	case OptionReasoningEffort:
		s.ReasoningEffort = value
	}
	return nil
}

func orNone(list []string) []string {
	if len(list) == 0 {
		return []string{"none"}
	}
	return list
}
