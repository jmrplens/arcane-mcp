// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"github.com/google/jsonschema-go/jsonschema"
)

var resolvedCache sync.Map // *ActionSpec → *jsonschema.Resolved

// Resolved returns spec's input schema compiled for validation.
func (s *ActionSpec) Resolved() (*jsonschema.Resolved, error) {
	if cached, ok := resolvedCache.Load(s); ok {
		if r, isResolved := cached.(*jsonschema.Resolved); isResolved {
			return r, nil
		}
	}
	sch, err := SchemaFromMap(s.InputSchema)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", s.ID, err)
	}
	r, err := sch.Resolve(&jsonschema.ResolveOptions{ValidateDefaults: false})
	if err != nil {
		return nil, fmt.Errorf("%s: resolve input schema: %w", s.ID, err)
	}
	resolvedCache.Store(s, r)
	return r, nil
}

// SchemaFromMap converts a decoded JSON Schema into a jsonschema.Schema.
func SchemaFromMap(m map[string]any) (*jsonschema.Schema, error) {
	raw, err := json.Marshal(m)
	if err != nil {
		return nil, fmt.Errorf("encode schema: %w", err)
	}
	var sch jsonschema.Schema
	if err = json.Unmarshal(raw, &sch); err != nil {
		return nil, fmt.Errorf("decode schema: %w", err)
	}
	return &sch, nil
}

// ValidateArgs checks args against spec's input schema. The error names the
// action and lists the accepted and required properties, so a model can fix
// its call without another discovery round trip.
func (s *ActionSpec) ValidateArgs(args map[string]any) error {
	r, err := s.Resolved()
	if err != nil {
		return err
	}
	if args == nil {
		args = map[string]any{}
	}
	normalized, err := normalizeJSON(args)
	if err != nil {
		return err
	}
	if err = r.Validate(normalized); err != nil {
		if hidden := hideRefusedValue(err.Error(), s.InputSchema, normalized); hidden != "" {
			return fmt.Errorf("invalid params for %s: %s. %s", s.ID, hidden, s.ParamsHint())
		}
		return fmt.Errorf("invalid params for %s: %w. %s", s.ID, err, s.ParamsHint())
	}
	return nil
}

// ParamsHint summarizes the accepted and required parameters.
func (s *ActionSpec) ParamsHint() string {
	props, _ := s.InputSchema["properties"].(map[string]any)
	names := SortedKeys(props)
	req := RequiredParams(s.InputSchema)
	var b strings.Builder
	if len(req) > 0 {
		fmt.Fprintf(&b, "Required: %s. ", strings.Join(req, ", "))
	}
	if len(names) == 0 {
		b.WriteString("This action takes no parameters.")
	} else {
		fmt.Fprintf(&b, "Accepted: %s.", strings.Join(names, ", "))
	}
	return b.String()
}

// RequiredParams lists a schema's required property names.
func RequiredParams(schema map[string]any) []string {
	var out []string
	switch req := schema["required"].(type) {
	case []any:
		for _, r := range req {
			if s, ok := r.(string); ok {
				out = append(out, s)
			}
		}
	case []string:
		out = append(out, req...)
	}
	return out
}

// normalizeJSON round-trips v through JSON so numbers are float64 and every
// container is map[string]any / []any, the shapes the validator expects.
func normalizeJSON(v map[string]any) (map[string]any, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("encode params: %w", err)
	}
	var out map[string]any
	if err = json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("decode params: %w", err)
	}
	return out, nil
}
