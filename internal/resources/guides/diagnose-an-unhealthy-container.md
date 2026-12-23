# Diagnose an unhealthy container

How to find out why a container is unhealthy, restarting or stopped, reading
before changing anything.

## 1. Find it

- `container.list` (or `arcane://environment/{environmentId}/containers`):
  `state` and `status` of every container. `search` narrows by name, image or
  state. `container.counts` gives the running and stopped totals at a glance.
- For a Compose project, `project.runtime` shows each service's status and
  health with its `containerId`.

## 2. Read its state

`container.get` (or
`arcane://environment/{environmentId}/container/{containerId}`) returns the
inspect details:

- `state.status`, `state.exitCode`, `state.startedAt` and `state.finishedAt`:
  whether it is running and how it last ended.
- `state.health`: `status` (starting, healthy, unhealthy), `failingStreak` and
  `log`, the recent health-check runs with their `exitCode` and `output`. The
  output of the failing probe is usually the answer.
- `config.healthcheck`: the probe command and its interval, timeout and
  retries, and `config.env`, `mounts` and `networkSettings` for configuration
  mistakes. A value `config.env` hides belongs to a variable Arcane marks as
  secret (`secretEnvKeys`): its name is usually enough, and
  `includeSecretValues` returns it when the value itself is the question.
- `composeInfo`: the Compose project and service it belongs to.

## 3. Read its output

- `container.logs`: the last lines (`tail`, default 100), optionally `since`
  a time, and `follow` listens for new lines for a few seconds.
- `container.logs_download`: the complete timestamped log.
- `project.logs`: all services of the project interleaved, when the cause may
  be another service (a database that is not ready, for instance).

## 4. Look inside (running containers only)

- `container.processes`: the processes running in it.
- `container.stats`: CPU, memory, network and block I/O samples. Memory
  close to its limit is a sign of memory pressure.
- `container.exec`: runs one shell command, for example the health-check
  command itself, and returns its output and exit code. It needs a shell in
  the image and changes state only as much as the command does.

## 5. History

- `event.list_by_environment` (`environmentId` is required, and add
  `sort=timestamp` and `order=desc`): recent starts, stops and deploys of the
  environment. Events are kept for 36 hours.
- `activity.list`: background tasks (pulls, deploys, stops) and their errors.

## 6. Fix

- `container.lifecycle` with action restart restarts it in place with the same configuration.
- A wrong setting needs `container.edit_config` (read) and `container.edit`,
  which recreates the container. For a Compose service change the compose file
  with `project.update` and apply it with `project.deploy` with action up instead.
- A broken image tag: `container.redeploy` pulls the tag again and recreates
  the container.

`container.edit`, `container.redeploy` and `project.update` are destructive
and need confirmation. Check the result with `container.get`.
