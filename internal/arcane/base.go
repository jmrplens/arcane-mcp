// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package arcane

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"net/url"
	"strings"
)

// parseBase reads an Arcane server URL (a trailing /api is accepted and
// dropped) and takes its userinfo out of it: base has none, and basic is the
// Authorization header that says the same ("" for none), as net/http would
// make it from the URL.
//
// It is the one place a base URL is read, for the client and for the checks
// without a credential (PublicRequest), because a URL with userinfo reaches
// errors: net/http and the WebSocket client name the request's URL in theirs,
// with only a password masked, so http://TOKEN@arcane would hand the token to
// the MCP client and the log. No error here quotes the value.
func parseBase(raw string) (base *url.URL, basic string, err error) {
	u, err := url.Parse(strings.TrimRight(raw, "/"))
	if err != nil {
		return nil, "", errors.New("parse base URL: it is not a URL (not quoted: it may hold a password)")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, "", errors.New("the base URL must be http or https")
	}
	if u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		// The same rule as config's for ARCANE_URL (D28): a query would be
		// sent only with the calls that pass none of their own, and a
		// fragment never.
		return nil, "", errors.New("a base URL has no query or fragment")
	}
	u.Path = strings.TrimSuffix(u.Path, APIPrefix)
	if u.User != nil {
		password, _ := u.User.Password()
		basic = "Basic " + base64.StdEncoding.EncodeToString([]byte(u.User.Username()+":"+password))
		u.User = nil
	}
	return u, basic, nil
}

// setBasic gives h the Authorization of the base URL's userinfo (parseBase)
// unless the request has one of its own.
func setBasic(h http.Header, basic string) {
	if basic != "" && h.Get("Authorization") == "" {
		h.Set("Authorization", basic)
	}
}

// PublicRequest is a GET of one of Arcane's public routes (path is relative
// to /api) at baseURL, for the checks that send no credential of this
// server's: only what the URL's own userinfo says.
func PublicRequest(ctx context.Context, baseURL, path, userAgent string) (*http.Request, error) {
	base, basic, err := parseBase(baseURL)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base.String()+APIPrefix+path, http.NoBody)
	if err != nil {
		return nil, err //nolint:wrapcheck // the callers say what the request was for
	}
	setBasic(req.Header, basic)
	if userAgent != "" {
		req.Header.Set("User-Agent", userAgent)
	}
	return req, nil
}
