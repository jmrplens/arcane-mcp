// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package upload

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// projectArchiveKind is the only upload kind Arcane downloads.
const projectArchiveKind = "project-archive"

// sessionDownload is upload.session_download: it reads the session's size
// first and refuses a file over ARCANE_MCP_MAX_DOWNLOAD_BYTES before asking
// for it. Arcane deletes the session once it has read the whole file into
// the connection (upload/service.go:431-470 at v3.2.1), whatever the client
// keeps, so a small file over the cap would be lost undelivered. Another
// kind goes to Arcane unchecked: it answers 403 before it reads the session
// (upload/handler.go:171-173), which a size refusal would only hide.
func sessionDownload(ctx context.Context, deps *toolutil.Deps, spec *toolutil.ActionSpec, args map[string]any) (*toolutil.Result, error) {
	req, err := toolutil.BuildRequest(deps, spec, args)
	if err != nil {
		return nil, err
	}
	if kind, _ := args["kind"].(string); kind != projectArchiveKind {
		return toolutil.ExecuteREST(ctx, deps, spec, args)
	}
	// The session is the download's path without its last segment.
	sessionPath := strings.TrimSuffix(req.Path, "/download")
	var session struct {
		Data struct {
			Size int64 `json:"size"`
		} `json:"data"`
	}
	err = deps.Client.JSON(ctx, arcane.Request{Method: http.MethodGet, Path: sessionPath}, &session)
	var apiErr *arcane.APIError
	switch {
	case errors.As(err, &apiErr) && apiErr.Status == http.StatusForbidden:
		// Reading the session needs projects:create, the download only
		// projects:export: a caller with only the latter downloads
		// unchecked, as the usage says.
	case err != nil:
		return nil, err
	default:
		limit := deps.MaxDownloadBytes
		if limit <= 0 {
			limit = toolutil.DefaultMaxDownloadBytes
		}
		if session.Data.Size > limit {
			return nil, fmt.Errorf("the session's file is %d bytes, over ARCANE_MCP_MAX_DOWNLOAD_BYTES (%d), so nothing was downloaded and the session stays: raise the limit, or copy the file chunk by chunk with upload.chunk_get", session.Data.Size, limit)
		}
	}
	return toolutil.ExecuteREST(ctx, deps, spec, args)
}
