// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package tools

import (
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/jmrplens/arcane-mcp/v3/internal/tools/livestream"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// fromOperation marks a hand-written handler whose value is the operation's
// answer as the generic executor shapes it, so the operation's output
// schema describes it.
var fromOperation = func() map[string]any { return nil }

// builtOutputs names the output schema of every action whose value
// arcane-mcp builds rather than Arcane's JSON answer the OpenAPI document
// declares: hand-written handlers, downloads, progress streams and the HEAD
// health check (D59). Each schema is written from the Go code that builds
// the value (toolutil's ReadResponse and ExecuteREST, livestream, the
// handlers of the domain overlays), relaxed as every output schema is. Kept
// here, by action ID, rather than in the domain overlays, which other work
// edits; attachOutputSchemas refuses an entry for no action and an action
// left without a schema.
var builtOutputs = map[string]func() map[string]any{
	// Handlers that read the operation's answer as the executor does.
	"auth.logout":              fromOperation, // chooses the credential, then toolutil.ReadResponse
	"event.list_recent":        fromOperation, // each type filter as its own query value, then toolutil.ReadResponse
	"system.upgrade_job_start": fromOperation, // the environments in the path, then toolutil.ReadResponse
	"system.prune_all":         fromOperation, // checks every mode, then toolutil.ExecuteREST
	"podman_quadlet.update":    fromOperation, // pads content to the current file, then toolutil.ExecuteREST
	"container.get":            fromOperation, // toolutil.ExecuteREST, then hides the values secretEnvKeys marks
	"container.edit":           fromOperation, // as container.get
	"container.redeploy":       fromOperation, // as container.get

	// The HEAD health check: a status.
	"system.health": toolutil.StatusOutputSchema,

	// A 204 with no body: the executor's own status.
	"plugin.registry_change":      toolutil.StatusOutputSchema,
	"plugin.sign_in_provider_set": toolutil.StatusOutputSchema,

	// Downloads.
	"build.workspace_file_download":       toolutil.DownloadOutputSchema,
	"container.logs_download":             toolutil.DownloadOutputSchema,
	"environment.mtls_ca_download":        toolutil.DownloadOutputSchema,
	"environment.mtls_bundle_download":    toolutil.DownloadOutputSchema,
	"environment.mtls_file_download":      toolutil.DownloadOutputSchema,
	"image.export":                        toolutil.DownloadOutputSchema,
	"project.workspace_file_download":     toolutil.DownloadOutputSchema,
	"volume.workspace_file_download":      toolutil.DownloadOutputSchema,
	"volume_backup.download":              toolutil.DownloadOutputSchema,
	"vulnerability.export":                toolutil.DownloadOutputSchema,
	"upload.chunk_get":                    toolutil.DownloadOutputSchema,
	"upload.session_download":             toolutil.DownloadOutputSchema,
	"diagnostics.pprof_cmdline":           toolutil.DownloadOutputSchema,
	"diagnostics.pprof_cpu_profile":       toolutil.DownloadOutputSchema,
	"diagnostics.pprof_index":             toolutil.DownloadOutputSchema,
	"diagnostics.pprof_profile":           toolutil.DownloadOutputSchema,
	"diagnostics.pprof_symbol":            toolutil.DownloadOutputSchema,
	"diagnostics.pprof_trace":             toolutil.DownloadOutputSchema,
	"federated_credential.token_exchange": tokenExchangeOutputSchema,
	"webhook.trigger":                     webhookTriggerOutputSchema,

	// Progress streams.
	"image.build":     toolutil.ProgressOutputSchema,
	"image.pull":      toolutil.ProgressOutputSchema,
	"project.build":   toolutil.ProgressOutputSchema,
	"project.deploy":  toolutil.ProgressOutputSchema,
	"project.job_run": toolutil.ProgressOutputSchema,

	// Stream windows.
	"container.logs":            livestream.LogsOutputSchema,
	"project.logs":              livestream.LogsOutputSchema,
	"swarm_service.logs":        livestream.LogsOutputSchema,
	"container.exec":            livestream.ExecOutputSchema,
	"container.attach":          livestream.AttachOutputSchema,
	"container.stats":           livestream.SamplesOutputSchema,
	"container.stats_all":       statsAllOutputSchema,
	"system.stats":              livestream.SamplesOutputSchema,
	"diagnostics.snapshot":      livestream.SamplesOutputSchema,
	"diagnostics.actors_stream": livestream.SamplesOutputSchema,
	"stream.snapshot":           livestream.SSEOutputSchema,
	"system.upgrade_progress":   livestream.SSEOutputSchema,
	"diagnostics.server_logs":   serverLogsOutputSchema,
	"diagnostics.run_command":   runCommandOutputSchema,
}

// operationAdds documents the members a handler named fromOperation adds
// to the operation's answer, by action ID: they join the properties of the
// operation's schema.
var operationAdds = map[string]func() map[string]any{
	"container.get":      secretEnvNoteSchema,
	"container.edit":     secretEnvNoteSchema,
	"container.redeploy": secretEnvNoteSchema,
}

// secretEnvNoteSchema is the member that says a container's details had
// values hidden.
func secretEnvNoteSchema() map[string]any {
	return map[string]any{toolutil.SecretEnvNote: toolutil.Nullable("string", "Present when values of config.env are hidden, those of the variables secretEnvKeys names: how many, and how to read them.")}
}

// statsAllOutputSchema is container.stats_all's value: the samples of the
// batched stats stream, with how many containers were subscribed.
func statsAllOutputSchema() map[string]any {
	s := livestream.SamplesOutputSchema()
	props, _ := s["properties"].(map[string]any)
	props["containers"] = toolutil.Nullable("integer", "How many running containers the stream was asked for.")
	props["note"] = toolutil.Nullable("string", "Why nothing was sampled (no running container).")
	return s
}

// serverLogsOutputSchema is diagnostics.server_logs's value: the log
// entries of a window.
func serverLogsOutputSchema() map[string]any {
	return toolutil.OutputObject("Arcane's own log entries that arrived in the window.", map[string]any{
		"count":   toolutil.Nullable("integer", "How many entries arrived."),
		"entries": toolutil.NullableArray(map[string]any{}, "The entries, oldest first, each decoded when it is JSON."),
		"stopped": toolutil.Nullable("string", "Why collection stopped, in words: the window elapsed, the entry or byte limit was reached, or Arcane closed the stream."),
		"note":    toolutil.Nullable("string", "Present when Arcane closed the stream itself: why entries are missing and where else to read the log."),
	})
}

// runCommandOutputSchema is diagnostics.run_command's value: the result
// message of Arcane's diagnostics stream (types/system DiagnosticsMessage),
// without its type and id.
func runCommandOutputSchema() map[string]any {
	return toolutil.OutputObject("The result of the diagnostics command.", map[string]any{
		"leakReport": map[string]any{"type": []any{"object", "null"}, "description": "leakScan: the goroutine leak report."},
		"snapshot":   map[string]any{"type": []any{"object", "null"}, "description": "A diagnostics snapshot, when Arcane answers with one."},
	})
}

// tokenExchangeOutputSchema is federated_credential.token_exchange's value:
// Arcane's RFC 8693 answer (types/federated FederatedTokenResponse).
func tokenExchangeOutputSchema() map[string]any {
	return toolutil.OutputObject("The RFC 8693 token exchange answer.", map[string]any{
		"access_token":      toolutil.Nullable("string", "The Arcane access token issued."),
		"token_type":        toolutil.Nullable("string", "Bearer."),
		"expires_in":        toolutil.Nullable("integer", "Seconds until the token expires."),
		"issued_token_type": toolutil.Nullable("string", "The RFC 8693 type of the issued token."),
	})
}

// webhookTriggerOutputSchema is webhook.trigger's value: Arcane accepts
// the trigger and runs the action in the background.
func webhookTriggerOutputSchema() map[string]any {
	return toolutil.OutputObject("Arcane's acceptance of the trigger.", map[string]any{
		"status": toolutil.Nullable("string", "accepted: the action runs in the background and its outcome lands in the event log."),
	})
}

// attachOutputSchemas sets every spec's OutputSchema: the builtOutputs
// entry when there is one (fromOperation: the operation's, with the
// members adds documents), else the
// operation's for an action the generic executor runs from a JSON answer.
// It refuses an action left without one, a handler without an entry (its
// value is the handler's to describe), an entry for no action, and an
// addition for an action not marked fromOperation.
func attachOutputSchemas(specs []toolutil.ActionSpec, built, adds map[string]func() map[string]any) error {
	var errs []error
	seen := make(map[string]bool, len(specs))
	for i := range specs {
		seen[specs[i].ID] = true
		errs = append(errs, attachOutputSchema(&specs[i], built[specs[i].ID], adds[specs[i].ID]))
	}
	for _, id := range slices.Sorted(maps.Keys(built)) {
		if !seen[id] {
			errs = append(errs, fmt.Errorf("builtOutputs names %s, which no domain declares", id))
		}
	}
	for _, id := range slices.Sorted(maps.Keys(adds)) {
		if build, ok := built[id]; !ok || build() != nil {
			errs = append(errs, fmt.Errorf("operationAdds names %s, which builtOutputs does not mark fromOperation", id))
		}
	}
	return errors.Join(errs...)
}

// attachOutputSchema sets the OutputSchema of one action: build is its
// builtOutputs entry and add its operationAdds one, each nil when it has
// none.
func attachOutputSchema(s *toolutil.ActionSpec, build, add func() map[string]any) error {
	var fromOp map[string]any
	if s.Operation != nil {
		fromOp = s.Operation.OutputSchema()
	}
	switch {
	case build != nil:
		s.OutputSchema = build()
		if s.OutputSchema == nil {
			s.OutputSchema = withAdds(fromOp, add)
		}
	case s.Handler != nil:
		return fmt.Errorf("%s has a handler: name its output schema in builtOutputs (internal/tools/output_schemas.go)", s.ID)
	default:
		s.OutputSchema = fromOp
	}
	if s.OutputSchema == nil {
		return fmt.Errorf("%s declares no output schema: Arcane's document gives none, so name one in builtOutputs (internal/tools/output_schemas.go)", s.ID)
	}
	return nil
}

// withAdds returns schema with the properties add returns joined to its
// own, or schema as it is when add is nil or there is no schema.
func withAdds(schema map[string]any, add func() map[string]any) map[string]any {
	if add == nil || schema == nil {
		return schema
	}
	props, _ := schema["properties"].(map[string]any)
	if props == nil {
		props = map[string]any{}
		schema["properties"] = props
	}
	maps.Copy(props, add())
	return schema
}
