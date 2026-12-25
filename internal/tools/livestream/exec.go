// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package livestream

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"

	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// ExecInput is the input of container.exec.
type ExecInput struct {
	EnvironmentID string `json:"environmentId,omitempty" jsonschema:"Environment ID. Optional: defaults to the configured environment."`
	ContainerID   string `json:"containerId" jsonschema:"Container ID or name."`
	Command       string `json:"command" jsonschema:"Shell command line to run inside the container, such as 'ls -la /data' or 'cat /etc/os-release'. Runs non-interactively. Commands that wait for input are stopped at the timeout."`
	Shell         string `json:"shell,omitempty" jsonschema:"Shell that runs the command. Defaults to /bin/sh. auto runs bash when the container has it, else sh."`
	User          string `json:"user,omitempty" jsonschema:"User the command runs as inside the container (name, uid, name:group or uid:gid), as docker exec --user. Omitted runs as the container's own user."`
	Seconds       int    `json:"seconds,omitempty" jsonschema:"Timeout in seconds. Defaults to 30, capped at 120."`
	Cols          int    `json:"cols,omitempty" jsonschema:"Terminal width in columns, which commands that lay out their output for the terminal read (ps, ls, top -b). Omitted leaves Docker's default size. 1 to 65535."`
	Rows          int    `json:"rows,omitempty" jsonschema:"Terminal height in rows. Omitted leaves Docker's default size. 1 to 65535."`
}

// defaultExecSeconds is how long container.exec lets a command run when the
// call does not say.
const defaultExecSeconds = 30

// maxTerminalSize is the largest terminal dimension Arcane reads: it parses
// cols and rows as 16-bit unsigned integers, so a larger number becomes
// 65535 and anything that is no number 0 (no size). The schema's bounds
// keep a call from sending either.
const maxTerminalSize = 65535

// ExecSchema is the input schema of container.exec: ExecInput, with the
// bounds Arcane reads the terminal size within.
func ExecSchema() map[string]any {
	s := toolutil.SchemaFor[ExecInput]()
	props := toolutil.SchemaProperties(s)
	for _, name := range []string{"cols", "rows"} {
		p, _ := props[name].(map[string]any)
		p["minimum"] = 1
		p["maximum"] = maxTerminalSize
	}
	return s
}

// ansi matches terminal escape sequences a TTY session emits: CSI, OSC
// ended by BEL or ST (ESC \) within its line, and character-set
// designations; then any other ESC on its own, as a terminal drops an
// escape it cannot complete. A terminal steps over the C0 controls (but
// line breaks, CAN, SUB and ESC) and DEL inside a sequence, so ESC NUL [31m
// is red text: those bytes are part of the match, rather than leaving
// "[31m" behind once a later pass drops the NUL. Nothing is left that could
// start a sequence, so stripping twice changes nothing, and no match spans a
// line break (an unterminated OSC title cannot swallow the output up to a
// later BEL).
var ansi = regexp.MustCompile(`\x1b[\x00-\x09\x0b\x0c\x0e-\x17\x19\x1c-\x1f\x7f]*(?:\[[0-9;?\x00-\x09\x0b\x0c\x0e-\x17\x19\x1c-\x1f\x7f]*[ -/]*[@-~]|\][^\x07\x1b\n]*(?:\x07|\x1b\\)|[()][\x00-\x09\x0b\x0c\x0e-\x17\x19\x1c-\x1f\x7f]*[A-Za-z0-9])?`) //nolint:gocritic // badRegexp: [ -/] is ECMA-48's intermediate-byte range (0x20-0x2F), meant as written

// StripANSI removes terminal escape sequences.
func StripANSI(s string) string { return ansi.ReplaceAllString(s, "") }

// ExecHandler runs one command through Arcane's container terminal. The
// terminal is an interactive TTY, so the command is framed by markers the
// shell prints and the echo of the typed line cannot contain: the output is
// what lies between them, and the exit status is printed after the end
// marker.
func ExecHandler(pathTemplate string) toolutil.Handler {
	return func(ctx context.Context, deps *toolutil.Deps, _ *toolutil.ActionSpec, args map[string]any) (*toolutil.Result, error) {
		in, err := toolutil.DecodeArgs[ExecInput](args)
		if err != nil {
			return nil, err
		}
		if strings.TrimSpace(in.Command) == "" {
			return nil, errors.New("command must not be empty")
		}
		env, err := deps.Environment(in.EnvironmentID)
		if err != nil {
			return nil, err
		}
		q := execQuery(in)
		window := execWindow(in.Seconds)
		cctx, cancel := context.WithTimeout(ctx, window)
		defer cancel()
		conn, err := deps.Client.DialWebSocket(cctx, expand(pathTemplate, env, in.ContainerID), q, false)
		if err != nil {
			return nil, err
		}
		defer func() { _ = conn.CloseNow() }()

		f := newExecFrame(in.Command)
		if err = conn.Write(cctx, websocket.MessageText, []byte(f.setup)); err != nil {
			return nil, fmt.Errorf("start shell: %w", err)
		}
		raw, timedOut, err := f.collect(ctx, cctx, conn, maxBytes(deps))
		if err != nil {
			return nil, err
		}
		_ = conn.Close(websocket.StatusNormalClosure, "")
		reportExecEnd(ctx, len(raw), timedOut)
		return execResult(raw, f, timedOut, window)
	}
}

// execWindow is how long a call that asked for seconds lets its command
// run.
func execWindow(seconds int) time.Duration {
	if seconds <= 0 {
		seconds = defaultExecSeconds
	}
	return toolutil.StreamWindow(seconds)
}

// reportExecEnd is the last progress notification of a call that asked for
// them: how the command ended and how many bytes the terminal printed.
func reportExecEnd(ctx context.Context, printed int, timedOut bool) {
	rep := toolutil.ProgressFrom(ctx)
	if !rep.Active() {
		return
	}
	state := "command finished"
	if timedOut {
		state = "command timed out"
	}
	rep.Done(ctx, float64(printed), 0, fmt.Sprintf("%s (%d byte(s) of terminal output)", state, printed))
}

// execQuery is the terminal's query: the shell (/bin/sh by default), the
// user when one is given, and the terminal size when set.
func execQuery(in ExecInput) url.Values {
	q := url.Values{}
	q.Set("shell", firstNonEmpty(in.Shell, "/bin/sh"))
	if in.User != "" {
		q.Set("user", in.User)
	}
	for name, v := range map[string]int{"cols": in.Cols, "rows": in.Rows} {
		if v > 0 {
			q.Set(name, strconv.Itoa(v))
		}
	}
	return q
}

// execFrame holds one exec call's markers and the two lines sent to the
// shell.
type execFrame struct {
	begin, end     string
	setup, command string
}

// newExecFrame frames command between fresh markers. The terminal is a TTY:
// the shell echoes what it is sent and prints prompts. The setup line
// silences both (empty prompts, no line editing, no echo) and prints the
// begin marker; the command is sent only once that marker arrives, so
// nothing it echoes or prompts can land in the framed output. Markers are
// printed from two quoted halves, so an echo of a typed line never contains
// a whole marker. The command runs in a subshell, so its own exit does not
// skip the end marker.
func newExecFrame(command string) execFrame {
	nonce := randomNonce()
	return execFrame{
		begin:   "__ARCANE_MCP_BEGIN_" + nonce + "__",
		end:     "__ARCANE_MCP_END_" + nonce + "__",
		setup:   fmt.Sprintf("PS1=''; PS2=''; set +o emacs +o vi 2>/dev/null; stty -echo 2>/dev/null; printf '%%s%%s\\n' '__ARCANE_MCP_' 'BEGIN_%s__'\n", nonce),
		command: fmt.Sprintf("(\n%s\n)\nprintf '\\n%%s%%s:%%s\\n' '__ARCANE_MCP_' 'END_%s__' \"$?\"; exit\n", command, nonce),
	}
}

// collect reads the terminal until the end marker's line arrives, the
// output passes limit or the stream ends, sending the command once the
// begin marker's line has arrived. timedOut reports that the window
// (cctx) closed; a canceled caller (ctx) is an error, and so is a terminal
// that did not end normally (failure).
func (f execFrame) collect(ctx, cctx context.Context, conn *websocket.Conn, limit int64) (raw string, timedOut bool, err error) {
	var buf strings.Builder
	sent := false
	rep := toolutil.ProgressFrom(ctx)
	for {
		_, data, readErr := conn.Read(cctx)
		if readErr != nil {
			return f.ended(ctx, cctx, readErr, sent, buf.String())
		}
		buf.Write(data)
		if sent && rep.Active() {
			rep.Update(ctx, float64(buf.Len()), 0, fmt.Sprintf("command running: %d byte(s) of terminal output", buf.Len()))
		}
		if int64(buf.Len()) > limit {
			return buf.String(), false, nil
		}
		cur := buf.String()
		switch {
		case sent && lineArrived(cur, f.end+":"):
			return cur, false, nil
		case !sent && lineArrived(cur, f.begin):
			if err = conn.Write(cctx, websocket.MessageText, []byte(f.command)); err != nil {
				return "", false, fmt.Errorf("send command: %w", err)
			}
			sent = true
		}
	}
}

// ended is collect's result when a read failed with readErr, the command
// sent or not and raw the output so far.
func (f execFrame) ended(ctx, cctx context.Context, readErr error, sent bool, raw string) (output string, timedOut bool, err error) {
	if ctx.Err() != nil {
		return "", false, fmt.Errorf("container exec: %w", ctx.Err())
	}
	if errors.Is(cctx.Err(), context.DeadlineExceeded) {
		return raw, true, nil
	}
	if end := toolutil.StreamEnd(readErr); end != nil {
		return "", false, f.failure(end, sent, raw)
	}
	return raw, false, nil
}

// failure describes a terminal that did not end normally, and whether the
// command may have run. Arcane closes one whose shell ended with 1000, one
// it could not open or that broke with 1011 and the cause, after a message
// with that cause when it never opened (api/ws/exec.go ContainerTerminal),
// and one whose agent it could not dial with 1014 (agentClosed).
func (f execFrame) failure(err error, sent bool, raw string) error {
	if agentClosed(err) {
		return fmt.Errorf("arcane could not open a terminal on this environment, so the command did not run: "+
			"its agent could not be reached (environment.test checks it) or refused the terminal (%w)", err)
	}
	output, _, _ := parseExec(raw, f.begin, f.end)
	if !sent {
		// The message in full, rather than twice: the close carries its
		// first 123 bytes as the reason.
		if closed, ok := errors.AsType[*toolutil.StreamCloseError](err); ok && strings.HasPrefix(output, closed.Reason) {
			err = &toolutil.StreamCloseError{Code: closed.Code}
		}
		return fmt.Errorf("the terminal ended before the command was sent, so it did not run: %w%s", err, receivedNote("Printed before that", output))
	}
	return fmt.Errorf("the terminal did not end normally: %w. The command may have run, in part or whole: check its effect before repeating the call%s",
		err, receivedNote("Printed before that", output))
}

// lineArrived reports whether s holds marker and a newline after it.
func lineArrived(s, marker string) bool {
	i := strings.Index(s, marker)
	return i >= 0 && strings.Contains(s[i:], "\n")
}

// execResult turns the collected terminal output into the action's result.
func execResult(raw string, f execFrame, timedOut bool, window time.Duration) (*toolutil.Result, error) {
	output, exitCode, complete := parseExec(raw, f.begin, f.end)
	data := map[string]any{"output": output, "completed": complete}
	if complete {
		data["exitCode"] = exitCode
	}
	if timedOut {
		data["note"] = fmt.Sprintf("Timed out after %s. Output may be partial.", window)
	}
	if !complete && !timedOut {
		return nil, fmt.Errorf("the shell ended before the command completed: %s", strings.TrimSpace(output))
	}
	header := "Command finished"
	if complete {
		header += fmt.Sprintf(" with exit code %d.", exitCode)
	} else {
		header = "Command did not finish."
	}
	return &toolutil.Result{Data: data, Text: header + "\n\n```\n" + output + "\n```\n"}, nil
}

func parseExec(raw, begin, end string) (output string, code int, complete bool) {
	clean := strings.ReplaceAll(ansi.ReplaceAllString(raw, ""), "\r", "")
	_, body, found := strings.Cut(clean, begin)
	if !found {
		return strings.TrimSpace(clean), 0, false
	}
	body = strings.TrimPrefix(body, "\n")
	stop := strings.Index(body, end+":")
	if stop < 0 {
		return strings.TrimRight(body, "\n"), 0, false
	}
	rest := body[stop+len(end)+1:]
	if nl := strings.IndexByte(rest, '\n'); nl >= 0 {
		rest = rest[:nl]
	}
	code, err := strconv.Atoi(strings.TrimSpace(rest))
	return strings.TrimRight(body[:stop], "\n"), code, err == nil
}

func randomNonce() string {
	b := make([]byte, 6)
	// crypto/rand.Read never returns an error: since Go 1.24 it crashes the
	// program instead, so there is no failure to fall back from.
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
