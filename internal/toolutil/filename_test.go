// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil_test

import (
	"bytes"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// TestBuildRequest_FileNames_RoundTripThroughMultipartReaders: whatever the
// model names a file, the part it becomes is one Go's multipart reader (and
// so Arcane's form parser) accepts as a file, with the name intact or with
// only its unprintable bytes percent-encoded.
func TestBuildRequest_FileNames_RoundTripThroughMultipartReaders(t *testing.T) {
	tests := []struct{ name, in, want string }{
		{"ASCII", "compose.yaml", "compose.yaml"},
		{"accented", "café.tar", "café.tar"},
		{"CJK", "日本語.txt", "日本語.txt"},
		{"emoji", "whale 🐳.yml", "whale 🐳.yml"},
		{"tab kept", "a\tb.txt", "a\tb.txt"},
		{"zero-width space kept", "a\u200bb", "a\u200bb"},
		{"replacement character kept", "a\ufffdb", "a\ufffdb"},
		{"percent kept literal", "100%25.txt", "100%25.txt"},
		{"quote and backslash", `logo "1"\x.bin`, `logo "1"\x.bin`},
		{"backspace (the fuzz finding)", "00000\b", "00000%08"},
		{"NUL", "a\x00b", "a%00b"},
		{"escape", "\x1b[31mred", "%1B[31mred"},
		{"unit separator", "a\x1fb", "a%1Fb"},
		{"DEL", "a\x7fb", "a%7Fb"},
		{"C1 next line", "a\u0085b", "a%C2%85b"},
		{"C1 CSI", "a\u009bb", "a%C2%9Bb"},
		{"C1 APC, the last C1 control", "a\u009fb", "a%C2%9Fb"},
		{"NBSP, after the C1 controls, kept", "a\u00a0b", "a\u00a0b"},
		{"CR LF", "a\r\nb", "a%0D%0Ab"},
		{"not UTF-8", "a\xff\xfeb", "a%FF%FEb"},
		{"truncated UTF-8", "caf\xc3", "caf%C3"},
		{"only controls", "\x01\x02", "%01%02"},
	}
	spec := opSpec(t, "create-project")
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req, err := toolutil.BuildRequest(&toolutil.Deps{EnvironmentID: "0"}, spec, map[string]any{
				"manifest": "{}",
				"files":    []any{map[string]any{"filename": tt.in, "content": "x"}},
			})
			if err != nil {
				t.Fatalf("BuildRequest: %v", err)
			}
			// Part.FileName applies filepath.Base of the platform it runs
			// on: on Windows a backslash ends a directory name, so the
			// reader keeps only what follows it. Arcane runs on Linux.
			want := filepath.Base(tt.want)
			if names := readerFileNames(t, req); len(names) != 1 || names[0] != want {
				t.Fatalf("multipart.Reader file names = %q, want [%q]", names, want)
			}
			if names := formFileNames(t, req); len(names) != 1 || names[0] != want {
				t.Fatalf("ParseMultipartForm file names = %q, want [%q]", names, want)
			}
		})
	}
}

// readerFileNames reads the body part by part with multipart.Reader and
// returns the file names of the "files" parts, checking that no
// Content-Disposition carries a control character.
func readerFileNames(t *testing.T, req arcane.Request) []string {
	t.Helper()
	_, params, err := mime.ParseMediaType(req.ContentType)
	if err != nil {
		t.Fatalf("content type %q: %v", req.ContentType, err)
	}
	r := multipart.NewReader(bytes.NewReader(req.Body), params["boundary"])
	var names []string
	for {
		p, partErr := r.NextPart()
		if errors.Is(partErr, io.EOF) {
			return names
		}
		if partErr != nil {
			t.Fatalf("NextPart: %v", partErr)
		}
		if p.FormName() != "files" {
			continue
		}
		names = append(names, p.FileName())
		if disp := p.Header.Get("Content-Disposition"); strings.ContainsFunc(disp, isControl) {
			t.Errorf("Content-Disposition %q carries a control character", disp)
		}
	}
}

func isControl(c rune) bool { return (c < 0x20 && c != '\t') || (c >= 0x7f && c <= 0x9f) }

// formFileNames parses the body as a Go HTTP server's form parser does (the
// one Arcane's handlers use) and returns the names of the "files" files.
func formFileNames(t *testing.T, req arcane.Request) []string {
	t.Helper()
	hr := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "http://arcane/api", bytes.NewReader(req.Body))
	hr.Header.Set("Content-Type", req.ContentType)
	if err := hr.ParseMultipartForm(1 << 20); err != nil {
		t.Fatalf("ParseMultipartForm: %v", err)
	}
	var names []string
	for _, fh := range hr.MultipartForm.File["files"] {
		names = append(names, fh.Filename)
	}
	return names
}
