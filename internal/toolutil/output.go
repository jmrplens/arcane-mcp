// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/openapi"
)

// Output schemas (D33, D59). Every action declares the JSON Schema of its
// structuredContent, relaxed as internal/openapi relaxes Arcane's: types
// stated, every type admits null, nothing required, objects open. An action
// the generic executor runs from a JSON response takes the operation's
// (openapi.Operation.OutputSchema); the others, whose value arcane-mcp
// itself builds (downloads, progress streams, stream windows, a HEAD
// status), take one of the shapes below, attached by the catalog
// (internal/tools). The meta tools and arcane_execute_action declare
// DispatchOutputSchema, since each runs many actions.

// Nullable is a relaxed property: its JSON type, which also admits null,
// and its description.
func Nullable(typ, description string) map[string]any {
	return map[string]any{"type": []any{typ, "null"}, "description": description}
}

// NullableArray is a relaxed array property whose items have the given
// schema.
func NullableArray(items map[string]any, description string) map[string]any {
	return map[string]any{"type": []any{"array", "null"}, "items": items, "description": description}
}

// Untyped is a relaxed property of any JSON type.
func Untyped(description string) map[string]any {
	return map[string]any{"description": description}
}

// OutputObject is a relaxed output schema root: an object with the given
// properties, open to others (MCP requires an output schema's type to be
// exactly "object").
func OutputObject(description string, props map[string]any) map[string]any {
	return map[string]any{"type": "object", "description": description, "properties": props}
}

// statusProps are the members a call whose answer has no body gets
// (ReadResponse, ExecuteREST for a HEAD).
func statusProps() map[string]any {
	return map[string]any{
		"status":     Nullable("string", "ok when Arcane answered with no body (or a HEAD)."),
		"httpStatus": Nullable("integer", "The HTTP status Arcane answered with, when its answer had no body."),
	}
}

// StatusOutputSchema is the value of an answer without a body: a HEAD
// (system.health) or an empty 2xx.
func StatusOutputSchema() map[string]any {
	return OutputObject("Arcane's answer had no body: its status.", statusProps())
}

// AnswerOutputSchema is the value of an Arcane answer the OpenAPI document
// declares no JSON for, read as ReadResponse reads any answer: a JSON
// object (out of Arcane's envelope) with its own members, often a message,
// or the status of an empty answer.
func AnswerOutputSchema() map[string]any {
	props := statusProps()
	props["message"] = Nullable("string", "Arcane's message, when it sends one.")
	return OutputObject("Arcane's answer, out of its {success, data} envelope.", props)
}

// DownloadOutputSchema is the value of a download (ReadResponse's
// readDownload): the text itself, or, for a binary file, its metadata with
// the bytes attached as an embedded resource; the status of an empty
// answer.
func DownloadOutputSchema() map[string]any {
	props := statusProps()
	maps.Copy(props, map[string]any{
		"contentType": Nullable("string", "The media type of the download."),
		"bytes":       Nullable("integer", "Bytes received, up to ARCANE_MCP_MAX_DOWNLOAD_BYTES."),
		"truncated":   Nullable("boolean", "True when the download was cut at ARCANE_MCP_MAX_DOWNLOAD_BYTES."),
		"filename":    Nullable("string", "The file name Arcane gives, when it gives one."),
		"content":     Nullable("string", "The text of a textual download."),
		"encoding":    Nullable("string", "base64 when the binary file is attached to the result as an embedded resource."),
		"note":        Nullable("string", "Why the content is cut or missing."),
	})
	return OutputObject("A download: its text, or the metadata of a binary file attached as an embedded resource.", props)
}

// ProgressOutputSchema is the summary of a progress stream (image pull and
// build, project up, pull, build and redeploy; readProgress).
func ProgressOutputSchema() map[string]any {
	return OutputObject("The summary of Arcane's progress stream.", map[string]any{
		"status":     Nullable("string", "completed, ended (no completion marker) or ok (an empty stream)."),
		"events":     Nullable("integer", "Lines the stream sent."),
		"note":       Nullable("string", "What to check when the stream ended without Arcane's completion marker."),
		"activityId": Nullable("string", "The Arcane activity that follows the operation, for activity.get."),
		"errors":     NullableArray(Nullable("string", "An error the stream reported."), "Errors the stream reported."),
		"tail":       NullableArray(Nullable("string", "A progress line."), "The last distinct progress lines."),
	})
}

// paginationProps are the members of Arcane's BasePaginationResponse.
func paginationProps() map[string]any {
	return map[string]any{
		"currentPage":     Nullable("integer", "Current page, from 1."),
		"itemsPerPage":    Nullable("integer", "Items per page."),
		"totalItems":      Nullable("integer", "Items in the filtered set."),
		"totalPages":      Nullable("integer", "Pages in the filtered set."),
		"grandTotalItems": Nullable("integer", "Items without filters."),
	}
}

// DispatchOutputSchema is the output schema of a tool that runs many
// actions (each meta tool, arcane_execute_action): an open object, since
// the shape is the chosen action's (arcane://tools/{id} and the
// arcane_find_action match carry it), documenting the members every
// action's value may carry: what toolutil.Unwrap adds around Arcane's
// payload (items, value, pagination, cookies, the status of an empty
// answer). Their types agree with every action's own schema (a catalog
// test holds each action's values to both), and conformResult holds every
// result these tools send to both schemas.
func DispatchOutputSchema() map[string]any {
	props := statusProps()
	maps.Copy(props, map[string]any{
		"items": NullableArray(map[string]any{}, "A list answer's items: Arcane's array, out of its envelope."),
		"value": Untyped("A scalar answer: Arcane's value, out of its envelope."),
		"pagination": map[string]any{
			"type":        []any{"object", "null"},
			"description": "Present on paged lists: page with start and limit while currentPage is below totalPages.",
			"properties":  paginationProps(),
		},
		"cookies": map[string]any{
			"type":                 []any{"object", "null"},
			"description":          "Cookies Arcane set with the answer, by name, when a later call needs one (oidc.auth_url's oidc_state).",
			"additionalProperties": Nullable("string", "The cookie's value."),
		},
	})
	return OutputObject("The chosen action's value: its own output schema is in arcane://tools/{id}. Members every action may carry are documented here.", props)
}

// DeclaredOutputSchema is the output schema the tool of spec declares
// under policy: spec.OutputSchema, or nil with output schemas turned off
// (ARCANE_MCP_OUTPUT_SCHEMAS=off).
func DeclaredOutputSchema(spec *ActionSpec, policy Policy) map[string]any {
	if policy.NoOutputSchemas {
		return nil
	}
	return spec.OutputSchema
}

// dispatchSchema is DispatchOutputSchema, built once: conformResult reads
// it on every call through a meta tool or arcane_execute_action, and
// nothing writes to it.
var dispatchSchema = DispatchOutputSchema()

// maxLoggedViolations caps the violations one warning lists.
const maxLoggedViolations = 5

// conformResult makes a successful result fit the output schemas the
// calling tool declares, on every surface: a client may reject a result
// that does not match the declared output schema, and that must never turn
// a successful Arcane call into an error (D33). The result is held to the
// action's own schema and, when the call came through a meta tool or
// arcane_execute_action (surface meta or dynamic), also to
// DispatchOutputSchema, the schema those tools declare: an action's schema
// may leave a member open that the dispatch schema types (a status that is
// not a string, say). The parts of structuredContent that do not fit are
// sent as null (a relaxed schema admits null everywhere below its root),
// and, so that nothing Arcane returned is lost (structuredContent is the
// whole value, D20), the text gains a note with the JSON Pointer and the
// original value of each such part. A warning names the action and where
// Arcane diverged. res is a successful result as Finish writes it
// (structured content and a text block).
func conformResult(ctx context.Context, spec *ActionSpec, policy Policy, surface Surface, res *mcp.CallToolResult) {
	schema := DeclaredOutputSchema(spec, policy)
	if schema == nil {
		return
	}
	fixed, violations := openapi.Conform(schema, res.StructuredContent)
	if surface != SurfaceIndividual {
		var more []openapi.Violation
		fixed, more = openapi.Conform(dispatchSchema, fixed)
		violations = append(violations, more...)
	}
	if len(violations) == 0 {
		return
	}
	shown := make([]string, 0, min(len(violations), maxLoggedViolations))
	for _, v := range violations[:min(len(violations), maxLoggedViolations)] {
		shown = append(shown, v.String())
	}
	logger := policy.Audit.Logger
	if logger == nil {
		logger = slog.Default()
	}
	logger.WarnContext(ctx, "result does not fit the tool's output schema, so the misfit parts are sent as null and their values in the text",
		"action", spec.ID, "violations", len(violations), "first", shown)
	appendText(res, adjustedNote(res.StructuredContent, violations))
	res.StructuredContent = fixed
}

// ConformNoteHeading opens the note conformResult adds to a result's text
// when parts of Arcane's answer were sent as null: the live suite looks for
// it to fail a run whose results the server had to conform
// (test/e2e/harness/outputcheck.go).
const ConformNoteHeading = "**Output schema:**"

// Limits of the adjusted-values note.
const (
	// maxNotedPointers is how many adjusted parts the note lists.
	maxNotedPointers = 20
	// maxNoteJSONBytes caps the JSON block of original values.
	maxNoteJSONBytes = 4000
)

// adjustedNote tells the model which parts of structuredContent were sent
// as null to fit the output schema, with Arcane's original value of each.
func adjustedNote(original any, violations []openapi.Violation) string {
	values := map[string]any{}
	for _, v := range violations {
		if len(values) == maxNotedPointers {
			break
		}
		// A violation's pointer is where Check found the value, so it is
		// always there.
		values[v.Pointer], _ = openapi.ValueAt(original, v.Pointer)
	}
	var b strings.Builder
	fmt.Fprintf(&b, ConformNoteHeading+" %d part(s) of Arcane's answer do not match this tool's output schema, so structuredContent carries null there. Arcane's original values, by JSON Pointer", len(violations))
	if len(violations) > len(values) {
		fmt.Fprintf(&b, " (the first %d)", len(values))
	}
	b.WriteString(":\n\n")
	data := JSONText(values, "  ")
	if len(data) > maxNoteJSONBytes {
		data = strings.ToValidUTF8(data[:maxNoteJSONBytes], "") + fmt.Sprintf("\n... (cut at %d bytes)", maxNoteJSONBytes)
	}
	b.WriteString(Fenced("json", data))
	return b.String()
}

// appendText adds note to the result's text block (the first text block,
// as Finish writes it), or as a text block of its own.
func appendText(res *mcp.CallToolResult, note string) {
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			tc.Text = strings.TrimRight(tc.Text, "\n") + "\n\n" + note
			return
		}
	}
	res.Content = append(res.Content, &mcp.TextContent{Text: note})
}
