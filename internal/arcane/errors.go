// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package arcane

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
)

// ProblemDetail is one entry of a Huma validation error.
type ProblemDetail struct {
	Message  string `json:"message"`
	Location string `json:"location,omitempty"`
	Value    any    `json:"value,omitempty"`
}

// APIError is a non-2xx answer from Arcane.
type APIError struct {
	Method string
	Path   string
	Status int
	// Title, Detail and Errors come from application/problem+json.
	Title  string
	Detail string
	Errors []ProblemDetail
	// Message is the human message of the {success:false} envelope some
	// Echo routes return instead of problem+json.
	Message string
	// Body is the raw body (truncated) when it was neither shape.
	Body string
}

func (e *APIError) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "arcane: %s %s: %d", e.Method, e.Path, e.Status)
	switch {
	case e.Title != "" && e.Detail != "":
		fmt.Fprintf(&b, " %s: %s", e.Title, e.Detail)
	case e.Title != "":
		fmt.Fprintf(&b, " %s", e.Title)
	case e.Message != "":
		fmt.Fprintf(&b, " %s", e.Message)
	case e.Body != "":
		fmt.Fprintf(&b, " %s", e.Body)
	default:
		fmt.Fprintf(&b, " %s", http.StatusText(e.Status))
	}
	// " | " separates the entries: the server's own text sends no semicolon
	// (the gateway rule, D47).
	for _, d := range e.Errors {
		b.WriteString(" | ")
		if d.Location != "" {
			b.WriteString(d.Location)
			b.WriteString(": ")
		}
		b.WriteString(d.Message)
	}
	return b.String()
}

// Says reports whether the answer's problem detail or envelope message is
// wording, compared after trimming spaces around them.
func (e *APIError) Says(wording string) bool {
	return strings.TrimSpace(e.Detail) == wording || strings.TrimSpace(e.Message) == wording
}

// saysOneOf reports whether the answer says one of wordings.
func (e *APIError) saysOneOf(wordings []string) bool {
	return slices.ContainsFunc(wordings, e.Says)
}

// StatusOf returns the HTTP status of an *APIError in err's chain, or 0.
func StatusOf(err error) int {
	if ae, ok := errors.AsType[*APIError](err); ok {
		return ae.Status
	}
	return 0
}

const maxErrorBody = 4096

func newAPIError(method, path string, resp *http.Response) *APIError {
	e := &APIError{Method: method, Path: path, Status: resp.StatusCode}
	var raw []byte
	if resp.Body != nil {
		raw, _ = io.ReadAll(io.LimitReader(resp.Body, maxErrorBody))
	}
	var problem struct {
		Title   string          `json:"title"`
		Detail  string          `json:"detail"`
		Errors  []ProblemDetail `json:"errors"`
		Error   any             `json:"error"`
		Message string          `json:"message"`
		Data    struct {
			Message string `json:"message"`
			Error   string `json:"error"`
		} `json:"data"`
	}
	if json.Unmarshal(raw, &problem) == nil {
		e.Title, e.Detail, e.Errors = problem.Title, problem.Detail, problem.Errors
		switch {
		case problem.Message != "":
			e.Message = problem.Message
		case problem.Data.Message != "":
			e.Message = problem.Data.Message
		case problem.Data.Error != "":
			e.Message = problem.Data.Error
		}
		if s, ok := problem.Error.(string); ok && e.Message == "" {
			e.Message = s
		}
		if desc, ok := problem.Error.(map[string]any); ok && e.Message == "" {
			if m, isString := desc["message"].(string); isString {
				e.Message = m
			}
		}
	}
	if e.Title == "" && e.Message == "" {
		e.Body = strings.TrimSpace(string(raw))
	}
	return e
}
