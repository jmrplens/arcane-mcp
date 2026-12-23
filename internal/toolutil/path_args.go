// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"errors"
	"fmt"
	"strings"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/openapi"
)

// RejectDotSegmentArg returns an error wrapping arcane.ErrDotSegment, naming
// param, when value has a "." or ".." component: split on "/" and "\", as
// written or once "%2e", "%2f" and "%5c" are undone (arcane.HasDotSegment).
//
// url.PathEscape leaves "." and ".." as they are, so such a value would
// reach the path as a dot segment, and one that names a resource of another
// route once a proxy resolves it (D51). A value with a dot inside a
// component (an image reference such as "library/nginx:1.27", "sha256:...",
// "v1.2", "..a", "a..b") is not affected. The value is refused, not
// rewritten, and the message does not repeat it.
func RejectDotSegmentArg(param, value string) error {
	if seg, found := arcane.HasDotSegment(value); found {
		return fmt.Errorf(`parameter %q has the segment %s (%w). A path argument names one resource, so no part of it between "/" or "\" may be "." or "..", written plainly or percent-encoded`, param, seg, arcane.ErrDotSegment)
	}
	return nil
}

// ErrEnvironmentList is the refusal of an environment ID that lists
// several environments.
var ErrEnvironmentList = errors.New("environmentId names one environment, and a comma lists several")

// EnvironmentIDError refuses an environment ID with a comma (D59).
// Arcane v3.2.0 reads a comma-separated {id} in an
// environment path as a list, and its multi-environment POSTs (prune,
// updater runs, image checks, job schedules, vulnerability ignores, the
// upgrade job) then act on every environment of it, so one confirmation of
// one call would act on environments it never named. Each action names
// one environment: the only list is system.upgrade_job_start's own
// environmentIds input.
func EnvironmentIDError(id string) error {
	if strings.Contains(id, ",") {
		return fmt.Errorf("%w. Arcane would act on every environment of such a list after one confirmation, so this server refuses it: call the action once per environment", ErrEnvironmentList)
	}
	return nil
}

// EnvironmentArgError is EnvironmentIDError for the environmentId argument
// of a call, when it has one.
func EnvironmentArgError(args map[string]any) error {
	if id, ok := args[openapi.EnvironmentProperty].(string); ok {
		return EnvironmentIDError(id)
	}
	return nil
}

// PathArgsError checks every path argument of spec's operation in args with
// RejectDotSegmentArg and returns the first refusal. Dispatch calls it with
// the argument validation, so such a call is refused as invalid arguments
// before a confirmation question or a safe-mode preview. A default the
// executor supplies (the environment) is checked when the request is built.
func (s *ActionSpec) PathArgsError(args map[string]any) error {
	if s.Operation == nil {
		return nil
	}
	for _, b := range s.Operation.Bindings {
		if b.In != openapi.InPath {
			continue
		}
		// A null argument is spelled "null", which has no dot segment.
		v, ok := args[b.Property]
		if !ok {
			continue
		}
		if err := RejectDotSegmentArg(b.Property, scalarString(v)); err != nil {
			return err
		}
	}
	return nil
}
