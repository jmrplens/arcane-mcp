// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package arcane_test

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
)

func TestAPIError_ParsesBodyShapes(t *testing.T) {
	long := strings.Repeat("x", 5000)
	tests := []struct {
		name       string
		status     int
		body       string
		wantTitle  string
		wantDetail string
		wantMsg    string
		wantBody   string
		wantErrs   int
		wantText   string
	}{
		{
			name:      "huma problem with errors",
			status:    422,
			body:      `{"title":"Unprocessable Entity","status":422,"detail":"validation failed","errors":[{"message":"expected string","location":"body.name","value":3},{"message":"required"}]}`,
			wantTitle: "Unprocessable Entity", wantDetail: "validation failed", wantErrs: 2,
			wantText: "arcane: POST /p: 422 Unprocessable Entity: validation failed | body.name: expected string | required",
		},
		{
			name: "title only", status: 403, body: `{"title":"Forbidden"}`,
			wantTitle: "Forbidden", wantText: "arcane: POST /p: 403 Forbidden",
		},
		{
			name: "success false envelope", status: 400, body: `{"success":false,"data":{"message":"project name taken"}}`,
			wantMsg: "project name taken", wantText: "arcane: POST /p: 400 project name taken",
		},
		{
			name: "envelope data error", status: 400, body: `{"success":false,"data":{"error":"bad compose"}}`,
			wantMsg: "bad compose",
		},
		{
			name: "top-level message", status: 409, body: `{"message":"conflict here"}`,
			wantMsg: "conflict here",
		},
		{
			name: "error string", status: 500, body: `{"error":"docker unavailable"}`,
			wantMsg: "docker unavailable", wantText: "arcane: POST /p: 500 docker unavailable",
		},
		{
			name: "error object", status: 500, body: `{"error":{"message":"nested failure","code":7}}`,
			wantMsg: "nested failure",
		},
		{
			name: "error object without message", status: 500, body: `{"error":{"code":7}}`,
			wantBody: `{"error":{"code":7}}`,
		},
		{
			name: "plain text", status: 502, body: "  Bad gateway from proxy\n",
			wantBody: "Bad gateway from proxy", wantText: "arcane: POST /p: 502 Bad gateway from proxy",
		},
		{
			name: "empty body", status: 404, body: "",
			wantText: "arcane: POST /p: 404 Not Found",
		},
		{
			name: "long body truncated", status: 500, body: long,
			wantBody: long[:4096],
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFake(t)
			f.resource = func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tt.status)
				_, _ = io.WriteString(w, tt.body)
			}
			c := mustClient(t, arcane.Options{BaseURL: f.srv.URL, APIKey: "k"})
			err := doErr(c, arcane.Request{Method: http.MethodPost, Path: "/p"})
			var ae *arcane.APIError
			if !errors.As(err, &ae) {
				t.Fatalf("err = %T %v", err, err)
			}
			if ae.Status != tt.status || ae.Title != tt.wantTitle || ae.Detail != tt.wantDetail || ae.Message != tt.wantMsg || ae.Body != tt.wantBody || len(ae.Errors) != tt.wantErrs {
				t.Fatalf("APIError = %+v", ae)
			}
			if tt.wantText != "" && ae.Error() != tt.wantText {
				t.Fatalf("Error() = %q, want %q", ae.Error(), tt.wantText)
			}
		})
	}
}

func TestAPIError_ProblemDetailFields(t *testing.T) {
	f := newFake(t)
	f.resource = func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = io.WriteString(w, `{"title":"Unprocessable Entity","errors":[{"message":"too short","location":"body.name","value":"a"}]}`)
	}
	c := mustClient(t, arcane.Options{BaseURL: f.srv.URL, APIKey: "k"})
	err := doErr(c, arcane.Request{Path: "/p"})
	var ae *arcane.APIError
	if !errors.As(err, &ae) || len(ae.Errors) != 1 {
		t.Fatalf("err = %v", err)
	}
	d := ae.Errors[0]
	if d.Message != "too short" || d.Location != "body.name" || d.Value != "a" {
		t.Fatalf("detail = %+v", d)
	}
}

func TestAPIError_Error_NoBodyFields(t *testing.T) {
	e := &arcane.APIError{Method: "GET", Path: "/x", Status: 418}
	if got := e.Error(); got != "arcane: GET /x: 418 I'm a teapot" {
		t.Fatalf("Error() = %q", got)
	}
}

func TestStatusOf(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want int
	}{
		{"nil", nil, 0},
		{"plain error", errors.New("boom"), 0},
		{"api error", &arcane.APIError{Status: 404}, 404},
		{"wrapped api error", fmt.Errorf("context: %w", &arcane.APIError{Status: 409}), 409},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := arcane.StatusOf(tt.err); got != tt.want {
				t.Fatalf("StatusOf = %d, want %d", got, tt.want)
			}
		})
	}
}
