// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Helpers of the Docker-core group (core_*_test.go). Prefixed "core" so they
// never collide with other groups' helpers.

// coreUpload pushes data through a chunked upload session of the given kind
// (image, volume-backup, build-workspace) and returns the complete
// session's ID, ready for the consuming endpoint.
func coreUpload(t *T, kind, filename string, data []byte) string {
	t.Helper()
	sess := t.Must("upload.session_create", map[string]any{
		"kind": kind, "filename": filename, "size": len(data),
	})
	id := Str(sess, "id")
	if id == "" {
		t.Fatalf("upload.session_create returned no id: %v", sess)
	}
	chunkSize := int(coreNum(sess, "chunkSize"))
	if chunkSize <= 0 {
		t.Fatalf("upload.session_create returned no chunkSize: %v", sess)
	}
	for i, off := 0, 0; off < len(data); i, off = i+1, off+chunkSize {
		end := min(off+chunkSize, len(data))
		t.Must("upload.chunk_put", map[string]any{
			"kind": kind, "uploadId": id, "index": i,
			"contentBase64": base64.StdEncoding.EncodeToString(data[off:end]),
		})
	}
	got := t.Must("upload.session_get", map[string]any{"kind": kind, "uploadId": id})
	if got["complete"] != true {
		t.Fatalf("upload session %s is not complete after every chunk: %v", id, got)
	}
	return id
}

// coreNum reads a numeric field by dotted path.
func coreNum(data map[string]any, path string) float64 {
	f, _ := strconv.ParseFloat(Str(data, path), 64)
	return f
}

// coreSetting returns the current value of a setting (findSetting).
func coreSetting(t *T, key string) (string, bool) {
	t.Helper()
	v, _, ok := findSetting(t, key)
	return v, ok
}

// coreCleanup is T.Cleanup that passes confirm only to destructive actions:
// the individual surface rejects an unknown "confirm" argument on a
// non-destructive tool, so T.Cleanup (which always confirms) silently fails
// there for e.g. settings.update.
func coreCleanup(t *T, id string, params map[string]any) {
	confirm := true
	if spec, ok := catalog.Lookup(id); ok {
		confirm = spec.Destructive
	}
	t.T.Cleanup(func() {
		res, err := t.caller.Call(context.Background(), id, params, confirm)
		if err == nil && !res.IsError {
			ledger.cleanup(t, id, t.Surface)
			return
		}
		var msg string
		if err != nil {
			msg = err.Error()
		} else {
			msg = res.Text
		}
		t.Logf("cleanup %s(%v) failed: %s", id, params, msg)
	})
}

// coreWithSetting sets an environment setting for the rest of the scenario
// and restores its previous value afterwards.
func coreWithSetting(t *T, key, value string) {
	t.Helper()
	orig, sc, ok := findSetting(t, key)
	if !ok {
		t.Fatalf("setting %q not found in settings.environment_get or settings.get", key)
	}
	if orig == value {
		return
	}
	coreCleanup(t, sc.update, settingUpdate(key, orig))
	t.Must(sc.update, settingUpdate(key, value))
	if got, _ := coreSetting(t, key); got != value {
		t.Fatalf("setting %s = %q after update, want %q", key, got, value)
	}
}

// coreBlob returns the first embedded binary resource of the last result.
func coreBlob(t *T, id string, params map[string]any) (blob []byte, data map[string]any) {
	t.Helper()
	res := t.MustResult(id, params, false)
	for _, c := range res.Raw.Content {
		if er, ok := c.(*mcp.EmbeddedResource); ok && er.Resource != nil && len(er.Resource.Blob) > 0 {
			if !strings.HasPrefix(er.Resource.URI, "arcane://download/") {
				t.Fatalf("%s: embedded resource URI = %q", id, er.Resource.URI)
			}
			return er.Resource.Blob, res.Data
		}
	}
	t.Fatalf("%s returned no embedded binary resource: %s", id, res.Text)
	return nil, nil
}

// coreRaw renders a value as JSON in full, for content assertions.
func coreRaw(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprintf("%v", v)
	}
	return string(b)
}

// coreEmbeddedBlob returns the blob of an embedded download resource.
func coreEmbeddedBlob(c mcp.Content) []byte {
	if er, ok := c.(*mcp.EmbeddedResource); ok && er.Resource != nil && len(er.Resource.Blob) > 0 {
		return er.Resource.Blob
	}
	return nil
}

// coreEncode is v as JSON, for a request body or an argument holding JSON;
// a value that does not encode fails the scenario.
func coreEncode(t *T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("encode %v: %v", v, err)
	}
	return b
}

// coreJSON renders a value compactly for failure messages.
func coreJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprintf("%v", v)
	}
	if len(b) > 1500 {
		return string(b[:1500]) + "..."
	}
	return string(b)
}

// coreHelper starts a long-running busybox container (pulled by the
// caller) with the scenario's label and returns its ID; deleted at the end.
func coreHelper(t *T, label string, extra map[string]any) (id, name string) {
	t.Helper()
	name = t.Name(label)
	params := map[string]any{
		"name":   name,
		"image":  testImage,
		"cmd":    []any{"sh", "-c", "trap 'exit 0' TERM; echo ready-" + name + "; while true; do sleep 1; done"},
		"labels": map[string]any{"arcane-mcp-e2e": runID},
	}
	maps.Copy(params, extra)
	created := t.Must("container.create", params)
	id = Str(created, "id")
	if id == "" {
		t.Fatalf("container.create returned no id: %v", created)
	}
	t.Cleanup("container.delete", map[string]any{"containerId": id, "force": true, "volumes": true})
	return id, name
}

// coreState returns a container's state ("running", "paused", "exited"...).
func coreState(t *T, id string) string {
	t.Helper()
	got := t.Must("container.get", map[string]any{"containerId": id})
	for _, p := range []string{"state.status", "state.Status", "State.Status", "status"} {
		if s := Str(got, p); s != "" && !strings.HasPrefix(s, "{") {
			return strings.ToLower(s)
		}
	}
	return ""
}

// coreWaitState waits for a container to reach a state.
func coreWaitState(t *T, id, want string) {
	t.Helper()
	t.Eventually(60*time.Second, "container "+id[:12]+" "+want, func() bool {
		return coreState(t, id) == want
	})
}
