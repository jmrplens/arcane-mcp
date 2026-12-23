// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"strings"
	"testing"
	"time"
)

// Scenarios of container.attach (Arcane v3.4.0) and of the bounded streams
// that end in any other way than normally: an agent's refusal, which Arcane
// reports as a 1014 close without a reason, and an error sent as data, are
// errors and not empty answers.

// attachReader is a process that answers every line it reads and says when
// its input ends.
const attachReader = "echo early; while read -r l; do echo \"got:$l\"; done; echo input-ended; while true; do sleep 1; done"

// TestContainerAttach_V3 attaches to the main process of containers with and
// without an open stdin, on manager a's local environment and, through its
// tunnel, on the agent's (both manage the same daemon).
func TestContainerAttach_V3(t *testing.T) {
	EachSurface(t, func(t *T) {
		pullTestImage(t)
		closed := ctrStart(t, ctrName(t, "attach-watch"), map[string]any{
			"cmd": []any{"sh", "-c", "trap 'exit 0' TERM; echo early; while true; do echo tick; sleep 1; done"},
		})
		open := ctrStart(t, ctrName(t, "attach-open"), map[string]any{"cmd": []any{"sh", "-c", attachReader}, "openStdin": true})
		for _, e := range []Env{Local, Agent} {
			attachWatch(t, sysEnvID(t, e), closed)
			attachInput(t, sysEnvID(t, e), open)
		}
		attachOnce(t)

		t.Must("container.lifecycle", map[string]any{"containerId": closed, "action": "stop"})
		coreWaitState(t, closed, "exited")
		for _, e := range []Env{Local, Agent} {
			sysWant(t, "container.attach to a stopped container on "+e.Role,
				t.MustFail("container.attach", map[string]any{"environmentId": sysEnvID(t, e), "containerId": closed, "seconds": 3}, false),
				"could not attach", "must be running")
			followEnds(t, sysEnvID(t, e), closed, open)
		}
	})
}

// followEnds follows the log of a stopped container, which Arcane ends by
// dropping the connection: the answer says that the log ended before the
// window. That of a running one lasts the window and says nothing of it.
func followEnds(t *T, envID, stopped, running string) {
	t.Helper()
	const warning = "while the call was still listening"
	res := t.MustResult("container.logs", map[string]any{"environmentId": envID, "containerId": stopped, "follow": true, "seconds": 20}, false)
	if coreNum(res.Data, "count") == 0 || !strings.Contains(res.Text, warning) {
		t.Fatalf("following a stopped container on %s: %s", envID, res.Text)
	}
	res = t.MustResult("container.logs", map[string]any{"environmentId": envID, "containerId": running, "follow": true, "seconds": 2}, false)
	if coreNum(res.Data, "count") == 0 || strings.Contains(res.Text, warning) {
		t.Fatalf("following a running container on %s: %s", envID, res.Text)
	}
}

// attachWatch watches a container without an open stdin: it returns what is
// printed meanwhile, nothing from before, and refuses input.
func attachWatch(t *T, envID, id string) {
	t.Helper()
	got := t.Must("container.attach", map[string]any{"environmentId": envID, "containerId": id, "seconds": 3})
	out := Str(got, "output")
	if !strings.Contains(out, "tick") || strings.Contains(out, "early") || got["inputSent"] != false {
		t.Fatalf("container.attach without input on %s = %s", envID, coreJSON(got))
	}
	sysWant(t, "input to a container without an open stdin",
		t.MustFail("container.attach", map[string]any{"environmentId": envID, "containerId": id, "input": "x\n", "seconds": 3}, false),
		"no open stdin", "nothing was sent")
}

// attachInput sends a line to a process that reads them, twice: the answer
// to each comes back, and the process outlives both sessions.
func attachInput(t *T, envID, id string) {
	t.Helper()
	for _, word := range []string{"one", "two"} {
		line := word + "-" + envID
		got := t.Must("container.attach", map[string]any{"environmentId": envID, "containerId": id, "input": line + "\n", "seconds": 3})
		if out := Str(got, "output"); !strings.Contains(out, "got:"+line) || strings.Contains(out, "early") || got["inputSent"] != true {
			t.Fatalf("container.attach with input %q on %s = %s", line, envID, coreJSON(got))
		}
	}
	if s := coreState(t, id); s != "running" {
		t.Fatalf("the container is %s after the sessions", s)
	}
	if logs := t.MustResult("container.logs", map[string]any{"environmentId": envID, "containerId": id}, false); strings.Contains(logs.Text, "input-ended") {
		t.Fatalf("the end of a session closed the stdin of a container without stdinOnce: %s", logs.Text)
	}
}

// attachOnce: the stdin of a container created with stdinOnce closes when a
// session ends, even one that sent nothing, as the usage warns.
func attachOnce(t *T) {
	t.Helper()
	id := ctrStart(t, ctrName(t, "attach-once"), map[string]any{
		"cmd": []any{"sh", "-c", attachReader}, "openStdin": true, "stdinOnce": true,
	})
	if got := t.Must("container.attach", map[string]any{"containerId": id, "seconds": 2}); got["inputSent"] != false {
		t.Fatalf("container.attach without input = %s", coreJSON(got))
	}
	t.Eventually(30*time.Second, "the stdinOnce container to see its input end", func() bool {
		return strings.Contains(t.MustResult("container.logs", map[string]any{"containerId": id}, false).Text, "input-ended")
	})
}

// TestStreamEnds_V3UnknownContainer: Arcane opens the stream first and sends
// the error as data, which must not pass for logs or a sample.
func TestStreamEnds_V3UnknownContainer(t *testing.T) {
	EachSurface(t, func(t *T) {
		pullTestImage(t)
		silent := ctrStart(t, ctrName(t, "silent"), map[string]any{"cmd": []any{"sh", "-c", "trap 'exit 0' TERM; while true; do sleep 1; done"}})
		t.Must("container.lifecycle", map[string]any{"containerId": silent, "action": "stop"})
		coreWaitState(t, silent, "exited")
		for _, e := range []Env{Local, Agent} {
			envID := sysEnvID(t, e)
			gone := ctrName(t, "no-such")
			sysWant(t, "container.logs of an unknown container on "+e.Role,
				t.MustFail("container.logs", map[string]any{"environmentId": envID, "containerId": gone}, false), "Failed to stream container logs")
			sysWant(t, "container.stats of an unknown container on "+e.Role,
				t.MustFail("container.stats", map[string]any{"environmentId": envID, "containerId": gone}, false), "Failed to stream container stats")
			// The log of a container that printed nothing is still an answer.
			if got := t.Must("container.logs", map[string]any{"environmentId": envID, "containerId": silent}); coreNum(got, "count") != 0 {
				t.Fatalf("container.logs of a silent container on %s = %s", e.Role, coreJSON(got))
			}
		}
	})
}

// TestStreamEnds_V3AgentRefuses makes the agent refuse the streams before it
// opens them, with a blank container ID, which Arcane answers with 400. Its
// manager has accepted the connection by then and closes it with 1014 and
// no reason, which used to read as an empty log. On the local environment
// the same call gets the 400 itself.
func TestStreamEnds_V3AgentRefuses(t *testing.T) {
	EachSurfaceWith(t, Options{Env: Agent}, func(t *T) {
		for id, want := range map[string]string{
			"container.logs":   "could not open the stream on this environment",
			"container.stats":  "could not open the stream on this environment",
			"container.exec":   "so the command did not run",
			"container.attach": "nothing was sent to the container",
		} {
			params := map[string]any{"containerId": " "}
			if id == "container.exec" {
				params["command"] = "true"
			}
			sysWant(t, id+" refused by the agent", t.MustFail(id, params, false), want, "agent", "1014")
			params["environmentId"] = sysEnvID(t, Local)
			sysWant(t, id+" refused by the manager", t.MustFail(id, params, false), "400")
		}
	})
}
