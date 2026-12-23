// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package livestream

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/url"

	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// SamplesInput is the input of stats-style stream actions.
type SamplesInput struct {
	EnvironmentID string `json:"environmentId,omitempty" jsonschema:"Environment ID. Optional: defaults to the configured environment."`
	Samples       int    `json:"samples,omitempty" jsonschema:"Number of samples to collect. Defaults to 1, capped at 60."`
	Seconds       int    `json:"seconds,omitempty" jsonschema:"Longest time to wait for the samples, in seconds. Defaults to 10, capped at 120."`
}

// SamplesSpec configures a samples action.
type SamplesSpec struct {
	// PathTemplate may contain {env} and {res}.
	PathTemplate string
	// IDProperty names the resource parameter, empty for none.
	IDProperty    string
	IDDescription string
	// Global marks a stream outside /agents/{id} (diagnostics), which
	// takes no environmentId.
	Global bool
	// Refusal says how the environment's agent refuses the stream
	// (StreamFailure), AgentRefused unless set. A global stream has no
	// agent and takes none.
	Refusal string
	// Query adds fixed or derived query parameters.
	Query func(args map[string]any) url.Values
	// Extra adds properties to the schema.
	Extra map[string]any
}

const maxSamples = 60

// Schema returns the input schema of a samples action.
func (s SamplesSpec) Schema() map[string]any {
	sch := toolutil.SchemaFor[SamplesInput]()
	props := toolutil.SchemaProperties(sch)
	if s.Global {
		delete(props, "environmentId")
	}
	var req []any
	if s.IDProperty != "" {
		props[s.IDProperty] = map[string]any{"type": "string", "description": s.IDDescription}
		req = append(req, s.IDProperty)
	}
	maps.Copy(props, s.Extra)
	if len(req) > 0 {
		sch["required"] = req
	}
	sch["additionalProperties"] = false
	return sch
}

// Handler collects JSON samples.
func (s SamplesSpec) Handler() toolutil.Handler {
	return func(ctx context.Context, deps *toolutil.Deps, _ *toolutil.ActionSpec, args map[string]any) (*toolutil.Result, error) {
		in, err := toolutil.DecodeArgs[SamplesInput](args)
		if err != nil {
			return nil, err
		}
		path, err := s.path(deps, in, args)
		if err != nil {
			return nil, err
		}
		var q url.Values
		if s.Query != nil {
			q = s.Query(args)
		}
		seconds := in.Seconds
		if seconds <= 0 {
			seconds = 10
		}
		conn, err := deps.Client.DialWebSocket(ctx, path, q, false)
		if err != nil {
			return nil, err
		}
		want := min(max(in.Samples, 1), maxSamples)
		msgs, reason, err := toolutil.CollectWS(ctx, conn, toolutil.CollectOptions{
			Window:           toolutil.StreamWindow(seconds),
			MaxMessages:      want,
			MaxBytes:         maxBytes(deps),
			Unit:             "sample",
			ExpectedMessages: want,
			EOFEndsStream:    true,
		})
		if err != nil {
			refusal := ""
			if !s.Global {
				refusal = firstNonEmpty(s.Refusal, AgentRefused)
			}
			return nil, StreamFailure(err, refusal, "")
		}
		return SamplesResult(msgs, seconds, reason)
	}
}

// path expands the stream's path for the environment (unless the stream is
// global) and the resource the arguments name.
func (s SamplesSpec) path(deps *toolutil.Deps, in SamplesInput, args map[string]any) (string, error) {
	env := ""
	if !s.Global {
		var err error
		if env, err = deps.Environment(in.EnvironmentID); err != nil {
			return "", err
		}
	}
	res := ""
	if s.IDProperty != "" {
		res, _ = args[s.IDProperty].(string)
	}
	return expand(s.PathTemplate, env, res), nil
}

// SamplesResult decodes the collected messages (a message that is not JSON
// is kept as text); one sample is returned as "sample", more as "samples".
// None at all, or none but Arcane's own errors, is an error.
func SamplesResult(msgs []toolutil.WSMessage, seconds int, reason toolutil.StopReason) (*toolutil.Result, error) {
	samples := make([]any, 0, len(msgs))
	failed, failure := 0, ""
	for _, m := range msgs {
		var v any
		if json.Unmarshal(m.Data, &v) != nil {
			v = string(m.Data)
		}
		if e := sampleError(v); e != "" {
			failed, failure = failed+1, e
		}
		samples = append(samples, v)
	}
	if len(samples) == 0 {
		return nil, fmt.Errorf("no sample received within %ds (%s)", seconds, reason)
	}
	if failed == len(samples) {
		return nil, fmt.Errorf("arcane sent an error instead of a sample: %s", failure)
	}
	data := map[string]any{"count": len(samples), "stopped": string(reason)}
	if len(samples) == 1 {
		data["sample"] = samples[0]
	} else {
		data["samples"] = samples
	}
	return &toolutil.Result{Data: data}, nil
}

// sampleError is the error a message of a container stats stream carries in
// place of figures, or "": Arcane accepts the connection first, so a
// container it cannot find and statistics that are switched off are told
// this way (api/ws/container_stats.go and containers.go, Arcane v3.4.1).
func sampleError(v any) string {
	m, _ := v.(map[string]any)
	e, _ := m["error"].(string)
	return e
}
