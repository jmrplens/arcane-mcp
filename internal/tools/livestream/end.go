// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package livestream

import (
	"errors"
	"fmt"
	"strings"

	"github.com/coder/websocket"

	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// maxFailureOutput bounds the output, in characters, that the error of a
// broken stream repeats.
const maxFailureOutput = 2000

// AgentRefused is the refusal of a stream whose agent can have any reason
// for it (StreamFailure).
const AgentRefused = "refused the stream"

// agentClosed reports an end the manager makes itself: it accepts the
// connection, dials the environment's agent, and closes with 1014 and no
// reason when the agent cannot be reached or answers the dial with an error
// (pkg/ws/proxy.go ProxyHTTP, Arcane v3.4.1). Nothing of the stream came.
func agentClosed(err error) bool {
	closed, ok := errors.AsType[*toolutil.StreamCloseError](err)
	return ok && closed.Code == websocket.StatusBadGateway
}

// StreamFailure describes err, the end of a log or stats stream that did not
// end normally. refusal says what the agent did when it was reached
// (AgentRefused, or that and the stream's usual reason), empty for a stream
// of the manager itself, which has no agent. received is what had arrived.
func StreamFailure(err error, refusal, received string) error {
	if refusal != "" && agentClosed(err) {
		return fmt.Errorf("arcane could not open the stream on this environment and gives no reason: "+
			"its agent could not be reached (environment.test checks it) or %s (%w)", refusal, err)
	}
	return fmt.Errorf("the stream did not end normally: %w%s", err, receivedNote("Received before that", received))
}

// receivedNote is the last part of s, under label, as the end of an error,
// or nothing when s is blank.
func receivedNote(label, s string) string {
	shown := strings.TrimSpace(s)
	if shown == "" {
		return ""
	}
	return ". " + label + ":\n" + lastRunes(shown, maxFailureOutput)
}

// lastRunes is the end of s, at most n runes of it after "...".
func lastRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return "..." + string(r[len(r)-n:])
}
