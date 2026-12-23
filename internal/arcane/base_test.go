// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package arcane_test

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
)

// withUserinfo is raw with userinfo in front of its host.
func withUserinfo(raw, userinfo string) string {
	return strings.Replace(raw, "://", "://"+userinfo+"@", 1)
}

// TestTransportErrors_NoUserinfo: net/http names the request's URL in its
// errors and masks only a password, so a token given as the user name reached
// the MCP client. No kind of request says any of it, and the error still
// unwraps to what failed.
func TestTransportErrors_NoUserinfo(t *testing.T) {
	calls := map[string]func(base string) error{
		"API key": func(base string) error {
			return doErr(mustClient(t, arcane.Options{BaseURL: base, APIKey: "k"}), arcane.Request{Path: "/x"})
		},
		"login": func(base string) error {
			return doErr(mustClient(t, arcane.Options{BaseURL: base, Username: "u", Password: "p"}), arcane.Request{Path: "/x"})
		},
		"websocket": func(base string) error {
			conn, err := mustClient(t, arcane.Options{BaseURL: base, APIKey: "k"}).DialWebSocket(context.Background(), "/ws/x", nil, false)
			if err == nil {
				_ = conn.CloseNow()
			}
			return err
		},
		"version": func(base string) error {
			_, err := arcane.ReadVersion(context.Background(), http.DefaultClient, base, "")
			return err
		},
	}
	for name, call := range calls {
		for _, userinfo := range []string{"s3cret", "s3cret:", "u:s3cret", "s3cret:s3cret", "s3cret%2F"} {
			t.Run(name+" "+userinfo, func(t *testing.T) {
				err := call(withUserinfo("http://127.0.0.1:1", userinfo))
				if err == nil {
					t.Fatal("the call succeeded")
				}
				if text := err.Error(); strings.Contains(text, "s3cret") || strings.Contains(text, "@") || !strings.Contains(text, "127.0.0.1:1") {
					t.Errorf("err = %v, want the address and no userinfo", err)
				}
				var ue *url.Error
				var oe *net.OpError
				if !errors.As(err, &ue) || !errors.As(err, &oe) {
					t.Errorf("err = %#v, want a *url.Error and a *net.OpError in it", err)
				}
			})
		}
	}
}

// TestBaseURL_UserinfoIsSentAsBasic: what net/http made of the URL's userinfo
// is still sent, for a reverse proxy in front of Arcane, except where the
// request has an Authorization of its own.
func TestBaseURL_UserinfoIsSentAsBasic(t *testing.T) {
	// base64 of "proxy:pa/ss" and "token:"
	const pair, alone = "Basic cHJveHk6cGEvc3M=", "Basic dG9rZW46"
	f := newFake(t)
	f.resource = func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, `{"currentVersion":"v1.0.0"}`) }
	for userinfo, want := range map[string]string{"proxy:pa%2Fss": pair, "token": alone} {
		base := withUserinfo(f.srv.URL, userinfo) + "/api/"
		key := mustClient(t, arcane.Options{BaseURL: base, APIKey: "k"})
		if got := key.BaseURL(); got != f.srv.URL {
			t.Errorf("BaseURL = %q, want %q", got, f.srv.URL)
		}
		doOK(t, key, arcane.Request{Path: "/x"})
		doOK(t, mustClient(t, arcane.Options{BaseURL: base, Username: "u", Password: "p"}), arcane.Request{Path: "/session"})
		if conn, err := key.DialWebSocket(context.Background(), "/ws/x", nil, false); err == nil {
			_ = conn.CloseNow()
		}
		if _, err := arcane.ReadVersion(context.Background(), http.DefaultClient, base, "ua"); err != nil {
			t.Errorf("ReadVersion: %v", err)
		}
		f.mu.Lock()
		got := f.requests
		f.requests = nil
		f.mu.Unlock()
		seen := map[string]bool{}
		for _, r := range got {
			seen[r.Path] = true
			auth := r.Header.Get("Authorization")
			if r.Path == "/api/session" {
				if !strings.HasPrefix(auth, "Bearer ") {
					t.Errorf("%s: Authorization %q, want the session's Bearer", r.Path, auth)
				}
			} else if auth != want {
				t.Errorf("%s: Authorization %q, want %q", r.Path, auth, want)
			}
		}
		for _, path := range []string{"/api/x", "/api/auth/login", "/api/session", "/api/ws/x", "/api/version"} {
			if !seen[path] {
				t.Errorf("%s was not asked", path)
			}
		}
	}
}

// TestBaseURL_Refused_NotQuoted: a base URL that is refused may hold a
// password, so no error quotes it.
func TestBaseURL_Refused_NotQuoted(t *testing.T) {
	for raw, want := range map[string]string{
		"http://u:s3cret%zz@h":  "it is not a URL",
		"ftp://u:s3cret@h":      "must be http or https",
		"http://h/?t=s3cret":    "has no query or fragment",
		"http://u:s3 cret@h":    "it is not a URL",
		"http://h?":             "has no query or fragment",
		"http://u:s3cret@h/#to": "has no query or fragment",
	} {
		_, err := arcane.New(arcane.Options{BaseURL: raw, APIKey: "k"})
		_, verr := arcane.ReadVersion(context.Background(), http.DefaultClient, raw, "")
		for _, e := range []error{err, verr} {
			if e == nil || !strings.Contains(e.Error(), want) || strings.Contains(e.Error(), "cret") {
				t.Errorf("%s: err = %v, want %q and nothing of the URL", raw, e, want)
			}
		}
	}
}

// TestPublicRequest_NoContext: what http.NewRequestWithContext refuses is an
// error, not a panic.
func TestPublicRequest_NoContext(t *testing.T) {
	var none context.Context
	if req, err := arcane.PublicRequest(none, "http://h", "/health", ""); err == nil || req != nil {
		t.Errorf("PublicRequest = %v, %v", req, err)
	}
}
