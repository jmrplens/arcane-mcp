// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package livestream

import "github.com/jmrplens/arcane-mcp/v3/internal/toolutil"

// The output schemas of the values this package's handlers build, relaxed
// as every output schema is (toolutil output.go): the catalog attaches each
// to the actions whose handler it is (internal/tools output_schemas.go).

// stoppedProp is why a stream window closed (toolutil.StopReason).
func stoppedProp() map[string]any {
	return toolutil.Nullable("string", "Why collection stopped, in words: the window elapsed, a message or byte limit was reached, or Arcane closed the stream.")
}

// LogsOutputSchema is LogsHandler's value: the log lines of a window.
func LogsOutputSchema() map[string]any {
	line := map[string]any{
		"type":        []any{"object", "null"},
		"description": "One log line as Arcane sent it.",
		"properties": map[string]any{
			"message":     toolutil.Nullable("string", "The line, terminal escapes removed."),
			"timestamp":   toolutil.Nullable("string", "When the line was written, with timestamps."),
			"level":       toolutil.Nullable("string", "The line's level, when Arcane gives one."),
			"service":     toolutil.Nullable("string", "The compose service or swarm task that wrote the line, on project and service logs."),
			"containerId": toolutil.Nullable("string", "The container that wrote the line, when Arcane names it."),
		},
	}
	return toolutil.OutputObject("The log lines that arrived in the window.", map[string]any{
		"lines":   toolutil.NullableArray(line, "The lines, oldest first."),
		"count":   toolutil.Nullable("integer", "How many lines arrived."),
		"stopped": stoppedProp(),
	})
}

// ExecOutputSchema is ExecHandler's value: one command's output.
func ExecOutputSchema() map[string]any {
	return toolutil.OutputObject("The output of the command run in the container's terminal.", map[string]any{
		"output":    toolutil.Nullable("string", "What the command printed."),
		"completed": toolutil.Nullable("boolean", "True when the command finished within the window."),
		"exitCode":  toolutil.Nullable("integer", "The command's exit code, when it finished."),
		"note":      toolutil.Nullable("string", "Why the output may be partial."),
	})
}

// AttachOutputSchema is AttachHandler's value: what a container's main
// process printed while the call was attached.
func AttachOutputSchema() map[string]any {
	return toolutil.OutputObject("What the container's main process printed while the call was attached.", map[string]any{
		"output":    toolutil.Nullable("string", "The output of the window, stdout and stderr together, terminal escapes removed. Nothing printed before the call is in it."),
		"inputSent": toolutil.Nullable("boolean", "True when input was sent to the process."),
		"stopped":   stoppedProp(),
	})
}

// SamplesOutputSchema is the value of a Samples handler: one sample, or
// several, of a stream that sends a JSON document per message.
func SamplesOutputSchema() map[string]any {
	return toolutil.OutputObject("The samples that arrived in the window.", map[string]any{
		"count":   toolutil.Nullable("integer", "How many samples arrived."),
		"sample":  toolutil.Untyped("The one sample, when only one arrived."),
		"samples": toolutil.NullableArray(map[string]any{}, "The samples, oldest first, when several arrived."),
		"stopped": stoppedProp(),
	})
}

// SSEOutputSchema is SSEHandler's value: the server-sent events of a
// window.
func SSEOutputSchema() map[string]any {
	event := map[string]any{
		"type":        []any{"object", "null"},
		"description": "One event.",
		"properties": map[string]any{
			"event": toolutil.Nullable("string", "The event's name, when it has one."),
			"data":  toolutil.Untyped("The event's data, decoded when it is JSON."),
		},
	}
	return toolutil.OutputObject("The events that arrived in the window.", map[string]any{
		"count":   toolutil.Nullable("integer", "How many events arrived."),
		"events":  toolutil.NullableArray(event, "The events, oldest first."),
		"stopped": stoppedProp(),
	})
}
