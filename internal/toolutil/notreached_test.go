// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil_test

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"syscall"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
	"github.com/jmrplens/arcane-mcp/v3/internal/wiring"
)

// Fragments of each hint about a request that never reached Arcane.
const (
	hintDial  = "the server could not connect to Arcane, so the request never reached it. Check that ARCANE_URL has the scheme, host and port"
	hintName  = "the host name of ARCANE_URL does not resolve from where this server runs"
	hintProxy = "could not connect to the HTTP proxy it was told to use (HTTPS_PROXY or HTTP_PROXY)"
	hintCert  = "Arcane's TLS certificate was not accepted"
	hintPlain = "ARCANE_URL is https, but Arcane answers plain HTTP on that port"
)

// failingDialDeps is a Deps whose client's every connection fails with err,
// sent through an HTTP proxy when proxy is not empty.
func failingDialDeps(t *testing.T, err error, proxy string) *toolutil.Deps {
	t.Helper()
	tr := &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) { return nil, err }}
	if proxy != "" {
		u, perr := url.Parse(proxy)
		if perr != nil {
			t.Fatal(perr)
		}
		tr.Proxy = http.ProxyURL(u)
	}
	c, cerr := arcane.New(arcane.Options{BaseURL: "http://arcane.lan:3552", APIKey: "k", HTTPClient: &http.Client{Transport: tr}})
	if cerr != nil {
		t.Fatal(cerr)
	}
	return &toolutil.Deps{Client: c, EnvironmentID: "0"}
}

// dispatchText runs get-container through Dispatch and returns its error
// text.
func dispatchText(t *testing.T, deps *toolutil.Deps) string {
	t.Helper()
	res := toolutil.Dispatch(context.Background(), deps, toolutil.Policy{}, toolutil.Call{
		Spec: opSpec(t, "get-container"), Args: map[string]any{"containerId": "x"},
		ListActionFor: func(d string) string { return d + ".list" },
	})
	text := resultText(t, res)
	if !res.IsError {
		t.Fatalf("not an error: %q", text)
	}
	return text
}

// TestDispatch_ArcaneNotReached_Hints: a request that never reached Arcane
// (refused, unresolved, through a proxy that cannot be reached, a refused
// certificate, plain HTTP on an https URL) fails with the client's own
// error and a hint that names ARCANE_URL and the troubleshooting section,
// errors made by net/http itself where a test can provoke them.
func TestDispatch_ArcaneNotReached_Hints(t *testing.T) {
	refused := &net.OpError{Op: "dial", Net: "tcp", Err: os.NewSyscallError("connect", syscall.ECONNREFUSED)}
	noHost := &net.OpError{Op: "dial", Net: "tcp", Err: &net.DNSError{Err: "no such host", Name: "arcane.lan", IsNotFound: true}}
	section := wiring.WebsiteURL + "operations/troubleshooting/#arcane-cannot-be-reached"

	tlsSrv := httptest.NewTLSServer(http.NotFoundHandler())
	t.Cleanup(tlsSrv.Close)
	untrusted, err := arcane.New(arcane.Options{BaseURL: tlsSrv.URL, APIKey: "k"})
	if err != nil {
		t.Fatal(err)
	}
	plainSrv := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(plainSrv.Close)
	mismatched, err := arcane.New(arcane.Options{BaseURL: strings.Replace(plainSrv.URL, "http://", "https://", 1), APIKey: "k"})
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name string
		deps *toolutil.Deps
		want []string
	}{
		{"connection refused", failingDialDeps(t, refused, ""), []string{"connection refused", hintDial, section}},
		{"no such host", failingDialDeps(t, noHost, ""), []string{"no such host", hintName, section}},
		{"proxy unreachable", failingDialDeps(t, refused, "http://proxy.lan:3128"), []string{"proxyconnect", hintProxy, section}},
		{"proxy name unresolved", failingDialDeps(t, noHost, "http://proxy.lan:3128"), []string{"proxyconnect", hintProxy}},
		{"untrusted certificate", &toolutil.Deps{Client: untrusted, EnvironmentID: "0"}, []string{"x509", hintCert, wiring.WebsiteURL + "operations/troubleshooting/#certificate-errors"}},
		{"plain HTTP on an https URL", &toolutil.Deps{Client: mismatched, EnvironmentID: "0"}, []string{"server gave HTTP response to HTTPS client", hintPlain, section}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			text := dispatchText(t, tt.deps)
			if !strings.HasPrefix(text, "test.get_container failed: arcane: GET /agents/0/containers/x: ") {
				t.Errorf("text %q does not start with the action's failure", text)
			}
			for _, w := range tt.want {
				if !strings.Contains(text, w) {
					t.Errorf("text %q missing %q", text, w)
				}
			}
			if strings.Count(text, "\nHint: ") != 1 {
				t.Errorf("text %q has not exactly one hint", text)
			}
			// Served text (D47): the hint is printable ASCII without ";".
			_, hint, _ := strings.Cut(text, "\nHint: ")
			for _, r := range hint {
				if r < 0x20 || r > 0x7e || r == ';' {
					t.Errorf("hint %q has %q", hint, r)
				}
			}
		})
	}
}

// TestDescribeErrorWith_ArcaneNotReached_NamesTheClientsURL: in HTTP
// endpoint mode the URL is the client's own, so the hint names it, never
// ARCANE_URL, which the operator has not set.
func TestDescribeErrorWith_ArcaneNotReached_NamesTheClientsURL(t *testing.T) {
	spec := &toolutil.ActionSpec{ID: "container.get"}
	for name, err := range map[string]error{
		"dial":  &url.Error{Op: "Get", URL: "http://x", Err: &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}},
		"name":  &url.Error{Op: "Get", URL: "http://x", Err: &net.DNSError{Err: "no such host", Name: "x"}},
		"plain": &url.Error{Op: "Get", URL: "https://x", Err: http.ErrSchemeMismatch},
	} {
		t.Run(name, func(t *testing.T) {
			text := toolutil.DescribeErrorWith(spec, err, toolutil.ErrorHints{Credential: toolutil.CredentialClientEndpoint})
			if !strings.Contains(text, "the Arcane URL this client sent (X-Arcane-URL)") || strings.Contains(text, "ARCANE_URL") {
				t.Errorf("text = %q", text)
			}
		})
	}
}

// TestDescribeErrorWith_ArcaneNotReached_OnlyByType: what may have reached
// Arcane, a cancelled call, Arcane's own answer quoting a dial error, and an
// error that only reads like one get no such hint.
func TestDescribeErrorWith_ArcaneNotReached_OnlyByType(t *testing.T) {
	spec := &toolutil.ActionSpec{ID: "container.get"}
	for name, err := range map[string]error{
		"cancelled during the dial": &url.Error{Op: "Get", URL: "http://x", Err: &net.OpError{Op: "dial", Net: "tcp", Err: context.Canceled}},
		"read after connecting":     &url.Error{Op: "Get", URL: "http://x", Err: &net.OpError{Op: "read", Net: "tcp", Err: syscall.ECONNRESET}},
		"only the words":            errors.New(`Get "http://x": dial tcp 127.0.0.1:1: connect: connection refused`),
		"Arcane's own answer":       &arcane.APIError{Status: http.StatusInternalServerError, Detail: "dial tcp 10.0.0.9:2375: connect: connection refused"},
		"a timeout awaiting Arcane": fmt.Errorf("arcane: GET /x: %w", &url.Error{Op: "Get", URL: "http://x", Err: context.DeadlineExceeded}),
	} {
		t.Run(name, func(t *testing.T) {
			if text := toolutil.DescribeErrorWith(spec, err, toolutil.ErrorHints{}); strings.Contains(text, troubleshootingPage) {
				t.Errorf("text = %q", text)
			}
		})
	}
	t.Run("a connection closed after the request", func(t *testing.T) {
		// Arcane read the request and closed the connection without an
		// answer: the request reached it, so nothing says it did not.
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			conn, _, err := http.NewResponseController(w).Hijack()
			if err != nil {
				t.Error(err)
				return
			}
			_ = conn.Close()
		}))
		t.Cleanup(srv.Close)
		c, err := arcane.New(arcane.Options{BaseURL: srv.URL, APIKey: "k"})
		if err != nil {
			t.Fatal(err)
		}
		if text := dispatchText(t, &toolutil.Deps{Client: c, EnvironmentID: "0"}); strings.Contains(text, troubleshootingPage) {
			t.Errorf("text = %q", text)
		}
	})
}

// troubleshootingPage is the page every such hint links to. That the
// sections exist is test/sitelinks' TestServedDocLinks_Exist (gobco runs this
// package's tests in a copy of the package alone, without the site).
const troubleshootingPage = "operations/troubleshooting/"

// The error of a request that got no answer names Arcane's URL whole: its
// port and an image digest in the path are no login.
func TestDescribeError_NotReached_KeepsArcanesURL(t *testing.T) {
	err := errors.New(`Get "http://arcane.lan:3552/api/images/nginx@sha256:ab": refused`)
	if got := toolutil.DescribeErrorWith(opSpec(t, "get-image"), err, toolutil.ErrorHints{}); !strings.Contains(got, err.Error()) {
		t.Errorf("text %q lacks %q", got, err)
	}
}
