// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// DefaultMaxDownloadBytes caps downloads when Deps leaves it unset.
const DefaultMaxDownloadBytes = 4 << 20

// progressTail is how many distinct progress lines a stream summary keeps.
const progressTail = 20

// ReadResponse turns an Arcane response into a Result and closes its body.
func ReadResponse(deps *Deps, resp *http.Response) (*Result, error) {
	defer func() { _ = resp.Body.Close() }()
	mediaType, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	switch {
	case mediaType == "application/x-json-stream" || mediaType == "application/x-ndjson" || mediaType == "application/jsonl":
		return readProgress(progressOf(resp.Request), resp.Body)
	case strings.HasSuffix(mediaType, "json") && !isAttachment(resp):
		return readJSON(resp)
	default:
		return readDownload(deps, resp, mediaType)
	}
}

func isAttachment(resp *http.Response) bool {
	return strings.HasPrefix(strings.ToLower(resp.Header.Get("Content-Disposition")), "attachment")
}

func readJSON(resp *http.Response) (*Result, error) {
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return &Result{Data: map[string]any{"status": "ok", "httpStatus": resp.StatusCode}}, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err = dec.Decode(&v); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	res, err := Unwrap(v)
	if err != nil {
		return nil, err
	}
	addCookies(res, resp)
	return res, nil
}

// addCookies surfaces the cookies a response sets. Some Arcane flows carry
// state the next call needs only in a cookie (oidc.auth_url's oidc_state,
// passed back to oidc.callback as oidcState); without this the MCP caller
// could never chain them.
func addCookies(res *Result, resp *http.Response) {
	cookies := resp.Cookies()
	if len(cookies) == 0 {
		return
	}
	m := make(map[string]any, len(cookies))
	for _, c := range cookies {
		if c.MaxAge < 0 {
			continue // a deletion, not a value
		}
		m[c.Name] = c.Value
	}
	if len(m) == 0 {
		return
	}
	if _, taken := res.Data["cookies"]; !taken {
		res.Data["cookies"] = m
	}
}

// Unwrap removes Arcane's {success, data, pagination} envelope and returns
// the payload as an object: objects as they are, arrays under "items",
// scalars under "value", with "pagination" alongside when present.
func Unwrap(v any) (*Result, error) {
	m, ok := v.(map[string]any)
	if !ok {
		return &Result{Data: wrapValue(v)}, nil
	}
	delete(m, "$schema")
	success, hasSuccess := m["success"].(bool)
	data, hasData := m["data"]
	if !hasSuccess {
		return &Result{Data: m}, nil
	}
	if !success {
		return nil, fmt.Errorf("arcane reported failure: %s", envelopeMessage(m))
	}
	out := wrapValue(data)
	if obj, isObject := data.(map[string]any); isObject {
		delete(obj, "$schema")
	}
	if p, paged := m["pagination"]; paged {
		out["pagination"] = p
	}
	for k, val := range m {
		switch k {
		case "success", "data", "pagination":
		default:
			if _, taken := out[k]; !taken {
				out[k] = val
			}
		}
	}
	if !hasData && len(out) == 0 {
		out["status"] = "ok"
	}
	return &Result{Data: out}, nil
}

func wrapValue(v any) map[string]any {
	switch t := v.(type) {
	case map[string]any:
		return t
	case []any:
		return map[string]any{"items": t}
	case nil:
		return map[string]any{}
	default:
		return map[string]any{"value": t}
	}
}

func envelopeMessage(m map[string]any) string {
	for _, key := range []string{"error", "message"} {
		if s, ok := m[key].(string); ok && s != "" {
			return s
		}
	}
	if d, ok := m["data"].(map[string]any); ok {
		for _, key := range []string{"error", "message"} {
			if s, isString := d[key].(string); isString && s != "" {
				return s
			}
		}
	}
	return JSONText(m, "")
}

func readDownload(deps *Deps, resp *http.Response, mediaType string) (*Result, error) {
	limit := int64(DefaultMaxDownloadBytes)
	if deps != nil && deps.MaxDownloadBytes > 0 {
		limit = deps.MaxDownloadBytes
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, fmt.Errorf("read download: %w", err)
	}
	truncated := int64(len(data)) > limit
	if truncated {
		data = data[:limit]
	}
	if len(data) == 0 {
		return &Result{Data: map[string]any{"status": "ok", "httpStatus": resp.StatusCode}}, nil
	}
	filename := ""
	if _, params, cdErr := mime.ParseMediaType(resp.Header.Get("Content-Disposition")); cdErr == nil {
		filename = params["filename"]
	}
	if mediaType == "" {
		mediaType = http.DetectContentType(data)
		mediaType, _, _ = mime.ParseMediaType(mediaType)
	}
	meta := map[string]any{
		"contentType": mediaType,
		"bytes":       len(data),
		"truncated":   truncated,
	}
	if filename != "" {
		meta["filename"] = filename
	}
	if (isTextual(mediaType) || looksLikeText(mediaType, data)) && utf8.Valid(data) {
		meta["content"] = string(data)
		res := &Result{Data: meta}
		if truncated {
			res.Data["note"] = fmt.Sprintf("Output truncated at %d bytes (ARCANE_MCP_MAX_DOWNLOAD_BYTES).", limit)
		}
		return res, nil
	}
	if truncated {
		meta["note"] = fmt.Sprintf("Binary download exceeds %d bytes (ARCANE_MCP_MAX_DOWNLOAD_BYTES). Raise the limit to receive it.", limit)
		return &Result{Data: meta}, nil
	}
	name := filename
	if name == "" {
		name = "download"
	}
	meta["encoding"] = "base64"
	return &Result{
		Data: meta,
		Extra: []mcp.Content{&mcp.EmbeddedResource{Resource: &mcp.ResourceContents{
			URI:      "arcane://download/" + name,
			MIMEType: mediaType,
			Blob:     data,
		}}},
	}, nil
}

// looksLikeText reports a generic binary type whose content is plainly text:
// Arcane labels log downloads application/octet-stream. readDownload has
// already sniffed a missing media type, so mediaType is never empty here.
func looksLikeText(mediaType string, data []byte) bool {
	if mediaType != "application/octet-stream" {
		return false
	}
	head := data
	if len(head) > 8192 {
		head = head[:8192]
	}
	return !bytes.ContainsRune(head, 0)
}

func isTextual(mediaType string) bool {
	switch {
	case strings.HasPrefix(mediaType, "text/"):
		return true
	case strings.HasSuffix(mediaType, "json"), strings.HasSuffix(mediaType, "xml"), strings.HasSuffix(mediaType, "yaml"):
		return true
	case mediaType == "application/x-pem-file", mediaType == "application/x-x509-ca-cert", mediaType == "application/pem-certificate-chain":
		return true
	}
	return false
}

// streamProgress is the progress reporter of the tool call behind a
// response, bound to that call's context.
type streamProgress struct {
	ctx context.Context
	rep *Progress
}

// progressOf returns the reporter of the call that sent req (the request
// behind a response, which carries the context the call passed to
// arcane.Client.Do): nil when the call has no progress token, or there is
// no request (a response not built by an HTTP client).
//
// @contextcheck(req_has_ctx)
func progressOf(req *http.Request) *streamProgress {
	if req == nil {
		return nil
	}
	ctx := req.Context()
	rep := ProgressFrom(ctx)
	if rep == nil {
		return nil
	}
	return &streamProgress{ctx: ctx, rep: rep}
}

// readProgress consumes a newline-delimited JSON progress stream (image
// pull/build, project up/pull/build/redeploy) and summarizes it. With a
// reporter, each line is also a (rate-limited) progress notification and
// the summary ends with a final one. Lines may be raw build output; the
// reporter normalizes every message it sends (progressLine). A handler
// that reads two streams in one call reports them as consecutive stages.
func readProgress(sp *streamProgress, body io.Reader) (*Result, error) {
	sc := bufio.NewScanner(body)
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	var p progress
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		p.lines++
		var ev map[string]any
		if json.Unmarshal(line, &ev) != nil {
			p.push(string(line))
			if sp != nil {
				sp.rep.Update(sp.ctx, float64(p.lines), 0, string(line))
			}
			continue
		}
		p.add(ev)
		if sp != nil {
			sp.rep.Update(sp.ctx, float64(p.lines), 0, progressMessage(ev))
		}
	}
	if err := sc.Err(); err != nil {
		p.errs = append(p.errs, "stream interrupted: "+err.Error())
	}
	res, err := p.result()
	if sp != nil {
		sp.rep.Done(sp.ctx, float64(p.lines), 0, p.final())
	}
	return res, err
}

// progress is what readProgress has gathered from a stream so far.
type progress struct {
	lines      int
	activityID string
	done       bool
	errs       []string
	tail       []string // the last progressTail distinct lines
}

// push keeps s as the latest line, unless it is empty or repeats the last.
func (p *progress) push(s string) {
	s = strings.TrimSpace(s)
	if s == "" || (len(p.tail) > 0 && p.tail[len(p.tail)-1] == s) {
		return
	}
	p.tail = append(p.tail, s)
	if len(p.tail) > progressTail {
		p.tail = p.tail[1:]
	}
}

// add takes in one decoded event.
func (p *progress) add(ev map[string]any) {
	if id, ok := ev["activityId"].(string); ok && p.activityID == "" {
		p.activityID = id
	}
	if d, ok := ev["done"].(bool); ok && d {
		p.done = true
	}
	if e := progressError(ev); e != "" {
		p.errs = append(p.errs, e)
	}
	p.push(progressText(ev))
}

// result summarizes the stream; a stream that reported errors is a failure.
func (p *progress) result() (*Result, error) {
	status := "completed"
	note := ""
	switch {
	case len(p.errs) > 0:
		status = "failed"
	case !p.done && p.lines == 0:
		status = "ok"
	case !p.done:
		status = "ended"
		note = "The stream ended without Arcane's completion marker. Check the outcome (activity.get with activityId, or the resource itself)."
	}
	out := map[string]any{"status": status, "events": p.lines}
	if note != "" {
		out["note"] = note
	}
	if p.activityID != "" {
		out["activityId"] = p.activityID
	}
	if len(p.errs) > 0 {
		out["errors"] = p.errs
	}
	if len(p.tail) > 0 {
		out["tail"] = p.tail
	}
	if status == "failed" {
		return nil, errors.New("operation failed: " + JSONText(out, ""))
	}
	return &Result{Data: out}, nil
}

// final is the message of the last progress notification of a stream.
func (p *progress) final() string {
	switch {
	case len(p.errs) > 0:
		return fmt.Sprintf("failed after %d event(s): %s", p.lines, p.errs[len(p.errs)-1])
	case p.done:
		return fmt.Sprintf("completed (%d event(s))", p.lines)
	default:
		return fmt.Sprintf("stream ended (%d event(s))", p.lines)
	}
}

// progressMessage describes one event for a progress notification: its
// text, plus the percentage of the layer or step when Docker's
// progressDetail gives one ("abc123 Downloading: 45%").
func progressMessage(ev map[string]any) string {
	msg := progressText(ev)
	if e := progressError(ev); e != "" {
		msg = strings.TrimSpace(msg + " error: " + e)
	}
	if d, ok := ev["progressDetail"].(map[string]any); ok {
		cur, curOK := d["current"].(float64)
		total, totalOK := d["total"].(float64)
		if curOK && totalOK && total > 0 && msg != "" {
			msg += fmt.Sprintf(": %d%%", int(min(cur/total, 1)*100))
		}
	}
	if msg == "" {
		msg = "working"
	}
	return msg
}

func progressError(ev map[string]any) string {
	switch e := ev["error"].(type) {
	case string:
		return e
	case map[string]any:
		if m, ok := e["message"].(string); ok {
			return m
		}
	}
	if d, ok := ev["errorDetail"].(map[string]any); ok {
		if m, isString := d["message"].(string); isString {
			return m
		}
	}
	return ""
}

func progressText(ev map[string]any) string {
	var parts []string
	for _, key := range []string{"id", "status", "stream", "message", "type", "phase", "service"} {
		if s, ok := ev[key].(string); ok && s != "" {
			if key == "type" && s == "activity" {
				return ""
			}
			parts = append(parts, s)
		}
	}
	if len(parts) == 0 {
		if _, ok := ev["done"]; ok {
			return "done"
		}
		return ""
	}
	return strings.Join(parts, " ")
}

// EncodeBase64 is exposed for handlers that build blobs themselves.
func EncodeBase64(b []byte) string { return base64.StdEncoding.EncodeToString(b) }
