// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package diagnostics

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/tools/livestream"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

const streamPath = "/diagnostics/stream"

var snapshot = livestream.SamplesSpec{PathTemplate: streamPath, Global: true}

var actors = livestream.SamplesSpec{PathTemplate: "/diagnostics/actors/stream", Global: true}

// CommandInput is the input of diagnostics.run_command.
type CommandInput struct {
	Command string `json:"command" jsonschema:"leakScan scans the goroutines for leaks. It is the only command this action runs."`
}

// commandSchema is CommandInput's schema, its one command as an enum.
func commandSchema() map[string]any {
	s := toolutil.SchemaFor[CommandInput]()
	p, _ := toolutil.SchemaProperties(s)["command"].(map[string]any)
	p["enum"] = []any{"leakScan"}
	return s
}

// ServerLogsInput is the input of diagnostics.server_logs.
type ServerLogsInput struct {
	Seconds  int `json:"seconds,omitempty" jsonschema:"How long to listen for new entries after the recent backlog, in seconds. Defaults to 2, capped at 120."`
	MaxLines int `json:"maxLines,omitempty" jsonschema:"Stop after this many entries. Defaults to 500."`
}

// PprofProfileInput is the input of diagnostics.pprof_profile.
type PprofProfileInput struct {
	EnvironmentID string `json:"environmentId,omitempty" jsonschema:"Environment ID. Optional: defaults to the configured environment."`
	Name          string `json:"name" jsonschema:"Profile name: goroutine, goroutineleak, heap, allocs, block, mutex or threadcreate (see diagnostics.pprof_index)."`
	Debug         int    `json:"debug,omitempty" jsonschema:"0 returns the binary protobuf profile (base64). 1 or 2 return human-readable text."`
	Seconds       int    `json:"seconds,omitempty" jsonschema:"Capture the difference over this many seconds instead of a snapshot (delta profiles: heap, allocs, block, mutex, goroutine, threadcreate, goroutineleak), capped at 120. Not combinable with debug."`
	GC            bool   `json:"gc,omitempty" jsonschema:"Run a garbage collection before taking the heap profile, so it shows only live memory. Only the heap profile reads it."`
}

// PprofSymbolInput is the input of diagnostics.pprof_symbol.
type PprofSymbolInput struct {
	EnvironmentID string `json:"environmentId,omitempty" jsonschema:"Environment ID. Optional: defaults to the configured environment."`
	Addresses     string `json:"addresses,omitempty" jsonschema:"Program counters to resolve, as hexadecimal addresses joined by '+', such as 0x4a5b6c+0x4a5b7d. Omit to get the number of symbols."`
}

// EmptyInput is the input of actions without parameters.
type EmptyInput struct{}

// pprofPath is the path of a pprof route of environment env (Arcane
// v3.2.0 moved them from /debug/pprof to the environment path space).
func pprofPath(env, rest string) string {
	return "/agents/" + url.PathEscape(env) + "/debug/pprof/" + rest
}

// commandWait is how long diagnostics.run_command waits for its result.
const commandWait = 30 * time.Second

func runCommand(ctx context.Context, deps *toolutil.Deps, _ *toolutil.ActionSpec, args map[string]any) (*toolutil.Result, error) {
	in, err := toolutil.DecodeArgs[CommandInput](args)
	if err != nil {
		return nil, err
	}
	if in.Command != "leakScan" {
		return nil, fmt.Errorf("command must be leakScan, got %q (Arcane v3.2.0 dropped dump and profile: use diagnostics.pprof_profile or diagnostics.pprof_cpu_profile)", in.Command)
	}
	cctx, cancel := context.WithTimeout(ctx, commandWait)
	defer cancel()
	conn, err := deps.Client.DialWebSocket(cctx, streamPath, nil, false)
	if err != nil {
		return nil, err
	}
	defer func() { _ = conn.CloseNow() }()
	id := "arcane-mcp-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	cmd, err := json.Marshal(map[string]any{"id": id, "type": in.Command})
	if err != nil {
		return nil, fmt.Errorf("encode command: %w", err)
	}
	if err = conn.Write(cctx, websocket.MessageText, cmd); err != nil {
		return nil, fmt.Errorf("send command: %w", err)
	}
	msg, err := readCommandResult(cctx, conn, in.Command, id)
	if err != nil {
		return nil, err
	}
	_ = conn.Close(websocket.StatusNormalClosure, "")
	if e, ok := msg["error"].(string); ok && e != "" {
		return nil, errors.New(e)
	}
	delete(msg, "type")
	delete(msg, "id")
	return &toolutil.Result{Data: msg}, nil
}

// readCommandResult reads the stream until the result message of the command
// sent with id arrives. ctx ends the wait, after commandWait.
func readCommandResult(ctx context.Context, conn *websocket.Conn, command, id string) (map[string]any, error) {
	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return nil, fmt.Errorf("no result for %s within %s", command, commandWait)
			}
			return nil, fmt.Errorf("read result: %w", err)
		}
		var msg map[string]any
		if json.Unmarshal(data, &msg) == nil && msg["type"] == "result" && msg["id"] == id {
			return msg, nil
		}
		// Anything else is a periodic snapshot, which shares the socket.
	}
}

func serverLogs(ctx context.Context, deps *toolutil.Deps, _ *toolutil.ActionSpec, args map[string]any) (*toolutil.Result, error) {
	in, err := toolutil.DecodeArgs[ServerLogsInput](args)
	if err != nil {
		return nil, err
	}
	secs := in.Seconds
	if secs <= 0 {
		secs = 2
	}
	maxLines := in.MaxLines
	if maxLines <= 0 {
		maxLines = 500
	}
	conn, err := deps.Client.DialWebSocket(ctx, "/diagnostics/logs/stream", nil, false)
	if err != nil {
		return nil, err
	}
	msgs, reason, err := toolutil.CollectWS(ctx, conn, toolutil.CollectOptions{
		Window: toolutil.StreamWindow(secs), MaxMessages: maxLines, MaxBytes: deps.MaxDownloadBytes,
		EOFEndsStream: true,
	})
	var received strings.Builder
	entries := make([]any, 0, len(msgs))
	for _, m := range msgs {
		received.Write(m.Data)
		received.WriteString("\n")
		var v any
		if json.Unmarshal(m.Data, &v) != nil {
			v = string(m.Data)
		}
		entries = append(entries, v)
	}
	if err != nil {
		return nil, livestream.StreamFailure(err, "", received.String())
	}
	data := map[string]any{"count": len(entries), "entries": entries, "stopped": string(reason)}
	if reason == toolutil.StopClosed || reason == toolutil.StopEOF {
		data["note"] = logStreamBroken
	}
	return &toolutil.Result{Data: data}, nil
}

// actionEnvironmentList is the action of the environment domain that gives
// the environment IDs these actions take or report.
const actionEnvironmentList = "environment.list"

// Example values the examples share. exampleEnvironmentID is "0", the ID
// Arcane v3.2.1 gives its local Docker environment
// (backend/internal/environment LocalEnvironmentID). exampleSymbolAddresses
// has the shape net/http/pprof's Symbol handler reads: program counters
// joined by '+', each parsed with strconv.ParseUint in base 0, like the 0x
// addresses after the @ of a debug=1 profile record. The two addresses are
// made up: they fall in the Go runtime's code of a linux/amd64 build, so a
// real Arcane may resolve them to some runtime function, which one depends
// on the build (the v3.2.1 manager of the e2e estate names
// runtime.(*unwinder).next for the first).
const (
	exampleEnvironmentID   = "0"
	exampleSymbolAddresses = "0x47a1c0+0x47b2e5"
)

// Sentences the notes of the two timed pprof captures share. The request
// timeout is arcane.Client's (config.DefaultTimeout, ARCANE_MCP_TIMEOUT), and
// the download cap is toolutil.DefaultMaxDownloadBytes
// (ARCANE_MCP_MAX_DOWNLOAD_BYTES): a binary answer over it comes back as a
// note without the file.
const (
	captureTimeout = " The call blocks for the whole capture, and this server gives one Arcane request ARCANE_MCP_TIMEOUT (60 seconds by default), so keep it below that."
	downloadCap    = " A file larger than ARCANE_MCP_MAX_DOWNLOAD_BYTES (4 MiB by default) comes back as a note without the file."
)

// The permission sentences. Arcane v3.2.1 checks diagnostics:read on the
// snapshot, actors, goroutines and log routes and diagnostics:profile on
// the pprof ones (backend/api/handlers/diagnostics.go:48, :58, :210,
// backend/api/ws/diagnostics.go:54-66). Both are global permissions
// (backend/pkg/authz/catalog.go:632-650) that only role_admin holds among
// the built-in roles (AllPermissions, backend/internal/role/service.go:83:
// no other Built*Permissions list names them), so a custom role is how
// anyone else gets them.
const (
	needsRead    = " Needs diagnostics:read granted globally: among the built-in roles only role_admin holds it, and a custom role can grant it without diagnostics:profile."
	needsProfile = " All pprof actions need diagnostics:profile granted globally, which among the built-in roles only role_admin holds (Arcane warns that profiles can contain in-memory secrets)."
)

// logStreamBroken is the note diagnostics.server_logs adds when Arcane ends
// the log stream itself. Arcane v3.0 to v3.2 encode each entry with
// encoding/json/v2 (backend/api/ws/handler.go:219-227 at v3.2.1), which
// refuses a time.Duration (no default representation). The request logger
// gives every request line a duration attribute
// (backend/internal/bootstrap/logger_bootstrap.go:132-134) and the log
// broadcaster keeps it as a time.Duration (kit.getarcane.app/docker
// v0.3.5 streams/logs normalizeAttrValue), so the write fails and
// ServerLogsStream returns, closing the socket without a close frame
// (backend/api/ws/diagnostics.go:186-194). Arcane v3.3.0 (#5251) encodes
// durations as nanoseconds (jsonx.DurationNano) and skips an entry it
// still cannot encode, so the stream stays open.
const logStreamBroken = "Arcane closed the log stream before the window elapsed. An Arcane older than v3.3.0 does so at the first entry it cannot encode, one whose attributes hold a duration, as every request log line does, so the entries from that one on are missing. When the Arcane manager runs as a container in a managed environment, container.logs on that container reads the same log."

// overlay refines the generated declarations of the diagnostics domain.
var overlay = toolutil.Overlay{
	ActionActors: {
		Usage:          "environmentId comes from environment.list. A remote environment is answered by its agent, which reports on itself: the answer's environmentId is always 0 and its environmentName empty, for the manager and for an agent alike (diagnostics.actors_stream names each environment). The result has checkedAt, ready (false with empty data while the actor runtime starts), hosts, actorTypes (active actors, stored states, pending jobs and alarms, leased alarms, dead and completed job counts, up to 10 recent instances and up to 10 dead jobs with lastError) and runs counted by status (queued, running, retrying, succeeded, failed, skipped, canceled and the like). A failing actor store answers 500 Failed to collect actor diagnostics. Use diagnostics.actors_stream to see every environment at once. Investigate failed runs with job.list_runs." + needsRead,
		RelatedActions: []string{actionEnvironmentList, ActionActorsStream, "job.list_runs", "job.list"},
		Example:        map[string]any{"environmentId": exampleEnvironmentID},
		NextSteps: []string{
			"When runs counts failed or retrying runs, find the job in the same environment with `job.list` (its lastRun) and read its run history with `job.list_runs`.",
			"When ready is false the actor runtime is still starting: call `diagnostics.actors` again after a few seconds.",
		},
	},
	ActionGoroutines: {
		Usage:          "environmentId comes from environment.list. A remote environment reports its agent's goroutines. Returns total, capturedAt and groups of goroutines sharing an identical stack (count, label naming the entry function, frames with function, file and line), largest first. Stacks that differ only in pprof labels count as one group. A quick way to spot pile-ups without the pprof permission: for raw pprof output use diagnostics.pprof_profile with name goroutine, which needs diagnostics:profile." + needsRead,
		RelatedActions: []string{ActionSnapshot, ActionRunCommand, ActionPprofProfile, actionEnvironmentList},
		Aliases:        []string{"goroutine dump", "stuck goroutines"},
		Example:        map[string]any{"environmentId": exampleEnvironmentID},
		NextSteps: []string{
			"When one group holds far more goroutines than the rest, check whether they are leaked (blocked for good) with `diagnostics.run_command` command leakScan. It scans the Arcane server itself, not a remote environment's agent.",
		},
	},
	ActionSnapshot: {
		Title:          "Get server diagnostics",
		Description:    "Return a snapshot of the Arcane server's runtime diagnostics: goroutines, memory, garbage collector and WebSocket connections",
		Usage:          "Server-wide (no environmentId): the manager this server talks to, never an agent. Arcane pushes one snapshot on connect and then one every 2 seconds, so samples=1 returns at once. Each sample's snapshot holds runtime (goroutines, leakedGoroutines as found by the last leak-detecting collection, which a leakScan or a goroutineleak profile runs, leakScannedAt, goVersion, numCpu, uptimeSeconds), memory, gc (recent pauses in nanoseconds) and websocket (active stream counts by kind and every open WebSocket connection with its kind, environment, client IP, user ID and user agent). Follow up with diagnostics.goroutines to see where goroutines sit or diagnostics.run_command leakScan to check for leaks." + needsRead,
		RelatedActions: []string{ActionGoroutines, ActionRunCommand, ActionServerLogs, "system.stats"},
		Params: map[string]toolutil.ParamNote{
			"samples": {Description: "Snapshots to collect, default 1, capped at 60. Arcane pushes one on connect and then one every 2 seconds, so beyond 5 samples raise seconds to about twice the count, or the call returns the samples that arrived in time."},
		},
		Example: map[string]any{"samples": 3, "seconds": 10},
		NextSteps: []string{
			"When runtime.goroutines keeps growing from sample to sample, see where they sit with `diagnostics.goroutines`.",
			"When runtime.leakedGoroutines is above 0, read the leaked stacks with `diagnostics.run_command` command leakScan.",
		},
		InputSchema: snapshot.Schema(),
		Handler:     snapshot.Handler(),
		Idempotent:  new(true),
	},
	ActionRunCommand: {
		Title:          "Run a diagnostics command",
		Description:    "Run a goroutine leak scan on the Arcane server through its diagnostics stream",
		Usage:          "command leakScan is the only command: it scans the manager this server talks to, never an agent, and returns leakReport (count, profile text in pprof debug=1 form, scannedAt). It needs only diagnostics:read, granted globally. Arcane v3.2.0 removed the dump and profile commands: read a profile as text with diagnostics.pprof_profile and debug 1 or 2, and capture a timed one with diagnostics.pprof_profile and seconds or diagnostics.pprof_cpu_profile.",
		RelatedActions: []string{ActionSnapshot, ActionGoroutines, ActionPprofProfile, ActionPprofCpuProfile},
		Aliases:        []string{"goroutine leak scan", "leaked goroutines"},
		Params: map[string]toolutil.ParamNote{
			"command": {Description: "leakScan runs a leak-detecting garbage collection and returns leakReport. Arcane caches that report for 30 seconds, so a repeated scan within that time returns the same scannedAt. leakScan is the only command this action runs: refresh makes Arcane push a snapshot (use diagnostics.snapshot), and any other command, dump and profile included, is refused before it reaches Arcane, which would answer unknown diagnostics command."},
		},
		Example:     map[string]any{"command": "leakScan"},
		NoNextSteps: "The answer is a leak report, read as it is: no catalog action takes it as input.",
		InputSchema: commandSchema(),
		Handler:     runCommand,
	},
	ActionActorsStream: {
		Title:          "Sample actor diagnostics of all environments",
		Description:    "Sample the live actor (background worker) diagnostics of every environment, as pushed by Arcane's actors diagnostics stream",
		Usage:          "Each sample is a list with one entry per environment (local first, then every enabled remote environment that is not hidden, by ID), each with environmentId, environmentName, ready, hosts, actorTypes, runs by status and an error string when that environment's diagnostics could not be read (a remote one unreachable or answering with an error, or for the local entry the manager's own actor store failing). Arcane pushes on connect and then every 10 seconds, so keep samples=1 unless you want to watch changes. Use diagnostics.actors for a single environment." + needsRead,
		RelatedActions: []string{ActionActors, actionEnvironmentList, "job.list_runs"},
		Params: map[string]toolutil.ParamNote{
			"samples": {Description: "Samples to collect, default 1, capped at 60. Arcane pushes on connect and then every 10 seconds, querying every remote environment each time, so each sample after the first adds 10 seconds that seconds must cover, or the call returns the samples that arrived in time."},
		},
		Example: map[string]any{"samples": 2, "seconds": 15},
		NextSteps: []string{
			"When a remote entry's error is a connection or timeout failure, probe that environment with `environment.test` and the entry's environmentId. An error that quotes an HTTP status came from the agent itself, and an error on the local entry (environmentId 0) is the manager's own actor store failing.",
			"When an entry's runs counts failed runs, find the job with `job.list` and its history with `job.list_runs`, passing that entry's environmentId.",
		},
		InputSchema: actors.Schema(),
		Handler:     actors.Handler(),
		Idempotent:  new(true),
	},
	ActionServerLogs: {
		Title:          "Get Arcane server logs",
		Description:    "Return the Arcane server's own recent log entries, optionally listening for new ones for a few seconds",
		Usage:          "These are the manager's own backend logs, not a container's (use container.logs for those), only entries at or above Arcane's configured log level. Arcane first replays its in-memory backlog of up to 1000 recent entries, then streams new ones until seconds elapse or maxLines entries arrive. The result has count, entries (time, level, message, attrs) and why collection stopped. The backlog is replayed oldest first, so when it holds more than maxLines (default 500) you get the oldest entries: raise maxLines above 1000 to reach the newest. Since Arcane v3.3.0 a duration in attrs (every request log line has one) is a number of nanoseconds, and an entry Arcane cannot encode is left out. An older Arcane cannot encode an entry whose attributes hold a duration and drops the stream at the first such entry: the result then holds only the entries before it, often none, with a note saying so." + needsRead,
		RelatedActions: []string{ActionSnapshot, "event.list", "container.logs"},
		Params: map[string]toolutil.ParamNote{
			"maxLines": {Description: "Most entries to return, default 500 (also for 0 or less). Arcane replays its backlog of up to 1000 entries oldest first before any new one, so when the backlog holds more entries than this you get only its oldest ones: set it above 1000 to reach the newest. Collection also stops at ARCANE_MCP_MAX_DOWNLOAD_BYTES (4 MiB by default) of entries."},
		},
		Example: map[string]any{"maxLines": 1500, "seconds": 5},
		NextSteps: []string{
			"When stopped says message limit reached and count is 1000 or less, the answer holds the backlog's oldest entries: call `diagnostics.server_logs` again with maxLines above 1000 to reach the newest ones.",
			"When the answer has a note that Arcane closed the stream and the manager runs as a container Arcane manages, find that container with `container.list` and read its output with `container.logs`.",
		},
		Aliases:     []string{"arcane logs", "backend logs"},
		InputSchema: toolutil.SchemaFor[ServerLogsInput](),
		Handler:     serverLogs,
		Idempotent:  new(true),
	},
	ActionPprofIndex: {
		Title:          "List pprof profiles",
		Description:    "Return the Go pprof index of an environment's Arcane process: the available runtime profiles and their counts (needs diagnostics:profile)",
		Usage:          "Returns the pprof index as an HTML page in content, listing each profile name with its count. Use it to see which profile names exist before calling diagnostics.pprof_profile. Since Arcane v3.2.0 every pprof action takes environmentId and profiles that environment's process: the manager for environment 0, a remote environment's agent otherwise." + needsProfile,
		RelatedActions: []string{ActionPprofProfile, ActionPprofCpuProfile, ActionPprofTrace, ActionGoroutines},
		Example:        map[string]any{"environmentId": exampleEnvironmentID},
		NextSteps: []string{
			"Pass a listed profile name such as goroutine or heap to `diagnostics.pprof_profile` to read it. The index's profile and trace entries are captured with `diagnostics.pprof_cpu_profile` and `diagnostics.pprof_trace` instead.",
		},
		Idempotent: new(true),
	},
	ActionPprofCmdline: {
		Title:          "Get the process command line",
		Description:    "Return the command line of an environment's Arcane process (pprof cmdline, needs diagnostics:profile)",
		Usage:          "Returns the process arguments as text in content, separated by NUL bytes: the manager's for environment 0, a remote environment's agent's otherwise. Use diagnostics.snapshot for the Go version, OS and uptime instead.",
		RelatedActions: []string{ActionPprofIndex, ActionSnapshot},
		Example:        map[string]any{"environmentId": exampleEnvironmentID},
		NoNextSteps:    "The answer is only the process's argument list, for information: nothing in it feeds another action.",
		Idempotent:     new(true),
	},
	ActionPprofCpuProfile: {
		Title:          "Capture a CPU profile",
		Description:    "Capture a CPU profile of an environment's Arcane process for a number of seconds and return it as a base64 pprof protobuf (needs diagnostics:profile)",
		Usage:          "Blocks for the whole capture (default 30 s, Arcane caps it at 120) and returns a gzipped pprof file for `go tool pprof`. Keep seconds below arcane-mcp's request timeout (60 s unless ARCANE_MCP_TIMEOUT changes it). Only one CPU profile can run at a time in a process.",
		RelatedActions: []string{ActionPprofSymbol, ActionPprofTrace, ActionPprofProfile, ActionSnapshot},
		Params: map[string]toolutil.ParamNote{
			"seconds": {Description: "Capture length in whole seconds. When it is left out or 0 or less, Go's pprof handler captures 30 seconds, and Arcane rewrites a value above 120 to 120." + captureTimeout + " While another CPU capture runs in the same process, the call fails with cpu profiling already in use." + downloadCap},
		},
		Example:     map[string]any{"environmentId": exampleEnvironmentID, "seconds": 10},
		NoNextSteps: "The answer is a pprof file, already symbolized, to open with go tool pprof outside this server: no catalog action takes it.",
	},
	ActionPprofTrace: {
		Title:          "Capture an execution trace",
		Description:    "Capture a Go execution trace of an environment's Arcane process for a number of seconds and return it base64-encoded (needs diagnostics:profile)",
		Usage:          "Blocks for the capture (default 1 s) and returns a binary trace for `go tool trace`. Traces grow quickly, so keep seconds small. Use diagnostics.pprof_cpu_profile to find where CPU time goes instead of scheduling and latency detail.",
		RelatedActions: []string{ActionPprofCpuProfile, ActionPprofProfile, ActionPprofIndex},
		Params: map[string]toolutil.ParamNote{
			"seconds": {Description: "Trace length in seconds (fractions allowed). When it is left out or 0 or less, Go's pprof handler traces 1 second, and Arcane rewrites a value above 120 to 120. A trace records every scheduler event and grows fast, so stay at a few seconds." + captureTimeout + downloadCap},
		},
		Example:     map[string]any{"environmentId": exampleEnvironmentID, "seconds": 2},
		NoNextSteps: "The answer is a binary execution trace to open with go tool trace outside this server: no catalog action takes it.",
	},
	ActionPprofProfile: {
		Title:          "Get a runtime profile",
		Description:    "Return a named Go runtime profile of an environment's Arcane process (goroutine, goroutineleak, heap, allocs, block, mutex, threadcreate), as text or as a base64 pprof protobuf (needs diagnostics:profile)",
		Usage:          "Profile names come from diagnostics.pprof_index. debug=1 returns readable text in content (debug=2 gives full goroutine stacks). debug 0 returns a gzipped pprof file. seconds returns the difference over that interval (supported for every one of these profiles, capped at 120 by Arcane) and cannot be combined with debug, which Go rejects with 'seconds and debug params are incompatible'. gc runs a garbage collection before a heap profile. For a grouped goroutine summary use diagnostics.goroutines.",
		RelatedActions: []string{ActionPprofIndex, ActionPprofSymbol, ActionGoroutines, ActionPprofCpuProfile},
		Aliases:        []string{"heap profile", "memory profile"},
		Params: map[string]toolutil.ParamNote{
			"name":    {Description: "Profile to read: goroutine, goroutineleak, heap, allocs, block, mutex or threadcreate, as `diagnostics.pprof_index` lists them. Another name fails with 404 Unknown profile. Arcane never turns on block or mutex profiling (no SetBlockProfileRate or SetMutexProfileFraction call), so those two normally hold no samples. goroutineleak runs a leak-detecting garbage collection first."},
			"debug":   {Description: "0 or left out returns a gzipped pprof protobuf (base64) for go tool pprof, 1 the legacy text format. 2 gives full panic-style stacks for goroutine and goroutineleak (for goroutineleak that is every goroutine, not only the leaked ones) and acts as 1 for the others. heap and allocs as text run to megabytes (tens on a busy manager) and are cut at ARCANE_MCP_MAX_DOWNLOAD_BYTES (4 MiB by default): read them as protobuf (debug 0)."},
			"seconds": {Description: "Return the difference over this many seconds instead of a snapshot, as a pprof protobuf: every name above supports it, and Arcane rewrites a value above 120 to 120. Fails with 400 when debug is also above 0. The call blocks for the interval, and this server gives one Arcane request ARCANE_MCP_TIMEOUT (60 seconds by default), so keep it below that."},
		},
		Example: map[string]any{"environmentId": exampleEnvironmentID, "name": "goroutine", "debug": 1},
		NextSteps: []string{
			"When a goroutine profile shows one stack piling up, check whether those goroutines are leaked (blocked for good) with `diagnostics.run_command` command leakScan.",
		},
		InputSchema: toolutil.SchemaFor[PprofProfileInput](),
		Handler: toolutil.RequestHandler(func(deps *toolutil.Deps, args map[string]any) (arcane.Request, error) {
			in, err := toolutil.DecodeArgs[PprofProfileInput](args)
			if err != nil {
				return arcane.Request{}, err
			}
			env, err := deps.Environment(in.EnvironmentID)
			if err != nil {
				return arcane.Request{}, err
			}
			if err = toolutil.RejectDotSegmentArg("name", in.Name); err != nil {
				return arcane.Request{}, err
			}
			q := url.Values{}
			if in.Debug > 0 {
				q.Set("debug", strconv.Itoa(in.Debug))
			}
			if in.GC {
				q.Set("gc", "1")
			}
			if in.Seconds > 0 {
				q.Set("seconds", strconv.Itoa(in.Seconds))
			}
			return arcane.Request{Method: http.MethodGet, Path: pprofPath(env, url.PathEscape(in.Name)), Query: q}, nil
		}),
		Idempotent: new(true),
	},
	ActionPprofSymbol: {
		Title:          "Resolve program counters to symbols",
		Description:    "Resolve program counter addresses of an environment's Arcane process to function names (pprof symbol, needs diagnostics:profile)",
		Usage:          "Take the 0x addresses from a diagnostics.pprof_profile debug=1 dump of the same environment. With addresses the content lists each address with its function name. Without them it returns only num_symbols.",
		RelatedActions: []string{ActionPprofProfile, ActionPprofCpuProfile},
		Params: map[string]toolutil.ParamNote{
			"addresses": {Description: "Program counters joined by '+', each 0x hexadecimal (decimal also parses), like the addresses after @ in a `diagnostics.pprof_profile` debug=1 record. An address outside any function of the Arcane binary is left out of the answer without an error. Left out, the answer is only num_symbols: 1, which Go writes on every call.", Example: exampleSymbolAddresses},
		},
		Example:     map[string]any{"environmentId": exampleEnvironmentID, "addresses": exampleSymbolAddresses},
		NoNextSteps: "The answer maps each address to its function name and ends the lookup: no action takes those names.",
		InputSchema: toolutil.SchemaFor[PprofSymbolInput](),
		Handler: toolutil.RequestHandler(func(deps *toolutil.Deps, args map[string]any) (arcane.Request, error) {
			in, err := toolutil.DecodeArgs[PprofSymbolInput](args)
			if err != nil {
				return arcane.Request{}, err
			}
			env, err := deps.Environment(in.EnvironmentID)
			if err != nil {
				return arcane.Request{}, err
			}
			// net/http/pprof's Symbol writes num_symbols first whatever the
			// method, so a POST with no addresses answers as the GET twin
			// (pprof-symbol, allowlisted) does.
			return arcane.Request{Method: http.MethodPost, Path: pprofPath(env, "symbol"), Body: []byte(in.Addresses), ContentType: "text/plain"}, nil
		}),
		Idempotent: new(true),
	},
}

// Specs returns the diagnostics domain's catalog actions.
func Specs() []toolutil.ActionSpec {
	return overlay.MustApply(generatedSpecs())
}
