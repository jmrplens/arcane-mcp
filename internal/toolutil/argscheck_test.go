// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil_test

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// refusePodX is an ArgsCheck that refuses the pod x.
func refusePodX(args map[string]any) error {
	if args["podId"] == "x" {
		return errors.New("pod x is not for you")
	}
	return nil
}

// A call ArgsCheck refuses never runs, whether it came confirmed, without
// confirm (no question is asked and no refusal offers confirm: true) or in
// safe mode (no preview), and any other call goes on as usual.
func TestArgsCheck_RefusesBeforeConfirmation(t *testing.T) {
	const refusal = "invalid params for podman_pod.lifecycle: pod x is not for you."
	for _, tt := range []struct {
		name    string
		policy  toolutil.Policy
		confirm bool
	}{
		{"confirmed", toolutil.Policy{}, true},
		{"not confirmed", toolutil.Policy{}, false},
		{"safe mode", toolutil.Policy{SafeMode: true}, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var runs atomic.Int32
			spec := lifecycleSpec(&runs)
			spec.ArgsCheck = refusePodX
			res := toolutil.Dispatch(context.Background(), &toolutil.Deps{}, tt.policy, toolutil.Call{
				Spec: spec, Args: map[string]any{"podId": "x", "action": "kill"}, Confirm: tt.confirm,
			})
			if got := resultText(t, res); !res.IsError || !strings.HasSuffix(got, refusal) || strings.Contains(got, "confirm: true") {
				t.Errorf("answer = %q (error %v), want the refusal", got, res.IsError)
			}
			if runs.Load() != 0 {
				t.Error("the action ran")
			}
		})
	}
	var runs, asked atomic.Int32
	var message atomic.Value
	spec := lifecycleSpec(&runs)
	spec.ArgsCheck = refusePodX
	client := elicitClient{protocol: protocolLegacy, handler: answering("accept", &asked, &message)}
	callThroughSession(t, spec, toolutil.Policy{}, client, map[string]any{"podId": "x", "action": "kill"}, false)
	if asked.Load() != 0 || runs.Load() != 0 {
		t.Errorf("a refused call asked %d times and ran %d times", asked.Load(), runs.Load())
	}
	res := toolutil.Dispatch(context.Background(), &toolutil.Deps{}, toolutil.Policy{}, toolutil.Call{
		Spec: spec, Args: map[string]any{"podId": "p", "action": "kill"}, Confirm: true,
	})
	if res.IsError || runs.Load() != 1 {
		t.Errorf("a call the check accepts: ran %d times, %q", runs.Load(), resultText(t, res))
	}
}

func TestOverlay_ArgsCheck(t *testing.T) {
	var runs atomic.Int32
	specs := []toolutil.ActionSpec{*lifecycleSpec(&runs)}
	id := specs[0].ID
	out := toolutil.Overlay{id: {ArgsCheck: refusePodX}}.MustApply(specs)
	if out[0].ArgsCheck == nil || specs[0].ArgsCheck != nil {
		t.Fatal("ArgsCheck not applied to a copy")
	}
	if again := (toolutil.Overlay{id: {Usage: "u"}}).MustApply(out); again[0].ArgsCheck == nil {
		t.Fatal("a refinement without an ArgsCheck removed it")
	}
}
