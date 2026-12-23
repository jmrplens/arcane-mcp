// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package arcane

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestParseVersion(t *testing.T) {
	tests := []struct {
		in                  string
		known               bool
		major, minor, patch int
		pre, str, mm        string
	}{
		{in: "v2.17.0", known: true, major: 2, minor: 17, str: "v2.17.0", mm: "v2.17"},
		{in: "2.16.1", known: true, major: 2, minor: 16, patch: 1, str: "2.16.1", mm: "v2.16"},
		{in: " v2.16.1\n", known: true, major: 2, minor: 16, patch: 1, str: "v2.16.1", mm: "v2.16"},
		{in: "V3.0", known: true, major: 3, str: "V3.0", mm: "v3.0"},
		{in: "v2.4.0-next.1", known: true, major: 2, minor: 4, pre: "next.1", str: "v2.4.0-next.1", mm: "v2.4"},
		{in: "v2.17.0+954c988", known: true, major: 2, minor: 17, str: "v2.17.0+954c988", mm: "v2.17"},
		{in: "v2.17.0-rc.1+meta", known: true, major: 2, minor: 17, pre: "rc.1", str: "v2.17.0-rc.1+meta", mm: "v2.17"},
		{in: "next", str: "next"},
		{in: "954c98827384a60b613eacdc2cce1fc80c38ff96", str: "954c98827384a60b613eacdc2cce1fc80c38ff96"},
		{in: "1234567", str: "1234567"},
		{in: "", str: ""},
		{in: "v0.0.0", str: "v0.0.0"},
		{in: "v2", str: "v2"},
		{in: "v2.17.0.1", str: "v2.17.0.1"},
		{in: "v2.x.0", str: "v2.x.0"},
		{in: "v2.-1.0", str: "v2.-1.0"},
		{in: "v2.+1.0", str: "v2.+1.0"},
		{in: "v2..0", str: "v2..0"},
		{in: "v2.17.0-", str: "v2.17.0-"},
		{in: "v99999999999999999999.1.0", str: "v99999999999999999999.1.0"},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			v := ParseVersion(tt.in)
			if v.Known() != tt.known || v.Major != tt.major || v.Minor != tt.minor || v.Patch != tt.patch || v.Pre != tt.pre {
				t.Fatalf("ParseVersion(%q) = %+v", tt.in, v)
			}
			if v.String() != tt.str || v.MajorMinor() != tt.mm {
				t.Fatalf("String %q MajorMinor %q", v.String(), v.MajorMinor())
			}
		})
	}
}

func TestVersion_AtLeast(t *testing.T) {
	tests := []struct {
		v                   string
		major, minor, patch int
		want                bool
	}{
		{"v2.17.0", 2, 17, 0, true},
		{"v2.17.0", 2, 16, 9, true},
		{"v2.17.0", 1, 99, 99, true},
		{"v2.17.0", 2, 17, 1, false},
		{"v2.17.0", 2, 18, 0, false},
		{"v2.17.0", 3, 0, 0, false},
		{"v2.17.3", 2, 17, 2, true},
		{"v2.17.0-next.1", 2, 17, 0, false},
		{"v2.17.0-next.1", 2, 16, 9, true},
		{"next", 0, 0, 0, false},
		{"", 0, 0, 0, false},
		{"v0.0.0", 0, 0, 0, false},
	}
	for _, tt := range tests {
		if got := ParseVersion(tt.v).AtLeast(tt.major, tt.minor, tt.patch); got != tt.want {
			t.Errorf("%s AtLeast(%d, %d, %d) = %v", tt.v, tt.major, tt.minor, tt.patch, got)
		}
	}
	if (Version{}).AtLeast(0, 0, 0) {
		t.Error("the zero Version is at least 0.0.0")
	}
}

func TestVersion_SameMinor(t *testing.T) {
	tests := []struct {
		a, b string
		want bool
	}{
		{"v2.16.1", "v2.16.0", true},
		{"v2.16.1", "2.16.9-next.1", true},
		{"v2.16.1", "v2.17.0", false},
		{"v2.16.1", "v3.16.1", false},
		{"v2.16.1", "next", false},
		{"next", "next", false},
		{"", "v2.16.1", false},
		// An unknown version reads as 0.0, so only its knownness keeps it
		// apart from a known v0.0.x.
		{"next", "v0.0.1", false},
		{"v0.0.1", "next", false},
		{"v0.0.1", "v0.0.2", true},
	}
	for _, tt := range tests {
		if got := ParseVersion(tt.a).SameMinor(ParseVersion(tt.b)); got != tt.want {
			t.Errorf("%q SameMinor %q = %v", tt.a, tt.b, got)
		}
	}
}

func TestReadVersion(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		body    string
		want    string
		known   bool
		wantErr string
	}{
		{name: "release", status: http.StatusOK, body: `{"currentVersion":"v2.17.0","updateAvailable":false}`, want: "v2.17.0", known: true},
		{name: "dev build", status: http.StatusOK, body: `{"currentVersion":"next","updateAvailable":false}`, want: "next"},
		{name: "no currentVersion", status: http.StatusOK, body: `{"updateAvailable":false}`, wantErr: "no currentVersion"},
		{name: "not JSON", status: http.StatusOK, body: `<html>`, wantErr: "arcane version:"},
		{name: "not found", status: http.StatusNotFound, body: `{}`, wantErr: "answered 404"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := versionServer(t, tt.status, tt.body)
			// A trailing /api and slash are accepted, as in ARCANE_URL.
			v, err := ReadVersion(t.Context(), srv.Client(), srv.URL+"/api/", "ua/1")
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want %q", err, tt.wantErr)
				}
				if v.Known() || v.String() != "" {
					t.Fatalf("a failed read returned %+v", v)
				}
				return
			}
			if err != nil || v.String() != tt.want || v.Known() != tt.known {
				t.Fatalf("ReadVersion = %+v, %v", v, err)
			}
		})
	}
}

// versionServer is an Arcane that answers GET /api/version with status and
// body, failing t on any other request or on a credential.
func versionServer(t *testing.T, status int, body string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/version" || r.Method != http.MethodGet {
			t.Errorf("asked %s %s", r.Method, r.URL.Path)
		}
		if r.Header.Get("X-API-Key") != "" || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
			t.Error("a credential was sent to the public version route")
		}
		if r.Header.Get("User-Agent") != "ua/1" {
			t.Errorf("User-Agent %q", r.Header.Get("User-Agent"))
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestReadVersion_TransportFailures(t *testing.T) {
	if _, err := ReadVersion(t.Context(), http.DefaultClient, "http://bad host", ""); err == nil {
		t.Error("a URL that cannot be built read a version")
	}
	if _, err := ReadVersion(t.Context(), http.DefaultClient, "http://127.0.0.1:1", ""); err == nil {
		t.Error("an unreachable Arcane read a version")
	}
	ctx, cancel := context.WithCancel(t.Context())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"currentVersion":`)
		if fl, ok := w.(http.Flusher); ok {
			fl.Flush()
		}
		cancel()
		<-req.Context().Done()
	}))
	defer srv.Close()
	if _, err := ReadVersion(ctx, srv.Client(), srv.URL, ""); err == nil {
		t.Error("a body cut short read a version")
	}
	// The cancelled body above fails either in Do or in the read, as the
	// scheduler decides: a body that fails to read, every time.
	broken := &http.Client{Transport: versionTransport(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(failingReader{})}, nil
	})}
	if _, err := ReadVersion(t.Context(), broken, "http://arcane", ""); err == nil || !strings.Contains(err.Error(), "read failed") {
		t.Errorf("a body that fails to read: err = %v", err)
	}
}

// versionTransport is an http.RoundTripper made of a function.
type versionTransport func(*http.Request) (*http.Response, error)

func (f versionTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// failingReader fails every read.
type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, errReadFailed }

var errReadFailed = errors.New("read failed")
