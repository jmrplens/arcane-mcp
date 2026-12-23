// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheck(t *testing.T) {
	tests := []struct {
		name string
		body string
		want []string // substrings, one per expected finding, in order
	}{
		{
			name: "URL after Close",
			body: `srv := httptest.NewServer(nil)
	srv.Close()
	_ = srv.URL`,
			want: []string{"x.go:6: srv.URL used after srv.Close() on line 5"},
		},
		{
			name: "URL copied before Close and used after",
			body: `srv := httptest.NewTLSServer(nil)
	u := srv.URL
	cfg := strings.TrimSpace(u)
	srv.Close()
	_ = cfg`,
			want: []string{"cfg (from srv.URL) used after srv.Close()"},
		},
		{
			name: "deferred Close is fine",
			body: `srv := httptest.NewServer(nil)
	defer srv.Close()
	_ = srv.URL`,
		},
		{
			name: "Close in a cleanup closure is fine",
			body: `srv := httptest.NewUnstartedServer(nil)
	t.Cleanup(func() { srv.Close() })
	_ = srv.URL`,
		},
		{
			name: "URL used only before Close",
			body: `srv := httptest.NewServer(nil)
	_ = srv.URL
	srv.Close()`,
		},
		{
			name: "a helper-built value with a URL counts",
			body: `f := newFake(t)
	_ = f.srv.URL
	f.srv.Close()
	_ = f.srv.URL`,
			want: []string{"f.srv.URL used after f.srv.Close()"},
		},
		{
			name: "a closed value without a URL is not a server",
			body: `r := open()
	r.Close()
	_ = r.Name`,
		},
		{
			name: "what a function built from the URL returns is not the URL",
			body: `srv := httptest.NewServer(nil)
	verify := checker(srv.URL)
	err := verify()
	srv.Close()
	_ = err`,
		},
		{
			name: "a value computed from the URL by a plain call is taken for the URL",
			body: `srv := httptest.NewServer(nil)
	cfg := config(srv.URL)
	srv.Close()
	_ = cfg`,
			want: []string{"cfg (from srv.URL)"},
		},
		{
			name: "a derived function given a variable built from the URL returns the URL",
			body: `srv := httptest.NewServer(nil)
	join := joiner(srv.URL)
	base := srv.URL + "/api"
	got := join(base)
	srv.Close()
	_ = got`,
			want: []string{"got (from srv.URL)"},
		},
		{
			name: "a derived function given the URL itself returns the URL",
			body: `srv := httptest.NewServer(nil)
	join := joiner(srv.URL)
	got := join(srv.URL)
	srv.Close()
	_ = got`,
			want: []string{"got (from srv.URL)"},
		},
		{
			name: "a derived function given only other values does not return the URL",
			body: `srv := httptest.NewServer(nil)
	join := joiner(srv.URL)
	got := join("/api", other.URL)
	srv.Close()
	_ = got`,
		},
		{
			name: "only the first Close of a server counts",
			body: `srv := httptest.NewServer(nil)
	srv.Close()
	srv.Close()
	_ = srv.URL`,
			want: []string{"x.go:7: srv.URL used after srv.Close() on line 5"},
		},
		{
			name: "findings of two servers come in source order",
			body: `a := httptest.NewServer(nil)
	b := httptest.NewServer(nil)
	b.Close()
	a.Close()
	_ = b.URL
	_ = a.URL`,
			want: []string{"x.go:8: b.URL used after b.Close() on line 6", "x.go:9: a.URL used after a.Close() on line 7"},
		},
		{
			// One use at one position, a finding per server: their order is
			// the names', not a map's.
			name: "a value built from several servers names each, in the names' order",
			body: `all := a.URL + b.URL + c.URL + d.URL + e.URL
	e.Close()
	c.Close()
	a.Close()
	d.Close()
	b.Close()
	_ = all`,
			want: []string{
				"all (from a.URL) used after a.Close() on line 7", "all (from b.URL) used after b.Close() on line 9",
				"all (from c.URL) used after c.Close() on line 6", "all (from d.URL) used after d.Close() on line 8",
				"all (from e.URL) used after e.Close() on line 5",
			},
		},
		{
			name: "another server's URL is not the closed one's",
			body: `srv := httptest.NewServer(nil)
	other := httptest.NewServer(nil)
	srv.Close()
	_ = other.URL`,
		},
		{
			name: "a closed helper-built value is judged by its own URL only",
			body: `f := newFake(t)
	f.srv.Close()
	_ = g.srv.URL`,
		},
		{
			name: "every name a multi-value assignment from the URL binds is derived",
			body: `srv := httptest.NewServer(nil)
	u, err := url.Parse(srv.URL)
	srv.Close()
	_, _ = u, err`,
			want: []string{"u (from srv.URL)", "err (from srv.URL)"},
		},
		{
			name: "a URL stored in a field is not followed",
			body: `srv := httptest.NewServer(nil)
	f.base = srv.URL
	var spare, other string
	srv.Close()
	_, _, _ = f.base, spare, other`,
		},
		{
			name: "a value built from the URL and other values is the URL",
			body: `srv := httptest.NewServer(nil)
	base := srv.URL
	a := join(srv.URL, other.URL)
	b := join(srv.URL, base)
	srv.Close()
	_, _ = a, b`,
			want: []string{"a (from srv.URL)", "b (from srv.URL)"},
		},
		{
			name: "a Close in a goroutine is not the function's own",
			body: `srv := httptest.NewServer(nil)
	go srv.Close()
	_ = srv.URL`,
		},
		{
			name: "statements that are not a server's Close",
			body: `srv := httptest.NewServer(nil)
	rec := httptest.NewRecorder()
	fake := t.fakes.NewServer(nil)
	alias := srv
	<-done
	cleanup()
	srv.Start()
	srv.Close(now)
	newServer().Close()
	servers[0].Close()
	servers[0].srv.Close()
	_, _, _ = rec, alias, fake
	_ = srv.URL`,
		},
		{
			name: "var declarations count too",
			body: `var srv = httptest.NewServer(nil)
	var u = srv.URL
	srv.Close()
	_ = u`,
			want: []string{"u (from srv.URL)"},
		},
		{
			name: "one finding per line",
			body: `srv := httptest.NewServer(nil)
	srv.Close()
	_, _ = srv.URL, srv.URL`,
			want: []string{"srv.URL used after"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			src := "package x\n\nfunc f(t T) {\n\t" + tt.body + "\n}\n"
			got, err := check("x.go", []byte(src))
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != len(tt.want) {
				t.Fatalf("findings = %q, want %d", got, len(tt.want))
			}
			for i, w := range tt.want {
				if !strings.Contains(got[i], w) {
					t.Errorf("finding %d = %q, want it to contain %q", i, got[i], w)
				}
			}
		})
	}
}

func TestCheck_ParseError(t *testing.T) {
	if _, err := check("bad.go", []byte("package")); err == nil {
		t.Fatal("no error for a file that does not parse")
	}
}

func TestRun(t *testing.T) {
	write := func(t *testing.T, root, rel, src string) {
		t.Helper()
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	bad := "package x\n\nfunc f() {\n\tsrv := httptest.NewServer(nil)\n\tsrv.Close()\n\t_ = srv.URL\n}\n"

	t.Run("clean", func(t *testing.T) {
		root := t.TempDir()
		write(t, root, "a/ok.go", "package a\n")
		// Skipped directories are not read, even with a finding in them.
		write(t, root, "testdata/bad.go", bad)
		write(t, root, "a/notes.txt", "not go")
		var out, errOut bytes.Buffer
		if code := run(root, &out, &errOut); code != 0 {
			t.Fatalf("code %d, stderr %q", code, errOut.String())
		}
		if !strings.Contains(out.String(), ": 1 Go files") {
			t.Fatalf("stdout %q", out.String())
		}
	})
	t.Run("finding", func(t *testing.T) {
		root := t.TempDir()
		write(t, root, "a/bad_test.go", bad)
		var out, errOut bytes.Buffer
		if code := run(root, &out, &errOut); code != 1 {
			t.Fatalf("code %d", code)
		}
		if !strings.Contains(errOut.String(), "a/bad_test.go:6: srv.URL used after srv.Close() on line 5") || !strings.Contains(errOut.String(), "1 use(s)") {
			t.Fatalf("stderr %q", errOut.String())
		}
	})
	t.Run("parse error", func(t *testing.T) {
		root := t.TempDir()
		write(t, root, "a/broken.go", "package")
		var out, errOut bytes.Buffer
		if code := run(root, &out, &errOut); code != 1 || !strings.Contains(errOut.String(), "audit_closed_servers:") {
			t.Fatalf("code %d, stderr %q", code, errOut.String())
		}
	})
	t.Run("missing root", func(t *testing.T) {
		var out, errOut bytes.Buffer
		if code := run(filepath.Join(t.TempDir(), "nope"), &out, &errOut); code != 1 {
			t.Fatalf("code %d", code)
		}
	})
}
