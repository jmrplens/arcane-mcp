// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"

	"github.com/google/jsonschema-go/jsonschema"
)

// SchemaFor reflects a Go input struct into the map form ActionSpec carries,
// for hand-written actions. The struct's jsonschema tags are the
// descriptions; a schema that cannot be reflected is a programming error.
func SchemaFor[T any]() map[string]any {
	sch, err := jsonschema.For[T](&jsonschema.ForOptions{})
	if err != nil {
		panic(fmt.Sprintf("toolutil: reflect schema of %v: %v", reflect.TypeFor[T](), err))
	}
	raw, err := json.Marshal(sch)
	if err != nil {
		panic(fmt.Sprintf("toolutil: encode schema of %v: %v", reflect.TypeFor[T](), err))
	}
	var m map[string]any
	if err = json.Unmarshal(raw, &m); err != nil {
		panic(fmt.Sprintf("toolutil: decode schema of %v: %v", reflect.TypeFor[T](), err))
	}
	return m
}

// SchemaProperties returns the "properties" object of an object schema,
// adding an empty one when the schema has none (or has one of another type),
// so hand-written actions can add or remove properties in place.
func SchemaProperties(schema map[string]any) map[string]any {
	if props, ok := schema["properties"].(map[string]any); ok {
		return props
	}
	props := map[string]any{}
	schema["properties"] = props
	return props
}

// DecodeArgs decodes validated arguments into a hand-written action's input
// struct.
func DecodeArgs[T any](args map[string]any) (T, error) {
	var out T
	raw, err := json.Marshal(args)
	if err != nil {
		return out, fmt.Errorf("encode params: %w", err)
	}
	if err = json.Unmarshal(raw, &out); err != nil {
		return out, fmt.Errorf("decode params: %w", err)
	}
	return out, nil
}

// Environment returns id, or the configured default when id is empty.
func (d *Deps) Environment(id string) (string, error) {
	if id != "" {
		return id, EnvironmentIDError(id)
	}
	if d.EnvironmentID != "" {
		return d.EnvironmentID, EnvironmentIDError(d.EnvironmentID)
	}
	return "", errors.New("environmentId is required: no default environment is configured")
}
