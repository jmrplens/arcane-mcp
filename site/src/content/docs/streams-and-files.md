---
title: Streams and files
description: How arcane-mcp turns Arcane's WebSocket and SSE streams into bounded actions, follows progress streams to the end, returns downloads, and sends multipart and chunked uploads.
---

An MCP tool call is a request and a response. Much of Arcane is not: logs and stats arrive over WebSockets, the live feed is Server-Sent Events, image pulls stream progress, and backups are binary files. This page explains how each of those becomes something a tool call can return.

## Live streams become bounded actions

Live streams are actions that connect, **listen for a bounded window**, and return what arrived. Every window is capped at 120 seconds, and collected output at `ARCANE_MCP_MAX_DOWNLOAD_BYTES`.

A stream that Arcane closes with an error status is an error, and so is an error that it sends in place of data, such as the logs of a container that does not exist. When an agent cannot be reached or refuses the stream, Arcane accepts the connection first and then closes it without a reason: the action says so and names what usually causes it. On the manager's own environment, when the session ends or Arcane shuts down halfway, the error gives Arcane's reason and repeats the last log lines or output received.

Some breaks cannot be told from a normal end. Arcane ends a finished log or stats stream by dropping the connection, and a proxy, a restart or, on a remote environment, a lost tunnel or an ended session can leave the same trace. The action then returns the lines or samples that arrived. The text of an empty log warns of it, and so does that of a log read with `follow` that ends before its window. A stats stream that ends without a sample is an error. `container.exec` and `container.attach` report a dropped connection as an error.

### Logs

`container.logs`, `project.logs` and `swarm_service.logs` read the matching WebSocket log stream.

| Parameter | Default | Meaning |
| --- | --- | --- |
| `containerId` / `projectId` / `serviceId` | — | What to read (required) |
| `tail` | `100` | Lines from the end of the log, or `all` |
| `since` | — | RFC 3339 timestamp, Unix timestamp or relative duration (`10m`) |
| `timestamps` | `false` | Prefix each line with its timestamp |
| `follow` | `false` | Keep listening for new lines for `seconds` after the existing ones |
| `seconds` | `5` | Longest time to listen |
| `maxLines` | `1000` | Stop after this many lines |

By default the action returns the current tail and stops. With `follow: true` it also waits for new lines — useful for _"watch the logs while I restart it"_. For the complete log as a file, use `container.logs_download` instead.

`diagnostics.server_logs` returns the Arcane server's own recent log entries, listening for new ones for `seconds` (default 2) up to `maxLines` (default 500).

### Stats and diagnostics samples

`container.stats`, `container.stats_all`, `system.stats`, `diagnostics.snapshot` and `diagnostics.actors_stream` collect `samples` messages (default 1, at most 60), waiting at most `seconds` (default 10). One sample answers _"how much memory is it using?"_; several show a trend.

In `system.stats`, `diskUsage` and `diskTotal` are sums over every disk Arcane can see. `disks` lists them one by one: look there to tell whether a given disk is full. `networkRxBytes` and `networkTxBytes`, like the network rates of `system.metrics`, are the traffic of Arcane's own container, not the host's, unless that container uses host networking or its `HOST_PROC` points at the host's mounted `/proc`.

For the past rather than the present, `system.metrics`, `container.metrics` and `project.metrics` return the history Arcane v3.4.0 and later record (every 30 seconds, kept for 7 days unless the settings say otherwise) over the last `1h`, `6h`, `24h` or `7d`. They are ordinary requests, not streams.

### The live feed

`stream.snapshot` subscribes to Arcane's multiplexed SSE feed (`GET /api/stream`) and returns the events received.

| Parameter | Default | Meaning |
| --- | --- | --- |
| `channels` | all five | Comma-separated: `environments`, `activities`, `events`, `version`, `arcane-upgrade` (upgrade jobs). `activities` needs `activities:list` and `arcane-upgrade` `system:read`; a channel the credential may not read is dropped without an error |
| `limit` | — | Maximum activities in each activities-channel snapshot |
| `seconds` | `5` | How long to listen |
| `maxEvents` | `100` | Stop after this many events |

For history rather than what is happening now, use `event.list` or `activity.list`.

### Running a command in a container

`container.exec` runs one command through Arcane's container terminal and returns its output and exit code:

```json
{
  "action": "container.exec",
  "params": { "containerId": "db", "command": "df -h /var/lib/postgresql" }
}
```

| Parameter | Default | Meaning |
| --- | --- | --- |
| `containerId` | — | Container ID or name (required) |
| `command` | — | Shell command line (required) |
| `shell` | `/bin/sh` | Shell that runs it |
| `seconds` | `30` | Timeout, at most 120 |

The terminal is an interactive TTY, so the server first silences it (empty prompts, no line editing, `stty -echo`), then runs the command in a subshell framed by markers that an echo of the typed line cannot contain. The result is `{output, exitCode, completed}`; on timeout `completed` is false and a note says the output may be partial. Commands that wait for input are stopped at the timeout. `cols` and `rows` set the terminal's size, for commands that lay out their output to it (`ps`, `ls`, `top -b`); left out, Docker's default size. `container.exec` is a write action, so read-only mode removes it and safe mode previews it. When the terminal breaks, the error says whether the command can have run.

### Writing to a container's main process

`container.attach` joins the process the container was started with, as `docker attach` does, where `container.exec` starts a new shell beside it. It is for consoles: a game server's, or a REPL's. It needs Arcane v3.4.0 or later.

```json
{
  "action": "container.attach",
  "params": { "containerId": "minecraft", "input": "list\n", "seconds": 5 }
}
```

| Parameter | Default | Meaning |
| --- | --- | --- |
| `containerId` | — | Container ID or name (required) |
| `input` | — | Text sent once, exactly as given: end it with a newline for a process that reads lines |
| `seconds` | `10` | How long to watch, at most 120 |

Without `input` it only watches. The result is `{output, inputSent, stopped}`, where `output` is what the process printed during the call, not before it: for that, read `container.logs`. The process keeps running when the window ends. Input needs a container created with `openStdin`, and the action refuses to send it to any other, whose process would never see it. With `stdinOnce`, Docker closes the process's input when the session ends. `container.attach` is a write action like `container.exec`.

### Diagnostics commands

`diagnostics.run_command` sends one command over the diagnostics WebSocket: `leakScan`, a goroutine leak scan. The pprof routes are separate actions (`diagnostics.pprof_*`).

## Progress streams are followed to the end

Some Arcane routes answer with a stream of JSON progress lines rather than one document: `image.pull`, `image.build`, `project.deploy` (up, redeploy and pull) and `project.build`. The action reads the stream until Arcane closes it and returns a summary: the final status, the activity ID, any errors reported along the way, and the last progress lines. The model gets _"pulled nginx:1.27, done"_ rather than thousands of layer updates.

These requests are not cut off by `ARCANE_MCP_TIMEOUT`, because a large pull can legitimately take minutes.

## Progress notifications

When a client sends a tool call with a progress token (MCP `_meta.progressToken`), the long operations above also report progress while they run, as `notifications/progress`: the progress streams per line (_"abc123 Downloading: 45%"_ when Docker gives a layer's size), the log, stats and live-feed windows per message received, and `container.exec` and `container.attach` per chunk of output. Notifications are rate-limited to at most two a second, and a final one closes every call (_"completed (121 event(s))"_, _"collected 12 log line(s): stream closed by Arcane"_). It works the same on all three tool surfaces. A call without a token gets no notifications, and the result is the same either way.

## Downloads

Routes that return a file — log downloads, Compose and template files, mTLS bundles and certificates, backup archives, pprof profiles — are returned according to their content:

| Content | Returned as |
| --- | --- |
| Text (`text/*`, JSON, YAML, XML, PEM, or an untyped body without NUL bytes) | The text in `content`, with `filename`, `contentType`, `bytes` and `truncated` |
| Binary, within the cap | The same metadata plus an MCP **embedded resource** (`arcane://download/<filename>`) carrying the bytes, base64-encoded |
| Binary, over the cap | Metadata only, with a note to raise `ARCANE_MCP_MAX_DOWNLOAD_BYTES` |

Text over the cap is truncated at `ARCANE_MCP_MAX_DOWNLOAD_BYTES` (4 MiB by default) and says so. Raise the limit for large backups, keeping in mind that everything returned lands in the model's context.

## Uploads

### Multipart file fields

Where an Arcane route takes `multipart/form-data`, its file fields become **file objects** in the action's schema:

```json
{
  "filename": "compose.yaml",
  "content": "services:\n  web:\n    image: nginx:1.27\n"
}
```

Pass the content as UTF-8 text in `content`, or as base64 in `contentBase64` — exactly one of the two. Array file fields (such as `files` of `project.create`) take a list of such objects. Other form fields are ordinary parameters. Control characters and invalid UTF-8 in `filename` are sent percent-encoded (a backspace becomes `%08`), since a multipart header cannot carry them; Arcane then sees the encoded name.

### Raw bodies

Routes whose body is `application/octet-stream` take the same pair at the top level: `content` for text, `contentBase64` for binary.

### Chunked upload sessions

Arcane moves large files (image archives, volume backups, build workspace files, project archives) through chunked upload sessions, and the catalog exposes them as the `upload` domain:

1. `upload.session_create` with the `kind` (`image`, `volume-backup`, `build-workspace` or `project-archive`), `filename` and `size` → an `uploadId`;
2. `upload.chunk_put` for each chunk (`index`, plus `content` or `contentBase64`) — re-sending a chunk is idempotent;
3. the consuming action with the `uploadId`, for example `image.upload` (load a `docker save` archive), `volume_backup.upload` (restore a volume), `build.workspace_upload` (a file of the build workspace) or `project.import` (a project from its archive).

`upload.session_get` reports progress and `upload.session_delete` abandons a session.

The archive actions Arcane v3.1.0 added work the other way round: `project.export` and `volume.export` pack a project's files or a volume's contents into a complete upload session on their own environment and return it, ready for `project.import` or `volume_backup.upload` there. Since Arcane v3.4.0 the archive of a volume stays on its environment, because only a project archive can be read back. To take that one to another environment, `upload.chunk_get` reads each chunk (an embedded blob, capped by `ARCANE_MCP_MAX_DOWNLOAD_BYTES`) and `upload.chunk_put` writes it into a session created on the target. Through an assistant this suits files of modest size; every chunk travels through the model's context as base64.
