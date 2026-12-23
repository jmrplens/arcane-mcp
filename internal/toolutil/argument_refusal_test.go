// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil_test

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

const wrongPasswordHint = "Arcane refused the currentPassword passed. ARCANE_API_KEY is not at fault."

// changePasswordSpec declares the refusal the way auth.change_password does.
func changePasswordSpec(t *testing.T) *toolutil.ActionSpec {
	t.Helper()
	s := opSpec(t, "list-containers")
	s.ArgumentRefusals = []toolutil.ArgumentRefusal{{Detail: "Current password is incorrect", Hint: wrongPasswordHint}}
	return s
}

// A 401 whose wording is a declared refusal gets that refusal's hint
// instead of the credential hint; any other 401 of the same route, and the
// same wording under another status, keep what they had.
func TestDescribeError_ArgumentRefusal(t *testing.T) {
	spec := changePasswordSpec(t)
	tests := []struct {
		name    string
		err     *arcane.APIError
		want    string
		notWant string
	}{
		{"the refusal, as a problem detail", &arcane.APIError{Status: http.StatusUnauthorized, Title: "Unauthorized", Detail: "Current password is incorrect"}, "\nHint: " + wrongPasswordHint, "Check ARCANE_API_KEY"},
		{"the refusal with spaces around it", &arcane.APIError{Status: http.StatusUnauthorized, Detail: " Current password is incorrect\n"}, wrongPasswordHint, "Check ARCANE_API_KEY"},
		{"the refusal, as an envelope message", &arcane.APIError{Status: http.StatusUnauthorized, Message: "Current password is incorrect"}, wrongPasswordHint, "Check ARCANE_API_KEY"},
		{"a refused key on the same route", &arcane.APIError{Status: http.StatusUnauthorized, Title: "Unauthorized", Detail: "Invalid or expired API key"}, "Check ARCANE_API_KEY", wrongPasswordHint},
		{"a bare 401", &arcane.APIError{Status: http.StatusUnauthorized}, "Check ARCANE_API_KEY", wrongPasswordHint},
		{"a look-alike in other words", &arcane.APIError{Status: http.StatusUnauthorized, Detail: "Current password is incorrect or the session expired"}, "Check ARCANE_API_KEY", wrongPasswordHint},
		{"another letter case is not Arcane's wording", &arcane.APIError{Status: http.StatusUnauthorized, Detail: "current password is incorrect"}, "Check ARCANE_API_KEY", wrongPasswordHint},
		{"the same words under 403", &arcane.APIError{Status: http.StatusForbidden, Detail: "Current password is incorrect"}, "", wrongPasswordHint},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := toolutil.DescribeError(spec, tt.err, nil)
			if !strings.Contains(got, tt.want) || strings.Contains(got, tt.notWant) {
				t.Fatalf("DescribeError = %q, want %q and not %q", got, tt.want, tt.notWant)
			}
		})
	}
	// The hint replaces the one for the credential source too.
	got := toolutil.DescribeErrorWith(spec, &arcane.APIError{Status: http.StatusUnauthorized, Detail: "Current password is incorrect"}, toolutil.ErrorHints{Credential: toolutil.CredentialClientHeader})
	if !strings.Contains(got, wrongPasswordHint) || strings.Contains(got, "X-Arcane-API-Key") {
		t.Fatalf("DescribeErrorWith a client key = %q", got)
	}
	// A route without refusals keeps the credential hint for those words.
	if plain := toolutil.DescribeError(opSpec(t, "list-containers"), &arcane.APIError{Status: http.StatusUnauthorized, Detail: "Current password is incorrect"}, nil); !strings.Contains(plain, "Check ARCANE_API_KEY") {
		t.Fatalf("DescribeError without refusals = %q", plain)
	}
}

// The refusal reaches the tool result through Dispatch.
func TestDispatch_ArgumentRefusal(t *testing.T) {
	spec := changePasswordSpec(t)
	spec.Handler = func(context.Context, *toolutil.Deps, *toolutil.ActionSpec, map[string]any) (*toolutil.Result, error) {
		return nil, &arcane.APIError{Method: "PUT", Path: "/api/auth/password", Status: http.StatusUnauthorized, Title: "Unauthorized", Detail: "Current password is incorrect"}
	}
	res := toolutil.Dispatch(context.Background(), &toolutil.Deps{}, toolutil.Policy{}, toolutil.Call{Spec: spec, Args: map[string]any{}})
	if text := resultText(t, res); !res.IsError || !strings.Contains(text, "401 Unauthorized: Current password is incorrect") || !strings.Contains(text, wrongPasswordHint) || strings.Contains(text, "Check ARCANE_API_KEY") {
		t.Fatalf("result = %q", text)
	}
}

// A refusal needs Arcane's wording and a hint that can be served (D47).
func TestArgumentRefusals_Validate(t *testing.T) {
	for _, tt := range []struct {
		name string
		r    toolutil.ArgumentRefusal
		want string
	}{
		{"valid", toolutil.ArgumentRefusal{Detail: "Current password is incorrect", Hint: wrongPasswordHint}, ""},
		{"no detail", toolutil.ArgumentRefusal{Hint: wrongPasswordHint}, `ArgumentRefusals Detail "" must be Arcane's wording`},
		{"detail with spaces", toolutil.ArgumentRefusal{Detail: " Current password is incorrect", Hint: wrongPasswordHint}, `ArgumentRefusals Detail " Current password is incorrect" must be`},
		{"no hint", toolutil.ArgumentRefusal{Detail: "x"}, `ArgumentRefusals Hint for "x" is empty`},
		{"hint with a semicolon", toolutil.ArgumentRefusal{Detail: "x", Hint: "a; b"}, `ArgumentRefusals Hint for "x" holds ';'`},
		{"hint not ASCII", toolutil.ArgumentRefusal{Detail: "x", Hint: "café"}, `ArgumentRefusals Hint for "x" holds 'é'`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var runs atomic.Int32
			spec := settingsLikeSpec(&runs, tokenPassed)
			spec.ArgumentRefusals = []toolutil.ArgumentRefusal{tt.r}
			err := spec.Validate()
			switch {
			case tt.want == "" && err != nil:
				t.Fatalf("Validate: %v", err)
			case tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)):
				t.Fatalf("Validate = %v, want %q", err, tt.want)
			}
		})
	}
}

// The request carries the refusals' wording, so the client answers such a
// 401 without renewing a session and replaying; a route without refusals
// carries none.
func TestBuildRequest_FinalUnauthorized(t *testing.T) {
	spec := changePasswordSpec(t)
	spec.ArgumentRefusals = append(spec.ArgumentRefusals, toolutil.ArgumentRefusal{Detail: "Other refusal", Hint: "h"})
	req, err := toolutil.BuildRequest(&toolutil.Deps{EnvironmentID: "0"}, spec, map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(req.FinalUnauthorized, []string{"Current password is incorrect", "Other refusal"}) {
		t.Fatalf("FinalUnauthorized = %q", req.FinalUnauthorized)
	}
	plain, err := toolutil.BuildRequest(&toolutil.Deps{EnvironmentID: "0"}, opSpec(t, "list-containers"), map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	if plain.FinalUnauthorized != nil {
		t.Fatalf("FinalUnauthorized without refusals = %q", plain.FinalUnauthorized)
	}
}

// An overlay appends its refusals to the action's.
func TestOverlay_ArgumentRefusals(t *testing.T) {
	r := toolutil.ArgumentRefusal{Detail: "Current password is incorrect", Hint: wrongPasswordHint}
	out, err := toolutil.Overlay{"a.x": {ArgumentRefusals: []toolutil.ArgumentRefusal{r}}}.Apply([]toolutil.ActionSpec{{ID: "a.x", ArgumentRefusals: []toolutil.ArgumentRefusal{{Detail: "d", Hint: "h"}}}})
	if err != nil {
		t.Fatal(err)
	}
	if got := out[0].ArgumentRefusals; len(got) != 2 || got[1] != r {
		t.Fatalf("ArgumentRefusals = %v", got)
	}
}
