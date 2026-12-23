// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package arcane

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/coder/websocket"
)

// maxWSMessage bounds one WebSocket message. Log lines and stats frames are
// small; a diagnostics snapshot of a busy server is the largest frame Arcane
// sends and stays well under this.
const maxWSMessage = 8 << 20

// DialWebSocket opens one of Arcane's WebSocket streams. path is relative to
// /api, like Request.Path.
func (c *Client) DialWebSocket(ctx context.Context, path string, query url.Values, session bool) (*websocket.Conn, error) {
	u, urlErr := c.checkedURL(path, query)
	if urlErr != nil {
		return nil, urlErr
	}
	switch {
	case strings.HasPrefix(u, "https://"):
		u = "wss://" + strings.TrimPrefix(u, "https://")
	case strings.HasPrefix(u, "http://"):
		u = "ws://" + strings.TrimPrefix(u, "http://")
	}
	stale, sent := "", ""
	dial := func(renew bool) (*websocket.Conn, *http.Response, error) {
		hdr := http.Header{}
		hdr.Set("User-Agent", c.userAgent)
		req := Request{Method: http.MethodGet, Path: path, Session: session}
		if c.usesSession(req) {
			token, err := c.sessionToken(ctx, renew, stale)
			if err != nil {
				return nil, nil, err
			}
			hdr.Set("Authorization", "Bearer "+token)
			sent = token
		} else {
			if c.apiKey == "" || session {
				return nil, nil, fmt.Errorf("arcane: %s needs a logged-in session: configure ARCANE_USERNAME and ARCANE_PASSWORD", path)
			}
			hdr.Set("X-API-Key", c.apiKey)
		}
		setBasic(hdr, c.basic)
		return websocket.Dial(ctx, u, &websocket.DialOptions{HTTPClient: c.http, HTTPHeader: hdr})
	}
	conn, resp, err := dial(false)
	if err != nil && resp != nil && resp.StatusCode == http.StatusUnauthorized && c.usesSession(Request{Path: path, Session: session}) {
		stale = sent
		conn, resp, err = dial(true)
	}
	if err != nil {
		if resp != nil && resp.StatusCode >= 400 {
			// coder/websocket hands back a failed handshake's response with
			// its body already read into memory, never a nil body.
			defer func() { _ = drainClose(resp.Body) }()
			return nil, newAPIError(http.MethodGet, path, resp)
		}
		return nil, fmt.Errorf("arcane: websocket %s: %w", path, err)
	}
	conn.SetReadLimit(maxWSMessage)
	return conn, nil
}
