// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package livestream

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/coder/websocket"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// AttachInput is the input of container.attach.
type AttachInput struct {
	EnvironmentID string `json:"environmentId,omitempty" jsonschema:"Environment ID. Optional: defaults to the configured environment."`
	ContainerID   string `json:"containerId" jsonschema:"Container ID or name."`
	Input         string `json:"input,omitempty" jsonschema:"Text sent once to the standard input of the container's main process, exactly as given: end it with a newline when the process reads lines. Refused when the container was created without an open stdin. Left out, the call sends nothing and only watches, but on a container created with stdinOnce even that closes the stdin of its process when the call ends."`
	Seconds       int    `json:"seconds,omitempty" jsonschema:"How long to watch the output, in seconds. Defaults to 10, capped at 120."`
}

const (
	// defaultAttachSeconds is container.attach's window: long enough for a
	// console to answer a line of input.
	defaultAttachSeconds = 10
	// maxAttachInput bounds the input of one call, in bytes. Arcane reads
	// messages of up to 1 MiB (api/ws/exec.go): this is a line for a
	// console, not a way to load a file.
	maxAttachInput = 64 << 10
)

// AttachSchema is the input schema of container.attach.
func AttachSchema() map[string]any {
	s := toolutil.SchemaFor[AttachInput]()
	p, _ := toolutil.SchemaProperties(s)["input"].(map[string]any)
	p["maxLength"] = maxAttachInput
	return s
}

// AttachHandler joins the main process of a running container for a bounded
// window (docker attach): it sends input once, when there is one, and
// returns what the process printed meanwhile. attachPath is the WebSocket's
// path and inspectPath the container's, both with {env} and {res}.
//
// Arcane discards the input of a container without an open stdin and says
// nothing (container/service.go AttachContainer), so the handler reads the
// container first and refuses that call. Container output arrives as binary
// messages. A session Arcane could not open arrives as one text message
// with the reason, before the close (api/ws/exec.go), and one that broke
// only as a close status: see attachFailure.
func AttachHandler(attachPath, inspectPath string) toolutil.Handler {
	return func(ctx context.Context, deps *toolutil.Deps, _ *toolutil.ActionSpec, args map[string]any) (*toolutil.Result, error) {
		in, err := toolutil.DecodeArgs[AttachInput](args)
		if err != nil {
			return nil, err
		}
		if len(in.Input) > maxAttachInput {
			return nil, fmt.Errorf("input is %d bytes, more than the %d one call sends", len(in.Input), maxAttachInput)
		}
		env, err := deps.Environment(in.EnvironmentID)
		if err != nil {
			return nil, err
		}
		if in.Input != "" {
			if stdinErr := requireOpenStdin(ctx, deps, expand(inspectPath, env, in.ContainerID)); stdinErr != nil {
				return nil, stdinErr
			}
		}
		conn, err := deps.Client.DialWebSocket(ctx, expand(attachPath, env, in.ContainerID), url.Values{}, false)
		if err != nil {
			return nil, err
		}
		return runAttached(ctx, conn, in, maxBytes(deps))
	}
}

// runAttached is one attached session over conn: it sends the input, when
// there is one, and collects up to limit bytes of output for the window.
func runAttached(ctx context.Context, conn *websocket.Conn, in AttachInput, limit int64) (*toolutil.Result, error) {
	var sendErr error
	if in.Input != "" {
		// A binary message: Arcane reads a text one that looks like
		// {"type":"resize"} as a terminal resize. A failure is reported
		// after the read, which may carry Arcane's own reason.
		sendErr = conn.Write(ctx, websocket.MessageBinary, []byte(in.Input))
	}
	msgs, reason, err := toolutil.CollectWS(ctx, conn, toolutil.CollectOptions{
		Window:   attachWindow(in.Seconds),
		MaxBytes: limit,
		Unit:     "output chunk",
	})
	output, refused := splitAttach(msgs)
	if refused != "" {
		return nil, fmt.Errorf("arcane could not attach to the container: %s", refused)
	}
	if err != nil {
		return nil, attachFailure(err, sendErr, in.Input != "", output)
	}
	if sendErr != nil {
		return nil, fmt.Errorf("send input to the container: %w", sendErr)
	}
	return attachResult(output, in.Input != "", reason), nil
}

// attachWindow is how long a call that asked for seconds watches.
func attachWindow(seconds int) time.Duration {
	if seconds <= 0 {
		seconds = defaultAttachSeconds
	}
	return toolutil.StreamWindow(seconds)
}

// attachFailure describes a session that did not end normally, the only end
// that says the input reached the process. Arcane closes one it ended itself
// with 1000 (api/ws/exec.go closeTerminal), one that broke with 1011 and the
// cause as the reason, and one whose agent it could not dial with 1014
// (agentClosed).
func attachFailure(err, sendErr error, input bool, output string) error {
	if agentClosed(err) {
		return fmt.Errorf("arcane could not open the session on this environment, and nothing was sent to the container: "+
			"its agent could not be reached, refused the session, or runs an Arcane older than v3.4.0, which has no attach (%w)", err)
	}
	var note string
	switch {
	case sendErr != nil:
		note = fmt.Sprintf(". Sending the input failed too: %v", sendErr)
	case input:
		note = ". The input may have reached the process: check container.logs before repeating the call"
	}
	return fmt.Errorf("the session with the container did not end normally: %w%s%s", err, note, receivedNote("Printed before that", cleanOutput(output)))
}

// requireOpenStdin refuses input for a container whose main process has no
// open standard input, or whose Arcane does not say: the field came with
// v3.4.0, and an agent may be older than its manager. The container's read
// needs containers:read.
func requireOpenStdin(ctx context.Context, deps *toolutil.Deps, inspectPath string) error {
	var c struct {
		Data struct {
			Config struct {
				OpenStdin *bool `json:"openStdin"`
			} `json:"config"`
		} `json:"data"`
	}
	if err := deps.Client.JSON(ctx, arcane.Request{Path: inspectPath}, &c); err != nil {
		return fmt.Errorf("read the container before sending input, to see whether its stdin is open (needs containers:read): %w", err)
	}
	open := c.Data.Config.OpenStdin
	if open == nil {
		return errors.New("the Arcane of this environment does not say whether the container has an open stdin, so nothing was sent: " +
			"container.attach needs Arcane v3.4.0 or later on that environment (environment.version shows which it runs)")
	}
	if !*open {
		return errors.New("the container has no open stdin, so its main process cannot receive input and nothing was sent: " +
			"only a container created with openStdin true (docker run -i, stdin_open: true in Compose) takes input. " +
			"Leave input out to watch its output, or run a command beside the main process with container.exec")
	}
	return nil
}

// splitAttach joins the container's output (binary messages) and Arcane's
// own words (text messages, sent only when the session could not open).
func splitAttach(msgs []toolutil.WSMessage) (output, refused string) {
	var out, text strings.Builder
	for _, m := range msgs {
		if m.Binary {
			out.Write(m.Data)
		} else {
			text.Write(m.Data)
		}
	}
	return out.String(), strings.TrimSpace(text.String())
}

// cleanOutput is terminal output as text: valid UTF-8 without escape
// sequences or carriage returns.
func cleanOutput(raw string) string {
	return strings.ReplaceAll(StripANSI(strings.ToValidUTF8(raw, "\uFFFD")), "\r", "")
}

// attachResult turns what the process printed into the action's result.
func attachResult(raw string, sent bool, reason toolutil.StopReason) *toolutil.Result {
	output := cleanOutput(raw)
	data := map[string]any{"output": output, "inputSent": sent, "stopped": string(reason)}
	header := "Watched the container"
	if sent {
		header = "Sent the input and watched the container"
	}
	if strings.TrimSpace(output) == "" {
		return &toolutil.Result{Data: data, Text: fmt.Sprintf("%s: it printed nothing meanwhile (%s).\n", header, reason)}
	}
	return &toolutil.Result{Data: data, Text: fmt.Sprintf("%s (%s).\n\n```\n%s\n```\n", header, reason, strings.TrimRight(output, "\n"))}
}
