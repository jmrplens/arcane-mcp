// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
)

// maxPreviewBody caps the request body a safe-mode preview echoes, in bytes.
const maxPreviewBody = 2000

// previewNote is the preview's note.
const previewNote = "Safe mode is on (ARCANE_MCP_SAFE_MODE or --safe-mode): this mutating action was not sent to Arcane."

// previewResult is safe mode's answer to a mutating call: the request that
// would have been sent (method, path, query, a JSON body cut at
// maxPreviewBody bytes) and the parameters, credentials hidden in both,
// rendered as text. It is an error result without structured content, as
// gitlab-mcp-server answers it (D59): the action did not run, so it
// produced none of the value its output schema describes, and a success
// would be a schema-bearing result that does not conform.
func previewResult(deps *Deps, spec *ActionSpec, args map[string]any, j judgement) *mcp.CallToolResult {
	preview, bodyNote := previewData(deps, spec, args, j)
	return ErrorResult(renderPreview(spec, preview, bodyNote))
}

// previewData is what a safe-mode preview says, the text's source: the
// action, whether the call is destructive, its confirmation note, the
// parameters and the request with credentials hidden, and the note on a
// body it does not echo.
func previewData(deps *Deps, spec *ActionSpec, args map[string]any, j judgement) (preview map[string]any, bodyNote string) {
	preview = map[string]any{
		"safeMode":    true,
		"action":      spec.ID,
		"executed":    false,
		"destructive": j.destructive,
		"params":      hideCredentials(args),
		"note":        previewNote,
	}
	if cn := j.confirmNote(spec, args); cn != "" {
		preview["confirmNote"] = cn
	}
	switch {
	case spec.Operation != nil:
		if req, err := BuildRequest(deps, spec, args); err == nil {
			bodyNote = addRequestPreview(preview, req)
		}
	case spec.Method != "":
		preview["request"] = spec.Method + " /api" + spec.Path
	}
	return preview, bodyNote
}

// addRequestPreview adds the route, the query and a JSON body (cut at
// maxPreviewBody bytes) of the request that would have been sent. A body of
// another kind (a multipart upload, raw bytes) is not echoed; the returned
// note says what it is.
func addRequestPreview(preview map[string]any, req arcane.Request) (bodyNote string) {
	preview["request"] = req.Method + " /api" + hidePath(req.Path)
	if len(req.Query) > 0 {
		preview["query"] = hideQuery(req.Query)
	}
	if len(req.Body) == 0 {
		return ""
	}
	if !strings.Contains(req.ContentType, "json") {
		return fmt.Sprintf("%s, %d bytes (not shown)", req.ContentType, len(req.Body))
	}
	body := string(req.Body)
	var decoded any
	if json.Unmarshal(req.Body, &decoded) == nil {
		if redacted, err := json.Marshal(hideCredentials(decoded)); err == nil {
			body = string(redacted)
		}
	}
	if len(body) > maxPreviewBody {
		body = body[:maxPreviewBody] + "..."
	}
	preview["body"] = body
	return ""
}

// hidePath is a request path without the login of a URL one of its arguments
// is. Such a path is shown decoded, any other as it would be sent.
func hidePath(path string) string {
	plain, _ := url.PathUnescape(path) // BuildRequest escaped it
	if shown := hideURLLogins(plain); shown != plain {
		return shown
	}
	return path
}

// hideQuery is the encoded query with its values hidden as the parameters'
// are (hideCredentials), what stands for a hidden value left readable.
func hideQuery(query url.Values) string {
	shown := make(url.Values, len(query))
	for name, values := range query {
		for _, v := range values {
			hidden, _ := hideCredentials(map[string]any{name: v}).(map[string]any)
			text, _ := hidden[name].(string)
			shown.Add(name, text)
		}
	}
	return hiddenInQuery.Replace(shown.Encode())
}

// hiddenInQuery undoes the encoding of hiddenValue and sizeOf.
var hiddenInQuery = strings.NewReplacer("%28", "(", "%29", ")", "+bytes", " bytes")

// renderPreview is the text of a safe-mode preview: a heading that says it
// is a preview, a bold NOT EXECUTED line, the request line, the query,
// whether the call is destructive and its confirmation note, then the
// parameters and the body as JSON blocks. Values come from the structured
// content, so credentials are hidden here exactly as there.
func renderPreview(spec *ActionSpec, preview map[string]any, bodyNote string) string {
	var b strings.Builder
	title := spec.ID
	if spec.Title != "" {
		title = spec.Title + " (" + spec.ID + ")"
	}
	fmt.Fprintf(&b, "## Safe mode preview: %s\n\n", EscapeHeading(title))
	b.WriteString("**NOT EXECUTED.** " + previewNote + " Nothing changed.\n\n")
	if req, ok := preview["request"].(string); ok {
		b.WriteString("- **Request**: " + codeSpan(req, false) + "\n")
	} else {
		b.WriteString("- **Request**: built by the action's handler at run time, not previewed\n")
	}
	if q, ok := preview["query"].(string); ok {
		b.WriteString("- **Query**: " + codeSpan(q, false) + "\n")
	}
	destructive := "no"
	if d, _ := preview["destructive"].(bool); d {
		destructive = "yes (it would need confirmation outside safe mode)"
	}
	b.WriteString("- **Destructive**: " + destructive + "\n")
	if cn, ok := preview["confirmNote"].(string); ok {
		b.WriteString("- **Confirmation note**: " + EscapeInline(cn) + "\n")
	}
	if bodyNote != "" {
		b.WriteString("- **Body**: " + EscapeInline(bodyNote) + "\n")
	}
	if params, ok := preview["params"].(map[string]any); ok && len(params) > 0 {
		b.WriteString("\n### Parameters\n\n")
		writeFenced(&b, "json", indentedJSON(params))
	}
	if body, ok := preview["body"].(string); ok {
		b.WriteString("\n### Body\n\n")
		var decoded any
		if json.Unmarshal([]byte(body), &decoded) == nil {
			writeFenced(&b, "json", indentedJSON(decoded))
		} else {
			// Cut at maxPreviewBody bytes, so no longer valid JSON.
			writeFenced(&b, "text", body)
		}
	}
	b.WriteString("\nTell the user that nothing ran. Only the operator can run it, by restarting the server with safe mode off: ARCANE_MCP_SAFE_MODE unset or false, and no --safe-mode flag, whichever of the two turned it on.\n")
	return b.String()
}
